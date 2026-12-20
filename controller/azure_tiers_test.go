package controller

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestAzureTierStorage(t *testing.T) {
	engines := map[string]gorm.Dialector{"sqlite": sqlite.Open(":memory:")}
	if dsn := os.Getenv("TEST_AZURE_TIERS_MYSQL_DSN"); dsn != "" {
		engines["mysql"] = mysql.Open(dsn)
	}
	if dsn := os.Getenv("TEST_AZURE_TIERS_POSTGRES_DSN"); dsn != "" {
		engines["postgres"] = postgres.Open(dsn)
	}
	for name, dialect := range engines {
		t.Run(name, func(t *testing.T) {
			db, err := gorm.Open(dialect, &gorm.Config{})
			require.NoError(t, err)
			oldDB := model.DB
			model.DB = db
			sqlDB, err := db.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(1)
			t.Cleanup(func() { model.DB = oldDB; _ = sqlDB.Close() })
			require.NoError(t, db.AutoMigrate(&model.Option{}))
			require.NoError(t, db.Where(&model.Option{Key: model.DispatchAzureTiersOption}).Delete(&model.Option{}).Error)
			initial, err := model.GetAzureTierTable()
			require.NoError(t, err)
			require.Empty(t, initial.Revision)
			found62, found63 := false, false
			for _, row := range initial.Rows {
				switch row.Model {
				case "gpt-6.2-astra":
					found62 = true
					assert.Equal(t, []int64{250000, 1000000, 2500000, 7000000, 10000000, 15000000}, row.TPM)
				case "gpt-6.3-astra":
					found63 = true
					assert.Equal(t, []int64{250000, 1000000, 2500000, 7000000, 10000000, 15000000}, row.TPM)
				}
			}
			require.True(t, found62)
			require.True(t, found63)
			edited := model.AzureTierTable{Rows: []model.AzureTierRow{{Model: " New-Model ", TPM: []int64{100, 200, 0, 400, 400, 600}}}}
			saved, err := model.SaveAzureTierTable(edited)
			require.NoError(t, err)
			require.NotEmpty(t, saved.Revision)
			assert.Equal(t, "new-model", saved.Rows[0].Model)
			// Repeated schema startup on an existing options table preserves saved values.
			for range 2 {
				require.NoError(t, db.AutoMigrate(&model.Option{}))
				got, err := model.GetAzureTierTable()
				require.NoError(t, err)
				assert.Equal(t, saved, got)
			}
			_, err = model.SaveAzureTierTable(initial)
			require.ErrorIs(t, err, model.ErrAzureTiersConflict)
			for _, rows := range [][]model.AzureTierRow{
				{{Model: "bad", TPM: []int64{200, 100, 0, 0, 0, 0}}},
				{{Model: "bad", TPM: []int64{0, 0, 0, 0, 0, 0}}},
				{{Model: "bad", TPM: []int64{1, 2}}},
				{{Model: "bad", TPM: []int64{-1, 2, 3, 4, 5, 6}}},
				{{Model: "bad", TPM: []int64{1, 2, 3, 4, 5, 1000000000001}}},
				{{Model: "same", TPM: []int64{1, 2, 3, 4, 5, 6}}, {Model: "SAME", TPM: []int64{1, 2, 3, 4, 5, 6}}},
			} {
				_, err := model.SaveAzureTierTable(model.AzureTierTable{Revision: saved.Revision, Rows: rows})
				require.ErrorIs(t, err, model.ErrAzureTiersInvalid)
			}
			deleted, err := model.SaveAzureTierTable(model.AzureTierTable{Revision: saved.Revision, Rows: []model.AzureTierRow{}})
			require.NoError(t, err)
			require.Empty(t, deleted.Rows)
			got, err := model.GetAzureTierTable()
			require.NoError(t, err)
			require.Empty(t, got.Rows)
			_, err = model.SaveAzureTierTable(saved)
			require.ErrorIs(t, err, model.ErrAzureTiersConflict)
		})
	}
}

