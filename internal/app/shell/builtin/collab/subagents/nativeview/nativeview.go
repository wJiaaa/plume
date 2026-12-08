// Package nativeview 提供外部执行引擎原生子智能体在右侧「子 Agent」面板中的只读活动视图与卡片匹配辅助。
package nativeview

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	domain "plume/internal/plugin/builtin/collab/subagents"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// MatchesTaskCardTool 判断给定工具名是否应由子智能体插件接管渲染为紧凑 TaskCard（含 Plume MCP 别名与原生 subagent）。
func MatchesTaskCardTool(toolName string) bool {
	switch strings.TrimSpace(toolName) {
	case "task", "subagent", "mcp__plume__task", "mcp__plume_direct__task", "mcp__plume-direct__task":
		return true
	default:
		return false
	}
}

// IsNativeSubagentTool 报告工具名是否为外部执行引擎统一上报的原生子智能体事件。
func IsNativeSubagentTool(toolName string) bool {
	return strings.TrimSpace(toolName) == "subagent"
}

// ProviderLabel 返回面向界面展示的外部引擎可读名称。
func ProviderLabel(provider string) string {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "codex":
		return "Codex"
	case "antigravity":
		return "Antigravity"
	case "claude", "claude-code":
		return "Claude Code"
	default:
		return strings.TrimSpace(provider)
	}
}

// ComposerPlaceholder 返回原生子智能体只读面板底部禁用输入框的双语提示文案。
func ComposerPlaceholder(en bool, provider string) string {
	name := ProviderLabel(provider)
	if en {
		if name != "" {
			return fmt.Sprintf("Managed by %s — message the parent chat instead", name)
		}
		return "Managed by external engine — message the parent chat instead"
	}
	if name != "" {
		return fmt.Sprintf("由 %s 自主运行，请在主对话中沟通", name)
	}
	return "由外部引擎自主运行，请在主对话中沟通"
}

// HasBodyContent 报告原生子智能体在右侧面板中是否具备可渲染的活动或元数据内容。
func HasBodyContent(t domain.TaskRecord) bool {
	return t.IsProviderNative() && (t.State.IsActive() || len(t.ActivityLog) > 0 ||
		strings.TrimSpace(t.CurrentActivity) != "" || strings.TrimSpace(t.Provider) != "" || strings.TrimSpace(t.Model) != "")
}

// BuildActivityCard 渲染外部引擎原生子智能体的只读执行过程卡片（引擎/模型标签 + 实时步骤流）。
func BuildActivityCard(pal theme.Palette, key string, t domain.TaskRecord, en bool) {
	if !HasBodyContent(t) {
		return
	}
	title := "执行过程"
	runningHint := "正在外部引擎中运行…"
	if en {
		title = "Activity"
		runningHint = "Running in external engine…"
	}
	var metaParts []string
	if prov := ProviderLabel(t.Provider); prov != "" {
		metaParts = append(metaParts, prov)
	}
	if model := strings.TrimSpace(t.Model); model != "" {
		metaParts = append(metaParts, model)
	}
	if len(t.ActivityLog) > 0 {
		if en {
			metaParts = append(metaParts, fmt.Sprintf("%d steps", len(t.ActivityLog)))
		} else {
			metaParts = append(metaParts, fmt.Sprintf("%d 条记录", len(t.ActivityLog)))
		}
	}

	ui.Column().Key(key).Style(
		s.Width(s.Fill), s.Radius(pal.RCard), s.Background(pal.Card),
		s.BorderWidth(1), s.BorderColor(pal.LineSoft),
		s.Padding(theme.Space8, 14, theme.Space10, 14), s.Gap(theme.Space6),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
			ui.Icon(icons.ListTodo).Style(s.Width(13), s.Height(13), s.TextColor(pal.InkFaint), s.NoShrink(true))
			ui.Text(title).Style(s.FontSize(theme.FontLabel), s.TextColor(pal.InkFaint), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			if len(metaParts) > 0 {
				ui.Text(strings.Join(metaParts, " · ")).Style(
					s.Font("monospace"), s.FontSize(theme.FontMicro), s.TextColor(pal.InkFaint), s.SingleLine(true), s.NoShrink(true),
				)
			}
		})

		cur := strings.TrimSpace(t.CurrentActivity)
		if len(t.ActivityLog) == 0 && cur == "" && t.State.IsActive() {
			ui.Text(runningHint).Style(s.FontSize(theme.FontLabel), s.TextColor(pal.InkMuted), s.SingleLine(true))
			return
		}
		if len(t.ActivityLog) > 0 {
			ui.Column().Key(key+"-lines").Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
				for i, line := range t.ActivityLog {
					col := pal.InkMuted
					if t.State.IsActive() && i == len(t.ActivityLog)-1 && cur == "" {
						col = pal.Ink
					}
					ui.Text(line).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.LineHeight(1.45), s.TextColor(col)).Selectable()
				}
			})
		}
		if cur != "" && (len(t.ActivityLog) == 0 || t.ActivityLog[len(t.ActivityLog)-1] != cur) {
			ui.Text(cur).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.LineHeight(1.45), s.TextColor(pal.Ink)).Selectable()
		}
	})
}
