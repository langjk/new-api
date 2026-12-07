package system_setting

import (
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/setting/config"
)

const (
	ChannelCreatePolicyOptionPrefix = "channel_create_policy."
	ChannelCreatePolicyProvidersKey = "channel_create_policy.providers"
	ChannelCreatePolicyMaxBatchKey  = "channel_create_policy.max_batch_size"
	// ChannelCreatePolicyMaxSubAccountsKey caps how many supplier
	// sub-accounts one top-level supplier may own.
	ChannelCreatePolicyMaxSubAccountsKey = "channel_create_policy.max_sub_accounts"

	DefaultChannelCreateMaxBatchSize = 100
	MaxChannelCreateMaxBatchSize     = 1000
	DefaultMaxSubAccounts            = 10
	MaxMaxSubAccounts                = 1000
)

type ChannelBaseURLMode string

const (
	ChannelBaseURLOptional  ChannelBaseURLMode = "optional"
	ChannelBaseURLRequired  ChannelBaseURLMode = "required"
	ChannelBaseURLForbidden ChannelBaseURLMode = "forbidden"
)

type ChannelProviderPolicy struct {
	Type           int                `json:"type"`
	BaseURLMode    ChannelBaseURLMode `json:"base_url_mode"`
	AllowedDomains []string           `json:"allowed_domains"`
}

type ChannelCreatePolicySetting struct {
	Providers      []ChannelProviderPolicy `json:"providers"`
	MaxBatchSize   int                     `json:"max_batch_size"`
	MaxSubAccounts int                     `json:"max_sub_accounts"`
}

func DefaultChannelCreatePolicy() ChannelCreatePolicySetting {
	return ChannelCreatePolicySetting{
		MaxBatchSize:   DefaultChannelCreateMaxBatchSize,
		MaxSubAccounts: DefaultMaxSubAccounts,
		Providers: []ChannelProviderPolicy{
			{
				Type:           constant.ChannelTypeOpenAI,
				BaseURLMode:    ChannelBaseURLOptional,
				AllowedDomains: []string{"api.openai.com"},
			},
			{
				Type:        constant.ChannelTypeAzure,
				BaseURLMode: ChannelBaseURLRequired,
				AllowedDomains: []string{
					"openai.azure.com",
					"services.ai.azure.com",
					"cognitiveservices.azure.com",
					"azure.com",
					"azure.cn",
					"microsoft.com",
				},
			},
			{
				Type:        constant.ChannelTypeAnthropic,
				BaseURLMode: ChannelBaseURLOptional,
				AllowedDomains: []string{
					"api.anthropic.com",
					"services.ai.azure.com",
					"azure.com",
					"azure.cn",
				},
			},
			{
				Type:           constant.ChannelTypeGemini,
				BaseURLMode:    ChannelBaseURLOptional,
				AllowedDomains: []string{"generativelanguage.googleapis.com"},
			},
			{
				Type:           constant.ChannelTypeAws,
				BaseURLMode:    ChannelBaseURLForbidden,
				AllowedDomains: []string{},
			},
			{
				Type:           constant.ChannelTypeVertexAi,
				BaseURLMode:    ChannelBaseURLForbidden,
				AllowedDomains: []string{},
			},
		},
	}
}

var channelCreatePolicySetting = DefaultChannelCreatePolicy()

func init() {
	config.GlobalConfig.Register("channel_create_policy", &channelCreatePolicySetting)
}

func cloneChannelCreatePolicy(src ChannelCreatePolicySetting) ChannelCreatePolicySetting {
	providers := make([]ChannelProviderPolicy, len(src.Providers))
	for i, p := range src.Providers {
		domains := make([]string, len(p.AllowedDomains))
		copy(domains, p.AllowedDomains)
		providers[i] = ChannelProviderPolicy{
			Type:           p.Type,
			BaseURLMode:    p.BaseURLMode,
			AllowedDomains: domains,
		}
	}
	maxBatch := src.MaxBatchSize
	if maxBatch < 1 {
		maxBatch = DefaultChannelCreateMaxBatchSize
	} else if maxBatch > MaxChannelCreateMaxBatchSize {
		maxBatch = MaxChannelCreateMaxBatchSize
	}
	return ChannelCreatePolicySetting{
		Providers:      providers,
		MaxBatchSize:   maxBatch,
		MaxSubAccounts: min(max(src.MaxSubAccounts, 0), MaxMaxSubAccounts),
	}
}

func GetChannelCreatePolicySetting() ChannelCreatePolicySetting {
	common.OptionMapRWMutex.RLock()
	cfg := cloneChannelCreatePolicy(channelCreatePolicySetting)
	common.OptionMapRWMutex.RUnlock()
	return cfg
}

// SetChannelCreatePolicySetting replaces the in-memory channel creation policy (used in tests).
func SetChannelCreatePolicySetting(cfg ChannelCreatePolicySetting) {
	common.OptionMapRWMutex.Lock()
	channelCreatePolicySetting = cloneChannelCreatePolicy(cfg)
	common.OptionMapRWMutex.Unlock()
}

func (s ChannelCreatePolicySetting) FindProvider(channelType int) (ChannelProviderPolicy, bool) {
	for _, p := range s.Providers {
		if p.Type == channelType {
			return p, true
		}
	}
	return ChannelProviderPolicy{}, false
}

