package dispatcher

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
)

const (
	azureNewProbeInterval       = 60 * time.Second
	azureFullRefreshPeriod      = int64(24 * 3600)
	azureModelProbeWorkers      = 4
	manUsageBatchInterval       = 60 * time.Second
	manUsageBatchSize           = 50
	manUsageLiveQuota           = 40
	modelWhitelistBlockedReason = "模型白名单过滤后无可用模型，暂不派发"
	openAIPrePushProbeModel     = "gpt-6-luna"
	openAIPrePushProbeTimeout   = 10 * time.Second
	openAIPrePushProbeFreshness = 30 * time.Second
)

type openAIPrePushCacheEntry struct {
	key           string
	baseURL       string
	proxyURL      string
	upstreamModel string
	probedAt      int64
}

type RuntimeStatus struct {
	Enabled             bool             `json:"enabled"`
	Running             bool             `json:"running"`
	Counts              map[string]int64 `json:"counts"`
	LastTickAt          int64            `json:"last_tick_at"`
	LastUsageSyncAt     int64            `json:"last_usage_sync_at"`
	LastManUsageSyncAt  int64            `json:"last_man_usage_sync_at"`
	LastDashboardSyncAt int64            `json:"last_dashboard_sync_at"`
	LastGroupSyncAt     int64            `json:"last_group_sync_at"`
	LastAzureProbeAt    int64            `json:"last_azure_probe_at"`
	LastOpenAIProbeAt   int64            `json:"last_openai_probe_at"`
	LastError           string           `json:"last_error"`
}

type guardBlockedEntry struct {
	Downstream string
	Group      string
	Reason     string
}

type DownstreamUsageSyncStat struct {
	Total  int `json:"total"`
	OK     int `json:"ok"`
	Failed int `json:"failed"`
}

type UsageSyncReport struct {
	TargetCount        int                                `json:"target_count"`
	SuccessCount       int                                `json:"success_count"`
	FailedCount        int                                `json:"failed_count"`
	ChannelsUpdated    int                                `json:"channels_updated"`
	AutoDisabled       int                                `json:"auto_disabled"`
	OverflowCount      int                                `json:"overflow_count"`
	DeadRequested      int                                `json:"dead_requested"`
	DeadRefreshed      int                                `json:"dead_refreshed"`
	DeadFailed         int                                `json:"dead_failed"`
	Settled            int                                `json:"settled"`
	Finalized          int                                `json:"finalized"`
	DisabledDownstream int                                `json:"disabled_downstream"`
	Reactivated        int                                `json:"reactivated"`
	Downstreams        map[string]DownstreamUsageSyncStat `json:"downstreams,omitempty"`
	ChannelLogs        []model.DispatchChannelSyncLog     `json:"-"`
}

type proxyPoolCache struct {
	mu      sync.Mutex
	expires time.Time
	enabled []model.DispatchProxy
	errMsg  string
}

func (p *proxyPoolCache) selectProxy(previous *model.DispatchIdentity) (model.DispatchProxy, bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if time.Now().After(p.expires) {
		p.enabled = nil
		p.errMsg = ""
		pool, err := model.GetDispatchProxyPool()
		if err != nil {
			p.errMsg = "Noahgrape 代理池读取失败，暂停新建；请检查主站代理池配置"
		} else {
			valid := make([]model.DispatchProxy, 0, len(pool.Proxies))
			for _, entry := range pool.Proxies {
				if !entry.Enabled {
					continue
				}
				if entry.ID == "" || entry.Proxy == "" {
					p.errMsg = "Noahgrape 代理池读取失败，暂停新建；请检查主站代理池配置"
					valid = nil
					break
				}
				parsed, parseErr := url.Parse(entry.Proxy)
				if parseErr != nil ||
					(parsed.Scheme != "http" && parsed.Scheme != "https" && parsed.Scheme != "socks5" && parsed.Scheme != "socks5h") ||
					parsed.Hostname() == "" {
					p.errMsg = "Noahgrape 代理池读取失败，暂停新建；请检查主站代理池配置"
					valid = nil
					break
				}
				valid = append(valid, entry)
			}
			if p.errMsg == "" {
				p.enabled = valid
			}
		}
		p.expires = time.Now().Add(30 * time.Second)
	}
	if p.errMsg != "" {
		return model.DispatchProxy{}, false, newDispatchError(p.errMsg)
	}
	if len(p.enabled) == 0 {
		return model.DispatchProxy{}, false, nil
	}
	if previous != nil && previous.ProxyPoolId != "" && previous.ProxyURL != "" {
		for _, entry := range p.enabled {
			if entry.ID == previous.ProxyPoolId && entry.Proxy == previous.ProxyURL {
				return entry, true, nil
			}
		}
	}
	idxBig, err := rand.Int(rand.Reader, big.NewInt(int64(len(p.enabled))))
	if err != nil {
		return p.enabled[0], true, nil
	}
	return p.enabled[idxBig.Int64()], true, nil
}

type Runner struct {
	mu          sync.Mutex
	cfg         model.DispatchConfig
	clients     map[string]*DownstreamClient
	usageClient map[string]*DownstreamClient
	proxyPool   proxyPoolCache

	guardBlocked       map[int][]guardBlockedEntry
	openAIPrePushCache map[int]openAIPrePushCacheEntry
	openAIProbeFn      func(ctx context.Context, baseURL string, key string, proxyURL string, modelName string, table model.OpenAITierTable, timeout time.Duration) OpenAIProbeResult

	usageRunning    bool
	manUsageRunning bool
	azureRunning    bool
	openaiRunning   bool
	dashRunning     bool

	manUsageAttempted  map[int]int64
	lastUsageSync      time.Time
	lastManUsageStart  time.Time
	lastGroupSync      time.Time
	lastStatementCheck time.Time
	lastAzureNew       time.Time
	lastOpenAINew      time.Time
	lastDashboardSync  time.Time
	lastSyncLogPrune   time.Time

	statusMu sync.RWMutex
	status   RuntimeStatus

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	reload chan struct{}
}

var (
	globalMu     sync.Mutex
	globalRunner *Runner
)

func StartGlobal() {
	globalMu.Lock()
	defer globalMu.Unlock()
	if globalRunner != nil {
		return
	}
	r := NewRunner()
	globalRunner = r
	r.Start()
}

func StopGlobal() {
	globalMu.Lock()
	r := globalRunner
	globalRunner = nil
	globalMu.Unlock()
	if r != nil {
		r.Stop()
	}
}

func Global() *Runner {
	globalMu.Lock()
	defer globalMu.Unlock()
	return globalRunner
}

func NewRunner() *Runner {
	return &Runner{
		cfg:                model.DefaultDispatchConfig(),
		clients:            make(map[string]*DownstreamClient),
		usageClient:        make(map[string]*DownstreamClient),
		guardBlocked:       make(map[int][]guardBlockedEntry),
		openAIPrePushCache: make(map[int]openAIPrePushCacheEntry),
		openAIProbeFn:      ProbeOpenAI,
		manUsageAttempted:  make(map[int]int64),
		reload:             make(chan struct{}, 1),
	}
}

func (r *Runner) Start() {
	r.mu.Lock()
	if r.cancel != nil {
		r.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.ctx = ctx
	r.cancel = cancel
	r.mu.Unlock()

	r.setRunning(true)
	r.wg.Go(func() {
		r.loop(ctx)
	})
}

func (r *Runner) Stop() {
	r.mu.Lock()
	cancel := r.cancel
	r.cancel = nil
	r.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	r.wg.Wait()
	r.closeClients()
	r.setRunning(false)
}

func (r *Runner) ReloadConfig() {
	select {
	case r.reload <- struct{}{}:
	default:
	}
}

func (r *Runner) Status() RuntimeStatus {
	counts, _ := model.DispatchStatusCounts()
	if counts == nil {
		counts = map[string]int64{}
	}
	cfg, err := model.GetDispatchConfig()
	r.statusMu.RLock()
	st := r.status
	r.statusMu.RUnlock()
	if err == nil {
		st.Enabled = cfg.Enabled
	}
	st.Counts = counts
	return st
}

func (r *Runner) setRunning(running bool) {
	r.statusMu.Lock()
	r.status.Running = running
	r.statusMu.Unlock()
}

func (r *Runner) setLastError(msg string) {
	r.statusMu.Lock()
	r.status.LastError = msg
	r.statusMu.Unlock()
}

func (r *Runner) refreshConfigLocked() (model.DispatchConfig, error) {
	cfg, err := model.GetDispatchConfig()
	if err != nil {
		return model.DispatchConfig{}, err
	}
	if cfg.Revision != r.cfg.Revision || len(r.clients) == 0 {
		for _, c := range r.clients {
			c.Close()
		}
		for _, c := range r.usageClient {
			c.Close()
		}
		r.clients = make(map[string]*DownstreamClient)
		r.usageClient = make(map[string]*DownstreamClient)
		r.cfg = cfg
	}
	r.statusMu.Lock()
	r.status.Enabled = cfg.Enabled
	r.statusMu.Unlock()
	return cfg, nil
}

func (r *Runner) closeClients() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, c := range r.clients {
		c.Close()
	}
	for _, c := range r.usageClient {
		c.Close()
	}
	r.clients = make(map[string]*DownstreamClient)
	r.usageClient = make(map[string]*DownstreamClient)
}

func (r *Runner) getClient(cfg model.DispatchConfig, name string) (*DownstreamClient, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if c, ok := r.clients[name]; ok {
		return c, nil
	}
	ds, ok := cfg.DownstreamMap()[name]
	if !ok {
		return nil, newDispatchError("未配置下游站点：" + name)
	}
	c, err := NewDownstreamClient(ds)
	if err != nil {
		return nil, err
	}
	r.clients[name] = c
	return c, nil
}

func (r *Runner) getUsageClient(cfg model.DispatchConfig, name string) (*DownstreamClient, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if c, ok := r.usageClient[name]; ok {
		return c, nil
	}
	ds, ok := cfg.DownstreamMap()[name]
	if !ok {
		return nil, newDispatchError("未配置下游站点：" + name)
	}
	c, err := NewDownstreamClient(ds)
	if err != nil {
		return nil, err
	}
	r.usageClient[name] = c
	return c, nil
}

func (r *Runner) ensureInitialized() error {
	if err := model.EnsureDispatchInstanceMeta(); err != nil {
		return err
	}
	if err := model.EnsureDispatchUsageLedgerInitialized(false); err != nil {
		return err
	}
	if err := model.EnsureDailyStatementsSettled(time.Now().Unix(), false); err != nil {
		common.SysError(common.LogText("dispatcher daily statement catch-up error: %s", err.Error()))
	}
	if err := model.EnsureChannelLastSyncTimeBackfilled(); err != nil {
		return err
	}
	r.mu.Lock()
	if r.lastDashboardSync.IsZero() {
		if ts := LastChannelTotalsUpdatedAt(); ts > 0 {
			r.lastDashboardSync = time.Unix(ts, 0)
		}
	}
	r.mu.Unlock()
	_, exists, err := model.GetDispatchMeta(model.DispatchMetaManualV1)
	if err != nil || exists {
		return err
	}
	var channels []model.Channel
	if err := model.DB.Select("id", "group").Find(&channels).Error; err != nil {
		return err
	}
	baseline := make(map[int]string, len(channels))
	for _, ch := range channels {
		baseline[ch.Id] = ch.Group
	}
	paused, err := model.PauseLegacyDispatchDeliveries(baseline)
	if err != nil {
		return err
	}
	common.SysLog(common.LogText("builtin dispatcher initialized: paused %d unconfirmed legacy deliveries", paused))
	return nil
}

func (r *Runner) loop(ctx context.Context) {
	for {
		r.mu.Lock()
		cfg, err := r.refreshConfigLocked()
		r.mu.Unlock()
		if err != nil {
			r.setLastError("failed to load dispatcher config")
			common.SysError(common.LogText("dispatcher config load error: %s", err.Error()))
		} else if cfg.Enabled {
			if initErr := r.ensureInitialized(); initErr != nil {
				r.setLastError(SafeFailure(initErr))
				common.SysError(common.LogText("dispatcher init error: %s", initErr.Error()))
			} else {
				r.runCycle(ctx, cfg)
			}
		}

		interval := time.Duration(max(1, cfg.PollIntervalSeconds)) * time.Second
		if !cfg.Enabled {
			interval = 10 * time.Second
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-r.reload:
			timer.Stop()
		case <-timer.C:
		}
	}
}

func (r *Runner) runCycle(ctx context.Context, cfg model.DispatchConfig) {
	if err := r.Tick(ctx, cfg); err != nil {
		r.setLastError(SafeFailure(err))
		common.SysError(common.LogText("dispatcher tick error: %s", err.Error()))
	} else {
		r.setLastError("")
	}
	if ctx.Err() != nil {
		return
	}
	now := time.Now()
	if cfg.UsageSyncEnabled {
		r.scheduleUsageSync(ctx, cfg, now)
	}
	if cfg.GroupSyncEnabled && (r.lastGroupSync.IsZero() || now.Sub(r.lastGroupSync) >= time.Duration(cfg.GroupSyncIntervalSeconds)*time.Second) {
		r.lastGroupSync = now
		r.wg.Go(func() {
			if err := r.GroupSync(ctx, cfg); err != nil {
				common.SysError(common.LogText("dispatcher group sync error: %s", err.Error()))
			}
		})
	}
	if cfg.AzureSyncEnabled && (r.lastAzureNew.IsZero() || now.Sub(r.lastAzureNew) >= azureNewProbeInterval) {
		r.lastAzureNew = now
		r.startAzureProbe(ctx, cfg)
	}
	if cfg.OpenAISyncEnabled && (r.lastOpenAINew.IsZero() || now.Sub(r.lastOpenAINew) >= azureNewProbeInterval) {
		r.lastOpenAINew = now
		r.startOpenAIProbe(ctx, cfg)
	}
	if cfg.DashboardSyncEnabled && (r.lastDashboardSync.IsZero() || now.Sub(r.lastDashboardSync) >= time.Duration(cfg.DashboardSyncIntervalSeconds)*time.Second) {
		r.lastDashboardSync = now
		r.startDashboardSync(ctx, cfg)
	}
	if r.lastStatementCheck.IsZero() || now.Sub(r.lastStatementCheck) >= 5*time.Minute {
		r.lastStatementCheck = now
		checkTs := now.Unix()
		r.wg.Go(func() {
			if err := model.EnsureDailyStatementsSettled(checkTs, false); err != nil {
				common.SysError(common.LogText("dispatcher daily statement settle error: %s", err.Error()))
			}
		})
	}
}

// Trigger executes a specific dispatcher action on demand for Root operators.
func (r *Runner) Trigger(ctx context.Context, action string) error {
	r.mu.Lock()
	cfg, err := r.refreshConfigLocked()
	r.mu.Unlock()
	if err != nil {
		return err
	}
	if err := r.ensureInitialized(); err != nil {
		return err
	}
	switch action {
	case "tick":
		return r.tick(ctx, cfg, model.DispatchSyncTriggerManual)
	case "usage_sync":
		r.mu.Lock()
		if r.usageRunning {
			r.mu.Unlock()
			return newDispatchError("用量同步正在进行中，请稍后再试")
		}
		r.usageRunning = true
		r.mu.Unlock()
		defer func() {
			r.mu.Lock()
			r.usageRunning = false
			r.lastUsageSync = time.Now()
			r.mu.Unlock()
		}()
		started := time.Now()
		targets := r.collectUsageTargets(cfg, false)
		snapshot := r.fetchUsageBatch(ctx, cfg, targets, 4)
		report, err := r.UsageSync(ctx, cfg, false, snapshot)
		r.recordUsageSyncLog(model.DispatchSyncTypeUsage, model.DispatchSyncTriggerManual, started, report, err)
		if err == nil {
			r.statusMu.Lock()
			r.status.LastUsageSyncAt = time.Now().Unix()
			r.statusMu.Unlock()
		}
		return err
	case "dashboard_sync":
		r.mu.Lock()
		if r.dashRunning {
			r.mu.Unlock()
			return newDispatchError("看板快照同步正在进行中，请稍后再试")
		}
		r.dashRunning = true
		r.mu.Unlock()
		defer func() {
			r.mu.Lock()
			r.dashRunning = false
			r.mu.Unlock()
		}()
		started := time.Now()
		report, err := RunDashboardSyncWithReport(ctx, cfg)
		r.recordDashboardSyncLog(model.DispatchSyncTriggerManual, started, report, err)
		if err != nil {
			return err
		}
		r.statusMu.Lock()
		r.status.LastDashboardSyncAt = time.Now().Unix()
		r.statusMu.Unlock()
		return nil
	case "group_sync":
		return r.GroupSync(ctx, cfg)
	case "azure_probe":
		return r.AzureNewProbe(ctx, cfg)
	case "openai_probe":
		return r.OpenAINewProbe(ctx, cfg)
	case "rebuild_usage_totals":
		r.mu.Lock()
		if r.usageRunning || r.manUsageRunning {
			r.mu.Unlock()
			return newDispatchError("用量同步正在进行中，请稍后再试")
		}
		r.usageRunning = true
		r.manUsageRunning = true
		r.mu.Unlock()
		defer func() {
			r.mu.Lock()
			r.usageRunning = false
			r.manUsageRunning = false
			r.mu.Unlock()
		}()
		return model.EnsureDispatchUsageLedgerInitialized(true)
	case "settle_daily_statements":
		return model.EnsureDailyStatementsSettled(time.Now().Unix(), true)
	default:
		return errors.New("unsupported dispatcher action")
	}
}

func (r *Runner) Tick(ctx context.Context, cfg model.DispatchConfig) error {
	return r.tick(ctx, cfg, model.DispatchSyncTriggerScheduled)
}

func (r *Runner) tick(ctx context.Context, cfg model.DispatchConfig, triggerSource string) error {
	if err := r.Rescan(cfg); err != nil {
		return err
	}
	if err := r.ProcessBindings(ctx, cfg); err != nil {
		return err
	}
	if err := r.ProcessRepush(ctx, cfg); err != nil {
		return err
	}
	if err := r.RetryOrphans(); err != nil {
		return err
	}
	if err := r.deliver(ctx, cfg, triggerSource); err != nil {
		return err
	}
	if err := r.SyncDispatchInfo(cfg); err != nil {
		return err
	}
	r.statusMu.Lock()
	r.status.LastTickAt = time.Now().Unix()
	r.statusMu.Unlock()
	return nil
}

func registeredGroupsSet() map[string]bool {
	groups := ratio_setting.GetGroupRatioCopy()
	out := make(map[string]bool, len(groups))
	for name := range groups {
		out[name] = true
	}
	return out
}

