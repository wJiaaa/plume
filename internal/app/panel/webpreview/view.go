// view.go 导出交互网页预览叶子面板主渲染入口 BuildWebPreviewPane，包含快照切换顶栏、
// 重载/复制/返回/关闭操作、受控视口槽位挂载、失焦静帧回退、错误恢复条与 Tweak 参数栏。
package webpreview

import (
	"cmp"
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit/tweakbar"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// PaneOptions 可选传入外层面板框架提供的响应式显隐与宽度读口，供面板隐藏/缩放时零重建联动。
type PaneOptions struct {
	Shown ui.Reader[bool]
	Width ui.Reader[float32]
}

type panelStageKey struct {
	snapID      string
	viewportGen uint64
	visible     bool
	blurred     bool
	hasViewport bool
	posterBmp   *ui.Bitmap
}

type errorBarKey struct {
	msg   string
	noMsg bool
}

// BuildWebPreviewPane 渲染指定标签引用的原生交互网页预览面板正文（须在 UI 主线程调用）。
func BuildWebPreviewPane(a *state.App, h *Host, ref statewf.PanelTabRef, opts ...PaneOptions) {
	var opt PaneOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	panelKey := buildPanelViewKey(ref)
	pc := newPanelController(a, h, ref, panelKey)
	pc.bindLifecycle(opt.Shown, opt.Width)
	pc.buildRoot(opt.Shown, opt.Width)
}

func buildPanelViewKey(ref statewf.PanelTabRef) string {
	sid := tweakbar.SanitizeKey(ref.Owner.SessionID)
	if ref.ID > 0 {
		return fmt.Sprintf("webpreview-panel-%d-%s", ref.ID, sid)
	}
	return "webpreview-panel-" + sid
}

func (pc *panelController) buildRoot(shownReader ui.Reader[bool], widthReader ui.Reader[float32]) {
	r := pc.r
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	accent := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })
	lineSoft := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })

	hasActiveMemo := ui.NewMemo(func() bool {
		_ = pc.revSig.Get()
		return pc.activeSnapshot() != nil
	})
	stageMemo := ui.NewMemo(func() panelStageKey {
		_ = pc.revSig.Get()
		snap := pc.activeSnapshot()
		if snap == nil {
			return panelStageKey{}
		}
		vis := pc.readVisible(shownReader)
		foc := pc.readFocused()
		blurred := !foc
		hasVP := pc.hasViewport()
		showLive := vis && !blurred && hasVP
		var poster *ui.Bitmap
		if !showLive && pc.host.Poster != nil {
			poster = pc.host.Poster(snap.ID)
		}
		return panelStageKey{
			snapID:      snap.ID,
			viewportGen: pc.viewportGen,
			visible:     vis,
			blurred:     blurred,
			hasViewport: hasVP,
			posterBmp:   poster,
		}
	})

	ui.Column().Key(pc.panelKey).Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
		s.Background(s.Palette.Background), s.Overflow(s.Clip),
	).Children(func() {
		ui.Show(func() bool { return !hasActiveMemo.Get() }, func() {
			pc.buildErrorBar(pc.panelKey + "-empty")
			feedback.EmptyState(feedback.EmptySpec{
				Key:      pc.panelKey + "-empty",
				Icon:     icons.LayoutGrid,
				Title:    locales.PreviewWebPanelTitle,
				Subtitle: locales.PreviewWebPanelDesc,
			})
		})

		ui.Show(hasActiveMemo.Get, func() {
			pc.buildHeader(accent, lineSoft)
			pc.buildErrorBar(pc.panelKey)
			ui.DynamicOn(stageMemo.Get, func(sk panelStageKey) {
				if sk.snapID == "" {
					return
				}
				pc.buildStage(sk, widthReader, inkMuted)
			})
			ui.DynamicOn(func() string {
				_ = pc.revSig.Get()
				snap := pc.activeSnapshot()
				if snap == nil || !pc.tab.TweakOpen {
					return ""
				}
				return tweakbar.SchemaKey(snap.ID, snap.Tweak)
			}, func(schemaKey string) {
				if schemaKey == "" {
					return
				}
				if snap := pc.activeSnapshot(); snap != nil && snap.Tweak != nil {
					tweakbar.BuildBar(pc.tweaks, tweakbar.BarSpec{
						KeyPrefix:  pc.panelKey + "-" + tweakbar.SanitizeKey(snap.ID),
						SnapshotID: snap.ID,
						Schema:     snap.Tweak,
						Theme:      pc.r,
						ReadOnly: func() bool {
							_ = pc.revSig.Get()
							cur := pc.activeSnapshot()
							return cur != nil && cur.ReadOnly
						},
					})
				}
			})
		})
	})
}

