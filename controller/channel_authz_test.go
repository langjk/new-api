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

func TestClearChannelReadOnlyFields(t *testing.T) {
	channel := PatchChannel{Channel: model.Channel{
		CreatedTime:        11,
		TestTime:           22,
		ResponseTime:       33,
		Balance:            44.5,
		BalanceUpdatedTime: 55,
		UsedQuota:          66,
		Models:             "gpt-4o",
		Group:              "default",
	}}

	clearChannelReadOnlyFields(&channel, map[string]any{
		"created_time":         channel.CreatedTime,
		"test_time":            channel.TestTime,
		"response_time":        channel.ResponseTime,
		"balance":              channel.Balance,
		"balance_updated_time": channel.BalanceUpdatedTime,
		"used_quota":           channel.UsedQuota,
		"models":               channel.Models,
		"group":                channel.Group,
	})

	assert.Zero(t, channel.CreatedTime)
	assert.Zero(t, channel.TestTime)
	assert.Zero(t, channel.ResponseTime)
	assert.Zero(t, channel.Balance)
	assert.Zero(t, channel.BalanceUpdatedTime)
	assert.Zero(t, channel.UsedQuota)
	assert.Equal(t, "gpt-4o", channel.Models)
	assert.Equal(t, "default", channel.Group)
}

func TestUpdateChannelRejectsStatusField(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(
		http.MethodPut,
		"/api/channel/",
		bytes.NewBufferString(`{"id":1,"status":2}`),
	)
	ctx.Request.Header.Set("Content-Type", "application/json")

	UpdateChannel(ctx)

	require.Equal(t, http.StatusOK, recorder.Code)
	var response struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	assert.False(t, response.Success)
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
				if role < common.RoleRootUser {
					assert.NotContains(t, body, "mang-private-name")
					assert.NotContains(t, body, "future_name")
					assert.NotContains(t, body, "foreign-dispatch")
				} else {
					assert.Contains(t, body, "mang-private-name")
				}
			})
		}
	}
	var saved model.Channel
	require.NoError(t, db.First(&saved, channel.Id).Error)
	assert.Equal(t, dispatchInfo, saved.DispatchInfo, "response redaction must not change stored worker data")
	require.NoError(t, db.AutoMigrate(&model.Log{}, &model.AuditLog{}))
	updated := putUpdateChannel(t, 2, common.RoleAdminUser, fmt.Sprintf(`{"id":%d,"name":"own-dispatch-edited"}`, channel.Id))
	require.Contains(t, updated.Body.String(), `"success":true`)
	assert.NotContains(t, updated.Body.String(), "mang-private-name")
	require.NoError(t, db.First(&saved, channel.Id).Error)
	assert.Equal(t, dispatchInfo, saved.DispatchInfo, "editing must preserve worker data")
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
