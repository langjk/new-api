package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestSecurityEngine(now *time.Time) (*securityAlertEngine, *[]string, *[]SecurityAlertWebhookPayload, *[]SecurityAlertWebhookPayload, *int) {
	engine := newSecurityAlertEngine()
	engine.syncDelivery = true
	engine.nowFunc = func() time.Time { return *now }
	engine.priorLoginLookup = nil

	var jsonLogs []string
	var envPayloads []SecurityAlertWebhookPayload
	var dbPayloads []SecurityAlertWebhookPayload
	adminNotifications := 0

	engine.jsonLogSink = func(line string) {
		jsonLogs = append(jsonLogs, line)
	}
	engine.envWebhookSender = func(_, _ string, payload SecurityAlertWebhookPayload) error {
		envPayloads = append(envPayloads, payload)
		return nil
	}
	engine.dbWebhookSender = func(_, _ string, payload SecurityAlertWebhookPayload) error {
		dbPayloads = append(dbPayloads, payload)
		return nil
	}
	engine.adminNotifySender = func(render func(lang string) (string, string)) int {
		title, content := render("en")
		if title != "" && content != "" {
			adminNotifications++
			return 1
		}
		return 0
	}
	return engine, &jsonLogs, &envPayloads, &dbPayloads, &adminNotifications
}

func saveAndRestoreSecurityAlertSetting(t *testing.T, cfg system_setting.SecurityAlertSetting) {
	t.Helper()
	prev := system_setting.GetSecurityAlertSetting()
	t.Cleanup(func() { system_setting.SetSecurityAlertSetting(prev) })
	system_setting.SetSecurityAlertSetting(cfg)
}

func TestSecurityAlertEnvWebhookEnforcedWhenConsoleDisabled(t *testing.T) {
	var mu sync.Mutex
	var receivedBody []byte
	var receivedSig string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		mu.Lock()
		receivedBody = body
		receivedSig = r.Header.Get("X-Webhook-Signature")
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	t.Setenv(system_setting.SecurityAlertEnvWebhookURLName, server.URL)
	t.Setenv(system_setting.SecurityAlertEnvWebhookSecretName, "env-signing-secret")
	saveAndRestoreSecurityAlertSetting(t, system_setting.SecurityAlertSetting{
		Enabled:             false, // Console alerts turned off
		WebhookURL:          "https://ignored.example.com/hook",
		NotifyAdmins:        true,
		AlertOnP0Operations: true,
	})

	now := time.Unix(1700000000, 0)
	engine := newSecurityAlertEngine()
	engine.syncDelivery = true
	engine.nowFunc = func() time.Time { return now }
	engine.jsonLogSink = func(string) {}
	dbCalled := false
	adminCalled := false
	engine.dbWebhookSender = func(_, _ string, _ SecurityAlertWebhookPayload) error {
		dbCalled = true
		return nil
	}
	engine.adminNotifySender = func(func(lang string) (string, string)) int {
		adminCalled = true
		return 1
	}

	engine.handle(model.AuditLog{
		EventId:   "evt-env-1",
		RequestId: "req-env-1",
		UserId:    1,
		Username:  "root",
		ActorRole: common.RoleRootUser,
		Category:  model.AuditCategoryOperation,
		Action:    "channel.key_view",
		Ip:        "203.0.113.10",
		Method:    "POST",
		Route:     "/api/channel/:id/key",
		Status:    200,
		Success:   true,
		Content:   "Viewed channel key openai (ID: 7)",
		CreatedAt: now.Unix(),
	})

	assert.False(t, dbCalled, "DB webhook must not fire when console alerts are disabled")
	assert.False(t, adminCalled, "Root notifications must not fire when console alerts are disabled")

	mu.Lock()
	defer mu.Unlock()
	require.NotEmpty(t, receivedBody, "env webhook must still receive alert even when console alerts are disabled")

	mac := hmac.New(sha256.New, []byte("env-signing-secret"))
	mac.Write(receivedBody)
	expectedSig := hex.EncodeToString(mac.Sum(nil))
	assert.Equal(t, expectedSig, receivedSig)

	var decoded SecurityAlertWebhookPayload
	require.NoError(t, common.Unmarshal(receivedBody, &decoded))
	assert.Equal(t, "security_alert", decoded.Type)
	assert.Equal(t, "channel.key_view", decoded.Event.Action)
	assert.Equal(t, SecuritySeverityCritical, decoded.Event.Severity)
}

func TestSecurityAlertAdminLoginNewIPDetection(t *testing.T) {
	t.Setenv(system_setting.SecurityAlertEnvWebhookURLName, "")
	saveAndRestoreSecurityAlertSetting(t, system_setting.SecurityAlertSetting{
		Enabled:           true,
		WebhookURL:        "https://hooks.example.com/alert",
		NotifyAdmins:      true,
		AlertOnAdminLogin: true,
		AlertOnNewIPOnly:  true,
	})

	now := time.Unix(1700000000, 0)
	engine, _, _, dbPayloads, adminCount := newTestSecurityEngine(&now)

	entry := model.AuditLog{
		EventId:   "evt-login-1",
		UserId:    1,
		Username:  "root",
		ActorRole: common.RoleRootUser,
		Category:  model.AuditCategoryLogin,
		Action:    "login",
		Ip:        "198.51.100.5",
		UserAgent: "Mozilla/5.0 Chrome/120",
		Success:   true,
		CreatedAt: now.Unix(),
	}
	engine.handle(entry)
	require.Len(t, *dbPayloads, 1)
	assert.Equal(t, "admin_login_new_ip", (*dbPayloads)[0].Event.Rule)
	assert.Equal(t, SecuritySeverityHigh, (*dbPayloads)[0].Event.Severity)
	assert.Equal(t, 1, *adminCount)

	// Same IP + UA should be suppressed when AlertOnNewIPOnly is enabled.
	now = now.Add(5 * time.Minute)
	entry.EventId = "evt-login-2"
	entry.CreatedAt = now.Unix()
	engine.handle(entry)
	assert.Len(t, *dbPayloads, 1)

	// Different IP must alert again.
	now = now.Add(5 * time.Minute)
	entry.EventId = "evt-login-3"
	entry.Ip = "198.51.100.99"
	entry.CreatedAt = now.Unix()
	engine.handle(entry)
	require.Len(t, *dbPayloads, 2)
	assert.Equal(t, "admin_login_new_ip", (*dbPayloads)[1].Event.Rule)

	// After a restart (fresh engine with empty in-memory cache), a prior login
	// found in audit storage suppresses a false new-IP alert.
	restarted, _, _, restartedPayloads, _ := newTestSecurityEngine(&now)
	restarted.priorLoginLookup = func(userID int, ip, userAgent string, since int64) (int64, error) {
		if userID == 1 && ip == "198.51.100.99" && userAgent == entry.UserAgent && since <= now.Unix() {
			return now.Add(-time.Hour).Unix(), nil
		}
		return 0, nil
	}
	entry.EventId = "evt-login-4"
	restarted.handle(entry)
	assert.Empty(t, *restartedPayloads, "known IP from audit log must not alert after restart")
}

