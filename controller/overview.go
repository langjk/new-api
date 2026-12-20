package controller

import (
	"cmp"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service/dispatcher"
	"github.com/gin-gonic/gin"
)

const (
	overviewAlertLimit    = 6
	overviewIncidentLimit = 5
	overviewWindowSeconds = int64(24 * 3600)
)

type hubOverviewChannels struct {
	Total            int `json:"total"`
	Enabled          int `json:"enabled"`
	AutoDisabled     int `json:"auto_disabled"`
	ManuallyDisabled int `json:"manually_disabled"`
	Staging          int `json:"staging"`
	Dead             int `json:"dead"`
	AzureTotal       int `json:"azure_total"`
	AzureProbed      int `json:"azure_probed"`
	OpenAITotal      int `json:"openai_total"`
	OpenAIProbed     int `json:"openai_probed"`
	AddedToday       int `json:"added_today"`
	AzureAddedToday  int `json:"azure_added_today"`
	OpenAIAddedToday int `json:"openai_added_today"`
}

type hubOverviewChannelAlert struct {
	Id                    int    `json:"id"`
	Name                  string `json:"name"`
	Type                  int    `json:"type"`
	Status                int    `json:"status"`
	Group                 string `json:"group"`
	TestTime              int64  `json:"test_time"`
	CreatedTime           int64  `json:"created_time"`
	CreatorUsername       string `json:"creator_username,omitempty"`
	CreatorParentUsername string `json:"creator_parent_username,omitempty"`
}

type hubOverviewConsumption struct {
	Available       bool   `json:"available"`
	TotalQuota      int64  `json:"total_quota"`
	RecentQuota     int64  `json:"recent_quota"`
	RecentAvailable bool   `json:"recent_available"`
	RecentStatus    string `json:"recent_status"`
	UpdatedAt       int64  `json:"updated_at"`
	WindowStart     int64  `json:"window_start"`
	WindowEnd       int64  `json:"window_end"`
	SourceCount     int    `json:"source_count"`
	SupplierCount   int    `json:"supplier_count,omitempty"`
	Error           string `json:"error"`
}

type hubOverviewDispatcher struct {
	Enabled             bool             `json:"enabled"`
	Running             bool             `json:"running"`
	Counts              map[string]int64 `json:"counts"`
	LastTickAt          int64            `json:"last_tick_at"`
	LastUsageSyncAt     int64            `json:"last_usage_sync_at"`
	LastManUsageSyncAt  int64            `json:"last_man_usage_sync_at"`
	LastDashboardSyncAt int64            `json:"last_dashboard_sync_at"`
	LastGroupSyncAt     int64            `json:"last_group_sync_at"`
	LastAzureProbeAt    int64            `json:"last_azure_probe_at"`
	LastOpenAIProbeAt   int64            `json:"last_openai_probe_at"`
	LastError           string           `json:"last_error"`
	DownstreamTotal     int              `json:"downstream_total"`
	DownstreamEnabled   int              `json:"downstream_enabled"`
}

type hubOverviewDownstream struct {
	Name           string `json:"name"`
	Enabled        bool   `json:"enabled"`
	StatisticsMode string `json:"statistics_mode"`
	UpdatedAt      int64  `json:"updated_at"`
	Error          string `json:"error"`
	Quota24h       int64  `json:"quota_24h"`
	Requests24h    int64  `json:"requests_24h"`
}

type hubOverviewAuditItem struct {
	EventId        string `json:"event_id"`
	CreatedAt      int64  `json:"created_at"`
	Severity       string `json:"severity"`
	Category       string `json:"category"`
	Action         string `json:"action"`
	Username       string `json:"username"`
	ParentUsername string `json:"parent_username,omitempty"`
	Route          string `json:"route"`
	Status         int    `json:"status"`
	Success        bool   `json:"success"`
}

type hubOverviewPushItem struct {
	Id              int    `json:"id"`
	PushedAt        int64  `json:"pushed_at"`
	ChannelId       int    `json:"channel_id"`
	ChannelName     string `json:"channel_name"`
	Downstream      string `json:"downstream"`
	DownstreamGroup string `json:"downstream_group"`
	Action          string `json:"action"`
	Status          string `json:"status"`
	Event           string `json:"event"`
	ErrorMessage    string `json:"error_message"`
}

