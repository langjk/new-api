package controller

import (
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

// callerOwnsChannels enforces channel ownership: root may act on every
// channel, other admins only on channels whose creator_id is their own id.
// It writes the error response and returns false when access is denied;
// channels owned by someone else are reported as missing so their existence
// is not revealed.
func callerOwnsChannels(c *gin.Context, ids ...int) bool {
	if c.GetInt("role") >= common.RoleRootUser {
		return true
	}
	ids = slices.Compact(slices.Sorted(slices.Values(ids)))
	if len(ids) == 0 {
		return true
	}
	var owned int64
	err := model.DB.Model(&model.Channel{}).
		Where("id IN ? AND creator_id = ?", ids, c.GetInt("id")).
		Count(&owned).Error
	if err != nil {
		common.ApiError(c, err)
		return false
	}
	if int(owned) != len(ids) {
		common.ApiErrorT(c, "Channel does not exist")
		return false
	}
	return true
}

// ChannelOwnerGuard applies callerOwnsChannels to routes addressing a single
// channel through the :id path parameter.
func ChannelOwnerGuard(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		c.Abort()
		return
	}
	if !callerOwnsChannels(c, id) {
		c.Abort()
		return
	}
	c.Next()
}

func channelHasSensitiveChanges(channel *PatchChannel, origin *model.Channel, requestData map[string]any) bool {
	if _, ok := requestData["type"]; ok && channel.Type != origin.Type {
		return true
	}
	if _, ok := requestData["key"]; ok && channel.Key != "" && channel.Key != origin.Key {
		return true
	}
	if _, ok := requestData["base_url"]; ok && !equalStringPtr(channel.BaseURL, origin.BaseURL) {
		return true
	}
	if _, ok := requestData["openai_organization"]; ok && !equalStringPtr(channel.OpenAIOrganization, origin.OpenAIOrganization) {
		return true
	}
	if _, ok := requestData["header_override"]; ok && !equalStringPtr(channel.HeaderOverride, origin.HeaderOverride) {
		return true
	}
	if _, ok := requestData["param_override"]; ok && !equalStringPtr(channel.ParamOverride, origin.ParamOverride) {
		return true
	}
	if _, ok := requestData["setting"]; ok && !equalStringPtr(channel.Setting, origin.Setting) {
		return true
	}
	if _, ok := requestData["other"]; ok && channel.Other != origin.Other {
		return true
	}
	if _, ok := requestData["settings"]; ok && channel.OtherSettings != origin.OtherSettings {
		return true
	}
	if _, ok := requestData["key_mode"]; ok && channel.KeyMode != nil {
		return true
	}
	// Fail closed: any field present in the request that is neither a known
	// sensitive field (gated above) nor an explicitly classified non-sensitive
	// field must be treated as sensitive. This keeps a newly added channel field
	// from silently becoming editable by ChannelWrite-only admins until it is
	// consciously classified in channelNonSensitiveFields.
	for field := range requestData {
		if _, ok := channelSensitiveFields[field]; ok {
			continue
		}
		if _, ok := channelNonSensitiveFields[field]; ok {
			continue
		}
		if _, ok := channelOperationalFields[field]; ok {
			continue
		}
		if _, ok := channelReadOnlyFields[field]; ok {
			continue
		}
		return true
	}
	return false
}

// channelSensitiveFields lists the channel fields whose modification requires
// ChannelSensitiveWrite. They are each checked individually in
// channelHasSensitiveChanges with a precise old-vs-new comparison; this set is
// used to exclude them from the fail-closed scan for unknown fields.
var channelSensitiveFields = map[string]struct{}{
	"type":                {},
	"key":                 {},
	"base_url":            {},
	"openai_organization": {},
	"header_override":     {},
	"param_override":      {},
	"setting":             {},
	"other":               {},
	"settings":            {},
	"key_mode":            {},
}

// channelOperationalFields lists fields managed by operation endpoints instead
// of the general channel edit endpoint.
var channelOperationalFields = map[string]struct{}{
	"status": {},
}

