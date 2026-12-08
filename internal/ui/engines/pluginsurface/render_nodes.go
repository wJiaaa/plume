// render_nodes.go 实现 12 类 uischema.NodeKind 的递归分发与展示/容器类节点渲染（text/badge/row/stack/progress/callout/divider/kv）。
package pluginsurface

import (
	"fmt"
	"math"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/wJiaaa/plume/pkg/uischema"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/theme"
)

// BuildPopoverBody 在宿主提供的浮层容器内直接渲染插件声明式文档节点（不重复包裹卡片外框与插件卡片头）。
// 进度条节点的 Tooltip 会内联展示为次级说明行，按钮采用紧凑尺寸以贴合窄浮层排版。
func (st *State) BuildPopoverBody(p Palette, surf Surface) {
	doc := surf.Document
	kp := surfaceKeyPrefix(surf)
	attrs := []s.Attr{s.Width(s.Fill), s.Padding(8, 12, 10, 12), s.Gap(theme.Space8)}
	if doc.Disabled {
		attrs = append(attrs, s.Opacity(0.55))
	}
	ui.Column().Key(kp + "-popover-body").Style(attrs...).Children(func() {
		if len(doc.Nodes) > 0 {
			st.buildNodesOpts(p, kp, surf, doc.Nodes, false, true)
		} else if tip := strings.TrimSpace(doc.Tooltip); tip != "" {
			ui.Text(tip).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(p.InkMuted))
		}
		st.buildValidationSummary(p, surf)
	})
}

func (st *State) buildNodes(p Palette, keyPrefix string, surf Surface, nodes []uischema.Node, compact bool) {
	st.buildNodesOpts(p, keyPrefix, surf, nodes, compact, false)
}

func (st *State) buildNodesOpts(p Palette, keyPrefix string, surf Surface, nodes []uischema.Node, compact, popover bool) {
	if len(nodes) == 0 {
		return
	}
	var draft *draftState
	if st != nil {
		draft = st.drafts[draftKey(surf.Owner, surf.Document.ID)]
	}
	for i, n := range nodes {
		nKey := fmt.Sprintf("%s-n%d", keyPrefix, i)
		switch n.Kind {
		case uischema.NodeText:
			renderTextNode(p, nKey, n, compact)
		case uischema.NodeBadge:
			renderBadgeNode(p, nKey, n)
		case uischema.NodeButton:
			st.renderButtonNode(p, nKey, surf, n, compact || popover)
		case uischema.NodeToggle:
			st.renderToggleNode(p, nKey, surf, n, draft, compact)
		case uischema.NodeInput:
			renderInputNode(p, nKey, surf, n, draft)
		case uischema.NodeSelect:
			st.renderSelectNode(p, nKey, surf, n, draft)
		case uischema.NodeShortcut:
			st.renderShortcutNode(p, nKey, surf, n, draft)
		case uischema.NodeRow:
			st.renderRowNode(p, nKey, surf, n, compact, popover)
		case uischema.NodeStack:
			st.renderStackNode(p, nKey, surf, n, compact, popover)
		case uischema.NodeProgress:
			renderProgressNode(p, nKey, n, popover)
		case uischema.NodeCallout:
			st.renderCalloutNode(p, nKey, surf, n, popover)
		case uischema.NodeDivider:
			renderDividerNode(p, nKey, n)
		case uischema.NodeKV:
			renderKVNode(p, nKey, n)
		}
	}
}

func renderTextNode(p Palette, key string, n uischema.Node, compact bool) {
	fontSize := theme.FontControl
	if compact {
		fontSize = theme.FontSmall
	}
	col := nodeTextColor(p, n.Tone, n.Muted)
	if n.Href != "" && n.Tone == "" && !n.Muted {
		col = p.Accent
	}
	attrs := []s.Attr{s.FontSize(fontSize), s.LineHeight(1.45), s.TextColor(col)}
	if n.Mono {
		attrs = append(attrs, s.Font("monospace"))
	}
	el := ui.Text(n.Text).Key(key).Style(attrs...)
	if n.Tooltip != "" {
		el.Tooltip(n.Tooltip)
	} else if n.Href != "" {
		el.Tooltip(n.Href)
	}
}

func renderBadgeNode(p Palette, key string, n uischema.Node) {
	el := display.Badge(p, display.BadgeSpec{
		Key:  key,
		Text: n.Text,
		Tone: mapBadgeTone(n.EffectiveTone()),
		Dot:  true,
	})
	if n.Tooltip != "" {
		el.Tooltip(n.Tooltip)
	}
}

func (st *State) renderRowNode(p Palette, key string, surf Surface, n uischema.Node, compact, popover bool) {
	gap := theme.Space8
	if compact {
		gap = theme.Space6
	}
	if n.Gap > 0 {
		gap = float32(n.Gap)
	}
	attrs := []s.Attr{s.Gap(gap), rowAlignAttr(n.Align)}
	if !compact {
		attrs = append(attrs, s.Width(s.Fill))
	}
	if n.Wrap {
		attrs = append(attrs, s.Wrap(true))
	}
	ui.Row().Key(key).Style(attrs...).Children(func() {
		st.buildNodesOpts(p, key, surf, n.Children, compact, popover)
	})
}

func (st *State) renderStackNode(p Palette, key string, surf Surface, n uischema.Node, compact, popover bool) {
	gap := theme.Space6
	if n.Gap > 0 {
		gap = float32(n.Gap)
	}
	ui.Column().Key(key).Style(s.Width(s.Fill), s.Gap(gap), stackAlignAttr(n.Align)).Children(func() {
		st.buildNodesOpts(p, key, surf, n.Children, compact, popover)
	})
}

