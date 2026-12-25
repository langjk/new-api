package model

import (
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

const (
	AuditSeverityCritical = "critical"
	AuditSeverityHigh     = "high"
	AuditSeverityMedium   = "medium"
	AuditSeverityInfo     = "info"

	// Actions the system records when it responds automatically to repeated
	// high-risk operations by one account.
	AuditActionAutoDisable  = "security.auto_disable"
	AuditActionRootCooldown = "security.root_cooldown"

	// AuditActionAnonymousProbe summarizes rejected anonymous API requests that
	// together look like a scan.
	AuditActionAnonymousProbe = "security.anonymous_probe"
)

func ValidAuditSeverity(severity string) bool {
	switch severity {
	case AuditSeverityCritical, AuditSeverityHigh, AuditSeverityMedium, AuditSeverityInfo:
		return true
	default:
		return false
	}
}

func ParseAuditSeverities(raw string) ([]string, bool) {
	if raw == "" {
		return nil, true
	}
	var severities []string
	for part := range strings.SplitSeq(raw, ",") {
		value := strings.TrimSpace(part)
		if !ValidAuditSeverity(value) {
			return nil, false
		}
		if !slices.Contains(severities, value) {
			severities = append(severities, value)
		}
	}
	if len(severities) == 0 {
		return nil, false
	}
	return severities, true
}

func ResolveAuditAction(entry AuditLog) string {
	if entry.Action != "" {
		return entry.Action
	}
	if entry.Other.Op != nil && entry.Other.Op.Action != "" {
		return entry.Other.Op.Action
	}
	return entry.Category
}

func IsBurstMonitoredAuditFailure(action string, success bool) bool {
	if success {
		return false
	}
	switch action {
	case "login.failed", "user.security_verify_failed", "authz.denied", "payment.webhook_invalid":
		return true
	default:
		return false
	}
}

// ClassifyAuditSeverity derives the risk severity for an audit event using the
// same rules as the real-time security alert engine.
func ClassifyAuditSeverity(entry AuditLog) string {
	severity, _ := ClassifyAuditSeverityWithReason(entry)
	return severity
}

// ClassifyAuditSeverityWithReason derives both the risk severity and the
// rule/reason identifier explaining why an event is not routine.
func ClassifyAuditSeverityWithReason(entry AuditLog) (string, string) {
	action := ResolveAuditAction(entry)
	var params map[string]any
	if entry.Other.Op != nil {
		params = entry.Other.Op.Params
	}
	if IsBurstMonitoredAuditFailure(action, entry.Success) {
		return AuditSeverityMedium, auditFailureReason(action)
	}
	if action == "login" && entry.Success && entry.ActorRole >= common.RoleAdminUser {
		return AuditSeverityMedium, "admin_login"
	}
	if sev, rule, ok := ClassifyAuditOperation(entry, action, params, system_setting.GetSecurityAlertSetting().QuotaAlertThreshold); ok {
		return sev, rule
	}
	if !entry.Success {
		return AuditSeverityMedium, "operation_failed"
	}
	return AuditSeverityInfo, ""
}

func auditFailureReason(action string) string {
	switch action {
	case "login.failed":
		return "login_failed"
	case "user.security_verify_failed":
		return "security_verify_failed"
	case "authz.denied":
		return "authz_denied"
	case "payment.webhook_invalid":
		return "payment_webhook_invalid"
	default:
		return "security_failure"
	}
}

// ClassifyAuditOperation matches P0 sensitive operations and returns their
// severity and rule identifier. Shared by both audit persistence and the
// real-time security alert engine so severities stay consistent.
func ClassifyAuditOperation(entry AuditLog, action string, params map[string]any, quotaThreshold int64) (string, string, bool) {
	switch action {
	// Direct credential disclosure
	case "channel.key_view", "token.key_view_batch":
		return AuditSeverityCritical, "secret_disclosure", true

	// User privilege, lifecycle, and MFA/Passkey weakening
	case "user.delete", "user.2fa_disable", "user.reset_passkey", "user.binding_clear":
		return AuditSeverityCritical, "privilege_account_change", true
	case "user.access_token_allow":
		return AuditSeverityHigh, "privilege_account_change", true
	case "user.access_token_revoke":
		return AuditSeverityMedium, "privilege_account_change", true
	case "user.create":
		return AuditSeverityHigh, "admin_user_create", true
	case "user.manage":
		return AuditSeverityCritical, "privilege_account_change", true

	// A top-level supplier managing login accounts for its own suppliers.
	case "sub_account.create":
		return AuditSeverityHigh, "supplier_sub_account_change", true
	case "sub_account.manage":
		switch AuditParamString(params["action"]) {
		case "reset_password", "delete":
			return AuditSeverityCritical, "supplier_sub_account_change", true
		}
		return AuditSeverityHigh, "supplier_sub_account_change", true
	case "user.update":
		if isTruthyAuditParam(params["password_reset"]) || isTruthyAuditParam(params["admin_permissions_updated"]) || hasAuditParam(params, "role") {
			return AuditSeverityCritical, "privilege_account_change", true
		}
		return "", "", false
	case "user.2fa_disable_self", "user.password_reset":
		return AuditSeverityHigh, "account_security_change", true
	case "user.password_change":
		if entry.ActorRole >= common.RoleAdminUser {
			return AuditSeverityCritical, "admin_password_change", true
		}
		return "", "", false

	// Access token (PAT) issuance / permission expansion
	case "access_token.generate", "access_token.update":
		if entry.ActorRole >= common.RoleAdminUser {
			return AuditSeverityCritical, "admin_access_token_change", true
		}
		return "", "", false

	// Quota / financial mutations
	case "user.quota_add", "user.quota_subtract", "user.quota_override", "user.topup_complete", "redemption.create":
		amount, known := extractAuditQuotaDelta(action, params)
		if quotaThreshold == 0 || !known || amount >= quotaThreshold {
			return AuditSeverityCritical, "quota_mutation", true
		}
		return "", "", false

	// System settings & security configuration
	case "option.update":
		optKey := AuditParamString(params["key"])
		if strings.HasPrefix(optKey, system_setting.SecurityAlertOptionPrefix) {
			return AuditSeverityCritical, "security_alert_config_change", true
		}
		if isCriticalAuditOptionKey(optKey) {
			return AuditSeverityCritical, "critical_option_change", true
		}
		return "", "", false
	case "option.passkey_domains", "option.passkey_domains_confirmed", "option.passkey_domains_blocked",
		"option.payment_compliance", "option.reset_ratio", "option.request_policy", "option.model_pricing":
		return AuditSeverityHigh, "critical_option_change", true

	// OAuth providers, executable plugins, network egress / routing, bulk destruction & exfiltration
	case "custom_oauth.create", "custom_oauth.update", "custom_oauth.delete":
		return AuditSeverityCritical, "oauth_provider_change", true
	case "plugin.task_upload", "plugin.task_activate", "plugin.task_status", "plugin.task_delete", "plugin.request_update":
		return AuditSeverityCritical, "plugin_change", true
	case "proxy_pool.update", "dispatcher.config_update", "dispatcher.import_config":
		return AuditSeverityHigh, "infrastructure_change", true
	case "channel.delete_batch", "channel.delete_disabled", "performance.clear_logs", "log.cleanup_start":
		return AuditSeverityHigh, "bulk_destructive_operation", true
	case "log.export":
		return AuditSeverityHigh, "sensitive_data_export", true

	// Automatic responses to repeated high-risk operations.
	case AuditActionAutoDisable:
		return AuditSeverityCritical, "security_auto_disable", true
	case AuditActionRootCooldown:
		return AuditSeverityCritical, "security_root_cooldown", true
	case AuditActionAnonymousProbe:
		return AuditSeverityHigh, "anonymous_probe", true

	// Supplier (non-root admin) channel changes that alter what downstream
	// sites receive: replaced credentials, model substitution through a model
	// mapping, and channels the system disabled being put back into service.
	case "channel.create":
		if entry.ActorRole == common.RoleAdminUser && HasEffectiveModelMapping(AuditParamString(params["model_mapping"])) {
			return AuditSeverityMedium, "supplier_model_mapping_change", true
		}
		return "", "", false
	case "channel.update":
		if entry.ActorRole != common.RoleAdminUser {
			return "", "", false
		}
		changed := auditParamStrings(params["changed_fields"])
		if slices.Contains(changed, "key") {
			return AuditSeverityHigh, "supplier_channel_key_change", true
		}
		if slices.Contains(changed, "model_mapping") && auditModelMappingChangeIsEffective(params) {
			return AuditSeverityMedium, "supplier_model_mapping_change", true
		}
		// A top-level supplier changing the model list of a sub-account's channel.
		if subAccountID, _ := auditParamInt64(params["sub_account_id"]); subAccountID > 0 && slices.Contains(changed, "models") {
			return AuditSeverityMedium, "supplier_sub_account_channel_models_change", true
		}
		return "", "", false
	case "channel.status_update":
		from, _ := auditParamInt64(params["from_status"])
		to, _ := auditParamInt64(params["status"])
		if entry.ActorRole == common.RoleAdminUser && isTruthyAuditParam(params["changed"]) &&
			from == common.ChannelStatusAutoDisabled && to == common.ChannelStatusEnabled {
			return AuditSeverityMedium, "supplier_channel_reenable", true
		}
		return "", "", false
	case "channel.status_update_batch":
		count, _ := auditParamInt64(params["reenabled_auto_disabled_count"])
		if entry.ActorRole == common.RoleAdminUser && count > 0 {
			return AuditSeverityMedium, "supplier_channel_reenable", true
		}
		return "", "", false
	default:
		return "", "", false
	}
}

func isCriticalAuditOptionKey(key string) bool {
	if key == "" {
		return false
	}
	exact := map[string]bool{
		"PasswordLoginEnabled":           true,
		"PasswordRegisterEnabled":        true,
		"RegisterEnabled":                true,
		"EmailVerificationEnabled":       true,
		"EmailDomainRestrictionEnabled":  true,
		"EmailAliasRestrictionEnabled":   true,
		"EmailDomainWhitelist":           true,
		"GitHubOAuthEnabled":             true,
		"GitHubClientId":                 true,
		"GitHubClientSecret":             true,
		"LinuxDOOAuthEnabled":            true,
		"LinuxDOClientId":                true,
		"LinuxDOClientSecret":            true,
		"TelegramOAuthEnabled":           true,
		"TelegramBotToken":               true,
		"WeChatAuthEnabled":              true,
		"WeChatServerAddress":            true,
		"WeChatServerToken":              true,
		"TurnstileCheckEnabled":          true,
		"TurnstileSiteKey":               true,
		"TurnstileSecretKey":             true,
		"ServerAddress":                  true,
		"TaskPublicAddress":              true,
		"WorkerUrl":                      true,
		"WorkerValidKey":                 true,
		"SMTPServer":                     true,
		"SMTPToken":                      true,
		"EmailProvider":                  true,
		"ResendApiKey":                   true,
		"PayAddress":                     true,
		"CustomCallbackAddress":          true,
		"EpayId":                         true,
		"EpayKey":                        true,
		"StripeApiSecret":                true,
		"StripeWebhookSecret":            true,
		"CreemApiKey":                    true,
		"CreemWebhookSecret":             true,
		"WaffoApiKey":                    true,
		"WaffoPrivateKey":                true,
		"WaffoPublicCert":                true,
		"WaffoPancakePrivateKey":         true,
		"TaskPluginEnabled":              true,
		"ModelRequestRateLimitEnabled":   true,
		"QuotaPerUnit":                   true,
		"Price":                          true,
		"ModelPrice":                     true,
		"ModelRatio":                     true,
		"GroupRatio":                     true,
		"LogConsumeEnabled":              true,
		"DataExportEnabled":              true,
		"AutomaticDisableChannelEnabled": true,
	}
	if exact[key] {
		return true
	}
	prefixes := []string{
		"passkey.",
		"oidc.",
		"discord.",
		"telegram.",
		"fetch_setting.",
		"payment_setting.",
		"billing_setting.",
		"security_alert.",
		"request_plugin_setting.",
	}
	for _, prefix := range prefixes {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}
	return false
}

func extractAuditQuotaDelta(action string, params map[string]any) (int64, bool) {
	switch action {
	case "user.quota_add", "user.quota_subtract":
		if v, ok := auditParamInt64(params["quota"]); ok {
			return absAuditInt64(v), true
		}
		if v, ok := auditParamInt64(params["requested_quota"]); ok {
			return absAuditInt64(v), true
		}
	case "user.quota_override":
		from, okFrom := auditParamInt64(params["from"])
		to, okTo := auditParamInt64(params["to"])
		if okFrom && okTo {
			return absAuditInt64(to - from), true
		}
		if v, ok := auditParamInt64(params["requested_quota"]); ok {
			return absAuditInt64(v), true
		}
	case "redemption.create":
		count, okCount := auditParamInt64(params["count"])
		quotaRaw, okQuota := auditParamInt64(params["quota_raw"])
		if okCount && okQuota && count > 0 && quotaRaw > 0 {
			if count > math.MaxInt64/quotaRaw {
				return math.MaxInt64, true
			}
			return count * quotaRaw, true
		}
	}
	return 0, false
}

func absAuditInt64(v int64) int64 {
	if v < 0 {
		if v == math.MinInt64 {
			return math.MaxInt64
		}
		return -v
	}
	return v
}

func AuditParamString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.RawMessage:
		var s string
		if common.Unmarshal(x, &s) == nil {
			return s
		}
		return strings.Trim(string(x), `"`)
	default:
		return ""
	}
}

