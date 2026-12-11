// assistant.go 管理独立 AI 运维助手隐藏会话（不进主侧栏）、系统提示词注入与「问 AI」脱敏末 200 行上送。
package ssh

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/commands"
	"plume/internal/core/session"
	"plume/internal/infra/redact"
	domain "plume/internal/plugin/builtin/ops/ssh"
)

type sshPromptHook struct {
	p *Plugin
}

func (h sshPromptHook) StaticPromptSections(ctx agent.PromptHookContext) []prompt.Section {
	if h.p == nil || !h.p.isAssistantSession(ctx.SessionID) {
		return nil
	}
	return []prompt.Section{{
		ID: "ssh-ops-assistant-role",
		Text: "You are Plume's dedicated SSH Operations Assistant inside the SSH console. " +
			"Use `ssh_sessions` to inspect active SSH terminals and saved hosts (never ask for or echo passwords). " +
			"Use `ssh_run` to propose a single remote command; EVERY `ssh_run` call requires explicit operator approval and may be edited before running. " +
			"If `ssh_run` returns status `unknown` (timeout, disconnect, or output truncated), NEVER automatically retry—explain the ambiguity and ask the operator to verify first.",
	}}
}

func (h sshPromptHook) DynamicPromptSections(ctx agent.PromptHookContext) []prompt.Section {
	if h.p == nil || !h.p.isAssistantSession(ctx.SessionID) {
		return nil
	}
	pool := h.p.Pool()
	if pool == nil {
		return nil
	}
	snaps := pool.ListSnapshots()
	if len(snaps) == 0 {
		return nil
	}
	var b strings.Builder
	b.WriteString("Currently open SSH sessions:\n")
	for _, snap := range snaps {
		fmt.Fprintf(&b, "- session_id=%s host=%s (%s@%s) connected=%v\n", snap.SessionID, snap.Name, snap.User, snap.Addr, snap.Connected)
	}
	return []prompt.Section{{ID: "ssh-ops-live-sessions", Text: b.String()}}
}

func (p *Plugin) loadAssistantID() string {
	if ptr := p.assistantID.Load(); ptr != nil {
		return *ptr
	}
	return ""
}

func (p *Plugin) storeAssistantID(sid string) {
	if sid == "" {
		p.assistantID.Store(nil)
		return
	}
	cp := sid
	p.assistantID.Store(&cp)
}

func (p *Plugin) clearAssistantIDIf(sid string) {
	for {
		cur := p.assistantID.Load()
		if cur == nil || *cur != sid {
			return
		}
		if p.assistantID.CompareAndSwap(cur, nil) {
			return
		}
	}
}

func (p *Plugin) isAssistantSession(sessionID string) bool {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return false
	}
	if cur := p.loadAssistantID(); cur != "" && cur == sid {
		return true
	}
	// AllowToolForSession 可能在后台 Agent 协程并发调用，严禁无锁遍历主线程切片 p.app.Sessions，
	// 仅允许通过线程安全的 RT.Store.Get 校验归属并缓存至原子指针 p.assistantID。
	if p.app != nil && p.app.RT != nil && p.app.RT.Data != nil && p.app.RT.Data.Store != nil {
		if sum, err := p.app.RT.Data.Store.Get(context.Background(), sid); err == nil && sum.Owner == domain.AssistantOwnerID {
			cp := sid
			p.assistantID.CompareAndSwap(nil, &cp)
			return true
		}
	}
	return false
}

// EnsureAssistantSession 惰性创建或复用本插件专属的独立 AI 运维助手会话（Owner="plume.ssh"，SessionKindStandalone，绝不进主侧栏列表）。
func (p *Plugin) EnsureAssistantSession() string {
	if cur := p.loadAssistantID(); cur != "" {
		return cur
	}
	if p.app != nil {
		for _, sess := range p.app.Sessions {
			if sess.Owner == domain.AssistantOwnerID {
				p.storeAssistantID(sess.ID)
				p.ensureAssistantView(sess.ID)
				return sess.ID
			}
		}
	}

	modelID := ""
	if p.app != nil {
		if m, ok := p.app.ActiveModel(); ok {
			modelID = m.Id
		}
	}
	var created session.Summary
	if p.app != nil && p.app.RT != nil && p.app.RT.Data != nil && p.app.RT.Data.Store != nil {
		sum, err := p.app.RT.Data.Store.CreateWithOptions(context.Background(), session.CreateOptions{
			Owner: domain.AssistantOwnerID,
			Model: modelID,
			Title: "SSH Ops Assistant",
		})
		if err == nil {
			created = sum
		}
	}
	if created.ID == "" {
		now := time.Now().UnixMilli()
		created = session.Summary{
			ID:        fmt.Sprintf("ssh-ops-%d", now),
			Owner:     domain.AssistantOwnerID,
			Model:     modelID,
			Title:     "SSH Ops Assistant",
			CreatedAt: now,
			UpdatedAt: now,
		}
	}
	if p.app != nil {
		p.app.Sessions = append(p.app.Sessions, created)
		p.ensureAssistantView(created.ID)
	}
	p.storeAssistantID(created.ID)
	return created.ID
}

