package service

import (
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/gorm"
)

const (
	LoginVerificationTTL   = 5 * time.Minute
	ForcePasswordChangeTTL = 10 * time.Minute
)

type LoginChallenge struct {
	RequireVerification bool                       `json:"require_verification"`
	FlowToken           string                     `json:"flow_token"`
	ExpiresAt           int64                      `json:"expires_at"`
	Methods             []VerificationMethodOption `json:"methods"`
}

type ForcePasswordChangeChallenge struct {
	RequirePasswordChange     bool   `json:"require_password_change"`
	FlowToken                 string `json:"flow_token"`
	ExpiresAt                 int64  `json:"expires_at"`
	PasswordEncryptionEnabled bool   `json:"password_encryption_enabled"`
}

type LoginVerificationResult struct {
	Bundle                  *AuthBundle
	PasswordChangeChallenge *ForcePasswordChangeChallenge
	Migration               *LegacyGitHubMigration
	VerificationMethod      string
}

type forcePasswordChangePayload struct {
	AuthVersion           int64  `json:"auth_version"`
	LoginMethod           string `json:"login_method"`
	VerificationMethod    string `json:"verification_method,omitempty"`
	PendingGitHubID       string `json:"pending_github_id,omitempty"`
	PendingGitHubLegacyID string `json:"pending_github_legacy_id,omitempty"`
}

// LegacyGitHubMigration is a GitHub binding rewrite from the stored login name
// to the numeric account ID. On the login path it waits for the login
// verification and is written in the transaction that issues the session.
type LegacyGitHubMigration struct {
	GitHubID string
	LegacyID string
}

// loginFlowPayload stays comparable; completion compares it with the bound copy.
type loginFlowPayload struct {
	AuthVersion int64  `json:"auth_version"`
	LoginMethod string `json:"login_method"`
	// The GitHub binding rewrite waiting for this verification, if any.
	PendingGitHubID       string `json:"pending_github_id,omitempty"`
	PendingGitHubLegacyID string `json:"pending_github_legacy_id,omitempty"`
}

// LoginVerification is server-owned state read from a primary-authenticated flow.
// It is never constructed from a user ID or an authentication claim in a request.
type LoginVerification struct {
	Flow    *model.AuthFlow
	State   *model.UserVerificationState
	payload loginFlowPayload
}

func StartLoginVerification(user *model.User, loginMethod string, migration *LegacyGitHubMigration) (*LoginChallenge, error) {
	if user == nil || user.Id <= 0 || user.AuthVersion <= 0 || loginMethod == "" {
		return nil, model.ErrAuthFlowInvalid
	}
	state, err := model.GetUserVerificationState(user.Id)
	if err != nil {
		return nil, err
	}
	if state.Status != common.UserStatusEnabled || state.AuthVersion != user.AuthVersion {
		return nil, model.ErrUserSessionInactive
	}
	methods, err := securityVerificationPolicy(VerificationScopeLogin, *state)
	if err != nil || len(methods) == 0 {
		if err == nil && migration != nil {
			// The rewrite is written only after a verification, so a login that
			// no longer requires one cannot carry it.
			return nil, ErrVerificationUnavailable
		}
		return nil, err
	}
	available := false
	for _, method := range methods {
		available = available || method.Available
	}
	if !available {
		return nil, ErrVerificationUnavailable
	}
	payload := loginFlowPayload{AuthVersion: state.AuthVersion, LoginMethod: loginMethod}
	if migration != nil {
		payload.PendingGitHubID, payload.PendingGitHubLegacyID = migration.GitHubID, migration.LegacyID
	}
	encoded, err := common.Marshal(payload)
	if err != nil {
		return nil, err
	}
	expiresAt := time.Now().Add(LoginVerificationTTL)
	token, _, err := model.CreateAuthFlow(model.AuthFlowCreate{
		Purpose: model.AuthFlowPurposeLoginVerification, UserId: user.Id,
		Payload: string(encoded), ExpiresAt: expiresAt,
	})
	if err != nil {
		return nil, err
	}
	return &LoginChallenge{RequireVerification: true, FlowToken: token, ExpiresAt: expiresAt.Unix(), Methods: methods}, nil
}

func RequireLoginVerification(token, method string) (*LoginVerification, error) {
	flow, err := model.GetAuthFlow(token, model.AuthFlowMatch{Purpose: model.AuthFlowPurposeLoginVerification})
	if err != nil {
		return nil, err
	}
	var payload loginFlowPayload
	if err := common.UnmarshalJsonStr(flow.Payload, &payload); err != nil || payload.AuthVersion <= 0 || payload.LoginMethod == "" {
		return nil, model.ErrAuthFlowInvalid
	}
	state, err := model.GetUserVerificationState(flow.UserId)
	if err != nil {
		return nil, err
	}
	if state.Status != common.UserStatusEnabled || state.AuthVersion != payload.AuthVersion {
		return nil, model.ErrUserSessionInactive
	}
	active, err := model.SubAccountActiveForRole(state.UserID, state.Role)
	if err != nil {
		return nil, err
	}
	if !active {
		return nil, model.ErrUserSessionInactive
	}
	if err := requireLoginVerificationMethod(state, method); err != nil {
		return nil, err
	}
	return &LoginVerification{Flow: flow, State: state, payload: payload}, nil
}

