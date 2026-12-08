// chat_composer_fit.go 对齐旧 Plume composer/fit.ts，按卡片宽度与实测文案宽度计算底部工具栏分级退让并构建工具栏。
package composer

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/modelmenu"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"

	chatrun "plume/internal/app/chat/running"
	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/state/kit/pane"
)

const (
	// ComposerFitAll 全量显示工具栏全部控件。
	ComposerFitAll = 0
	// composerFitNoPermLabel 权限签收起文字与下拉箭头，仅保留图标与完整悬停提示。
	ComposerFitNoPermLabel = 1
	// composerFitNoMeter 在 Level 1 基础上进一步收起上下文圆环与截图快捷图标。
	ComposerFitNoMeter = 2
	// composerFitNoThinkLabel 在极窄三栏下收起推理强度文字，仅保留 28×28 大脑图标并收紧模型按钮内边距，确保发送按钮留在卡片内。
	ComposerFitNoThinkLabel = 3
	composerFitMax          = ComposerFitNoThinkLabel

	ComposerMinModelNameWidth       float32 = 88
	ComposerBarButtonSize           float32 = 28
	ComposerSendButtonSize          float32 = 30
	composerBarGap                  float32 = 4
	ComposerModelChromeWidth        float32 = 48
	ComposerModelCompactChromeWidth float32 = 40
)

type ComposerFitMetrics struct {
	InnerW, PermFullW, PermIconW, ExternalLeftW float32
	ShowScreenshot, HasMeter, HasModel          bool
	ModelNameW, ModelChromeW                    float32
	ModelCompactChromeW                         float32
	ThinkingW, ThinkingIconW, ConnectMagpieW    float32
}

// composerFitSettle 从全量展示开始逐级试探，停在第一个不再紧迫或不再溢出的级别（纯函数，对齐 fit.ts settle）。
func ComposerFitSettle(m ComposerFitMetrics) int {
	if m.InnerW <= 0 {
		return ComposerFitAll
	}
	for level := ComposerFitAll; level < composerFitMax; level++ {
		if !composerFitTightAt(m, level) {
			return level
		}
	}
	return composerFitMax
}

func composerFitTightAt(m ComposerFitMetrics, level int) bool {
	avail := m.InnerW - composerFitFixedWidthAt(m, level)
	if avail < 0 {
		return true
	}
	if !m.HasModel {
		return false
	}
	// 与 Electron fit.ts 一致：模型名既被截断（留 1px 小数余量防抖）又窄于 88px 时才触发下一级退让。
	truncated := m.ModelNameW > avail+1
	return truncated && avail < ComposerMinModelNameWidth
}

func composerFitFixedWidthAt(m ComposerFitMetrics, level int) float32 {
	leftW, rightW := ComposerBarButtonSize, float32(0)
	addLeft := func(w float32) {
		if w > 0 {
			leftW += composerBarGap + w
		}
	}
	addRight := func(w float32) {
		if w > 0 {
			if rightW > 0 {
				rightW += composerBarGap
			}
			rightW += w
		}
	}
	if m.ShowScreenshot && level < ComposerFitNoMeter {
		addLeft(ComposerBarButtonSize)
	}
	addLeft(m.ExternalLeftW)
	if m.HasModel {
		chromeW, thinkW := m.ModelChromeW, m.ThinkingW
		if level >= ComposerFitNoThinkLabel {
			if m.ModelCompactChromeW > 0 {
				chromeW = m.ModelCompactChromeW
			}
			thinkW = max(ComposerBarButtonSize, m.ThinkingIconW)
		}
		addLeft(chromeW)
		addLeft(thinkW)
	} else {
		addLeft(m.ConnectMagpieW)
	}
	permW := m.PermFullW
	if level >= ComposerFitNoPermLabel {
		permW = m.PermIconW
	}
	addRight(permW)
	if m.HasMeter && level < ComposerFitNoMeter {
		addRight(ComposerBarButtonSize)
	}
	addRight(ComposerSendButtonSize)
	return leftW + composerBarGap + rightW
}

