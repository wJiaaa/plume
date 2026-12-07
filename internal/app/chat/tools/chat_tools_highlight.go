// chat_tools_highlight.go 提供轻量 Shell 与 JSON 语法高亮分词器。
package tools

import (
	"net/url"
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state"
	"plume/internal/core/agent"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// tokenizeShellSpans 对齐旧 Plume detail/tokens.ts tokenizeShell：对命令名、flag、字符串、变量、运算符和注释做词法着色。
func tokenizeShellSpans(cmd, fontFamily string, size float32, ct *editor.Theme, p theme.Palette) []ui.Span {
	colOf := func(kind editor.TokenKind, fallback ui.Color) ui.Color {
		if ct != nil && ct.Tokens[kind].Color.A > 0 {
			return ct.Tokens[kind].Color
		}
		return fallback
	}
	colCmd := colOf(editor.TokenFunction, p.Ink)
	colFlag := colOf(editor.TokenProperty, p.InkMuted)
	colStr := colOf(editor.TokenString, p.Ok)
	colVar := colOf(editor.TokenVariable, p.Accent)
	colOp := colOf(editor.TokenOperator, p.Violet)
	colNum := colOf(editor.TokenNumber, p.Accent)
	colCmt := colOf(editor.TokenComment, p.InkFaint)
	colPlain := p.Ink

	var out []ui.Span
	emit := func(text string, col ui.Color) {
		if text == "" {
			return
		}
		out = append(out, ui.Span{Text: text, Font: fontFamily, Size: size, Color: col})
	}

	atCmdStart := true
	n := len(cmd)
	for i := 0; i < n; {
		ch := cmd[i]
		// 空白
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
			j := i + 1
			for j < n && (cmd[j] == ' ' || cmd[j] == '\t' || cmd[j] == '\r' || cmd[j] == '\n') {
				if cmd[j] == '\n' {
					atCmdStart = true
				}
				j++
			}
			if ch == '\n' {
				atCmdStart = true
			}
			emit(cmd[i:j], colPlain)
			i = j
			continue
		}
		// 注释
		if ch == '#' && (i == 0 || cmd[i-1] == ' ' || cmd[i-1] == '\t' || cmd[i-1] == '\n') {
			j := i + 1
			for j < n && cmd[j] != '\n' {
				j++
			}
			emit(cmd[i:j], colCmt)
			i = j
			continue
		}
		// 字符串
		if ch == '\'' || ch == '"' {
			quote := ch
			j := i + 1
			for j < n {
				if quote == '"' && cmd[j] == '\\' && j+1 < n {
					j += 2
					continue
				}
				if cmd[j] == quote {
					j++
					break
				}
				j++
			}
			emit(cmd[i:j], colStr)
			atCmdStart = false
			i = j
			continue
		}
		// 运算符
		if ch == '|' || ch == '&' || ch == ';' || ch == '>' || ch == '<' {
			j := i + 1
			if j < n && (cmd[j] == ch || (ch == '>' && cmd[j] == '&')) {
				j++
			}
			emit(cmd[i:j], colOp)
			if ch == '|' || ch == '&' || ch == ';' {
				atCmdStart = true
			}
			i = j
			continue
		}
		// 环境变量 $VAR / ${VAR}
		if ch == '$' {
			j := i + 1
			if j < n && cmd[j] == '{' {
				for j < n && cmd[j] != '}' {
					j++
				}
				if j < n {
					j++
				}
			} else {
				for j < n && (cmd[j] == '_' || unicode.IsLetter(rune(cmd[j])) || unicode.IsDigit(rune(cmd[j]))) {
					j++
				}
			}
			emit(cmd[i:j], colVar)
			atCmdStart = false
			i = j
			continue
		}
		// 常规词
		j := i + 1
		for j < n && !strings.ContainsRune(" \t\r\n|&;><'\"#", rune(cmd[j])) {
			j++
		}
		word := cmd[i:j]
		switch {
		case atCmdStart && !agent.IsShellEnvAssign(word):
			emit(word, colCmd)
			atCmdStart = false
		case strings.HasPrefix(word, "-"):
			emit(word, colFlag)
		case isAllDigits(word):
			emit(word, colNum)
		default:
			emit(word, colPlain)
			if !agent.IsShellEnvAssign(word) {
				atCmdStart = false
			}
		}
		i = j
	}
	return out
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// tokenizeJSONSpans 对齐旧 Plume detail/tokens.ts tokenizeJson：对 JSON key/string/number/keyword/标点着色。
func tokenizeJSONSpans(src, fontFamily string, size float32, ct *editor.Theme, p theme.Palette) []ui.Span {
	colOf := func(kind editor.TokenKind, fallback ui.Color) ui.Color {
		if ct != nil && ct.Tokens[kind].Color.A > 0 {
			return ct.Tokens[kind].Color
		}
		return fallback
	}
	colKey := colOf(editor.TokenProperty, p.Accent)
	colStr := colOf(editor.TokenString, p.Ok)
	colNum := colOf(editor.TokenNumber, p.Accent)
	colKw := colOf(editor.TokenKeyword, p.Violet)
	colPunc := colOf(editor.TokenPunctuation, p.InkFaint)

	var out []ui.Span
	emit := func(text string, col ui.Color) {
		if text == "" {
			return
		}
		out = append(out, ui.Span{Text: text, Font: fontFamily, Size: size, Color: col})
	}
	n := len(src)
	for i := 0; i < n; {
		ch := src[i]
		if ch == '"' {
			j := i + 1
			for j < n {
				if src[j] == '\\' && j+1 < n {
					j += 2
					continue
				}
				if src[j] == '"' {
					j++
					break
				}
				j++
			}
			k := j
			for k < n && (src[k] == ' ' || src[k] == '\t') {
				k++
			}
			if k < n && src[k] == ':' {
				emit(src[i:j], colKey)
			} else {
				emit(src[i:j], colStr)
			}
			i = j
			continue
		}
		if (ch >= '0' && ch <= '9') || (ch == '-' && i+1 < n && src[i+1] >= '0' && src[i+1] <= '9') {
			j := i + 1
			for j < n && strings.ContainsRune("0123456789.eE+-", rune(src[j])) {
				j++
			}
			emit(src[i:j], colNum)
			i = j
			continue
		}
		if strings.HasPrefix(src[i:], "true") {
			emit("true", colKw)
			i += 4
			continue
		}
		if strings.HasPrefix(src[i:], "false") {
			emit("false", colKw)
			i += 5
			continue
		}
		if strings.HasPrefix(src[i:], "null") {
			emit("null", colKw)
			i += 4
			continue
		}
		if strings.ContainsRune("{}[]:,", rune(ch)) {
			emit(src[i:i+1], colPunc)
			i++
			continue
		}
		j := i + 1
		for j < n && !strings.ContainsRune("\"{}[]:,-0123456789tfn", rune(src[j])) {
			j++
		}
		emit(src[i:j], p.InkMuted)
		i = j
	}
	return out
}

// extractURLsFromText 从工具参数或返回结果中轻量扫描去重的 http(s) URL（上限 limit 条）。
func extractURLsFromText(text string, limit int) []string {
	if text == "" || limit <= 0 {
		return nil
	}
	var urls []string
	seen := map[string]bool{}
	rest := text
	for len(urls) < limit {
		idx := strings.Index(rest, "https://")
		if alt := strings.Index(rest, "http://"); alt >= 0 && (idx < 0 || alt < idx) {
			idx = alt
		}
		if idx < 0 {
			break
		}
		rest = rest[idx:]
		end := 0
		for end < len(rest) {
			ch := rest[end]
			if ch <= ' ' || strings.ContainsRune(`"'<>()[]{}`, rune(ch)) {
				break
			}
			end++
		}
		raw := strings.TrimRight(rest[:end], ".,;:!?")
		rest = rest[end:]
		if u, err := url.Parse(raw); err == nil && u.Host != "" && !seen[raw] {
			seen[raw] = true
			urls = append(urls, raw)
		}
	}
	return urls
}

// ToolCallColoredBadge 返回单条工具调用对应的多色官方品牌/语义图标。
func ToolCallColoredBadge(tc *state.ToolCallEntry) *icons.BrandBadge {
	if tc == nil {
		return icons.BadgeSearch
	}
	args := tc.EnsureParsedArgs()
	raw := tc.EffectiveInput()
	hint := strings.Join([]string{
		ExtractToolJSONString(raw, "url"),
		ExtractToolJSONString(raw, "query"),
		tc.Summary,
	}, " ")
	if urls := extractURLsFromText(tc.Result, 1); len(urls) > 0 {
		hint += " " + urls[0]
	}
	return icons.ResolveColoredToolBadge(tc.Name, args.Path, args.Command, hint)
}

// CollectGroupBrandBadges 从整组工具调用提取去重的彩色官方品牌图标（具体品牌优先，最多返回 maxCount 枚）。
func CollectGroupBrandBadges(calls []*state.ToolCallEntry, maxCount int) []*icons.BrandBadge {
	if maxCount <= 0 {
		maxCount = 4
	}
	var specific, generic []*icons.BrandBadge
	seen := map[string]bool{}
	push := func(b *icons.BrandBadge) {
		if b == nil || seen[b.ID] {
			return
		}
		seen[b.ID] = true
		switch b.ID {
		case "web", "search", "file-code":
			generic = append(generic, b)
		default:
			specific = append(specific, b)
		}
	}
	for _, tc := range calls {
		if tc == nil {
			continue
		}
		raw := tc.EffectiveInput()
		if u := ExtractToolJSONString(raw, "url"); u != "" {
			push(icons.ResolveBrandBadgeForHost(u))
		}
		for _, u := range extractURLsFromText(tc.Result, 4) {
			push(icons.ResolveBrandBadgeForHost(u))
		}
		push(ToolCallColoredBadge(tc))
	}
	out := append(specific, generic...)
	if len(out) > maxCount {
		return out[:maxCount]
	}
	return out
}

// renderColoredBadge 按 DarkMix 连续插值使用 ui.Image 渲染原色多色官方 SVG（绝不用 ui.Icon 避免单色蒙版糊黑）。
func renderColoredBadge(c *ui.Context, b *icons.BrandBadge, size, darkMix float32) {
	if b == nil {
		return
	}
	if b.Dark == nil || b.Dark == b.Light {
		if b.Light != nil {
			ui.Image(c, b.Light).Size(size, size).Fit(ui.Contain).Shrink(0)
		}
		return
	}
	ui.Box(c).Size(size, size).Shrink(0).Children(func() {
		if b.Light != nil && darkMix < 0.999 {
			ui.Image(c, b.Light).Absolute().Fill().Fit(ui.Contain).Opacity(1 - darkMix)
		}
		if b.Dark != nil && darkMix > 0.001 {
			ui.Image(c, b.Dark).Absolute().Fill().Fit(ui.Contain).Opacity(darkMix)
		}
	})
}

// renderBrandBadgeCluster 渲染工具胶囊内聚合微叠的彩色官方品牌图标组（带底色外环隔离叠层）。
func renderBrandBadgeCluster(c *ui.Context, badges []*icons.BrandBadge, chipBg ui.Color, darkMix float32) {
	if len(badges) == 0 {
		return
	}
	ui.Row(c).AlignItems(ui.Center).Shrink(0).Children(func() {
		for idx, b := range badges {
			slot := ui.Box(c).Size(17, 17).Radius(8.5).Background(chipBg).Border(1.2, chipBg).Center().Shrink(0)
			if idx > 0 {
				slot.Margin(0, 0, 0, -4)
			}
			slot.Children(func() {
				renderColoredBadge(c, b, 15, darkMix)
			})
		}
	})
}

// countDistinctWebSources 统计工具组命中的去重网页来源链接数量，供胶囊右侧「N 个来源」展示。
func countDistinctWebSources(calls []*state.ToolCallEntry) int {
	seen := map[string]bool{}
	for _, tc := range calls {
		if tc == nil {
			continue
		}
		if u := ExtractToolJSONString(tc.EffectiveInput(), "url"); u != "" {
			seen[u] = true
		}
		for _, u := range extractURLsFromText(tc.Result, 8) {
			seen[u] = true
		}
	}
	return len(seen)
}