func (pc *panelController) buildHeader(accent, lineSoft func() s.Color) {
	multiMemo := ui.NewMemo(func() bool {
		_ = pc.revSig.Get()
		return len(pc.snapshots) > 1
	})
	titleFn := func() string {
		_ = pc.revSig.Get()
		if snap := pc.activeSnapshot(); snap != nil && strings.TrimSpace(snap.Title) != "" {
			return snap.Title
		}
		if t := strings.TrimSpace(pc.tab.Title); t != "" {
			return t
		}
		return locales.PreviewWebPanelTitle()
	}

	ui.Row().Key(pc.panelKey+"-hdr").Style(
		s.Width(s.Fill), s.Height(38), s.NoShrink(true),
		s.Padding(0, theme.Space10), s.Gap(theme.Space6), s.Align(s.Center),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(lineSoft),
	).Children(func() {
		ui.Icon(icons.LayoutGrid).Style(s.Width(14), s.Height(14), s.TextColor(accent), s.NoShrink(true))
		ui.Show(multiMemo.Get, func() {
			ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
				form.SelectMenu(form.SelectMenuSpec{
					Select: form.SelectSpec{
						Key:   pc.panelKey + "-snap-sel",
						Value: titleFn,
						Width: 180,
					},
					Open:      pc.snapMenuOpenSig,
					MenuWidth: 220,
					Align:     overlay.AlignStart,
					Options: func() []form.SelectOption {
						curID := pc.currentSnapID()
						opts := make([]form.SelectOption, 0, len(pc.snapshots))
						for _, item := range pc.snapshots {
							it := item
							opts = append(opts, form.SelectOption{
								Key:      pc.panelKey + "-snap-opt-" + tweakbar.SanitizeKey(it.ID),
								Title:    cmp.Or(strings.TrimSpace(it.Title), strings.TrimSpace(it.ID)),
								Selected: it.ID == curID,
								OnClick:  func() { pc.selectSnapshot(it.ID) },
							})
						}
						return opts
					},
				})
			})
		}, func() {
			ui.Text(titleFn).Style(
				s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium),
				s.TextColor(s.Palette.Text), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
			)
		})

		ui.Show(func() bool {
			_ = pc.revSig.Get()
			snap := pc.activeSnapshot()
			return snap != nil && snap.Tweak != nil && len(snap.Tweak.Groups) > 0
		}, func() {
			action.Button(action.ButtonSpec{
				Key:     pc.panelKey + "-tweak",
				Label:   locales.PreviewWebTweakToggle,
				Icon:    icons.Sliders,
				Tone:    action.ToneGhost,
				Size:    action.SizeXS,
				OnClick: pc.toggleTweaks,
			})
		})

		action.IconButton(action.IconSpec{
			Key:        pc.panelKey + "-reload",
			Icon:       icons.RefreshCw,
			Label:      locales.PreviewWebReload,
			Tooltip:    locales.PreviewWebReload,
			Size:       theme.HeightSM,
			IconSize:   13,
			ShrinkZero: true,
			Disabled: func() bool {
				_ = pc.revSig.Get()
				return pc.busyAction == "reload"
			},
			OnClick: pc.reloadActive,
		})

		action.IconButton(action.IconSpec{
			Key:        pc.panelKey + "-copy",
			Icon:       icons.Copy,
			Label:      locales.PreviewWebCopyFullPage,
			Tooltip:    locales.PreviewWebCopyFullPage,
			Size:       theme.HeightSM,
			IconSize:   13,
			ShrinkZero: true,
			Disabled: func() bool {
				_ = pc.revSig.Get()
				return pc.busyAction == "copy"
			},
			OnClick: pc.copyFullPage,
		})

		action.Button(action.ButtonSpec{
			Key:   pc.panelKey + "-return",
			Label: locales.PreviewWebReturnToChat,
			Tone:  action.ToneOutline,
			Size:  action.SizeXS,
			Disabled: func() bool {
				_ = pc.revSig.Get()
				return pc.busyAction == "return"
			},
			OnClick: pc.returnToChat,
		})

		action.IconButton(action.IconSpec{
			Key:        pc.panelKey + "-close",
			Icon:       icons.Close,
			Label:      locales.PreviewWebClose,
			Tooltip:    locales.PreviewWebClose,
			Size:       theme.HeightSM,
			IconSize:   12,
			ShrinkZero: true,
			Disabled: func() bool {
				_ = pc.revSig.Get()
				return pc.busyAction == "close"
			},
			OnClick: pc.closeActive,
		})
	})
}

