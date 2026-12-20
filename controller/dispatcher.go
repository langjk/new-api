package controller

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service/dispatcher"
	"github.com/gin-gonic/gin"
)

func GetDispatcherConfig(c *gin.Context) {
	cfg, err := model.GetDispatchConfig()
	if err != nil {
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to load dispatcher configuration"))
		return
	}
	var status dispatcher.RuntimeStatus
	if runner := dispatcher.Global(); runner != nil {
		status = runner.Status()
	} else {
		counts, _ := model.DispatchStatusCounts()
		if counts == nil {
			counts = map[string]int64{}
		}
		status = dispatcher.RuntimeStatus{Enabled: cfg.Enabled, Counts: counts}
	}
	common.ApiSuccess(c, gin.H{
		"config": model.RedactDispatchConfig(cfg),
		"status": status,
	})
}

func UpdateDispatcherConfig(c *gin.Context) {
	var cfg model.DispatchConfig
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2<<20)
	if err := common.DecodeJson(c.Request.Body, &cfg); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	saved, err := model.SaveDispatchConfig(cfg, true)
	if err != nil {
		switch {
		case errors.Is(err, model.ErrDispatchConfigInvalid):
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage(model.ErrDispatchConfigInvalid.Error()))
		case errors.Is(err, model.ErrDispatchConfigConflict):
			common.ApiErrorStatus(c, http.StatusConflict, common.NewMessage(model.ErrDispatchConfigConflict.Error()))
		default:
			common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to save dispatcher configuration"))
		}
		return
	}
	if runner := dispatcher.Global(); runner != nil {
		runner.ReloadConfig()
	}
	downstreamWhitelistOverrides := 0
	for _, ds := range saved.Downstreams {
		downstreamWhitelistOverrides += len(ds.ModelWhitelists)
	}
	recordManageAudit(c, "dispatcher.config_update", map[string]any{
		"enabled":                        saved.Enabled,
		"downstreams":                    len(saved.Downstreams),
		"revision":                       saved.Revision,
		"global_model_whitelist_types":   len(saved.ModelWhitelists),
		"downstream_model_whitelist_cnt": downstreamWhitelistOverrides,
	})
	common.ApiSuccess(c, gin.H{
		"config": model.RedactDispatchConfig(saved),
	})
}

func GetDispatcherStatus(c *gin.Context) {
	if runner := dispatcher.Global(); runner != nil {
		common.ApiSuccess(c, runner.Status())
		return
	}
	cfg, err := model.GetDispatchConfig()
	if err != nil {
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to load dispatcher status"))
		return
	}
	counts, _ := model.DispatchStatusCounts()
	if counts == nil {
		counts = map[string]int64{}
	}
	common.ApiSuccess(c, dispatcher.RuntimeStatus{
		Enabled: cfg.Enabled,
		Running: false,
		Counts:  counts,
	})
}

func GetDispatcherSyncLogs(c *gin.Context) {
	if c.GetInt("role") < common.RoleRootUser {
		common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("Unauthorized, insufficient privileges"))
		return
	}
	syncType := strings.TrimSpace(c.Query("sync_type"))
	switch syncType {
	case "", model.DispatchSyncTypeUsage, model.DispatchSyncTypeManUsage, model.DispatchSyncTypeDashboard:
	default:
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	status := strings.TrimSpace(c.Query("status"))
	switch status {
	case "", model.DispatchSyncStatusSuccess, model.DispatchSyncStatusPartial, model.DispatchSyncStatusFailed:
	default:
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	triggerSource := strings.TrimSpace(c.Query("trigger_source"))
	switch triggerSource {
	case "", model.DispatchSyncTriggerScheduled, model.DispatchSyncTriggerManual:
	default:
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	var startTime, endTime int64
	if raw := strings.TrimSpace(c.Query("start_timestamp")); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || v < 0 {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
			return
		}
		startTime = v
	}
	if raw := strings.TrimSpace(c.Query("end_timestamp")); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || v < 0 {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
			return
		}
		endTime = v
	}
	if startTime > 0 && endTime > 0 && startTime > endTime {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}

	pageInfo := common.GetPageQuery(c)
	pageSize := min(pageInfo.GetPageSize(), 100)
	pageInfo.PageSize = pageSize
	items, total, err := model.GetDispatchSyncLogs(model.DispatchSyncLogFilter{
		SyncType:      syncType,
		Status:        status,
		TriggerSource: triggerSource,
		StartTime:     startTime,
		EndTime:       endTime,
	}, pageInfo.GetStartIdx(), pageSize)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to load sync logs"))
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(items)
	common.ApiSuccess(c, pageInfo)
}

