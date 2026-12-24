package model

import (
	_ "embed"
	"errors"
	"maps"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

const DispatchOpenAITiersOption = "DispatchOpenAITierTable"

//go:embed openai_tiers_defaults.json
var defaultOpenAITiers []byte

var ErrOpenAITiersInvalid = errors.New("Invalid OpenAI Tier table: use unique model names and nondecreasing positive TPM thresholds")
var ErrOpenAITiersConflict = errors.New("OpenAI Tier table changed. Reload before saving")

type OpenAITierRow struct {
	Model string  `json:"model"`
	TPM   []int64 `json:"tpm"` // Tier 1–5; zero means no published threshold.
}

type OpenAITierTable struct {
	Revision string          `json:"revision"`
	Rows     []OpenAITierRow `json:"rows"`
}

// ClassifyOpenAITier resolves the OpenAI usage tier (1–5) for a model and TPM
// limit. Repeated thresholds use the lowest matching tier; positive TPM below
// Tier 1 remains Tier 1.
func ClassifyOpenAITier(table OpenAITierTable, modelName string, tpm int64) *int {
	if modelName == "" || tpm <= 0 {
		return nil
	}
	trimmed := strings.TrimSpace(modelName)
	for _, row := range table.Rows {
		if !strings.EqualFold(row.Model, trimmed) {
			continue
		}
		tier := 1
		var reached int64
		for i, limit := range row.TPM {
			if limit > reached && limit <= tpm {
				tier = i + 1
				reached = limit
			}
		}
		return &tier
	}
	return nil
}

// RecordOpenAITestMetadata uses a successful manual channel test's response
// headers without probing again. Only the tested model entry is replaced; other
// models keep their stored data.
func RecordOpenAITestMetadata(channel *Channel, testedModel string, headers map[string]string, testedAt int64) error {
	if channel == nil || channel.Type != constant.ChannelTypeOpenAI || testedModel == "" {
		return nil
	}
	tpm, err := strconv.ParseInt(strings.TrimSpace(headers["x-ratelimit-limit-tokens"]), 10, 64)
	if err != nil || tpm <= 0 {
		return nil // Missing/invalid quota is not evidence that the previous tier changed.
	}
	table, err := GetOpenAITierTable()
	if err != nil {
		return err
	}
	entry := map[string]any{"model": testedModel, "tpm": tpm, "probed_at": testedAt, "status": 200}
	if rpm, err := strconv.ParseInt(strings.TrimSpace(headers["x-ratelimit-limit-requests"]), 10, 64); err == nil && rpm > 0 {
		entry["rpm"] = rpm
	}
	quotaModel := testedModel
	if channel.ModelMapping != nil {
		var mapping map[string]string
		if common.UnmarshalJsonStr(*channel.ModelMapping, &mapping) == nil && mapping[testedModel] != "" {
			quotaModel = mapping[testedModel]
		}
	}
	if tier := ClassifyOpenAITier(table, quotaModel, tpm); tier != nil {
		entry["tier"] = *tier
	}
	for range 5 {
		var current Channel
		if err := DB.Select("id", "type", "openai_meta").First(&current, channel.Id).Error; err != nil {
			return err
		}
		if current.Type != constant.ChannelTypeOpenAI {
			return nil
		}
		entries, err := ParseOpenAIMetaEntries(current.OpenAIMeta)
		if err != nil {
			return err
		}
		merged := make([]map[string]any, 0, len(entries)+1)
		for _, previous := range entries {
			if name, _ := previous["model"].(string); strings.EqualFold(name, testedModel) {
				if timestamp, ok := azureEntryInt64(previous["probed_at"]); ok && timestamp > testedAt {
					return nil // A later manual test has already finished.
				}
				continue
			}
			merged = append(merged, previous)
		}
		merged = append(merged, entry)
		encoded, err := common.Marshal(merged)
		if err != nil {
			return err
		}
		if current.OpenAIMeta != nil && *current.OpenAIMeta == string(encoded) {
			return nil
		}
		query := DB.Model(&Channel{}).Where("id = ? AND type = ?", channel.Id, constant.ChannelTypeOpenAI)
		if current.OpenAIMeta == nil {
			query = query.Where("openai_meta IS NULL")
		} else {
			query = query.Where("openai_meta = ?", *current.OpenAIMeta)
		}
		result := query.Update("openai_meta", string(encoded))
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 1 {
			return nil
		}
	}
	return errors.New("OpenAI metadata changed concurrently; retry the manual test")
}

// ParseOpenAIMetaEntries decodes openai_meta JSON, supporting both the per-model
// array format and single-object format.
func ParseOpenAIMetaEntries(meta *string) ([]map[string]any, error) {
	return ParseAzureMetaEntries(meta)
}

func openAIEntryHasQuota(entry map[string]any) bool {
	tpm, ok := azureEntryInt64(entry["tpm"])
	return ok && tpm > 0
}

func mergeOpenAIProbeEntry(prev map[string]any, hasPrev bool, fresh map[string]any) map[string]any {
	modelName, _ := fresh["model"].(string)
	if hasPrev {
		prevAt, _ := azureEntryInt64(prev["probed_at"])
		freshAt, _ := azureEntryInt64(fresh["probed_at"])
		if prevAt > freshAt {
			return prev
		}
		if !openAIEntryHasQuota(fresh) && openAIEntryHasQuota(prev) {
			kept := maps.Clone(prev)
			kept["model"] = modelName
			kept["probed_at"] = fresh["probed_at"]
			if status, ok := fresh["status"]; ok {
				kept["status"] = status
			} else {
				delete(kept, "status")
			}
			if errMsg, ok := fresh["err"]; ok {
				kept["err"] = errMsg
			} else {
				delete(kept, "err")
			}
			return kept
		}
	}
	return fresh
}

// UpsertOpenAIModelProbeMetadata atomically updates a single model entry in
// openai_meta while preserving all other models' entries and prior valid quota
// details when a probe does not return quota headers.
func UpsertOpenAIModelProbeMetadata(channelID int, fresh map[string]any) (bool, error) {
	if fresh == nil {
		return false, nil
	}
	modelName, _ := fresh["model"].(string)
	targetKey := strings.ToLower(strings.TrimSpace(modelName))
	if targetKey == "" {
		return false, nil
	}
	for range 5 {
		var current Channel
		if err := silentDB().Select("id", "type", "openai_meta").First(&current, channelID).Error; err != nil {
			return false, err
		}
		if current.Type != constant.ChannelTypeOpenAI {
			return false, nil
		}
		existing, _ := ParseOpenAIMetaEntries(current.OpenAIMeta)
		merged := make([]map[string]any, 0, len(existing)+1)
		var prevMatch map[string]any
		hasPrev := false
		for _, prev := range existing {
			name, _ := prev["model"].(string)
			key := strings.ToLower(strings.TrimSpace(name))
			if key == targetKey {
				prevAt, _ := azureEntryInt64(prev["probed_at"])
				if !hasPrev {
					prevMatch = prev
					hasPrev = true
				} else {
					oldAt, _ := azureEntryInt64(prevMatch["probed_at"])
					if prevAt > oldAt {
						prevMatch = prev
					}
				}
				continue
			}
			merged = append(merged, prev)
		}
		merged = append(merged, mergeOpenAIProbeEntry(prevMatch, hasPrev, fresh))
		encoded, err := common.Marshal(merged)
		if err != nil {
			return false, err
		}
		if current.OpenAIMeta != nil && *current.OpenAIMeta == string(encoded) {
			return false, nil
		}
		query := silentDB().Model(&Channel{}).Where("id = ? AND type = ?", channelID, constant.ChannelTypeOpenAI)
		if current.OpenAIMeta == nil {
			query = query.Where("openai_meta IS NULL")
		} else {
			query = query.Where("openai_meta = ?", *current.OpenAIMeta)
		}
		result := query.Update("openai_meta", string(encoded))
		if result.Error != nil {
			return false, result.Error
		}
		if result.RowsAffected == 1 {
			return true, nil
		}
	}
	return false, errors.New("OpenAI metadata changed concurrently; retry probe")
}

// SaveOpenAIProbeMetadata atomically updates openai_meta from a full-model probe
// batch while preserving newer concurrent manual test results and keeping prior
// valid quota details if a refresh probe fails to retrieve usable quota.
func SaveOpenAIProbeMetadata(channelID int, probedEntries []map[string]any) (bool, error) {
	if len(probedEntries) == 0 {
		return false, nil
	}
	for range 5 {
		var current Channel
		if err := silentDB().Select("id", "type", "openai_meta").First(&current, channelID).Error; err != nil {
			return false, err
		}
		if current.Type != constant.ChannelTypeOpenAI {
			return false, nil
		}
		existing, _ := ParseOpenAIMetaEntries(current.OpenAIMeta)
		existingByModel := make(map[string]map[string]any, len(existing))
		for _, prev := range existing {
			name, _ := prev["model"].(string)
			key := strings.ToLower(strings.TrimSpace(name))
			if key == "" {
				continue
			}
			prevAt, _ := azureEntryInt64(prev["probed_at"])
			if old, exists := existingByModel[key]; exists {
				oldAt, _ := azureEntryInt64(old["probed_at"])
				if oldAt > prevAt {
					continue
				}
			}
			existingByModel[key] = prev
		}

		merged := make([]map[string]any, 0, len(probedEntries))
		for _, fresh := range probedEntries {
			if fresh == nil {
				continue
			}
			modelName, _ := fresh["model"].(string)
			key := strings.ToLower(strings.TrimSpace(modelName))
			if key == "" {
				continue
			}
			prev, hasPrev := existingByModel[key]
			merged = append(merged, mergeOpenAIProbeEntry(prev, hasPrev, fresh))
		}
		if len(merged) == 0 {
			return false, nil
		}
		encoded, err := common.Marshal(merged)
		if err != nil {
			return false, err
		}
		if current.OpenAIMeta != nil && *current.OpenAIMeta == string(encoded) {
			return false, nil
		}
		query := silentDB().Model(&Channel{}).Where("id = ? AND type = ?", channelID, constant.ChannelTypeOpenAI)
		if current.OpenAIMeta == nil {
			query = query.Where("openai_meta IS NULL")
		} else {
			query = query.Where("openai_meta = ?", *current.OpenAIMeta)
		}
		result := query.Update("openai_meta", string(encoded))
		if result.Error != nil {
			return false, result.Error
		}
		if result.RowsAffected == 1 {
			return true, nil
		}
	}
	return false, errors.New("OpenAI metadata changed concurrently; retry probe")
}

func GetOpenAITierTable() (OpenAITierTable, error) {
	var option Option
	err := DB.Where(&Option{Key: DispatchOpenAITiersOption}).First(&option).Error
	var table OpenAITierTable
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && option.Value == "") {
		err = common.Unmarshal(defaultOpenAITiers, &table.Rows)
		return table, err
	}
	if err != nil {
		return table, err
	}
	err = common.UnmarshalJsonStr(option.Value, &table)
	return table, err
}

