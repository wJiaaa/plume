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
func (st *State) BuildPopoverBody(surf Surface) {
	r := theme.Reader()
	doc := surf.Document
	kp := surfaceKeyPrefix(surf)
	attrs := []s.Attr{s.Width(s.Fill), s.Padding(8, 12, 10, 12), s.Gap(theme.Space8)}
	if doc.Disabled {
		attrs = append(attrs, s.Opacity(0.55))
	}
	ui.Column().Key(kp + "-popover-body").Style(attrs...).Children(func() {
		if len(doc.Nodes) > 0 {
			st.buildNodesWithMode(kp, surf, doc.Nodes, nodeRenderMode{popover: true})
		} else if tip := strings.TrimSpace(doc.Tooltip); tip != "" {
			ui.Text(tip).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(theme.ColorOf(r, colorInkMuted)))
		}
		st.buildValidationSummary(surf)
	})
}

type nodeRenderMode struct {
	compact bool
	popover bool
}

func (st *State) buildNodes(keyPrefix string, surf Surface, nodes []uischema.Node, compact bool) {
	st.buildNodesWithMode(keyPrefix, surf, nodes, nodeRenderMode{compact: compact})
}

func (st *State) buildNodesWithMode(keyPrefix string, surf Surface, nodes []uischema.Node, mode nodeRenderMode) {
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
			renderTextNode(nKey, n, mode.compact)
		case uischema.NodeBadge:
			renderBadgeNode(nKey, n)
		case uischema.NodeButton:
			st.renderButtonNode(nKey, surf, n, mode.compact || mode.popover)
		case uischema.NodeToggle:
			st.renderToggleNode(nKey, surf, n, draft, mode.compact)
		case uischema.NodeInput:
			renderInputNode(nKey, surf, n, draft)
		case uischema.NodeSelect:
			st.renderSelectNode(nKey, surf, n, draft)
		case uischema.NodeShortcut:
			st.renderShortcutNode(nKey, surf, n, draft)
		case uischema.NodeRow:
			st.renderRowNode(nKey, surf, n, mode)
		case uischema.NodeStack:
			st.renderStackNode(nKey, surf, n, mode)
		case uischema.NodeProgress:
			renderProgressNode(nKey, n, mode.popover)
		case uischema.NodeCallout:
			st.renderCalloutNode(nKey, surf, n, mode.popover)
		case uischema.NodeDivider:
			renderDividerNode(nKey, n)
		case uischema.NodeKV:
			renderKVNode(nKey, n)
		}
	}
}

