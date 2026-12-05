// agent_handoff.go 实现「询问 Agent」与「让 Agent 审查」协作流：匹配本地项目或建仅含 PR.md 的临时目录、保留原有草稿填入参数需用户手动发送。
package pullrequests

import (
	"context"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/vcs/pullrequests"
	"plume/internal/plugin/builtin/vcs/pullrequests/forge"
)

// handoffPRToAgent 为「询问 Agent」或「让 Agent 审查」准备上下文目录并回填聊天草稿（绝不自动发送）。
func (p *Plugin) handoffPRToAgent(c *ui.Context, m locales.Messages, pr forge.PRSummary, detail *forge.PRDetail, isReview bool) {
	if p == nil || p.app == nil {
		return
	}

	projects := make([]domain.LocalProjectRef, 0, len(p.app.Projects))
	for _, proj := range p.app.Projects {
		projects = append(projects, domain.LocalProjectRef{
			ID:   proj.ID,
			Name: proj.Name,
			Path: proj.Path,
		})
	}

	prepare := func() {
		matchedProj, matched := domain.MatchLocalProject(p.activeCtx(), projects, pr)
		mdPath := ""
		if !matched {
			var err error
			_, mdPath, err = domain.EnsurePRWorkspace(p.resolveDataDir(nil), pr, detail)
			if err != nil {
				p.notifyToast(err.Error(), true)
				return
			}
		}

		var addition string
		if isReview {
			addition = domain.BuildReviewAgentDraft(pr, matched, mdPath)
		} else {
			addition = domain.BuildAskAgentDraft(pr, matched, mdPath)
		}

		p.dispatchUI(func() {
			p.applyHandoffDraftOnUI(c, m, matchedProj.ID, matched, addition)
		})
	}

	if p.app.Update != nil {
		go prepare()
		return
	}
	prepare()
}

func (p *Plugin) applyHandoffDraftOnUI(c *ui.Context, m locales.Messages, matchedProjectID string, matched bool, addition string) {
	a := p.app
	if a == nil {
		return
	}
	// 离开拉取请求页，回到主对话视图。
	a.LeavePluginRailPage()

	// 先保留当前输入框中的既有草稿文本，确保绝不覆盖或丢失用户正在写的内容。
	existing := strings.TrimSpace(a.Input)
	if a.PendingDraftSet && strings.TrimSpace(a.PendingDraft) != "" {
		existing = strings.TrimSpace(a.PendingDraft)
	}

	// 若命中本地已登记项目且当前会话不在该项目下，则在保留草稿前提下切至目标项目新对话。
	if matched && matchedProjectID != "" && a.Bus.NewChatInProject != nil {
		curProj := a.ProjectForSession(a.CurrentID)
		if curProj == nil || curProj.ID != matchedProjectID {
			a.Bus.NewChatInProject(matchedProjectID)
		}
	}

	merged := mergePreservedDraft(existing, addition)
	a.Input = merged
	a.PendingDraft = merged
	a.PendingDraftSet = true
	a.PendingFocusEnd = true
	a.PendingFocus = true

	p.notifyToast(m.PrDraftFilledToast(), false)
	if c != nil {
		c.Invalidate()
	}
	p.requestRepaint()
}

// mergePreservedDraft 将新的 PR 提示文本与用户原有草稿无损合并（原草稿非空时保留在前面）。
func mergePreservedDraft(existing, addition string) string {
	ex := strings.TrimSpace(existing)
	ad := strings.TrimSpace(addition)
	if ex == "" {
		return ad
	}
	if ad == "" {
		return ex
	}
	return ex + "\n\n" + ad
}

func (p *Plugin) resolveDataDir(ctx stateplugins.HostContext) string {
	if ctx != nil {
		if d := strings.TrimSpace(ctx.DataDir()); d != "" {
			return d
		}
	}
	if p.app != nil {
		return strings.TrimSpace(p.app.DataDir)
	}
	return ""
}

func (p *Plugin) activeCtx() context.Context {
	p.mu.RLock()
	ctx := p.runCtx
	p.mu.RUnlock()
	if ctx != nil {
		return ctx
	}
	return context.Background()
}

func (p *Plugin) now() time.Time {
	p.mu.RLock()
	clk := p.clock
	p.mu.RUnlock()
	if clk != nil {
		return clk()
	}
	return time.Now()
}

func (p *Plugin) dispatchUI(fn func()) {
	if fn == nil {
		return
	}
	if p.app != nil && p.app.Update != nil {
		p.app.Update(fn)
		return
	}
	fn()
}

func (p *Plugin) requestRepaint() {
	p.mu.RLock()
	host := p.host
	p.mu.RUnlock()
	if host != nil {
		host.RequestRepaint()
		return
	}
	if p.app != nil && p.app.Update != nil {
		p.app.Update(func() {})
	}
}

func (p *Plugin) notifyToast(text string, isError bool) {
	if strings.TrimSpace(text) == "" {
		return
	}
	p.mu.RLock()
	host := p.host
	p.mu.RUnlock()
	if host != nil {
		host.NotifyToast(text, isError)
		return
	}
	if p.app != nil {
		kind := ""
		if isError {
			kind = "error"
		}
		p.dispatchUI(func() {
			p.app.PushToast(ui.Toast{Title: text, Type: kind})
		})
	}
}

func (p *Plugin) openURL(raw string) {
	u := strings.TrimSpace(raw)
	if u == "" {
		return
	}
	if p.app != nil && p.app.Bus.OpenURL != nil {
		if err := p.app.Bus.OpenURL(u, p.app.CurrentID, false); err != nil {
			p.notifyToast(err.Error(), true)
		}
		return
	}
	if p.app != nil && p.app.OpenExternalURL != nil {
		if err := p.app.OpenExternalURL(u); err != nil {
			p.notifyToast(err.Error(), true)
		}
	}
}
