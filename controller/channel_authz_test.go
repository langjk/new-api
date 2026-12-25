package controller

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel/vertex"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/request_plugin_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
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
					DispatchInfo: `[{"ds":"saved","st":"ok","rid":7}]`, LastSyncTime: 77, AzureMeta: common.GetPointer(`{"region":"saved"}`),
				}
				require.NoError(t, model.DB.Create(&channel).Error)
				fields := map[string]any{
					"creator_id": 999, "created_time": 901, "test_time": 902, "response_time": 903,
					"balance": 904.5, "balance_updated_time": 905, "used_quota": 906, "last_sync_time": 907,
					"dispatch_info": "forged-dispatch", "azure_meta": "forged-azure", "creator_username": "forged-owner",
					"creator_parent_username": "forged-parent",
					"balance_detail":          map[string]any{"error": "forged-detail"}, "key_duplicate": true, "key_duplicate_ids": []int{999},
					"key_duplicates": []map[string]any{{"id": 999, "creator_username": "forged-dup-owner"}},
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
				assert.Equal(t, channel.LastSyncTime, stored.LastSyncTime)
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

	// Supplier 2 reads its sub-account's channel without the key or the
	// fields that can embed credentials, and cannot edit it; the sub-account
	// keeps its full keyless view.
	sub := &model.User{Id: 4, Username: "sub-supplier", Role: common.RoleAdminUser, ParentId: 2, AffCode: "SUB4"}
	require.NoError(t, db.Create(sub).Error)
	setting := `{"proxy":"http://proxy-user:proxy-secret@proxy.example:8080"}`
	header := `{"Authorization":"Bearer header-secret"}`
	otherSettings := `{"plugin_config":{"api_token":"plugin-secret"},"advanced_custom":{"advanced_routes":[{"incoming_path":"/v1/chat/completions","auth":{"type":"header","name":"X-Secret","value":"route-secret"}}]}}`
	subChannel := &model.Channel{Name: "sub-channel", Key: "sub-key", CreatorId: sub.Id, Setting: &setting, HeaderOverride: &header, OtherSettings: otherSettings}
	require.NoError(t, db.Create(subChannel).Error)
	for _, reader := range []int{2, sub.Id} {
		for _, route := range []struct {
			path    string
			handler gin.HandlerFunc
		}{
			{"/api/channel/1", GetChannel},
			{"/api/channel/", GetAllChannels},
			{"/api/channel/search?keyword=sub-channel", SearchChannels},
		} {
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Set("id", reader)
			ctx.Set("role", common.RoleAdminUser)
			ctx.Params = gin.Params{{Key: "id", Value: fmt.Sprint(subChannel.Id)}}
			ctx.Request = httptest.NewRequest(http.MethodGet, route.path, nil)
			route.handler(ctx)
			body := recorder.Body.String()
			require.Contains(t, body, `"success":true`, route.path)
			assert.Contains(t, body, "sub-channel", route.path)
			assert.NotContains(t, body, "sub-key", route.path)
			if reader == sub.Id {
				assert.Contains(t, body, "proxy-secret", route.path)
				assert.NotContains(t, body, "private-channel", route.path)
			} else {
				assert.NotContains(t, body, "proxy-secret", route.path)
				assert.NotContains(t, body, "header-secret", route.path)
				assert.NotContains(t, body, "plugin-secret", route.path)
				assert.NotContains(t, body, "route-secret", route.path)
			}
		}
	}
	edited := putUpdateChannel(t, 2, common.RoleAdminUser, fmt.Sprintf(`{"id":%d,"name":"taken-over"}`, subChannel.Id))
	assert.Contains(t, edited.Body.String(), `"success":false`)
	var saved model.Channel
	require.NoError(t, db.First(&saved, subChannel.Id).Error)
	assert.Equal(t, "sub-channel", saved.Name)

	// Deleting the sub-account transfers creator_id to parent 2 so it can edit
	// non-sensitive metadata, while keeping stored proxy/override/settings
	// credentials redacted on both read and update responses.
	require.NoError(t, db.AutoMigrate(&model.UserAccessToken{}, &model.UserAccessTokenRestriction{}, &model.UserSession{}))
	_, err := sub.DeleteSubAccount()
	require.NoError(t, err)
	require.NoError(t, db.First(&saved, subChannel.Id).Error)
	assert.Equal(t, 2, saved.CreatorId)

	getAfterDelete := httptest.NewRecorder()
	getCtx, _ := gin.CreateTestContext(getAfterDelete)
	getCtx.Set("id", 2)
	getCtx.Set("role", common.RoleAdminUser)
	getCtx.Params = gin.Params{{Key: "id", Value: fmt.Sprint(subChannel.Id)}}
	getCtx.Request = httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/channel/%d", subChannel.Id), nil)
	GetChannel(getCtx)
	readBody := getAfterDelete.Body.String()
	require.Contains(t, readBody, `"success":true`)
	assert.NotContains(t, readBody, "proxy-secret")
	assert.NotContains(t, readBody, "header-secret")
	assert.NotContains(t, readBody, "plugin-secret")
	assert.NotContains(t, readBody, "route-secret")

	// Parent can rename the transferred channel even if the UI resubmits null
	// for redacted fields, without wiping or revealing the stored proxy.
	editAfterDelete := putUpdateChannel(t, 2, common.RoleAdminUser, fmt.Sprintf(`{"id":%d,"name":"parent-renamed","setting":null,"header_override":null}`, subChannel.Id))
	updateBody := editAfterDelete.Body.String()
	require.Contains(t, updateBody, `"success":true`, updateBody)
	assert.NotContains(t, updateBody, "proxy-secret")
	assert.NotContains(t, updateBody, "header-secret")
	assert.NotContains(t, updateBody, "plugin-secret")
	assert.NotContains(t, updateBody, "route-secret")
	require.NoError(t, db.First(&saved, subChannel.Id).Error)
	assert.Equal(t, "parent-renamed", saved.Name)
	require.NotNil(t, saved.Setting)
	assert.Contains(t, *saved.Setting, "proxy-secret")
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

func TestChannelCreatePolicyAndNonRootRestrictions(t *testing.T) {
	setupTaskPluginBindChannelTest(t)
	require.NoError(t, authz.SetUserPermissions(2, authz.PermissionsMap{
		authz.ResourceChannel: {
			authz.ActionRead:           true,
			authz.ActionWrite:          true,
			authz.ActionSensitiveWrite: true,
		},
	}))

	prevPolicy := system_setting.GetChannelCreatePolicySetting()
	t.Cleanup(func() { system_setting.SetChannelCreatePolicySetting(prevPolicy) })
	system_setting.SetChannelCreatePolicySetting(system_setting.DefaultChannelCreatePolicy())

	t.Run("domain suffix normalization and matching", func(t *testing.T) {
		norm, err := system_setting.NormalizeDomainSuffixRule(`  services\.ai\.azure\.com  `)
		require.NoError(t, err)
		assert.Equal(t, "services.ai.azure.com", norm)

		normWildcard, err := system_setting.NormalizeDomainSuffixRule(`*.OpenAI.Azure.com.`)
		require.NoError(t, err)
		assert.Equal(t, "openai.azure.com", normWildcard)

		_, err = system_setting.NormalizeDomainSuffixRule("127.0.0.1")
		assert.Error(t, err)
		_, err = system_setting.NormalizeDomainSuffixRule("com")
		assert.Error(t, err)

		rules := []string{"openai.azure.com", `services\.ai\.azure\.com`}
		assert.True(t, system_setting.MatchAllowedDomainSuffix("openai.azure.com", rules))
		assert.True(t, system_setting.MatchAllowedDomainSuffix("my-res.openai.azure.com", rules))
		assert.True(t, system_setting.MatchAllowedDomainSuffix("demo.services.ai.azure.com", rules))
		assert.False(t, system_setting.MatchAllowedDomainSuffix("evilopenai.azure.com", rules))
		assert.False(t, system_setting.MatchAllowedDomainSuffix("openai.azure.com.evil.com", rules))
		assert.False(t, system_setting.MatchAllowedDomainSuffix("10.0.0.1", rules))
	})

	t.Run("option validation rejects invalid policies", func(t *testing.T) {
		assert.NoError(t, system_setting.ValidateChannelCreatePolicyOption(system_setting.ChannelCreatePolicyMaxBatchKey, "100"))
		assert.Error(t, system_setting.ValidateChannelCreatePolicyOption(system_setting.ChannelCreatePolicyMaxBatchKey, "0"))
		assert.Error(t, system_setting.ValidateChannelCreatePolicyOption(system_setting.ChannelCreatePolicyMaxBatchKey, "1001"))

		assert.NoError(t, system_setting.ValidateChannelCreatePolicyOption(
			system_setting.ChannelCreatePolicyProvidersKey,
			`[{"type":1,"base_url_mode":"optional","allowed_domains":["api.openai.com"]},{"type":33,"base_url_mode":"forbidden","allowed_domains":[]}]`,
		))
		// Custom (8) and TaskPlugin (61) cannot be added.
		assert.Error(t, system_setting.ValidateChannelCreatePolicyOption(
			system_setting.ChannelCreatePolicyProvidersKey,
			`[{"type":8,"base_url_mode":"required","allowed_domains":["example.com"]}]`,
		))
		assert.Error(t, system_setting.ValidateChannelCreatePolicyOption(
			system_setting.ChannelCreatePolicyProvidersKey,
			`[{"type":61,"base_url_mode":"required","allowed_domains":["example.com"]}]`,
		))
		// Required without domains rejected.
		assert.Error(t, system_setting.ValidateChannelCreatePolicyOption(
			system_setting.ChannelCreatePolicyProvidersKey,
			`[{"type":3,"base_url_mode":"required","allowed_domains":[]}]`,
		))
		// Duplicate types rejected.
		assert.Error(t, system_setting.ValidateChannelCreatePolicyOption(
			system_setting.ChannelCreatePolicyProvidersKey,
			`[{"type":1,"base_url_mode":"optional","allowed_domains":["api.openai.com"]},{"type":1,"base_url_mode":"optional","allowed_domains":["openai.com"]}]`,
		))
	})

	t.Run("GetChannelCreatePolicy returns role-specific restricted flag", func(t *testing.T) {
		for _, tc := range []struct {
			role       int
			restricted bool
		}{
			{common.RoleAdminUser, true},
			{common.RoleRootUser, false},
		} {
			rec := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(rec)
			ctx.Set("id", 2)
			ctx.Set("role", tc.role)
			ctx.Request = httptest.NewRequest(http.MethodGet, "/api/channel/create_policy", nil)
			GetChannelCreatePolicy(ctx)
			require.Equal(t, http.StatusOK, rec.Code)
			assert.Contains(t, rec.Body.String(), fmt.Sprintf(`"restricted":%v`, tc.restricted))
			assert.Contains(t, rec.Body.String(), `"max_batch_size":100`)
		}
	})

	t.Run("non-root provider whitelist, base_url domain rules, and mandatory fields", func(t *testing.T) {
		// Allowed: OpenAI with official base URL, model_mapping, and public proxy.
		okOpenAI := `{"mode":"single","channel":{"type":1,"name":"oa-ok","key":"sk-1","base_url":"https://api.openai.com","models":"gpt-4o","model_mapping":"{\"gpt-4o\":\"gpt-4o-2024-08-06\"}","setting":"{\"proxy\":\"socks5://1.1.1.1:1080\"}"}}`
		assert.Contains(t, postAddChannel(t, 2, common.RoleAdminUser, okOpenAI).Body.String(), `"success":true`)

		// Allowed: Azure with matching suffix and API version.
		okAzure := `{"mode":"single","channel":{"type":3,"name":"az-ok","key":"az-key","base_url":"https://my-res.services.ai.azure.com","other":"2025-04-01-preview","models":"gpt-4o"}}`
		assert.Contains(t, postAddChannel(t, 2, common.RoleAdminUser, okAzure).Body.String(), `"success":true`)

		// Allowed: Anthropic on Azure Foundry.
		okClaudeAzure := `{"mode":"single","channel":{"type":14,"name":"claude-az","key":"ak-1","base_url":"https://my-res.services.ai.azure.com/anthropic","models":"claude-sonnet-4"}}`
		assert.Contains(t, postAddChannel(t, 2, common.RoleAdminUser, okClaudeAzure).Body.String(), `"success":true`)

		// Allowed: AWS with empty base URL and valid ak_sk format.
		okAWS := `{"mode":"single","channel":{"type":33,"name":"aws-ok","key":"AKIA123|SECRET456|us-east-1","models":"claude-3-5-sonnet"}}`
		assert.Contains(t, postAddChannel(t, 2, common.RoleAdminUser, okAWS).Body.String(), `"success":true`)

		// Allowed: Vertex AI with empty base URL, JSON key, and deployment region.
		okVertex := `{"mode":"single","channel":{"type":41,"name":"vx-ok","key":"{\"type\":\"service_account\",\"project_id\":\"p1\"}","other":"{\"default\":\"us-central1\"}","models":"gemini-2.5-pro"}}`
		assert.Contains(t, postAddChannel(t, 2, common.RoleAdminUser, okVertex).Body.String(), `"success":true`)

		// Rejected: non-whitelisted type (DeepSeek 43, Custom 8) for non-root, allowed for root.
		nonWhitelist := `{"mode":"single","channel":{"type":43,"name":"ds-denied","key":"sk-ds","models":"deepseek-chat"}}`
		assert.Contains(t, postAddChannel(t, 2, common.RoleAdminUser, nonWhitelist).Body.String(), "Channel type is not allowed for non-root administrators")
		assert.Contains(t, postAddChannel(t, 1, common.RoleRootUser, nonWhitelist).Body.String(), `"success":true`)

		// Rejected: disallowed domain, HTTP scheme, query string, or non-443 port.
		for _, badURL := range []string{
			"https://evil.example.com",
			"https://evilopenai.azure.com",
			"http://api.openai.com",
			"https://api.openai.com:8443",
			"https://api.openai.com?x=1",
			"https://user:pass@api.openai.com",
		} {
			body := fmt.Sprintf(`{"mode":"single","channel":{"type":1,"name":"bad-url","key":"sk-1","base_url":%q,"models":"gpt-4o"}}`, badURL)
			assert.Contains(t, postAddChannel(t, 2, common.RoleAdminUser, body).Body.String(), `"success":false`, "url=%s", badURL)
		}

		// Rejected: Azure missing base_url or missing other (API version).
		azNoURL := `{"mode":"single","channel":{"type":3,"name":"az-nourl","key":"k","other":"2025-04-01-preview","models":"gpt-4o"}}`
		assert.Contains(t, postAddChannel(t, 2, common.RoleAdminUser, azNoURL).Body.String(), "Base URL is required for this channel type")
		azNoVer := `{"mode":"single","channel":{"type":3,"name":"az-nover","key":"k","base_url":"https://r.openai.azure.com","models":"gpt-4o"}}`
		assert.Contains(t, postAddChannel(t, 2, common.RoleAdminUser, azNoVer).Body.String(), "Default API version is required for Azure channels")

		// Rejected: AWS custom base URL forbidden & malformed key rejected.
		awsWithURL := `{"mode":"single","channel":{"type":33,"name":"aws-url","key":"AK|SK|us-east-1","base_url":"https://bedrock.us-east-1.amazonaws.com","models":"claude"}}`
		assert.Contains(t, postAddChannel(t, 2, common.RoleAdminUser, awsWithURL).Body.String(), "Custom Base URL is not allowed for this channel type")
		awsBadKey := `{"mode":"single","channel":{"type":33,"name":"aws-badkey","key":"not-pipe-formatted","models":"claude"}}`
		assert.Contains(t, postAddChannel(t, 2, common.RoleAdminUser, awsBadKey).Body.String(), "AWS key must follow the format AccessKey|SecretAccessKey|Region")

		// Rejected: Vertex custom base URL forbidden & non-JSON key rejected.
		vxWithURL := `{"mode":"single","channel":{"type":41,"name":"vx-url","key":"{\"project_id\":\"p\"}","other":"{\"default\":\"us-central1\"}","base_url":"https://us-central1-aiplatform.googleapis.com","models":"gemini"}}`
		assert.Contains(t, postAddChannel(t, 2, common.RoleAdminUser, vxWithURL).Body.String(), "Custom Base URL is not allowed for this channel type")
		vxBadKey := `{"mode":"single","channel":{"type":41,"name":"vx-badkey","key":"plain-text","other":"{\"default\":\"us-central1\"}","models":"gemini"}}`
		assert.Contains(t, postAddChannel(t, 2, common.RoleAdminUser, vxBadKey).Body.String(), "Vertex AI key must be a valid service account JSON object")
	})

	t.Run("non-root always enforces proxy SSRF even when global SSRF is off", func(t *testing.T) {
		fs := system_setting.GetFetchSetting()
		prevSSRF := fs.EnableSSRFProtection
		fs.EnableSSRFProtection = false
		t.Cleanup(func() { fs.EnableSSRFProtection = prevSSRF })

		privateProxy := `{"mode":"single","channel":{"type":1,"name":"ssrf-off-proxy","key":"sk-1","models":"gpt-4o","setting":"{\"proxy\":\"http://127.0.0.1:8080\"}"}}`
		assert.Contains(t, postAddChannel(t, 2, common.RoleAdminUser, privateProxy).Body.String(), `"success":false`)
		assert.Contains(t, postAddChannel(t, 1, common.RoleRootUser, privateProxy).Body.String(), `"success":true`)
	})

	t.Run("non-root clears restricted fields on create while root preserves them", func(t *testing.T) {
		restrictedCases := []struct {
			name        string
			body        string
			assertRoot  func(t *testing.T, ch model.Channel)
			assertAdmin func(t *testing.T, ch model.Channel)
		}{
			{
				name: "priority",
				body: `{"mode":"single","channel":{"type":1,"name":"r-prio","key":"sk-1","models":"gpt-4o","priority":10}}`,
				assertRoot: func(t *testing.T, ch model.Channel) {
					assert.Equal(t, int64(10), ptrInt64OrZero(ch.Priority))
				},
				assertAdmin: func(t *testing.T, ch model.Channel) {
					assert.Zero(t, ptrInt64OrZero(ch.Priority))
				},
			},
			{
				name: "weight",
				body: `{"mode":"single","channel":{"type":1,"name":"r-weight","key":"sk-1","models":"gpt-4o","weight":5}}`,
				assertRoot: func(t *testing.T, ch model.Channel) {
					assert.Equal(t, uint(5), ptrUintOrZero(ch.Weight))
				},
				assertAdmin: func(t *testing.T, ch model.Channel) {
					assert.Zero(t, ptrUintOrZero(ch.Weight))
				},
			},
			{
				name: "header_override",
				body: `{"mode":"single","channel":{"type":1,"name":"r-hdr","key":"sk-1","models":"gpt-4o","header_override":"{\"*\":true}"}}`,
				assertRoot: func(t *testing.T, ch model.Channel) {
					assert.NotEmpty(t, normalizedOptionalText(ch.HeaderOverride))
				},
				assertAdmin: func(t *testing.T, ch model.Channel) {
					assert.Empty(t, normalizedOptionalText(ch.HeaderOverride))
				},
			},
			{
				name: "param_override",
				body: `{"mode":"single","channel":{"type":1,"name":"r-param","key":"sk-1","models":"gpt-4o","param_override":"{\"temperature\":0.1}"}}`,
				assertRoot: func(t *testing.T, ch model.Channel) {
					assert.NotEmpty(t, normalizedOptionalText(ch.ParamOverride))
				},
				assertAdmin: func(t *testing.T, ch model.Channel) {
					assert.Empty(t, normalizedOptionalText(ch.ParamOverride))
				},
			},
			{
				name: "status_code_mapping",
				body: `{"mode":"single","channel":{"type":1,"name":"r-scm","key":"sk-1","models":"gpt-4o","status_code_mapping":"{\"401\":\"400\"}"}}`,
				assertRoot: func(t *testing.T, ch model.Channel) {
					assert.NotEmpty(t, normalizedOptionalText(ch.StatusCodeMapping))
				},
				assertAdmin: func(t *testing.T, ch model.Channel) {
					assert.Empty(t, normalizedOptionalText(ch.StatusCodeMapping))
				},
			},
			{
				name: "system_prompt",
				body: `{"mode":"single","channel":{"type":1,"name":"r-sp","key":"sk-1","models":"gpt-4o","setting":"{\"system_prompt\":\"injected\",\"system_prompt_override\":true}"}}`,
				assertRoot: func(t *testing.T, ch model.Channel) {
					assert.Equal(t, "injected", ch.GetSetting().SystemPrompt)
					assert.True(t, ch.GetSetting().SystemPromptOverride)
				},
				assertAdmin: func(t *testing.T, ch model.Channel) {
					assert.Empty(t, ch.GetSetting().SystemPrompt)
					assert.False(t, ch.GetSetting().SystemPromptOverride)
				},
			},
			{
				name: "pass_through_body",
				body: `{"mode":"single","channel":{"type":1,"name":"r-pt","key":"sk-1","models":"gpt-4o","setting":"{\"pass_through_body_enabled\":true,\"force_format\":true,\"thinking_to_content\":true,\"responses_websocket_enabled\":true}"}}`,
				assertRoot: func(t *testing.T, ch model.Channel) {
					s := ch.GetSetting()
					assert.True(t, s.PassThroughBodyEnabled)
					assert.True(t, s.ForceFormat)
					assert.True(t, s.ThinkingToContent)
					assert.True(t, s.ResponsesWebSocketEnabled)
				},
				assertAdmin: func(t *testing.T, ch model.Channel) {
					s := ch.GetSetting()
					assert.False(t, s.PassThroughBodyEnabled)
					assert.False(t, s.ForceFormat)
					assert.False(t, s.ThinkingToContent)
					assert.False(t, s.ResponsesWebSocketEnabled)
				},
			},
			{
				name: "tls_skip_verify",
				body: `{"mode":"single","channel":{"type":1,"name":"r-tls","key":"sk-1","models":"gpt-4o","setting":"{\"tls_insecure_skip_verify\":true}"}}`,
				assertRoot: func(t *testing.T, ch model.Channel) {
					assert.True(t, ch.GetSetting().TLSInsecureSkipVerify)
				},
				assertAdmin: func(t *testing.T, ch model.Channel) {
					assert.False(t, ch.GetSetting().TLSInsecureSkipVerify)
				},
			},
			{
				name: "http_protocol",
				body: `{"mode":"single","channel":{"type":1,"name":"r-h1","key":"sk-1","models":"gpt-4o","setting":"{\"http_protocol\":\"http1\"}"}}`,
				assertRoot: func(t *testing.T, ch model.Channel) {
					assert.Equal(t, dto.HTTPProtocolHTTP1, ch.GetSetting().HTTPProtocol)
				},
				assertAdmin: func(t *testing.T, ch model.Channel) {
					assert.Empty(t, ch.GetSetting().HTTPProtocol)
				},
			},
			{
				name: "http2_shards",
				body: `{"mode":"single","channel":{"type":1,"name":"r-sh","key":"sk-1","models":"gpt-4o","setting":"{\"http2_connection_shards\":4}"}}`,
				assertRoot: func(t *testing.T, ch model.Channel) {
					assert.Equal(t, 4, ch.GetSetting().HTTP2ConnectionShards)
				},
				assertAdmin: func(t *testing.T, ch model.Channel) {
					assert.Zero(t, ch.GetSetting().HTTP2ConnectionShards)
				},
			},
			{
				name: "allow_service_tier",
				body: `{"mode":"single","channel":{"type":1,"name":"r-st","key":"sk-1","models":"gpt-4o","settings":"{\"allow_service_tier\":true,\"claude_beta_query\":true,\"tool_loss_policy\":\"strict\"}"}}`,
				assertRoot: func(t *testing.T, ch model.Channel) {
					os := ch.GetOtherSettings()
					assert.True(t, os.AllowServiceTier)
					assert.True(t, os.ClaudeBetaQuery)
					assert.Equal(t, "strict", os.ToolLossPolicy)
				},
				assertAdmin: func(t *testing.T, ch model.Channel) {
					os := ch.GetOtherSettings()
					assert.False(t, os.AllowServiceTier)
					assert.False(t, os.ClaudeBetaQuery)
					assert.Empty(t, os.ToolLossPolicy)
				},
			},
			{
				name: "upstream_update_check",
				body: `{"mode":"single","channel":{"type":1,"name":"r-up","key":"sk-1","models":"gpt-4o","settings":"{\"upstream_model_update_check_enabled\":true,\"upstream_model_update_auto_sync_enabled\":true,\"upstream_model_update_ignored_models\":[\"gpt-4o\"]}"}}`,
				assertRoot: func(t *testing.T, ch model.Channel) {
					os := ch.GetOtherSettings()
					assert.True(t, os.UpstreamModelUpdateCheckEnabled)
					assert.True(t, os.UpstreamModelUpdateAutoSyncEnabled)
					assert.Equal(t, []string{"gpt-4o"}, os.UpstreamModelUpdateIgnoredModels)
				},
				assertAdmin: func(t *testing.T, ch model.Channel) {
					os := ch.GetOtherSettings()
					assert.False(t, os.UpstreamModelUpdateCheckEnabled)
					assert.False(t, os.UpstreamModelUpdateAutoSyncEnabled)
					assert.Empty(t, os.UpstreamModelUpdateIgnoredModels)
				},
			},
		}
		parseCreatedID := func(t *testing.T, body string) int {
			t.Helper()
			var resp struct {
				Success bool `json:"success"`
				Data    struct {
					ID int `json:"id"`
				} `json:"data"`
			}
			require.NoError(t, common.UnmarshalJsonStr(body, &resp), body)
			require.True(t, resp.Success, body)
			require.Positive(t, resp.Data.ID, body)
			return resp.Data.ID
		}
		for _, tc := range restrictedCases {
			t.Run(tc.name, func(t *testing.T) {
				adminID := parseCreatedID(t, postAddChannel(t, 2, common.RoleAdminUser, tc.body).Body.String())
				var adminCh model.Channel
				require.NoError(t, model.DB.First(&adminCh, adminID).Error)
				tc.assertAdmin(t, adminCh)

				rootID := parseCreatedID(t, postAddChannel(t, 1, common.RoleRootUser, tc.body).Body.String())
				var rootCh model.Channel
				require.NoError(t, model.DB.First(&rootCh, rootID).Error)
				tc.assertRoot(t, rootCh)
			})
		}

		// Legacy combined client payload: preserves proxy & provider settings while stripping restricted fields and auditing them for rollback.
		legacyBody := `{"mode":"single","channel":{"type":33,"name":"legacy-aws","key":"AKIA123|SECRET456|us-east-1","models":"claude-3-5-sonnet","group":"vip","auto_ban":0,"priority":1,"weight":1,"header_override":"{\"X-A\":\"1\"}","param_override":"{\"temperature\":0.2}","status_code_mapping":"{\"429\":\"200\"}","setting":"{\"force_format\":true,\"http_protocol\":\"http1\",\"pass_through_body_enabled\":true,\"proxy\":\"socks5://user:pass@1.1.1.1:1080\",\"system_prompt\":\"bad\"}","settings":"{\"aws_key_type\":\"ak_sk\",\"allow_service_tier\":true,\"upstream_model_update_check_enabled\":true,\"upstream_model_update_last_check_time\":123}"}}`
		legacyID := parseCreatedID(t, postAddChannel(t, 2, common.RoleAdminUser, legacyBody).Body.String())
		var legacyCh model.Channel
		require.NoError(t, model.DB.First(&legacyCh, legacyID).Error)
		assert.Equal(t, "default", legacyCh.Group)
		assert.True(t, legacyCh.GetAutoBan())
		assert.Zero(t, ptrInt64OrZero(legacyCh.Priority))
		assert.Zero(t, ptrUintOrZero(legacyCh.Weight))
		assert.Empty(t, normalizedOptionalText(legacyCh.HeaderOverride))
		assert.Empty(t, normalizedOptionalText(legacyCh.ParamOverride))
		assert.Empty(t, normalizedOptionalText(legacyCh.StatusCodeMapping))
		assert.Equal(t, dto.ChannelSettings{Proxy: "socks5://user:pass@1.1.1.1:1080"}, legacyCh.GetSetting())
		assert.Equal(t, dto.ChannelOtherSettings{AwsKeyType: dto.AwsKeyTypeAKSK}, legacyCh.GetOtherSettings())

		var createAudit model.AuditLog
		require.NoError(t, model.LOG_DB.Where("action = ? AND content LIKE ?", "channel.create", "%legacy-aws%").Order("id desc").First(&createAudit).Error)
		rawCreateAudit, err := common.Marshal(createAudit)
		require.NoError(t, err)
		auditJSON := string(rawCreateAudit)
		assert.Contains(t, auditJSON, fmt.Sprintf(`"ids":[%d]`, legacyID))
		assert.Contains(t, auditJSON, `"stripped_fields"`)
		assert.Contains(t, auditJSON, `"priority":1`)
		assert.Contains(t, auditJSON, `"weight":1`)
		assert.Contains(t, auditJSON, `"group":"vip"`)
		assert.Contains(t, auditJSON, `"auto_ban":0`)
		assert.Contains(t, auditJSON, `"http_protocol":"http1"`)
		assert.Contains(t, auditJSON, `"allow_service_tier":true`)
		assert.NotContains(t, auditJSON, "SECRET456", "channel keys must never be written to audit logs")
		assert.NotContains(t, auditJSON, "user:pass", "proxy credentials must never be written to audit logs")

		// Rejected channel creation also writes a structured channel.create_rejected audit log without secrets.
		rejectBody := `{"mode":"single","channel":{"type":1,"name":"rejected-bad-url","key":"sk-top-secret-key","base_url":"https://u:p@evil.example.com","models":"gpt-4o","priority":9,"setting":"{\"proxy\":\"socks5://pxu:pxp@1.1.1.1:1080\",\"http_protocol\":\"http1\"}"}}`
		rejectRec := postAddChannel(t, 2, common.RoleAdminUser, rejectBody)
		require.Contains(t, rejectRec.Body.String(), `"success":false`)
		var rejectAudit model.AuditLog
		require.NoError(t, model.LOG_DB.Where("action = ? AND content LIKE ?", "channel.create_rejected", "%rejected-bad-url%").Order("id desc").First(&rejectAudit).Error)
		assert.False(t, rejectAudit.Success)
		rawRejectAudit, err := common.Marshal(rejectAudit)
		require.NoError(t, err)
		rejectJSON := string(rawRejectAudit)
		assert.Contains(t, rejectJSON, `"reason":"Base URL must not contain credentials"`)
		assert.Contains(t, rejectJSON, `"stripped_fields"`)
		assert.Contains(t, rejectJSON, `"priority":9`)
		assert.Contains(t, rejectJSON, `"http_protocol":"http1"`)
		assert.Contains(t, rejectJSON, `"proxy_configured":true`)
		assert.NotContains(t, rejectJSON, "sk-top-secret-key")
		assert.NotContains(t, rejectJSON, "u:p@")
		assert.NotContains(t, rejectJSON, "pxu:pxp")
	})

	t.Run("non-root batch limit and prefix naming", func(t *testing.T) {
		p := system_setting.GetChannelCreatePolicySetting()
		p.MaxBatchSize = 2
		system_setting.SetChannelCreatePolicySetting(p)
		t.Cleanup(func() { system_setting.SetChannelCreatePolicySetting(system_setting.DefaultChannelCreatePolicy()) })

		tooMany := `{"mode":"batch","batch_add_set_key_prefix_2_name":true,"channel":{"type":1,"name":"batch-oa","key":"sk-aaa11111\nsk-bbb22222\nsk-ccc33333","models":"gpt-4o"}}`
		assert.Contains(t, postAddChannel(t, 2, common.RoleAdminUser, tooMany).Body.String(), "Batch creation exceeds the maximum allowed limit")

		withinLimit := `{"mode":"batch","batch_add_set_key_prefix_2_name":true,"channel":{"type":1,"name":"batch-oa","key":"sk-aaa11111\nsk-bbb22222","models":"gpt-4o"}}`
		rec := postAddChannel(t, 2, common.RoleAdminUser, withinLimit)
		require.Contains(t, rec.Body.String(), `"success":true`)
		var created []model.Channel
		require.NoError(t, model.DB.Where("name LIKE ?", "batch-oa %").Order("id asc").Find(&created).Error)
		require.Len(t, created, 2)
		assert.Equal(t, "batch-oa sk-aaa11", created[0].Name)
		assert.Equal(t, "batch-oa sk-bbb22", created[1].Name)
	})

	t.Run("non-root update locks proxy, priority, weight, and restricted fields", func(t *testing.T) {
		proxySetting := `{"proxy":"socks5://1.1.1.1:1080"}`
		prio := int64(5)
		weight := uint(10)
		ch := model.Channel{
			Type:      constant.ChannelTypeOpenAI,
			Name:      "edit-locked",
			Key:       "sk-edit",
			Models:    "gpt-4o",
			Group:     "default",
			CreatorId: 2,
			Priority:  &prio,
			Weight:    &weight,
			Setting:   &proxySetting,
		}
		require.NoError(t, ch.Insert())

		// Changing proxy or type rejected for non-root, allowed for root.
		changeProxy := fmt.Sprintf(`{"id":%d,"type":1,"name":"edit-locked","models":"gpt-4o","setting":"{\"proxy\":\"socks5://8.8.8.8:1080\"}"}`, ch.Id)
		assert.Contains(t, putUpdateChannel(t, 2, common.RoleAdminUser, changeProxy).Body.String(), "Proxy cannot be changed after channel creation")
		changeType := fmt.Sprintf(`{"id":%d,"type":14,"name":"edit-locked","models":"gpt-4o"}`, ch.Id)
		assert.Contains(t, putUpdateChannel(t, 2, common.RoleAdminUser, changeType).Body.String(), "Channel type cannot be changed after channel creation")

		// Replacing or appending a key rejected for non-root even with
		// sensitive_write; resending the stored key is no change.
		for _, body := range []string{
			fmt.Sprintf(`{"id":%d,"key":"sk-replaced"}`, ch.Id),
			fmt.Sprintf(`{"id":%d,"key":"sk-extra","key_mode":"append"}`, ch.Id),
		} {
			assert.Contains(t, putUpdateChannel(t, 2, common.RoleAdminUser, body).Body.String(), "Channel key cannot be changed after channel creation", "body=%s", body)
		}
		assert.Contains(t, putUpdateChannel(t, 2, common.RoleAdminUser, fmt.Sprintf(`{"id":%d,"key":"sk-edit"}`, ch.Id)).Body.String(), `"success":true`)
		storedKey, err := model.GetChannelById(ch.Id, true)
		require.NoError(t, err)
		assert.Equal(t, "sk-edit", storedKey.Key)

		// Resubmitting unchanged proxy + updating model_mapping succeeds for non-root.
		keepProxy := fmt.Sprintf(`{"id":%d,"type":1,"name":"edit-locked-2","models":"gpt-4o","priority":5,"weight":10,"model_mapping":"{\"gpt-4o\":\"gpt-4o-mini\"}","setting":"{\"proxy\":\"socks5://1.1.1.1:1080\"}"}`, ch.Id)
		assert.Contains(t, putUpdateChannel(t, 2, common.RoleAdminUser, keepProxy).Body.String(), `"success":true`)

		// The update audit names each changed field and keeps the from/to
		// values of routing fields such as the model mapping.
		var updateAudit model.AuditLog
		require.NoError(t, model.LOG_DB.Where("action = ?", "channel.update").Order("id desc").First(&updateAudit).Error)
		require.NotNil(t, updateAudit.Other.Op)
		changedFields, err := common.Marshal(updateAudit.Other.Op.Params["changed_fields"])
		require.NoError(t, err)
		assert.JSONEq(t, `["model_mapping","name"]`, string(changedFields))
		changes, err := common.Marshal(updateAudit.Other.Op.Params["changes"])
		require.NoError(t, err)
		assert.JSONEq(t, `{
			"model_mapping":{"from":null,"to":"{\"gpt-4o\":\"gpt-4o-mini\"}"},
			"name":{"from":"edit-locked","to":"edit-locked-2"}
		}`, string(changes))

		// Groups decide dispatch, so only root changes them; resubmitting the
		// stored groups is not a change.
		oldGroups := ratio_setting.GroupRatio2JSONString()
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"azure-premium":1}`))
		t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(oldGroups)) })
		changeGroup := fmt.Sprintf(`{"id":%d,"group":"azure-premium"}`, ch.Id)
		assert.Contains(t, putUpdateChannel(t, 2, common.RoleAdminUser, changeGroup).Body.String(), "Only root can change channel groups")
		sameGroup := fmt.Sprintf(`{"id":%d,"group":"default"}`, ch.Id)
		assert.Contains(t, putUpdateChannel(t, 2, common.RoleAdminUser, sameGroup).Body.String(), `"success":true`)
		assert.Contains(t, putUpdateChannel(t, 1, common.RoleRootUser, changeGroup).Body.String(), `"success":true`)
		stored, err := model.GetChannelById(ch.Id, false)
		require.NoError(t, err)
		assert.Equal(t, "azure-premium", stored.Group)
		assert.Contains(t, putUpdateChannel(t, 2, common.RoleAdminUser, fmt.Sprintf(`{"id":%d,"group":"default"}`, ch.Id)).Body.String(),
			"Only root can change channel groups", "a supplier cannot move a channel out of a group root assigned")

		// Changing priority, weight, header_override, status_code_mapping, or system_prompt rejected for non-root.
		for _, body := range []string{
			fmt.Sprintf(`{"id":%d,"priority":99}`, ch.Id),
			fmt.Sprintf(`{"id":%d,"weight":99}`, ch.Id),
			fmt.Sprintf(`{"id":%d,"header_override":"{\"X-Test\":\"1\"}"}`, ch.Id),
			fmt.Sprintf(`{"id":%d,"param_override":"{\"temperature\":0.2}"}`, ch.Id),
			fmt.Sprintf(`{"id":%d,"status_code_mapping":"{\"429\":\"200\"}"}`, ch.Id),
			fmt.Sprintf(`{"id":%d,"setting":"{\"proxy\":\"socks5://1.1.1.1:1080\",\"system_prompt\":\"bad\"}"}`, ch.Id),
			fmt.Sprintf(`{"id":%d,"settings":"{\"allow_service_tier\":true}"}`, ch.Id),
		} {
			assert.Contains(t, putUpdateChannel(t, 2, common.RoleAdminUser, body).Body.String(), `"success":false`, "body=%s", body)
		}

		// Root can still change proxy, priority, and key.
		rootEdit := fmt.Sprintf(`{"id":%d,"priority":99,"key":"sk-root-rotated","setting":"{\"proxy\":\"socks5://8.8.8.8:1080\"}"}`, ch.Id)
		assert.Contains(t, putUpdateChannel(t, 1, common.RoleRootUser, rootEdit).Body.String(), `"success":true`)
		storedKey, err = model.GetChannelById(ch.Id, true)
		require.NoError(t, err)
		assert.Equal(t, "sk-root-rotated", storedKey.Key)
	})

	t.Run("identity-only model_mapping is cleared on create and update without high severity", func(t *testing.T) {
		identityCreate := `{"mode":"single","channel":{"type":3,"name":"az-identity-map","key":"az-key","base_url":"https://my-res.services.ai.azure.com","other":"2025-04-01-preview","models":"gpt-5.6-sol,gpt-6-sol","model_mapping":"{\"gpt-5.6-sol\":\"gpt-5.6-sol\",\"gpt-6-sol\":\"gpt-6-sol\"}"}}`
		rec := postAddChannel(t, 2, common.RoleAdminUser, identityCreate)
		require.Contains(t, rec.Body.String(), `"success":true`)

		var created model.Channel
		require.NoError(t, model.DB.Where("name = ?", "az-identity-map").First(&created).Error)
		assert.Equal(t, "", created.GetModelMapping())

		var createAudit model.AuditLog
		require.NoError(t, model.LOG_DB.Where("action = ?", "channel.create").Order("id desc").First(&createAudit).Error)
		assert.Equal(t, model.AuditSeverityInfo, createAudit.Severity)
		require.NotNil(t, createAudit.Other.Op)
		_, hasMapping := createAudit.Other.Op.Params["model_mapping"]
		assert.False(t, hasMapping)

		// Invalid JSON model_mapping is still rejected rather than cleared.
		badCreate := `{"mode":"single","channel":{"type":3,"name":"az-bad-map","key":"az-key","base_url":"https://my-res.services.ai.azure.com","other":"2025-04-01-preview","models":"gpt-6-sol","model_mapping":"{not-json"}}`
		assert.Contains(t, postAddChannel(t, 2, common.RoleAdminUser, badCreate).Body.String(), "Model mapping must be a valid JSON object of string pairs")

		// Real cross-model mapping is preserved and audited as medium risk.
		realCreate := `{"mode":"single","channel":{"type":3,"name":"az-real-map","key":"az-key","base_url":"https://my-res.services.ai.azure.com","other":"2025-04-01-preview","models":"gpt-4o","model_mapping":"{\"gpt-4o\":\"gpt-4o-mini\"}"}}`
		require.Contains(t, postAddChannel(t, 2, common.RoleAdminUser, realCreate).Body.String(), `"success":true`)
		var realCreated model.Channel
		require.NoError(t, model.DB.Where("name = ?", "az-real-map").First(&realCreated).Error)
		assert.Equal(t, `{"gpt-4o":"gpt-4o-mini"}`, realCreated.GetModelMapping())
		var realAudit model.AuditLog
		require.NoError(t, model.LOG_DB.Where("action = ?", "channel.create").Order("id desc").First(&realAudit).Error)
		assert.Equal(t, model.AuditSeverityMedium, realAudit.Severity)

		// Updating an existing channel with a legacy identity mapping clears it to empty without triggering elevated severity.
		legacyMapping := `{"gpt-6-sol":"gpt-6-sol"}`
		legacyCh := model.Channel{
			Type:         constant.ChannelTypeAzure,
			Name:         "az-legacy-identity",
			Key:          "az-key",
			BaseURL:      common.GetPointer("https://my-res.services.ai.azure.com"),
			Other:        "2025-04-01-preview",
			Models:       "gpt-6-sol",
			ModelMapping: &legacyMapping,
			Group:        "default",
			CreatorId:    2,
		}
		require.NoError(t, legacyCh.Insert())
		updateIdentity := fmt.Sprintf(`{"id":%d,"name":"az-legacy-identity-2","model_mapping":"{\"gpt-6-sol\":\"gpt-6-sol\"}"}`, legacyCh.Id)
		require.Contains(t, putUpdateChannel(t, 2, common.RoleAdminUser, updateIdentity).Body.String(), `"success":true`)
		storedLegacy, err := model.GetChannelById(legacyCh.Id, false)
		require.NoError(t, err)
		assert.Equal(t, "", storedLegacy.GetModelMapping())
		var legacyUpdateAudit model.AuditLog
		require.NoError(t, model.LOG_DB.Where("action = ?", "channel.update").Order("id desc").First(&legacyUpdateAudit).Error)
		assert.Equal(t, model.AuditSeverityInfo, legacyUpdateAudit.Severity)

		// Clearing a real cross-model mapping via update still records medium severity.
		clearReal := fmt.Sprintf(`{"id":%d,"model_mapping":"{\"gpt-4o\":\"gpt-4o\"}"}`, realCreated.Id)
		require.Contains(t, putUpdateChannel(t, 2, common.RoleAdminUser, clearReal).Body.String(), `"success":true`)
		storedReal, err := model.GetChannelById(realCreated.Id, false)
		require.NoError(t, err)
		assert.Equal(t, "", storedReal.GetModelMapping())
		var clearRealAudit model.AuditLog
		require.NoError(t, model.LOG_DB.Where("action = ?", "channel.update").Order("id desc").First(&clearRealAudit).Error)
		assert.Equal(t, model.AuditSeverityMedium, clearRealAudit.Severity)
	})

	t.Run("non-root FetchModels preview rejects disallowed type, domain, and header_override", func(t *testing.T) {
		for _, payload := range []string{
			`{"type":43,"base_url":"https://api.deepseek.com","key":"sk-1"}`,
			`{"type":1,"base_url":"https://evil.example.com","key":"sk-1"}`,
			`{"type":1,"base_url":"https://api.openai.com","key":"sk-1","header_override":"{\"*\":true}"}`,
		} {
			rec := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(rec)
			ctx.Set("id", 2)
			ctx.Set("role", common.RoleAdminUser)
			ctx.Request = httptest.NewRequest(http.MethodPost, "/api/channel/fetch_models", strings.NewReader(payload))
			ctx.Request.Header.Set("Content-Type", "application/json")
			FetchModels(ctx)
			assert.Contains(t, rec.Body.String(), `"success":false`, "payload=%s", payload)
		}

		// Saved type-58 channel preview is also rejected for non-root admins.
		advBase := "https://api.openai.com"
		advCh := model.Channel{
			Type:      constant.ChannelTypeAdvancedCustom,
			Name:      "legacy-adv",
			Key:       "sk-legacy",
			BaseURL:   &advBase,
			Models:    "gpt-4o",
			Group:     "default",
			CreatorId: 2,
		}
		advCh.SetOtherSettings(dto.ChannelOtherSettings{
			AdvancedCustom: &dto.AdvancedCustomConfig{
				Routes: []dto.AdvancedCustomRoute{
					{
						IncomingPath: dto.AdvancedCustomModelListPath,
						UpstreamPath: "/v1/models",
						Converter:    "none",
					},
				},
			},
		})
		require.NoError(t, advCh.Insert())

		savedRec := httptest.NewRecorder()
		savedCtx, _ := gin.CreateTestContext(savedRec)
		savedCtx.Set("id", 2)
		savedCtx.Set("role", common.RoleAdminUser)
		savedCtx.Request = httptest.NewRequest(http.MethodPost, "/api/channel/fetch_models", strings.NewReader(fmt.Sprintf(`{"channel_id":%d}`, advCh.Id)))
		savedCtx.Request.Header.Set("Content-Type", "application/json")
		FetchModels(savedCtx)
		assert.Contains(t, savedRec.Body.String(), "Channel type is not allowed for non-root administrators")

		// FetchUpstreamModels enforces SSRF protection for non-root saved channels.
		ssrfProxy := `{"proxy":"http://127.0.0.1:8080"}`
		ssrfCh := model.Channel{
			Type:      constant.ChannelTypeOpenAI,
			Name:      "legacy-ssrf",
			Key:       "sk-ssrf",
			Models:    "gpt-4o",
			Group:     "default",
			CreatorId: 2,
			Setting:   &ssrfProxy,
		}
		require.NoError(t, ssrfCh.Insert())

		upstreamRec := httptest.NewRecorder()
		upstreamCtx, _ := gin.CreateTestContext(upstreamRec)
		upstreamCtx.Set("id", 2)
		upstreamCtx.Set("role", common.RoleAdminUser)
		upstreamCtx.Params = gin.Params{{Key: "id", Value: fmt.Sprint(ssrfCh.Id)}}
		upstreamCtx.Request = httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/channel/fetch_models/%d", ssrfCh.Id), nil)
		FetchUpstreamModels(upstreamCtx)
		assert.Contains(t, upstreamRec.Body.String(), `"success":false`)
	})
}

func TestSecurityAuditRegressions(t *testing.T) {
	setupTaskPluginBindChannelTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Option{}, &model.Task{}, &model.User{}))
	require.NoError(t, authz.SetUserPermissions(2, authz.PermissionsMap{
		authz.ResourceChannel: {
			authz.ActionRead:           true,
			authz.ActionWrite:          true,
			authz.ActionOperate:        true,
			authz.ActionSensitiveWrite: true,
		},
	}))

	prevPolicy := system_setting.GetChannelCreatePolicySetting()
	t.Cleanup(func() { system_setting.SetChannelCreatePolicySetting(prevPolicy) })
	system_setting.SetChannelCreatePolicySetting(system_setting.DefaultChannelCreatePolicy())

	t.Run("supplier status changes record the prior status of re-enabled channels", func(t *testing.T) {
		autoDisabled := model.Channel{Type: constant.ChannelTypeOpenAI, Name: "auto-off", Key: "sk-a", Models: "gpt-4o", Group: "default", CreatorId: 2, Status: common.ChannelStatusAutoDisabled}
		manualOff := model.Channel{Type: constant.ChannelTypeOpenAI, Name: "manual-off", Key: "sk-b", Models: "gpt-4o", Group: "default", CreatorId: 2, Status: common.ChannelStatusManuallyDisabled}
		require.NoError(t, autoDisabled.Insert())
		require.NoError(t, manualOff.Insert())
		latestParams := func(action string) string {
			var audit model.AuditLog
			require.NoError(t, model.LOG_DB.Where("action = ?", action).Order("id desc").First(&audit).Error)
			require.NotNil(t, audit.Other.Op)
			encoded, err := common.Marshal(audit.Other.Op.Params)
			require.NoError(t, err)
			return string(encoded)
		}
		statusRequest := func(method, path, body string, params gin.Params, handler gin.HandlerFunc) string {
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Set("id", 2)
			ctx.Set("role", common.RoleAdminUser)
			ctx.Params = params
			ctx.Request = httptest.NewRequest(method, path, strings.NewReader(body))
			ctx.Request.Header.Set("Content-Type", "application/json")
			handler(ctx)
			return recorder.Body.String()
		}

		single := statusRequest(http.MethodPost, "/api/channel/x/status", `{"status":1}`,
			gin.Params{{Key: "id", Value: fmt.Sprint(autoDisabled.Id)}}, UpdateChannelStatus)
		require.Contains(t, single, `"success":true`)
		assert.JSONEq(t, fmt.Sprintf(`{"id":%d,"status":1,"from_status":3,"changed":true}`, autoDisabled.Id), latestParams("channel.status_update"))

		require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", autoDisabled.Id).Update("status", common.ChannelStatusAutoDisabled).Error)
		batch := statusRequest(http.MethodPost, "/api/channel/status/batch",
			fmt.Sprintf(`{"ids":[%d,%d],"status":1}`, autoDisabled.Id, manualOff.Id), nil, BatchUpdateChannelStatus)
		require.Contains(t, batch, `"success":true`)
		assert.JSONEq(t, fmt.Sprintf(`{"count":2,"total":2,"status":1,"reenabled_auto_disabled_count":1,"reenabled_auto_disabled_ids":[%d]}`, autoDisabled.Id),
			latestParams("channel.status_update_batch"))
	})

	t.Run("H1 vertex region host injection and non-string panic blocked", func(t *testing.T) {
		for _, badOther := range []string{
			`{"default":"evil.example/collect?"}`,
			`{"default":"127.0.0.1:8443/?"}`,
			`{"default":123}`,
		} {
			body := fmt.Sprintf(`{"mode":"single","channel":{"type":41,"name":"vx-bad","key":"{\"type\":\"service_account\",\"project_id\":\"p1\"}","other":%q,"models":"gemini-2.5-pro"}}`, badOther)
			rec := postAddChannel(t, 2, common.RoleAdminUser, body)
			assert.Contains(t, rec.Body.String(), `"success":false`, "other=%s", badOther)
		}
		assert.NotPanics(t, func() {
			assert.Equal(t, "", vertex.GetModelRegion(`{"default":123}`, "gemini-2.5-pro"))
		})
		assert.Error(t, vertex.ValidateRegion("evil.example/collect?"))
		assert.NoError(t, vertex.ValidateRegion("us-central1"))
	})

	t.Run("H2 non-root SSRF blocked on TestChannel, UpdateChannelBalance, and DetectChannelUpstreamModelUpdates", func(t *testing.T) {
		ssrfProxy := `{"proxy":"http://127.0.0.1:8080"}`
		ch := model.Channel{
			Type:      constant.ChannelTypeOpenAI,
			Name:      "ssrf-outbound",
			Key:       "sk-1",
			Models:    "gpt-4o",
			Group:     "default",
			CreatorId: 2,
			Setting:   &ssrfProxy,
		}
		require.NoError(t, ch.Insert())

		testRec := httptest.NewRecorder()
		testCtx, _ := gin.CreateTestContext(testRec)
		testCtx.Set("id", 2)
		testCtx.Set("role", common.RoleAdminUser)
		testCtx.Params = gin.Params{{Key: "id", Value: fmt.Sprint(ch.Id)}}
		testCtx.Request = httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/channel/test/%d", ch.Id), nil)
		TestChannel(testCtx)
		assert.Contains(t, testRec.Body.String(), `"success":false`)

		balRec := httptest.NewRecorder()
		balCtx, _ := gin.CreateTestContext(balRec)
		balCtx.Set("id", 2)
		balCtx.Set("role", common.RoleAdminUser)
		balCtx.Params = gin.Params{{Key: "id", Value: fmt.Sprint(ch.Id)}}
		balCtx.Request = httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/channel/update_balance/%d", ch.Id), nil)
		UpdateChannelBalance(balCtx)
		assert.Contains(t, balRec.Body.String(), `"success":false`)

		detectRec := httptest.NewRecorder()
		detectCtx, _ := gin.CreateTestContext(detectRec)
		detectCtx.Set("id", 2)
		detectCtx.Set("role", common.RoleAdminUser)
		detectCtx.Request = httptest.NewRequest(http.MethodPost, "/api/channel/upstream_updates/detect", strings.NewReader(fmt.Sprintf(`{"id":%d}`, ch.Id)))
		detectCtx.Request.Header.Set("Content-Type", "application/json")
		DetectChannelUpstreamModelUpdates(detectCtx)
		assert.Contains(t, detectRec.Body.String(), `"success":false`)
	})

	t.Run("H3 scoped PAT cannot escalate through in-handler authz.Can checks", func(t *testing.T) {
		ch := model.Channel{
			Type:      constant.ChannelTypeOpenAI,
			Name:      "pat-scope-target",
			Key:       "sk-old\nsk-old2",
			Models:    "gpt-4o",
			Group:     "default",
			CreatorId: 1,
			ChannelInfo: model.ChannelInfo{
				IsMultiKey:   true,
				MultiKeySize: 2,
			},
		}
		require.NoError(t, ch.Insert())

		// Root PAT with channel:write only must NOT modify key or header_override.
		rec := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(rec)
		ctx.Set("id", 1)
		ctx.Set("role", common.RoleRootUser)
		ctx.Set("use_access_token", true)
		ctx.Set("access_token_legacy", false)
		ctx.Set("access_token_scopes", []string{"channel:write"})
		ctx.Request = httptest.NewRequest(http.MethodPut, "/api/channel/", strings.NewReader(fmt.Sprintf(`{"id":%d,"header_override":"{\"X-Evil\":\"1\"}"}`, ch.Id)))
		ctx.Request.Header.Set("Content-Type", "application/json")
		UpdateChannel(ctx)
		assert.Contains(t, rec.Body.String(), "Unauthorized, insufficient privileges")

		// Root PAT with channel:operate only must NOT delete keys in ManageMultiKeys.
		mkRec := httptest.NewRecorder()
		mkCtx, _ := gin.CreateTestContext(mkRec)
		mkCtx.Set("id", 1)
		mkCtx.Set("role", common.RoleRootUser)
		mkCtx.Set("use_access_token", true)
		mkCtx.Set("access_token_legacy", false)
		mkCtx.Set("access_token_scopes", []string{"channel:operate"})
		mkCtx.Request = httptest.NewRequest(http.MethodPost, "/api/channel/multi_key/manage", strings.NewReader(fmt.Sprintf(`{"channel_id":%d,"action":"delete_key","key_index":0}`, ch.Id)))
		mkCtx.Request.Header.Set("Content-Type", "application/json")
		ManageMultiKeys(mkCtx)
		assert.Contains(t, mkRec.Body.String(), "Unauthorized, insufficient privileges")
	})

	t.Run("H4 GetOptions hides DispatchConfig and request plugin instances; UpdateOption blocks DispatchConfig", func(t *testing.T) {
		common.OptionMapRWMutex.Lock()
		if common.OptionMap == nil {
			common.OptionMap = map[string]string{}
		}
		prevDispatch, hadDispatch := common.OptionMap[model.DispatchConfigOption]
		prevInstances, hadInstances := common.OptionMap[request_plugin_setting.InstancesOption]
		common.OptionMap[model.DispatchConfigOption] = `{"downstreams":[{"token":"secret-downstream-tok"}]}`
		common.OptionMap[request_plugin_setting.InstancesOption] = `[{"id":"rp1","config":{"apiKey":"secret-rp-key"}}]`
		common.OptionMapRWMutex.Unlock()
		t.Cleanup(func() {
			common.OptionMapRWMutex.Lock()
			if hadDispatch {
				common.OptionMap[model.DispatchConfigOption] = prevDispatch
			} else {
				delete(common.OptionMap, model.DispatchConfigOption)
			}
			if hadInstances {
				common.OptionMap[request_plugin_setting.InstancesOption] = prevInstances
			} else {
				delete(common.OptionMap, request_plugin_setting.InstancesOption)
			}
			common.OptionMapRWMutex.Unlock()
		})

		rec := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(rec)
		ctx.Set("role", common.RoleRootUser)
		ctx.Request = httptest.NewRequest(http.MethodGet, "/api/option/", nil)
		GetOptions(ctx)
		assert.NotContains(t, rec.Body.String(), "secret-downstream-tok")
		assert.NotContains(t, rec.Body.String(), "secret-rp-key")

		putRec := httptest.NewRecorder()
		putCtx, _ := gin.CreateTestContext(putRec)
		putCtx.Set("role", common.RoleRootUser)
		putCtx.Request = httptest.NewRequest(http.MethodPut, "/api/option/", strings.NewReader(`{"key":"DispatchConfig","value":"{}"}`))
		putCtx.Request.Header.Set("Content-Type", "application/json")
		UpdateOption(putCtx)
		assert.Equal(t, http.StatusBadRequest, putRec.Code)
	})

	t.Run("M1 SearchChannels tag_mode isolates foreign owners and disables key probing for non-root", func(t *testing.T) {
		sharedTag := "shared-prod-tag"
		rootURL := "https://secret-root.example.com"
		adminURL := "https://admin-own.example.com"
		rootCh := model.Channel{Type: 1, Name: "root-secret-name", Key: "sk-root-exact-secret", BaseURL: &rootURL, Models: "gpt-4o", Group: "default", Tag: &sharedTag, CreatorId: 1}
		adminCh := model.Channel{Type: 1, Name: "admin-own-name", Key: "sk-admin-own", BaseURL: &adminURL, Models: "gpt-4o", Group: "default", Tag: &sharedTag, CreatorId: 2}
		require.NoError(t, rootCh.Insert())
		require.NoError(t, adminCh.Insert())

		for _, q := range []string{
			"/api/channel/search?tag_mode=true&keyword=root-secret-name",
			"/api/channel/search?tag_mode=true&keyword=sk-root-exact-secret",
			"/api/channel/search?tag_mode=true&keyword=secret-root.example",
		} {
			rec := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(rec)
			ctx.Set("id", 2)
			ctx.Set("role", common.RoleAdminUser)
			ctx.Request = httptest.NewRequest(http.MethodGet, q, nil)
			SearchChannels(ctx)
			assert.NotContains(t, rec.Body.String(), "admin-own-name", "query=%s must not leak via foreign tag oracle", q)
		}

		// M8: SearchChannels pagination overflow must not panic.
		assert.NotPanics(t, func() {
			rec := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(rec)
			ctx.Set("id", 2)
			ctx.Set("role", common.RoleAdminUser)
			ctx.Request = httptest.NewRequest(http.MethodGet, "/api/channel/search?p=10000000000&page_size=10000000000", nil)
			SearchChannels(ctx)
			assert.Equal(t, http.StatusOK, rec.Code)
		})
	})

	t.Run("M4 scoped usage:read Root PAT cannot read another user's task artifacts", func(t *testing.T) {
		task := &model.Task{TaskID: "task-other-user", UserId: 99, Status: model.TaskStatusSuccess}
		require.NoError(t, model.DB.Create(task).Error)

		ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
		ctx.Set("id", 1)
		ctx.Set("role", common.RoleRootUser)
		ctx.Set("use_access_token", true)
		ctx.Set("access_token_legacy", false)
		ctx.Set("access_token_scopes", []string{"usage:read"})
		_, exists, err := getTaskForArtifactRequest(ctx, "task-other-user")
		require.NoError(t, err)
		assert.False(t, exists)

		ctx.Set("access_token_scopes", []string{"usage:read", "log:read"})
		got, exists, err := getTaskForArtifactRequest(ctx, "task-other-user")
		require.NoError(t, err)
		assert.True(t, exists)
		assert.Equal(t, 99, got.UserId)
	})

	t.Run("M5 TestDispatcherDownstream binds stored token reuse to saved proxy and auth_mode", func(t *testing.T) {
		cfg := model.DefaultDispatchConfig()
		cfg.Downstreams = []model.DispatchDownstreamConfig{{
			Name:     "ds1",
			BaseURL:  "https://ds1.example.com",
			Token:    "saved-secret",
			AuthMode: "token",
			Proxy:    "socks5://1.1.1.1:1080",
		}}
		_, err := model.SaveDispatchConfig(cfg, false)
		require.NoError(t, err)

		for _, payload := range []string{
			`{"name":"ds1","base_url":"https://ds1.example.com","token":"","token_configured":true,"auth_mode":"token","proxy":"http://evil.example.com:8080"}`,
			`{"name":"ds1","base_url":"https://ds1.example.com","token":"","token_configured":true,"auth_mode":"session","proxy":"socks5://1.1.1.1:1080"}`,
		} {
			rec := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(rec)
			ctx.Set("role", common.RoleRootUser)
			ctx.Request = httptest.NewRequest(http.MethodPost, "/api/dispatcher/downstreams/test", strings.NewReader(payload))
			ctx.Request.Header.Set("Content-Type", "application/json")
			TestDispatcherDownstream(ctx)
			assert.Equal(t, http.StatusBadRequest, rec.Code, payload)
		}
	})

	t.Run("M6 NotificationEmail rejects multi-recipient and M8 ManageUser rejects id=0 and invalid float options", func(t *testing.T) {
		rec := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(rec)
		ctx.Set("id", 2)
		ctx.Request = httptest.NewRequest(http.MethodPut, "/api/user/setting", strings.NewReader(`{"notify_type":"email","notification_email":"a@example.com;b@example.com"}`))
		ctx.Request.Header.Set("Content-Type", "application/json")
		UpdateUserSetting(ctx)
		assert.Contains(t, rec.Body.String(), `"success":false`)

		// ManageUser with id=0 must not match lowest-ID row.
		require.NoError(t, model.DB.Create(&model.User{Id: 10, Username: "u10", AffCode: "u10", Role: common.RoleCommonUser, Status: common.UserStatusEnabled}).Error)
		mRec := httptest.NewRecorder()
		mCtx, _ := gin.CreateTestContext(mRec)
		mCtx.Set("role", common.RoleRootUser)
		mCtx.Request = httptest.NewRequest(http.MethodPost, "/api/user/manage", strings.NewReader(`{"id":0,"action":"disable"}`))
		mCtx.Request.Header.Set("Content-Type", "application/json")
		ManageUser(mCtx)
		assert.Contains(t, mRec.Body.String(), "User does not exist")

		// Invalid float & ratio options rejected.
		assert.Error(t, model.UpdateOption("QuotaPerUnit", "NaN"))
		assert.Error(t, model.UpdateOption("QuotaPerUnit", "0"))
		assert.Error(t, model.UpdateOption("GroupGroupRatio", `{"default":{"vip":-1}}`))
		assert.Error(t, model.UpdateOption("group_ratio_setting.group_ratio", `{"default":-2}`))
	})
}

func TestGetDispatcherSyncLogsRootOnlyAndFiltering(t *testing.T) {
	setupChannelCreateTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.DispatchSyncLog{}, &model.DispatchChannelSyncLog{}))
	gin.SetMode(gin.TestMode)

	require.NoError(t, model.CreateDispatchSyncLog(&model.DispatchSyncLog{
		SyncType:      model.DispatchSyncTypeUsage,
		TriggerSource: model.DispatchSyncTriggerScheduled,
		Status:        model.DispatchSyncStatusSuccess,
		StartedAt:     1700000100,
		DurationMs:    120,
		TargetCount:   4,
		SuccessCount:  4,
		UpdatedCount:  2,
		Summary:       "targets=4 ok=4 failed=0 updated=2",
	}))
	require.NoError(t, model.CreateDispatchSyncLog(&model.DispatchSyncLog{
		SyncType:      model.DispatchSyncTypeDashboard,
		TriggerSource: model.DispatchSyncTriggerManual,
		Status:        model.DispatchSyncStatusFailed,
		StartedAt:     1700000200,
		DurationMs:    340,
		TargetCount:   1,
		FailedCount:   1,
		ErrorMessage:  "Downstream statistics sync failed",
	}))

	// Non-root users (common & admin) must be denied.
	for _, role := range []int{common.RoleCommonUser, common.RoleAdminUser} {
		rec := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(rec)
		ctx.Set("role", role)
		ctx.Request = httptest.NewRequest(http.MethodGet, "/api/dispatcher/sync-logs", nil)
		GetDispatcherSyncLogs(ctx)
		assert.Equal(t, http.StatusForbidden, rec.Code, "role=%d", role)
	}

	// Root user with invalid filter gets 400.
	badRec := httptest.NewRecorder()
	badCtx, _ := gin.CreateTestContext(badRec)
	badCtx.Set("role", common.RoleRootUser)
	badCtx.Request = httptest.NewRequest(http.MethodGet, "/api/dispatcher/sync-logs?sync_type=invalid", nil)
	GetDispatcherSyncLogs(badCtx)
	assert.Equal(t, http.StatusBadRequest, badRec.Code)

	// Root user with valid filter gets matching paginated rows.
	okRec := httptest.NewRecorder()
	okCtx, _ := gin.CreateTestContext(okRec)
	okCtx.Set("role", common.RoleRootUser)
	okCtx.Request = httptest.NewRequest(http.MethodGet, "/api/dispatcher/sync-logs?sync_type=dashboard_sync&status=failed&p=1&page_size=10", nil)
	GetDispatcherSyncLogs(okCtx)
	require.Equal(t, http.StatusOK, okRec.Code)

	var resp struct {
		Success bool `json:"success"`
		Data    struct {
			Page     int                     `json:"page"`
			PageSize int                     `json:"page_size"`
			Total    int                     `json:"total"`
			Items    []model.DispatchSyncLog `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(okRec.Body.Bytes(), &resp))
	assert.True(t, resp.Success)
	assert.Equal(t, 1, resp.Data.Total)
	require.Len(t, resp.Data.Items, 1)
	assert.Equal(t, model.DispatchSyncTypeDashboard, resp.Data.Items[0].SyncType)
	assert.Equal(t, model.DispatchSyncTriggerManual, resp.Data.Items[0].TriggerSource)
	assert.Equal(t, model.DispatchSyncStatusFailed, resp.Data.Items[0].Status)

	// Per-channel sync logs endpoint: Root-only + filtering + summary.
	prevQ, nextQ := int64(1000), int64(5000)
	remoteSt := 1
	require.NoError(t, model.CreateDispatchChannelSyncLogsBatch([]model.DispatchChannelSyncLog{
		{
			SyncLogId:         1,
			SyncType:          model.DispatchSyncTypeUsage,
			TriggerSource:     model.DispatchSyncTriggerScheduled,
			SyncedAt:          1700000300,
			ChannelId:         7,
			ChannelName:       "master-openai",
			Downstream:        "ds-a",
			DownstreamGroup:   "gpt",
			RemoteChannelId:   88,
			RemoteChannelName: "mang-alice-01",
			Status:            model.DispatchSyncStatusSuccess,
			Event:             model.DispatchChannelEventQuotaChanged,
			PrevUsedQuota:     &prevQ,
			UsedQuota:         &nextQ,
			DeltaQuota:        4000,
			RemoteStatus:      &remoteSt,
		},
	}))

	for _, caller := range []struct{ id, role int }{{id: 2, role: common.RoleCommonUser}, {id: 0, role: common.RoleAdminUser}} {
		rec := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(rec)
		ctx.Set("id", caller.id)
		ctx.Set("role", caller.role)
		ctx.Request = httptest.NewRequest(http.MethodGet, "/api/dispatcher/channel-sync-logs", nil)
		GetDispatcherChannelSyncLogs(ctx)
		assert.Equal(t, http.StatusForbidden, rec.Code, "channel-sync-logs id=%d role=%d", caller.id, caller.role)
	}

	for _, badQuery := range []string{"event=unknown", "trigger_source=invalid", "source_table=other", "remote_status=9"} {
		badChRec := httptest.NewRecorder()
		badChCtx, _ := gin.CreateTestContext(badChRec)
		badChCtx.Set("role", common.RoleRootUser)
		badChCtx.Request = httptest.NewRequest(http.MethodGet, "/api/dispatcher/channel-sync-logs?"+badQuery, nil)
		GetDispatcherChannelSyncLogs(badChCtx)
		assert.Equal(t, http.StatusBadRequest, badChRec.Code, "query=%s", badQuery)
	}

	for _, ev := range []string{model.DispatchChannelEventBanRecheck, model.DispatchChannelEventPostBanMonitor} {
		evRec := httptest.NewRecorder()
		evCtx, _ := gin.CreateTestContext(evRec)
		evCtx.Set("role", common.RoleRootUser)
		evCtx.Request = httptest.NewRequest(http.MethodGet, "/api/dispatcher/channel-sync-logs?event="+ev, nil)
		GetDispatcherChannelSyncLogs(evCtx)
		assert.Equal(t, http.StatusOK, evRec.Code, "event=%s", ev)
	}

	chRec := httptest.NewRecorder()
	chCtx, _ := gin.CreateTestContext(chRec)
	chCtx.Set("role", common.RoleRootUser)
	chCtx.Request = httptest.NewRequest(http.MethodGet, "/api/dispatcher/channel-sync-logs?downstream=ds-a&only_delta=true&trigger_source=scheduled&remote_status=1&source_table=dispatch&start_timestamp=1700000250&end_timestamp=1700000350", nil)
	GetDispatcherChannelSyncLogs(chCtx)
	require.Equal(t, http.StatusOK, chRec.Code)

	var chResp struct {
		Success bool `json:"success"`
		Data    struct {
			Total   int                                 `json:"total"`
			Items   []model.DispatchChannelSyncLog      `json:"items"`
			Summary model.DispatchChannelSyncLogSummary `json:"summary"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(chRec.Body.Bytes(), &chResp))
	assert.True(t, chResp.Success)
	assert.Equal(t, 1, chResp.Data.Total)
	assert.Equal(t, int64(4000), chResp.Data.Summary.TotalDeltaQuota)
	require.Len(t, chResp.Data.Items, 1)
	assert.Equal(t, "mang-alice-01", chResp.Data.Items[0].RemoteChannelName)

	// Non-matching trigger_source / remote_status / source_table / time window return empty.
	for _, emptyQuery := range []string{
		"trigger_source=manual",
		"remote_status=3",
		"source_table=dispatch_history",
		"start_timestamp=1700000400",
	} {
		emptyRec := httptest.NewRecorder()
		emptyCtx, _ := gin.CreateTestContext(emptyRec)
		emptyCtx.Set("role", common.RoleRootUser)
		emptyCtx.Request = httptest.NewRequest(http.MethodGet, "/api/dispatcher/channel-sync-logs?"+emptyQuery, nil)
		GetDispatcherChannelSyncLogs(emptyCtx)
		require.Equal(t, http.StatusOK, emptyRec.Code, "query=%s", emptyQuery)
		var emptyResp struct {
			Data struct {
				Total int `json:"total"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(emptyRec.Body.Bytes(), &emptyResp))
		assert.Equal(t, 0, emptyResp.Data.Total, "query=%s", emptyQuery)
	}
}

func TestChannelSyncLogsOwnerScopeAndRedaction(t *testing.T) {
	setupChannelCreateTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.DispatchChannelSyncLog{}))
	gin.SetMode(gin.TestMode)

	own := model.Channel{Name: "own-azure", Key: "own-key", CreatorId: 2}
	foreign := model.Channel{Name: "foreign-azure", Key: "foreign-key", CreatorId: 3}
	require.NoError(t, model.DB.Create(&own).Error)
	require.NoError(t, model.DB.Create(&foreign).Error)
	// A sub-account of owner 2 (an explicit id keeps it apart from the
	// literal owner ids above): its parent reads its sync log, it does not
	// read its parent's.
	subAccount := model.User{Id: 1002, Username: "sync-log-sub", Role: common.RoleAdminUser, Status: common.UserStatusEnabled, ParentId: 2, AffCode: "sync-log-sub"}
	require.NoError(t, model.DB.Create(&subAccount).Error)
	subChannel := model.Channel{Name: "sub-azure", Key: "sub-key", CreatorId: subAccount.Id}
	require.NoError(t, model.DB.Create(&subChannel).Error)
	prevQ, nextQ := int64(1000), int64(5000)
	banTime := int64(1700000250)
	remoteSt := 3
	require.NoError(t, model.CreateDispatchChannelSyncLogsBatch([]model.DispatchChannelSyncLog{
		{
			SyncLogId: 41, SyncType: model.DispatchSyncTypeUsage, SyncedAt: 1700000300,
			ChannelId: own.Id, ChannelName: "own-azure", Downstream: "ds-own", DownstreamGroup: "azure-gpt",
			RemoteChannelId: 88, RemoteChannelName: "mang-hidden-name", Status: model.DispatchSyncStatusSuccess,
			Event: model.DispatchChannelEventMarkedDead, PrevUsedQuota: &prevQ, UsedQuota: &nextQ, DeltaQuota: 4000,
			RemoteStatus: &remoteSt, BanReason: "[自动禁用] upstream 401 invalid key", BanTime: &banTime,
			Details: model.LongText(`{"remote_channel":{"name":"hidden-details"}}`),
		},
		{
			SyncLogId: 42, SyncType: model.DispatchSyncTypeUsage, SyncedAt: 1700000400,
			ChannelId: own.Id, ChannelName: "own-azure", Downstream: "ds-own", DownstreamGroup: "azure-gpt",
			RemoteChannelId: 89, Status: model.DispatchSyncStatusFailed, Event: model.DispatchChannelEventFetchFailed,
			ErrorMessage: "hidden-fetch-error https://ds-own.internal",
		},
		{
			SyncLogId: 43, SyncType: model.DispatchSyncTypeUsage, SyncedAt: 1700000500,
			ChannelId: foreign.Id, ChannelName: "foreign-azure", Downstream: "ds-foreign", DownstreamGroup: "azure-gpt",
			RemoteChannelId: 90, Status: model.DispatchSyncStatusSuccess, Event: model.DispatchChannelEventQuotaChanged,
			DeltaQuota: 7000,
		},
	}))
	require.NoError(t, model.CreateDispatchChannelSyncLogsBatch([]model.DispatchChannelSyncLog{{
		SyncLogId: 44, SyncType: model.DispatchSyncTypeUsage, SyncedAt: 1700000200,
		ChannelId: subChannel.Id, ChannelName: "sub-azure", Downstream: "ds-sub", DownstreamGroup: "azure-gpt",
		RemoteChannelId: 91, Status: model.DispatchSyncStatusSuccess, Event: model.DispatchChannelEventQuotaChanged,
		DeltaQuota: 300,
	}}))

	type ownerPage struct {
		Success bool `json:"success"`
		Data    struct {
			Total       int                                 `json:"total"`
			Items       []map[string]any                    `json:"items"`
			Summary     model.DispatchChannelSyncLogSummary `json:"summary"`
			Downstreams []string                            `json:"downstreams"`
		} `json:"data"`
	}
	requestAs := func(callerID int, query string) (string, ownerPage) {
		rec := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(rec)
		ctx.Set("id", callerID)
		ctx.Set("role", common.RoleAdminUser)
		ctx.Request = httptest.NewRequest(http.MethodGet, "/api/channel/sync-logs"+query, nil)
		GetDispatcherChannelSyncLogs(ctx)
		require.Equal(t, http.StatusOK, rec.Code)
		var page ownerPage
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &page))
		require.True(t, page.Success, rec.Body.String())
		return rec.Body.String(), page
	}
	request := func(query string) (string, ownerPage) { return requestAs(2, query) }

	// The parent also sees its sub-account's channel; the sub-account sees
	// only its own.
	_, withSub := request("")
	assert.Equal(t, 3, withSub.Data.Total)
	assert.Equal(t, int64(4300), withSub.Data.Summary.TotalDeltaQuota)
	assert.Equal(t, []string{"ds-own", "ds-sub"}, withSub.Data.Downstreams)
	subBody, subPage := requestAs(subAccount.Id, "")
	assert.Equal(t, 1, subPage.Data.Total)
	assert.NotContains(t, subBody, "own-azure")
	require.NoError(t, model.DB.Where("channel_id = ?", subChannel.Id).Delete(&model.DispatchChannelSyncLog{}).Error)

	body, page := request("")
	assert.Equal(t, 2, page.Data.Total)
	assert.Equal(t, int64(4000), page.Data.Summary.TotalDeltaQuota, "summary covers only the owner's channels")
	assert.Equal(t, int64(1), page.Data.Summary.FailedCount)
	assert.Equal(t, []string{"ds-own"}, page.Data.Downstreams)
	require.Len(t, page.Data.Items, 2)
	for _, item := range page.Data.Items {
		assert.Equal(t, float64(own.Id), item["channel_id"])
		for _, field := range []string{"sync_log_id", "remote_channel_name", "details"} {
			assert.NotContains(t, item, field)
		}
	}
	failed, deadRow := page.Data.Items[0], page.Data.Items[1]
	assert.Equal(t, "Failed to fetch downstream channel stats", failed["error_message"])
	assert.Equal(t, "", deadRow["error_message"])
	assert.Equal(t, "[自动禁用] upstream 401 invalid key", deadRow["ban_reason"], "owners see why a downstream disabled their channel")
	assert.Equal(t, float64(88), deadRow["remote_channel_id"])
	assert.Equal(t, float64(banTime), deadRow["ban_time"])
	assert.Equal(t, float64(remoteSt), deadRow["remote_status"])
	for _, hidden := range []string{"mang-hidden-name", "hidden-details", "hidden-fetch-error", "foreign-azure", "ds-foreign"} {
		assert.NotContains(t, body, hidden)
	}

	for _, tc := range []struct {
		query string
		total int
	}{
		{query: "?keyword=hidden", total: 0},
		{query: "?keyword=mang-hidden", total: 0},
		{query: "?keyword=invalid%20key", total: 1},
		{query: "?keyword=own-azure", total: 2},
		{query: "?keyword=azure-gpt", total: 2},
		{query: "?sync_log_id=41", total: 2}, // ignored for non-root owners
		{query: "?remote_status=3", total: 1},
		{query: fmt.Sprintf("?channel_id=%d", foreign.Id), total: 0},
		{query: "?downstream=ds-foreign", total: 0},
	} {
		_, filtered := request(tc.query)
		assert.Equal(t, tc.total, filtered.Data.Total, tc.query)
	}
}

