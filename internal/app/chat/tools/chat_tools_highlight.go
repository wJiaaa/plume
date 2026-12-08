// chat_tools_highlight.go 提供工具品牌徽章聚合渲染，并代理 Shell/JSON 高亮至 L2 codeview 分子包。
package tools

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/codeview"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func tokenizeShellSpans(cmd, fontFamily string, size float32, ct *editor.Theme, p theme.Palette) []ui.Span {
	return codeview.TokenizeShell(cmd, fontFamily, size, ct, p)
}

func tokenizeJSONSpans(src, fontFamily string, size float32, ct *editor.Theme, p theme.Palette) []ui.Span {
	return codeview.TokenizeJSON(src, fontFamily, size, ct, p)
}

func isWebToolName(name string) bool {
	return name == "web_search" || name == "web_fetch"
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

// ToolCallColoredBadge 返回单条工具调用对应的多色官方品牌/语义图标（全程复用 EnsureParsedArgs 缓存，零重复 JSON 反序列化）。
func ToolCallColoredBadge(tc *state.ToolCallEntry) *icons.BrandBadge {
	if tc == nil {
		return icons.BadgeSearch
	}
	args := tc.EnsureParsedArgs()
	hint := strings.Join([]string{args.URL, args.Query, tc.Summary}, " ")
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
		if u := tc.EnsureParsedArgs().URL; u != "" {
			push(icons.ResolveBrandBadgeForHost(u))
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

// renderColoredBadge 按 DarkMix 连续插值使用 ui.Image 渲染原色多色官方 SVG（绝不用 ui.Icon 避免单色蒙版糊黑）。
func renderColoredBadge(b *icons.BrandBadge, size, darkMix float32) {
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
		if b.Light != nil && darkMix < 0.999 {
			ui.Image(b.Light).Fit(ui.Contain).Style(
				s.Position(s.Absolute), s.Width(s.Fill), s.Height(s.Fill), s.Opacity(1-darkMix),
			)
		}
		if b.Dark != nil && darkMix > 0.001 {
			ui.Image(b.Dark).Fit(ui.Contain).Style(
				s.Position(s.Absolute), s.Width(s.Fill), s.Height(s.Fill), s.Opacity(darkMix),
			)
		}
	})
}

// renderBrandBadgeCluster 渲染工具胶囊内聚合微叠的彩色官方品牌图标组（带底色外环隔离叠层）。
func renderBrandBadgeCluster(badges []*icons.BrandBadge, chipBg s.Color, darkMix float32) {
	if len(badges) == 0 {
		return
	}
	ui.Row().Style(s.Align(s.Center), s.NoShrink(true)).Children(func() {
		for idx, b := range badges {
			attrs := []s.Attr{
				s.Width(17), s.Height(17), s.Radius(8.5),
				s.Background(chipBg), s.BorderWidth(1.2), s.BorderColor(chipBg),
				s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
			}
			if idx > 0 {
				attrs = append(attrs, s.Margin(0, 0, 0, -4))
			}
			ui.Box().Style(attrs...).Children(func() {
				renderColoredBadge(b, 15, darkMix)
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
		lb.Result, lb.Error, lb.Directory, lb.Matches, lb.Output = "Result", "Error", "Directory", "Matches", "Output"
		lb.ExpandAllFmt, lb.ExpandAllItemsFmt, lb.Collapse = "Show all (%d lines)", "Show all (%d items)", "Collapse"
		lb.LinesFmt, lb.ItemsFmt = "%d lines", "%d items"
	}
	return lb
}

func renderToolLeadingIcon(ik, toolName string, badge *icons.BrandBadge, p theme.Palette, reduced bool) {
	switch {
	case ik == "spin":
		anim.DrawStatusSpinner(12.5, p.Icon, reduced)
	case ik == "fail":
		ui.Icon(icons.CircleAlert).Style(s.Width(13.5), s.Height(13.5), s.TextColor(p.Danger), s.NoShrink(true))
	case strings.HasPrefix(ik, "badge:") && badge != nil:
		renderColoredBadge(badge, 14, p.DarkMix)
	default:
		ui.Icon(ToolSemanticIcon(toolName)).Style(s.Width(13.5), s.Height(13.5), s.TextColor(p.Icon), s.NoShrink(true))
	}
}

func groupLeadingIconKey(sn toolGroupSnap) string {
	if len(sn.calls) == 0 {
		return ""
	}
	if sn.singleBgLive || (sn.runningCount > 0 && (!sn.single || !sn.calls[0].StartedAt.IsZero())) {
		return "spin"
	}
	if sn.failedCount > 0 && sn.failedCount == len(sn.calls) {
		return "fail"
	}
	if badges := CollectGroupBrandBadges(sn.calls, 4); len(badges) == 1 {
		return "badge:" + badges[0].ID
	}
	return "icon:" + sn.calls[0].Name
}

func isRedundantLSPathInput(toolName string, raw json.RawMessage) bool {
	if toolName != "ls" || len(raw) == 0 {
		return false
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil || len(obj) == 0 {
		return false
	}
	if len(obj) == 1 {
		_, hasPath := obj["path"]
		return hasPath
	}
	return false
}

// startTickerSignal 启动周期性计时信号，并在组件卸载时自动停止，避免泄漏定时器。
func startTickerSignal[T comparable](initVal T, step time.Duration, sample func(now time.Time) (T, time.Duration)) *ui.Signal[T] {
	c := ui.Current()
	sig := ui.NewSignal(initVal)
	var cancel func()
	var arm func(wait time.Duration)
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
		return "没人回答"
	default:
		return m.ToolNoOutput()
	}
}
func (a *view) bgJobTerminalStatusNotice(sessionID string, tc *state.ToolCallEntry, p theme.Palette) (string, s.Color) {
	if tc == nil || !tc.Done {
		return "", s.Transparent
	}
	if snap, ok := a.bgJobSnapshotForCall(sessionID, tc); ok {
		switch snap.Status {
		case bgjobs.StatusExited:
			if snap.ExitCode != nil {
				return fmt.Sprintf("在后台跑完了（退出码 %d）", *snap.ExitCode), p.Ok
			}
			return "在后台跑完了", p.Ok
		case bgjobs.StatusFailed:
			if snap.ExitCode != nil {
				return fmt.Sprintf("在后台失败（退出码 %d）", *snap.ExitCode), p.Danger
			}
			return "在后台失败", p.Danger
		case bgjobs.StatusStopped:
			return "已停止", p.InkFaint
		}
	}
	if tc.Name == "bash_output" || tc.Name == "bg_delivery" {
		switch strings.ToLower(strings.TrimSpace(ExtractToolJSONString(tc.Details, "status"))) {
		case "exited":
			return "在后台跑完了", p.Ok
		case "failed":
			return "在后台失败", p.Danger
		case "stopped":
			return "已停止", p.InkFaint
		}
	}
	return "", s.Transparent
}

func (a *view) buildTailLiveThought(cp *state.ChatPane, groupKey string, liveThink *state.ChatMessage, p theme.Palette, reduced bool) {
	c := ui.Current()
	startAt := liveThink.ThinkingStartedAt
	sample := func(now time.Time) (time.Duration, time.Duration) {
		if startAt.IsZero() {
			return 0, 0
		}
		return max(time.Duration(0), now.Sub(startAt)), 250 * time.Millisecond
	}
	initDur, wait := sample(c.Now())
	elapsedSig := startTickerSignal(initDur, wait, sample)
	wordMemo := ui.NewMemo(func() string { return kit.LiveThinkingWord(elapsedSig.Get()) })

	ui.Box().Style(s.Width(2), s.Height(2), s.Radius(1), s.Background(p.InkFaint.Alpha(0.45)), s.NoShrink(true))
	anim.PlumeRollText(paneScopedKey(cp, "grp-think-"+groupKey), wordMemo, wordMemo, 12.5, p.InkFaint, p.Ink, true, reduced)
	ui.Show(func() bool { return elapsedSig.Get() >= time.Second }, func() {
		ui.Text(func() string { return kit.FormatElapsed(elapsedSig.Get()) }).Style(
			s.FontSize(12), s.TextColor(p.InkFaint), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true),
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
		if tc.Name == "web_search" || tc.Name == "web_fetch" {
			return ids, countDistinctWebSources(calls)
		}
	}
	return ids, 0
}

func (a *view) buildInlineGroupThought(view *state.SessionView, cp *state.ChatPane, groupKey string, idx int, m *state.ChatMessage, live bool, p theme.Palette) {
	attrs := []s.Attr{s.Width(s.Fill), s.Padding(4, 10)}
	if idx > 0 {
		attrs = append(attrs, s.BorderWidth(1, 0, 0, 0), s.BorderColor(p.LineSoft))
	}
	ui.Box().Key(paneScopedKey(cp, fmt.Sprintf("tthink-%s-%d-%d", groupKey, idx, m.Id))).Style(attrs...).Children(func() {
		if a.host.BuildThinkingBlock != nil {
			prev := a.Overlays.RenderPane
			a.Overlays.RenderPane = cp
			a.host.BuildThinkingBlock(view, m, live, p)
			a.Overlays.RenderPane = prev
		}
	})
}
