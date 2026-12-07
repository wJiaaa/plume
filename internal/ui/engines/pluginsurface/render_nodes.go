// render_nodes.go 实现 12 类 uischema.NodeKind 的递归分发与展示/容器类节点渲染（text/badge/row/stack/progress/callout/divider/kv）。
package pluginsurface

import (
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/wJiaaa/plume/pkg/uischema"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/theme"
)

// BuildPopoverBody 在宿主提供的浮层容器内直接渲染插件声明式文档节点（不重复包裹卡片外框与插件卡片头）。
// 进度条节点的 Tooltip 会内联展示为次级说明行，按钮采用紧凑尺寸以贴合窄浮层排版。
func (st *State) BuildPopoverBody(c *ui.Context, p Palette, s Surface) {
	doc := s.Document
	kp := surfaceKeyPrefix(s)
	col := ui.Column(c.Key(kp+"-popover-body")).FillWidth().Padding(8, 12, 10, 12).Gap(theme.Space8)
	if doc.Disabled {
		col.Opacity(0.55)
	}
	col.Children(func() {
		if len(doc.Nodes) > 0 {
			st.buildNodesOpts(c, p, kp, s, doc.Nodes, false, true)
		} else if tip := strings.TrimSpace(doc.Tooltip); tip != "" {
			ui.Text(c, tip).FontSize(theme.FontCaption).LineHeight(1.4).TextColor(p.InkMuted)
		}
		st.buildValidationSummary(c, p, s)
	})
}

func (st *State) buildNodes(c *ui.Context, p Palette, keyPrefix string, s Surface, nodes []uischema.Node, compact bool) {
	st.buildNodesOpts(c, p, keyPrefix, s, nodes, compact, false)
}

func (st *State) buildNodesOpts(c *ui.Context, p Palette, keyPrefix string, s Surface, nodes []uischema.Node, compact, popover bool) {
	if len(nodes) == 0 {
		return
	}
	var draft *draftState
	if st != nil {
		draft = st.drafts[draftKey(s.Owner, s.Document.ID)]
	}
	for i, n := range nodes {
		nKey := fmt.Sprintf("%s-n%d", keyPrefix, i)
		switch n.Kind {
		case uischema.NodeText:
			renderTextNode(c, p, nKey, n, compact)
		case uischema.NodeBadge:
			renderBadgeNode(c, p, nKey, n)
		case uischema.NodeButton:
			st.renderButtonNode(c, p, nKey, s, n, compact || popover)
		case uischema.NodeToggle:
			st.renderToggleNode(c, p, nKey, s, n, draft, compact)
		case uischema.NodeInput:
			renderInputNode(c, p, nKey, s, n, draft)
		case uischema.NodeSelect:
			st.renderSelectNode(c, p, nKey, s, n, draft)
		case uischema.NodeShortcut:
			st.renderShortcutNode(c, p, nKey, s, n, draft)
		case uischema.NodeRow:
			st.renderRowNode(c, p, nKey, s, n, compact, popover)
		case uischema.NodeStack:
			st.renderStackNode(c, p, nKey, s, n, compact, popover)
		case uischema.NodeProgress:
			renderProgressNode(c, p, nKey, n, popover)
		case uischema.NodeCallout:
			st.renderCalloutNode(c, p, nKey, s, n, popover)
		case uischema.NodeDivider:
			renderDividerNode(c, p, nKey, n)
		case uischema.NodeKV:
			renderKVNode(c, p, nKey, n)
		}
	}
}

func renderTextNode(c *ui.Context, p Palette, key string, n uischema.Node, compact bool) {
	fontSize := theme.FontControl
	if compact {
		fontSize = theme.FontSmall
	}
	col := nodeTextColor(p, n.Tone, n.Muted)
	if n.Href != "" && n.Tone == "" && !n.Muted {
		col = p.Accent
	}
	el := ui.Text(c.Key(key), n.Text).FontSize(fontSize).LineHeight(1.45).TextColor(col)
	if n.Mono {
		el.Font("monospace")
	}
	if n.Tooltip != "" {
		el.Tooltip(n.Tooltip)
	} else if n.Href != "" {
		el.Tooltip(n.Href)
	}
}

