package router

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestChannelDefaultBaseURLsRequireReadPermission(t *testing.T) {
	assertChannelRoutePermission(t, http.MethodGet, "/default_base_urls", authz.ChannelRead, controller.GetChannelDefaultBaseURLs)
	assertChannelRoutePermission(t, http.MethodGet, "/create_policy", authz.ChannelRead, controller.GetChannelCreatePolicy)

	gin.SetMode(gin.TestMode)
	engine := gin.New()
	registerChannelRoutes(engine.Group("/api"))
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/channel/default_base_urls", nil))
	assert.Equal(t, http.StatusUnauthorized, recorder.Code)

	policyRecorder := httptest.NewRecorder()
	engine.ServeHTTP(policyRecorder, httptest.NewRequest(http.MethodGet, "/api/channel/create_policy", nil))
	assert.Equal(t, http.StatusUnauthorized, policyRecorder.Code)
}

func TestChannelStatusRoutesUseExpectedPermissions(t *testing.T) {
	assertChannelRoutePermission(t, http.MethodGet, "/priority/order", authz.ChannelRead, controller.GetChannelPriorityOrder)
	assertChannelRoutePermission(t, http.MethodPost, "/priority/reorder", authz.ChannelWrite, controller.ReorderChannelPriority)
	assertChannelRoutePermission(t, http.MethodGet, "/:id/vllm/status", authz.ChannelRead, controller.GetVLLMChannelStatus)
	assertChannelRoutePermission(t, http.MethodGet, "/:id/sglang/status", authz.ChannelRead, controller.GetSGLangChannelStatus)
	assertChannelRoutePermission(t, http.MethodPost, "/:id/status", authz.ChannelOperate, controller.UpdateChannelStatus)
	assertChannelRoutePermission(t, http.MethodPost, "/status/batch", authz.ChannelOperate, controller.BatchUpdateChannelStatus)
	assertChannelRoutePermission(t, http.MethodGet, "/test/:id", authz.ChannelOperate, controller.TestChannel)
	assertChannelRoutePermission(t, http.MethodGet, "/fetch_models/:id", authz.ChannelOperate, controller.FetchUpstreamModels)
	assert.Contains(t, subAccountSupervisedChannelRoutes, http.MethodGet+" /test/:id")
	assert.Contains(t, subAccountSupervisedChannelRoutes, http.MethodGet+" /fetch_models/:id")
	assertChannelRoutePermission(t, http.MethodPut, "/", authz.ChannelWrite, controller.UpdateChannel)
}

func TestChannelDeleteRoutesUseSensitiveWritePermission(t *testing.T) {
	assertChannelRoutePermission(t, http.MethodDelete, "/:id", authz.ChannelSensitiveWrite, controller.DeleteChannel)
	assertChannelRoutePermission(t, http.MethodPost, "/batch", authz.ChannelSensitiveWrite, controller.DeleteChannelBatch)
	assertChannelRoutePermission(t, http.MethodDelete, "/disabled", authz.ChannelSensitiveWrite, controller.DeleteDisabledChannel)
	assert.Contains(t, rootOnlyChannelRoutes, http.MethodPost+" /copy/:id")
	assert.Contains(t, rootOnlyChannelRoutes, http.MethodDelete+" /:id")
	assert.Contains(t, rootOnlyChannelRoutes, http.MethodPost+" /batch")
	assert.Contains(t, rootOnlyChannelRoutes, http.MethodDelete+" /disabled")
	assertChannelRoutePermission(t, http.MethodPost, "/copy/:id", authz.ChannelSensitiveWrite, controller.CopyChannel)
	assert.Equal(t, "channel-fetch-models", channelRateLimitedRoutes[http.MethodPost+" /fetch_models"])
	assert.Equal(t, "channel-fetch-models", channelRateLimitedRoutes[http.MethodGet+" /fetch_models/:id"])
	assert.Equal(t, "channel-fetch-models", channelRateLimitedRoutes[http.MethodPost+" /upstream_updates/detect"])
	assert.Equal(t, "channel-copy", channelRateLimitedRoutes[http.MethodPost+" /copy/:id"])
	assertChannelRoutePermission(t, http.MethodPut, "/", authz.ChannelWrite, controller.UpdateChannel)
	assertChannelRoutePermission(t, http.MethodPut, "/tag", authz.ChannelWrite, controller.EditTagChannels)
	assertChannelRoutePermission(t, http.MethodPost, "/batch/tag", authz.ChannelWrite, controller.BatchSetChannelTag)
}

func TestPluginLoginRoutesUseExpectedPermissions(t *testing.T) {
	assertChannelRoutePermission(t, http.MethodPost, "/:id/plugin_login", authz.ChannelSensitiveWrite, controller.StartPluginLogin)
	assertChannelRoutePermission(t, http.MethodPost, "/:id/plugin_login/continue", authz.ChannelSensitiveWrite, controller.ContinuePluginLogin)
	assertChannelRoutePermission(t, http.MethodPost, "/plugin_login/callback", authz.ChannelSensitiveWrite, controller.CompletePluginLoginCallback)
	assertChannelRoutePermission(t, http.MethodGet, "/:id/plugin_credentials", authz.ChannelRead, controller.GetPluginCredentials)
}

