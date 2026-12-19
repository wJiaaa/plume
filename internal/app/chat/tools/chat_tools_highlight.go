// chat_tools_highlight.go 提供工具行前的状态图标（转圈、对勾、叉、等批准的盾牌）与品牌徽章聚合渲染，并代理 Shell/JSON 高亮至 L2 codeview 分子包。
package tools

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/codeview"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func palInk(pal ui.Reader[theme.Palette]) func() s.Color {
	return theme.ColorOf(pal, func(c theme.Palette) s.Color { return c.Ink })
}
func palMuted(pal ui.Reader[theme.Palette]) func() s.Color {
	return theme.ColorOf(pal, func(c theme.Palette) s.Color { return c.InkMuted })
}
func palFaint(pal ui.Reader[theme.Palette]) func() s.Color {
	return theme.ColorOf(pal, func(c theme.Palette) s.Color { return c.InkFaint })
}
func palIcon(pal ui.Reader[theme.Palette]) func() s.Color {
	return theme.ColorOf(pal, func(c theme.Palette) s.Color { return c.Icon })
}
func palAccent(pal ui.Reader[theme.Palette]) func() s.Color {
	return theme.ColorOf(pal, func(c theme.Palette) s.Color { return c.Accent })
}
func palLineSoft(pal ui.Reader[theme.Palette]) func() s.Color {
	return theme.ColorOf(pal, func(c theme.Palette) s.Color { return c.LineSoft })
}

func isWebToolName(name string) bool { return name == "web_search" || name == "web_fetch" }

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

// ToolCallColoredBadge 返回单条工具调用对应的多色官方品牌/语义图标（全程复用 EnsureParsedArgs 缓存，零重复 JSON 反序列化）。
func ToolCallColoredBadge(tc *state.ToolCallEntry) *icons.BrandBadge {
	if tc == nil {
		return icons.BadgeSearch
	}
	args := tc.EnsureParsedArgs()
	detailURL := ""
	if isBrowserToolName(tc.Name) {
		detailURL = ExtractToolJSONString(tc.Details, "url")
	}
	hint := strings.Join([]string{args.URL, detailURL, args.Query, tc.Summary}, " ")
	if isWebToolName(tc.Name) {
		if urls := extractURLsFromText(tc.Result, 1); len(urls) > 0 {
			hint += " " + urls[0]
		}
	}
	return icons.ResolveColoredToolBadge(tc.Name, args.Path, args.Command, hint)
}

// CollectGroupBrandBadges 从整组工具调用提取去重的彩色官方品牌图标（具体品牌优先，最多返回 maxCount 枚）。
// 仅对联网工具（web_search / web_fetch）解析返回正文中的 URL，避免读取本地代码文件里的 import URL 误挂网站图标。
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
		if isBrowserToolName(tc.Name) {
			push(icons.BadgeBrowser)
		}
		if u := tc.EnsureParsedArgs().URL; u != "" {
			if b := icons.ResolveBrandBadgeForHost(u); b != nil && (!isBrowserToolName(tc.Name) || b != icons.BadgeWeb) {
				push(b)
			}
		}
		if isBrowserToolName(tc.Name) {
			if du := ExtractToolJSONString(tc.Details, "url"); du != "" {
				if b := icons.ResolveBrandBadgeForHost(du); b != nil && b != icons.BadgeWeb {
					push(b)
				}
			}
		}
		if isWebToolName(tc.Name) {
			for _, u := range extractURLsFromText(tc.Result, 4) {
				push(icons.ResolveBrandBadgeForHost(u))
			}
		}
		push(ToolCallColoredBadge(tc))
	}
	out := append(specific, generic...)
	if len(out) > maxCount {
		return out[:maxCount]
	}
	return out
}

