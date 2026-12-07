// chat_tools_highlight.go 提供工具品牌徽章聚合渲染，并代理 Shell/JSON 高亮至 L2 codeview 分子包。
package tools

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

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
		raw := tc.EffectiveInput()
		if u := ExtractToolJSONString(raw, "url"); u != "" {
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

func codeviewLabelsForLocale(loc string) codeview.Labels {
	m := locales.In(loc)
	if strings.HasPrefix(strings.ToLower(loc), "en") {
		return codeview.Labels{
			Shell: "shell", JSON: "json", Result: "Result", Error: "Error",
			Directory: "Directory", Matches: "Matches", Output: "Output",
			Copy: m.CommonCopy(), Copied: m.CommonCopied(),
			CopyCommand: m.ToolCopyCommand(), CopyOutput: m.ToolCopyOutput(),
			ExpandAllFmt: "Show all (%d lines)", ExpandAllItemsFmt: "Show all (%d items)", Collapse: "Collapse",
			LinesFmt: "%d lines", ItemsFmt: "%d items",
			TruncatedNotice: m.ToolOutputTruncatedNotice(),
		}
	}
	return codeview.Labels{
		Shell: "shell", JSON: "json", Result: "运行结果", Error: "错误输出",
		Directory: "目录列表", Matches: "匹配结果", Output: "输出结果",
		Copy: m.CommonCopy(), Copied: m.CommonCopied(),
		CopyCommand: m.ToolCopyCommand(), CopyOutput: m.ToolCopyOutput(),
		ExpandAllFmt: "展开全部（共 %d 行）", ExpandAllItemsFmt: "展开全部（共 %d 项）", Collapse: "收起",
		LinesFmt: "%d 行", ItemsFmt: "%d 项",
		TruncatedNotice: m.ToolOutputTruncatedNotice(),
	}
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

func (a *view) runningElapsedText(c *ui.Context, m locales.Messages, tc *state.ToolCallEntry) string {
	if tc.StartedAt.IsZero() {
		return m.ToolWaitingOutput()
	}
	elapsed := max(time.Duration(0), c.Now().Sub(tc.StartedAt))
	c.After(time.Second - elapsed%time.Second)
	return m.ToolRunningElapsed(kit.FormatElapsed(elapsed))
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

func (a *view) bgJobTerminalStatusNotice(sessionID string, tc *state.ToolCallEntry, p theme.Palette) (string, ui.Color) {
	if tc == nil || !tc.Done {
		return "", ui.Transparent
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
	return "", ui.Transparent
}

func (a *view) buildTailLiveThought(c *ui.Context, cp *state.ChatPane, groupKey string, liveThink *state.ChatMessage, fadeBg ui.Color, p theme.Palette, reduced bool) {
	var elapsed time.Duration
	if !liveThink.ThinkingStartedAt.IsZero() {
		elapsed = max(time.Duration(0), c.Now().Sub(liveThink.ThinkingStartedAt))
		c.After(250 * time.Millisecond)
	}
	word := kit.LiveThinkingWord(elapsed)
	ui.Box(c).Size(2, 2).Radius(1).Background(p.InkFaint.Alpha(0.45)).Shrink(0)
	anim.PlumeRollText(c, paneScopedKey(cp, "grp-think-"+groupKey), word, word, 12.5, p.InkFaint, p.Ink, fadeBg, true, reduced)
	if elapsed >= time.Second {
		ui.Text(c, kit.FormatElapsed(elapsed)).FontSize(12).TextColor(p.InkFaint).FontFeatures("tnum").SingleLine().Shrink(0)
	}
}

func (a *view) buildInlineGroupThought(c *ui.Context, view *state.SessionView, cp *state.ChatPane, groupKey string, idx int, m *state.ChatMessage, live bool, p theme.Palette) {
	box := ui.Box(paneKey(cp, c, fmt.Sprintf("tthink-%s-%d-%d", groupKey, idx, m.Id))).FillWidth().Padding(4, 10)
	if idx > 0 {
		box.BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft)
	}
	box.Children(func() {
		if a.host.BuildThinkingBlock != nil {
			prev := a.Overlays.RenderPane
			a.Overlays.RenderPane = cp
			a.host.BuildThinkingBlock(c, view, m, live, p)
			a.Overlays.RenderPane = prev
		}
	})
}
