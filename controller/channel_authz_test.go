package controller

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestChannelHasSensitiveChanges(t *testing.T) {
	baseURL := "https://api.example.com"
	headerOverride := `{"Authorization":"Bearer {api_key}"}`
	origin := &model.Channel{
		Type:           1,
		Key:            "old-key",
		BaseURL:        &baseURL,
		HeaderOverride: &headerOverride,
		Models:         "gpt-4o",
		Group:          "default",
	}

	t.Run("non-sensitive routing fields", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		updated.Models = "gpt-4o,gpt-4o-mini"
		updated.Group = "vip"

		assert.False(t, channelHasSensitiveChanges(&updated, origin, map[string]any{
			"models": updated.Models,
			"group":  updated.Group,
		}))
	})

	t.Run("key change", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		updated.Key = "new-key"

		assert.True(t, channelHasSensitiveChanges(&updated, origin, map[string]any{"key": updated.Key}))
	})

	t.Run("base url change", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		newBaseURL := "https://leak.example.com"
		updated.BaseURL = &newBaseURL

		assert.True(t, channelHasSensitiveChanges(&updated, origin, map[string]any{"base_url": newBaseURL}))
	})

	t.Run("header override change", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		newHeaderOverride := `{"X-Key":"{api_key}"}`
		updated.HeaderOverride = &newHeaderOverride

		assert.True(t, channelHasSensitiveChanges(&updated, origin, map[string]any{"header_override": newHeaderOverride}))
	})

	t.Run("omitted sensitive fields do not use zero values", func(t *testing.T) {
		updated := PatchChannel{}
		updated.Id = origin.Id
		updated.Priority = origin.Priority

		assert.False(t, channelHasSensitiveChanges(&updated, origin, map[string]any{"priority": 10}))
	})

	t.Run("unknown field fails closed", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}

		assert.True(t, channelHasSensitiveChanges(&updated, origin, map[string]any{"future_secret_field": "x"}))
	})

	t.Run("status is operational", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		updated.Status = common.ChannelStatusManuallyDisabled

		assert.False(t, channelHasSensitiveChanges(&updated, origin, map[string]any{"status": updated.Status}))
	})

	t.Run("read-only fields are ignored by sensitivity check", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		updated.Balance = 99
		updated.UsedQuota = 100
		updated.ResponseTime = 200

		assert.False(t, channelHasSensitiveChanges(&updated, origin, map[string]any{
			"balance":       updated.Balance,
			"used_quota":    updated.UsedQuota,
			"response_time": updated.ResponseTime,
		}))
	})
}

