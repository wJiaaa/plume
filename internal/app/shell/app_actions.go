// app_actions.go 在主壳组合根收口跨垂直业务域高频复用的单点编排方法，消除 wire*.go 重复匿名闭包，
// 并以编译期断言守护 sessionctl.Controller 完整满足 state/workflow.SessionActions 契约。
package shell

import (
	"time"

	deskbridge "plume/internal/app/desktop/bridge"
	deskwin "plume/internal/app/desktop/windows"
	panelpreview "plume/internal/app/panel/preview"
	"plume/internal/app/shell/sessionctl"
	"plume/internal/app/shell/turnhost"
	statewf "plume/internal/app/state/workflow"
)

var _ statewf.SessionActions = (*sessionctl.Controller)(nil)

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
