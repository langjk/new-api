package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/netip"
	"regexp"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/bytedance/gopkg/util/gopool"
	"github.com/phuslu/iploc"
)

// Early signs of an intrusion that no single request or address reveals.
// Production traffic sets the thresholds: before them, the busiest ordinary
// hour had 11 addresses failing to sign in, 4 for one account, and 24
// addresses with rejected anonymous API requests. They are constants so that a
// compromised root cannot relax them from the console.
const (
	securityDistinctWindow           = time.Hour
	securityLoginSiteAddresses       = 20
	securityLoginAccountAddresses    = 5
	securityProbeSiteAddresses       = 30
	securityProbeAddressRoutes       = 12
	securityMaxTrackedDistinctKeys   = 8192
	securityMaxDistinctMembers       = 512
	securityDeniedProbeRoutes        = 3
	securityDeniedReadQuiet          = 24 * time.Hour
	securityLoginBurstQuiet          = time.Hour
	securityRejectedTokenQuiet       = 24 * time.Hour
	securityOriginRetention          = 30 * 24 * time.Hour
	securityOriginLookupTimeout      = time.Minute
	securitySupplierLearningDuration = 3 * 24 * time.Hour

	securitySiteKeyPrefix = "site|"
)

var userAgentVersionPattern = regexp.MustCompile(`[0-9][0-9._]*`)

// securityDeniedActor tracks the routes one account or address was refused.
type securityDeniedActor struct {
	timestamps  []time.Time
	routes      map[string]time.Time // route -> last denial
	quietUntil  map[string]time.Time // route -> already reported until
	lastAlertAt time.Time
	lastProbeAt time.Time
}

// securityNetwork groups the addresses one client can use: the given IPv4
// prefix, or the /64 of an IPv6 address.
func securityNetwork(ip string, ipv4Bits int) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	addr = addr.Unmap().WithZone("")
	bits := 64
	if addr.Is4() {
		bits = ipv4Bits
	}
	prefix, err := addr.Prefix(bits)
	if err != nil {
		return ip
	}
	return prefix.String()
}

// observeDistinct records member under key and returns how many different
// members the key had within securityDistinctWindow.
func (e *securityAlertEngine) observeDistinct(key, member string) int {
	now := e.nowFunc()
	cutoff := now.Add(-securityDistinctWindow)
	e.mu.Lock()
	defer e.mu.Unlock()

	members := e.distinct[key]
	if members == nil {
		if len(e.distinct) >= securityMaxTrackedDistinctKeys {
			// Site-wide counters survive a flood of made-up accounts or addresses.
			for k := range e.distinct {
				if !strings.HasPrefix(k, securitySiteKeyPrefix) {
					delete(e.distinct, k)
				}
			}
		}
		members = make(map[string]time.Time)
		e.distinct[key] = members
	}
	for m, seenAt := range members {
		if seenAt.Before(cutoff) {
			delete(members, m)
		}
	}
	if _, seen := members[member]; seen || len(members) < securityMaxDistinctMembers {
		members[member] = now
	}
	return len(members)
}

// claimAlert reports whether key may alert now, and keeps it quiet for quiet.
func (e *securityAlertEngine) claimAlert(key string, quiet time.Duration) bool {
	now := e.nowFunc()
	e.mu.Lock()
	defer e.mu.Unlock()
	if until, ok := e.quietUntil[key]; ok && now.Before(until) {
		return false
	}
	if len(e.quietUntil) >= securityMaxTrackedCooldownKeys {
		for k, until := range e.quietUntil {
			if !now.Before(until) {
				delete(e.quietUntil, k)
			}
		}
		if len(e.quietUntil) >= securityMaxTrackedCooldownKeys {
			clear(e.quietUntil)
		}
	}
	e.quietUntil[key] = now.Add(quiet)
	return true
}

// checkDistributedLogin detects password guessing spread over many addresses,
// each of which stays below the per-address threshold.
func (e *securityAlertEngine) checkDistributedLogin(ip, account string) (securityAlertDecision, bool) {
	network := securityNetwork(ip, 32)
	decision := securityAlertDecision{
		severity:  SecuritySeverityHigh,
		windowMin: int(securityDistinctWindow / time.Minute),
		notify:    true,
	}
	siteCount := e.observeDistinct(securitySiteKeyPrefix+"login", network)
	accountCount := 0
	account = strings.ToLower(strings.TrimSpace(account))
	if account != "" {
		accountCount = e.observeDistinct("login|"+account, network)
	}
	if accountCount >= securityLoginAccountAddresses && e.claimAlert("login|"+account, securityDistinctWindow) {
		decision.rule, decision.count = "login_distributed_account", accountCount
		return decision, true
	}
	if siteCount >= securityLoginSiteAddresses && e.claimAlert(securitySiteKeyPrefix+"login", securityDistinctWindow) {
		decision.rule, decision.count = "login_distributed_site", siteCount
		return decision, true
	}
	return securityAlertDecision{}, false
}

