// session_quote.go 定义划词引用状态机 SelectionQuoteState 与消息流滚动/分块缓存方法。
package state

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/core/workspace"
	"plume/internal/ui/engines/markdown"
)

const (
	// TranscriptHoldDuration 在读者点开/收起内容后暂缓贴底跟随的窗口时长。
	TranscriptHoldDuration = 900 * time.Millisecond
	// SelectionDoubleClickWait 双击松开后等待第三击的时间窗，避免三击先闪再弹引用浮条。
	SelectionDoubleClickWait = 320 * time.Millisecond
)

// RecordUnreadIfAway 在视口未钉在末尾窗口或滚离底部超过 8px 时累加未读计数，供「回到底部」提示点展示。
func (vp *TranscriptViewport) RecordUnreadIfAway() {
	if vp == nil {
		return
	}
	atEnd := vp.ListEl != nil && vp.ListEl.AtEnd()
	if vp.Window.HasLater(vp.WindowTotalTurns) || (!atEnd && kit.ScrollMaxY(vp.ScrollState)-kit.ScrollY(vp.ScrollState) > 8) {
		vp.UnreadWhileAway++
	}
}

// ResetToLatest 将视口窗口恢复到末尾并重置滚底相关临时状态，供发送新消息、插话或回底时复用。
func (vp *TranscriptViewport) ResetToLatest() {
	if vp == nil {
		return
	}
	if vp.Window.End > 0 {
		// 从历史窗跳回最新时重置为动态默认窗口，避免把历史窗固定容量带回末尾。
		vp.Window.End = 0
		vp.Window.Size = 0
	}
	vp.PendingJumpMsgID, vp.PendingAnchorKey, vp.PendingScrollToEnd = 0, "", true
	vp.Returning, vp.UnreadWhileAway, vp.Slack, vp.HoldUntil = false, 0, 0, time.Time{}
	if vp.ListEl != nil {
		vp.ListEl.ScrollToEnd()
	}
}

// HoldTranscript 在读者点开、收起转录里的一段时调用：接下来 TranscriptHoldDuration 内暂停贴底跟随，
// 并将可能缩减的高度暂垫至末尾空白 Slack，防止贴底收起时整页突然下掉。
func (vp *TranscriptViewport) HoldTranscript(now time.Time, shrinking float32) {
	if vp == nil {
		return
	}
	if vp.ListEl != nil {
		vp.ListEl.HoldPlace()
	}
	vp.HoldUntil = now.Add(TranscriptHoldDuration)
	if shrinking <= 0 || kit.ScrollY(vp.ScrollState) <= 0.5 {
		return
	}
	vp.Slack += shrinking
	if viewH := vp.SelQuote.ListRect.H; viewH > 0 && vp.Slack > viewH {
		vp.Slack = viewH
	}
}

// EnsureStream 惰性初始化并返回本消息的流式热路径信号组。
func (m *ChatMessage) EnsureStream() *kit.StreamSignals {
	if m == nil {
		return nil
	}
	if m.Stream == nil {
		m.Stream = kit.NewStreamSignals(m.Text, m.Thinking, m.Done)
	}
	return m.Stream
}

// SyncStream 将消息当前文本、思考与完成态推送到已挂载的流式信号（无挂载时零分配无开销）。
func (m *ChatMessage) SyncStream(bumpProgress bool) {
	if m != nil && m.Stream != nil {
		m.Stream.Sync(m.Text, m.Thinking, m.Done, bumpProgress)
	}
}

// HoldTranscript 在主视口点开或收起内容时暂缓贴底跟随。
func (v *SessionView) HoldTranscript(now time.Time, shrinking float32) {
	if v == nil {
		return
	}
	v.TranscriptViewport.HoldTranscript(now, shrinking)
}

// TranscriptViewportFor 返回目标窗格渲染消息流应使用的视口状态：独立会话窗独占 sw.Viewport，其余使用 view.TranscriptViewport。
func (a *App) TranscriptViewportFor(cp *ChatPane, view *SessionView) *TranscriptViewport {
	if cp != nil && cp.IsPopout() && a != nil {
		if sw := a.PopoutWindowForPane(cp.ID); sw != nil {
			return &sw.Viewport
		}
	}
	if view != nil {
		return &view.TranscriptViewport
	}
	return nil
}

