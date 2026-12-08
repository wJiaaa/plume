// desktop_winbuttons.go 在 Windows 隐去原生标题栏按钮后自绘三枚原生风控制钮，支持模态遮罩打开时同步压暗。
package bridge

import (
	"runtime"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) hasModalBackdropOpen() bool {
	return a.Overlays.OnboardingOpen || a.Settings.SettingsOpen || a.Overlays.Lightbox != nil || a.Overlays.CmdKOpen ||
		a.HasSessionDialog() || a.HasProjectDialog() || callBool(a.host.HasSkinStudioDialog) || callBool(a.host.HasMainGitDialog) ||
		a.Overlays.EnvCard.GitWork.ConfirmDefault != nil ||
		(a.Settings.SettingsOpen && a.Settings.SettingsSection == state.SecModels && a.HasSettingsModelsOverlay()) ||
		callBool(a.host.HasSettingsCommandsOverlay) ||
		a.Overlays.FullAccessConfirm || a.Overlays.RevertConfirm != nil || a.Overlays.RetryConfirm ||
		a.AgentRuntime.Workflow.RevertModal != nil || a.AgentRuntime.Workflow.UndoConfirm != nil ||
		a.Settings.ArchivedClearConfirm || a.Overlays.StoragePurgeConfirm != nil || len(a.Overlays.ArchivedBatchDeleteIDs) > 0 ||
		a.Overlays.TerminalCloseConfirm != nil || a.Overlays.TerminalRename != nil ||
		a.Overlays.FileDeleteConfirm != nil || a.Overlays.FileConflictConfirm != nil ||
		a.Overlays.FileCandidatesMenu != nil || a.Overlays.ModelSwitchConfirm != nil ||
		callBool(a.host.HasExtensionsModalOpen) ||
		callBool(a.host.HasDiagnosticsModalOpen)
}

// hasBlockingNavModal 判定是否存在不可被菜单/托盘导航动作直接顶掉的阻塞模态弹窗；
// 若设置页正开着子弹窗/确认框，同样视为阻塞，杜绝 !a.settingsOpen 短路穿透造成双模态叠层。
func (a *view) hasBlockingNavModal(allowSettings, allowCmdK bool) bool {
	if a.Overlays.OnboardingOpen {
		return true
	}
	if a.Settings.SettingsOpen && callBool(a.host.HasSettingsChildOverlay) {
		return true
	}
	if a.Overlays.Lightbox != nil || a.HasSessionDialog() || a.HasProjectDialog() || callBool(a.host.HasSkinStudioDialog) || callBool(a.host.HasMainGitDialog) ||
		a.Overlays.EnvCard.GitWork.ConfirmDefault != nil ||
		a.Overlays.FullAccessConfirm || a.Overlays.RevertConfirm != nil || a.Overlays.RetryConfirm ||
		a.AgentRuntime.Workflow.RevertModal != nil || a.AgentRuntime.Workflow.UndoConfirm != nil ||
		a.Settings.ArchivedClearConfirm || a.Overlays.StoragePurgeConfirm != nil || len(a.Overlays.ArchivedBatchDeleteIDs) > 0 ||
		a.Overlays.TerminalCloseConfirm != nil || a.Overlays.TerminalRename != nil ||
		a.Overlays.FileDeleteConfirm != nil || a.Overlays.FileConflictConfirm != nil ||
		a.Overlays.FileCandidatesMenu != nil || a.Overlays.ModelSwitchConfirm != nil ||
		callBool(a.host.HasExtensionsModalOpen) ||
		callBool(a.host.HasDiagnosticsModalOpen) {
		return true
	}
	if a.Settings.SettingsOpen && !allowSettings {
		return true
	}
	if a.Overlays.CmdKOpen && !allowCmdK {
		return true
	}
	return false
}

func (a *view) toggleSidebarClean() {
	a.CloseTransientPopovers()
	a.SidebarOpen = !a.SidebarOpen
	if !a.SidebarOpen {
		a.SessionList.ProjDrag = state.SidebarProjectDragState{}
		a.SessionList.SessDrag = state.SidebarSessionDragState{}
	}
	a.Signals.Notify(kit.DomainLayout, kit.DomainSidebar)
}

// buildWindowsCaptionButtons 仅在 Windows 顶带右侧绘制最小化、最大化/还原、关闭三枚按钮；
// 当全局弹窗/灯箱/设置遮罩打开时按浅色 40% / 深色 50% 压暗，避免系统亮钮浮在暗幕上方突兀刺眼。
func (a *view) buildWindowsCaptionButtons(p theme.Palette, h float32) {
	a.buildWindowsCaptionButtonsFor(p, h, "win", a.hasModalBackdropOpen(),
		a.Host.MinimizeMainWindow, a.Host.ToggleMaximizeMainWindow, a.Host.CloseMainWindow)
}

func (a *view) buildWindowsCaptionButtonsFor(
	p theme.Palette, h float32, keyPrefix string, dimmed bool,
	onMin, onMax, onClose func(),
) {
	if runtime.GOOS != "windows" {
		return
	}
	a.buildWindowsCaptionButtonsContent(p, h, keyPrefix, dimmed, onMin, onMax, onClose)
}

func (a *view) buildWindowsCaptionButtonsContent(
	p theme.Palette, h float32, keyPrefix string, dimmed bool,
	onMin, onMax, onClose func(),
) {
	m := locales.In(ui.Current().Locale())
	alpha := float32(1)
	if dimmed {
		alpha = kit.LerpFloat32(0.6, 0.5, p.DarkMix)
	}
	ui.Row().Key(keyPrefix+"-caption-buttons").
		Style(s.Height(h), s.NoShrink(true), s.Align(s.Stretch), s.Opacity(alpha)).
		Children(func() {
			a.winCaptionBtn(keyPrefix+"-btn-min", m.WindowMinimizeLabel(), icons.Minus, false, false, p, func() {
				if onMin != nil {
					onMin()
				}
			})
			a.winCaptionBtn(keyPrefix+"-btn-max", m.WindowMaximizeLabel(), icons.Maximize2, false, true, p, func() {
				if onMax != nil {
					onMax()
				}
			})
			a.winCaptionBtn(keyPrefix+"-btn-close", m.WindowCloseLabel(), icons.Close, true, false, p, func() {
				if onClose != nil {
					onClose()
				}
			})
		})
}

func (a *view) winCaptionBtn(key, label string, icon *ui.SVG, danger, maximize bool, p theme.Palette, onClick func()) {
	hoverBg, hoverFg := p.CardHover, p.Ink
	if danger {
		hoverBg = p.Danger
		hoverFg = s.RGB(255, 255, 255)
	}
	reduced := p.Reduced || (a.App != nil && a.ReduceMotion())
	btn := ui.ButtonBase().Key(key).
		Label(label).
		Tooltip(label).
		Style(
			s.Width(44), s.Height(s.Fill),
			s.Align(s.Center), s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			s.Background(s.Transparent),
			s.TextColor(p.InkMuted),
			s.Hover(s.Background(hoverBg), s.TextColor(hoverFg)),
		)
	btn.Group()
	if maximize {
		btn.MaximizeButton()
	}
	p.Hover(btn).Children(func() {
		action.AnimatedIconGroup(key+"-ico", icon, 12.5, s.Color{}, reduced)
	})
	if onClick != nil {
		btn.OnClick(onClick)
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
