// sent_attachments.go 提供已发用户消息正文剥离、附件元数据还原与【label】内联芯片切分纯函数。
package kit

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/richinput"
)

// SentAttachment 描述一条消息或草稿中单个附件的展示标签、门类与磁盘/媒体来源（供气泡芯片与右键菜单复用）。
type SentAttachment struct {
	Key        string
	Name       string
	Label      string
	Kind       AttachmentKind
	Path       string
	MediaPath  string
	IsImage    bool
	IsFolder   bool
	Bodiless   bool
	ImageIndex int
}

// SentSessionRef 描述已发用户消息正文中的单个 @session:<id> 会话引用芯片元数据。
type SentSessionRef struct {
	SessionID string
	Title     string
	Exists    bool
}

// SessionRefResolver 按会话 ID 查询当前实时标题与是否可打开。
type SessionRefResolver func(sessionID string) (title string, exists bool)

// SentTextSegment 表示切分后的用户正文片段：纯文本、附件引用芯片或历史会话引用芯片。
type SentTextSegment struct {
	Text    string
	File    *SentAttachment
	Session *SentSessionRef
}

// SentBubble 是用户气泡一次挂载所需的正文、附件与芯片片段。
type SentBubble struct {
	Spoken   string
	Files    []SentAttachment
	Segments []SentTextSegment
	HasChips bool
}

// ResolveSentBubble 从同一条消息解析展示正文和附件，按展示标签匹配行内芯片。
func ResolveSentBubble(rawText, displayText string, images []llm.Content, fileRefs []llm.FileAttachment, messages locales.Messages) SentBubble {
	return ResolveSentBubbleWithSessions(rawText, displayText, images, fileRefs, messages, nil)
}

// ResolveSentBubbleWithSessions 从同一条消息解析展示正文、附件与 @session:<id> 会话引用芯片。
func ResolveSentBubbleWithSessions(
	rawText, displayText string,
	images []llm.Content,
	fileRefs []llm.FileAttachment,
	messages locales.Messages,
	resolveSession SessionRefResolver,
) SentBubble {
	bubble := SentBubble{
		Spoken: UserSpokenText(rawText, displayText),
		Files:  ResolveSentAttachments(images, fileRefs, rawText, messages),
	}
	var fallbackTitles map[string]string
	if strings.Contains(bubble.Spoken, "@session:") {
		fallbackTitles = ExtractReferencedSessionTitles(rawText)
	}
	bubble.Segments, bubble.HasChips = SplitUserBubbleTextWithSessions(bubble.Spoken, bubble.Files, resolveSession, fallbackTitles)
	return bubble
}

// DeriveDisplayText 从已拼装的发送正文推导干净展示正文：
// 按需剥离头部附件块及末尾宿主注入块（<interface-values>、<referenced_sessions>、<referenced_skills>）。
// 当剥离后与原文一致或为空时返回空串，避免落盘冗余 DisplayText。
func DeriveDisplayText(text string, hasFileRefs bool) string {
	cur := text
	if hasFileRefs {
		cur = StripInlineAttachmentBlocks(cur)
	}
	cur = StripTrailingInjectedBlocks(cur)
	if cur != "" && cur != text {
		return cur
	}
	return ""
}

// UserSpokenText 返回用户消息用于气泡展示、复制、历史翻阅与编辑的纯正文：
// 优先采用落盘的 DisplayText，并始终剥离末尾宿主注入块；缺失时兜底剥离附件块与注入块。
func UserSpokenText(rawText, displayText string) string {
	if displayText != "" {
		return StripTrailingInjectedBlocks(displayText)
	}
	return StripTrailingInjectedBlocks(StripInlineAttachmentBlocks(rawText))
}

// StripTrailingInterfaceValues 剥离原生界面块按钮回发附带在末尾的 <interface-values>…</interface-values> 结构化载荷。
func StripTrailingInterfaceValues(text string) string {
	const openTag, closeTag = "<interface-values>", "</interface-values>"
	idx := strings.LastIndex(text, openTag)
	if idx < 0 {
		return text
	}
	closeIdx := strings.Index(text[idx:], closeTag)
	if closeIdx < 0 || strings.TrimSpace(text[idx+closeIdx+len(closeTag):]) != "" {
		return text
	}
	return strings.TrimRight(text[:idx], " \t\r\n")
}

