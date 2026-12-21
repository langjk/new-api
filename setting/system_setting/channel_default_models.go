package system_setting

import (
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/setting/config"
)

const (
	ChannelDefaultModelsOptionPrefix = "channel_default_models."
	ChannelDefaultModelsKey          = "channel_default_models.models"

	MaxChannelDefaultModelsPerType = 500
	MaxChannelDefaultModelNameLen  = 200

	DefaultAnthropicChannelModels = "claude-opus-4-8,claude-opus-4-7,claude-opus-4-6,claude-sonnet-5,claude-fable-5,claude-opus-5,claude-fable-5-1,claude-opus-5-5,claude-fable-5-2"
	DefaultOpenAIChannelModels    = "gpt-5.1,gpt-5.2,gpt-5.2-pro,gpt-5.3-codex,gpt-5.4,gpt-5.4-pro,gpt-5.5,gpt-5.5-pro,gpt-4o,gpt-5.4-mini,gpt-5-mini-2025-08-07,gpt-4o-transcribe-2025-03-20,gpt-4.1-2025-04-14,gpt-5.5-pro-2026-04-23,gpt-4-0613,gpt-4,gpt-3.5-turbo,gpt-realtime-whisper,gpt-realtime-translate,gpt-realtime-2,davinci-002,babbage-002,gpt-3.5-turbo-instruct,gpt-3.5-turbo-instruct-0914,gpt-3.5-turbo-1106,tts-1-hd,tts-1-1106,tts-1-hd-1106,text-embedding-3-small,text-embedding-3-large,gpt-3.5-turbo-0125,gpt-4-turbo,gpt-4o-mini-2024-07-18,gpt-4o-mini,gpt-4o-2024-08-06,o1-2024-12-17,o1,o3-mini,gpt-4o-2024-11-20,gpt-4o-mini-search-preview-2025-03-11,gpt-4o-mini-search-preview,gpt-4o-transcribe,gpt-4o-mini-transcribe,o1-pro-2025-03-19,o1-pro,gpt-4o-mini-tts,o3-2025-04-16,o4-mini-2025-04-16,o3,o4-mini,gpt-4.1,gpt-4.1-mini-2025-04-14,gpt-4.1-mini,gpt-4.1-nano-2025-04-14,gpt-4.1-nano,gpt-image-1,gpt-4o-transcribe-diarize,gpt-5-chat-latest,gpt-5-2025-08-07,gpt-5-mini,gpt-5-nano-2025-08-07,gpt-5-nano,gpt-audio-2025-08-28,gpt-realtime,gpt-realtime-2025-08-28,gpt-audio,gpt-5-codex,gpt-image-1-mini,gpt-5-pro-2025-10-06,gpt-5-pro,gpt-audio-mini,gpt-audio-mini-2025-10-06,gpt-5-search-api,gpt-realtime-mini,gpt-realtime-mini-2025-10-06,gpt-5-search-api-2025-10-14,gpt-5.1-chat-latest,gpt-5.1-2025-11-13,gpt-5.1-codex,gpt-5.1-codex-mini,gpt-5.1-codex-max,gpt-image-1.5,gpt-5.2-2025-12-11,gpt-5.2-pro-2025-12-11,gpt-5.2-chat-latest,gpt-4o-mini-transcribe-2025-12-15,gpt-4o-mini-transcribe-2025-03-20,gpt-4o-mini-tts-2025-03-20,gpt-4o-mini-tts-2025-12-15,gpt-realtime-mini-2025-12-15,gpt-audio-mini-2025-12-15,chatgpt-image-latest,gpt-5.2-codex,gpt-realtime-1.5,gpt-audio-1.5,gpt-4o-search-preview,gpt-4o-search-preview-2025-03-11,gpt-5.3-chat-latest,gpt-5.4-2026-03-05,gpt-5.4-pro-2026-03-05,gpt-5.4-nano-2026-03-17,gpt-5.4-nano,gpt-5.4-mini-2026-03-17,gpt-image-2,gpt-image-2-2026-04-21,gpt-5.5-2026-04-23,gpt-3.5-turbo-16k,tts-1,whisper-1,text-embedding-ada-002,chat-latest,omni-moderation-latest,omni-moderation-2024-09-26,sora-2,sora-2-pro,gpt-5.6-luna,gpt-5.6-sol,gpt-5.6-terra,gpt-6-astra,gpt-image-2.5-sunburst,gpt-image-2.5-flare,gpt-6-luna,gpt-6-sol,gpt-6.1-sol,gpt-6.1-terra,gpt-image-2.6-sunburst,gpt-image-2.6-flare,gpt-4-turbo-2024-04-09,gpt-4o-2024-05-13"
)

