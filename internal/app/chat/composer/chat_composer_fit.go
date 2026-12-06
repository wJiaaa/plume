// chat_composer_fit.go 对齐旧 Plume composer/fit.ts，按卡片宽度与实测文案宽度计算底部工具栏分级退让并构建工具栏。
package composer

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/modelmenu"
	"plume/internal/app/state"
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
	// composerFitNoThinkLabel 在极窄三栏（如 760px 最小窗口同时展开侧栏与面板）下进一步收起推理强度文字，
	// 仅保留 28×28 大脑图标并收紧模型按钮内边距，确保发送按钮始终完整留在卡片内且不叠绘。
	ComposerFitNoThinkLabel = 3
	// composerFitMax 最高退让级别。
	composerFitMax = ComposerFitNoThinkLabel

	// composerMinModelNameWidth 模型名仍一眼可辨的最小宽度（对齐旧 Plume fit.ts MIN_NAME_WIDTH = 88）。
	ComposerMinModelNameWidth float32 = 88
	// composerBarButtonSize 工具栏方形图标按钮边长（28px）。
	ComposerBarButtonSize float32 = 28
	// composerBarGap 工具栏控件及左右组间距（4px）。
	composerBarGap float32 = 4
	// composerModelChromeWidth 模型按钮除模型名文字外的固定占位：padL(8)+图标(13)+gap(4)+gap(4)+箭头(14)+padR(6)。
	ComposerModelChromeWidth float32 = 49
	// composerModelCompactChromeWidth 极窄退让态模型按钮除模型名文字外的固定占位：padL(4)+图标(13)+gap(3)+gap(3)+箭头(14)+padR(4)。
	ComposerModelCompactChromeWidth float32 = 41
)

type ComposerFitMetrics struct {
	InnerW, PermFullW, PermIconW, ExternalLeftW float32
	ShowPlanChip, ShowScreenshot                bool
	PlanChipFullW, PlanChipIconW                float32
	HasMeter, HasModel                          bool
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
	// 左侧组：附件按钮 + 截图快捷（Level 2 收起）+ 权限签（Level 1 起仅图标）。
	leftW := ComposerBarButtonSize
	if m.ShowScreenshot && level < ComposerFitNoMeter {
		leftW += composerBarGap + ComposerBarButtonSize
	}
	permW := m.PermFullW
	if level >= ComposerFitNoPermLabel {
		permW = m.PermIconW
	}
	leftW += composerBarGap + permW
	if m.ShowPlanChip {
		planW := m.PlanChipFullW
		if level >= ComposerFitNoPermLabel {
			planW = m.PlanChipIconW
		}
		if planW <= 0 {
			planW = ComposerBarButtonSize
		}
		leftW += composerBarGap + planW
	}
	if m.ExternalLeftW > 0 {
		leftW += composerBarGap + m.ExternalLeftW
	}

	// 右侧组：上下文圆环（Level 2 收起）+ 模型非文字部分/连接按钮 + 推理强度 + 发送按钮。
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
	if m.HasMeter && level < ComposerFitNoMeter {
		addRight(ComposerBarButtonSize)
	}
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
		addRight(chromeW)
		addRight(thinkW)
	} else {
		addRight(m.ConnectMagpieW)
	}
	addRight(ComposerBarButtonSize)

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
	permTextW, _ := c.MeasureText(0, ui.Span{Text: permLabel, Size: 14})
	isChild := pc.cp.Mode == pane.ModeChild
	showPlan := !isChild && a.isTopLevelSessionForPlan(pc.sid)
	var planTextW float32
	if showPlan {
		planTextW, _ = c.MeasureText(0, ui.Span{Text: m.PlanChipLabel(), Size: 13})
	}

	metrics := ComposerFitMetrics{
		// 卡片左右各 1px 边框 + 工具栏 Padding(0, 16, 12, 12) 左右共 28px。
		InnerW:              cardW - 2 - 28,
		PermFullW:           56 + permTextW, // padX(16) + icon(16) + 2*gap(10) + chevron(14)
		PermIconW:           ComposerBarButtonSize,
		ShowPlanChip:        showPlan,
		ShowScreenshot:      a.showScreenshotInComposer(isChild),
		ExternalLeftW:       extLeftW,
		PlanChipFullW:       34 + planTextW,
		PlanChipIconW:       ComposerBarButtonSize,
		HasMeter:            hasCtx,
		HasModel:            hasModel,
		ModelChromeW:        ComposerModelChromeWidth,
		ModelCompactChromeW: ComposerModelCompactChromeWidth,
		ThinkingIconW:       ComposerBarButtonSize,
	}
	if hasModel {
		model, modelLabel := modelmenu.ComposerModelTriggerLabelFor(a.App, a.host.ModelMenu, pc.cp)
		metrics.ModelNameW, _ = c.MeasureText(0, ui.Span{Text: modelLabel, Size: 14})
		options := kit.ThinkingOptionsForModel(model.SupportsThinking, model.ThinkingOptions)
		opt := options[kit.ThinkingOptionIndex(modelmenu.ThinkingEffortForPane(a.App, a.host.ModelMenu, pc.cp), options)]
		thinkTextW, _ := c.MeasureText(0, ui.Span{Text: opt.Label(m), Size: 14})
		metrics.ThinkingW = 50 + thinkTextW // padX(12) + icon(16) + 2*gap(8) + chevron(14)
	} else {
		connTextW, _ := c.MeasureText(0, ui.Span{Text: m.ChatConnectMagpie(), Size: 13})
		metrics.ConnectMagpieW = 34 + connTextW // padX(16) + icon(13) + gap(5)
	}
	return ComposerFitSettle(metrics)
}