type hubOverviewSyncItem struct {
	Id           int    `json:"id"`
	StartedAt    int64  `json:"started_at"`
	SyncType     string `json:"sync_type"`
	Status       string `json:"status"`
	TargetCount  int    `json:"target_count"`
	FailedCount  int    `json:"failed_count"`
	Summary      string `json:"summary"`
	ErrorMessage string `json:"error_message"`
}

type hubOverviewIncidents struct {
	AuditCritical24h   int64                  `json:"audit_critical_24h"`
	AuditHigh24h       int64                  `json:"audit_high_24h"`
	PushFailed24h      int64                  `json:"push_failed_24h"`
	PushRetry24h       int64                  `json:"push_retry_24h"`
	PushSuccess24h     int64                  `json:"push_success_24h"`
	SyncFailed24h      int64                  `json:"sync_failed_24h"`
	SyncPartial24h     int64                  `json:"sync_partial_24h"`
	RecentAuditAlerts  []hubOverviewAuditItem `json:"recent_audit_alerts"`
	RecentPushFailures []hubOverviewPushItem  `json:"recent_push_failures"`
	RecentSyncIssues   []hubOverviewSyncItem  `json:"recent_sync_issues"`
}

type hubOverviewPayload struct {
	Scope         string                    `json:"scope"`
	QuotaPerUnit  float64                   `json:"quota_per_unit"`
	Channels      hubOverviewChannels       `json:"channels"`
	Consumption   hubOverviewConsumption    `json:"consumption"`
	ChannelAlerts []hubOverviewChannelAlert `json:"channel_alerts"`
	Dispatcher    *hubOverviewDispatcher    `json:"dispatcher,omitempty"`
	Downstreams   []hubOverviewDownstream   `json:"downstreams,omitempty"`
	Incidents     *hubOverviewIncidents     `json:"incidents,omitempty"`
}

type channelOverviewRow struct {
	Id          int     `gorm:"column:id"`
	Name        string  `gorm:"column:name"`
	Type        int     `gorm:"column:type"`
	Status      int     `gorm:"column:status"`
	Group       string  `gorm:"column:group"`
	CreatedTime int64   `gorm:"column:created_time"`
	TestTime    int64   `gorm:"column:test_time"`
	AzureMeta   *string `gorm:"column:azure_meta"`
	OpenAIMeta  *string `gorm:"column:openai_meta"`
	CreatorId   int     `gorm:"column:creator_id"`
}

// GetHubOverview aggregates role-scoped operational summary data for the
// channel supply hub overview page. Non-root admins receive only their own
// channel health and consumption summary; root users also receive dispatcher
// status, downstream health, and 24-hour incident highlights.
func GetHubOverview(c *gin.Context) {
	role := c.GetInt("role")
	userID := c.GetInt("id")
	if role < common.RoleAdminUser || userID <= 0 {
		common.ApiErrorT(c, "Unauthorized, insufficient privileges")
		return
	}

	isRoot := role >= common.RoleRootUser
	now := time.Now().Unix()
	tzOffset := parseAnalyticsTimezoneOffset(c.Query("tz_offset"))
	todayStart := startOfDayWithOffset(now, tzOffset)
	todayEnd := todayStart + analyticsDaySeconds

	cfg := model.DefaultDispatchConfig()
	if model.DB != nil {
		if loaded, err := model.GetDispatchConfig(); err == nil {
			cfg = loaded
		}
	}

	channelsSummary, channelAlerts, err := loadOverviewChannels(isRoot, userID, cfg.UsageDeadGroup, todayStart, todayEnd)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	var visibleOwners []int
	if !isRoot {
		visibleOwners, err = model.SupervisedUserIDs(userID)
		if err != nil {
			common.ApiError(c, err)
			return
		}
	}
	consumption := loadOverviewConsumption(isRoot, visibleOwners, now)

	payload := hubOverviewPayload{
		Scope:         "own",
		QuotaPerUnit:  common.QuotaPerUnit,
		Channels:      channelsSummary,
		Consumption:   consumption,
		ChannelAlerts: channelAlerts,
	}
	if isRoot {
		payload.Scope = "all"
		payload.Dispatcher = loadOverviewDispatcher(cfg)
		payload.Downstreams = loadOverviewDownstreams(cfg, now)
		payload.Incidents = loadOverviewIncidents(now)
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    payload,
	})
}

