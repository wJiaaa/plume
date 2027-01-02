// shortcuts.go 集中处理主窗口全局快捷键、导航键位仲裁与顶部工具栏接线，避免与弹窗、设置页及面板内快捷键冲突。
package shell

import (
	"runtime"
	"slices"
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
	stateplugins "plume/internal/app/state/extensions/plugins"
	statewf "plume/internal/app/state/workflow"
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

func (a *app) buildMainSessionToolbar(palRes ui.Reader[theme.Palette], isWS bool, chatCWD string, stageW float32) {
	// 新对话（CurrentID 为空）同样要挂载 session_toolbar 槽位：外部插件可发布 SessionID="" 的全局文档，使顶栏工具栏在草稿阶段即可用。
	if a.extUI != nil {
		a.extUI.BuildSessionToolbar(a.CurrentID)
	}
	if isWS && chatCWD != "" {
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
						s.TextColor(s.Palette.TextMuted),
						s.SingleLine(true),
					)
				})
			},
		})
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
		a.SyncStageNav()
		a.SidebarSignals().BumpShortcuts()
	}
	modalOpen := a.hasModalBackdropOpen
	runPanelAction := func(fn func()) {
		if modalOpen() {
			return
		}
		mainWin.CloseTransientPopovers()
		leaveStandalonePages()
		fn()
	}
	bindPanelToggle := func(mods ui.Modifiers, key ui.Key, kind statewf.PanelTabKind) {
		ui.Shortcut(mods, key, func() { runPanelAction(func() { panelframe.TogglePanelKindShortcut(&a.panels.frame, kind) }) })
	}

	ui.Show(func() bool {
		modal := a.watchModalBackdropOpen()
		_ = a.WatchStageNav()
		return !modal && mainWin.ActivePluginRailPage == ""
	}, func() {
		ui.DynamicOn(a.PluginsSignals().WatchCatalog, func(uint64) {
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
		a.bindReactiveExternalComposerShortcuts(modalOpen)
	})

	ui.Shortcut(ui.Cmd, ui.KeyK, a.triggerCmdKShortcut)
	ui.Shortcut(ui.Cmd, ui.KeyN, func() {
		modals := a.mainModalState()
		if modals.HasBackdrop() {
			if modals.CanLeaveSettings() {
				a.CloseSettings()
				mainWin.CmdK.Close()
				mainWin.CloseTransientPopovers()
				leaveStandalonePages()
				a.sessions.OpenLooseNewChat()
			}
			return
		}
		leaveStandalonePages()
		a.sessions.OpenLooseNewChat()
	})
	ui.Shortcut(ui.Cmd, ui.KeyComma, func() {
		if !modalOpen() {
			a.OpenSettings("")
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyB, a.triggerToggleSidebarShortcut)
	bindPanelToggle(ui.Ctrl, ui.KeyBackquote, statewf.PanelTerminal)
	ui.Shortcut(ui.Cmd|ui.Alt, ui.KeyP, func() { runPanelAction(func() { panelpreview.FocusPreviewPanel(&a.App, &a.panels.preview) }) })
	bindPanelToggle(ui.Cmd, ui.KeyP, statewf.PanelFiles)
	registerGitPanelToggleShortcut(runtime.GOOS, func() {
		runPanelAction(func() { panelframe.TogglePanelKindShortcut(&a.panels.frame, statewf.PanelGit) })
	})
	bindPanelToggle(ui.Cmd, ui.KeyJ, statewf.PanelTasks)
	bindPanelToggle(ui.Cmd|ui.Shift, ui.KeyB, statewf.PanelBrowser)
	if runtime.GOOS != "darwin" {
		bindPanelToggle(ui.Ctrl|ui.Shift, ui.KeyB, statewf.PanelBrowser)
	}

	// 会话内容查找与终端查找焦点仲裁：
	// macOS ⌘F / 其他平台 Ctrl+F 焦点在右侧面板内时优先交由终端查找或放行面板内编辑器/网页查找，
	// 焦点在对话区或输入框时打开当前激活聊天窗格的会话查找条；非 macOS 保留 Ctrl+Shift+F 直达终端查找。
	ui.Show(func() bool {
		modal := a.watchModalBackdropOpen()
		_ = a.WatchStageNav()
		return !modal && !a.AgentRuntime.SidebarNav.IsExtensions() && mainWin.ActivePluginRailPage == ""
	}, func() {
		ui.Shortcut(ui.Cmd, ui.KeyF, func() { _ = a.triggerFindShortcut() })
		if runtime.GOOS != "darwin" {
			ui.Shortcut(ui.Ctrl|ui.Shift, ui.KeyF, func() { _ = a.triggerTerminalFindShortcut() })
		}
	})

	extSearchFocused := func() bool {
		hub := a.turnHost.ExtensionsHub()
		if ptr := hub.FocusFieldPtr(hub.ActiveTab); ptr != nil && strings.TrimSpace(*ptr) != "" {
			return true
		}
		return false
	}
	stepBackFromStandalone := func() {
		if mainWin.ActivePluginRailPage != "" {
			if a.extUI == nil || !a.extUI.RailPageConsumesEscape(mainWin.ActivePluginRailPage) {
				a.LeavePluginRailPage()
				a.SidebarSignals().BumpShortcuts()
			}
			return
		}
		if a.AgentRuntime.SidebarNav.IsExtensions() {
			hub := a.turnHost.ExtensionsHub()
			if strings.TrimSpace(hub.Market.FocusedEntryID) != "" {
				hub.Market.CloseDetail()
				sidebarext.SyncHubState(hub)
				a.SyncStageNav()
				a.PluginsSignals().BumpExtHub()
				return
			}
			a.AgentRuntime.LeaveExtensions()
			a.SyncStageNav()
			a.SidebarSignals().BumpShortcuts()
		}
	}

	// 会话前后历史导航与独立页/市场页后退返航：无浮层遮罩时挂载。
	ui.Show(func() bool {
		overlayOpen := a.watchAnyOverlayOpen()
		_ = a.WatchStageNav()
		return !overlayOpen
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
		overlayOpen := a.watchAnyOverlayOpen()
		_ = a.WatchStageNav()
		ps := a.PluginsSignals()
		_, _ = ps.WatchCatalog(), ps.WatchUIMount()
		_ = a.PanelSignals().WatchFrame()
		_ = a.SidebarSignals().WatchShortcuts()
		_ = a.WatchApprovalsRev()
		_ = a.Composer.ComposerSignals().WatchDraftRev()
		if cp := a.ActivePane(); cp != nil {
			_ = cp.EnsureComposer().ComposerSignals().WatchDraftRev()
			_ = cp.EnsureFind().WatchRev()
		}
		if overlayOpen {
			return false
		}
		inExt, inPlugin := a.AgentRuntime.SidebarNav.IsExtensions(), mainWin.ActivePluginRailPage != ""
		railCanLeave := inPlugin && (a.extUI == nil || !a.extUI.RailPageConsumesEscape(mainWin.ActivePluginRailPage))
		findOpen := !inExt && !inPlugin && a.ActivePane() != nil && a.ActivePane().EnsureFind().IsOpen()
		return a.SessionList.Shortcuts.HasAnyEditMode() || railCanLeave || inExt || findOpen ||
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
				a.SidebarSignals().BumpShortcuts()
			case inPlugin:
				if a.extUI == nil || !a.extUI.RailPageConsumesEscape(mainWin.ActivePluginRailPage) {
					a.LeavePluginRailPage()
					a.SidebarSignals().BumpShortcuts()
				}
			case inExt:
				if extSearchFocused() {
					return
				}
				stepBackFromStandalone()
			case !panelframe.PanelFocusWithin(&a.panels.frame) && a.ActivePane() != nil && a.ActivePane().EnsureFind().IsOpen():
				a.ClosePaneFind(a.ActivePane())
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
	modals := a.mainModalState()
	if modals.HasBackdrop() {
		if modals.CmdK {
			deskoverlays.ToggleCmdK(&a.App)
		} else if modals.CanLeaveSettings() {
			a.CloseSettings()
			deskoverlays.ToggleCmdK(&a.App)
		}
		return
	}
	deskoverlays.ToggleCmdK(&a.App)
}

func (a *app) triggerToggleSidebarShortcut() {
	if !a.mainModalState().HasBackdrop() {
		deskbridge.ToggleSidebarClean(&a.App)
	}
}

func (a *app) triggerPreviewFindShortcut() bool {
	if a.hasModalBackdropOpen() || a.AgentRuntime.SidebarNav.IsExtensions() || a.MainWindow().ActivePluginRailPage != "" || !a.panelCtrl.IsPanelOpen() {
		return false
	}
	ref, ok := a.panelCtrl.ActiveTab()
	if !ok || ref.Kind != string(statewf.PanelPreview) {
		return false
	}
	return panelpreview.OpenFind(&a.App, &a.panels.preview, ref.ID)
}

func (a *app) triggerTerminalFindShortcut() bool {
	if a.hasModalBackdropOpen() || a.AgentRuntime.SidebarNav.IsExtensions() || a.MainWindow().ActivePluginRailPage != "" || !a.panelCtrl.IsPanelOpen() {
		return false
	}
	ref, ok := a.panelCtrl.ActiveTab()
	if !ok || ref.Kind != string(statewf.PanelTerminal) || !panelterminal.HasLiveTerminal(&a.panels.terminal, ref.ID) {
		return false
	}
	panelterminal.OpenSearch(&a.App, &a.panels.terminal, ref.ID)
	return true
}

func (a *app) triggerFindShortcut() bool {
	if a.hasModalBackdropOpen() || a.AgentRuntime.SidebarNav.IsExtensions() || a.MainWindow().ActivePluginRailPage != "" {
		return false
	}
	if a.panelCtrl.IsPanelOpen() && panelframe.PanelFocusWithin(&a.panels.frame) {
		if a.triggerPreviewFindShortcut() {
			return true
		}
		return a.triggerTerminalFindShortcut()
	}
	if a.OpenPaneFind(a.ActivePane()) {
		return true
	}
	if a.triggerPreviewFindShortcut() {
		return true
	}
	return a.triggerTerminalFindShortcut()
}

type externalPanelShortcutBinding struct {
	kind statewf.PanelTabKind
	mods ui.Modifiers
	key  ui.Key
}

type externalComposerShortcutBinding struct {
	pluginID string
	slotID   string
	mods     ui.Modifiers
	key      ui.Key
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
			kind: statewf.PanelTabKind(spec.Kind),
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

func (a *app) findApprovedExternalPanelShortcut(mods ui.Modifiers, key ui.Key) (statewf.PanelTabKind, bool) {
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

// isMacCocoaTextCtrlKey 保护 macOS 文本输入框中常用的 Emacs/Cocoa 单 Ctrl 导航与编辑键位，避免被插件抢占。
func isMacCocoaTextCtrlKey(key ui.Key) bool {
	switch key {
	case ui.KeyA, ui.KeyB, ui.KeyD, ui.KeyE, ui.KeyF, ui.KeyH, ui.KeyK, ui.KeyN, ui.KeyO, ui.KeyP, ui.KeyT, ui.KeyW, ui.KeyY:
		return true
	default:
		return false
	}
}

func resolveExternalComposerShortcuts(
	specs []stateplugins.PluginComposerShortcutSpec,
	panelClaimed []externalPanelShortcutBinding,
	goos string,
) []externalComposerShortcutBinding {
	if len(specs) == 0 {
		return nil
	}
	claimed := make(map[shortcutCombo]struct{}, len(panelClaimed)+len(specs))
	for _, pb := range panelClaimed {
		claimed[shortcutCombo{mods: pb.mods, key: pb.key}] = struct{}{}
	}
	out := make([]externalComposerShortcutBinding, 0, len(specs))
	for _, spec := range specs {
		if spec.PluginID == "" || spec.SlotID == "" || spec.ShortcutMods == 0 || spec.ShortcutKey == 0 {
			continue
		}
		if isCoreReservedPanelShortcut(spec.ShortcutMods, spec.ShortcutKey, goos) {
			continue
		}
		if goos == "darwin" && spec.ShortcutMods == ui.Ctrl && isMacCocoaTextCtrlKey(spec.ShortcutKey) {
			continue
		}
		combo := shortcutCombo{mods: spec.ShortcutMods, key: spec.ShortcutKey}
		if _, exists := claimed[combo]; exists {
			continue
		}
		claimed[combo] = struct{}{}
		out = append(out, externalComposerShortcutBinding{
			pluginID: spec.PluginID,
			slotID:   spec.SlotID,
			mods:     spec.ShortcutMods,
			key:      spec.ShortcutKey,
		})
	}
	return out
}

func hashExternalComposerBindings(bindings []externalComposerShortcutBinding) int {
	h := len(bindings) * 131
	for _, b := range bindings {
		h = h*31 + int(b.mods)*17 + int(b.key)
		for i := 0; i < len(b.pluginID); i++ {
			h = h*31 + int(b.pluginID[i])
		}
		for i := 0; i < len(b.slotID); i++ {
			h = h*31 + int(b.slotID[i])
		}
	}
	return h
}

func (a *app) bindReactiveExternalComposerShortcuts(modalOpen func() bool) {
	// 因为录音电平刷新每 55ms 推进一次表面修订号，所以用结构等值 Memo 隔离快捷键重绑，既在设置改键时热生效，又避免高频重建快捷键。
	composerBindings := ui.NewMemoFunc(func() []externalComposerShortcutBinding {
		_ = a.PluginsSignals().WatchCatalog()
		if a.PluginSurfaces != nil {
			_ = a.PluginSurfaces.Rev()
		}
		return a.approvedExternalComposerShortcuts()
	}, slices.Equal)
	ui.DynamicOn(func() int {
		return hashExternalComposerBindings(composerBindings.Get())
	}, func(int) {
		a.mountExternalComposerShortcuts(modalOpen)
	})
}

func (a *app) mountExternalComposerShortcuts(modalOpen func() bool) {
	mainWin := a.MainWindow()
	for _, binding := range a.approvedExternalComposerShortcuts() {
		pid, slotID := binding.pluginID, binding.slotID
		ui.Shortcut(binding.mods, binding.key, func() {
			if modalOpen() || mainWin.ActivePluginRailPage != "" || a.AgentRuntime.SidebarNav.IsExtensions() {
				return
			}
			if a.extUI != nil {
				a.extUI.TriggerComposerItemShortcut(pid, slotID, a.ActiveSessionID())
			}
		})
	}
}

func (a *app) approvedExternalComposerShortcuts() []externalComposerShortcutBinding {
	if a == nil || a.extUI == nil {
		return nil
	}
	return resolveExternalComposerShortcuts(a.extUI.ComposerShortcutSpecs(), a.approvedExternalPanelShortcuts(), runtime.GOOS)
}

func (a *app) findApprovedExternalComposerShortcut(mods ui.Modifiers, key ui.Key) (externalComposerShortcutBinding, bool) {
	if mods == 0 || key == 0 {
		return externalComposerShortcutBinding{}, false
	}
	for _, b := range a.approvedExternalComposerShortcuts() {
		if b.mods == mods && b.key == key {
			return b, true
		}
	}
	return externalComposerShortcutBinding{}, false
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
		case ui.KeyF:
			return a.triggerFindShortcut()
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
	if b, ok := a.findApprovedExternalComposerShortcut(mods, key); ok {
		if !a.hasModalBackdropOpen() && mainWin.ActivePluginRailPage == "" && !a.AgentRuntime.SidebarNav.IsExtensions() && a.extUI != nil {
			return a.extUI.TriggerComposerItemShortcut(b.pluginID, b.slotID, a.ActiveSessionID())
		}
	}
	// 保护输入框原生编辑快捷键：系统/主壳保留键以及 macOS Cocoa 的纯 Ctrl+<key> 编辑键位一律放行给富文本输入框。
	if isCoreReservedPanelShortcut(mods, key, runtime.GOOS) || (runtime.GOOS == "darwin" && mods == ui.Ctrl) {
		return false
	}
	if kind, ok := a.findApprovedExternalPanelShortcut(mods, key); ok {
		if !a.hasModalBackdropOpen() && mainWin.ActivePluginRailPage == "" {
			mainWin.CloseTransientPopovers()
			a.AgentRuntime.LeaveExtensions()
			a.LeavePluginRailPage()
			a.SyncStageNav()
			a.SidebarSignals().BumpShortcuts()
			panelframe.TogglePanelKindShortcut(&a.panels.frame, kind)
			return true
		}
	}
	return false
}