// measureComposerFitLevelFor 根据当前帧目标窗格卡片宽度与各按钮文案实测宽度同步计算退让级别。
func (a *view) measureComposerFitLevelFor(c *ui.Context, pc paneComposer, cardW float32, hasCtx, hasModel bool, extLeftW float32) int {
	if cardW <= 0 || c == nil {
		return ComposerFitAll
	}
	m := locales.In(c.Locale())
	measureW := func(str string) float32 {
		return c.ShapeText(str, s.FontSize(theme.FontControl), 0).Width
	}
	permLabel := chattools.PermissionModeLabelFor(m, a.Prefs.ResolvedPermissionMode())
	if a.host.EffectivePermissionLabelFor != nil {
		permLabel = a.host.EffectivePermissionLabelFor(m, pc.cwd())
	}
	permTextW := measureW(permLabel)
	metrics := ComposerFitMetrics{
		InnerW: cardW - 30, PermFullW: 48 + permTextW, PermIconW: ComposerBarButtonSize,
		ShowScreenshot: a.showScreenshotInComposer(pc.cp.Mode == pane.ModeChild), ExternalLeftW: extLeftW,
		HasMeter: hasCtx, HasModel: hasModel, ModelChromeW: ComposerModelChromeWidth,
		ModelCompactChromeW: ComposerModelCompactChromeWidth, ThinkingIconW: ComposerBarButtonSize,
	}
	if hasModel {
		model, modelLabel := modelmenu.ComposerModelTriggerLabelFor(a.App, a.host.ModelMenu, pc.cp)
		metrics.ModelNameW = measureW(modelLabel)
		options := kit.ThinkingOptionsForModel(model.SupportsThinking, model.ThinkingOptions)
		opt := options[kit.ThinkingOptionIndex(modelmenu.ThinkingEffortForPane(a.App, a.host.ModelMenu, pc.cp), options)]
		metrics.ThinkingW = 44 + measureW(opt.Label(m))
	} else {
		metrics.ConnectMagpieW = 34 + measureW(m.ChatConnectMagpie())
	}
	return ComposerFitSettle(metrics)
}

func bindPressState(el ui.Element, active func() bool, dst *ui.Signal[bool]) {
	el.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Button == 0 && (active == nil || active()) {
			dst.Set(true)
		} else if ev.Kind == ui.PointerRelease || ev.Kind == ui.PointerCancel {
			dst.Set(false)
		}
	})
}

func centerScalePose(sc *ui.Animated) s.Attr {
	return ui.LivePose(func() s.Transform {
		if v := sc.Get(); v != 1 {
			return s.Transform{Scale: v, OriginX: s.Frac(0.5), OriginY: s.Frac(0.5)}
		}
		return s.Transform{}
	})
}

func (a *view) buildComposerAttachBtn(p theme.Palette, pc paneComposer, m locales.Messages, disabled, reduced bool, microSpring ui.Animation) {
	attHovered, attPressed := ui.NewSignal(false), ui.NewSignal(false)
	attAttrs := []s.Attr{s.Width(28), s.Height(28), s.NoShrink(true), s.Radius(14), s.Align(s.Center), s.Justify(s.Center)}
	if disabled {
		attAttrs = append(attAttrs, s.Opacity(0.45))
	} else {
		attScale := anim.AnimateToOrJump(func() float32 {
			if attPressed.Get() {
				return theme.PressScaleDown
			}
			if attHovered.Get() {
				return 1.04
			}
			return 1
		}, microSpring, func() bool { return reduced })
		attAttrs = append(attAttrs, centerScalePose(attScale), s.Cursor(s.CursorPointer), theme.HoverAttr(p.Animating), s.Dynamic(func() s.Attr {
			if attPressed.Get() {
				return s.Background(p.Elevated)
			}
			if attHovered.Get() {
				return s.Background(p.CardHover)
			}
			return s.Background(s.Transparent)
		}))
	}
	btn := ui.ButtonBase().Key(pc.scoped("composer-attach")).Style(attAttrs...).Label(m.AppAttachDialogTitle()).Tooltip(m.ChatAttachTooltip()).Disabled(disabled)
	if !disabled {
		btn.OnHover(attHovered.Set).OnClick(func() { a.openAttachmentsDialogFor(pc) })
		bindPressState(btn, nil, attPressed)
	}
	btn.Children(func() {
		kit.AnimatedIcon(pc.scoped("composer-attach-plus"), icons.Plus, 15, p.Icon, func() bool { h := attHovered.Get(); return !disabled && h }, reduced)
	})
}

