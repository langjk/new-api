package model

import (
	"errors"
	"strings"

	"gorm.io/gorm"
)

const (
	AccountSettlementStatusActive = "active"
	AccountSettlementStatusVoided = "voided"
)

var (
	ErrAccountSettlementNotFound      = errors.New("settlement record not found")
	ErrAccountSettlementAlreadyVoided = errors.New("settlement record is already voided")
)

// AccountSettlement records a manual monetary settlement applied against an
// account's cumulative channel consumption. Records are never hard-deleted;
// voiding sets Status to "voided" and excludes the record from settled totals
// while preserving the audit trail.
type AccountSettlement struct {
	Id         int    `json:"id" gorm:"primaryKey"`
	UserId     int    `json:"user_id" gorm:"not null;index:idx_acct_settle_user_status_time,priority:1"`
	Quota      int64  `json:"quota" gorm:"type:bigint;not null"`
	SettledAt  int64  `json:"settled_at" gorm:"type:bigint;not null;index:idx_acct_settle_time;index:idx_acct_settle_user_status_time,priority:3"`
	Remark     string `json:"remark" gorm:"type:varchar(500);not null;default:''"`
	Status     string `json:"status" gorm:"type:varchar(16);not null;default:'active';index:idx_acct_settle_status;index:idx_acct_settle_user_status_time,priority:2"`
	OperatorId int    `json:"operator_id" gorm:"not null;default:0"`
	VoidedAt   int64  `json:"voided_at" gorm:"type:bigint;not null;default:0"`
	VoidedBy   int    `json:"voided_by" gorm:"not null;default:0"`
	VoidReason string `json:"void_reason" gorm:"type:varchar(500);not null;default:''"`
	CreatedAt  int64  `json:"created_at" gorm:"type:bigint;not null;default:0"`
	UpdatedAt  int64  `json:"updated_at" gorm:"type:bigint;not null;default:0"`
}

func (AccountSettlement) TableName() string {
	return "account_settlements"
}

// AccountSettlementTotalsRow holds aggregated active settlement metrics per user.
type AccountSettlementTotalsRow struct {
	UserId          int
	SettledQuota    int64
	SettlementCount int64
	LastSettledAt   int64
}

// AccountSettlementFilter specifies query filters for listing settlement records.
type AccountSettlementFilter struct {
	// OwnerIDs limits visibility to the listed user IDs when non-nil.
	// Nil means unrestricted (root view); empty non-nil means no matches.
	OwnerIDs  []int
	UserID    int
	Status    string
	StartTime int64
	EndTime   int64
	Keyword   string
	Page      int
	PageSize  int
}

// AccountSettlementFilteredSummary holds aggregated metrics for a filtered list query.
type AccountSettlementFilteredSummary struct {
	ActiveQuota int64
	ActiveCount int64
	VoidedCount int64
}

func CreateAccountSettlement(record *AccountSettlement) error {
	if DB == nil {
		return errors.New("database is not initialized")
	}
	if record.Status == "" {
		record.Status = AccountSettlementStatusActive
	}
	return DB.Create(record).Error
}

func GetAccountSettlementById(id int) (*AccountSettlement, error) {
	if DB == nil {
		return nil, errors.New("database is not initialized")
	}
	var record AccountSettlement
	err := DB.Where("id = ?", id).First(&record).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrAccountSettlementNotFound
	}
	if err != nil {
		return nil, err
	}
	return &record, nil
}

func UpdateAccountSettlement(id int, quota int64, settledAt int64, remark string, updatedAt int64) (*AccountSettlement, error) {
	if DB == nil {
		return nil, errors.New("database is not initialized")
	}
	res := DB.Model(&AccountSettlement{}).
		Where("id = ? AND status = ?", id, AccountSettlementStatusActive).
		Updates(map[string]any{
			"quota":      quota,
			"settled_at": settledAt,
			"remark":     remark,
			"updated_at": updatedAt,
		})
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		existing, err := GetAccountSettlementById(id)
		if err != nil {
			return nil, err
		}
		if existing.Status == AccountSettlementStatusVoided {
			return nil, ErrAccountSettlementAlreadyVoided
		}
		return existing, nil
	}
	return GetAccountSettlementById(id)
}

func VoidAccountSettlement(id int, voidedBy int, voidReason string, voidedAt int64) (*AccountSettlement, error) {
	if DB == nil {
		return nil, errors.New("database is not initialized")
	}
	res := DB.Model(&AccountSettlement{}).
		Where("id = ? AND status = ?", id, AccountSettlementStatusActive).
		Updates(map[string]any{
			"status":      AccountSettlementStatusVoided,
			"voided_at":   voidedAt,
			"voided_by":   voidedBy,
			"void_reason": voidReason,
			"updated_at":  voidedAt,
		})
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		existing, err := GetAccountSettlementById(id)
		if err != nil {
			return nil, err
		}
		if existing.Status == AccountSettlementStatusVoided {
			return nil, ErrAccountSettlementAlreadyVoided
		}
		return existing, nil
	}
	return GetAccountSettlementById(id)
}