// IsChannelTypeConfigurableForNonRoot reports whether root may whitelist channelType
// in the non-root channel creation policy.
func IsChannelTypeConfigurableForNonRoot(channelType int) bool {
	if channelType <= 0 || channelType >= constant.ChannelTypeDummy {
		return false
	}
	switch channelType {
	case constant.ChannelTypeCustom,
		constant.ChannelTypeAdvancedCustom,
		constant.ChannelTypeTaskPlugin:
		return false
	}
	_, known := constant.ChannelTypeNames[channelType]
	return known
}

// NormalizeDomainSuffixRule normalizes a domain suffix rule (including legacy
// regex-escaped dots like `openai\.azure\.com` or leading `*.`) into a clean
// lowercase DNS suffix and validates its syntax.
func NormalizeDomainSuffixRule(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	s = strings.ReplaceAll(s, `\.`, ".")
	s = strings.ToLower(s)
	s = strings.TrimPrefix(s, "*.")
	s = strings.TrimPrefix(s, ".")
	s = strings.TrimSuffix(s, ".")
	if s == "" {
		return "", common.NewMessage("Domain suffix rule cannot be empty")
	}
	if net.ParseIP(s) != nil {
		return "", common.NewMessage("Domain suffix rule must be a domain name, not an IP address: {{domain}}", map[string]any{"domain": raw})
	}
	if strings.ContainsAny(s, " \t\r\n/\\:@?*#[]") {
		return "", common.NewMessage("Invalid domain suffix rule: {{domain}}", map[string]any{"domain": raw})
	}
	labels := strings.Split(s, ".")
	if len(labels) < 2 {
		return "", common.NewMessage("Domain suffix rule must include at least two labels: {{domain}}", map[string]any{"domain": raw})
	}
	for _, label := range labels {
		if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return "", common.NewMessage("Invalid domain suffix rule: {{domain}}", map[string]any{"domain": raw})
		}
		for i := range len(label) {
			ch := label[i]
			if !((ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '-') {
				return "", common.NewMessage("Invalid domain suffix rule: {{domain}}", map[string]any{"domain": raw})
			}
		}
	}
	return s, nil
}

// MatchAllowedDomainSuffix reports whether host matches at least one normalized
// domain suffix rule (exact domain or subdomain match, never substring match).
func MatchAllowedDomainSuffix(host string, allowedDomains []string) bool {
	normalizedHost := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if normalizedHost == "" || net.ParseIP(normalizedHost) != nil {
		return false
	}
	for _, rawRule := range allowedDomains {
		suffix, err := NormalizeDomainSuffixRule(rawRule)
		if err != nil {
			continue
		}
		if normalizedHost == suffix || strings.HasSuffix(normalizedHost, "."+suffix) {
			return true
		}
	}
	return false
}

func NormalizeChannelProviderPolicies(raw []ChannelProviderPolicy) ([]ChannelProviderPolicy, error) {
	seen := make(map[int]struct{}, len(raw))
	normalized := make([]ChannelProviderPolicy, 0, len(raw))
	for _, item := range raw {
		if !IsChannelTypeConfigurableForNonRoot(item.Type) {
			return nil, common.NewMessage("Channel type {{type}} cannot be added to the non-root allowlist", map[string]any{"type": item.Type})
		}
		if _, dup := seen[item.Type]; dup {
			return nil, common.NewMessage("Duplicate channel type {{type}} in channel creation policy", map[string]any{"type": item.Type})
		}
		seen[item.Type] = struct{}{}

		mode := ChannelBaseURLMode(strings.ToLower(strings.TrimSpace(string(item.BaseURLMode))))
		switch mode {
		case ChannelBaseURLOptional, ChannelBaseURLRequired, ChannelBaseURLForbidden:
		default:
			return nil, common.NewMessage("Invalid Base URL mode for channel type {{type}}", map[string]any{"type": item.Type})
		}

		domains := make([]string, 0, len(item.AllowedDomains))
		if mode != ChannelBaseURLForbidden {
			for _, rawDomain := range item.AllowedDomains {
				trimmed := strings.TrimSpace(rawDomain)
				if trimmed == "" {
					continue
				}
				d, err := NormalizeDomainSuffixRule(trimmed)
				if err != nil {
					return nil, err
				}
				if !slices.Contains(domains, d) {
					domains = append(domains, d)
				}
			}
			if len(domains) == 0 {
				return nil, common.NewMessage("At least one allowed domain suffix is required for channel type {{type}}", map[string]any{"type": item.Type})
			}
		}

		normalized = append(normalized, ChannelProviderPolicy{
			Type:           item.Type,
			BaseURLMode:    mode,
			AllowedDomains: domains,
		})
	}
	return normalized, nil
}

func ValidateChannelCreatePolicyOption(key, value string) error {
	switch key {
	case ChannelCreatePolicyMaxBatchKey:
		n, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || n < 1 || n > MaxChannelCreateMaxBatchSize {
			return fmt.Errorf("channel create policy max batch size must be between 1 and %d", MaxChannelCreateMaxBatchSize)
		}
		return nil
	case ChannelCreatePolicyMaxSubAccountsKey:
		n, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || n < 0 || n > MaxMaxSubAccounts {
			return fmt.Errorf("channel create policy max sub-accounts must be between 0 and %d", MaxMaxSubAccounts)
		}
		return nil
	case ChannelCreatePolicyProvidersKey:
		var providers []ChannelProviderPolicy
		if err := common.UnmarshalJsonStr(value, &providers); err != nil {
			return common.NewMessage("Invalid channel creation policy JSON: {{error}}", map[string]any{"error": err.Error()})
		}
		_, err := NormalizeChannelProviderPolicies(providers)
		return err
	default:
		return nil
	}
}
