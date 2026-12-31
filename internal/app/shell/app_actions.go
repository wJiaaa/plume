// app_actions.go 在主壳组合根收口跨垂直业务域高频复用的单点编排方法，消除 wire*.go 重复匿名闭包，
// 并以编译期断言守护 sessionctl.Controller 完整满足 state/workflow.SessionActions 契约。
package shell

import (
	"cmp"
	"context"
	"log"
	"os"
	"strings"
	"time"

	"github.com/egoist/mygo"

	chatrun "plume/internal/app/chat/running"
	deskbridge "plume/internal/app/desktop/bridge"
	introhost "plume/internal/app/desktop/onboarding/foxintro"
	deskwin "plume/internal/app/desktop/windows"
	panelpreview "plume/internal/app/panel/preview"
	appearancehost "plume/internal/app/shell/hosts/appearance"
	"plume/internal/app/shell/sessionctl"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/shell/turnhost/sessionops"
	sidebarproj "plume/internal/app/sidebar/projects"
	stateplugins "plume/internal/app/state/extensions/plugins"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/commands"
	"plume/internal/core/workspace/approval"
	"plume/internal/infra/locales"
)

type workspaceNavigator struct{ a *app }

func (w workspaceNavigator) OpenFilePreview(filePath string) {
	w.a.openFilePreview(filePath)
}

func (w workspaceNavigator) OpenPlanPanel(sessionID, reqID, title, filePath, md string) {
	w.a.openPlanPanel(sessionID, reqID, title, filePath, md)
}

func (w workspaceNavigator) OpenURL(rawURL, sessionID string, forceExternal bool) error {
	return w.a.actions.OpenURL(rawURL, sessionID, forceExternal)
}

type overlayStateReader struct{ a *app }

func (r overlayStateReader) HasModalBackdropOpen() bool {
	return r.a.hasModalBackdropOpen()
}

func (r overlayStateReader) WatchModalBackdropOpen() bool {
	return r.a.watchModalBackdropOpen()
}

func (r overlayStateReader) WatchAnyOverlayOpen() bool {
	return r.a.watchAnyOverlayOpen()
}

var (
	_ statewf.SessionActions     = (*sessionctl.Controller)(nil)
	_ statewf.WorkspaceNavigator = workspaceNavigator{}
	_ statewf.OverlayStateReader = overlayStateReader{}
)

func (a *app) workspaceNav() statewf.WorkspaceNavigator {
	return workspaceNavigator{a: a}
}

func (a *app) overlayState() statewf.OverlayStateReader {
	return overlayStateReader{a: a}
}

func (a *app) notifyPopoutWindows() {
	deskwin.NotifyPopoutWindowsWithHost(&a.App, &a.desktop.windows)
}

func (a *app) mainModalState() deskbridge.MainModalState {
	return deskbridge.ResolveMainModalState(&a.App, &a.desktop.bridge)
}

func (a *app) watchMainModalState() deskbridge.MainModalState {
	return deskbridge.WatchMainModalState(&a.App, &a.desktop.bridge)
}

func (a *app) hasModalBackdropOpen() bool {
	return deskbridge.HasModalBackdropOpen(&a.App, &a.desktop.bridge)
}

func (a *app) watchModalBackdropOpen() bool {
	return deskbridge.WatchMainModalState(&a.App, &a.desktop.bridge).HasBackdrop()
}

func (a *app) openFilePreview(path string) {
	panelpreview.OpenFilePreview(&a.App, &a.panels.preview, path)
}

func (a *app) openFilePreviewAtLine(path string, line int) {
	panelpreview.OpenFilePreviewAtLine(&a.App, &a.panels.preview, path, line)
}

// openChatFilePreviewAtLine 专供聊天区文件链接与代码块预览使用：
// 当插件独立页借用右侧面板时，先将面板切换至文件所在项目，保证预览与文件树/Git 处于同一项目作用域。
func (a *app) openChatFilePreviewAtLine(path string, line int) {
	a.followRailPanelToFile(path)
	panelpreview.OpenFilePreviewAtLine(&a.App, &a.panels.preview, path, line)
}

// openChatVideoPreviewAt 将对话内联或全屏视频无缝交接至右侧文件预览面板，在对应项目作用域下从 startPos 继续播放。
func (a *app) openChatVideoPreviewAt(path string, startPos time.Duration, autoplay bool) {
	a.followRailPanelToFile(path)
	panelpreview.OpenFilePreviewAtTime(&a.App, &a.panels.preview, path, startPos, autoplay)
}

func (a *app) openPlanPanel(sid, reqID, title, filePath, md string) {
	turnhost.OpenPlanPanel(&a.App, a.panelCtrl, &a.panels.plan, sid, reqID, title, filePath, md)
}

func (a *app) openSplitSession(sid string) bool {
	if a.stage != nil && a.stage.OpenSplit(sid) {
		a.sessionCards.RecordViewed(sid)
		return true
	}
	return false
}

func (a *app) onSessionPermissionApplied(targetSID string) {
	if targetSID == "" {
		return
	}
	a.turns.ApplySessionPermissionChange(targetSID)
	a.nativeCollab.RejudgeSessionOnUI(targetSID)
}