func renderColoredBadgeReactive(b *icons.BrandBadge, size float32, pal ui.Reader[theme.Palette]) {
	if b == nil {
		return
	}
	if b.Dark == nil || b.Dark == b.Light {
		if b.Light != nil {
			ui.Image(b.Light).Fit(ui.Contain).Style(s.Width(size), s.Height(size), s.NoShrink(true))
		}
		return
	}
	ui.Box().Style(s.Width(size), s.Height(size), s.NoShrink(true)).Children(func() {
		if b.Light != nil {
			ui.Image(b.Light).Fit(ui.Contain).Style(s.Position(s.Absolute), s.Width(s.Fill), s.Height(s.Fill), ui.LiveOpacity(func() float32 { return 1 - pal.Get().DarkMix }))
		}
		if b.Dark != nil {
			ui.Image(b.Dark).Fit(ui.Contain).Style(s.Position(s.Absolute), s.Width(s.Fill), s.Height(s.Fill), ui.LiveOpacity(func() float32 { return pal.Get().DarkMix }))
		}
	})
}

func renderBrandBadgeClusterReactive(badges []*icons.BrandBadge, chipBg func() s.Color, pal ui.Reader[theme.Palette]) {
	if len(badges) == 0 {
		return
	}
	ui.Row().Style(s.Align(s.Center), s.NoShrink(true)).Children(func() {
		for idx, b := range badges {
			// 外框 18×18 配 1.5px 描边后内部可用区恰好为 15×15，与 15×15 子图标严丝合缝，
			// 避免旧 17×17 + 1.2px 描边（内空 14.6 < 15）触发垂直主轴溢出导致图标整体下沉，且偶数高度消除 0.5px 取整抖动。
			attrs := []s.Attr{
				s.Width(18), s.Height(18), s.Radius(9), s.BorderWidth(1.5), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					bg := chipBg()
					return s.Of(s.Background(bg), s.BorderColor(bg))
				}),
			}
			if idx > 0 {
				attrs = append(attrs, s.Margin(0, 0, 0, -4))
			}
			ui.Box().Style(attrs...).Children(func() { renderColoredBadgeReactive(b, 15, pal) })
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
		if u := tc.EnsureParsedArgs().URL; u != "" {
			seen[u] = true
		}
		for _, u := range extractURLsFromText(tc.Result, 8) {
			seen[u] = true
		}
	}
	return len(seen)
}

func codeviewLabelsForLocale(loc string) codeview.Labels {
	m := locales.In(loc)
	lb := codeview.Labels{
		Shell: "shell", JSON: "json", Result: "运行结果", Error: "错误输出", Directory: "目录列表", Matches: "匹配结果", Output: "输出结果",
		Copy: m.CommonCopy(), Copied: m.CommonCopied(), CopyCommand: m.ToolCopyCommand(), CopyOutput: m.ToolCopyOutput(),
		ExpandAllFmt: "展开全部（共 %d 行）", ExpandAllItemsFmt: "展开全部（共 %d 项）", Collapse: "收起",
		LinesFmt: "%d 行", ItemsFmt: "%d 项", TruncatedNotice: m.ToolOutputTruncatedNotice(),
	}
	if strings.HasPrefix(strings.ToLower(loc), "en") {
		lb.Result = "Result"
		lb.Error = "Error"
		lb.Directory = "Directory"
		lb.Matches = "Matches"
		lb.Output = "Output"
		lb.ExpandAllFmt = "Show all (%d lines)"
		lb.ExpandAllItemsFmt = "Show all (%d items)"
		lb.Collapse = "Collapse"
		lb.LinesFmt = "%d lines"
		lb.ItemsFmt = "%d items"
	}
	return lb
}

// toolGlyph 是工具行或工具组标题前的图标状态：key 是要画的图标，ok 表示已经顺利跑完（没失败、没被停、没被拒、没被拦下）。
type toolGlyph struct {
	key string
	ok  bool
}

// toolCheckHold 是工具顺利跑完后对勾停留的时长，之后换回工具自己的图标，和复制按钮的对勾停得一样久。
const toolCheckHold = action.CopyFeedbackDuration