func (r *Runner) deliveryAllowed(cfg model.DispatchConfig, channelID int, ds string, group string) bool {
	var ch model.Channel
	if err := model.DB.Select("id", "type", "group", "azure_meta").First(&ch, channelID).Error; err != nil {
		return false
	}
	registered := registeredGroupsSet()
	validGroups := make([]string, 0)
	for g := range strings.SplitSeq(ch.Group, ",") {
		g = strings.TrimSpace(g)
		if g != "" && registered[g] {
			validGroups = append(validGroups, g)
		}
	}
	routes := cfg.RoutesFor(strings.Join(validGroups, ","), ch.Type, model.ParseAzureMinTier(ch.AzureMeta), true)
	for _, route := range routes {
		if route.Downstream == ds && route.DownstreamGroup == group {
			return true
		}
	}
	return false
}

func (r *Runner) Rescan(cfg model.DispatchConfig) error {
	registered := registeredGroupsSet()
	var channels []model.Channel
	if err := model.DB.Select("id", "group", "type", "models", "azure_meta").Find(&channels).Error; err != nil {
		return err
	}
	blockedRows, err := model.BlockedDispatchMappings()
	if err != nil {
		return err
	}
	blockedByChannel := make(map[int][]model.DispatchMapping, len(blockedRows))
	for _, br := range blockedRows {
		blockedByChannel[br.ChannelId] = append(blockedByChannel[br.ChannelId], br)
	}
	currentIDs := make(map[int]bool, len(channels))
	guardBlocked := make(map[int][]guardBlockedEntry)

	for _, ch := range channels {
		currentIDs[ch.Id] = true
		group := ch.Group
		originalGroups := make([]string, 0)
		removed := false
		for part := range strings.SplitSeq(group, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			originalGroups = append(originalGroups, part)
			if !registered[part] {
				removed = true
			}
		}
		if removed {
			cleanedParts := make([]string, 0, len(originalGroups))
			for _, g := range originalGroups {
				if registered[g] {
					cleanedParts = append(cleanedParts, g)
				}
			}
			cleaned := strings.Join(cleanedParts, ",")
			ok, err := model.RemoveInvalidChannelGroups(ch.Id, group, cleaned)
			if err != nil || !ok {
				continue
			}
			group = cleaned
		}

		tier := model.ParseAzureMinTier(ch.AzureMeta)
		seenGroup, hasSeen, err := model.GetDispatchGroupSeen(ch.Id)
		if err != nil {
			return err
		}
		routes := cfg.RoutesFor(group, ch.Type, tier, true)
		allowedSet := make(map[[2]string]bool, len(routes))
		for _, rt := range routes {
			allowedSet[[2]string{rt.Downstream, rt.DownstreamGroup}] = true
		}
		allRoutes := cfg.RoutesFor(group, ch.Type, tier, false)
		for _, rt := range allRoutes {
			if !allowedSet[[2]string{rt.Downstream, rt.DownstreamGroup}] {
				reason := "等级门禁：Azure Tier 未知（待检测）"
				if tier != nil {
					reason = fmt.Sprintf("等级门禁：Azure Tier %d < %d", *tier, cfg.AzureGuardMinTier)
				}
				guardBlocked[ch.Id] = append(guardBlocked[ch.Id], guardBlockedEntry{
					Downstream: rt.Downstream,
					Group:      rt.DownstreamGroup,
					Reason:     reason,
				})
			}
		}

		baselineGroup := "default"
		if hasSeen {
			baselineGroup = seenGroup
		}
		changed := group != baselineGroup
		if !hasSeen || changed {
			if err := model.SetDispatchGroupSeen(ch.Id, group); err != nil {
				return err
			}
		}
		if changed {
			targets := make([][2]string, 0, len(routes))
			for _, rt := range routes {
				targets = append(targets, [2]string{rt.Downstream, rt.DownstreamGroup})
			}
			if err := model.ResumeManualDispatchRoutes(ch.Id, targets); err != nil {
				return err
			}
			if err := r.reconcileChannel(ch.Id, routes); err != nil {
				return err
			}
		}
		if len(routes) == 0 {
			if err := r.ejectGuarded(cfg, ch.Id, group, ch.Type, tier); err != nil {
				return err
			}
			if changed || !hasSeen {
				existingRows, err := model.DispatchMappingsForChannel(ch.Id)
				if err != nil {
					return err
				}
				if len(existingRows) == 0 {
					if err := model.MarkDispatchWaiting(ch.Id, fmt.Sprintf("group='%s' 暂不推送", group)); err != nil {
						return err
					}
				}
			}
			continue
		}
		if changed {
			if err := model.ClearDispatchWaiting(ch.Id); err != nil {
				return err
			}
		}
		for _, br := range blockedByChannel[ch.Id] {
			if !allowedSet[[2]string{br.Downstream, br.DownstreamGroup}] {
				continue
			}
			filterRes := cfg.FilterModelsForDownstream(br.Downstream, effectiveDownstreamChannelType(ch.Type, ch.Models), ch.Models)
			if !filterRes.Applied || len(filterRes.AllowedModels) > 0 {
				if _, err := model.UnblockDispatchMapping(ch.Id, br.Downstream, br.DownstreamGroup); err != nil {
					return err
				}
			}
		}
	}

	r.mu.Lock()
	r.guardBlocked = guardBlocked
	r.mu.Unlock()

	tracked, err := model.AllDispatchTrackedChannelIDs()
	if err != nil {
		return err
	}
	for _, cid := range tracked {
		if !currentIDs[cid] {
			_ = model.ForgetDispatchChannel(cid)
		}
	}
	return nil
}

func (r *Runner) reconcileChannel(channelID int, routes []model.DispatchRoute) error {
	target := make(map[[2]string]bool, len(routes))
	for _, rt := range routes {
		target[[2]string{rt.Downstream, rt.DownstreamGroup}] = true
	}
	rows, err := model.DispatchMappingsForChannel(channelID)
	if err != nil {
		return err
	}
	existing := make(map[[2]string]bool, len(rows))
	for _, row := range rows {
		if row.Status != "orphan" {
			existing[[2]string{row.Downstream, row.DownstreamGroup}] = true
		}
	}
	toCreate := make(map[[2]string]bool)
	for k := range target {
		if !existing[k] {
			toCreate[k] = true
		}
	}
	toDelete := make(map[[2]string]bool)
	for k := range existing {
		if !target[k] {
			toDelete[k] = true
		}
	}

	delsByDS := make(map[string][]string)
	addsByDS := make(map[string][]string)
	for k := range toDelete {
		delsByDS[k[0]] = append(delsByDS[k[0]], k[1])
	}
	for k := range toCreate {
		addsByDS[k[0]] = append(addsByDS[k[0]], k[1])
	}
	for ds, dels := range delsByDS {
		adds := addsByDS[ds]
		slices.Sort(dels)
		slices.Sort(adds)
		for len(dels) > 0 && len(adds) > 0 {
			gOld := dels[len(dels)-1]
			dels = dels[:len(dels)-1]
			gNew := adds[len(adds)-1]
			adds = adds[:len(adds)-1]
			ok, err := model.CanRetargetDispatchGroup(channelID, ds, gOld)
			if err != nil || !ok {
				continue
			}
			if err := model.RenameDispatchGroupMapping(channelID, ds, gOld, gNew); err != nil {
				return err
			}
			delete(toDelete, [2]string{ds, gOld})
			delete(toCreate, [2]string{ds, gNew})
		}
	}

	for k := range toCreate {
		if _, err := model.ReconcileDispatchRoute(channelID, k[0], k[1]); err != nil {
			return err
		}
	}
	for k := range toDelete {
		if err := model.ArchiveDispatchMapping(channelID, k[0], k[1]); err != nil {
			return err
		}
	}
	return nil
}

