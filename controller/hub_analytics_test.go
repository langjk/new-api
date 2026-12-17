package controller

import (
	"fmt"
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

func setupHubAnalyticsTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(
		&model.Option{},
		&model.User{},
		&model.Channel{},
		&model.DispatchMapping{},
		&model.DispatchPushLog{},
		&model.DispatchSyncLog{},
		&model.DispatchChannelSyncLog{},
	))

	prevDB := model.DB
	model.DB = db
	t.Cleanup(func() {
		model.DB = prevDB
		_ = sqlDB.Close()
	})
	return db
}

func TestGetHubSupplyAnalyticsScopingAndAggregations(t *testing.T) {
	db := setupHubAnalyticsTestDB(t)
	now := time.Now().Unix()

	// Seed users: supplier (id=10), sub-account of supplier (id=11), other supplier (id=20).
	require.NoError(t, db.Create(&model.User{Id: 10, Username: "sup-a", Password: "x", Role: common.RoleAdminUser, AffCode: "supa"}).Error)
	require.NoError(t, db.Create(&model.User{Id: 11, Username: "sup-a-sub", Password: "x", Role: common.RoleAdminUser, ParentId: 10, AffCode: "supasub"}).Error)
	require.NoError(t, db.Create(&model.User{Id: 20, Username: "sup-b", Password: "x", Role: common.RoleAdminUser, AffCode: "supb"}).Error)

	azureBase := "https://demo.openai.azure.com"
	azureMetaT5 := `[{"model":"gpt-4o","tier":5,"region":"eastus2"},{"model":"gpt-4o-mini","tier":5,"region":"swedencentral"}]`
	azureMetaPTU := `[{"model":"gpt-4o","offer":"ptum","region":"eastus2"}]`

	channels := []model.Channel{
		{Id: 1, Name: "az-ok", Type: constant.ChannelTypeAzure, BaseURL: &azureBase, Status: common.ChannelStatusEnabled, Group: "prod", CreatedTime: now - 3600, UsedQuota: 1000, AzureMeta: &azureMetaT5, CreatorId: 10},
		{Id: 2, Name: "az-ptu-staging", Type: constant.ChannelTypeAzure, BaseURL: &azureBase, Status: common.ChannelStatusEnabled, Group: "default", CreatedTime: now - 7200, UsedQuota: 500, AzureMeta: &azureMetaPTU, CreatorId: 11},
		{Id: 3, Name: "az-dead", Type: constant.ChannelTypeAzure, BaseURL: &azureBase, Status: common.ChannelStatusAutoDisabled, Group: "已死", CreatedTime: now - 20*86400, UsedQuota: 2000, CreatorId: 10},
		{Id: 4, Name: "other-openai", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusAutoDisabled, Group: "prod", CreatedTime: now - 1800, UsedQuota: 300, CreatorId: 20},
	}
	for i := range channels {
		require.NoError(t, db.Create(&channels[i]).Error)
	}

	syncLogs := []model.DispatchChannelSyncLog{
		{ChannelId: 3, SyncType: model.DispatchSyncTypeUsage, SyncedAt: now - 3600, Downstream: "site-a", Status: "ok", Event: model.DispatchChannelEventMarkedDead, BanReason: "upstream 401   invalid key"},
		{ChannelId: 3, SyncType: model.DispatchSyncTypeUsage, SyncedAt: now - 1800, Downstream: "site-a", Status: "ok", Event: model.DispatchChannelEventMarkedDead, BanReason: "upstream 401 invalid key"},
		{ChannelId: 4, SyncType: model.DispatchSyncTypeUsage, SyncedAt: now - 1200, Downstream: "site-b", Status: "ok", Event: model.DispatchChannelEventBanUpdated, BanReason: "secret other supplier ban"},
	}
	for i := range syncLogs {
		require.NoError(t, db.Create(&syncLogs[i]).Error)
	}

	// Common user is rejected.
	recUser := httptest.NewRecorder()
	ctxUser, _ := gin.CreateTestContext(recUser)
	ctxUser.Set("role", common.RoleCommonUser)
	ctxUser.Set("id", 99)
	ctxUser.Request = httptest.NewRequest(http.MethodGet, "/api/data/supply-analytics?days=7", nil)
	GetHubSupplyAnalytics(ctxUser)
	assert.Contains(t, recUser.Body.String(), `"success":false`)

	// Supplier (id=10) sees own + sub-account (channels 1, 2, 3), never channel 4 or its ban reason.
	recSup := httptest.NewRecorder()
	ctxSup, _ := gin.CreateTestContext(recSup)
	ctxSup.Set("role", common.RoleAdminUser)
	ctxSup.Set("id", 10)
	ctxSup.Request = httptest.NewRequest(http.MethodGet, "/api/data/supply-analytics?days=7", nil)
	GetHubSupplyAnalytics(ctxSup)
	require.Equal(t, http.StatusOK, recSup.Code)

	var supResp struct {
		Success bool                      `json:"success"`
		Data    hubSupplyAnalyticsPayload `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recSup.Body.Bytes(), &supResp))
	require.True(t, supResp.Success)
	assert.Equal(t, "own", supResp.Data.Scope)
	assert.Equal(t, 7, supResp.Data.Days)
	assert.Equal(t, 3, supResp.Data.Summary.Total)
	assert.Equal(t, 2, supResp.Data.Summary.Enabled)
	assert.Equal(t, 1, supResp.Data.Summary.Staging)
	assert.Equal(t, 1, supResp.Data.Summary.Dead)
	assert.Equal(t, 3, supResp.Data.Summary.AzureTotal)
	assert.Equal(t, 2, supResp.Data.Summary.AzureProbed)
	assert.Equal(t, 1, supResp.Data.Summary.AzurePTU)
	assert.Equal(t, 2, supResp.Data.Summary.AddedInWindow)
	assert.Equal(t, 1, supResp.Data.Summary.DiedInWindow)
	assert.Len(t, supResp.Data.LifecycleTrend, 7)
	require.Len(t, supResp.Data.BanReasons, 1)
	assert.Equal(t, "upstream 401 invalid key", supResp.Data.BanReasons[0].Reason)
	assert.Equal(t, 2, supResp.Data.BanReasons[0].EventCount)
	assert.Equal(t, 1, supResp.Data.BanReasons[0].ChannelCount)
	assert.NotContains(t, recSup.Body.String(), "secret other supplier ban")

	// Root sees all 4 channels and both ban reasons.
	recRoot := httptest.NewRecorder()
	ctxRoot, _ := gin.CreateTestContext(recRoot)
	ctxRoot.Set("role", common.RoleRootUser)
	ctxRoot.Set("id", 1)
	ctxRoot.Request = httptest.NewRequest(http.MethodGet, "/api/data/supply-analytics?days=7", nil)
	GetHubSupplyAnalytics(ctxRoot)
	require.Equal(t, http.StatusOK, recRoot.Code)

	var rootResp struct {
		Success bool                      `json:"success"`
		Data    hubSupplyAnalyticsPayload `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recRoot.Body.Bytes(), &rootResp))
	require.True(t, rootResp.Success)
	assert.Equal(t, "all", rootResp.Data.Scope)
	assert.Equal(t, 4, rootResp.Data.Summary.Total)
	assert.Equal(t, 1, rootResp.Data.Summary.AutoDisabled)
	assert.Len(t, rootResp.Data.BySource, 2)
	assert.Len(t, rootResp.Data.AzureTiers, 3) // PTU, T5, unprobed
	assert.Len(t, rootResp.Data.AzureRegions, 2)
	assert.Len(t, rootResp.Data.BanReasons, 2)
}