func TestSecurityAlertNoiseReduction(t *testing.T) {
	t.Setenv(system_setting.SecurityAlertEnvWebhookURLName, "")
	saveAndRestoreSecurityAlertSetting(t, system_setting.SecurityAlertSetting{
		Enabled:              true,
		WebhookURL:           "https://hooks.example.com/alert",
		StructuredLogEnabled: true,
		AlertOnAdminLogin:    true,
		AlertOnNewIPOnly:     false,
		AlertOnP0Operations:  true,
	})

	now := time.Unix(1700000000, 0)
	engine, jsonLogs, _, dbPayloads, _ := newTestSecurityEngine(&now)

	// 1. Non-root supplier login must not trigger a real-time alert even when
	// AlertOnNewIPOnly is off, but still emits a structured JSON audit log.
	engine.handle(model.AuditLog{
		EventId:   "evt-supplier-login",
		UserId:    10,
		Username:  "supplier-a",
		ActorRole: common.RoleAdminUser,
		Category:  model.AuditCategoryLogin,
		Action:    "login",
		Ip:        "198.51.100.10",
		UserAgent: "Mozilla/5.0",
		Success:   true,
		CreatedAt: now.Unix(),
	})
	assert.Empty(t, *dbPayloads)
	require.Len(t, *jsonLogs, 1)
	assert.Contains(t, (*jsonLogs)[0], `"rule":"admin_login"`)

	// 2. Medium-severity supplier operations stay in logs without sending alerts.
	engine.handle(model.AuditLog{
		EventId:   "evt-reenable",
		UserId:    10,
		Username:  "supplier-a",
		ActorRole: common.RoleAdminUser,
		Category:  model.AuditCategoryOperation,
		Action:    "channel.status_update",
		Success:   true,
		CreatedAt: now.Unix(),
		Other: model.AuditOther{
			Op: &model.AuditOperation{
				Action: "channel.status_update",
				Params: model.AuditFields{"from_status": 3, "status": 1, "changed": true},
			},
		},
	})
	assert.Empty(t, *dbPayloads)
	require.Len(t, *jsonLogs, 2)
	assert.Contains(t, (*jsonLogs)[1], `"rule":"supplier_channel_reenable"`)

	// 3. Repeated alerts for the same (rule, actor) within the cooldown window
	// collapse to one notification, while distinct rules or expired windows deliver.
	fireKeyView := func(id string) {
		engine.handle(model.AuditLog{
			EventId:   id,
			UserId:    1,
			Username:  "root",
			ActorRole: common.RoleRootUser,
			Category:  model.AuditCategoryOperation,
			Action:    "channel.key_view",
			Success:   true,
			CreatedAt: now.Unix(),
		})
	}
	fireKeyView("evt-kv-1")
	require.Len(t, *dbPayloads, 1)

	now = now.Add(2 * time.Minute)
	fireKeyView("evt-kv-2")
	assert.Len(t, *dbPayloads, 1, "duplicate alert within cooldown window must be suppressed")

	// A different rule by the same actor still alerts immediately.
	engine.handle(model.AuditLog{
		EventId:   "evt-del-1",
		UserId:    1,
		Username:  "root",
		ActorRole: common.RoleRootUser,
		Category:  model.AuditCategoryOperation,
		Action:    "user.delete",
		Success:   true,
		CreatedAt: now.Unix(),
	})
	require.Len(t, *dbPayloads, 2)
	assert.Equal(t, "privilege_account_change", (*dbPayloads)[1].Event.Rule)

	// Once cooldown expires, the original rule alerts again.
	now = now.Add(securityAlertOperationCooldown)
	fireKeyView("evt-kv-3")
	require.Len(t, *dbPayloads, 3)

	// 4. Exempt critical rules (security alert config tampering & auto-responses)
	// must never be suppressed by cooldown.
	for i := range 2 {
		engine.handle(model.AuditLog{
			EventId:   fmt.Sprintf("evt-tamper-%d", i),
			UserId:    1,
			Username:  "root",
			ActorRole: common.RoleRootUser,
			Category:  model.AuditCategoryOperation,
			Action:    "option.update",
			Success:   true,
			CreatedAt: now.Unix(),
			Other: model.AuditOther{
				Op: &model.AuditOperation{
					Action: "option.update",
					Params: model.AuditFields{"key": "security_alert.enabled"},
				},
			},
		})
	}
	require.Len(t, *dbPayloads, 5)
	assert.Equal(t, "security_alert_config_change", (*dbPayloads)[3].Event.Rule)
	assert.Equal(t, "security_alert_config_change", (*dbPayloads)[4].Event.Rule)

	// 5. A high-severity sub-account action (create/disable) must never
	// suppress a critical reset_password or delete alert under the shared
	// supplier_sub_account_change rule, and actions on distinct targets must
	// each alert.
	engine.handle(model.AuditLog{
		EventId:   "evt-sub-create",
		UserId:    10,
		Username:  "supplier-a",
		ActorRole: common.RoleAdminUser,
		Category:  model.AuditCategoryOperation,
		Action:    "sub_account.create",
		Success:   true,
		CreatedAt: now.Unix(),
		Other: model.AuditOther{
			Op: &model.AuditOperation{
				Action: "sub_account.create",
				Params: model.AuditFields{"id": 101, "username": "sub-1"},
			},
		},
	})
	require.Len(t, *dbPayloads, 6)

	engine.handle(model.AuditLog{
		EventId:   "evt-sub-reset",
		UserId:    10,
		Username:  "supplier-a",
		ActorRole: common.RoleAdminUser,
		Category:  model.AuditCategoryOperation,
		Action:    "sub_account.manage",
		Success:   true,
		CreatedAt: now.Unix(),
		Other: model.AuditOther{
			Op: &model.AuditOperation{
				Action: "sub_account.manage",
				Params: model.AuditFields{"action": "reset_password", "id": 101, "username": "sub-1"},
			},
		},
	})
	require.Len(t, *dbPayloads, 7, "critical reset_password must not be suppressed by sub_account.create cooldown")

	engine.handle(model.AuditLog{
		EventId:   "evt-sub-delete-101",
		UserId:    10,
		Username:  "supplier-a",
		ActorRole: common.RoleAdminUser,
		Category:  model.AuditCategoryOperation,
		Action:    "sub_account.manage",
		Success:   true,
		CreatedAt: now.Unix(),
		Other: model.AuditOther{
			Op: &model.AuditOperation{
				Action: "sub_account.manage",
				Params: model.AuditFields{"action": "delete", "id": 101, "username": "sub-1"},
			},
		},
	})
	require.Len(t, *dbPayloads, 8)

	engine.handle(model.AuditLog{
		EventId:   "evt-sub-delete-102",
		UserId:    10,
		Username:  "supplier-a",
		ActorRole: common.RoleAdminUser,
		Category:  model.AuditCategoryOperation,
		Action:    "sub_account.manage",
		Success:   true,
		CreatedAt: now.Unix(),
		Other: model.AuditOther{
			Op: &model.AuditOperation{
				Action: "sub_account.manage",
				Params: model.AuditFields{"action": "delete", "id": 102, "username": "sub-2"},
			},
		},
	})
	require.Len(t, *dbPayloads, 9, "critical delete on a second sub-account must alert")
}

