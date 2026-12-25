package model

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const (
	AuditCategoryLogin       = "login"
	AuditCategorySecurity    = "security"
	AuditCategoryOperation   = "operation"
	AuditCategoryAccessToken = "access_token"
)

// AuditLog is retained independently of usage logs and their cleanup/TTL policy.
// TokenRef identifies a PAT generation without storing its bearer credential.
type AuditLog struct {
	Id             int        `json:"id"`
	EventId        string     `json:"event_id" gorm:"type:varchar(64);uniqueIndex;index:idx_audit_time_event,priority:2"`
	UserId         int        `json:"user_id" gorm:"index:idx_audit_user_time,priority:1"`
	Username       string     `json:"username" gorm:"type:varchar(64);index"`
	ParentUsername string     `json:"parent_username,omitempty" gorm:"-"`
	ActorRole      int        `json:"actor_role"` // Immutable role of the actor when the event began, not the log owner.
	CreatedAt      int64      `json:"created_at" gorm:"type:bigint;index:idx_audit_user_time,priority:2;index:idx_audit_token_time,priority:2;index;index:idx_audit_time_event,priority:1"`
	Category       string     `json:"category" gorm:"type:varchar(24);index"`
	Severity       string     `json:"severity" gorm:"type:varchar(16);index"`
	SeverityReason string     `json:"severity_reason,omitempty" gorm:"-"`
	Action         string     `json:"action" gorm:"type:varchar(128)"`
	TokenRef       string     `json:"token_ref" gorm:"type:varchar(64);index:idx_audit_token_time,priority:1"`
	AuthMethod     string     `json:"auth_method" gorm:"type:varchar(24)"`
	Ip             string     `json:"ip" gorm:"type:varchar(64)"`
	UserAgent      string     `json:"user_agent" gorm:"type:varchar(512)"`
	Method         string     `json:"method" gorm:"type:varchar(16)"`
	Route          string     `json:"route" gorm:"type:varchar(255)"`
	Status         int        `json:"status"`
	Success        bool       `json:"success"`
	RequestId      string     `json:"request_id" gorm:"type:varchar(64);index"`
	Content        string     `json:"content" gorm:"type:text"`
	Other          AuditOther `json:"other" gorm:"type:json"`
}

type AuditLogFilter struct {
	SelfView        bool // Server-selected metadata projection, independent of the viewer's actual role.
	UserId          int
	UserIds         []int
	ForceEmpty      bool
	Username        string
	Category        string
	ExcludeCategory string
	Severities      []string
	TokenRef        string
	ExcludeTokenRef string
	RequestId       string
	ActorRole       int // 0 matches any role; otherwise the actor's role when the event began.
	StartTimestamp  int64
	EndTimestamp    int64
	Success         *bool
}

func AccessTokenFingerprint(token string) string {
	// PostgreSQL returns CHAR(32) tokens padded with spaces. Normalize that
	// storage padding so persisted tokens and incoming credentials share a ref.
	token = strings.TrimRight(token, " ")
	if token == "" {
		return ""
	}
	digest := sha256.Sum256([]byte(token))
	return fmt.Sprintf("%x", digest)
}

var (
	auditLogHookMu sync.RWMutex
	auditLogHook   func(AuditLog)

	securityFailureWriteMu      sync.Mutex
	securityFailureWriteBuckets = make(map[string]*securityFailureWriteBucket)
)

type securityFailureWriteBucket struct {
	windowStart time.Time
	count       int
}

const (
	securityFailureDBWriteLimit   = 20
	securityFailureDBWriteWindow  = time.Minute
	securityFailureMaxBucketCount = 4096
)

// RegisterAuditLogHook sets a callback invoked for every normalized audit event
// (including when LOG_DB is unavailable or DB write throttling applies).
func RegisterAuditLogHook(hook func(AuditLog)) {
	auditLogHookMu.Lock()
	auditLogHook = hook
	auditLogHookMu.Unlock()
}

func dispatchAuditLogHook(entry AuditLog) {
	auditLogHookMu.RLock()
	hook := auditLogHook
	auditLogHookMu.RUnlock()
	if hook != nil {
		hook(entry)
	}
}

