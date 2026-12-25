package dispatcher

import (
	"fmt"
	"maps"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/google/uuid"
)

// DispatchError carries only display-safe messages, never raw transport exceptions or credentials.
type DispatchError struct {
	Message string
}

func (e *DispatchError) Error() string {
	return e.Message
}

func newDispatchError(msg string) error {
	return &DispatchError{Message: msg}
}

func truncateString(s string, maxLen int) string {
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	return string(runes[:maxLen])
}

type DownstreamRPMFormat string

const (
	DownstreamRPMFormatNone   DownstreamRPMFormat = ""
	DownstreamRPMFormatNoah   DownstreamRPMFormat = "noah"
	DownstreamRPMFormatBrivio DownstreamRPMFormat = "brivio"
	DownstreamRPMFormatMan    DownstreamRPMFormat = "man"
)

// ResolveDownstreamRPMFormat identifies how a downstream site accepts channel
// RPM limits in POST /api/channel/ payloads:
//   - noah (noahgrape.com): top-level channel.rpm_limit
//   - brivio (shangliu / *.brivio.one): channel.settings JSON {"rpm_limit": N}
//   - man (mangoglow.org): top-level channel.rpm
func ResolveDownstreamRPMFormat(downstreamName string, baseURL string) DownstreamRPMFormat {
	name := strings.ToLower(strings.TrimSpace(downstreamName))
	host := ""
	if parsed, err := url.Parse(strings.TrimSpace(baseURL)); err == nil {
		host = strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	}
	switch {
	case name == "noahgrape" || name == "noah" || host == "noahgrape.com" || strings.HasSuffix(host, ".noahgrape.com"):
		return DownstreamRPMFormatNoah
	case name == "shangliu" || name == "brivio" || host == "brivio.one" || strings.HasSuffix(host, ".brivio.one"):
		return DownstreamRPMFormatBrivio
	case name == "man" || host == "mangoglow.org" || strings.HasSuffix(host, ".mangoglow.org"):
		return DownstreamRPMFormatMan
	default:
		return DownstreamRPMFormatNone
	}
}

type BuildPayloadOptions struct {
	SettingOverrides        map[string]any
	NamePrefix              string
	OverrideName            string
	OverridePriority        *int64
	OverrideWeight          *uint
	SecurityGatewayProxy    bool
	ManagedSocks5Proxy      bool
	ClearProxy              bool
	SupplierSecurityGateway bool
	RPMFormat               DownstreamRPMFormat
	ModelWhitelist          *model.ModelWhitelistFilterResult
}

func filterModelMappingByAllowed(raw string, allowedSet map[string]bool) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	var parsed map[string]any
	if err := common.UnmarshalJsonStr(trimmed, &parsed); err != nil || parsed == nil {
		return trimmed
	}
	filtered := make(map[string]any, len(parsed))
	for k, v := range parsed {
		if allowedSet[k] {
			filtered[k] = v
		}
	}
	if len(filtered) == 0 {
		return ""
	}
	encoded, err := common.Marshal(filtered)
	if err != nil {
		return trimmed
	}
	return string(encoded)
}

func normalizeChannelName(name string, namePrefix string) string {
	if namePrefix != "" && !strings.HasPrefix(name, namePrefix) {
		return namePrefix + name
	}
	return name
}

