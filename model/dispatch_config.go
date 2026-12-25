package model

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const DispatchConfigOption = "DispatchConfig"

var (
	ErrDispatchConfigInvalid  = errors.New("Invalid dispatcher configuration")
	ErrDispatchConfigConflict = errors.New("Dispatcher configuration changed. Reload before saving")
)

type DispatchDownstreamConfig struct {
	Name            string           `json:"name"`
	BaseURL         string           `json:"base_url"`
	AuthMode        string           `json:"auth_mode"` // token | bearer | cookie
	Token           string           `json:"token,omitempty"`
	TokenConfigured bool             `json:"token_configured,omitempty"`
	UserID          string           `json:"user_id"`
	SendUserHeader  bool             `json:"send_user_header"`
	Enabled         bool             `json:"enabled"`
	Proxy           string           `json:"proxy"`
	Overrides       map[string]any   `json:"overrides,omitempty"`
	ModelWhitelists map[int][]string `json:"model_whitelists,omitempty"`
	StatisticsMode  string           `json:"statistics_mode"` // data | log_stat | none
}

type DispatchExactRoute struct {
	MatchGroup      string `json:"match_group"`
	Downstream      string `json:"downstream"`
	DownstreamGroup string `json:"downstream_group"`
}

type DispatchRoute struct {
	MatchGroup      string `json:"match_group"`
	Downstream      string `json:"downstream"`
	DownstreamGroup string `json:"downstream_group"`
}

type DispatchConfig struct {
	Revision                     string                     `json:"revision"`
	Enabled                      bool                       `json:"enabled"`
	PollIntervalSeconds          int                        `json:"poll_interval_seconds"`
	DeliveryBatch                int                        `json:"delivery_batch"`
	RetryMaxAttempts             int                        `json:"retry_max_attempts"`
	RetryBaseDelaySeconds        int                        `json:"retry_base_delay_seconds"`
	RetryMaxDelaySeconds         int                        `json:"retry_max_delay_seconds"`
	IdempotencyNameCheck         bool                       `json:"idempotency_name_check"`
	UsageSyncEnabled             bool                       `json:"usage_sync_enabled"`
	UsageSyncIntervalSeconds     int                        `json:"usage_sync_interval_seconds"`
	UsageDeadHandling            bool                       `json:"usage_dead_handling"`
	UsageDeadGroup               string                     `json:"usage_dead_group"`
	DispatchInfoEnabled          bool                       `json:"dispatch_info_enabled"`
	QuotaPerUnit                 int64                      `json:"quota_per_unit"`
	GroupSyncEnabled             bool                       `json:"group_sync_enabled"`
	GroupSyncIntervalSeconds     int                        `json:"group_sync_interval_seconds"`
	GroupSyncDefaultRatio        float64                    `json:"group_sync_default_ratio"`
	GroupSyncSkip                []string                   `json:"group_sync_skip"`
	AzureSyncEnabled             bool                       `json:"azure_sync_enabled"`
	AzureSyncIntervalSeconds     int                        `json:"azure_sync_interval_seconds"`
	OpenAISyncEnabled            bool                       `json:"openai_sync_enabled"`
	OpenAISyncIntervalSeconds    int                        `json:"openai_sync_interval_seconds"`
	AzureDefaultAPIVersion       string                     `json:"azure_default_api_version"`
	AzureGuardEnabled            bool                       `json:"azure_guard_enabled"`
	AzureGuardKeyword            string                     `json:"azure_guard_keyword"`
	AzureGuardMinTier            int                        `json:"azure_guard_min_tier"`
	DashboardSyncEnabled         bool                       `json:"dashboard_sync_enabled"`
	DashboardSyncIntervalSeconds int                        `json:"dashboard_sync_interval_seconds"`
	RoutingMode                  string                     `json:"routing_mode"` // prefix | exact
	RouteSeparator               string                     `json:"route_separator"`
	RoutePrefixes                map[string]string          `json:"route_prefixes"`
	RouteDirect                  map[string]string          `json:"route_direct"`
	RouteType                    map[int]string             `json:"route_type"`
	Routes                       []DispatchExactRoute       `json:"routes"`
	UnmatchedPolicy              string                     `json:"unmatched_policy"` // skip | error
	TransformNamePrefix          string                     `json:"transform_name_prefix"`
	ModelWhitelists              map[int][]string           `json:"model_whitelists"`
	Downstreams                  []DispatchDownstreamConfig `json:"downstreams"`
}

