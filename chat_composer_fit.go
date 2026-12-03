// chat_composer_fit.go 对齐旧 Plume composer/fit.ts，按卡片宽度与实测文案宽度计算底部工具栏分级退让并构建工具栏。
package main

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
)

const (
	// composerFitAll 全量显示工具栏全部控件。
	composerFitAll = 0
	// composerFitNoPermLabel 权限签收起文字与下拉箭头，仅保留图标与完整悬停提示。
	composerFitNoPermLabel = 1
	// composerFitNoMeter 在 Level 1 基础上进一步收起上下文圆环与换肤工坊快捷图标。
	composerFitNoMeter = 2
	// composerFitNoThinkLabel 在极窄三栏（如 760px 最小窗口同时展开侧栏与面板）下进一步收起推理强度文字，
	// 仅保留 28×28 大脑图标并收紧模型按钮内边距，确保发送按钮始终完整留在卡片内且不叠绘。
	composerFitNoThinkLabel = 3
	// composerFitMax 最高退让级别。
	composerFitMax = composerFitNoThinkLabel

	// composerMinModelNameWidth 模型名仍一眼可辨的最小宽度（对齐旧 Plume fit.ts MIN_NAME_WIDTH = 88）。
	composerMinModelNameWidth float32 = 88
	// composerBarButtonSize 工具栏方形图标按钮边长（28px）。
	composerBarButtonSize float32 = 28
	// composerBarGap 工具栏控件及左右组间距（4px）。
	composerBarGap float32 = 4
	// composerModelChromeWidth 模型按钮除模型名文字外的固定占位：padL(8)+图标(13)+gap(4)+gap(4)+箭头(14)+padR(6)。
	composerModelChromeWidth float32 = 49
	// composerModelCompactChromeWidth 极窄退让态模型按钮除模型名文字外的固定占位：padL(4)+图标(13)+gap(3)+gap(3)+箭头(14)+padR(4)。
	composerModelCompactChromeWidth float32 = 41
)

type composerFitMetrics struct {
	innerW              float32
	permFullW           float32
	permIconW           float32
	hasMeter            bool
	hasModel            bool
	modelNameW          float32
	modelChromeW        float32
	modelCompactChromeW float32
	thinkingW           float32
	thinkingIconW       float32
	connectMagpieW      float32
}

// composerFitSettle 从全量展示开始逐级试探，停在第一个不再紧迫或不再溢出的级别（纯函数，对齐 fit.ts settle）。
func composerFitSettle(m composerFitMetrics) int {
	if m.innerW <= 0 {
		return composerFitAll
	}
	for level := composerFitAll; level < composerFitMax; level++ {
		if !composerFitTightAt(m, level) {
			return level
		}
	}
	return composerFitMax
}

func composerFitTightAt(m composerFitMetrics, level int) bool {
	avail := m.innerW - composerFitFixedWidthAt(m, level)
	if avail < 0 {
		return true
	}
	if !m.hasModel {
		return false
	}
	// 与 Electron fit.ts 一致：模型名既被截断（留 1px 小数余量防抖）又窄于 88px 时才触发下一级退让。
	truncated := m.modelNameW > avail+1
	return truncated && avail < composerMinModelNameWidth
}

func composerFitFixedWidthAt(m composerFitMetrics, level int) float32 {
	// 左侧组：附件按钮 + 换肤工坊（Level 2 收起）+ 权限签（Level 1 起仅图标）。
	leftW := composerBarButtonSize
	if level < composerFitNoMeter {
		leftW += composerBarGap + composerBarButtonSize
	}
	permW := m.permFullW
	if level >= composerFitNoPermLabel {
		permW = m.permIconW
	}
	leftW += composerBarGap + permW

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
	if m.hasMeter && level < composerFitNoMeter {
		addRight(composerBarButtonSize)
	}
	if m.hasModel {
		chromeW := m.modelChromeW
		thinkW := m.thinkingW
		if level >= composerFitNoThinkLabel {
			if m.modelCompactChromeW > 0 {
				chromeW = m.modelCompactChromeW
			}
			if m.thinkingIconW > 0 {
				thinkW = m.thinkingIconW
			} else {
				thinkW = composerBarButtonSize
			}
		}
		addRight(chromeW)
		addRight(thinkW)
	} else {
		addRight(m.connectMagpieW)
	}
	addRight(composerBarButtonSize)

	return leftW + composerBarGap + rightW
}