func (r *Runner) ejectGuarded(cfg model.DispatchConfig, channelID int, group string, channelType int, tier *int) error {
	full := cfg.RoutesFor(group, channelType, tier, false)
	if len(full) == 0 {
		return nil
	}
	blocked := make(map[[2]string]bool, len(full))
	for _, rt := range full {
		blocked[[2]string{rt.Downstream, rt.DownstreamGroup}] = true
	}
	rows, err := model.DispatchMappingsForChannel(channelID)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if blocked[[2]string{row.Downstream, row.DownstreamGroup}] {
			if err := model.ArchiveDispatchMapping(channelID, row.Downstream, row.DownstreamGroup); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *Runner) RetryOrphans() error {
	orphans, err := model.OrphanDispatchMappings()
	if err != nil {
		return err
	}
	for _, o := range orphans {
		if err := model.ArchiveDispatchMapping(o.ChannelId, o.Downstream, o.DownstreamGroup); err != nil {
			return err
		}
	}
	return nil
}

func (r *Runner) Deliver(ctx context.Context, cfg model.DispatchConfig) error {
	return r.deliver(ctx, cfg, model.DispatchSyncTriggerScheduled)
}

func (r *Runner) deliver(ctx context.Context, cfg model.DispatchConfig, triggerSource string) error {
	dsMap := cfg.DownstreamMap()
	due, err := model.ClaimDueDispatchMappings(cfg.DeliveryBatch, cfg.EnabledDownstreamNames())
	if err != nil {
		return err
	}
	for _, item := range due {
		if ctx.Err() != nil {
			return nil
		}
		ds, ok := dsMap[item.Downstream]
		if !ok || !ds.Enabled {
			continue
		}
		started := time.Now()
		attempt := item.Attempts + 1
		action := model.DispatchPushActionCreate
		remoteIDVal := 0
		if item.RemoteChannelId != nil {
			action = model.DispatchPushActionUpdateGroup
			remoteIDVal = *item.RemoteChannelId
		}
		if !r.deliveryAllowed(cfg, item.ChannelId, item.Downstream, item.DownstreamGroup) {
			_ = model.ArchiveDispatchMapping(item.ChannelId, item.Downstream, item.DownstreamGroup)
			r.recordPushLog(&model.DispatchPushLog{
				PushedAt:        started.Unix(),
				TriggerSource:   triggerSource,
				Action:          action,
				Event:           model.DispatchPushEventArchived,
				Status:          model.DispatchPushStatusSkipped,
				Stage:           "校验路由权限",
				ChannelId:       item.ChannelId,
				Downstream:      item.Downstream,
				DownstreamGroup: item.DownstreamGroup,
				RemoteChannelId: remoteIDVal,
				Attempt:         attempt,
				DurationMs:      max(0, time.Since(started).Milliseconds()),
				ErrorMessage:    "当前分组路由不允许派发，已归档",
			})
			continue
		}

		client, err := r.getClient(cfg, item.Downstream)
		if err != nil {
			errMsg := SafeFailure(err)
			nextAt := time.Now().Unix() + int64(cfg.RetryMaxDelaySeconds)
			_ = model.MarkDispatchRetry(item.ChannelId, item.Downstream, item.DownstreamGroup, errMsg, nextAt, true)
			r.recordPushLog(&model.DispatchPushLog{
				PushedAt:        started.Unix(),
				TriggerSource:   triggerSource,
				Action:          action,
				Event:           model.DispatchPushEventRetry,
				Status:          model.DispatchPushStatusRetry,
				Stage:           "初始化下游客户端",
				ChannelId:       item.ChannelId,
				Downstream:      item.Downstream,
				DownstreamGroup: item.DownstreamGroup,
				RemoteChannelId: remoteIDVal,
				Attempt:         attempt,
				DurationMs:      max(0, time.Since(started).Milliseconds()),
				ErrorMessage:    errMsg,
				Details:         encodeChannelSyncDetails(map[string]any{"next_attempt_at": nextAt}),
			})
			continue
		}

		// In-place group update for already-created remote channels.
		if item.RemoteChannelId != nil {
			res := client.UpdateChannelGroup(ctx, *item.RemoteChannelId, item.DownstreamGroup)
			details := map[string]any{
				"request": map[string]any{
					"id":     *item.RemoteChannelId,
					"group":  item.DownstreamGroup,
					"groups": []string{item.DownstreamGroup},
				},
				"response": map[string]any{
					"ok":          res.OK,
					"http_status": res.HTTPStatus,
					"latency_ms":  res.LatencyMs,
					"retryable":   res.Retryable,
					"body":        res.ResponseBody,
				},
			}
			if res.OK {
				_ = model.MarkDispatchOK(item.ChannelId, item.Downstream, item.DownstreamGroup, item.RemoteChannelId, nil)
				r.recordPushLog(&model.DispatchPushLog{
					PushedAt:        started.Unix(),
					TriggerSource:   triggerSource,
					Action:          model.DispatchPushActionUpdateGroup,
					Event:           model.DispatchPushEventGroupUpdated,
					Status:          model.DispatchPushStatusSuccess,
					Stage:           "更新下游分组",
					ChannelId:       item.ChannelId,
					Downstream:      item.Downstream,
					DownstreamGroup: item.DownstreamGroup,
					RemoteChannelId: *item.RemoteChannelId,
					Attempt:         attempt,
					HTTPStatus:      res.HTTPStatus,
					DurationMs:      max(0, time.Since(started).Milliseconds()),
					Details:         encodeChannelSyncDetails(details),
				})
			} else if res.Retryable && item.Attempts+1 < cfg.RetryMaxAttempts {
				delay := int64(cfg.RetryBaseDelaySeconds) * (1 << min(item.Attempts, 20))
				delay = min(delay, int64(cfg.RetryMaxDelaySeconds))
				nextAt := time.Now().Unix() + delay
				details["next_attempt_at"] = nextAt
				_ = model.MarkDispatchRetry(item.ChannelId, item.Downstream, item.DownstreamGroup, res.Message, nextAt, true)
				r.recordPushLog(&model.DispatchPushLog{
					PushedAt:        started.Unix(),
					TriggerSource:   triggerSource,
					Action:          model.DispatchPushActionUpdateGroup,
					Event:           model.DispatchPushEventRetry,
					Status:          model.DispatchPushStatusRetry,
					Stage:           "更新下游分组",
					ChannelId:       item.ChannelId,
					Downstream:      item.Downstream,
					DownstreamGroup: item.DownstreamGroup,
					RemoteChannelId: *item.RemoteChannelId,
					Attempt:         attempt,
					HTTPStatus:      res.HTTPStatus,
					DurationMs:      max(0, time.Since(started).Milliseconds()),
					ErrorMessage:    res.Message,
					Details:         encodeChannelSyncDetails(details),
				})
			} else {
				_ = model.MarkDispatchExhausted(item.ChannelId, item.Downstream, item.DownstreamGroup, res.Message)
				r.recordPushLog(&model.DispatchPushLog{
					PushedAt:        started.Unix(),
					TriggerSource:   triggerSource,
					Action:          model.DispatchPushActionUpdateGroup,
					Event:           model.DispatchPushEventExhausted,
					Status:          model.DispatchPushStatusFailed,
					Stage:           "更新下游分组",
					ChannelId:       item.ChannelId,
					Downstream:      item.Downstream,
					DownstreamGroup: item.DownstreamGroup,
					RemoteChannelId: *item.RemoteChannelId,
					Attempt:         attempt,
					HTTPStatus:      res.HTTPStatus,
					DurationMs:      max(0, time.Since(started).Milliseconds()),
					ErrorMessage:    res.Message,
					Details:         encodeChannelSyncDetails(details),
				})
			}
			continue
		}

		var row model.Channel
		if err := model.DB.First(&row, item.ChannelId).Error; err != nil {
			_ = model.MarkDispatchExhausted(item.ChannelId, item.Downstream, item.DownstreamGroup, "master 渠道已不存在")
			r.recordPushLog(&model.DispatchPushLog{
				PushedAt:        started.Unix(),
				TriggerSource:   triggerSource,
				Action:          model.DispatchPushActionCreate,
				Event:           model.DispatchPushEventExhausted,
				Status:          model.DispatchPushStatusFailed,
				Stage:           "读取主站渠道",
				ChannelId:       item.ChannelId,
				Downstream:      item.Downstream,
				DownstreamGroup: item.DownstreamGroup,
				Attempt:         attempt,
				DurationMs:      max(0, time.Since(started).Milliseconds()),
				ErrorMessage:    "master 渠道已不存在",
			})
			continue
		}

		r.deliverCreate(ctx, cfg, ds, client, item, &row, triggerSource)
	}
	return nil
}

func (r *Runner) deliverCreate(ctx context.Context, cfg model.DispatchConfig, ds model.DispatchDownstreamConfig, client *DownstreamClient, item model.DispatchDueItem, row *model.Channel, triggerSource string) {
	started := time.Now()
	attempt := item.Attempts + 1
	stage := "准备派发身份"
	var identity *model.DispatchIdentity
	var sanitizedReq any
	var whitelistSummary map[string]any
	var prePushSummary map[string]any
	var createRes *CreateResult
	var remoteID *int
	foundBeforePost := false

	recordOutcome := func(event string, status string, errMsg string, nextAttemptAt int64) {
		rid := 0
		if remoteID != nil {
			rid = *remoteID
		}
		remoteName := ""
		details := make(map[string]any, 8)
		details["master_channel"] = map[string]any{
			"id":     row.Id,
			"name":   row.Name,
			"type":   row.Type,
			"status": row.Status,
			"group":  row.Group,
		}
		if whitelistSummary != nil {
			details["model_whitelist"] = whitelistSummary
		}
		if prePushSummary != nil {
			details["pre_push_probe"] = prePushSummary
		}
		if identity != nil {
			remoteName = identity.Name
			idInfo := map[string]any{
				"id":        identity.Id,
				"sequence":  identity.Sequence,
				"name":      identity.Name,
				"attempted": identity.Attempted,
			}
			if identity.ProxyPoolId != "" {
				idInfo["proxy_pool_id"] = identity.ProxyPoolId
			}
			if identity.ProxyURL != "" {
				idInfo["proxy_url"] = sanitizeSyncString(identity.ProxyURL)
			}
			details["identity"] = idInfo
		}
		if sanitizedReq != nil {
			details["request"] = sanitizedReq
		}
		httpStatus := 0
		if createRes != nil {
			httpStatus = createRes.HTTPStatus
			respObj := map[string]any{
				"ok":          createRes.OK,
				"http_status": createRes.HTTPStatus,
				"latency_ms":  createRes.LatencyMs,
				"retryable":   createRes.Retryable,
				"uncertain":   createRes.Uncertain,
			}
			if createRes.RemoteID != nil {
				respObj["remote_id"] = *createRes.RemoteID
			}
			if createRes.ResponseBody != nil {
				respObj["body"] = createRes.ResponseBody
			}
			details["response"] = respObj
		}
		if nextAttemptAt > 0 {
			details["next_attempt_at"] = nextAttemptAt
		}
		r.recordPushLog(&model.DispatchPushLog{
			PushedAt:          started.Unix(),
			TriggerSource:     triggerSource,
			Action:            model.DispatchPushActionCreate,
			Event:             event,
			Status:            status,
			Stage:             stage,
			ChannelId:         item.ChannelId,
			ChannelName:       row.Name,
			Downstream:        item.Downstream,
			DownstreamGroup:   item.DownstreamGroup,
			RemoteChannelId:   rid,
			RemoteChannelName: remoteName,
			Attempt:           attempt,
			HTTPStatus:        httpStatus,
			DurationMs:        max(0, time.Since(started).Milliseconds()),
			ErrorMessage:      errMsg,
			Details:           encodeChannelSyncDetails(details),
		})
	}

	failRetry := func(err error) {
		due := time.Now().Unix() + int64(cfg.RetryMaxDelaySeconds)
		msg := SafeFailure(err)
		_ = model.MarkDispatchRetry(item.ChannelId, item.Downstream, item.DownstreamGroup, msg, due, true)
		recordOutcome(model.DispatchPushEventRetry, model.DispatchPushStatusRetry, msg, due)
	}

	filterRes := cfg.FilterModelsForDownstream(item.Downstream, effectiveDownstreamChannelType(row.Type, row.Models), row.Models)
	if filterRes.Applied {
		whitelistSummary = map[string]any{
			"source":          filterRes.Source,
			"channel_type":    filterRes.ChannelType,
			"original_models": filterRes.OriginalModels,
			"pushed_models":   filterRes.AllowedModels,
			"filtered_models": filterRes.FilteredModels,
		}
	}

	if item.IdentityId == nil && row.Status == common.ChannelStatusEnabled && filterRes.Applied && len(filterRes.AllowedModels) == 0 {
		stage = "校验模型白名单"
		transitioned, bErr := model.MarkDispatchBlocked(item.ChannelId, item.Downstream, item.DownstreamGroup, modelWhitelistBlockedReason)
		if bErr != nil {
			failRetry(bErr)
			return
		}
		if transitioned {
			recordOutcome(model.DispatchPushEventBlocked, model.DispatchPushStatusSkipped, modelWhitelistBlockedReason, 0)
		}
		return
	}

	var creatorRemark string
	if row.CreatorId > 0 {
		var u model.User
		if err := model.DB.Select("remark", "parent_id").First(&u, row.CreatorId).Error; err == nil {
			creatorRemark = strings.TrimSpace(u.Remark)
			// A sub-account's channels are delivered under its top-level
			// supplier's name, so downstream reconciliation stays per supplier.
			if u.ParentId > 0 {
				creatorRemark = ""
				var parent model.User
				if err := model.DB.Select("remark").First(&parent, u.ParentId).Error; err == nil {
					creatorRemark = strings.TrimSpace(parent.Remark)
				}
			}
		}
	}
	prefix := cfg.TransformNamePrefix
	if creatorRemark != "" {
		prefix = fmt.Sprintf("mang-%s-", creatorRemark)
	}

	var err error
	identity, err = model.ReserveDispatchIdentity(item.ChannelId, item.Downstream, item.DownstreamGroup, prefix)
	if err != nil {
		failRetry(err)
		return
	}
	if row.Status != common.ChannelStatusEnabled {
		stage = "检查主站渠道状态"
		msg := "主站渠道已禁用，不派发"
		_ = model.MarkDispatchExhausted(item.ChannelId, item.Downstream, item.DownstreamGroup, msg)
		recordOutcome(model.DispatchPushEventExhausted, model.DispatchPushStatusFailed, msg, 0)
		return
	}

	if identity.Attempted {
		stage = "核对创建结果"
		remoteID, err = client.FindDispatchChannel(ctx, identity.Name, item.DownstreamGroup)
		if err != nil {
			failRetry(err)
			return
		}
		if remoteID == nil {
			failRetry(newDispatchError("下游仍未查到已尝试创建的渠道"))
			return
		}
		foundBeforePost = true
	} else {
		if filterRes.Applied && len(filterRes.AllowedModels) == 0 {
			stage = "校验模型白名单"
			transitioned, bErr := model.MarkDispatchBlocked(item.ChannelId, item.Downstream, item.DownstreamGroup, modelWhitelistBlockedReason)
			if bErr != nil {
				failRetry(bErr)
				return
			}
			if transitioned {
				recordOutcome(model.DispatchPushEventBlocked, model.DispatchPushStatusSkipped, modelWhitelistBlockedReason, 0)
			}
			return
		}
		settingOverrides := make(map[string]any)
		if rawSetting, ok := ds.Overrides["setting"].(map[string]any); ok {
			for k, v := range rawSetting {
				settingOverrides[k] = v
			}
		}
		useNoahProxyPool := item.Downstream == "noahgrape" && row.Type != constant.ChannelTypeOpenAI
		managedSocks5Proxy := false
		clearProxy := false
		var expectedProxy *string
		if useNoahProxyPool {
			stage = "选择派发代理"
			selected, hasProxy, pErr := r.proxyPool.selectProxy(identity)
			if pErr != nil {
				errMsg := SafeFailure(pErr)
				nextAt := time.Now().Unix() + 30
				_ = model.MarkDispatchRetry(item.ChannelId, item.Downstream, item.DownstreamGroup, errMsg, nextAt, false)
				recordOutcome(model.DispatchPushEventRetry, model.DispatchPushStatusRetry, errMsg, nextAt)
				return
			}
			if hasProxy {
				assigned, aErr := model.AssignDispatchIdentityProxy(identity.Id, selected.ID, selected.Proxy)
				if aErr != nil {
					failRetry(aErr)
					return
				}
				if !assigned {
					failRetry(newDispatchError("创建结果待核对，未更换代理"))
					return
				}
				identity.ProxyPoolId = selected.ID
				identity.ProxyURL = selected.Proxy
				settingOverrides["proxy"] = selected.Proxy
				pCopy := selected.Proxy
				expectedProxy = &pCopy
				managedSocks5Proxy = true
			} else {
				if identity.ProxyPoolId != "" || identity.ProxyURL != "" {
					assigned, aErr := model.AssignDispatchIdentityProxy(identity.Id, "", "")
					if aErr != nil {
						failRetry(aErr)
						return
					}
					if !assigned {
						failRetry(newDispatchError("创建结果待核对，未更换代理"))
						return
					}
					identity.ProxyPoolId = ""
					identity.ProxyURL = ""
				}
				delete(settingOverrides, "proxy")
				emptyProxy := ""
				expectedProxy = &emptyProxy
				clearProxy = true
			}
		} else {
			delete(settingOverrides, "proxy")
			if item.Downstream == "noahgrape" {
				emptyProxy := ""
				expectedProxy = &emptyProxy
				clearProxy = true
			}
		}

		overridePriority, overrideWeight := noahAzureDeliveryOverrides(item.Downstream, item.DownstreamGroup, row.Type, row.AzureMeta)

		payload, pErr := BuildPayload(row, item.DownstreamGroup, BuildPayloadOptions{
			SettingOverrides:        settingOverrides,
			OverrideName:            identity.Name,
			OverridePriority:        overridePriority,
			OverrideWeight:          overrideWeight,
			ManagedSocks5Proxy:      managedSocks5Proxy,
			ClearProxy:              clearProxy,
			SupplierSecurityGateway: item.Downstream == "man",
			RPMFormat:               ResolveDownstreamRPMFormat(item.Downstream, ds.BaseURL),
			ModelWhitelist:          &filterRes,
		})
		if pErr != nil {
			failRetry(pErr)
			return
		}
		sanitizedReq = sanitizeDownstreamValue(payload, "", 0)

		if !r.deliveryAllowed(cfg, item.ChannelId, item.Downstream, item.DownstreamGroup) {
			stage = "复核路由权限"
			_ = model.ArchiveDispatchMapping(item.ChannelId, item.Downstream, item.DownstreamGroup)
			recordOutcome(model.DispatchPushEventArchived, model.DispatchPushStatusSkipped, "当前分组路由不允许派发，已归档", 0)
			return
		}
		var current model.Channel
		if err := model.DB.First(&current, item.ChannelId).Error; err != nil || current.Status != common.ChannelStatusEnabled {
			stage = "复核主站渠道状态"
			msg := "主站渠道已禁用，不派发"
			_ = model.MarkDispatchExhausted(item.ChannelId, item.Downstream, item.DownstreamGroup, msg)
			recordOutcome(model.DispatchPushEventExhausted, model.DispatchPushStatusFailed, msg, 0)
			return
		}
		latestFilter := cfg.FilterModelsForDownstream(item.Downstream, effectiveDownstreamChannelType(current.Type, current.Models), current.Models)
		if latestFilter.Applied && len(latestFilter.AllowedModels) == 0 {
			stage = "复核模型白名单"
			whitelistSummary = map[string]any{
				"source":          latestFilter.Source,
				"channel_type":    latestFilter.ChannelType,
				"original_models": latestFilter.OriginalModels,
				"pushed_models":   latestFilter.AllowedModels,
				"filtered_models": latestFilter.FilteredModels,
			}
			transitioned, bErr := model.MarkDispatchBlocked(item.ChannelId, item.Downstream, item.DownstreamGroup, modelWhitelistBlockedReason)
			if bErr != nil {
				failRetry(bErr)
				return
			}
			if transitioned {
				recordOutcome(model.DispatchPushEventBlocked, model.DispatchPushStatusSkipped, modelWhitelistBlockedReason, 0)
			}
			return
		}

		if current.Type == constant.ChannelTypeOpenAI {
			stage = "推送前 gpt-6-luna 核查"
			outcome, summary, errMsg := r.verifyOpenAIPrePush(ctx, &current)
			prePushSummary = summary
			if ctx.Err() != nil {
				return
			}
			switch outcome {
			case openAIPrePushPassed:
				// Healthy; proceed to create downstream channel.
			case openAIPrePushDisabled:
				_ = model.MarkDispatchExhausted(item.ChannelId, item.Downstream, item.DownstreamGroup, errMsg)
				recordOutcome(model.DispatchPushEventExhausted, model.DispatchPushStatusFailed, errMsg, 0)
				return
			case openAIPrePushRetry:
				if item.Attempts+1 >= cfg.RetryMaxAttempts {
					_ = model.MarkDispatchExhausted(item.ChannelId, item.Downstream, item.DownstreamGroup, errMsg)
					recordOutcome(model.DispatchPushEventExhausted, model.DispatchPushStatusFailed, errMsg, 0)
					return
				}
				delay := int64(cfg.RetryBaseDelaySeconds) * (1 << min(item.Attempts, 20))
				delay = min(delay, int64(cfg.RetryMaxDelaySeconds))
				nextAt := time.Now().Unix() + delay
				_ = model.MarkDispatchRetry(item.ChannelId, item.Downstream, item.DownstreamGroup, errMsg, nextAt, true)
				recordOutcome(model.DispatchPushEventRetry, model.DispatchPushStatusRetry, errMsg, nextAt)
				return
			}
		}

		okBegin, bErr := model.BeginDispatchIdentityPost(identity.Id, expectedProxy)
		if bErr != nil {
			failRetry(bErr)
			return
		}
		if !okBegin {
			stage = "核对创建结果"
			failRetry(newDispatchError("下游仍未查到已尝试创建的渠道"))
			return
		}

		stage = "提交创建请求"
		res := client.CreateChannel(ctx, payload, false)
		createRes = &res
		if !res.OK {
			if !res.Uncertain {
				_ = model.ReleaseRejectedDispatchPost(identity.Id)
				stage = "创建被拒绝"
				if !res.Retryable || item.Attempts+1 >= cfg.RetryMaxAttempts {
					msg := res.Message
					_ = model.MarkDispatchExhausted(item.ChannelId, item.Downstream, item.DownstreamGroup, msg)
					recordOutcome(model.DispatchPushEventExhausted, model.DispatchPushStatusFailed, msg, 0)
					return
				}
			}
			failRetry(newDispatchError(res.Message))
			return
		}

		stage = "确认下游渠道 ID"
		remoteID = res.RemoteID
		if remoteID == nil {
			remoteID, err = client.FindDispatchChannel(ctx, identity.Name, item.DownstreamGroup)
			if err != nil {
				failRetry(err)
				return
			}
		}
		if remoteID == nil {
			failRetry(newDispatchError("创建已被接受，尚未查到渠道 ID"))
			return
		}
	}

	stage = "保存下游渠道 ID"
	if err := model.MarkDispatchOK(item.ChannelId, item.Downstream, item.DownstreamGroup, remoteID, nil); err != nil {
		failRetry(err)
		return
	}
	ev := model.DispatchPushEventCreated
	if foundBeforePost {
		if identity.Attempted {
			ev = model.DispatchPushEventRecovered
		} else {
			ev = model.DispatchPushEventDeduplicated
		}
	}
	recordOutcome(ev, model.DispatchPushStatusSuccess, "", 0)
}

func (r *Runner) SyncDispatchInfo(cfg model.DispatchConfig) error {
	if !cfg.DispatchInfoEnabled {
		return nil
	}
	currentRows, historyRows, err := model.AllDispatchDisplayRows()
	if err != nil {
		return err
	}
	perChannel := make(map[int][]model.DispatchDisplayRow)
	for _, row := range currentRows {
		if row.Status == "orphan" {
			continue
		}
		perChannel[row.ChannelId] = append(perChannel[row.ChannelId], row)
	}
	historyByChannel := make(map[int][]model.DispatchDisplayRow)
	for _, row := range historyRows {
		historyByChannel[row.ChannelId] = append(historyByChannel[row.ChannelId], row)
	}

	r.mu.Lock()
	guardBlocked := make(map[int][]guardBlockedEntry, len(r.guardBlocked))
	for cid, entries := range r.guardBlocked {
		guardBlocked[cid] = slices.Clone(entries)
	}
	r.mu.Unlock()

	allCIDs := make(map[int]bool)
	for cid := range perChannel {
		allCIDs[cid] = true
	}
	for cid := range historyByChannel {
		allCIDs[cid] = true
	}
	for cid := range guardBlocked {
		allCIDs[cid] = true
	}

	qpu := float64(cfg.QuotaPerUnit)
	if qpu <= 0 {
		qpu = 500000
	}
	updates := make(map[int]string, len(allCIDs))
	shown := make(map[int]bool, len(allCIDs))
	for cid := range allCIDs {
		rows := perChannel[cid]
		real := make(map[[2]string]model.DispatchDisplayRow)
		keysSet := make(map[[2]string]bool)
		for _, row := range rows {
			if row.Downstream != "-" {
				k := [2]string{row.Downstream, row.DownstreamGroup}
				real[k] = row
				keysSet[k] = true
			}
		}
		hist := historyByChannel[cid]
		for _, h := range hist {
			keysSet[[2]string{h.Downstream, h.DownstreamGroup}] = true
		}
		keys := make([][2]string, 0, len(keysSet))
		for k := range keysSet {
			keys = append(keys, k)
		}
		slices.SortFunc(keys, func(a, b [2]string) int {
			if a[0] != b[0] {
				return strings.Compare(a[0], b[0])
			}
			return strings.Compare(a[1], b[1])
		})

		entries := make([]map[string]any, 0)
		for _, k := range keys {
			cur, hasCur := real[k]
			for _, h := range hist {
				if h.Downstream == k[0] && h.DownstreamGroup == k[1] {
					e := formatDispatchEntry(h, qpu)
					e["old"] = 1
					if !hasCur {
						e["off"] = 1
					}
					entries = append(entries, e)
				}
			}
			if !hasCur {
				continue
			}
			e := formatDispatchEntry(cur, qpu)
			if (cur.Status == "failed" || cur.Status == "blocked") && cur.LastError != nil && *cur.LastError != "" {
				e["err"] = strings.TrimPrefix(*cur.LastError, "[exhausted] ")
			}
			entries = append(entries, e)
		}
		for _, gb := range guardBlocked[cid] {
			entries = append(entries, map[string]any{
				"ds":  gb.Downstream,
				"g":   gb.Group,
				"st":  "blocked",
				"err": gb.Reason,
			})
		}
		if len(entries) == 0 {
			st := "waiting"
			if len(rows) > 0 {
				st = rows[0].Status
			}
			entry := map[string]any{"st": st}
			if len(rows) > 0 && rows[0].LastError != nil && *rows[0].LastError != "" {
				entry["rsn"] = *rows[0].LastError
			}
			entries = append(entries, entry)
		}
		encoded, err := common.Marshal(entries)
		if err != nil {
			return err
		}
		updates[cid] = string(encoded)
		shown[cid] = true
	}

	tracked, err := model.AllDispatchTrackedChannelIDs()
	if err != nil {
		return err
	}
	for _, cid := range tracked {
		if !shown[cid] {
			updates[cid] = ""
		}
	}
	if len(updates) > 0 {
		_, err = model.UpdateChannelDispatchInfoBatch(updates)
		return err
	}
	return nil
}

func formatDispatchEntry(row model.DispatchDisplayRow, qpu float64) map[string]any {
	e := map[string]any{
		"ds": row.Downstream,
		"st": row.Status,
	}
	switch row.Status {
	case "paused":
		e["rsn"] = "自动派发已暂停，等待修改分组或绑定下游 ID"
	case "pending":
		e["rsn"] = "排队等待派发，尚未确认下游渠道"
	case "ok":
		if row.LastError != nil && *row.LastError != "" {
			e["rsn"] = *row.LastError
		}
	}
	if row.DownstreamGroup != "" {
		e["g"] = row.DownstreamGroup
	}
	if row.RemoteName != "" {
		e["name"] = row.RemoteName
	}
	if row.UsedQuota != nil {
		e["usd"] = math.Round((float64(*row.UsedQuota)/qpu)*100) / 100
	}
	if row.RemoteChannelId != nil {
		e["rid"] = *row.RemoteChannelId
	}
	if row.BanReason != nil && *row.BanReason != "" {
		e["rsn"] = *row.BanReason
	}
	if row.BanTime != nil && *row.BanTime > 0 {
		e["t"] = *row.BanTime
	}
	return e
}

func (r *Runner) ProcessRepush(ctx context.Context, cfg model.DispatchConfig) error {
	requests, err := model.FetchPendingDispatchRequests()
	if err != nil {
		return err
	}
	for _, req := range requests {
		if err := r.repushOne(ctx, cfg, req.ChannelId, req.Downstream, req.DownstreamGroup, req.Id); err != nil {
			return err
		}
		if err := model.DeleteDispatchRequest(req.Id); err != nil {
			return err
		}
	}
	return nil
}

func (r *Runner) repushOne(ctx context.Context, cfg model.DispatchConfig, cid int, ds string, group string, requestID int) error {
	started := time.Now()
	recordSkipped := func(stage string, reason string, chName string, extra map[string]any) {
		details := map[string]any{"request_id": requestID}
		maps.Copy(details, extra)
		r.recordPushLog(&model.DispatchPushLog{
			PushedAt:        started.Unix(),
			TriggerSource:   model.DispatchSyncTriggerManual,
			Action:          model.DispatchPushActionRepush,
			Event:           model.DispatchPushEventRepushReset,
			Status:          model.DispatchPushStatusSkipped,
			Stage:           stage,
			ChannelId:       cid,
			ChannelName:     chName,
			Downstream:      ds,
			DownstreamGroup: group,
			Attempt:         1,
			DurationMs:      max(0, time.Since(started).Milliseconds()),
			ErrorMessage:    reason,
			Details:         encodeChannelSyncDetails(details),
		})
	}

	registered := registeredGroupsSet()
	allowedGroups := make([]string, 0, len(registered))
	for g := range registered {
		if g != cfg.UsageDeadGroup {
			allowedGroups = append(allowedGroups, g)
		}
	}
	permitted := cfg.RoutesFor(strings.Join(allowedGroups, ","), 0, nil, false)
	isPermitted := false
	for _, rt := range permitted {
		if rt.Downstream == ds && rt.DownstreamGroup == group {
			isPermitted = true
			break
		}
	}
	if !isPermitted {
		recordSkipped("校验重推路由权限", "目标下游分组未在主站注册或路由未启用", "", nil)
		return nil
	}

	row, err := model.GetDispatchMapping(cid, ds, group)
	if err != nil {
		return err
	}
	histIDs, err := model.DispatchHistoryRemoteIDs(cid, ds, group)
	if err != nil {
		return err
	}
	offGroup := row == nil && len(histIDs) > 0
	if !offGroup && (row == nil || (row.Status != "ok" && row.Status != "dead" && row.Status != "failed" && row.Status != "paused" && row.Status != "blocked")) {
		curStatus := ""
		if row != nil {
			curStatus = row.Status
		}
		recordSkipped("校验重推映射状态", "当前派发状态不支持重推", "", map[string]any{"mapping_status": curStatus})
		return nil
	}

	var masterCh model.Channel
	if err := model.DB.Select("id", "name", "type", "status", "group").First(&masterCh, cid).Error; err != nil {
		recordSkipped("读取主站渠道", "主站渠道不存在", "", nil)
		return nil
	}
	prevRemoteID := 0
	if row != nil && row.RemoteChannelId != nil {
		prevRemoteID = *row.RemoteChannelId
	}
	masterGroups := make([]string, 0)
	for g := range strings.SplitSeq(masterCh.Group, ",") {
		if g = strings.TrimSpace(g); g != "" {
			masterGroups = append(masterGroups, g)
		}
	}

	groupStr := masterCh.Group
	if offGroup {
		routed := cfg.RoutesFor(groupStr, masterCh.Type, nil, false)
		hasTarget := false
		for _, rt := range routed {
			if rt.Downstream == ds && rt.DownstreamGroup == group {
				hasTarget = true
				break
			}
		}
		prefix, hasPrefix := cfg.PrefixForDownstream(ds)
		if !hasTarget && hasPrefix && !slices.Contains(masterGroups, cfg.UsageDeadGroup) {
			nextGroups := make([]string, 0, len(masterGroups)+1)
			for _, g := range masterGroups {
				if g != "default" {
					nextGroups = append(nextGroups, g)
				}
			}
			nextGroups = append(nextGroups, prefix+cfg.RouteSeparator+group)
			groupStr = strings.Join(nextGroups, ",")
			_, _ = model.SetChannelGroupDirect(cid, groupStr)
		}
	} else if row.RemoteChannelId != nil {
		if dsCfg, ok := cfg.DownstreamMap()[ds]; ok && dsCfg.Enabled {
			if client, cErr := r.getClient(cfg, ds); cErr == nil {
				if stats := client.GetChannelStats(ctx, *row.RemoteChannelId); stats != nil {
					r.recordUsageBeforeRepush(row, stats)
				}
			}
		}
	}

	if cfg.UsageDeadGroup != "" && slices.Contains(masterGroups, cfg.UsageDeadGroup) {
		restored := r.groupBeforeDead(cfg, cid, masterCh.Type, ds, group)
		_, _ = model.RestoreMasterChannel(cid, restored)
		_ = model.SetDispatchGroupSeen(cid, restored)
	} else if masterCh.Status != common.ChannelStatusEnabled {
		_, _ = model.RestoreMasterChannel(cid, groupStr)
	}

	if offGroup {
		if err := model.AddPendingDispatchMapping(cid, ds, group); err != nil {
			return err
		}
	}
	reqID := requestID
	if err := model.ArchiveAndResetDispatchMapping(cid, ds, group, &reqID); err != nil {
		return err
	}
	r.recordPushLog(&model.DispatchPushLog{
		PushedAt:        started.Unix(),
		TriggerSource:   model.DispatchSyncTriggerManual,
		Action:          model.DispatchPushActionRepush,
		Event:           model.DispatchPushEventRepushReset,
		Status:          model.DispatchPushStatusSuccess,
		Stage:           "重推归档并重置",
		ChannelId:       cid,
		ChannelName:     masterCh.Name,
		Downstream:      ds,
		DownstreamGroup: group,
		RemoteChannelId: prevRemoteID,
		Attempt:         1,
		DurationMs:      max(0, time.Since(started).Milliseconds()),
		Details: encodeChannelSyncDetails(map[string]any{
			"request_id":               requestID,
			"off_group":                offGroup,
			"previous_remote_id":       prevRemoteID,
			"master_group_before_push": masterCh.Group,
		}),
	})
	return nil
}

// recordUsageBeforeRepush accounts the usage a downstream channel reached before a
// repush archives it. Later syncs only see increases from this point on.
func (r *Runner) recordUsageBeforeRepush(row *model.DispatchMapping, stats *ChannelStats) {
	now := time.Now().Unix()
	remoteID := *row.RemoteChannelId
	prevQuota, applied := applyObservedUsage(now, row.ChannelId, row.Downstream, row.DownstreamGroup, remoteID, stats, "")
	if !applied {
		return
	}
	local := channelSyncLogLocalContext{
		Phase:         "before_repush",
		PrevStatus:    row.Status,
		NextStatus:    row.Status,
		PrevBanReason: row.BanReason,
		PrevBanTime:   cloneInt64Ptr(row.BanTime),
		MappingId:     row.Id,
	}
	if entry, ok := buildChannelSyncLog(now, row.ChannelId, row.Downstream, row.DownstreamGroup, remoteID, "dispatch", prevQuota, row.BanReason, row.BanTime, ChannelStatsFetch{Stats: stats}, stats, "", local, nil); ok {
		entry.SyncType = model.DispatchSyncTypeUsage
		entry.TriggerSource = model.DispatchSyncTriggerManual
		persistChannelSyncLogs([]model.DispatchChannelSyncLog{entry})
	}
	totals, _, err := model.DispatchChannelTotalQuotasBatch([]int{row.ChannelId})
	if err == nil {
		_, err = model.UpdateChannelUsedQuotaBatch(totals)
	}
	if err != nil {
		common.SysError(common.LogText("failed to update used quota of channel %d before repush: %s", row.ChannelId, err.Error()))
	}
}

func (r *Runner) groupBeforeDead(cfg model.DispatchConfig, cid int, channelType int, ds string, group string) string {
	var groups []string
	if recorded, ok, _ := model.GetDispatchGroupBeforeDead(cid); ok && recorded != "" {
		for g := range strings.SplitSeq(recorded, ",") {
			if g = strings.TrimSpace(g); g != "" {
				groups = append(groups, g)
			}
		}
	} else {
		rows, _ := model.DispatchMappingsForChannel(cid)
		for _, row := range rows {
			if row.RemoteChannelId != nil {
				if prefix, ok := cfg.PrefixForDownstream(row.Downstream); ok {
					eff := prefix + cfg.RouteSeparator + row.DownstreamGroup
					if !slices.Contains(groups, eff) {
						groups = append(groups, eff)
					}
				}
			}
		}
	}
	routed := cfg.RoutesFor(strings.Join(groups, ","), channelType, nil, false)
	found := false
	for _, rt := range routed {
		if rt.Downstream == ds && rt.DownstreamGroup == group {
			found = true
			break
		}
	}
	if !found {
		if prefix, ok := cfg.PrefixForDownstream(ds); ok {
			groups = append(groups, prefix+cfg.RouteSeparator+group)
		}
	}
	registered := registeredGroupsSet()
	out := make([]string, 0, len(groups))
	for _, g := range groups {
		if registered[g] {
			out = append(out, g)
		}
	}
	return strings.Join(out, ",")
}

func (r *Runner) ProcessBindings(ctx context.Context, cfg model.DispatchConfig) error {
	requests, err := model.FetchPendingDispatchBindingRequests()
	if err != nil {
		return err
	}
	registered := registeredGroupsSet()
	dsMap := cfg.DownstreamMap()
	for _, req := range requests {
		started := time.Now()
		message := ""
		var ch model.Channel
		hasChannel := model.DB.Select("id", "name").First(&ch, req.ChannelId).Error == nil
		routes := cfg.RoutesFor(req.MasterGroup, 0, nil, false)
		targetDS := ""
		targetGroup := req.MasterGroup
		remoteName := ""
		if len(routes) == 1 {
			targetDS = routes[0].Downstream
			targetGroup = routes[0].DownstreamGroup
		}
		switch {
		case !hasChannel:
			message = "Channel does not exist"
		case !registered[req.MasterGroup] || len(routes) != 1:
			message = "Select a registered downstream group"
		default:
			route := routes[0]
			_ = model.PauseDispatchBindingTarget(req.ChannelId, route.Downstream, route.DownstreamGroup)
			ds, ok := dsMap[route.Downstream]
			if !ok || !ds.Enabled {
				message = "Downstream is disabled"
			} else {
				client, cErr := r.getClient(cfg, route.Downstream)
				if cErr != nil {
					message = SafeFailure(cErr)
				} else {
					fetch := client.FetchChannelStats(ctx, req.RemoteChannelId)
					stats := fetch.Stats
					if stats == nil {
						message = strings.TrimSpace(fetch.Error)
						if message == "" {
							message = "Unable to verify downstream channel ID or access permission"
						}
					} else if stats.Status == nil || (*stats.Status != 1 && *stats.Status != 2 && *stats.Status != 3) {
						message = "Unable to verify downstream channel ID or access permission"
					} else {
						remoteName = stats.Name
						groupMatched := false
						for part := range strings.SplitSeq(stats.Group, ",") {
							if strings.TrimSpace(part) == route.DownstreamGroup {
								groupMatched = true
								break
							}
						}
						if !groupMatched {
							message = "Downstream channel group does not match the selected group"
						} else if err := model.BindExistingDispatchChannel(req.ChannelId, route.Downstream, route.DownstreamGroup, req.RemoteChannelId, model.DispatchBindStats{
							Status:            *stats.Status,
							ActivationPending: stats.ActivationPending,
							UsedQuota:         stats.UsedQuota,
							BanReason:         stats.BanReason,
							BanTime:           stats.BanTime,
							Name:              stats.Name,
						}); err != nil {
							message = err.Error()
						}
					}
				}
			}
		}
		status := "bound"
		pushStatus := model.DispatchPushStatusSuccess
		pushEvent := model.DispatchPushEventBound
		if message != "" {
			status = "failed"
			pushStatus = model.DispatchPushStatusFailed
			pushEvent = model.DispatchPushEventBindFailed
		}
		if err := model.FinishDispatchBindingRequest(req.Id, status, message); err != nil {
			return err
		}
		r.recordPushLog(&model.DispatchPushLog{
			PushedAt:          started.Unix(),
			TriggerSource:     model.DispatchSyncTriggerManual,
			Action:            model.DispatchPushActionBind,
			Event:             pushEvent,
			Status:            pushStatus,
			Stage:             "绑定已有下游渠道",
			ChannelId:         req.ChannelId,
			ChannelName:       ch.Name,
			Downstream:        targetDS,
			DownstreamGroup:   targetGroup,
			RemoteChannelId:   req.RemoteChannelId,
			RemoteChannelName: remoteName,
			Attempt:           1,
			DurationMs:        max(0, time.Since(started).Milliseconds()),
			ErrorMessage:      message,
			Details: encodeChannelSyncDetails(map[string]any{
				"binding_request_id": req.Id,
				"master_group":       req.MasterGroup,
			}),
		})
	}
	return nil
}

func (r *Runner) scheduleUsageSync(ctx context.Context, cfg model.DispatchConfig, now time.Time) {
	r.scheduleManUsageSync(ctx, cfg, now)

	r.mu.Lock()
	if r.usageRunning || (!r.lastUsageSync.IsZero() && now.Sub(r.lastUsageSync) < time.Duration(cfg.UsageSyncIntervalSeconds)*time.Second) {
		r.mu.Unlock()
		return
	}
	r.usageRunning = true
	r.mu.Unlock()

	r.wg.Go(func() {
		defer func() {
			r.mu.Lock()
			r.usageRunning = false
			r.lastUsageSync = time.Now()
			r.mu.Unlock()
		}()
		started := time.Now()
		targets := r.collectUsageTargets(cfg, false)
		snapshot := r.fetchUsageBatch(ctx, cfg, targets, 4)
		if ctx.Err() != nil {
			common.SysLog(common.LogText("dispatcher usage sync cancelled due to shutdown"))
			return
		}
		report, err := r.UsageSync(ctx, cfg, false, snapshot)
		if errors.Is(err, context.Canceled) {
			common.SysLog(common.LogText("dispatcher usage sync cancelled due to shutdown"))
			return
		}
		// A shutdown that arrives during UsageSync does not undo what it stored, so log it.
		r.recordUsageSyncLog(model.DispatchSyncTypeUsage, model.DispatchSyncTriggerScheduled, started, report, err)
		if err != nil {
			common.SysError(common.LogText("dispatcher usage sync error: %s", err.Error()))
			return
		}
		r.statusMu.Lock()
		r.status.LastUsageSyncAt = time.Now().Unix()
		r.statusMu.Unlock()
	})
}

func (r *Runner) scheduleManUsageSync(ctx context.Context, cfg model.DispatchConfig, now time.Time) {
	ds, ok := cfg.DownstreamMap()["man"]
	if !ok || !ds.Enabled {
		return
	}
	r.mu.Lock()
	if r.manUsageRunning || (!r.lastManUsageStart.IsZero() && now.Sub(r.lastManUsageStart) < manUsageBatchInterval) {
		r.mu.Unlock()
		return
	}
	r.manUsageRunning = true
	r.lastManUsageStart = now
	r.mu.Unlock()

	r.wg.Go(func() {
		defer func() {
			r.mu.Lock()
			r.manUsageRunning = false
			r.mu.Unlock()
		}()
		liveMan, deadMan := r.collectUsageTargetsSplit(cfg, true)
		if len(liveMan) == 0 && len(deadMan) == 0 {
			return
		}
		nowSec := time.Now().Unix()
		r.mu.Lock()
		activeSet := make(map[int]bool, len(liveMan)+len(deadMan))
		for _, t := range liveMan {
			activeSet[t.remoteID] = true
		}
		for _, t := range deadMan {
			activeSet[t.remoteID] = true
		}
		for rid := range r.manUsageAttempted {
			if !activeSet[rid] {
				delete(r.manUsageAttempted, rid)
			}
		}
		sortByAttempt := func(list []usageTarget) {
			slices.SortFunc(list, func(a, b usageTarget) int {
				ta, tb := r.manUsageAttempted[a.remoteID], r.manUsageAttempted[b.remoteID]
				if ta != tb {
					if ta < tb {
						return -1
					}
					return 1
				}
				return b.remoteID - a.remoteID
			})
		}
		// Active channels rotate by in-memory attempt time; dead channels preserve
		// DB-backed priority order (unsettled past-due first, then oldest last_attempt_at).
		sortByAttempt(liveMan)

		// Reserve up to manUsageLiveQuota slots for active channels, giving unused slots to the other pool.
		deadQuota := min(len(deadMan), manUsageBatchSize-manUsageLiveQuota)
		liveQuota := min(len(liveMan), manUsageBatchSize-deadQuota)
		if remaining := manUsageBatchSize - liveQuota - deadQuota; remaining > 0 {
			extraDead := min(len(deadMan)-deadQuota, remaining)
			deadQuota += extraDead
		}
		batch := make([]usageTarget, 0, liveQuota+deadQuota)
		batch = append(batch, liveMan[:liveQuota]...)
		batch = append(batch, deadMan[:deadQuota]...)
		for _, t := range liveMan[:liveQuota] {
			r.manUsageAttempted[t.remoteID] = nowSec
		}
		r.mu.Unlock()

		started := time.Now()
		snapshot := r.fetchUsageBatch(ctx, cfg, batch, 1)
		if ctx.Err() != nil {
			common.SysLog(common.LogText("dispatcher man usage sync cancelled due to shutdown"))
			return
		}
		report, err := r.UsageSync(ctx, cfg, false, snapshot)
		if errors.Is(err, context.Canceled) {
			common.SysLog(common.LogText("dispatcher man usage sync cancelled due to shutdown"))
			return
		}
		// A shutdown that arrives during UsageSync does not undo what it stored, so log it.
		r.recordUsageSyncLog(model.DispatchSyncTypeManUsage, model.DispatchSyncTriggerScheduled, started, report, err)
		if err != nil {
			common.SysError(common.LogText("dispatcher man usage sync error: %s", err.Error()))
			return
		}
		r.statusMu.Lock()
		r.status.LastManUsageSyncAt = time.Now().Unix()
		r.statusMu.Unlock()
	})
}

type usageTarget struct {
	downstream string
	remoteID   int
}

func (r *Runner) collectUsageTargets(cfg model.DispatchConfig, onlyMan bool) []usageTarget {
	live, dead := r.collectUsageTargetsSplit(cfg, onlyMan)
	out := make([]usageTarget, 0, len(live)+len(dead))
	out = append(out, live...)
	out = append(out, dead...)
	slices.SortFunc(out, func(a, b usageTarget) int {
		if a.downstream != b.downstream {
			return strings.Compare(a.downstream, b.downstream)
		}
		return a.remoteID - b.remoteID
	})
	return out
}

func (r *Runner) collectUsageTargetsSplit(cfg model.DispatchConfig, onlyMan bool) ([]usageTarget, []usageTarget) {
	enabled := make(map[string]bool)
	for _, ds := range cfg.Downstreams {
		if !ds.Enabled {
			continue
		}
		if onlyMan && ds.Name != "man" {
			continue
		}
		if !onlyMan && ds.Name == "man" {
			continue
		}
		enabled[ds.Name] = true
	}
	if len(enabled) == 0 {
		return nil, nil
	}
	liveSeen := make(map[usageTarget]bool)
	if okRows, err := model.OKDispatchMappings(); err == nil {
		for _, m := range okRows {
			if m.RemoteChannelId != nil && enabled[m.Downstream] {
				liveSeen[usageTarget{downstream: m.Downstream, remoteID: *m.RemoteChannelId}] = true
			}
		}
	}
	if liveHist, err := model.LiveDispatchHistoryRows(); err == nil {
		for _, h := range liveHist {
			if enabled[h.Downstream] {
				liveSeen[usageTarget{downstream: h.Downstream, remoteID: h.RemoteChannelId}] = true
			}
		}
	}
	deadSeen := make(map[usageTarget]bool)
	deadList := make([]usageTarget, 0)
	if deadRows, err := model.DeadDispatchUsageRows(false, enabled); err == nil {
		for _, d := range deadRows {
			if enabled[d.Downstream] {
				key := usageTarget{downstream: d.Downstream, remoteID: d.RemoteChannelId}
				if !liveSeen[key] && !deadSeen[key] {
					deadSeen[key] = true
					deadList = append(deadList, key)
				}
			}
		}
	}
	liveList := make([]usageTarget, 0, len(liveSeen))
	for t := range liveSeen {
		liveList = append(liveList, t)
	}
	slices.SortFunc(liveList, func(a, b usageTarget) int {
		if a.downstream != b.downstream {
			return strings.Compare(a.downstream, b.downstream)
		}
		return a.remoteID - b.remoteID
	})
	return liveList, deadList
}

func (r *Runner) fetchUsageBatch(ctx context.Context, cfg model.DispatchConfig, targets []usageTarget, workers int) map[usageTarget]ChannelStatsFetch {
	snapshot := make(map[usageTarget]ChannelStatsFetch, len(targets))
	if len(targets) == 0 {
		return snapshot
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, max(1, workers))
	for _, t := range targets {
		if ctx.Err() != nil {
			break
		}
		wg.Go(func() {
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			if ctx.Err() != nil {
				return
			}
			var res ChannelStatsFetch
			if client, err := r.getUsageClient(cfg, t.downstream); err == nil {
				res = client.FetchChannelStats(ctx, t.remoteID)
			} else {
				res = ChannelStatsFetch{Error: SafeFailure(err)}
			}
			mu.Lock()
			snapshot[t] = res
			mu.Unlock()
		})
	}
	wg.Wait()
	return snapshot
}

func computeUsageSyncDelta(prev *int64, next *int64) int64 {
	if next == nil {
		return 0
	}
	if prev == nil {
		return *next
	}
	return *next - *prev
}

func cloneInt64Ptr(v *int64) *int64 {
	if v == nil {
		return nil
	}
	c := *v
	return &c
}

func cloneIntPtr(v *int) *int {
	if v == nil {
		return nil
	}
	c := *v
	return &c
}

func banMetadataChanged(prevReason *string, nextReason *string, prevTime *int64, nextTime *int64) bool {
	if nextReason != nil && strings.TrimSpace(*nextReason) != "" {
		if prevReason == nil || strings.TrimSpace(*prevReason) != strings.TrimSpace(*nextReason) {
			return true
		}
	}
	if nextTime != nil && *nextTime > 0 {
		if prevTime == nil || *prevTime != *nextTime {
			return true
		}
	}
	return false
}

func equalInt64Ptr(a *int64, b *int64) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func equalStringPtr(a *string, b *string) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func dispatchStatsChanged(prevQuota *int64, prevReason *string, prevTime *int64, stats *ChannelStats) bool {
	if stats == nil {
		return false
	}
	if stats.UsedQuota != nil && !equalInt64Ptr(prevQuota, stats.UsedQuota) {
		return true
	}
	if !equalStringPtr(prevReason, stats.BanReason) {
		return true
	}
	if !equalInt64Ptr(prevTime, stats.BanTime) {
		return true
	}
	return false
}

const maxChannelSyncDetailsBytes = 128 * 1024

type channelSyncLogLocalContext struct {
	Phase         string  `json:"phase,omitempty"`
	PrevStatus    string  `json:"prev_status,omitempty"`
	NextStatus    string  `json:"next_status,omitempty"`
	PrevBanReason *string `json:"prev_ban_reason,omitempty"`
	PrevBanTime   *int64  `json:"prev_ban_time,omitempty"`
	MappingId     int     `json:"mapping_id,omitempty"`
	HistoryId     int     `json:"history_id,omitempty"`
	IdentityId    *int    `json:"identity_id,omitempty"`
	Attempts      int     `json:"attempts,omitempty"`
	CreatedAt     int64   `json:"created_at,omitempty"`
	UpdatedAt     int64   `json:"updated_at,omitempty"`
	RetiredAt     int64   `json:"retired_at,omitempty"`
}

type channelSyncLogSettlementContext struct {
	DueAt               int64  `json:"due_at"`
	EffectiveDueAt      int64  `json:"effective_due_at"`
	CompletedAt         *int64 `json:"completed_at,omitempty"`
	StableSince         *int64 `json:"stable_since,omitempty"`
	LastAttemptAt       *int64 `json:"last_attempt_at,omitempty"`
	RemoteDisabled      bool   `json:"remote_disabled"`
	RemoteActive        bool   `json:"remote_active"`
	UsageFinalEffective bool   `json:"usage_final_effective"`
	FallbackSettle      bool   `json:"fallback_settle"`
	Settled             bool   `json:"settled"`
	FirstSettled        bool   `json:"first_settled"`
	Finalized           bool   `json:"finalized"`
}

func trimLongSyncStrings(v any, maxRunes int, depth int) any {
	if v == nil || depth > 12 {
		return v
	}
	switch val := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(val))
		for k, item := range val {
			out[k] = trimLongSyncStrings(item, maxRunes, depth+1)
		}
		return out
	case []any:
		out := make([]any, len(val))
		for i, item := range val {
			out[i] = trimLongSyncStrings(item, maxRunes, depth+1)
		}
		return out
	case string:
		runes := []rune(val)
		if len(runes) <= maxRunes {
			return val
		}
		return string(runes[:maxRunes]) + "...[truncated]"
	default:
		return v
	}
}

