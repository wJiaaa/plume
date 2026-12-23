// shortcuts.go 集中处理主窗口全局快捷键、导航键位仲裁与顶部工具栏接线，避免与弹窗、设置页及面板内快捷键冲突。
package shell

import (
	"runtime"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	chattools "plume/internal/app/chat/tools"
	deskbridge "plume/internal/app/desktop/bridge"
	deskoverlays "plume/internal/app/desktop/overlays"
	panelfiles "plume/internal/app/panel/files"
	panelframe "plume/internal/app/panel/frame"
	panelpreview "plume/internal/app/panel/preview"
	panelterminal "plume/internal/app/panel/terminal"
	"plume/internal/app/shell/turnhost"
	sidebarext "plume/internal/app/sidebar/extensions"
	sidebarrail "plume/internal/app/sidebar/rail"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *app) resolvePageToolbarFn(_ ui.Reader[theme.Palette]) func() {
	if a.AgentRuntime.SidebarNav.IsExtensions() {
		return func() { turnhost.BuildExtensionsTopBar(&a.App, &a.turnHost) }
	}
	return nil
}

func (a *app) buildMainSessionToolbar(palRes ui.Reader[theme.Palette], stageW float32) {
	// 新对话（CurrentID 为空）同样要挂载 session_toolbar 槽位：外部插件可发布 SessionID="" 的全局文档，使顶栏工具栏在草稿阶段即可用。
	if a.extUI != nil {
		a.extUI.BuildSessionToolbar(a.CurrentID)
	}
	if a.CurrentID != "" && a.CurrentProject() == nil {
		if chatCWD := a.CurrentSessionCWD(); a.IsChatWorkspacePath(chatCWD) {
			primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key:              "chat-ws-top-btn",
				Label:            locales.ChatWorkspaceTempLabel,
				Tooltip:          func() string { return locales.ChatWorkspaceTempTooltip(chatCWD) },
				TooltipPlacement: theme.TooltipBottom,
				Tone:             primitive.ToneBare,
				Radius:           primitive.RadiusBtn,
				Height:           24,
				Padding:          s.Padding(0, 8),
				Align:            s.Center,
				ExtraStyle: []s.Attr{
					theme.StyleOf(palRes, func(cur theme.Palette) s.Attr {
						return s.Of(
							s.Background(cur.Ink.Alpha(theme.Lerp(0.04, 0.06, cur.DarkMix))),
							s.Hover(s.Background(cur.CardHover)),
							s.Pressed(s.Background(cur.Elevated)),
							theme.HoverAttr(cur.Animating),
						)
					}),
				},
				OnClick: func() { panelfiles.OpenFilesPanel(&a.App, &a.panels.files) },
				Children: func(_ primitive.InteractiveState) {
					ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
						ui.Icon(icons.FolderOpen).Style(
							s.Width(12.5),
							s.Height(12.5),
							s.TextColor(theme.ColorOf(palRes, func(cur theme.Palette) s.Color { return cur.Icon })),
							s.NoShrink(true),
						)
						ui.Text(locales.ChatWorkspaceTempLabel).Style(
							s.FontSize(11.5),
							s.FontWeight(theme.WeightMedium),
							s.TextColor(theme.ColorOf(palRes, func(cur theme.Palette) s.Color { return cur.InkMuted })),
							s.SingleLine(true),
						)
					})
				},
			})
		}
	}
	sidebarrail.BuildTopRightMetersInline(&a.App, &a.sidebar.rail, stageW, false)
	deskoverlays.BuildEnvironmentToggle(&a.App, &a.desktop.overlays)
}

