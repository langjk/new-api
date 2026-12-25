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
		name             string
		status           int
		priority         int64
		weight           uint
		autoBan          int
		usedQuota        int64
		splitAPI         bool
		lifecycleAPI     bool
		stepAutoToManual bool
		putCalls         int
		stCalls          int
		lifecycleCalls   int
		lastAction       string
	}
	classic := &remoteState{name: "mang-classic-1", status: 1, priority: 10, weight: 5, autoBan: 1, usedQuota: 500000}
	split := &remoteState{name: "mang-split-2", status: 3, priority: 0, weight: 1, autoBan: 1, usedQuota: 500000, splitAPI: true}
	lifecycle := &remoteState{name: "mang-lifecycle-3", status: 2, priority: 10, weight: 10, autoBan: 1, usedQuota: 500000, splitAPI: true, lifecycleAPI: true}

	makeMockDownstream := func(state *remoteState) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch {
			case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/channel/"):
				var id int
				_, _ = fmt.Sscanf(r.URL.Path, "/api/channel/%d", &id)
				if id != 777 && id != 778 && id != 888 && id != 990 {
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
						"used_quota": state.usedQuota,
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
					nextStatus := int(v)
					if state.stepAutoToManual && state.status == common.ChannelStatusAutoDisabled && nextStatus == common.ChannelStatusEnabled {
						state.status = common.ChannelStatusManuallyDisabled
					} else {
						state.status = nextStatus
					}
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
					nextStatus := int(v)
					if state.stepAutoToManual && state.status == common.ChannelStatusAutoDisabled && nextStatus == common.ChannelStatusEnabled {
						state.status = common.ChannelStatusManuallyDisabled
					} else {
						state.status = nextStatus
					}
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

	t.Run("restore reconciles already-enabled historical leg, clears settlement, and updates usage", func(t *testing.T) {
		classic.status = common.ChannelStatusEnabled
		classic.usedQuota = 2_500_000
		classic.putCalls = 0
		staleQuota := int64(1_000_000)
		banReason := "[手动禁用]"
		completedAt := int64(1700000000)
		require.NoError(t, db.Create(&model.DispatchHistory{
			ChannelId:       master.Id,
			Downstream:      "classic",
			DownstreamGroup: "azure",
			Status:          "dead",
			RemoteChannelId: 778,
			UsedQuota:       &staleQuota,
			BanReason:       &banReason,
			RetiredAt:       1700000000,
		}).Error)
		require.NoError(t, db.Create(&model.DispatchUsageSettlement{
			Downstream:      "classic",
			RemoteChannelId: 778,
			DueAt:           completedAt,
			CompletedAt:     &completedAt,
			StableSince:     &completedAt,
		}).Error)
		require.NoError(t, db.Model(&master).Update("dispatch_info",
			`[{"ds":"classic","g":"azure","rid":778,"st":"dead","old":1,"usd":2,"rsn":"[手动禁用]"}]`,
		).Error)

		rec := callHandler(http.MethodPost, "classic", 778, "", RestoreDispatchRemoteChannel)
		require.Contains(t, rec.Body.String(), `"success":true`)
		assert.Equal(t, 0, classic.putCalls, "already-enabled downstream should not be mutated")

		var hist model.DispatchHistory
		require.NoError(t, db.Where("downstream = ? AND remote_channel_id = ?", "classic", 778).First(&hist).Error)
		assert.Equal(t, "ok", hist.Status)
		assert.Nil(t, hist.BanReason)
		require.NotNil(t, hist.UsedQuota)
		assert.Equal(t, int64(2_500_000), *hist.UsedQuota)

		var settlementCount int64
		require.NoError(t, db.Model(&model.DispatchUsageSettlement{}).
			Where("downstream = ? AND remote_channel_id = ?", "classic", 778).
			Count(&settlementCount).Error)
		assert.Equal(t, int64(0), settlementCount)

		var reloadedMaster model.Channel
		require.NoError(t, db.First(&reloadedMaster, master.Id).Error)
		assert.Contains(t, reloadedMaster.DispatchInfo, `"st":"ok"`)
		assert.Contains(t, reloadedMaster.DispatchInfo, `"usd":5`)
		assert.NotContains(t, reloadedMaster.DispatchInfo, `"rsn"`)
		assert.Greater(t, reloadedMaster.LastSyncTime, int64(0))
	})

	t.Run("restore and update complete two-step 3->2->1 enable on downstream sites", func(t *testing.T) {
		classic.stepAutoToManual = true
		defer func() { classic.stepAutoToManual = false }()

		classic.status = common.ChannelStatusAutoDisabled
		classic.putCalls = 0
		require.NoError(t, db.Model(&model.DispatchMapping{}).
			Where("downstream = ? AND remote_channel_id = ?", "classic", 777).
			Update("status", "dead").Error)
		require.NoError(t, db.Model(&master).Update("dispatch_info",
			`[{"ds":"classic","g":"azure","rid":777,"st":"dead","usd":1}]`,
		).Error)

		rec := callHandler(http.MethodPost, "classic", 777, "", RestoreDispatchRemoteChannel)
		require.Contains(t, rec.Body.String(), `"success":true`)
		assert.Equal(t, common.ChannelStatusEnabled, classic.status)
		assert.Equal(t, 2, classic.putCalls)

		var mapping model.DispatchMapping
		require.NoError(t, db.Where("downstream = ? AND remote_channel_id = ?", "classic", 777).First(&mapping).Error)
		assert.Equal(t, "ok", mapping.Status)

		// Also verify PUT with status:1 + auto_ban:0 completes 3->2->1 in one user click.
		classic.status = common.ChannelStatusAutoDisabled
		classic.autoBan = 1
		classic.putCalls = 0
		require.NoError(t, db.Model(&model.DispatchMapping{}).
			Where("downstream = ? AND remote_channel_id = ?", "classic", 777).
			Update("status", "dead").Error)

		recPut := callHandler(http.MethodPut, "classic", 777, `{"status":1,"auto_ban":0}`, UpdateDispatchRemoteChannel)
		require.Contains(t, recPut.Body.String(), `"success":true`)
		assert.Equal(t, common.ChannelStatusEnabled, classic.status)
		assert.Equal(t, 0, classic.autoBan)
		assert.Equal(t, 2, classic.putCalls)

		require.NoError(t, db.Where("downstream = ? AND remote_channel_id = ?", "classic", 777).First(&mapping).Error)
		assert.Equal(t, "ok", mapping.Status)
	})
}

func TestChannelDispatchFilterMatching(t *testing.T) {
	for _, tc := range []struct {
		name        string
		raw         string
		downstreams []string
		statuses    []string
		want        bool
	}{
		{
			name:        "single site match",
			raw:         `[{"ds":"man","g":"azure","st":"ok","rid":101}]`,
			downstreams: []string{"man"},
			want:        true,
		},
		{
			name:        "exact site match excludes prefix sibling",
			raw:         `[{"ds":"man2","g":"azure","st":"ok","rid":101}]`,
			downstreams: []string{"man"},
			want:        false,
		},
		{
			name:        "site matching preserves case",
			raw:         `[{"ds":"Man","g":"azure","st":"ok","rid":101}]`,
			downstreams: []string{"man"},
			want:        false,
		},
		{
			name:        "multi site union",
			raw:         `[{"ds":"noahgrape","g":"openai","st":"ok","rid":102}]`,
			downstreams: []string{"man", "noahgrape"},
			want:        true,
		},
		{
			name:     "enabled maps to ok",
			raw:      `[{"ds":"man","g":"azure","st":"ok","rid":103}]`,
			statuses: []string{"enabled"},
			want:     true,
		},
		{
			name:     "disabled maps to dead",
			raw:      `[{"ds":"man","g":"azure","st":"dead","rid":104}]`,
			statuses: []string{"disabled"},
			want:     true,
		},
		{
			name:     "pending status matches",
			raw:      `[{"ds":"man","g":"azure","st":"pending"}]`,
			statuses: []string{"pending"},
			want:     true,
		},
		{
			name:     "paused status matches",
			raw:      `[{"ds":"man","g":"azure","st":"paused"}]`,
			statuses: []string{"paused"},
			want:     true,
		},
		{
			name:     "failed status matches",
			raw:      `[{"ds":"man","g":"azure","st":"failed"}]`,
			statuses: []string{"failed"},
			want:     true,
		},
		{
			name:     "blocked status matches",
			raw:      `[{"ds":"man","g":"azure","st":"blocked"}]`,
			statuses: []string{"blocked"},
			want:     true,
		},
		{
			name:     "multi status union",
			raw:      `[{"ds":"man","g":"azure","st":"paused"}]`,
			statuses: []string{"disabled", "paused"},
			want:     true,
		},
		{
			name:        "same-entry coupling rejects split site and status",
			raw:         `[{"ds":"man","g":"azure","st":"ok","rid":1},{"ds":"noahgrape","g":"azure","st":"dead","rid":2}]`,
			downstreams: []string{"man"},
			statuses:    []string{"disabled"},
			want:        false,
		},
		{
			name:        "same-entry coupling matches when same site has disabled leg",
			raw:         `[{"ds":"man","g":"azure","st":"ok","rid":1},{"ds":"man","g":"openai","st":"dead","rid":2}]`,
			downstreams: []string{"man"},
			statuses:    []string{"disabled"},
			want:        true,
		},
		{
			name:        "superseded old dead leg ignored when current leg exists for same site and group",
			raw:         `[{"ds":"man","g":"azure","st":"dead","rid":1,"old":1},{"ds":"man","g":"azure","st":"ok","rid":2}]`,
			downstreams: []string{"man"},
			statuses:    []string{"disabled"},
			want:        false,
		},
		{
			name:        "superseded old dead leg still allows matching current ok leg",
			raw:         `[{"ds":"man","g":"azure","st":"dead","rid":1,"old":1},{"ds":"man","g":"azure","st":"ok","rid":2}]`,
			downstreams: []string{"man"},
			statuses:    []string{"enabled"},
			want:        true,
		},
		{
			name:        "detached historical dead leg without current replacement still matches",
			raw:         `[{"ds":"man","g":"azure","st":"dead","rid":1,"old":1,"off":1}]`,
			downstreams: []string{"man"},
			statuses:    []string{"disabled"},
			want:        true,
		},
		{
			name:        "waiting placeholder without site is excluded",
			raw:         `[{"st":"waiting"}]`,
			downstreams: []string{"man"},
			want:        false,
		},
		{
			name:     "dash placeholder site is excluded",
			raw:      `[{"ds":"-","st":"dead"}]`,
			statuses: []string{"disabled"},
			want:     false,
		},
		{
			name:        "empty raw excludes",
			raw:         ``,
			downstreams: []string{"man"},
			want:        false,
		},
		{
			name:        "malformed json excludes",
			raw:         `[broken`,
			downstreams: []string{"man"},
			want:        false,
		},
		{
			name:        "legacy unstructured string excludes",
			raw:         `man:ok`,
			downstreams: []string{"man"},
			want:        false,
		},
		{
			name: "no filters matches everything",
			raw:  ``,
			want: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := channelMatchesDispatchFilter(&model.Channel{DispatchInfo: tc.raw}, tc.downstreams, tc.statuses)
			assert.Equal(t, tc.want, got)
		})
	}
}

