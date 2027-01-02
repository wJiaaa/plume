// entry.go 定义 transcript 原子业务包的控制器视图壳、窗格参数化入口与键作用域辅助，以及复制回答时带上本轮展示过的网页。
package transcript

import (
	"encoding/json"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/composer"
	chatmd "plume/internal/app/chat/markdown"
	chatrun "plume/internal/app/chat/running"
	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/chat/transcript/cards"
	"plume/internal/app/chat/transcript/viewport"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	stateplugins "plume/internal/app/state/extensions/plugins"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/theme"
)

type transcriptColMetrics struct{ padLeft, padRight, bubbleMaxW float32 }

type transcriptRowCtx struct {
	view              *state.SessionView
	cp                *pane.ChatPane
	vp                *statetranscript.TranscriptViewport
	mdOpts            *markdown.Options
	readSnap          func() transcriptSnap
	readCols          func() transcriptColMetrics
	readHoveredTurn   func() int
	readFollow        func() bool
	lastReplyRevealed *ui.Signal[bool]
	initialMsgIDs     map[int]bool
	arriveTracker     *anim.UserBubbleArriveTracker
	replyTracker      *anim.ReplyEntranceTracker
	turnTracker       *viewport.TurnAnchorTracker
	jumpFlash         *viewport.JumpFlashTracker
	tailHandoff       *chatrun.HandoffState
	mountedAtInit     bool
	chips             *transcriptChipRegistry
}

// clearOfReply 让 key 这一行避开正在输出的回复：回复的行高还没追上正文时，排在它后面的内容一起下移同样的距离。
// sameRow 为真表示内容就在回复所在的行内、位于正文之下。
func (rc *transcriptRowCtx) clearOfReply(key string, sameRow bool) s.Attr {
	return ui.LivePose(func() s.Transform {
		msgID, px := rc.vp.ReplySpill.Watch()
		if px < 0.5 {
			return s.Transform{}
		}
		passed := false
		for _, it := range ui.Untrack(rc.readSnap).items {
			isReply := it.Kind == statetranscript.ItemReply && it.Msg != nil && it.Msg.Id == msgID
			if it.Key == key {
				if passed || sameRow && isReply {
					return s.Transform{Y: px}
				}
				break
			}
			passed = passed || isReply
		}
		return s.Transform{}
	})
}

// CardsHost 复用 cards.Host 契约（经 transcript 转发，满足 shell 导入白名单）。
type CardsHost = cards.Host

// VisiblePluginCards 汇总单帧虚拟列表视口内可见的外部插件卡片标识，供壳层驱动离屏 WebView 回收。
type VisiblePluginCards struct {
	CallIDs             map[string]struct{}
	DeliverySeqs        map[int]struct{}
	ConversationCardIDs map[string]struct{}
}

// PluginSlotsHost 封装对话流回合页脚、回复动作、对话富卡片与划词动作的插件窄回调契约。
type PluginSlotsHost struct {
	HasTurnFooter                 func(sessionID string) bool
	BuildTurnFooter               func(sessionID string) bool
	BuildReplyActions             func(sessionID string) bool
	BuildReplyActionsForTarget    func(sessionID, targetID string) bool
	HasActiveReplyActionForTarget func(sessionID, targetID string) bool
	HasConversationCards          func(sessionID string) bool
	BuildConversationCards        func(stateplugins.ConversationCardReq) bool
	SelectionActions              func(stateplugins.SelectionActionReq) []stateplugins.SelectionActionItem
	// PageCopy 返回工具结果所展示网页的文字与截图，供复制回答时一并带上。
	PageCopy func(sessionID string, details json.RawMessage) (text string, png []byte, ok bool)
}

