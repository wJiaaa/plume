// model_menu_speed.go 将主会话窗格的模型响应速度档位状态桥接至共享 overlay 底部独立速度行组件。
package modelmenu

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit/pane"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/overlay"
)

func (a *view) paneSupportsFastMode(cp *pane.ChatPane) bool {
	if len(a.app.Models()) == 0 {
		return false
	}
	model, ok := a.modelForPane(cp)
	if !ok {
		model = a.app.CurrentComposerModel(a.app.ModelIdx())
	}
	return model.SupportsFastMode
}

func (a *view) paneFastModeActive(cp *pane.ChatPane) bool {
	if !a.paneSupportsFastMode(cp) {
		return false
	}
	return llm.IsFastServiceTier(a.serviceTierForPane(cp))
}

// buildModelMenuSpeedFooter 在主会话模型弹层底部挂载独立「速度（标准 / 快速）」紧凑行；
// 仅当当前生效模型支持快速模式时渲染，不支持时零占位折叠。
func (a *view) buildModelMenuSpeedFooter(
	targetPane *pane.ChatPane,
	readMsgs func() locales.Messages,
) {
	supportsMemo := ui.NewMemo(func() bool {
		if targetPane != nil {
			_ = targetPane.EnsureComposer().ComposerSignals().WatchDraftRev()
		}
		_ = a.app.ModelCatalogRev()
		_ = a.app.WatchStageNav()
		_ = a.app.Workspace.WatchWorkspaceRev()
		_ = a.app.SidebarSignals().WatchSessions()
		_ = a.app.ViewSignal(a.paneSessionID(targetPane), a.app.ViewForPane(targetPane)).WatchMeta()
		return a.paneSupportsFastMode(targetPane)
	})

	ui.Show(supportsMemo.Get, func() {
		startSessID := a.paneSessionID(targetPane)
		overlay.BuildSpeedFooter(overlay.SpeedFooterSpec{
			Key:           "model-menu-speed",
			Title:         func() string { return readMsgs().SpeedTitle() },
			StandardLabel: func() string { return readMsgs().SpeedStandard() },
			FastLabel:     func() string { return readMsgs().SpeedFast() },
			FastTooltip:   func() string { return readMsgs().SpeedFastTooltip() },
			IsFast: func() bool {
				if targetPane != nil {
					_ = targetPane.EnsureComposer().ComposerSignals().WatchDraftRev()
				}
				_ = a.app.ModelCatalogRev()
				_ = a.app.WatchStageNav()
				_ = a.app.Workspace.WatchWorkspaceRev()
				_ = a.app.SidebarSignals().WatchSessions()
				_ = a.app.ViewSignal(a.paneSessionID(targetPane), a.app.ViewForPane(targetPane)).WatchMeta()
				startSessID = a.paneSessionID(targetPane)
				return llm.IsFastServiceTier(a.serviceTierForPane(targetPane))
			},
			OnChange: func(fast bool) {
				// 校验会话身份避免跨会话切换瞬间串写新会话速度档位。
				if a.paneSessionID(targetPane) != startSessID {
					return
				}
				nextTier := llm.ServiceTierStandard
				if fast {
					nextTier = llm.ServiceTierPriority
				}
				if a.serviceTierForPane(targetPane) != nextTier {
					a.chooseServiceTierForPane(targetPane, nextTier)
				}
			},
		})
	})
}
