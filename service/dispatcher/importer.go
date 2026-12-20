package dispatcher

import (
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	_ "github.com/glebarez/go-sqlite"
	"github.com/joho/godotenv"
	"gopkg.in/yaml.v3"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var envPlaceholderRe = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

type ImportStateReport struct {
	Identities  int `json:"identities"`
	Mappings    int `json:"mappings"`
	Histories   int `json:"histories"`
	RemoteNames int `json:"remote_names"`
	Groups      int `json:"groups"`
	Settlements int `json:"settlements"`
	HealthRows  int `json:"health_rows"`
	Metas       int `json:"metas"`
}

func interpolateYAMLValue(v any, allowEnv bool) (any, error) {
	switch val := v.(type) {
	case string:
		var missing []string
		replaced := envPlaceholderRe.ReplaceAllStringFunc(val, func(match string) string {
			sub := envPlaceholderRe.FindStringSubmatch(match)
			name := sub[1]
			if !allowEnv {
				missing = append(missing, name)
				return match
			}
			envVal, ok := os.LookupEnv(name)
			if !ok {
				missing = append(missing, name)
				return match
			}
			return envVal
		})
		if len(missing) > 0 {
			if !allowEnv {
				return nil, fmt.Errorf("YAML contains unresolved environment placeholders (%s); replace them with literal values or run the CLI importer", strings.Join(missing, ", "))
			}
			return nil, fmt.Errorf("missing environment variable(s): %s", strings.Join(missing, ", "))
		}
		return replaced, nil
	case map[string]any:
		out := make(map[string]any, len(val))
		for k, item := range val {
			next, err := interpolateYAMLValue(item, allowEnv)
			if err != nil {
				return nil, err
			}
			out[k] = next
		}
		return out, nil
	case []any:
		out := make([]any, len(val))
		for i, item := range val {
			next, err := interpolateYAMLValue(item, allowEnv)
			if err != nil {
				return nil, err
			}
			out[i] = next
		}
		return out, nil
	default:
		return v, nil
	}
}

func mapGet(m map[string]any, key string) map[string]any {
	if m == nil {
		return nil
	}
	sub, _ := m[key].(map[string]any)
	return sub
}

func mapString(m map[string]any, key string, fallback string) string {
	if m == nil {
		return fallback
	}
	v, ok := m[key]
	if !ok || v == nil {
		return fallback
	}
	switch s := v.(type) {
	case string:
		return s
	case int:
		return strconv.Itoa(s)
	case int64:
		return strconv.FormatInt(s, 10)
	case float64:
		if math.Trunc(s) == s {
			return strconv.FormatInt(int64(s), 10)
		}
		return strconv.FormatFloat(s, 'f', -1, 64)
	default:
		return fmt.Sprint(s)
	}
}

func mapInt(m map[string]any, key string, fallback int) int {
	if m == nil {
		return fallback
	}
	v, ok := m[key]
	if !ok || v == nil {
		return fallback
	}
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	case string:
		if parsed, err := strconv.Atoi(strings.TrimSpace(n)); err == nil {
			return parsed
		}
	}
	return fallback
}

func mapInt64(m map[string]any, key string, fallback int64) int64 {
	if m == nil {
		return fallback
	}
	v, ok := m[key]
	if !ok || v == nil {
		return fallback
	}
	switch n := v.(type) {
	case int:
		return int64(n)
	case int64:
		return n
	case float64:
		return int64(n)
	case string:
		if parsed, err := strconv.ParseInt(strings.TrimSpace(n), 10, 64); err == nil {
			return parsed
		}
	}
	return fallback
}

func mapFloat(m map[string]any, key string, fallback float64) float64 {
	if m == nil {
		return fallback
	}
	v, ok := m[key]
	if !ok || v == nil {
		return fallback
	}
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	case int64:
		return float64(n)
	case string:
		if parsed, err := strconv.ParseFloat(strings.TrimSpace(n), 64); err == nil {
			return parsed
		}
	}
	return fallback
}

func mapBool(m map[string]any, key string, fallback bool) bool {
	if m == nil {
		return fallback
	}
	v, ok := m[key]
	if !ok || v == nil {
		return fallback
	}
	if b, isBool := v.(bool); isBool {
		return b
	}
	return fallback
}

