// render_inline_actions.go 实现按钮节点（常规与纯图标响应式图标切换）、composer_item / reply_action 纯图标按钮与 native_settings 左右分栏动作行。
package pluginsurface

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func renderReactiveControlIcon(iconMemo *ui.Memo[string], size float32, extra ...s.Attr) {
	attrs := make([]s.Attr, 0, 2+len(extra))
	attrs = append(attrs, s.Width(size), s.Height(size))
	attrs = append(attrs, extra...)
	ui.Show(func() bool { return iconMemo.Get() != "" }, func() {
		ui.Icon(func() *ui.SVG {
			if name := iconMemo.Get(); name != "" {
				return icons.ByName(name)
			}
			return nil
		}).Style(attrs...)
	})
}

func mapActionBoxTone(st uischema.ActionStyle) primitive.BoxTone {
	switch st {
	case uischema.StylePrimary:
		return primitive.ToneAccent
	case uischema.StyleGhost:
		return primitive.ToneSubtle
	case uischema.StyleDanger:
		return primitive.ToneDanger
	default:
		return primitive.ToneSecondary
	}
}

func (st *State) renderButtonNodeReactive(key string, ms *mountedSurface, initNode uischema.Node, nodeFn func() uischema.Node, compact bool) {
	if initNode.Presentation == "icon" && strings.TrimSpace(initNode.Icon) != "" {
		st.renderIconButtonNodeReactive(key, ms, initNode, nodeFn, compact)
		return
	}
	height := theme.HeightMD
	padX := theme.Space10
	fontSize := theme.FontSmall
	gap := theme.Space6
	iconSize := float32(13.5)
	radius := primitive.RadiusBtn
	if compact {
		height = theme.HeightSM
		padX = theme.Space8
		fontSize = theme.FontLabel
		gap = theme.Space4
		iconSize = 12
		radius = primitive.RadiusSM
	}
	styleMemo := ui.NewMemo(func() uischema.ActionStyle { return nodeFn().EffectiveStyle() })
	iconMemo := ui.NewMemo(func() string { return strings.TrimSpace(nodeFn().Icon) })
	labelFn := func() string { return nodeFn().Label }
	tipFn := func() string {
		n := nodeFn()
		if n.Tooltip != "" {
			return n.Tooltip
		}
		return n.Href
	}
	disabledFn := func() bool { return ms.surf().Document.Disabled || nodeFn().Disabled }

	ui.DynamicOn(styleMemo.Get, func(actStyle uischema.ActionStyle) {
		guard := newActionPressGuard()
		actionIDFn := func() string { return initNode.ID }
		// 保持外层按钮常驻不重建，通过 ui.Show + ui.Icon(func) 响应式切换图标，避免破坏按压修订守卫。
		btn := primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:        key + "-btn-" + initNode.ID,
			Label:      labelFn,
			Tooltip:    tipFn,
			Tone:       mapActionBoxTone(actStyle),
			Radius:     radius,
			Height:     height,
			Padding:    s.Padding(0, padX),
			Justify:    s.Center,
			PressScale: theme.PressScaleDown,
			Disabled:   disabledFn,
			ExtraStyle: []s.Attr{s.Disabled(s.Opacity(0.42))},
			OnClick:    func() { guard.submitClick(ms, actionIDFn) },
			Children: func(_ primitive.InteractiveState) {
				ui.Row().Style(s.Align(s.Center), s.Gap(gap)).Children(func() {
					renderReactiveControlIcon(iconMemo, iconSize, s.NoShrink(true))
					ui.Text(labelFn).Style(
						s.FontSize(fontSize),
						s.FontWeight(theme.WeightRegular),
						s.TextBoxTrim(s.TrimBoth),
						s.TextBoxEdge(s.EdgeIdeographic),
						s.SingleLine(true),
					)
				})
			},
		})
		guard.attachPress(btn, ms, actionIDFn)
	})
}

