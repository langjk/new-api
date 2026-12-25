package model

import (
	"cmp"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// dispatchUsageLedgerMu serializes full totals rebuilds (Lock) against
// incremental observation writes (RLock) so rebuild snapshots never drop
// concurrent sync deltas.
var dispatchUsageLedgerMu sync.RWMutex

const (
	DispatchMetaUsageLedgerV1            = "usage_ledger_v1"
	DispatchMetaUsageLedgerSince         = "usage_ledger_since"
	DispatchMetaUsageHistoryVisibleSince = "usage_history_visible_since"

	dispatchUnattributedDownstream = "__unattributed__"
	dispatchUnknownSource          = "unknown"
)

// DispatchUsageTotal stores the cumulative synchronized consumption ledger per
// (user_id, source, downstream), initialized from channels + dispatch tables
// and incremented atomically on every sync delta.
type DispatchUsageTotal struct {
	UserId     int    `json:"user_id" gorm:"primaryKey"`
	Source     string `json:"source" gorm:"type:varchar(64);primaryKey"`
	Downstream string `json:"downstream" gorm:"type:varchar(64);primaryKey"`
	Quota      int64  `json:"quota" gorm:"type:bigint;not null;default:0"`
	UpdatedAt  int64  `json:"updated_at" gorm:"type:bigint;not null;default:0"`
}

func (DispatchUsageTotal) TableName() string {
	return "dispatch_usage_totals"
}

// DispatchUsageHourly stores hourly synchronized consumption buckets per
// (hour_start, user_id, source, downstream), incremented atomically alongside
// DispatchUsageTotal on every sync delta.
type DispatchUsageHourly struct {
	HourStart  int64  `json:"hour_start" gorm:"type:bigint;primaryKey;index:idx_duh_hour_start;index:idx_duh_user_hour,priority:2"`
	UserId     int    `json:"user_id" gorm:"primaryKey;index:idx_duh_user_hour,priority:1"`
	Source     string `json:"source" gorm:"type:varchar(64);primaryKey"`
	Downstream string `json:"downstream" gorm:"type:varchar(64);primaryKey"`
	Quota      int64  `json:"quota" gorm:"type:bigint;not null;default:0"`
	UpdatedAt  int64  `json:"updated_at" gorm:"type:bigint;not null;default:0"`
}

func (DispatchUsageHourly) TableName() string {
	return "dispatch_usage_hourly"
}

// DispatchUsageLedgerDelta represents a single synchronized consumption delta
// to be applied atomically to DispatchUsageTotal and DispatchUsageHourly.
type DispatchUsageLedgerDelta struct {
	SyncedAt   int64
	UserId     int
	Source     string
	Downstream string
	DeltaQuota int64
}

// DispatchChannelCountRow holds grouped channel counts by creator and source.
type DispatchChannelCountRow struct {
	UserId int
	Source string
	Count  int64
}

// DispatchChannelUsageRow holds grouped live channel counts and cumulative
// used_quota by creator and source, used for creation-time scoped reconciliation.
type DispatchChannelUsageRow struct {
	UserId int
	Source string
	Count  int64
	Quota  int64
}

// DispatchUsageSyncDeltaRow holds aggregated sync log deltas for a time window.
type DispatchUsageSyncDeltaRow struct {
	HourStart  int64
	UserId     int
	Source     string
	Downstream string
	Quota      int64
}

// DispatchChannelSourceLabel normalizes a master channel's type and base URL
// into its dashboard source label.
func DispatchChannelSourceLabel(kind int, baseURL string) string {
	if kind == 14 {
		if parsed, err := url.Parse(baseURL); err == nil {
			host := strings.ToLower(parsed.Hostname())
			if strings.HasSuffix(host, ".azure.com") || strings.HasSuffix(host, ".azure.cn") {
				return "claude-azure"
			}
		}
		return "claude-anthropic"
	}
	switch kind {
	case 1:
		return "gpt-openai"
	case 3:
		return "gpt-azure"
	case 24:
		return "gemini-google"
	case 33:
		return "claude-aws-bedrock"
	case 41:
		return "gemini-google-vertex"
	default:
		return "channel-type-" + strconv.Itoa(kind)
	}
}

func normalizeLedgerSource(source string) string {
	source = strings.TrimSpace(source)
	if source == "" {
		return dispatchUnknownSource
	}
	return truncateString(source, 64)
}

func normalizeLedgerDownstream(downstream string) string {
	downstream = strings.TrimSpace(downstream)
	if downstream == "" {
		return dispatchUnattributedDownstream
	}
	return truncateString(downstream, 64)
}

// IsDispatchUsageLedgerReady reports whether the cumulative and hourly usage
// ledger tables have been initialized.
func IsDispatchUsageLedgerReady() bool {
	if DB == nil {
		return false
	}
	return isDispatchUsageLedgerReadyTx(silentDB())
}

func isDispatchUsageLedgerReadyTx(tx *gorm.DB) bool {
	if tx == nil {
		return false
	}
	if !tx.Migrator().HasTable(&DispatchUsageTotal{}) || !tx.Migrator().HasTable(&DispatchUsageHourly{}) {
		return false
	}
	var row DispatchMeta
	err := tx.Where(&DispatchMeta{Key: DispatchMetaUsageLedgerV1}).First(&row).Error
	return err == nil && row.Value == "1"
}

// RecordDispatchUsageLedgerDeltas atomically increments both the cumulative
// total ledger and hourly bucket ledger for the given sync deltas. Usage read from
// a downstream channel goes through ApplyDispatchUsageObservation instead, which
// also stores the quota the delta was measured from.
func RecordDispatchUsageLedgerDeltas(deltas []DispatchUsageLedgerDelta) error {
	if DB == nil || len(deltas) == 0 {
		return nil
	}
	if !silentDB().Migrator().HasTable(&DispatchUsageTotal{}) || !silentDB().Migrator().HasTable(&DispatchUsageHourly{}) {
		return nil
	}
	return runWithDeadlockRetry(func() error {
		return silentDB().Transaction(func(tx *gorm.DB) error {
			return recordDispatchUsageLedgerDeltasTx(tx, deltas)
		})
	})
}

// DispatchUsageObservation is the latest state fetched for one downstream channel.
type DispatchUsageObservation struct {
	SyncedAt        int64
	ChannelId       int
	Downstream      string
	DownstreamGroup string
	RemoteChannelId int
	UsedQuota       *int64
	BanReason       *string
	BanTime         *int64
	// Status is the new local status; empty keeps the stored one.
	Status string
}

// ApplyDispatchUsageObservation stores the observed usage of a downstream channel
// and adds its increase to the usage ledger in one transaction, so an interrupted
// sync can never advance one without the other. The increase is measured from the
// stored quota, which is returned. The row is found by remote channel id because a
// repush may have moved it from the mappings to the histories since it was read.
func ApplyDispatchUsageObservation(obs DispatchUsageObservation) (*int64, error) {
	dispatchUsageLedgerMu.RLock()
	defer dispatchUsageLedgerMu.RUnlock()
	var prev *int64
	err := runWithDeadlockRetry(func() error {
		return silentDB().Transaction(func(tx *gorm.DB) error {
			var row struct {
				Id        int
				UsedQuota *int64
			}
			target := any(&DispatchMapping{})
			for _, table := range []any{&DispatchMapping{}, &DispatchHistory{}} {
				target = table
				query := lockForUpdate(tx).Model(table).Select("id", "used_quota").
					Where("channel_id = ? AND downstream = ? AND remote_channel_id = ?",
						obs.ChannelId, obs.Downstream, obs.RemoteChannelId)
				if obs.DownstreamGroup != "" {
					query = query.Where("downstream_group = ?", obs.DownstreamGroup)
				}
				err := query.Order("id DESC").Limit(1).Scan(&row).Error
				if err != nil {
					return err
				}
				if row.Id != 0 {
					break
				}
			}
			if row.Id == 0 {
				return gorm.ErrRecordNotFound
			}
			prev = row.UsedQuota

			updates := map[string]any{"ban_reason": obs.BanReason, "ban_time": obs.BanTime}
			if obs.UsedQuota != nil {
				updates["used_quota"] = *obs.UsedQuota
			}
			if obs.Status != "" {
				updates["status"] = obs.Status
			}
			if err := tx.Model(target).Where("id = ?", row.Id).Updates(updates).Error; err != nil {
				return err
			}

			if obs.UsedQuota == nil {
				return nil
			}
			delta := *obs.UsedQuota
			if row.UsedQuota != nil {
				delta -= *row.UsedQuota
			}
			if delta == 0 || !isDispatchUsageLedgerReadyTx(tx) {
				return nil
			}
			var ch Channel
			if err := tx.Select("id", "creator_id", "type", "base_url").Where("id = ?", obs.ChannelId).
				Limit(1).Find(&ch).Error; err != nil {
				return err
			}
			source := ""
			if ch.Id != 0 {
				baseURL := ""
				if ch.BaseURL != nil {
					baseURL = *ch.BaseURL
				}
				source = DispatchChannelSourceLabel(ch.Type, baseURL)
			}
			return recordDispatchUsageLedgerDeltasTx(tx, []DispatchUsageLedgerDelta{{
				SyncedAt:   obs.SyncedAt,
				UserId:     ch.CreatorId,
				Source:     source,
				Downstream: obs.Downstream,
				DeltaQuota: delta,
			}})
		})
	})
	return prev, err
}

func recordDispatchUsageLedgerDeltasTx(tx *gorm.DB, deltas []DispatchUsageLedgerDelta) error {
	if tx == nil || len(deltas) == 0 {
		return nil
	}
	type totalKey struct {
		userId     int
		source     string
		downstream string
	}
	type hourlyKey struct {
		hourStart  int64
		userId     int
		source     string
		downstream string
	}

	now := time.Now().Unix()
	totalAgg := make(map[totalKey]int64, len(deltas))
	hourlyAgg := make(map[hourlyKey]int64, len(deltas))
	for _, d := range deltas {
		if d.DeltaQuota == 0 {
			continue
		}
		src := normalizeLedgerSource(d.Source)
		ds := normalizeLedgerDownstream(d.Downstream)
		ts := d.SyncedAt
		if ts <= 0 {
			ts = now
		}
		hour := ts - ts%3600
		totalAgg[totalKey{userId: d.UserId, source: src, downstream: ds}] += d.DeltaQuota
		hourlyAgg[hourlyKey{hourStart: hour, userId: d.UserId, source: src, downstream: ds}] += d.DeltaQuota
	}
	if len(totalAgg) == 0 && len(hourlyAgg) == 0 {
		return nil
	}

	totalKeys := make([]totalKey, 0, len(totalAgg))
	for key, delta := range totalAgg {
		if delta != 0 {
			totalKeys = append(totalKeys, key)
		}
	}
	slices.SortFunc(totalKeys, func(a, b totalKey) int {
		if a.userId != b.userId {
			return cmp.Compare(a.userId, b.userId)
		}
		if a.source != b.source {
			return strings.Compare(a.source, b.source)
		}
		return strings.Compare(a.downstream, b.downstream)
	})
	for _, key := range totalKeys {
		delta := totalAgg[key]
		row := DispatchUsageTotal{
			UserId:     key.userId,
			Source:     key.source,
			Downstream: key.downstream,
			Quota:      delta,
			UpdatedAt:  now,
		}
		if err := tx.Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "user_id"}, {Name: "source"}, {Name: "downstream"}},
			DoUpdates: clause.Assignments(map[string]any{
				"quota":      gorm.Expr("dispatch_usage_totals.quota + ?", delta),
				"updated_at": now,
			}),
		}).Create(&row).Error; err != nil {
			return err
		}
	}

	hourlyKeys := make([]hourlyKey, 0, len(hourlyAgg))
	for key, delta := range hourlyAgg {
		if delta != 0 {
			hourlyKeys = append(hourlyKeys, key)
		}
	}
	slices.SortFunc(hourlyKeys, func(a, b hourlyKey) int {
		if a.hourStart != b.hourStart {
			return cmp.Compare(a.hourStart, b.hourStart)
		}
		if a.userId != b.userId {
			return cmp.Compare(a.userId, b.userId)
		}
		if a.source != b.source {
			return strings.Compare(a.source, b.source)
		}
		return strings.Compare(a.downstream, b.downstream)
	})
	for _, key := range hourlyKeys {
		delta := hourlyAgg[key]
		row := DispatchUsageHourly{
			HourStart:  key.hourStart,
			UserId:     key.userId,
			Source:     key.source,
			Downstream: key.downstream,
			Quota:      delta,
			UpdatedAt:  now,
		}
		if err := tx.Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "hour_start"}, {Name: "user_id"}, {Name: "source"}, {Name: "downstream"}},
			DoUpdates: clause.Assignments(map[string]any{
				"quota":      gorm.Expr("dispatch_usage_hourly.quota + ?", delta),
				"updated_at": now,
			}),
		}).Create(&row).Error; err != nil {
			return err
		}
	}

	return nil
}

