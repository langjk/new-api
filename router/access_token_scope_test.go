package router

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// accessTokenExemptRoutes are /api routes that never reach dashboard
// authentication, so a personal access token has no rule to satisfy there.
var accessTokenExemptRoutes = []string{
	// Anonymous pages and setup.
	"GET /api/setup",
	"POST /api/setup",
	"GET /api/status",
	"GET /api/uptime/status",
	"GET /api/notice",
	"GET /api/user-agreement",
	"GET /api/privacy-policy",
	"GET /api/about",
	"GET /api/home_page_content",
	"GET /api/ratio_config",

	// Anonymous account entry points.
	"GET /api/verification",
	"GET /api/reset_password",
	"POST /api/user/reset",
	"POST /api/user/register",
	"GET /api/user/login/encryption-key",
	"POST /api/user/login",
	"POST /api/user/login/2fa",
	"POST /api/user/login/verify",
	"POST /api/user/login/change-password",
	"POST /api/user/login/passkey/begin",
	"POST /api/user/login/passkey/finish",
	"POST /api/user/passkey/login/begin",
	"POST /api/user/passkey/login/finish",
	"GET /api/oauth/wechat",
	"GET /api/oauth/telegram/login",
	"GET /api/oauth/telegram/bind/:flow_token",

	// Browser session cookie endpoints.
	"POST /api/user/auth/refresh",
	"POST /api/user/auth/logout",

	// Payment callbacks.
	"POST /api/stripe/webhook",
	"POST /api/creem/webhook",
	"POST /api/waffo/webhook",
	"POST /api/waffo-pancake/webhook/:env",
	"GET /api/user/epay/notify",
	"POST /api/user/epay/notify",
	"GET /api/subscription/epay/notify",
	"POST /api/subscription/epay/notify",
	"GET /api/subscription/epay/return",
	"POST /api/subscription/epay/return",

	// API key authentication (TokenAuthReadOnly).
	"GET /api/usage/token/",
	"GET /api/log/token",
}

// accessTokenHelperRoutes are declared through handlePermissionRoute outside
// channelPermissionRoutes.
var accessTokenHelperRoutes = map[string]authz.Permission{
	"GET /api/task_plugin_options": authz.TaskPluginBind,
	"GET /api/audit":               authz.AuditRead,
}

func newAccessTokenScopeTestEngine(t *testing.T) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	// A permission route that is also in the static table panics here.
	require.NotPanics(t, func() {
		SetApiRouter(engine)
		SetDashboardRouter(engine)
		SetRelayRouter(engine)
		SetTaskPluginProtocolRouter(engine)
		SetVideoRouter(engine)
		SetTaskRouter(engine)
	})
	return engine
}

func TestAccessTokenRouteRulesCoverEveryDashboardRoute(t *testing.T) {
	engine := newAccessTokenScopeTestEngine(t)
	exempt := map[string]bool{}
	for _, key := range accessTokenExemptRoutes {
		exempt[key] = true
	}
	registered := map[string]bool{}
	panel := map[string]bool{}
	for _, route := range engine.Routes() {
		if !strings.HasPrefix(route.Path, "/api/") && !strings.HasPrefix(route.Path, "/pg/") {
			continue
		}
		key := route.Method + " " + route.Path
		registered[key] = true
		if !exempt[key] {
			panel[key] = true
		}
	}
	for _, key := range accessTokenExemptRoutes {
		assert.True(t, registered[key], "exempt route %s is no longer registered", key)
	}

	declared := map[string]int{}
	for _, key := range middleware.AccessTokenRouteRuleKeys() {
		declared[key]++
	}
	for key := range panel {
		assert.Equal(t, 1, declared[key], "panel route %s must be declared exactly once", key)
	}
	for key := range declared {
		assert.True(t, panel[key], "declared route %s is not a registered panel route", key)
	}

	permissionRoutes := map[string]authz.Permission{}
	for _, route := range channelPermissionRoutes {
		permissionRoutes[route.method+" "+joinPaths("/api/channel", route.path)] = route.permission
	}
	for key, permission := range accessTokenHelperRoutes {
		permissionRoutes[key] = permission
	}
	for key, permission := range permissionRoutes {
		rule, ok := middleware.AccessTokenRouteRule(key)
		require.True(t, ok, key)
		assert.Equal(t, "scope", rule.Kind(), key)
		assert.Equal(t, service.AccessTokenScopeOf(permission), rule.Scope(), key)
	}
}

