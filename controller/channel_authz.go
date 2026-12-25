package controller

import (
	"context"
	"fmt"
	"maps"
	"net"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
)

// callerHasAccessTokenScope reports whether the request may exercise scope.
// Browser sessions and legacy full-access tokens pass; scoped personal access
// tokens must explicitly carry scope.
func callerHasAccessTokenScope(c *gin.Context, scope string) bool {
	if !c.GetBool("use_access_token") || c.GetBool("access_token_legacy") {
		return true
	}
	return service.AccessTokenScopeGranted(c.GetStringSlice("access_token_scopes"), scope)
}

// callerCan verifies both the caller's live Casbin/role permission and, when
// authenticated with a scoped personal access token, the corresponding PAT scope.
func callerCan(c *gin.Context, permission authz.Permission) bool {
	if !authz.Can(c.GetInt("id"), c.GetInt("role"), permission) {
		return false
	}
	return callerHasAccessTokenScope(c, service.AccessTokenScopeOf(permission))
}

// outboundRequestContext returns the request context, attaching dial-time SSRF
// enforcement whenever the caller is a non-root administrator.
func outboundRequestContext(c *gin.Context) context.Context {
	ctx := context.Background()
	if c != nil && c.Request != nil {
		ctx = c.Request.Context()
	}
	if c != nil && c.GetInt("role") < common.RoleRootUser {
		return service.WithEnforceSSRFOnDial(ctx)
	}
	return ctx
}

// callerOwnsChannels enforces channel ownership for edits: root may act on
// every channel, other admins only on channels whose creator_id is their own
// id. It writes the error response and returns false when access is denied;
// channels owned by someone else are reported as missing so their existence
// is not revealed.
func callerOwnsChannels(c *gin.Context, ids ...int) bool {
	return authorizeChannelOwnership(c, false, ids)
}

// callerSupervisesChannels is callerOwnsChannels widened to the channels of
// the caller's sub-accounts. A top-level supplier may read, test, fetch
// upstream models, enable/disable, and update the model list of those
// channels, so only those routes use it.
func callerSupervisesChannels(c *gin.Context, ids ...int) bool {
	return authorizeChannelOwnership(c, true, ids)
}

func authorizeChannelOwnership(c *gin.Context, includeSubAccounts bool, ids []int) bool {
	if c.GetInt("role") >= common.RoleRootUser {
		return true
	}
	ids = slices.Compact(slices.Sorted(slices.Values(ids)))
	if len(ids) == 0 {
		return true
	}
	var owned int64
	query := model.DB.Model(&model.Channel{}).Where("id IN ?", ids)
	err := model.WhereChannelOwnedBy(query, c.GetInt("id"), includeSubAccounts).Count(&owned).Error
	if err != nil {
		common.ApiError(c, err)
		return false
	}
	if int(owned) != len(ids) {
		// The caller sees "does not exist", but the attempt is a security
		// event: repeated probes of other suppliers' channel IDs feed the
		// authz.denied burst alert.
		params := map[string]any{
			"reason":        "channel_not_owned",
			"method":        c.Request.Method,
			"route":         c.FullPath(),
			"requested_ids": ids[:min(len(ids), 100)],
		}
		if len(ids) > 100 {
			params["requested_ids_truncated"] = true
		}
		recordSecurityFailureAudit(c, c.GetInt("id"), c.GetInt("role"), c.GetString("username"), model.AuditCategorySecurity, "authz.denied", 0, params)
		common.ApiErrorT(c, "Channel does not exist")
		return false
	}
	return true
}

// ChannelOwnerGuard applies callerOwnsChannels to routes addressing a single
// channel through the :id path parameter.
func ChannelOwnerGuard(c *gin.Context) {
	guardChannelRoute(c, false)
}

// ChannelSupervisorGuard applies callerSupervisesChannels to the :id routes a
// top-level supplier may use on its sub-accounts' channels.
func ChannelSupervisorGuard(c *gin.Context) {
	guardChannelRoute(c, true)
}

func guardChannelRoute(c *gin.Context, includeSubAccounts bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		c.Abort()
		return
	}
	if !authorizeChannelOwnership(c, includeSubAccounts, []int{id}) {
		c.Abort()
		return
	}
	c.Next()
}

// channelTransferredFromSubAccount reports whether a channel was originally
// created by a sub-account and later transferred to its parent supplier.
func channelTransferredFromSubAccount(channel *model.Channel) bool {
	if channel == nil || channel.OtherInfo == "" {
		return false
	}
	transferred, _ := channel.GetOtherInfo()["transferred_from_sub_account"].(bool)
	return transferred
}

// isRedactedSubAccountChannelForCaller reports whether credential-bearing
// fields and diagnostic errors on channel must be redacted for caller c: any
// non-root caller acting on a live or transferred sub-account channel.
func isRedactedSubAccountChannelForCaller(c *gin.Context, channel *model.Channel) bool {
	if channel == nil || c == nil || c.GetInt("role") >= common.RoleRootUser {
		return false
	}
	return channel.CreatorId != c.GetInt("id") || channelTransferredFromSubAccount(channel)
}

// redactSubAccountChannel hides fields that may embed upstream credentials
// (proxy URLs in setting, auth headers, override bodies, and plugin/custom
// route configs in settings) when a non-root caller reads a channel created by
// one of its sub-accounts, including after sub-account deletion transfers
// creator_id to the parent supplier.
func redactSubAccountChannel(c *gin.Context, channel *model.Channel) {
	if !isRedactedSubAccountChannelForCaller(c, channel) {
		return
	}
	channel.Setting = nil
	channel.ParamOverride = nil
	channel.HeaderOverride = nil
	if strings.TrimSpace(channel.OtherSettings) != "" {
		var parsed dto.ChannelOtherSettings
		if err := common.UnmarshalJsonStr(channel.OtherSettings, &parsed); err != nil {
			channel.OtherSettings = ""
			return
		}
		if parsed.AdvancedCustom != nil || len(parsed.PluginConfig) > 0 {
			parsed.AdvancedCustom = nil
			parsed.PluginConfig = nil
			channel.SetOtherSettings(parsed)
		}
	}
}