func (st *State) renderIconButtonNodeReactive(key string, ms *mountedSurface, initNode uischema.Node, nodeFn func() uischema.Node, compact bool) {
	r := theme.Reader()
	styleMemo := ui.NewMemo(func() uischema.ActionStyle { return nodeFn().EffectiveStyle() })
	iconMemo := ui.NewMemo(func() string { return strings.TrimSpace(nodeFn().Icon) })
	labelFn := func() string { return nodeFn().Label }
	tipFn := func() string {
		n := nodeFn()
		if n.Tooltip != "" {
			return n.Tooltip
		}
		return n.Label
	}
	disabledFn := func() bool { return ms.surf().Document.Disabled || nodeFn().Disabled }

	ui.DynamicOn(styleMemo.Get, func(actStyle uischema.ActionStyle) {
		guard := newActionPressGuard()
		actionIDFn := func() string { return initNode.ID }
		if actStyle == uischema.StyleSecondary {
			btn := primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key:        key + "-ibtn-" + initNode.ID,
				Label:      labelFn,
				Tooltip:    tipFn,
				Tone:       primitive.ToneBare,
				Radius:     primitive.RadiusBtn,
				Width:      theme.HeightCompact,
				Height:     theme.HeightCompact,
				Align:      s.Center,
				Justify:    s.Center,
				ShrinkZero: true,
				Disabled:   disabledFn,
				ExtraStyle: []s.Attr{
					s.Background(s.Transparent), s.BorderWidth(1),
					theme.StyleOf(r, func(cur theme.Palette) s.Attr {
						return s.Of(
							s.BorderColor(cur.Line),
							s.TextColor(cur.Ink),
							s.Hover(s.Background(cur.CardHover), s.BorderColor(cur.InkFaint)),
							s.Pressed(s.Background(cur.Elevated), s.BorderColor(cur.InkFaint)),
						)
					}),
				},
				OnClick: func() { guard.submitClick(ms, actionIDFn) },
				Children: func(_ primitive.InteractiveState) {
					renderReactiveControlIcon(iconMemo, 13)
				},
			})
			guard.attachPress(btn, ms, actionIDFn)
			return
		}
		size, iconSize := theme.HeightXS, float32(13)
		if compact {
			size, iconSize = 20, 12
		}
		boxTone := primitive.ToneSubtle
		var surfaceExtra []s.Attr
		switch actStyle {
		case uischema.StyleDanger:
			boxTone = primitive.ToneDangerGhost
			surfaceExtra = append(surfaceExtra, s.Dynamic(func() s.Attr {
				if disabledFn() {
					return s.Attr{}
				}
				return s.TextColor(r.Get().Icon)
			}))
		case uischema.StylePrimary:
			boxTone = primitive.ToneActiveAccent
			surfaceExtra = append(surfaceExtra, s.Dynamic(func() s.Attr {
				cur := r.Get()
				if disabledFn() {
					return s.TextColor(cur.Accent.Alpha(theme.IconDisabledAlpha))
				}
				return s.Of(
					s.TextColor(cur.Accent),
					s.Hover(s.Background(cur.AccentDim), s.TextColor(cur.Accent)),
					s.Pressed(s.Background(cur.AccentDim), s.TextColor(cur.Accent)),
				)
			}))
		}
		btn := primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:          key + "-ibtn-" + initNode.ID,
			Label:        labelFn,
			Tooltip:      tipFn,
			Tone:         boxTone,
			Radius:       primitive.RadiusBtn,
			Width:        size,
			Height:       size,
			Justify:      s.Center,
			ShrinkZero:   true,
			PressScale:   theme.PressScaleDown,
			Disabled:     disabledFn,
			SurfaceStyle: surfaceExtra,
			OnClick:      func() { guard.submitClick(ms, actionIDFn) },
			Children: func(_ primitive.InteractiveState) {
				renderReactiveControlIcon(iconMemo, iconSize)
			},
		})
		guard.attachPress(btn, ms, actionIDFn)
	})
}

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

