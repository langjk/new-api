package controller

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	relaychannel "github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/relay/channel/ollama"
	"github.com/QuantumNous/new-api/relay/channel/vertex"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/request_plugin_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type OpenAIModel struct {
	ID         string         `json:"id"`
	Object     string         `json:"object"`
	Created    int64          `json:"created"`
	OwnedBy    string         `json:"owned_by"`
	Metadata   map[string]any `json:"metadata,omitempty"`
	Permission []struct {
		ID                 string `json:"id"`
		Object             string `json:"object"`
		Created            int64  `json:"created"`
		AllowCreateEngine  bool   `json:"allow_create_engine"`
		AllowSampling      bool   `json:"allow_sampling"`
		AllowLogprobs      bool   `json:"allow_logprobs"`
		AllowSearchIndices bool   `json:"allow_search_indices"`
		AllowView          bool   `json:"allow_view"`
		AllowFineTuning    bool   `json:"allow_fine_tuning"`
		Organization       string `json:"organization"`
		Group              string `json:"group"`
		IsBlocking         bool   `json:"is_blocking"`
	} `json:"permission"`
	Root   string `json:"root"`
	Parent string `json:"parent"`
}

type OpenAIModelsResponse struct {
	Data    []OpenAIModel `json:"data"`
	Success bool          `json:"success"`
}

func parseStatusFilter(statusParam string) int {
	switch strings.ToLower(statusParam) {
	case "enabled", "1":
		return common.ChannelStatusEnabled
	case "disabled", "0":
		return 0
	default:
		return -1
	}
}

func clearChannelInfo(channel *model.Channel) {
	channel.Key = ""
	channel.BalanceDetail = channel.GetBalanceDetail()
	if channel.ChannelInfo.IsMultiKey {
		channel.ChannelInfo.MultiKeyDisabledReason = nil
		channel.ChannelInfo.MultiKeyDisabledTime = nil
	}
}

func channelIDsFromChannels(channels []*model.Channel) []int {
	ids := make([]int, 0, len(channels))
	for _, channel := range channels {
		if channel != nil && channel.Id > 0 {
			ids = append(ids, channel.Id)
		}
	}
	return ids
}

func closeActiveChannelWebSockets(channelIDs []int) {
	service.CloseActiveWebSocketsForChannels(channelIDs, service.ChannelDisabledCloseReason)
}

func hasEnabledMultiKey(channel *model.Channel) bool {
	if channel == nil || !channel.ChannelInfo.IsMultiKey {
		return true
	}
	keys := channel.GetKeys()
	if len(keys) == 0 {
		return false
	}
	for i := range keys {
		if channel.ChannelInfo.MultiKeyStatusList == nil {
			return true
		}
		if status, ok := channel.ChannelInfo.MultiKeyStatusList[i]; !ok || status == common.ChannelStatusEnabled {
			return true
		}
	}
	return false
}

func disableMultiKeyChannelIfUnavailable(channel *model.Channel) bool {
	if channel == nil || !channel.ChannelInfo.IsMultiKey || hasEnabledMultiKey(channel) {
		return false
	}
	if channel.Status != common.ChannelStatusEnabled {
		return true
	}
	channel.Status = common.ChannelStatusManuallyDisabled
	info := channel.GetOtherInfo()
	info["status_reason"] = model.ChannelStatusReasonAllKeysDisabled
	info["status_time"] = common.GetTimestamp()
	channel.SetOtherInfo(info)
	return true
}

func restoreMultiKeyChannelIfAvailable(channel *model.Channel) {
	// Manual key disables and request-driven key failures both record the
	// all-keys reason; any later manual channel disable replaces it.
	disabled := channel.Status == common.ChannelStatusManuallyDisabled || channel.Status == common.ChannelStatusAutoDisabled
	if !disabled || !hasEnabledMultiKey(channel) {
		return
	}
	info := channel.GetOtherInfo()
	if info["status_reason"] != model.ChannelStatusReasonAllKeysDisabled {
		return
	}
	channel.Status = common.ChannelStatusEnabled
	info["status_reason"] = ""
	info["status_time"] = common.GetTimestamp()
	channel.SetOtherInfo(info)
}

// saveManagedKeyStatus runs change on the stored multi-key channel and writes
// the key statuses, channel status and status reason it leaves. A change
// another writer, on any node, makes to other_info meanwhile, such as a
// balance query, is kept.
func saveManagedKeyStatus(channelID int, change func(stored *model.Channel) error) error {
	statusChanged, enabled := false, false
	written, err := model.UpdateChannelOtherInfo(channelID, func(stored *model.Channel) (map[string]any, error) {
		status := stored.Status
		if err := change(stored); err != nil {
			return nil, err
		}
		statusChanged, enabled = stored.Status != status, stored.Status == common.ChannelStatusEnabled
		return map[string]any{"status": stored.Status, "channel_info": stored.ChannelInfo}, nil
	})
	if err != nil || !written {
		return err
	}
	model.BumpSyncTopic(model.SyncTopicChannels)
	if statusChanged {
		return model.UpdateAbilityStatus(channelID, enabled)
	}
	return nil
}

func applyChannelStatusFilter(query *gorm.DB, statusFilter int) *gorm.DB {
	if statusFilter == common.ChannelStatusEnabled {
		return query.Where("status = ?", common.ChannelStatusEnabled)
	}
	if statusFilter == 0 {
		return query.Where("status != ?", common.ChannelStatusEnabled)
	}
	return query
}

func buildChannelListQuery(group string, statusFilter int, typeFilter int) *gorm.DB {
	query := model.DB.Model(&model.Channel{})
	query = model.ApplyChannelGroupFilter(query, group)
	query = applyChannelStatusFilter(query, statusFilter)
	if typeFilter >= 0 {
		query = query.Where("type = ?", typeFilter)
	}
	return query
}

// applyChannelOwnerFilter restricts a channel list query to the channels a
// non-root caller may read: its own and its sub-accounts'. Edits stay limited
// to the caller's own channels through callerOwnsChannels.
func applyChannelOwnerFilter(query *gorm.DB, role int, userId int) *gorm.DB {
	if role >= common.RoleRootUser {
		return query
	}
	return model.WhereChannelOwnedBy(query, userId, true)
}

func GetChannelOps(c *gin.Context) {
	snapshot := model.CurrentRequestPolicy()
	automaticDisable, source := snapshot.AutoDisable, "global"
	if value, present := c.GetQuery("auto_ban"); present {
		autoBan, err := strconv.ParseBool(value)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		automaticDisable = snapshot.AutoDisable && autoBan
		if snapshot.AutoDisable {
			source = "global_and_channel"
			if !autoBan {
				source = "channel"
			}
		}
	}
	common.ApiSuccess(c, gin.H{
		"retry_times":    snapshot.RetryTimes,
		"request_policy": gin.H{"automatic_disable": automaticDisable, "source": source},
	})
}

func GetChannelDefaultBaseURLs(c *gin.Context) {
	baseURLs := make(map[int]string)
	for channelType, baseURL := range constant.ChannelBaseURLs {
		if baseURL != "" {
			baseURLs[channelType] = baseURL
		}
	}
	common.ApiSuccess(c, baseURLs)
}

func GetChannelDefaultModels(c *gin.Context) {
	common.ApiSuccess(c, system_setting.GetChannelDefaultModelsMap())
}

func GetChannelCreatePolicy(c *gin.Context) {
	policy := system_setting.GetChannelCreatePolicySetting()
	common.ApiSuccess(c, gin.H{
		"restricted":       c.GetInt("role") < common.RoleRootUser,
		"max_batch_size":   policy.MaxBatchSize,
		"max_sub_accounts": policy.MaxSubAccounts,
		"providers":        policy.Providers,
	})
}

func parseChannelCreatorSelections(values []string) []string {
	var selections []string
	for _, value := range values {
		for item := range strings.SplitSeq(value, ",") {
			item = strings.TrimSpace(item)
			if item != "" && !slices.Contains(selections, item) {
				selections = append(selections, item)
			}
		}
	}
	return selections
}

func channelCreatorUsernames(channels []*model.Channel) []string {
	usernames := make([]string, 0)
	for _, channel := range channels {
		if channel != nil && channel.CreatorUsername != "" {
			usernames = append(usernames, channel.CreatorUsername)
		}
	}
	slices.Sort(usernames)
	return slices.Compact(usernames)
}

func channelCreatorParents(channels []*model.Channel) map[string]string {
	parents := make(map[string]string)
	for _, channel := range channels {
		if channel != nil && channel.CreatorUsername != "" && channel.CreatorParentUsername != "" {
			parents[channel.CreatorUsername] = channel.CreatorParentUsername
		}
	}
	return parents
}

func visibleChannelCreators(callerRole int, callerId int) ([]string, map[string]string, error) {
	var creatorChannels []*model.Channel
	if err := applyChannelOwnerFilter(model.DB.Model(&model.Channel{}), callerRole, callerId).
		Distinct("creator_id").Where("creator_id > ?", 0).Find(&creatorChannels).Error; err != nil {
		return nil, nil, err
	}
	if err := model.AnnotateChannelCreators(creatorChannels); err != nil {
		return nil, nil, err
	}
	return channelCreatorUsernames(creatorChannels), channelCreatorParents(creatorChannels), nil
}

func GetAllChannels(c *gin.Context) {
	if len(c.QueryArray("azure_region")) > 0 || len(c.QueryArray("azure_tier")) > 0 || len(c.QueryArray("creator_username")) > 0 || len(c.QueryArray("creator_parent_username")) > 0 || len(c.QueryArray("dispatch_downstream")) > 0 || len(c.QueryArray("dispatch_status")) > 0 {
		SearchChannels(c)
		return
	}
	pageInfo := common.GetPageQuery(c)
	channelData := make([]*model.Channel, 0)
	idSort, _ := strconv.ParseBool(c.Query("id_sort"))
	sortOptions := model.NewChannelSortOptions(c.Query("sort_by"), c.Query("sort_order"), idSort)
	enableTagMode, _ := strconv.ParseBool(c.Query("tag_mode"))
	groupFilter := model.NormalizeChannelGroupFilter(c.Query("group"))
	statusParam := c.Query("status")
	// statusFilter: -1 all, 1 enabled, 0 disabled (include auto & manual)
	statusFilter := parseStatusFilter(statusParam)
	// type filter
	typeStr := c.Query("type")
	typeFilter := -1
	if typeStr != "" {
		if t, err := strconv.Atoi(typeStr); err == nil {
			typeFilter = t
		}
	}

	callerRole := c.GetInt("role")
	callerId := c.GetInt("id")

	var total int64

	if enableTagMode {
		baseQuery := applyChannelOwnerFilter(buildChannelListQuery(groupFilter, statusFilter, typeFilter), callerRole, callerId)
		tags, err := model.GetPaginatedChannelTags(baseQuery, pageInfo.GetStartIdx(), pageInfo.GetPageSize())
		if err != nil {
			common.SysError(common.LogText("failed to get paginated tags: %s", err.Error()))
			common.ApiErrorT(c, "Failed to fetch tags. Please try again later")
			return
		}
		total, err = model.CountChannelTags(applyChannelOwnerFilter(buildChannelListQuery(groupFilter, statusFilter, typeFilter), callerRole, callerId))
		if err != nil {
			common.SysError(common.LogText("failed to count tags: %s", err.Error()))
			common.ApiErrorT(c, "Failed to count tags. Please try again later")
			return
		}
		for _, tag := range tags {
			if tag == nil || *tag == "" {
				continue
			}
			var tagChannels []*model.Channel
			err := sortOptions.Apply(applyChannelOwnerFilter(buildChannelListQuery(groupFilter, statusFilter, typeFilter), callerRole, callerId).Where("tag = ?", *tag)).
				Omit("key").
				Find(&tagChannels).Error
			if err != nil {
				common.SysError(common.LogText("failed to get channels by tag: %s", err.Error()))
				common.ApiErrorT(c, "Failed to fetch channels with this tag. Please try again later")
				return
			}
			channelData = append(channelData, tagChannels...)
		}
	} else {
		if err := applyChannelOwnerFilter(buildChannelListQuery(groupFilter, statusFilter, typeFilter), callerRole, callerId).Count(&total).Error; err != nil {
			common.SysError(common.LogText("failed to count channels: %s", err.Error()))
			common.ApiErrorT(c, "Failed to count channels. Please try again later")
			return
		}

		err := sortOptions.Apply(applyChannelOwnerFilter(buildChannelListQuery(groupFilter, statusFilter, typeFilter), callerRole, callerId)).
			Limit(pageInfo.GetPageSize()).
			Offset(pageInfo.GetStartIdx()).
			Omit("key").
			Find(&channelData).Error
		if err != nil {
			common.SysError(common.LogText("failed to get channels: %s", err.Error()))
			common.ApiErrorT(c, "Failed to fetch channels. Please try again later")
			return
		}
	}

	if err := model.AnnotateChannelCreators(channelData); err != nil {
		common.ApiError(c, err)
		return
	}
	if err := model.AnnotateChannelKeyDuplicates(channelData, c.GetInt("role") >= common.RoleRootUser); err != nil {
		common.ApiError(c, err)
		return
	}
	for _, datum := range channelData {
		clearChannelInfo(datum)
		redactChannelDispatchInfo(c, datum)
		redactSubAccountChannel(c, datum)
	}

	countQuery := applyChannelOwnerFilter(buildChannelListQuery(groupFilter, statusFilter, -1), callerRole, callerId)
	var results []struct {
		Type  int64
		Count int64
	}
	if err := countQuery.Select("type, count(*) as count").Group("type").Find(&results).Error; err != nil {
		common.SysError(common.LogText("failed to count channel types: %s", err.Error()))
		common.ApiErrorT(c, "Failed to count channel types. Please try again later")
		return
	}
	typeCounts := make(map[int64]int64)
	for _, r := range results {
		typeCounts[r.Type] = r.Count
	}
	// Regions, dispatch downstreams, and creators come from all channels visible to this caller, not just this page.
	facets, err := visibleChannelFacets(callerRole, callerId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	creatorUsernames, creatorParents, err := visibleChannelCreators(callerRole, callerId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"azure_regions":        facets.azureRegions,
		"dispatch_downstreams": facets.dispatchDownstreams,
		"creator_usernames":    creatorUsernames,
		"creator_parents":      creatorParents,
		"items":                channelData,
		"total":                total,
		"page":                 pageInfo.GetPage(),
		"page_size":            pageInfo.GetPageSize(),
		"type_counts":          typeCounts,
	})
	return
}