var knownChannelOtherSettingsKeys = func() map[string]struct{} {
	t := reflect.TypeFor[dto.ChannelOtherSettings]()
	keys := make(map[string]struct{}, t.NumField())
	for i := range t.NumField() {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		if name != "" && name != "-" {
			keys[name] = struct{}{}
		}
	}
	return keys
}()

// channelOtherSettingsHasSensitiveChange reports whether settings differs from
// origin in any field other than rpm_limit (including unknown JSON keys).
func channelOtherSettingsHasSensitiveChange(nextRaw, originRaw string) bool {
	if nextRaw == originRaw {
		return false
	}
	parse := func(raw string) (dto.ChannelOtherSettings, map[string]any, bool) {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return dto.ChannelOtherSettings{}, map[string]any{}, true
		}
		var obj map[string]any
		if err := common.UnmarshalJsonStr(trimmed, &obj); err != nil || obj == nil {
			return dto.ChannelOtherSettings{}, nil, false
		}
		var parsed dto.ChannelOtherSettings
		if err := common.UnmarshalJsonStr(trimmed, &parsed); err != nil {
			return dto.ChannelOtherSettings{}, nil, false
		}
		unknowns := make(map[string]any)
		for k, v := range obj {
			if _, known := knownChannelOtherSettingsKeys[k]; known {
				continue
			}
			unknowns[k] = v
		}
		parsed.RPMLimit = 0
		return parsed, unknowns, true
	}
	nextParsed, nextUnknown, okNext := parse(nextRaw)
	originParsed, originUnknown, okOrigin := parse(originRaw)
	if !okNext || !okOrigin {
		return true
	}
	return !reflect.DeepEqual(nextParsed, originParsed) || !reflect.DeepEqual(nextUnknown, originUnknown)
}

func channelHasSensitiveChanges(channel *PatchChannel, origin *model.Channel, requestData map[string]any) bool {
	if _, ok := requestData["type"]; ok && channel.Type != origin.Type {
		return true
	}
	if _, ok := requestData["key"]; ok && channel.Key != "" && channel.Key != origin.Key {
		return true
	}
	if _, ok := requestData["base_url"]; ok && !equalStringPtr(channel.BaseURL, origin.BaseURL) {
		return true
	}
	if _, ok := requestData["openai_organization"]; ok && !equalStringPtr(channel.OpenAIOrganization, origin.OpenAIOrganization) {
		return true
	}
	if _, ok := requestData["header_override"]; ok && !equalStringPtr(channel.HeaderOverride, origin.HeaderOverride) {
		return true
	}
	if _, ok := requestData["param_override"]; ok && !equalStringPtr(channel.ParamOverride, origin.ParamOverride) {
		return true
	}
	if _, ok := requestData["setting"]; ok && !equalStringPtr(channel.Setting, origin.Setting) {
		return true
	}
	if _, ok := requestData["other"]; ok && channel.Other != origin.Other {
		return true
	}
	if _, ok := requestData["settings"]; ok && channelOtherSettingsHasSensitiveChange(channel.OtherSettings, origin.OtherSettings) {
		return true
	}
	if _, ok := requestData["key_mode"]; ok && channel.KeyMode != nil {
		return true
	}
	// Fail closed: any field present in the request that is neither a known
	// sensitive field (gated above) nor an explicitly classified non-sensitive
	// field must be treated as sensitive. This keeps a newly added channel field
	// from silently becoming editable by ChannelWrite-only admins until it is
	// consciously classified in channelNonSensitiveFields.
	for field := range requestData {
		if _, ok := channelSensitiveFields[field]; ok {
			continue
		}
		if _, ok := channelNonSensitiveFields[field]; ok {
			continue
		}
		if _, ok := channelOperationalFields[field]; ok {
			continue
		}
		if _, ok := channelReadOnlyFields[field]; ok {
			continue
		}
		return true
	}
	return false
}

// channelSensitiveFields lists the channel fields whose modification requires
// ChannelSensitiveWrite. They are each checked individually in
// channelHasSensitiveChanges with a precise old-vs-new comparison; this set is
// used to exclude them from the fail-closed scan for unknown fields.
var channelSensitiveFields = map[string]struct{}{
	"type":                {},
	"key":                 {},
	"base_url":            {},
	"openai_organization": {},
	"header_override":     {},
	"param_override":      {},
	"setting":             {},
	"other":               {},
	"settings":            {},
	"key_mode":            {},
}

// channelOperationalFields lists fields managed by operation endpoints instead
// of the general channel edit endpoint.
var channelOperationalFields = map[string]struct{}{
	"status": {},
}

// channelReadOnlyFields lists server-managed/accounting fields that the general
// channel edit endpoint must ignore even if a client sends them.
var channelReadOnlyFields = map[string]struct{}{
	"created_time":            {},
	"test_time":               {},
	"response_time":           {},
	"balance":                 {},
	"balance_updated_time":    {},
	"used_quota":              {},
	"balance_detail":          {},
	"other_info":              {}, // server-managed status_reason, status_time, and balance_detail
	"dispatch_info":           {}, // written by the external dispatcher, never by client
	"last_sync_time":          {}, // written by dispatcher usage sync, never by client
	"azure_meta":              {}, // written by manual channel tests, never by client
	"openai_meta":             {}, // written by OpenAI probes and manual channel tests, never by client
	"creator_id":              {}, // set at creation time, immutable
	"creator_username":        {}, // computed from the uploader's user record
	"creator_parent_username": {}, // computed from the uploader's parent supplier record
	"key_duplicate":           {}, // computed for responses, never persisted
	"key_duplicate_ids":       {}, // visible matching IDs, computed for responses
	"key_duplicates":          {}, // visible matching channels and owners, computed for responses
}

// channelAuditValueFields are the editable channel fields that hold no
// credentials, so an update audit keeps their values before and after.
// Keys, base URLs, overrides and settings are only named as changed.
var channelAuditValueFields = map[string]struct{}{
	"name":                {},
	"group":               {},
	"models":              {},
	"model_mapping":       {},
	"tag":                 {},
	"test_model":          {},
	"remark":              {},
	"priority":            {},
	"weight":              {},
	"auto_ban":            {},
	"status_code_mapping": {},
	"type":                {},
}