// MessagePreviewFallback 返回问题导航与撤回确认摘要：优先用户正文，纯附件消息按文件名或图片占位回退。
func MessagePreviewFallback(spoken string, images []llm.Content, fileRefs []llm.FileAttachment, m locales.Messages) string {
	if t := strings.TrimSpace(spoken); t != "" {
		return t
	}
	for _, ref := range fileRefs {
		if label := strings.TrimSpace(ref.Label); label != "" {
			return label
		}
		if name := strings.TrimSpace(ref.Name); name != "" {
			return name
		}
	}
	if len(images) > 0 {
		return m.ChatImageMessageFallback()
	}
	return ""
}

// ResolveSentAttachments 将已发用户消息里的图片块与文件附件还原为有序展示清单，
// 优先使用发送时持久化的 Label，缺失时按与输入框完全一致的同门类自动编号规则现算。
func ResolveSentAttachments(images []llm.Content, fileRefs []llm.FileAttachment, rawText string, m locales.Messages) []SentAttachment {
	if len(images) == 0 && len(fileRefs) == 0 {
		return nil
	}
	files := make([]SentAttachment, 0, len(images)+len(fileRefs))
	seen := make(map[AttachmentKind]int, 4)

	for idx, img := range images {
		seen[AttachmentKindImage]++
		label := strings.TrimSpace(img.Label)
		if label == "" {
			label = AttachmentDisplayName(img.Name, AttachmentKindImage, seen[AttachmentKindImage], m)
		}
		name := strings.TrimSpace(img.Name)
		if name == "" {
			name = label
		}
		files = append(files, SentAttachment{
			Key:        fmt.Sprintf("img-%d-%s", idx, img.Path),
			Name:       name,
			Label:      label,
			Kind:       AttachmentKindImage,
			Path:       strings.TrimSpace(img.SourcePath),
			MediaPath:  strings.TrimSpace(img.Path),
			IsImage:    true,
			ImageIndex: idx,
		})
	}

	for idx, ref := range fileRefs {
		name := strings.TrimSpace(ref.Name)
		srcPath := strings.TrimSpace(ref.Path)
		if name == "" && srcPath != "" {
			name = filepath.Base(srcPath)
		}
		kind := AttachmentKind(strings.TrimSpace(ref.Kind))
		if kind == "" {
			kind = DetectAttachmentKind(name, ref.MediaType)
		}
		seen[kind]++
		label := strings.TrimSpace(ref.Label)
		if label == "" {
			label = AttachmentDisplayName(name, kind, seen[kind], m)
		}
		isFolder := kind == AttachmentKindFolder
		bodiless := !isFolder && (ref.Bodiless || ref.ImageOnly || looksBodilessInRawText(rawText, name))
		files = append(files, SentAttachment{
			Key:        fmt.Sprintf("file-%d-%s", idx, name),
			Name:       name,
			Label:      label,
			Kind:       kind,
			Path:       srcPath,
			IsFolder:   isFolder,
			Bodiless:   bodiless,
			ImageIndex: -1,
		})
	}
	return files
}

func looksBodilessInRawText(rawText, name string) bool {
	if rawText == "" || name == "" {
		return false
	}
	if !strings.Contains(rawText, "contents not included]") && !strings.Contains(rawText, "needs OCR]") {
		return false
	}
	for rest := rawText; rest != ""; {
		var line string
		if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
			line = rest[:nl]
			rest = rest[nl+1:]
		} else {
			line = rest
			rest = ""
		}
		trimmed := strings.TrimSpace(line)
		if (strings.HasPrefix(trimmed, "[Attached ") || strings.HasPrefix(trimmed, "[Attachment ")) &&
			(strings.HasSuffix(trimmed, "contents not included]") || strings.HasSuffix(trimmed, "needs OCR]")) &&
			containsColonName(trimmed, name) {
			return true
		}
	}
	return false
}

