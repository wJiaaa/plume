// tool_args.go 提供三协议共享的 tool_use JSON 截断解析与回放、Usage 缓存扣减归一化及多模态图片编码辅助。
package llm

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"plume/internal/infra/locales"
)

const (
	VisionOmittedPlaceholder          = "[image omitted: model does not support vision]"
	ResponsesVisionOmittedPlaceholder = "[图片未发送：当前模型不支持读图]"
)

// ParseToolArguments 规范解析模型流式吐出的工具参数 JSON，并显式返回是否截断或畸形（malformed）。
// 兼容空串/null（视作合法 "{}"）及部分端点双重编码 JSON 字符串（如 "{\"path\":\"a\"}"）；
// 其余非 JSON 对象或被 max_tokens 截断的半成品均返回 ("{}", true)，避免被静默当作空参执行。
func ParseToolArguments(raw string) (json.RawMessage, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "null" {
		return json.RawMessage(`{}`), false
	}
	if isJSONObject([]byte(trimmed)) {
		return json.RawMessage(trimmed), false
	}
	// 兼容双重编码为 JSON 字符串的参数对象。
	if strings.HasPrefix(trimmed, `"`) && json.Valid([]byte(trimmed)) {
		var inner string
		if json.Unmarshal([]byte(trimmed), &inner) == nil {
			innerTrim := strings.TrimSpace(inner)
			if innerTrim == "" || innerTrim == "null" {
				return json.RawMessage(`{}`), false
			}
			if isJSONObject([]byte(innerTrim)) {
				return json.RawMessage(innerTrim), false
			}
		}
	}
	return json.RawMessage(`{}`), true
}

// ReplayToolArguments 在向模型回放历史 tool_use 时返回安全合法的 JSON 对象参数：
// 合法且未畸形时优先复用 RawInput 保持前缀字节一致，畸形或损坏时退回 "{}" 防止后续请求 400。
func ReplayToolArguments(part Content) json.RawMessage {
	if !part.InputMalformed {
		if raw := strings.TrimSpace(part.RawInput); raw != "" && isJSONObject([]byte(raw)) {
			return json.RawMessage(raw)
		}
		if len(part.Input) > 0 && isJSONObject(part.Input) {
			return part.Input
		}
	}
	return json.RawMessage(`{}`)
}

// NormalizeOpenAIUsage 按 OpenAI 协议语义归一化 token 用量：
// OpenAI 的 prompt_tokens / input_tokens 已包含 cached_tokens 与 cache_write_tokens，
// 须扣除缓存命中与缓存写入部分得到真实未缓存输入 token，避免与 CacheRead 重复计费。
func NormalizeOpenAIUsage(promptTokens, completionTokens, cacheRead, cacheWrite int, explicitUncached *int) Usage {
	var uncached int
	if explicitUncached != nil && *explicitUncached >= 0 {
		uncached = *explicitUncached
	} else {
		uncached = promptTokens - cacheRead - cacheWrite
		if uncached < 0 {
			uncached = 0
		}
	}
	u := Usage{
		Input:      uncached,
		Output:     completionTokens,
		CacheRead:  cacheRead,
		CacheWrite: cacheWrite,
	}
	u.Total = u.Input + u.Output + u.CacheRead + u.CacheWrite
	return u
}

func NormalizeAnthropicImageMediaType(mediaType string) (string, bool) {
	mt := strings.ToLower(strings.TrimSpace(mediaType))
	if mt == "" {
		return "image/png", true
	}
	if mt == "image/jpg" {
		mt = "image/jpeg"
	}
	switch mt {
	case "image/jpeg", "image/png", "image/gif", "image/webp":
		return mt, true
	default:
		return "", false
	}
}

func ResolveWireImageBase64(part Content, mediaDir string) (mediaType string, data string, err error) {
	data = part.Data
	if data == "" && part.Path != "" && mediaDir != "" {
		imgPath := filepath.Join(mediaDir, filepath.Base(part.Path))
		info, statErr := os.Stat(imgPath)
		if statErr != nil {
			if errors.Is(statErr, os.ErrNotExist) {
				return "", "", nil
			}
			return "", "", locales.Wrap(locales.LlmReadImageFailed(statErr.Error()), statErr)
		}
		if !info.Mode().IsRegular() || info.Size() > maxWireImageBytes {
			return "", "", nil
		}
		raw, rerr := os.ReadFile(imgPath)
		if rerr != nil {
			if errors.Is(rerr, os.ErrNotExist) {
				return "", "", nil
			}
			return "", "", locales.Wrap(locales.LlmReadImageFailed(rerr.Error()), rerr)
		}
		data = base64.StdEncoding.EncodeToString(raw)
	}
	if data == "" {
		return "", "", nil
	}
	mt := strings.ToLower(strings.TrimSpace(part.MediaType))
	if mt == "" {
		mt = "image/png"
	}
	if mt == "image/jpg" {
		mt = "image/jpeg"
	}
	return mt, data, nil
}

func SupportsImagesFlag(opt *bool) bool {
	return opt == nil || *opt
}
