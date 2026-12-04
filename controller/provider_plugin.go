package controller

import (
	"errors"
	"io"
	"maps"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
)

// validateStoredPluginDestination keeps a saved key bound to the plugin and
// URL configuration it was created for. Changing an ordinary plugin option
// remains possible, but it must not redirect that key to another service.
func validateStoredPluginDestination(origin, patch *model.Channel) error {
	nextType := patch.Type
	if nextType == 0 {
		nextType = origin.Type
	}
	if origin.Type != constant.ChannelTypeTaskPlugin && nextType != constant.ChannelTypeTaskPlugin {
		return nil
	}
	denied := common.NewMessage("Provider plugin binding and URL configuration cannot be changed after channel creation")
	if nextType != origin.Type {
		return denied
	}
	pluginKey := strings.TrimSpace(origin.GetSetting().TaskPluginKey)
	if patch.Setting != nil && strings.TrimSpace(patch.GetSetting().TaskPluginKey) != pluginKey {
		return denied
	}
	if patch.OtherSettings == "" {
		return nil
	}
	before := origin.GetOtherSettings().PluginConfig
	after := patch.GetOtherSettings().PluginConfig
	plugin, ok := jsplugin.DefaultRegistry.Get(pluginKey)
	if !ok {
		if string(before) != string(after) {
			return denied
		}
		return nil
	}
	var schema pluginURLConfigSchema
	schemaJSON := plugin.Meta.ChannelConfigSchemaJSON()
	if len(schemaJSON) == 0 {
		return nil // This plugin has no config; hooks receive {}.
	}
	if err := common.Unmarshal(schemaJSON, &schema); err != nil {
		return denied
	}
	var previous, submitted any
	if common.Unmarshal(plugin.ChannelConfigFor(before), &previous) != nil ||
		common.Unmarshal(plugin.ChannelConfigFor(after), &submitted) != nil {
		return denied
	}
	previousURLs, submittedURLs := map[string]string{}, map[string]string{}
	schema.collectURLs(previous, "", previousURLs)
	schema.collectURLs(submitted, "", submittedURLs)
	if !maps.Equal(previousURLs, submittedURLs) {
		return denied
	}
	return nil
}

// pluginURLConfigSchema reads only the schema parts that can hold addresses.
// Paths keep per-model values and array entries bound to their original URL.
type pluginURLConfigSchema struct {
	Type                 string                           `json:"type"`
	Format               string                           `json:"format"`
	Properties           map[string]pluginURLConfigSchema `json:"properties"`
	Items                *pluginURLConfigSchema           `json:"items"`
	AdditionalProperties *pluginURLConfigSchema           `json:"additionalProperties"`
}

func (schema pluginURLConfigSchema) collectURLs(value any, path string, urls map[string]string) {
	switch schema.Type {
	case "string":
		if text, ok := value.(string); ok && schema.Format == "url" && text != "" {
			urls[path] = text
		}
	case "array":
		if schema.Items != nil {
			items, _ := value.([]any)
			for index, item := range items {
				schema.Items.collectURLs(item, path+"/"+strconv.Itoa(index), urls)
			}
		}
	case "object":
		object, _ := value.(map[string]any)
		for name, item := range object {
			field, ok := schema.Properties[name]
			if !ok && schema.AdditionalProperties != nil {
				field = *schema.AdditionalProperties
			}
			escaped := strings.ReplaceAll(strings.ReplaceAll(name, "~", "~0"), "/", "~1")
			field.collectURLs(item, path+"/"+escaped, urls)
		}
	}
}

type pluginLoginStartRequest struct {
	KeyIndex *int `json:"key_index"`
	Add      bool `json:"add"`
}

type pluginLoginContinueRequest struct {
	Flow  string                   `json:"flow"`
	Input service.PluginLoginInput `json:"input"`
}