// syncPermissionChoicesAsync 在后台核对会话摘要里的权限投影（旧版本没有这个字段，首次启动要补齐），不挡启动。
// 核对完经 Dispatch 切回主线程更新列表，再让这段时间里已经开跑的会话按新值刷新一次。
func (a *app) syncPermissionChoicesAsync() {
	rt := a.RT
	if rt == nil || rt.Data == nil || rt.Data.Store == nil {
		return
	}
	store, ctx := rt.Data.Store, cmp.Or(rt.LifeCtx, context.Background())
	rt.Spawn(func() {
		changed, err := store.SyncPermissionChoices(ctx)
		if err != nil && ctx.Err() == nil {
			log.Printf("plume: sync session permission choices failed: %v", err)
		}
		if len(changed) == 0 {
			return
		}
		rt.Dispatch(func() {
			sessionops.ApplySyncedPermissionChoices(&a.App, changed)
			a.turns.ApplyDefaultPermissionChange()
			a.nativeCollab.RejudgeAllAwaitingOnUI()
		})
	})
}

func (a *app) isProtectedPendingRequest(requestID string) bool {
	if a == nil || a.steward == nil || strings.TrimSpace(requestID) == "" {
		return false
	}
	for _, pa := range a.AgentRuntime.Approvals() {
		if pa != nil && pa.Req.ID == requestID {
			if pa.Kind == statewf.RequestKindOffer {
				return false
			}
			if pa.Kind == statewf.RequestKindElicitation {
				return true
			}
			return a.steward.IsProtectedPluginApproval(pa)
		}
	}
	return false
}

func (a *app) setDefaultPermission(mode agent.PermissionMode) {
	s := &a.App
	norm := approval.NormalizeMode(mode)
	s.Prefs.SetPermissionMode(string(norm))
	s.SavePreferences()
	if cwd := s.CurrentSessionCWD(); cwd != "" {
		sidebarproj.RefreshProjectConfigFor(s, &a.sidebar.projects, cwd)
	}
	a.turns.ApplyDefaultPermissionChange()
	a.nativeCollab.RejudgeAllAwaitingOnUI()
	s.Workspace.BumpWorkspace()
}

// replayFoxIntro 响应设置页原有的「重看引导」按钮：关闭设置与浮层并重播原生 3D 开场，不再弹出旧玻璃开始页。
// 开场会截取当前首页当画面，主窗口随即隐藏、动画停走，所以必须等设置弹窗完全退场后再开始。
func (a *app) replayFoxIntro() {
	a.CloseSettings()
	mainWin := a.MainWindow()
	mainWin.CloseTransientPopovers()
	mainWin.CmdK.SetOpen(false)
	a.settings.dialog.AfterClosed(func() { a.RT.PostUI(a.playReplayedFoxIntro) })
}

func (a *app) playReplayedFoxIntro() {
	if a.replayFoxIntroHook != nil {
		a.replayFoxIntroHook()
		return
	}
	win := a.mainWin.Load()
	if win == nil {
		return
	}
	a.startFoxIntro(win, true, envTruthyShell(os.Getenv("PLUME_FOX_INTRO_QUIET")))
}

// startFoxIntro 注入外观与彩色羽毛两个跨域窄回调，委托 onboarding/foxintro 启动原生 3D 开场。
func (a *app) startFoxIntro(win *mygo.Window, replay, quiet bool) bool {
	if win == nil || introhost.IsReduceMotionActive(&a.App) {
		return false
	}
	if a.foxIntro == nil {
		a.foxIntro = introhost.NewFoxIntroController()
	}
	return introhost.Start(a.foxIntro, &a.App, win, introhost.HostStartOptions{
		Replay: replay,
		Quiet:  quiet,
		ResolveAppearance: func() (bool, [3]float32) {
			pal := appearancehost.ResolvedThemePalette(&a.App, &a.appearanceHost)
			return appearancehost.ResolvedDarkTarget(&a.App), [3]float32{
				float32(pal.Shell.R) / 255.0,
				float32(pal.Shell.G) / 255.0,
				float32(pal.Shell.B) / 255.0,
			}
		},
		WelcomeColorLogo: chatrun.WelcomeColorLogo,
		MainAreaLeft:     a.mainAreaLeft,
	})
}

// mainAreaLeft 返回主区域左沿在主窗口内的横坐标，还没排版时返回 0。
func (a *app) mainAreaLeft() float64 {
	if !a.mainFrameHandle.Valid() {
		return 0
	}
	return float64(a.mainFrameHandle.Bounds().X)
}

func envTruthyShell(raw string) bool {
	switch raw {
	case "1", "true", "TRUE", "yes", "YES", "on", "ON":
		return true
	default:
		return false
	}
}

func (a *app) mergedSlashCommands(sessionID string, m locales.Messages) []commands.Entry {
	out := a.nativeWeb.SlashCommands()
	out = append(out, a.nativeCollab.SlashCommands(sessionID, m)...)
	if a.actions != nil && a.actions.Commands() != nil {
		out = append(out, a.actions.Commands().SlashCommands(sessionID, m)...)
	}
	return out
}

func (a *app) hasMergedSlashCommand(name string) bool {
	if a.nativeWeb.HasSlashCommand(name) || a.nativeCollab.HasSlashCommand(name) {
		return true
	}
	return a.actions != nil && a.actions.Commands() != nil && a.actions.Commands().HasSlashCommand(name)
}

func (a *app) executeMergedSlashCommand(sessionID, name, args string) stateplugins.CommandExecOutcome {
	if out := a.nativeWeb.ExecuteSlashCommand(sessionID, name, args); out != stateplugins.CommandExecNotFound {
		return out
	}
	if out := a.nativeCollab.ExecuteSlashCommand(sessionID, name, args); out != stateplugins.CommandExecNotFound {
		return out
	}
	if a.actions != nil && a.actions.Commands() != nil {
		return a.actions.Commands().ExecuteSlashCommand(sessionID, name, args)
	}
	return stateplugins.CommandExecNotFound
}
