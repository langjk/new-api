package controller

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service/dispatcher"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/gin-gonic/gin"
)

type ChannelRepushRequest struct {
	Downstream      string `json:"downstream"`
	DownstreamGroup string `json:"downstream_group"`
}

// RepushChannelDispatch queues a manual re-push for root operators. The
// dispatcher validates the live target before creating a downstream channel.
func RepushChannelDispatch(c *gin.Context) {
	if c.GetInt("role") < common.RoleRootUser {
		common.ApiErrorT(c, "Unauthorized, insufficient privileges")
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var req ChannelRepushRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	req.Downstream = strings.TrimSpace(req.Downstream)
	req.DownstreamGroup = strings.TrimSpace(req.DownstreamGroup)
	if req.Downstream == "" || len(req.Downstream) > 64 || req.DownstreamGroup == "" || len(req.DownstreamGroup) > 255 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if _, err := model.GetChannelById(id, false); err != nil {
		common.ApiErrorT(c, "Channel not found")
		return
	}
	if err := model.CreateDispatchRequest(id, req.Downstream, req.DownstreamGroup, c.GetInt("id")); err != nil {
		common.ApiError(c, err)
		return
	}
	recordManageAudit(c, "channel.dispatch_repush", map[string]any{
		"id": id, "downstream": req.Downstream, "downstream_group": req.DownstreamGroup,
	})
	common.ApiSuccess(c, nil)
}

func BindChannelDispatch(c *gin.Context) {
	if c.GetInt("role") < common.RoleRootUser {
		common.ApiErrorT(c, "Unauthorized, insufficient privileges")
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var req struct {
		MasterGroup     string `json:"master_group"`
		RemoteChannelId int    `json:"remote_channel_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	req.MasterGroup = strings.TrimSpace(req.MasterGroup)
	if req.RemoteChannelId <= 0 || req.RemoteChannelId > 2147483647 || len(req.MasterGroup) > 255 || strings.Contains(req.MasterGroup, ",") ||
		!strings.Contains(req.MasterGroup, "-") || !ratio_setting.ContainsGroupRatio(req.MasterGroup) {
		common.ApiErrorT(c, "Select a registered downstream group and a positive channel ID")
		return
	}
	request, err := model.RequestDispatchBinding(id, req.MasterGroup, req.RemoteChannelId, c.GetInt("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	recordManageAudit(c, "channel.dispatch_bind", map[string]any{
		"id": id, "master_group": req.MasterGroup, "remote_channel_id": req.RemoteChannelId,
	})
	common.ApiSuccess(c, request)
}

func GetChannelDispatchBindings(c *gin.Context) {
	if c.GetInt("role") < common.RoleRootUser {
		common.ApiErrorT(c, "Unauthorized, insufficient privileges")
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	requests := make([]model.DispatchBindingRequest, 0)
	if err := model.DB.Where("channel_id = ?", id).Order("id DESC").Find(&requests).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, requests)
}

type DispatchRemoteChannelResponse struct {
	ChannelID         int     `json:"channel_id"`
	Downstream        string  `json:"downstream"`
	RemoteChannelID   int     `json:"remote_channel_id"`
	Name              string  `json:"name"`
	Type              int     `json:"type"`
	Status            int     `json:"status"`
	Group             string  `json:"group"`
	Priority          int64   `json:"priority"`
	Weight            uint    `json:"weight"`
	AutoBan           int     `json:"auto_ban"`
	UsedQuota         *int64  `json:"used_quota,omitempty"`
	BanReason         *string `json:"ban_reason,omitempty"`
	BanTime           *int64  `json:"ban_time,omitempty"`
	ActivationPending bool    `json:"activation_pending,omitempty"`
}

type UpdateDispatchRemoteChannelRequest struct {
	Name     *string `json:"name"`
	Status   *int    `json:"status"`
	Priority *int64  `json:"priority"`
	Weight   *uint   `json:"weight"`
	AutoBan  *int    `json:"auto_ban"`
}

func buildDispatchRemoteChannelResponse(channelID int, downstream string, basic *dispatcher.RemoteChannelBasic) DispatchRemoteChannelResponse {
	return DispatchRemoteChannelResponse{
		ChannelID:         channelID,
		Downstream:        downstream,
		RemoteChannelID:   basic.ID,
		Name:              basic.Name,
		Type:              basic.Type,
		Status:            basic.Status,
		Group:             basic.Group,
		Priority:          basic.Priority,
		Weight:            basic.Weight,
		AutoBan:           basic.AutoBan,
		UsedQuota:         basic.UsedQuota,
		BanReason:         basic.BanReason,
		BanTime:           basic.BanTime,
		ActivationPending: basic.ActivationPending,
	}
}

func dispatchInfoContainsRemoteTarget(raw string, downstream string, remoteID int) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false
	}
	var entries []struct {
		Downstream string `json:"ds"`
		RemoteID   *int   `json:"rid"`
	}
	if err := common.UnmarshalJsonStr(trimmed, &entries); err != nil {
		return false
	}
	for _, entry := range entries {
		if entry.Downstream == downstream && entry.RemoteID != nil && *entry.RemoteID == remoteID {
			return true
		}
	}
	return false
}

func resolveDispatchRemoteClient(c *gin.Context) (int, string, int, *dispatcher.DownstreamClient, float64, bool) {
	if c.GetInt("role") < common.RoleRootUser {
		common.ApiErrorT(c, "Unauthorized, insufficient privileges")
		return 0, "", 0, nil, 0, false
	}
	channelID, err := strconv.Atoi(c.Param("id"))
	if err != nil || channelID <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return 0, "", 0, nil, 0, false
	}
	downstream := strings.TrimSpace(c.Param("downstream"))
	if downstream == "" || len(downstream) > 64 {
		common.ApiErrorT(c, "Invalid parameters")
		return 0, "", 0, nil, 0, false
	}
	remoteID, err := strconv.Atoi(c.Param("remote_id"))
	if err != nil || remoteID <= 0 || remoteID > 2147483647 {
		common.ApiErrorT(c, "Invalid parameters")
		return 0, "", 0, nil, 0, false
	}
	channel, err := model.GetChannelById(channelID, false)
	if err != nil {
		common.ApiErrorT(c, "Channel not found")
		return 0, "", 0, nil, 0, false
	}
	linked, err := model.HasDispatchRemoteTarget(channelID, downstream, remoteID)
	if err != nil {
		common.ApiError(c, err)
		return 0, "", 0, nil, 0, false
	}
	if !linked && !dispatchInfoContainsRemoteTarget(channel.DispatchInfo, downstream, remoteID) {
		common.ApiErrorT(c, "Downstream channel target not found")
		return 0, "", 0, nil, 0, false
	}
	cfg, err := model.GetDispatchConfig()
	if err != nil {
		common.ApiErrorT(c, "Failed to load dispatcher configuration")
		return 0, "", 0, nil, 0, false
	}
	dsCfg, exists := cfg.DownstreamMap()[downstream]
	if !exists {
		common.ApiErrorT(c, "Downstream site is not configured")
		return 0, "", 0, nil, 0, false
	}
	client, err := dispatcher.NewDownstreamClient(dsCfg)
	if err != nil {
		common.ApiError(c, common.NewMessage(dispatcher.SafeFailure(err)))
		return 0, "", 0, nil, 0, false
	}
	return channelID, downstream, remoteID, client, float64(cfg.QuotaPerUnit), true
}

// GetDispatchRemoteChannel loads live basic fields of a pushed customer-site
// channel for root operators without exposing remote secrets or credentials.
func GetDispatchRemoteChannel(c *gin.Context) {
	channelID, downstream, remoteID, client, _, ok := resolveDispatchRemoteClient(c)
	if !ok {
		return
	}
	defer client.Close()

	basic, notFound, err := client.GetRemoteChannelBasic(c.Request.Context(), remoteID)
	if err != nil {
		if errMsg := strings.TrimSpace(dispatcher.SafeFailure(err)); errMsg != "" {
			common.ApiError(c, common.NewMessage(errMsg))
			return
		}
		if notFound {
			common.ApiErrorT(c, "Downstream channel not found")
			return
		}
		common.ApiErrorT(c, "Failed to load downstream channel")
		return
	}
	common.ApiSuccess(c, buildDispatchRemoteChannelResponse(channelID, downstream, basic))
}

// UpdateDispatchRemoteChannel updates basic operational fields directly on the
// customer site (name, status, priority, weight, auto_ban) without altering
// the master channel's configuration.
func UpdateDispatchRemoteChannel(c *gin.Context) {
	channelID, downstream, remoteID, client, quotaPerUnit, ok := resolveDispatchRemoteClient(c)
	if !ok {
		return
	}
	defer client.Close()

	var req UpdateDispatchRemoteChannelRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if req.Name == nil && req.Status == nil && req.Priority == nil && req.Weight == nil && req.AutoBan == nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if req.Name != nil {
		trimmed := strings.TrimSpace(*req.Name)
		if trimmed == "" || len([]rune(trimmed)) > 191 {
			common.ApiErrorT(c, "Invalid parameters")
			return
		}
		req.Name = &trimmed
	}
	if req.Status != nil && !isManageableChannelStatus(*req.Status) {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if req.Priority != nil && (*req.Priority < -999999 || *req.Priority > 999999) {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if req.Weight != nil && *req.Weight > 1000000 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if req.AutoBan != nil && *req.AutoBan != 0 && *req.AutoBan != 1 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}

	ctx := c.Request.Context()
	before, notFound, err := client.GetRemoteChannelBasic(ctx, remoteID)
	if err != nil {
		if errMsg := strings.TrimSpace(dispatcher.SafeFailure(err)); errMsg != "" {
			common.ApiError(c, common.NewMessage(errMsg))
			return
		}
		if notFound {
			common.ApiErrorT(c, "Downstream channel not found")
			return
		}
		common.ApiErrorT(c, "Failed to load downstream channel")
		return
	}

	update := dispatcher.RemoteChannelBasicUpdate{}
	changedFields := make([]string, 0, 5)
	changes := make(map[string]any, 5)
	if req.Name != nil && *req.Name != before.Name {
		update.Name = req.Name
		changedFields = append(changedFields, "name")
		changes["name"] = map[string]any{"from": before.Name, "to": *req.Name}
	}
	if req.Status != nil && *req.Status != before.Status {
		update.Status = req.Status
		changedFields = append(changedFields, "status")
		changes["status"] = map[string]any{"from": before.Status, "to": *req.Status}
	}
	if req.Priority != nil && *req.Priority != before.Priority {
		update.Priority = req.Priority
		changedFields = append(changedFields, "priority")
		changes["priority"] = map[string]any{"from": before.Priority, "to": *req.Priority}
	}
	if req.Weight != nil && *req.Weight != before.Weight {
		update.Weight = req.Weight
		changedFields = append(changedFields, "weight")
		changes["weight"] = map[string]any{"from": before.Weight, "to": *req.Weight}
	}
	if req.AutoBan != nil && *req.AutoBan != before.AutoBan {
		update.AutoBan = req.AutoBan
		changedFields = append(changedFields, "auto_ban")
		changes["auto_ban"] = map[string]any{"from": before.AutoBan, "to": *req.AutoBan}
	}
	if len(changedFields) == 0 {
		common.ApiSuccess(c, buildDispatchRemoteChannelResponse(channelID, downstream, before))
		return
	}

	res := client.UpdateRemoteChannelBasic(ctx, remoteID, update)
	if !res.OK {
		errMsg := strings.TrimSpace(res.Message)
		if errMsg == "" {
			errMsg = "Failed to update downstream channel"
		}
		common.ApiError(c, common.NewMessage(errMsg))
		return
	}

	after, _, fetchErr := client.GetRemoteChannelBasic(ctx, remoteID)
	if fetchErr == nil && after != nil &&
		update.Status != nil && *update.Status == common.ChannelStatusEnabled &&
		before.Status == common.ChannelStatusAutoDisabled &&
		after.Status == common.ChannelStatusManuallyDisabled {
		// Some downstream sites (e.g. noahgrape) step status 3 -> 2 on the first enable PUT;
		// send a second status-only enable to reach status 1.
		enabled := common.ChannelStatusEnabled
		retryRes := client.UpdateRemoteChannelBasic(ctx, remoteID, dispatcher.RemoteChannelBasicUpdate{
			Status: &enabled,
		})
		if !retryRes.OK {
			errMsg := strings.TrimSpace(retryRes.Message)
			if errMsg == "" {
				errMsg = "Failed to update downstream channel"
			}
			common.ApiError(c, common.NewMessage(errMsg))
			return
		}
		after, _, fetchErr = client.GetRemoteChannelBasic(ctx, remoteID)
	}
	if fetchErr != nil || after == nil {
		fallback := *before
		if update.Name != nil {
			fallback.Name = *update.Name
		}
		if update.Status != nil {
			fallback.Status = *update.Status
			if *update.Status == common.ChannelStatusEnabled {
				fallback.BanReason = nil
				fallback.BanTime = nil
			} else if *update.Status == common.ChannelStatusManuallyDisabled {
				reason := "[手动禁用]"
				fallback.BanReason = &reason
			}
		}
		if update.Priority != nil {
			fallback.Priority = *update.Priority
		}
		if update.Weight != nil {
			fallback.Weight = *update.Weight
		}
		if update.AutoBan != nil {
			fallback.AutoBan = *update.AutoBan
		}
		after = &fallback
	}

	if syncErr := model.SyncDispatchRemoteChannelLocalState(
		channelID,
		downstream,
		remoteID,
		after.Name,
		&after.Status,
		after.BanReason,
		after.BanTime,
		after.UsedQuota,
		quotaPerUnit,
	); syncErr != nil {
		common.SysError(common.LogText("failed to sync local dispatch state after remote edit: %s", syncErr.Error()))
	}

	recordManageAudit(c, "channel.dispatch_remote_update", map[string]any{
		"id":                channelID,
		"downstream":        downstream,
		"remote_channel_id": remoteID,
		"changed_fields":    changedFields,
		"changes":           changes,
	})
	common.ApiSuccess(c, buildDispatchRemoteChannelResponse(channelID, downstream, after))
}

// RestoreDispatchRemoteChannel ensures a customer-site channel is enabled and
// immediately reconciles local dispatch status, settlement state, and usage.
// When the customer site is already enabled, no remote mutation is sent; when
// it is disabled, the channel is enabled (handling 3 -> 2 -> 1 transitions)
// before refreshing the local hub state.
func RestoreDispatchRemoteChannel(c *gin.Context) {
	channelID, downstream, remoteID, client, quotaPerUnit, ok := resolveDispatchRemoteClient(c)
	if !ok {
		return
	}
	defer client.Close()

	ctx := c.Request.Context()
	before, notFound, err := client.GetRemoteChannelBasic(ctx, remoteID)
	if err != nil {
		if errMsg := strings.TrimSpace(dispatcher.SafeFailure(err)); errMsg != "" {
			common.ApiError(c, common.NewMessage(errMsg))
			return
		}
		if notFound {
			common.ApiErrorT(c, "Downstream channel not found")
			return
		}
		common.ApiErrorT(c, "Failed to load downstream channel")
		return
	}

	after := before
	remoteMutated := false
	if before.Status != common.ChannelStatusEnabled {
		enabled := common.ChannelStatusEnabled
		res := client.UpdateRemoteChannelBasic(ctx, remoteID, dispatcher.RemoteChannelBasicUpdate{
			Status: &enabled,
		})
		if !res.OK {
			errMsg := strings.TrimSpace(res.Message)
			if errMsg == "" {
				errMsg = "Failed to restore enabled status on downstream channel"
			}
			common.ApiError(c, common.NewMessage(errMsg))
			return
		}
		remoteMutated = true
		var fetchErr error
		after, _, fetchErr = client.GetRemoteChannelBasic(ctx, remoteID)
		if fetchErr == nil && after != nil && after.Status == common.ChannelStatusManuallyDisabled {
			retryRes := client.UpdateRemoteChannelBasic(ctx, remoteID, dispatcher.RemoteChannelBasicUpdate{
				Status: &enabled,
			})
			if !retryRes.OK {
				errMsg := strings.TrimSpace(retryRes.Message)
				if errMsg == "" {
					errMsg = "Failed to restore enabled status on downstream channel"
				}
				common.ApiError(c, common.NewMessage(errMsg))
				return
			}
			after, _, fetchErr = client.GetRemoteChannelBasic(ctx, remoteID)
		}
		if fetchErr != nil || after == nil {
			fallback := *before
			fallback.Status = common.ChannelStatusEnabled
			fallback.BanReason = nil
			fallback.BanTime = nil
			after = &fallback
		}
	}

	if syncErr := model.SyncDispatchRemoteChannelLocalState(
		channelID,
		downstream,
		remoteID,
		after.Name,
		&after.Status,
		after.BanReason,
		after.BanTime,
		after.UsedQuota,
		quotaPerUnit,
	); syncErr != nil {
		common.SysError(common.LogText("failed to sync local dispatch state after remote restore: %s", syncErr.Error()))
		common.ApiErrorT(c, "Failed to sync local dispatch state")
		return
	}

	if after.Status != common.ChannelStatusEnabled {
		common.ApiErrorT(c, "Downstream channel remained disabled after enable request")
		return
	}

	auditParams := map[string]any{
		"id":                channelID,
		"downstream":        downstream,
		"remote_channel_id": remoteID,
		"before_status":     before.Status,
		"after_status":      after.Status,
		"remote_mutated":    remoteMutated,
	}
	if after.UsedQuota != nil {
		auditParams["used_quota"] = *after.UsedQuota
	}
	recordManageAudit(c, "channel.dispatch_remote_restore", auditParams)
	common.ApiSuccess(c, buildDispatchRemoteChannelResponse(channelID, downstream, after))
}
