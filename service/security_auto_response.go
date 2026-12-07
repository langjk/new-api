package service

import (
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

// Repeated high-risk operations by one account trigger an automatic response:
// a non-root account is disabled, and root, which cannot be disabled, enters a
// cooldown during which its write requests are refused. The thresholds are
// constants so that a compromised root cannot relax them from the console.
const (
	securityAutoResponseWindow    = 10 * time.Minute
	securityAutoDisableThreshold  = 5
	securityRootCooldownThreshold = 10
	securityRootCooldownDuration  = 30 * time.Minute
)

// securityAutoDisableExemptActions are high-risk only because an administrator
// or a token owner performs them; on one's own account they are routine (the
// forced first-login password change, issuing one's own access token, reading
// one's own token keys), so they never count toward disabling a non-root user.
// A supplier opening sub-accounts is routine too: the per-supplier limit caps
// it and each creation needs its own second-factor verification. Counting it
// would disable a supplier during onboarding and, with it, every sub-account.
// Resetting, deleting, enabling or disabling sub-accounts still counts.
var securityAutoDisableExemptActions = []string{
	"user.password_change",
	"access_token.generate",
	"access_token.update",
	"token.key_view_batch",
	"sub_account.create",
}

var securityAutoResponseActions = []string{model.AuditActionAutoDisable, model.AuditActionRootCooldown}

var (
	// securityAutoResponseMu serializes the decision for high-risk events on
	// this node so concurrent events do not disable a user twice.
	securityAutoResponseMu sync.Mutex
	// rootCooldownUntil caches known cooldown deadlines per root user id so a
	// cooling root does not query the log database on every request.
	rootCooldownUntil sync.Map
)

// enforceSecurityAutoResponse runs for every audit event before its row is
// written, so the stored count of earlier events excludes the current one.
func enforceSecurityAutoResponse(entry model.AuditLog) {
	if entry.UserId <= 0 || (entry.Severity != model.AuditSeverityHigh && entry.Severity != model.AuditSeverityCritical) {
		return
	}
	action := model.ResolveAuditAction(entry)
	// Recording the response emits another audit event; it is not counted.
	if slices.Contains(securityAutoResponseActions, action) {
		return
	}

	securityAutoResponseMu.Lock()
	defer securityAutoResponseMu.Unlock()

	user, err := model.GetUserById(entry.UserId, false)
	if err != nil {
		common.SysError(common.LogText("security auto-response: failed to load user %d: %v", entry.UserId, err))
		return
	}
	since := time.Now().Add(-securityAutoResponseWindow).Unix()
	windowMinutes := int(securityAutoResponseWindow / time.Minute)

	if user.Role >= common.RoleRootUser {
		if _, cooling := RootCooldownRemaining(user.Id); cooling {
			return
		}
		earlier, err := model.CountUserHighRiskAuditEvents(user.Id, since, securityAutoResponseActions)
		if err != nil {
			common.SysError(common.LogText("security auto-response: failed to count audit events for user %d: %v", user.Id, err))
			return
		}
		count := earlier + 1
		if count < securityRootCooldownThreshold {
			return
		}
		cooldownMinutes := int(securityRootCooldownDuration / time.Minute)
		rootCooldownUntil.Store(user.Id, time.Now().Add(securityRootCooldownDuration))
		model.RecordOperationAuditLog(user.Id, user.Role,
			fmt.Sprintf("Entered a %d-minute write cooldown after %d high-risk operations within %d minutes", cooldownMinutes, count, windowMinutes),
			entry.Ip, model.AuditActionRootCooldown, map[string]any{
				"count":            count,
				"window_minutes":   windowMinutes,
				"cooldown_minutes": cooldownMinutes,
				"trigger_action":   action,
				"trigger_event_id": entry.EventId,
			}, nil, nil)
		return
	}

	if user.Status != common.UserStatusEnabled || slices.Contains(securityAutoDisableExemptActions, action) {
		return
	}
	excluded := slices.Concat(securityAutoDisableExemptActions, securityAutoResponseActions)
	earlier, err := model.CountUserHighRiskAuditEvents(user.Id, since, excluded)
	if err != nil {
		common.SysError(common.LogText("security auto-response: failed to count audit events for user %d: %v", user.Id, err))
		return
	}
	count := earlier + 1
	if count < securityAutoDisableThreshold {
		return
	}
	// Same effect as an administrator disabling the user: Update bumps the
	// auth version and revokes browser sessions; API token caches are dropped.
	// AdminDisabled prevents a parent supplier from re-enabling an
	// auto-disabled sub-account without root review.
	user.Status = common.UserStatusDisabled
	settings := user.GetSetting()
	settings.AdminDisabled = true
	user.SetSetting(settings)
	if err := user.Update(false); err != nil {
		common.SysError(common.LogText("security auto-response: failed to disable user %d: %v", user.Id, err))
		return
	}
	if err := model.InvalidateUserTokensCache(user.Id); err != nil {
		common.SysError(common.LogText("failed to invalidate tokens cache for user %d: %s", user.Id, err.Error()))
	}
	model.RevokeSubAccountSessions(user.Id, "parent_auto_disabled")
	model.RecordOperationAuditLog(user.Id, user.Role,
		fmt.Sprintf("Account disabled automatically after %d high-risk operations within %d minutes", count, windowMinutes),
		entry.Ip, model.AuditActionAutoDisable, map[string]any{
			"count":            count,
			"window_minutes":   windowMinutes,
			"trigger_action":   action,
			"trigger_event_id": entry.EventId,
		}, nil, nil)
}

// RootCooldownRemaining reports whether the root user is in a security
// cooldown and how long it still lasts. The cooldown is read from the audit
// log so every node enforces it; if the log cannot be read, it fails open.
func RootCooldownRemaining(userId int) (time.Duration, bool) {
	now := time.Now()
	if cached, ok := rootCooldownUntil.Load(userId); ok {
		if until := cached.(time.Time); now.Before(until) {
			return until.Sub(now), true
		}
		rootCooldownUntil.Delete(userId)
	}
	startedAt, err := model.LatestUserAuditEventAt(userId, model.AuditActionRootCooldown, now.Add(-securityRootCooldownDuration).Unix())
	if err != nil {
		common.SysError(common.LogText("security auto-response: failed to read root cooldown for user %d: %v", userId, err))
		return 0, false
	}
	if startedAt == 0 {
		return 0, false
	}
	until := time.Unix(startedAt, 0).Add(securityRootCooldownDuration)
	if !now.Before(until) {
		return 0, false
	}
	rootCooldownUntil.Store(userId, until)
	return until.Sub(now), true
}