func allowSecurityFailureDBWrite(key string) bool {
	if key == "" {
		return true
	}
	now := time.Now()
	securityFailureWriteMu.Lock()
	defer securityFailureWriteMu.Unlock()
	if len(securityFailureWriteBuckets) >= securityFailureMaxBucketCount {
		for k, b := range securityFailureWriteBuckets {
			if now.Sub(b.windowStart) >= securityFailureDBWriteWindow {
				delete(securityFailureWriteBuckets, k)
			}
		}
		if len(securityFailureWriteBuckets) >= securityFailureMaxBucketCount {
			clear(securityFailureWriteBuckets)
		}
	}
	bucket, ok := securityFailureWriteBuckets[key]
	if !ok || now.Sub(bucket.windowStart) >= securityFailureDBWriteWindow {
		securityFailureWriteBuckets[key] = &securityFailureWriteBucket{windowStart: now, count: 1}
		return true
	}
	if bucket.count >= securityFailureDBWriteLimit {
		return false
	}
	bucket.count++
	return true
}

func normalizeAuditLogEntry(c *gin.Context, entry AuditLog) (context.Context, AuditLog) {
	ctx := context.Background()
	if c != nil && c.Request != nil {
		ctx = c.Request.Context()
		entry.RequestId = c.GetString(common.RequestIdKey)
		entry.Ip = c.ClientIP()
		entry.UserAgent = c.Request.UserAgent()
		entry.Method = c.Request.Method
		entry.Route = c.FullPath()
		if entry.Status == 0 {
			entry.Status = c.Writer.Status()
		}
		if entry.AuthMethod == "" {
			if entry.UserId > 0 {
				entry.AuthMethod = "session"
				if c.GetBool("use_access_token") {
					entry.AuthMethod = "access_token"
				}
			} else {
				entry.AuthMethod = "anonymous"
			}
		}
	}
	if entry.CreatedAt == 0 {
		entry.CreatedAt = common.GetTimestamp()
	}
	if entry.RequestId == "" {
		entry.RequestId = common.NewRequestId()
	}
	if entry.EventId == "" {
		entry.EventId = common.NewRequestId()
	}
	switch entry.ActorRole {
	case common.RoleCommonUser, common.RoleAdminUser, common.RoleRootUser:
	default:
		if entry.UserId > 0 || entry.ActorRole != 0 {
			logger.LogError(ctx, common.LogText("audit actor role unavailable (request_id=%s, actor_role=%d)", entry.RequestId, entry.ActorRole))
		}
		entry.ActorRole = 0 // Unknown/anonymous actors remain visible to root only.
	}
	if entry.Username == "" && entry.UserId > 0 {
		entry.Username, _ = GetUsernameById(entry.UserId, false)
	}
	ua := []rune(entry.UserAgent)
	if len(ua) > 512 {
		entry.UserAgent = string(ua[:512])
	}
	if !ValidAuditSeverity(entry.Severity) {
		entry.Severity = ClassifyAuditSeverity(entry)
	}
	return ctx, entry
}

// RecordAuditLog captures safe request metadata only; raw URLs, query strings,
// credentials and response/request bodies must never enter this table.
func RecordAuditLog(c *gin.Context, entry AuditLog) {
	ctx, normalized := normalizeAuditLogEntry(c, entry)
	dispatchAuditLogHook(normalized)
	writeAuditLogRow(ctx, normalized)
}

// RecordSecurityFailureAuditLog records a security failure event (such as failed
// login, step-up failure, unauthorized probe, or invalid payment signature).
// Every attempt is always forwarded to the real-time security alert hook, while
// database persistence is bounded per throttleKey to prevent log-table flooding.
func RecordSecurityFailureAuditLog(c *gin.Context, entry AuditLog, throttleKey string) {
	ctx, normalized := normalizeAuditLogEntry(c, entry)
	dispatchAuditLogHook(normalized)
	if !allowSecurityFailureDBWrite(throttleKey) {
		return
	}
	writeAuditLogRow(ctx, normalized)
}

