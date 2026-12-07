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
	"testing"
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