// EnsureDispatchUsageLedgerInitialized seeds dispatch_usage_totals from current
// channels + dispatch mappings/histories (plus retained deleted channels from
// any prior channel_totals snapshot) and backfills dispatch_usage_hourly from
// prior snapshot history + existing dispatch_channel_sync_logs on first boot.
// When forceRebuildTotals is true, dispatch_usage_totals is recomputed from
// authoritative channel/dispatch tables without overwriting dispatch_usage_hourly.
func EnsureDispatchUsageLedgerInitialized(forceRebuildTotals bool) error {
	if DB == nil {
		return nil
	}
	dispatchUsageLedgerMu.Lock()
	defer dispatchUsageLedgerMu.Unlock()
	if !silentDB().Migrator().HasTable(&DispatchUsageTotal{}) || !silentDB().Migrator().HasTable(&DispatchUsageHourly{}) {
		return nil
	}
	if !forceRebuildTotals && IsDispatchUsageLedgerReady() {
		return nil
	}

	type channelSeedRow struct {
		Id        int     `gorm:"column:id"`
		Type      int     `gorm:"column:type"`
		BaseURL   *string `gorm:"column:base_url"`
		UsedQuota int64   `gorm:"column:used_quota"`
		CreatorId int     `gorm:"column:creator_id"`
	}
	var channels []channelSeedRow
	if err := silentDB().Model(&Channel{}).
		Select("id", "type", "base_url", "used_quota", "creator_id").
		Find(&channels).Error; err != nil {
		return err
	}
	contributions, err := DispatchDownstreamContributions()
	if err != nil {
		return err
	}

	type legacyDownstream struct {
		Downstream string `json:"downstream"`
		Quota      int64  `json:"quota"`
	}
	type legacyChannelState struct {
		UserID      int              `json:"user_id"`
		Source      string           `json:"source"`
		Quota       int64            `json:"quota"`
		Retained    bool             `json:"retained"`
		Downstreams map[string]int64 `json:"downstreams"`
	}
	type legacyHistoryRow struct {
		UserID      int                `json:"user_id"`
		Source      string             `json:"source"`
		Quota       int64              `json:"quota"`
		Downstreams []legacyDownstream `json:"downstreams"`
	}
	type legacyInterval struct {
		Start int64              `json:"start"`
		End   int64              `json:"end"`
		Error string             `json:"error"`
		Rows  []legacyHistoryRow `json:"rows"`
	}
	type legacySnapshot struct {
		Channels map[string]legacyChannelState `json:"channels"`
		History  []legacyInterval              `json:"history"`
	}
	var priorSnap *legacySnapshot
	if rawSnap, sErr := GetDispatchSnapshot(DispatchSnapshotChannelTotals); sErr == nil && rawSnap != "" {
		var parsed legacySnapshot
		if common.UnmarshalJsonStr(rawSnap, &parsed) == nil {
			priorSnap = &parsed
		}
	}

	type totalKey struct {
		userId     int
		source     string
		downstream string
	}
	totalAgg := make(map[totalKey]int64)
	activeChannelIDs := make(map[int]bool, len(channels))
	channelInfo := make(map[int]struct {
		creatorId int
		source    string
	}, len(channels))

	laggingChannels := make(map[int]int64)
	for _, ch := range channels {
		activeChannelIDs[ch.Id] = true
		baseURL := ""
		if ch.BaseURL != nil {
			baseURL = *ch.BaseURL
		}
		src := normalizeLedgerSource(DispatchChannelSourceLabel(ch.Type, baseURL))
		channelInfo[ch.Id] = struct {
			creatorId int
			source    string
		}{creatorId: ch.CreatorId, source: src}

		var partSum int64
		for ds, val := range contributions[ch.Id] {
			if val == 0 {
				continue
			}
			totalAgg[totalKey{userId: ch.CreatorId, source: src, downstream: normalizeLedgerDownstream(ds)}] += val
			partSum += val
		}
		effectiveQuota := ch.UsedQuota
		if forceRebuildTotals && partSum > ch.UsedQuota {
			laggingChannels[ch.Id] = partSum
			effectiveQuota = partSum
		}
		if rem := effectiveQuota - partSum; rem != 0 {
			totalAgg[totalKey{userId: ch.CreatorId, source: src, downstream: dispatchUnattributedDownstream}] += rem
		}
	}
	if len(laggingChannels) > 0 {
		if _, err := UpdateChannelUsedQuotaBatch(laggingChannels); err != nil {
			return err
		}
	}

	// Preserve deleted channels retained in any prior channel_totals snapshot.
	if priorSnap != nil {
		for idStr, state := range priorSnap.Channels {
			cid, parseErr := strconv.Atoi(idStr)
			if parseErr == nil && activeChannelIDs[cid] {
				continue
			}
			if !state.Retained && state.Quota == 0 {
				continue
			}
			src := normalizeLedgerSource(state.Source)
			if len(state.Downstreams) > 0 {
				for ds, val := range state.Downstreams {
					if val != 0 {
						totalAgg[totalKey{userId: state.UserID, source: src, downstream: normalizeLedgerDownstream(ds)}] += val
					}
				}
			} else if state.Quota != 0 {
				totalAgg[totalKey{userId: state.UserID, source: src, downstream: dispatchUnattributedDownstream}] += state.Quota
			}
		}
	}

	type hourlyKey struct {
		hourStart  int64
		userId     int
		source     string
		downstream string
	}
	var hourlyAgg map[hourlyKey]int64
	var earliestHour int64
	shouldBackfillHourly := false
	if !forceRebuildTotals {
		var existingHourly int64
		if err := silentDB().Model(&DispatchUsageHourly{}).Count(&existingHourly).Error; err != nil {
			return err
		}
		if existingHourly == 0 {
			shouldBackfillHourly = true
			hourlyAgg = make(map[hourlyKey]int64)
			var earliestSyncHour int64

			// 1. Backfill from existing dispatch_channel_sync_logs (no sampling_gap holes).
			if silentDB().Migrator().HasTable(&DispatchChannelSyncLog{}) {
				type syncBackfillRow struct {
					SyncedAt      int64  `gorm:"column:synced_at"`
					ChannelId     int    `gorm:"column:channel_id"`
					CreatorId     int    `gorm:"column:creator_id"`
					ChannelSource string `gorm:"column:channel_source"`
					Downstream    string `gorm:"column:downstream"`
					DeltaQuota    int64  `gorm:"column:delta_quota"`
				}
				var syncRows []syncBackfillRow
				if err := silentDB().Model(&DispatchChannelSyncLog{}).
					Select("synced_at", "channel_id", "creator_id", "channel_source", "downstream", "delta_quota").
					Where("delta_quota <> 0").
					Find(&syncRows).Error; err != nil {
					return err
				}
				for _, sr := range syncRows {
					hour := sr.SyncedAt - sr.SyncedAt%3600
					if earliestSyncHour == 0 || hour < earliestSyncHour {
						earliestSyncHour = hour
					}
					uid := sr.CreatorId
					src := strings.TrimSpace(sr.ChannelSource)
					if info, ok := channelInfo[sr.ChannelId]; ok {
						if uid == 0 {
							uid = info.creatorId
						}
						if src == "" {
							src = info.source
						}
					}
					src = normalizeLedgerSource(src)
					ds := normalizeLedgerDownstream(sr.Downstream)
					hourlyAgg[hourlyKey{hourStart: hour, userId: uid, source: src, downstream: ds}] += sr.DeltaQuota
				}
			}

			// 2. Backfill hours strictly prior to earliestSyncHour from legacy snapshot history.
			if priorSnap != nil {
				for _, iv := range priorSnap.History {
					if iv.Start <= 0 || iv.Error != "" || iv.End-iv.Start < 240 || iv.End-iv.Start > 360 {
						continue
					}
					hour := iv.Start - iv.Start%3600
					if earliestSyncHour > 0 && hour >= earliestSyncHour {
						continue
					}
					if earliestHour == 0 || hour < earliestHour {
						earliestHour = hour
					}
					for _, r := range iv.Rows {
						src := normalizeLedgerSource(r.Source)
						if len(r.Downstreams) > 0 {
							for _, d := range r.Downstreams {
								if d.Quota != 0 {
									hourlyAgg[hourlyKey{hourStart: hour, userId: r.UserID, source: src, downstream: normalizeLedgerDownstream(d.Downstream)}] += d.Quota
								}
							}
						} else if r.Quota != 0 {
							hourlyAgg[hourlyKey{hourStart: hour, userId: r.UserID, source: src, downstream: dispatchUnattributedDownstream}] += r.Quota
						}
					}
				}
			}
			if earliestSyncHour > 0 && (earliestHour == 0 || earliestSyncHour < earliestHour) {
				earliestHour = earliestSyncHour
			}
		}
	}

	now := time.Now().Unix()
	totalRows := make([]DispatchUsageTotal, 0, len(totalAgg))
	for k, q := range totalAgg {
		if q == 0 {
			continue
		}
		totalRows = append(totalRows, DispatchUsageTotal{
			UserId:     k.userId,
			Source:     k.source,
			Downstream: k.downstream,
			Quota:      q,
			UpdatedAt:  now,
		})
	}

	var hourlyRows []DispatchUsageHourly
	if shouldBackfillHourly {
		hourlyRows = make([]DispatchUsageHourly, 0, len(hourlyAgg))
		for k, q := range hourlyAgg {
			if q == 0 {
				continue
			}
			hourlyRows = append(hourlyRows, DispatchUsageHourly{
				HourStart:  k.hourStart,
				UserId:     k.userId,
				Source:     k.source,
				Downstream: k.downstream,
				Quota:      q,
				UpdatedAt:  now,
			})
		}
	}

	return silentDB().Transaction(func(tx *gorm.DB) error {
		if !forceRebuildTotals && isDispatchUsageLedgerReadyTx(tx) {
			return nil
		}
		if err := tx.Where("1 = 1").Delete(&DispatchUsageTotal{}).Error; err != nil {
			return err
		}
		if len(totalRows) > 0 {
			if err := tx.CreateInBatches(totalRows, 200).Error; err != nil {
				return err
			}
		}
		if shouldBackfillHourly {
			if len(hourlyRows) > 0 {
				if err := tx.CreateInBatches(hourlyRows, 200).Error; err != nil {
					return err
				}
			}
			since := earliestHour
			if since <= 0 {
				since = now - now%3600
			}
			if err := setDispatchMetaTx(tx, DispatchMetaUsageLedgerSince, strconv.FormatInt(since, 10)); err != nil {
				return err
			}
		}
		return setDispatchMetaTx(tx, DispatchMetaUsageLedgerV1, "1")
	})
}

