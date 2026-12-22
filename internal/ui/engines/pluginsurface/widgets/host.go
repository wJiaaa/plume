// host.go 定义声明式复合/重型原生控件的宿主解耦回调接口 RenderHost 与节点分发入口 Render。
package widgets

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/wJiaaa/plume/pkg/uischema"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/theme"
)

// RenderHost 将声明式控件渲染与上层 pluginsurface 状态解耦，仅通过最小回调访问本地状态、子树渲染、动作派发与动态多语解析。
type RenderHost struct {
	LocalState            func(key, initial string) *ui.Signal[string]
	RenderChildren        func(keyPrefix string, nodesFn func() []uischema.Node)
	DispatchAction        func(actionID string)
	DispatchPayloadAction func(actionID string, payload map[string]string)
	Disabled              func() bool
	Text                  TextResolver
}

// ResolveText 通过宿主注入的多语解析器获取当前语言文本，未注入或返回空串时回落至中性英文默认值。
func (h RenderHost) ResolveText(key TextKey, arg string) string {
	if h.Text != nil {
		if resolved := h.Text(key, arg); resolved != "" {
			return resolved
		}
	}
	return DefaultText(key, arg)
}

// Render 根据 initNode.Kind 分发渲染 7 类通用原生复合/重型节点。
func Render(key string, initNode uischema.Node, nodeFn func() uischema.Node, host RenderHost) {
	switch initNode.Kind {
	case uischema.NodeHeading:
		BuildHeading(key, nodeFn)
	case uischema.NodeStat:
		BuildStat(key, nodeFn)
	case uischema.NodeTabs:
		BuildTabs(key, initNode, nodeFn, host)
	case uischema.NodeTable:
		BuildTable(key, initNode, nodeFn, host)
	case uischema.NodeCodeView:
		BuildCodeView(key, initNode, nodeFn)
	case uischema.NodeDiffView:
		BuildDiffView(key, initNode, nodeFn, host)
	case uischema.NodeRichInput:
		BuildRichInput(key, initNode, nodeFn, host)
	}
}

func hostDisabled(host RenderHost) bool {
	return host.Disabled != nil && host.Disabled()
}

func toneTextColor(p theme.Palette, tone uischema.Tone) s.Color {
	switch tone {
	case uischema.ToneInfo:
		return p.Accent
	case uischema.ToneSuccess:
		return p.Ok
	case uischema.ToneWarning:
		return p.Warning
	case uischema.ToneDanger:
		return p.Danger
	default:
		return p.Ink
	}
}

func toneBadge(tone uischema.Tone) display.BadgeTone {
	switch tone {
	case uischema.ToneInfo:
		return display.BadgeInfo
	case uischema.ToneSuccess:
		return display.BadgeSuccess
	case uischema.ToneWarning:
		return display.BadgeWarning
	case uischema.ToneDanger:
		return display.BadgeDanger
	default:
		return display.BadgeNeutral
	}
}
