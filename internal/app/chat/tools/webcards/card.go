// card.go 导出对话流交互网页预览工具卡片唯一入口 BuildCard：
// 覆盖流式无脚本静态草稿、离屏预检诊断卡、异常回退卡与已发布交互卡（静帧海报、活视口、移入/聚焦面板与回到对话）。
package webcards

import (
	"cmp"
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit/tweakbar"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type cardStageKey struct {
	snapID       string
	viewportGen  uint64
	movedToPanel bool
	blurred      bool
	visible      bool
	activeInChat bool
	hasViewport  bool
	posterBmp    *ui.Bitmap
	cardH        float32
}

type errorBarKey struct {
	msg   string
	noMsg bool
}

// BuildCard 渲染对话流内原生交互网页预览工具卡片（须在 UI 主线程调用，零嵌套滚动条）。
// 流式草稿阶段严禁挂载任何网页视口或调用宿主动作；已发布态默认展示静帧海报，点击激活不提前授手势。
func BuildCard(spec CardSpec, host Host) {
	det := resolveCardDetails(spec.Details)
	paneSeg := tweakbar.SanitizeKey(cmp.Or(strings.TrimSpace(spec.PaneID), "main"))
	idSeg := tweakbar.SanitizeKey(cmp.Or(strings.TrimSpace(spec.CallID), strings.TrimSpace(det.SnapshotID)))
	cardKey := "webpreview-card-" + paneSeg + "-" + idSeg

	// 1. 流式参数生成期：仅渲染无脚本静态草稿，绝不挂载网页视口或触达宿主。
	if spec.Pending && !spec.Done {
		buildStreamingDraftCard(cardKey, spec)
		return
	}

	// 2. 离屏预检（check=true）诊断卡：展示通过/失败徽标与最多 4 条诊断错误。
	if det.Check {
		buildCheckDiagnosticCard(cardKey, det, spec.IsError)
		return
	}

	// 3. 缺少有效快照 ID 或工具调用失败且未发布：呈现克制摘要/错误回退卡片。
	if !IsValidSnapshotID(det.SnapshotID) || (spec.IsError && !det.Published) {
		buildFallbackSummaryCard(cardKey, det.Title, cmp.Or(strings.TrimSpace(spec.Summary), strings.TrimSpace(spec.Result)), spec.IsError)
		return
	}

	// 4. 已发布交互网页卡片。
	seed := Snapshot{
		ID:         det.SnapshotID,
		SessionID:  strings.TrimSpace(spec.SessionID),
		Title:      cmp.Or(strings.TrimSpace(det.Title), strings.TrimSpace(det.SnapshotID)),
		SourceKind: det.SourceKind,
		Height:     det.Height,
		CheckedOK:  det.CheckedOK,
		Published:  det.Published || !spec.IsError,
	}
	cc := newCardController(spec, host, cardKey, seed)
	cc.bindLifecycle()
	cc.buildPublishedCard()
}

func (cc *cardController) buildPublishedCard() {
	r := cc.r
	accent := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })
	lineSoft := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })

	stageMemo := ui.NewMemo(func() cardStageKey {
		_ = cc.revSig.Get()
		vis := cc.readVisible()
		foc := cc.readFocused()
		blurred := !foc
		moved := cc.snap.InPanel
		hasVP := cc.hasViewport()
		showLive := !moved && cc.activeInChat && vis && !blurred && hasVP
		var poster *ui.Bitmap
		if !showLive && !moved && cc.host.Poster != nil {
			poster = cc.host.Poster(cc.snapID)
		}
		h := 320
		if cc.snap.Height > h {
			h = cc.snap.Height
		}
		return cardStageKey{
			snapID:       cc.snapID,
			viewportGen:  cc.viewportGen,
			movedToPanel: moved,
			blurred:      blurred,
			visible:      vis,
			activeInChat: cc.activeInChat,
			hasViewport:  hasVP,
			posterBmp:    poster,
			cardH:        min(float32(h), float32(640)),
		}
	})

	ui.Column().Key(cc.cardKey).Style(
		s.Width(s.Fill), s.BorderWidth(1), s.Overflow(s.Clip), cardChromeAttr(r),
	).Children(func() {
		cc.buildHeader(accent, lineSoft)
		ui.DynamicOn(stageMemo.Get, func(sk cardStageKey) {
			cc.buildStage(sk)
		})
		cc.buildErrorBar()
		ui.DynamicOn(func() string {
			_ = cc.revSig.Get()
			if cc.snap.InPanel || !cc.tweakOpen {
				return ""
			}
			return tweakbar.SchemaKey(cc.snapID, cc.snap.Tweak)
		}, func(schemaKey string) {
			if schemaKey != "" && cc.snap.Tweak != nil {
				tweakbar.BuildBar(cc.tweaks, tweakbar.BarSpec{
					KeyPrefix:  cc.cardKey,
					SnapshotID: cc.snapID,
					Schema:     cc.snap.Tweak,
					Theme:      cc.r,
					ReadOnly: func() bool {
						_ = cc.revSig.Get()
						return cc.snap.ReadOnly
					},
				})
			}
		})
	})
}

