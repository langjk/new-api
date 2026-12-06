package controller

import (
	"fmt"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
)

// callerOwnsChannels enforces channel ownership: root may act on every
// channel, other admins only on channels whose creator_id is their own id.
// It writes the error response and returns false when access is denied;
// channels owned by someone else are reported as missing so their existence
// is not revealed.
func callerOwnsChannels(c *gin.Context, ids ...int) bool {
	if c.GetInt("role") >= common.RoleRootUser {
		return true
	}
	ids = slices.Compact(slices.Sorted(slices.Values(ids)))
	if len(ids) == 0 {
		return true
	}
	var owned int64
	err := model.DB.Model(&model.Channel{}).
		Where("id IN ? AND creator_id = ?", ids, c.GetInt("id")).
		Count(&owned).Error
	if err != nil {
		common.ApiError(c, err)
		return false
	}
	if int(owned) != len(ids) {
		common.ApiErrorT(c, "Channel does not exist")
		return false
	}
	return true
}

// ChannelOwnerGuard applies callerOwnsChannels to routes addressing a single
// channel through the :id path parameter.
func ChannelOwnerGuard(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		c.Abort()
		return
	}
	if !callerOwnsChannels(c, id) {
		c.Abort()
		return
	}
	c.Next()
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
	if _, ok := requestData["settings"]; ok && channel.OtherSettings != origin.OtherSettings {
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
	"created_time":         {},
	"test_time":            {},
	"response_time":        {},
	"balance":              {},
	"balance_updated_time": {},
	"used_quota":           {},
	"balance_detail":       {},
	"other_info":           {}, // server-managed status_reason, status_time, and balance_detail
	"dispatch_info":        {}, // written by the external dispatcher, never by client
	"azure_meta":           {}, // written by manual channel tests, never by client
	"creator_id":           {}, // set at creation time, immutable
	"creator_username":     {}, // computed from the uploader's user record
	"key_duplicate":        {}, // computed for responses, never persisted
	"key_duplicate_ids":    {}, // visible matching IDs, computed for responses
}

func clearChannelReadOnlyFields(channel *PatchChannel) {
	// The JSON decoder accepts case-insensitive and repeated field names.
	// Clear decoded values unconditionally so no spelling of a server-owned
	// field can reach the general update. GORM omits these zero values.
	channel.CreatorUsername = ""
	channel.KeyDuplicate = false
	channel.KeyDuplicateIDs = nil
	channel.CreatedTime = 0
	channel.TestTime = 0
	channel.ResponseTime = 0
	channel.Balance = 0
	channel.BalanceUpdatedTime = 0
	channel.UsedQuota = 0
	channel.BalanceDetail = nil
	channel.OtherInfo = ""
	channel.DispatchInfo = ""
	channel.AzureMeta = nil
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
	channel.AzureMeta = nil
	channel.CreatorUsername = ""
	channel.KeyDuplicate = false
	channel.KeyDuplicateIDs = nil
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
		if err := validateChannelProxyURLForAdmin(protection, proxyURL, checkDNS); err != nil {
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

func hasRestrictedChannelSettingsOnCreate(s dto.ChannelSettings) bool {
	return strings.TrimSpace(s.TaskPluginKey) != "" ||
		len(s.TaskExtendPluginKeys) > 0 ||
		len(s.RequestPlugins) > 0 ||
		s.ForceFormat ||
		s.ThinkingToContent ||
		s.PassThroughBodyEnabled ||
		s.ResponsesWebSocketEnabled ||
		strings.TrimSpace(s.SystemPrompt) != "" ||
		s.SystemPromptOverride ||
		normalizedHTTPProtocol(s.HTTPProtocol) != dto.HTTPProtocolAuto ||
		normalizedHTTP2Shards(s.HTTP2ConnectionShards) != 1 ||
		s.TLSInsecureSkipVerify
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

func hasNonEmptyRawJSON(raw []byte) bool {
	trimmed := strings.TrimSpace(string(raw))
	return trimmed != "" && trimmed != "null" && trimmed != "{}"
}

func hasRestrictedChannelOtherSettingsOnCreate(s dto.ChannelOtherSettings) bool {
	return s.ClaudeBetaQuery ||
		s.AllowServiceTier ||
		s.AllowInferenceGeo ||
		s.AllowSpeed ||
		s.AllowSafetyIdentifier ||
		s.DisableStore ||
		s.AllowIncludeObfuscation ||
		s.DisableTaskPollingSleep ||
		s.UpstreamModelUpdateCheckEnabled ||
		s.UpstreamModelUpdateAutoSyncEnabled ||
		len(s.UpstreamModelUpdateIgnoredModels) > 0 ||
		s.OllamaOpenAIChat ||
		strings.TrimSpace(s.ToolLossPolicy) != "" ||
		s.AdvancedCustom != nil ||
		hasNonEmptyRawJSON(s.PluginConfig) ||
		len(s.PluginRoutes) > 0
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
	if ptrInt64OrZero(channel.Priority) != 0 || ptrUintOrZero(channel.Weight) != 0 {
		return common.NewMessage("Unauthorized, insufficient privileges")
	}
	if normalizedOptionalText(channel.HeaderOverride) != "" ||
		normalizedOptionalText(channel.ParamOverride) != "" ||
		normalizedOptionalText(channel.StatusCodeMapping) != "" {
		return common.NewMessage("Unauthorized, insufficient privileges")
	}
	if hasRestrictedChannelSettingsOnCreate(channel.GetSetting()) ||
		hasRestrictedChannelOtherSettingsOnCreate(channel.GetOtherSettings()) {
		return common.NewMessage("Unauthorized, insufficient privileges")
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
	if hasRequestFieldCaseInsensitive(requestData, "priority") &&
		ptrInt64OrZero(channel.Priority) != ptrInt64OrZero(origin.Priority) {
		return common.NewMessage("Unauthorized, insufficient privileges")
	}
	if hasRequestFieldCaseInsensitive(requestData, "weight") &&
		ptrUintOrZero(channel.Weight) != ptrUintOrZero(origin.Weight) {
		return common.NewMessage("Unauthorized, insufficient privileges")
	}
	if channel.Type != 0 && channel.Type != origin.Type {
		if _, err := validateNonRootChannelTypeAndBaseURL(channel.Type, origin.GetBaseURL()); err != nil {
			return err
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
	var submittedKeys []string
	if strings.TrimSpace(channel.Key) != "" {
		submittedKeys = []string{channel.Key}
	}
	return validateNonRootProviderFields(&effectiveChannel, submittedKeys, requireOther)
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
