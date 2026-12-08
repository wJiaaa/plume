// Package nativeview 提供外部执行引擎原生子智能体在右侧「子 Agent」面板中的只读活动视图与卡片匹配辅助。
// 所有引擎展示名称与图标均通过注入的 EngineMeta / MetaResolver 动态读取，不包含任何硬编码引擎品牌名。
package nativeview

import (
	"cmp"
	"fmt"
	"strings"
	"sync"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/state/kit/pane"
	domain "plume/internal/plugin/builtin/collab/subagents"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// EngineMeta 描述外部执行引擎面向界面展示的动态名称与图标元数据（来源于 AgentRegistry 或插件清单）。
type EngineMeta struct {
	ID          string
	PluginID    string
	EngineID    string
	DisplayName string
	Icon        string
}

// MetaResolver 按外部引擎标识（AgentID / EngineID / PluginID）动态解析其展示元数据。
type MetaResolver func(provider string) (EngineMeta, bool)

var (
	metaResolverMu sync.RWMutex
	metaResolver   MetaResolver
)

// SetMetaResolver 线程安全地注入外部引擎展示元数据解析器（传 nil 清空为纯通用回退）。
func SetMetaResolver(fn MetaResolver) {
	metaResolverMu.Lock()
	metaResolver = fn
	metaResolverMu.Unlock()
}

// StaticMetaResolver 基于给定的引擎元数据快照构造大小写不敏感查找器，匹配优先级为 AgentID > EngineID > PluginID。
func StaticMetaResolver(items []EngineMeta) MetaResolver {
	snapshot := make([]EngineMeta, len(items))
	copy(snapshot, items)
	return func(provider string) (EngineMeta, bool) {
		key := strings.TrimSpace(provider)
		if key == "" {
			return EngineMeta{}, false
		}
		for _, it := range snapshot {
			if strings.EqualFold(strings.TrimSpace(it.ID), key) {
				return it, true
			}
		}
		for _, it := range snapshot {
			if strings.EqualFold(strings.TrimSpace(it.EngineID), key) {
				return it, true
			}
		}
		for _, it := range snapshot {
			if strings.EqualFold(strings.TrimSpace(it.PluginID), key) {
				return it, true
			}
		}
		return EngineMeta{}, false
	}
}

// MetaFromEngineDecl 从插件清单的 EngineDecl 构造界面展示元数据。
func MetaFromEngineDecl(pluginID string, decl pluginapi.EngineDecl) EngineMeta {
	return EngineMeta{
		PluginID:    strings.TrimSpace(pluginID),
		EngineID:    strings.TrimSpace(decl.ID),
		DisplayName: cmp.Or(strings.TrimSpace(decl.DisplayName), strings.TrimSpace(decl.ID)),
		Icon:        strings.TrimSpace(decl.Icon),
	}
}

// MetaFromComposerModels 从主线程模型目录切片按外部引擎标识提取动态展示名称与图标。
func MetaFromComposerModels(models []pane.ComposerModel, provider string) (EngineMeta, bool) {
	key := strings.TrimSpace(provider)
	if key == "" {
		return EngineMeta{}, false
	}
	for _, m := range models {
		managedPlugin := strings.TrimPrefix(strings.TrimSpace(m.ManagedBy), "engine:")
		if strings.EqualFold(strings.TrimSpace(m.AgentID), key) ||
			strings.EqualFold(strings.TrimSpace(m.ProviderID), key) ||
			strings.EqualFold(strings.TrimSpace(m.PluginID), key) ||
			(managedPlugin != "" && strings.EqualFold(managedPlugin, key)) {
			pid := cmp.Or(strings.TrimSpace(m.PluginID), managedPlugin)
			aid := cmp.Or(strings.TrimSpace(m.AgentID), strings.TrimSpace(m.ProviderID))
			return EngineMeta{
				ID:          aid,
				PluginID:    pid,
				DisplayName: cmp.Or(strings.TrimSpace(m.Provider), aid),
				Icon:        strings.TrimSpace(m.EngineIcon),
			}, true
		}
	}
	return EngineMeta{}, false
}

// ResolveMeta 查询已注入的元数据解析器，未命中时对原始标识执行通用人类可读化回退。
func ResolveMeta(provider string) EngineMeta {
	metaResolverMu.RLock()
	fn := metaResolver
	metaResolverMu.RUnlock()
	if fn != nil {
		if meta, ok := fn(provider); ok {
			meta.DisplayName = cmp.Or(strings.TrimSpace(meta.DisplayName), humanizeProviderSlug(provider))
			meta.Icon = strings.TrimSpace(meta.Icon)
			return meta
		}
	}
	return EngineMeta{
		EngineID:    strings.TrimSpace(provider),
		DisplayName: humanizeProviderSlug(provider),
	}
}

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

// ProviderLabel 返回面向界面展示的外部引擎可读名称（优先取动态元数据，未命中时通用格式化）。
func ProviderLabel(provider string) string {
	return ResolveMeta(provider).DisplayName
}

// ProviderLabelWithMeta 使用显式注入的 EngineMeta 返回外部引擎展示名称，避免依赖全局解析器。
func ProviderLabelWithMeta(provider string, meta EngineMeta) string {
	if name := strings.TrimSpace(meta.DisplayName); name != "" {
		return name
	}
	return humanizeProviderSlug(provider)
}

// IconForName 将插件清单元数据中声明的通用图标标识映射为矢量图标；未知或空值返回 nil。
func IconForName(name string) *ui.SVG {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "terminal":
		return icons.Terminal
	case "square-terminal":
		return icons.SquareTerminal
	case "sparkles":
		return icons.Sparkles
	case "bot":
		return icons.Bot
	case "code":
		return icons.Code2
	case "globe":
		return icons.Globe
	case "wrench":
		return icons.Wrench
	case "server":
		return icons.Server
	case "search":
		return icons.Search
	case "git":
		return icons.GitBranch
	case "folder":
		return icons.FolderOpen
	case "file":
		return icons.FileText
	case "zap":
		return icons.Zap
	case "layers":
		return icons.Layers
	case "plug":
		return icons.Plug
	case "grid":
		return icons.LayoutGrid
	case "settings":
		return icons.Settings
	case "bell":
		return icons.Bell
	case "clock":
		return icons.Clock
	case "list-todo":
		return icons.ListTodo
	default:
		return nil
	}
}

