package model

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

const (
	DispatchMetaWatermark          = "discover_watermark"
	DispatchMetaManualV1           = "manual_dispatch_v1"
	DispatchMetaLastRepushRequest  = "last_repush_request"
	DispatchMetaInstance           = "dispatch_instance"
	DispatchMetaLastSyncBackfillV1 = "channel_last_sync_backfill_v1"

	DispatchSnapshotSites         = "downstream_sites"
	DispatchSnapshotChannelTotals = "channel_totals"

	DeadUsageRecheckSeconds              int64 = 86400
	DeadUsageRecheckBatchSize                  = 500
	DeadUsageFinalizeSeconds             int64 = 7 * 86400
	DeadUsageFailBackoffSeconds          int64 = 6 * 3600
	DeadUsageUnsettledFailBackoffSeconds int64 = 1800

	DispatchSyncTypeUsage     = "usage_sync"
	DispatchSyncTypeManUsage  = "man_usage_sync"
	DispatchSyncTypeDashboard = "dashboard_sync"

	DispatchSyncTriggerScheduled = "scheduled"
	DispatchSyncTriggerManual    = "manual"

	DispatchSyncStatusSuccess = "success"
	DispatchSyncStatusPartial = "partial"
	DispatchSyncStatusFailed  = "failed"

	DispatchSyncLogRetentionSeconds int64 = 60 * 86400
	DispatchSyncLogMaxRows                = 0

	DispatchChannelSyncLogRetentionSeconds int64 = 60 * 86400
	DispatchChannelSyncLogMaxRows                = 0

	DispatchPushLogRetentionSeconds int64 = 60 * 86400
	DispatchPushLogMaxRows                = 0

	DispatchPushActionCreate      = "create"
	DispatchPushActionUpdateGroup = "update_group"
	DispatchPushActionRepush      = "repush"
	DispatchPushActionBind        = "bind"

	DispatchPushStatusSuccess = "success"
	DispatchPushStatusRetry   = "retry"
	DispatchPushStatusFailed  = "failed"
	DispatchPushStatusSkipped = "skipped"

	DispatchPushEventCreated      = "created"
	DispatchPushEventDeduplicated = "deduplicated"
	DispatchPushEventRecovered    = "recovered"
	DispatchPushEventGroupUpdated = "group_updated"
	DispatchPushEventRepushReset  = "repush_reset"
	DispatchPushEventBound        = "bound"
	DispatchPushEventRetry        = "retry"
	DispatchPushEventExhausted    = "exhausted"
	DispatchPushEventArchived     = "archived"
	DispatchPushEventBlocked      = "blocked"
	DispatchPushEventBindFailed   = "bind_failed"

	DispatchChannelEventQuotaChanged   = "quota_changed"
	DispatchChannelEventMarkedDead     = "marked_dead"
	DispatchChannelEventReactivated    = "reactivated"
	DispatchChannelEventSettled        = "settled"
	DispatchChannelEventFinalized      = "finalized"
	DispatchChannelEventBanUpdated     = "ban_updated"
	DispatchChannelEventBanRecheck     = "ban_recheck"
	DispatchChannelEventPostBanMonitor = "post_ban_monitor"
	DispatchChannelEventFetchFailed    = "fetch_failed"
)

// DispatchMapping tracks the current delivery state of one (channel, downstream, downstream_group) leg.
// Placeholder waiting rows use Downstream="-", DownstreamGroup="".
type DispatchMapping struct {
	Id              int     `json:"id" gorm:"primaryKey;autoIncrement"`
	ChannelId       int     `json:"channel_id" gorm:"not null;uniqueIndex:idx_dispatch_mapping_target,priority:1"`
	Downstream      string  `json:"downstream" gorm:"type:varchar(64);not null;uniqueIndex:idx_dispatch_mapping_target,priority:2;index:idx_dispatch_mapping_remote,priority:1"`
	DownstreamGroup string  `json:"downstream_group" gorm:"type:varchar(191);not null;default:'';uniqueIndex:idx_dispatch_mapping_target,priority:3"`
	Status          string  `json:"status" gorm:"type:varchar(24);not null;index:idx_dispatch_mapping_due,priority:1"`
	RemoteChannelId *int    `json:"remote_channel_id" gorm:"index:idx_dispatch_mapping_remote,priority:2"`
	UsedQuota       *int64  `json:"used_quota" gorm:"type:bigint"`
	BanReason       *string `json:"ban_reason" gorm:"type:text"`
	BanTime         *int64  `json:"ban_time" gorm:"type:bigint"`
	IdentityId      *int    `json:"identity_id" gorm:"index"`
	Attempts        int     `json:"attempts" gorm:"not null;default:0"`
	Exhausted       bool    `json:"exhausted" gorm:"not null"`
	NextAttemptAt   int64   `json:"next_attempt_at" gorm:"type:bigint;not null;default:0;index:idx_dispatch_mapping_due,priority:2"`
	LastError       *string `json:"last_error" gorm:"type:text"`
	CreatedAt       int64   `json:"created_at" gorm:"type:bigint;not null"`
	UpdatedAt       int64   `json:"updated_at" gorm:"type:bigint;not null;index:idx_dispatch_mapping_due,priority:3"`
}

// DispatchHistory archives previously created downstream channels (e.g. before repush or group removal)
// so their usage, status, and display continue to be tracked.
type DispatchHistory struct {
	Id              int     `json:"id" gorm:"primaryKey;autoIncrement"`
	ChannelId       int     `json:"channel_id" gorm:"not null;index:idx_dispatch_history_channel"`
	Downstream      string  `json:"downstream" gorm:"type:varchar(64);not null;index:idx_dispatch_history_remote,priority:1"`
	DownstreamGroup string  `json:"downstream_group" gorm:"type:varchar(191);not null;default:''"`
	Status          string  `json:"status" gorm:"type:varchar(24);not null;index"`
	RemoteChannelId int     `json:"remote_channel_id" gorm:"not null;index:idx_dispatch_history_remote,priority:2"`
	UsedQuota       *int64  `json:"used_quota" gorm:"type:bigint"`
	BanReason       *string `json:"ban_reason" gorm:"type:text"`
	BanTime         *int64  `json:"ban_time" gorm:"type:bigint"`
	RetiredAt       int64   `json:"retired_at" gorm:"type:bigint;not null"`
}

// DispatchIdentity reserves a unique downstream channel name and optional proxy egress before POST.
// Sequences are never recycled, preventing duplicate creation on uncertain retries.
type DispatchIdentity struct {
	Id          int    `json:"id" gorm:"primaryKey;autoIncrement"`
	ChannelId   int    `json:"channel_id" gorm:"not null;uniqueIndex:idx_dispatch_identity_seq,priority:1"`
	Sequence    int    `json:"sequence" gorm:"not null;uniqueIndex:idx_dispatch_identity_seq,priority:2"`
	Name        string `json:"name" gorm:"type:varchar(191);not null;uniqueIndex"`
	Attempted   bool   `json:"attempted" gorm:"not null"`
	ProxyPoolId string `json:"proxy_pool_id" gorm:"type:varchar(64);not null;default:''"`
	ProxyURL    string `json:"proxy_url" gorm:"type:text"`
}

// DispatchRemoteName caches the verified downstream channel name for display in dispatch_info.
type DispatchRemoteName struct {
	Downstream      string `json:"downstream" gorm:"type:varchar(64);primaryKey"`
	RemoteChannelId int    `json:"remote_channel_id" gorm:"primaryKey"`
	Name            string `json:"name" gorm:"type:varchar(191);not null"`
}

// DispatchChannelGroup remembers the last observed group string for each channel to detect manual edits.
type DispatchChannelGroup struct {
	ChannelId       int     `json:"channel_id" gorm:"primaryKey"`
	GroupSeen       string  `json:"group_seen" gorm:"type:text"`
	GroupBeforeDead *string `json:"group_before_dead" gorm:"type:text"`
	UpdatedAt       int64   `json:"updated_at" gorm:"type:bigint;not null"`
}

// DispatchUsageSettlement tracks delayed final usage reconciliation and 7-day stabilization
// before permanently finalizing disabled downstream channels.
type DispatchUsageSettlement struct {
	Downstream      string `json:"downstream" gorm:"type:varchar(64);primaryKey"`
	RemoteChannelId int    `json:"remote_channel_id" gorm:"primaryKey"`
	DueAt           int64  `json:"due_at" gorm:"type:bigint;not null"`
	CompletedAt     *int64 `json:"completed_at" gorm:"type:bigint"`
	StableSince     *int64 `json:"stable_since" gorm:"type:bigint"`
	FinalizedAt     *int64 `json:"finalized_at" gorm:"type:bigint"`
	LastAttemptAt   *int64 `json:"last_attempt_at" gorm:"type:bigint"`
}

// DispatchDownstreamHealth persists the latest verified numeric status (1/2/3 or nil on failure).
type DispatchDownstreamHealth struct {
	Downstream      string `json:"downstream" gorm:"type:varchar(64);primaryKey"`
	RemoteChannelId int    `json:"remote_channel_id" gorm:"primaryKey"`
	Status          *int   `json:"status"`
	CheckedAtMs     int64  `json:"checked_at_ms" gorm:"type:bigint;not null"`
}

// DispatchMeta stores key-value state flags (manual_dispatch_v1, last_repush_request, instance id).
type DispatchMeta struct {
	Key   string `json:"key" gorm:"type:varchar(128);primaryKey"`
	Value string `json:"value" gorm:"type:text"`
}

// DispatchSnapshot stores sanitized dashboard aggregation snapshots (sites & channel_totals).
type DispatchSnapshot struct {
	Key       string   `json:"key" gorm:"type:varchar(64);primaryKey"`
	Payload   LongText `json:"payload" gorm:"not null"`
	UpdatedAt int64    `json:"updated_at" gorm:"type:bigint;not null"`
}

// DispatchSyncLog records usage-related dispatcher synchronization runs for Root inspection.
type DispatchSyncLog struct {
	Id            int    `json:"id" gorm:"primaryKey;autoIncrement"`
	SyncType      string `json:"sync_type" gorm:"type:varchar(32);not null;index:idx_dispatch_sync_log_type_time,priority:1"`
	TriggerSource string `json:"trigger_source" gorm:"type:varchar(16);not null;default:'scheduled'"`
	Status        string `json:"status" gorm:"type:varchar(16);not null;index:idx_dispatch_sync_log_status_time,priority:1"`
	StartedAt     int64  `json:"started_at" gorm:"type:bigint;not null;index:idx_dispatch_sync_log_started_at;index:idx_dispatch_sync_log_type_time,priority:2;index:idx_dispatch_sync_log_status_time,priority:2"`
	DurationMs    int64  `json:"duration_ms" gorm:"type:bigint;not null;default:0"`
	TargetCount   int    `json:"target_count" gorm:"not null;default:0"`
	SuccessCount  int    `json:"success_count" gorm:"not null;default:0"`
	FailedCount   int    `json:"failed_count" gorm:"not null;default:0"`
	UpdatedCount  int    `json:"updated_count" gorm:"not null;default:0"`
	NodeName      string `json:"node_name" gorm:"type:varchar(64);not null;default:''"`
	Summary       string `json:"summary" gorm:"type:text"`
	ErrorMessage  string `json:"error_message" gorm:"type:text"`
	Details       string `json:"details" gorm:"type:text"`
}

// DispatchSyncLogFilter specifies query filters for listing dispatcher sync logs.
type DispatchSyncLogFilter struct {
	SyncType      string
	Status        string
	TriggerSource string
	StartTime     int64
	EndTime       int64
}

// DispatchChannelSyncLog records per-downstream-channel usage/status sync details for Root inspection.
type DispatchChannelSyncLog struct {
	Id                    int      `json:"id" gorm:"primaryKey;autoIncrement"`
	SyncLogId             int      `json:"sync_log_id" gorm:"not null;default:0;index"`
	SyncType              string   `json:"sync_type" gorm:"type:varchar(32);not null"`
	TriggerSource         string   `json:"trigger_source" gorm:"type:varchar(16);not null;default:'scheduled'"`
	SyncedAt              int64    `json:"synced_at" gorm:"type:bigint;not null;index:idx_dcs_synced_at;index:idx_dcs_ds_time,priority:2;index:idx_dcs_channel_time,priority:2"`
	ChannelId             int      `json:"channel_id" gorm:"not null;index:idx_dcs_channel_time,priority:1"`
	ChannelName           string   `json:"channel_name" gorm:"type:varchar(191);not null;default:''"`
	CreatorId             int      `json:"creator_id,omitempty" gorm:"not null;default:0"`
	ChannelSource         string   `json:"channel_source,omitempty" gorm:"type:varchar(64);not null;default:''"`
	CreatorUsername       string   `json:"creator_username,omitempty" gorm:"-"`
	CreatorParentUsername string   `json:"creator_parent_username,omitempty" gorm:"-"`
	Downstream            string   `json:"downstream" gorm:"type:varchar(64);not null;index:idx_dcs_ds_time,priority:1"`
	DownstreamGroup       string   `json:"downstream_group" gorm:"type:varchar(191);not null;default:''"`
	RemoteChannelId       int      `json:"remote_channel_id" gorm:"not null;index"`
	RemoteChannelName     string   `json:"remote_channel_name" gorm:"type:varchar(191);not null;default:''"`
	SourceTable           string   `json:"source_table" gorm:"type:varchar(24);not null;default:'dispatch'"`
	Status                string   `json:"status" gorm:"type:varchar(16);not null;index"`
	Event                 string   `json:"event" gorm:"type:varchar(32);not null;index"`
	PrevUsedQuota         *int64   `json:"prev_used_quota" gorm:"type:bigint"`
	UsedQuota             *int64   `json:"used_quota" gorm:"type:bigint"`
	DeltaQuota            int64    `json:"delta_quota" gorm:"type:bigint;not null;default:0"`
	RemoteStatus          *int     `json:"remote_status"`
	BanReason             string   `json:"ban_reason" gorm:"type:text"`
	BanTime               *int64   `json:"ban_time" gorm:"type:bigint"`
	ErrorMessage          string   `json:"error_message" gorm:"type:text"`
	Details               LongText `json:"details,omitempty"`
}