// auditParamStrings reads a list of strings from an audit param, whether it is
// still the Go slice the handler built or a decoded JSON array.
func auditParamStrings(v any) []string {
	switch x := v.(type) {
	case []string:
		return x
	case []any:
		values := make([]string, 0, len(x))
		for _, item := range x {
			if s, ok := item.(string); ok {
				values = append(values, s)
			}
		}
		return values
	case json.RawMessage:
		var values []string
		if common.Unmarshal(x, &values) == nil {
			return values
		}
		return nil
	default:
		return nil
	}
}

func auditParamInt64(v any) (int64, bool) {
	switch x := v.(type) {
	case int:
		return int64(x), true
	case int64:
		return x, true
	case int32:
		return int64(x), true
	case uint:
		return int64(x), true
	case uint64:
		if x > math.MaxInt64 {
			return math.MaxInt64, true
		}
		return int64(x), true
	case float64:
		return int64(x), true
	case json.Number:
		n, err := x.Int64()
		return n, err == nil
	case json.RawMessage:
		n, err := strconv.ParseInt(strings.TrimSpace(string(x)), 10, 64)
		return n, err == nil
	default:
		return 0, false
	}
}

func isTruthyAuditParam(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		return x == "true"
	case json.RawMessage:
		return strings.TrimSpace(string(x)) == "true"
	default:
		return false
	}
}