// registerGlobalShortcuts 在主窗口根视图挂载时一次性声明式注册全局快捷键与插件/条件键位仲裁。
// 与原生菜单栏对齐：仅在设置页开启且无子模态阻塞时，允许 Cmd/Ctrl+K 与 Cmd/Ctrl+N 切出设置页。
func (a *app) registerGlobalShortcuts() {
	mainWin := a.MainWindow()
	leaveStandalonePages := func() {
		a.AgentRuntime.LeaveExtensions()
		a.LeavePluginRailPage()
		a.Signals.Notify(kit.DomainLayout, kit.DomainSidebar)
	}
	modalOpen := a.hasModalBackdropOpen
	canLeaveSettingsModal := func() bool {
		return a.Settings.SettingsOpen && !deskbridge.HasBlockingNavModal(&a.App, &a.desktop.bridge, true, true)
	}
	runPanelAction := func(fn func()) {
		if modalOpen() || mainWin.CmdK.Open {
			return
		}
		mainWin.CloseTransientPopovers()
		leaveStandalonePages()
		fn()
	}
	bindPanelToggle := func(mods ui.Modifiers, key ui.Key, kind state.PanelTabKind) {
		ui.Shortcut(mods, key, func() { runPanelAction(func() { panelframe.TogglePanelKindShortcut(&a.panels.frame, kind) }) })
	}

	ui.Show(func() bool {
		a.watchDomains(kit.DomainOverlays, kit.DomainLayout, kit.DomainSettings)
		mainWin.OverlaySignals().WatchModalSignals()
		return !modalOpen() && mainWin.ActivePluginRailPage == ""
	}, func() {
		ui.DynamicOn(a.Signals.Signal(kit.DomainPlugins).Get, func(uint64) {
			if a.desktop.windows.HandlePluginGlobalShortcut != nil {
				a.desktop.windows.HandlePluginGlobalShortcut(a.ActiveSessionID())
			}
			for _, binding := range a.approvedExternalPanelShortcuts() {
				kind := binding.kind
				ui.Shortcut(binding.mods, binding.key, func() {
					runPanelAction(func() { panelframe.TogglePanelKindShortcut(&a.panels.frame, kind) })
				})
			}
		})
	})

	ui.Shortcut(ui.Cmd, ui.KeyK, a.triggerCmdKShortcut)
	ui.Shortcut(ui.Cmd, ui.KeyN, func() {
		if modalOpen() {
			if canLeaveSettingsModal() {
				a.CloseSettings()
				mainWin.CmdK.Open = false
				mainWin.CloseTransientPopovers()
				leaveStandalonePages()
				a.sessions.OpenLooseNewChat()
				a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
			}
			return
		}
		if !mainWin.CmdK.Open {
			leaveStandalonePages()
			a.sessions.OpenLooseNewChat()
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyComma, func() {
		if !modalOpen() {
			a.OpenSettings("")
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyB, a.triggerToggleSidebarShortcut)
	bindPanelToggle(ui.Ctrl, ui.KeyBackquote, state.PanelTerminal)
	ui.Shortcut(ui.Cmd|ui.Alt, ui.KeyP, func() { runPanelAction(func() { panelpreview.FocusPreviewPanel(&a.App, &a.panels.preview) }) })
	bindPanelToggle(ui.Cmd, ui.KeyP, state.PanelFiles)
	registerGitPanelToggleShortcut(runtime.GOOS, func() {
		runPanelAction(func() { panelframe.TogglePanelKindShortcut(&a.panels.frame, state.PanelGit) })
	})
	bindPanelToggle(ui.Cmd, ui.KeyJ, state.PanelTasks)

	// 终端搜索：仅当终端面板打开且当前标签页为终端、无遮罩时挂载，避免抢占编辑器/网页查找。
	ui.Show(func() bool {
		a.watchDomains(kit.DomainPanel, kit.DomainOverlays, kit.DomainLayout)
		if modalOpen() || mainWin.CmdK.Open || a.AgentRuntime.SidebarNav.IsExtensions() || mainWin.ActivePluginRailPage != "" || !a.panelCtrl.IsPanelOpen() {
			return false
		}
		ref, ok := a.panelCtrl.ActiveTab()
		return ok && ref.Kind == string(state.PanelTerminal) && panelterminal.HasLiveTerminal(&a.panels.terminal, ref.ID)
	}, func() {
		mods := ui.Cmd
		if runtime.GOOS != "darwin" {
			mods = ui.Ctrl | ui.Shift
		}
		ui.Shortcut(mods, ui.KeyF, func() {
			if ref, ok := a.panelCtrl.ActiveTab(); ok && ref.Kind == string(state.PanelTerminal) && panelterminal.HasLiveTerminal(&a.panels.terminal, ref.ID) {
				panelterminal.OpenSearch(&a.App, &a.panels.terminal, ref.ID)
			}
		})
	})

	extSearchFocused := func() bool {
		hub := &a.AgentRuntime.ExtensionsHub
		if ptr := hub.FocusFieldPtr(hub.ActiveTab); ptr != nil && strings.TrimSpace(*ptr) != "" {
			return true
		}
		return false
	}
	stepBackFromStandalone := func() {
		if mainWin.ActivePluginRailPage != "" {
			if a.extUI == nil || !a.extUI.RailPageConsumesEscape(mainWin.ActivePluginRailPage) {
				a.LeavePluginRailPage()
				a.Signals.Notify(kit.DomainLayout, kit.DomainSidebar)
			}
			return
		}
		if a.AgentRuntime.SidebarNav.IsExtensions() {
			if strings.TrimSpace(a.AgentRuntime.ExtensionsHub.Market.FocusedEntryID) != "" {
				a.AgentRuntime.ExtensionsHub.Market.CloseDetail()
				sidebarext.SyncHubState(&a.AgentRuntime.ExtensionsHub)
				a.Signals.Notify(kit.DomainPlugins, kit.DomainLayout)
				return
			}
			a.AgentRuntime.LeaveExtensions()
			a.Signals.Notify(kit.DomainLayout, kit.DomainSidebar)
		}
	}

	// 会话前后历史导航与独立页/市场页后退返航：无浮层遮罩时挂载。
	ui.Show(func() bool {
		a.watchDomains(kit.DomainOverlays, kit.DomainLayout)
		return !a.hasAnyOverlayOpen()
	}, func() {
		step := func(delta int) {
			if a.hasAnyOverlayOpen() {
				return
			}
			if mainWin.ActivePluginRailPage != "" || a.AgentRuntime.SidebarNav.IsExtensions() {
				if delta < 0 {
					stepBackFromStandalone()
				}
				return
			}
			if !panelframe.PanelFocusWithin(&a.panels.frame) {
				a.sessions.StepHistory(delta)
			}
		}
		ui.Shortcut(0, ui.KeyBack, func() { step(-1) })
		ui.Shortcut(0, ui.KeyForward, func() { step(1) })
		if runtime.GOOS == "darwin" {
			ui.Shortcut(ui.Cmd, ui.KeyBracketLeft, func() { step(-1) })
			ui.Shortcut(ui.Cmd, ui.KeyBracketRight, func() { step(1) })
		} else {
			ui.Shortcut(ui.Alt, ui.KeyLeft, func() { step(-1) })
			ui.Shortcut(ui.Alt, ui.KeyRight, func() { step(1) })
		}
	})

	// 全局 Escape 仲裁：按 编辑态退出 → 退出插件独立页 → 退出插件市场（先详情后列表）→ 取消面板全屏 → 停止当前对话 依次生效；无处理目标时不挂载。
	ui.Show(func() bool {
		a.watchDomains(kit.DomainOverlays, kit.DomainLayout, kit.DomainPanel, kit.DomainSidebar, kit.DomainChat, kit.DomainPlugins)
		_ = mainWin.EnvCard.Version()
		if a.hasAnyOverlayOpen() {
			return false
		}
		inExt, inPlugin := a.AgentRuntime.SidebarNav.IsExtensions(), mainWin.ActivePluginRailPage != ""
		railCanLeave := inPlugin && (a.extUI == nil || !a.extUI.RailPageConsumesEscape(mainWin.ActivePluginRailPage))
		return a.SessionList.Shortcuts.HasAnyEditMode() || railCanLeave || inExt ||
			(!inExt && !inPlugin && a.panelCtrl.IsPanelOpen() && a.panelCtrl.IsMaximized()) ||
			(!inExt && !inPlugin && a.Composer.InputHistoryCursor < 0 && !chattools.HasActiveHumanCardForCurrent(&a.App))
	}, func() {
		ui.Shortcut(0, ui.KeyEscape, func() {
			if a.hasAnyOverlayOpen() {
				return
			}
			inExt, inPlugin := a.AgentRuntime.SidebarNav.IsExtensions(), mainWin.ActivePluginRailPage != ""
			switch {
			case a.SessionList.Shortcuts.HasAnyEditMode():
				a.SessionList.Shortcuts.ExitAllEditModes()
				a.Signals.Notify(kit.DomainSidebar)
			case inPlugin:
				if a.extUI == nil || !a.extUI.RailPageConsumesEscape(mainWin.ActivePluginRailPage) {
					a.LeavePluginRailPage()
					a.Signals.Notify(kit.DomainLayout, kit.DomainSidebar)
				}
			case inExt:
				if extSearchFocused() {
					return
				}
				stepBackFromStandalone()
			case a.panelCtrl.IsPanelOpen() && a.panelCtrl.IsMaximized() && !panelframe.PanelConsumesEscapeWithHost(&a.panels.frame):
				panelframe.SetPanelMaximized(&a.panels.frame, false)
			case !panelframe.PanelFocusWithin(&a.panels.frame) && a.Composer.InputHistoryCursor < 0 && !chattools.HasActiveHumanCardForCurrent(&a.App):
				a.turns.StopCurrent()
			}
		})
	})
}

// registerGitPanelToggleShortcut 注册 Git 面板切换快捷键（macOS 为 ⌘⇧R，Windows/Linux 兼容 Cmd/Ctrl+Shift+R）。
func registerGitPanelToggleShortcut(goos string, onTrigger func()) {
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyR, onTrigger)
	if goos != "darwin" {
		ui.Shortcut(ui.Ctrl|ui.Shift, ui.KeyR, onTrigger)
	}
}

func (a *app) triggerCmdKShortcut() {
	mainWin := a.MainWindow()
	if a.hasModalBackdropOpen() {
		if mainWin.CmdK.Open {
			deskoverlays.ToggleCmdK(&a.App)
		} else if a.Settings.SettingsOpen && !deskbridge.HasBlockingNavModal(&a.App, &a.desktop.bridge, true, true) {
			a.CloseSettings()
			deskoverlays.ToggleCmdK(&a.App)
		}
		return
	}
	deskoverlays.ToggleCmdK(&a.App)
}

func (a *app) triggerToggleSidebarShortcut() {
	if !a.hasModalBackdropOpen() && !a.MainWindow().CmdK.Open && !a.Settings.SettingsOpen {
		deskbridge.ToggleSidebarClean(&a.App)
	}
}

type externalPanelShortcutBinding struct {
	kind state.PanelTabKind
	mods ui.Modifiers
	key  ui.Key
}

type shortcutCombo struct {
	mods ui.Modifiers
	key  ui.Key
}

// isCoreReservedPanelShortcut 保护系统基础编辑/窗口键、主壳核心快捷键与内置面板快捷键，严禁外部插件 panel.shortcut 抢占。
func isCoreReservedPanelShortcut(mods ui.Modifiers, key ui.Key, goos string) bool {
	mod := ui.Cmd
	if goos != "darwin" {
		mod = ui.Ctrl
	}
	hasMod := func(extra ui.Modifiers) bool {
		return mods == (ui.Cmd|extra) || mods == (mod|extra)
	}
	switch key {
	// 通用系统文本编辑与窗口管理快捷键（跨平台禁止外部插件抢占）。
	case ui.KeyA, ui.KeyC, ui.KeyV, ui.KeyX, ui.KeyY, ui.KeyW, ui.KeyQ, ui.KeyM, ui.KeyH:
		return hasMod(0)
	case ui.KeyZ:
		return hasMod(0) || hasMod(ui.Shift)
	case ui.KeyK, ui.KeyN, ui.KeyComma, ui.KeyJ, ui.KeyBracketLeft, ui.KeyBracketRight:
		return hasMod(0)
	case ui.KeyB:
		return hasMod(0) || hasMod(ui.Shift)
	case ui.KeyP:
		return hasMod(0) || hasMod(ui.Alt)
	case ui.KeyBackquote:
		return mods == ui.Ctrl
	case ui.KeyR:
		return hasMod(ui.Shift) || mods == (ui.Ctrl|ui.Shift)
	case ui.KeyF:
		return hasMod(0) || mods == (ui.Ctrl|ui.Shift)
	case ui.KeyS, ui.KeyU:
		return hasMod(ui.Alt)
	default:
		return false
	}
}

// resolveExternalPanelShortcuts 过滤核心保留键位并对外部插件间冲突按启用目录序先到先得仲裁。
func resolveExternalPanelShortcuts(specs []stateplugins.PluginPanelSpec, goos string) []externalPanelShortcutBinding {
	if len(specs) == 0 {
		return nil
	}
	claimed := make(map[shortcutCombo]struct{}, len(specs))
	out := make([]externalPanelShortcutBinding, 0, len(specs))
	for _, spec := range specs {
		if spec.Kind == "" || spec.ShortcutMods == 0 || spec.ShortcutKey == 0 {
			continue
		}
		if isCoreReservedPanelShortcut(spec.ShortcutMods, spec.ShortcutKey, goos) {
			continue
		}
		combo := shortcutCombo{mods: spec.ShortcutMods, key: spec.ShortcutKey}
		if _, exists := claimed[combo]; exists {
			continue
		}
		claimed[combo] = struct{}{}
		out = append(out, externalPanelShortcutBinding{
			kind: state.PanelTabKind(spec.Kind),
			mods: spec.ShortcutMods,
			key:  spec.ShortcutKey,
		})
	}
	return out
}

func (a *app) approvedExternalPanelShortcuts() []externalPanelShortcutBinding {
	if a == nil || a.extUI == nil {
		return nil
	}
	return resolveExternalPanelShortcuts(a.extUI.PanelSpecs(locales.Messages{}), runtime.GOOS)
}

func (a *app) findApprovedExternalPanelShortcut(mods ui.Modifiers, key ui.Key) (state.PanelTabKind, bool) {
	if mods == 0 || key == 0 {
		return "", false
	}
	for _, b := range a.approvedExternalPanelShortcuts() {
		if b.mods == mods && b.key == key {
			return b.kind, true
		}
	}
	return "", false
}

func (a *app) handleRichInputConflictShortcut(mods ui.Modifiers, key ui.Key) bool {
	mainWin := a.MainWindow()
	if mods == ui.Cmd {
		switch key {
		case ui.KeyB:
			a.triggerToggleSidebarShortcut()
			return true
		case ui.KeyK:
			a.triggerCmdKShortcut()
			return true
		case ui.KeyBracketLeft, ui.KeyBracketRight:
			if runtime.GOOS == "darwin" && !a.hasAnyOverlayOpen() && mainWin.ActivePluginRailPage == "" && !panelframe.PanelFocusWithin(&a.panels.frame) {
				delta := 1
				if key == ui.KeyBracketLeft {
					delta = -1
				}
				a.sessions.StepHistory(delta)
				return true
			}
			return false
		}
	}
	// 保护输入框原生编辑快捷键：系统/主壳保留键以及 macOS Cocoa 的纯 Ctrl+<key> 编辑键位一律放行给富文本输入框。
	if isCoreReservedPanelShortcut(mods, key, runtime.GOOS) || (runtime.GOOS == "darwin" && mods == ui.Ctrl) {
		return false
	}
	if kind, ok := a.findApprovedExternalPanelShortcut(mods, key); ok {
		if !a.hasModalBackdropOpen() && !mainWin.CmdK.Open && mainWin.ActivePluginRailPage == "" {
			mainWin.CloseTransientPopovers()
			a.AgentRuntime.LeaveExtensions()
			a.LeavePluginRailPage()
			a.Signals.Notify(kit.DomainLayout, kit.DomainSidebar)
			panelframe.TogglePanelKindShortcut(&a.panels.frame, kind)
			return true
		}
	}
	return false
}