func DefaultDispatchConfig() DispatchConfig {
	return DispatchConfig{
		Enabled:                      false,
		PollIntervalSeconds:          5,
		DeliveryBatch:                200,
		RetryMaxAttempts:             8,
		RetryBaseDelaySeconds:        5,
		RetryMaxDelaySeconds:         1800,
		IdempotencyNameCheck:         true,
		UsageSyncEnabled:             true,
		UsageSyncIntervalSeconds:     300,
		UsageDeadHandling:            true,
		UsageDeadGroup:               "已死",
		DispatchInfoEnabled:          true,
		QuotaPerUnit:                 500000,
		GroupSyncEnabled:             false,
		GroupSyncIntervalSeconds:     86400,
		GroupSyncDefaultRatio:        1,
		GroupSyncSkip:                []string{},
		AzureSyncEnabled:             true,
		AzureSyncIntervalSeconds:     21600,
		OpenAISyncEnabled:            true,
		OpenAISyncIntervalSeconds:    21600,
		AzureDefaultAPIVersion:       "2025-04-01-preview",
		AzureGuardEnabled:            false,
		AzureGuardKeyword:            "高等级",
		AzureGuardMinTier:            5,
		DashboardSyncEnabled:         true,
		DashboardSyncIntervalSeconds: 300,
		RoutingMode:                  "prefix",
		RouteSeparator:               "-",
		RoutePrefixes:                map[string]string{},
		RouteDirect:                  map[string]string{},
		RouteType:                    map[int]string{},
		Routes:                       []DispatchExactRoute{},
		UnmatchedPolicy:              "skip",
		TransformNamePrefix:          "mang-",
		ModelWhitelists:              map[int][]string{},
		Downstreams:                  []DispatchDownstreamConfig{},
	}
}

func normalizeDispatchConfigDefaults(cfg *DispatchConfig) {
	if cfg.PollIntervalSeconds <= 0 {
		cfg.PollIntervalSeconds = 5
	}
	if cfg.DeliveryBatch <= 0 {
		cfg.DeliveryBatch = 200
	}
	if cfg.RetryMaxAttempts <= 0 {
		cfg.RetryMaxAttempts = 8
	}
	if cfg.RetryBaseDelaySeconds <= 0 {
		cfg.RetryBaseDelaySeconds = 5
	}
	if cfg.RetryMaxDelaySeconds <= 0 {
		cfg.RetryMaxDelaySeconds = 1800
	}
	if cfg.UsageSyncIntervalSeconds <= 0 {
		cfg.UsageSyncIntervalSeconds = 300
	}
	if cfg.QuotaPerUnit <= 0 {
		cfg.QuotaPerUnit = 500000
	}
	if cfg.GroupSyncIntervalSeconds <= 0 {
		cfg.GroupSyncIntervalSeconds = 86400
	}
	if cfg.GroupSyncDefaultRatio <= 0 {
		cfg.GroupSyncDefaultRatio = 1
	}
	if cfg.AzureSyncIntervalSeconds <= 0 {
		cfg.AzureSyncIntervalSeconds = 21600
	}
	if cfg.OpenAISyncIntervalSeconds <= 0 {
		cfg.OpenAISyncIntervalSeconds = 21600
	}
	if strings.TrimSpace(cfg.AzureDefaultAPIVersion) == "" {
		cfg.AzureDefaultAPIVersion = "2025-04-01-preview"
	}
	if cfg.AzureGuardMinTier <= 0 {
		cfg.AzureGuardMinTier = 5
	}
	if cfg.DashboardSyncIntervalSeconds <= 0 {
		cfg.DashboardSyncIntervalSeconds = 300
	}
	if cfg.RoutingMode == "" {
		cfg.RoutingMode = "prefix"
	}
	if cfg.RouteSeparator == "" {
		cfg.RouteSeparator = "-"
	}
	if cfg.UnmatchedPolicy == "" {
		cfg.UnmatchedPolicy = "skip"
	}
	if cfg.GroupSyncSkip == nil {
		cfg.GroupSyncSkip = []string{}
	}
	if cfg.RoutePrefixes == nil {
		cfg.RoutePrefixes = map[string]string{}
	}
	if cfg.RouteDirect == nil {
		cfg.RouteDirect = map[string]string{}
	}
	if cfg.RouteType == nil {
		cfg.RouteType = map[int]string{}
	}
	if cfg.Routes == nil {
		cfg.Routes = []DispatchExactRoute{}
	}
	if cfg.ModelWhitelists == nil {
		cfg.ModelWhitelists = map[int][]string{}
	}
	if cfg.Downstreams == nil {
		cfg.Downstreams = []DispatchDownstreamConfig{}
	}
}

