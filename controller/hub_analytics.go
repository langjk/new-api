package controller

import (
	"cmp"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service/dispatcher"
	"github.com/gin-gonic/gin"
)

const (
	defaultSupplyAnalyticsDays   = 14
	maxSupplyAnalyticsDays       = 90
	defaultDispatchAnalyticsDays = 7
	maxDispatchAnalyticsDays     = 30
	maxBanReasonEntries          = 10
	maxAzureRegionEntries        = 20
	maxSupplyCreatorEntries      = 20
	maxBanReasonRunes            = 120
	analyticsDaySeconds          = int64(86400)
	analyticsHourSeconds         = int64(3600)
	analyticsHoursPerDay         = 24
	minTimezoneOffsetSeconds     = int64(-12 * 3600)
	maxTimezoneOffsetSeconds     = int64(14 * 3600)
)

type supplyAnalyticsSummary struct {
	Total                int `json:"total"`
	Enabled              int `json:"enabled"`
	AutoDisabled         int `json:"auto_disabled"`
	ManuallyDisabled     int `json:"manually_disabled"`
	Staging              int `json:"staging"`
	Dead                 int `json:"dead"`
	AzureTotal           int `json:"azure_total"`
	AzureProbed          int `json:"azure_probed"`
	AzurePTU             int `json:"azure_ptu"`
	OpenAITotal          int `json:"openai_total"`
	OpenAIProbed         int `json:"openai_probed"`
	AddedInWindow        int `json:"added_in_window"`
	DiedInWindow         int `json:"died_in_window"`
	AddedToday           int `json:"added_today"`
	AddedYesterday       int `json:"added_yesterday"`
	AzureAddedToday      int `json:"azure_added_today"`
	AzureAddedYesterday  int `json:"azure_added_yesterday"`
	AzureAddedInWindow   int `json:"azure_added_in_window"`
	OpenAIAddedToday     int `json:"openai_added_today"`
	OpenAIAddedYesterday int `json:"openai_added_yesterday"`
	OpenAIAddedInWindow  int `json:"openai_added_in_window"`
}

type supplySourceStat struct {
	Source           string `json:"source"`
	Total            int    `json:"total"`
	Enabled          int    `json:"enabled"`
	AutoDisabled     int    `json:"auto_disabled"`
	ManuallyDisabled int    `json:"manually_disabled"`
	Staging          int    `json:"staging"`
	Dead             int    `json:"dead"`
	AddedToday       int    `json:"added_today"`
	AddedInWindow    int    `json:"added_in_window"`
	UsedQuota        int64  `json:"used_quota"`
}

type supplyChannelTypeStat struct {
	Type             int   `json:"type"`
	Total            int   `json:"total"`
	Enabled          int   `json:"enabled"`
	AutoDisabled     int   `json:"auto_disabled"`
	ManuallyDisabled int   `json:"manually_disabled"`
	Staging          int   `json:"staging"`
	Dead             int   `json:"dead"`
	AddedToday       int   `json:"added_today"`
	AddedInWindow    int   `json:"added_in_window"`
	UsedQuota        int64 `json:"used_quota"`
}

type supplyAzureTierStat struct {
	Tier             string `json:"tier"`
	Total            int    `json:"total"`
	Enabled          int    `json:"enabled"`
	AutoDisabled     int    `json:"auto_disabled"`
	ManuallyDisabled int    `json:"manually_disabled"`
	Staging          int    `json:"staging"`
	Dead             int    `json:"dead"`
	AddedToday       int    `json:"added_today"`
	AddedInWindow    int    `json:"added_in_window"`
}

type supplyAzureRegionStat struct {
	Region        string `json:"region"`
	Total         int    `json:"total"`
	Enabled       int    `json:"enabled"`
	Dead          int    `json:"dead"`
	AddedToday    int    `json:"added_today"`
	AddedInWindow int    `json:"added_in_window"`
}

type supplyAzureTierCount struct {
	Tier  string `json:"tier"`
	Count int    `json:"count"`
}

type supplyTodayHourlyPoint struct {
	HourStart  int64 `json:"hour_start"`
	Added      int   `json:"added"`
	AzureAdded int   `json:"azure_added"`
}

type supplyTodaySummary struct {
	DayStart               int64                    `json:"day_start"`
	Total                  int                      `json:"total"`
	Enabled                int                      `json:"enabled"`
	AutoDisabled           int                      `json:"auto_disabled"`
	ManuallyDisabled       int                      `json:"manually_disabled"`
	Staging                int                      `json:"staging"`
	Dead                   int                      `json:"dead"`
	YesterdayTotal         int                      `json:"yesterday_total"`
	AzureTotal             int                      `json:"azure_total"`
	AzureEnabled           int                      `json:"azure_enabled"`
	AzureAutoDisabled      int                      `json:"azure_auto_disabled"`
	AzureManuallyDisabled  int                      `json:"azure_manually_disabled"`
	AzureStaging           int                      `json:"azure_staging"`
	AzureDead              int                      `json:"azure_dead"`
	AzureProbed            int                      `json:"azure_probed"`
	AzurePTU               int                      `json:"azure_ptu"`
	AzureUnprobed          int                      `json:"azure_unprobed"`
	AzureYesterdayTotal    int                      `json:"azure_yesterday_total"`
	OpenAITotal            int                      `json:"openai_total"`
	OpenAIEnabled          int                      `json:"openai_enabled"`
	OpenAIAutoDisabled     int                      `json:"openai_auto_disabled"`
	OpenAIManuallyDisabled int                      `json:"openai_manually_disabled"`
	OpenAIStaging          int                      `json:"openai_staging"`
	OpenAIDead             int                      `json:"openai_dead"`
	OpenAIProbed           int                      `json:"openai_probed"`
	OpenAIUnprobed         int                      `json:"openai_unprobed"`
	OpenAIYesterdayTotal   int                      `json:"openai_yesterday_total"`
	ByType                 []supplyChannelTypeStat  `json:"by_type"`
	AzureTiers             []supplyAzureTierStat    `json:"azure_tiers"`
	AzureRegions           []supplyAzureRegionStat  `json:"azure_regions"`
	OpenAITiers            []supplyAzureTierStat    `json:"openai_tiers"`
	Hourly                 []supplyTodayHourlyPoint `json:"hourly"`
}

