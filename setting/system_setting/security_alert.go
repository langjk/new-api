package system_setting

import (
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
)

const (
	SecurityAlertOptionPrefix         = "security_alert."
	SecurityAlertWebhookURLKey        = "security_alert.webhook_url"
	SecurityAlertWebhookSecretKey     = "security_alert.webhook_secret"
	SecurityAlertSecretConfiguredKey  = "security_alert.webhook_secret_configured"
	SecurityAlertEnvWebhookKey        = "security_alert.env_webhook_configured"
	SecurityAlertEnvJSONLogForcedKey  = "security_alert.env_json_log_forced"
	SecurityAlertFailureThresholdKey  = "security_alert.auth_failure_threshold"
	SecurityAlertFailureWindowKey     = "security_alert.auth_failure_window_minutes"
	SecurityAlertQuotaThresholdKey    = "security_alert.quota_alert_threshold"
	SecurityAlertEnvWebhookURLName    = "SECURITY_ALERT_WEBHOOK_URL"
	SecurityAlertEnvWebhookSecretName = "SECURITY_ALERT_WEBHOOK_SECRET"
	SecurityAlertEnvJSONLogName       = "SECURITY_ALERT_JSON_LOG"

	DefaultSecurityAlertFailureThreshold = 5
	MaxSecurityAlertFailureThreshold     = 1000
	DefaultSecurityAlertFailureWindowMin = 5
	MaxSecurityAlertFailureWindowMin     = 1440
	DefaultSecurityAlertQuotaThreshold   = 5000000 // $10 at default 500000/USD
)

type SecurityAlertSetting struct {
	Enabled                  bool   `json:"enabled"`
	WebhookURL               string `json:"webhook_url"`
	WebhookSecret            string `json:"webhook_secret"`
	NotifyAdmins             bool   `json:"notify_admins"`
	StructuredLogEnabled     bool   `json:"structured_log_enabled"`
	AlertOnAdminLogin        bool   `json:"alert_on_admin_login"`
	AlertOnNewIPOnly         bool   `json:"alert_on_new_ip_only"`
	AlertOnP0Operations      bool   `json:"alert_on_p0_operations"`
	AlertOnAuthFailures      bool   `json:"alert_on_auth_failures"`
	AuthFailureThreshold     int    `json:"auth_failure_threshold"`
	AuthFailureWindowMinutes int    `json:"auth_failure_window_minutes"`
	QuotaAlertThreshold      int64  `json:"quota_alert_threshold"`
}

var (
	securityAlertMu      sync.RWMutex
	securityAlertSetting = SecurityAlertSetting{
		Enabled:                  false,
		NotifyAdmins:             true,
		StructuredLogEnabled:     true,
		AlertOnAdminLogin:        true,
		AlertOnNewIPOnly:         false,
		AlertOnP0Operations:      true,
		AlertOnAuthFailures:      true,
		AuthFailureThreshold:     DefaultSecurityAlertFailureThreshold,
		AuthFailureWindowMinutes: DefaultSecurityAlertFailureWindowMin,
		QuotaAlertThreshold:      DefaultSecurityAlertQuotaThreshold,
	}
)

func init() {
	config.GlobalConfig.Register("security_alert", &securityAlertSetting)
}

func GetSecurityAlertSetting() SecurityAlertSetting {
	securityAlertMu.RLock()
	cfg := securityAlertSetting
	securityAlertMu.RUnlock()

	cfg.WebhookURL = strings.TrimSpace(cfg.WebhookURL)
	cfg.WebhookSecret = strings.TrimSpace(cfg.WebhookSecret)
	if cfg.AuthFailureThreshold < 1 {
		cfg.AuthFailureThreshold = DefaultSecurityAlertFailureThreshold
	} else if cfg.AuthFailureThreshold > MaxSecurityAlertFailureThreshold {
		cfg.AuthFailureThreshold = MaxSecurityAlertFailureThreshold
	}
	if cfg.AuthFailureWindowMinutes < 1 {
		cfg.AuthFailureWindowMinutes = DefaultSecurityAlertFailureWindowMin
	} else if cfg.AuthFailureWindowMinutes > MaxSecurityAlertFailureWindowMin {
		cfg.AuthFailureWindowMinutes = MaxSecurityAlertFailureWindowMin
	}
	if cfg.QuotaAlertThreshold < 0 {
		cfg.QuotaAlertThreshold = 0
	}
	return cfg
}

// SetSecurityAlertSetting replaces the in-memory security alert config (used in tests).
func SetSecurityAlertSetting(cfg SecurityAlertSetting) {
	securityAlertMu.Lock()
	securityAlertSetting = cfg
	securityAlertMu.Unlock()
}

// EnvSecurityAlertWebhook returns the environment-enforced out-of-band webhook
// URL and secret. These cannot be disabled or altered via the web console.
func EnvSecurityAlertWebhook() (webhookURL string, secret string) {
	return strings.TrimSpace(os.Getenv(SecurityAlertEnvWebhookURLName)),
		strings.TrimSpace(os.Getenv(SecurityAlertEnvWebhookSecretName))
}

// IsEnvSecurityAlertWebhookConfigured reports whether an immutable env webhook is active.
func IsEnvSecurityAlertWebhookConfigured() bool {
	u, _ := EnvSecurityAlertWebhook()
	return u != ""
}

// IsEnvSecurityAlertJSONLogForced reports whether SECURITY_ALERT_JSON_LOG forces structured JSON logs.
func IsEnvSecurityAlertJSONLogForced() bool {
	v := strings.TrimSpace(os.Getenv(SecurityAlertEnvJSONLogName))
	if v == "" {
		return false
	}
	parsed, err := strconv.ParseBool(v)
	return err == nil && parsed
}

func ValidateSecurityAlertOption(key, value string) error {
	switch key {
	case SecurityAlertSecretConfiguredKey, SecurityAlertEnvWebhookKey, SecurityAlertEnvJSONLogForcedKey:
		return common.NewMessage("Security alert status fields are read-only")
	case SecurityAlertWebhookURLKey:
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			return nil
		}
		parsed, err := url.Parse(trimmed)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return common.NewMessage("Security alert webhook URL must be a valid HTTP or HTTPS URL")
		}
		return nil
	case SecurityAlertFailureThresholdKey:
		n, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || n < 1 || n > MaxSecurityAlertFailureThreshold {
			return fmt.Errorf("security alert failure threshold must be between 1 and %d", MaxSecurityAlertFailureThreshold)
		}
		return nil
	case SecurityAlertFailureWindowKey:
		n, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || n < 1 || n > MaxSecurityAlertFailureWindowMin {
			return fmt.Errorf("security alert failure window must be between 1 and %d minutes", MaxSecurityAlertFailureWindowMin)
		}
		return nil
	case SecurityAlertQuotaThresholdKey:
		n, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
		if err != nil || n < 0 {
			return common.NewMessage("Quota alert threshold must be zero or a positive integer")
		}
		return nil
	default:
		return nil
	}
}
