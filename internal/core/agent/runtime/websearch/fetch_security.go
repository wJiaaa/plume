// fetch_security.go 实现 web_fetch 的目标 URL 安全校验、同站 3 跳策略、可选私网拦截与字符集解码。
package websearch

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"plume/internal/infra/netguard"
	"plume/internal/infra/redact"
)

type contentKind string

const (
	contentKindHTML contentKind = "html"
	contentKindJSON contentKind = "json"
	contentKindXML  contentKind = "xml"
	contentKindText contentKind = "text"
)

var (
	headerCharsetRe = regexp.MustCompile(`(?i);\s*charset\s*=\s*"?([^";\s]+)"?`)
	metaCharsetRe   = regexp.MustCompile(`(?i)<meta[^>]+charset\s*=\s*["']?([\w.:-]+)`)
)

// ValidateFetchURL 校验目标 URL 合法性与传输安全规矩：
// 必须非空、长度 ≤ MaxURLLength、仅允许 http/https 协议、严禁携带账密（user:pass@）、必须含主机名。
// 当 blockPrivate 为 true 时，额外拒绝 localhost 与私网/回环/链路本地 IP 字面量。
func ValidateFetchURL(raw string, blockPrivate bool) (*url.URL, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, fmt.Errorf("`url` is required")
	}
	if len(raw) > MaxURLLength {
		return nil, fmt.Errorf("URL is longer than %d characters", MaxURLLength)
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("Not a valid URL: %s", redact.Text(trimmed))
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("Refused: 不支持的协议 %s: (%s)", scheme, sanitizeURLForError(u))
	}
	if u.User != nil {
		return nil, fmt.Errorf("Refused: 地址里带着账号密码 (%s)", sanitizeURLForError(u))
	}
	if blockPrivate && netguard.ValidateHost(u.Hostname(), false) != nil {
		return nil, fmt.Errorf("Refused: 不允许访问本机或私网地址 (%s)", sanitizeURLForError(u))
	}
	u.Scheme = scheme
	return u, nil
}

// SameSite 判断从 from 跳转到 to 是否属于允许跟随的同站重定向：
// 允许主域 ↔ www. 切换、允许 http → https 升级且端口不变；拒绝跨站、https → http 降级与换端口。
func SameSite(from, to *url.URL) bool {
	if from == nil || to == nil {
		return false
	}
	if normalizeSiteHost(from.Hostname()) != normalizeSiteHost(to.Hostname()) {
		return false
	}
	fromScheme := strings.ToLower(from.Scheme)
	toScheme := strings.ToLower(to.Scheme)
	if fromScheme != toScheme && !(fromScheme == "http" && toScheme == "https") {
		return false
	}
	return canonicalExplicitPort(from) == canonicalExplicitPort(to)
}

func normalizeSiteHost(host string) string {
	h := strings.ToLower(strings.TrimSpace(host))
	return strings.TrimPrefix(h, "www.")
}

func canonicalExplicitPort(u *url.URL) string {
	port := u.Port()
	scheme := strings.ToLower(u.Scheme)
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		return ""
	}
	return port
}

func originOf(u *url.URL) string {
	if u == nil {
		return ""
	}
	return strings.ToLower(u.Scheme) + "://" + u.Host
}

func sanitizeURLForError(u *url.URL) string {
	if u == nil {
		return ""
	}
	cp := *u
	if cp.User != nil {
		cp.User = url.User("[secret]")
	}
	return redact.Text(cp.String())
}

func classifyContentType(contentType string) contentKind {
	mime := contentType
	if idx := strings.IndexByte(mime, ';'); idx >= 0 {
		mime = mime[:idx]
	}
	mime = strings.ToLower(strings.TrimSpace(mime))
	if mime == "" {
		return ""
	}
	switch {
	case mime == "text/html" || mime == "application/xhtml+xml":
		return contentKindHTML
	case mime == "application/json" || strings.HasSuffix(mime, "+json"):
		return contentKindJSON
	case mime == "application/xml" || mime == "text/xml" || strings.HasSuffix(mime, "+xml"):
		return contentKindXML
	case strings.HasPrefix(mime, "text/"):
		return contentKindText
	default:
		return ""
	}
}