func loadOverviewChannels(isRoot bool, userID int, deadGroup string, todayStart, todayEnd int64) (hubOverviewChannels, []hubOverviewChannelAlert, error) {
	var summary hubOverviewChannels
	alerts := make([]hubOverviewChannelAlert, 0)
	if model.DB == nil {
		return summary, alerts, nil
	}

	query := model.DB.Model(&model.Channel{})
	if !isRoot {
		query = model.WhereChannelOwnedBy(query, userID, true)
	}
	var rows []channelOverviewRow
	if err := query.Find(&rows).Error; err != nil {
		return summary, alerts, err
	}

	deadGroup = strings.TrimSpace(deadGroup)
	type alertCandidate struct {
		row       channelOverviewRow
		sortStamp int64
	}
	candidates := make([]alertCandidate, 0)

	for _, row := range rows {
		summary.Total++
		isDead := false
		hasNonDefault := false
		for part := range strings.SplitSeq(row.Group, ",") {
			name := strings.TrimSpace(part)
			if name == "" {
				continue
			}
			if deadGroup != "" && name == deadGroup {
				isDead = true
			}
			if name != "default" {
				hasNonDefault = true
			}
		}
		isStaging := !isDead && !hasNonDefault

		if row.CreatedTime >= todayStart && row.CreatedTime < todayEnd {
			summary.AddedToday++
			if row.Type == constant.ChannelTypeAzure {
				summary.AzureAddedToday++
			} else if row.Type == constant.ChannelTypeOpenAI {
				summary.OpenAIAddedToday++
			}
		}

		if row.Type == constant.ChannelTypeAzure {
			summary.AzureTotal++
			if row.AzureMeta != nil {
				trimmed := strings.TrimSpace(*row.AzureMeta)
				if trimmed != "" && trimmed != "[]" && trimmed != "null" {
					summary.AzureProbed++
				}
			}
		} else if row.Type == constant.ChannelTypeOpenAI {
			summary.OpenAITotal++
			if row.OpenAIMeta != nil {
				trimmed := strings.TrimSpace(*row.OpenAIMeta)
				if trimmed != "" && trimmed != "[]" && trimmed != "null" {
					summary.OpenAIProbed++
				}
			}
		}

		if isDead {
			summary.Dead++
			continue
		}

		switch row.Status {
		case common.ChannelStatusEnabled:
			summary.Enabled++
			if isStaging {
				summary.Staging++
			}
		case common.ChannelStatusAutoDisabled:
			summary.AutoDisabled++
			candidates = append(candidates, alertCandidate{
				row:       row,
				sortStamp: max(row.TestTime, row.CreatedTime),
			})
		case common.ChannelStatusManuallyDisabled:
			summary.ManuallyDisabled++
		}
	}

	slices.SortFunc(candidates, func(a, b alertCandidate) int {
		if a.sortStamp != b.sortStamp {
			return cmp.Compare(b.sortStamp, a.sortStamp)
		}
		return cmp.Compare(b.row.Id, a.row.Id)
	})
	if len(candidates) > overviewAlertLimit {
		candidates = candidates[:overviewAlertLimit]
	}

	creatorOwners := map[int]model.UserParentSummary{}
	if len(candidates) > 0 {
		ids := make([]int, 0, len(candidates))
		for _, candidate := range candidates {
			if candidate.row.CreatorId > 0 && (isRoot || candidate.row.CreatorId != userID) {
				ids = append(ids, candidate.row.CreatorId)
			}
		}
		if len(ids) > 0 {
			if resolved, err := model.ResolveUserParents(ids); err == nil {
				creatorOwners = resolved
			}
		}
	}

	for _, candidate := range candidates {
		item := hubOverviewChannelAlert{
			Id:          candidate.row.Id,
			Name:        candidate.row.Name,
			Type:        candidate.row.Type,
			Status:      candidate.row.Status,
			Group:       candidate.row.Group,
			TestTime:    candidate.row.TestTime,
			CreatedTime: candidate.row.CreatedTime,
		}
		if isRoot || candidate.row.CreatorId != userID {
			owner := creatorOwners[candidate.row.CreatorId]
			item.CreatorUsername = owner.Username
			item.CreatorParentUsername = owner.ParentUsername
		}
		alerts = append(alerts, item)
	}
	return summary, alerts, nil
}

