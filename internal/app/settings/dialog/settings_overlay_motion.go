// settings_overlay_motion.go 管理设置页弹窗的开关状态边沿、首次打开前的空闲预热、焦点两帧落位与子浮层嵌套判定，
// 动效进度与原地微缩放效果统一复用 state/anim 与 internal/ui/tokens/theme 的对话框标准原语。
package dialog

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	settingsOverlayEpsilon        = kit.DialogOverlayEpsilon
	externalSettingsSectionPrefix = "ext-settings:"
)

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

func (a *view) handleSettingsOverlayShortcuts(c *ui.Context, card ui.Element, leaving, hasChild, backdropPressed bool) {
	if leaving || hasChild {
		return
	}
	if backdropPressed && !a.Settings.SettingsOverlay.SuppressBackdropPress {
		a.Settings.SettingsOpen = false
		c.Invalidate()
		return
	}
	if card.OverlayShortcut(0, ui.KeyEscape) {
		if a.Settings.SettingsSection == state.SecPlugins && a.pluginsState().InDetail() {
			a.closePluginDetail()
		} else {
			a.Settings.SettingsOpen = false
		}
		c.Invalidate()
		return
	}
	if a.host.HasBlockingNavModal(true, true) {
		return
	}
	if card.OverlayShortcut(ui.Cmd, ui.KeyK) {
		a.Settings.SettingsOpen = false
		a.host.ToggleCmdK(c)
		c.Invalidate()
	} else if card.OverlayShortcut(ui.Cmd, ui.KeyN) {
		a.Settings.SettingsOpen = false
		a.Overlays.CmdKOpen = false
		a.CloseTransientPopovers()
		a.host.OpenSession("")
		c.Invalidate()
	}
}

func (a *view) resetPluginSettingsOverlays() {
	if a.RT == nil || a.RT.Plugins == nil {
		return
	}
	for _, soc := range a.RT.Plugins.AllSettingsOverlayContributors() {
		soc.ResetSettingsOverlays()
	}
}

func (a *view) closePluginDetail() {
	a.pluginsState().CloseDetail()
	a.Settings.SettingsScroll = ui.ScrollState{}
	a.resetPluginSettingsOverlays()
}

func (a *view) activePluginDetailName(m locales.Messages) string {
	if a.Settings.SettingsSection != state.SecPlugins || a.RT == nil || a.RT.Plugins == nil {
		return ""
	}
	selectedID := a.pluginsState().SelectedID()
	if selectedID == "" {
		return ""
	}
	for _, item := range a.RT.Plugins.Catalog(m) {
		if item.ID == selectedID {
			if !item.HasSettings {
				return ""
			}
			return item.Name
		}
	}
	return ""
}

func (a *view) buildSettingsBreadcrumb(c *ui.Context, p theme.Palette, m locales.Messages, leaving bool) {
	ui.Text(c, m.SettingsTitle()).FontSize(14).FontWeight(500).TextColor(p.InkMuted).Shrink(0)
	ui.Text(c, "/").FontSize(14).TextColor(p.InkFaint).Shrink(0)
	secName := a.settingsSectionTitle(m, a.Settings.SettingsSection)
	detailName := a.activePluginDetailName(m)
	if detailName == "" {
		ui.Text(c, secName).FontSize(14).FontWeight(500).TextColor(p.Ink).SingleLine().Shrink(1).MinWidth(0)
		return
	}
	crumb := ui.ButtonBase(c.Key("settings-breadcrumb-plugins")).Height(24).Padding(0, theme.Space6).
		Radius(p.RSM).Center().Cursor(ui.CursorPointer).Shrink(0).Label(secName)
	bg, fg := ui.Transparent, p.InkMuted
	if crumb.Pressed() {
		bg, fg = p.Elevated, p.Ink
	} else if crumb.Hovered() {
		bg, fg = p.CardHover, p.Ink
	}
	p.Hover(crumb.Background(bg))
	crumb.Children(func() {
		ui.Text(c, secName).FontSize(14).FontWeight(500).TextColor(fg).SingleLine()
	})
	crumb.OnClick(func() {
		if leaving {
			return
		}
		a.closePluginDetail()
		c.Invalidate()
	})
	ui.Text(c, "/").FontSize(14).TextColor(p.InkFaint).Shrink(0)
	ui.Text(c, detailName).FontSize(14).FontWeight(500).TextColor(p.Ink).SingleLine().Shrink(1).MinWidth(0)
}

func (a *view) externalSettingsNavByGroup(m locales.Messages) map[string][]stateplugins.SettingsNavEntry {
	if a.RT == nil || a.RT.Plugins == nil {
		return nil
	}
	entries := a.RT.Plugins.SettingsNavEntries(m)
	if len(entries) == 0 {
		return nil
	}
	grouped := make(map[string][]stateplugins.SettingsNavEntry, len(entries))
	for _, entry := range entries {
		grouped[entry.GroupID] = append(grouped[entry.GroupID], entry)
	}
	return grouped
}

func (a *view) findExternalSettingsNavEntry(m locales.Messages, pluginID string) (stateplugins.SettingsNavEntry, bool) {
	if a.RT == nil || a.RT.Plugins == nil || pluginID == "" {
		return stateplugins.SettingsNavEntry{}, false
	}
	for _, entry := range a.RT.Plugins.SettingsNavEntries(m) {
		if entry.PluginID == pluginID {
			return entry, true
		}
	}
	return stateplugins.SettingsNavEntry{}, false
}

func (a *view) settingsSectionTitle(m locales.Messages, id state.SettingsSectionID) string {
	if name := settingsSectionName(m, id); name != "" {
		return name
	}
	if pluginID, ok := strings.CutPrefix(string(id), externalSettingsSectionPrefix); ok && pluginID != "" {
		if entry, found := a.findExternalSettingsNavEntry(m, pluginID); found && entry.Title != "" {
			return entry.Title
		}
		return pluginID
	}
	return ""
}

func (a *view) buildExternalPluginSettingsPage(c *ui.Context, p theme.Palette, m locales.Messages, pluginID string) {
	title, intro, icon := pluginID, "", icons.Puzzle
	if entry, found := a.findExternalSettingsNavEntry(m, pluginID); found {
		title, intro = entry.Title, entry.Subtitle
		if entry.Icon != nil {
			icon = entry.Icon
		}
	}
	if a.RT != nil && a.RT.Plugins != nil {
		if sc := a.RT.Plugins.SettingsContributorFor(pluginID); sc != nil {
			ui.Column(c.Key("plugin-settings-page-" + pluginID)).FillWidth().Gap(theme.Space24).Children(func() {
				ui.Column(c.Key("plugin-settings-header-" + pluginID)).FillWidth().Gap(theme.Space4).Children(func() {
					ui.Text(c, title).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
					if intro != "" {
						ui.Text(c, intro).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.InkMuted)
					}
				})
				sc.BuildSettingsBody(c, p, m)
			})
			return
		}
	}
	a.buildPluginDrivenSettingsPageWithDisabled(c, p, m, pluginID, title, intro, m.SettingsPluginDisabledGeneric(), icon)
}
