// attachments_compose.go 实现智能附件截断拼装（3万/4000/12万字规则、撤回再发超长只带路径）以及撤回/分叉完整附件还原。
package media

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/llm"
	"plume/internal/infra/doctext"
	"plume/internal/ui/engines/richinput"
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
func ComposeOutgoingPayloadWithQuotes(text string, quotes []pane.DraftQuote, atts []pane.PendingAttachment) (outText string, images []llm.Content) {
	bodyText, unplacedQuotes := expandInlineQuotesInText(text, quotes)
	var parts []string
	for _, item := range unplacedQuotes {
		if quoted := formatDraftQuoteBlock(item); quoted != "" {
			parts = append(parts, quoted)
		}
	}
	for _, att := range atts {
		if att.Loading {
			continue
		}
		if att.IsImage {
			images = append(images, llm.Content{
				Type:       "image",
				MediaType:  att.MediaType,
				Path:       att.MediaPath,
				Name:       att.Name,
				Label:      att.Label,
				SourcePath: att.SourcePath,
			})
			continue
		}
		if block := formatNonImageAttachmentBlock(att); block != "" {
			parts = append(parts, block)
		}
	}
	if bodyText != "" {
		parts = append(parts, bodyText)
	}
	return strings.Join(parts, "\n\n"), images
}

func formatDraftQuoteBlock(item pane.DraftQuote) string {
	body := formatMarkdownBlockquote(item.Text)
	if body == "" {
		return ""
	}
	src := item.SourceRef()
	if src == "" {
		return body
	}
	header := fmt.Sprintf("> `%s`", strings.ReplaceAll(src, "`", "'"))
	return header + "\n" + body
}

func formatMarkdownBlockquote(raw string) string {
	q := strings.TrimSpace(raw)
	if q == "" {
		return ""
	}
	return "> " + strings.ReplaceAll(q, "\n", "\n> ")
}

// expandInlineQuotesInText 将正文中的【quote:<id>】内联占位符按原位展开为 Markdown 引用块，
// 并返回展开后的正文与未在正文中引用的剩余引文（兼容旧调用方或未落位引文）。
func expandInlineQuotesInText(text string, quotes []pane.DraftQuote) (string, []pane.DraftQuote) {
	if len(quotes) == 0 || !strings.Contains(text, "【") {
		return strings.TrimSpace(text), quotes
	}
	chips := make([]richinput.InlineChip, 0, len(quotes))
	indexByToken := make(map[string]int, len(quotes))
	for index, quote := range quotes {
		if token := quote.ChipToken(); token != "" {
			chips = append(chips, richinput.InlineChip{ID: token, Token: token})
			indexByToken[token] = index
		}
	}
	hits := richinput.ScanChipPlaceholders(text, chips)
	if len(hits) == 0 {
		return strings.TrimSpace(text), quotes
	}
	placed := make([]bool, len(quotes))
	blocks := make([]string, 0, len(hits)*2+1)
	cursor := 0
	for _, hit := range hits {
		if before := strings.TrimSpace(text[cursor:hit.Start]); before != "" {
			blocks = append(blocks, before)
		}
		index := indexByToken[hit.Chip.ID]
		placed[index] = true
		if quoted := formatDraftQuoteBlock(quotes[index]); quoted != "" {
			blocks = append(blocks, quoted)
		}
		cursor = hit.End
	}
	if tail := strings.TrimSpace(text[cursor:]); tail != "" {
		blocks = append(blocks, tail)
	}
	var unplaced []pane.DraftQuote
	for index, quote := range quotes {
		if !placed[index] {
			unplaced = append(unplaced, quote)
		}
	}
	return strings.Join(blocks, "\n\n"), unplaced
}

func sanitizeAttachmentName(name string) string {
	clean := strings.ReplaceAll(name, "\r", " ")
	clean = strings.ReplaceAll(clean, "\n", " ")
	return strings.TrimSpace(clean)
}

func formatNonImageAttachmentBlock(att pane.PendingAttachment) string {
	name := sanitizeAttachmentName(att.Name)
	if name == "" && att.SourcePath != "" {
		name = sanitizeAttachmentName(filepath.Base(att.SourcePath))
	}
	if att.IsFolder || att.Kind == kit.AttachmentKindFolder {
		return fmt.Sprintf("[Attached folder: %s — folder at %q; contents not included, read it with your tools if needed]", name, att.SourcePath)
	}
	if att.ImageOnly {
		return fmt.Sprintf("[Attached PDF: %s (at %q) — has no text layer (scan or image-only document); reading it needs OCR]", name, att.SourcePath)
	}
	// 撤回后再发的超长文件：已标记截断且未保留全文时只带磁盘路径提示。
	if att.Truncated && strings.TrimSpace(att.TextBody) == "" && att.SourcePath != "" {
		return fmt.Sprintf("[Attached file: %s (at %q) — file is long; read it with your tools when you need more]", name, att.SourcePath)
	}
	if att.Bodiless || (att.TextBody == "" && att.SourcePath != "") {
		mt := att.MediaType
		if mt == "" {
			mt = "application/octet-stream"
		}
		if mime := strings.TrimSpace(mt); mime != "" {
			name += " (" + mime + ")"
		}
		if path := strings.TrimSpace(att.SourcePath); path != "" {
			name += fmt.Sprintf(" (at %q)", path)
		}
		return "[Attached file: " + name + " — contents not included]"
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
func RestoreAttachmentsFromMessage(a *state.App, msg *statetranscript.ChatMessage) (draftText string, atts []pane.PendingAttachment) {
	if msg == nil {
		return "", nil
	}
	for _, img := range msg.Images {
		a.Composer.NextAttachmentID++
		atts = append(atts, pane.PendingAttachment{
			Id:         fmt.Sprintf("att-%d", a.Composer.NextAttachmentID),
			Name:       img.Name,
			Label:      img.Label,
			Kind:       kit.AttachmentKindImage,
			IsImage:    true,
			MediaType:  img.MediaType,
			MediaPath:  img.Path,
			SourcePath: img.SourcePath,
		})
	}
	for _, ref := range msg.FileRefs {
		a.Composer.NextAttachmentID++
		kind := kit.AttachmentKind(ref.Kind)
		if kind == "" {
			kind = kit.DetectAttachmentKind(ref.Name, ref.MediaType)
		}
		att := pane.PendingAttachment{
			Id:         fmt.Sprintf("att-%d", a.Composer.NextAttachmentID),
			Name:       ref.Name,
			Label:      ref.Label,
			Kind:       kind,
			IsFolder:   kind == kit.AttachmentKindFolder,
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
	return kit.UserSpokenText(msg.Text, msg.DisplayText), atts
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
		headerLine, body, tail, ok := kit.ParseLeadingAttachmentFence(rem)
		if !ok {
			nl := strings.IndexByte(rem, '\n')
			if nl < 0 {
				break
			}
			rem = rem[nl+1:]
			continue
		}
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

// RecomposeInlineEditText 保留原消息中的非图片附件块，将用户行内编辑后的新正文重新拼装为待发送正文。
func RecomposeInlineEditText(a *state.App, msg *statetranscript.ChatMessage, edited string) string {
	if msg == nil || len(msg.FileRefs) == 0 {
		return edited
	}
	_, restoredAtts := RestoreAttachmentsFromMessage(a, msg)
	var fileOnly []pane.PendingAttachment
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
