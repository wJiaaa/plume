// session_quote.go 定义划词引用状态机 SelectionQuoteState 与消息流滚动/分块缓存方法。
package state

import (
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/ui/engines/markdown"
)

const (
	// TranscriptHoldDuration 在读者点开/收起内容后暂缓贴底跟随的窗口时长。
	TranscriptHoldDuration = 900 * time.Millisecond
	// SelectionDoubleClickWait 双击松开后等待第三击的时间窗，避免三击先闪再弹引用浮条。
	SelectionDoubleClickWait = 320 * time.Millisecond
)

// holdTranscript 在读者点开、收起转录里的一段时调用（对齐旧 Plume useFollowBottom hold）：接下来
// transcriptHoldDuration 里不跟随底部，点中的那块留在原处，点开的内容往下长、不把整页往上顶。
// shrinking 是这一下最多会收短多少（点开时为 0）：先全数垫进末尾空白，免得贴底收起时整页往下掉，
// 按住结束后再修剪到位置真正用得着的那截（见 buildTranscript）。
func (v *SessionView) HoldTranscript(now time.Time, shrinking float32) {
	if v == nil {
		return
	}
	v.ListState.HoldPlace()
	v.HoldUntil = now.Add(TranscriptHoldDuration)
	if shrinking <= 0 || v.ScrollState.Y <= 0.5 {
		return
	}
	v.Slack += shrinking
	// 视口内可见行收起后最多只需要一屏末尾空白即可稳住当前位置，避免连续折叠把空白无限累加。
	if viewH := v.SelQuote.ListRect.H; viewH > 0 && v.Slack > viewH {
		v.Slack = viewH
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

// settledReplyDoc 返回或惰性构建缓存的 PreparedDocument；不足切分阈值时返回 nil。
func (m *ChatMessage) SettledReplyDoc() *markdown.PreparedDocument {
	if !m.ReplyChunkReady() || len(m.Text) < ReplyChunkMinBytes {
		return nil
	}
	if m.ReplyChunks == nil || m.ReplyChunksText != m.Text {
		m.ReplyChunks = markdown.PrepareDocument(m.Text, parser.Default, ReplyChunkMinBytes, ReplyChunkMinBlocks, ReplyChunkTargetWeight)
		m.ReplyChunksText = m.Text
	}
	if m.ReplyChunks.ChunkCount() <= 1 {
		return nil
	}
	return m.ReplyChunks
}

// selectionQuoteSnapshot 用于在根观察器先收起、浮条自身观察器紧接着命中时同步恢复锚点，
// 避免浮条首次渲染当帧 Bounds 尚未提交时被误判为点击外部。
type SelectionQuoteSnapshot struct {
	HasAnchor     bool
	AnchorLocalX  float32
	AnchorTopDocY float32
	AnchorSpanH   float32
	ReadyAt       time.Time
	Dismissed     bool
}

// selectionQuoteState 跟踪消息流划词「引用到输入框」浮条的指针锚点与显隐生命周期。
// MyGo v0.10.0 的 SelectedTexts 仅提供文本范围不含屏幕矩形，因此用指针起止点加滚动内容坐标
// 锚定选区位置，并通过 Overlay + AttachTo 在顶边空间不足时自动翻到选区下方。
type SelectionQuoteState struct {
	ListRect     ui.Rect
	CardWidth    float32
	ClickingCard bool
	PrevSnapshot SelectionQuoteSnapshot

	Pressing   bool
	Clicks     int
	DownMods   ui.Modifiers
	DownLocalX float32
	DownDocY   float32

	HasAnchor       bool
	AnchorLocalX    float32
	AnchorTopDocY   float32
	AnchorSpanH     float32
	ReadyAt         time.Time
	Dismissed       bool
	KeyboardPending bool
	LastQuote       string
}

func (s *SelectionQuoteState) Dismiss() {
	s.Pressing = false
	s.ClickingCard = false
	s.HasAnchor = false
	s.KeyboardPending = false
	s.ReadyAt = time.Time{}
	s.Dismissed = true
}

func (s *SelectionQuoteState) Reset() {
	s.Dismiss()
	s.Dismissed = false
	s.LastQuote = ""
}

func (s *SelectionQuoteState) ObserveRootInput(ev ui.InputEvent, scrollY, lineH float32) {
	switch ev.Kind {
	case ui.InputPointerDown:
		s.PrevSnapshot = SelectionQuoteSnapshot{
			HasAnchor:     s.HasAnchor,
			AnchorLocalX:  s.AnchorLocalX,
			AnchorTopDocY: s.AnchorTopDocY,
			AnchorSpanH:   s.AnchorSpanH,
			ReadyAt:       s.ReadyAt,
			Dismissed:     s.Dismissed,
		}
		s.ClickingCard = false
		s.Pressing = false
		s.HasAnchor = false
		s.KeyboardPending = false
		s.ReadyAt = time.Time{}
		s.Dismissed = true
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
			s.ReadyAt = ev.Time.Add(SelectionDoubleClickWait)
		} else {
			s.ReadyAt = time.Time{}
		}
	}
}

func (s *SelectionQuoteState) ObserveListInput(ev ui.InputEvent, scrollY float32) {
	switch ev.Kind {
	case ui.InputPointerDown:
		if ev.Button == 0 && !s.ClickingCard {
			s.Pressing = true
			s.Dismissed = false
			s.KeyboardPending = false
			s.Clicks = ev.Clicks
			s.DownMods = ev.Mods
			s.DownLocalX = ev.X
			s.DownDocY = ev.Y + scrollY
			s.HasAnchor = false
			s.ReadyAt = time.Time{}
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
		s.HasAnchor = s.PrevSnapshot.HasAnchor
		s.AnchorLocalX = s.PrevSnapshot.AnchorLocalX
		s.AnchorTopDocY = s.PrevSnapshot.AnchorTopDocY
		s.AnchorSpanH = s.PrevSnapshot.AnchorSpanH
		s.ReadyAt = s.PrevSnapshot.ReadyAt
		s.Dismissed = s.PrevSnapshot.Dismissed
		s.ClickingCard = true
	}
}
