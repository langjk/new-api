package service

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

const (
	SecuritySeverityCritical = "critical"
	SecuritySeverityHigh     = "high"
	SecuritySeverityMedium   = "medium"
	SecuritySeverityInfo     = "info"

	securityAlertQueueCapacity      = 256
	securityMaxTrackedLoginEntries  = 4096
	securityMaxTrackedFailureKeys   = 8192
	securityKnownLoginRetentionDays = 30
)

// SecurityAlertEvent is the sanitized, secret-free structured security event
// emitted to out-of-band webhooks and the structured JSON log stream.
type SecurityAlertEvent struct {
	EventID    string         `json:"event_id"`
	RequestID  string         `json:"request_id,omitempty"`
	Timestamp  int64          `json:"timestamp"`
	Node       string         `json:"node,omitempty"`
	Rule       string         `json:"rule"`
	Severity   string         `json:"severity"`
	Category   string         `json:"category"`
	Action     string         `json:"action"`
	UserID     int            `json:"user_id,omitempty"`
	Username   string         `json:"username,omitempty"`
	ActorRole  int            `json:"actor_role"`
	AuthMethod string         `json:"auth_method,omitempty"`
	IP         string         `json:"ip,omitempty"`
	UserAgent  string         `json:"user_agent,omitempty"`
	Method     string         `json:"method,omitempty"`
	Route      string         `json:"route,omitempty"`
	Status     int            `json:"status,omitempty"`
	Success    bool           `json:"success"`
	Summary    string         `json:"summary"`
	Count      int            `json:"count,omitempty"`
	WindowMin  int            `json:"window_minutes,omitempty"`
	Params     map[string]any `json:"params,omitempty"`
}

// SecurityAlertWebhookPayload extends WebhookPayload with structured event
// metadata while remaining compatible with existing webhook receivers.
type SecurityAlertWebhookPayload struct {
	Type      string             `json:"type"`
	Title     string             `json:"title"`
	Content   string             `json:"content"`
	Timestamp int64              `json:"timestamp"`
	Event     SecurityAlertEvent `json:"event"`
}

type securityFailureBucket struct {
	timestamps  []time.Time
	lastAlertAt time.Time
}

type securityAlertEngine struct {
	mu          sync.Mutex
	knownLogins map[string]time.Time
	failures    map[string]*securityFailureBucket
	nowFunc     func() time.Time

	queue      chan securityAlertTask
	workerOnce sync.Once

	jsonLogSink       func(line string)
	envWebhookSender  func(webhookURL, secret string, payload SecurityAlertWebhookPayload) error
	dbWebhookSender   func(webhookURL, secret string, payload SecurityAlertWebhookPayload) error
	adminNotifySender func(render func(lang string) (string, string)) int
	syncDelivery      bool
}

type securityAlertTask struct {
	event            SecurityAlertEvent
	cfg              system_setting.SecurityAlertSetting
	envWebhookURL    string
	envWebhookSecret string
}

var defaultSecurityAlertEngine = newSecurityAlertEngine()

func newSecurityAlertEngine() *securityAlertEngine {
	return &securityAlertEngine{
		knownLogins:       make(map[string]time.Time),
		failures:          make(map[string]*securityFailureBucket),
		nowFunc:           time.Now,
		queue:             make(chan securityAlertTask, securityAlertQueueCapacity),
		jsonLogSink:       func(line string) { common.SysLog("[SECURITY_AUDIT] " + line) },
		envWebhookSender:  sendEnvSecurityWebhook,
		dbWebhookSender:   sendProtectedSecurityWebhook,
		adminNotifySender: NotifySecurityAlertWatchers,
	}
}

// HandleAuditLogEvent processes every normalized audit log event: emits a
// structured JSON security log when enabled, evaluates real-time alert rules,
// and queues out-of-band delivery asynchronously.
func HandleAuditLogEvent(entry model.AuditLog) {
	defaultSecurityAlertEngine.handle(entry)
}

// SendTestSecurityAlert sends a synchronous test alert across all active
// security alert destinations (env webhook, DB webhook, and root notifications).
func SendTestSecurityAlert(actorName, ip string) (int, error) {
	return defaultSecurityAlertEngine.sendTest(actorName, ip)
}

