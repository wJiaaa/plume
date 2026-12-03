// settings_overlay_motion.go 管理设置页弹窗的开关状态边沿、焦点两帧落位与子浮层嵌套判定，
// 动效进度与原地微缩放效果统一复用 dialog.go 与 internal/ui/theme 的旧版 Plume 对话框标准原语。
package main

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/theme"
)

const settingsOverlayEpsilon = dialogOverlayEpsilon

// settingsOverlayState 追踪设置浮层的打开边沿与初始焦点落位，避免散落字段堆入 app。
// focusStage 采用两帧延迟（1=等待 coreOverlay 记录打开前焦点，2=把焦点切到当前选中章节），
// 确保 MyGo 的 openOverlay 先保存原焦点，关闭设置时能自动归还给打开前的控件。
type settingsOverlayState struct {
	wasOpen               bool
	focusStage            uint8
	suppressBackdropPress bool
}

func (a *app) settingsOverlayMotion(c *ui.Context, open, reduced bool) (*theme.DialogMotionTrack, float32, bool) {
	return dialogOverlayMotion(c, "settings-overlay-open", open, reduced)
}

func settingsDialogEffect(track *theme.DialogMotionTrack, progress float32, moving bool) ui.Effect {
	return dialogOverlayEffect(track, progress, moving)
}

// hasSettingsChildOverlay 返回当前是否有叠加在设置弹窗之上的子弹窗或浮层，避免外侧点击/Escape 误关设置。
func (a *app) hasSettingsChildOverlay() bool {
	return a.modelMenuOpen ||
		(a.settingsSection == secModels && a.hasSettingsModelsOverlay()) ||
		a.hasSessionDialog() ||
		a.hasProjectDialog() ||
		a.hasSkinStudioDialog() ||
		a.archivedClearConfirm ||
		a.storagePurgeConfirm != nil ||
		len(a.archivedBatchDeleteIDs) > 0 ||
		a.terminalCloseConfirm != nil ||
		a.terminalRename != nil ||
		a.fileDeleteConfirm != nil ||
		a.fileConflictConfirm != nil ||
		a.modelSwitchConfirm != nil ||
		a.fullAccessConfirm ||
		a.revertConfirm != nil ||
		a.retryConfirm ||
		a.lightbox != nil ||
		a.colorPickerKey != ""
}