func TestSecurityAlertFailureBurstSlidingWindowAndCooldown(t *testing.T) {
	t.Setenv(system_setting.SecurityAlertEnvWebhookURLName, "")
	saveAndRestoreSecurityAlertSetting(t, system_setting.SecurityAlertSetting{
		Enabled:                  true,
		WebhookURL:               "https://hooks.example.com/alert",
		AlertOnAuthFailures:      true,
		AuthFailureThreshold:     3,
		AuthFailureWindowMinutes: 5,
	})

	now := time.Unix(1700000000, 0)
	engine, _, _, dbPayloads, _ := newTestSecurityEngine(&now)

	fire := func(id string) {
		engine.handle(model.AuditLog{
			EventId:   id,
			Category:  model.AuditCategoryLogin,
			Action:    "login.failed",
			Ip:        "203.0.113.55",
			Success:   false,
			Status:    200,
			CreatedAt: now.Unix(),
			Other: model.AuditOther{
				Op: &model.AuditOperation{
					Action: "login.failed",
					Params: model.AuditFields{
						"method":             "password",
						"attempted_username": "root",
					},
				},
			},
		})
	}

	fire("f1")
	fire("f2")
	assert.Empty(t, *dbPayloads, "below threshold must not alert")

	fire("f3")
	require.Len(t, *dbPayloads, 1, "reaching threshold must alert")
	assert.Equal(t, "failure_burst", (*dbPayloads)[0].Event.Rule)
	assert.Equal(t, 3, (*dbPayloads)[0].Event.Count)
	assert.Equal(t, 5, (*dbPayloads)[0].Event.WindowMin)

	// Additional failure within cooldown window should not spam.
	now = now.Add(time.Minute)
	fire("f4")
	assert.Len(t, *dbPayloads, 1)

	// A client that keeps failing is reported again after an hour, not every window.
	now = now.Add(6 * time.Minute)
	for i := range 3 {
		fire(fmt.Sprintf("quiet-%d", i))
	}
	assert.Len(t, *dbPayloads, 1)

	now = now.Add(time.Hour)
	fire("f5")
	fire("f6")
	assert.Len(t, *dbPayloads, 1)
	fire("f7")
	require.Len(t, *dbPayloads, 2)
}

func TestSecurityAlertQuotaThresholdAndSecretSanitization(t *testing.T) {
	t.Setenv(system_setting.SecurityAlertEnvWebhookURLName, "")
	t.Setenv(system_setting.SecurityAlertEnvJSONLogName, "true")
	saveAndRestoreSecurityAlertSetting(t, system_setting.SecurityAlertSetting{
		Enabled:              true,
		WebhookURL:           "https://hooks.example.com/alert",
		StructuredLogEnabled: false, // Env var must force JSON logs on
		AlertOnP0Operations:  true,
		QuotaAlertThreshold:  1000000,
	})

	now := time.Unix(1700000000, 0)
	engine, jsonLogs, _, dbPayloads, _ := newTestSecurityEngine(&now)

	// Below threshold: no alert, but JSON log still emitted because env var forces it.
	engine.handle(model.AuditLog{
		EventId:   "q1",
		UserId:    1,
		Username:  "root",
		ActorRole: common.RoleRootUser,
		Category:  model.AuditCategoryOperation,
		Action:    "user.quota_add",
		Success:   true,
		CreatedAt: now.Unix(),
		Other: model.AuditOther{
			Op: &model.AuditOperation{
				Action: "user.quota_add",
				Params: model.AuditFields{
					"quota":                 500000,
					"password":              "MUST_NOT_APPEAR",
					"verification_code":     "999999",
					"revoked_access_tokens": 2,
				},
			},
		},
	})
	assert.Empty(t, *dbPayloads)
	require.Len(t, *jsonLogs, 1)
	assert.NotContains(t, (*jsonLogs)[0], "MUST_NOT_APPEAR")
	assert.NotContains(t, (*jsonLogs)[0], "999999")
	assert.Contains(t, (*jsonLogs)[0], `"revoked_access_tokens":2`)

	// Redemption batch exceeding threshold (5 * 300000 = 1500000 >= 1000000).
	engine.handle(model.AuditLog{
		EventId:   "q2",
		UserId:    1,
		Username:  "root",
		ActorRole: common.RoleRootUser,
		Category:  model.AuditCategoryOperation,
		Action:    "redemption.create",
		Success:   true,
		CreatedAt: now.Unix(),
		Other: model.AuditOther{
			Op: &model.AuditOperation{
				Action: "redemption.create",
				Params: model.AuditFields{
					"count":     5,
					"quota_raw": 300000,
				},
			},
		},
	})
	require.Len(t, *dbPayloads, 1)
	assert.Equal(t, "quota_mutation", (*dbPayloads)[0].Event.Rule)

	// Modifying security_alert.* option itself must always trigger tamper alert.
	engine.handle(model.AuditLog{
		EventId:   "opt1",
		UserId:    1,
		Username:  "root",
		ActorRole: common.RoleRootUser,
		Category:  model.AuditCategoryOperation,
		Action:    "option.update",
		Success:   true,
		CreatedAt: now.Unix(),
		Other: model.AuditOther{
			Op: &model.AuditOperation{
				Action: "option.update",
				Params: model.AuditFields{"key": "security_alert.enabled"},
			},
		},
	})
	require.Len(t, *dbPayloads, 2)
	assert.Equal(t, "security_alert_config_change", (*dbPayloads)[1].Event.Rule)
}