type ChannelDefaultModelsSetting struct {
	Models map[string][]string `json:"models"`
}

func DefaultChannelDefaultModels() ChannelDefaultModelsSetting {
	return ChannelDefaultModelsSetting{
		Models: map[string][]string{
			strconv.Itoa(constant.ChannelTypeOpenAI):    strings.Split(DefaultOpenAIChannelModels, ","),
			strconv.Itoa(constant.ChannelTypeAnthropic): strings.Split(DefaultAnthropicChannelModels, ","),
		},
	}
}

var channelDefaultModelsSetting = DefaultChannelDefaultModels()

func init() {
	config.GlobalConfig.Register("channel_default_models", &channelDefaultModelsSetting)
}

func cloneChannelDefaultModelsSetting(src ChannelDefaultModelsSetting) ChannelDefaultModelsSetting {
	cloned := make(map[string][]string, len(src.Models))
	for k, models := range src.Models {
		cloned[k] = slices.Clone(models)
	}
	return ChannelDefaultModelsSetting{Models: cloned}
}

func GetChannelDefaultModelsSetting() ChannelDefaultModelsSetting {
	common.OptionMapRWMutex.RLock()
	cfg := cloneChannelDefaultModelsSetting(channelDefaultModelsSetting)
	common.OptionMapRWMutex.RUnlock()
	return cfg
}

// SetChannelDefaultModelsSetting replaces the in-memory default channel models (used in tests).
func SetChannelDefaultModelsSetting(cfg ChannelDefaultModelsSetting) {
	common.OptionMapRWMutex.Lock()
	channelDefaultModelsSetting = cloneChannelDefaultModelsSetting(cfg)
	common.OptionMapRWMutex.Unlock()
}

// GetChannelDefaultModelsMap returns each channel type's normalized comma-separated default model list.
func GetChannelDefaultModelsMap() map[int]string {
	cfg := GetChannelDefaultModelsSetting()
	result := make(map[int]string, len(cfg.Models))
	for rawKey, rawModels := range cfg.Models {
		channelType, err := strconv.Atoi(strings.TrimSpace(rawKey))
		if err != nil || channelType <= 0 || channelType >= constant.ChannelTypeDummy {
			continue
		}
		if _, known := constant.ChannelTypeNames[channelType]; !known {
			continue
		}
		normalized := make([]string, 0, len(rawModels))
		seen := make(map[string]struct{}, len(rawModels))
		for _, raw := range rawModels {
			name := strings.TrimSpace(raw)
			if name == "" {
				continue
			}
			if _, exists := seen[name]; exists {
				continue
			}
			seen[name] = struct{}{}
			normalized = append(normalized, name)
		}
		if len(normalized) > 0 {
			result[channelType] = strings.Join(normalized, ",")
		}
	}
	return result
}

func GetChannelDefaultModels(channelType int) string {
	return GetChannelDefaultModelsMap()[channelType]
}

func ValidateChannelDefaultModelsOption(key, value string) error {
	if key != ChannelDefaultModelsKey {
		return nil
	}
	var parsed map[string][]string
	if err := common.UnmarshalJsonStr(value, &parsed); err != nil {
		return common.NewMessage("Invalid channel default models JSON: {{error}}", map[string]any{"error": err.Error()})
	}
	if parsed == nil {
		return common.NewMessage("Channel default models must be a JSON object")
	}
	for rawKey, models := range parsed {
		channelType, err := strconv.Atoi(rawKey)
		if err != nil || strconv.Itoa(channelType) != rawKey || channelType <= 0 || channelType >= constant.ChannelTypeDummy {
			return common.NewMessage("Invalid channel type {{type}} in channel default models", map[string]any{"type": rawKey})
		}
		if _, known := constant.ChannelTypeNames[channelType]; !known {
			return common.NewMessage("Unknown channel type {{type}} in channel default models", map[string]any{"type": rawKey})
		}
		seen := make(map[string]struct{}, len(models))
		for _, raw := range models {
			name := strings.TrimSpace(raw)
			if name == "" {
				continue
			}
			if len(name) > MaxChannelDefaultModelNameLen || strings.ContainsAny(name, " \t\r\n,") {
				return common.NewMessage("Invalid model name: {{model}}", map[string]any{"model": name})
			}
			seen[name] = struct{}{}
		}
		if len(seen) > MaxChannelDefaultModelsPerType {
			return common.NewMessage("Channel type {{type}} exceeds the maximum of {{max}} default models", map[string]any{
				"type": channelType,
				"max":  MaxChannelDefaultModelsPerType,
			})
		}
	}
	return nil
}