func hasAuditParam(params map[string]any, key string) bool {
	if params == nil {
		return false
	}
	_, ok := params[key]
	return ok
}

// HasEffectiveModelMapping reports whether raw defines at least one model
// mapping entry that maps a model to a different target name. Empty strings,
// "null", "{}", and JSON objects whose entries all map a model to itself (or
// to an empty string) return false. Unparseable non-empty strings return true
// so validation and security classification fail closed.
func HasEffectiveModelMapping(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "null" || trimmed == "{}" {
		return false
	}
	var parsed map[string]string
	if err := common.UnmarshalJsonStr(trimmed, &parsed); err != nil {
		return true
	}
	for src, dst := range parsed {
		src = strings.TrimSpace(src)
		dst = strings.TrimSpace(dst)
		if src != "" && dst != "" && src != dst {
			return true
		}
	}
	return false
}

func auditModelMappingChangeIsEffective(params map[string]any) bool {
	if params == nil {
		return true
	}
	changes := auditParamMap(params["changes"])
	if changes == nil {
		return true
	}
	diff := auditParamMap(changes["model_mapping"])
	if diff == nil {
		return true
	}
	return HasEffectiveModelMapping(AuditParamString(diff["from"])) ||
		HasEffectiveModelMapping(AuditParamString(diff["to"]))
}

func auditParamMap(v any) map[string]any {
	switch x := v.(type) {
	case map[string]any:
		return x
	case json.RawMessage:
		var m map[string]any
		if common.Unmarshal(x, &m) == nil {
			return m
		}
		return nil
	default:
		return nil
	}
}
