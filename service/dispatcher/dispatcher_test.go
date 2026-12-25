package dispatcher

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func setupDispatcherTestDB(t *testing.T) {
	t.Helper()
	oldDB := model.DB
	oldMainType := common.MainDatabaseType()
	oldLogType := common.LogDatabaseType()
	oldSQLitePath := common.SQLitePath
	t.Cleanup(func() {
		if model.DB != nil {
			if sqlDB, err := model.DB.DB(); err == nil {
				_ = sqlDB.Close()
			}
		}
		model.DB = oldDB
		common.SetDatabaseTypes(oldMainType, oldLogType)
		common.SQLitePath = oldSQLitePath
	})

	dbPath := filepath.Join(t.TempDir(), "dispatcher-test.db")
	db, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	model.DB = db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	common.SQLitePath = dbPath

	// Run AutoMigrate twice to prove schema idempotency.
	for pass := range 2 {
		require.NoError(t, db.AutoMigrate(
			&model.Option{},
			&model.User{},
			&model.Channel{},
			&model.DispatchRequest{},
			&model.DispatchBindingRequest{},
			&model.DispatchMapping{},
			&model.DispatchHistory{},
			&model.DispatchIdentity{},
			&model.DispatchRemoteName{},
			&model.DispatchChannelGroup{},
			&model.DispatchUsageSettlement{},
			&model.DispatchDownstreamHealth{},
			&model.DispatchMeta{},
			&model.DispatchSnapshot{},
			&model.DispatchSyncLog{},
			&model.DispatchChannelSyncLog{},
			&model.DispatchPushLog{},
			&model.DispatchUsageTotal{},
			&model.DispatchUsageHourly{},
		), "AutoMigrate pass %d", pass+1)
	}
}

func TestDispatchConfigPersistenceAndTokenPreservation(t *testing.T) {
	setupDispatcherTestDB(t)

	cfg := model.DefaultDispatchConfig()
	cfg.Enabled = true
	cfg.Downstreams = []model.DispatchDownstreamConfig{
		{
			Name:           "noahgrape",
			BaseURL:        "https://noah.example.com/",
			AuthMode:       "token",
			Token:          "secret-noah-token",
			UserID:         "55",
			SendUserHeader: true,
			Enabled:        true,
			StatisticsMode: "data",
		},
	}
	cfg.RoutePrefixes = map[string]string{"noahgrape": "noahgrape"}

	saved, err := model.SaveDispatchConfig(cfg, false)
	require.NoError(t, err)
	require.NotEmpty(t, saved.Revision)
	assert.Equal(t, "https://noah.example.com", saved.Downstreams[0].BaseURL)

	// Redacted view removes secret token but flags token_configured.
	redacted := model.RedactDispatchConfig(saved)
	assert.Empty(t, redacted.Downstreams[0].Token)
	assert.True(t, redacted.Downstreams[0].TokenConfigured)

	// Saving redacted payload preserves stored token.
	redacted.PollIntervalSeconds = 12
	saved2, err := model.SaveDispatchConfig(redacted, true)
	require.NoError(t, err)
	assert.NotEqual(t, saved.Revision, saved2.Revision)
	assert.Equal(t, "secret-noah-token", saved2.Downstreams[0].Token)
	assert.Equal(t, 12, saved2.PollIntervalSeconds)

	// Stale revision is rejected with ErrDispatchConfigConflict.
	_, err = model.SaveDispatchConfig(redacted, true)
	assert.ErrorIs(t, err, model.ErrDispatchConfigConflict)
}

func TestBuildPayloadNoahAndManContracts(t *testing.T) {
	settingJSON := `{"proxy":"socks5h://u1:p1@1.2.3.4:1080","socks5_proxy_level":"high","security_gateway_random_egress":true,"force_format":true}`
	ch := &model.Channel{
		Id:      10,
		Type:    14,
		Name:    "src",
		Key:     "sk-test-secret",
		Models:  "claude-opus-4-6",
		Setting: &settingJSON,
	}

	// Noahgrape non-OpenAI uses managed_socks5 and strips pool/gateway keys.
	noahPayload, err := BuildPayload(ch, "anthropic", BuildPayloadOptions{
		OverrideName:       "mang-u1-abc",
		ManagedSocks5Proxy: true,
	})
	require.NoError(t, err)
	noahCh := noahPayload["channel"].(map[string]any)
	var noahSetting map[string]any
	require.NoError(t, common.UnmarshalJsonStr(noahCh["setting"].(string), &noahSetting))
	assert.Equal(t, "managed_socks5", noahSetting["mode"])
	assert.Equal(t, "socks5h://u1:p1@1.2.3.4:1080", noahSetting["proxy"])
	assert.Equal(t, true, noahSetting["force_format"])
	assert.NotContains(t, noahSetting, "socks5_proxy_level")
	assert.NotContains(t, noahSetting, "security_gateway_random_egress")

	// Reject domain proxy for Noahgrape managed_socks5.
	badSetting := `{"proxy":"socks5://proxy.example.com:1080"}`
	badCh := &model.Channel{Id: 11, Type: 14, Key: "k", Setting: &badSetting}
	_, err = BuildPayload(badCh, "anthropic", BuildPayloadOptions{ManagedSocks5Proxy: true})
	require.Error(t, err)

	// Man uses top-level security_gateway + deterministic UUIDv5 request_id.
	manPayload1, err := BuildPayload(ch, "claude", BuildPayloadOptions{
		OverrideName:            "mang-u1-abc",
		SupplierSecurityGateway: true,
	})
	require.NoError(t, err)
	manPayload2, err := BuildPayload(ch, "claude", BuildPayloadOptions{
		OverrideName:            "mang-u1-abc",
		SupplierSecurityGateway: true,
	})
	require.NoError(t, err)
	assert.Equal(t, manPayload1["request_id"], manPayload2["request_id"])
	gw := manPayload1["security_gateway"].(map[string]any)
	assert.Equal(t, "custom", gw["mode"])
	assert.Equal(t, "socks5h://u1:p1@1.2.3.4:1080", gw["proxy_address"])
	var manSetting map[string]any
	require.NoError(t, common.UnmarshalJsonStr(manPayload1["channel"].(map[string]any)["setting"].(string), &manSetting))
	assert.Equal(t, "", manSetting["proxy"])
}

func TestNoahAzureDeliveryPriorityAndWeightOverride(t *testing.T) {
	t.Run("noahAzureDeliveryOverrides by tier", func(t *testing.T) {
		meta := func(s string) *string { return &s }
		p12 := int64(12)
		w8 := uint(8)
		w12 := uint(12)
		cases := []struct {
			name         string
			downstream   string
			group        string
			chType       int
			azureMeta    *string
			wantPriority *int64
			wantWeight   *uint
		}{
			{"nil meta keeps default", "noahgrape", "azure_eastus2", constant.ChannelTypeAzure, nil, nil, nil},
			{"anthropic azure without meta keeps default", "noahgrape", "azure", constant.ChannelTypeAnthropic, nil, nil, nil},
			{"tier 1 keeps default", "noahgrape", "azure_eastus2", constant.ChannelTypeAzure, meta(`[{"model":"gpt-5","tier":1}]`), nil, nil},
			{"tier 2 keeps default", "noahgrape", "azure_eastus2", constant.ChannelTypeAzure, meta(`[{"model":"gpt-5","tier":2}]`), nil, nil},
			{"mixed tier 2 and 4 uses min tier 2", "noahgrape", "azure_eastus2", constant.ChannelTypeAzure, meta(`[{"model":"a","tier":2},{"model":"b","tier":4}]`), nil, nil},
			{"tier 3 overrides to 12/8", "noahgrape", "azure_eastus2", constant.ChannelTypeAzure, meta(`[{"model":"gpt-5","tier":3}]`), &p12, &w8},
			{"mixed tier 3 and 5 uses min tier 3 (12/8)", "noahgrape", "azure_swedencentral", constant.ChannelTypeAzure, meta(`[{"model":"a","tier":3},{"model":"b","tier":5}]`), &p12, &w8},
			{"tier 4 overrides to 12/12", "noahgrape", "azure_swedencentral", constant.ChannelTypeAzure, meta(`[{"model":"gpt-5","tier":4}]`), &p12, &w12},
			{"tier 5 overrides to 12/12", "noahgrape", "azure_eastus", constant.ChannelTypeAzure, meta(`[{"model":"gpt-5","tier":5}]`), &p12, &w12},
			{"tier 6 overrides to 12/12", "noahgrape", "azure_eastus", constant.ChannelTypeAzure, meta(`[{"model":"gpt-5","tier":6}]`), &p12, &w12},
			{"non-azure group on noahgrape keeps default", "noahgrape", "anthropic", constant.ChannelTypeAnthropic, meta(`[{"model":"gpt-5","tier":5}]`), nil, nil},
			{"openai on noahgrape keeps default", "noahgrape", "openai", constant.ChannelTypeOpenAI, meta(`[{"model":"gpt-5","tier":5}]`), nil, nil},
			{"man downstream keeps default", "man", "azure_eastus2", constant.ChannelTypeAzure, meta(`[{"model":"gpt-5","tier":4}]`), nil, nil},
			{"other downstream keeps default", "shangliu", "azure高等级1026-美东2", constant.ChannelTypeAzure, meta(`[{"model":"gpt-5","tier":5}]`), nil, nil},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				gotP, gotW := noahAzureDeliveryOverrides(tc.downstream, tc.group, tc.chType, tc.azureMeta)
				assert.Equal(t, tc.wantPriority, gotP)
				assert.Equal(t, tc.wantWeight, gotW)
			})
		}
	})

	t.Run("runner applies tier-based priority and weight overrides only for noahgrape azure T3+", func(t *testing.T) {
		setupDispatcherTestDB(t)
		ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"noahgrape-azure_eastus2":1,"noahgrape-azure_swedencentral":1,"noahgrape-azure_eastus":1,"man-azure_eastus2":1,"noahgrape-azure":1,"man-azure":1,"noahgrape-anthropic":1}`)

		type capturedPost struct {
			Downstream string
			Group      string
			Key        string
			Priority   int64
			Weight     uint
		}
		var mu sync.Mutex
		var posts []capturedPost
		nextID := 500

		makeClient := func(dsName string) *DownstreamClient {
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/api/channel/search":
					raw, _ := common.Marshal(map[string]any{"success": true, "data": map[string]any{"items": []any{}, "total": 0}})
					_, _ = w.Write(raw)
				case r.Method == http.MethodPost && r.URL.Path == "/api/channel/":
					var body struct {
						Channel struct {
							Group    string `json:"group"`
							Key      string `json:"key"`
							Priority int64  `json:"priority"`
							Weight   uint   `json:"weight"`
						} `json:"channel"`
					}
					require.NoError(t, common.DecodeJson(r.Body, &body))
					nextID++
					posts = append(posts, capturedPost{
						Downstream: dsName,
						Group:      body.Channel.Group,
						Key:        body.Channel.Key,
						Priority:   body.Channel.Priority,
						Weight:     body.Channel.Weight,
					})
					raw, _ := common.Marshal(map[string]any{"success": true, "data": map[string]any{"id": nextID}})
					_, _ = w.Write(raw)
				default:
					http.NotFound(w, r)
				}
			})
			return &DownstreamClient{
				baseURL:        "http://mock-" + dsName + ".local",
				authMode:       "token",
				token:          "tok",
				userID:         "1",
				sendUserHeader: true,
				httpClient: &http.Client{
					Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
						rec := httptest.NewRecorder()
						handler.ServeHTTP(rec, req)
						resp := rec.Result()
						if resp.Body == nil {
							resp.Body = io.NopCloser(bytes.NewReader(nil))
						}
						return resp, nil
					}),
				},
			}
		}

		cfg := model.DefaultDispatchConfig()
		cfg.Enabled = true
		cfg.RoutePrefixes = map[string]string{"noahgrape": "noahgrape", "man": "man"}
		cfg.Downstreams = []model.DispatchDownstreamConfig{
			{Name: "noahgrape", BaseURL: "http://mock-noahgrape.local", AuthMode: "token", Token: "t-noah", UserID: "1", SendUserHeader: true, Enabled: true, StatisticsMode: "none"},
			{Name: "man", BaseURL: "http://mock-man.local", AuthMode: "token", Token: "t-man", UserID: "1", SendUserHeader: true, Enabled: true, StatisticsMode: "none"},
		}
		savedCfg, err := model.SaveDispatchConfig(cfg, false)
		require.NoError(t, err)

		require.NoError(t, model.DB.Create(&model.User{Id: 2, Username: "alice", Password: "p", AffCode: "a", Remark: "al"}).Error)

		runner := NewRunner()
		defer runner.closeClients()
		runner.clients["noahgrape"] = makeClient("noahgrape")
		runner.clients["man"] = makeClient("man")
		require.NoError(t, runner.ensureInitialized())

		p10 := int64(10)
		w10 := uint(10)
		p0 := int64(0)
		w0 := uint(0)
		emptySetting := `{}`
		t2Meta := `[{"model":"gpt-5","tier":2}]`
		t3Meta := `[{"model":"gpt-5","tier":3}]`
		t4Meta := `[{"model":"gpt-5","tier":4}]`
		t5Meta := `[{"model":"gpt-5","tier":5}]`

		azT2 := model.Channel{CreatorId: 2, Type: constant.ChannelTypeAzure, Status: common.ChannelStatusEnabled, Name: "az-t2", Key: "sk-az-t2", Models: "gpt-5", Group: "default", Priority: &p10, Weight: &w10, Setting: &emptySetting, AzureMeta: &t2Meta}
		azT3 := model.Channel{CreatorId: 2, Type: constant.ChannelTypeAzure, Status: common.ChannelStatusEnabled, Name: "az-t3", Key: "sk-az-t3", Models: "gpt-5", Group: "default", Priority: &p10, Weight: &w10, Setting: &emptySetting, AzureMeta: &t3Meta}
		azT4 := model.Channel{CreatorId: 2, Type: constant.ChannelTypeAzure, Status: common.ChannelStatusEnabled, Name: "az-t4", Key: "sk-az-t4", Models: "gpt-5", Group: "default", Priority: &p10, Weight: &w10, Setting: &emptySetting, AzureMeta: &t4Meta}
		azT5 := model.Channel{CreatorId: 2, Type: constant.ChannelTypeAzure, Status: common.ChannelStatusEnabled, Name: "az-t5", Key: "sk-az-t5", Models: "gpt-5", Group: "default", Priority: &p10, Weight: &w10, Setting: &emptySetting, AzureMeta: &t5Meta}
		antCh := model.Channel{CreatorId: 2, Type: constant.ChannelTypeAnthropic, Status: common.ChannelStatusEnabled, Name: "ant-az-host", Key: "sk-ant-test", Models: "claude-opus-4-6", Group: "default", Priority: &p0, Weight: &w0, Setting: &emptySetting}
		for _, ch := range []*model.Channel{&azT2, &azT3, &azT4, &azT5, &antCh} {
			require.NoError(t, model.DB.Create(ch).Error)
		}

		ctx := context.Background()
		require.NoError(t, runner.Tick(ctx, savedCfg))
		require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", azT2.Id).Update("group", "noahgrape-azure_eastus2").Error)
		require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", azT3.Id).Update("group", "noahgrape-azure_eastus2,man-azure_eastus2").Error)
		require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", azT4.Id).Update("group", "noahgrape-azure_swedencentral").Error)
		require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", azT5.Id).Update("group", "noahgrape-azure_eastus").Error)
		require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", antCh.Id).Update("group", "noahgrape-azure,man-azure,noahgrape-anthropic").Error)
		require.NoError(t, runner.Tick(ctx, savedCfg))

		mu.Lock()
		defer mu.Unlock()
		got := make(map[string]capturedPost, len(posts))
		for _, p := range posts {
			got[p.Key+"|"+p.Downstream+":"+p.Group] = p
		}
		require.Len(t, got, 8)
		assert.Equal(t, int64(10), got["sk-az-t2|noahgrape:azure_eastus2"].Priority)
		assert.Equal(t, uint(10), got["sk-az-t2|noahgrape:azure_eastus2"].Weight)
		assert.Equal(t, int64(12), got["sk-az-t3|noahgrape:azure_eastus2"].Priority)
		assert.Equal(t, uint(8), got["sk-az-t3|noahgrape:azure_eastus2"].Weight)
		assert.Equal(t, int64(10), got["sk-az-t3|man:azure_eastus2"].Priority)
		assert.Equal(t, uint(10), got["sk-az-t3|man:azure_eastus2"].Weight)
		assert.Equal(t, int64(12), got["sk-az-t4|noahgrape:azure_swedencentral"].Priority)
		assert.Equal(t, uint(12), got["sk-az-t4|noahgrape:azure_swedencentral"].Weight)
		assert.Equal(t, int64(12), got["sk-az-t5|noahgrape:azure_eastus"].Priority)
		assert.Equal(t, uint(12), got["sk-az-t5|noahgrape:azure_eastus"].Weight)
		assert.Equal(t, int64(0), got["sk-ant-test|noahgrape:azure"].Priority)
		assert.Equal(t, uint(0), got["sk-ant-test|noahgrape:azure"].Weight)
		assert.Equal(t, int64(0), got["sk-ant-test|noahgrape:anthropic"].Priority)
		assert.Equal(t, uint(0), got["sk-ant-test|noahgrape:anthropic"].Weight)
		assert.Equal(t, int64(0), got["sk-ant-test|man:azure"].Priority)
		assert.Equal(t, uint(0), got["sk-ant-test|man:azure"].Weight)
	})

	t.Run("runner strips master setting proxy for noahgrape openai deliveries", func(t *testing.T) {
		setupDispatcherTestDB(t)
		ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"noahgrape-openai":1}`)

		var mu sync.Mutex
		var capturedSettings []string
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			defer mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/api/channel/search":
				raw, _ := common.Marshal(map[string]any{"success": true, "data": map[string]any{"items": []any{}, "total": 0}})
				_, _ = w.Write(raw)
			case r.Method == http.MethodPost && r.URL.Path == "/api/channel/":
				var body struct {
					Channel struct {
						Setting string `json:"setting"`
					} `json:"channel"`
				}
				require.NoError(t, common.DecodeJson(r.Body, &body))
				capturedSettings = append(capturedSettings, body.Channel.Setting)
				raw, _ := common.Marshal(map[string]any{"success": true, "data": map[string]any{"id": 901}})
				_, _ = w.Write(raw)
			default:
				http.NotFound(w, r)
			}
		})

		cfg := model.DefaultDispatchConfig()
		cfg.Enabled = true
		cfg.RoutePrefixes = map[string]string{"noahgrape": "noahgrape"}
		cfg.Downstreams = []model.DispatchDownstreamConfig{
			{Name: "noahgrape", BaseURL: "http://mock-noahgrape.local", AuthMode: "token", Token: "t-noah", UserID: "1", SendUserHeader: true, Enabled: true, StatisticsMode: "none"},
		}
		savedCfg, err := model.SaveDispatchConfig(cfg, false)
		require.NoError(t, err)
		require.NoError(t, model.DB.Create(&model.User{Id: 3, Username: "hj", Password: "p", AffCode: "a", Remark: "hj"}).Error)

		runner := NewRunner()
		defer runner.closeClients()
		runner.openAIProbeFn = stubHealthyOpenAIProbe
		runner.clients["noahgrape"] = &DownstreamClient{
			baseURL:        "http://mock-noahgrape.local",
			authMode:       "token",
			token:          "tok",
			userID:         "1",
			sendUserHeader: true,
			httpClient: &http.Client{
				Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					rec := httptest.NewRecorder()
					handler.ServeHTTP(rec, req)
					resp := rec.Result()
					if resp.Body == nil {
						resp.Body = io.NopCloser(bytes.NewReader(nil))
					}
					return resp, nil
				}),
			},
		}
		require.NoError(t, runner.ensureInitialized())

		proxySetting := `{"proxy":"socks5://user:pass@1.2.3.4:1080","force_format":true}`
		oaiCh := model.Channel{
			CreatorId: 3,
			Type:      constant.ChannelTypeOpenAI,
			Status:    common.ChannelStatusEnabled,
			Name:      "oai-with-proxy",
			Key:       "sk-oai-proxy",
			Models:    "gpt-5.4",
			Group:     "default",
			Setting:   &proxySetting,
		}
		require.NoError(t, model.DB.Create(&oaiCh).Error)

		ctx := context.Background()
		require.NoError(t, runner.Tick(ctx, savedCfg))
		require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", oaiCh.Id).Update("group", "default,noahgrape-openai").Error)
		require.NoError(t, runner.Tick(ctx, savedCfg))

		mu.Lock()
		defer mu.Unlock()
		require.Len(t, capturedSettings, 1)
		var sent map[string]any
		require.NoError(t, common.UnmarshalJsonStr(capturedSettings[0], &sent))
		assert.NotContains(t, sent, "proxy")
		assert.NotContains(t, sent, "mode")
		assert.Equal(t, true, sent["force_format"])
	})
}

func TestBuildPayloadAzureClaudeToAnthropic(t *testing.T) {
	strPtr := func(s string) *string { return &s }

	t.Run("pure claude azure channel transforms to anthropic type with /anthropic base_url and empty other", func(t *testing.T) {
		ch := &model.Channel{
			Id:      99395,
			Type:    constant.ChannelTypeAzure,
			Name:    "az-claude-1221",
			Key:     "sk-az-claude",
			Models:  "claude-opus-5,claude-opus-5-5",
			BaseURL: strPtr("https://hghg32366.services.ai.azure.com/"),
			Other:   "2025-04-01-preview",
		}
		assert.Equal(t, constant.ChannelTypeAnthropic, effectiveDownstreamChannelType(ch.Type, ch.Models))

		payload, err := BuildPayload(ch, "azure", BuildPayloadOptions{OverrideName: "mang-fy-test"})
		require.NoError(t, err)
		chMap := payload["channel"].(map[string]any)
		assert.Equal(t, constant.ChannelTypeAnthropic, chMap["type"])
		assert.Equal(t, "https://hghg32366.services.ai.azure.com/anthropic", chMap["base_url"])
		assert.Equal(t, "", chMap["other"])
	})

	t.Run("does not duplicate existing /anthropic suffix", func(t *testing.T) {
		ch := &model.Channel{
			Id:      99396,
			Type:    constant.ChannelTypeAzure,
			Name:    "az-claude-existing-path",
			Key:     "sk-az-claude",
			Models:  "claude-sonnet-5",
			BaseURL: strPtr("https://kepo.services.ai.azure.com/anthropic/"),
			Other:   "2025-04-01-preview",
		}
		payload, err := BuildPayload(ch, "azure", BuildPayloadOptions{})
		require.NoError(t, err)
		chMap := payload["channel"].(map[string]any)
		assert.Equal(t, constant.ChannelTypeAnthropic, chMap["type"])
		assert.Equal(t, "https://kepo.services.ai.azure.com/anthropic", chMap["base_url"])
		assert.Equal(t, "", chMap["other"])
	})

	t.Run("non-pure-claude or gpt azure channels stay type azure", func(t *testing.T) {
		for _, models := range []string{"gpt-5,gpt-4o", "gpt-5,claude-opus-5", ""} {
			ch := &model.Channel{
				Id:      99397,
				Type:    constant.ChannelTypeAzure,
				Name:    "az-gpt",
				Key:     "sk-az-gpt",
				Models:  models,
				BaseURL: strPtr("https://demo.openai.azure.com"),
				Other:   "2025-04-01-preview",
			}
			assert.Equal(t, constant.ChannelTypeAzure, effectiveDownstreamChannelType(ch.Type, ch.Models))
			payload, err := BuildPayload(ch, "azure_eastus2", BuildPayloadOptions{})
			require.NoError(t, err)
			chMap := payload["channel"].(map[string]any)
			assert.Equal(t, constant.ChannelTypeAzure, chMap["type"])
			assert.Equal(t, "https://demo.openai.azure.com", chMap["base_url"])
			assert.Equal(t, "2025-04-01-preview", chMap["other"])
		}
	})
}