func encodeChannelSyncDetails(details map[string]any) model.LongText {
	if len(details) == 0 {
		return ""
	}
	raw, err := common.Marshal(details)
	if err != nil {
		return ""
	}
	if len(raw) <= maxChannelSyncDetailsBytes {
		return model.LongText(raw)
	}
	trimmed := make(map[string]any, len(details)+1)
	for k, v := range details {
		trimmed[k] = trimLongSyncStrings(v, 2048, 0)
	}
	trimmed["_truncated"] = true
	if raw, err = common.Marshal(trimmed); err == nil && len(raw) <= maxChannelSyncDetailsBytes {
		return model.LongText(raw)
	}
	compact := make(map[string]any, len(trimmed))
	for k, v := range trimmed {
		if k == "remote_channel" {
			compact[k] = map[string]any{"_truncated": true}
			continue
		}
		compact[k] = v
	}
	compact["_truncated"] = true
	if raw, err = common.Marshal(compact); err == nil {
		return model.LongText(raw)
	}
	return ""
}

func buildChannelSyncDetails(
	fetch ChannelStatsFetch,
	stats *ChannelStats,
	local channelSyncLogLocalContext,
	settlement *channelSyncLogSettlementContext,
	includeRawChannel bool,
) model.LongText {
	details := make(map[string]any, 7)
	if local.Phase != "" {
		details["sync_phase"] = local.Phase
	}

	fetchInfo := make(map[string]any, 7)
	if fetch.HTTPStatus > 0 {
		fetchInfo["http_status"] = fetch.HTTPStatus
	}
	if fetch.FetchedAtMs > 0 {
		fetchInfo["fetched_at_ms"] = fetch.FetchedAtMs
	} else if stats != nil && stats.FetchedAtMs > 0 {
		fetchInfo["fetched_at_ms"] = stats.FetchedAtMs
	}
	if fetch.LatencyMs > 0 {
		fetchInfo["latency_ms"] = fetch.LatencyMs
	} else if stats != nil && stats.LatencyMs > 0 {
		fetchInfo["latency_ms"] = stats.LatencyMs
	}
	if fetch.NotFound {
		fetchInfo["not_found"] = true
	}
	if fetch.RetryAfter != "" {
		fetchInfo["retry_after"] = fetch.RetryAfter
	}
	if strings.TrimSpace(fetch.Error) != "" {
		fetchInfo["error"] = strings.TrimSpace(fetch.Error)
	}
	if fetch.ResponseBody != nil {
		fetchInfo["response_body"] = fetch.ResponseBody
	}
	if len(fetchInfo) > 0 {
		details["fetch"] = fetchInfo
	}

	if stats != nil {
		parsed := map[string]any{
			"usage_final":        stats.UsageFinal,
			"activation_pending": stats.ActivationPending,
		}
		if stats.Group != "" {
			parsed["remote_group"] = stats.Group
		}
		if stats.RawStatus != nil {
			parsed["remote_status_raw"] = *stats.RawStatus
		}
		if stats.Status != nil {
			parsed["remote_status"] = *stats.Status
		}
		if stats.UsedQuota != nil {
			parsed["used_quota"] = *stats.UsedQuota
		}
		if stats.UsageSnapshotMs != nil {
			parsed["usage_snapshot_ms"] = *stats.UsageSnapshotMs
		}
		if stats.RawBanReason != nil {
			parsed["ban_reason_raw"] = *stats.RawBanReason
		}
		if stats.BanReason != nil {
			parsed["ban_reason"] = *stats.BanReason
		}
		if stats.RawBanTime != nil {
			parsed["ban_time_raw"] = *stats.RawBanTime
		}
		if stats.BanTime != nil {
			parsed["ban_time"] = *stats.BanTime
		}
		if stats.RemoteMessage != "" {
			parsed["remote_message"] = stats.RemoteMessage
		}
		details["parsed"] = parsed
	}

	details["local"] = local
	if settlement != nil {
		details["settlement"] = settlement
	}
	if includeRawChannel && stats != nil && len(stats.RawChannel) > 0 {
		details["remote_channel"] = stats.RawChannel
	}
	if stats != nil && stats.GatewaySummary != nil {
		details["security_gateway_summary"] = stats.GatewaySummary
	}
	return encodeChannelSyncDetails(details)
}

