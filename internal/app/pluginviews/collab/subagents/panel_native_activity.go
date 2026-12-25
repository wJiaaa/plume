// panel_native_activity.go 渲染外部引擎原生子智能体的结构化只读执行步骤流卡片，
// 内聚历史重复状态行原地折叠、状态图标映射、内部引擎注册 ID 展示净化与内容指纹计算。
package subagents

import (
	"fmt"
	"hash/fnv"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type nativeActivityStatus string

const (
	nativeStepPlain      nativeActivityStatus = ""
	nativeStepPending    nativeActivityStatus = "pending"
	nativeStepInProgress nativeActivityStatus = "in_progress"
	nativeStepCompleted  nativeActivityStatus = "completed"
	nativeStepFailed     nativeActivityStatus = "failed"
)

type nativeActivityStep struct {
	Status nativeActivityStatus
	Body   string
}

// buildNativeActivityCard 渲染外部引擎原生子智能体的只读执行过程步骤卡片（严格只读，零停止按钮）。
func buildNativeActivityCard(r ui.Reader[theme.Palette], key string, detail panelTaskDetail, deps Deps) {
	if !detail.hasNativeActivity() {
		return
	}
	eng := ResolveEngineDisplay(deps, detail.Provider)
	model := strings.TrimSpace(detail.Model)
	logSteps := collapseNativeActivitySteps(detail.ActivityLog, "", false)
	logCount := len(logSteps)
	steps := collapseNativeActivitySteps(detail.ActivityLog, detail.CurrentActivity, detail.State.IsActive())
	stepLen := len(steps)

	ui.Column().Key(key).Style(
		s.Width(s.Fill), s.BorderWidth(1), s.Padding(theme.Space8, 14, theme.Space10, 14),
		s.Gap(theme.Space6), cardSurfaceAttr(r, false),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
			buildSmallIcon(ProviderIcon(deps, detail.Provider), 13, palFaint(r))
			buildFaintLabel(r, func() string { return localeText("执行过程", "Activity") }, s.Grow(1), s.MinWidth(0))
			if eng.DisplayName != "" || model != "" || logCount > 0 {
				ui.Text(func() string {
					var parts []string
					if eng.DisplayName != "" {
						parts = append(parts, eng.DisplayName)
					}
					if model != "" {
						parts = append(parts, model)
					}
					if logCount > 0 {
						parts = append(parts, localeText(fmt.Sprintf("%d 条记录", logCount), fmt.Sprintf("%d steps", logCount)))
					}
					return strings.Join(parts, " · ")
				}).Style(s.Font("monospace"), s.FontSize(theme.FontMicro), s.TextColor(palFaint(r)), s.SingleLine(true), s.NoShrink(true))
			}
		})

		if stepLen == 0 && detail.State.IsActive() {
			ui.Text(func() string { return localeText("正在外部引擎中运行…", "Running in external engine…") }).Style(
				s.FontSize(theme.FontLabel), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
			)
			return
		}
		if stepLen > 0 {
			ui.Column().Key(key + "-steps").Style(s.Width(s.Fill)).Children(func() {
				for idx, step := range steps {
					isLast := idx == stepLen-1
					buildNativeActivityStepRow(r, fmt.Sprintf("%s-step-%d", key, idx), idx, step, isLast && detail.State.IsActive())
				}
			})
		}
	})
}

func buildNativeActivityStepRow(
	r ui.Reader[theme.Palette],
	key string,
	idx int,
	step nativeActivityStep,
	activeTail bool,
) {
	rowAttrs := []s.Attr{s.Width(s.Fill), s.Align(s.Start), s.Gap(theme.Space8), s.Padding(theme.Space6, 0)}
	if idx > 0 {
		rowAttrs = append(rowAttrs, s.BorderWidth(1, 0, 0, 0), s.BorderColor(palLineSoft(r)))
	}
	ui.Row().Key(key).Style(rowAttrs...).Children(func() {
		buildNativeStepStatusGlyph(r, step.Status, activeTail)
		textAttrs := []s.Attr{
			s.FontSize(theme.FontLabel),
			s.LineHeight(1.45),
			s.Grow(1),
			s.MinWidth(0),
			s.TextColor(nativeStepTextColor(r, step.Status, activeTail)),
		}
		if looksLikeNativeCommandStep(step.Body) {
			textAttrs = append(textAttrs, s.Font("monospace"))
		}
		ui.Text(step.Body).Key(key + "-txt").Style(textAttrs...).Selectable()
	})
}

func buildNativeStepStatusGlyph(r ui.Reader[theme.Palette], st nativeActivityStatus, activeTail bool) {
	ui.Box().Style(s.Width(16), s.Height(18), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		switch st {
		case nativeStepCompleted:
			buildSmallIcon(icons.CheckCircle, 13, theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ok }))
		case nativeStepFailed:
			buildSmallIcon(icons.CircleAlert, 13, palDanger(r))
		case nativeStepInProgress:
			buildSmallIcon(icons.CircleDashed, 13, theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent }))
		case nativeStepPending:
			buildSmallIcon(icons.Circle, 12, palFaint(r))
		default:
			dotCol := palFaint(r)
			if activeTail {
				dotCol = theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })
			}
			ui.Box().Style(s.Width(5), s.Height(5), s.Radius(3), s.Background(dotCol))
		}
	})
}

func nativeStepTextColor(r ui.Reader[theme.Palette], st nativeActivityStatus, activeTail bool) func() s.Color {
	switch {
	case st == nativeStepFailed:
		return palDanger(r)
	case st == nativeStepInProgress || (activeTail && st == nativeStepPlain):
		return palInk(r)
	case st == nativeStepPending:
		return palFaint(r)
	default:
		return palMuted(r)
	}
}