// LoadDispatchUsageTotals reads cumulative consumption rows from dispatch_usage_totals.
// When visibleOwners is nil (Root), all rows are returned.
func LoadDispatchUsageTotals(visibleOwners []int) ([]DispatchUsageTotal, int64, error) {
	if DB == nil {
		return nil, 0, errors.New("database not initialized")
	}
	if visibleOwners != nil && len(visibleOwners) == 0 {
		return []DispatchUsageTotal{}, 0, nil
	}
	q := silentDB().Model(&DispatchUsageTotal{})
	if visibleOwners != nil {
		q = q.Where("user_id IN ?", visibleOwners)
	}
	var rows []DispatchUsageTotal
	if err := q.Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	var maxUpdated int64
	for _, r := range rows {
		if r.UpdatedAt > maxUpdated {
			maxUpdated = r.UpdatedAt
		}
	}
	return rows, maxUpdated, nil
}

// LoadDispatchChannelCounts returns grouped channel counts per (user_id, source) from channels.
func LoadDispatchChannelCounts(visibleOwners []int) ([]DispatchChannelCountRow, error) {
	if DB == nil {
		return nil, errors.New("database not initialized")
	}
	if visibleOwners != nil && len(visibleOwners) == 0 {
		return []DispatchChannelCountRow{}, nil
	}
	type rawRow struct {
		CreatorId int     `gorm:"column:creator_id"`
		Type      int     `gorm:"column:type"`
		BaseURL   *string `gorm:"column:base_url"`
		Cnt       int64   `gorm:"column:cnt"`
	}
	q := silentDB().Model(&Channel{}).
		Select("creator_id, type, base_url, COUNT(*) AS cnt").
		Group("creator_id, type, base_url")
	if visibleOwners != nil {
		q = q.Where("creator_id IN ?", visibleOwners)
	}
	var rawRows []rawRow
	if err := q.Scan(&rawRows).Error; err != nil {
		return nil, err
	}
	type countKey struct {
		userId int
		source string
	}
	merged := make(map[countKey]int64, len(rawRows))
	for _, r := range rawRows {
		baseURL := ""
		if r.BaseURL != nil {
			baseURL = *r.BaseURL
		}
		src := normalizeLedgerSource(DispatchChannelSourceLabel(r.Type, baseURL))
		merged[countKey{userId: r.CreatorId, source: src}] += r.Cnt
	}
	out := make([]DispatchChannelCountRow, 0, len(merged))
	for k, c := range merged {
		out = append(out, DispatchChannelCountRow{UserId: k.userId, Source: k.source, Count: c})
	}
	return out, nil
}