func TestDashboardPerfMetricsRequiresAdminReadAccess(t *testing.T) {
	setupRelayRouterTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.UserAccessToken{}, &model.UserAccessTokenRestriction{}, &model.AuditLog{}, &model.PerfMetric{}))
	engine := gin.New()
	SetApiRouter(engine)
	for _, tc := range []struct {
		name, scope string
		role, want  int
	}{
		{"guest", "", 0, http.StatusUnauthorized},
		{"member", "log:read", common.RoleCommonUser, http.StatusForbidden},
		{"admin-profile", "profile:read", common.RoleAdminUser, http.StatusForbidden},
		{"admin-log", "log:read", common.RoleAdminUser, http.StatusForbidden},
		{"root-log", "log:read", common.RoleRootUser, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/data/perf-metrics/summary", nil)
			if tc.role != 0 {
				user := model.User{Username: tc.name, AffCode: tc.name, Role: tc.role, Group: "default", Status: common.UserStatusEnabled}
				require.NoError(t, model.DB.Create(&user).Error)
				suffix, err := common.GenerateRandomCharsKey(43)
				require.NoError(t, err)
				raw := model.AccessTokenPrefix + suffix
				token := model.UserAccessToken{Name: tc.name, TokenHash: model.AccessTokenFingerprint(raw), TokenHint: model.AccessTokenHint(raw)}
				require.NoError(t, token.SetScopes([]string{tc.scope}))
				require.NoError(t, model.CreateUserAccessToken(user.Id, &token, service.AccessTokenMaxPerUser))
				req.Header.Set("Authorization", "Bearer "+raw)
			}
			recorder := httptest.NewRecorder()
			engine.ServeHTTP(recorder, req)
			assert.Equal(t, tc.want, recorder.Code)
			assert.Contains(t, recorder.Header().Get("Cache-Control"), "no-store")
		})
	}
}

func TestAccessTokenCatalogCoversEveryPermission(t *testing.T) {
	catalog := service.AccessTokenCatalog(1, common.RoleRootUser)
	scopes := map[string]bool{}
	resources := map[string]int{}
	for _, group := range catalog {
		for _, resource := range group.Resources {
			resources[resource.Resource]++
			for _, action := range resource.Actions {
				scopes[resource.Resource+":"+action.Action] = true
			}
		}
	}
	for _, permission := range authz.AllPermissions() {
		assert.True(t, scopes[service.AccessTokenScopeOf(permission)], "root catalog lacks %s", service.AccessTokenScopeOf(permission))
	}
	for resource, count := range resources {
		assert.Equal(t, 1, count, "resource %s appears in more than one catalog entry", resource)
	}
}

func TestAccessTokenVerificationScopesAreAllListed(t *testing.T) {
	files, err := filepath.Glob("../service/*.go")
	require.NoError(t, err)
	fileSet := token.NewFileSet()
	var scopes []string
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(fileSet, file, nil, 0)
		require.NoError(t, err)
		for _, declaration := range parsed.Decls {
			general, ok := declaration.(*ast.GenDecl)
			if !ok || general.Tok != token.CONST {
				continue
			}
			for _, spec := range general.Specs {
				value := spec.(*ast.ValueSpec)
				for i, name := range value.Names {
					if !strings.HasPrefix(name.Name, "VerificationScope") || i >= len(value.Values) {
						continue
					}
					literal, ok := value.Values[i].(*ast.BasicLit)
					require.True(t, ok, name.Name)
					scope, err := strconv.Unquote(literal.Value)
					require.NoError(t, err)
					scopes = append(scopes, scope)
				}
			}
		}
	}
	require.NotEmpty(t, scopes)
	for _, scope := range scopes {
		_, listed := service.AccessTokenVerificationScope(scope)
		assert.True(t, listed, "verification scope %s has no access token rule", scope)
	}
}

