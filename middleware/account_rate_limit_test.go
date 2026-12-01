package middleware

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGlobalAPIAccountLimits(t *testing.T) {
	for _, backend := range []string{"memory", "redis"} {
		t.Run(backend, func(t *testing.T) {
			setupDashboardAuthMiddlewareTest(t)
			gin.SetMode(gin.TestMode)
			previousEnabled, previousNum, previousDuration := common.GlobalApiRateLimitEnable, common.GlobalApiRateLimitNum, common.GlobalApiRateLimitDuration
			common.GlobalApiRateLimitEnable, common.GlobalApiRateLimitNum, common.GlobalApiRateLimitDuration = true, 2, 180
			t.Cleanup(func() {
				common.GlobalApiRateLimitEnable, common.GlobalApiRateLimitNum, common.GlobalApiRateLimitDuration = previousEnabled, previousNum, previousDuration
			})
			router := gin.New()
			require.NoError(t, router.SetTrustedProxies(nil))
			var advance func()
			if backend == "redis" {
				server, _ := useRateLimitMiniRedis(t)
				advance = func() { server.FastForward(60 * time.Second) }
			}
			router.Use(AccessTokenAudit(), GlobalAPIRateLimit())
			router.GET("/api/limited", UserAuth(), func(c *gin.Context) { c.Status(http.StatusNoContent) })
			router.GET("/api/root", RootAuth(), func(c *gin.Context) { c.Status(http.StatusNoContent) })
			request := func(token, path, ip string) *httptest.ResponseRecorder {
				req := httptest.NewRequest(http.MethodGet, path, nil)
				req.RemoteAddr = ip + ":1234"
				req.Header.Set("Authorization", "Bearer "+token)
				req.Header.Set("New-Api-User", "1")
				req.Header.Set("X-Role", "100")
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, req)
				return rec
			}
			for i, role := range []int{common.RoleRootUser, common.RoleAdminUser, common.RoleCommonUser} {
				token := fmt.Sprintf("account-limit-%s-%d", backend, role)
				user := &model.User{Id: 91000 + i, Username: token, Password: "placeholder", Role: role, Status: common.UserStatusEnabled, Group: "default", AccessToken: &token, AuthVersion: 1, AffCode: token}
				require.NoError(t, model.DB.Create(user).Error)
				limit, window := 2000, "180"
				if role == common.RoleRootUser {
					limit, window = 5000, "60"
				}
				for n := range limit {
					// Accounts behind one IP remain independent; changing IP cannot reset an account.
					ip := "192.0.2.211"
					if n%2 == 1 {
						ip = "192.0.2.212"
					}
					rec := request(token, "/api/limited", ip)
					require.Equal(t, http.StatusNoContent, rec.Code, "role %d request %d: %s", role, n, rec.Body.String())
					require.Equal(t, fmt.Sprint(limit), rec.Header().Get("X-RateLimit-Limit"))
					require.Equal(t, window, rec.Header().Get("X-RateLimit-Window"))
				}
				rec := request(token, "/api/limited", "192.0.2.213")
				assert.Equal(t, http.StatusTooManyRequests, rec.Code)
				assert.Equal(t, window, rec.Header().Get("Retry-After"))
			}
			// Forged account/role headers and unknown credentials use the anonymous IP budget.
			for n := range 3 {
				rec := request(fmt.Sprintf("invalid-%d", n), "/api/limited", "192.0.2.214")
				expected := http.StatusUnauthorized
				if n == 2 {
					expected = http.StatusTooManyRequests
				}
				assert.Equal(t, expected, rec.Code)
				assert.Empty(t, rec.Header().Get("X-RateLimit-Limit"))
			}
			if advance != nil {
				advance()
				assert.Equal(t, http.StatusNoContent, request("account-limit-redis-100", "/api/limited", "192.0.2.211").Code)
				assert.Equal(t, http.StatusTooManyRequests, request("account-limit-redis-10", "/api/limited", "192.0.2.211").Code)
			}
			token := "account-limit-scope-" + backend
			user := createMiddlewarePATUser(t, token, token)
			assert.Equal(t, http.StatusForbidden, request(token, "/api/root", "192.0.2.211").Code)
			scoped, _ := createMiddlewareScopedToken(t, user.Id, 0, "profile:read")
			assert.Equal(t, http.StatusForbidden, request(scoped, "/api/root", "192.0.2.211").Code)
			expired, _ := createMiddlewareScopedToken(t, user.Id, time.Now().Unix()-10, "profile:read")
			rec := request(expired, "/api/limited", "192.0.2.215")
			assert.Equal(t, http.StatusUnauthorized, rec.Code)
			assert.Empty(t, rec.Header().Get("X-RateLimit-Limit"))
		})
	}
}

func TestGlobalAPIAccountLimitSessionValidation(t *testing.T) {
	setupDashboardAuthMiddlewareTest(t)
	previous, previousNum, previousDuration := common.GlobalApiRateLimitEnable, common.GlobalApiRateLimitNum, common.GlobalApiRateLimitDuration
	common.GlobalApiRateLimitEnable, common.GlobalApiRateLimitNum, common.GlobalApiRateLimitDuration = true, 20, 180
	t.Cleanup(func() {
		common.GlobalApiRateLimitEnable, common.GlobalApiRateLimitNum, common.GlobalApiRateLimitDuration = previous, previousNum, previousDuration
	})
	user := createMiddlewarePATUser(t, "limit-session-user", "limit-session-legacy")
	require.NoError(t, model.DB.Model(user).Update("role", common.RoleRootUser).Error)
	now := time.Now().Unix()
	session := &model.UserSession{SID: "limit-session", UserID: user.Id, Version: 1, UserAuthVersion: 1, Status: model.UserSessionStatusActive, RefreshHash: "limit-refresh", LoginMethod: "password", LastActiveAt: now, ExpiresAt: now + 3600}
	require.NoError(t, model.CreateUserSession(session))
	identity := service.AuthIdentity{UserID: user.Id, SessionID: session.SID, UserAuthVersion: 1, SessionVersion: 1}
	token, _, err := service.IssueAccessToken(identity)
	require.NoError(t, err)
	router := gin.New()
	router.Use(GlobalAPIRateLimit())
	router.GET("/api/session", UserAuth(), func(c *gin.Context) { c.Status(http.StatusNoContent) })
	rec := middlewareBearerRequest(router, "/api/session", token)
	assert.Equal(t, http.StatusNoContent, rec.Code)
	assert.Equal(t, "5000", rec.Header().Get("X-RateLimit-Limit"))
	assert.Equal(t, "60", rec.Header().Get("X-RateLimit-Window"))
	for _, invalid := range []string{tamperDashboardToken(token), issueExpiredDashboardAccessToken(t, identity)} {
		rec = middlewareBearerRequest(router, "/api/session", invalid)
		assert.Equal(t, http.StatusUnauthorized, rec.Code)
		assert.Empty(t, rec.Header().Get("X-RateLimit-Limit"))
	}
	require.NoError(t, model.DB.Model(session).Update("status", model.UserSessionStatusRevoked).Error)
	rec = middlewareBearerRequest(router, "/api/session", token)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.Empty(t, rec.Header().Get("X-RateLimit-Limit"))
}
