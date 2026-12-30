// model_menu_effort.go 将主会话窗格的模型推理强度状态桥接至共享 overlay 内联信号柱与底栏 25×3 点阵滑杆组件。
package modelmenu

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

func (a *view) thinkingModelAndOptionsForPane(cp *pane.ChatPane) (pane.ComposerModel, []kit.ThinkingOption, int) {
	model, ok := a.modelForPane(cp)
	if !ok {
		model = a.app.CurrentComposerModel(a.app.ModelIdx())
	}
	options := kit.ThinkingOptionsForModel(model.SupportsThinking, model.ThinkingOptions)
	idx := kit.ThinkingOptionIndex(a.thinkingEffortForPane(cp), options)
	return model, options, idx
}

func (a *view) paneHasAdjustableThinking(cp *pane.ChatPane) bool {
	if len(a.app.Models()) == 0 {
		return false
	}
	model, ok := a.modelForPane(cp)
	if !ok {
		model = a.app.CurrentComposerModel(a.app.ModelIdx())
	}
	return kit.ModelHasAdjustableThinking(model.SupportsThinking, model.ThinkingOptions)
}

func effortInlineBarLitCount(idx, total int, val llm.ThinkingEffort) int {
	return overlay.EffortInlineBarLitCount(idx, total, val == llm.ThinkingOff)
}

func buildInlineEffortBars(pal ui.Reader[theme.Palette], litCountFn func() int, isMaxFn func() bool) {
	overlay.InlineEffortBars(pal, litCountFn, isMaxFn)
}

func (a *view) stepThinkingEffortForPane(ps *state.PaneScope, cp *pane.ChatPane, delta int) bool {
	if delta == 0 || !a.paneHasAdjustableThinking(cp) {
		return false
	}
	_, options, curIdx := a.thinkingModelAndOptionsForPane(cp)
	if len(options) <= 1 {
		return false
	}
	nextIdx := min(max(0, curIdx+delta), len(options)-1)
	if nextIdx == curIdx {
		return false
	}
	if ps != nil {
		ps.ThinkingSliderVal = float64(nextIdx)
	}
	a.chooseThinkingEffortForPane(cp, options[nextIdx].Value)
	return true
}

func (a *view) isPaneSessionRunning(cp *pane.ChatPane) bool {
	sv := a.app.ViewForPane(cp)
	return sv != nil && sv.Cancel != nil
}

func (a *view) paneSessionRunning(cp *pane.ChatPane) bool {
	_ = a.app.WatchStageNav()
	_ = a.app.WatchViewsRev()
	sid := a.paneSessionID(cp)
	sv := a.app.ViewForPane(cp)
	_ = a.app.ViewSignal(sid, sv).WatchRunning()
	return sv != nil && sv.Cancel != nil
}

// buildModelMenuEffortFooter 在主会话模型弹层底部挂载共享推理强度点阵滑杆；不支持多档调节时自动折叠零占位。
func (a *view) buildModelMenuEffortFooter(
	ps *state.PaneScope,
	targetPane *pane.ChatPane,
	_ ui.Reader[theme.Palette],
	readRed func() bool,
	readMsgs func() locales.Messages,
) {
	modelKeyMemo := ui.NewMemo(func() string {
		if targetPane != nil {
			_ = targetPane.EnsureComposer().ComposerSignals().WatchDraftRev()
		}
		_ = a.app.ModelCatalogRev()
		_ = a.app.WatchStageNav()
		_ = a.app.Workspace.WatchWorkspaceRev()
		_ = a.app.SidebarSignals().WatchSessions()
		_ = a.app.ViewSignal(a.paneSessionID(targetPane), a.app.ViewForPane(targetPane)).WatchMeta()
		if !a.paneHasAdjustableThinking(targetPane) {
			return ""
		}
		model, options, _ := a.thinkingModelAndOptionsForPane(targetPane)
		return fmt.Sprintf("%s:%d", model.Id, len(options))
	})

	ui.DynamicOn(modelKeyMemo.Get, func(modelKey string) {
		if modelKey == "" {
			return
		}
		// 外层 modelKeyMemo 已追踪模型与思考选项变更，此处构建体读取显式 Untrack。
		options := ui.Untrack(func() []kit.ThinkingOption {
			_, opts, _ := a.thinkingModelAndOptionsForPane(targetPane)
			return opts
		})
		if len(options) <= 1 {
			return
		}
		maxIdx := len(options) - 1
		stops := make([]overlay.EffortStop, len(options))
		for i, item := range options {
			opt := item
			stops[i] = overlay.EffortStop{
				ID:    string(opt.Value),
				Label: func() string { return opt.Label(readMsgs()) },
				IsOff: opt.Value == llm.ThinkingOff,
			}
		}

		startSessID := a.paneSessionID(targetPane)
		overlay.BuildEffortFooter(overlay.EffortFooterSpec{
			Key:         "model-menu-effort",
			Title:       locales.EffortTitle,
			SliderLabel: func() string { return readMsgs().EffortSliderLabel() },
			ShowHint:    func() bool { return a.paneSessionRunning(targetPane) },
			Hint:        locales.EffortNextTurnHint,
			Stops:       stops,
			CurrentIndex: func() int {
				if targetPane != nil {
					_ = targetPane.EnsureComposer().ComposerSignals().WatchDraftRev()
				}
				_ = a.app.ModelCatalogRev()
				_ = a.app.WatchStageNav()
				_ = a.app.Workspace.WatchWorkspaceRev()
				_ = a.app.SidebarSignals().WatchSessions()
				_ = a.app.ViewSignal(a.paneSessionID(targetPane), a.app.ViewForPane(targetPane)).WatchMeta()
				startSessID = a.paneSessionID(targetPane)
				_, opts, idx := a.thinkingModelAndOptionsForPane(targetPane)
				if len(opts) == 0 {
					return 0
				}
				return min(max(0, idx), maxIdx)
			},
			Reduced: readRed,
			OnSelect: func(nextIdx int, _ string) {
				nextIdx = min(max(0, nextIdx), maxIdx)
				if ps != nil {
					ps.ThinkingSliderVal = float64(nextIdx)
				}
				// 因为跨会话切换可能发生在拖拽途中，所以校验会话身份后再落盘避免串写新会话。
				if a.paneSessionID(targetPane) != startSessID {
					return
				}
				nextEffort := options[nextIdx].Value
				if a.thinkingEffortForPane(targetPane) != nextEffort {
					a.chooseThinkingEffortForPane(targetPane, nextEffort)
				}
			},
		})
	})
}
