package controller

import (
	"fmt"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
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
// and advanced custom upstream URLs submitted by non-root administrators when
// SSRF protection is enabled. checkDNS resolves hostnames immediately before
// live preview requests; save-time checks reject private IPs and local hostnames
// without failing on offline/unresolvable external domains.
func validateAdminChannelURLs(c *gin.Context, channel *model.Channel, checkBaseURL bool, checkDNS bool) error {
	if channel == nil || c.GetInt("role") >= common.RoleRootUser {
		return nil
	}
	fetchSetting := system_setting.GetFetchSetting()
	if fetchSetting == nil || !fetchSetting.EnableSSRFProtection {
		return nil
	}
	protection, err := common.NewSSRFProtectionFromFetchSetting(
		fetchSetting.AllowPrivateIp,
		fetchSetting.DomainFilterMode,
		fetchSetting.IpFilterMode,
		fetchSetting.DomainList,
		fetchSetting.IpList,
		fetchSetting.AllowedPorts,
		fetchSetting.ApplyIPFilterForDomain,
	)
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
	if checkDNS {
		return service.ValidateSSRFProtectedFetchURL(rawURL)
	}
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
	return protection.ValidateNetworkTarget(host, port)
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