func (e *securityAlertEngine) startWorker() {
	e.workerOnce.Do(func() {
		go func() {
			for task := range e.queue {
				e.deliver(task)
			}
		}()
	})
}

func (e *securityAlertEngine) handle(entry model.AuditLog) {
	cfg := system_setting.GetSecurityAlertSetting()
	envURL, envSecret := system_setting.EnvSecurityAlertWebhook()
	envForced := envURL != ""

	action := resolveAuditAction(entry)
	params := sanitizeAuditParams(entry.Other.Op)
	severity, rule, burstCount, windowMin, shouldAlert := e.evaluate(entry, action, params, cfg)

	event := SecurityAlertEvent{
		EventID:    entry.EventId,
		RequestID:  entry.RequestId,
		Timestamp:  entry.CreatedAt,
		Node:       common.NodeName,
		Rule:       rule,
		Severity:   severity,
		Category:   entry.Category,
		Action:     action,
		UserID:     entry.UserId,
		Username:   entry.Username,
		ActorRole:  entry.ActorRole,
		AuthMethod: entry.AuthMethod,
		IP:         entry.Ip,
		UserAgent:  entry.UserAgent,
		Method:     entry.Method,
		Route:      entry.Route,
		Status:     entry.Status,
		Success:    entry.Success,
		Summary:    entry.Content,
		Count:      burstCount,
		WindowMin:  windowMin,
		Params:     params,
	}

	if cfg.StructuredLogEnabled || system_setting.IsEnvSecurityAlertJSONLogForced() {
		e.emitStructuredLog(event)
	}

	if !shouldAlert {
		return
	}
	if !envForced && !cfg.Enabled {
		return
	}

	task := securityAlertTask{
		event:            event,
		cfg:              cfg,
		envWebhookURL:    envURL,
		envWebhookSecret: envSecret,
	}
	if e.syncDelivery {
		e.deliver(task)
		return
	}
	e.startWorker()
	select {
	case e.queue <- task:
	default:
		common.SysError(common.LogText("security alert queue full, dropping alert for action=%s event_id=%s", action, entry.EventId))
	}
}

func (e *securityAlertEngine) emitStructuredLog(event SecurityAlertEvent) {
	if e.jsonLogSink == nil {
		return
	}
	encoded, err := common.Marshal(event)
	if err != nil {
		return
	}
	e.jsonLogSink(string(encoded))
}

func (e *securityAlertEngine) evaluate(
	entry model.AuditLog,
	action string,
	params map[string]any,
	cfg system_setting.SecurityAlertSetting,
) (severity string, rule string, burstCount int, windowMin int, shouldAlert bool) {
	// 1. Failure burst detection (login failures, step-up failures, 403 probes, invalid payment webhooks).
	if isBurstMonitoredFailure(action, entry.Success) {
		count, triggered := e.recordFailureAndCheckBurst(action, entry.Ip, cfg.AuthFailureThreshold, cfg.AuthFailureWindowMinutes)
		if cfg.AlertOnAuthFailures && triggered {
			return SecuritySeverityHigh, "failure_burst", count, cfg.AuthFailureWindowMinutes, true
		}
		return SecuritySeverityMedium, "security_failure", count, cfg.AuthFailureWindowMinutes, false
	}

	// 2. Administrator / Root login monitoring with new-IP / new-device detection.
	if action == "login" && entry.Success && entry.ActorRole >= common.RoleAdminUser {
		isNew := e.checkAndRecordAdminLogin(entry.UserId, entry.Ip, entry.UserAgent)
		sev := SecuritySeverityMedium
		loginRule := "admin_login"
		if isNew {
			sev = SecuritySeverityHigh
			loginRule = "admin_login_new_ip"
		}
		if cfg.AlertOnAdminLogin && (!cfg.AlertOnNewIPOnly || isNew) {
			return sev, loginRule, 0, 0, true
		}
		return sev, loginRule, 0, 0, false
	}

	// 3. P0 sensitive operations.
	if sev, p0Rule, ok := classifyP0Operation(entry, action, params, cfg.QuotaAlertThreshold); ok {
		return sev, p0Rule, 0, 0, cfg.AlertOnP0Operations
	}

	return SecuritySeverityInfo, "audit", 0, 0, false
}

