// streamed_title.go 在 spawn_session 参数仍在流式输出时增量提取 title 字段，对齐 Electron writtenTitle 逻辑。
package spawnsession

import (
	"encoding/json"
	"strings"
)

// ExtractStreamedTitle 优先读取已解析的 JSON 入参 title；入参尚未闭合时从 partial 原文中安全提取已写出的标题前缀。
func ExtractStreamedTitle(input json.RawMessage, partial string) string {
	if len(input) > 0 {
		var obj struct {
			Title string `json:"title"`
		}
		if json.Unmarshal(input, &obj) == nil {
			if t := strings.TrimSpace(obj.Title); t != "" {
				return t
			}
		}
	}
	return extractPartialJSONString(partial, "title")
}

func extractPartialJSONString(raw, key string) string {
	if strings.TrimSpace(raw) == "" || key == "" {
		return ""
	}
	needle := `"` + key + `"`
	for off := 0; off < len(raw); {
		idx := strings.Index(raw[off:], needle)
		if idx < 0 {
			return ""
		}
		pos := off + idx
		// 前一位是未转义反斜杠时，该引号处于某字符串值内部而非对象键。
		if precededByOddBackslashes(raw, pos) {
			off = pos + len(needle)
			continue
		}
		rest := strings.TrimLeft(raw[pos+len(needle):], " \t\r\n")
		if len(rest) == 0 || rest[0] != ':' {
			off = pos + len(needle)
			continue
		}
		rest = strings.TrimLeft(rest[1:], " \t\r\n")
		if len(rest) == 0 || rest[0] != '"' {
			off = pos + len(needle)
			continue
		}
		return unescapePartialJSONString(rest[1:])
	}
	return ""
}

func precededByOddBackslashes(s string, pos int) bool {
	count := 0
	for i := pos - 1; i >= 0 && s[i] == '\\'; i-- {
		count++
	}
	return count%2 == 1
}

func unescapePartialJSONString(body string) string {
	end := len(body)
	for i := 0; i < len(body); i++ {
		if body[i] == '\\' {
			i++
			continue
		}
		if body[i] == '"' {
			end = i
			break
		}
	}
	chunk := trimTrailingIncompleteEscape(body[:end])
	if chunk == "" {
		return ""
	}
	var decoded string
	if err := json.Unmarshal([]byte(`"`+chunk+`"`), &decoded); err == nil {
		return strings.TrimSpace(decoded)
	}
	return strings.TrimSpace(chunk)
}

func trimTrailingIncompleteEscape(s string) string {
	if s == "" {
		return ""
	}
	// 去掉末尾写到一半的 \uXXXX（不足 4 位十六进制）或悬空反斜杠。
	if idx := strings.LastIndex(s, `\u`); idx >= 0 && len(s)-idx < 6 && !precededByOddBackslashes(s, idx) {
		hexPart := s[idx+2:]
		allHex := true
		for i := 0; i < len(hexPart); i++ {
			c := hexPart[i]
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
				allHex = false
				break
			}
		}
		if allHex {
			s = s[:idx]
		}
	}
	if len(s) > 0 && s[len(s)-1] == '\\' && !precededByOddBackslashes(s, len(s)-1) {
		s = s[:len(s)-1]
	}
	return s
}