func writeAuditLogRow(ctx context.Context, entry AuditLog) {
	if LOG_DB == nil {
		logger.LogError(ctx, common.LogText("audit log write failed (request_id=%s): log database unavailable", entry.RequestId))
		return
	}
	var row any = &entry
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		encoded, err := common.Marshal(entry.Other)
		if err != nil {
			logger.LogError(ctx, common.LogText("audit log write failed (request_id=%s): %v", entry.RequestId, err))
			return
		}
		// The ClickHouse GORM insert callback passes structs to the native
		// driver without resolving their Valuer. Bind this column's JSON
		// encoding while retaining AuditOther in the domain and API models.
		row = &struct {
			AuditLog     `gorm:"embedded"`
			EncodedOther string `gorm:"column:other;type:json"`
		}{AuditLog: entry, EncodedOther: string(encoded)}
	}
	if err := LOG_DB.Table("audit_logs").Create(row).Error; err != nil {
		logger.LogError(ctx, common.LogText("audit log write failed (request_id=%s): %v", entry.RequestId, err))
	}
}

func GetAuditLogs(filter AuditLogFilter, start, limit, viewerRole int) ([]*AuditLog, int64, error) {
	if filter.ForceEmpty {
		return []*AuditLog{}, 0, nil
	}
	query := LOG_DB.Model(&AuditLog{})
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		// Decode native JSON through database/sql as text for AuditOther.Scan.
		// Preserve numeric metadata instead of returning quoted Int64 values.
		query = query.WithContext(clickhouse.Context(query.Statement.Context, clickhouse.WithSettings(clickhouse.Settings{
			"output_format_native_write_json_as_string": 1,
			"output_format_json_quote_64bit_integers":   0,
		})))
	}
	if viewerRole < common.RoleRootUser {
		query = query.Where("actor_role IN ?", []int{common.RoleCommonUser, common.RoleAdminUser})
	}
	if filter.UserId > 0 {
		query = query.Where("user_id = ?", filter.UserId)
	}
	if len(filter.UserIds) > 0 {
		query = query.Where("user_id IN ?", filter.UserIds)
	}
	if filter.Username != "" {
		query = query.Where("username = ?", filter.Username)
	}
	if filter.Category != "" {
		query = query.Where("category = ?", filter.Category)
	}
	if filter.ExcludeCategory != "" {
		query = query.Where("category <> ?", filter.ExcludeCategory)
	}
	if len(filter.Severities) > 0 {
		if slices.Contains(filter.Severities, AuditSeverityInfo) {
			query = query.Where("(severity IN ? OR severity = '')", filter.Severities)
		} else {
			query = query.Where("severity IN ?", filter.Severities)
		}
	}
	if filter.ActorRole != 0 {
		query = query.Where("actor_role = ?", filter.ActorRole)
	}
	if filter.TokenRef != "" {
		query = query.Where("token_ref = ?", filter.TokenRef)
	}
	if filter.ExcludeTokenRef != "" {
		query = query.Where("token_ref <> ?", filter.ExcludeTokenRef)
	}
	if filter.RequestId != "" {
		query = query.Where("request_id = ?", filter.RequestId)
	}
	if filter.StartTimestamp > 0 {
		query = query.Where("created_at >= ?", filter.StartTimestamp)
	}
	if filter.EndTimestamp > 0 {
		query = query.Where("created_at <= ?", filter.EndTimestamp)
	}
	if filter.Success != nil {
		query = query.Where("success = ?", *filter.Success)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	logs := make([]*AuditLog, 0)
	if err := query.Order("created_at DESC").Order("event_id DESC").Offset(start).Limit(limit).Find(&logs).Error; err != nil {
		return nil, 0, err
	}
	visibility := logOtherVisibilityUser
	if !filter.SelfView && viewerRole >= common.RoleRootUser {
		visibility = logOtherVisibilityRoot
	} else if !filter.SelfView && viewerRole >= common.RoleAdminUser {
		visibility = logOtherVisibilityAdmin
	}
	for _, entry := range logs {
		classifiedSeverity, reason := ClassifyAuditSeverityWithReason(*entry)
		if !ValidAuditSeverity(entry.Severity) {
			entry.Severity = classifiedSeverity
		}
		if entry.Severity != AuditSeverityInfo {
			if reason == "" && ResolveAuditAction(*entry) == "channel.create" &&
				entry.Other.Op != nil && AuditParamString(entry.Other.Op.Params["model_mapping"]) != "" {
				reason = "supplier_model_mapping_change"
			}
			entry.SeverityReason = reason
		}
		if visibility != logOtherVisibilityRoot {
			entry.Other.RootInfo = nil
		}
		if visibility == logOtherVisibilityUser {
			entry.Other.AdminInfo = nil
			entry.Other.AuditInfo = nil
		}
	}
	return logs, total, nil
}