func TestNewPluginRoutesRequireExplicitCredentialsAndBalanceTaskIsRootOnly(t *testing.T) {
	setupRelayRouterTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.UserAccessToken{}, &model.AuditLog{}, &model.SystemTask{}))
	require.NoError(t, model.DB.Create(&model.SystemTask{TaskID: "balance-private", Type: model.SystemTaskTypeChannelBalance,
		Status: model.SystemTaskStatusFailed, Error: "private balance error"}).Error)
	engine := gin.New()
	SetApiRouter(engine)
	for _, tc := range []struct {
		name string
		role int
		want int
	}{{"admin", common.RoleAdminUser, http.StatusForbidden}, {"root", common.RoleRootUser, http.StatusOK}} {
		t.Run(tc.name, func(t *testing.T) {
			user := model.User{Username: tc.name, AffCode: tc.name, Role: tc.role, Group: "default", Status: common.UserStatusEnabled}
			require.NoError(t, model.DB.Create(&user).Error)
			suffix, err := common.GenerateRandomCharsKey(43)
			require.NoError(t, err)
			raw := model.AccessTokenPrefix + suffix
			token := model.UserAccessToken{Name: tc.name, TokenHash: model.AccessTokenFingerprint(raw), TokenHint: model.AccessTokenHint(raw)}
			require.NoError(t, token.SetScopes([]string{"channel:operate", "channel:read", "channel:sensitive_write"}))
			require.NoError(t, model.CreateUserAccessToken(user.Id, &token, service.AccessTokenMaxPerUser))
			for _, route := range []struct{ method, path string }{
				{http.MethodPost, "/api/channel/42/plugin_login"},
				{http.MethodPost, "/api/channel/42/plugin_login/continue"},
				{http.MethodPost, "/api/channel/plugin_login/callback"},
				{http.MethodGet, "/api/channel/42/plugin_credentials"},
				{http.MethodGet, "/api/channel/update_balance/task/balance-private"},
			} {
				for _, cookie := range []bool{false, true} {
					req := httptest.NewRequest(route.method, route.path, nil)
					if cookie {
						req.AddCookie(&http.Cookie{Name: "access_token", Value: raw})
					}
					recorder := httptest.NewRecorder()
					engine.ServeHTTP(recorder, req)
					assert.Equal(t, http.StatusUnauthorized, recorder.Code, route.path)
					assert.NotContains(t, recorder.Body.String(), "private balance error")
				}
			}
			req := httptest.NewRequest(http.MethodGet, "/api/channel/update_balance/task/balance-private", nil)
			req.Header.Set("Authorization", "Bearer "+raw)
			recorder := httptest.NewRecorder()
			engine.ServeHTTP(recorder, req)
			assert.Equal(t, tc.want, recorder.Code)
			if tc.role == common.RoleRootUser {
				assert.Contains(t, recorder.Body.String(), "private balance error")
			} else {
				assert.NotContains(t, recorder.Body.String(), "private balance error")
			}
		})
	}
}

func TestChannelStatusRoutesRegisterWithoutConflict(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	api := engine.Group("/api")

	require.NotPanics(t, func() {
		registerChannelRoutes(api)
	})
}

func assertChannelRoutePermission(t *testing.T, method string, path string, permission authz.Permission, handler any) {
	t.Helper()
	for _, route := range channelPermissionRoutes {
		if route.method == method && route.path == path {
			assert.Equal(t, permission, route.permission)
			assert.Equal(t, reflect.ValueOf(handler).Pointer(), reflect.ValueOf(route.handler).Pointer())
			return
		}
	}
	t.Fatalf("route %s %s not found", method, path)
}

func TestManualDispatchBindingRoutes(t *testing.T) {
	assertChannelRoutePermission(t, http.MethodPost, "/:id/repush", authz.ChannelOperate, controller.RepushChannelDispatch)
	assert.Contains(t, rootOnlyChannelRoutes, http.MethodPost+" /:id/repush")
	assertChannelRoutePermission(t, http.MethodGet, "/:id/dispatch-bindings", authz.ChannelRead, controller.GetChannelDispatchBindings)
	assertChannelRoutePermission(t, http.MethodPost, "/:id/dispatch-bindings", authz.ChannelSensitiveWrite, controller.BindChannelDispatch)
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		assert.Contains(t, rootOnlyChannelRoutes, method+" /:id/dispatch-bindings")
	}
	assertChannelRoutePermission(t, http.MethodGet, "/:id/dispatch-channels/:downstream/:remote_id", authz.ChannelRead, controller.GetDispatchRemoteChannel)
	assertChannelRoutePermission(t, http.MethodPut, "/:id/dispatch-channels/:downstream/:remote_id", authz.ChannelWrite, controller.UpdateDispatchRemoteChannel)
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		assert.Contains(t, rootOnlyChannelRoutes, method+" /:id/dispatch-channels/:downstream/:remote_id")
	}
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	registerChannelRoutes(engine.Group("/api"))
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/api/channel/42/dispatch-bindings"},
		{http.MethodPost, "/api/channel/42/dispatch-bindings"},
		{http.MethodGet, "/api/channel/42/dispatch-channels/noahgrape/777"},
		{http.MethodPut, "/api/channel/42/dispatch-channels/noahgrape/777"},
	} {
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, httptest.NewRequest(route.method, route.path, nil))
		assert.Equal(t, http.StatusUnauthorized, recorder.Code, route.path)
	}
}