func renderBadgeNode(c *ui.Context, p Palette, key string, n uischema.Node) {
	el := display.Badge(c, p, display.BadgeSpec{
		Key:  key,
		Text: n.Text,
		Tone: mapBadgeTone(n.EffectiveTone()),
		Dot:  true,
	})
	if n.Tooltip != "" {
		el.Tooltip(n.Tooltip)
	}
}

func (st *State) renderRowNode(c *ui.Context, p Palette, key string, s Surface, n uischema.Node, compact, popover bool) {
	gap := theme.Space8
	if compact {
		gap = theme.Space6
	}
	if n.Gap > 0 {
		gap = float32(n.Gap)
	}
	row := ui.Row(c.Key(key)).Gap(gap)
	if !compact {
		row.FillWidth()
	}
	if n.Wrap {
		row.Wrap()
	}
	applyRowAlign(row, n.Align)
	row.Children(func() {
		st.buildNodesOpts(c, p, key, s, n.Children, compact, popover)
	})
}

func (st *State) renderStackNode(c *ui.Context, p Palette, key string, s Surface, n uischema.Node, compact, popover bool) {
	gap := theme.Space6
	if n.Gap > 0 {
		gap = float32(n.Gap)
	}
	col := ui.Column(c.Key(key)).FillWidth().Gap(gap)
	applyStackAlign(col, n.Align)
	col.Children(func() {
		st.buildNodesOpts(c, p, key, s, n.Children, compact, popover)
	})
}

func renderProgressNode(c *ui.Context, p Palette, key string, n uischema.Node, inlineCaption bool) {
	fillCol := progressToneColor(p, n.Tone)
	col := ui.Column(c.Key(key)).FillWidth().Gap(theme.Space4)
	if !inlineCaption && n.Tooltip != "" {
		col.Tooltip(n.Tooltip)
	}
	col.Children(func() {
		if n.Indeterminate {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(theme.Space6).Children(func() {
				if n.Label != "" {
					ui.Text(c, n.Label).FontSize(theme.FontCaption).TextColor(p.InkMuted)
				}
				ui.Text(c, "进行中").FontSize(theme.FontLabel).TextColor(p.InkFaint)
			})
			ui.Box(c.Key(key + "-track")).FillWidth().Height(6).Radius(3).Background(p.Line).Clip().Children(func() {
				ui.Box(c.Key(key + "-indet")).Height(6).WidthPercent(36).Radius(3).
					Background(fillCol.Alpha(theme.Lerp(0.55, 0.70, p.DarkMix)))
			})
			if inlineCaption && strings.TrimSpace(n.Tooltip) != "" {
				ui.Text(c, n.Tooltip).FontSize(theme.FontMicro).LineHeight(1.35).TextColor(p.InkFaint)
			}
			return
		}
		val, _ := n.NumberValue()
		maxV := n.EffectiveMax()
		ratio := float32(0)
		if !math.IsNaN(val) && !math.IsInf(val, 0) && maxV > 0 {
			r := val / maxV
			if r < 0 {
				r = 0
			} else if r > 1 {
				r = 1
			}
			ratio = float32(r)
		}
		pctText := fmt.Sprintf("%d%%", int(ratio*100+0.5))
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(theme.Space6).Children(func() {
			if n.Label != "" {
				ui.Text(c, n.Label).FontSize(theme.FontCaption).TextColor(p.InkMuted)
			}
			ui.Text(c, pctText).FontSize(theme.FontCaption).FontFeatures("tnum").TextColor(p.InkMuted)
		})
		ui.Box(c.Key(key + "-track")).FillWidth().Height(6).Radius(3).Background(p.Line).Clip().Children(func() {
			ui.Box(c.Key(key + "-fill")).Height(6).WidthPercent(ratio * 100).Radius(3).Background(fillCol)
		})
		if inlineCaption && strings.TrimSpace(n.Tooltip) != "" {
			ui.Text(c, n.Tooltip).FontSize(theme.FontMicro).LineHeight(1.35).TextColor(p.InkFaint)
		}
	})
}