// DispatchMasterChannelMeta holds non-secret master channel metadata captured alongside sync logs.
type DispatchMasterChannelMeta struct {
	Id           int     `json:"-"`
	Name         string  `json:"-"`
	CreatorId    int     `json:"-"`
	BaseURL      *string `json:"-"`
	Type         int     `json:"type"`
	Status       int     `json:"status"`
	Group        string  `json:"group,omitempty"`
	Tag          *string `json:"tag,omitempty"`
	UsedQuota    int64   `json:"used_quota"`
	Balance      float64 `json:"balance,omitempty"`
	CreatedTime  int64   `json:"created_time,omitempty"`
	TestTime     int64   `json:"test_time,omitempty"`
	ResponseTime int     `json:"response_time,omitempty"`
	Priority     *int64  `json:"priority,omitempty"`
	Weight       *uint   `json:"weight,omitempty"`
	AutoBan      *int    `json:"auto_ban,omitempty"`
	Remark       *string `json:"remark,omitempty"`
	OtherInfo    string  `json:"-"`
	AzureMeta    *string `json:"-"`
	OpenAIMeta   *string `json:"-"`
}

// DispatchChannelSyncLogFilter specifies query filters for listing per-channel sync logs.
type DispatchChannelSyncLogFilter struct {
	SyncLogId       int
	SyncType        string
	TriggerSource   string
	Status          string
	Event           string
	Downstream      string
	DownstreamGroup string
	SourceTable     string
	RemoteStatus    *int
	ChannelId       int
	RemoteChannelId int
	Keyword         string
	OnlyDelta       bool
	StartTime       int64
	EndTime         int64
	// OwnerId > 0 limits rows to channels created by that user or by its
	// supplier sub-accounts, and limits Keyword to the columns a channel owner
	// is shown.
	OwnerId    int
	CreatorIds []int
	ForceEmpty bool
}

// DispatchChannelSyncLogSummary holds aggregate stats for the current filtered query.
type DispatchChannelSyncLogSummary struct {
	TotalDeltaQuota int64 `json:"total_delta_quota"`
	FailedCount     int64 `json:"failed_count"`
	DeadCount       int64 `json:"dead_count"`
}

// DispatchPushLog records per-channel downstream delivery, group-update, repush, and bind attempts for Root inspection.
type DispatchPushLog struct {
	Id                    int      `json:"id" gorm:"primaryKey;autoIncrement"`
	PushedAt              int64    `json:"pushed_at" gorm:"type:bigint;not null;index:idx_dpl_pushed_at;index:idx_dpl_ds_time,priority:2;index:idx_dpl_channel_time,priority:2"`
	TriggerSource         string   `json:"trigger_source" gorm:"type:varchar(16);not null;default:'scheduled'"`
	Action                string   `json:"action" gorm:"type:varchar(24);not null;index"`
	Event                 string   `json:"event" gorm:"type:varchar(32);not null;index"`
	Status                string   `json:"status" gorm:"type:varchar(16);not null;index"`
	Stage                 string   `json:"stage" gorm:"type:varchar(64);not null;default:''"`
	ChannelId             int      `json:"channel_id" gorm:"not null;index:idx_dpl_channel_time,priority:1"`
	ChannelName           string   `json:"channel_name" gorm:"type:varchar(191);not null;default:''"`
	CreatorUsername       string   `json:"creator_username,omitempty" gorm:"-"`
	CreatorParentUsername string   `json:"creator_parent_username,omitempty" gorm:"-"`
	Downstream            string   `json:"downstream" gorm:"type:varchar(64);not null;index:idx_dpl_ds_time,priority:1"`
	DownstreamGroup       string   `json:"downstream_group" gorm:"type:varchar(191);not null;default:''"`
	RemoteChannelId       int      `json:"remote_channel_id" gorm:"not null;default:0;index"`
	RemoteChannelName     string   `json:"remote_channel_name" gorm:"type:varchar(191);not null;default:''"`
	Attempt               int      `json:"attempt" gorm:"not null;default:1"`
	HTTPStatus            int      `json:"http_status" gorm:"not null;default:0"`
	DurationMs            int64    `json:"duration_ms" gorm:"type:bigint;not null;default:0"`
	NodeName              string   `json:"node_name" gorm:"type:varchar(64);not null;default:''"`
	ErrorMessage          string   `json:"error_message" gorm:"type:text"`
	Details               LongText `json:"details,omitempty"`
}

// DispatchPushLogFilter specifies query filters for listing per-channel push logs.
type DispatchPushLogFilter struct {
	Action          string
	Event           string
	Status          string
	TriggerSource   string
	Downstream      string
	DownstreamGroup string
	ChannelId       int
	RemoteChannelId int
	Keyword         string
	StartTime       int64
	EndTime         int64
	CreatorIds      []int
	ForceEmpty      bool
}

// DispatchPushLogSummary holds aggregate counts for the current filtered push log query.
type DispatchPushLogSummary struct {
	SuccessCount int64 `json:"success_count"`
	RetryCount   int64 `json:"retry_count"`
	FailedCount  int64 `json:"failed_count"`
}

// DispatchDueItem represents a delivery item ready for execution.
type DispatchDueItem struct {
	ChannelId       int
	Downstream      string
	DownstreamGroup string
	Attempts        int
	RemoteChannelId *int
	IdentityId      *int
}

// DispatchDisplayRow extends mapping/history rows with resolved remote names for dispatch_info sync.
type DispatchDisplayRow struct {
	ChannelId       int
	Downstream      string
	DownstreamGroup string
	Status          string
	UsedQuota       *int64
	RemoteChannelId *int
	BanReason       *string
	BanTime         *int64
	LastError       *string
	RemoteName      string
}

// DispatchDeadUsageRow represents a dead current or historical leg queued for settlement or daily audit.
type DispatchDeadUsageRow struct {
	SourceTable             string // "dispatch" | "dispatch_history"
	HistoryId               int
	ChannelId               int
	Downstream              string
	DownstreamGroup         string
	RemoteChannelId         int
	UsedQuota               *int64
	BanReason               *string
	BanTime                 *int64
	SettlementDueAt         int64
	SettlementCompletedAt   *int64
	SettlementStableSince   *int64
	SettlementLastAttemptAt *int64
}

// DispatchHealthObservation captures one polled downstream channel observation.
type DispatchHealthObservation struct {
	Downstream      string
	RemoteChannelId int
	Status          *int
	CheckedAtMs     int64
}

// DispatchBindStats holds verified remote metadata when binding an existing downstream channel.
type DispatchBindStats struct {
	Status            int
	ActivationPending bool
	UsedQuota         *int64
	BanReason         *string
	BanTime           *int64
	Name              string
}

func silentDB() *gorm.DB {
	return DB.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)})
}

func truncateString(s string, maxLen int) string {
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	return string(runes[:maxLen])
}

func GetDispatchSnapshot(key string) (string, error) {
	var snap DispatchSnapshot
	err := silentDB().Where(&DispatchSnapshot{Key: key}).First(&snap).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	return string(snap.Payload), err
}

func SaveDispatchSnapshot(key string, payload string, now int64) error {
	row := DispatchSnapshot{
		Key:       key,
		Payload:   LongText(payload),
		UpdatedAt: now,
	}
	return silentDB().Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "key"}},
		DoUpdates: clause.AssignmentColumns([]string{"payload", "updated_at"}),
	}).Create(&row).Error
}

func GetDispatchMeta(key string) (string, bool, error) {
	var row DispatchMeta
	err := silentDB().Where(&DispatchMeta{Key: key}).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return row.Value, true, nil
}

func SetDispatchMeta(key string, value string) error {
	return setDispatchMetaTx(silentDB(), key, value)
}

func setDispatchMetaTx(tx *gorm.DB, key string, value string) error {
	row := DispatchMeta{Key: key, Value: value}
	return tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value"}),
	}).Create(&row).Error
}

func EnsureDispatchInstanceMeta() error {
	row := DispatchMeta{Key: DispatchMetaInstance, Value: uuid.NewString()}
	return silentDB().Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error
}

func GetDispatchGroupSeen(channelID int) (string, bool, error) {
	var row DispatchChannelGroup
	err := silentDB().Where("channel_id = ?", channelID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return row.GroupSeen, true, nil
}

func SetDispatchGroupSeen(channelID int, group string) error {
	now := time.Now().Unix()
	row := DispatchChannelGroup{ChannelId: channelID, GroupSeen: group, UpdatedAt: now}
	return silentDB().Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "channel_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"group_seen", "updated_at"}),
	}).Create(&row).Error
}

func GetDispatchGroupBeforeDead(channelID int) (string, bool, error) {
	var row DispatchChannelGroup
	err := silentDB().Where("channel_id = ?", channelID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || row.GroupBeforeDead == nil {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return *row.GroupBeforeDead, true, nil
}

func AllDispatchTrackedChannelIDs() ([]int, error) {
	var ids []int
	err := silentDB().Model(&DispatchChannelGroup{}).Pluck("channel_id", &ids).Error
	return ids, err
}

func ForgetDispatchChannel(channelID int) error {
	return silentDB().Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("channel_id = ?", channelID).Delete(&DispatchMapping{}).Error; err != nil {
			return err
		}
		if err := tx.Where("channel_id = ?", channelID).Delete(&DispatchChannelGroup{}).Error; err != nil {
			return err
		}
		if err := tx.Where("channel_id = ?", channelID).Delete(&DispatchHistory{}).Error; err != nil {
			return err
		}
		return nil
	})
}

func PauseLegacyDispatchDeliveries(groups map[int]string) (int64, error) {
	var paused int64
	err := silentDB().Transaction(func(tx *gorm.DB) error {
		var existing DispatchMeta
		err := tx.Where(&DispatchMeta{Key: DispatchMetaManualV1}).First(&existing).Error
		if err == nil {
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		res := tx.Model(&DispatchMapping{}).
			Where("downstream <> ? AND remote_channel_id IS NULL AND status IN ?", "-", []string{"pending", "failed"}).
			Update("status", "paused")
		if res.Error != nil {
			return res.Error
		}
		paused = res.RowsAffected
		now := time.Now().Unix()
		for cid, grp := range groups {
			row := DispatchChannelGroup{ChannelId: cid, GroupSeen: grp, UpdatedAt: now}
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "channel_id"}},
				DoUpdates: clause.AssignmentColumns([]string{"group_seen", "updated_at"}),
			}).Create(&row).Error; err != nil {
				return err
			}
		}
		return setDispatchMetaTx(tx, DispatchMetaManualV1, "1")
	})
	return paused, err
}