func TestAzureTierRootAccessAndValidation(t *testing.T) {
	user, token := setupAccessTokenAudit(t)
	router := gin.New()
	router.GET("/api/azure-tiers/", middleware.RootAuth(), middleware.DisableCache(), GetAzureTierTable)
	router.PUT("/api/azure-tiers/", middleware.RootAuth(), middleware.DisableCache(), UpdateAzureTierTable)
	router.PUT("/api/option/", middleware.RootAuth(), UpdateOption)
	for _, role := range []int{common.RoleCommonUser, common.RoleAdminUser, common.RoleRootUser} {
		require.NoError(t, model.DB.Model(user).Update("role", role).Error)
		for _, method := range []string{http.MethodGet, http.MethodPut} {
			r := accessTokenRequest(router, method, "/api/azure-tiers/", token, "", `{"revision":"","rows":[]}`)
			if role == common.RoleRootUser {
				assert.Equal(t, http.StatusOK, r.Code)
				assert.Contains(t, r.Header().Get("Cache-Control"), "no-store")
			} else {
				assert.Equal(t, http.StatusForbidden, r.Code)
			}
		}
	}
	readOnly, _ := createScopedAccessToken(t, user.Id, -1, "option:read")
	assert.Equal(t, http.StatusOK, accessTokenRequest(router, http.MethodGet, "/api/azure-tiers/", readOnly, "", "").Code)
	assert.Equal(t, http.StatusForbidden, accessTokenRequest(router, http.MethodPut, "/api/azure-tiers/", readOnly, "", `{}`).Code)
	assert.Equal(t, http.StatusUnauthorized, accessTokenRequest(router, http.MethodGet, "/api/azure-tiers/", "", "", "").Code)
	assert.Equal(t, http.StatusBadRequest, accessTokenRequest(router, http.MethodPut, "/api/option/", token, "", `{"key":"DispatchAzureTierTable","value":"{}"}`).Code)
	assert.Equal(t, http.StatusBadRequest, accessTokenRequest(router, http.MethodPut, "/api/azure-tiers/", token, "", `{"rows":[{"model":"x","tpm":[0,0,0,0,0,0]}]}`).Code)
	assert.Equal(t, http.StatusConflict, accessTokenRequest(router, http.MethodPut, "/api/azure-tiers/", token, "", `{"revision":"stale","rows":[]}`).Code)
}