// Deps 声明 transcript 包对跨业务域与外层控制器的显式回调依赖，取代隐式 state.Bus 访问。
type Deps struct {
	Composer *composer.Host
	Markdown *chatmd.Host
	Running  *chatrun.Host
	Tools    *chattools.Host
	Cards    *cards.Host
	PluginSlotsHost

	AddQuote                                             func(rawText, from string)
	AskInSideChat                                        func(sessionID, rawText, from string)
	CanAskInSideChat                                     func(sessionID string) bool
	ExportSessionDiagnostic                              func(sessionID string)
	OpenMemoryPreview                                    func(path, title string)
	SyncSessionWindowDraft, OpenSession, ContinueSession func(string)
	EnsureSessionLoaded                                  func(string)
	RetryLastTurnFor                                     func(string)
	OverlayState                                         statewf.OverlayStateReader
	ContinueCurrent                                      func()
	FocusPane                                            func(target *pane.ChatPane)
	AttachFilePaths                                      func(cp *pane.ChatPane, paths []string)
	BuildBackdropLayer                                   func(scope string)
	BuildEnvironmentCard                                 func(sv *state.SessionView, width float32)
	RequestRevertMessage                                 func(cp *pane.ChatPane, m *statetranscript.ChatMessage, isLastUser bool)
	BeginInlineEdit, ForkAtMessage, SubmitInlineEdit     func(cp *pane.ChatPane, m *statetranscript.ChatMessage)
	CancelInlineEdit                                     func(m *statetranscript.ChatMessage)
	MediaThumbBitmapState                                func(path string, maxSide int) (*ui.Bitmap, bool)
	SyncVisiblePluginCards                               func(paneID, sessionID string, visible VisiblePluginCards)
	TaskProjection                                       TaskProjectionProvider
	OnOpenTask                                           func(sessionID, taskID string)
	OnStopTask                                           func(sessionID, taskID string)
	SelectedTaskID                                       func(sessionID string) string
}

