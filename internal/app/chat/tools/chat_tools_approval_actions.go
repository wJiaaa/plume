// chat_tools_approval_actions.go 渲染人机请求卡统一按钮/分体钮原语及审批卡备注抽屉、细线动作栏与锚定菜单。
package tools

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent"
	"plume/internal/core/workspace/approval"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type requestBtnRole uint8

const (
	reqBtnGhost requestBtnRole = iota
	reqBtnSecondary
	reqBtnPrimary
)

type requestBtnSpec struct {
	Key        string
	Label      func() string
	Tooltip    func() string
	Role       requestBtnRole
	Keycaps    []string
	ShowKeys   ui.Reader[bool]
	Disabled   func() bool
	MaxWidth   float32
	ExtraStyle []s.Attr
	Ref        *ui.Element
	OnClick    func()
}

// requestSecondaryStyle 返回卡片动作栏次操作钮的统一样式：微底浅填 + 细腻描边，在浅/深外卡表面均清晰可辨。
func requestSecondaryStyle(pal ui.Reader[theme.Palette], disabled func() bool) s.Attr {
	return s.Dynamic(func() s.Attr {
		cur := pal.Get()
		bg := cur.Ink.Alpha(theme.Lerp(0.035, 0.06, cur.DarkMix))
		border := cur.Ink.Alpha(theme.Lerp(0.11, 0.12, cur.DarkMix))
		if disabled != nil && disabled() {
			return s.Of(s.Background(s.Transparent), s.BorderWidth(1), s.BorderColor(cur.LineSoft), s.TextColor(cur.InkFaint))
		}
		return s.Of(
			s.Background(bg),
			s.BorderWidth(1),
			s.BorderColor(border),
			s.TextColor(cur.Ink),
			s.Hover(s.Background(cur.Ink.Alpha(theme.Lerp(0.07, 0.11, cur.DarkMix))), s.BorderColor(cur.LineFloat)),
			s.Pressed(s.Background(cur.Ink.Alpha(theme.Lerp(0.11, 0.16, cur.DarkMix)))),
			theme.HoverAttr(cur.Animating),
		)
	})
}

// buildRequestCardButton 渲染人机请求卡片统一规范的操作按钮（28px 高、8px 同心圆角、三档明确层级与统一样式键帽）。
func buildRequestCardButton(pal ui.Reader[theme.Palette], spec requestBtnSpec) ui.Element {
	tone := primitive.ToneSubtle
	switch spec.Role {
	case reqBtnPrimary:
		tone = primitive.TonePrimary
	case reqBtnSecondary:
		tone = primitive.ToneBare
	}
	extra := make([]s.Attr, 0, len(spec.ExtraStyle)+2)
	if spec.Role == reqBtnSecondary {
		extra = append(extra, requestSecondaryStyle(pal, spec.Disabled))
	}
	if spec.Disabled != nil && spec.Role != reqBtnSecondary {
		extra = append(extra, s.Disabled(s.Opacity(0.42)))
	}
	extra = append(extra, spec.ExtraStyle...)
	return primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:        spec.Key,
		Label:      spec.Label,
		Tooltip:    spec.Tooltip,
		Tone:       tone,
		Radius:     primitive.RadiusSM,
		Height:     theme.HeightMD,
		MaxWidth:   spec.MaxWidth,
		Padding:    s.Padding(0, 11),
		Gap:        5,
		Justify:    s.Center,
		ShrinkZero: spec.MaxWidth <= 0,
		PressScale: theme.PressScaleDown,
		Disabled:   spec.Disabled,
		Ref:        spec.Ref,
		ExtraStyle: extra,
		OnClick:    spec.OnClick,
		Children: func(_ primitive.InteractiveState) {
			txtAttrs := []s.Attr{
				s.FontSize(theme.FontSmall),
				s.FontWeight(theme.WeightMedium),
				s.SingleLine(true),
			}
			if spec.MaxWidth > 0 {
				txtAttrs = append(txtAttrs, s.Shrink(1), s.MinWidth(0))
			}
			if spec.Role == reqBtnPrimary {
				txtAttrs = append(txtAttrs, s.TextColor(s.Palette.Background))
			}
			ui.Text(spec.Label).Style(txtAttrs...)
			if len(spec.Keycaps) > 0 {
				renderRequestKeycaps(pal, spec.Role == reqBtnPrimary, spec.Keycaps, spec.ShowKeys)
			}
		},
	})
}