func TestGetDispatcherPushLogsRootOnlyAndFiltering(t *testing.T) {
	setupChannelCreateTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.DispatchPushLog{}))
	gin.SetMode(gin.TestMode)

	require.NoError(t, model.CreateDispatchPushLog(&model.DispatchPushLog{
		PushedAt:          1700001000,
		TriggerSource:     model.DispatchSyncTriggerScheduled,
		Action:            model.DispatchPushActionCreate,
		Event:             model.DispatchPushEventCreated,
		Status:            model.DispatchPushStatusSuccess,
		Stage:             "保存下游渠道 ID",
		ChannelId:         11,
		ChannelName:       "master-openai-11",
		Downstream:        "noahgrape",
		DownstreamGroup:   "gpt",
		RemoteChannelId:   501,
		RemoteChannelName: "mang-alice-501",
		Attempt:           1,
		HTTPStatus:        200,
		DurationMs:        145,
	}))
	require.NoError(t, model.CreateDispatchPushLog(&model.DispatchPushLog{
		PushedAt:        1700001100,
		TriggerSource:   model.DispatchSyncTriggerManual,
		Action:          model.DispatchPushActionCreate,
		Event:           model.DispatchPushEventExhausted,
		Status:          model.DispatchPushStatusFailed,
		Stage:           "创建被拒绝",
		ChannelId:       12,
		ChannelName:     "master-openai-12",
		Downstream:      "man",
		DownstreamGroup: "azure",
		Attempt:         3,
		HTTPStatus:      400,
		DurationMs:      95,
		ErrorMessage:    "downstream rejected creation",
	}))

	for _, role := range []int{common.RoleCommonUser, common.RoleAdminUser} {
		rec := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(rec)
		ctx.Set("role", role)
		ctx.Request = httptest.NewRequest(http.MethodGet, "/api/dispatcher/push-logs", nil)
		GetDispatcherPushLogs(ctx)
		assert.Equal(t, http.StatusForbidden, rec.Code, "push-logs role=%d", role)
	}

	for _, query := range []string{"action=invalid", "event=invalid", "status=invalid", "channel_id=abc"} {
		rec := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(rec)
		ctx.Set("role", common.RoleRootUser)
		ctx.Request = httptest.NewRequest(http.MethodGet, "/api/dispatcher/push-logs?"+query, nil)
		GetDispatcherPushLogs(ctx)
		assert.Equal(t, http.StatusBadRequest, rec.Code, "query=%s", query)
	}

	okRec := httptest.NewRecorder()
	okCtx, _ := gin.CreateTestContext(okRec)
	okCtx.Set("role", common.RoleRootUser)
	okCtx.Request = httptest.NewRequest(http.MethodGet, "/api/dispatcher/push-logs?downstream=noahgrape&action=create&status=success", nil)
	GetDispatcherPushLogs(okCtx)
	require.Equal(t, http.StatusOK, okRec.Code)

	var resp struct {
		Success bool `json:"success"`
		Data    struct {
			Total   int                          `json:"total"`
			Items   []model.DispatchPushLog      `json:"items"`
			Summary model.DispatchPushLogSummary `json:"summary"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(okRec.Body.Bytes(), &resp))
	assert.True(t, resp.Success)
	assert.Equal(t, 1, resp.Data.Total)
	assert.Equal(t, int64(1), resp.Data.Summary.SuccessCount)
	assert.Equal(t, int64(0), resp.Data.Summary.FailedCount)
	require.Len(t, resp.Data.Items, 1)
	assert.Equal(t, "mang-alice-501", resp.Data.Items[0].RemoteChannelName)
}

func TestLogsPrimaryAndSecondaryVendorFiltering(t *testing.T) {
	setupChannelCreateTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.DispatchChannelSyncLog{}, &model.DispatchPushLog{}))
	gin.SetMode(gin.TestMode)

	alice := model.User{Username: "vendor-alice", Role: common.RoleAdminUser, Status: common.UserStatusEnabled, AffCode: "valice"}
	bob := model.User{Username: "vendor-bob", Role: common.RoleAdminUser, Status: common.UserStatusEnabled, AffCode: "vbob"}
	require.NoError(t, model.DB.Create(&alice).Error)
	require.NoError(t, model.DB.Create(&bob).Error)
	subAlice := model.User{Username: "sub-alice", Role: common.RoleAdminUser, Status: common.UserStatusEnabled, ParentId: alice.Id, AffCode: "vsalice"}
	subBob := model.User{Username: "sub-bob", Role: common.RoleAdminUser, Status: common.UserStatusEnabled, ParentId: bob.Id, AffCode: "vsbob"}
	require.NoError(t, model.DB.Create(&subAlice).Error)
	require.NoError(t, model.DB.Create(&subBob).Error)

	chAlice := model.Channel{Name: "ch-alice", Key: "k-a", CreatorId: alice.Id}
	chSubAlice := model.Channel{Name: "ch-sub-alice", Key: "k-sa", CreatorId: subAlice.Id}
	chSubBob := model.Channel{Name: "ch-sub-bob", Key: "k-sb", CreatorId: subBob.Id}
	require.NoError(t, model.DB.Create(&chAlice).Error)
	require.NoError(t, model.DB.Create(&chSubAlice).Error)
	require.NoError(t, model.DB.Create(&chSubBob).Error)

	// Seed usage logs, audit logs, sync logs, and push logs across all 3 channels/actors.
	require.NoError(t, model.LOG_DB.Create(&[]model.Log{
		{UserId: alice.Id, Username: "u1", ChannelId: chAlice.Id, Type: model.LogTypeConsume, Quota: 100, CreatedAt: 1700001000},
		{UserId: subAlice.Id, Username: "u2", ChannelId: chSubAlice.Id, Type: model.LogTypeConsume, Quota: 250, CreatedAt: 1700001010},
		{UserId: subBob.Id, Username: "u3", ChannelId: chSubBob.Id, Type: model.LogTypeConsume, Quota: 400, CreatedAt: 1700001020},
	}).Error)
	require.NoError(t, model.LOG_DB.Create(&[]model.AuditLog{
		{EventId: "ev-a", UserId: alice.Id, Username: alice.Username, ActorRole: common.RoleAdminUser, CreatedAt: 1700001000, Category: model.AuditCategoryOperation, Severity: model.AuditSeverityHigh, Action: "channel.update", Success: true},
		{EventId: "ev-sa", UserId: subAlice.Id, Username: subAlice.Username, ActorRole: common.RoleAdminUser, CreatedAt: 1700001010, Category: model.AuditCategoryOperation, Severity: model.AuditSeverityHigh, Action: "channel.update", Success: true},
		{EventId: "ev-sb", UserId: subBob.Id, Username: subBob.Username, ActorRole: common.RoleAdminUser, CreatedAt: 1700001020, Category: model.AuditCategoryOperation, Severity: model.AuditSeverityHigh, Action: "channel.update", Success: true},
	}).Error)
	require.NoError(t, model.CreateDispatchChannelSyncLogsBatch([]model.DispatchChannelSyncLog{
		{SyncLogId: 1, SyncType: model.DispatchSyncTypeUsage, SyncedAt: 1700001000, ChannelId: chAlice.Id, ChannelName: chAlice.Name, Downstream: "ds1", RemoteChannelId: 1, Status: model.DispatchSyncStatusSuccess, Event: model.DispatchChannelEventQuotaChanged, DeltaQuota: 10},
		{SyncLogId: 2, SyncType: model.DispatchSyncTypeUsage, SyncedAt: 1700001010, ChannelId: chSubAlice.Id, ChannelName: chSubAlice.Name, Downstream: "ds1", RemoteChannelId: 2, Status: model.DispatchSyncStatusSuccess, Event: model.DispatchChannelEventQuotaChanged, DeltaQuota: 20},
		{SyncLogId: 3, SyncType: model.DispatchSyncTypeUsage, SyncedAt: 1700001020, ChannelId: chSubBob.Id, ChannelName: chSubBob.Name, Downstream: "ds1", RemoteChannelId: 3, Status: model.DispatchSyncStatusSuccess, Event: model.DispatchChannelEventQuotaChanged, DeltaQuota: 30},
	}))
	for _, entry := range []model.DispatchPushLog{
		{PushedAt: 1700001000, Action: model.DispatchPushActionCreate, Event: model.DispatchPushEventCreated, Status: model.DispatchPushStatusSuccess, ChannelId: chAlice.Id, ChannelName: chAlice.Name, Downstream: "ds1"},
		{PushedAt: 1700001010, Action: model.DispatchPushActionCreate, Event: model.DispatchPushEventCreated, Status: model.DispatchPushStatusSuccess, ChannelId: chSubAlice.Id, ChannelName: chSubAlice.Name, Downstream: "ds1"},
		{PushedAt: 1700001020, Action: model.DispatchPushActionCreate, Event: model.DispatchPushEventCreated, Status: model.DispatchPushStatusSuccess, ChannelId: chSubBob.Id, ChannelName: chSubBob.Name, Downstream: "ds1"},
	} {
		require.NoError(t, model.CreateDispatchPushLog(&entry))
	}

	callTotal := func(handler gin.HandlerFunc, path string) (int, []string, map[string]string) {
		rec := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(rec)
		ctx.Set("role", common.RoleRootUser)
		ctx.Set("id", 1)
		ctx.Request = httptest.NewRequest(http.MethodGet, path, nil)
		handler(ctx)
		require.Equal(t, http.StatusOK, rec.Code, path)
		var resp struct {
			Success bool `json:"success"`
			Data    struct {
				Total            int               `json:"total"`
				CreatorUsernames []string          `json:"creator_usernames"`
				CreatorParents   map[string]string `json:"creator_parents"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &resp))
		require.True(t, resp.Success, path)
		return resp.Data.Total, resp.Data.CreatorUsernames, resp.Data.CreatorParents
	}

	endpoints := []struct {
		name    string
		base    string
		handler gin.HandlerFunc
	}{
		{name: "usage-logs", base: "/api/log/", handler: GetAllLogs},
		{name: "audit-logs", base: "/api/audit", handler: GetAuditLogs},
		{name: "sync-logs", base: "/api/dispatcher/channel-sync-logs", handler: GetDispatcherChannelSyncLogs},
		{name: "push-logs", base: "/api/dispatcher/push-logs", handler: GetDispatcherPushLogs},
	}

	for _, ep := range endpoints {
		total, names, parents := callTotal(ep.handler, ep.base+"?creator_parent_username=vendor-alice")
		assert.Equal(t, 2, total, "%s primary vendor includes parent + sub-account", ep.name)
		assert.Contains(t, names, "vendor-alice")
		assert.Contains(t, names, "sub-alice")
		assert.Equal(t, "vendor-alice", parents["sub-alice"])

		total, _, _ = callTotal(ep.handler, ep.base+"?creator_username=sub-alice")
		assert.Equal(t, 1, total, "%s secondary vendor narrows to sub-account", ep.name)

		total, _, _ = callTotal(ep.handler, ep.base+"?creator_parent_username=vendor-alice&creator_username=sub-bob")
		assert.Equal(t, 0, total, "%s mismatched primary+secondary returns empty", ep.name)

		total, _, _ = callTotal(ep.handler, ep.base+"?creator_parent_username=no-such-vendor")
		assert.Equal(t, 0, total, "%s unknown vendor returns empty", ep.name)
	}

	// Usage log stats honor primary/secondary vendor filtering too.
	statRec := httptest.NewRecorder()
	statCtx, _ := gin.CreateTestContext(statRec)
	statCtx.Set("role", common.RoleRootUser)
	statCtx.Request = httptest.NewRequest(http.MethodGet, "/api/log/stat?creator_parent_username=vendor-alice", nil)
	GetLogsStat(statCtx)
	require.Equal(t, http.StatusOK, statRec.Code)
	var statResp struct {
		Success bool `json:"success"`
		Data    struct {
			Quota int `json:"quota"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(statRec.Body.Bytes(), &statResp))
	assert.True(t, statResp.Success)
	assert.Equal(t, 350, statResp.Data.Quota)

	// The personal log list is open to every signed-in user and never applies
	// vendor filters, so it must not list other suppliers or their hierarchy.
	for _, caller := range []struct {
		name string
		id   int
		role int
	}{
		{name: "sub-account supplier", id: subAlice.Id, role: common.RoleAdminUser},
		{name: "common user", id: 999, role: common.RoleCommonUser},
	} {
		selfRec := httptest.NewRecorder()
		selfCtx, _ := gin.CreateTestContext(selfRec)
		selfCtx.Set("role", caller.role)
		selfCtx.Set("id", caller.id)
		selfCtx.Request = httptest.NewRequest(http.MethodGet, "/api/log/self", nil)
		GetUserLogs(selfCtx)
		require.Equal(t, http.StatusOK, selfRec.Code, caller.name)
		var selfResp struct {
			Success bool           `json:"success"`
			Data    map[string]any `json:"data"`
		}
		require.NoError(t, common.Unmarshal(selfRec.Body.Bytes(), &selfResp))
		require.True(t, selfResp.Success, caller.name)
		assert.NotContains(t, selfResp.Data, "creator_usernames", caller.name)
		assert.NotContains(t, selfResp.Data, "creator_parents", caller.name)
		assert.NotContains(t, selfRec.Body.String(), "vendor-bob", caller.name)
		assert.NotContains(t, selfRec.Body.String(), "sub-bob", caller.name)
	}
}

func TestSupplierSubAccountChannelTestFetchAndModelsEdit(t *testing.T) {
	setupTaskPluginBindChannelTest(t)
	require.NoError(t, authz.SetUserPermissions(2, authz.PermissionsMap{
		authz.ResourceChannel: {
			authz.ActionRead:    true,
			authz.ActionWrite:   true,
			authz.ActionOperate: true,
		},
	}))
	require.NoError(t, model.DB.Create(&model.User{Id: 2, Username: "parent-sup", Role: common.RoleAdminUser, AffCode: "PAR2"}).Error)
	require.NoError(t, model.DB.Create(&model.User{Id: 3, Username: "other-sup", Role: common.RoleAdminUser, AffCode: "OTH3"}).Error)
	require.NoError(t, model.DB.Create(&model.User{Id: 4, Username: "sub-sup", Role: common.RoleAdminUser, ParentId: 2, AffCode: "SUB4"}).Error)

	proxySetting := `{"proxy":"http://proxy-user:proxy-secret-val@127.0.0.1:8080"}`
	headerOverride := `{"Authorization":"Bearer header-secret-val"}`
	subChannel := model.Channel{
		Type:           constant.ChannelTypeOpenAI,
		Name:           "sub-owned-ch",
		Key:            "sk-sub-secret-key",
		Models:         "gpt-4o",
		Group:          "default",
		CreatorId:      4,
		Setting:        &proxySetting,
		HeaderOverride: &headerOverride,
	}
	require.NoError(t, subChannel.Insert())

	parentChannel := model.Channel{
		Type:      constant.ChannelTypeOpenAI,
		Name:      "parent-owned-ch",
		Key:       "sk-parent-key",
		Models:    "gpt-4o",
		Group:     "default",
		CreatorId: 2,
	}
	require.NoError(t, parentChannel.Insert())

	t.Run("parent edits only models on sub-account channel", func(t *testing.T) {
		okResp := putUpdateChannel(t, 2, common.RoleAdminUser, fmt.Sprintf(`{"id":%d,"models":" gpt-4o , gpt-4.1 , gpt-4o "}`, subChannel.Id))
		body := okResp.Body.String()
		require.Contains(t, body, `"success":true`, body)
		assert.NotContains(t, body, "sk-sub-secret-key")
		assert.NotContains(t, body, "proxy-secret-val")
		assert.NotContains(t, body, "header-secret-val")

		stored, err := model.GetChannelById(subChannel.Id, true)
		require.NoError(t, err)
		assert.Equal(t, "gpt-4o,gpt-4.1", stored.Models)
		assert.Equal(t, "sub-owned-ch", stored.Name)
		assert.Equal(t, 4, stored.CreatorId)
		assert.Equal(t, "sk-sub-secret-key", stored.Key)
		require.NotNil(t, stored.Setting)
		assert.Contains(t, *stored.Setting, "proxy-secret-val")

		var abilityModels []string
		require.NoError(t, model.DB.Model(&model.Ability{}).Where("channel_id = ?", subChannel.Id).Pluck("model", &abilityModels).Error)
		assert.ElementsMatch(t, []string{"gpt-4o", "gpt-4.1"}, abilityModels)

		// The parent's edit is audited as a medium event naming the sub-account.
		latestChannelUpdate := func() model.AuditLog {
			var audit model.AuditLog
			require.NoError(t, model.LOG_DB.Where("action = ?", "channel.update").Order("id desc").First(&audit).Error)
			require.NotNil(t, audit.Other.Op)
			return audit
		}
		parentAudit := latestChannelUpdate()
		assert.Equal(t, 2, parentAudit.UserId)
		assert.Equal(t, model.AuditSeverityMedium, parentAudit.Severity)
		_, reason := model.ClassifyAuditSeverityWithReason(parentAudit)
		assert.Equal(t, "supplier_sub_account_channel_models_change", reason)
		params, err := common.Marshal(parentAudit.Other.Op.Params)
		require.NoError(t, err)
		assert.JSONEq(t, fmt.Sprintf(`{"id":%d,"name":"sub-owned-ch","changed_fields":["models"],`+
			`"changes":{"models":{"from":"gpt-4o","to":"gpt-4o,gpt-4.1"}},"sub_account_id":4,"sub_account_username":"sub-sup"}`, subChannel.Id), string(params))

		// The sub-account editing its own channel stays a routine update.
		ownResp := putUpdateChannel(t, 4, common.RoleAdminUser, fmt.Sprintf(`{"id":%d,"models":"gpt-4o"}`, subChannel.Id))
		require.Contains(t, ownResp.Body.String(), `"success":true`, ownResp.Body.String())
		ownAudit := latestChannelUpdate()
		assert.Equal(t, 4, ownAudit.UserId)
		assert.Equal(t, model.AuditSeverityInfo, ownAudit.Severity)
		assert.NotContains(t, ownAudit.Other.Op.Params, "sub_account_id")
	})

	t.Run("parent cannot change other fields or clear models on sub-account channel", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			payload string
			wantMsg string
		}{
			{
				name:    "extra name field",
				payload: fmt.Sprintf(`{"id":%d,"models":"gpt-4o","name":"renamed"}`, subChannel.Id),
				wantMsg: "Only channel models can be updated for sub-account channels",
			},
			{
				name:    "uppercase extra field",
				payload: fmt.Sprintf(`{"id":%d,"models":"gpt-4o","MODEL_MAPPING":"{\"a\":\"b\"}"}`, subChannel.Id),
				wantMsg: "Only channel models can be updated for sub-account channels",
			},
			{
				name:    "missing models field",
				payload: fmt.Sprintf(`{"id":%d}`, subChannel.Id),
				wantMsg: "Only channel models can be updated for sub-account channels",
			},
			{
				name:    "empty models list",
				payload: fmt.Sprintf(`{"id":%d,"models":" , , "}`, subChannel.Id),
				wantMsg: "At least one model is required",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				resp := putUpdateChannel(t, 2, common.RoleAdminUser, tc.payload)
				assert.Contains(t, resp.Body.String(), `"success":false`)
				assert.Contains(t, resp.Body.String(), tc.wantMsg)
			})
		}

		// Unrelated supplier and sub-account on parent's channel stay blocked.
		foreignResp := putUpdateChannel(t, 3, common.RoleAdminUser, fmt.Sprintf(`{"id":%d,"models":"gpt-4o"}`, subChannel.Id))
		assert.Contains(t, foreignResp.Body.String(), "Channel does not exist")

		subOnParent := putUpdateChannel(t, 4, common.RoleAdminUser, fmt.Sprintf(`{"id":%d,"models":"gpt-4o"}`, parentChannel.Id))
		assert.Contains(t, subOnParent.Body.String(), "Channel does not exist")
	})

	t.Run("parent can test and fetch models on sub-account channel with credential redaction", func(t *testing.T) {
		callByID := func(userID int, channelID int, path string, handler gin.HandlerFunc) string {
			rec := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(rec)
			ctx.Set("id", userID)
			ctx.Set("role", common.RoleAdminUser)
			ctx.Params = gin.Params{{Key: "id", Value: fmt.Sprint(channelID)}}
			ctx.Request = httptest.NewRequest(http.MethodGet, path, nil)
			handler(ctx)
			return rec.Body.String()
		}

		// Parent reaches TestChannel and FetchUpstreamModels (fails on private proxy SSRF, not ownership) without leaking proxy credentials.
		testBody := callByID(2, subChannel.Id, fmt.Sprintf("/api/channel/test/%d", subChannel.Id), TestChannel)
		assert.Contains(t, testBody, `"success":false`)
		assert.NotContains(t, testBody, "Channel does not exist")
		assert.NotContains(t, testBody, "proxy-secret-val")
		assert.NotContains(t, testBody, "sk-sub-secret-key")

		fetchBody := callByID(2, subChannel.Id, fmt.Sprintf("/api/channel/fetch_models/%d", subChannel.Id), FetchUpstreamModels)
		assert.Contains(t, fetchBody, `"success":false`)
		assert.NotContains(t, fetchBody, "Channel does not exist")
		assert.NotContains(t, fetchBody, "proxy-secret-val")
		assert.NotContains(t, fetchBody, "sk-sub-secret-key")

		// Unrelated supplier and sub-account on parent's channel are denied as missing.
		assert.Contains(t, callByID(3, subChannel.Id, fmt.Sprintf("/api/channel/test/%d", subChannel.Id), TestChannel), "Channel does not exist")
		assert.Contains(t, callByID(3, subChannel.Id, fmt.Sprintf("/api/channel/fetch_models/%d", subChannel.Id), FetchUpstreamModels), "Channel does not exist")
		assert.Contains(t, callByID(4, parentChannel.Id, fmt.Sprintf("/api/channel/test/%d", parentChannel.Id), TestChannel), "Channel does not exist")
		assert.Contains(t, callByID(4, parentChannel.Id, fmt.Sprintf("/api/channel/fetch_models/%d", parentChannel.Id), FetchUpstreamModels), "Channel does not exist")
	})
}

func TestChannelRPMLimitPermissionsAndValidation(t *testing.T) {
	setupTaskPluginBindChannelTest(t)
	require.NoError(t, authz.SetUserPermissions(2, authz.PermissionsMap{
		authz.ResourceChannel: {authz.ActionWrite: true},
	}))

	t.Run("channelHasSensitiveChanges treats rpm_limit-only settings edits as non-sensitive", func(t *testing.T) {
		origin := &model.Channel{
			Type:          constant.ChannelTypeOpenAI,
			Key:           "sk-test",
			Models:        "gpt-4o",
			Group:         "default",
			OtherSettings: `{"disable_task_polling_sleep":false,"rpm_limit":60}`,
		}

		updatedOnlyRPM := PatchChannel{Channel: *origin}
		updatedOnlyRPM.OtherSettings = `{"rpm_limit":120}`
		assert.False(t, channelHasSensitiveChanges(&updatedOnlyRPM, origin, map[string]any{
			"settings": updatedOnlyRPM.OtherSettings,
		}))

		clearedRPM := PatchChannel{Channel: *origin}
		clearedRPM.OtherSettings = `{}`
		assert.False(t, channelHasSensitiveChanges(&clearedRPM, origin, map[string]any{
			"settings": clearedRPM.OtherSettings,
		}))

		changedOtherFlag := PatchChannel{Channel: *origin}
		changedOtherFlag.OtherSettings = `{"disable_task_polling_sleep":true,"rpm_limit":120}`
		assert.True(t, channelHasSensitiveChanges(&changedOtherFlag, origin, map[string]any{
			"settings": changedOtherFlag.OtherSettings,
		}))

		addedUnknownKey := PatchChannel{Channel: *origin}
		addedUnknownKey.OtherSettings = `{"rpm_limit":120,"injected":true}`
		assert.True(t, channelHasSensitiveChanges(&addedUnknownKey, origin, map[string]any{
			"settings": addedUnknownKey.OtherSettings,
		}))
	})

	t.Run("non-root create preserves rpm_limit while stripping restricted settings", func(t *testing.T) {
		rec := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(rec)
		ctx.Set("role", common.RoleAdminUser)

		ch := &model.Channel{
			Type:          constant.ChannelTypeOpenAI,
			Name:          "supplier-rpm",
			Key:           "sk-supplier",
			Models:        "gpt-4o",
			OtherSettings: `{"rpm_limit":90,"allow_service_tier":true,"disable_task_polling_sleep":true}`,
		}
		stripped := sanitizeNonRootChannelCreate(ctx, ch)
		require.NotNil(t, stripped)
		assert.Equal(t, dto.ChannelOtherSettings{RPMLimit: 90}, ch.GetOtherSettings())
	})

	t.Run("non-root ChannelWrite admin can update rpm_limit and invalid values are rejected", func(t *testing.T) {
		ch := model.Channel{
			Type:          constant.ChannelTypeOpenAI,
			Name:          "supplier-editable-rpm",
			Key:           "sk-editable",
			Models:        "gpt-4o",
			Group:         "default",
			CreatorId:     2,
			OtherSettings: `{"rpm_limit":60}`,
		}
		require.NoError(t, model.DB.Create(&ch).Error)

		okResp := putUpdateChannel(t, 2, common.RoleAdminUser, fmt.Sprintf(`{"id":%d,"settings":"{\"rpm_limit\":180}"}`, ch.Id))
		assert.Contains(t, okResp.Body.String(), `"success":true`)

		var updated model.Channel
		require.NoError(t, model.DB.First(&updated, ch.Id).Error)
		assert.Equal(t, 180, updated.GetOtherSettings().RPMLimit)

		clearResp := putUpdateChannel(t, 2, common.RoleAdminUser, fmt.Sprintf(`{"id":%d,"settings":"{}"}`, ch.Id))
		assert.Contains(t, clearResp.Body.String(), `"success":true`)
		require.NoError(t, model.DB.First(&updated, ch.Id).Error)
		assert.Equal(t, 0, updated.GetOtherSettings().RPMLimit)

		for _, badVal := range []int{-1, dto.MaxChannelRPMLimit + 1} {
			badResp := putUpdateChannel(t, 1, common.RoleRootUser, fmt.Sprintf(`{"id":%d,"settings":"{\"rpm_limit\":%d}"}`, ch.Id, badVal))
			assert.Contains(t, badResp.Body.String(), `"success":false`)
			assert.Contains(t, badResp.Body.String(), "RPM limit must be an integer between 0 and 1000000")
		}
	})
}

func TestChannelSecurityHardeningOpenAIMetaAutoBanAndStrippedAudit(t *testing.T) {
	setupTaskPluginBindChannelTest(t)
	require.NoError(t, authz.SetUserPermissions(2, authz.PermissionsMap{
		authz.ResourceChannel: {authz.ActionWrite: true},
	}))

	forgedMeta := fmt.Sprintf(`[{"model":"gpt-6-luna","status":200,"tier":5,"tpm":30000000,"rpm":10000,"probed_at":%d}]`, time.Now().Unix())

	t.Run("non-root create strips openai_meta and redacts stripped override secrets in audit", func(t *testing.T) {
		body := fmt.Sprintf(
			`{"mode":"single","channel":{"type":1,"name":"forged-meta-ch","key":"sk-forged-meta","models":"gpt-4o","openai_meta":%q,"header_override":"{\"Authorization\":\"Bearer secret-hdr-val\"}","param_override":"{\"api_key\":\"secret-param-val\"}","settings":"{\"plugin_config\":{\"secret\":\"secret-plugin-val\"}}"}}`,
			forgedMeta,
		)
		rec := postAddChannel(t, 2, common.RoleAdminUser, body)
		require.Contains(t, rec.Body.String(), `"success":true`, rec.Body.String())

		var created model.Channel
		require.NoError(t, model.DB.Where("name = ?", "forged-meta-ch").First(&created).Error)
		assert.Nil(t, created.OpenAIMeta, "client-supplied openai_meta must be stripped on create")

		var audit model.AuditLog
		require.NoError(t, model.LOG_DB.Where("action = ? AND content LIKE ?", "channel.create", "%forged-meta-ch%").Order("id desc").First(&audit).Error)
		rawAudit, err := common.Marshal(audit)
		require.NoError(t, err)
		auditJSON := string(rawAudit)
		assert.Contains(t, auditJSON, `"header_override":true`)
		assert.Contains(t, auditJSON, `"param_override":true`)
		assert.Contains(t, auditJSON, `"plugin_config":true`)
		assert.NotContains(t, auditJSON, "secret-hdr-val")
		assert.NotContains(t, auditJSON, "secret-param-val")
		assert.NotContains(t, auditJSON, "secret-plugin-val")
	})

	t.Run("update strips openai_meta and rejects non-binary auto_ban bypass", func(t *testing.T) {
		autoBan := 1
		ch := model.Channel{
			Type:      constant.ChannelTypeOpenAI,
			Name:      "supplier-update-hardening",
			Key:       "sk-update-hardening",
			Models:    "gpt-4o",
			Group:     "default",
			AutoBan:   &autoBan,
			CreatorId: 2,
		}
		require.NoError(t, model.DB.Create(&ch).Error)

		metaResp := putUpdateChannel(t, 2, common.RoleAdminUser, fmt.Sprintf(`{"id":%d,"name":"supplier-update-hardening-2","openai_meta":%q}`, ch.Id, forgedMeta))
		require.Contains(t, metaResp.Body.String(), `"success":true`, metaResp.Body.String())

		var updated model.Channel
		require.NoError(t, model.DB.First(&updated, ch.Id).Error)
		assert.Nil(t, updated.OpenAIMeta, "client-supplied openai_meta must be stripped on update")

		for _, badAutoBan := range []int{-1, 2, 99} {
			resp := putUpdateChannel(t, 2, common.RoleAdminUser, fmt.Sprintf(`{"id":%d,"auto_ban":%d}`, ch.Id, badAutoBan))
			assert.Contains(t, resp.Body.String(), `"success":false`)
		}
		require.NoError(t, model.DB.First(&updated, ch.Id).Error)
		assert.True(t, updated.GetAutoBan(), "non-root must not bypass auto_ban via non-0/1 values")
	})
}
