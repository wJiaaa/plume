// pasted_text.go 提供大段剪贴板纯文本自动折叠为内联芯片的阈值判定、统计、多语标签与已发送正文提取纯函数。
package kit

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"plume/internal/infra/locales"
)

const (
	// SmartPasteMinLines 是大段纯文本粘贴自动折叠为行内芯片的最小行数阈值。
	SmartPasteMinLines = 10
	// SmartPasteMinChars 是大段纯文本粘贴自动折叠为行内芯片的最小 Unicode 字符数阈值。
	SmartPasteMinChars = 400
)

// NormalizePastedText 将剪贴板文本中的 Windows/旧 macOS 换行符统一规范化为 LF。
func NormalizePastedText(raw string) string {
	if !strings.ContainsRune(raw, '\r') {
		return raw
	}
	s := strings.ReplaceAll(raw, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

// PastedTextStats 统计规范化后文本的行数与 Unicode 字符数（空串返回 0, 0）。
func PastedTextStats(raw string) (lines, chars int) {
	norm := NormalizePastedText(raw)
	if norm == "" {
		return 0, 0
	}
	return strings.Count(norm, "\n") + 1, utf8.RuneCountInString(norm)
}

// ShouldFoldPastedText 判断剪贴板纯文本是否达到自动折叠为行内粘贴芯片的阈值（非空且行数 >= 10 或字符数 >= 400）。
func ShouldFoldPastedText(raw string) bool {
	norm := NormalizePastedText(raw)
	if strings.TrimSpace(norm) == "" {
		return false
	}
	lines, chars := PastedTextStats(norm)
	return lines >= SmartPasteMinLines || chars >= SmartPasteMinChars
}

// IsPastedTextAttachment 判断一条附件元数据是否属于无磁盘路径的粘贴纯文本附件。
func IsPastedTextAttachment(sourcePath string, kind AttachmentKind, isImage, isFolder, bodiless bool) bool {
	if isImage || isFolder || bodiless {
		return false
	}
	if strings.TrimSpace(sourcePath) != "" {
		return false
	}
	return kind == AttachmentKindText || kind == ""
}

// PastedTextLabel 生成粘贴纯文本芯片的紧凑展示标签：
// 多行优先展示行数，单行超长展示字数；当同草稿存在多枚粘贴块（index >= 2）时附加序号避免占位符冲突。
func PastedTextLabel(raw string, index int, m locales.Messages) string {
	lines, chars := PastedTextStats(raw)
	if lines >= 2 {
		if index > 1 {
			return m.ChatPastedTextLinesIndexed(index, lines)
		}
		return m.ChatPastedTextLines(lines)
	}
	if index > 1 {
		return m.ChatPastedTextCharsIndexed(index, chars)
	}
	return m.ChatPastedTextChars(chars)
}

// FormatPastedTextStatsLine 返回预览弹层顶栏展示的行数、字数与可读字节大小摘要。
func FormatPastedTextStatsLine(raw string, m locales.Messages) string {
	norm := NormalizePastedText(raw)
	lines, chars := PastedTextStats(norm)
	sizeStr := formatPastedByteSize(len(norm))
	return m.ChatPastedTextStats(lines, chars, sizeStr)
}

func formatPastedByteSize(n int) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f KB", float64(n)/1024.0)
}

// ExtractInlineAttachmentBody 从已拼装消息文本中按动态围栏与完整路径优先提取指定未截断附件的正文
// （供发送后回看无路径粘贴文本、撤回与分叉恢复共用，防止同名串内容与内嵌 ``` 截断）。
func ExtractInlineAttachmentBody(msgText, name, srcPath string) string {
	wantExact := ""
	if srcPath != "" {
		wantExact = fmt.Sprintf("// 附件：%s (at %q)", name, srcPath)
	}
	wantPrefix := "// 附件：" + name
	fallback := ""
	rem := msgText
	for len(rem) > 0 {
		headerLine, body, tail, ok := ParseLeadingAttachmentFence(rem)
		if !ok {
			nl := strings.IndexByte(rem, '\n')
			if nl < 0 {
				break
			}
			rem = rem[nl+1:]
			continue
		}
		isTruncated := strings.HasPrefix(strings.TrimLeft(tail, "\n"), "[only the first ")
		allowBody := !isTruncated || (srcPath == "" && headerLine == wantPrefix)
		if allowBody {
			if wantExact != "" && headerLine == wantExact {
				return body
			}
			if fallback == "" && (headerLine == wantPrefix || strings.HasPrefix(headerLine, wantPrefix+" (at ")) {
				fallback = body
			}
		}
		rem = tail
	}
	return fallback
}