func ResumeManualDispatchRoutes(channelID int, targets [][2]string) error {
	if len(targets) == 0 {
		return nil
	}
	now := time.Now().Unix()
	return silentDB().Transaction(func(tx *gorm.DB) error {
		for _, target := range targets {
			if err := tx.Model(&DispatchMapping{}).
				Where("channel_id = ? AND downstream = ? AND downstream_group = ? AND status = ?",
					channelID, target[0], target[1], "paused").
				Updates(map[string]any{
					"status":          "pending",
					"exhausted":       false,
					"next_attempt_at": 0,
					"updated_at":      now,
				}).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func PauseDispatchBindingTarget(channelID int, downstream string, group string) error {
	return silentDB().Model(&DispatchMapping{}).
		Where("channel_id = ? AND downstream = ? AND downstream_group = ? AND remote_channel_id IS NULL AND status IN ?",
			channelID, downstream, group, []string{"pending", "failed", "blocked"}).
		Update("status", "paused").Error
}

func GetDispatchMapping(channelID int, downstream string, group string) (*DispatchMapping, error) {
	var row DispatchMapping
	err := silentDB().Where("channel_id = ? AND downstream = ? AND downstream_group = ?",
		channelID, downstream, group).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func DispatchMappingsForChannel(channelID int) ([]DispatchMapping, error) {
	var rows []DispatchMapping
	err := silentDB().Where("channel_id = ? AND downstream <> ?", channelID, "-").Find(&rows).Error
	return rows, err
}

func ReconcileDispatchRoute(channelID int, downstream string, group string) (string, error) {
	now := time.Now().Unix()
	var action string
	err := silentDB().Transaction(func(tx *gorm.DB) error {
		var existing DispatchMapping
		err := tx.Where("channel_id = ? AND downstream = ? AND downstream_group = ?",
			channelID, downstream, group).First(&existing).Error
		if err == nil {
			if existing.Status == "orphan" {
				if err := tx.Model(&DispatchMapping{}).Where("id = ?", existing.Id).Updates(map[string]any{
					"status":            "pending",
					"remote_channel_id": nil,
					"attempts":          0,
					"exhausted":         false,
					"next_attempt_at":   0,
					"last_error":        nil,
					"updated_at":        now,
				}).Error; err != nil {
					return err
				}
				action = "revive"
				return nil
			}
			action = "skip"
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		// Reclaim most recent live archived channel for the same target when a group is re-added.
		var live DispatchHistory
		err = tx.Where("channel_id = ? AND downstream = ? AND downstream_group = ? AND status = ?",
			channelID, downstream, group, "ok").Order("id DESC").First(&live).Error
		if err == nil {
			rid := live.RemoteChannelId
			reclaimed := DispatchMapping{
				ChannelId:       channelID,
				Downstream:      downstream,
				DownstreamGroup: group,
				Status:          "ok",
				RemoteChannelId: &rid,
				UsedQuota:       live.UsedQuota,
				BanReason:       live.BanReason,
				BanTime:         live.BanTime,
				Attempts:        1,
				Exhausted:       false,
				NextAttemptAt:   0,
				CreatedAt:       now,
				UpdatedAt:       now,
			}
			if err := tx.Create(&reclaimed).Error; err != nil {
				return err
			}
			if err := tx.Delete(&DispatchHistory{}, live.Id).Error; err != nil {
				return err
			}
			action = "reclaim"
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		row := DispatchMapping{
			ChannelId:       channelID,
			Downstream:      downstream,
			DownstreamGroup: group,
			Status:          "pending",
			Attempts:        0,
			Exhausted:       false,
			NextAttemptAt:   0,
			CreatedAt:       now,
			UpdatedAt:       now,
		}
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		action = "new"
		return nil
	})
	return action, err
}

func AddPendingDispatchMapping(channelID int, downstream string, group string) error {
	now := time.Now().Unix()
	row := DispatchMapping{
		ChannelId:       channelID,
		Downstream:      downstream,
		DownstreamGroup: group,
		Status:          "pending",
		Attempts:        0,
		Exhausted:       false,
		NextAttemptAt:   0,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	return silentDB().Create(&row).Error
}

func ArchiveDispatchMapping(channelID int, downstream string, group string) error {
	now := time.Now().Unix()
	return silentDB().Transaction(func(tx *gorm.DB) error {
		var row DispatchMapping
		err := tx.Where("channel_id = ? AND downstream = ? AND downstream_group = ?",
			channelID, downstream, group).First(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if row.RemoteChannelId == nil {
			attempted := false
			if row.IdentityId != nil {
				var identity DispatchIdentity
				if err := tx.First(&identity, *row.IdentityId).Error; err == nil {
					attempted = identity.Attempted
				}
			}
			if attempted || (row.IdentityId == nil && row.Attempts > 0) {
				return tx.Model(&DispatchMapping{}).Where("id = ?", row.Id).Update("status", "paused").Error
			}
		} else {
			status := "ok"
			if row.Status == "dead" {
				status = "dead"
			}
			hist := DispatchHistory{
				ChannelId:       row.ChannelId,
				Downstream:      row.Downstream,
				DownstreamGroup: row.DownstreamGroup,
				Status:          status,
				RemoteChannelId: *row.RemoteChannelId,
				UsedQuota:       row.UsedQuota,
				BanReason:       row.BanReason,
				BanTime:         row.BanTime,
				RetiredAt:       now,
			}
			if err := tx.Create(&hist).Error; err != nil {
				return err
			}
		}
		return tx.Delete(&DispatchMapping{}, row.Id).Error
	})
}

func CanRetargetDispatchGroup(channelID int, downstream string, group string) (bool, error) {
	row, err := GetDispatchMapping(channelID, downstream, group)
	if err != nil || row == nil || row.RemoteChannelId != nil {
		return true, err
	}
	if row.IdentityId != nil {
		var identity DispatchIdentity
		if err := silentDB().First(&identity, *row.IdentityId).Error; err != nil {
			return false, nil
		}
		return !identity.Attempted, nil
	}
	if row.Attempts > 0 {
		lastErr := ""
		if row.LastError != nil {
			lastErr = *row.LastError
		}
		if !containsString(lastErr, "分组与 Base URL 不匹配") {
			return false, nil
		}
	}
	return true, nil
}

func containsString(haystack string, needle string) bool {
	if needle == "" {
		return true
	}
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return true
		}
	}
	return false
}

func RenameDispatchGroupMapping(channelID int, downstream string, oldGroup string, newGroup string) error {
	now := time.Now().Unix()
	return silentDB().Model(&DispatchMapping{}).
		Where("channel_id = ? AND downstream = ? AND downstream_group = ?", channelID, downstream, oldGroup).
		Updates(map[string]any{
			"downstream_group": newGroup,
			"status":           "pending",
			"attempts":         0,
			"exhausted":        false,
			"next_attempt_at":  0,
			"last_error":       nil,
			"updated_at":       now,
		}).Error
}

func ArchiveAndResetDispatchMapping(channelID int, downstream string, group string, requestID *int) error {
	now := time.Now().Unix()
	return silentDB().Transaction(func(tx *gorm.DB) error {
		var row DispatchMapping
		err := tx.Where("channel_id = ? AND downstream = ? AND downstream_group = ?",
			channelID, downstream, group).First(&row).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err == nil {
			if row.RemoteChannelId != nil {
				hist := DispatchHistory{
					ChannelId:       row.ChannelId,
					Downstream:      row.Downstream,
					DownstreamGroup: row.DownstreamGroup,
					Status:          row.Status,
					RemoteChannelId: *row.RemoteChannelId,
					UsedQuota:       row.UsedQuota,
					BanReason:       row.BanReason,
					BanTime:         row.BanTime,
					RetiredAt:       now,
				}
				if err := tx.Create(&hist).Error; err != nil {
					return err
				}
				if err := tx.Model(&DispatchMapping{}).Where("id = ?", row.Id).Updates(map[string]any{
					"status":            "pending",
					"remote_channel_id": nil,
					"used_quota":        nil,
					"ban_reason":        nil,
					"ban_time":          nil,
					"identity_id":       nil,
					"attempts":          0,
					"exhausted":         false,
					"next_attempt_at":   0,
					"last_error":        nil,
					"updated_at":        now,
				}).Error; err != nil {
					return err
				}
			} else if row.Status == "paused" || row.Status == "failed" || row.Status == "blocked" {
				if err := tx.Model(&DispatchMapping{}).Where("id = ?", row.Id).Updates(map[string]any{
					"status":          "pending",
					"attempts":        0,
					"exhausted":       false,
					"next_attempt_at": 0,
					"last_error":      nil,
					"updated_at":      now,
				}).Error; err != nil {
					return err
				}
			}
		}
		if requestID != nil {
			if err := tx.Delete(&DispatchRequest{}, *requestID).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func ReserveDispatchIdentity(channelID int, downstream string, group string, namePrefix string) (*DispatchIdentity, error) {
	var identity DispatchIdentity
	err := silentDB().Transaction(func(tx *gorm.DB) error {
		var ch Channel
		if err := lockForUpdate(tx).Select("id", "creator_id", "type", "base_url").First(&ch, channelID).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var row DispatchMapping
		if err := tx.Where("channel_id = ? AND downstream = ? AND downstream_group = ?",
			channelID, downstream, group).First(&row).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errors.New("dispatch mapping missing")
			}
			return err
		}
		if row.IdentityId != nil {
			return tx.First(&identity, *row.IdentityId).Error
		}
		if row.Attempts > 0 {
			return errors.New("legacy attempt has no unique identity; manual reconciliation required")
		}
		var maxSeq int
		if err := tx.Model(&DispatchIdentity{}).Where("channel_id = ?", channelID).
			Select("COALESCE(MAX(sequence), 0)").Scan(&maxSeq).Error; err != nil {
			return err
		}
		seq := maxSeq + 1
		var name string
		for range 16 {
			var buf [16]byte
			if _, err := rand.Read(buf[:]); err != nil {
				return err
			}
			candidate := namePrefix + hex.EncodeToString(buf[:])
			var count int64
			if err := tx.Model(&DispatchIdentity{}).Where("name = ?", candidate).Count(&count).Error; err != nil {
				return err
			}
			if count == 0 {
				name = candidate
				break
			}
		}
		if name == "" {
			return errors.New("failed to allocate unique dispatch identity name")
		}
		identity = DispatchIdentity{
			ChannelId: channelID,
			Sequence:  seq,
			Name:      name,
			Attempted: false,
		}
		if err := tx.Create(&identity).Error; err != nil {
			return err
		}
		return tx.Model(&DispatchMapping{}).Where("id = ?", row.Id).Update("identity_id", identity.Id).Error
	})
	if err != nil {
		return nil, err
	}
	return &identity, nil
}

func GetDispatchIdentity(identityID int) (*DispatchIdentity, error) {
	var identity DispatchIdentity
	err := silentDB().First(&identity, identityID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &identity, err
}

func AssignDispatchIdentityProxy(identityID int, proxyID string, proxyURL string) (bool, error) {
	res := silentDB().Model(&DispatchIdentity{}).
		Where("id = ? AND attempted = ?", identityID, false).
		Updates(map[string]any{"proxy_pool_id": proxyID, "proxy_url": proxyURL})
	return res.RowsAffected == 1, res.Error
}

func BeginDispatchIdentityPost(identityID int, expectedProxy *string) (bool, error) {
	query := silentDB().Model(&DispatchIdentity{}).Where("id = ? AND attempted = ?", identityID, false)
	if expectedProxy != nil {
		query = query.Where("proxy_url = ?", *expectedProxy)
	}
	res := query.Update("attempted", true)
	return res.RowsAffected == 1, res.Error
}

func ReleaseRejectedDispatchPost(identityID int) error {
	return silentDB().Model(&DispatchIdentity{}).Where("id = ?", identityID).Update("attempted", false).Error
}

func DispatchHistoryRemoteIDs(channelID int, downstream string, group string) ([]int, error) {
	var ids []int
	err := silentDB().Model(&DispatchHistory{}).
		Where("channel_id = ? AND downstream = ? AND downstream_group = ?", channelID, downstream, group).
		Pluck("remote_channel_id", &ids).Error
	return ids, err
}

// DispatchChannelTotalQuota computes the exact sum of current (ok/dead) and historical used_quota,
// returning overflow=true if the sum exceeds math.MaxInt64.
func DispatchChannelTotalQuota(channelID int) (int64, bool, error) {
	var mappings []DispatchMapping
	if err := silentDB().Select("used_quota").
		Where("channel_id = ? AND downstream <> ? AND status IN ? AND used_quota IS NOT NULL",
			channelID, "-", []string{"ok", "dead"}).Find(&mappings).Error; err != nil {
		return 0, false, err
	}
	var histories []DispatchHistory
	if err := silentDB().Select("used_quota").
		Where("channel_id = ? AND used_quota IS NOT NULL", channelID).Find(&histories).Error; err != nil {
		return 0, false, err
	}
	var total int64
	for _, m := range mappings {
		if m.UsedQuota == nil {
			continue
		}
		if *m.UsedQuota < 0 || *m.UsedQuota > math.MaxInt64-total {
			return 0, true, nil
		}
		total += *m.UsedQuota
	}
	for _, h := range histories {
		if h.UsedQuota == nil {
			continue
		}
		if *h.UsedQuota < 0 || *h.UsedQuota > math.MaxInt64-total {
			return 0, true, nil
		}
		total += *h.UsedQuota
	}
	return total, false, nil
}

// DispatchChannelTotalQuotasBatch computes total used_quota per master channel in batched queries,
// returning the valid totals map and count of channels that overflowed int64.
func DispatchChannelTotalQuotasBatch(channelIDs []int) (map[int]int64, int, error) {
	totals := make(map[int]int64, len(channelIDs))
	if DB == nil || len(channelIDs) == 0 {
		return totals, 0, nil
	}
	overflowed := make(map[int]bool)
	for _, cid := range channelIDs {
		totals[cid] = 0
	}
	addQuota := func(cid int, q *int64) {
		if q == nil || overflowed[cid] {
			return
		}
		if *q < 0 || *q > math.MaxInt64-totals[cid] {
			overflowed[cid] = true
			delete(totals, cid)
			return
		}
		totals[cid] += *q
	}

	const chunkSize = 500
	for start := 0; start < len(channelIDs); start += chunkSize {
		end := min(start+chunkSize, len(channelIDs))
		chunk := channelIDs[start:end]

		var mappings []DispatchMapping
		if err := silentDB().Select("channel_id", "used_quota").
			Where("channel_id IN ? AND downstream <> ? AND status IN ? AND used_quota IS NOT NULL",
				chunk, "-", []string{"ok", "dead"}).Find(&mappings).Error; err != nil {
			return nil, 0, err
		}
		for _, m := range mappings {
			addQuota(m.ChannelId, m.UsedQuota)
		}

		var histories []DispatchHistory
		if err := silentDB().Select("channel_id", "used_quota").
			Where("channel_id IN ? AND used_quota IS NOT NULL", chunk).Find(&histories).Error; err != nil {
			return nil, 0, err
		}
		for _, h := range histories {
			addQuota(h.ChannelId, h.UsedQuota)
		}
	}
	return totals, len(overflowed), nil
}

func LiveDispatchHistoryRows() ([]DispatchHistory, error) {
	var rows []DispatchHistory
	err := silentDB().Where("status = ?", "ok").Find(&rows).Error
	return rows, err
}

func MarkDispatchWaiting(channelID int, reason string) error {
	now := time.Now().Unix()
	msg := truncateString(reason, 2000)
	row := DispatchMapping{
		ChannelId:       channelID,
		Downstream:      "-",
		DownstreamGroup: "",
		Status:          "waiting",
		LastError:       &msg,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	return silentDB().Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "channel_id"}, {Name: "downstream"}, {Name: "downstream_group"}},
		DoUpdates: clause.AssignmentColumns([]string{"status", "last_error", "updated_at"}),
	}).Create(&row).Error
}

func ClearDispatchWaiting(channelID int) error {
	return silentDB().Where("channel_id = ? AND downstream = ? AND status = ?", channelID, "-", "waiting").
		Delete(&DispatchMapping{}).Error
}

func BindExistingDispatchChannel(channelID int, downstream string, group string, remoteID int, stats DispatchBindStats) error {
	return silentDB().Transaction(func(tx *gorm.DB) error {
		var ch Channel
		if err := lockForUpdate(tx).Select("id", "creator_id", "type", "base_url").First(&ch, channelID).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var existing DispatchMapping
		err := tx.Where("channel_id = ? AND downstream = ? AND downstream_group = ?",
			channelID, downstream, group).First(&existing).Error
		hasExisting := err == nil
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if hasExisting && existing.RemoteChannelId != nil && *existing.RemoteChannelId != remoteID {
			return errors.New("This target already has a different downstream channel")
		}

		claimed := false
		var mappingOwners []DispatchMapping
		if err := tx.Select("channel_id").Where("downstream = ? AND remote_channel_id = ?", downstream, remoteID).
			Find(&mappingOwners).Error; err != nil {
			return err
		}
		for _, owner := range mappingOwners {
			if owner.ChannelId != channelID {
				return errors.New("Downstream channel is already bound to another channel")
			}
			claimed = true
		}
		var historyOwners []DispatchHistory
		if err := tx.Select("channel_id").Where("downstream = ? AND remote_channel_id = ?", downstream, remoteID).
			Find(&historyOwners).Error; err != nil {
			return err
		}
		for _, owner := range historyOwners {
			if owner.ChannelId != channelID {
				return errors.New("Downstream channel is already bound to another channel")
			}
			claimed = true
		}
		if claimed {
			return nil
		}

		if hasExisting && existing.IdentityId == nil && existing.Attempts > 0 {
			return errors.New("An uncertain creation must be reconciled before binding a different channel")
		}
		if hasExisting && existing.IdentityId != nil {
			var identity DispatchIdentity
			if err := tx.First(&identity, *existing.IdentityId).Error; err == nil {
				if identity.Attempted && identity.Name != stats.Name {
					return errors.New("An uncertain creation must be reconciled before binding a different channel")
				}
			}
		}

		now := time.Now().Unix()
		status := "dead"
		if stats.Status == 1 || stats.ActivationPending {
			status = "ok"
		}
		rid := remoteID
		if hasExisting {
			if err := tx.Model(&DispatchMapping{}).Where("id = ?", existing.Id).Updates(map[string]any{
				"status":            status,
				"remote_channel_id": &rid,
				"used_quota":        stats.UsedQuota,
				"ban_reason":        stats.BanReason,
				"ban_time":          stats.BanTime,
				"last_error":        nil,
				"exhausted":         false,
				"next_attempt_at":   0,
				"updated_at":        now,
			}).Error; err != nil {
				return err
			}
		} else {
			row := DispatchMapping{
				ChannelId:       channelID,
				Downstream:      downstream,
				DownstreamGroup: group,
				Status:          status,
				RemoteChannelId: &rid,
				UsedQuota:       stats.UsedQuota,
				BanReason:       stats.BanReason,
				BanTime:         stats.BanTime,
				CreatedAt:       now,
				UpdatedAt:       now,
			}
			if err := tx.Create(&row).Error; err != nil {
				return err
			}
		}
		if stats.Name != "" {
			rn := DispatchRemoteName{Downstream: downstream, RemoteChannelId: remoteID, Name: stats.Name}
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "downstream"}, {Name: "remote_channel_id"}},
				DoUpdates: clause.AssignmentColumns([]string{"name"}),
			}).Create(&rn).Error; err != nil {
				return err
			}
		}
		var prevUsedQuota int64
		if hasExisting && existing.UsedQuota != nil {
			prevUsedQuota = *existing.UsedQuota
		}
		if stats.UsedQuota != nil && *stats.UsedQuota != prevUsedQuota && isDispatchUsageLedgerReadyTx(tx) {
			baseURL := ""
			if ch.BaseURL != nil {
				baseURL = *ch.BaseURL
			}
			if err := recordDispatchUsageLedgerDeltasTx(tx, []DispatchUsageLedgerDelta{{
				SyncedAt:   now,
				UserId:     ch.CreatorId,
				Source:     DispatchChannelSourceLabel(ch.Type, baseURL),
				Downstream: downstream,
				DeltaQuota: *stats.UsedQuota - prevUsedQuota,
			}}); err != nil {
				return err
			}
		}
		return tx.Where("channel_id = ? AND downstream = ? AND status = ?", channelID, "-", "waiting").
			Delete(&DispatchMapping{}).Error
	})
}

func ClaimDueDispatchMappings(limit int, enabledDownstreams []string) ([]DispatchDueItem, error) {
	if enabledDownstreams != nil && len(enabledDownstreams) == 0 {
		return nil, nil
	}
	now := time.Now().Unix()
	query := silentDB().Model(&DispatchMapping{}).
		Where("status IN ? AND exhausted = ? AND next_attempt_at <= ? AND downstream <> ?",
			[]string{"pending", "failed"}, false, now, "-")
	if enabledDownstreams != nil {
		query = query.Where("downstream IN ?", enabledDownstreams)
	}
	var rows []DispatchMapping
	err := query.Order("updated_at ASC, channel_id ASC, downstream ASC, downstream_group ASC").
		Limit(limit).Find(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]DispatchDueItem, 0, len(rows))
	for _, r := range rows {
		out = append(out, DispatchDueItem{
			ChannelId:       r.ChannelId,
			Downstream:      r.Downstream,
			DownstreamGroup: r.DownstreamGroup,
			Attempts:        r.Attempts,
			RemoteChannelId: r.RemoteChannelId,
			IdentityId:      r.IdentityId,
		})
	}
	return out, nil
}

func MarkDispatchOK(channelID int, downstream string, group string, remoteID *int, note *string) error {
	now := time.Now().Unix()
	return silentDB().Transaction(func(tx *gorm.DB) error {
		var row DispatchMapping
		if err := tx.Where("channel_id = ? AND downstream = ? AND downstream_group = ?",
			channelID, downstream, group).First(&row).Error; err != nil {
			return err
		}
		if remoteID != nil && row.IdentityId != nil {
			var identity DispatchIdentity
			if err := tx.First(&identity, *row.IdentityId).Error; err == nil && identity.Name != "" {
				rn := DispatchRemoteName{Downstream: downstream, RemoteChannelId: *remoteID, Name: identity.Name}
				if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&rn).Error; err != nil {
					return err
				}
			}
		}
		var trimmedNote *string
		if note != nil && *note != "" {
			v := truncateString(*note, 2000)
			trimmedNote = &v
		}
		return tx.Model(&DispatchMapping{}).Where("id = ?", row.Id).Updates(map[string]any{
			"status":            "ok",
			"remote_channel_id": remoteID,
			"attempts":          row.Attempts + 1,
			"exhausted":         false,
			"last_error":        trimmedNote,
			"updated_at":        now,
		}).Error
	})
}

func MarkDispatchRetry(channelID int, downstream string, group string, errMsg string, nextAt int64, countAttempt bool) error {
	now := time.Now().Unix()
	msg := truncateString(errMsg, 2000)
	updates := map[string]any{
		"status":          "failed",
		"exhausted":       false,
		"next_attempt_at": nextAt,
		"last_error":      &msg,
		"updated_at":      now,
	}
	if countAttempt {
		updates["attempts"] = gorm.Expr("attempts + 1")
	}
	return silentDB().Model(&DispatchMapping{}).
		Where("channel_id = ? AND downstream = ? AND downstream_group = ?", channelID, downstream, group).
		Updates(updates).Error
}

func MarkDispatchExhausted(channelID int, downstream string, group string, errMsg string) error {
	now := time.Now().Unix()
	msg := truncateString(errMsg, 2000)
	return silentDB().Model(&DispatchMapping{}).
		Where("channel_id = ? AND downstream = ? AND downstream_group = ?", channelID, downstream, group).
		Updates(map[string]any{
			"status":     "failed",
			"attempts":   gorm.Expr("attempts + 1"),
			"exhausted":  true,
			"last_error": &msg,
			"updated_at": now,
		}).Error
}

func MarkDispatchBlocked(channelID int, downstream string, group string, reason string) (bool, error) {
	now := time.Now().Unix()
	msg := truncateString(reason, 2000)
	res := silentDB().Model(&DispatchMapping{}).
		Where("channel_id = ? AND downstream = ? AND downstream_group = ? AND remote_channel_id IS NULL AND status IN ?",
			channelID, downstream, group, []string{"pending", "failed"}).
		Updates(map[string]any{
			"status":          "blocked",
			"exhausted":       false,
			"next_attempt_at": 0,
			"last_error":      &msg,
			"updated_at":      now,
		})
	return res.RowsAffected > 0, res.Error
}

func UnblockDispatchMapping(channelID int, downstream string, group string) (bool, error) {
	now := time.Now().Unix()
	res := silentDB().Model(&DispatchMapping{}).
		Where("channel_id = ? AND downstream = ? AND downstream_group = ? AND remote_channel_id IS NULL AND status = ?",
			channelID, downstream, group, "blocked").
		Updates(map[string]any{
			"status":          "pending",
			"exhausted":       false,
			"next_attempt_at": 0,
			"last_error":      nil,
			"updated_at":      now,
		})
	return res.RowsAffected > 0, res.Error
}

func BlockedDispatchMappings() ([]DispatchMapping, error) {
	var rows []DispatchMapping
	err := silentDB().Where("status = ? AND remote_channel_id IS NULL AND downstream <> ?", "blocked", "-").
		Find(&rows).Error
	return rows, err
}

func MarkDispatchDead(channelID int, downstream string, group string) error {
	now := time.Now().Unix()
	return silentDB().Model(&DispatchMapping{}).
		Where("channel_id = ? AND downstream = ? AND downstream_group = ?", channelID, downstream, group).
		Updates(map[string]any{"status": "dead", "updated_at": now}).Error
}

func RestoreActiveDispatchMapping(downstream string, remoteID int) (int64, error) {
	var changed int64
	err := silentDB().Transaction(func(tx *gorm.DB) error {
		res1 := tx.Model(&DispatchMapping{}).
			Where("downstream = ? AND remote_channel_id = ? AND status = ?", downstream, remoteID, "dead").
			Updates(map[string]any{"status": "ok", "ban_reason": nil, "ban_time": nil})
		if res1.Error != nil {
			return res1.Error
		}
		res2 := tx.Model(&DispatchHistory{}).
			Where("downstream = ? AND remote_channel_id = ? AND status = ?", downstream, remoteID, "dead").
			Updates(map[string]any{"status": "ok", "ban_reason": nil, "ban_time": nil})
		if res2.Error != nil {
			return res2.Error
		}
		if err := tx.Where("downstream = ? AND remote_channel_id = ?", downstream, remoteID).
			Delete(&DispatchUsageSettlement{}).Error; err != nil {
			return err
		}
		changed = res1.RowsAffected + res2.RowsAffected
		return nil
	})
	return changed, err
}

func OKDispatchMappings() ([]DispatchMapping, error) {
	var rows []DispatchMapping
	err := silentDB().Where("status = ? AND downstream <> ?", "ok", "-").Find(&rows).Error
	return rows, err
}

func OrphanDispatchMappings() ([]DispatchMapping, error) {
	var rows []DispatchMapping
	err := silentDB().Where("status = ?", "orphan").Find(&rows).Error
	return rows, err
}

func SetDispatchRemoteID(channelID int, downstream string, group string, remoteID int) error {
	now := time.Now().Unix()
	return silentDB().Model(&DispatchMapping{}).
		Where("channel_id = ? AND downstream = ? AND downstream_group = ?", channelID, downstream, group).
		Updates(map[string]any{"remote_channel_id": remoteID, "updated_at": now}).Error
}

func AllDispatchDisplayRows() ([]DispatchDisplayRow, []DispatchDisplayRow, error) {
	var mappings []DispatchMapping
	if err := silentDB().Find(&mappings).Error; err != nil {
		return nil, nil, err
	}
	var histories []DispatchHistory
	if err := silentDB().Order("id ASC").Find(&histories).Error; err != nil {
		return nil, nil, err
	}
	var remoteNames []DispatchRemoteName
	if err := silentDB().Find(&remoteNames).Error; err != nil {
		return nil, nil, err
	}
	type remoteKey struct {
		ds  string
		rid int
	}
	nameByRemote := make(map[remoteKey]string, len(remoteNames))
	for _, rn := range remoteNames {
		nameByRemote[remoteKey{ds: rn.Downstream, rid: rn.RemoteChannelId}] = rn.Name
	}

	var identities []DispatchIdentity
	if err := silentDB().Select("id", "name").Find(&identities).Error; err != nil {
		return nil, nil, err
	}
	nameByIdentity := make(map[int]string, len(identities))
	for _, id := range identities {
		nameByIdentity[id.Id] = id.Name
	}

	currentRows := make([]DispatchDisplayRow, 0, len(mappings))
	for _, m := range mappings {
		remoteName := ""
		if m.RemoteChannelId != nil {
			remoteName = nameByRemote[remoteKey{ds: m.Downstream, rid: *m.RemoteChannelId}]
		}
		if remoteName == "" && m.IdentityId != nil {
			remoteName = nameByIdentity[*m.IdentityId]
		}
		currentRows = append(currentRows, DispatchDisplayRow{
			ChannelId:       m.ChannelId,
			Downstream:      m.Downstream,
			DownstreamGroup: m.DownstreamGroup,
			Status:          m.Status,
			UsedQuota:       m.UsedQuota,
			RemoteChannelId: m.RemoteChannelId,
			BanReason:       m.BanReason,
			BanTime:         m.BanTime,
			LastError:       m.LastError,
			RemoteName:      remoteName,
		})
	}
	historyRows := make([]DispatchDisplayRow, 0, len(histories))
	for _, h := range histories {
		rid := h.RemoteChannelId
		historyRows = append(historyRows, DispatchDisplayRow{
			ChannelId:       h.ChannelId,
			Downstream:      h.Downstream,
			DownstreamGroup: h.DownstreamGroup,
			Status:          h.Status,
			UsedQuota:       h.UsedQuota,
			RemoteChannelId: &rid,
			BanReason:       h.BanReason,
			BanTime:         h.BanTime,
			RemoteName:      nameByRemote[remoteKey{ds: h.Downstream, rid: h.RemoteChannelId}],
		})
	}
	return currentRows, historyRows, nil
}

func DeadDispatchUsageRows(force bool, downstreams map[string]bool) ([]DispatchDeadUsageRow, error) {
	now := time.Now().Unix()
	cutoff := now - DeadUsageRecheckSeconds
	settledFailCutoff := now - DeadUsageFailBackoffSeconds
	unsettledFailCutoff := now - DeadUsageUnsettledFailBackoffSeconds
	var settlements []DispatchUsageSettlement
	if err := silentDB().Find(&settlements).Error; err != nil {
		return nil, err
	}
	var healthRows []DispatchDownstreamHealth
	if err := silentDB().Find(&healthRows).Error; err != nil {
		return nil, err
	}
	type remoteKey struct {
		ds  string
		rid int
	}
	settlementMap := make(map[remoteKey]DispatchUsageSettlement, len(settlements))
	for _, s := range settlements {
		settlementMap[remoteKey{ds: s.Downstream, rid: s.RemoteChannelId}] = s
	}
	healthSeen := make(map[remoteKey]bool, len(healthRows))
	for _, h := range healthRows {
		healthSeen[remoteKey{ds: h.Downstream, rid: h.RemoteChannelId}] = true
	}

	var mappings []DispatchMapping
	if err := silentDB().Where("status = ? AND remote_channel_id IS NOT NULL AND downstream <> ?", "dead", "-").
		Find(&mappings).Error; err != nil {
		return nil, err
	}
	var histories []DispatchHistory
	if err := silentDB().Where("status = ? AND downstream <> ?", "dead", "-").
		Find(&histories).Error; err != nil {
		return nil, err
	}

	rows := make([]DispatchDeadUsageRow, 0, len(mappings)+len(histories))
	appendIfEligible := func(row DispatchDeadUsageRow) {
		if downstreams != nil && !downstreams[row.Downstream] {
			return
		}
		key := remoteKey{ds: row.Downstream, rid: row.RemoteChannelId}
		settlement, hasSettlement := settlementMap[key]
		if !force && hasSettlement && settlement.FinalizedAt != nil {
			return
		}
		completedAt := settlement.CompletedAt
		stableSince := settlement.StableSince
		if stableSince == nil {
			stableSince = completedAt
		}
		if !force && hasSettlement && settlement.LastAttemptAt != nil {
			// Skip dead legs still in failure backoff so a broken downstream cannot starve healthy ones.
			if completedAt != nil && *settlement.LastAttemptAt > settledFailCutoff {
				return
			}
			if completedAt == nil && *settlement.LastAttemptAt > unsettledFailCutoff {
				return
			}
		}
		row.SettlementDueAt = settlement.DueAt
		row.SettlementCompletedAt = completedAt
		row.SettlementStableSince = stableSince
		row.SettlementLastAttemptAt = settlement.LastAttemptAt
		if force || completedAt == nil || *completedAt <= cutoff || !healthSeen[key] {
			rows = append(rows, row)
		}
	}
	for _, m := range mappings {
		if m.RemoteChannelId == nil {
			continue
		}
		appendIfEligible(DispatchDeadUsageRow{
			SourceTable:     "dispatch",
			ChannelId:       m.ChannelId,
			Downstream:      m.Downstream,
			DownstreamGroup: m.DownstreamGroup,
			RemoteChannelId: *m.RemoteChannelId,
			UsedQuota:       m.UsedQuota,
			BanReason:       m.BanReason,
			BanTime:         m.BanTime,
		})
	}
	for _, h := range histories {
		appendIfEligible(DispatchDeadUsageRow{
			SourceTable:     "dispatch_history",
			HistoryId:       h.Id,
			ChannelId:       h.ChannelId,
			Downstream:      h.Downstream,
			DownstreamGroup: h.DownstreamGroup,
			RemoteChannelId: h.RemoteChannelId,
			UsedQuota:       h.UsedQuota,
			BanReason:       h.BanReason,
			BanTime:         h.BanTime,
		})
	}
	if force {
		return rows, nil
	}

	// Partition settled recheck candidates by downstream and round-robin across sites
	// so one stalled/backlogged downstream cannot monopolize DeadUsageRecheckBatchSize.
	settledByDS := make(map[string][]DispatchDeadUsageRow)
	for _, r := range rows {
		if r.SettlementCompletedAt != nil {
			settledByDS[r.Downstream] = append(settledByDS[r.Downstream], r)
		}
	}
	dsNames := make([]string, 0, len(settledByDS))
	for ds, list := range settledByDS {
		dsNames = append(dsNames, ds)
		slices.SortFunc(list, func(a, b DispatchDeadUsageRow) int {
			if *a.SettlementCompletedAt != *b.SettlementCompletedAt {
				if *a.SettlementCompletedAt < *b.SettlementCompletedAt {
					return -1
				}
				return 1
			}
			return a.RemoteChannelId - b.RemoteChannelId
		})
		settledByDS[ds] = list
	}
	slices.Sort(dsNames)

	selected := make(map[remoteKey]bool)
	cursors := make(map[string]int, len(dsNames))
	for len(selected) < DeadUsageRecheckBatchSize {
		progressed := false
		for _, ds := range dsNames {
			list := settledByDS[ds]
			for cursors[ds] < len(list) {
				cand := list[cursors[ds]]
				cursors[ds]++
				rk := remoteKey{ds: cand.Downstream, rid: cand.RemoteChannelId}
				if selected[rk] {
					continue
				}
				selected[rk] = true
				progressed = true
				break
			}
			if len(selected) >= DeadUsageRecheckBatchSize {
				break
			}
		}
		if !progressed {
			break
		}
	}
	unsettled := make([]DispatchDeadUsageRow, 0)
	selectedSettled := make([]DispatchDeadUsageRow, 0, len(selected))
	for _, r := range rows {
		if r.SettlementCompletedAt == nil {
			unsettled = append(unsettled, r)
		} else if selected[remoteKey{ds: r.Downstream, rid: r.RemoteChannelId}] {
			selectedSettled = append(selectedSettled, r)
		}
	}
	// Order unsettled rows persistently: past-due first, then never/oldest attempted, then oldest due_at.
	slices.SortFunc(unsettled, func(a, b DispatchDeadUsageRow) int {
		aPastDue := a.SettlementDueAt <= now
		bPastDue := b.SettlementDueAt <= now
		if aPastDue != bPastDue {
			if aPastDue {
				return -1
			}
			return 1
		}
		var aAttempt, bAttempt int64
		if a.SettlementLastAttemptAt != nil {
			aAttempt = *a.SettlementLastAttemptAt
		}
		if b.SettlementLastAttemptAt != nil {
			bAttempt = *b.SettlementLastAttemptAt
		}
		if aAttempt != bAttempt {
			if aAttempt < bAttempt {
				return -1
			}
			return 1
		}
		if a.SettlementDueAt != b.SettlementDueAt {
			if a.SettlementDueAt < b.SettlementDueAt {
				return -1
			}
			return 1
		}
		if a.Downstream != b.Downstream {
			return strings.Compare(a.Downstream, b.Downstream)
		}
		return a.RemoteChannelId - b.RemoteChannelId
	})
	slices.SortFunc(selectedSettled, func(a, b DispatchDeadUsageRow) int {
		var aAttempt, bAttempt int64
		if a.SettlementLastAttemptAt != nil {
			aAttempt = *a.SettlementLastAttemptAt
		}
		if b.SettlementLastAttemptAt != nil {
			bAttempt = *b.SettlementLastAttemptAt
		}
		if aAttempt != bAttempt {
			if aAttempt < bAttempt {
				return -1
			}
			return 1
		}
		if *a.SettlementCompletedAt != *b.SettlementCompletedAt {
			if *a.SettlementCompletedAt < *b.SettlementCompletedAt {
				return -1
			}
			return 1
		}
		return a.RemoteChannelId - b.RemoteChannelId
	})
	filtered := make([]DispatchDeadUsageRow, 0, len(unsettled)+len(selectedSettled))
	filtered = append(filtered, unsettled...)
	filtered = append(filtered, selectedSettled...)
	return filtered, nil
}

func isTransientDeadlockError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "deadlock") ||
		strings.Contains(msg, "40p01") ||
		strings.Contains(msg, "1213") ||
		strings.Contains(msg, "database is locked")
}