// channelOwnerSyncLog is the per-channel sync log row shown to a non-root
// channel owner. Like redactChannelDispatchInfo it lists each field it carries:
// downstream channel names, raw fetch errors, sync details and the root-only
// sync run id are left out, so a field added to the stored log stays root-only
// until it is listed here. The ban reason is shown so owners can see why a
// downstream disabled their channel.
type channelOwnerSyncLog struct {
	Id                    int    `json:"id"`
	SyncType              string `json:"sync_type"`
	TriggerSource         string `json:"trigger_source"`
	SyncedAt              int64  `json:"synced_at"`
	ChannelId             int    `json:"channel_id"`
	ChannelName           string `json:"channel_name"`
	CreatorUsername       string `json:"creator_username,omitempty"`
	CreatorParentUsername string `json:"creator_parent_username,omitempty"`
	Downstream            string `json:"downstream"`
	DownstreamGroup       string `json:"downstream_group"`
	RemoteChannelId       int    `json:"remote_channel_id"`
	SourceTable           string `json:"source_table"`
	Status                string `json:"status"`
	Event                 string `json:"event"`
	PrevUsedQuota         *int64 `json:"prev_used_quota"`
	UsedQuota             *int64 `json:"used_quota"`
	DeltaQuota            int64  `json:"delta_quota"`
	RemoteStatus          *int   `json:"remote_status"`
	BanReason             string `json:"ban_reason"`
	BanTime               *int64 `json:"ban_time"`
	ErrorMessage          string `json:"error_message"`
}