func TestUpdateChannelPreservesReadOnlyFieldsRegardlessOfJSONSpelling(t *testing.T) {
	setupTaskPluginBindChannelTest(t)
	require.NoError(t, authz.SetUserPermissions(2, authz.PermissionsMap{authz.ResourceChannel: {authz.ActionSensitiveWrite: true}}))
	for _, role := range []int{common.RoleAdminUser, common.RoleRootUser} {
		for _, spelling := range []string{"lowercase", "uppercase", "mixed duplicate"} {
			t.Run(fmt.Sprintf("%d/%s", role, spelling), func(t *testing.T) {
				channel := model.Channel{
					Type: 1, Name: "before", Key: "private-test-key", CreatorId: 2,
					CreatedTime: 11, TestTime: 22, ResponseTime: 33, Balance: 44.5,
					BalanceUpdatedTime: 55, UsedQuota: 66, Models: "gpt-4o", Group: "default",
					DispatchInfo: `[{"ds":"saved","st":"ok","rid":7}]`, AzureMeta: common.GetPointer(`{"region":"saved"}`),
				}
				require.NoError(t, model.DB.Create(&channel).Error)
				fields := map[string]any{
					"creator_id": 999, "created_time": 901, "test_time": 902, "response_time": 903,
					"balance": 904.5, "balance_updated_time": 905, "used_quota": 906,
					"dispatch_info": "forged-dispatch", "azure_meta": "forged-azure", "creator_username": "forged-owner",
					"balance_detail": map[string]any{"error": "forged-detail"}, "key_duplicate": true, "key_duplicate_ids": []int{999},
				}
				if spelling == "uppercase" {
					upper := make(map[string]any, len(fields))
					for name, value := range fields {
						upper[strings.ToUpper(name)] = value
					}
					fields = upper
				}
				rawFields, err := common.Marshal(fields)
				require.NoError(t, err)
				body := fmt.Sprintf(`{"id":%d,"name":"after","models":"gpt-4o,gpt-4.1",%s`, channel.Id, rawFields[1:])
				if spelling == "mixed duplicate" {
					body = strings.TrimSuffix(body, "}") + `,"CREATOR_ID":1000,"Dispatch_Info":"forged-again","BALANCE":1000}`
				}
				response := putUpdateChannel(t, 2, role, body)
				require.Contains(t, response.Body.String(), `"success":true`)
				stored, err := model.GetChannelById(channel.Id, true)
				require.NoError(t, err)
				assert.Equal(t, channel.CreatorId, stored.CreatorId)
				assert.Equal(t, channel.CreatedTime, stored.CreatedTime)
				assert.Equal(t, channel.TestTime, stored.TestTime)
				assert.Equal(t, channel.ResponseTime, stored.ResponseTime)
				assert.Equal(t, channel.Balance, stored.Balance)
				assert.Equal(t, channel.BalanceUpdatedTime, stored.BalanceUpdatedTime)
				assert.Equal(t, channel.UsedQuota, stored.UsedQuota)
				assert.Equal(t, channel.DispatchInfo, stored.DispatchInfo)
				assert.Equal(t, channel.AzureMeta, stored.AzureMeta)
				assert.Equal(t, channel.Key, stored.Key)
				assert.Equal(t, "after", stored.Name)
				assert.Equal(t, "gpt-4o,gpt-4.1", stored.Models)
				assert.NotContains(t, response.Body.String(), "forged-")
			})
		}
	}
}

func TestUpdateChannelRejectsStatusField(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, fields := range []string{`"status":2`, `"STATUS":2`, `"Status":null`, `"status":0,"STATUS":2`} {
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Request = httptest.NewRequest(http.MethodPut, "/api/channel/", bytes.NewBufferString(`{"id":1,`+fields+`}`))
		ctx.Request.Header.Set("Content-Type", "application/json")
		UpdateChannel(ctx)
		require.Equal(t, http.StatusOK, recorder.Code)
		var response struct {
			Success bool   `json:"success"`
			Message string `json:"message"`
		}
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
		assert.False(t, response.Success)
		assert.Equal(t, "Invalid parameters", response.Message)
	}
}

func TestChannelStatusValidation(t *testing.T) {
	assert.True(t, isManageableChannelStatus(common.ChannelStatusEnabled))
	assert.True(t, isManageableChannelStatus(common.ChannelStatusManuallyDisabled))
	assert.False(t, isManageableChannelStatus(common.ChannelStatusAutoDisabled))
	assert.False(t, isManageableChannelStatus(0))
}

// TestChannelFieldsAreClassified guards the fail-closed sensitivity check: every
// JSON field of PatchChannel (including the embedded model.Channel) must be listed
// in channelSensitiveFields, channelNonSensitiveFields, or
// channelOperationalFields. A newly added field that is left unclassified will
// fail this test, forcing a conscious permission decision instead of silently
// defaulting either way.
func TestChannelFieldsAreClassified(t *testing.T) {
	classified := func(name string) bool {
		if _, ok := channelSensitiveFields[name]; ok {
			return true
		}
		if _, ok := channelNonSensitiveFields[name]; ok {
			return true
		}
		if _, ok := channelOperationalFields[name]; ok {
			return true
		}
		_, ok := channelReadOnlyFields[name]
		return ok
	}

	var collect func(rt reflect.Type) []string
	collect = func(rt reflect.Type) []string {
		var names []string
		for i := 0; i < rt.NumField(); i++ {
			field := rt.Field(i)
			if field.Anonymous && field.Type.Kind() == reflect.Struct {
				names = append(names, collect(field.Type)...)
				continue
			}
			name := strings.Split(field.Tag.Get("json"), ",")[0]
			if name == "" || name == "-" {
				continue
			}
			names = append(names, name)
		}
		return names
	}

	for _, name := range collect(reflect.TypeFor[PatchChannel]()) {
		assert.Truef(t, classified(name),
			"channel field %q is not classified; add it to channelSensitiveFields, channelNonSensitiveFields, channelOperationalFields, or channelReadOnlyFields in channel_authz.go", name)
	}
}

