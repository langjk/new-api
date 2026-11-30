package model

import (
	"crypto/sha256"
	"database/sql"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
)

// AnnotateChannelKeyDuplicates compares against all saved channels, including
// other owners and disabled channels. It only annotates the caller's visible
// records. Matching IDs obey the same owner boundary as channel reads; key
// fingerprints never leave this function.
// No persisted index or cache is used, so edits and deletes are reflected on the
// next read without a schema migration or stale markers.
func AnnotateChannelKeyDuplicates(channels []*Channel, callerID int, isRoot bool) error {
	if len(channels) == 0 {
		return nil
	}
	rows, err := DB.Model(&Channel{}).Select([]string{"id", "key", "channel_info", "creator_id"}).Rows()
	if err != nil {
		return err
	}
	defer rows.Close()
	type match struct {
		id, owner int
	}
	matches := make(map[[sha256.Size]byte][]match)
	wanted := make(map[int]bool, len(channels))
	fingerprints := make(map[int][][sha256.Size]byte, len(channels))
	for _, channel := range channels {
		if channel != nil {
			wanted[channel.Id] = true
		}
	}
	for rows.Next() {
		var id int
		var key string
		var info sql.NullString
		var owner sql.NullInt64
		if err := rows.Scan(&id, &key, &info, &owner); err != nil {
			return err
		}
		var keyInfo struct {
			IsMultiKey bool `json:"is_multi_key"`
		}
		if info.Valid && strings.TrimSpace(info.String) != "" {
			if err := common.UnmarshalJsonStr(info.String, &keyInfo); err != nil {
				return err
			}
		}
		keys := []string{key}
		if keyInfo.IsMultiKey {
			channel := Channel{Key: key}
			keys = channel.GetKeys()
		}
		seen := make(map[[sha256.Size]byte]bool, len(keys))
		for _, candidate := range keys {
			candidate = strings.TrimSpace(candidate)
			if candidate == "" {
				continue
			}
			fingerprint := sha256.Sum256([]byte(candidate))
			if seen[fingerprint] {
				continue
			}
			seen[fingerprint] = true
			matches[fingerprint] = append(matches[fingerprint], match{id: id, owner: int(owner.Int64)})
			if wanted[id] {
				fingerprints[id] = append(fingerprints[id], fingerprint)
			}
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, channel := range channels {
		if channel != nil {
			channel.KeyDuplicate = false
			channel.KeyDuplicateIDs = []int{}
			ids := make(map[int]bool)
			for _, fingerprint := range fingerprints[channel.Id] {
				for _, other := range matches[fingerprint] {
					if other.id == channel.Id {
						continue
					}
					channel.KeyDuplicate = true
					if isRoot || (callerID > 0 && other.owner == callerID) {
						ids[other.id] = true
					}
				}
			}
			for id := range ids {
				channel.KeyDuplicateIDs = append(channel.KeyDuplicateIDs, id)
			}
			slices.Sort(channel.KeyDuplicateIDs)
		}
	}
	return nil
}
