// session_drafts.go 管理各会话与空白页的未发送草稿快照、跨窗同步、附件引用提取、媒体保留遍历以及待办时间线缓存提取。
package state

import (
	"path/filepath"
	"slices"
	"strings"

	"plume/internal/app/state/kit/pane"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/llm"
)

// SessionDraft 保存某个会话输入框里未发出的草稿状态，切换会话不丢。
type SessionDraft struct {
	Text        string
	Attachments []pane.PendingAttachment
	Quotes      []pane.DraftQuote
}

func (draft SessionDraft) clone() SessionDraft {
	draft.Attachments = slices.Clone(draft.Attachments)
	draft.Quotes = slices.Clone(draft.Quotes)
	return draft
}

// HasContent 判断侧栏是否显示草稿标记，纯空白正文仍可保存。
func (d SessionDraft) HasContent() bool {
	return strings.TrimSpace(d.Text) != "" || len(d.Attachments) > 0 || len(d.Quotes) > 0
}

// DraftTarget 固定草稿所属的会话或项目空白页，异步回调不再依赖当前选择。
type DraftTarget struct {
	SessionID string
	projectID string
}

// ExtractFileAttachmentRefs 从待发送附件列表中提取非图片文件元数据，供落盘、气泡芯片与环境卡片展示。
func ExtractFileAttachmentRefs(atts []pane.PendingAttachment) []llm.FileAttachment {
	if len(atts) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(atts))
	var refs []llm.FileAttachment
	for _, att := range atts {
		if att.IsImage {
			continue
		}
		p := strings.TrimSpace(att.SourcePath)
		if p != "" {
			p = filepath.Clean(p)
			if _, dup := seen[p]; dup {
				continue
			}
			seen[p] = struct{}{}
		}
		name := strings.TrimSpace(att.Name)
		if name == "" && p != "" {
			name = filepath.Base(p)
		}
		if name == "" && p == "" {
			continue
		}
		refs = append(refs, llm.FileAttachment{
			Name:       name,
			Label:      att.Label,
			Path:       p,
			Kind:       string(att.Kind),
			MediaType:  att.MediaType,
			Truncated:  att.Truncated,
			TotalChars: att.TotalChars,
			Bodiless:   att.Bodiless,
			ImageOnly:  att.ImageOnly,
		})
	}
	return refs
}

// DraftQuotesEqual 按顺序比较两份草稿引用切片的语义内容（含可选文件来源与行号）是否完全一致。
// 仅比较草稿持久化与跨窗同步关心的业务字段，刻意忽略运行期 UI 句柄 Handle 与待插入标记 PendingInsert；
// nil 切片与长度为 0 的空切片均表示无引用，视为相等。
func DraftQuotesEqual(a, b []pane.DraftQuote) bool {
	return slices.EqualFunc(a, b, pane.DraftQuote.Equal)
}

// SelectDraftProject 切换新对话项目；留在空白页时先按旧项目保存，再按新项目恢复并重置临时模型选择。
func (a *App) SelectDraftProject(projectID string) {
	if a.Prefs.SelectedProjectID() == projectID {
		return
	}
	if a.CurrentID != "" {
		a.Prefs.SetSelectedProjectID(projectID)
		a.ResetDraftModelSelection()
		return
	}
	active := a.ActivePane()
	a.SavePaneDraft(active)
	a.Prefs.SetSelectedProjectID(projectID)
	active.BumpSessionEpoch()
	a.RestorePaneDraft(active)
	a.ResetDraftModelSelection()
	active.EnsureComposer().ComposerSignals().BumpDraft()
	a.Workspace.BumpWorkspace()
	a.SidebarSignals().BumpSessions()
	a.ViewSignal("", a.draft).BumpMeta()
	a.BumpViewsRev()
}

// DraftTarget 将空会话 ID 绑定到当前项目，非空 ID 与项目无关。
func (a *App) DraftTarget(sessionID string) DraftTarget {
	if sessionID == "" {
		return DraftTarget{projectID: a.Prefs.SelectedProjectID()}
	}
	return DraftTarget{SessionID: sessionID}
}

// SaveSessionDraft 保存指定会话或当前项目空白页的快照。
func (a *App) SaveSessionDraft(sessionID string, draft SessionDraft) {
	a.SaveDraft(a.DraftTarget(sessionID), draft)
}

// SaveDraft 保存已定位目标的独立快照，空草稿释放对应的存储槽。
func (a *App) SaveDraft(target DraftTarget, draft SessionDraft) {
	if draft.Text == "" && len(draft.Attachments) == 0 && len(draft.Quotes) == 0 {
		delete(a.drafts, target)
		return
	}
	if a.drafts == nil {
		a.drafts = make(map[DraftTarget]SessionDraft)
	}
	a.drafts[target] = draft.clone()
}