// measureComposerFitLevel 根据当前帧卡片宽度与各按钮文案实测宽度同步计算退让级别。
func (a *app) measureComposerFitLevel(c *ui.Context, cardW float32, hasCtx, hasModel bool) int {
	if cardW <= 0 {
		return composerFitAll
	}
	m := locales.In(c.Locale())
	eff, _, _ := a.effectivePermission()
	permTextW, _ := c.MeasureText(0, ui.Span{Text: permissionModeLabelFor(m, eff), Size: 14})

	metrics := composerFitMetrics{
		// 卡片左右各 1px 边框 + 工具栏 Padding(0, 16, 12, 12) 左右共 28px。
		innerW:              cardW - 2 - 28,
		permFullW:           56 + permTextW, // padX(16) + icon(16) + 2*gap(10) + chevron(14)
		permIconW:           composerBarButtonSize,
		hasMeter:            hasCtx,
		hasModel:            hasModel,
		modelChromeW:        composerModelChromeWidth,
		modelCompactChromeW: composerModelCompactChromeWidth,
		thinkingIconW:       composerBarButtonSize,
	}
	if hasModel {
		model, modelLabel := a.composerModelTriggerLabel()
		metrics.modelNameW, _ = c.MeasureText(0, ui.Span{Text: modelLabel, Size: 14})
		options := thinkingOptionsForModel(model)
		opt := options[thinkingOptionIndex(a.activeThinkingEffort(), options)]
		thinkTextW, _ := c.MeasureText(0, ui.Span{Text: opt.label(m), Size: 14})
		metrics.thinkingW = 50 + thinkTextW // padX(12) + icon(16) + 2*gap(8) + chevron(14)
	} else {
		connTextW, _ := c.MeasureText(0, ui.Span{Text: m.ChatConnectMagpie(), Size: 13})
		metrics.connectMagpieW = 34 + connTextW // padX(16) + icon(13) + gap(5)
	}
	return composerFitSettle(metrics)
}

// buildComposerToolbar 渲染输入框底部工具栏：左右分组防溢出，按 fitLevel 逐级退让。
func (a *app) buildComposerToolbar(c *ui.Context, p palette, cardW float32, hasModel, running, canSend bool, submit func()) {
	m := locales.In(c.Locale())
	ctxInfo, hasCtx := a.currentContextUsage()
	fitLevel := a.measureComposerFitLevel(c, cardW, hasCtx, hasModel)
	permIconOnly := fitLevel >= composerFitNoPermLabel
	showMeterAndStudio := fitLevel < composerFitNoMeter
	thinkIconOnly := fitLevel >= composerFitNoThinkLabel
	if !showMeterAndStudio && a.contextMenuOpen {
		a.contextMenuOpen = false
	}

	ui.Row(c.Key("composer-bar")).FillWidth().Padding(0, 16, 12, 12).
		AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(composerBarGap).Children(func() {
		// 左侧工具栏：固定不收缩（对齐 ComposerShell.tsx left shrink-0）。
		ui.Row(c.Key("composer-bar-left")).Shrink(0).AlignItems(ui.Center).Gap(composerBarGap).Children(func() {
			attBtn := ui.ButtonBase(c.Key("composer-attach")).Size(28, 28).Radius(p.rBtn).Center().
				Cursor(ui.CursorPointer).Label(m.AppAttachDialogTitle()).Tooltip(m.ChatAttachTooltip())
			p.hover(attBtn)
			if attBtn.Hovered() {
				attBtn.Background(p.cardHover)
			}
			attBtn.Children(func() {
				ui.Icon(c, iconPlus).Size(16, 16).TextColor(p.ink)
			})
			attBtn.OnClick(a.addAttachmentsFromDialog)

			if showMeterAndStudio {
				studioBtn := ui.ButtonBase(c.Key("composer-skin-studio")).Size(28, 28).Radius(p.rBtn).Center().
					Cursor(ui.CursorPointer).Label(m.SkinStudioTitle()).Tooltip(m.SkinStudioTitle())
				p.hover(studioBtn)
				if studioBtn.Hovered() {
					studioBtn.Background(p.cardHover)
				}
				studioBtn.Children(func() {
					ui.Icon(c, iconPalette).Size(16, 16).TextColor(p.ink)
				})
				studioBtn.OnClick(func() { a.openSkinStudioPanel(c) })
			}

			a.buildPermissionTrigger(c, p, permIconOnly)
		})

		// 右侧工具栏：允许模型选择器向内让位，发送按钮始终保持完整且贴齐卡片右内边距。
		ui.Row(c.Key("composer-bar-right")).Shrink(1).MinWidth(0).Clip().AlignItems(ui.Center).Gap(composerBarGap).Children(func() {
			if hasCtx && showMeterAndStudio {
				a.buildContextRingTrigger(c, ctxInfo, p)
			}
			if hasModel {
				a.buildModelTrigger(c, p, thinkIconOnly)
				a.buildThinkingTrigger(c, p, thinkIconOnly)
			} else {
				a.buildConnectMagpieButton(c, p)
			}

			// 发送与停止始终是同一枚 28×28 按钮（对齐 ComposerSend，不在旁边另冒药丸按钮）。
			action := ui.ButtonBase(c.Key("send-stop")).Size(28, 28).Shrink(0).Radius(p.rBtn).Center()
			icon, iconSize, iconColor := iconSend, float32(15), p.shell
			switch {
			case running:
				bg := p.elevated
				if action.Hovered() {
					bg = p.cardHover
				}
				action.Background(bg).Cursor(ui.CursorPointer).Label(m.CommonStop()).Tooltip(m.CommonStop())
				icon, iconSize, iconColor = iconStop, 18, p.ink
				action.OnClick(a.stopCurrent)
			case canSend:
				bg := p.ink
				if action.Hovered() {
					bg = p.ink.Alpha(0.80)
				}
				action.Background(bg).Cursor(ui.CursorPointer).Label(m.CommonSend()).Tooltip(m.CommonSend())
				action.OnClick(submit)
			default:
				action.Background(p.ink.Alpha(0.50)).Disabled(true).Label(m.CommonSend()).Tooltip(m.CommonSend())
			}
			action.Children(func() {
				ui.Icon(c, icon).Size(iconSize, iconSize).TextColor(iconColor)
			})
		})
	})
}
