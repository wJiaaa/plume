// sent_tokens.go 提供已发用户消息中的 $skill、@文件/目录、@成员/插件提及、行首 /命令与可读预览纯扫描函数。
package kit

import (
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"plume/internal/core/commands"
)

// SentSkillRef 描述已发用户消息中命中的单个 $skill 技能引用元数据。
type SentSkillRef struct {
	Name string
	Path string
}

// SkillMentionSpan 描述文本段中命中的单个 $skill 字节区间与技能元数据。
type SkillMentionSpan struct {
	Start int
	End   int
	Skill SentSkillRef
}

// AtMentionSpan 描述文本段中除 @session:<id> 外的单个 @ 提及字节区间与解包后的目标值。
type AtMentionSpan struct {
	Start  int
	End    int
	Raw    string
	Target string
	Quoted bool
}

// ExtractReferencedSkills 从已发送消息末尾的 <referenced_skills> 块提取小写技能名到技能元数据的映射，
// 用于在切换工作区或卸载技能后仍能在历史气泡中还原已命中的技能芯片，避免误伤普通 $ 变量。
func ExtractReferencedSkills(rawText string) map[string]SentSkillRef {
	if !strings.Contains(rawText, "<referenced_skills>") {
		return nil
	}
	const openTag, closeTag = "<referenced_skills>", "</referenced_skills>"
	openIdx := strings.LastIndex(rawText, openTag)
	if openIdx < 0 {
		return nil
	}
	closeRel := strings.Index(rawText[openIdx+len(openTag):], closeTag)
	if closeRel < 0 {
		return nil
	}
	inner := rawText[openIdx+len(openTag) : openIdx+len(openTag)+closeRel]
	if !isHostReferencedSkillsBody(inner) {
		return nil
	}
	var out map[string]SentSkillRef
	for _, line := range strings.Split(inner, "\n") {
		name, path, ok := parseReferencedSkillLine(strings.TrimSpace(line))
		if !ok || name == "" {
			continue
		}
		if out == nil {
			out = make(map[string]SentSkillRef, 2)
		}
		out[strings.ToLower(name)] = SentSkillRef{Name: name, Path: path}
	}
	return out
}

func parseReferencedSkillLine(line string) (name, path string, ok bool) {
	rest, found := strings.CutPrefix(line, "- 技能 `")
	if !found {
		return "", "", false
	}
	endTick := strings.IndexByte(rest, '`')
	if endTick <= 0 {
		return "", "", false
	}
	name = strings.TrimSpace(rest[:endTick])
	tail := strings.TrimSpace(rest[endTick+1:])
	if after, cut := strings.CutPrefix(tail, "："); cut {
		path = strings.TrimSpace(after)
	} else if after, cut := strings.CutPrefix(tail, ":"); cut {
		path = strings.TrimSpace(after)
	}
	return name, path, name != ""
}

// FindSkillMentionSpans 在单段普通文本中扫描匹配 match 的 $skill 词元字节区间，
// 跳过反斜杠转义（\$）与非词元边界粘连（如 foo$bar 或 $skillX）。
func FindSkillMentionSpans(text string, match func(name string) (SentSkillRef, bool)) []SkillMentionSpan {
	if match == nil || !strings.ContainsRune(text, '$') {
		return nil
	}
	var out []SkillMentionSpan
	for i := 0; i < len(text); {
		if text[i] != '$' {
			_, size := utf8.DecodeRuneInString(text[i:])
			i += size
			continue
		}
		if hasOddPrecedingBackslashes(text, i) || !validSkillMentionStart(text, i) {
			i++
			continue
		}
		j := i + 1
		for j < len(text) && isComposerTokenNameByte(text[j]) {
			j++
		}
		if j == i+1 {
			i = j
			continue
		}
		if j < len(text) {
			nextR, _ := utf8.DecodeRuneInString(text[j:])
			if !isSkillTokenRightBoundary(nextR) {
				i = j
				continue
			}
		}
		if ref, ok := match(text[i+1 : j]); ok {
			if ref.Name == "" {
				ref.Name = text[i+1 : j]
			}
			out = append(out, SkillMentionSpan{Start: i, End: j, Skill: ref})
		}
		i = j
	}
	return out
}

func validSkillMentionStart(text string, pos int) bool {
	if pos == 0 {
		return true
	}
	r, _ := utf8.DecodeLastRuneInString(text[:pos])
	return unicode.IsSpace(r) || strings.ContainsRune("([{<\"'（【「《,;:，；：、", r)
}