func renderAnimatedReactiveIcon(keyPrefix string, iconMemo *ui.Memo[string], size float32) {
	action.AnimatedIconGroupDynamic(keyPrefix, func() *ui.SVG {
		return icons.ByName(iconMemo.Get())
	}, size, s.Color{})
}

func (st *State) renderIconOnlyComposerButtonReactive(keyPrefix string, ms *mountedSurface, sessionID string) {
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
		OnClick: func() { guard.submitClickTargetInSession(ms, actionIDFn, "", sessionID) },
		Children: func(primitive.InteractiveState) {
			renderAnimatedReactiveIcon(keyPrefix+"-icon-anim", iconMemo, 15)
		},
	})
	guard.attachPress(el, ms, actionIDFn)
	bindDisplayedSurface(el, ms)
}

// renderIconOnlyReplyActionButtonReactive 严格对齐原生消息回复底栏按钮规格（30×30、15px 图标、RBtn 圆角、Lucide Animated 微动效），
// 并支持按单条消息 targetID 原位响应式切换激活态图标/提示与定向透传 ActionEvent.Target。
func (st *State) renderIconOnlyReplyActionButtonReactive(keyPrefix string, ms *mountedSurface, sessionID, targetID string) {
	r := theme.Reader()
	guard := newActionPressGuard()
	actionIDFn := func() string { return ms.surfPeek().Document.ID }
	disabledFn := func() bool { return ms.surf().Document.Disabled }
	isActiveFn := func() bool {
		if targetID == "" {
			return false
		}
		ra := ms.surf().Document.ReplyAction
		return ra != nil && ra.ActiveTarget == targetID
	}
	tipFn := func() string {
		surf := ms.surf()
		if isActiveFn() {
			if activeTip := strings.TrimSpace(surf.Document.ReplyAction.ActiveTooltip); activeTip != "" {
				return activeTip
			}
		}
		return st.inlineTooltip(surf)
	}
	lblFn := func() string {
		if lbl := strings.TrimSpace(tipFn()); lbl != "" {
			return lbl
		}
		return ms.surf().Document.ID
	}
	iconMemo := ui.NewMemo(func() string {
		surf := ms.surf()
		if isActiveFn() {
			if activeIcon := strings.ToLower(strings.TrimSpace(surf.Document.ReplyAction.ActiveIcon)); activeIcon != "" {
				return activeIcon
			}
		}
		return strings.ToLower(strings.TrimSpace(surf.Document.Icon))
	})

	el := primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:        keyPrefix + "-reply-icon-btn",
		Label:      lblFn,
		Tooltip:    tipFn,
		Tone:       primitive.ToneSubtle,
		Radius:     primitive.RadiusBtn,
		PressScale: theme.PressScaleDown,
		Width:      30,
		Height:     30,
		ShrinkZero: true,
		Align:      s.Center,
		Justify:    s.Center,
		Disabled:   disabledFn,
		SurfaceStyle: []s.Attr{
			s.Dynamic(func() s.Attr {
				if disabledFn() {
					return s.Attr{}
				}
				surf := ms.surf()
				sub := strings.ToLower(strings.TrimSpace(surf.Document.Subtitle))
				cur := r.Get()
				switch sub {
				case "danger":
					return s.TextColor(cur.Danger)
				case "warning":
					return s.TextColor(cur.Warning)
				}
				baseIcon := strings.ToLower(strings.TrimSpace(surf.Document.Icon))
				if isActiveFn() && iconMemo.Get() != baseIcon {
					return s.TextColor(cur.Ink)
				}
				if iconMemo.Get() == "shield-alert" {
					return s.TextColor(cur.Warning)
				}
				return s.Attr{}
			}),
		},
		OnClick: func() { guard.submitReplyActionClick(ms, actionIDFn, targetID, sessionID) },
		Children: func(primitive.InteractiveState) {
			renderAnimatedReactiveIcon(keyPrefix+"-reply-anim", iconMemo, 15)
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