func validateDispatchConfig(cfg *DispatchConfig) error {
	normalizeDispatchConfigDefaults(cfg)
	if len(cfg.Revision) > 36 {
		return ErrDispatchConfigInvalid
	}
	if cfg.PollIntervalSeconds < 1 || cfg.PollIntervalSeconds > 3600 ||
		cfg.DeliveryBatch < 1 || cfg.DeliveryBatch > 1000 ||
		cfg.RetryMaxAttempts < 1 || cfg.RetryMaxAttempts > 100 ||
		cfg.RetryBaseDelaySeconds < 1 || cfg.RetryBaseDelaySeconds > 86400 ||
		cfg.RetryMaxDelaySeconds < cfg.RetryBaseDelaySeconds || cfg.RetryMaxDelaySeconds > 86400*7 ||
		cfg.UsageSyncIntervalSeconds < 10 || cfg.UsageSyncIntervalSeconds > 86400 ||
		cfg.GroupSyncIntervalSeconds < 60 || cfg.GroupSyncIntervalSeconds > 86400*30 ||
		cfg.AzureSyncIntervalSeconds < 60 || cfg.AzureSyncIntervalSeconds > 86400*30 ||
		cfg.OpenAISyncIntervalSeconds < 60 || cfg.OpenAISyncIntervalSeconds > 86400*30 ||
		cfg.DashboardSyncIntervalSeconds < 30 || cfg.DashboardSyncIntervalSeconds > 86400 ||
		cfg.AzureGuardMinTier < 1 || cfg.AzureGuardMinTier > 6 {
		return ErrDispatchConfigInvalid
	}
	if cfg.RoutingMode != "prefix" && cfg.RoutingMode != "exact" {
		return ErrDispatchConfigInvalid
	}
	if cfg.UnmatchedPolicy != "skip" && cfg.UnmatchedPolicy != "error" {
		return ErrDispatchConfigInvalid
	}
	if len(cfg.Downstreams) > 100 {
		return ErrDispatchConfigInvalid
	}

	downstreamNames := make(map[string]bool, len(cfg.Downstreams))
	for i := range cfg.Downstreams {
		ds := &cfg.Downstreams[i]
		ds.Name = strings.TrimSpace(ds.Name)
		ds.BaseURL = strings.TrimRight(strings.TrimSpace(ds.BaseURL), "/")
		ds.AuthMode = strings.TrimSpace(ds.AuthMode)
		if ds.AuthMode == "" {
			ds.AuthMode = "token"
		}
		ds.StatisticsMode = strings.TrimSpace(ds.StatisticsMode)
		if ds.StatisticsMode == "" {
			ds.StatisticsMode = "data"
		}
		ds.UserID = strings.TrimSpace(ds.UserID)
		ds.Proxy = strings.TrimSpace(ds.Proxy)
		if ds.Name == "" || ds.Name == "-" || len(ds.Name) > 64 || downstreamNames[ds.Name] {
			return ErrDispatchConfigInvalid
		}
		downstreamNames[ds.Name] = true
		parsedURL, err := url.Parse(ds.BaseURL)
		if err != nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") || parsedURL.Host == "" {
			return ErrDispatchConfigInvalid
		}
		if ds.AuthMode != "token" && ds.AuthMode != "bearer" && ds.AuthMode != "cookie" {
			return ErrDispatchConfigInvalid
		}
		if ds.StatisticsMode != "data" && ds.StatisticsMode != "log_stat" && ds.StatisticsMode != "none" {
			return ErrDispatchConfigInvalid
		}
		if ds.Proxy != "" {
			parsedProxy, err := common.ParseProxyURLStrict(ds.Proxy)
			if err != nil || parsedProxy == nil {
				return ErrDispatchConfigInvalid
			}
		}
		if ds.ModelWhitelists != nil {
			normalizedDSWhitelists, err := normalizeModelWhitelists(ds.ModelWhitelists, true)
			if err != nil {
				return err
			}
			ds.ModelWhitelists = normalizedDSWhitelists
		}
		ds.TokenConfigured = ds.Token != ""
	}

	normalizedGlobalWhitelists, err := normalizeModelWhitelists(cfg.ModelWhitelists, false)
	if err != nil {
		return err
	}
	cfg.ModelWhitelists = normalizedGlobalWhitelists

	for prefix, dsName := range cfg.RoutePrefixes {
		if strings.TrimSpace(prefix) == "" || !downstreamNames[dsName] {
			return ErrDispatchConfigInvalid
		}
	}
	for i := range cfg.Routes {
		cfg.Routes[i].MatchGroup = strings.TrimSpace(cfg.Routes[i].MatchGroup)
		cfg.Routes[i].Downstream = strings.TrimSpace(cfg.Routes[i].Downstream)
		cfg.Routes[i].DownstreamGroup = strings.TrimSpace(cfg.Routes[i].DownstreamGroup)
		if cfg.Routes[i].MatchGroup == "" || !downstreamNames[cfg.Routes[i].Downstream] || cfg.Routes[i].DownstreamGroup == "" {
			return ErrDispatchConfigInvalid
		}
	}
	if cfg.Enabled && cfg.RoutingMode == "prefix" && len(cfg.Downstreams) > 0 && len(cfg.RoutePrefixes) == 0 {
		return ErrDispatchConfigInvalid
	}
	return nil
}

