// render_inline_actions.go 实现纯图标 composer_item / reply_action 按钮、native_settings 左右分栏动作行及节点辅助工具。
package pluginsurface

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func hasToneNodes(nodes []uischema.Node, tone uischema.Tone) bool {
	for _, n := range nodes {
		if n.Tone == tone {
			return true
		}
		if len(n.Children) > 0 && hasToneNodes(n.Children, tone) {
			return true
		}
	}
	return false
}

func isIconOnlySurface(doc uischema.Document) bool {
	return len(doc.Nodes) == 0 &&
		strings.TrimSpace(doc.Title) == "" &&
		strings.TrimSpace(doc.Badge) == "" &&
		strings.TrimSpace(doc.Icon) != ""
}

func (st *State) renderIconOnlyComposerButtonReactive(keyPrefix string, ms *mountedSurface) {
	guard := newActionPressGuard()
	actionIDFn := func() string { return ms.surfPeek().Document.ID }
	disabledFn := func() bool { return ms.surf().Document.Disabled }
	tipFn := func() string { return st.inlineTooltip(ms.surf()) }
	lblFn := func() string {
		surf := ms.surf()
		if lbl := strings.TrimSpace(st.inlineTooltip(surf)); lbl != "" {
			return lbl
		}
		return surf.Document.ID
	}
	iconMemo := ui.NewMemo(func() string {
		return strings.ToLower(strings.TrimSpace(ms.surf().Document.Icon))
	})

	el := primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:          keyPrefix + "-icon-btn",
		Label:        lblFn,
		Tooltip:      tipFn,
		Tone:         primitive.ToneSubtle,
		CustomRadius: 14,
		Width:        28,
		Height:       28,
		ShrinkZero:   true,
		Align:        s.Center,
		Justify:      s.Center,
		Disabled:     disabledFn,
		ExtraStyle: []s.Attr{
			s.Dynamic(func() s.Attr {
				if disabledFn() {
					return s.Opacity(0.45)
				}
				return s.Of()
			}),
		},
		OnClick: func() { guard.submitClick(ms, actionIDFn) },
		Children: func(primitive.InteractiveState) {
			ui.DynamicOn(iconMemo.Get, func(name string) {
				ui.Icon(icons.ByName(name)).Style(s.Width(15), s.Height(15))
			})
		},
	})
	guard.attachPress(el, ms, actionIDFn)
	bindDisplayedSurface(el, ms)
}

// renderIconOnlyReplyActionButtonReactive 对齐原版消息回复底栏图标按钮规格（26x26、12.5px 图标、RBtn 圆角与告警着色）。
func (st *State) renderIconOnlyReplyActionButtonReactive(keyPrefix string, ms *mountedSurface) {
	r := theme.Reader()
	guard := newActionPressGuard()
	actionIDFn := func() string { return ms.surfPeek().Document.ID }
	disabledFn := func() bool { return ms.surf().Document.Disabled }
	tipFn := func() string { return st.inlineTooltip(ms.surf()) }
	lblFn := func() string {
		surf := ms.surf()
		if lbl := strings.TrimSpace(st.inlineTooltip(surf)); lbl != "" {
			return lbl
		}
		return surf.Document.ID
	}
	iconMemo := ui.NewMemo(func() string {
		return strings.ToLower(strings.TrimSpace(ms.surf().Document.Icon))
	})

	el := primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:        keyPrefix + "-reply-icon-btn",
		Label:      lblFn,
		Tooltip:    tipFn,
		Tone:       primitive.ToneSubtle,
		Radius:     primitive.RadiusBtn,
		PressScale: theme.PressScaleDown,
		Width:      26,
		Height:     26,
		ShrinkZero: true,
		Align:      s.Center,
		Justify:    s.Center,
		Disabled:   disabledFn,
		ExtraStyle: []s.Attr{
			s.Dynamic(func() s.Attr {
				if disabledFn() {
					return s.Opacity(0.45)
				}
				return s.Of()
			}),
		},
		OnClick: func() { guard.submitClick(ms, actionIDFn) },
		Children: func(ist primitive.InteractiveState) {
			ui.DynamicOn(iconMemo.Get, func(name string) {
				ui.Icon(icons.ByName(name)).Style(
					s.Width(12.5), s.Height(12.5),
					s.TextColor(func() s.Color {
						sub := strings.ToLower(strings.TrimSpace(ms.surf().Document.Subtitle))
						cur := r.Get()
						switch sub {
						case "danger":
							return cur.Danger
						case "warning":
							return cur.Warning
						}
						if name == "shield-alert" {
							return cur.Warning
						}
						return ist.IconColor()
					}),
				)
			})
		},
	})
	guard.attachPress(el, ms, actionIDFn)
	bindDisplayedSurface(el, ms)
}

