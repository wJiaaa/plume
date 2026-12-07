// shortcuts.go 集中处理主窗口全局快捷键与导航键位仲裁，避免与弹窗、设置页及面板内快捷键冲突。
package shell

import (
	"cmp"
	"context"
	"fmt"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
	chattools "plume/internal/app/chat/tools"
	deskbridge "plume/internal/app/desktop/bridge"
	deskoverlays "plume/internal/app/desktop/overlays"
	panelfiles "plume/internal/app/panel/files"
	panelframe "plume/internal/app/panel/frame"
	panelpreview "plume/internal/app/panel/preview"
	panelskinstudio "plume/internal/app/panel/skinstudio"
	panelterminal "plume/internal/app/panel/terminal"
	"plume/internal/app/shell/turnhost"
	sidebarrail "plume/internal/app/sidebar/rail"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/core/commands"
	"plume/internal/infra/locales"
	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/plugin/runtime/extproviders"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type pageToolbarContributor interface {
	BuildPageToolbar(c *ui.Context, p theme.Palette, m locales.Messages, pageID string)
}

type railPageToolbarContributor interface {
	BuildRailPageToolbar(c *ui.Context, p theme.Palette, m locales.Messages, pageID string)
}

type sessionToolbarContributor interface {
	BuildSessionToolbar(c *ui.Context, p theme.Palette, m locales.Messages, sessionID string)
}

// resolveWindowPaletteAndFont 消费浅/深独立外观访问器（强调色、对比度与 UI 字体栈），供主窗口根视图使用。
func (a *app) resolveWindowPaletteAndFont(c *ui.Context) (theme.Palette, string) {
	dark := a.resolvedDarkTarget(c)
	skinOv := panelskinstudio.ActiveSkinOverride(&a.App)
	p := kit.AnimatedPlumePaletteWithSkinAndColors(
		c, dark,
		a.Prefs.ResolvedAccentColorFor(dark),
		a.Prefs.ContrastValueFor(dark),
		a.Prefs.CustomBaseColors(),
		skinOv,
		a.ReduceMotion(c),
	)
	fontDark := panelskinstudio.EffectiveDarkTarget(&a.App, &a.panels.skinstudio, c)
	return p, a.Prefs.UiFontStackFor(fontDark)
}

func (a *app) resolvePageToolbarFn(c *ui.Context, p theme.Palette, m locales.Messages, railPage stateplugins.RailPageContributor) func() {
	if a.AgentRuntime.SidebarNav.IsExtensions() {
		return func() { turnhost.BuildExtensionsTopBar(&a.App, c, p) }
	}
	if railPage == nil {
		return nil
	}
	pageID := a.Overlays.ActivePluginRailPage
	switch tc := any(railPage).(type) {
	case pageToolbarContributor:
		return func() { tc.BuildPageToolbar(c, p, m, pageID) }
	case railPageToolbarContributor:
		return func() { tc.BuildRailPageToolbar(c, p, m, pageID) }
	default:
		return nil
	}
}

func (a *app) buildMainSessionToolbar(c *ui.Context, p theme.Palette, m locales.Messages, stageW float32) {
	if a.RT.Plugins != nil && a.CurrentID != "" {
		for _, plug := range a.RT.Plugins.EnabledPlugins() {
			if tc, ok := plug.(sessionToolbarContributor); ok {
				tc.BuildSessionToolbar(c, p, m, a.CurrentID)
			}
		}
	}
	if a.extUI != nil && a.CurrentID != "" {
		a.extUI.BuildSessionToolbar(c, p, a.CurrentID)
	}
	if a.CurrentID != "" && a.CurrentProject() == nil {
		if chatCWD := a.CurrentSessionCWD(); a.IsChatWorkspacePath(chatCWD) {
			btn := ui.ButtonBase(c.Key("chat-ws-top-btn")).Height(24).Padding(0, 8).Radius(p.RBtn).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("临时工作区")
			theme.AttachTooltip(c, btn, "临时工作区："+chatCWD+" · 点击查看文件", theme.TooltipBottom)
			bg := p.Ink.Alpha(theme.Lerp(0.04, 0.06, p.DarkMix))
			if btn.Pressed() {
				bg = p.Elevated
			} else if btn.Hovered() {
				bg = p.CardHover
			}
			p.Hover(btn.Background(bg))
			btn.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
					ui.Icon(c, icons.FolderOpen).Size(12.5, 12.5).TextColor(p.Icon).Shrink(0)
					ui.Text(c, "临时工作区").FontSize(11.5).FontWeight(theme.WeightMedium).TextColor(p.InkMuted).SingleLine()
				})
			})
			btn.OnClick(func() { panelfiles.OpenFilesPanel(&a.App, &a.panels.files, c) })
		}
	}
	sidebarrail.BuildTopRightMetersInline(&a.App, &a.sidebar.rail, c, p, stageW, false)
	deskoverlays.BuildEnvironmentToggle(&a.App, &a.desktop.overlays, c, p)
}

