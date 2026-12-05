// entry.go 定义 composer 原子业务包的控制器视图壳与对外公开入口。
package composer

import (
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/modelmenu"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/commands"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

type view struct {
	*state.App
}

// paneComposer 统一绑定单个窗格（或单屏兼容主窗格）的输入草稿、补全态与锚点句柄视图。
type paneComposer struct {
	cp          *pane.ChatPane
	sid         string
	cwd         string
	isLegacy    bool
	draft       *pane.ComposerDraftState
	ac          *pane.ComposerAutocompleteState
	histCursor  *int
	paneHandle  *ui.Handle
	compHandle  *ui.Handle
	inputHandle *ui.Handle
}

func (pc paneComposer) key(c *ui.Context, name string) *ui.Context {
	if pc.cp != nil {
		return pc.cp.Key(c, name)
	}
	return c.Key(name)
}

func (pc paneComposer) scoped(name string) string {
	if pc.cp != nil {
		return pc.cp.ScopedKey(name)
	}
	return name
}

func (a *view) composerBinding(cp *pane.ChatPane) paneComposer {
	if cp == nil {
		cp = a.ActivePane()
	}
	if cp == nil {
		cp = pane.NewChatPane(pane.PrimaryID, pane.ModeFull)
	}
	sid := cp.SessionID
	cwd := a.SessionCWD(sid)
	if a.IsLegacyPrimaryPane(cp) {
		return paneComposer{
			cp:          cp,
			sid:         sid,
			cwd:         cwd,
			isLegacy:    true,
			draft:       &a.ComposerDraftState,
			ac:          &a.Ac,
			histCursor:  &a.InputHistoryCursor,
			paneHandle:  &a.ChatPaneHandle,
			compHandle:  &a.ComposerHandle,
			inputHandle: &a.InputHandle,
		}
	}
	return paneComposer{
		cp:          cp,
		sid:         sid,
		cwd:         cwd,
		isLegacy:    false,
		draft:       &cp.Composer.ComposerDraftState,
		ac:          &cp.Composer.Ac,
		histCursor:  &cp.Composer.InputHistoryCursor,
		paneHandle:  &cp.PaneHandle,
		compHandle:  &cp.Composer.ComposerHandle,
		inputHandle: &cp.Composer.InputHandle,
	}
}

// syncDraftCrossWindow 根据窗格归属执行主窗与独立会话窗的双向草稿同步。
func (a *view) syncDraftCrossWindow(pc paneComposer) {
	if pc.sid == "" {
		return
	}
	if pc.cp.IsPopout() {
		if a.Bus.SyncSessionWindowDraft != nil {
			a.Bus.SyncSessionWindowDraft(pc.sid)
		}
		return
	}
	if a.Bus.PushDraftToSessionWindow != nil {
		a.Bus.PushDraftToSessionWindow(pc.sid, pc.draft.Input)
	}
}

func (a *view) openAttachmentsDialogFor(pc paneComposer) {
	if a.Bus.AddAttachmentsFromDialogFor != nil {
		a.Bus.AddAttachmentsFromDialogFor(pc.cp)
	} else if a.Bus.AddAttachmentsFromDialog != nil {
		a.Bus.AddAttachmentsFromDialog()
	}
}

func (a *view) tryPasteClipboardImageFor(pc paneComposer) bool {
	if a.Bus.TryPasteClipboardImageFor != nil {
		return a.Bus.TryPasteClipboardImageFor(pc.cp)
	}
	if a.Bus.TryPasteClipboardImage != nil {
		return a.Bus.TryPasteClipboardImage()
	}
	return false
}

func (a *view) hasModelForPane(pc paneComposer) bool {
	if pc.isLegacy {
		_, ok := a.ActiveModel()
		return ok
	}
	_, ok := modelmenu.ModelForPane(a.App, pc.cp)
	return ok
}

func (a *view) submitComposerForPane(pc paneComposer, targetView *state.SessionView, later bool) {
	if pc.cp.IsPopout() {
		if a.Bus.SubmitPopoutComposer != nil {
			a.Bus.SubmitPopoutComposer(pc.sid, pc.draft.Input, later, func(s string) {
				pc.draft.ComposerField.SetMarkdown(s, &pc.draft.Input)
			})
		}
		return
	}
	if !pc.cp.IsChild() {
		if a.Panes.IsSplit() && pc.cp != nil && a.Panes.ActiveID != pc.cp.ID {
			a.Panes.SetActive(pc.cp.ID)
			a.CurrentID = pc.cp.SessionID
		}
		if a.Bus.SubmitComposer != nil {
			a.Bus.SubmitComposer(pc.draft.Input, later, func(s string) {
				pc.draft.ComposerField.SetMarkdown(s, &pc.draft.Input)
			})
		}
		return
	}
	raw := pc.draft.Input
	if strings.TrimSpace(raw) == "" && len(pc.draft.Attachments) == 0 && len(pc.draft.Quotes) == 0 {
		return
	}
	clearDraft := func() {
		pc.draft.ComposerField.SetMarkdown("", &pc.draft.Input)
		pc.draft.Attachments = nil
		pc.draft.AttachmentChips.Reset()
		pc.draft.Quotes = nil
		pc.draft.QuotePreviewID = ""
		pc.ac.Open = false
		pc.ac.Items = nil
		pc.ac.SlashWasActive = false
		*pc.histCursor = -1
		pc.draft.InputHistoryBackup = ""
	}
	// 仅在命中并成功执行已注册插件斜杠命令时短路清草稿；未命中（如绝对路径 /Users/...）须完整校验视图与模型，绝不静默丢草稿。
	if inv, ok := commands.ParseInvocation(strings.TrimSpace(raw)); ok && inv.Trigger == '/' &&
		a.AgentRuntime.Plugins != nil && a.AgentRuntime.Plugins.ExecuteSlashCommand(pc.sid, inv.Name, inv.Rest) {
		clearDraft()
		return
	}
	if targetView == nil || targetView.Loading || targetView.Compacting || targetView.Disposed || targetView.Truncating {
		return
	}
	hasModel := len(a.Models) > 0
	if !hasModel && a.Bus.ModelForSession != nil && pc.sid != "" {
		_, hasModel = a.Bus.ModelForSession(pc.sid)
	}
	if !hasModel {
		return
	}
	atts := append([]state.PendingAttachment(nil), pc.draft.Attachments...)
	qs := append([]state.DraftQuote(nil), pc.draft.Quotes...)
	clearDraft()
	if a.Bus.SendMessageToViewWithDelivery != nil {
		// 子会话绝不允许退化为新建顶层草稿会话（allowCreateDraft=false）。
		a.Bus.SendMessageToViewWithDelivery(targetView, false, raw, atts, qs, "", later)
	}
}

// ApplyScannedLocalExtensions 将后台扫描得到的本地命令与技能写回当前上下文缓存。
func ApplyScannedLocalExtensions(a *state.App, extKey string, cmds []commands.DiskCommand, skills []state.LocalSkill) {
	(&view{App: a}).applyScannedLocalExtensions(extKey, cmds, skills)
}

// ApplySessionProjectForClear 在 /clear 新建会话时继承原会话的项目归属。
func ApplySessionProjectForClear(a *state.App, sessionID string) {
	(&view{App: a}).applySessionProjectForClear(sessionID)
}

func BuildAutocompleteItems(a *state.App, m locales.Messages, trig state.ComposerTrigger, now time.Time) []state.AcItem {
	v := &view{App: a}
	return v.buildAutocompleteItemsFor(v.composerBinding(a.ActivePane()), m, trig, now)
}

func BuildComposer(a *state.App, c *ui.Context, p theme.Palette, centered bool) {
	(&view{App: a}).buildComposerFor(c, p, centered, a.ActivePane())
}

// BuildComposerFor 为指定 ChatPane 渲染会话与键隔离的底部输入框卡片（含插件扩展槽与子窗格精简）。
func BuildComposerFor(a *state.App, c *ui.Context, p theme.Palette, cp *pane.ChatPane) {
	(&view{App: a}).buildComposerFor(c, p, false, cp)
}

// BuildComposerCenteredFor 为指定 ChatPane 渲染居中欢迎页或底部停靠形态的输入框卡片。
func BuildComposerCenteredFor(a *state.App, c *ui.Context, p theme.Palette, centered bool, cp *pane.ChatPane) {
	(&view{App: a}).buildComposerFor(c, p, centered, cp)
}

func BuildComposerAutocompletePopover(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildComposerAutocompletePopover(c, p)
}

func CaptureComposerExpandSnapshot(a *state.App, raw string) (ComposerExpandSnapshot, bool) {
	return (&view{App: a}).captureComposerExpandSnapshot(raw)
}

func ClearComposerDraft(a *state.App, setText func(string)) {
	(&view{App: a}).clearComposerDraft(setText)
}

// ClearComposerTextOnly 仅清空输入框文本与自动补全态，保留附件与引用。
func ClearComposerTextOnly(a *state.App, setText func(string)) {
	(&view{App: a}).clearComposerTextOnly(setText)
}

func CurrentContextUsage(a *state.App) (state.ContextUsageInfo, bool) {
	return (&view{App: a}).currentContextUsage()
}

// ContextUsageForSession 返回指定会话的上下文窗口用量与多色分段明细（供主窗与独立窗复用）。
func ContextUsageForSession(a *state.App, sessionID string) (state.ContextUsageInfo, bool) {
	return (&view{App: a}).contextUsageForSession(sessionID)
}

func EnsureLocalExtensionsLoaded(a *state.App) {
	(&view{App: a}).ensureLocalExtensionsLoaded()
}

func EnsureWorkspaceFilesLoaded(a *state.App) {
	(&view{App: a}).ensureWorkspaceFilesLoaded()
}

// ExecuteBuiltinClear 处理内置 /clear 命令（新建空白会话并继承当前项目）。
func ExecuteBuiltinClear(a *state.App, rest string, setText func(string)) bool {
	return (&view{App: a}).executeBuiltinClear(rest, setText)
}

// ExecuteBuiltinManage 处理内置 /commands 命令（打开设置 › 命令管理页）。
func ExecuteBuiltinManage(a *state.App, rest string, setText func(string)) bool {
	return (&view{App: a}).executeBuiltinManage(rest, setText)
}

// ExpandComposerForSessionAsync 为指定会话异步（或无 I/O 时同步）现读展开斜杠命令与引用。
func ExpandComposerForSessionAsync(a *state.App, sessionID, raw string, onDone func(text string, deliver commands.Delivery, errMsg string)) (syncText string, syncDeliver commands.Delivery, syncErr string, async bool) {
	return (&view{App: a}).expandComposerForSessionAsync(sessionID, raw, onDone)
}

func ExpandComposerText(a *state.App, raw string) (expanded string, handled bool) {
	return (&view{App: a}).expandComposerText(raw)
}

// FinishAsyncComposerSend 在主窗口异步命令展开完成后收敛状态并触发消息发送。
func FinishAsyncComposerSend(a *state.App, extKey, targetID string, targetView *state.SessionView, initialInput string, atts []state.PendingAttachment, qs []state.DraftQuote, later bool, res ComposerExpandResult) {
	(&view{App: a}).finishAsyncComposerSend(extKey, targetID, targetView, initialInput, atts, qs, later, res)
}

func HandleAutocompleteTextKey(a *state.App, key ui.TextKey) bool {
	return (&view{App: a}).handleAutocompleteTextKey(key)
}

// ApplyAutocompleteFromClick 将点击选中的自动补全项应用到输入框或直接执行内置命令。
func ApplyAutocompleteFromClick(a *state.App, c *ui.Context, item state.AcItem) {
	(&view{App: a}).applyAutocompleteFromClick(c, item)
}

// ActiveCommandArgHint 返回当前输入斜杠命令的参数提示（名称、提示文案与是否命中）。
func ActiveCommandArgHint(a *state.App, m locales.Messages) (string, string, bool) {
	return (&view{App: a}).activeCommandArgHint(m)
}

func InvalidateAutocompleteCaches(a *state.App) {
	(&view{App: a}).invalidateAutocompleteCaches()
}

// RefreshLocalExtensions 刷新当前工作区与全局目录的自定义命令与技能缓存。
func RefreshLocalExtensions(a *state.App, force bool) {
	(&view{App: a}).refreshLocalExtensions(force)
}

// ApplyCompletionInsert 替换输入框中的补全区间并返回新文本与光标位置。
func ApplyCompletionInsert(text string, startRune, endRune int, baseInsert string) (next string, cursorRunes int) {
	return applyCompletionInsert(text, startRune, endRune, baseInsert)
}

// AttachPendingAttachments 为新追加的一批附件编号并在主输入框光标处落下内联芯片。
func AttachPendingAttachments(a *state.App, added []state.PendingAttachment, locale string) {
	(&view{App: a}).attachPendingAttachmentsFor(a.ActivePane(), added, locale)
}

// AttachPendingAttachmentsFor 为指定 ChatPane 追加附件编号并在光标处落下内联芯片。
func AttachPendingAttachmentsFor(a *state.App, cp *pane.ChatPane, added []state.PendingAttachment, locale string) {
	(&view{App: a}).attachPendingAttachmentsFor(cp, added, locale)
}

// OpenSentAttachmentTarget 执行已发消息内联附件芯片的左键打开或预览动作（默认当前会话工作区）。
func OpenSentAttachmentTarget(a *state.App, c *ui.Context, target kit.SentAttachment, onPreviewImage func()) {
	(&view{App: a}).openSentAttachmentTargetFor(c, a.CurrentID, target, onPreviewImage)
}

// OpenSentAttachmentTargetFor 执行指定会话已发消息内联附件芯片的左键打开或预览动作。
func OpenSentAttachmentTargetFor(a *state.App, c *ui.Context, sessionID string, target kit.SentAttachment, onPreviewImage func()) {
	(&view{App: a}).openSentAttachmentTargetFor(c, sessionID, target, onPreviewImage)
}

// BuildSentAttachmentContextMenu 构建已发消息附件芯片的只读右键菜单（与输入框同源，无剪切/移除项）。
func BuildSentAttachmentContextMenu(a *state.App, c *ui.Context, target kit.SentAttachment, onPreviewImage func(), menu *ui.Menu) {
	(&view{App: a}).buildSentAttachmentContextMenu(c, target, onPreviewImage, nil, menu)
}

func quoteHoverExcerpt(text string) string {
	t := strings.TrimSpace(text)
	if r := []rune(t); len(r) > 600 {
		return string(r[:600]) + "…"
	}
	return t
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

func pathWithinDir(target, dir string) bool {
	absDir, err1 := filepath.Abs(dir)
	absTarget, err2 := filepath.Abs(target)
	if err1 != nil || err2 != nil {
		return false
	}
	if realDir, err := filepath.EvalSymlinks(absDir); err == nil && realDir != "" {
		absDir = realDir
	}
	if realTarget, err := filepath.EvalSymlinks(absTarget); err == nil && realTarget != "" {
		absTarget = realTarget
	}
	rel, err := filepath.Rel(filepath.Clean(absDir), filepath.Clean(absTarget))
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func (a *view) openSentAttachmentExternal(m locales.Messages, target kit.SentAttachment) {
	if !a.checkSentPathExists(m, target.Label, target.Name, target.Path) {
		return
	}
	pref := strings.TrimSpace(a.Prefs.PreferredEditor)
	if !target.IsFolder && pref != "" && pref != kit.PreferredEditorReveal {
		if ed, ok := kit.PreferredEditorFor(pref); ok {
			if err := kit.OpenPathInEditor(ed, target.Path, 0); err != nil {
				a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
			}
			return
		}
	}
	if err := mygo.Shell.OpenPath(target.Path); err != nil {
		a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
	}
}
