package controller

import (
	"errors"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

func GetOpenAITierTable(c *gin.Context) {
	table, err := model.GetOpenAITierTable()
	if err != nil {
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to load OpenAI Tier table"))
		return
	}
	common.ApiSuccess(c, table)
}

func UpdateOpenAITierTable(c *gin.Context) {
	var table model.OpenAITierTable
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
	if err := common.DecodeJson(c.Request.Body, &table); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	table, err := model.SaveOpenAITierTable(table)
	if err != nil {
		switch {
		case errors.Is(err, model.ErrOpenAITiersInvalid):
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage(model.ErrOpenAITiersInvalid.Error()))
		case errors.Is(err, model.ErrOpenAITiersConflict):
			common.ApiErrorStatus(c, http.StatusConflict, common.NewMessage(model.ErrOpenAITiersConflict.Error()))
		default:
			common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to save OpenAI Tier table"))
		}
		return
	}
	recordManageAudit(c, "openai_tiers.update", map[string]any{"count": len(table.Rows), "revision": table.Revision})
	common.ApiSuccess(c, table)
}