// resolveActiveRailPage 解析当前激活的插件活动栏独立页；若处于扩展中心页或对应插件已热停用，则自动清零回退聊天。
func (a *app) resolveActiveRailPage(m locales.Messages) stateplugins.RailPageContributor {
	if a.AgentRuntime.SidebarNav.IsExtensions() {
		a.Overlays.ActivePluginRailPage = ""
		return nil
	}
	if a.Overlays.ActivePluginRailPage == "" {
		return nil
	}
	if a.RT.Plugins != nil {
		if rc := a.RT.Plugins.RailPageContributorFor(a.Overlays.ActivePluginRailPage, m); rc != nil {
			return rc
		}
	}
	a.Overlays.ActivePluginRailPage = ""
	return nil
}

// 与原生菜单栏对齐：仅在设置页开启且无子模态阻塞时，允许 Cmd/Ctrl+K 与 Cmd/Ctrl+N 切出设置页。
func (a *app) handleGlobalShortcuts(c *ui.Context) {
	leaveStandalonePages := func() {
		a.AgentRuntime.LeaveExtensions()
		a.LeavePluginRailPage()
	}
	if deskbridge.HasModalBackdropOpen(&a.App, &a.desktop.bridge) {
		if a.Overlays.CmdKOpen && c.Shortcut(ui.Cmd, ui.KeyK) {
			deskoverlays.ToggleCmdK(&a.App, c)
			return
		}

		if a.Settings.SettingsOpen && !deskbridge.HasBlockingNavModal(&a.App, &a.desktop.bridge, true, true) {
			if c.Shortcut(ui.Cmd, ui.KeyK) {
				a.Settings.SettingsOpen = false
				deskoverlays.ToggleCmdK(&a.App, c)
				return
			}
			if c.Shortcut(ui.Cmd, ui.KeyN) {
				a.Settings.SettingsOpen = false
				a.Overlays.CmdKOpen = false
				a.CloseTransientPopovers()
				leaveStandalonePages()
				a.sessions.OpenLooseNewChat()
				return
			}
		}
		return
	}
	inPluginPage := a.Overlays.ActivePluginRailPage != ""
	if !inPluginPage && a.RT.Plugins != nil && a.RT.Plugins.HandleGlobalShortcut(c, a.ActiveSessionID()) {
		return
	}
	if c.Shortcut(ui.Cmd, ui.KeyK) {
		deskoverlays.ToggleCmdK(&a.App, c)
	}
	if c.Shortcut(ui.Cmd, ui.KeyComma) {
		a.CloseTransientPopovers()
		a.Overlays.CmdKOpen = false
		a.SkinStudio.DialogOpen = false
		a.Settings.SettingsOpen = true
	}
	if c.Shortcut(ui.Cmd, ui.KeyB) && !a.Overlays.CmdKOpen && !a.Settings.SettingsOpen {
		deskbridge.ToggleSidebarClean(&a.App)
	}
	if c.Shortcut(ui.Cmd, ui.KeyN) && !a.Overlays.CmdKOpen {
		leaveStandalonePages()
		a.sessions.OpenLooseNewChat()
	}
	if c.Shortcut(ui.Ctrl, ui.KeyBackquote) && !a.Overlays.CmdKOpen {
		a.CloseTransientPopovers()
		leaveStandalonePages()
		panelframe.TogglePanelKindShortcut(&a.App, &a.panels.frame, c, state.PanelTerminal)
	}
	if c.Shortcut(ui.Cmd|ui.Alt, ui.KeyP) && !a.Overlays.CmdKOpen {
		a.CloseTransientPopovers()
		leaveStandalonePages()
		panelpreview.FocusPreviewPanel(&a.App, &a.panels.preview, c)
	} else if c.Shortcut(ui.Cmd, ui.KeyP) && !a.Overlays.CmdKOpen {
		a.CloseTransientPopovers()
		leaveStandalonePages()
		panelframe.TogglePanelKindShortcut(&a.App, &a.panels.frame, c, state.PanelFiles)
	}
	if isGitPanelToggleShortcut(c, runtime.GOOS) && !a.Overlays.CmdKOpen {
		a.CloseTransientPopovers()
		leaveStandalonePages()
		panelframe.TogglePanelKindShortcut(&a.App, &a.panels.frame, c, state.PanelGit)
	}
	if c.Shortcut(ui.Cmd, ui.KeyJ) && !a.Overlays.CmdKOpen {
		a.CloseTransientPopovers()
		leaveStandalonePages()
		panelframe.TogglePanelKindShortcut(&a.App, &a.panels.frame, c, state.PanelTasks)
	}
	if c.Shortcut(ui.Cmd, ui.KeyL) && !a.Overlays.CmdKOpen {
		a.CloseTransientPopovers()
		leaveStandalonePages()
		panelframe.TogglePanelKindShortcut(&a.App, &a.panels.frame, c, state.PanelTrace)
	}
	inPluginPage = a.Overlays.ActivePluginRailPage != ""
	if !a.Overlays.CmdKOpen && !a.AgentRuntime.SidebarNav.IsExtensions() && !inPluginPage && a.Panels.PanelOpen {
		if tab := a.ActivePanelTab(); tab != nil && tab.Kind == state.PanelTerminal && tab.Term != nil {
			if (runtime.GOOS == "darwin" && c.Shortcut(ui.Cmd, ui.KeyF)) ||
				(runtime.GOOS != "darwin" && c.Shortcut(ui.Ctrl|ui.Shift, ui.KeyF)) {
				panelterminal.OpenTerminalSearch(&a.App, c, tab)
			}
		}
	}
	if !a.hasAnyOverlayOpen() {
		inExt := a.AgentRuntime.SidebarNav.IsExtensions()
		escapeHandled := false
		if a.SessionList.Shortcuts.HasAnyEditMode() && c.Shortcut(0, ui.KeyEscape) {
			a.SessionList.Shortcuts.ExitAllEditModes()
			escapeHandled = true
		}
		if !escapeHandled && inPluginPage && c.Shortcut(0, ui.KeyEscape) {
			a.LeavePluginRailPage()
			escapeHandled = true
		}
		if !escapeHandled && !inExt && !inPluginPage && a.Panels.PanelOpen && a.Panels.PanelHeader.Maximized && !panelframe.PanelConsumesEscape(&a.App, c) && c.Shortcut(0, ui.KeyEscape) {
			panelframe.SetPanelMaximized(&a.App, c, false)
			escapeHandled = true
		}
		if !panelframe.PanelFocusWithin(&a.App, c) {
			if !inPluginPage {
				if c.Shortcut(0, ui.KeyBack) || (runtime.GOOS == "darwin" && c.Shortcut(ui.Cmd, ui.KeyBracketLeft)) || (runtime.GOOS != "darwin" && c.Shortcut(ui.Alt, ui.KeyLeft)) {
					a.sessions.StepHistory(-1)
				}
				if c.Shortcut(0, ui.KeyForward) || (runtime.GOOS == "darwin" && c.Shortcut(ui.Cmd, ui.KeyBracketRight)) || (runtime.GOOS != "darwin" && c.Shortcut(ui.Alt, ui.KeyRight)) {
					a.sessions.StepHistory(1)
				}
			}
			if !escapeHandled && !inExt && !inPluginPage && a.Composer.InputHistoryCursor < 0 && !chattools.HasActiveHumanCardForCurrent(&a.App) && c.Shortcut(0, ui.KeyEscape) {
				a.turns.StopCurrent()
			}
		}
	}
}

