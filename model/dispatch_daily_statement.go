package model

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var dailyStatementSettleMu sync.Mutex

const (
	DailyStatementTZName           = "Asia/Shanghai"
	DailyStatementTZOffsetSeconds  = 8 * 3600
	DailyStatementSettleDelaySecs  = 5 * 60 // 00:05 UTC+8
	DailyStatementSettleTimeString = "00:05"
)

var dailyStatementLoc = time.FixedZone(DailyStatementTZName, DailyStatementTZOffsetSeconds)

// DispatchDailyStatementRun tracks each UTC+8 calendar day that has been
// permanently settled into dispatch_daily_statements.
type DispatchDailyStatementRun struct {
	StatementDate string `json:"statement_date" gorm:"type:varchar(10);primaryKey"`
	DayStart      int64  `json:"day_start" gorm:"type:bigint;not null;index"`
	DayEnd        int64  `json:"day_end" gorm:"type:bigint;not null"`
	TotalQuota    int64  `json:"total_quota" gorm:"type:bigint;not null;default:0"`
	SettledAt     int64  `json:"settled_at" gorm:"type:bigint;not null"`
	Version       int    `json:"version" gorm:"not null;default:1"`
}

func (DispatchDailyStatementRun) TableName() string {
	return "dispatch_daily_statement_runs"
}

// DispatchDailyStatement stores permanently settled daily consumption totals
// per (statement_date, user_id, source, downstream) in UTC+8.
type DispatchDailyStatement struct {
	StatementDate string `json:"statement_date" gorm:"type:varchar(10);primaryKey;index:idx_dds_date_user,priority:1"`
	UserId        int    `json:"user_id" gorm:"primaryKey;index:idx_dds_date_user,priority:2;index:idx_dds_user_date,priority:1"`
	Source        string `json:"source" gorm:"type:varchar(64);primaryKey"`
	Downstream    string `json:"downstream" gorm:"type:varchar(64);primaryKey"`
	DayStart      int64  `json:"day_start" gorm:"type:bigint;not null;index:idx_dds_user_date,priority:2"`
	Quota         int64  `json:"quota" gorm:"type:bigint;not null;default:0"`
	SettledAt     int64  `json:"settled_at" gorm:"type:bigint;not null"`
}

func (DispatchDailyStatement) TableName() string {
	return "dispatch_daily_statements"
}

// DailyStatementDateForUnix returns the YYYY-MM-DD date string in Asia/Shanghai (UTC+8).
func DailyStatementDateForUnix(ts int64) string {
	return time.Unix(ts, 0).In(dailyStatementLoc).Format("2006-01-02")
}

// DailyStatementMonthForUnix returns the YYYY-MM month string in Asia/Shanghai (UTC+8).
func DailyStatementMonthForUnix(ts int64) string {
	return time.Unix(ts, 0).In(dailyStatementLoc).Format("2006-01")
}

// DailyStatementDayBounds parses a YYYY-MM-DD date in UTC+8 and returns
// inclusive [dayStart, dayEnd] unix timestamps (00:00:00..23:59:59 UTC+8).
func DailyStatementDayBounds(dateStr string) (int64, int64, error) {
	parsed, err := time.ParseInLocation("2006-01-02", dateStr, dailyStatementLoc)
	if err != nil {
		return 0, 0, fmt.Errorf("invalid statement date %q: %w", dateStr, err)
	}
	dayStart := parsed.Unix()
	return dayStart, dayStart + 86399, nil
}

// DailyStatementMonthDays parses a YYYY-MM string in UTC+8 and returns every
// YYYY-MM-DD date in that month along with its inclusive [monthStart, monthEnd].
func DailyStatementMonthDays(monthStr string) ([]string, int64, int64, error) {
	firstDay, err := time.ParseInLocation("2006-01", monthStr, dailyStatementLoc)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("invalid month %q: %w", monthStr, err)
	}
	nextMonth := firstDay.AddDate(0, 1, 0)
	days := make([]string, 0, 31)
	for d := firstDay; d.Before(nextMonth); d = d.AddDate(0, 0, 1) {
		days = append(days, d.Format("2006-01-02"))
	}
	return days, firstDay.Unix(), nextMonth.Unix() - 1, nil
}

// DailyStatementDateRange parses inclusive [startDate, endDate] YYYY-MM-DD bounds
// in UTC+8 and returns every YYYY-MM-DD date in ascending order.
func DailyStatementDateRange(startDate, endDate string) ([]string, error) {
	start, err := time.ParseInLocation("2006-01-02", startDate, dailyStatementLoc)
	if err != nil {
		return nil, fmt.Errorf("invalid start date %q: %w", startDate, err)
	}
	end, err := time.ParseInLocation("2006-01-02", endDate, dailyStatementLoc)
	if err != nil {
		return nil, fmt.Errorf("invalid end date %q: %w", endDate, err)
	}
	if end.Before(start) {
		return []string{}, nil
	}
	days := make([]string, 0, int(end.Sub(start)/(24*time.Hour))+1)
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		days = append(days, d.Format("2006-01-02"))
	}
	return days, nil
}

