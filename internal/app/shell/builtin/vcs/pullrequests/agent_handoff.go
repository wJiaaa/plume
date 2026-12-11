// agent_handoff.go 实现「询问 Agent」与「让 Agent 审查」协作流：匹配本地项目或建仅含 PR.md 的临时目录、保留原有草稿填入参数需用户手动发送。
package pullrequests

import (
	"context"
	"net/url"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/vcs/pullrequests"
	"plume/internal/plugin/builtin/vcs/pullrequests/forge"
)

// handoffPRToAgent 为「询问 Agent」或「让 Agent 审查」准备上下文目录并回填聊天草稿（绝不自动发送）。
func (p *Plugin) handoffPRToAgent(m locales.Messages, pr forge.PRSummary, detail *forge.PRDetail, isReview bool) {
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

	dataDir := p.resolveDataDir(nil)
	prepare := func() {
		matchedProj, matched := domain.MatchLocalProject(p.activeCtx(), projects, pr)
		mdPath := ""
		if !matched {
			var err error
			_, mdPath, err = domain.EnsurePRWorkspace(dataDir, pr, detail)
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
			p.applyHandoffDraftOnUI(m, matchedProj.ID, matched, addition)
		})
	}

	if p.app.RT != nil && p.app.RT.HasDispatch() {
		go prepare()
		return
	}
	prepare()
}

func (p *Plugin) applyHandoffDraftOnUI(m locales.Messages, matchedProjectID string, matched bool, addition string) {
	a := p.app
	if a == nil {
		return
	}
	// 离开拉取请求页，回到主对话视图。
	a.LeavePluginRailPage()
	p.syncPageVisibleFromUI()

	// 先保留当前输入框中的既有草稿文本，确保绝不覆盖或丢失用户正在写的内容。
	existing := strings.TrimSpace(a.Composer.Input)
	if a.Composer.PendingDraftSet && strings.TrimSpace(a.Composer.PendingDraft) != "" {
		existing = strings.TrimSpace(a.Composer.PendingDraft)
	}

	// 若命中本地已登记项目且当前会话不在该项目下，则在保留草稿前提下切至目标项目新对话。
	if matched && matchedProjectID != "" && p.shellHost.NewChatInProject != nil {
		curProj := a.ProjectForSession(a.CurrentID)
		if curProj == nil || curProj.ID != matchedProjectID {
			p.shellHost.NewChatInProject(matchedProjectID)
		}
	}

	merged := mergePreservedDraft(existing, addition)
	a.Composer.Input = merged
	a.Composer.PendingDraft = merged
	a.Composer.PendingDraftSet = true
	a.Composer.PendingFocusEnd = true
	a.Composer.PendingFocus = true
	a.Signals.Notify(kit.DomainOverlays, kit.DomainComposer, kit.DomainPlugins)

	p.notifyToast(m.PrDraftFilledToast(), false)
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
	if p.app != nil && p.app.RT != nil {
		if d := strings.TrimSpace(p.app.RT.Data.DataDir); d != "" {
			return d
		}
	}
	return p.dataDir
}

func (p *Plugin) activeCtx() context.Context {
	if st := p.life.Load(); st != nil && st.runCtx != nil {
		return st.runCtx
	}
	return context.Background()
}

func (p *Plugin) now() time.Time {
	if ov := p.overrides.Load(); ov != nil && ov.clock != nil {
		return ov.clock()
	}
	return time.Now()
}

func (p *Plugin) dispatchUI(fn func()) {
	if fn == nil {
		return
	}
	if p.app != nil {
		p.app.RT.PostUI(fn)
		return
	}
	fn()
}

func (p *Plugin) ensureSignals() {
	if p == nil {
		return
	}
	if p.pageRev == nil {
		p.pageRev = ui.NewSignal[uint64](0)
	}
	if p.settingsRev == nil {
		p.settingsRev = ui.NewSignal[uint64](0)
	}
	if p.filterQuerySig == nil {
		p.filterQuerySig = ui.NewSignal(p.filterQuery)
	}
}

func (p *Plugin) bumpPage() {
	if p == nil || p.inBuild || p.pageRev == nil {
		return
	}
	p.pageRev.Set(p.pageRev.Peek() + 1)
}

func (p *Plugin) bumpSettings() {
	if p == nil || p.inBuild || p.settingsRev == nil {
		return
	}
	p.settingsRev.Set(p.settingsRev.Peek() + 1)
}

func (p *Plugin) bumpAll() {
	p.bumpPage()
	p.bumpSettings()
}

func (p *Plugin) requestRepaint() {
	p.bumpAll()
	if p.app != nil && !p.inBuild {
		p.app.Signals.Notify(kit.DomainPlugins, kit.DomainSettings, kit.DomainOverlays)
	}
	if st := p.life.Load(); st != nil && st.host != nil {
		st.host.RequestRepaint()
		return
	}
	if p.app != nil && p.app.RT != nil && !p.inBuild {
		p.app.RT.PostUI(func() {})
	}
}

func (p *Plugin) notifyToast(text string, isError bool) {
	if strings.TrimSpace(text) == "" {
		return
	}
	if st := p.life.Load(); st != nil && st.host != nil {
		st.host.NotifyToast(text, isError)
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

// isSafeExternalHTTPURL 仅放行带合法主机的 http:// 与 https:// 外链，
// 强拦截 file://、smb://、javascript:、UNC 路径（\\server\share、//server/share）与含控制字符的输入。
func isSafeExternalHTTPURL(raw string) bool {
	u := strings.TrimSpace(raw)
	if u == "" || strings.HasPrefix(u, "\\\\") || strings.HasPrefix(u, "//") {
		return false
	}
	for _, r := range u {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	parsed, err := url.Parse(u)
	if err != nil || parsed == nil || parsed.Opaque != "" {
		return false
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return false
	}
	return strings.TrimSpace(parsed.Host) != ""
}

func (p *Plugin) openURL(raw string) {
	u := strings.TrimSpace(raw)
	if u == "" {
		return
	}
	if !isSafeExternalHTTPURL(u) {
		p.notifyToast("已拦截不安全外链：仅允许打开 http:// 或 https:// 链接", true)
		return
	}
	if p.shellHost.OpenURL != nil {
		curID := ""
		if p.app != nil {
			curID = p.app.CurrentID
		}
		if err := p.shellHost.OpenURL(u, curID, false); err != nil {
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
