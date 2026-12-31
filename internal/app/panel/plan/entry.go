// Package plan 实现右侧「计划面板」，支持统一计划节点详情查看/编辑与历史只读 Markdown 计划文件浏览。
package plan

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/theme"
)

// Deps 定义计划面板向宿主申请的最小跨大域回调契约。
// 所有统一计划右侧详情联动回调均为可选字段（nil 安全），确保调用方无需同步改造即可平滑接入。
type Deps struct {
	ConfigureDocumentMarkdownOptions func(opts *markdown.Options, p theme.Palette, docDir, docText string)
	DocumentMarkdownTheme            func(p theme.Palette) *markdown.Theme
	PlumeEditorTheme                 func(p theme.Palette, bg s.Color) *editor.Theme
	ReplyMarkdownTheme               func(p theme.Palette) *markdown.Theme

	// 面板宿主窄回调，由右侧面板框架在装配期注入。
	OnPersistNeeded func(tabID int)
	OpenPlanTab     func(sessionID string, init func(ref statewf.PanelTabRef, created, poppedOut bool) error) (ref statewf.PanelTabRef, poppedOut bool)

	// 统一计划右侧详情联动可选回调（显式携带 sessionID 杜绝跨窗误操作，nil 时优雅降级或隐藏）。
	OnOpenFile     func(sessionID, path string)   // 点击目标文件或改动文件时打开/预览该文件
	OnRetryStep    func(sessionID, stepID string) // 失败节点内联 Retry 回调
	OnSkipStep     func(sessionID, stepID string) // 失败节点内联 Skip 回调
	OnKeepPlanning func(sessionID string)         // 草案态快捷触发 Keep planning AI Review
	OnApprovePlan  func(sessionID string)         // 草案态快捷触发 Approve plan 批准执行
	OnOpenTask     func(sessionID, taskID string) // 点击执行记录子任务条目时直达只读/详情任务定位
}

// Host 嵌入 Deps 依赖契约，并按 tabID 自治持有计划标签私有运行态（主线程独占，零锁）。
type Host struct {
	Deps

	plans *statewf.UnifiedPlanManager
	tabs  map[int]*TabState
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

type view struct {
	app  *state.App
	host *Host
}

func newView(a *state.App, h *Host) *view {
	host := h.orEmpty()
	if a != nil {
		a.AgentRuntime.Workflow.EnsureInit()
		host.plans = a.AgentRuntime.Workflow.Plans
	}
	return &view{app: a, host: host}
}

func (a *view) hasOpenFileHandler() bool {
	return a != nil && a.host != nil && a.host.OnOpenFile != nil
}

func (a *view) openPlanFile(sid, path string) {
	if a == nil || a.host == nil || a.host.OnOpenFile == nil {
		return
	}
	a.host.OnOpenFile(strings.TrimSpace(sid), path)
}

func (a *view) retryPlanStep(sid, stepID string) {
	if a == nil || a.host == nil || a.host.OnRetryStep == nil {
		return
	}
	a.host.OnRetryStep(strings.TrimSpace(sid), stepID)
}

func (a *view) skipPlanStep(sid, stepID string) {
	if a == nil || a.host == nil || a.host.OnSkipStep == nil {
		return
	}
	a.host.OnSkipStep(strings.TrimSpace(sid), stepID)
}

func (a *view) keepPlanning(sid string) {
	if a == nil || a.host == nil || a.host.OnKeepPlanning == nil {
		return
	}
	a.host.OnKeepPlanning(strings.TrimSpace(sid))
}

func (a *view) approvePlan(sid string) {
	if a == nil || a.host == nil || a.host.OnApprovePlan == nil {
		return
	}
	a.host.OnApprovePlan(strings.TrimSpace(sid))
}

func (a *view) hasOpenTaskHandler() bool {
	return a != nil && a.host != nil && a.host.OnOpenTask != nil
}

func (a *view) openPlanTask(sid, target string) {
	cleanTarget := strings.TrimSpace(target)
	if a == nil || a.host == nil || cleanTarget == "" || a.host.OnOpenTask == nil {
		return
	}
	a.host.OnOpenTask(strings.TrimSpace(sid), cleanTarget)
}

func (a *view) notifyPersistNeeded(tabID int) {
	if a != nil && a.host != nil && a.host.OnPersistNeeded != nil && tabID > 0 {
		a.host.OnPersistNeeded(tabID)
	}
}

func (a *view) notifyPopoutWindows() {
	if a != nil {
		a.app.NotifyPopoutWindows()
	}
}

// OpenPlanPanel 打开或复用隐藏的右侧「计划面板」标签页（不列入开始页或「+」面板菜单）。
func OpenPlanPanel(a *state.App, h *Host, sessionID, reqID, title, filePath, md string) {
	newView(a, h).openPlanPanel(sessionID, reqID, title, filePath, md)
}

// BuildPlanPane 渲染右侧「计划面板」：根据 TabState.ViewMode 精准路由统一计划节点详情或只读 Markdown/源码查看器。
func BuildPlanPane(a *state.App, h *Host, ref statewf.PanelTabRef) {
	newView(a, h).buildPlanPane(ref)
}
