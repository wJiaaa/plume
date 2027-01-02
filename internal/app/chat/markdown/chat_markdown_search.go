// chat_markdown_search.go 负责将窗格查找状态接入 Markdown 高亮选项，并按渲染一致性扫描会话正文匹配项。
package markdown

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/app/chat/filelink"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent/workflow"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

// FindScanSpec 描述会话内容查找扫描的消息列表、文本转换规则与过滤回调。
type FindScanSpec struct {
	Messages          []*statetranscript.ChatMessage
	Query             string
	StripFollowup     bool
	FileLink          func(dest, label string) (markdown.FileLink, bool)
	ReplyTransform    func(string) string
	UserSpokenText    func(m *statetranscript.ChatMessage) string
	IsRegularUser     func(m *statetranscript.ChatMessage) bool
	IsHiddenDelivery  func(m *statetranscript.ChatMessage) bool
	IsSuppressedReply func(m *statetranscript.ChatMessage) bool
}

// SearchFileLinkFor 返回与对话 Markdown 渲染一致的只读 FileLink 解析器，
// 供查找计数与高亮按真实文件签标题/行号及 session:// 实时标题对齐。
func SearchFileLinkFor(a *state.App, h *Host, cwd, sessionID string) func(dest, label string) (markdown.FileLink, bool) {
	if a == nil {
		return nil
	}
	v := newView(a, h)
	return func(dest, label string) (markdown.FileLink, bool) {
		if fl, ok, handled := v.sessionFileLinkFor(dest, label, nil, false); handled {
			return fl, ok
		}
		ref := filelink.ResolveWorkspaceFileRefFor(a, v.host.FileLink, cwd, sessionID, dest, theme.TryCurrentUI())
		if !ref.Ok {
			return markdown.FileLink{}, false
		}
		caption, line := filelink.MarkdownFileLinkCaption(ref, label)
		return markdown.FileLink{Label: caption, Line: line}, true
	}
}

// attachPaneSearchHighlight 为目标窗格的消息 Markdown 选项绑定响应式查找高亮读取器。
// 查找未打开或当前消息无高亮词时返回零值，避免非命中消息在翻页时被无效重绘。
func attachPaneSearchHighlight(opts *markdown.Options, cp *pane.ChatPane, msgID int, kind OptionKind, pal ui.Reader[theme.Palette]) {
	if opts == nil || cp == nil || msgID == 0 || (kind != KindReply && kind != KindBubble) {
		return
	}
	find := cp.EnsureFind()
	opts.Search = func() markdown.SearchHighlight {
		_ = find.WatchRev()
		q := find.QuerySignal().Get()
		if !find.Open || q == "" {
			return markdown.SearchHighlight{}
		}
		cur := pal.Get()
		hl := markdown.SearchHighlight{
			Query:            q,
			ActiveBlockIdx:   -1,
			ActiveOccInBlock: -1,
			MatchBg:          cur.Warning.Alpha(theme.Lerp(0.24, 0.30, cur.DarkMix)),
			ActiveBg:         cur.Warning.Alpha(theme.Lerp(0.58, 0.68, cur.DarkMix)),
		}
		if act, ok := find.ActiveMatch(); ok && act.MsgID == msgID {
			hl.ActiveBlockIdx = act.BlockIdx
			hl.ActiveOccInBlock = act.OccInBlock
			hl.ScrollGen = find.ScrollGen
		}
		return hl
	}
}

func (h *Host) readScrubHubForPane(a *state.App, paneKey, sessionID string) *markdown.ReadScrubHub {
	if h == nil {
		return nil
	}
	if paneKey == "" {
		paneKey = sessionID
	}
	if h.cache.readScrubHubs == nil {
		h.cache.readScrubHubs = make(map[string]*markdown.ReadScrubHub)
	}
	hub := h.cache.readScrubHubs[paneKey]
	if hub == nil {
		hub = markdown.NewReadScrubHub(nil)
		h.cache.readScrubHubs[paneKey] = hub
	}
	hub.SetOnSeek(func(anchor markdown.ReadAnchor) {
		if a == nil || a.PluginSurfaces == nil || anchor.ID == "" {
			return
		}
		_ = a.PluginSurfaces.SubmitReplyHighlightSeek(sessionID, anchor.ID)
	})
	return hub
}

func matchReadHighlightForMessage(snap pluginsurface.ReplyHighlightSnapshot, msgSeq int) (isActiveMsg bool, participates bool) {
	if msgSeq <= 0 {
		return false, false
	}
	hl := snap.Highlight
	if hl.MessageSeq > 0 {
		isActiveMsg = hl.MessageSeq == msgSeq
	} else if snap.ActiveTarget != "" {
		isActiveMsg = snap.ActiveTarget == fmt.Sprintf("seq:%d", msgSeq)
	}
	if isActiveMsg {
		return true, true
	}
	for _, a := range hl.Anchors {
		if a.MessageSeq == msgSeq {
			return false, true
		}
	}
	return false, false
}