type supplyCreatorStat struct {
	OwnerId          int                    `json:"owner_id"`
	Username         string                 `json:"username"`
	ParentUsername   string                 `json:"parent_username,omitempty"`
	Total            int                    `json:"total"`
	Enabled          int                    `json:"enabled"`
	AutoDisabled     int                    `json:"auto_disabled"`
	ManuallyDisabled int                    `json:"manually_disabled"`
	Staging          int                    `json:"staging"`
	Dead             int                    `json:"dead"`
	AddedToday       int                    `json:"added_today"`
	AddedInWindow    int                    `json:"added_in_window"`
	AzureTotal       int                    `json:"azure_total"`
	AzureAddedToday  int                    `json:"azure_added_today"`
	AzureTiersToday  []supplyAzureTierCount `json:"azure_tiers_today"`
}

type supplyBanReasonStat struct {
	Reason       string `json:"reason"`
	EventCount   int    `json:"event_count"`
	ChannelCount int    `json:"channel_count"`
}

type supplyLifecyclePoint struct {
	DayStart   int64 `json:"day_start"`
	Added      int   `json:"added"`
	AzureAdded int   `json:"azure_added"`
	Dead       int   `json:"dead"`
}

type hubSupplyAnalyticsPayload struct {
	Scope          string                  `json:"scope"`
	Days           int                     `json:"days"`
	GeneratedAt    int64                   `json:"generated_at"`
	TodayStart     int64                   `json:"today_start"`
	Summary        supplyAnalyticsSummary  `json:"summary"`
	Today          supplyTodaySummary      `json:"today"`
	ByType         []supplyChannelTypeStat `json:"by_type"`
	BySource       []supplySourceStat      `json:"by_source"`
	AzureTiers     []supplyAzureTierStat   `json:"azure_tiers"`
	AzureRegions   []supplyAzureRegionStat `json:"azure_regions"`
	OpenAITiers    []supplyAzureTierStat   `json:"openai_tiers"`
	ByCreator      []supplyCreatorStat     `json:"by_creator"`
	BanReasons     []supplyBanReasonStat   `json:"ban_reasons"`
	LifecycleTrend []supplyLifecyclePoint  `json:"lifecycle_trend"`
}

type supplyChannelRow struct {
	Id          int     `gorm:"column:id"`
	Type        int     `gorm:"column:type"`
	BaseURL     *string `gorm:"column:base_url"`
	Status      int     `gorm:"column:status"`
	Group       string  `gorm:"column:group"`
	CreatedTime int64   `gorm:"column:created_time"`
	UsedQuota   int64   `gorm:"column:used_quota"`
	AzureMeta   *string `gorm:"column:azure_meta"`
	OpenAIMeta  *string `gorm:"column:openai_meta"`
	CreatorId   int     `gorm:"column:creator_id"`
}

type supplySyncEventRow struct {
	ChannelId int    `gorm:"column:channel_id"`
	SyncedAt  int64  `gorm:"column:synced_at"`
	Event     string `gorm:"column:event"`
	BanReason string `gorm:"column:ban_reason"`
}

type dispatchAnalyticsSummary struct {
	MappingTotal    int     `json:"mapping_total"`
	MappingOk       int     `json:"mapping_ok"`
	MappingPending  int     `json:"mapping_pending"`
	MappingWaiting  int     `json:"mapping_waiting"`
	MappingFailed   int     `json:"mapping_failed"`
	MappingArchived int     `json:"mapping_archived"`
	PushTotal       int     `json:"push_total"`
	PushSuccess     int     `json:"push_success"`
	PushRetry       int     `json:"push_retry"`
	PushFailed      int     `json:"push_failed"`
	PushSkipped     int     `json:"push_skipped"`
	PushSuccessRate float64 `json:"push_success_rate"`
	HasPushRate     bool    `json:"has_push_rate"`
	SyncTotal       int     `json:"sync_total"`
	SyncSuccess     int     `json:"sync_success"`
	SyncPartial     int     `json:"sync_partial"`
	SyncFailed      int     `json:"sync_failed"`
	SyncSuccessRate float64 `json:"sync_success_rate"`
	HasSyncRate     bool    `json:"has_sync_rate"`
	SyncAvgDuration int64   `json:"sync_avg_duration_ms"`
	PushAvgDuration int64   `json:"push_avg_duration_ms"`
}

type dispatchMappingDownstreamStat struct {
	Downstream string `json:"downstream"`
	Total      int    `json:"total"`
	Ok         int    `json:"ok"`
	Pending    int    `json:"pending"`
	Waiting    int    `json:"waiting"`
	Failed     int    `json:"failed"`
	Archived   int    `json:"archived"`
}

type dispatchPushDownstreamStat struct {
	Downstream    string `json:"downstream"`
	Total         int    `json:"total"`
	Success       int    `json:"success"`
	Retry         int    `json:"retry"`
	Failed        int    `json:"failed"`
	Skipped       int    `json:"skipped"`
	AvgDurationMs int64  `json:"avg_duration_ms"`
}

type dispatchPushActionStat struct {
	Action  string `json:"action"`
	Total   int    `json:"total"`
	Success int    `json:"success"`
	Retry   int    `json:"retry"`
	Failed  int    `json:"failed"`
	Skipped int    `json:"skipped"`
}

type dispatchPushTrendPoint struct {
	Bucket  int64 `json:"bucket"`
	Success int   `json:"success"`
	Retry   int   `json:"retry"`
	Failed  int   `json:"failed"`
}

type dispatchSyncTypeStat struct {
	SyncType      string `json:"sync_type"`
	Total         int    `json:"total"`
	Success       int    `json:"success"`
	Partial       int    `json:"partial"`
	Failed        int    `json:"failed"`
	AvgDurationMs int64  `json:"avg_duration_ms"`
}

type dispatchSyncTrendPoint struct {
	Bucket  int64 `json:"bucket"`
	Success int   `json:"success"`
	Partial int   `json:"partial"`
	Failed  int   `json:"failed"`
}