// HoldTranscriptFor 按目标窗格在对应视口上暂缓贴底跟随，避免双窗同开同一会话时相互干扰。
func (a *App) HoldTranscriptFor(cp *ChatPane, view *SessionView, now time.Time, shrinking float32) {
	if vp := a.TranscriptViewportFor(cp, view); vp != nil {
		vp.HoldTranscript(now, shrinking)
	}
}

// RecordUnreadIfAwayForSession 同时对主视口与正在展示该会话的独立会话窗视口记录离底未读计数。
func (a *App) RecordUnreadIfAwayForSession(view *SessionView) {
	if view == nil {
		return
	}
	view.RecordUnreadIfAway()
	if a != nil && view.Id != "" && a.Panels.SessionWindows != nil {
		if sw := a.Panels.SessionWindows[view.Id]; sw != nil {
			sw.Viewport.RecordUnreadIfAway()
		}
	}
}

// ResetTranscriptToLatestForSession 同时将主视口与同会话独立窗口的转录视口恢复至末尾最新位置。
func (a *App) ResetTranscriptToLatestForSession(view *SessionView) {
	if view == nil {
		return
	}
	view.TranscriptViewport.ResetToLatest()
	if a != nil && view.Id != "" && a.Panels.SessionWindows != nil {
		if sw := a.Panels.SessionWindows[view.Id]; sw != nil {
			sw.Viewport.ResetToLatest()
		}
	}
}

const (
	// replyChunkMinBytes 与 replyChunkMinBlocks 控制长回复拆块阈值：
	// 短中回复继续保持单视图渲染，仅长回复拆为多行以摊薄单帧排版成本。
	ReplyChunkMinBytes     = 2500
	ReplyChunkMinBlocks    = 8
	ReplyChunkTargetWeight = 4
)

// SpokenText 返回供用户气泡展示、复制、编辑与导航的正文；用户消息优先 DisplayText 并兜底剥离附件块。
func (m *ChatMessage) SpokenText() string {
	if m == nil {
		return ""
	}
	if !m.Mine {
		return m.Text
	}
	return kit.UserSpokenText(m.Text, m.DisplayText)
}

// ExtractFileAttachmentRefs 从待发送附件列表中提取非图片文件元数据，供落盘、气泡芯片与环境卡片展示。
func ExtractFileAttachmentRefs(atts []PendingAttachment) []llm.FileAttachment {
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
			Name: name, Label: att.Label, Path: p, Kind: string(att.Kind), MediaType: att.MediaType,
			Truncated: att.Truncated, TotalChars: att.TotalChars, Bodiless: att.Bodiless, ImageOnly: att.ImageOnly,
		})
	}
	return refs
}

// replyChunkReady 判断一条回复是否可以安全走块级虚拟化：
// 历史消息加载即完成（streamed=false）立刻可拆；本轮流式回复须等收尾淡入全部结束后才切换。
func (m *ChatMessage) ReplyChunkReady() bool {
	if m == nil || !m.Done || m.Pace != nil {
		return false
	}
	return !m.Streamed || m.ReplyRevealedOnce
}

// SessionNativeUIStates 缓存单个会话从 SQLite 加载的原生界面块持久状态与运行期内存态。
type SessionNativeUIStates struct {
	Raw     map[string]json.RawMessage
	Live    map[string]any // blockKey -> *nativeui.BlockState（由渲染层惰性解码，保持 state 包零耦合）
	Loaded  bool
	Loading bool
}

// IsNativeUIPluginEnabled 判断内置插件 plume.native-ui 当前是否启用；未挂载插件注册表时默认启用。
func (a *App) IsNativeUIPluginEnabled() bool {
	if a == nil || a.RT == nil || a.RT.Plugins == nil {
		return true
	}
	if _, exists := a.RT.Plugins.Plugin("plume.native-ui"); !exists {
		return true
	}
	return a.RT.Plugins.IsEnabled("plume.native-ui")
}