func TestRunnerEndToEndDeliveryRepushBindingAndHealthLinkage(t *testing.T) {
	setupDispatcherTestDB(t)
	oldKeywords := operation_setting.AutomaticDisableKeywords
	t.Cleanup(func() { operation_setting.AutomaticDisableKeywords = oldKeywords })
	operation_setting.AutomaticDisableKeywords = []string{"your credit balance is too low"}

	ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"ds-gpt":1,"ds-gpt2":1}`)

	var mu sync.Mutex
	nextRemoteID := 100
	type remoteChannel struct {
		ID        int
		Name      string
		Group     string
		Status    int
		UsedQuota int64
		OtherInfo string
	}
	remotes := map[int]*remoteChannel{}
	postCount := 0
	putCount := 0

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/channel/search":
			kw := r.URL.Query().Get("keyword")
			items := make([]map[string]any, 0)
			for _, rc := range remotes {
				if rc.Name == kw {
					items = append(items, map[string]any{"id": rc.ID, "name": rc.Name, "group": rc.Group})
				}
			}
			raw, _ := common.Marshal(map[string]any{"success": true, "data": map[string]any{"items": items, "total": len(items)}})
			_, _ = w.Write(raw)
		case r.Method == http.MethodPost && r.URL.Path == "/api/channel/":
			postCount++
			var body struct {
				Channel struct {
					Name  string `json:"name"`
					Group string `json:"group"`
				} `json:"channel"`
			}
			_ = common.DecodeJson(r.Body, &body)
			nextRemoteID++
			id := nextRemoteID
			remotes[id] = &remoteChannel{ID: id, Name: body.Channel.Name, Group: body.Channel.Group, Status: 1, UsedQuota: 0}
			raw, _ := common.Marshal(map[string]any{"success": true, "data": map[string]any{"id": id}})
			_, _ = w.Write(raw)
		case r.Method == http.MethodPut && r.URL.Path == "/api/channel/":
			putCount++
			var body struct {
				ID    int    `json:"id"`
				Group string `json:"group"`
			}
			_ = common.DecodeJson(r.Body, &body)
			if rc, ok := remotes[body.ID]; ok {
				rc.Group = body.Group
			}
			raw, _ := common.Marshal(map[string]any{"success": true, "message": ""})
			_, _ = w.Write(raw)
		case r.Method == http.MethodGet && len(r.URL.Path) > len("/api/channel/"):
			var id int
			_, _ = fmt.Sscanf(r.URL.Path, "/api/channel/%d", &id)
			rc, ok := remotes[id]
			if !ok {
				raw, _ := common.Marshal(map[string]any{"success": false, "message": "not found"})
				_, _ = w.Write(raw)
				return
			}
			raw, _ := common.Marshal(map[string]any{
				"success": true,
				"data": map[string]any{
					"id":         rc.ID,
					"name":       rc.Name,
					"group":      rc.Group,
					"status":     rc.Status,
					"used_quota": rc.UsedQuota,
					"other_info": rc.OtherInfo,
				},
			})
			_, _ = w.Write(raw)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	require.NoError(t, model.DB.Create(&model.User{Id: 2, Username: "alice", Password: "p", AffCode: "a", Remark: "al"}).Error)
	ch := &model.Channel{Id: 1, CreatorId: 2, Type: 1, Name: "test-ch", Key: "sk-1", Models: "gpt-4o", Status: 1, Group: "default"}
	require.NoError(t, model.DB.Create(ch).Error)

	cfg := model.DefaultDispatchConfig()
	cfg.Enabled = true
	cfg.Downstreams = []model.DispatchDownstreamConfig{
		{Name: "ds", BaseURL: "http://mock-ds.local", AuthMode: "token", Token: "tok", UserID: "1", SendUserHeader: true, Enabled: true, StatisticsMode: "data"},
	}
	cfg.RoutePrefixes = map[string]string{"ds": "ds"}
	savedCfg, err := model.SaveDispatchConfig(cfg, false)
	require.NoError(t, err)

	runner := NewRunner()
	defer runner.closeClients()
	runner.openAIProbeFn = stubHealthyOpenAIProbe
	mockClient := &DownstreamClient{
		baseURL:        "http://mock-ds.local",
		authMode:       "token",
		token:          "tok",
		userID:         "1",
		sendUserHeader: true,
		httpClient: &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
				resp := rec.Result()
				if resp.Body == nil {
					resp.Body = io.NopCloser(bytes.NewReader(nil))
				}
				return resp, nil
			}),
		},
	}
	runner.clients["ds"] = mockClient
	runner.usageClient["ds"] = mockClient
	require.NoError(t, runner.ensureInitialized())

	// 1. Default group stays waiting, no remote creation.
	ctx := context.Background()
	require.NoError(t, runner.Tick(ctx, savedCfg))
	assert.Equal(t, 0, postCount)

	// 2. Manual group edit triggers creation with unique mang-<remark>-<hex> identity.
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", 1).Update("group", "ds-gpt").Error)
	require.NoError(t, runner.Tick(ctx, savedCfg))
	assert.Equal(t, 1, postCount)
	mapping, err := model.GetDispatchMapping(1, "ds", "gpt")
	require.NoError(t, err)
	require.NotNil(t, mapping)
	assert.Equal(t, "ok", mapping.Status, "last_error=%s", ptrStringValue(mapping.LastError))
	require.NotNil(t, mapping.RemoteChannelId)
	firstRemoteID := *mapping.RemoteChannelId

	// 3. In-place group rename on same downstream uses PUT, not POST.
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", 1).Update("group", "ds-gpt2").Error)
	require.NoError(t, runner.Tick(ctx, savedCfg))
	assert.Equal(t, 1, postCount)
	assert.Equal(t, 1, putCount)
	renamed, err := model.GetDispatchMapping(1, "ds", "gpt2")
	require.NoError(t, err)
	require.NotNil(t, renamed)
	require.NotNil(t, renamed.RemoteChannelId)
	assert.Equal(t, firstRemoteID, *renamed.RemoteChannelId)

	// 4. Usage sync writes back used_quota and does NOT auto-disable master while remote is manually disabled (status=2).
	mu.Lock()
	remotes[firstRemoteID].UsedQuota = 250000
	remotes[firstRemoteID].Status = 2
	remotes[firstRemoteID].OtherInfo = `{"status_reason":"manual stop","status_time":1700000000}`
	mu.Unlock()
	_, err = runner.UsageSync(ctx, savedCfg, false, nil)
	require.NoError(t, err)
	var updatedCh model.Channel
	require.NoError(t, model.DB.First(&updatedCh, 1).Error)
	assert.Equal(t, int64(250000), updatedCh.UsedQuota)
	assert.Equal(t, common.ChannelStatusEnabled, updatedCh.Status, "manual disable on downstream must not auto-disable master")

	// 5. Transitioning remote to explicit auto-disable (status=3) without a matching keyword
	// does NOT auto-disable master; once status_reason matches our keywords, master becomes status=3.
	mu.Lock()
	remotes[firstRemoteID].Status = 3
	remotes[firstRemoteID].UsedQuota = 300000
	mu.Unlock()
	_, err = runner.UsageSync(ctx, savedCfg, true, nil)
	require.NoError(t, err)
	require.NoError(t, model.DB.First(&updatedCh, 1).Error)
	assert.Equal(t, int64(300000), updatedCh.UsedQuota)
	assert.Equal(t, common.ChannelStatusEnabled, updatedCh.Status, "auto-disable without matching keyword must not auto-disable master")

	mu.Lock()
	remotes[firstRemoteID].OtherInfo = `{"status_reason":"Your credit balance is too low","status_time":1700000100}`
	mu.Unlock()
	_, err = runner.UsageSync(ctx, savedCfg, true, nil)
	require.NoError(t, err)
	require.NoError(t, model.DB.First(&updatedCh, 1).Error)
	assert.Equal(t, common.ChannelStatusAutoDisabled, updatedCh.Status)
	assert.Contains(t, updatedCh.GetOtherInfo()["status_reason"], fmt.Sprintf("[下游自动禁用] ds #%d: Your credit balance is too low", firstRemoteID))

	// 6. Repush archives old remote, re-enables master, creates second remote channel.
	require.NoError(t, runner.SyncDispatchInfo(savedCfg))
	require.NoError(t, model.CreateDispatchRequest(1, "ds", "gpt2", 1))
	require.NoError(t, runner.Tick(ctx, savedCfg))
	assert.Equal(t, 2, postCount)
	require.NoError(t, model.DB.First(&updatedCh, 1).Error)
	assert.Equal(t, common.ChannelStatusEnabled, updatedCh.Status)
	histIDs, err := model.DispatchHistoryRemoteIDs(1, "ds", "gpt2")
	require.NoError(t, err)
	assert.Equal(t, []int{firstRemoteID}, histIDs)

	// 7. Manual binding adopts an existing remote ID on a new channel without creating one.
	ch2 := &model.Channel{Id: 2, CreatorId: 2, Type: 1, Name: "bind-ch", Key: "sk-2", Models: "gpt-4o", Status: 1, Group: "default"}
	require.NoError(t, model.DB.Create(ch2).Error)
	mu.Lock()
	remotes[999] = &remoteChannel{ID: 999, Name: "existing-999", Group: "gpt", Status: 1, UsedQuota: 12345}
	mu.Unlock()
	_, err = model.RequestDispatchBinding(2, "ds-gpt", 999, 1)
	require.NoError(t, err)
	require.NoError(t, runner.Tick(ctx, savedCfg))
	assert.Equal(t, 2, postCount)
	bound, err := model.GetDispatchMapping(2, "ds", "gpt")
	require.NoError(t, err)
	require.NotNil(t, bound)
	require.NotNil(t, bound.RemoteChannelId)
	assert.Equal(t, 999, *bound.RemoteChannelId)
	assert.Equal(t, "ok", bound.Status)

	// 8. A sub-account's channel is delivered under its top-level supplier's
	// remark, not its own.
	require.NoError(t, model.DB.Create(&model.User{Id: 3, Username: "sub", Password: "p", AffCode: "s", Remark: "sb", ParentId: 2}).Error)
	ch3 := &model.Channel{Id: 3, CreatorId: 3, Type: 1, Name: "sub-ch", Key: "sk-3", Models: "gpt-4o", Status: 1, Group: "default"}
	require.NoError(t, model.DB.Create(ch3).Error)
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", 3).Update("group", "ds-gpt").Error)
	require.NoError(t, runner.Tick(ctx, savedCfg))
	assert.Equal(t, 3, postCount)
	subMapping, err := model.GetDispatchMapping(3, "ds", "gpt")
	require.NoError(t, err)
	require.NotNil(t, subMapping)
	require.NotNil(t, subMapping.RemoteChannelId)
	mu.Lock()
	subRemoteName := remotes[*subMapping.RemoteChannelId].Name
	mu.Unlock()
	assert.True(t, strings.HasPrefix(subRemoteName, "mang-al-"), subRemoteName)
}

func TestLegacyImportersYAMLAndSQLite(t *testing.T) {
	setupDispatcherTestDB(t)

	// 1. YAML import with ${ENV} expansion in CLI mode vs rejection in HTTP mode.
	t.Setenv("TEST_DS_TOKEN", "expanded-secret")
	yamlContent := []byte(`
master:
  poll_interval_seconds: 7
downstreams:
  "23000":
    base_url: http://10.0.0.1:23000/
    auth:
      mode: token
      token: ${TEST_DS_TOKEN}
    user_id: 129
    enabled: true
routing:
  mode: prefix
  separator: "-"
  prefixes:
    "23000": "23000"
transform:
  name_prefix: "mang-"