// LoadDispatchChannelUsageByCreatedRange returns grouped live channel counts and
// cumulative used_quota per (user_id, source) filtered by optional inclusive
// created_time bounds [createdStart, createdEnd]. It reads channels directly and
// never mutates dispatch_usage_totals.
func LoadDispatchChannelUsageByCreatedRange(visibleOwners []int, createdStart, createdEnd int64) ([]DispatchChannelUsageRow, error) {
	if DB == nil {
		return nil, errors.New("database not initialized")
	}
	if visibleOwners != nil && len(visibleOwners) == 0 {
		return []DispatchChannelUsageRow{}, nil
	}
	type rawRow struct {
		CreatorId int     `gorm:"column:creator_id"`
		Type      int     `gorm:"column:type"`
		BaseURL   *string `gorm:"column:base_url"`
		Cnt       int64   `gorm:"column:cnt"`
		UsedQuota int64   `gorm:"column:used_quota"`
	}
	q := silentDB().Model(&Channel{}).
		Select("creator_id, type, base_url, COUNT(*) AS cnt, COALESCE(SUM(used_quota), 0) AS used_quota").
		Group("creator_id, type, base_url")
	if visibleOwners != nil {
		q = q.Where("creator_id IN ?", visibleOwners)
	}
	if createdStart > 0 {
		q = q.Where("created_time >= ?", createdStart)
	}
	if createdEnd > 0 {
		q = q.Where("created_time <= ?", createdEnd)
	}
	var rawRows []rawRow
	if err := q.Scan(&rawRows).Error; err != nil {
		return nil, err
	}
	type usageKey struct {
		userId int
		source string
	}
	type usageAgg struct {
		count int64
		quota int64
	}
	merged := make(map[usageKey]usageAgg, len(rawRows))
	for _, r := range rawRows {
		baseURL := ""
		if r.BaseURL != nil {
			baseURL = *r.BaseURL
		}
		src := normalizeLedgerSource(DispatchChannelSourceLabel(r.Type, baseURL))
		key := usageKey{userId: r.CreatorId, source: src}
		cur := merged[key]
		cur.count += r.Cnt
		cur.quota += r.UsedQuota
		merged[key] = cur
	}
	out := make([]DispatchChannelUsageRow, 0, len(merged))
	for k, v := range merged {
		out = append(out, DispatchChannelUsageRow{
			UserId: k.userId,
			Source: k.source,
			Count:  v.count,
			Quota:  v.quota,
		})
	}
	return out, nil
}