func buildChannelSyncLog(
	syncedAt int64,
	channelID int,
	downstream string,
	downstreamGroup string,
	remoteChannelID int,
	sourceTable string,
	prevQuota *int64,
	prevBanReason *string,
	prevBanTime *int64,
	fetch ChannelStatsFetch,
	stats *ChannelStats,
	eventOverride string,
	local channelSyncLogLocalContext,
	settlement *channelSyncLogSettlementContext,
) (model.DispatchChannelSyncLog, bool) {
	if stats == nil {
		if eventOverride == model.DispatchChannelEventFinalized {
			return model.DispatchChannelSyncLog{
				SyncedAt:        syncedAt,
				ChannelId:       channelID,
				Downstream:      downstream,
				DownstreamGroup: downstreamGroup,
				RemoteChannelId: remoteChannelID,
				SourceTable:     sourceTable,
				Status:          model.DispatchSyncStatusSuccess,
				Event:           model.DispatchChannelEventFinalized,
				PrevUsedQuota:   cloneInt64Ptr(prevQuota),
				UsedQuota:       cloneInt64Ptr(prevQuota),
				BanReason:       ptrStringValue(prevBanReason),
				BanTime:         cloneInt64Ptr(prevBanTime),
				ErrorMessage:    fetch.Error,
				Details:         buildChannelSyncDetails(fetch, nil, local, settlement, true),
			}, true
		}
		errMsg := strings.TrimSpace(fetch.Error)
		if errMsg == "" {
			errMsg = "Failed to fetch downstream channel stats"
		}
		return model.DispatchChannelSyncLog{
			SyncedAt:        syncedAt,
			ChannelId:       channelID,
			Downstream:      downstream,
			DownstreamGroup: downstreamGroup,
			RemoteChannelId: remoteChannelID,
			SourceTable:     sourceTable,
			Status:          model.DispatchSyncStatusFailed,
			Event:           model.DispatchChannelEventFetchFailed,
			PrevUsedQuota:   cloneInt64Ptr(prevQuota),
			ErrorMessage:    errMsg,
			Details:         buildChannelSyncDetails(fetch, nil, local, settlement, true),
		}, true
	}
	delta := computeUsageSyncDelta(prevQuota, stats.UsedQuota)
	event := eventOverride
	if event == "" {
		switch {
		case delta != 0:
			event = model.DispatchChannelEventQuotaChanged
		case banMetadataChanged(prevBanReason, stats.BanReason, prevBanTime, stats.BanTime):
			event = model.DispatchChannelEventBanUpdated
		default:
			return model.DispatchChannelSyncLog{}, false
		}
	}
	group := downstreamGroup
	if group == "" {
		group = stats.Group
	}
	loggedQuota := cloneInt64Ptr(stats.UsedQuota)
	if loggedQuota == nil {
		loggedQuota = cloneInt64Ptr(prevQuota)
	}
	return model.DispatchChannelSyncLog{
		SyncedAt:          syncedAt,
		ChannelId:         channelID,
		Downstream:        downstream,
		DownstreamGroup:   group,
		RemoteChannelId:   remoteChannelID,
		RemoteChannelName: stats.Name,
		SourceTable:       sourceTable,
		Status:            model.DispatchSyncStatusSuccess,
		Event:             event,
		PrevUsedQuota:     cloneInt64Ptr(prevQuota),
		UsedQuota:         loggedQuota,
		DeltaQuota:        delta,
		RemoteStatus:      cloneIntPtr(stats.Status),
		BanReason:         ptrStringValue(stats.BanReason),
		BanTime:           cloneInt64Ptr(stats.BanTime),
		Details:           buildChannelSyncDetails(fetch, stats, local, settlement, event != model.DispatchChannelEventQuotaChanged),
	}, true
}

func deletedChannelDisabledStats(prevQuota *int64, prevBanReason *string, prevBanTime *int64, errMsg string, now int64) *ChannelStats {
	st := 3
	reason := prevBanReason
	if reason == nil || strings.TrimSpace(*reason) == "" {
		msg := strings.TrimSpace(errMsg)
		if msg == "" {
			msg = "下游渠道不存在"
		}
		r := "[已删除] " + msg
		reason = &r
	}
	banTime := prevBanTime
	if banTime == nil || *banTime <= 0 {
		bt := now
		banTime = &bt
	}
	return &ChannelStats{
		UsedQuota:   cloneInt64Ptr(prevQuota),
		Status:      &st,
		BanReason:   reason,
		BanTime:     banTime,
		UsageFinal:  true,
		FetchedAtMs: now * 1000,
	}
}

// applyObservedUsage stores fetched stats together with their ledger increase and
// returns the quota they replaced. On failure nothing is stored, so the next sync
// measures the same increase again.
func applyObservedUsage(syncedAt int64, channelID int, downstream string, group string, remoteID int, stats *ChannelStats, status string) (*int64, bool) {
	prev, err := model.ApplyDispatchUsageObservation(model.DispatchUsageObservation{
		SyncedAt:        syncedAt,
		ChannelId:       channelID,
		Downstream:      downstream,
		DownstreamGroup: group,
		RemoteChannelId: remoteID,
		UsedQuota:       stats.UsedQuota,
		BanReason:       stats.BanReason,
		BanTime:         stats.BanTime,
		Status:          status,
	})
	if err != nil {
		common.SysError(common.LogText("failed to store dispatcher usage of channel %d on %s #%d: %s", channelID, downstream, remoteID, err.Error()))
		return nil, false
	}
	return prev, true
}

