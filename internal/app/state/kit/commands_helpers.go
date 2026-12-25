// commands_helpers.go 提供跨对话输入框、设置命令页与独立会话窗口复用的无状态斜杠命令展示、参数提示及流式 JSON 提取。
package kit

import (
	"encoding/json"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"plume/internal/core/commands"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/richinput"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// BuiltinCommandEntries 返回应用内置的斜杠命令条目清单（唯一事实源）。
func BuiltinCommandEntries(m locales.Messages) []commands.Entry {
	return []commands.Entry{
		{
			Name:        "clear",
			Description: m.CmdClearDesc(),
			Action:      commands.ActionClear,
		},
		{
			Name:        "commands",
			Description: m.CmdManageDesc(),
			Action:      commands.ActionManage,
		},
		{
			Name:         "compact",
			Description:  m.CompactSlashDesc(),
			ArgumentHint: m.CompactArgHint(),
			Action:       commands.ActionCompact,
		},
		{
			Name:         "plan",
			Description:  m.PlanSlashDesc(),
			ArgumentHint: m.PlanArgHint(),
			Action:       commands.ActionPlan,
		},
	}
}

// CommandSourceLabel 根据作用域与来源规范返回 4 种精准来源标签。
func CommandSourceLabel(m locales.Messages, scope commands.Scope, origin commands.Origin) string {
	switch {
	case origin == commands.OriginClaude && scope == commands.ScopeWorkspace:
		return m.CmdSourceClaudeProject()
	case origin == commands.OriginClaude:
		return m.CmdSourceClaudePersonal()
	case scope == commands.ScopeWorkspace:
		return m.CmdSourceProject()
	default:
		return m.CmdSourcePersonal()
	}
}

// SlashCommandEntries 将内置命令与磁盘命令合并去重，生成统一候选条目列表。
func SlashCommandEntries(m locales.Messages, disk []commands.DiskCommand) []commands.Entry {
	diskEntries := make([]commands.Entry, 0, len(disk))
	for i := range disk {
		cmd := disk[i]
		diskCopy := cmd
		diskEntries = append(diskEntries, commands.Entry{
			Name:         cmd.Name,
			Description:  cmd.Description,
			ArgumentHint: cmd.ArgumentHint,
			Source:       CommandSourceLabel(m, cmd.Scope, cmd.Origin),
			Action:       commands.ActionNone,
			Disk:         &diskCopy,
		})
	}
	return commands.DedupeEntries(BuiltinCommandEntries(m), diskEntries)
}

// EngineSlashCommandSpec 描述待合并进斜杠命令补全菜单的单条外部引擎命令元数据。
type EngineSlashCommandSpec struct {
	Name         string
	Description  string
	ArgumentHint string
}

// MergeEngineSlashCommands 将外部引擎暴露的斜杠命令追加至已有候选列表之后。
// 自动规范化命令名、按小写去重，并始终跳过空名称及内置/已有重名条目（特别是 clear/commands/compact/plan）。
func MergeEngineSlashCommands(base []commands.Entry, engineLabel string, extra []EngineSlashCommandSpec) []commands.Entry {
	if len(extra) == 0 {
		return base
	}
	source := strings.TrimSpace(engineLabel)
	if source == "" {
		source = "engine"
	}
	out := make([]commands.Entry, len(base), len(base)+len(extra))
	copy(out, base)
	seen := map[string]struct{}{
		"clear":    {},
		"commands": {},
		"compact":  {},
		"plan":     {},
	}
	for _, e := range base {
		if key := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(e.Name), "/")); key != "" {
			seen[key] = struct{}{}
		}
	}
	for _, spec := range extra {
		name := strings.TrimPrefix(strings.TrimSpace(spec.Name), "/")
		key := strings.ToLower(name)
		if key == "" {
			continue
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, commands.Entry{
			Name:         name,
			Description:  strings.TrimSpace(spec.Description),
			ArgumentHint: strings.TrimSpace(spec.ArgumentHint),
			Source:       source,
			Action:       commands.ActionNone,
		})
	}
	return out
}

// IsLocalBuiltinSlashCommand 判断原始输入是否为无需模型即可执行的内置斜杠命令（/clear、/commands 或无参 /plan）。
func IsLocalBuiltinSlashCommand(text string) bool {
	inv, ok := commands.ParseInvocation(strings.TrimSpace(text))
	if !ok || inv.Trigger != '/' {
		return false
	}
	return inv.Name == "clear" || inv.Name == "commands" || (inv.Name == "plan" && strings.TrimSpace(inv.Rest) == "")
}

// IsOfflineExecutableCommand 判断原始输入是否为离线即可触发的本地命令（/clear、/commands、/compact 与 @compact）。
func IsOfflineExecutableCommand(text string) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return false
	}
	if IsLocalBuiltinSlashCommand(trimmed) {
		return true
	}
	if inv, ok := commands.ParseInvocation(trimmed); ok && inv.Trigger == '/' && inv.Name == "compact" {
		return true
	}
	_, ok := commands.ParseAtCompactCommand(trimmed)
	return ok
}