// isGitPanelToggleShortcut 判断是否触发 Git 面板快捷键（macOS 为 ⌘⇧R，Windows/Linux 兼容 Cmd/Ctrl+Shift+R）。
func isGitPanelToggleShortcut(c *ui.Context, goos string) bool {
	if c == nil {
		return false
	}
	if c.Shortcut(ui.Cmd|ui.Shift, ui.KeyR) {
		return true
	}
	return goos != "darwin" && c.Shortcut(ui.Ctrl|ui.Shift, ui.KeyR)
}

type extCmdSnapshot struct {
	at      time.Time
	epoch   uint64
	entries []extproviders.CommandEntry
}

type extMentionSnapshot struct {
	key   string
	at    time.Time
	items []stateplugins.MentionItem
}

type extMentionReq struct {
	key string
	at  time.Time
}

// externalCommandMentionBridge 无锁非阻塞桥接外部插件 CommandHub 与 MentionHub 至桌面壳层命令与补全扩展槽。
type externalCommandMentionBridge struct {
	app           *app
	rt            *state.Runtime
	pluginRT      *pluginruntime.Runtime
	cmdCache      atomic.Pointer[extCmdSnapshot]
	cmdEpoch      atomic.Uint64
	cmdFetching   atomic.Bool
	mentionCache  atomic.Pointer[extMentionSnapshot]
	mentionIssued atomic.Pointer[extMentionReq]
	mentionSeq    atomic.Uint64
}

func (b *externalCommandMentionBridge) invalidate() {
	if b == nil {
		return
	}
	b.cmdEpoch.Add(1)
	b.mentionCache.Store(nil)
	b.mentionIssued.Store(nil)
}

