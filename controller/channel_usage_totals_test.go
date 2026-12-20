package controller

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestChannelUsageTotalsOwnerIsolationAndSanitization(t *testing.T) {
	db := setupOverviewTestDB(t)
	require.NoError(t, db.Create(&model.User{Id: 4, Username: "carol", Role: common.RoleAdminUser, ParentId: 1, AffCode: "CAROL4"}).Error)
	path := filepath.Join(t.TempDir(), "snapshot.json")
	t.Setenv("DOWNSTREAM_USAGE_SNAPSHOT", path)
	require.NoError(t, os.WriteFile(path, []byte(`{"channel_totals":{"metric":"channel_sync_delta","updated_at":1000,"window_start":700,"window_end":1000,"error":"dial tcp 10.0.0.5:8080: secret upstream error","recent_error":"raw internal failure","channels":{"private-key":"hidden"},"rows":[{"user_id":1,"username":"alice","source":"gpt-openai","quota":100,"recent_quota":5,"channel_count":1},{"user_id":2,"username":"bob","source":"gpt-openai","quota":200,"recent_quota":10,"channel_count":2},{"user_id":4,"username":"carol","source":"gpt-openai","quota":40,"recent_quota":2,"channel_count":1}],"users":[{"id":1,"username":"alice"},{"id":2,"username":"bob"},{"id":3,"username":"zero"},{"id":4,"username":"carol"}]}}`), 0600))
	for _, role := range []int{0, common.RoleCommonUser, common.RoleAdminUser, common.RoleRootUser} {
		response := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(response)
		c.Set("id", 1)
		c.Set("role", role)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/data/channel-totals?user_id=2", nil)
		GetChannelUsageTotals(c)
		body := response.Body.String()
		assert.NotContains(t, body, "private-key")
		assert.NotContains(t, body, "hidden")
		if role >= common.RoleRootUser {
			assert.Contains(t, body, `"quota":340`)
			assert.Contains(t, body, `"recent_quota":17`)
			assert.Contains(t, body, "zero")
			assert.Contains(t, body, "secret upstream error")
			assert.Contains(t, body, "raw internal failure")
		} else if role >= common.RoleAdminUser {
			// Alice sees the raw usage of her sub-account carol next to her own.
			assert.Contains(t, body, `"quota":100`)
			assert.Contains(t, body, `"user_id":4,"parent_id":1,"username":"carol"`)
			assert.Contains(t, body, `"quota":140`)
			assert.NotContains(t, body, "bob")
			assert.NotContains(t, body, "zero")
			assert.NotContains(t, body, "secret upstream error")
			assert.NotContains(t, body, "raw internal failure")
			assert.Contains(t, body, `"error":"sync_failed"`)
			assert.Contains(t, body, `"recent_error":"sync_failed"`)
		} else {
			assert.Contains(t, body, `"success":false`)
			assert.NotContains(t, body, "alice")
		}
	}

	// The sub-account sees only its own usage, not its parent's.
	response := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(response)
	c.Set("id", 4)
	c.Set("role", common.RoleAdminUser)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/data/channel-totals", nil)
	GetChannelUsageTotals(c)
	body := response.Body.String()
	assert.Contains(t, body, `"username":"carol"`)
	assert.Contains(t, body, `"quota":40`)
	assert.NotContains(t, body, "alice")
	assert.NotContains(t, body, "bob")
}

func TestChannelUsageTotalsMissingSnapshotIsUnavailable(t *testing.T) {
	t.Setenv("DOWNSTREAM_USAGE_SNAPSHOT", filepath.Join(t.TempDir(), "missing"))
	r := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(r)
	c.Set("id", 1)
	c.Set("role", common.RoleAdminUser)
	GetChannelUsageTotals(c)
	assert.Contains(t, r.Body.String(), `"success":false`)
}

func TestChannelUsageTotalsRangeAndDownstreamIsolation(t *testing.T) {
	setupOverviewTestDB(t)
	path := filepath.Join(t.TempDir(), "snapshot.json")
	t.Setenv("DOWNSTREAM_USAGE_SNAPSHOT", path)
	require.NoError(t, os.WriteFile(path, []byte(`{"channel_totals":{"updated_at":1600,"rows":[{"user_id":1,"source":"gpt","quota":100,"downstreams":[{"downstream":"noah","quota":110},{"downstream":"__unattributed__","quota":-10}]},{"user_id":2,"source":"gpt","quota":999,"downstreams":[{"downstream":"private-site","quota":999}]}],"users":[{"id":1,"username":"alice"},{"id":2,"username":"bob"}],"history":[{"start":1000,"end":1300,"rows":[{"user_id":1,"source":"gpt","quota":20,"downstreams":[{"downstream":"noah","quota":25},{"downstream":"__unattributed__","quota":-5}]},{"user_id":2,"source":"gpt","quota":30}]},{"start":1300,"end":1600,"rows":[]}]}}`), 0600))
	for _, role := range []int{common.RoleAdminUser, common.RoleRootUser} {
		for _, tc := range []struct {
			query, status string
			samples       int
		}{
			{"start_timestamp=1000&end_timestamp=1600", "complete", 2},
			{"start_timestamp=1100&end_timestamp=1600", "complete", 1},
			{"start_timestamp=500&end_timestamp=1600", "partial", 2},
			{"start_timestamp=100&end_timestamp=500", "unavailable", 0},
		} {
			response := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(response)
			c.Set("id", 1)
			c.Set("role", role)
			c.Request = httptest.NewRequest(http.MethodGet, "/api/data/channel-totals?"+tc.query+"&user_id=2", nil)
			GetChannelUsageTotals(c)
			var body struct {
				Success bool `json:"success"`
				Data    struct {
					Users []channelUsageGroup `json:"users"`
					Range channelUsageRange   `json:"range"`
				} `json:"data"`
			}
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &body))
			require.True(t, body.Success, response.Body.String())
			assert.Equal(t, tc.status, body.Data.Range.Status)
			assert.Equal(t, tc.samples, body.Data.Range.Samples)
			for _, user := range body.Data.Users {
				var sum, period int64
				for _, ds := range user.Downstreams {
					sum += ds.Quota
					period += ds.PeriodQuota
				}
				assert.Equal(t, user.Quota, sum)
				assert.Equal(t, user.PeriodQuota, period)
				if tc.samples == 1 || tc.samples == 0 {
					assert.Zero(t, user.PeriodQuota)
				}
			}
			if role < common.RoleRootUser {
				assert.NotContains(t, response.Body.String(), "private-site")
				assert.NotContains(t, response.Body.String(), "bob")
			}
		}
	}
}

func TestChannelUsageTotalsRejectsInvalidRangesAndMarksGaps(t *testing.T) {
	setupOverviewTestDB(t)
	path := filepath.Join(t.TempDir(), "snapshot.json")
	t.Setenv("DOWNSTREAM_USAGE_SNAPSHOT", path)
	require.NoError(t, os.WriteFile(path, []byte(`{"channel_totals":{"updated_at":1900,"history":[{"start":1000,"end":1300,"rows":[]},{"start":1300,"end":1600,"error":"counter_changed","rows":[]},{"start":1600,"end":1900,"rows":[]}]}}`), 0600))
	for _, query := range []string{"start_timestamp=abc&end_timestamp=1600", "start_timestamp=1000", "end_timestamp=1600", "start_timestamp=1600&end_timestamp=1000", "start_timestamp=1000&end_timestamp=1000", "start_timestamp=1000&end_timestamp=9999999"} {
		response := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(response)
		c.Set("id", 1)
		c.Set("role", common.RoleRootUser)
		c.Request = httptest.NewRequest(http.MethodGet, "/?"+query, nil)
		GetChannelUsageTotals(c)
		assert.Contains(t, response.Body.String(), `"success":false`)
	}
	response := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(response)
	c.Set("id", 1)
	c.Set("role", common.RoleRootUser)
	c.Request = httptest.NewRequest(http.MethodGet, "/?start_timestamp=1000&end_timestamp=1900", nil)
	GetChannelUsageTotals(c)
	assert.Contains(t, response.Body.String(), `"status":"partial"`)
	assert.Contains(t, response.Body.String(), `"samples":2`)
}