func TestP0ManagementRoutesRequireRoot(t *testing.T) {
	setupRelayRouterTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(
		&model.UserAccessToken{}, &model.UserAccessTokenRestriction{},
		&model.AuditLog{},
		&model.TopUp{},
		&model.Redemption{},
		&model.SubscriptionPlan{},
		&model.UserSubscription{},
	))
	engine := gin.New()
	SetApiRouter(engine)

	issueToken := func(username string, role int) string {
		user := model.User{
			Username: username,
			AffCode:  username,
			Role:     role,
			Group:    "default",
			Status:   common.UserStatusEnabled,
		}
		require.NoError(t, model.DB.Create(&user).Error)
		suffix, err := common.GenerateRandomCharsKey(43)
		require.NoError(t, err)
		raw := model.AccessTokenPrefix + suffix
		token := model.UserAccessToken{
			Name:      username,
			TokenHash: model.AccessTokenFingerprint(raw),
			TokenHint: model.AccessTokenHint(raw),
		}
		require.NoError(t, token.SetScopes([]string{
			"user:read", "user:write",
			"billing:read", "billing:write",
			"redemption:read", "redemption:write",
		}))
		require.NoError(t, model.CreateUserAccessToken(user.Id, &token, service.AccessTokenMaxPerUser))
		return raw
	}

	adminToken := issueToken("p0-admin", common.RoleAdminUser)
	rootToken := issueToken("p0-root", common.RoleRootUser)

	for _, tc := range []struct {
		method string
		path   string
		rootOK bool
	}{
		{http.MethodGet, "/api/user/search", true},
		{http.MethodGet, "/api/user/topup", true},
		{http.MethodPost, "/api/user/topup/complete", false},
		{http.MethodDelete, "/api/user/999/2fa", false},
		{http.MethodDelete, "/api/user/999/reset_passkey", false},
		{http.MethodGet, "/api/subscription/admin/plans", true},
		{http.MethodGet, "/api/redemption/", true},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			unauthRec := httptest.NewRecorder()
			engine.ServeHTTP(unauthRec, httptest.NewRequest(tc.method, tc.path, nil))
			assert.Equal(t, http.StatusUnauthorized, unauthRec.Code)

			adminReq := httptest.NewRequest(tc.method, tc.path, nil)
			adminReq.Header.Set("Authorization", "Bearer "+adminToken)
			adminRec := httptest.NewRecorder()
			engine.ServeHTTP(adminRec, adminReq)
			assert.Equal(t, http.StatusForbidden, adminRec.Code)

			if tc.rootOK {
				rootReq := httptest.NewRequest(tc.method, tc.path, nil)
				rootReq.Header.Set("Authorization", "Bearer "+rootToken)
				rootRec := httptest.NewRecorder()
				engine.ServeHTTP(rootRec, rootReq)
				assert.Equal(t, http.StatusOK, rootRec.Code)
			}
		})
	}

	// Admin PAT catalog must not expose Root-only billing or redemption scopes.
	adminResources := map[string]bool{}
	for _, group := range service.AccessTokenCatalog(1, common.RoleAdminUser) {
		for _, res := range group.Resources {
			adminResources[res.Resource] = true
		}
	}
	assert.False(t, adminResources["billing"])
	assert.False(t, adminResources["redemption"])
}

