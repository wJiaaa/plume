// chat_composer_fit.go 对齐旧 Plume composer/fit.ts，按卡片宽度与实测文案宽度计算底部工具栏分级退让并构建工具栏。
package composer

import (
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/modelmenu"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/nativeui"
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
	// 左侧组：附件按钮 + 截图快捷（Level 2 收起）+ 模型非文字部分与推理强度（或连接引导按钮）。
	leftW := ComposerBarButtonSize
	addLeft := func(w float32) {
		if w <= 0 {
			return
		}
		leftW += composerBarGap + w
	}
	if m.ShowScreenshot && level < ComposerFitNoMeter {
		addLeft(ComposerBarButtonSize)
	}
	addLeft(m.ExternalLeftW)
	if m.HasModel {
		chromeW := m.ModelChromeW
		thinkW := m.ThinkingW
		if level >= ComposerFitNoThinkLabel {
			if m.ModelCompactChromeW > 0 {
				chromeW = m.ModelCompactChromeW
			}
			if m.ThinkingIconW > 0 {
				thinkW = m.ThinkingIconW
			} else {
				thinkW = ComposerBarButtonSize
			}
		}
		addLeft(chromeW)
		addLeft(thinkW)
	} else {
		addLeft(m.ConnectMagpieW)
	}

	// 右侧组：权限签（Level 1 起仅图标）+ 上下文圆环（Level 2 收起）+ 正圆发送按钮。
	var rightW float32
	addRight := func(w float32) {
		if w <= 0 {
			return
		}
		if rightW > 0 {
			rightW += composerBarGap
		}
		rightW += w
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
	if cardW <= 0 {
		return ComposerFitAll
	}
	m := locales.In(c.Locale())
	permLabel := chattools.PermissionModeLabelFor(m, a.Prefs.ResolvedPermissionMode())
	if a.host.EffectivePermissionLabelFor != nil {
		permLabel = a.host.EffectivePermissionLabelFor(m, pc.cwd)
	}
	permTextW, _ := c.MeasureText(0, ui.Span{Text: permLabel, Size: theme.FontControl})
	isChild := pc.cp.Mode == pane.ModeChild

	metrics := ComposerFitMetrics{
		// 内卡片左右各 1px 边框 + 工具栏 Padding(2, 12, 10, 12) 左右共 24px。
		InnerW:              cardW - 2 - 24,
		PermFullW:           48 + permTextW, // padX(14) + icon(14) + 2*gap(8) + chevron(12)
		PermIconW:           ComposerBarButtonSize,
		ShowScreenshot:      a.showScreenshotInComposer(isChild),
		ExternalLeftW:       extLeftW,
		HasMeter:            hasCtx,
		HasModel:            hasModel,
		ModelChromeW:        ComposerModelChromeWidth,
		ModelCompactChromeW: ComposerModelCompactChromeWidth,
		ThinkingIconW:       ComposerBarButtonSize,
	}
	if hasModel {
		model, modelLabel := modelmenu.ComposerModelTriggerLabelFor(a.App, a.host.ModelMenu, pc.cp)
		metrics.ModelNameW, _ = c.MeasureText(0, ui.Span{Text: modelLabel, Size: theme.FontControl})
		options := kit.ThinkingOptionsForModel(model.SupportsThinking, model.ThinkingOptions)
		opt := options[kit.ThinkingOptionIndex(modelmenu.ThinkingEffortForPane(a.App, a.host.ModelMenu, pc.cp), options)]
		thinkTextW, _ := c.MeasureText(0, ui.Span{Text: opt.Label(m), Size: theme.FontControl})
		metrics.ThinkingW = 44 + thinkTextW // padX(12) + icon(14) + 2*gap(6) + chevron(12)
	} else {
		connTextW, _ := c.MeasureText(0, ui.Span{Text: m.ChatConnectMagpie(), Size: theme.FontControl})
		metrics.ConnectMagpieW = 34 + connTextW // padX(16) + icon(13) + gap(5)
	}
	return ComposerFitSettle(metrics)
}

// buildComposerToolbarFor 为目标 ChatPane 渲染输入框底部工具栏：
// 左侧排附件、截图、模型与推理强度（窄栏时由模型名截断让位）；右侧排权限策略、计划模式、上下文圆环与正圆主发送按钮。
func (a *view) buildComposerToolbarFor(c *ui.Context, p theme.Palette, pc paneComposer, cardW float32, hasModel, running, canSend bool, submit func()) {
	m := locales.In(c.Locale())
	isChild := pc.cp.Mode == pane.ModeChild
	ctxInfo, hasCtx := a.contextUsageForPane(pc)
	bar := ui.Row(pc.key(c, "composer-bar")).FillWidth().Padding(2, 12, 10, 12).
		AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(composerBarGap)
	extItemsW := ui.Local(bar, pc.scoped("composer-ext-items-w"), func() float32 { return 0 })
	fitLevel := a.measureComposerFitLevelFor(c, pc, cardW, hasCtx, hasModel, *extItemsW)
	permIconOnly := fitLevel >= ComposerFitNoPermLabel
	showMeter := fitLevel < ComposerFitNoMeter
	thinkIconOnly := fitLevel >= ComposerFitNoThinkLabel
	if !showMeter && a.Overlays.ContextMenuOpen && (a.Overlays.AnchorPaneID == "" || a.Overlays.AnchorPaneID == pc.cp.ID) {
		a.Overlays.ContextMenuOpen = false
	}

	reduced := a.ReduceMotion(c)
	microSpring := ui.Animation{Spring: ui.SpringOptions{Duration: 170 * time.Millisecond, Bounce: 0.22}}

	bar.Children(func() {
		steer, disabled := pc.cp.Child.SteerMode, pc.cp.Child.ComposerDisabled
		// 左侧工具栏：附件 +（非 Steer 时）截图/扩展项/模型与推理强度（或只读模型徽章），窄栏由模型名截断让位。
		ui.Row(pc.key(c, "composer-bar-left")).Shrink(1).MinWidth(0).Clip().AlignItems(ui.Center).Gap(composerBarGap).Children(func() {
			attBtn := ui.ButtonBase(pc.key(c, "composer-attach")).Size(28, 28).Shrink(0).Radius(14).Center().
				Label(m.AppAttachDialogTitle()).Tooltip(m.ChatAttachTooltip())
			attFg := p.Icon
			attTargetScale := float32(1)
			if disabled {
				attBtn.Disabled(true).Opacity(0.45)
			} else {
				attBtn.Cursor(ui.CursorPointer)
				p.Hover(attBtn)
				if attBtn.Pressed() {
					attBtn.Background(p.Elevated)
					attFg = p.Ink
					attTargetScale = theme.PressScaleDown
				} else if attBtn.Hovered() {
					attBtn.Background(p.CardHover)
					attFg = p.Ink
					attTargetScale = 1.04
				}
				attBtn.OnClick(func() { a.openAttachmentsDialogFor(pc) })
			}
			if s := anim.AnimateToOrJump(attBtn, "attach-scale", attTargetScale, microSpring, reduced); s != 1 {
				attBtn.TransformOrigin(0.5, 0.5).Scale(s, s)
			}
			attBtn.Children(func() {
				kit.AnimatedIcon(c, pc.scoped("composer-attach-plus"), icons.Plus, 15, attFg, !disabled && attBtn.Hovered(), reduced)
			})

			if !steer {
				if showMeter && a.showScreenshotInComposer(isChild) {
					a.buildComposerScreenshotButtonFor(c, pc, p, m)
				}
				*extItemsW = a.buildExternalComposerItemsFor(c, p, pc)
			}
			if hasModel && pc.cp.Child.ReadOnlyModelBadge {
				if pc.sid != "" {
					modelmenu.BuildReadOnlyModelBadgeFor(a.App, a.host.ModelMenu, c, p, pc.cp, pc.cp.Child.ModelBadgeTip)
				}
			} else if hasModel && !steer {
				modelmenu.BuildModelTriggerFor(a.App, a.host.ModelMenu, c, p, thinkIconOnly, pc.cp)
				chatrun.BuildThinkingTriggerFor(a.App, a.host.Running, c, p, thinkIconOnly, pc.cp)
			} else if !steer {
				a.buildConnectMagpieButtonFor(c, pc, p)
			}
		})

		// 右侧工具栏：固定不收缩，权限签、上下文圆环与正圆主操作按钮稳妥贴齐卡片右内边距。
		ui.Row(pc.key(c, "composer-bar-right")).Shrink(0).AlignItems(ui.Center).Gap(composerBarGap).Children(func() {
			if !steer {
				chattools.BuildPermissionTriggerFor(a.App, a.host.Tools, c, p, permIconOnly, pc.cp)
			}
			if hasCtx && (showMeter || (steer && pc.sid != "")) {
				a.buildContextRingTriggerFor(c, pc, ctxInfo, p)
			}

			// 发送与停止共用右侧正圆形主操作按钮（SteerMode 下始终维持发送键，停止按钮在面板顶栏）。
			action := ui.ButtonBase(pc.key(c, "send-stop")).Size(ComposerSendButtonSize, ComposerSendButtonSize).
				Shrink(0).Radius(ComposerSendButtonSize / 2).Center()
			p.Hover(action)
			icon, iconSize, iconColor := icons.Send, float32(15), p.Float
			sendTargetScale := float32(1)
			switch {
			case running && !steer:
				bg := p.Ink
				if action.Pressed() {
					bg = p.Ink.Alpha(0.76)
					sendTargetScale = 0.92
				} else if action.Hovered() {
					bg = p.Ink.Alpha(0.86)
					sendTargetScale = 1.06
				}
				action.Background(bg).Cursor(ui.CursorPointer).Label(m.CommonStop()).Tooltip(m.CommonStop())
				icon, iconSize, iconColor = icons.Stop, 12, p.Float
				action.OnClick(func() {
					if pc.sid != "" && a.host.StopSession != nil {
						a.host.StopSession(pc.sid)
					} else if a.host.StopCurrent != nil {
						a.host.StopCurrent()
					}
				})
			case canSend && !disabled:
				bg := p.Ink
				if action.Pressed() {
					bg = p.Ink.Alpha(0.76)
					sendTargetScale = 0.92
				} else if action.Hovered() {
					bg = p.Ink.Alpha(0.86)
					sendTargetScale = 1.06
				}
				action.Background(bg).Cursor(ui.CursorPointer).Label(m.CommonSend()).Tooltip(m.CommonSend())
				action.OnClick(submit)
			default:
				action.Background(p.Ink.Alpha(0.14)).Disabled(true).Label(m.CommonSend()).Tooltip(m.CommonSend())
				iconColor = p.Icon.Alpha(0.62)
			}
			if s := anim.AnimateToOrJump(action, "send-scale", sendTargetScale, microSpring, reduced); s != 1 {
				action.TransformOrigin(0.5, 0.5).Scale(s, s)
			}
			action.Children(func() {
				kit.AnimatedIcon(c, pc.scoped("send-stop-ico"), icon, iconSize, iconColor, ((running && !steer) || (canSend && !disabled)) && action.Hovered(), reduced)
			})
		})
	})
}

// applyComposerDockFlight 通过真实 FLIP 几何记录追踪用户在欢迎页发送首条消息后的过渡，
// 以迅捷灵动的非线性物理弹簧曲线与极克制弹性张力将居中输入框连续飞落到底部停靠位（切换已有历史会话不误触发），并尊重 ReduceMotion。
func (a *view) applyComposerDockFlight(c *ui.Context, outer ui.Element, pc paneComposer, centered, skip bool) {
	if skip {
		pc.draft.ComposerFlightActive = false
		pc.draft.ComposerFlightPending = false
		return
	}
	reduced := a.ReduceMotion(c)
	if !pc.draft.ComposerFlightActive {
		if prev := pc.compHandle.Bounds(c); prev.H > 0 {
			pc.draft.ComposerLastCardY = prev.Y
			pc.draft.ComposerLastCardH = prev.H
		}
	}

	if centered != pc.draft.ComposerLastCentered {
		prevY := pc.draft.ComposerLastCardY
		pending := pc.draft.ComposerFlightPending
		pc.draft.ComposerLastCentered = centered
		pc.draft.ComposerFlightPending = false
		if !centered && pending && !reduced && prevY > 0 {
			paneRect := pc.paneHandle.Bounds(c)
			paneTop, paneH := paneRect.Y, paneRect.H
			if paneH <= 0 {
				_, winH := c.Size()
				paneTop = kit.MainToolbarHeight
				paneH = max(float32(200), winH-kit.MainToolbarHeight-kit.CardInset-2)
			}
			// 欢迎页居中 → 对话底部停靠：预测落底单层卡片 Y，确保第 0 帧即精准起飞无跳闪。
			estH := float32(86)
			if len(pc.draft.Attachments) > 0 || len(pc.draft.Quotes) > 0 {
				if pc.draft.ComposerLastCardH > estH {
					estH = min(pc.draft.ComposerLastCardH, 168)
				}
			}
			toY := paneTop + paneH - 19 - estH
			deltaY := prevY - toY
			if deltaY > -24 {
				deltaY = -44
			}
			if deltaY < -540 {
				deltaY = -540
			}
			pc.draft.ComposerFlightStart = c.Now()
			pc.draft.ComposerFlightDeltaY = deltaY
			pc.draft.ComposerFlightActive = true
		} else {
			pc.draft.ComposerFlightActive = false
		}
	} else if !centered {
		pc.draft.ComposerFlightPending = false
	}

	if !pc.draft.ComposerFlightActive {
		return
	}
	if reduced {
		pc.draft.ComposerFlightActive = false
		return
	}
	y, sx, sy, done := anim.ComposerDockFlightTransform(c.Now().Sub(pc.draft.ComposerFlightStart), pc.draft.ComposerFlightDeltaY)
	if done {
		pc.draft.ComposerFlightActive = false
		return
	}
	outer.TransformOrigin(0.5, 0.5).Scale(sx, sy).Translate(0, y)
	c.AnimationFrame()
}

// activeFollowupSuggestionFor 提取当前顶层会话末条已完成且非工具调用助手回复的 :followup[…] 幽灵建议；
// 子会话、插件停用、生成中或输入框已有草稿/附件/引文时返回空串。
func (a *view) activeFollowupSuggestionFor(view *state.SessionView, pc *paneComposer, running bool) string {
	if pc == nil || view == nil || running || pc.cp == nil || pc.cp.IsChild() || !a.IsNativeUIPluginEnabled() {
		return ""
	}
	if pc.draft.Input != "" || len(pc.draft.Attachments) > 0 || len(pc.draft.Quotes) > 0 {
		return ""
	}
	if pc.sid != "" {
		if sum, ok := a.FindSession(pc.sid); ok && (sum.IsSubsession() || sum.IsChild()) {
			return ""
		}
	}
	if len(view.Messages) == 0 {
		return ""
	}
	last := view.Messages[len(view.Messages)-1]
	if last == nil || last.Mine || !last.Done || last.Stopped || last.Failed != "" || len(last.ToolCalls) > 0 {
		return ""
	}
	_, sug, ok := nativeui.ExtractFollowup(last.Text)
	if !ok {
		return ""
	}
	return sug
}