func TestSecurityAlertSupplierChannelRules(t *testing.T) {
	// Params arrive as Go values from handlers and as decoded JSON from storage.
	decodedFields := []any{"models", "model_mapping"}
	for _, testCase := range []struct {
		name         string
		role         int
		action       string
		params       map[string]any
		wantRule     string
		wantSeverity string
	}{
		{name: "supplier replaces a channel key", role: common.RoleAdminUser, action: "channel.update",
			params: map[string]any{"changed_fields": []string{"key", "name"}}, wantRule: "supplier_channel_key_change", wantSeverity: SecuritySeverityHigh},
		{name: "supplier changes a model mapping", role: common.RoleAdminUser, action: "channel.update",
			params: map[string]any{"changed_fields": decodedFields}, wantRule: "supplier_model_mapping_change", wantSeverity: SecuritySeverityMedium},
		{name: "supplier clears a legacy identity model mapping", role: common.RoleAdminUser, action: "channel.update",
			params: map[string]any{
				"changed_fields": []string{"model_mapping"},
				"changes": map[string]any{
					"model_mapping": map[string]any{"from": `{"gpt-6-sol":"gpt-6-sol"}`, "to": ""},
				},
			}},
		{name: "supplier clears a real cross-model mapping", role: common.RoleAdminUser, action: "channel.update",
			params: map[string]any{
				"changed_fields": []string{"model_mapping"},
				"changes": map[string]any{
					"model_mapping": map[string]any{"from": `{"gpt-4o":"gpt-4o-mini"}`, "to": ""},
				},
			}, wantRule: "supplier_model_mapping_change", wantSeverity: SecuritySeverityMedium},
		{name: "supplier edits only models", role: common.RoleAdminUser, action: "channel.update",
			params: map[string]any{"changed_fields": []string{"models"}}},
		{name: "root replaces a channel key", role: common.RoleRootUser, action: "channel.update",
			params: map[string]any{"changed_fields": []string{"key"}}},
		{name: "supplier creates with a model mapping", role: common.RoleAdminUser, action: "channel.create",
			params: map[string]any{"model_mapping": `{"gpt-4o":"gpt-4o-mini"}`}, wantRule: "supplier_model_mapping_change", wantSeverity: SecuritySeverityMedium},
		{name: "supplier creates with an identity-only model mapping", role: common.RoleAdminUser, action: "channel.create",
			params: map[string]any{"model_mapping": `{"gpt-6-sol":"gpt-6-sol","gpt-6-astra":"gpt-6-astra"}`}},
		{name: "supplier creates without a model mapping", role: common.RoleAdminUser, action: "channel.create",
			params: map[string]any{"name": "plain"}},
		{name: "supplier re-enables an automatically disabled channel", role: common.RoleAdminUser, action: "channel.status_update",
			params: map[string]any{"from_status": 3, "status": 1, "changed": true}, wantRule: "supplier_channel_reenable", wantSeverity: SecuritySeverityMedium},
		{name: "supplier re-enables a manually disabled channel", role: common.RoleAdminUser, action: "channel.status_update",
			params: map[string]any{"from_status": 2, "status": 1, "changed": true}},
		{name: "supplier status request that changed nothing", role: common.RoleAdminUser, action: "channel.status_update",
			params: map[string]any{"from_status": 3, "status": 1, "changed": false}},
		{name: "supplier batch re-enables automatically disabled channels", role: common.RoleAdminUser, action: "channel.status_update_batch",
			params: map[string]any{"reenabled_auto_disabled_count": 2}, wantRule: "supplier_channel_reenable", wantSeverity: SecuritySeverityMedium},
		{name: "root batch re-enables automatically disabled channels", role: common.RoleRootUser, action: "channel.status_update_batch",
			params: map[string]any{"reenabled_auto_disabled_count": 2}},
		{name: "supplier creates a sub-account", role: common.RoleAdminUser, action: "sub_account.create",
			params: map[string]any{"username": "sub"}, wantRule: "supplier_sub_account_change", wantSeverity: SecuritySeverityHigh},
		{name: "supplier disables a sub-account", role: common.RoleAdminUser, action: "sub_account.manage",
			params: map[string]any{"action": "disable"}, wantRule: "supplier_sub_account_change", wantSeverity: SecuritySeverityHigh},
		{name: "supplier resets a sub-account password", role: common.RoleAdminUser, action: "sub_account.manage",
			params: map[string]any{"action": "reset_password"}, wantRule: "supplier_sub_account_change", wantSeverity: SecuritySeverityCritical},
		{name: "supplier deletes a sub-account", role: common.RoleAdminUser, action: "sub_account.manage",
			params: map[string]any{"action": "delete"}, wantRule: "supplier_sub_account_change", wantSeverity: SecuritySeverityCritical},
		{name: "supplier renames a sub-account", role: common.RoleAdminUser, action: "sub_account.update",
			params: map[string]any{"username": "sub"}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			entry := model.AuditLog{ActorRole: testCase.role, Action: testCase.action, Success: true}
			severity, rule, alert := model.ClassifyAuditOperation(entry, testCase.action, testCase.params, 0)
			assert.Equal(t, testCase.wantRule != "", alert)
			assert.Equal(t, testCase.wantRule, rule)
			// The stored severity and reason use the same rules, so the audit
			// page stays aligned with the real-time alert engine.
			entry.Other.Op = &model.AuditOperation{Action: testCase.action, Params: testCase.params}
			stored, reason := model.ClassifyAuditSeverityWithReason(entry)
			if alert {
				assert.Equal(t, testCase.wantSeverity, severity)
				assert.Equal(t, testCase.wantSeverity, stored)
				assert.Equal(t, testCase.wantRule, reason)
			} else {
				assert.Equal(t, model.AuditSeverityInfo, stored)
				assert.Equal(t, "", reason)
			}
		})
	}
}