func (st *State) renderSettingsActionRowReactive(key string, ms *mountedSurface, nodeFn func() uischema.Node) {
	r := theme.Reader()
	leftIsStack := ui.NewMemo(func() bool {
		ch := nodeFn().Children
		return len(ch) > 0 && ch[0].Kind == uischema.NodeStack
	})
	ui.Row().Key(key+"-act-row").Style(
		s.Width(s.Fill), s.Padding(13, theme.Space16), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.Space12),
	).Children(func() {
		ui.Show(func() bool { return len(nodeFn().Children) > 0 }, func() {
			ui.Show(leftIsStack.Get, func() {
				ui.Column().Key(key+"-act-l").Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
					forKeyedNodes(func() []uischema.Node {
						ch := nodeFn().Children
						if len(ch) == 0 {
							return nil
						}
						return ch[0].Children
					}, func(nk string, initCh uischema.Node, chFn func() uischema.Node, isFirst func() bool) {
						if initCh.Kind == uischema.NodeText {
							ui.Text(func() string { return chFn().Text }).Key(key + "-l-" + nk).Style(
								theme.StyleOf(r, func(cur theme.Palette) s.Attr {
									ch := chFn()
									if isFirst() && !ch.Muted && ch.Tone == "" {
										return s.Of(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(cur.Ink))
									}
									attrs := []s.Attr{
										s.FontSize(theme.FontCaption),
										s.LineHeight(1.4),
										s.TextColor(nodeTextColor(cur, ch.Tone, true)),
									}
									if ch.Mono {
										attrs = append(attrs, s.Font("monospace"))
									}
									return s.Of(attrs...)
								}),
							)
							return
						}
						st.renderKeyedNode(key+"-l-"+nk, ms, initCh, chFn, nodeRenderMode{})
					})
				})
			}, func() {
				ui.Box().Key(key+"-act-l").Style(s.Grow(1), s.MinWidth(0)).Children(func() {
					st.buildNodesReactive(key+"-l", ms, func() []uischema.Node {
						ch := nodeFn().Children
						if len(ch) == 0 {
							return nil
						}
						return ch[:1]
					}, nodeRenderMode{})
				})
			})
		})

		ui.Show(func() bool { return len(nodeFn().Children) > 1 }, func() {
			ui.Row().Key(key+"-act-r").Style(s.Align(s.Center), s.Gap(theme.Space6), s.NoShrink(true)).Children(func() {
				forKeyedNodes(func() []uischema.Node {
					ch := nodeFn().Children
					if len(ch) <= 1 {
						return nil
					}
					return ch[1:]
				}, func(nk string, initCh uischema.Node, chFn func() uischema.Node, _ func() bool) {
					st.renderSettingsRowTrailingReactive(key+"-r-"+nk, ms, initCh, chFn)
				})
			})
		})
	})
}

func keyedNodeKeys(list []keyedNode) []string {
	if len(list) == 0 {
		return nil
	}
	out := make([]string, len(list))
	for i, kn := range list {
		out[i] = kn.key
	}
	return out
}

func (st *State) renderSettingsRowTrailingReactive(key string, ms *mountedSurface, initNode uischema.Node, nodeFn func() uischema.Node) {
	switch initNode.Kind {
	case uischema.NodeButton:
		st.renderSettingsToolbarButtonReactive(key, ms, initNode, nodeFn)
	case uischema.NodeBadge:
		renderBadgeNodeReactive(key, nodeFn)
	case uischema.NodeRow:
		ui.Row().Key(key).Style(s.Align(s.Center), s.Gap(theme.Space6), s.NoShrink(true)).Children(func() {
			forKeyedNodes(func() []uischema.Node { return nodeFn().Children }, func(nk string, initCh uischema.Node, chFn func() uischema.Node, _ func() bool) {
				st.renderSettingsRowTrailingReactive(key+"-"+nk, ms, initCh, chFn)
			})
		})
	default:
		st.renderKeyedNode(key, ms, initNode, nodeFn, nodeRenderMode{compact: true})
	}
}
