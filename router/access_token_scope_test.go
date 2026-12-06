package router

import (
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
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
	"GET /api/user/groups",

	// Anonymous account entry points.
	"GET /api/verification",
	"GET /api/reset_password",
	"POST /api/user/reset",
	"POST /api/user/register",
	"GET /api/user/login/encryption-key",
	"POST /api/user/login",
	"POST /api/user/login/2fa",
	"POST /api/user/login/verify",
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
	require.NoError(t, model.DB.AutoMigrate(&model.UserAccessToken{}, &model.AuditLog{}, &model.PerfMetric{}))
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
		&model.UserAccessToken{},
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
		{http.MethodGet, "/api/user/", true},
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
		&model.UserAccessToken{},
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

	adminToken := issueToken("p1-admin", common.RoleAdminUser, []string{"log:read", "usage:read"})
	rootToken := issueToken("p1-root", common.RoleRootUser, []string{"log:read", "usage:read"})

	for _, path := range []string{
		"/api/log/",
		"/api/log/stat",
		"/api/log/search",
		"/api/log/export",
		"/api/data/",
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
		&model.UserAccessToken{},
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
		&model.UserAccessToken{},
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
	require.NoError(t, authz.SetUserPermissions(adminID, authz.PermissionsMap{authz.ResourceAudit: {authz.ActionRead: true}}))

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
	assert.True(t, adminScopes["group:read"])

	// Admin cannot mint PATs with Root-only scopes.
	for _, scope := range []string{"user:read", "user:write", "group:write", service.AccessTokenScopeOf(authz.AuditRead)} {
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