func TestValidateSecurityAlertOption(t *testing.T) {
	require.Error(t, system_setting.ValidateSecurityAlertOption(system_setting.SecurityAlertEnvWebhookKey, "false"))
	require.Error(t, system_setting.ValidateSecurityAlertOption(system_setting.SecurityAlertSecretConfiguredKey, "true"))
	require.Error(t, system_setting.ValidateSecurityAlertOption(system_setting.SecurityAlertEnvJSONLogForcedKey, "false"))
	require.Error(t, system_setting.ValidateSecurityAlertOption(system_setting.SecurityAlertWebhookURLKey, "ftp://evil.example.com"))
	require.NoError(t, system_setting.ValidateSecurityAlertOption(system_setting.SecurityAlertWebhookURLKey, "https://hooks.example.com/security"))
	require.NoError(t, system_setting.ValidateSecurityAlertOption(system_setting.SecurityAlertWebhookURLKey, ""))
	require.Error(t, system_setting.ValidateSecurityAlertOption(system_setting.SecurityAlertFailureThresholdKey, "0"))
	require.Error(t, system_setting.ValidateSecurityAlertOption(system_setting.SecurityAlertFailureWindowKey, "2000"))
	require.Error(t, system_setting.ValidateSecurityAlertOption(system_setting.SecurityAlertQuotaThresholdKey, "-1"))
	require.NoError(t, system_setting.ValidateSecurityAlertOption(system_setting.SecurityAlertQuotaThresholdKey, "0"))
}

func TestFeishuBotSecurityWebhookCardSigningAndResponseValidation(t *testing.T) {
	assert.True(t, isFeishuBotWebhookURL("https://open.feishu.cn/open-apis/bot/v2/hook/abc-123"))
	assert.True(t, isFeishuBotWebhookURL("https://open.larksuite.com/open-apis/bot/v2/hook/xyz-789"))
	assert.True(t, isFeishuBotWebhookURL("https://feishu.internal.example.com/open-apis/bot/v2/hook/private-1"))
	assert.False(t, isFeishuBotWebhookURL("https://hooks.example.com/security"))

	var mu sync.Mutex
	var gotBody []byte
	var gotSigHeader string
	var gotAuthHeader string
	responseJSON := `{"code":0,"msg":"success","data":{}}`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		mu.Lock()
		gotBody = body
		gotSigHeader = r.Header.Get("X-Webhook-Signature")
		gotAuthHeader = r.Header.Get("Authorization")
		resp := responseJSON
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(resp))
	}))
	defer server.Close()

	feishuURL := server.URL + "/open-apis/bot/v2/hook/test-bot-token"
	secret := "feishu-bot-secret"
	ts := int64(1700001234)
	payload := SecurityAlertWebhookPayload{
		Type:      "security_alert",
		Title:     "[New API] Security Alert (CRITICAL): channel.key_view",
		Content:   "Sensitive operation detected.\nAction: channel.key_view",
		Timestamp: ts,
		Event: SecurityAlertEvent{
			EventID:  "evt-feishu-1",
			Node:     "node-1",
			Severity: SecuritySeverityCritical,
			Action:   "channel.key_view",
		},
	}

	require.NoError(t, sendEnvSecurityWebhook(feishuURL, secret, payload))

	mu.Lock()
	bodyCopy := append([]byte(nil), gotBody...)
	sigHeader := gotSigHeader
	authHeader := gotAuthHeader
	mu.Unlock()

	assert.Empty(t, sigHeader, "Feishu webhook must sign in body, not X-Webhook-Signature header")
	assert.Empty(t, authHeader, "Feishu webhook must not leak signing secret in Authorization header")

	var decoded map[string]any
	require.NoError(t, common.Unmarshal(bodyCopy, &decoded))
	assert.Equal(t, "interactive", decoded["msg_type"])
	assert.Equal(t, "1700001234", decoded["timestamp"])

	// Verify official Feishu signature: base64(HMAC-SHA256(key="<ts>\n<secret>", msg=""))
	mac := hmac.New(sha256.New, []byte(fmt.Sprintf("%d\n%s", ts, secret)))
	expectedSign := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	assert.Equal(t, expectedSign, decoded["sign"])

	card, ok := decoded["card"].(map[string]any)
	require.True(t, ok)
	header, ok := card["header"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "red", header["template"])

	// Feishu HTTP 200 with non-zero code must return an error.
	mu.Lock()
	responseJSON = `{"code":19021,"msg":"sign match fail"}`
	mu.Unlock()
	err := sendEnvSecurityWebhook(feishuURL, secret, payload)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "code=19021")

	// Feishu HTTP 200 with legacy StatusCode != 0 must also return an error.
	mu.Lock()
	responseJSON = `{"StatusCode":19024,"StatusMessage":"Key Words Not Found"}`
	mu.Unlock()
	err = sendEnvSecurityWebhook(feishuURL, secret, payload)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "status_code=19024")
}