func TestP1GlobalLogAndDataRoutesRequireRoot(t *testing.T) {
	setupRelayRouterTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(
		&model.UserAccessToken{}, &model.UserAccessTokenRestriction{},
		&model.UserSession{},
		&model.Channel{},
		&model.AuditLog{},
		&model.Log{},
		&model.QuotaData{},
		&model.PerfMetric{},
		&model.Midjourney{},
		&model.Task{},
	))
	model.LOG_DB = model.DB
	engine := gin.New()
	SetApiRouter(engine)

	issueToken := func(username string, role int, scopes []string) string {
		user := model.User{
			Username: username,
			AffCode:  username,
			Role:     role,
			Group:    "default",
			Status:   common.UserStatusEnabled,
		}
		require.NoError(t, model.DB.Create(&user).Error)
		suffix, err := common.GenerateRandomCharsKey(43)
		require.NoError(t, err)
		raw := model.AccessTokenPrefix + suffix
		token := model.UserAccessToken{
			Name:      username,
			TokenHash: model.AccessTokenFingerprint(raw),
			TokenHint: model.AccessTokenHint(raw),
		}
		require.NoError(t, token.SetScopes(scopes))
		require.NoError(t, model.CreateUserAccessToken(user.Id, &token, service.AccessTokenMaxPerUser))
		return raw
	}

	adminToken := issueToken("p1-admin", common.RoleAdminUser, []string{"log:read", "usage:read", "user:read"})
	rootToken := issueToken("p1-root", common.RoleRootUser, []string{"log:read", "usage:read", "user:read"})

	for _, path := range []string{
		"/api/log/search",
		"/api/log/export",
		"/api/data/users",
		"/api/data/flow",
		"/api/data/perf-metrics/summary",
		"/api/mj/",
		"/api/task",
	} {
		t.Run("root-only "+path, func(t *testing.T) {
			unauthRec := httptest.NewRecorder()
			engine.ServeHTTP(unauthRec, httptest.NewRequest(http.MethodGet, path, nil))
			assert.Equal(t, http.StatusUnauthorized, unauthRec.Code)

			adminReq := httptest.NewRequest(http.MethodGet, path, nil)
			adminReq.Header.Set("Authorization", "Bearer "+adminToken)
			adminRec := httptest.NewRecorder()
			engine.ServeHTTP(adminRec, adminReq)
			assert.Equal(t, http.StatusForbidden, adminRec.Code)

			rootReq := httptest.NewRequest(http.MethodGet, path, nil)
			rootReq.Header.Set("Authorization", "Bearer "+rootToken)
			rootRec := httptest.NewRecorder()
			engine.ServeHTTP(rootRec, rootReq)
			assert.Equal(t, http.StatusOK, rootRec.Code)
		})
	}

	for _, path := range []string{
		"/api/log/self",
		"/api/data/self",
		"/api/data/flow/self",
		"/api/mj/self",
		"/api/task/self",
	} {
		t.Run("admin-self "+path, func(t *testing.T) {
			adminReq := httptest.NewRequest(http.MethodGet, path, nil)
			adminReq.Header.Set("Authorization", "Bearer "+adminToken)
			adminRec := httptest.NewRecorder()
			engine.ServeHTTP(adminRec, adminReq)
			assert.Equal(t, http.StatusOK, adminRec.Code)
		})
	}

	// A supplier reads the logs and usage of its own account, not the other
	// global log and data routes. The same holds for a token that kept log:read from a former role.
	var admin model.User
	require.NoError(t, model.DB.Where("username = ?", "p1-admin").First(&admin).Error)
	require.NoError(t, model.DB.Create(&[]model.Log{
		{UserId: admin.Id, Username: "p1-admin", CreatedAt: time.Now().Unix(), Type: model.LogTypeConsume, ChannelId: 9, Quota: 3, RequestId: "own-test"},
		{UserId: admin.Id + 1, Username: "p1-root", CreatedAt: time.Now().Unix(), Type: model.LogTypeConsume, ChannelId: 9, Quota: 7, RequestId: "root-test"},
	}).Error)
	require.NoError(t, model.CreateUserSession(&model.UserSession{
		SID: "sid-p1-admin", UserID: admin.Id, Version: 1, UserAuthVersion: admin.AuthVersion,
		Status: model.UserSessionStatusActive, RefreshHash: "placeholder", LoginMethod: "password",
		LastActiveAt: time.Now().Unix(), ExpiresAt: time.Now().Add(time.Hour).Unix(),
	}))
	adminJWT, _, err := service.IssueAccessToken(service.AuthIdentity{
		UserID: admin.Id, SessionID: "sid-p1-admin", UserAuthVersion: admin.AuthVersion, SessionVersion: 1,
	})
	require.NoError(t, err)
	require.NoError(t, model.DB.Create(&[]model.QuotaData{
		{UserID: admin.Id, Username: "p1-admin", ModelName: "own-model", CreatedAt: time.Now().Unix() - 60, Count: 1, Quota: 5},
		{UserID: admin.Id + 1, Username: "p1-root", ModelName: "root-model", CreatedAt: time.Now().Unix() - 60, Count: 1, Quota: 7},
	}).Error)
	get := func(path string, credential string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if credential != "" {
			req.Header.Set("Authorization", "Bearer "+credential)
		}
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		return rec
	}
	lists := []struct{ path, own, others string }{
		{"/api/log/?channel=9&username=p1-root", "own-test", "root-test"},
		{fmt.Sprintf("/api/data/?username=p1-root&start_timestamp=%d&end_timestamp=%d", time.Now().Unix()-3600, time.Now().Unix()+60), "own-model", "root-model"},
		{"/api/user/", "p1-admin", "p1-root"},
		{"/api/log/stat?username=p1-%25", `"quota":3`, `"quota":10`},
	}
	commonToken := issueToken("p1-common", common.RoleCommonUser, []string{"log:read", "usage:read", "user:read"})
	usageToken := issueToken("p1-usage", common.RoleAdminUser, []string{"usage:read"})
	for _, list := range lists {
		assert.Equal(t, http.StatusUnauthorized, get(list.path, "").Code, list.path)
		assert.Equal(t, http.StatusForbidden, get(list.path, commonToken).Code, list.path)
		assert.Equal(t, http.StatusForbidden, get(list.path, usageToken).Code, list.path)
		for _, credential := range []string{adminJWT, adminToken} {
			rec := get(list.path, credential)
			assert.Equal(t, http.StatusOK, rec.Code, list.path)
			assert.Contains(t, rec.Body.String(), list.own)
			assert.NotContains(t, rec.Body.String(), list.others)
		}
		rootRec := get(list.path, rootToken)
		assert.Equal(t, http.StatusOK, rootRec.Code, list.path)
		assert.Contains(t, rootRec.Body.String(), list.others)
	}
	for _, path := range []string{"/api/log/search", "/api/log/export", "/api/data/users", "/api/data/flow"} {
		assert.Equal(t, http.StatusForbidden, get(path, adminJWT).Code, path)
	}

	// Admin PAT catalog must not expose Root-only log:read scope.
	adminResources := map[string]bool{}
	for _, group := range service.AccessTokenCatalog(1, common.RoleAdminUser) {
		for _, res := range group.Resources {
			adminResources[res.Resource] = true
		}
	}
	assert.False(t, adminResources["log"])
}