// renderRequestKeycaps 在请求卡片主/次操作钮内渲染统一尺寸（17×17、5px 圆角）的轻量快捷键键帽。
func renderRequestKeycaps(pal ui.Reader[theme.Palette], onPrimary bool, keycaps []string, showKeys ui.Reader[bool]) {
	draw := func() {
		ui.Row().Style(s.Gap(2), s.Margin(0, 0, 0, 1), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			for _, capTxt := range keycaps {
				txt := capTxt
				ui.Box().Style(
					s.MinWidth(17), s.Height(17), s.Padding(0, 4), s.BorderWidth(1),
					s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
					theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
						base := cur.Ink
						if onPrimary {
							base = cur.Shell
						}
						return s.Of(
							s.Radius(5),
							s.BorderColor(base.Alpha(0.26)),
							s.Background(base.Alpha(0.09)),
						)
					}),
				).Children(func() {
					fg := theme.ColorOf(pal, func(cur theme.Palette) s.Color {
						if onPrimary {
							return cur.Shell.Alpha(0.90)
						}
						return cur.InkMuted
					})
					ui.Text(txt).Style(s.FontSize(10.5), s.FontWeight(theme.WeightMedium), s.TextColor(fg), s.SingleLine(true))
				})
			}
		})
	}
	if showKeys == nil {
		draw()
		return
	}
	ui.Show(showKeys.Get, draw)
}

type requestSplitBtnSpec struct {
	WrapKey    string
	MainKey    string
	CaretKey   string
	MainLabel  func() string
	MainTip    func() string
	CaretLabel func() string
	CaretTip   func() string
	Primary    bool
	Keycaps    []string
	ShowKeys   ui.Reader[bool]
	MenuOpen   func() bool
	Disabled   func() bool
	MaxMainW   func() float32
	WrapRef    *ui.Element
	MainRef    *ui.Element
	CaretRef   *ui.Element
	OnMain     func()
	OnCaret    func()
}

// buildRequestSplitButton 渲染无缝一体式分体按钮（左主操作 + 1px 居中竖线 + 右下拉箭头，严格等高 28px 与 8px 圆角）。
func buildRequestSplitButton(pal ui.Reader[theme.Palette], spec requestSplitBtnSpec) {
	isDisabled := func() bool { return spec.Disabled != nil && spec.Disabled() }
	wrap := ui.Row().Key(spec.WrapKey).Style(
		s.Height(theme.HeightMD),
		s.Align(s.Stretch),
		s.NoShrink(true),
		s.Overflow(s.Clip),
		s.Dynamic(func() s.Attr {
			cur := pal.Get()
			if spec.Primary {
				bg := cur.Ink
				if isDisabled() {
					bg = cur.Ink.Alpha(0.45)
				}
				return s.Of(s.Radius(cur.RSM), s.Background(bg))
			}
			bg := cur.Ink.Alpha(theme.Lerp(0.035, 0.06, cur.DarkMix))
			border := cur.Ink.Alpha(theme.Lerp(0.11, 0.12, cur.DarkMix))
			if spec.MenuOpen != nil && spec.MenuOpen() {
				bg = cur.Ink.Alpha(theme.Lerp(0.07, 0.11, cur.DarkMix))
				border = cur.LineFloat
			}
			attrs := []s.Attr{s.Radius(cur.RSM), s.Background(bg), s.BorderWidth(1), s.BorderColor(border)}
			if isDisabled() {
				attrs = append(attrs, s.Opacity(0.42))
			}
			return s.Of(attrs...)
		}),
	)
	if spec.WrapRef != nil {
		wrap.Ref(spec.WrapRef)
	}
	partHover := func() s.Attr {
		return theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			if spec.Primary {
				return s.Of(s.Hover(s.Background(cur.Shell.Alpha(0.12))), theme.HoverAttr(cur.Animating))
			}
			return s.Of(s.Hover(s.Background(cur.CardHover)), theme.HoverAttr(cur.Animating))
		})
	}
	fgColor := theme.ColorOf(pal, func(cur theme.Palette) s.Color {
		if spec.Primary {
			return cur.Shell
		}
		return cur.Ink
	})
	mainExtra := []s.Attr{partHover()}
	if spec.MaxMainW != nil {
		mainExtra = append(mainExtra, s.Shrink(1), s.MinWidth(0), s.Overflow(s.Clip), s.Dynamic(func() s.Attr {
			if mw := spec.MaxMainW(); mw > 0 {
				return s.MaxWidth(mw)
			}
			return s.Attr{}
		}))
	}
	wrap.Children(func() {
		btn := primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:        spec.MainKey,
			Label:      spec.MainLabel,
			Tooltip:    spec.MainTip,
			Tone:       primitive.ToneBare,
			Radius:     primitive.RadiusNone,
			Height:     theme.HeightMD,
			Padding:    s.Padding(0, 9, 0, 11),
			Gap:        5,
			ShrinkZero: spec.MaxMainW == nil,
			Disabled:   spec.Disabled,
			ExtraStyle: mainExtra,
			OnClick:    spec.OnMain,
			Children: func(_ primitive.InteractiveState) {
				txtAttrs := []s.Attr{
					s.FontSize(theme.FontSmall),
					s.FontWeight(theme.WeightMedium),
					s.TextColor(fgColor),
					s.SingleLine(true),
				}
				if spec.MaxMainW != nil {
					txtAttrs = append(txtAttrs, s.Shrink(1), s.MinWidth(0))
				}
				ui.Text(spec.MainLabel).Style(txtAttrs...)
				if len(spec.Keycaps) > 0 {
					renderRequestKeycaps(pal, spec.Primary, spec.Keycaps, spec.ShowKeys)
				}
			},
		})
		if spec.MainRef != nil {
			*spec.MainRef = btn
		}
		ui.Box().Style(
			s.Width(1), s.Margin(5, 0, 5, 0), s.NoShrink(true),
			s.Background(theme.ColorOf(pal, func(cur theme.Palette) s.Color {
				if spec.Primary {
					return cur.Shell.Alpha(0.22)
				}
				return cur.Ink.Alpha(theme.Lerp(0.11, 0.14, cur.DarkMix))
			})),
		)
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:         spec.CaretKey,
			Label:       spec.CaretLabel,
			Tooltip:     spec.CaretTip,
			Tone:        primitive.ToneBare,
			Radius:      primitive.RadiusNone,
			Width:       26,
			Height:      theme.HeightMD,
			Justify:     s.Center,
			ShrinkZero:  true,
			HasExpanded: true,
			Expanded:    spec.MenuOpen,
			Disabled:    spec.Disabled,
			Ref:         spec.CaretRef,
			ExtraStyle:  []s.Attr{partHover()},
			OnClick:     spec.OnCaret,
			Children: func(_ primitive.InteractiveState) {
				icCol := fgColor
				if !spec.Primary {
					icCol = palMuted(pal)
				}
				ui.Icon(icons.ChevronDown).Style(s.Width(12), s.Height(12), s.TextColor(icCol), s.NoShrink(true))
			},
		})
	})
}