// buildComposerToolbarFor 为目标 ChatPane 渲染 Retained 响应式底部工具栏（零输入框重建与失焦）。
func (a *view) buildComposerToolbarFor(p theme.Palette, pc paneComposer, cardW func() float32, hasModelFn, runningFn, canSendFn func() bool, submit func()) {
	c := ui.Current()
	m, isChild := locales.In(c.Locale()), pc.cp.Mode == pane.ModeChild
	steer, disabled, reduced := pc.cp.Child.SteerMode, pc.cp.Child.ComposerDisabled, a.ReduceMotion() || p.Reduced
	microSpring := ui.Animation{Spring: ui.SpringOptions{Duration: 170 * time.Millisecond, Bounce: 0.22}}
	extItemsW := ui.NewSignal(float32(0))
	fitMemo := ui.NewMemo(func() int {
		a.watchDomains(kit.DomainComposer, kit.DomainChat, kit.DomainSettings, kit.DomainPlugins, kit.DomainLayout)
		_, hasCtx := a.contextUsageForPane(pc)
		return a.measureComposerFitLevelFor(c, pc, cardW(), hasCtx, hasModelFn(), extItemsW.Get())
	})
	ui.Watch(fitMemo.Get, func(level, _ int) {
		if level >= ComposerFitNoMeter && a.Overlays.ContextMenuOpen && (a.Overlays.AnchorPaneID == "" || a.Overlays.AnchorPaneID == pc.cp.ID) {
			a.Overlays.ContextMenuOpen = false
			a.Signals.Notify(kit.DomainOverlays)
		}
	})

	ui.Row().Key(pc.scoped("composer-bar")).Style(s.Width(s.Fill), s.Padding(2, 16, 10, 12), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(composerBarGap)).Children(func() {
		ui.Row().Key(pc.scoped("composer-bar-left")).Style(s.Shrink(1), s.MinWidth(0), s.Overflow(s.Clip), s.Align(s.Center), s.Gap(composerBarGap)).Children(func() {
			a.buildComposerAttachBtn(p, pc, m, disabled, reduced, microSpring)
			if !steer {
				ui.Show(func() bool {
					a.watchDomains(kit.DomainSettings, kit.DomainPlugins)
					return fitMemo.Get() < ComposerFitNoMeter && a.showScreenshotInComposer(isChild)
				}, func() { a.buildComposerScreenshotButtonFor(pc, p, m) })
				a.buildExternalComposerItemsFor(p, pc, func(w float32) {
					if extItemsW.Peek() != w {
						extItemsW.Set(w)
					}
				})
			}
			type modelSlotKey struct{ hasModel, thinkIconOnly bool }
			modelSlotMemo := ui.NewMemo(func() modelSlotKey { return modelSlotKey{hasModelFn(), fitMemo.Get() >= ComposerFitNoThinkLabel} })
			ui.DynamicOn(modelSlotMemo.Get, func(mk modelSlotKey) {
				if mk.hasModel && pc.cp.Child.ReadOnlyModelBadge {
					if pc.sid() != "" {
						modelmenu.BuildReadOnlyModelBadgeFor(a.App, a.host.ModelMenu, p, pc.cp, pc.cp.Child.ModelBadgeTip)
					}
				} else if mk.hasModel && !steer {
					modelmenu.BuildModelTriggerFor(a.App, a.host.ModelMenu, p, mk.thinkIconOnly, pc.cp)
					chatrun.BuildThinkingTriggerFor(a.App, a.host.Running, p, mk.thinkIconOnly, pc.cp)
				} else if !steer {
					a.buildConnectMagpieButtonFor(pc, p)
				}
			})
		})

		ui.Row().Key(pc.scoped("composer-bar-right")).Style(s.NoShrink(true), s.Align(s.Center), s.Gap(composerBarGap)).Children(func() {
			if !steer {
				permMemo := ui.NewMemo(func() bool { return fitMemo.Get() >= ComposerFitNoPermLabel })
				ui.DynamicOn(permMemo.Get, func(iconOnly bool) { chattools.BuildPermissionTriggerFor(a.App, a.host.Tools, p, iconOnly, pc.cp) })
			}
			ui.Dynamic(func() {
				a.watchDomains(kit.DomainChat, kit.DomainComposer)
				if info, hasCtx := a.contextUsageForPane(pc); hasCtx && !disabled && (fitMemo.Get() < ComposerFitNoMeter || (steer && pc.sid() != "")) {
					a.buildContextRingTriggerFor(pc, info, p)
				}
			})
			a.buildComposerSendBtn(p, pc, m, steer, disabled, reduced, microSpring, runningFn, canSendFn, submit)
		})
	})
}

