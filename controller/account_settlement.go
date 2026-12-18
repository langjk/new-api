package controller

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const (
	maxAccountSettlementQuota  int64 = 9007199254740991
	minAccountSettlementUnix   int64 = 946684800 // 2000-01-01T00:00:00Z
	maxAccountSettlementRemark int   = 500
)

type accountSettlementItem struct {
	Id               int    `json:"id"`
	UserId           int    `json:"user_id"`
	Username         string `json:"username"`
	DisplayName      string `json:"display_name"`
	ParentId         int    `json:"parent_id,omitempty"`
	ParentUsername   string `json:"parent_username,omitempty"`
	Quota            int64  `json:"quota"`
	SettledAt        int64  `json:"settled_at"`
	Remark           string `json:"remark"`
	Status           string `json:"status"`
	OperatorId       int    `json:"operator_id"`
	OperatorUsername string `json:"operator_username"`
	VoidedAt         int64  `json:"voided_at"`
	VoidedBy         int    `json:"voided_by"`
	VoidedByUsername string `json:"voided_by_username"`
	VoidReason       string `json:"void_reason"`
	CreatedAt        int64  `json:"created_at"`
	UpdatedAt        int64  `json:"updated_at"`
}

type accountSettlementAccountOption struct {
	UserId          int    `json:"user_id"`
	Username        string `json:"username"`
	DisplayName     string `json:"display_name"`
	ParentId        int    `json:"parent_id,omitempty"`
	ParentUsername  string `json:"parent_username,omitempty"`
	ConsumedQuota   int64  `json:"consumed_quota"`
	SettledQuota    int64  `json:"settled_quota"`
	UnsettledQuota  int64  `json:"unsettled_quota"`
	SettlementCount int64  `json:"settlement_count"`
	LastSettledAt   int64  `json:"last_settled_at,omitempty"`
}

type accountSettlementSummary struct {
	TotalConsumedQuota  int64 `json:"total_consumed_quota"`
	TotalSettledQuota   int64 `json:"total_settled_quota"`
	TotalUnsettledQuota int64 `json:"total_unsettled_quota"`
	FilteredActiveQuota int64 `json:"filtered_active_quota"`
	FilteredActiveCount int64 `json:"filtered_active_count"`
	FilteredVoidedCount int64 `json:"filtered_voided_count"`
}

type createAccountSettlementRequest struct {
	UserId    int      `json:"user_id"`
	Quota     *int64   `json:"quota"`
	AmountUSD *float64 `json:"amount_usd"`
	SettledAt int64    `json:"settled_at"`
	Remark    string   `json:"remark"`
}

type updateAccountSettlementRequest struct {
	Quota     *int64   `json:"quota"`
	AmountUSD *float64 `json:"amount_usd"`
	SettledAt int64    `json:"settled_at"`
	Remark    string   `json:"remark"`
}

type voidAccountSettlementRequest struct {
	Reason string `json:"reason"`
}

func resolveAccountSettlementQuota(quotaPtr *int64, amountUSDPtr *float64) (int64, bool) {
	if quotaPtr != nil {
		q := *quotaPtr
		if q <= 0 || q > maxAccountSettlementQuota {
			return 0, false
		}
		return q, true
	}
	if amountUSDPtr == nil {
		return 0, false
	}
	usd := *amountUSDPtr
	if math.IsNaN(usd) || math.IsInf(usd, 0) || usd <= 0 || common.QuotaPerUnit <= 0 {
		return 0, false
	}
	scaled := usd * common.QuotaPerUnit
	if math.IsNaN(scaled) || math.IsInf(scaled, 0) || scaled > float64(maxAccountSettlementQuota) {
		return 0, false
	}
	q := int64(math.Round(scaled))
	if q <= 0 || q > maxAccountSettlementQuota {
		return 0, false
	}
	return q, true
}

func validateAccountSettlementTime(settledAt int64, allowDefault bool) (int64, bool) {
	now := time.Now().Unix()
	if settledAt == 0 && allowDefault {
		return now, true
	}
	if settledAt < minAccountSettlementUnix || settledAt > now+86400*365 {
		return 0, false
	}
	return settledAt, true
}

