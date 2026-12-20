package controller

import (
	"cmp"
	"net/http"
	"os"
	"slices"
	"sort"
	"strconv"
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

type channelAccountSourceMember struct {
	UserID       int    `json:"user_id"`
	Username     string `json:"username"`
	DisplayName  string `json:"display_name"`
	IsSubAccount bool   `json:"is_sub_account"`
	ChannelCount int64  `json:"channel_count"`
	Quota        int64  `json:"quota"`
	RecentQuota  int64  `json:"recent_quota"`
	PeriodQuota  int64  `json:"period_quota"`
}

type channelAccountSourceGroup struct {
	UserID          int                          `json:"user_id"`
	Username        string                       `json:"username"`
	DisplayName     string                       `json:"display_name"`
	Source          string                       `json:"source"`
	Quota           int64                        `json:"quota"`
	RecentQuota     int64                        `json:"recent_quota"`
	PeriodQuota     int64                        `json:"period_quota"`
	ChannelCount    int64                        `json:"channel_count"`
	SubAccountCount int                          `json:"sub_account_count"`
	Members         []channelAccountSourceMember `json:"members"`
}

type channelCreatedRange struct {
	Active bool  `json:"active"`
	Start  int64 `json:"start"`
	End    int64 `json:"end"`
}

type channelUsageScopeFilters struct {
	Sources      []string
	SourceSet    map[string]bool
	CreatedRange channelCreatedRange
}

type userSourcePairKey struct {
	userID int
	source string
}

type userSourceTotals struct {
	UserID       int
	Source       string
	Quota        int64
	RecentQuota  int64
	PeriodQuota  int64
	ChannelCount int64
}

func parseChannelUsageScopeFilters(c *gin.Context) (channelUsageScopeFilters, bool) {
	var out channelUsageScopeFilters
	if rawSources := strings.TrimSpace(c.Query("sources")); rawSources != "" {
		sourceSet := make(map[string]bool)
		sources := make([]string, 0)
		for part := range strings.SplitSeq(rawSources, ",") {
			src := strings.TrimSpace(part)
			if src == "" {
				continue
			}
			if len(src) > 64 {
				common.ApiErrorT(c, "Invalid parameters")
				return out, false
			}
			if !sourceSet[src] {
				sourceSet[src] = true
				sources = append(sources, src)
			}
		}
		if len(sources) > 0 {
			slices.Sort(sources)
			out.Sources = sources
			out.SourceSet = sourceSet
		}
	}

	if rawStart := strings.TrimSpace(c.Query("channel_created_start")); rawStart != "" {
		v, err := strconv.ParseInt(rawStart, 10, 64)
		if err != nil || v < 0 {
			common.ApiErrorT(c, "Select a valid time range")
			return out, false
		}
		out.CreatedRange.Start = v
	}
	if rawEnd := strings.TrimSpace(c.Query("channel_created_end")); rawEnd != "" {
		v, err := strconv.ParseInt(rawEnd, 10, 64)
		if err != nil || v < 0 {
			common.ApiErrorT(c, "Select a valid time range")
			return out, false
		}
		out.CreatedRange.End = v
	}
	if out.CreatedRange.Start > 0 || out.CreatedRange.End > 0 {
		if out.CreatedRange.Start > 0 && out.CreatedRange.End > 0 && out.CreatedRange.End < out.CreatedRange.Start {
			common.ApiErrorT(c, "Select a valid time range")
			return out, false
		}
		out.CreatedRange.Active = true
	}
	return out, true
}

func buildAccountSourceGroups(
	pairs map[userSourcePairKey]*userSourceTotals,
	owners map[int]*channelUsageGroup,
	parentIDs map[int]int,
	parentSummaries map[int]model.UserParentSummary,
	allUsers bool,
	visibleOwners []int,
) ([]channelAccountSourceGroup, bool) {
	type groupKey struct {
		topUserID int
		source    string
	}
	grouped := make(map[groupKey]*channelAccountSourceGroup, len(pairs))
	for _, pair := range pairs {
		if pair.ChannelCount == 0 && pair.Quota == 0 && pair.RecentQuota == 0 && pair.PeriodQuota == 0 {
			continue
		}
		topID := pair.UserID
		if pid := parentIDs[pair.UserID]; pid > 0 && (allUsers || slices.Contains(visibleOwners, pid)) {
			topID = pid
		}
		gk := groupKey{topUserID: topID, source: pair.Source}
		g := grouped[gk]
		if g == nil {
			username, displayName := "", ""
			if topOwner := owners[topID]; topOwner != nil {
				username = topOwner.Username
				displayName = topOwner.DisplayName
			}
			if username == "" {
				if ps, ok := parentSummaries[topID]; ok {
					username = ps.Username
				}
			}
			g = &channelAccountSourceGroup{
				UserID:      topID,
				Username:    username,
				DisplayName: displayName,
				Source:      pair.Source,
				Members:     make([]channelAccountSourceMember, 0, 1),
			}
			grouped[gk] = g
		}
		if !addChannelUsageAmount(&g.Quota, pair.Quota) ||
			!addChannelUsageAmount(&g.RecentQuota, pair.RecentQuota) ||
			!addChannelUsageAmount(&g.PeriodQuota, pair.PeriodQuota) {
			return nil, false
		}
		g.ChannelCount += pair.ChannelCount
		memberUsername, memberDisplayName := "", ""
		if owner := owners[pair.UserID]; owner != nil {
			memberUsername = owner.Username
			memberDisplayName = owner.DisplayName
		}
		isSub := topID != pair.UserID
		if isSub {
			g.SubAccountCount++
		}
		g.Members = append(g.Members, channelAccountSourceMember{
			UserID:       pair.UserID,
			Username:     memberUsername,
			DisplayName:  memberDisplayName,
			IsSubAccount: isSub,
			ChannelCount: pair.ChannelCount,
			Quota:        pair.Quota,
			RecentQuota:  pair.RecentQuota,
			PeriodQuota:  pair.PeriodQuota,
		})
	}

	out := make([]channelAccountSourceGroup, 0, len(grouped))
	for _, g := range grouped {
		slices.SortFunc(g.Members, func(a, b channelAccountSourceMember) int {
			if a.Quota != b.Quota {
				return cmp.Compare(b.Quota, a.Quota)
			}
			return cmp.Compare(a.UserID, b.UserID)
		})
		out = append(out, *g)
	}
	slices.SortFunc(out, func(a, b channelAccountSourceGroup) int {
		if a.Quota != b.Quota {
			return cmp.Compare(b.Quota, a.Quota)
		}
		if a.Username != b.Username {
			return strings.Compare(a.Username, b.Username)
		}
		if a.UserID != b.UserID {
			return cmp.Compare(a.UserID, b.UserID)
		}
		return strings.Compare(a.Source, b.Source)
	})
	return out, true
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
	scopeFilters, ok := parseChannelUsageScopeFilters(c)
	if !ok {
		return
	}
	ledgerReady := model.IsDispatchUsageLedgerReady()
	selection := channelUsageRange{Status: "all_time"}
	if !scopeFilters.CreatedRange.Active && (c.Query("start_timestamp") != "" || c.Query("end_timestamp") != "") {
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
	if ledgerReady || scopeFilters.CreatedRange.Active {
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
		serveChannelUsageTotalsFromLedger(c, allUsers, visibleOwners, parentIDs, selection, scopeFilters)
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
	availableSourceSet := make(map[string]bool)
	for _, src := range scopeFilters.Sources {
		availableSourceSet[src] = true
	}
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
			availableSourceSet[source] = true
			if len(scopeFilters.SourceSet) > 0 && !scopeFilters.SourceSet[source] {
				continue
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
	userSourcePairs := make(map[userSourcePairKey]*userSourceTotals)
	ensurePair := func(uid int, src string) *userSourceTotals {
		if src == "" {
			src = "unknown"
		}
		k := userSourcePairKey{userID: uid, source: src}
		if p := userSourcePairs[k]; p != nil {
			return p
		}
		p := &userSourceTotals{UserID: uid, Source: src}
		userSourcePairs[k] = p
		return p
	}
	for pass, rows := range [][]channelUsageGroup{data.Rows, selected} {
		for _, row := range rows {
			if !allUsers && !slices.Contains(visibleOwners, row.UserID) {
				continue
			}
			src := row.Source
			if src == "" {
				src = "unknown"
			}
			availableSourceSet[src] = true
			if len(scopeFilters.SourceSet) > 0 && !scopeFilters.SourceSet[src] {
				continue
			}
			if owners[row.UserID] == nil {
				owners[row.UserID] = &channelUsageGroup{UserID: row.UserID, ParentID: parentIDs[row.UserID], Username: row.Username, DisplayName: row.DisplayName, Downstreams: []channelUsageDownstream{}}
			}
			if sources[src] == nil {
				sources[src] = &channelUsageGroup{Source: src, Downstreams: []channelUsageDownstream{}}
			}
			for _, target := range []*channelUsageGroup{owners[row.UserID], sources[src]} {
				if !addChannelUsageGroup(target, row, pass == 1) {
					common.ApiErrorT(c, "Downstream statistics are not available yet")
					return
				}
			}
			pair := ensurePair(row.UserID, src)
			if pass == 1 {
				if !addChannelUsageAmount(&pair.PeriodQuota, row.Quota) {
					common.ApiErrorT(c, "Downstream statistics are not available yet")
					return
				}
			} else {
				if !addChannelUsageAmount(&pair.Quota, row.Quota) || !addChannelUsageAmount(&pair.RecentQuota, row.RecentQuota) {
					common.ApiErrorT(c, "Downstream statistics are not available yet")
					return
				}
				pair.ChannelCount += row.ChannelCount
			}
		}
	}
	scopeFiltered := len(scopeFilters.SourceSet) > 0
	if err := applyAccountSettlementTotals(owners, allUsers, visibleOwners, parentIDs, !scopeFiltered); err != nil {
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
	accountSourceRows, ok := buildAccountSourceGroups(userSourcePairs, owners, parentIDs, parentSummaries, allUsers, visibleOwners)
	if !ok {
		common.ApiErrorT(c, "Downstream statistics are not available yet")
		return
	}
	availableSources := make([]string, 0, len(availableSourceSet))
	for src := range availableSourceSet {
		availableSources = append(availableSources, src)
	}
	slices.Sort(availableSources)
	userRows := make([]channelUsageGroup, 0, len(owners))
	sourceRows := make([]channelUsageGroup, 0, len(sources))
	for _, row := range owners {
		if scopeFiltered && row.Quota == 0 && row.ChannelCount == 0 && row.RecentQuota == 0 && row.PeriodQuota == 0 {
			continue
		}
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
		"sources": sourceRows, "users": userRows, "account_sources": accountSourceRows,
		"available_sources": availableSources, "active_sources": scopeFilters.Sources,
		"channel_created_range": scopeFilters.CreatedRange,
		"timeline":              timeline, "all_users": allUsers, "metric": data.Metric,
		"updated_at": data.UpdatedAt, "window_start": data.WindowStart, "window_end": data.WindowEnd,
		"error": errorText, "recent_error": recentErrorText, "range": selection,
	}})
}

func serveChannelUsageTotalsFromLedger(c *gin.Context, allUsers bool, visibleOwners []int, parentIDs map[int]int, selection channelUsageRange, scopeFilters channelUsageScopeFilters) {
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

	owners := make(map[int]*channelUsageGroup, len(dbUsers))
	sources := make(map[string]*channelUsageGroup)
	ownerDS := make(map[int]map[string]*channelUsageDownstream)
	sourceDS := make(map[string]map[string]*channelUsageDownstream)
	userSourcePairs := make(map[userSourcePairKey]*userSourceTotals)
	availableSourceSet := make(map[string]bool)
	for _, src := range scopeFilters.Sources {
		availableSourceSet[src] = true
	}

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
	ensurePair := func(uid int, src string) *userSourceTotals {
		if src == "" {
			src = "unknown"
		}
		k := userSourcePairKey{userID: uid, source: src}
		if p := userSourcePairs[k]; p != nil {
			return p
		}
		p := &userSourceTotals{UserID: uid, Source: src}
		userSourcePairs[k] = p
		return p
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
	matchesSource := func(src string) bool {
		if len(scopeFilters.SourceSet) == 0 {
			return true
		}
		if src == "" {
			src = "unknown"
		}
		return scopeFilters.SourceSet[src]
	}

	for _, u := range dbUsers {
		g := ensureOwner(u.Id)
		g.Username = u.Username
		g.DisplayName = u.DisplayName
	}

	type timelineKey struct {
		bucket int64
		source string
	}
	timelineTotals := make(map[timelineKey]int64)
	dailyTimelineTotals := make(map[timelineKey]int64)

	var maxUpdatedAt int64
	var windowStart, windowEnd int64

	if scopeFilters.CreatedRange.Active {
		createdRows, err := model.LoadDispatchChannelUsageByCreatedRange(ownerFilter, scopeFilters.CreatedRange.Start, scopeFilters.CreatedRange.End)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		for _, row := range createdRows {
			src := row.Source
			if src == "" {
				src = "unknown"
			}
			availableSourceSet[src] = true
			if !matchesSource(src) {
				continue
			}
			og := ensureOwner(row.UserId)
			sg := ensureSource(src)
			pair := ensurePair(row.UserId, src)
			if !addChannelUsageAmount(&og.Quota, row.Quota) ||
				!addChannelUsageAmount(&sg.Quota, row.Quota) ||
				!addChannelUsageAmount(&pair.Quota, row.Quota) {
				common.ApiErrorT(c, "Downstream statistics are not available yet")
				return
			}
			og.ChannelCount += row.Count
			sg.ChannelCount += row.Count
			pair.ChannelCount += row.Count
		}
		maxUpdatedAt = now
	} else {
		totalRows, ledgerUpdatedAt, err := model.LoadDispatchUsageTotals(ownerFilter)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		maxUpdatedAt = ledgerUpdatedAt
		countRows, err := model.LoadDispatchChannelCounts(ownerFilter)
		if err != nil {
			common.ApiError(c, err)
			return
		}

		windowStart = now - 300
		windowEnd = now
		recentRows, err := model.LoadDispatchUsageSyncLogDeltas(windowStart, windowEnd, ownerFilter)
		if err != nil {
			common.ApiError(c, err)
			return
		}

		for _, row := range totalRows {
			src := row.Source
			if src == "" {
				src = "unknown"
			}
			availableSourceSet[src] = true
			if !matchesSource(src) {
				continue
			}
			og := ensureOwner(row.UserId)
			sg := ensureSource(src)
			pair := ensurePair(row.UserId, src)
			if !addChannelUsageAmount(&og.Quota, row.Quota) ||
				!addChannelUsageAmount(&sg.Quota, row.Quota) ||
				!addChannelUsageAmount(&pair.Quota, row.Quota) {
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
			src := cnt.Source
			if src == "" {
				src = "unknown"
			}
			availableSourceSet[src] = true
			if !matchesSource(src) {
				continue
			}
			og := ensureOwner(cnt.UserId)
			sg := ensureSource(src)
			pair := ensurePair(cnt.UserId, src)
			og.ChannelCount += cnt.Count
			sg.ChannelCount += cnt.Count
			pair.ChannelCount += cnt.Count
		}

		for _, row := range recentRows {
			src := row.Source
			if src == "" {
				src = "unknown"
			}
			if !matchesSource(src) {
				continue
			}
			og := ensureOwner(row.UserId)
			sg := ensureSource(src)
			pair := ensurePair(row.UserId, src)
			if !addChannelUsageAmount(&og.RecentQuota, row.Quota) ||
				!addChannelUsageAmount(&sg.RecentQuota, row.Quota) ||
				!addChannelUsageAmount(&pair.RecentQuota, row.Quota) {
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
			src := source
			if src == "" {
				src = "unknown"
			}
			if !matchesSource(src) {
				return true
			}
			og := ensureOwner(userID)
			sg := ensureSource(src)
			pair := ensurePair(userID, src)
			if !addChannelUsageAmount(&og.PeriodQuota, quota) ||
				!addChannelUsageAmount(&sg.PeriodQuota, quota) ||
				!addChannelUsageAmount(&pair.PeriodQuota, quota) {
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
				if !matchesSource(src) {
					continue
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
					if !matchesSource(src) {
						continue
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
					if !matchesSource(src) {
						continue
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
					if !matchesSource(src) {
						continue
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

	scopeFiltered := len(scopeFilters.SourceSet) > 0 || scopeFilters.CreatedRange.Active
	if err := applyAccountSettlementTotals(owners, allUsers, visibleOwners, parentIDs, !scopeFiltered); err != nil {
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
	accountSourceRows, ok := buildAccountSourceGroups(userSourcePairs, owners, parentIDs, parentSummaries, allUsers, visibleOwners)
	if !ok {
		common.ApiErrorT(c, "Downstream statistics are not available yet")
		return
	}
	availableSources := make([]string, 0, len(availableSourceSet))
	for src := range availableSourceSet {
		availableSources = append(availableSources, src)
	}
	slices.Sort(availableSources)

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
		if scopeFiltered && row.Quota == 0 && row.ChannelCount == 0 && row.RecentQuota == 0 && row.PeriodQuota == 0 {
			continue
		}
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
		"sources": sourceRows, "users": userRows, "account_sources": accountSourceRows,
		"available_sources": availableSources, "active_sources": scopeFilters.Sources,
		"channel_created_range": scopeFilters.CreatedRange,
		"timeline":              timeline, "daily_timeline": dailyTimeline,
		"account_start_at": accountStartAt, "all_users": allUsers, "metric": "channel_sync_delta",
		"updated_at": updatedAt, "window_start": windowStart, "window_end": windowEnd,
		"error": "", "recent_error": "", "range": selection,
	}})
}

func applyAccountSettlementTotals(owners map[int]*channelUsageGroup, allUsers bool, visibleOwners []int, parentIDs map[int]int, includeSettledOnlyOwners bool) error {
	var ownerFilter []int
	if !allUsers {
		ownerFilter = visibleOwners
	}
	settledTotals, err := model.LoadActiveAccountSettlementTotals(ownerFilter)
	if err != nil {
		return err
	}
	if includeSettledOnlyOwners {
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
