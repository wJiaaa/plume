// chat_composer_fit.go 对齐旧 Plume composer/fit.ts，按卡片宽度与实测文案宽度计算底部工具栏分级退让并构建工具栏。
package composer

import (
	"math"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/modelmenu"
	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	uicomposer "plume/internal/ui/engines/richinput/composer"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	// ComposerFitAll 全量显示工具栏全部控件。
	ComposerFitAll = 0
	// composerFitNoPermLabel 权限签收起文字与下拉箭头，仅保留图标与完整悬停提示。
	ComposerFitNoPermLabel = 1
	// composerFitNoMeter 在 Level 1 基础上进一步收起上下文圆环与外部插件按钮。
	ComposerFitNoMeter = 2
	// composerFitNoThinkLabel 在极窄三栏下收起推理强度文字，仅保留 28×28 大脑图标并收紧模型按钮内边距，确保发送按钮留在卡片内。
	ComposerFitNoThinkLabel = 3
	composerFitMax          = ComposerFitNoThinkLabel

	ComposerMinModelNameWidth       float32 = 88
	ComposerBarButtonSize           float32 = 28
	ComposerSendButtonSize          float32 = uicomposer.SendButtonSize
	composerBarGap                  float32 = uicomposer.BarGap
	ComposerModelChromeWidth        float32 = 48
	ComposerModelCompactChromeWidth float32 = 40
	composerFastBoltSlotWidth       float32 = 16
)