func TestAzureManualMetadataDatabaseMatrix(t *testing.T) {
	engines := map[string]gorm.Dialector{"sqlite": sqlite.Open(":memory:")}
	if dsn := os.Getenv("TEST_AZURE_TIERS_MYSQL_DSN"); dsn != "" {
		engines["mysql"] = mysql.Open(dsn)
	}
	if dsn := os.Getenv("TEST_AZURE_TIERS_POSTGRES_DSN"); dsn != "" {
		engines["postgres"] = postgres.Open(dsn)
	}
	for name, dialect := range engines {
		t.Run(name, func(t *testing.T) {
			db, err := gorm.Open(dialect, &gorm.Config{})
			require.NoError(t, err)
			old := model.DB
			model.DB = db
			sqlDB, err := db.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(1)
			t.Cleanup(func() { model.DB = old; _ = sqlDB.Close() })
			require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.Option{}))
			require.NoError(t, db.Where(&model.Option{Key: model.DispatchAzureTiersOption}).Delete(&model.Option{}).Error)
			table, err := model.GetAzureTierTable()
			require.NoError(t, err)
			table.Rows = []model.AzureTierRow{{Model: "custom", TPM: []int64{100, 200, 0, 400, 400, 600}}}
			_, err = model.SaveAzureTierTable(table)
			require.NoError(t, err)
			legacy := `{"model":"other","tier":5,"tpm":500,"probed_at":10}`
			ch := model.Channel{Type: 3, Name: "manual-tier-test", Key: "test-only", Models: "custom,other", AzureMeta: &legacy}
			require.NoError(t, db.Create(&ch).Error)
			t.Cleanup(func() { db.Delete(&ch) })
			h := map[string]string{"x-ratelimit-limit-tokens": "400", "x-ratelimit-limit-requests": "25", "x-ms-region": "East US 2"}
			require.NoError(t, model.RecordAzureTestMetadata(&ch, "custom", h, 100))
			var got model.Channel
			require.NoError(t, db.First(&got, ch.Id).Error)
			var entries []map[string]any
			entries = nil
			require.NoError(t, common.UnmarshalJsonStr(*got.AzureMeta, &entries))
			require.Len(t, entries, 2)
			assert.EqualValues(t, 5, entries[0]["tier"])
			assert.EqualValues(t, 4, entries[1]["tier"])
			assert.Equal(t, "eastus2", entries[1]["region"])
			assert.EqualValues(t, 25, entries[1]["rpm"])
			original := *got.AzureMeta
			for _, invalid := range []string{"", "invalid", "0", "-1", "99999999999999999999999"} {
				require.NoError(t, model.RecordAzureTestMetadata(&ch, "custom", map[string]string{"x-ratelimit-limit-tokens": invalid}, 200))
				require.NoError(t, db.First(&got, ch.Id).Error)
				assert.Equal(t, original, *got.AzureMeta)
			}
			h["x-ratelimit-limit-tokens"] = "600"
			require.NoError(t, model.RecordAzureTestMetadata(&ch, "custom", h, 99))
			require.NoError(t, db.First(&got, ch.Id).Error)
			assert.Equal(t, original, *got.AzureMeta)
			h["azureai-fe-offer-type"] = " PTUM "
			require.NoError(t, model.RecordAzureTestMetadata(&ch, "custom", h, 101))
			require.NoError(t, db.First(&got, ch.Id).Error)
			entries = nil
			require.NoError(t, common.UnmarshalJsonStr(*got.AzureMeta, &entries))
			require.Len(t, entries, 2)
			assert.NotContains(t, entries[1], "tier")
			assert.Equal(t, "ptum", entries[1]["offer"])
			delete(h, "azureai-fe-offer-type")
			require.NoError(t, model.RecordAzureTestMetadata(&ch, "unknown", h, 102))
			require.NoError(t, db.First(&got, ch.Id).Error)
			entries = nil
			require.NoError(t, common.UnmarshalJsonStr(*got.AzureMeta, &entries))
			require.Len(t, entries, 3)
			assert.NotContains(t, entries[2], "tier")
			mapping := `{"alias":"custom"}`
			ch.ModelMapping = &mapping
			require.NoError(t, model.RecordAzureTestMetadata(&ch, "alias", h, 103))
			require.NoError(t, db.First(&got, ch.Id).Error)
			entries = nil
			require.NoError(t, common.UnmarshalJsonStr(*got.AzureMeta, &entries))
			require.Len(t, entries, 4)
			assert.EqualValues(t, 6, entries[3]["tier"])
			// A fresh channel starts with NULL metadata. Consecutive model tests merge.
			empty := model.Channel{Type: 3, Name: "fresh-manual-tier", Key: "test-only"}
			require.NoError(t, db.Create(&empty).Error)
			t.Cleanup(func() { db.Delete(&empty) })
			require.NoError(t, model.RecordAzureTestMetadata(&empty, "custom", h, 104))
			require.NoError(t, model.RecordAzureTestMetadata(&empty, "other", h, 105))
			var fresh model.Channel
			require.NoError(t, db.First(&fresh, empty.Id).Error)
			entries = nil
			require.NoError(t, common.UnmarshalJsonStr(*fresh.AzureMeta, &entries))
			require.Len(t, entries, 2)
		})
	}
}