// toolLeadingGlyph 画工具行或工具组标题前的图标。刚从转圈变成顺利跑完时先换成对勾（描一次），停 toolCheckHold 再换回工具
// 自己的图标；失败换成叉，等批准是盾牌。各状态之间缩放淡换，开了「减少动效」就直接换。行重建或从历史画出来时直接是
// 最终的图标，不闪对勾。
func toolLeadingGlyph(key string, read func() toolGlyph, toolName func() string, badge func() *icons.BrandBadge, reduced func() bool) {
	c := ui.Current()
	shown := ui.NewSignal(ui.Untrack(read).key)
	var cancel func()
	stop := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	ui.OnCleanup(stop)
	ui.Watch(read, func(next, prev toolGlyph) {
		stop()
		if prev.key == "spin" && next.ok {
			shown.Set("ok")
			cancel = c.After(toolCheckHold, func() {
				cancel = nil
				shown.Set(next.key)
			})
			return
		}
		shown.Set(next.key)
	})
	anim.GlyphSlot(key, 14, shown.Get, reduced, func(ik string, entering bool) {
		renderToolLeadingIcon(ik, entering, ui.Untrack(toolName), ui.Untrack(badge), ui.Untrack(reduced))
	})
}

func renderToolLeadingIcon(ik string, entering bool, toolName string, badge *icons.BrandBadge, reduced bool) {
	pal := theme.Reader()
	tone := func(pick func(theme.Palette) s.Color) func() s.Color { return theme.ColorOf(pal, pick) }
	switch {
	case ik == "spin":
		anim.DrawStatusSpinner(12.5, palIcon(pal), reduced)
	case ik == "ok":
		anim.DrawCheck(13.5, tone(func(cur theme.Palette) s.Color { return cur.Ok }), entering, reduced)
	case ik == "wait":
		ui.Icon(icons.Shield).Style(s.Width(13.5), s.Height(13.5), s.TextColor(tone(func(cur theme.Palette) s.Color { return cur.Warning })), s.NoShrink(true))
	case ik == "fail":
		ui.Icon(icons.XCircle).Style(s.Width(13.5), s.Height(13.5), s.TextColor(tone(func(cur theme.Palette) s.Color { return cur.Danger })), s.NoShrink(true))
	case strings.HasPrefix(ik, "badge:") && badge != nil:
		renderColoredBadgeReactive(badge, 14, pal)
	default:
		ui.Icon(ToolSemanticIcon(toolName)).Style(s.Width(13.5), s.Height(13.5), s.TextColor(palIcon(pal)), s.NoShrink(true))
	}
}

func isBrowserCallGroup(calls []*state.ToolCallEntry) bool {
	for _, tc := range calls {
		if tc != nil && isBrowserToolName(tc.Name) {
			return true
		}
	}
	return false
}

// groupLeadingIconKey 给工具组标题挑图标：等批准的那条正显示在标题上时是盾牌，组里还有在跑的是转圈，全部顺利跑完 ok 为真。
func groupLeadingIconKey(sn toolGroupSnap, headKey string) toolGlyph {
	if len(sn.calls) == 0 {
		return toolGlyph{}
	}
	if sn.failedCount > 0 && sn.failedCount == len(sn.calls) {
		return toolGlyph{key: "fail"}
	}
	if sn.waitingID != "" && headKey == "call:"+sn.waitingID {
		return toolGlyph{key: "wait"}
	}
	ok := sn.runningCount == 0 && !sn.singleBgLive && sn.failedCount+sn.stoppedCount+sn.deniedCount == 0
	// 内置浏览器工具组在运行态与完成态均常驻展示专属彩色浏览器图标，让用户在上下文一眼识别“正在操作浏览器”。
	if isBrowserCallGroup(sn.calls) {
		return toolGlyph{key: "badge:" + icons.BadgeBrowser.ID}
	}
	if sn.singleBgLive || (sn.runningCount > 0 && (!sn.single || !sn.calls[0].StartedAt.IsZero())) {
		return toolGlyph{key: "spin"}
	}
	if badges := CollectGroupBrandBadges(sn.calls, 4); len(badges) == 1 {
		return toolGlyph{key: "badge:" + badges[0].ID, ok: ok}
	}
	return toolGlyph{key: "icon:" + sn.calls[0].Name, ok: ok}
}

