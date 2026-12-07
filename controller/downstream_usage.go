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
	Name           string                 `json:"name"`
	Enabled        bool                   `json:"enabled"`
	StatisticsMode string                 `json:"statistics_mode,omitempty"`
	UpdatedAt      int64                  `json:"updated_at"`
	AvailableFrom  int64                  `json:"available_from"`
	Error          string                 `json:"error"`
	Data           []downstreamUsagePoint `json:"data"`
}

// GetDownstreamUsage serves only sanitized local snapshots. No remote credentials
// or browser-controlled downstream URLs are involved in this request.
func GetDownstreamUsage(c *gin.Context) {
	if c.GetInt("role") < common.RoleRootUser {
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
		sites[i].Enabled = true
		filtered := make([]downstreamUsagePoint, 0)
		for _, row := range sites[i].Data {
			if row.CreatedAt >= start && row.CreatedAt <= end {
				filtered = append(filtered, row)
			}
		}
		sites[i].Data = filtered
	}
	if model.DB != nil {
		if cfg, err := model.GetDispatchConfig(); err == nil && len(cfg.Downstreams) > 0 {
			byName := make(map[string]downstreamUsageSite, len(sites))
			for _, site := range sites {
				byName[site.Name] = site
			}
			merged := make([]downstreamUsageSite, 0, len(cfg.Downstreams)+len(sites))
			seen := make(map[string]bool, len(cfg.Downstreams))
			for _, ds := range cfg.Downstreams {
				seen[ds.Name] = true
				site, exists := byName[ds.Name]
				if !exists {
					site = downstreamUsageSite{
						Name: ds.Name,
						Data: make([]downstreamUsagePoint, 0),
					}
				}
				site.Enabled = ds.Enabled
				site.StatisticsMode = ds.StatisticsMode
				merged = append(merged, site)
			}
			for _, site := range sites {
				if !seen[site.Name] {
					merged = append(merged, site)
				}
			}
			sites = merged
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"success":        true,
		"data":           sites,
		"quota_per_unit": common.QuotaPerUnit,
	})
}
