package model

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// This opt-in integration test is driven by the maintenance matrix. The seed
// phase is also compiled against the deployed source revision, so upgrade
// checks use the actual previous schema rather than an approximation.
func TestUpstreamMergeMigration(t *testing.T) {
	phase := os.Getenv("NEWAPI_MERGE_TEST_PHASE")
	if phase == "" {
		t.Skip("requires an isolated database supplied by the maintenance matrix")
	}
	require.Contains(t, []string{"seed", "fresh", "upgrade"}, phase)
	work := os.Getenv("NEWAPI_MERGE_TEST_DIRECTORY")
	require.NotEmpty(t, work)
	oldDB, oldLog := DB, LOG_DB
	oldMainType, oldLogType := common.MainDatabaseType(), common.LogDatabaseType()
	oldMaster, oldRedis, oldPath := common.IsMasterNode, common.RedisEnabled, common.SQLitePath
	t.Cleanup(func() {
		DB, LOG_DB = oldDB, oldLog
		common.SetDatabaseTypes(oldMainType, oldLogType)
		common.IsMasterNode, common.RedisEnabled, common.SQLitePath = oldMaster, oldRedis, oldPath
		initCol()
	})
	common.IsMasterNode, common.RedisEnabled = true, false
	common.SQLitePath = filepath.Join(work, "main.db")

	var expected map[string]json.RawMessage
	if phase == "upgrade" {
		data, err := os.ReadFile(filepath.Join(work, "previous-data.json"))
		require.NoError(t, err)
		require.NoError(t, common.Unmarshal(data, &expected))
	}
	sensitiveSnapshot := ""
	for pass := range 2 {
		require.NoError(t, InitDB(), "main startup pass %d", pass+1)
		mainSQL, err := DB.DB()
		require.NoError(t, err)
		t.Cleanup(func() { _ = mainSQL.Close() })
		if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
			// chooseDB uses one SQLite path; a second connection with a distinct
			// path exercises the separate log database migration entry point.
			logDB, err := gorm.Open(sqlite.Open(filepath.Join(work, "log.db")), newGormConfig(true))
			require.NoError(t, err)
			LOG_DB = logDB
			common.SetLogDatabaseType(common.DatabaseTypeSQLite)
			require.NoError(t, migrateLOGDB())
		} else {
			require.NoError(t, InitLogDB(), "separate log startup pass %d", pass+1)
		}
		logSQL, err := LOG_DB.DB()
		require.NoError(t, err)
		t.Cleanup(func() { _ = logSQL.Close() })
		var version string
		query := "SELECT version()"
		if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
			query = "SELECT sqlite_version()"
		}
		require.NoError(t, DB.Raw(query).Scan(&version).Error)
		t.Logf("phase=%s pass=%d database=%s version=%s", phase, pass+1, common.MainDatabaseType(), version)
		if pass == 0 && phase != "upgrade" {
			seedUpstreamMergeData(t)
			expected = upstreamMergeData(t)
			data, err := common.Marshal(expected)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(filepath.Join(work, "previous-data.json"), data, 0o600))
		}
		actual := upstreamMergeData(t)
		for table, before := range expected {
			if strings.HasPrefix(table, "indexes:") {
				var oldIndexes, newIndexes map[string]json.RawMessage
				require.NoError(t, common.Unmarshal(before, &oldIndexes))
				require.NoError(t, common.Unmarshal(actual[table], &newIndexes))
				for name, definition := range oldIndexes {
					assert.JSONEq(t, string(definition), string(newIndexes[name]), "preserved %s index %s", table, name)
				}
				continue
			}
			assert.JSONEq(t, string(before), string(actual[table]), "preserved %s", table)
		}
		if phase != "seed" {
			require.NoError(t, MigrateSensitiveWords()) // removed only in the old-source seed harness
			value := verifyUpstreamMergeMigration(t, pass)
			if pass > 0 {
				assert.Equal(t, sensitiveSnapshot, value, "second startup must preserve the migrated plugin instance and its ID")
			}
			sensitiveSnapshot = value
		}
		for _, connection := range []*gorm.DB{LOG_DB, DB} {
			sqlDB, err := connection.DB()
			require.NoError(t, err)
			require.NoError(t, sqlDB.Close())
		}
	}
}

