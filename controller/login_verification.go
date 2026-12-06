package controller

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	passkeysvc "github.com/QuantumNous/new-api/service/passkey"
	"github.com/gin-gonic/gin"
	"github.com/go-webauthn/webauthn/protocol"
	webauthnlib "github.com/go-webauthn/webauthn/webauthn"
)

func VerifyLogin(c *gin.Context) {
	var request struct {
		FlowToken string `json:"flow_token"`
		Method    string `json:"method"`
		Code      string `json:"code"`
	}
	if common.DecodeJson(c.Request.Body, &request) != nil || request.FlowToken == "" || request.Code == "" {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if request.Method == "" {
		request.Method = service.VerificationMethodTwoFA
	}
	if request.Method != service.VerificationMethodTwoFA {
		writeSecurityOperationError(c, service.ErrProofMethod)
		return
	}
	result, err := service.VerifyLoginCode(request.FlowToken, request.Code, c.ClientIP(), c.Request.UserAgent())
	if err != nil {
		writeSecurityOperationError(c, err)
		recordSecurityFailureAudit(c, 0, 0, "", model.AuditCategoryLogin, "login.failed", c.Writer.Status(), map[string]any{
			"method":         "2fa",
			"failure_reason": "verification_failed",
		})
		return
	}
	if result.PasswordChangeChallenge != nil {
		setAuthNoStore(c)
		common.ApiSuccess(c, result.PasswordChangeChallenge)
		return
	}
	completeVerifiedLoginResponse(c, result.Bundle, service.VerificationMethodTwoFA, result.Migration)
}

func LoginPasskeyBegin(c *gin.Context) {
	var request struct {
		FlowToken string `json:"flow_token"`
		RPID      string `json:"rp_id"`
	}
	if common.DecodeJson(c.Request.Body, &request) != nil || request.FlowToken == "" {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	verification, err := service.RequireLoginVerification(request.FlowToken, service.VerificationMethodPasskey)
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	credential, err := model.GetPasskeyByUserID(verification.State.UserID)
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	credentialRPID := ""
	if credential.RPID != nil {
		credentialRPID = *credential.RPID
	}
	wa, rpIDs, err := passkeysvc.BuildLoginWebAuthn(c.Request, request.RPID, credentialRPID)
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	user := &model.User{Id: verification.State.UserID}
	options, sessionData, err := wa.BeginLogin(passkeysvc.NewWebAuthnUser(user, credential), webauthnlib.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	token, expiresAt, err := passkeysvc.CreateSessionDataFlow(model.AuthFlowPurposeLoginPasskey, passkeysvc.FlowSecurity{
		AuthSessionIdentity: model.AuthSessionIdentity{UserID: user.Id, UserAuthVersion: verification.State.AuthVersion},
		LoginFlowID:         verification.Flow.Id, LoginExpiresAt: verification.Flow.ExpiresAt.Unix(),
	}, sessionData)
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"flow_token": token, "expires_at": expiresAt, "options": options, "rp_ids": rpIDs})
}

func LoginPasskeyFinish(c *gin.Context) {
	var request struct {
		FlowToken        string          `json:"flow_token"`
		PasskeyFlowToken string          `json:"passkey_flow_token"`
		Credential       json.RawMessage `json:"credential"`
	}
	if common.DecodeJson(c.Request.Body, &request) != nil || request.FlowToken == "" || request.PasskeyFlowToken == "" || len(request.Credential) == 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	verification, err := service.RequireLoginVerification(request.FlowToken, service.VerificationMethodPasskey)
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(request.Credential)
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	identity := model.AuthSessionIdentity{UserID: verification.State.UserID, UserAuthVersion: verification.State.AuthVersion}
	sessionData, security, err := passkeysvc.PopSessionDataFlow(request.PasskeyFlowToken, model.AuthFlowPurposeLoginPasskey, identity)
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	c.Set("passkey_rp_id", sessionData.RelyingPartyID)
	if security.LoginFlowID != verification.Flow.Id || sessionData.UserVerification != protocol.VerificationRequired {
		writeSecurityOperationError(c, model.ErrAuthFlowInvalid)
		return
	}
	credential, err := model.GetPasskeyByUserID(identity.UserID)
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	wa, err := passkeysvc.BuildWebAuthnForRPID(c.Request, sessionData.RelyingPartyID)
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	if credential.RPID != nil && *credential.RPID != "" && *credential.RPID != sessionData.RelyingPartyID {
		writeSecurityOperationError(c, service.ErrVerificationFailed)
		return
	}
	validated, err := wa.ValidateLogin(passkeysvc.NewWebAuthnUser(&model.User{Id: identity.UserID}, credential), *sessionData, parsed)
	if err != nil {
		writeSecurityOperationError(c, err)
		recordSecurityFailureAudit(c, identity.UserID, 0, "", model.AuditCategoryLogin, "login.failed", c.Writer.Status(), map[string]any{
			"method":         "passkey",
			"failure_reason": "verification_failed",
		})
		return
	}
	if err := model.UpdatePasskeyAssertionState(identity.UserID, validated, time.Now(), sessionData.RelyingPartyID); err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	result, err := service.CompleteLoginVerification(request.FlowToken, verification, service.VerificationMethodPasskey, c.ClientIP(), c.Request.UserAgent())
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	if result.PasswordChangeChallenge != nil {
		setAuthNoStore(c)
		common.ApiSuccess(c, result.PasswordChangeChallenge)
		return
	}
	completeVerifiedLoginResponse(c, result.Bundle, service.VerificationMethodPasskey, result.Migration)
}

func CompleteForcePasswordChange(c *gin.Context) {
	var request struct {
		FlowToken            string `json:"flow_token"`
		NewPassword          string `json:"new_password"`
		NewPasswordEncrypted string `json:"new_password_encrypted"`
		EncryptionKeyID      string `json:"encryption_key_id"`
	}
	if common.DecodeJson(c.Request.Body, &request) != nil || request.FlowToken == "" {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	newPassword := request.NewPassword
	if common.PasswordLoginEncryptionEnabled {
		if request.NewPasswordEncrypted == "" || request.EncryptionKeyID == "" {
			common.ApiErrorT(c, "Invalid parameters")
			return
		}
		var err error
		newPassword, err = common.DecryptPassword(request.NewPasswordEncrypted, request.EncryptionKeyID)
		if err != nil {
			recordSecurityFailureAudit(c, 0, 0, "", model.AuditCategorySecurity, "user.force_password_change", http.StatusOK, map[string]any{
				"failure_reason": "decrypt_failed",
			})
			common.ApiErrorT(c, "Invalid parameters")
			return
		}
	}
	if newPassword == "" {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	result, err := service.CompleteForcePasswordChange(request.FlowToken, newPassword, c.ClientIP(), c.Request.UserAgent())
	if err != nil {
		writeSecurityOperationError(c, err)
		recordSecurityFailureAudit(c, 0, 0, "", model.AuditCategorySecurity, "user.force_password_change", c.Writer.Status(), map[string]any{
			"failure_reason": "rejected",
		})
		return
	}
	identity, err := service.ParseAccessToken(result.Bundle.AccessToken)
	if err != nil {
		writeAuthSessionError(c, err)
		return
	}
	user, err := model.GetSelfUserById(identity.UserID)
	if err != nil {
		writeAuthSessionError(c, err)
		return
	}
	notificationFailed := service.NotifyAccountSecurityChange(service.AccountMailLanguage(c, user.Id), user.Email, i18n.MsgSecurityEventPasswordUpdated) != nil
	auditParams := map[string]any{
		"login_method":         result.Bundle.Session.LoginMethod,
		"notification_warning": notificationFailed,
	}
	if result.VerificationMethod != "" {
		auditParams["verification_method"] = result.VerificationMethod
	}
	model.RecordAuditLog(c, model.AuditLog{
		UserId:    user.Id,
		Username:  user.Username,
		ActorRole: user.Role,
		Category:  model.AuditCategorySecurity,
		Action:    "user.force_password_change",
		Content:   auditContentEN("user.force_password_change", auditParams),
		Status:    http.StatusOK,
		Success:   true,
		Other: model.AuditOther{
			Op: &model.AuditOperation{Action: "user.force_password_change", Params: auditParams},
		},
	})
	completeVerifiedLoginResponse(c, result.Bundle, result.VerificationMethod, result.Migration)
}

func completeVerifiedLoginResponse(c *gin.Context, bundle *service.AuthBundle, method string, migration *service.LegacyGitHubMigration) {
	identity, err := service.ParseAccessToken(bundle.AccessToken)
	if err != nil {
		writeAuthSessionError(c, err)
		return
	}
	user, err := model.GetSelfUserById(identity.UserID)
	if err != nil {
		writeAuthSessionError(c, err)
		return
	}
	if method != "" {
		c.Set("login_verification_method", method)
	}
	if migration != nil {
		// The legacy GitHub binding was rewritten together with this session.
		notificationFailed := service.NotifyAccountSecurityChange(service.AccountMailLanguage(c, user.Id), user.Email, i18n.MsgSecurityEventLoginLinked, map[string]any{"Provider": "GitHub"}) != nil
		recordLegacyGitHubBindingAudit(c, user, true, map[string]any{
			"legacy_id": migration.LegacyID, "provider_user_id": migration.GitHubID,
			"verification_method": method, "notification_failed": notificationFailed,
		})
	}
	writeLoginResponse(c, user, bundle)
}