`)
	_, err := ParseLegacyConfigYAML(yamlContent, false)
	require.Error(t, err, "HTTP import must reject unresolved ${ENV} placeholders")

	parsedCfg, err := ParseLegacyConfigYAML(yamlContent, true)
	require.NoError(t, err)
	assert.Equal(t, 7, parsedCfg.PollIntervalSeconds)
	require.Len(t, parsedCfg.Downstreams, 1)
	assert.Equal(t, "expanded-secret", parsedCfg.Downstreams[0].Token)
	assert.Equal(t, "http://10.0.0.1:23000", parsedCfg.Downstreams[0].BaseURL)

	// 2. Legacy dispatch-state.sqlite3 import (including s101 -> 23000 & Inf -> exhausted).
	legacyPath := filepath.Join(t.TempDir(), "dispatch-state.sqlite3")
	legacyDB, err := sql.Open("sqlite", legacyPath)
	require.NoError(t, err)
	_, err = legacyDB.Exec(`
		CREATE TABLE dispatch_identity (id INTEGER PRIMARY KEY AUTOINCREMENT, channel_id INTEGER, sequence INTEGER, name TEXT UNIQUE, attempted INTEGER, proxy_pool_id TEXT, proxy_url TEXT);
		CREATE TABLE dispatch (channel_id INTEGER, downstream TEXT, downstream_group TEXT, status TEXT, remote_channel_id INTEGER, used_quota INTEGER, ban_reason TEXT, ban_time INTEGER, identity_id INTEGER, attempts INTEGER, next_attempt_at REAL, last_error TEXT, created_at REAL, updated_at REAL, PRIMARY KEY(channel_id, downstream, downstream_group));
		CREATE TABLE dispatch_history (id INTEGER PRIMARY KEY AUTOINCREMENT, channel_id INTEGER, downstream TEXT, downstream_group TEXT, status TEXT, remote_channel_id INTEGER, used_quota INTEGER, ban_reason TEXT, ban_time INTEGER, retired_at REAL);
		CREATE TABLE dispatch_remote_names (downstream TEXT, remote_channel_id INTEGER, name TEXT, PRIMARY KEY(downstream, remote_channel_id));
		CREATE TABLE channel_group (channel_id INTEGER PRIMARY KEY, group_seen TEXT, group_before_dead TEXT, updated_at REAL);
		CREATE TABLE usage_settlement (downstream TEXT, remote_channel_id INTEGER, due_at REAL, completed_at REAL, PRIMARY KEY(downstream, remote_channel_id));
		CREATE TABLE downstream_health (downstream TEXT, remote_channel_id INTEGER, status INTEGER, checked_at REAL, PRIMARY KEY(downstream, remote_channel_id));
		CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT);

		INSERT INTO dispatch_identity(id, channel_id, sequence, name, attempted, proxy_pool_id, proxy_url) VALUES (5, 42, 1, 'mang-legacy-hex', 1, 'p1', 'socks5://1.2.3.4:1080');
		INSERT INTO dispatch VALUES (42, 's101', 'gpt', 'failed', NULL, 1000, NULL, NULL, 5, 8, 9e999, '[exhausted] fail', 1700000000, 1700000010);
		INSERT INTO dispatch_history(channel_id, downstream, downstream_group, status, remote_channel_id, used_quota, retired_at) VALUES (42, 's101', 'gpt', 'dead', 88, 5000, 1700000005);
		INSERT INTO dispatch_remote_names VALUES ('s101', 88, 'mang-old');
		INSERT INTO channel_group VALUES (42, '23000-gpt', NULL, 1700000010);
		INSERT INTO usage_settlement VALUES ('s101', 88, 1700001800, 1700002000);
		INSERT INTO downstream_health VALUES ('s101', 88, 3, 1700001900.5);
		INSERT INTO meta VALUES ('manual_dispatch_v1', '1');
	`)
	require.NoError(t, err)
	require.NoError(t, legacyDB.Close())

	report1, err := ImportLegacyStateSQLite(legacyPath)
	require.NoError(t, err)
	assert.Equal(t, 1, report1.Identities)
	assert.Equal(t, 1, report1.Mappings)
	assert.Equal(t, 1, report1.Histories)

	// Re-importing is idempotent.
	report2, err := ImportLegacyStateSQLite(legacyPath)
	require.NoError(t, err)
	assert.Equal(t, 0, report2.Identities)
	assert.Equal(t, 0, report2.Histories)

	imported, err := model.GetDispatchMapping(42, "23000", "gpt")
	require.NoError(t, err)
	require.NotNil(t, imported)
	assert.True(t, imported.Exhausted)
	require.NotNil(t, imported.IdentityId)

	// 3. ChannelTotals aggregation and DB snapshot storage.
	now := time.Now().Unix()
	totals, err := AggregateChannelTotals(
		[]ChannelUsageInputRow{{ID: 42, Type: 1, UsedQuota: 6000, CreatorID: 2, Username: "alice"}},
		[]ChannelTotalsUser{{ID: 2, Username: "alice"}},
		nil,
		now,
		map[int]map[string]int64{42: {"23000": 5000}},
	)
	require.NoError(t, err)
	assert.Equal(t, "awaiting_baseline", totals.RecentError)
	require.Len(t, totals.Rows, 1)
	assert.Equal(t, int64(6000), totals.Rows[0].Quota)
}

func TestDispatchSyncLogPersistenceAndPruning(t *testing.T) {
	setupDispatcherTestDB(t)

	// Downstream returns channel stats for ID 101 and fails for ID 102.
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/channel/101":
			body, _ := common.Marshal(map[string]any{
				"success": true,
				"data": map[string]any{
					"id":         101,
					"status":     1,
					"used_quota": 250000,
				},
			})
			_, _ = w.Write(body)
		case "/api/channel/102":
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	cfg := model.DefaultDispatchConfig()
	cfg.Enabled = true
	cfg.Downstreams = []model.DispatchDownstreamConfig{
		{
			Name:           "ds-sync",
			BaseURL:        "http://mock-sync.local",
			AuthMode:       "token",
			Token:          "secret-token-should-not-leak",
			UserID:         "1",
			SendUserHeader: true,
			Enabled:        true,
			StatisticsMode: "data",
		},
	}
	cfg.RoutePrefixes = map[string]string{"ds-sync": "ds-sync"}
	savedCfg, err := model.SaveDispatchConfig(cfg, false)
	require.NoError(t, err)

	require.NoError(t, model.DB.Create(&model.Channel{Id: 11, Name: "ch-11", Type: 1, Group: "ds-sync-g1", Status: 1, Key: "k11"}).Error)
	require.NoError(t, model.DB.Create(&model.Channel{Id: 12, Name: "ch-12", Type: 1, Group: "ds-sync-g1", Status: 1, Key: "k12"}).Error)
	rid1, rid2 := 101, 102
	now := time.Now().Unix()
	require.NoError(t, model.DB.Create(&model.DispatchMapping{
		ChannelId: 11, Downstream: "ds-sync", DownstreamGroup: "g1",
		Status: "ok", RemoteChannelId: &rid1, CreatedAt: now, UpdatedAt: now,
	}).Error)
	require.NoError(t, model.DB.Create(&model.DispatchMapping{
		ChannelId: 12, Downstream: "ds-sync", DownstreamGroup: "g1",
		Status: "ok", RemoteChannelId: &rid2, CreatedAt: now, UpdatedAt: now,
	}).Error)

	runner := NewRunner()
	defer runner.closeClients()
	mockClient := &DownstreamClient{
		baseURL:        "http://mock-sync.local",
		authMode:       "token",
		token:          "secret-token-should-not-leak",
		userID:         "1",
		sendUserHeader: true,
		httpClient: &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
				resp := rec.Result()
				if resp.Body == nil {
					resp.Body = io.NopCloser(bytes.NewReader(nil))
				}
				return resp, nil
			}),
		},
	}
	runner.cfg = savedCfg
	runner.clients["ds-sync"] = mockClient
	runner.usageClient["ds-sync"] = mockClient

	require.NoError(t, runner.Trigger(context.Background(), "usage_sync"))

	// Run dashboard_sync with no enabled downstreams to verify clean local snapshot sync logging.
	dashCfg := savedCfg
	dashCfg.Downstreams[0].Enabled = false
	_, err = model.SaveDispatchConfig(dashCfg, false)
	require.NoError(t, err)
	require.NoError(t, runner.Trigger(context.Background(), "dashboard_sync"))

	allLogs, total, err := model.GetDispatchSyncLogs(model.DispatchSyncLogFilter{}, 0, 20)
	require.NoError(t, err)
	assert.Equal(t, int64(2), total)
	require.Len(t, allLogs, 2)

	usageLogs, usageTotal, err := model.GetDispatchSyncLogs(model.DispatchSyncLogFilter{
		SyncType:      model.DispatchSyncTypeUsage,
		TriggerSource: model.DispatchSyncTriggerManual,
	}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(1), usageTotal)
	require.Len(t, usageLogs, 1)
	assert.Equal(t, model.DispatchSyncStatusPartial, usageLogs[0].Status)
	assert.Equal(t, 2, usageLogs[0].TargetCount)
	assert.Equal(t, 1, usageLogs[0].SuccessCount)
	assert.Equal(t, 1, usageLogs[0].FailedCount)
	assert.Equal(t, 1, usageLogs[0].UpdatedCount)
	assert.NotContains(t, usageLogs[0].ErrorMessage, "secret-token-should-not-leak")
	assert.NotContains(t, usageLogs[0].Details, "secret-token-should-not-leak")

	// Per-channel sync logs should capture both the quota change (id=101) and the fetch failure (id=102).
	chLogs, chTotal, chSummary, err := model.GetDispatchChannelSyncLogs(model.DispatchChannelSyncLogFilter{
		SyncLogId: usageLogs[0].Id,
	}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(2), chTotal)
	assert.Equal(t, int64(250000), chSummary.TotalDeltaQuota)
	assert.Equal(t, int64(1), chSummary.FailedCount)
	require.Len(t, chLogs, 2)

	deltaOnly, deltaTotal, _, err := model.GetDispatchChannelSyncLogs(model.DispatchChannelSyncLogFilter{
		OnlyDelta:  true,
		Downstream: "ds-sync",
	}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(1), deltaTotal)
	require.Len(t, deltaOnly, 1)
	assert.Equal(t, 11, deltaOnly[0].ChannelId)
	assert.Equal(t, "ch-11", deltaOnly[0].ChannelName)
	assert.Equal(t, 101, deltaOnly[0].RemoteChannelId)
	assert.Equal(t, int64(250000), deltaOnly[0].DeltaQuota)
	assert.Equal(t, model.DispatchChannelEventQuotaChanged, deltaOnly[0].Event)

	require.NoError(t, model.PruneDispatchChannelSyncLogs(30*86400, 1))
	_, chRemTotal, _, err := model.GetDispatchChannelSyncLogs(model.DispatchChannelSyncLogFilter{}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(1), chRemTotal)

	dashLogs, dashTotal, err := model.GetDispatchSyncLogs(model.DispatchSyncLogFilter{
		SyncType: model.DispatchSyncTypeDashboard,
		Status:   model.DispatchSyncStatusSuccess,
	}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(1), dashTotal)
	require.Len(t, dashLogs, 1)
	assert.Equal(t, 0, dashLogs[0].TargetCount)
	assert.Equal(t, 0, dashLogs[0].FailedCount)

	// Insert an expired row and verify retention + max-rows pruning.
	require.NoError(t, model.CreateDispatchSyncLog(&model.DispatchSyncLog{
		SyncType:      model.DispatchSyncTypeManUsage,
		TriggerSource: model.DispatchSyncTriggerScheduled,
		Status:        model.DispatchSyncStatusSuccess,
		StartedAt:     now - 40*86400,
	}))
	require.NoError(t, model.PruneDispatchSyncLogs(30*86400, 1))
	remaining, remTotal, err := model.GetDispatchSyncLogs(model.DispatchSyncLogFilter{}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(1), remTotal)
	require.Len(t, remaining, 1)
}

func TestDeadChannelSevenDaySettlementLifecycle(t *testing.T) {
	setupDispatcherTestDB(t)

	now := time.Now().Unix()
	cfg := model.DefaultDispatchConfig()
	cfg.Enabled = true
	cfg.UsageDeadHandling = true
	cfg.Downstreams = []model.DispatchDownstreamConfig{
		{
			Name:           "ds-life",
			BaseURL:        "http://mock-life.local",
			AuthMode:       "token",
			Token:          "tok",
			UserID:         "1",
			SendUserHeader: true,
			Enabled:        true,
			StatisticsMode: "data",
		},
	}
	cfg.RoutePrefixes = map[string]string{"ds-life": "ds-life"}
	savedCfg, err := model.SaveDispatchConfig(cfg, false)
	require.NoError(t, err)

	// Five dead legs:
	// 201: settled 8 days ago, no usage change -> finalized & stopped polling
	// 202: settled 8 days ago, usage increased -> 7-day timer reset, NOT finalized (post_ban_monitor)
	// 203: settled 3 days ago, no usage change -> stable_since preserved, NOT finalized yet (post_ban_monitor)
	// 204: settled 5 days ago, re-enabled downstream (status=1) -> restored to ok & settlement deleted (reactivated)
	// 205: banned 10 minutes ago (within 30m settlement window), still disabled -> ban_recheck
	for _, cid := range []int{21, 22, 23, 24, 25} {
		require.NoError(t, model.DB.Create(&model.Channel{
			Id: cid, Name: fmt.Sprintf("ch-%d", cid), Type: 1, Group: "ds-life-g1", Status: 1, Key: "k",
		}).Error)
	}
	initQ := int64(100000)
	banAt := now - 10*86400
	seedDead := func(cid, rid int, stableAgoDays, completedAgoDays int64) {
		r := rid
		q := initQ
		bt := banAt
		require.NoError(t, model.DB.Create(&model.DispatchMapping{
			ChannelId: cid, Downstream: "ds-life", DownstreamGroup: "g1",
			Status: "dead", RemoteChannelId: &r, UsedQuota: &q, BanTime: &bt,
			CreatedAt: banAt, UpdatedAt: banAt,
		}).Error)
		cAt := now - completedAgoDays*86400
		sAt := now - stableAgoDays*86400
		require.NoError(t, model.DB.Create(&model.DispatchUsageSettlement{
			Downstream: "ds-life", RemoteChannelId: rid,
			DueAt:       banAt + 1800,
			CompletedAt: &cAt,
			StableSince: &sAt,
		}).Error)
		st := 3
		require.NoError(t, model.DB.Create(&model.DispatchDownstreamHealth{
			Downstream: "ds-life", RemoteChannelId: rid,
			Status:      &st,
			CheckedAtMs: (now - 2*86400) * 1000,
		}).Error)
	}
	seedDead(21, 201, 8, 2)
	seedDead(22, 202, 8, 2)
	seedDead(23, 203, 3, 2)
	seedDead(24, 204, 5, 2)
	recentBan := now - 600
	rid205 := 205
	q205 := initQ
	require.NoError(t, model.DB.Create(&model.DispatchMapping{
		ChannelId: 25, Downstream: "ds-life", DownstreamGroup: "g1",
		Status: "dead", RemoteChannelId: &rid205, UsedQuota: &q205, BanTime: &recentBan,
		CreatedAt: recentBan, UpdatedAt: recentBan,
	}).Error)
	require.NoError(t, model.DB.Create(&model.DispatchUsageSettlement{
		Downstream: "ds-life", RemoteChannelId: 205,
		DueAt: recentBan + 1800,
	}).Error)

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		switch r.URL.Path {
		case "/api/channel/201":
			payload = map[string]any{"success": true, "data": map[string]any{"id": 201, "status": 3, "used_quota": 100000}}
		case "/api/channel/202":
			payload = map[string]any{"success": true, "data": map[string]any{"id": 202, "status": 3, "used_quota": 150000}}
		case "/api/channel/203":
			payload = map[string]any{"success": true, "data": map[string]any{"id": 203, "status": 3, "used_quota": 100000}}
		case "/api/channel/204":
			payload = map[string]any{"success": true, "data": map[string]any{"id": 204, "status": 1, "used_quota": 100000}}
		case "/api/channel/205":
			payload = map[string]any{"success": true, "data": map[string]any{"id": 205, "status": 2, "used_quota": 100000}}
		default:
			w.WriteHeader(http.StatusNotFound)
			return
		}
		raw, _ := common.Marshal(payload)
		_, _ = w.Write(raw)
	})

	runner := NewRunner()
	defer runner.closeClients()
	mockClient := &DownstreamClient{
		baseURL:        "http://mock-life.local",
		authMode:       "token",
		token:          "tok",
		userID:         "1",
		sendUserHeader: true,
		httpClient: &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
				resp := rec.Result()
				if resp.Body == nil {
					resp.Body = io.NopCloser(bytes.NewReader(nil))
				}
				return resp, nil
			}),
		},
	}
	runner.cfg = savedCfg
	runner.clients["ds-life"] = mockClient
	runner.usageClient["ds-life"] = mockClient

	require.NoError(t, runner.Trigger(context.Background(), "usage_sync"))

	// 201: finalized after 7 days with no usage change, and excluded from future dead polling.
	var s201 model.DispatchUsageSettlement
	require.NoError(t, model.DB.Where("downstream = ? AND remote_channel_id = ?", "ds-life", 201).First(&s201).Error)
	require.NotNil(t, s201.FinalizedAt)
	require.NotNil(t, s201.CompletedAt)

	// 202: usage increased from 100000 to 150000 -> 7-day window reset, not finalized.
	var s202 model.DispatchUsageSettlement
	require.NoError(t, model.DB.Where("downstream = ? AND remote_channel_id = ?", "ds-life", 202).First(&s202).Error)
	assert.Nil(t, s202.FinalizedAt)
	require.NotNil(t, s202.StableSince)
	assert.GreaterOrEqual(t, *s202.StableSince, now)

	// 203: only 3 days stable -> not finalized, original stable_since preserved.
	var s203 model.DispatchUsageSettlement
	require.NoError(t, model.DB.Where("downstream = ? AND remote_channel_id = ?", "ds-life", 203).First(&s203).Error)
	assert.Nil(t, s203.FinalizedAt)
	require.NotNil(t, s203.StableSince)
	assert.Equal(t, now-3*86400, *s203.StableSince)

	// 204: re-enabled downstream -> restored to ok and settlement record deleted.
	m204, err := model.GetDispatchMapping(24, "ds-life", "g1")
	require.NoError(t, err)
	require.NotNil(t, m204)
	assert.Equal(t, "ok", m204.Status)
	var s204Count int64
	require.NoError(t, model.DB.Model(&model.DispatchUsageSettlement{}).
		Where("downstream = ? AND remote_channel_id = ?", "ds-life", 204).Count(&s204Count).Error)
	assert.Equal(t, int64(0), s204Count)

	// Finalized leg 201 must not be queued for future dead usage polling (even after 2 days).
	oldCompleted := now - 2*86400
	require.NoError(t, model.DB.Model(&model.DispatchUsageSettlement{}).
		Where("downstream = ? AND remote_channel_id = ?", "ds-life", 201).
		Update("completed_at", oldCompleted).Error)
	futureDead, err := model.DeadDispatchUsageRows(false, map[string]bool{"ds-life": true})
	require.NoError(t, err)
	for _, row := range futureDead {
		assert.NotEqual(t, 201, row.RemoteChannelId, "finalized leg must not be polled again")
	}

	// Verify channel sync logs recorded finalized for 201, post_ban_monitor for 202/203,
	// reactivated for 204, and ban_recheck for 205 (within 30m ban window).
	finLogs, finTotal, _, err := model.GetDispatchChannelSyncLogs(model.DispatchChannelSyncLogFilter{
		Event: model.DispatchChannelEventFinalized,
	}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(1), finTotal)
	require.Len(t, finLogs, 1)
	assert.Equal(t, 201, finLogs[0].RemoteChannelId)

	monitorLogs, monitorTotal, _, err := model.GetDispatchChannelSyncLogs(model.DispatchChannelSyncLogFilter{
		Event: model.DispatchChannelEventPostBanMonitor,
	}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(2), monitorTotal)
	require.Len(t, monitorLogs, 2)
	monitorByRemote := make(map[int]*model.DispatchChannelSyncLog, len(monitorLogs))
	for _, entry := range monitorLogs {
		monitorByRemote[entry.RemoteChannelId] = entry
	}
	require.Contains(t, monitorByRemote, 202)
	assert.Equal(t, int64(50000), monitorByRemote[202].DeltaQuota)
	require.Contains(t, monitorByRemote, 203)
	assert.Equal(t, int64(0), monitorByRemote[203].DeltaQuota)

	recheckLogs, recheckTotal, _, err := model.GetDispatchChannelSyncLogs(model.DispatchChannelSyncLogFilter{
		Event: model.DispatchChannelEventBanRecheck,
	}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(1), recheckTotal)
	require.Len(t, recheckLogs, 1)
	assert.Equal(t, 205, recheckLogs[0].RemoteChannelId)
	assert.Equal(t, int64(0), recheckLogs[0].DeltaQuota)
}

func TestDeadSyncBackoffFairQuotaNotFoundFinalizeAndMutex(t *testing.T) {
	setupDispatcherTestDB(t)

	now := time.Now().Unix()
	cfg := model.DefaultDispatchConfig()
	cfg.Enabled = true
	cfg.Downstreams = []model.DispatchDownstreamConfig{
		{Name: "ds-broken", BaseURL: "http://broken.local", AuthMode: "token", Token: "t1", UserID: "1", Enabled: true, StatisticsMode: "data"},
		{Name: "ds-healthy", BaseURL: "http://healthy.local", AuthMode: "token", Token: "t2", UserID: "1", Enabled: true, StatisticsMode: "data"},
	}
	cfg.RoutePrefixes = map[string]string{"ds-broken": "ds-broken", "ds-healthy": "ds-healthy"}
	savedCfg, err := model.SaveDispatchConfig(cfg, false)
	require.NoError(t, err)

	// Seed 2 dead channels on ds-broken (earlier completed_at) and 2 on ds-healthy (later completed_at):
	// broken 301 -> HTTP 502 (temporary error -> backoff 6h, keeps real HTTP 502 error message)
	// broken 302 -> success=false "record not found" -> finalized immediately
	// healthy 401 -> 8 days stable, no usage change -> finalized
	// healthy 402 -> 8 days stable, no usage change -> finalized
	banAt := now - 10*86400
	seed := func(cid int, ds string, rid int, completedAt int64) {
		require.NoError(t, model.DB.Create(&model.Channel{Id: cid, Name: fmt.Sprintf("ch-%d", cid), Type: 1, Group: ds + "-g", Status: 1, Key: "k"}).Error)
		r := rid
		q := int64(50000)
		bt := banAt
		require.NoError(t, model.DB.Create(&model.DispatchMapping{
			ChannelId: cid, Downstream: ds, DownstreamGroup: "g",
			Status: "dead", RemoteChannelId: &r, UsedQuota: &q, BanTime: &bt,
			CreatedAt: banAt, UpdatedAt: banAt,
		}).Error)
		cAt := completedAt
		sAt := now - 8*86400
		require.NoError(t, model.DB.Create(&model.DispatchUsageSettlement{
			Downstream: ds, RemoteChannelId: rid,
			DueAt: banAt + 1800, CompletedAt: &cAt, StableSince: &sAt,
		}).Error)
	}
	seed(31, "ds-broken", 301, now-5*86400)
	seed(32, "ds-broken", 302, now-5*86400+1)
	seed(41, "ds-healthy", 401, now-2*86400)
	seed(42, "ds-healthy", 402, now-2*86400+1)

	// Also seed an active (status=ok) channel 33/remote 303 with last fetched used_quota=88888
	// whose remote channel has been deleted (record not found).
	require.NoError(t, model.DB.Create(&model.Channel{Id: 33, Name: "ch-33", Type: 1, Group: "ds-broken-g", Status: 1, Key: "k"}).Error)
	rid303 := 303
	lastQ303 := int64(88888)
	require.NoError(t, model.DB.Create(&model.DispatchMapping{
		ChannelId: 33, Downstream: "ds-broken", DownstreamGroup: "g",
		Status: "ok", RemoteChannelId: &rid303, UsedQuota: &lastQ303,
		CreatedAt: banAt, UpdatedAt: banAt,
	}).Error)

	makeClient := func(base string, h http.HandlerFunc) *DownstreamClient {
		return &DownstreamClient{
			baseURL: base, authMode: "token", token: "tok", userID: "1",
			httpClient: &http.Client{
				Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					rec := httptest.NewRecorder()
					h.ServeHTTP(rec, req)
					resp := rec.Result()
					if resp.Body == nil {
						resp.Body = io.NopCloser(bytes.NewReader(nil))
					}
					return resp, nil
				}),
			},
		}
	}

	brokenClient := makeClient("http://broken.local", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/channel/302" || r.URL.Path == "/api/channel/303" {
			raw, _ := common.Marshal(map[string]any{"success": false, "message": "record not found"})
			_, _ = w.Write(raw)
			return
		}
		w.WriteHeader(http.StatusBadGateway)
	})
	healthyClient := makeClient("http://healthy.local", func(w http.ResponseWriter, r *http.Request) {
		var id int
		_, _ = fmt.Sscanf(r.URL.Path, "/api/channel/%d", &id)
		raw, _ := common.Marshal(map[string]any{"success": true, "data": map[string]any{"id": id, "status": 3, "used_quota": 50000}})
		_, _ = w.Write(raw)
	})

	runner := NewRunner()
	defer runner.closeClients()
	runner.cfg = savedCfg
	runner.clients["ds-broken"] = brokenClient
	runner.usageClient["ds-broken"] = brokenClient
	runner.clients["ds-healthy"] = healthyClient
	runner.usageClient["ds-healthy"] = healthyClient

	// Mutual exclusion: Trigger must reject while usageRunning is true.
	runner.mu.Lock()
	runner.usageRunning = true
	runner.mu.Unlock()
	err = runner.Trigger(context.Background(), "usage_sync")
	require.Error(t, err)
	assert.Contains(t, SafeFailure(err), "正在进行中")
	runner.mu.Lock()
	runner.usageRunning = false
	runner.mu.Unlock()

	require.NoError(t, runner.Trigger(context.Background(), "usage_sync"))

	// 301 failed with HTTP 502 -> recorded last_attempt_at (backoff) and preserved real error reason.
	var s301 model.DispatchUsageSettlement
	require.NoError(t, model.DB.Where("downstream = ? AND remote_channel_id = ?", "ds-broken", 301).First(&s301).Error)
	assert.Nil(t, s301.FinalizedAt)
	require.NotNil(t, s301.LastAttemptAt)

	failLogs, failTotal, _, err := model.GetDispatchChannelSyncLogs(model.DispatchChannelSyncLogFilter{
		Downstream:      "ds-broken",
		RemoteChannelId: 301,
		Event:           model.DispatchChannelEventFetchFailed,
	}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(1), failTotal)
	require.Len(t, failLogs, 1)
	assert.Contains(t, failLogs[0].ErrorMessage, "HTTP 502")

	// 302 returned "record not found" -> permanently finalized, keeps last quota 50000.
	var s302 model.DispatchUsageSettlement
	require.NoError(t, model.DB.Where("downstream = ? AND remote_channel_id = ?", "ds-broken", 302).First(&s302).Error)
	require.NotNil(t, s302.FinalizedAt)

	// 303 (previously active) returned "record not found" -> treated as disabled (dead),
	// keeps last successfully fetched quota 88888, finalized immediately, not counted as failure.
	m303, err := model.GetDispatchMapping(33, "ds-broken", "g")
	require.NoError(t, err)
	require.NotNil(t, m303)
	assert.Equal(t, "dead", m303.Status)
	require.NotNil(t, m303.UsedQuota)
	assert.Equal(t, int64(88888), *m303.UsedQuota)
	require.NotNil(t, m303.BanReason)
	assert.Contains(t, *m303.BanReason, "[已删除]")
	var s303 model.DispatchUsageSettlement
	require.NoError(t, model.DB.Where("downstream = ? AND remote_channel_id = ?", "ds-broken", 303).First(&s303).Error)
	require.NotNil(t, s303.FinalizedAt)
	var h303 model.DispatchDownstreamHealth
	require.NoError(t, model.DB.Where("downstream = ? AND remote_channel_id = ?", "ds-broken", 303).First(&h303).Error)
	require.NotNil(t, h303.Status)
	assert.Equal(t, 3, *h303.Status)

	// Batch log should only count 301 (HTTP 502) as failed, NOT deleted channels 302/303.
	batchLogs, _, err := model.GetDispatchSyncLogs(model.DispatchSyncLogFilter{SyncType: model.DispatchSyncTypeUsage}, 0, 5)
	require.NoError(t, err)
	require.Len(t, batchLogs, 1)
	assert.Equal(t, 1, batchLogs[0].FailedCount)
	assert.Equal(t, 4, batchLogs[0].SuccessCount)

	// 401 & 402 on ds-healthy -> finalized after 7 days.
	for _, rid := range []int{401, 402} {
		var s model.DispatchUsageSettlement
		require.NoError(t, model.DB.Where("downstream = ? AND remote_channel_id = ?", "ds-healthy", rid).First(&s).Error)
		require.NotNil(t, s.FinalizedAt)
	}

	// Next poll must return 0 dead rows: 302/401/402 are finalized, 301 is in 6h failure backoff.
	nextDead, err := model.DeadDispatchUsageRows(false, map[string]bool{"ds-broken": true, "ds-healthy": true})
	require.NoError(t, err)
	assert.Empty(t, nextDead)

	// Verify batched quota sum matches expected values.
	totals, overflow, err := model.DispatchChannelTotalQuotasBatch([]int{31, 41})
	require.NoError(t, err)
	assert.Equal(t, 0, overflow)
	assert.Equal(t, int64(50000), totals[31])
	assert.Equal(t, int64(50000), totals[41])

	// Cancelled context returns clean message and skips UsageSync writes.
	assert.Equal(t, "任务已取消", SafeFailure(context.Canceled))
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = runner.UsageSync(canceledCtx, savedCfg, false, nil)
	assert.ErrorIs(t, err, context.Canceled)

	// HTTP 403 JSON error is preserved as raw JSON without wrapping by FetchChannelStats & GetHourlyData.
	denyClient := makeClient("http://deny.local", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		raw, _ := common.Marshal(map[string]any{"success": false, "message": "该访问令牌不允许从当前 IP 使用"})
		_, _ = w.Write(raw)
	})
	fetchRes := denyClient.FetchChannelStats(context.Background(), 999)
	assert.Nil(t, fetchRes.Stats)
	assert.Equal(t, http.StatusForbidden, fetchRes.HTTPStatus)
	assert.Equal(t, `{"message":"该访问令牌不允许从当前 IP 使用","success":false}`, fetchRes.Error)

	_, dashErr := denyClient.GetHourlyData(context.Background(), now-3600, now)
	require.Error(t, dashErr)
	assert.Equal(t, `{"message":"该访问令牌不允许从当前 IP 使用","success":false}`, SafeFailure(dashErr))

	// statistics_mode="none" is valid and skipped during dashboard sync.
	skipCfg := savedCfg
	skipCfg.Downstreams = []model.DispatchDownstreamConfig{
		{Name: "man", BaseURL: "http://man.local", AuthMode: "token", Token: "t", UserID: "1", Enabled: true, StatisticsMode: "none"},
	}
	skipCfg.RoutePrefixes = map[string]string{"man": "man"}
	savedSkip, err := model.SaveDispatchConfig(skipCfg, false)
	require.NoError(t, err)
	dashReport, err := RunDashboardSyncWithReport(context.Background(), savedSkip)
	require.NoError(t, err)
	assert.Equal(t, 0, dashReport.SiteTotal)
	assert.Equal(t, 0, dashReport.SiteFailed)

	// Re-running dashboard sync within <240s preserves previous channel_totals baseline (no sampling_gap).
	freshTotals := ChannelTotalsSnapshot{
		Metric:      "channel_sync_delta",
		UpdatedAt:   now - 60,
		WindowStart: now - 360,
		WindowEnd:   now - 60,
		RecentError: "",
	}
	encodedTotals, err := common.Marshal(freshTotals)
	require.NoError(t, err)
	require.NoError(t, model.SaveDispatchSnapshot(model.DispatchSnapshotChannelTotals, string(encodedTotals), now-60))

	earlyReport, err := RunDashboardSyncWithReport(context.Background(), savedSkip)
	require.NoError(t, err)
	assert.Equal(t, "", earlyReport.RecentError)
	assert.Equal(t, now-60, LastChannelTotalsUpdatedAt())

	// Persistent dead-queue ordering puts oldest past-due unsettled channels ahead of newer/attempted ones.
	rOld, rNew := 501, 502
	require.NoError(t, model.DB.Create(&model.DispatchMapping{
		ChannelId: 31, Downstream: "man", DownstreamGroup: "g",
		Status: "dead", RemoteChannelId: &rOld, CreatedAt: now - 10*86400, UpdatedAt: now - 10*86400,
	}).Error)
	require.NoError(t, model.DB.Create(&model.DispatchMapping{
		ChannelId: 32, Downstream: "man", DownstreamGroup: "g",
		Status: "dead", RemoteChannelId: &rNew, CreatedAt: now - 2*86400, UpdatedAt: now - 2*86400,
	}).Error)
	require.NoError(t, model.DB.Create(&model.DispatchUsageSettlement{
		Downstream: "man", RemoteChannelId: rOld, DueAt: now - 9*86400,
	}).Error)
	require.NoError(t, model.DB.Create(&model.DispatchUsageSettlement{
		Downstream: "man", RemoteChannelId: rNew, DueAt: now - 1*86400,
	}).Error)
	manDead, err := model.DeadDispatchUsageRows(false, map[string]bool{"man": true})
	require.NoError(t, err)
	require.Len(t, manDead, 2)
	assert.Equal(t, rOld, manDead[0].RemoteChannelId)
	assert.Equal(t, rNew, manDead[1].RemoteChannelId)
}

func TestSupplierDeadSettlementFallbackAndNoReopen(t *testing.T) {
	setupDispatcherTestDB(t)

	now := time.Now().Unix()
	cfg := model.DefaultDispatchConfig()
	cfg.Enabled = true
	cfg.Downstreams = []model.DispatchDownstreamConfig{
		{Name: "man", BaseURL: "http://man.local", AuthMode: "token", Token: "tok", UserID: "1", Enabled: true, StatisticsMode: "none"},
	}
	cfg.RoutePrefixes = map[string]string{"man": "man"}
	savedCfg, err := model.SaveDispatchConfig(cfg, false)
	require.NoError(t, err)

	seedManDead := func(cid int, rid int, prevQuota *int64, dueAt int64, completedAt *int64, stableSince *int64) {
		require.NoError(t, model.DB.Create(&model.Channel{Id: cid, Name: fmt.Sprintf("ch-%d", cid), Type: 1, Group: "man-g", Status: 1, Key: "k"}).Error)
		r := rid
		require.NoError(t, model.DB.Create(&model.DispatchMapping{
			ChannelId: cid, Downstream: "man", DownstreamGroup: "g",
			Status: "dead", RemoteChannelId: &r, UsedQuota: prevQuota,
			CreatedAt: dueAt - 1800, UpdatedAt: dueAt - 1800,
		}).Error)
		require.NoError(t, model.DB.Create(&model.DispatchUsageSettlement{
			Downstream: "man", RemoteChannelId: rid,
			DueAt: dueAt, CompletedAt: completedAt, StableSince: stableSince,
		}).Error)
	}

	// 601: already settled 12h ago (still within 24h of due), now man transiently returns updating + confirmed_quota=null.
	// Must NOT wipe completed_at / stable_since.
	q601 := int64(287806225)
	c601 := now - 12*3600
	s601 := now - 12*3600
	seedManDead(61, 601, &q601, now-13*3600, &c601, &s601)

	// 602: unsettled within 24h of due, man returns partial + pending_count=14 -> must wait (not settle early).
	q602 := int64(5000)
	seedManDead(62, 602, &q602, now-3600, nil, nil)

	// 603: unsettled >24h past due, man stuck in updating + pending_count=38 + confirmed_quota=989517835 -> fallback settle & update quota.
	q603 := int64(100000)
	seedManDead(63, 603, &q603, now-5*86400, nil, nil)

	// 604: unsettled >24h past due, man stuck in updating + confirmed_quota=null -> fallback settle & preserve existing quota.
	q604 := int64(0)
	seedManDead(64, 604, &q604, now-10*86400, nil, nil)

	nowMs := now * 1000
	st3 := 3
	q602New := int64(5386800)
	q603New := int64(989517835)
	snapshot := map[usageTarget]ChannelStatsFetch{
		{downstream: "man", remoteID: 601}: {Stats: &ChannelStats{Status: &st3, UsedQuota: nil, UsageFinal: false, UsageSnapshotMs: &nowMs, FetchedAtMs: nowMs}},
		{downstream: "man", remoteID: 602}: {Stats: &ChannelStats{Status: &st3, UsedQuota: &q602New, UsageFinal: false, UsageSnapshotMs: &nowMs, FetchedAtMs: nowMs}},
		{downstream: "man", remoteID: 603}: {Stats: &ChannelStats{Status: &st3, UsedQuota: &q603New, UsageFinal: false, UsageSnapshotMs: &nowMs, FetchedAtMs: nowMs}},
		{downstream: "man", remoteID: 604}: {Stats: &ChannelStats{Status: &st3, UsedQuota: nil, UsageFinal: false, UsageSnapshotMs: &nowMs, FetchedAtMs: nowMs}},
	}

	runner := NewRunner()
	defer runner.closeClients()
	report, err := runner.UsageSync(context.Background(), savedCfg, true, snapshot)
	require.NoError(t, err)
	assert.Equal(t, 2, report.Settled)

	// 601: settlement preserved, NOT wiped back to nil; last_attempt_at updated; used_quota preserved.
	var row601 model.DispatchUsageSettlement
	require.NoError(t, model.DB.Where("downstream = ? AND remote_channel_id = ?", "man", 601).First(&row601).Error)
	require.NotNil(t, row601.CompletedAt)
	assert.Equal(t, c601, *row601.CompletedAt)
	require.NotNil(t, row601.StableSince)
	assert.Equal(t, s601, *row601.StableSince)
	require.NotNil(t, row601.LastAttemptAt)
	m601, err := model.GetDispatchMapping(61, "man", "g")
	require.NoError(t, err)
	require.NotNil(t, m601.UsedQuota)
	assert.Equal(t, q601, *m601.UsedQuota)

	// 602: still unsettled within 24h grace window, but confirmed_quota updated and last_attempt_at advanced.
	var row602 model.DispatchUsageSettlement
	require.NoError(t, model.DB.Where("downstream = ? AND remote_channel_id = ?", "man", 602).First(&row602).Error)
	assert.Nil(t, row602.CompletedAt)
	require.NotNil(t, row602.LastAttemptAt)
	m602, err := model.GetDispatchMapping(62, "man", "g")
	require.NoError(t, err)
	require.NotNil(t, m602.UsedQuota)
	assert.Equal(t, q602New, *m602.UsedQuota)

	// 603: >24h past due -> settled with confirmed_quota persisted and 7-day stable_since started.
	var row603 model.DispatchUsageSettlement
	require.NoError(t, model.DB.Where("downstream = ? AND remote_channel_id = ?", "man", 603).First(&row603).Error)
	require.NotNil(t, row603.CompletedAt)
	require.NotNil(t, row603.StableSince)
	assert.Nil(t, row603.FinalizedAt)
	m603, err := model.GetDispatchMapping(63, "man", "g")
	require.NoError(t, err)
	require.NotNil(t, m603.UsedQuota)
	assert.Equal(t, q603New, *m603.UsedQuota)

	// 604: >24h past due with confirmed_quota=null -> settled while preserving existing used_quota=0.
	var row604 model.DispatchUsageSettlement
	require.NoError(t, model.DB.Where("downstream = ? AND remote_channel_id = ?", "man", 604).First(&row604).Error)
	require.NotNil(t, row604.CompletedAt)
	require.NotNil(t, row604.StableSince)
	assert.Nil(t, row604.FinalizedAt)
	m604, err := model.GetDispatchMapping(64, "man", "g")
	require.NoError(t, err)
	require.NotNil(t, m604.UsedQuota)
	assert.Equal(t, int64(0), *m604.UsedQuota)

	// Verify channel log event classification for fallback settlement and post-30m monitoring:
	// 601/602 -> post_ban_monitor (past 30m, waiting or transiently updating), 603/604 -> settled (first settled).
	eventsByRemote := make(map[int]string, len(report.ChannelLogs))
	for _, entry := range report.ChannelLogs {
		eventsByRemote[entry.RemoteChannelId] = entry.Event
	}
	assert.Equal(t, model.DispatchChannelEventPostBanMonitor, eventsByRemote[601])
	assert.Equal(t, model.DispatchChannelEventPostBanMonitor, eventsByRemote[602])
	assert.Equal(t, model.DispatchChannelEventSettled, eventsByRemote[603])
	assert.Equal(t, model.DispatchChannelEventSettled, eventsByRemote[604])
}

func TestAzureProbeDueSchedule(t *testing.T) {
	const created = int64(1_700_000_000)
	const day = int64(24 * 3600)
	models := []string{"gpt-5", "gpt-5-mini"}

	strPtr := func(s string) *string { return &s }

	cases := []struct {
		name string
		ch   model.Channel
		now  int64
		want bool
	}{
		{
			name: "new channel with nil azure_meta is due immediately",
			ch:   model.Channel{CreatedTime: created},
			now:  created + 10,
			want: true,
		},
		{
			name: "all models probed in current 24h window before boundary",
			ch: model.Channel{
				CreatedTime: created,
				AzureMeta:   strPtr(fmt.Sprintf(`[{"model":"gpt-5","probed_at":%d},{"model":"gpt-5-mini","probed_at":%d}]`, created+30, created+31)),
			},
			now:  created + day - 1,
			want: false,
		},
		{
			name: "exact 24h boundary from created_time triggers refresh",
			ch: model.Channel{
				CreatedTime: created,
				AzureMeta:   strPtr(fmt.Sprintf(`[{"model":"gpt-5","probed_at":%d},{"model":"gpt-5-mini","probed_at":%d}]`, created+3600, created+3600)),
			},
			now:  created + day,
			want: true,
		},
		{
			name: "anchored to created_time without drift on day 3",
			ch: model.Channel{
				CreatedTime: created,
				AzureMeta:   strPtr(fmt.Sprintf(`[{"model":"gpt-5","probed_at":%d},{"model":"gpt-5-mini","probed_at":%d}]`, created+2*day+60, created+2*day+60)),
			},
			now:  created + 3*day - 1,
			want: false,
		},
		{
			name: "missing model in azure_meta triggers full probe",
			ch: model.Channel{
				CreatedTime: created,
				AzureMeta:   strPtr(fmt.Sprintf(`[{"model":"gpt-5","probed_at":%d}]`, created+30)),
			},
			now:  created + 60,
			want: true,
		},
		{
			name: "legacy zero created_time skips within 24h of probe",
			ch: model.Channel{
				CreatedTime: 0,
				AzureMeta:   strPtr(fmt.Sprintf(`[{"model":"gpt-5","probed_at":%d},{"model":"gpt-5-mini","probed_at":%d}]`, created, created)),
			},
			now:  created + day - 1,
			want: false,
		},
		{
			name: "legacy zero created_time refreshes at 24h since probe",
			ch: model.Channel{
				CreatedTime: 0,
				AzureMeta:   strPtr(fmt.Sprintf(`[{"model":"gpt-5","probed_at":%d},{"model":"gpt-5-mini","probed_at":%d}]`, created, created)),
			},
			now:  created + day,
			want: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, azureProbeDue(tc.ch, models, tc.now))
		})
	}
}

func TestAzureNewProbeAllModelsAnd24hRefresh(t *testing.T) {
	setupDispatcherTestDB(t)

	var mu sync.Mutex
	probedPaths := make(map[string]int)
	failModel := ""
	tpmByModel := map[string]string{
		"gpt-5":                  "2500000",  // Tier 3
		"gpt-5-codex":            "7000000",  // Tier 4
		"text-embedding-3-large": "2500000",  // Tier 2
		"gpt-5-mini":             "10000000", // Tier 4
	}

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		modelName := ""
		switch {
		case r.URL.Path == "/openai/v1/responses":
			var req map[string]any
			_ = common.Unmarshal(body, &req)
			modelName, _ = req["model"].(string)
		case strings.HasPrefix(r.URL.Path, "/openai/deployments/"):
			rest := strings.TrimPrefix(r.URL.Path, "/openai/deployments/")
			modelName, _, _ = strings.Cut(rest, "/")
		}
		mu.Lock()
		probedPaths[r.URL.Path+":"+modelName]++
		shouldFail := failModel != "" && failModel == modelName
		tpm := tpmByModel[modelName]
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("x-ms-region", "East US 2")
		if shouldFail {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":{"message":"transient upstream failure"}}`))
			return
		}
		if tpm != "" {
			w.Header().Set("x-ratelimit-limit-tokens", tpm)
			w.Header().Set("x-ratelimit-limit-requests", "100")
		}
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprintf(w, `{"model":"%s-2026"}`, modelName)
	}))
	defer upstream.Close()

	now := time.Now().Unix()
	baseURL := upstream.URL
	mapping := `{"alias-gpt5":"gpt-5"}`

	// 1) New enabled Azure channel with 4 distinct models (including responses, embeddings, and alias mapping).
	newCh := model.Channel{
		Type:         constant.ChannelTypeAzure,
		Status:       common.ChannelStatusEnabled,
		Name:         "azure-new-multi",
		BaseURL:      &baseURL,
		Key:          "sk-test-new",
		Models:       "gpt-5, gpt-5-codex, text-embedding-3-large, alias-gpt5, gpt-5",
		ModelMapping: &mapping,
		CreatedTime:  now - 30,
	}
	require.NoError(t, model.DB.Create(&newCh).Error)

	// 2) Disabled Azure channel must not be probed.
	disabledCh := model.Channel{
		Type:        constant.ChannelTypeAzure,
		Status:      common.ChannelStatusManuallyDisabled,
		Name:        "azure-disabled",
		BaseURL:     &baseURL,
		Key:         "sk-test-disabled",
		Models:      "gpt-5",
		CreatedTime: now - 30,
	}
	require.NoError(t, model.DB.Create(&disabledCh).Error)

	// 3) Existing enabled Azure channel that entered a new 24h window from created_time.
	//    Probed 23h ago (in previous window), so it must refresh all models now.
	oldProbedAt := now - 23*3600
	staleMeta := fmt.Sprintf(
		`[{"model":"gpt-5","tier":1,"tpm":250000,"region":"eastus","status":200,"probed_at":%d},{"model":"gpt-5-mini","tier":2,"tpm":1000000,"region":"eastus","status":200,"probed_at":%d}]`,
		oldProbedAt, oldProbedAt,
	)
	refreshCh := model.Channel{
		Type:        constant.ChannelTypeAzure,
		Status:      common.ChannelStatusEnabled,
		Name:        "azure-refresh-24h",
		BaseURL:     &baseURL,
		Key:         "sk-test-refresh",
		Models:      "gpt-5,gpt-5-mini",
		CreatedTime: now - 24*3600 - 15,
		AzureMeta:   &staleMeta,
	}
	require.NoError(t, model.DB.Create(&refreshCh).Error)

	// Simulate transient 500 on gpt-5-mini during refreshCh's 24h update.
	failModel = "gpt-5-mini"

	runner := NewRunner()
	defer runner.closeClients()
	cfg := model.DefaultDispatchConfig()

	require.NoError(t, runner.AzureNewProbe(context.Background(), cfg))

	// Verify all 4 unique models on newCh were probed via their proper endpoints.
	mu.Lock()
	assert.Equal(t, 3, probedPaths["/openai/v1/responses:gpt-5"]) // newCh gpt-5 + alias-gpt5 + refreshCh gpt-5
	assert.Equal(t, 1, probedPaths["/openai/v1/responses:gpt-5-codex"])
	assert.Equal(t, 1, probedPaths["/openai/deployments/text-embedding-3-large/embeddings:text-embedding-3-large"])
	assert.Equal(t, 1, probedPaths["/openai/v1/responses:gpt-5-mini"])
	mu.Unlock()

	var savedNew model.Channel
	require.NoError(t, model.DB.First(&savedNew, newCh.Id).Error)
	newEntries, err := model.ParseAzureMetaEntries(savedNew.AzureMeta)
	require.NoError(t, err)
	require.Len(t, newEntries, 4)
	assert.Equal(t, "gpt-5", newEntries[0]["model"])
	assert.EqualValues(t, 3, newEntries[0]["tier"])
	assert.Equal(t, "gpt-5-codex", newEntries[1]["model"])
	assert.EqualValues(t, 4, newEntries[1]["tier"])
	assert.Equal(t, "text-embedding-3-large", newEntries[2]["model"])
	assert.EqualValues(t, 2, newEntries[2]["tier"])
	assert.Equal(t, "alias-gpt5", newEntries[3]["model"])
	assert.EqualValues(t, 3, newEntries[3]["tier"])

	// Disabled channel remains untouched.
	var savedDisabled model.Channel
	require.NoError(t, model.DB.First(&savedDisabled, disabledCh.Id).Error)
	assert.Nil(t, savedDisabled.AzureMeta)

	// Refresh channel: gpt-5 upgraded from Tier 1 to Tier 3; gpt-5-mini kept previous Tier 2 while recording status 500 & advancing probed_at.
	var savedRefresh model.Channel
	require.NoError(t, model.DB.First(&savedRefresh, refreshCh.Id).Error)
	refreshEntries, err := model.ParseAzureMetaEntries(savedRefresh.AzureMeta)
	require.NoError(t, err)
	require.Len(t, refreshEntries, 2)
	assert.Equal(t, "gpt-5", refreshEntries[0]["model"])
	assert.EqualValues(t, 3, refreshEntries[0]["tier"])
	assert.EqualValues(t, 2500000, refreshEntries[0]["tpm"])
	assert.Equal(t, "gpt-5-mini", refreshEntries[1]["model"])
	assert.EqualValues(t, 2, refreshEntries[1]["tier"])
	assert.EqualValues(t, 1000000, refreshEntries[1]["tpm"])
	assert.EqualValues(t, 500, refreshEntries[1]["status"])
	assert.NotEmpty(t, refreshEntries[1]["err"])
	assert.GreaterOrEqual(t, int64(refreshEntries[1]["probed_at"].(float64)), now-1)

	// Immediate second run must skip both channels (no extra HTTP requests).
	mu.Lock()
	beforeTotal := 0
	for _, n := range probedPaths {
		beforeTotal += n
	}
	mu.Unlock()
	require.NoError(t, runner.AzureNewProbe(context.Background(), cfg))
	mu.Lock()
	afterTotal := 0
	for _, n := range probedPaths {
		afterTotal += n
	}
	mu.Unlock()
	assert.Equal(t, beforeTotal, afterTotal)

	// Newer manual test metadata must not be overwritten by an older probe batch.
	futureManualAt := now + 600
	updated, err := model.SaveAzureProbeMetadata(refreshCh.Id, []map[string]any{
		{"model": "gpt-5", "tier": 5, "tpm": int64(30000000), "probed_at": futureManualAt, "status": 200},
		{"model": "gpt-5-mini", "tier": 2, "tpm": int64(1000000), "probed_at": now, "status": 200},
	})
	require.NoError(t, err)
	require.True(t, updated)
	_, err = model.SaveAzureProbeMetadata(refreshCh.Id, []map[string]any{
		{"model": "gpt-5", "tier": 1, "tpm": int64(250000), "probed_at": now + 10, "status": 200},
		{"model": "gpt-5-mini", "tier": 4, "tpm": int64(10000000), "probed_at": now + 10, "status": 200},
	})
	require.NoError(t, err)
	require.NoError(t, model.DB.First(&savedRefresh, refreshCh.Id).Error)
	mergedEntries, err := model.ParseAzureMetaEntries(savedRefresh.AzureMeta)
	require.NoError(t, err)
	require.Len(t, mergedEntries, 2)
	assert.EqualValues(t, 5, mergedEntries[0]["tier"])
	assert.EqualValues(t, 4, mergedEntries[1]["tier"])
}