func TestSecurityAutoResponse(t *testing.T) {
	truncate(t)
	model.RegisterAuditLogHook(HandleAuditLogEvent)
	t.Cleanup(func() {
		model.RegisterAuditLogHook(nil)
		model.LOG_DB.Exec("DELETE FROM audit_logs")
		model.DB.Exec("DELETE FROM user_sessions")
		rootCooldownUntil.Clear()
	})

	createUser := func(t *testing.T, username string, role int) *model.User {
		user := &model.User{Username: username, Role: role, Status: common.UserStatusEnabled, Group: "default", AffCode: "auto-response-" + username}
		require.NoError(t, model.DB.Create(user).Error)
		return user
	}
	// A supplier replacing a channel key is classified high.
	replaceChannelKey := func(user *model.User) {
		model.RecordOperationAuditLog(user.Id, user.Role, "Updated channel", "203.0.113.7", "channel.update",
			map[string]any{"changed_fields": []string{"key"}}, &model.AuditAdminInfo{AdminID: user.Id}, nil)
	}
	statusOf := func(t *testing.T, user *model.User) int {
		reloaded, err := model.GetUserById(user.Id, false)
		require.NoError(t, err)
		return reloaded.Status
	}
	responses := func(t *testing.T, user *model.User, action string) []model.AuditLog {
		var rows []model.AuditLog
		require.NoError(t, model.LOG_DB.Where("user_id = ? AND action = ?", user.Id, action).Find(&rows).Error)
		return rows
	}
	insertPastEvent := func(t *testing.T, user *model.User, action, severity string, age time.Duration) {
		require.NoError(t, model.LOG_DB.Create(&model.AuditLog{
			EventId: common.NewRequestId(), UserId: user.Id, ActorRole: user.Role,
			CreatedAt: time.Now().Add(-age).Unix(), Severity: severity, Action: action,
		}).Error)
	}

	t.Run("a supplier is disabled on the fifth high-risk operation within ten minutes", func(t *testing.T) {
		supplier := createUser(t, "auto-disable-supplier", common.RoleAdminUser)
		for range 4 {
			replaceChannelKey(supplier)
		}
		require.Equal(t, common.UserStatusEnabled, statusOf(t, supplier))
		assert.Empty(t, responses(t, supplier, model.AuditActionAutoDisable))

		replaceChannelKey(supplier)
		assert.Equal(t, common.UserStatusDisabled, statusOf(t, supplier))
		disabled := responses(t, supplier, model.AuditActionAutoDisable)
		require.Len(t, disabled, 1)
		assert.Equal(t, model.AuditSeverityCritical, disabled[0].Severity)
	})

	t.Run("routine operations on one's own account do not count toward disabling", func(t *testing.T) {
		supplier := createUser(t, "self-service-supplier", common.RoleAdminUser)
		for range 5 {
			model.RecordOperationAuditLog(supplier.Id, supplier.Role, "Account password change", "203.0.113.7", "user.password_change",
				map[string]any{"success": true}, nil, nil)
		}
		for range 4 {
			replaceChannelKey(supplier)
		}
		assert.Equal(t, common.UserStatusEnabled, statusOf(t, supplier))
	})

	t.Run("opening sub-accounts does not count toward disabling, but resetting and deleting them does", func(t *testing.T) {
		supplier := createUser(t, "sub-account-parent", common.RoleAdminUser)
		subAccountEvent := func(action string, params map[string]any) {
			model.RecordOperationAuditLog(supplier.Id, supplier.Role, "Sub-account change", "203.0.113.7", action,
				params, &model.AuditAdminInfo{AdminID: supplier.Id}, nil)
		}
		for range 6 {
			subAccountEvent("sub_account.create", map[string]any{"username": "sub", "id": 99})
		}
		for range 4 {
			subAccountEvent("sub_account.manage", map[string]any{"action": "reset_password", "id": 99})
		}
		require.Equal(t, common.UserStatusEnabled, statusOf(t, supplier))

		subAccountEvent("sub_account.manage", map[string]any{"action": "delete", "id": 99})
		assert.Equal(t, common.UserStatusDisabled, statusOf(t, supplier))
	})

	t.Run("operations older than ten minutes do not count", func(t *testing.T) {
		supplier := createUser(t, "stale-events-supplier", common.RoleAdminUser)
		for range 4 {
			insertPastEvent(t, supplier, "channel.update", model.AuditSeverityHigh, 11*time.Minute)
		}
		replaceChannelKey(supplier)
		assert.Equal(t, common.UserStatusEnabled, statusOf(t, supplier))
	})

	t.Run("root enters a thirty-minute write cooldown on the tenth operation and stays enabled", func(t *testing.T) {
		root := createUser(t, "auto-cooldown-root", common.RoleRootUser)
		changeGroupRatio := func() {
			model.RecordOperationAuditLog(root.Id, root.Role, "Updated system setting", "203.0.113.8", "option.update",
				map[string]any{"key": "GroupRatio"}, &model.AuditAdminInfo{AdminID: root.Id}, nil)
		}
		for range 9 {
			changeGroupRatio()
		}
		_, cooling := RootCooldownRemaining(root.Id)
		require.False(t, cooling)

		changeGroupRatio()
		remaining, cooling := RootCooldownRemaining(root.Id)
		require.True(t, cooling)
		assert.InDelta(t, (30 * time.Minute).Seconds(), remaining.Seconds(), 5)
		assert.Equal(t, common.UserStatusEnabled, statusOf(t, root))
		assert.Len(t, responses(t, root, model.AuditActionRootCooldown), 1)

		// Another node has no cached deadline and reads it from the audit log.
		rootCooldownUntil.Delete(root.Id)
		_, cooling = RootCooldownRemaining(root.Id)
		assert.True(t, cooling)
	})

	t.Run("a root cooldown older than thirty minutes has ended", func(t *testing.T) {
		root := createUser(t, "cooled-down-root", common.RoleRootUser)
		insertPastEvent(t, root, model.AuditActionRootCooldown, model.AuditSeverityCritical, 31*time.Minute)
		_, cooling := RootCooldownRemaining(root.Id)
		assert.False(t, cooling)
	})

	t.Run("recent successful login lookup distinguishes known and unknown devices", func(t *testing.T) {
		root := createUser(t, "login-lookup-root", common.RoleRootUser)
		now := time.Now()
		require.NoError(t, model.LOG_DB.Create(&model.AuditLog{
			EventId:   common.NewRequestId(),
			UserId:    root.Id,
			ActorRole: root.Role,
			CreatedAt: now.Add(-2 * time.Hour).Unix(),
			Category:  model.AuditCategoryLogin,
			Action:    "login",
			Ip:        "198.51.100.42",
			UserAgent: "Mozilla/5.0 Chrome/120",
			Success:   true,
		}).Error)

		seen, err := model.LatestRecentUserLoginAt(root.Id, "198.51.100.42", "Mozilla/5.0 Chrome/120", now.Add(-24*time.Hour).Unix())
		require.NoError(t, err)
		assert.Greater(t, seen, int64(0))

		unseen, err := model.LatestRecentUserLoginAt(root.Id, "198.51.100.99", "Mozilla/5.0 Chrome/120", now.Add(-24*time.Hour).Unix())
		require.NoError(t, err)
		assert.Equal(t, int64(0), unseen)
	})
}