// SavedSessionDraft 返回上次保存的草稿，供窗格重新绑定时恢复。
func (a *App) SavedSessionDraft(sessionID string) SessionDraft {
	return a.SavedDraft(a.DraftTarget(sessionID))
}

// SavedDraft 返回已定位目标的独立快照。
func (a *App) SavedDraft(target DraftTarget) SessionDraft {
	return a.drafts[target].clone()
}

// SavedDraftCount 返回已保存的草稿数，供侧栏缓存使用。
func (a *App) SavedDraftCount() int {
	return len(a.drafts)
}

// SavePaneDraft 在窗格重新绑定前保存正在编辑的内容。
func (a *App) SavePaneDraft(target *pane.ChatPane) {
	if a == nil || target == nil {
		return
	}
	composer := target.EnsureComposer()
	a.SaveSessionDraft(target.SessionID, SessionDraft{
		Text:        composer.Input,
		Attachments: composer.Attachments,
		Quotes:      composer.Quotes,
	})
}

// SaveChildPaneDraft 在可写子窗格切换会话或卸载前落存当前草稿；只读、禁用或已进入删除态的会话不写回。
func (a *App) SaveChildPaneDraft(target *pane.ChatPane) {
	if a == nil || target == nil || target.SessionID == "" || target.Child.ReadOnly || target.Child.ComposerDisabled {
		return
	}
	sid := target.SessionID
	if a.SessionList.PendingDeletes[sid] {
		return
	}
	if v := a.Views[sid]; v != nil && v.Disposed {
		return
	}
	a.SavePaneDraft(target)
}

// DiscardSessionDraft 删除指定会话的草稿槽，并清空仍挂载在主窗的活子窗格输入，避免删除收尾卸载时回写孤儿草稿。
func (a *App) DiscardSessionDraft(sessionID string) {
	if a == nil || sessionID == "" {
		return
	}
	a.SaveSessionDraft(sessionID, SessionDraft{})
	for _, p := range a.Composer.VisibleChildPanes {
		if p != nil && p.SessionID == sessionID {
			comp := p.EnsureComposer()
			comp.ClearMedia()
			comp.ClearText(nil)
		}
	}
}

// RestorePaneDraft 恢复窗格绑定的会话，丢弃上一会话尚未消费的编辑器指令。
func (a *App) RestorePaneDraft(target *pane.ChatPane) {
	draft := a.SavedSessionDraft(target.SessionID)
	composer := target.EnsureComposer()
	composer.InputHistoryCursor = -1
	composer.InputHistoryBackup = ""
	composer.QuotePreviewID = ""
	composer.PastePreviewID = ""
	composer.AttachmentChips.Reset()
	composer.QuoteChips.Reset()
	composer.PendingDraft = ""
	composer.PendingDraftSet = false
	composer.PendingDraftFromPopout = false
	composer.PendingDraftFromMain = false
	composer.PendingFocusEnd = false
	composer.Input = draft.Text
	composer.Attachments = draft.Attachments
	composer.Quotes = draft.Quotes
}

// MainDraftPane 定位主窗口内的编辑窗格；空白页仅匹配当前空白窗格。
func (a *App) MainDraftPane(sessionID string) *pane.ChatPane {
	if active := a.ActivePane(); active.SessionID == sessionID {
		return active
	}
	if sessionID == "" {
		return nil
	}
	if target := a.Composer.Panes.PaneForSession(sessionID); target != nil {
		return target
	}
	for _, child := range a.Composer.VisibleChildPanes {
		if child != nil && child.SessionID == sessionID {
			return child
		}
	}
	return nil
}

// DraftPane 让读取与追加使用同一编辑源，主窗不可见时才取独立窗。
func (a *App) DraftPane(target DraftTarget) *pane.ChatPane {
	if target != a.DraftTarget(target.SessionID) {
		return nil
	}
	if main := a.MainDraftPane(target.SessionID); main != nil {
		return main
	}
	if window := a.SessionWindows[target.SessionID]; window != nil && !window.Closing {
		return window.EnsurePane()
	}
	return nil
}

// SnapshotSessionDraft 优先读取正在编辑的窗格，否则读取已保存的快照。
func (a *App) SnapshotSessionDraft(sessionID string) SessionDraft {
	target := a.DraftTarget(sessionID)
	editor := a.DraftPane(target)
	if editor == nil {
		return a.SavedDraft(target)
	}
	composer := editor.EnsureComposer()
	return SessionDraft{
		Text:        composer.Input,
		Attachments: composer.Attachments,
		Quotes:      composer.Quotes,
	}.clone()
}

