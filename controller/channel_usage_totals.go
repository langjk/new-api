package controller

import (
	"cmp"
	"net/http"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

type channelUsageDownstream struct {
	Downstream  string `json:"downstream"`
	Quota       int64  `json:"quota"`
	RecentQuota int64  `json:"recent_quota"`
	PeriodQuota int64  `json:"period_quota"`
}

type channelUsageGroup struct {
	UserID int `json:"user_id"`
	// ParentID is set on owner rows of supplier sub-accounts: the id of the
	// top-level supplier the sub-account's usage rolls up to.
	ParentID        int                      `json:"parent_id,omitempty"`
	ParentUsername  string                   `json:"parent_username,omitempty"`
	Username        string                   `json:"username"`
	DisplayName     string                   `json:"display_name"`
	Source          string                   `json:"source"`
	Quota           int64                    `json:"quota"`
	RecentQuota     int64                    `json:"recent_quota"`
	PeriodQuota     int64                    `json:"period_quota"`
	ChannelCount    int64                    `json:"channel_count"`
	RetainedCount   int64                    `json:"retained_count"`
	SettledQuota    int64                    `json:"settled_quota"`
	UnsettledQuota  int64                    `json:"unsettled_quota"`
	SettlementCount int64                    `json:"settlement_count"`
	LastSettledAt   int64                    `json:"last_settled_at,omitempty"`
	Downstreams     []channelUsageDownstream `json:"downstreams"`
}

type channelUsageUser struct {
	ID          int    `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
}

type channelUsageInterval struct {
	Start int64               `json:"start"`
	End   int64               `json:"end"`
	Error string              `json:"error"`
	Rows  []channelUsageGroup `json:"rows"`
}

type channelUsageRange struct {
	Active         bool   `json:"active"`
	RequestedStart int64  `json:"requested_start"`
	RequestedEnd   int64  `json:"requested_end"`
	ActualStart    int64  `json:"actual_start"`
	ActualEnd      int64  `json:"actual_end"`
	AvailableFrom  int64  `json:"available_from"`
	AvailableUntil int64  `json:"available_until"`
	Samples        int    `json:"samples"`
	Status         string `json:"status"`
}

type channelUsageTimelinePoint struct {
	CreatedAt int64  `json:"created_at"`
	Source    string `json:"source"`
	Quota     int64  `json:"quota"`
}

// Snapshot quotas are integers within JavaScript's exact range. Attribution
// corrections may be signed; owner and source consumption must be nonnegative.
func addChannelUsageAmount(target *int64, amount int64) bool {
	const limit int64 = 9007199254740991
	if amount < -limit || amount > limit || *target+amount < -limit || *target+amount > limit {
		return false
	}
	*target += amount
	return true
}

func addChannelUsageGroup(target *channelUsageGroup, row channelUsageGroup, period bool) bool {
	if row.Quota < 0 || row.RecentQuota < 0 {
		return false
	}
	parts := row.Downstreams
	if len(parts) == 0 {
		parts = []channelUsageDownstream{{Downstream: "__unattributed__", Quota: row.Quota, RecentQuota: row.RecentQuota}}
	}
	var total, recent int64
	for _, part := range parts {
		if part.Downstream == "" || !addChannelUsageAmount(&total, part.Quota) || !addChannelUsageAmount(&recent, part.RecentQuota) {
			return false
		}
	}
	if total != row.Quota || recent != row.RecentQuota {
		return false
	}
	if period {
		if !addChannelUsageAmount(&target.PeriodQuota, row.Quota) {
			return false
		}
	} else {
		if !addChannelUsageAmount(&target.Quota, row.Quota) || !addChannelUsageAmount(&target.RecentQuota, row.RecentQuota) {
			return false
		}
		target.ChannelCount += row.ChannelCount
		target.RetainedCount += row.RetainedCount
	}
	for _, part := range parts {
		index := -1
		for i := range target.Downstreams {
			if target.Downstreams[i].Downstream == part.Downstream {
				index = i
				break
			}
		}
		if index < 0 {
			target.Downstreams = append(target.Downstreams, channelUsageDownstream{Downstream: part.Downstream})
			index = len(target.Downstreams) - 1
		}
		dest := &target.Downstreams[index]
		if period {
			if !addChannelUsageAmount(&dest.PeriodQuota, part.Quota) {
				return false
			}
		} else if !addChannelUsageAmount(&dest.Quota, part.Quota) || !addChannelUsageAmount(&dest.RecentQuota, part.RecentQuota) {
			return false
		}
	}
	return true
}

// Owner filtering applies to cumulative and historical rows before aggregation.
// Only whitelisted summaries leave the server, never private channel baselines.
func GetChannelUsageTotals(c *gin.Context) {
	if c.GetInt("role") < common.RoleAdminUser || c.GetInt("id") <= 0 {
		common.ApiErrorT(c, "Unauthorized, insufficient privileges")
		return
	}
	ledgerReady := model.IsDispatchUsageLedgerReady()
	selection := channelUsageRange{Status: "all_time"}
	if c.Query("start_timestamp") != "" || c.Query("end_timestamp") != "" {
		start, end, ok := parseFlowQuotaTimeRange(c)
		if !ok {
			return
		}
		if ledgerReady {
			if end <= start || end-start > 5*366*86400 {
				common.ApiErrorT(c, "Select a valid time range")
				return
			}
		} else if end <= start || end-start > 30*86400 {
			common.ApiErrorT(c, "Select a valid time range of up to 30 days")
			return
		}
		selection.Active = true
		selection.RequestedStart, selection.RequestedEnd = start, end
		selection.Status = "complete"
	}
	if ledgerReady {
		allUsers := c.GetInt("role") >= common.RoleRootUser
		parentIDs, err := model.SubAccountParentIDs()
		if err != nil {
			common.ApiError(c, err)
			return
		}
		var visibleOwners []int
		if !allUsers {
			visibleOwners, err = model.SupervisedUserIDs(c.GetInt("id"))
			if err != nil {
				common.ApiError(c, err)
				return
			}
		}
		serveChannelUsageTotalsFromLedger(c, allUsers, visibleOwners, parentIDs, selection)
		return
	}
	type channelTotalsPayload struct {
		Metric      string                 `json:"metric"`
		UpdatedAt   int64                  `json:"updated_at"`
		WindowStart int64                  `json:"window_start"`
		WindowEnd   int64                  `json:"window_end"`
		Error       string                 `json:"error"`
		RecentError string                 `json:"recent_error"`
		Rows        []channelUsageGroup    `json:"rows"`
		Users       []channelUsageUser     `json:"users"`
		History     []channelUsageInterval `json:"history"`
	}
	var data *channelTotalsPayload
	if model.DB != nil {
		if rawDB, err := model.GetDispatchSnapshot(model.DispatchSnapshotChannelTotals); err == nil && rawDB != "" {
			var parsed channelTotalsPayload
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
		raw, err := os.ReadFile(path)
		var snapshot struct {
			Totals *channelTotalsPayload `json:"channel_totals"`
		}
		if err != nil || common.Unmarshal(raw, &snapshot) != nil || snapshot.Totals == nil || snapshot.Totals.UpdatedAt == 0 {
			common.ApiErrorT(c, "Downstream statistics are not available yet")
			return
		}
		data = snapshot.Totals
	}
	allUsers := c.GetInt("role") >= common.RoleRootUser
	parentIDs, err := model.SubAccountParentIDs()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	// A top-level supplier sees its sub-accounts' raw usage next to its own;
	// every party settles on the same quota at its own discount.
	var visibleOwners []int
	if !allUsers {
		visibleOwners, err = model.SupervisedUserIDs(c.GetInt("id"))
		if err != nil {
			common.ApiError(c, err)
			return
		}
	}
	owners := map[int]*channelUsageGroup{}
	sources := map[string]*channelUsageGroup{}
	for _, user := range data.Users {
		if allUsers || slices.Contains(visibleOwners, user.ID) {
			owners[user.ID] = &channelUsageGroup{UserID: user.ID, ParentID: parentIDs[user.ID], Username: user.Username, DisplayName: user.DisplayName, Downstreams: []channelUsageDownstream{}}
		}
	}
	selected := make([]channelUsageGroup, 0)
	timelineIntervals := make([]channelUsageInterval, 0)
	if len(data.History) > 0 {
		selection.AvailableFrom = data.History[0].Start
		selection.AvailableUntil = data.History[len(data.History)-1].End
	}
	if selection.Active {
		if selection.RequestedStart < selection.AvailableFrom || selection.RequestedEnd > selection.AvailableUntil+360 || data.Error != "" {
			selection.Status = "partial"
		}
		var previousEnd int64
		for _, interval := range data.History {
			if interval.End <= selection.RequestedStart || interval.Start >= selection.RequestedEnd {
				continue
			}
			if interval.Error != "" || interval.End-interval.Start < 240 || interval.End-interval.Start > 360 || (previousEnd != 0 && interval.Start != previousEnd) {
				selection.Status = "partial"
				previousEnd = interval.End
				continue
			}
			previousEnd = interval.End
			// Do not prorate cumulative increments into invented event timestamps.
			if interval.Start < selection.RequestedStart || interval.End > selection.RequestedEnd {
				continue
			}
			if selection.Samples == 0 {
				selection.ActualStart = interval.Start
			}
			selection.ActualEnd = interval.End
			selection.Samples++
			selected = append(selected, interval.Rows...)
			timelineIntervals = append(timelineIntervals, interval)
		}
		if selection.Samples == 0 {
			selection.Status = "unavailable"
		}
	} else {
		for _, interval := range data.History {
			if interval.Start <= 0 || interval.Error != "" || interval.End-interval.Start < 240 || interval.End-interval.Start > 360 {
				continue
			}
			timelineIntervals = append(timelineIntervals, interval)
		}
	}
	type timelineKey struct {
		hour   int64
		source string
	}
	timelineTotals := map[timelineKey]int64{}
	for _, interval := range timelineIntervals {
		hour := interval.Start - interval.Start%3600
		for _, row := range interval.Rows {
			if !allUsers && !slices.Contains(visibleOwners, row.UserID) {
				continue
			}
			if row.Quota < 0 {
				common.ApiErrorT(c, "Downstream statistics are not available yet")
				return
			}
			if row.Quota == 0 {
				continue
			}
			source := row.Source
			if source == "" {
				source = "unknown"
			}
			key := timelineKey{hour: hour, source: source}
			total := timelineTotals[key]
			if !addChannelUsageAmount(&total, row.Quota) {
				common.ApiErrorT(c, "Downstream statistics are not available yet")
				return
			}
			timelineTotals[key] = total
		}
	}
	timeline := make([]channelUsageTimelinePoint, 0, len(timelineTotals))
	for key, quota := range timelineTotals {
		timeline = append(timeline, channelUsageTimelinePoint{
			CreatedAt: key.hour,
			Source:    key.source,
			Quota:     quota,
		})
	}
	slices.SortFunc(timeline, func(a, b channelUsageTimelinePoint) int {
		if a.CreatedAt != b.CreatedAt {
			return cmp.Compare(a.CreatedAt, b.CreatedAt)
		}
		return strings.Compare(a.Source, b.Source)
	})
	for pass, rows := range [][]channelUsageGroup{data.Rows, selected} {
		for _, row := range rows {
			if !allUsers && !slices.Contains(visibleOwners, row.UserID) {
				continue
			}
			if owners[row.UserID] == nil {
				owners[row.UserID] = &channelUsageGroup{UserID: row.UserID, ParentID: parentIDs[row.UserID], Username: row.Username, DisplayName: row.DisplayName, Downstreams: []channelUsageDownstream{}}
			}
			if sources[row.Source] == nil {
				sources[row.Source] = &channelUsageGroup{Source: row.Source, Downstreams: []channelUsageDownstream{}}
			}
			for _, target := range []*channelUsageGroup{owners[row.UserID], sources[row.Source]} {
				if !addChannelUsageGroup(target, row, pass == 1) {
					common.ApiErrorT(c, "Downstream statistics are not available yet")
					return
				}
			}
		}
	}
	if err := applyAccountSettlementTotals(owners, allUsers, visibleOwners, parentIDs); err != nil {
		common.ApiError(c, err)
		return
	}
	parentIDList := make([]int, 0)
	for _, row := range owners {
		if row.ParentID > 0 {
			parentIDList = append(parentIDList, row.ParentID)
		}
	}
	parentSummaries, err := model.ResolveUserParents(parentIDList)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	userRows := make([]channelUsageGroup, 0, len(owners))
	sourceRows := make([]channelUsageGroup, 0, len(sources))
	for _, row := range owners {
		if row.ParentID > 0 {
			row.ParentUsername = parentSummaries[row.ParentID].Username
		}
		userRows = append(userRows, *row)
	}
	for _, row := range sources {
		sourceRows = append(sourceRows, *row)
	}
	sort.Slice(userRows, func(i, j int) bool {
		if userRows[i].Quota == userRows[j].Quota {
			return userRows[i].UserID < userRows[j].UserID
		}
		return userRows[i].Quota > userRows[j].Quota
	})
	sort.Slice(sourceRows, func(i, j int) bool { return sourceRows[i].Source < sourceRows[j].Source })
	errorText, recentErrorText := data.Error, data.RecentError
	if !allUsers {
		if errorText != "" {
			errorText = "sync_failed"
		}
		if recentErrorText != "" && recentErrorText != "awaiting_baseline" && recentErrorText != "counter_changed" {
			recentErrorText = "sync_failed"
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "quota_per_unit": common.QuotaPerUnit, "data": gin.H{
		"sources": sourceRows, "users": userRows, "timeline": timeline, "all_users": allUsers, "metric": data.Metric,
		"updated_at": data.UpdatedAt, "window_start": data.WindowStart, "window_end": data.WindowEnd,
		"error": errorText, "recent_error": recentErrorText, "range": selection,
	}})
}

func serveChannelUsageTotalsFromLedger(c *gin.Context, allUsers bool, visibleOwners []int, parentIDs map[int]int, selection channelUsageRange) {
	now := time.Now().Unix()
	var ownerFilter []int
	if !allUsers {
		ownerFilter = visibleOwners
	}

	var dbUsers []model.User
	userQuery := model.DB.Model(&model.User{}).Select("id", "username", "display_name", "created_at")
	if !allUsers {
		if len(visibleOwners) > 0 {
			userQuery = userQuery.Where("id IN ?", visibleOwners)
		} else {
			userQuery = userQuery.Where("1 = 0")
		}
	}
	if err := userQuery.Find(&dbUsers).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	var accountStartAt int64
	for _, u := range dbUsers {
		if u.CreatedAt > 0 && (accountStartAt == 0 || u.CreatedAt < accountStartAt) {
			accountStartAt = u.CreatedAt
		}
	}

	totalRows, maxUpdatedAt, err := model.LoadDispatchUsageTotals(ownerFilter)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	countRows, err := model.LoadDispatchChannelCounts(ownerFilter)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	windowStart := now - 300
	windowEnd := now
	recentRows, err := model.LoadDispatchUsageSyncLogDeltas(windowStart, windowEnd, ownerFilter)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	owners := make(map[int]*channelUsageGroup, len(dbUsers))
	sources := make(map[string]*channelUsageGroup)
	ownerDS := make(map[int]map[string]*channelUsageDownstream)
	sourceDS := make(map[string]map[string]*channelUsageDownstream)

	ensureOwner := func(uid int) *channelUsageGroup {
		if g := owners[uid]; g != nil {
			return g
		}
		g := &channelUsageGroup{
			UserID:      uid,
			ParentID:    parentIDs[uid],
			Downstreams: []channelUsageDownstream{},
		}
		owners[uid] = g
		ownerDS[uid] = make(map[string]*channelUsageDownstream)
		return g
	}
	ensureSource := func(src string) *channelUsageGroup {
		if src == "" {
			src = "unknown"
		}
		if g := sources[src]; g != nil {
			return g
		}
		g := &channelUsageGroup{
			Source:      src,
			Downstreams: []channelUsageDownstream{},
		}
		sources[src] = g
		sourceDS[src] = make(map[string]*channelUsageDownstream)
		return g
	}
	getDS := func(m map[string]*channelUsageDownstream, ds string) *channelUsageDownstream {
		if ds == "" {
			ds = "__unattributed__"
		}
		if item := m[ds]; item != nil {
			return item
		}
		item := &channelUsageDownstream{Downstream: ds}
		m[ds] = item
		return item
	}

	for _, u := range dbUsers {
		g := ensureOwner(u.Id)
		g.Username = u.Username
		g.DisplayName = u.DisplayName
	}

	for _, row := range totalRows {
		og := ensureOwner(row.UserId)
		sg := ensureSource(row.Source)
		if !addChannelUsageAmount(&og.Quota, row.Quota) || !addChannelUsageAmount(&sg.Quota, row.Quota) {
			common.ApiErrorT(c, "Downstream statistics are not available yet")
			return
		}
		ods := getDS(ownerDS[row.UserId], row.Downstream)
		sds := getDS(sourceDS[sg.Source], row.Downstream)
		if !addChannelUsageAmount(&ods.Quota, row.Quota) || !addChannelUsageAmount(&sds.Quota, row.Quota) {
			common.ApiErrorT(c, "Downstream statistics are not available yet")
			return
		}
	}

	for _, cnt := range countRows {
		og := ensureOwner(cnt.UserId)
		sg := ensureSource(cnt.Source)
		og.ChannelCount += cnt.Count
		sg.ChannelCount += cnt.Count
	}

	for _, row := range recentRows {
		og := ensureOwner(row.UserId)
		sg := ensureSource(row.Source)
		if !addChannelUsageAmount(&og.RecentQuota, row.Quota) || !addChannelUsageAmount(&sg.RecentQuota, row.Quota) {
			common.ApiErrorT(c, "Downstream statistics are not available yet")
			return
		}
		ods := getDS(ownerDS[row.UserId], row.Downstream)
		sds := getDS(sourceDS[sg.Source], row.Downstream)
		if !addChannelUsageAmount(&ods.RecentQuota, row.Quota) || !addChannelUsageAmount(&sds.RecentQuota, row.Quota) {
			common.ApiErrorT(c, "Downstream statistics are not available yet")
			return
		}
	}

	type timelineKey struct {
		bucket int64
		source string
	}
	timelineTotals := make(map[timelineKey]int64)
	dailyTimelineTotals := make(map[timelineKey]int64)
	availableFrom := model.GetDispatchUsageLedgerAvailableFrom()
	if accountStartAt == 0 {
		accountStartAt = availableFrom
	}
	selection.AvailableFrom = availableFrom
	selection.AvailableUntil = now
	aggregatePeriodByDay := selection.Active && selection.RequestedEnd-selection.RequestedStart > 30*86400

	addPeriodDelta := func(hourStart int64, userID int, source string, downstream string, quota int64) bool {
		if quota == 0 {
			return true
		}
		og := ensureOwner(userID)
		sg := ensureSource(source)
		if !addChannelUsageAmount(&og.PeriodQuota, quota) || !addChannelUsageAmount(&sg.PeriodQuota, quota) {
			return false
		}
		ods := getDS(ownerDS[userID], downstream)
		sds := getDS(sourceDS[sg.Source], downstream)
		if !addChannelUsageAmount(&ods.PeriodQuota, quota) || !addChannelUsageAmount(&sds.PeriodQuota, quota) {
			return false
		}
		bucket := hourStart
		if aggregatePeriodByDay {
			dayDate := model.DailyStatementDateForUnix(hourStart)
			if ds, _, err := model.DailyStatementDayBounds(dayDate); err == nil {
				bucket = ds
			}
		}
		key := timelineKey{bucket: bucket, source: sg.Source}
		total := timelineTotals[key]
		if !addChannelUsageAmount(&total, quota) {
			return false
		}
		timelineTotals[key] = total
		return true
	}

	if selection.Active {
		start, end := selection.RequestedStart, selection.RequestedEnd
		if availableFrom > 0 && end < availableFrom {
			selection.Status = "unavailable"
			selection.Samples = 0
		} else {
			actualStart := start
			if availableFrom > 0 && start < availableFrom {
				selection.Status = "partial"
				actualStart = availableFrom
			}
			actualEnd := min(end, now)
			if actualEnd < actualStart {
				actualEnd = actualStart
			}
			selection.ActualStart = actualStart
			selection.ActualEnd = actualEnd
			selection.Samples = max(1, int((actualEnd-actualStart)/3600)+1)

			// Split [start, end] into full hourly buckets (from dispatch_usage_hourly)
			// plus any sub-hour boundary edges (from dispatch_channel_sync_logs).
			firstFullHour := start
			if rem := start % 3600; rem != 0 {
				firstFullHour = start - rem + 3600
			}
			lastFullHour := end - end%3600
			if (end+1)%3600 != 0 {
				lastFullHour -= 3600
			}

			if firstFullHour <= lastFullHour {
				hourlyRows, hErr := model.LoadDispatchUsageHourly(firstFullHour, lastFullHour, ownerFilter)
				if hErr != nil {
					common.ApiError(c, hErr)
					return
				}
				for _, hr := range hourlyRows {
					if !addPeriodDelta(hr.HourStart, hr.UserId, hr.Source, hr.Downstream, hr.Quota) {
						common.ApiErrorT(c, "Downstream statistics are not available yet")
						return
					}
				}
				if start < firstFullHour {
					leftRows, lErr := model.LoadDispatchUsageSyncLogDeltas(start, firstFullHour-1, ownerFilter)
					if lErr != nil {
						common.ApiError(c, lErr)
						return
					}
					for _, lr := range leftRows {
						if !addPeriodDelta(lr.HourStart, lr.UserId, lr.Source, lr.Downstream, lr.Quota) {
							common.ApiErrorT(c, "Downstream statistics are not available yet")
							return
						}
					}
				}
				if lastFullHour+3599 < end {
					rightRows, rErr := model.LoadDispatchUsageSyncLogDeltas(lastFullHour+3600, end, ownerFilter)
					if rErr != nil {
						common.ApiError(c, rErr)
						return
					}
					for _, rr := range rightRows {
						if !addPeriodDelta(rr.HourStart, rr.UserId, rr.Source, rr.Downstream, rr.Quota) {
							common.ApiErrorT(c, "Downstream statistics are not available yet")
							return
						}
					}
				}
			} else {
				edgeRows, eErr := model.LoadDispatchUsageSyncLogDeltas(start, end, ownerFilter)
				if eErr != nil {
					common.ApiError(c, eErr)
					return
				}
				for _, er := range edgeRows {
					if !addPeriodDelta(er.HourStart, er.UserId, er.Source, er.Downstream, er.Quota) {
						common.ApiErrorT(c, "Downstream statistics are not available yet")
						return
					}
				}
			}
		}
	} else {
		sinceHour := (now - 30*86400) - (now-30*86400)%3600
		endHour := now - now%3600
		hourlyRows, hErr := model.LoadDispatchUsageHourly(sinceHour, endHour, ownerFilter)
		if hErr != nil {
			common.ApiError(c, hErr)
			return
		}
		for _, hr := range hourlyRows {
			if hr.Quota == 0 {
				continue
			}
			src := hr.Source
			if src == "" {
				src = "unknown"
			}
			key := timelineKey{bucket: hr.HourStart, source: src}
			total := timelineTotals[key]
			if !addChannelUsageAmount(&total, hr.Quota) {
				common.ApiErrorT(c, "Downstream statistics are not available yet")
				return
			}
			timelineTotals[key] = total
		}

		// Build full all-time daily timeline starting from earliest recorded usage.
		_ = model.EnsureDailyStatementsSettled(now, false)
		todayStr := model.DailyStatementDateForUnix(now)
		settledRuns, runsErr := model.LoadDailyStatementRunsInRange("0001-01-01", todayStr)
		settledRows, stmtErr := model.LoadDailyStatementsInRange("0001-01-01", todayStr, ownerFilter)
		if runsErr == nil && stmtErr == nil && len(settledRuns) > 0 {
			settledDates := make(map[string]bool, len(settledRuns))
			for _, r := range settledRuns {
				settledDates[r.StatementDate] = true
			}
			for _, sr := range settledRows {
				if sr.Quota == 0 {
					continue
				}
				src := sr.Source
				if src == "" {
					src = "unknown"
				}
				key := timelineKey{bucket: sr.DayStart, source: src}
				total := dailyTimelineTotals[key]
				if !addChannelUsageAmount(&total, sr.Quota) {
					common.ApiErrorT(c, "Downstream statistics are not available yet")
					return
				}
				dailyTimelineTotals[key] = total
			}
			// Include live today and unsettled yesterday from the 30-day hourly slice.
			for _, hr := range hourlyRows {
				if hr.Quota == 0 {
					continue
				}
				dayDate := model.DailyStatementDateForUnix(hr.HourStart)
				if settledDates[dayDate] {
					continue
				}
				dayStart, _, bErr := model.DailyStatementDayBounds(dayDate)
				if bErr != nil {
					continue
				}
				src := hr.Source
				if src == "" {
					src = "unknown"
				}
				key := timelineKey{bucket: dayStart, source: src}
				total := dailyTimelineTotals[key]
				if !addChannelUsageAmount(&total, hr.Quota) {
					common.ApiErrorT(c, "Downstream statistics are not available yet")
					return
				}
				dailyTimelineTotals[key] = total
			}
		} else {
			// Fallback when daily statement tables are empty/not migrated: aggregate all hourly ledger rows by UTC+8 day.
			allHourly, allErr := model.LoadDispatchUsageHourly(0, endHour, ownerFilter)
			if allErr != nil {
				common.ApiError(c, allErr)
				return
			}
			for _, hr := range allHourly {
				if hr.Quota == 0 {
					continue
				}
				dayDate := model.DailyStatementDateForUnix(hr.HourStart)
				dayStart, _, bErr := model.DailyStatementDayBounds(dayDate)
				if bErr != nil {
					continue
				}
				src := hr.Source
				if src == "" {
					src = "unknown"
				}
				key := timelineKey{bucket: dayStart, source: src}
				total := dailyTimelineTotals[key]
				if !addChannelUsageAmount(&total, hr.Quota) {
					common.ApiErrorT(c, "Downstream statistics are not available yet")
					return
				}
				dailyTimelineTotals[key] = total
			}
		}
	}

	materializeTimeline := func(totals map[timelineKey]int64) []channelUsageTimelinePoint {
		out := make([]channelUsageTimelinePoint, 0, len(totals))
		for key, quota := range totals {
			if quota == 0 {
				continue
			}
			out = append(out, channelUsageTimelinePoint{
				CreatedAt: key.bucket,
				Source:    key.source,
				Quota:     quota,
			})
		}
		slices.SortFunc(out, func(a, b channelUsageTimelinePoint) int {
			if a.CreatedAt != b.CreatedAt {
				return cmp.Compare(a.CreatedAt, b.CreatedAt)
			}
			return strings.Compare(a.Source, b.Source)
		})
		return out
	}
	timeline := materializeTimeline(timelineTotals)
	dailyTimeline := materializeTimeline(dailyTimelineTotals)

	if err := applyAccountSettlementTotals(owners, allUsers, visibleOwners, parentIDs); err != nil {
		common.ApiError(c, err)
		return
	}
	parentIDList := make([]int, 0)
	for _, row := range owners {
		if row.ParentID > 0 {
			parentIDList = append(parentIDList, row.ParentID)
		}
	}
	parentSummaries, err := model.ResolveUserParents(parentIDList)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	materializeDS := func(m map[string]*channelUsageDownstream) []channelUsageDownstream {
		out := make([]channelUsageDownstream, 0, len(m))
		for _, item := range m {
			out = append(out, *item)
		}
		slices.SortFunc(out, func(a, b channelUsageDownstream) int {
			return strings.Compare(a.Downstream, b.Downstream)
		})
		return out
	}

	userRows := make([]channelUsageGroup, 0, len(owners))
	for uid, row := range owners {
		if row.ParentID > 0 {
			row.ParentUsername = parentSummaries[row.ParentID].Username
		}
		row.Downstreams = materializeDS(ownerDS[uid])
		userRows = append(userRows, *row)
	}
	sourceRows := make([]channelUsageGroup, 0, len(sources))
	for src, row := range sources {
		row.Downstreams = materializeDS(sourceDS[src])
		sourceRows = append(sourceRows, *row)
	}

	sort.Slice(userRows, func(i, j int) bool {
		if userRows[i].Quota == userRows[j].Quota {
			return userRows[i].UserID < userRows[j].UserID
		}
		return userRows[i].Quota > userRows[j].Quota
	})
	sort.Slice(sourceRows, func(i, j int) bool { return sourceRows[i].Source < sourceRows[j].Source })

	updatedAt := max(maxUpdatedAt, now)
	c.JSON(http.StatusOK, gin.H{"success": true, "quota_per_unit": common.QuotaPerUnit, "data": gin.H{
		"sources": sourceRows, "users": userRows, "timeline": timeline, "daily_timeline": dailyTimeline,
		"account_start_at": accountStartAt, "all_users": allUsers, "metric": "channel_sync_delta",
		"updated_at": updatedAt, "window_start": windowStart, "window_end": windowEnd,
		"error": "", "recent_error": "", "range": selection,
	}})
}

func applyAccountSettlementTotals(owners map[int]*channelUsageGroup, allUsers bool, visibleOwners []int, parentIDs map[int]int) error {
	var ownerFilter []int
	if !allUsers {
		ownerFilter = visibleOwners
	}
	settledTotals, err := model.LoadActiveAccountSettlementTotals(ownerFilter)
	if err != nil {
		return err
	}
	missingUIDs := make([]int, 0)
	for uid := range settledTotals {
		if owners[uid] == nil && uid > 0 {
			owners[uid] = &channelUsageGroup{
				UserID:      uid,
				ParentID:    parentIDs[uid],
				Downstreams: []channelUsageDownstream{},
			}
			missingUIDs = append(missingUIDs, uid)
		}
	}
	if len(missingUIDs) > 0 && model.DB != nil {
		var missingUsers []model.User
		if err := model.DB.Unscoped().Select("id", "username", "display_name").Where("id IN ?", missingUIDs).Find(&missingUsers).Error; err != nil {
			return err
		}
		for _, u := range missingUsers {
			if row := owners[u.Id]; row != nil {
				row.Username = u.Username
				row.DisplayName = u.DisplayName
			}
		}
	}
	for uid, row := range owners {
		st := settledTotals[uid]
		row.SettledQuota = st.SettledQuota
		row.UnsettledQuota = row.Quota - st.SettledQuota
		row.SettlementCount = st.SettlementCount
		row.LastSettledAt = st.LastSettledAt
	}
	return nil
}
