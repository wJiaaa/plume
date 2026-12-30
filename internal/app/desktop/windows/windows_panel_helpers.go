// windows_panel_helpers.go 承载独立面板弹出窗的浮层挂载、插件快捷键派发、顶栏按钮、Toast 消费与焦点同步辅助。
package windows

import (
	"runtime"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/desktop/bridge"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) effectivePopoutOS() string {
	if a != nil && a.host != nil && a.host.PlatformOS != "" {
		return a.host.PlatformOS
	}
	return runtime.GOOS
}

func (a *view) popoutHeaderChrome(bar ui.TitleBar) (headerH float32, chrome kit.WindowChrome) {
	return max(bar.Height, kit.MainToolbarHeight), kit.ResolveWindowChrome(a.effectivePopoutOS(), bar)
}

func (a *view) applyPopoutPlatformWindowOptions(opts *mygo.WindowOptions) {
	opts.TitleBarStyle = mygo.TitleBarHidden
	opts.TitleBarHeight = int(kit.MainToolbarHeight)
	switch a.effectivePopoutOS() {
	case "darwin":
		// 由 MyGo 原生按 TitleBarHeight(40) 自动垂直居中 macOS 红绿灯。
		opts.TitleBarStyle = mygo.TitleBarHiddenInset
	case "windows":
		opts.HideWindowButtons = true
		// 建窗选项直接声明自动隐藏菜单栏，避免建窗后再调 SetAutoHideMenuBar 提前触发 settleShow 挂载视图。
		opts.AutoHideMenuBar = true
	}
}

func (a *view) bindPopoutMaximizeWatcher(win state.PopoutWindow, scope *state.WindowScope) *ui.Signal[bool] {
	initial := false
	if mw, ok := win.(interface{ IsMaximized() bool }); ok {
		initial = mw.IsMaximized()
	}
	sig := ui.NewSignal(initial)
	if scope != nil {
		scope.SetMaximized(initial)
	}
	var dispatch func(func())
	if win != nil {
		dispatch = win.Update
	}
	off := bridge.BindPopoutMaximizeState(win, func(maximized bool) {
		if scope != nil {
			scope.SetMaximized(maximized)
		}
		if sig.Peek() != maximized {
			sig.Set(maximized)
		}
	}, dispatch)
	ui.OnCleanup(off)
	return sig
}

func (a *view) mountPopoutCaptionButtons(keyPrefix string, getWin func() state.PopoutWindow, headerHFn func() float32, dimmedFn func() bool, maxSig *ui.Signal[bool]) {
	if !kit.ResolveWindowChrome(a.effectivePopoutOS(), ui.TitleBar{}).CustomButtons {
		return
	}
	onMin, onMax, onClose := bridge.BindPopoutWindowCaptionActions(getWin)
	ui.Box().Key(keyPrefix+"-caption-host").Style(
		s.Position(s.Absolute), s.Top(0), s.Right(0), s.Height(headerHFn), s.ZIndex(30),
	).Children(func() {
		bridge.BuildWindowsCaptionButtonsForLive(a.app, 0, keyPrefix, dimmedFn, maxSig.Get, onMin, onMax, onClose)
	})
}

// dispatchPanelWindowShortcuts 在独立面板弹出窗内挂载已启用插件的全局快捷键（如弹出浏览器窗 ⌘T 新建标签页）。
func (a *view) dispatchPanelWindowShortcuts(pw *PanelPopoutWindow) {
	if a == nil || pw == nil || a.host.HandlePluginGlobalShortcut == nil {
		return
	}
	sid := pw.TabRef.Owner.SessionID
	if sid == "" {
		sid = a.app.ActiveSessionID()
	}
	a.host.HandlePluginGlobalShortcut(sid)
}

// popoutHeaderButton 渲染独立弹出窗顶栏单态纯图标按钮（文案、Tooltip 与色板全响应式零重建）。
func (a *view) popoutHeaderButton(key string, tipFn func() string, icon *ui.SVG, palReader ui.Reader[theme.Palette], onClick func()) {
	action.IconButton(action.IconSpec{
		Key:        key,
		Icon:       icon,
		Label:      tipFn,
		Tooltip:    tipFn,
		Size:       26,
		IconSize:   13.5,
		ShrinkZero: true,
		Tone:       action.IconToneActiveAccent,
		OnClick:    onClick,
	})
}