// CountUserHighRiskAuditEvents counts the high and critical audit events the
// user performed at or after since, leaving out excludeActions.
func CountUserHighRiskAuditEvents(userId int, since int64, excludeActions []string) (int64, error) {
	if LOG_DB == nil {
		return 0, errors.New("log database unavailable")
	}
	query := LOG_DB.Model(&AuditLog{}).
		Where("user_id = ? AND created_at >= ?", userId, since).
		Where("severity IN ?", []string{AuditSeverityHigh, AuditSeverityCritical})
	if len(excludeActions) > 0 {
		query = query.Where("action NOT IN ?", excludeActions)
	}
	var count int64
	err := query.Count(&count).Error
	return count, err
}

// LatestUserAuditEventAt returns when the user's newest audit event with the
// given action happened at or after since, or 0 when there is none.
func LatestUserAuditEventAt(userId int, action string, since int64) (int64, error) {
	if LOG_DB == nil {
		return 0, errors.New("log database unavailable")
	}
	var createdAt []int64
	err := LOG_DB.Model(&AuditLog{}).
		Where("user_id = ? AND action = ? AND created_at >= ?", userId, action, since).
		Order("created_at DESC").
		Limit(1).
		Pluck("created_at", &createdAt).Error
	if err != nil || len(createdAt) == 0 {
		return 0, err
	}
	return createdAt[0], nil
}

// LatestRecentUserLoginAt returns the newest successful login timestamp for
// (userId, ip, userAgent) at or after since, or 0 when none is recorded.
// Filtering by category='login' first keeps the lookup selective even when
// access-token audit traffic is large.
func LatestRecentUserLoginAt(userId int, ip, userAgent string, since int64) (int64, error) {
	if LOG_DB == nil {
		return 0, errors.New("log database unavailable")
	}
	var createdAt []int64
	err := LOG_DB.Model(&AuditLog{}).
		Where("category = ? AND user_id = ? AND action = ? AND success = ? AND ip = ? AND user_agent = ? AND created_at >= ?",
			AuditCategoryLogin, userId, "login", true, ip, userAgent, since).
		Order("created_at DESC").
		Limit(1).
		Pluck("created_at", &createdAt).Error
	if err != nil || len(createdAt) == 0 {
		return 0, err
	}
	return createdAt[0], nil
}

// CountHighRiskAuditEvents counts the high and critical events since a time.
func CountHighRiskAuditEvents(since int64) (int64, error) {
	if LOG_DB == nil {
		return 0, errors.New("log database unavailable")
	}
	var count int64
	err := LOG_DB.Model(&AuditLog{}).
		Where("severity IN ? AND created_at >= ?", []string{AuditSeverityHigh, AuditSeverityCritical}, since).
		Count(&count).Error
	return count, err
}

// AccessTokenUsedFromNetwork reports whether an audited request in
// [since, before) used the token from an address matching the LIKE pattern.
func AccessTokenUsedFromNetwork(ctx context.Context, tokenRef, ipPattern string, since, before int64) (bool, error) {
	if LOG_DB == nil {
		return false, errors.New("log database unavailable")
	}
	var createdAt []int64
	err := LOG_DB.WithContext(ctx).Model(&AuditLog{}).
		Where("token_ref = ? AND created_at >= ? AND created_at < ? AND ip LIKE ?", tokenRef, since, before, ipPattern).
		Order("created_at DESC").
		Limit(1).
		Pluck("created_at", &createdAt).Error
	return len(createdAt) > 0, err
}

// LoginOrigin is an address and browser a user signed in from.
type LoginOrigin struct {
	Ip          string
	UserAgent   string
	FirstSeenAt int64
}