func (r *Runner) UsageSync(ctx context.Context, cfg model.DispatchConfig, force bool, snapshot map[usageTarget]ChannelStatsFetch) (UsageSyncReport, error) {
	report := UsageSyncReport{}
	if err := ctx.Err(); err != nil {
		return report, err
	}
	syncedAt := time.Now().Unix()
	dsMap := cfg.DownstreamMap()
	enabledDS := make(map[string]bool)
	for _, ds := range cfg.Downstreams {
		if ds.Enabled {
			enabledDS[ds.Name] = true
		}
	}

	okRows, err := model.OKDispatchMappings()
	if err != nil {
		return report, err
	}
	byChannel := make(map[int][]model.DispatchMapping)
	for _, m := range okRows {
		byChannel[m.ChannelId] = append(byChannel[m.ChannelId], m)
	}
	liveHistRows, err := model.LiveDispatchHistoryRows()
	if err != nil {
		return report, err
	}
	liveHistByChannel := make(map[int][]model.DispatchHistory)
	for _, h := range liveHistRows {
		liveHistByChannel[h.ChannelId] = append(liveHistByChannel[h.ChannelId], h)
		if _, exists := byChannel[h.ChannelId]; !exists {
			byChannel[h.ChannelId] = nil
		}
	}

	observations := make(map[usageTarget]*ChannelStats)
	if snapshot != nil {
		for k, v := range snapshot {
			if v.Stats != nil {
				observations[k] = v.Stats
			} else if v.NotFound {
				observations[k] = deletedChannelDisabledStats(nil, nil, nil, v.Error, syncedAt)
			} else {
				observations[k] = nil
			}
		}
	}

	recomputeCIDs := make(map[int]bool)
	channelSyncTimes := make(map[int]int64)
	type keywordAutoDisableCandidate struct {
		downstream string
		remoteID   int
		reason     string
	}
	keywordAutoDisable := make(map[int]keywordAutoDisableCandidate)
	recordKeywordAutoDisable := func(masterID int, downstream string, remoteID int, stats *ChannelStats) {
		if !cfg.UsageDeadHandling || stats == nil || stats.ActivationPending ||
			stats.Status == nil || *stats.Status != common.ChannelStatusAutoDisabled ||
			stats.RawBanReason == nil {
			return
		}
		rawReason := strings.TrimSpace(*stats.RawBanReason)
		if rawReason == "" {
			return
		}
		matched, _ := service.AcSearch(strings.ToLower(rawReason), operation_setting.AutomaticDisableKeywords, true)
		if !matched {
			return
		}
		cand := keywordAutoDisableCandidate{
			downstream: downstream,
			remoteID:   remoteID,
			reason:     fmt.Sprintf("[下游自动禁用] %s #%d: %s", downstream, remoteID, truncateString(rawReason, 1000)),
		}
		if prev, exists := keywordAutoDisable[masterID]; !exists ||
			cand.downstream < prev.downstream ||
			(cand.downstream == prev.downstream && cand.remoteID < prev.remoteID) {
			keywordAutoDisable[masterID] = cand
		}
	}
	for masterID, legs := range byChannel {
		for _, h := range liveHistByChannel[masterID] {
			ds, ok := dsMap[h.Downstream]
			if !ok || !ds.Enabled {
				continue
			}
			key := usageTarget{downstream: h.Downstream, remoteID: h.RemoteChannelId}
			var fetch ChannelStatsFetch
			if snapshot != nil {
				val, inSnap := snapshot[key]
				if !inSnap {
					continue
				}
				fetch = val
			} else if client, cErr := r.getClient(cfg, h.Downstream); cErr == nil {
				fetch = client.FetchChannelStats(ctx, h.RemoteChannelId)
			} else {
				fetch = ChannelStatsFetch{Error: SafeFailure(cErr)}
			}
			localHist := channelSyncLogLocalContext{
				Phase:         "live_history",
				PrevStatus:    h.Status,
				PrevBanReason: h.BanReason,
				PrevBanTime:   cloneInt64Ptr(h.BanTime),
				HistoryId:     h.Id,
				RetiredAt:     h.RetiredAt,
			}
			stats := fetch.Stats
			if stats == nil && fetch.NotFound {
				delStats := deletedChannelDisabledStats(h.UsedQuota, h.BanReason, h.BanTime, fetch.Error, syncedAt)
				observations[key] = delStats
				channelSyncTimes[masterID] = max(channelSyncTimes[masterID], syncedAt)
				prevQuota, applied := applyObservedUsage(syncedAt, masterID, h.Downstream, h.DownstreamGroup, h.RemoteChannelId, delStats, "dead")
				if !applied {
					continue
				}
				if fErr := model.FinalizeDispatchSettlement(h.Downstream, h.RemoteChannelId, syncedAt); fErr == nil {
					report.Finalized++
				}
				localHist.NextStatus = "dead"
				if entry, ok := buildChannelSyncLog(syncedAt, masterID, h.Downstream, h.DownstreamGroup, h.RemoteChannelId, "dispatch_history", prevQuota, h.BanReason, h.BanTime, fetch, delStats, model.DispatchChannelEventFinalized, localHist, nil); ok {
					report.ChannelLogs = append(report.ChannelLogs, entry)
				}
				continue
			}
			observations[key] = stats
			if stats == nil {
				localHist.NextStatus = h.Status
				if entry, ok := buildChannelSyncLog(syncedAt, masterID, h.Downstream, h.DownstreamGroup, h.RemoteChannelId, "dispatch_history", h.UsedQuota, h.BanReason, h.BanTime, fetch, nil, "", localHist, nil); ok {
					report.ChannelLogs = append(report.ChannelLogs, entry)
				}
				continue
			}
			histSyncSec := stats.FetchedAtMs / 1000
			if histSyncSec <= 0 {
				histSyncSec = syncedAt
			}
			channelSyncTimes[masterID] = max(channelSyncTimes[masterID], histSyncSec)
			stDead := stats.Status != nil && (*stats.Status == 2 || *stats.Status == 3) && !stats.ActivationPending
			nextStatus := "ok"
			eventOverride := ""
			if stDead {
				nextStatus = "dead"
				eventOverride = model.DispatchChannelEventMarkedDead
			}
			prevQuota := h.UsedQuota
			if stDead || dispatchStatsChanged(h.UsedQuota, h.BanReason, h.BanTime, stats) {
				var applied bool
				if prevQuota, applied = applyObservedUsage(syncedAt, masterID, h.Downstream, h.DownstreamGroup, h.RemoteChannelId, stats, nextStatus); !applied {
					continue
				}
				if !equalInt64Ptr(h.UsedQuota, stats.UsedQuota) || stDead {
					recomputeCIDs[masterID] = true
				}
			}
			localHist.NextStatus = nextStatus
			if entry, ok := buildChannelSyncLog(syncedAt, masterID, h.Downstream, h.DownstreamGroup, h.RemoteChannelId, "dispatch_history", prevQuota, h.BanReason, h.BanTime, fetch, stats, eventOverride, localHist, nil); ok {
				report.ChannelLogs = append(report.ChannelLogs, entry)
			}
		}

		for _, leg := range legs {
			ds, ok := dsMap[leg.Downstream]
			if !ok || !ds.Enabled {
				continue
			}
			rid := leg.RemoteChannelId
			if rid == nil {
				if leg.IdentityId == nil {
					continue
				}
				identity, iErr := model.GetDispatchIdentity(*leg.IdentityId)
				if iErr != nil || identity == nil {
					continue
				}
				client, cErr := r.getClient(cfg, leg.Downstream)
				if cErr != nil {
					continue
				}
				foundID, fErr := client.FindDispatchChannel(ctx, identity.Name, leg.DownstreamGroup)
				if fErr != nil || foundID == nil {
					continue
				}
				_ = model.SetDispatchRemoteID(masterID, leg.Downstream, leg.DownstreamGroup, *foundID)
				rid = foundID
			}
			key := usageTarget{downstream: leg.Downstream, remoteID: *rid}
			var fetch ChannelStatsFetch
			if snapshot != nil {
				val, inSnap := snapshot[key]
				if !inSnap {
					continue
				}
				fetch = val
			} else if client, cErr := r.getClient(cfg, leg.Downstream); cErr == nil {
				fetch = client.FetchChannelStats(ctx, *rid)
			} else {
				fetch = ChannelStatsFetch{Error: SafeFailure(cErr)}
			}
			localLeg := channelSyncLogLocalContext{
				Phase:         "live_mapping",
				PrevStatus:    leg.Status,
				PrevBanReason: leg.BanReason,
				PrevBanTime:   cloneInt64Ptr(leg.BanTime),
				MappingId:     leg.Id,
				IdentityId:    cloneIntPtr(leg.IdentityId),
				Attempts:      leg.Attempts,
				CreatedAt:     leg.CreatedAt,
				UpdatedAt:     leg.UpdatedAt,
			}
			stats := fetch.Stats
			if stats == nil && fetch.NotFound {
				delStats := deletedChannelDisabledStats(leg.UsedQuota, leg.BanReason, leg.BanTime, fetch.Error, syncedAt)
				observations[key] = delStats
				channelSyncTimes[masterID] = max(channelSyncTimes[masterID], syncedAt)
				prevQuota, applied := applyObservedUsage(syncedAt, masterID, leg.Downstream, leg.DownstreamGroup, *rid, delStats, "")
				if !applied {
					continue
				}
				_ = model.MarkDispatchDead(masterID, leg.Downstream, leg.DownstreamGroup)
				if fErr := model.FinalizeDispatchSettlement(leg.Downstream, *rid, syncedAt); fErr == nil {
					report.Finalized++
				}
				localLeg.NextStatus = "dead"
				if entry, ok := buildChannelSyncLog(syncedAt, masterID, leg.Downstream, leg.DownstreamGroup, *rid, "dispatch", prevQuota, leg.BanReason, leg.BanTime, fetch, delStats, model.DispatchChannelEventFinalized, localLeg, nil); ok {
					report.ChannelLogs = append(report.ChannelLogs, entry)
				}
				continue
			}
			observations[key] = stats
			if stats == nil {
				localLeg.NextStatus = leg.Status
				if entry, ok := buildChannelSyncLog(syncedAt, masterID, leg.Downstream, leg.DownstreamGroup, *rid, "dispatch", leg.UsedQuota, leg.BanReason, leg.BanTime, fetch, nil, "", localLeg, nil); ok {
					report.ChannelLogs = append(report.ChannelLogs, entry)
				}
				continue
			}
			legSyncSec := stats.FetchedAtMs / 1000
			if legSyncSec <= 0 {
				legSyncSec = syncedAt
			}
			channelSyncTimes[masterID] = max(channelSyncTimes[masterID], legSyncSec)
			statsChanged := dispatchStatsChanged(leg.UsedQuota, leg.BanReason, leg.BanTime, stats)
			prevQuota := leg.UsedQuota
			if statsChanged {
				var applied bool
				if prevQuota, applied = applyObservedUsage(syncedAt, masterID, leg.Downstream, leg.DownstreamGroup, *rid, stats, ""); !applied {
					continue
				}
			}
			recordKeywordAutoDisable(masterID, leg.Downstream, *rid, stats)
			eventOverride := ""
			markedDead := stats.Status != nil && (*stats.Status == 2 || *stats.Status == 3) && !stats.ActivationPending
			localLeg.NextStatus = "ok"
			if markedDead {
				_ = model.MarkDispatchDead(masterID, leg.Downstream, leg.DownstreamGroup)
				eventOverride = model.DispatchChannelEventMarkedDead
				localLeg.NextStatus = "dead"
			}
			if !equalInt64Ptr(leg.UsedQuota, stats.UsedQuota) || markedDead {
				recomputeCIDs[masterID] = true
			}
			if entry, ok := buildChannelSyncLog(syncedAt, masterID, leg.Downstream, leg.DownstreamGroup, *rid, "dispatch", prevQuota, leg.BanReason, leg.BanTime, fetch, stats, eventOverride, localLeg, nil); ok {
				report.ChannelLogs = append(report.ChannelLogs, entry)
			}
		}
	}

	deadRows, err := model.DeadDispatchUsageRows(force, enabledDS)
	if err != nil {
		return report, err
	}
	for _, h := range deadRows {
		key := usageTarget{downstream: h.Downstream, remoteID: h.RemoteChannelId}
		if snapshot != nil {
			if _, inSnap := snapshot[key]; !inSnap {
				continue
			}
		}
		ds, ok := dsMap[h.Downstream]
		if !ok || !ds.Enabled {
			report.DisabledDownstream++
			continue
		}
		nowSec := time.Now().Unix()
		due, dErr := model.DispatchSettlementDue(h.Downstream, h.RemoteChannelId, h.BanTime, nowSec)
		if dErr != nil {
			continue
		}
		report.DeadRequested++
		var fetch ChannelStatsFetch
		if snapshot != nil {
			fetch = snapshot[key]
		} else if client, cErr := r.getClient(cfg, h.Downstream); cErr == nil {
			fetch = client.FetchChannelStats(ctx, h.RemoteChannelId)
		} else {
			fetch = ChannelStatsFetch{Error: SafeFailure(cErr)}
		}
		localDead := channelSyncLogLocalContext{
			Phase:         "dead_settlement",
			PrevStatus:    "dead",
			NextStatus:    "dead",
			PrevBanReason: h.BanReason,
			PrevBanTime:   cloneInt64Ptr(h.BanTime),
			HistoryId:     h.HistoryId,
		}
		settlementCtx := &channelSyncLogSettlementContext{
			DueAt:          h.SettlementDueAt,
			EffectiveDueAt: due,
			CompletedAt:    cloneInt64Ptr(h.SettlementCompletedAt),
			StableSince:    cloneInt64Ptr(h.SettlementStableSince),
			LastAttemptAt:  cloneInt64Ptr(h.SettlementLastAttemptAt),
		}
		stats := fetch.Stats
		if stats == nil && fetch.NotFound {
			delStats := deletedChannelDisabledStats(h.UsedQuota, h.BanReason, h.BanTime, fetch.Error, nowSec)
			observations[key] = delStats
			channelSyncTimes[h.ChannelId] = max(channelSyncTimes[h.ChannelId], nowSec)
			prevQuota := h.UsedQuota
			if dispatchStatsChanged(h.UsedQuota, h.BanReason, h.BanTime, delStats) {
				var applied bool
				if prevQuota, applied = applyObservedUsage(syncedAt, h.ChannelId, h.Downstream, h.DownstreamGroup, h.RemoteChannelId, delStats, ""); !applied {
					continue
				}
			}
			if fErr := model.FinalizeDispatchSettlement(h.Downstream, h.RemoteChannelId, nowSec); fErr == nil {
				report.Finalized++
				report.DeadRefreshed++
				settlementCtx.RemoteDisabled = true
				settlementCtx.Finalized = true
				if entry, ok := buildChannelSyncLog(syncedAt, h.ChannelId, h.Downstream, h.DownstreamGroup, h.RemoteChannelId, h.SourceTable, prevQuota, h.BanReason, h.BanTime, fetch, delStats, model.DispatchChannelEventFinalized, localDead, settlementCtx); ok {
					report.ChannelLogs = append(report.ChannelLogs, entry)
				}
				continue
			}
		}
		observations[key] = stats
		if stats == nil {
			_ = model.RecordDispatchSettlementAttempt(h.Downstream, h.RemoteChannelId, nowSec)
			report.DeadFailed++
			if entry, ok := buildChannelSyncLog(syncedAt, h.ChannelId, h.Downstream, h.DownstreamGroup, h.RemoteChannelId, h.SourceTable, h.UsedQuota, h.BanReason, h.BanTime, fetch, nil, "", localDead, settlementCtx); ok {
				report.ChannelLogs = append(report.ChannelLogs, entry)
			}
			continue
		}
		fetchedSec := stats.FetchedAtMs / 1000
		if fetchedSec <= 0 {
			fetchedSec = nowSec
		}
		channelSyncTimes[h.ChannelId] = max(channelSyncTimes[h.ChannelId], fetchedSec)
		remoteDisabled := stats.Status != nil && (*stats.Status == 2 || *stats.Status == 3) && !stats.ActivationPending
		remoteActive := stats.Status != nil && *stats.Status == 1 && !stats.ActivationPending
		if !remoteDisabled {
			_ = model.ReopenDispatchSettlement(h.Downstream, h.RemoteChannelId, fetchedSec+1800)
		} else if stats.BanTime != nil && *stats.BanTime > 0 && *stats.BanTime <= fetchedSec && *stats.BanTime+1800 > due {
			due = *stats.BanTime + 1800
			_ = model.ReopenDispatchSettlement(h.Downstream, h.RemoteChannelId, due)
		}
		usageFinal := stats.UsageFinal && (stats.UsageSnapshotMs == nil || *stats.UsageSnapshotMs >= due*1000)
		// Supplier downstreams (e.g. man) can leave historical dead channels in "updating"/"partial"
		// indefinitely (orphaned pending_count or evicted cache). Keep strict finality for 24h after
		// due_at, then allow entering the 7-day stabilization window where late quota updates still
		// land and reset the 7-day countdown. Do not reopen already-settled rows on transient !usageFinal.
		const deadUsageFinalFallbackSeconds int64 = 24 * 3600
		fallbackSettle := fetchedSec >= due+deadUsageFinalFallbackSeconds
		settlementCtx.EffectiveDueAt = due
		settlementCtx.RemoteDisabled = remoteDisabled
		settlementCtx.RemoteActive = remoteActive
		settlementCtx.UsageFinalEffective = usageFinal
		settlementCtx.FallbackSettle = fallbackSettle
		prevQuota := h.UsedQuota
		if dispatchStatsChanged(h.UsedQuota, h.BanReason, h.BanTime, stats) {
			var applied bool
			if prevQuota, applied = applyObservedUsage(syncedAt, h.ChannelId, h.Downstream, h.DownstreamGroup, h.RemoteChannelId, stats, ""); !applied {
				continue
			}
		}
		if h.SourceTable == "dispatch" {
			recordKeywordAutoDisable(h.ChannelId, h.Downstream, h.RemoteChannelId, stats)
		}
		eventOverride := ""
		if remoteActive {
			if n, rErr := model.RestoreActiveDispatchMapping(h.Downstream, h.RemoteChannelId); rErr == nil {
				report.Reactivated += int(n)
				if n > 0 {
					eventOverride = model.DispatchChannelEventReactivated
					localDead.NextStatus = "ok"
					recomputeCIDs[h.ChannelId] = true
				}
			}
		}
		usageChanged := computeUsageSyncDelta(h.UsedQuota, stats.UsedQuota) != 0
		if usageChanged {
			recomputeCIDs[h.ChannelId] = true
		}
		report.DeadRefreshed++
		if remoteDisabled && fetchedSec >= due && ((stats.UsedQuota != nil && usageFinal) || fallbackSettle) {
			finalized, firstSettled, sErr := model.SettleDispatchUsage(h.Downstream, h.RemoteChannelId, nowSec, usageChanged)
			if sErr == nil {
				report.Settled++
				settlementCtx.Settled = true
				settlementCtx.FirstSettled = firstSettled
				settlementCtx.Finalized = finalized
				switch {
				case finalized:
					report.Finalized++
					if eventOverride == "" {
						eventOverride = model.DispatchChannelEventFinalized
					}
				case firstSettled:
					if eventOverride == "" {
						eventOverride = model.DispatchChannelEventSettled
					}
				default:
					if eventOverride == "" {
						eventOverride = model.DispatchChannelEventPostBanMonitor
					}
				}
			}
		} else if !remoteActive {
			// Advance last_attempt_at even when settlement is not ready (e.g. UsageFinal=false)
			// so persistent dead-queue ordering rotates past this channel instead of starving older ones.
			_ = model.RecordDispatchSettlementAttempt(h.Downstream, h.RemoteChannelId, nowSec)
			if remoteDisabled && eventOverride == "" {
				if fetchedSec < due {
					eventOverride = model.DispatchChannelEventBanRecheck
				} else {
					eventOverride = model.DispatchChannelEventPostBanMonitor
				}
			}
		}
		if entry, ok := buildChannelSyncLog(syncedAt, h.ChannelId, h.Downstream, h.DownstreamGroup, h.RemoteChannelId, h.SourceTable, prevQuota, h.BanReason, h.BanTime, fetch, stats, eventOverride, localDead, settlementCtx); ok {
			report.ChannelLogs = append(report.ChannelLogs, entry)
		}
	}

	nowMs := time.Now().UnixMilli()
	healthObs := make([]model.DispatchHealthObservation, 0, len(observations))
	if len(observations) > 0 {
		report.Downstreams = make(map[string]DownstreamUsageSyncStat)
	}
	for key, stats := range observations {
		report.TargetCount++
		dsStat := report.Downstreams[key.downstream]
		dsStat.Total++
		var st *int
		checkedMs := nowMs
		if stats != nil {
			report.SuccessCount++
			dsStat.OK++
			if stats.FetchedAtMs > 0 {
				checkedMs = stats.FetchedAtMs
			}
			if !stats.ActivationPending && stats.Status != nil && (*stats.Status == 1 || *stats.Status == 2 || *stats.Status == 3) {
				v := *stats.Status
				st = &v
			}
		} else {
			report.FailedCount++
			dsStat.Failed++
		}
		report.Downstreams[key.downstream] = dsStat
		healthObs = append(healthObs, model.DispatchHealthObservation{
			Downstream:      key.downstream,
			RemoteChannelId: key.remoteID,
			Status:          st,
			CheckedAtMs:     checkedMs,
		})
	}
	if err := model.RecordDispatchDownstreamHealth(healthObs); err != nil {
		return report, err
	}
	if len(channelSyncTimes) > 0 {
		if _, err := model.UpdateChannelLastSyncTimeBatch(channelSyncTimes); err != nil {
			return report, err
		}
	}

	if cfg.UsageDeadHandling && len(keywordAutoDisable) > 0 {
		masterIDs := make([]int, 0, len(keywordAutoDisable))
		for masterID := range keywordAutoDisable {
			masterIDs = append(masterIDs, masterID)
		}
		slices.Sort(masterIDs)
		for _, masterID := range masterIDs {
			if disabled, dErr := model.AutoDisableMasterChannel(masterID, keywordAutoDisable[masterID].reason); dErr == nil && disabled {
				report.AutoDisabled++
			}
		}
	}

	cids := make([]int, 0, len(recomputeCIDs))
	for cid := range recomputeCIDs {
		cids = append(cids, cid)
	}
	if len(cids) > 0 {
		quotaUpdates, overflowCount, err := model.DispatchChannelTotalQuotasBatch(cids)
		if err != nil {
			return report, err
		}
		report.OverflowCount = overflowCount
		if overflowCount > 0 {
			common.SysError(common.LogText("dispatcher quota sum exceeded int64 range for %d channels", overflowCount))
		}
		if len(quotaUpdates) > 0 {
			changed, err := model.UpdateChannelUsedQuotaBatch(quotaUpdates)
			if err != nil {
				return report, err
			}
			report.ChannelsUpdated = int(changed)
		}
	}
	return report, nil
}