func buildFetchModelsHeaders(channel *model.Channel, key string) (http.Header, error) {
	var headers http.Header
	switch channel.Type {
	case constant.ChannelTypeAnthropic:
		headers = GetClaudeAuthHeader(key)
	default:
		headers = GetAuthHeader(key)
	}

	if err := applyFetchModelsHeaderOverrides(channel, key, headers); err != nil {
		return nil, err
	}
	return headers, nil
}

func applyFetchModelsHeaderOverrides(channel *model.Channel, key string, headers http.Header) error {
	info := &relaycommon.RelayInfo{
		IsChannelTest: true,
		ChannelMeta: &relaycommon.ChannelMeta{
			ApiKey:          key,
			HeadersOverride: channel.GetHeaderOverride(),
		},
	}
	overrides, err := relaychannel.ResolveHeaderOverride(info, nil)
	if err != nil {
		return err
	}
	for name, value := range overrides {
		headers.Set(name, value)
	}

	return nil
}

func FetchUpstreamModels(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if !callerSupervisesChannels(c, id) {
		return
	}

	channel, err := model.GetChannelById(id, true)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	redactErr := isRedactedSubAccountChannelForCaller(c, channel)
	if err := validateAdminChannelURLs(c, channel, true, true); err != nil {
		if redactErr {
			common.ApiError(c, errors.New(redactPreflightError(err.Error(), channel, "")))
			return
		}
		common.ApiError(c, err)
		return
	}

	ids, err := fetchChannelUpstreamModelIDsWithContext(outboundRequestContext(c), channel)
	if err != nil {
		errMsg := err.Error()
		if redactErr {
			errMsg = redactPreflightError(errMsg, channel, "")
		}
		common.ApiErrorT(c, "Failed to fetch models: {{error}}", map[string]any{"error": errMsg})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    ids,
	})
}

func FixChannelsAbilities(c *gin.Context) {
	success, fails, err := model.FixAbility()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data": gin.H{
			"success": success,
			"fails":   fails,
		},
	})
}

func SearchChannels(c *gin.Context) {
	azureRegionFilter := parseChannelAzureSelections(c.QueryArray("azure_region"))
	azureTierFilter := parseChannelAzureSelections(c.QueryArray("azure_tier"))
	openAITierFilter := parseChannelAzureSelections(c.QueryArray("openai_tier"))
	creatorParentFilter := parseChannelCreatorSelections(c.QueryArray("creator_parent_username"))
	creatorFilter := parseChannelCreatorSelections(c.QueryArray("creator_username"))
	dispatchDownstreamFilter := parseChannelDispatchDownstreamSelections(c.QueryArray("dispatch_downstream"))
	dispatchStatusFilter, ok := parseChannelDispatchStatusSelections(c.QueryArray("dispatch_status"))
	if !ok {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	for _, azureTier := range azureTierFilter {
		if azureTier == "ptu" {
			continue
		}
		tier, err := strconv.Atoi(azureTier)
		if err != nil || tier < 1 || tier > 6 || strconv.Itoa(tier) != azureTier {
			common.ApiErrorT(c, "Invalid parameters")
			return
		}
	}
	for _, openAITier := range openAITierFilter {
		tier, err := strconv.Atoi(openAITier)
		if err != nil || tier < 1 || tier > 5 || strconv.Itoa(tier) != openAITier {
			common.ApiErrorT(c, "Invalid parameters")
			return
		}
	}
	keyword := c.Query("keyword")
	group := c.Query("group")
	modelKeyword := c.Query("model")
	targetID := strings.TrimSpace(c.Query("target_id"))
	var targetNumber int64
	if targetID != "" {
		var err error
		targetNumber, err = strconv.ParseInt(targetID, 10, 64)
		if err != nil || targetNumber <= 0 {
			common.ApiErrorT(c, "Invalid parameters")
			return
		}
	}
	statusParam := c.Query("status")
	statusFilter := parseStatusFilter(statusParam)
	idSort, _ := strconv.ParseBool(c.Query("id_sort"))
	sortOptions := model.NewChannelSortOptions(c.Query("sort_by"), c.Query("sort_order"), idSort)
	enableTagMode, _ := strconv.ParseBool(c.Query("tag_mode"))
	callerRole := c.GetInt("role")
	callerId := c.GetInt("id")
	isRoot := callerRole >= common.RoleRootUser
	typeFilter := -1
	if typeParam := c.Query("type"); typeParam != "" {
		if tp, err := strconv.Atoi(typeParam); err == nil {
			typeFilter = tp
		}
	}
	page, _ := strconv.Atoi(c.DefaultQuery("p", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 20
	} else if pageSize > 100 {
		pageSize = 100
	}

	// Without a keyword, model, group, or metadata filter the match is every
	// channel the caller may read, so the database pages it.
	if !enableTagMode && keyword == "" && modelKeyword == "" && model.NormalizeChannelGroupFilter(group) == "" &&
		len(azureRegionFilter) == 0 && len(azureTierFilter) == 0 && len(openAITierFilter) == 0 &&
		len(creatorParentFilter) == 0 && len(creatorFilter) == 0 &&
		len(dispatchDownstreamFilter) == 0 && len(dispatchStatusFilter) == 0 && targetNumber == 0 {
		respondUnfilteredChannelSearch(c, statusFilter, typeFilter, sortOptions, page, pageSize)
		return
	}

	// Matching reads only the columns the filters below need; the requested page
	// is loaded in full afterwards.
	matchColumns := []string{"id", "type", "status", "creator_id", "azure_meta", "openai_meta", "dispatch_info"}
	channelData := make([]*model.Channel, 0)
	if enableTagMode {
		tags, err := model.SearchTagsWithOwner(keyword, group, modelKeyword, idSort, callerId, isRoot)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		for _, tag := range tags {
			if tag != nil && *tag != "" {
				var tagChannels []*model.Channel
				err := sortOptions.Apply(applyChannelOwnerFilter(buildChannelListQuery(group, -1, -1), callerRole, callerId).Where("tag = ?", *tag)).
					Select(matchColumns).
					Find(&tagChannels).Error
				if err != nil {
					common.ApiError(c, err)
					return
				}
				channelData = append(channelData, tagChannels...)
			}
		}
	} else {
		if err := sortOptions.Apply(model.ChannelSearchQuery(keyword, group, modelKeyword, callerId, isRoot)).
			Select(matchColumns).
			Find(&channelData).Error; err != nil {
			common.ApiError(c, err)
			return
		}
	}

	if err := model.AnnotateChannelCreators(channelData); err != nil {
		common.ApiError(c, err)
		return
	}
	// Preserve available regions, downstreams, and creators before applying facet filters so
	// another option can be selected without first clearing the active selection.
	azureRegions := channelAzureRegions(channelData)
	dispatchDownstreams := channelDispatchDownstreams(channelData)
	creatorUsernames := channelCreatorUsernames(channelData)
	creatorParents := channelCreatorParents(channelData)
	if len(creatorParentFilter) > 0 {
		filtered := make([]*model.Channel, 0, len(channelData))
		for _, channel := range channelData {
			primary := channel.CreatorParentUsername
			if primary == "" {
				primary = channel.CreatorUsername
			}
			if primary != "" && slices.Contains(creatorParentFilter, primary) {
				filtered = append(filtered, channel)
			}
		}
		channelData = filtered
	}
	if len(creatorFilter) > 0 {
		filtered := make([]*model.Channel, 0, len(channelData))
		for _, channel := range channelData {
			if (channel.CreatorUsername != "" && slices.Contains(creatorFilter, channel.CreatorUsername)) ||
				(channel.CreatorParentUsername != "" && slices.Contains(creatorFilter, channel.CreatorParentUsername)) {
				filtered = append(filtered, channel)
			}
		}
		channelData = filtered
	}
	if len(azureRegionFilter) > 0 || len(azureTierFilter) > 0 {
		filtered := make([]*model.Channel, 0, len(channelData))
		for _, channel := range channelData {
			if channelMatchesAzureQuota(channel, azureRegionFilter, azureTierFilter) {
				filtered = append(filtered, channel)
			}
		}
		channelData = filtered
	}
	if len(openAITierFilter) > 0 {
		filtered := make([]*model.Channel, 0, len(channelData))
		for _, channel := range channelData {
			if channelMatchesOpenAIQuota(channel, openAITierFilter) {
				filtered = append(filtered, channel)
			}
		}
		channelData = filtered
	}

	if len(dispatchDownstreamFilter) > 0 || len(dispatchStatusFilter) > 0 {
		filtered := make([]*model.Channel, 0, len(channelData))
		for _, channel := range channelData {
			if channelMatchesDispatchFilter(channel, dispatchDownstreamFilter, dispatchStatusFilter) {
				filtered = append(filtered, channel)
			}
		}
		channelData = filtered
	}

	if targetNumber > 0 {
		filtered := make([]*model.Channel, 0, len(channelData))
		for _, ch := range channelData {
			if channelMatchesTargetID(ch.DispatchInfo, targetNumber) {
				filtered = append(filtered, ch)
			}
		}
		channelData = filtered
	}

	if statusFilter == common.ChannelStatusEnabled || statusFilter == 0 {
		filtered := make([]*model.Channel, 0, len(channelData))
		for _, ch := range channelData {
			if statusFilter == common.ChannelStatusEnabled && ch.Status != common.ChannelStatusEnabled {
				continue
			}
			if statusFilter == 0 && ch.Status == common.ChannelStatusEnabled {
				continue
			}
			filtered = append(filtered, ch)
		}
		channelData = filtered
	}

	// calculate type counts for search results
	typeCounts := make(map[int64]int64)
	for _, channel := range channelData {
		typeCounts[int64(channel.Type)]++
	}

	if typeFilter >= 0 {
		filtered := make([]*model.Channel, 0, len(channelData))
		for _, ch := range channelData {
			if ch.Type == typeFilter {
				filtered = append(filtered, ch)
			}
		}
		channelData = filtered
	}

	total := len(channelData)
	startIdx := total
	if page-1 <= total/pageSize {
		startIdx = min((page-1)*pageSize, total)
	}
	endIdx := min(startIdx+pageSize, total)

	pagedData, err := loadChannelPage(channelData[startIdx:endIdx])
	if err != nil {
		common.ApiError(c, err)
		return
	}

	if err := model.AnnotateChannelKeyDuplicates(pagedData, c.GetInt("role") >= common.RoleRootUser); err != nil {
		common.ApiError(c, err)
		return
	}
	for _, datum := range pagedData {
		clearChannelInfo(datum)
		redactChannelDispatchInfo(c, datum)
		redactSubAccountChannel(c, datum)
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data": gin.H{
			"azure_regions":        azureRegions,
			"dispatch_downstreams": dispatchDownstreams,
			"creator_usernames":    creatorUsernames,
			"creator_parents":      creatorParents,
			"items":                pagedData,
			"total":                total,
			"page":                 page,
			"page_size":            pageSize,
			"type_counts":          typeCounts,
		},
	})
	return
}

// loadChannelPage loads the full rows, without keys, of already matched channels
// and keeps their order. A channel deleted since the match is left out.
func loadChannelPage(matched []*model.Channel) ([]*model.Channel, error) {
	page := make([]*model.Channel, 0, len(matched))
	if len(matched) == 0 {
		return page, nil
	}
	ids := make([]int, 0, len(matched))
	for _, channel := range matched {
		ids = append(ids, channel.Id)
	}
	var channels []*model.Channel
	if err := model.DB.Omit("key").Where("id IN ?", ids).Find(&channels).Error; err != nil {
		return nil, err
	}
	byID := make(map[int]*model.Channel, len(channels))
	for _, channel := range channels {
		byID[channel.Id] = channel
	}
	for _, id := range ids {
		if channel := byID[id]; channel != nil {
			page = append(page, channel)
		}
	}
	if err := model.AnnotateChannelCreators(page); err != nil {
		return nil, err
	}
	return page, nil
}

// respondUnfilteredChannelSearch answers a search that narrows the caller's
// channels by status and type at most.
func respondUnfilteredChannelSearch(c *gin.Context, statusFilter, typeFilter int, sortOptions model.ChannelSortOptions, page, pageSize int) {
	callerRole := c.GetInt("role")
	callerId := c.GetInt("id")

	var counts []struct {
		Type  int64
		Count int64
	}
	if err := applyChannelOwnerFilter(buildChannelListQuery("", statusFilter, -1), callerRole, callerId).
		Select("type, count(*) as count").Group("type").Find(&counts).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	typeCounts := make(map[int64]int64, len(counts))
	total := 0
	for _, row := range counts {
		typeCounts[row.Type] = row.Count
		if typeFilter < 0 || row.Type == int64(typeFilter) {
			total += int(row.Count)
		}
	}

	items := make([]*model.Channel, 0)
	// Comparing pages first keeps an oversized page number from overflowing the offset.
	if page-1 <= total/pageSize {
		if err := sortOptions.Apply(applyChannelOwnerFilter(buildChannelListQuery("", statusFilter, typeFilter), callerRole, callerId)).
			Limit(pageSize).Offset((page - 1) * pageSize).Omit("key").Find(&items).Error; err != nil {
			common.ApiError(c, err)
			return
		}
	}
	if err := model.AnnotateChannelCreators(items); err != nil {
		common.ApiError(c, err)
		return
	}
	if err := model.AnnotateChannelKeyDuplicates(items, callerRole >= common.RoleRootUser); err != nil {
		common.ApiError(c, err)
		return
	}
	for _, item := range items {
		clearChannelInfo(item)
		redactChannelDispatchInfo(c, item)
		redactSubAccountChannel(c, item)
	}
	facets, err := visibleChannelFacets(callerRole, callerId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	creatorUsernames, creatorParents, err := visibleChannelCreators(callerRole, callerId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"azure_regions":        facets.azureRegions,
		"dispatch_downstreams": facets.dispatchDownstreams,
		"creator_usernames":    creatorUsernames,
		"creator_parents":      creatorParents,
		"items":                items,
		"total":                total,
		"page":                 page,
		"page_size":            pageSize,
		"type_counts":          typeCounts,
	})
}

