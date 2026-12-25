package service

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"golang.org/x/text/language"
	"golang.org/x/text/language/display"
)

// securityCardMessages is the prefix of every text on a Feishu / Lark card.
const securityCardMessages = "security.card."

// securityCardTimeZone is fixed so that card times do not depend on the server.
var securityCardTimeZone = time.FixedZone("UTC+8", 8*60*60)

// feishuMarkdownEscaper neutralizes markup in values an attacker controls, such
// as an attempted username that would mention everyone in the chat.
var feishuMarkdownEscaper = strings.NewReplacer(
	"&", "&#38;", "<", "&#60;", ">", "&#62;", "*", "&#42;", "_", "&#95;",
	"~", "&#126;", "`", "&#96;", "[", "&#91;", "]", "&#93;", "\n", " ", "\r", " ",
)

// securityCardLanguage is the language of a card. Feishu serves mainland China,
// so its cards are Chinese unless DEFAULT_LANGUAGE states otherwise.
func securityCardLanguage(webhookURL string) string {
	if common.DefaultLanguage == "" {
		if parsed, err := url.Parse(strings.TrimSpace(webhookURL)); err == nil && strings.HasSuffix(parsed.Hostname(), ".feishu.cn") {
			return i18n.LangZhCN
		}
		return i18n.LangEn
	}
	return i18n.ParseAcceptLanguage(common.DefaultLanguage)
}

// securityCardText translates a card text and returns "" when there is none.
func securityCardText(lang, key string, args map[string]any) string {
	id := securityCardMessages + key
	if text := i18n.Translate(lang, id, args); text != id {
		return text
	}
	return ""
}

// buildFeishuSecurityCard lays an alert out for a phone screen: what happened
// in the title, then who, where and when, then what to do about it.
func buildFeishuSecurityCard(webhookURL string, payload SecurityAlertWebhookPayload) map[string]any {
	event := payload.Event
	lang := securityCardLanguage(webhookURL)
	args := map[string]any{
		"Actor":  securityAlertActor(event),
		"Count":  event.Count,
		"Window": event.WindowMin,
	}
	siteScan := false
	if event.Rule == "anonymous_probe" {
		args["Count"], args["Window"] = event.Params["count"], event.Params["window_minutes"]
		siteScan = model.AuditParamString(event.Params["scope"]) == "site"
	}

	label := securityCardText(lang, "action."+event.Action, args)
	if operation := securityCardText(lang, "operation."+model.AuditParamString(event.Params["action"]), args); label != "" && operation != "" {
		label += " · " + operation
	}
	translated := label != ""
	if !translated {
		label = event.Action
	}
	args["Label"] = label
	titleKey := "title." + event.Rule
	if siteScan {
		titleKey += "_site"
	}
	title := securityCardText(lang, titleKey, args)
	if title == "" {
		title = label
	}
	icon := map[string]string{
		SecuritySeverityCritical: "🔴", SecuritySeverityHigh: "🟠", SecuritySeverityMedium: "🟡",
	}[event.Severity]
	switch {
	case icon != "":
		title = fmt.Sprintf("%s [%s] %s", icon, securityCardText(lang, "severity."+event.Severity, nil), title)
	case event.Rule == "heartbeat":
		title = "✅ " + title
	default:
		title = "🔔 " + title
	}

	var fields []any
	addField := func(name, value string, short bool) {
		if value == "" {
			return
		}
		fields = append(fields, map[string]any{
			"is_short": short,
			"text": map[string]any{
				"tag":     "lark_md",
				"content": "**" + securityCardText(lang, "field."+name, nil) + "**\n" + feishuMarkdownEscaper.Replace(value),
			},
		})
	}
	occurredAt := time.Unix(payload.Timestamp, 0).In(securityCardTimeZone).Format("2006-01-02 15:04:05 (MST)")
	advice := ""
	switch event.Rule {
	case "heartbeat":
		addField("high_risk", strconv.Itoa(event.Count), true)
		addField("undelivered", fmt.Sprint(event.Params["undelivered"]), true)
		addField("time", occurredAt, true)
	default:
		if !siteScan {
			role := securityCardText(lang, "role."+securityRoleLabel(event.ActorRole), nil)
			actor := securityAlertActor(event)
			if actor == "anonymous" {
				actor = role
			} else if event.ActorRole > 0 {
				actor += " (" + role + ")"
			}
			addField("actor", actor, true)
		}
		address := event.IP
		if country := securityCountry(event.IP); country != "" {
			address += " (" + display.Regions(language.Make(lang)).Name(language.MustParseRegion(country)) + ")"
		}
		addField("ip", address, true)
		addField("target", securityCardTarget(event), true)
		if countKey := securityCardCountKey(event.Rule, siteScan); countKey != "" {
			addField("count", securityCardText(lang, countKey, args), true)
		}
		addField("time", occurredAt, true)
		if event.Rule != "test" {
			addField("result", securityCardText(lang, "result."+securityCardResult(event), nil), true)
			addField("auth", securityCardText(lang, "auth."+event.AuthMethod, nil), true)
			if event.Route != "" {
				addField("route", event.Method+" "+event.Route, false)
			}
			if !translated && event.Rule != "root_access_token_new_ip" && event.Rule != "access_token_rejected" && event.Action != "login" && event.Rule != "anonymous_probe" {
				addField("detail", event.Summary, false)
			}
			advice = securityCardText(lang, "advice."+securityCardAdvice(event.Rule), nil)
		}
	}

	elements := []any{map[string]any{"tag": "div", "fields": fields}}
	if text := securityCardText(lang, "text."+event.Rule, map[string]any{"Actor": feishuMarkdownEscaper.Replace(securityAlertActor(event))}); text != "" {
		elements = append(elements, map[string]any{"tag": "markdown", "content": text})
	}
	if advice != "" {
		elements = append(elements, map[string]any{"tag": "hr"}, map[string]any{
			"tag": "markdown", "content": "💡 **" + securityCardText(lang, "text.advice", nil) + "**\n" + advice,
		})
	}
	if server, err := url.Parse(system_setting.ServerAddress); err == nil && server.Scheme == "https" && server.Host != "" {
		elements = append(elements, map[string]any{
			"tag": "action",
			"actions": []any{map[string]any{
				"tag":  "button",
				"type": "primary",
				"text": map[string]any{"tag": "plain_text", "content": securityCardText(lang, "text.view_audit", nil)},
				"url":  strings.TrimRight(system_setting.ServerAddress, "/") + "/usage-logs/audit",
			}},
		})
	}
	footer := []string{common.SystemName}
	if event.Node != "" {
		footer = append(footer, securityCardText(lang, "text.node", nil)+" "+event.Node)
	}
	if event.EventID != "" {
		footer = append(footer, securityCardText(lang, "text.event", nil)+" "+event.EventID)
	}
	elements = append(elements, map[string]any{
		"tag":      "note",
		"elements": []any{map[string]any{"tag": "plain_text", "content": strings.Join(footer, " · ")}},
	})

	return map[string]any{
		"config": map[string]any{"wide_screen_mode": true},
		"header": map[string]any{
			"template": feishuCardHeaderTemplate(event),
			"title":    map[string]any{"tag": "plain_text", "content": title},
		},
		"elements": elements,
	}
}