// loadOverviewConsumption sums every owner's usage for root and only the
// usage of visibleOwners for everyone else.
func loadOverviewConsumption(isRoot bool, visibleOwners []int, now int64) hubOverviewConsumption {
	if model.IsDispatchUsageLedgerReady() {
		var ownerFilter []int
		if !isRoot {
			ownerFilter = visibleOwners
		}
		totalRows, maxUpdatedAt, err := model.LoadDispatchUsageTotals(ownerFilter)
		if err != nil {
			return hubOverviewConsumption{Available: false}
		}
		windowStart := now - 300
		windowEnd := now
		recentRows, err := model.LoadDispatchUsageSyncLogDeltas(windowStart, windowEnd, ownerFilter)
		if err != nil {
			return hubOverviewConsumption{Available: false}
		}
		var totalQuota, recentQuota int64
		sources := make(map[string]struct{})
		suppliers := make(map[int]struct{})
		for _, row := range totalRows {
			if !addChannelUsageAmount(&totalQuota, row.Quota) {
				return hubOverviewConsumption{Available: false}
			}
			if row.Source != "" {
				sources[row.Source] = struct{}{}
			}
			if isRoot && row.UserId > 0 {
				suppliers[row.UserId] = struct{}{}
			}
		}
		for _, row := range recentRows {
			if !addChannelUsageAmount(&recentQuota, row.Quota) {
				return hubOverviewConsumption{Available: false}
			}
			if row.Source != "" {
				sources[row.Source] = struct{}{}
			}
			if isRoot && row.UserId > 0 {
				suppliers[row.UserId] = struct{}{}
			}
		}
		result := hubOverviewConsumption{
			Available:       true,
			TotalQuota:      totalQuota,
			RecentQuota:     recentQuota,
			RecentAvailable: true,
			RecentStatus:    "",
			UpdatedAt:       max(maxUpdatedAt, now),
			WindowStart:     windowStart,
			WindowEnd:       windowEnd,
			SourceCount:     len(sources),
			Error:           "",
		}
		if isRoot {
			result.SupplierCount = len(suppliers)
		}
		return result
	}

	type snapshotPayload struct {
		Metric      string              `json:"metric"`
		UpdatedAt   int64               `json:"updated_at"`
		WindowStart int64               `json:"window_start"`
		WindowEnd   int64               `json:"window_end"`
		Error       string              `json:"error"`
		RecentError string              `json:"recent_error"`
		Rows        []channelUsageGroup `json:"rows"`
	}

	var data *snapshotPayload
	if model.DB != nil {
		if rawDB, err := model.GetDispatchSnapshot(model.DispatchSnapshotChannelTotals); err == nil && rawDB != "" {
			var parsed snapshotPayload
			if common.UnmarshalJsonStr(rawDB, &parsed) == nil && parsed.UpdatedAt > 0 {
				data = &parsed
			}
		}
	}
	if data == nil {
		path := os.Getenv("DOWNSTREAM_USAGE_SNAPSHOT")
		if path == "" {
			path = "/data/downstream-usage.json"
		}
		if raw, err := os.ReadFile(path); err == nil {
			var snapshot struct {
				Totals *snapshotPayload `json:"channel_totals"`
			}
			if common.Unmarshal(raw, &snapshot) == nil && snapshot.Totals != nil && snapshot.Totals.UpdatedAt > 0 {
				data = snapshot.Totals
			}
		}
	}
	if data == nil {
		return hubOverviewConsumption{Available: false}
	}

	var totalQuota, recentQuota int64
	sources := make(map[string]struct{})
	suppliers := make(map[int]struct{})
	for _, row := range data.Rows {
		if !isRoot && !slices.Contains(visibleOwners, row.UserID) {
			continue
		}
		if row.Quota < 0 || row.RecentQuota < 0 {
			return hubOverviewConsumption{Available: false}
		}
		if !addChannelUsageAmount(&totalQuota, row.Quota) || !addChannelUsageAmount(&recentQuota, row.RecentQuota) {
			return hubOverviewConsumption{Available: false}
		}
		if row.Source != "" {
			sources[row.Source] = struct{}{}
		}
		if isRoot && row.UserID > 0 {
			suppliers[row.UserID] = struct{}{}
		}
	}

	errorText, recentErrorText := data.Error, data.RecentError
	if !isRoot {
		if errorText != "" {
			errorText = "sync_failed"
		}
		if recentErrorText != "" && recentErrorText != "awaiting_baseline" && recentErrorText != "counter_changed" && recentErrorText != "sampling_gap" {
			recentErrorText = "sync_failed"
		}
	}

	windowSpan := data.WindowEnd - data.WindowStart
	recentAvailable := data.Metric == "channel_sync_delta" &&
		data.Error == "" &&
		data.RecentError == "" &&
		windowSpan >= 240 &&
		windowSpan <= 360 &&
		now >= data.WindowEnd &&
		now-data.WindowEnd <= 900

	recentStatus := recentErrorText
	if !recentAvailable && recentStatus == "" {
		recentStatus = "stale"
	}

	result := hubOverviewConsumption{
		Available:       true,
		TotalQuota:      totalQuota,
		RecentQuota:     recentQuota,
		RecentAvailable: recentAvailable,
		RecentStatus:    recentStatus,
		UpdatedAt:       data.UpdatedAt,
		WindowStart:     data.WindowStart,
		WindowEnd:       data.WindowEnd,
		SourceCount:     len(sources),
		Error:           errorText,
	}
	if isRoot {
		result.SupplierCount = len(suppliers)
	}
	return result
}