func TestChannelSyncLogPersistsFullSanitizedDetails(t *testing.T) {
	setupDispatcherTestDB(t)

	now := time.Now().Unix()
	tag := "azure-vendor-a"
	azureMeta := `[{"model":"gpt-5","tier":3,"tpm":2500000,"region":"eastus2","probed_at":1700000000}]`
	masterCh := model.Channel{
		Id:          77,
		Type:        constant.ChannelTypeAzure,
		Status:      common.ChannelStatusEnabled,
		Name:        "master-man-77",
		Group:       "man:azure_eastus2",
		Tag:         &tag,
		Key:         "sk-master-top-secret-key",
		CreatedTime: now - 7200,
		AzureMeta:   &azureMeta,
	}
	require.NoError(t, model.DB.Create(&masterCh).Error)

	remoteID := 3948
	prevQuota := int64(313230)
	prevReason := "[手动禁用]"
	require.NoError(t, model.DB.Create(&model.DispatchMapping{
		ChannelId:       77,
		Downstream:      "man",
		DownstreamGroup: "azure_eastus2",
		Status:          "dead",
		RemoteChannelId: &remoteID,
		UsedQuota:       &prevQuota,
		BanReason:       &prevReason,
		CreatedAt:       now - 7200,
		UpdatedAt:       now - 3600,
	}).Error)
	dueAt := now - 3600
	require.NoError(t, model.DB.Create(&model.DispatchUsageSettlement{
		Downstream:      "man",
		RemoteChannelId: remoteID,
		DueAt:           dueAt,
	}).Error)

	failRemoteID := 3949
	require.NoError(t, model.DB.Create(&model.DispatchMapping{
		ChannelId:       77,
		Downstream:      "man",
		DownstreamGroup: "azure_westus",
		Status:          "ok",
		RemoteChannelId: &failRemoteID,
		CreatedAt:       now - 7200,
		UpdatedAt:       now - 3600,
	}).Error)

	cfg := model.DefaultDispatchConfig()
	cfg.Enabled = true
	cfg.Downstreams = []model.DispatchDownstreamConfig{
		{
			Name:           "man",
			BaseURL:        "http://man.local",
			AuthMode:       "token",
			Token:          "tok-man-secret",
			UserID:         "1",
			Enabled:        true,
			StatisticsMode: "none",
		},
	}
	cfg.RoutePrefixes = map[string]string{"man": "man"}
	savedCfg, err := model.SaveDispatchConfig(cfg, false)
	require.NoError(t, err)

	manClient := &DownstreamClient{
		baseURL:        "http://man.local",
		authMode:       "token",
		token:          "tok-man-secret",
		gatewaySummary: true,
		supplierQuota:  true,
		httpClient: &http.Client{
			Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				rec := httptest.NewRecorder()
				switch {
				case r.URL.Path == "/api/channel/3948":
					payload := map[string]any{
						"success": true,
						"message": "ok",
						"data": map[string]any{
							"id":              3948,
							"type":            3,
							"name":            "mang-42ff",
							"group":           "azure_eastus2",
							"status":          2,
							"key":             "sk-remote-secret-must-redact",
							"created_time":    now - 7000,
							"response_time":   420,
							"other_info":      `{"status_reason":"upstream 401","status_time":1700001000,"operator":"ops-bot"}`,
							"setting":         `{"proxy":"http://alice:supersecret@10.0.0.1:8080","region":"eastus2"}`,
							"header_override": `{"Authorization":"Bearer secret-header-token","X-Trace":"trace-123"}`,
							"channel_display_quota": map[string]any{
								"status":          "ready",
								"from_ms":         1,
								"snapshot_at_ms":  now * 1000,
								"confirmed_quota": "313230",
								"pending_count":   0,
							},
						},
					}
					raw, _ := common.Marshal(payload)
					_, _ = rec.Write(raw)
				case r.URL.Path == "/api/channel/security_gateway/summary":
					payload := map[string]any{
						"success": true,
						"data": map[string]any{
							"items": []any{
								map[string]any{
									"channel_id":                3948,
									"phase":                     "disabled_retained",
									"last_status":               "failed",
									"binding_status":            "active",
									"security_gateway_required": true,
									"last_error":                "gateway_health_check_timeout",
									"gateway_token":             "gw-secret-token",
								},
							},
						},
					}
					raw, _ := common.Marshal(payload)
					_, _ = rec.Write(raw)
				case r.URL.Path == "/api/channel/3949":
					rec.Header().Set("Retry-After", "120")
					rec.WriteHeader(http.StatusTooManyRequests)
					_, _ = rec.WriteString(`{"success":false,"message":"rate limited","access_token":"leak-me-not"}`)
				default:
					rec.WriteHeader(http.StatusNotFound)
				}
				return rec.Result(), nil
			}),
		},
	}

	runner := NewRunner()
	defer runner.closeClients()
	runner.cfg = savedCfg
	runner.clients["man"] = manClient
	runner.usageClient["man"] = manClient

	snapshot := map[usageTarget]ChannelStatsFetch{
		{downstream: "man", remoteID: 3948}: manClient.FetchChannelStats(context.Background(), 3948),
		{downstream: "man", remoteID: 3949}: manClient.FetchChannelStats(context.Background(), 3949),
	}
	started := time.Now()
	report, err := runner.UsageSync(context.Background(), savedCfg, false, snapshot)
	require.NoError(t, err)
	runner.recordUsageSyncLog(model.DispatchSyncTypeManUsage, model.DispatchSyncTriggerManual, started, report, nil)

	okLogs, okTotal, _, err := model.GetDispatchChannelSyncLogs(model.DispatchChannelSyncLogFilter{
		Downstream:      "man",
		RemoteChannelId: 3948,
	}, 0, 10)
	require.NoError(t, err)
	require.Equal(t, int64(1), okTotal)
	require.Len(t, okLogs, 1)

	detailsRaw := string(okLogs[0].Details)
	require.NotEmpty(t, detailsRaw)
	assert.NotContains(t, detailsRaw, "sk-master-top-secret-key")
	assert.NotContains(t, detailsRaw, "sk-remote-secret-must-redact")
	assert.NotContains(t, detailsRaw, "supersecret")
	assert.NotContains(t, detailsRaw, "secret-header-token")
	assert.NotContains(t, detailsRaw, "gw-secret-token")

	var details map[string]any
	require.NoError(t, common.UnmarshalJsonStr(detailsRaw, &details))
	assert.Equal(t, "dead_settlement", details["sync_phase"])

	fetchInfo, ok := details["fetch"].(map[string]any)
	require.True(t, ok)
	assert.EqualValues(t, 200, fetchInfo["http_status"])

	remoteCh, ok := details["remote_channel"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "[REDACTED]", remoteCh["key"])
	assert.EqualValues(t, 420, remoteCh["response_time"])

	otherInfo, ok := remoteCh["other_info"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "ops-bot", otherInfo["operator"])
	assert.Equal(t, "upstream 401", otherInfo["status_reason"])

	setting, ok := remoteCh["setting"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "http://REDACTED@10.0.0.1:8080", setting["proxy"])
	assert.Equal(t, "eastus2", setting["region"])

	headerOverride, ok := remoteCh["header_override"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "[REDACTED]", headerOverride["Authorization"])
	assert.Equal(t, "trace-123", headerOverride["X-Trace"])

	gwSummary, ok := details["security_gateway_summary"].(map[string]any)
	require.True(t, ok)
	assert.EqualValues(t, 200, gwSummary["http_status"])
	assert.Equal(t, true, gwSummary["ok"])
	gwItem, ok := gwSummary["item"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "gateway_health_check_timeout", gwItem["last_error"])
	assert.Equal(t, "[REDACTED]", gwItem["gateway_token"])

	settlement, ok := details["settlement"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, true, settlement["settled"])
	assert.Equal(t, true, settlement["first_settled"])

	masterMeta, ok := details["master_channel"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "azure-vendor-a", masterMeta["tag"])
	masterAzure, ok := masterMeta["azure_meta"].([]any)
	require.True(t, ok)
	require.Len(t, masterAzure, 1)

	failLogs, failTotal, _, err := model.GetDispatchChannelSyncLogs(model.DispatchChannelSyncLogFilter{
		Downstream:      "man",
		RemoteChannelId: 3949,
		Event:           model.DispatchChannelEventFetchFailed,
	}, 0, 10)
	require.NoError(t, err)
	require.Equal(t, int64(1), failTotal)
	require.Len(t, failLogs, 1)
	failDetailsRaw := string(failLogs[0].Details)
	assert.NotContains(t, failDetailsRaw, "leak-me-not")
	var failDetails map[string]any
	require.NoError(t, common.UnmarshalJsonStr(failDetailsRaw, &failDetails))
	failFetch, ok := failDetails["fetch"].(map[string]any)
	require.True(t, ok)
	assert.EqualValues(t, 429, failFetch["http_status"])
	assert.Equal(t, "120", failFetch["retry_after"])
	respBody, ok := failFetch["response_body"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "rate limited", respBody["message"])
	assert.Equal(t, "[REDACTED]", respBody["access_token"])
}