// GetDispatchConfig loads the persisted configuration including credentials for
// server-side execution. Never serialize its result directly to a browser.
func GetDispatchConfig() (DispatchConfig, error) {
	cfg := DefaultDispatchConfig()
	var option Option
	err := DB.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)}).
		Where(&Option{Key: DispatchConfigOption}).First(&option).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	if option.Value != "" {
		if err := common.UnmarshalJsonStr(option.Value, &cfg); err != nil {
			return cfg, err
		}
	}
	normalizeDispatchConfigDefaults(&cfg)
	for i := range cfg.Downstreams {
		cfg.Downstreams[i].TokenConfigured = cfg.Downstreams[i].Token != ""
	}
	return cfg, nil
}

// RedactDispatchConfig returns a copy safe for Root UI inspection: tokens are
// removed while TokenConfigured indicates whether a credential is stored.
func RedactDispatchConfig(cfg DispatchConfig) DispatchConfig {
	redacted := cfg
	redacted.ModelWhitelists = cloneModelWhitelists(cfg.ModelWhitelists)
	redacted.Downstreams = make([]DispatchDownstreamConfig, len(cfg.Downstreams))
	for i, ds := range cfg.Downstreams {
		ds.TokenConfigured = ds.Token != ""
		ds.Token = ""
		if ds.ModelWhitelists != nil {
			ds.ModelWhitelists = cloneModelWhitelists(ds.ModelWhitelists)
		}
		redacted.Downstreams[i] = ds
	}
	return redacted
}