func runWithDeadlockRetry(fn func() error) error {
	var err error
	for attempt := range 4 {
		err = fn()
		if err == nil || !isTransientDeadlockError(err) || attempt == 3 {
			return err
		}
		time.Sleep(time.Duration(50<<attempt) * time.Millisecond)
	}
	return err
}

func RecordDispatchDownstreamHealth(observations []DispatchHealthObservation) error {
	if len(observations) == 0 {
		return nil
	}
	sorted := make([]DispatchHealthObservation, len(observations))
	copy(sorted, observations)
	slices.SortFunc(sorted, func(a, b DispatchHealthObservation) int {
		if a.Downstream != b.Downstream {
			return strings.Compare(a.Downstream, b.Downstream)
		}
		return cmp.Compare(a.RemoteChannelId, b.RemoteChannelId)
	})
	const chunkSize = 200
	for start := 0; start < len(sorted); start += chunkSize {
		end := min(start+chunkSize, len(sorted))
		chunk := sorted[start:end]
		if err := runWithDeadlockRetry(func() error {
			return silentDB().Transaction(func(tx *gorm.DB) error {
				for _, obs := range chunk {
					var status *int
					if obs.Status != nil && (*obs.Status == 1 || *obs.Status == 2 || *obs.Status == 3) {
						v := *obs.Status
						status = &v
					}
					var existing DispatchDownstreamHealth
					err := tx.Where("downstream = ? AND remote_channel_id = ?", obs.Downstream, obs.RemoteChannelId).
						First(&existing).Error
					if errors.Is(err, gorm.ErrRecordNotFound) {
						row := DispatchDownstreamHealth{
							Downstream:      obs.Downstream,
							RemoteChannelId: obs.RemoteChannelId,
							Status:          status,
							CheckedAtMs:     obs.CheckedAtMs,
						}
						if err := tx.Create(&row).Error; err != nil {
							return err
						}
						continue
					}
					if err != nil {
						return err
					}
					if obs.CheckedAtMs >= existing.CheckedAtMs {
						if err := tx.Model(&DispatchDownstreamHealth{}).
							Where("downstream = ? AND remote_channel_id = ? AND checked_at_ms <= ?",
								obs.Downstream, obs.RemoteChannelId, obs.CheckedAtMs).
							Updates(map[string]any{"status": status, "checked_at_ms": obs.CheckedAtMs}).Error; err != nil {
							return err
						}
					}
				}
				return nil
			})
		}); err != nil {
			return err
		}
	}
	return nil
}

