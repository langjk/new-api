package model

import (
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// UserVerificationState is an authoritative, credential-free projection for
// choosing an authentication method. Loading it never fetches credential secrets.
type UserVerificationState struct {
	UserID             int
	Status             int
	Role               int
	AuthVersion        int64
	HasPassword        bool
	MustChangePassword bool
	HasTwoFA           bool
	TwoFALocked        bool
	HasPasskey         bool
}

func GetUserVerificationState(userID int) (*UserVerificationState, error) {
	return getUserVerificationState(DB, userID, false)
}

func getUserVerificationState(tx *gorm.DB, userID int, forUpdate bool) (*UserVerificationState, error) {
	if userID <= 0 {
		return nil, ErrUserSessionInvalid
	}
	var state UserVerificationState
	query := tx.Model(&User{}).Select(
		"id AS user_id, status, role, auth_version, CASE WHEN password <> '' THEN 1 ELSE 0 END AS has_password, "+
			"CASE WHEN must_change_password = ? THEN 1 ELSE 0 END AS must_change_password, "+
			"EXISTS (?) AS has_two_fa, EXISTS (?) AS two_fa_locked, EXISTS (?) AS has_passkey",
		true,
		tx.Model(&TwoFA{}).Select("1").Where("user_id = ? AND is_enabled = ?", userID, true),
		tx.Model(&TwoFA{}).Select("1").Where("user_id = ? AND is_enabled = ? AND locked_until > ?", userID, true, time.Now()),
		tx.Model(&PasskeyCredential{}).Select("1").Where("user_id = ?", userID),
	).Where("id = ?", userID)
	if forUpdate {
		query = lockForUpdate(query)
	}
	if err := query.Take(&state).Error; err != nil {
		return nil, err
	}
	return &state, nil
}

type LoginFlowOutcome struct {
	SessionCreated          bool
	PasswordChangeFlowToken string
	PasswordChangeExpiresAt time.Time
}

// CompleteLoginVerificationFlow commits the one-time login authorization and
// either issues the resulting session or transitions to a forced password
// change flow when the account requires one. The user lock serializes
// credential changes, flag checks, and session issuance.
func CompleteLoginVerificationFlow(
	token string,
	session *UserSession,
	nextPasswordChange func(*AuthFlow, *UserVerificationState) (AuthFlowCreate, error),
	validate func(*gorm.DB, *AuthFlow, *UserVerificationState, bool) error,
) (*LoginFlowOutcome, error) {
	if session == nil || nextPasswordChange == nil || validate == nil {
		return nil, ErrUserSessionInvalid
	}
	cacheDeadline := userSessionCacheDeadline()
	var outcome LoginFlowOutcome
	_, err := ConsumeAuthFlowWithAction(token, AuthFlowMatch{
		Purpose: AuthFlowPurposeLoginVerification, UserId: session.UserID,
	}, func(tx *gorm.DB, flow *AuthFlow) error {
		state, err := getUserVerificationState(tx, session.UserID, true)
		if err != nil {
			return err
		}
		if state.Status != common.UserStatusEnabled || state.AuthVersion != session.UserAuthVersion {
			return ErrUserSessionInactive
		}
		if err := validate(tx, flow, state, state.MustChangePassword); err != nil {
			return err
		}
		if state.MustChangePassword {
			nextInput, err := nextPasswordChange(flow, state)
			if err != nil {
				return err
			}
			pwToken, _, err := createAuthFlowWithTx(tx, nextInput)
			if err != nil {
				return err
			}
			outcome.PasswordChangeFlowToken = pwToken
			outcome.PasswordChangeExpiresAt = nextInput.ExpiresAt
			return nil
		}
		if err := ensureUserSessionLimitsWithTx(tx, session.UserID, time.Now().Unix(), true); err != nil {
			return err
		}
		if err := createUserSessionWithTx(tx, session); err != nil {
			return err
		}
		outcome.SessionCreated = true
		return nil
	})
	if err != nil {
		return nil, err
	}
	if outcome.SessionCreated {
		if err := publishCreatedUserSession(session, cacheDeadline); err != nil {
			return nil, err
		}
	}
	return &outcome, nil
}

// CompleteForcePasswordChangeFlow atomically consumes a one-time forced
// password change flow, updates the account password, clears
// must_change_password, bumps auth_version, and creates the new login session.
func CompleteForcePasswordChangeFlow(
	token string,
	userID int,
	expectedAuthVersion int64,
	newPassword string,
	newPasswordHash string,
	session *UserSession,
	validate func(*gorm.DB, *AuthFlow, *User) error,
) error {
	if userID <= 0 || expectedAuthVersion <= 0 || newPasswordHash == "" || session == nil || validate == nil {
		return ErrUserSessionInvalid
	}
	cacheDeadline := userSessionCacheDeadline()
	_, err := ConsumeAuthFlowWithAction(token, AuthFlowMatch{
		Purpose: AuthFlowPurposeForcePasswordChange, UserId: userID,
	}, func(tx *gorm.DB, flow *AuthFlow) error {
		var current User
		if err := lockForUpdate(tx).First(&current, userID).Error; err != nil {
			return err
		}
		if current.Status != common.UserStatusEnabled || current.AuthVersion != expectedAuthVersion {
			return ErrUserSessionInactive
		}
		if !current.MustChangePassword {
			return ErrAccountPasswordState
		}
		if current.Password != "" && common.ValidatePasswordAndHash(newPassword, current.Password) {
			return common.ErrAccountPasswordSame
		}
		if err := validate(tx, flow, &current); err != nil {
			return err
		}
		nextAuthVersion, err := IncrementUserAuthVersionWithTx(tx, userID)
		if err != nil {
			return err
		}
		if err := tx.Model(&User{}).Where("id = ?", userID).Updates(map[string]any{
			"password":             newPasswordHash,
			"must_change_password": false,
		}).Error; err != nil {
			return err
		}
		session.UserAuthVersion = nextAuthVersion
		if err := ensureUserSessionLimitsWithTx(tx, userID, time.Now().Unix(), false); err != nil {
			return err
		}
		return createUserSessionWithTx(tx, session)
	})
	if err != nil {
		return err
	}
	if err := PublishUserAuthCache(userID); err != nil {
		return err
	}
	if _, err := RevokeOtherUserSessions(userID, session.SID, "force_password_changed"); err != nil {
		return err
	}
	return publishCreatedUserSession(session, cacheDeadline)
}

func ensureUserSessionLimitsWithTx(tx *gorm.DB, userID int, now int64, checkActive bool) error {
	if checkActive {
		var activeCount int64
		if err := tx.Model(&UserSession{}).Where("user_id = ? AND status = ? AND expires_at > ?", userID, UserSessionStatusActive, now).Count(&activeCount).Error; err != nil {
			return err
		}
		if activeCount >= int64(common.UserSessionActiveLimit) {
			return ErrUserSessionLimit
		}
	}
	var issuanceCount int64
	if err := tx.Model(&UserSession{}).Where("user_id = ? AND created_at > ?", userID, now-common.UserSessionIssuanceWindowSeconds).Count(&issuanceCount).Error; err != nil {
		return err
	}
	if issuanceCount >= int64(common.UserSessionIssuanceLimit) {
		return ErrUserSessionIssuanceLimit
	}
	return nil
}
