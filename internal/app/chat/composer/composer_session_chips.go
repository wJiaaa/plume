// composer_session_chips.go 实现输入框 @session:<id> 历史会话引用内联芯片的构造、实时芯片化、标题联动与交互菜单。
package composer

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/richinput"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func makeInlineSessionChip(sessionID, title string) richinput.InlineChip {
	return richinput.InlineChip{
		ID:           pane.SessionChipID(sessionID),
		Label:        title,
		RawToken:     "@session:" + sessionID,
		CopyText:     "@session:" + sessionID,
		Icon:         icons.MessagesSquare,
		IconColor:    func(cur theme.Palette) s.Color { return cur.Accent },
		TruncateTail: true,
	}
}

func (a *view) resolveSessionChipTitle(sessionID string, m locales.Messages) (string, bool) {
	if a == nil || a.app == nil || sessionID == "" {
		return "", false
	}
	sum, ok := a.app.FindSession(sessionID)
	if !ok || sum.SessionKind() == session.SessionKindChild {
		return "", false
	}
	if title := strings.TrimSpace(sum.Title); title != "" {
		return title, true
	}
	return m.TrayNewSessionFallback(), true
}

func (a *view) collectDraftSessionRefIDs(draft *pane.ComposerDraftState) []string {
	if draft == nil {
		return nil
	}
	hasInput := strings.Contains(draft.Input, "@session:")
	hasPending := strings.Contains(draft.PendingDraft, "@session:")
	present := draft.ComposerField.PresentChipIDs()
	if !hasInput && !hasPending && len(present) == 0 {
		return nil
	}
	var ids []string
	var seen map[string]bool
	add := func(sid string) {
		if sid == "" {
			return
		}
		if seen == nil {
			seen = make(map[string]bool, 4)
		}
		if seen[sid] {
			return
		}
		seen[sid] = true
		ids = append(ids, sid)
	}
	if hasInput {
		for _, sid := range kit.ExtractSessionMentionIDs(draft.Input) {
			add(sid)
		}
	}
	if hasPending {
		for _, sid := range kit.ExtractSessionMentionIDs(draft.PendingDraft) {
			add(sid)
		}
	}
	for _, cid := range present {
		if sid, ok := pane.ParseSessionChipID(cid); ok {
			add(sid)
		}
	}
	return ids
}

func (a *view) buildInlineSessionChipsFor(draft *pane.ComposerDraftState, m locales.Messages) []richinput.InlineChip {
	ids := a.collectDraftSessionRefIDs(draft)
	if len(ids) == 0 {
		return nil
	}
	chips := make([]richinput.InlineChip, 0, len(ids))
	for _, sid := range ids {
		title, ok := a.resolveSessionChipTitle(sid, m)
		if !ok {
			continue
		}
		chips = append(chips, makeInlineSessionChip(sid, title))
	}
	return chips
}

func (a *view) sessionChipsSignatureFor(draft *pane.ComposerDraftState, m locales.Messages) uint64 {
	ids := a.collectDraftSessionRefIDs(draft)
	if len(ids) == 0 {
		return 0
	}
	var sig uint64 = 14695981039346656037
	for _, sid := range ids {
		title, ok := a.resolveSessionChipTitle(sid, m)
		if !ok {
			continue
		}
		sig = kit.FnvMixString(kit.FnvMixString(sig, sid), title)
	}
	return sig
}

func (a *view) materializeRawSessionChipsFor(pc paneComposer, cardW float32, loc string) bool {
	if pc.draft == nil || !strings.Contains(pc.draft.Input, "@session:") {
		return false
	}
	chips := a.buildInlineSessionChipsFor(pc.draft, locales.In(loc))
	if len(chips) == 0 {
		return false
	}
	availW, fs, lh := a.composerChipMetrics(cardW)
	return pc.draft.ComposerField.MaterializeRawTokenChipsInDoc(chips, availW, fs, lh, &pc.draft.Input)
}

func (a *view) openSessionChipTargetFor(sessionID string) {
	if sessionID == "" || a.host.SessionActions == nil {
		return
	}
	a.host.SessionActions.OpenSession(sessionID)
}

func (a *view) removeSessionChipFor(pc paneComposer, sessionID string) {
	if pc.draft == nil || sessionID == "" {
		return
	}
	if !pc.draft.ComposerField.RemoveChipsByID(pane.SessionChipID(sessionID), &pc.draft.Input) {
		return
	}
	a.syncDraftCrossWindow(pc)
	a.app.Signals.Notify(kit.DomainComposer, kit.DomainOverlays)
}

func (a *view) renderSessionChipMenuFor(pc paneComposer, sessionID string, closeMenu func()) {
	c := ui.Current()
	m := locales.In(ui.Untrack(c.Locale))
	add := func(key, title string, danger bool, run func()) {
		overlay.MenuItem(overlay.MenuItemSpec{
			Key: key, Title: title, Danger: danger,
			OnClick: func() {
				closeMenu()
				run()
			},
		})
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
		if a.host.SessionActions != nil {
			add("sess-open", m.ChatAttachmentMenuOpen(), false, func() {
				a.openSessionChipTargetFor(sessionID)
			})
			overlay.MenuSeparator()
		}
		add("sess-rm", m.CommonRemove(), true, func() {
			a.removeSessionChipFor(pc, sessionID)
		})
	})
}