func DispatchSettlementDue(downstream string, remoteID int, banTime *int64, now int64) (int64, error) {
	banned := now
	if banTime != nil && *banTime > 0 && *banTime <= now {
		banned = *banTime
	}
	row := DispatchUsageSettlement{
		Downstream:      downstream,
		RemoteChannelId: remoteID,
		DueAt:           banned + 1800,
	}
	if err := silentDB().Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
		return 0, err
	}
	var stored DispatchUsageSettlement
	if err := silentDB().Where("downstream = ? AND remote_channel_id = ?", downstream, remoteID).
		First(&stored).Error; err != nil {
		return 0, err
	}
	return stored.DueAt, nil
}

// SettleDispatchUsage updates a dead leg's 7-day post-settlement stabilization lifecycle:
// - First settlement or usage change: sets/resets stable_since=now (7-day window starts/restarts).
// - No usage change after 7 days since stable_since: marks finalized_at=now (lifecycle permanently closed).
// - No usage change within 7 days: advances completed_at=now while preserving stable_since.
// Returns (finalized, firstSettled, err).
func SettleDispatchUsage(downstream string, remoteID int, now int64, usageChanged bool) (bool, bool, error) {
	var finalized bool
	var firstSettled bool
	err := silentDB().Transaction(func(tx *gorm.DB) error {
		var row DispatchUsageSettlement
		if err := tx.Where("downstream = ? AND remote_channel_id = ?", downstream, remoteID).First(&row).Error; err != nil {
			return err
		}
		wasSettled := row.CompletedAt != nil
		firstSettled = !wasSettled

		var stableSince int64
		switch {
		case !wasSettled || usageChanged:
			stableSince = now
		case row.StableSince != nil && *row.StableSince > 0:
			stableSince = *row.StableSince
		case row.CompletedAt != nil && *row.CompletedAt > 0:
			stableSince = *row.CompletedAt
		default:
			stableSince = now
		}

		updates := map[string]any{
			"completed_at":    now,
			"stable_since":    stableSince,
			"finalized_at":    nil,
			"last_attempt_at": now,
		}
		if wasSettled && !usageChanged && now-stableSince >= DeadUsageFinalizeSeconds {
			updates["finalized_at"] = now
			finalized = true
		}
		return tx.Model(&DispatchUsageSettlement{}).
			Where("downstream = ? AND remote_channel_id = ?", downstream, remoteID).
			Updates(updates).Error
	})
	return finalized, firstSettled, err
}