func TestChannelUsageTotalsRejectsNonReconcilingBreakdown(t *testing.T) {
	row := channelUsageGroup{Quota: 100, Downstreams: []channelUsageDownstream{{Downstream: "site", Quota: 99}}}
	assert.False(t, addChannelUsageGroup(&channelUsageGroup{}, row, false))
	amount := int64(9007199254740991)
	assert.False(t, addChannelUsageAmount(&amount, 1))
}

func TestChannelUsageTotalsTimelineAggregationAndOwnerIsolation(t *testing.T) {
	setupOverviewTestDB(t)
	path := filepath.Join(t.TempDir(), "snapshot.json")
	t.Setenv("DOWNSTREAM_USAGE_SNAPSHOT", path)
	require.NoError(t, os.WriteFile(path, []byte(`{"channel_totals":{"updated_at":7800,"rows":[{"user_id":1,"source":"gpt-azure","quota":100},{"user_id":1,"source":"claude-azure","quota":50},{"user_id":2,"source":"gpt-openai","quota":300}],"users":[{"id":1,"username":"alice"},{"id":2,"username":"bob"}],"history":[{"start":3600,"end":3900,"rows":[{"user_id":1,"source":"gpt-azure","quota":10},{"user_id":2,"source":"gpt-openai","quota":100}]},{"start":3900,"end":4200,"rows":[{"user_id":1,"source":"gpt-azure","quota":25},{"user_id":1,"source":"claude-azure","quota":15}]},{"start":4200,"end":4500,"error":"counter_changed","rows":[{"user_id":1,"source":"gpt-azure","quota":999}]},{"start":7200,"end":7500,"rows":[{"user_id":1,"source":"claude-azure","quota":35},{"user_id":2,"source":"gpt-azure","quota":40}]}]}}`), 0600))

	type timelineResp struct {
		Success bool `json:"success"`
		Data    struct {
			Timeline []channelUsageTimelinePoint `json:"timeline"`
		} `json:"data"`
	}

	// Non-root supplier sees only own channel sources, aggregated by hour, excluding error intervals.
	adminRec := httptest.NewRecorder()
	adminCtx, _ := gin.CreateTestContext(adminRec)
	adminCtx.Set("id", 1)
	adminCtx.Set("role", common.RoleAdminUser)
	adminCtx.Request = httptest.NewRequest(http.MethodGet, "/api/data/channel-totals", nil)
	GetChannelUsageTotals(adminCtx)
	var adminBody timelineResp
	require.NoError(t, common.Unmarshal(adminRec.Body.Bytes(), &adminBody))
	require.True(t, adminBody.Success, adminRec.Body.String())
	assert.Equal(t, []channelUsageTimelinePoint{
		{CreatedAt: 3600, Source: "claude-azure", Quota: 15},
		{CreatedAt: 3600, Source: "gpt-azure", Quota: 35},
		{CreatedAt: 7200, Source: "claude-azure", Quota: 35},
	}, adminBody.Data.Timeline)
	assert.NotContains(t, adminRec.Body.String(), "gpt-openai")

	// Root sees all owners combined by hour and channel source.
	rootRec := httptest.NewRecorder()
	rootCtx, _ := gin.CreateTestContext(rootRec)
	rootCtx.Set("id", 1)
	rootCtx.Set("role", common.RoleRootUser)
	rootCtx.Request = httptest.NewRequest(http.MethodGet, "/api/data/channel-totals", nil)
	GetChannelUsageTotals(rootCtx)
	var rootBody timelineResp
	require.NoError(t, common.Unmarshal(rootRec.Body.Bytes(), &rootBody))
	require.True(t, rootBody.Success, rootRec.Body.String())
	assert.Equal(t, []channelUsageTimelinePoint{
		{CreatedAt: 3600, Source: "claude-azure", Quota: 15},
		{CreatedAt: 3600, Source: "gpt-azure", Quota: 35},
		{CreatedAt: 3600, Source: "gpt-openai", Quota: 100},
		{CreatedAt: 7200, Source: "claude-azure", Quota: 35},
		{CreatedAt: 7200, Source: "gpt-azure", Quota: 40},
	}, rootBody.Data.Timeline)

	// Time-filtered query restricts timeline to the selected range.
	rangeRec := httptest.NewRecorder()
	rangeCtx, _ := gin.CreateTestContext(rangeRec)
	rangeCtx.Set("id", 1)
	rangeCtx.Set("role", common.RoleAdminUser)
	rangeCtx.Request = httptest.NewRequest(http.MethodGet, "/api/data/channel-totals?start_timestamp=3600&end_timestamp=4200", nil)
	GetChannelUsageTotals(rangeCtx)
	var rangeBody timelineResp
	require.NoError(t, common.Unmarshal(rangeRec.Body.Bytes(), &rangeBody))
	require.True(t, rangeBody.Success, rangeRec.Body.String())
	assert.Equal(t, []channelUsageTimelinePoint{
		{CreatedAt: 3600, Source: "claude-azure", Quota: 15},
		{CreatedAt: 3600, Source: "gpt-azure", Quota: 35},
	}, rangeBody.Data.Timeline)
}

