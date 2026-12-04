// settings_overlay_motion.go 管理设置页弹窗的开关状态边沿、焦点两帧落位与子浮层嵌套判定，
// 动效进度与原地微缩放效果统一复用 state/anim 与 internal/ui/tokens/theme 的对话框标准原语。
package dialog

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/ui/tokens/theme"
)

const settingsOverlayEpsilon = kit.DialogOverlayEpsilon

func (a *view) settingsOverlayMotion(c *ui.Context, open, reduced bool) (*theme.DialogMotionTrack, float32, bool) {
	return kit.DialogOverlayMotion(c, "settings-overlay-open", open, reduced)
}

func settingsDialogEffect(track *theme.DialogMotionTrack, progress float32, moving bool) ui.Effect {
	return kit.DialogOverlayEffect(track, progress, moving)
}

// hasSettingsChildOverlay 返回当前是否有叠加在设置弹窗之上的子弹窗或浮层，避免外侧点击/Escape 误关设置。
func (a *view) hasSettingsChildOverlay() bool {
	return a.ModelMenuOpen ||
		(a.SettingsSection == state.SecModels && a.HasSettingsModelsOverlay()) ||
		(a.SettingsSection == state.SecCommands && a.commandsState().HasChildOverlay()) ||
		(a.SettingsSection == state.SecPersonalization && a.personalizationState().HasChildOverlay()) ||
		(a.SettingsSection == state.SecScripts && a.AgentRuntime.ScriptsSettings.HasChildOverlay()) ||
		a.hasExtSettingsChildOverlay() ||
		a.AgentRuntime.HookRunsModal.Open ||
		a.HasSessionDialog() ||
		a.HasProjectDialog() || a.Bus.HasSkinStudioDialog() ||
		a.ArchivedClearConfirm ||
		a.StoragePurgeConfirm != nil ||
		len(a.ArchivedBatchDeleteIDs) > 0 ||
		a.TerminalCloseConfirm != nil ||
		a.TerminalRename != nil ||
		a.FileDeleteConfirm != nil ||
		a.FileConflictConfirm != nil ||
		a.ModelSwitchConfirm != nil ||
		a.FullAccessConfirm ||
		a.RevertConfirm != nil ||
		a.RetryConfirm ||
		a.Lightbox != nil ||
		a.ColorPickerKey != ""
}