// SaveDispatchConfig persists configuration with optimistic revision locking.
// When preserveMissingTokens is true, an empty Token for an existing downstream
// retains its previously stored secret so browser edits don't have to re-send it.
func SaveDispatchConfig(cfg DispatchConfig, preserveMissingTokens bool) (DispatchConfig, error) {
	var saved DispatchConfig
	err := DB.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)}).Transaction(func(tx *gorm.DB) error {
		var option Option
		if err := tx.Where(&Option{Key: DispatchConfigOption}).FirstOrCreate(&option, Option{Key: DispatchConfigOption}).Error; err != nil {
			return err
		}
		current := DefaultDispatchConfig()
		if option.Value != "" {
			if err := common.UnmarshalJsonStr(option.Value, &current); err != nil {
				return err
			}
		}
		if cfg.Revision != current.Revision {
			return ErrDispatchConfigConflict
		}
		if preserveMissingTokens {
			existingByName := make(map[string]DispatchDownstreamConfig, len(current.Downstreams))
			for _, ds := range current.Downstreams {
				existingByName[ds.Name] = ds
			}
			for i := range cfg.Downstreams {
				if cfg.Downstreams[i].Token == "" && cfg.Downstreams[i].TokenConfigured {
					existing, ok := existingByName[cfg.Downstreams[i].Name]
					if !ok || existing.Token == "" {
						continue
					}
					savedBaseURL := strings.TrimRight(strings.TrimSpace(existing.BaseURL), "/")
					nextBaseURL := strings.TrimRight(strings.TrimSpace(cfg.Downstreams[i].BaseURL), "/")
					savedProxy := strings.TrimSpace(existing.Proxy)
					nextProxy := strings.TrimSpace(cfg.Downstreams[i].Proxy)
					savedAuthMode := strings.TrimSpace(existing.AuthMode)
					if savedAuthMode == "" {
						savedAuthMode = "token"
					}
					nextAuthMode := strings.TrimSpace(cfg.Downstreams[i].AuthMode)
					if nextAuthMode == "" {
						nextAuthMode = "token"
					}
					if nextBaseURL != savedBaseURL || nextProxy != savedProxy || nextAuthMode != savedAuthMode {
						return fmt.Errorf("%w: token is required when changing downstream base_url, proxy, or auth_mode", ErrDispatchConfigInvalid)
					}
					cfg.Downstreams[i].Token = existing.Token
				}
			}
		}
		if err := validateDispatchConfig(&cfg); err != nil {
			return err
		}
		cfg.Revision = uuid.NewString()
		encoded, err := common.Marshal(cfg)
		if err != nil {
			return err
		}
		result := tx.Model(&Option{}).Where(&Option{Key: DispatchConfigOption}).
			Where("value = ?", option.Value).Update("value", string(encoded))
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrDispatchConfigConflict
		}
		saved = cfg
		return nil
	})
	return saved, err
}

func (c *DispatchConfig) DownstreamMap() map[string]DispatchDownstreamConfig {
	out := make(map[string]DispatchDownstreamConfig, len(c.Downstreams))
	for _, ds := range c.Downstreams {
		out[ds.Name] = ds
	}
	return out
}

func (c *DispatchConfig) EnabledDownstreamNames() []string {
	names := make([]string, 0, len(c.Downstreams))
	for _, ds := range c.Downstreams {
		if ds.Enabled {
			names = append(names, ds.Name)
		}
	}
	return names
}

func (c *DispatchConfig) ResolveEffective(eff string, matchLabel string) (DispatchRoute, bool) {
	if c.RouteSeparator == "" {
		return DispatchRoute{}, false
	}
	prefix, suffix, ok := strings.Cut(eff, c.RouteSeparator)
	if !ok || suffix == "" {
		return DispatchRoute{}, false
	}
	ds, exists := c.RoutePrefixes[prefix]
	if !exists || ds == "" {
		return DispatchRoute{}, false
	}
	return DispatchRoute{
		MatchGroup:      matchLabel,
		Downstream:      ds,
		DownstreamGroup: suffix,
	}, true
}

