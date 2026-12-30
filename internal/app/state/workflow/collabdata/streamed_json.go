// streamed_json.go 提供残缺流式 JSON 增量字段与标题/目标/提示预览提取器，
// 完整支持 \uXXXX、UTF-16 代理对解码与尾部残缺转义安全截断，消除前后端双份镜像拷贝。
package collabdata

import (
	"bytes"
	"cmp"
	"encoding/json"
	"strconv"
	"strings"
	"unicode/utf16"
)

// StreamedPreview 承载工具参数流式输出期间增量提取的标题、目标描述、提示词与角色预览。
type StreamedPreview struct {
	Title       string
	Description string
	Prompt      string
	Agent       string
	Initiation  string
}

// ExtractStreamedTitle 在工具参数流式输出期间安全提取 title 字段（优先解析完整 input，其次增量扫描 partial）。
func ExtractStreamedTitle(input json.RawMessage, partial string) string {
	return ExtractStreamedField(input, partial, "title")
}

// ExtractStreamedField 优先从完整 JSON 对象 input 中提取 key 对应的字符串值，缺失时回退到 partial 增量提取。
func ExtractStreamedField(input json.RawMessage, partial, key string) string {
	trimmedKey := strings.TrimSpace(key)
	if trimmedKey == "" {
		return ""
	}
	if obj := decodeStringFields(input); obj != nil {
		if val := strings.TrimSpace(obj[trimmedKey]); val != "" {
			return val
		}
	}
	return strings.TrimSpace(ExtractPartialJSONString(partial, trimmedKey))
}

// ExtractStreamedPreview 从完整或残缺的工具参数 JSON 中增量提取标题、目标描述、提示词与角色预览。
func ExtractStreamedPreview(input json.RawMessage, partial string) StreamedPreview {
	obj := decodeStringFields(input)
	pick := func(keys ...string) string {
		for _, k := range keys {
			if obj != nil {
				if v := strings.TrimSpace(obj[k]); v != "" {
					return v
				}
			}
			if v := strings.TrimSpace(ExtractPartialJSONString(partial, k)); v != "" {
				return v
			}
		}
		return ""
	}
	return StreamedPreview{
		Title:       pick("title", "name"),
		Description: pick("description", "summary", "goal", "objective"),
		Prompt:      pick("prompt", "instruction", "background"),
		Agent:       pick("agent", "role", "subagent_type"),
		Initiation:  pick("initiation"),
	}
}

// ExtractPartialJSONString 从可能未闭合的流式 JSON 片段中提取指定 key 的已写出字符串前缀，
// 正确跳过前序字符串内的伪 key、解码 \uXXXX（含 UTF-16 代理对）并安全裁掉尾部残缺转义。
func ExtractPartialJSONString(raw, key string) string {
	if raw == "" || key == "" {
		return ""
	}
	needle := `"` + key + `"`
	for off := 0; off < len(raw); {
		idx := strings.Index(raw[off:], needle)
		if idx < 0 {
			return ""
		}
		pos := off + idx
		off = pos + len(needle)
		if precededByOddBackslashes(raw, pos) {
			continue
		}
		rest := strings.TrimLeft(raw[off:], " \t\r\n")
		if len(rest) == 0 || rest[0] != ':' {
			continue
		}
		rest = strings.TrimLeft(rest[1:], " \t\r\n")
		if len(rest) == 0 || rest[0] != '"' {
			continue
		}
		body := rest[1:]
		end := scanJSONStringEnd(body)
		return decodePartialJSONString(body[:end])
	}
	return ""
}

func decodeStringFields(raw json.RawMessage) map[string]string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil
	}
	var obj map[string]any
	if json.Unmarshal(trimmed, &obj) != nil || len(obj) == 0 {
		return nil
	}
	out := make(map[string]string, len(obj))
	for k, v := range obj {
		if str, ok := v.(string); ok {
			out[k] = str
		}
	}
	return out
}