func TestNonRootAdminOnlyActsOnOwnChannels(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Log{}, &model.AuditLog{}))
	others := &model.Channel{Name: "others", Key: "k1", CreatorId: 3}
	own := &model.Channel{Name: "own", Key: "k2", CreatorId: 2}
	require.NoError(t, db.Create(others).Error)
	require.NoError(t, db.Create(own).Error)

	deleteBatch := func(userID, role int, ids ...int) string {
		body, err := common.Marshal(ChannelBatch{Ids: ids})
		require.NoError(t, err)
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Set("id", userID)
		ctx.Set("role", role)
		ctx.Request = httptest.NewRequest(http.MethodPost, "/api/channel/batch", bytes.NewReader(body))
		ctx.Request.Header.Set("Content-Type", "application/json")
		DeleteChannelBatch(ctx)
		return recorder.Body.String()
	}

	assert.Contains(t, deleteBatch(2, common.RoleAdminUser, own.Id, others.Id), "Channel does not exist", "one foreign id rejects the whole batch")
	var remaining int64
	require.NoError(t, db.Model(&model.Channel{}).Count(&remaining).Error)
	assert.Equal(t, int64(2), remaining)

	assert.Contains(t, deleteBatch(2, common.RoleAdminUser, own.Id), `"success":true`)
	assert.Contains(t, deleteBatch(1, common.RoleRootUser, others.Id), `"success":true`, "root acts on every channel")
}

func TestChannelKeyRootOnlyAndOwnerReadIsolation(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Log{}, &model.AuditLog{}))
	channel := &model.Channel{Name: "private-channel", Key: "private-key", CreatorId: 2}
	require.NoError(t, db.Create(channel).Error)
	for _, role := range []int{common.RoleCommonUser, common.RoleAdminUser, common.RoleRootUser} {
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Set("id", 2)
		ctx.Set("role", role)
		ctx.Params = gin.Params{{Key: "id", Value: fmt.Sprint(channel.Id)}}
		ctx.Request = httptest.NewRequest(http.MethodPost, "/api/channel/key", nil)
		GetChannelKey(ctx)
		if role == common.RoleRootUser {
			assert.Contains(t, recorder.Body.String(), "private-key")
		} else {
			assert.NotContains(t, recorder.Body.String(), "private-key")
			assert.Contains(t, recorder.Body.String(), `"success":false`)
		}
	}
	for _, id := range []int{2, 3} {
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Set("id", id)
		ctx.Set("role", common.RoleAdminUser)
		ctx.Params = gin.Params{{Key: "id", Value: fmt.Sprint(channel.Id)}}
		ctx.Request = httptest.NewRequest(http.MethodGet, "/api/channel/1", nil)
		GetChannel(ctx)
		assert.NotContains(t, recorder.Body.String(), "private-key")
		if id == 3 {
			assert.NotContains(t, recorder.Body.String(), "private-channel")
		}
	}
}

