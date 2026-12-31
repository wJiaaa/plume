// view.go 定义 composer 包的内部视图上下文与入口解包构造。
package composer

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/transcript/cards"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

func (a *view) handlePopoutComposerShortcut(pc paneComposer, key ui.Key, mods ui.Modifiers) bool {
	if pc.cp == nil || !pc.cp.IsPopout() || mods != ui.Cmd {
		return false
	}
	if key == ui.KeyBracketLeft || key == ui.KeyBracketRight {
		// 独立会话窗无主窗历史栈，阻止 Cmd+[/] 越权切换主窗历史或落入缩进。
		return true
	}
	if key == ui.KeyF && !a.app.HasPopoutModalOpen(pc.cp.ID) {
		return a.app.OpenPaneFind(pc.cp)
	}
	return false
}

type view struct {
	app  *state.App
	host *Host
}

func newView(a *state.App, h *Host) *view {
	return &view{app: a, host: h.orEmpty()}
}

func (a *view) reducedReader(r ui.Reader[theme.Palette]) func() bool {
	pr := theme.ReducedOf(r)
	return func() bool { return (a != nil && a.app.ReduceMotion()) || pr() }
}

type auxSessKey struct {
	sv  *state.SessionView
	sid string
}

func (a *view) buildComposerAuxCards(
	pc paneComposer,
	viewKeyMemo *ui.Memo[auxSessKey],
	isChild bool,
	suppressTodo func() bool,
	colWFn func() float32,
	readRed func() bool,
) {
	ui.DynamicOn(viewKeyMemo.Get, func(k auxSessKey) {
		if k.sv == nil {
			return
		}
		if !isChild {
			anim.InlineRelayFade(
				pc.scoped("plan-dock-relay"),
				suppressTodo,
				func() bool { return a.hasDockedPlanForPane(pc.cp, k.sv) },
				readRed,
				func() {
					// 因为 InlineRelayFade 异步挂载子槽时外层 RenderPane 已还原，所以须显式绑定当前窗格。
					win := a.app.CurrentWindow()
					prev := win.RenderPane
					win.RenderPane = pc.cp
					cards.BuildDockedComposerPlanLive(a.app, a.host.Cards, k.sv, suppressTodo)
					win.RenderPane = prev
				},
			)
		}
		anim.InlineRelayFade(
			pc.scoped("todo-inline-relay"),
			suppressTodo,
			func() bool { return cards.HasOpenSessionTodos(a.app, k.sv) },
			readRed,
			func() {
				win := a.app.CurrentWindow()
				prev := win.RenderPane
				win.RenderPane = pc.cp
				cards.BuildInlineTodoCardLive(a.app, a.host.Cards, k.sv, colWFn, suppressTodo)
				win.RenderPane = prev
			},
		)
	})
}

func (a *view) togglePastePreviewFor(pc paneComposer, attID string, rect ui.Rect) {
	if attID == "" {
		return
	}
	win := a.app.WindowForPane(pc.cp)
	ps := win.EnsurePane(pc.cp)
	compSig := pc.cp.EnsureComposer().ComposerSignals()
	if pc.draft.PastePreviewID == attID {
		pc.draft.PastePreviewID = ""
		pc.draft.AttachmentChips.AnchorRect = ui.Rect{}
		pc.draft.AttachmentChips.Version++
		a.clearPaneAnchor(pc.cp)
		compSig.BumpDraft()
		ps.SyncTransientComposerPopovers()
		return
	}
	ps.CloseTransientPopovers()
	pc.draft.PastePreviewID = attID
	pc.draft.AttachmentChips.AnchorRect = rect
	pc.draft.AttachmentChips.Version++
	win.SetAnchorPane(pc.cp)
	compSig.BumpDraft()
	ps.SyncTransientComposerPopovers()
}