func GetChannel(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if !callerSupervisesChannels(c, id) {
		return
	}
	channel, err := model.GetChannelById(id, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if channel != nil {
		if err := model.AnnotateChannelCreators([]*model.Channel{channel}); err != nil {
			common.ApiError(c, err)
			return
		}
		if err := model.AnnotateChannelKeyDuplicates([]*model.Channel{channel}, c.GetInt("role") >= common.RoleRootUser); err != nil {
			common.ApiError(c, err)
			return
		}
		clearChannelInfo(channel)
		redactChannelDispatchInfo(c, channel)
		redactSubAccountChannel(c, channel)
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    channel,
	})
	return
}

// GetChannelKey reveals credentials to root only after step-up verification; the route also enforces rate limits and no-store.
func GetChannelKey(c *gin.Context) {
	if c.GetInt("role") != common.RoleRootUser {
		common.ApiErrorT(c, "Unauthorized, insufficient privileges")
		return
	}
	channelId, err := strconv.Atoi(c.Param("id"))
	if err != nil || channelId <= 0 {
		common.ApiErrorT(c, "Invalid channel ID")
		return
	}

	// 获取渠道信息（包含密钥）
	channel, err := model.GetChannelById(channelId, true)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		common.ApiErrorT(c, "Channel does not exist")
		return
	}
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}

	// 记录操作审计日志（高危：查看渠道密钥）
	recordManageAudit(c, "channel.key_view", map[string]any{
		"id":   channelId,
		"name": channel.Name,
	})

	// 返回渠道密钥
	// A plugin credential shows as its summary, never its secrets.
	common.ApiSuccessT(c, "Fetched successfully", map[string]any{
		"key": jsplugin.RedactCredentialLines(channel.Key),
	})
}

// maxTaskExtendPluginKeys bounds the plugins one New API channel can be
// extended with; it comfortably covers every built-in and installed plugin.
const maxTaskExtendPluginKeys = 32

func defaultChannelModels(channelType int) string {
	return system_setting.GetChannelDefaultModels(channelType)
}

// normalizePluginConfig validates the plugin config in the channel's settings
// and stores it as the schema reads it: declared properties only, defaults
// left to the read. It keeps the plugin_routes entries that switch a relay
// route of the plugin away from its default.
func normalizePluginConfig(channel *model.Channel, plugin *jsplugin.LoadedPlugin) error {
	otherSettings := channel.GetOtherSettings()
	config, err := plugin.ValidateChannelConfig(otherSettings.PluginConfig)
	if err != nil {
		return common.NewMessage("Invalid plugin config: {{error}}", map[string]any{"error": err.Error()})
	}
	if plugin.Meta.ChannelConfig == nil || string(config) == "{}" {
		config = nil
	}
	routes := plugin.Meta.NormalizeRouteToggles(otherSettings.PluginRoutes)
	if !bytes.Equal(config, otherSettings.PluginConfig) || !maps.Equal(routes, otherSettings.PluginRoutes) {
		otherSettings.PluginConfig = config
		otherSettings.PluginRoutes = routes
		channel.SetOtherSettings(otherSettings)
	}
	return nil
}

// validateChannel 通用的渠道校验函数
func validateChannel(channel *model.Channel, isAdd bool) error {
	if channel == nil {
		return fmt.Errorf("channel cannot be empty")
	}
	if isAdd && channel.Type == constant.ChannelTypeAdvancedCustom {
		return common.NewMessage("Creating Advanced Custom channels is not allowed")
	}

	if defaults := defaultChannelModels(channel.Type); isAdd && defaults != "" && strings.TrimSpace(channel.Models) == "" {
		channel.Models = defaults
	}

	for group := range strings.SplitSeq(channel.Group, ",") {
		if group = strings.TrimSpace(group); group != "" && !ratio_setting.ContainsGroupRatio(group) {
			return common.NewMessage("Channel group is not registered: {{group}}", map[string]any{"group": group})
		}
	}
	// 校验 channel settings
	if err := channel.ValidateSettings(); err != nil {
		return common.NewMessage("Invalid channel settings format: {{error}}", map[string]any{"error": err.Error()})
	}
	if channel.Type == constant.ChannelTypeTaskPlugin {
		pluginKey := strings.TrimSpace(channel.GetSetting().TaskPluginKey)
		if pluginKey == "" {
			return fmt.Errorf("task plugin key is required")
		}
		if len(pluginKey) > 30 {
			return fmt.Errorf("task plugin key must not exceed 30 characters")
		}
		plugin, ok := jsplugin.DefaultRegistry.Get(pluginKey)
		if !ok {
			return fmt.Errorf("task plugin %q is not registered", pluginKey)
		}
		if !plugin.Meta.HasTaskPart() && !plugin.Meta.HasProviderPart() {
			return common.NewMessage("Plugin {{plugin}} only processes requests and cannot be a channel type", map[string]any{"plugin": pluginKey})
		}
		if channel.BaseURL == nil || strings.TrimSpace(*channel.BaseURL) == "" {
			// The plugin default is persisted onto the channel instead of being
			// resolved per request, so the destination host stays an auditable
			// channel property that only an administrator edit can change.
			if plugin.Meta.BaseURL == "" {
				return fmt.Errorf("base URL is required for task plugin channels")
			}
			defaultBaseURL := plugin.Meta.BaseURL
			channel.BaseURL = &defaultBaseURL
		}
		if err := normalizePluginConfig(channel, plugin); err != nil {
			return err
		}
	}

	setting := channel.GetSetting()
	if len(setting.RequestPlugins) > 0 {
		saved := map[string]bool{}
		for _, instance := range request_plugin_setting.GetInstances() {
			saved[instance.ID] = true
		}
		bound := make(map[string]bool, len(setting.RequestPlugins))
		for _, id := range setting.RequestPlugins {
			if !saved[id] {
				return common.NewMessage("Request plugin instance {{id}} does not exist", map[string]any{"id": id})
			}
			if bound[id] {
				return common.NewMessage("Request plugin instance {{id}} is bound more than once", map[string]any{"id": id})
			}
			bound[id] = true
		}
	}
	if channel.Type != constant.ChannelTypeNewAPI && len(setting.TaskExtendPluginKeys) > 0 {
		return fmt.Errorf("task_extend_plugin_keys is only supported on New API channels")
	}
	if channel.Type == constant.ChannelTypeNewAPI {
		if len(setting.TaskExtendPluginKeys) > maxTaskExtendPluginKeys {
			return fmt.Errorf("task_extend_plugin_keys must not exceed %d plugins", maxTaskExtendPluginKeys)
		}
		// The single key stays valid on a New API channel, so both bindings are
		// checked as one set.
		keys := setting.TaskExtendPluginKeys
		if setting.TaskPluginKey != "" {
			keys = append([]string{setting.TaskPluginKey}, keys...)
		}
		bound := make(map[string]struct{}, len(keys))
		for _, key := range keys {
			if key == "" || key != strings.TrimSpace(key) {
				return fmt.Errorf("task plugin key %q is invalid", key)
			}
			if len(key) > 30 {
				return fmt.Errorf("task plugin key must not exceed 30 characters")
			}
			if _, duplicate := bound[key]; duplicate {
				return fmt.Errorf("task plugin %q is bound more than once", key)
			}
			plugin, ok := jsplugin.DefaultRegistry.Get(key)
			if !ok {
				return fmt.Errorf("task plugin %q is not registered", key)
			}
			if !plugin.Meta.SupportsUpstream(jsplugin.UpstreamKindNewAPI) {
				return fmt.Errorf("task plugin %q does not support a New API upstream and cannot be bound to a New API channel", key)
			}
			bound[key] = struct{}{}
		}
	}

	if channel.Type == constant.ChannelTypeNewAPI && strings.TrimSpace(channel.GetBaseURL()) == "" {
		return fmt.Errorf("New API channel base URL cannot be empty")
	}
	if channel.Type == constant.ChannelTypeVLLM && strings.TrimSpace(channel.GetBaseURL()) == "" {
		return fmt.Errorf("vLLM channel base URL cannot be empty")
	}
	if channel.Type == constant.ChannelTypeSGLang && strings.TrimSpace(channel.GetBaseURL()) == "" {
		return fmt.Errorf("SGLang channel base URL cannot be empty")
	}

	// 如果是添加操作，检查 channel 和 key 是否为空
	if isAdd {
		// A channel of a plugin that logs in may start without a key.
		if channel.Key == "" && !service.ChannelSupportsPluginLogin(channel) {
			return fmt.Errorf("channel cannot be empty")
		}
		if err := service.CheckSubmittedPluginCredentials(channel.Type, channel.GetSetting().TaskPluginKey, channel.Key, ""); err != nil {
			return err
		}

		// 检查模型名称长度是否超过 255
		for _, m := range channel.GetModels() {
			if len(m) > 255 {
				return common.NewMessage("Model name is too long: {{model}}", map[string]any{"model": m})
			}
		}
	}

	// VertexAI 特殊校验
	if channel.Type == constant.ChannelTypeVertexAi {
		if channel.Other == "" {
			return common.NewMessage("Deployment region cannot be empty")
		}

		regionMap, err := common.StrToMap(channel.Other)
		if err != nil {
			return common.NewMessage("Deployment region must be valid JSON, for example {{example}}", map[string]any{"example": `{"default": "us-central1", "region2": "us-east1"}`})
		}

		if regionMap["default"] == nil {
			return common.NewMessage("Deployment region must include a default field")
		}
		for _, rawRegion := range regionMap {
			regionStr, ok := rawRegion.(string)
			if !ok || vertex.ValidateRegion(regionStr) != nil {
				return common.NewMessage("Deployment region must be valid JSON, for example {{example}}", map[string]any{"example": `{"default": "us-central1", "region2": "us-east1"}`})
			}
		}

		switch channel.GetOtherSettings().VertexAPIVersion {
		case "", "v1", "v1beta1":
		default:
			return common.NewMessage("Vertex AI API version must be v1 or v1beta1")
		}
	}

	// Codex OAuth key validation (optional, only when JSON object is provided)
	if channel.Type == constant.ChannelTypeCodex {
		trimmedKey := strings.TrimSpace(channel.Key)
		if isAdd || trimmedKey != "" {
			if !strings.HasPrefix(trimmedKey, "{") {
				return fmt.Errorf("Codex key must be a valid JSON object")
			}
			var keyMap map[string]any
			if err := common.Unmarshal([]byte(trimmedKey), &keyMap); err != nil {
				return fmt.Errorf("Codex key must be a valid JSON object")
			}
			if v, ok := keyMap["access_token"]; !ok || v == nil || strings.TrimSpace(fmt.Sprintf("%v", v)) == "" {
				return fmt.Errorf("Codex key JSON must include access_token")
			}
			if v, ok := keyMap["account_id"]; !ok || v == nil || strings.TrimSpace(fmt.Sprintf("%v", v)) == "" {
				return fmt.Errorf("Codex key JSON must include account_id")
			}
		}
	}

	return nil
}

func RefreshCodexChannelCredential(c *gin.Context) {
	channelId, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiError(c, fmt.Errorf("invalid channel id: %w", err))
		return
	}

	channel, err := model.GetChannelById(channelId, true)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if err := validateAdminChannelURLs(c, channel, true, true); err != nil {
		common.ApiError(c, err)
		return
	}

	ctx, cancel := context.WithTimeout(outboundRequestContext(c), 10*time.Second)
	defer cancel()

	oauthKey, ch, err := service.RefreshCodexChannelCredential(ctx, channelId, service.CodexCredentialRefreshOptions{ResetCaches: true})
	if err != nil {
		common.SysError(common.LogText("failed to refresh codex channel credential: %s", err.Error()))
		common.ApiErrorT(c, "Failed to refresh credentials. Please try again later")
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "refreshed",
		"data": gin.H{
			"expires_at":   oauthKey.Expired,
			"last_refresh": oauthKey.LastRefresh,
			"account_id":   oauthKey.AccountID,
			"email":        oauthKey.Email,
			"channel_id":   ch.Id,
			"channel_type": ch.Type,
			"channel_name": ch.Name,
		},
	})
}

type AddChannelRequest struct {
	Mode                      string                `json:"mode"`
	MultiKeyMode              constant.MultiKeyMode `json:"multi_key_mode"`
	BatchAddSetKeyPrefix2Name bool                  `json:"batch_add_set_key_prefix_2_name"`
	Channel                   *model.Channel        `json:"channel"`
}

func getVertexArrayKeys(keys string) ([]string, []int, error) {
	if keys == "" {
		return nil, nil, nil
	}
	var keyArray []any
	err := common.Unmarshal([]byte(keys), &keyArray)
	if err != nil {
		return nil, nil, common.NewMessage("Batch-adding Vertex AI keys requires a JSON array, for example {{example}}. Check the input: {{error}}", map[string]any{"example": "[{key1}, {key2}...]", "error": err.Error()})
	}
	cleanKeys := make([]string, 0, len(keyArray))
	inputIndices := make([]int, 0, len(keyArray))
	for i, key := range keyArray {
		var keyStr string
		switch v := key.(type) {
		case string:
			keyStr = strings.TrimSpace(v)
		default:
			bytes, err := common.Marshal(v)
			if err != nil {
				return nil, nil, common.NewMessage("Failed to encode Vertex AI key JSON: {{error}}", map[string]any{"error": err.Error()})
			}
			keyStr = string(bytes)
		}
		if keyStr != "" {
			cleanKeys = append(cleanKeys, keyStr)
			inputIndices = append(inputIndices, i)
		}
	}
	if len(cleanKeys) == 0 {
		return nil, nil, common.NewMessage("Vertex AI keys for batch adding cannot be empty")
	}
	return cleanKeys, inputIndices, nil
}