// channelAuditChanges names every editable field that differs between the
// stored channel before and after an update, and returns the from/to values
// of the changed channelAuditValueFields.
func channelAuditChanges(before, after *model.Channel, keyChanged bool) ([]string, map[string]any) {
	changed := make([]string, 0)
	values := make(map[string]any)
	if keyChanged {
		changed = append(changed, "key")
	}
	fieldsOf := func(channel *model.Channel) map[string]any {
		fields := map[string]any{}
		if encoded, err := common.Marshal(channel); err == nil {
			_ = common.Unmarshal(encoded, &fields)
		}
		return fields
	}
	beforeFields, afterFields := fieldsOf(before), fieldsOf(after)
	editable := slices.Collect(maps.Keys(channelNonSensitiveFields))
	editable = append(editable, slices.Collect(maps.Keys(channelSensitiveFields))...)
	slices.Sort(editable)
	for _, field := range editable {
		if field == "id" || field == "key" || reflect.DeepEqual(beforeFields[field], afterFields[field]) {
			continue
		}
		changed = append(changed, field)
		if _, keepValue := channelAuditValueFields[field]; !keepValue {
			continue
		}
		from, to := beforeFields[field], afterFields[field]
		if text, ok := from.(string); ok {
			from = truncateAuditIdentifier(text, 1000)
		}
		if text, ok := to.(string); ok {
			to = truncateAuditIdentifier(text, 1000)
		}
		values[field] = map[string]any{"from": from, "to": to}
	}
	return changed, values
}

func clearChannelReadOnlyFields(channel *PatchChannel) {
	// The JSON decoder accepts case-insensitive and repeated field names.
	// Clear decoded values unconditionally so no spelling of a server-owned
	// field can reach the general update. GORM omits these zero values.
	channel.CreatorUsername = ""
	channel.CreatorParentUsername = ""
	channel.KeyDuplicate = false
	channel.KeyDuplicateIDs = nil
	channel.KeyDuplicates = nil
	channel.CreatedTime = 0
	channel.TestTime = 0
	channel.ResponseTime = 0
	channel.Balance = 0
	channel.BalanceUpdatedTime = 0
	channel.UsedQuota = 0
	channel.BalanceDetail = nil
	channel.OtherInfo = ""
	channel.DispatchInfo = ""
	channel.LastSyncTime = 0
	channel.AzureMeta = nil
	channel.OpenAIMeta = nil
	channel.CreatorId = 0
}

// clearNewChannelServerFields discards server-managed/accounting fields on
// newly created channels so callers cannot forge status, balances, or metadata.
func clearNewChannelServerFields(channel *model.Channel) {
	if channel == nil {
		return
	}
	channel.Id = 0
	channel.Status = common.ChannelStatusEnabled
	channel.CreatedTime = 0
	channel.TestTime = 0
	channel.ResponseTime = 0
	channel.Balance = 0
	channel.BalanceUpdatedTime = 0
	channel.UsedQuota = 0
	channel.BalanceDetail = nil
	channel.OtherInfo = ""
	channel.DispatchInfo = ""
	channel.LastSyncTime = 0
	channel.AzureMeta = nil
	channel.OpenAIMeta = nil
	channel.CreatorUsername = ""
	channel.CreatorParentUsername = ""
	channel.KeyDuplicate = false
	channel.KeyDuplicateIDs = nil
	channel.KeyDuplicates = nil
	channel.ChannelInfo = model.ChannelInfo{}
}