// RecordDispatchSettlementAttempt updates only last_attempt_at on a failed recheck so
// DeadDispatchUsageRows backs off without altering completed_at or stable_since.
func RecordDispatchSettlementAttempt(downstream string, remoteID int, now int64) error {
	return silentDB().Model(&DispatchUsageSettlement{}).
		Where("downstream = ? AND remote_channel_id = ?", downstream, remoteID).
		Update("last_attempt_at", now).Error
}

// FinalizeDispatchSettlement permanently closes a dead leg (e.g. remote channel deleted / 404).
func FinalizeDispatchSettlement(downstream string, remoteID int, now int64) error {
	return silentDB().Transaction(func(tx *gorm.DB) error {
		var row DispatchUsageSettlement
		err := tx.Where("downstream = ? AND remote_channel_id = ?", downstream, remoteID).First(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return tx.Create(&DispatchUsageSettlement{
				Downstream:      downstream,
				RemoteChannelId: remoteID,
				DueAt:           now,
				CompletedAt:     &now,
				StableSince:     &now,
				FinalizedAt:     &now,
				LastAttemptAt:   &now,
			}).Error
		}
		if err != nil {
			return err
		}
		completedAt := now
		if row.CompletedAt != nil && *row.CompletedAt > 0 {
			completedAt = *row.CompletedAt
		}
		stableSince := completedAt
		if row.StableSince != nil && *row.StableSince > 0 {
			stableSince = *row.StableSince
		}
		return tx.Model(&DispatchUsageSettlement{}).
			Where("downstream = ? AND remote_channel_id = ?", downstream, remoteID).
			Updates(map[string]any{
				"completed_at":    completedAt,
				"stable_since":    stableSince,
				"finalized_at":    now,
				"last_attempt_at": now,
			}).Error
	})
}

func CompleteDispatchSettlement(downstream string, remoteID int, now int64) error {
	_, _, err := SettleDispatchUsage(downstream, remoteID, now, false)
	return err
}