// UpdateSessionDraft 提交定向写入，同步快照、主窗和独立窗后再通知，不切换焦点。
func (a *App) UpdateSessionDraft(sessionID string, draft SessionDraft) {
	a.SaveSessionDraft(sessionID, draft)
	if target := a.MainDraftPane(sessionID); target != nil {
		composer := target.EnsureComposer()
		composer.Input = draft.Text
		composer.PendingDraft = draft.Text
		composer.PendingDraftSet = true
		composer.PendingDraftFromPopout = false
		composer.PendingFocusEnd = true
		composer.Attachments = slices.Clone(draft.Attachments)
		composer.Quotes = slices.Clone(draft.Quotes)
		composer.ComposerSignals().PushDraftSync(draft.Text, false, false, true)
		composer.ComposerSignals().BumpDraft()
	}
	a.SessionWindows[sessionID].SyncDraft(draft)
	a.SidebarSignals().BumpSessions()
}

// VisitDraftMediaPaths 在主线程收集所有草稿持有的媒体，避免后台回收仍在编辑的原图。
func (a *App) VisitDraftMediaPaths(visit func(string)) {
	collect := func(attachments []pane.PendingAttachment) {
		for _, attachment := range attachments {
			if attachment.MediaPath != "" {
				visit(attachment.MediaPath)
			}
		}
	}
	for _, draft := range a.drafts {
		collect(draft.Attachments)
	}
	for _, target := range a.DraftPanes() {
		if target != nil {
			collect(target.EnsureComposer().Attachments)
		}
	}
}

// HasSessionDraft 判断已保存的会话草稿是否含正文、附件或引文。
func (a *App) HasSessionDraft(sessionID string) bool {
	return a != nil && sessionID != "" && a.drafts[a.DraftTarget(sessionID)].HasContent()
}

// SyncToPane 仅同步另一窗口实际变更的内容，保留本地输入与芯片的瞬态状态。
func (draft SessionDraft) SyncToPane(target *pane.ChatPane) bool {
	composer := target.EnsureComposer()
	changed := composer.Input != draft.Text
	if changed {
		composer.Input, composer.PendingDraft, composer.PendingDraftSet = draft.Text, draft.Text, true
		composer.PendingDraftFromMain, composer.PendingDraftFromPopout = target.IsPopout(), !target.IsPopout()
		composer.ComposerSignals().PushDraftSync(draft.Text, target.IsPopout(), !target.IsPopout(), false)
	}
	mediaChanged := !slices.Equal(composer.Attachments, draft.Attachments) || !DraftQuotesEqual(composer.Quotes, draft.Quotes)
	if mediaChanged {
		composer.Attachments = slices.Clone(draft.Attachments)
		composer.Quotes = slices.Clone(draft.Quotes)
		if len(composer.Attachments) == 0 {
			composer.PastePreviewID = ""
			composer.AttachmentChips.Reset()
		} else {
			composer.AttachmentChips.Version++
		}
		if len(composer.Quotes) == 0 {
			composer.QuotePreviewID = ""
			composer.QuoteChips.Reset()
		} else {
			composer.QuoteChips.Version++
		}
	}
	if changed || mediaChanged {
		composer.ComposerSignals().BumpDraft()
	}
	return changed || mediaChanged
}

// SyncDraft 只唤醒有变化的独立窗，输入域通知由本次写入的发起方合发。
func (sw *SessionPopoutWindow) SyncDraft(draft SessionDraft) {
	if sw == nil || sw.Closing || !draft.SyncToPane(sw.EnsurePane()) {
		return
	}
	sw.InputDirty = false
	if sw.Win != nil {
		sw.Win.Update(func() {})
	}
}

type appTimelineSource struct {
	app  *App
	view *SessionView
}

func (s appTimelineSource) CacheKey() string {
	if s.view == nil {
		return ""
	}
	return s.view.UiKey()
}

func (s appTimelineSource) SessionTitle() string {
	if s.app == nil || s.view == nil || s.view.Id == "" {
		return ""
	}
	if sum, ok := s.app.FindSession(s.view.Id); ok {
		return strings.TrimSpace(sum.Title)
	}
	return ""
}

func (s appTimelineSource) FallbackModel() (string, string) {
	if s.app == nil {
		return "", ""
	}
	models := s.app.Models()
	if idx := s.app.ModelIdx(); idx >= 0 && idx < len(models) {
		return models[idx].ModelID, models[idx].Name
	}
	return "", ""
}

func (s appTimelineSource) ResolveModelName(modelID string) string {
	if s.app == nil || modelID == "" {
		return ""
	}
	for _, m := range s.app.Models() {
		if m.ModelID == modelID || m.Id == modelID {
			return m.Name
		}
	}
	return ""
}