// popoutPinButton 渲染独立弹出窗置顶切换按钮：保持单一稳定节点与 Tooltip nodeID 不重建，内部用 ui.Show 切换 Pin/PinOff 图标。
func (a *view) popoutPinButton(key string, pinnedSig *ui.Signal[bool], palReader ui.Reader[theme.Palette], onClick func()) {
	tipFn := func() string {
		if pinnedSig.Get() {
			return locales.WindowUnpin()
		}
		return locales.WindowPin()
	}
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:              key,
		Label:            tipFn,
		Tooltip:          tipFn,
		TooltipPlacement: theme.TooltipTop,
		Tone:             primitive.ToneBare,
		Radius:           primitive.RadiusSM,
		Width:            26,
		Height:           26,
		ShrinkZero:       true,
		Justify:          s.Center,
		PressScale:       theme.PressScaleDown,
		Active:           pinnedSig.Get,
		ExtraStyle: []s.Attr{
			theme.StyleOf(palReader, func(cur theme.Palette) s.Attr {
				pinned := pinnedSig.Get()
				bg, hoverBg, pressBg := s.Transparent, cur.CardHover, cur.Elevated
				fg, hoverFg, pressFg := cur.Icon, cur.Ink, cur.Ink
				if pinned {
					bg, hoverBg, pressBg = cur.AccentDim, cur.AccentDim, cur.AccentDim
					fg, hoverFg, pressFg = cur.Accent, cur.Accent, cur.Accent
				}
				return s.Of(
					s.Background(bg), s.TextColor(fg),
					s.Hover(s.Background(hoverBg), s.TextColor(hoverFg)),
					s.Pressed(s.Background(pressBg), s.TextColor(pressFg)),
				)
			}),
		},
		OnClick: onClick,
		Children: func(_ primitive.InteractiveState) {
			ui.Show(pinnedSig.Get, func() {
				action.AnimatedIconGroup(key+"-unpin", icons.PinOff, 13.5, s.Color{})
			}, func() {
				action.AnimatedIconGroup(key+"-pin", icons.Pin, 13.5, s.Color{})
			})
		},
	})
}

// buildPanelWindowExtras 为独立面板弹出窗挂载插件面板关闭确认浮层；
// 调用前确保当前 ui.Context 已绑定至该弹出窗 WindowScope，供宿主按窗口 ID 隔离关闭确认框。
func (a *view) buildPanelWindowExtras(pw *PanelPopoutWindow) {
	if a == nil || pw == nil || a.host.BuildPluginPanelOverlays == nil {
		return
	}
	pw.EnsureScope(a.app).BindContext(ui.Current())
	a.host.BuildPluginPanelOverlays()
}

// attachPopoutFocusRefresh 监听独立会话弹出窗获焦/失焦事件，同步原子聚焦态并清理对应窗口 ShiftHeld。
func attachPopoutFocusRefresh(a *state.App, sw *state.SessionPopoutWindow, win state.PopoutWindow) {
	if a == nil || sw == nil || win == nil {
		return
	}
	if win.IsFocused() {
		a.SetPopoutWindowFocused(sw, true)
	}
	rt := a.RT
	winID := state.SessionWindowID(sw.SessionID)
	if bw, ok := win.(interface{ OnBlur(func()) func() }); ok {
		bw.OnBlur(func() {
			a.SetPopoutWindowFocused(sw, false)
			rt.PostUI(func() {
				if ws := a.Window(winID); ws != nil {
					ws.ShiftHeld = false
				}
			})
		})
	}
	if fw, ok := win.(interface{ OnFocus(func()) func() }); ok {
		fw.OnFocus(func() {
			a.SetPopoutWindowFocused(sw, true)
			rt.Dispatch(func() {})
		})
	}
}

// attachPanelPopoutFocus 监听独立面板弹出窗获焦/失焦事件，同步原子聚焦态、触发预览热刷新并清理对应窗口 ShiftHeld。
func (a *view) attachPanelPopoutFocus(pw *PanelPopoutWindow, win state.PopoutWindow) {
	if a == nil || pw == nil || win == nil {
		return
	}
	if win.IsFocused() {
		a.app.SetPopoutWindowFocused(pw, true)
	}
	rt := a.app.RT
	host := a.host.orEmpty()
	winID := pw.windowID()
	if fw, ok := win.(interface{ OnFocus(func()) func() }); ok {
		fw.OnFocus(func() {
			a.app.SetPopoutWindowFocused(pw, true)
			rt.PostUI(func() {
				if !pw.Closing && !pw.Docking &&
					pw.TabRef.Kind == string(statewf.PanelPreview) &&
					host.RefreshPreviewTab != nil {
					host.RefreshPreviewTab(pw.TabRef.ID)
				}
			})
		})
	}
	if bw, ok := win.(interface{ OnBlur(func()) func() }); ok {
		bw.OnBlur(func() {
			a.app.SetPopoutWindowFocused(pw, false)
			rt.PostUI(func() {
				if ws := a.app.Window(winID); ws != nil {
					ws.ShiftHeld = false
				}
			})
		})
	}
}