func TestDispatchPushLogPersistenceRedactionAndPruning(t *testing.T) {
	setupDispatcherTestDB(t)
	ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"ds-gpt":1,"ds-fail":1}`)

	now := time.Now().Unix()
	proxySetting := `{"proxy":"socks5://proxyuser:proxypass@10.0.0.9:1080"}`
	chOK := model.Channel{
		Id:          101,
		Type:        constant.ChannelTypeOpenAI,
		Status:      common.ChannelStatusEnabled,
		Name:        "master-push-ok",
		Group:       "ds-gpt",
		Key:         "sk-push-secret-key-must-redact",
		Setting:     &proxySetting,
		CreatedTime: now - 60,
	}
	chFail := model.Channel{
		Id:          102,
		Type:        constant.ChannelTypeOpenAI,
		Status:      common.ChannelStatusEnabled,
		Name:        "master-push-fail",
		Group:       "ds-fail",
		Key:         "sk-fail-secret-key-must-redact",
		CreatedTime: now - 60,
	}
	require.NoError(t, model.DB.Create(&chOK).Error)
	require.NoError(t, model.DB.Create(&chFail).Error)

	cfg := model.DefaultDispatchConfig()
	cfg.Enabled = true
	cfg.RetryMaxAttempts = 1
	cfg.RoutePrefixes = map[string]string{"ds": "ds"}
	cfg.Downstreams = []model.DispatchDownstreamConfig{
		{
			Name:           "ds",
			BaseURL:        "http://ds.local",
			AuthMode:       "token",
			Token:          "tok-ds-secret",
			UserID:         "1",
			Enabled:        true,
			StatisticsMode: "none",
		},
	}
	savedCfg, err := model.SaveDispatchConfig(cfg, false)
	require.NoError(t, err)

	client := &DownstreamClient{
		baseURL:  "http://ds.local",
		authMode: "token",
		token:    "tok-ds-secret",
		httpClient: &http.Client{
			Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				rec := httptest.NewRecorder()
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/api/channel/search":
					_, _ = rec.WriteString(`{"success":true,"data":{"items":[],"total":0}}`)
				case r.Method == http.MethodPost && r.URL.Path == "/api/channel/":
					bodyBytes, _ := io.ReadAll(r.Body)
					if strings.Contains(string(bodyBytes), "sk-fail-secret-key-must-redact") {
						_, _ = rec.WriteString(`{"success":false,"message":"rejected bad key sk-fail-secret-key-must-redact"}`)
					} else {
						_, _ = rec.WriteString(`{"success":true,"data":{"id":9001}}`)
					}
				case r.Method == http.MethodGet && r.URL.Path == "/api/channel/9001":
					_, _ = rec.WriteString(`{"success":true,"data":{"id":9001,"status":1,"used_quota":0,"name":"remote-9001","group":"gpt"}}`)
				default:
					rec.WriteHeader(http.StatusNotFound)
				}
				return rec.Result(), nil
			}),
		},
	}

	runner := NewRunner()
	runner.openAIProbeFn = stubHealthyOpenAIProbe
	runner.clients["ds"] = client

	require.NoError(t, runner.tick(context.Background(), savedCfg, model.DispatchSyncTriggerManual))

	// Verify created & exhausted push logs were persisted with secrets redacted.
	allLogs, total, summary, err := model.GetDispatchPushLogs(model.DispatchPushLogFilter{}, 0, 20)
	require.NoError(t, err)
	require.Equal(t, int64(2), total)
	assert.Equal(t, int64(1), summary.SuccessCount)
	assert.Equal(t, int64(0), summary.RetryCount)
	assert.Equal(t, int64(1), summary.FailedCount)

	var okLog, failLog *model.DispatchPushLog
	for _, entry := range allLogs {
		if entry.ChannelId == 101 {
			okLog = entry
		} else if entry.ChannelId == 102 {
			failLog = entry
		}
	}
	require.NotNil(t, okLog)
	assert.Equal(t, model.DispatchPushActionCreate, okLog.Action)
	assert.Equal(t, model.DispatchPushEventCreated, okLog.Event)
	assert.Equal(t, model.DispatchPushStatusSuccess, okLog.Status)
	assert.Equal(t, model.DispatchSyncTriggerManual, okLog.TriggerSource)
	assert.Equal(t, 9001, okLog.RemoteChannelId)
	assert.Equal(t, "master-push-ok", okLog.ChannelName)
	assert.Equal(t, 200, okLog.HTTPStatus)
	assert.NotContains(t, string(okLog.Details), "sk-push-secret-key-must-redact")
	assert.NotContains(t, string(okLog.Details), "proxypass")

	require.NotNil(t, failLog)
	assert.Equal(t, model.DispatchPushActionCreate, failLog.Action)
	assert.Equal(t, model.DispatchPushEventExhausted, failLog.Event)
	assert.Equal(t, model.DispatchPushStatusFailed, failLog.Status)
	assert.Equal(t, `{"message":"rejected bad key [redacted]","success":false}`, failLog.ErrorMessage)
	assert.NotContains(t, string(failLog.Details), "sk-fail-secret-key-must-redact")

	failMapping, err := model.GetDispatchMapping(102, "ds", "fail")
	require.NoError(t, err)
	require.NotNil(t, failMapping)
	require.NotNil(t, failMapping.LastError)
	assert.Equal(t, `{"message":"rejected bad key [redacted]","success":false}`, *failMapping.LastError)

	// Stale high last_repush_request watermark (e.g. after DB sequence reset) must NOT drop repush requests.
	require.NoError(t, model.SetDispatchMeta(model.DispatchMetaLastRepushRequest, "99999"))
	require.NoError(t, runner.SyncDispatchInfo(savedCfg))

	// Queue manual repush for channel 101 (ok) and channel 102 (failed/exhausted) and verify repush_reset logs.
	require.NoError(t, model.CreateDispatchRequest(101, "ds", "gpt", 1))
	require.NoError(t, model.CreateDispatchRequest(102, "ds", "fail", 1))
	require.NoError(t, runner.ProcessRepush(context.Background(), savedCfg))

	repushLogs, repushTotal, _, err := model.GetDispatchPushLogs(model.DispatchPushLogFilter{
		Action: model.DispatchPushActionRepush,
		Event:  model.DispatchPushEventRepushReset,
	}, 0, 10)
	require.NoError(t, err)
	require.Equal(t, int64(2), repushTotal)
	require.Len(t, repushLogs, 2)
	assert.Equal(t, model.DispatchSyncTriggerManual, repushLogs[0].TriggerSource)
	var found101, found102 bool
	for _, rl := range repushLogs {
		if rl.ChannelId == 101 {
			found101 = true
			assert.Equal(t, 9001, rl.RemoteChannelId)
		}
		if rl.ChannelId == 102 {
			found102 = true
			assert.Equal(t, model.DispatchPushStatusSuccess, rl.Status)
		}
	}
	assert.True(t, found101)
	assert.True(t, found102)

	resetMapping, err := model.GetDispatchMapping(102, "ds", "fail")
	require.NoError(t, err)
	require.NotNil(t, resetMapping)
	assert.Equal(t, "pending", resetMapping.Status)
	assert.False(t, resetMapping.Exhausted)
	assert.Equal(t, 0, resetMapping.Attempts)

	// Skipped repush (unregistered target) still writes a visible skipped push log.
	require.NoError(t, model.DB.Create(&model.DispatchRequest{
		ChannelId: 102, Downstream: "ds", DownstreamGroup: "unregistered-group", UserId: 1, CreatedTime: now,
	}).Error)
	require.NoError(t, runner.ProcessRepush(context.Background(), savedCfg))
	skippedLogs, skippedTotal, _, err := model.GetDispatchPushLogs(model.DispatchPushLogFilter{
		Action: model.DispatchPushActionRepush,
		Status: model.DispatchPushStatusSkipped,
	}, 0, 10)
	require.NoError(t, err)
	require.Equal(t, int64(1), skippedTotal)
	require.Len(t, skippedLogs, 1)
	assert.Equal(t, "unregistered-group", skippedLogs[0].DownstreamGroup)

	// Verify pruning respects maxRows.
	require.NoError(t, model.PruneDispatchPushLogs(model.DispatchPushLogRetentionSeconds, 1))
	_, remTotal, _, err := model.GetDispatchPushLogs(model.DispatchPushLogFilter{}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(1), remTotal)
}

func TestNoahgrapeDeliverySkipsProxyWhenPoolEmptyOrDisabled(t *testing.T) {
	for _, tc := range []struct {
		name    string
		proxies []model.DispatchProxy
	}{
		{name: "empty pool", proxies: []model.DispatchProxy{}},
		{name: "all disabled", proxies: []model.DispatchProxy{
			{Name: "disabled", Proxy: "socks5h://u:p@1.2.3.4:1080", Enabled: false},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupDispatcherTestDB(t)
			ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"noahgrape-azure_eastus2":1}`)

			_, err := model.SaveDispatchProxyPool(model.DispatchProxyPool{Proxies: tc.proxies})
			require.NoError(t, err)

			settingJSON := `{"proxy":"socks5h://u1:p1@1.2.3.4:1080","socks5_proxy_level":"high","force_format":true}`
			ch := &model.Channel{
				Id:          201,
				Type:        constant.ChannelTypeAzure,
				Name:        "azure-src",
				Key:         "sk-azure-key",
				Models:      "gpt-4o",
				Status:      common.ChannelStatusEnabled,
				Group:       "noahgrape-azure_eastus2",
				Setting:     &settingJSON,
				CreatedTime: time.Now().Unix() - 60,
			}
			require.NoError(t, model.DB.Create(ch).Error)

			cfg := model.DefaultDispatchConfig()
			cfg.Enabled = true
			cfg.AzureGuardEnabled = false
			cfg.Downstreams = []model.DispatchDownstreamConfig{
				{
					Name:           "noahgrape",
					BaseURL:        "http://mock-noah.local",
					AuthMode:       "token",
					Token:          "tok",
					UserID:         "1",
					SendUserHeader: true,
					Enabled:        true,
					StatisticsMode: "data",
					Overrides: map[string]any{
						"setting": map[string]any{
							"mode":  "managed_socks5",
							"proxy": "socks5h://override:pass@9.9.9.9:1080",
						},
					},
				},
			}
			cfg.RoutePrefixes = map[string]string{"noahgrape": "noahgrape"}
			savedCfg, err := model.SaveDispatchConfig(cfg, false)
			require.NoError(t, err)

			var receivedSetting map[string]any
			postCount := 0
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/api/channel/search":
					_, _ = w.Write([]byte(`{"success":true,"data":{"items":[],"total":0}}`))
				case r.Method == http.MethodPost && r.URL.Path == "/api/channel/":
					postCount++
					var payload map[string]any
					require.NoError(t, common.DecodeJson(r.Body, &payload))
					chObj := payload["channel"].(map[string]any)
					require.NoError(t, common.UnmarshalJsonStr(chObj["setting"].(string), &receivedSetting))
					_, _ = w.Write([]byte(`{"success":true,"data":{"id":777}}`))
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			})

			runner := NewRunner()
			runner.clients["noahgrape"] = &DownstreamClient{
				baseURL:        "http://mock-noah.local",
				authMode:       "token",
				token:          "tok",
				userID:         "1",
				sendUserHeader: true,
				httpClient: &http.Client{
					Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
						rec := httptest.NewRecorder()
						handler.ServeHTTP(rec, req)
						return rec.Result(), nil
					}),
				},
			}

			// Create the pending mapping via Rescan, then seed a stale proxy assignment on the identity to verify it is cleared.
			require.NoError(t, runner.Rescan(savedCfg))
			identity, err := model.ReserveDispatchIdentity(ch.Id, "noahgrape", "azure_eastus2", "mang-")
			require.NoError(t, err)
			assigned, err := model.AssignDispatchIdentityProxy(identity.Id, "old-id", "socks5h://old:pass@5.6.7.8:1080")
			require.NoError(t, err)
			require.True(t, assigned)

			require.NoError(t, runner.tick(context.Background(), savedCfg, model.DispatchSyncTriggerManual))
			assert.Equal(t, 1, postCount)
			assert.Equal(t, true, receivedSetting["force_format"])
			assert.NotContains(t, receivedSetting, "proxy")
			assert.NotContains(t, receivedSetting, "mode")
			assert.NotContains(t, receivedSetting, "socks5_proxy_level")

			mapping, err := model.GetDispatchMapping(ch.Id, "noahgrape", "azure_eastus2")
			require.NoError(t, err)
			require.NotNil(t, mapping)
			assert.Equal(t, "ok", mapping.Status)
			require.NotNil(t, mapping.RemoteChannelId)
			assert.Equal(t, 777, *mapping.RemoteChannelId)

			updatedID, err := model.GetDispatchIdentity(identity.Id)
			require.NoError(t, err)
			require.NotNil(t, updatedID)
			assert.Empty(t, updatedID.ProxyPoolId)
			assert.Empty(t, updatedID.ProxyURL)
		})
	}
}

func TestUsageSyncKeywordAutoDisablePolicy(t *testing.T) {
	setupDispatcherTestDB(t)
	oldKeywords := operation_setting.AutomaticDisableKeywords
	t.Cleanup(func() { operation_setting.AutomaticDisableKeywords = oldKeywords })

	now := time.Now().Unix()
	nowMs := now * 1000
	st1 := common.ChannelStatusEnabled
	st2 := common.ChannelStatusManuallyDisabled
	st3 := common.ChannelStatusAutoDisabled

	strPtr := func(s string) *string { return &s }
	intPtr := func(v int) *int { return &v }
	int64Ptr := func(v int64) *int64 { return &v }

	type legSeed struct {
		downstream string
		group      string
		status     string
		remoteID   *int
		history    bool
	}
	type testCase struct {
		name              string
		usageDeadHandling bool
		keywords          []string
		legs              []legSeed
		snapshot          map[usageTarget]ChannelStatsFetch
		wantStatus        int
		wantAutoDisabled  int
		wantReasonSubstr  string
	}

	cases := []testCase{
		{
			name:              "status 3 with keyword match disables master despite failed and ok sibling legs",
			usageDeadHandling: true,
			keywords:          []string{"your credit balance is too low"},
			legs: []legSeed{
				{downstream: "ds-a", group: "g1", status: "ok", remoteID: intPtr(101)},
				{downstream: "ds-b", group: "g2", status: "ok", remoteID: intPtr(102)},
				{downstream: "ds-c", group: "g3", status: "failed", remoteID: nil},
			},
			snapshot: map[usageTarget]ChannelStatsFetch{
				{downstream: "ds-a", remoteID: 101}: {Stats: &ChannelStats{Status: &st3, RawBanReason: strPtr("YOUR CREDIT BALANCE IS TOO LOW"), BanTime: int64Ptr(now - 60), UsageFinal: true, FetchedAtMs: nowMs}},
				{downstream: "ds-b", remoteID: 102}: {Stats: &ChannelStats{Status: &st1, UsageFinal: true, FetchedAtMs: nowMs}},
			},
			wantStatus:       common.ChannelStatusAutoDisabled,
			wantAutoDisabled: 1,
			wantReasonSubstr: "[下游自动禁用] ds-a #101: YOUR CREDIT BALANCE IS TOO LOW",
		},
		{
			name:              "all downstream legs status 3 without keyword match do not disable master",
			usageDeadHandling: true,
			keywords:          []string{"your credit balance is too low"},
			legs: []legSeed{
				{downstream: "ds-a", group: "g1", status: "ok", remoteID: intPtr(201)},
				{downstream: "ds-b", group: "g2", status: "ok", remoteID: intPtr(202)},
			},
			snapshot: map[usageTarget]ChannelStatsFetch{
				{downstream: "ds-a", remoteID: 201}: {Stats: &ChannelStats{Status: &st3, RawBanReason: strPtr("downstream specific quota rule"), BanTime: int64Ptr(now - 60), UsageFinal: true, FetchedAtMs: nowMs}},
				{downstream: "ds-b", remoteID: 202}: {Stats: &ChannelStats{Status: &st3, RawBanReason: strPtr(""), BanTime: int64Ptr(now - 60), UsageFinal: true, FetchedAtMs: nowMs}},
			},
			wantStatus:       common.ChannelStatusEnabled,
			wantAutoDisabled: 0,
		},
		{
			name:              "manual disable status 2 with matching keyword does not disable master",
			usageDeadHandling: true,
			keywords:          []string{"your credit balance is too low"},
			legs: []legSeed{
				{downstream: "ds-a", group: "g1", status: "ok", remoteID: intPtr(301)},
			},
			snapshot: map[usageTarget]ChannelStatsFetch{
				{downstream: "ds-a", remoteID: 301}: {Stats: &ChannelStats{Status: &st2, RawBanReason: strPtr("Your credit balance is too low"), BanTime: int64Ptr(now - 60), UsageFinal: true, FetchedAtMs: nowMs}},
			},
			wantStatus:       common.ChannelStatusEnabled,
			wantAutoDisabled: 0,
		},
		{
			name:              "activation pending status 3 with matching keyword does not disable master",
			usageDeadHandling: true,
			keywords:          []string{"your credit balance is too low"},
			legs: []legSeed{
				{downstream: "ds-a", group: "g1", status: "ok", remoteID: intPtr(401)},
			},
			snapshot: map[usageTarget]ChannelStatsFetch{
				{downstream: "ds-a", remoteID: 401}: {Stats: &ChannelStats{Status: &st3, ActivationPending: true, RawBanReason: strPtr("Your credit balance is too low"), BanTime: int64Ptr(now - 60), UsageFinal: true, FetchedAtMs: nowMs}},
			},
			wantStatus:       common.ChannelStatusEnabled,
			wantAutoDisabled: 0,
		},
		{
			name:              "dead mapping rechecked in dead_settlement with keyword match disables master",
			usageDeadHandling: true,
			keywords:          []string{"permission denied"},
			legs: []legSeed{
				{downstream: "ds-a", group: "g1", status: "dead", remoteID: intPtr(501)},
			},
			snapshot: map[usageTarget]ChannelStatsFetch{
				{downstream: "ds-a", remoteID: 501}: {Stats: &ChannelStats{Status: &st3, RawBanReason: strPtr("upstream error: permission denied"), BanTime: int64Ptr(now - 60), UsageFinal: true, FetchedAtMs: nowMs}},
			},
			wantStatus:       common.ChannelStatusAutoDisabled,
			wantAutoDisabled: 1,
			wantReasonSubstr: "[下游自动禁用] ds-a #501: upstream error: permission denied",
		},
		{
			name:              "archived dispatch_history dead leg with keyword match does not disable master",
			usageDeadHandling: true,
			keywords:          []string{"permission denied"},
			legs: []legSeed{
				{downstream: "ds-a", group: "g1", status: "dead", remoteID: intPtr(601), history: true},
			},
			snapshot: map[usageTarget]ChannelStatsFetch{
				{downstream: "ds-a", remoteID: 601}: {Stats: &ChannelStats{Status: &st3, RawBanReason: strPtr("upstream error: permission denied"), BanTime: int64Ptr(now - 60), UsageFinal: true, FetchedAtMs: nowMs}},
			},
			wantStatus:       common.ChannelStatusEnabled,
			wantAutoDisabled: 0,
		},
		{
			name:              "usage_dead_handling false does not disable master",
			usageDeadHandling: false,
			keywords:          []string{"permission denied"},
			legs: []legSeed{
				{downstream: "ds-a", group: "g1", status: "ok", remoteID: intPtr(701)},
			},
			snapshot: map[usageTarget]ChannelStatsFetch{
				{downstream: "ds-a", remoteID: 701}: {Stats: &ChannelStats{Status: &st3, RawBanReason: strPtr("permission denied"), BanTime: int64Ptr(now - 60), UsageFinal: true, FetchedAtMs: nowMs}},
			},
			wantStatus:       common.ChannelStatusEnabled,
			wantAutoDisabled: 0,
		},
		{
			name:              "empty keywords do not disable master",
			usageDeadHandling: true,
			keywords:          nil,
			legs: []legSeed{
				{downstream: "ds-a", group: "g1", status: "ok", remoteID: intPtr(801)},
			},
			snapshot: map[usageTarget]ChannelStatsFetch{
				{downstream: "ds-a", remoteID: 801}: {Stats: &ChannelStats{Status: &st3, RawBanReason: strPtr("permission denied"), BanTime: int64Ptr(now - 60), UsageFinal: true, FetchedAtMs: nowMs}},
			},
			wantStatus:       common.ChannelStatusEnabled,
			wantAutoDisabled: 0,
		},
	}

	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setupDispatcherTestDB(t)
			operation_setting.AutomaticDisableKeywords = tc.keywords

			cfg := model.DefaultDispatchConfig()
			cfg.Enabled = true
			cfg.UsageDeadHandling = tc.usageDeadHandling
			cfg.Downstreams = []model.DispatchDownstreamConfig{
				{Name: "ds-a", BaseURL: "http://ds-a.local", AuthMode: "token", Token: "t1", UserID: "1", Enabled: true, StatisticsMode: "data"},
				{Name: "ds-b", BaseURL: "http://ds-b.local", AuthMode: "token", Token: "t2", UserID: "1", Enabled: true, StatisticsMode: "data"},
				{Name: "ds-c", BaseURL: "http://ds-c.local", AuthMode: "token", Token: "t3", UserID: "1", Enabled: true, StatisticsMode: "data"},
			}
			cfg.RoutePrefixes = map[string]string{"ds-a": "ds-a", "ds-b": "ds-b", "ds-c": "ds-c"}
			savedCfg, err := model.SaveDispatchConfig(cfg, false)
			require.NoError(t, err)

			channelID := 9000 + i
			require.NoError(t, model.DB.Create(&model.Channel{
				Id:     channelID,
				Name:   fmt.Sprintf("kw-ch-%d", channelID),
				Type:   1,
				Group:  "ds-a-g1",
				Status: common.ChannelStatusEnabled,
				Key:    "sk-test",
			}).Error)

			for _, leg := range tc.legs {
				if leg.history {
					require.NoError(t, model.DB.Create(&model.DispatchHistory{
						ChannelId:       channelID,
						Downstream:      leg.downstream,
						DownstreamGroup: leg.group,
						Status:          leg.status,
						RemoteChannelId: *leg.remoteID,
						RetiredAt:       now - 100,
					}).Error)
					continue
				}
				require.NoError(t, model.DB.Create(&model.DispatchMapping{
					ChannelId:       channelID,
					Downstream:      leg.downstream,
					DownstreamGroup: leg.group,
					Status:          leg.status,
					RemoteChannelId: leg.remoteID,
					CreatedAt:       now - 200,
					UpdatedAt:       now - 200,
				}).Error)
			}

			runner := NewRunner()
			defer runner.closeClients()
			report, err := runner.UsageSync(context.Background(), savedCfg, false, tc.snapshot)
			require.NoError(t, err)
			assert.Equal(t, tc.wantAutoDisabled, report.AutoDisabled)

			var stored model.Channel
			require.NoError(t, model.DB.First(&stored, channelID).Error)
			assert.Equal(t, tc.wantStatus, stored.Status)
			if tc.wantReasonSubstr != "" {
				assert.Contains(t, stored.GetOtherInfo()["status_reason"], tc.wantReasonSubstr)
			}
		})
	}
}

func TestAzureNewProbeAutoDisablePolicy(t *testing.T) {
	setupDispatcherTestDB(t)
	oldCodes := operation_setting.AutomaticDisableStatusCodeRanges
	oldKeywords := operation_setting.AutomaticDisableKeywords
	t.Cleanup(func() {
		operation_setting.AutomaticDisableStatusCodeRanges = oldCodes
		operation_setting.AutomaticDisableKeywords = oldKeywords
	})

	intPtr := func(v int) *int { return &v }
	now := time.Now().Unix()

	type probeResponse struct {
		status int
		body   string
	}
	type testCase struct {
		name               string
		codes              []operation_setting.StatusCodeRange
		keywords           []string
		models             string
		autoBan            int
		transportErr       bool
		mutateKeyInFlight  bool
		responses          map[string]probeResponse
		wantStatus         int
		wantReasonContains []string
		wantReasonExcluded []string
	}

	cases := []testCase{
		{
			name:     "all models HTTP 401 matching status range auto-disables and redacts key",
			codes:    []operation_setting.StatusCodeRange{{Start: 401, End: 401}},
			keywords: nil,
			models:   "gpt-6.2-astra,gpt-6.2-sol",
			autoBan:  1,
			responses: map[string]probeResponse{
				"gpt-6.2-astra": {status: http.StatusUnauthorized, body: `{"error":{"code":"401","message":"Access denied for key az-secret-key-123"}}`},
				"gpt-6.2-sol":   {status: http.StatusUnauthorized, body: `{"error":{"code":"401","message":"Access denied due to invalid subscription key"}}`},
			},
			wantStatus:         common.ChannelStatusAutoDisabled,
			wantReasonContains: []string{"[Azure配额探测] gpt-6.2-astra HTTP 401", "[redacted]"},
			wantReasonExcluded: []string{"az-secret-key-123"},
		},
		{
			name:     "HTTP 403 not in status range but matching keyword auto-disables",
			codes:    []operation_setting.StatusCodeRange{{Start: 401, End: 401}},
			keywords: []string{"permission denied"},
			models:   "gpt-6.2-astra",
			autoBan:  1,
			responses: map[string]probeResponse{
				"gpt-6.2-astra": {status: http.StatusForbidden, body: `{"error":{"message":"Upstream PERMISSION DENIED"}}`},
			},
			wantStatus:         common.ChannelStatusAutoDisabled,
			wantReasonContains: []string{"[Azure配额探测] gpt-6.2-astra HTTP 403", "PERMISSION DENIED"},
		},
		{
			name:     "non-matching HTTP 429 and 500 keep channel enabled",
			codes:    []operation_setting.StatusCodeRange{{Start: 401, End: 401}},
			keywords: []string{"permission denied"},
			models:   "gpt-6.2-astra,gpt-6.2-sol",
			autoBan:  1,
			responses: map[string]probeResponse{
				"gpt-6.2-astra": {status: http.StatusTooManyRequests, body: `{"error":{"message":"rate limited"}}`},
				"gpt-6.2-sol":   {status: http.StatusInternalServerError, body: `{"error":{"message":"transient backend error"}}`},
			},
			wantStatus: common.ChannelStatusEnabled,
		},
		{
			name:     "partial failure with one healthy 200 model keeps channel enabled",
			codes:    []operation_setting.StatusCodeRange{{Start: 401, End: 401}},
			keywords: []string{"invalid subscription key"},
			models:   "gpt-6.2-astra,gpt-6.2-sol",
			autoBan:  1,
			responses: map[string]probeResponse{
				"gpt-6.2-astra": {status: http.StatusOK, body: `{"model":"gpt-6.2-astra-2026"}`},
				"gpt-6.2-sol":   {status: http.StatusUnauthorized, body: `{"error":{"message":"invalid subscription key"}}`},
			},
			wantStatus: common.ChannelStatusEnabled,
		},
		{
			name:         "transport error keeps channel enabled even with matching keywords",
			codes:        []operation_setting.StatusCodeRange{{Start: 401, End: 401}},
			keywords:     []string{"connect", "refused", "eof"},
			models:       "gpt-6.2-astra",
			autoBan:      1,
			transportErr: true,
			wantStatus:   common.ChannelStatusEnabled,
		},
		{
			name:     "auto_ban disabled keeps channel enabled on HTTP 401",
			codes:    []operation_setting.StatusCodeRange{{Start: 401, End: 401}},
			keywords: nil,
			models:   "gpt-6.2-astra",
			autoBan:  0,
			responses: map[string]probeResponse{
				"gpt-6.2-astra": {status: http.StatusUnauthorized, body: `{"error":{"message":"unauthorized"}}`},
			},
			wantStatus: common.ChannelStatusEnabled,
		},
		{
			name:              "concurrent credential change in flight keeps channel enabled",
			codes:             []operation_setting.StatusCodeRange{{Start: 401, End: 401}},
			keywords:          nil,
			models:            "gpt-6.2-astra",
			autoBan:           1,
			mutateKeyInFlight: true,
			responses: map[string]probeResponse{
				"gpt-6.2-astra": {status: http.StatusUnauthorized, body: `{"error":{"message":"unauthorized"}}`},
			},
			wantStatus: common.ChannelStatusEnabled,
		},
	}

	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setupDispatcherTestDB(t)
			operation_setting.AutomaticDisableStatusCodeRanges = tc.codes
			operation_setting.AutomaticDisableKeywords = tc.keywords

			channelID := 9500 + i
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.mutateKeyInFlight {
					_ = model.DB.Model(&model.Channel{}).Where("id = ?", channelID).Update("key", "az-rotated-key").Error
				}
				modelName := ""
				switch {
				case r.URL.Path == "/openai/v1/responses":
					body, _ := io.ReadAll(r.Body)
					var req map[string]any
					_ = common.Unmarshal(body, &req)
					modelName, _ = req["model"].(string)
				case strings.HasPrefix(r.URL.Path, "/openai/deployments/"):
					rest := strings.TrimPrefix(r.URL.Path, "/openai/deployments/")
					modelName, _, _ = strings.Cut(rest, "/")
				}
				respSpec, ok := tc.responses[modelName]
				if !ok {
					respSpec = probeResponse{status: http.StatusInternalServerError, body: `{"error":{"message":"unexpected model"}}`}
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(respSpec.status)
				_, _ = w.Write([]byte(respSpec.body))
			}))
			baseURL := upstream.URL
			if tc.transportErr {
				upstream.Close()
			} else {
				defer upstream.Close()
			}

			ch := model.Channel{
				Id:          channelID,
				Type:        constant.ChannelTypeAzure,
				Status:      common.ChannelStatusEnabled,
				Name:        fmt.Sprintf("az-probe-%d", channelID),
				BaseURL:     &baseURL,
				Key:         "az-secret-key-123",
				Models:      tc.models,
				AutoBan:     intPtr(tc.autoBan),
				CreatedTime: now - 30,
			}
			require.NoError(t, model.DB.Create(&ch).Error)

			runner := NewRunner()
			defer runner.closeClients()
			require.NoError(t, runner.AzureNewProbe(context.Background(), model.DefaultDispatchConfig()))

			var stored model.Channel
			require.NoError(t, model.DB.First(&stored, channelID).Error)
			assert.Equal(t, tc.wantStatus, stored.Status)

			entries, err := model.ParseAzureMetaEntries(stored.AzureMeta)
			require.NoError(t, err)
			require.NotEmpty(t, entries)

			reason, _ := stored.GetOtherInfo()["status_reason"].(string)
			for _, sub := range tc.wantReasonContains {
				assert.Contains(t, reason, sub)
			}
			for _, sub := range tc.wantReasonExcluded {
				assert.NotContains(t, reason, sub)
			}
		})
	}
}

