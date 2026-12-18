package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupOverviewTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)

	oldDB := model.DB
	oldLogDB := model.LOG_DB
	model.DB = db
	model.LOG_DB = db
	t.Cleanup(func() {
		model.DB = oldDB
		model.LOG_DB = oldLogDB
		_ = sqlDB.Close()
	})

	require.NoError(t, db.AutoMigrate(
		&model.Option{},
		&model.User{},
		&model.Channel{},
		&model.DispatchMapping{},
		&model.DispatchSnapshot{},
		&model.DispatchSyncLog{},
		&model.DispatchPushLog{},
		&model.AuditLog{},
		&model.AccountSettlement{},
	))
	return db
}

func TestHubOverviewRoleIsolationAndAggregation(t *testing.T) {
	db := setupOverviewTestDB(t)
	now := time.Now().Unix()

	require.NoError(t, db.Create(&model.User{Id: 1, Username: "alice", Role: common.RoleAdminUser, AffCode: "ALICE1"}).Error)
	require.NoError(t, db.Create(&model.User{Id: 2, Username: "bob", Role: common.RoleAdminUser, AffCode: "BOB2"}).Error)

	cfg := model.DefaultDispatchConfig()
	cfg.Enabled = true
	cfg.UsageDeadGroup = "已死"
	cfg.RoutePrefixes = map[string]string{"prod": "site-a"}
	cfg.RouteDirect = map[string]string{}
	cfg.Routes = []model.DispatchExactRoute{}
	cfg.Downstreams = []model.DispatchDownstreamConfig{
		{
			Name:           "site-a",
			BaseURL:        "https://secret-downstream.example.com",
			AuthMode:       "bearer",
			Token:          "super-secret-downstream-token",
			Enabled:        true,
			StatisticsMode: "data",
		},
		{
			Name:           "site-b",
			BaseURL:        "https://disabled-downstream.example.com",
			AuthMode:       "bearer",
			Token:          "another-secret-token",
			Enabled:        false,
			StatisticsMode: "none",
		},
	}
	_, err := model.SaveDispatchConfig(cfg, false)
	require.NoError(t, err)

	probedMeta := `[{"model":"gpt-4o","tier":2,"region":"eastus2"}]`
	emptyMeta := `[]`
	channels := []model.Channel{
		{
			Id:          10,
			Name:        "alice-staging",
			Type:        constant.ChannelTypeAzure,
			Key:         "secret-key-alice-1",
			Status:      common.ChannelStatusEnabled,
			Group:       "default",
			CreatedTime: now - 300,
			AzureMeta:   &probedMeta,
			CreatorId:   1,
		},
		{
			Id:          11,
			Name:        "alice-auto-disabled",
			Type:        constant.ChannelTypeAzure,
			Key:         "secret-key-alice-2",
			Status:      common.ChannelStatusAutoDisabled,
			Group:       "prod-east",
			CreatedTime: now - 600,
			TestTime:    now - 100,
			AzureMeta:   &emptyMeta,
			CreatorId:   1,
		},
		{
			Id:          12,
			Name:        "alice-dead",
			Type:        constant.ChannelTypeOpenAI,
			Key:         "secret-key-alice-3",
			Status:      common.ChannelStatusAutoDisabled,
			Group:       "已死",
			CreatedTime: now - 900,
			CreatorId:   1,
		},
		{
			Id:          20,
			Name:        "bob-live",
			Type:        constant.ChannelTypeAzure,
			Key:         "secret-key-bob-1",
			Status:      common.ChannelStatusEnabled,
			Group:       "prod-west",
			CreatedTime: now - 500,
			AzureMeta:   &probedMeta,
			CreatorId:   2,
		},
		{
			Id:          21,
			Name:        "bob-manual-off",
			Type:        constant.ChannelTypeOpenAI,
			Key:         "secret-key-bob-2",
			Status:      common.ChannelStatusManuallyDisabled,
			Group:       "prod-west",
			CreatedTime: now - 400,
			CreatorId:   2,
		},
		{
			Id:          22,
			Name:        "bob-auto-disabled",
			Type:        constant.ChannelTypeOpenAI,
			Key:         "secret-key-bob-3",
			Status:      common.ChannelStatusAutoDisabled,
			Group:       "prod-west",
			CreatedTime: now - 200,
			TestTime:    now - 50,
			CreatorId:   2,
		},
	}
	for i := range channels {
		require.NoError(t, db.Create(&channels[i]).Error)
	}

	require.NoError(t, db.Create(&model.DispatchMapping{
		ChannelId:       20,
		Downstream:      "site-a",
		DownstreamGroup: "prod",
		Status:          "ok",
		CreatedAt:       now - 120,
		UpdatedAt:       now - 60,
	}).Error)
	require.NoError(t, db.Create(&model.DispatchMapping{
		ChannelId:       11,
		Downstream:      "site-a",
		DownstreamGroup: "prod",
		Status:          "failed",
		CreatedAt:       now - 120,
		UpdatedAt:       now - 60,
	}).Error)

	totalsJSON, err := common.Marshal(map[string]any{
		"metric":       "channel_sync_delta",
		"updated_at":   now - 30,
		"window_start": now - 330,
		"window_end":   now - 30,
		"error":        "dial tcp 10.0.0.9:8080: internal error",
		"recent_error": "raw upstream failure",
		"rows": []map[string]any{
			{"user_id": 1, "username": "alice", "source": "azure-east", "quota": 500000, "recent_quota": 50000, "channel_count": 2},
			{"user_id": 2, "username": "bob", "source": "azure-west", "quota": 1500000, "recent_quota": 150000, "channel_count": 3},
		},
	})
	require.NoError(t, err)
	require.NoError(t, model.SaveDispatchSnapshot(model.DispatchSnapshotChannelTotals, string(totalsJSON), now-30))

	sitesJSON, err := common.Marshal([]map[string]any{
		{
			"name":       "site-a",
			"updated_at": now - 60,
			"error":      "",
			"data": []map[string]any{
				{"created_at": now - 3600, "model_name": "gpt-4o", "quota": 250000, "count": 42},
				{"created_at": now - 90000, "model_name": "gpt-4o", "quota": 999999, "count": 100},
			},
		},
	})
	require.NoError(t, err)
	require.NoError(t, model.SaveDispatchSnapshot(model.DispatchSnapshotSites, string(sitesJSON), now-60))

	require.NoError(t, db.Create(&model.DispatchPushLog{
		ChannelId:       11,
		ChannelName:     "alice-auto-disabled",
		Downstream:      "site-a",
		DownstreamGroup: "prod",
		Action:          model.DispatchPushActionCreate,
		Status:          model.DispatchPushStatusFailed,
		Event:           model.DispatchPushEventExhausted,
		ErrorMessage:    "HTTP 502 bad gateway",
		PushedAt:        now - 120,
	}).Error)
	require.NoError(t, db.Create(&model.DispatchPushLog{
		ChannelId:       20,
		ChannelName:     "bob-live",
		Downstream:      "site-a",
		DownstreamGroup: "prod",
		Action:          model.DispatchPushActionCreate,
		Status:          model.DispatchPushStatusSuccess,
		Event:           model.DispatchPushEventCreated,
		PushedAt:        now - 180,
	}).Error)

	require.NoError(t, db.Create(&model.DispatchSyncLog{
		SyncType:      model.DispatchSyncTypeUsage,
		TriggerSource: model.DispatchSyncTriggerScheduled,
		Status:        model.DispatchSyncStatusPartial,
		StartedAt:     now - 150,
		TargetCount:   10,
		SuccessCount:  9,
		FailedCount:   1,
		Summary:       "1 downstream failed",
		ErrorMessage:  "timeout",
	}).Error)

	require.NoError(t, db.Create(&model.AuditLog{
		EventId:   "evt-crit-1",
		UserId:    2,
		Username:  "bob",
		ActorRole: common.RoleAdminUser,
		CreatedAt: now - 90,
		Category:  model.AuditCategorySecurity,
		Severity:  model.AuditSeverityCritical,
		Action:    "authz.denied",
		Route:     "/api/channel/10",
		Status:    403,
		Success:   false,
	}).Error)
	require.NoError(t, db.Create(&model.AuditLog{
		EventId:   "evt-high-1",
		UserId:    1,
		Username:  "alice",
		ActorRole: common.RoleAdminUser,
		CreatedAt: now - 110,
		Category:  model.AuditCategoryOperation,
		Severity:  model.AuditSeverityHigh,
		Action:    "channel.key_change",
		Route:     "/api/channel/",
		Status:    200,
		Success:   true,
	}).Error)

	t.Run("rejects common user", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Set("id", 1)
		c.Set("role", common.RoleCommonUser)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/data/overview", nil)
		GetHubOverview(c)
		assert.Contains(t, rec.Body.String(), `"success":false`)
	})

	t.Run("scopes supplier admin strictly to own channels without root telemetry", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Set("id", 1)
		c.Set("role", common.RoleAdminUser)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/data/overview", nil)
		GetHubOverview(c)

		raw := rec.Body.String()
		assert.NotContains(t, raw, "bob")
		assert.NotContains(t, raw, "secret-key")
		assert.NotContains(t, raw, "super-secret-downstream-token")
		assert.NotContains(t, raw, "secret-downstream.example.com")
		assert.NotContains(t, raw, "internal error")
		assert.NotContains(t, raw, "raw upstream failure")
		assert.NotContains(t, raw, "site-a")
		assert.NotContains(t, raw, "evt-crit-1")

		var resp struct {
			Success bool               `json:"success"`
			Data    hubOverviewPayload `json:"data"`
		}
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &resp))
		require.True(t, resp.Success)
		assert.Equal(t, "own", resp.Data.Scope)
		assert.Nil(t, resp.Data.Dispatcher)
		assert.Nil(t, resp.Data.Downstreams)
		assert.Nil(t, resp.Data.Incidents)

		assert.Equal(t, 3, resp.Data.Channels.Total)
		assert.Equal(t, 1, resp.Data.Channels.Enabled)
		assert.Equal(t, 1, resp.Data.Channels.Staging)
		assert.Equal(t, 1, resp.Data.Channels.AutoDisabled)
		assert.Equal(t, 0, resp.Data.Channels.ManuallyDisabled)
		assert.Equal(t, 1, resp.Data.Channels.Dead)
		assert.Equal(t, 2, resp.Data.Channels.AzureTotal)
		assert.Equal(t, 1, resp.Data.Channels.AzureProbed)

		require.Len(t, resp.Data.ChannelAlerts, 1)
		assert.Equal(t, 11, resp.Data.ChannelAlerts[0].Id)
		assert.Empty(t, resp.Data.ChannelAlerts[0].CreatorUsername)

		assert.True(t, resp.Data.Consumption.Available)
		assert.Equal(t, int64(500000), resp.Data.Consumption.TotalQuota)
		assert.Equal(t, int64(50000), resp.Data.Consumption.RecentQuota)
		assert.Equal(t, "sync_failed", resp.Data.Consumption.Error)
		assert.Equal(t, "sync_failed", resp.Data.Consumption.RecentStatus)
	})

	t.Run("returns full hub telemetry for root without exposing secrets", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Set("id", 99)
		c.Set("role", common.RoleRootUser)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/data/overview", nil)
		GetHubOverview(c)

		raw := rec.Body.String()
		assert.NotContains(t, raw, "secret-key")
		assert.NotContains(t, raw, "super-secret-downstream-token")
		assert.NotContains(t, raw, "secret-downstream.example.com")

		var resp struct {
			Success bool               `json:"success"`
			Data    hubOverviewPayload `json:"data"`
		}
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &resp))
		require.True(t, resp.Success)
		assert.Equal(t, "all", resp.Data.Scope)

		assert.Equal(t, 6, resp.Data.Channels.Total)
		assert.Equal(t, 2, resp.Data.Channels.Enabled)
		assert.Equal(t, 1, resp.Data.Channels.Staging)
		assert.Equal(t, 2, resp.Data.Channels.AutoDisabled)
		assert.Equal(t, 1, resp.Data.Channels.ManuallyDisabled)
		assert.Equal(t, 1, resp.Data.Channels.Dead)
		assert.Equal(t, 3, resp.Data.Channels.AzureTotal)
		assert.Equal(t, 2, resp.Data.Channels.AzureProbed)

		require.Len(t, resp.Data.ChannelAlerts, 2)
		assert.Equal(t, 22, resp.Data.ChannelAlerts[0].Id)
		assert.Equal(t, "bob", resp.Data.ChannelAlerts[0].CreatorUsername)
		assert.Equal(t, 11, resp.Data.ChannelAlerts[1].Id)
		assert.Equal(t, "alice", resp.Data.ChannelAlerts[1].CreatorUsername)

		assert.True(t, resp.Data.Consumption.Available)
		assert.Equal(t, int64(2000000), resp.Data.Consumption.TotalQuota)
		assert.Equal(t, int64(200000), resp.Data.Consumption.RecentQuota)
		assert.Equal(t, 2, resp.Data.Consumption.SourceCount)
		assert.Equal(t, 2, resp.Data.Consumption.SupplierCount)

		require.NotNil(t, resp.Data.Dispatcher)
		assert.True(t, resp.Data.Dispatcher.Enabled)
		assert.Equal(t, int64(1), resp.Data.Dispatcher.Counts["ok"])
		assert.Equal(t, int64(1), resp.Data.Dispatcher.Counts["failed"])
		assert.Equal(t, 2, resp.Data.Dispatcher.DownstreamTotal)
		assert.Equal(t, 1, resp.Data.Dispatcher.DownstreamEnabled)

		require.Len(t, resp.Data.Downstreams, 2)
		assert.Equal(t, "site-a", resp.Data.Downstreams[0].Name)
		assert.Equal(t, int64(250000), resp.Data.Downstreams[0].Quota24h)
		assert.Equal(t, int64(42), resp.Data.Downstreams[0].Requests24h)
		assert.Equal(t, "site-b", resp.Data.Downstreams[1].Name)
		assert.False(t, resp.Data.Downstreams[1].Enabled)

		require.NotNil(t, resp.Data.Incidents)
		assert.Equal(t, int64(1), resp.Data.Incidents.AuditCritical24h)
		assert.Equal(t, int64(1), resp.Data.Incidents.AuditHigh24h)
		assert.Len(t, resp.Data.Incidents.RecentAuditAlerts, 2)
		assert.Equal(t, int64(1), resp.Data.Incidents.PushFailed24h)
		assert.Equal(t, int64(1), resp.Data.Incidents.PushSuccess24h)
		require.Len(t, resp.Data.Incidents.RecentPushFailures, 1)
		assert.Equal(t, "site-a", resp.Data.Incidents.RecentPushFailures[0].Downstream)
		assert.Equal(t, int64(1), resp.Data.Incidents.SyncPartial24h)
		require.Len(t, resp.Data.Incidents.RecentSyncIssues, 1)
	})
}