func (cc *cardController) buildHeader(accent, lineSoft func() s.Color) {
	ui.Row().Key(cc.cardKey+"-hdr").Style(
		s.Width(s.Fill), s.Height(36), s.Padding(0, theme.Space10), s.Gap(theme.Space6),
		s.Align(s.Center), s.BorderWidth(0, 0, 1, 0), s.BorderColor(lineSoft),
	).Children(func() {
		ui.Icon(icons.LayoutGrid).Style(s.Width(14), s.Height(14), s.TextColor(accent), s.NoShrink(true))
		ui.Text(func() string {
			_ = cc.revSig.Get()
			if t := strings.TrimSpace(cc.snap.Title); t != "" {
				return t
			}
			return locales.PreviewWebPanelTitle()
		}).Style(
			s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium),
			s.TextColor(s.Palette.Text), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
		)

		ui.Show(func() bool {
			_ = cc.revSig.Get()
			return !cc.snap.InPanel && cc.snap.Tweak != nil && len(cc.snap.Tweak.Groups) > 0
		}, func() {
			action.Button(action.ButtonSpec{
				Key:     cc.cardKey + "-tweak-btn",
				Label:   locales.PreviewWebTweakToggle,
				Icon:    icons.Sliders,
				Tone:    action.ToneGhost,
				Size:    action.SizeXS,
				OnClick: cc.toggleTweaks,
			})
		})

		action.IconButton(action.IconSpec{
			Key:        cc.cardKey + "-copy-png",
			Icon:       icons.Copy,
			Label:      locales.PreviewWebCopyFullPage,
			Tooltip:    locales.PreviewWebCopyFullPage,
			Size:       theme.HeightSM,
			IconSize:   13,
			ShrinkZero: true,
			Disabled: func() bool {
				_ = cc.revSig.Get()
				return cc.busyAction == "copy"
			},
			OnClick: cc.copyFullPage,
		})

		panelActionLabel := func() string {
			_ = cc.revSig.Get()
			if cc.snap.InPanel {
				return locales.PreviewWebFocusPanel()
			}
			return locales.PreviewWebMoveToPanel()
		}
		action.IconButton(action.IconSpec{
			Key:        cc.cardKey + "-panel-action",
			Icon:       icons.SquareArrowOutUpRight,
			Label:      panelActionLabel,
			Tooltip:    panelActionLabel,
			Size:       theme.HeightSM,
			IconSize:   13,
			ShrinkZero: true,
			Disabled: func() bool {
				_ = cc.revSig.Get()
				return cc.busyAction == "move_to_panel" || cc.busyAction == "focus_panel"
			},
			OnClick: func() {
				if cc.snap.InPanel {
					cc.focusPanel()
					return
				}
				cc.moveToPanel()
			},
		})
	})
}