func TestChannelUsageTotalsLedgerAndOverviewEndToEnd(t *testing.T) {
	db := setupOverviewTestDB(t)
	require.NoError(t, db.AutoMigrate(
		&model.DispatchMapping{},
		&model.DispatchHistory{},
		&model.DispatchMeta{},
		&model.DispatchChannelSyncLog{},
		&model.DispatchUsageTotal{},
		&model.DispatchUsageHourly{},
	))

	require.NoError(t, db.Create(&model.User{Id: 1, Username: "alice", DisplayName: "Alice", Role: common.RoleAdminUser, AffCode: "ALICE1"}).Error)
	require.NoError(t, db.Create(&model.User{Id: 2, Username: "bob", DisplayName: "Bob", Role: common.RoleAdminUser, AffCode: "BOB2"}).Error)
	require.NoError(t, db.Create(&model.User{Id: 4, Username: "carol", DisplayName: "Carol", Role: common.RoleAdminUser, ParentId: 1, AffCode: "CAROL4"}).Error)

	now := time.Now().Unix()
	baseHour := now - now%3600
	prevHour := baseHour - 3600
	oldHour := baseHour - 3*3600

	// Seed active channels with cumulative used_quota across mappings, history, and unattributed remainder.
	require.NoError(t, db.Create(&model.Channel{Id: 101, Name: "alice-vertex", Type: 41, UsedQuota: 1000, CreatorId: 1}).Error)
	require.NoError(t, db.Create(&model.Channel{Id: 102, Name: "carol-vertex", Type: 41, UsedQuota: 500, CreatorId: 4}).Error)
	require.NoError(t, db.Create(&model.Channel{Id: 103, Name: "bob-openai", Type: 1, UsedQuota: 2000, CreatorId: 2}).Error)

	q700, q200, q500, q2000 := int64(700), int64(200), int64(500), int64(2000)
	rid1, rid2, rid3, rid4 := 11, 12, 13, 14
	require.NoError(t, db.Create(&model.DispatchMapping{ChannelId: 101, Downstream: "noah", DownstreamGroup: "g1", Status: "ok", RemoteChannelId: &rid1, UsedQuota: &q700}).Error)
	require.NoError(t, db.Create(&model.DispatchHistory{ChannelId: 101, Downstream: "shangliu", DownstreamGroup: "g1", Status: "dead", RemoteChannelId: rid2, UsedQuota: &q200}).Error)
	// Channel 101 has 1000 - (700 + 200) = 100 unattributed remainder.
	require.NoError(t, db.Create(&model.DispatchMapping{ChannelId: 102, Downstream: "noah", DownstreamGroup: "g1", Status: "ok", RemoteChannelId: &rid3, UsedQuota: &q500}).Error)
	require.NoError(t, db.Create(&model.DispatchMapping{ChannelId: 103, Downstream: "private-ds", DownstreamGroup: "g2", Status: "ok", RemoteChannelId: &rid4, UsedQuota: &q2000}).Error)

	// Legacy snapshot includes one retained deleted channel (ID 999 for alice, quota 300)
	// plus historical interval in oldHour (before any sync logs exist).
	snapRaw, err := common.Marshal(map[string]any{
		"updated_at": oldHour + 300,
		"channels": map[string]any{
			"999": map[string]any{
				"user_id":     1,
				"source":      "gemini-google-vertex",
				"quota":       300,
				"retained":    true,
				"downstreams": map[string]int64{"shangliu": 300},
			},
		},
		"history": []map[string]any{
			{
				"start": oldHour,
				"end":   oldHour + 300,
				"error": "",
				"rows": []map[string]any{
					{
						"user_id": 1,
						"source":  "gemini-google-vertex",
						"quota":   120,
						"downstreams": []map[string]any{
							{"downstream": "noah", "quota": 120},
						},
					},
				},
			},
		},
	})
	require.NoError(t, err)
	require.NoError(t, model.SaveDispatchSnapshot(model.DispatchSnapshotChannelTotals, string(snapRaw), oldHour+300))

	// Existing sync logs in prevHour (including logs that would have fallen in a sampling_gap).
	require.NoError(t, model.CreateDispatchChannelSyncLogsBatch([]model.DispatchChannelSyncLog{
		{
			SyncedAt:        prevHour + 120,
			ChannelId:       101,
			Downstream:      "noah",
			RemoteChannelId: 11,
			Status:          model.DispatchSyncStatusSuccess,
			Event:           model.DispatchChannelEventQuotaChanged,
			DeltaQuota:      250,
		},
		{
			SyncedAt:        prevHour + 1800,
			ChannelId:       102,
			Downstream:      "noah",
			RemoteChannelId: 13,
			Status:          model.DispatchSyncStatusSuccess,
			Event:           model.DispatchChannelEventQuotaChanged,
			DeltaQuota:      150,
		},
		{
			SyncedAt:        prevHour + 2400,
			ChannelId:       103,
			Downstream:      "private-ds",
			RemoteChannelId: 14,
			Status:          model.DispatchSyncStatusSuccess,
			Event:           model.DispatchChannelEventQuotaChanged,
			DeltaQuota:      400,
		},
	}))

	// Initialize ledger twice to prove idempotency.
	require.NoError(t, model.EnsureDispatchUsageLedgerInitialized(false))
	require.NoError(t, model.EnsureDispatchUsageLedgerInitialized(false))
	require.True(t, model.IsDispatchUsageLedgerReady())

	// Simulate fresh sync deltas arriving inside the last 5 minutes (recent window).
	recentTs := now - 60
	require.NoError(t, model.CreateDispatchChannelSyncLogsBatch([]model.DispatchChannelSyncLog{
		{
			SyncedAt:        recentTs,
			ChannelId:       101,
			CreatorId:       1,
			ChannelSource:   "gemini-google-vertex",
			Downstream:      "noah",
			RemoteChannelId: 11,
			Status:          model.DispatchSyncStatusSuccess,
			Event:           model.DispatchChannelEventQuotaChanged,
			DeltaQuota:      80,
		},
		{
			SyncedAt:        recentTs,
			ChannelId:       102,
			CreatorId:       4,
			ChannelSource:   "gemini-google-vertex",
			Downstream:      "noah",
			RemoteChannelId: 13,
			Status:          model.DispatchSyncStatusSuccess,
			Event:           model.DispatchChannelEventQuotaChanged,
			DeltaQuota:      45,
		},
	}))
	require.NoError(t, model.RecordDispatchUsageLedgerDeltas([]model.DispatchUsageLedgerDelta{
		{SyncedAt: recentTs, UserId: 1, Source: "gemini-google-vertex", Downstream: "noah", DeltaQuota: 80},
		{SyncedAt: recentTs, UserId: 4, Source: "gemini-google-vertex", Downstream: "noah", DeltaQuota: 45},
	}))

	type totalsResp struct {
		Success bool `json:"success"`
		Data    struct {
			Sources     []channelUsageGroup         `json:"sources"`
			Users       []channelUsageGroup         `json:"users"`
			Timeline    []channelUsageTimelinePoint `json:"timeline"`
			Metric      string                      `json:"metric"`
			WindowStart int64                       `json:"window_start"`
			WindowEnd   int64                       `json:"window_end"`
			Error       string                      `json:"error"`
			RecentError string                      `json:"recent_error"`
			Range       channelUsageRange           `json:"range"`
		} `json:"data"`
	}

	// 1. Root all-time query: cumulative = 1000+300+80 (alice) + 500+45 (carol) + 2000 (bob) = 3925; recent = 125.
	rootRec := httptest.NewRecorder()
	rootCtx, _ := gin.CreateTestContext(rootRec)
	rootCtx.Set("id", 1)
	rootCtx.Set("role", common.RoleRootUser)
	rootCtx.Request = httptest.NewRequest(http.MethodGet, "/api/data/channel-totals", nil)
	GetChannelUsageTotals(rootCtx)
	var rootBody totalsResp
	require.NoError(t, common.Unmarshal(rootRec.Body.Bytes(), &rootBody))
	require.True(t, rootBody.Success, rootRec.Body.String())
	assert.Equal(t, "channel_sync_delta", rootBody.Data.Metric)
	assert.Equal(t, int64(300), rootBody.Data.WindowEnd-rootBody.Data.WindowStart)
	assert.Empty(t, rootBody.Data.Error)
	assert.Empty(t, rootBody.Data.RecentError)

	var totalQuota, totalRecent int64
	for _, s := range rootBody.Data.Sources {
		totalQuota += s.Quota
		totalRecent += s.RecentQuota
	}
	assert.Equal(t, int64(3925), totalQuota)
	assert.Equal(t, int64(125), totalRecent)

	// 2. Supplier alice (ID 1) sees own + sub-account carol (ID 4), never bob (ID 2) or private-ds.
	// Query hour-aligned range [oldHour, prevHour+3599]: alice=120+250=370, carol=150, total=520.
	aliceRec := httptest.NewRecorder()
	aliceCtx, _ := gin.CreateTestContext(aliceRec)
	aliceCtx.Set("id", 1)
	aliceCtx.Set("role", common.RoleAdminUser)
	aliceCtx.Request = httptest.NewRequest(
		http.MethodGet,
		"/api/data/channel-totals?start_timestamp="+strconv.FormatInt(oldHour, 10)+"&end_timestamp="+strconv.FormatInt(prevHour+3599, 10),
		nil,
	)
	GetChannelUsageTotals(aliceCtx)
	var aliceBody totalsResp
	require.NoError(t, common.Unmarshal(aliceRec.Body.Bytes(), &aliceBody))
	require.True(t, aliceBody.Success, aliceRec.Body.String())
	assert.Equal(t, "complete", aliceBody.Data.Range.Status)
	assert.NotContains(t, aliceRec.Body.String(), "private-ds")
	assert.NotContains(t, aliceRec.Body.String(), `"bob"`)

	aliceUsers := make(map[int]channelUsageGroup)
	for _, u := range aliceBody.Data.Users {
		aliceUsers[u.UserID] = u
	}
	assert.Equal(t, int64(1380), aliceUsers[1].Quota)
	assert.Equal(t, int64(370), aliceUsers[1].PeriodQuota)
	assert.Equal(t, int64(80), aliceUsers[1].RecentQuota)
	assert.Equal(t, int64(545), aliceUsers[4].Quota)
	assert.Equal(t, int64(150), aliceUsers[4].PeriodQuota)
	assert.Equal(t, int64(45), aliceUsers[4].RecentQuota)

	// 3. Sub-hour non-aligned query [prevHour+1000, prevHour+2000]: only carol's 150 at prevHour+1800 matches.
	subHourRec := httptest.NewRecorder()
	subHourCtx, _ := gin.CreateTestContext(subHourRec)
	subHourCtx.Set("id", 1)
	subHourCtx.Set("role", common.RoleAdminUser)
	subHourCtx.Request = httptest.NewRequest(
		http.MethodGet,
		"/api/data/channel-totals?start_timestamp="+strconv.FormatInt(prevHour+1000, 10)+"&end_timestamp="+strconv.FormatInt(prevHour+2000, 10),
		nil,
	)
	GetChannelUsageTotals(subHourCtx)
	var subHourBody totalsResp
	require.NoError(t, common.Unmarshal(subHourRec.Body.Bytes(), &subHourBody))
	require.True(t, subHourBody.Success, subHourRec.Body.String())
	var subHourTotal int64
	for _, s := range subHourBody.Data.Sources {
		subHourTotal += s.PeriodQuota
	}
	assert.Equal(t, int64(150), subHourTotal)

	// 4. Overview consumption reads the exact same cumulative total and 5-minute recent quota.
	rootOverview := loadOverviewConsumption(true, nil, now)
	assert.True(t, rootOverview.Available)
	assert.True(t, rootOverview.RecentAvailable)
	assert.Equal(t, int64(3925), rootOverview.TotalQuota)
	assert.Equal(t, int64(125), rootOverview.RecentQuota)

	aliceOverview := loadOverviewConsumption(false, []int{1, 4}, now)
	assert.True(t, aliceOverview.Available)
	assert.True(t, aliceOverview.RecentAvailable)
	assert.Equal(t, int64(1925), aliceOverview.TotalQuota)
	assert.Equal(t, int64(125), aliceOverview.RecentQuota)

	// 5. Force rebuild recomputes dispatch_usage_totals from authoritative tables without wiping hourly buckets.
	require.NoError(t, model.EnsureDispatchUsageLedgerInitialized(true))
	hourlyAfterRebuild, err := model.LoadDispatchUsageHourly(oldHour, prevHour, nil)
	require.NoError(t, err)
	assert.NotEmpty(t, hourlyAfterRebuild)
}