func TestHubOverviewHandlesEmptyDatabaseGracefully(t *testing.T) {
	setupOverviewTestDB(t)
	t.Setenv("DOWNSTREAM_USAGE_SNAPSHOT", t.TempDir()+"/missing.json")

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Set("id", 1)
	c.Set("role", common.RoleRootUser)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/data/overview", nil)
	GetHubOverview(c)

	var resp struct {
		Success bool               `json:"success"`
		Data    hubOverviewPayload `json:"data"`
	}
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &resp))
	require.True(t, resp.Success)
	assert.Zero(t, resp.Data.Channels.Total)
	assert.False(t, resp.Data.Consumption.Available)
	assert.Empty(t, resp.Data.ChannelAlerts)
	require.NotNil(t, resp.Data.Dispatcher)
	require.NotNil(t, resp.Data.Incidents)
}

func TestHubOverviewSupplierIncludesSubAccounts(t *testing.T) {
	db := setupOverviewTestDB(t)
	now := time.Now().Unix()
	require.NoError(t, db.Create(&model.User{Id: 1, Username: "parent", Role: common.RoleAdminUser, AffCode: "PARENT1"}).Error)
	require.NoError(t, db.Create(&model.User{Id: 2, Username: "stranger", Role: common.RoleAdminUser, AffCode: "STRANGER2"}).Error)
	require.NoError(t, db.Create(&model.User{Id: 3, Username: "sub", Role: common.RoleAdminUser, ParentId: 1, AffCode: "SUB3"}).Error)
	for _, channel := range []model.Channel{
		{Id: 10, Name: "parent-channel", Key: "k", Status: common.ChannelStatusEnabled, CreatorId: 1},
		{Id: 20, Name: "stranger-channel", Key: "k", Status: common.ChannelStatusEnabled, CreatorId: 2},
		{Id: 30, Name: "sub-channel", Key: "k", Status: common.ChannelStatusAutoDisabled, CreatorId: 3},
	} {
		require.NoError(t, db.Create(&channel).Error)
	}
	totalsJSON, err := common.Marshal(map[string]any{
		"metric":     "channel_sync_delta",
		"updated_at": now - 30,
		"rows": []map[string]any{
			{"user_id": 1, "source": "azure", "quota": 100},
			{"user_id": 2, "source": "azure", "quota": 500},
			{"user_id": 3, "source": "azure", "quota": 40},
		},
	})
	require.NoError(t, err)
	require.NoError(t, model.SaveDispatchSnapshot(model.DispatchSnapshotChannelTotals, string(totalsJSON), now-30))

	// The parent's overview covers its sub-account's channels and usage; the
	// sub-account's covers only its own.
	for _, tc := range []struct {
		userID   int
		channels int
		quota    int64
	}{
		{userID: 1, channels: 2, quota: 140},
		{userID: 3, channels: 1, quota: 40},
	} {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Set("id", tc.userID)
		c.Set("role", common.RoleAdminUser)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/data/overview", nil)
		GetHubOverview(c)
		var resp struct {
			Success bool               `json:"success"`
			Data    hubOverviewPayload `json:"data"`
		}
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &resp))
		require.True(t, resp.Success, rec.Body.String())
		assert.Equal(t, tc.channels, resp.Data.Channels.Total)
		assert.Equal(t, tc.quota, resp.Data.Consumption.TotalQuota)
		assert.Contains(t, rec.Body.String(), "sub-channel")
		assert.NotContains(t, rec.Body.String(), "stranger")
		require.Len(t, resp.Data.ChannelAlerts, 1)
		if tc.userID == 1 {
			assert.Equal(t, "sub", resp.Data.ChannelAlerts[0].CreatorUsername)
			assert.Equal(t, "parent", resp.Data.ChannelAlerts[0].CreatorParentUsername)
		} else {
			assert.Empty(t, resp.Data.ChannelAlerts[0].CreatorUsername)
		}
	}

	// Root sees parent-child hierarchy on both channel alerts and audit alerts.
	require.NoError(t, db.Create(&model.AuditLog{
		EventId: "evt-sub-alert", UserId: 3, Username: "sub", ActorRole: common.RoleAdminUser,
		CreatedAt: now - 10, Category: model.AuditCategorySecurity, Severity: model.AuditSeverityHigh,
		Action: "sub_account.manage", Success: true,
	}).Error)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Set("id", 99)
	c.Set("role", common.RoleRootUser)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/data/overview", nil)
	GetHubOverview(c)
	var rootResp struct {
		Success bool               `json:"success"`
		Data    hubOverviewPayload `json:"data"`
	}
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &rootResp))
	require.True(t, rootResp.Success, rec.Body.String())
	require.Len(t, rootResp.Data.ChannelAlerts, 1)
	assert.Equal(t, "sub", rootResp.Data.ChannelAlerts[0].CreatorUsername)
	assert.Equal(t, "parent", rootResp.Data.ChannelAlerts[0].CreatorParentUsername)
	require.NotNil(t, rootResp.Data.Incidents)
	require.Len(t, rootResp.Data.Incidents.RecentAuditAlerts, 1)
	assert.Equal(t, "sub", rootResp.Data.Incidents.RecentAuditAlerts[0].Username)
	assert.Equal(t, "parent", rootResp.Data.Incidents.RecentAuditAlerts[0].ParentUsername)
}