// SettleDailyStatementForDate aggregates dispatch_usage_hourly for one complete
// UTC+8 calendar day and persists an immutable statement run and rows.
func SettleDailyStatementForDate(dateStr string, now int64, force bool) error {
	if DB == nil {
		return nil
	}
	dailyStatementSettleMu.Lock()
	defer dailyStatementSettleMu.Unlock()
	if !silentDB().Migrator().HasTable(&DispatchDailyStatementRun{}) ||
		!silentDB().Migrator().HasTable(&DispatchDailyStatement{}) ||
		!silentDB().Migrator().HasTable(&DispatchUsageHourly{}) {
		return nil
	}
	dayStart, dayEnd, err := DailyStatementDayBounds(dateStr)
	if err != nil {
		return err
	}
	if now <= dayEnd {
		return fmt.Errorf("cannot settle incomplete day %s", dateStr)
	}

	if !force {
		var existing DispatchDailyStatementRun
		err := silentDB().Where("statement_date = ?", dateStr).First(&existing).Error
		if err == nil {
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
	}

	// UTC+8 offset is a whole number of hours, so dayStart and dayEnd-3599
	// align exactly with dispatch_usage_hourly.hour_start.
	hourlyRows, err := LoadDispatchUsageHourly(dayStart, dayEnd-3599, nil)
	if err != nil {
		return err
	}

	type stmtKey struct {
		userId     int
		source     string
		downstream string
	}
	agg := make(map[stmtKey]int64, len(hourlyRows))
	var totalQuota int64
	for _, hr := range hourlyRows {
		if hr.Quota == 0 {
			continue
		}
		key := stmtKey{
			userId:     hr.UserId,
			source:     normalizeLedgerSource(hr.Source),
			downstream: normalizeLedgerDownstream(hr.Downstream),
		}
		agg[key] += hr.Quota
		totalQuota += hr.Quota
	}

	rows := make([]DispatchDailyStatement, 0, len(agg))
	for k, q := range agg {
		if q == 0 {
			continue
		}
		rows = append(rows, DispatchDailyStatement{
			StatementDate: dateStr,
			UserId:        k.userId,
			Source:        k.source,
			Downstream:    k.downstream,
			DayStart:      dayStart,
			Quota:         q,
			SettledAt:     now,
		})
	}

	run := DispatchDailyStatementRun{
		StatementDate: dateStr,
		DayStart:      dayStart,
		DayEnd:        dayEnd,
		TotalQuota:    totalQuota,
		SettledAt:     now,
		Version:       1,
	}

	return runWithDeadlockRetry(func() error {
		return silentDB().Transaction(func(tx *gorm.DB) error {
			if !force {
				var existing DispatchDailyStatementRun
				if err := lockForUpdate(tx).Where("statement_date = ?", dateStr).First(&existing).Error; err == nil {
					return nil
				} else if !errors.Is(err, gorm.ErrRecordNotFound) {
					return err
				}
			}
			if err := tx.Where("statement_date = ?", dateStr).Delete(&DispatchDailyStatement{}).Error; err != nil {
				return err
			}
			if len(rows) > 0 {
				if err := tx.CreateInBatches(rows, 200).Error; err != nil {
					return err
				}
			}
			if !force {
				return tx.Clauses(clause.OnConflict{
					Columns:   []clause.Column{{Name: "statement_date"}},
					DoNothing: true,
				}).Create(&run).Error
			}
			return tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "statement_date"}},
				DoUpdates: clause.AssignmentColumns([]string{"day_start", "day_end", "total_quota", "settled_at", "version"}),
			}).Create(&run).Error
		})
	})
}