func (r *Runner) GroupSync(ctx context.Context, cfg model.DispatchConfig) error {
	skip := make(map[string]bool, len(cfg.GroupSyncSkip))
	for _, g := range cfg.GroupSyncSkip {
		skip[g] = true
	}
	dsMap := cfg.DownstreamMap()
	desired := make(map[string]bool)
	for prefix, dsName := range cfg.RoutePrefixes {
		ds, ok := dsMap[dsName]
		if !ok || !ds.Enabled {
			continue
		}
		client, err := r.getClient(cfg, dsName)
		if err != nil {
			continue
		}
		groups, err := client.GetGroups(ctx)
		if err != nil {
			continue
		}
		for _, g := range groups {
			if skip[g] {
				continue
			}
			desired[prefix+cfg.RouteSeparator+g] = true
		}
	}
	if len(desired) == 0 {
		return nil
	}
	current := ratio_setting.GetGroupRatioCopy()
	changed := false
	for name := range desired {
		if _, exists := current[name]; !exists {
			current[name] = cfg.GroupSyncDefaultRatio
			changed = true
		}
	}
	if changed {
		encoded, err := common.Marshal(current)
		if err != nil {
			return err
		}
		if err := model.UpdateOption("GroupRatio", string(encoded)); err != nil {
			return err
		}
	}
	r.statusMu.Lock()
	r.status.LastGroupSyncAt = time.Now().Unix()
	r.statusMu.Unlock()
	return nil
}

func (r *Runner) startAzureProbe(ctx context.Context, cfg model.DispatchConfig) {
	r.mu.Lock()
	if r.azureRunning {
		r.mu.Unlock()
		return
	}
	r.azureRunning = true
	r.mu.Unlock()

	r.wg.Go(func() {
		defer func() {
			r.mu.Lock()
			r.azureRunning = false
			r.mu.Unlock()
		}()
		if err := r.AzureNewProbe(ctx, cfg); err != nil {
			common.SysError(common.LogText("dispatcher azure probe error: %s", err.Error()))
		}
	})
}

// azureProbeDue reports whether an Azure channel needs a full-model probe:
// either it has never been probed, is missing entries for configured models, or
// has entered a new 24h window anchored to ch.CreatedTime without refreshing
// every configured model.
func azureProbeDue(ch model.Channel, models []string, now int64) bool {
	if len(models) == 0 {
		return false
	}
	entries, err := model.ParseAzureMetaEntries(ch.AzureMeta)
	if err != nil || len(entries) == 0 {
		return true
	}
	var dueAt int64
	if ch.CreatedTime > 0 && now >= ch.CreatedTime {
		dueAt = ch.CreatedTime + ((now-ch.CreatedTime)/azureFullRefreshPeriod)*azureFullRefreshPeriod
	} else {
		dueAt = now - azureFullRefreshPeriod + 1
	}
	probedAtByModel := make(map[string]int64, len(entries))
	for _, entry := range entries {
		name, _ := entry["model"].(string)
		key := strings.ToLower(strings.TrimSpace(name))
		if key == "" {
			continue
		}
		var ts int64
		switch v := entry["probed_at"].(type) {
		case float64:
			ts = int64(v)
		case int64:
			ts = v
		case int:
			ts = int64(v)
		}
		if prev, ok := probedAtByModel[key]; !ok || ts > prev {
			probedAtByModel[key] = ts
		}
	}
	for _, modelName := range models {
		key := strings.ToLower(strings.TrimSpace(modelName))
		ts, ok := probedAtByModel[key]
		if !ok || ts < dueAt {
			return true
		}
	}
	return false
}

func (r *Runner) AzureNewProbe(ctx context.Context, cfg model.DispatchConfig) error {
	table, err := model.GetAzureTierTable()
	if err != nil {
		return err
	}
	var channels []model.Channel
	if err := model.DB.Where("type = ? AND status = ?", constant.ChannelTypeAzure, common.ChannelStatusEnabled).
		Order("id DESC").Find(&channels).Error; err != nil {
		return err
	}
	for _, ch := range channels {
		if ctx.Err() != nil {
			break
		}
		baseURL := strings.TrimSpace(ptrStringValue(ch.BaseURL))
		if ch.Key == "" || baseURL == "" || strings.TrimSpace(ch.Models) == "" {
			continue
		}
		models := make([]string, 0, 4)
		seenModels := make(map[string]bool)
		for m := range strings.SplitSeq(ch.Models, ",") {
			m = strings.TrimSpace(m)
			if m == "" {
				continue
			}
			key := strings.ToLower(m)
			if seenModels[key] {
				continue
			}
			seenModels[key] = true
			models = append(models, m)
		}
		if len(models) == 0 || !azureProbeDue(ch, models, time.Now().Unix()) {
			continue
		}
		apiVersion := strings.TrimSpace(ch.Other)
		if apiVersion == "" {
			apiVersion = cfg.AzureDefaultAPIVersion
		}
		var modelMapping map[string]string
		if ch.ModelMapping != nil && strings.TrimSpace(*ch.ModelMapping) != "" {
			_ = common.UnmarshalJsonStr(*ch.ModelMapping, &modelMapping)
		}

		entries := make([]map[string]any, len(models))
		results := make([]AzureProbeResult, len(models))
		sem := make(chan struct{}, min(azureModelProbeWorkers, len(models)))
		var wg sync.WaitGroup
	modelLoop:
		for i, modelName := range models {
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				break modelLoop
			}
			upstreamModel := modelName
			if mapped := strings.TrimSpace(modelMapping[modelName]); mapped != "" {
				upstreamModel = mapped
			}
			wg.Go(func() {
				defer func() { <-sem }()
				if ctx.Err() != nil {
					return
				}
				res := ProbeAzure(channelProbeContext(ctx, ch.CreatorId), baseURL, ch.Key, upstreamModel, apiVersion, table, 10*time.Second)
				if ctx.Err() != nil {
					return
				}
				results[i] = res
				entry := map[string]any{
					"model":     modelName,
					"probed_at": time.Now().Unix(),
				}
				if res.Tier != nil {
					entry["tier"] = *res.Tier
				}
				if res.Region != "" {
					entry["region"] = res.Region
				}
				if res.TPM != nil {
					entry["tpm"] = *res.TPM
				}
				if res.RPM != nil {
					entry["rpm"] = *res.RPM
				}
				if res.Offer != "" {
					entry["offer"] = res.Offer
				}
				if res.Version != "" {
					entry["version"] = res.Version
				}
				if res.Status != nil {
					entry["status"] = *res.Status
				}
				if errDetail := redactOpenAIProbeError(res.Error, ch.Key, baseURL, ""); errDetail != "" {
					entry["err"] = truncateString(errDetail, 2000)
				}
				entries[i] = entry
			})
		}
		wg.Wait()
		if ctx.Err() != nil {
			break
		}
		if _, err := model.SaveAzureProbeMetadata(ch.Id, entries); err != nil {
			common.SysError(fmt.Sprintf("Failed to save Azure probe metadata for channel %d: %v", ch.Id, err))
		}
		anyHealthy := false
		matchedIdx := -1
		for i, res := range results {
			if res.Status != nil && *res.Status >= http.StatusOK && *res.Status < http.StatusMultipleChoices {
				anyHealthy = true
				break
			}
			if matchedIdx >= 0 || res.Status == nil || *res.Status < http.StatusBadRequest || *res.Status == http.StatusProxyAuthRequired {
				continue
			}
			if operation_setting.ShouldDisableByStatusCode(*res.Status) {
				matchedIdx = i
				continue
			}
			if strings.TrimSpace(res.Error) != "" {
				if matched, _ := service.AcSearch(strings.ToLower(res.Error), operation_setting.AutomaticDisableKeywords, true); matched {
					matchedIdx = i
				}
			}
		}
		if !anyHealthy && matchedIdx >= 0 {
			var current model.Channel
			if err := model.DB.First(&current, ch.Id).Error; err == nil &&
				current.Status == common.ChannelStatusEnabled &&
				current.GetAutoBan() &&
				current.Key == ch.Key &&
				ptrStringValue(current.BaseURL) == ptrStringValue(ch.BaseURL) &&
				current.Other == ch.Other {
				matchedRes := results[matchedIdx]
				errDetail := strings.TrimSpace(matchedRes.Error)
				if errDetail != "" {
					errDetail = strings.ReplaceAll(errDetail, ch.Key, "[redacted]")
					if baseURL != "" {
						errDetail = strings.ReplaceAll(errDetail, baseURL, "[redacted]")
					}
				}
				reason := fmt.Sprintf("[Azure配额探测] %s HTTP %d", models[matchedIdx], *matchedRes.Status)
				if errDetail != "" {
					reason = fmt.Sprintf("%s: %s", reason, truncateString(errDetail, 1000))
				}
				if _, dErr := model.AutoDisableMasterChannel(ch.Id, reason); dErr != nil {
					common.SysError(fmt.Sprintf("Failed to auto-disable Azure channel %d after probe failure: %v", ch.Id, dErr))
				}
			}
		}
	}
	r.statusMu.Lock()
	r.status.LastAzureProbeAt = time.Now().Unix()
	r.statusMu.Unlock()
	return nil
}

func (r *Runner) startOpenAIProbe(ctx context.Context, cfg model.DispatchConfig) {
	r.mu.Lock()
	if r.openaiRunning {
		r.mu.Unlock()
		return
	}
	r.openaiRunning = true
	r.mu.Unlock()

	r.wg.Go(func() {
		defer func() {
			r.mu.Lock()
			r.openaiRunning = false
			r.mu.Unlock()
		}()
		if err := r.OpenAINewProbe(ctx, cfg); err != nil {
			common.SysError(common.LogText("dispatcher openai probe error: %s", err.Error()))
		}
	})
}

// openaiProbeDue reports whether an OpenAI channel needs a full-model probe:
// either it has never been probed, is missing entries for configured models, or
// has entered a new 24h window anchored to ch.CreatedTime without refreshing
// every configured model.
func openaiProbeDue(ch model.Channel, models []string, now int64) bool {
	if len(models) == 0 {
		return false
	}
	entries, err := model.ParseOpenAIMetaEntries(ch.OpenAIMeta)
	if err != nil || len(entries) == 0 {
		return true
	}
	var dueAt int64
	if ch.CreatedTime > 0 && now >= ch.CreatedTime {
		dueAt = ch.CreatedTime + ((now-ch.CreatedTime)/azureFullRefreshPeriod)*azureFullRefreshPeriod
	} else {
		dueAt = now - azureFullRefreshPeriod + 1
	}
	probedAtByModel := make(map[string]int64, len(entries))
	for _, entry := range entries {
		name, _ := entry["model"].(string)
		key := strings.ToLower(strings.TrimSpace(name))
		if key == "" {
			continue
		}
		var ts int64
		switch v := entry["probed_at"].(type) {
		case float64:
			ts = int64(v)
		case int64:
			ts = v
		case int:
			ts = int64(v)
		}
		if prev, ok := probedAtByModel[key]; !ok || ts > prev {
			probedAtByModel[key] = ts
		}
	}
	for _, modelName := range models {
		key := strings.ToLower(strings.TrimSpace(modelName))
		ts, ok := probedAtByModel[key]
		if !ok || ts < dueAt {
			return true
		}
	}
	return false
}

func firstNonEmptyKey(raw string) string {
	for line := range strings.SplitSeq(raw, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func (r *Runner) OpenAINewProbe(ctx context.Context, cfg model.DispatchConfig) error {
	table, err := model.GetOpenAITierTable()
	if err != nil {
		return err
	}
	var channels []model.Channel
	if err := model.DB.Where("type = ? AND status = ?", constant.ChannelTypeOpenAI, common.ChannelStatusEnabled).
		Order("id DESC").Find(&channels).Error; err != nil {
		return err
	}
	for _, ch := range channels {
		if ctx.Err() != nil {
			break
		}
		probeKey := firstNonEmptyKey(ch.Key)
		if probeKey == "" || strings.TrimSpace(ch.Models) == "" {
			continue
		}
		models := make([]string, 0, 4)
		seenModels := make(map[string]bool)
		for m := range strings.SplitSeq(ch.Models, ",") {
			m = strings.TrimSpace(m)
			if m == "" {
				continue
			}
			key := strings.ToLower(m)
			if seenModels[key] {
				continue
			}
			seenModels[key] = true
			models = append(models, m)
		}
		if len(models) == 0 || !openaiProbeDue(ch, models, time.Now().Unix()) {
			continue
		}
		baseURL := strings.TrimSpace(ptrStringValue(ch.BaseURL))
		proxyURL := strings.TrimSpace(ch.GetSetting().Proxy)
		var modelMapping map[string]string
		if ch.ModelMapping != nil && strings.TrimSpace(*ch.ModelMapping) != "" {
			_ = common.UnmarshalJsonStr(*ch.ModelMapping, &modelMapping)
		}

		entries := make([]map[string]any, len(models))
		results := make([]OpenAIProbeResult, len(models))
		sem := make(chan struct{}, min(azureModelProbeWorkers, len(models)))
		var wg sync.WaitGroup
	modelLoop:
		for i, modelName := range models {
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				break modelLoop
			}
			upstreamModel := modelName
			if mapped := strings.TrimSpace(modelMapping[modelName]); mapped != "" {
				upstreamModel = mapped
			}
			wg.Go(func() {
				defer func() { <-sem }()
				if ctx.Err() != nil {
					return
				}
				res := r.probeOpenAI(channelProbeContext(ctx, ch.CreatorId), baseURL, probeKey, proxyURL, upstreamModel, table, 10*time.Second)
				if ctx.Err() != nil {
					return
				}
				results[i] = res
				entries[i] = buildOpenAIProbeEntry(modelName, res, time.Now().Unix(), probeKey, baseURL, proxyURL)
			})
		}
		wg.Wait()
		if ctx.Err() != nil {
			break
		}
		if _, err := model.SaveOpenAIProbeMetadata(ch.Id, entries); err != nil {
			common.SysError(fmt.Sprintf("Failed to save OpenAI probe metadata for channel %d: %v", ch.Id, err))
		}
		anyHealthy := false
		matchedIdx := -1
		for i, res := range results {
			if res.Status != nil && *res.Status >= http.StatusOK && *res.Status < http.StatusMultipleChoices {
				anyHealthy = true
				break
			}
			if matchedIdx < 0 && openAIProbeMatchesDisableRules(res) {
				matchedIdx = i
			}
		}
		if !anyHealthy && matchedIdx >= 0 {
			var current model.Channel
			if err := model.DB.First(&current, ch.Id).Error; err == nil &&
				current.Status == common.ChannelStatusEnabled &&
				current.GetAutoBan() &&
				current.Key == ch.Key &&
				ptrStringValue(current.BaseURL) == ptrStringValue(ch.BaseURL) {
				matchedRes := results[matchedIdx]
				reason := formatOpenAIProbeFailureReason("[OpenAI配额探测]", models[matchedIdx], matchedRes, probeKey, baseURL, proxyURL)
				if _, dErr := model.AutoDisableMasterChannel(ch.Id, reason); dErr != nil {
					common.SysError(fmt.Sprintf("Failed to auto-disable OpenAI channel %d after probe failure: %v", ch.Id, dErr))
				}
			}
		}
	}
	r.statusMu.Lock()
	r.status.LastOpenAIProbeAt = time.Now().Unix()
	r.statusMu.Unlock()
	return nil
}

type openAIPrePushOutcome int

const (
	openAIPrePushPassed openAIPrePushOutcome = iota
	openAIPrePushDisabled
	openAIPrePushRetry
)

func (r *Runner) probeOpenAI(ctx context.Context, baseURL string, key string, proxyURL string, modelName string, table model.OpenAITierTable, timeout time.Duration) OpenAIProbeResult {
	fn := r.openAIProbeFn
	if fn == nil {
		fn = ProbeOpenAI
	}
	return fn(ctx, baseURL, key, proxyURL, modelName, table, timeout)
}

// channelProbeContext enforces dial-time SSRF protection whenever the channel
// belongs to a non-root supplier (or an unresolved creator id > 0).
func channelProbeContext(ctx context.Context, creatorID int) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if creatorID <= 0 || model.DB == nil {
		return ctx
	}
	var role int
	err := model.DB.Model(&model.User{}).Select("role").Where("id = ?", creatorID).Take(&role).Error
	if err == nil && role >= common.RoleRootUser {
		return ctx
	}
	return service.WithEnforceSSRFOnDial(ctx)
}

func buildOpenAIProbeEntry(modelName string, res OpenAIProbeResult, probedAt int64, probeKey string, baseURL string, proxyURL string) map[string]any {
	entry := map[string]any{
		"model":     modelName,
		"probed_at": probedAt,
	}
	if res.Tier != nil {
		entry["tier"] = *res.Tier
	}
	if res.TPM != nil {
		entry["tpm"] = *res.TPM
	}
	if res.RPM != nil {
		entry["rpm"] = *res.RPM
	}
	if res.Version != "" {
		entry["version"] = res.Version
	}
	if res.Status != nil {
		entry["status"] = *res.Status
	}
	if errDetail := redactOpenAIProbeError(res.Error, probeKey, baseURL, proxyURL); errDetail != "" {
		entry["err"] = truncateString(errDetail, 2000)
	}
	return entry
}

func openAIProbeMatchesDisableRules(res OpenAIProbeResult) bool {
	if res.Status == nil || *res.Status < http.StatusBadRequest || *res.Status == http.StatusProxyAuthRequired {
		return false
	}
	if operation_setting.ShouldDisableByStatusCode(*res.Status) {
		return true
	}
	if strings.TrimSpace(res.Error) != "" {
		if matched, _ := service.AcSearch(strings.ToLower(res.Error), operation_setting.AutomaticDisableKeywords, true); matched {
			return true
		}
	}
	return false
}

func redactOpenAIProbeError(raw string, probeKey string, baseURL string, proxyURL string) string {
	errDetail := strings.TrimSpace(raw)
	if errDetail == "" {
		return ""
	}
	if probeKey != "" {
		errDetail = strings.ReplaceAll(errDetail, probeKey, "[redacted]")
	}
	if baseURL != "" {
		errDetail = strings.ReplaceAll(errDetail, baseURL, "[redacted]")
	}
	if proxyURL != "" {
		errDetail = strings.ReplaceAll(errDetail, proxyURL, "[redacted]")
		if parsed, err := url.Parse(proxyURL); err == nil && parsed.User != nil {
			if userinfo := parsed.User.String(); userinfo != "" {
				errDetail = strings.ReplaceAll(errDetail, userinfo, "[redacted]")
			}
			if pwd, ok := parsed.User.Password(); ok && pwd != "" {
				errDetail = strings.ReplaceAll(errDetail, pwd, "[redacted]")
			}
		}
	}
	return sanitizeSyncString(errDetail)
}

func formatOpenAIProbeFailureReason(prefix string, modelName string, res OpenAIProbeResult, probeKey string, baseURL string, proxyURL string) string {
	errDetail := redactOpenAIProbeError(res.Error, probeKey, baseURL, proxyURL)
	var head string
	if res.Status != nil {
		head = fmt.Sprintf("%s %s HTTP %d", prefix, modelName, *res.Status)
	} else {
		head = fmt.Sprintf("%s %s 探测失败", prefix, modelName)
	}
	if errDetail != "" {
		return fmt.Sprintf("%s: %s", head, truncateString(errDetail, 1000))
	}
	return head
}