func TestP2GlobalConfigAndChannelDeleteRequireRoot(t *testing.T) {
	setupRelayRouterTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(
		&model.UserAccessToken{}, &model.UserAccessTokenRestriction{},
		&model.AuditLog{},
		&model.Model{},
		&model.Vendor{},
		&model.PrefillGroup{},
	))
	engine := gin.New()
	SetApiRouter(engine)

	issueToken := func(username string, role int, scopes []string) string {
		user := model.User{
			Username: username,
			AffCode:  username,
			Role:     role,
			Group:    "default",
			Status:   common.UserStatusEnabled,
		}
		require.NoError(t, model.DB.Create(&user).Error)
		suffix, err := common.GenerateRandomCharsKey(43)
		require.NoError(t, err)
		raw := model.AccessTokenPrefix + suffix
		token := model.UserAccessToken{
			Name:      username,
			TokenHash: model.AccessTokenFingerprint(raw),
			TokenHint: model.AccessTokenHint(raw),
		}
		require.NoError(t, token.SetScopes(scopes))
		require.NoError(t, model.CreateUserAccessToken(user.Id, &token, service.AccessTokenMaxPerUser))
		return raw
	}

	allScopes := []string{
		"model:read", "model:write",
		"deployment:read", "deployment:write",
		"group:read", "group:write",
		"channel:sensitive_write",
	}
	adminToken := issueToken("p2-admin", common.RoleAdminUser, allScopes)
	rootToken := issueToken("p2-root", common.RoleRootUser, allScopes)

	for _, tc := range []struct {
		method string
		path   string
		rootOK bool
	}{
		{http.MethodGet, "/api/models/", true},
		{http.MethodGet, "/api/vendors/", true},
		{http.MethodGet, "/api/deployments/settings", true},
		{http.MethodPost, "/api/prefill_group/", false},
		{http.MethodPut, "/api/prefill_group/", false},
		{http.MethodDelete, "/api/prefill_group/1", false},
		{http.MethodDelete, "/api/channel/1", false},
		{http.MethodPost, "/api/channel/batch", false},
	} {
		t.Run("root-only "+tc.method+" "+tc.path, func(t *testing.T) {
			unauthRec := httptest.NewRecorder()
			engine.ServeHTTP(unauthRec, httptest.NewRequest(tc.method, tc.path, nil))
			assert.Equal(t, http.StatusUnauthorized, unauthRec.Code)

			adminReq := httptest.NewRequest(tc.method, tc.path, nil)
			adminReq.Header.Set("Authorization", "Bearer "+adminToken)
			adminRec := httptest.NewRecorder()
			engine.ServeHTTP(adminRec, adminReq)
			assert.Equal(t, http.StatusForbidden, adminRec.Code)

			if tc.rootOK {
				rootReq := httptest.NewRequest(tc.method, tc.path, nil)
				rootReq.Header.Set("Authorization", "Bearer "+rootToken)
				rootRec := httptest.NewRecorder()
				engine.ServeHTTP(rootRec, rootReq)
				assert.Equal(t, http.StatusOK, rootRec.Code)
			}
		})
	}

	// Admin must retain read access to prefill groups for channel configuration.
	prefillReq := httptest.NewRequest(http.MethodGet, "/api/prefill_group/", nil)
	prefillReq.Header.Set("Authorization", "Bearer "+adminToken)
	prefillRec := httptest.NewRecorder()
	engine.ServeHTTP(prefillRec, prefillReq)
	assert.Equal(t, http.StatusOK, prefillRec.Code)

	// Admin PAT catalog must not expose Root-only model or deployment scopes.
	adminResources := map[string]bool{}
	for _, group := range service.AccessTokenCatalog(1, common.RoleAdminUser) {
		for _, res := range group.Resources {
			adminResources[res.Resource] = true
		}
	}
	assert.False(t, adminResources["model"])
	assert.False(t, adminResources["deployment"])
	assert.True(t, adminResources["group"])
}