func TestAzureMetadataOnlyChangesOnSuccessfulManualTest(t *testing.T) {
	initModelListColumnNames(t)
	require.NoError(t, i18n.Init())
	oldRatios := ratio_setting.ModelRatio2JSONString()
	oldGroups := ratio_setting.GroupRatio2JSONString()
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"gpt-6.1-sol":1}`))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1}`))
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(oldRatios))
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(oldGroups))
	})
	setupTaskPluginBindChannelTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Option{}))
	service.InitHttpClient()
	user := model.User{Id: 9881, Username: "azure-manual-test", Group: "default", Status: 1, Quota: 10000000}
	require.NoError(t, model.DB.Create(&user).Error)
	var calls atomic.Int32
	var mode atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if mode.Load() != 2 {
			w.Header().Set("x-ratelimit-limit-tokens", "2500000")
			w.Header().Set("x-ms-region", "East US 2")
		}
		if mode.Load() == 1 {
			w.WriteHeader(500)
			fmt.Fprint(w, `{"error":{"message":"test failure"}}`)
			return
		}
		fmt.Fprint(w, `{"id":"test","object":"chat.completion","model":"gpt-6.1-sol","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
	}))
	defer upstream.Close()
	oldMeta := `[{"model":"gpt-6.1-sol","tier":1,"tpm":250000,"probed_at":1}]`
	channel := model.Channel{Type: 3, Name: "manual-only", BaseURL: &upstream.URL, Key: "test-only", Models: "gpt-6.1-sol", Group: "default", Status: 1, AzureMeta: &oldMeta}
	require.NoError(t, model.DB.Create(&channel).Error)
	// Automatic health checks use the same upstream response but must not save Tier.
	result := testChannel(context.Background(), &channel, user.Id, "gpt-6.1-sol", string(constant.EndpointTypeOpenAI), false)
	require.NoError(t, result.localErr)
	require.Nil(t, result.newAPIError)
	var saved model.Channel
	require.NoError(t, model.DB.First(&saved, channel.Id).Error)
	require.Equal(t, oldMeta, *saved.AzureMeta)
	for _, state := range []int32{0, 1, 2} {
		mode.Store(state)
		before := calls.Load()
		rec := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(rec)
		ctx.Set("id", user.Id)
		ctx.Set("role", common.RoleRootUser)
		ctx.Params = gin.Params{{Key: "id", Value: fmt.Sprint(channel.Id)}}
		ctx.Request = httptest.NewRequest("GET", fmt.Sprintf("/api/channel/test/%d?model=gpt-6.1-sol&endpoint_type=openai", channel.Id), nil)
		TestChannel(ctx)
		assert.Equal(t, before+1, calls.Load(), rec.Body.String())
		if state == 1 {
			assert.Contains(t, rec.Body.String(), `"success":false`)
		} else {
			require.Contains(t, rec.Body.String(), `"success":true`)
		}
		require.NoError(t, model.DB.First(&saved, channel.Id).Error)
		if state == 0 {
			var entries []map[string]any
			require.NoError(t, common.UnmarshalJsonStr(*saved.AzureMeta, &entries))
			require.Len(t, entries, 1)
			assert.EqualValues(t, 3, entries[0]["tier"])
			oldMeta = *saved.AzureMeta
		} else {
			assert.Equal(t, oldMeta, *saved.AzureMeta)
		}
	}
	// Response-time updates are asynchronous; drain them before fixture restoration.
	require.Eventually(t, func() bool { var c model.Channel; return model.DB.First(&c, channel.Id).Error == nil && c.TestTime > 0 }, time.Second, 10*time.Millisecond)
}

func TestOpenAITierStorageAndChannelMigration(t *testing.T) {
	engines := map[string]gorm.Dialector{"sqlite": sqlite.Open(":memory:")}
	if dsn := os.Getenv("TEST_OPENAI_TIERS_MYSQL_DSN"); dsn != "" {
		engines["mysql"] = mysql.Open(dsn)
	}
	if dsn := os.Getenv("TEST_OPENAI_TIERS_POSTGRES_DSN"); dsn != "" {
		engines["postgres"] = postgres.Open(dsn)
	}
	for name, dialect := range engines {
		t.Run(name, func(t *testing.T) {
			db, err := gorm.Open(dialect, &gorm.Config{})
			require.NoError(t, err)
			oldDB := model.DB
			model.DB = db
			sqlDB, err := db.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(1)
			t.Cleanup(func() { model.DB = oldDB; _ = sqlDB.Close() })

			// Verify upgrading a pre-existing channels table without openai_meta preserves existing rows.
			_ = db.Migrator().DropTable(&model.Channel{})
			type legacyChannel struct {
				Id        int     `gorm:"primaryKey"`
				Type      int     `gorm:"default:0"`
				Name      string  `gorm:"index"`
				Key       string  `gorm:"type:text"`
				Models    string  `gorm:"type:text"`
				Group     string  `gorm:"type:varchar(64);default:'default'"`
				Status    int     `gorm:"default:1"`
				AzureMeta *string `gorm:"type:text"`
			}
			require.NoError(t, db.Table("channels").AutoMigrate(&legacyChannel{}))
			legacyAzure := `[{"model":"gpt-5","tier":2,"tpm":1000000,"probed_at":50}]`
			require.NoError(t, db.Table("channels").Create(&legacyChannel{
				Type: constant.ChannelTypeAzure, Name: "pre-upgrade-azure", Key: "sk-old", Models: "gpt-5", Group: "default", Status: common.ChannelStatusEnabled, AzureMeta: &legacyAzure,
			}).Error)

			// Upgrade migration + repeated AutoMigrate idempotency for Option & Channel.
			require.NoError(t, db.AutoMigrate(&model.Option{}, &model.Channel{}))
			require.True(t, db.Migrator().HasColumn(&model.Channel{}, "openai_meta"))
			var upgraded model.Channel
			require.NoError(t, db.Where("name = ?", "pre-upgrade-azure").First(&upgraded).Error)
			require.NotNil(t, upgraded.AzureMeta)
			assert.Equal(t, legacyAzure, *upgraded.AzureMeta)
			assert.Nil(t, upgraded.OpenAIMeta)
			require.NoError(t, db.Where(&model.Option{Key: model.DispatchOpenAITiersOption}).Delete(&model.Option{}).Error)

			initial, err := model.GetOpenAITierTable()
			require.NoError(t, err)
			require.Empty(t, initial.Revision)
			require.NotEmpty(t, initial.Rows)
			foundGPT4o := false
			for _, row := range initial.Rows {
				if row.Model == "gpt-4o" {
					foundGPT4o = true
					assert.Equal(t, []int64{30000, 450000, 800000, 2000000, 30000000}, row.TPM)
				}
			}
			require.True(t, foundGPT4o)

			edited := model.OpenAITierTable{Rows: []model.OpenAITierRow{{Model: " Custom-OpenAI ", TPM: []int64{30000, 450000, 0, 2000000, 30000000}}}}
			saved, err := model.SaveOpenAITierTable(edited)
			require.NoError(t, err)
			require.NotEmpty(t, saved.Revision)
			assert.Equal(t, "custom-openai", saved.Rows[0].Model)

			ch := model.Channel{Type: constant.ChannelTypeOpenAI, Name: "openai-migration-test", Key: "sk-test", Models: "custom-openai", Group: "default", Status: common.ChannelStatusEnabled}
			require.NoError(t, db.Create(&ch).Error)
			require.NoError(t, model.RecordOpenAITestMetadata(&ch, "custom-openai", map[string]string{
				"x-ratelimit-limit-tokens":   "2000000",
				"x-ratelimit-limit-requests": "5000",
			}, 100))

			// Repeat AutoMigrate twice to verify idempotency and data preservation.
			for range 2 {
				require.NoError(t, db.AutoMigrate(&model.Option{}, &model.Channel{}))
				gotTable, err := model.GetOpenAITierTable()
				require.NoError(t, err)
				assert.Equal(t, saved, gotTable)

				var stored model.Channel
				require.NoError(t, db.First(&stored, ch.Id).Error)
				entries, err := model.ParseOpenAIMetaEntries(stored.OpenAIMeta)
				require.NoError(t, err)
				require.Len(t, entries, 1)
				assert.EqualValues(t, 4, entries[0]["tier"])
				assert.EqualValues(t, 2000000, entries[0]["tpm"])
				assert.EqualValues(t, 5000, entries[0]["rpm"])
			}

			_, err = model.SaveOpenAITierTable(initial)
			require.ErrorIs(t, err, model.ErrOpenAITiersConflict)
			for _, rows := range [][]model.OpenAITierRow{
				{{Model: "bad", TPM: []int64{200, 100, 0, 0, 0}}},
				{{Model: "bad", TPM: []int64{0, 0, 0, 0, 0}}},
				{{Model: "bad", TPM: []int64{1, 2, 3, 4, 5, 6}}},
				{{Model: "bad", TPM: []int64{-1, 2, 3, 4, 5}}},
				{{Model: "same", TPM: []int64{1, 2, 3, 4, 5}}, {Model: "SAME", TPM: []int64{1, 2, 3, 4, 5}}},
			} {
				_, err := model.SaveOpenAITierTable(model.OpenAITierTable{Revision: saved.Revision, Rows: rows})
				require.ErrorIs(t, err, model.ErrOpenAITiersInvalid)
			}
		})
	}
}

func TestOpenAITierRootAccessFilterAndAnalytics(t *testing.T) {
	user, token := setupAccessTokenAudit(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}))
	router := gin.New()
	router.GET("/api/openai-tiers/", middleware.RootAuth(), middleware.DisableCache(), GetOpenAITierTable)
	router.PUT("/api/openai-tiers/", middleware.RootAuth(), middleware.DisableCache(), UpdateOpenAITierTable)
	router.PUT("/api/option/", middleware.RootAuth(), UpdateOption)
	router.GET("/api/channel/search", middleware.AdminAuth(), SearchChannels)
	router.GET("/api/data/overview", middleware.AdminAuth(), GetHubOverview)
	router.GET("/api/data/supply-analytics", middleware.AdminAuth(), GetHubSupplyAnalytics)

	for _, role := range []int{common.RoleCommonUser, common.RoleAdminUser, common.RoleRootUser} {
		require.NoError(t, model.DB.Model(user).Update("role", role).Error)
		for _, method := range []string{http.MethodGet, http.MethodPut} {
			r := accessTokenRequest(router, method, "/api/openai-tiers/", token, "", `{"revision":"","rows":[]}`)
			if role == common.RoleRootUser {
				assert.Equal(t, http.StatusOK, r.Code)
				assert.Contains(t, r.Header().Get("Cache-Control"), "no-store")
			} else {
				assert.Equal(t, http.StatusForbidden, r.Code)
			}
		}
	}
	// Raw /api/option/ writes must be rejected for DispatchOpenAITiersOption.
	rawOpt := accessTokenRequest(router, http.MethodPut, "/api/option/", token, "", fmt.Sprintf(`{"key":%q,"value":"{}"}`, model.DispatchOpenAITiersOption))
	assert.Equal(t, http.StatusBadRequest, rawOpt.Code)

	now := time.Now().Unix()
	t1Meta := `[{"model":"gpt-4o","tier":1,"tpm":30000,"rpm":500,"probed_at":100}]`
	t4Meta := `[{"model":"gpt-4o","tier":4,"tpm":2000000,"rpm":5000,"probed_at":100},{"model":"gpt-4o-mini","tier":5,"tpm":150000000,"probed_at":100}]`
	ch1 := model.Channel{Type: constant.ChannelTypeOpenAI, Name: "oai-t1", Key: "sk-1", Models: "gpt-4o", Group: "prod", Status: common.ChannelStatusEnabled, CreatedTime: now - 60, OpenAIMeta: &t1Meta, CreatorId: user.Id}
	ch2 := model.Channel{Type: constant.ChannelTypeOpenAI, Name: "oai-t4-t5", Key: "sk-2", Models: "gpt-4o,gpt-4o-mini", Group: "prod", Status: common.ChannelStatusEnabled, CreatedTime: now - 30, OpenAIMeta: &t4Meta, CreatorId: user.Id}
	ch3 := model.Channel{Type: constant.ChannelTypeOpenAI, Name: "oai-unprobed", Key: "sk-3", Models: "gpt-4o", Group: "default", Status: common.ChannelStatusEnabled, CreatedTime: now - 10, CreatorId: user.Id}
	require.NoError(t, model.DB.Create(&ch1).Error)
	require.NoError(t, model.DB.Create(&ch2).Error)
	require.NoError(t, model.DB.Create(&ch3).Error)

	// Search by openai_tier=5 matches ch2 (any probed tier matches).
	assert.True(t, channelMatchesOpenAIQuota(&ch2, []string{"5"}))
	assert.True(t, channelMatchesOpenAIQuota(&ch2, []string{"4"}))
	assert.False(t, channelMatchesOpenAIQuota(&ch1, []string{"5"}))
	assert.False(t, channelMatchesOpenAIQuota(&ch3, []string{"1"}))

	// Invalid openai_tier value is rejected by SearchChannels.
	badRec := accessTokenRequest(router, http.MethodGet, "/api/channel/search?openai_tier=6", token, "", "")
	assert.Contains(t, badRec.Body.String(), `"success":false`)

	// Overview reports OpenAI total and probed counts.
	ovRec := accessTokenRequest(router, http.MethodGet, "/api/data/overview", token, "", "")
	require.Equal(t, http.StatusOK, ovRec.Code)
	var ovBody struct {
		Success bool `json:"success"`
		Data    struct {
			Channels hubOverviewChannels `json:"channels"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(ovRec.Body.Bytes(), &ovBody))
	assert.Equal(t, 3, ovBody.Data.Channels.OpenAITotal)
	assert.Equal(t, 2, ovBody.Data.Channels.OpenAIProbed)

	// Supply analytics reports OpenAI probed count and tier buckets (T4, T1, unprobed).
	supRec := accessTokenRequest(router, http.MethodGet, "/api/data/supply-analytics?days=7", token, "", "")
	require.Equal(t, http.StatusOK, supRec.Code)
	var supBody struct {
		Success bool                      `json:"success"`
		Data    hubSupplyAnalyticsPayload `json:"data"`
	}
	require.NoError(t, common.Unmarshal(supRec.Body.Bytes(), &supBody))
	assert.Equal(t, 3, supBody.Data.Summary.OpenAITotal)
	assert.Equal(t, 2, supBody.Data.Summary.OpenAIProbed)
	tiers := make(map[string]int, len(supBody.Data.OpenAITiers))
	for _, stat := range supBody.Data.OpenAITiers {
		tiers[stat.Tier] = stat.Total
	}
	assert.Equal(t, map[string]int{"T4": 1, "T1": 1, "unprobed": 1}, tiers)
}