func containsColonName(line, name string) bool {
	for start := 0; start < len(line); {
		idx := strings.Index(line[start:], ": ")
		if idx < 0 {
			return false
		}
		after := start + idx + 2
		if strings.HasPrefix(line[after:], name) {
			return true
		}
		start = after
	}
	return false
}

// SplitUserBubbleText 按附件清单扫描用户正文中的【label】占位符：
// 命中至少一枚时返回切分后的片段与 true；未命中（含普通中文【…】标点）返回 nil, false。
func SplitUserBubbleText(spoken string, files []SentAttachment) ([]SentTextSegment, bool) {
	return SplitUserBubbleTextWithSessions(spoken, files, nil, nil)
}

// SplitUserBubbleTextWithSessions 统一扫描用户正文中的【label】附件占位符与合法 @session:<id> 引用，
// 按出现顺序合并为非重叠的文本与内联芯片片段；无有效芯片命中时返回 nil, false。
func SplitUserBubbleTextWithSessions(
	spoken string,
	files []SentAttachment,
	resolveSession SessionRefResolver,
	fallbackTitles map[string]string,
) ([]SentTextSegment, bool) {
	if spoken == "" {
		return nil, false
	}
	hasAttCand := len(files) > 0 && strings.Contains(spoken, "【")
	hasSessCand := strings.Contains(spoken, "@session:") && (resolveSession != nil || len(fallbackTitles) > 0)
	if !hasAttCand && !hasSessCand {
		return nil, false
	}

	type bubbleHit struct {
		start   int
		end     int
		file    *SentAttachment
		session *SentSessionRef
	}
	var hits []bubbleHit

	if hasAttCand {
		chips := make([]richinput.InlineChip, len(files))
		for i, f := range files {
			chips[i] = richinput.InlineChip{
				ID:    strconv.Itoa(i),
				Label: f.Label,
			}
		}
		for _, hit := range richinput.ScanChipPlaceholders(spoken, chips) {
			idx, err := strconv.Atoi(hit.Chip.ID)
			if err == nil && idx >= 0 && idx < len(files) {
				f := files[idx]
				hits = append(hits, bubbleHit{start: hit.Start, end: hit.End, file: &f})
			}
		}
	}

	if hasSessCand {
		for _, sp := range FindSessionMentionSpans(spoken) {
			title := ""
			exists := false
			if resolveSession != nil {
				if liveTitle, ok := resolveSession(sp.SessionID); ok {
					title = strings.TrimSpace(liveTitle)
					exists = true
				}
			}
			if title == "" && len(fallbackTitles) > 0 {
				title = strings.TrimSpace(fallbackTitles[sp.SessionID])
			}
			if !exists && title == "" {
				continue
			}
			if title == "" {
				title = sp.SessionID
			}
			ref := SentSessionRef{SessionID: sp.SessionID, Title: title, Exists: exists}
			hits = append(hits, bubbleHit{start: sp.Start, end: sp.End, session: &ref})
		}
	}

	if len(hits) == 0 {
		return nil, false
	}
	slices.SortFunc(hits, func(a, b bubbleHit) int {
		if a.start != b.start {
			return a.start - b.start
		}
		return a.end - b.end
	})

	segs := make([]SentTextSegment, 0, len(hits)*2+1)
	cursor := 0
	for _, hit := range hits {
		if hit.start < cursor {
			continue
		}
		if hit.start > cursor {
			segs = append(segs, SentTextSegment{Text: spoken[cursor:hit.start]})
		}
		segs = append(segs, SentTextSegment{File: hit.file, Session: hit.session})
		cursor = hit.end
	}
	if cursor < len(spoken) {
		segs = append(segs, SentTextSegment{Text: spoken[cursor:]})
	}
	return segs, true
}

