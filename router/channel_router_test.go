package router

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-gonic/gin"
	"github.com/pquerna/otp/totp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestChannelDefaultBaseURLsRequireReadPermission(t *testing.T) {
	assertChannelRoutePermission(t, http.MethodGet, "/default_base_urls", authz.ChannelRead, controller.GetChannelDefaultBaseURLs)
	assertChannelRoutePermission(t, http.MethodGet, "/default_models", authz.ChannelRead, controller.GetChannelDefaultModels)
	assertChannelRoutePermission(t, http.MethodGet, "/create_policy", authz.ChannelRead, controller.GetChannelCreatePolicy)

	gin.SetMode(gin.TestMode)
	engine := gin.New()
	registerChannelRoutes(engine.Group("/api"))
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/channel/default_base_urls", nil))
	assert.Equal(t, http.StatusUnauthorized, recorder.Code)

	modelsRecorder := httptest.NewRecorder()
	engine.ServeHTTP(modelsRecorder, httptest.NewRequest(http.MethodGet, "/api/channel/default_models", nil))
	assert.Equal(t, http.StatusUnauthorized, modelsRecorder.Code)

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
	require.NoError(t, model.DB.AutoMigrate(&model.UserAccessToken{}, &model.UserAccessTokenRestriction{}, &model.AuditLog{}, &model.SystemTask{}))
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
	assertChannelRoutePermission(t, http.MethodPost, "/:id/dispatch-channels/:downstream/:remote_id/restore", authz.ChannelWrite, controller.RestoreDispatchRemoteChannel)
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		assert.Contains(t, rootOnlyChannelRoutes, method+" /:id/dispatch-channels/:downstream/:remote_id")
	}
	assert.Contains(t, rootOnlyChannelRoutes, http.MethodPost+" /:id/dispatch-channels/:downstream/:remote_id/restore")
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	registerChannelRoutes(engine.Group("/api"))
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/api/channel/42/dispatch-bindings"},
		{http.MethodPost, "/api/channel/42/dispatch-bindings"},
		{http.MethodGet, "/api/channel/42/dispatch-channels/noahgrape/777"},
		{http.MethodPut, "/api/channel/42/dispatch-channels/noahgrape/777"},
		{http.MethodPost, "/api/channel/42/dispatch-channels/noahgrape/777/restore"},
	} {
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, httptest.NewRequest(route.method, route.path, nil))
		assert.Equal(t, http.StatusUnauthorized, recorder.Code, route.path)
	}
}