// ProviderIcon 按动态引擎元数据返回对应的矢量图标，未配置或无法识别时回退 icons.ListTodo。
func ProviderIcon(provider string) *ui.SVG {
	if svg := IconForName(ResolveMeta(provider).Icon); svg != nil {
		return svg
	}
	return icons.ListTodo
}

// ComposerPlaceholder 返回原生子智能体只读面板底部禁用输入框的双语提示文案。
func ComposerPlaceholder(en bool, provider string) string {
	return ComposerPlaceholderWithMeta(en, ResolveMeta(provider), provider)
}

// ComposerPlaceholderWithMeta 使用显式注入的 EngineMeta 返回禁用输入框提示文案。
func ComposerPlaceholderWithMeta(en bool, meta EngineMeta, provider string) string {
	name := ProviderLabelWithMeta(provider, meta)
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

// BuildActivityCard 渲染外部引擎原生子智能体的只读执行过程卡片（动态引擎名称/图标 + 模型标签 + 实时步骤流）。
func BuildActivityCard(pal theme.Palette, key string, t domain.TaskRecord, en bool) {
	BuildActivityCardWithMeta(pal, key, t, en, ResolveMeta(t.Provider))
}

// BuildActivityCardWithMeta 使用显式注入的 EngineMeta 渲染外部引擎原生子智能体的只读执行过程卡片。
func BuildActivityCardWithMeta(pal theme.Palette, key string, t domain.TaskRecord, en bool, meta EngineMeta) {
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
	if prov := ProviderLabelWithMeta(t.Provider, meta); prov != "" {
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
	cardIcon := IconForName(meta.Icon)
	if cardIcon == nil {
		cardIcon = icons.ListTodo
	}

	ui.Column().Key(key).Style(
		s.Width(s.Fill), s.Radius(pal.RCard), s.Background(pal.Card),
		s.BorderWidth(1), s.BorderColor(pal.LineSoft),
		s.Padding(theme.Space8, 14, theme.Space10, 14), s.Gap(theme.Space6),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
			ui.Icon(cardIcon).Style(s.Width(13), s.Height(13), s.TextColor(pal.InkFaint), s.NoShrink(true))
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

// humanizeProviderSlug 对未命中动态元数据的纯小写标识符做通用首字母大写分词格式化；
// 已含大写字母或空格的名称原样保留。
func humanizeProviderSlug(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	for _, r := range trimmed {
		if unicode.IsUpper(r) || unicode.IsSpace(r) {
			return trimmed
		}
	}
	parts := strings.FieldsFunc(trimmed, func(r rune) bool { return r == '-' || r == '_' })
	if len(parts) == 0 {
		return trimmed
	}
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		runes := []rune(part)
		if len(runes) == 0 {
			continue
		}
		runes[0] = unicode.ToUpper(runes[0])
		out = append(out, string(runes))
	}
	return strings.Join(out, " ")
}