func formatSettlementUSD(quota int64) string {
	if common.QuotaPerUnit <= 0 {
		return "0.000000"
	}
	return fmt.Sprintf("%.6f", float64(quota)/common.QuotaPerUnit)
}

func loadSettlementConsumptionByUser(ownerFilter []int) (map[int]int64, error) {
	result := make(map[int]int64)
	if model.DB == nil {
		return result, nil
	}
	if ownerFilter != nil && len(ownerFilter) == 0 {
		return result, nil
	}
	if model.IsDispatchUsageLedgerReady() {
		rows, _, err := model.LoadDispatchUsageTotals(ownerFilter)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			result[row.UserId] += row.Quota
		}
		return result, nil
	}
	raw, err := model.GetDispatchSnapshot(model.DispatchSnapshotChannelTotals)
	if err != nil || raw == "" {
		return result, nil
	}
	var snapshot struct {
		Rows []channelUsageGroup `json:"rows"`
	}
	if common.UnmarshalJsonStr(raw, &snapshot) != nil {
		return result, nil
	}
	for _, row := range snapshot.Rows {
		if ownerFilter != nil && !slices.Contains(ownerFilter, row.UserID) {
			continue
		}
		if row.Quota > 0 {
			result[row.UserID] += row.Quota
		}
	}
	return result, nil
}

func enrichAccountSettlementItems(records []model.AccountSettlement) ([]accountSettlementItem, error) {
	items := make([]accountSettlementItem, 0, len(records))
	if len(records) == 0 {
		return items, nil
	}
	userIDSet := make(map[int]struct{}, len(records)*2)
	userIDs := make([]int, 0, len(records)*2)
	addUID := func(uid int) {
		if uid <= 0 {
			return
		}
		if _, exists := userIDSet[uid]; !exists {
			userIDSet[uid] = struct{}{}
			userIDs = append(userIDs, uid)
		}
	}
	for _, rec := range records {
		addUID(rec.UserId)
		addUID(rec.OperatorId)
		addUID(rec.VoidedBy)
	}

	var users []model.User
	if len(userIDs) > 0 && model.DB != nil {
		if err := model.DB.Unscoped().Select("id", "username", "display_name", "parent_id").Where("id IN ?", userIDs).Find(&users).Error; err != nil {
			return nil, err
		}
	}
	byID := make(map[int]model.User, len(users))
	parentIDs := make([]int, 0)
	for _, u := range users {
		byID[u.Id] = u
		if u.ParentId > 0 {
			parentIDs = append(parentIDs, u.ParentId)
		}
	}
	parentSummaries, err := model.ResolveUserParents(parentIDs)
	if err != nil {
		return nil, err
	}

	for _, rec := range records {
		u := byID[rec.UserId]
		item := accountSettlementItem{
			Id:               rec.Id,
			UserId:           rec.UserId,
			Username:         u.Username,
			DisplayName:      u.DisplayName,
			ParentId:         u.ParentId,
			Quota:            rec.Quota,
			SettledAt:        rec.SettledAt,
			Remark:           rec.Remark,
			Status:           rec.Status,
			OperatorId:       rec.OperatorId,
			OperatorUsername: byID[rec.OperatorId].Username,
			VoidedAt:         rec.VoidedAt,
			VoidedBy:         rec.VoidedBy,
			VoidedByUsername: byID[rec.VoidedBy].Username,
			VoidReason:       rec.VoidReason,
			CreatedAt:        rec.CreatedAt,
			UpdatedAt:        rec.UpdatedAt,
		}
		if u.ParentId > 0 {
			item.ParentUsername = parentSummaries[u.ParentId].Username
		}
		items = append(items, item)
	}
	return items, nil
}

