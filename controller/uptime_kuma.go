package controller

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/console_setting"

	"github.com/gin-gonic/gin"
	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/singleflight"
)

const (
	requestTimeout     = 30 * time.Second
	httpTimeout        = 10 * time.Second
	uptimeCacheTTL     = 30 * time.Second
	uptimeMaxBodyBytes = 4 << 20
	uptimeKeySuffix    = "_24"
	apiStatusPath      = "/api/status-page/"
	apiHeartbeatPath   = "/api/status-page/heartbeat/"
)

type uptimeStatusCacheEntry struct {
	key       string
	results   []UptimeGroupResult
	expiresAt time.Time
}

var (
	uptimeStatusCacheMu sync.RWMutex
	uptimeStatusCache   uptimeStatusCacheEntry
	uptimeStatusGroup   singleflight.Group
)

type Monitor struct {
	Name   string  `json:"name"`
	Uptime float64 `json:"uptime"`
	Status int     `json:"status"`
	Group  string  `json:"group,omitempty"`
}

type UptimeGroupResult struct {
	CategoryName string    `json:"categoryName"`
	Monitors     []Monitor `json:"monitors"`
}

func getAndDecode(ctx context.Context, client *http.Client, url string, dest any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return errors.New("non-200 status")
	}

	return common.DecodeJson(io.LimitReader(resp.Body, uptimeMaxBodyBytes), dest)
}

func fetchGroupData(ctx context.Context, client *http.Client, groupConfig map[string]any) UptimeGroupResult {
	url, _ := groupConfig["url"].(string)
	slug, _ := groupConfig["slug"].(string)
	categoryName, _ := groupConfig["categoryName"].(string)

	result := UptimeGroupResult{
		CategoryName: categoryName,
		Monitors:     []Monitor{},
	}

	if url == "" || slug == "" {
		return result
	}

	baseURL := strings.TrimSuffix(url, "/")

	var statusData struct {
		PublicGroupList []struct {
			ID          int    `json:"id"`
			Name        string `json:"name"`
			MonitorList []struct {
				ID   int    `json:"id"`
				Name string `json:"name"`
			} `json:"monitorList"`
		} `json:"publicGroupList"`
	}

	var heartbeatData struct {
		HeartbeatList map[string][]struct {
			Status int `json:"status"`
		} `json:"heartbeatList"`
		UptimeList map[string]float64 `json:"uptimeList"`
	}

	g, gCtx := errgroup.WithContext(ctx)
	g.Go(func() error {
		return getAndDecode(gCtx, client, baseURL+apiStatusPath+slug, &statusData)
	})
	g.Go(func() error {
		return getAndDecode(gCtx, client, baseURL+apiHeartbeatPath+slug, &heartbeatData)
	})

	if g.Wait() != nil {
		return result
	}

	for _, pg := range statusData.PublicGroupList {
		if len(pg.MonitorList) == 0 {
			continue
		}

		for _, m := range pg.MonitorList {
			monitor := Monitor{
				Name:  m.Name,
				Group: pg.Name,
			}

			monitorID := strconv.Itoa(m.ID)

			if uptime, exists := heartbeatData.UptimeList[monitorID+uptimeKeySuffix]; exists {
				monitor.Uptime = uptime
			}

			if heartbeats, exists := heartbeatData.HeartbeatList[monitorID]; exists && len(heartbeats) > 0 {
				monitor.Status = heartbeats[0].Status
			}

			result.Monitors = append(result.Monitors, monitor)
		}
	}

	return result
}

func GetUptimeKumaStatus(c *gin.Context) {
	groups := console_setting.GetUptimeKumaGroups()
	if len(groups) == 0 {
		c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": []UptimeGroupResult{}})
		return
	}

	cacheKeyBytes, _ := common.Marshal(groups)
	cacheKey := string(cacheKeyBytes)
	now := time.Now()
	uptimeStatusCacheMu.RLock()
	if uptimeStatusCache.key == cacheKey && now.Before(uptimeStatusCache.expiresAt) {
		cached := uptimeStatusCache.results
		uptimeStatusCacheMu.RUnlock()
		c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": cached})
		return
	}
	uptimeStatusCacheMu.RUnlock()

	loaded, _, _ := uptimeStatusGroup.Do(cacheKey, func() (any, error) {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()

		client := &http.Client{
			Timeout: httpTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
		results := make([]UptimeGroupResult, len(groups))

		g, gCtx := errgroup.WithContext(ctx)
		for i, group := range groups {
			g.Go(func() error {
				results[i] = fetchGroupData(gCtx, client, group)
				return nil
			})
		}
		_ = g.Wait()

		uptimeStatusCacheMu.Lock()
		uptimeStatusCache = uptimeStatusCacheEntry{
			key:       cacheKey,
			results:   results,
			expiresAt: time.Now().Add(uptimeCacheTTL),
		}
		uptimeStatusCacheMu.Unlock()
		return results, nil
	})

	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": loaded})
}