func AddChannel(c *gin.Context) {
	addChannelRequest := AddChannelRequest{}
	err := c.ShouldBindJSON(&addChannelRequest)
	if err != nil {
		recordChannelCreateRejectedAudit(c, nil, err.Error(), nil)
		common.ApiError(c, err)
		return
	}

	var strippedFields map[string]any
	// Binding a task or request plugin needs task_plugin.bind on any channel type.
	if addChannelRequest.Channel != nil {
		clearNewChannelServerFields(addChannelRequest.Channel)
		setting := addChannelRequest.Channel.GetSetting()
		if (addChannelRequest.Channel.Type == constant.ChannelTypeTaskPlugin ||
			len(setting.TaskPluginBindings()) > 0 ||
			len(setting.RequestPlugins) > 0) &&
			!callerCan(c, authz.TaskPluginBind) {
			const msg = "task plugin channels require the task_plugin.bind permission"
			recordChannelCreateRejectedAudit(c, &addChannelRequest, msg, nil)
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": msg,
			})
			return
		}
		strippedFields = sanitizeNonRootChannelCreate(c, addChannelRequest.Channel)
		if addChannelRequest.Channel.ModelMapping != nil && !model.HasEffectiveModelMapping(*addChannelRequest.Channel.ModelMapping) {
			addChannelRequest.Channel.ModelMapping = nil
		}
	}

	// New channels always enter the staging group. A later group edit starts dispatch.
	if addChannelRequest.Channel != nil {
		addChannelRequest.Channel.Group = "default"
	}

	baseURLFromPluginDefault := addChannelRequest.Channel != nil &&
		addChannelRequest.Channel.Type == constant.ChannelTypeTaskPlugin &&
		(addChannelRequest.Channel.BaseURL == nil || strings.TrimSpace(*addChannelRequest.Channel.BaseURL) == "")
	// 使用统一的校验函数
	if err := validateChannel(addChannelRequest.Channel, true); err != nil {
		recordChannelCreateRejectedAudit(c, &addChannelRequest, err.Error(), strippedFields)
		common.ApiError(c, err)
		return
	}
	if err := validateAdminChannelURLs(c, addChannelRequest.Channel, !baseURLFromPluginDefault, false); err != nil {
		recordChannelCreateRejectedAudit(c, &addChannelRequest, err.Error(), strippedFields)
		common.ApiError(c, err)
		return
	}
	if err := checkPluginChannelKeys(c, addChannelRequest.Channel, addChannelRequest.Channel.Key, ""); err != nil {
		recordChannelCreateRejectedAudit(c, &addChannelRequest, err.Error(), strippedFields)
		common.ApiError(c, err)
		return
	}

	// A channel of a plugin that logs in may start without a key and wait for
	// a login; batch mode makes one channel per key, so it still needs keys.
	keyless := strings.TrimSpace(addChannelRequest.Channel.Key) == "" && service.ChannelSupportsPluginLogin(addChannelRequest.Channel)
	if keyless && addChannelRequest.Mode == "batch" {
		err := fmt.Errorf("channel cannot be empty")
		recordChannelCreateRejectedAudit(c, &addChannelRequest, err.Error(), strippedFields)
		common.ApiError(c, err)
		return
	}

	// New dispatch channels must retain automatic disabling, even if the client opts out.
	autoBan := 1
	addChannelRequest.Channel.AutoBan = &autoBan
	addChannelRequest.Channel.CreatedTime = common.GetTimestamp()
	keys := make([]string, 0)
	// Multi-key channels are no longer supported for new channels. Existing
	// multi-key records remain readable and routable for compatibility.
	if addChannelRequest.Mode == "multi_to_single" {
		err := common.NewMessage("Multi-key mode has been removed")
		recordChannelCreateRejectedAudit(c, &addChannelRequest, err.Error(), strippedFields)
		common.ApiError(c, err)
		return
	}
	inputIndices := make([]int, 0)
	switch addChannelRequest.Mode {
	case "batch":
		if addChannelRequest.Channel.Type == constant.ChannelTypeVertexAi && addChannelRequest.Channel.GetOtherSettings().VertexKeyType != dto.VertexKeyTypeAPIKey {
			// multi json
			keys, inputIndices, err = getVertexArrayKeys(addChannelRequest.Channel.Key)
			if err != nil {
				recordChannelCreateRejectedAudit(c, &addChannelRequest, err.Error(), strippedFields)
				common.ApiError(c, err)
				return
			}
		} else {
			keys = strings.Split(addChannelRequest.Channel.Key, "\n")
			for i := range keys {
				inputIndices = append(inputIndices, i)
			}
		}
	case "single":
		keys = []string{addChannelRequest.Channel.Key}
		inputIndices = []int{0}
	default:
		err := common.NewMessage("Unsupported add mode")
		recordChannelCreateRejectedAudit(c, &addChannelRequest, err.Error(), strippedFields)
		common.ApiError(c, err)
		return
	}

	if err := validateNonRootChannelCreate(c, addChannelRequest.Channel, keys); err != nil {
		recordChannelCreateRejectedAudit(c, &addChannelRequest, err.Error(), strippedFields)
		common.ApiError(c, err)
		return
	}

	creatorId := c.GetInt("id")
	addChannelRequest.Channel.CreatorId = creatorId
	channels := make([]model.Channel, 0, len(keys))
	channelInputIndices := make([][]int, 0, len(keys))
	for i, key := range keys {
		if key == "" {
			continue
		}
		localChannel := *addChannelRequest.Channel
		localChannel.Key = key
		localChannel.CreatorId = creatorId
		if addChannelRequest.BatchAddSetKeyPrefix2Name && len(keys) > 1 {
			keyPrefix := localChannel.Key
			if len(localChannel.Key) > 8 {
				keyPrefix = localChannel.Key[:8]
			}
			localChannel.Name = fmt.Sprintf("%s %s", localChannel.Name, keyPrefix)
		}
		channels = append(channels, localChannel)
		channelInputIndices = append(channelInputIndices, []int{inputIndices[i]})
	}
	if keyless && len(channels) == 0 {
		addChannelRequest.Channel.Key = ""
		service.PluginLoginNeededStatus(addChannelRequest.Channel)
		channels = append(channels, *addChannelRequest.Channel)
		channelInputIndices = append(channelInputIndices, nil)
	}
	err = model.BatchInsertChannels(channels)
	if err != nil {
		recordChannelCreateRejectedAudit(c, &addChannelRequest, err.Error(), strippedFields)
		common.ApiError(c, err)
		return
	}
	ids := make([]int, len(channels))
	results := make([]gin.H, 0, len(inputIndices))
	for i, channel := range channels {
		ids[i] = channel.Id
		for _, inputIndex := range channelInputIndices[i] {
			results = append(results, gin.H{"input_index": inputIndex, "channel_id": channel.Id})
		}
	}
	createAudit := map[string]any{
		"name":  addChannelRequest.Channel.Name,
		"type":  addChannelRequest.Channel.Type,
		"count": len(channels),
		"ids":   ids,
		"group": addChannelRequest.Channel.Group,
	}
	// A model mapping is copied to downstream channels; record it so a
	// supplier mapping one model to another is visible and alertable.
	if mapping := normalizedOptionalText(addChannelRequest.Channel.ModelMapping); mapping != "" {
		createAudit["model_mapping"] = truncateAuditIdentifier(mapping, 1000)
	}
	if baseURLFromPluginDefault {
		createAudit["base_url_source"] = "plugin_default"
	}
	if len(strippedFields) > 0 {
		createAudit["stripped_fields"] = strippedFields
		logChannelCreateSanitized(c, addChannelRequest.Channel, ids, strippedFields)
	}
	recordManageAudit(c, "channel.create", createAudit)
	data := gin.H{"ids": ids, "results": results}
	if len(ids) == 1 {
		data["id"] = ids[0]
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    data,
	})
	return
}

func DeleteChannel(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	channelName := ""
	channelProxy := ""
	channelLookupFailed := false
	existing, err := model.GetChannelById(id, true)
	if err == nil && existing != nil {
		channelName = existing.Name
		channelProxy = existing.GetSetting().Proxy
	} else {
		channelLookupFailed = true
	}
	channel := model.Channel{Id: id}
	err = channel.Delete()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if !channelLookupFailed {
		service.RevokeDeletedChannelCredentials([]*model.Channel{existing})
	}
	model.InitChannelCache()
	if channelLookupFailed {
		service.ResetProxyClientCache()
	} else {
		service.InvalidateProxyClient(channelProxy)
	}
	recordManageAudit(c, "channel.delete", map[string]any{
		"id":   id,
		"name": channelName,
	})
	closeActiveChannelWebSockets([]int{id})
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
	return
}

func DeleteDisabledChannel(c *gin.Context) {
	var ids []int
	if err := model.DB.Model(&model.Channel{}).
		Where("status = ? or status = ?", common.ChannelStatusAutoDisabled, common.ChannelStatusManuallyDisabled).
		Pluck("id", &ids).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	var revoked []*model.Channel
	if err := model.DB.Where("(status = ? or status = ?) AND type = ?", common.ChannelStatusAutoDisabled, common.ChannelStatusManuallyDisabled, constant.ChannelTypeTaskPlugin).
		Find(&revoked).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	rows, err := model.DeleteDisabledChannel()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	service.RevokeDeletedChannelCredentials(revoked)
	model.InitChannelCache()
	if rows > 0 {
		service.ResetProxyClientCache()
	}
	recordManageAudit(c, "channel.delete_disabled", map[string]any{
		"count": rows,
	})
	closeActiveChannelWebSockets(ids)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    rows,
	})
	return
}

type ChannelTag struct {
	Tag            string  `json:"tag"`
	NewTag         *string `json:"new_tag"`
	Priority       *int64  `json:"priority"`
	Weight         *uint   `json:"weight"`
	ModelMapping   *string `json:"model_mapping"`
	Models         *string `json:"models"`
	Groups         *string `json:"groups"`
	ParamOverride  *string `json:"param_override"`
	HeaderOverride *string `json:"header_override"`
}

