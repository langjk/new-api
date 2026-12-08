package controller

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestManualDispatchBindingRequiresRoot(t *testing.T) {
	for _, role := range []int{0, common.RoleCommonUser, common.RoleAdminUser} {
		for _, handler := range []gin.HandlerFunc{
			BindChannelDispatch,
			GetChannelDispatchBindings,
			RepushChannelDispatch,
			GetDispatchRemoteChannel,
			UpdateDispatchRemoteChannel,
		} {
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Set("role", role)
			handler(ctx)
			require.Contains(t, recorder.Body.String(), `"success":false`)
			require.Contains(t, recorder.Body.String(), "Unauthorized, insufficient privileges")
		}
	}
}

func TestManualDispatchDatabase(t *testing.T) {
	oldDB, oldLogDB := model.DB, model.LOG_DB
	oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
	oldMaster, oldPath, oldRedis := common.IsMasterNode, common.SQLitePath, common.RedisEnabled
	oldGroups := ratio_setting.GroupRatio2JSONString()
	t.Cleanup(func() {
		model.DB, model.LOG_DB = oldDB, oldLogDB
		common.SetDatabaseTypes(oldMain, oldLog)
		common.IsMasterNode, common.SQLitePath, common.RedisEnabled = oldMaster, oldPath, oldRedis
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(oldGroups))
	})
	t.Setenv("SQL_DSN", os.Getenv("TEST_CHANNEL_SQL_DSN"))
	t.Setenv("LOG_SQL_DSN", "")
	common.IsMasterNode = false
	common.RedisEnabled = false
	common.SQLitePath = filepath.Join(t.TempDir(), "manual-dispatch.db")
	require.NoError(t, model.InitDB())
	db := model.DB
	model.LOG_DB = db
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	query := "SELECT VERSION()"
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		query = "SELECT sqlite_version()"
	}
	var version string
	require.NoError(t, db.Raw(query).Scan(&version).Error)
	t.Logf("database=%s version=%s", common.MainDatabaseType(), version)
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.Ability{}, &model.DispatchRequest{}, &model.User{}, &model.Log{}, &model.AuditLog{}, &model.CasbinRule{}, &model.AuthzRole{}))
	require.NoError(t, authz.Init(db))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"noahgrape-azure":1}`))
	legacy := model.Channel{Type: 14, Name: "legacy", Key: "private-key", Group: "noahgrape-azure", Models: "claude-test", DispatchInfo: `[{"rid":777}]`, CreatorId: 2}
	require.NoError(t, db.Create(&legacy).Error)
	// Upgrade from the deployed schema twice: preserve legacy channel routing and IDs.
	for range 2 {
		require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.DispatchBindingRequest{}))
	}
	var saved model.Channel
	require.NoError(t, db.First(&saved, legacy.Id).Error)
	require.Equal(t, legacy.Group, saved.Group)
	require.Equal(t, legacy.DispatchInfo, saved.DispatchInfo)
	t.Run("root repush validates target and coalesces queued requests", func(t *testing.T) {
		require.NoError(t, db.Model(&legacy).Update("dispatch_info", `[{"ds":"noahgrape","g":"azure","st":"ok","rid":777}]`).Error)
		for _, tc := range []struct {
			body    string
			success bool
		}{
			{`{"downstream":"noahgrape","downstream_group":"azure"}`, true},
			{`{"downstream":"noahgrape","downstream_group":"azure"}`, true},
			{`{"downstream":"unknown","downstream_group":"azure"}`, false},
			{`{"downstream":"","downstream_group":"azure"}`, false},
		} {
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Set("role", common.RoleRootUser)
			ctx.Set("id", 1)
			ctx.Params = gin.Params{{Key: "id", Value: fmt.Sprint(legacy.Id)}}
			ctx.Request = httptest.NewRequest("POST", "/api/channel/1/repush", strings.NewReader(tc.body))
			ctx.Request.Header.Set("Content-Type", "application/json")
			RepushChannelDispatch(ctx)
			require.Contains(t, recorder.Body.String(), fmt.Sprintf(`"success":%t`, tc.success))
		}
		var requests []model.DispatchRequest
		require.NoError(t, db.Find(&requests).Error)
		require.Len(t, requests, 1)
		require.Equal(t, legacy.Id, requests[0].ChannelId)
		require.Equal(t, 1, requests[0].UserId)
	})
	for _, mode := range []string{"single", "batch"} {
		body := fmt.Sprintf(`{"mode":%q,"channel":{"type":1,"name":"new","key":"test-key","group":"noahgrape-azure","models":"gpt"}}`, mode)
		response := postAddChannel(t, 1, common.RoleRootUser, body)
		require.Contains(t, response.Body.String(), `"success":true`)
	}
	var created []model.Channel
	require.NoError(t, db.Where("name = ?", "new").Find(&created).Error)
	require.Len(t, created, 2)
	for _, ch := range created {
		require.Equal(t, "default", ch.Group)
	}
	clone := model.Channel{Name: "clone", Type: 1, Key: "test-key", Models: "gpt", Group: "noahgrape-azure", DispatchInfo: legacy.DispatchInfo}
	require.NoError(t, clone.Insert())
	require.Equal(t, "default", clone.Group)
	require.Empty(t, clone.DispatchInfo)
	edited := putUpdateChannel(t, 1, common.RoleRootUser, fmt.Sprintf(`{"id":%d,"group":"noahgrape-azure"}`, clone.Id))
	require.Contains(t, edited.Body.String(), `"success":true`)
	var updated model.Channel
	require.NoError(t, db.First(&updated, clone.Id).Error)
	require.Equal(t, "noahgrape-azure", updated.Group)
	request, err := model.RequestDispatchBinding(clone.Id, "noahgrape-azure", 99, 1)
	require.NoError(t, err)
	again, err := model.RequestDispatchBinding(clone.Id, "noahgrape-azure", 99, 1)
	require.NoError(t, err)
	require.Equal(t, request.Id, again.Id)
	_, err = model.RequestDispatchBinding(clone.Id, "noahgrape-azure", 100, 1)
	require.ErrorContains(t, err, "pending")
	require.NoError(t, db.Model(request).Update("status", "failed").Error)
	retried, err := model.RequestDispatchBinding(clone.Id, "noahgrape-azure", 100, 1)
	require.NoError(t, err)
	require.Equal(t, request.Id, retried.Id)
	require.NoError(t, db.AutoMigrate(&model.DispatchBindingRequest{}))
	var count int64
	require.NoError(t, db.Model(&model.DispatchBindingRequest{}).Count(&count).Error)
	require.EqualValues(t, 1, count)
	for _, body := range []string{
		`{"master_group":"noahgrape-azure","remote_channel_id":0}`,
		`{"master_group":"deleted-group","remote_channel_id":99}`,
		`{"master_group":"default","remote_channel_id":99}`,
		`{"master_group":"noahgrape-azure","remote_channel_id":1.5}`,
	} {
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Set("role", common.RoleRootUser)
		ctx.Set("id", 1)
		ctx.Params = gin.Params{{Key: "id", Value: fmt.Sprint(clone.Id)}}
		ctx.Request = httptest.NewRequest("POST", "/api/channel/1/dispatch-bindings", strings.NewReader(body))
		ctx.Request.Header.Set("Content-Type", "application/json")
		BindChannelDispatch(ctx)
		require.Contains(t, recorder.Body.String(), `"success":false`)
	}
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Set("role", common.RoleRootUser)
	ctx.Params = gin.Params{{Key: "id", Value: fmt.Sprint(clone.Id)}}
	ctx.Request = httptest.NewRequest("GET", "/api/channel/1/dispatch-bindings", nil)
	GetChannelDispatchBindings(ctx)
	require.Contains(t, recorder.Body.String(), `"remote_channel_id":100`)
	require.NotContains(t, recorder.Body.String(), "private-key")
	// A fresh binding table also migrates twice and enforces target uniqueness.
	require.NoError(t, db.Migrator().DropTable(&model.DispatchBindingRequest{}))
	for range 2 {
		require.NoError(t, db.AutoMigrate(&model.DispatchBindingRequest{}))
	}
	_, err = model.RequestDispatchBinding(clone.Id, "noahgrape-azure", 99, 1)
	require.NoError(t, err)
	require.Error(t, db.Create(&model.DispatchBindingRequest{ChannelId: clone.Id, MasterGroup: "noahgrape-azure", RemoteChannelId: 100}).Error)
}

func TestDispatchRemoteChannelBasicEdit(t *testing.T) {
	oldDB, oldLogDB := model.DB, model.LOG_DB
	oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
	oldMaster, oldPath, oldRedis := common.IsMasterNode, common.SQLitePath, common.RedisEnabled
	t.Cleanup(func() {
		model.DB, model.LOG_DB = oldDB, oldLogDB
		common.SetDatabaseTypes(oldMain, oldLog)
		common.IsMasterNode, common.SQLitePath, common.RedisEnabled = oldMaster, oldPath, oldRedis
	})
	t.Setenv("SQL_DSN", "")
	t.Setenv("LOG_SQL_DSN", "")
	common.IsMasterNode = false
	common.RedisEnabled = false
	common.SQLitePath = filepath.Join(t.TempDir(), "remote-edit.db")
	require.NoError(t, model.InitDB())
	db := model.DB
	model.LOG_DB = db
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(
		&model.Channel{},
		&model.Option{},
		&model.AuditLog{},
		&model.DispatchMapping{},
		&model.DispatchHistory{},
		&model.DispatchRemoteName{},
		&model.DispatchUsageSettlement{},
		&model.DispatchDownstreamHealth{},
	))

	type remoteState struct {
		name           string
		status         int
		priority       int64
		weight         uint
		autoBan        int
		splitAPI       bool
		lifecycleAPI   bool
		putCalls       int
		stCalls        int
		lifecycleCalls int
		lastAction     string
	}
	classic := &remoteState{name: "mang-classic-1", status: 1, priority: 10, weight: 5, autoBan: 1}
	split := &remoteState{name: "mang-split-2", status: 3, priority: 0, weight: 1, autoBan: 1, splitAPI: true}
	lifecycle := &remoteState{name: "mang-lifecycle-3", status: 2, priority: 10, weight: 10, autoBan: 1, splitAPI: true, lifecycleAPI: true}

	makeMockDownstream := func(state *remoteState) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch {
			case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/channel/"):
				var id int
				_, _ = fmt.Sscanf(r.URL.Path, "/api/channel/%d", &id)
				if id != 777 && id != 888 && id != 990 {
					w.WriteHeader(http.StatusNotFound)
					_, _ = w.Write([]byte(`{"success":false,"message":"channel not found"}`))
					return
				}
				resp := map[string]any{
					"success": true,
					"data": map[string]any{
						"id":         id,
						"name":       state.name,
						"type":       3,
						"status":     state.status,
						"group":      "azure",
						"priority":   state.priority,
						"weight":     state.weight,
						"auto_ban":   state.autoBan,
						"used_quota": 500000,
						"key":        "super-secret-remote-key",
						"setting":    `{"proxy":"socks5://u:pass@1.2.3.4:1080"}`,
					},
				}
				raw, _ := common.Marshal(resp)
				_, _ = w.Write(raw)
			case r.Method == http.MethodPut && r.URL.Path == "/api/channel/":
				state.putCalls++
				var body map[string]any
				require.NoError(t, common.DecodeJson(r.Body, &body))
				if state.splitAPI {
					if _, hasStatus := body["status"]; hasStatus {
						_, _ = w.Write([]byte(`{"success":false,"message":"Invalid parameters"}`))
						return
					}
				}
				if v, ok := body["name"].(string); ok {
					state.name = v
				}
				if v, ok := body["status"].(float64); ok {
					state.status = int(v)
				}
				if v, ok := body["priority"].(float64); ok {
					state.priority = int64(v)
				}
				if v, ok := body["weight"].(float64); ok {
					state.weight = uint(v)
				}
				if v, ok := body["auto_ban"].(float64); ok {
					state.autoBan = int(v)
				}
				_, _ = w.Write([]byte(`{"success":true,"message":""}`))
			case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/status"):
				if state.lifecycleAPI {
					w.WriteHeader(http.StatusNotFound)
					_, _ = w.Write([]byte(`{"error":{"message":"Invalid URL"}}`))
					return
				}
				state.stCalls++
				var body map[string]any
				require.NoError(t, common.DecodeJson(r.Body, &body))
				if v, ok := body["status"].(float64); ok {
					state.status = int(v)
				}
				_, _ = w.Write([]byte(`{"success":true,"message":""}`))
			case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/lifecycle"):
				if !state.lifecycleAPI {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				state.lifecycleCalls++
				var body map[string]any
				require.NoError(t, common.DecodeJson(r.Body, &body))
				action, _ := body["action"].(string)
				state.lastAction = action
				switch action {
				case "enable":
					state.status = common.ChannelStatusEnabled
				case "disable":
					state.status = common.ChannelStatusManuallyDisabled
				default:
					_, _ = w.Write([]byte(`{"success":false,"message":"Invalid parameters"}`))
					return
				}
				_, _ = w.Write([]byte(`{"success":true,"message":""}`))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
	}

	classicSrv := makeMockDownstream(classic)
	defer classicSrv.Close()
	splitSrv := makeMockDownstream(split)
	defer splitSrv.Close()
	lifecycleSrv := makeMockDownstream(lifecycle)
	defer lifecycleSrv.Close()

	cfg := model.DefaultDispatchConfig()
	cfg.Downstreams = []model.DispatchDownstreamConfig{
		{Name: "classic", BaseURL: classicSrv.URL, AuthMode: "token", Token: "tok-classic", Enabled: true, StatisticsMode: "none"},
		{Name: "modern", BaseURL: splitSrv.URL, AuthMode: "token", Token: "tok-modern", Enabled: true, StatisticsMode: "none"},
		{Name: "lifecycle", BaseURL: lifecycleSrv.URL, AuthMode: "token", Token: "tok-lifecycle", Enabled: true, StatisticsMode: "none"},
	}
	_, err = model.SaveDispatchConfig(cfg, false)
	require.NoError(t, err)

	masterPriority := int64(50)
	masterWeight := uint(20)
	master := model.Channel{
		Type:         3,
		Name:         "master-do-not-mutate",
		Key:          "master-secret",
		Status:       common.ChannelStatusEnabled,
		Group:        "classic-azure,modern-azure,lifecycle-azure",
		Models:       "gpt-4o",
		Priority:     &masterPriority,
		Weight:       &masterWeight,
		DispatchInfo: `[{"ds":"classic","g":"azure","rid":777,"st":"ok","name":"mang-classic-1"},{"ds":"modern","g":"azure","rid":888,"st":"dead","name":"mang-split-2"},{"ds":"lifecycle","g":"azure","rid":990,"st":"dead","name":"mang-lifecycle-3"}]`,
	}
	require.NoError(t, db.Create(&master).Error)
	ridClassic := 777
	ridSplit := 888
	ridLifecycle := 990
	require.NoError(t, db.Create(&model.DispatchMapping{
		ChannelId: master.Id, Downstream: "classic", DownstreamGroup: "azure", Status: "ok", RemoteChannelId: &ridClassic, CreatedAt: 1, UpdatedAt: 1,
	}).Error)
	require.NoError(t, db.Create(&model.DispatchMapping{
		ChannelId: master.Id, Downstream: "modern", DownstreamGroup: "azure", Status: "dead", RemoteChannelId: &ridSplit, CreatedAt: 1, UpdatedAt: 1,
	}).Error)
	require.NoError(t, db.Create(&model.DispatchMapping{
		ChannelId: master.Id, Downstream: "lifecycle", DownstreamGroup: "azure", Status: "dead", RemoteChannelId: &ridLifecycle, CreatedAt: 1, UpdatedAt: 1,
	}).Error)

	callHandler := func(method, ds string, remoteID int, body string, handler gin.HandlerFunc) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(rec)
		ctx.Set("role", common.RoleRootUser)
		ctx.Set("id", 1)
		ctx.Params = gin.Params{
			{Key: "id", Value: fmt.Sprint(master.Id)},
			{Key: "downstream", Value: ds},
			{Key: "remote_id", Value: fmt.Sprint(remoteID)},
		}
		ctx.Request = httptest.NewRequest(method, fmt.Sprintf("/api/channel/%d/dispatch-channels/%s/%d", master.Id, ds, remoteID), strings.NewReader(body))
		ctx.Request.Header.Set("Content-Type", "application/json")
		handler(ctx)
		return rec
	}

	t.Run("unlinked remote channel target is rejected", func(t *testing.T) {
		rec := callHandler(http.MethodGet, "classic", 999, "", GetDispatchRemoteChannel)
		require.Contains(t, rec.Body.String(), `"success":false`)
		require.Contains(t, rec.Body.String(), "Downstream channel target not found")
	})

	t.Run("read returns basic fields without leaking secrets", func(t *testing.T) {
		rec := callHandler(http.MethodGet, "classic", 777, "", GetDispatchRemoteChannel)
		require.Contains(t, rec.Body.String(), `"success":true`)
		assert.Contains(t, rec.Body.String(), `"name":"mang-classic-1"`)
		assert.Contains(t, rec.Body.String(), `"priority":10`)
		assert.Contains(t, rec.Body.String(), `"weight":5`)
		assert.Contains(t, rec.Body.String(), `"auto_ban":1`)
		assert.NotContains(t, rec.Body.String(), "super-secret-remote-key")
		assert.NotContains(t, rec.Body.String(), "1.2.3.4")
	})

	t.Run("classic downstream updates all basic fields in one PUT and syncs local cache without touching master", func(t *testing.T) {
		rec := callHandler(http.MethodPut, "classic", 777, `{"name":"mang-classic-renamed","status":2,"priority":25,"weight":8,"auto_ban":0}`, UpdateDispatchRemoteChannel)
		require.Contains(t, rec.Body.String(), `"success":true`)
		assert.Equal(t, 1, classic.putCalls)
		assert.Equal(t, 0, classic.stCalls)
		assert.Equal(t, "mang-classic-renamed", classic.name)
		assert.Equal(t, 2, classic.status)
		assert.Equal(t, int64(25), classic.priority)
		assert.Equal(t, uint(8), classic.weight)
		assert.Equal(t, 0, classic.autoBan)

		var reloadedMaster model.Channel
		require.NoError(t, db.First(&reloadedMaster, master.Id).Error)
		assert.Equal(t, "master-do-not-mutate", reloadedMaster.Name)
		assert.Equal(t, common.ChannelStatusEnabled, reloadedMaster.Status)
		assert.Equal(t, int64(50), *reloadedMaster.Priority)
		assert.Equal(t, uint(20), *reloadedMaster.Weight)
		assert.Contains(t, reloadedMaster.DispatchInfo, `"name":"mang-classic-renamed"`)
		assert.Contains(t, reloadedMaster.DispatchInfo, `"st":"dead"`)

		var mapping model.DispatchMapping
		require.NoError(t, db.Where("downstream = ? AND remote_channel_id = ?", "classic", 777).First(&mapping).Error)
		assert.Equal(t, "dead", mapping.Status)
	})

	t.Run("modern downstream falls back to POST status endpoint and restores active mapping", func(t *testing.T) {
		rec := callHandler(http.MethodPut, "modern", 888, `{"name":"mang-split-active","status":1,"priority":5}`, UpdateDispatchRemoteChannel)
		require.Contains(t, rec.Body.String(), `"success":true`)
		assert.Equal(t, 1, split.stCalls)
		assert.Equal(t, 2, split.putCalls)
		assert.Equal(t, "mang-split-active", split.name)
		assert.Equal(t, 1, split.status)
		assert.Equal(t, int64(5), split.priority)

		var mapping model.DispatchMapping
		require.NoError(t, db.Where("downstream = ? AND remote_channel_id = ?", "modern", 888).First(&mapping).Error)
		assert.Equal(t, "ok", mapping.Status)
	})

	t.Run("lifecycle downstream falls back to POST lifecycle endpoint when status endpoint returns 404", func(t *testing.T) {
		rec := callHandler(http.MethodPut, "lifecycle", 990, `{"status":1,"priority":15}`, UpdateDispatchRemoteChannel)
		require.Contains(t, rec.Body.String(), `"success":true`)
		assert.Equal(t, 0, lifecycle.stCalls)
		assert.Equal(t, 1, lifecycle.lifecycleCalls)
		assert.Equal(t, "enable", lifecycle.lastAction)
		assert.Equal(t, 2, lifecycle.putCalls)
		assert.Equal(t, common.ChannelStatusEnabled, lifecycle.status)
		assert.Equal(t, int64(15), lifecycle.priority)

		var mapping model.DispatchMapping
		require.NoError(t, db.Where("downstream = ? AND remote_channel_id = ?", "lifecycle", 990).First(&mapping).Error)
		assert.Equal(t, "ok", mapping.Status)

		recDisable := callHandler(http.MethodPut, "lifecycle", 990, `{"status":2}`, UpdateDispatchRemoteChannel)
		require.Contains(t, recDisable.Body.String(), `"success":true`)
		assert.Equal(t, 2, lifecycle.lifecycleCalls)
		assert.Equal(t, "disable", lifecycle.lastAction)
		assert.Equal(t, 3, lifecycle.putCalls)
		assert.Equal(t, common.ChannelStatusManuallyDisabled, lifecycle.status)

		require.NoError(t, db.Where("downstream = ? AND remote_channel_id = ?", "lifecycle", 990).First(&mapping).Error)
		assert.Equal(t, "dead", mapping.Status)
	})

	t.Run("downstream error returns raw response JSON without wrapping", func(t *testing.T) {
		require.NoError(t, db.Model(&master).Update("dispatch_info", `[{"ds":"classic","g":"azure","rid":404404,"st":"ok"}]`).Error)
		notFoundRec := callHandler(http.MethodGet, "classic", 404404, "", GetDispatchRemoteChannel)
		require.Contains(t, notFoundRec.Body.String(), `"success":false`)
		var resp struct {
			Success bool   `json:"success"`
			Message string `json:"message"`
		}
		require.NoError(t, common.Unmarshal(notFoundRec.Body.Bytes(), &resp))
		assert.Equal(t, `{"message":"channel not found","success":false}`, resp.Message)
	})

	t.Run("invalid payloads are rejected", func(t *testing.T) {
		for _, body := range []string{
			`{}`,
			`{"name":"   "}`,
			`{"status":3}`,
			`{"auto_ban":2}`,
			`{"priority":9999999}`,
		} {
			rec := callHandler(http.MethodPut, "classic", 777, body, UpdateDispatchRemoteChannel)
			assert.Contains(t, rec.Body.String(), `"success":false`, body)
		}
	})
}