func GetAccountSettlements(c *gin.Context) {
	role := c.GetInt("role")
	viewerID := c.GetInt("id")
	if role < common.RoleAdminUser || viewerID <= 0 {
		common.ApiErrorT(c, "Unauthorized, insufficient privileges")
		return
	}

	allUsers := role >= common.RoleRootUser
	var ownerFilter []int
	if !allUsers {
		var err error
		ownerFilter, err = model.SupervisedUserIDs(viewerID)
		if err != nil {
			common.ApiError(c, err)
			return
		}
	}

	filter := model.AccountSettlementFilter{
		OwnerIDs: ownerFilter,
		Keyword:  strings.TrimSpace(c.Query("keyword")),
	}
	if rawUserID := strings.TrimSpace(c.Query("user_id")); rawUserID != "" {
		uid, err := strconv.Atoi(rawUserID)
		if err != nil || uid <= 0 {
			common.ApiErrorT(c, "Invalid account ID")
			return
		}
		if !allUsers && !slices.Contains(ownerFilter, uid) {
			common.ApiErrorT(c, "Unauthorized, insufficient privileges")
			return
		}
		filter.UserID = uid
	}
	switch strings.TrimSpace(c.Query("status")) {
	case "", "all":
		filter.Status = ""
	case model.AccountSettlementStatusActive:
		filter.Status = model.AccountSettlementStatusActive
	case model.AccountSettlementStatusVoided:
		filter.Status = model.AccountSettlementStatusVoided
	default:
		common.ApiErrorT(c, "Invalid settlement status filter")
		return
	}
	if rawStart := strings.TrimSpace(c.Query("start_timestamp")); rawStart != "" {
		start, err := strconv.ParseInt(rawStart, 10, 64)
		if err != nil || start < 0 {
			common.ApiErrorT(c, "Invalid start time")
			return
		}
		filter.StartTime = start
	}
	if rawEnd := strings.TrimSpace(c.Query("end_timestamp")); rawEnd != "" {
		end, err := strconv.ParseInt(rawEnd, 10, 64)
		if err != nil || end < 0 {
			common.ApiErrorT(c, "Invalid end time")
			return
		}
		filter.EndTime = end
	}
	if filter.StartTime > 0 && filter.EndTime > 0 && filter.EndTime < filter.StartTime {
		common.ApiErrorT(c, "End time must be after start time")
		return
	}

	page := 1
	if rawPage := strings.TrimSpace(c.Query("p")); rawPage != "" {
		if parsed, err := strconv.Atoi(rawPage); err == nil && parsed > 0 {
			page = parsed
		}
	} else if rawPage := strings.TrimSpace(c.Query("page")); rawPage != "" {
		if parsed, err := strconv.Atoi(rawPage); err == nil && parsed > 0 {
			page = parsed
		}
	}
	pageSize := 20
	if rawSize := strings.TrimSpace(c.Query("page_size")); rawSize != "" {
		if parsed, err := strconv.Atoi(rawSize); err == nil && parsed > 0 {
			pageSize = min(parsed, 100)
		}
	}
	filter.Page = page
	filter.PageSize = pageSize

	records, total, filteredSummary, err := model.ListAccountSettlements(filter)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	items, err := enrichAccountSettlementItems(records)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	consumedByUser, err := loadSettlementConsumptionByUser(ownerFilter)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	settledByUser, err := model.LoadActiveAccountSettlementTotals(ownerFilter)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	var dbUsers []model.User
	if model.DB != nil {
		userQuery := model.DB.Model(&model.User{}).Select("id", "username", "display_name", "parent_id")
		if !allUsers {
			if len(ownerFilter) > 0 {
				userQuery = userQuery.Unscoped().Where("id IN ?", ownerFilter)
			} else {
				userQuery = userQuery.Where("1 = 0")
			}
		}
		if err := userQuery.Find(&dbUsers).Error; err != nil {
			common.ApiError(c, err)
			return
		}
	}

	userMap := make(map[int]model.User, len(dbUsers))
	for _, u := range dbUsers {
		userMap[u.Id] = u
	}
	missingIDs := make([]int, 0)
	for uid := range consumedByUser {
		if _, ok := userMap[uid]; !ok && uid > 0 {
			missingIDs = append(missingIDs, uid)
		}
	}
	for uid := range settledByUser {
		if _, ok := userMap[uid]; !ok && uid > 0 {
			missingIDs = append(missingIDs, uid)
		}
	}
	if len(missingIDs) > 0 && model.DB != nil {
		var extraUsers []model.User
		if err := model.DB.Unscoped().Select("id", "username", "display_name", "parent_id").Where("id IN ?", missingIDs).Find(&extraUsers).Error; err != nil {
			common.ApiError(c, err)
			return
		}
		for _, u := range extraUsers {
			userMap[u.Id] = u
		}
	}

	parentIDs := make([]int, 0)
	for _, u := range userMap {
		if u.ParentId > 0 {
			parentIDs = append(parentIDs, u.ParentId)
		}
	}
	parentSummaries, err := model.ResolveUserParents(parentIDs)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	accounts := make([]accountSettlementAccountOption, 0, len(userMap))
	var summary accountSettlementSummary
	summary.FilteredActiveQuota = filteredSummary.ActiveQuota
	summary.FilteredActiveCount = filteredSummary.ActiveCount
	summary.FilteredVoidedCount = filteredSummary.VoidedCount

	for uid, u := range userMap {
		consumed := consumedByUser[uid]
		settledRow := settledByUser[uid]
		unsettled := consumed - settledRow.SettledQuota
		opt := accountSettlementAccountOption{
			UserId:          uid,
			Username:        u.Username,
			DisplayName:     u.DisplayName,
			ParentId:        u.ParentId,
			ConsumedQuota:   consumed,
			SettledQuota:    settledRow.SettledQuota,
			UnsettledQuota:  unsettled,
			SettlementCount: settledRow.SettlementCount,
			LastSettledAt:   settledRow.LastSettledAt,
		}
		if u.ParentId > 0 {
			opt.ParentUsername = parentSummaries[u.ParentId].Username
		}
		accounts = append(accounts, opt)

		if filter.UserID == 0 || filter.UserID == uid {
			summary.TotalConsumedQuota += consumed
			summary.TotalSettledQuota += settledRow.SettledQuota
			summary.TotalUnsettledQuota += unsettled
		}
	}

	slices.SortFunc(accounts, func(a, b accountSettlementAccountOption) int {
		if a.UnsettledQuota != b.UnsettledQuota {
			return cmp.Compare(b.UnsettledQuota, a.UnsettledQuota)
		}
		if a.ConsumedQuota != b.ConsumedQuota {
			return cmp.Compare(b.ConsumedQuota, a.ConsumedQuota)
		}
		return cmp.Compare(a.UserId, b.UserId)
	})

	c.JSON(http.StatusOK, gin.H{
		"success":        true,
		"quota_per_unit": common.QuotaPerUnit,
		"data": gin.H{
			"items":      items,
			"total":      total,
			"page":       page,
			"page_size":  pageSize,
			"can_manage": allUsers,
			"summary":    summary,
			"accounts":   accounts,
		},
	})
}