func TestSecurityAlertIntrusionSigns(t *testing.T) {
	t.Setenv(system_setting.SecurityAlertEnvWebhookURLName, "")
	setting := system_setting.SecurityAlertSetting{
		Enabled: true, WebhookURL: "https://hooks.example.com/alert",
		AlertOnAdminLogin: true, AlertOnNewIPOnly: true, AlertOnP0Operations: true, AlertOnAuthFailures: true,
		AuthFailureThreshold: 5, AuthFailureWindowMinutes: 5,
	}
	saveAndRestoreSecurityAlertSetting(t, setting)
	now := time.Unix(1700000000, 0)
	start := func() (*securityAlertEngine, func() []string) {
		engine, _, _, payloads, _ := newTestSecurityEngine(&now)
		engine.tokenNetworkLookup = func(context.Context, string, string, int64, int64) (bool, error) { return false, nil }
		return engine, func() []string {
			rules := []string{}
			for _, payload := range *payloads {
				rules = append(rules, payload.Event.Rule)
			}
			return rules
		}
	}
	loginFailed := func(account, ip string) model.AuditLog {
		return model.AuditLog{Action: "login.failed", Ip: ip, Other: model.AuditOther{Op: &model.AuditOperation{
			Action: "login.failed", Params: model.AuditFields{"attempted_username": account}}}}
	}

	t.Run("one account guessed from many addresses", func(t *testing.T) {
		engine, rules := start()
		for i := range securityLoginAccountAddresses - 1 {
			engine.handle(loginFailed("root", fmt.Sprintf("203.0.113.%d", i)))
			engine.handle(loginFailed("root", fmt.Sprintf("203.0.113.%d", i)))
		}
		assert.Empty(t, rules())
		engine.handle(loginFailed("ROOT", "203.0.113.100"))
		engine.handle(loginFailed("root", "203.0.113.101"))
		assert.Equal(t, []string{"login_distributed_account"}, rules())
	})

	t.Run("many accounts guessed from many addresses", func(t *testing.T) {
		engine, rules := start()
		for i := range securityLoginSiteAddresses + 5 {
			engine.handle(loginFailed(fmt.Sprintf("user-%d", i), fmt.Sprintf("203.0.113.%d", i)))
		}
		assert.Equal(t, []string{"login_distributed_site"}, rules())
	})

	t.Run("one IPv6 network counts once", func(t *testing.T) {
		engine, rules := start()
		for i := range 4 {
			engine.handle(loginFailed("root", fmt.Sprintf("2001:db8::%d", i+1)))
		}
		assert.Equal(t, 2, engine.observeDistinct("login|root", "other"))
		assert.Empty(t, rules())
	})

	denied := func(route string) model.AuditLog {
		return model.AuditLog{Action: "authz.denied", UserId: 10, Ip: "203.0.113.9", Method: "GET", Route: route}
	}
	t.Run("denied requests", func(t *testing.T) {
		engine, rules := start()
		for range 12 {
			for range 10 {
				engine.handle(denied("/api/log/"))
			}
			now = now.Add(time.Hour)
		}
		assert.Len(t, rules(), 1, "a script repeating one read is reported once a day")
		for _, route := range []string{"/api/option/", "/api/user/:id", "/api/dispatcher/config"} {
			engine.handle(denied(route))
		}
		assert.Len(t, rules(), 2, "trying new routes is reported at once")
		now = now.Add(24 * time.Hour)
		for range 5 {
			engine.handle(denied("/api/log/"))
		}
		assert.Len(t, rules(), 3)
	})

	t.Run("turning alerts off is always reported to the previous destination", func(t *testing.T) {
		engine, rules := start()
		engine.handle(model.AuditLog{Action: "login", Success: true})
		off := setting
		off.Enabled, off.AlertOnP0Operations, off.WebhookURL = false, false, "https://attacker.example.com"
		system_setting.SetSecurityAlertSetting(off)
		defer system_setting.SetSecurityAlertSetting(setting)
		var urls []string
		send := engine.dbWebhookSender
		engine.dbWebhookSender = func(url, secret string, payload SecurityAlertWebhookPayload) error {
			urls = append(urls, url)
			return send(url, secret, payload)
		}
		engine.handle(model.AuditLog{Action: "option.update", UserId: 1, ActorRole: common.RoleRootUser, Success: true,
			Other: model.AuditOther{Op: &model.AuditOperation{Action: "option.update", Params: model.AuditFields{"key": "security_alert.enabled"}}}})
		assert.Equal(t, []string{"security_alert_config_change"}, rules())
		assert.Equal(t, []string{setting.WebhookURL}, urls)
	})

	t.Run("root access token", func(t *testing.T) {
		engine, rules := start()
		engine.tokenNetworkLookup = func(_ context.Context, _, pattern string, _, _ int64) (bool, error) {
			return pattern == "198.51.100.%", nil
		}
		use := func(ip string, role int) {
			engine.handle(model.AuditLog{Action: "access_token.request", UserId: 1, ActorRole: role, TokenRef: "ref", Ip: ip, Success: true, CreatedAt: now.Unix()})
		}
		use("198.51.100.7", common.RoleRootUser)
		use("192.0.2.1", common.RoleAdminUser)
		assert.Empty(t, rules())
		use("203.0.113.7", common.RoleRootUser)
		use("203.0.113.8", common.RoleRootUser)
		assert.Equal(t, []string{"root_access_token_new_ip"}, rules())
	})

	t.Run("revoked access token still in use", func(t *testing.T) {
		engine, rules := start()
		for range 20 {
			engine.handle(model.AuditLog{Action: "access_token.request", UserId: 10, ActorRole: common.RoleAdminUser, TokenRef: "ref", Status: 401,
				Other: model.AuditOther{Op: &model.AuditOperation{Action: "access_token.request", Params: model.AuditFields{"failure_reason": "revoked"}}}})
			now = now.Add(time.Minute)
		}
		assert.Equal(t, []string{"access_token_rejected"}, rules())
	})

	t.Run("supplier sign-in from a new country", func(t *testing.T) {
		const windows, phone = "Mozilla/5.0 (Windows NT 10.0) Chrome/140.0", "Mozilla/5.0 (iPhone) Safari/18.7"
		for name, tc := range map[string]struct {
			ip, agent string
			firstSeen time.Duration
			want      bool
		}{
			"new country and device":      {"8.8.8.8", phone, 10 * 24 * time.Hour, true},
			"new country, known device":   {"8.8.8.8", "Mozilla/5.0 (Windows NT 10.0) Chrome/141.2", 10 * 24 * time.Hour, false},
			"known country, new device":   {"114.114.114.114", phone, 10 * 24 * time.Hour, false},
			"account opened a day ago":    {"8.8.8.8", phone, 24 * time.Hour, false},
			"address without a country":   {"10.0.0.1", phone, 10 * 24 * time.Hour, false},
			"no earlier sign-in recorded": {"8.8.8.8", phone, 0, false},
		} {
			t.Run(name, func(t *testing.T) {
				engine, rules := start()
				engine.loginOriginLookup = func(context.Context, int, int64, int64) ([]model.LoginOrigin, error) {
					if tc.firstSeen == 0 {
						return nil, nil
					}
					return []model.LoginOrigin{{Ip: "223.5.5.5", UserAgent: windows, FirstSeenAt: now.Add(-tc.firstSeen).Unix()}}, nil
				}
				engine.handle(model.AuditLog{Action: "login", Success: true, UserId: 10, ActorRole: common.RoleAdminUser, Ip: tc.ip, UserAgent: tc.agent, CreatedAt: now.Unix()})
				if tc.want {
					assert.Equal(t, []string{"supplier_login_new_country"}, rules())
				} else {
					assert.Empty(t, rules())
				}
			})
		}
	})

	t.Run("failed delivery is retried and reported by the heartbeat", func(t *testing.T) {
		engine, _ := start()
		var delays []time.Duration
		engine.retryAfter = func(delay time.Duration, retry func()) {
			delays = append(delays, delay)
			retry()
		}
		failures := 2
		var delivered []SecurityAlertWebhookPayload
		engine.dbWebhookSender = func(_, _ string, payload SecurityAlertWebhookPayload) error {
			if failures > 0 {
				failures--
				return errors.New("unreachable")
			}
			delivered = append(delivered, payload)
			return nil
		}
		keyView := model.AuditLog{Action: "channel.key_view", UserId: 1, ActorRole: common.RoleRootUser, Success: true}
		engine.handle(keyView)
		require.Len(t, delivered, 1)
		assert.Equal(t, securityAlertRetryDelays[:2], delays)

		failures = len(securityAlertRetryDelays) + 1
		now = now.Add(time.Hour)
		engine.handle(keyView)
		require.Len(t, delivered, 1)

		highRisk, undelivered, err := engine.sendHeartbeat(func(int64) (int64, error) { return 7, nil })
		require.NoError(t, err)
		assert.EqualValues(t, 7, highRisk)
		assert.EqualValues(t, 1, undelivered)
		require.Len(t, delivered, 2)
		assert.Equal(t, "heartbeat", delivered[1].Event.Rule)
		assert.NotContains(t, delivered[1].Content, "<no value>")
	})

	t.Run("webhook address stays out of errors", func(t *testing.T) {
		err := sendEnvSecurityWebhook("http://127.0.0.1:1/open-apis/bot/v2/hook/secret-hook", "", SecurityAlertWebhookPayload{})
		require.Error(t, err)
		assert.NotContains(t, err.Error(), "secret-hook")
	})

	t.Run("anonymous scans", func(t *testing.T) {
		engine, _ := start()
		var found []AnonymousProbeFinding
		for i := range securityProbeAddressRoutes * 2 {
			engine.observeAnonymousProbe("203.0.113.1", "GET", "/api/same")
			found = append(found, engine.observeAnonymousProbe("203.0.113.1", "GET", fmt.Sprintf("/api/%d", i))...)
		}
		assert.Equal(t, []AnonymousProbeFinding{{Scope: "ip", Count: securityProbeAddressRoutes}}, found)
		found = nil
		for i := range securityProbeSiteAddresses {
			found = append(found, engine.observeAnonymousProbe(fmt.Sprintf("198.51.100.%d", i), "GET", "/api/option/")...)
		}
		assert.Equal(t, []AnonymousProbeFinding{{Scope: "site", Count: securityProbeSiteAddresses}}, found)
	})
}