func isRedundantLSPathInput(toolName string, raw json.RawMessage) bool {
	if toolName != "ls" || len(raw) == 0 {
		return false
	}
	var obj map[string]any
	if json.Unmarshal(raw, &obj) != nil || len(obj) != 1 {
		return false
	}
	_, hasPath := obj["path"]
	return hasPath
}

// startTickerSignal 启动周期性计时信号，并在组件卸载时自动停止，避免泄漏定时器。
func startTickerSignal[T comparable](initVal T, step time.Duration, sample func(now time.Time) (T, time.Duration)) *ui.Signal[T] {
	c, sig := ui.Current(), ui.NewSignal(initVal)
	var cancel func()
	var arm func(time.Duration)
	arm = func(wait time.Duration) {
		if wait <= 0 {
			return
		}
		cancel = c.After(wait, func() {
			cancel = nil
			val, nextWait := sample(c.Now())
			sig.Set(val)
			arm(nextWait)
		})
	}
	arm(step)
	ui.OnCleanup(func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	})
	return sig
}

func runningElapsedSignal(m locales.Messages, startAt time.Time) ui.Reader[string] {
	if startAt.IsZero() {
		return ui.NewSignal(m.ToolWaitingOutput())
	}
	return secondTickerSignal(startAt, func(d time.Duration) string { return m.ToolRunningElapsed(kit.FormatElapsed(d)) })
}
func elapsedClockSignal(startAt time.Time) ui.Reader[string] {
	if startAt.IsZero() {
		return ui.NewSignal("")
	}
	return secondTickerSignal(startAt, kit.FormatElapsed)
}
func secondTickerSignal(startAt time.Time, format func(time.Duration) string) ui.Reader[string] {
	sample := func(now time.Time) (string, time.Duration) {
		elapsed := max(time.Duration(0), now.Sub(startAt))
		wait := time.Second - elapsed%time.Second
		if wait <= 0 {
			wait = time.Second
		}
		return format(elapsed), wait
	}
	initVal, wait := sample(ui.Current().Now())
	return startTickerSignal(initVal, wait, sample)
}

func (a *view) emptyResultStatusText(sessionID string, m locales.Messages, tc *state.ToolCallEntry) string {
	switch a.effectiveToolCallStatus(sessionID, tc) {
	case "stopped":
		return m.ToolStatusStopped()
	case "denied":
		return m.ToolStatusCanceled()
	case "unanswered":
		return m.ToolStatusNoAnswer()
	default:
		return m.ToolNoOutput()
	}
}
func (a *view) bgJobTerminalStatusNotice(sessionID string, tc *state.ToolCallEntry, p theme.Palette) (string, s.Color) {
	if tc == nil || !tc.Done {
		return "", s.Transparent
	}
	status, exitCode := "", (*int)(nil)
	if snap, ok := a.bgJobSnapshotForCall(sessionID, tc); ok {
		status, exitCode = string(snap.Status), snap.ExitCode
	} else if tc.Name == "bash_output" || tc.Name == "bg_delivery" {
		status = strings.ToLower(strings.TrimSpace(ExtractToolJSONString(tc.Details, "status")))
	}
	switch status {
	case string(bgjobs.StatusExited):
		if exitCode != nil {
			return fmt.Sprintf("在后台跑完了（退出码 %d）", *exitCode), p.Ok
		}
		return "在后台跑完了", p.Ok
	case string(bgjobs.StatusFailed):
		if exitCode != nil {
			return fmt.Sprintf("在后台失败（退出码 %d）", *exitCode), p.Danger
		}
		return "在后台失败", p.Danger
	case string(bgjobs.StatusStopped):
		return "已停止", p.InkFaint
	}
	return "", s.Transparent
}