// GetDispatchUsageHistoryVisibleSince returns the optional Unix timestamp floor
// configured in dispatch_meta below which historical sync logs, hourly usage
// buckets, and daily statements are hidden from queries and derived statistics.
// Returns 0 when unset.
func GetDispatchUsageHistoryVisibleSince() int64 {
	if DB == nil {
		return 0
	}
	raw, ok, err := GetDispatchMeta(DispatchMetaUsageHistoryVisibleSince)
	if err != nil || !ok {
		return 0
	}
	ts, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || ts <= 0 {
		return 0
	}
	return ts
}

// GetDispatchUsageHistoryVisibleSinceDate returns the Asia/Shanghai YYYY-MM-DD
// date floor corresponding to GetDispatchUsageHistoryVisibleSince, or "" when unset.
func GetDispatchUsageHistoryVisibleSinceDate() string {
	ts := GetDispatchUsageHistoryVisibleSince()
	if ts <= 0 {
		return ""
	}
	return DailyStatementDateForUnix(ts)
}

// LoadDispatchUsageHourly reads hourly consumption buckets in [startHour, endHour] (inclusive).
func LoadDispatchUsageHourly(startHour, endHour int64, visibleOwners []int) ([]DispatchUsageHourly, error) {
	if DB == nil {
		return nil, errors.New("database not initialized")
	}
	if visibleSince := GetDispatchUsageHistoryVisibleSince(); visibleSince > startHour {
		startHour = visibleSince
	}
	if endHour < startHour || (visibleOwners != nil && len(visibleOwners) == 0) {
		return []DispatchUsageHourly{}, nil
	}
	q := silentDB().Model(&DispatchUsageHourly{}).
		Where("hour_start >= ? AND hour_start <= ?", startHour, endHour)
	if visibleOwners != nil {
		q = q.Where("user_id IN ?", visibleOwners)
	}
	var rows []DispatchUsageHourly
	if err := q.Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// LoadDispatchUsageSyncLogDeltas aggregates delta_quota directly from
// dispatch_channel_sync_logs for synced_at in [startTs, endTs] (inclusive).
// Used for the real-time 5-minute window and non-hour-aligned range edges.
func LoadDispatchUsageSyncLogDeltas(startTs, endTs int64, visibleOwners []int) ([]DispatchUsageSyncDeltaRow, error) {
	if DB == nil {
		return nil, errors.New("database not initialized")
	}
	if visibleSince := GetDispatchUsageHistoryVisibleSince(); visibleSince > startTs {
		startTs = visibleSince
	}
	if endTs < startTs || (visibleOwners != nil && len(visibleOwners) == 0) {
		return []DispatchUsageSyncDeltaRow{}, nil
	}
	if !silentDB().Migrator().HasTable(&DispatchChannelSyncLog{}) {
		return []DispatchUsageSyncDeltaRow{}, nil
	}

	type rawSyncRow struct {
		SyncedAt      int64   `gorm:"column:synced_at"`
		CreatorId     int     `gorm:"column:creator_id"`
		ChannelSource string  `gorm:"column:channel_source"`
		Downstream    string  `gorm:"column:downstream"`
		DeltaQuota    int64   `gorm:"column:delta_quota"`
		ChCreatorId   *int    `gorm:"column:ch_creator_id"`
		ChType        *int    `gorm:"column:ch_type"`
		ChBaseURL     *string `gorm:"column:ch_base_url"`
	}
	q := silentDB().Table("dispatch_channel_sync_logs AS l").
		Select("l.synced_at, l.creator_id, l.channel_source, l.downstream, l.delta_quota, c.creator_id AS ch_creator_id, c.type AS ch_type, c.base_url AS ch_base_url").
		Joins("LEFT JOIN channels AS c ON c.id = l.channel_id").
		Where("l.synced_at >= ? AND l.synced_at <= ? AND l.delta_quota <> 0", startTs, endTs)
	if visibleOwners != nil {
		q = q.Where("(l.creator_id IN ? OR (l.creator_id = 0 AND c.creator_id IN ?))", visibleOwners, visibleOwners)
	}
	var rawRows []rawSyncRow
	if err := q.Scan(&rawRows).Error; err != nil {
		return nil, err
	}

	type aggKey struct {
		hourStart  int64
		userId     int
		source     string
		downstream string
	}
	agg := make(map[aggKey]int64, len(rawRows))
	for _, r := range rawRows {
		uid := r.CreatorId
		if uid == 0 && r.ChCreatorId != nil {
			uid = *r.ChCreatorId
		}
		if visibleOwners != nil && !slices.Contains(visibleOwners, uid) {
			continue
		}
		src := strings.TrimSpace(r.ChannelSource)
		if src == "" && r.ChType != nil {
			baseURL := ""
			if r.ChBaseURL != nil {
				baseURL = *r.ChBaseURL
			}
			src = DispatchChannelSourceLabel(*r.ChType, baseURL)
		}
		src = normalizeLedgerSource(src)
		ds := normalizeLedgerDownstream(r.Downstream)
		hour := r.SyncedAt - r.SyncedAt%3600
		agg[aggKey{hourStart: hour, userId: uid, source: src, downstream: ds}] += r.DeltaQuota
	}

	out := make([]DispatchUsageSyncDeltaRow, 0, len(agg))
	for k, qVal := range agg {
		if qVal == 0 {
			continue
		}
		out = append(out, DispatchUsageSyncDeltaRow{
			HourStart:  k.hourStart,
			UserId:     k.userId,
			Source:     k.source,
			Downstream: k.downstream,
			Quota:      qVal,
		})
	}
	return out, nil
}

// GetDispatchUsageLedgerAvailableFrom returns the earliest timestamp covered by
// the hourly usage ledger.
func GetDispatchUsageLedgerAvailableFrom() int64 {
	if DB == nil {
		return 0
	}
	visibleSince := GetDispatchUsageHistoryVisibleSince()
	var minHour *int64
	q := silentDB().Model(&DispatchUsageHourly{}).Select("MIN(hour_start)")
	if visibleSince > 0 {
		q = q.Where("hour_start >= ?", visibleSince)
	}
	if err := q.Scan(&minHour).Error; err == nil && minHour != nil && *minHour > 0 {
		return *minHour
	}
	if raw, ok, err := GetDispatchMeta(DispatchMetaUsageLedgerSince); err == nil && ok {
		if ts, parseErr := strconv.ParseInt(strings.TrimSpace(raw), 10, 64); parseErr == nil && ts > 0 {
			return max(ts, visibleSince)
		}
	}
	return visibleSince
}