func DisableTagChannels(c *gin.Context) {
	channelTag := ChannelTag{}
	err := c.ShouldBindJSON(&channelTag)
	if err != nil || channelTag.Tag == "" {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	channels, err := model.GetChannelsByTag(channelTag.Tag, false, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	ids := channelIDsFromChannels(channels)
	err = model.DisableChannelByTag(channelTag.Tag)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	model.InitChannelCache()
	recordManageAudit(c, "channel.tag_disable", map[string]any{
		"tag": channelTag.Tag,
	})
	closeActiveChannelWebSockets(ids)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
	return
}

func EnableTagChannels(c *gin.Context) {
	channelTag := ChannelTag{}
	err := c.ShouldBindJSON(&channelTag)
	if err != nil || channelTag.Tag == "" {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	err = model.EnableChannelByTag(channelTag.Tag)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	model.InitChannelCache()
	recordManageAudit(c, "channel.tag_enable", map[string]any{
		"tag": channelTag.Tag,
	})
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
	return
}

func EditTagChannels(c *gin.Context) {
	channelTag := ChannelTag{}
	err := c.ShouldBindJSON(&channelTag)
	if err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if channelTag.Tag == "" {
		common.ApiErrorT(c, "Tag cannot be empty")
		return
	}
	if (channelTag.ParamOverride != nil || channelTag.HeaderOverride != nil) &&
		!callerCan(c, authz.ChannelSensitiveWrite) {
		common.ApiErrorT(c, "Unauthorized, insufficient privileges")
		return
	}
	if channelTag.ParamOverride != nil {
		trimmed := strings.TrimSpace(*channelTag.ParamOverride)
		if trimmed != "" && !json.Valid([]byte(trimmed)) {
			common.ApiErrorT(c, "Parameter override must be valid JSON format")
			return
		}
		channelTag.ParamOverride = common.GetPointer[string](trimmed)
	}
	if channelTag.HeaderOverride != nil {
		trimmed := strings.TrimSpace(*channelTag.HeaderOverride)
		if trimmed != "" && !json.Valid([]byte(trimmed)) {
			common.ApiErrorT(c, "Header override must be valid JSON format")
			return
		}
		channelTag.HeaderOverride = common.GetPointer[string](trimmed)
	}
	if channelTag.Groups != nil {
		for group := range strings.SplitSeq(*channelTag.Groups, ",") {
			if group = strings.TrimSpace(group); group != "" && !ratio_setting.ContainsGroupRatio(group) {
				common.ApiErrorT(c, "Channel group is not registered: {{group}}", map[string]any{"group": group})
				return
			}
		}
	}
	if channelTag.ModelMapping != nil && !model.HasEffectiveModelMapping(*channelTag.ModelMapping) {
		channelTag.ModelMapping = common.GetPointer("")
	}
	err = model.EditChannelByTag(channelTag.Tag, channelTag.NewTag, channelTag.ModelMapping, channelTag.Models, channelTag.Groups, channelTag.Priority, channelTag.Weight, channelTag.ParamOverride, channelTag.HeaderOverride)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	model.InitChannelCache()
	recordManageAudit(c, "channel.tag_edit", map[string]any{
		"tag": channelTag.Tag,
	})
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
	return
}

type ChannelBatch struct {
	Ids []int   `json:"ids"`
	Tag *string `json:"tag"`
}

func DeleteChannelBatch(c *gin.Context) {
	channelBatch := ChannelBatch{}
	err := c.ShouldBindJSON(&channelBatch)
	if err != nil || len(channelBatch.Ids) == 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if !callerOwnsChannels(c, channelBatch.Ids...) {
		return
	}
	var revoked []*model.Channel
	if err := model.DB.Where("id in (?) AND type = ?", channelBatch.Ids, constant.ChannelTypeTaskPlugin).Find(&revoked).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	deletedCount, err := model.BatchDeleteChannels(channelBatch.Ids)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	service.RevokeDeletedChannelCredentials(revoked)
	model.InitChannelCache()
	if deletedCount > 0 {
		service.ResetProxyClientCache()
	}
	recordManageAudit(c, "channel.delete_batch", map[string]any{
		"count": deletedCount,
	})
	closeActiveChannelWebSockets(channelBatch.Ids)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    deletedCount,
	})
	return
}

type PatchChannel struct {
	model.Channel
	MultiKeyMode *string `json:"multi_key_mode"`
	KeyMode      *string `json:"key_mode"` // 多key模式下密钥覆盖或者追加
}

type ChannelStatusRequest struct {
	Status int `json:"status"`
}

type ChannelStatusBatchRequest struct {
	Ids    []int `json:"ids"`
	Status int   `json:"status"`
}

func UpdateChannel(c *gin.Context) {
	channel := PatchChannel{}
	rawBody, err := c.GetRawData()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if err := common.Unmarshal(rawBody, &channel); err != nil {
		common.ApiError(c, err)
		return
	}
	var requestData map[string]any
	if err := common.Unmarshal(rawBody, &requestData); err != nil {
		common.ApiError(c, err)
		return
	}
	for field := range requestData {
		if strings.EqualFold(field, "status") {
			common.ApiErrorT(c, "Invalid parameters")
			return
		}
	}
	clearChannelReadOnlyFields(&channel)

	if channel.Type == constant.ChannelTypeTaskPlugin &&
		!callerCan(c, authz.TaskPluginBind) {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "task plugin channels require the task_plugin.bind permission",
		})
		return
	}

	// Preserve existing ChannelInfo to ensure multi-key channels keep correct state even if the client does not send ChannelInfo in the request.
	if !callerSupervisesChannels(c, channel.Id) {
		return
	}
	originChannel, err := model.GetChannelById(channel.Id, true)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	// A top-level supplier may edit only the model list of a live sub-account's
	// channel; all other fields stay owned by the sub-account.
	editsSubAccountChannel := c.GetInt("role") < common.RoleRootUser && originChannel.CreatorId != c.GetInt("id")
	if editsSubAccountChannel {
		modelsProvided := false
		for field := range requestData {
			if strings.EqualFold(field, "id") {
				continue
			}
			if strings.EqualFold(field, "models") {
				modelsProvided = true
				continue
			}
			common.ApiErrorT(c, "Only channel models can be updated for sub-account channels")
			return
		}
		if !modelsProvided {
			common.ApiErrorT(c, "Only channel models can be updated for sub-account channels")
			return
		}
		normalizedModels := make([]string, 0)
		for item := range strings.SplitSeq(channel.Models, ",") {
			if item = strings.TrimSpace(item); item != "" && !slices.Contains(normalizedModels, item) {
				normalizedModels = append(normalizedModels, item)
			}
		}
		if len(normalizedModels) == 0 {
			common.ApiErrorT(c, "At least one model is required")
			return
		}
		channel = PatchChannel{
			Channel: model.Channel{
				Id:     originChannel.Id,
				Models: strings.Join(normalizedModels, ","),
			},
		}
		requestData = map[string]any{
			"id":     originChannel.Id,
			"models": channel.Models,
		}
	}
	if channel.Type == constant.ChannelTypeAdvancedCustom && originChannel.Type != constant.ChannelTypeAdvancedCustom {
		common.ApiErrorT(c, "Creating Advanced Custom channels is not allowed")
		return
	}
	// Match the JSON decoder's case-insensitive field matching. Omitted fields
	// preserve the stored value; an explicit change is rejected for every role.
	for field := range requestData {
		if strings.EqualFold(field, "base_url") && !equalStringPtr(channel.BaseURL, originChannel.BaseURL) {
			common.ApiErrorT(c, "Base URL cannot be changed after channel creation")
			return
		}
	}
	channel.BaseURL = originChannel.BaseURL
	if channel.ModelMapping != nil && !model.HasEffectiveModelMapping(*channel.ModelMapping) {
		if originChannel.ModelMapping == nil {
			channel.ModelMapping = nil
		} else {
			channel.ModelMapping = common.GetPointer("")
		}
	}
	settingProvided, otherSettingsProvided := false, false
	for field := range requestData {
		settingProvided = settingProvided || strings.EqualFold(field, "setting")
		otherSettingsProvided = otherSettingsProvided || strings.EqualFold(field, "settings")
	}
	// A channel transferred from a deleted sub-account keeps its stored proxy
	// and override fields redacted from the parent. If the parent resubmits
	// null for those redacted fields when editing metadata, preserve the stored
	// values without exposing them or tripping immutable-field checks.
	if c.GetInt("role") < common.RoleRootUser && isRedactedSubAccountChannelForCaller(c, originChannel) {
		if settingProvided && channel.Setting == nil {
			settingProvided = false
			channel.Setting = originChannel.Setting
		}
		if channel.HeaderOverride == nil && hasRequestFieldCaseInsensitive(requestData, "header_override") {
			channel.HeaderOverride = originChannel.HeaderOverride
		}
		if channel.ParamOverride == nil && hasRequestFieldCaseInsensitive(requestData, "param_override") {
			channel.ParamOverride = originChannel.ParamOverride
		}
		if otherSettingsProvided {
			originOther := originChannel.GetOtherSettings()
			if originOther.AdvancedCustom != nil || len(originOther.PluginConfig) > 0 {
				submitted := channel.GetOtherSettings()
				if submitted.AdvancedCustom == nil {
					submitted.AdvancedCustom = originOther.AdvancedCustom
				}
				if len(submitted.PluginConfig) == 0 {
					submitted.PluginConfig = originOther.PluginConfig
				}
				channel.SetOtherSettings(submitted)
			}
		}
	}
	if originChannel.Type == constant.ChannelTypeTaskPlugin {
		// Plugin validation normalizes omitted config to {}. Keep the stored
		// config instead so an ordinary edit cannot switch an explicit URL
		// back to the plugin's default address.
		if !settingProvided {
			channel.Setting = originChannel.Setting
		}
		if !otherSettingsProvided {
			channel.OtherSettings = originChannel.OtherSettings
		}
	}
	if err := validateChannel(&channel.Channel, false); err != nil {
		common.ApiError(c, err)
		return
	}
	// Validation may fill a plugin default. Existing channels retain their exact
	// stored address, including legacy empty values, regardless of that default.
	channel.BaseURL = originChannel.BaseURL
	if _, modelsProvided := requestData["models"]; modelsProvided && strings.TrimSpace(channel.Models) == "" {
		channelType := channel.Type
		if channelType == 0 {
			channelType = originChannel.Type
		}
		if defaults := defaultChannelModels(channelType); defaults != "" {
			channel.Models = defaults
		}
	}
	originProxy := originChannel.GetSetting().Proxy
	proxyChanged := false
	if settingProvided {
		newProxy, _ := service.NormalizeProxyURL(channel.GetSetting().Proxy)
		normalizedOriginProxy, originProxyErr := service.NormalizeProxyURL(originProxy)
		proxyChanged = originProxyErr != nil || normalizedOriginProxy != newProxy
	}
	// Changing which task or request plugins a channel binds needs the bind
	// permission on any channel type; resubmitting unchanged bindings does not,
	// so administrators without it can still edit the rest of the channel.
	if settingProvided &&
		(!slices.Equal(channel.GetSetting().TaskPluginBindings(), originChannel.GetSetting().TaskPluginBindings()) ||
			!slices.Equal(channel.GetSetting().RequestPlugins, originChannel.GetSetting().RequestPlugins)) &&
		!callerCan(c, authz.TaskPluginBind) {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "task plugin channels require the task_plugin.bind permission",
		})
		return
	}
	if channel.AutoBan != nil && *channel.AutoBan != 0 && *channel.AutoBan != 1 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	// New channels require automatic disabling; non-root admins cannot turn it off.
	if c.GetInt("role") < common.RoleRootUser &&
		channel.AutoBan != nil && *channel.AutoBan != 1 && originChannel.GetAutoBan() {
		common.ApiErrorT(c, "Unauthorized, insufficient privileges")
		return
	}
	if err := validateStoredPluginDestination(originChannel, &channel.Channel); err != nil {
		common.ApiError(c, err)
		return
	}
	if err := validateNonRootChannelUpdate(c, &channel, originChannel, requestData, settingProvided, otherSettingsProvided, proxyChanged); err != nil {
		common.ApiError(c, err)
		return
	}
	if proxyChanged || otherSettingsProvided {
		if err := validateAdminChannelURLs(c, &channel.Channel, false, false); err != nil {
			common.ApiError(c, err)
			return
		}
	}

	// Always copy the original ChannelInfo so that fields like IsMultiKey and MultiKeySize are retained.
	channel.ChannelInfo = originChannel.ChannelInfo

	if channelHasSensitiveChanges(&channel, originChannel, requestData) &&
		!callerCan(c, authz.ChannelSensitiveWrite) {
		common.ApiErrorT(c, "Unauthorized, insufficient privileges")
		return
	}

	// If the request explicitly specifies a new MultiKeyMode, apply it on top of the original info.
	if channel.MultiKeyMode != nil && *channel.MultiKeyMode != "" {
		channel.ChannelInfo.MultiKeyMode = constant.MultiKeyMode(*channel.MultiKeyMode)
	}

	// nextKey is the key the edit sets on a stored key: a submitted key replaces
	// it, and an empty one keeps it.
	nextKey := func(stored string) (string, error) { return channel.Key, nil }
	// 处理多key模式下的密钥追加/覆盖逻辑
	if channel.KeyMode != nil && *channel.KeyMode == "append" && channel.ChannelInfo.IsMultiKey {
		// 追加模式：将新密钥添加到现有密钥列表
		nextKey = func(stored string) (string, error) {
			if stored == "" {
				return channel.Key, nil
			}
			var newKeys []string
			var existingKeys []string

			// 解析现有密钥
			if strings.HasPrefix(strings.TrimSpace(stored), "[") {
				// JSON数组格式
				var arr []json.RawMessage
				if err := common.Unmarshal([]byte(strings.TrimSpace(stored)), &arr); err == nil {
					existingKeys = make([]string, len(arr))
					for i, v := range arr {
						existingKeys[i] = string(v)
					}
				}
			} else {
				// 换行分隔格式
				existingKeys = strings.Split(strings.Trim(stored, "\n"), "\n")
			}

			// 处理 Vertex AI 的特殊情况
			if channel.Type == constant.ChannelTypeVertexAi && channel.GetOtherSettings().VertexKeyType != dto.VertexKeyTypeAPIKey {
				// 尝试解析新密钥为JSON数组
				if strings.HasPrefix(strings.TrimSpace(channel.Key), "[") {
					array, _, err := getVertexArrayKeys(channel.Key)
					if err != nil {
						return "", common.NewMessage("Failed to parse appended keys: {{error}}", map[string]any{"error": err.Error()})
					}
					newKeys = array
				} else {
					// 单个JSON密钥
					newKeys = []string{channel.Key}
				}
			} else {
				// 普通渠道的处理
				inputKeys := strings.SplitSeq(channel.Key, "\n")
				for key := range inputKeys {
					key = strings.TrimSpace(key)
					if key != "" {
						newKeys = append(newKeys, key)
					}
				}
			}

			seen := make(map[string]struct{}, len(existingKeys)+len(newKeys))
			for _, key := range existingKeys {
				normalized := strings.TrimSpace(key)
				if normalized == "" {
					continue
				}
				seen[normalized] = struct{}{}
			}
			dedupedNewKeys := make([]string, 0, len(newKeys))
			for _, key := range newKeys {
				normalized := strings.TrimSpace(key)
				if normalized == "" {
					continue
				}
				if _, ok := seen[normalized]; ok {
					continue
				}
				seen[normalized] = struct{}{}
				dedupedNewKeys = append(dedupedNewKeys, normalized)
			}

			allKeys := append(existingKeys, dedupedNewKeys...)
			return strings.Join(allKeys, "\n"), nil
		}
	}
	requestedKey, err := nextKey(originChannel.Key)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	// An edit that leaves the key as it read it writes no key, so it cannot put
	// back a credential a refresh replaced meanwhile.
	keyChanged := requestedKey != "" && requestedKey != originChannel.Key
	// A type or setting left out keeps the stored one.
	keptKey, keptType, keptPluginKey := originChannel.Key, channel.Type, channel.GetSetting().TaskPluginKey
	if keyChanged {
		keptKey = requestedKey
	}
	if keptType == 0 {
		keptType = originChannel.Type
	}
	if !settingProvided {
		keptPluginKey = originChannel.GetSetting().TaskPluginKey
	}
	if err := service.CheckSubmittedPluginCredentials(keptType, keptPluginKey, keptKey, originChannel.Key); err != nil {
		common.ApiError(c, err)
		return
	}
	// validateChannel checks the plugin config of a request that names type
	// 61; settings sent without the type are checked against the kept plugin.
	if channel.Type == 0 && keptType == constant.ChannelTypeTaskPlugin && channel.OtherSettings != "" {
		if plugin, ok := jsplugin.DefaultRegistry.Get(strings.TrimSpace(keptPluginKey)); ok {
			if err := normalizePluginConfig(&channel.Channel, plugin); err != nil {
				common.ApiError(c, err)
				return
			}
		}
	}
	if keyChanged && keptType == constant.ChannelTypeTaskPlugin {
		checked := channel.Channel
		checked.Type = keptType
		checked.SetSetting(dto.ChannelSettings{TaskPluginKey: keptPluginKey})
		if checked.OtherSettings == "" {
			checked.OtherSettings = originChannel.OtherSettings
		}
		if checked.BaseURL == nil {
			checked.BaseURL = originChannel.BaseURL
		}
		if err := checkPluginChannelKeys(c, &checked, keptKey, originChannel.Key); err != nil {
			common.ApiError(c, err)
			return
		}
	}
	// A new key is made from the key stored when the channel's key lock is
	// held, the lock a credential refresh also takes to write its result.
	var keyBefore, keyAfter string
	if keyChanged {
		stored, err := model.UpdateChannelLocked(channel.Id, func(stored *model.Channel) error {
			next, err := nextKey(stored.Key)
			if err != nil {
				return err
			}
			if err := service.CheckSubmittedPluginCredentials(keptType, keptPluginKey, next, stored.Key); err != nil {
				return err
			}
			keyBefore, stored.Key = stored.Key, next
			return nil
		})
		if err != nil {
			common.ApiError(c, err)
			return
		}
		keyAfter = stored.Key
	}
	err = channel.Update()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	model.InitChannelCache()
	if proxyChanged {
		service.InvalidateProxyClient(originProxy)
	}
	if keyChanged {
		service.RevokeRemovedChannelCredentials(originChannel, keyBefore, keyAfter)
	}
	// Update reloaded the stored row, so this compares what was stored before
	// and after the edit. A key is recorded as changed, never by its content.
	changedFields, changes := channelAuditChanges(originChannel, &channel.Channel, keyChanged)
	updateAudit := map[string]any{
		"id":             channel.Id,
		"name":           channel.Name,
		"changed_fields": changedFields,
	}
	if len(changes) > 0 {
		updateAudit["changes"] = changes
	}
	// Name the sub-account whose channel its top-level supplier edited, so the
	// audit classifies it apart from the sub-account's own edits.
	if editsSubAccountChannel {
		updateAudit["sub_account_id"] = originChannel.CreatorId
		if owners, err := model.ResolveUserParents([]int{originChannel.CreatorId}); err == nil {
			updateAudit["sub_account_username"] = owners[originChannel.CreatorId].Username
		}
	}
	recordManageAudit(c, "channel.update", updateAudit)
	if err := model.AnnotateChannelCreators([]*model.Channel{&channel.Channel}); err != nil {
		common.ApiError(c, err)
		return
	}
	if err := model.AnnotateChannelKeyDuplicates([]*model.Channel{&channel.Channel}, c.GetInt("role") >= common.RoleRootUser); err != nil {
		common.ApiError(c, err)
		return
	}
	channel.Key = ""
	clearChannelInfo(&channel.Channel)
	redactChannelDispatchInfo(c, &channel.Channel)
	redactSubAccountChannel(c, &channel.Channel)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    channel,
	})
	return
}

