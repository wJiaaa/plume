// entry.go 定义 composer 原子业务包的控制器视图壳与对外公开入口。
package composer

import (
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/commands"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

type view struct {
	*state.App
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
	return (&view{App: a}).buildAutocompleteItems(m, trig, now)
}

func BuildComposer(a *state.App, c *ui.Context, p theme.Palette, centered bool) {
	(&view{App: a}).buildComposer(c, p, centered)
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
	(&view{App: a}).attachPendingAttachments(added, locale)
}

// OpenSentAttachmentTarget 执行已发消息内联附件芯片的左键打开或预览动作。
func OpenSentAttachmentTarget(a *state.App, c *ui.Context, target kit.SentAttachment, onPreviewImage func()) {
	(&view{App: a}).openSentAttachmentTarget(c, target, onPreviewImage)
}

// BuildSentAttachmentContextMenu 构建已发消息附件芯片的只读右键菜单（与输入框同源，无剪切/移除项）。
func BuildSentAttachmentContextMenu(a *state.App, c *ui.Context, target kit.SentAttachment, onPreviewImage func(), menu *ui.Menu) {
	(&view{App: a}).buildSentAttachmentContextMenu(c, target, onPreviewImage, nil, menu)
}
