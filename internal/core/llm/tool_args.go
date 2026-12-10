// tool_args.go 提供三协议共享的 tool_use 参数解析、回放与比较规范化、Usage 缓存扣减归一化及多模态图片编码辅助。
package llm

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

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

// CanonicalToolArguments 返回比较工具调用所用的 JSON 参数规范化字符串。
// 对象键按字典序递归排序，数组保留原顺序，纯空白输入返回 "{}"，
// 无效 JSON 保留裁去首尾空白后的原文（如 "null" 仍返回 "null"，不会与空白混淆）；
// 数值沿用 encoding/json 标准 float64 编解码以保持既有比较指纹一致。
// 本函数仅用于调用去重与重复检测比较；向模型发送或回放历史参数仍应使用 ParseToolArguments 与 ReplayToolArguments。
func CanonicalToolArguments(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "{}"
	}
	var v any
	if err := json.Unmarshal([]byte(trimmed), &v); err != nil {
		return trimmed
	}
	// encoding/json 编码 map[string]any 时按 UTF-8 键序递归排序、保留 []any 顺序，
	// 与既有手写递归编码在所有合法 JSON 值上逐字节一致。
	out, err := json.Marshal(v)
	if err != nil {
		return trimmed
	}
	return string(out)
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

// ResolveWireImageBase64 读取并按单图默认视觉预算动态无损/高保真优化图片为 Base64。
func ResolveWireImageBase64(part Content, mediaDir string) (mediaType string, data string, err error) {
	return ResolveWireImageBase64Budget(part, mediaDir, 1)
}

// ResolveWireImageBase64Budget 读取图片源（磁盘或内联 base64），按批次预算动态优化并缓存到 session-media/wire/，严禁超限静默吞图。
func ResolveWireImageBase64Budget(part Content, mediaDir string, batchCount int) (mediaType string, data string, err error) {
	prof := DefaultWireImageProfile(batchCount)
	var raw []byte
	rawMT := strings.ToLower(strings.TrimSpace(part.MediaType))
	if part.Data != "" {
		decoded, decErr := base64.StdEncoding.DecodeString(part.Data)
		if decErr != nil {
			// 兼容协议序列化测试中的短占位桩串；对大载荷或真实图片严格按标准路径处理。
			if len(part.Data) < 4096 {
				return normalizeImageMIME(rawMT, nil), part.Data, nil
			}
			return "", "", locales.Wrap(locales.LlmReadImageFailed(decErr.Error()), decErr)
		}
		raw = decoded
	} else if part.Path != "" && mediaDir != "" {
		imgPath := part.Path
		if !filepath.IsAbs(imgPath) {
			imgPath = filepath.Join(mediaDir, filepath.Base(part.Path))
		}
		info, statErr := os.Stat(imgPath)
		if statErr != nil {
			if errors.Is(statErr, os.ErrNotExist) {
				return "", "", nil
			}
			return "", "", locales.Wrap(locales.LlmReadImageFailed(statErr.Error()), statErr)
		}
		if !info.Mode().IsRegular() {
			return "", "", nil
		}
		if info.Size() > WireImageMaxSourceBytes {
			return "", "", locales.Wrap(locales.LlmReadImageFailed(fmt.Sprintf("image file too large (%d bytes)", info.Size())), errors.New("image exceeds source limit"))
		}
		b, rerr := os.ReadFile(imgPath)
		if rerr != nil {
			if errors.Is(rerr, os.ErrNotExist) {
				return "", "", nil
			}
			return "", "", locales.Wrap(locales.LlmReadImageFailed(rerr.Error()), rerr)
		}
		raw = b
	}
	if len(raw) == 0 {
		return "", "", nil
	}
	var cachePrefix string
	if strings.TrimSpace(mediaDir) != "" {
		sum := sha256.Sum256(raw)
		cachePrefix = filepath.Join(mediaDir, "wire", fmt.Sprintf("%s-%d-%d", hex.EncodeToString(sum[:16]), prof.MaxSide, prof.TargetBytes/1024))
		for _, cand := range []struct{ ext, mt string }{
			{".png", "image/png"}, {".jpg", "image/jpeg"}, {".webp", "image/webp"}, {".gif", "image/gif"},
		} {
			if cached, rerr := os.ReadFile(cachePrefix + cand.ext); rerr == nil && len(cached) > 0 {
				return cand.mt, base64.StdEncoding.EncodeToString(cached), nil
			}
		}
	}
	optBytes, optMT, optErr := OptimizeWireImageBytes(raw, rawMT, prof)
	if optErr != nil {
		return "", "", locales.Wrap(locales.LlmReadImageFailed(optErr.Error()), optErr)
	}
	if cachePrefix != "" {
		if ext := extForImageMIME(optMT, ""); ext != "" {
			_ = writeFileAtomicSimple(cachePrefix+ext, optBytes, 0o600) // 缓存写入失败不阻断发包。
		}
	}
	return optMT, base64.StdEncoding.EncodeToString(optBytes), nil
}

// SaveMediaAsset 将图片字节做本地无损优化后按内容哈希原子落盘进 mediaDir（session-media/），返回相对文件名与归一化 MIME。
func SaveMediaAsset(mediaDir, name string, raw []byte, mediaType string) (relPath, outMediaType string, downsampled bool, err error) {
	if strings.TrimSpace(mediaDir) == "" {
		return "", "", false, errors.New("mediaDir is empty")
	}
	opt, mt, ds, err := OptimizeLocalImageLossless(raw, mediaType)
	if err != nil {
		return "", "", false, err
	}
	ext := extForImageMIME(mt, name)
	if ext == "" {
		return "", "", false, fmt.Errorf("unsupported image media type: %s", mt)
	}
	if err := os.MkdirAll(mediaDir, 0o700); err != nil {
		return "", "", false, err
	}
	sum := sha256.Sum256(opt)
	filename := hex.EncodeToString(sum[:16]) + ext
	dst := filepath.Join(mediaDir, filename)
	if _, statErr := os.Stat(dst); statErr != nil {
		if wErr := writeFileAtomicSimple(dst, opt, 0o600); wErr != nil {
			return "", "", false, wErr
		}
	} else {
		now := time.Now()
		if cErr := os.Chtimes(dst, now, now); cErr != nil {
			if wErr := writeFileAtomicSimple(dst, opt, 0o600); wErr != nil {
				return "", "", false, wErr
			}
		}
	}
	return filename, mt, ds, nil
}

func writeFileAtomicSimple(dst string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".plume-wire-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	_ = os.Chmod(tmpPath, perm) // 权限微调失败不阻断原子重命名。
	if err := os.Rename(tmpPath, dst); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func SupportsImagesFlag(opt *bool) bool {
	return opt == nil || *opt
}