func renderProgressNode(p Palette, key string, n uischema.Node, inlineCaption bool) {
	fillCol := progressToneColor(p, n.Tone)
	col := ui.Column().Key(key).Style(s.Width(s.Fill), s.Gap(theme.Space4))
	if !inlineCaption && n.Tooltip != "" {
		col.Tooltip(n.Tooltip)
	}
	col.Children(func() {
		if n.Indeterminate {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.Space6)).Children(func() {
				if n.Label != "" {
					ui.Text(n.Label).Style(s.FontSize(theme.FontCaption), s.TextColor(p.InkMuted))
				}
				ui.Text("进行中").Style(s.FontSize(theme.FontLabel), s.TextColor(p.InkFaint))
			})
			ui.Box().Key(key+"-track").Style(
				s.Width(s.Fill), s.Height(6), s.Radius(3), s.Background(p.Line), s.Overflow(s.Clip),
			).Children(func() {
				ui.Box().Key(key+"-indet").Style(
					s.Height(6), s.Width(s.Percent(36)), s.Radius(3),
					s.Background(fillCol.Alpha(theme.Lerp(0.55, 0.70, p.DarkMix))),
				)
			})
			if inlineCaption && strings.TrimSpace(n.Tooltip) != "" {
				ui.Text(n.Tooltip).Style(s.FontSize(theme.FontMicro), s.LineHeight(1.35), s.TextColor(p.InkFaint))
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
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.Space6)).Children(func() {
			if n.Label != "" {
				ui.Text(n.Label).Style(s.FontSize(theme.FontCaption), s.TextColor(p.InkMuted))
			}
			ui.Text(pctText).Style(s.FontSize(theme.FontCaption), s.FontFeatures("tnum"), s.TextColor(p.InkMuted))
		})
		ui.Box().Key(key+"-track").Style(
			s.Width(s.Fill), s.Height(6), s.Radius(3), s.Background(p.Line), s.Overflow(s.Clip),
		).Children(func() {
			ui.Box().Key(key+"-fill").Style(
				s.Height(6), s.Width(s.Percent(ratio*100)), s.Radius(3), s.Background(fillCol),
			)
		})
		if inlineCaption && strings.TrimSpace(n.Tooltip) != "" {
			ui.Text(n.Tooltip).Style(s.FontSize(theme.FontMicro), s.LineHeight(1.35), s.TextColor(p.InkFaint))
		}
	})
}

func (st *State) renderCalloutNode(p Palette, key string, surf Surface, n uischema.Node, popover bool) {
	accent, bg, border := calloutColors(p, n.EffectiveTone())
	ui.Row().Key(key).Style(
		s.Width(s.Fill), s.Padding(theme.Space8, theme.Space10), s.Gap(theme.Space8),
		s.Align(s.Start), s.Radius(p.RBtn), s.Background(bg), s.BorderWidth(1), s.BorderColor(border),
	).Children(func() {
		ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Margin(5, 0, 0, 0), s.Background(accent), s.NoShrink(true))
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space4)).Children(func() {
			if n.Title != "" {
				ui.Text(n.Title).Style(s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink))
			}
			if n.Text != "" {
				ui.Text(n.Text).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(p.InkMuted))
			}
			if len(n.Children) > 0 {
				st.buildNodesOpts(p, key, surf, n.Children, false, popover)
			}
		})
	})
}

func renderDividerNode(p Palette, key string, n uischema.Node) {
	if n.Label != "" {
		display.DividerRow(p, display.DividerRowSpec{Key: key, Text: n.Label})
		return
	}
	ui.Box().Key(key).Style(s.Width(s.Fill), s.Height(1), s.Background(p.LineSoft))
}

func renderKVNode(p Palette, key string, n uischema.Node) {
	val, _ := n.StringValue()
	row := ui.Row().Key(key).Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.Space8))
	if n.Tooltip != "" {
		row.Tooltip(n.Tooltip)
	} else if n.Href != "" {
		row.Tooltip(n.Href)
	}
	row.Children(func() {
		ui.Text(n.Key).Style(s.FontSize(theme.FontCaption), s.TextColor(p.InkMuted), s.NoShrink(true))
		valAttrs := []s.Attr{
			s.FontSize(theme.FontCaption),
			s.TextColor(nodeTextColor(p, n.Tone, false)),
			s.Grow(1),
			s.MinWidth(0),
		}
		if n.Mono {
			valAttrs = append(valAttrs, s.Font("monospace"))
		}
		ui.Text(val).Style(valAttrs...)
	})
}

func rowAlignAttr(align string) s.Attr {
	switch align {
	case "start":
		return s.Align(s.Start)
	case "end":
		return s.Align(s.End)
	case "stretch":
		return s.Align(s.Stretch)
	case "between":
		return s.Of(s.Align(s.Center), s.Justify(s.SpaceBetween))
	default:
		return s.Align(s.Center)
	}
}

func stackAlignAttr(align string) s.Attr {
	switch align {
	case "start":
		return s.Align(s.Start)
	case "center":
		return s.Align(s.Center)
	case "end":
		return s.Align(s.End)
	case "between":
		return s.Justify(s.SpaceBetween)
	default:
		return s.Align(s.Stretch)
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

func nodeTextColor(p Palette, tone uischema.Tone, muted bool) s.Color {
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

func progressToneColor(p Palette, tone uischema.Tone) s.Color {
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

func calloutColors(p Palette, tone uischema.Tone) (accent, bg, border s.Color) {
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
