// attachments_compose.go 实现智能附件截断拼装（3万/4000/12万字规则、撤回再发超长只带路径）以及撤回/分叉完整附件还原。
package media

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"plume/internal/app/state"
	"plume/internal/core/llm"
	"plume/internal/infra/doctext"
)

const (
	// InlineTextChars 有磁盘路径的文本/文档附件完整内联上限（超出时智能截断为前 4000 字 + 路径）。
	InlineTextChars = 30_000
	// PreviewChars 超长有路径附件的开头预览字数。
	PreviewChars = 4_000
	// PathlessTextChars 无磁盘路径文本附件的最大内联字数。
	PathlessTextChars = doctext.MaxChars
)

// ComposeOutgoingPayloadWithQuotes 将用户输入、多条引用与各类待发附件拼装为最终发送正文与图片块：
// - 有路径且 >3 万字：仅带开头 4000 字 + 磁盘路径提示；
// - 撤回后再发的超长附件（Truncated && TextBody==""）：只带磁盘路径提示，绝不重发旧预览当全文；
// - 无路径：最多带至 12 万字；
// - 文件夹 / 扫描件 PDF / 不可抽字二进制：生成结构化路径 stub。
func ComposeOutgoingPayloadWithQuotes(text string, quotes []state.DraftQuote, atts []state.PendingAttachment) (outText string, images []llm.Content) {
	var parts []string
	for _, item := range quotes {
		if q := strings.TrimSpace(item.Text); q != "" {
			quoted := "> " + strings.ReplaceAll(q, "\n", "\n> ")
			parts = append(parts, quoted)
		}
	}
	for _, att := range atts {
		if att.IsImage {
			images = append(images, llm.Content{
				Type:      "image",
				MediaType: att.MediaType,
				Path:      att.MediaPath,
				Name:      att.Name,
			})
			continue
		}
		if block := formatNonImageAttachmentBlock(att); block != "" {
			parts = append(parts, block)
		}
	}
	if t := strings.TrimSpace(text); t != "" {
		parts = append(parts, t)
	}
	return strings.Join(parts, "\n\n"), images
}

func sanitizeAttachmentName(name string) string {
	clean := strings.ReplaceAll(name, "\r", " ")
	clean = strings.ReplaceAll(clean, "\n", " ")
	return strings.TrimSpace(clean)
}

func formatNonImageAttachmentBlock(att state.PendingAttachment) string {
	name := sanitizeAttachmentName(att.Name)
	if name == "" && att.SourcePath != "" {
		name = sanitizeAttachmentName(filepath.Base(att.SourcePath))
	}
	if att.IsFolder || att.Kind == "folder" {
		return fmt.Sprintf("[Attached folder: %s (at %q) — inspect with ls/glob/read]", name, att.SourcePath)
	}
	if att.ImageOnly {
		return fmt.Sprintf("[Attached PDF: %s (at %q) — has no text layer (scan or image-only document); reading it needs OCR]", name, att.SourcePath)
	}
	if att.Bodiless && att.TextBody == "" {
		if att.Truncated && att.SourcePath != "" {
			return fmt.Sprintf("[Attached file: %s (at %q) — file is long; read it with your tools when you need more]", name, att.SourcePath)
		}
		mt := att.MediaType
		if mt == "" {
			mt = "application/octet-stream"
		}
		if att.SourcePath != "" {
			return fmt.Sprintf("[Attached file: %s (%s) (at %q) — contents not included]", name, mt, att.SourcePath)
		}
		return fmt.Sprintf("[Attached file: %s (%s) — contents not included]", name, mt)
	}

	// 撤回后再发的超长文件：已标记截断且未保留全文时只带磁盘路径提示。
	if att.Truncated && strings.TrimSpace(att.TextBody) == "" && att.SourcePath != "" {
		return fmt.Sprintf("[Attached file: %s (at %q) — file is long; read it with your tools when you need more]", name, att.SourcePath)
	}

	body := strings.TrimRight(att.TextBody, "\n")
	totalChars := att.TotalChars
	runeCount := utf8.RuneCountInString(body)
	if totalChars < runeCount {
		totalChars = runeCount
	}

	// 有磁盘路径且 > 30,000 字：智能截断为前 4000 字 + 路径指引（使用动态长度反引号围栏防正文内嵌 ``` 破坏）。
	if att.SourcePath != "" && totalChars > InlineTextChars {
		preview := smartHeadRunes(body, PreviewChars)
		previewLen := utf8.RuneCountInString(preview)
		header := fmt.Sprintf("// 附件：%s (at %q)", name, att.SourcePath)
		fence := fenceForBody(header + "\n" + preview)
		return fmt.Sprintf(
			"%stext\n%s\n%s\n%s\n[only the first %d of %d characters are included above; the whole file is at %q — read it with your tools when you need more]",
			fence, header, preview, fence, previewLen, totalChars, att.SourcePath,
		)
	}

	// 无磁盘路径：最高内联 120,000 字。
	if att.SourcePath == "" && runeCount > PathlessTextChars {
		clipped, _, full := doctext.TruncateMaxChars(body, PathlessTextChars)
		header := fmt.Sprintf("// 附件：%s", name)
		fence := fenceForBody(header + "\n" + clipped)
		return fmt.Sprintf(
			"%stext\n%s\n%s\n%s\n[only the first %d of %d characters are included; remaining %d characters omitted]",
			fence, header, clipped, fence, PathlessTextChars, full, full-PathlessTextChars,
		)
	}

	header := fmt.Sprintf("// 附件：%s", name)
	if att.SourcePath != "" {
		header = fmt.Sprintf("// 附件：%s (at %q)", name, att.SourcePath)
	}
	fence := fenceForBody(header + "\n" + body)
	return fmt.Sprintf("%stext\n%s\n%s\n%s", fence, header, body, fence)
}

