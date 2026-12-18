package model

import (
	"crypto/sha256"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"golang.org/x/sync/singleflight"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type channelKeyFingerprint struct {
	channelType int
	sum         [sha256.Size]byte
}

type channelKeyMatch struct {
	id    int
	owner int
}

type channelKeyDupSnapshot struct {
	db           *gorm.DB
	gen          uint64
	builtAt      time.Time
	matches      map[channelKeyFingerprint][]channelKeyMatch
	fingerprints map[int][]channelKeyFingerprint
}

const channelKeyDupCacheTTL = 30 * time.Second

var (
	channelKeyDupMu         sync.RWMutex
	channelKeyDupCached     *channelKeyDupSnapshot
	channelKeyDupGen        atomic.Uint64
	channelKeyDupGroup      singleflight.Group
	channelKeyDupRegistered sync.Map // *gorm.DB -> struct{}
)

// InvalidateChannelKeyDuplicatesCache drops the cached channel key fingerprint
// index so the next root duplicate check reflects recent channel mutations.
func InvalidateChannelKeyDuplicatesCache() {
	channelKeyDupGen.Add(1)
	channelKeyDupMu.Lock()
	channelKeyDupCached = nil
	channelKeyDupMu.Unlock()
}

func registerChannelKeyDupCallbacks(db *gorm.DB) {
	if db == nil {
		return
	}
	if _, loaded := channelKeyDupRegistered.LoadOrStore(db, struct{}{}); loaded {
		return
	}
	invalidateIfChannels := func(tx *gorm.DB) {
		if isChannelsMutation(tx) {
			InvalidateChannelKeyDuplicatesCache()
		}
	}
	invalidateIfKeyFields := func(tx *gorm.DB) {
		if isChannelsMutation(tx) && channelUpdateAffectsKeyDuplicates(tx) {
			InvalidateChannelKeyDuplicatesCache()
		}
	}
	_ = db.Callback().Create().After("gorm:create").Register("channel_key_dup:create", invalidateIfChannels)
	_ = db.Callback().Delete().After("gorm:delete").Register("channel_key_dup:delete", invalidateIfChannels)
	_ = db.Callback().Update().After("gorm:update").Register("channel_key_dup:update", invalidateIfKeyFields)
}

func isChannelsMutation(tx *gorm.DB) bool {
	if tx == nil || tx.Statement == nil {
		return false
	}
	if tx.Statement.Table == "channels" {
		return true
	}
	return tx.Statement.Schema != nil && tx.Statement.Schema.Table == "channels"
}

func isKeyDuplicateColumn(name string) bool {
	switch strings.ToLower(strings.Trim(name, "`\" ")) {
	case "key", "type", "channel_info", "creator_id":
		return true
	default:
		return false
	}
}

func channelUpdateAffectsKeyDuplicates(tx *gorm.DB) bool {
	if m, ok := tx.Statement.Dest.(map[string]any); ok && len(m) > 0 {
		for k := range m {
			if isKeyDuplicateColumn(k) {
				return true
			}
		}
		return false
	}
	if setClause, ok := tx.Statement.Clauses["SET"]; ok {
		if assignments, ok := setClause.Expression.(clause.Set); ok && len(assignments) > 0 {
			for _, assignment := range assignments {
				if isKeyDuplicateColumn(assignment.Column.Name) {
					return true
				}
			}
			return false
		}
	}
	return true
}

func loadChannelKeyDupSnapshot(db *gorm.DB) (*channelKeyDupSnapshot, error) {
	registerChannelKeyDupCallbacks(db)

	now := time.Now()
	gen := channelKeyDupGen.Load()
	channelKeyDupMu.RLock()
	cached := channelKeyDupCached
	channelKeyDupMu.RUnlock()
	if cached != nil && cached.db == db && cached.gen == gen && now.Sub(cached.builtAt) < channelKeyDupCacheTTL {
		return cached, nil
	}

	sfKey := fmt.Sprintf("%p:%d", db, gen)
	val, err, _ := channelKeyDupGroup.Do(sfKey, func() (any, error) {
		genBefore := channelKeyDupGen.Load()
		snapshot, err := buildChannelKeyDupSnapshot(db, genBefore)
		if err != nil {
			return nil, err
		}
		if channelKeyDupGen.Load() == genBefore {
			channelKeyDupMu.Lock()
			if channelKeyDupGen.Load() == genBefore {
				channelKeyDupCached = snapshot
			}
			channelKeyDupMu.Unlock()
		}
		return snapshot, nil
	})
	if err != nil {
		return nil, err
	}
	return val.(*channelKeyDupSnapshot), nil
}

func buildChannelKeyDupSnapshot(db *gorm.DB, gen uint64) (*channelKeyDupSnapshot, error) {
	rows, err := db.Model(&Channel{}).Select([]string{"id", "type", "key", "channel_info", "creator_id"}).Rows()
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	matches := make(map[channelKeyFingerprint][]channelKeyMatch)
	fingerprints := make(map[int][]channelKeyFingerprint)
	for rows.Next() {
		var id int
		var channelType sql.NullInt64
		var key string
		var info sql.NullString
		var owner sql.NullInt64
		if err := rows.Scan(&id, &channelType, &key, &info, &owner); err != nil {
			return nil, err
		}
		var keyInfo struct {
			IsMultiKey bool `json:"is_multi_key"`
		}
		if info.Valid && strings.TrimSpace(info.String) != "" {
			if err := common.UnmarshalJsonStr(info.String, &keyInfo); err != nil {
				return nil, err
			}
		}
		keys := []string{key}
		if keyInfo.IsMultiKey {
			channel := Channel{Key: key}
			keys = channel.GetKeys()
		}
		seen := make(map[channelKeyFingerprint]bool, len(keys))
		for _, candidate := range keys {
			candidate = strings.TrimSpace(candidate)
			if candidate == "" {
				continue
			}
			fingerprint := channelKeyFingerprint{
				channelType: int(channelType.Int64),
				sum:         sha256.Sum256([]byte(candidate)),
			}
			if seen[fingerprint] {
				continue
			}
			seen[fingerprint] = true
			matches[fingerprint] = append(matches[fingerprint], channelKeyMatch{id: id, owner: int(owner.Int64)})
			fingerprints[id] = append(fingerprints[id], fingerprint)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return &channelKeyDupSnapshot{
		db:           db,
		gen:          gen,
		builtAt:      time.Now(),
		matches:      matches,
		fingerprints: fingerprints,
	}, nil
}

// AnnotateChannelKeyDuplicates marks channels that share any key with another
// saved channel of the same type (including other owners and disabled channels)
// and lists the matching channel IDs together with each matching channel's
// creator username.
// Duplicate annotations are restricted to root callers; non-root callers always
// receive cleared values without scanning the table.
// Key fingerprints never leave this function.
// An in-memory fingerprint index is invalidated immediately on channel creates,
// deletes, and updates touching key/type/channel_info/creator_id, with a short
// TTL fallback for out-of-band database changes.
func AnnotateChannelKeyDuplicates(channels []*Channel, isRoot bool) error {
	for _, channel := range channels {
		if channel != nil {
			channel.KeyDuplicate = false
			channel.KeyDuplicateIDs = []int{}
			channel.KeyDuplicates = []ChannelKeyDuplicateRef{}
		}
	}
	if !isRoot || len(channels) == 0 {
		return nil
	}
	snapshot, err := loadChannelKeyDupSnapshot(DB)
	if err != nil {
		return err
	}

	matchedByChannel := make([]map[int]int, len(channels))
	creatorIDs := make([]int, 0)
	seenCreators := make(map[int]bool)
	for i, channel := range channels {
		if channel == nil {
			continue
		}
		matchedOwners := make(map[int]int)
		for _, fingerprint := range snapshot.fingerprints[channel.Id] {
			for _, other := range snapshot.matches[fingerprint] {
				if other.id == channel.Id {
					continue
				}
				channel.KeyDuplicate = true
				matchedOwners[other.id] = other.owner
				if other.owner > 0 && !seenCreators[other.owner] {
					seenCreators[other.owner] = true
					creatorIDs = append(creatorIDs, other.owner)
				}
			}
		}
		matchedByChannel[i] = matchedOwners
	}

	if len(creatorIDs) == 0 {
		for i, channel := range channels {
			if channel == nil || len(matchedByChannel[i]) == 0 {
				continue
			}
			for id := range matchedByChannel[i] {
				channel.KeyDuplicateIDs = append(channel.KeyDuplicateIDs, id)
			}
			slices.Sort(channel.KeyDuplicateIDs)
			channel.KeyDuplicates = make([]ChannelKeyDuplicateRef, 0, len(channel.KeyDuplicateIDs))
			for _, id := range channel.KeyDuplicateIDs {
				channel.KeyDuplicates = append(channel.KeyDuplicates, ChannelKeyDuplicateRef{Id: id})
			}
		}
		return nil
	}

	creatorOwners, err := ResolveUserParents(creatorIDs)
	if err != nil {
		return err
	}

	for i, channel := range channels {
		if channel == nil || len(matchedByChannel[i]) == 0 {
			continue
		}
		matchedOwners := matchedByChannel[i]
		for id := range matchedOwners {
			channel.KeyDuplicateIDs = append(channel.KeyDuplicateIDs, id)
		}
		slices.Sort(channel.KeyDuplicateIDs)
		channel.KeyDuplicates = make([]ChannelKeyDuplicateRef, 0, len(channel.KeyDuplicateIDs))
		for _, id := range channel.KeyDuplicateIDs {
			owner := creatorOwners[matchedOwners[id]]
			channel.KeyDuplicates = append(channel.KeyDuplicates, ChannelKeyDuplicateRef{
				Id:                    id,
				CreatorUsername:       owner.Username,
				CreatorParentUsername: owner.ParentUsername,
			})
		}
	}
	return nil
}