func loadOverviewDispatcher(cfg model.DispatchConfig) *hubOverviewDispatcher {
	var status dispatcher.RuntimeStatus
	if runner := dispatcher.Global(); runner != nil {
		status = runner.Status()
	} else {
		counts := map[string]int64{}
		if model.DB != nil {
			if loaded, err := model.DispatchStatusCounts(); err == nil && loaded != nil {
				counts = loaded
			}
		}
		status = dispatcher.RuntimeStatus{
			Enabled: cfg.Enabled,
			Running: false,
			Counts:  counts,
		}
	}
	if status.Counts == nil {
		status.Counts = map[string]int64{}
	}

	enabledDownstreams := 0
	for _, ds := range cfg.Downstreams {
		if ds.Enabled {
			enabledDownstreams++
		}
	}

	return &hubOverviewDispatcher{
		Enabled:             status.Enabled,
		Running:             status.Running,
		Counts:              status.Counts,
		LastTickAt:          status.LastTickAt,
		LastUsageSyncAt:     status.LastUsageSyncAt,
		LastManUsageSyncAt:  status.LastManUsageSyncAt,
		LastDashboardSyncAt: status.LastDashboardSyncAt,
		LastGroupSyncAt:     status.LastGroupSyncAt,
		LastAzureProbeAt:    status.LastAzureProbeAt,
		LastOpenAIProbeAt:   status.LastOpenAIProbeAt,
		LastError:           status.LastError,
		DownstreamTotal:     len(cfg.Downstreams),
		DownstreamEnabled:   enabledDownstreams,
	}
}