func TestUsageSyncLedgerIncrementSlimDetailsAnd60DayRetention(t *testing.T) {
	setupDispatcherTestDB(t)

	assert.Equal(t, int64(60*86400), model.DispatchChannelSyncLogRetentionSeconds)
	assert.Equal(t, 0, model.DispatchChannelSyncLogMaxRows)
	assert.Equal(t, int64(60*86400), model.DispatchSyncLogRetentionSeconds)
	assert.Equal(t, 0, model.DispatchSyncLogMaxRows)
	assert.Equal(t, int64(60*86400), model.DispatchPushLogRetentionSeconds)
	assert.Equal(t, 0, model.DispatchPushLogMaxRows)

	now := time.Now().Unix()
	require.NoError(t, model.DB.Create(&model.Channel{
		Id: 801, Name: "vertex-ch", Type: 41, Status: common.ChannelStatusEnabled,
		Key: "sk-secret-801", Group: "ds-g", UsedQuota: 1000, CreatorId: 56,
	}).Error)
	rid := 901
	initialQuota := int64(1000)
	require.NoError(t, model.DB.Create(&model.DispatchMapping{
		ChannelId: 801, Downstream: "ds-ledger", DownstreamGroup: "g",
		Status: "ok", RemoteChannelId: &rid, UsedQuota: &initialQuota,
		CreatedAt: now - 600, UpdatedAt: now - 600,
	}).Error)

	require.NoError(t, model.EnsureDispatchUsageLedgerInitialized(false))

	// First usage sync increases remote quota from 1000 -> 1450 (+450, routine quota_changed).
	// Second usage sync marks remote channel disabled with quota 1450 -> 1500 (+50, marked_dead).
	callCount := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount++
		w.Header().Set("Content-Type", "application/json")
		if callCount == 1 {
			_, _ = w.Write([]byte(`{"success":true,"data":{"id":901,"status":1,"used_quota":1450,"name":"remote-901","group":"g","response_time":120}}`))
			return
		}
		_, _ = w.Write([]byte(`{"success":true,"data":{"id":901,"status":3,"used_quota":1500,"name":"remote-901","group":"g","other_info":"{\"status_reason\":\"quota exhausted\"}"}}`))
	}))
	defer srv.Close()

	cfg := model.DefaultDispatchConfig()
	cfg.Enabled = true
	cfg.Downstreams = []model.DispatchDownstreamConfig{
		{Name: "ds-ledger", BaseURL: srv.URL, AuthMode: "token", Token: "tok", UserID: "1", Enabled: true},
	}
	cfg.RoutePrefixes = map[string]string{"ds-ledger": "ds"}

	runner := NewRunner()
	defer runner.closeClients()

	// Routine quota_changed sync.
	rep1, err := runner.UsageSync(context.Background(), cfg, true, nil)
	require.NoError(t, err)
	runner.recordUsageSyncLog(model.DispatchSyncTypeUsage, model.DispatchSyncTriggerManual, time.Now(), rep1, nil)

	// Marked disabled sync.
	rep2, err := runner.UsageSync(context.Background(), cfg, true, nil)
	require.NoError(t, err)
	runner.recordUsageSyncLog(model.DispatchSyncTypeUsage, model.DispatchSyncTriggerManual, time.Now(), rep2, nil)

	// Verify sync logs: routine quota_changed omits bulky remote_channel/master_channel, while marked_dead retains both.
	logs, total, summary, err := model.GetDispatchChannelSyncLogs(model.DispatchChannelSyncLogFilter{ChannelId: 801}, 0, 10)
	require.NoError(t, err)
	require.GreaterOrEqual(t, total, int64(2))
	assert.Equal(t, int64(500), summary.TotalDeltaQuota)

	byEvent := make(map[string]*model.DispatchChannelSyncLog, len(logs))
	for _, l := range logs {
		byEvent[l.Event] = l
		assert.Equal(t, 56, l.CreatorId)
		assert.Equal(t, "gemini-google-vertex", l.ChannelSource)
	}
	require.Contains(t, byEvent, model.DispatchChannelEventQuotaChanged)
	require.Contains(t, byEvent, model.DispatchChannelEventMarkedDead)
	var routineDetails, deadDetails map[string]any
	require.NoError(t, common.UnmarshalJsonStr(string(byEvent[model.DispatchChannelEventQuotaChanged].Details), &routineDetails))
	assert.NotContains(t, routineDetails, "remote_channel")
	assert.NotContains(t, routineDetails, "master_channel")

	require.NoError(t, common.UnmarshalJsonStr(string(byEvent[model.DispatchChannelEventMarkedDead].Details), &deadDetails))
	assert.Contains(t, deadDetails, "remote_channel")
	assert.Contains(t, deadDetails, "master_channel")

	// Verify cumulative ledger equals initial 1000 + 450 + 50 = 1500 and hourly ledger equals 500.
	totals, _, err := model.LoadDispatchUsageTotals([]int{56})
	require.NoError(t, err)
	require.Len(t, totals, 1)
	assert.Equal(t, int64(1500), totals[0].Quota)
	assert.Equal(t, "gemini-google-vertex", totals[0].Source)
	assert.Equal(t, "ds-ledger", totals[0].Downstream)

	curHour := now - now%3600
	hourly, err := model.LoadDispatchUsageHourly(curHour-3600, curHour+3600, []int{56})
	require.NoError(t, err)
	var hourlySum int64
	for _, h := range hourly {
		hourlySum += h.Quota
	}
	assert.Equal(t, int64(500), hourlySum)

	// Verify 60-day retention prunes rows older than 60 days while keeping 45-day-old rows (no MaxRows cap).
	require.NoError(t, model.CreateDispatchChannelSyncLogsBatch([]model.DispatchChannelSyncLog{
		{SyncedAt: now - 45*86400, ChannelId: 801, Downstream: "ds-ledger", RemoteChannelId: 901, Status: model.DispatchSyncStatusSuccess, Event: model.DispatchChannelEventQuotaChanged, DeltaQuota: 10},
		{SyncedAt: now - 61*86400, ChannelId: 801, Downstream: "ds-ledger", RemoteChannelId: 901, Status: model.DispatchSyncStatusSuccess, Event: model.DispatchChannelEventQuotaChanged, DeltaQuota: 20},
	}))
	require.NoError(t, model.PruneDispatchChannelSyncLogs(model.DispatchChannelSyncLogRetentionSeconds, model.DispatchChannelSyncLogMaxRows))
	_, remaining, _, err := model.GetDispatchChannelSyncLogs(model.DispatchChannelSyncLogFilter{ChannelId: 801}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, total+1, remaining)
}

func TestUsageLedgerStaysCompleteAcrossInterruptedSyncAndRepush(t *testing.T) {
	setupDispatcherTestDB(t)

	now := time.Now().Unix()
	require.NoError(t, model.DB.Create(&model.Channel{
		Id: 811, Name: "vertex-ch", Type: 41, Status: common.ChannelStatusEnabled,
		Key: "sk-secret-811", Group: "ds-g", UsedQuota: 1000, CreatorId: 57,
	}).Error)
	rid := 911
	quota := int64(1000)
	require.NoError(t, model.DB.Create(&model.DispatchMapping{
		ChannelId: 811, Downstream: "ds-ledger", DownstreamGroup: "g",
		Status: "ok", RemoteChannelId: &rid, UsedQuota: &quota, CreatedAt: now, UpdatedAt: now,
	}).Error)
	require.NoError(t, model.EnsureDispatchUsageLedgerInitialized(false))

	remoteQuota := 1450
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"success":true,"data":{"id":911,"status":1,"used_quota":%d,"name":"remote-911","group":"g"}}`, remoteQuota)
	}))
	defer srv.Close()
	cfg := model.DefaultDispatchConfig()
	cfg.Enabled = true
	cfg.Downstreams = []model.DispatchDownstreamConfig{
		{Name: "ds-ledger", BaseURL: srv.URL, AuthMode: "token", Token: "tok", UserID: "1", Enabled: true},
	}
	cfg.RoutePrefixes = map[string]string{"ds-ledger": "ds"}
	runner := NewRunner()
	defer runner.closeClients()

	assertLedger := func(wantTotal int64) {
		t.Helper()
		totals, _, err := model.LoadDispatchUsageTotals([]int{57})
		require.NoError(t, err)
		require.Len(t, totals, 1)
		assert.Equal(t, wantTotal, totals[0].Quota)
		assert.Equal(t, "gemini-google-vertex", totals[0].Source)
		hourly, err := model.LoadDispatchUsageHourly(now-now%3600, now-now%3600+3600, []int{57})
		require.NoError(t, err)
		var sum int64
		for _, h := range hourly {
			sum += h.Quota
		}
		assert.Equal(t, wantTotal-1000, sum)
	}

	// The process stops after UsageSync stored the new quota but before its sync log
	// is written. The next sync sees no increase, so the ledger must already have it.
	_, err := runner.UsageSync(context.Background(), cfg, true, nil)
	require.NoError(t, err)
	assertLedger(1450)

	// Writing the log of a completed sync must not count its increase again.
	remoteQuota = 1500
	report, err := runner.UsageSync(context.Background(), cfg, true, nil)
	require.NoError(t, err)
	runner.recordUsageSyncLog(model.DispatchSyncTypeUsage, model.DispatchSyncTriggerManual, time.Now(), report, nil)
	assertLedger(1500)

	// A repush refreshes the old remote channel before archiving it.
	remoteQuota = 1700
	mapping, err := model.GetDispatchMapping(811, "ds-ledger", "g")
	require.NoError(t, err)
	client, err := runner.getClient(cfg, "ds-ledger")
	require.NoError(t, err)
	stats := client.GetChannelStats(context.Background(), rid)
	require.NotNil(t, stats)
	runner.recordUsageBeforeRepush(mapping, stats)
	assertLedger(1700)
	var ch model.Channel
	require.NoError(t, model.DB.Select("used_quota").First(&ch, 811).Error)
	assert.Equal(t, int64(1700), ch.UsedQuota)
	_, _, summary, err := model.GetDispatchChannelSyncLogs(model.DispatchChannelSyncLogFilter{ChannelId: 811}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(250), summary.TotalDeltaQuota) // 50 + 200; the interrupted sync has no log

	// Usage read before the repush still lands on the archived channel, not its replacement.
	require.NoError(t, model.ArchiveAndResetDispatchMapping(811, "ds-ledger", "g", nil))
	late := int64(1720)
	observation := model.DispatchUsageObservation{
		SyncedAt: now, ChannelId: 811, Downstream: "ds-ledger", DownstreamGroup: "g", RemoteChannelId: rid, UsedQuota: &late,
	}
	prev, err := model.ApplyDispatchUsageObservation(observation)
	require.NoError(t, err)
	require.NotNil(t, prev)
	assert.Equal(t, int64(1700), *prev)
	assertLedger(1720)
	mapping, err = model.GetDispatchMapping(811, "ds-ledger", "g")
	require.NoError(t, err)
	assert.Nil(t, mapping.UsedQuota)

	observation.RemoteChannelId = 999
	_, err = model.ApplyDispatchUsageObservation(observation)
	require.Error(t, err)
	assertLedger(1720)
}

func TestChannelLastSyncTimeUpdateAndBackfill(t *testing.T) {
	setupDispatcherTestDB(t)

	now := time.Now().Unix()
	require.NoError(t, model.DB.Create(&model.Channel{Id: 901, Name: "sync-ok", Key: "k1", Group: "ds-sync-g", Status: common.ChannelStatusEnabled}).Error)
	require.NoError(t, model.DB.Create(&model.Channel{Id: 902, Name: "sync-fail", Key: "k2", Group: "ds-sync-g", Status: common.ChannelStatusEnabled, LastSyncTime: now - 1000}).Error)
	require.NoError(t, model.DB.Create(&model.Channel{Id: 903, Name: "sync-backfill", Key: "k3", Group: "ds-sync-g", Status: common.ChannelStatusEnabled}).Error)

	rid1, rid2, rid3 := 1001, 1002, 1003
	require.NoError(t, model.DB.Create(&model.DispatchMapping{
		ChannelId: 901, Downstream: "ds-sync", DownstreamGroup: "g", Status: "ok", RemoteChannelId: &rid1, CreatedAt: now - 500, UpdatedAt: now - 500,
	}).Error)
	require.NoError(t, model.DB.Create(&model.DispatchMapping{
		ChannelId: 902, Downstream: "ds-sync", DownstreamGroup: "g", Status: "ok", RemoteChannelId: &rid2, CreatedAt: now - 500, UpdatedAt: now - 500,
	}).Error)
	require.NoError(t, model.DB.Create(&model.DispatchMapping{
		ChannelId: 903, Downstream: "ds-sync", DownstreamGroup: "g", Status: "dead", RemoteChannelId: &rid3, CreatedAt: now - 500, UpdatedAt: now - 500,
	}).Error)
	require.NoError(t, model.DB.Create(&model.DispatchHistory{
		ChannelId: 903, Downstream: "ds-sync", DownstreamGroup: "g", Status: "dead", RemoteChannelId: 1004, RetiredAt: now - 400,
	}).Error)

	st1 := 1
	require.NoError(t, model.DB.Create(&model.DispatchDownstreamHealth{
		Downstream: "ds-sync", RemoteChannelId: rid3, Status: &st1, CheckedAtMs: (now - 300) * 1000,
	}).Error)
	require.NoError(t, model.DB.Create(&model.DispatchDownstreamHealth{
		Downstream: "ds-sync", RemoteChannelId: 1004, Status: &st1, CheckedAtMs: (now - 120) * 1000,
	}).Error)
	// Failed health check (status=nil) must not backfill a sync timestamp.
	require.NoError(t, model.DB.Create(&model.DispatchDownstreamHealth{
		Downstream: "ds-sync", RemoteChannelId: rid1, Status: nil, CheckedAtMs: (now - 50) * 1000,
	}).Error)

	require.NoError(t, model.EnsureChannelLastSyncTimeBackfilled())
	var ch901, ch903 model.Channel
	require.NoError(t, model.DB.First(&ch901, 901).Error)
	require.NoError(t, model.DB.First(&ch903, 903).Error)
	assert.Equal(t, int64(0), ch901.LastSyncTime, "failed health row should not backfill last_sync_time")
	assert.Equal(t, now-120, ch903.LastSyncTime, "backfill should pick max verified sync across mappings and histories")

	// Repeat call must be idempotent.
	require.NoError(t, model.EnsureChannelLastSyncTimeBackfilled())

	// UsageSync advances last_sync_time on success and leaves it unchanged on fetch failure.
	cfg := model.DefaultDispatchConfig()
	cfg.Downstreams = []model.DispatchDownstreamConfig{{Name: "ds-sync", BaseURL: "http://127.0.0.1:1", Enabled: true}}
	runner := NewRunner()
	fetchedMs := (now - 10) * 1000
	used := int64(250)
	snap := map[usageTarget]ChannelStatsFetch{
		{downstream: "ds-sync", remoteID: rid1}: {Stats: &ChannelStats{Status: &st1, UsedQuota: &used, FetchedAtMs: fetchedMs}},
		{downstream: "ds-sync", remoteID: rid2}: {Error: "timeout"},
	}
	_, err := runner.UsageSync(context.Background(), cfg, false, snap)
	require.NoError(t, err)

	var ch902 model.Channel
	require.NoError(t, model.DB.First(&ch901, 901).Error)
	require.NoError(t, model.DB.First(&ch902, 902).Error)
	assert.Equal(t, now-10, ch901.LastSyncTime)
	assert.Equal(t, now-1000, ch902.LastSyncTime, "failed fetch must not advance last_sync_time")

	// Older sync timestamp must not regress channel last_sync_time.
	changed, err := model.UpdateChannelLastSyncTimeBatch(map[int]int64{901: now - 500})
	require.NoError(t, err)
	assert.Equal(t, int64(0), changed)
	require.NoError(t, model.DB.First(&ch901, 901).Error)
	assert.Equal(t, now-10, ch901.LastSyncTime)

	// Sorting by last_sync_time asc puts oldest-synced channel first.
	var ordered []model.Channel
	require.NoError(t, model.NewChannelSortOptions("last_sync_time", "asc", false).Apply(model.DB.Model(&model.Channel{})).Find(&ordered).Error)
	require.Len(t, ordered, 3)
	assert.Equal(t, []int{902, 903, 901}, []int{ordered[0].Id, ordered[1].Id, ordered[2].Id})
}

func TestDeliverCreateSkipsPrePostSearchAndRecoversAttemptedIdentity(t *testing.T) {
	setupDispatcherTestDB(t)
	ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"noahgrape-vertex":1}`)

	cfg := model.DefaultDispatchConfig()
	cfg.Enabled = true
	cfg.RoutePrefixes = map[string]string{"noahgrape": "noahgrape"}
	cfg.Downstreams = []model.DispatchDownstreamConfig{
		{
			Name:           "noahgrape",
			BaseURL:        "http://mock-noah.local",
			AuthMode:       "token",
			Token:          "tok",
			UserID:         "1",
			SendUserHeader: true,
			Enabled:        true,
			StatisticsMode: "none",
		},
	}
	savedCfg, err := model.SaveDispatchConfig(cfg, false)
	require.NoError(t, err)

	ch1 := model.Channel{
		Id:     951,
		Type:   41,
		Status: common.ChannelStatusEnabled,
		Name:   "fresh-vertex",
		Key:    `{"type":"service_account","project_id":"p1"}`,
		Models: "gemini-3-flash-preview",
		Group:  "default,noahgrape-vertex",
	}
	ch2 := model.Channel{
		Id:     952,
		Type:   41,
		Status: common.ChannelStatusEnabled,
		Name:   "uncertain-vertex",
		Key:    `{"type":"service_account","project_id":"p2"}`,
		Models: "gemini-3-flash-preview",
		Group:  "default,noahgrape-vertex",
	}
	require.NoError(t, model.DB.Create(&ch1).Error)
	require.NoError(t, model.DB.Create(&ch2).Error)

	var searchCalls []url.Values
	postCalls := 0
	var createdNameFor952 string

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/channel/search":
			searchCalls = append(searchCalls, r.URL.Query())
			kw := r.URL.Query().Get("keyword")
			items := []map[string]any{}
			if kw != "" && kw == createdNameFor952 {
				items = append(items, map[string]any{"id": 572002, "name": kw, "group": "vertex"})
			}
			raw, _ := common.Marshal(map[string]any{"success": true, "data": map[string]any{"items": items, "total": len(items)}})
			_, _ = w.Write(raw)
		case r.Method == http.MethodPost && r.URL.Path == "/api/channel/":
			postCalls++
			var body struct {
				Channel struct {
					Name string `json:"name"`
					Key  string `json:"key"`
				} `json:"channel"`
			}
			require.NoError(t, common.DecodeJson(r.Body, &body))
			if strings.Contains(body.Channel.Key, "p1") {
				_, _ = w.Write([]byte(`{"success":true,"channel_id":572001}`))
				return
			}
			// Simulate an uncertain 502 after downstream persisted the channel.
			createdNameFor952 = body.Channel.Name
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`bad gateway`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	runner := NewRunner()
	runner.clients["noahgrape"] = &DownstreamClient{
		baseURL:        "http://mock-noah.local",
		authMode:       "token",
		token:          "tok",
		userID:         "1",
		sendUserHeader: true,
		httpClient: &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
				return rec.Result(), nil
			}),
		},
	}

	require.NoError(t, runner.Rescan(savedCfg))
	require.NoError(t, runner.deliver(context.Background(), savedCfg, model.DispatchSyncTriggerScheduled))

	// Fresh unattempted identities must not call /api/channel/search before POST.
	assert.Empty(t, searchCalls, "unattempted deliveries should skip pre-create search")
	assert.Equal(t, 2, postCalls)

	m1, err := model.GetDispatchMapping(951, "noahgrape", "vertex")
	require.NoError(t, err)
	require.NotNil(t, m1)
	assert.Equal(t, "ok", m1.Status)
	require.NotNil(t, m1.RemoteChannelId)
	assert.Equal(t, 572001, *m1.RemoteChannelId)

	// Make ch2 immediately due again to verify attempted recovery uses search with group filter and does not re-POST.
	require.NoError(t, model.DB.Model(&model.DispatchMapping{}).
		Where("channel_id = ? AND downstream = ? AND downstream_group = ?", 952, "noahgrape", "vertex").
		Update("next_attempt_at", 0).Error)

	require.NoError(t, runner.deliver(context.Background(), savedCfg, model.DispatchSyncTriggerScheduled))

	require.Len(t, searchCalls, 1, "attempted identity retry must reconcile via search")
	assert.Equal(t, createdNameFor952, searchCalls[0].Get("keyword"))
	assert.Equal(t, "vertex", searchCalls[0].Get("group"))
	assert.Equal(t, 2, postCalls, "recovery must not issue a duplicate POST")

	m2, err := model.GetDispatchMapping(952, "noahgrape", "vertex")
	require.NoError(t, err)
	require.NotNil(t, m2)
	assert.Equal(t, "ok", m2.Status)
	require.NotNil(t, m2.RemoteChannelId)
	assert.Equal(t, 572002, *m2.RemoteChannelId)
}

