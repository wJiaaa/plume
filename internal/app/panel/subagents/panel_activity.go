// panel_activity.go 渲染外部引擎原生子智能体的结构化只读执行步骤流卡片，
// 提供历史重复状态行原地折叠、外部引擎元数据解析、同角色头像变体分配与 Mascot 表情映射。
package subagents

import (
	"cmp"
	"fmt"
	"hash/fnv"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/extensions/collabdata"
	"plume/internal/core/agent/delivery"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/mascot"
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

var iconByName = map[string]*ui.SVG{
	"terminal": icons.Terminal, "square-terminal": icons.SquareTerminal,
	"sparkles": icons.Sparkles, "gemini": icons.Sparkles, "openai": icons.Brain,
	"bot": icons.Bot, "code": icons.Code2, "globe": icons.Globe,
	"wrench": icons.Wrench, "server": icons.Server, "search": icons.Search,
	"git": icons.GitBranch, "folder": icons.FolderOpen, "file": icons.FileText,
	"zap": icons.Zap, "layers": icons.Layers, "plug": icons.Plug,
	"grid": icons.LayoutGrid, "settings": icons.Settings, "bell": icons.Bell,
	"clock": icons.Clock, "list-todo": icons.ListTodo, "square": icons.Square,
}

func hasNativeActivity(det collabdata.TaskSnapshot) bool {
	return det.IsReadOnly() && (det.State.IsActive() || len(det.ActivityLog) > 0 ||
		strings.TrimSpace(det.CurrentActivity) != "" || strings.TrimSpace(det.Provider) != "" || strings.TrimSpace(det.Model) != "")
}

func buildNativeActivityCard(r ui.Reader[theme.Palette], key string, detail collabdata.TaskSnapshot, host *Host) {
	if !hasNativeActivity(detail) {
		return
	}
	eng := ResolveEngineDisplay(host, detail.Provider)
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
			buildSmallIcon(ProviderIcon(host, detail.Provider), 13, palFaint(r))
			buildFaintLabel(r, locales.SubagentsActivityHeading, s.Grow(1), s.MinWidth(0))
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
						parts = append(parts, locales.SubagentsActivityStepCount(logCount))
					}
					return strings.Join(parts, " · ")
				}).Style(s.Font("monospace"), s.FontSize(theme.FontMicro), s.TextColor(palFaint(r)), s.SingleLine(true), s.NoShrink(true))
			}
		})

		if stepLen == 0 && detail.State.IsActive() {
			ui.Text(locales.SubagentsActivityRunningExternal).Style(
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
	r ui.Reader[theme.Palette], key string, idx int, step nativeActivityStep, activeTail bool,
) {
	rowAttrs := []s.Attr{s.Width(s.Fill), s.Align(s.Start), s.Gap(theme.Space8), s.Padding(theme.Space6, 0)}
	if idx > 0 {
		rowAttrs = append(rowAttrs, s.BorderWidth(1, 0, 0, 0), s.BorderColor(palLineSoft(r)))
	}
	ui.Row().Key(key).Style(rowAttrs...).Children(func() {
		buildNativeStepStatusGlyph(r, step.Status, activeTail)
		textAttrs := []s.Attr{
			s.FontSize(theme.FontLabel), s.LineHeight(1.45), s.Grow(1), s.MinWidth(0),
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
			start := max(0, len(steps)-16)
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
	if collabdata.LooksLikePathOrCommand(trimmed) || strings.HasPrefix(trimmed, "→ ") {
		return true
	}
	for _, marker := range []string{" && ", " || ", " | ", " --", "HEAD:"} {
		if strings.Contains(trimmed, marker) {
			return true
		}
	}
	return false
}

// ResolveEngineDisplay 通过注入的 host.EngineMeta 解析外部引擎展示名称与图标名。
func ResolveEngineDisplay(host *Host, provider string) EngineDisplay {
	raw := strings.TrimSpace(provider)
	if raw == "" {
		return EngineDisplay{}
	}
	if host != nil && host.EngineMeta != nil {
		if name, icon, ok := host.EngineMeta(raw); ok {
			return EngineDisplay{
				Provider:    raw,
				DisplayName: cmp.Or(strings.TrimSpace(name), collabdata.HumanizeProviderSlug(raw)),
				Icon:        strings.TrimSpace(icon),
			}
		}
	}
	return EngineDisplay{Provider: raw, DisplayName: collabdata.HumanizeProviderSlug(raw)}
}

// IconForName 将通用图标名映射为对应矢量图标；未知或空值返回 nil。
func IconForName(name string) *ui.SVG {
	return iconByName[strings.ToLower(strings.TrimSpace(name))]
}

// ProviderIcon 按动态引擎元数据返回矢量图标，未配置或无法识别时回退 icons.ListTodo。
func ProviderIcon(host *Host, provider string) *ui.SVG {
	if svg := IconForName(ResolveEngineDisplay(host, provider).Icon); svg != nil {
		return svg
	}
	return icons.ListTodo
}

// ComposerPlaceholderForNative 返回外部引擎原生只读子智能体底部的提示文案。
func ComposerPlaceholderForNative(host *Host, provider string) string {
	if name := ResolveEngineDisplay(host, provider).DisplayName; name != "" {
		return locales.SubagentsNativeManagedBy(name)
	}
	return locales.SubagentsNativeManagedGeneric()
}

// TaskAvatarFor 计算单条任务的子智能体形象：多路同角色任务保留家族形状并按出现次序错开配色。
func TaskAvatarFor(
	tasks []collabdata.TaskSnapshot, taskID, agent string, avatars map[string]display.Avatar,
) display.Avatar {
	roleName := collabdata.NormalizeAgentName(agent)
	base, ok := avatars[roleName]
	if !ok {
		base = display.HashedAvatar(roleName, nil)
	}
	slot := 0
	if tid := strings.TrimSpace(taskID); tid != "" && len(tasks) > 0 {
		for _, t := range tasks {
			if collabdata.NormalizeAgentName(t.Agent) != roleName {
				continue
			}
			if t.ID == tid {
				break
			}
			slot++
		}
	}
	return display.DistinctAvatarVariant(base, slot)
}

// MascotStateForTask 将任务状态、审批与写入状态映射为 6+1 态 AI Mascot 表情。
func MascotStateForTask(state delivery.TaskState, waiting, writing bool, liveActivity string) mascot.State {
	if waiting {
		return mascot.StateListening
	}
	switch state {
	case delivery.TaskRunning:
		if writing || strings.TrimSpace(liveActivity) != "" {
			return mascot.StateWriting
		}
		return mascot.StateThinking
	case delivery.TaskDone:
		return mascot.StateDone
	case delivery.TaskFailed:
		return mascot.StateError
	case delivery.TaskStopped:
		return mascot.StateStopped
	default:
		return mascot.StateIdle
	}
}
