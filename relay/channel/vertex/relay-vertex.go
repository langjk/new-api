package vertex

import (
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
)

// ValidateRegion enforces strict GCP Vertex AI location identifiers so
// channel.Other cannot inject hostnames, ports, paths, queries, or fragments
// into the upstream URL built by BuildAPIBaseURL.
func ValidateRegion(region string) error {
	trimmed := strings.TrimSpace(region)
	if trimmed == "" || len(trimmed) > 64 || strings.HasPrefix(trimmed, "-") || strings.HasSuffix(trimmed, "-") {
		return fmt.Errorf("invalid Vertex AI region")
	}
	for i := range len(trimmed) {
		ch := trimmed[i]
		if (ch < 'a' || ch > 'z') && (ch < '0' || ch > '9') && ch != '-' {
			return fmt.Errorf("invalid Vertex AI region")
		}
	}
	return nil
}

func GetModelRegion(other string, localModelName string) string {
	// if other is json string
	if common.IsJsonObject(other) {
		m, err := common.StrToMap(other)
		if err != nil {
			return other // return original if parsing fails
		}
		if raw, ok := m[localModelName]; ok && raw != nil {
			if region, ok := raw.(string); ok {
				return region
			}
			return ""
		}
		if raw, ok := m["default"]; ok && raw != nil {
			if region, ok := raw.(string); ok {
				return region
			}
			return ""
		}
		return "global"
	}
	return other
}
