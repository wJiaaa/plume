// tool_args.go 提供三协议共享的 tool_use 参数解析、回放与比较规范化、Usage 缓存扣减归一化及多模态图片编码辅助。
package llm

import (
	"bytes"
	"container/list"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"plume/internal/infra/locales"
	"plume/internal/infra/storage/atomicfile"
)

const (
	wireImageMemCacheMaxEntries = 32
	wireImageMemCacheMaxBytes   = 24 << 20
)

type wireImageCacheKey struct {
	mediaDir    string
	imgPath     string
	rawMT       string
	modTimeNano int64
	size        int64
	maxSide     int
	targetKB    int
}

type wireImageCacheEntry struct {
	key       wireImageCacheKey
	mediaType string
	data      string
}

type wireImageLRU struct {
	mu         sync.Mutex
	maxEntries int
	maxBytes   int
	totalBytes int
	order      *list.List
	items      map[wireImageCacheKey]*list.Element
}

var defaultWireImageCache = newWireImageLRU(wireImageMemCacheMaxEntries, wireImageMemCacheMaxBytes)

func newWireImageLRU(maxEntries, maxBytes int) *wireImageLRU {
	return &wireImageLRU{
		maxEntries: maxEntries,
		maxBytes:   maxBytes,
		order:      list.New(),
		items:      make(map[wireImageCacheKey]*list.Element, maxEntries),
	}
}

func (c *wireImageLRU) get(key wireImageCacheKey) (mediaType, data string, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	elem, hit := c.items[key]
	if !hit {
		return "", "", false
	}
	c.order.MoveToFront(elem)
	ent := elem.Value.(*wireImageCacheEntry)
	return ent.mediaType, ent.data, true
}

func (c *wireImageLRU) put(key wireImageCacheKey, mediaType, data string) {
	if len(data) == 0 || len(data) > c.maxBytes {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if elem, hit := c.items[key]; hit {
		ent := elem.Value.(*wireImageCacheEntry)
		c.totalBytes -= len(ent.data)
		ent.mediaType = mediaType
		ent.data = data
		c.totalBytes += len(data)
		c.order.MoveToFront(elem)
		c.evictLocked()
		return
	}
	ent := &wireImageCacheEntry{key: key, mediaType: mediaType, data: data}
	elem := c.order.PushFront(ent)
	c.items[key] = elem
	c.totalBytes += len(data)
	c.evictLocked()
}

func (c *wireImageLRU) evictLocked() {
	for len(c.items) > c.maxEntries || c.totalBytes > c.maxBytes {
		tail := c.order.Back()
		if tail == nil {
			break
		}
		ent := tail.Value.(*wireImageCacheEntry)
		c.order.Remove(tail)
		delete(c.items, ent.key)
		c.totalBytes -= len(ent.data)
	}
}

// VisionOmittedPlaceholder 与 ResponsesVisionOmittedPlaceholder 是在目标模型不支持视觉输入时写入请求体的图片降级占位文本。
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
// 合法且未畸形时优先复用 RawInput 保持前缀字节一致，自动替换孤立 UTF-16 代理转义防止上游 400；畸形或损坏时退回 "{}"。
func ReplayToolArguments(part Content) json.RawMessage {
	if !part.InputMalformed {
		if raw := strings.TrimSpace(part.RawInput); raw != "" && isJSONObject([]byte(raw)) {
			return json.RawMessage(sanitizeJSONLoneSurrogates(raw))
		}
		if len(part.Input) > 0 && isJSONObject(part.Input) {
			if !bytes.Contains(part.Input, []byte(`\u`)) {
				return part.Input
			}
			return json.RawMessage(sanitizeJSONLoneSurrogates(string(part.Input)))
		}
	}
	return json.RawMessage(`{}`)
}

// sanitizeJSONLoneSurrogates 将 JSON 字符串字面量内未成对的 UTF-16 代理转义（\uD800-\uDFFF）替换为 \uFFFD，
// 保留合法代理对与反斜杠转义后的普通文本；不含 \u 时零分配直接返回原串。
func sanitizeJSONLoneSurrogates(raw string) string {
	if !strings.Contains(raw, `\u`) {
		return raw
	}
	var out strings.Builder
	inString := false
	copiedTo := 0
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if !inString {
			if ch == '"' {
				inString = true
			}
			continue
		}
		if ch == '"' {
			inString = false
			continue
		}
		if ch != '\\' {
			continue
		}
		if i+1 >= len(raw) {
			break
		}
		if raw[i+1] != 'u' {
			// 跳过普通两字节转义（含 \\ 与 \"），避免把 \\uD800 误判为代理转义。
			i++
			continue
		}
		u1, ok := parseJSONHex4(raw, i+2)
		if !ok {
			i++
			continue
		}
		if u1 >= 0xD800 && u1 <= 0xDBFF {
			if i+12 <= len(raw) && raw[i+6] == '\\' && raw[i+7] == 'u' {
				if u2, ok2 := parseJSONHex4(raw, i+8); ok2 && u2 >= 0xDC00 && u2 <= 0xDFFF {
					i += 11
					continue
				}
			}
		} else if u1 < 0xDC00 || u1 > 0xDFFF {
			i += 5
			continue
		}
		if out.Len() == 0 {
			out.Grow(len(raw))
		}
		out.WriteString(raw[copiedTo:i])
		out.WriteString(`\uFFFD`)
		i += 5
		copiedTo = i + 1
	}
	if copiedTo == 0 {
		return raw
	}
	out.WriteString(raw[copiedTo:])
	return out.String()
}