// ListUserLoginOrigins returns where the user signed in from in [since, before).
func ListUserLoginOrigins(ctx context.Context, userId int, since, before int64) ([]LoginOrigin, error) {
	if LOG_DB == nil {
		return nil, errors.New("log database unavailable")
	}
	var origins []LoginOrigin
	err := LOG_DB.WithContext(ctx).Model(&AuditLog{}).
		Select("ip, user_agent, MIN(created_at) AS first_seen_at").
		Where("category = ? AND user_id = ? AND action = ? AND success = ? AND created_at >= ? AND created_at < ?",
			AuditCategoryLogin, userId, "login", true, since, before).
		Group("ip, user_agent").
		Limit(1000).
		Scan(&origins).Error
	return origins, err
}

// UserAccessTokenStatus describes the legacy users.access_token credential.
//
// Deprecated: 旧版面板访问令牌，仅在升级后的过渡期内使用；删除 users.access_token 列时一并移除。
type UserAccessTokenStatus struct {
	Exists     bool   `json:"exists"`
	TokenHint  string `json:"token_hint"`
	TokenRef   string `json:"token_ref"`
	CreatedAt  *int64 `json:"created_at"`
	LastUsedAt *int64 `json:"last_used_at"`
	LastUsedIp string `json:"last_used_ip"`
}

// GetUserAccessTokenStatus reads last use of the legacy token from the access audit.
//
// Deprecated: 旧版面板访问令牌，仅在升级后的过渡期内使用；删除 users.access_token 列时一并移除。
func GetUserAccessTokenStatus(userId int) (*UserAccessTokenStatus, error) {
	var user User
	if err := DB.Select("id", "role", "access_token", "access_token_created_at").First(&user, userId).Error; err != nil {
		return nil, err
	}
	status := &UserAccessTokenStatus{Exists: user.GetAccessToken() != ""}
	if !status.Exists {
		return status, nil
	}
	status.TokenRef = AccessTokenFingerprint(user.GetAccessToken())
	status.TokenHint = AccessTokenHint(user.GetAccessToken())
	status.CreatedAt = user.AccessTokenCreatedAt
	var latest AuditLog
	query := LOG_DB.Select("created_at", "ip").Where("user_id = ? AND token_ref = ? AND category = ?", userId, status.TokenRef, AuditCategoryAccessToken)
	if user.Role < common.RoleRootUser {
		query = query.Where("actor_role IN ?", []int{common.RoleCommonUser, common.RoleAdminUser})
	}
	err := query.Order("created_at DESC").Order("event_id DESC").Take(&latest).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return status, nil
	}
	if err != nil {
		return nil, err
	}
	status.LastUsedAt = &latest.CreatedAt
	status.LastUsedIp = latest.Ip
	return status, nil
}

// MigrateAuditLogs also supports independently configured ClickHouse log stores.
// No TTL clause or usage-log cleanup integration is intentional.
func MigrateAuditLogs() error {
	if !common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		return LOG_DB.AutoMigrate(&AuditLog{})
	}
	if err := LOG_DB.Exec(`CREATE TABLE IF NOT EXISTS audit_logs (
		id Int64 DEFAULT 0, event_id String, user_id Int64, username String, actor_role Int32,
		created_at Int64, category String, severity String DEFAULT '', action String, token_ref String,
		auth_method String, ip String, user_agent String, method String, route String,
		status Int32, success UInt8, request_id String, content String, other JSON
	) ENGINE = MergeTree()
	PARTITION BY toYYYYMM(toDateTime(created_at))
	ORDER BY (created_at, event_id)`).Error; err != nil {
		return err
	}
	return LOG_DB.Exec(`ALTER TABLE audit_logs ADD COLUMN IF NOT EXISTS severity String DEFAULT ''`).Error
}

func ValidAuditCategory(category string) bool {
	return category == "" || category == AuditCategoryLogin || category == AuditCategorySecurity || category == AuditCategoryOperation || category == AuditCategoryAccessToken
}

func ValidTokenFingerprint(value string) bool {
	if value == "" {
		return true
	}
	if len(value) != 64 {
		return false
	}
	return strings.Trim(value, "0123456789abcdef") == ""
}
