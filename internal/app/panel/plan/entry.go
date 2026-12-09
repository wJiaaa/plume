// Package plan 实现右侧隐藏「计划面板」（listed: false），支持多计划切换、文档/源码视图切换与等批态划线评论。
package plan

import (
	"log"
	"os"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/theme"
)

// Host 定义计划面板所需的最小跨大域回调契约。
type Host struct {
	ConfigureDocumentMarkdownOptions   func(opts *markdown.Options, p theme.Palette, docDir, docText string)
	NotifyPopoutWindows                func()
	PlumeEditorTheme                   func(p theme.Palette, bg s.Color) *editor.Theme
	ReplyMarkdownTheme                 func(p theme.Palette) *markdown.Theme
	SyncCurrentSessionPanelPersistence func()
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

type view struct {
	*state.App
	host *Host
}

// OpenPlanPanel 打开或复用隐藏的右侧「计划面板」标签页（不列入开始页或「+」面板菜单）。
func OpenPlanPanel(a *state.App, h *Host, sessionID, reqID, title, filePath, md string) {
	(&view{App: a, host: h.orEmpty()}).openPlanPanel(sessionID, reqID, title, filePath, md)
}

// BuildPlanPane 渲染右侧「计划面板」顶栏、文档/源码正文及等批态序号评论区。
func BuildPlanPane(a *state.App, h *Host, tab *state.PanelTab) {
	(&view{App: a, host: h.orEmpty()}).buildPlanPane(tab)
}

func (a *view) openPlanPanel(sessionID, reqID, title, filePath, md string) {
	a.ClosePanelAddMenu()
	plans := collectApprovedPlansCached(a.App, a.Views[sessionID])
	st := &statewf.PlanPanelState{
		SessionID: sessionID,
		RequestID: reqID,
		Title:     title,
		FilePath:  filePath,
		Markdown:  md,
		Plans:     plans,
	}
	a.loadPlanContentIfNeeded(st)
	// 仅复用归属同一会话的已弹出独立计划窗，防止跨会话覆写 OwnerSessionID 导致收回错切或误删关窗。
	for _, pw := range a.Panels.PanelWindows {
		if pw != nil && pw.Tab != nil && pw.Tab.Kind == state.PanelPlan && pw.OwnerSessionID == sessionID {
			pw.Tab.Plan = st
			if pw.Win != nil {
				pw.Win.Update(func() {})
				pw.Win.Focus()
			}
			a.Signals.Notify(kit.DomainPanel)
			return
		}
	}
	a.Panels.PanelOpen = true
	if existing := a.FindPanelTabByKind(state.PanelPlan); existing != nil {
		a.DropActiveStartTab()
		existing.Plan = st
		a.Panels.ActivePanelTabID = existing.Id
		if a.host.SyncCurrentSessionPanelPersistence != nil {
			a.host.SyncCurrentSessionPanelPersistence()
		}
		a.Signals.Notify(kit.DomainPanel)
		return
	}
	a.Panels.NextPanelTabID++
	tab := &state.PanelTab{
		Id:   a.Panels.NextPanelTabID,
		Kind: state.PanelPlan,
		Plan: st,
	}
	a.InsertPanelTab(tab)
	if a.host.SyncCurrentSessionPanelPersistence != nil {
		a.host.SyncCurrentSessionPanelPersistence()
	}
	a.Signals.Notify(kit.DomainPanel)
}

func (a *view) loadPlanContentIfNeeded(st *statewf.PlanPanelState) {
	if st == nil || st.Markdown != "" || st.FilePath == "" {
		return
	}
	path := st.FilePath
	if a.RT == nil || !a.RT.HasDispatch() {
		if raw, err := os.ReadFile(path); err == nil {
			st.Markdown = string(raw)
		} else {
			log.Printf("plume: read plan file %q failed: %v", path, err)
		}
		return
	}
	st.Loading = true
	rt := a.RT
	rt.Spawn(func() {
		raw, err := os.ReadFile(path)
		rt.Dispatch(func() {
			if st.FilePath != path {
				return
			}
			st.Loading = false
			if err != nil {
				log.Printf("plume: async read plan file %q failed: %v", path, err)
				a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
				a.Signals.Notify(kit.DomainPanel)
				if a.host.NotifyPopoutWindows != nil {
					a.host.NotifyPopoutWindows()
				}
				return
			}
			st.Markdown = string(raw)
			a.Signals.Notify(kit.DomainPanel)
			if a.host.NotifyPopoutWindows != nil {
				a.host.NotifyPopoutWindows()
			}
		})
	})
}