func (c *DispatchConfig) BlockedByTierGuard(route DispatchRoute, channelType int, azureTier *int) bool {
	if !c.AzureGuardEnabled || channelType != 3 {
		return false
	}
	if c.AzureGuardKeyword == "" || !strings.Contains(route.DownstreamGroup, c.AzureGuardKeyword) {
		return false
	}
	return azureTier == nil || *azureTier < c.AzureGuardMinTier
}

func (c *DispatchConfig) RoutesFor(groupField string, channelType int, azureTier *int, applyGuard bool) []DispatchRoute {
	groups := splitTrimCSV(groupField)
	if c.UsageDeadGroup != "" && slices.Contains(groups, c.UsageDeadGroup) {
		return nil
	}
	var out []DispatchRoute
	if c.RoutingMode == "prefix" {
		type targetKey struct {
			ds string
			g  string
		}
		seen := make(map[targetKey]bool)
		for _, g := range groups {
			eff := g
			if mapped, ok := c.RouteDirect[g]; ok && mapped != "" {
				eff = mapped
			}
			route, ok := c.ResolveEffective(eff, g)
			if !ok {
				continue
			}
			key := targetKey{ds: route.Downstream, g: route.DownstreamGroup}
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, route)
		}
	} else {
		for _, r := range c.Routes {
			if slices.Contains(groups, r.MatchGroup) {
				out = append(out, DispatchRoute{
					MatchGroup:      r.MatchGroup,
					Downstream:      r.Downstream,
					DownstreamGroup: r.DownstreamGroup,
				})
			}
		}
	}
	if !applyGuard {
		return out
	}
	filtered := make([]DispatchRoute, 0, len(out))
	for _, r := range out {
		if !c.BlockedByTierGuard(r, channelType, azureTier) {
			filtered = append(filtered, r)
		}
	}
	return filtered
}

func (c *DispatchConfig) PrefixForDownstream(downstream string) (string, bool) {
	// Deterministic selection when multiple prefixes map to one downstream.
	prefixes := make([]string, 0, len(c.RoutePrefixes))
	for p, ds := range c.RoutePrefixes {
		if ds == downstream {
			prefixes = append(prefixes, p)
		}
	}
	if len(prefixes) == 0 {
		return "", false
	}
	slices.Sort(prefixes)
	return prefixes[0], true
}