func requireLoginVerificationMethod(state *model.UserVerificationState, method string) error {
	methods, err := securityVerificationPolicy(VerificationScopeLogin, *state)
	if err != nil {
		return err
	}
	for _, option := range methods {
		if option.Method != method {
			continue
		}
		if !option.Available {
			return ErrVerificationUnavailable
		}
		return nil
	}
	return ErrProofMethod
}

func VerifyLoginCode(token, code, ip, userAgent string) (*LoginVerificationResult, error) {
	verification, err := RequireLoginVerification(token, VerificationMethodTwoFA)
	if err != nil {
		return nil, err
	}
	twoFA, err := model.GetTwoFAByUserId(verification.State.UserID)
	if err != nil {
		return nil, err
	}
	if err := VerifyTwoFactorCode(twoFA, code); err != nil {
		return nil, err
	}
	return CompleteLoginVerification(token, verification, VerificationMethodTwoFA, ip, userAgent)
}

// CompleteLoginVerification must only run after a concrete factor ceremony.
// Recheck the bound version and method while consuming the flow and either
// creating the session or transitioning to a forced password change flow
// atomically; a different request cannot reuse this authorization.
func CompleteLoginVerification(token string, verification *LoginVerification, method, ip, userAgent string) (*LoginVerificationResult, error) {
	if verification == nil || verification.Flow == nil || verification.State == nil {
		return nil, model.ErrAuthFlowInvalid
	}
	session, refreshSecret, err := newLoginSession(verification.State.UserID, verification.payload.AuthVersion, verification.payload.LoginMethod, ip, userAgent)
	if err != nil {
		return nil, err
	}
	var migration *LegacyGitHubMigration
	outcome, err := model.CompleteLoginVerificationFlow(
		token,
		session,
		func(_ *model.AuthFlow, state *model.UserVerificationState) (model.AuthFlowCreate, error) {
			nextPayload := forcePasswordChangePayload{
				AuthVersion:           state.AuthVersion,
				LoginMethod:           verification.payload.LoginMethod,
				VerificationMethod:    method,
				PendingGitHubID:       verification.payload.PendingGitHubID,
				PendingGitHubLegacyID: verification.payload.PendingGitHubLegacyID,
			}
			encoded, err := common.Marshal(nextPayload)
			if err != nil {
				return model.AuthFlowCreate{}, err
			}
			return model.AuthFlowCreate{
				Purpose:   model.AuthFlowPurposeForcePasswordChange,
				UserId:    state.UserID,
				Payload:   string(encoded),
				ExpiresAt: time.Now().Add(ForcePasswordChangeTTL),
			}, nil
		},
		func(tx *gorm.DB, flow *model.AuthFlow, state *model.UserVerificationState, deferToPasswordChange bool) error {
			var payload loginFlowPayload
			if flow.Id != verification.Flow.Id || common.UnmarshalJsonStr(flow.Payload, &payload) != nil || payload != verification.payload {
				return model.ErrAuthFlowInvalid
			}
			active, err := model.SubAccountActiveForRole(state.UserID, state.Role)
			if err != nil {
				return err
			}
			if !active {
				return model.ErrUserSessionInactive
			}
			if err := requireLoginVerificationMethod(state, method); err != nil {
				return err
			}
			if deferToPasswordChange || payload.PendingGitHubID == "" {
				return nil
			}
			// A binding that was relinked while the challenge was open is left as it
			// is and the login continues without the rewrite.
			written, err := model.MigrateLegacyGitHubBindingWithTx(tx, state.UserID, payload.PendingGitHubLegacyID, payload.PendingGitHubID)
			if err != nil {
				return err
			}
			if written {
				migration = &LegacyGitHubMigration{GitHubID: payload.PendingGitHubID, LegacyID: payload.PendingGitHubLegacyID}
			}
			return nil
		},
	)
	if err != nil {
		return nil, err
	}
	if !outcome.SessionCreated {
		return &LoginVerificationResult{
			PasswordChangeChallenge: &ForcePasswordChangeChallenge{
				RequirePasswordChange:     true,
				FlowToken:                 outcome.PasswordChangeFlowToken,
				ExpiresAt:                 outcome.PasswordChangeExpiresAt.Unix(),
				PasswordEncryptionEnabled: common.PasswordLoginEncryptionEnabled,
			},
			VerificationMethod: method,
		}, nil
	}
	bundle, err := issueAuthBundle(session, session.SID+"."+refreshSecret, true)
	if err != nil {
		_, _ = model.RevokeUserSession(session.UserID, session.SID, "token_issue_failed")
		return nil, err
	}
	return &LoginVerificationResult{
		Bundle:             bundle,
		Migration:          migration,
		VerificationMethod: method,
	}, nil
}