// ParseLegacyConfigYAML converts Shang-key dispatcher config.yaml into model.DispatchConfig.
func ParseLegacyConfigYAML(raw []byte, allowEnv bool) (model.DispatchConfig, error) {
	cfg := model.DefaultDispatchConfig()
	var parsed any
	if err := yaml.Unmarshal(raw, &parsed); err != nil {
		return cfg, fmt.Errorf("invalid YAML: %w", err)
	}
	interpolated, err := interpolateYAMLValue(parsed, allowEnv)
	if err != nil {
		return cfg, err
	}
	root, ok := interpolated.(map[string]any)
	if !ok || root == nil {
		return cfg, errors.New("YAML root must be a mapping")
	}

	master := mapGet(root, "master")
	retry := mapGet(root, "retry")
	delivery := mapGet(root, "delivery")
	usage := mapGet(root, "usage_sync")
	dinfo := mapGet(root, "dispatch_info")
	gsync := mapGet(root, "group_sync")
	azsync := mapGet(root, "azure_sync")
	oaisync := mapGet(root, "openai_sync")
	azguard := mapGet(root, "azure_tier_guard")
	routing := mapGet(root, "routing")
	transform := mapGet(root, "transform")

	cfg.PollIntervalSeconds = mapInt(master, "poll_interval_seconds", cfg.PollIntervalSeconds)
	cfg.RetryMaxAttempts = mapInt(retry, "max_attempts", cfg.RetryMaxAttempts)
	cfg.RetryBaseDelaySeconds = mapInt(retry, "base_delay_seconds", cfg.RetryBaseDelaySeconds)
	cfg.RetryMaxDelaySeconds = mapInt(retry, "max_delay_seconds", cfg.RetryMaxDelaySeconds)
	cfg.DeliveryBatch = mapInt(delivery, "batch", cfg.DeliveryBatch)
	cfg.IdempotencyNameCheck = mapBool(delivery, "idempotency_name_check", cfg.IdempotencyNameCheck)
	cfg.UsageSyncEnabled = mapBool(usage, "enabled", cfg.UsageSyncEnabled)
	cfg.UsageSyncIntervalSeconds = mapInt(usage, "interval_seconds", cfg.UsageSyncIntervalSeconds)
	cfg.UsageDeadHandling = mapBool(usage, "dead_handling", cfg.UsageDeadHandling)
	cfg.UsageDeadGroup = mapString(usage, "dead_group", cfg.UsageDeadGroup)
	cfg.DispatchInfoEnabled = mapBool(dinfo, "enabled", cfg.DispatchInfoEnabled)
	cfg.QuotaPerUnit = mapInt64(dinfo, "quota_per_unit", cfg.QuotaPerUnit)
	cfg.GroupSyncEnabled = mapBool(gsync, "enabled", cfg.GroupSyncEnabled)
	cfg.GroupSyncIntervalSeconds = mapInt(gsync, "interval_seconds", cfg.GroupSyncIntervalSeconds)
	cfg.GroupSyncDefaultRatio = mapFloat(gsync, "default_ratio", cfg.GroupSyncDefaultRatio)
	if rawSkip, ok := gsync["skip_groups"].([]any); ok {
		cfg.GroupSyncSkip = make([]string, 0, len(rawSkip))
		for _, item := range rawSkip {
			if s, okStr := item.(string); okStr && s != "" {
				cfg.GroupSyncSkip = append(cfg.GroupSyncSkip, s)
			}
		}
	}
	cfg.AzureSyncEnabled = mapBool(azsync, "enabled", cfg.AzureSyncEnabled)
	cfg.AzureSyncIntervalSeconds = mapInt(azsync, "interval_seconds", cfg.AzureSyncIntervalSeconds)
	cfg.AzureDefaultAPIVersion = mapString(azsync, "api_version", cfg.AzureDefaultAPIVersion)
	cfg.OpenAISyncEnabled = mapBool(oaisync, "enabled", cfg.OpenAISyncEnabled)
	cfg.OpenAISyncIntervalSeconds = mapInt(oaisync, "interval_seconds", cfg.OpenAISyncIntervalSeconds)
	cfg.AzureGuardEnabled = mapBool(azguard, "enabled", cfg.AzureGuardEnabled)
	cfg.AzureGuardKeyword = mapString(azguard, "keyword", cfg.AzureGuardKeyword)
	cfg.AzureGuardMinTier = mapInt(azguard, "min_tier", cfg.AzureGuardMinTier)

	cfg.RoutingMode = mapString(routing, "mode", "exact")
	cfg.RouteSeparator = mapString(routing, "separator", "-")
	cfg.UnmatchedPolicy = mapString(root, "unmatched_policy", "skip")
	cfg.TransformNamePrefix = mapString(transform, "name_prefix", "")

	if rawDownstreams := mapGet(root, "downstreams"); len(rawDownstreams) > 0 {
		names := make([]string, 0, len(rawDownstreams))
		for name := range rawDownstreams {
			names = append(names, name)
		}
		slices.Sort(names)
		cfg.Downstreams = make([]model.DispatchDownstreamConfig, 0, len(names))
		for _, name := range names {
			entry, ok := rawDownstreams[name].(map[string]any)
			if !ok {
				continue
			}
			auth := mapGet(entry, "auth")
			overrides := mapGet(entry, "overrides")
			ds := model.DispatchDownstreamConfig{
				Name:           name,
				BaseURL:        strings.TrimRight(mapString(entry, "base_url", ""), "/"),
				AuthMode:       mapString(auth, "mode", "token"),
				Token:          mapString(auth, "token", ""),
				UserID:         mapString(entry, "user_id", ""),
				SendUserHeader: mapBool(entry, "send_user_header", true),
				Enabled:        mapBool(entry, "enabled", true),
				Proxy:          mapString(entry, "proxy", ""),
				Overrides:      overrides,
				StatisticsMode: mapString(entry, "statistics_mode", "data"),
			}
			ds.TokenConfigured = ds.Token != ""
			cfg.Downstreams = append(cfg.Downstreams, ds)
		}
	}

	if prefixes := mapGet(routing, "prefixes"); len(prefixes) > 0 {
		cfg.RoutePrefixes = make(map[string]string, len(prefixes))
		for p, target := range prefixes {
			cfg.RoutePrefixes[p] = fmt.Sprint(target)
		}
	}
	if direct := mapGet(routing, "direct"); len(direct) > 0 {
		cfg.RouteDirect = make(map[string]string, len(direct))
		for k, v := range direct {
			cfg.RouteDirect[k] = fmt.Sprint(v)
		}
	}
	if typeRoutes := mapGet(routing, "type_routes"); len(typeRoutes) > 0 {
		cfg.RouteType = make(map[int]string, len(typeRoutes))
		for k, v := range typeRoutes {
			if n, err := strconv.Atoi(k); err == nil {
				cfg.RouteType[n] = fmt.Sprint(v)
			}
		}
	}
	if rawRoutes, ok := root["routes"].([]any); ok {
		cfg.Routes = make([]model.DispatchExactRoute, 0, len(rawRoutes))
		for _, item := range rawRoutes {
			m, okMap := item.(map[string]any)
			if !okMap {
				continue
			}
			cfg.Routes = append(cfg.Routes, model.DispatchExactRoute{
				MatchGroup:      mapString(m, "match_group", ""),
				Downstream:      mapString(m, "downstream", ""),
				DownstreamGroup: mapString(m, "downstream_group", ""),
			})
		}
	}

	return cfg, nil
}