func (s appTimelineSource) MessageCount() int {
	if s.view == nil {
		return 0
	}
	return len(s.view.Messages)
}

func (s appTimelineSource) MessageAt(msgIdx int) statewf.TodoMessageSnapshot {
	if s.view == nil || msgIdx < 0 || msgIdx >= len(s.view.Messages) {
		return statewf.TodoMessageSnapshot{}
	}
	m := s.view.Messages[msgIdx]
	if m == nil {
		return statewf.TodoMessageSnapshot{}
	}
	return statewf.TodoMessageSnapshot{
		Valid:       true,
		ID:          m.Id,
		Mine:        m.Mine,
		Steered:     m.Steered,
		HasDelivery: m.Delivery != nil,
		HasPeer:     m.Peer != nil,
		Done:        m.Done,
		Stopped:     m.Stopped,
		Text:        m.Text,
		ModelID:     m.ModelID,
		Failed:      m.Failed,
		CreatedAt:   m.CreatedAt,
		StartedAt:   m.StartedAt,
		FinishedAt:  m.FinishedAt,
	}
}

func (s appTimelineSource) MessageSpokenText(msgIdx int) string {
	if s.view == nil || msgIdx < 0 || msgIdx >= len(s.view.Messages) || s.view.Messages[msgIdx] == nil {
		return ""
	}
	return s.view.Messages[msgIdx].SpokenText()
}

func (s appTimelineSource) ToolCallCount(msgIdx int) int {
	if s.view == nil || msgIdx < 0 || msgIdx >= len(s.view.Messages) || s.view.Messages[msgIdx] == nil {
		return 0
	}
	return len(s.view.Messages[msgIdx].ToolCalls)
}

func (s appTimelineSource) ToolCallAt(msgIdx, callIdx int) statewf.TodoToolCallSnapshot {
	if s.view == nil || msgIdx < 0 || msgIdx >= len(s.view.Messages) {
		return statewf.TodoToolCallSnapshot{}
	}
	m := s.view.Messages[msgIdx]
	if m == nil || callIdx < 0 || callIdx >= len(m.ToolCalls) || m.ToolCalls[callIdx] == nil {
		return statewf.TodoToolCallSnapshot{}
	}
	tc := m.ToolCalls[callIdx]
	pa := tc.EnsureParsedArgs()
	return statewf.TodoToolCallSnapshot{
		Valid:           true,
		ID:              tc.Id,
		Name:            tc.Name,
		Status:          tc.Status,
		Summary:         tc.Summary,
		StreamedPath:    tc.StreamedPath,
		DiffPath:        tc.DiffPath,
		PartialInput:    tc.PartialInputText(),
		Result:          tc.Result,
		Input:           tc.Input,
		Details:         tc.Details,
		Done:            tc.Done,
		IsError:         tc.IsError,
		Pending:         tc.Pending,
		RealFailure:     tc.IsRealFailure(),
		DurationMs:      tc.DurationMs,
		StartedAt:       tc.StartedAt,
		FinishedAt:      tc.FinishedAt,
		ParsedPartial:   pa.PartialLen,
		ParsedDesc:      pa.Description,
		ParsedPath:      pa.Path,
		ParsedCommand:   pa.Command,
		ParsedBashSum:   pa.BashSummary,
		ParsedPattern:   pa.Pattern,
		ParsedQuery:     pa.Query,
		ParsedURL:       pa.URL,
		ParsedEffective: pa.Effective,
	}
}

// ExtractTodoTimelineCached 带全量并发签名缓存构建完整待办时间线快照，热路径零重复扫描且并发工具状态变动零漏刷。
// 支持 a == nil 退化为无缓存推导，view == nil 时返回零值快照。
func (a *App) ExtractTodoTimelineCached(view *SessionView) statewf.TodoTimelineSnap {
	if view == nil {
		return statewf.TodoTimelineSnap{}
	}
	var cache map[string]statewf.TodoCacheEntry
	if a != nil {
		a.AgentRuntime.Workflow.EnsureInit()
		cache = a.AgentRuntime.Workflow.TodoCache
	}
	return statewf.ExtractTodoTimelineCached(cache, appTimelineSource{app: a, view: view})
}

// WatchActiveToolDeltas 订阅会话中尚未完成的工具增量修订号，供待办卡片与计划面板在流式参数阶段实时刷新子步骤。
func WatchActiveToolDeltas(sv *SessionView) {
	if sv == nil {
		return
	}
	for _, m := range sv.Messages {
		if m == nil || m.Mine {
			continue
		}
		for _, tc := range m.ToolCalls {
			if tc != nil && !tc.Done {
				_ = tc.WatchDeltaRev()
			}
		}
	}
}