func SaveOpenAITierTable(table OpenAITierTable) (OpenAITierTable, error) {
	if table.Rows == nil || len(table.Rows) > 500 || len(table.Revision) > 36 {
		return table, ErrOpenAITiersInvalid
	}
	seen := map[string]bool{}
	for i := range table.Rows {
		row := &table.Rows[i]
		row.Model = strings.ToLower(strings.TrimSpace(row.Model))
		if row.Model == "" || len(row.Model) > 200 || strings.ContainsAny(row.Model, "\t\r\n ,") || seen[row.Model] || len(row.TPM) != 5 {
			return table, ErrOpenAITiersInvalid
		}
		seen[row.Model] = true
		var previous int64
		for _, limit := range row.TPM {
			if limit < 0 || limit > 1000000000000 || (limit > 0 && limit < previous) {
				return table, ErrOpenAITiersInvalid
			}
			if limit > 0 {
				previous = limit
			}
		}
		if previous == 0 {
			return table, ErrOpenAITiersInvalid
		}
	}
	err := DB.Transaction(func(tx *gorm.DB) error {
		var option Option
		if err := tx.Where(&Option{Key: DispatchOpenAITiersOption}).FirstOrCreate(&option, Option{Key: DispatchOpenAITiersOption}).Error; err != nil {
			return err
		}
		var current OpenAITierTable
		if option.Value != "" {
			if err := common.UnmarshalJsonStr(option.Value, &current); err != nil {
				return err
			}
		}
		if current.Revision != table.Revision {
			return ErrOpenAITiersConflict
		}
		table.Revision = uuid.NewString()
		encoded, err := common.Marshal(table)
		if err != nil {
			return err
		}
		result := tx.Model(&Option{}).Where(&Option{Key: DispatchOpenAITiersOption}).Where("value = ?", option.Value).Update("value", string(encoded))
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrOpenAITiersConflict
		}
		return nil
	})
	return table, err
}