// channelReadOnlyFields lists server-managed/accounting fields that the general
// channel edit endpoint must ignore even if a client sends them.
var channelReadOnlyFields = map[string]struct{}{
	"created_time":         {},
	"test_time":            {},
	"response_time":        {},
	"balance":              {},
	"balance_updated_time": {},
	"used_quota":           {},
	"dispatch_info":        {}, // written by the external dispatcher, never by client
	"azure_meta":           {}, // written by manual channel tests, never by client
	"creator_id":           {}, // set at creation time, immutable
	"creator_username":     {}, // computed from the uploader's user record
	"key_duplicate":        {}, // computed for responses, never persisted
	"key_duplicate_ids":    {}, // visible matching IDs, computed for responses
}

func clearChannelReadOnlyFields(channel *PatchChannel, requestData map[string]any) {
	channel.CreatorUsername = ""
	channel.KeyDuplicate = false
	channel.KeyDuplicateIDs = nil
	if _, ok := requestData["created_time"]; ok {
		channel.CreatedTime = 0
	}
	if _, ok := requestData["test_time"]; ok {
		channel.TestTime = 0
	}
	if _, ok := requestData["response_time"]; ok {
		channel.ResponseTime = 0
	}
	if _, ok := requestData["balance"]; ok {
		channel.Balance = 0
	}
	if _, ok := requestData["balance_updated_time"]; ok {
		channel.BalanceUpdatedTime = 0
	}
	if _, ok := requestData["used_quota"]; ok {
		channel.UsedQuota = 0
	}
	// dispatch_info, azure_meta and creator_id are server-managed; silently drop any client attempt to set them.
	if _, ok := requestData["dispatch_info"]; ok {
		channel.DispatchInfo = ""
	}
	if _, ok := requestData["azure_meta"]; ok {
		channel.AzureMeta = nil
	}
	if _, ok := requestData["creator_id"]; ok {
		channel.CreatorId = 0
	}
}

// redactChannelDispatchInfo exposes only structured operational information to
// non-root callers. Names, free-form diagnostics and future fields may contain
// downstream channel identities, so they are deliberately not part of this DTO.
func redactChannelDispatchInfo(c *gin.Context, channel *model.Channel) {
	if channel == nil || c.GetInt("role") >= common.RoleRootUser || channel.DispatchInfo == "" {
		return
	}
	info := strings.TrimSpace(channel.DispatchInfo)
	statuses := []string{"waiting", "pending", "paused", "ok", "dead", "failed", "blocked", "orphan", "accepted"}
	if slices.Contains(statuses, info) {
		channel.DispatchInfo = info
		return
	}
	var entries []struct {
		Downstream string   `json:"ds,omitempty"`
		Group      string   `json:"g,omitempty"`
		Status     string   `json:"st,omitempty"`
		USD        *float64 `json:"usd,omitempty"`
		RemoteID   *int     `json:"rid,omitempty"`
		Time       *int64   `json:"t,omitempty"`
		Old        int      `json:"old,omitempty"`
		Off        int      `json:"off,omitempty"`
	}
	channel.DispatchInfo = ""
	if err := common.UnmarshalJsonStr(info, &entries); err != nil {
		return
	}
	for i := range entries {
		if !slices.Contains(statuses, entries[i].Status) {
			entries[i].Status = ""
		}
	}
	encoded, err := common.Marshal(entries)
	if err == nil {
		channel.DispatchInfo = string(encoded)
	}
}

// channelNonSensitiveFields lists routing / server-managed channel
// fields a ChannelWrite admin may edit without ChannelSensitiveWrite. When a new
// field is added to model.Channel it must be added to either this set or
// channelSensitiveFields or channelOperationalFields; otherwise it falls through
// to the fail-closed branch and is treated as sensitive. The
// TestChannelFieldsAreClassified guard test enforces this.
var channelNonSensitiveFields = map[string]struct{}{
	"id":                  {},
	"test_model":          {},
	"name":                {},
	"weight":              {},
	"models":              {},
	"group":               {},
	"model_mapping":       {},
	"status_code_mapping": {},
	"priority":            {},
	"auto_ban":            {},
	"other_info":          {},
	"tag":                 {},
	"remark":              {},
	"channel_info":        {},
	"multi_key_mode":      {},
}