func TestChannelDispatchNamesVisibleOnlyToRoot(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	dispatchInfo := `[{"ds":"noahgrape","g":"azure","st":"ok","rid":305366,"name":"mang-private-name","usd":12.5,"err":"mang-private-name failed","rsn":"mang-private-name disabled","t":123,"old":1,"off":1,"future_name":"mang-private-name"}]`
	tag := "dispatch-privacy"
	channel := model.Channel{Name: "own-dispatch", Key: "private-key", CreatorId: 2, DispatchInfo: dispatchInfo, Tag: &tag}
	foreign := model.Channel{Name: "foreign-dispatch", Key: "foreign-key", CreatorId: 3, DispatchInfo: dispatchInfo, Tag: &tag}
	channel.OtherInfo = `{"balance_detail":{"amount":42.75,"currency":"USD","error":"credential-fragment","keys":{"0":{"error":"mang-private-name credential-fragment"}}},"status_time":123}`
	require.NoError(t, db.Create(&channel).Error)
	require.NoError(t, db.Create(&foreign).Error)
	for _, role := range []int{common.RoleCommonUser, common.RoleAdminUser, common.RoleRootUser} {
		for _, route := range []struct {
			path    string
			handler gin.HandlerFunc
		}{
			{"/api/channel/", GetAllChannels},
			{"/api/channel/?tag_mode=true", GetAllChannels},
			{"/api/channel/search?keyword=dispatch", SearchChannels},
			{"/api/channel/search?keyword=dispatch&tag_mode=true", SearchChannels},
			{"/api/channel/1", GetChannel},
		} {
			t.Run(fmt.Sprintf("role_%d_%s", role, route.path), func(t *testing.T) {
				recorder := httptest.NewRecorder()
				ctx, _ := gin.CreateTestContext(recorder)
				ctx.Set("id", 2)
				ctx.Set("role", role)
				ctx.Params = gin.Params{{Key: "id", Value: fmt.Sprint(channel.Id)}}
				ctx.Request = httptest.NewRequest(http.MethodGet, route.path, nil)
				route.handler(ctx)
				body := recorder.Body.String()
				require.Contains(t, body, `"success":true`)
				assert.NotContains(t, body, "private-key")
				assert.Contains(t, body, "noahgrape")
				assert.Contains(t, body, "305366")
				assert.Contains(t, body, "12.5")
				assert.Contains(t, body, "42.75")
				if role < common.RoleRootUser {
					assert.NotContains(t, body, "credential-fragment")
					assert.Contains(t, body, "Failed to query balance")
					assert.NotContains(t, body, "mang-private-name")
					assert.NotContains(t, body, "future_name")
					assert.NotContains(t, body, "foreign-dispatch")
				} else {
					assert.Contains(t, body, "mang-private-name")
					assert.Contains(t, body, "credential-fragment")
				}
			})
		}
	}
	var saved model.Channel
	require.NoError(t, db.First(&saved, channel.Id).Error)
	assert.Equal(t, dispatchInfo, saved.DispatchInfo, "response redaction must not change stored worker data")
	assert.Equal(t, channel.OtherInfo, saved.OtherInfo, "response redaction must not change stored balance diagnostics")
	require.NoError(t, db.AutoMigrate(&model.Log{}, &model.AuditLog{}))
	updated := putUpdateChannel(t, 2, common.RoleAdminUser, fmt.Sprintf(`{"id":%d,"name":"own-dispatch-edited"}`, channel.Id))
	require.Contains(t, updated.Body.String(), `"success":true`)
	assert.NotContains(t, updated.Body.String(), "mang-private-name")
	assert.NotContains(t, updated.Body.String(), "credential-fragment")
	require.NoError(t, db.First(&saved, channel.Id).Error)
	assert.Equal(t, dispatchInfo, saved.DispatchInfo, "editing must preserve worker data")
	assert.Equal(t, channel.OtherInfo, saved.OtherInfo, "editing must preserve balance diagnostics")
}

func TestChannelBalanceDiagnosticsRedactedWithoutDispatchInfo(t *testing.T) {
	for _, role := range []int{common.RoleAdminUser, common.RoleRootUser} {
		t.Run(fmt.Sprint(role), func(t *testing.T) {
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Set("role", role)
			channel := model.Channel{OtherInfo: `{"balance_detail":{"amount":42.75,"currency":"USD","error":"credential-fragment","keys":{"0":{"amount":42.75,"currency":"USD"},"1":{"error":"mang-private-name","keys":{"0":{"error":"credential-fragment"}}}}},"status_time":123}`}
			originalInfo := channel.OtherInfo
			channel.BalanceDetail = channel.GetBalanceDetail()
			originalDetail := channel.BalanceDetail
			redactChannelDispatchInfo(ctx, &channel)
			body, err := common.Marshal(channel)
			require.NoError(t, err)
			if role < common.RoleRootUser {
				assert.NotContains(t, string(body), "credential-fragment")
				assert.NotContains(t, string(body), "mang-private-name")
				assert.Equal(t, "Failed to query balance", channel.BalanceDetail.Error)
				assert.Equal(t, "Failed to query balance", channel.BalanceDetail.Keys["1"].Keys["0"].Error)
				assert.Equal(t, "Failed to query balance", channel.GetBalanceDetail().Keys["1"].Error)
			} else {
				assert.Equal(t, originalInfo, channel.OtherInfo)
				assert.Equal(t, "credential-fragment", channel.BalanceDetail.Error)
			}
			assert.Equal(t, originalDetail.BalanceResult, channel.BalanceDetail.BalanceResult)
			assert.Equal(t, originalDetail.Keys["0"], channel.BalanceDetail.Keys["0"])
			assert.Equal(t, float64(123), channel.GetOtherInfo()["status_time"])
			assert.Equal(t, "credential-fragment", originalDetail.Error)
			assert.Equal(t, "mang-private-name", originalDetail.Keys["1"].Error, "response copying must preserve cached diagnostics")
		})
	}
}

