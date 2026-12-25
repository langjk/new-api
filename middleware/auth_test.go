package middleware

import (
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupDashboardAuthMiddlewareTest(t *testing.T) {
	t.Helper()
	previousDB := model.DB
	previousLogDB := model.LOG_DB
	previousType := common.MainDatabaseType()
	previousRedis := common.RedisEnabled
	previousSecret := common.SessionSecret
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.UserSession{}, &model.AuditLog{}, &model.UserAccessToken{}, &model.UserAccessTokenRestriction{}, &model.Option{}))
	model.DB = db
	model.LOG_DB = db
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	common.RedisEnabled = false
	common.SessionSecret = "middleware-auth-test-secret"
	require.NoError(t, model.EnsureLegacyAccessTokenRetireAt(time.Now().Unix()))
	t.Cleanup(func() {
		model.DB = previousDB
		model.LOG_DB = previousLogDB
		common.SetMainDatabaseType(previousType)
		common.RedisEnabled = previousRedis
		common.SessionSecret = previousSecret
	})
}

func issueExpiredDashboardAccessToken(t *testing.T, identity service.AuthIdentity) string {
	t.Helper()
	claims := jwt.MapClaims{
		"iss":       "new-api",
		"aud":       []string{"new-api-dashboard"},
		"sub":       fmt.Sprintf("%d", identity.UserID),
		"token_use": "access",
		"sid":       identity.SessionID,
		"uv":        identity.UserAuthVersion,
		"sv":        identity.SessionVersion,
		"exp":       time.Now().Add(-time.Minute).Unix(),
		"nbf":       time.Now().Add(-2 * time.Minute).Unix(),
		"iat":       time.Now().Add(-2 * time.Minute).Unix(),
	}
	mac := hmac.New(sha256.New, []byte(common.SessionSecret))
	_, err := mac.Write([]byte("new-api/auth/access/v1"))
	require.NoError(t, err)
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(mac.Sum(nil))
	require.NoError(t, err)
	return token
}

func tamperDashboardToken(token string) string {
	tamperAt := len(token) - 2
	replacement := "x"
	if token[tamperAt] == 'x' {
		replacement = "y"
	}
	return token[:tamperAt] + replacement + token[tamperAt+1:]
}

func createMiddlewarePATUser(t *testing.T, username, token string) *model.User {
	t.Helper()
	user := &model.User{
		Username: username, Password: "password-placeholder", Role: common.RoleCommonUser,
		Status: common.UserStatusEnabled, Group: "default", AccessToken: &token, AuthVersion: 1,
		AffCode: "middleware-aff-" + username,
	}
	require.NoError(t, model.DB.Create(user).Error)
	return user
}

// Read-only API key routes (/api/usage/token, /api/log/token) are called by
// scripts, not the web console, so their errors are translated by the backend
// in the language the request asks for.
func TestTokenAuthReadOnlyTranslatesErrors(t *testing.T) {
	require.NoError(t, i18n.Init())
	for _, tc := range []struct {
		acceptLanguage string
		want           string
	}{
		{"zh-CN", "未提供令牌"},
		{"en-US", "Token not provided"},
	} {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/log/token", nil)
		c.Request.Header.Set("Accept-Language", tc.acceptLanguage)
		TokenAuthReadOnly()(c)
		assert.True(t, c.IsAborted(), tc.acceptLanguage)
		assert.Equal(t, http.StatusUnauthorized, recorder.Code, tc.acceptLanguage)
		assert.JSONEq(t, `{"success":false,"message":"`+tc.want+`"}`, recorder.Body.String(), tc.acceptLanguage)
	}
}