func renderTextNode(key string, n uischema.Node, compact bool) {
	r := theme.Reader()
	fontSize := theme.FontControl
	if compact {
		fontSize = theme.FontSmall
	}
	tone, muted, hasHref := n.Tone, n.Muted, n.Href != ""
	colFn := theme.ColorOf(r, func(cur theme.Palette) s.Color {
		if hasHref && tone == "" && !muted {
			return cur.Accent
		}
		return nodeTextColor(cur, tone, muted)
	})
	attrs := []s.Attr{s.FontSize(fontSize), s.LineHeight(1.45), s.TextColor(colFn)}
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

func renderBadgeNode(key string, n uischema.Node) {
	el := display.Badge(display.BadgeSpec{
		Key:  key,
		Text: func() string { return n.Text },
		Tone: mapBadgeTone(n.EffectiveTone()),
		Dot:  true,
	})
	if n.Tooltip != "" {
		el.Tooltip(n.Tooltip)
	}
}

func (st *State) renderRowNode(key string, surf Surface, n uischema.Node, mode nodeRenderMode) {
	gap := theme.Space8
	if mode.compact {
		gap = theme.Space6
	}
	if n.Gap > 0 {
		gap = float32(n.Gap)
	}
	attrs := []s.Attr{s.Gap(gap), rowAlignAttr(n.Align)}
	if !mode.compact {
		attrs = append(attrs, s.Width(s.Fill))
	}
	if n.Wrap {
		attrs = append(attrs, s.Wrap(true))
	}
	ui.Row().Key(key).Style(attrs...).Children(func() {
		st.buildNodesWithMode(key, surf, n.Children, mode)
	})
}

func (st *State) renderStackNode(key string, surf Surface, n uischema.Node, mode nodeRenderMode) {
	gap := theme.Space6
	if n.Gap > 0 {
		gap = float32(n.Gap)
	}
	ui.Column().Key(key).Style(s.Width(s.Fill), s.Gap(gap), stackAlignAttr(n.Align)).Children(func() {
		st.buildNodesWithMode(key, surf, n.Children, mode)
	})
}

func renderProgressNode(key string, n uischema.Node, inlineCaption bool) {
	r := theme.Reader()
	tone := n.Tone
	col := ui.Column().Key(key).Style(s.Width(s.Fill), s.Gap(theme.Space4))
	if !inlineCaption && n.Tooltip != "" {
		col.Tooltip(n.Tooltip)
	}
	col.Children(func() {
		if n.Indeterminate {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.Space6)).Children(func() {
				if n.Label != "" {
					ui.Text(n.Label).Style(s.FontSize(theme.FontCaption), s.TextColor(theme.ColorOf(r, colorInkMuted)))
				}
				ui.Text("进行中").Style(s.FontSize(theme.FontLabel), s.TextColor(theme.ColorOf(r, colorInkFaint)))
			})
			ui.Box().Key(key+"-track").Style(
				s.Width(s.Fill), s.Height(6), s.Radius(3), s.Background(theme.ColorOf(r, colorLine)), s.Overflow(s.Clip),
			).Children(func() {
				ui.Box().Key(key+"-indet").Style(
					s.Height(6), s.Width(s.Percent(36)), s.Radius(3),
					s.Background(progressBarColorOf(r, tone, true)),
				)
			})
			if inlineCaption && strings.TrimSpace(n.Tooltip) != "" {
				ui.Text(n.Tooltip).Style(s.FontSize(theme.FontMicro), s.LineHeight(1.35), s.TextColor(theme.ColorOf(r, colorInkFaint)))
			}
			return
		}
		val, _ := n.NumberValue()
		maxV := n.EffectiveMax()
		ratio := float32(0)
		if !math.IsNaN(val) && !math.IsInf(val, 0) && maxV > 0 {
			rv := val / maxV
			if rv < 0 {
				rv = 0
			} else if rv > 1 {
				rv = 1
			}
			ratio = float32(rv)
		}
		pctText := fmt.Sprintf("%d%%", int(ratio*100+0.5))
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.Space6)).Children(func() {
			if n.Label != "" {
				ui.Text(n.Label).Style(s.FontSize(theme.FontCaption), s.TextColor(theme.ColorOf(r, colorInkMuted)))
			}
			ui.Text(pctText).Style(s.FontSize(theme.FontCaption), s.FontFeatures("tnum"), s.TextColor(theme.ColorOf(r, colorInkMuted)))
		})
		ui.Box().Key(key+"-track").Style(
			s.Width(s.Fill), s.Height(6), s.Radius(3), s.Background(theme.ColorOf(r, colorLine)), s.Overflow(s.Clip),
		).Children(func() {
			ui.Box().Key(key+"-fill").Style(
				s.Height(6), s.Width(s.Percent(ratio*100)), s.Radius(3),
				s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return progressToneColor(cur, tone) })),
			)
		})
		if inlineCaption && strings.TrimSpace(n.Tooltip) != "" {
			ui.Text(n.Tooltip).Style(s.FontSize(theme.FontMicro), s.LineHeight(1.35), s.TextColor(theme.ColorOf(r, colorInkFaint)))
		}
	})
}

func (st *State) renderCalloutNode(key string, surf Surface, n uischema.Node, popover bool) {
	r := theme.Reader()
	tone := n.EffectiveTone()
	ui.Row().Key(key).Style(
		s.Width(s.Fill), s.Padding(theme.Space8, theme.Space10), s.Gap(theme.Space8),
		s.Align(s.Start), s.BorderWidth(1), calloutBoxStyle(r, tone, false),
	).Children(func() {
		ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Margin(5, 0, 0, 0), s.Background(calloutAccentOf(r, tone)), s.NoShrink(true))
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space4)).Children(func() {
			if n.Title != "" {
				ui.Text(n.Title).Style(s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightSemibold), s.TextColor(theme.ColorOf(r, colorInk)))
			}
			if n.Text != "" {
				ui.Text(n.Text).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(theme.ColorOf(r, colorInkMuted)))
			}
			if len(n.Children) > 0 {
				st.buildNodesWithMode(key, surf, n.Children, nodeRenderMode{popover: popover})
			}
		})
	})
}

func renderDividerNode(key string, n uischema.Node) {
	if n.Label != "" {
		display.DividerRow(display.DividerRowSpec{Key: key, Text: func() string { return n.Label }})
		return
	}
	r := theme.Reader()
	ui.Box().Key(key).Style(s.Width(s.Fill), s.Height(1), s.Background(theme.ColorOf(r, colorLineSoft)))
}

func renderKVNode(key string, n uischema.Node) {
	r := theme.Reader()
	tone := n.Tone
	val, _ := n.StringValue()
	row := ui.Row().Key(key).Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.Space8))
	if n.Tooltip != "" {
		row.Tooltip(n.Tooltip)
	} else if n.Href != "" {
		row.Tooltip(n.Href)
	}
	row.Children(func() {
		ui.Text(n.Key).Style(s.FontSize(theme.FontCaption), s.TextColor(theme.ColorOf(r, colorInkMuted)), s.NoShrink(true))
		valAttrs := []s.Attr{
			s.FontSize(theme.FontCaption),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return nodeTextColor(cur, tone, false) })),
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

func nodeTextColor(p theme.Palette, tone uischema.Tone, muted bool) s.Color {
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

func progressToneColor(p theme.Palette, tone uischema.Tone) s.Color {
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

func calloutColors(p theme.Palette, tone uischema.Tone) (accent, bg, border s.Color) {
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