func sqliteHasTable(db *sql.DB, name string) bool {
	var found string
	err := db.QueryRow("SELECT name FROM sqlite_master WHERE type='table' AND name=?", name).Scan(&found)
	return err == nil && found == name
}

func sqliteColumns(db *sql.DB, table string) map[string]bool {
	cols := make(map[string]bool)
	rows, err := db.Query(fmt.Sprintf("PRAGMA table_info(%s)", table))
	if err != nil {
		return cols
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, ctype string
		var notNull, pk int
		var dflt sql.NullString
		if rows.Scan(&cid, &name, &ctype, &notNull, &dflt, &pk) == nil {
			cols[name] = true
		}
	}
	return cols
}

func normalizeLegacyDownstream(ds string) string {
	if ds == "s101" {
		return "23000"
	}
	return ds
}

// ImportLegacyStateSQLite migrates an existing Shang-key dispatch-state.sqlite3 into
// new-api's primary database idempotently.
func ImportLegacyStateSQLite(sqlitePath string) (ImportStateReport, error) {
	var report ImportStateReport
	dsn := fmt.Sprintf("file:%s?mode=ro", sqlitePath)
	src, err := sql.Open("sqlite", dsn)
	if err != nil {
		return report, err
	}
	defer src.Close()
	if err := src.Ping(); err != nil {
		return report, err
	}

	err = model.DB.Transaction(func(tx *gorm.DB) error {
		identityMap := make(map[int]int)
		if sqliteHasTable(src, "dispatch_identity") {
			cols := sqliteColumns(src, "dispatch_identity")
			query := "SELECT id, channel_id, sequence, name, attempted"
			if cols["proxy_pool_id"] {
				query += ", COALESCE(proxy_pool_id, '')"
			} else {
				query += ", ''"
			}
			if cols["proxy_url"] {
				query += ", COALESCE(proxy_url, '')"
			} else {
				query += ", ''"
			}
			query += " FROM dispatch_identity ORDER BY id ASC"
			rows, qErr := src.Query(query)
			if qErr != nil {
				return qErr
			}
			defer rows.Close()
			for rows.Next() {
				var oldID, cid, seq, attempted int
				var name, proxyPoolID, proxyURL string
				if err := rows.Scan(&oldID, &cid, &seq, &name, &attempted, &proxyPoolID, &proxyURL); err != nil {
					return err
				}
				var existing model.DispatchIdentity
				findErr := tx.Where("name = ?", name).First(&existing).Error
				if errors.Is(findErr, gorm.ErrRecordNotFound) {
					row := model.DispatchIdentity{
						ChannelId:   cid,
						Sequence:    seq,
						Name:        name,
						Attempted:   attempted != 0,
						ProxyPoolId: proxyPoolID,
						ProxyURL:    proxyURL,
					}
					if err := tx.Create(&row).Error; err != nil {
						return err
					}
					identityMap[oldID] = row.Id
					report.Identities++
				} else if findErr != nil {
					return findErr
				} else {
					identityMap[oldID] = existing.Id
				}
			}
		}

		if sqliteHasTable(src, "dispatch") {
			cols := sqliteColumns(src, "dispatch")
			selectExpr := func(col string, fallback string) string {
				if cols[col] {
					return col
				}
				return fallback
			}
			query := fmt.Sprintf(
				"SELECT channel_id, downstream, COALESCE(%s,''), status, remote_channel_id, %s, %s, %s, %s, attempts, next_attempt_at, last_error, created_at, updated_at FROM dispatch",
				selectExpr("downstream_group", "''"),
				selectExpr("used_quota", "NULL"),
				selectExpr("ban_reason", "NULL"),
				selectExpr("ban_time", "NULL"),
				selectExpr("identity_id", "NULL"),
			)
			rows, qErr := src.Query(query)
			if qErr != nil {
				return qErr
			}
			defer rows.Close()
			for rows.Next() {
				var cid, attempts int
				var ds, dsGroup, status string
				var remoteID, oldIdentityID sql.NullInt64
				var usedQuota, banTime sql.NullInt64
				var banReason, lastError sql.NullString
				var nextAttempt, createdAt, updatedAt float64
				if err := rows.Scan(&cid, &ds, &dsGroup, &status, &remoteID, &usedQuota, &banReason, &banTime, &oldIdentityID, &attempts, &nextAttempt, &lastError, &createdAt, &updatedAt); err != nil {
					return err
				}
				ds = normalizeLegacyDownstream(ds)
				exhausted := math.IsInf(nextAttempt, 1) || math.IsNaN(nextAttempt) || nextAttempt > 1e15
				nextAttemptSec := int64(0)
				if !exhausted && nextAttempt > 0 {
					nextAttemptSec = int64(nextAttempt)
				}
				row := model.DispatchMapping{
					ChannelId:       cid,
					Downstream:      ds,
					DownstreamGroup: dsGroup,
					Status:          status,
					Attempts:        attempts,
					Exhausted:       exhausted,
					NextAttemptAt:   nextAttemptSec,
					CreatedAt:       int64(createdAt),
					UpdatedAt:       int64(updatedAt),
				}
				if remoteID.Valid {
					v := int(remoteID.Int64)
					row.RemoteChannelId = &v
				}
				if usedQuota.Valid {
					v := usedQuota.Int64
					row.UsedQuota = &v
				}
				if banReason.Valid {
					v := banReason.String
					row.BanReason = &v
				}
				if banTime.Valid {
					v := banTime.Int64
					row.BanTime = &v
				}
				if oldIdentityID.Valid {
					if mapped, ok := identityMap[int(oldIdentityID.Int64)]; ok {
						row.IdentityId = &mapped
					}
				}
				if lastError.Valid {
					v := lastError.String
					row.LastError = &v
				}
				if err := tx.Clauses(clause.OnConflict{
					Columns: []clause.Column{{Name: "channel_id"}, {Name: "downstream"}, {Name: "downstream_group"}},
					DoUpdates: clause.AssignmentColumns([]string{
						"status", "remote_channel_id", "used_quota", "ban_reason", "ban_time",
						"identity_id", "attempts", "exhausted", "next_attempt_at", "last_error", "updated_at",
					}),
				}).Create(&row).Error; err != nil {
					return err
				}
				report.Mappings++
			}
		}

		if sqliteHasTable(src, "dispatch_history") {
			rows, qErr := src.Query("SELECT channel_id, downstream, COALESCE(downstream_group,''), status, remote_channel_id, used_quota, ban_reason, ban_time, retired_at FROM dispatch_history ORDER BY id ASC")
			if qErr != nil {
				return qErr
			}
			defer rows.Close()
			for rows.Next() {
				var cid, rid int
				var ds, dsGroup, status string
				var usedQuota, banTime sql.NullInt64
				var banReason sql.NullString
				var retiredAt float64
				if err := rows.Scan(&cid, &ds, &dsGroup, &status, &rid, &usedQuota, &banReason, &banTime, &retiredAt); err != nil {
					return err
				}
				ds = normalizeLegacyDownstream(ds)
				retiredSec := int64(retiredAt)
				var existingCount int64
				if err := tx.Model(&model.DispatchHistory{}).
					Where("channel_id = ? AND downstream = ? AND downstream_group = ? AND remote_channel_id = ? AND retired_at = ?",
						cid, ds, dsGroup, rid, retiredSec).Count(&existingCount).Error; err != nil {
					return err
				}
				if existingCount > 0 {
					continue
				}
				row := model.DispatchHistory{
					ChannelId:       cid,
					Downstream:      ds,
					DownstreamGroup: dsGroup,
					Status:          status,
					RemoteChannelId: rid,
					RetiredAt:       retiredSec,
				}
				if usedQuota.Valid {
					v := usedQuota.Int64
					row.UsedQuota = &v
				}
				if banReason.Valid {
					v := banReason.String
					row.BanReason = &v
				}
				if banTime.Valid {
					v := banTime.Int64
					row.BanTime = &v
				}
				if err := tx.Create(&row).Error; err != nil {
					return err
				}
				report.Histories++
			}
		}

		if sqliteHasTable(src, "dispatch_remote_names") {
			rows, qErr := src.Query("SELECT downstream, remote_channel_id, name FROM dispatch_remote_names")
			if qErr != nil {
				return qErr
			}
			defer rows.Close()
			for rows.Next() {
				var ds, name string
				var rid int
				if err := rows.Scan(&ds, &rid, &name); err != nil {
					return err
				}
				row := model.DispatchRemoteName{
					Downstream:      normalizeLegacyDownstream(ds),
					RemoteChannelId: rid,
					Name:            name,
				}
				if err := tx.Clauses(clause.OnConflict{
					Columns:   []clause.Column{{Name: "downstream"}, {Name: "remote_channel_id"}},
					DoUpdates: clause.AssignmentColumns([]string{"name"}),
				}).Create(&row).Error; err != nil {
					return err
				}
				report.RemoteNames++
			}
		}

		if sqliteHasTable(src, "channel_group") {
			cols := sqliteColumns(src, "channel_group")
			query := "SELECT channel_id, COALESCE(group_seen,''), "
			if cols["group_before_dead"] {
				query += "group_before_dead, "
			} else {
				query += "NULL, "
			}
			query += "COALESCE(updated_at, 0) FROM channel_group"
			rows, qErr := src.Query(query)
			if qErr != nil {
				return qErr
			}
			defer rows.Close()
			for rows.Next() {
				var cid int
				var groupSeen string
				var groupBeforeDead sql.NullString
				var updatedAt float64
				if err := rows.Scan(&cid, &groupSeen, &groupBeforeDead, &updatedAt); err != nil {
					return err
				}
				row := model.DispatchChannelGroup{
					ChannelId: cid,
					GroupSeen: groupSeen,
					UpdatedAt: int64(updatedAt),
				}
				if groupBeforeDead.Valid {
					v := groupBeforeDead.String
					row.GroupBeforeDead = &v
				}
				if err := tx.Clauses(clause.OnConflict{
					Columns:   []clause.Column{{Name: "channel_id"}},
					DoUpdates: clause.AssignmentColumns([]string{"group_seen", "group_before_dead", "updated_at"}),
				}).Create(&row).Error; err != nil {
					return err
				}
				report.Groups++
			}
		}

		if sqliteHasTable(src, "usage_settlement") {
			rows, qErr := src.Query("SELECT downstream, remote_channel_id, due_at, completed_at FROM usage_settlement")
			if qErr != nil {
				return qErr
			}
			defer rows.Close()
			for rows.Next() {
				var ds string
				var rid int
				var dueAt float64
				var completedAt sql.NullFloat64
				if err := rows.Scan(&ds, &rid, &dueAt, &completedAt); err != nil {
					return err
				}
				row := model.DispatchUsageSettlement{
					Downstream:      normalizeLegacyDownstream(ds),
					RemoteChannelId: rid,
					DueAt:           int64(dueAt),
				}
				if completedAt.Valid {
					v := int64(completedAt.Float64)
					row.CompletedAt = &v
				}
				if err := tx.Clauses(clause.OnConflict{
					Columns:   []clause.Column{{Name: "downstream"}, {Name: "remote_channel_id"}},
					DoUpdates: clause.AssignmentColumns([]string{"due_at", "completed_at"}),
				}).Create(&row).Error; err != nil {
					return err
				}
				report.Settlements++
			}
		}

		if sqliteHasTable(src, "downstream_health") {
			rows, qErr := src.Query("SELECT downstream, remote_channel_id, status, checked_at FROM downstream_health")
			if qErr != nil {
				return qErr
			}
			defer rows.Close()
			for rows.Next() {
				var ds string
				var rid int
				var status sql.NullInt64
				var checkedAt float64
				if err := rows.Scan(&ds, &rid, &status, &checkedAt); err != nil {
					return err
				}
				row := model.DispatchDownstreamHealth{
					Downstream:      normalizeLegacyDownstream(ds),
					RemoteChannelId: rid,
					CheckedAtMs:     int64(checkedAt * 1000),
				}
				if status.Valid {
					v := int(status.Int64)
					row.Status = &v
				}
				if err := tx.Clauses(clause.OnConflict{
					Columns:   []clause.Column{{Name: "downstream"}, {Name: "remote_channel_id"}},
					DoUpdates: clause.AssignmentColumns([]string{"status", "checked_at_ms"}),
				}).Create(&row).Error; err != nil {
					return err
				}
				report.HealthRows++
			}
		}

		if sqliteHasTable(src, "meta") {
			rows, qErr := src.Query("SELECT key, COALESCE(value,'') FROM meta")
			if qErr != nil {
				return qErr
			}
			defer rows.Close()
			for rows.Next() {
				var key, val string
				if err := rows.Scan(&key, &val); err != nil {
					return err
				}
				row := model.DispatchMeta{Key: key, Value: val}
				if err := tx.Clauses(clause.OnConflict{
					Columns:   []clause.Column{{Name: "key"}},
					DoUpdates: clause.AssignmentColumns([]string{"value"}),
				}).Create(&row).Error; err != nil {
					return err
				}
				report.Metas++
			}
		}

		return nil
	})
	return report, err
}