type pluginLoginCallbackRequest struct {
	Plugin string            `json:"plugin"`
	Params map[string]string `json:"params"`
}

// pluginLoginIdentity is the administrator session a login flow belongs to:
// a browser session, or a scoped access token with its own session.
func pluginLoginIdentity(c *gin.Context) (service.PluginLoginIdentity, bool) {
	identity, ok := middleware.GetStepUpIdentity(c)
	if !ok {
		writeSecurityOperationError(c, service.ErrAuthTokenInvalid)
		return service.PluginLoginIdentity{}, false
	}
	return service.PluginLoginIdentity{UserID: identity.UserID, Role: c.GetInt("role"), SessionID: identity.SessionID}, true
}

func pluginLoginChannelID(c *gin.Context) (int, bool) {
	channelID, err := strconv.Atoi(c.Param("id"))
	if err != nil || channelID <= 0 {
		common.ApiErrorT(c, "Channel does not exist")
		return 0, false
	}
	if !callerOwnsChannels(c, channelID) {
		return 0, false
	}
	return channelID, true
}

// finishPluginLogin answers a login call; a done step stored a credential, so
// the channel cache is reloaded and the change is audited.
func finishPluginLogin(c *gin.Context, result service.PluginLoginResult, data gin.H) {
	if credential := result.Step.Credential; credential != nil {
		model.InitChannelCache()
		recordManageAudit(c, "channel.update", map[string]any{
			"id":             result.ChannelID,
			"name":           result.ChannelName,
			"changed_fields": []string{"key"},
			"source":         "plugin_login",
			"label":          credential.Label,
			"account_id":     credential.AccountID,
		})
	}
	data["step"] = result.Step
	common.ApiSuccess(c, data)
}

// StartPluginLogin opens a plugin login flow on a channel.
func StartPluginLogin(c *gin.Context) {
	identity, ok := pluginLoginIdentity(c)
	if !ok {
		return
	}
	channelID, ok := pluginLoginChannelID(c)
	if !ok {
		return
	}
	var request pluginLoginStartRequest
	if err := common.DecodeJson(c.Request.Body, &request); err != nil && !errors.Is(err, io.EOF) {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	result, err := service.StartPluginLogin(c.Request.Context(), identity, channelID, request.KeyIndex, request.Add)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	finishPluginLogin(c, result, gin.H{"flow": result.Flow})
}

// ContinuePluginLogin submits the browser's input to a login flow.
func ContinuePluginLogin(c *gin.Context) {
	identity, ok := pluginLoginIdentity(c)
	if !ok {
		return
	}
	channelID, ok := pluginLoginChannelID(c)
	if !ok {
		return
	}
	var request pluginLoginContinueRequest
	if err := common.DecodeJson(c.Request.Body, &request); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	result, err := service.ContinuePluginLogin(c.Request.Context(), identity, channelID, request.Flow, request.Input)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	finishPluginLogin(c, result, gin.H{})
}

// CompletePluginLoginCallback receives the query of the vendor's redirect to
// a plugin's callback page.
func CompletePluginLoginCallback(c *gin.Context) {
	identity, ok := pluginLoginIdentity(c)
	if !ok {
		return
	}
	var request pluginLoginCallbackRequest
	if err := common.DecodeJson(c.Request.Body, &request); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	result, err := service.CompletePluginLoginCallback(c.Request.Context(), identity, request.Plugin, request.Params)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	finishPluginLogin(c, result, gin.H{"channel_id": result.ChannelID})
}

// GetPluginCredentials lists a channel's credentials without their secrets.
func GetPluginCredentials(c *gin.Context) {
	channelID, ok := pluginLoginChannelID(c)
	if !ok {
		return
	}
	channel, err := model.GetChannelById(channelID, true)
	if err != nil {
		common.ApiErrorT(c, "Channel does not exist")
		return
	}
	common.ApiSuccess(c, gin.H{"items": service.PluginCredentialViews(channel)})
}