func (b *externalCommandMentionBridge) listCommands() []extproviders.CommandEntry {
	if b == nil || b.pluginRT == nil || b.pluginRT.CommandHub() == nil {
		return nil
	}
	epoch := b.cmdEpoch.Load()
	snap := b.cmdCache.Load()
	if snap != nil && snap.epoch == epoch && time.Since(snap.at) < 2*time.Second {
		return snap.entries
	}
	if b.rt != nil && b.cmdFetching.CompareAndSwap(false, true) {
		hub, rt := b.pluginRT.CommandHub(), b.rt
		rt.Spawn(func() {
			defer b.cmdFetching.Store(false)
			ctx, cancel := context.WithTimeout(cmp.Or(rt.LifeCtx, context.Background()), 2*time.Second)
			defer cancel()
			list := hub.ListAll(ctx)
			b.cmdCache.Store(&extCmdSnapshot{at: time.Now(), epoch: epoch, entries: list})
			rt.Dispatch(func() {})
		})
	}
	if snap != nil {
		return snap.entries
	}
	return nil
}

func (b *externalCommandMentionBridge) SlashCommands(_ locales.Messages) (out []commands.Entry) {
	for _, e := range b.listCommands() {
		if e.Prefix == "/" {
			out = append(out, commands.Entry{Name: e.Name, Description: cmp.Or(e.Description, e.Title), ArgumentHint: e.Usage, Source: e.PluginID})
		}
	}
	return out
}

func (b *externalCommandMentionBridge) DollarCommands(_ locales.Messages) (out []commands.Entry) {
	for _, e := range b.listCommands() {
		if e.Prefix == "$" {
			out = append(out, commands.Entry{Name: e.Name, Description: cmp.Or(e.Description, e.Title), ArgumentHint: e.Usage, Source: e.PluginID})
		}
	}
	return out
}

func (b *externalCommandMentionBridge) CmdKEntries(sessionID string, _ locales.Messages) (out []stateplugins.PluginCmdKEntry) {
	for _, item := range b.listCommands() {
		e := item
		out = append(out, stateplugins.PluginCmdKEntry{ID: "ext-cmd:" + e.PluginID + ":" + e.FullName(), Group: e.PluginID, Title: cmp.Or(e.Title, e.FullName()), Subtitle: cmp.Or(e.Description, e.Usage, e.PluginID), Keywords: []string{e.Name, e.FullName(), e.PluginID}, Icon: icons.Terminal, Run: func(_ *ui.Context) { b.executeExternalCommand(sessionID, e.FullName(), "") }})
	}
	return out
}
func (*externalCommandMentionBridge) HandleGlobalShortcut(_ *ui.Context, _ string) bool { return false }
func (b *externalCommandMentionBridge) ExecuteSlashCommand(sessionID, name, args string) bool {
	return b.matchAndExecute(sessionID, "/", name, args)
}
func (b *externalCommandMentionBridge) ExecuteDollarCommand(sessionID, name, args string) bool {
	return b.matchAndExecute(sessionID, "$", name, args)
}

func (b *externalCommandMentionBridge) matchAndExecute(sessionID, prefix, name, args string) bool {
	raw, clean := strings.TrimSpace(name), strings.TrimLeft(strings.TrimSpace(name), "/$")
	for _, e := range b.listCommands() {
		if clean != "" && (strings.EqualFold(e.FullName(), raw) || (e.Prefix == prefix && strings.EqualFold(e.Name, clean))) {
			return b.executeExternalCommand(sessionID, e.FullName(), args)
		}
	}
	return false
}

func (b *externalCommandMentionBridge) executeExternalCommand(sessionID, fullName, args string) bool {
	if fullName == "" || b.rt == nil || b.pluginRT == nil || b.pluginRT.CommandHub() == nil {
		return false
	}
	sid := cmp.Or(strings.TrimSpace(sessionID), b.app.ActiveSessionID())
	cwd, hub, rt := b.app.SessionCWD(sid), b.pluginRT.CommandHub(), b.rt
	rt.Spawn(func() {
		cmdCtx, cancel := context.WithTimeout(cmp.Or(rt.LifeCtx, context.Background()), 15*time.Second)
		defer cancel()
		resp, _, err := hub.Execute(cmdCtx, fullName, args, sid, cwd)
		rt.Dispatch(func() {
			if err != nil {
				b.app.PushToast(ui.Toast{Title: fmt.Sprintf("%s: %v", fullName, err), Type: "error"})
				return
			}
			if p := strings.TrimSpace(resp.Prompt); p != "" {
				b.app.applyComposerDraft(sid, p, false, nil)
			}
			if out := strings.TrimSpace(resp.Output); out != "" {
				b.app.PushToast(ui.Toast{Title: out, Type: "info"})
			}
		})
	})
	return true
}
