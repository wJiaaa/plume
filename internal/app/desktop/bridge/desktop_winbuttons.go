// desktop_winbuttons.go 在 Windows 隐去原生标题栏按钮后自绘三枚原生风控制钮，支持模态遮罩打开时同步压暗。
package bridge

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) hasModalBackdropOpen() bool {
	mainWin := a.app.MainWindow()
	mainWorkflowConfirm := (a.app.AgentRuntime.Workflow.RevertModal != nil && mainWin.OwnsSharedConfirm(a.app.AgentRuntime.Workflow.RevertModal.WindowID)) ||
		(a.app.AgentRuntime.Workflow.UndoConfirm != nil && mainWin.OwnsSharedConfirm(a.app.AgentRuntime.Workflow.UndoConfirm.WindowID))
	return mainWin.OnboardingOpen || a.app.Settings.SettingsOpen || mainWin.Lightbox.Active != nil || mainWin.CmdK.Open ||
		mainWin.HasSessionDialog() || a.app.HasProjectDialog() || callBool(a.host.HasPluginModalOpen) || callBool(a.host.HasMainGitDialog) ||
		mainWin.EnvCard.GitWork.ConfirmDefault != nil ||
		(a.app.Settings.SettingsOpen && a.app.Settings.SettingsSection == state.SecModels && a.app.HasSettingsModelsOverlay()) ||
		callBool(a.host.HasSettingsCommandsOverlay) ||
		mainWin.Confirms.FullAccess || mainWin.Confirms.Revert != nil || a.app.RetryConfirmationInWindow(mainWin.Confirms.Retry, "") ||
		mainWorkflowConfirm ||
		a.app.Settings.ArchivedClearConfirm || mainWin.Confirms.StoragePurge != nil || len(mainWin.Confirms.ArchivedBatchDeleteIDs) > 0 ||
		mainWin.Confirms.TerminalClose != nil || mainWin.Confirms.TerminalRename != nil ||
		mainWin.Confirms.FileDelete != nil || mainWin.Confirms.FileConflict != nil ||
		mainWin.FileCandidates != nil || mainWin.Confirms.ModelSwitch != nil ||
		callBool(a.host.HasExtensionsModalOpen) ||
		callBool(a.host.HasDiagnosticsModalOpen) ||
		a.app.HostRuntime.Upd.DialogOpen || a.app.HostRuntime.Upd.RelaunchConfirmOpen
}

// hasBlockingNavModal 判定是否存在不可被菜单/托盘导航动作直接顶掉的阻塞模态弹窗；
// 若设置页正开着子弹窗/确认框，同样视为阻塞，杜绝 !a.settingsOpen 短路穿透造成双模态叠层。
func (a *view) hasBlockingNavModal(allowSettings, allowCmdK bool) bool {
	mainWin := a.app.MainWindow()
	if mainWin.OnboardingOpen {
		return true
	}
	if a.app.Settings.SettingsOpen && callBool(a.host.HasSettingsChildOverlay) {
		return true
	}
	mainWorkflowConfirm := (a.app.AgentRuntime.Workflow.RevertModal != nil && mainWin.OwnsSharedConfirm(a.app.AgentRuntime.Workflow.RevertModal.WindowID)) ||
		(a.app.AgentRuntime.Workflow.UndoConfirm != nil && mainWin.OwnsSharedConfirm(a.app.AgentRuntime.Workflow.UndoConfirm.WindowID))
	if mainWin.Lightbox.Active != nil || mainWin.HasSessionDialog() || a.app.HasProjectDialog() ||
		callBool(a.host.HasPluginModalOpen) || callBool(a.host.HasMainGitDialog) ||
		mainWin.EnvCard.GitWork.ConfirmDefault != nil ||
		mainWin.Confirms.FullAccess || mainWin.Confirms.Revert != nil || a.app.RetryConfirmationInWindow(mainWin.Confirms.Retry, "") ||
		mainWorkflowConfirm ||
		a.app.Settings.ArchivedClearConfirm || mainWin.Confirms.StoragePurge != nil || len(mainWin.Confirms.ArchivedBatchDeleteIDs) > 0 ||
		mainWin.Confirms.TerminalClose != nil || mainWin.Confirms.TerminalRename != nil ||
		mainWin.Confirms.FileDelete != nil || mainWin.Confirms.FileConflict != nil ||
		mainWin.FileCandidates != nil || mainWin.Confirms.ModelSwitch != nil ||
		callBool(a.host.HasExtensionsModalOpen) ||
		callBool(a.host.HasDiagnosticsModalOpen) ||
		a.app.HostRuntime.Upd.DialogOpen || a.app.HostRuntime.Upd.RelaunchConfirmOpen {
		return true
	}
	if a.app.Settings.SettingsOpen && !allowSettings {
		return true
	}
	if mainWin.CmdK.Open && !allowCmdK {
		return true
	}
	return false
}

