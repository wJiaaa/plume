// environment_knowledge.go 把环境卡片「规范」「记忆」两行接到 knowledge 弹窗，并在归属窗口的浮层区挂载弹窗。
package overlays

import (
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"

	envreg "plume/internal/app/desktop/overlays/environment"
	"plume/internal/app/desktop/overlays/knowledge"
	"plume/internal/app/state"
	envview "plume/internal/app/state/environment"
)

func (h *Host) knowledgeController() *knowledge.Controller {
	if h.knowledge == nil {
		h.knowledge = &knowledge.Controller{}
	}
	return h.knowledge
}

// WatchKnowledgeDialog 响应式报告指定窗口是否打开了规范或记忆弹窗，供模态门控统一查询。
func WatchKnowledgeDialog(h *Host, windowID string) bool {
	return h != nil && h.knowledgeController().Watch(windowID).Kind != knowledge.KindNone
}

func (a *view) populateKnowledgeCtx(ctx *envreg.ProviderContext, sid string, host envview.Host) {
	win := a.app.CurrentWindow()
	cwd := ""
	if host.HasProject {
		cwd = strings.TrimSpace(host.CWD)
	}
	open := func(kind knowledge.Kind) func() {
		return func() {
			name := filepath.Base(cwd)
			if p := a.app.ProjectForSession(sid); p != nil && strings.TrimSpace(p.Name) != "" {
				name = p.Name
			}
			a.host.knowledgeController().Open(knowledge.Target{Kind: kind, WindowID: win.WindowID, CWD: cwd, ProjectName: name})
		}
	}
	if a.app.RT == nil {
		return
	}
	ctx.OnOpenRules = open(knowledge.KindRules)
	if a.app.RT.Ext != nil && a.app.RT.Ext.ExtBundle != nil && a.app.RT.Ext.ExtBundle.Memory != nil {
		ctx.OnOpenMemory = open(knowledge.KindMemory)
	}
}

func (a *view) knowledgeHost(fromPopout bool) knowledge.Host {
	jump := func(open func()) func() {
		return func() {
			if open != nil {
				open()
				a.focusMainWindowIf(fromPopout)
			}
		}
	}
	h := knowledge.Host{
		GlobalRules: func() string {
			text, _ := a.app.Prefs.ResolvedPersonalization()
			return text
		},
		SaveGlobalRules:    a.host.SaveGlobalInstructions,
		OpenGlobalRules:    jump(a.host.OpenPersonalizationSettings),
		OpenMemorySettings: jump(a.host.OpenMemorySettings),
	}
	if rt := a.app.RT; rt != nil {
		if rt.Data != nil {
			h.DataDir = rt.Data.DataDir
		}
		h.Spawn = rt.Spawn
		if rt.Ext != nil && rt.Ext.ExtBundle != nil {
			h.Store = rt.Ext.ExtBundle.Memory
		}
	}
	return h
}

func (a *view) buildKnowledgeDialogs(win *state.WindowScope) {
	fromPopout := ui.Untrack(func() bool { return a.app.WindowPopout() != nil })
	knowledge.Build(a.host.knowledgeController(), win.WindowID, func() knowledge.Host { return a.knowledgeHost(fromPopout) })
}