func seedUpstreamMergeData(t *testing.T) {
	t.Helper()
	user := User{Id: 7001, Username: "merge_fixture", Password: "unused-fixture", AffCode: "merge_fixture", Quota: 987654321, UsedQuota: 321, Role: common.RoleCommonUser}
	require.NoError(t, DB.Create(&user).Error)
	channel := Channel{Id: 7001, CreatorId: user.Id, Type: 1, Name: "merge fixture", Key: "synthetic-never-sent", Status: 2,
		BaseURL: common.GetPointer("https://unchanged.invalid/path/"), Group: "default", Models: "fixture-model", UsedQuota: 7654321,
		DispatchInfo: `[{"ds":"fixture","g":"test","st":"ok","id":8765}]`, AzureMeta: common.GetPointer(`[{"model":"fixture-model","tier":2}]`)}
	require.NoError(t, DB.Create(&channel).Error)
	require.NoError(t, DB.Create(&Token{Id: 7001, UserId: user.Id, Key: "synthetic-fixture-token", Name: "fixture", RemainQuota: 12345}).Error)
	require.NoError(t, DB.Create(&Task{ID: 7001, TaskID: "fixture-task", UserId: user.Id, ChannelId: channel.Id, Status: TaskStatusInProgress, Progress: "100%", Quota: 123, Properties: Properties{OriginModelName: "fixture-model"}, PrivateData: TaskPrivateData{Key: "synthetic-task-key"}}).Error)
	require.NoError(t, DB.Create(&SystemTask{ID: 7001, TaskID: "fixture-system-task", Type: "fixture", Status: SystemTaskStatusPending, Payload: `{"fixture":true}`}).Error)
	require.NoError(t, DB.Create(&DispatchRequest{Id: 7001, ChannelId: channel.Id, Downstream: "fixture", DownstreamGroup: "test", UserId: user.Id}).Error)
	require.NoError(t, DB.Create(&DispatchBindingRequest{Id: 7001, ChannelId: channel.Id, MasterGroup: "fixture", RemoteChannelId: 8765, Status: "pending", UserId: user.Id}).Error)
	require.NoError(t, LOG_DB.Create(&Log{Id: 7001, UserId: user.Id, ChannelId: channel.Id, Type: LogTypeConsume, Quota: 123, Content: "fixture", Other: `{"price":0.01}`}).Error)
	require.NoError(t, LOG_DB.Create(&AuditLog{Id: 7001, EventId: "fixture-event", UserId: user.Id, CreatedAt: 12345, Content: "fixture"}).Error)
	for key, value := range map[string]string{"CheckSensitiveEnabled": "true", "CheckSensitiveOnPromptEnabled": "true", "SensitiveWords": "bad\nword", "StopOnSensitiveEnabled": "false", "StreamCacheQueueLength": "3", "fixture_unchanged": "preserve"} {
		require.NoError(t, DB.Create(&Option{Key: key, Value: value}).Error)
	}
}

func upstreamMergeData(t *testing.T) map[string]json.RawMessage {
	t.Helper()
	result := make(map[string]json.RawMessage)
	for _, table := range []string{"users", "channels", "tokens", "tasks", "system_tasks", "dispatch_requests", "dispatch_binding_requests", "logs", "audit_logs"} {
		db := DB
		if table == "logs" || table == "audit_logs" {
			db = LOG_DB
		}
		var rows []map[string]any
		require.NoError(t, db.Table(table).Where("id = ?", 7001).Find(&rows).Error)
		data, err := common.Marshal(rows)
		require.NoError(t, err)
		result[table] = data
		indexes, err := db.Migrator().GetIndexes(table)
		require.NoError(t, err)
		definitions := make(map[string]any)
		for _, index := range indexes {
			columns := index.Columns()
			slices.Sort(columns)
			unique, known := index.Unique()
			definitions[index.Name()] = map[string]any{"columns": columns, "unique": unique, "known": known}
		}
		data, err = common.Marshal(definitions)
		require.NoError(t, err)
		result["indexes:"+table] = data
	}
	return result
}

func verifyUpstreamMergeMigration(t *testing.T, pass int) string {
	t.Helper()
	require.True(t, LOG_DB.Migrator().HasIndex(&AuditLog{}, "idx_audit_time_event"))
	require.True(t, DB.Migrator().HasIndex(&SystemTask{}, "idx_system_tasks_type_id"))
	var value Option
	require.NoError(t, DB.Where(&Option{Key: "request_plugin_setting.instances"}).First(&value).Error)
	var instances []map[string]any
	require.NoError(t, common.UnmarshalJsonStr(value.Value, &instances))
	require.Len(t, instances, 1)
	assert.Equal(t, true, instances[0]["enabled"])
	assert.Equal(t, "request-filter", instances[0]["plugin"])
	var count int64
	require.NoError(t, DB.Model(&Option{}).Where(map[string]any{"key": []string{"CheckSensitiveEnabled", "SensitiveWords"}}).Count(&count).Error)
	assert.Zero(t, count)
	require.NoError(t, DB.Where(&Option{Key: "fixture_unchanged"}).First(&Option{}).Error)
	if pass == 0 {
		// Unique keys and dispatch ownership targets must survive migration.
		assert.Error(t, DB.Create(&Token{UserId: 7001, Key: "synthetic-fixture-token"}).Error)
		assert.Error(t, DB.Create(&DispatchBindingRequest{ChannelId: 7001, MasterGroup: "fixture"}).Error)
		assert.Error(t, LOG_DB.Create(&AuditLog{EventId: "fixture-event"}).Error)
	}
	return value.Value
}
