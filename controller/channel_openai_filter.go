package controller

import (
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

type channelOpenAIQuota struct {
	Tier   int
	Tiers  []int
	HasTPM bool
}

// readChannelOpenAIQuota reads stored probe results only. Tier holds the lowest
// valid tier (1–5) across tested models, Tiers holds all distinct valid tiers
// for channel filtering, and HasTPM indicates at least one positive TPM sample.
func readChannelOpenAIQuota(meta *string) channelOpenAIQuota {
	var quota channelOpenAIQuota
	if meta == nil || strings.TrimSpace(*meta) == "" {
		return quota
	}
	var decoded any
	if common.UnmarshalJsonStr(*meta, &decoded) != nil {
		return quota
	}
	entries, ok := decoded.([]any)
	if !ok {
		entries = []any{decoded}
	}
	for _, value := range entries {
		entry, ok := value.(map[string]any)
		if !ok {
			continue
		}
		if tpm, ok := entry["tpm"].(float64); ok && tpm > 0 {
			quota.HasTPM = true
		}
		tier, _ := entry["tier"].(float64)
		if tier >= 1 && tier <= 5 && tier == float64(int(tier)) {
			t := int(tier)
			if !slices.Contains(quota.Tiers, t) {
				quota.Tiers = append(quota.Tiers, t)
			}
			if quota.Tier == 0 || t < quota.Tier {
				quota.Tier = t
			}
		}
	}
	return quota
}

func channelMatchesOpenAIQuota(channel *model.Channel, tiers []string) bool {
	if len(tiers) == 0 {
		return true
	}
	quota := readChannelOpenAIQuota(channel.OpenAIMeta)
	return slices.ContainsFunc(quota.Tiers, func(tier int) bool {
		return slices.Contains(tiers, strconv.Itoa(tier))
	})
}