// EnsureDailyStatementsSettled catches up and settles all completed UTC+8 days
// from the earliest hourly ledger date through yesterday (once past 00:05 UTC+8).
func EnsureDailyStatementsSettled(now int64, forceAll bool) error {
	if DB == nil {
		return nil
	}
	if !silentDB().Migrator().HasTable(&DispatchDailyStatementRun{}) ||
		!silentDB().Migrator().HasTable(&DispatchDailyStatement{}) ||
		!silentDB().Migrator().HasTable(&DispatchUsageHourly{}) {
		return nil
	}
	if now <= 0 {
		now = time.Now().Unix()
	}

	nowLocal := time.Unix(now, 0).In(dailyStatementLoc)
	todayStart := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, dailyStatementLoc)
	latestEligible := todayStart.AddDate(0, 0, -1)
	if now < todayStart.Unix()+DailyStatementSettleDelaySecs {
		latestEligible = latestEligible.AddDate(0, 0, -1)
	}

	earliestTs := GetDispatchUsageLedgerAvailableFrom()
	if earliestTs <= 0 {
		return nil
	}
	earliestLocal := time.Unix(earliestTs, 0).In(dailyStatementLoc)
	earliestDay := time.Date(earliestLocal.Year(), earliestLocal.Month(), earliestLocal.Day(), 0, 0, 0, 0, dailyStatementLoc)
	if earliestDay.After(latestEligible) {
		return nil
	}

	settled := make(map[string]bool)
	if !forceAll {
		var dates []string
		if err := silentDB().Model(&DispatchDailyStatementRun{}).
			Where("day_start >= ? AND day_start <= ?", earliestDay.Unix(), latestEligible.Unix()).
			Pluck("statement_date", &dates).Error; err != nil {
			return err
		}
		for _, d := range dates {
			settled[d] = true
		}
	}

	for day := earliestDay; !day.After(latestEligible); day = day.AddDate(0, 0, 1) {
		dateStr := day.Format("2006-01-02")
		if !forceAll && settled[dateStr] {
			continue
		}
		if err := SettleDailyStatementForDate(dateStr, now, forceAll); err != nil {
			return err
		}
	}
	return nil
}

// LoadDailyStatementRunsInRange returns settled statement runs for [startDate, endDate] (inclusive).
func LoadDailyStatementRunsInRange(startDate, endDate string) ([]DispatchDailyStatementRun, error) {
	if DB == nil {
		return nil, errors.New("database not initialized")
	}
	if visibleDate := GetDispatchUsageHistoryVisibleSinceDate(); visibleDate != "" && visibleDate > startDate {
		startDate = visibleDate
	}
	if endDate < startDate {
		return []DispatchDailyStatementRun{}, nil
	}
	if !silentDB().Migrator().HasTable(&DispatchDailyStatementRun{}) {
		return []DispatchDailyStatementRun{}, nil
	}
	var runs []DispatchDailyStatementRun
	err := silentDB().Model(&DispatchDailyStatementRun{}).
		Where("statement_date >= ? AND statement_date <= ?", startDate, endDate).
		Order("statement_date ASC").
		Find(&runs).Error
	return runs, err
}

// LoadDailyStatementsInRange returns settled statement rows for [startDate, endDate] (inclusive).
// When visibleOwners is nil (Root), all owners are returned.
func LoadDailyStatementsInRange(startDate, endDate string, visibleOwners []int) ([]DispatchDailyStatement, error) {
	if DB == nil {
		return nil, errors.New("database not initialized")
	}
	if visibleDate := GetDispatchUsageHistoryVisibleSinceDate(); visibleDate != "" && visibleDate > startDate {
		startDate = visibleDate
	}
	if endDate < startDate || (visibleOwners != nil && len(visibleOwners) == 0) {
		return []DispatchDailyStatement{}, nil
	}
	if !silentDB().Migrator().HasTable(&DispatchDailyStatement{}) {
		return []DispatchDailyStatement{}, nil
	}
	q := silentDB().Model(&DispatchDailyStatement{}).
		Where("statement_date >= ? AND statement_date <= ?", startDate, endDate)
	if visibleOwners != nil {
		q = q.Where("user_id IN ?", visibleOwners)
	}
	var rows []DispatchDailyStatement
	err := q.Find(&rows).Error
	return rows, err
}

// GetEarliestDailyStatementDate returns the earliest YYYY-MM-DD date with either
// a settled statement run or hourly ledger history.
func GetEarliestDailyStatementDate() string {
	if DB == nil {
		return ""
	}
	visibleDate := GetDispatchUsageHistoryVisibleSinceDate()
	var earliest string
	if silentDB().Migrator().HasTable(&DispatchDailyStatementRun{}) {
		var minDate *string
		q := silentDB().Model(&DispatchDailyStatementRun{}).Select("MIN(statement_date)")
		if visibleDate != "" {
			q = q.Where("statement_date >= ?", visibleDate)
		}
		if err := q.Scan(&minDate).Error; err == nil && minDate != nil && *minDate != "" {
			earliest = *minDate
		}
	}
	if ts := GetDispatchUsageLedgerAvailableFrom(); ts > 0 {
		ledgerDate := DailyStatementDateForUnix(ts)
		if earliest == "" || ledgerDate < earliest {
			earliest = ledgerDate
		}
	}
	if visibleDate != "" && (earliest == "" || earliest < visibleDate) {
		return visibleDate
	}
	return earliest
}