type hubDispatchAnalyticsPayload struct {
	Days                 int                             `json:"days"`
	Granularity          string                          `json:"granularity"`
	GeneratedAt          int64                           `json:"generated_at"`
	Summary              dispatchAnalyticsSummary        `json:"summary"`
	MappingsByDownstream []dispatchMappingDownstreamStat `json:"mappings_by_downstream"`
	PushByDownstream     []dispatchPushDownstreamStat    `json:"push_by_downstream"`
	PushByAction         []dispatchPushActionStat        `json:"push_by_action"`
	PushTrend            []dispatchPushTrendPoint        `json:"push_trend"`
	SyncByType           []dispatchSyncTypeStat          `json:"sync_by_type"`
	SyncTrend            []dispatchSyncTrendPoint        `json:"sync_trend"`
}

var supplyAzureTierOrder = []string{"PTU", "T6", "T5", "T4", "T3", "T2", "T1", "unprobed"}
var supplyOpenAITierOrder = []string{"T5", "T4", "T3", "T2", "T1", "unprobed"}

func parseAnalyticsDays(raw string, fallback, maxDays int) int {
	if strings.TrimSpace(raw) == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || parsed <= 0 {
		return fallback
	}
	return min(parsed, maxDays)
}

func parseAnalyticsTimezoneOffset(raw string) int64 {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0
	}
	parsed, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil {
		return 0
	}
	return min(max(parsed, minTimezoneOffsetSeconds), maxTimezoneOffsetSeconds)
}

func startOfDayWithOffset(unixSec, tzOffsetSec int64) int64 {
	shifted := unixSec + tzOffsetSec
	rem := shifted % analyticsDaySeconds
	if rem < 0 {
		rem += analyticsDaySeconds
	}
	return shifted - rem - tzOffsetSec
}

func normalizeBanReason(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	collapsed := strings.Join(strings.Fields(trimmed), " ")
	runes := []rune(collapsed)
	if len(runes) > maxBanReasonRunes {
		return string(runes[:maxBanReasonRunes-1]) + "…"
	}
	return collapsed
}

func roundRatePercent(success, total int) (float64, bool) {
	if total <= 0 {
		return 0, false
	}
	pct := float64(success) * 100 / float64(total)
	return math.Round(pct*100) / 100, true
}