func TestGetHubSupplyAnalyticsTodayAndFineGrainedBreakdowns(t *testing.T) {
	db := setupHubAnalyticsTestDB(t)
	now := time.Now().Unix()
	const tzOffset = int64(8 * 3600)
	todayStart := startOfDayWithOffset(now, tzOffset)
	yesterdayStart := todayStart - analyticsDaySeconds

	require.NoError(t, db.Create(&model.User{Id: 10, Username: "sup-alpha", Password: "x", Role: common.RoleAdminUser, AffCode: "supalpha"}).Error)
	require.NoError(t, db.Create(&model.User{Id: 11, Username: "sup-alpha-sub", Password: "x", Role: common.RoleAdminUser, ParentId: 10, AffCode: "supalphasub"}).Error)
	require.NoError(t, db.Create(&model.User{Id: 20, Username: "sup-beta", Password: "x", Role: common.RoleAdminUser, AffCode: "supbeta"}).Error)

	azureBase := "https://demo.openai.azure.com"
	claudeAzureBase := "https://demo.services.ai.azure.com"
	azureMetaT5 := `[{"model":"gpt-4o","tier":5,"region":"eastus2"}]`
	azureMetaT2 := `[{"model":"gpt-4o","tier":2,"region":"swedencentral"}]`
	azureMetaPTU := `[{"model":"gpt-4o","offer":"ptum","region":"eastus2"}]`

	channels := []model.Channel{
		// Today (UTC+8)
		{Id: 101, Name: "today-az-t5", Type: constant.ChannelTypeAzure, BaseURL: &azureBase, Status: common.ChannelStatusEnabled, Group: "prod", CreatedTime: todayStart + 3600, UsedQuota: 100, AzureMeta: &azureMetaT5, CreatorId: 10},
		{Id: 102, Name: "today-az-ptu-staging", Type: constant.ChannelTypeAzure, BaseURL: &azureBase, Status: common.ChannelStatusEnabled, Group: "default", CreatedTime: todayStart + 3600 + 300, UsedQuota: 200, AzureMeta: &azureMetaPTU, CreatorId: 11},
		{Id: 103, Name: "today-az-unprobed-auto", Type: constant.ChannelTypeAzure, BaseURL: &azureBase, Status: common.ChannelStatusAutoDisabled, Group: "prod", CreatedTime: todayStart + 7200, UsedQuota: 0, CreatorId: 20},
		{Id: 104, Name: "today-openai", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Group: "prod", CreatedTime: todayStart + 7200 + 60, UsedQuota: 50, CreatorId: 20},
		{Id: 105, Name: "today-claude-azure", Type: constant.ChannelTypeAnthropic, BaseURL: &claudeAzureBase, Status: common.ChannelStatusManuallyDisabled, Group: "prod", CreatedTime: todayStart + 10800, UsedQuota: 0, CreatorId: 10},
		// Yesterday (UTC+8)
		{Id: 106, Name: "yesterday-az-t2", Type: constant.ChannelTypeAzure, BaseURL: &azureBase, Status: common.ChannelStatusEnabled, Group: "prod", CreatedTime: yesterdayStart + 1800, UsedQuota: 300, AzureMeta: &azureMetaT2, CreatorId: 10},
		{Id: 107, Name: "yesterday-openai-dead", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusAutoDisabled, Group: "已死", CreatedTime: yesterdayStart + 3600, UsedQuota: 400, CreatorId: 20},
	}
	for i := range channels {
		require.NoError(t, db.Create(&channels[i]).Error)
	}

	// Root request with UTC+8 tz_offset.
	recRoot := httptest.NewRecorder()
	ctxRoot, _ := gin.CreateTestContext(recRoot)
	ctxRoot.Set("role", common.RoleRootUser)
	ctxRoot.Set("id", 1)
	ctxRoot.Request = httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/data/supply-analytics?days=7&tz_offset=%d", tzOffset), nil)
	GetHubSupplyAnalytics(ctxRoot)
	require.Equal(t, http.StatusOK, recRoot.Code)

	var rootResp struct {
		Success bool                      `json:"success"`
		Data    hubSupplyAnalyticsPayload `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recRoot.Body.Bytes(), &rootResp))
	require.True(t, rootResp.Success)

	data := rootResp.Data
	assert.Equal(t, todayStart, data.TodayStart)
	assert.Equal(t, 5, data.Summary.AddedToday)
	assert.Equal(t, 2, data.Summary.AddedYesterday)
	assert.Equal(t, 3, data.Summary.AzureAddedToday)
	assert.Equal(t, 1, data.Summary.AzureAddedYesterday)
	assert.Equal(t, 4, data.Summary.AzureAddedInWindow)

	assert.Equal(t, 5, data.Today.Total)
	assert.Equal(t, 3, data.Today.Enabled)
	assert.Equal(t, 1, data.Today.Staging)
	assert.Equal(t, 1, data.Today.AutoDisabled)
	assert.Equal(t, 1, data.Today.ManuallyDisabled)
	assert.Equal(t, 2, data.Today.YesterdayTotal)
	assert.Equal(t, 3, data.Today.AzureTotal)
	assert.Equal(t, 2, data.Today.AzureEnabled)
	assert.Equal(t, 1, data.Today.AzureStaging)
	assert.Equal(t, 1, data.Today.AzureAutoDisabled)
	assert.Equal(t, 2, data.Today.AzureProbed)
	assert.Equal(t, 1, data.Today.AzurePTU)
	assert.Equal(t, 1, data.Today.AzureUnprobed)
	assert.Equal(t, 1, data.Today.AzureYesterdayTotal)

	// Hourly buckets align with todayStart (UTC+8).
	require.Len(t, data.Today.Hourly, 24)
	assert.Equal(t, 2, data.Today.Hourly[1].Added)
	assert.Equal(t, 2, data.Today.Hourly[1].AzureAdded)
	assert.Equal(t, 2, data.Today.Hourly[2].Added)
	assert.Equal(t, 1, data.Today.Hourly[2].AzureAdded)
	assert.Equal(t, 1, data.Today.Hourly[3].Added)
	assert.Equal(t, 0, data.Today.Hourly[3].AzureAdded)

	// Today's channel types: Azure (3), OpenAI (1), Anthropic (1).
	require.Len(t, data.Today.ByType, 3)
	assert.Equal(t, constant.ChannelTypeAzure, data.Today.ByType[0].Type)
	assert.Equal(t, 3, data.Today.ByType[0].Total)

	// Today's Azure tiers: PTU (1), T5 (1), unprobed (1).
	require.Len(t, data.Today.AzureTiers, 3)
	assert.Equal(t, "PTU", data.Today.AzureTiers[0].Tier)
	assert.Equal(t, 1, data.Today.AzureTiers[0].Total)
	assert.Equal(t, 1, data.Today.AzureTiers[0].Staging)
	assert.Equal(t, "T5", data.Today.AzureTiers[1].Tier)
	assert.Equal(t, 1, data.Today.AzureTiers[1].Enabled)
	assert.Equal(t, "unprobed", data.Today.AzureTiers[2].Tier)
	assert.Equal(t, 1, data.Today.AzureTiers[2].AutoDisabled)

	// Root creator rollup merges sub-account 11 into parent supplier 10 ("sup-alpha").
	require.Len(t, data.ByCreator, 2)
	assert.Equal(t, "sup-alpha", data.ByCreator[0].Username)
	assert.Equal(t, 3, data.ByCreator[0].AddedToday)
	assert.Equal(t, 2, data.ByCreator[0].AzureAddedToday)
	assert.Equal(t, []supplyAzureTierCount{{Tier: "PTU", Count: 1}, {Tier: "T5", Count: 1}}, data.ByCreator[0].AzureTiersToday)
	assert.Equal(t, "sup-beta", data.ByCreator[1].Username)
	assert.Equal(t, 2, data.ByCreator[1].AddedToday)
	assert.Equal(t, 1, data.ByCreator[1].AzureAddedToday)

	// Supplier (id=10) only sees own + sub-account 11 separately, never sup-beta.
	recSup := httptest.NewRecorder()
	ctxSup, _ := gin.CreateTestContext(recSup)
	ctxSup.Set("role", common.RoleAdminUser)
	ctxSup.Set("id", 10)
	ctxSup.Request = httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/data/supply-analytics?days=7&tz_offset=%d", tzOffset), nil)
	GetHubSupplyAnalytics(ctxSup)
	require.Equal(t, http.StatusOK, recSup.Code)

	var supResp struct {
		Success bool                      `json:"success"`
		Data    hubSupplyAnalyticsPayload `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recSup.Body.Bytes(), &supResp))
	require.True(t, supResp.Success)
	assert.Equal(t, 3, supResp.Data.Today.Total)
	assert.Equal(t, 2, supResp.Data.Today.AzureTotal)
	require.Len(t, supResp.Data.ByCreator, 2)
	assert.Equal(t, "sup-alpha", supResp.Data.ByCreator[0].Username)
	assert.Equal(t, "sup-alpha-sub", supResp.Data.ByCreator[1].Username)
	assert.NotContains(t, recSup.Body.String(), "sup-beta")

	// Lifecycle trend tracks Azure additions per day.
	lastDay := data.LifecycleTrend[len(data.LifecycleTrend)-1]
	assert.Equal(t, todayStart, lastDay.DayStart)
	assert.Equal(t, 5, lastDay.Added)
	assert.Equal(t, 3, lastDay.AzureAdded)
}