// StartForcePasswordChange checks authoritative user state and starts a
// one-time pre-session flow when the account must replace its password before
// receiving a dashboard session.
func StartForcePasswordChange(user *model.User, loginMethod, verificationMethod string, migration *LegacyGitHubMigration) (*ForcePasswordChangeChallenge, error) {
	if user == nil || user.Id <= 0 || user.AuthVersion <= 0 || loginMethod == "" {
		return nil, model.ErrAuthFlowInvalid
	}
	state, err := model.GetUserVerificationState(user.Id)
	if err != nil {
		return nil, err
	}
	if state.Status != common.UserStatusEnabled || state.AuthVersion != user.AuthVersion {
		return nil, model.ErrUserSessionInactive
	}
	if !state.MustChangePassword {
		return nil, nil
	}
	payload := forcePasswordChangePayload{
		AuthVersion:        state.AuthVersion,
		LoginMethod:        loginMethod,
		VerificationMethod: verificationMethod,
	}
	if migration != nil {
		payload.PendingGitHubID = migration.GitHubID
		payload.PendingGitHubLegacyID = migration.LegacyID
	}
	encoded, err := common.Marshal(payload)
	if err != nil {
		return nil, err
	}
	expiresAt := time.Now().Add(ForcePasswordChangeTTL)
	token, _, err := model.CreateAuthFlow(model.AuthFlowCreate{
		Purpose:   model.AuthFlowPurposeForcePasswordChange,
		UserId:    user.Id,
		Payload:   string(encoded),
		ExpiresAt: expiresAt,
	})
	if err != nil {
		return nil, err
	}
	return &ForcePasswordChangeChallenge{
		RequirePasswordChange:     true,
		FlowToken:                 token,
		ExpiresAt:                 expiresAt.Unix(),
		PasswordEncryptionEnabled: common.PasswordLoginEncryptionEnabled,
	}, nil
}

// CompleteForcePasswordChange validates the new strong password before
// consuming the flow so policy errors allow retrying within the same flow.
func CompleteForcePasswordChange(token, newPassword, ip, userAgent string) (*LoginVerificationResult, error) {
	flow, err := model.GetAuthFlow(token, model.AuthFlowMatch{Purpose: model.AuthFlowPurposeForcePasswordChange})
	if err != nil {
		return nil, err
	}
	var payload forcePasswordChangePayload
	if err := common.UnmarshalJsonStr(flow.Payload, &payload); err != nil || payload.AuthVersion <= 0 || payload.LoginMethod == "" {
		return nil, model.ErrAuthFlowInvalid
	}
	current, err := model.GetUserById(flow.UserId, true)
	if err != nil {
		return nil, err
	}
	if current.Status != common.UserStatusEnabled || current.AuthVersion != payload.AuthVersion {
		return nil, model.ErrUserSessionInactive
	}
	active, err := model.SubAccountActiveForRole(current.Id, current.Role)
	if err != nil {
		return nil, err
	}
	if !active {
		return nil, model.ErrUserSessionInactive
	}
	if !current.MustChangePassword {
		return nil, model.ErrAccountPasswordState
	}
	if err := common.ValidateNewAccountPassword(newPassword); err != nil {
		return nil, err
	}
	if current.Password != "" && common.ValidatePasswordAndHash(newPassword, current.Password) {
		return nil, common.ErrAccountPasswordSame
	}
	newPasswordHash, err := common.HashAccountPassword(newPassword)
	if err != nil {
		return nil, err
	}
	session, refreshSecret, err := newLoginSession(current.Id, payload.AuthVersion, payload.LoginMethod, ip, userAgent)
	if err != nil {
		return nil, err
	}
	var migration *LegacyGitHubMigration
	if err := model.CompleteForcePasswordChangeFlow(
		token,
		current.Id,
		payload.AuthVersion,
		newPassword,
		newPasswordHash,
		session,
		func(tx *gorm.DB, lockedFlow *model.AuthFlow, lockedUser *model.User) error {
			var lockedPayload forcePasswordChangePayload
			if lockedFlow.Id != flow.Id || common.UnmarshalJsonStr(lockedFlow.Payload, &lockedPayload) != nil || lockedPayload != payload {
				return model.ErrAuthFlowInvalid
			}
			active, err := model.SubAccountActiveForRole(lockedUser.Id, lockedUser.Role)
			if err != nil {
				return err
			}
			if !active {
				return model.ErrUserSessionInactive
			}
			if lockedPayload.PendingGitHubID == "" {
				return nil
			}
			written, err := model.MigrateLegacyGitHubBindingWithTx(tx, lockedUser.Id, lockedPayload.PendingGitHubLegacyID, lockedPayload.PendingGitHubID)
			if err != nil {
				return err
			}
			if written {
				migration = &LegacyGitHubMigration{GitHubID: lockedPayload.PendingGitHubID, LegacyID: lockedPayload.PendingGitHubLegacyID}
			}
			return nil
		},
	); err != nil {
		return nil, err
	}
	bundle, err := issueAuthBundle(session, session.SID+"."+refreshSecret, true)
	if err != nil {
		_, _ = model.RevokeUserSession(session.UserID, session.SID, "token_issue_failed")
		return nil, err
	}
	return &LoginVerificationResult{
		Bundle:             bundle,
		Migration:          migration,
		VerificationMethod: payload.VerificationMethod,
	}, nil
}