// SettledReplyDoc 返回或惰性构建缓存的 PreparedDocument；不足切分阈值时返回 nil。
func (m *ChatMessage) SettledReplyDoc() *markdown.PreparedDocument {
	return m.SettledReplyDocFor(m.Text)
}

// SettledReplyDocFor 针对指定展示文本（如已剥离 :followup 后的正文）返回或惰性构建缓存的 PreparedDocument。
func (m *ChatMessage) SettledReplyDocFor(src string) *markdown.PreparedDocument {
	if !m.ReplyChunkReady() || len(src) < ReplyChunkMinBytes {
		return nil
	}
	if m.ReplyChunks == nil || m.ReplyChunksText != src {
		m.ReplyChunks = markdown.PrepareDocument(src, parser.Default|parser.ExtDollarMath, ReplyChunkMinBytes, ReplyChunkMinBlocks, ReplyChunkTargetWeight)
		m.ReplyChunksText = src
	}
	if m.ReplyChunks.ChunkCount() <= 1 {
		return nil
	}
	return m.ReplyChunks
}

// selectionQuoteSnapshot 用于在根观察器先收起、浮条自身观察器紧接着命中时同步恢复锚点，
// 避免浮条首次渲染当帧 Bounds 尚未提交时被误判为点击外部。
type SelectionQuoteSnapshot struct {
	HasAnchor, Dismissed                     bool
	AnchorLocalX, AnchorTopDocY, AnchorSpanH float32
	ReadyAt                                  time.Time
}

// SelectionQuoteState 跟踪消息流划词「引用到输入框」浮条的指针锚点与显隐生命周期。
type SelectionQuoteState struct {
	ListRect                                 ui.Rect
	CardWidth                                float32
	ClickingCard, Pressing, HasAnchor        bool
	Dismissed, KeyboardPending               bool
	PrevSnapshot                             SelectionQuoteSnapshot
	Clicks                                   int
	DownMods                                 ui.Modifiers
	DownLocalX, DownDocY                     float32
	AnchorLocalX, AnchorTopDocY, AnchorSpanH float32
	ReadyAt                                  time.Time
	LastQuote                                string
	Tick                                     *ui.Signal[uint64]
}

// EnsureTick 惰性返回局部划词状态变化信号，避免每次鼠标按下/松手轰炸全局 DomainOverlays。
func (s *SelectionQuoteState) EnsureTick() *ui.Signal[uint64] {
	if s.Tick == nil {
		s.Tick = ui.NewSignal[uint64](0)
	}
	return s.Tick
}

// Bump 递增局部划词状态版本号，仅通知本会话划词浮条。
func (s *SelectionQuoteState) Bump() {
	if s != nil && s.Tick != nil {
		s.Tick.Set(s.Tick.Peek() + 1)
	}
}

func (s *SelectionQuoteState) Dismiss() {
	s.Pressing, s.ClickingCard, s.HasAnchor, s.KeyboardPending, s.Dismissed = false, false, false, false, true
	s.ReadyAt = time.Time{}
}

func (s *SelectionQuoteState) Reset() {
	s.Dismiss()
	s.Dismissed, s.LastQuote = false, ""
}