func TestGetHubDispatchAnalyticsRootOnlyAndMetrics(t *testing.T) {
	db := setupHubAnalyticsTestDB(t)
	now := time.Now().Unix()

	mappings := []model.DispatchMapping{
		{ChannelId: 1, Downstream: "site-a", DownstreamGroup: "g1", Status: "ok", CreatedAt: now - 3600, UpdatedAt: now - 100},
		{ChannelId: 2, Downstream: "site-a", DownstreamGroup: "g1", Status: "failed", CreatedAt: now - 3600, UpdatedAt: now - 100},
		{ChannelId: 3, Downstream: "-", DownstreamGroup: "", Status: "waiting", CreatedAt: now - 3600, UpdatedAt: now - 100},
	}
	for i := range mappings {
		require.NoError(t, db.Create(&mappings[i]).Error)
	}

	pushes := []model.DispatchPushLog{
		{PushedAt: now - 1800, Action: model.DispatchPushActionCreate, Event: model.DispatchPushEventCreated, Status: model.DispatchPushStatusSuccess, ChannelId: 1, Downstream: "site-a", DurationMs: 200},
		{PushedAt: now - 1200, Action: model.DispatchPushActionCreate, Event: model.DispatchPushEventRetry, Status: model.DispatchPushStatusRetry, ChannelId: 2, Downstream: "site-a", DurationMs: 400},
		{PushedAt: now - 600, Action: model.DispatchPushActionRepush, Event: model.DispatchPushEventExhausted, Status: model.DispatchPushStatusFailed, ChannelId: 2, Downstream: "site-b", DurationMs: 600},
	}
	for i := range pushes {
		require.NoError(t, db.Create(&pushes[i]).Error)
	}

	syncs := []model.DispatchSyncLog{
		{SyncType: model.DispatchSyncTypeUsage, Status: model.DispatchSyncStatusSuccess, StartedAt: now - 1800, DurationMs: 1000},
		{SyncType: model.DispatchSyncTypeDashboard, Status: model.DispatchSyncStatusPartial, StartedAt: now - 900, DurationMs: 2000},
	}
	for i := range syncs {
		require.NoError(t, db.Create(&syncs[i]).Error)
	}

	// Non-root admin is rejected.
	recAdmin := httptest.NewRecorder()
	ctxAdmin, _ := gin.CreateTestContext(recAdmin)
	ctxAdmin.Set("role", common.RoleAdminUser)
	ctxAdmin.Set("id", 10)
	ctxAdmin.Request = httptest.NewRequest(http.MethodGet, "/api/data/dispatch-analytics?days=1", nil)
	GetHubDispatchAnalytics(ctxAdmin)
	assert.Contains(t, recAdmin.Body.String(), `"success":false`)

	// Root receives 24 hourly buckets for days=1 and aggregated push/sync metrics.
	recRoot := httptest.NewRecorder()
	ctxRoot, _ := gin.CreateTestContext(recRoot)
	ctxRoot.Set("role", common.RoleRootUser)
	ctxRoot.Set("id", 1)
	ctxRoot.Request = httptest.NewRequest(http.MethodGet, "/api/data/dispatch-analytics?days=1", nil)
	GetHubDispatchAnalytics(ctxRoot)
	require.Equal(t, http.StatusOK, recRoot.Code)

	var resp struct {
		Success bool                        `json:"success"`
		Data    hubDispatchAnalyticsPayload `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recRoot.Body.Bytes(), &resp))
	require.True(t, resp.Success)
	assert.Equal(t, "hour", resp.Data.Granularity)
	assert.Len(t, resp.Data.PushTrend, 24)
	assert.Len(t, resp.Data.SyncTrend, 24)
	assert.Equal(t, 3, resp.Data.Summary.MappingTotal)
	assert.Equal(t, 1, resp.Data.Summary.MappingOk)
	assert.Equal(t, 1, resp.Data.Summary.MappingFailed)
	assert.Equal(t, 1, resp.Data.Summary.MappingWaiting)
	assert.Equal(t, 3, resp.Data.Summary.PushTotal)
	assert.Equal(t, 1, resp.Data.Summary.PushSuccess)
	assert.Equal(t, 1, resp.Data.Summary.PushRetry)
	assert.Equal(t, 1, resp.Data.Summary.PushFailed)
	assert.True(t, resp.Data.Summary.HasPushRate)
	assert.InDelta(t, 33.33, resp.Data.Summary.PushSuccessRate, 0.01)
	assert.Equal(t, int64(400), resp.Data.Summary.PushAvgDuration)
	assert.Equal(t, 2, resp.Data.Summary.SyncTotal)
	assert.Equal(t, 1, resp.Data.Summary.SyncSuccess)
	assert.Equal(t, 1, resp.Data.Summary.SyncPartial)
	assert.InDelta(t, 50.0, resp.Data.Summary.SyncSuccessRate, 0.01)
	assert.Equal(t, int64(1500), resp.Data.Summary.SyncAvgDuration)
	require.Len(t, resp.Data.MappingsByDownstream, 2)
	assert.Equal(t, "site-a", resp.Data.MappingsByDownstream[0].Downstream)
	assert.Equal(t, "-", resp.Data.MappingsByDownstream[1].Downstream)
	assert.Len(t, resp.Data.PushByDownstream, 2)
	assert.Len(t, resp.Data.PushByAction, 2)
	assert.Len(t, resp.Data.SyncByType, 2)
}