// attachPaneReadHighlight 为助手回复 Markdown 视图绑定响应式朗读实时高亮与窗格级跨分块拖拽跳转协调器。
// 仅订阅细粒度 ReplyHighlightRev() 与主题色板，非目标消息直接返回零值，实现零无关重绘与严格分屏隔离。
func attachPaneReadHighlight(
	a *state.App,
	h *Host,
	opts *markdown.Options,
	cp *pane.ChatPane,
	sessionID string,
	msgID int,
	kind OptionKind,
	pal ui.Reader[theme.Palette],
) {
	if a == nil || a.PluginSurfaces == nil || opts == nil || msgID == 0 || kind != KindReply {
		return
	}
	paneKey := sessionID
	if cp != nil && cp.ID != "" {
		paneKey = cp.ID
	}
	opts.ReadScrub = h.orEmpty().readScrubHubForPane(a, paneKey, sessionID)
	opts.ReadHighlight = func() markdown.ReadHighlight {
		_ = a.PluginSurfaces.ReplyHighlightRev()
		snap, ok := a.PluginSurfaces.ActiveReplyHighlight(sessionID)
		if !ok {
			return markdown.ReadHighlight{}
		}
		view := a.Views[sessionID]
		m := findOwnerMessage(view, msgID)
		if m == nil || m.Seq < 0 {
			return markdown.ReadHighlight{}
		}
		msgSeq := m.Seq + 1
		isActiveMsg, participates := matchReadHighlightForMessage(snap, msgSeq)
		if !participates {
			return markdown.ReadHighlight{}
		}
		hl := snap.Highlight
		curPal := pal.Get()
		anchors := make([]markdown.ReadAnchor, 0, len(hl.Anchors))
		for _, anc := range hl.Anchors {
			anchors = append(anchors, markdown.ReadAnchor{
				ID:         anc.ID,
				MessageSeq: anc.MessageSeq,
				Sentence:   anc.Sentence,
				Occurrence: anc.Occurrence,
				BlockKind:  anc.BlockKind,
				BlockIndex: anc.BlockIndex,
				Summary:    anc.Summary,
				Badge:      anc.Badge,
			})
		}
		if !isActiveMsg {
			// 同回合另一段消息在当前未朗读时仅声明归属序号，方便跨工具调用拖拽跳转回前段正文。
			return markdown.ReadHighlight{
				Active:     false,
				MessageSeq: msgSeq,
				Anchors:    anchors,
				Colors:     theme.ResolveReadHighlightColors(curPal, hl.Dimmed),
			}
		}
		return markdown.ReadHighlight{
			Active:             true,
			MessageSeq:         msgSeq,
			Sentence:           hl.Sentence,
			SentenceOccurrence: hl.SentenceOccurrence,
			Focus:              hl.Focus,
			FocusOccurrence:    hl.FocusOccurrence,
			BlockKind:          hl.BlockKind,
			BlockIndex:         hl.BlockIndex,
			BlockBadge:         hl.BlockBadge,
			Summary:            hl.Summary,
			Energy:             hl.Energy,
			Dimmed:             hl.Dimmed,
			Seekable:           hl.Seekable,
			DragTip:            hl.DragTip,
			Anchors:            anchors,
			Colors:             theme.ResolveReadHighlightColors(curPal, hl.Dimmed),
		}
	}
}

// ChatFindMessagesSig 计算会话消息正文快照的轻量签名，供查找条仅在正文实际变化时重扫命中。
func ChatFindMessagesSig(view *state.SessionView) uint64 {
	if view == nil {
		return 0
	}
	h := kit.FnvMixUint64(14695981039346656037, uint64(len(view.Messages)))
	for _, m := range view.Messages {
		if m == nil {
			h = kit.FnvMixUint64(h, 0)
			continue
		}
		raw := m.Text
		if !m.Done && m.Stream != nil {
			if live := m.Stream.Text.Peek(); len(live) > len(raw) {
				raw = live
			}
		}
		h = kit.FnvMixBool(kit.FnvMixUint64(h, uint64(m.Id)), m.Done)
		h = kit.FnvMixUint64(h, uint64(len(raw)))
		if len(raw) <= 32 {
			h = kit.FnvMixString(h, raw)
		} else {
			mid := len(raw) / 2
			h = kit.FnvMixString(h, raw[:16])
			h = kit.FnvMixString(h, raw[mid-4:mid+4])
			h = kit.FnvMixString(h, raw[len(raw)-16:])
		}
		h = kit.FnvMixUint64(h, uint64(len(m.DisplayText)))
	}
	return h
}

