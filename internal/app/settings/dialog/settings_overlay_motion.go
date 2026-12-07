// settings_overlay_motion.go 管理设置页弹窗的开关状态边沿、首次打开前的空闲预热、焦点两帧落位与子浮层嵌套判定，
// 动效进度与原地微缩放效果统一复用 state/anim 与 internal/ui/tokens/theme 的对话框标准原语。
package dialog

import (
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/ui/tokens/theme"
)

const settingsOverlayEpsilon = kit.DialogOverlayEpsilon

// settingsPrewarmDelay 让预热避开启动期的加载帧，又早于用户通常第一次打开设置的时机。
const settingsPrewarmDelay = 3 * time.Second

type settingsPrewarmState struct {
	dueAt time.Time
	done  bool
}

func settingsPrewarm(c *ui.Context) *settingsPrewarmState {
	return ui.Local(c.Root(), "settings-overlay-prewarm", func() settingsPrewarmState { return settingsPrewarmState{} })
}

// settingsPrewarmDue 在关闭态判断这一帧是否该不可见地预构建一次设置弹窗。
// 启动后第一次打开设置时，CoreText 要排版上百段文字并光栅化未出现过的字形，真机实测这一帧约 45ms；
// 关闭态下以进度 0 构建一次（卡片与遮罩都不绘制、不接收输入），排版与字形缓存就会提前就绪。
// 窗口不可见时 MyGo 会暂停 c.After 的帧，预热随之推迟到窗口可见之后。
func settingsPrewarmDue(c *ui.Context) bool {
	st := settingsPrewarm(c)
	if st.done {
		return false
	}
	now := c.Now()
	if st.dueAt.IsZero() {
		st.dueAt = now.Add(settingsPrewarmDelay)
	}
	if now.Before(st.dueAt) {
		c.After(st.dueAt.Sub(now))
		return false
	}
	st.done = true
	return true
}

// cancelSettingsPrewarm 在设置真正打开时调用：缓存已由这次打开填好，不再需要预热。
func cancelSettingsPrewarm(c *ui.Context) {
	settingsPrewarm(c).done = true
}

func (a *view) settingsOverlayMotion(c *ui.Context, open, reduced bool) (*theme.DialogMotionTrack, float32, bool) {
	return kit.DialogOverlayMotion(c, "settings-overlay-open", open, reduced)
}

func settingsDialogEffect(track *theme.DialogMotionTrack, progress float32, moving bool) ui.Effect {
	return kit.DialogOverlayEffect(track, progress, moving)
}

// hasSettingsChildOverlay 返回当前是否有叠加在设置弹窗之上的子弹窗或浮层，避免外侧点击/Escape 误关设置。
func (a *view) hasSettingsChildOverlay() bool {
	return a.Overlays.ModelMenuOpen ||
		(a.Settings.SettingsSection == state.SecModels && a.HasSettingsModelsOverlay()) ||
		(a.Settings.SettingsSection == state.SecCommands && a.commandsState().HasChildOverlay()) ||
		(a.Settings.SettingsSection == state.SecPersonalization && a.personalizationState().HasChildOverlay()) ||
		(a.Settings.SettingsSection == state.SecScripts && a.AgentRuntime.ScriptsSettings.HasChildOverlay()) ||
		a.hasExtSettingsChildOverlay() ||
		a.AgentRuntime.HookRunsModal.Open ||
		a.HasSessionDialog() ||
		a.HasProjectDialog() || (a.host.HasSkinStudioDialog != nil && a.host.HasSkinStudioDialog()) ||
		a.Settings.ArchivedClearConfirm ||
		a.Overlays.StoragePurgeConfirm != nil ||
		len(a.Overlays.ArchivedBatchDeleteIDs) > 0 ||
		a.Overlays.TerminalCloseConfirm != nil ||
		a.Overlays.TerminalRename != nil ||
		a.Overlays.FileDeleteConfirm != nil ||
		a.Overlays.FileConflictConfirm != nil ||
		a.Overlays.ModelSwitchConfirm != nil ||
		a.Overlays.FullAccessConfirm ||
		a.Overlays.RevertConfirm != nil ||
		a.Overlays.RetryConfirm ||
		a.Overlays.Lightbox != nil ||
		a.Settings.ColorPickerKey != "" ||
		a.Settings.StorageDatePickerOpen
}
