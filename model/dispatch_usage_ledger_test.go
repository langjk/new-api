package model

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func runDispatchUsageLedgerSuite(t *testing.T, db *gorm.DB, dbType common.DatabaseType) {
	t.Helper()

	origDB := DB
	origMain := common.MainDatabaseType()
	origLog := common.LogDatabaseType()
	t.Cleanup(func() {
		DB = origDB
		common.SetDatabaseTypes(origMain, origLog)
	})
	DB = db
	common.SetDatabaseTypes(dbType, dbType)

	// 1. Simulate pre-upgrade schema (legacy dispatch_channel_sync_logs without creator_id / channel_source,
	// and without dispatch_usage_totals / dispatch_usage_hourly).
	type legacySyncLog struct {
		Id              int      `gorm:"primaryKey;autoIncrement"`
		SyncLogId       int      `gorm:"not null;default:0;index"`
		SyncType        string   `gorm:"type:varchar(32);not null"`
		TriggerSource   string   `gorm:"type:varchar(16);not null;default:'scheduled'"`
		SyncedAt        int64    `gorm:"type:bigint;not null;index:idx_dcs_synced_at"`
		ChannelId       int      `gorm:"not null"`
		ChannelName     string   `gorm:"type:varchar(191);not null;default:''"`
		Downstream      string   `gorm:"type:varchar(64);not null"`
		DownstreamGroup string   `gorm:"type:varchar(191);not null;default:''"`
		RemoteChannelId int      `gorm:"not null"`
		SourceTable     string   `gorm:"type:varchar(24);not null;default:'dispatch'"`
		Status          string   `gorm:"type:varchar(16);not null"`
		Event           string   `gorm:"type:varchar(32);not null"`
		PrevUsedQuota   *int64   `gorm:"type:bigint"`
		UsedQuota       *int64   `gorm:"type:bigint"`
		DeltaQuota      int64    `gorm:"type:bigint;not null;default:0"`
		BanReason       string   `gorm:"type:text"`
		ErrorMessage    string   `gorm:"type:text"`
		Details         LongText `gorm:""`
	}
	require.NoError(t, db.Table("dispatch_channel_sync_logs").AutoMigrate(&legacySyncLog{}))
	require.NoError(t, db.AutoMigrate(
		&User{},
		&Channel{},
		&DispatchMapping{},
		&DispatchHistory{},
		&DispatchRemoteName{},
		&DispatchIdentity{},
		&DispatchMeta{},
		&DispatchSnapshot{},
		&DispatchSyncLog{},
		&DispatchPushLog{},
	))

	now := time.Now().Unix()
	prevHour := (now - now%3600) - 3600
	oldHour := prevHour - 2*3600

	require.NoError(t, db.Create(&Channel{Id: 11, Name: "v-11", Type: 41, UsedQuota: 1000, CreatorId: 56}).Error)
	q800, q200 := int64(800), int64(200)
	rid11 := 1011
	require.NoError(t, db.Create(&DispatchMapping{
		ChannelId: 11, Downstream: "noah", DownstreamGroup: "g", Status: "ok",
		RemoteChannelId: &rid11, UsedQuota: &q800, CreatedAt: now - 7200, UpdatedAt: now - 7200,
	}).Error)
	require.NoError(t, db.Create(&DispatchHistory{
		ChannelId: 11, Downstream: "shangliu", DownstreamGroup: "g", Status: "dead",
		RemoteChannelId: 1012, UsedQuota: &q200, RetiredAt: now - 7200,
	}).Error)
	require.NoError(t, db.Table("dispatch_channel_sync_logs").Create(&legacySyncLog{
		SyncType:        DispatchSyncTypeUsage,
		TriggerSource:   DispatchSyncTriggerScheduled,
		SyncedAt:        prevHour + 600,
		ChannelId:       11,
		ChannelName:     "v-11",
		Downstream:      "noah",
		RemoteChannelId: 1011,
		Status:          DispatchSyncStatusSuccess,
		Event:           DispatchChannelEventQuotaChanged,
		DeltaQuota:      300,
	}).Error)

	snapRaw, err := common.Marshal(map[string]any{
		"updated_at": oldHour + 300,
		"history": []map[string]any{
			{
				"start": oldHour,
				"end":   oldHour + 300,
				"rows": []map[string]any{
					{
						"user_id":     56,
						"source":      "gemini-google-vertex",
						"quota":       150,
						"downstreams": []map[string]any{{"downstream": "shangliu", "quota": 150}},
					},
				},
			},
		},
	})
	require.NoError(t, err)
	require.NoError(t, SaveDispatchSnapshot(DispatchSnapshotChannelTotals, string(snapRaw), oldHour+300))

	// 2. Run upgraded AutoMigrate twice to verify upgrade compatibility and idempotency.
	for pass := range 2 {
		require.NoError(t, db.AutoMigrate(
			&DispatchChannelSyncLog{},
			&DispatchUsageTotal{},
			&DispatchUsageHourly{},
			&DispatchDailyStatementRun{},
			&DispatchDailyStatement{},
		), "AutoMigrate pass %d", pass+1)
	}

	// 3. Initialize ledger twice to prove idempotency.
	require.NoError(t, EnsureDispatchUsageLedgerInitialized(false))
	require.NoError(t, EnsureDispatchUsageLedgerInitialized(false))
	require.True(t, IsDispatchUsageLedgerReady())

	// 4. Verify atomic UPSERT increments (twice on the same composite key).
	require.NoError(t, RecordDispatchUsageLedgerDeltas([]DispatchUsageLedgerDelta{
		{SyncedAt: now - 30, UserId: 56, Source: "gemini-google-vertex", Downstream: "noah", DeltaQuota: 120},
	}))
	require.NoError(t, RecordDispatchUsageLedgerDeltas([]DispatchUsageLedgerDelta{
		{SyncedAt: now - 10, UserId: 56, Source: "gemini-google-vertex", Downstream: "noah", DeltaQuota: 80},
	}))

	// 5. Verify BindExistingDispatchChannel also increments the ledger atomically.
	bindStatus := 1
	bindQuota := int64(250)
	require.NoError(t, BindExistingDispatchChannel(11, "man", "g-bind", 2022, DispatchBindStats{
		Status:    bindStatus,
		UsedQuota: &bindQuota,
		Name:      "remote-bind",
	}))

	totals, _, err := LoadDispatchUsageTotals([]int{56})
	require.NoError(t, err)
	byDS := make(map[string]int64, len(totals))
	for _, row := range totals {
		byDS[row.Downstream] += row.Quota
	}
	assert.Equal(t, int64(1000), byDS["noah"])    // 800 baseline + 120 + 80
	assert.Equal(t, int64(200), byDS["shangliu"]) // 200 history baseline
	assert.Equal(t, int64(250), byDS["man"])      // 250 bound initial quota

	counts, err := LoadDispatchChannelCounts([]int{56})
	require.NoError(t, err)
	require.Len(t, counts, 1)
	assert.Equal(t, int64(1), counts[0].Count)

	// 6. Verify hourly buckets contain oldHour (from snapshot), prevHour (from legacy sync log), and current hour (from deltas + bind).
	curHour := now - now%3600
	hourly, err := LoadDispatchUsageHourly(oldHour, curHour, []int{56})
	require.NoError(t, err)
	byHour := make(map[int64]int64)
	for _, h := range hourly {
		byHour[h.HourStart] += h.Quota
	}
	assert.Equal(t, int64(150), byHour[oldHour])
	assert.Equal(t, int64(300), byHour[prevHour])
	assert.Equal(t, int64(450), byHour[curHour]) // 120 + 80 + 250

	// 7. Verify sync log delta query resolves legacy creator_id=0 rows via LEFT JOIN channels AND new rows directly.
	require.NoError(t, CreateDispatchChannelSyncLogsBatch([]DispatchChannelSyncLog{
		{
			SyncedAt:        now - 10,
			ChannelId:       11,
			CreatorId:       56,
			ChannelSource:   "gemini-google-vertex",
			Downstream:      "noah",
			RemoteChannelId: 1011,
			Status:          DispatchSyncStatusSuccess,
			Event:           DispatchChannelEventQuotaChanged,
			DeltaQuota:      80,
		},
	}))
	legacyEdge, err := LoadDispatchUsageSyncLogDeltas(prevHour, prevHour+3599, []int{56})
	require.NoError(t, err)
	require.Len(t, legacyEdge, 1)
	assert.Equal(t, int64(300), legacyEdge[0].Quota)
	assert.Equal(t, "gemini-google-vertex", legacyEdge[0].Source)

	recent, err := LoadDispatchUsageSyncLogDeltas(now-300, now, []int{56})
	require.NoError(t, err)
	require.Len(t, recent, 1)
	assert.Equal(t, int64(80), recent[0].Quota)

	// 8. Verify 60-day prune works across all 3 dialects with MaxRows=0.
	require.NoError(t, CreateDispatchChannelSyncLogsBatch([]DispatchChannelSyncLog{
		{SyncedAt: now - 61*86400, ChannelId: 11, CreatorId: 56, ChannelSource: "gemini-google-vertex", Downstream: "noah", RemoteChannelId: 1011, Status: DispatchSyncStatusSuccess, Event: DispatchChannelEventQuotaChanged, DeltaQuota: 5},
	}))
	require.NoError(t, PruneDispatchChannelSyncLogs(DispatchChannelSyncLogRetentionSeconds, DispatchChannelSyncLogMaxRows))
	_, remaining, _, err := GetDispatchChannelSyncLogs(DispatchChannelSyncLogFilter{ChannelId: 11}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(2), remaining)

	// 9. Verify daily statement settlement (UTC+8) and idempotency across all 3 dialects.
	yesterdayDate := DailyStatementDateForUnix(now - 86400)
	yStart, _, err := DailyStatementDayBounds(yesterdayDate)
	require.NoError(t, err)
	require.NoError(t, RecordDispatchUsageLedgerDeltas([]DispatchUsageLedgerDelta{
		{SyncedAt: yStart + 3600, UserId: 56, Source: "gemini-google-vertex", Downstream: "noah", DeltaQuota: 700},
		{SyncedAt: yStart + 7200, UserId: 56, Source: "gemini-google-vertex", Downstream: "shangliu", DeltaQuota: 300},
	}))
	settleNow := yStart + 86400 + DailyStatementSettleDelaySecs + 10
	require.NoError(t, SettleDailyStatementForDate(yesterdayDate, settleNow, false))
	require.NoError(t, SettleDailyStatementForDate(yesterdayDate, settleNow+60, false))

	runs, err := LoadDailyStatementRunsInRange(yesterdayDate, yesterdayDate)
	require.NoError(t, err)
	require.Len(t, runs, 1)
	assert.Equal(t, yesterdayDate, runs[0].StatementDate)
	assert.Equal(t, settleNow, runs[0].SettledAt)
	assert.GreaterOrEqual(t, runs[0].TotalQuota, int64(1000))

	stmtRows, err := LoadDailyStatementsInRange(yesterdayDate, yesterdayDate, []int{56})
	require.NoError(t, err)
	stmtByDS := make(map[string]int64, len(stmtRows))
	for _, r := range stmtRows {
		stmtByDS[r.Downstream] += r.Quota
	}
	assert.GreaterOrEqual(t, stmtByDS["noah"], int64(700))
	assert.GreaterOrEqual(t, stmtByDS["shangliu"], int64(300))
}

func TestDispatchUsageLedgerThreeDatabases(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "ledger.db")
		db, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
		require.NoError(t, err)
		runDispatchUsageLedgerSuite(t, db, common.DatabaseTypeSQLite)
	})

	if pgDSN := os.Getenv("TEST_PG_DSN"); pgDSN != "" {
		t.Run("postgres", func(t *testing.T) {
			db, err := gorm.Open(postgres.Open(pgDSN), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
			require.NoError(t, err)
			runDispatchUsageLedgerSuite(t, db, common.DatabaseTypePostgreSQL)
		})
	}

	if mysqlDSN := os.Getenv("TEST_MYSQL_DSN"); mysqlDSN != "" {
		t.Run("mysql", func(t *testing.T) {
			db, err := gorm.Open(mysql.Open(mysqlDSN), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
			require.NoError(t, err)
			runDispatchUsageLedgerSuite(t, db, common.DatabaseTypeMySQL)
		})
	}
}
