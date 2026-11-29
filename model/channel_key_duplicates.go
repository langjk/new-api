package model

import (
	"crypto/sha256"
	"database/sql"
	"strings"

	"github.com/QuantumNous/new-api/common"
)

// AnnotateChannelKeyDuplicates compares against all saved channels, including
// other owners and disabled channels. It only annotates the caller's visible
// records; neither matching channel identities nor key fingerprints leave here.
// No persisted index or cache is used, so edits and deletes are reflected on the
// next read without a schema migration or stale markers.
func AnnotateChannelKeyDuplicates(channels []*Channel) error {
	if len(channels) == 0 {
		return nil
	}
	rows, err := DB.Model(&Channel{}).Select([]string{"id", "key", "channel_info"}).Rows()
	if err != nil {
		return err
	}
	defer rows.Close()
	firstChannel := make(map[[sha256.Size]byte]int)
	duplicates := make(map[int]bool)
	for rows.Next() {
		var id int
		var key string
		var info sql.NullString
		if err := rows.Scan(&id, &key, &info); err != nil {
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
		for _, candidate := range keys {
			candidate = strings.TrimSpace(candidate)
			if candidate == "" {
				continue
			}
			fingerprint := sha256.Sum256([]byte(candidate))
			otherID, exists := firstChannel[fingerprint]
			if !exists {
				firstChannel[fingerprint] = id
				continue
			}
			if otherID != id {
				duplicates[id] = true
				duplicates[otherID] = true
			}
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, channel := range channels {
		if channel != nil {
			channel.KeyDuplicate = duplicates[channel.Id]
		}
	}
	return nil
}