// LoadActiveAccountSettlementTotals aggregates active settlement totals per user_id.
// When ownerFilter is nil, all users are included. When ownerFilter is non-nil
// and empty, an empty map is returned without querying.
func LoadActiveAccountSettlementTotals(ownerFilter []int) (map[int]AccountSettlementTotalsRow, error) {
	result := make(map[int]AccountSettlementTotalsRow)
	if DB == nil {
		return result, nil
	}
	if ownerFilter != nil && len(ownerFilter) == 0 {
		return result, nil
	}

	var rows []AccountSettlementTotalsRow
	q := DB.Model(&AccountSettlement{}).
		Select("user_id, SUM(quota) AS settled_quota, COUNT(*) AS settlement_count, MAX(settled_at) AS last_settled_at").
		Where("status = ?", AccountSettlementStatusActive)
	if len(ownerFilter) > 0 {
		q = q.Where("user_id IN ?", ownerFilter)
	}
	if err := q.Group("user_id").Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		result[row.UserId] = row
	}
	return result, nil
}

func buildAccountSettlementQuery(filter AccountSettlementFilter, keywordUserIDs []int) (*gorm.DB, bool) {
	if filter.OwnerIDs != nil && len(filter.OwnerIDs) == 0 {
		return nil, true
	}
	q := DB.Model(&AccountSettlement{})
	if len(filter.OwnerIDs) > 0 {
		q = q.Where("user_id IN ?", filter.OwnerIDs)
	}
	if filter.UserID > 0 {
		q = q.Where("user_id = ?", filter.UserID)
	}
	if filter.Status == AccountSettlementStatusActive || filter.Status == AccountSettlementStatusVoided {
		q = q.Where("status = ?", filter.Status)
	}
	if filter.StartTime > 0 {
		q = q.Where("settled_at >= ?", filter.StartTime)
	}
	if filter.EndTime > 0 {
		q = q.Where("settled_at <= ?", filter.EndTime)
	}
	kw := strings.ToLower(strings.TrimSpace(filter.Keyword))
	if kw != "" {
		likePattern := "%" + escapeLikePattern(kw) + "%"
		if len(keywordUserIDs) > 0 {
			q = q.Where("LOWER(remark) LIKE ? ESCAPE '!' OR LOWER(void_reason) LIKE ? ESCAPE '!' OR user_id IN ?", likePattern, likePattern, keywordUserIDs)
		} else {
			q = q.Where("LOWER(remark) LIKE ? ESCAPE '!' OR LOWER(void_reason) LIKE ? ESCAPE '!'", likePattern, likePattern)
		}
	}
	return q, false
}

func resolveSettlementKeywordUserIDs(keyword string, ownerIDs []int) ([]int, error) {
	kw := strings.ToLower(strings.TrimSpace(keyword))
	if kw == "" || DB == nil {
		return nil, nil
	}
	likePattern := "%" + escapeLikePattern(kw) + "%"
	q := DB.Model(&User{}).Unscoped().
		Where("LOWER(username) LIKE ? ESCAPE '!' OR LOWER(display_name) LIKE ? ESCAPE '!'", likePattern, likePattern)
	if len(ownerIDs) > 0 {
		q = q.Where("id IN ?", ownerIDs)
	}
	var ids []int
	if err := q.Pluck("id", &ids).Error; err != nil {
		return nil, err
	}
	return ids, nil
}

func ListAccountSettlements(filter AccountSettlementFilter) ([]AccountSettlement, int64, AccountSettlementFilteredSummary, error) {
	var summary AccountSettlementFilteredSummary
	if DB == nil {
		return []AccountSettlement{}, 0, summary, nil
	}
	keywordUserIDs, err := resolveSettlementKeywordUserIDs(filter.Keyword, filter.OwnerIDs)
	if err != nil {
		return nil, 0, summary, err
	}

	baseQuery, empty := buildAccountSettlementQuery(filter, keywordUserIDs)
	if empty {
		return []AccountSettlement{}, 0, summary, nil
	}

	var total int64
	if err := baseQuery.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return nil, 0, summary, err
	}

	var statusAgg []struct {
		Status string
		Quota  int64
		Count  int64
	}
	if err := baseQuery.Session(&gorm.Session{}).
		Select("status, SUM(quota) AS quota, COUNT(*) AS count").
		Group("status").
		Scan(&statusAgg).Error; err != nil {
		return nil, 0, summary, err
	}
	for _, row := range statusAgg {
		switch row.Status {
		case AccountSettlementStatusActive:
			summary.ActiveQuota = row.Quota
			summary.ActiveCount = row.Count
		case AccountSettlementStatusVoided:
			summary.VoidedCount = row.Count
		}
	}

	page := max(filter.Page, 1)
	pageSize := filter.PageSize
	if pageSize <= 0 {
		pageSize = 20
	}
	pageSize = min(pageSize, 100)

	items := make([]AccountSettlement, 0)
	if total > 0 {
		if err := baseQuery.Session(&gorm.Session{}).
			Order("settled_at DESC, id DESC").
			Offset((page - 1) * pageSize).
			Limit(pageSize).
			Find(&items).Error; err != nil {
			return nil, 0, summary, err
		}
	}
	return items, total, summary, nil
}