func TestOpenAINewProbeAllModelsRefreshAndAutoDisable(t *testing.T) {
	setupDispatcherTestDB(t)
	now := time.Now().Unix()

	var mu sync.Mutex
	probedPaths := map[string]int{}
	var seenAuth []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var payload map[string]any
		_ = common.Unmarshal(body, &payload)
		modelName, _ := payload["model"].(string)

		mu.Lock()
		probedPaths[r.URL.Path+":"+modelName]++
		seenAuth = append(seenAuth, r.Header.Get("Authorization"))
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") == "Bearer sk-dead-key" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"Incorrect API key provided"}}`))
			return
		}
		switch modelName {
		case "gpt-4o":
			w.Header().Set("x-ratelimit-limit-tokens", "2000000")
			w.Header().Set("x-ratelimit-limit-requests", "5000")
			_, _ = w.Write([]byte(`{"id":"c1","model":"gpt-4o-2024-08-06"}`))
		case "gpt-5-codex":
			w.Header().Set("x-ratelimit-limit-tokens", "40000000")
			w.Header().Set("x-ratelimit-limit-requests", "10000")
			_, _ = w.Write([]byte(`{"id":"r1","model":"gpt-5-codex"}`))
		case "text-embedding-3-small":
			w.Header().Set("x-ratelimit-limit-tokens", "5000000")
			w.Header().Set("x-ratelimit-limit-requests", "5000")
			_, _ = w.Write([]byte(`{"object":"list","model":"text-embedding-3-small"}`))
		case "gpt-4o-mini":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":{"message":"transient failure"}}`))
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":"ok"}`))
		}
	}))
	defer srv.Close()

	baseURL := srv.URL
	newCh := model.Channel{
		Type:        constant.ChannelTypeOpenAI,
		Status:      common.ChannelStatusEnabled,
		Name:        "openai-new",
		BaseURL:     &baseURL,
		Key:         "sk-primary-key\nsk-secondary-key",
		Models:      "gpt-4o,gpt-5-codex,text-embedding-3-small",
		CreatedTime: now - 30,
	}
	require.NoError(t, model.DB.Create(&newCh).Error)

	// Stale channel due for 24h refresh where gpt-4o-mini transiently returns 500.
	oldProbedAt := now - 23*3600
	staleMeta := fmt.Sprintf(`[{"model":"gpt-4o","tier":1,"tpm":30000,"status":200,"probed_at":%d},{"model":"gpt-4o-mini","tier":2,"tpm":2000000,"status":200,"probed_at":%d}]`, oldProbedAt, oldProbedAt)
	refreshCh := model.Channel{
		Type:        constant.ChannelTypeOpenAI,
		Status:      common.ChannelStatusEnabled,
		Name:        "openai-refresh",
		BaseURL:     &baseURL,
		Key:         "sk-refresh-key",
		Models:      "gpt-4o,gpt-4o-mini",
		CreatedTime: now - 24*3600 - 15,
		OpenAIMeta:  &staleMeta,
	}
	require.NoError(t, model.DB.Create(&refreshCh).Error)

	// Channel whose key is invalid (HTTP 401 on all models) must be auto-disabled.
	autoBan := 1
	deadCh := model.Channel{
		Type:        constant.ChannelTypeOpenAI,
		Status:      common.ChannelStatusEnabled,
		Name:        "openai-dead",
		BaseURL:     &baseURL,
		Key:         "sk-dead-key",
		Models:      "gpt-4o",
		AutoBan:     &autoBan,
		CreatedTime: now - 20,
	}
	require.NoError(t, model.DB.Create(&deadCh).Error)

	oldCodes := operation_setting.AutomaticDisableStatusCodeRanges
	operation_setting.AutomaticDisableStatusCodeRanges = []operation_setting.StatusCodeRange{{Start: 401, End: 401}}
	t.Cleanup(func() { operation_setting.AutomaticDisableStatusCodeRanges = oldCodes })

	runner := NewRunner()
	defer runner.closeClients()
	require.NoError(t, runner.OpenAINewProbe(context.Background(), model.DefaultDispatchConfig()))

	mu.Lock()
	assert.Equal(t, 3, probedPaths["/v1/chat/completions:gpt-4o"])
	assert.Equal(t, 1, probedPaths["/v1/responses:gpt-5-codex"])
	assert.Equal(t, 1, probedPaths["/v1/embeddings:text-embedding-3-small"])
	assert.Equal(t, 1, probedPaths["/v1/chat/completions:gpt-4o-mini"])
	assert.Contains(t, seenAuth, "Bearer sk-primary-key")
	mu.Unlock()

	var savedNew model.Channel
	require.NoError(t, model.DB.First(&savedNew, newCh.Id).Error)
	newEntries, err := model.ParseOpenAIMetaEntries(savedNew.OpenAIMeta)
	require.NoError(t, err)
	require.Len(t, newEntries, 3)
	assert.EqualValues(t, 4, newEntries[0]["tier"])
	assert.EqualValues(t, 2000000, newEntries[0]["tpm"])
	assert.EqualValues(t, 5000, newEntries[0]["rpm"])
	assert.Equal(t, "gpt-4o-2024-08-06", newEntries[0]["version"])
	assert.EqualValues(t, 5, newEntries[1]["tier"])
	assert.EqualValues(t, 3, newEntries[2]["tier"])

	var savedRefresh model.Channel
	require.NoError(t, model.DB.First(&savedRefresh, refreshCh.Id).Error)
	refreshEntries, err := model.ParseOpenAIMetaEntries(savedRefresh.OpenAIMeta)
	require.NoError(t, err)
	require.Len(t, refreshEntries, 2)
	assert.EqualValues(t, 4, refreshEntries[0]["tier"])
	assert.EqualValues(t, 2, refreshEntries[1]["tier"])
	assert.EqualValues(t, 2000000, refreshEntries[1]["tpm"])
	assert.EqualValues(t, 500, refreshEntries[1]["status"])

	var savedDead model.Channel
	require.NoError(t, model.DB.First(&savedDead, deadCh.Id).Error)
	assert.Equal(t, common.ChannelStatusAutoDisabled, savedDead.Status)
	assert.Greater(t, runner.Status().LastOpenAIProbeAt, int64(0))
}

func TestDispatchModelWhitelistConfigPayloadAndAutoRecovery(t *testing.T) {
	t.Run("config validation, persistence, resolution, and case-sensitive exact filtering", func(t *testing.T) {
		setupDispatcherTestDB(t)

		cfg := model.DefaultDispatchConfig()
		cfg.Enabled = true
		cfg.RoutePrefixes = map[string]string{
			"alpha": "alpha",
			"beta":  "beta",
			"gamma": "gamma",
		}
		cfg.ModelWhitelists = map[int][]string{
			constant.ChannelTypeOpenAI:    {" gpt-5 ", "gpt-4o", "gpt-5", ""},
			constant.ChannelTypeAnthropic: {"   "}, // empty global entry = no filtering
		}
		cfg.Downstreams = []model.DispatchDownstreamConfig{
			{
				Name:           "alpha",
				BaseURL:        "http://mock-alpha.local",
				AuthMode:       "token",
				Token:          "t-alpha",
				UserID:         "1",
				SendUserHeader: true,
				Enabled:        true,
				StatisticsMode: "none",
				// No overrides: inherits global per type.
			},
			{
				Name:           "beta",
				BaseURL:        "http://mock-beta.local",
				AuthMode:       "token",
				Token:          "t-beta",
				UserID:         "1",
				SendUserHeader: true,
				Enabled:        true,
				StatisticsMode: "none",
				ModelWhitelists: map[int][]string{
					constant.ChannelTypeOpenAI: {"gpt-4o"}, // overrides global
				},
			},
			{
				Name:           "gamma",
				BaseURL:        "http://mock-gamma.local",
				AuthMode:       "token",
				Token:          "t-gamma",
				UserID:         "1",
				SendUserHeader: true,
				Enabled:        true,
				StatisticsMode: "none",
				ModelWhitelists: map[int][]string{
					constant.ChannelTypeOpenAI: {}, // explicit empty override disables filtering
				},
			},
		}

		saved, err := model.SaveDispatchConfig(cfg, false)
		require.NoError(t, err)
		assert.Equal(t, []string{"gpt-5", "gpt-4o"}, saved.ModelWhitelists[constant.ChannelTypeOpenAI])
		_, hasEmptyGlobalAnthropic := saved.ModelWhitelists[constant.ChannelTypeAnthropic]
		assert.False(t, hasEmptyGlobalAnthropic)

		loaded, err := model.GetDispatchConfig()
		require.NoError(t, err)

		// Exact case-sensitive filtering via global list for alpha.
		alphaRes := loaded.FilterModelsForDownstream("alpha", constant.ChannelTypeOpenAI, "GPT-5,gpt-5,o3,gpt-4o")
		assert.True(t, alphaRes.Applied)
		assert.Equal(t, "global", alphaRes.Source)
		assert.Equal(t, []string{"gpt-5", "gpt-4o"}, alphaRes.AllowedModels)
		assert.Equal(t, []string{"GPT-5", "o3"}, alphaRes.FilteredModels)

		// Downstream custom override for beta.
		betaRes := loaded.FilterModelsForDownstream("beta", constant.ChannelTypeOpenAI, "gpt-5,gpt-4o,o3")
		assert.True(t, betaRes.Applied)
		assert.Equal(t, "downstream", betaRes.Source)
		assert.Equal(t, []string{"gpt-4o"}, betaRes.AllowedModels)
		assert.Equal(t, []string{"gpt-5", "o3"}, betaRes.FilteredModels)

		// Downstream explicit empty override disables filtering for gamma.
		gammaRes := loaded.FilterModelsForDownstream("gamma", constant.ChannelTypeOpenAI, "gpt-5,o3")
		assert.False(t, gammaRes.Applied)
		assert.Equal(t, "downstream", gammaRes.Source)
		assert.Equal(t, []string{"gpt-5", "o3"}, gammaRes.AllowedModels)

		// Unconfigured channel type (Azure) has no filtering.
		azureRes := loaded.FilterModelsForDownstream("alpha", constant.ChannelTypeAzure, "gpt-5,gpt-4o")
		assert.False(t, azureRes.Applied)
		assert.Equal(t, []string{"gpt-5", "gpt-4o"}, azureRes.AllowedModels)

		// Invalid channel type must be rejected.
		badCfg := loaded
		badCfg.ModelWhitelists = map[int][]string{99999: {"gpt-5"}}
		_, err = model.SaveDispatchConfig(badCfg, true)
		assert.ErrorIs(t, err, model.ErrDispatchConfigInvalid)
	})

	t.Run("BuildPayload prunes models, model_mapping, and clears disallowed test_model without mutating master channel", func(t *testing.T) {
		mapping := `{"gpt-5":"gpt-5-2025","secret-model":"secret-upstream"}`
		disallowedTest := "secret-model"
		allowedTest := "gpt-5"
		emptySetting := `{}`
		ch := &model.Channel{
			Type:         constant.ChannelTypeOpenAI,
			Name:         "supplier-openai",
			Key:          "sk-test",
			Models:       "gpt-5,secret-model,GPT-5",
			ModelMapping: &mapping,
			TestModel:    &disallowedTest,
			Setting:      &emptySetting,
		}

		filterRes := model.ModelWhitelistFilterResult{
			Applied:        true,
			Source:         "global",
			ChannelType:    constant.ChannelTypeOpenAI,
			OriginalModels: []string{"gpt-5", "secret-model", "GPT-5"},
			AllowedModels:  []string{"gpt-5"},
			FilteredModels: []string{"secret-model", "GPT-5"},
		}
		payload, err := BuildPayload(ch, "openai", BuildPayloadOptions{
			OverrideName:   "mang-test",
			ModelWhitelist: &filterRes,
		})
		require.NoError(t, err)
		body := payload["channel"].(map[string]any)
		assert.Equal(t, "gpt-5", body["models"])
		assert.Equal(t, `{"gpt-5":"gpt-5-2025"}`, body["model_mapping"])
		assert.Equal(t, "", body["test_model"])
		// Master row remains untouched.
		assert.Equal(t, "gpt-5,secret-model,GPT-5", ch.Models)
		assert.Equal(t, mapping, *ch.ModelMapping)
		assert.Equal(t, "secret-model", *ch.TestModel)

		// Allowed test_model is preserved; mapping cleared when all mapping keys are filtered out.
		onlySecretMapping := `{"secret-model":"secret-upstream"}`
		ch.ModelMapping = &onlySecretMapping
		ch.TestModel = &allowedTest
		payload2, err := BuildPayload(ch, "openai", BuildPayloadOptions{
			OverrideName:   "mang-test-2",
			ModelWhitelist: &filterRes,
		})
		require.NoError(t, err)
		body2 := payload2["channel"].(map[string]any)
		assert.Equal(t, "", body2["model_mapping"])
		assert.Equal(t, "gpt-5", body2["test_model"])
	})

	t.Run("end-to-end delivery filters per downstream, blocks empty results without posting, and auto-recovers", func(t *testing.T) {
		setupDispatcherTestDB(t)
		oldRatios := ratio_setting.GetGroupRatioCopy()
		t.Cleanup(func() {
			raw, _ := common.Marshal(oldRatios)
			_ = ratio_setting.UpdateGroupRatioByJSONString(string(raw))
		})
		rawRatios, err := common.Marshal(map[string]float64{
			"default":      1,
			"alpha-openai": 1,
			"beta-openai":  1,
			"gamma-openai": 1,
		})
		require.NoError(t, err)
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(string(rawRatios)))

		type postedChannel struct {
			Downstream   string
			Group        string
			Models       string
			ModelMapping string
			TestModel    string
		}
		var mu sync.Mutex
		var posts []postedChannel
		nextID := 500
		makeClient := func(dsName string) *DownstreamClient {
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost && r.URL.Path == "/api/channel/" {
					var req struct {
						Channel struct {
							Group        string `json:"group"`
							Models       string `json:"models"`
							ModelMapping string `json:"model_mapping"`
							TestModel    string `json:"test_model"`
						} `json:"channel"`
					}
					require.NoError(t, common.DecodeJson(r.Body, &req))
					mu.Lock()
					nextID++
					id := nextID
					posts = append(posts, postedChannel{
						Downstream:   dsName,
						Group:        req.Channel.Group,
						Models:       req.Channel.Models,
						ModelMapping: req.Channel.ModelMapping,
						TestModel:    req.Channel.TestModel,
					})
					mu.Unlock()
					raw, _ := common.Marshal(map[string]any{"success": true, "data": map[string]any{"id": id}})
					_, _ = w.Write(raw)
					return
				}
				http.NotFound(w, r)
			})
			return &DownstreamClient{
				baseURL:        "http://mock-" + dsName + ".local",
				authMode:       "token",
				token:          "tok",
				userID:         "1",
				sendUserHeader: true,
				httpClient: &http.Client{
					Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
						rec := httptest.NewRecorder()
						handler.ServeHTTP(rec, req)
						resp := rec.Result()
						if resp.Body == nil {
							resp.Body = io.NopCloser(bytes.NewReader(nil))
						}
						return resp, nil
					}),
				},
			}
		}

		cfg := model.DefaultDispatchConfig()
		cfg.Enabled = true
		cfg.RoutePrefixes = map[string]string{
			"alpha": "alpha",
			"beta":  "beta",
			"gamma": "gamma",
		}
		cfg.ModelWhitelists = map[int][]string{
			constant.ChannelTypeOpenAI: {"gpt-5", "gpt-4o"},
		}
		cfg.Downstreams = []model.DispatchDownstreamConfig{
			{Name: "alpha", BaseURL: "http://mock-alpha.local", AuthMode: "token", Token: "t1", UserID: "1", SendUserHeader: true, Enabled: true, StatisticsMode: "none"},
			{
				Name: "beta", BaseURL: "http://mock-beta.local", AuthMode: "token", Token: "t2", UserID: "1", SendUserHeader: true, Enabled: true, StatisticsMode: "none",
				ModelWhitelists: map[int][]string{constant.ChannelTypeOpenAI: {"o3"}},
			},
			{
				Name: "gamma", BaseURL: "http://mock-gamma.local", AuthMode: "token", Token: "t3", UserID: "1", SendUserHeader: true, Enabled: true, StatisticsMode: "none",
				ModelWhitelists: map[int][]string{constant.ChannelTypeOpenAI: {}},
			},
		}
		savedCfg, err := model.SaveDispatchConfig(cfg, false)
		require.NoError(t, err)

		runner := NewRunner()
		defer runner.closeClients()
		runner.openAIProbeFn = stubHealthyOpenAIProbe
		runner.clients["alpha"] = makeClient("alpha")
		runner.clients["beta"] = makeClient("beta")
		runner.clients["gamma"] = makeClient("gamma")
		require.NoError(t, runner.ensureInitialized())

		mapping := `{"gpt-5":"gpt-5-upstream","internal-only":"internal-upstream"}`
		testModel := "internal-only"
		emptySetting := `{}`
		ch := model.Channel{
			Type:         constant.ChannelTypeOpenAI,
			Status:       common.ChannelStatusEnabled,
			Name:         "supplier-ch",
			Key:          "sk-wl-test",
			Models:       "gpt-5,internal-only,GPT-5",
			ModelMapping: &mapping,
			TestModel:    &testModel,
			Group:        "default",
			Setting:      &emptySetting,
		}
		require.NoError(t, model.DB.Create(&ch).Error)

		ctx := context.Background()
		require.NoError(t, runner.Tick(ctx, savedCfg))

		// Route to all three downstreams:
		// - alpha inherits global [gpt-5, gpt-4o] -> receives gpt-5 only
		// - beta overrides to [o3] -> 0 models left -> blocked (no POST)
		// - gamma overrides to [] -> no filter -> receives all original models
		require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", ch.Id).
			Update("group", "alpha-openai,beta-openai,gamma-openai").Error)
		require.NoError(t, runner.Tick(ctx, savedCfg))
		// Second tick while still blocked must not duplicate blocked push logs or POST to beta.
		require.NoError(t, runner.Tick(ctx, savedCfg))

		mu.Lock()
		require.Len(t, posts, 2)
		byDS := make(map[string]postedChannel, len(posts))
		for _, p := range posts {
			byDS[p.Downstream] = p
		}
		mu.Unlock()

		assert.Equal(t, "gpt-5", byDS["alpha"].Models)
		assert.Equal(t, `{"gpt-5":"gpt-5-upstream"}`, byDS["alpha"].ModelMapping)
		assert.Equal(t, "", byDS["alpha"].TestModel)

		assert.Equal(t, "gpt-5,internal-only,GPT-5", byDS["gamma"].Models)
		assert.Equal(t, mapping, byDS["gamma"].ModelMapping)
		assert.Equal(t, "internal-only", byDS["gamma"].TestModel)

		// Master channel keeps original models untouched.
		var refreshedCh model.Channel
		require.NoError(t, model.DB.First(&refreshedCh, ch.Id).Error)
		assert.Equal(t, "gpt-5,internal-only,GPT-5", refreshedCh.Models)
		assert.Contains(t, refreshedCh.DispatchInfo, `"ds":"beta"`)
		assert.Contains(t, refreshedCh.DispatchInfo, `"st":"blocked"`)

		betaMapping, err := model.GetDispatchMapping(ch.Id, "beta", "openai")
		require.NoError(t, err)
		require.NotNil(t, betaMapping)
		assert.Equal(t, "blocked", betaMapping.Status)
		assert.Nil(t, betaMapping.RemoteChannelId)

		blockedLogs, totalBlocked, _, err := model.GetDispatchPushLogs(model.DispatchPushLogFilter{
			ChannelId:  ch.Id,
			Downstream: "beta",
			Event:      model.DispatchPushEventBlocked,
		}, 0, 10)
		require.NoError(t, err)
		assert.Equal(t, int64(1), totalBlocked)
		require.Len(t, blockedLogs, 1)
		assert.Equal(t, model.DispatchPushStatusSkipped, blockedLogs[0].Status)
		assert.Contains(t, blockedLogs[0].Details, `"model_whitelist"`)

		alphaLogs, _, _, err := model.GetDispatchPushLogs(model.DispatchPushLogFilter{
			ChannelId:  ch.Id,
			Downstream: "alpha",
			Event:      model.DispatchPushEventCreated,
		}, 0, 10)
		require.NoError(t, err)
		require.Len(t, alphaLogs, 1)
		assert.Contains(t, alphaLogs[0].Details, `"filtered_models":["internal-only","GPT-5"]`)

		// Auto-recovery: adding gpt-5 to beta's whitelist unblocks and delivers on the next tick.
		savedCfg.Downstreams[1].ModelWhitelists[constant.ChannelTypeOpenAI] = []string{"o3", "gpt-5"}
		updatedCfg, err := model.SaveDispatchConfig(savedCfg, true)
		require.NoError(t, err)
		require.NoError(t, runner.Tick(ctx, updatedCfg))

		mu.Lock()
		require.Len(t, posts, 3)
		betaPost := posts[2]
		mu.Unlock()
		assert.Equal(t, "beta", betaPost.Downstream)
		assert.Equal(t, "gpt-5", betaPost.Models)

		betaMappingAfter, err := model.GetDispatchMapping(ch.Id, "beta", "openai")
		require.NoError(t, err)
		require.NotNil(t, betaMappingAfter)
		assert.Equal(t, "ok", betaMappingAfter.Status)
		assert.NotNil(t, betaMappingAfter.RemoteChannelId)
	})
}

func stubHealthyOpenAIProbe(_ context.Context, _ string, _ string, _ string, _ string, _ model.OpenAITierTable, _ time.Duration) OpenAIProbeResult {
	status := http.StatusOK
	return OpenAIProbeResult{Status: &status}
}