func TestDailyStatementsCalendarAndOwnerIsolation(t *testing.T) {
	db := setupOverviewTestDB(t)
	require.NoError(t, db.AutoMigrate(
		&model.DispatchMeta{},
		&model.DispatchUsageTotal{},
		&model.DispatchUsageHourly{},
		&model.DispatchDailyStatementRun{},
		&model.DispatchDailyStatement{},
	))

	require.NoError(t, db.Create(&model.User{Id: 1, Username: "alice", DisplayName: "Alice", Role: common.RoleAdminUser, AffCode: "ALICE1"}).Error)
	require.NoError(t, db.Create(&model.User{Id: 2, Username: "bob", DisplayName: "Bob", Role: common.RoleAdminUser, AffCode: "BOB2"}).Error)
	require.NoError(t, db.Create(&model.User{Id: 4, Username: "carol", DisplayName: "Carol", Role: common.RoleAdminUser, ParentId: 1, AffCode: "CAROL4"}).Error)

	now := time.Now().Unix()
	todayStr := model.DailyStatementDateForUnix(now)
	monthStr := model.DailyStatementMonthForUnix(now)
	todayStart, _, err := model.DailyStatementDayBounds(todayStr)
	require.NoError(t, err)

	// Pick a settled day strictly before today inside the same month when possible;
	// on the 1st of the month, test the previous month for settled days too.
	settledDate := model.DailyStatementDateForUnix(todayStart - 86400)
	settledStart, _, err := model.DailyStatementDayBounds(settledDate)
	require.NoError(t, err)

	require.NoError(t, model.RecordDispatchUsageLedgerDeltas([]model.DispatchUsageLedgerDelta{
		{SyncedAt: settledStart + 3600, UserId: 1, Source: "gemini-google-vertex", Downstream: "noah", DeltaQuota: 500},
		{SyncedAt: settledStart + 7200, UserId: 4, Source: "gemini-google-vertex", Downstream: "shangliu", DeltaQuota: 300},
		{SyncedAt: settledStart + 7200, UserId: 2, Source: "gpt-openai", Downstream: "private-ds", DeltaQuota: 900},
		{SyncedAt: todayStart + 1800, UserId: 4, Source: "gemini-google-vertex", Downstream: "noah", DeltaQuota: 120},
	}))
	require.NoError(t, model.SettleDailyStatementForDate(settledDate, todayStart+600, false))

	type stmtResp struct {
		Success bool `json:"success"`
		Data    struct {
			Month   string                `json:"month"`
			Summary dailyStatementSummary `json:"summary"`
			Days    []dailyStatementDay   `json:"days"`
		} `json:"data"`
	}

	settledMonth := settledDate[:7]

	// 1. Root sees all accounts for settledDate's month and can filter to user 4.
	rootRec := httptest.NewRecorder()
	rootCtx, _ := gin.CreateTestContext(rootRec)
	rootCtx.Set("id", 1)
	rootCtx.Set("role", common.RoleRootUser)
	rootCtx.Request = httptest.NewRequest(http.MethodGet, "/api/data/daily-statements?month="+settledMonth, nil)
	GetDailyStatements(rootCtx)
	var rootBody stmtResp
	require.NoError(t, common.Unmarshal(rootRec.Body.Bytes(), &rootBody))
	require.True(t, rootBody.Success, rootRec.Body.String())

	var settledDayRow *dailyStatementDay
	for i := range rootBody.Data.Days {
		if rootBody.Data.Days[i].Date == settledDate {
			settledDayRow = &rootBody.Data.Days[i]
			break
		}
	}
	require.NotNil(t, settledDayRow)
	assert.Equal(t, "settled", settledDayRow.Status)
	assert.Equal(t, int64(1700), settledDayRow.Quota)

	// 2. Supplier alice (ID 1) sees own + sub-account carol (ID 4), never bob (ID 2) or private-ds.
	aliceRec := httptest.NewRecorder()
	aliceCtx, _ := gin.CreateTestContext(aliceRec)
	aliceCtx.Set("id", 1)
	aliceCtx.Set("role", common.RoleAdminUser)
	aliceCtx.Request = httptest.NewRequest(http.MethodGet, "/api/data/daily-statements?month="+settledMonth, nil)
	GetDailyStatements(aliceCtx)
	var aliceBody stmtResp
	require.NoError(t, common.Unmarshal(aliceRec.Body.Bytes(), &aliceBody))
	require.True(t, aliceBody.Success)
	assert.NotContains(t, aliceRec.Body.String(), "private-ds")
	assert.NotContains(t, aliceRec.Body.String(), `"bob"`)
	for _, d := range aliceBody.Data.Days {
		if d.Date == settledDate {
			assert.Equal(t, int64(800), d.Quota)
		}
	}

	// 3. Supplier alice can filter to her sub-account carol (ID 4), and gets 403 for bob (ID 2).
	carolFilterRec := httptest.NewRecorder()
	carolFilterCtx, _ := gin.CreateTestContext(carolFilterRec)
	carolFilterCtx.Set("id", 1)
	carolFilterCtx.Set("role", common.RoleAdminUser)
	carolFilterCtx.Request = httptest.NewRequest(http.MethodGet, "/api/data/daily-statements?month="+monthStr+"&user_id=4", nil)
	GetDailyStatements(carolFilterCtx)
	var carolBody stmtResp
	require.NoError(t, common.Unmarshal(carolFilterRec.Body.Bytes(), &carolBody))
	require.True(t, carolBody.Success)
	for _, d := range carolBody.Data.Days {
		if d.Date == todayStr {
			assert.Equal(t, "live", d.Status)
			assert.Equal(t, int64(120), d.Quota)
		}
	}

	forbiddenRec := httptest.NewRecorder()
	forbiddenCtx, _ := gin.CreateTestContext(forbiddenRec)
	forbiddenCtx.Set("id", 1)
	forbiddenCtx.Set("role", common.RoleAdminUser)
	forbiddenCtx.Request = httptest.NewRequest(http.MethodGet, "/api/data/daily-statements?month="+monthStr+"&user_id=2", nil)
	GetDailyStatements(forbiddenCtx)
	assert.Equal(t, http.StatusForbidden, forbiddenRec.Code)
}