// GetDispatcherChannelSyncLogs lists per-channel sync logs. Root sees every
// row in full; other admins see only rows of channels they created, as
// channelOwnerSyncLog.
func GetDispatcherChannelSyncLogs(c *gin.Context) {
	isRoot := c.GetInt("role") >= common.RoleRootUser
	if !isRoot && (c.GetInt("role") < common.RoleAdminUser || c.GetInt("id") <= 0) {
		common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("Unauthorized, insufficient privileges"))
		return
	}
	filter := model.DispatchChannelSyncLogFilter{
		SyncType:        strings.TrimSpace(c.Query("sync_type")),
		TriggerSource:   strings.TrimSpace(c.Query("trigger_source")),
		Status:          strings.TrimSpace(c.Query("status")),
		Event:           strings.TrimSpace(c.Query("event")),
		Downstream:      strings.TrimSpace(c.Query("downstream")),
		DownstreamGroup: strings.TrimSpace(c.Query("downstream_group")),
		SourceTable:     strings.TrimSpace(c.Query("source_table")),
		Keyword:         strings.TrimSpace(c.Query("keyword")),
	}
	switch filter.SyncType {
	case "", model.DispatchSyncTypeUsage, model.DispatchSyncTypeManUsage:
	default:
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	switch filter.TriggerSource {
	case "", model.DispatchSyncTriggerScheduled, model.DispatchSyncTriggerManual:
	default:
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	switch filter.Status {
	case "", model.DispatchSyncStatusSuccess, model.DispatchSyncStatusFailed:
	default:
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	switch filter.SourceTable {
	case "", "dispatch", "dispatch_history":
	default:
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	switch filter.Event {
	case "",
		model.DispatchChannelEventQuotaChanged,
		model.DispatchChannelEventMarkedDead,
		model.DispatchChannelEventReactivated,
		model.DispatchChannelEventSettled,
		model.DispatchChannelEventFinalized,
		model.DispatchChannelEventBanUpdated,
		model.DispatchChannelEventBanRecheck,
		model.DispatchChannelEventPostBanMonitor,
		model.DispatchChannelEventFetchFailed:
	default:
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	if len(filter.Downstream) > 64 || len(filter.DownstreamGroup) > 191 || len(filter.Keyword) > 128 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	if isRoot {
		if raw := strings.TrimSpace(c.Query("sync_log_id")); raw != "" {
			v, err := strconv.Atoi(raw)
			if err != nil || v <= 0 {
				common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
				return
			}
			filter.SyncLogId = v
		}
	}
	if raw := strings.TrimSpace(c.Query("remote_status")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || (v != 1 && v != 2 && v != 3) {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
			return
		}
		filter.RemoteStatus = &v
	}
	if raw := strings.TrimSpace(c.Query("channel_id")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v <= 0 {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
			return
		}
		filter.ChannelId = v
	}
	if raw := strings.TrimSpace(c.Query("remote_channel_id")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v <= 0 {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
			return
		}
		filter.RemoteChannelId = v
	}
	if raw := strings.ToLower(strings.TrimSpace(c.Query("only_delta"))); raw == "true" || raw == "1" {
		filter.OnlyDelta = true
	}
	if raw := strings.TrimSpace(c.Query("start_timestamp")); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || v < 0 {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
			return
		}
		filter.StartTime = v
	}
	if raw := strings.TrimSpace(c.Query("end_timestamp")); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || v < 0 {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
			return
		}
		filter.EndTime = v
	}
	if filter.StartTime > 0 && filter.EndTime > 0 && filter.StartTime > filter.EndTime {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}

	if !isRoot {
		filter.OwnerId = c.GetInt("id")
	}

	primaryVendor := strings.TrimSpace(c.Query("creator_parent_username"))
	secondaryVendor := strings.TrimSpace(c.Query("creator_username"))
	if len(primaryVendor) > 64 || len(secondaryVendor) > 64 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	if primaryVendor != "" || secondaryVendor != "" {
		creatorIDs, active, resolveErr := model.ResolveVendorFilterUserIDs(primaryVendor, secondaryVendor)
		if resolveErr != nil {
			common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to load sync logs"))
			return
		}
		if active {
			filter.CreatorIds = creatorIDs
			filter.ForceEmpty = len(creatorIDs) == 0
		}
	}

	pageInfo := common.GetPageQuery(c)
	pageSize := min(pageInfo.GetPageSize(), 100)
	pageInfo.PageSize = pageSize
	items, total, summary, err := model.GetDispatchChannelSyncLogs(filter, pageInfo.GetStartIdx(), pageSize)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to load sync logs"))
		return
	}

	channelIDs := make([]int, 0, len(items))
	for _, item := range items {
		if item.ChannelId > 0 {
			channelIDs = append(channelIDs, item.ChannelId)
		}
	}
	channelOwners := map[int]model.UserParentSummary{}
	if resolved, resolveErr := model.ResolveChannelOwners(channelIDs); resolveErr == nil {
		channelOwners = resolved
	}

	if !isRoot {
		// Configured downstreams the owner has no logs on stay hidden.
		downstreams, err := model.DispatchChannelSyncLogDownstreams(filter.OwnerId)
		if err != nil {
			common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to load sync logs"))
			return
		}
		ownerItems := make([]channelOwnerSyncLog, 0, len(items))
		for _, item := range items {
			errorMessage := ""
			if item.Status == model.DispatchSyncStatusFailed {
				errorMessage = "Failed to fetch downstream channel stats"
			}
			owner := channelOwners[item.ChannelId]
			ownerItems = append(ownerItems, channelOwnerSyncLog{
				Id:                    item.Id,
				SyncType:              item.SyncType,
				TriggerSource:         item.TriggerSource,
				SyncedAt:              item.SyncedAt,
				ChannelId:             item.ChannelId,
				ChannelName:           item.ChannelName,
				CreatorUsername:       owner.Username,
				CreatorParentUsername: owner.ParentUsername,
				Downstream:            item.Downstream,
				DownstreamGroup:       item.DownstreamGroup,
				RemoteChannelId:       item.RemoteChannelId,
				SourceTable:           item.SourceTable,
				Status:                item.Status,
				Event:                 item.Event,
				PrevUsedQuota:         item.PrevUsedQuota,
				UsedQuota:             item.UsedQuota,
				DeltaQuota:            item.DeltaQuota,
				RemoteStatus:          item.RemoteStatus,
				BanReason:             item.BanReason,
				BanTime:               item.BanTime,
				ErrorMessage:          errorMessage,
			})
		}
		creatorUsernames, creatorParents, _ := model.ListVendorOptions(filter.OwnerId)
		common.ApiSuccess(c, gin.H{
			"page":              pageInfo.Page,
			"page_size":         pageSize,
			"total":             total,
			"items":             ownerItems,
			"summary":           summary,
			"downstreams":       downstreams,
			"creator_usernames": creatorUsernames,
			"creator_parents":   creatorParents,
		})
		return
	}

	for i := range items {
		owner := channelOwners[items[i].ChannelId]
		items[i].CreatorUsername = owner.Username
		items[i].CreatorParentUsername = owner.ParentUsername
	}

	downstreams := make([]string, 0)
	if cfg, cfgErr := model.GetDispatchConfig(); cfgErr == nil {
		for _, ds := range cfg.Downstreams {
			if ds.Name != "" {
				downstreams = append(downstreams, ds.Name)
			}
		}
	}
	creatorUsernames, creatorParents, _ := model.ListVendorOptions(0)

	common.ApiSuccess(c, gin.H{
		"page":              pageInfo.Page,
		"page_size":         pageSize,
		"total":             total,
		"items":             items,
		"summary":           summary,
		"downstreams":       downstreams,
		"creator_usernames": creatorUsernames,
		"creator_parents":   creatorParents,
	})
}

func GetDispatcherPushLogs(c *gin.Context) {
	if c.GetInt("role") < common.RoleRootUser {
		common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("Unauthorized, insufficient privileges"))
		return
	}
	filter := model.DispatchPushLogFilter{
		Action:          strings.TrimSpace(c.Query("action")),
		Event:           strings.TrimSpace(c.Query("event")),
		Status:          strings.TrimSpace(c.Query("status")),
		TriggerSource:   strings.TrimSpace(c.Query("trigger_source")),
		Downstream:      strings.TrimSpace(c.Query("downstream")),
		DownstreamGroup: strings.TrimSpace(c.Query("downstream_group")),
		Keyword:         strings.TrimSpace(c.Query("keyword")),
	}
	switch filter.Action {
	case "",
		model.DispatchPushActionCreate,
		model.DispatchPushActionUpdateGroup,
		model.DispatchPushActionRepush,
		model.DispatchPushActionBind:
	default:
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	switch filter.Event {
	case "",
		model.DispatchPushEventCreated,
		model.DispatchPushEventDeduplicated,
		model.DispatchPushEventRecovered,
		model.DispatchPushEventGroupUpdated,
		model.DispatchPushEventRepushReset,
		model.DispatchPushEventBound,
		model.DispatchPushEventRetry,
		model.DispatchPushEventExhausted,
		model.DispatchPushEventArchived,
		model.DispatchPushEventBlocked,
		model.DispatchPushEventBindFailed:
	default:
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	switch filter.Status {
	case "",
		model.DispatchPushStatusSuccess,
		model.DispatchPushStatusRetry,
		model.DispatchPushStatusFailed,
		model.DispatchPushStatusSkipped:
	default:
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	switch filter.TriggerSource {
	case "", model.DispatchSyncTriggerScheduled, model.DispatchSyncTriggerManual:
	default:
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	if len(filter.Downstream) > 64 || len(filter.DownstreamGroup) > 191 || len(filter.Keyword) > 128 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	if raw := strings.TrimSpace(c.Query("channel_id")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v <= 0 {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
			return
		}
		filter.ChannelId = v
	}
	if raw := strings.TrimSpace(c.Query("remote_channel_id")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v <= 0 {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
			return
		}
		filter.RemoteChannelId = v
	}
	if raw := strings.TrimSpace(c.Query("start_timestamp")); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || v < 0 {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
			return
		}
		filter.StartTime = v
	}
	if raw := strings.TrimSpace(c.Query("end_timestamp")); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || v < 0 {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
			return
		}
		filter.EndTime = v
	}
	if filter.StartTime > 0 && filter.EndTime > 0 && filter.StartTime > filter.EndTime {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	primaryVendor := strings.TrimSpace(c.Query("creator_parent_username"))
	secondaryVendor := strings.TrimSpace(c.Query("creator_username"))
	if len(primaryVendor) > 64 || len(secondaryVendor) > 64 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	if primaryVendor != "" || secondaryVendor != "" {
		creatorIDs, active, resolveErr := model.ResolveVendorFilterUserIDs(primaryVendor, secondaryVendor)
		if resolveErr != nil {
			common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to load push logs"))
			return
		}
		if active {
			filter.CreatorIds = creatorIDs
			filter.ForceEmpty = len(creatorIDs) == 0
		}
	}

	pageInfo := common.GetPageQuery(c)
	pageSize := min(pageInfo.GetPageSize(), 100)
	pageInfo.PageSize = pageSize
	items, total, summary, err := model.GetDispatchPushLogs(filter, pageInfo.GetStartIdx(), pageSize)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to load push logs"))
		return
	}
	pushChannelIDs := make([]int, 0, len(items))
	for _, item := range items {
		if item.ChannelId > 0 {
			pushChannelIDs = append(pushChannelIDs, item.ChannelId)
		}
	}
	if owners, resolveErr := model.ResolveChannelOwners(pushChannelIDs); resolveErr == nil {
		for i := range items {
			owner := owners[items[i].ChannelId]
			items[i].CreatorUsername = owner.Username
			items[i].CreatorParentUsername = owner.ParentUsername
		}
	}

	downstreams := make([]string, 0)
	if cfg, cfgErr := model.GetDispatchConfig(); cfgErr == nil {
		for _, ds := range cfg.Downstreams {
			if ds.Name != "" {
				downstreams = append(downstreams, ds.Name)
			}
		}
	}
	creatorUsernames, creatorParents, _ := model.ListVendorOptions(0)

	common.ApiSuccess(c, gin.H{
		"page":              pageInfo.Page,
		"page_size":         pageSize,
		"total":             total,
		"items":             items,
		"summary":           summary,
		"downstreams":       downstreams,
		"creator_usernames": creatorUsernames,
		"creator_parents":   creatorParents,
	})
}

func TriggerDispatcherAction(c *gin.Context) {
	var req struct {
		Action string `json:"action"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	req.Action = strings.TrimSpace(req.Action)
	switch req.Action {
	case "tick", "usage_sync", "dashboard_sync", "group_sync", "azure_probe", "openai_probe", "rebuild_usage_totals", "settle_daily_statements":
	default:
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	runner := dispatcher.Global()
	if runner == nil {
		runner = dispatcher.NewRunner()
	}
	if err := runner.Trigger(c.Request.Context(), req.Action); err != nil {
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage(dispatcher.SafeFailure(err)))
		return
	}
	recordManageAudit(c, "dispatcher.trigger", map[string]any{"action": req.Action})
	common.ApiSuccess(c, runner.Status())
}

func TestDispatcherDownstream(c *gin.Context) {
	var input model.DispatchDownstreamConfig
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
	if err := common.DecodeJson(c.Request.Body, &input); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	input.Name = strings.TrimSpace(input.Name)
	input.BaseURL = strings.TrimRight(strings.TrimSpace(input.BaseURL), "/")
	if input.AuthMode == "" {
		input.AuthMode = "token"
	}
	// If testing an existing saved downstream without re-entering its token, reuse the stored token
	// only when BaseURL, Proxy, and AuthMode match the saved configuration, preventing credential exfiltration.
	if input.Token == "" && input.TokenConfigured && input.Name != "" {
		if cfg, err := model.GetDispatchConfig(); err == nil {
			if existing, ok := cfg.DownstreamMap()[input.Name]; ok {
				savedBaseURL := strings.TrimRight(strings.TrimSpace(existing.BaseURL), "/")
				if input.BaseURL != "" && input.BaseURL != savedBaseURL {
					common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Token is required when changing the downstream base URL"))
					return
				}
				if input.BaseURL == "" {
					input.BaseURL = savedBaseURL
				}
				savedProxy := strings.TrimSpace(existing.Proxy)
				submittedProxy := strings.TrimSpace(input.Proxy)
				if submittedProxy != "" && submittedProxy != savedProxy {
					common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Token is required when changing the downstream base URL"))
					return
				}
				input.Proxy = savedProxy
				savedAuthMode := strings.TrimSpace(existing.AuthMode)
				if savedAuthMode == "" {
					savedAuthMode = "token"
				}
				if input.AuthMode != savedAuthMode {
					common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Token is required when changing the downstream base URL"))
					return
				}
				input.Token = existing.Token
			}
		}
	}
	if input.BaseURL == "" || input.Token == "" {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Base URL and token are required"))
		return
	}
	client, err := dispatcher.NewDownstreamClient(input)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage(dispatcher.SafeFailure(err)))
		return
	}
	defer client.Close()
	latencyMs, groupCount, errMsg := client.TestConnection(c.Request.Context())
	common.ApiSuccess(c, gin.H{
		"reachable":   errMsg == "",
		"latency_ms":  latencyMs,
		"group_count": groupCount,
		"message":     errMsg,
	})
}

func ImportDispatcherConfigYAML(c *gin.Context) {
	var input struct {
		YAML     string `json:"yaml"`
		Revision string `json:"revision"`
		Enable   bool   `json:"enable"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
	if err := common.DecodeJson(c.Request.Body, &input); err != nil || strings.TrimSpace(input.YAML) == "" {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	// HTTP imports never expand host environment variables to prevent secret exfiltration.
	cfg, err := dispatcher.ParseLegacyConfigYAML([]byte(input.YAML), false)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage(err.Error()))
		return
	}
	cfg.Revision = input.Revision
	cfg.Enabled = input.Enable
	saved, err := model.SaveDispatchConfig(cfg, false)
	if err != nil {
		switch {
		case errors.Is(err, model.ErrDispatchConfigInvalid):
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage(model.ErrDispatchConfigInvalid.Error()))
		case errors.Is(err, model.ErrDispatchConfigConflict):
			common.ApiErrorStatus(c, http.StatusConflict, common.NewMessage(model.ErrDispatchConfigConflict.Error()))
		default:
			common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to save dispatcher configuration"))
		}
		return
	}
	if runner := dispatcher.Global(); runner != nil {
		runner.ReloadConfig()
	}
	recordManageAudit(c, "dispatcher.config_import", map[string]any{
		"enabled":     saved.Enabled,
		"downstreams": len(saved.Downstreams),
		"revision":    saved.Revision,
	})
	common.ApiSuccess(c, gin.H{
		"config": model.RedactDispatchConfig(saved),
	})
}