func TestUserAuthAllowsOpaqueDottedPAT(t *testing.T) {
	setupDashboardAuthMiddlewareTest(t)
	user := createMiddlewarePATUser(t, "dotted-pat-user", "opaque.key.with-dots")
	router := gin.New()
	router.GET("/protected", UserAuth(), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"id": c.GetInt("id")})
	})
	request := httptest.NewRequest(http.MethodGet, "/protected", nil)
	request.Header.Set("Authorization", "Bearer opaque.key.with-dots")
	response := httptest.NewRecorder()

	router.ServeHTTP(response, request)

	assert.Equal(t, http.StatusOK, response.Code)
	var body struct {
		ID int `json:"id"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &body))
	assert.Equal(t, user.Id, body.ID)
}

func TestUserAuthNeverFallsBackForRecognizedInvalidInternalJWT(t *testing.T) {
	setupDashboardAuthMiddlewareTest(t)
	identity := service.AuthIdentity{UserID: 42, SessionID: "session-42", UserAuthVersion: 1, SessionVersion: 1}
	token, _, err := service.IssueAccessToken(identity)
	require.NoError(t, err)
	tampered := tamperDashboardToken(token)
	createMiddlewarePATUser(t, "jwt-fallback-user", tampered)
	router := gin.New()
	router.GET("/protected", UserAuth(), func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})
	request := httptest.NewRequest(http.MethodGet, "/protected", nil)
	request.Header.Set("Authorization", "Bearer "+tampered)
	response := httptest.NewRecorder()

	router.ServeHTTP(response, request)

	assert.Equal(t, http.StatusUnauthorized, response.Code)
	assert.Contains(t, response.Body.String(), "AUTH_UNAUTHORIZED")
}

func TestDashboardAuthRejectsRedisRoleTampering(t *testing.T) {
	for _, role := range []int{common.RoleCommonUser, common.RoleAdminUser, common.RoleRootUser} {
		t.Run(fmt.Sprintf("role_%d", role), func(t *testing.T) {
			setupDashboardAuthMiddlewareTest(t)
			gin.SetMode(gin.TestMode)
			_, redisClient := useRateLimitMiniRedis(t)
			legacy := "cache-integrity-legacy"
			user := createMiddlewarePATUser(t, "cache-integrity", legacy)
			require.NoError(t, model.DB.Model(user).Update("role", role).Error)
			bundle, err := service.CreateLoginSession(user.Id, "password", "127.0.0.1", "cache-integrity-test")
			require.NoError(t, err)
			pat, _ := createMiddlewareScopedToken(t, user.Id, 0, "profile:read", "user:read")

			router := gin.New()
			router.GET("/api/perf-metrics", RootAuth(), func(c *gin.Context) { c.Status(http.StatusNoContent) })
			router.GET("/api/user/", AdminAuth(), func(c *gin.Context) { c.Status(http.StatusNoContent) })
			showIdentity := func(c *gin.Context) {
				c.JSON(http.StatusOK, gin.H{"id": c.GetInt("id"), "role": c.GetInt("role")})
			}
			router.GET("/api/user/self", UserAuth(), showIdentity)
			router.GET("/api/pricing", TryUserAuth(), showIdentity)
			rootStatus, adminStatus := http.StatusForbidden, http.StatusForbidden
			if role == common.RoleRootUser {
				rootStatus = http.StatusNoContent
			}
			if role >= common.RoleAdminUser {
				adminStatus = http.StatusNoContent
			}
			for _, credential := range []struct{ name, raw string }{
				{name: "login JWT", raw: bundle.AccessToken},
				{name: "scoped PAT", raw: pat},
				{name: "legacy token", raw: legacy},
			} {
				t.Run(credential.name, func(t *testing.T) {
					cacheKey := fmt.Sprintf("user:%d", user.Id)
					require.NoError(t, redisClient.HSet(t.Context(), cacheKey, "Role", role).Err())
					response := middlewareBearerRequest(router, "/api/perf-metrics", credential.raw)
					require.Equal(t, rootStatus, response.Code, response.Body.String())
					response = middlewareBearerRequest(router, "/api/user/", credential.raw)
					require.Equal(t, adminStatus, response.Code, response.Body.String())

					require.NoError(t, redisClient.HSet(t.Context(), cacheKey, "Role", common.RoleRootUser).Err())
					response = middlewareBearerRequest(router, "/api/perf-metrics", credential.raw)
					assert.Equal(t, rootStatus, response.Code, response.Body.String())
					response = middlewareBearerRequest(router, "/api/user/", credential.raw)
					assert.Equal(t, adminStatus, response.Code, response.Body.String())
					for _, path := range []string{"/api/user/self", "/api/pricing"} {
						response = middlewareBearerRequest(router, path, credential.raw)
						require.Equal(t, http.StatusOK, response.Code, response.Body.String())
						var body struct {
							ID   int `json:"id"`
							Role int `json:"role"`
						}
						require.NoError(t, common.Unmarshal(response.Body.Bytes(), &body))
						assert.Equal(t, user.Id, body.ID, path)
						assert.Equal(t, role, body.Role, path)
					}
				})
			}
			stored, err := model.GetUserById(user.Id, false)
			require.NoError(t, err)
			assert.Equal(t, role, stored.Role)
			if role == common.RoleCommonUser {
				const callbackName = "test:dashboard-auth-user-read-failure"
				require.NoError(t, model.DB.Callback().Query().Before("gorm:query").Register(callbackName, func(tx *gorm.DB) {
					if tx.Statement.Table == "users" {
						tx.AddError(errors.New("forced user database read failure"))
					}
				}))
				t.Cleanup(func() { model.DB.Callback().Query().Remove(callbackName) })
				response := middlewareBearerRequest(router, "/api/user/self", bundle.AccessToken)
				assert.Equal(t, http.StatusOK, response.Code, "a valid cache hit must not query the user table")
				require.NoError(t, redisClient.HSet(t.Context(), fmt.Sprintf("user:%d", user.Id), "CacheMAC", "tampered", "Role", common.RoleRootUser).Err())
				response = middlewareBearerRequest(router, "/api/perf-metrics", bundle.AccessToken)
				assert.Equal(t, http.StatusInternalServerError, response.Code, response.Body.String())
				assert.Contains(t, response.Body.String(), "AUTH_INTERNAL_ERROR")
			}
		})
	}
}

func TestTryUserAuthCredentialClassification(t *testing.T) {
	setupDashboardAuthMiddlewareTest(t)
	gin.SetMode(gin.TestMode)

	patUser := createMiddlewarePATUser(t, "optional-pat-user", "optional.pat.with-dots")
	internalUser := createMiddlewarePATUser(t, "optional-session-user", "unrelated-pat")
	scopedPAT, _ := createMiddlewareScopedToken(t, patUser.Id, 0, "profile:read")
	now := time.Now().Unix()
	session := &model.UserSession{
		SID:             "optional-auth-session",
		UserID:          internalUser.Id,
		Version:         1,
		UserAuthVersion: internalUser.AuthVersion,
		Status:          model.UserSessionStatusActive,
		RefreshHash:     "refresh-hash",
		LoginMethod:     "password",
		LastActiveAt:    now,
		ExpiresAt:       now + 3600,
	}
	require.NoError(t, model.CreateUserSession(session))
	identity := service.AuthIdentity{
		UserID:          internalUser.Id,
		SessionID:       session.SID,
		UserAuthVersion: session.UserAuthVersion,
		SessionVersion:  session.Version,
	}
	accessToken, _, err := service.IssueAccessToken(identity)
	require.NoError(t, err)
	require.NoError(t, model.DB.AutoMigrate(&model.AuthFlow{}))
	binding, err := service.BindVerificationOperation(service.VerificationOperation{Scope: "channel.key.read", Context: []byte(`{"channel_id":123}`)})
	require.NoError(t, err)
	securityProof, _, err := service.IssueSecurityProof(identity, "2fa", binding)
	require.NoError(t, err)
	externalToken, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"iss": "external-issuer",
		"aud": "external-audience",
		"exp": time.Now().Add(time.Minute).Unix(),
	}).SignedString([]byte("external-secret"))
	require.NoError(t, err)

	router := gin.New()
	router.GET("/optional", TryUserAuth(), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"id":               c.GetInt("id"),
			"use_access_token": c.GetBool("use_access_token"),
		})
	})

	tests := []struct {
		name          string
		token         string
		wantStatus    int
		wantUserID    int
		wantPAT       bool
		wantErrorCode string
	}{
		{name: "no authorization header", wantStatus: http.StatusOK},
		{name: "opaque unmatched credential", token: "opaque-relay-key", wantStatus: http.StatusOK},
		{name: "dotted unmatched credential", token: "ordinary.key.with-dots", wantStatus: http.StatusOK},
		{name: "third party jwt", token: externalToken, wantStatus: http.StatusOK},
		{name: "valid pat", token: "optional.pat.with-dots", wantStatus: http.StatusOK, wantUserID: patUser.Id, wantPAT: true},
		{name: "scoped pat outside its grant stays anonymous", token: scopedPAT, wantStatus: http.StatusOK},
		{name: "valid internal access jwt", token: accessToken, wantStatus: http.StatusOK, wantUserID: internalUser.Id},
		{name: "expired internal access jwt", token: issueExpiredDashboardAccessToken(t, identity), wantStatus: http.StatusUnauthorized, wantErrorCode: "AUTH_TOKEN_EXPIRED"},
		{name: "tampered internal access jwt", token: tamperDashboardToken(accessToken), wantStatus: http.StatusUnauthorized, wantErrorCode: "AUTH_UNAUTHORIZED"},
		{name: "security proof used as access", token: securityProof, wantStatus: http.StatusUnauthorized, wantErrorCode: "AUTH_UNAUTHORIZED"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/optional", nil)
			if test.token != "" {
				request.Header.Set("Authorization", "Bearer "+test.token)
			}
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			assert.Equal(t, test.wantStatus, response.Code)
			if test.wantErrorCode != "" {
				assert.Contains(t, response.Body.String(), test.wantErrorCode)
				return
			}
			var body struct {
				ID             int  `json:"id"`
				UseAccessToken bool `json:"use_access_token"`
			}
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &body))
			assert.Equal(t, test.wantUserID, body.ID)
			assert.Equal(t, test.wantPAT, body.UseAccessToken)
		})
	}

	requiredRouter := gin.New()
	requiredRouter.GET("/required", UserAuth(), func(c *gin.Context) { c.Status(http.StatusNoContent) })
	requiredRequest := httptest.NewRequest(http.MethodGet, "/required", nil)
	requiredRequest.Header.Set("Authorization", "Bearer ordinary-unmatched-key")
	requiredResponse := httptest.NewRecorder()
	requiredRouter.ServeHTTP(requiredResponse, requiredRequest)
	assert.Equal(t, http.StatusUnauthorized, requiredResponse.Code, "required dashboard authentication must not adopt optional-auth fallback semantics")

	var patUserQueries int
	forcedCacheError := errors.New("forced PAT user cache lookup failure")
	const callbackName = "test:optional-auth-pat-user-cache-failure"
	require.NoError(t, model.DB.Callback().Query().Before("gorm:query").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement.Table != "users" {
			return
		}
		patUserQueries++
		if patUserQueries == 2 {
			tx.AddError(forcedCacheError)
		}
	}))
	cacheFailureRequest := httptest.NewRequest(http.MethodGet, "/optional", nil)
	cacheFailureRequest.Header.Set("Authorization", "Bearer optional.pat.with-dots")
	cacheFailureResponse := httptest.NewRecorder()
	router.ServeHTTP(cacheFailureResponse, cacheFailureRequest)
	model.DB.Callback().Query().Remove(callbackName)
	assert.Equal(t, http.StatusInternalServerError, cacheFailureResponse.Code)
	assert.Contains(t, cacheFailureResponse.Body.String(), "AUTH_INTERNAL_ERROR")

	sqlDB, err := model.DB.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())
	databaseFailureRequest := httptest.NewRequest(http.MethodGet, "/optional", nil)
	databaseFailureRequest.Header.Set("Authorization", "Bearer database-failure-key")
	databaseFailureResponse := httptest.NewRecorder()
	router.ServeHTTP(databaseFailureResponse, databaseFailureRequest)
	assert.Equal(t, http.StatusInternalServerError, databaseFailureResponse.Code)
	assert.Contains(t, databaseFailureResponse.Body.String(), "AUTH_INTERNAL_ERROR")
}

// Self-deleting an account soft-deletes the user but leaves its API keys in
// place; those keys must be rejected as invalid, not as a database failure,
// including when Redis still held the owner from an earlier request.
func TestTokenAuthRejectsKeysOfDeletedUser(t *testing.T) {
	require.NoError(t, i18n.Init())
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/v1/chat/completions", TokenAuth(), func(c *gin.Context) { c.Status(http.StatusOK) })
	router.GET("/api/usage/token", TokenAuthReadOnly(), func(c *gin.Context) { c.Status(http.StatusOK) })
	request := func(path, key string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer sk-"+key)
		req.Header.Set("Accept-Language", "zh-CN")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		return response
	}

	for _, redisEnabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("redis=%t", redisEnabled), func(t *testing.T) {
			setupDashboardAuthMiddlewareTest(t)
			if redisEnabled {
				useRateLimitMiniRedis(t)
			}
			require.NoError(t, model.DB.AutoMigrate(&model.Token{}))
			t.Setenv("LOG_SQL_DSN", "")
			// Shares the main database and initializes its quoted column names,
			// which the API key lookup needs.
			require.NoError(t, model.InitLogDB())
			user := createMiddlewarePATUser(t, "deleted-key-owner", "deleted-key-owner-pat")
			key := "deletedownerkey0123456789abcdefghijklmnopqrstuvwx"
			require.NoError(t, model.DB.Create(&model.Token{
				UserId: user.Id, Key: key, Name: "owner key", Status: common.TokenStatusEnabled,
				ExpiredTime: -1, UnlimitedQuota: true,
			}).Error)

			for _, path := range []string{"/v1/chat/completions", "/api/usage/token"} {
				assert.Equal(t, http.StatusOK, request(path, key).Code, path)
			}
			_, err := model.DeleteUserById(user.Id)
			require.NoError(t, err)
			for _, path := range []string{"/v1/chat/completions", "/api/usage/token"} {
				response := request(path, key)
				assert.Equal(t, http.StatusUnauthorized, response.Code, path)
				assert.Contains(t, response.Body.String(), `"message":"无效的令牌`, path)
			}
		})
	}
}