func loadOverviewDownstreams(cfg model.DispatchConfig, now int64) []hubOverviewDownstream {
	var sites []downstreamUsageSite
	loaded := false
	if model.DB != nil {
		if raw, err := model.GetDispatchSnapshot(model.DispatchSnapshotSites); err == nil && raw != "" {
			if common.UnmarshalJsonStr(raw, &sites) == nil {
				loaded = true
			}
		}
	}
	if !loaded {
		path := os.Getenv("DOWNSTREAM_USAGE_SNAPSHOT")
		if path == "" {
			path = "/data/downstream-usage.json"
		}
		if raw, err := os.ReadFile(path); err == nil {
			var snapshot struct {
				Sites []downstreamUsageSite `json:"sites"`
			}
			if common.Unmarshal(raw, &snapshot) == nil {
				sites = snapshot.Sites
			}
		}
	}

	since := now - overviewWindowSeconds
	siteByName := make(map[string]downstreamUsageSite, len(sites))
	for _, site := range sites {
		siteByName[site.Name] = site
	}

	summarizeSite := func(site downstreamUsageSite) (int64, int64) {
		var quota24h, req24h int64
		for _, pt := range site.Data {
			if pt.CreatedAt >= since && pt.CreatedAt <= now+3600 {
				quota24h += pt.Quota
				req24h += pt.Count
			}
		}
		return quota24h, req24h
	}

	result := make([]hubOverviewDownstream, 0, len(cfg.Downstreams)+len(sites))
	seen := make(map[string]bool, len(cfg.Downstreams))
	for _, ds := range cfg.Downstreams {
		seen[ds.Name] = true
		item := hubOverviewDownstream{
			Name:           ds.Name,
			Enabled:        ds.Enabled,
			StatisticsMode: ds.StatisticsMode,
		}
		if site, ok := siteByName[ds.Name]; ok {
			item.UpdatedAt = site.UpdatedAt
			item.Error = site.Error
			item.Quota24h, item.Requests24h = summarizeSite(site)
		}
		result = append(result, item)
	}

	extraNames := make([]string, 0)
	for name := range siteByName {
		if !seen[name] {
			extraNames = append(extraNames, name)
		}
	}
	slices.Sort(extraNames)
	for _, name := range extraNames {
		site := siteByName[name]
		quota24h, req24h := summarizeSite(site)
		result = append(result, hubOverviewDownstream{
			Name:        site.Name,
			Enabled:     true,
			UpdatedAt:   site.UpdatedAt,
			Error:       site.Error,
			Quota24h:    quota24h,
			Requests24h: req24h,
		})
	}
	return result
}