func freshOpenAIMetaProbePass(meta *string, modelName string, now int64, windowSeconds int64) (int64, int, bool) {
	entries, err := model.ParseOpenAIMetaEntries(meta)
	if err != nil || len(entries) == 0 {
		return 0, 0, false
	}
	var latestAt int64
	latestStatus := 0
	found := false
	for _, entry := range entries {
		name, _ := entry["model"].(string)
		if !strings.EqualFold(strings.TrimSpace(name), modelName) {
			continue
		}
		var ts int64
		switch v := entry["probed_at"].(type) {
		case float64:
			ts = int64(v)
		case int64:
			ts = v
		case int:
			ts = int64(v)
		}
		if ts <= 0 || (found && ts <= latestAt) {
			continue
		}
		status := 0
		switch v := entry["status"].(type) {
		case float64:
			status = int(v)
		case int64:
			status = int(v)
		case int:
			status = v
		}
		latestAt = ts
		latestStatus = status
		found = true
	}
	if !found || latestStatus < http.StatusOK || latestStatus >= http.StatusMultipleChoices {
		return 0, 0, false
	}
	if now < latestAt || now-latestAt >= windowSeconds {
		return 0, 0, false
	}
	return latestAt, latestStatus, true
}

func (r *Runner) verifyOpenAIPrePush(ctx context.Context, ch *model.Channel) (openAIPrePushOutcome, map[string]any, string) {
	probeKey := firstNonEmptyKey(ch.Key)
	if probeKey == "" {
		msg := "[推送前gpt-6-luna核查] OpenAI 渠道缺少有效 API Key，不派发"
		return openAIPrePushDisabled, map[string]any{
			"model":  openAIPrePushProbeModel,
			"cached": false,
			"error":  "缺少有效 API Key",
		}, msg
	}
	baseURL := strings.TrimSpace(ptrStringValue(ch.BaseURL))
	proxyURL := strings.TrimSpace(ch.GetSetting().Proxy)
	upstreamModel := openAIPrePushProbeModel
	if ch.ModelMapping != nil && strings.TrimSpace(*ch.ModelMapping) != "" {
		var modelMapping map[string]string
		if common.UnmarshalJsonStr(*ch.ModelMapping, &modelMapping) == nil {
			if mapped := strings.TrimSpace(modelMapping[openAIPrePushProbeModel]); mapped != "" {
				upstreamModel = mapped
			}
		}
	}

	now := time.Now().Unix()
	freshWindow := int64(openAIPrePushProbeFreshness.Seconds())

	r.mu.Lock()
	cached, hasCached := r.openAIPrePushCache[ch.Id]
	r.mu.Unlock()
	if hasCached &&
		cached.key == probeKey &&
		cached.baseURL == baseURL &&
		cached.proxyURL == proxyURL &&
		cached.upstreamModel == upstreamModel &&
		now >= cached.probedAt &&
		now-cached.probedAt < freshWindow {
		return openAIPrePushPassed, map[string]any{
			"model":          openAIPrePushProbeModel,
			"upstream_model": upstreamModel,
			"cached":         true,
			"cache_source":   "memory",
			"probed_at":      cached.probedAt,
		}, ""
	}

	if metaAt, metaStatus, ok := freshOpenAIMetaProbePass(ch.OpenAIMeta, openAIPrePushProbeModel, now, freshWindow); ok {
		return openAIPrePushPassed, map[string]any{
			"model":          openAIPrePushProbeModel,
			"upstream_model": upstreamModel,
			"cached":         true,
			"cache_source":   "openai_meta",
			"probed_at":      metaAt,
			"status":         metaStatus,
		}, ""
	}

	table, err := model.GetOpenAITierTable()
	if err != nil {
		table = model.OpenAITierTable{}
	}
	started := time.Now()
	res := r.probeOpenAI(channelProbeContext(ctx, ch.CreatorId), baseURL, probeKey, proxyURL, upstreamModel, table, openAIPrePushProbeTimeout)
	if ctx.Err() != nil {
		return openAIPrePushRetry, nil, ""
	}
	probedAt := time.Now().Unix()
	entry := buildOpenAIProbeEntry(openAIPrePushProbeModel, res, probedAt, probeKey, baseURL, proxyURL)
	if _, saveErr := model.UpsertOpenAIModelProbeMetadata(ch.Id, entry); saveErr != nil {
		common.SysError(fmt.Sprintf("Failed to upsert OpenAI pre-push probe metadata for channel %d: %v", ch.Id, saveErr))
	}

	summary := map[string]any{
		"model":          openAIPrePushProbeModel,
		"upstream_model": upstreamModel,
		"cached":         false,
		"probed_at":      probedAt,
		"latency_ms":     max(0, time.Since(started).Milliseconds()),
	}
	if res.Status != nil {
		summary["status"] = *res.Status
	}
	if res.Tier != nil {
		summary["tier"] = *res.Tier
	}
	if res.TPM != nil {
		summary["tpm"] = *res.TPM
	}
	if res.RPM != nil {
		summary["rpm"] = *res.RPM
	}
	if errDetail := redactOpenAIProbeError(res.Error, probeKey, baseURL, proxyURL); errDetail != "" {
		summary["error"] = truncateString(errDetail, 500)
	}

	if res.Status != nil && *res.Status >= http.StatusOK && *res.Status < http.StatusMultipleChoices {
		r.mu.Lock()
		if r.openAIPrePushCache == nil {
			r.openAIPrePushCache = make(map[int]openAIPrePushCacheEntry)
		}
		if len(r.openAIPrePushCache) > 2048 {
			for cid, item := range r.openAIPrePushCache {
				if probedAt-item.probedAt >= freshWindow {
					delete(r.openAIPrePushCache, cid)
				}
			}
		}
		r.openAIPrePushCache[ch.Id] = openAIPrePushCacheEntry{
			key:           probeKey,
			baseURL:       baseURL,
			proxyURL:      proxyURL,
			upstreamModel: upstreamModel,
			probedAt:      probedAt,
		}
		r.mu.Unlock()
		return openAIPrePushPassed, summary, ""
	}

	reason := formatOpenAIProbeFailureReason("[推送前gpt-6-luna核查]", openAIPrePushProbeModel, res, probeKey, baseURL, proxyURL)
	if openAIProbeMatchesDisableRules(res) {
		var latest model.Channel
		if err := model.DB.First(&latest, ch.Id).Error; err == nil &&
			latest.Status == common.ChannelStatusEnabled &&
			latest.GetAutoBan() &&
			latest.Key == ch.Key &&
			ptrStringValue(latest.BaseURL) == ptrStringValue(ch.BaseURL) {
			disabled, dErr := model.AutoDisableMasterChannel(ch.Id, reason)
			if dErr != nil {
				common.SysError(fmt.Sprintf("Failed to auto-disable OpenAI channel %d after pre-push probe failure: %v", ch.Id, dErr))
			} else {
				summary["auto_disabled"] = disabled
			}
		}
		return openAIPrePushDisabled, summary, reason
	}

	return openAIPrePushRetry, summary, reason
}

func (r *Runner) startDashboardSync(ctx context.Context, cfg model.DispatchConfig) {
	r.mu.Lock()
	if r.dashRunning {
		r.mu.Unlock()
		return
	}
	r.dashRunning = true
	r.mu.Unlock()

	r.wg.Go(func() {
		defer func() {
			r.mu.Lock()
			r.dashRunning = false
			r.mu.Unlock()
		}()
		started := time.Now()
		report, err := RunDashboardSyncWithReport(ctx, cfg)
		if ctx.Err() != nil || errors.Is(err, context.Canceled) {
			common.SysLog(common.LogText("dispatcher dashboard sync cancelled due to shutdown"))
			return
		}
		r.recordDashboardSyncLog(model.DispatchSyncTriggerScheduled, started, report, err)
		if err != nil {
			common.SysError(common.LogText("dispatcher dashboard sync error: %s", err.Error()))
			return
		}
		r.statusMu.Lock()
		r.status.LastDashboardSyncAt = time.Now().Unix()
		r.statusMu.Unlock()
	})
}

func (r *Runner) maybePruneSyncLogs(now time.Time) {
	r.mu.Lock()
	shouldPrune := r.lastSyncLogPrune.IsZero() || now.Sub(r.lastSyncLogPrune) >= time.Hour
	if shouldPrune {
		r.lastSyncLogPrune = now
	}
	r.mu.Unlock()
	if !shouldPrune {
		return
	}
	if err := model.PruneDispatchSyncLogs(model.DispatchSyncLogRetentionSeconds, model.DispatchSyncLogMaxRows); err != nil {
		common.SysError(common.LogText("dispatcher sync log prune error: %s", err.Error()))
	}
	if err := model.PruneDispatchChannelSyncLogs(model.DispatchChannelSyncLogRetentionSeconds, model.DispatchChannelSyncLogMaxRows); err != nil {
		common.SysError(common.LogText("dispatcher channel sync log prune error: %s", err.Error()))
	}
	if err := model.PruneDispatchPushLogs(model.DispatchPushLogRetentionSeconds, model.DispatchPushLogMaxRows); err != nil {
		common.SysError(common.LogText("dispatcher push log prune error: %s", err.Error()))
	}
}

func (r *Runner) recordPushLog(entry *model.DispatchPushLog) {
	if entry == nil {
		return
	}
	if entry.ChannelId > 0 && entry.ChannelName == "" {
		var ch model.Channel
		if err := model.DB.Select("name").First(&ch, entry.ChannelId).Error; err == nil {
			entry.ChannelName = ch.Name
		}
	}
	if entry.RemoteChannelId > 0 && entry.RemoteChannelName == "" && entry.Downstream != "" {
		var rn model.DispatchRemoteName
		if err := model.DB.Where("downstream = ? AND remote_channel_id = ?", entry.Downstream, entry.RemoteChannelId).First(&rn).Error; err == nil {
			entry.RemoteChannelName = rn.Name
		}
	}
	if err := model.CreateDispatchPushLog(entry); err != nil {
		common.SysError(common.LogText("failed to record dispatcher push log: %s", err.Error()))
		return
	}
	r.maybePruneSyncLogs(time.Now())
}

func (r *Runner) persistSyncLog(entry *model.DispatchSyncLog, channelLogs []model.DispatchChannelSyncLog) {
	if err := model.CreateDispatchSyncLog(entry); err != nil {
		common.SysError(common.LogText("failed to record dispatcher sync log: %s", err.Error()))
		return
	}
	for i := range channelLogs {
		channelLogs[i].SyncLogId = entry.Id
		channelLogs[i].SyncType = entry.SyncType
		channelLogs[i].TriggerSource = entry.TriggerSource
	}
	persistChannelSyncLogs(channelLogs)
	r.maybePruneSyncLogs(time.Now())
}

// persistChannelSyncLogs completes channel log entries with master channel
// metadata and stores them. The usage ledger is not updated here: it changes
// together with the stored usage in model.ApplyDispatchUsageObservation.
func persistChannelSyncLogs(channelLogs []model.DispatchChannelSyncLog) {
	if len(channelLogs) > 0 {
		chIDSet := make(map[int]bool, len(channelLogs))
		chIDs := make([]int, 0, len(channelLogs))
		remotePairs := make([][2]any, 0, len(channelLogs))
		for i := range channelLogs {
			if channelLogs[i].ChannelId > 0 && !chIDSet[channelLogs[i].ChannelId] {
				chIDSet[channelLogs[i].ChannelId] = true
				chIDs = append(chIDs, channelLogs[i].ChannelId)
			}
			if channelLogs[i].RemoteChannelName == "" && channelLogs[i].Downstream != "" && channelLogs[i].RemoteChannelId > 0 {
				remotePairs = append(remotePairs, [2]any{channelLogs[i].Downstream, channelLogs[i].RemoteChannelId})
			}
		}
		chMeta, remoteNames := model.LookupDispatchChannelMetaAndRemoteNames(chIDs, remotePairs)
		for i := range channelLogs {
			if meta, ok := chMeta[channelLogs[i].ChannelId]; ok {
				if meta.Name != "" {
					channelLogs[i].ChannelName = meta.Name
				}
				channelLogs[i].CreatorId = meta.CreatorId
				channelLogs[i].ChannelSource = model.DispatchChannelSourceLabel(meta.Type, ptrStringValue(meta.BaseURL))
				if channelLogs[i].Event != model.DispatchChannelEventQuotaChanged {
					masterInfo := map[string]any{
						"type":       meta.Type,
						"status":     meta.Status,
						"used_quota": meta.UsedQuota,
					}
					if meta.Group != "" {
						masterInfo["group"] = meta.Group
					}
					if meta.Tag != nil && strings.TrimSpace(*meta.Tag) != "" {
						masterInfo["tag"] = *meta.Tag
					}
					if meta.Balance != 0 {
						masterInfo["balance"] = meta.Balance
					}
					if meta.CreatedTime > 0 {
						masterInfo["created_time"] = meta.CreatedTime
					}
					if meta.TestTime > 0 {
						masterInfo["test_time"] = meta.TestTime
					}
					if meta.ResponseTime > 0 {
						masterInfo["response_time"] = meta.ResponseTime
					}
					if meta.Priority != nil {
						masterInfo["priority"] = *meta.Priority
					}
					if meta.Weight != nil {
						masterInfo["weight"] = *meta.Weight
					}
					if meta.AutoBan != nil {
						masterInfo["auto_ban"] = *meta.AutoBan
					}
					if meta.Remark != nil && strings.TrimSpace(*meta.Remark) != "" {
						masterInfo["remark"] = *meta.Remark
					}
					if strings.TrimSpace(meta.OtherInfo) != "" {
						masterInfo["other_info"] = sanitizeDownstreamValue(meta.OtherInfo, "other_info", 0)
					}
					if meta.AzureMeta != nil && strings.TrimSpace(*meta.AzureMeta) != "" {
						masterInfo["azure_meta"] = sanitizeDownstreamValue(*meta.AzureMeta, "azure_meta", 0)
					}
					if meta.OpenAIMeta != nil && strings.TrimSpace(*meta.OpenAIMeta) != "" {
						masterInfo["openai_meta"] = sanitizeDownstreamValue(*meta.OpenAIMeta, "openai_meta", 0)
					}
					var detailsMap map[string]any
					if channelLogs[i].Details != "" {
						_ = common.UnmarshalJsonStr(string(channelLogs[i].Details), &detailsMap)
					}
					if detailsMap == nil {
						detailsMap = make(map[string]any, 1)
					}
					detailsMap["master_channel"] = masterInfo
					channelLogs[i].Details = encodeChannelSyncDetails(detailsMap)
				}
			}
			if channelLogs[i].RemoteChannelName == "" {
				if rn := remoteNames[channelLogs[i].Downstream+"\x00"+strconv.Itoa(channelLogs[i].RemoteChannelId)]; rn != "" {
					channelLogs[i].RemoteChannelName = rn
				}
			}
		}
		if err := model.CreateDispatchChannelSyncLogsBatch(channelLogs); err != nil {
			common.SysError(common.LogText("failed to record dispatcher channel sync logs: %s", err.Error()))
		}
	}
}

func (r *Runner) recordUsageSyncLog(syncType string, triggerSource string, started time.Time, report UsageSyncReport, syncErr error) {
	status := model.DispatchSyncStatusSuccess
	errMsg := ""
	switch {
	case syncErr != nil:
		status = model.DispatchSyncStatusFailed
		errMsg = SafeFailure(syncErr)
	case report.TargetCount > 0 && report.SuccessCount == 0 && report.FailedCount > 0:
		status = model.DispatchSyncStatusFailed
		errMsg = fmt.Sprintf("all %d downstream usage fetches failed", report.FailedCount)
	case report.FailedCount > 0 || report.OverflowCount > 0:
		status = model.DispatchSyncStatusPartial
		parts := make([]string, 0, 2)
		if report.FailedCount > 0 {
			parts = append(parts, fmt.Sprintf("%d downstream usage fetches failed", report.FailedCount))
		}
		if report.OverflowCount > 0 {
			parts = append(parts, fmt.Sprintf("%d channels exceeded int64 quota range", report.OverflowCount))
		}
		errMsg = strings.Join(parts, "; ")
	}

	details := ""
	if encoded, err := common.Marshal(report); err == nil {
		details = string(encoded)
	}
	summary := fmt.Sprintf(
		"targets=%d ok=%d failed=%d updated=%d settled=%d finalized=%d reactivated=%d auto_disabled=%d",
		report.TargetCount,
		report.SuccessCount,
		report.FailedCount,
		report.ChannelsUpdated,
		report.Settled,
		report.Finalized,
		report.Reactivated,
		report.AutoDisabled,
	)
	r.persistSyncLog(&model.DispatchSyncLog{
		SyncType:      syncType,
		TriggerSource: triggerSource,
		Status:        status,
		StartedAt:     started.Unix(),
		DurationMs:    max(0, time.Since(started).Milliseconds()),
		TargetCount:   report.TargetCount,
		SuccessCount:  report.SuccessCount,
		FailedCount:   report.FailedCount,
		UpdatedCount:  report.ChannelsUpdated,
		Summary:       summary,
		ErrorMessage:  errMsg,
		Details:       details,
	}, report.ChannelLogs)
}

func (r *Runner) recordDashboardSyncLog(triggerSource string, started time.Time, report DashboardSyncReport, syncErr error) {
	status := model.DispatchSyncStatusSuccess
	errMsg := ""
	switch {
	case syncErr != nil:
		status = model.DispatchSyncStatusFailed
		errMsg = SafeFailure(syncErr)
	case report.ChannelTotalsError != "" && report.SiteTotal > 0 && report.SiteSucceeded == 0:
		status = model.DispatchSyncStatusFailed
		errMsg = report.ChannelTotalsError
	case report.SiteFailed > 0 || report.ChannelTotalsError != "":
		status = model.DispatchSyncStatusPartial
		parts := make([]string, 0, 2)
		if report.ChannelTotalsError != "" {
			parts = append(parts, report.ChannelTotalsError)
		}
		if report.SiteFailed > 0 {
			parts = append(parts, fmt.Sprintf("%d downstream site snapshots failed", report.SiteFailed))
		}
		errMsg = strings.Join(parts, "; ")
	}

	details := ""
	if encoded, err := common.Marshal(report); err == nil {
		details = string(encoded)
	}
	summary := fmt.Sprintf(
		"sites=%d ok=%d failed=%d channel_groups=%d",
		report.SiteTotal,
		report.SiteSucceeded,
		report.SiteFailed,
		report.ChannelTotalsRows,
	)
	r.persistSyncLog(&model.DispatchSyncLog{
		SyncType:      model.DispatchSyncTypeDashboard,
		TriggerSource: triggerSource,
		Status:        status,
		StartedAt:     started.Unix(),
		DurationMs:    max(0, time.Since(started).Milliseconds()),
		TargetCount:   report.SiteTotal,
		SuccessCount:  report.SiteSucceeded,
		FailedCount:   report.SiteFailed,
		UpdatedCount:  report.ChannelTotalsRows,
		Summary:       summary,
		ErrorMessage:  errMsg,
		Details:       details,
	}, nil)
}