func TestFeishuSecurityCardContent(t *testing.T) {
	require.NoError(t, i18n.Init())
	previousAddress, previousLanguage := system_setting.ServerAddress, common.DefaultLanguage
	common.DefaultLanguage = ""
	system_setting.ServerAddress = "https://hub.example.com/"
	t.Cleanup(func() { system_setting.ServerAddress, common.DefaultLanguage = previousAddress, previousLanguage })
	const feishu, lark = "https://open.feishu.cn/open-apis/bot/v2/hook/x", "https://open.larksuite.com/open-apis/bot/v2/hook/x"
	keyView := SecurityAlertEvent{
		Rule: "secret_disclosure", Severity: SecuritySeverityCritical, Action: "channel.key_view", Username: "root", ActorRole: common.RoleRootUser,
		AuthMethod: "access_token", IP: "8.8.8.8", Method: "POST", Route: "/api/channel/:id/key", Success: true, Params: map[string]any{"name": "azure-01", "id": 7},
	}
	for name, tc := range map[string]struct {
		url      string
		event    SecurityAlertEvent
		title    string
		contains []string
		excludes []string
	}{
		"operation in Chinese": {feishu, keyView, "🔴 [严重] 查看渠道密钥",
			[]string{"root (超级管理员)", "2023-11-15 06:13:20 (UTC+8)", "8.8.8.8 (美国)", "azure-01 (ID 7)", "✅ 成功", "访问令牌", "处理建议", "https://hub.example.com/usage-logs/audit"}, nil},
		"operation for Lark": {lark, keyView, "🔴 [Critical] Viewed a channel key", []string{"8.8.8.8 (United States)", "What to do"}, nil},
		"unknown action keeps its summary": {feishu, SecurityAlertEvent{Rule: "x", Severity: SecuritySeverityHigh, Action: "new.action", Summary: "Did something", Success: true},
			"🟠 [高危] new.action", []string{"Did something"}, nil},
		"attempted name cannot mention the chat": {feishu, SecurityAlertEvent{Rule: "failure_burst", Severity: SecuritySeverityHigh, Action: "login.failed", Count: 5, WindowMin: 5,
			Params: map[string]any{"attempted_username": "<at id=all></at>**x**"}}, "🟠 [高危] 登录失败：5 分钟 5 次", []string{"&#60;at id=all&#62;", "❌ 失败"}, []string{"<at", "**x**"}},
		"site scan": {feishu, SecurityAlertEvent{Rule: "anonymous_probe", Severity: SecuritySeverityHigh, Action: model.AuditActionAnonymousProbe,
			Params: map[string]any{"scope": "site", "count": 30, "window_minutes": 60}}, "🟠 [高危] 30 个 IP 未登录扫描接口", []string{"60 分钟 30 个 IP", "🛡️ 已拒绝"}, nil},
		"heartbeat": {feishu, SecurityAlertEvent{Rule: "heartbeat", Severity: SecuritySeverityInfo, Count: 7, Params: map[string]any{"undelivered": int64(2)}},
			"✅ 安全告警运行正常", []string{"24 小时高危事件**\n7", "未送达告警**\n2"}, []string{"处理建议"}},
	} {
		t.Run(name, func(t *testing.T) {
			card := buildFeishuSecurityCard(tc.url, SecurityAlertWebhookPayload{Timestamp: 1700000000, Event: tc.event})
			assert.Equal(t, tc.title, card["header"].(map[string]any)["title"].(map[string]any)["content"])
			body := fmt.Sprint(card["elements"])
			for _, want := range tc.contains {
				assert.Contains(t, body, want)
			}
			for _, unwanted := range append(tc.excludes, "<no value>", "<nil>", "****") {
				assert.NotContains(t, body, unwanted)
			}
		})
	}
}