// collapseNativeActivitySteps 将活动日志中的 [pending] -> [in_progress] -> [completed]/[failed]
// 同命令状态跃迁原地折叠为单条步骤，兼容展示历史已落盘的重复原始日志行。
func collapseNativeActivitySteps(logLines []string, currentActivity string, active bool) []nativeActivityStep {
	steps := make([]nativeActivityStep, 0, len(logLines)+1)
	appendLine := func(raw string) {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return
		}
		st, body, hasTag := parseNativeActivityLine(trimmed)
		if body == "" {
			return
		}
		if hasTag {
			const lookback = 16
			start := max(0, len(steps)-lookback)
			for i := len(steps) - 1; i >= start; i-- {
				if steps[i].Body != body {
					continue
				}
				if isTerminalNativeStep(steps[i].Status) {
					break
				}
				steps[i].Status = st
				return
			}
		} else if len(steps) > 0 && steps[len(steps)-1].Body == body && steps[len(steps)-1].Status == nativeStepPlain {
			return
		}
		steps = append(steps, nativeActivityStep{Status: st, Body: body})
	}

	for _, line := range logLines {
		appendLine(line)
	}
	if cur := strings.TrimSpace(currentActivity); cur != "" {
		st, body, hasTag := parseNativeActivityLine(cur)
		if body != "" {
			alreadyLast := len(steps) > 0 && steps[len(steps)-1].Body == body
			if !alreadyLast {
				if !hasTag && active {
					st = nativeStepInProgress
				}
				steps = append(steps, nativeActivityStep{Status: st, Body: body})
			} else if hasTag && !isTerminalNativeStep(steps[len(steps)-1].Status) {
				steps[len(steps)-1].Status = st
			}
		}
	}
	return steps
}

func parseNativeActivityLine(raw string) (nativeActivityStatus, string, bool) {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "[") {
		return nativeStepPlain, trimmed, false
	}
	closeIdx := strings.IndexByte(trimmed, ']')
	if closeIdx <= 1 || closeIdx > 24 {
		return nativeStepPlain, trimmed, false
	}
	tag := strings.ToLower(strings.TrimSpace(trimmed[1:closeIdx]))
	body := strings.TrimSpace(trimmed[closeIdx+1:])
	switch tag {
	case "pending", "queued":
		return nativeStepPending, body, true
	case "in_progress", "in-progress", "running", "working":
		return nativeStepInProgress, body, true
	case "completed", "done", "succeeded", "success":
		return nativeStepCompleted, body, true
	case "failed", "error", "errored", "cancelled", "canceled", "stopped":
		return nativeStepFailed, body, true
	default:
		return nativeStepPlain, trimmed, false
	}
}

func isTerminalNativeStep(st nativeActivityStatus) bool {
	return st == nativeStepCompleted || st == nativeStepFailed
}

// cleanNativeActivityPreview 剥离中继日志的原始 [status] 前缀，用于面板顶栏副标题展示。
func cleanNativeActivityPreview(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if _, body, hasTag := parseNativeActivityLine(trimmed); hasTag && body != "" {
		return body
	}
	return trimmed
}

// cleanNativeProviderAgent 从 provider 标识提取适合展示的简洁角色 slug，排除 eng-* 内部注册键。
func cleanNativeProviderAgent(provider string) string {
	trimmed := strings.ToLower(strings.TrimSpace(provider))
	if trimmed == "" || strings.HasPrefix(trimmed, "eng-") {
		return ""
	}
	return trimmed
}

// cleanNativeAgentDisplay 避免历史落盘记录里的内部引擎注册 ID（如 eng-com-plumeai-antigravity）直接暴露在界面上。
func cleanNativeAgentDisplay(agent, provider string, deps Deps) string {
	norm := normalizeAgentName(agent)
	if !strings.HasPrefix(norm, "eng-") {
		return norm
	}
	if cleanProv := cleanNativeProviderAgent(provider); cleanProv != "" {
		return cleanProv
	}
	if name := strings.TrimSpace(ResolveEngineDisplay(deps, provider).DisplayName); name != "" {
		// 仅保留简洁首词并规范化为 slug，避免 "@Antigravity (ACP)" 破坏等宽 @role 形态。
		if idx := strings.Index(name, " ("); idx > 0 {
			name = name[:idx]
		}
		if slug := normalizeAgentName(strings.ReplaceAll(strings.TrimSpace(name), " ", "-")); slug != "" && !strings.HasPrefix(slug, "eng-") {
			return slug
		}
	}
	if idx := strings.LastIndex(norm, "-"); idx > 0 && idx+1 < len(norm) {
		return norm[idx+1:]
	}
	return "subagent"
}

// nativeActivityFingerprint 对活动日志内容与当前活动做轻量 FNV-64a 指纹，
// 确保原地更新某条步骤状态（长度不变但文本变化）也能触发详情区增量重绘。
func nativeActivityFingerprint(lines []string, curAct string) string {
	h := fnv.New64a()
	for _, line := range lines {
		_, _ = h.Write([]byte(line))
		_, _ = h.Write([]byte{0})
	}
	_, _ = h.Write([]byte{1})
	_, _ = h.Write([]byte(strings.TrimSpace(curAct)))
	return strconv.FormatUint(h.Sum64(), 36)
}

func looksLikeNativeCommandStep(text string) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return false
	}
	if looksLikePathOrCmd(trimmed) {
		return true
	}
	if strings.HasPrefix(trimmed, "→ ") {
		return true
	}
	for _, marker := range []string{" && ", " || ", " | ", " --", "HEAD:"} {
		if strings.Contains(trimmed, marker) {
			return true
		}
	}
	return false
}