func scanJSONStringEnd(body string) int {
	for i := 0; i < len(body); i++ {
		if body[i] == '\\' {
			i++
			continue
		}
		if body[i] == '"' {
			return i
		}
	}
	return len(body)
}

func precededByOddBackslashes(s string, pos int) bool {
	n := 0
	for i := pos - 1; i >= 0 && s[i] == '\\'; i-- {
		n++
	}
	return n%2 == 1
}

func trimTrailingIncompleteEscape(s string) string {
	if idx := strings.LastIndex(s, `\u`); idx >= 0 && len(s)-idx < 6 && !precededByOddBackslashes(s, idx) {
		if idx+2 == len(s) || isAllHex(s[idx+2:]) {
			s = s[:idx]
		}
	}
	if len(s) > 0 && s[len(s)-1] == '\\' && !precededByOddBackslashes(s, len(s)-1) {
		s = s[:len(s)-1]
	}
	// 裁掉悬空的 UTF-16 高代理项（\uD800–\uDBFF），防止在低代理项到达前吐出 U+FFFD 替换符。
	if len(s) >= 6 && s[len(s)-6] == '\\' && s[len(s)-5] == 'u' && !precededByOddBackslashes(s, len(s)-6) {
		if v, err := strconv.ParseUint(s[len(s)-4:], 16, 16); err == nil && v >= 0xD800 && v <= 0xDBFF {
			s = s[:len(s)-6]
		}
	}
	return s
}

func isAllHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
		if !isHex {
			return false
		}
	}
	return true
}

func decodePartialJSONString(body string) string {
	chunk := trimTrailingIncompleteEscape(body)
	if chunk == "" {
		return ""
	}
	var decoded string
	if json.Unmarshal([]byte(`"`+chunk+`"`), &decoded) == nil {
		return decoded
	}
	return fallbackDecodeJSONChunk(chunk)
}

func fallbackDecodeJSONChunk(chunk string) string {
	var out strings.Builder
	out.Grow(len(chunk))
	for i := 0; i < len(chunk); i++ {
		if chunk[i] != '\\' || i+1 >= len(chunk) {
			out.WriteByte(chunk[i])
			continue
		}
		i++
		if b, ok := simpleJSONEscape(chunk[i]); ok {
			out.WriteByte(b)
			continue
		}
		if chunk[i] == 'u' {
			r, advance, ok := decodeUnicodeEscape(chunk, i)
			if ok {
				out.WriteRune(r)
				i += advance
				continue
			}
			out.WriteString(`\u`)
			continue
		}
		out.WriteByte(chunk[i])
	}
	return cmp.Or(out.String(), "")
}

func simpleJSONEscape(ch byte) (byte, bool) {
	switch ch {
	case 'n':
		return '\n', true
	case 't':
		return '\t', true
	case 'r':
		return '\r', true
	case 'b':
		return '\b', true
	case 'f':
		return '\f', true
	case '"', '\\', '/':
		return ch, true
	default:
		return 0, false
	}
}

func decodeUnicodeEscape(chunk string, uPos int) (rune, int, bool) {
	if uPos+4 >= len(chunk) {
		return 0, 0, false
	}
	v1, err := strconv.ParseUint(chunk[uPos+1:uPos+5], 16, 16)
	if err != nil {
		return 0, 0, false
	}
	r1 := rune(v1)
	if r1 >= 0xD800 && r1 <= 0xDBFF && uPos+10 < len(chunk) && chunk[uPos+5] == '\\' && chunk[uPos+6] == 'u' {
		if v2, err2 := strconv.ParseUint(chunk[uPos+7:uPos+11], 16, 16); err2 == nil && v2 >= 0xDC00 && v2 <= 0xDFFF {
			return utf16.DecodeRune(r1, rune(v2)), 10, true
		}
	}
	return r1, 4, true
}
