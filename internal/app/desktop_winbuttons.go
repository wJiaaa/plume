// desktop_winbuttons.go 在 Windows 隐去原生标题栏按钮后自绘三枚原生风控制钮，支持模态遮罩打开时同步压暗。
package app

import (
	"runtime"

	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
)

func (a *app) hasModalBackdropOpen() bool {
	return a.settingsOpen || a.lightbox != nil || a.cmdKOpen ||
		a.hasSessionDialog() || a.hasProjectDialog() ||
		a.hasSkinStudioDialog() || a.hasMainGitDialog() ||
		a.envCard.GitWork.ConfirmDefault != nil ||
		(a.settingsOpen && a.settingsSection == secModels && a.hasSettingsModelsOverlay()) ||
		(a.settingsOpen && a.settingsSection == secCommands && a.settingsCommands.HasChildOverlay()) ||
		a.fullAccessConfirm || a.revertConfirm != nil || a.retryConfirm ||
		a.archivedClearConfirm || a.storagePurgeConfirm != nil || len(a.archivedBatchDeleteIDs) > 0 ||
		a.terminalCloseConfirm != nil || a.terminalRename != nil ||
		a.fileDeleteConfirm != nil || a.fileConflictConfirm != nil ||
		a.fileCandidatesMenu != nil || a.modelSwitchConfirm != nil
}

// hasBlockingNavModal 判定是否存在不可被菜单/托盘导航动作直接顶掉的阻塞模态弹窗；
// 若设置页正开着子弹窗/确认框，同样视为阻塞，杜绝 !a.settingsOpen 短路穿透造成双模态叠层。
func (a *app) hasBlockingNavModal(allowSettings, allowCmdK bool) bool {
	if a.settingsOpen && a.hasSettingsChildOverlay() {
		return true
	}
	if a.lightbox != nil || a.hasSessionDialog() || a.hasProjectDialog() ||
		a.hasSkinStudioDialog() || a.hasMainGitDialog() ||
		a.envCard.GitWork.ConfirmDefault != nil ||
		a.fullAccessConfirm || a.revertConfirm != nil || a.retryConfirm ||
		a.archivedClearConfirm || a.storagePurgeConfirm != nil || len(a.archivedBatchDeleteIDs) > 0 ||
		a.terminalCloseConfirm != nil || a.terminalRename != nil ||
		a.fileDeleteConfirm != nil || a.fileConflictConfirm != nil ||
		a.fileCandidatesMenu != nil || a.modelSwitchConfirm != nil {
		return true
	}
	if a.settingsOpen && !allowSettings {
		return true
	}
	if a.cmdKOpen && !allowCmdK {
		return true
	}
	return false
}

func (a *app) toggleSidebarClean() {
	a.closeTransientPopovers()
	a.sidebarOpen = !a.sidebarOpen
	if !a.sidebarOpen {
		a.sessionList.projDrag = sidebarProjectDragState{}
		a.sessionList.sessDrag = sidebarSessionDragState{}
	}
}

// buildWindowsCaptionButtons 仅在 Windows 顶带右侧绘制最小化、最大化/还原、关闭三枚按钮；
// 当全局弹窗/灯箱/设置遮罩打开时按浅色 40% / 深色 50% 压暗，避免系统亮钮浮在暗幕上方突兀刺眼。
func (a *app) buildWindowsCaptionButtons(c *ui.Context, p palette, h float32) {
	a.buildWindowsCaptionButtonsFor(c, p, h, "win", a.hasModalBackdropOpen(),
		a.minimizeMainWindow, a.toggleMaximizeMainWindow, a.closeMainWindow)
}

func (a *app) buildWindowsCaptionButtonsFor(
	c *ui.Context, p palette, h float32, keyPrefix string, dimmed bool,
	onMin, onMax, onClose func(),
) {
	if runtime.GOOS != "windows" {
		return
	}
	m := locales.In(c.Locale())
	alpha := float32(1)
	if dimmed {
		alpha = lerpFloat32(0.6, 0.5, p.darkMix)
	}
	ui.Row(c.Key(keyPrefix + "-caption-buttons")).Height(h).Shrink(0).AlignItems(ui.Stretch).Opacity(alpha).Children(func() {
		a.winCaptionBtn(c, keyPrefix+"-btn-min", m.WindowMinimizeLabel(), iconMinus, false, false, p, func() {
			if onMin != nil {
				onMin()
			}
		})
		a.winCaptionBtn(c, keyPrefix+"-btn-max", m.WindowMaximizeLabel(), iconMaximize2, false, true, p, func() {
			if onMax != nil {
				onMax()
			}
		})
		a.winCaptionBtn(c, keyPrefix+"-btn-close", m.WindowCloseLabel(), iconClose, true, false, p, func() {
			if onClose != nil {
				onClose()
			}
		})
	})
}

func (a *app) winCaptionBtn(c *ui.Context, key, label string, icon *ui.SVG, danger, maximize bool, p palette, onClick func()) {
	btn := ui.ButtonBase(c.Key(key)).Width(44).FillHeight().Center().
		Cursor(ui.CursorPointer).Label(label).Tooltip(label)
	if maximize {
		btn.MaximizeButton()
	}
	bg := ui.Transparent
	fg := p.inkMuted
	if btn.Hovered() {
		if danger {
			bg = p.danger
			fg = ui.RGB(255, 255, 255)
		} else {
			bg = p.cardHover
			fg = p.ink
		}
	}
	p.hover(btn.Background(bg)).Children(func() {
		ui.Icon(c, icon).Size(12.5, 12.5).TextColor(fg)
	})
	btn.OnClick(onClick)
}

// bindPopoutWindowCaptionActions 为独立弹出窗口按可选接口绑定 Windows 自绘三钮回调，零破坏测试替身。
func bindPopoutWindowCaptionActions(win popoutWindow) (onMin, onMax, onClose func()) {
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