// FindAtMentionSpans 扫描单段普通文本中的 @path、@"path with space"、@成员 等提及词元，
// 严格跳过邮箱地址、反斜杠转义（\@）与 @session:<id> 会话引用，并裁掉未加引号词元末尾的中英文标点。
func FindAtMentionSpans(text string) []AtMentionSpan {
	if !strings.ContainsRune(text, '@') {
		return nil
	}
	var out []AtMentionSpan
	n := len(text)
	for i := 0; i < n; {
		if text[i] != '@' {
			_, size := utf8.DecodeRuneInString(text[i:])
			i += size
			continue
		}
		if hasOddPrecedingBackslashes(text, i) || !validSessionMentionBoundary(text, i) {
			i++
			continue
		}
		if strings.HasPrefix(text[i:], "@session:") {
			i += len("@session:")
			continue
		}
		j := i + 1
		if j >= n {
			break
		}
		if text[j] == '"' || text[j] == '\'' {
			quote := text[j]
			closed := -1
			for k := j + 1; k < n; {
				if text[k] == '\\' && k+1 < n {
					k += 2
					continue
				}
				if text[k] == quote {
					closed = k
					break
				}
				_, size := utf8.DecodeRuneInString(text[k:])
				k += size
			}
			if closed > j+1 {
				raw := text[i : closed+1]
				target := unescapeQuotedMention(text[j+1 : closed])
				out = append(out, AtMentionSpan{
					Start:  i,
					End:    closed + 1,
					Raw:    raw,
					Target: target,
					Quoted: true,
				})
				i = closed + 1
				continue
			}
			i = j + 1
			continue
		}
		firstR, _ := utf8.DecodeRuneInString(text[j:])
		if isAtMentionStopRune(firstR) {
			i = j
			continue
		}
		end := j
		for end < n {
			r, size := utf8.DecodeRuneInString(text[end:])
			if isAtMentionStopRune(r) {
				break
			}
			end += size
		}
		end = trimTrailingMentionPunct(text, j, end)
		if end > j {
			raw := text[i:end]
			out = append(out, AtMentionSpan{
				Start:  i,
				End:    end,
				Raw:    raw,
				Target: text[j:end],
			})
		}
		i = max(end, j)
	}
	return out
}

func isAtMentionStopRune(r rune) bool {
	return unicode.IsSpace(r) || r == '\uFFFC' || strings.ContainsRune("<>\"'`，。；：！？（）《》【】「」『』、", r)
}

func trimTrailingMentionPunct(text string, start, end int) int {
	for end > start {
		r, size := utf8.DecodeLastRuneInString(text[start:end])
		if !strings.ContainsRune(",.;:!?)]}>", r) {
			break
		}
		// 保留路径目录尾斜杠以外的多余闭合标点（已配对括号不裁剪）。
		if r == ')' && strings.Count(text[start:end], "(") >= strings.Count(text[start:end], ")") {
			break
		}
		if r == ']' && strings.Count(text[start:end], "[") >= strings.Count(text[start:end], "]") {
			break
		}
		end -= size
	}
	return end
}

func unescapeQuotedMention(s string) string {
	if !strings.ContainsRune(s, '\\') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// LooksLikeFileMentionTarget 判断未在工作区命中的 @target 是否明显属于文件路径或目录形态，
// 用于文件被删除或缺少工作区上下文时回退为灰态文件芯片而非误当普通人名提及。
func LooksLikeFileMentionTarget(target string) bool {
	t := strings.TrimSpace(target)
	if t == "" {
		return false
	}
	if strings.HasSuffix(t, "/") || strings.HasSuffix(t, `\`) || strings.ContainsAny(t, `/\`) {
		return true
	}
	ext := filepath.Ext(t)
	if len(ext) >= 2 && len(ext) <= 8 && len(t) > len(ext) {
		for _, r := range ext[1:] {
			if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')) {
				return false
			}
		}
		return true
	}
	return false
}

// FindLeadingSlashCommandSpan 检测位于消息最开头的单个 /command 词元（允许前导空白），
// 仅在符合命令词法边界（后续为空白或文本结束，排除 /usr/bin 类路径）时命中。
func FindLeadingSlashCommandSpan(text string) (start, end int, name string, ok bool) {
	lead := 0
	for lead < len(text) {
		r, size := utf8.DecodeRuneInString(text[lead:])
		if !unicode.IsSpace(r) {
			break
		}
		lead += size
	}
	if lead >= len(text) || text[lead] != '/' {
		return 0, 0, "", false
	}
	inv, matched := commands.ParseInvocation(text[lead:])
	if !matched || inv.Trigger != '/' || inv.Name == "" {
		return 0, 0, "", false
	}
	return lead, lead + 1 + len(inv.Name), inv.Name, true
}

// ResolveReadableSpokenText 返回适合队列条、问题导航与确认弹窗等纯文本预览面的可读正文：
// 先剥离附件块与宿主尾部注入块，再将 @session:<id> 替换为可读会话标题（缺失时保留原词元）。
func ResolveReadableSpokenText(rawText, displayText string, resolveSession SessionRefResolver) string {
	spoken := UserSpokenText(rawText, displayText)
	if !strings.Contains(spoken, "@session:") {
		return spoken
	}
	spans := FindSessionMentionSpans(spoken)
	if len(spans) == 0 {
		return spoken
	}
	fallback := ExtractReferencedSessionTitles(rawText)
	var b strings.Builder
	b.Grow(len(spoken))
	cursor := 0
	for _, sp := range spans {
		if sp.Start < cursor {
			continue
		}
		b.WriteString(spoken[cursor:sp.Start])
		title := ""
		if resolveSession != nil {
			if liveTitle, ok := resolveSession(sp.SessionID); ok {
				title = strings.TrimSpace(liveTitle)
			}
		}
		if title == "" && len(fallback) > 0 {
			title = strings.TrimSpace(fallback[sp.SessionID])
		}
		if title != "" {
			b.WriteByte('@')
			b.WriteString(title)
		} else {
			b.WriteString(spoken[sp.Start:sp.End])
		}
		cursor = sp.End
	}
	b.WriteString(spoken[cursor:])
	return b.String()
}