func (a *view) toggleSidebarClean() {
	a.app.MainWindow().CloseTransientPopovers()
	a.app.SidebarOpen = !a.app.SidebarOpen
	if !a.app.SidebarOpen {
		a.app.SessionList.ProjDrag = state.SidebarProjectDragState{}
		a.app.SessionList.SessDrag = state.SidebarSessionDragState{}
	}
	a.app.Signals.Notify(kit.DomainLayout, kit.DomainSidebar)
}

// buildWindowsCaptionButtons 绘制主窗口右上角最小化、最大化/还原、关闭三枚自绘按钮（每枚宽 46px）；
// 当全局弹窗/灯箱/设置遮罩打开时按浅色 40% / 深色 50% 压暗，避免系统亮钮浮在暗幕上方突兀刺眼。
func (a *view) buildWindowsCaptionButtons(h float32) {
	a.buildWindowsCaptionButtonsContentLive(h, kit.WindowCaptionButtonWidth, "win", func() bool {
		a.app.Signals.Watch(kit.DomainOverlays)
		a.app.Signals.Watch(kit.DomainSettings)
		a.app.Signals.Watch(kit.DomainSidebar)
		a.app.Signals.Watch(kit.DomainPanel)
		return a.hasModalBackdropOpen()
	}, func() bool {
		a.app.Signals.Watch(kit.DomainOverlays)
		return a.app.MainWindow().Maximized
	}, a.app.Host.MinimizeMainWindow, a.app.Host.ToggleMaximizeMainWindow, a.app.Host.CloseMainWindow)
}

func (a *view) buildWindowsCaptionButtonsFor(
	h float32, keyPrefix string, dimmed bool,
	onMin, onMax, onClose func(),
) {
	a.buildWindowsCaptionButtonsForLive(h, keyPrefix, func() bool { return dimmed }, onMin, onMax, onClose)
}

func (a *view) buildWindowsCaptionButtonsForLive(
	h float32, keyPrefix string, dimmedFn func() bool,
	onMin, onMax, onClose func(),
) {
	// 因为各调用方已按平台或 WindowChrome.CustomButtons 门控，此处不再重复判断 runtime.GOOS，
	// 以便测试能在任意平台验证主窗口自绘按钮的几何与命中行为。
	a.buildWindowsCaptionButtonsContentLive(h, 44, keyPrefix, dimmedFn, nil, onMin, onMax, onClose)
}

func (a *view) buildWindowsCaptionButtonsContent(
	h float32, keyPrefix string, dimmed bool,
	onMin, onMax, onClose func(),
) {
	a.buildWindowsCaptionButtonsContentLive(h, 44, keyPrefix, func() bool { return dimmed }, nil, onMin, onMax, onClose)
}