func (a *view) buildTailLiveThought(cp *state.ChatPane, groupKey string, liveThink *state.ChatMessage, reduced bool) {
	c, pal, elapsedSig := ui.Current(), theme.Reader(), ui.NewSignal(time.Duration(0))
	var cancel func()
	stop := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	ui.OnCleanup(stop)
	var arm func(time.Time)
	arm = func(startAt time.Time) {
		stop()
		if startAt.IsZero() {
			elapsedSig.Set(0)
			return
		}
		elapsedSig.Set(max(time.Duration(0), c.Now().Sub(startAt)))
		cancel = c.After(250*time.Millisecond, func() {
			cancel = nil
			arm(startAt)
		})
	}
	readThinkStart := func() time.Time {
		_ = a.app.Signals.Watch(kit.DomainChat)
		return liveThink.ThinkingStartedAt
	}
	ui.Watch(readThinkStart, func(startAt, _ time.Time) { arm(startAt) })
	wordMemo, faintCol := ui.NewMemo(func() string { return kit.LiveThinkingWord(elapsedSig.Get()) }), palFaint(pal)
	ui.Box().Style(s.Width(2), s.Height(2), s.Radius(1), s.Background(func() s.Color { return faintCol().Alpha(0.45) }), s.NoShrink(true))
	anim.PlumeRollText(paneScopedKey(cp, "grp-think-"+groupKey), wordMemo, wordMemo, 12.5, faintCol, palInk(pal), true, reduced)
	ui.Show(func() bool { return elapsedSig.Get() >= time.Second }, func() {
		ui.Text(func() string {
			return kit.FormatElapsed(elapsedSig.Get())
		}).Style(
			s.FontSize(12),
			s.TextColor(faintCol),
			s.FontFeatures("tnum"),
			s.SingleLine(true),
			s.NoShrink(true),
			anim.OpticalSingleLineMarginAttr(c, 12),
		)
	})
}

func groupBadgeKeyAndSources(calls []*state.ToolCallEntry) (ids string, ws int) {
	if badges := CollectGroupBrandBadges(calls, 4); len(badges) > 1 {
		parts := make([]string, len(badges))
		for i, b := range badges {
			parts[i] = b.ID
		}
		ids = strings.Join(parts, ",")
	}
	for _, tc := range calls {
		if isWebToolName(tc.Name) {
			return ids, countDistinctWebSources(calls)
		}
	}
	return ids, 0
}

func (a *view) buildInlineGroupThought(view *state.SessionView, cp *state.ChatPane, groupKey string, idx int, m *state.ChatMessage, live bool) {
	pal := theme.Reader()
	attrs := []s.Attr{s.Width(s.Fill), s.Padding(4, 10)}
	if idx > 0 {
		attrs = append(attrs, s.BorderWidth(1, 0, 0, 0), s.BorderColor(palLineSoft(pal)))
	}
	ui.Box().Key(paneScopedKey(cp, fmt.Sprintf("tthink-%s-%d-%d", groupKey, idx, m.Id))).Style(attrs...).Children(func() {
		if a.host.BuildThinkingBlock != nil {
			win := a.app.CurrentWindow()
			prev := win.RenderPane
			win.RenderPane = cp
			a.host.BuildThinkingBlock(view, m, live)
			win.RenderPane = prev
		}
	})
}

// groupGlyphBadge 是工具组标题图标用的品牌徽章：浏览器组固定用浏览器徽章，组里只有一种品牌时用那个品牌的。
func groupGlyphBadge(sn toolGroupSnap) *icons.BrandBadge {
	if isBrowserCallGroup(sn.calls) {
		return icons.BadgeBrowser
	}
	if badges := CollectGroupBrandBadges(sn.calls, 4); len(badges) == 1 {
		return badges[0]
	}
	return nil
}