func (a *view) unfoldPastedAttachmentFor(locale string, pc paneComposer, cardW float32, attID string) {
	m := locales.In(locale)
	availW, fontSize, lineH := a.composerChipMetrics(cardW)
	unfolded, closedPreview := pc.draft.UnfoldPastedAttachment(attID, m, availW, fontSize, lineH)
	if !unfolded {
		return
	}
	a.syncDraftCrossWindow(pc)
	pc.cp.EnsureComposer().ComposerSignals().BumpDraft()
	if closedPreview {
		a.clearPaneAnchor(pc.cp)
		a.app.WindowForPane(pc.cp).EnsurePane(pc.cp).SyncTransientComposerPopovers()
	}
	if pc.draft.InputHandle.Valid() {
		pc.draft.InputHandle.Focus()
	}
}

func (a *view) renderPastedAttachmentMenuFor(pc paneComposer, cardW float32, att pane.PendingAttachment, closeMenu func()) {
	c := ui.Current()
	add := func(key string, title func() string, danger bool, run func()) {
		overlay.MenuItem(overlay.MenuItemSpec{
			Key: key, Title: title, Danger: danger,
			OnClick: func() {
				if closeMenu != nil {
					closeMenu()
				}
				run()
			},
		})
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
		add("paste-preview", locales.ChatAttachmentMenuPreview, false, func() {
			a.togglePastePreviewFor(pc, att.Id, pc.draft.AttachmentChipRect(att.Id))
		})
		add("paste-unfold", locales.ChatPastedTextUnfold, false, func() {
			a.unfoldPastedAttachmentFor(ui.Untrack(c.Locale), pc, cardW, att.Id)
		})
		add("paste-copy", locales.CommonCopy, false, func() {
			c.WriteClipboard(att.TextBody)
			a.app.PushToast(ui.Toast{Title: ui.Untrack(locales.ChatPastedTextCopiedToast), Type: "success"})
		})
		overlay.MenuSeparator()
		add("paste-remove", locales.CommonRemove, true, func() {
			a.detachAttachmentFor(ui.Untrack(c.Locale), pc, cardW, att.Id)
		})
	})
}

func isSentPastedText(target kit.SentAttachment) bool {
	return target.TextBody != "" && kit.IsPastedTextAttachment(target.Path, target.Kind, target.IsImage, target.IsFolder, target.Bodiless)
}

func (a *view) renderSentPastedAttachmentMenu(target kit.SentAttachment, onPreview, closeMenu func()) {
	c := ui.Current()
	add := func(key string, title func() string, run func()) {
		overlay.MenuItem(overlay.MenuItemSpec{
			Key: key, Title: title,
			OnClick: func() {
				if closeMenu != nil {
					closeMenu()
				}
				run()
			},
		})
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
		if onPreview != nil {
			add("att-preview", locales.ChatAttachmentMenuPreview, onPreview)
		}
		add("att-copy", locales.CommonCopy, func() {
			c.WriteClipboard(target.TextBody)
			a.app.PushToast(ui.Toast{Title: ui.Untrack(locales.ChatPastedTextCopiedToast), Type: "success"})
		})
	})
}

func (a *view) openVideoPreview(m locales.Messages, target kit.SentAttachment) {
	if a.checkSentPathExists(m, target.Label, target.Name, target.Path) {
		a.host.OpenFilePreview(target.Path)
	}
}

func (a *view) openSentAttachmentExternal(m locales.Messages, target kit.SentAttachment) {
	if !a.checkSentPathExists(m, target.Label, target.Name, target.Path) {
		return
	}
	if pref := strings.TrimSpace(a.app.Prefs.PreferredEditor()); !target.IsFolder && pref != "" && pref != kit.PreferredEditorReveal {
		if ed, ok := kit.PreferredEditorFor(pref); ok {
			if err := kit.OpenPathInEditor(ed, target.Path, 0); err != nil {
				a.app.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
			}
			return
		}
	}
	a.app.OpenLocalPath(target.Path)
}
