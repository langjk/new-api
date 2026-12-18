package controller

import (
	"cmp"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

type dailyStatementSourceAmount struct {
	Source string `json:"source"`
	Quota  int64  `json:"quota"`
}

type dailyStatementDownstreamAmount struct {
	Downstream string `json:"downstream"`
	Quota      int64  `json:"quota"`
}

type dailyStatementUserRow struct {
	UserID         int                              `json:"user_id"`
	ParentID       int                              `json:"parent_id,omitempty"`
	ParentUsername string                           `json:"parent_username,omitempty"`
	Username       string                           `json:"username"`
	DisplayName    string                           `json:"display_name"`
	Quota          int64                            `json:"quota"`
	Sources        []dailyStatementSourceAmount     `json:"sources"`
	Downstreams    []dailyStatementDownstreamAmount `json:"downstreams"`
}

type dailyStatementUserOption struct {
	UserID         int    `json:"user_id"`
	ParentID       int    `json:"parent_id,omitempty"`
	ParentUsername string `json:"parent_username,omitempty"`
	Username       string `json:"username"`
	DisplayName    string `json:"display_name"`
	MonthQuota     int64  `json:"month_quota"`
	TotalQuota     int64  `json:"total_quota"`
}

type dailyStatementDay struct {
	Date        string                           `json:"date"`
	DayStart    int64                            `json:"day_start"`
	DayEnd      int64                            `json:"day_end"`
	Status      string                           `json:"status"` // settled | live | pending | future | unrecorded
	SettledAt   int64                            `json:"settled_at"`
	Quota       int64                            `json:"quota"`
	Users       []dailyStatementUserRow          `json:"users"`
	Sources     []dailyStatementSourceAmount     `json:"sources"`
	Downstreams []dailyStatementDownstreamAmount `json:"downstreams"`
}

type dailyStatementSummary struct {
	MonthQuota        int64  `json:"month_quota"`
	TotalQuota        int64  `json:"total_quota"`
	SettledQuota      int64  `json:"settled_quota"`
	LiveQuota         int64  `json:"live_quota"`
	SettledDays       int    `json:"settled_days"`
	ActiveDays        int    `json:"active_days"`
	AverageDailyQuota int64  `json:"average_daily_quota"`
	PeakDate          string `json:"peak_date"`
	PeakQuota         int64  `json:"peak_quota"`
}

// GetDailyStatements returns daily consumption statements (Asia/Shanghai natural
// days, settled daily at 00:05 UTC+8, with live progress for today). By default
// (scope=all or omitted month) it spans from the account start date through
// today without splitting by month; passing month=YYYY-MM returns a single
// calendar month view.
func GetDailyStatements(c *gin.Context) {
	role := c.GetInt("role")
	viewerID := c.GetInt("id")
	if role < common.RoleAdminUser || viewerID <= 0 {
		common.ApiErrorT(c, "Unauthorized, insufficient privileges")
		return
	}

	now := time.Now().Unix()
	todayStr := model.DailyStatementDateForUnix(now)
	yesterdayStr := model.DailyStatementDateForUnix(now - 86400)

	scopeParam := strings.TrimSpace(c.Query("scope"))
	monthStr := strings.TrimSpace(c.Query("month"))
	isAllTime := scopeParam == "all" || monthStr == "all" || (scopeParam == "" && monthStr == "")
	if scopeParam != "" && scopeParam != "all" && scopeParam != "month" {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}

	var monthDays []string
	if isAllTime {
		scopeParam = "all"
		monthStr = ""
	} else {
		scopeParam = "month"
		if monthStr == "" {
			monthStr = model.DailyStatementMonthForUnix(now)
		}
		var err error
		monthDays, _, _, err = model.DailyStatementMonthDays(monthStr)
		if err != nil || len(monthDays) == 0 {
			common.ApiErrorT(c, "Invalid parameters")
			return
		}
	}

	allUsers := role >= common.RoleRootUser
	parentIDs, err := model.SubAccountParentIDs()
	if err != nil {
		common.ApiError(c, err)
		return
	}

	var scopeOwners []int
	if !allUsers {
		scopeOwners, err = model.SupervisedUserIDs(viewerID)
		if err != nil {
			common.ApiError(c, err)
			return
		}
	}

	selectedUserID := 0
	if rawUID := strings.TrimSpace(c.Query("user_id")); rawUID != "" {
		uid, parseErr := strconv.Atoi(rawUID)
		if parseErr != nil || uid <= 0 {
			common.ApiErrorT(c, "Invalid parameters")
			return
		}
		if !allUsers && !slices.Contains(scopeOwners, uid) {
			common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("Unauthorized, insufficient privileges"))
			return
		}
		selectedUserID = uid
	}

	// Ensure any completed past days are settled before reading.
	_ = model.EnsureDailyStatementsSettled(now, false)

	// Load visible user metadata for dropdown selector, display names, and account start date.
	var dbUsers []model.User
	userQuery := model.DB.Model(&model.User{}).Select("id", "username", "display_name", "created_at")
	if !allUsers {
		if len(scopeOwners) > 0 {
			userQuery = userQuery.Where("id IN ?", scopeOwners)
		} else {
			userQuery = userQuery.Where("1 = 0")
		}
	}
	if err := userQuery.Find(&dbUsers).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	userInfo := make(map[int]model.User, len(dbUsers))
	parentIDList := make([]int, 0)
	var minVisibleCreatedAt int64
	for _, u := range dbUsers {
		userInfo[u.Id] = u
		if u.CreatedAt > 0 && (minVisibleCreatedAt == 0 || u.CreatedAt < minVisibleCreatedAt) {
			minVisibleCreatedAt = u.CreatedAt
		}
		if pid := parentIDs[u.Id]; pid > 0 {
			parentIDList = append(parentIDList, pid)
		}
	}
	parentSummaries, err := model.ResolveUserParents(parentIDList)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	var accountStartDate string
	if selectedUserID > 0 {
		if u, ok := userInfo[selectedUserID]; ok && u.CreatedAt > 0 {
			accountStartDate = model.DailyStatementDateForUnix(u.CreatedAt)
		}
	} else if minVisibleCreatedAt > 0 {
		accountStartDate = model.DailyStatementDateForUnix(minVisibleCreatedAt)
	}
	if accountStartDate > todayStr {
		accountStartDate = todayStr
	}

	visibleDate := model.GetDispatchUsageHistoryVisibleSinceDate()
	availableFrom := model.GetEarliestDailyStatementDate()
	var scopeFilter []int
	if !allUsers {
		scopeFilter = scopeOwners
	}

	var queryStart, queryEnd string
	if isAllTime {
		queryStart = "0001-01-01"
		queryEnd = todayStr
	} else {
		queryStart = monthDays[0]
		queryEnd = monthDays[len(monthDays)-1]
	}

	runs, err := model.LoadDailyStatementRunsInRange(queryStart, queryEnd)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	runByDate := make(map[string]model.DispatchDailyStatementRun, len(runs))
	for _, r := range runs {
		runByDate[r.StatementDate] = r
	}

	settledRows, err := model.LoadDailyStatementsInRange(queryStart, queryEnd, scopeFilter)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	type dayRowItem struct {
		userId     int
		source     string
		downstream string
		quota      int64
	}
	rowsByDate := make(map[string][]dayRowItem)
	userPeriodTotals := make(map[int]int64, len(dbUsers))
	var earliestDataDate string

	for _, sr := range settledRows {
		if sr.Quota == 0 {
			continue
		}
		userPeriodTotals[sr.UserId] += sr.Quota
		if selectedUserID > 0 && sr.UserId != selectedUserID {
			continue
		}
		if earliestDataDate == "" || sr.StatementDate < earliestDataDate {
			earliestDataDate = sr.StatementDate
		}
		rowsByDate[sr.StatementDate] = append(rowsByDate[sr.StatementDate], dayRowItem{
			userId:     sr.UserId,
			source:     sr.Source,
			downstream: sr.Downstream,
			quota:      sr.Quota,
		})
	}

	// For live today (or yesterday during 00:00..00:05 before settlement), read directly from hourly ledger.
	loadLiveDate := func(dateStr string) error {
		if _, isSettled := runByDate[dateStr]; isSettled {
			return nil
		}
		dayStart, dayEnd, bErr := model.DailyStatementDayBounds(dateStr)
		if bErr != nil {
			return bErr
		}
		hourlyRows, hErr := model.LoadDispatchUsageHourly(dayStart, dayEnd-3599, scopeFilter)
		if hErr != nil {
			return hErr
		}
		type key struct {
			uid int
			src string
			ds  string
		}
		agg := make(map[key]int64)
		for _, hr := range hourlyRows {
			if hr.Quota == 0 {
				continue
			}
			userPeriodTotals[hr.UserId] += hr.Quota
			if selectedUserID > 0 && hr.UserId != selectedUserID {
				continue
			}
			agg[key{uid: hr.UserId, src: hr.Source, ds: hr.Downstream}] += hr.Quota
		}
		for k, q := range agg {
			if q == 0 {
				continue
			}
			if earliestDataDate == "" || dateStr < earliestDataDate {
				earliestDataDate = dateStr
			}
			rowsByDate[dateStr] = append(rowsByDate[dateStr], dayRowItem{
				userId:     k.uid,
				source:     k.src,
				downstream: k.ds,
				quota:      q,
			})
		}
		return nil
	}

	if isAllTime {
		if err := loadLiveDate(todayStr); err != nil {
			common.ApiError(c, err)
			return
		}
		if visibleDate == "" || yesterdayStr >= visibleDate {
			if _, ok := runByDate[yesterdayStr]; !ok {
				if err := loadLiveDate(yesterdayStr); err != nil {
					common.ApiError(c, err)
					return
				}
			}
		}
	} else {
		if slices.Contains(monthDays, todayStr) {
			if err := loadLiveDate(todayStr); err != nil {
				common.ApiError(c, err)
				return
			}
		}
		if slices.Contains(monthDays, yesterdayStr) && (visibleDate == "" || yesterdayStr >= visibleDate) {
			if _, ok := runByDate[yesterdayStr]; !ok {
				if err := loadLiveDate(yesterdayStr); err != nil {
					common.ApiError(c, err)
					return
				}
			}
		}
	}

	var periodStart, periodEnd string
	var targetDates []string
	if isAllTime {
		periodStart = accountStartDate
		if periodStart == "" {
			periodStart = availableFrom
		}
		if periodStart == "" {
			periodStart = earliestDataDate
		}
		if visibleDate != "" && (periodStart == "" || periodStart < visibleDate) {
			periodStart = visibleDate
		}
		if periodStart == "" || periodStart > todayStr {
			periodStart = todayStr
		}
		if earliestDataDate != "" && earliestDataDate < periodStart {
			periodStart = earliestDataDate
		}
		periodEnd = todayStr

		allDates, rangeErr := model.DailyStatementDateRange(periodStart, periodEnd)
		if rangeErr != nil {
			common.ApiError(c, rangeErr)
			return
		}
		if len(allDates) <= 120 {
			targetDates = allDates
		} else {
			targetDates = make([]string, 0, 120)
			for _, d := range allDates {
				_, hasRun := runByDate[d]
				if hasRun || len(rowsByDate[d]) > 0 || d == todayStr || (d == yesterdayStr && (visibleDate == "" || d >= visibleDate)) || (availableFrom != "" && d >= availableFrom) {
					targetDates = append(targetDates, d)
				}
			}
			if len(targetDates) == 0 {
				targetDates = []string{todayStr}
			}
		}
	} else {
		periodStart = monthDays[0]
		periodEnd = monthDays[len(monthDays)-1]
		targetDates = monthDays
	}

	days := make([]dailyStatementDay, 0, len(targetDates))
	var summary dailyStatementSummary
	var recordedDayCount int

	for _, dateStr := range targetDates {
		dayStart, dayEnd, _ := model.DailyStatementDayBounds(dateStr)
		run, hasRun := runByDate[dateStr]
		status := "unrecorded"
		var settledAt int64
		switch {
		case hasRun:
			status = "settled"
			settledAt = run.SettledAt
		case dateStr == todayStr:
			status = "live"
		case dateStr > todayStr:
			status = "future"
		case dateStr == yesterdayStr && (visibleDate == "" || dateStr >= visibleDate):
			status = "pending"
		}

		items := rowsByDate[dateStr]
		var dayQuota int64
		sourceMap := make(map[string]int64)
		dsMap := make(map[string]int64)
		type userAccum struct {
			quota   int64
			sources map[string]int64
			ds      map[string]int64
		}
		userMap := make(map[int]*userAccum)

		for _, it := range items {
			dayQuota += it.quota
			sourceMap[it.source] += it.quota
			dsMap[it.downstream] += it.quota
			acc := userMap[it.userId]
			if acc == nil {
				acc = &userAccum{
					sources: make(map[string]int64),
					ds:      make(map[string]int64),
				}
				userMap[it.userId] = acc
			}
			acc.quota += it.quota
			acc.sources[it.source] += it.quota
			acc.ds[it.downstream] += it.quota
		}

		daySources := make([]dailyStatementSourceAmount, 0, len(sourceMap))
		for s, q := range sourceMap {
			daySources = append(daySources, dailyStatementSourceAmount{Source: s, Quota: q})
		}
		slices.SortFunc(daySources, func(a, b dailyStatementSourceAmount) int {
			if a.Quota != b.Quota {
				return cmp.Compare(b.Quota, a.Quota)
			}
			return strings.Compare(a.Source, b.Source)
		})

		dayDownstreams := make([]dailyStatementDownstreamAmount, 0, len(dsMap))
		for ds, q := range dsMap {
			dayDownstreams = append(dayDownstreams, dailyStatementDownstreamAmount{Downstream: ds, Quota: q})
		}
		slices.SortFunc(dayDownstreams, func(a, b dailyStatementDownstreamAmount) int {
			if a.Quota != b.Quota {
				return cmp.Compare(b.Quota, a.Quota)
			}
			return strings.Compare(a.Downstream, b.Downstream)
		})

		dayUsers := make([]dailyStatementUserRow, 0, len(userMap))
		for uid, acc := range userMap {
			u := userInfo[uid]
			pid := parentIDs[uid]
			pName := ""
			if pid > 0 {
				pName = parentSummaries[pid].Username
			}
			uSources := make([]dailyStatementSourceAmount, 0, len(acc.sources))
			for s, q := range acc.sources {
				uSources = append(uSources, dailyStatementSourceAmount{Source: s, Quota: q})
			}
			slices.SortFunc(uSources, func(a, b dailyStatementSourceAmount) int {
				if a.Quota != b.Quota {
					return cmp.Compare(b.Quota, a.Quota)
				}
				return strings.Compare(a.Source, b.Source)
			})
			uDS := make([]dailyStatementDownstreamAmount, 0, len(acc.ds))
			for ds, q := range acc.ds {
				uDS = append(uDS, dailyStatementDownstreamAmount{Downstream: ds, Quota: q})
			}
			slices.SortFunc(uDS, func(a, b dailyStatementDownstreamAmount) int {
				if a.Quota != b.Quota {
					return cmp.Compare(b.Quota, a.Quota)
				}
				return strings.Compare(a.Downstream, b.Downstream)
			})
			dayUsers = append(dayUsers, dailyStatementUserRow{
				UserID:         uid,
				ParentID:       pid,
				ParentUsername: pName,
				Username:       u.Username,
				DisplayName:    u.DisplayName,
				Quota:          acc.quota,
				Sources:        uSources,
				Downstreams:    uDS,
			})
		}
		slices.SortFunc(dayUsers, func(a, b dailyStatementUserRow) int {
			if a.Quota != b.Quota {
				return cmp.Compare(b.Quota, a.Quota)
			}
			return cmp.Compare(a.UserID, b.UserID)
		})

		days = append(days, dailyStatementDay{
			Date:        dateStr,
			DayStart:    dayStart,
			DayEnd:      dayEnd,
			Status:      status,
			SettledAt:   settledAt,
			Quota:       dayQuota,
			Users:       dayUsers,
			Sources:     daySources,
			Downstreams: dayDownstreams,
		})

		if status == "settled" || status == "live" || status == "pending" {
			summary.MonthQuota += dayQuota
			if status == "settled" {
				summary.SettledQuota += dayQuota
				summary.SettledDays++
			} else {
				summary.LiveQuota += dayQuota
			}
			if dayQuota > 0 {
				summary.ActiveDays++
			}
			if dayQuota > summary.PeakQuota {
				summary.PeakQuota = dayQuota
				summary.PeakDate = dateStr
			}
			if status == "settled" || dayQuota > 0 {
				recordedDayCount++
			}
		}
	}
	if recordedDayCount > 0 {
		summary.AverageDailyQuota = summary.MonthQuota / int64(recordedDayCount)
	}
	summary.TotalQuota = summary.MonthQuota

	userOptions := make([]dailyStatementUserOption, 0, len(dbUsers))
	seenOpt := make(map[int]bool, len(dbUsers))
	for _, u := range dbUsers {
		seenOpt[u.Id] = true
		pid := parentIDs[u.Id]
		pName := ""
		if pid > 0 {
			pName = parentSummaries[pid].Username
		}
		q := userPeriodTotals[u.Id]
		userOptions = append(userOptions, dailyStatementUserOption{
			UserID:         u.Id,
			ParentID:       pid,
			ParentUsername: pName,
			Username:       u.Username,
			DisplayName:    u.DisplayName,
			MonthQuota:     q,
			TotalQuota:     q,
		})
	}
	for uid, q := range userPeriodTotals {
		if seenOpt[uid] || q == 0 {
			continue
		}
		pid := parentIDs[uid]
		pName := ""
		if pid > 0 {
			pName = parentSummaries[pid].Username
		}
		userOptions = append(userOptions, dailyStatementUserOption{
			UserID:         uid,
			ParentID:       pid,
			ParentUsername: pName,
			MonthQuota:     q,
			TotalQuota:     q,
		})
	}
	slices.SortFunc(userOptions, func(a, b dailyStatementUserOption) int {
		if a.TotalQuota != b.TotalQuota {
			return cmp.Compare(b.TotalQuota, a.TotalQuota)
		}
		return cmp.Compare(a.UserID, b.UserID)
	})

	c.JSON(http.StatusOK, gin.H{
		"success":        true,
		"quota_per_unit": common.QuotaPerUnit,
		"data": gin.H{
			"scope":              scopeParam,
			"month":              monthStr,
			"account_start_date": accountStartDate,
			"period_start":       periodStart,
			"period_end":         periodEnd,
			"timezone":           model.DailyStatementTZName,
			"settlement_time":    model.DailyStatementSettleTimeString,
			"today":              todayStr,
			"all_users":          allUsers,
			"selected_user_id":   selectedUserID,
			"available_from":     availableFrom,
			"users":              userOptions,
			"summary":            summary,
			"days":               days,
		},
	})
}