func TestP3OpsAndAuditRoutesRequireRoot(t *testing.T) {
	setupRelayRouterTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(
		&model.UserAccessToken{}, &model.UserAccessTokenRestriction{},
		&model.AuditLog{},
		&model.CasbinRule{},
	))
	require.NoError(t, authz.Init(model.DB))
	prevLogDB := model.LOG_DB
	model.LOG_DB = model.DB
	t.Cleanup(func() { model.LOG_DB = prevLogDB })

	engine := gin.New()
	SetApiRouter(engine)

	issueToken := func(username string, role int, scopes []string) (int, string) {
		user := model.User{
			Username: username,
			AffCode:  username,
			Role:     role,
			Group:    "default",
			Status:   common.UserStatusEnabled,
		}
		require.NoError(t, model.DB.Create(&user).Error)
		suffix, err := common.GenerateRandomCharsKey(43)
		require.NoError(t, err)
		raw := model.AccessTokenPrefix + suffix
		token := model.UserAccessToken{
			Name:      username,
			TokenHash: model.AccessTokenFingerprint(raw),
			TokenHint: model.AccessTokenHint(raw),
		}
		require.NoError(t, token.SetScopes(scopes))
		require.NoError(t, model.CreateUserAccessToken(user.Id, &token, service.AccessTokenMaxPerUser))
		return user.Id, raw
	}

	allScopes := []string{
		"log:read",
		"user:read", "user:write",
		"usage:read",
		"group:read", "group:write",
		service.AccessTokenScopeOf(authz.AuditRead),
	}
	adminID, adminToken := issueToken("p3-admin", common.RoleAdminUser, allScopes)
	_, rootToken := issueToken("p3-root", common.RoleRootUser, allScopes)
	// Even with a stale Casbin audit:read grant, non-Root Admin must be rejected by RootAuth and PAT catalog.
	// A supplier granted sub-account management still cannot hand it to a token.
	require.NoError(t, authz.SetUserPermissions(adminID, authz.PermissionsMap{
		authz.ResourceAudit:      {authz.ActionRead: true},
		authz.ResourceSubAccount: {authz.ActionManage: true},
	}))

	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/status/test"},
		{http.MethodGet, "/api/log/channel_affinity_usage_cache?rule_name=test&key_fp=fp"},
		{http.MethodGet, "/api/authz/catalog"},
		{http.MethodGet, "/api/audit"},
	} {
		t.Run("root-only "+tc.method+" "+tc.path, func(t *testing.T) {
			unauthRec := httptest.NewRecorder()
			engine.ServeHTTP(unauthRec, httptest.NewRequest(tc.method, tc.path, nil))
			assert.Equal(t, http.StatusUnauthorized, unauthRec.Code)

			adminReq := httptest.NewRequest(tc.method, tc.path, nil)
			adminReq.Header.Set("Authorization", "Bearer "+adminToken)
			adminRec := httptest.NewRecorder()
			engine.ServeHTTP(adminRec, adminReq)
			assert.Equal(t, http.StatusForbidden, adminRec.Code)

			rootReq := httptest.NewRequest(tc.method, tc.path, nil)
			rootReq.Header.Set("Authorization", "Bearer "+rootToken)
			rootRec := httptest.NewRecorder()
			engine.ServeHTTP(rootRec, rootReq)
			assert.Equal(t, http.StatusOK, rootRec.Code)
		})
	}

	// Admin must retain access to own audit logs.
	selfAuditReq := httptest.NewRequest(http.MethodGet, "/api/audit/self", nil)
	selfAuditReq.Header.Set("Authorization", "Bearer "+adminToken)
	selfAuditRec := httptest.NewRecorder()
	engine.ServeHTTP(selfAuditRec, selfAuditReq)
	assert.Equal(t, http.StatusOK, selfAuditRec.Code)

	// Admin PAT catalog must exclude user:*, group:write, and audit:read, while keeping group:read.
	adminScopes := map[string]bool{}
	for _, group := range service.AccessTokenCatalog(adminID, common.RoleAdminUser) {
		for _, res := range group.Resources {
			for _, action := range res.Actions {
				adminScopes[res.Resource+":"+action.Action] = true
			}
		}
	}
	assert.False(t, adminScopes["user:read"])
	assert.False(t, adminScopes["user:write"])
	assert.False(t, adminScopes["group:write"])
	assert.False(t, adminScopes[service.AccessTokenScopeOf(authz.AuditRead)])
	assert.False(t, adminScopes[service.AccessTokenScopeOf(authz.SubAccountManage)])
	assert.True(t, adminScopes["group:read"])

	// Admin cannot mint PATs with Root-only scopes.
	for _, scope := range []string{"user:read", "user:write", "group:write", service.AccessTokenScopeOf(authz.AuditRead), service.AccessTokenScopeOf(authz.SubAccountManage)} {
		_, err := service.NormalizeAccessTokenScopes(adminID, common.RoleAdminUser, []string{scope})
		assert.ErrorIs(t, err, service.ErrAccessTokenScopeForbidden, "admin must not grant %s", scope)
	}
	granted, err := service.NormalizeAccessTokenScopes(adminID, common.RoleAdminUser, []string{"group:read"})
	require.NoError(t, err)
	assert.Equal(t, []string{"group:read"}, granted)

	// Root retains full grantability for user:*, group:write, and audit:read.
	rootGranted, err := service.NormalizeAccessTokenScopes(1, common.RoleRootUser, []string{
		"user:read", "user:write", "group:read", "group:write", service.AccessTokenScopeOf(authz.AuditRead),
	})
	require.NoError(t, err)
	assert.Len(t, rootGranted, 5)

	// Admin PAT catalog must exclude channel:secret_view even if an explicit Casbin override exists.
	require.NoError(t, authz.SetUserPermissions(adminID, authz.PermissionsMap{
		authz.ResourceChannel: {authz.ActionSecretView: true},
	}))
	_, err = service.NormalizeAccessTokenScopes(adminID, common.RoleAdminUser, []string{service.AccessTokenScopeOf(authz.ChannelSecretView)})
	assert.ErrorIs(t, err, service.ErrAccessTokenScopeForbidden)

	// /api/data/downstreams requires Root + log:read; /api/data/channel-totals requires Admin + channel:read.
	commonID, commonToken := issueToken("p3-common", common.RoleCommonUser, []string{"usage:read", "log:read", "channel:read"})
	_ = commonID
	downstreamsAdminReq := httptest.NewRequest(http.MethodGet, "/api/data/downstreams?start_timestamp=1&end_timestamp=2", nil)
	downstreamsAdminReq.Header.Set("Authorization", "Bearer "+adminToken)
	downstreamsAdminRec := httptest.NewRecorder()
	engine.ServeHTTP(downstreamsAdminRec, downstreamsAdminReq)
	assert.Equal(t, http.StatusForbidden, downstreamsAdminRec.Code)

	totalsCommonReq := httptest.NewRequest(http.MethodGet, "/api/data/channel-totals", nil)
	totalsCommonReq.Header.Set("Authorization", "Bearer "+commonToken)
	totalsCommonRec := httptest.NewRecorder()
	engine.ServeHTTP(totalsCommonRec, totalsCommonReq)
	assert.Equal(t, http.StatusForbidden, totalsCommonRec.Code)
}