func (a *view) buildApprovalFeedbackBox(
	cp *pane.ChatPane,
	pa *state.PendingApproval,
	pal ui.Reader[theme.Palette],
	isNarrow ui.Reader[bool],
	feedbackOpen *ui.Signal[bool],
	feedbackText *ui.Signal[string],
	feedbackFocused *ui.Signal[bool],
	feedbackFocusTarget *ui.Signal[string],
	feedbackInput *ui.Element,
	decide func(agent.ApprovalVerdict, string),
) {
	c, reqID := ui.Current(), pa.Req.ID
	ui.Show(feedbackOpen.Get, func() {
		ui.OnCleanup(func() {
			feedbackFocused.Set(false)
			*feedbackInput = ui.Element{}
		})
		ui.Row().Key(paneScopedKey(cp, "approve-fb-wrap-"+reqID)).Style(
			s.Width(s.Fill), s.Gap(8), s.Align(s.Center),
			s.Dynamic(func() s.Attr {
				if isNarrow.Get() {
					return s.Padding(0, 12, 8, 12)
				}
				return s.Padding(0, 16, 8, 16)
			}),
		).Children(func() {
			ui.Row().Style(
				s.Grow(1), s.MinWidth(0), s.Height(theme.HeightMD), s.Padding(0, theme.Space10), s.Align(s.Center), s.BorderWidth(1),
				theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
					return s.Of(
						s.Radius(cur.RSM), s.Background(inlineWellSurface(cur)), s.BorderColor(inlineWellBorder(cur)),
						s.FocusWithin(s.BorderColor(cur.InkFaint.Alpha(0.7))),
						theme.HoverAttr(cur.Animating),
					)
				}),
			).Children(func() {
				inp := ui.TextInputBase(feedbackText).Placeholder(func() string {
					return locales.In(c.Locale()).ApprovalDenyReasonPlaceholder()
				}).OnTextKey(func(k ui.TextKey) bool {
					if k.Key == ui.KeyEnter && k.Mods == 0 {
						txt := strings.TrimSpace(k.Text())
						feedbackText.Set(k.Text())
						decide(agent.VerdictDeny, txt)
						return true
					}
					if k.Key == ui.KeyEscape && k.Mods == 0 {
						feedbackOpen.Set(false)
						feedbackFocusTarget.Set("")
						return true
					}
					return false
				})
				inp.Key(paneScopedKey(cp, "approve-fb-in-"+reqID)).Style(
					s.Grow(1), s.MinWidth(0), s.Height(22), s.FontSize(theme.FontSmall),
					theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
						return s.Of(s.TextColor(cur.Ink), s.PlaceholderColor(cur.InkFaint))
					}),
				).Ref(feedbackInput).FocusBind(feedbackFocusTarget, "deny-reason").Label(func() string {
					return locales.In(c.Locale()).ApprovalDenyWithReason()
				}).ContextMenu(theme.EditContextMenu).OnFocus(feedbackFocused.Set)
			})
			buildRequestCardButton(pal, requestBtnSpec{
				Key:      paneScopedKey(cp, "approve-fb-send-"+reqID),
				Label:    func() string { return locales.In(c.Locale()).ApprovalDenyReasonSubmit() },
				Role:     reqBtnSecondary,
				Disabled: func() bool { return pa.Answering },
				OnClick:  func() { decide(agent.VerdictDeny, feedbackText.Peek()) },
			})
		})
	})
}