func isBurstMonitoredFailure(action string, success bool) bool {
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

func (e *securityAlertEngine) recordFailureAndCheckBurst(action, ip string, threshold, windowMinutes int) (int, bool) {
	if threshold < 1 {
		threshold = system_setting.DefaultSecurityAlertFailureThreshold
	}
	if windowMinutes < 1 {
		windowMinutes = system_setting.DefaultSecurityAlertFailureWindowMin
	}
	now := e.nowFunc()
	window := time.Duration(windowMinutes) * time.Minute
	cutoff := now.Add(-window)
	key := action + "|" + ip

	e.mu.Lock()
	defer e.mu.Unlock()

	if len(e.failures) >= securityMaxTrackedFailureKeys {
		for k, b := range e.failures {
			if len(b.timestamps) == 0 || b.timestamps[len(b.timestamps)-1].Before(cutoff) {
				delete(e.failures, k)
			}
		}
		if len(e.failures) >= securityMaxTrackedFailureKeys {
			clear(e.failures)
		}
	}

	bucket := e.failures[key]
	if bucket == nil {
		bucket = &securityFailureBucket{}
		e.failures[key] = bucket
	}
	kept := bucket.timestamps[:0]
	for _, ts := range bucket.timestamps {
		if !ts.Before(cutoff) {
			kept = append(kept, ts)
		}
	}
	kept = append(kept, now)
	bucket.timestamps = kept

	count := len(bucket.timestamps)
	if count >= threshold && (bucket.lastAlertAt.IsZero() || now.Sub(bucket.lastAlertAt) >= window) {
		bucket.lastAlertAt = now
		return count, true
	}
	return count, false
}

func (e *securityAlertEngine) checkAndRecordAdminLogin(userID int, ip, userAgent string) bool {
	if userID <= 0 {
		return false
	}
	uaDigest := sha256.Sum256([]byte(userAgent))
	key := fmt.Sprintf("%d|%s|%s", userID, ip, hex.EncodeToString(uaDigest[:8]))
	now := e.nowFunc()
	retention := time.Duration(securityKnownLoginRetentionDays) * 24 * time.Hour

	e.mu.Lock()
	defer e.mu.Unlock()

	if len(e.knownLogins) >= securityMaxTrackedLoginEntries {
		for k, seenAt := range e.knownLogins {
			if now.Sub(seenAt) > retention {
				delete(e.knownLogins, k)
			}
		}
		if len(e.knownLogins) >= securityMaxTrackedLoginEntries {
			clear(e.knownLogins)
		}
	}

	seenAt, existed := e.knownLogins[key]
	e.knownLogins[key] = now
	return !existed || now.Sub(seenAt) > retention
}

func classifyP0Operation(entry model.AuditLog, action string, params map[string]any, quotaThreshold int64) (string, string, bool) {
	switch action {
	// Direct credential disclosure
	case "channel.key_view", "token.key_view_batch":
		return SecuritySeverityCritical, "secret_disclosure", true

	// User privilege, lifecycle, and MFA/Passkey weakening
	case "user.delete", "user.2fa_disable", "user.reset_passkey", "user.binding_clear":
		return SecuritySeverityCritical, "privilege_account_change", true
	case "user.create":
		return SecuritySeverityHigh, "admin_user_create", true
	case "user.manage":
		return SecuritySeverityCritical, "privilege_account_change", true
	case "user.update":
		if isTruthyParam(params["password_reset"]) || isTruthyParam(params["admin_permissions_updated"]) || hasParam(params, "role") {
			return SecuritySeverityCritical, "privilege_account_change", true
		}
		return "", "", false
	case "user.2fa_disable_self", "user.password_reset":
		return SecuritySeverityHigh, "account_security_change", true
	case "user.password_change":
		if entry.ActorRole >= common.RoleAdminUser {
			return SecuritySeverityCritical, "admin_password_change", true
		}
		return "", "", false

	// Access token (PAT) issuance / permission expansion
	case "access_token.generate", "access_token.update":
		if entry.ActorRole >= common.RoleAdminUser {
			return SecuritySeverityCritical, "admin_access_token_change", true
		}
		return "", "", false

	// Quota / financial mutations
	case "user.quota_add", "user.quota_subtract", "user.quota_override", "user.topup_complete", "redemption.create":
		amount, known := extractQuotaDelta(action, params)
		if quotaThreshold == 0 || !known || amount >= quotaThreshold {
			return SecuritySeverityCritical, "quota_mutation", true
		}
		return "", "", false

	// System settings & security configuration
	case "option.update":
		optKey := paramString(params["key"])
		if strings.HasPrefix(optKey, system_setting.SecurityAlertOptionPrefix) {
			return SecuritySeverityCritical, "security_alert_config_change", true
		}
		if isCriticalOptionKey(optKey) {
			return SecuritySeverityCritical, "critical_option_change", true
		}
		return "", "", false
	case "option.passkey_domains", "option.passkey_domains_confirmed", "option.passkey_domains_blocked",
		"option.payment_compliance", "option.reset_ratio", "option.request_policy", "option.model_pricing":
		return SecuritySeverityHigh, "critical_option_change", true

	// OAuth providers, executable plugins, network egress / routing, bulk destruction & exfiltration
	case "custom_oauth.create", "custom_oauth.update", "custom_oauth.delete":
		return SecuritySeverityCritical, "oauth_provider_change", true
	case "plugin.task_upload", "plugin.task_activate", "plugin.task_status", "plugin.task_delete", "plugin.request_update":
		return SecuritySeverityCritical, "plugin_change", true
	case "proxy_pool.update", "dispatcher.config_update", "dispatcher.import_config":
		return SecuritySeverityHigh, "infrastructure_change", true
	case "channel.delete_batch", "channel.delete_disabled", "performance.clear_logs", "log.cleanup_start":
		return SecuritySeverityHigh, "bulk_destructive_operation", true
	case "log.export":
		return SecuritySeverityHigh, "sensitive_data_export", true
	default:
		return "", "", false
	}
}

func isCriticalOptionKey(key string) bool {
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

func extractQuotaDelta(action string, params map[string]any) (int64, bool) {
	switch action {
	case "user.quota_add", "user.quota_subtract":
		if v, ok := paramInt64(params["quota"]); ok {
			return absInt64(v), true
		}
		if v, ok := paramInt64(params["requested_quota"]); ok {
			return absInt64(v), true
		}
	case "user.quota_override":
		from, okFrom := paramInt64(params["from"])
		to, okTo := paramInt64(params["to"])
		if okFrom && okTo {
			return absInt64(to - from), true
		}
		if v, ok := paramInt64(params["requested_quota"]); ok {
			return absInt64(v), true
		}
	case "redemption.create":
		count, okCount := paramInt64(params["count"])
		quotaRaw, okQuota := paramInt64(params["quota_raw"])
		if okCount && okQuota && count > 0 && quotaRaw > 0 {
			if count > math.MaxInt64/quotaRaw {
				return math.MaxInt64, true
			}
			return count * quotaRaw, true
		}
	}
	return 0, false
}

func absInt64(v int64) int64 {
	if v < 0 {
		if v == math.MinInt64 {
			return math.MaxInt64
		}
		return -v
	}
	return v
}

func (e *securityAlertEngine) deliver(task securityAlertTask) {
	render := func(lang string) (string, string) {
		return renderSecurityAlertMessage(lang, task.event)
	}
	defaultTitle, defaultContent := render("")
	payload := SecurityAlertWebhookPayload{
		Type:      dto.NotifyTypeSecurityAlert,
		Title:     defaultTitle,
		Content:   defaultContent,
		Timestamp: task.event.Timestamp,
		Event:     task.event,
	}

	// 1. Environment-enforced webhook ALWAYS delivers when configured, regardless of DB/UI settings.
	if task.envWebhookURL != "" && e.envWebhookSender != nil {
		if err := e.envWebhookSender(task.envWebhookURL, task.envWebhookSecret, payload); err != nil {
			common.SysError(common.LogText("failed to deliver env security alert webhook: %s", err.Error()))
		}
	}

	if !task.cfg.Enabled {
		return
	}

	// 2. DB-configured webhook (SSRF-protected).
	if task.cfg.WebhookURL != "" && e.dbWebhookSender != nil {
		if err := e.dbWebhookSender(task.cfg.WebhookURL, task.cfg.WebhookSecret, payload); err != nil {
			common.SysError(common.LogText("failed to deliver security alert webhook: %s", err.Error()))
		}
	}

	// 3. Root user notification channels (Email/Webhook/Bark/Gotify).
	if task.cfg.NotifyAdmins && e.adminNotifySender != nil {
		e.adminNotifySender(render)
	}
}

func (e *securityAlertEngine) sendTest(actorName, ip string) (int, error) {
	cfg := system_setting.GetSecurityAlertSetting()
	envURL, envSecret := system_setting.EnvSecurityAlertWebhook()
	if actorName == "" {
		actorName = "root"
	}
	now := e.nowFunc().Unix()
	event := SecurityAlertEvent{
		EventID:   common.NewRequestId(),
		Timestamp: now,
		Node:      common.NodeName,
		Rule:      "test",
		Severity:  SecuritySeverityInfo,
		Category:  model.AuditCategorySecurity,
		Action:    "security_alert.test",
		Username:  actorName,
		ActorRole: common.RoleRootUser,
		IP:        ip,
		Success:   true,
		Summary:   "Security alert delivery test",
	}

	render := func(lang string) (string, string) {
		args := map[string]any{
			"SystemName": common.SystemName,
			"Actor":      actorName,
			"IP":         ip,
		}
		return i18n.Translate(lang, i18n.MsgSecurityAlertTestSubject, args),
			i18n.Translate(lang, i18n.MsgSecurityAlertTestContent, args)
	}
	title, content := render("")
	payload := SecurityAlertWebhookPayload{
		Type:      dto.NotifyTypeSecurityAlert,
		Title:     title,
		Content:   content,
		Timestamp: now,
		Event:     event,
	}

	delivered := 0
	var errs []string
	if envURL != "" && e.envWebhookSender != nil {
		if err := e.envWebhookSender(envURL, envSecret, payload); err != nil {
			errs = append(errs, "env webhook: "+err.Error())
		} else {
			delivered++
		}
	}
	if cfg.WebhookURL != "" && e.dbWebhookSender != nil {
		if err := e.dbWebhookSender(cfg.WebhookURL, cfg.WebhookSecret, payload); err != nil {
			errs = append(errs, "webhook: "+err.Error())
		} else {
			delivered++
		}
	}
	if cfg.NotifyAdmins && e.adminNotifySender != nil {
		if count := e.adminNotifySender(render); count > 0 {
			delivered += count
		}
	}
	if delivered == 0 && len(errs) == 0 {
		return 0, errors.New("no security alert destination is configured")
	}
	if len(errs) > 0 {
		return delivered, errors.New(strings.Join(errs, "; "))
	}
	return delivered, nil
}

func renderSecurityAlertMessage(lang string, event SecurityAlertEvent) (string, string) {
	actor := event.Username
	if actor == "" {
		if attempted := paramString(event.Params["attempted_username"]); attempted != "" {
			actor = attempted
		} else if event.UserID > 0 {
			actor = fmt.Sprintf("user#%d", event.UserID)
		} else {
			actor = "anonymous"
		}
	}
	result := "success"
	if !event.Success {
		result = "failed"
	}
	route := strings.TrimSpace(event.Method + " " + event.Route)
	if route == "" {
		route = "-"
	}
	args := map[string]any{
		"SystemName": common.SystemName,
		"Severity":   strings.ToUpper(event.Severity),
		"Action":     event.Action,
		"Summary":    event.Summary,
		"Actor":      actor,
		"Role":       securityRoleLabel(event.ActorRole),
		"AuthMethod": event.AuthMethod,
		"IP":         event.IP,
		"Route":      route,
		"Result":     result,
		"RequestID":  event.RequestID,
		"Count":      event.Count,
		"Window":     event.WindowMin,
	}

	switch event.Rule {
	case "failure_burst":
		return i18n.Translate(lang, i18n.MsgSecurityAlertBurstSubject, args),
			i18n.Translate(lang, i18n.MsgSecurityAlertBurstContent, args)
	case "admin_login_new_ip":
		return i18n.Translate(lang, i18n.MsgSecurityAlertNewIPLoginTitle, args),
			i18n.Translate(lang, i18n.MsgSecurityAlertContent, args)
	case "admin_login":
		return i18n.Translate(lang, i18n.MsgSecurityAlertAdminLoginTitle, args),
			i18n.Translate(lang, i18n.MsgSecurityAlertContent, args)
	default:
		return i18n.Translate(lang, i18n.MsgSecurityAlertSubject, args),
			i18n.Translate(lang, i18n.MsgSecurityAlertContent, args)
	}
}

func securityRoleLabel(role int) string {
	switch role {
	case common.RoleRootUser:
		return "root"
	case common.RoleAdminUser:
		return "admin"
	case common.RoleCommonUser:
		return "user"
	default:
		return "anonymous"
	}
}

func isFeishuBotWebhookURL(rawURL string) bool {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	return strings.Contains(parsed.Path, "/open-apis/bot/v2/hook/")
}

// generateFeishuBotSignature implements the official Feishu / Lark custom bot
// HMAC-SHA256 signature: key = "<timestamp>\n<secret>", empty message, Base64.
func generateFeishuBotSignature(secret string, timestamp int64) string {
	stringToSign := fmt.Sprintf("%d\n%s", timestamp, secret)
	mac := hmac.New(sha256.New, []byte(stringToSign))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func feishuCardHeaderTemplate(severity string) string {
	switch strings.ToLower(strings.TrimSpace(severity)) {
	case SecuritySeverityCritical, SecuritySeverityHigh:
		return "red"
	case SecuritySeverityMedium:
		return "orange"
	default:
		return "blue"
	}
}

func marshalSecurityWebhookPayload(webhookURL, secret string, payload SecurityAlertWebhookPayload) ([]byte, bool, error) {
	if !isFeishuBotWebhookURL(webhookURL) {
		data, err := common.Marshal(payload)
		return data, false, err
	}

	ts := payload.Timestamp
	if ts <= 0 {
		ts = time.Now().Unix()
	}

	footerParts := []string{
		fmt.Sprintf("Time: %s", time.Unix(ts, 0).UTC().Format(time.RFC3339)),
	}
	if payload.Event.Node != "" {
		footerParts = append(footerParts, "Node: "+payload.Event.Node)
	}
	if payload.Event.EventID != "" {
		footerParts = append(footerParts, "Event ID: "+payload.Event.EventID)
	}

	body := map[string]any{
		"msg_type": "interactive",
		"card": map[string]any{
			"config": map[string]any{
				"wide_screen_mode": true,
			},
			"header": map[string]any{
				"template": feishuCardHeaderTemplate(payload.Event.Severity),
				"title": map[string]any{
					"tag":     "plain_text",
					"content": payload.Title,
				},
			},
			"elements": []any{
				map[string]any{
					"tag":     "markdown",
					"content": payload.Content,
				},
				map[string]any{
					"tag": "note",
					"elements": []any{
						map[string]any{
							"tag":     "plain_text",
							"content": strings.Join(footerParts, " | "),
						},
					},
				},
			},
		},
	}
	if secret != "" {
		body["timestamp"] = strconv.FormatInt(ts, 10)
		body["sign"] = generateFeishuBotSignature(secret, ts)
	}

	data, err := common.Marshal(body)
	return data, true, err
}

func validateFeishuBotResponse(body io.Reader) error {
	raw, err := io.ReadAll(io.LimitReader(body, 4096))
	if err != nil {
		return fmt.Errorf("failed to read feishu bot response: %w", err)
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil
	}
	var resp struct {
		Code          *int   `json:"code"`
		Msg           string `json:"msg"`
		StatusCode    *int   `json:"StatusCode"`
		StatusMessage string `json:"StatusMessage"`
	}
	if err := common.Unmarshal(trimmed, &resp); err != nil {
		return nil
	}
	if resp.Code != nil && *resp.Code != 0 {
		return fmt.Errorf("feishu bot rejected alert (code=%d): %s", *resp.Code, resp.Msg)
	}
	if resp.StatusCode != nil && *resp.StatusCode != 0 {
		return fmt.Errorf("feishu bot rejected alert (status_code=%d): %s", *resp.StatusCode, resp.StatusMessage)
	}
	return nil
}

func sendProtectedSecurityWebhook(webhookURL, secret string, payload SecurityAlertWebhookPayload) error {
	payloadBytes, isFeishu, err := marshalSecurityWebhookPayload(webhookURL, secret, payload)
	if err != nil {
		return fmt.Errorf("failed to marshal security alert payload: %w", err)
	}
	if system_setting.EnableWorker() {
		workerReq := &WorkerRequest{
			URL:    webhookURL,
			Key:    system_setting.WorkerValidKey,
			Method: http.MethodPost,
			Headers: map[string]string{
				"Content-Type": "application/json",
			},
			Body: payloadBytes,
		}
		if secret != "" && !isFeishu {
			workerReq.Headers["X-Webhook-Signature"] = generateSignature(secret, payloadBytes)
			workerReq.Headers["Authorization"] = "Bearer " + secret
		}
		resp, err := DoWorkerRequest(workerReq)
		if err != nil {
			return fmt.Errorf("failed to send security alert webhook through worker: %w", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return fmt.Errorf("security alert webhook failed with status code: %d", resp.StatusCode)
		}
		if isFeishu {
			return validateFeishuBotResponse(resp.Body)
		}
		return nil
	}

	if err := ValidateSSRFProtectedFetchURL(webhookURL); err != nil {
		return fmt.Errorf("request rejected: %w", err)
	}
	req, err := http.NewRequest(http.MethodPost, webhookURL, bytes.NewBuffer(payloadBytes))
	if err != nil {
		return fmt.Errorf("failed to create security alert webhook request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if secret != "" && !isFeishu {
		req.Header.Set("X-Webhook-Signature", generateSignature(secret, payloadBytes))
	}
	resp, err := GetSSRFProtectedHTTPClient().Do(req)
	if err != nil {
		return fmt.Errorf("failed to send security alert webhook: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("security alert webhook failed with status code: %d", resp.StatusCode)
	}
	if isFeishu {
		return validateFeishuBotResponse(resp.Body)
	}
	return nil
}

// sendEnvSecurityWebhook delivers to the operator-configured environment
// webhook URL without blocking private/VPC SIEM addresses. Redirects are
// disabled to prevent accidental credential/payload redirection.
func sendEnvSecurityWebhook(webhookURL, secret string, payload SecurityAlertWebhookPayload) error {
	payloadBytes, isFeishu, err := marshalSecurityWebhookPayload(webhookURL, secret, payload)
	if err != nil {
		return fmt.Errorf("failed to marshal env security alert payload: %w", err)
	}
	req, err := http.NewRequest(http.MethodPost, webhookURL, bytes.NewBuffer(payloadBytes))
	if err != nil {
		return fmt.Errorf("failed to create env security alert request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if secret != "" && !isFeishu {
		req.Header.Set("X-Webhook-Signature", generateSignature(secret, payloadBytes))
	}
	client := &http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("failed to send env security alert webhook: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("env security alert webhook failed with status code: %d", resp.StatusCode)
	}
	if isFeishu {
		return validateFeishuBotResponse(resp.Body)
	}
	return nil
}

func resolveAuditAction(entry model.AuditLog) string {
	if entry.Action != "" {
		return entry.Action
	}
	if entry.Other.Op != nil && entry.Other.Op.Action != "" {
		return entry.Other.Op.Action
	}
	return entry.Category
}

var allowedKeyLikeAuditFields = map[string]bool{
	"key":                   true,
	"token_id":              true,
	"token_ref":             true,
	"code":                  true,
	"password_reset":        true,
	"requested_ids":         true,
	"returned_ids":          true,
	"revoked_count":         true,
	"revoked_access_tokens": true,
	"quota_raw":             true,
	"requested_quota":       true,
}

func sanitizeAuditParams(op *model.AuditOperation) map[string]any {
	if op == nil || len(op.Params) == 0 {
		return nil
	}
	sanitized := make(map[string]any, len(op.Params))
	for k, v := range op.Params {
		if isBlockedAuditParamKey(k) {
			continue
		}
		sanitized[k] = v
	}
	if len(sanitized) == 0 {
		return nil
	}
	return sanitized
}

func isBlockedAuditParamKey(key string) bool {
	lower := strings.ToLower(strings.TrimSpace(key))
	if allowedKeyLikeAuditFields[lower] {
		return false
	}
	blockedSubstrings := []string{
		"password", "passwd", "secret", "private_key", "api_key",
		"access_token", "refresh_token", "credential", "verification_code",
		"recovery_code", "backup_code", "raw_token",
	}
	for _, sub := range blockedSubstrings {
		if strings.Contains(lower, sub) {
			return true
		}
	}
	return false
}

func paramString(v any) string {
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

func paramInt64(v any) (int64, bool) {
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

func isTruthyParam(v any) bool {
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

func hasParam(params map[string]any, key string) bool {
	if params == nil {
		return false
	}
	_, ok := params[key]
	return ok
}