type ComposerFitMetrics struct {
	InnerW, PermFullW, PermIconW, ExternalLeftW   float32
	HasMeter, HasModel, HasFast                   bool
	ModelNameW, ModelChromeW, ModelCompactChromeW float32
	ThinkingW, ThinkingIconW, ConfigureModelsW    float32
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
	if level < ComposerFitNoMeter {
		addLeft(m.ExternalLeftW)
	}
	if m.HasModel {
		chromeW, thinkW := m.ModelChromeW, m.ThinkingW
		if level >= ComposerFitNoThinkLabel {
			if m.ModelCompactChromeW > 0 {
				chromeW = m.ModelCompactChromeW
			}
			// 仅在当前模型实际展示推理强度按钮时才保留缩略图标宽度，避免隐藏按钮后仍占 28px 占位。
			if m.ThinkingW > 0 {
				thinkW = max(ComposerBarButtonSize, m.ThinkingIconW)
			}
		}
		addLeft(chromeW)
		addLeft(thinkW)
		if m.HasFast {
			addLeft(composerFastBoltSlotWidth)
		}
	} else {
		addLeft(m.ConfigureModelsW)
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

type composerFitInputs struct {
	permLabel      string
	modelLabel     string
	thinkingLabel  string
	configureLabel string
	extLeftW       float32
	hasCtx         bool
	hasModel       bool
	hasThinking    bool
	hasFast        bool
}

func (a *view) resolveComposerFitInputsFor(m locales.Messages, pc paneComposer, hasCtx, hasModel bool, extLeftW float32) composerFitInputs {
	permLabel := chattools.PermissionModeLabelFor(m, a.app.Prefs.ResolvedPermissionMode())
	if a.host.EffectivePermissionLabelFor != nil {
		permLabel = a.host.EffectivePermissionLabelFor(m, pc.cwd())
	}
	in := composerFitInputs{
		permLabel: permLabel,
		extLeftW:  extLeftW,
		hasCtx:    hasCtx,
		hasModel:  hasModel,
	}
	if hasModel {
		model, modelLabel := modelmenu.ComposerModelTriggerLabelFor(a.app, a.host.ModelMenu, pc.cp)
		in.modelLabel = modelLabel
		if kit.ModelHasAdjustableThinking(model.SupportsThinking, model.ThinkingOptions) {
			options := kit.ThinkingOptionsForModel(model.SupportsThinking, model.ThinkingOptions)
			effort := modelmenu.ThinkingEffortForPane(a.app, a.host.ModelMenu, pc.cp)
			in.hasThinking = true
			in.thinkingLabel = options[kit.ThinkingOptionIndex(effort, options)].Label(m)
		}
		in.hasFast = modelmenu.PaneFastModeActive(a.app, a.host.ModelMenu, pc.cp)
	} else {
		in.configureLabel = m.ChatConfigureModels()
	}
	return in
}

func measureComposerFitMetricsFromInputs(c *ui.Context, in composerFitInputs) ComposerFitMetrics {
	if c == nil {
		return ComposerFitMetrics{}
	}
	measureW := func(str string) float32 { return c.ShapeText(str, s.FontSize(theme.FontControl), 0).Width }
	metrics := ComposerFitMetrics{
		PermFullW:           48 + measureW(in.permLabel),
		PermIconW:           ComposerBarButtonSize,
		ExternalLeftW:       in.extLeftW,
		HasMeter:            in.hasCtx,
		HasModel:            in.hasModel,
		HasFast:             in.hasFast,
		ModelChromeW:        ComposerModelChromeWidth,
		ModelCompactChromeW: ComposerModelCompactChromeWidth,
		ThinkingIconW:       ComposerBarButtonSize,
	}
	if in.hasModel {
		metrics.ModelNameW = measureW(in.modelLabel)
		if in.hasThinking {
			metrics.ThinkingW = 16 + measureW(in.thinkingLabel)
			metrics.ThinkingIconW = 14
		} else {
			metrics.ThinkingIconW = 0
		}
	} else {
		metrics.ConfigureModelsW = 34 + measureW(in.configureLabel)
	}
	return metrics
}

func (a *view) measureComposerFitMetricsFor(c *ui.Context, m locales.Messages, pc paneComposer, hasCtx, hasModel bool, extLeftW float32) ComposerFitMetrics {
	if c == nil {
		return ComposerFitMetrics{}
	}
	return measureComposerFitMetricsFromInputs(c, a.resolveComposerFitInputsFor(m, pc, hasCtx, hasModel, extLeftW))
}

type composerBarCtx struct {
	pal      ui.Reader[theme.Palette]
	pc       paneComposer
	readMsgs func() locales.Messages
	readRed  func() bool
	steer    bool
	disabled bool
}

func (a *view) buildComposerAttachBtn(bc composerBarCtx) {
	pc, readMsgs := bc.pc, bc.readMsgs
	uicomposer.ToolButton(uicomposer.ToolButtonSpec{
		Key:      pc.scoped("composer-attach"),
		Icon:     icons.Plus,
		Label:    func() string { return readMsgs().AppAttachDialogTitle() },
		Tooltip:  func() string { return readMsgs().ChatAttachTooltip() },
		Disabled: bc.disabled,
		OnClick:  func() { a.openAttachmentsDialogFor(pc) },
		Reduced:  bc.readRed,
	})
}

// buildComposerToolbarFor 为目标 ChatPane 渲染 Retained 响应式底部工具栏（零输入框重建与失焦）。
func (a *view) buildComposerToolbarFor(pc paneComposer, cardW func() float32, hasModelFn, runningFn, canSendFn func() bool, submit func()) {
	c, pal := ui.Current(), theme.Reader()
	readRed, readMsgs := a.reducedReader(pal), func() locales.Messages { return locales.In(c.Locale()) }
	steer, disabled := pc.cp.Child.SteerMode, pc.cp.Child.ComposerDisabled
	barCtx := composerBarCtx{
		pal:      pal,
		pc:       pc,
		readMsgs: readMsgs,
		readRed:  readRed,
		steer:    steer,
		disabled: disabled,
	}
	extItemsW := ui.NewSignal(float32(0))
	compSig := pc.cp.EnsureComposer().ComposerSignals()
	// 上下文用量在每轮流式与会话切换时仅计算一次，由工具栏退让与右侧圆环共享，避免重复扫描整段消息列表。
	ctxUsageMemo := ui.NewMemo(func() ctxRingSnap {
		_, _ = a.app.WatchStageNav(), a.app.WatchViewsRev()
		_, _, _ = compSig.WatchDraftRev(), a.app.ModelCatalogRev(), a.app.Workspace.WatchWorkspaceRev()
		_ = a.app.SidebarSignals().WatchSessions()
		if sig := a.app.ViewSignal(pc.sid(), a.app.ViewForPane(pc.cp)); sig != nil {
			_, _, _ = sig.WatchMeta(), sig.WatchRunning(), sig.WatchMessages()
		}
		info, hasCtx := a.contextUsageForPane(pc)
		if !hasCtx {
			return ctxRingSnap{}
		}
		r := float32(min(max(info.Ratio, 0), 1))
		return ctxRingSnap{
			show:    true,
			warn:    info.Ratio >= 0.80,
			ratio:   r,
			usedTok: info.UsedTokens,
			winTok:  info.WindowTotal,
			pct:     int(math.Round(float64(r) * 100)),
		}
	})
	hasCtxMemo := ui.NewMemo(func() bool { return ctxUsageMemo.Get().show })
	// 先按工具栏文案与布尔槽位等值去重，仅当权限/模型/思考标签或外挂宽实际变化时才触发 3–4 次 ShapeText。
	fitInputsMemo := ui.NewMemo(func() composerFitInputs {
		_, _ = a.app.WatchStageNav(), a.app.SidebarSignals().WatchSessions()
		_, _, _ = compSig.WatchDraftRev(), a.app.ModelCatalogRev(), a.app.Workspace.WatchWorkspaceRev()
		_, _ = a.app.AgentRuntime.Workflow.WatchPermRev(), a.app.AgentRuntime.Workflow.WatchPlanModeRev()
		_ = a.app.ViewSignal(pc.sid(), a.app.ViewForPane(pc.cp)).WatchMeta()
		plugSig := a.app.PluginsSignals()
		_, _ = plugSig.WatchEngineModels(), plugSig.WatchCatalog()
		return a.resolveComposerFitInputsFor(readMsgs(), pc, hasCtxMemo.Get(), hasModelFn(), extItemsW.Get())
	})
	metricsMemo := ui.NewMemo(func() ComposerFitMetrics {
		return measureComposerFitMetricsFromInputs(c, fitInputsMemo.Get())
	})
	stageWSig := pc.cp.EnsureStageW()
	fitMemo := ui.NewMemo(func() int {
		_ = stageWSig.Get()
		_ = a.app.WatchStageNav()
		_ = a.app.WatchPanelGeomRev()
		mt := metricsMemo.Get()
		mt.InnerW = cardW() - 30 // 内卡片左右各 1px 边框 + 工具栏 Padding(2, 16, 10, 12) 左右共 28px。
		return ComposerFitSettle(mt)
	})
	ps := a.app.PaneScopeFor(pc.cp)
	ui.Watch(fitMemo.Get, func(level, _ int) {
		if level >= ComposerFitNoMeter && ps != nil && ps.ContextOpen {
			ps.SetContextOpen(false)
		}
	})
	ui.Row().Key(pc.scoped("composer-bar")).Style(
		s.Width(s.Fill),
		s.Padding(uicomposer.BarPadTop, uicomposer.BarPadRight, uicomposer.BarPadBottom, uicomposer.BarPadLeft),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(composerBarGap),
	).Children(func() {
		ui.Row().Key(pc.scoped("composer-bar-left")).Style(s.Shrink(1), s.MinWidth(0), s.Overflow(s.Clip), s.Align(s.Center), s.Gap(composerBarGap)).Children(func() {
			a.buildComposerAttachBtn(barCtx)
			if !steer {
				ui.Show(func() bool { return fitMemo.Get() < ComposerFitNoMeter }, func() {
					a.buildExternalComposerItemsFor(pc, func(w float32) {
						if extItemsW.Peek() != w {
							extItemsW.Set(w)
						}
					})
				})
			}
			type modelSlotKey struct{ hasModel, thinkIconOnly bool }
			modelSlotMemo := ui.NewMemo(func() modelSlotKey { return modelSlotKey{hasModelFn(), fitMemo.Get() >= ComposerFitNoThinkLabel} })
			ui.DynamicOn(modelSlotMemo.Get, func(mk modelSlotKey) {
				if mk.hasModel && pc.cp.Child.ReadOnlyModelBadge {
					if pc.sid() != "" {
						modelmenu.BuildReadOnlyModelBadgeFor(a.app, a.host.ModelMenu, pc.cp, pc.cp.Child.ModelBadgeTip)
					}
				} else if mk.hasModel && !steer {
					modelmenu.BuildModelTriggerFor(a.app, a.host.ModelMenu, mk.thinkIconOnly, pc.cp)
				} else if !steer {
					a.buildConfigureModelsButtonFor(pc)
				}
			})
		})
		ui.Row().Key(pc.scoped("composer-bar-right")).Style(s.NoShrink(true), s.Align(s.Center), s.Gap(composerBarGap)).Children(func() {
			if !steer && !pc.cp.Child.HidePermission {
				permMemo := ui.NewMemo(func() bool { return fitMemo.Get() >= ComposerFitNoPermLabel })
				ui.DynamicOn(permMemo.Get, func(iconOnly bool) {
					chattools.BuildPermissionTriggerFor(a.app, a.host.Tools, iconOnly, pc.cp)
				})
			}
			ctxRingMemo := ui.NewMemo(func() ctxRingSnap {
				_, _ = a.app.WatchStageNav(), compSig.WatchDraftRev()
				snap := ctxUsageMemo.Get()
				if !snap.show || disabled || !(fitMemo.Get() < ComposerFitNoMeter || (steer && pc.sid() != "")) {
					return ctxRingSnap{}
				}
				return snap
			})
			ui.Show(func() bool { return ctxRingMemo.Get().show }, func() { a.buildContextRingTriggerFor(pc, ctxRingMemo, pal, readMsgs) })
			if !disabled && a.host.BuildTrailingComposerItems != nil {
				a.mountExternalComposerSlot(pc, true, func(sid string) {
					a.host.BuildTrailingComposerItems(sid)
				})
			}
			a.buildComposerSendBtn(barCtx, runningFn, canSendFn, submit)
		})
	})
}

func (a *view) buildComposerSendBtn(bc composerBarCtx, runningFn, canSendFn func() bool, submit func()) {
	pc, readMsgs := bc.pc, bc.readMsgs
	steer, disabled := bc.steer, bc.disabled
	uicomposer.SendButton(uicomposer.SendButtonSpec{
		Key: pc.scoped("send-stop"),
		Mode: func() uicomposer.SendMode {
			// 可发送优先：执行态下用户已输入文字、附件或引用时立即切回发送按钮（一键插话/追问），提交清空后自然回落到停止方块。
			if canSendFn() && !disabled {
				return uicomposer.SendReady
			}
			if runningFn() && !steer {
				return uicomposer.SendStop
			}
			return uicomposer.SendIdle
		},
		SendLabel: func() string { return readMsgs().CommonSend() },
		StopLabel: func() string { return readMsgs().CommonStop() },
		OnSend:    submit,
		OnStop: func() {
			if sid := pc.sid(); sid != "" && a.host.StopSession != nil {
				a.host.StopSession(sid)
			} else if a.host.StopCurrent != nil {
				a.host.StopCurrent()
			}
		},
		Reduced: bc.readRed,
	})
}

var childComposerDockStyle = s.Of(s.Width(s.Fill), s.Justify(s.Center), s.Padding(0, 16, 19, 16))

// BuildPendingChildComposer 按空草稿的单行输入区和工具栏预留位置，绑定会话前不创建编辑器或注册快捷键。
func BuildPendingChildComposer(a *state.App) {
	ui.Row().Style(childComposerDockStyle).Children(func() {
		ui.Box().Style(
			s.Grow(1), s.MinWidth(0), s.MaxWidth(func() s.Length { return s.Px(a.ChatMaxWidth()) }),
			s.BorderWidth(1), theme.StyleOf(theme.Reader(), func(cur theme.Palette) s.Attr {
				return uicomposer.CardSurface(cur, false, false)
			}),
		).Children(func() {
			ui.Box().Style(s.Height(func() s.Length {
				input := uicomposer.InputPadTop + a.Prefs.FontSizeValue()*uicomposer.DefaultLineHeight + uicomposer.InputPadBottom
				bar := uicomposer.BarPadTop + uicomposer.SendButtonSize + uicomposer.BarPadBottom
				return s.Px(input + bar)
			}))
		})
	})
}

func (a *view) bindComposerDockHeight(
	outer ui.Element,
	outerSize ui.Reader[ui.Size],
	pc paneComposer,
	centeredFn, reactiveCentered func() bool,
) {
	pc.cp.EnsureComposerDockH()
	pc.cp.EnsureDockSnapDone()
	if !ui.Untrack(centeredFn) {
		pc.cp.DockSnapPending = true
	}
	if reactiveCentered != nil {
		firstCentered := true
		ui.Watch(reactiveCentered, func(nowCentered, prevCentered bool) {
			if firstCentered {
				firstCentered = false
				return
			}
			if prevCentered && !nowCentered {
				pc.cp.DockSnapPending = true
			}
		})
	}
	ui.Watch(outerSize.Get, func(sz, _ ui.Size) {
		if !ui.Untrack(centeredFn) {
			pc.cp.SetComposerDockH(sz.Height)
		}
	})
	ui.AfterFrame(func() {
		if outer.Valid() && !ui.Untrack(centeredFn) && pc.cp.DockSnapPending && !pc.cp.AuxSlotAnimating {
			pc.cp.DockSnapPending = false
			pc.cp.CompleteDockSnap(outer.Bounds().H)
		}
	})
}

// watchComposerWelcomeFocus 维护常驻输入框在欢迎页与对话态切换间的焦点契约：
// 1) 从对话态切回欢迎页时为激活窗格归还键盘焦点（无审批/提问卡阻塞）；
// 2) 从欢迎页切入另一条已有历史会话且非首条发送/显式保焦时释放欢迎页 AutoFocus 遗留焦点，避免劫持目标会话审批卡快捷键。
func (a *view) watchComposerWelcomeFocus(c *ui.Context, pc paneComposer, reactiveCentered func() bool) {
	if reactiveCentered == nil {
		return
	}
	type focusSnap struct {
		centered bool
		sid      string
	}
	first := true
	ui.Watch(func() focusSnap {
		_ = a.app.WatchStageNav()
		return focusSnap{centered: reactiveCentered(), sid: pc.sid()}
	}, func(cur, prev focusSnap) {
		if first {
			first = false
			return
		}
		if cur.centered && !prev.centered {
			if !a.app.IsActivePane(pc.cp) || pc.inputEl == nil {
				return
			}
			hasHumanCard := cur.sid != "" && slices.ContainsFunc(a.app.AgentRuntime.Approvals(), func(pa *state.PendingApproval) bool {
				return pa != nil && pa.Req.SessionID == cur.sid
			})
			if hasHumanCard {
				return
			}
			c.Post(func() {
				if ui.Untrack(reactiveCentered) && pc.inputEl.Valid() && !ui.Untrack(pc.inputEl.Focused) {
					pc.inputEl.Focus()
				}
			})
			return
		}
		if prev.centered && !cur.centered {
			keepFocus := cur.sid == "" || cur.sid == prev.sid ||
				pc.draft.PendingFocus || pc.draft.PendingFocusEnd ||
				pc.draft.ComposerFlightPending || pc.draft.ComposerFlightActive
			if !keepFocus && pc.inputEl != nil && pc.inputEl.Valid() && ui.Untrack(pc.inputEl.Focused) {
				c.Post(func() {
					if !ui.Untrack(reactiveCentered) && !pc.draft.PendingFocus && !pc.draft.PendingFocusEnd &&
						pc.inputEl.Valid() && ui.Untrack(pc.inputEl.Focused) {
						c.Blur()
					}
				})
			}
		}
	})
}

// applyComposerDockFlight 通过 FLIP 几何记录追踪常驻输入框在欢迎页居中与底部停靠之间切换的过渡，
// 以单一常驻 LivePose + OnFrame 飞落到底部停靠位，全程不销毁重建编辑器。
func (a *view) applyComposerDockFlight(outer ui.Element, pc paneComposer, centeredFn, reactiveCentered func() bool, skip bool) {
	if skip {
		pc.draft.ComposerFlightActive, pc.draft.ComposerFlightPending = false, false
		return
	}
	c := ui.Current()
	// 仅施整数像素纯 Y 平移，避免 ScaleX/ScaleY 对含 editor.View 裁剪子树触发 c.moved=true 多核 CPU ClipMask。
	mkPose := func(y float32) s.Transform { return s.Transform{Y: float32(math.Round(float64(y)))} }
	recordCardRect := func() {
		if !pc.draft.ComposerFlightActive && pc.compEl != nil && pc.compEl.Valid() {
			if prev := pc.compEl.Bounds(); prev.H > 0 {
				pc.draft.ComposerLastCardY, pc.draft.ComposerLastCardH = prev.Y, prev.H
			}
		}
	}
	ui.AfterFrame(recordCardRect)

	computeFlightDelta := func(prevY, prevH float32) float32 {
		paneTop, paneH := kit.MainToolbarHeight, max(float32(200), c.Size().Peek().Height-kit.MainToolbarHeight-kit.CardInset-2)
		if pc.paneEl != nil && pc.paneEl.Valid() {
			if pr := pc.paneEl.Bounds(); pr.H > 0 {
				paneTop, paneH = pr.Y, pr.H
			}
		}
		estH := float32(86)
		if (len(pc.draft.Attachments) > 0 || len(pc.draft.Quotes) > 0) && prevH > estH {
			estH = min(prevH, 168)
		}
		return min(max(prevY-(paneTop+paneH-19-estH), float32(-540)), float32(-44))
	}

	initCentered := ui.Untrack(centeredFn)
	reduced := a.app.ReduceMotion()
	recordCardRect()
	if initCentered != pc.draft.ComposerLastCentered {
		prevY, prevH, pending := pc.draft.ComposerLastCardY, pc.draft.ComposerLastCardH, pc.draft.ComposerFlightPending
		pc.draft.ComposerLastCentered, pc.draft.ComposerFlightPending = initCentered, false
		if !initCentered && pending && !reduced && prevY > 0 {
			pc.draft.ComposerFlightStart, pc.draft.ComposerFlightActive = c.Now(), true
			pc.draft.ComposerFlightDeltaY = computeFlightDelta(prevY, prevH)
		} else {
			pc.draft.ComposerFlightActive = false
		}
	} else if !initCentered {
		pc.draft.ComposerFlightPending = false
	}

	initPose := s.Transform{}
	if pc.draft.ComposerFlightActive && !reduced {
		y0, _, _, done0 := anim.ComposerDockFlightTransform(c.Now().Sub(pc.draft.ComposerFlightStart), pc.draft.ComposerFlightDeltaY)
		if done0 {
			pc.draft.ComposerFlightActive = false
		} else {
			initPose = mkPose(y0)
		}
	} else {
		pc.draft.ComposerFlightActive = false
	}

	poseSig := ui.NewSignal(initPose)
	outer.Style(ui.LivePose(poseSig))
	flightLoop := ui.OnFrame(func(f ui.Frame) bool {
		if !pc.draft.ComposerFlightActive || a.app.ReduceMotion() || theme.Peek().Reduced {
			pc.draft.ComposerFlightActive = false
			poseSig.Set(s.Transform{})
			return false
		}
		y, _, _, done := anim.ComposerDockFlightTransform(f.Now.Sub(pc.draft.ComposerFlightStart), pc.draft.ComposerFlightDeltaY)
		if done {
			pc.draft.ComposerFlightActive = false
			poseSig.Set(s.Transform{})
			return false
		}
		poseSig.Set(mkPose(y))
		return true
	})
	if !pc.draft.ComposerFlightActive {
		flightLoop.Stop()
	}

	if reactiveCentered != nil {
		firstCenteredWatch := true
		ui.Watch(reactiveCentered, func(nowCentered, _ bool) {
			if firstCenteredWatch {
				firstCenteredWatch = false
				return
			}
			if nowCentered == pc.draft.ComposerLastCentered {
				if !nowCentered {
					pc.draft.ComposerFlightPending = false
				}
				return
			}
			prevY, prevH := pc.draft.ComposerLastCardY, pc.draft.ComposerLastCardH
			if pc.compEl != nil && pc.compEl.Valid() {
				if b := pc.compEl.Bounds(); b.H > 0 {
					prevY, prevH = b.Y, b.H
				}
			}
			pending := pc.draft.ComposerFlightPending
			pc.draft.ComposerLastCentered, pc.draft.ComposerFlightPending = nowCentered, false
			if !nowCentered && pending && !a.app.ReduceMotion() && !theme.Peek().Reduced && prevY > 0 {
				pc.draft.ComposerFlightStart, pc.draft.ComposerFlightActive = c.Now(), true
				pc.draft.ComposerFlightDeltaY = computeFlightDelta(prevY, prevH)
				y0, _, _, done0 := anim.ComposerDockFlightTransform(0, pc.draft.ComposerFlightDeltaY)
				if !done0 {
					poseSig.Set(mkPose(y0))
					flightLoop.Start()
					return
				}
			}
			pc.draft.ComposerFlightActive = false
			poseSig.Set(s.Transform{})
			flightLoop.Stop()
		})
	}
	ui.OnCleanup(func() {
		flightLoop.Stop()
		pc.draft.ComposerFlightActive = false
	})
}
