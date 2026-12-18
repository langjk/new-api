package controller

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// Supplier sub-accounts are login accounts a top-level supplier admin opens
// for its own suppliers. Following OWASP ASVS 5.0 6.4.1 and 6.4.6, the
// parent never chooses a sub-account's password: the system generates the
// initial and every reset password, shows it to the parent once, and the
// sub-account must replace it at its first login.

type subAccountRequest struct {
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Remark      string `json:"remark"`
}

// requireTopLevelSupplier admits only non-root supplier admins without a
// parent on a browser session: root manages users through the user admin
// routes, a sub-account cannot own sub-accounts, and access tokens (including
// legacy tokens) cannot administer sub-account logins.
func requireTopLevelSupplier(c *gin.Context) (*model.User, bool) {
	if c.GetBool("use_access_token") {
		common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("a dashboard login session is required"), gin.H{"code": "AUTH_SESSION_REQUIRED"})
		return nil, false
	}
	if c.GetInt("role") != common.RoleAdminUser {
		common.ApiErrorT(c, "Only top-level supplier administrators can manage sub-accounts")
		return nil, false
	}
	caller, err := model.GetUserById(c.GetInt("id"), false)
	if err != nil {
		common.ApiError(c, err)
		return nil, false
	}
	if caller.ParentId != 0 {
		common.ApiErrorT(c, "Only top-level supplier administrators can manage sub-accounts")
		return nil, false
	}
	return caller, true
}

func writeSubAccountError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		common.ApiErrorT(c, "Sub-account does not exist")
	case errors.Is(err, model.ErrSubAccountLimitReached):
		common.ApiErrorT(c, "Sub-account limit reached")
	case errors.Is(err, model.ErrSubAccountParentInvalid):
		common.ApiErrorT(c, "Only top-level supplier administrators can manage sub-accounts")
	default:
		common.ApiError(c, err)
	}
}

// loadCallerSubAccount resolves the :id path parameter to one of the caller's
// live sub-accounts; any other id is reported as missing.
func loadCallerSubAccount(c *gin.Context) *model.User {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return nil
	}
	sub, err := model.GetSubAccount(c.GetInt("id"), id)
	if err != nil {
		writeSubAccountError(c, err)
		return nil
	}
	return sub
}

func ListSubAccounts(c *gin.Context) {
	caller, ok := requireTopLevelSupplier(c)
	if !ok {
		return
	}
	items, err := model.ListSubAccounts(caller.Id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"items": items,
		"limit": model.ResolveSubAccountLimit(caller, system_setting.GetChannelCreatePolicySetting().MaxSubAccounts),
	})
}