func TestDailyStatementsAllTimeFromAccountStartAndExtendedTotalsRange(t *testing.T) {
	db := setupOverviewTestDB(t)
	require.NoError(t, db.AutoMigrate(
		&model.DispatchMapping{},
		&model.DispatchHistory{},
		&model.DispatchMeta{},
		&model.DispatchChannelSyncLog{},
		&model.DispatchUsageTotal{},
		&model.DispatchUsageHourly{},
		&model.DispatchDailyStatementRun{},
		&model.DispatchDailyStatement{},
	))

	now := time.Now().Unix()
	todayStr := model.DailyStatementDateForUnix(now)
	todayStart, _, err := model.DailyStatementDayBounds(todayStr)
	require.NoError(t, err)

	// Place usage 45 days ago (strictly across a month boundary and > 30 days ago) and 5 days ago.
	oldDate := model.DailyStatementDateForUnix(todayStart - 45*86400)
	oldStart, _, err := model.DailyStatementDayBounds(oldDate)
	require.NoError(t, err)
	midDate := model.DailyStatementDateForUnix(todayStart - 5*86400)
	midStart, _, err := model.DailyStatementDayBounds(midDate)
	require.NoError(t, err)
	aliceCreated := oldStart - 2*86400
	aliceCreatedDate := model.DailyStatementDateForUnix(aliceCreated)

	require.NoError(t, db.Create(&model.User{
		Id:          1,
		Username:    "alice",
		DisplayName: "Alice",
		Role:        common.RoleAdminUser,
		AffCode:     "ALICE_ALL",
		CreatedAt:   aliceCreated,
	}).Error)
	require.NoError(t, db.Create(&model.User{
		Id:          2,
		Username:    "bob",
		DisplayName: "Bob",
		Role:        common.RoleAdminUser,
		AffCode:     "BOB_ALL",
		CreatedAt:   midStart,
	}).Error)

	require.NoError(t, model.EnsureDispatchUsageLedgerInitialized(false))
	require.NoError(t, model.RecordDispatchUsageLedgerDeltas([]model.DispatchUsageLedgerDelta{
		{SyncedAt: oldStart + 3600, UserId: 1, Source: "gpt-openai", Downstream: "noah", DeltaQuota: 1000},
		{SyncedAt: midStart + 7200, UserId: 1, Source: "claude-azure", Downstream: "noah", DeltaQuota: 2500},
		{SyncedAt: midStart + 7200, UserId: 2, Source: "gpt-openai", Downstream: "shangliu", DeltaQuota: 900},
		{SyncedAt: todayStart + 1800, UserId: 1, Source: "gpt-openai", Downstream: "noah", DeltaQuota: 300},
	}))
	require.NoError(t, model.SettleDailyStatementForDate(oldDate, todayStart+600, false))
	require.NoError(t, model.SettleDailyStatementForDate(midDate, todayStart+600, false))

	// 1. Default GetDailyStatements (no month param) returns all-time usage from account start across months.
	rec := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(rec)
	ctx.Set("id", 1)
	ctx.Set("role", common.RoleAdminUser)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/api/data/daily-statements", nil)
	GetDailyStatements(ctx)

	var stmtBody struct {
		Success bool `json:"success"`
		Data    struct {
			Scope            string                `json:"scope"`
			Month            string                `json:"month"`
			AccountStartDate string                `json:"account_start_date"`
			PeriodStart      string                `json:"period_start"`
			PeriodEnd        string                `json:"period_end"`
			Summary          dailyStatementSummary `json:"summary"`
			Days             []dailyStatementDay   `json:"days"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &stmtBody))
	require.True(t, stmtBody.Success, rec.Body.String())
	assert.Equal(t, "all", stmtBody.Data.Scope)
	assert.Empty(t, stmtBody.Data.Month)
	assert.Equal(t, aliceCreatedDate, stmtBody.Data.AccountStartDate)
	assert.Equal(t, aliceCreatedDate, stmtBody.Data.PeriodStart)
	assert.Equal(t, todayStr, stmtBody.Data.PeriodEnd)
	assert.Equal(t, int64(3800), stmtBody.Data.Summary.TotalQuota)
	assert.Equal(t, int64(3800), stmtBody.Data.Summary.MonthQuota)
	assert.Equal(t, int64(3500), stmtBody.Data.Summary.SettledQuota)
	assert.Equal(t, int64(300), stmtBody.Data.Summary.LiveQuota)

	foundOld, foundMid, foundToday := false, false, false
	for _, d := range stmtBody.Data.Days {
		if d.Date == oldDate && d.Quota == 1000 {
			foundOld = true
		}
		if d.Date == midDate && d.Quota == 2500 {
			foundMid = true
		}
		if d.Date == todayStr && d.Quota == 300 {
			foundToday = true
		}
	}
	assert.True(t, foundOld, "expected 45-day-old settled day across month boundary")
	assert.True(t, foundMid, "expected 5-day-old settled day")
	assert.True(t, foundToday, "expected live today")

	// 2. GetChannelUsageTotals all-time returns account_start_at and daily_timeline spanning > 30 days.
	totalsRec := httptest.NewRecorder()
	totalsCtx, _ := gin.CreateTestContext(totalsRec)
	totalsCtx.Set("id", 1)
	totalsCtx.Set("role", common.RoleAdminUser)
	totalsCtx.Request = httptest.NewRequest(http.MethodGet, "/api/data/channel-totals", nil)
	GetChannelUsageTotals(totalsCtx)

	var totalsBody struct {
		Success bool `json:"success"`
		Data    struct {
			AccountStartAt int64                       `json:"account_start_at"`
			DailyTimeline  []channelUsageTimelinePoint `json:"daily_timeline"`
			Sources        []channelUsageGroup         `json:"sources"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(totalsRec.Body.Bytes(), &totalsBody))
	require.True(t, totalsBody.Success, totalsRec.Body.String())
	assert.Equal(t, aliceCreated, totalsBody.Data.AccountStartAt)
	var dailySum int64
	hasOldPoint := false
	for _, pt := range totalsBody.Data.DailyTimeline {
		dailySum += pt.Quota
		if pt.CreatedAt == oldStart && pt.Source == "gpt-openai" && pt.Quota == 1000 {
			hasOldPoint = true
		}
	}
	assert.True(t, hasOldPoint, "expected daily_timeline to include usage older than 30 days")
	assert.Equal(t, int64(3800), dailySum)

	// 3. GetChannelUsageTotals accepts custom ranges > 30 days in ledger mode.
	extRec := httptest.NewRecorder()
	extCtx, _ := gin.CreateTestContext(extRec)
	extCtx.Set("id", 1)
	extCtx.Set("role", common.RoleAdminUser)
	extCtx.Request = httptest.NewRequest(
		http.MethodGet,
		"/api/data/channel-totals?start_timestamp="+strconv.FormatInt(oldStart, 10)+"&end_timestamp="+strconv.FormatInt(todayStart+86399, 10),
		nil,
	)
	GetChannelUsageTotals(extCtx)
	var extBody struct {
		Success bool `json:"success"`
		Data    struct {
			Sources []channelUsageGroup `json:"sources"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(extRec.Body.Bytes(), &extBody))
	require.True(t, extBody.Success, extRec.Body.String())
	var periodSum int64
	for _, s := range extBody.Data.Sources {
		periodSum += s.PeriodQuota
	}
	assert.Equal(t, int64(3800), periodSum)
}

func TestUsageHistoryVisibleSinceCutoff(t *testing.T) {
	db := setupOverviewTestDB(t)
	require.NoError(t, db.AutoMigrate(
		&model.DispatchMeta{},
		&model.DispatchMapping{},
		&model.DispatchHistory{},
		&model.DispatchUsageTotal{},
		&model.DispatchUsageHourly{},
		&model.DispatchChannelSyncLog{},
		&model.DispatchDailyStatementRun{},
		&model.DispatchDailyStatement{},
		&model.AccountSettlement{},
	))

	now := time.Now().Unix()
	todayStr := model.DailyStatementDateForUnix(now)
	yesterdayStr := model.DailyStatementDateForUnix(now - 86400)
	monthStr := model.DailyStatementMonthForUnix(now)
	todayStart, todayEnd, err := model.DailyStatementDayBounds(todayStr)
	require.NoError(t, err)
	yesterdayStart, yesterdayEnd, err := model.DailyStatementDayBounds(yesterdayStr)
	require.NoError(t, err)

	require.NoError(t, model.DB.Create(&model.User{
		Id:          1,
		Username:    "supplier",
		DisplayName: "Supplier",
		Role:        common.RoleAdminUser,
		CreatedAt:   yesterdayStart - 86400,
	}).Error)
	require.NoError(t, model.DB.Create(&model.Channel{
		Id:        101,
		Name:      "ch-101",
		Type:      1,
		CreatorId: 1,
		UsedQuota: 1500,
	}).Error)
	require.NoError(t, model.EnsureDispatchUsageLedgerInitialized(false))

	// Record dirty pre-cutoff (yesterday) and clean post-cutoff (today) usage.
	require.NoError(t, model.CreateDispatchChannelSyncLogsBatch([]model.DispatchChannelSyncLog{
		{
			SyncedAt:        yesterdayStart + 3600 + 10,
			ChannelId:       101,
			CreatorId:       1,
			ChannelSource:   "gpt-openai",
			Downstream:      "ds-a",
			RemoteChannelId: 10,
			Status:          model.DispatchSyncStatusSuccess,
			Event:           model.DispatchChannelEventQuotaChanged,
			DeltaQuota:      900,
		},
		{
			SyncedAt:        yesterdayStart + 7200,
			ChannelId:       101,
			CreatorId:       1,
			ChannelSource:   "gpt-openai",
			Downstream:      "ds-a",
			RemoteChannelId: 10,
			Status:          model.DispatchSyncStatusSuccess,
			Event:           model.DispatchChannelEventMarkedDead,
			DeltaQuota:      0,
		},
		{
			SyncedAt:        todayStart + 120,
			ChannelId:       101,
			CreatorId:       1,
			ChannelSource:   "gpt-openai",
			Downstream:      "ds-a",
			RemoteChannelId: 10,
			Status:          model.DispatchSyncStatusSuccess,
			Event:           model.DispatchChannelEventQuotaChanged,
			DeltaQuota:      600,
		},
	}))
	require.NoError(t, model.RecordDispatchUsageLedgerDeltas([]model.DispatchUsageLedgerDelta{
		{SyncedAt: yesterdayStart + 3600, UserId: 1, Source: "gpt-openai", Downstream: "ds-a", DeltaQuota: 900},
		{SyncedAt: todayStart + 120, UserId: 1, Source: "gpt-openai", Downstream: "ds-a", DeltaQuota: 600},
	}))
	require.NoError(t, model.SettleDailyStatementForDate(yesterdayStr, todayStart+600, true))

	// Hide everything strictly before todayStart (00:00:00 UTC+8).
	require.NoError(t, model.SetDispatchMeta(model.DispatchMetaUsageHistoryVisibleSince, strconv.FormatInt(todayStart, 10)))

	// 1. Sync logs query hides pre-cutoff rows and excludes them from summary.
	logs, total, summary, err := model.GetDispatchChannelSyncLogs(model.DispatchChannelSyncLogFilter{
		StartTime: yesterdayStart,
		EndTime:   todayEnd,
		OwnerId:   1,
	}, 0, 50)
	require.NoError(t, err)
	assert.Equal(t, int64(1), total)
	require.Len(t, logs, 1)
	assert.Equal(t, int64(600), summary.TotalDeltaQuota)
	assert.Equal(t, int64(0), summary.DeadCount)

	// 2. Channel usage totals: cumulative total stays intact (1500+900+600=3000),
	//    while timelines & available_from exclude pre-cutoff hours.
	allRec := httptest.NewRecorder()
	allCtx, _ := gin.CreateTestContext(allRec)
	allCtx.Set("id", 1)
	allCtx.Set("role", common.RoleAdminUser)
	allCtx.Request = httptest.NewRequest(http.MethodGet, "/api/data/channel-totals", nil)
	GetChannelUsageTotals(allCtx)

	var allBody struct {
		Success bool `json:"success"`
		Data    struct {
			Users         []channelUsageGroup         `json:"users"`
			Timeline      []channelUsageTimelinePoint `json:"timeline"`
			DailyTimeline []channelUsageTimelinePoint `json:"daily_timeline"`
			Range         channelUsageRange           `json:"range"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(allRec.Body.Bytes(), &allBody))
	require.True(t, allBody.Success, allRec.Body.String())
	require.Len(t, allBody.Data.Users, 1)
	assert.Equal(t, int64(3000), allBody.Data.Users[0].Quota, "cumulative total must remain intact")
	assert.Equal(t, todayStart, allBody.Data.Range.AvailableFrom)
	var timelineSum, dailyTimelineSum int64
	for _, pt := range allBody.Data.Timeline {
		assert.GreaterOrEqual(t, pt.CreatedAt, todayStart)
		timelineSum += pt.Quota
	}
	for _, pt := range allBody.Data.DailyTimeline {
		assert.GreaterOrEqual(t, pt.CreatedAt, todayStart)
		dailyTimelineSum += pt.Quota
	}
	assert.Equal(t, int64(600), timelineSum)
	assert.Equal(t, int64(600), dailyTimelineSum)

	// 3a. Custom period strictly before cutoff is unavailable.
	preRec := httptest.NewRecorder()
	preCtx, _ := gin.CreateTestContext(preRec)
	preCtx.Set("id", 1)
	preCtx.Set("role", common.RoleAdminUser)
	preCtx.Request = httptest.NewRequest(
		http.MethodGet,
		"/api/data/channel-totals?start_timestamp="+strconv.FormatInt(yesterdayStart, 10)+"&end_timestamp="+strconv.FormatInt(yesterdayEnd, 10),
		nil,
	)
	GetChannelUsageTotals(preCtx)
	var preBody struct {
		Success bool `json:"success"`
		Data    struct {
			Sources []channelUsageGroup `json:"sources"`
			Range   channelUsageRange   `json:"range"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(preRec.Body.Bytes(), &preBody))
	require.True(t, preBody.Success)
	assert.Equal(t, "unavailable", preBody.Data.Range.Status)
	for _, s := range preBody.Data.Sources {
		assert.Equal(t, int64(0), s.PeriodQuota)
	}

	// 3b. Custom period spanning across cutoff returns only post-cutoff usage.
	spanRec := httptest.NewRecorder()
	spanCtx, _ := gin.CreateTestContext(spanRec)
	spanCtx.Set("id", 1)
	spanCtx.Set("role", common.RoleAdminUser)
	spanCtx.Request = httptest.NewRequest(
		http.MethodGet,
		"/api/data/channel-totals?start_timestamp="+strconv.FormatInt(yesterdayStart, 10)+"&end_timestamp="+strconv.FormatInt(todayEnd, 10),
		nil,
	)
	GetChannelUsageTotals(spanCtx)
	var spanBody struct {
		Success bool `json:"success"`
		Data    struct {
			Sources []channelUsageGroup `json:"sources"`
			Range   channelUsageRange   `json:"range"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(spanRec.Body.Bytes(), &spanBody))
	require.True(t, spanBody.Success)
	assert.Equal(t, "partial", spanBody.Data.Range.Status)
	assert.Equal(t, todayStart, spanBody.Data.Range.ActualStart)
	var spanSum int64
	for _, s := range spanBody.Data.Sources {
		spanSum += s.PeriodQuota
	}
	assert.Equal(t, int64(600), spanSum)

	// 4a. Daily statements (all-time) starts at todayStr and excludes yesterday.
	stmtRec := httptest.NewRecorder()
	stmtCtx, _ := gin.CreateTestContext(stmtRec)
	stmtCtx.Set("id", 1)
	stmtCtx.Set("role", common.RoleAdminUser)
	stmtCtx.Request = httptest.NewRequest(http.MethodGet, "/api/data/daily-statements?scope=all", nil)
	GetDailyStatements(stmtCtx)
	var stmtBody struct {
		Success bool `json:"success"`
		Data    struct {
			PeriodStart   string                `json:"period_start"`
			AvailableFrom string                `json:"available_from"`
			Summary       dailyStatementSummary `json:"summary"`
			Days          []dailyStatementDay   `json:"days"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(stmtRec.Body.Bytes(), &stmtBody))
	require.True(t, stmtBody.Success, stmtRec.Body.String())
	assert.Equal(t, todayStr, stmtBody.Data.PeriodStart)
	assert.Equal(t, todayStr, stmtBody.Data.AvailableFrom)
	assert.Equal(t, int64(600), stmtBody.Data.Summary.TotalQuota)
	assert.Equal(t, 0, stmtBody.Data.Summary.SettledDays)
	require.Len(t, stmtBody.Data.Days, 1)
	assert.Equal(t, todayStr, stmtBody.Data.Days[0].Date)

	// 4b. Daily statements (month view) marks yesterday as unrecorded (not pending/settled) and excludes its quota.
	monthRec := httptest.NewRecorder()
	monthCtx, _ := gin.CreateTestContext(monthRec)
	monthCtx.Set("id", 1)
	monthCtx.Set("role", common.RoleAdminUser)
	monthCtx.Request = httptest.NewRequest(http.MethodGet, "/api/data/daily-statements?scope=month&month="+monthStr, nil)
	GetDailyStatements(monthCtx)
	var monthBody struct {
		Success bool `json:"success"`
		Data    struct {
			Summary dailyStatementSummary `json:"summary"`
			Days    []dailyStatementDay   `json:"days"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(monthRec.Body.Bytes(), &monthBody))
	require.True(t, monthBody.Success, monthRec.Body.String())
	assert.Equal(t, int64(600), monthBody.Data.Summary.MonthQuota)
	for _, d := range monthBody.Data.Days {
		if d.Date == yesterdayStr {
			assert.Equal(t, "unrecorded", d.Status)
			assert.Equal(t, int64(0), d.Quota)
		}
	}
}

func TestChannelUsageTotalsReconciliationFiltersAndRollup(t *testing.T) {
	db := setupOverviewTestDB(t)
	require.NoError(t, db.AutoMigrate(
		&model.AccountSettlement{},
		&model.DispatchMapping{},
		&model.DispatchHistory{},
		&model.DispatchMeta{},
		&model.DispatchChannelSyncLog{},
		&model.DispatchUsageTotal{},
		&model.DispatchUsageHourly{},
	))

	// Top-level supplier ws (id=6) with sub-accounts ws-charity (id=34), ws-wizard (id=69),
	// and independent supplier pdx (id=39) with sub-account alan (id=51).
	require.NoError(t, db.Create(&model.User{Id: 6, Username: "ws", DisplayName: "WS", Role: common.RoleAdminUser, AffCode: "WS6"}).Error)
	require.NoError(t, db.Create(&model.User{Id: 34, Username: "ws-charity", DisplayName: "WS Charity", Role: common.RoleAdminUser, ParentId: 6, AffCode: "WS34"}).Error)
	require.NoError(t, db.Create(&model.User{Id: 69, Username: "ws-wizard", DisplayName: "WS Wizard", Role: common.RoleAdminUser, ParentId: 6, AffCode: "WS69"}).Error)
	require.NoError(t, db.Create(&model.User{Id: 39, Username: "pdx", DisplayName: "PDX", Role: common.RoleAdminUser, AffCode: "PDX39"}).Error)
	require.NoError(t, db.Create(&model.User{Id: 51, Username: "alan", DisplayName: "Alan", Role: common.RoleAdminUser, ParentId: 39, AffCode: "AL51"}).Error)

	earlyTs := int64(1794000000)
	cutoffTs := int64(1796800000)
	afterTs := int64(1797200000)
	lateTs := int64(1797700000)

	// Historical pre-cutoff channels on ws: Bedrock + early Azure.
	require.NoError(t, db.Create(&model.Channel{Id: 1, Name: "ws-bedrock-old", Type: 33, UsedQuota: 35000, CreatorId: 6, CreatedTime: earlyTs}).Error)
	require.NoError(t, db.Create(&model.Channel{Id: 2, Name: "ws-azure-old", Type: 3, UsedQuota: 8000, CreatorId: 6, CreatedTime: earlyTs}).Error)
	// Post-cutoff channels on ws sub-accounts: Azure, Vertex, and excluded Gemini (type 24).
	require.NoError(t, db.Create(&model.Channel{Id: 3, Name: "ws-charity-azure", Type: 3, UsedQuota: 14000, CreatorId: 34, CreatedTime: afterTs}).Error)
	require.NoError(t, db.Create(&model.Channel{Id: 4, Name: "ws-wizard-vertex", Type: 41, UsedQuota: 3600, CreatorId: 69, CreatedTime: afterTs}).Error)
	require.NoError(t, db.Create(&model.Channel{Id: 5, Name: "ws-gemini-excluded", Type: 24, UsedQuota: 2900, CreatorId: 6, CreatedTime: afterTs}).Error)
	// Post-cutoff channels on pdx + sub-account, plus one created strictly after end bound.
	require.NoError(t, db.Create(&model.Channel{Id: 6, Name: "pdx-vertex", Type: 41, UsedQuota: 100, CreatorId: 39, CreatedTime: afterTs}).Error)
	require.NoError(t, db.Create(&model.Channel{Id: 7, Name: "alan-vertex", Type: 41, UsedQuota: 36000, CreatorId: 51, CreatedTime: afterTs}).Error)
	require.NoError(t, db.Create(&model.Channel{Id: 8, Name: "alan-vertex-late", Type: 41, UsedQuota: 500, CreatorId: 51, CreatedTime: lateTs}).Error)

	require.NoError(t, model.EnsureDispatchUsageLedgerInitialized(false))

	type totalsResp struct {
		Success bool `json:"success"`
		Data    struct {
			Sources             []channelUsageGroup         `json:"sources"`
			Users               []channelUsageGroup         `json:"users"`
			AccountSources      []channelAccountSourceGroup `json:"account_sources"`
			AvailableSources    []string                    `json:"available_sources"`
			ActiveSources       []string                    `json:"active_sources"`
			ChannelCreatedRange channelCreatedRange         `json:"channel_created_range"`
		} `json:"data"`
	}

	callTotals := func(userID, role int, rawQuery string) totalsResp {
		rec := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(rec)
		ctx.Set("id", userID)
		ctx.Set("role", role)
		target := "/api/data/channel-totals"
		if rawQuery != "" {
			target += "?" + rawQuery
		}
		ctx.Request = httptest.NewRequest(http.MethodGet, target, nil)
		GetChannelUsageTotals(ctx)
		var out totalsResp
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &out), rec.Body.String())
		return out
	}

	// 1. Default root view rolls up parent + sub-accounts per source and exposes all available_sources.
	allResp := callTotals(1, common.RoleRootUser, "")
	require.True(t, allResp.Success)
	assert.Equal(t, []string{"claude-aws-bedrock", "gemini-google", "gemini-google-vertex", "gpt-azure"}, allResp.Data.AvailableSources)
	assert.False(t, allResp.Data.ChannelCreatedRange.Active)

	findAcctSrc := func(rows []channelAccountSourceGroup, uid int, src string) *channelAccountSourceGroup {
		for i := range rows {
			if rows[i].UserID == uid && rows[i].Source == src {
				return &rows[i]
			}
		}
		return nil
	}

	pdxVertexAll := findAcctSrc(allResp.Data.AccountSources, 39, "gemini-google-vertex")
	require.NotNil(t, pdxVertexAll)
	assert.Equal(t, "pdx", pdxVertexAll.Username)
	assert.Equal(t, int64(36600), pdxVertexAll.Quota)
	assert.Equal(t, int64(3), pdxVertexAll.ChannelCount)
	assert.Equal(t, 1, pdxVertexAll.SubAccountCount)
	require.Len(t, pdxVertexAll.Members, 2)

	wsAzureAll := findAcctSrc(allResp.Data.AccountSources, 6, "gpt-azure")
	require.NotNil(t, wsAzureAll)
	assert.Equal(t, int64(22000), wsAzureAll.Quota)
	assert.Equal(t, int64(2), wsAzureAll.ChannelCount)
	assert.Equal(t, 1, wsAzureAll.SubAccountCount)

	// 2. Source filter alone narrows totals while preserving full available_sources.
	srcResp := callTotals(1, common.RoleRootUser, "sources=gemini-google-vertex,gpt-azure")
	require.True(t, srcResp.Success)
	assert.Equal(t, []string{"claude-aws-bedrock", "gemini-google", "gemini-google-vertex", "gpt-azure"}, srcResp.Data.AvailableSources)
	assert.Equal(t, []string{"gemini-google-vertex", "gpt-azure"}, srcResp.Data.ActiveSources)
	assert.Nil(t, findAcctSrc(srcResp.Data.AccountSources, 6, "claude-aws-bedrock"))
	assert.Nil(t, findAcctSrc(srcResp.Data.AccountSources, 6, "gemini-google"))
	require.NotNil(t, findAcctSrc(srcResp.Data.AccountSources, 6, "gpt-azure"))

	// 3. Combined channel_created_start + channel_created_end + sources aligns exactly to the bill scope
	//    without mutating dispatch_usage_totals.
	billQuery := "sources=gemini-google-vertex,gpt-azure&channel_created_start=" +
		strconv.FormatInt(cutoffTs, 10) + "&channel_created_end=" + strconv.FormatInt(afterTs+100, 10)
	billResp := callTotals(1, common.RoleRootUser, billQuery)
	require.True(t, billResp.Success)
	assert.True(t, billResp.Data.ChannelCreatedRange.Active)
	assert.Equal(t, cutoffTs, billResp.Data.ChannelCreatedRange.Start)
	assert.Equal(t, afterTs+100, billResp.Data.ChannelCreatedRange.End)
	assert.Len(t, billResp.Data.AccountSources, 3)

	wsAzureBill := findAcctSrc(billResp.Data.AccountSources, 6, "gpt-azure")
	require.NotNil(t, wsAzureBill)
	assert.Equal(t, "ws", wsAzureBill.Username)
	assert.Equal(t, int64(14000), wsAzureBill.Quota)
	assert.Equal(t, int64(1), wsAzureBill.ChannelCount)

	wsVertexBill := findAcctSrc(billResp.Data.AccountSources, 6, "gemini-google-vertex")
	require.NotNil(t, wsVertexBill)
	assert.Equal(t, "ws", wsVertexBill.Username)
	assert.Equal(t, int64(3600), wsVertexBill.Quota)
	assert.Equal(t, int64(1), wsVertexBill.ChannelCount)

	pdxVertexBill := findAcctSrc(billResp.Data.AccountSources, 39, "gemini-google-vertex")
	require.NotNil(t, pdxVertexBill)
	assert.Equal(t, int64(36100), pdxVertexBill.Quota)
	assert.Equal(t, int64(2), pdxVertexBill.ChannelCount)

	// Verify ledger table was never mutated by reconciliation queries.
	ledgerRows, _, err := model.LoadDispatchUsageTotals([]int{6})
	require.NoError(t, err)
	var wsLedgerSum int64
	for _, r := range ledgerRows {
		wsLedgerSum += r.Quota
	}
	assert.Equal(t, int64(45900), wsLedgerSum)

	// 4. Non-root visibility: supplier rolls up its sub-accounts, while sub-account sees only itself.
	wsView := callTotals(6, common.RoleAdminUser, billQuery)
	require.True(t, wsView.Success)
	assert.Len(t, wsView.Data.AccountSources, 2)
	assert.Nil(t, findAcctSrc(wsView.Data.AccountSources, 39, "gemini-google-vertex"))

	subView := callTotals(34, common.RoleAdminUser, billQuery)
	require.True(t, subView.Success)
	require.Len(t, subView.Data.AccountSources, 1)
	assert.Equal(t, 34, subView.Data.AccountSources[0].UserID)
	assert.Equal(t, "ws-charity", subView.Data.AccountSources[0].Username)
	assert.Equal(t, 0, subView.Data.AccountSources[0].SubAccountCount)

	// 5. Invalid channel creation range is rejected.
	badResp := callTotals(1, common.RoleRootUser, "channel_created_start=2000&channel_created_end=1000")
	assert.False(t, badResp.Success)
}
