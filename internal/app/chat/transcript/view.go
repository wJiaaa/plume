// view.go 定义 transcript 包的内部视图上下文与入口构造。
package transcript

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/ui/tokens/theme"
)

type view struct {
	app  *state.App
	host *Host
}

func (a *view) matchToolCard(req stateplugins.ToolCardReq) bool {
	if a == nil {
		return false
	}
	if ch := a.host.Cards; ch != nil && ch.MatchToolCard != nil {
		return ch.MatchToolCard(req)
	}
	return false
}

func newView(a *state.App, h *Host) *view {
	return &view{app: a, host: h.orEmpty()}
}

func (a *view) watchDomains(domains ...kit.UIDomain) {
	if a == nil {
		return
	}
	for _, d := range domains {
		_ = a.app.Signals.Watch(d)
	}
}

func (a *view) paneCWD(cp *pane.ChatPane, sv *state.SessionView) string {
	if sid := paneSessionID(cp, sv); sid != "" {
		return a.app.SessionCWD(sid)
	}
	return a.app.CurrentSessionCWD()
}

func (a *view) reducedReader(r ui.Reader[theme.Palette]) func() bool {
	pr := theme.ReducedOf(r)
	return func() bool { return (a != nil && a.app.ReduceMotion()) || pr() }
}

func (a *view) getErrorText() string {
	if a == nil {
		return ""
	}
	return a.app.ErrorText
}

func (a *view) clearErrorText() {
	if a != nil {
		a.app.ErrorText = ""
	}
}

func (a *view) setChatPaneHandle(el ui.Element) {
	if a != nil {
		a.app.ChatPaneHandle = el
	}
}

func (a *view) addQuoteForPane(cp *pane.ChatPane, rawText, from string) {
	if cp == nil {
		cp = a.app.ActivePane()
	}
	if cp == nil || (cp.IsPrimary() && !a.app.Composer.Panes.IsSplit()) {
		if a.host.AddQuote != nil {
			a.host.AddQuote(rawText, from)
			return
		}
		if cp == nil {
			return
		}
	}
	text := strings.TrimSpace(rawText)
	if text == "" {
		return
	}
	comp := cp.EnsureComposer()
	comp.NextQuoteID++
	comp.Quotes = append(comp.Quotes, state.DraftQuote{Id: fmt.Sprintf("%s-q-%d", cp.ID, comp.NextQuoteID), Text: text, From: from, PendingInsert: true})
	if comp.InputHandle.Valid() {
		comp.InputHandle.Focus()
	}
	a.app.Signals.Notify(kit.DomainComposer)
	if cp.IsPopout() && cp.SessionID != "" && a.host.SyncSessionWindowDraft != nil {
		a.host.SyncSessionWindowDraft(cp.SessionID)
	}
}

func (cp *ChildPane) bindVisibilityAndClaim(
	a *state.App,
	entry *childPaneEntry,
	id string,
	chatPane *pane.ChatPane,
	opts ChildPaneOptions,
	canWrite bool,
) {
	entry.regGen++
	gen := entry.regGen
	compRef := &a.Composer
	applyVisible := func(vis bool) {
		effOpts := opts
		if !vis {
			effOpts.ClaimApprovals = false
		}
		cp.syncClaim(a, entry, id, effOpts)
		if vis && canWrite && !opts.Popout {
			a.RegisterVisibleChildPane(chatPane)
			return
		}
		unregisterVisibleChildPane(compRef, chatPane)
	}
	if opts.Visible == nil {
		applyVisible(true)
		if canWrite && !opts.Popout {
			// 因为重渲染会先建新节点再清理旧节点，所以按递增 regGen 守卫 OnCleanup 避免旧回调误删新注册项。
			ui.OnCleanup(func() {
				if entry.regGen == gen {
					unregisterVisibleChildPane(compRef, chatPane)
				}
			})
		}
		return
	}
	applyVisible(ui.Untrack(opts.Visible))
	first := true
	ui.Watch(opts.Visible, func(next, _ bool) {
		if first {
			first = false
			return
		}
		if entry.regGen == gen {
			applyVisible(next)
		}
	})
	ui.OnCleanup(func() {
		if entry.regGen == gen {
			applyVisible(false)
		}
	})
}