func (cc *cardController) buildStage(sk cardStageKey) {
	r := cc.r
	accent := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })
	sidebarBg := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Sidebar })

	if sk.movedToPanel {
		ui.Row().Key(cc.cardKey+"-moved").Style(
			s.Width(s.Fill), s.Padding(theme.Space16), s.Gap(theme.Space8),
			s.Align(s.Center), s.Background(sidebarBg),
		).Children(func() {
			ui.Icon(icons.Columns).Style(s.Width(16), s.Height(16), s.TextColor(accent), s.NoShrink(true))
			ui.Text(locales.PreviewWebMovedToPanelNotice).Style(
				s.FontSize(theme.FontCaption), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0),
			)
			action.Button(action.ButtonSpec{
				Key:   cc.cardKey + "-focus-panel",
				Label: locales.PreviewWebFocusPanel,
				Tone:  action.TonePrimary,
				Size:  action.SizeXS,
				Disabled: func() bool {
					_ = cc.revSig.Get()
					return cc.busyAction == "focus_panel"
				},
				OnClick: cc.focusPanel,
			})
			action.Button(action.ButtonSpec{
				Key:   cc.cardKey + "-return",
				Label: locales.PreviewWebReturnToChat,
				Tone:  action.ToneOutline,
				Size:  action.SizeXS,
				Disabled: func() bool {
					_ = cc.revSig.Get()
					return cc.busyAction == "return"
				},
				OnClick: cc.returnToChat,
			})
		})
		return
	}

	if sk.activeInChat && sk.visible && !sk.blurred && sk.hasViewport {
		markGesture := cc.observeLiveGesture()
		wvWidthFn := func() s.Length {
			ws := cc.widthSig.Get()
			if ws.debouncing && ws.effectiveW > 0 {
				return s.Px(ws.effectiveW)
			}
			return s.Fill
		}
		ui.Column().Key(fmt.Sprintf("%s-wv-wrap-%d", cc.cardKey, sk.viewportGen)).Style(
			s.Width(s.Fill), s.Height(sk.cardH), s.Overflow(s.Clip),
		).Children(func() {
			ui.Column().Key(fmt.Sprintf("%s-wv-%d", cc.cardKey, sk.viewportGen)).Style(
				s.Width(wvWidthFn), s.Height(sk.cardH),
			).ObserveInput(markGesture).Children(func() {
				cc.host.BuildViewport(sk.snapID)
			})
		})
		return
	}

	// 点击静帧海报仅发起对话流激活，绝不提前调用 host.MarkGesture 授予页面发送权限。
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:        cc.cardKey + "-poster",
		Label:      locales.PreviewWebClickToActivate,
		Tone:       primitive.ToneBare,
		FillWidth:  true,
		Height:     min(sk.cardH, 300),
		Justify:    s.Center,
		Align:      s.Center,
		ExtraStyle: []s.Attr{s.Overflow(s.Clip), s.Background(sidebarBg), theme.HoverOf(r)},
		OnClick:    cc.activateInChat,
		Children: func(st primitive.InteractiveState) {
			if sk.posterBmp != nil {
				bmp := sk.posterBmp
				ui.Image(func() ui.ImageSource { return bmp }).Fit(ui.Contain).Style(
					s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0), s.ZIndex(-1),
				).IgnoreInput(true)
			}
			labelFn := func() string {
				if sk.blurred && sk.activeInChat {
					return locales.PreviewWebPausedBlur()
				}
				if !sk.hasViewport {
					return locales.PreviewWebUnavailable()
				}
				return locales.PreviewWebClickToActivate()
			}
			pillAttrs := []s.Attr{
				s.ZIndex(1), s.Align(s.Center), s.Gap(theme.Space6),
				s.Padding(theme.Space4, theme.Space10), s.BorderWidth(1),
				s.Dynamic(func() s.Attr {
					cur := r.Get()
					bg := cur.Card.Alpha(0.84)
					if st.Hovered() {
						bg = cur.Card.Alpha(0.96)
					}
					return s.Of(
						s.Radius(min(cur.RPill, float32(14))),
						s.BorderColor(cur.LineSoft),
						s.Background(bg),
						theme.HoverAttr(cur.Animating),
					)
				}),
			}
			if sk.posterBmp != nil {
				pillAttrs = append(pillAttrs, s.Position(s.Absolute), s.Right(10), s.Bottom(10))
			}
			ui.Row().Key(cc.cardKey + "-poster-badge").Style(pillAttrs...).IgnoreInput(true).Children(func() {
				ui.Icon(icons.Play).Style(s.Width(12), s.Height(12), s.TextColor(accent), s.NoShrink(true))
				ui.Text(labelFn).Style(
					s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium),
					s.TextColor(s.Palette.Text), s.SingleLine(true),
				)
			})
		},
	})
}

func (cc *cardController) buildErrorBar() {
	ui.DynamicOn(func() errorBarKey {
		_ = cc.revSig.Get()
		return errorBarKey{msg: cc.lastErr, noMsg: cc.lastErrNoMsg}
	}, func(ek errorBarKey) {
		if ek.msg == "" && !ek.noMsg {
			return
		}
		textFn := func() string {
			if ek.msg != "" {
				return ek.msg
			}
			return locales.PreviewWebUnavailable()
		}
		ui.Row().Key(cc.cardKey+"-err").Style(
			s.Width(s.Fill), s.Padding(theme.Space6, theme.Space10),
			s.Align(s.Center), s.Gap(theme.Space8), s.Background(s.Palette.Danger.Alpha(0.10)),
		).Children(func() {
			ui.Text(textFn).Style(
				s.FontSize(theme.FontCaption), s.TextColor(s.Palette.Danger),
				s.Grow(1), s.MinWidth(0),
			)
			action.Button(action.ButtonSpec{
				Key:     cc.cardKey + "-err-retry",
				Label:   locales.CommonRetry,
				Icon:    icons.RefreshCw,
				Tone:    action.ToneOutline,
				Size:    action.SizeXS,
				OnClick: cc.recoverFromError,
			})
		})
	})
}