func (pc *panelController) buildStage(
	sk panelStageKey,
	widthReader ui.Reader[float32],
	inkMuted func() s.Color,
) {
	seg := tweakbar.SanitizeKey(sk.snapID)
	if sk.visible && !sk.blurred && sk.hasViewport {
		markGesture := pc.observeLiveGesture(sk.snapID)
		wvWidthFn := func() s.Length {
			ws := pc.widthSig.Get()
			if ws.debouncing && ws.effectiveW > 0 {
				return s.Px(ws.effectiveW)
			}
			return s.Fill
		}
		ui.Column().Key(fmt.Sprintf("%s-wv-wrap-%s-%d", pc.panelKey, seg, sk.viewportGen)).Style(
			s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Overflow(s.Clip),
		).Children(func() {
			ui.Column().Key(fmt.Sprintf("%s-wv-%s-%d", pc.panelKey, seg, sk.viewportGen)).Style(
				s.Grow(1), s.MinHeight(0), s.Width(wvWidthFn),
			).ObserveInput(markGesture).Children(func() {
				pc.host.BuildViewport(sk.snapID)
			})
		})
		return
	}

	readW := func() float32 {
		if widthReader != nil {
			return widthReader.Get()
		}
		if pc.ctx != nil {
			return pc.ctx.Size().Get().Width
		}
		return 0
	}
	ui.Column().Key(pc.panelKey+"-fb-"+seg).Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
		s.Justify(s.Center), s.Align(s.Center), s.Padding(theme.Space20), s.Gap(theme.Space8),
	).Children(func() {
		if sk.posterBmp != nil {
			bmp := sk.posterBmp
			ui.Image(func() ui.ImageSource { return bmp }).Fit(ui.Contain).Style(
				s.MaxWidth(func() s.Length {
					return s.Px(max(readW()-32, 240))
				}),
			)
		}
		ui.Text(func() string {
			if sk.blurred {
				return locales.PreviewWebPausedBlur()
			}
			return locales.PreviewWebUnavailable()
		}).Style(s.FontSize(theme.FontCaption), s.TextColor(inkMuted))
	})
}

func (pc *panelController) buildErrorBar(keyPrefix string) {
	ui.DynamicOn(func() errorBarKey {
		_ = pc.revSig.Get()
		return errorBarKey{msg: pc.lastErr, noMsg: pc.lastErrNoMsg}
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
		ui.Row().Key(keyPrefix+"-err").Style(
			s.Width(s.Fill), s.Padding(theme.Space6, theme.Space10),
			s.Align(s.Center), s.Gap(theme.Space8), s.Background(s.Palette.Danger.Alpha(0.10)),
		).Children(func() {
			ui.Text(textFn).Style(
				s.FontSize(theme.FontCaption), s.TextColor(s.Palette.Danger),
				s.Grow(1), s.MinWidth(0),
			)
			action.Button(action.ButtonSpec{
				Key:     keyPrefix + "-err-retry",
				Label:   locales.CommonRetry,
				Icon:    icons.RefreshCw,
				Tone:    action.ToneOutline,
				Size:    action.SizeXS,
				OnClick: pc.recoverFromError,
			})
			action.IconButton(action.IconSpec{
				Key:        keyPrefix + "-err-dismiss",
				Icon:       icons.Close,
				Label:      locales.CommonDismissToast,
				Size:       20,
				IconSize:   11,
				NoTooltip:  true,
				ShrinkZero: true,
				OnClick: func() {
					pc.clearError()
					pc.bump()
				},
			})
		})
	})
}