func UpdateChannelStatus(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	req := ChannelStatusRequest{}
	if err := c.ShouldBindJSON(&req); err != nil || !isManageableChannelStatus(req.Status) {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	// The previous status tells a re-enable of a channel the system disabled
	// apart from undoing a manual disable.
	fromStatus := common.ChannelStatusUnknown
	if previous, err := model.GetChannelById(id, false); err == nil {
		fromStatus = previous.Status
	}
	changed := model.UpdateChannelStatus(id, "", req.Status, "manual operation")
	if changed {
		model.InitChannelCache()
		if req.Status != common.ChannelStatusEnabled {
			closeActiveChannelWebSockets([]int{id})
		}
	}
	recordManageAudit(c, "channel.status_update", map[string]any{
		"id":          id,
		"status":      req.Status,
		"from_status": fromStatus,
		"changed":     changed,
	})
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    changed,
	})
}

func BatchUpdateChannelStatus(c *gin.Context) {
	req := ChannelStatusBatchRequest{}
	if err := c.ShouldBindJSON(&req); err != nil || len(req.Ids) == 0 || !isManageableChannelStatus(req.Status) {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if !callerSupervisesChannels(c, req.Ids...) {
		return
	}
	var autoDisabledIDs []int
	if req.Status == common.ChannelStatusEnabled {
		err := model.DB.Model(&model.Channel{}).
			Where("id IN ? AND status = ?", req.Ids, common.ChannelStatusAutoDisabled).
			Pluck("id", &autoDisabledIDs).Error
		if err != nil {
			common.ApiError(c, err)
			return
		}
	}
	changedCount := 0
	var disabledIDs, reenabledIDs []int
	for _, id := range req.Ids {
		if model.UpdateChannelStatus(id, "", req.Status, "manual batch operation") {
			changedCount++
			if req.Status != common.ChannelStatusEnabled {
				disabledIDs = append(disabledIDs, id)
			} else if slices.Contains(autoDisabledIDs, id) {
				reenabledIDs = append(reenabledIDs, id)
			}
		}
	}
	if changedCount > 0 {
		model.InitChannelCache()
	}
	if len(disabledIDs) > 0 {
		closeActiveChannelWebSockets(disabledIDs)
	}
	batchAudit := map[string]any{
		"count":                         changedCount,
		"total":                         len(req.Ids),
		"status":                        req.Status,
		"reenabled_auto_disabled_count": len(reenabledIDs),
	}
	if len(reenabledIDs) > 0 {
		batchAudit["reenabled_auto_disabled_ids"] = reenabledIDs[:min(len(reenabledIDs), 100)]
	}
	recordManageAudit(c, "channel.status_update_batch", batchAudit)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    changedCount,
	})
}

func isManageableChannelStatus(status int) bool {
	return status == common.ChannelStatusEnabled || status == common.ChannelStatusManuallyDisabled
}

// equalStringPtr 比较两个 *string 是否相等（均为 nil 视为相等）。
func equalStringPtr(a, b *string) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

type fetchModelsRequest struct {
	ChannelID      int     `json:"channel_id"`
	BaseURL        *string `json:"base_url"`
	Type           int     `json:"type"`
	Key            string  `json:"key"`
	TaskPluginKey  string  `json:"task_plugin_key"`
	AdvancedCustom *string `json:"advanced_custom"`
	HeaderOverride *string `json:"header_override"`
	Proxy          *string `json:"proxy"`
}

func buildAdvancedCustomModelPreviewChannel(req fetchModelsRequest) (*model.Channel, error) {
	var channel *model.Channel
	if req.ChannelID > 0 {
		savedChannel, err := model.GetChannelById(req.ChannelID, true)
		if err != nil {
			return nil, err
		}
		if savedChannel.Type != constant.ChannelTypeAdvancedCustom {
			return nil, fmt.Errorf("channel %d is not an advanced custom channel", req.ChannelID)
		}
		// A preview that reuses a stored key must use its saved connection
		// settings. Otherwise this endpoint could send that key to a new URL
		// without ever updating the immutable channel base URL.
		unchanged := true
		if req.BaseURL != nil {
			unchanged = strings.TrimSpace(*req.BaseURL) == savedChannel.GetBaseURL()
		}
		if req.Proxy != nil {
			unchanged = unchanged && strings.TrimSpace(*req.Proxy) == savedChannel.GetSetting().Proxy
		}
		if req.HeaderOverride != nil {
			savedHeaders := ""
			if savedChannel.HeaderOverride != nil {
				savedHeaders = *savedChannel.HeaderOverride
			}
			unchanged = unchanged && strings.TrimSpace(*req.HeaderOverride) == strings.TrimSpace(savedHeaders)
		}
		if req.AdvancedCustom != nil {
			var config dto.AdvancedCustomConfig
			if err := common.UnmarshalJsonStr(strings.TrimSpace(*req.AdvancedCustom), &config); err != nil {
				return nil, err
			}
			unchanged = unchanged && reflect.DeepEqual(&config, savedChannel.GetOtherSettings().AdvancedCustom)
		}
		if !unchanged {
			return nil, common.NewMessage("Channel connection settings cannot be changed in a saved-channel preview")
		}
		if err := validateChannel(savedChannel, false); err != nil {
			return nil, err
		}
		return savedChannel, nil
	} else {
		key := strings.TrimSpace(req.Key)
		if key != "" {
			key = strings.Split(key, "\n")[0]
		}
		channel = &model.Channel{
			Type: req.Type,
			Key:  key,
		}
	}

	if channel.Type != constant.ChannelTypeAdvancedCustom {
		return nil, fmt.Errorf("channel type must be advanced custom")
	}
	if req.BaseURL != nil {
		baseURL := strings.TrimSpace(*req.BaseURL)
		channel.BaseURL = &baseURL
	}

	settings := channel.GetOtherSettings()
	if req.AdvancedCustom != nil {
		rawConfig := strings.TrimSpace(*req.AdvancedCustom)
		if rawConfig == "" {
			return nil, fmt.Errorf("advanced_custom is required")
		}
		var config dto.AdvancedCustomConfig
		if err := common.UnmarshalJsonStr(rawConfig, &config); err != nil {
			return nil, err
		}
		settings.AdvancedCustom = &config
	} else if req.ChannelID <= 0 {
		return nil, fmt.Errorf("advanced_custom is required")
	}
	channel.SetOtherSettings(settings)

	if req.HeaderOverride != nil {
		rawHeaderOverride := strings.TrimSpace(*req.HeaderOverride)
		if rawHeaderOverride != "" {
			var headerOverride map[string]any
			if err := common.UnmarshalJsonStr(rawHeaderOverride, &headerOverride); err != nil {
				return nil, fmt.Errorf("header_override must be a JSON object: %w", err)
			}
		}
		channel.HeaderOverride = &rawHeaderOverride
	}
	if req.Proxy != nil {
		channelSettings := channel.GetSetting()
		channelSettings.Proxy = strings.TrimSpace(*req.Proxy)
		channel.SetSetting(channelSettings)
	}

	if err := validateChannel(channel, false); err != nil {
		return nil, err
	}
	return channel, nil
}

// checkPluginChannelKeys runs the checkKey of a task plugin channel's plugin
// on the key lines an administrator typed in: those of key that storedKey
// does not hold.
func checkPluginChannelKeys(c *gin.Context, channel *model.Channel, key, storedKey string) error {
	if channel == nil || channel.Type != constant.ChannelTypeTaskPlugin {
		return nil
	}
	plugin, ok := jsplugin.DefaultRegistry.Get(channel.GetSetting().TaskPluginKey)
	if !ok {
		return nil
	}
	config := plugin.ChannelConfigFor(channel.GetOtherSettings().PluginConfig)
	return service.CheckPluginKeys(c.Request.Context(), plugin, channel.GetBaseURL(), config, key, storedKey, i18n.StatedLang(c))
}

// applyTaskPluginModelPreview sets up an unsaved task plugin channel for a
// model list preview as the Advanced Custom preview does: the plugin's
// meta.baseUrl stands in for an empty base URL, and the form's header
// override and proxy apply.
func applyTaskPluginModelPreview(channel *model.Channel, req fetchModelsRequest) error {
	pluginKey := strings.TrimSpace(req.TaskPluginKey)
	settings := dto.ChannelSettings{TaskPluginKey: pluginKey}
	if req.Proxy != nil {
		settings.Proxy = strings.TrimSpace(*req.Proxy)
	}
	channel.SetSetting(settings)
	if channel.GetBaseURL() == "" {
		if plugin, ok := jsplugin.DefaultRegistry.Get(pluginKey); ok && plugin.Meta.BaseURL != "" {
			baseURL := plugin.Meta.BaseURL
			channel.BaseURL = &baseURL
		}
	}
	if req.HeaderOverride != nil {
		rawHeaderOverride := strings.TrimSpace(*req.HeaderOverride)
		if rawHeaderOverride != "" {
			var headerOverride map[string]any
			if err := common.UnmarshalJsonStr(rawHeaderOverride, &headerOverride); err != nil {
				return fmt.Errorf("header_override must be a JSON object: %w", err)
			}
		}
		channel.HeaderOverride = &rawHeaderOverride
	}
	return nil
}

func FetchModels(c *gin.Context) {
	var req fetchModelsRequest

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "Invalid request",
		})
		return
	}

	var channel *model.Channel
	if req.ChannelID > 0 && !callerOwnsChannels(c, req.ChannelID) {
		return
	}
	if req.Type == constant.ChannelTypeAdvancedCustom || req.ChannelID > 0 {
		var err error
		channel, err = buildAdvancedCustomModelPreviewChannel(req)
		if err != nil {
			common.ApiError(c, err)
			return
		}
	} else {
		baseURL := ""
		if req.BaseURL != nil {
			baseURL = strings.TrimSpace(*req.BaseURL)
		}
		if baseURL == "" {
			baseURL = constant.GetChannelBaseURL(req.Type)
		}

		key := strings.TrimSpace(req.Key)
		if req.Type != constant.ChannelTypeCodex {
			key = strings.Split(key, "\n")[0]
		}
		channel = &model.Channel{
			Type:    req.Type,
			Key:     key,
			BaseURL: &baseURL,
		}
		if req.Type == constant.ChannelTypeTaskPlugin {
			if !callerCan(c, authz.TaskPluginBind) {
				c.JSON(http.StatusOK, gin.H{
					"success": false,
					"message": "task plugin channels require the task_plugin.bind permission",
				})
				return
			}
			if err := applyTaskPluginModelPreview(channel, req); err != nil {
				common.ApiError(c, err)
				return
			}
		}
	}
	if req.ChannelID <= 0 {
		if err := validateNonRootFetchModelsPreview(c, req); err != nil {
			common.ApiError(c, err)
			return
		}
	} else if c.GetInt("role") < common.RoleRootUser {
		if _, err := validateNonRootChannelTypeAndBaseURL(channel.Type, channel.GetBaseURL()); err != nil {
			common.ApiError(c, err)
			return
		}
	}
	if err := validateAdminChannelURLs(c, channel, true, true); err != nil {
		common.ApiError(c, err)
		return
	}

	models, err := fetchChannelUpstreamModelIDsWithContext(outboundRequestContext(c), channel)
	if err != nil {
		common.ApiErrorT(c, "Failed to fetch models: {{error}}", map[string]any{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    models,
	})
}