// fenceForBody 计算不与正文内任意连续反引号冲突的围栏串（长度 = 最长连续反引号数 + 1，至少 3 个）。
func fenceForBody(body string) string {
	maxRun, cur := 0, 0
	for i := 0; i < len(body); i++ {
		if body[i] == '`' {
			cur++
			if cur > maxRun {
				maxRun = cur
			}
		} else {
			cur = 0
		}
	}
	n := max(3, maxRun+1)
	return strings.Repeat("`", n)
}

// smartHeadRunes 在不劈开 UTF-8 字符的前提下截取前 maxChars 个字符，且在超过一半长度时优先在换行边界断开。
func smartHeadRunes(s string, maxChars int) string {
	runes := []rune(s)
	if len(runes) <= maxChars {
		return s
	}
	head := string(runes[:maxChars])
	if idx := strings.LastIndexByte(head, '\n'); idx > len(head)/2 {
		return head[:idx]
	}
	return head
}

// RestoreAttachmentsFromMessage 在撤回或分叉用户消息时，剥离展开的附件块还原纯用户正文，
// 并将图片与全部非图片文件/文档/文件夹附件完整放回输入框附件区（超长已截断文件不把 4k 预览回填为全文）。
func RestoreAttachmentsFromMessage(a *state.App, msg *state.ChatMessage) (draftText string, atts []state.PendingAttachment) {
	if msg == nil {
		return "", nil
	}
	for _, img := range msg.Images {
		a.NextAttachmentID++
		atts = append(atts, state.PendingAttachment{
			Id:        fmt.Sprintf("att-%d", a.NextAttachmentID),
			Name:      img.Name,
			Kind:      "image",
			IsImage:   true,
			MediaType: img.MediaType,
			MediaPath: img.Path,
		})
	}
	for _, ref := range msg.FileRefs {
		a.NextAttachmentID++
		att := state.PendingAttachment{
			Id:         fmt.Sprintf("att-%d", a.NextAttachmentID),
			Name:       ref.Name,
			Kind:       ref.Kind,
			IsFolder:   ref.Kind == "folder",
			MediaType:  ref.MediaType,
			SourcePath: ref.Path,
			Truncated:  ref.Truncated,
			TotalChars: ref.TotalChars,
			Bodiless:   ref.Bodiless,
			ImageOnly:  ref.ImageOnly,
		}
		// 仅当附件未超长截断且非文件夹/无正文类型时，尝试从原消息未截断围栏块恢复完整正文；
		// 被 >30k 截断过的文件故意留空 TextBody，避免重发时将 4k 预览当全文。
		if !att.Truncated && !att.Bodiless && !att.IsFolder && !att.ImageOnly {
			att.TextBody = extractInlineAttachmentBody(msg.Text, ref.Name, ref.Path)
		}
		atts = append(atts, att)
	}
	if msg.DisplayText != "" {
		return msg.DisplayText, atts
	}
	return StripInlineAttachmentBlocks(msg.Text), atts
}