func (a *view) buildWindowsCaptionButtonsContentLive(
	h, btnW float32, keyPrefix string, dimmedFn, maximizedFn func() bool,
	onMin, onMax, onClose func(),
) {
	r := theme.Reader()
	heightAttr := s.Height(s.Fill)
	if h > 0 {
		heightAttr = s.Height(h)
	}
	var maximizedMemo *ui.Memo[bool]
	maxLabelFn := locales.WindowMaximizeLabel
	if maximizedFn != nil {
		maximizedMemo = ui.NewMemo(maximizedFn)
		maxLabelFn = func() string {
			if maximizedMemo.Get() {
				return locales.WindowRestoreLabel()
			}
			return locales.WindowMaximizeLabel()
		}
	}
	ui.Row().Key(keyPrefix+"-caption-buttons").
		Style(
			heightAttr, s.NoShrink(true), s.Align(s.Stretch),
			s.Opacity(func() float32 {
				if dimmedFn != nil && dimmedFn() {
					return kit.LerpFloat32(0.6, 0.5, r.Get().DarkMix)
				}
				return 1
			}),
		).
		Children(func() {
			a.winCaptionBtn(keyPrefix+"-btn-min", locales.WindowMinimizeLabel, btnW, false, false, r, func() {
				if onMin != nil {
					onMin()
				}
			}, func() {
				action.AnimatedIconGroup(keyPrefix+"-btn-min-ico", icons.Minus, 12.5, s.Color{})
			})
			a.winCaptionBtn(keyPrefix+"-btn-max", maxLabelFn, btnW, false, true, r, func() {
				if onMax != nil {
					onMax()
				}
			}, func() {
				if maximizedMemo == nil {
					action.AnimatedIconGroup(keyPrefix+"-btn-max-ico", icons.Maximize2, 12.5, s.Color{})
					return
				}
				ui.Show(maximizedMemo.Get, func() {
					action.AnimatedIconGroup(keyPrefix+"-btn-restore-ico", icons.Copy, 11.5, s.Color{})
				}, func() {
					action.AnimatedIconGroup(keyPrefix+"-btn-max-ico", icons.Square, 11.5, s.Color{})
				})
			})
			a.winCaptionBtn(keyPrefix+"-btn-close", locales.WindowCloseLabel, btnW, true, false, r, func() {
				if onClose != nil {
					onClose()
				}
			}, func() {
				action.AnimatedIconGroup(keyPrefix+"-btn-close-ico", icons.Close, 12.5, s.Color{})
			})
		})
}

func (a *view) winCaptionBtn(key string, labelFn func() string, btnW float32, danger, maximize bool, r ui.Reader[theme.Palette], onClick, iconBody func()) {
	btn := primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:     key,
		Label:   labelFn,
		Tooltip: labelFn,
		Tone:    primitive.ToneBare,
		Width:   btnW,
		Justify: s.Center,
		ExtraStyle: []s.Attr{
			s.Height(s.Fill),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				hoverBg, hoverFg := cur.CardHover, cur.Ink
				if danger {
					hoverBg = cur.Danger
					hoverFg = s.RGB(255, 255, 255)
				}
				return s.Of(
					s.TextColor(cur.InkMuted),
					s.Hover(s.Background(hoverBg), s.TextColor(hoverFg)),
					theme.HoverAttr(cur.Animating),
				)
			}),
		},
		OnClick: onClick,
		Children: func(_ primitive.InteractiveState) {
			if iconBody != nil {
				iconBody()
			}
		},
	})
	if maximize {
		btn.MaximizeButton()
	}
}

// bindPopoutWindowCaptionActions 为独立弹出窗口按可选接口绑定 Windows 自绘三钮回调，零破坏测试替身。
func BindPopoutWindowCaptionActions(win state.PopoutWindow) (onMin, onMax, onClose func()) {
	if win == nil {
		return nil, nil, nil
	}
	onMin = func() {
		if w, ok := win.(interface{ Minimize() }); ok {
			w.Minimize()
		}
	}
	onMax = func() {
		if w, ok := win.(interface {
			IsMaximized() bool
			Restore()
			Maximize()
		}); ok {
			if w.IsMaximized() {
				w.Restore()
			} else {
				w.Maximize()
			}
		}
	}
	onClose = func() { win.Close() }
	return onMin, onMax, onClose
}