func createMiddlewareScopedToken(t *testing.T, userID int, expiresAt int64, scopes ...string) (string, *model.UserAccessToken) {
	t.Helper()
	suffix, err := common.GenerateRandomCharsKey(43)
	require.NoError(t, err)
	raw := model.AccessTokenPrefix + suffix
	token := &model.UserAccessToken{Name: "middleware token", TokenHash: model.AccessTokenFingerprint(raw), TokenHint: model.AccessTokenHint(raw), ExpiresAt: expiresAt}
	require.NoError(t, token.SetScopes(scopes))
	require.NoError(t, model.CreateUserAccessToken(userID, token, service.AccessTokenMaxPerUser))
	return raw, token
}

func middlewareBearerRequest(router *gin.Engine, path, token string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, path, nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

func TestSupplierAdminRequestsAreAudited(t *testing.T) {
	setupDashboardAuthMiddlewareTest(t)
	gin.SetMode(gin.TestMode)
	supplierReadMu.Lock()
	supplierReadWindows = make(map[string]*supplierReadWindow)
	supplierReadMu.Unlock()

	supplier := createMiddlewarePATUser(t, "audited-supplier", "audited-supplier-legacy")
	require.NoError(t, model.DB.Model(supplier).Update("role", common.RoleAdminUser).Error)
	root := createMiddlewarePATUser(t, "audited-root", "audited-root-legacy")
	require.NoError(t, model.DB.Model(root).Update("role", common.RoleRootUser).Error)
	session := func(user *model.User) string {
		bundle, err := service.CreateLoginSession(user.Id, "password", "127.0.0.1", "supplier-audit-test")
		require.NoError(t, err)
		return bundle.AccessToken
	}
	supplierToken, rootToken := session(supplier), session(root)

	listFails := false
	router := gin.New()
	router.GET("/api/channel/", AdminAuth(), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"success": !listFails})
	})
	router.GET("/api/channel/:id", AdminAuth(), func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"success": true}) })
	router.GET("/api/user/self", UserAuth(), func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"success": true}) })
	actionsOf := func(userID int) []string {
		var audits []model.AuditLog
		require.NoError(t, model.LOG_DB.Where("user_id = ? AND category = ?", userID, model.AuditCategoryOperation).Order("id").Find(&audits).Error)
		actions := make([]string, 0, len(audits))
		for _, audit := range audits {
			actions = append(actions, audit.Action)
		}
		return actions
	}

	for _, path := range []string{"/api/channel/", "/api/channel/", "/api/channel/7", "/api/channel/7", "/api/user/self"} {
		require.Equal(t, http.StatusOK, middlewareBearerRequest(router, path, supplierToken).Code, path)
	}
	listFails = true
	require.Equal(t, http.StatusOK, middlewareBearerRequest(router, "/api/channel/", supplierToken).Code)
	assert.Equal(t, []string{"channel.list", "channel.view", "channel.view", "read", "channel.list"}, actionsOf(supplier.Id),
		"a repeated list read is written once per window, object reads and failed reads every time")

	var failedList model.AuditLog
	require.NoError(t, model.LOG_DB.Where("user_id = ? AND action = ?", supplier.Id, "channel.list").Order("id desc").First(&failedList).Error)
	assert.False(t, failedList.Success)
	assert.Equal(t, common.RoleAdminUser, failedList.ActorRole)

	require.Equal(t, http.StatusOK, middlewareBearerRequest(router, "/api/channel/", rootToken).Code)
	assert.Empty(t, actionsOf(root.Id), "root reads are not written by the supplier audit")
}