// extractInlineAttachmentBody 从消息文本中按动态围栏与完整路径优先提取指定未截断附件正文（防同名串内容与内嵌 ``` 截断）。
func extractInlineAttachmentBody(msgText, name, srcPath string) string {
	wantExact := ""
	if srcPath != "" {
		wantExact = fmt.Sprintf("// 附件：%s (at %q)", name, srcPath)
	}
	wantPrefix := "// 附件：" + name
	fallback := ""
	rem := msgText
	for len(rem) > 0 {
		fenceLen, headerLine, body, tail, ok := parseLeadingAttachmentFence(rem)
		if !ok {
			nl := strings.IndexByte(rem, '\n')
			if nl < 0 {
				break
			}
			rem = rem[nl+1:]
			continue
		}
		_ = fenceLen
		isTruncated := strings.HasPrefix(strings.TrimLeft(tail, "\n"), "[only the first ")
		if !isTruncated {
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

// parseLeadingAttachmentFence 解析位于 s 开头的动态反引号附件围栏块（```...text\n// 附件：...\n<body>\n```...）。
func parseLeadingAttachmentFence(s string) (fenceLen int, headerLine, body, tail string, ok bool) {
	i := 0
	for i < len(s) && s[i] == '`' {
		i++
	}
	if i < 3 || !strings.HasPrefix(s[i:], "text\n// 附件：") {
		return 0, "", "", "", false
	}
	fence := s[:i]
	afterOpen := s[i+len("text\n"):]
	hdrEnd := strings.IndexByte(afterOpen, '\n')
	if hdrEnd < 0 {
		return 0, "", "", "", false
	}
	headerLine = afterOpen[:hdrEnd]
	bodyStart := afterOpen[hdrEnd+1:]
	closeMarker := "\n" + fence
	searchPos := 0
	for {
		rel := strings.Index(bodyStart[searchPos:], closeMarker)
		if rel < 0 {
			return 0, "", "", "", false
		}
		idx := searchPos + rel
		afterClose := bodyStart[idx+len(closeMarker):]
		if afterClose == "" || afterClose[0] == '\n' {
			return i, headerLine, bodyStart[:idx], afterClose, true
		}
		searchPos = idx + 1
	}
}

// StripInlineAttachmentBlocks 剥离拼装进消息头部的附件围栏块与路径 stub（兼容前置 > 引文块），还原用户原始输入正文。
func StripInlineAttachmentBlocks(msgText string) string {
	rem := strings.TrimSpace(msgText)
	var leadingQuotes []string
	for {
		rem = strings.TrimLeft(rem, "\n")
		// 先收集位于附件块前的 > 引文块，确保引文不阻断后续附件块剥离且撤回时不丢引文。
		if strings.HasPrefix(rem, "> ") || rem == ">" {
			var qLines []string
			for len(rem) > 0 {
				nl := strings.IndexByte(rem, '\n')
				line := rem
				if nl >= 0 {
					line = rem[:nl]
				}
				if strings.HasPrefix(line, "> ") || line == ">" {
					qLines = append(qLines, line)
					if nl < 0 {
						rem = ""
						break
					}
					rem = rem[nl+1:]
					continue
				}
				break
			}
			leadingQuotes = append(leadingQuotes, strings.Join(qLines, "\n"))
			continue
		}
		if _, _, _, tail, ok := parseLeadingAttachmentFence(rem); ok {
			rem = strings.TrimLeft(tail, "\n")
			if strings.HasPrefix(rem, "[only the first ") {
				if nl := strings.IndexByte(rem, '\n'); nl >= 0 {
					rem = rem[nl+1:]
				} else {
					rem = ""
				}
			}
			continue
		}
		if strings.HasPrefix(rem, "[Attached folder: ") || strings.HasPrefix(rem, "[Attached PDF: ") || strings.HasPrefix(rem, "[Attached file: ") {
			if nl := strings.IndexByte(rem, '\n'); nl >= 0 {
				rem = rem[nl+1:]
			} else {
				rem = ""
			}
			continue
		}
		break
	}
	tailText := strings.TrimSpace(rem)
	if len(leadingQuotes) == 0 {
		return tailText
	}
	if tailText == "" {
		return strings.Join(leadingQuotes, "\n\n")
	}
	return strings.Join(leadingQuotes, "\n\n") + "\n\n" + tailText
}

// RecomposeInlineEditText 保留原消息中的非图片附件块，将用户行内编辑后的新正文重新拼装为待发送正文。
func RecomposeInlineEditText(a *state.App, msg *state.ChatMessage, edited string) string {
	if msg == nil || len(msg.FileRefs) == 0 {
		return edited
	}
	_, restoredAtts := RestoreAttachmentsFromMessage(a, msg)
	var fileOnly []state.PendingAttachment
	for _, att := range restoredAtts {
		if !att.IsImage {
			fileOnly = append(fileOnly, att)
		}
	}
	if len(fileOnly) == 0 {
		return edited
	}
	outText, _ := ComposeOutgoingPayloadWithQuotes(edited, nil, fileOnly)
	return outText
}

func stripInlineAttachmentBlocks(msgText string) string {
	return StripInlineAttachmentBlocks(msgText)
}
