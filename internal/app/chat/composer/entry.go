// entry.go 定义 composer 原子业务包的控制器视图壳与对外公开入口。
package composer

import (
	"path/filepath"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/modelmenu"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/commands"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

type view struct {
	*state.App
	host *Host
}

func newView(a *state.App, h *Host) *view { return &view{App: a, host: h.orEmpty()} }

// paneComposer 统一绑定单个窗格（或单屏兼容主窗格）的输入草稿、补全态与元素引用视图。
type paneComposer struct {
	app                     *state.App
	cp                      *pane.ChatPane
	isLegacy                bool
	draft                   *pane.ComposerDraftState
	ac                      *pane.ComposerAutocompleteState
	histCursor              *int
	paneEl, compEl, inputEl *ui.Element
}

func (pc paneComposer) sid() string {
	if pc.cp != nil && pc.cp.SessionID != "" {
		return pc.cp.SessionID
	}
	if pc.isLegacy && pc.app != nil {
		return pc.app.CurrentID
	}
	return ""
}
func (pc paneComposer) cwd() string {
	if pc.app == nil {
		return ""
	}
	return pc.app.SessionCWD(pc.sid())
}
func (pc paneComposer) scoped(name string) string {
	if pc.cp != nil {
		return pc.cp.ScopedKey(name)
	}
	return name
}
func composerLivePlaceholderFor(m locales.Messages, running bool, cp *pane.ChatPane, cardW float32) string {
	if running && (cp == nil || !cp.Child.SteerMode) && cardW > 0 && cardW < 460 {
		return "正在生成…（Enter 插话 · Esc 停止）"
	}
	return composerPlaceholderFor(m, running, cp)
}
func (a *view) composerBinding(cp *pane.ChatPane) paneComposer {
	if cp == nil {
		cp = a.ActivePane()
	}
	if cp == nil {
		cp = pane.NewChatPane(pane.PrimaryID, pane.ModeFull)
	}
	if a.IsLegacyPrimaryPane(cp) {
		return paneComposer{
			app:        a.App,
			cp:         cp,
			isLegacy:   true,
			draft:      &a.Composer.ComposerDraftState,
			ac:         &a.Composer.Ac,
			histCursor: &a.Composer.InputHistoryCursor,
			paneEl:     &a.ChatPaneHandle,
			compEl:     &a.Composer.ComposerHandle,
			inputEl:    &a.Composer.InputHandle,
		}
	}
	return paneComposer{
		app:        a.App,
		cp:         cp,
		draft:      &cp.Composer.ComposerDraftState,
		ac:         &cp.Composer.Ac,
		histCursor: &cp.Composer.InputHistoryCursor,
		paneEl:     &cp.PaneHandle,
		compEl:     &cp.Composer.ComposerHandle,
		inputEl:    &cp.Composer.InputHandle,
	}
}

// syncDraftCrossWindow 根据窗格归属执行主窗与独立会话窗的双向草稿同步。
func (a *view) syncDraftCrossWindow(pc paneComposer) {
	sid := pc.sid()
	if sid == "" {
		return
	}
	if pc.cp.IsPopout() {
		if a.host.SyncSessionWindowDraft != nil {
			a.host.SyncSessionWindowDraft(sid)
			a.Signals.Notify(kit.DomainComposer)
		}
		return
	}
	if a.host.PushDraftToSessionWindow != nil {
		a.host.PushDraftToSessionWindow(sid, pc.draft.Input)
		if sw := a.Panels.SessionWindows[sid]; sw != nil && !sw.Closing {
			a.Signals.Notify(kit.DomainComposer)
		}
	}
}
func (a *view) openAttachmentsDialogFor(pc paneComposer) {
	if a.host.AddAttachmentsFromDialogFor != nil {
		a.host.AddAttachmentsFromDialogFor(pc.cp)
	} else if a.host.AddAttachmentsFromDialog != nil {
		a.host.AddAttachmentsFromDialog()
	}
}
func (a *view) tryPasteClipboardImageFor(pc paneComposer) bool {
	if a.host.TryPasteClipboardImageFor != nil {
		return a.host.TryPasteClipboardImageFor(pc.cp)
	}
	if a.host.TryPasteClipboardImage != nil {
		return a.host.TryPasteClipboardImage()
	}
	return false
}

func (a *view) hasModelForPane(pc paneComposer) bool {
	if pc.isLegacy {
		_, ok := a.ActiveModel()
		return ok
	}
	_, ok := modelmenu.ModelForPane(a.App, a.host.ModelMenu, pc.cp)
	return ok
}

func (a *view) submitComposerForPane(pc paneComposer, targetView *state.SessionView, later bool) {
	sid := pc.sid()
	if a.guardUnsupportedCompactFor(sid, pc.draft.Input) {
		return
	}
	if pc.cp.IsPopout() {
		if a.host.SubmitPopoutComposer != nil {
			a.host.SubmitPopoutComposer(sid, pc.draft.Input, later, func(s string) { pc.draft.ComposerField.SetMarkdown(s, &pc.draft.Input) })
		}
		return
	}
	if !pc.cp.IsChild() {
		if a.Composer.Panes.IsSplit() && pc.cp != nil && a.Composer.Panes.ActiveID != pc.cp.ID {
			a.Composer.Panes.SetActive(pc.cp.ID)
			a.CurrentID = pc.cp.SessionID
		}
		if a.host.SubmitComposer != nil {
			if pc.draft.ComposerLastCentered && (strings.TrimSpace(pc.draft.Input) != "" || len(pc.draft.Attachments) > 0 || len(pc.draft.Quotes) > 0) {
				pc.draft.ComposerFlightPending = true
			}
			a.host.SubmitComposer(pc.draft.Input, later, func(s string) { pc.draft.ComposerField.SetMarkdown(s, &pc.draft.Input) })
		}
		return
	}
	raw := pc.draft.Input
	if pc.cp.Child.ComposerDisabled || (strings.TrimSpace(raw) == "" && len(pc.draft.Attachments) == 0 && len(pc.draft.Quotes) == 0) || pc.draft.HasLoadingAttachments() {
		return
	}
	clearDraft := func() {
		pc.draft.ComposerField.SetMarkdown("", &pc.draft.Input)
		pc.draft.Attachments, pc.draft.Quotes, pc.draft.QuotePreviewID = nil, nil, ""
		pc.draft.AttachmentChips.Reset()
		pc.draft.QuoteChips.Reset()
		pc.ac.Open, pc.ac.Items, pc.ac.SlashWasActive = false, nil, false
		*pc.histCursor, pc.draft.InputHistoryBackup = -1, ""
		a.Signals.Notify(kit.DomainComposer, kit.DomainOverlays)
	}
	if inv, ok := commands.ParseInvocation(strings.TrimSpace(raw)); ok && a.RT != nil && a.RT.Plugins != nil {
		if (inv.Trigger == '/' && a.RT.Plugins.ExecuteSlashCommand(sid, inv.Name, inv.Rest)) || (inv.Trigger == '$' && ExecutePluginDollarCommand(a.App, sid, inv.Name, inv.Rest)) {
			clearDraft()
			return
		}
	}
	if targetView == nil || targetView.Loading || targetView.Compacting || targetView.Disposed || targetView.Truncating {
		return
	}
	hasModel := len(a.Models) > 0
	if !hasModel && sid != "" {
		_, hasModel = modelmenu.ModelForSession(a.App, a.host.ModelMenu, sid)
	}
	if !hasModel || (pc.cp.Child.SteerMode && targetView.Cancel == nil) {
		return
	}
	atts, qs := append([]state.PendingAttachment(nil), pc.draft.Attachments...), append([]state.DraftQuote(nil), pc.draft.Quotes...)
	clearDraft()
	if a.host.SendMessageToViewWithDelivery != nil {
		deliver := commands.Delivery("")
		if pc.cp.Child.SteerMode {
			deliver, later = commands.DeliverySteer, false
		}
		a.host.SendMessageToViewWithDelivery(targetView, false, raw, atts, qs, deliver, later)
	}
}

// ApplyScannedLocalExtensions 将后台扫描得到的本地命令与技能写回当前上下文缓存。
func ApplyScannedLocalExtensions(a *state.App, extKey string, cmds []commands.DiskCommand, skills []state.LocalSkill) {
	newView(a, nil).applyScannedLocalExtensions(extKey, cmds, skills)
}

// ApplySessionProjectForClear 在 /clear 新建会话时继承原会话的项目归属。
func ApplySessionProjectForClear(a *state.App, sessionID string) {
	newView(a, nil).applySessionProjectForClear(sessionID)
}
func BuildAutocompleteItems(a *state.App, h *Host, m locales.Messages, trig state.ComposerTrigger, now time.Time) []state.AcItem {
	v := newView(a, h)
	return v.buildAutocompleteItemsFor(v.composerBinding(a.ActivePane()), m, trig, now)
}
func BuildComposer(a *state.App, h *Host, centered bool) {
	newView(a, h).buildComposerFor(centered, a.ActivePane())
}

// BuildComposerFor 为指定 ChatPane 渲染会话与键隔离的底部输入框卡片（含插件扩展槽与子窗格精简）。
func BuildComposerFor(a *state.App, h *Host, cp *pane.ChatPane) {
	newView(a, h).buildComposerFor(false, cp)
}

// BuildComposerCenteredFor 为指定 ChatPane 渲染居中欢迎页或底部停靠形态的输入框卡片。
func BuildComposerCenteredFor(a *state.App, h *Host, centered bool, cp *pane.ChatPane) {
	newView(a, h).buildComposerFor(centered, cp)
}
func BuildComposerAutocompletePopover(a *state.App, h *Host) {
	newView(a, h).buildComposerAutocompletePopover()
}
func CaptureComposerExpandSnapshot(a *state.App, raw string) (ComposerExpandSnapshot, bool) {
	return newView(a, nil).captureComposerExpandSnapshotForSession(a.CurrentID, raw)
}
func ClearComposerDraft(a *state.App, h *Host, setText func(string)) {
	newView(a, h).clearComposerDraft(setText)
}

// ClearComposerTextOnly 仅清空输入框文本与自动补全态，保留附件与引用。
func ClearComposerTextOnly(a *state.App, h *Host, setText func(string)) {
	newView(a, h).clearComposerTextOnly(setText)
}
func CurrentContextUsage(a *state.App, h *Host) (state.ContextUsageInfo, bool) {
	return newView(a, h).currentContextUsage()
}

// ContextUsageForSession 返回指定会话的上下文窗口用量与多色分段明细（供主窗与独立窗复用）。
func ContextUsageForSession(a *state.App, h *Host, sessionID string) (state.ContextUsageInfo, bool) {
	return newView(a, h).contextUsageForSession(sessionID)
}
func EnsureLocalExtensionsLoaded(a *state.App, h *Host) { newView(a, h).ensureLocalExtensionsLoaded() }
func EnsureWorkspaceFilesLoaded(a *state.App, h *Host)  { newView(a, h).ensureWorkspaceFilesLoaded() }

// ExecuteBuiltinClear 处理内置 /clear 命令（新建空白会话并继承当前项目）。
func ExecuteBuiltinClear(a *state.App, h *Host, rest string, setText func(string)) bool {
	return newView(a, h).executeBuiltinClear(rest, setText)
}

// ExecuteBuiltinManage 处理内置 /commands 命令（打开设置 › 命令管理页）。
func ExecuteBuiltinManage(a *state.App, h *Host, rest string, setText func(string)) bool {
	return newView(a, h).executeBuiltinManage(rest, setText)
}

// ExpandComposerForSessionAsync 为指定会话异步（或无 I/O 时同步）现读展开斜杠命令与引用。
func ExpandComposerForSessionAsync(
	a *state.App,
	sessionID, raw string,
	onDone func(text string, deliver commands.Delivery, errMsg string),
) (syncText string, syncDeliver commands.Delivery, syncErr string, async bool) {
	return newView(a, nil).expandComposerForSessionAsync(sessionID, raw, onDone)
}
func ExpandComposerText(a *state.App, h *Host, raw string) (expanded string, handled bool) {
	return newView(a, h).expandComposerText(raw)
}

// FinishAsyncComposerSend 在主窗口异步命令展开完成后精准解除发起端 Expanding 并校验完整草稿后发送。
func FinishAsyncComposerSend(
	a *state.App,
	h *Host,
	originAc *state.ComposerAutocompleteState,
	extKey, targetID string,
	targetView *state.SessionView,
	initialInput string,
	atts []state.PendingAttachment,
	qs []state.DraftQuote,
	later bool,
	res ComposerExpandResult,
) {
	newView(a, h).finishAsyncComposerSend(originAc, extKey, targetID, targetView, initialInput, atts, qs, later, res)
}

// HandleAutocompleteKey 处理主输入框激活时的自动补全键盘导航与确认事件。
func HandleAutocompleteKey(a *state.App, h *Host, key ui.Key, mods ui.Modifiers) bool {
	return newView(a, h).handleAutocompleteKeyFor(newView(a, h).composerBinding(a.ActivePane()), key, mods)
}

// ApplyAutocompleteFromClick 将点击选中的自动补全项应用到输入框或直接执行内置命令。
func ApplyAutocompleteFromClick(a *state.App, h *Host, item state.AcItem) {
	v := newView(a, h)
	v.applyAutocompleteFromClickFor(v.composerBinding(state.AnchorPane(a)), item)
}

// ActiveCommandArgHint 返回当前输入斜杠命令的参数提示（名称、提示文案与是否命中）。
func ActiveCommandArgHint(a *state.App, h *Host, m locales.Messages) (string, string, bool) {
	v := newView(a, h)
	return v.activeCommandArgHintFor(m, v.composerBinding(a.ActivePane()))
}
func InvalidateAutocompleteCaches(a *state.App) {
	newView(a, nil).invalidateAutocompleteCaches()
}

// RefreshLocalExtensions 刷新当前工作区与全局目录的自定义命令与技能缓存。
func RefreshLocalExtensions(a *state.App, h *Host, force bool) {
	newView(a, h).refreshLocalExtensions(force)
}

// ApplyCompletionInsert 替换输入框中的补全区间并返回新文本与光标位置。
func ApplyCompletionInsert(text string, startRune, endRune int, baseInsert string) (next string, cursorRunes int) {
	return applyCompletionInsert(text, startRune, endRune, baseInsert)
}

// AttachPendingAttachments 为新追加的一批附件编号并在主输入框光标处落下内联芯片。
func AttachPendingAttachments(a *state.App, h *Host, added []state.PendingAttachment, locale string) {
	newView(a, h).attachPendingAttachmentsFor(a.ActivePane(), added, locale)
}

// AttachPendingAttachmentsFor 为指定 ChatPane 追加附件编号并在光标处落下内联芯片。
func AttachPendingAttachmentsFor(a *state.App, h *Host, cp *pane.ChatPane, added []state.PendingAttachment, locale string) {
	newView(a, h).attachPendingAttachmentsFor(cp, added, locale)
}

// OpenSentAttachmentTarget 执行已发消息内联附件芯片的左键打开或预览动作（默认当前会话工作区）。
func OpenSentAttachmentTarget(a *state.App, h *Host, target kit.SentAttachment, onPreviewImage func()) {
	newView(a, h).openSentAttachmentTargetFor(a.CurrentID, target, onPreviewImage)
}

// OpenSentAttachmentTargetFor 执行指定会话已发消息内联附件芯片的左键打开或预览动作。
func OpenSentAttachmentTargetFor(a *state.App, h *Host, sessionID string, target kit.SentAttachment, onPreviewImage func()) {
	newView(a, h).openSentAttachmentTargetFor(sessionID, target, onPreviewImage)
}

// BuildSentAttachmentContextMenu 构建已发消息附件芯片的只读右键菜单（与输入框同源，无剪切/移除项）。
func BuildSentAttachmentContextMenu(a *state.App, h *Host, target kit.SentAttachment, onPreviewImage func(), menu *ui.Menu) {
	newView(a, h).buildSentAttachmentContextMenu(target, onPreviewImage, nil, menu)
}
func palInk(r ui.Reader[theme.Palette]) func() s.Color {
	return theme.ColorOf(r, func(p theme.Palette) s.Color { return p.Ink })
}
func palMuted(r ui.Reader[theme.Palette]) func() s.Color {
	return theme.ColorOf(r, func(p theme.Palette) s.Color { return p.InkMuted })
}
func palFaint(r ui.Reader[theme.Palette]) func() s.Color {
	return theme.ColorOf(r, func(p theme.Palette) s.Color { return p.InkFaint })
}
func palIcon(r ui.Reader[theme.Palette]) func() s.Color {
	return theme.ColorOf(r, func(p theme.Palette) s.Color { return p.Icon })
}
func palIconMuted(r ui.Reader[theme.Palette]) func() s.Color {
	return theme.ColorOf(r, func(p theme.Palette) s.Color { return p.IconMuted })
}
func palAccent(r ui.Reader[theme.Palette]) func() s.Color {
	return theme.ColorOf(r, func(p theme.Palette) s.Color { return p.Accent })
}
func (a *view) reducedReader(r ui.Reader[theme.Palette]) func() bool {
	pr := theme.ReducedOf(r)
	return func() bool { return a.ReduceMotion() || pr() }
}
func (a *view) composerSessionRole(pc paneComposer) (isSubsession, isSidechat bool) {
	if sid := pc.sid(); sid != "" {
		if sum, ok := a.FindSession(sid); ok {
			return sum.SessionKind() != session.SessionKindTop || (pc.cp != nil && pc.cp.IsChild()), strings.TrimSpace(sum.Owner) == "plume.side-chat"
		}
	}
	if pc.cp != nil && pc.cp.IsChild() {
		return true, strings.HasPrefix(strings.ToLower(pc.cp.ID), "sidechat")
	}
	return false, false
}

func (a *view) isPathInWorkspaceFor(sid, target string) bool {
	if target == "" {
		return false
	}
	if cwd := a.SessionCWD(sid); cwd != "" && pathWithinDir(target, cwd) {
		return true
	}
	if proj := a.ProjectForSession(sid); proj != nil {
		for _, extra := range proj.ExtraFolders() {
			if pathWithinDir(target, extra) {
				return true
			}
		}
	}
	return false
}
func composerDraftMatches(d *pane.ComposerDraftState, wantText string, wantAtts []state.PendingAttachment, wantQuotes []state.DraftQuote) bool {
	curText := d.Input
	if d.PendingDraftSet {
		curText = d.PendingDraft
	}
	if curText != wantText || !slices.Equal(d.Attachments, wantAtts) || len(d.Quotes) != len(wantQuotes) {
		return false
	}
	for i := range wantQuotes {
		if d.Quotes[i].Id != wantQuotes[i].Id || d.Quotes[i].Text != wantQuotes[i].Text || d.Quotes[i].From != wantQuotes[i].From {
			return false
		}
	}
	return true
}
func pathWithinDir(target, dir string) bool {
	absDir, err1 := filepath.Abs(dir)
	absTarget, err2 := filepath.Abs(target)
	if err1 != nil || err2 != nil {
		return false
	}
	if real, err := filepath.EvalSymlinks(absDir); err == nil && real != "" {
		absDir = real
	}
	if real, err := filepath.EvalSymlinks(absTarget); err == nil && real != "" {
		absTarget = real
	}
	rel, err := filepath.Rel(filepath.Clean(absDir), filepath.Clean(absTarget))
	return err == nil && (rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))))
}