func TestAPITokenAndPlaygroundRoutesRequireRoot(t *testing.T) {
	require.NoError(t, i18n.Init())
	setupRelayRouterTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(
		&model.UserAccessToken{}, &model.UserAccessTokenRestriction{},
		&model.UserSession{},
		&model.AuditLog{},
		&model.CasbinRule{},
	))
	require.NoError(t, authz.Init(model.DB))
	prevLogDB := model.LOG_DB
	model.LOG_DB = model.DB
	t.Cleanup(func() { model.LOG_DB = prevLogDB })

	engine := gin.New()
	SetApiRouter(engine)
	SetRelayRouter(engine)

	issueCredentials := func(username string, role int, scopes []string) (int, string, string) {
		user := model.User{
			Username:    username,
			AffCode:     username,
			Role:        role,
			Group:       "default",
			Status:      common.UserStatusEnabled,
			AuthVersion: 1,
		}
		require.NoError(t, model.DB.Create(&user).Error)

		suffix, err := common.GenerateRandomCharsKey(43)
		require.NoError(t, err)
		rawPAT := model.AccessTokenPrefix + suffix
		pat := model.UserAccessToken{
			Name:      username,
			TokenHash: model.AccessTokenFingerprint(rawPAT),
			TokenHint: model.AccessTokenHint(rawPAT),
		}
		require.NoError(t, pat.SetScopes(scopes))
		require.NoError(t, model.CreateUserAccessToken(user.Id, &pat, service.AccessTokenMaxPerUser))

		session := &model.UserSession{
			SID:             "sid-" + username,
			UserID:          user.Id,
			Version:         1,
			UserAuthVersion: 1,
			Status:          model.UserSessionStatusActive,
			RefreshHash:     "placeholder",
			LoginMethod:     "password",
			LastActiveAt:    time.Now().Unix(),
			ExpiresAt:       time.Now().Add(time.Hour).Unix(),
		}
		require.NoError(t, model.CreateUserSession(session))
		jwt, _, err := service.IssueAccessToken(service.AuthIdentity{
			UserID:          user.Id,
			SessionID:       session.SID,
			UserAuthVersion: 1,
			SessionVersion:  1,
		})
		require.NoError(t, err)
		return user.Id, rawPAT, jwt
	}

	apiKeyScopes := []string{"api_key:read", "api_key:write", "api_key:reveal"}
	commonID, commonPAT, commonJWT := issueCredentials("token-common", common.RoleCommonUser, apiKeyScopes)
	adminID, adminPAT, adminJWT := issueCredentials("token-admin", common.RoleAdminUser, apiKeyScopes)
	rootID, rootPAT, rootJWT := issueCredentials("token-root", common.RoleRootUser, apiKeyScopes)

	rootAPIKey := &model.Token{
		UserId:         rootID,
		Name:           "root-key",
		Key:            "root-test-key-secret-value",
		Status:         common.TokenStatusEnabled,
		ExpiredTime:    -1,
		UnlimitedQuota: true,
		Group:          "default",
	}
	require.NoError(t, model.DB.Create(rootAPIKey).Error)
	tokenIDStr := strconv.Itoa(rootAPIKey.Id)

	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/api/token/", ""},
		{http.MethodGet, "/api/token/search?keyword=root", ""},
		{http.MethodGet, "/api/token/auto-groups", ""},
		{http.MethodGet, "/api/token/" + tokenIDStr, ""},
		{http.MethodPost, "/api/token/", `{"name":"created-by-test","expired_time":-1,"unlimited_quota":true}`},
		{http.MethodPut, "/api/token/", `{"id":` + tokenIDStr + `,"name":"root-key-renamed","expired_time":-1,"unlimited_quota":true,"group":"default"}`},
		{http.MethodPost, "/api/token/" + tokenIDStr + "/key", ""},
		{http.MethodPost, "/api/token/batch/keys", `{"ids":[` + tokenIDStr + `]}`},
		{http.MethodPost, "/api/token/batch", `{"ids":[999999]}`},
		{http.MethodDelete, "/api/token/999999", ""},
	} {
		t.Run("token root-only "+tc.method+" "+tc.path, func(t *testing.T) {
			send := func(auth string) *httptest.ResponseRecorder {
				req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
				if tc.body != "" {
					req.Header.Set("Content-Type", "application/json")
				}
				if auth != "" {
					req.Header.Set("Authorization", "Bearer "+auth)
				}
				rec := httptest.NewRecorder()
				engine.ServeHTTP(rec, req)
				return rec
			}

			assert.Equal(t, http.StatusUnauthorized, send("").Code)
			assert.Equal(t, http.StatusForbidden, send(commonJWT).Code)
			assert.Equal(t, http.StatusForbidden, send(commonPAT).Code)
			assert.Equal(t, http.StatusForbidden, send(adminJWT).Code)
			assert.Equal(t, http.StatusForbidden, send(adminPAT).Code)
			assert.Equal(t, http.StatusOK, send(rootPAT).Code)
		})
	}

	t.Run("playground requires root browser session", func(t *testing.T) {
		sendPlayground := func(auth string) *httptest.ResponseRecorder {
			req := httptest.NewRequest(http.MethodPost, "/pg/chat/completions", strings.NewReader(`{"model":"gpt-4o-mini","messages":[{"role":"user","content":"hi"}]}`))
			req.Header.Set("Content-Type", "application/json")
			if auth != "" {
				req.Header.Set("Authorization", "Bearer "+auth)
			}
			rec := httptest.NewRecorder()
			engine.ServeHTTP(rec, req)
			return rec
		}

		assert.Equal(t, http.StatusUnauthorized, sendPlayground("").Code)
		assert.Equal(t, http.StatusForbidden, sendPlayground(commonJWT).Code)
		assert.Equal(t, http.StatusForbidden, sendPlayground(adminJWT).Code)
		assert.Equal(t, http.StatusForbidden, sendPlayground(rootPAT).Code)

		rootRec := sendPlayground(rootJWT)
		assert.NotEqual(t, http.StatusUnauthorized, rootRec.Code)
		assert.NotEqual(t, http.StatusForbidden, rootRec.Code)
	})

	t.Run("api_key PAT scopes are only grantable by root", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			userID int
			role   int
		}{
			{"common user", commonID, common.RoleCommonUser},
			{"admin user", adminID, common.RoleAdminUser},
		} {
			resources := map[string]bool{}
			for _, group := range service.AccessTokenCatalog(tc.userID, tc.role) {
				for _, res := range group.Resources {
					resources[res.Resource] = true
				}
			}
			assert.False(t, resources["api_key"], "%s catalog must exclude api_key", tc.name)
			for _, scope := range apiKeyScopes {
				_, err := service.NormalizeAccessTokenScopes(tc.userID, tc.role, []string{scope})
				assert.ErrorIs(t, err, service.ErrAccessTokenScopeForbidden, "%s must not grant %s", tc.name, scope)
			}
		}

		granted, err := service.NormalizeAccessTokenScopes(rootID, common.RoleRootUser, apiKeyScopes)
		require.NoError(t, err)
		assert.Len(t, granted, 3)
	})
}