func TestChannelKeyRouteRequiresStepUpVerification(t *testing.T) {
	setupRelayRouterTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(
		&model.Channel{},
		&model.UserSession{},
		&model.AuthFlow{},
		&model.TwoFA{},
		&model.TwoFABackupCode{},
		&model.PasskeyCredential{},
		&model.UserAccessToken{}, &model.UserAccessTokenRestriction{},
		&model.AuditLog{},
	))

	passwordHash, err := common.Password2Hash("root-password-123")
	require.NoError(t, err)
	rootUser := model.User{
		Username:    "root-key-verify",
		Password:    passwordHash,
		AffCode:     "root-key-verify",
		Role:        common.RoleRootUser,
		Group:       "default",
		Status:      common.UserStatusEnabled,
		AuthVersion: 1,
	}
	require.NoError(t, model.DB.Create(&rootUser).Error)
	adminUser := model.User{
		Username:    "admin-key-verify",
		Password:    passwordHash,
		AffCode:     "admin-key-verify",
		Role:        common.RoleAdminUser,
		Group:       "default",
		Status:      common.UserStatusEnabled,
		AuthVersion: 1,
	}
	require.NoError(t, model.DB.Create(&adminUser).Error)

	first := model.Channel{Id: 123, Name: "first", Key: "first-channel-secret", Type: 1, Status: common.ChannelStatusEnabled}
	second := model.Channel{Id: 456, Name: "second", Key: "second-channel-secret", Type: 1, Status: common.ChannelStatusEnabled}
	require.NoError(t, model.DB.Create(&first).Error)
	require.NoError(t, model.DB.Create(&second).Error)

	createSessionJWT := func(user *model.User, sid string) string {
		session := &model.UserSession{
			SID:             sid,
			UserID:          user.Id,
			Version:         1,
			UserAuthVersion: user.AuthVersion,
			Status:          model.UserSessionStatusActive,
			RefreshHash:     "placeholder-" + sid,
			LoginMethod:     "password",
			LastActiveAt:    time.Now().Unix(),
			ExpiresAt:       time.Now().Add(time.Hour).Unix(),
		}
		require.NoError(t, model.CreateUserSession(session))
		jwt, _, err := service.IssueAccessToken(service.AuthIdentity{
			UserID:          user.Id,
			SessionID:       session.SID,
			UserAuthVersion: user.AuthVersion,
			SessionVersion:  1,
		})
		require.NoError(t, err)
		return jwt
	}

	rootJWT := createSessionJWT(&rootUser, "root-channel-key-session")
	adminJWT := createSessionJWT(&adminUser, "admin-channel-key-session")

	suffix, err := common.GenerateRandomCharsKey(43)
	require.NoError(t, err)
	rootPAT := model.AccessTokenPrefix + suffix
	patRecord := model.UserAccessToken{
		Name:      "root-secret-view",
		TokenHash: model.AccessTokenFingerprint(rootPAT),
		TokenHint: model.AccessTokenHint(rootPAT),
	}
	require.NoError(t, patRecord.SetScopes([]string{service.AccessTokenScopeOf(authz.ChannelSecretView)}))
	require.NoError(t, model.CreateUserAccessToken(rootUser.Id, &patRecord, service.AccessTokenMaxPerUser))

	engine := gin.New()
	SetApiRouter(engine)

	doRequest := func(method, path, authToken, proof, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+authToken)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if proof != "" {
			req.Header.Set("X-Security-Proof", proof)
		}
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		return rec
	}

	// Non-root admin is rejected before step-up verification.
	adminRec := doRequest(http.MethodPost, "/api/channel/123/key", adminJWT, "", "")
	assert.Equal(t, http.StatusForbidden, adminRec.Code)
	assert.Contains(t, adminRec.Body.String(), `"code":"AUTH_INSUFFICIENT_PRIVILEGE"`)
	assert.NotContains(t, adminRec.Body.String(), "channel-secret")

	// Password cannot issue a channel.key.read proof when neither 2FA nor Passkey is enrolled.
	passwordVerifyRec := doRequest(
		http.MethodPost,
		"/api/verify",
		rootJWT,
		"",
		`{"method":"password","scope":"channel.key.read","context":{"channel_id":123},"password":"root-password-123"}`,
	)
	assert.Contains(t, passwordVerifyRec.Body.String(), `"code":"SECURITY_PROOF_METHOD_MISMATCH"`)

	const secret = "JBSWY3DPEHPK3PXP"
	require.NoError(t, model.DB.Create(&model.TwoFA{UserId: rootUser.Id, Secret: secret, IsEnabled: true}).Error)

	for _, auth := range []struct {
		name  string
		token string
	}{
		{name: "browser session", token: rootJWT},
		{name: "scoped PAT", token: rootPAT},
	} {
		t.Run(auth.name, func(t *testing.T) {
			require.NoError(t, model.DB.Model(&model.TwoFA{}).Where("user_id = ?", rootUser.Id).Update("last_used_at", nil).Error)
			noProof := doRequest(http.MethodPost, "/api/channel/123/key", auth.token, "", "")
			assert.Equal(t, http.StatusForbidden, noProof.Code)
			assert.Contains(t, noProof.Body.String(), `"code":"SECURITY_PROOF_REQUIRED"`)
			assert.NotContains(t, noProof.Body.String(), "channel-secret")

			now := time.Now()
			code, err := totp.GenerateCode(secret, now)
			require.NoError(t, err)
			verifyRec := doRequest(
				http.MethodPost,
				"/api/verify",
				auth.token,
				"",
				fmt.Sprintf(`{"method":"2fa","scope":"channel.key.read","context":{"channel_id":123},"code":%q}`, code),
			)
			require.Equal(t, http.StatusOK, verifyRec.Code)
			var verifyResp struct {
				Success bool                  `json:"success"`
				Data    service.SecurityProof `json:"data"`
			}
			require.NoError(t, common.Unmarshal(verifyRec.Body.Bytes(), &verifyResp))
			require.True(t, verifyResp.Success, verifyRec.Body.String())
			require.NotEmpty(t, verifyResp.Data.ProofToken)

			// Replaying the same TOTP code within the window must be rejected (OWASP ASVS V6.5.4).
			replayCodeRec := doRequest(
				http.MethodPost,
				"/api/verify",
				auth.token,
				"",
				fmt.Sprintf(`{"method":"2fa","scope":"channel.key.read","context":{"channel_id":123},"code":%q}`, code),
			)
			assert.Contains(t, replayCodeRec.Body.String(), `"code":"SECURITY_VERIFICATION_FAILED"`)

			wrongChannel := doRequest(http.MethodPost, "/api/channel/456/key", auth.token, verifyResp.Data.ProofToken, "")
			assert.Equal(t, http.StatusForbidden, wrongChannel.Code)
			assert.Contains(t, wrongChannel.Body.String(), `"code":"SECURITY_PROOF_CONTEXT_MISMATCH"`)
			assert.NotContains(t, wrongChannel.Body.String(), "channel-secret")

			allowed := doRequest(http.MethodPost, "/api/channel/123/key", auth.token, verifyResp.Data.ProofToken, "")
			assert.Equal(t, http.StatusOK, allowed.Code)
			assert.Contains(t, allowed.Body.String(), `"first-channel-secret"`)

			replay := doRequest(http.MethodPost, "/api/channel/123/key", auth.token, verifyResp.Data.ProofToken, "")
			assert.Equal(t, http.StatusForbidden, replay.Code)
			assert.Contains(t, replay.Body.String(), `"code":"SECURITY_PROOF_CONSUMED"`)
			assert.NotContains(t, replay.Body.String(), "channel-secret")

			// Verify an expired proof is also rejected (using the next TOTP step).
			nextCode, err := totp.GenerateCode(secret, now.Add(30*time.Second))
			require.NoError(t, err)
			expiredVerifyRec := doRequest(
				http.MethodPost,
				"/api/verify",
				auth.token,
				"",
				fmt.Sprintf(`{"method":"2fa","scope":"channel.key.read","context":{"channel_id":123},"code":%q}`, nextCode),
			)
			require.Equal(t, http.StatusOK, expiredVerifyRec.Code)
			var expiredVerifyResp struct {
				Success bool                  `json:"success"`
				Data    service.SecurityProof `json:"data"`
			}
			require.NoError(t, common.Unmarshal(expiredVerifyRec.Body.Bytes(), &expiredVerifyResp))
			require.True(t, expiredVerifyResp.Success, expiredVerifyRec.Body.String())
			updateRes := model.DB.Model(&model.AuthFlow{}).
				Where("purpose = ? AND consumed_at IS NULL AND expires_at > ?", model.AuthFlowPurposeSecurityProof, time.Now()).
				Update("expires_at", time.Now().Add(-time.Minute))
			require.NoError(t, updateRes.Error)
			require.EqualValues(t, 1, updateRes.RowsAffected)

			expired := doRequest(http.MethodPost, "/api/channel/123/key", auth.token, expiredVerifyResp.Data.ProofToken, "")
			assert.Equal(t, http.StatusForbidden, expired.Code)
			assert.Contains(t, expired.Body.String(), `"code":"SECURITY_PROOF_EXPIRED"`)
			assert.NotContains(t, expired.Body.String(), "channel-secret")

			// Audit logs must not expose the channel key or verification code.
			var logs []model.AuditLog
			require.NoError(t, model.LOG_DB.Find(&logs).Error)
			encodedLogs, err := common.Marshal(logs)
			require.NoError(t, err)
			assert.NotContains(t, string(encodedLogs), "first-channel-secret")
			assert.NotContains(t, string(encodedLogs), code)
		})
	}
}