func mergeChannelSetting(settingRaw string, overrides map[string]any) (string, error) {
	base := make(map[string]any)
	trimmed := strings.TrimSpace(settingRaw)
	if trimmed != "" {
		var parsed any
		if err := common.UnmarshalJsonStr(trimmed, &parsed); err == nil {
			if obj, ok := parsed.(map[string]any); ok {
				base = obj
			}
		} else if len(overrides) == 0 {
			return trimmed, nil
		}
	}
	maps.Copy(base, overrides)
	encoded, err := common.Marshal(base)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

func parseStrictSocks5IPv4(raw string, requireAuth bool, allowRootSlash bool) error {
	if raw == "" {
		return newDispatchError("empty proxy")
	}
	for _, r := range raw {
		if unicode.IsSpace(r) {
			return newDispatchError("proxy contains whitespace")
		}
	}
	if strings.ContainsAny(raw, "?#") {
		return newDispatchError("proxy must not include query or fragment")
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if parsed.Scheme != "socks5" && parsed.Scheme != "socks5h" {
		return newDispatchError("invalid proxy scheme")
	}
	host := parsed.Hostname()
	addr, err := netip.ParseAddr(host)
	if err != nil || !addr.Is4() {
		return newDispatchError("proxy host must be IPv4")
	}
	portStr := parsed.Port()
	if portStr == "" {
		return newDispatchError("missing proxy port")
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return newDispatchError("invalid proxy port")
	}
	if allowRootSlash {
		if parsed.Path != "" && parsed.Path != "/" {
			return newDispatchError("invalid proxy path")
		}
	} else if parsed.Path != "" {
		return newDispatchError("invalid proxy path")
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return newDispatchError("proxy query/fragment not allowed")
	}
	if requireAuth {
		if parsed.User == nil {
			return newDispatchError("missing proxy auth")
		}
		password, hasPassword := parsed.User.Password()
		if parsed.User.Username() == "" || !hasPassword || password == "" {
			return newDispatchError("missing proxy username or password")
		}
	}
	return nil
}

func ptrStringValue(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func ptrInt64Value(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

func ptrUintValue(p *uint) uint {
	if p == nil {
		return 0
	}
	return *p
}

func ptrIntValue(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

func isAzureClaudeChannel(channelType int, models string) bool {
	if channelType != constant.ChannelTypeAzure {
		return false
	}
	hasModel := false
	for part := range strings.SplitSeq(models, ",") {
		m := strings.ToLower(strings.TrimSpace(part))
		if m == "" {
			continue
		}
		hasModel = true
		if !strings.HasPrefix(m, "claude-") {
			return false
		}
	}
	return hasModel
}

func effectiveDownstreamChannelType(channelType int, models string) int {
	if isAzureClaudeChannel(channelType, models) {
		return constant.ChannelTypeAnthropic
	}
	return channelType
}

func ensureAnthropicBaseURL(raw string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" {
		return ""
	}
	if strings.HasSuffix(strings.ToLower(trimmed), "/anthropic") {
		return trimmed
	}
	return trimmed + "/anthropic"
}

func isNoahAzureDelivery(downstream string, downstreamGroup string, channelType int) bool {
	if downstream != "noahgrape" {
		return false
	}
	if channelType == constant.ChannelTypeAzure {
		return true
	}
	group := strings.ToLower(strings.TrimSpace(downstreamGroup))
	return group == "azure" || strings.HasPrefix(group, "azure_") || strings.HasPrefix(group, "azure-")
}

func noahAzureDeliveryOverrides(downstream string, downstreamGroup string, channelType int, azureMeta *string) (*int64, *uint) {
	if !isNoahAzureDelivery(downstream, downstreamGroup, channelType) {
		return nil, nil
	}
	tier := model.ParseAzureMinTier(azureMeta)
	if tier == nil || *tier < 3 {
		return nil, nil
	}
	priority := int64(12)
	weight := uint(8)
	if *tier >= 4 {
		weight = 12
	}
	return &priority, &weight
}

// BuildPayload converts a master Channel row into a downstream POST /api/channel/ payload.
func BuildPayload(row *model.Channel, downstreamGroup string, opts BuildPayloadOptions) (map[string]any, error) {
	if row == nil {
		return nil, newDispatchError("master channel missing")
	}
	name := row.Name
	if opts.OverrideName != "" {
		name = opts.OverrideName
	} else {
		name = normalizeChannelName(name, opts.NamePrefix)
	}

	mergedSetting, err := mergeChannelSetting(ptrStringValue(row.Setting), opts.SettingOverrides)
	if err != nil {
		return nil, newDispatchError("无法序列化渠道 setting")
	}

	priority := ptrInt64Value(row.Priority)
	if opts.OverridePriority != nil {
		priority = *opts.OverridePriority
	}
	weight := ptrUintValue(row.Weight)
	if opts.OverrideWeight != nil {
		weight = *opts.OverrideWeight
	}

	modelsField := row.Models
	modelMappingField := ptrStringValue(row.ModelMapping)
	testModelField := ptrStringValue(row.TestModel)
	if opts.ModelWhitelist != nil && opts.ModelWhitelist.Applied {
		if len(opts.ModelWhitelist.AllowedModels) == 0 {
			return nil, newDispatchError("模型白名单过滤后无可用模型，暂不派发")
		}
		allowedSet := make(map[string]bool, len(opts.ModelWhitelist.AllowedModels))
		for _, m := range opts.ModelWhitelist.AllowedModels {
			allowedSet[m] = true
		}
		modelsField = strings.Join(opts.ModelWhitelist.AllowedModels, ",")
		modelMappingField = filterModelMappingByAllowed(modelMappingField, allowedSet)
		if trimmedTest := strings.TrimSpace(testModelField); trimmedTest != "" && !allowedSet[trimmedTest] {
			testModelField = ""
		}
	}

	channelType := row.Type
	baseURL := ptrStringValue(row.BaseURL)
	other := row.Other
	if isAzureClaudeChannel(row.Type, row.Models) {
		channelType = constant.ChannelTypeAnthropic
		baseURL = ensureAnthropicBaseURL(baseURL)
		other = ""
	}

	channelMap := map[string]any{
		"type":                channelType,
		"key":                 row.Key,
		"name":                name,
		"models":              modelsField,
		"group":               downstreamGroup,
		"groups":              []string{downstreamGroup},
		"priority":            priority,
		"weight":              weight,
		"auto_ban":            ptrIntValue(row.AutoBan),
		"max_input_tokens":    0,
		"base_url":            baseURL,
		"other":               other,
		"model_mapping":       modelMappingField,
		"status_code_mapping": ptrStringValue(row.StatusCodeMapping),
		"param_override":      ptrStringValue(row.ParamOverride),
		"test_model":          testModelField,
		"tag":                 "",
		"multi_key_mode":      "random",
		"setting":             mergedSetting,
		"status":              1,
	}

	if opts.ManagedSocks5Proxy {
		var setting map[string]any
		if err := common.UnmarshalJsonStr(mergedSetting, &setting); err != nil || setting == nil {
			return nil, newDispatchError("Noah 自带代理须为 SOCKS5/SOCKS5h IPv4 地址和有效端口，不能带路径、查询或空白")
		}
		proxyStr, ok := setting["proxy"].(string)
		if !ok || parseStrictSocks5IPv4(proxyStr, false, false) != nil {
			return nil, newDispatchError("Noah 自带代理须为 SOCKS5/SOCKS5h IPv4 地址和有效端口，不能带路径、查询或空白")
		}
		cleaned := make(map[string]any, len(setting)+2)
		for k, v := range setting {
			if strings.HasPrefix(k, "security_gateway_") || strings.HasPrefix(k, "socks5_") ||
				k == "mode" || k == "proxy" || k == "proxy_configured" {
				continue
			}
			cleaned[k] = v
		}
		cleaned["mode"] = "managed_socks5"
		cleaned["proxy"] = proxyStr
		encoded, err := common.Marshal(cleaned)
		if err != nil {
			return nil, newDispatchError("无法序列化 Noah 代理设置")
		}
		channelMap["setting"] = string(encoded)
	} else if opts.ClearProxy {
		var setting map[string]any
		if err := common.UnmarshalJsonStr(mergedSetting, &setting); err == nil && setting != nil {
			cleaned := make(map[string]any, len(setting))
			for k, v := range setting {
				if strings.HasPrefix(k, "security_gateway_") || strings.HasPrefix(k, "socks5_") ||
					k == "mode" || k == "proxy" || k == "proxy_configured" {
					continue
				}
				cleaned[k] = v
			}
			encoded, err := common.Marshal(cleaned)
			if err != nil {
				return nil, newDispatchError("无法序列化渠道 setting")
			}
			channelMap["setting"] = string(encoded)
		}
	} else if opts.SecurityGatewayProxy {
		var setting map[string]any
		if err := common.UnmarshalJsonStr(mergedSetting, &setting); err == nil && setting != nil {
			if proxyStr, ok := setting["proxy"].(string); ok && proxyStr != "" {
				delete(setting, "proxy")
				setting["security_gateway_custom_proxy_address"] = proxyStr
				setting["security_gateway_random_egress"] = false
				if _, exists := setting["security_gateway_request_type"]; !exists {
					setting["security_gateway_request_type"] = "distill"
				}
				if _, exists := setting["security_gateway_timeline"]; !exists {
					setting["security_gateway_timeline"] = "SHORT"
				}
				channelMap["mode"] = "security_gateway"
				channelMap["security_gateway_timeline"] = setting["security_gateway_timeline"]
			}
			if encoded, err := common.Marshal(setting); err == nil {
				channelMap["setting"] = string(encoded)
			}
		}
	}

	rpmLimit := max(0, row.GetOtherSettings().RPMLimit)
	if row.OtherSettings != "" {
		var otherObj map[string]any
		if err := common.UnmarshalJsonStr(row.OtherSettings, &otherObj); err == nil && otherObj != nil {
			_, hadRPMKey := otherObj["rpm_limit"]
			if opts.RPMFormat == DownstreamRPMFormatBrivio && rpmLimit > 0 {
				otherObj["rpm_limit"] = rpmLimit
				if encoded, encErr := common.Marshal(otherObj); encErr == nil {
					channelMap["settings"] = string(encoded)
				} else {
					channelMap["settings"] = row.OtherSettings
				}
			} else if hadRPMKey {
				delete(otherObj, "rpm_limit")
				if len(otherObj) > 0 {
					if encoded, encErr := common.Marshal(otherObj); encErr == nil {
						channelMap["settings"] = string(encoded)
					} else {
						channelMap["settings"] = row.OtherSettings
					}
				}
			} else {
				channelMap["settings"] = row.OtherSettings
			}
		} else {
			channelMap["settings"] = row.OtherSettings
		}
	}
	if rpmLimit > 0 {
		switch opts.RPMFormat {
		case DownstreamRPMFormatNoah:
			channelMap["rpm_limit"] = rpmLimit
		case DownstreamRPMFormatMan:
			channelMap["rpm"] = rpmLimit
		}
	}
	if row.Type == 1 || row.Type == 41 {
		channelMap["openai_organization"] = ptrStringValue(row.OpenAIOrganization)
	}

	payload := map[string]any{
		"mode":    "single",
		"channel": channelMap,
	}

	if opts.SupplierSecurityGateway {
		var setting map[string]any
		currentSetting, _ := channelMap["setting"].(string)
		if err := common.UnmarshalJsonStr(currentSetting, &setting); err != nil || setting == nil {
			return nil, newDispatchError("man 安全网关配置必须是 JSON 对象")
		}
		proxyStr := ""
		if rawProxy, exists := setting["proxy"]; exists && rawProxy != nil {
			s, ok := rawProxy.(string)
			if !ok {
				return nil, newDispatchError("man 自带出口须为带用户名密码的 SOCKS5/SOCKS5h IPv4 地址和有效端口")
			}
			proxyStr = s
		}
		if proxyStr != "" {
			if err := parseStrictSocks5IPv4(proxyStr, true, true); err != nil {
				return nil, newDispatchError("man 自带出口须为带用户名密码的 SOCKS5/SOCKS5h IPv4 地址和有效端口")
			}
		}
		cleaned := make(map[string]any, len(setting)+1)
		for k, v := range setting {
			if strings.HasPrefix(k, "security_gateway_") || strings.HasPrefix(k, "socks5_") ||
				k == "mode" || k == "proxy" || k == "proxy_configured" {
				continue
			}
			cleaned[k] = v
		}
		cleaned["proxy"] = ""
		encoded, err := common.Marshal(cleaned)
		if err != nil {
			return nil, newDispatchError("无法序列化 man 安全网关配置")
		}
		channelMap["setting"] = string(encoded)
		delete(channelMap, "mode")
		delete(channelMap, "security_gateway_timeline")

		gwMode := "random"
		if proxyStr != "" {
			gwMode = "custom"
		}
		payload["security_gateway"] = map[string]any{
			"mode":           gwMode,
			"request_type":   "distill",
			"request_region": "intl",
			"proxy_address":  proxyStr,
			"static":         false,
			"timeline":       "SHORT",
		}
		payload["request_id"] = uuid.NewSHA1(uuid.NameSpaceURL, []byte(fmt.Sprintf("man:%s:%s", name, downstreamGroup))).String()
	}

	return payload, nil
}