// StripInlineAttachmentBlocks 剥离拼装进消息头部的附件围栏块与路径提示头（保留前置 > 引文块，
// 并同时兼容 MyGo 版与旧版 Electron 历史记录格式），还原用户原始输入正文。
func StripInlineAttachmentBlocks(msgText string) string {
	rem := strings.TrimSpace(msgText)
	var leadingQuotes []string
	for {
		rem = strings.TrimLeft(rem, "\n")
		// 收集位于附件块前的 > 引文块，确保引文不阻断后续附件块剥离且还原时不丢引文。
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
		if _, _, tail, ok := ParseLeadingAttachmentFence(rem); ok {
			rem = stripLeadingTruncationNote(strings.TrimLeft(tail, "\n"))
			continue
		}
		if tail, ok := stripLeadingElectronAttachmentBlock(rem); ok {
			rem = tail
			continue
		}
		if isSingleLineAttachmentStub(rem) {
			rem = dropFirstLine(rem)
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

func isSingleLineAttachmentStub(s string) bool {
	if strings.HasPrefix(s, "[Attached folder: ") ||
		strings.HasPrefix(s, "[Attached PDF: ") ||
		strings.HasPrefix(s, "[Attached file: ") {
		return true
	}
	return hasNumberedAttachmentPrefix(s, "[Attachment ")
}

func hasNumberedAttachmentPrefix(s, prefix string) bool {
	if !strings.HasPrefix(s, prefix) {
		return false
	}
	rest := s[len(prefix):]
	digits := 0
	for digits < len(rest) && rest[digits] >= '0' && rest[digits] <= '9' {
		digits++
	}
	if digits == 0 || digits >= len(rest) {
		return false
	}
	tail := rest[digits:]
	return strings.HasPrefix(tail, " of ") || strings.HasPrefix(tail, ":") || strings.HasPrefix(tail, ",")
}

func dropFirstLine(s string) string {
	if nl := strings.IndexByte(s, '\n'); nl >= 0 {
		return s[nl+1:]
	}
	return ""
}

func stripLeadingTruncationNote(s string) string {
	if strings.HasPrefix(s, "[only the first ") {
		return dropFirstLine(s)
	}
	return s
}

// ParseLeadingAttachmentFence 解析开头的动态反引号附件块，返回完整标题行、正文和闭合围栏后的原文。
func ParseLeadingAttachmentFence(text string) (header, body, tail string, ok bool) {
	width := 0
	for width < len(text) && text[width] == '`' {
		width++
	}
	if width < 3 || !strings.HasPrefix(text[width:], "text\n// 附件：") {
		return "", "", "", false
	}
	header, rest, ok := strings.Cut(text[width+len("text\n"):], "\n")
	if !ok {
		return "", "", "", false
	}
	body, tail, ok = findClosingFence(rest, text[:width])
	return header, body, tail, ok
}

func stripLeadingElectronAttachmentBlock(s string) (tail string, ok bool) {
	if !strings.HasPrefix(s, "### Attached file: ") &&
		!strings.HasPrefix(s, "### Attached folder: ") &&
		!hasNumberedAttachmentPrefix(s, "### Attachment ") {
		return "", false
	}
	afterHdr := dropFirstLine(s)
	// 紧跟代码围栏则是 Electron 文本附件块；否则为图片标签行（### Attachment 1 of 2, image ...）。
	if strings.HasPrefix(afterHdr, "```") {
		i := 0
		for i < len(afterHdr) && afterHdr[i] == '`' {
			i++
		}
		fence := afterHdr[:i]
		bodyStart := dropFirstLine(afterHdr)
		if _, rest, closed := findClosingFence(bodyStart, fence); closed {
			return stripLeadingTruncationNote(strings.TrimLeft(rest, "\n")), true
		}
		return "", false
	}
	return afterHdr, true
}

func findClosingFence(bodyStart, fence string) (body, tail string, ok bool) {
	closeMarker := "\n" + fence
	searchPos := 0
	for {
		rel := strings.Index(bodyStart[searchPos:], closeMarker)
		if rel < 0 {
			return "", "", false
		}
		idx := searchPos + rel
		afterClose := bodyStart[idx+len(closeMarker):]
		if afterClose == "" || afterClose[0] == '\n' {
			return bodyStart[:idx], afterClose, true
		}
		searchPos = idx + 1
	}
}