// ScanSessionMessagesForFind 按对话流时间顺序扫描用户气泡与助手正文（含代码块与表格），
// 产出与 ui.List 行键及 Markdown 块索引严格对齐的命中列表。
func ScanSessionMessagesForFind(spec FindScanSpec) []pane.ChatFindMatch {
	if spec.Query == "" || len(spec.Messages) == 0 {
		return nil
	}
	var out []pane.ChatFindMatch
	roundIdx := 0
	for i, m := range spec.Messages {
		if m == nil {
			continue
		}
		if i > 0 && spec.IsRegularUser != nil && spec.IsRegularUser(m) {
			roundIdx++
		}
		if m.Mine {
			out = appendUserFindMatches(out, m, roundIdx, spec)
			continue
		}
		out = appendReplyFindMatches(out, m, roundIdx, spec)
	}
	return out
}

func appendUserFindMatches(out []pane.ChatFindMatch, m *statetranscript.ChatMessage, roundIdx int, spec FindScanSpec) []pane.ChatFindMatch {
	if spec.IsHiddenDelivery != nil && spec.IsHiddenDelivery(m) {
		return out
	}
	if m.Peer != nil && len(m.Peer.Letters) > 0 {
		return out
	}
	spoken := m.SpokenText()
	if spec.UserSpokenText != nil {
		spoken = spec.UserSpokenText(m)
	}
	if strings.TrimSpace(spoken) == "" {
		return out
	}
	// 与用户气泡挂载 InlineTokens + bindRichMarkdownOptions 一致：启用 ExtDollarMath 且关闭 ExtMentions。
	ext := (parser.Default | parser.ExtDollarMath) &^ parser.ExtMentions
	hits := markdown.FindMatches(spoken, ext, spec.Query, chatSearchOptions(spec, false))
	if len(hits) == 0 {
		return out
	}
	itemKey := fmt.Sprintf("user-%d", m.Id)
	for _, h := range hits {
		out = append(out, pane.ChatFindMatch{
			RoundIdx:   roundIdx,
			MsgID:      m.Id,
			ItemKey:    itemKey,
			BlockIdx:   h.BlockIdx,
			OccInBlock: h.OccInBlock,
			IsUser:     true,
		})
	}
	return out
}

func appendReplyFindMatches(out []pane.ChatFindMatch, m *statetranscript.ChatMessage, roundIdx int, spec FindScanSpec) []pane.ChatFindMatch {
	if m.Delivery != nil || (m.Peer != nil && len(m.Peer.Letters) > 0) {
		return out
	}
	if spec.IsSuppressedReply != nil && spec.IsSuppressedReply(m) {
		return out
	}
	raw := m.Text
	if !m.Done && m.Stream != nil {
		if live := m.Stream.Text.Peek(); len(live) > len(raw) {
			raw = live
		}
	}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	src := raw
	if spec.StripFollowup && len(m.ToolCalls) == 0 {
		src = workflow.ResolveReplyTail(src).DisplayText
	}
	src = StripRedraws(spec.Messages, m, src)
	if spec.ReplyTransform != nil {
		src = spec.ReplyTransform(src)
	}
	searchOpts := chatSearchOptions(spec, true)
	if doc := m.SettledReplyDocFor(src); doc != nil {
		for _, h := range doc.FindMatches(spec.Query, searchOpts) {
			out = append(out, pane.ChatFindMatch{
				RoundIdx:   roundIdx,
				MsgID:      m.Id,
				ItemKey:    fmt.Sprintf("reply-%d-c%d", m.Id, h.ChunkIdx),
				BlockIdx:   h.BlockIdx,
				OccInBlock: h.OccInBlock,
			})
		}
		return out
	}
	hits := markdown.FindMatches(src, parser.Default|parser.ExtDollarMath, spec.Query, searchOpts)
	if len(hits) == 0 {
		return out
	}
	itemKey := fmt.Sprintf("reply-%d", m.Id)
	for _, h := range hits {
		out = append(out, pane.ChatFindMatch{
			RoundIdx:   roundIdx,
			MsgID:      m.Id,
			ItemKey:    itemKey,
			BlockIdx:   h.BlockIdx,
			OccInBlock: h.OccInBlock,
		})
	}
	return out
}

func chatSearchOptions(spec FindScanSpec, isReply bool) markdown.SearchOptions {
	return markdown.SearchOptions{
		HardBreaks: true,
		FileLink:   spec.FileLink,
		InlineMath: true,
		SkipCodeBlock: func(lang string) bool {
			switch strings.ToLower(strings.TrimSpace(lang)) {
			case "mermaid", "ui":
				return true
			case "choices":
				return isReply
			default:
				return false
			}
		},
	}
}