func BatchSetChannelTag(c *gin.Context) {
	channelBatch := ChannelBatch{}
	err := c.ShouldBindJSON(&channelBatch)
	if err != nil || len(channelBatch.Ids) == 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if !callerOwnsChannels(c, channelBatch.Ids...) {
		return
	}
	err = model.BatchSetChannelTag(channelBatch.Ids, channelBatch.Tag)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	model.InitChannelCache()
	recordManageAudit(c, "channel.tag_batch_set", map[string]any{
		"count": len(channelBatch.Ids),
	})
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    len(channelBatch.Ids),
	})
	return
}

func GetTagModels(c *gin.Context) {
	tag := c.Query("tag")
	if tag == "" {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Tag cannot be empty"))
		return
	}

	channels, err := model.GetChannelsByTag(tag, false, false) // idSort=false, selectAll=false
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}

	var longestModels string
	maxLength := 0

	// Only consider channels owned by this caller.
	for _, channel := range channels {
		if c.GetInt("role") < common.RoleRootUser && channel.CreatorId != c.GetInt("id") {
			continue
		}
		if channel.Models != "" {
			currentModels := strings.Split(channel.Models, ",")
			if len(currentModels) > maxLength {
				maxLength = len(currentModels)
				longestModels = channel.Models
			}
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    longestModels,
	})
	return
}

// CopyChannel handles cloning an existing channel with its key.
// POST /api/channel/copy/:id
// Optional query params:
//
//	suffix         - string appended to the original name (default "_copy")
//	reset_balance  - bool, when true will reset balance & used_quota to 0 (default true)
func CopyChannel(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"success": false, "message": "invalid id"})
		return
	}

	suffix := c.DefaultQuery("suffix", "_copy")
	resetBalance := true
	if rbStr := c.DefaultQuery("reset_balance", "true"); rbStr != "" {
		if v, err := strconv.ParseBool(rbStr); err == nil {
			resetBalance = v
		}
	}

	// fetch original channel with key
	origin, err := model.GetChannelById(id, true)
	if err != nil {
		common.SysError(common.LogText("failed to get channel by id: %s", err.Error()))
		common.ApiErrorT(c, "Failed to fetch channel. Please try again later")
		return
	}
	if origin.Type == constant.ChannelTypeAdvancedCustom {
		common.ApiErrorT(c, "Creating Advanced Custom channels is not allowed")
		return
	}
	originSetting := origin.GetSetting()
	if (origin.Type == constant.ChannelTypeTaskPlugin ||
		len(originSetting.TaskPluginBindings()) > 0 ||
		len(originSetting.RequestPlugins) > 0) &&
		!callerCan(c, authz.TaskPluginBind) {
		c.JSON(http.StatusOK, gin.H{"success": false, "message": "task plugin channels require the task_plugin.bind permission"})
		return
	}
	if c.GetInt("role") < common.RoleRootUser {
		if _, err := validateNonRootChannelTypeAndBaseURL(origin.Type, origin.GetBaseURL()); err != nil {
			common.ApiError(c, err)
			return
		}
	}

	// clone channel
	clone := *origin // shallow copy is sufficient as we will overwrite primitives
	clone.Id = 0     // let DB auto-generate
	clone.CreatorId = c.GetInt("id")
	clone.CreatedTime = common.GetTimestamp()
	clone.Name = origin.Name + suffix
	clone.TestTime = 0
	clone.ResponseTime = 0
	clone.AzureMeta = nil
	clone.OpenAIMeta = nil
	clone.BalanceDetail = nil
	clone.OtherInfo = ""
	clone.DispatchInfo = ""
	clone.LastSyncTime = 0
	if c.GetInt("role") < common.RoleRootUser {
		zeroPriority := int64(0)
		zeroWeight := uint(0)
		clone.Priority = &zeroPriority
		clone.Weight = &zeroWeight
	}
	if resetBalance {
		clone.Balance = 0
		clone.UsedQuota = 0
		clone.BalanceUpdatedTime = 0
	}
	service.DropPluginCredentials(&clone)

	if err := clone.ValidateSettings(); err != nil {
		common.SysError(common.LogText("failed to validate cloned channel: %s", err.Error()))
		c.JSON(http.StatusOK, gin.H{"success": false, "message": "Failed to copy channel: invalid channel settings"})
		return
	}

	// insert
	if err := clone.Insert(); err != nil {
		common.SysError(common.LogText("failed to clone channel: %s", err.Error()))
		common.ApiErrorT(c, "Failed to copy channel. Please try again later")
		return
	}
	model.InitChannelCache()
	recordManageAudit(c, "channel.copy", map[string]any{
		"sourceId": id,
		"id":       clone.Id,
		"name":     clone.Name,
	})
	// success
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": gin.H{"id": clone.Id}})
}

// MultiKeyManageRequest represents the request for multi-key management operations
type MultiKeyManageRequest struct {
	ChannelId int    `json:"channel_id"`
	Action    string `json:"action"`              // "disable_key", "enable_key", "delete_key", "delete_disabled_keys", "get_key_status"
	KeyIndex  *int   `json:"key_index,omitempty"` // for disable_key, enable_key, and delete_key actions
	Page      int    `json:"page,omitempty"`      // for get_key_status pagination
	PageSize  int    `json:"page_size,omitempty"` // for get_key_status pagination
	Status    *int   `json:"status,omitempty"`    // for get_key_status filtering: 1=enabled, 2=manual_disabled, 3=auto_disabled, nil=all
}

// MultiKeyStatusResponse represents the response for key status query
type MultiKeyStatusResponse struct {
	Keys       []KeyStatus `json:"keys"`
	Total      int         `json:"total"`
	Page       int         `json:"page"`
	PageSize   int         `json:"page_size"`
	TotalPages int         `json:"total_pages"`
	// Statistics
	EnabledCount        int `json:"enabled_count"`
	ManualDisabledCount int `json:"manual_disabled_count"`
	AutoDisabledCount   int `json:"auto_disabled_count"`
}

type KeyStatus struct {
	Index        int    `json:"index"`
	Status       int    `json:"status"` // 1: enabled, 2: disabled
	DisabledTime int64  `json:"disabled_time,omitempty"`
	Reason       string `json:"reason,omitempty"`
	KeyPreview   string `json:"key_preview"` // first 10 chars of key for identification
}