func splitTrimCSV(s string) []string {
	var out []string
	for part := range strings.SplitSeq(s, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func normalizeModelWhitelistEntries(raw []string) []string {
	if len(raw) == 0 {
		return []string{}
	}
	seen := make(map[string]bool, len(raw))
	out := make([]string, 0, len(raw))
	for _, entry := range raw {
		trimmed := strings.TrimSpace(entry)
		if trimmed == "" || seen[trimmed] {
			continue
		}
		seen[trimmed] = true
		out = append(out, trimmed)
	}
	return out
}

func normalizeModelWhitelists(raw map[int][]string, preserveEmptyKeys bool) (map[int][]string, error) {
	out := make(map[int][]string, len(raw))
	for channelType, models := range raw {
		if channelType <= 0 || channelType >= constant.ChannelTypeDummy {
			return nil, ErrDispatchConfigInvalid
		}
		if _, ok := constant.ChannelTypeNames[channelType]; !ok {
			return nil, ErrDispatchConfigInvalid
		}
		normalized := normalizeModelWhitelistEntries(models)
		if len(normalized) == 0 && !preserveEmptyKeys {
			continue
		}
		out[channelType] = normalized
	}
	if len(out) == 0 && preserveEmptyKeys {
		return nil, nil
	}
	return out, nil
}

func cloneModelWhitelists(src map[int][]string) map[int][]string {
	if src == nil {
		return map[int][]string{}
	}
	out := make(map[int][]string, len(src))
	for k, v := range src {
		if v == nil {
			out[k] = []string{}
			continue
		}
		out[k] = slices.Clone(v)
	}
	return out
}

type ModelWhitelistResolution struct {
	Active bool
	Source string // "downstream" | "global" | ""
	Models []string
}

type ModelWhitelistFilterResult struct {
	Applied        bool
	Source         string // "downstream" | "global" | ""
	ChannelType    int
	OriginalModels []string
	AllowedModels  []string
	FilteredModels []string
}

// ResolveModelWhitelist resolves the effective model whitelist for a downstream
// target and channel type. A downstream override for channelType takes precedence
// over the global list; an explicit empty override disables filtering for that
// downstream and channel type.
func (c *DispatchConfig) ResolveModelWhitelist(downstream string, channelType int) ModelWhitelistResolution {
	for _, ds := range c.Downstreams {
		if ds.Name != downstream {
			continue
		}
		if ds.ModelWhitelists != nil {
			if list, exists := ds.ModelWhitelists[channelType]; exists {
				normalized := normalizeModelWhitelistEntries(list)
				if len(normalized) == 0 {
					return ModelWhitelistResolution{Active: false, Source: "downstream"}
				}
				return ModelWhitelistResolution{Active: true, Source: "downstream", Models: normalized}
			}
		}
		break
	}
	if c.ModelWhitelists != nil {
		if list, exists := c.ModelWhitelists[channelType]; exists {
			normalized := normalizeModelWhitelistEntries(list)
			if len(normalized) > 0 {
				return ModelWhitelistResolution{Active: true, Source: "global", Models: normalized}
			}
		}
	}
	return ModelWhitelistResolution{}
}

// FilterModelsForDownstream applies exact, case-sensitive whitelist filtering
// to a master channel's CSV model string for outbound downstream delivery.
func (c *DispatchConfig) FilterModelsForDownstream(downstream string, channelType int, rawModels string) ModelWhitelistFilterResult {
	original := normalizeModelWhitelistEntries(splitTrimCSV(rawModels))
	res := c.ResolveModelWhitelist(downstream, channelType)
	if !res.Active {
		return ModelWhitelistFilterResult{
			Applied:        false,
			Source:         res.Source,
			ChannelType:    channelType,
			OriginalModels: original,
			AllowedModels:  original,
		}
	}
	allowedSet := make(map[string]bool, len(res.Models))
	for _, m := range res.Models {
		allowedSet[m] = true
	}
	allowed := make([]string, 0, len(original))
	filtered := make([]string, 0)
	for _, m := range original {
		if allowedSet[m] {
			allowed = append(allowed, m)
		} else {
			filtered = append(filtered, m)
		}
	}
	return ModelWhitelistFilterResult{
		Applied:        true,
		Source:         res.Source,
		ChannelType:    channelType,
		OriginalModels: original,
		AllowedModels:  allowed,
		FilteredModels: filtered,
	}
}

// ParseAzureMinTier parses the minimum tier from a channel's azure_meta JSON.
// Supports both legacy single-object format and array format.
func ParseAzureMinTier(meta *string) *int {
	if meta == nil || strings.TrimSpace(*meta) == "" {
		return nil
	}
	trimmed := strings.TrimSpace(*meta)
	if strings.HasPrefix(trimmed, "[") {
		var entries []map[string]any
		if err := common.UnmarshalJsonStr(trimmed, &entries); err != nil {
			return nil
		}
		var minTier *int
		for _, entry := range entries {
			if tier, ok := parseIntField(entry["tier"]); ok {
				if minTier == nil || tier < *minTier {
					v := tier
					minTier = &v
				}
			}
		}
		return minTier
	}
	var obj map[string]any
	if err := common.UnmarshalJsonStr(trimmed, &obj); err != nil {
		return nil
	}
	if tier, ok := parseIntField(obj["tier"]); ok {
		return &tier
	}
	return nil
}

func parseIntField(v any) (int, bool) {
	switch val := v.(type) {
	case float64:
		if val == float64(int(val)) {
			return int(val), true
		}
	case int:
		return val, true
	case int64:
		return int(val), true
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(val)); err == nil {
			return n, true
		}
	}
	return 0, false
}