func (a *view) buildApprovalCardActions(
	cp *pane.ChatPane,
	pa *state.PendingApproval,
	pal ui.Reader[theme.Palette],
	isNarrow ui.Reader[bool],
	showKeys ui.Reader[bool],
	allowAlways bool,
	feedbackOpen *ui.Signal[bool],
	feedbackFocusTarget *ui.Signal[string],
	splitMenuOpen *ui.Signal[bool],
	allowOnceBtn *ui.Element,
	decide func(agent.ApprovalVerdict, string),
) {
	c, reqID := ui.Current(), pa.Req.ID
	var splitAnchor ui.Element

	renderInlineHairlineDivider(pal, func() float32 {
		if isNarrow.Get() {
			return 12
		}
		return 16
	})
	ui.Row().Key(paneScopedKey(cp, "approve-actions-"+reqID)).Style(
		s.Width(s.Fill),
		s.Justify(s.End),
		s.Align(s.Center),
		s.Wrap(true),
		s.Gap(8),
		s.Dynamic(func() s.Attr {
			if isNarrow.Get() {
				return s.Padding(9, 12)
			}
			return s.Padding(10, 16)
		}),
	).Children(func() {
		if pa.AllowFeedback {
			buildRequestCardButton(pal, requestBtnSpec{
				Key:      paneScopedKey(cp, "approve-fb-toggle-"+reqID),
				Label:    func() string { return locales.In(c.Locale()).ApprovalDenyWithReason() },
				Role:     reqBtnGhost,
				Disabled: func() bool { return pa.Answering },
				OnClick: func() {
					splitMenuOpen.Set(false)
					next := !feedbackOpen.Peek()
					feedbackOpen.Set(next)
					if next {
						feedbackFocusTarget.Set("deny-reason")
					} else {
						feedbackFocusTarget.Set("")
					}
				},
			})
		}
		buildRequestCardButton(pal, requestBtnSpec{
			Key:      paneScopedKey(cp, "approve-deny-"+reqID),
			Label:    func() string { return locales.In(c.Locale()).ApprovalDeny() },
			Role:     reqBtnSecondary,
			Disabled: func() bool { return pa.Answering },
			OnClick:  func() { decide(agent.VerdictDeny, "") },
		})
		if !allowAlways {
			*allowOnceBtn = buildRequestCardButton(pal, requestBtnSpec{
				Key:      paneScopedKey(cp, "approve-once-"+reqID),
				Label:    func() string { return locales.In(c.Locale()).ApprovalAllowOnce() },
				Role:     reqBtnPrimary,
				Keycaps:  kit.ShortcutKeycaps(true, "cmd-enter"),
				ShowKeys: showKeys,
				Disabled: func() bool { return pa.Answering },
				OnClick:  func() { decide(agent.VerdictAllowOnce, "") },
			})
			return
		}
		a.buildApprovalSplitPrimaryButton(cp, pa, pal, showKeys, splitMenuOpen, &splitAnchor, allowOnceBtn, decide)
	})
	if allowAlways {
		a.buildApprovalSplitMenu(cp, pa, pal, splitMenuOpen, &splitAnchor, decide)
	}
}