// Run against SQLite by default, plus isolated real engines via TEST_CHANNEL_SQL_DSN.
func TestChannelDispatchFiltersDatabase(t *testing.T) {
	oldDB, oldLogDB := model.DB, model.LOG_DB
	oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
	oldMaster, oldPath := common.IsMasterNode, common.SQLitePath
	t.Cleanup(func() {
		model.DB, model.LOG_DB = oldDB, oldLogDB
		common.SetDatabaseTypes(oldMain, oldLog)
		common.IsMasterNode, common.SQLitePath = oldMaster, oldPath
	})
	t.Setenv("SQL_DSN", os.Getenv("TEST_CHANNEL_SQL_DSN"))
	t.Setenv("LOG_SQL_DSN", "")
	common.IsMasterNode = false
	common.SQLitePath = filepath.Join(t.TempDir(), "dispatch-filters.db")
	require.NoError(t, model.InitDB())
	db := model.DB
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.User{}))

	versionQuery := "SELECT VERSION()"
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		versionQuery = "SELECT sqlite_version()"
	}
	var version string
	require.NoError(t, db.Raw(versionQuery).Scan(&version).Error)
	t.Logf("database=%s version=%s", common.MainDatabaseType(), version)

	tag := "dispatch-filter-test"
	infos := []string{
		// [0] admin(2), enabled, type=3: man/azure ok + noahgrape/azure dead
		`[{"ds":"man","g":"azure","st":"ok","rid":1001,"name":"mang-secret-0"},{"ds":"noahgrape","g":"azure","st":"dead","rid":2001,"name":"mang-secret-0b","rsn":"secret reason"}]`,
		// [1] admin(2), enabled, type=14: man/openai dead (with private err/name for redaction test)
		`[{"ds":"man","g":"openai","st":"dead","rid":1002,"name":"mang-secret-1","err":"secret error","rsn":"secret ban"}]`,
		// [2] admin(2), auto-disabled, type=3: superseded dead + current ok on man/azure
		`[{"ds":"man","g":"azure","st":"dead","rid":1003,"old":1,"name":"mang-secret-2-old"},{"ds":"man","g":"azure","st":"ok","rid":1004,"name":"mang-secret-2"}]`,
		// [3] foreign(3), enabled, type=3: private-site pending
		`[{"ds":"private-site","g":"vip","st":"pending"}]`,
		// [4] admin(2), enabled, type=3: detached historical dead on noahgrape + paused on alpha
		`[{"ds":"noahgrape","g":"vip","st":"dead","rid":2002,"old":1,"off":1},{"ds":"alpha","g":"vip","st":"paused"}]`,
		// [5] admin(2), enabled, type=14: waiting placeholder only (no downstream site)
		`[{"st":"waiting"}]`,
	}
	channels := make([]model.Channel, len(infos))
	for i := range channels {
		channels[i] = model.Channel{
			Name:         "dispatch-filter-test",
			Type:         3,
			CreatorId:    2,
			Status:       common.ChannelStatusEnabled,
			Key:          "must-not-leak",
			Group:        "vip",
			Models:       "gpt-dispatch-test",
			DispatchInfo: infos[i],
			Tag:          &tag,
		}
	}
	channels[1].Type = 14
	channels[2].Status = common.ChannelStatusAutoDisabled
	channels[3].CreatorId = 3
	channels[5].Type = 14
	require.NoError(t, db.Create(&channels).Error)
	t.Cleanup(func() { require.NoError(t, db.Delete(&channels).Error) })

	for _, tc := range []struct {
		name               string
		query              string
		list               bool
		role               int
		total              int
		ids                []int
		wantSites          []string
		notWantSites       []string
		wantTypeCounts     map[int]int
		checkNonRootRedact bool
	}{
		{
			name:         "list downstreams cover other pages and exclude foreign owners",
			query:        "?p=1&page_size=1&id_sort=true",
			list:         true,
			role:         common.RoleAdminUser,
			total:        5,
			ids:          []int{channels[5].Id},
			wantSites:    []string{"alpha", "man", "noahgrape"},
			notWantSites: []string{"private-site"},
		},
		{
			name:               "filter by man site across pages",
			query:              "?dispatch_downstream=man&id_sort=true&page_size=2&p=1",
			list:               true,
			role:               common.RoleAdminUser,
			total:              3,
			ids:                []int{channels[2].Id, channels[1].Id},
			wantSites:          []string{"alpha", "man", "noahgrape"},
			checkNonRootRedact: true,
		},
		{
			name:      "filter by man site page two",
			query:     "?dispatch_downstream=man&id_sort=true&page_size=2&p=2",
			list:      false,
			role:      common.RoleAdminUser,
			total:     3,
			ids:       []int{channels[0].Id},
			wantSites: []string{"alpha", "man", "noahgrape"},
		},
		{
			name:      "filter by target disabled status excludes superseded dead leg",
			query:     "?dispatch_status=disabled&id_sort=true",
			list:      true,
			role:      common.RoleAdminUser,
			total:     3,
			ids:       []int{channels[4].Id, channels[1].Id, channels[0].Id},
			wantSites: []string{"alpha", "man", "noahgrape"},
		},
		{
			name:           "same-entry coupling man + disabled excludes man-ok/noahgrape-dead and superseded dead",
			query:          "?dispatch_downstream=man&dispatch_status=disabled&status=enabled&group=vip&model=gpt-dispatch-test&id_sort=true",
			list:           false,
			role:           common.RoleAdminUser,
			total:          1,
			ids:            []int{channels[1].Id},
			wantTypeCounts: map[int]int{14: 1},
		},
		{
			name:           "multi-select union across sites and statuses with type_counts",
			query:          "?dispatch_downstream=man,noahgrape&dispatch_status=DISABLED,paused&id_sort=true",
			list:           false,
			role:           common.RoleAdminUser,
			total:          3,
			ids:            []int{channels[4].Id, channels[1].Id, channels[0].Id},
			wantTypeCounts: map[int]int{3: 2, 14: 1},
		},
		{
			name:      "target_id combines with dispatch filters",
			query:     "?dispatch_downstream=noahgrape&dispatch_status=disabled&target_id=2001",
			list:      false,
			role:      common.RoleAdminUser,
			total:     1,
			ids:       []int{channels[0].Id},
			wantSites: []string{"alpha", "man", "noahgrape"},
		},
		{
			name:      "tag mode search honors dispatch filters",
			query:     "?dispatch_downstream=man&dispatch_status=disabled&type=14&tag_mode=true",
			list:      false,
			role:      common.RoleAdminUser,
			total:     1,
			ids:       []int{channels[1].Id},
			wantSites: []string{"alpha", "man", "noahgrape"},
		},
		{
			name:         "foreign site excluded for admin and common user",
			query:        "?dispatch_downstream=private-site",
			list:         false,
			role:         common.RoleCommonUser,
			total:        0,
			ids:          []int{},
			notWantSites: []string{"private-site"},
		},
		{
			name:      "root sees all owners and foreign site",
			query:     "?dispatch_downstream=private-site&dispatch_status=pending",
			list:      false,
			role:      common.RoleRootUser,
			total:     1,
			ids:       []int{channels[3].Id},
			wantSites: []string{"alpha", "man", "noahgrape", "private-site"},
		},
		{
			name:      "repeated and empty parameters normalized",
			query:     "?dispatch_downstream=&dispatch_downstream=%20man%20,-&dispatch_status=,%20ENABLED%20&status=enabled&id_sort=true",
			list:      true,
			role:      common.RoleAdminUser,
			total:     1,
			ids:       []int{channels[0].Id},
			wantSites: []string{"alpha", "man", "noahgrape"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Request = httptest.NewRequest(http.MethodGet, "/api/channel/"+tc.query, nil)
			ctx.Set("id", 2)
			ctx.Set("role", tc.role)
			if tc.list {
				GetAllChannels(ctx)
			} else {
				SearchChannels(ctx)
			}
			var response struct {
				Success bool `json:"success"`
				Data    struct {
					Items               []*model.Channel `json:"items"`
					Total               int              `json:"total"`
					DispatchDownstreams []string         `json:"dispatch_downstreams"`
					TypeCounts          map[int]int      `json:"type_counts"`
				} `json:"data"`
			}
			require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
			require.True(t, response.Success, recorder.Body.String())
			assert.Equal(t, tc.total, response.Data.Total)

			ids := make([]int, 0, len(response.Data.Items))
			for _, channel := range response.Data.Items {
				ids = append(ids, channel.Id)
				assert.Empty(t, channel.Key)
				if tc.checkNonRootRedact {
					assert.NotContains(t, channel.DispatchInfo, "mang-secret")
					assert.NotContains(t, channel.DispatchInfo, "secret error")
					assert.NotContains(t, channel.DispatchInfo, "secret ban")
				}
			}
			assert.Equal(t, tc.ids, ids)

			for _, site := range tc.wantSites {
				assert.Contains(t, response.Data.DispatchDownstreams, site)
			}
			for _, site := range tc.notWantSites {
				assert.NotContains(t, response.Data.DispatchDownstreams, site)
			}
			if tc.wantTypeCounts != nil {
				assert.Equal(t, tc.wantTypeCounts, response.Data.TypeCounts)
			}
		})
	}

	for _, status := range []string{"ok", "dead", "waiting", "oops", "disabled,oops", "disabled&dispatch_status=oops"} {
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Request = httptest.NewRequest(http.MethodGet, "/api/channel/search?dispatch_status="+status, nil)
		ctx.Set("id", 2)
		ctx.Set("role", common.RoleAdminUser)
		SearchChannels(ctx)
		assert.Contains(t, recorder.Body.String(), `"success":false`, status)
	}
}