func TestOpenAIPrePushLunaProbe(t *testing.T) {
	setupDispatcherTestDB(t)
	now := time.Now().Unix()

	oldRatios := ratio_setting.GetGroupRatioCopy()
	t.Cleanup(func() {
		raw, _ := common.Marshal(oldRatios)
		_ = ratio_setting.UpdateGroupRatioByJSONString(string(raw))
	})
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"man-openai":1,"noah-openai":1,"noah-vertex":1}`))

	oldCodes := operation_setting.AutomaticDisableStatusCodeRanges
	oldKeywords := operation_setting.AutomaticDisableKeywords
	operation_setting.AutomaticDisableStatusCodeRanges = []operation_setting.StatusCodeRange{{Start: 401, End: 401}}
	operation_setting.AutomaticDisableKeywords = []string{
		"your access was terminated due to violation of our policies",
		"you have no credits remaining",
	}
	t.Cleanup(func() {
		operation_setting.AutomaticDisableStatusCodeRanges = oldCodes
		operation_setting.AutomaticDisableKeywords = oldKeywords
	})

	var probeMu sync.Mutex
	probeCountByAuth := map[string]int{}
	probedModelsByAuth := map[string][]string{}
	transientRecovered := false

	openaiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var payload map[string]any
		_ = common.Unmarshal(body, &payload)
		modelName, _ := payload["model"].(string)
		auth := r.Header.Get("Authorization")

		probeMu.Lock()
		probeCountByAuth[auth]++
		probedModelsByAuth[auth] = append(probedModelsByAuth[auth], modelName)
		recovered := transientRecovered
		probeMu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		switch auth {
		case "Bearer sk-live-noluna", "Bearer sk-mapped", "Bearer sk-fresh-meta":
			w.Header().Set("x-ratelimit-limit-tokens", "2000000")
			w.Header().Set("x-ratelimit-limit-requests", "5000")
			_, _ = w.Write([]byte(`{"id":"chatcmpl-ok","model":"` + modelName + `"}`))
		case "Bearer sk-dead-401":
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"code":"invalid_api_key","message":"The OpenAI account associated with this API key sk-dead-401 has been deactivated."}}`))
		case "Bearer sk-dead-429":
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"code":"access_terminated","message":"Your access was terminated due to violation of our policies."}}`))
		case "Bearer sk-transient":
			if !recovered {
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"error":{"message":"upstream temporarily unavailable"}}`))
				return
			}
			w.Header().Set("x-ratelimit-limit-tokens", "2000000")
			_, _ = w.Write([]byte(`{"id":"chatcmpl-recovered","model":"gpt-6-luna"}`))
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":"ok"}`))
		}
	}))
	defer openaiSrv.Close()

	var postMu sync.Mutex
	postedKeys := map[string][]string{}
	nextRemoteID := 70000
	makeDownstreamClient := func(dsName string) *DownstreamClient {
		return &DownstreamClient{
			baseURL:        "http://mock-" + dsName + ".local",
			authMode:       "token",
			token:          "tok",
			userID:         "1",
			sendUserHeader: true,
			httpClient: &http.Client{
				Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					rec := httptest.NewRecorder()
					if req.Method == http.MethodPost && req.URL.Path == "/api/channel/" {
						raw, _ := io.ReadAll(req.Body)
						var body map[string]any
						_ = common.Unmarshal(raw, &body)
						chObj, _ := body["channel"].(map[string]any)
						key, _ := chObj["key"].(string)
						postMu.Lock()
						nextRemoteID++
						rid := nextRemoteID
						postedKeys[dsName] = append(postedKeys[dsName], key)
						postMu.Unlock()
						_, _ = rec.WriteString(fmt.Sprintf(`{"success":true,"data":{"id":%d}}`, rid))
					} else {
						rec.WriteHeader(http.StatusNotFound)
					}
					return rec.Result(), nil
				}),
			},
		}
	}

	cfg := model.DefaultDispatchConfig()
	cfg.Enabled = true
	cfg.RetryBaseDelaySeconds = 1
	cfg.RetryMaxDelaySeconds = 60
	cfg.RoutePrefixes = map[string]string{"man": "man", "noah": "noah"}
	cfg.Downstreams = []model.DispatchDownstreamConfig{
		{Name: "man", BaseURL: "http://mock-man.local", AuthMode: "token", Token: "t1", UserID: "1", SendUserHeader: true, Enabled: true, StatisticsMode: "none"},
		{Name: "noah", BaseURL: "http://mock-noah.local", AuthMode: "token", Token: "t2", UserID: "1", SendUserHeader: true, Enabled: true, StatisticsMode: "none"},
	}
	savedCfg, err := model.SaveDispatchConfig(cfg, false)
	require.NoError(t, err)

	runner := NewRunner()
	defer runner.closeClients()
	runner.clients["man"] = makeDownstreamClient("man")
	runner.clients["noah"] = makeDownstreamClient("noah")
	require.NoError(t, runner.ensureInitialized())

	baseURL := openaiSrv.URL
	autoBan := 1
	existingOtherMeta := fmt.Sprintf(`[{"model":"gpt-5.4","probed_at":%d,"status":200,"tpm":1000000,"tier":3}]`, now-600)
	freshMeta := fmt.Sprintf(`[{"model":"gpt-6-luna","probed_at":%d,"status":200,"tpm":2000000}]`, now-5)
	mappingJSON := `{"gpt-6-luna":"gpt-6-luna-custom"}`

	// 1. Live OpenAI channel WITHOUT gpt-6-luna in Models -> force-probed once for both legs, preserves existing openai_meta.
	liveNoLuna := model.Channel{
		Type:        constant.ChannelTypeOpenAI,
		Status:      common.ChannelStatusEnabled,
		Name:        "oai-live-noluna",
		BaseURL:     &baseURL,
		Key:         "sk-live-noluna",
		Models:      "gpt-5.4,gpt-image-2",
		Group:       "default",
		AutoBan:     &autoBan,
		OpenAIMeta:  &existingOtherMeta,
		CreatedTime: now - 600,
	}
	// 2. Dead key (HTTP 401) routed to both man and noah -> blocked before POST, auto-disabled, second leg skips without re-probing.
	dead401 := model.Channel{
		Type:        constant.ChannelTypeOpenAI,
		Status:      common.ChannelStatusEnabled,
		Name:        "oai-dead-401",
		BaseURL:     &baseURL,
		Key:         "sk-dead-401",
		Models:      "gpt-6-luna",
		Group:       "default",
		AutoBan:     &autoBan,
		CreatedTime: now - 600,
	}
	// 3. Dead key (HTTP 429 access_terminated keyword) -> blocked before POST and auto-disabled.
	dead429 := model.Channel{
		Type:        constant.ChannelTypeOpenAI,
		Status:      common.ChannelStatusEnabled,
		Name:        "oai-dead-429",
		BaseURL:     &baseURL,
		Key:         "sk-dead-429",
		Models:      "gpt-6-luna",
		Group:       "default",
		AutoBan:     &autoBan,
		CreatedTime: now - 600,
	}
	// 4. Transient 503 -> retries without disabling master channel, delivers after recovery.
	transientCh := model.Channel{
		Type:        constant.ChannelTypeOpenAI,
		Status:      common.ChannelStatusEnabled,
		Name:        "oai-transient",
		BaseURL:     &baseURL,
		Key:         "sk-transient",
		Models:      "gpt-6-luna",
		Group:       "default",
		AutoBan:     &autoBan,
		CreatedTime: now - 600,
	}
	// 5. Fresh openai_meta (<30s, status 200) -> skips live probe and delivers directly.
	freshMetaCh := model.Channel{
		Type:        constant.ChannelTypeOpenAI,
		Status:      common.ChannelStatusEnabled,
		Name:        "oai-fresh-meta",
		BaseURL:     &baseURL,
		Key:         "sk-fresh-meta",
		Models:      "gpt-6-luna",
		Group:       "default",
		OpenAIMeta:  &freshMeta,
		CreatedTime: now - 10,
	}
	// 6. ModelMapping for gpt-6-luna -> probes mapped upstream model name.
	mappedCh := model.Channel{
		Type:         constant.ChannelTypeOpenAI,
		Status:       common.ChannelStatusEnabled,
		Name:         "oai-mapped",
		BaseURL:      &baseURL,
		Key:          "sk-mapped",
		Models:       "gpt-5.4",
		ModelMapping: &mappingJSON,
		Group:        "default",
		CreatedTime:  now - 600,
	}
	// 7. Non-OpenAI channel (Vertex AI) -> never triggers OpenAI pre-push probe.
	vertexCh := model.Channel{
		Type:        constant.ChannelTypeVertexAi,
		Status:      common.ChannelStatusEnabled,
		Name:        "vertex-ch",
		Key:         `{"type":"service_account"}`,
		Models:      "gemini-4-neon",
		Group:       "default",
		CreatedTime: now - 600,
	}

	for _, ch := range []*model.Channel{&liveNoLuna, &dead401, &dead429, &transientCh, &freshMetaCh, &mappedCh, &vertexCh} {
		require.NoError(t, model.DB.Create(ch).Error)
	}

	ctx := context.Background()
	require.NoError(t, runner.Tick(ctx, savedCfg))

	require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", liveNoLuna.Id).Update("group", "default,man-openai,noah-openai").Error)
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", dead401.Id).Update("group", "default,man-openai,noah-openai").Error)
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", dead429.Id).Update("group", "default,man-openai").Error)
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", transientCh.Id).Update("group", "default,man-openai").Error)
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", freshMetaCh.Id).Update("group", "default,man-openai").Error)
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", mappedCh.Id).Update("group", "default,man-openai").Error)
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", vertexCh.Id).Update("group", "default,noah-vertex").Error)

	require.NoError(t, runner.Tick(ctx, savedCfg))

	probeMu.Lock()
	// liveNoLuna was routed to both man and noah, but probed only ONCE thanks to the 30s cache, forcing gpt-6-luna.
	assert.Equal(t, 1, probeCountByAuth["Bearer sk-live-noluna"])
	assert.Equal(t, []string{"gpt-6-luna"}, probedModelsByAuth["Bearer sk-live-noluna"])
	// dead401 was routed to both man and noah, probed once -> auto-disabled -> second leg skipped without re-probing.
	assert.Equal(t, 1, probeCountByAuth["Bearer sk-dead-401"])
	assert.Equal(t, 1, probeCountByAuth["Bearer sk-dead-429"])
	assert.Equal(t, 1, probeCountByAuth["Bearer sk-transient"])
	// freshMetaCh already had a <30s 200 OK gpt-6-luna entry -> skipped live probe.
	assert.Equal(t, 0, probeCountByAuth["Bearer sk-fresh-meta"])
	// mappedCh probed the mapped upstream model name.
	assert.Equal(t, []string{"gpt-6-luna-custom"}, probedModelsByAuth["Bearer sk-mapped"])
	probeMu.Unlock()

	postMu.Lock()
	assert.ElementsMatch(t, []string{"sk-live-noluna", "sk-fresh-meta", "sk-mapped"}, postedKeys["man"])
	assert.ElementsMatch(t, []string{"sk-live-noluna", `{"type":"service_account"}`}, postedKeys["noah"])
	postMu.Unlock()

	// Verify liveNoLuna preserved existing gpt-5.4 entry and upserted gpt-6-luna entry in openai_meta.
	var savedLive model.Channel
	require.NoError(t, model.DB.First(&savedLive, liveNoLuna.Id).Error)
	liveEntries, err := model.ParseOpenAIMetaEntries(savedLive.OpenAIMeta)
	require.NoError(t, err)
	require.Len(t, liveEntries, 2)
	entryModels := []string{liveEntries[0]["model"].(string), liveEntries[1]["model"].(string)}
	assert.ElementsMatch(t, []string{"gpt-5.4", "gpt-6-luna"}, entryModels)

	// Verify dead401 and dead429 were auto-disabled and their keys redacted in push logs.
	var savedDead401, savedDead429 model.Channel
	require.NoError(t, model.DB.First(&savedDead401, dead401.Id).Error)
	require.NoError(t, model.DB.First(&savedDead429, dead429.Id).Error)
	assert.Equal(t, common.ChannelStatusAutoDisabled, savedDead401.Status)
	assert.Equal(t, common.ChannelStatusAutoDisabled, savedDead429.Status)
	if savedDead401.OpenAIMeta != nil {
		assert.NotContains(t, *savedDead401.OpenAIMeta, "sk-dead-401")
	}

	deadLogs, _, _, err := model.GetDispatchPushLogs(model.DispatchPushLogFilter{ChannelId: dead401.Id}, 0, 10)
	require.NoError(t, err)
	require.Len(t, deadLogs, 2)
	for _, lg := range deadLogs {
		assert.Equal(t, model.DispatchPushStatusFailed, lg.Status)
		assert.NotContains(t, lg.ErrorMessage, "sk-dead-401")
		assert.NotContains(t, string(lg.Details), "sk-dead-401")
	}

	// Verify transientCh stayed enabled, marked retry (not exhausted), and succeeds on next tick after recovery.
	var savedTransient model.Channel
	require.NoError(t, model.DB.First(&savedTransient, transientCh.Id).Error)
	assert.Equal(t, common.ChannelStatusEnabled, savedTransient.Status)
	transMapping, err := model.GetDispatchMapping(transientCh.Id, "man", "openai")
	require.NoError(t, err)
	require.NotNil(t, transMapping)
	assert.Equal(t, "failed", transMapping.Status)
	assert.False(t, transMapping.Exhausted)
	assert.Greater(t, transMapping.NextAttemptAt, int64(0))

	probeMu.Lock()
	transientRecovered = true
	probeMu.Unlock()
	require.NoError(t, model.DB.Model(&model.DispatchMapping{}).
		Where("id = ?", transMapping.Id).Update("next_attempt_at", 0).Error)
	require.NoError(t, runner.Tick(ctx, savedCfg))

	transMappingAfter, err := model.GetDispatchMapping(transientCh.Id, "man", "openai")
	require.NoError(t, err)
	require.NotNil(t, transMappingAfter)
	assert.Equal(t, "ok", transMappingAfter.Status)
	require.NotNil(t, transMappingAfter.RemoteChannelId)
}

func TestBuildPayloadDownstreamRPMLimitAdaptation(t *testing.T) {
	t.Run("ResolveDownstreamRPMFormat identifies noah, brivio, man, and others", func(t *testing.T) {
		cases := []struct {
			name    string
			baseURL string
			want    DownstreamRPMFormat
		}{
			{"noahgrape", "https://noahgrape.com", DownstreamRPMFormatNoah},
			{"noah", "https://custom.example.com", DownstreamRPMFormatNoah},
			{"alias-noah", "https://api.noahgrape.com", DownstreamRPMFormatNoah},
			{"shangliu", "https://shangliu.brivio.one", DownstreamRPMFormatBrivio},
			{"brivio", "https://custom.example.com", DownstreamRPMFormatBrivio},
			{"alias-brivio", "https://other.brivio.one", DownstreamRPMFormatBrivio},
			{"man", "https://mangoglow.org", DownstreamRPMFormatMan},
			{"alias-man", "https://api.mangoglow.org", DownstreamRPMFormatMan},
			{"ft", "https://fitoken.top", DownstreamRPMFormatNone},
			{"mi", "http://8.219.132.111/foo", DownstreamRPMFormatNone},
		}
		for _, tc := range cases {
			assert.Equal(t, tc.want, ResolveDownstreamRPMFormat(tc.name, tc.baseURL), "%s / %s", tc.name, tc.baseURL)
		}
	})

	baseChannel := func(otherSettings string) *model.Channel {
		setting := `{"proxy":"socks5://u:p@1.2.3.4:1080"}`
		return &model.Channel{
			Type:          constant.ChannelTypeOpenAI,
			Key:           "sk-rpm-test",
			Name:          "rpm-ch",
			Models:        "gpt-4o",
			Setting:       &setting,
			OtherSettings: otherSettings,
		}
	}

	t.Run("positive rpm_limit maps to each downstream dialect", func(t *testing.T) {
		chOnlyRPM := baseChannel(`{"rpm_limit":120}`)
		chWithExtra := baseChannel(`{"azure_responses_version":"2025-04-01-preview","rpm_limit":240}`)

		// Noah: top-level channel.rpm_limit, stripped from settings.
		noahOnly, err := BuildPayload(chOnlyRPM, "openai", BuildPayloadOptions{RPMFormat: DownstreamRPMFormatNoah})
		require.NoError(t, err)
		noahCh := noahOnly["channel"].(map[string]any)
		assert.Equal(t, 120, noahCh["rpm_limit"])
		assert.NotContains(t, noahCh, "rpm")
		assert.NotContains(t, noahCh, "settings")

		noahExtra, err := BuildPayload(chWithExtra, "openai", BuildPayloadOptions{RPMFormat: DownstreamRPMFormatNoah})
		require.NoError(t, err)
		noahExtraCh := noahExtra["channel"].(map[string]any)
		assert.Equal(t, 240, noahExtraCh["rpm_limit"])
		var noahSettings map[string]any
		require.NoError(t, common.UnmarshalJsonStr(noahExtraCh["settings"].(string), &noahSettings))
		assert.Equal(t, "2025-04-01-preview", noahSettings["azure_responses_version"])
		assert.NotContains(t, noahSettings, "rpm_limit")

		// Brivio (shangliu): settings JSON {"rpm_limit": N}, no top-level rpm/rpm_limit.
		brivioOnly, err := BuildPayload(chOnlyRPM, "openai", BuildPayloadOptions{RPMFormat: DownstreamRPMFormatBrivio})
		require.NoError(t, err)
		brivioCh := brivioOnly["channel"].(map[string]any)
		assert.NotContains(t, brivioCh, "rpm_limit")
		assert.NotContains(t, brivioCh, "rpm")
		var brivioSettings map[string]any
		require.NoError(t, common.UnmarshalJsonStr(brivioCh["settings"].(string), &brivioSettings))
		assert.EqualValues(t, 120, brivioSettings["rpm_limit"])

		brivioExtra, err := BuildPayload(chWithExtra, "openai", BuildPayloadOptions{RPMFormat: DownstreamRPMFormatBrivio})
		require.NoError(t, err)
		var brivioExtraSettings map[string]any
		require.NoError(t, common.UnmarshalJsonStr(brivioExtra["channel"].(map[string]any)["settings"].(string), &brivioExtraSettings))
		assert.Equal(t, "2025-04-01-preview", brivioExtraSettings["azure_responses_version"])
		assert.EqualValues(t, 240, brivioExtraSettings["rpm_limit"])

		// Man: top-level channel.rpm, stripped from settings.
		manOnly, err := BuildPayload(chOnlyRPM, "openai", BuildPayloadOptions{
			SupplierSecurityGateway: true,
			RPMFormat:               DownstreamRPMFormatMan,
		})
		require.NoError(t, err)
		manCh := manOnly["channel"].(map[string]any)
		assert.Equal(t, 120, manCh["rpm"])
		assert.NotContains(t, manCh, "rpm_limit")
		assert.NotContains(t, manCh, "settings")

		// Unadapted downstream: strips rpm_limit from settings and sends no top-level RPM field.
		otherOnly, err := BuildPayload(chOnlyRPM, "openai", BuildPayloadOptions{RPMFormat: DownstreamRPMFormatNone})
		require.NoError(t, err)
		otherCh := otherOnly["channel"].(map[string]any)
		assert.NotContains(t, otherCh, "rpm")
		assert.NotContains(t, otherCh, "rpm_limit")
		assert.NotContains(t, otherCh, "settings")
	})

	t.Run("zero or unset rpm_limit omits RPM fields everywhere", func(t *testing.T) {
		for _, rawSettings := range []string{"", `{"rpm_limit":0}`} {
			ch := baseChannel(rawSettings)
			for _, format := range []DownstreamRPMFormat{
				DownstreamRPMFormatNoah,
				DownstreamRPMFormatBrivio,
				DownstreamRPMFormatMan,
				DownstreamRPMFormatNone,
			} {
				payload, err := BuildPayload(ch, "openai", BuildPayloadOptions{RPMFormat: format})
				require.NoError(t, err)
				chMap := payload["channel"].(map[string]any)
				assert.NotContains(t, chMap, "rpm")
				assert.NotContains(t, chMap, "rpm_limit")
				if settingsRaw, ok := chMap["settings"].(string); ok {
					var obj map[string]any
					require.NoError(t, common.UnmarshalJsonStr(settingsRaw, &obj))
					assert.NotContains(t, obj, "rpm_limit")
				}
			}
		}
	})
}

func TestParseSupplierUsage(t *testing.T) {
	int64Ptr := func(v int64) *int64 { return &v }
	const snap int64 = 1798182026117

	tests := []struct {
		name      string
		data      map[string]any
		wantQuota *int64
		wantFinal bool
		wantSnap  *int64
	}{
		{
			name: "ready with from_ms 0 and null pending_count",
			data: map[string]any{
				"created_time": float64(1798100000),
				"channel_display_quota": map[string]any{
					"status":          "ready",
					"from_ms":         float64(0),
					"snapshot_at_ms":  float64(snap),
					"confirmed_quota": "50510128",
					"pending_count":   nil,
				},
			},
			wantQuota: int64Ptr(50510128),
			wantFinal: true,
			wantSnap:  int64Ptr(snap),
		},
		{
			name: "ready with legacy from_ms 1 and zero pending_count",
			data: map[string]any{
				"created_time": float64(1798100000),
				"channel_display_quota": map[string]any{
					"status":          "ready",
					"from_ms":         float64(1),
					"snapshot_at_ms":  float64(snap),
					"confirmed_quota": "313230",
					"pending_count":   float64(0),
				},
			},
			wantQuota: int64Ptr(313230),
			wantFinal: true,
			wantSnap:  int64Ptr(snap),
		},
		{
			name: "ready with positive pending_count is not final",
			data: map[string]any{
				"created_time": float64(1798100000),
				"channel_display_quota": map[string]any{
					"status":          "ready",
					"from_ms":         float64(0),
					"snapshot_at_ms":  float64(snap),
					"confirmed_quota": "100",
					"pending_count":   float64(2),
				},
			},
			wantQuota: int64Ptr(100),
			wantFinal: false,
			wantSnap:  int64Ptr(snap),
		},
		{
			name: "unavailable status returns nil quota",
			data: map[string]any{
				"created_time": float64(1798100000),
				"channel_display_quota": map[string]any{
					"status":          "unavailable",
					"from_ms":         float64(0),
					"snapshot_at_ms":  float64(snap),
					"confirmed_quota": nil,
					"pending_count":   nil,
				},
			},
			wantQuota: nil,
			wantFinal: false,
			wantSnap:  nil,
		},
		{
			name: "negative from_ms or zero snapshot rejected",
			data: map[string]any{
				"created_time": float64(1798100000),
				"channel_display_quota": map[string]any{
					"status":          "ready",
					"from_ms":         float64(-1),
					"snapshot_at_ms":  float64(snap),
					"confirmed_quota": "100",
					"pending_count":   nil,
				},
			},
			wantQuota: nil,
			wantFinal: false,
			wantSnap:  nil,
		},
		{
			name: "zero snapshot rejected",
			data: map[string]any{
				"created_time": float64(1798100000),
				"channel_display_quota": map[string]any{
					"status":          "ready",
					"from_ms":         float64(0),
					"snapshot_at_ms":  float64(0),
					"confirmed_quota": "100",
					"pending_count":   nil,
				},
			},
			wantQuota: nil,
			wantFinal: false,
			wantSnap:  nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotQuota, gotFinal, gotSnap := parseSupplierUsage(tc.data)
			assert.Equal(t, tc.wantQuota, gotQuota)
			assert.Equal(t, tc.wantFinal, gotFinal)
			assert.Equal(t, tc.wantSnap, gotSnap)
		})
	}
}

func TestSecurityHardeningDispatchConfigProbeSSRFAndRedaction(t *testing.T) {
	setupDispatcherTestDB(t)

	t.Run("SaveDispatchConfig refuses token preservation when destination changes", func(t *testing.T) {
		cfg := model.DefaultDispatchConfig()
		cfg.RoutePrefixes = map[string]string{"sa-": "site-a"}
		cfg.Downstreams = []model.DispatchDownstreamConfig{
			{
				Name:     "site-a",
				BaseURL:  "https://downstream.example.com",
				AuthMode: "token",
				Token:    "super-secret-downstream-token",
			},
		}
		saved, err := model.SaveDispatchConfig(cfg, false)
		require.NoError(t, err)

		// Unchanged base_url/proxy/auth_mode preserves stored token.
		sameDest := model.RedactDispatchConfig(saved)
		sameDest.Enabled = true
		updated, err := model.SaveDispatchConfig(sameDest, true)
		require.NoError(t, err)
		assert.Equal(t, "super-secret-downstream-token", updated.Downstreams[0].Token)

		// Changing base_url, proxy, or auth_mode without re-entering token is rejected.
		for _, mutate := range []func(*model.DispatchDownstreamConfig){
			func(ds *model.DispatchDownstreamConfig) { ds.BaseURL = "https://attacker.example.com" },
			func(ds *model.DispatchDownstreamConfig) { ds.Proxy = "http://proxy.attacker.example.com:8080" },
			func(ds *model.DispatchDownstreamConfig) { ds.AuthMode = "cookie" },
		} {
			attempt := model.RedactDispatchConfig(updated)
			mutate(&attempt.Downstreams[0])
			_, err := model.SaveDispatchConfig(attempt, true)
			assert.ErrorIs(t, err, model.ErrDispatchConfigInvalid)
		}
	})

	t.Run("ProbeAzure and ProbeOpenAI block redirects and enforce dial-time SSRF on non-root context", func(t *testing.T) {
		internalHit := false
		internalSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			internalHit = true
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"model":"internal-secret"}`))
		}))
		defer internalSrv.Close()

		redirectSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, internalSrv.URL+"/secret", http.StatusFound)
		}))
		defer redirectSrv.Close()

		azRes := ProbeAzure(context.Background(), redirectSrv.URL, "az-key", "gpt-5", "2024-10-21", model.AzureTierTable{}, 5*time.Second)
		require.NotNil(t, azRes.Status)
		assert.Equal(t, http.StatusFound, *azRes.Status)
		assert.False(t, internalHit, "ProbeAzure must not follow HTTP redirects")

		oaiRes := ProbeOpenAI(context.Background(), redirectSrv.URL, "sk-key", "", "gpt-4o", model.OpenAITierTable{}, 5*time.Second)
		require.NotNil(t, oaiRes.Status)
		assert.Equal(t, http.StatusFound, *oaiRes.Status)
		assert.False(t, internalHit, "ProbeOpenAI must not follow HTTP redirects")

		ssrfCtx := service.WithEnforceSSRFOnDial(context.Background())
		blockedAz := ProbeAzure(ssrfCtx, internalSrv.URL, "az-key", "gpt-5", "2024-10-21", model.AzureTierTable{}, 5*time.Second)
		assert.Nil(t, blockedAz.Status)
		assert.NotEmpty(t, blockedAz.Error)

		blockedOAI := ProbeOpenAI(ssrfCtx, internalSrv.URL, "sk-key", "", "gpt-4o", model.OpenAITierTable{}, 5*time.Second)
		assert.Nil(t, blockedOAI.Status)
		assert.NotEmpty(t, blockedOAI.Error)
		assert.False(t, internalHit, "dial-time SSRF guard must block private loopback targets")
	})

	t.Run("dispatcher sanitization redacts settings JSON, api-key, inline creds, and proxy secrets", func(t *testing.T) {
		sanitized := sanitizeDownstreamValue(map[string]any{
			"api-key":  "azure-secret-key",
			"settings": `{"plugin_config":{"api_key":"nested-plugin-secret"},"rpm_limit":60}`,
			"error":    "dial proxy http://pxuser:pxpass@proxy.example.com:8080 failed with Authorization: Bearer sk-inline-secret-12345",
		}, "", 0)
		encoded, err := common.Marshal(sanitized)
		require.NoError(t, err)
		text := string(encoded)
		assert.NotContains(t, text, "azure-secret-key")
		assert.NotContains(t, text, "nested-plugin-secret")
		assert.NotContains(t, text, "pxuser:pxpass")
		assert.NotContains(t, text, "sk-inline-secret-12345")

		probeErr := redactOpenAIProbeError(
			"proxyconnect tcp: http://user:topsecret@1.2.3.4:8080 refused for Bearer sk-probe-123456",
			"sk-probe-123456",
			"https://api.example.com",
			"http://user:topsecret@1.2.3.4:8080",
		)
		assert.NotContains(t, probeErr, "topsecret")
		assert.NotContains(t, probeErr, "sk-probe-123456")
	})
}