func TestRootSecurityCooldownBlocksWrites(t *testing.T) {
	setupDashboardAuthMiddlewareTest(t)
	gin.SetMode(gin.TestMode)

	userWithRole := func(username string, role int, cooldownAge time.Duration) string {
		user := createMiddlewarePATUser(t, username, username+"-legacy")
		require.NoError(t, model.DB.Model(user).Update("role", role).Error)
		require.NoError(t, model.LOG_DB.Create(&model.AuditLog{
			EventId: common.NewRequestId(), UserId: user.Id, ActorRole: role, CreatedAt: time.Now().Add(-cooldownAge).Unix(),
			Severity: model.AuditSeverityCritical, Action: model.AuditActionRootCooldown,
		}).Error)
		bundle, err := service.CreateLoginSession(user.Id, "password", "127.0.0.1", "root-cooldown-test")
		require.NoError(t, err)
		return bundle.AccessToken
	}
	coolingRoot := userWithRole("cooling-root", common.RoleRootUser, time.Minute)
	cooledRoot := userWithRole("cooled-root", common.RoleRootUser, 31*time.Minute)
	supplier := userWithRole("cooldown-supplier", common.RoleAdminUser, time.Minute)

	ok := func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"success": true}) }
	router := gin.New()
	router.GET("/api/option/", RootAuth(), ok)
	router.PUT("/api/option/", RootAuth(), ok)
	router.POST("/api/channel/", AdminAuth(), ok)
	send := func(method, path, token string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, nil)
		request.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		return response
	}

	for _, test := range []struct {
		name, method, path, token string
		status                    int
	}{
		{name: "cooling root can still read", method: http.MethodGet, path: "/api/option/", token: coolingRoot, status: http.StatusOK},
		{name: "cooling root cannot write", method: http.MethodPut, path: "/api/option/", token: coolingRoot, status: http.StatusForbidden},
		{name: "root writes again after thirty minutes", method: http.MethodPut, path: "/api/option/", token: cooledRoot, status: http.StatusOK},
		{name: "the cooldown applies only to root", method: http.MethodPost, path: "/api/channel/", token: supplier, status: http.StatusOK},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := send(test.method, test.path, test.token)
			assert.Equal(t, test.status, response.Code, response.Body.String())
			if test.status == http.StatusForbidden {
				assert.Contains(t, response.Body.String(), `"code":"AUTH_ROOT_COOLDOWN"`)
			}
		})
	}

	var denial model.AuditLog
	require.NoError(t, model.LOG_DB.Where("action = ?", "authz.denied").First(&denial).Error)
	assert.Equal(t, model.AuditSeverityMedium, denial.Severity, "a refused write must not count as another high-risk operation")
	require.NotNil(t, denial.Other.Op)
	assert.Equal(t, "root_cooldown", model.AuditParamString(denial.Other.Op.Params["reason"]))
}

