package model

import (
	"crypto/sha256"
	"database/sql"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
)

// AnnotateChannelKeyDuplicates marks channels that share any key with another
// saved channel of the same type (including other owners and disabled channels)
// and lists the matching channel IDs together with each matching channel's
// creator username.
// Duplicate annotations are restricted to root callers; non-root callers always
// receive cleared values without scanning the table.
// Key fingerprints never leave this function.
// No persisted index or cache is used, so edits and deletes are reflected on the
// next read without a schema migration or stale markers.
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
	rows, err := DB.Model(&Channel{}).Select([]string{"id", "type", "key", "channel_info", "creator_id"}).Rows()
	if err != nil {
		return err
	}
	defer rows.Close()
	type keyFingerprint struct {
		channelType int
		sum         [sha256.Size]byte
	}
	type match struct {
		id, owner int
	}
	matches := make(map[keyFingerprint][]match)
	wanted := make(map[int]bool, len(channels))
	fingerprints := make(map[int][]keyFingerprint, len(channels))
	for _, channel := range channels {
		if channel != nil {
			wanted[channel.Id] = true
		}
	}
	for rows.Next() {
		var id int
		var channelType sql.NullInt64
		var key string
		var info sql.NullString
		var owner sql.NullInt64
		if err := rows.Scan(&id, &channelType, &key, &info, &owner); err != nil {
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
		seen := make(map[keyFingerprint]bool, len(keys))
		for _, candidate := range keys {
			candidate = strings.TrimSpace(candidate)
			if candidate == "" {
				continue
			}
			fingerprint := keyFingerprint{
				channelType: int(channelType.Int64),
				sum:         sha256.Sum256([]byte(candidate)),
			}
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

	matchedByChannel := make([]map[int]int, len(channels))
	creatorIDs := make([]int, 0)
	seenCreators := make(map[int]bool)
	for i, channel := range channels {
		if channel == nil {
			continue
		}
		matchedOwners := make(map[int]int)
		for _, fingerprint := range fingerprints[channel.Id] {
			for _, other := range matches[fingerprint] {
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
