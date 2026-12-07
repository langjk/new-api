package dispatcher

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

const (
	dashboardDaySeconds       int64 = 86400
	dashboardRetentionDays    int64 = 30
	maxJSExactQuota           int64 = 9007199254740991
	channelTotalsHistoryLimit       = 10801
)

type DashboardSiteSnapshot struct {
	Name          string                `json:"name"`
	UpdatedAt     int64                 `json:"updated_at"`
	AvailableFrom int64                 `json:"available_from"`
	Error         string                `json:"error"`
	Data          []DownstreamHourlyRow `json:"data"`
	CoveredDays   []int64               `json:"covered_days,omitempty"`
}

type ChannelTotalsDownstream struct {
	Downstream  string `json:"downstream"`
	Quota       int64  `json:"quota"`
	RecentQuota int64  `json:"recent_quota,omitempty"`
}

type ChannelTotalsGroup struct {
	UserID        int                       `json:"user_id"`
	Username      string                    `json:"username,omitempty"`
	DisplayName   string                    `json:"display_name,omitempty"`
	Source        string                    `json:"source"`
	Quota         int64                     `json:"quota"`
	RecentQuota   int64                     `json:"recent_quota,omitempty"`
	ChannelCount  int64                     `json:"channel_count,omitempty"`
	RetainedCount int64                     `json:"retained_count,omitempty"`
	Downstreams   []ChannelTotalsDownstream `json:"downstreams"`
}