func CreateAccountSettlement(c *gin.Context) {
	if c.GetInt("role") < common.RoleRootUser || c.GetInt("id") <= 0 {
		common.ApiErrorT(c, "Unauthorized, insufficient privileges")
		return
	}
	var req createAccountSettlementRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorT(c, "Invalid request parameters")
		return
	}
	if req.UserId <= 0 {
		common.ApiErrorT(c, "Please select an account")
		return
	}
	quota, ok := resolveAccountSettlementQuota(req.Quota, req.AmountUSD)
	if !ok {
		common.ApiErrorT(c, "Settlement amount must be greater than 0")
		return
	}
	settledAt, ok := validateAccountSettlementTime(req.SettledAt, true)
	if !ok {
		common.ApiErrorT(c, "Invalid settlement time")
		return
	}
	remark := strings.TrimSpace(req.Remark)
	if utf8.RuneCountInString(remark) > maxAccountSettlementRemark {
		common.ApiErrorT(c, "Remark is too long")
		return
	}

	var targetUser model.User
	if err := model.DB.Unscoped().Select("id", "username", "display_name").Where("id = ?", req.UserId).First(&targetUser).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			common.ApiErrorT(c, "Account not found")
			return
		}
		common.ApiError(c, err)
		return
	}

	now := time.Now().Unix()
	record := &model.AccountSettlement{
		UserId:     req.UserId,
		Quota:      quota,
		SettledAt:  settledAt,
		Remark:     remark,
		Status:     model.AccountSettlementStatusActive,
		OperatorId: c.GetInt("id"),
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	if err := model.CreateAccountSettlement(record); err != nil {
		common.ApiError(c, err)
		return
	}

	recordManageAuditFor(c, targetUser.Id, "settlement.create", map[string]any{
		"id":         record.Id,
		"username":   targetUser.Username,
		"quota":      record.Quota,
		"amount_usd": formatSettlementUSD(record.Quota),
		"settled_at": record.SettledAt,
	})

	items, err := enrichAccountSettlementItems([]model.AccountSettlement{*record})
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success":        true,
		"quota_per_unit": common.QuotaPerUnit,
		"data":           items[0],
	})
}