func CreateSubAccount(c *gin.Context) {
	if _, ok := requireTopLevelSupplier(c); !ok {
		return
	}
	var req subAccountRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	sub := model.User{
		Username:    strings.TrimSpace(req.Username),
		DisplayName: strings.TrimSpace(req.DisplayName),
		Remark:      strings.TrimSpace(req.Remark),
	}
	if sub.Username == "" {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if sub.DisplayName == "" {
		sub.DisplayName = sub.Username
	}
	if err := common.Validate.StructPartial(&sub, "Username", "DisplayName", "Remark"); err != nil {
		common.ApiErrorT(c, "Invalid input {{error}}", map[string]any{"error": err.Error()})
		return
	}
	exists, err := model.CheckUserExistOrDeleted(sub.Username, "")
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if exists {
		common.ApiErrorT(c, "Username already exists or has been deleted")
		return
	}
	authorization := requireAdminUserProof(c, service.VerificationScopeSubAccountCreate, service.SubAccountCreateContext{Username: sub.Username})
	if authorization == nil {
		return
	}
	password, err := common.GenerateStrongAccountPassword()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	sub.Password = password
	if err := model.CreateSubAccount(c.GetInt("id"), &sub, system_setting.GetChannelCreatePolicySetting().MaxSubAccounts); err != nil {
		writeSubAccountError(c, err)
		return
	}
	sub.FinishInsert(0)
	recordManageAuditFor(c, sub.Id, "sub_account.create", map[string]any{
		"username":            sub.Username,
		"id":                  sub.Id,
		"verification_method": authorization.Method,
	})
	setAuthNoStore(c)
	common.ApiSuccess(c, gin.H{"id": sub.Id, "username": sub.Username, "password": password})
}

func UpdateSubAccount(c *gin.Context) {
	if _, ok := requireTopLevelSupplier(c); !ok {
		return
	}
	sub := loadCallerSubAccount(c)
	if sub == nil {
		return
	}
	var req subAccountRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	sub.DisplayName = strings.TrimSpace(req.DisplayName)
	sub.Remark = strings.TrimSpace(req.Remark)
	if sub.DisplayName == "" {
		sub.DisplayName = sub.Username
	}
	if err := common.Validate.StructPartial(sub, "DisplayName", "Remark"); err != nil {
		common.ApiErrorT(c, "Invalid input {{error}}", map[string]any{"error": err.Error()})
		return
	}
	if err := sub.Edit(false); err != nil {
		common.ApiError(c, err)
		return
	}
	recordManageAuditFor(c, sub.Id, "sub_account.update", map[string]any{
		"username": sub.Username,
		"id":       sub.Id,
	})
	common.ApiSuccess(c, nil)
}

// ManageSubAccount disables, enables, signs out, resets the password of, or
// deletes one of the caller's sub-accounts. Every action needs a fresh
// security verification bound to the sub-account and the action, and every
// action except enable ends the sub-account's sessions (OWASP ASVS 5.0
// 7.4.2, 7.4.5).
func ManageSubAccount(c *gin.Context) {
	if _, ok := requireTopLevelSupplier(c); !ok {
		return
	}
	sub := loadCallerSubAccount(c)
	if sub == nil {
		return
	}
	var req struct {
		Action string `json:"action"`
	}
	if err := common.DecodeJson(c.Request.Body, &req); err != nil || !slices.Contains(service.SubAccountManageActions, req.Action) {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if req.Action == "enable" && sub.GetSetting().AdminDisabled {
		common.ApiErrorT(c, "This sub-account was disabled by a system administrator and can only be re-enabled by root")
		return
	}
	authorization := requireAdminUserProof(c, service.VerificationScopeSubAccountManage, service.SubAccountManageContext{UserID: sub.Id, Action: req.Action})
	if authorization == nil {
		return
	}
	params := map[string]any{
		"action":              req.Action,
		"username":            sub.Username,
		"id":                  sub.Id,
		"verification_method": authorization.Method,
	}
	data := gin.H{}
	switch req.Action {
	case "disable", "enable":
		if req.Action == "enable" {
			// Re-check authoritative DB state after step-up to prevent racing
			// with a concurrent root ban or security auto-disable.
			latest, err := model.GetSubAccount(c.GetInt("id"), sub.Id)
			if err != nil {
				writeSubAccountError(c, err)
				return
			}
			if latest.GetSetting().AdminDisabled {
				common.ApiErrorT(c, "This sub-account was disabled by a system administrator and can only be re-enabled by root")
				return
			}
			sub = latest
		}
		sub.Status = common.UserStatusDisabled
		if req.Action == "enable" {
			sub.Status = common.UserStatusEnabled
		}
		// A status change raises the auth version, which ends every session.
		if err := sub.Update(false); err != nil {
			common.ApiError(c, err)
			return
		}
		if req.Action == "disable" {
			revokedAccessTokens, err := model.RevokeSubAccountAccessTokens(sub.Id)
			if err != nil {
				common.ApiError(c, err)
				return
			}
			params["revoked_access_tokens"] = revokedAccessTokens
		}
		if err := model.InvalidateUserTokensCache(sub.Id); err != nil {
			common.SysLog(common.LogText("failed to invalidate tokens cache for user %d: %s", sub.Id, err.Error()))
		}
	case "logout":
		revoked, err := model.RevokeAllUserSessions(sub.Id, "supplier_force_logout")
		if err != nil {
			common.ApiError(c, err)
			return
		}
		revokedAccessTokens, err := model.RevokeSubAccountAccessTokens(sub.Id)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		params["revoked_sessions"] = revoked
		params["revoked_access_tokens"] = revokedAccessTokens
	case "reset_password":
		password, err := common.GenerateStrongAccountPassword()
		if err != nil {
			common.ApiError(c, err)
			return
		}
		// Edit stores the hash, forces a change at the next login and ends
		// every session. Also revoke PATs, passkeys, OAuth bindings, and
		// recovery email so a former operator cannot regain access.
		sub.Password = password
		if err := sub.Edit(true); err != nil {
			common.ApiError(c, err)
			return
		}
		revokedAccessTokens, err := model.ResetSubAccountCredentials(sub.Id)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		if err := model.InvalidateUserTokensCache(sub.Id); err != nil {
			common.SysLog(common.LogText("failed to invalidate tokens cache for user %d: %s", sub.Id, err.Error()))
		}
		params["revoked_access_tokens"] = revokedAccessTokens
		data["password"] = password
	case "delete":
		revokedAccessTokens, err := sub.DeleteSubAccount()
		if err != nil {
			writeSubAccountError(c, err)
			return
		}
		if err := model.InvalidateUserTokensCache(sub.Id); err != nil {
			common.SysLog(common.LogText("failed to invalidate tokens cache for user %d: %s", sub.Id, err.Error()))
		}
		params["revoked_access_tokens"] = revokedAccessTokens
	}
	recordManageAuditFor(c, sub.Id, "sub_account.manage", params)
	setAuthNoStore(c)
	common.ApiSuccess(c, data)
}