func TestAnonymousProbeMonitorRecordsScansOnce(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousLogDB := model.LOG_DB
	model.LOG_DB = nil
	var events []model.AuditLog
	model.RegisterAuditLogHook(func(entry model.AuditLog) { events = append(events, entry) })
	t.Cleanup(func() {
		model.RegisterAuditLogHook(nil)
		model.LOG_DB = previousLogDB
	})

	engine := gin.New()
	engine.Use(middleware.AnonymousProbeMonitor())
	engine.GET("/api/item/:id", func(c *gin.Context) { c.Status(http.StatusUnauthorized) })
	engine.GET("/api/member/:id/:page", func(c *gin.Context) {
		c.Set("id", 10)
		c.Status(http.StatusForbidden)
	})
	send := func(ip, path string) {
		request := httptest.NewRequest(http.MethodGet, path, nil)
		request.RemoteAddr = ip + ":1234"
		engine.ServeHTTP(httptest.NewRecorder(), request)
	}
	for i := range 40 {
		send("203.0.113.61", fmt.Sprintf("/api/item/%d", i))
		send("203.0.113.61", fmt.Sprintf("/api/member/%d/%d", i, i))
		send("203.0.113.61", fmt.Sprintf("/page/%d", i))
	}
	assert.Empty(t, events, "one route, signed-in callers and pages are not a scan")
	for i := range 40 {
		send("203.0.113.61", fmt.Sprintf("/api/unknown-%d?token=secret", i))
	}
	require.Len(t, events, 1)
	assert.Equal(t, model.AuditActionAnonymousProbe, events[0].Action)
	assert.Equal(t, model.AuditSeverityHigh, events[0].Severity)
	assert.Equal(t, "203.0.113.61", events[0].Ip)
	assert.NotContains(t, events[0].Content+fmt.Sprint(events[0].Other.Op.Params), "secret")
}