// checkDeniedRequests decides whether refused requests of one actor are worth
// an alert. A script repeating the same read is reported once a day; trying
// several routes that were not reported yet is reported at once.
func (e *securityAlertEngine) checkDeniedRequests(actor, method, route string, threshold int, window time.Duration) (int, bool) {
	now := e.nowFunc()
	cutoff := now.Add(-window)
	e.mu.Lock()
	defer e.mu.Unlock()

	state := e.denied[actor]
	if state == nil {
		if len(e.denied) >= securityMaxTrackedFailureKeys {
			clear(e.denied)
		}
		state = &securityDeniedActor{routes: map[string]time.Time{}, quietUntil: map[string]time.Time{}}
		e.denied[actor] = state
	}
	kept := state.timestamps[:0]
	for _, ts := range state.timestamps {
		if !ts.Before(cutoff) {
			kept = append(kept, ts)
		}
	}
	state.timestamps = append(kept, now)
	state.routes[method+" "+route] = now

	unreported := 0
	for key, seenAt := range state.routes {
		if seenAt.Before(cutoff) {
			delete(state.routes, key)
		} else if !now.Before(state.quietUntil[key]) {
			unreported++
		}
	}
	count := len(state.timestamps)
	probing := unreported >= securityDeniedProbeRoutes && now.Sub(state.lastProbeAt) >= window
	repeated := unreported > 0 && count >= threshold && now.Sub(state.lastAlertAt) >= window
	if !probing && !repeated {
		return count, false
	}
	state.lastAlertAt = now
	if probing {
		state.lastProbeAt = now
	}
	for key := range state.routes {
		quiet := window
		if strings.HasPrefix(key, http.MethodGet+" ") || strings.HasPrefix(key, http.MethodHead+" ") {
			quiet = securityDeniedReadQuiet
		}
		state.quietUntil[key] = now.Add(quiet)
	}
	return count, true
}

// checkOrigin reports root access tokens used from a new network and supplier
// sign-ins from a new country on a new device. Both read the audit history, so
// they run after the request instead of delaying it.
func (e *securityAlertEngine) checkOrigin(entry model.AuditLog, action string, event SecurityAlertEvent, cfg system_setting.SecurityAlertSetting) {
	if !cfg.AlertOnAdminLogin || !hasSecurityAlertDestination(cfg) {
		return
	}
	var check func() (string, map[string]any, bool)
	switch {
	case action == "access_token.request" && entry.ActorRole >= common.RoleRootUser && entry.TokenRef != "":
		if !e.markOriginSeen(entry.TokenRef + "|" + securityNetwork(entry.Ip, 24)) {
			return
		}
		check = func() (string, map[string]any, bool) {
			return "root_access_token_new_ip", nil, e.isNewTokenNetwork(entry)
		}
	case action == "login" && entry.Success && entry.ActorRole == common.RoleAdminUser:
		check = func() (string, map[string]any, bool) {
			country, isNew := e.isNewSupplierCountry(entry)
			return "supplier_login_new_country", map[string]any{"country": country}, isNew
		}
	default:
		return
	}
	run := func() {
		rule, params, alert := check()
		if !alert {
			return
		}
		event.Rule, event.Severity = rule, SecuritySeverityHigh
		if params != nil {
			event.Params = params
		}
		e.dispatch(event, cfg)
	}
	if e.syncDelivery {
		run()
		return
	}
	gopool.Go(run)
}

// markOriginSeen reports whether key was unknown to this process.
func (e *securityAlertEngine) markOriginSeen(key string) bool {
	now := e.nowFunc()
	e.mu.Lock()
	defer e.mu.Unlock()
	seenAt, known := e.knownOrigins[key]
	if !known && len(e.knownOrigins) >= securityMaxTrackedLoginEntries {
		clear(e.knownOrigins)
	}
	e.knownOrigins[key] = now
	return !known || now.Sub(seenAt) > securityOriginRetention
}

func (e *securityAlertEngine) isNewTokenNetwork(entry model.AuditLog) bool {
	pattern := entry.Ip
	if addr, err := netip.ParseAddr(entry.Ip); err == nil && addr.Unmap().Is4() {
		ip := addr.Unmap().String()
		pattern = ip[:strings.LastIndex(ip, ".")+1] + "%"
	}
	ctx, cancel := context.WithTimeout(context.Background(), securityOriginLookupTimeout)
	defer cancel()
	used, err := e.tokenNetworkLookup(ctx, entry.TokenRef, pattern, entry.CreatedAt-int64(securityOriginRetention/time.Second), entry.CreatedAt)
	if err != nil {
		// An unverifiable root credential use is reported rather than ignored.
		common.SysError(common.LogText("security alert: failed to look up access token history: %s", err.Error()))
		return true
	}
	return !used
}