// validateAdminChannelURLs blocks SSRF targets on channel base URLs, proxies,
// and advanced custom upstream URLs submitted by non-root administrators.
// Private/local address checks are always enforced for non-root admins even if
// global SSRF protection is turned off; when enabled, full fetch_setting rules apply.
func validateAdminChannelURLs(c *gin.Context, channel *model.Channel, checkBaseURL bool, checkDNS bool) error {
	if channel == nil || c.GetInt("role") >= common.RoleRootUser {
		return nil
	}
	fetchSetting := system_setting.GetFetchSetting()
	var (
		protection *common.SSRFProtection
		err        error
	)
	if fetchSetting != nil && fetchSetting.EnableSSRFProtection {
		protection, err = common.NewSSRFProtectionFromFetchSetting(
			fetchSetting.AllowPrivateIp,
			fetchSetting.DomainFilterMode,
			fetchSetting.IpFilterMode,
			fetchSetting.DomainList,
			fetchSetting.IpList,
			fetchSetting.AllowedPorts,
			fetchSetting.ApplyIPFilterForDomain,
		)
	} else {
		protection, err = common.NewSSRFProtectionFromFetchSetting(
			false,
			false,
			false,
			nil,
			nil,
			[]string{"80", "443", "8080", "8443"},
			true,
		)
	}
	if err != nil {
		return err
	}
	if checkBaseURL && channel.BaseURL != nil {
		if baseURL := strings.TrimSpace(*channel.BaseURL); baseURL != "" {
			if err := validateChannelHTTPURLForAdmin(protection, baseURL, checkDNS); err != nil {
				return err
			}
		}
	}
	if proxyURL := strings.TrimSpace(channel.GetSetting().Proxy); proxyURL != "" {
		// Always resolve proxy hostnames for non-root admins so domains
		// pointing to loopback/private/metadata IPs are rejected even on create.
		if err := validateChannelProxyURLForAdmin(protection, proxyURL, true); err != nil {
			return err
		}
	}
	if adv := channel.GetOtherSettings().AdvancedCustom; adv != nil {
		for _, route := range adv.Routes {
			upstream := strings.TrimSpace(route.UpstreamPath)
			if upstream != "" && !strings.HasPrefix(upstream, "/") {
				if err := validateChannelHTTPURLForAdmin(protection, upstream, checkDNS); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func isLocalHostname(host string) bool {
	lower := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	return lower == "localhost" ||
		strings.HasSuffix(lower, ".localhost") ||
		strings.HasSuffix(lower, ".local") ||
		strings.HasSuffix(lower, ".internal")
}

func validateChannelHTTPURLForAdmin(protection *common.SSRFProtection, rawURL string, checkDNS bool) error {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("invalid URL format: %v", err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return fmt.Errorf("unsupported protocol: %s (only http/https allowed)", parsed.Scheme)
	}
	host := parsed.Hostname()
	if !protection.AllowPrivateIp && isLocalHostname(host) {
		return fmt.Errorf("private address not allowed: %s", host)
	}
	port := 80
	if parsed.Scheme == "https" {
		port = 443
	}
	if portStr := parsed.Port(); portStr != "" {
		parsedPort, convErr := strconv.Atoi(portStr)
		if convErr != nil {
			return fmt.Errorf("invalid port: %s", portStr)
		}
		port = parsedPort
	}
	if err := protection.ValidateNetworkTarget(host, port); err != nil {
		return err
	}
	if checkDNS && net.ParseIP(host) == nil && protection.ApplyIPFilterForDomain {
		ips, lookupErr := net.LookupIP(host)
		if lookupErr != nil {
			return fmt.Errorf("DNS resolution failed for %s: %v", host, lookupErr)
		}
		for _, ip := range ips {
			if err := protection.ValidateResolvedIP(host, ip); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateChannelProxyURLForAdmin(protection *common.SSRFProtection, rawProxy string, checkDNS bool) error {
	parsed, err := common.ParseProxyURLStrict(rawProxy)
	if err != nil {
		return err
	}
	if parsed == nil {
		return nil
	}
	host := parsed.Hostname()
	if !protection.AllowPrivateIp && isLocalHostname(host) {
		return fmt.Errorf("private proxy address not allowed: %s", host)
	}
	port := 80
	switch strings.ToLower(parsed.Scheme) {
	case "https":
		port = 443
	case "socks5", "socks5h":
		port = 1080
	}
	if portStr := parsed.Port(); portStr != "" {
		parsedPort, convErr := strconv.Atoi(portStr)
		if convErr != nil {
			return fmt.Errorf("invalid proxy port: %s", portStr)
		}
		port = parsedPort
	}
	proxyProtection := *protection
	// Public HTTP/SOCKS proxies commonly listen on non-HTTP ports (e.g. 1080, 3128).
	proxyProtection.AllowedPorts = nil
	if err := proxyProtection.ValidateNetworkTarget(host, port); err != nil {
		return err
	}
	if checkDNS && net.ParseIP(host) == nil && proxyProtection.ApplyIPFilterForDomain {
		ips, lookupErr := net.LookupIP(host)
		if lookupErr != nil {
			return fmt.Errorf("DNS resolution failed for %s: %v", host, lookupErr)
		}
		for _, ip := range ips {
			if err := proxyProtection.ValidateResolvedIP(host, ip); err != nil {
				return err
			}
		}
	}
	return nil
}

// redactChannelBalanceDetail keeps balances and failure states without exposing
// provider diagnostics, which may contain downstream identities or credentials.
// Copy the response so redaction cannot change cached or persisted detail.
func redactChannelBalanceDetail(c *gin.Context, detail *model.ChannelBalanceDetail) *model.ChannelBalanceDetail {
	if detail == nil || c.GetInt("role") >= common.RoleRootUser {
		return detail
	}
	redacted := *detail
	if redacted.Error != "" {
		redacted.Error = "Failed to query balance"
	}
	if detail.Keys != nil {
		redacted.Keys = make(map[string]model.ChannelBalanceDetail, len(detail.Keys))
		for key, value := range detail.Keys {
			redacted.Keys[key] = *redactChannelBalanceDetail(c, &value)
		}
	}
	return &redacted
}

// redactChannelDispatchInfo exposes only structured operational information to
// non-root callers. Names, free-form diagnostics and future fields may contain
// downstream channel identities, so they are deliberately not part of this DTO.
func redactChannelDispatchInfo(c *gin.Context, channel *model.Channel) {
	if channel == nil || c.GetInt("role") >= common.RoleRootUser {
		return
	}
	channel.BalanceDetail = redactChannelBalanceDetail(c, channel.BalanceDetail)
	infoMap := channel.GetOtherInfo()
	if _, ok := infoMap["balance_detail"]; ok {
		infoMap["balance_detail"] = redactChannelBalanceDetail(c, channel.GetBalanceDetail())
		channel.SetOtherInfo(infoMap)
	}
	if channel.DispatchInfo == "" {
		return
	}
	info := strings.TrimSpace(channel.DispatchInfo)
	statuses := []string{"waiting", "pending", "paused", "ok", "dead", "failed", "blocked", "orphan", "accepted"}
	if slices.Contains(statuses, info) {
		channel.DispatchInfo = info
		return
	}
	var entries []struct {
		Downstream string   `json:"ds,omitempty"`
		Group      string   `json:"g,omitempty"`
		Status     string   `json:"st,omitempty"`
		USD        *float64 `json:"usd,omitempty"`
		RemoteID   *int     `json:"rid,omitempty"`
		Time       *int64   `json:"t,omitempty"`
		Old        int      `json:"old,omitempty"`
		Off        int      `json:"off,omitempty"`
	}
	channel.DispatchInfo = ""
	if err := common.UnmarshalJsonStr(info, &entries); err != nil {
		return
	}
	for i := range entries {
		if !slices.Contains(statuses, entries[i].Status) {
			entries[i].Status = ""
		}
	}
	encoded, err := common.Marshal(entries)
	if err == nil {
		channel.DispatchInfo = string(encoded)
	}
}

// channelNonSensitiveFields lists routing / server-managed channel
// fields a ChannelWrite admin may edit without ChannelSensitiveWrite. When a new
// field is added to model.Channel it must be added to either this set or
// channelSensitiveFields or channelOperationalFields; otherwise it falls through
// to the fail-closed branch and is treated as sensitive. The
// TestChannelFieldsAreClassified guard test enforces this.
var channelNonSensitiveFields = map[string]struct{}{
	"id":                  {},
	"test_model":          {},
	"name":                {},
	"weight":              {},
	"models":              {},
	"group":               {},
	"model_mapping":       {},
	"status_code_mapping": {},
	"priority":            {},
	"auto_ban":            {},
	"tag":                 {},
	"remark":              {},
	"channel_info":        {},
	"multi_key_mode":      {},
}

func hasRequestFieldCaseInsensitive(requestData map[string]any, target string) bool {
	for field := range requestData {
		if strings.EqualFold(field, target) {
			return true
		}
	}
	return false
}

func normalizedOptionalText(v *string) string {
	if v == nil {
		return ""
	}
	trimmed := strings.TrimSpace(*v)
	if trimmed == "" || trimmed == "null" || trimmed == "{}" || trimmed == "[]" {
		return ""
	}
	return trimmed
}

func ptrInt64OrZero(v *int64) int64 {
	if v == nil {
		return 0
	}
	return *v
}

func ptrUintOrZero(v *uint) uint {
	if v == nil {
		return 0
	}
	return *v
}

func validateNonRootBaseURL(rawURL string, allowedDomains []string) error {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return common.NewMessage("Invalid Base URL format")
	}
	if !strings.EqualFold(parsed.Scheme, "https") {
		return common.NewMessage("Base URL must use HTTPS")
	}
	if parsed.User != nil {
		return common.NewMessage("Base URL must not contain credentials")
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return common.NewMessage("Base URL must not contain query parameters or fragments")
	}
	host := parsed.Hostname()
	if host == "" {
		return common.NewMessage("Invalid Base URL format")
	}
	if port := parsed.Port(); port != "" && port != "443" {
		return common.NewMessage("Base URL must use the default HTTPS port")
	}
	if !system_setting.MatchAllowedDomainSuffix(host, allowedDomains) {
		return common.NewMessage("Base URL domain is not in the allowed list for this channel type")
	}
	return nil
}

func validateNonRootChannelTypeAndBaseURL(channelType int, rawBaseURL string) (system_setting.ChannelProviderPolicy, error) {
	policy := system_setting.GetChannelCreatePolicySetting()
	providerPolicy, ok := policy.FindProvider(channelType)
	if !ok {
		return system_setting.ChannelProviderPolicy{}, common.NewMessage("Channel type is not allowed for non-root administrators")
	}
	baseURL := strings.TrimSpace(rawBaseURL)
	switch providerPolicy.BaseURLMode {
	case system_setting.ChannelBaseURLForbidden:
		if baseURL != "" {
			return providerPolicy, common.NewMessage("Custom Base URL is not allowed for this channel type")
		}
	case system_setting.ChannelBaseURLRequired:
		if baseURL == "" {
			return providerPolicy, common.NewMessage("Base URL is required for this channel type")
		}
		if err := validateNonRootBaseURL(baseURL, providerPolicy.AllowedDomains); err != nil {
			return providerPolicy, err
		}
	case system_setting.ChannelBaseURLOptional:
		if baseURL != "" {
			if err := validateNonRootBaseURL(baseURL, providerPolicy.AllowedDomains); err != nil {
				return providerPolicy, err
			}
		}
	default:
		return providerPolicy, common.NewMessage("Channel type is not allowed for non-root administrators")
	}
	return providerPolicy, nil
}

func validateAWSChannelKeyFormat(key string, keyType dto.AwsKeyType) error {
	parts := strings.Split(strings.TrimSpace(key), "|")
	if keyType == dto.AwsKeyTypeApiKey {
		if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
			return common.NewMessage("AWS API Key must follow the format APIKey|Region")
		}
		return nil
	}
	if len(parts) != 3 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" || strings.TrimSpace(parts[2]) == "" {
		return common.NewMessage("AWS key must follow the format AccessKey|SecretAccessKey|Region")
	}
	return nil
}

func validateNonRootProviderFields(channel *model.Channel, keys []string, requireOther bool) error {
	if channel == nil {
		return nil
	}
	if mapping := normalizedOptionalText(channel.ModelMapping); mapping != "" {
		var parsed map[string]string
		if err := common.UnmarshalJsonStr(mapping, &parsed); err != nil {
			return common.NewMessage("Model mapping must be a valid JSON object of string pairs")
		}
	}
	switch channel.Type {
	case constant.ChannelTypeAzure:
		if requireOther && strings.TrimSpace(channel.Other) == "" {
			return common.NewMessage("Default API version is required for Azure channels")
		}
	case constant.ChannelTypeAws:
		keyType := channel.GetOtherSettings().AwsKeyType
		for _, key := range keys {
			if strings.TrimSpace(key) == "" {
				continue
			}
			if err := validateAWSChannelKeyFormat(key, keyType); err != nil {
				return err
			}
		}
	case constant.ChannelTypeVertexAi:
		if channel.GetOtherSettings().VertexKeyType != dto.VertexKeyTypeAPIKey {
			for _, key := range keys {
				trimmed := strings.TrimSpace(key)
				if trimmed == "" {
					continue
				}
				var obj map[string]any
				if err := common.UnmarshalJsonStr(trimmed, &obj); err != nil || len(obj) == 0 {
					return common.NewMessage("Vertex AI key must be a valid service account JSON object")
				}
			}
		}
	}
	return nil
}

func normalizedHTTPProtocol(protocol string) string {
	p := strings.ToLower(strings.TrimSpace(protocol))
	if p == "" {
		return dto.HTTPProtocolAuto
	}
	return p
}

func normalizedHTTP2Shards(shards int) int {
	if shards <= 1 {
		return 1
	}
	return shards
}

func hasRestrictedChannelSettingsChange(next, origin dto.ChannelSettings) bool {
	return strings.TrimSpace(next.TaskPluginKey) != strings.TrimSpace(origin.TaskPluginKey) ||
		!slices.Equal(next.TaskExtendPluginKeys, origin.TaskExtendPluginKeys) ||
		!slices.Equal(next.RequestPlugins, origin.RequestPlugins) ||
		next.ForceFormat != origin.ForceFormat ||
		next.ThinkingToContent != origin.ThinkingToContent ||
		next.PassThroughBodyEnabled != origin.PassThroughBodyEnabled ||
		next.ResponsesWebSocketEnabled != origin.ResponsesWebSocketEnabled ||
		next.SystemPrompt != origin.SystemPrompt ||
		next.SystemPromptOverride != origin.SystemPromptOverride ||
		normalizedHTTPProtocol(next.HTTPProtocol) != normalizedHTTPProtocol(origin.HTTPProtocol) ||
		normalizedHTTP2Shards(next.HTTP2ConnectionShards) != normalizedHTTP2Shards(origin.HTTP2ConnectionShards) ||
		next.TLSInsecureSkipVerify != origin.TLSInsecureSkipVerify
}

func hasRestrictedChannelOtherSettingsChange(next, origin dto.ChannelOtherSettings, originType int) bool {
	if originType != constant.ChannelTypeTaskPlugin &&
		(string(next.PluginConfig) != string(origin.PluginConfig) ||
			len(next.PluginRoutes) != len(origin.PluginRoutes)) {
		return true
	}
	return next.ClaudeBetaQuery != origin.ClaudeBetaQuery ||
		next.AllowServiceTier != origin.AllowServiceTier ||
		next.AllowInferenceGeo != origin.AllowInferenceGeo ||
		next.AllowSpeed != origin.AllowSpeed ||
		next.AllowSafetyIdentifier != origin.AllowSafetyIdentifier ||
		next.DisableStore != origin.DisableStore ||
		next.AllowIncludeObfuscation != origin.AllowIncludeObfuscation ||
		next.DisableTaskPollingSleep != origin.DisableTaskPollingSleep ||
		next.UpstreamModelUpdateCheckEnabled != origin.UpstreamModelUpdateCheckEnabled ||
		next.UpstreamModelUpdateAutoSyncEnabled != origin.UpstreamModelUpdateAutoSyncEnabled ||
		!slices.Equal(next.UpstreamModelUpdateIgnoredModels, origin.UpstreamModelUpdateIgnoredModels) ||
		next.OllamaOpenAIChat != origin.OllamaOpenAIChat ||
		strings.TrimSpace(next.ToolLossPolicy) != strings.TrimSpace(origin.ToolLossPolicy) ||
		(next.AdvancedCustom != nil) != (origin.AdvancedCustom != nil)
}

func sanitizeURLForAuditLog(rawURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return ""
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return trimmed
	}
	if parsed.User != nil {
		parsed.User = url.User("***")
		return parsed.String()
	}
	return trimmed
}

// sanitizeNonRootChannelCreate strips privileged/advanced fields submitted by
// non-root administrators during channel creation instead of rejecting the
// request, keeping full compatibility with legacy new-api add-channel payloads
// while enforcing non-root privilege boundaries fail-closed. It returns a
// non-secret map of the original values that were stripped/overridden for
// audit review and rollback (nil if nothing was changed).
func sanitizeNonRootChannelCreate(c *gin.Context, channel *model.Channel) map[string]any {
	if channel == nil || c.GetInt("role") >= common.RoleRootUser {
		return nil
	}
	stripped := make(map[string]any)
	if trimmedGroup := strings.TrimSpace(channel.Group); trimmedGroup != "" && trimmedGroup != "default" {
		stripped["group"] = channel.Group
	}
	if channel.AutoBan != nil && *channel.AutoBan != 1 {
		stripped["auto_ban"] = *channel.AutoBan
	}
	if origPriority := ptrInt64OrZero(channel.Priority); origPriority != 0 {
		stripped["priority"] = origPriority
	}
	if origWeight := ptrUintOrZero(channel.Weight); origWeight != 0 {
		stripped["weight"] = origWeight
	}
	if origHeader := normalizedOptionalText(channel.HeaderOverride); origHeader != "" {
		stripped["header_override"] = true
	}
	if origParam := normalizedOptionalText(channel.ParamOverride); origParam != "" {
		stripped["param_override"] = true
	}
	if origStatusMap := normalizedOptionalText(channel.StatusCodeMapping); origStatusMap != "" {
		stripped["status_code_mapping"] = origStatusMap
	}

	zeroPriority := int64(0)
	zeroWeight := uint(0)
	channel.Priority = &zeroPriority
	channel.Weight = &zeroWeight
	channel.HeaderOverride = nil
	channel.ParamOverride = nil
	channel.StatusCodeMapping = nil

	if channel.Setting != nil && strings.TrimSpace(*channel.Setting) != "" {
		var parsed dto.ChannelSettings
		if err := common.Unmarshal([]byte(*channel.Setting), &parsed); err == nil {
			strippedSetting := make(map[string]any)
			if strings.TrimSpace(parsed.TaskPluginKey) != "" {
				strippedSetting["task_plugin_key"] = parsed.TaskPluginKey
			}
			if len(parsed.TaskExtendPluginKeys) > 0 {
				strippedSetting["task_extend_plugin_keys"] = parsed.TaskExtendPluginKeys
			}
			if len(parsed.RequestPlugins) > 0 {
				strippedSetting["request_plugins"] = parsed.RequestPlugins
			}
			if parsed.ForceFormat {
				strippedSetting["force_format"] = true
			}
			if parsed.ThinkingToContent {
				strippedSetting["thinking_to_content"] = true
			}
			if parsed.PassThroughBodyEnabled {
				strippedSetting["pass_through_body_enabled"] = true
			}
			if parsed.ResponsesWebSocketEnabled {
				strippedSetting["responses_websocket_enabled"] = true
			}
			if strings.TrimSpace(parsed.SystemPrompt) != "" {
				strippedSetting["system_prompt"] = parsed.SystemPrompt
			}
			if parsed.SystemPromptOverride {
				strippedSetting["system_prompt_override"] = true
			}
			if normalizedHTTPProtocol(parsed.HTTPProtocol) != dto.HTTPProtocolAuto {
				strippedSetting["http_protocol"] = parsed.HTTPProtocol
			}
			if normalizedHTTP2Shards(parsed.HTTP2ConnectionShards) != 1 {
				strippedSetting["http2_connection_shards"] = parsed.HTTP2ConnectionShards
			}
			if parsed.TLSInsecureSkipVerify {
				strippedSetting["tls_insecure_skip_verify"] = true
			}
			if len(strippedSetting) > 0 {
				stripped["setting"] = strippedSetting
			}

			proxy := strings.TrimSpace(parsed.Proxy)
			if proxy == "" {
				channel.Setting = nil
			} else {
				channel.SetSetting(dto.ChannelSettings{Proxy: proxy})
			}
		}
	} else {
		channel.Setting = nil
	}

	if strings.TrimSpace(channel.OtherSettings) != "" {
		var parsed dto.ChannelOtherSettings
		if err := common.UnmarshalJsonStr(channel.OtherSettings, &parsed); err == nil {
			strippedOther := make(map[string]any)
			if parsed.ClaudeBetaQuery {
				strippedOther["claude_beta_query"] = true
			}
			if parsed.AllowServiceTier {
				strippedOther["allow_service_tier"] = true
			}
			if parsed.AllowInferenceGeo {
				strippedOther["allow_inference_geo"] = true
			}
			if parsed.AllowSpeed {
				strippedOther["allow_speed"] = true
			}
			if parsed.AllowSafetyIdentifier {
				strippedOther["allow_safety_identifier"] = true
			}
			if parsed.DisableStore {
				strippedOther["disable_store"] = true
			}
			if parsed.AllowIncludeObfuscation {
				strippedOther["allow_include_obfuscation"] = true
			}
			if parsed.DisableTaskPollingSleep {
				strippedOther["disable_task_polling_sleep"] = true
			}
			if parsed.UpstreamModelUpdateCheckEnabled {
				strippedOther["upstream_model_update_check_enabled"] = true
			}
			if parsed.UpstreamModelUpdateAutoSyncEnabled {
				strippedOther["upstream_model_update_auto_sync_enabled"] = true
			}
			if parsed.UpstreamModelUpdateLastCheckTime != 0 {
				strippedOther["upstream_model_update_last_check_time"] = parsed.UpstreamModelUpdateLastCheckTime
			}
			if len(parsed.UpstreamModelUpdateLastDetectedModels) > 0 {
				strippedOther["upstream_model_update_last_detected_models"] = parsed.UpstreamModelUpdateLastDetectedModels
			}
			if len(parsed.UpstreamModelUpdateLastRemovedModels) > 0 {
				strippedOther["upstream_model_update_last_removed_models"] = parsed.UpstreamModelUpdateLastRemovedModels
			}
			if len(parsed.UpstreamModelUpdateIgnoredModels) > 0 {
				strippedOther["upstream_model_update_ignored_models"] = parsed.UpstreamModelUpdateIgnoredModels
			}
			if parsed.OllamaOpenAIChat {
				strippedOther["ollama_openai_chat"] = true
			}
			if strings.TrimSpace(parsed.ToolLossPolicy) != "" {
				strippedOther["tool_loss_policy"] = parsed.ToolLossPolicy
			}
			if parsed.AdvancedCustom != nil {
				strippedOther["advanced_custom"] = true
			}
			if trimmedCfg := strings.TrimSpace(string(parsed.PluginConfig)); trimmedCfg != "" && trimmedCfg != "null" && trimmedCfg != "{}" {
				strippedOther["plugin_config"] = true
			}
			if len(parsed.PluginRoutes) > 0 {
				strippedOther["plugin_routes"] = parsed.PluginRoutes
			}
			if len(strippedOther) > 0 {
				stripped["settings"] = strippedOther
			}

			cleaned := dto.ChannelOtherSettings{
				AzureResponsesVersion: parsed.AzureResponsesVersion,
				VertexKeyType:         parsed.VertexKeyType,
				VertexProjectID:       parsed.VertexProjectID,
				VertexAPIVersion:      parsed.VertexAPIVersion,
				OpenRouterEnterprise:  parsed.OpenRouterEnterprise,
				AwsKeyType:            parsed.AwsKeyType,
				AwsApiType:            parsed.AwsApiType,
				RPMLimit:              parsed.RPMLimit,
			}
			if cleaned.AzureResponsesVersion == "" &&
				cleaned.VertexKeyType == "" &&
				cleaned.VertexProjectID == "" &&
				cleaned.VertexAPIVersion == "" &&
				cleaned.OpenRouterEnterprise == nil &&
				cleaned.AwsKeyType == "" &&
				cleaned.AwsApiType == "" &&
				cleaned.RPMLimit == 0 {
				channel.OtherSettings = ""
			} else {
				channel.SetOtherSettings(cleaned)
			}
		}
	} else {
		channel.OtherSettings = ""
	}

	if len(stripped) == 0 {
		return nil
	}
	return stripped
}

func logChannelCreateSanitized(c *gin.Context, channel *model.Channel, ids []int, stripped map[string]any) {
	if len(stripped) == 0 || channel == nil {
		return
	}
	payload := map[string]any{
		"request_id":      c.GetString(common.RequestIdKey),
		"user_id":         c.GetInt("id"),
		"username":        c.GetString("username"),
		"actor_role":      c.GetInt("role"),
		"ip":              c.ClientIP(),
		"channel_ids":     ids,
		"name":            channel.Name,
		"type":            channel.Type,
		"stripped_fields": stripped,
	}
	if encoded, err := common.Marshal(payload); err == nil {
		common.SysLog("[CHANNEL_CREATE_SANITIZED] " + string(encoded))
	}
}

func recordChannelCreateRejectedAudit(c *gin.Context, req *AddChannelRequest, reason string, stripped map[string]any) {
	params := map[string]any{
		"reason": reason,
	}
	if req != nil {
		if req.Mode != "" {
			params["mode"] = req.Mode
		}
		if req.Channel != nil {
			ch := req.Channel
			params["name"] = ch.Name
			params["type"] = ch.Type
			if ch.Models != "" {
				params["models"] = ch.Models
			}
			if baseURL := sanitizeURLForAuditLog(ch.GetBaseURL()); baseURL != "" {
				params["base_url"] = baseURL
			}
			if strings.TrimSpace(ch.Other) != "" {
				params["other"] = ch.Other
			}
			if ch.Tag != nil && strings.TrimSpace(*ch.Tag) != "" {
				params["tag"] = *ch.Tag
			}
			if strings.TrimSpace(ch.GetSetting().Proxy) != "" {
				params["proxy_configured"] = true
			}
			if strings.TrimSpace(ch.Key) != "" {
				keyCount := 0
				for line := range strings.SplitSeq(ch.Key, "\n") {
					if strings.TrimSpace(line) != "" {
						keyCount++
					}
				}
				params["key_count"] = keyCount
			}
		}
	}
	if len(stripped) > 0 {
		params["stripped_fields"] = stripped
	}
	content := fmt.Sprintf("Rejected channel creation: %s", reason)
	if req != nil && req.Channel != nil && strings.TrimSpace(req.Channel.Name) != "" {
		content = fmt.Sprintf("Rejected channel creation %s (type %d): %s", req.Channel.Name, req.Channel.Type, reason)
	}
	auditInfo := &model.AuditRequestInfo{
		Method:  c.Request.Method,
		Route:   c.FullPath(),
		Path:    c.FullPath(),
		Status:  200,
		Success: false,
	}
	model.RecordOperationAuditLog(c.GetInt("id"), c.GetInt("role"), content, c.ClientIP(), "channel.create_rejected", params, auditOperatorInfo(c), auditInfo, c)
	markAuditLogged(c)

	logPayload := map[string]any{
		"request_id": c.GetString(common.RequestIdKey),
		"user_id":    c.GetInt("id"),
		"username":   c.GetString("username"),
		"actor_role": c.GetInt("role"),
		"ip":         c.ClientIP(),
		"params":     params,
	}
	if encoded, err := common.Marshal(logPayload); err == nil {
		common.SysLog("[CHANNEL_CREATE_REJECTED] " + string(encoded))
	}
}

func validateNonRootChannelCreate(c *gin.Context, channel *model.Channel, keys []string) error {
	if channel == nil || c.GetInt("role") >= common.RoleRootUser {
		return nil
	}
	if strings.TrimSpace(channel.Name) == "" {
		return common.NewMessage("Channel name is required")
	}
	if strings.TrimSpace(channel.Models) == "" {
		return common.NewMessage("At least one model is required")
	}
	if _, err := validateNonRootChannelTypeAndBaseURL(channel.Type, channel.GetBaseURL()); err != nil {
		return err
	}
	policy := system_setting.GetChannelCreatePolicySetting()
	nonEmptyCount := 0
	for _, key := range keys {
		if strings.TrimSpace(key) != "" {
			nonEmptyCount++
		}
	}
	if nonEmptyCount == 0 {
		return common.NewMessage("Channel key is required")
	}
	if nonEmptyCount > policy.MaxBatchSize {
		return common.NewMessage("Batch creation exceeds the maximum allowed limit of {{limit}} channels", map[string]any{"limit": policy.MaxBatchSize})
	}
	return validateNonRootProviderFields(channel, keys, true)
}

func validateNonRootChannelUpdate(
	c *gin.Context,
	channel *PatchChannel,
	origin *model.Channel,
	requestData map[string]any,
	settingProvided bool,
	otherSettingsProvided bool,
	proxyChanged bool,
) error {
	if channel == nil || origin == nil || c.GetInt("role") >= common.RoleRootUser {
		return nil
	}
	if proxyChanged {
		return common.NewMessage("Proxy cannot be changed after channel creation")
	}
	// A channel keeps the credential it was uploaded with; a supplier with a new
	// key uploads a new channel. Resending the stored key is no change.
	if channel.Key != "" && channel.Key != origin.Key {
		return common.NewMessage("Channel key cannot be changed after channel creation")
	}
	if hasRequestFieldCaseInsensitive(requestData, "priority") &&
		ptrInt64OrZero(channel.Priority) != ptrInt64OrZero(origin.Priority) {
		return common.NewMessage("Unauthorized, insufficient privileges")
	}
	if hasRequestFieldCaseInsensitive(requestData, "weight") &&
		ptrUintOrZero(channel.Weight) != ptrUintOrZero(origin.Weight) {
		return common.NewMessage("Unauthorized, insufficient privileges")
	}
	if channel.Type != 0 && channel.Type != origin.Type {
		return common.NewMessage("Channel type cannot be changed after channel creation")
	}
	// Groups decide which downstream a channel is dispatched to, so only root
	// assigns them. Resubmitting the same groups in another order is no change.
	if hasRequestFieldCaseInsensitive(requestData, "group") {
		normalizedGroups := func(raw string) []string {
			groups := make([]string, 0)
			for group := range strings.SplitSeq(raw, ",") {
				if group = strings.TrimSpace(group); group != "" {
					groups = append(groups, group)
				}
			}
			slices.Sort(groups)
			return slices.Compact(groups)
		}
		if !slices.Equal(normalizedGroups(channel.Group), normalizedGroups(origin.Group)) {
			return common.NewMessage("Only root can change channel groups")
		}
	}
	if hasRequestFieldCaseInsensitive(requestData, "header_override") &&
		normalizedOptionalText(channel.HeaderOverride) != normalizedOptionalText(origin.HeaderOverride) {
		return common.NewMessage("Unauthorized, insufficient privileges")
	}
	if hasRequestFieldCaseInsensitive(requestData, "param_override") &&
		normalizedOptionalText(channel.ParamOverride) != normalizedOptionalText(origin.ParamOverride) {
		return common.NewMessage("Unauthorized, insufficient privileges")
	}
	if hasRequestFieldCaseInsensitive(requestData, "status_code_mapping") &&
		normalizedOptionalText(channel.StatusCodeMapping) != normalizedOptionalText(origin.StatusCodeMapping) {
		return common.NewMessage("Unauthorized, insufficient privileges")
	}
	if settingProvided && channel.Setting != nil && hasRestrictedChannelSettingsChange(channel.GetSetting(), origin.GetSetting()) {
		return common.NewMessage("Unauthorized, insufficient privileges")
	}
	if otherSettingsProvided && channel.OtherSettings != "" && hasRestrictedChannelOtherSettingsChange(channel.GetOtherSettings(), origin.GetOtherSettings(), origin.Type) {
		return common.NewMessage("Unauthorized, insufficient privileges")
	}
	effectiveChannel := channel.Channel
	if effectiveChannel.Type == 0 {
		effectiveChannel.Type = origin.Type
	}
	requireOther := hasRequestFieldCaseInsensitive(requestData, "other")
	return validateNonRootProviderFields(&effectiveChannel, nil, requireOther)
}

func validateNonRootFetchModelsPreview(c *gin.Context, req fetchModelsRequest) error {
	if c.GetInt("role") >= common.RoleRootUser {
		return nil
	}
	rawBaseURL := ""
	if req.BaseURL != nil {
		rawBaseURL = *req.BaseURL
	}
	if _, err := validateNonRootChannelTypeAndBaseURL(req.Type, rawBaseURL); err != nil {
		return err
	}
	if normalizedOptionalText(req.HeaderOverride) != "" {
		return common.NewMessage("Unauthorized, insufficient privileges")
	}
	return nil
}
