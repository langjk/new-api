package controller

import (
	"net/http"
	"os"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

type downstreamUsagePoint struct {
	CreatedAt int64  `json:"created_at"`
	ModelName string `json:"model_name"`
	Quota     int64  `json:"quota"`
	TokenUsed int64  `json:"token_used"`
	Count     int64  `json:"count"`
}
type downstreamUsageSite struct {
	Name          string                 `json:"name"`
	UpdatedAt     int64                  `json:"updated_at"`
	AvailableFrom int64                  `json:"available_from"`
	Error         string                 `json:"error"`
	Data          []downstreamUsagePoint `json:"data"`
}

// GetDownstreamUsage serves only sanitized local snapshots. No remote credentials
// or browser-controlled downstream URLs are involved in this request.
func GetDownstreamUsage(c *gin.Context) {
	if c.GetInt("role") < common.RoleCommonUser {
		common.ApiErrorT(c, "Unauthorized, insufficient privileges")
		return
	}
	start, end, ok := parseFlowQuotaTimeRange(c)
	if !ok {
		return
	}
	var sites []downstreamUsageSite
	loaded := false
	if model.DB != nil {
		if raw, err := model.GetDispatchSnapshot(model.DispatchSnapshotSites); err == nil && raw != "" {
			if common.UnmarshalJsonStr(raw, &sites) == nil {
				loaded = true
			}
		}
	}
	if !loaded {
		path := os.Getenv("DOWNSTREAM_USAGE_SNAPSHOT")
		if path == "" {
			path = "/data/downstream-usage.json"
		}
		data, err := os.ReadFile(path)
		var snapshot struct {
			Sites []downstreamUsageSite `json:"sites"`
		}
		if err != nil || common.Unmarshal(data, &snapshot) != nil {
			common.ApiErrorT(c, "Downstream statistics are not available yet")
			return
		}
		sites = snapshot.Sites
	}
	for i := range sites {
		filtered := make([]downstreamUsagePoint, 0)
		for _, row := range sites[i].Data {
			if row.CreatedAt >= start && row.CreatedAt <= end {
				filtered = append(filtered, row)
			}
		}
		sites[i].Data = filtered
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": sites})
}
