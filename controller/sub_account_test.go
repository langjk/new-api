package controller

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type subAccountResponse struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    struct {
		Id       int    `json:"id"`
		Password string `json:"password"`
		Limit    int    `json:"limit"`
		Items    []model.SubAccountSummary
	} `json:"data"`
}

func TestSupplierSubAccountLifecycle(t *testing.T) {
	db := setupManageUserTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Channel{}))
	previousPolicy := system_setting.GetChannelCreatePolicySetting()
	t.Cleanup(func() { system_setting.SetChannelCreatePolicySetting(previousPolicy) })
	policy := previousPolicy
	policy.MaxSubAccounts = 1
	system_setting.SetChannelCreatePolicySetting(policy)

	parent := model.User{Username: "supplier-parent", Password: "hash", Role: common.RoleAdminUser, Status: common.UserStatusEnabled, AuthVersion: 1, AffCode: "parent-aff"}
	stranger := model.User{Username: "supplier-stranger", Password: "hash", Role: common.RoleAdminUser, Status: common.UserStatusEnabled, AuthVersion: 1, AffCode: "stranger-aff"}
	require.NoError(t, db.Create(&parent).Error)
	require.NoError(t, db.Create(&stranger).Error)
	require.NoError(t, model.PublishUserAuthCache(parent.Id))
	bundle, err := service.CreateLoginSession(parent.Id, "password", "127.0.0.1", "sub-account-test")
	require.NoError(t, err)
	identity, err := service.ParseAccessToken(bundle.AccessToken)
	require.NoError(t, err)

	proofFor := func(scope string, context string) string {
		binding, err := service.BindVerificationOperation(service.VerificationOperation{Scope: scope, Context: []byte(context)})
		require.NoError(t, err)
		proof, _, err := service.IssueSecurityProof(identity, service.VerificationMethodPassword, binding)
		require.NoError(t, err)
		return proof
	}
	call := func(handler gin.HandlerFunc, callerID int, subID int, body string, proof string) subAccountResponse {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/supplier/sub-accounts", strings.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		if proof != "" {
			c.Request.Header.Set("X-Security-Proof", proof)
		}
		if subID > 0 {
			c.Params = gin.Params{{Key: "id", Value: fmt.Sprint(subID)}}
		}
		c.Set("id", callerID)
		c.Set("role", common.RoleAdminUser)
		c.Set("username", "caller")
		if callerID == parent.Id {
			c.Set("session_id", identity.SessionID)
			c.Set("auth_version", identity.UserAuthVersion)
			c.Set("session_version", identity.SessionVersion)
		}
		handler(c)
		var response subAccountResponse
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response), recorder.Body.String())
		return response
	}

	// Creating needs a proof bound to the requested username.
	createBody := `{"username":"sub-one","display_name":"Sub One"}`
	assert.False(t, call(CreateSubAccount, parent.Id, 0, createBody, "").Success)
	assert.False(t, call(CreateSubAccount, parent.Id, 0, createBody, proofFor(service.VerificationScopeSubAccountCreate, `{"username":"someone-else"}`)).Success)
	created := call(CreateSubAccount, parent.Id, 0, createBody, proofFor(service.VerificationScopeSubAccountCreate, `{"username":"sub-one"}`))
	require.True(t, created.Success, created.Message)
	firstPassword := created.Data.Password
	require.NoError(t, common.ValidateNewAccountPassword(firstPassword))

	var sub model.User
	require.NoError(t, db.First(&sub, created.Data.Id).Error)
	assert.Equal(t, parent.Id, sub.ParentId)
	assert.Equal(t, common.RoleAdminUser, sub.Role)
	assert.True(t, sub.MustChangePassword)
	assert.True(t, common.ValidatePasswordAndHash(firstPassword, sub.Password))
	var audit model.AuditLog
	require.NoError(t, db.Where("action = ?", "sub_account.create").First(&audit).Error)
	assert.Equal(t, model.AuditSeverityHigh, audit.Severity)
	stored, err := common.Marshal(audit)
	require.NoError(t, err)
	assert.NotContains(t, string(stored), firstPassword)

	// The limit holds, a sub-account cannot own sub-accounts, and another
	// supplier cannot reach this parent's sub-account.
	limited := call(CreateSubAccount, parent.Id, 0, `{"username":"sub-two"}`, proofFor(service.VerificationScopeSubAccountCreate, `{"username":"sub-two"}`))
	assert.False(t, limited.Success)
	assert.Equal(t, "Sub-account limit reached", limited.Message)
	assert.False(t, call(ListSubAccounts, sub.Id, 0, "", "").Success)
	assert.Equal(t, "Sub-account does not exist", call(ManageSubAccount, stranger.Id, sub.Id, `{"action":"disable"}`, "").Message)
	listed := call(ListSubAccounts, parent.Id, 0, "", "")
	require.True(t, listed.Success)
	assert.Equal(t, 1, listed.Data.Limit)

	// Root's user list shows the sub-account under its supplier, and the
	// supplier with its number of sub-accounts.
	type listedUser struct {
		Id              int    `json:"id"`
		ParentUsername  string `json:"parent_username"`
		SubAccountCount int64  `json:"sub_account_count"`
	}
	rootList := func(handler gin.HandlerFunc, query string) map[int]listedUser {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/user/?"+query, nil)
		c.Set("role", common.RoleRootUser)
		handler(c)
		var response struct {
			Success bool   `json:"success"`
			Message string `json:"message"`
			Data    struct {
				Items []listedUser `json:"items"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response), recorder.Body.String())
		require.True(t, response.Success, response.Message)
		byID := make(map[int]listedUser, len(response.Data.Items))
		for _, user := range response.Data.Items {
			byID[user.Id] = user
		}
		return byID
	}
	allUsers := rootList(GetAllUsers, "p=1&page_size=50")
	assert.Equal(t, "supplier-parent", allUsers[sub.Id].ParentUsername)
	assert.EqualValues(t, 1, allUsers[parent.Id].SubAccountCount)
	assert.Empty(t, allUsers[parent.Id].ParentUsername)
	assert.Zero(t, allUsers[stranger.Id].SubAccountCount)
	assert.Equal(t, "supplier-parent", rootList(SearchUsers, "keyword=sub-one&p=1&page_size=50")[sub.Id].ParentUsername)

	// A disabled parent locks its sub-accounts out.
	active, err := model.SubAccountParentActive(sub.Id)
	require.NoError(t, err)
	assert.True(t, active)
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", parent.Id).Update("status", common.UserStatusDisabled).Error)
	active, err = model.SubAccountParentActive(sub.Id)
	require.NoError(t, err)
	assert.False(t, active)
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", parent.Id).Update("status", common.UserStatusEnabled).Error)

	now := time.Now().Unix()
	addSubSession := func(sid string) {
		require.NoError(t, db.Create(&model.UserSession{
			SID: sid, UserID: sub.Id, Version: 1, UserAuthVersion: sub.AuthVersion,
			Status: model.UserSessionStatusActive, RefreshHash: "refresh-" + sid, LoginMethod: "password",
			LastActiveAt: now, ExpiresAt: now + 3600,
		}).Error)
	}
	sessionStatus := func(sid string) string {
		var session model.UserSession
		require.NoError(t, db.First(&session, "sid = ?", sid).Error)
		return session.Status
	}
	manage := func(action string) subAccountResponse {
		context := fmt.Sprintf(`{"user_id":%d,"action":"%s"}`, sub.Id, action)
		return call(ManageSubAccount, parent.Id, sub.Id, fmt.Sprintf(`{"action":"%s"}`, action), proofFor(service.VerificationScopeSubAccountManage, context))
	}

	// A proof for one action does not authorize another.
	disableProof := proofFor(service.VerificationScopeSubAccountManage, fmt.Sprintf(`{"user_id":%d,"action":"disable"}`, sub.Id))
	assert.False(t, call(ManageSubAccount, parent.Id, sub.Id, `{"action":"delete"}`, disableProof).Success)

	// Resetting issues a new system-generated password, forces a change at
	// the next login and ends the sub-account's sessions.
	addSubSession("sub-session-reset")
	reset := manage("reset_password")
	require.True(t, reset.Success, reset.Message)
	assert.NotEqual(t, firstPassword, reset.Data.Password)
	require.NoError(t, db.First(&sub, sub.Id).Error)
	assert.True(t, common.ValidatePasswordAndHash(reset.Data.Password, sub.Password))
	assert.True(t, sub.MustChangePassword)
	assert.Equal(t, model.UserSessionStatusRevoked, sessionStatus("sub-session-reset"))

	addSubSession("sub-session-disable")
	require.True(t, manage("disable").Success)
	require.NoError(t, db.First(&sub, sub.Id).Error)
	assert.Equal(t, common.UserStatusDisabled, sub.Status)
	assert.Equal(t, model.UserSessionStatusRevoked, sessionStatus("sub-session-disable"))
	require.True(t, manage("enable").Success)

	// Deleting hands the sub-account's channels to the parent.
	channel := model.Channel{Name: "sub-owned", Key: "k", CreatorId: sub.Id}
	require.NoError(t, db.Create(&channel).Error)
	require.True(t, manage("delete").Success)
	var deletedCount int64
	require.NoError(t, db.Unscoped().Model(&model.User{}).Where("id = ? AND deleted_at IS NOT NULL", sub.Id).Count(&deletedCount).Error)
	assert.EqualValues(t, 1, deletedCount)
	require.NoError(t, db.First(&channel, channel.Id).Error)
	assert.Equal(t, parent.Id, channel.CreatorId)
	// The deleted sub-account still names its supplier but no longer counts.
	allUsers = rootList(GetAllUsers, "p=1&page_size=50")
	assert.Equal(t, "supplier-parent", allUsers[sub.Id].ParentUsername)
	assert.Zero(t, allUsers[parent.Id].SubAccountCount)

	// SearchUsers supports parent_id filtering and parent-username keyword matching.
	subOnly := rootList(SearchUsers, "parent_id=-1&p=1&page_size=50")
	assert.Contains(t, subOnly, sub.Id)
	assert.NotContains(t, subOnly, parent.Id)
	topOnly := rootList(SearchUsers, "parent_id=0&p=1&page_size=50")
	assert.Contains(t, topOnly, parent.Id)
	assert.NotContains(t, topOnly, sub.Id)
	byParentKeyword := rootList(SearchUsers, "keyword=supplier-parent&p=1&page_size=50")
	assert.Contains(t, byParentKeyword, parent.Id)
	assert.Contains(t, byParentKeyword, sub.Id)
	assert.Equal(t, "supplier-parent", buildSelfUserData(&sub)["parent_username"])

	var critical int64
	require.NoError(t, db.Model(&model.AuditLog{}).Where("action = ? AND severity = ?", "sub_account.manage", model.AuditSeverityCritical).Count(&critical).Error)
	assert.EqualValues(t, 2, critical)
}

func TestSupplierSubAccountSecurityHardening(t *testing.T) {
	db := setupManageUserTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.TwoFABackupCode{}, &model.Token{}))
	previousPolicy := system_setting.GetChannelCreatePolicySetting()
	previousQuotaForNewUser := common.QuotaForNewUser
	previousPasswordLogin := common.PasswordLoginEnabled
	previousPasswordEncrypt := common.PasswordLoginEncryptionEnabled
	t.Cleanup(func() {
		system_setting.SetChannelCreatePolicySetting(previousPolicy)
		common.QuotaForNewUser = previousQuotaForNewUser
		common.PasswordLoginEnabled = previousPasswordLogin
		common.PasswordLoginEncryptionEnabled = previousPasswordEncrypt
	})
	policy := previousPolicy
	policy.MaxSubAccounts = 5
	system_setting.SetChannelCreatePolicySetting(policy)
	common.QuotaForNewUser = 500000
	common.PasswordLoginEnabled = true
	common.PasswordLoginEncryptionEnabled = false

	parent := model.User{Username: "hard-parent", Password: "hash", Role: common.RoleAdminUser, Status: common.UserStatusEnabled, AuthVersion: 1, AffCode: "hparent"}
	require.NoError(t, db.Create(&parent).Error)
	require.NoError(t, model.PublishUserAuthCache(parent.Id))
	parentBundle, err := service.CreateLoginSession(parent.Id, "password", "127.0.0.1", "hardening-test")
	require.NoError(t, err)
	parentIdentity, err := service.ParseAccessToken(parentBundle.AccessToken)
	require.NoError(t, err)

	proofFor := func(scope string, context string) string {
		binding, err := service.BindVerificationOperation(service.VerificationOperation{Scope: scope, Context: []byte(context)})
		require.NoError(t, err)
		proof, _, err := service.IssueSecurityProof(parentIdentity, service.VerificationMethodPassword, binding)
		require.NoError(t, err)
		return proof
	}
	callParent := func(handler gin.HandlerFunc, subID int, body string, proof string, useAccessToken bool) (int, subAccountResponse) {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/supplier/sub-accounts", strings.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		if proof != "" {
			c.Request.Header.Set("X-Security-Proof", proof)
		}
		if subID > 0 {
			c.Params = gin.Params{{Key: "id", Value: fmt.Sprint(subID)}}
		}
		c.Set("id", parent.Id)
		c.Set("role", common.RoleAdminUser)
		c.Set("username", parent.Username)
		c.Set("use_access_token", useAccessToken)
		c.Set("session_id", parentIdentity.SessionID)
		c.Set("auth_version", parentIdentity.UserAuthVersion)
		c.Set("session_version", parentIdentity.SessionVersion)
		handler(c)
		var resp subAccountResponse
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &resp), recorder.Body.String())
		return recorder.Code, resp
	}

	// 1. Legacy/PAT access tokens cannot list or edit sub-accounts.
	statusCode, tokenResp := callParent(ListSubAccounts, 0, "", "", true)
	assert.Equal(t, http.StatusForbidden, statusCode)
	assert.False(t, tokenResp.Success)

	// 2. Newly created sub-accounts receive zero quota even when QuotaForNewUser > 0.
	_, created := callParent(CreateSubAccount, 0, `{"username":"hard-sub"}`, proofFor(service.VerificationScopeSubAccountCreate, `{"username":"hard-sub"}`), false)
	require.True(t, created.Success, created.Message)
	var sub model.User
	require.NoError(t, db.First(&sub, created.Data.Id).Error)
	assert.Zero(t, sub.Quota, "sub-accounts must not farm QuotaForNewUser")

	// 3. Logout and disable revoke PATs and legacy tokens.
	seedPAT := func(hash string) model.UserAccessToken {
		tok := model.UserAccessToken{UserId: sub.Id, Name: "pat", TokenHash: hash, TokenHint: "1234", Scopes: `["channel:read"]`, CreatedAt: time.Now().Unix()}
		require.NoError(t, db.Create(&tok).Error)
		return tok
	}
	legacyTok := "0123456789abcdef0123456789abcdef"
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", sub.Id).Update("access_token", legacyTok).Error)
	seedPAT("pat-hash-logout")
	_, logoutResp := callParent(ManageSubAccount, sub.Id, `{"action":"logout"}`, proofFor(service.VerificationScopeSubAccountManage, fmt.Sprintf(`{"user_id":%d,"action":"logout"}`, sub.Id)), false)
	require.True(t, logoutResp.Success, logoutResp.Message)
	var patCount int64
	require.NoError(t, db.Model(&model.UserAccessToken{}).Where("user_id = ?", sub.Id).Count(&patCount).Error)
	assert.Zero(t, patCount)
	require.NoError(t, db.First(&sub, sub.Id).Error)
	assert.Nil(t, sub.AccessToken)

	// 4. reset_password revokes PATs, passkeys, OAuth bindings, external claims,
	// pending auth flows, and recovery email, while preserving 2FA.
	seedPAT("pat-hash-reset")
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", sub.Id).Updates(map[string]any{
		"email":     "sub@example.com",
		"github_id": "gh-sub-1",
	}).Error)
	require.NoError(t, db.Create(&model.PasskeyCredential{UserID: sub.Id, CredentialID: "cred-1"}).Error)
	require.NoError(t, db.Create(&model.UserOAuthBinding{UserId: sub.Id, ProviderId: 1, ProviderUserId: "oidc-1"}).Error)
	require.NoError(t, db.Create(&model.ExternalIdentityClaim{Provider: "telegram", Subject: "tg-1", UserId: sub.Id}).Error)
	require.NoError(t, db.Create(&model.TwoFA{UserId: sub.Id, Secret: "sec", IsEnabled: true}).Error)

	_, resetResp := callParent(ManageSubAccount, sub.Id, `{"action":"reset_password"}`, proofFor(service.VerificationScopeSubAccountManage, fmt.Sprintf(`{"user_id":%d,"action":"reset_password"}`, sub.Id)), false)
	require.True(t, resetResp.Success, resetResp.Message)
	require.NoError(t, db.First(&sub, sub.Id).Error)
	assert.Empty(t, sub.Email)
	assert.Empty(t, sub.GitHubId)
	for _, table := range []any{&model.UserAccessToken{}, &model.PasskeyCredential{}, &model.UserOAuthBinding{}, &model.ExternalIdentityClaim{}} {
		var count int64
		require.NoError(t, db.Model(table).Where("user_id = ?", sub.Id).Count(&count).Error)
		assert.Zero(t, count)
	}
	var twoFACount int64
	require.NoError(t, db.Model(&model.TwoFA{}).Where("user_id = ? AND is_enabled = ?", sub.Id, true).Count(&twoFACount).Error)
	assert.EqualValues(t, 1, twoFACount, "reset_password must not bypass sub-account 2FA")
	require.NoError(t, db.Where("user_id = ?", sub.Id).Delete(&model.TwoFA{}).Error)

	// 5. Parent cannot re-enable a sub-account disabled by root/auto-response.
	adminSettings := sub.GetSetting()
	adminSettings.AdminDisabled = true
	sub.SetSetting(adminSettings)
	sub.Status = common.UserStatusDisabled
	require.NoError(t, sub.Update(false))
	_, enableBlocked := callParent(ManageSubAccount, sub.Id, `{"action":"enable"}`, proofFor(service.VerificationScopeSubAccountManage, fmt.Sprintf(`{"user_id":%d,"action":"enable"}`, sub.Id)), false)
	assert.False(t, enableBlocked.Success)
	assert.Contains(t, enableBlocked.Message, "only be re-enabled by root")
	require.NoError(t, db.First(&sub, sub.Id).Error)
	assert.Equal(t, common.UserStatusDisabled, sub.Status)

	// Re-enable cleanly as root would.
	adminSettings.AdminDisabled = false
	sub.SetSetting(adminSettings)
	sub.Status = common.UserStatusEnabled
	sub.MustChangePassword = false
	require.NoError(t, sub.Update(false))

	// 6. Parent lockout blocks ValidateLoginSession, RefreshLoginSession,
	// pending ForcePasswordChange, PAT identity, and Login (without password oracle).
	subBundle, err := service.CreateLoginSession(sub.Id, "password", "127.0.0.1", "sub-test")
	require.NoError(t, err)
	subIdentity, err := service.ParseAccessToken(subBundle.AccessToken)
	require.NoError(t, err)
	subPAT := seedPAT("pat-hash-lockout")

	// Start a force-password-change flow while parent is active.
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", sub.Id).Update("must_change_password", true).Error)
	require.NoError(t, db.First(&sub, sub.Id).Error)
	forceChallenge, err := service.StartForcePasswordChange(&sub, "password", "", nil)
	require.NoError(t, err)
	require.NotNil(t, forceChallenge)

	// Disable parent supplier -> sub-account is immediately locked out everywhere.
	parent.Status = common.UserStatusDisabled
	require.NoError(t, parent.Update(false))
	model.RevokeSubAccountSessions(parent.Id, "parent_disabled")

	_, _, err = service.ValidateLoginSession(subIdentity)
	assert.ErrorIs(t, err, service.ErrLoginSessionRevoked)
	_, _, err = service.RefreshLoginSession(subBundle.RefreshToken, subBundle.Session.SID, "127.0.0.1", "sub-test")
	assert.ErrorIs(t, err, service.ErrLoginSessionRevoked)
	_, err = service.CompleteForcePasswordChange(forceChallenge.FlowToken, "NewStrongPass!999", "127.0.0.1", "sub-test")
	assert.ErrorIs(t, err, model.ErrUserSessionInactive)
	err = model.ValidateAccessTokenIdentity(model.AuthSessionIdentity{
		UserID: sub.Id, SessionID: model.AccessTokenSessionID(subPAT.Id),
		UserAuthVersion: sub.AuthVersion, SessionVersion: model.AccessTokenSessionVersion,
	})
	assert.ErrorIs(t, err, model.ErrUserSessionInactive)

	// Login with the correct password while parent is disabled must return the
	// exact same message as wrong password (no oracle) and write login.failed.
	loginRec := httptest.NewRecorder()
	loginCtx, _ := gin.CreateTestContext(loginRec)
	loginCtx.Request = httptest.NewRequest(http.MethodPost, "/api/user/login", strings.NewReader(fmt.Sprintf(`{"username":%q,"password":%q}`, sub.Username, resetResp.Data.Password)))
	loginCtx.Request.RemoteAddr = "198.51.100.77:12345"
	loginCtx.Request.Header.Set("Content-Type", "application/json")
	Login(loginCtx)
	assert.Contains(t, loginRec.Body.String(), "Username or password is incorrect, or user has been banned")
	var loginFailCount int64
	require.NoError(t, db.Model(&model.AuditLog{}).Where("action = ? AND user_id = ? AND success = ?", "login.failed", sub.Id, false).Count(&loginFailCount).Error)
	assert.EqualValues(t, 1, loginFailCount)

	// 7. Root HardDelete on a sub-account transfers its channels with the
	// transfer marker so they are neither orphaned nor exposed unredacted.
	parent.Status = common.UserStatusEnabled
	require.NoError(t, parent.Update(false))
	subCh := model.Channel{Name: "hard-delete-sub-ch", Key: "sk-sub", CreatorId: sub.Id}
	require.NoError(t, db.Create(&subCh).Error)
	_, err = model.HardDeleteUserById(sub.Id)
	require.NoError(t, err)
	require.NoError(t, db.First(&subCh, subCh.Id).Error)
	assert.Equal(t, parent.Id, subCh.CreatorId)
	assert.True(t, channelTransferredFromSubAccount(&subCh))
}

func TestSupplierSubAccountPerSupplierLimit(t *testing.T) {
	db := setupManageUserTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Channel{}))
	previousPolicy := system_setting.GetChannelCreatePolicySetting()
	t.Cleanup(func() { system_setting.SetChannelCreatePolicySetting(previousPolicy) })
	policy := previousPolicy
	policy.MaxSubAccounts = 1
	system_setting.SetChannelCreatePolicySetting(policy)

	root := model.User{Username: "limit-root", Password: "hash", Role: common.RoleRootUser, Status: common.UserStatusEnabled, AuthVersion: 1, AffCode: "limit-root"}
	supplier := model.User{Username: "limit-supplier", Password: "hash", Role: common.RoleAdminUser, Status: common.UserStatusEnabled, AuthVersion: 1, AffCode: "limit-sup"}
	commonUser := model.User{Username: "limit-common", Password: "hash", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, AuthVersion: 1, AffCode: "limit-com"}
	require.NoError(t, db.Create(&root).Error)
	require.NoError(t, db.Create(&supplier).Error)
	require.NoError(t, db.Create(&commonUser).Error)

	// Seed an unrelated UserSetting field so we verify updates preserve it.
	seededSetting := supplier.GetSetting()
	seededSetting.Language = "zh"
	require.NoError(t, model.UpdateUserSetting(supplier.Id, seededSetting))
	require.NoError(t, model.PublishUserAuthCache(root.Id))
	require.NoError(t, model.PublishUserAuthCache(supplier.Id))

	rootBundle, err := service.CreateLoginSession(root.Id, "password", "127.0.0.1", "limit-test")
	require.NoError(t, err)
	rootIdentity, err := service.ParseAccessToken(rootBundle.AccessToken)
	require.NoError(t, err)
	supplierBundle, err := service.CreateLoginSession(supplier.Id, "password", "127.0.0.1", "limit-test")
	require.NoError(t, err)
	supplierIdentity, err := service.ParseAccessToken(supplierBundle.AccessToken)
	require.NoError(t, err)

	proofFor := func(id service.AuthIdentity, scope string, context string) string {
		binding, err := service.BindVerificationOperation(service.VerificationOperation{Scope: scope, Context: []byte(context)})
		require.NoError(t, err)
		proof, _, err := service.IssueSecurityProof(id, service.VerificationMethodPassword, binding)
		require.NoError(t, err)
		return proof
	}

	callRoot := func(handler gin.HandlerFunc, method string, target string, body string, proof string) (int, []byte) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(method, target, strings.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		if proof != "" {
			c.Request.Header.Set("X-Security-Proof", proof)
		}
		c.Set("id", root.Id)
		c.Set("role", common.RoleRootUser)
		c.Set("username", root.Username)
		c.Set("session_id", rootIdentity.SessionID)
		c.Set("auth_version", rootIdentity.UserAuthVersion)
		c.Set("session_version", rootIdentity.SessionVersion)
		handler(c)
		return rec.Code, rec.Body.Bytes()
	}

	callSupplier := func(handler gin.HandlerFunc, body string, proof string) subAccountResponse {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/supplier/sub-accounts", strings.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		if proof != "" {
			c.Request.Header.Set("X-Security-Proof", proof)
		}
		c.Set("id", supplier.Id)
		c.Set("role", common.RoleAdminUser)
		c.Set("username", supplier.Username)
		c.Set("session_id", supplierIdentity.SessionID)
		c.Set("auth_version", supplierIdentity.UserAuthVersion)
		c.Set("session_version", supplierIdentity.SessionVersion)
		handler(c)
		var resp subAccountResponse
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &resp), rec.Body.String())
		return resp
	}

	getUser := func(id int) *int {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/user/%d", id), nil)
		c.Params = gin.Params{{Key: "id", Value: fmt.Sprint(id)}}
		c.Set("id", root.Id)
		c.Set("role", common.RoleRootUser)
		GetUser(c)
		var resp struct {
			Success bool `json:"success"`
			Data    struct {
				MaxSubAccounts *int `json:"max_sub_accounts"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &resp), rec.Body.String())
		require.True(t, resp.Success)
		return resp.Data.MaxSubAccounts
	}

	// Default: no override, supplier gets global limit (1), GetChannelCreatePolicy reports global default.
	assert.Nil(t, getUser(supplier.Id))
	assert.Equal(t, 1, callSupplier(ListSubAccounts, "", "").Data.Limit)
	_, policyRaw := callRoot(GetChannelCreatePolicy, http.MethodGet, "/api/channel/create_policy", "", "")
	var policyResp struct {
		Success bool `json:"success"`
		Data    struct {
			MaxSubAccounts int `json:"max_sub_accounts"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(policyRaw, &policyResp))
	assert.Equal(t, 1, policyResp.Data.MaxSubAccounts)

	// Root overrides supplier's limit to 2; unrelated UserSetting fields stay intact.
	_, raw := callRoot(UpdateUser, http.MethodPut, "/api/user/", fmt.Sprintf(`{"id":%d,"username":%q,"display_name":"Sup","group":"default","max_sub_accounts":2}`, supplier.Id, supplier.Username), "")
	var basicResp struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, common.Unmarshal(raw, &basicResp))
	require.True(t, basicResp.Success, basicResp.Message)

	override := getUser(supplier.Id)
	require.NotNil(t, override)
	assert.Equal(t, 2, *override)
	assert.Equal(t, 2, callSupplier(ListSubAccounts, "", "").Data.Limit)

	reloaded, err := model.GetUserById(supplier.Id, false)
	require.NoError(t, err)
	assert.Equal(t, "zh", reloaded.GetSetting().Language)

	// Omitting max_sub_accounts on a subsequent edit keeps the existing override (2).
	_, raw = callRoot(UpdateUser, http.MethodPut, "/api/user/", fmt.Sprintf(`{"id":%d,"username":%q,"display_name":"Sup","group":"default","remark":"keep"}`, supplier.Id, supplier.Username), "")
	require.NoError(t, common.Unmarshal(raw, &basicResp))
	require.True(t, basicResp.Success, basicResp.Message)
	override = getUser(supplier.Id)
	require.NotNil(t, override)
	assert.Equal(t, 2, *override)

	// Supplier can now create 2 sub-accounts (above global default 1), and the 3rd hits the cap.
	first := callSupplier(CreateSubAccount, `{"username":"limit-sub-1"}`, proofFor(supplierIdentity, service.VerificationScopeSubAccountCreate, `{"username":"limit-sub-1"}`))
	require.True(t, first.Success, first.Message)
	second := callSupplier(CreateSubAccount, `{"username":"limit-sub-2"}`, proofFor(supplierIdentity, service.VerificationScopeSubAccountCreate, `{"username":"limit-sub-2"}`))
	require.True(t, second.Success, second.Message)
	third := callSupplier(CreateSubAccount, `{"username":"limit-sub-3"}`, proofFor(supplierIdentity, service.VerificationScopeSubAccountCreate, `{"username":"limit-sub-3"}`))
	assert.False(t, third.Success)
	assert.Equal(t, "Sub-account limit reached", third.Message)

	// Root sets override to 0 (valid explicit zero).
	_, raw = callRoot(UpdateUser, http.MethodPut, "/api/user/", fmt.Sprintf(`{"id":%d,"username":%q,"display_name":"Sup","group":"default","max_sub_accounts":0}`, supplier.Id, supplier.Username), "")
	require.NoError(t, common.Unmarshal(raw, &basicResp))
	require.True(t, basicResp.Success, basicResp.Message)
	override = getUser(supplier.Id)
	require.NotNil(t, override)
	assert.Equal(t, 0, *override)
	assert.Equal(t, 0, callSupplier(ListSubAccounts, "", "").Data.Limit)

	// Root clears override with explicit null -> reverts to global default (1).
	_, raw = callRoot(UpdateUser, http.MethodPut, "/api/user/", fmt.Sprintf(`{"id":%d,"username":%q,"display_name":"Sup","group":"default","max_sub_accounts":null}`, supplier.Id, supplier.Username), "")
	require.NoError(t, common.Unmarshal(raw, &basicResp))
	require.True(t, basicResp.Success, basicResp.Message)
	assert.Nil(t, getUser(supplier.Id))
	assert.Equal(t, 1, callSupplier(ListSubAccounts, "", "").Data.Limit)

	// Invalid bounds and non-top-level targets are rejected.
	for _, tc := range []struct {
		name string
		body string
		want string
	}{
		{
			name: "negative limit",
			body: fmt.Sprintf(`{"id":%d,"username":%q,"group":"default","max_sub_accounts":-1}`, supplier.Id, supplier.Username),
			want: "Sub-account limit must be an integer between 0 and",
		},
		{
			name: "above max",
			body: fmt.Sprintf(`{"id":%d,"username":%q,"group":"default","max_sub_accounts":%d}`, supplier.Id, supplier.Username, system_setting.MaxMaxSubAccounts+1),
			want: "Sub-account limit must be an integer between 0 and",
		},
		{
			name: "common user rejected",
			body: fmt.Sprintf(`{"id":%d,"username":%q,"group":"default","max_sub_accounts":5}`, commonUser.Id, commonUser.Username),
			want: "Only top-level supplier administrators can configure a sub-account limit",
		},
		{
			name: "sub-account rejected",
			body: fmt.Sprintf(`{"id":%d,"username":"limit-sub-1","group":"default","max_sub_accounts":5}`, first.Data.Id),
			want: "Only top-level supplier administrators can configure a sub-account limit",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, respRaw := callRoot(UpdateUser, http.MethodPut, "/api/user/", tc.body, "")
			var r struct {
				Success bool   `json:"success"`
				Message string `json:"message"`
			}
			require.NoError(t, common.Unmarshal(respRaw, &r))
			assert.False(t, r.Success)
			assert.Contains(t, r.Message, tc.want)
		})
	}

	// CreateUser supports setting max_sub_accounts directly on a new top-level supplier.
	createProof := proofFor(rootIdentity, service.VerificationScopeAdminUserCreate, fmt.Sprintf(`{"role":%d}`, common.RoleAdminUser))
	_, createRaw := callRoot(CreateUser, http.MethodPost, "/api/user/", fmt.Sprintf(`{"username":"new-supplier","password":"StrongPassword!12345","role":%d,"max_sub_accounts":7}`, common.RoleAdminUser), createProof)
	require.NoError(t, common.Unmarshal(createRaw, &basicResp))
	require.True(t, basicResp.Success, basicResp.Message)

	var created model.User
	require.NoError(t, db.Where("username = ?", "new-supplier").First(&created).Error)
	createdOverride := getUser(created.Id)
	require.NotNil(t, createdOverride)
	assert.Equal(t, 7, *createdOverride)
}