func loadOverviewIncidents(now int64) *hubOverviewIncidents {
	since := now - overviewWindowSeconds
	incidents := &hubOverviewIncidents{
		RecentAuditAlerts:  make([]hubOverviewAuditItem, 0),
		RecentPushFailures: make([]hubOverviewPushItem, 0),
		RecentSyncIssues:   make([]hubOverviewSyncItem, 0),
	}

	if model.LOG_DB != nil {
		alertLogs, alertTotal, err := model.GetAuditLogs(model.AuditLogFilter{
			Severities:     []string{model.AuditSeverityCritical, model.AuditSeverityHigh},
			StartTimestamp: since,
		}, 0, overviewIncidentLimit, common.RoleRootUser)
		if err == nil {
			_, criticalTotal, critErr := model.GetAuditLogs(model.AuditLogFilter{
				Severities:     []string{model.AuditSeverityCritical},
				StartTimestamp: since,
			}, 0, 1, common.RoleRootUser)
			if critErr == nil {
				incidents.AuditCritical24h = criticalTotal
				incidents.AuditHigh24h = max(0, alertTotal-criticalTotal)
			} else {
				incidents.AuditHigh24h = alertTotal
			}
			auditUserIDs := make([]int, 0, len(alertLogs))
			for _, entry := range alertLogs {
				if entry.UserId > 0 {
					auditUserIDs = append(auditUserIDs, entry.UserId)
				}
			}
			auditOwners := map[int]model.UserParentSummary{}
			if resolved, resolveErr := model.ResolveUserParents(auditUserIDs); resolveErr == nil {
				auditOwners = resolved
			}
			for _, entry := range alertLogs {
				incidents.RecentAuditAlerts = append(incidents.RecentAuditAlerts, hubOverviewAuditItem{
					EventId:        entry.EventId,
					CreatedAt:      entry.CreatedAt,
					Severity:       entry.Severity,
					Category:       entry.Category,
					Action:         entry.Action,
					Username:       entry.Username,
					ParentUsername: auditOwners[entry.UserId].ParentUsername,
					Route:          entry.Route,
					Status:         entry.Status,
					Success:        entry.Success,
				})
			}
		}
	}

	if model.DB != nil {
		_, _, pushSummary, err := model.GetDispatchPushLogs(model.DispatchPushLogFilter{
			StartTime: since,
		}, 0, 1)
		if err == nil {
			incidents.PushFailed24h = pushSummary.FailedCount
			incidents.PushRetry24h = pushSummary.RetryCount
			incidents.PushSuccess24h = pushSummary.SuccessCount
		}

		failedPushes, _, _, failErr := model.GetDispatchPushLogs(model.DispatchPushLogFilter{
			Status:    model.DispatchPushStatusFailed,
			StartTime: since,
		}, 0, overviewIncidentLimit)
		if failErr == nil {
			for _, row := range failedPushes {
				incidents.RecentPushFailures = append(incidents.RecentPushFailures, hubOverviewPushItem{
					Id:              row.Id,
					PushedAt:        row.PushedAt,
					ChannelId:       row.ChannelId,
					ChannelName:     row.ChannelName,
					Downstream:      row.Downstream,
					DownstreamGroup: row.DownstreamGroup,
					Action:          row.Action,
					Status:          row.Status,
					Event:           row.Event,
					ErrorMessage:    row.ErrorMessage,
				})
			}
		}
		if len(incidents.RecentPushFailures) < overviewIncidentLimit && incidents.PushRetry24h > 0 {
			remaining := overviewIncidentLimit - len(incidents.RecentPushFailures)
			retryPushes, _, _, retryErr := model.GetDispatchPushLogs(model.DispatchPushLogFilter{
				Status:    model.DispatchPushStatusRetry,
				StartTime: since,
			}, 0, remaining)
			if retryErr == nil {
				for _, row := range retryPushes {
					incidents.RecentPushFailures = append(incidents.RecentPushFailures, hubOverviewPushItem{
						Id:              row.Id,
						PushedAt:        row.PushedAt,
						ChannelId:       row.ChannelId,
						ChannelName:     row.ChannelName,
						Downstream:      row.Downstream,
						DownstreamGroup: row.DownstreamGroup,
						Action:          row.Action,
						Status:          row.Status,
						Event:           row.Event,
						ErrorMessage:    row.ErrorMessage,
					})
				}
			}
		}

		failedSyncs, failedSyncTotal, err := model.GetDispatchSyncLogs(model.DispatchSyncLogFilter{
			Status:    model.DispatchSyncStatusFailed,
			StartTime: since,
		}, 0, overviewIncidentLimit)
		if err == nil {
			incidents.SyncFailed24h = failedSyncTotal
		}
		partialSyncs, partialSyncTotal, partialErr := model.GetDispatchSyncLogs(model.DispatchSyncLogFilter{
			Status:    model.DispatchSyncStatusPartial,
			StartTime: since,
		}, 0, overviewIncidentLimit)
		if partialErr == nil {
			incidents.SyncPartial24h = partialSyncTotal
		}

		syncIssues := make([]*model.DispatchSyncLog, 0, len(failedSyncs)+len(partialSyncs))
		syncIssues = append(syncIssues, failedSyncs...)
		syncIssues = append(syncIssues, partialSyncs...)
		slices.SortFunc(syncIssues, func(a, b *model.DispatchSyncLog) int {
			if a.StartedAt != b.StartedAt {
				return cmp.Compare(b.StartedAt, a.StartedAt)
			}
			return cmp.Compare(b.Id, a.Id)
		})
		if len(syncIssues) > overviewIncidentLimit {
			syncIssues = syncIssues[:overviewIncidentLimit]
		}
		for _, row := range syncIssues {
			incidents.RecentSyncIssues = append(incidents.RecentSyncIssues, hubOverviewSyncItem{
				Id:           row.Id,
				StartedAt:    row.StartedAt,
				SyncType:     row.SyncType,
				Status:       row.Status,
				TargetCount:  row.TargetCount,
				FailedCount:  row.FailedCount,
				Summary:      row.Summary,
				ErrorMessage: row.ErrorMessage,
			})
		}
	}

	return incidents
}