// Host 组合 transcript 域宿主的外部依赖 Deps 与主线程独占的放字时间线状态。
type Host struct {
	Deps

	// replyPaces 按会话记插件正文正在放字的时间线（见 session_markdown.go），只在 UI 主线程读写。
	replyPaces map[string]*replyPace
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

// BuildChatPane 为当前激活窗格渲染主对话区（等价于 BuildChatPaneFor(a, h, a.ActivePane())）。
func BuildChatPane(a *state.App, h *Host) {
	newView(a, h).buildChatPaneFor(a.ActivePane())
}

// BuildChatPaneFor 为指定 ChatPane 渲染会话与键完全隔离的对话主窗格（供单屏、M1 双分屏与 M2 子会话复用）。
func BuildChatPaneFor(a *state.App, h *Host, cp *pane.ChatPane) {
	newView(a, h).buildChatPaneFor(cp)
}

// BuildThinkingBlock 为当前渲染窗格（优先当前窗口 RenderPane，回落 ActivePane）绘制思考过程块。
func BuildThinkingBlock(a *state.App, h *Host, sv *state.SessionView, m *statetranscript.ChatMessage, live bool) {
	cp := a.CurrentWindow().RenderPane
	if cp == nil {
		cp = a.ActivePane()
	}
	newView(a, h).buildThinkingBlockFor(sv, cp, m, live)
}

// BuildTranscript 为当前激活窗格渲染消息流列表。
func BuildTranscript(a *state.App, h *Host, sv *state.SessionView) {
	newView(a, h).buildTranscriptForWithDock(sv, a.ActivePane(), nil, false)
}

// BuildTranscriptFor 为指定 ChatPane 渲染会话与键隔离的消息流列表。
func BuildTranscriptFor(a *state.App, h *Host, sv *state.SessionView, cp *pane.ChatPane) {
	newView(a, h).buildTranscriptForWithDock(sv, cp, nil, false)
}

func paneID(cp *pane.ChatPane) string {
	if cp != nil {
		return cp.ID
	}
	return ""
}
func paneScopedKey(cp *pane.ChatPane, name string) string {
	if cp != nil {
		return cp.ScopedKey(name)
	}
	return name
}
func paneSessionID(cp *pane.ChatPane, sv *state.SessionView) string {
	if cp != nil && cp.SessionID != "" {
		return cp.SessionID
	}
	if sv != nil && sv.Id != "" {
		return sv.Id
	}
	return ""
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
func palAccent(r ui.Reader[theme.Palette]) func() s.Color {
	return theme.ColorOf(r, func(p theme.Palette) s.Color { return p.Accent })
}
func localeMsgsReader() func() locales.Messages {
	c := ui.Current()
	return func() locales.Messages { return locales.In(c.Locale()) }
}
func absFillStyles(extra ...s.Attr) []s.Attr {
	attrs := make([]s.Attr, 0, 5+len(extra))
	attrs = append(attrs, s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0))
	return append(attrs, extra...)
}

const userBubbleBudgetCapRunes = 600

// transcriptRoundWeightsCached 按轻量整型签名缓存每回合字符权重，避免滚动/切窗热路径全量重复 utf8.RuneCountInString 扫描。
func transcriptRoundWeightsCached(v *state.SessionView) []int {
	if v == nil || len(v.Messages) == 0 {
		return nil
	}
	sig := uint64(14695981039346656037)
	for _, m := range v.Messages {
		if m == nil {
			sig = kit.FnvMixUint64(sig, 0)
			continue
		}
		sig = kit.FnvMixBool(sig, m.Mine)
		sig = kit.FnvMixBool(sig, m.BubbleExpanded)
		sig = kit.FnvMixUint64(sig, uint64(m.Id))
		sig = kit.FnvMixUint64(sig, uint64(len(m.Text)))
		sig = kit.FnvMixUint64(sig, uint64(len(m.DisplayText)))
	}
	if v.RoundWeights.Valid && v.RoundWeights.Count == len(v.Messages) && v.RoundWeights.Sig == sig {
		return v.RoundWeights.Values
	}
	w := transcriptRoundWeights(v.Messages)
	v.RoundWeights.Valid = true
	v.RoundWeights.Sig = sig
	v.RoundWeights.Count = len(v.Messages)
	v.RoundWeights.Values = w
	return w
}

// transcriptRoundWeights 计算每个回合的有效展示字符权重，供双上限动态窗口在长文会话里自动收紧默认轮数。
func transcriptRoundWeights(messages []*statetranscript.ChatMessage) []int {
	if len(messages) == 0 {
		return nil
	}
	var weights []int
	for roundStart := 0; roundStart < len(messages); {
		roundEnd := roundStart + 1
		for roundEnd < len(messages) && !isRegularUserMsg(messages[roundEnd]) {
			roundEnd++
		}
		w := 0
		for k := roundStart; k < roundEnd; k++ {
			if m := messages[k]; m == nil {
				continue
			} else if m.Mine {
				r := utf8.RuneCountInString(m.SpokenText())
				if !m.BubbleExpanded && r > userBubbleBudgetCapRunes {
					r = userBubbleBudgetCapRunes
				}
				w += r
			} else {
				w += utf8.RuneCountInString(m.Text)
			}
		}
		weights, roundStart = append(weights, w), roundEnd
	}
	return weights
}

func isRegularUserMsg(m *statetranscript.ChatMessage) bool {
	return m != nil && m.Mine && !m.Steered && m.Delivery == nil && !cards.IsBackgroundCommandDelivery(m) && !cards.IsSpawnedReportDelivery(m)
}
func isHumanUserMsg(m *statetranscript.ChatMessage) bool {
	return isRegularUserMsg(m) && m.Delivery == nil && m.Peer == nil
}

// isRelayUserBubble 判断携带 Delivery 的用户侧消息是否应以用户气泡而非后台投递行呈现：
// 因为侧边聊天派单与 Steward 远程渠道消息本质上是发往主会话的用户指令，需要保留正常用户气泡样式；
// 而子智能体回报（plume.subagents）等后台交付走 BuildDeliveryRow 紧凑投递行。
func isRelayUserBubble(m *statetranscript.ChatMessage) bool {
	if m == nil {
		return false
	}
	if strings.TrimSpace(m.FromPlugin) == "plume.side-chat" {
		return true
	}
	return m.Delivery != nil && strings.EqualFold(strings.TrimSpace(m.Delivery.Kind), "steward")
}

// countTranscriptRounds 按与 buildTranscriptItemsInternal 一致的切轮规则统计会话总回合数。
func countTranscriptRounds(messages []*statetranscript.ChatMessage) (rounds int) {
	for i, m := range messages {
		if i == 0 || isRegularUserMsg(m) {
			rounds++
		}
	}
	return rounds
}

// skipTranscriptRound 在跳过窗外前置回合时轻量同步时间分隔、模型切换基准与已消费压缩行，不触发 Markdown 拆块解析。
func skipTranscriptRound(roundMsgs []*statetranscript.ChatMessage, compactionRuns []session.CompactionRun, emittedRun []bool, prevMsgTime *time.Time, lastCompletedModel *string) {
	maxSeq := -1
	for _, m := range roundMsgs {
		if m == nil {
			continue
		}
		if !m.CreatedAt.IsZero() {
			*prevMsgTime = m.CreatedAt
		}
		if !m.Mine && m.Done && m.ModelID != "" {
			*lastCompletedModel = m.ModelID
		}
		if m.Seq < 0 {
			maxSeq = math.MaxInt
		} else if m.Seq > maxSeq {
			maxSeq = m.Seq
		}
	}
	if maxSeq < 0 {
		return
	}
	for rIdx := range compactionRuns {
		if !emittedRun[rIdx] && compactionRuns[rIdx].AfterSeq >= 0 && compactionRuns[rIdx].AfterSeq <= maxSeq {
			emittedRun[rIdx] = true
		}
	}
}

// appendTranscriptTailIfNeeded 仅在窗口触及末尾时挂载运行行或停机/失败续写槽。
func appendTranscriptTailIfNeeded(
	items []statetranscript.TranscriptItem,
	messages []*statetranscript.ChatMessage,
	running, hasStopTail, hasIncompleteTodos bool,
) []statetranscript.TranscriptItem {
	var lastTurn []*statetranscript.ChatMessage
	for j := len(messages) - 1; j >= 0; j-- {
		if messages[j].Mine {
			if isRegularUserMsg(messages[j]) {
				break
			}
			continue
		}
		lastTurn = append([]*statetranscript.ChatMessage{messages[j]}, lastTurn...)
	}
	var lastReply *statetranscript.ChatMessage
	if len(lastTurn) > 0 {
		lastReply = lastTurn[len(lastTurn)-1]
	}
	needTail := running || hasStopTail || hasIncompleteTodos || (lastReply != nil && (!lastReply.Done || lastReply.Stopped || lastReply.Failed != ""))
	if !needTail {
		return items
	}
	return appendOrEmbedTranscriptTail(items, lastTurn, lastReply, running)
}

const (
	// tailDefaultTopGap 是尾槽紧跟在助手正文、工具组或状态卡片下方时的紧凑上间距，与 embedded-tail 一致。
	tailDefaultTopGap float32 = 6
	// tailAfterUserTopGap 是等待态运行指示行直接紧跟用户消息时的上间距，与首段 ItemReply 的 TopGap=12 对齐以消除切正文下坠。
	tailAfterUserTopGap float32 = 12
)

func newTranscriptTailItem(lastTurn []*statetranscript.ChatMessage, lastReply *statetranscript.ChatMessage, running bool) statetranscript.TranscriptItem {
	return newTranscriptTailItemWithGap(lastTurn, lastReply, running, tailDefaultTopGap)
}

func newTranscriptTailItemWithGap(lastTurn []*statetranscript.ChatMessage, lastReply *statetranscript.ChatMessage, running bool, topGap float32) statetranscript.TranscriptItem {
	return statetranscript.TranscriptItem{
		Kind:          statetranscript.ItemTail,
		Key:           "transcript-tail",
		TopGap:        topGap,
		RoundIdx:      -1,
		TurnMessages:  lastTurn,
		LastReplyMsg:  lastReply,
		SessionActive: running,
	}
}

// detachEmbeddedTail 将宿主行上内嵌的运行/续写尾槽拆出为独立 ItemTail，
// 同时清空宿主行的 TurnMessages/LastReplyMsg 防触发 ui.List 误判重建，保留 SessionActive 供工具组读取 tailLive。
func detachEmbeddedTail(item *statetranscript.TranscriptItem) (statetranscript.TranscriptItem, bool) {
	if item == nil || !item.HasTail {
		return statetranscript.TranscriptItem{}, false
	}
	tail := newTranscriptTailItem(item.TurnMessages, item.LastReplyMsg, item.SessionActive)
	item.HasTail = false
	item.TurnMessages = nil
	item.LastReplyMsg = nil
	return tail, true
}

func appendOrEmbedTranscriptTail(
	items []statetranscript.TranscriptItem,
	lastTurn []*statetranscript.ChatMessage,
	lastReply *statetranscript.ChatMessage,
	running bool,
) []statetranscript.TranscriptItem {
	topGap := tailDefaultTopGap
	if len(items) > 0 {
		switch items[len(items)-1].Kind {
		case statetranscript.ItemReply, statetranscript.ItemToolGroup, statetranscript.ItemThinking, statetranscript.ItemRetry:
			last := &items[len(items)-1]
			last.HasTail = true
			last.TurnMessages = lastTurn
			last.LastReplyMsg = lastReply
			last.SessionActive = running
			return items
		case statetranscript.ItemUser:
			topGap = tailAfterUserTopGap
		}
	}
	return append(items, newTranscriptTailItemWithGap(lastTurn, lastReply, running, topGap))
}

func snapPrecededByUser(sn transcriptSnap, key string) bool {
	for i := 1; i < len(sn.items); i++ {
		if sn.items[i].Key == key {
			return sn.items[i-1].Kind == statetranscript.ItemUser
		}
	}
	return false
}

func (rc *transcriptRowCtx) consumeReplyHandoff(m *statetranscript.ChatMessage, rowKey string) *chatrun.HandoffSnapshot {
	// tailHandoff 归属当前 transcript 实例且仅在渲染过活跃等待行后记录，因此首轮发送（即使 m.Id 在首帧已入 initialMsgIDs）也能平滑交接。
	if rc == nil || rc.tailHandoff == nil || m == nil || m.Done {
		return nil
	}
	if !snapPrecededByUser(ui.Untrack(rc.readSnap), rowKey) {
		return nil
	}
	snap, ok := rc.tailHandoff.Consume(m.Id)
	if !ok {
		return nil
	}
	return &snap
}

func recordVisiblePluginCardItem(it statetranscript.TranscriptItem, sessionID string, sv *state.SessionView, out *VisiblePluginCards) {
	switch it.Kind {
	case statetranscript.ItemToolGroup:
		for _, tc := range it.GroupMembers {
			if tc.Call != nil && tc.Call.Id != "" {
				if out.CallIDs == nil {
					out.CallIDs = map[string]struct{}{}
				}
				out.CallIDs[tc.Call.Id] = struct{}{}
			}
		}
	case statetranscript.ItemUser:
		if it.Msg != nil && (it.Msg.Delivery != nil || cards.IsSpawnedReportDelivery(it.Msg)) && !isRelayUserBubble(it.Msg) && it.Msg.Seq >= 0 {
			if out.DeliverySeqs == nil {
				out.DeliverySeqs = map[int]struct{}{}
			}
			out.DeliverySeqs[it.Msg.Seq] = struct{}{}
		}
	case statetranscript.ItemReply:
		if it.ReplyChunkIdx == 0 && it.Msg != nil && it.Msg.Delivery != nil && it.Msg.Seq >= 0 {
			if out.DeliverySeqs == nil {
				out.DeliverySeqs = map[int]struct{}{}
			}
			out.DeliverySeqs[it.Msg.Seq] = struct{}{}
		}
	case statetranscript.ItemConversationCard:
		cardID := sessionID
		if cardID == "" && sv != nil {
			cardID = sv.UiKey()
		}
		if cardID != "" {
			if out.ConversationCardIDs == nil {
				out.ConversationCardIDs = map[string]struct{}{}
			}
			out.ConversationCardIDs[cardID] = struct{}{}
		}
	}
}

func (a *view) syncVisiblePluginCardsForSnap(
	cp *pane.ChatPane,
	sid string,
	view *state.SessionView,
	listEl *ui.ListElement[statetranscript.TranscriptItem, string],
	sn transcriptSnap,
) {
	if a.host.SyncVisiblePluginCards == nil {
		return
	}
	var vis VisiblePluginCards
	first, last := listEl.Visible()
	if last <= first {
		first, last = 0, len(sn.listItems)
	}
	for i := max(0, viewport.ItemOfRow(sn.turns, first)); i < min(len(sn.items), viewport.ItemOfRow(sn.turns, last)); i++ {
		recordVisiblePluginCardItem(sn.items[i], sid, view, &vis)
	}
	a.host.SyncVisiblePluginCards(paneID(cp), sid, vis)
}
func boolFloat(b bool) float32 {
	if b {
		return 1
	}
	return 0
}

func computeRoundBaseOptsSig(compactionRuns []session.CompactionRun, opts transcriptBuildOpts) uint64 {
	h := uint64(14695981039346656037)
	h = kit.FnvMixBool(h, opts.ShowThinking)
	h = kit.FnvMixBool(h, opts.StripFollowup)
	h = kit.FnvMixUint64(h, opts.ReplyTransformVer)
	h = mixProviderPricingSig(h, opts.Providers, opts.PluginProviders)
	h = kit.FnvMixUint64(h, uint64(len(compactionRuns)))
	for _, r := range compactionRuns {
		h = kit.FnvMixBool(kit.FnvMixString(kit.FnvMixString(kit.FnvMixString(kit.FnvMixString(kit.FnvMixString(h, r.ID), r.Status), r.Via), r.Note), r.Error), r.Manual)
		h = kit.FnvMixUint64(kit.FnvMixUint64(kit.FnvMixUint64(kit.FnvMixUint64(h, uint64(r.Retries)), uint64(r.BeforeMsgs)), uint64(r.AfterMsgs)), uint64(r.AfterSeq))
	}
	return h
}

func computeRoundCacheSig(b *transcriptItemBuilder, baseOptsSig uint64, roundStart, roundEnd, roundIdx, turn int) uint64 {
	h := kit.FnvMixUint64(kit.FnvMixUint64(baseOptsSig, uint64(roundIdx)), uint64(turn))
	h = kit.FnvMixBool(h, len(b.items) > 0)
	h = kit.FnvMixUint64(h, uint64(b.prevMsgTime.UnixNano()))
	h = kit.FnvMixString(h, b.lastCompletedModel)
	lastUserRel := -1
	if b.lastUserIdx >= roundStart && b.lastUserIdx < roundEnd {
		lastUserRel = b.lastUserIdx - roundStart
	}
	h = kit.FnvMixUint64(h, uint64(lastUserRel))
	for _, em := range b.emittedRun {
		h = kit.FnvMixBool(h, em)
	}
	h = kit.FnvMixUint64(h, uint64(roundEnd-roundStart))
	for k := roundStart; k < roundEnd; k++ {
		m := b.messages[k]
		h = transcriptMessageSig(h, m)
		for _, tc := range m.ToolCalls {
			if tc == nil {
				continue
			}
			args := tc.EnsureParsedArgs()
			h = kit.FnvMixUint64(kit.FnvMixString(h, tc.StableKey()), uint64(tc.DurationMs))
			h = kit.FnvMixBool(kit.FnvMixString(h, args.JobID), args.BashKill)
			if tc.Name == "bash_output" && args.JobID != "" {
				h = kit.FnvMixString(h, b.jobDescs[args.JobID])
			}
		}
	}
	return h
}

func diffEmittedRuns(before, after []bool) []int {
	var out []int
	for i := range after {
		if after[i] && (i >= len(before) || !before[i]) {
			out = append(out, i)
		}
	}
	return out
}

func (a *view) scanChatFindMatches(view *state.SessionView, cp *pane.ChatPane, query string, msgs locales.Messages) []pane.ChatFindMatch {
	if view == nil || query == "" {
		return nil
	}
	sid := paneSessionID(cp, view)
	isChild := cp != nil && cp.IsChild()
	stripFollowup := !isChild && a.app.NativeUIEnabled()
	if stripFollowup && sid != "" {
		if sum, ok := a.app.FindSession(sid); ok && sum.IsChild() {
			stripFollowup = false
		}
	}
	var replyTransform func(string) string
	if a.app.PluginRules.HasReplyTransforms() {
		replyTransform = a.app.PluginRules.ApplyReplyTransforms
	}
	resolveSess := a.resolveBubbleSessionFor(msgs)
	return chatmd.ScanSessionMessagesForFind(chatmd.FindScanSpec{
		Messages:       view.Messages,
		Query:          query,
		StripFollowup:  stripFollowup,
		FileLink:       chatmd.SearchFileLinkFor(a.app, a.host.Markdown, a.app.SessionCWD(sid), sid),
		ReplyTransform: replyTransform,
		IsRegularUser:  isRegularUserMsg,
		IsHiddenDelivery: func(m *statetranscript.ChatMessage) bool {
			if cards.IsBackgroundCommandDelivery(m) {
				return true
			}
			return (m.Delivery != nil || cards.IsSpawnedReportDelivery(m)) && !isRelayUserBubble(m)
		},
		IsSuppressedReply: func(m *statetranscript.ChatMessage) bool {
			return isChildSuppressedReply(view, cp, m)
		},
		UserSpokenText: func(m *statetranscript.ChatMessage) string {
			disp := m.DisplayText
			if cp != nil && cp.Child.UserText != nil {
				disp = paneUserText(cp, m)
			}
			return kit.ResolveSentBubbleWithSessions(m.Text, disp, m.Images, m.FileRefs, msgs, resolveSess).Spoken
		},
	})
}

func anchoredTurnRowSpec(
	c *ui.Context,
	vp *statetranscript.TranscriptViewport,
	snapMemo *ui.Memo[transcriptSnap],
	msgID int,
	rows viewport.TurnRows,
	bumpWindow func(),
	trackInner func(ui.Element),
	renderContentRow func(statetranscript.TranscriptItem) ui.Element,
) viewport.AnchoredTurnRowSpec {
	return viewport.AnchoredTurnRowSpec{
		Context:  c,
		Viewport: vp,
		MsgID:    msgID,
		Rows:     rows,
		ReadTurnSpan: func(id int) viewport.RowSpan {
			return viewport.FindTurnSpan(snapMemo.Get().turns, id)
		},
		ReadMinHeight: func(id int) float32 {
			if sn := snapMemo.Get(); sn.turnAnchorMsgID == id {
				return sn.turnMinH
			}
			return 0
		},
		BumpWindow:       bumpWindow,
		TrackInner:       trackInner,
		RenderContentRow: renderContentRow,
	}
}