func (p *Plugin) ensureAssistantView(sid string) *state.SessionView {
	if p.app == nil || sid == "" {
		return nil
	}
	if p.app.Views == nil {
		p.app.Views = map[string]*state.SessionView{}
	}
	if v := p.app.Views[sid]; v != nil {
		return v
	}
	v := &state.SessionView{Id: sid}
	p.app.Views[sid] = v
	return v
}

// AskAIFromActiveTerminal 提取当前终端末 200 行（或用户给定选区文本），经 redact.Text 严格脱敏后发往右侧运维助手。
func (p *Plugin) AskAIFromActiveTerminal(selectedOverride string) string {
	tab := p.activeTab()
	raw := strings.TrimSpace(selectedOverride)
	if raw == "" {
		raw = p.captureTerminalTailRedacted(tab, 200)
	}
	if st := p.Store(); st != nil {
		raw = st.RedactHostSecrets(raw)
	}
	sanitized := redact.Text(raw)
	p.setRightOpen(true)
	sid := p.EnsureAssistantSession()

	var promptBuf strings.Builder
	if tab != nil {
		fmt.Fprintf(&promptBuf, "请结合当前 SSH 终端上下文（主机 %s，%s@%s，session_id=%s）帮我分析以下脱敏输出：\n\n",
			tab.Name, tab.User, tab.Addr, tab.SessionID)
	} else {
		promptBuf.WriteString("请帮我分析以下脱敏后的 SSH 终端输出：\n\n")
	}
	if sanitized != "" {
		promptBuf.WriteString("```text\n")
		promptBuf.WriteString(sanitized)
		promptBuf.WriteString("\n```\n")
	}
	msgText := promptBuf.String()

	if p.app != nil && sid != "" {
		v := p.ensureAssistantView(sid)
		if p.shellHost.SendMessageToViewWithDelivery != nil && v != nil {
			p.shellHost.SendMessageToViewWithDelivery(v, false, msgText, nil, nil, commands.DeliveryDefault, false)
		} else if p.childPane != nil {
			if cp := p.childPane.Pane(sshChildPaneID); cp != nil {
				cp.Composer.Input = msgText
				cp.Composer.PendingDraft = msgText
				cp.Composer.PendingDraftSet = true
				if p.app.RT != nil && p.app.RT.HasDispatch() {
					p.app.RT.PostUI(func() { p.app.Signals.Notify(kit.DomainComposer) })
				}
			}
		}
	}
	if p.childPane != nil {
		p.childPane.FocusComposer(sshChildPaneID)
	}
	return sanitized
}

func (p *Plugin) resolveDataDir(ctx stateplugins.HostContext) string {
	if ctx != nil && strings.TrimSpace(ctx.DataDir()) != "" {
		return ctx.DataDir()
	}
	if p.app != nil {
		if p.app.RT != nil && strings.TrimSpace(p.app.RT.Data.DataDir) != "" {
			return p.app.RT.Data.DataDir
		}
		if strings.TrimSpace(p.app.DataDir) != "" {
			return p.app.DataDir
		}
	}
	return "."
}

func (p *Plugin) requestRepaint() {
	if st := p.life.Load(); st != nil && st.host != nil {
		st.host.RequestRepaint()
	}
	if !p.ui.mounted.Load() {
		return
	}
	p.dispatchUI(func() {
		p.notifyApprovals()
		if p.app != nil && p.app.RT != nil && p.app.RT.HasDispatch() {
			p.app.Signals.Notify(kit.DomainPlugins)
		}
	})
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

func (p *Plugin) notifyToast(text string, isError bool) {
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

func clipRunes(str string, maxLen int) string {
	r := []rune(strings.TrimSpace(str))
	if len(r) <= maxLen {
		return string(r)
	}
	return string(r[:maxLen]) + "…"
}
