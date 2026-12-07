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