// ImportLegacySnapshotJSON imports an existing downstream-usage.json into dispatch_snapshots.
func ImportLegacySnapshotJSON(snapshotPath string) error {
	raw, err := os.ReadFile(snapshotPath)
	if err != nil {
		return err
	}
	var parsed map[string]any
	if err := common.Unmarshal(raw, &parsed); err != nil {
		return err
	}
	now := time.Now().Unix()
	if sites, ok := parsed["sites"]; ok && sites != nil {
		encoded, err := common.Marshal(sites)
		if err != nil {
			return err
		}
		if err := model.SaveDispatchSnapshot(model.DispatchSnapshotSites, string(encoded), now); err != nil {
			return err
		}
	}
	if totals, ok := parsed["channel_totals"]; ok && totals != nil {
		encoded, err := common.Marshal(totals)
		if err != nil {
			return err
		}
		if err := model.SaveDispatchSnapshot(model.DispatchSnapshotChannelTotals, string(encoded), now); err != nil {
			return err
		}
	}
	return nil
}

// RunCLI executes `new-api dispatcher <subcommand>` commands for operational migration.
func RunCLI(args []string, stdout io.Writer, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "import" {
		fmt.Fprintln(stderr, "Usage: new-api dispatcher import [--config config.yaml] [--state dispatch-state.sqlite3] [--snapshot downstream-usage.json] [--enable]")
		return 2
	}
	fs := flag.NewFlagSet("dispatcher import", flag.ContinueOnError)
	fs.SetOutput(stderr)
	configPath := fs.String("config", "", "Path to legacy Shang-key dispatcher config.yaml")
	statePath := fs.String("state", "", "Path to legacy Shang-key dispatch-state.sqlite3")
	snapshotPath := fs.String("snapshot", "", "Path to legacy downstream-usage.json snapshot")
	enable := fs.Bool("enable", false, "Enable the built-in dispatcher after importing config")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if *configPath == "" && *statePath == "" && *snapshotPath == "" {
		fmt.Fprintln(stderr, "At least one of --config, --state, or --snapshot must be specified")
		return 2
	}

	_ = godotenv.Load(".env")
	common.InitEnv()
	if err := model.InitDB(); err != nil {
		fmt.Fprintf(stderr, "failed to initialize database: %v\n", err)
		return 1
	}
	defer func() { _ = model.CloseDB() }()

	if *configPath != "" {
		raw, err := os.ReadFile(*configPath)
		if err != nil {
			fmt.Fprintf(stderr, "failed to read config YAML: %v\n", err)
			return 1
		}
		cfg, err := ParseLegacyConfigYAML(raw, true)
		if err != nil {
			fmt.Fprintf(stderr, "failed to parse config YAML: %v\n", err)
			return 1
		}
		current, err := model.GetDispatchConfig()
		if err != nil {
			fmt.Fprintf(stderr, "failed to load current config: %v\n", err)
			return 1
		}
		cfg.Revision = current.Revision
		cfg.Enabled = *enable
		if _, err := model.SaveDispatchConfig(cfg, false); err != nil {
			fmt.Fprintf(stderr, "failed to save dispatcher config: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "Imported dispatcher config: %d downstreams, enabled=%v\n", len(cfg.Downstreams), cfg.Enabled)
	}

	if *statePath != "" {
		report, err := ImportLegacyStateSQLite(*statePath)
		if err != nil {
			fmt.Fprintf(stderr, "failed to import state sqlite: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "Imported legacy state: identities=%d mappings=%d histories=%d remote_names=%d groups=%d settlements=%d health=%d metas=%d\n",
			report.Identities, report.Mappings, report.Histories, report.RemoteNames, report.Groups, report.Settlements, report.HealthRows, report.Metas)
	}

	if *snapshotPath != "" {
		if err := ImportLegacySnapshotJSON(*snapshotPath); err != nil {
			fmt.Fprintf(stderr, "failed to import snapshot json: %v\n", err)
			return 1
		}
		fmt.Fprintln(stdout, "Imported legacy dashboard snapshot")
	}
	return 0
}
