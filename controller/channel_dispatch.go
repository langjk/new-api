package controller

import (
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/gin-gonic/gin"
)

type ChannelRepushRequest struct {
	Downstream      string `json:"downstream"`
	DownstreamGroup string `json:"downstream_group"`
}

// RepushChannelDispatch queues a manual re-push for root operators. The
// dispatcher validates the live target before creating a downstream channel.
func RepushChannelDispatch(c *gin.Context) {
	if c.GetInt("role") < common.RoleRootUser {
		common.ApiErrorT(c, "Unauthorized, insufficient privileges")
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var req ChannelRepushRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	req.Downstream = strings.TrimSpace(req.Downstream)
	req.DownstreamGroup = strings.TrimSpace(req.DownstreamGroup)
	if req.Downstream == "" || len(req.Downstream) > 64 || req.DownstreamGroup == "" || len(req.DownstreamGroup) > 255 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if _, err := model.GetChannelById(id, false); err != nil {
		common.ApiErrorT(c, "Channel not found")
		return
	}
	if err := model.CreateDispatchRequest(id, req.Downstream, req.DownstreamGroup, c.GetInt("id")); err != nil {
		common.ApiError(c, err)
		return
	}
	recordManageAudit(c, "channel.dispatch_repush", map[string]any{
		"id": id, "downstream": req.Downstream, "downstream_group": req.DownstreamGroup,
	})
	common.ApiSuccess(c, nil)
}

func BindChannelDispatch(c *gin.Context) {
	if c.GetInt("role") < common.RoleRootUser {
		common.ApiErrorT(c, "Unauthorized, insufficient privileges")
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var req struct {
		MasterGroup     string `json:"master_group"`
		RemoteChannelId int    `json:"remote_channel_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	req.MasterGroup = strings.TrimSpace(req.MasterGroup)
	if req.RemoteChannelId <= 0 || req.RemoteChannelId > 2147483647 || len(req.MasterGroup) > 255 || strings.Contains(req.MasterGroup, ",") ||
		!strings.Contains(req.MasterGroup, "-") || !ratio_setting.ContainsGroupRatio(req.MasterGroup) {
		common.ApiErrorT(c, "Select a registered downstream group and a positive channel ID")
		return
	}
	request, err := model.RequestDispatchBinding(id, req.MasterGroup, req.RemoteChannelId, c.GetInt("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	recordManageAudit(c, "channel.dispatch_bind", map[string]any{
		"id": id, "master_group": req.MasterGroup, "remote_channel_id": req.RemoteChannelId,
	})
	common.ApiSuccess(c, request)
}

func GetChannelDispatchBindings(c *gin.Context) {
	if c.GetInt("role") < common.RoleRootUser {
		common.ApiErrorT(c, "Unauthorized, insufficient privileges")
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	requests := make([]model.DispatchBindingRequest, 0)
	if err := model.DB.Where("channel_id = ?", id).Order("id DESC").Find(&requests).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, requests)
}
