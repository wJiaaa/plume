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

// MainModalState 表达主窗口当前各类模态层的单一类型化事实快照，由 watchMainModalState 单点派生，
// 供 Windows 标题栏压暗、菜单/托盘/快捷键导航拦截与插件 WebView 分层遮挡共享同一策略源。
type MainModalState struct {
	Onboarding            bool
	Settings              bool
	SettingsChild         bool
	SettingsBlockingModal bool
	CmdK                  bool
	Update                bool
	ExclusiveBlocking     bool
}

// HasBackdrop 报告主窗口当前是否存在全屏暗幕模态遮罩（用于标题栏三键压暗、文件拖放与底层快捷键屏蔽）。
func (m MainModalState) HasBackdrop() bool {
	return m.Onboarding || m.Settings || m.CmdK || m.Update || m.ExclusiveBlocking
}

// BlocksNav 报告当前模态层是否阻塞菜单、托盘、深链或副窗回停靠触发的主窗导航动作；
// allowSettings 仅在设置页无上方二级子弹窗时放行，allowCmdK 允许顶掉 Cmd+K。
func (m MainModalState) BlocksNav(allowSettings, allowCmdK bool) bool {
	if m.Onboarding || m.SettingsChild || m.SettingsBlockingModal || m.Update || m.ExclusiveBlocking {
		return true
	}
	if m.Settings && !allowSettings {
		return true
	}
	if m.CmdK && !allowCmdK {
		return true
	}
	return false
}

// CanLeaveSettings 报告设置主弹窗处于顶层且无更高优先级阻塞模态或二级子弹窗，可被 Cmd+K / Cmd+N 切出。
func (m MainModalState) CanLeaveSettings() bool {
	return m.Settings && !m.BlocksNav(true, true)
}

// OccludesSettingsWebView 报告设置页上方是否存在应令设置槽位 WebView 退出 placement 以回收 OS 键盘焦点的二级阻塞模态层。
// 混排设置页中的非模态 TSX Popover 仅置位 SettingsChild 而不置位 SettingsBlockingModal，以免误遮挡同页 HTML WebView。
func (m MainModalState) OccludesSettingsWebView() bool {
	return m.Onboarding || m.SettingsBlockingModal || m.CmdK || m.Update || m.ExclusiveBlocking
}

func (a *view) watchMainModalState() MainModalState {
	if a == nil || a.app == nil {
		return MainModalState{}
	}
	mainWin := a.app.MainWindow()
	settingsOpen := a.app.Settings.WatchOpen()
	var settingsChild bool
	var settingsBlockingModal bool
	if settingsOpen {
		settingsChild = callBool(a.host.HasSettingsChildOverlay)
		if a.host.HasSettingsModalOverlay != nil {
			settingsBlockingModal = a.host.HasSettingsModalOverlay()
		} else {
			settingsBlockingModal = settingsChild
		}
	}
	// MyGo 每次重跑重新收集依赖，|| 短路不会漏订阅；判断清单与订阅清单合一确保加弹窗只改一处。
	exclusive := mainWin.Lightbox.WatchOpen() ||
		callBool(a.host.HasAnnotateModalOpen) ||
		mainWin.WatchSessionDialog() ||
		a.app.WatchProjectDialog() ||
		a.app.WatchGroupDialog() ||
		a.watchPluginModalOpen() ||
		a.watchMainGitDialog() ||
		a.watchEnvCardDialog(mainWin) ||
		mainWin.Confirms.WatchBypass() != nil ||
		mainWin.Confirms.WatchRevert() != nil ||
		a.app.RetryConfirmationInWindow(mainWin.Confirms.WatchRetry(), "") ||
		a.app.WatchSharedWorkflowConfirmInWindow(mainWin) ||
		callBool(a.host.WatchArchivedClearConfirm) ||
		mainWin.Confirms.WatchStorageConfirmOpen() ||
		mainWin.Confirms.WatchTerminalClose() != nil ||
		mainWin.Confirms.WatchTerminalRename() != nil ||
		mainWin.Confirms.WatchFilesConfirmOpen() ||
		mainWin.WatchFileCandidates() != nil ||
		mainWin.Confirms.WatchModelSwitch() != nil ||
		a.watchExtensionsModalOpen() ||
		a.watchDiagnosticsModalOpen()
	return MainModalState{
		Onboarding:            mainWin.WatchOnboardingOpen(),
		Settings:              settingsOpen,
		SettingsChild:         settingsChild,
		SettingsBlockingModal: settingsBlockingModal,
		CmdK:                  mainWin.CmdK.WatchOpen(),
		Update:                a.app.WatchUpdateModalOpen(),
		ExclusiveBlocking:     exclusive,
	}
}

// watchEnvCardDialog 报告从环境卡片打开的弹窗：Git 操作确认、规范与记忆。
func (a *view) watchEnvCardDialog(win *state.WindowScope) bool {
	return win.WatchEnvCardGitConfirm() || callBool(a.host.WatchKnowledgeDialog)
}