// ResolveCommandArgHint 在输入行首已构成无参数 /命令且匹配命令声明了 argument-hint 时返回提示信息。
func ResolveCommandArgHint(m locales.Messages, raw string, cmds []commands.DiskCommand) (invName, cmdName, argHint string, hasHint bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", "", false
	}
	inv, ok := commands.ParseInvocation(trimmed)
	if !ok || inv.Trigger != '/' || inv.Rest != "" {
		return "", "", "", false
	}
	entries := SlashCommandEntries(m, cmds)
	entry, found := commands.ResolveEntry(entries, inv.Name)
	if !found {
		return inv.Name, "", "", false
	}
	return inv.Name, entry.Name, entry.ArgumentHint, entry.ArgumentHint != ""
}

// BuildCommandArgHintRow 渲染输入框上方轻提示行（/命令 + argument-hint）。
func BuildCommandArgHintRow(key string, padX float32, name, hint string) {
	inkFaint := theme.Color(func(cur theme.Palette) s.Color { return cur.InkFaint })
	ui.Row().Key(key).Style(s.Width(s.Fill), s.Padding(0, padX, 6, padX), s.Gap(6), s.Align(s.Center)).Children(func() {
		ui.Icon(icons.SquareTerminal).Style(s.Width(12), s.Height(12), s.TextColor(inkFaint), s.NoShrink(true))
		ui.Text("/"+name+" "+hint).Style(s.Font("monospace"), s.FontSize(12), s.TextColor(inkFaint), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
	})
}

func isComposerTokenNameByte(b byte) bool {
	return (b >= 'a' && b <= 'z') ||
		(b >= 'A' && b <= 'Z') ||
		(b >= '0' && b <= '9') ||
		b == ':' || b == '_' || b == '-'
}

func hasSkillNameIgnoreCase(skillNames []string, name string) bool {
	for _, s := range skillNames {
		if strings.EqualFold(s, name) {
			return true
		}
	}
	return false
}

func isSkillTokenRightBoundary(r rune) bool {
	return unicode.IsSpace(r) || strings.ContainsRune(",.!?;:，。！？；：、)）】」』", r)
}

// MatchComposerCommandTokens 扫描段落内的已注册行首 /命令与 $技能高亮区间（按 UTF-8 字节偏移）。
// 代码块直接跳过；行内代码 span 的跳过由 richinput.ApplyTokenSpans 统一负责。
func MatchComposerCommandTokens(
	m locales.Messages,
	cmds []commands.DiskCommand,
	skillNames []string,
	paraIndex int,
	style richtext.ParagraphStyle,
	text string,
) []richinput.TokenSpan {
	entries := SlashCommandEntries(m, cmds)
	slashNames := make([]string, 0, len(entries))
	for _, e := range entries {
		slashNames = append(slashNames, e.Name)
	}
	return MatchComposerTokens(slashNames, skillNames, paraIndex, style, text)
}

// MatchComposerTokens 按完整的已注册 /命令名集合（内置、磁盘、插件、外部引擎、MCP）与 $触发名集合（技能与插件命令），
// 扫描段落内应以 TokenCommand 着色的 UTF-8 字节区间（支持精确匹配与磁盘命令唯一末段匹配）。
func MatchComposerTokens(
	slashNames []string,
	dollarNames []string,
	paraIndex int,
	style richtext.ParagraphStyle,
	text string,
) []richinput.TokenSpan {
	if style.CodeBlock || text == "" {
		return nil
	}
	var out []richinput.TokenSpan
	headMatchedStart := -1

	if paraIndex == 0 && style.Heading == 0 && style.List == richtext.NoList && !style.Quote && style.Indent == 0 {
		leadStart := 0
		for leadStart < len(text) {
			r, size := utf8.DecodeRuneInString(text[leadStart:])
			if !unicode.IsSpace(r) {
				break
			}
			leadStart += size
		}
		if leadStart < len(text) {
			if inv, ok := commands.ParseInvocation(text[leadStart:]); ok {
				matched := false
				switch inv.Trigger {
				case '/':
					matched = hasSlashCommandName(slashNames, inv.Name)
				case '$':
					matched = hasSkillNameIgnoreCase(dollarNames, inv.Name)
				}
				if matched {
					headMatchedStart = leadStart
					out = append(out, richinput.TokenSpan{
						StartByte: leadStart,
						EndByte:   leadStart + 1 + len(inv.Name),
						Kind:      richinput.TokenCommand,
					})
				}
			}
		}
	}

	if len(dollarNames) == 0 || !strings.ContainsRune(text, '$') {
		return out
	}

	for i := 0; i < len(text); {
		if text[i] != '$' {
			_, size := utf8.DecodeRuneInString(text[i:])
			i += size
			continue
		}
		if i > 0 {
			prev, _ := utf8.DecodeLastRuneInString(text[:i])
			if !unicode.IsSpace(prev) {
				i++
				continue
			}
		}
		j := i + 1
		for j < len(text) && isComposerTokenNameByte(text[j]) {
			j++
		}
		if j == i+1 {
			i = j
			continue
		}
		if i == headMatchedStart {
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
		if hasSkillNameIgnoreCase(dollarNames, text[i+1:j]) {
			out = append(out, richinput.TokenSpan{
				StartByte: i,
				EndByte:   j,
				Kind:      richinput.TokenCommand,
			})
		}
		i = j
	}
	return out
}

func hasSlashCommandName(names []string, query string) bool {
	if query == "" || len(names) == 0 {
		return false
	}
	q := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(query), "/"))
	suffixHits := 0
	for _, raw := range names {
		cand := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(raw), "/"))
		if cand == "" {
			continue
		}
		if cand == q {
			return true
		}
		if !strings.ContainsRune(q, ':') && strings.HasSuffix(cand, ":"+q) {
			suffixHits++
		}
	}
	return suffixHits == 1
}