// GetHubSupplyAnalytics aggregates role-scoped channel supply health, Azure
// tier/region inventory, downstream ban reasons, and daily added/dead trends.
// Root users see all channels; suppliers see only their own and sub-accounts'
// channels.
func GetHubSupplyAnalytics(c *gin.Context) {
	role := c.GetInt("role")
	userID := c.GetInt("id")
	if role < common.RoleAdminUser || userID <= 0 {
		common.ApiErrorT(c, "Unauthorized, insufficient privileges")
		return
	}

	isRoot := role >= common.RoleRootUser
	days := parseAnalyticsDays(c.Query("days"), defaultSupplyAnalyticsDays, maxSupplyAnalyticsDays)
	tzOffset := parseAnalyticsTimezoneOffset(c.Query("tz_offset"))
	now := time.Now().Unix()
	todayStart := startOfDayWithOffset(now, tzOffset)
	todayEnd := todayStart + analyticsDaySeconds
	yesterdayStart := todayStart - analyticsDaySeconds
	windowStart := todayStart - int64(days-1)*analyticsDaySeconds

	cfg := model.DefaultDispatchConfig()
	if model.DB != nil {
		if loaded, err := model.GetDispatchConfig(); err == nil {
			cfg = loaded
		}
	}
	deadGroup := strings.TrimSpace(cfg.UsageDeadGroup)

	payload := hubSupplyAnalyticsPayload{
		Scope:       "own",
		Days:        days,
		GeneratedAt: now,
		TodayStart:  todayStart,
		Today: supplyTodaySummary{
			DayStart:     todayStart,
			ByType:       make([]supplyChannelTypeStat, 0),
			AzureTiers:   make([]supplyAzureTierStat, 0),
			AzureRegions: make([]supplyAzureRegionStat, 0),
			OpenAITiers:  make([]supplyAzureTierStat, 0),
			Hourly:       make([]supplyTodayHourlyPoint, analyticsHoursPerDay),
		},
		ByType:         make([]supplyChannelTypeStat, 0),
		BySource:       make([]supplySourceStat, 0),
		AzureTiers:     make([]supplyAzureTierStat, 0),
		AzureRegions:   make([]supplyAzureRegionStat, 0),
		OpenAITiers:    make([]supplyAzureTierStat, 0),
		ByCreator:      make([]supplyCreatorStat, 0),
		BanReasons:     make([]supplyBanReasonStat, 0),
		LifecycleTrend: make([]supplyLifecyclePoint, days),
	}
	if isRoot {
		payload.Scope = "all"
	}
	for i := range analyticsHoursPerDay {
		payload.Today.Hourly[i] = supplyTodayHourlyPoint{
			HourStart: todayStart + int64(i)*analyticsHourSeconds,
		}
	}
	for i := range days {
		payload.LifecycleTrend[i] = supplyLifecyclePoint{
			DayStart: windowStart + int64(i)*analyticsDaySeconds,
		}
	}

	if model.DB == nil {
		c.JSON(http.StatusOK, gin.H{
			"success":        true,
			"quota_per_unit": common.QuotaPerUnit,
			"data":           payload,
		})
		return
	}

	query := model.DB.Model(&model.Channel{})
	if !isRoot {
		query = model.WhereChannelOwnedBy(query, userID, true)
	}
	var channels []supplyChannelRow
	if err := query.Find(&channels).Error; err != nil {
		common.ApiError(c, err)
		return
	}

	creatorIDs := make([]int, 0, len(channels))
	for _, ch := range channels {
		if ch.CreatorId > 0 {
			creatorIDs = append(creatorIDs, ch.CreatorId)
		}
	}
	creatorParents := map[int]model.UserParentSummary{}
	if len(creatorIDs) > 0 {
		if resolved, err := model.ResolveUserParents(creatorIDs); err == nil {
			creatorParents = resolved
		}
	}

	typeMap := make(map[int]*supplyChannelTypeStat)
	todayTypeMap := make(map[int]*supplyChannelTypeStat)
	sourceMap := make(map[string]*supplySourceStat)
	tierMap := make(map[string]*supplyAzureTierStat)
	todayTierMap := make(map[string]*supplyAzureTierStat)
	openAITierMap := make(map[string]*supplyAzureTierStat)
	todayOpenAITierMap := make(map[string]*supplyAzureTierStat)
	regionMap := make(map[string]*supplyAzureRegionStat)
	todayRegionMap := make(map[string]*supplyAzureRegionStat)
	type creatorAccum struct {
		stat            supplyCreatorStat
		azureTiersToday map[string]int
	}
	creatorMap := make(map[int]*creatorAccum)
	visibleChannelIDs := make([]int, 0, len(channels))

	for _, ch := range channels {
		visibleChannelIDs = append(visibleChannelIDs, ch.Id)
		payload.Summary.Total++

		isDead := false
		hasNonDefault := false
		for part := range strings.SplitSeq(ch.Group, ",") {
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
		isEnabled := !isDead && ch.Status == common.ChannelStatusEnabled
		isAutoDisabled := !isDead && ch.Status == common.ChannelStatusAutoDisabled
		isManuallyDisabled := !isDead && ch.Status == common.ChannelStatusManuallyDisabled
		isAzure := ch.Type == constant.ChannelTypeAzure
		isOpenAI := ch.Type == constant.ChannelTypeOpenAI

		isToday := ch.CreatedTime >= todayStart && ch.CreatedTime < todayEnd
		isYesterday := ch.CreatedTime >= yesterdayStart && ch.CreatedTime < todayStart
		isInWindow := ch.CreatedTime >= windowStart && ch.CreatedTime < todayEnd

		if isInWindow {
			idx := int((ch.CreatedTime - windowStart) / analyticsDaySeconds)
			if idx >= 0 && idx < days {
				payload.LifecycleTrend[idx].Added++
				payload.Summary.AddedInWindow++
				if isAzure {
					payload.LifecycleTrend[idx].AzureAdded++
					payload.Summary.AzureAddedInWindow++
				} else if isOpenAI {
					payload.Summary.OpenAIAddedInWindow++
				}
			}
		}
		if isYesterday {
			payload.Summary.AddedYesterday++
			payload.Today.YesterdayTotal++
			if isAzure {
				payload.Summary.AzureAddedYesterday++
				payload.Today.AzureYesterdayTotal++
			} else if isOpenAI {
				payload.Summary.OpenAIAddedYesterday++
				payload.Today.OpenAIYesterdayTotal++
			}
		}
		if isToday {
			payload.Summary.AddedToday++
			payload.Today.Total++
			if isDead {
				payload.Today.Dead++
			} else if isEnabled {
				payload.Today.Enabled++
				if isStaging {
					payload.Today.Staging++
				}
			} else if isAutoDisabled {
				payload.Today.AutoDisabled++
			} else if isManuallyDisabled {
				payload.Today.ManuallyDisabled++
			}
			hourIdx := int((ch.CreatedTime - todayStart) / analyticsHourSeconds)
			if hourIdx >= 0 && hourIdx < analyticsHoursPerDay {
				payload.Today.Hourly[hourIdx].Added++
				if isAzure {
					payload.Today.Hourly[hourIdx].AzureAdded++
				}
			}
		}

		typeStat, ok := typeMap[ch.Type]
		if !ok {
			typeStat = &supplyChannelTypeStat{Type: ch.Type}
			typeMap[ch.Type] = typeStat
		}
		typeStat.Total++
		if isToday {
			typeStat.AddedToday++
		}
		if isInWindow {
			typeStat.AddedInWindow++
		}
		if ch.UsedQuota > 0 {
			typeStat.UsedQuota += ch.UsedQuota
		}

		var todayTypeStat *supplyChannelTypeStat
		if isToday {
			todayTypeStat, ok = todayTypeMap[ch.Type]
			if !ok {
				todayTypeStat = &supplyChannelTypeStat{Type: ch.Type}
				todayTypeMap[ch.Type] = todayTypeStat
			}
			todayTypeStat.Total++
			todayTypeStat.AddedToday++
		}

		baseURL := ""
		if ch.BaseURL != nil {
			baseURL = *ch.BaseURL
		}
		sourceLabel := dispatcher.ChannelSourceLabel(ch.Type, baseURL)
		src, ok := sourceMap[sourceLabel]
		if !ok {
			src = &supplySourceStat{Source: sourceLabel}
			sourceMap[sourceLabel] = src
		}
		src.Total++
		if isToday {
			src.AddedToday++
		}
		if isInWindow {
			src.AddedInWindow++
		}
		if ch.UsedQuota > 0 {
			src.UsedQuota += ch.UsedQuota
		}

		ownerID := ch.CreatorId
		ownerUsername := ""
		ownerParentUsername := ""
		if ch.CreatorId > 0 {
			resolved := creatorParents[ch.CreatorId]
			if isRoot && resolved.ParentId > 0 {
				ownerID = resolved.ParentId
				ownerUsername = resolved.ParentUsername
			} else {
				ownerUsername = resolved.Username
				if !isRoot && resolved.ParentId > 0 {
					ownerParentUsername = resolved.ParentUsername
				}
			}
		}
		creatorAcc, ok := creatorMap[ownerID]
		if !ok {
			creatorAcc = &creatorAccum{
				stat: supplyCreatorStat{
					OwnerId:         ownerID,
					Username:        ownerUsername,
					ParentUsername:  ownerParentUsername,
					AzureTiersToday: make([]supplyAzureTierCount, 0),
				},
				azureTiersToday: make(map[string]int),
			}
			creatorMap[ownerID] = creatorAcc
		}
		creatorAcc.stat.Total++
		if isToday {
			creatorAcc.stat.AddedToday++
		}
		if isInWindow {
			creatorAcc.stat.AddedInWindow++
		}

		if isDead {
			payload.Summary.Dead++
			typeStat.Dead++
			src.Dead++
			creatorAcc.stat.Dead++
			if todayTypeStat != nil {
				todayTypeStat.Dead++
			}
		} else if isEnabled {
			payload.Summary.Enabled++
			typeStat.Enabled++
			src.Enabled++
			creatorAcc.stat.Enabled++
			if todayTypeStat != nil {
				todayTypeStat.Enabled++
			}
			if isStaging {
				payload.Summary.Staging++
				typeStat.Staging++
				src.Staging++
				creatorAcc.stat.Staging++
				if todayTypeStat != nil {
					todayTypeStat.Staging++
				}
			}
		} else if isAutoDisabled {
			payload.Summary.AutoDisabled++
			typeStat.AutoDisabled++
			src.AutoDisabled++
			creatorAcc.stat.AutoDisabled++
			if todayTypeStat != nil {
				todayTypeStat.AutoDisabled++
			}
		} else if isManuallyDisabled {
			payload.Summary.ManuallyDisabled++
			typeStat.ManuallyDisabled++
			src.ManuallyDisabled++
			creatorAcc.stat.ManuallyDisabled++
			if todayTypeStat != nil {
				todayTypeStat.ManuallyDisabled++
			}
		}

		if isAzure {
			payload.Summary.AzureTotal++
			creatorAcc.stat.AzureTotal++
			quota := readChannelAzureQuota(ch.AzureMeta)
			probed := quota.Tier > 0 || quota.PTU || len(quota.Regions) > 0
			if probed {
				payload.Summary.AzureProbed++
			}
			if quota.PTU {
				payload.Summary.AzurePTU++
			}
			if isToday {
				payload.Summary.AzureAddedToday++
				payload.Today.AzureTotal++
				creatorAcc.stat.AzureAddedToday++
				if probed {
					payload.Today.AzureProbed++
				} else {
					payload.Today.AzureUnprobed++
				}
				if quota.PTU {
					payload.Today.AzurePTU++
				}
				if isDead {
					payload.Today.AzureDead++
				} else if isEnabled {
					payload.Today.AzureEnabled++
					if isStaging {
						payload.Today.AzureStaging++
					}
				} else if isAutoDisabled {
					payload.Today.AzureAutoDisabled++
				} else if isManuallyDisabled {
					payload.Today.AzureManuallyDisabled++
				}
			}

			var tierLabels []string
			if quota.PTU {
				tierLabels = append(tierLabels, "PTU")
			}
			if quota.Tier > 0 {
				tierLabels = append(tierLabels, "T"+strconv.Itoa(quota.Tier))
			}
			if len(tierLabels) == 0 {
				tierLabels = append(tierLabels, "unprobed")
			}

			for _, label := range tierLabels {
				entry, exists := tierMap[label]
				if !exists {
					entry = &supplyAzureTierStat{Tier: label}
					tierMap[label] = entry
				}
				entry.Total++
				if isToday {
					entry.AddedToday++
				}
				if isInWindow {
					entry.AddedInWindow++
				}
				if isDead {
					entry.Dead++
				} else if isEnabled {
					entry.Enabled++
					if isStaging {
						entry.Staging++
					}
				} else if isAutoDisabled {
					entry.AutoDisabled++
				} else if isManuallyDisabled {
					entry.ManuallyDisabled++
				}

				if isToday {
					todayEntry, exists := todayTierMap[label]
					if !exists {
						todayEntry = &supplyAzureTierStat{Tier: label}
						todayTierMap[label] = todayEntry
					}
					todayEntry.Total++
					todayEntry.AddedToday++
					if isDead {
						todayEntry.Dead++
					} else if isEnabled {
						todayEntry.Enabled++
						if isStaging {
							todayEntry.Staging++
						}
					} else if isAutoDisabled {
						todayEntry.AutoDisabled++
					} else if isManuallyDisabled {
						todayEntry.ManuallyDisabled++
					}
					creatorAcc.azureTiersToday[label]++
				}
			}

			for _, region := range quota.Regions {
				entry, exists := regionMap[region]
				if !exists {
					entry = &supplyAzureRegionStat{Region: region}
					regionMap[region] = entry
				}
				entry.Total++
				if isToday {
					entry.AddedToday++
				}
				if isInWindow {
					entry.AddedInWindow++
				}
				if isEnabled {
					entry.Enabled++
				}
				if isDead {
					entry.Dead++
				}

				if isToday {
					todayEntry, exists := todayRegionMap[region]
					if !exists {
						todayEntry = &supplyAzureRegionStat{Region: region}
						todayRegionMap[region] = todayEntry
					}
					todayEntry.Total++
					todayEntry.AddedToday++
					if isEnabled {
						todayEntry.Enabled++
					}
					if isDead {
						todayEntry.Dead++
					}
				}
			}
		} else if isOpenAI {
			payload.Summary.OpenAITotal++
			quota := readChannelOpenAIQuota(ch.OpenAIMeta)
			probed := quota.Tier > 0 || quota.HasTPM
			if probed {
				payload.Summary.OpenAIProbed++
			}
			if isToday {
				payload.Summary.OpenAIAddedToday++
				payload.Today.OpenAITotal++
				if probed {
					payload.Today.OpenAIProbed++
				} else {
					payload.Today.OpenAIUnprobed++
				}
				if isDead {
					payload.Today.OpenAIDead++
				} else if isEnabled {
					payload.Today.OpenAIEnabled++
					if isStaging {
						payload.Today.OpenAIStaging++
					}
				} else if isAutoDisabled {
					payload.Today.OpenAIAutoDisabled++
				} else if isManuallyDisabled {
					payload.Today.OpenAIManuallyDisabled++
				}
			}

			label := "unprobed"
			if quota.Tier > 0 {
				label = "T" + strconv.Itoa(quota.Tier)
			}
			entry, exists := openAITierMap[label]
			if !exists {
				entry = &supplyAzureTierStat{Tier: label}
				openAITierMap[label] = entry
			}
			entry.Total++
			if isToday {
				entry.AddedToday++
			}
			if isInWindow {
				entry.AddedInWindow++
			}
			if isDead {
				entry.Dead++
			} else if isEnabled {
				entry.Enabled++
				if isStaging {
					entry.Staging++
				}
			} else if isAutoDisabled {
				entry.AutoDisabled++
			} else if isManuallyDisabled {
				entry.ManuallyDisabled++
			}

			if isToday {
				todayEntry, exists := todayOpenAITierMap[label]
				if !exists {
					todayEntry = &supplyAzureTierStat{Tier: label}
					todayOpenAITierMap[label] = todayEntry
				}
				todayEntry.Total++
				todayEntry.AddedToday++
				if isDead {
					todayEntry.Dead++
				} else if isEnabled {
					todayEntry.Enabled++
					if isStaging {
						todayEntry.Staging++
					}
				} else if isAutoDisabled {
					todayEntry.AutoDisabled++
				} else if isManuallyDisabled {
					todayEntry.ManuallyDisabled++
				}
			}
		}
	}

	for _, stat := range typeMap {
		payload.ByType = append(payload.ByType, *stat)
	}
	slices.SortFunc(payload.ByType, func(a, b supplyChannelTypeStat) int {
		if a.Total != b.Total {
			return cmp.Compare(b.Total, a.Total)
		}
		if a.AddedToday != b.AddedToday {
			return cmp.Compare(b.AddedToday, a.AddedToday)
		}
		return cmp.Compare(a.Type, b.Type)
	})

	for _, stat := range todayTypeMap {
		payload.Today.ByType = append(payload.Today.ByType, *stat)
	}
	slices.SortFunc(payload.Today.ByType, func(a, b supplyChannelTypeStat) int {
		if a.Total != b.Total {
			return cmp.Compare(b.Total, a.Total)
		}
		return cmp.Compare(a.Type, b.Type)
	})

	for _, stat := range sourceMap {
		payload.BySource = append(payload.BySource, *stat)
	}
	slices.SortFunc(payload.BySource, func(a, b supplySourceStat) int {
		if a.Total != b.Total {
			return cmp.Compare(b.Total, a.Total)
		}
		if a.UsedQuota != b.UsedQuota {
			return cmp.Compare(b.UsedQuota, a.UsedQuota)
		}
		return strings.Compare(a.Source, b.Source)
	})

	for _, label := range supplyAzureTierOrder {
		if stat, ok := tierMap[label]; ok && stat.Total > 0 {
			payload.AzureTiers = append(payload.AzureTiers, *stat)
		}
		if stat, ok := todayTierMap[label]; ok && stat.Total > 0 {
			payload.Today.AzureTiers = append(payload.Today.AzureTiers, *stat)
		}
	}
	for _, label := range supplyOpenAITierOrder {
		if stat, ok := openAITierMap[label]; ok && stat.Total > 0 {
			payload.OpenAITiers = append(payload.OpenAITiers, *stat)
		}
		if stat, ok := todayOpenAITierMap[label]; ok && stat.Total > 0 {
			payload.Today.OpenAITiers = append(payload.Today.OpenAITiers, *stat)
		}
	}

	for _, stat := range regionMap {
		payload.AzureRegions = append(payload.AzureRegions, *stat)
	}
	slices.SortFunc(payload.AzureRegions, func(a, b supplyAzureRegionStat) int {
		if a.Total != b.Total {
			return cmp.Compare(b.Total, a.Total)
		}
		return strings.Compare(a.Region, b.Region)
	})
	if len(payload.AzureRegions) > maxAzureRegionEntries {
		payload.AzureRegions = payload.AzureRegions[:maxAzureRegionEntries]
	}

	for _, stat := range todayRegionMap {
		payload.Today.AzureRegions = append(payload.Today.AzureRegions, *stat)
	}
	slices.SortFunc(payload.Today.AzureRegions, func(a, b supplyAzureRegionStat) int {
		if a.Total != b.Total {
			return cmp.Compare(b.Total, a.Total)
		}
		return strings.Compare(a.Region, b.Region)
	})
	if len(payload.Today.AzureRegions) > maxAzureRegionEntries {
		payload.Today.AzureRegions = payload.Today.AzureRegions[:maxAzureRegionEntries]
	}

	for _, acc := range creatorMap {
		for _, label := range supplyAzureTierOrder {
			if count := acc.azureTiersToday[label]; count > 0 {
				acc.stat.AzureTiersToday = append(acc.stat.AzureTiersToday, supplyAzureTierCount{
					Tier:  label,
					Count: count,
				})
			}
		}
		payload.ByCreator = append(payload.ByCreator, acc.stat)
	}
	slices.SortFunc(payload.ByCreator, func(a, b supplyCreatorStat) int {
		if a.AddedToday != b.AddedToday {
			return cmp.Compare(b.AddedToday, a.AddedToday)
		}
		if a.Total != b.Total {
			return cmp.Compare(b.Total, a.Total)
		}
		return strings.Compare(a.Username, b.Username)
	})
	if len(payload.ByCreator) > maxSupplyCreatorEntries {
		payload.ByCreator = payload.ByCreator[:maxSupplyCreatorEntries]
	}

	// Fetch marked_dead events and non-empty ban reasons within the selected window.
	if isRoot || len(visibleChannelIDs) > 0 {
		effectiveWindowStart := max(windowStart, model.GetDispatchUsageHistoryVisibleSince())
		eventsQuery := model.DB.Model(&model.DispatchChannelSyncLog{}).
			Select("channel_id", "synced_at", "event", "ban_reason").
			Where("synced_at >= ? AND (event = ? OR ban_reason != ?)", effectiveWindowStart, model.DispatchChannelEventMarkedDead, "")
		if !isRoot {
			eventsQuery = eventsQuery.Where("channel_id IN ?", visibleChannelIDs)
		}
		var syncEvents []supplySyncEventRow
		if err := eventsQuery.Find(&syncEvents).Error; err == nil {
			type dayChannelKey struct {
				dayIdx    int
				channelID int
			}
			seenDeadByDay := make(map[dayChannelKey]struct{})
			seenDeadChannels := make(map[int]struct{})
			type reasonAccum struct {
				eventCount int
				channels   map[int]struct{}
			}
			reasons := make(map[string]*reasonAccum)

			for _, ev := range syncEvents {
				if ev.Event == model.DispatchChannelEventMarkedDead {
					idx := int((ev.SyncedAt - windowStart) / analyticsDaySeconds)
					if idx >= 0 && idx < days {
						key := dayChannelKey{dayIdx: idx, channelID: ev.ChannelId}
						if _, dup := seenDeadByDay[key]; !dup {
							seenDeadByDay[key] = struct{}{}
							payload.LifecycleTrend[idx].Dead++
						}
						seenDeadChannels[ev.ChannelId] = struct{}{}
					}
				}
				if reason := normalizeBanReason(ev.BanReason); reason != "" {
					acc, exists := reasons[reason]
					if !exists {
						acc = &reasonAccum{channels: make(map[int]struct{})}
						reasons[reason] = acc
					}
					acc.eventCount++
					acc.channels[ev.ChannelId] = struct{}{}
				}
			}
			payload.Summary.DiedInWindow = len(seenDeadChannels)

			for reason, acc := range reasons {
				payload.BanReasons = append(payload.BanReasons, supplyBanReasonStat{
					Reason:       reason,
					EventCount:   acc.eventCount,
					ChannelCount: len(acc.channels),
				})
			}
			slices.SortFunc(payload.BanReasons, func(a, b supplyBanReasonStat) int {
				if a.ChannelCount != b.ChannelCount {
					return cmp.Compare(b.ChannelCount, a.ChannelCount)
				}
				if a.EventCount != b.EventCount {
					return cmp.Compare(b.EventCount, a.EventCount)
				}
				return strings.Compare(a.Reason, b.Reason)
			})
			if len(payload.BanReasons) > maxBanReasonEntries {
				payload.BanReasons = payload.BanReasons[:maxBanReasonEntries]
			}
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"success":        true,
		"quota_per_unit": common.QuotaPerUnit,
		"data":           payload,
	})
}

// GetHubDispatchAnalytics aggregates Root-only dispatcher delivery mappings,
// push delivery success/failure trends, and sync job reliability over a window.
func GetHubDispatchAnalytics(c *gin.Context) {
	if c.GetInt("role") < common.RoleRootUser {
		common.ApiErrorT(c, "Unauthorized, insufficient privileges")
		return
	}

	days := parseAnalyticsDays(c.Query("days"), defaultDispatchAnalyticsDays, maxDispatchAnalyticsDays)
	now := time.Now().Unix()

	granularity := "day"
	bucketStep := analyticsDaySeconds
	bucketCount := days
	var windowStart int64
	if days == 1 {
		granularity = "hour"
		bucketStep = analyticsHourSeconds
		bucketCount = 24
		currentHour := now - now%analyticsHourSeconds
		windowStart = currentHour - int64(bucketCount-1)*analyticsHourSeconds
	} else {
		todayStart := now - now%analyticsDaySeconds
		windowStart = todayStart - int64(days-1)*analyticsDaySeconds
	}

	payload := hubDispatchAnalyticsPayload{
		Days:                 days,
		Granularity:          granularity,
		GeneratedAt:          now,
		MappingsByDownstream: make([]dispatchMappingDownstreamStat, 0),
		PushByDownstream:     make([]dispatchPushDownstreamStat, 0),
		PushByAction:         make([]dispatchPushActionStat, 0),
		PushTrend:            make([]dispatchPushTrendPoint, bucketCount),
		SyncByType:           make([]dispatchSyncTypeStat, 0),
		SyncTrend:            make([]dispatchSyncTrendPoint, bucketCount),
	}
	for i := range bucketCount {
		ts := windowStart + int64(i)*bucketStep
		payload.PushTrend[i] = dispatchPushTrendPoint{Bucket: ts}
		payload.SyncTrend[i] = dispatchSyncTrendPoint{Bucket: ts}
	}

	if model.DB == nil {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": payload})
		return
	}

	// 1. Dispatch mapping delivery states by downstream.
	type mappingRow struct {
		Downstream string `gorm:"column:downstream"`
		Status     string `gorm:"column:status"`
	}
	var mappings []mappingRow
	if err := model.DB.Model(&model.DispatchMapping{}).Select("downstream", "status").Find(&mappings).Error; err == nil {
		byDS := make(map[string]*dispatchMappingDownstreamStat)
		for _, row := range mappings {
			dsName := strings.TrimSpace(row.Downstream)
			if dsName == "" {
				dsName = "-"
			}
			entry, exists := byDS[dsName]
			if !exists {
				entry = &dispatchMappingDownstreamStat{Downstream: dsName}
				byDS[dsName] = entry
			}
			entry.Total++
			payload.Summary.MappingTotal++
			switch row.Status {
			case "ok":
				entry.Ok++
				payload.Summary.MappingOk++
			case "pending":
				entry.Pending++
				payload.Summary.MappingPending++
			case "waiting":
				entry.Waiting++
				payload.Summary.MappingWaiting++
			case "failed":
				entry.Failed++
				payload.Summary.MappingFailed++
			case "archived":
				entry.Archived++
				payload.Summary.MappingArchived++
			}
		}
		for _, stat := range byDS {
			payload.MappingsByDownstream = append(payload.MappingsByDownstream, *stat)
		}
		slices.SortFunc(payload.MappingsByDownstream, func(a, b dispatchMappingDownstreamStat) int {
			if a.Downstream == "-" && b.Downstream != "-" {
				return 1
			}
			if b.Downstream == "-" && a.Downstream != "-" {
				return -1
			}
			if a.Total != b.Total {
				return cmp.Compare(b.Total, a.Total)
			}
			return strings.Compare(a.Downstream, b.Downstream)
		})
	}

	// 2. Push logs within window.
	type pushRow struct {
		PushedAt   int64  `gorm:"column:pushed_at"`
		Downstream string `gorm:"column:downstream"`
		Action     string `gorm:"column:action"`
		Status     string `gorm:"column:status"`
		DurationMs int64  `gorm:"column:duration_ms"`
	}
	var pushRows []pushRow
	if err := model.DB.Model(&model.DispatchPushLog{}).
		Select("pushed_at", "downstream", "action", "status", "duration_ms").
		Where("pushed_at >= ?", windowStart).
		Find(&pushRows).Error; err == nil {
		type pushDSAccum struct {
			stat        dispatchPushDownstreamStat
			durationSum int64
			durationCnt int
		}
		byDS := make(map[string]*pushDSAccum)
		byAction := make(map[string]*dispatchPushActionStat)
		var totalDurationSum int64
		var totalDurationCnt int

		for _, row := range pushRows {
			payload.Summary.PushTotal++
			if row.DurationMs > 0 {
				totalDurationSum += row.DurationMs
				totalDurationCnt++
			}

			dsName := strings.TrimSpace(row.Downstream)
			if dsName == "" {
				dsName = "-"
			}
			dsAcc, exists := byDS[dsName]
			if !exists {
				dsAcc = &pushDSAccum{stat: dispatchPushDownstreamStat{Downstream: dsName}}
				byDS[dsName] = dsAcc
			}
			dsAcc.stat.Total++
			if row.DurationMs > 0 {
				dsAcc.durationSum += row.DurationMs
				dsAcc.durationCnt++
			}

			actionName := strings.TrimSpace(row.Action)
			if actionName == "" {
				actionName = "unknown"
			}
			actStat, exists := byAction[actionName]
			if !exists {
				actStat = &dispatchPushActionStat{Action: actionName}
				byAction[actionName] = actStat
			}
			actStat.Total++

			idx := int((row.PushedAt - windowStart) / bucketStep)
			inRange := idx >= 0 && idx < bucketCount

			switch row.Status {
			case model.DispatchPushStatusSuccess:
				payload.Summary.PushSuccess++
				dsAcc.stat.Success++
				actStat.Success++
				if inRange {
					payload.PushTrend[idx].Success++
				}
			case model.DispatchPushStatusRetry:
				payload.Summary.PushRetry++
				dsAcc.stat.Retry++
				actStat.Retry++
				if inRange {
					payload.PushTrend[idx].Retry++
				}
			case model.DispatchPushStatusFailed:
				payload.Summary.PushFailed++
				dsAcc.stat.Failed++
				actStat.Failed++
				if inRange {
					payload.PushTrend[idx].Failed++
				}
			case model.DispatchPushStatusSkipped:
				payload.Summary.PushSkipped++
				dsAcc.stat.Skipped++
				actStat.Skipped++
			}
		}

		if totalDurationCnt > 0 {
			payload.Summary.PushAvgDuration = totalDurationSum / int64(totalDurationCnt)
		}
		pushDenom := payload.Summary.PushSuccess + payload.Summary.PushRetry + payload.Summary.PushFailed
		payload.Summary.PushSuccessRate, payload.Summary.HasPushRate = roundRatePercent(payload.Summary.PushSuccess, pushDenom)

		for _, acc := range byDS {
			if acc.durationCnt > 0 {
				acc.stat.AvgDurationMs = acc.durationSum / int64(acc.durationCnt)
			}
			payload.PushByDownstream = append(payload.PushByDownstream, acc.stat)
		}
		slices.SortFunc(payload.PushByDownstream, func(a, b dispatchPushDownstreamStat) int {
			if a.Total != b.Total {
				return cmp.Compare(b.Total, a.Total)
			}
			return strings.Compare(a.Downstream, b.Downstream)
		})

		for _, stat := range byAction {
			payload.PushByAction = append(payload.PushByAction, *stat)
		}
		slices.SortFunc(payload.PushByAction, func(a, b dispatchPushActionStat) int {
			if a.Total != b.Total {
				return cmp.Compare(b.Total, a.Total)
			}
			return strings.Compare(a.Action, b.Action)
		})
	}

	// 3. Sync logs within window.
	type syncRow struct {
		StartedAt  int64  `gorm:"column:started_at"`
		SyncType   string `gorm:"column:sync_type"`
		Status     string `gorm:"column:status"`
		DurationMs int64  `gorm:"column:duration_ms"`
	}
	var syncRows []syncRow
	if err := model.DB.Model(&model.DispatchSyncLog{}).
		Select("started_at", "sync_type", "status", "duration_ms").
		Where("started_at >= ?", windowStart).
		Find(&syncRows).Error; err == nil {
		type syncTypeAccum struct {
			stat        dispatchSyncTypeStat
			durationSum int64
			durationCnt int
		}
		byType := make(map[string]*syncTypeAccum)
		var totalDurationSum int64
		var totalDurationCnt int

		for _, row := range syncRows {
			payload.Summary.SyncTotal++
			if row.DurationMs > 0 {
				totalDurationSum += row.DurationMs
				totalDurationCnt++
			}

			syncType := strings.TrimSpace(row.SyncType)
			if syncType == "" {
				syncType = "unknown"
			}
			acc, exists := byType[syncType]
			if !exists {
				acc = &syncTypeAccum{stat: dispatchSyncTypeStat{SyncType: syncType}}
				byType[syncType] = acc
			}
			acc.stat.Total++
			if row.DurationMs > 0 {
				acc.durationSum += row.DurationMs
				acc.durationCnt++
			}

			idx := int((row.StartedAt - windowStart) / bucketStep)
			inRange := idx >= 0 && idx < bucketCount

			switch row.Status {
			case model.DispatchSyncStatusSuccess:
				payload.Summary.SyncSuccess++
				acc.stat.Success++
				if inRange {
					payload.SyncTrend[idx].Success++
				}
			case model.DispatchSyncStatusPartial:
				payload.Summary.SyncPartial++
				acc.stat.Partial++
				if inRange {
					payload.SyncTrend[idx].Partial++
				}
			case model.DispatchSyncStatusFailed:
				payload.Summary.SyncFailed++
				acc.stat.Failed++
				if inRange {
					payload.SyncTrend[idx].Failed++
				}
			}
		}

		if totalDurationCnt > 0 {
			payload.Summary.SyncAvgDuration = totalDurationSum / int64(totalDurationCnt)
		}
		payload.Summary.SyncSuccessRate, payload.Summary.HasSyncRate = roundRatePercent(payload.Summary.SyncSuccess, payload.Summary.SyncTotal)

		for _, acc := range byType {
			if acc.durationCnt > 0 {
				acc.stat.AvgDurationMs = acc.durationSum / int64(acc.durationCnt)
			}
			payload.SyncByType = append(payload.SyncByType, acc.stat)
		}
		slices.SortFunc(payload.SyncByType, func(a, b dispatchSyncTypeStat) int {
			if a.Total != b.Total {
				return cmp.Compare(b.Total, a.Total)
			}
			return strings.Compare(a.SyncType, b.SyncType)
		})
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "data": payload})
}