func ReopenDispatchSettlement(downstream string, remoteID int, dueAt int64) error {
	return silentDB().Transaction(func(tx *gorm.DB) error {
		var row DispatchUsageSettlement
		err := tx.Where("downstream = ? AND remote_channel_id = ?", downstream, remoteID).First(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		nextDue := max(row.DueAt, dueAt)
		return tx.Model(&DispatchUsageSettlement{}).
			Where("downstream = ? AND remote_channel_id = ?", downstream, remoteID).
			Updates(map[string]any{
				"due_at":       nextDue,
				"completed_at": nil,
				"stable_since": nil,
				"finalized_at": nil,
			}).Error
	})
}

func DispatchStatusCounts() (map[string]int64, error) {
	var rows []struct {
		Status string
		Count  int64
	}
	err := silentDB().Model(&DispatchMapping{}).Select("status, COUNT(*) as count").
		Group("status").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	counts := make(map[string]int64, len(rows))
	for _, r := range rows {
		counts[r.Status] = r.Count
	}
	return counts, nil
}

// DispatchDownstreamContributions returns per-channel, per-downstream summed used_quota across
// active (ok/dead) mappings and historical records for channel_totals reconciliation.
func DispatchDownstreamContributions() (map[int]map[string]int64, error) {
	result := make(map[int]map[string]int64)
	addQuota := func(cid int, ds string, q *int64) error {
		if ds == "-" || q == nil {
			return nil
		}
		if *q < 0 || *q > 9007199254740991 {
			return fmt.Errorf("invalid dispatch quota %d for channel %d", *q, cid)
		}
		byDS := result[cid]
		if byDS == nil {
			byDS = make(map[string]int64)
			result[cid] = byDS
		}
		if byDS[ds]+*q > 9007199254740991 {
			return fmt.Errorf("dispatch quota overflow for channel %d", cid)
		}
		byDS[ds] += *q
		return nil
	}

	var mappings []DispatchMapping
	if err := silentDB().Select("channel_id", "downstream", "used_quota").
		Where("status IN ? AND downstream <> ?", []string{"ok", "dead"}, "-").
		Find(&mappings).Error; err != nil {
		return nil, err
	}
	for _, m := range mappings {
		if err := addQuota(m.ChannelId, m.Downstream, m.UsedQuota); err != nil {
			return nil, err
		}
	}
	var histories []DispatchHistory
	if err := silentDB().Select("channel_id", "downstream", "used_quota").
		Where("downstream <> ?", "-").Find(&histories).Error; err != nil {
		return nil, err
	}
	for _, h := range histories {
		if err := addQuota(h.ChannelId, h.Downstream, h.UsedQuota); err != nil {
			return nil, err
		}
	}
	return result, nil
}

func FetchPendingDispatchRequests() ([]DispatchRequest, error) {
	var rows []DispatchRequest
	err := silentDB().Order("id ASC").Find(&rows).Error
	return rows, err
}

func DeleteDispatchRequest(id int) error {
	return silentDB().Delete(&DispatchRequest{}, id).Error
}

func FetchPendingDispatchBindingRequests() ([]DispatchBindingRequest, error) {
	var rows []DispatchBindingRequest
	err := silentDB().Where("status = ?", "pending").Order("id ASC").Find(&rows).Error
	return rows, err
}

func FinishDispatchBindingRequest(id int, status string, message string) error {
	return silentDB().Model(&DispatchBindingRequest{}).
		Where("id = ? AND status = ?", id, "pending").
		Updates(map[string]any{"status": status, "message": message}).Error
}

// UpdateChannelUsedQuotaBatch updates channels.used_quota in sorted ID order
// and bounded transactions to prevent lock-order deadlocks across concurrent syncs.
func UpdateChannelUsedQuotaBatch(updates map[int]int64) (int64, error) {
	if len(updates) == 0 {
		return 0, nil
	}
	cids := make([]int, 0, len(updates))
	for cid := range updates {
		cids = append(cids, cid)
	}
	slices.Sort(cids)
	const chunkSize = 200
	var changed int64
	for start := 0; start < len(cids); start += chunkSize {
		end := min(start+chunkSize, len(cids))
		chunk := cids[start:end]
		var chunkChanged int64
		err := runWithDeadlockRetry(func() error {
			chunkChanged = 0
			return silentDB().Transaction(func(tx *gorm.DB) error {
				for _, cid := range chunk {
					val := updates[cid]
					res := tx.Model(&Channel{}).Where("id = ? AND used_quota <> ?", cid, val).
						Update("used_quota", val)
					if res.Error != nil {
						return res.Error
					}
					chunkChanged += res.RowsAffected
				}
				return nil
			})
		})
		if err != nil {
			return changed, err
		}
		changed += chunkChanged
	}
	return changed, nil
}

// UpdateChannelDispatchInfoBatch updates channels.dispatch_info in sorted ID
// order and bounded transactions to prevent lock-order deadlocks.
func UpdateChannelDispatchInfoBatch(updates map[int]string) (int64, error) {
	if len(updates) == 0 {
		return 0, nil
	}
	cids := make([]int, 0, len(updates))
	for cid := range updates {
		cids = append(cids, cid)
	}
	slices.Sort(cids)
	const chunkSize = 200
	var changed int64
	for start := 0; start < len(cids); start += chunkSize {
		end := min(start+chunkSize, len(cids))
		chunk := cids[start:end]
		var chunkChanged int64
		err := runWithDeadlockRetry(func() error {
			chunkChanged = 0
			return silentDB().Transaction(func(tx *gorm.DB) error {
				for _, cid := range chunk {
					text := updates[cid]
					res := tx.Model(&Channel{}).
						Where("id = ? AND (dispatch_info IS NULL OR dispatch_info <> ?)", cid, text).
						Update("dispatch_info", text)
					if res.Error != nil {
						return res.Error
					}
					chunkChanged += res.RowsAffected
				}
				return nil
			})
		})
		if err != nil {
			return changed, err
		}
		changed += chunkChanged
	}
	return changed, nil
}

// UpdateChannelLastSyncTimeBatch monotonically advances channels.last_sync_time
// in sorted ID order and bounded transactions to avoid lock-order conflicts.
func UpdateChannelLastSyncTimeBatch(updates map[int]int64) (int64, error) {
	if len(updates) == 0 {
		return 0, nil
	}
	cids := make([]int, 0, len(updates))
	for cid, ts := range updates {
		if cid > 0 && ts > 0 {
			cids = append(cids, cid)
		}
	}
	if len(cids) == 0 {
		return 0, nil
	}
	slices.Sort(cids)
	const chunkSize = 500
	var changed int64
	for start := 0; start < len(cids); start += chunkSize {
		end := min(start+chunkSize, len(cids))
		chunk := cids[start:end]
		var chunkChanged int64
		err := runWithDeadlockRetry(func() error {
			chunkChanged = 0
			return silentDB().Transaction(func(tx *gorm.DB) error {
				for _, cid := range chunk {
					ts := updates[cid]
					res := tx.Model(&Channel{}).
						Where("id = ? AND (last_sync_time IS NULL OR last_sync_time < ?)", cid, ts).
						Update("last_sync_time", ts)
					if res.Error != nil {
						return res.Error
					}
					chunkChanged += res.RowsAffected
				}
				return nil
			})
		})
		if err != nil {
			return changed, err
		}
		changed += chunkChanged
	}
	return changed, nil
}

// EnsureChannelLastSyncTimeBackfilled performs a one-time idempotent backfill
// of channels.last_sync_time from verified dispatch_downstream_healths records.
func EnsureChannelLastSyncTimeBackfilled() error {
	_, exists, err := GetDispatchMeta(DispatchMetaLastSyncBackfillV1)
	if err != nil || exists {
		return err
	}
	type healthKey struct {
		ds  string
		rid int
	}
	var healthRows []struct {
		Downstream      string
		RemoteChannelId int
		CheckedAtMs     int64
	}
	if err := silentDB().Model(&DispatchDownstreamHealth{}).
		Select("downstream", "remote_channel_id", "checked_at_ms").
		Where("status IS NOT NULL AND checked_at_ms > 0").
		Find(&healthRows).Error; err != nil {
		return err
	}
	healthSec := make(map[healthKey]int64, len(healthRows))
	for _, h := range healthRows {
		if sec := h.CheckedAtMs / 1000; sec > 0 {
			healthSec[healthKey{ds: h.Downstream, rid: h.RemoteChannelId}] = sec
		}
	}
	maxSync := make(map[int]int64)
	if len(healthSec) > 0 {
		var mappings []struct {
			ChannelId       int
			Downstream      string
			RemoteChannelId *int
		}
		if err := silentDB().Model(&DispatchMapping{}).
			Select("channel_id", "downstream", "remote_channel_id").
			Where("remote_channel_id IS NOT NULL AND downstream <> ?", "-").
			Find(&mappings).Error; err != nil {
			return err
		}
		for _, m := range mappings {
			if m.RemoteChannelId == nil {
				continue
			}
			if sec := healthSec[healthKey{ds: m.Downstream, rid: *m.RemoteChannelId}]; sec > maxSync[m.ChannelId] {
				maxSync[m.ChannelId] = sec
			}
		}
		var histories []struct {
			ChannelId       int
			Downstream      string
			RemoteChannelId int
		}
		if err := silentDB().Model(&DispatchHistory{}).
			Select("channel_id", "downstream", "remote_channel_id").
			Where("downstream <> ?", "-").
			Find(&histories).Error; err != nil {
			return err
		}
		for _, h := range histories {
			if sec := healthSec[healthKey{ds: h.Downstream, rid: h.RemoteChannelId}]; sec > maxSync[h.ChannelId] {
				maxSync[h.ChannelId] = sec
			}
		}
	}
	if len(maxSync) > 0 {
		if _, err := UpdateChannelLastSyncTimeBatch(maxSync); err != nil {
			return err
		}
	}
	return SetDispatchMeta(DispatchMetaLastSyncBackfillV1, "1")
}

// AutoDisableMasterChannel transitions an enabled channel (status=1) to auto-disabled (status=3).
// When reason is non-empty, it also records status_reason and status_time in other_info.
func AutoDisableMasterChannel(channelID int, reason string) (bool, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		res := silentDB().Model(&Channel{}).
			Where("id = ? AND status = ?", channelID, common.ChannelStatusEnabled).
			Update("status", common.ChannelStatusAutoDisabled)
		return res.RowsAffected > 0, res.Error
	}
	written, err := UpdateChannelOtherInfo(channelID, func(channel *Channel) (map[string]any, error) {
		if channel.Status != common.ChannelStatusEnabled {
			return nil, nil
		}
		info := channel.GetOtherInfo()
		info["status_reason"] = reason
		info["status_time"] = common.GetTimestamp()
		channel.SetOtherInfo(info)
		return map[string]any{"status": common.ChannelStatusAutoDisabled}, nil
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	return written, err
}

// RemoveInvalidChannelGroups updates a channel's group column only if it still equals oldGroup.
func RemoveInvalidChannelGroups(channelID int, oldGroup string, newGroup string) (bool, error) {
	res := silentDB().Model(&Channel{}).
		Where("id = ? AND "+commonGroupCol+" = ?", channelID, oldGroup).
		Update("group", newGroup)
	return res.RowsAffected > 0, res.Error
}

// SetChannelGroupDirect updates a channel's group column directly.
func SetChannelGroupDirect(channelID int, group string) (bool, error) {
	res := silentDB().Model(&Channel{}).Where("id = ?", channelID).Update("group", group)
	return res.RowsAffected > 0, res.Error
}

// RestoreMasterChannel re-enables a channel (status=1) and restores its group.
func RestoreMasterChannel(channelID int, group string) (bool, error) {
	res := silentDB().Model(&Channel{}).Where("id = ?", channelID).
		Updates(map[string]any{"status": common.ChannelStatusEnabled, "group": group})
	return res.RowsAffected > 0, res.Error
}

// CreateDispatchSyncLog persists a single usage-related dispatcher synchronization log row.
func CreateDispatchSyncLog(entry *DispatchSyncLog) error {
	if DB == nil || entry == nil {
		return nil
	}
	if entry.StartedAt <= 0 {
		entry.StartedAt = time.Now().Unix()
	}
	if entry.TriggerSource == "" {
		entry.TriggerSource = DispatchSyncTriggerScheduled
	}
	if entry.NodeName == "" {
		entry.NodeName = common.NodeName
	}
	entry.NodeName = truncateString(entry.NodeName, 64)
	entry.Summary = truncateString(entry.Summary, 512)
	entry.ErrorMessage = truncateString(entry.ErrorMessage, 2000)
	return silentDB().Create(entry).Error
}

// GetDispatchSyncLogs returns paginated dispatcher sync logs ordered from newest to oldest.
func GetDispatchSyncLogs(filter DispatchSyncLogFilter, startIdx int, num int) ([]*DispatchSyncLog, int64, error) {
	if DB == nil {
		return []*DispatchSyncLog{}, 0, nil
	}
	tx := silentDB().Model(&DispatchSyncLog{})
	if filter.SyncType != "" {
		tx = tx.Where("sync_type = ?", filter.SyncType)
	}
	if filter.Status != "" {
		tx = tx.Where("status = ?", filter.Status)
	}
	if filter.TriggerSource != "" {
		tx = tx.Where("trigger_source = ?", filter.TriggerSource)
	}
	if filter.StartTime > 0 {
		tx = tx.Where("started_at >= ?", filter.StartTime)
	}
	if filter.EndTime > 0 {
		tx = tx.Where("started_at <= ?", filter.EndTime)
	}
	var total int64
	if err := tx.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []*DispatchSyncLog
	if err := tx.Order("started_at DESC, id DESC").Limit(num).Offset(startIdx).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}

// PruneDispatchSyncLogs deletes expired or overflow sync log rows across SQLite, MySQL, and PostgreSQL.
func PruneDispatchSyncLogs(retentionSeconds int64, maxRows int) error {
	if DB == nil {
		return nil
	}
	if retentionSeconds > 0 {
		cutoff := time.Now().Unix() - retentionSeconds
		if err := silentDB().Where("started_at < ?", cutoff).Delete(&DispatchSyncLog{}).Error; err != nil {
			return err
		}
	}
	if maxRows > 0 {
		var boundary DispatchSyncLog
		err := silentDB().Select("id", "started_at").
			Order("started_at DESC, id DESC").
			Limit(1).
			Offset(maxRows).
			First(&boundary).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		return silentDB().Where("started_at < ? OR (started_at = ? AND id <= ?)",
			boundary.StartedAt, boundary.StartedAt, boundary.Id).
			Delete(&DispatchSyncLog{}).Error
	}
	return nil
}

// LookupDispatchChannelMetaAndRemoteNames loads non-secret master channel metadata and cached remote names in batch.
func LookupDispatchChannelMetaAndRemoteNames(channelIDs []int, remotePairs [][2]any) (map[int]DispatchMasterChannelMeta, map[string]string) {
	chMeta := make(map[int]DispatchMasterChannelMeta, len(channelIDs))
	remoteNames := make(map[string]string, len(remotePairs))
	if DB == nil {
		return chMeta, remoteNames
	}
	if len(channelIDs) > 0 {
		var channels []Channel
		err := silentDB().
			Select([]string{
				"id", "name", "creator_id", "base_url", "type", "status", "group", "tag",
				"used_quota", "balance", "created_time", "test_time",
				"response_time", "priority", "weight", "auto_ban",
				"remark", "other_info", "azure_meta", "openai_meta",
			}).
			Where("id IN ?", channelIDs).
			Find(&channels).Error
		if err == nil {
			for _, ch := range channels {
				chMeta[ch.Id] = DispatchMasterChannelMeta{
					Id:           ch.Id,
					Name:         ch.Name,
					CreatorId:    ch.CreatorId,
					BaseURL:      ch.BaseURL,
					Type:         ch.Type,
					Status:       ch.Status,
					Group:        ch.Group,
					Tag:          ch.Tag,
					UsedQuota:    ch.UsedQuota,
					Balance:      ch.Balance,
					CreatedTime:  ch.CreatedTime,
					TestTime:     ch.TestTime,
					ResponseTime: ch.ResponseTime,
					Priority:     ch.Priority,
					Weight:       ch.Weight,
					AutoBan:      ch.AutoBan,
					Remark:       ch.Remark,
					OtherInfo:    ch.OtherInfo,
					AzureMeta:    ch.AzureMeta,
					OpenAIMeta:   ch.OpenAIMeta,
				}
			}
		}
	}
	if len(remotePairs) > 0 {
		dsSet := make(map[string]bool)
		ridSet := make(map[int]bool)
		for _, pair := range remotePairs {
			ds, _ := pair[0].(string)
			rid, _ := pair[1].(int)
			if ds != "" && rid > 0 {
				dsSet[ds] = true
				ridSet[rid] = true
			}
		}
		dsList := make([]string, 0, len(dsSet))
		for ds := range dsSet {
			dsList = append(dsList, ds)
		}
		ridList := make([]int, 0, len(ridSet))
		for rid := range ridSet {
			ridList = append(ridList, rid)
		}
		if len(dsList) > 0 && len(ridList) > 0 {
			var rows []DispatchRemoteName
			if err := silentDB().Where("downstream IN ? AND remote_channel_id IN ?", dsList, ridList).Find(&rows).Error; err == nil {
				for _, r := range rows {
					remoteNames[r.Downstream+"\x00"+strconv.Itoa(r.RemoteChannelId)] = r.Name
				}
			}
		}
	}
	return chMeta, remoteNames
}

// CreateDispatchChannelSyncLogsBatch persists per-channel sync log entries in chunks.
func CreateDispatchChannelSyncLogsBatch(entries []DispatchChannelSyncLog) error {
	if DB == nil || len(entries) == 0 {
		return nil
	}
	now := time.Now().Unix()
	for i := range entries {
		if entries[i].SyncedAt <= 0 {
			entries[i].SyncedAt = now
		}
		if entries[i].TriggerSource == "" {
			entries[i].TriggerSource = DispatchSyncTriggerScheduled
		}
		if entries[i].SourceTable == "" {
			entries[i].SourceTable = "dispatch"
		}
		entries[i].ChannelName = truncateString(entries[i].ChannelName, 191)
		entries[i].ChannelSource = truncateString(entries[i].ChannelSource, 64)
		entries[i].Downstream = truncateString(entries[i].Downstream, 64)
		entries[i].DownstreamGroup = truncateString(entries[i].DownstreamGroup, 191)
		entries[i].RemoteChannelName = truncateString(entries[i].RemoteChannelName, 191)
		entries[i].BanReason = truncateString(entries[i].BanReason, 512)
		entries[i].ErrorMessage = truncateString(entries[i].ErrorMessage, 2000)
	}
	return silentDB().CreateInBatches(entries, 200).Error
}

func applyDispatchChannelSyncLogFilter(tx *gorm.DB, filter DispatchChannelSyncLogFilter) *gorm.DB {
	if filter.SyncLogId > 0 {
		tx = tx.Where("sync_log_id = ?", filter.SyncLogId)
	}
	if filter.SyncType != "" {
		tx = tx.Where("sync_type = ?", filter.SyncType)
	}
	if filter.TriggerSource != "" {
		tx = tx.Where("trigger_source = ?", filter.TriggerSource)
	}
	if filter.Status != "" {
		tx = tx.Where("status = ?", filter.Status)
	}
	if filter.Event != "" {
		tx = tx.Where("event = ?", filter.Event)
	}
	if filter.Downstream != "" {
		tx = tx.Where("downstream = ?", filter.Downstream)
	}
	if filter.DownstreamGroup != "" {
		like := "%" + escapeLikePattern(filter.DownstreamGroup) + "%"
		tx = tx.Where("downstream_group LIKE ? ESCAPE '!'", like)
	}
	if filter.SourceTable != "" {
		tx = tx.Where("source_table = ?", filter.SourceTable)
	}
	if filter.RemoteStatus != nil {
		tx = tx.Where("remote_status = ?", *filter.RemoteStatus)
	}
	if filter.ChannelId > 0 {
		tx = tx.Where("channel_id = ?", filter.ChannelId)
	}
	if filter.RemoteChannelId > 0 {
		tx = tx.Where("remote_channel_id = ?", filter.RemoteChannelId)
	}
	if filter.OwnerId > 0 {
		tx = tx.Where("channel_id IN (?)", WhereChannelOwnedBy(DB.Model(&Channel{}).Select("id"), filter.OwnerId, true))
	}
	if len(filter.CreatorIds) > 0 {
		tx = tx.Where("channel_id IN (?)", DB.Model(&Channel{}).Select("id").Where("creator_id IN ?", filter.CreatorIds))
	}
	if filter.Keyword != "" {
		like := "%" + escapeLikePattern(filter.Keyword) + "%"
		if filter.OwnerId > 0 {
			// Matching hidden columns would let an owner probe their content.
			tx = tx.Where("channel_name LIKE ? ESCAPE '!' OR downstream_group LIKE ? ESCAPE '!' OR ban_reason LIKE ? ESCAPE '!'", like, like, like)
		} else {
			tx = tx.Where("channel_name LIKE ? ESCAPE '!' OR remote_channel_name LIKE ? ESCAPE '!' OR downstream_group LIKE ? ESCAPE '!' OR ban_reason LIKE ? ESCAPE '!' OR error_message LIKE ? ESCAPE '!'",
				like, like, like, like, like)
		}
	}
	if filter.OnlyDelta {
		tx = tx.Where("delta_quota <> 0")
	}
	if visibleSince := GetDispatchUsageHistoryVisibleSince(); visibleSince > 0 {
		tx = tx.Where("synced_at >= ?", visibleSince)
	}
	if filter.StartTime > 0 {
		tx = tx.Where("synced_at >= ?", filter.StartTime)
	}
	if filter.EndTime > 0 {
		tx = tx.Where("synced_at <= ?", filter.EndTime)
	}
	return tx
}

// GetDispatchChannelSyncLogs returns paginated per-channel sync logs and aggregate summary.
func GetDispatchChannelSyncLogs(filter DispatchChannelSyncLogFilter, startIdx int, num int) ([]*DispatchChannelSyncLog, int64, DispatchChannelSyncLogSummary, error) {
	var summary DispatchChannelSyncLogSummary
	if DB == nil || filter.ForceEmpty {
		return []*DispatchChannelSyncLog{}, 0, summary, nil
	}
	base := applyDispatchChannelSyncLogFilter(silentDB().Model(&DispatchChannelSyncLog{}), filter)
	var total int64
	if err := base.Count(&total).Error; err != nil {
		return nil, 0, summary, err
	}
	var agg struct {
		TotalDelta  int64
		FailedCount int64
		DeadCount   int64
	}
	aggQuery := applyDispatchChannelSyncLogFilter(silentDB().Model(&DispatchChannelSyncLog{}), filter).
		Select(
			"COALESCE(SUM(delta_quota), 0) AS total_delta, "+
				"COALESCE(SUM(CASE WHEN status = ? THEN 1 ELSE 0 END), 0) AS failed_count, "+
				"COALESCE(SUM(CASE WHEN event = ? THEN 1 ELSE 0 END), 0) AS dead_count",
			DispatchSyncStatusFailed,
			DispatchChannelEventMarkedDead,
		)
	if err := aggQuery.Scan(&agg).Error; err != nil {
		return nil, 0, summary, err
	}
	summary.TotalDeltaQuota = agg.TotalDelta
	summary.FailedCount = agg.FailedCount
	summary.DeadCount = agg.DeadCount

	var rows []*DispatchChannelSyncLog
	listQuery := applyDispatchChannelSyncLogFilter(silentDB().Model(&DispatchChannelSyncLog{}), filter)
	if err := listQuery.Order("synced_at DESC, id DESC").Limit(num).Offset(startIdx).Find(&rows).Error; err != nil {
		return nil, 0, summary, err
	}
	return rows, total, summary, nil
}

// DispatchChannelSyncLogDownstreams lists the downstream names that appear in
// the sync logs of one owner's channels.
func DispatchChannelSyncLogDownstreams(ownerId int) ([]string, error) {
	names := make([]string, 0)
	if DB == nil || ownerId <= 0 {
		return names, nil
	}
	err := applyDispatchChannelSyncLogFilter(silentDB().Model(&DispatchChannelSyncLog{}), DispatchChannelSyncLogFilter{OwnerId: ownerId}).
		Distinct("downstream").
		Order("downstream").
		Pluck("downstream", &names).Error
	return names, err
}

// PruneDispatchChannelSyncLogs removes expired or excess per-channel sync log rows.
func PruneDispatchChannelSyncLogs(retentionSeconds int64, maxRows int) error {
	if DB == nil {
		return nil
	}
	if retentionSeconds > 0 {
		cutoff := time.Now().Unix() - retentionSeconds
		if err := silentDB().Where("synced_at < ?", cutoff).Delete(&DispatchChannelSyncLog{}).Error; err != nil {
			return err
		}
	}
	if maxRows > 0 {
		var boundary DispatchChannelSyncLog
		err := silentDB().Select("id", "synced_at").
			Order("synced_at DESC, id DESC").
			Limit(1).
			Offset(maxRows).
			First(&boundary).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		return silentDB().Where("synced_at < ? OR (synced_at = ? AND id <= ?)",
			boundary.SyncedAt, boundary.SyncedAt, boundary.Id).
			Delete(&DispatchChannelSyncLog{}).Error
	}
	return nil
}

// CreateDispatchPushLog persists a single per-channel downstream push/delivery log entry.
func CreateDispatchPushLog(entry *DispatchPushLog) error {
	if DB == nil || entry == nil {
		return nil
	}
	if entry.PushedAt <= 0 {
		entry.PushedAt = time.Now().Unix()
	}
	if entry.TriggerSource == "" {
		entry.TriggerSource = DispatchSyncTriggerScheduled
	}
	if entry.Attempt <= 0 {
		entry.Attempt = 1
	}
	if entry.NodeName == "" {
		entry.NodeName = common.NodeName
	}
	entry.Action = truncateString(entry.Action, 24)
	entry.Event = truncateString(entry.Event, 32)
	entry.Status = truncateString(entry.Status, 16)
	entry.Stage = truncateString(entry.Stage, 64)
	entry.ChannelName = truncateString(entry.ChannelName, 191)
	entry.Downstream = truncateString(entry.Downstream, 64)
	entry.DownstreamGroup = truncateString(entry.DownstreamGroup, 191)
	entry.RemoteChannelName = truncateString(entry.RemoteChannelName, 191)
	entry.NodeName = truncateString(entry.NodeName, 64)
	entry.ErrorMessage = truncateString(entry.ErrorMessage, 2000)
	return silentDB().Create(entry).Error
}

func applyDispatchPushLogFilter(tx *gorm.DB, filter DispatchPushLogFilter) *gorm.DB {
	if filter.Action != "" {
		tx = tx.Where("action = ?", filter.Action)
	}
	if filter.Event != "" {
		tx = tx.Where("event = ?", filter.Event)
	}
	if filter.Status != "" {
		tx = tx.Where("status = ?", filter.Status)
	}
	if filter.TriggerSource != "" {
		tx = tx.Where("trigger_source = ?", filter.TriggerSource)
	}
	if filter.Downstream != "" {
		tx = tx.Where("downstream = ?", filter.Downstream)
	}
	if filter.DownstreamGroup != "" {
		like := "%" + escapeLikePattern(filter.DownstreamGroup) + "%"
		tx = tx.Where("downstream_group LIKE ? ESCAPE '!'", like)
	}
	if filter.ChannelId > 0 {
		tx = tx.Where("channel_id = ?", filter.ChannelId)
	}
	if filter.RemoteChannelId > 0 {
		tx = tx.Where("remote_channel_id = ?", filter.RemoteChannelId)
	}
	if len(filter.CreatorIds) > 0 {
		tx = tx.Where("channel_id IN (?)", DB.Model(&Channel{}).Select("id").Where("creator_id IN ?", filter.CreatorIds))
	}
	if filter.Keyword != "" {
		like := "%" + escapeLikePattern(filter.Keyword) + "%"
		tx = tx.Where("channel_name LIKE ? ESCAPE '!' OR remote_channel_name LIKE ? ESCAPE '!' OR downstream_group LIKE ? ESCAPE '!' OR stage LIKE ? ESCAPE '!' OR error_message LIKE ? ESCAPE '!'",
			like, like, like, like, like)
	}
	if filter.StartTime > 0 {
		tx = tx.Where("pushed_at >= ?", filter.StartTime)
	}
	if filter.EndTime > 0 {
		tx = tx.Where("pushed_at <= ?", filter.EndTime)
	}
	return tx
}

// GetDispatchPushLogs returns paginated push logs and aggregate counts ordered newest first.
func GetDispatchPushLogs(filter DispatchPushLogFilter, startIdx int, num int) ([]*DispatchPushLog, int64, DispatchPushLogSummary, error) {
	var summary DispatchPushLogSummary
	if DB == nil || filter.ForceEmpty {
		return []*DispatchPushLog{}, 0, summary, nil
	}
	base := applyDispatchPushLogFilter(silentDB().Model(&DispatchPushLog{}), filter)
	var total int64
	if err := base.Count(&total).Error; err != nil {
		return nil, 0, summary, err
	}
	var agg struct {
		SuccessCount int64
		RetryCount   int64
		FailedCount  int64
	}
	aggQuery := applyDispatchPushLogFilter(silentDB().Model(&DispatchPushLog{}), filter).
		Select(
			"COALESCE(SUM(CASE WHEN status = ? THEN 1 ELSE 0 END), 0) AS success_count, "+
				"COALESCE(SUM(CASE WHEN status = ? THEN 1 ELSE 0 END), 0) AS retry_count, "+
				"COALESCE(SUM(CASE WHEN status = ? THEN 1 ELSE 0 END), 0) AS failed_count",
			DispatchPushStatusSuccess,
			DispatchPushStatusRetry,
			DispatchPushStatusFailed,
		)
	if err := aggQuery.Scan(&agg).Error; err != nil {
		return nil, 0, summary, err
	}
	summary.SuccessCount = agg.SuccessCount
	summary.RetryCount = agg.RetryCount
	summary.FailedCount = agg.FailedCount

	var rows []*DispatchPushLog
	listQuery := applyDispatchPushLogFilter(silentDB().Model(&DispatchPushLog{}), filter)
	if err := listQuery.Order("pushed_at DESC, id DESC").Limit(num).Offset(startIdx).Find(&rows).Error; err != nil {
		return nil, 0, summary, err
	}
	return rows, total, summary, nil
}

// PruneDispatchPushLogs deletes expired or overflow push log rows across SQLite, MySQL, and PostgreSQL.
func PruneDispatchPushLogs(retentionSeconds int64, maxRows int) error {
	if DB == nil {
		return nil
	}
	if retentionSeconds > 0 {
		cutoff := time.Now().Unix() - retentionSeconds
		if err := silentDB().Where("pushed_at < ?", cutoff).Delete(&DispatchPushLog{}).Error; err != nil {
			return err
		}
	}
	if maxRows > 0 {
		var boundary DispatchPushLog
		err := silentDB().Select("id", "pushed_at").
			Order("pushed_at DESC, id DESC").
			Limit(1).
			Offset(maxRows).
			First(&boundary).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		return silentDB().Where("pushed_at < ? OR (pushed_at = ? AND id <= ?)",
			boundary.PushedAt, boundary.PushedAt, boundary.Id).
			Delete(&DispatchPushLog{}).Error
	}
	return nil
}

// HasDispatchRemoteTarget reports whether (downstream, remoteID) is linked to
// channelID in active mappings or dispatch history.
func HasDispatchRemoteTarget(channelID int, downstream string, remoteID int) (bool, error) {
	if DB == nil || channelID <= 0 || downstream == "" || remoteID <= 0 {
		return false, nil
	}
	var count int64
	if err := silentDB().Model(&DispatchMapping{}).
		Where("channel_id = ? AND downstream = ? AND remote_channel_id = ?", channelID, downstream, remoteID).
		Count(&count).Error; err != nil {
		return false, err
	}
	if count > 0 {
		return true, nil
	}
	if err := silentDB().Model(&DispatchHistory{}).
		Where("channel_id = ? AND downstream = ? AND remote_channel_id = ?", channelID, downstream, remoteID).
		Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

// SyncDispatchRemoteChannelLocalState refreshes cached remote display state
// (remote name, mapping/history status, observed usage + ledger, downstream
// health, master channel used_quota/last_sync_time, and dispatch_info badge
// cache) after a direct customer-site edit or status restore.
func SyncDispatchRemoteChannelLocalState(
	channelID int,
	downstream string,
	remoteID int,
	name string,
	status *int,
	banReason *string,
	banTime *int64,
	usedQuota *int64,
	quotaPerUnit float64,
) error {
	if DB == nil || downstream == "" || remoteID <= 0 {
		return nil
	}
	trimmedName := strings.TrimSpace(name)
	now := time.Now().Unix()
	qpu := quotaPerUnit
	if qpu <= 0 {
		qpu = 500000
	}

	effectiveReason := banReason
	if status != nil && (*status == 2 || *status == 3) && effectiveReason == nil && *status == 2 {
		defaultReason := "[手动禁用]"
		effectiveReason = &defaultReason
	} else if status != nil && *status == 1 {
		effectiveReason = nil
		banTime = nil
	}

	if usedQuota != nil && channelID > 0 {
		if _, obsErr := ApplyDispatchUsageObservation(DispatchUsageObservation{
			SyncedAt:        now,
			ChannelId:       channelID,
			Downstream:      downstream,
			RemoteChannelId: remoteID,
			UsedQuota:       usedQuota,
			BanReason:       effectiveReason,
			BanTime:         banTime,
		}); obsErr != nil && !errors.Is(obsErr, gorm.ErrRecordNotFound) {
			return obsErr
		}
	}

	err := silentDB().Transaction(func(tx *gorm.DB) error {
		if trimmedName != "" {
			rn := DispatchRemoteName{
				Downstream:      downstream,
				RemoteChannelId: remoteID,
				Name:            truncateString(trimmedName, 191),
			}
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "downstream"}, {Name: "remote_channel_id"}},
				DoUpdates: clause.AssignmentColumns([]string{"name"}),
			}).Create(&rn).Error; err != nil {
				return err
			}
		}

		if status != nil {
			switch *status {
			case 1:
				if err := tx.Model(&DispatchMapping{}).
					Where("downstream = ? AND remote_channel_id = ? AND status = ?", downstream, remoteID, "dead").
					Updates(map[string]any{"status": "ok", "ban_reason": nil, "ban_time": nil, "updated_at": now}).Error; err != nil {
					return err
				}
				if err := tx.Model(&DispatchHistory{}).
					Where("downstream = ? AND remote_channel_id = ? AND status = ?", downstream, remoteID, "dead").
					Updates(map[string]any{"status": "ok", "ban_reason": nil, "ban_time": nil}).Error; err != nil {
					return err
				}
				if err := tx.Where("downstream = ? AND remote_channel_id = ?", downstream, remoteID).
					Delete(&DispatchUsageSettlement{}).Error; err != nil {
					return err
				}
			case 2, 3:
				if err := tx.Model(&DispatchMapping{}).
					Where("downstream = ? AND remote_channel_id = ? AND status IN ?", downstream, remoteID, []string{"ok", "dead"}).
					Updates(map[string]any{"status": "dead", "ban_reason": effectiveReason, "ban_time": banTime, "updated_at": now}).Error; err != nil {
					return err
				}
				if err := tx.Model(&DispatchHistory{}).
					Where("downstream = ? AND remote_channel_id = ? AND status IN ?", downstream, remoteID, []string{"ok", "dead"}).
					Updates(map[string]any{"status": "dead", "ban_reason": effectiveReason, "ban_time": banTime}).Error; err != nil {
					return err
				}
			}
		}

		if channelID > 0 {
			var ch Channel
			if err := tx.Select("id", "dispatch_info").First(&ch, channelID).Error; err == nil && strings.TrimSpace(ch.DispatchInfo) != "" {
				var entries []map[string]any
				if common.UnmarshalJsonStr(ch.DispatchInfo, &entries) == nil && len(entries) > 0 {
					changed := false
					for _, entry := range entries {
						dsVal, _ := entry["ds"].(string)
						ridVal, okRid := parseIntField(entry["rid"])
						if dsVal != downstream || !okRid || ridVal != remoteID {
							continue
						}
						if trimmedName != "" {
							entry["name"] = trimmedName
							changed = true
						}
						if usedQuota != nil {
							entry["usd"] = math.Round((float64(*usedQuota)/qpu)*100) / 100
							changed = true
						}
						if status != nil {
							switch *status {
							case 1:
								entry["st"] = "ok"
								delete(entry, "rsn")
								delete(entry, "t")
								changed = true
							case 2, 3:
								entry["st"] = "dead"
								if effectiveReason != nil && *effectiveReason != "" {
									entry["rsn"] = *effectiveReason
								}
								if banTime != nil && *banTime > 0 {
									entry["t"] = *banTime
								}
								changed = true
							}
						}
					}
					if changed {
						if encoded, marshalErr := common.Marshal(entries); marshalErr == nil {
							if err := tx.Model(&Channel{}).Where("id = ?", channelID).
								Update("dispatch_info", string(encoded)).Error; err != nil {
								return err
							}
						}
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if status != nil && (*status == 1 || *status == 2 || *status == 3) {
		_ = RecordDispatchDownstreamHealth([]DispatchHealthObservation{{
			Downstream:      downstream,
			RemoteChannelId: remoteID,
			Status:          status,
			CheckedAtMs:     time.Now().UnixMilli(),
		}})
	}
	if channelID > 0 {
		if usedQuota != nil {
			if quotaUpdates, _, qErr := DispatchChannelTotalQuotasBatch([]int{channelID}); qErr == nil && len(quotaUpdates) > 0 {
				_, _ = UpdateChannelUsedQuotaBatch(quotaUpdates)
			}
		}
		if usedQuota != nil || status != nil {
			_, _ = UpdateChannelLastSyncTimeBatch(map[int]int64{channelID: now})
		}
	}
	return nil
}