func TestChannelDispatchRedactionRejectsUnstructuredIdentityData(t *testing.T) {
	for _, info := range []string{
		"mang-private-name",
		`[{"name":"mang-private-name"`,
		`{"name":"mang-private-name"}`,
		`[{"st":"mang-private-name","err":"mang-private-name"}]`,
		`[{"rid":{"name":"mang-private-name"}}]`,
	} {
		ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
		ctx.Set("role", common.RoleAdminUser)
		channel := model.Channel{DispatchInfo: info}
		redactChannelDispatchInfo(ctx, &channel)
		assert.NotContains(t, channel.DispatchInfo, "mang-private-name")
	}
	for _, role := range []int{common.RoleCommonUser, common.RoleAdminUser, common.RoleRootUser} {
		ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
		ctx.Set("role", role)
		channel := model.Channel{DispatchInfo: "waiting"}
		redactChannelDispatchInfo(ctx, &channel)
		assert.Equal(t, "waiting", channel.DispatchInfo)
	}
}

func TestChannelServerFieldsAutoBanCopyOwnerAndAdminSSRF(t *testing.T) {
	setupTaskPluginBindChannelTest(t)
	require.NoError(t, authz.SetUserPermissions(2, authz.PermissionsMap{authz.ResourceChannel: {authz.ActionSensitiveWrite: true}}))

	t.Run("AddChannel strips server-managed fields", func(t *testing.T) {
		body := `{"mode":"single","channel":{"id":777,"type":1,"name":"forged-add","key":"sk-forged","models":"gpt-4o","group":"default","status":3,"balance":999.5,"used_quota":888,"azure_meta":"{\"region\":\"eastus\"}","other_info":"{\"status_reason\":\"forged\"}"}}`
		rec := postAddChannel(t, 2, common.RoleAdminUser, body)
		require.Contains(t, rec.Body.String(), `"success":true`)
		var created model.Channel
		require.NoError(t, model.DB.Where("name = ?", "forged-add").First(&created).Error)
		assert.NotEqual(t, 777, created.Id)
		assert.Equal(t, common.ChannelStatusEnabled, created.Status)
		assert.Zero(t, created.Balance)
		assert.Zero(t, created.UsedQuota)
		assert.Nil(t, created.AzureMeta)
		assert.Empty(t, created.OtherInfo)
		assert.Equal(t, 2, created.CreatorId)
	})

	t.Run("UpdateChannel ignores other_info and blocks non-root disabling auto_ban", func(t *testing.T) {
		autoBan := 1
		ch := model.Channel{
			Type: 1, Name: "guard-edit", Key: "sk-guard", Models: "gpt-4o", Group: "default",
			CreatorId: 2, AutoBan: &autoBan, OtherInfo: `{"status_reason":"server-set"}`,
		}
		require.NoError(t, ch.Insert())

		disableRec := putUpdateChannel(t, 2, common.RoleAdminUser, fmt.Sprintf(`{"id":%d,"name":"guard-edit","models":"gpt-4o","group":"default","auto_ban":0}`, ch.Id))
		assert.Contains(t, disableRec.Body.String(), `"success":false`)
		assert.Contains(t, disableRec.Body.String(), "Unauthorized, insufficient privileges")

		keepRec := putUpdateChannel(t, 2, common.RoleAdminUser, fmt.Sprintf(`{"id":%d,"name":"guard-edit-2","models":"gpt-4o","group":"default","auto_ban":1,"other_info":"{\"status_reason\":\"forged\"}"}`, ch.Id))
		require.Contains(t, keepRec.Body.String(), `"success":true`)
		stored, err := model.GetChannelById(ch.Id, true)
		require.NoError(t, err)
		assert.Equal(t, "guard-edit-2", stored.Name)
		assert.Equal(t, `{"status_reason":"server-set"}`, stored.OtherInfo)
		assert.True(t, stored.GetAutoBan())
	})

	t.Run("CopyChannel resets metadata and sets CreatorId to caller", func(t *testing.T) {
		azureMeta := `{"region":"eastus"}`
		origin := model.Channel{
			Type: 1, Name: "copy-src", Key: "sk-copy", Models: "gpt-4o", Group: "default",
			CreatorId: 2, AzureMeta: &azureMeta, OtherInfo: `{"status_reason":"old","balance_detail":{"error":"secret"}}`,
		}
		require.NoError(t, origin.Insert())

		rec := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(rec)
		ctx.Set("id", 1)
		ctx.Set("role", common.RoleRootUser)
		ctx.Params = gin.Params{{Key: "id", Value: fmt.Sprint(origin.Id)}}
		ctx.Request = httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/channel/copy/%d", origin.Id), nil)
		CopyChannel(ctx)
		require.Contains(t, rec.Body.String(), `"success":true`)

		var copied model.Channel
		require.NoError(t, model.DB.Where("name = ?", "copy-src_copy").First(&copied).Error)
		assert.Equal(t, 1, copied.CreatorId)
		assert.Nil(t, copied.AzureMeta)
		assert.Empty(t, copied.OtherInfo)
	})

	t.Run("non-root admin channel URLs block SSRF targets while root allowed", func(t *testing.T) {
		privateBody := `{"mode":"single","channel":{"type":1,"name":"ssrf-add","key":"sk-1","models":"gpt-4o","group":"default","base_url":"http://169.254.169.254/latest"}}`
		adminRec := postAddChannel(t, 2, common.RoleAdminUser, privateBody)
		assert.Contains(t, adminRec.Body.String(), `"success":false`)

		proxyBody := `{"mode":"single","channel":{"type":1,"name":"ssrf-proxy","key":"sk-1","models":"gpt-4o","group":"default","setting":"{\"proxy\":\"http://127.0.0.1:8080\"}"}}`
		adminProxyRec := postAddChannel(t, 2, common.RoleAdminUser, proxyBody)
		assert.Contains(t, adminProxyRec.Body.String(), `"success":false`)

		rootRec := postAddChannel(t, 1, common.RoleRootUser, privateBody)
		assert.Contains(t, rootRec.Body.String(), `"success":true`)

		fetchRec := httptest.NewRecorder()
		fetchCtx, _ := gin.CreateTestContext(fetchRec)
		fetchCtx.Set("id", 2)
		fetchCtx.Set("role", common.RoleAdminUser)
		fetchCtx.Request = httptest.NewRequest(http.MethodPost, "/api/channel/fetch_models", strings.NewReader(`{"type":1,"base_url":"http://127.0.0.1:8080","key":"sk-1"}`))
		fetchCtx.Request.Header.Set("Content-Type", "application/json")
		FetchModels(fetchCtx)
		assert.Contains(t, fetchRec.Body.String(), `"success":false`)
	})

	t.Run("TestDispatcherDownstream blocks reusing stored token with changed BaseURL", func(t *testing.T) {
		require.NoError(t, model.DB.AutoMigrate(&model.Option{}))
		cfg := model.DefaultDispatchConfig()
		cfg.Enabled = true
		cfg.Downstreams = []model.DispatchDownstreamConfig{{
			Name:     "ds-a",
			BaseURL:  "https://saved.example.com",
			AuthMode: "token",
			Token:    "super-secret-downstream-token",
		}}
		cfg.RoutePrefixes = map[string]string{"ds-": "ds-a"}
		_, err := model.SaveDispatchConfig(cfg, false)
		require.NoError(t, err)

		rec := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(rec)
		ctx.Set("id", 1)
		ctx.Set("role", common.RoleRootUser)
		ctx.Request = httptest.NewRequest(http.MethodPost, "/api/dispatcher/downstreams/test", strings.NewReader(`{"name":"ds-a","base_url":"https://evil.example.com","token":"","token_configured":true}`))
		ctx.Request.Header.Set("Content-Type", "application/json")
		TestDispatcherDownstream(ctx)
		assert.Equal(t, http.StatusBadRequest, rec.Code)
		assert.Contains(t, rec.Body.String(), "Token is required when changing the downstream base URL")
	})
}