func (a *view) buildComposerSendBtn(p theme.Palette, pc paneComposer, m locales.Messages, steer, disabled, reduced bool, microSpring ui.Animation, runningFn, canSendFn func() bool, submit func()) {
	actHovered, actPressed := ui.NewSignal(false), ui.NewSignal(false)
	actMode := ui.NewMemo(func() uint8 {
		if runningFn() && !steer {
			return 1
		}
		if canSendFn() && !disabled {
			return 2
		}
		return 0
	})
	sendScale := anim.AnimateToOrJump(func() float32 {
		switch {
		case actMode.Get() == 0:
			return 1
		case actPressed.Get():
			return 0.92
		case actHovered.Get():
			return 1.06
		default:
			return 1
		}
	}, microSpring, func() bool { return reduced })
	actLabel := func() string {
		if actMode.Get() == 1 {
			return m.CommonStop()
		}
		return m.CommonSend()
	}
	action := ui.ButtonBase().Key(pc.scoped("send-stop")).Style(
		s.Width(ComposerSendButtonSize), s.Height(ComposerSendButtonSize), s.NoShrink(true), s.Radius(ComposerSendButtonSize/2),
		s.Align(s.Center), s.Justify(s.Center), theme.HoverAttr(p.Animating), centerScalePose(sendScale),
		s.Dynamic(func() s.Attr {
			if actMode.Get() == 0 {
				return s.Background(p.Ink.Alpha(0.14))
			}
			bg := p.Ink
			if actPressed.Get() {
				bg = p.Ink.Alpha(0.76)
			} else if actHovered.Get() {
				bg = p.Ink.Alpha(0.86)
			}
			return s.Of(s.Background(bg), s.Cursor(s.CursorPointer))
		}),
	).Disabled(func() bool { return actMode.Get() == 0 }).Label(actLabel).Tooltip(actLabel).OnHover(actHovered.Set).OnClick(func() {
		switch actMode.Peek() {
		case 1:
			if sid := pc.sid(); sid != "" && a.host.StopSession != nil {
				a.host.StopSession(sid)
			} else if a.host.StopCurrent != nil {
				a.host.StopCurrent()
			}
		case 2:
			submit()
		}
	})
	bindPressState(action, func() bool { return actMode.Peek() != 0 }, actPressed)
	action.Children(func() {
		ui.DynamicOn(actMode.Get, func(mode uint8) {
			icon, iconSize, iconCol := icons.Send, float32(15), p.Float
			if mode == 1 {
				icon, iconSize = icons.Stop, 12
			} else if mode == 0 {
				iconCol = p.Icon.Alpha(0.62)
			}
			kit.AnimatedIcon(pc.scoped("send-stop-ico"), icon, iconSize, iconCol, func() bool { return mode != 0 && actHovered.Get() }, reduced)
		})
	})
}