func (e *securityAlertEngine) isNewSupplierCountry(entry model.AuditLog) (string, bool) {
	country := securityCountry(entry.Ip)
	if country == "" {
		return "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), securityOriginLookupTimeout)
	defer cancel()
	origins, err := e.loginOriginLookup(ctx, entry.UserId, entry.CreatedAt-int64(securityOriginRetention/time.Second), entry.CreatedAt)
	if err != nil {
		common.SysError(common.LogText("security alert: failed to look up sign-in history: %s", err.Error()))
		return country, false
	}
	device := userAgentVersionPattern.ReplaceAllString(entry.UserAgent, "#")
	learned := false
	for _, origin := range origins {
		if securityCountry(origin.Ip) == country || userAgentVersionPattern.ReplaceAllString(origin.UserAgent, "#") == device {
			return country, false
		}
		learned = learned || origin.FirstSeenAt <= entry.CreatedAt-int64(securitySupplierLearningDuration/time.Second)
	}
	return country, learned
}

// securityCountry returns the ISO country of a public address, or "".
func securityCountry(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return ""
	}
	country := iploc.IPCountry(addr.Unmap().WithZone(""))
	if country == "ZZ" {
		return ""
	}
	return country
}

// AnonymousProbeFinding summarizes rejected anonymous API requests that
// together look like a scan.
type AnonymousProbeFinding struct {
	Scope string // "ip": one address, many routes; "site": many addresses
	Count int
}

// ObserveAnonymousProbe counts one rejected anonymous API request and returns
// the scans it completes. Individual requests are only counted, never stored.
func ObserveAnonymousProbe(ip, method, path string) []AnonymousProbeFinding {
	return defaultSecurityAlertEngine.observeAnonymousProbe(ip, method, path)
}

func (e *securityAlertEngine) observeAnonymousProbe(ip, method, path string) []AnonymousProbeFinding {
	network := securityNetwork(ip, 32)
	digest := sha256.Sum256([]byte(method + " " + path))
	var findings []AnonymousProbeFinding
	routes := e.observeDistinct("probe|"+network, hex.EncodeToString(digest[:8]))
	if routes >= securityProbeAddressRoutes && e.claimAlert("probe|"+network, securityDistinctWindow) {
		findings = append(findings, AnonymousProbeFinding{Scope: "ip", Count: routes})
	}
	addresses := e.observeDistinct(securitySiteKeyPrefix+"probe", network)
	if addresses >= securityProbeSiteAddresses && e.claimAlert(securitySiteKeyPrefix+"probe", securityDistinctWindow) {
		findings = append(findings, AnonymousProbeFinding{Scope: "site", Count: addresses})
	}
	return findings
}

// AnonymousProbeWindowMinutes is the window ObserveAnonymousProbe counts over.
func AnonymousProbeWindowMinutes() int { return int(securityDistinctWindow / time.Minute) }

func hasSecurityAlertDestination(cfg system_setting.SecurityAlertSetting) bool {
	return cfg.Enabled || system_setting.IsEnvSecurityAlertWebhookConfigured()
}

// SecurityAlertHeartbeatEnabled reports whether a webhook can receive the
// daily confirmation that alerting works.
func SecurityAlertHeartbeatEnabled() bool {
	cfg := system_setting.GetSecurityAlertSetting()
	return system_setting.IsEnvSecurityAlertWebhookConfigured() || (cfg.Enabled && cfg.WebhookURL != "")
}

// SendSecurityAlertHeartbeat sends the daily confirmation to the webhooks, so
// that a silent channel is noticed. It returns the reported numbers.
func SendSecurityAlertHeartbeat() (highRiskEvents, undelivered int64, err error) {
	return defaultSecurityAlertEngine.sendHeartbeat(model.CountHighRiskAuditEvents)
}

func (e *securityAlertEngine) sendHeartbeat(countHighRisk func(since int64) (int64, error)) (int64, int64, error) {
	now := e.nowFunc()
	highRisk, err := countHighRisk(now.Add(-24 * time.Hour).Unix())
	if err != nil {
		return 0, 0, err
	}
	undelivered := e.undelivered.Swap(0)
	cfg := system_setting.GetSecurityAlertSetting()
	cfg.NotifyAdmins = false
	envURL, envSecret := system_setting.EnvSecurityAlertWebhook()
	e.deliver(securityAlertTask{
		event: SecurityAlertEvent{
			EventID:   common.NewRequestId(),
			Timestamp: now.Unix(),
			Node:      common.NodeName,
			Rule:      "heartbeat",
			Severity:  SecuritySeverityInfo,
			Category:  model.AuditCategorySecurity,
			Action:    "security_alert.heartbeat",
			Success:   true,
			Count:     int(highRisk),
			Params:    map[string]any{"undelivered": undelivered},
		},
		cfg:              cfg,
		envWebhookURL:    envURL,
		envWebhookSecret: envSecret,
	})
	return highRisk, undelivered, nil
}
