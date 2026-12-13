package controller

import (
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

type channelDispatchEntry struct {
	Downstream string `json:"ds"`
	Group      string `json:"g"`
	Status     string `json:"st"`
	Old        int    `json:"old"`
}

func parseChannelDispatchEntries(raw string) []channelDispatchEntry {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !strings.HasPrefix(trimmed, "[") {
		return nil
	}
	var decoded []channelDispatchEntry
	if common.UnmarshalJsonStr(trimmed, &decoded) != nil {
		return nil
	}
	entries := make([]channelDispatchEntry, 0, len(decoded))
	for _, entry := range decoded {
		entry.Downstream = strings.TrimSpace(entry.Downstream)
		if entry.Downstream == "" || entry.Downstream == "-" {
			continue
		}
		entry.Group = strings.TrimSpace(entry.Group)
		entry.Status = strings.ToLower(strings.TrimSpace(entry.Status))
		entries = append(entries, entry)
	}
	return entries
}

func channelDispatchDownstreams(channels []*model.Channel) []string {
	downstreams := make([]string, 0)
	for _, channel := range channels {
		if channel == nil {
			continue
		}
		for _, entry := range parseChannelDispatchEntries(channel.DispatchInfo) {
			downstreams = append(downstreams, entry.Downstream)
		}
	}
	slices.Sort(downstreams)
	return slices.Compact(downstreams)
}

// Accept comma-separated selections and repeated query parameters while
// preserving downstream name casing.
func parseChannelDispatchDownstreamSelections(values []string) []string {
	var selections []string
	for _, value := range values {
		for item := range strings.SplitSeq(value, ",") {
			item = strings.TrimSpace(item)
			if item != "" && item != "-" && !slices.Contains(selections, item) {
				selections = append(selections, item)
			}
		}
	}
	return selections
}

func parseChannelDispatchStatusSelections(values []string) ([]string, bool) {
	var selections []string
	for _, value := range values {
		for item := range strings.SplitSeq(value, ",") {
			item = strings.ToLower(strings.TrimSpace(item))
			if item == "" {
				continue
			}
			switch item {
			case "enabled", "disabled", "pending", "paused", "failed", "blocked":
			default:
				return nil, false
			}
			if !slices.Contains(selections, item) {
				selections = append(selections, item)
			}
		}
	}
	return selections, true
}

func normalizeDispatchEntryFilterStatus(rawStatus string) string {
	switch strings.ToLower(strings.TrimSpace(rawStatus)) {
	case "ok":
		return "enabled"
	case "dead":
		return "disabled"
	case "pending", "paused", "failed", "blocked":
		return strings.ToLower(strings.TrimSpace(rawStatus))
	default:
		return ""
	}
}

func channelMatchesDispatchFilter(channel *model.Channel, downstreams, statuses []string) bool {
	if len(downstreams) == 0 && len(statuses) == 0 {
		return true
	}
	if channel == nil {
		return false
	}
	entries := parseChannelDispatchEntries(channel.DispatchInfo)
	if len(entries) == 0 {
		return false
	}

	hasCurrent := make(map[[2]string]bool, len(entries))
	for _, entry := range entries {
		if entry.Old == 0 {
			hasCurrent[[2]string{entry.Downstream, entry.Group}] = true
		}
	}

	for _, entry := range entries {
		// Superseded historical legs stay in dispatch_info for auditability,
		// so ignore them once a current leg exists for the same (site, group).
		if entry.Old != 0 && hasCurrent[[2]string{entry.Downstream, entry.Group}] {
			continue
		}
		if len(downstreams) > 0 && !slices.Contains(downstreams, entry.Downstream) {
			continue
		}
		if len(statuses) > 0 {
			normalized := normalizeDispatchEntryFilterStatus(entry.Status)
			if normalized == "" || !slices.Contains(statuses, normalized) {
				continue
			}
		}
		return true
	}
	return false
}