func (st *State) renderCalloutNode(c *ui.Context, p Palette, key string, s Surface, n uischema.Node, popover bool) {
	accent, bg, border := calloutColors(p, n.EffectiveTone())
	ui.Row(c.Key(key)).FillWidth().Padding(theme.Space8, theme.Space10).Gap(theme.Space8).
		AlignItems(ui.Start).Radius(p.RBtn).Background(bg).Border(1, border).Children(func() {
		ui.Box(c).Size(6, 6).Radius(3).Margin(5, 0, 0, 0).Background(accent).Shrink(0)
		ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space4).Children(func() {
			if n.Title != "" {
				ui.Text(c, n.Title).FontSize(theme.FontLabel).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
			}
			if n.Text != "" {
				ui.Text(c, n.Text).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.InkMuted)
			}
			if len(n.Children) > 0 {
				st.buildNodesOpts(c, p, key, s, n.Children, false, popover)
			}
		})
	})
}

func renderDividerNode(c *ui.Context, p Palette, key string, n uischema.Node) {
	if n.Label != "" {
		display.DividerRow(c, p, display.DividerRowSpec{Key: key, Text: n.Label})
		return
	}
	ui.Box(c.Key(key)).FillWidth().Height(1).Background(p.LineSoft)
}

func renderKVNode(c *ui.Context, p Palette, key string, n uischema.Node) {
	val, _ := n.StringValue()
	row := ui.Row(c.Key(key)).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(theme.Space8)
	if n.Tooltip != "" {
		row.Tooltip(n.Tooltip)
	} else if n.Href != "" {
		row.Tooltip(n.Href)
	}
	row.Children(func() {
		ui.Text(c, n.Key).FontSize(theme.FontCaption).TextColor(p.InkMuted).Shrink(0)
		valEl := ui.Text(c, val).FontSize(theme.FontCaption).TextColor(nodeTextColor(p, n.Tone, false)).Grow(1).MinWidth(0)
		if n.Mono {
			valEl.Font("monospace")
		}
	})
}

func applyRowAlign(row ui.Element, align string) {
	switch align {
	case "start":
		row.AlignItems(ui.Start)
	case "end":
		row.AlignItems(ui.End)
	case "stretch":
		row.AlignItems(ui.Stretch)
	case "between":
		row.AlignItems(ui.Center).Justify(ui.SpaceBetween)
	default:
		row.AlignItems(ui.Center)
	}
}

func applyStackAlign(col ui.Element, align string) {
	switch align {
	case "start":
		col.AlignItems(ui.Start)
	case "center":
		col.AlignItems(ui.Center)
	case "end":
		col.AlignItems(ui.End)
	case "between":
		col.Justify(ui.SpaceBetween)
	default:
		col.AlignItems(ui.Stretch)
	}
}

func mapBadgeTone(tone uischema.Tone) display.BadgeTone {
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

func nodeTextColor(p Palette, tone uischema.Tone, muted bool) ui.Color {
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
		if muted {
			return p.InkMuted
		}
		return p.Ink
	}
}

func progressToneColor(p Palette, tone uischema.Tone) ui.Color {
	switch tone {
	case uischema.ToneSuccess:
		return p.Ok
	case uischema.ToneWarning:
		return p.Warning
	case uischema.ToneDanger:
		return p.Danger
	case uischema.ToneNeutral:
		return p.InkMuted
	default:
		return p.Accent
	}
}

func calloutColors(p Palette, tone uischema.Tone) (accent, bg, border ui.Color) {
	switch tone {
	case uischema.ToneInfo:
		accent = p.Accent
	case uischema.ToneSuccess:
		accent = p.Ok
	case uischema.ToneWarning:
		accent = p.Warning
	case uischema.ToneDanger:
		accent = p.Danger
	default:
		return p.InkMuted, p.Elevated, p.LineSoft
	}
	bg = accent.Alpha(theme.Lerp(0.08, 0.12, p.DarkMix))
	border = accent.Alpha(theme.Lerp(0.22, 0.30, p.DarkMix))
	return accent, bg, border
}