func (s *SelectionQuoteState) ObserveRootInput(ev ui.InputEvent, now time.Time, scrollY, lineH float32) {
	switch ev.Kind {
	case ui.InputPointerDown:
		s.PrevSnapshot = SelectionQuoteSnapshot{
			HasAnchor: s.HasAnchor, AnchorLocalX: s.AnchorLocalX, AnchorTopDocY: s.AnchorTopDocY,
			AnchorSpanH: s.AnchorSpanH, ReadyAt: s.ReadyAt, Dismissed: s.Dismissed,
		}
		s.ClickingCard, s.Pressing, s.HasAnchor, s.KeyboardPending = false, false, false, false
		s.ReadyAt, s.Dismissed = time.Time{}, true
	case ui.InputPointerUp:
		if s.ClickingCard {
			s.ClickingCard = false
			return
		}
		if !s.Pressing || ev.Button != 0 {
			return
		}
		s.Pressing = false
		if ev.Canceled || s.ListRect.W <= 0 || s.ListRect.H <= 0 {
			return
		}
		upLocalX := ev.X - s.ListRect.X
		upLocalY := ev.Y - s.ListRect.Y
		upDocY := upLocalY + scrollY
		dx := upLocalX - s.DownLocalX
		dy := upDocY - s.DownDocY
		dragged := dx*dx+dy*dy >= 16
		shiftSelect := s.DownMods&ui.Shift != 0
		if !dragged && s.Clicks < 2 && !shiftSelect {
			// 普通单击不会新建文本选区，避免点到消息流里的按钮后误把旧选区浮条重新弹出来。
			s.HasAnchor = false
			s.Dismissed = true
			return
		}
		if lineH <= 0 {
			lineH = 22.4
		}
		topDocY := min(s.DownDocY, upDocY) - lineH*0.55
		botDocY := max(s.DownDocY, upDocY) + lineH*0.55
		anchorX := upLocalX
		if dragged {
			anchorX = (s.DownLocalX + upLocalX) / 2
		}
		s.AnchorLocalX = min(max(anchorX, 0), s.ListRect.W)
		s.AnchorTopDocY = max(float32(0), topDocY)
		s.AnchorSpanH = max(lineH*1.1, botDocY-topDocY)
		s.HasAnchor = true
		s.Dismissed = false
		if s.Clicks == 2 && !dragged {
			s.ReadyAt = now.Add(SelectionDoubleClickWait)
		} else {
			s.ReadyAt = time.Time{}
		}
	}
}

func (s *SelectionQuoteState) ObserveListInput(ev ui.InputEvent, scrollY float32) {
	switch ev.Kind {
	case ui.InputPointerDown:
		if ev.Button == 0 && !s.ClickingCard {
			s.Pressing, s.Dismissed, s.KeyboardPending, s.HasAnchor = true, false, false, false
			s.Clicks, s.DownMods, s.DownLocalX, s.DownDocY, s.ReadyAt = ev.Clicks, ev.Mods, ev.X, ev.Y+scrollY, time.Time{}
		}
	case ui.InputKeyDown:
		if ev.Mods&ui.Shift != 0 || (ev.Mods == ui.Cmd && ev.Key == ui.KeyA) {
			s.KeyboardPending = true
		}
	case ui.InputCommand:
		if ev.Text == "selectAll" {
			s.KeyboardPending = true
		}
	}
}

func (s *SelectionQuoteState) ObserveCardInput(ev ui.InputEvent) {
	if ev.Kind == ui.InputPointerDown && ev.Button == 0 {
		s.HasAnchor, s.AnchorLocalX, s.AnchorTopDocY, s.AnchorSpanH = s.PrevSnapshot.HasAnchor, s.PrevSnapshot.AnchorLocalX, s.PrevSnapshot.AnchorTopDocY, s.PrevSnapshot.AnchorSpanH
		s.ReadyAt, s.Dismissed, s.ClickingCard = s.PrevSnapshot.ReadyAt, s.PrevSnapshot.Dismissed, true
	}
}

// ChatWorkspaceRoot 返回经过安全校验的散聊临时工作区根目录（默认 ~/Plume/Workspaces）。
func (a *App) ChatWorkspaceRoot() string {
	return workspace.ResolveChatWorkspaceRoot(a.Prefs.ChatWorkspaceRoot, a.DataDir)
}

// IsChatWorkspacePath 判断指定路径是否属于散聊临时工作区目录。
func (a *App) IsChatWorkspacePath(path string) bool {
	return workspace.IsChatWorkspacePath(a.Prefs.ChatWorkspaceRoot, a.DataDir, path)
}

// HasContent 判断草稿是否包含非空白文本、附件或引用。
func (d SessionDraft) HasContent() bool {
	return strings.TrimSpace(d.Text) != "" || len(d.Attachments) > 0 || len(d.Quotes) > 0
}

// HasSessionDraft 判断指定会话是否存有未发送的输入草稿。
func (a *App) HasSessionDraft(sessionID string) bool {
	if a == nil || sessionID == "" {
		return false
	}
	if d, ok := a.Drafts[sessionID]; ok {
		return d.HasContent()
	}
	return a.Composer.SessionUIStore[sessionID] != nil && a.Composer.SessionUIStore[sessionID].Draft.HasContent()
}