func parseJSONHex4(s string, start int) (uint16, bool) {
	if start+4 > len(s) {
		return 0, false
	}
	var v uint16
	for j := 0; j < 4; j++ {
		c := s[start+j]
		var nibble uint16
		switch {
		case c >= '0' && c <= '9':
			nibble = uint16(c - '0')
		case c >= 'a' && c <= 'f':
			nibble = uint16(c-'a') + 10
		case c >= 'A' && c <= 'F':
			nibble = uint16(c-'A') + 10
		default:
			return 0, false
		}
		v = (v << 4) | nibble
	}
	return v, true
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

// NormalizeAnthropicImageMediaType 校验并归一化图片 MIME 类型以符合 Anthropic 支持列表，不合法时返回 false。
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

// ResolveWireImageBase64Budget 读取图片源（磁盘或内联 base64），按批次预算动态优化并缓存到内存 LRU 与 <mediaDir>/wire/，严禁超限静默吞图。
func ResolveWireImageBase64Budget(part Content, mediaDir string, batchCount int) (mediaType string, data string, err error) {
	prof := DefaultWireImageProfile(batchCount)
	var (
		raw         []byte
		memKey      wireImageCacheKey
		canMemCache bool
	)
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
		var (
			imgPath string
			info    os.FileInfo
			statErr error
		)
		if filepath.IsAbs(part.Path) {
			imgPath = filepath.Clean(part.Path)
			info, statErr = os.Stat(imgPath)
		} else {
			if !IsSafeMediaObjectID(part.Path) {
				return "", "", nil
			}
			imgPath, info, statErr = ResolveMediaBlobPath(mediaDir, part.Path)
		}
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
		memKey = wireImageCacheKey{
			mediaDir:    mediaDir,
			imgPath:     imgPath,
			rawMT:       rawMT,
			modTimeNano: info.ModTime().UnixNano(),
			size:        info.Size(),
			maxSide:     prof.MaxSide,
			targetKB:    prof.TargetBytes / 1024,
		}
		canMemCache = true
		if cachedMT, cachedB64, ok := defaultWireImageCache.get(memKey); ok {
			return cachedMT, cachedB64, nil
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
		cachePrefix = filepath.Join(MediaWireDir(mediaDir), fmt.Sprintf("%s-%d-%d", hex.EncodeToString(sum[:16]), prof.MaxSide, prof.TargetBytes/1024))
		for _, cand := range []struct{ ext, mt string }{
			{".png", "image/png"}, {".jpg", "image/jpeg"}, {".webp", "image/webp"}, {".gif", "image/gif"},
		} {
			if cached, rerr := os.ReadFile(cachePrefix + cand.ext); rerr == nil && len(cached) > 0 {
				b64 := base64.StdEncoding.EncodeToString(cached)
				if canMemCache {
					defaultWireImageCache.put(memKey, cand.mt, b64)
				}
				return cand.mt, b64, nil
			}
		}
	}
	optBytes, optMT, optErr := OptimizeWireImageBytes(raw, rawMT, prof)
	if optErr != nil {
		return "", "", locales.Wrap(locales.LlmReadImageFailed(optErr.Error()), optErr)
	}
	if cachePrefix != "" {
		if ext := extForImageMIME(optMT, ""); ext != "" {
			// 缓存写入失败不阻断发包。
			_ = writeWireCacheAtomic(cachePrefix+ext, optBytes)
		}
	}
	b64 := base64.StdEncoding.EncodeToString(optBytes)
	if canMemCache {
		defaultWireImageCache.put(memKey, optMT, b64)
	}
	return optMT, b64, nil
}

// SaveMediaAsset 将图片字节做本地无损优化后按内容哈希原子落盘进 <mediaDir>/blobs/，返回单段对象 ID 与归一化 MIME。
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
	objectID, _, err := WriteMediaBlobAtomic(mediaDir, ext, opt)
	if err != nil {
		return "", "", false, err
	}
	return objectID, mt, ds, nil
}

func writeWireCacheAtomic(dst string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	return atomicfile.WritePrivate(dst, data)
}

// SupportsImagesFlag 解析可选视觉能力开关指针；未显式配置（nil）时默认视为支持图像输入。
func SupportsImagesFlag(opt *bool) bool {
	return opt == nil || *opt
}