// ContextSegmentColor 返回上下文用量多色分段条、图例与缓存复用条共享的主题语义色（委托给 theme 唯一事实源）。
func ContextSegmentColor(key string, p theme.Palette) s.Color {
	return theme.ContextSegmentColor(key, p)
}

// ExtractStreamedJSONString 在不完整流式 JSON 中轻量提取指定 key 的已闭合字符串值，正确解码 \uXXXX（含代理对）并安全裁掉尾部残缺转义。
func ExtractStreamedJSONString(partial, key string) string {
	return extractJSONStringField(partial, key, true)
}

// ExtractPartialJSONString 在不完整流式 JSON 中提取指定 key 的已写出字符串前缀（未闭合时同样解码 \uXXXX 并安全截断残缺转义）。
func ExtractPartialJSONString(partial, key string) string {
	return extractJSONStringField(partial, key, false)
}

func precededByOddBackslashes(s string, pos int) bool {
	n := 0
	for i := pos - 1; i >= 0 && s[i] == '\\'; i-- {
		n++
	}
	return n%2 == 1
}

func trimTrailingIncompleteJSONEscape(s string) string {
	if idx := strings.LastIndex(s, `\u`); idx >= 0 && len(s)-idx < 6 && !precededByOddBackslashes(s, idx) {
		if _, err := strconv.ParseUint(s[idx+2:], 16, 16); err == nil || idx+2 == len(s) {
			s = s[:idx]
		}
	}
	if len(s) > 0 && s[len(s)-1] == '\\' && !precededByOddBackslashes(s, len(s)-1) {
		s = s[:len(s)-1]
	}
	if len(s) >= 6 && s[len(s)-6] == '\\' && s[len(s)-5] == 'u' && !precededByOddBackslashes(s, len(s)-6) {
		if v, err := strconv.ParseUint(s[len(s)-4:], 16, 16); err == nil && v >= 0xD800 && v <= 0xDBFF {
			s = s[:len(s)-6]
		}
	}
	return s
}

func extractJSONStringField(raw, key string, requireClosed bool) string {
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
		body, end, closed := rest[1:], len(rest)-1, false
		for i := 0; i < len(body); i++ {
			if body[i] == '\\' {
				i++
			} else if body[i] == '"' {
				end, closed = i, true
				break
			}
		}
		if !closed && requireClosed {
			return ""
		}
		return decodePartialJSONString(body[:end])
	}
	return ""
}

func decodePartialJSONString(body string) string {
	chunk := trimTrailingIncompleteJSONEscape(body)
	if chunk == "" {
		return ""
	}
	var decoded string
	if err := json.Unmarshal([]byte(`"`+chunk+`"`), &decoded); err == nil {
		return decoded
	}
	var out strings.Builder
	out.Grow(len(chunk))
	for i := 0; i < len(chunk); i++ {
		if chunk[i] != '\\' || i+1 >= len(chunk) {
			out.WriteByte(chunk[i])
			continue
		}
		i++
		switch ch := chunk[i]; ch {
		case 'n', 't', 'r', 'b', 'f', '"', '\\', '/':
			out.WriteByte(map[byte]byte{'n': '\n', 't': '\t', 'r': '\r', 'b': '\b', 'f': '\f', '"': '"', '\\': '\\', '/': '/'}[ch])
		case 'u':
			if i+4 < len(chunk) {
				if v1, err := strconv.ParseUint(chunk[i+1:i+5], 16, 16); err == nil {
					r1 := rune(v1)
					i += 4
					if r1 >= 0xD800 && r1 <= 0xDBFF && i+6 < len(chunk) && chunk[i+1] == '\\' && chunk[i+2] == 'u' {
						if v2, err2 := strconv.ParseUint(chunk[i+3:i+7], 16, 16); err2 == nil && v2 >= 0xDC00 && v2 <= 0xDFFF {
							out.WriteRune(utf16.DecodeRune(r1, rune(v2)))
							i += 6
							continue
						}
					}
					out.WriteRune(r1)
					continue
				}
			}
			out.WriteString(`\u`)
		default:
			out.WriteByte(ch)
		}
	}
	return out.String()
}