type ChannelTotalsUser struct {
	ID          int    `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
}

type ChannelTotalsChannelState struct {
	UserID           int              `json:"user_id"`
	Username         string           `json:"username"`
	DisplayName      string           `json:"display_name"`
	Source           string           `json:"source"`
	Quota            int64            `json:"quota"`
	RecentQuota      int64            `json:"recent_quota"`
	Retained         bool             `json:"retained"`
	Downstreams      map[string]int64 `json:"downstreams"`
	DownstreamRecent map[string]int64 `json:"downstream_recent"`
}

type ChannelTotalsHistoryRow struct {
	UserID      int                       `json:"user_id"`
	Source      string                    `json:"source"`
	Quota       int64                     `json:"quota"`
	Downstreams []ChannelTotalsDownstream `json:"downstreams"`
}

type ChannelTotalsInterval struct {
	Start int64                     `json:"start"`
	End   int64                     `json:"end"`
	Error string                    `json:"error"`
	Rows  []ChannelTotalsHistoryRow `json:"rows"`
}

type ChannelTotalsSnapshot struct {
	Metric         string                               `json:"metric"`
	UpdatedAt      int64                                `json:"updated_at"`
	WindowStart    int64                                `json:"window_start"`
	WindowEnd      int64                                `json:"window_end"`
	Error          string                               `json:"error"`
	RecentError    string                               `json:"recent_error"`
	Rows           []ChannelTotalsGroup                 `json:"rows"`
	Users          []ChannelTotalsUser                  `json:"users"`
	Channels       map[string]ChannelTotalsChannelState `json:"channels"`
	HistoryVersion int                                  `json:"history_version"`
	History        []ChannelTotalsInterval              `json:"history"`
}

type ChannelUsageInputRow struct {
	ID          int
	Type        int
	BaseURL     string
	UsedQuota   int64
	CreatorID   int
	Username    string
	DisplayName string
}

type DashboardSiteSyncStat struct {
	Name  string `json:"name"`
	Rows  int    `json:"rows"`
	Error string `json:"error,omitempty"`
}

type DashboardSyncReport struct {
	SiteTotal          int                     `json:"site_total"`
	SiteSucceeded      int                     `json:"site_succeeded"`
	SiteFailed         int                     `json:"site_failed"`
	ChannelTotalsRows  int                     `json:"channel_totals_rows"`
	ChannelTotalsError string                  `json:"channel_totals_error,omitempty"`
	RecentError        string                  `json:"recent_error,omitempty"`
	Sites              []DashboardSiteSyncStat `json:"sites,omitempty"`
}

func validateQuotaBound(v int64) (int64, error) {
	if v < 0 || v > maxJSExactQuota {
		return 0, fmt.Errorf("invalid quota %d", v)
	}
	return v, nil
}

func absInt64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

func ChannelSourceLabel(kind int, baseURL string) string {
	if kind == 14 {
		if parsed, err := url.Parse(baseURL); err == nil {
			host := strings.ToLower(parsed.Hostname())
			if strings.HasSuffix(host, ".azure.com") || strings.HasSuffix(host, ".azure.cn") {
				return "claude-azure"
			}
		}
		return "claude-anthropic"
	}
	switch kind {
	case 1:
		return "gpt-openai"
	case 3:
		return "gpt-azure"
	case 24:
		return "gemini-google"
	case 33:
		return "claude-aws-bedrock"
	case 41:
		return "gemini-google-vertex"
	default:
		return "channel-type-" + strconv.Itoa(kind)
	}
}

func AggregateChannelTotals(rows []ChannelUsageInputRow, users []ChannelTotalsUser, previous *ChannelTotalsSnapshot, now int64, contributions map[int]map[string]int64) (*ChannelTotalsSnapshot, error) {
	var oldChannels map[string]ChannelTotalsChannelState
	var start int64
	var ready bool
	if previous != nil && previous.Metric == "channel_sync_delta" {
		oldChannels = previous.Channels
		start = previous.UpdatedAt
		ready = start > 0 && now-start >= 240 && now-start <= 360
	}
	state := ""
	if !ready {
		if start > 0 {
			state = "sampling_gap"
		} else {
			state = "awaiting_baseline"
		}
	}

	channels := make(map[string]ChannelTotalsChannelState, len(oldChannels)+len(rows))
	for k, v := range oldChannels {
		copied := v
		copied.RecentQuota = 0
		copied.Retained = true
		copied.DownstreamRecent = map[string]int64{}
		channels[k] = copied
	}

	countersChanged := false
	for _, row := range rows {
		key := strconv.Itoa(row.ID)
		amount, err := validateQuotaBound(row.UsedQuota)
		if err != nil {
			return nil, err
		}
		before, hasBefore := oldChannels[key]
		delta := amount
		if hasBefore {
			delta = amount - before.Quota
		}
		if delta < 0 {
			countersChanged = true
		}
		parts := make(map[string]int64)
		var partSum int64
		for ds, val := range contributions[row.ID] {
			parts[ds] = val
			partSum += val
		}
		parts["__unattributed__"] = amount - partSum

		priorParts := map[string]int64{"__unattributed__": before.Quota}
		if hasBefore && len(before.Downstreams) > 0 {
			priorParts = before.Downstreams
		}
		changes := make(map[string]int64)
		if hasBefore && len(before.Downstreams) == 0 {
			changes["__unattributed__"] = delta
		} else {
			allKeys := make(map[string]bool, len(parts)+len(priorParts))
			for ds := range parts {
				allKeys[ds] = true
			}
			for ds := range priorParts {
				allKeys[ds] = true
			}
			for ds := range allKeys {
				changes[ds] = parts[ds] - priorParts[ds]
			}
		}

		recentQuota := int64(0)
		downstreamRecent := map[string]int64{}
		if ready {
			if delta > 0 {
				recentQuota = delta
			}
			downstreamRecent = changes
		}
		channels[key] = ChannelTotalsChannelState{
			UserID:           row.CreatorID,
			Username:         row.Username,
			DisplayName:      row.DisplayName,
			Source:           ChannelSourceLabel(row.Type, row.BaseURL),
			Quota:            amount,
			RecentQuota:      recentQuota,
			Retained:         false,
			Downstreams:      parts,
			DownstreamRecent: downstreamRecent,
		}
	}
	if countersChanged {
		state = "counter_changed"
	}

	type groupKey struct {
		userID int
		source string
	}
	groupMap := make(map[groupKey]*ChannelTotalsGroup)
	groupDS := make(map[groupKey]map[string]*ChannelTotalsDownstream)
	for _, ch := range channels {
		gk := groupKey{userID: ch.UserID, source: ch.Source}
		g := groupMap[gk]
		if g == nil {
			g = &ChannelTotalsGroup{
				UserID:      ch.UserID,
				Username:    ch.Username,
				DisplayName: ch.DisplayName,
				Source:      ch.Source,
			}
			groupMap[gk] = g
			groupDS[gk] = make(map[string]*ChannelTotalsDownstream)
		}
		var err error
		if g.Quota, err = validateQuotaBound(g.Quota + ch.Quota); err != nil {
			return nil, err
		}
		if g.RecentQuota, err = validateQuotaBound(g.RecentQuota + ch.RecentQuota); err != nil {
			return nil, err
		}
		g.ChannelCount++
		if ch.Retained {
			g.RetainedCount++
		}
		parts := ch.Downstreams
		if len(parts) == 0 {
			parts = map[string]int64{"__unattributed__": ch.Quota}
		}
		allDS := make(map[string]bool, len(parts)+len(ch.DownstreamRecent))
		for ds := range parts {
			allDS[ds] = true
		}
		for ds := range ch.DownstreamRecent {
			allDS[ds] = true
		}
		for ds := range allDS {
			item := groupDS[gk][ds]
			if item == nil {
				item = &ChannelTotalsDownstream{Downstream: ds}
				groupDS[gk][ds] = item
			}
			item.Quota += parts[ds]
			item.RecentQuota += ch.DownstreamRecent[ds]
		}
	}

	outRows := make([]ChannelTotalsGroup, 0, len(groupMap))
	for gk, g := range groupMap {
		dsList := make([]ChannelTotalsDownstream, 0, len(groupDS[gk]))
		for _, item := range groupDS[gk] {
			if _, err := validateQuotaBound(absInt64(item.Quota)); err != nil {
				return nil, err
			}
			if _, err := validateQuotaBound(absInt64(item.RecentQuota)); err != nil {
				return nil, err
			}
			if state != "" {
				item.RecentQuota = 0
			}
			dsList = append(dsList, *item)
		}
		slices.SortFunc(dsList, func(a, b ChannelTotalsDownstream) int {
			return strings.Compare(a.Downstream, b.Downstream)
		})
		if state != "" {
			g.RecentQuota = 0
		}
		g.Downstreams = dsList
		outRows = append(outRows, *g)
	}
	slices.SortFunc(outRows, func(a, b ChannelTotalsGroup) int {
		if a.UserID != b.UserID {
			return a.UserID - b.UserID
		}
		return strings.Compare(a.Source, b.Source)
	})

	history := make([]ChannelTotalsInterval, 0)
	if previous != nil {
		for _, entry := range previous.History {
			if entry.Start >= now-dashboardRetentionDays*dashboardDaySeconds {
				history = append(history, entry)
			}
		}
		if previous.HistoryVersion == 1 && start > 0 && now > start {
			histRows := make([]ChannelTotalsHistoryRow, 0)
			for _, g := range outRows {
				dsChanged := make([]ChannelTotalsDownstream, 0)
				for _, p := range g.Downstreams {
					if p.RecentQuota != 0 {
						dsChanged = append(dsChanged, ChannelTotalsDownstream{
							Downstream: p.Downstream,
							Quota:      p.RecentQuota,
						})
					}
				}
				if g.RecentQuota != 0 || len(dsChanged) > 0 {
					histRows = append(histRows, ChannelTotalsHistoryRow{
						UserID:      g.UserID,
						Source:      g.Source,
						Quota:       g.RecentQuota,
						Downstreams: dsChanged,
					})
				}
			}
			history = append(history, ChannelTotalsInterval{
				Start: start,
				End:   now,
				Error: state,
				Rows:  histRows,
			})
		}
	}
	if len(history) > channelTotalsHistoryLimit {
		history = history[len(history)-channelTotalsHistoryLimit:]
	}

	windowStart, windowEnd := int64(0), int64(0)
	if ready {
		windowStart, windowEnd = start, now
	}
	return &ChannelTotalsSnapshot{
		Metric:         "channel_sync_delta",
		UpdatedAt:      now,
		WindowStart:    windowStart,
		WindowEnd:      windowEnd,
		Error:          "",
		RecentError:    state,
		Rows:           outRows,
		Users:          users,
		Channels:       channels,
		HistoryVersion: 1,
		History:        history,
	}, nil
}

func AggregateHourlyRows(rows []DownstreamHourlyRow, start int64, end int64) []DownstreamHourlyRow {
	type bucketKey struct {
		hour  int64
		model string
	}
	totals := make(map[bucketKey]*DownstreamHourlyRow)
	for _, row := range rows {
		if row.CreatedAt < start || row.CreatedAt >= end {
			continue
		}
		hour := row.CreatedAt - row.CreatedAt%3600
		modelName := row.ModelName
		if modelName == "" {
			modelName = "unknown"
		}
		key := bucketKey{hour: hour, model: modelName}
		entry := totals[key]
		if entry == nil {
			entry = &DownstreamHourlyRow{CreatedAt: hour, ModelName: modelName}
			totals[key] = entry
		}
		entry.Quota += row.Quota
		entry.TokenUsed += row.TokenUsed
		entry.Count += row.Count
	}
	out := make([]DownstreamHourlyRow, 0, len(totals))
	for _, entry := range totals {
		out = append(out, *entry)
	}
	slices.SortFunc(out, func(a, b DownstreamHourlyRow) int {
		if a.CreatedAt != b.CreatedAt {
			if a.CreatedAt < b.CreatedAt {
				return -1
			}
			return 1
		}
		return strings.Compare(a.ModelName, b.ModelName)
	})
	return out
}

func syncSingleSite(ctx context.Context, ds model.DispatchDownstreamConfig, previous *DashboardSiteSnapshot) DashboardSiteSnapshot {
	result := DashboardSiteSnapshot{
		Name: ds.Name,
		Data: []DownstreamHourlyRow{},
	}
	covered := make(map[int64]bool)
	if previous != nil {
		result.UpdatedAt = previous.UpdatedAt
		result.AvailableFrom = previous.AvailableFrom
		result.Data = append(result.Data, previous.Data...)
		for _, day := range previous.CoveredDays {
			covered[day] = true
		}
	}

	now := time.Now().Unix()
	today := now - now%dashboardDaySeconds
	earliest := today - (dashboardRetentionDays-1)*dashboardDaySeconds

	days := []int64{today, today - dashboardDaySeconds}
	for day := today - 2*dashboardDaySeconds; day >= earliest; day -= dashboardDaySeconds {
		if !covered[day] {
			days = append(days, day)
		}
	}
	logStat := ds.StatisticsMode == "log_stat"
	if logStat && len(days) > 3 {
		days = days[:3]
	}

	client, err := NewDownstreamClient(ds)
	if err != nil {
		result.Error = SafeFailure(err)
		return result
	}
	defer client.Close()

	for _, start := range days {
		if ctx.Err() != nil {
			break
		}
		end := min(start+dashboardDaySeconds, now+1)
		var rows []DownstreamHourlyRow
		if logStat {
			for hour := start; hour < end; hour += 3600 {
				if ctx.Err() != nil {
					break
				}
				quotaVal, qErr := client.GetLogStatQuota(ctx, hour, min(hour+3600, end))
				if qErr != nil {
					result.Error = SafeFailure(qErr)
					goto finalize
				}
				rows = append(rows, DownstreamHourlyRow{
					CreatedAt: hour,
					ModelName: "all models",
					Quota:     quotaVal,
				})
			}
			if ctx.Err() != nil {
				break
			}
		} else {
			rawRows, dErr := client.GetHourlyData(ctx, start, end)
			if dErr != nil {
				result.Error = SafeFailure(dErr)
				goto finalize
			}
			rows = AggregateHourlyRows(rawRows, start, end)
		}

		filtered := make([]DownstreamHourlyRow, 0, len(result.Data)+len(rows))
		for _, r := range result.Data {
			if r.CreatedAt >= earliest && (r.CreatedAt < start || r.CreatedAt >= start+dashboardDaySeconds) {
				filtered = append(filtered, r)
			}
		}
		filtered = append(filtered, rows...)
		result.Data = filtered
		covered[start] = true
		result.UpdatedAt = time.Now().Unix()
	}

finalize:
	coveredList := make([]int64, 0, len(covered))
	for day := range covered {
		if day >= earliest {
			coveredList = append(coveredList, day)
		}
	}
	slices.Sort(coveredList)
	result.CoveredDays = coveredList
	if logStat {
		avail := today
		for _, r := range result.Data {
			if r.CreatedAt < avail {
				avail = r.CreatedAt
			}
		}
		result.AvailableFrom = avail
	} else {
		result.AvailableFrom = earliest
	}
	return result
}

func loadPreviousDashboardSnapshots() (map[string]DashboardSiteSnapshot, *ChannelTotalsSnapshot) {
	prevSites := make(map[string]DashboardSiteSnapshot)
	if raw, err := model.GetDispatchSnapshot(model.DispatchSnapshotSites); err == nil && raw != "" {
		var sites []DashboardSiteSnapshot
		if common.UnmarshalJsonStr(raw, &sites) == nil {
			for _, s := range sites {
				prevSites[s.Name] = s
			}
		}
	}
	var prevTotals *ChannelTotalsSnapshot
	if raw, err := model.GetDispatchSnapshot(model.DispatchSnapshotChannelTotals); err == nil && raw != "" {
		var totals ChannelTotalsSnapshot
		if common.UnmarshalJsonStr(raw, &totals) == nil {
			prevTotals = &totals
		}
	}
	return prevSites, prevTotals
}

func loadLocalUsageTotalsInputs() ([]ChannelUsageInputRow, []ChannelTotalsUser, error) {
	var channels []model.Channel
	if err := model.DB.Select("id", "type", "base_url", "used_quota", "creator_id").Find(&channels).Error; err != nil {
		return nil, nil, err
	}
	var users []model.User
	if err := model.DB.Select("id", "username", "display_name").Find(&users).Error; err != nil {
		return nil, nil, err
	}
	userByID := make(map[int]model.User, len(users))
	outUsers := make([]ChannelTotalsUser, 0, len(users))
	for _, u := range users {
		userByID[u.Id] = u
		outUsers = append(outUsers, ChannelTotalsUser{
			ID:          u.Id,
			Username:    u.Username,
			DisplayName: u.DisplayName,
		})
	}
	outRows := make([]ChannelUsageInputRow, 0, len(channels))
	for _, ch := range channels {
		u := userByID[ch.CreatorId]
		outRows = append(outRows, ChannelUsageInputRow{
			ID:          ch.Id,
			Type:        ch.Type,
			BaseURL:     ptrStringValue(ch.BaseURL),
			UsedQuota:   ch.UsedQuota,
			CreatorID:   ch.CreatorId,
			Username:    u.Username,
			DisplayName: u.DisplayName,
		})
	}
	return outRows, outUsers, nil
}

func LastChannelTotalsUpdatedAt() int64 {
	raw, err := model.GetDispatchSnapshot(model.DispatchSnapshotChannelTotals)
	if err != nil || raw == "" {
		return 0
	}
	var parsed struct {
		UpdatedAt int64 `json:"updated_at"`
	}
	if common.UnmarshalJsonStr(raw, &parsed) != nil || parsed.UpdatedAt <= 0 {
		return 0
	}
	return parsed.UpdatedAt
}

// RunDashboardSyncOnce refreshes channel_totals and enabled downstream hourly usage snapshots,
// persisting them into dispatch_snapshots (and optionally mirroring DOWNSTREAM_USAGE_SNAPSHOT).
func RunDashboardSyncOnce(ctx context.Context, cfg model.DispatchConfig) error {
	_, err := RunDashboardSyncWithReport(ctx, cfg)
	return err
}

// RunDashboardSyncWithReport runs dashboard snapshot synchronization and returns per-site metrics.
func RunDashboardSyncWithReport(ctx context.Context, cfg model.DispatchConfig) (DashboardSyncReport, error) {
	report := DashboardSyncReport{}
	prevSites, prevTotals := loadPreviousDashboardSnapshots()
	now := time.Now().Unix()

	var nextTotals *ChannelTotalsSnapshot
	keepPrevTotals := prevTotals != nil && prevTotals.UpdatedAt > 0 && now-prevTotals.UpdatedAt >= 0 && now-prevTotals.UpdatedAt < 240
	if keepPrevTotals {
		// Avoid overwriting a fresh 5-minute baseline with a sampling_gap when triggered early
		// (e.g. manual dashboard sync or container restart).
		nextTotals = prevTotals
	} else {
		rows, users, err := loadLocalUsageTotalsInputs()
		if err == nil {
			contributions, cErr := model.DispatchDownstreamContributions()
			if cErr == nil {
				nextTotals, err = AggregateChannelTotals(rows, users, prevTotals, now, contributions)
			} else {
				err = cErr
			}
		}
		if err != nil {
			fallback := ChannelTotalsSnapshot{}
			if prevTotals != nil {
				fallback = *prevTotals
			}
			fallback.Error = "Channel usage snapshot unavailable"
			fallback.RecentError = "sync_failed"
			nextTotals = &fallback
		}
	}
	if nextTotals != nil {
		report.ChannelTotalsRows = len(nextTotals.Rows)
		report.ChannelTotalsError = nextTotals.Error
		report.RecentError = nextTotals.RecentError
	}

	enabled := make([]model.DispatchDownstreamConfig, 0, len(cfg.Downstreams))
	for _, ds := range cfg.Downstreams {
		if ds.Enabled && ds.StatisticsMode != "none" {
			enabled = append(enabled, ds)
		}
	}
	sites := make([]DashboardSiteSnapshot, len(enabled))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 5)
	for i, ds := range enabled {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			var prev *DashboardSiteSnapshot
			if existing, ok := prevSites[ds.Name]; ok {
				copyVal := existing
				prev = &copyVal
			}
			sites[i] = syncSingleSite(ctx, ds, prev)
		})
	}
	wg.Wait()

	report.SiteTotal = len(sites)
	report.Sites = make([]DashboardSiteSyncStat, 0, len(sites))
	for _, site := range sites {
		if site.Error == "" {
			report.SiteSucceeded++
		} else {
			report.SiteFailed++
		}
		report.Sites = append(report.Sites, DashboardSiteSyncStat{
			Name:  site.Name,
			Rows:  len(site.Data),
			Error: site.Error,
		})
	}

	sitesEncoded, err := common.Marshal(sites)
	if err != nil {
		return report, err
	}
	totalsEncoded, err := common.Marshal(nextTotals)
	if err != nil {
		return report, err
	}
	if err := model.SaveDispatchSnapshot(model.DispatchSnapshotSites, string(sitesEncoded), now); err != nil {
		return report, err
	}
	if !keepPrevTotals {
		if err := model.SaveDispatchSnapshot(model.DispatchSnapshotChannelTotals, string(totalsEncoded), now); err != nil {
			return report, err
		}
	}

	if mirrorPath := strings.TrimSpace(os.Getenv("DOWNSTREAM_USAGE_SNAPSHOT")); mirrorPath != "" {
		combined, mErr := common.Marshal(map[string]any{
			"sites":          sites,
			"channel_totals": nextTotals,
		})
		if mErr == nil {
			if dir := filepath.Dir(mirrorPath); dir != "" {
				_ = os.MkdirAll(dir, 0o755)
			}
			tmp := mirrorPath + ".tmp"
			if os.WriteFile(tmp, combined, 0o600) == nil {
				_ = os.Rename(tmp, mirrorPath)
			}
		}
	}
	return report, nil
}