func (a *view) watchPluginModalOpen() bool {
	if a.host.HasPluginModalOpen == nil {
		return false
	}
	_ = a.app.PluginsSignals().WatchUIMount()
	return a.host.HasPluginModalOpen()
}

func (a *view) watchMainGitDialog() bool {
	if a.host.HasMainGitDialog == nil {
		return false
	}
	_ = a.app.PanelSignals().WatchPanelModal()
	return a.host.HasMainGitDialog()
}

func (a *view) watchExtensionsModalOpen() bool {
	if a.host.HasExtensionsModalOpen == nil {
		return false
	}
	_ = a.app.PluginsSignals().WatchExtHub()
	_ = a.app.AgentRuntime.MemoryPreview.WatchHintRev()
	return a.host.HasExtensionsModalOpen()
}

func (a *view) watchDiagnosticsModalOpen() bool {
	if a.host.HasDiagnosticsModalOpen == nil {
		return false
	}
	_ = a.app.AgentRuntime.JobsPanel.WatchModalRev()
	return a.host.HasDiagnosticsModalOpen()
}

func (a *view) mainModalState() MainModalState {
	return ui.Untrack(a.watchMainModalState)
}

func (a *view) watchModalBackdropOpen() bool {
	return a.watchMainModalState().HasBackdrop()
}

func (a *view) toggleSidebarClean() {
	a.app.MainWindow().CloseTransientPopovers()
	a.app.SetSidebarOpen(!a.app.SidebarOpen)
	if !a.app.SidebarOpen {
		a.app.SessionList.CancelAllDrags()
	}
}

// buildWindowsCaptionButtons 绘制主窗口右上角最小化、最大化/还原、关闭三枚自绘按钮（每枚宽 46px）；
// 当全局弹窗/灯箱/设置遮罩打开时按浅色 40% / 深色 50% 压暗，避免系统亮钮浮在暗幕上方突兀刺眼。
// 因为主窗首帧可能在 SetupDesktopBridge 完成前挂载，点击时实时读取 a.app.Host 回调以避免按值捕获 nil。
func (a *view) buildWindowsCaptionButtons(h float32) {
	a.buildWindowsCaptionButtonsContentLive(h, kit.WindowCaptionButtonWidth, "win", a.watchModalBackdropOpen, func() bool {
		return a.app.MainWindow().WatchMaximized()
	}, func() {
		if a.app != nil && a.app.Host.MinimizeMainWindow != nil {
			a.app.Host.MinimizeMainWindow()
		}
	}, func() {
		if a.app != nil && a.app.Host.ToggleMaximizeMainWindow != nil {
			a.app.Host.ToggleMaximizeMainWindow()
		}
	}, func() {
		if a.app != nil && a.app.Host.CloseMainWindow != nil {
			a.app.Host.CloseMainWindow()
		}
	})
}

func (a *view) buildWindowsCaptionButtonsForLive(
	h float32, keyPrefix string, dimmedFn, maximizedFn func() bool,
	onMin, onMax, onClose func(),
) {
	// 因为各调用方已按平台或 WindowChrome.CustomButtons 门控，此处不再重复判断 runtime.GOOS，
	// 以便测试能在任意平台验证主窗口与弹出窗自绘按钮的几何与命中行为。
	a.buildWindowsCaptionButtonsContentLive(h, kit.WindowCaptionButtonWidth, keyPrefix, dimmedFn, maximizedFn, onMin, onMax, onClose)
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
	var dimmedMemo *ui.Memo[bool]
	if dimmedFn != nil {
		dimmedMemo = ui.NewMemo(dimmedFn)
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
				if dimmedMemo != nil && dimmedMemo.Get() {
					return theme.Lerp(0.6, 0.5, r.Get().DarkMix)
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

// BindPopoutWindowCaptionActions 为独立弹出窗口按可选接口绑定 Windows 自绘三钮回调，零破坏测试替身。
// 通过 getWin 在点击时实时读取窗口句柄，避免建窗期视图提前挂载导致捕获 nil；
// 还原最大化窗口优先调用 ToggleMaximize 或 Unmaximize（MyGo 的 Restore 仅对最小化窗口生效）。
func BindPopoutWindowCaptionActions(getWin func() state.PopoutWindow) (onMin, onMax, onClose func()) {
	resolve := func() state.PopoutWindow {
		if getWin == nil {
			return nil
		}
		return getWin()
	}
	onMin = func() {
		if w, ok := resolve().(interface{ Minimize() }); ok {
			w.Minimize()
		}
	}
	onMax = func() {
		win := resolve()
		if w, ok := win.(interface{ ToggleMaximize() }); ok {
			w.ToggleMaximize()
			return
		}
		if w, ok := win.(interface {
			IsMaximized() bool
			Unmaximize()
			Maximize()
		}); ok {
			if w.IsMaximized() {
				w.Unmaximize()
			} else {
				w.Maximize()
			}
		}
	}
	onClose = func() {
		if win := resolve(); win != nil {
			win.Close()
		}
	}
	return onMin, onMax, onClose
}