func UpdateAccountSettlement(c *gin.Context) {
	if c.GetInt("role") < common.RoleRootUser || c.GetInt("id") <= 0 {
		common.ApiErrorT(c, "Unauthorized, insufficient privileges")
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorT(c, "Invalid settlement record ID")
		return
	}
	var req updateAccountSettlementRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorT(c, "Invalid request parameters")
		return
	}
	quota, ok := resolveAccountSettlementQuota(req.Quota, req.AmountUSD)
	if !ok {
		common.ApiErrorT(c, "Settlement amount must be greater than 0")
		return
	}
	settledAt, ok := validateAccountSettlementTime(req.SettledAt, false)
	if !ok {
		common.ApiErrorT(c, "Invalid settlement time")
		return
	}
	remark := strings.TrimSpace(req.Remark)
	if utf8.RuneCountInString(remark) > maxAccountSettlementRemark {
		common.ApiErrorT(c, "Remark is too long")
		return
	}

	updated, err := model.UpdateAccountSettlement(id, quota, settledAt, remark, time.Now().Unix())
	if err != nil {
		switch {
		case errors.Is(err, model.ErrAccountSettlementNotFound):
			common.ApiErrorT(c, "Settlement record not found")
		case errors.Is(err, model.ErrAccountSettlementAlreadyVoided):
			common.ApiErrorT(c, "Voided settlement records cannot be modified")
		default:
			common.ApiError(c, err)
		}
		return
	}

	items, err := enrichAccountSettlementItems([]model.AccountSettlement{*updated})
	if err != nil {
		common.ApiError(c, err)
		return
	}
	recordManageAuditFor(c, updated.UserId, "settlement.update", map[string]any{
		"id":         updated.Id,
		"username":   items[0].Username,
		"quota":      updated.Quota,
		"amount_usd": formatSettlementUSD(updated.Quota),
		"settled_at": updated.SettledAt,
	})

	c.JSON(http.StatusOK, gin.H{
		"success":        true,
		"quota_per_unit": common.QuotaPerUnit,
		"data":           items[0],
	})
}

func VoidAccountSettlement(c *gin.Context) {
	if c.GetInt("role") < common.RoleRootUser || c.GetInt("id") <= 0 {
		common.ApiErrorT(c, "Unauthorized, insufficient privileges")
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorT(c, "Invalid settlement record ID")
		return
	}
	var req voidAccountSettlementRequest
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			common.ApiErrorT(c, "Invalid request parameters")
			return
		}
	}
	reason := strings.TrimSpace(req.Reason)
	if utf8.RuneCountInString(reason) > maxAccountSettlementRemark {
		common.ApiErrorT(c, "Void reason is too long")
		return
	}

	voided, err := model.VoidAccountSettlement(id, c.GetInt("id"), reason, time.Now().Unix())
	if err != nil {
		switch {
		case errors.Is(err, model.ErrAccountSettlementNotFound):
			common.ApiErrorT(c, "Settlement record not found")
		case errors.Is(err, model.ErrAccountSettlementAlreadyVoided):
			common.ApiErrorT(c, "Settlement record is already voided")
		default:
			common.ApiError(c, err)
		}
		return
	}

	items, err := enrichAccountSettlementItems([]model.AccountSettlement{*voided})
	if err != nil {
		common.ApiError(c, err)
		return
	}
	recordManageAuditFor(c, voided.UserId, "settlement.void", map[string]any{
		"id":          voided.Id,
		"username":    items[0].Username,
		"quota":       voided.Quota,
		"amount_usd":  formatSettlementUSD(voided.Quota),
		"void_reason": voided.VoidReason,
	})

	c.JSON(http.StatusOK, gin.H{
		"success":        true,
		"quota_per_unit": common.QuotaPerUnit,
		"data":           items[0],
	})
}