// buildComposerToolbarFor 为目标 ChatPane 渲染输入框底部工具栏：左右分组防溢出，按 fitLevel 逐级退让，子窗格隐藏 Plan 按钮。
func (a *view) buildComposerToolbarFor(c *ui.Context, p theme.Palette, pc paneComposer, cardW float32, hasModel, running, canSend bool, submit func()) {
	m := locales.In(c.Locale())
	isChild := pc.cp.Mode == pane.ModeChild
	ctxInfo, hasCtx := a.contextUsageForPane(pc)
	bar := ui.Row(pc.key(c, "composer-bar")).FillWidth().Padding(0, 16, 12, 12).
		AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(composerBarGap)
	extItemsW := ui.Local(bar, pc.scoped("composer-ext-items-w"), func() float32 { return 0 })
	fitLevel := a.measureComposerFitLevelFor(c, pc, cardW, hasCtx, hasModel, *extItemsW)
	permIconOnly := fitLevel >= ComposerFitNoPermLabel
	showMeter := fitLevel < ComposerFitNoMeter
	thinkIconOnly := fitLevel >= ComposerFitNoThinkLabel
	if !showMeter && a.Overlays.ContextMenuOpen && (a.Overlays.AnchorPaneID == "" || a.Overlays.AnchorPaneID == pc.cp.ID) {
		a.Overlays.ContextMenuOpen = false
	}

	bar.Children(func() {
		steer, disabled := pc.cp.Child.SteerMode, pc.cp.Child.ComposerDisabled
		// 左侧工具栏：固定不收缩（对齐 ComposerShell.tsx left shrink-0）；SteerMode 仅留附件按钮。
		ui.Row(pc.key(c, "composer-bar-left")).Shrink(0).AlignItems(ui.Center).Gap(composerBarGap).Children(func() {
			attBtn := ui.ButtonBase(pc.key(c, "composer-attach")).Size(28, 28).Radius(p.RBtn).Center().
				Label(m.AppAttachDialogTitle()).Tooltip(m.ChatAttachTooltip())
			if disabled {
				attBtn.Disabled(true).Opacity(0.45)
			} else {
				attBtn.Cursor(ui.CursorPointer)
				p.Hover(attBtn)
				if attBtn.Hovered() {
					attBtn.Background(p.CardHover)
				}
				attBtn.OnClick(func() { a.openAttachmentsDialogFor(pc) })
			}
			attBtn.Children(func() { ui.Icon(c, icons.Plus).Size(16, 16).TextColor(p.Ink) })
			if !steer {
				if showMeter && a.showScreenshotInComposer(isChild) {
					a.buildComposerScreenshotButtonFor(c, pc, p, m)
				}
				chattools.BuildPermissionTriggerFor(a.App, a.host.Tools, c, p, permIconOnly, pc.cp)
				if !isChild && a.isTopLevelSessionForPlan(pc.sid) {
					a.buildPlanModeChipFor(c, p, pc, permIconOnly, m)
				}
				*extItemsW = a.buildExternalComposerItemsFor(c, p, pc)
			}
		})

		// 右侧工具栏：允许模型选择器向内让位，发送按钮始终保持完整且贴齐卡片右内边距。
		ui.Row(pc.key(c, "composer-bar-right")).Shrink(1).MinWidth(0).Clip().AlignItems(ui.Center).Gap(composerBarGap).Children(func() {
			if hasCtx && (showMeter || (steer && pc.sid != "")) {
				a.buildContextRingTriggerFor(c, pc, ctxInfo, p)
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

			// 发送与停止始终是同一枚 28×28 按钮；SteerMode 下始终维持发送键（停止按钮在面板顶栏）。
			action := ui.ButtonBase(pc.key(c, "send-stop")).Size(28, 28).Shrink(0).Radius(p.RBtn).Center()
			icon, iconSize, iconColor := icons.Send, float32(15), p.Shell
			switch {
			case running && !steer:
				bg := p.Elevated
				if action.Hovered() {
					bg = p.CardHover
				}
				action.Background(bg).Cursor(ui.CursorPointer).Label(m.CommonStop()).Tooltip(m.CommonStop())
				icon, iconSize, iconColor = icons.Stop, 18, p.Ink
				action.OnClick(func() {
					if pc.sid != "" && a.host.StopSession != nil {
						a.host.StopSession(pc.sid)
					} else if a.host.StopCurrent != nil {
						a.host.StopCurrent()
					}
				})
			case canSend && !disabled:
				bg := p.Ink
				if action.Hovered() {
					bg = p.Ink.Alpha(0.80)
				}
				action.Background(bg).Cursor(ui.CursorPointer).Label(m.CommonSend()).Tooltip(m.CommonSend())
				action.OnClick(submit)
			default:
				action.Background(p.Ink.Alpha(0.45)).Disabled(true).Label(m.CommonSend()).Tooltip(m.CommonSend())
			}
			action.Children(func() { ui.Icon(c, icon).Size(iconSize, iconSize).TextColor(iconColor) })
		})
	})
}

func (a *view) isTopLevelSessionForPlan(sid string) bool {
	if sid == "" {
		return true
	}
	if sum, ok := a.FindSession(sid); ok && sum.IsSubsession() {
		return false
	}
	return true
}

func (a *view) buildPlanModeChipFor(c *ui.Context, p theme.Palette, pc paneComposer, iconOnly bool, m locales.Messages) {
	a.AgentRuntime.Workflow.EnsureInit()
	active := a.AgentRuntime.Workflow.PlanDraftMode
	if pc.sid != "" {
		active = a.AgentRuntime.Workflow.PlanModeBySess[pc.sid]
	}
	tip := m.PlanChipTooltipOff()
	if active {
		tip = m.PlanChipTooltipOn()
	}
	btn := ui.ButtonBase(pc.key(c, "composer-plan-chip")).Height(28).Radius(p.RBtn).Center().
		Cursor(ui.CursorPointer).Label(m.PlanChipLabel()).Tooltip(tip)
	if iconOnly {
		btn.Width(28)
	} else {
		btn.Padding(0, 8)
	}
	bg := ui.Transparent
	fg := p.InkMuted
	if active {
		bg = p.AccentDim
		fg = p.Accent
		btn.Border(1, p.Accent.Alpha(0.45))
	} else if btn.Hovered() {
		bg = p.CardHover
		fg = p.Ink
	}
	p.Hover(btn.Background(bg)).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
			ui.Icon(c, icons.FileText).Size(13.5, 13.5).TextColor(fg).Shrink(0)
			if !iconOnly {
				ui.Text(c, m.PlanChipLabel()).FontSize(13).FontWeight(500).TextColor(fg).SingleLine()
			}
		})
	})
	btn.OnClick(func() {
		if a.host.TogglePlanModeFor != nil {
			a.host.TogglePlanModeFor(c, pc.sid)
		} else if a.host.TogglePlanMode != nil {
			a.host.TogglePlanMode(c)
		}
	})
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

// HasPluginDollarCommand 检查是否存在由外部插件注册的 `$name` 命令（用于提交时免模型放行）。
func HasPluginDollarCommand(a *state.App, name string) bool {
	if a == nil || a.RT == nil || a.RT.Plugins == nil || strings.TrimSpace(name) == "" {
		return false
	}
	for _, cc := range a.RT.Plugins.CommandContributors() {
		if dc, ok := cc.(dollarCommandContributor); ok {
			for _, e := range dc.DollarCommands(locales.Messages{}) {
				if strings.EqualFold(e.Name, name) {
					return true
				}
			}
		}
	}
	return false
}

// ExecutePluginDollarCommand 查找并分发执行由外部插件注册的 `$name` 命令。
func ExecutePluginDollarCommand(a *state.App, sessionID, name, args string) bool {
	if a == nil || a.RT == nil || a.RT.Plugins == nil {
		return false
	}
	for _, cc := range a.RT.Plugins.CommandContributors() {
		if dc, ok := cc.(dollarCommandContributor); ok && dc.ExecuteDollarCommand(sessionID, name, args) {
			return true
		}
	}
	return false
}