// applyComposerDockFlight 通过 FLIP 几何记录追踪欢迎页发送首条消息后的过渡，以 LivePose + OnFrame 飞落至底部停靠位。
func (a *view) applyComposerDockFlight(outer ui.Element, pc paneComposer, centered, skip bool) {
	if skip {
		pc.draft.ComposerFlightActive, pc.draft.ComposerFlightPending = false, false
		return
	}
	c, reduced := ui.Current(), a.ReduceMotion()
	if !pc.draft.ComposerFlightActive && pc.compEl != nil && pc.compEl.Valid() {
		if prev := pc.compEl.Bounds(); prev.H > 0 {
			pc.draft.ComposerLastCardY, pc.draft.ComposerLastCardH = prev.Y, prev.H
		}
	}
	if centered != pc.draft.ComposerLastCentered {
		prevY, pending := pc.draft.ComposerLastCardY, pc.draft.ComposerFlightPending
		pc.draft.ComposerLastCentered, pc.draft.ComposerFlightPending = centered, false
		if !centered && pending && !reduced && prevY > 0 {
			paneTop, paneH := kit.MainToolbarHeight, max(float32(200), c.Size().Peek().Height-kit.MainToolbarHeight-kit.CardInset-2)
			if pc.paneEl != nil && pc.paneEl.Valid() {
				if pr := pc.paneEl.Bounds(); pr.H > 0 {
					paneTop, paneH = pr.Y, pr.H
				}
			}
			estH := float32(86)
			if (len(pc.draft.Attachments) > 0 || len(pc.draft.Quotes) > 0) && pc.draft.ComposerLastCardH > estH {
				estH = min(pc.draft.ComposerLastCardH, 168)
			}
			pc.draft.ComposerFlightStart, pc.draft.ComposerFlightActive = c.Now(), true
			pc.draft.ComposerFlightDeltaY = min(max(prevY-(paneTop+paneH-19-estH), float32(-540)), float32(-44))
		} else {
			pc.draft.ComposerFlightActive = false
		}
	} else if !centered {
		pc.draft.ComposerFlightPending = false
	}
	if !pc.draft.ComposerFlightActive || reduced {
		pc.draft.ComposerFlightActive = false
		return
	}
	y0, sx0, sy0, done0 := anim.ComposerDockFlightTransform(c.Now().Sub(pc.draft.ComposerFlightStart), pc.draft.ComposerFlightDeltaY)
	if done0 {
		pc.draft.ComposerFlightActive = false
		return
	}
	mkPose := func(y, sx, sy float32) s.Transform {
		return s.Transform{Y: y, ScaleX: sx, ScaleY: sy, OriginX: s.Frac(0.5), OriginY: s.Frac(0.5)}
	}
	poseSig := ui.NewSignal(mkPose(y0, sx0, sy0))
	outer.Style(ui.LivePose(poseSig))
	loop := ui.OnFrame(func(f ui.Frame) bool {
		y, sx, sy, done := anim.ComposerDockFlightTransform(f.Now.Sub(pc.draft.ComposerFlightStart), pc.draft.ComposerFlightDeltaY)
		if done {
			pc.draft.ComposerFlightActive = false
			poseSig.Set(s.Transform{})
			return false
		}
		poseSig.Set(mkPose(y, sx, sy))
		return true
	})
	ui.OnCleanup(func() { loop.Stop(); pc.draft.ComposerFlightActive = false })
}