func feishuCardHeaderTemplate(event SecurityAlertEvent) string {
	switch event.Severity {
	case SecuritySeverityCritical:
		return "red"
	case SecuritySeverityHigh:
		return "orange"
	case SecuritySeverityMedium:
		return "yellow"
	}
	if event.Rule == "heartbeat" {
		return "green"
	}
	return "blue"
}

// securityCardTarget names what the operation changed, such as a user, a
// channel or a setting.
func securityCardTarget(event SecurityAlertEvent) string {
	for _, key := range []string{"username", "name", "key"} {
		name := model.AuditParamString(event.Params[key])
		if name == "" {
			continue
		}
		if id := event.Params["id"]; id != nil {
			return fmt.Sprintf("%s (ID %v)", name, id)
		}
		return name
	}
	if id := event.Params["id"]; id != nil {
		return fmt.Sprintf("ID %v", id)
	}
	return ""
}

func securityCardCountKey(rule string, siteScan bool) string {
	switch rule {
	case "failure_burst", "access_token_rejected":
		return "count.times"
	case "login_distributed_account", "login_distributed_site":
		return "count.ips"
	case "anonymous_probe":
		if siteScan {
			return "count.ips"
		}
		return "count.routes"
	}
	return ""
}

func securityCardResult(event SecurityAlertEvent) string {
	switch {
	case event.Success:
		return "success"
	case event.Status == http.StatusUnauthorized, event.Status == http.StatusForbidden, event.Rule == "anonymous_probe":
		return "blocked"
	default:
		return "failed"
	}
}

func securityCardAdvice(rule string) string {
	switch rule {
	case "login_distributed_account", "login_distributed_site":
		return "login_guess"
	case "admin_login", "admin_login_new_ip", "root_access_token_new_ip", "admin_password_change":
		return "root_access"
	case "failure_burst", "anonymous_probe", "access_token_rejected", "supplier_login_new_country":
		return rule
	default:
		return "default"
	}
}