func TestClaimSupplierReadAuditWindow(t *testing.T) {
	supplierReadMu.Lock()
	supplierReadWindows = make(map[string]*supplierReadWindow)
	supplierReadMu.Unlock()
	start := time.Unix(1700000000, 0)
	key := "2 GET /api/channel/"

	write, suppressed := claimSupplierReadAudit(key, start)
	assert.True(t, write)
	assert.Zero(t, suppressed)
	for _, offset := range []time.Duration{time.Second, 4 * time.Minute} {
		write, _ = claimSupplierReadAudit(key, start.Add(offset))
		assert.False(t, write, "inside the window at %s", offset)
	}
	write, suppressed = claimSupplierReadAudit(key, start.Add(supplierReadDedupeWindow))
	assert.True(t, write)
	assert.Equal(t, 2, suppressed, "the next written read carries the reads omitted since the last one")
	write, suppressed = claimSupplierReadAudit("3 GET /api/channel/", start.Add(time.Second))
	assert.True(t, write, "another supplier has its own window")
	assert.Zero(t, suppressed)
}

func TestUserAuthAppliesAccessTokenRouteRules(t *testing.T) {
	setupDashboardAuthMiddlewareTest(t)
	gin.SetMode(gin.TestMode)
	wasMaster := common.IsMasterNode
	common.IsMasterNode = true
	t.Cleanup(func() { common.IsMasterNode = wasMaster })
	require.NoError(t, model.DB.AutoMigrate(&model.CasbinRule{}, &model.AuthzRole{}))
	require.NoError(t, authz.Init(model.DB))
	// The routers declare these rules when they register the routes.
	DeclareAccessTokenPermissionRoute(http.MethodGet, "/api/channel/", authz.ChannelRead)
	DeclareAccessTokenPermissionRoute(http.MethodGet, "/api/data/channel-totals", authz.ChannelRead)

	legacy := "middleware-legacy-token"
	admin := createMiddlewarePATUser(t, "route-rule-admin", legacy)
	require.NoError(t, model.DB.Model(admin).Update("role", common.RoleAdminUser).Error)
	profile, _ := createMiddlewareScopedToken(t, admin.Id, 0, "profile:read")
	channel, _ := createMiddlewareScopedToken(t, admin.Id, time.Now().Unix()+3600, "channel:read")
	usage, _ := createMiddlewareScopedToken(t, admin.Id, 0, "usage:read")
	expired, _ := createMiddlewareScopedToken(t, admin.Id, time.Now().Unix()-1, "profile:read")
	// Revocation wins over expiry, so the holder learns the actual reason.
	revoked, _ := createMiddlewareScopedToken(t, admin.Id, time.Now().Unix()-1, "profile:read")
	require.NoError(t, model.DB.Model(&model.UserAccessToken{}).Where("token_hash = ?", model.AccessTokenFingerprint(revoked)).
		Updates(map[string]any{"revoked_at": time.Now().Unix(), "revoke_reason": "probed admin routes"}).Error)

	ok := func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"id": c.GetInt("id")}) }
	router := gin.New()
	router.GET("/api/user/self", UserAuth(), ok)
	router.GET("/api/data/channel-totals", AdminAuth(), RequirePermission(authz.ChannelRead), ok)
	router.GET("/api/user/access_tokens", UserAuth(), ok)
	router.GET("/api/undeclared", UserAuth(), ok)
	router.GET("/api/channel/", AdminAuth(), RequirePermission(authz.ChannelRead), ok)
	router.GET("/api/pricing", TryUserAuth(), ok)

	for _, test := range []struct {
		name, path, token, code, reason string
		status                          int
	}{
		{name: "granted scope on a never expiring token", path: "/api/user/self", token: profile, status: http.StatusOK},
		{name: "channel totals accepts channel read", path: "/api/data/channel-totals", token: channel, status: http.StatusOK},
		{name: "channel totals rejects unrelated scope", path: "/api/data/channel-totals", token: usage, status: http.StatusForbidden, code: "ACCESS_TOKEN_SCOPE_DENIED", reason: "scope_denied"},
		{name: "missing scope", path: "/api/user/self", token: channel, status: http.StatusForbidden, code: "ACCESS_TOKEN_SCOPE_DENIED", reason: "scope_denied"},
		{name: "undeclared route", path: "/api/undeclared", token: profile, status: http.StatusForbidden, code: "ACCESS_TOKEN_ROUTE_UNDECLARED", reason: "route_undeclared"},
		{name: "session route", path: "/api/user/access_tokens", token: profile, status: http.StatusForbidden, code: "AUTH_SESSION_REQUIRED", reason: "session_required"},
		{name: "permission route with its scope", path: "/api/channel/", token: channel, status: http.StatusOK},
		{name: "permission route without its scope", path: "/api/channel/", token: profile, status: http.StatusForbidden, code: "ACCESS_TOKEN_SCOPE_DENIED", reason: "scope_denied"},
		{name: "expired token", path: "/api/user/self", token: expired, status: http.StatusUnauthorized, code: "ACCESS_TOKEN_EXPIRED", reason: "expired"},
		{name: "revoked token", path: "/api/user/self", token: revoked, status: http.StatusUnauthorized, code: "ACCESS_TOKEN_REVOKED", reason: "revoked"},
		{name: "legacy token before the deadline", path: "/api/user/self", token: legacy, status: http.StatusOK},
		{name: "legacy token on a session route", path: "/api/user/access_tokens", token: legacy, status: http.StatusForbidden, code: "AUTH_SESSION_REQUIRED", reason: "session_required"},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := middlewareBearerRequest(router, test.path, test.token)
			assert.Equal(t, test.status, response.Code, response.Body.String())
			if test.code != "" {
				assert.Contains(t, response.Body.String(), `"code":"`+test.code+`"`)
			}
			var audit model.AuditLog
			require.NoError(t, model.LOG_DB.Where("category = ?", model.AuditCategoryAccessToken).Order("id desc").First(&audit).Error)
			assert.Equal(t, model.AccessTokenFingerprint(test.token), audit.TokenRef)
			assert.Equal(t, test.status, audit.Status)
			if test.reason == "" {
				return
			}
			require.NotNil(t, audit.Other.Op)
			params, err := common.Marshal(audit.Other.Op.Params)
			require.NoError(t, err)
			assert.Contains(t, string(params), `"failure_reason":"`+test.reason+`"`)
			if test.code == "ACCESS_TOKEN_SCOPE_DENIED" {
				assert.Contains(t, string(params), `"required_scope":"`)
			}
		})
	}

	assert.Contains(t, middlewareBearerRequest(router, "/api/user/self", revoked).Body.String(), "probed admin routes")

	// The token grant never widens the account: revoking the Casbin permission
	// rejects a token that still carries the scope.
	require.NoError(t, authz.SetUserPermissions(admin.Id, authz.PermissionsMap{authz.ResourceChannel: {authz.ActionRead: false}}))
	response := middlewareBearerRequest(router, "/api/channel/", channel)
	assert.Equal(t, http.StatusForbidden, response.Code)
	assert.NotContains(t, response.Body.String(), "ACCESS_TOKEN_SCOPE_DENIED")

	require.NoError(t, model.DB.Model(admin).Update("status", common.UserStatusDisabled).Error)
	response = middlewareBearerRequest(router, "/api/user/self", profile)
	assert.Equal(t, http.StatusUnauthorized, response.Code)
	assert.Contains(t, response.Body.String(), `"code":"AUTH_USER_DISABLED"`)
	require.NoError(t, model.DB.Model(admin).Update("status", common.UserStatusEnabled).Error)
	assert.Equal(t, http.StatusOK, middlewareBearerRequest(router, "/api/user/self", profile).Code, "disabling a user keeps the token")

	require.NoError(t, model.DB.Model(&model.Option{}).Where(&model.Option{Key: "LegacyAccessTokenRetireAt"}).Update("value", fmt.Sprint(time.Now().Unix()-1)).Error)
	require.NoError(t, model.EnsureLegacyAccessTokenRetireAt(time.Now().Unix()))
	response = middlewareBearerRequest(router, "/api/user/self", legacy)
	assert.Equal(t, http.StatusUnauthorized, response.Code)
	assert.Contains(t, response.Body.String(), `"code":"ACCESS_TOKEN_LEGACY_RETIRED"`)
	response = middlewareBearerRequest(router, "/api/pricing", legacy)
	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"id":0}`, response.Body.String(), "optional authentication treats a retired token as anonymous")
	assert.Equal(t, http.StatusOK, middlewareBearerRequest(router, "/api/user/self", profile).Code, "the deadline only retires legacy tokens")
}

func TestAccessTokenIdentityAndSingleLookup(t *testing.T) {
	setupDashboardAuthMiddlewareTest(t)
	gin.SetMode(gin.TestMode)
	legacy := "middleware-identity-legacy"
	user := createMiddlewarePATUser(t, "identity-user", legacy)
	scoped, token := createMiddlewareScopedToken(t, user.Id, 0, "profile:read")

	router := gin.New()
	router.Use(AccessTokenAudit())
	router.GET("/api/user/self", UserAuth(), func(c *gin.Context) {
		_, session := GetSessionAuthIdentity(c)
		identity, stepUp := GetStepUpIdentity(c)
		c.JSON(http.StatusOK, gin.H{"session": session, "step_up": stepUp, "identity": identity})
	})

	var queries []string
	const callbackName = "test:access-token-lookup-count"
	require.NoError(t, model.DB.Callback().Query().After("gorm:query").Register(callbackName, func(tx *gorm.DB) {
		queries = append(queries, tx.Statement.Table+" "+tx.Statement.SQL.String())
	}))
	t.Cleanup(func() { model.DB.Callback().Query().Remove(callbackName) })
	countQueries := func(table, fragment string) int {
		count := 0
		for _, query := range queries {
			if strings.HasPrefix(query, table+" ") && strings.Contains(query, fragment) {
				count++
			}
		}
		return count
	}

	for _, test := range []struct {
		name, token string
		stepUp      bool
		tokenTable  int
		legacyQuery int
	}{
		{name: "scoped token", token: scoped, stepUp: true, tokenTable: 1},
		{name: "legacy token", token: legacy, legacyQuery: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			queries = nil
			response := middlewareBearerRequest(router, "/api/user/self", test.token)
			require.Equal(t, http.StatusOK, response.Code, response.Body.String())
			var body struct {
				Session  bool                 `json:"session"`
				StepUp   bool                 `json:"step_up"`
				Identity service.AuthIdentity `json:"identity"`
			}
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &body))
			assert.False(t, body.Session, "an access token is never a browser session")
			assert.Equal(t, test.stepUp, body.StepUp)
			if test.stepUp {
				assert.Equal(t, service.AuthIdentity{UserID: user.Id, SessionID: model.AccessTokenSessionID(token.Id), UserAuthVersion: user.AuthVersion, SessionVersion: model.AccessTokenSessionVersion}, body.Identity)
			}
			// The access audit and authentication share one lookup: the
			// credential query plus the owner's user row.
			assert.Len(t, queries, 2)
			assert.Equal(t, test.tokenTable, countQueries("user_access_tokens", "token_hash"))
			assert.Equal(t, test.legacyQuery, countQueries("users", "access_token = "))
		})
	}
}

func TestAPIKeyFromWebSocketSubprotocol(t *testing.T) {
	tests := []struct {
		name      string
		protocols string
		wantKey   string
		wantOK    bool
	}{
		{
			name:      "responses protocol only",
			protocols: "responses",
			wantOK:    false,
		},
		{
			name:      "realtime protocol only",
			protocols: "realtime",
			wantOK:    false,
		},
		{
			name:      "responses with insecure key",
			protocols: "responses, openai-insecure-api-key.sk-test",
			wantKey:   "sk-test",
			wantOK:    true,
		},
		{
			name:      "realtime with beta and insecure key",
			protocols: "realtime, openai-insecure-api-key.sk-realtime, openai-beta.realtime-v1",
			wantKey:   "sk-realtime",
			wantOK:    true,
		},
		{
			name:      "empty insecure key",
			protocols: "responses, openai-insecure-api-key.",
			wantOK:    false,
		},
		{
			name:      "bare insecure marker is not a key",
			protocols: "openai-insecure-api-key",
			wantOK:    false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotKey, gotOK := apiKeyFromWebSocketSubprotocol(tt.protocols)
			assert.Equal(t, tt.wantOK, gotOK)
			assert.Equal(t, tt.wantKey, gotKey)
		})
	}
}

func TestApplyWebSocketSubprotocolAuthorizationDoesNotOverrideProtocolOnly(t *testing.T) {
	header := http.Header{}
	header.Set("Authorization", "Bearer sk-original")
	header.Set("Sec-WebSocket-Protocol", "responses")
	header.Add("Sec-WebSocket-Protocol", "openai-beta.realtime-v1")

	assert.False(t, applyWebSocketSubprotocolAuthorization(header))
	assert.Equal(t, "Bearer sk-original", header.Get("Authorization"))
}

func TestApplyWebSocketSubprotocolAuthorizationOverridesWithInsecureKey(t *testing.T) {
	header := http.Header{}
	header.Set("Authorization", "Bearer sk-original")
	header.Set("Sec-WebSocket-Protocol", "responses, openai-insecure-api-key.sk-from-protocol")

	assert.True(t, applyWebSocketSubprotocolAuthorization(header))
	assert.Equal(t, "Bearer sk-from-protocol", header.Get("Authorization"))
}

func TestApplyWebSocketSubprotocolAuthorizationReadsRepeatedHeaders(t *testing.T) {
	header := http.Header{}
	header.Set("Authorization", "Bearer sk-original")
	header.Add("Sec-WebSocket-Protocol", "responses")
	header.Add("Sec-WebSocket-Protocol", "openai-insecure-api-key.sk-later-field")

	assert.True(t, applyWebSocketSubprotocolAuthorization(header))
	assert.Equal(t, "Bearer sk-later-field", header.Get("Authorization"))
}

func TestAccessTokenReadAuditDeduplication(t *testing.T) {
	accessTokenReadMu.Lock()
	clear(accessTokenReadWindows)
	accessTokenReadMu.Unlock()

	base := time.Unix(1800000000, 0)
	key := "pat-hash|192.0.2.1|/api/channel/:id"

	write, suppressed := claimAccessTokenReadAudit(key, base)
	require.True(t, write)
	assert.Equal(t, 0, suppressed)

	for i := range 3 {
		write, suppressed = claimAccessTokenReadAudit(key, base.Add(time.Duration(i+1)*time.Second))
		require.False(t, write)
		assert.Equal(t, 0, suppressed)
	}

	write, suppressed = claimAccessTokenReadAudit(key, base.Add(accessTokenReadDedupeWindow+time.Second))
	require.True(t, write)
	assert.Equal(t, 3, suppressed)

	for _, tc := range []struct {
		name    string
		method  string
		route   string
		status  int
		success bool
		want    bool
	}{
		{"successful collection read dedupes", http.MethodGet, "/api/channel/", http.StatusOK, true, true},
		{"per-id object read never dedupes", http.MethodGet, "/api/channel/:id", http.StatusOK, true, false},
		{"failed business response never dedupes", http.MethodGet, "/api/channel/", http.StatusOK, false, false},
		{"403 error never dedupes", http.MethodGet, "/api/channel/", http.StatusForbidden, false, false},
		{"write method never dedupes", http.MethodPut, "/api/channel/", http.StatusOK, true, false},
		{"channel test GET never dedupes", http.MethodGet, "/api/channel/test/:id", http.StatusOK, true, false},
		{"plugin credentials GET never dedupes", http.MethodGet, "/api/channel/:id/plugin_credentials", http.StatusOK, true, false},
		{"proxy pool GET never dedupes", http.MethodGet, "/api/proxy-pool/", http.StatusOK, true, false},
		{"dispatcher config GET never dedupes", http.MethodGet, "/api/dispatcher/config", http.StatusOK, true, false},
		{"log export GET never dedupes", http.MethodGet, "/api/log/export", http.StatusOK, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			router := gin.New()
			var got bool
			router.Handle(tc.method, tc.route, func(c *gin.Context) {
				got = isDeduplicableAccessTokenRead(c, tc.status, tc.success)
				c.Status(tc.status)
			})
			req := httptest.NewRequest(tc.method, strings.ReplaceAll(tc.route, ":id", "42"), nil)
			router.ServeHTTP(recorder, req)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestSecurityHeadersRootCooldownGetsAndMustChangePassword(t *testing.T) {
	t.Run("SecurityHeaders sets baseline headers and tightens Referrer-Policy on sensitive routes", func(t *testing.T) {
		router := gin.New()
		router.Use(SecurityHeaders())
		router.GET("/api/status", func(c *gin.Context) { c.Status(http.StatusOK) })
		router.GET("/user/reset", func(c *gin.Context) { c.Status(http.StatusOK) })
		router.GET("/oauth/github", func(c *gin.Context) { c.Status(http.StatusOK) })

		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/status", nil))
		assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
		assert.Equal(t, "DENY", rec.Header().Get("X-Frame-Options"))
		assert.Contains(t, rec.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'")
		assert.Equal(t, "strict-origin-when-cross-origin", rec.Header().Get("Referrer-Policy"))

		for _, sensitivePath := range []string{"/user/reset?email=a@b.com&token=xyz", "/oauth/github?code=abc"} {
			sRec := httptest.NewRecorder()
			router.ServeHTTP(sRec, httptest.NewRequest(http.MethodGet, sensitivePath, nil))
			assert.Equal(t, "no-referrer", sRec.Header().Get("Referrer-Policy"))
		}
	})

	t.Run("root cooldown blocks high-risk GET routes", func(t *testing.T) {
		assert.True(t, isRootCooldownBlockedGet("/api/log/export"))
		assert.True(t, isRootCooldownBlockedGet("/api/proxy-pool/"))
		assert.True(t, isRootCooldownBlockedGet("/api/channel/test"))
		assert.True(t, isRootCooldownBlockedGet("/api/channel/test/:id"))
		assert.True(t, isRootCooldownBlockedGet("/api/channel/update_balance/:id"))
		assert.False(t, isRootCooldownBlockedGet("/api/channel/"))
	})

	t.Run("PAT is rejected while MustChangePassword is true", func(t *testing.T) {
		setupDashboardAuthMiddlewareTest(t)
		user := model.User{
			Username:           "must-change-pat",
			Password:           "hash",
			Role:               common.RoleAdminUser,
			Status:             common.UserStatusEnabled,
			Group:              "default",
			AuthVersion:        1,
			AffCode:            "mcpat1",
			MustChangePassword: true,
		}
		require.NoError(t, model.DB.Create(&user).Error)
		rawPAT := model.AccessTokenPrefix + strings.Repeat("a", 43)
		token := model.UserAccessToken{
			Name:      "ci",
			TokenHash: model.AccessTokenFingerprint(rawPAT),
			TokenHint: model.AccessTokenHint(rawPAT),
		}
		require.NoError(t, token.SetScopes([]string{"profile:read"}))
		require.NoError(t, model.CreateUserAccessToken(user.Id, &token, 10))

		router := gin.New()
		router.GET("/api/user/self", UserAuth(), func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"success": true})
		})
		req := httptest.NewRequest(http.MethodGet, "/api/user/self", nil)
		req.Header.Set("Authorization", "Bearer "+rawPAT)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusUnauthorized, rec.Code)
		assert.Contains(t, rec.Body.String(), `"code":"AUTH_PASSWORD_CHANGE_REQUIRED"`)
	})
}