func (a *view) buildApprovalSplitPrimaryButton(
	cp *pane.ChatPane,
	pa *state.PendingApproval,
	pal ui.Reader[theme.Palette],
	showKeys ui.Reader[bool],
	splitMenuOpen *ui.Signal[bool],
	splitAnchor *ui.Element,
	allowOnceBtn *ui.Element,
	decide func(agent.ApprovalVerdict, string),
) {
	c, reqID := ui.Current(), pa.Req.ID
	buildRequestSplitButton(pal, requestSplitBtnSpec{
		WrapKey:    paneScopedKey(cp, "approve-split-"+reqID),
		MainKey:    paneScopedKey(cp, "approve-once-"+reqID),
		CaretKey:   paneScopedKey(cp, "approve-more-btn-"+reqID),
		MainLabel:  func() string { return locales.In(c.Locale()).ApprovalAllowOnce() },
		CaretLabel: func() string { return locales.In(c.Locale()).ApprovalMoreOptionsAria() },
		CaretTip:   func() string { return locales.In(c.Locale()).ApprovalMoreOptionsAria() },
		Primary:    true,
		Keycaps:    kit.ShortcutKeycaps(true, "cmd-enter"),
		ShowKeys:   showKeys,
		MenuOpen:   splitMenuOpen.Get,
		Disabled:   func() bool { return pa.Answering },
		WrapRef:    splitAnchor,
		MainRef:    allowOnceBtn,
		OnMain:     func() { decide(agent.VerdictAllowOnce, "") },
		OnCaret:    func() { splitMenuOpen.Set(!splitMenuOpen.Peek()) },
	})
}

func (a *view) buildApprovalSplitMenu(
	cp *pane.ChatPane,
	pa *state.PendingApproval,
	pal ui.Reader[theme.Palette],
	splitMenuOpen *ui.Signal[bool],
	splitAnchor *ui.Element,
	decide func(agent.ApprovalVerdict, string),
) {
	c, req, reqID := ui.Current(), pa.Req, pa.Req.ID
	alwaysTip := func() string {
		m := locales.In(c.Locale())
		if strings.HasPrefix(req.Subject, approval.EscalatedBashGrantPrefix) {
			// 记住的是「这条命令以后不进沙箱」，要明说，也不露出内部主体的写法。
			command := strings.Join(strings.Fields(req.Detail), " ")
			return m.ApprovalAllowAlwaysSubjectTooltip(command + " · " + m.SettingsAlwaysAllowOutsideSandbox())
		}
		if req.Subject != "" {
			return m.ApprovalAllowAlwaysSubjectTooltip(req.Subject)
		}
		return m.ApprovalAllowAlwaysTooltip()
	}
	overlay.Popover(overlay.PopoverSpec{
		Key:            paneScopedKey(cp, "approve-split-menu-"+reqID),
		Open:           splitMenuOpen.Get,
		Anchor:         *splitAnchor,
		AnchorRect:     func() ui.Rect { return splitAnchor.Bounds() },
		Placement:      overlay.PlacementTop,
		Align:          overlay.AlignEnd,
		MinWidth:       236,
		MaxWidth:       300,
		NoScroll:       true,
		HandleEscape:   true,
		SwallowOutside: true,
		Label:          func() string { return locales.In(c.Locale()).ApprovalMoreOptionsAria() },
		OnClose:        func() { splitMenuOpen.Set(false) },
		Body: func(_ ui.Element) {
			rowRadius := overlay.PopoverRowRadius()
			primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key:       paneScopedKey(cp, "approve-always-"+reqID),
				Label:     func() string { return locales.In(c.Locale()).ApprovalAllowAlways() },
				Tone:      primitive.ToneBare,
				FillWidth: true,
				Align:     s.Stretch,
				Padding:   s.Padding(8, 10),
				ExtraStyle: []s.Attr{
					s.Dynamic(func() s.Attr {
						cur := pal.Get()
						return s.Of(
							s.Radius(rowRadius()),
							s.Hover(s.Background(cur.CardHover)),
							theme.HoverAttr(cur.Animating),
						)
					}),
				},
				OnClick: func() { decide(agent.VerdictAllowAlways, "") },
				Children: func(_ primitive.InteractiveState) {
					ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
							ui.Text(func() string { return locales.In(c.Locale()).ApprovalAllowAlways() }).Style(
								s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text), s.Grow(1), s.MinWidth(0),
							)
							ui.Text(strings.Join(kit.ShortcutKeycaps(true, "shift-cmd-enter"), "")).Style(
								s.FontSize(theme.FontLabel), s.TextColor(palFaint(pal)), s.SingleLine(true), s.NoShrink(true),
							)
						})
						ui.Text(alwaysTip).Style(
							s.FontSize(theme.FontLabel), s.LineHeight(1.38), s.TextColor(palFaint(pal)),
						)
					})
				},
			})
		},
	})
}