// ManageMultiKeys handles multi-key management operations
func ManageMultiKeys(c *gin.Context) {
	request := MultiKeyManageRequest{}
	err := c.ShouldBindJSON(&request)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	if !callerOwnsChannels(c, request.ChannelId) {
		return
	}
	// Key status shares channel_info with the polling cursor and
	// UpdateChannelStatus; read and write it under the same lock.
	lock := model.GetChannelPollingLock(request.ChannelId)
	lock.Lock()
	defer lock.Unlock()

	channel, err := model.GetChannelById(request.ChannelId, true)
	if err != nil {
		common.ApiErrorT(c, "Channel does not exist")
		return
	}

	if !channel.ChannelInfo.IsMultiKey {
		common.ApiErrorT(c, "This channel is not in multi-key mode")
		return
	}
	if multiKeyActionRequiresSensitiveWrite(request.Action) &&
		!callerCan(c, authz.ChannelSensitiveWrite) {
		common.ApiErrorT(c, "Unauthorized, insufficient privileges")
		return
	}

	// get_key_status 为只读查询，不记录审计；其余为修改操作，记录审计并跳过中间件兜底。
	if request.Action == "get_key_status" {
		markAuditLogged(c)
	} else {
		recordManageAudit(c, "channel.multi_key_manage", map[string]any{
			"action": request.Action,
			"id":     channel.Id,
		})
	}

	switch request.Action {
	case "get_key_status":
		keys := channel.GetKeys()

		// Default pagination parameters
		page := request.Page
		pageSize := request.PageSize
		if page <= 0 {
			page = 1
		}
		if pageSize <= 0 {
			pageSize = 50 // Default page size
		} else if pageSize > 100 {
			pageSize = 100
		}

		// Statistics for all keys (unchanged by filtering)
		var enabledCount, manualDisabledCount, autoDisabledCount int

		// Build all key status data first
		var allKeyStatusList []KeyStatus
		for i, key := range keys {
			status := 1 // default enabled
			var disabledTime int64
			var reason string

			if channel.ChannelInfo.MultiKeyStatusList != nil {
				if s, exists := channel.ChannelInfo.MultiKeyStatusList[i]; exists {
					status = s
				}
			}

			// Count for statistics (all keys)
			switch status {
			case 1:
				enabledCount++
			case 2:
				manualDisabledCount++
			case 3:
				autoDisabledCount++
			}

			if status != 1 {
				if channel.ChannelInfo.MultiKeyDisabledTime != nil {
					disabledTime = channel.ChannelInfo.MultiKeyDisabledTime[i]
				}
				if channel.ChannelInfo.MultiKeyDisabledReason != nil {
					reason = channel.ChannelInfo.MultiKeyDisabledReason[i]
				}
			}

			keyPreview := "********"
			if c.GetInt("role") == common.RoleRootUser {
				keyPreview = key
				if preview, ok := service.PluginCredentialPreview(key); ok {
					keyPreview = preview
				} else if len(key) > 10 {
					keyPreview = key[:10] + "..."
				}
			}

			allKeyStatusList = append(allKeyStatusList, KeyStatus{
				Index:        i,
				Status:       status,
				DisabledTime: disabledTime,
				Reason:       reason,
				KeyPreview:   keyPreview,
			})
		}

		// Apply status filter if specified
		var filteredKeyStatusList []KeyStatus
		if request.Status != nil {
			for _, keyStatus := range allKeyStatusList {
				if keyStatus.Status == *request.Status {
					filteredKeyStatusList = append(filteredKeyStatusList, keyStatus)
				}
			}
		} else {
			filteredKeyStatusList = allKeyStatusList
		}

		// Calculate pagination based on filtered results
		filteredTotal := len(filteredKeyStatusList)
		totalPages := (filteredTotal + pageSize - 1) / pageSize
		if totalPages == 0 {
			totalPages = 1
		}
		if page > totalPages {
			page = totalPages
		}

		// Calculate range for current page
		start := (page - 1) * pageSize
		end := min(start+pageSize, filteredTotal)

		// Get the page data
		var pageKeyStatusList []KeyStatus
		if start < filteredTotal {
			pageKeyStatusList = filteredKeyStatusList[start:end]
		}

		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"message": "",
			"data": MultiKeyStatusResponse{
				Keys:                pageKeyStatusList,
				Total:               filteredTotal, // Total of filtered results
				Page:                page,
				PageSize:            pageSize,
				TotalPages:          totalPages,
				EnabledCount:        enabledCount,        // Overall statistics
				ManualDisabledCount: manualDisabledCount, // Overall statistics
				AutoDisabledCount:   autoDisabledCount,   // Overall statistics
			},
		})
		return

	case "disable_key":
		if request.KeyIndex == nil {
			common.ApiErrorT(c, "No key index specified to disable")
			return
		}

		keyIndex := *request.KeyIndex
		if keyIndex < 0 || keyIndex >= channel.ChannelInfo.MultiKeySize {
			common.ApiErrorT(c, "Key index out of range")
			return
		}

		shouldCloseWebSocket := false
		err = saveManagedKeyStatus(channel.Id, func(stored *model.Channel) error {
			if stored.ChannelInfo.MultiKeyStatusList == nil {
				stored.ChannelInfo.MultiKeyStatusList = make(map[int]int)
			}
			if stored.ChannelInfo.MultiKeyDisabledTime == nil {
				stored.ChannelInfo.MultiKeyDisabledTime = make(map[int]int64)
			}
			if stored.ChannelInfo.MultiKeyDisabledReason == nil {
				stored.ChannelInfo.MultiKeyDisabledReason = make(map[int]string)
			}

			stored.ChannelInfo.MultiKeyStatusList[keyIndex] = 2 // disabled

			shouldCloseWebSocket = disableMultiKeyChannelIfUnavailable(stored)
			return nil
		})
		if err != nil {
			common.ApiError(c, err)
			return
		}
		model.InitChannelCache()
		if shouldCloseWebSocket {
			closeActiveChannelWebSockets([]int{channel.Id})
		}
		common.ApiSuccessT(c, "Key disabled", nil)
		return

	case "enable_key":
		if request.KeyIndex == nil {
			common.ApiErrorT(c, "No key index specified to enable")
			return
		}

		keyIndex := *request.KeyIndex
		if keyIndex < 0 || keyIndex >= channel.ChannelInfo.MultiKeySize {
			common.ApiErrorT(c, "Key index out of range")
			return
		}

		err = saveManagedKeyStatus(channel.Id, func(stored *model.Channel) error {
			// 从状态列表中删除该密钥的记录，使其回到默认启用状态
			delete(stored.ChannelInfo.MultiKeyStatusList, keyIndex)
			delete(stored.ChannelInfo.MultiKeyDisabledTime, keyIndex)
			delete(stored.ChannelInfo.MultiKeyDisabledReason, keyIndex)
			restoreMultiKeyChannelIfAvailable(stored)
			return nil
		})
		if err != nil {
			common.ApiError(c, err)
			return
		}

		model.InitChannelCache()
		common.ApiSuccessT(c, "Key enabled", nil)
		return

	case "enable_all_keys":
		// 清空所有禁用状态，使所有密钥回到默认启用状态
		var enabledCount int
		err = saveManagedKeyStatus(channel.Id, func(stored *model.Channel) error {
			enabledCount = len(stored.ChannelInfo.MultiKeyStatusList)
			stored.ChannelInfo.MultiKeyStatusList = make(map[int]int)
			stored.ChannelInfo.MultiKeyDisabledTime = make(map[int]int64)
			stored.ChannelInfo.MultiKeyDisabledReason = make(map[int]string)
			restoreMultiKeyChannelIfAvailable(stored)
			return nil
		})
		if err != nil {
			common.ApiError(c, err)
			return
		}

		model.InitChannelCache()
		common.ApiSuccessT(c, "Enabled {{count}} keys", nil, map[string]any{"count": enabledCount})
		return

	case "disable_all_keys":
		// 禁用所有启用的密钥
		var disabledCount int
		shouldCloseWebSocket := false
		err = saveManagedKeyStatus(channel.Id, func(stored *model.Channel) error {
			if stored.ChannelInfo.MultiKeyStatusList == nil {
				stored.ChannelInfo.MultiKeyStatusList = make(map[int]int)
			}
			if stored.ChannelInfo.MultiKeyDisabledTime == nil {
				stored.ChannelInfo.MultiKeyDisabledTime = make(map[int]int64)
			}
			if stored.ChannelInfo.MultiKeyDisabledReason == nil {
				stored.ChannelInfo.MultiKeyDisabledReason = make(map[int]string)
			}

			disabledCount = 0
			for i := range stored.ChannelInfo.MultiKeySize {
				status := 1 // default enabled
				if s, exists := stored.ChannelInfo.MultiKeyStatusList[i]; exists {
					status = s
				}

				// 只禁用当前启用的密钥
				if status == 1 {
					stored.ChannelInfo.MultiKeyStatusList[i] = 2 // disabled
					disabledCount++
				}
			}

			if disabledCount == 0 {
				return common.NewMessage("No keys to disable")
			}
			shouldCloseWebSocket = disableMultiKeyChannelIfUnavailable(stored)
			return nil
		})
		if err != nil {
			common.ApiError(c, err)
			return
		}
		model.InitChannelCache()
		if shouldCloseWebSocket {
			closeActiveChannelWebSockets([]int{channel.Id})
		}
		common.ApiSuccessT(c, "Disabled {{count}} keys", nil, map[string]any{"count": disabledCount})
		return

	case "delete_key":
		if request.KeyIndex == nil {
			common.ApiErrorT(c, "No key index specified to delete")
			return
		}

		keyIndex := *request.KeyIndex
		// The keys change under the channel's key lock, from the stored ones: a
		// refresh may have replaced a credential since channel was read.
		var keyBefore string
		shouldCloseWebSocket := false
		stored, err := model.UpdateChannelLocked(channel.Id, func(stored *model.Channel) error {
			if keyIndex < 0 || keyIndex >= stored.ChannelInfo.MultiKeySize {
				return common.NewMessage("Key index out of range")
			}

			keyBefore = stored.Key
			keys := stored.GetKeys()
			var remainingKeys []string
			var newStatusList = make(map[int]int)
			var newDisabledTime = make(map[int]int64)
			var newDisabledReason = make(map[int]string)

			newIndex := 0
			for i, key := range keys {
				// 跳过要删除的密钥
				if i == keyIndex {
					continue
				}

				remainingKeys = append(remainingKeys, key)

				// 保留其他密钥的状态信息，重新索引
				if stored.ChannelInfo.MultiKeyStatusList != nil {
					if status, exists := stored.ChannelInfo.MultiKeyStatusList[i]; exists && status != 1 {
						newStatusList[newIndex] = status
					}
				}
				if stored.ChannelInfo.MultiKeyDisabledTime != nil {
					if t, exists := stored.ChannelInfo.MultiKeyDisabledTime[i]; exists {
						newDisabledTime[newIndex] = t
					}
				}
				if stored.ChannelInfo.MultiKeyDisabledReason != nil {
					if r, exists := stored.ChannelInfo.MultiKeyDisabledReason[i]; exists {
						newDisabledReason[newIndex] = r
					}
				}
				newIndex++
			}

			if len(remainingKeys) == 0 {
				return common.NewMessage("Cannot delete the last key")
			}

			// Update channel with remaining keys
			stored.Key = strings.Join(remainingKeys, "\n")
			stored.ChannelInfo.MultiKeySize = len(remainingKeys)
			stored.ChannelInfo.MultiKeyStatusList = newStatusList
			stored.ChannelInfo.MultiKeyDisabledTime = newDisabledTime
			stored.ChannelInfo.MultiKeyDisabledReason = newDisabledReason

			shouldCloseWebSocket = disableMultiKeyChannelIfUnavailable(stored)
			return nil
		})
		if err != nil {
			common.ApiError(c, err)
			return
		}
		model.InitChannelCache()
		service.RevokeRemovedChannelCredentials(stored, keyBefore, stored.Key)
		if shouldCloseWebSocket {
			closeActiveChannelWebSockets([]int{channel.Id})
		}
		common.ApiSuccessT(c, "Key deleted", nil)
		return

	case "delete_disabled_keys":
		// As delete_key, from the stored keys under the channel's key lock.
		var keyBefore string
		var deletedCount int
		shouldCloseWebSocket := false
		stored, err := model.UpdateChannelLocked(channel.Id, func(stored *model.Channel) error {
			keyBefore = stored.Key
			keys := stored.GetKeys()
			var remainingKeys []string
			var newStatusList = make(map[int]int)
			var newDisabledTime = make(map[int]int64)
			var newDisabledReason = make(map[int]string)

			newIndex := 0
			for i, key := range keys {
				status := 1 // default enabled
				if stored.ChannelInfo.MultiKeyStatusList != nil {
					if s, exists := stored.ChannelInfo.MultiKeyStatusList[i]; exists {
						status = s
					}
				}

				// 只删除自动禁用（status == 3）的密钥，保留启用（status == 1）和手动禁用（status == 2）的密钥
				if status == 3 {
					deletedCount++
				} else {
					remainingKeys = append(remainingKeys, key)
					// 保留非自动禁用密钥的状态信息，重新索引
					if status != 1 {
						newStatusList[newIndex] = status
						if stored.ChannelInfo.MultiKeyDisabledTime != nil {
							if t, exists := stored.ChannelInfo.MultiKeyDisabledTime[i]; exists {
								newDisabledTime[newIndex] = t
							}
						}
						if stored.ChannelInfo.MultiKeyDisabledReason != nil {
							if r, exists := stored.ChannelInfo.MultiKeyDisabledReason[i]; exists {
								newDisabledReason[newIndex] = r
							}
						}
					}
					newIndex++
				}
			}

			if deletedCount == 0 {
				return common.NewMessage("No auto-disabled keys to delete")
			}

			// Update channel with remaining keys
			stored.Key = strings.Join(remainingKeys, "\n")
			stored.ChannelInfo.MultiKeySize = len(remainingKeys)
			stored.ChannelInfo.MultiKeyStatusList = newStatusList
			stored.ChannelInfo.MultiKeyDisabledTime = newDisabledTime
			stored.ChannelInfo.MultiKeyDisabledReason = newDisabledReason

			shouldCloseWebSocket = disableMultiKeyChannelIfUnavailable(stored)
			return nil
		})
		if err != nil {
			common.ApiError(c, err)
			return
		}
		model.InitChannelCache()
		service.RevokeRemovedChannelCredentials(stored, keyBefore, stored.Key)
		if shouldCloseWebSocket {
			closeActiveChannelWebSockets([]int{channel.Id})
		}
		common.ApiSuccessT(c, "Deleted {{count}} auto-disabled keys", deletedCount, map[string]any{"count": deletedCount})
		return

	default:
		common.ApiErrorT(c, "Unsupported operation")
		return
	}
}

func multiKeyActionRequiresSensitiveWrite(action string) bool {
	return action == "delete_key" || action == "delete_disabled_keys"
}

// OllamaPullModel 拉取 Ollama 模型
func OllamaPullModel(c *gin.Context) {
	var req struct {
		ChannelID int    `json:"channel_id"`
		ModelName string `json:"model_name"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "Invalid request parameters",
		})
		return
	}

	if req.ChannelID == 0 || req.ModelName == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "Channel ID and model name are required",
		})
		return
	}

	// 获取渠道信息
	if !callerOwnsChannels(c, req.ChannelID) {
		return
	}
	channel, err := model.GetChannelById(req.ChannelID, true)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"success": false,
			"message": "Channel not found",
		})
		return
	}

	// 检查是否是 Ollama 渠道
	if channel.Type != constant.ChannelTypeOllama {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "This operation is only supported for Ollama channels",
		})
		return
	}
	if err := validateAdminChannelURLs(c, channel, true, true); err != nil {
		common.ApiError(c, err)
		return
	}

	baseURL := constant.GetChannelBaseURL(channel.Type)
	if channel.GetBaseURL() != "" {
		baseURL = channel.GetBaseURL()
	}

	key := strings.Split(channel.Key, "\n")[0]
	err = ollama.PullOllamaModel(outboundRequestContext(c), baseURL, key, req.ModelName, channel.GetSetting())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"message": fmt.Sprintf("Failed to pull model: %s", err.Error()),
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": fmt.Sprintf("Model %s pulled successfully", req.ModelName),
	})
}

// OllamaPullModelStream 流式拉取 Ollama 模型
func OllamaPullModelStream(c *gin.Context) {
	var req struct {
		ChannelID int    `json:"channel_id"`
		ModelName string `json:"model_name"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "Invalid request parameters",
		})
		return
	}

	if req.ChannelID == 0 || req.ModelName == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "Channel ID and model name are required",
		})
		return
	}

	// 获取渠道信息
	if !callerOwnsChannels(c, req.ChannelID) {
		return
	}
	channel, err := model.GetChannelById(req.ChannelID, true)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"success": false,
			"message": "Channel not found",
		})
		return
	}

	// 检查是否是 Ollama 渠道
	if channel.Type != constant.ChannelTypeOllama {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "This operation is only supported for Ollama channels",
		})
		return
	}
	if err := validateAdminChannelURLs(c, channel, true, true); err != nil {
		common.ApiError(c, err)
		return
	}

	baseURL := constant.GetChannelBaseURL(channel.Type)
	if channel.GetBaseURL() != "" {
		baseURL = channel.GetBaseURL()
	}

	// 设置 SSE 头部
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")

	key := strings.Split(channel.Key, "\n")[0]

	// 创建进度回调函数
	progressCallback := func(progress ollama.OllamaPullResponse) {
		data, _ := json.Marshal(progress)
		fmt.Fprintf(c.Writer, "data: %s\n\n", string(data))
		c.Writer.Flush()
	}

	// 执行拉取
	err = ollama.PullOllamaModelStream(outboundRequestContext(c), baseURL, key, req.ModelName, channel.GetSetting(), progressCallback)

	if err != nil {
		errorData, _ := json.Marshal(gin.H{
			"error": err.Error(),
		})
		fmt.Fprintf(c.Writer, "data: %s\n\n", string(errorData))
	} else {
		successData, _ := json.Marshal(gin.H{
			"message": fmt.Sprintf("Model %s pulled successfully", req.ModelName),
		})
		fmt.Fprintf(c.Writer, "data: %s\n\n", string(successData))
	}

	// 发送结束标志
	fmt.Fprintf(c.Writer, "data: [DONE]\n\n")
	c.Writer.Flush()
}

// OllamaDeleteModel 删除 Ollama 模型
func OllamaDeleteModel(c *gin.Context) {
	var req struct {
		ChannelID int    `json:"channel_id"`
		ModelName string `json:"model_name"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "Invalid request parameters",
		})
		return
	}

	if req.ChannelID == 0 || req.ModelName == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "Channel ID and model name are required",
		})
		return
	}

	// 获取渠道信息
	if !callerOwnsChannels(c, req.ChannelID) {
		return
	}
	channel, err := model.GetChannelById(req.ChannelID, true)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"success": false,
			"message": "Channel not found",
		})
		return
	}

	// 检查是否是 Ollama 渠道
	if channel.Type != constant.ChannelTypeOllama {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "This operation is only supported for Ollama channels",
		})
		return
	}
	if err := validateAdminChannelURLs(c, channel, true, true); err != nil {
		common.ApiError(c, err)
		return
	}

	baseURL := constant.GetChannelBaseURL(channel.Type)
	if channel.GetBaseURL() != "" {
		baseURL = channel.GetBaseURL()
	}

	key := strings.Split(channel.Key, "\n")[0]
	err = ollama.DeleteOllamaModel(outboundRequestContext(c), baseURL, key, req.ModelName, channel.GetSetting())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"message": fmt.Sprintf("Failed to delete model: %s", err.Error()),
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": fmt.Sprintf("Model %s deleted successfully", req.ModelName),
	})
}

// OllamaVersion 获取 Ollama 服务版本信息
func OllamaVersion(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "Invalid channel id",
		})
		return
	}

	channel, err := model.GetChannelById(id, true)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"success": false,
			"message": "Channel not found",
		})
		return
	}

	if channel.Type != constant.ChannelTypeOllama {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "This operation is only supported for Ollama channels",
		})
		return
	}
	if err := validateAdminChannelURLs(c, channel, true, true); err != nil {
		common.ApiError(c, err)
		return
	}

	baseURL := constant.GetChannelBaseURL(channel.Type)
	if channel.GetBaseURL() != "" {
		baseURL = channel.GetBaseURL()
	}

	key := strings.Split(channel.Key, "\n")[0]
	version, err := ollama.FetchOllamaVersion(outboundRequestContext(c), baseURL, key, channel.GetSetting())
	if err != nil {
		common.ApiErrorT(c, "Failed to fetch Ollama version: {{error}}", map[string]any{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"version": version,
		},
	})
}

// channelMatchesTargetID includes historical targets retained after repush.
func channelMatchesTargetID(raw string, target int64) bool {
	var entries []struct {
		RID int64 `json:"rid"`
	}
	if json.Unmarshal([]byte(raw), &entries) != nil {
		return false
	}
	for _, entry := range entries {
		if target > 0 && entry.RID == target {
			return true
		}
	}
	return false
}