// DetectCharset 按响应头优先、HTML 前 1024 字节 <meta charset> 次之的顺序解析字符集名。
func DetectCharset(contentType string, htmlHead []byte) string {
	if sub := headerCharsetRe.FindStringSubmatch(contentType); len(sub) >= 2 {
		return strings.ToLower(strings.TrimSpace(sub[1]))
	}
	if len(htmlHead) > 0 {
		limit := len(htmlHead)
		if limit > 1024 {
			limit = 1024
		}
		if sub := metaCharsetRe.FindSubmatch(htmlHead[:limit]); len(sub) >= 2 {
			return strings.ToLower(strings.TrimSpace(string(sub[1])))
		}
	}
	return ""
}

// DecodeBodyText 按声明或嗅探的字符集将字节流解码为 UTF-8 字符串；遇未知字符集显式拒接防乱码。
func DecodeBodyText(data []byte, contentType string, isHTML bool, extra map[string]func([]byte) (string, error)) (string, error) {
	var head []byte
	if isHTML {
		head = data
	}
	charset := DetectCharset(contentType, head)
	if charset == "" {
		return decodeUTF8WithBOM(data), nil
	}
	if extra != nil {
		if fn, ok := extra[charset]; ok && fn != nil {
			return fn(data)
		}
	}
	switch charset {
	case "utf-8", "utf8", "unicode-1-1-utf-8", "us-ascii", "ascii":
		return decodeUTF8WithBOM(data), nil
	case "iso-8859-1", "latin1", "latin-1", "l1":
		return decodeLatin1(data), nil
	case "windows-1252", "cp1252", "x-cp1252":
		return decodeWindows1252(data), nil
	case "utf-16", "utf-16le", "utf-16be":
		return decodeUTF16(data, charset)
	default:
		return "", fmt.Errorf("Unsupported charset %q — refusing rather than returning mojibake", charset)
	}
}

func decodeUTF8WithBOM(data []byte) string {
	trimmed := bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	if utf8.Valid(trimmed) {
		return string(trimmed)
	}
	return strings.ToValidUTF8(string(trimmed), "\uFFFD")
}

func decodeLatin1(data []byte) string {
	var b strings.Builder
	b.Grow(len(data))
	for _, c := range data {
		b.WriteRune(rune(c))
	}
	return b.String()
}

// windows1252Extra 映射 0x80..0x9F 区别于 ISO-8859-1 的常用字符。
var windows1252Extra = [32]rune{
	0x20AC, 0x0081, 0x201A, 0x0192, 0x201E, 0x2026, 0x2020, 0x2021,
	0x02C6, 0x2030, 0x0160, 0x2039, 0x0152, 0x008D, 0x017D, 0x008F,
	0x0090, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014,
	0x02DC, 0x2122, 0x0161, 0x203A, 0x0153, 0x009D, 0x017E, 0x0178,
}

func decodeWindows1252(data []byte) string {
	var b strings.Builder
	b.Grow(len(data))
	for _, c := range data {
		if c >= 0x80 && c <= 0x9F {
			b.WriteRune(windows1252Extra[c-0x80])
		} else {
			b.WriteRune(rune(c))
		}
	}
	return b.String()
}

func decodeUTF16(data []byte, charset string) (string, error) {
	bigEndian := charset == "utf-16be"
	if len(data) >= 2 {
		if data[0] == 0xFE && data[1] == 0xFF {
			bigEndian = true
			data = data[2:]
		} else if data[0] == 0xFF && data[1] == 0xFE {
			bigEndian = false
			data = data[2:]
		}
	}
	if len(data)%2 != 0 {
		data = data[:len(data)-1]
	}
	u16 := make([]uint16, len(data)/2)
	for i := range u16 {
		if bigEndian {
			u16[i] = binary.BigEndian.Uint16(data[2*i : 2*i+2])
		} else {
			u16[i] = binary.LittleEndian.Uint16(data[2*i : 2*i+2])
		}
	}
	runes := utf16.Decode(u16)
	var b strings.Builder
	for _, r := range runes {
		if utf8.ValidRune(r) {
			b.WriteRune(r)
		}
	}
	return b.String(), nil
}

func convertFetchedContent(raw string, kind contentKind, format FetchFormat) string {
	if format == FetchFormatRaw {
		return raw
	}
	switch kind {
	case contentKindHTML:
		return HTMLToMarkdown(raw)
	case contentKindJSON:
		var indented bytes.Buffer
		if err := json.Indent(&indented, []byte(raw), "", "  "); err == nil {
			return indented.String()
		}
		return raw
	default:
		return raw
	}
}

type replayReader struct {
	r         io.Reader
	recording bool
	recorded  []byte
}

// Read 实现 io.Reader，透传读取响应流并在开启录制时将字节同步留存以供重试或嗅探回放。
func (rr *replayReader) Read(p []byte) (int, error) {
	n, err := rr.r.Read(p)
	if rr.recording && n > 0 {
		rr.recorded = append(rr.recorded, p[:n]...)
	}
	return n, err
}

func (rr *replayReader) stopRecording() {
	rr.recording = false
	rr.recorded = nil
}

func readDecompressedBody(resp *http.Response, limit int) ([]byte, error) {
	tooLargeErr := func() error {
		return fmt.Errorf("Response is larger than the %g MB limit.", float64(limit)/(1024*1024))
	}
	compressedLimit := int64(limit) * 4
	compressedTooLargeErr := func() error {
		return fmt.Errorf("Compressed response is larger than the %g MB limit.", float64(compressedLimit)/(1024*1024))
	}
	encoding := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Encoding")))
	if encoding == "" {
		encoding = "identity"
	}
	if cl := strings.TrimSpace(resp.Header.Get("Content-Length")); cl != "" {
		if declared, err := strconv.ParseInt(cl, 10, 64); err == nil {
			if encoding == "identity" && declared > int64(limit) {
				return nil, tooLargeErr()
			}
			if encoding != "identity" && declared > compressedLimit {
				return nil, compressedTooLargeErr()
			}
		}
	}

	var reader io.Reader = resp.Body
	var closer io.Closer
	var limitedRaw *io.LimitedReader
	switch encoding {
	case "identity":
	case "gzip", "x-gzip":
		limitedRaw = &io.LimitedReader{R: resp.Body, N: compressedLimit + 1}
		gr, err := gzip.NewReader(limitedRaw)
		if err != nil {
			if limitedRaw.N <= 0 {
				return nil, compressedTooLargeErr()
			}
			return nil, fmt.Errorf("Failed to decode gzip response: %w", err)
		}
		reader = gr
		closer = gr
	case "deflate":
		limitedRaw = &io.LimitedReader{R: resp.Body, N: compressedLimit + 1}
		// RFC 1950 zlib 封装优先，失败时完整回放已读前缀并回落至 RFC 1951 裸 flate 流。
		rr := &replayReader{r: limitedRaw, recording: true}
		if zr, zerr := zlib.NewReader(rr); zerr == nil {
			rr.stopRecording()
			reader = zr
			closer = zr
		} else {
			if limitedRaw.N <= 0 {
				return nil, compressedTooLargeErr()
			}
			fr := flate.NewReader(io.MultiReader(bytes.NewReader(rr.recorded), limitedRaw))
			reader = fr
			closer = fr
		}
	default:
		return nil, fmt.Errorf("Unsupported content encoding %q.", encoding)
	}
	if closer != nil {
		defer func() { _ = closer.Close() }()
	}

	var buf bytes.Buffer
	chunk := make([]byte, 32*1024)
	total := 0
	for {
		n, rerr := reader.Read(chunk)
		if n > 0 {
			total += n
			if total > limit {
				return nil, tooLargeErr()
			}
			buf.Write(chunk[:n])
		}
		if limitedRaw != nil && limitedRaw.N <= 0 {
			return nil, compressedTooLargeErr()
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				break
			}
			return nil, rerr
		}
	}
	return buf.Bytes(), nil
}

func formatHopError(parentCtx, hopCtx context.Context, hopTimeout time.Duration, target *url.URL, err error) string {
	if errors.Is(hopCtx.Err(), context.DeadlineExceeded) && parentCtx.Err() == nil {
		secs := int(hopTimeout / time.Second)
		if secs <= 0 {
			secs = 1
		}
		return fmt.Sprintf("Timed out after %ds waiting for %s", secs, sanitizeURLForError(target))
	}
	return redact.Text(err.Error())
}
