package main

import (
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/llm"
	"plume/internal/locales"
	"plume/internal/markdown"
)

// freshWindow 内发生的变化才播入场：消息流是 List，行滚出再滚回来会重新构建，不能每次都重播。
const freshWindow = 400 * time.Millisecond

const (
	// backToLatestThreshold 对齐旧 Plume follow.ts 的 AWAY_THRESHOLD：距底超过 160px 才显按钮，避免贴底轻滚闪烁。
	backToLatestThreshold float32 = 160
	// transcriptBottomInset 对齐旧 Plume scroll.css 的 --plume-bottom-inset（32px 按钮 + 12px 底距），不压最后一行消息。
	transcriptBottomInset float32 = 44
	// timeSeparatorPause 对齐旧 Plume question-navigation.ts 的 PAUSE_MS（30 分钟）。
	timeSeparatorPause = 30 * time.Minute
	// questionNavLimit 对齐旧 Plume question-navigation.ts 的 QUESTION_LIMIT（最多同时排 15 道刻痕）。
	questionNavLimit = 15
	// bubbleFoldAt / bubbleFoldTo 对齐旧 Plume BubbleText.tsx：超过 14 行自动折成 10 行并化开最后 3 行。
	bubbleFoldAt = 14
	bubbleFoldTo = 10
	// selectionDoubleClickWait 对齐旧 Plume QuoteMenu.tsx 的 DOUBLE_CLICK_WAIT：双击松开后等第三下，避免三击先闪再弹。
	selectionDoubleClickWait = 320 * time.Millisecond
	// selectionQuoteGap 是划词「引用到输入框」浮条与选区上/下沿之间的呼吸缝。
	selectionQuoteGap float32 = 6
)

// transcriptFollowFlow 跟踪转录内容长高速率，对齐 Electron useFollowBottom.ts 的自适应刚度公式
// （FLOW_TAU=800ms、CHASE_LAG=36px、TAU_MIN=12ms、TAU_MAX=60ms、BOOST=1400）：
// 慢速逐行输出时给更柔和的长周期（~430ms）把每行台阶连成平缓上移；高速突发输出时自动收紧周期（最低 120ms）不落后。
type transcriptFollowFlow struct {
	lastMaxY float32
	amount   float64
	at       time.Time
	since    time.Time
	anim     ui.Animation
}

const (
	followFlowTauMs = 800.0
	followChaseLag  = 36.0
	followChaseMax  = 200.0
	followTauMinMs  = 12.0
	followTauMaxMs  = 60.0
	followBoost     = 1400.0
	followDurMin    = 120 * time.Millisecond
	followDurMax    = 440 * time.Millisecond
)

func (v *sessionView) updateFollowAnimation(now time.Time) *ui.Animation {
	f := &v.followFlow
	maxY := v.scrollState.MaxY
	grew := float64(maxY - f.lastMaxY)
	if f.at.IsZero() {
		f.at = now
		f.since = now
	}
	dtMs := max(0.0, float64(now.Sub(f.at))/float64(time.Millisecond))
	kept := f.amount * math.Exp(-dtMs/followFlowTauMs)
	added := 0.0
	if f.lastMaxY > 0 && grew >= 1 && grew <= followChaseMax {
		added = grew
	}
	if added > 0 && kept < 1 {
		f.since = now
	}
	f.amount = kept + added
	f.at = now
	f.lastMaxY = maxY

	elapsedMs := max(150.0, float64(now.Sub(f.since))/float64(time.Millisecond))
	windowMs := followFlowTauMs * (1 - math.Exp(-elapsedMs/followFlowTauMs))
	rate := f.amount / windowMs // px/ms
	lag := max(0.0, float64(v.scrollState.MaxY-v.scrollState.Y))

	omega := min(1.0/followTauMinMs, max(1.0/followTauMaxMs, (3.0*rate)/followChaseLag, (lag-followChaseLag)/followBoost))
	// Electron 为双级弹簧（omega + 2*omega），等效单级临界阻尼周期约为 2π * 1.15 / omega。
	durMs := (2 * math.Pi * 1.15) / omega
	dur := time.Duration(math.Round(durMs)) * time.Millisecond
	dur = min(followDurMax, max(followDurMin, dur))
	f.anim = ui.Animation{Spring: ui.SpringOptions{Duration: dur}}
	return &f.anim
}

// 对话区：消息流（含时间分隔线、回合归并、顶部/底部渐隐、左侧放大镜问题导航、划词引用、
// 用户气泡 Markdown+折叠+原地编辑、无框思考流水行、工具组、连接重试/继续行、底部统一运行行）
// 和输入框（含无套娃排队条、多引文签、56px 图片/32px 文件附件条、拖放蒙版、上下文圆环、思考档位）。
// 欢迎页在 welcome.go，工具组与审批/权限在 chat_tools.go。

// buildChatPane 画右边的对话卡片：没有消息时是欢迎页，有了是消息流加底部输入框，整区支持文件拖放蒙版。
func (a *app) buildChatPane(c *ui.Context, p palette) {
	m := locales.In(c.Locale())
	view := a.currentView()
	pane := ui.Column(c.Key("chat-pane")).Grow(1).MinWidth(0).FillHeight().Background(p.shell).Bind(&a.chatPaneHandle)
	if files := pane.DroppedFiles(); len(files) > 0 {
		a.attachFilePaths(files)
	}
	dragOver := pane.FileDragOver()

	pane.Children(func() {
		if a.errorText != "" {
			ui.Row(c.Key("error-banner")).FillWidth().Padding(8, 16).Gap(8).AlignItems(ui.Center).Background(p.danger.Alpha(0.10)).
				Transition(motion.Collapse()).Children(func() {
				ui.Text(c, a.errorText).FontSize(12.5).TextColor(p.danger).Selectable().Grow(1).MinWidth(0)
				dismiss := ui.ButtonBase(c.Key("error-dismiss")).Size(22, 22).Radius(p.rSM).Center().Cursor(ui.CursorPointer).Label(m.CommonDismissToast())
				dismiss.Children(func() {
					ui.Icon(c, iconClose).Size(12, 12).TextColor(p.danger)
				})
				dismiss.OnClick(func() { a.errorText = "" })
			})
		}
		switch {
		case view != nil && view.loading:
			// 冷会话加载记录期间保留消息区占位与底部输入框，避免从欢迎页切入时整页空白闪一下。
			ui.Box(c.Key("transcript-wrap")).Grow(1).MinHeight(0).FillWidth()
			a.buildComposer(c, p, false)
		case view == nil || len(view.messages) == 0:
			a.buildWelcome(c, p)
		default:
			a.buildTranscript(c, view, p)
			a.buildComposer(c, p, false)
		}

		// 拖放文件悬停在整个对话区上时的柔和蒙版（对齐旧 Plume .plume-drop-overlay）。
		if dragOver {
			overlayBg := ui.RGBA(0, 0, 0, 0.36).Mix(p.accent.Alpha(0.28), 0.22)
			pillBg := p.accent.Mix(ui.RGB(0, 0, 0), 0.28)
			ui.Box(c.Key("chat-drop-overlay")).Absolute().Fill().ZIndex(50).Center().
				Background(overlayBg).IgnoreInput(true).Transition(motion.BackdropFade()).Children(func() {
				ui.Box(c).Padding(7, 16).Radius(p.rBtn).Background(pillBg).
					Border(1, p.accent.Alpha(0.60)).Shadow(0, 8, 32, 0, ui.RGBA(0, 0, 0, 0.35)).Children(func() {
					ui.Text(c, m.ChatDropToAttach()).FontSize(14).FontWeight(500).TextColor(ui.RGB(255, 255, 255))
				})
			})
		}
	})
}

type transcriptItemKind int

const (
	itemUser transcriptItemKind = iota
	itemThinking
	itemToolGroup
	itemRetry
	itemReply
	// itemFooter 是收尾那句的页脚单独成的一行（对齐旧 Plume grouping.ts 的 Run.trailer）：
	// 收尾那句后面还跟着这一轮的活时，页脚接在这一轮最后一行后面，不留在话底下。
	itemFooter
	itemTail
	// itemSlack 是贴底收起时垫在列表末尾的虚拟空白行：不塞进 List 的 Padding，
	// 避免 border-box 最小高度（padTop+padBottom）把 List 本身撑破视口盖住输入框。
	itemSlack
)

// turnFooterStats 汇总一轮对话的墙钟耗时、纯出字耗时、请求数与输出 token（对齐旧 Plume turns.ts TurnStats）。
type turnFooterStats struct {
	totalDuration  time.Duration
	modelDuration  time.Duration
	decodeDuration time.Duration
	outputTokens   int
	requestCount   int
}

type transcriptItem struct {
	kind          transcriptItemKind
	key           string
	topGap        float32
	turn          int
	msg           *chatMessage
	isLastUser    bool
	showTimeSep   bool
	groupKey      string
	groupMembers  []toolGroupMember
	showActions   bool
	isTurnTail    bool
	turnStats     *turnFooterStats
	thinkingLive  bool
	hasTail       bool           // 将运行行/续写槽直接嵌在当前末尾内容行底部，确保 ui.List.glideToEnd 跟踪本行增长
	turnMessages  []*chatMessage // 供末尾状态槽计算运行行与暂停/失败续写状态
	lastReplyMsg  *chatMessage   // 供末尾状态槽追踪流式进度与失败/停止状态
	sessionActive bool
}

// buildTranscriptItems 把原始消息流按旧版 Plume TurnWork / grouping.ts / turn-blocks.ts 规则组织为渲染行：
//   - 会话第一条、间隔 ≥30 分钟或跨天的用户消息上方加时间分隔线；
//   - 同一轮内连续的工作工具（explore/files/terminal）以及穿插其中的思考聚合为统一 Step（不再每换类就拆碎）；
//   - 推理落在哪一段就算哪一段：前面有一段活就挂在那一段上，前面还没有活就等下一次调用开新的一段，
//     一直没等到调用的才自己一行；showThinking 为假时推理整个不画（对齐 withoutThinking）；
//   - 重试留痕（waiting/recovered/stopped）持久保留在对应步；
//   - 页脚只挂在一轮收尾那句有话的回复上（对齐 Run.closes），这一轮还在跑时不挂；
//     收尾那句后面还跟着这一轮的活时，页脚单独一行接在这一轮最后（对齐 Run.trailer）；
//   - 列表末尾统一挂载运行行 / 暂停或失败续写行。
func buildTranscriptItems(messages []*chatMessage, running, showThinking bool) []transcriptItem {
	lastUserIdx := -1
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].mine {
			lastUserIdx = i
			break
		}
	}

	var items []transcriptItem
	var prevMsgTime time.Time

	emitTurn := func(turnMsgs []*chatMessage, isLastTurn bool, turn int) {
		if len(turnMsgs) == 0 {
			return
		}
		stats := computeTurnStats(turnMsgs)
		gapBefore := func(gap float32) float32 {
			if len(items) == 0 {
				return 0
			}
			return gap
		}

		// 这一轮的收尾是最后一条落定的回复（交给工具的、还在写的都不是）；它有话、这一轮也不在跑，才挂页脚。
		// 一条回答常常是好几条回复——说要做什么、调工具、再说下一件——每条都挂一行的话，一句回答底下盖了四次时间。
		footerAt := -1
		if !(running && isLastTurn) {
			for i := len(turnMsgs) - 1; i >= 0; i-- {
				if replySettled(turnMsgs[i]) {
					if strings.TrimSpace(turnMsgs[i].text) != "" {
						footerAt = i
					}
					break
				}
			}
		}
		// 收尾那句后面这一轮还有活（被停下的回复末尾那几个调用）：页脚整个搬到这一轮最后，话底下不留。
		trailer := false
		if footerAt >= 0 {
			for _, later := range turnMsgs[footerAt:] {
				if len(later.toolCalls) > 0 {
					trailer = true
				}
			}
		}

		// 在本轮内收集连续工作流成员（工具调用 + 穿插思考），对齐 turn-blocks.ts joins()。
		var pendingMembers []toolGroupMember
		var pendingCat string
		var pendingKey string
		flushTools := func() {
			if len(pendingMembers) == 0 {
				return
			}
			items = append(items, transcriptItem{
				kind:         itemToolGroup,
				key:          "tgrp-" + pendingKey,
				topGap:       gapBefore(10),
				turn:         turn,
				groupKey:     pendingKey,
				groupMembers: pendingMembers,
			})
			pendingMembers = nil
			pendingCat = ""
			pendingKey = ""
		}

		// 前面还没有活时想过的推理：等下一次调用来开一段；等不到（接着说了话、这一轮到头了）就各自一行。
		var thoughts []*chatMessage
		settleThoughts := func() {
			for _, tm := range thoughts {
				items = append(items, transcriptItem{
					kind:         itemThinking,
					key:          fmt.Sprintf("think-%d", tm.id),
					topGap:       gapBefore(10),
					turn:         turn,
					msg:          tm,
					thinkingLive: thinkingStillWriting(tm),
				})
			}
			thoughts = nil
		}

		appendToolCalls := func(msgID int, calls []*toolCallEntry) {
			for idx, tc := range calls {
				// 命令还没生成出来的调用先不归类，命令到齐时直接出现在它该在的那一段里（对齐 turn-blocks.ts unclassified）。
				if isUnclassifiedPendingTool(tc) {
					continue
				}
				cat := tc.category()
				if len(pendingMembers) > 0 && pendingCat != cat && !(toolCategoryMerges(pendingCat) && toolCategoryMerges(cat)) {
					flushTools()
				}
				if len(pendingMembers) == 0 {
					pendingCat = cat
					if tc.id != "" {
						pendingKey = fmt.Sprintf("%d-%s-%d", msgID, tc.id, idx)
					} else {
						pendingKey = fmt.Sprintf("%d-%s-%d", msgID, tc.name, idx)
					}
					for _, tm := range thoughts {
						pendingMembers = append(pendingMembers, toolGroupMember{thinkingMsg: tm, thinkingLive: thinkingStillWriting(tm)})
					}
					thoughts = nil
				} else if toolCategoryMerges(cat) {
					pendingCat = cat
				}
				pendingMembers = append(pendingMembers, toolGroupMember{call: tc})
			}
		}

		for i, m := range turnMsgs {
			isNewest := isLastTurn && i == len(turnMsgs)-1
			hasText := strings.TrimSpace(m.text) != ""

			// 重试发生在这一步的回复流出来之前，排在它的推理前面；它把前后两段活隔开（对齐 HiccupRow 是一行）。
			if hasVisibleRetryRows(m) {
				settleThoughts()
				flushTools()
				items = append(items, transcriptItem{
					kind:   itemRetry,
					key:    fmt.Sprintf("retry-%d", m.id),
					topGap: gapBefore(8),
					turn:   turn,
					msg:    m,
				})
			}

			// 推理落在哪一段就算哪一段，放下就不再挪：挂在一段活后面的推理就是那一段的。
			if showThinking && m.thinking != "" {
				if len(pendingMembers) > 0 {
					pendingMembers = append(pendingMembers, toolGroupMember{thinkingMsg: m, thinkingLive: thinkingStillWriting(m)})
				} else {
					thoughts = append(thoughts, m)
				}
			}

			if hasText {
				settleThoughts()
				flushTools()
				var itemStats *turnFooterStats
				if i == footerAt {
					itemStats = stats
				}
				items = append(items, transcriptItem{
					kind:        itemReply,
					key:         fmt.Sprintf("reply-%d", m.id),
					topGap:      gapBefore(10),
					turn:        turn,
					msg:         m,
					showActions: i == footerAt && !trailer,
					isTurnTail:  isNewest,
					turnStats:   itemStats,
				})
			}

			if len(m.toolCalls) > 0 {
				appendToolCalls(m.id, m.toolCalls)
			}
		}
		settleThoughts()
		flushTools()
		if trailer {
			items = append(items, transcriptItem{
				kind:      itemFooter,
				key:       fmt.Sprintf("footer-%d", turnMsgs[footerAt].id),
				topGap:    4,
				turn:      turn,
				msg:       turnMsgs[footerAt],
				turnStats: stats,
			})
		}
	}

	// 按用户消息切分回合；turn 是第几轮，收尾页脚单独成行时按它认整轮悬停。
	turn := 0
	i := 0
	for i < len(messages) {
		m := messages[i]
		if m.mine {
			turn++
			showTime := prevMsgTime.IsZero() ||
				m.createdAt.Sub(prevMsgTime) >= timeSeparatorPause ||
				!sameCalendarDay(prevMsgTime, m.createdAt)
			gap := float32(16)
			if len(items) == 0 {
				gap = 0
			}
			items = append(items, transcriptItem{
				kind:        itemUser,
				key:         fmt.Sprintf("user-%d", m.id),
				topGap:      gap,
				turn:        turn,
				msg:         m,
				isLastUser:  i == lastUserIdx,
				showTimeSep: showTime,
			})
			prevMsgTime = m.createdAt
			i++
			continue
		}

		start := i
		for i < len(messages) && !messages[i].mine {
			prevMsgTime = messages[i].createdAt
			i++
		}
		turnMsgs := messages[start:i]
		emitTurn(turnMsgs, i == len(messages), turn)
	}

	// 末尾状态槽：仅挂在转录最底，统一负责运行行（RunningRow）或停下/失败后的续写行（ResumeRow）。
	var lastTurn []*chatMessage
	for j := len(messages) - 1; j >= 0; j-- {
		if messages[j].mine {
			break
		}
		lastTurn = append([]*chatMessage{messages[j]}, lastTurn...)
	}
	var lastReply *chatMessage
	if len(lastTurn) > 0 {
		lastReply = lastTurn[len(lastTurn)-1]
	}
	needTail := running || (lastReply != nil && (!lastReply.done || lastReply.stopped || lastReply.failed != ""))
	if needTail {
		// 当末尾行是本轮活跃内容块（回复/工具组/思考/重试）时，将运行行/续写槽嵌在该行底部，
		// 保持 PaddingTop(6) + Height(24) = 30dp（与操作栏 Gap(4)+Height(26)=30dp 等高）。
		// 这样流式折行、工具加行直接增大 items[n-1] 高度，ui.List.glideToEnd 的 FollowAnimation 才能全程平滑滑行，
		// 避免独立 itemTail 占据 items[n-1] 导致上方长高被忽略而每行单帧硬顶。
		embeddable := false
		if len(items) > 0 {
			switch items[len(items)-1].kind {
			case itemReply, itemToolGroup, itemThinking, itemRetry:
				embeddable = true
			}
		}
		if embeddable {
			last := &items[len(items)-1]
			last.hasTail = true
			last.turnMessages = lastTurn
			last.lastReplyMsg = lastReply
			last.sessionActive = running
		} else {
			items = append(items, transcriptItem{
				kind:          itemTail,
				key:           "transcript-tail",
				topGap:        6,
				turnMessages:  lastTurn,
				lastReplyMsg:  lastReply,
				sessionActive: running,
			})
		}
	}
	return items
}

func sameCalendarDay(a, b time.Time) bool {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	return ay == by && am == bm && ad == bd
}

// replySettled 对齐旧 Plume turns.ts settled：这条回复停在了这里（正常答完、出错、被停下），
// 而不是还在写或交给了工具、后面还有。
func replySettled(m *chatMessage) bool {
	if !m.done {
		return false
	}
	return len(m.toolCalls) == 0 || m.stopped || m.failed != ""
}

// thinkingStillWriting 对齐旧 Plume turn-blocks.ts thinkingLive：推理还在写，后面什么都还没有。
func thinkingStillWriting(m *chatMessage) bool {
	return !m.done && strings.TrimSpace(m.text) == "" && len(m.toolCalls) == 0
}

func hasVisibleRetryRows(m *chatMessage) bool {
	if m == nil {
		return false
	}
	if m.retry != nil {
		return true
	}
	for _, r := range m.retries {
		if r.outcome != "gave_up" {
			return true
		}
	}
	return false
}

func computeTurnStats(turnMsgs []*chatMessage) *turnFooterStats {
	if len(turnMsgs) == 0 {
		return nil
	}
	var firstStart, lastEnd, prevEnd time.Time
	var halted time.Duration
	var modelSum, decodeSum time.Duration
	var outTokens, reqCount int
	for _, m := range turnMsgs {
		if !m.startedAt.IsZero() {
			if firstStart.IsZero() || m.startedAt.Before(firstStart) {
				firstStart = m.startedAt
			}
			// 若上一步曾暂停或失败，扣掉人回来点「继续」前的等待空窗（对齐 turns.ts Clock.halted）。
			if !prevEnd.IsZero() && m.startedAt.After(prevEnd) {
				if gap := m.startedAt.Sub(prevEnd); gap > 30*time.Second {
					halted += gap
				}
			}
		}
		if !m.finishedAt.IsZero() {
			if lastEnd.IsZero() || m.finishedAt.After(lastEnd) {
				lastEnd = m.finishedAt
			}
			if m.stopped || m.failed != "" {
				prevEnd = m.finishedAt
			} else {
				prevEnd = time.Time{}
			}
		}
		if !m.startedAt.IsZero() && !m.finishedAt.IsZero() && m.finishedAt.After(m.startedAt) {
			reqCount++
			dur := m.finishedAt.Sub(m.startedAt)
			modelSum += dur
			if !m.firstWordAt.IsZero() && m.finishedAt.After(m.firstWordAt) {
				decodeSum += m.finishedAt.Sub(m.firstWordAt)
			} else {
				decodeSum += dur
			}
		}
		if m.outputTokens > 0 {
			outTokens += m.outputTokens
		} else if strings.TrimSpace(m.text) != "" {
			outTokens += estimateTokens(m.text)
		}
	}
	if firstStart.IsZero() || lastEnd.IsZero() || !lastEnd.After(firstStart) {
		return nil
	}
	total := lastEnd.Sub(firstStart) - halted
	if total < modelSum {
		total = modelSum
	}
	return &turnFooterStats{
		totalDuration:  total,
		modelDuration:  modelSum,
		decodeDuration: decodeSum,
		outputTokens:   outTokens,
		requestCount:   reqCount,
	}
}

// chatColumnInsets 给出对话列宽 width 下消息流和输入框共用的左右留白，两者靠同一组数在任何栏宽下都左右对齐。
// 栏窄于 520 时问题导航贴边，两边对称 28；放得开时左边留 48 给问题导航，右边按剩余空间在 24 到 48 之间补齐，
// 栏宽够放正文上限加两侧 48 时正文居中。旧 Plume 的输入框固定左右 24，栏宽小于 maxW+96 时会和正文错开，这里不照搬。
func chatColumnInsets(width, maxW float32) (left, right float32) {
	if width < 520 {
		return 28, 28
	}
	return 48, min(max(width-maxW-48, 24), 48)
}

func transcriptItemsSignature(messages []*chatMessage, running, showThinking bool) uint64 {
	h := uint64(14695981039346656037)
	h = fnvMixBool(h, running)
	h = fnvMixBool(h, showThinking)
	h = fnvMixUint64(h, uint64(len(messages)))
	for _, m := range messages {
		h = fnvMixUint64(h, uint64(m.id))
		h = fnvMixBool(h, m.mine)
		h = fnvMixBool(h, m.done)
		h = fnvMixBool(h, m.stopped)
		h = fnvMixBool(h, m.failed != "")
		h = fnvMixUint64(h, uint64(len(m.text)))
		h = fnvMixBool(h, strings.TrimSpace(m.text) != "")
		h = fnvMixBool(h, m.thinking != "")
		h = fnvMixBool(h, hasVisibleRetryRows(m))
		h = fnvMixUint64(h, uint64(m.createdAt.UnixNano()))
		h = fnvMixUint64(h, uint64(m.startedAt.UnixNano()))
		h = fnvMixUint64(h, uint64(m.firstWordAt.UnixNano()))
		h = fnvMixUint64(h, uint64(m.finishedAt.UnixNano()))
		h = fnvMixUint64(h, uint64(m.outputTokens))
		h = fnvMixUint64(h, uint64(len(m.toolCalls)))
		for _, tc := range m.toolCalls {
			h = fnvMixString(h, tc.id)
			h = fnvMixString(h, tc.name)
			h = fnvMixBool(h, tc.pending)
			h = fnvMixBool(h, tc.done)
			h = fnvMixBool(h, isUnclassifiedPendingTool(tc))
			h = fnvMixString(h, tc.category())
		}
	}
	return h
}

func (v *sessionView) transcriptItemsCached(running, showThinking bool) []transcriptItem {
	sig := transcriptItemsSignature(v.messages, running, showThinking)
	if v.transcriptCacheValid && v.transcriptCacheSig == sig && v.transcriptCacheCount == len(v.messages) {
		return v.transcriptCacheItems[:len(v.transcriptCacheItems):len(v.transcriptCacheItems)]
	}
	items := buildTranscriptItems(v.messages, running, showThinking)
	v.transcriptCacheItems = items
	v.transcriptCacheSig = sig
	v.transcriptCacheCount = len(v.messages)
	v.transcriptCacheValid = true
	return items[:len(items):len(items)]
}

// buildTranscript 画消息流：时间分隔线、回合归并、顶部/底部轻渐隐、左侧放大镜问题导航、划词引用和正圆「回到底部」。
func (a *app) buildTranscript(c *ui.Context, view *sessionView, p palette) {
	msgs := locales.In(c.Locale())
	a.md.Theme = a.replyMarkdownTheme(p)
	a.md.WrapCode = true
	a.md.ShareSelection = true
	// 出字的节奏归 streamPace（buildReplySegment 只交给它放出来的前缀）：
	// Direct 直接放出当前前缀、不叠第二层 CatchUp/carry 抖动；
	// CompleteTail 对齐 Electron stream-tail.ts 补齐/暂缓末尾未闭合标记并在露出时从 0% 起淡入；
	// Phrase=32ms 配合 Fade=400ms 让 60/120Hz 屏上新字首帧透明度压在 ≤8%（消除 100ms 大组末字 25–30% 实色蹦出）；
	// Rush=120ms 在流式结束时干净收尾。
	a.md.Reveal = &markdown.Reveal{
		Unit:         markdown.ByCharacter,
		Fade:         paceFade,
		Phrase:       32 * time.Millisecond,
		Rush:         120 * time.Millisecond,
		Direct:       true,
		CompleteTail: true,
	}
	now := c.Now()
	a.syncReturnToBottom(view, now)
	running := view.cancel != nil
	items := view.transcriptItemsCached(running, a.prefs.ShowThinking)

	maxW := a.chatMaxWidth()
	sessionKey := view.uiKey()
	wrap := ui.Box(c.Key("transcript-wrap")).Grow(1).MinHeight(0).FillWidth()
	// 记录上一帧 itemSlack 是否实际参与构建与测量：若在视口和 overscan 之外，它未按 view.slack 计入 MaxY，
	// 此时视口下方已有足够正文，锁定结束后可直接清零，避免用虚拟列表估算行高算出假余量。
	slackMeasured := ui.Local(wrap, "slack-measured-"+sessionKey, func() float32 { return 0 })

	// 读者刚点开、收起了一段时按住位置；末尾还垫着空白时也不跟，新内容先填进空白，填满了才往下推。
	holding := now.Before(view.holdUntil)
	if holding {
		c.After(view.holdUntil.Sub(now))
	} else if view.slack > 0 {
		// 空白只留视口里还用得着的那截：当前位置要它撑着的部分。往上滚、内容长高都让它缩，只缩不长。
		// Y、MaxY 是上一帧带着这块空白排出来的；已在顶部、整页放得下或空白行不在视口附近时无需垫底空白。
		needed := float32(0)
		if *slackMeasured > 0 && view.scrollState.Y > 0.5 && view.scrollState.MaxY > 0.5 {
			needed = max(0, view.scrollState.Y-view.scrollState.MaxY+*slackMeasured)
		}
		if needed < view.slack-0.5 {
			view.slack = needed
		}
		if view.slack < 0.5 {
			view.slack = 0
		}
	}
	if view.slack > 0 {
		items = append(items, transcriptItem{
			kind: itemSlack,
			key:  "transcript-slack",
		})
	}
	view.listState.Key = func(i int) any {
		if i >= 0 && i < len(items) {
			return items[i].key
		}
		return i
	}
	view.listState.FollowEnd = !holding && view.slack == 0
	view.listState.FollowAnimation = view.updateFollowAnimation(now)

	// 从欢迎页刚切回会话的首帧，新挂载的 transcript-wrap 尚未提交几何尺寸，回退到常驻的 chat-pane 宽度，
	// 避免首帧按 0 宽度退化到窄窗留白 (28,28) 与 240px 气泡宽度并在下一帧水平/滚动闪跳。
	width := wrap.Bounds().W
	if width <= 0 {
		width = a.chatPaneHandle.Bounds(c).W
	}
	padLeft, padRight := chatColumnInsets(width, maxW)
	bubbleColMaxW := max(float32(240), min(maxW, max(float32(240), width-padLeft-padRight)))

	// 跟踪末尾流式渐显是否完成，防止答完后末尾还在淡入时提前把运行行收走或闪回。
	lastReplyRevealed := true
	// 指针停在第几轮的哪一行上：单独成行的收尾页脚跟着整轮悬停显出来（对齐旧 Plume group/turn）。
	// 页脚是那一轮的最后一行，同一轮的行都先于它构建；开这一轮的那句人话不在过程里，不算。
	hoveredTurn := -1
	selectedFrom := "assistant"
	var focusedRowRect ui.Rect

	*slackMeasured = 0
	wrap.Children(func() {
		sessionHost := ui.Box(c.Key("transcript-session-" + sessionKey)).Fill()
		freshMount := isFreshMount(c, sessionHost)
		var listEl ui.Element
		sessionHost.Children(func() {
			listEl = ui.List(c.Key("transcript-"+sessionKey), &view.listState, len(items), func(i int) {
				it := items[i]
				if it.kind == itemSlack {
					*slackMeasured = view.slack
					ui.Box(c).FillWidth().Height(view.slack)
					return
				}
				rowEl := ui.Row(c).FillWidth().Justify(ui.Center).Padding(it.topGap, padRight, 0, padLeft)
				if it.kind != itemUser && rowEl.Hovered() {
					hoveredTurn = it.turn
				}
				if rowEl.FocusWithin() {
					if it.kind == itemUser {
						selectedFrom = "user"
					}
					focusedRowRect = rowEl.Bounds()
				}
				rowEl.Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).MaxWidth(maxW).Children(func() {
						switch it.kind {
						case itemUser:
							if it.showTimeSep {
								a.buildConversationTime(c, it.msg.createdAt, now, p)
							}
							a.buildUserBubble(c, view, it.msg, it.isLastUser, running, freshMount, bubbleColMaxW, p)
						case itemThinking:
							a.buildThinkingBlock(c, view, it.msg, it.thinkingLive, p)
						case itemToolGroup:
							a.buildToolGroup(c, view, it.groupKey, it.groupMembers, p)
						case itemRetry:
							a.buildRetryRow(c, view, it.msg, p)
						case itemReply:
							revealed := a.buildReplySegment(c, it.msg, it.showActions, it.turnStats, running, p)
							if it.isTurnTail {
								lastReplyRevealed = revealed
							}
						case itemFooter:
							footer := ui.Column(c.Key(fmt.Sprintf("footer-wrap-%d", it.msg.id))).FillWidth()
							turnHovered := hoveredTurn == it.turn
							footer.Children(func() {
								a.buildReplyActions(c, it.msg, footer, turnHovered, it.turnStats, running, p)
							})
						case itemTail:
							a.buildTranscriptTail(c, view, it.turnMessages, it.lastReplyMsg, it.sessionActive, lastReplyRevealed, p)
						}
						if it.hasTail {
							ui.Column(c.Key("embedded-tail")).FillWidth().Padding(6, 0, 0, 0).Children(func() {
								a.buildTranscriptTail(c, view, it.turnMessages, it.lastReplyMsg, it.sessionActive, lastReplyRevealed, p)
							})
						}
					})
				})
			}).Fill().Padding(20, 0, transcriptBottomInset, 0).TrackScroll(&view.scrollState).Selectable().
				Scrollbars(false)
		})
		listRect := listEl.Bounds()
		view.selQuote.listRect = listRect
		listEl.ObserveInput(func(ev ui.InputEvent) {
			view.selQuote.observeListInput(ev, view.scrollState.Y)
		})
		// 内置滚动条悬停不加宽，换成自绘的 .plume-thumb（见 plumeScrollThumb）。
		plumeScrollThumb(c, "transcript-thumb-"+sessionKey, &view.scrollState, listRect.H, wrap.Hovered(), a.reduceMotion(c), p)

		// 划词右键菜单：有选中文字时首项提供「引用到输入框」，并保留原生复制与全选（对齐 QuoteMenu）。
		selectedParts := listEl.SelectedTexts()
		selectedQuote := joinSelectedTexts(selectedParts)
		listEl.ContextMenu(func(m *ui.Menu) {
			if selectedQuote != "" {
				if m.Item(msgs.ChatQuoteToComposer()).Chosen() {
					a.addQuote(c, selectedQuote, selectedFrom)
					view.selQuote.dismiss()
				}
				m.Separator()
			}
			m.EditItems()
		})

		if view.returning && !view.scrollState.Scrolling() {
			view.returning = false
			view.listState.ScrollToEnd()
		}

		// 到达底部时清零离底未读计数。
		distanceToBottom := view.scrollState.MaxY - view.scrollState.Y
		away := !view.listState.AtEnd() && !view.returning && distanceToBottom > backToLatestThreshold
		if view.listState.AtEnd() || distanceToBottom <= 8 {
			view.unreadWhileAway = 0
		}

		// 顶/底 8 段 ease-out 滚动渐隐：高度随已滚距离线性长出（顶 0→32px、底 0→48px，对齐 scroll.css）。
		if view.scrollState.Y > 0.5 {
			topFadeH := min(float32(32), view.scrollState.Y)
			ui.Box(c.Key("transcript-fade-top")).Absolute().Top(0).Left(0).Right(0).Height(topFadeH).
				IgnoreInput(true).ZIndex(10).Draw(func(painter *ui.Painter, r ui.Rect) {
				painter.FillGradient(r, plumeEdgeFadeGradient(p.shell, 180), 0)
			})
		}
		if distanceToBottom > 1 && !view.listState.AtEnd() {
			botFadeH := min(float32(48), distanceToBottom)
			ui.Box(c.Key("transcript-fade-bottom")).Absolute().Bottom(0).Left(0).Right(0).Height(botFadeH).
				IgnoreInput(true).ZIndex(10).Draw(func(painter *ui.Painter, r ui.Rect) {
				painter.FillGradient(r, plumeEdgeFadeGradient(p.shell, 0), 0)
			})
		}

		// 划词选中后在选区正上方浮出「引用到输入框」浮条（与右键菜单互补，空间不足自动翻到下方并随滚动更新）。
		a.buildSelectionQuotePopover(c, view, listEl, listRect, focusedRowRect, selectedQuote, selectedFrom, now, p)

		// 左侧放大镜式问题导航（>= 2 个用户提问时显示，对齐旧 Plume QuestionNav.tsx）。
		a.buildQuestionNav(c, view, items, width, p)

		// 正圆「回到底部」按钮（带离底新内容强调色提示点，常驻居中容器保证原位退场不塌陷）。
		ui.Row(c.Key("scroll-bottom-wrap")).Absolute().Left(0).Right(0).Bottom(12).Height(32).Justify(ui.Center).PassThrough().ZIndex(20).Children(func() {
			if !away {
				return
			}
			tip := msgs.ChatScrollLatest()
			if view.unreadWhileAway > 0 {
				tip = msgs.ChatScrollNewContent()
			}
			back := ui.ButtonBase(c.Key("scroll-bottom")).Size(32, 32).Radius(16).
				Background(p.float).Center().Cursor(ui.CursorPointer).
				Shadow(0, 20, 25, -5, ui.RGBA(0, 0, 0, 0.05)).
				Shadow(0, 8, 10, -6, ui.RGBA(0, 0, 0, 0.05)).
				Label(msgs.ChatScrollBottomLabel()).Tooltip(tip).
				Transition(backToLatestTransition())
			borderCol := p.lineSoft
			iconCol := p.inkMuted
			if back.Hovered() {
				borderCol = p.ink.Alpha(0.15)
				iconCol = p.ink
			}
			back.Border(1, borderCol)
			back.Children(func() {
				ui.Icon(c, iconArrowDown).Size(14, 14).TextColor(iconCol).Transition(motion.HoverColors())
				if view.unreadWhileAway > 0 {
					ui.Box(c).Absolute().Top(5).Right(5).Size(6, 6).Radius(3).Background(p.accent).IgnoreInput(true)
				}
			})
			reduced := a.reduceMotion(c)
			back.OnClick(func() {
				view.unreadWhileAway = 0
				a.returnToBottom(view, now, reduced)
			})
		})
	})
}

func joinSelectedTexts(parts []ui.SelectedText) string {
	if len(parts) == 0 {
		return ""
	}
	var out []string
	for _, part := range parts {
		runes := []rune(part.Text)
		start := min(max(part.Start, 0), len(runes))
		end := min(max(part.End, start), len(runes))
		if end > start {
			if s := strings.TrimSpace(string(runes[start:end])); s != "" {
				out = append(out, s)
			}
		}
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// selectionQuoteSnapshot 用于在根观察器先收起、浮条自身观察器紧接着命中时同步恢复锚点，
// 避免浮条首次渲染当帧 Bounds 尚未提交时被误判为点击外部。
type selectionQuoteSnapshot struct {
	hasAnchor     bool
	anchorLocalX  float32
	anchorTopDocY float32
	anchorSpanH   float32
	readyAt       time.Time
	dismissed     bool
}

// selectionQuoteState 跟踪消息流划词「引用到输入框」浮条的指针锚点与显隐生命周期。
// MyGo v0.10.0 的 SelectedTexts 仅提供文本范围不含屏幕矩形，因此用指针起止点加滚动内容坐标
// 锚定选区位置，并通过 Overlay + AttachTo 在顶边空间不足时自动翻到选区下方。
type selectionQuoteState struct {
	listRect     ui.Rect
	cardWidth    float32
	clickingCard bool
	prevSnapshot selectionQuoteSnapshot

	pressing   bool
	clicks     int
	downMods   ui.Modifiers
	downLocalX float32
	downDocY   float32

	hasAnchor       bool
	anchorLocalX    float32
	anchorTopDocY   float32
	anchorSpanH     float32
	readyAt         time.Time
	dismissed       bool
	keyboardPending bool
	lastQuote       string
}

func (s *selectionQuoteState) dismiss() {
	s.pressing = false
	s.clickingCard = false
	s.hasAnchor = false
	s.keyboardPending = false
	s.readyAt = time.Time{}
	s.dismissed = true
}

func (s *selectionQuoteState) reset() {
	s.dismiss()
	s.dismissed = false
	s.lastQuote = ""
}

func (s *selectionQuoteState) observeRootInput(ev ui.InputEvent, scrollY, lineH float32) {
	switch ev.Kind {
	case ui.InputPointerDown:
		s.prevSnapshot = selectionQuoteSnapshot{
			hasAnchor:     s.hasAnchor,
			anchorLocalX:  s.anchorLocalX,
			anchorTopDocY: s.anchorTopDocY,
			anchorSpanH:   s.anchorSpanH,
			readyAt:       s.readyAt,
			dismissed:     s.dismissed,
		}
		s.clickingCard = false
		s.pressing = false
		s.hasAnchor = false
		s.keyboardPending = false
		s.readyAt = time.Time{}
		s.dismissed = true
	case ui.InputPointerUp:
		if s.clickingCard {
			s.clickingCard = false
			return
		}
		if !s.pressing || ev.Button != 0 {
			return
		}
		s.pressing = false
		if ev.Canceled || s.listRect.W <= 0 || s.listRect.H <= 0 {
			return
		}
		upLocalX := ev.X - s.listRect.X
		upLocalY := ev.Y - s.listRect.Y
		upDocY := upLocalY + scrollY
		dx := upLocalX - s.downLocalX
		dy := upDocY - s.downDocY
		dragged := dx*dx+dy*dy >= 16
		shiftSelect := s.downMods&ui.Shift != 0
		if !dragged && s.clicks < 2 && !shiftSelect {
			// 普通单击不会新建文本选区，避免点到消息流里的按钮后误把旧选区浮条重新弹出来。
			s.hasAnchor = false
			s.dismissed = true
			return
		}
		if lineH <= 0 {
			lineH = 22.4
		}
		topDocY := min(s.downDocY, upDocY) - lineH*0.55
		botDocY := max(s.downDocY, upDocY) + lineH*0.55
		anchorX := upLocalX
		if dragged {
			anchorX = (s.downLocalX + upLocalX) / 2
		}
		s.anchorLocalX = min(max(anchorX, 0), s.listRect.W)
		s.anchorTopDocY = max(float32(0), topDocY)
		s.anchorSpanH = max(lineH*1.1, botDocY-topDocY)
		s.hasAnchor = true
		s.dismissed = false
		if s.clicks == 2 && !dragged {
			s.readyAt = ev.Time.Add(selectionDoubleClickWait)
		} else {
			s.readyAt = time.Time{}
		}
	}
}

func (s *selectionQuoteState) observeListInput(ev ui.InputEvent, scrollY float32) {
	switch ev.Kind {
	case ui.InputPointerDown:
		if ev.Button == 0 && !s.clickingCard {
			s.pressing = true
			s.dismissed = false
			s.keyboardPending = false
			s.clicks = ev.Clicks
			s.downMods = ev.Mods
			s.downLocalX = ev.X
			s.downDocY = ev.Y + scrollY
			s.hasAnchor = false
			s.readyAt = time.Time{}
		}
	case ui.InputKeyDown:
		if ev.Mods&ui.Shift != 0 || (ev.Mods == ui.Cmd && ev.Key == ui.KeyA) {
			s.keyboardPending = true
		}
	case ui.InputCommand:
		if ev.Text == "selectAll" {
			s.keyboardPending = true
		}
	}
}

func (s *selectionQuoteState) observeCardInput(ev ui.InputEvent) {
	if ev.Kind == ui.InputPointerDown && ev.Button == 0 {
		s.hasAnchor = s.prevSnapshot.hasAnchor
		s.anchorLocalX = s.prevSnapshot.anchorLocalX
		s.anchorTopDocY = s.prevSnapshot.anchorTopDocY
		s.anchorSpanH = s.prevSnapshot.anchorSpanH
		s.readyAt = s.prevSnapshot.readyAt
		s.dismissed = s.prevSnapshot.dismissed
		s.clickingCard = true
	}
}

func (a *app) observeSelectionQuoteRootInput(ev ui.InputEvent) {
	view := a.currentView()
	if view == nil {
		return
	}
	view.selQuote.observeRootInput(ev, view.scrollState.Y, a.prefs.fontSizeValue()*1.6)
}

func (a *app) buildSelectionQuotePopover(
	c *ui.Context,
	view *sessionView,
	listEl ui.Element,
	listRect, focusedRowRect ui.Rect,
	selectedQuote, selectedFrom string,
	now time.Time,
	p palette,
) {
	q := &view.selQuote
	if q.pressing {
		// 左键按下或拖选尚未松手时选区可能暂时为空，不能在这里 reset 清掉按压起点。
		return
	}
	if selectedQuote == "" {
		q.reset()
		return
	}
	if a.hasAnyOverlayOpen() {
		return
	}
	if !listEl.FocusWithin() {
		// 焦点已离开消息流（例如点到输入框或侧栏），选区高亮已不可见，立刻收起并记住选区防止残留。
		q.hasAnchor = false
		q.readyAt = time.Time{}
		q.dismissed = true
		q.lastQuote = selectedQuote
		return
	}
	// 纯键盘选区（如 Shift+方向键 / Cmd+A）没有指针坐标时，回退锚定到当前聚焦行上沿。
	if !q.hasAnchor && q.keyboardPending {
		q.keyboardPending = false
		if focusedRowRect.W > 0 && focusedRowRect.H > 0 && listRect.W > 0 && (!q.dismissed || selectedQuote != q.lastQuote) {
			lineH := a.prefs.fontSizeValue() * 1.6
			q.anchorLocalX = min(max(focusedRowRect.X+focusedRowRect.W/2-listRect.X, 0), listRect.W)
			q.anchorTopDocY = max(float32(0), focusedRowRect.Y-listRect.Y+view.scrollState.Y)
			q.anchorSpanH = min(focusedRowRect.H, lineH*1.1)
			q.hasAnchor = true
			q.dismissed = false
			q.readyAt = time.Time{}
		}
	}
	if !q.hasAnchor || q.dismissed {
		return
	}
	if !q.readyAt.IsZero() && now.Before(q.readyAt) {
		c.After(max(time.Millisecond, q.readyAt.Sub(now)))
		return
	}
	if listRect.W <= 0 || listRect.H <= 0 {
		return
	}
	viewTop := listRect.Y + q.anchorTopDocY - view.scrollState.Y
	viewBot := viewTop + q.anchorSpanH
	if viewBot <= listRect.Y+2 || viewTop >= listRect.Y+listRect.H-2 {
		return
	}
	visTop := max(viewTop, listRect.Y)
	visBot := min(viewBot, listRect.Y+listRect.H)
	if visBot < visTop+1 {
		visBot = visTop + 1
	}

	// 消息流顶部空间放不下浮条时主动翻到选区下方，避免压进顶部标题栏。
	const barEstH float32 = 30
	placement := popoverTop
	at, self := ui.AnchorTop, ui.AnchorBottom
	if visTop-selectionQuoteGap-barEstH < listRect.Y && visBot+selectionQuoteGap+barEstH <= listRect.Y+listRect.H {
		placement = popoverBottom
		at, self = ui.AnchorBottom, ui.AnchorTop
	}

	winW, _ := c.Size()
	anchorWinX := listRect.X + q.anchorLocalX
	halfW := q.cardWidth / 2
	if halfW <= 0 {
		halfW = 58
	}
	col := a.chatPaneHandle.Bounds(c)
	minX := popoverEdgeMargin + halfW
	maxX := winW - popoverEdgeMargin - halfW
	if col.W > 0 {
		minX = max(minX, col.X+8+halfW)
		maxX = min(maxX, col.X+col.W-8-halfW)
	}
	if maxX >= minX {
		anchorWinX = min(max(anchorWinX, minX), maxX)
	}

	m := locales.In(c.Locale())
	q.lastQuote = selectedQuote
	ui.Overlay(c, func() {
		target := ui.Box(c.Key("selection-quote-anchor")).Absolute().
			Left(anchorWinX).Top(visTop).Size(1, visBot-visTop).IgnoreInput(true)
		card := ui.Row(c.Key("selection-quote-bar")).
			AttachTo(target, at, self).
			AttachEdgeMargin(popoverEdgeMargin).
			AttachedOrigin().
			Radius(p.rBtn).Background(p.float).Border(1, p.lineFloat).Clip().
			KeepFocus().Role(ui.RoleMenu).Label(m.ChatQuoteSelectionLabel()).
			Transition(popoverMotion(placement))
		if placement == popoverBottom {
			card.Margin(selectionQuoteGap, 0, 0, 0)
		} else {
			card.Margin(0, 0, selectionQuoteGap, 0)
		}
		applyPopoverShadow(card, p)
		card.ObserveInput(func(ev ui.InputEvent) {
			view.selQuote.observeCardInput(ev)
		})
		if card.OverlayShortcut(0, ui.KeyEscape) {
			view.selQuote.dismiss()
		}
		card.Children(func() {
			qBtn := ui.ButtonBase(c.Key("selection-quote-btn")).Height(28).Padding(0, 10).Gap(6).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).KeepFocus().
				Role(ui.RoleMenuItem).Label(m.ChatQuoteToComposer()).
				Transition(motion.HoverColors())
			if qBtn.Hovered() {
				qBtn.Background(p.cardHover)
			}
			qBtn.Children(func() {
				ui.Icon(c, iconClipboardPen).Size(12.5, 12.5).TextColor(p.inkMuted)
				ui.Text(c, m.ChatQuoteToComposer()).FontSize(12).FontWeight(500).TextColor(p.ink).SingleLine()
			})
			qBtn.OnClick(func() {
				a.addQuote(c, selectedQuote, selectedFrom)
				view.selQuote.dismiss()
			})
		})
		if w := card.Bounds().W; w > 0 {
			q.cardWidth = w
		}
	})
}

// buildConversationTime 对齐旧 Plume QuestionNav.tsx 的 ConversationTime：居中极淡时间分隔线。
func (a *app) buildConversationTime(c *ui.Context, at, now time.Time, p palette) {
	m := locales.In(c.Locale())
	ui.Row(c).FillWidth().Padding(8, 0).Justify(ui.Center).Children(func() {
		ui.Text(c, formatConversationTimeFor(m, at, now)).FontSize(12).TextColor(p.inkFaint).FontFeatures("tnum")
	})
}

// formatConversationTime 对齐旧 Plume conversationTime：「今天 14:28」「昨天 9:05」「3月2日 9:05」，非今年带年份。
func formatConversationTime(at, now time.Time) string {
	return formatConversationTimeFor(locales.In(i18n.Locale()), at, now)
}

func formatConversationTimeFor(m locales.Messages, at, now time.Time) string {
	timePart := fmt.Sprintf("%d:%02d", at.Hour(), at.Minute())
	if sameCalendarDay(at, now) {
		return m.ChatTimeToday(timePart)
	}
	if sameCalendarDay(at, now.AddDate(0, 0, -1)) {
		return m.ChatTimeYesterday(timePart)
	}
	if at.Year() != now.Year() {
		return m.ChatDateWithYear(at, timePart)
	}
	return m.ChatDateThisYear(at, timePart)
}

type navQuestion struct {
	itemIdx int
	text    string
	answer  string
}

func collectNavQuestions(items []transcriptItem, messages []*chatMessage) []navQuestion {
	return collectNavQuestionsFor(locales.In(i18n.Locale()), items, messages)
}

func collectNavQuestionsFor(msgs locales.Messages, items []transcriptItem, messages []*chatMessage) []navQuestion {
	// 按消息对象找到每条用户提问后面的最后一段助手正文作为预览回答。
	answerByUserID := map[int]string{}
	lastUserID := 0
	for _, m := range messages {
		if m.mine {
			lastUserID = m.id
			continue
		}
		if lastUserID != 0 {
			if t := strings.TrimSpace(m.text); t != "" {
				if r := []rune(t); len(r) > 600 {
					t = string(r[:600])
				}
				answerByUserID[lastUserID] = t
			}
		}
	}

	var out []navQuestion
	for idx, it := range items {
		if it.kind != itemUser || it.msg == nil {
			continue
		}
		text := strings.TrimSpace(it.msg.text)
		if text == "" && len(it.msg.images) > 0 {
			text = msgs.ChatImageMessageFallback()
		}
		out = append(out, navQuestion{
			itemIdx: idx,
			text:    text,
			answer:  answerByUserID[it.msg.id],
		})
	}
	return out
}

func questionWindowBounds(total, center int) (start, end int) {
	size := min(questionNavLimit, total)
	start = max(0, min(total-size, center-size/2))
	return start, start + size
}

// buildQuestionNav 对齐旧 Plume QuestionNav.tsx：
// - 位于对话列左侧（<520px 贴 0px，>=520px 距左 12px）、垂直居中、宽 28px；
// - 最多展示 15 道刻痕，悬停时呈放大镜波浪梯度（24 / 19 / 14 / 9 / 6px）平滑过渡；
// - 悬停刻痕时右侧浮出单问预览卡片（2 行问题 + 3 行回答摘要），点击立即跳转并收起预览。
func (a *app) buildQuestionNav(c *ui.Context, view *sessionView, items []transcriptItem, paneW float32, p palette) {
	m := locales.In(c.Locale())
	questions := collectNavQuestionsFor(m, items, view.messages)
	if len(questions) < 2 {
		return
	}
	firstVis, _ := view.listState.Visible()
	activePos := 0
	for i, q := range questions {
		if q.itemIdx <= firstVis {
			activePos = i
		} else {
			break
		}
	}
	if view.qnavLastCount != len(questions) {
		view.qnavLastCount = len(questions)
		if !view.qnavEngaged {
			view.qnavCenter = activePos
		}
	}
	if !view.qnavEngaged {
		view.qnavCenter = activePos
	}
	start, end := questionWindowBounds(len(questions), view.qnavCenter)

	left := float32(0)
	if paneW >= 520 {
		left = 12
	}
	nav := ui.Box(c.Key("question-nav-rail")).Absolute().Left(left).Top(12).Bottom(12).
		Width(28).Justify(ui.Center).PassThrough().ZIndex(20).Role(ui.RoleGroup).Label(m.ChatQuestionNavLabel())

	nav.Children(func() {
		rail := ui.Column(c.Key("qnav-rail")).FillWidth().AlignItems(ui.Start)
		railHovered := rail.Hovered()
		prevHovered := view.qnavHovered
		prevDismissed := view.qnavDismissed
		if !railHovered {
			view.qnavEngaged = false
			view.qnavHovered = -1
			view.qnavDismissed = false
		}

		// 键盘导航与窗口上下翻动。
		if rail.Shortcut(0, ui.KeyUp) {
			next := max(0, max(view.qnavHovered, view.qnavCenter)-1)
			view.qnavEngaged = true
			view.qnavHovered = next
			view.qnavCenter = next
			view.qnavDismissed = false
			view.returning = false
			view.listState.HoldPlace()
			view.listState.ScrollTo(questions[next].itemIdx, ui.Start)
		}
		if rail.Shortcut(0, ui.KeyDown) {
			next := min(len(questions)-1, max(0, view.qnavHovered)+1)
			view.qnavEngaged = true
			view.qnavHovered = next
			view.qnavCenter = next
			view.qnavDismissed = false
			view.returning = false
			view.listState.HoldPlace()
			view.listState.ScrollTo(questions[next].itemIdx, ui.Start)
		}

		hoveredThisFrame := -1
		rail.Children(func() {
			if start > 0 && railHovered {
				upBtn := ui.ButtonBase(c.Key("qnav-prev-win")).Size(28, 14).Padding(0, 0, 0, 6).
					AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(m.ChatQuestionNavEarlier())
				upBtn.Children(func() {
					ui.Icon(c, iconChevronUp).Size(10, 10).TextColor(p.inkFaint)
				})
				upBtn.OnClick(func() {
					view.qnavEngaged = true
					view.qnavCenter = max(0, view.qnavCenter-3)
				})
			}

			for slot := 0; slot < end-start; slot++ {
				at := start + slot
				q := questions[at]
				btn := ui.ButtonBase(c.Key(fmt.Sprintf("qnav-mark-%d", q.itemIdx))).Size(28, 12).
					Padding(0, 0, 0, 6).AlignItems(ui.Center).Cursor(ui.CursorPointer).
					Label(m.ChatQuestionNavJump(at+1, q.text))
				if btn.Hovered() {
					hoveredThisFrame = at
				}

				dist := 5
				if view.qnavHovered >= 0 {
					dist = at - view.qnavHovered
					if dist < 0 {
						dist = -dist
					}
				}
				targetW := float32(6)
				if dist < 4 {
					targetW = float32(24 - dist*5)
				} else if view.qnavHovered < 0 && at == activePos {
					targetW = 12
				}
				barCol := p.inkFaint.Alpha(0.40)
				if dist == 0 {
					barCol = p.ink
				} else if at == activePos {
					barCol = p.inkMuted
				}

				btn.Children(func() {
					anim := ui.Animation{Duration: 150 * time.Millisecond, Ease: easePlumeOut}
					if a.reduceMotion(c) || view.qnavDismissed {
						anim = ui.Animation{}
					}
					bar := ui.Box(c.Key(fmt.Sprintf("qnav-bar-%d", q.itemIdx))).Height(2).Radius(1).Background(barCol)
					w := bar.AnimateTo("qnav-w", targetW, anim)
					bar.Width(w)
				})
				targetItemIdx := q.itemIdx
				btn.OnClick(func() {
					view.qnavEngaged = true
					view.qnavDismissed = true
					view.returning = false
					view.listState.HoldPlace()
					view.listState.ScrollTo(targetItemIdx, ui.Start)
				})
			}

			if end < len(questions) && railHovered {
				dnBtn := ui.ButtonBase(c.Key("qnav-next-win")).Size(28, 14).Padding(0, 0, 0, 6).
					AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(m.ChatQuestionNavLater())
				dnBtn.Children(func() {
					ui.Icon(c, iconChevronDown).Size(10, 10).TextColor(p.inkFaint)
				})
				dnBtn.OnClick(func() {
					view.qnavEngaged = true
					view.qnavCenter = min(len(questions)-1, view.qnavCenter+3)
				})
			}

			if hoveredThisFrame >= 0 {
				if hoveredThisFrame != view.qnavHovered {
					view.qnavDismissed = false
				}
				view.qnavEngaged = true
				view.qnavHovered = hoveredThisFrame
			} else if !railHovered {
				view.qnavHovered = -1
			}
			if view.qnavHovered != prevHovered || view.qnavDismissed != prevDismissed {
				c.AnimationFrame()
			}

			// 悬停某道刻痕时在右侧浮出单问预览卡片（对齐 .plume-question-preview）。
			if view.qnavHovered >= start && view.qnavHovered < end && !view.qnavDismissed {
				pq := questions[view.qnavHovered]
				slot := view.qnavHovered - start
				previewY := max(float32(-24), min(float32((end-start)*12-80), float32(slot*12-24)))
				cardW := min(float32(320), max(float32(180), paneW-60))
				card := ui.Column(c.Key("qnav-preview")).Absolute().Left(36).Top(previewY).Width(cardW).
					Padding(12).Gap(4).Radius(p.rCard).Background(p.float).Border(1, p.line).
					IgnoreInput(true).ZIndex(30).Transition(motion.Popover())
				a.applyDialogShadow(card, p)
				card.Children(func() {
					ui.Text(c, pq.text).FontSize(13.5).FontWeight(500).LineHeight(1.45).TextColor(p.ink).MaxLines(2)
					if excerpt := markdownExcerpt(pq.answer); excerpt != "" {
						ui.Text(c, excerpt).FontSize(13).LineHeight(1.5).TextColor(p.inkMuted).MaxLines(3)
					}
				})
			}
		})
	})
}

// transcriptHoldDuration 对齐旧 Plume useFollowBottom HOLD_MS：盖住 300ms 的展开动画再加上图片落位，
// 又不长到把后面一次无关的长高也按住。
const transcriptHoldDuration = 900 * time.Millisecond

// holdTranscript 在读者点开、收起转录里的一段时调用（对齐旧 Plume useFollowBottom hold）：接下来
// transcriptHoldDuration 里不跟随底部，点中的那块留在原处，点开的内容往下长、不把整页往上顶。
// shrinking 是这一下最多会收短多少（点开时为 0）：先全数垫进末尾空白，免得贴底收起时整页往下掉，
// 按住结束后再修剪到位置真正用得着的那截（见 buildTranscript）。
func (v *sessionView) holdTranscript(now time.Time, shrinking float32) {
	if v == nil {
		return
	}
	v.listState.HoldPlace()
	v.holdUntil = now.Add(transcriptHoldDuration)
	if shrinking <= 0 || v.scrollState.Y <= 0.5 {
		return
	}
	v.slack += shrinking
	// 视口内可见行收起后最多只需要一屏末尾空白即可稳住当前位置，避免连续折叠把空白无限累加。
	if viewH := v.selQuote.listRect.H; viewH > 0 && v.slack > viewH {
		v.slack = viewH
	}
}

// returnToBottom 启动点「回到底部」后的 420ms 平滑滑行；减少动态效果或已在底部时一步到位。
func (a *app) returnToBottom(view *sessionView, now time.Time, reduced bool) {
	// 贴底收起留下的空白垫先撤掉：回去要落在真正的末尾，不然刚发的话停在视口中间、下面一块空。
	view.slack = 0
	view.holdUntil = time.Time{}
	if reduced || view.listState.AtEnd() || view.scrollState.MaxY-view.scrollState.Y <= 1 {
		view.returning = false
		view.listState.ScrollToEnd()
		return
	}
	view.returning = true
	view.returnEndAt = now.Add(returnGlideDuration)
	view.returnGoal = view.scrollState.MaxY
	view.scrollState.ScrollTo(0, math.MaxFloat32, ui.Animation{
		Duration: returnGlideDuration,
		Ease:     easeOutCubic,
	})
}

// syncReturnToBottom 在每帧构建列表前同步回底滑行。
func (a *app) syncReturnToBottom(view *sessionView, now time.Time) {
	if !view.returning {
		return
	}
	if !view.scrollState.Scrolling() {
		if !now.Before(view.returnEndAt) || view.listState.AtEnd() {
			view.listState.ScrollToEnd()
		}
		view.returning = false
		return
	}
	if math.Abs(float64(view.scrollState.MaxY-view.returnGoal)) <= 1 {
		return
	}
	remaining := view.returnEndAt.Sub(now)
	if remaining <= 16*time.Millisecond {
		return
	}
	view.returnGoal = view.scrollState.MaxY
	view.scrollState.ScrollTo(0, math.MaxFloat32, ui.Animation{
		Duration: remaining,
		Ease:     easeOutCubic,
	})
}

// buildUserBubble 对齐旧 Plume UserBubble.tsx + BubbleText.tsx + MessageEditor.tsx：
// - 上方 80×80 正方形缩略图（点击进看图器）；
// - 气泡内支持 Markdown 渲染，超过 14 行自动折叠至 10 行并化开底部 3 行；
// - 点击编辑直接在气泡原地切换内嵌编辑框；
// - 底部操作行按钮常驻不消失（顺序：时间、复制、撤回、编辑、分叉），不可用时置灰并悬停说明原因。
func (a *app) buildUserBubble(c *ui.Context, view *sessionView, m *chatMessage, isLastUser, sessionRunning, freshMount bool, colW float32, p palette) {
	msgs := locales.In(c.Locale())
	row := ui.Column(c.Key(fmt.Sprintf("msg-%d", m.id))).FillWidth().AlignItems(ui.End)

	// 原地编辑模式（对齐 MessageEditor.tsx，编辑框不播气泡入场动画）。
	if m.inlineEditing {
		row.Children(func() {
			a.buildInlineMessageEditor(c, m, p)
		})
		return
	}

	applyUserBubbleArrive(c, row, m, freshMount, a.reduceMotion(c))

	bodySize := a.prefs.fontSizeValue()
	lineH := bodySize * (24.0 / 14.0)
	bubbleMaxW := colW * 0.75
	if colW < 520 {
		bubbleMaxW = colW * 0.85
	}

	row.Children(func() {
		// 气泡上方图片缩略图（80×80 正方形，点击进全屏看图器，对齐 AttachmentStrip thumbnail={80}）。
		if len(m.images) > 0 {
			var lbImages []lightboxImage
			for _, img := range m.images {
				name := img.Name
				if name == "" {
					name = msgs.ChatImageAttachmentFallback()
				}
				lbImages = append(lbImages, lightboxImage{title: name, path: img.Path})
			}
			ui.Row(c).Wrap().GapX(8).GapY(12).Justify(ui.End).Padding(0, 0, 8, 0).MaxWidthPercent(85).Children(func() {
				for idx, img := range m.images {
					imgIdx := idx
					if bmp, imgLoading := a.mediaBitmapState(img.Path); bmp != nil || imgLoading {
						tile := ui.ButtonBase(c.Key(fmt.Sprintf("uimg-%d-%d", m.id, idx))).Size(80, 80).Radius(p.rBtn).
							Border(1, p.line).Background(p.card).Clip().Cursor(ui.CursorPointer).Center().
							Label(msgs.ChatViewImageLabel(lbImages[idx].title)).Tooltip(lbImages[idx].title)
						if tile.Hovered() {
							tile.Border(1, p.lineFloat).Opacity(0.92)
						}
						tile.Children(func() {
							if bmp != nil {
								ui.Image(c, bmp).Fill().Fit(ui.Cover)
							} else {
								ui.Icon(c, iconImage).Size(18, 18).TextColor(p.inkFaint)
							}
						})
						tile.OnClick(func() { a.openImageLightbox(lbImages, imgIdx) })
					} else {
						name := img.Name
						if name == "" {
							name = msgs.ChatImageAttachmentFallback()
						}
						ui.Row(c).Height(32).Padding(0, 10, 0, 8).Gap(6).Radius(p.rBtn).Background(p.card).Border(1, p.line).AlignItems(ui.Center).Children(func() {
							ui.Icon(c, iconImage).Size(14, 14).TextColor(p.inkMuted)
							ui.Text(c, name).FontSize(12).TextColor(p.ink).SingleLine().TruncateMiddle()
						})
					}
				}
			})
		}

		if m.text != "" {
			// 计算是否超过 14 行需要自动折叠（对齐 BubbleText.tsx FOLD_AT=14, FOLD_TO=10）。
			innerTextW := max(float32(140), bubbleMaxW-32)
			if m.bubbleMeasureText != m.text || math.Abs(float64(m.bubbleMeasureWidth-innerTextW)) > 0.5 || m.bubbleMeasureSize != bodySize {
				_, m.bubbleMeasuredH = c.MeasureText(innerTextW, ui.Span{Text: m.text, Size: bodySize})
				m.bubbleMeasureText = m.text
				m.bubbleMeasureWidth = innerTextW
				m.bubbleMeasureSize = bodySize
			}
			measuredH := m.bubbleMeasuredH
			explicitLines := strings.Count(m.text, "\n") + 1
			estLines := max(float32(explicitLines), measuredH/max(float32(12), bodySize*1.25))
			foldable := estLines > bubbleFoldAt
			folded := foldable && !m.bubbleExpanded

			ui.Column(c).MaxWidth(bubbleMaxW).Padding(10, 16).Radius(min(2*p.rBtn, 16)).Background(p.bubbleUserBg).Children(func() {
				bodyBox := ui.Box(c.Key(fmt.Sprintf("ubody-%d", m.id)))
				if folded {
					foldH := float32(bubbleFoldTo) * lineH
					bodyBox.MaxHeight(foldH).Clip().MaskLinearGradient(ui.LinearGradient{
						Angle: 180,
						Stops: []ui.GradientStop{
							{Color: ui.RGB(0, 0, 0), At: 0},
							{Color: ui.RGB(0, 0, 0), At: 0.70},
							{Color: ui.Transparent, At: 1},
						},
					})
				}
				bodyBox.Children(func() {
					a.bubbleMD.Theme = a.bubbleMarkdownTheme(p)
					a.bubbleMD.WrapCode = true
					a.bubbleMD.ShareSelection = true
					a.configureMarkdownOptions(c, &a.bubbleMD, p, a.currentSessionCWD(), m.id)
					markdown.View(c.Key(fmt.Sprintf("ubmd-%d", m.id)), m.text, &a.bubbleMD)
				})

				if foldable {
					toggleLabel := msgs.ChatExpandFull()
					if m.bubbleExpanded {
						toggleLabel = msgs.ChatCollapse()
					}
					btn := ui.ButtonBase(c.Key(fmt.Sprintf("ubfold-%d", m.id))).AlignSelf(ui.Start).
						Margin(6, 0, 0, -6).Height(22).Padding(0, 6).Radius(p.rSM).
						Center().Cursor(ui.CursorPointer).Label(toggleLabel).Transition(motion.HoverColors())
					fg := p.inkMuted
					if btn.Hovered() {
						btn.Background(p.cardHover)
						fg = p.ink
					}
					btn.Children(func() {
						ui.Text(c, toggleLabel).FontSize(12).FontWeight(500).TextColor(fg)
					})
					btn.OnClick(func() {
						// 收起时最多收短整段正文那么高，先垫上，按住结束再修剪到用得着的那截。
						shrinking := float32(0)
						if m.bubbleExpanded {
							shrinking = bodyBox.Bounds().H
						}
						view.holdTranscript(c.Now(), shrinking)
						m.bubbleExpanded = !m.bubbleExpanded
					})
				}
			})
		}

		ui.Box(c).Padding(4, 4, 0, 0).Children(func() {
			a.buildUserMessageActions(c, m, row, isLastUser, sessionRunning, p)
		})
	})
}

// buildInlineMessageEditor 对齐旧 Plume MessageEditor.tsx：在用户气泡原地展开与主输入框同源的编辑框。
func (a *app) buildInlineMessageEditor(c *ui.Context, m *chatMessage, p palette) {
	msgs := locales.In(c.Locale())
	box := ui.Column(c.Key(fmt.Sprintf("msgedit-%d", m.id))).FillWidth().Radius(min(2*p.rBtn, 16)).
		Border(1, p.lineSoft).Background(ui.Transparent).Padding(12, 16).Gap(8)
	box.Children(func() {
		in := ui.TextAreaBase(c.Key(fmt.Sprintf("msgedit-in-%d", m.id)), &m.inlineEditDraft).
			Label(msgs.ChatEditMessageLabel()).FontSize(a.prefs.fontSizeValue()).LineHeight(1.6).
			TextColor(p.ink).CaretColor(p.ink).Lines(1, 12).AutoFocus().
			Bind(&m.inlineEditHandle)
		if m.inlineEditFocus {
			m.inlineEditFocus = false
			m.inlineEditHandle.Focus(c)
		}
		if box.Shortcut(0, ui.KeyEscape) {
			a.cancelInlineEdit(m)
		}
		in.OnTextKey(func(key ui.TextKey) bool {
			if key.Key == ui.KeyEscape && key.Mods == 0 {
				a.cancelInlineEdit(m)
				return true
			}
			if key.Key == ui.KeyEnter && key.Mods == 0 {
				a.submitInlineEdit(m)
				return true
			}
			return false
		})

		canSubmit := strings.TrimSpace(m.inlineEditDraft) != "" || len(m.images) > 0
		ui.Row(c).FillWidth().Justify(ui.End).Gap(6).AlignItems(ui.Center).Children(func() {
			cancelBtn := ui.ButtonBase(c.Key(fmt.Sprintf("msgedit-cancel-%d", m.id))).Height(26).Padding(0, 10).Radius(p.rBtn).Gap(4).
				Center().Cursor(ui.CursorPointer).Label(msgs.CommonCancel()).Tooltip(msgs.ChatCancelShortcut()).
				Transition(motion.HoverColors())
			cancelFg := p.inkMuted
			if cancelBtn.Hovered() {
				cancelBtn.Background(p.cardHover)
				cancelFg = p.ink
			}
			cancelBtn.Children(func() {
				ui.Icon(c, iconClose).Size(13, 13).TextColor(cancelFg).Shrink(0)
				ui.Text(c, msgs.CommonCancel()).FontSize(12.5).FontWeight(500).TextColor(cancelFg).SingleLine()
			})
			cancelBtn.OnClick(func() { a.cancelInlineEdit(m) })

			// 对齐旧 Plume MessageEditor Button variant="primary" size="sm"：bg-ink text-shell 克制黑底。
			okBtn := ui.ButtonBase(c.Key(fmt.Sprintf("msgedit-ok-%d", m.id))).Height(26).Padding(0, 10).Radius(p.rBtn).Gap(4).
				Center().Label(msgs.CommonSend()).Tooltip(msgs.ChatSendShortcut()).Disabled(!canSubmit).
				Transition(motion.HoverColors())
			okBg := p.ink
			if okBtn.Hovered() && canSubmit {
				okBg = p.ink.Alpha(0.86)
			}
			if !canSubmit {
				okBtn.Opacity(0.45)
			} else {
				okBtn.Cursor(ui.CursorPointer)
			}
			okBtn.Background(okBg).Children(func() {
				ui.Icon(c, iconCheck).Size(13, 13).TextColor(p.shell).Shrink(0)
				ui.Text(c, msgs.CommonSend()).FontSize(12.5).FontWeight(500).TextColor(p.shell).SingleLine()
			})
			okBtn.OnClick(func() { a.submitInlineEdit(m) })
		})
	})
}

// buildReplySegment 画一段回复正文与操作栏，返回流式 Markdown 是否已经完全淡入。
func (a *app) buildReplySegment(c *ui.Context, m *chatMessage, showActions bool, stats *turnFooterStats, sessionRunning bool, p palette) bool {
	col := ui.Column(c.Key(fmt.Sprintf("msg-%d", m.id))).FillWidth().Gap(4)
	revealed := true
	col.Children(func() {
		if m.text != "" {
			a.configureMarkdownOptions(c, &a.md, p, a.currentSessionCWD(), m.id)
			key := c.Key(fmt.Sprintf("md-%d", m.id))
			now := c.Now()
			// 原文变短（改写、重来）就按新的一条算。
			if m.pace != nil && len(m.text) < m.pace.seenBytes {
				m.pace = nil
			}
			if m.pace == nil {
				m.pace = &streamPace{}
				if m.done {
					// 打开会话时已经写完的回复原样出现，不重放。
					m.pace.present(m.text, now)
				}
			}
			m.pace.plan(m.text, now)
			holdWord := m.pace.holdsWord(now, !m.done)
			shown := m.pace.shownBytes(m.text, now, holdWord)
			paced := shown < len(m.text)
			if paced {
				// 下一批字就在近两帧内时直接对齐屏幕 vsync（c.AnimationFrame），避免离拍 micro-timer 抖动；
				// 较长等待（如扣着半个拉丁词等释放）仍按精确时刻 c.After 唤醒。
				wake := m.pace.nextBirth(m.pace.cut(now))
				if holdWord {
					release := m.pace.releaseAt()
					if wake.IsZero() || release.Before(wake) {
						wake = release
					}
				}
				if !wake.IsZero() {
					wait := wake.Sub(now)
					if wait <= 25*time.Millisecond {
						c.AnimationFrame()
					} else {
						c.After(wait)
					}
				}
			}
			var body ui.Element
			// 写完后剩下的字照常放完再换成静态视图：两者同一个 key，淡入接着演。
			if m.done && !paced {
				body = markdown.View(key, m.text, &a.md)
			} else {
				body = markdown.Stream(key, m.text[:shown], &a.md)
			}
			revealed = m.done && !paced && markdown.Revealed(body)
		}
		if showActions && strings.TrimSpace(m.text) != "" {
			if revealed {
				a.buildReplyActions(c, m, col, false, stats, sessionRunning, p)
			} else {
				// 流式淡入收尾期间先占住与操作栏等高的透明槽，避免淡入完成后突然撑高 30dp 把对话往上顶。
				ui.Box(c.Key(fmt.Sprintf("actions-slot-%d", m.id))).Height(26)
			}
		}
	})
	return revealed
}

// buildThinkingBlock 对齐旧 Plume ThinkingBlock.tsx + LiveThought.tsx + FlowRow.tsx：
// - 极简无框 24px 流水行：Brain 图标 + 阶梯扫光词与秒数（进行中）/ 「思考了 N 秒」（完成后）+ 紧跟箭头；
// - 默认收起，展开后是左侧 2px 细竖线缩进 + 限高滚动 + Markdown 渲染。
func (a *app) buildThinkingBlock(c *ui.Context, view *sessionView, m *chatMessage, live bool, p palette) {
	msgs := locales.In(c.Locale())
	stateKey := fmt.Sprintf("think-%d", m.id)
	open := view.isGroupOpen(stateKey) || m.thinkingOpen

	var summaryText string
	var elapsedText string
	if live {
		var elapsed time.Duration
		if !m.thinkingStartedAt.IsZero() {
			elapsed = max(time.Duration(0), c.Now().Sub(m.thinkingStartedAt))
			c.After(250 * time.Millisecond)
			elapsedText = formatElapsed(elapsed)
		}
		summaryText = liveThinkingWordFor(msgs, elapsed)
	} else {
		summaryText = thoughtDurationLabelFor(msgs, m.thinkingDurationMs)
	}

	reduced := a.reduceMotion(c)
	ui.Column(c.Key("think-wrap-" + stateKey)).FillWidth().Children(func() {
		hdr := ui.ButtonBase(c.Key("think-hdr-" + stateKey)).AlignSelf(ui.Start).MaxWidthPercent(100).Height(24).
			Padding(0).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(msgs.ChatThinkingLabel(summaryText))
		fg := p.inkFaint
		if hdr.Hovered() {
			fg = p.inkMuted
		}
		hdr.Transition(motion.HoverColors()).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).MaxWidthPercent(100).Children(func() {
				ui.Icon(c, iconBrain).Size(13, 13).TextColor(fg).Shrink(0)
				if live {
					plumeRollText(c, "think-word-"+stateKey, summaryText, 13.5, p.inkFaint, p.ink, true, reduced)
					if elapsedText != "" {
						ui.Box(c).Size(2, 2).Radius(1).Background(fg.Alpha(0.45)).Shrink(0)
						ui.Text(c, elapsedText).FontSize(13).TextColor(fg).FontFeatures("tnum").SingleLine().Shrink(0)
					}
				} else {
					ui.Text(c, summaryText).FontSize(13.5).TextColor(fg).SingleLine().Shrink(1).MinWidth(0)
				}
				rotatingChevron(c, open, 12, fg.Alpha(0.80), 0.25, reduced)
			})
		})
		// 正文上一帧露出的高度；OnClick 在这次构建完才跑，读得到下面赋的值。
		var bodyShown float32
		hdr.OnClick(func() {
			next := !open
			shrinking := float32(0)
			if !next {
				shrinking = bodyShown
			}
			view.holdTranscript(c.Now(), shrinking)
			view.setGroupOpen(stateKey, next)
			m.thinkingOpen = next
			if next && live {
				m.thinkingPinned = true
			}
		})

		_, winH := c.Size()
		maxH := float32(320)
		if winH > 0 {
			maxH = min(float32(320), max(float32(140), winH*0.40))
		}
		bodyShown = plumeCollapse(c, "think-body-"+stateKey, open, reduced, func() {
			ui.Box(c).FillWidth().Margin(6, 0, 0, 0).
				BorderWidth(0, 0, 0, 2).BorderColor(p.line).Padding(0, 0, 0, 12).Children(func() {
				if live {
					// 用户手动往上翻离底部超过 24px 时解除贴底锁定，回到底部重新贴底（对齐 ThinkingBlock pinned）。
					if m.thinkingScroll.MaxY > 0 {
						dist := m.thinkingScroll.MaxY - m.thinkingScroll.Y
						if m.thinkingPinned && dist > 24 && !m.thinkingScroll.Scrolling() {
							m.thinkingPinned = false
						} else if !m.thinkingPinned && dist <= 8 {
							m.thinkingPinned = true
						}
					}
					if m.thinkingPinned {
						m.thinkingScroll.ScrollTo(0, math.MaxFloat32, ui.Animation{})
					}
				}
				ui.Scroll(c.Key("think-scroll-" + stateKey)).FillWidth().MaxHeight(maxH).TrackScroll(&m.thinkingScroll).
					ScrollbarStyle(plumeScrollbarStyle(p)).Children(func() {
					if live {
						shown, omitted := liveThinkingTail(m.thinking, 16000, 4000)
						ui.Column(c).FillWidth().Gap(6).Children(func() {
							if omitted > 0 {
								ui.Text(c, msgs.ChatThinkingOmitted(omitted)).
									FontSize(12).Italic().TextColor(p.inkFaint)
							}
							ui.Text(c, shown).FontSize(max(float32(12), a.prefs.fontSizeValue()-1)).
								LineHeight(1.5).TextColor(p.inkFaint).Selectable()
						})
					} else {
						a.thinkingMD.Theme = a.thinkingMarkdownTheme(p)
						a.thinkingMD.WrapCode = true
						a.thinkingMD.ShareSelection = true
						markdown.View(c.Key("think-md-"+stateKey), m.thinking, &a.thinkingMD)
					}
				})
			})
		})
	})
}

// liveThinkingWord 对齐旧 Plume LiveThought.tsx 的 LIVE_STEPS 阶梯词（间隔越拉越长，不噪）。
func liveThinkingWord(elapsed time.Duration) string {
	return liveThinkingWordFor(locales.In(i18n.Locale()), elapsed)
}

func liveThinkingWordFor(m locales.Messages, elapsed time.Duration) string {
	ms := elapsed.Milliseconds()
	steps := []struct {
		at   int64
		word func() string
	}{
		{0, m.ChatThinkingPhase0},
		{8_000, m.ChatThinkingPhase1},
		{20_000, m.ChatThinkingPhase2},
		{40_000, m.ChatThinkingPhase3},
		{70_000, m.ChatThinkingPhase4},
		{110_000, m.ChatThinkingPhase5},
	}
	last := len(steps) - 1
	if ms >= steps[last].at {
		round := int((ms - steps[last].at) / 20_000)
		return steps[1+((last-1+round)%last)].word()
	}
	idx := 0
	for idx < last && ms >= steps[idx+1].at {
		idx++
	}
	return steps[idx].word()
}

// thoughtDurationLabel 对齐旧 Plume ThinkingBlock.tsx 的 thoughtFor：不满 1 秒不报假数字。
func thoughtDurationLabel(durationMs int64) string {
	return thoughtDurationLabelFor(locales.In(i18n.Locale()), durationMs)
}

func thoughtDurationLabelFor(m locales.Messages, durationMs int64) string {
	if durationMs < 1000 {
		return m.ChatThinkingDurationBrief()
	}
	secs := int(durationMs / 1000)
	if secs < 60 {
		return m.ChatThinkingDurationSec(secs)
	}
	return m.ChatThinkingDurationMinSec(secs/60, secs%60)
}

// liveThinkingTail 对齐旧 Plume ThinkingBlock thinkingTail：流式展开只画最后 keepRunes 字，按 step 对齐换行裁切。
func liveThinkingTail(text string, keepRunes, stepRunes int) (tail string, omitted int) {
	runes := []rune(text)
	if len(runes) <= keepRunes {
		return text, 0
	}
	cut := ((len(runes) - keepRunes + stepRunes - 1) / stepRunes) * stepRunes
	if cut >= len(runes) {
		cut = len(runes) - keepRunes
	}
	// 向前对齐到最近换行，不从句子中间劈开
	for i := cut; i < min(len(runes), cut+200); i++ {
		if runes[i] == '\n' {
			cut = i + 1
			break
		}
	}
	return string(runes[cut:]), cut
}

// buildRetryRow 对齐旧 Plume HiccupRow.tsx：
// 持久保留 waiting（每秒实时倒计时+重复提示）/ recovered / stopped 留痕，无框安静灰字行，带展开详情箭头。
func (a *app) buildRetryRow(c *ui.Context, view *sessionView, m *chatMessage, p palette) {
	msgs := locales.In(c.Locale())
	entries := m.retries
	// 兼容直接设置 m.retry 而未走 recordRetryWaiting 的调用路径（如旧单测）。
	if len(entries) == 0 && m.retry != nil {
		n := m.retry
		entries = []*retryEntry{{
			outcome:  "waiting",
			attempt:  n.Attempt,
			maxTries: n.MaxAttempts,
			reason:   n.Reason,
			detail:   n.Detail,
			repeated: 1,
			deadline: c.Now().Add(max(time.Second, n.Delay)),
			expanded: m.retryExpanded,
		}}
	}
	if len(entries) == 0 {
		return
	}

	reduced := a.reduceMotion(c)
	retryCol := ui.Column(c.Key(fmt.Sprintf("retry-%d", m.id))).FillWidth().Gap(4)
	retryCol.Children(func() {
		for idx, item := range entries {
			entry := item
			if entry.outcome == "gave_up" {
				continue
			}
			var summary string
			switch entry.outcome {
			case "recovered":
				summary = msgs.ChatRetryRecovered(entry.attempt, entry.reason)
			case "stopped":
				summary = msgs.ChatRetryStopped(entry.attempt, entry.maxTries, entry.reason)
			default: // waiting
				remSec := int(math.Ceil(max(1.0, entry.deadline.Sub(c.Now()).Seconds())))
				if !entry.deadline.IsZero() {
					c.After(500 * time.Millisecond)
				}
				reason := entry.reason
				if entry.repeated >= 3 {
					reason = msgs.ChatRetryRepeatedReason(entry.repeated, reason)
				}
				summary = msgs.ChatRetryWaiting(entry.attempt, entry.maxTries, reason, remSec)
			}
			expandable := strings.TrimSpace(entry.detail) != "" && strings.TrimSpace(entry.detail) != strings.TrimSpace(entry.reason)
			rowKey := fmt.Sprintf("retry-%d-%d", m.id, idx)

			renderLead := func() {
				switch entry.outcome {
				case "recovered":
					ui.Icon(c, iconCheckCircle).Size(13, 13).TextColor(p.inkFaint).Shrink(0)
				case "stopped":
					ui.Icon(c, iconCircleStop).Size(13, 13).TextColor(p.inkFaint).Shrink(0)
				default:
					drawStatusSpinner(c, 13, p.inkFaint, reduced)
				}
			}

			var detailShown float32
			if expandable {
				btn := ui.ButtonBase(c.Key(rowKey+"-hdr")).AlignSelf(ui.Start).MaxWidthPercent(100).
					Padding(2, 2).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(summary)
				btn.Children(func() {
					ui.Row(c).Gap(8).AlignItems(ui.Center).MaxWidthPercent(100).Children(func() {
						renderLead()
						ui.Text(c, summary).FontSize(13).TextColor(p.inkFaint).FontFeatures("tnum").SingleLine().Shrink(1).MinWidth(0)
						arrowCol := p.inkFaint
						if btn.Hovered() {
							arrowCol = p.inkMuted
						}
						rotatingChevron(c, entry.expanded, 10, arrowCol, 0.25, reduced)
					})
				})
				btn.OnClick(func() {
					shrinking := float32(0)
					if entry.expanded {
						shrinking = detailShown
					}
					view.holdTranscript(c.Now(), shrinking)
					entry.expanded = !entry.expanded
					m.retryExpanded = entry.expanded
				})
			} else {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Padding(2, 2).Children(func() {
					renderLead()
					ui.Text(c, summary).FontSize(13).TextColor(p.inkFaint).FontFeatures("tnum").SingleLine().Shrink(1).MinWidth(0)
				})
			}

			if expandable {
				detailShown = plumeCollapse(c, rowKey+"-detail-collapse", entry.expanded, reduced, func() {
					ui.Scroll(c.Key(rowKey+"-detail")).FillWidth().MaxHeight(160).Radius(p.rBtn).
						Background(p.input).Border(1, p.lineSoft).Children(func() {
						ui.Box(c).FillWidth().Padding(8, 10).Children(func() {
							ui.Text(c, entry.detail).Font("monospace").FontSize(12).LineHeight(1.45).TextColor(p.inkFaint).Selectable()
						})
					})
				})
			}
		}
	})
}

// buildTranscriptTail 在转录最底部统一画运行行（RunningRow）或停下/失败续写行（去重，绝不双出继续按钮）。
func (a *app) buildTranscriptTail(c *ui.Context, view *sessionView, turnMsgs []*chatMessage, last *chatMessage, running, revealed bool, p palette) {
	if last == nil {
		return
	}
	if running || !last.done || !revealed {
		a.buildRunningIndicator(c, view, turnMsgs, last, p)
		return
	}

	m := locales.In(c.Locale())
	// 失败态：对齐旧 Plume HiccupRow gave_up 中性卡片（无红字、按 hint 给设置或继续入口，不再叠加重复 ResumeRow）。
	if last.failed != "" {
		card := ui.Column(c.Key(fmt.Sprintf("fail-card-%d", last.id))).FillWidth().MaxWidth(540).
			Padding(12, 14).Gap(6).Radius(p.rCard).Background(p.card).Border(1, p.line)
		card.Children(func() {
			ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, iconCircleAlert).Size(15, 15).TextColor(p.inkMuted).Shrink(0)
				ui.Text(c, last.failed).FontSize(13.5).LineHeight(1.45).TextColor(p.inkMuted).Selectable().Grow(1).MinWidth(0)
				if last.failedHint == "check-key" || last.failedHint == "check-model" {
					tip := m.ChatOpenSettingsCheckKey()
					if last.failedHint == "check-model" {
						tip = m.ChatOpenSettingsCheckModel()
					}
					a.quietIconButton(c, fmt.Sprintf("fail-settings-%d", last.id), iconSettings, m.ChatGoToSettings(), tip, p, func() {
						a.settingsSection = secModels
						a.settingsOpen = true
					})
				}
				a.quietIconButton(c, fmt.Sprintf("fail-cont-%d", last.id), iconPlay, m.ChatContinue(), m.ChatContinueTooltip(), p, a.continueCurrent)
				a.quietIconButton(c, fmt.Sprintf("fail-retry-%d", last.id), iconRotateCcw, m.RetryConfirmButton(), m.ChatRegenerateTooltip(), p, func() {
					a.retryConfirm = true
				})
			})
		})
		return
	}

	if last.stopped {
		a.buildResumeRow(c, m.ChatPaused(), last.id, p)
	}
}

// buildResumeRow 对齐旧 Plume ResumeRow.tsx：页面上最安静的注脚（20px 轻量图标按钮，重试带确认弹窗）。
func (a *app) buildResumeRow(c *ui.Context, note string, msgID int, p palette) {
	m := locales.In(c.Locale())
	ui.Row(c.Key(fmt.Sprintf("resume-%d", msgID))).Height(24).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, note).FontSize(13).TextColor(p.inkFaint).SingleLine()
		ui.Text(c, "·").FontSize(13).TextColor(p.line).SingleLine()
		a.quietIconButton(c, fmt.Sprintf("resume-cont-%d", msgID), iconPlay, m.ChatContinue(), m.ChatContinueTooltip(), p, a.continueCurrent)
		a.quietIconButton(c, fmt.Sprintf("resume-retry-%d", msgID), iconRotateCcw, m.RetryConfirmButton(), m.ChatRegenerateTooltip(), p, func() {
			a.retryConfirm = true
		})
	})
}

func (a *app) quietIconButton(c *ui.Context, key string, icon *ui.SVG, label, tip string, p palette, onClick func()) {
	iconButton(c, p, iconButtonSpec{
		key:      key,
		icon:     icon,
		label:    label,
		tooltip:  tip,
		size:     20,
		iconSize: 11,
		radius:   p.rSM,
		onClick:  onClick,
	})
}

// buildUserMessageActions 对齐旧 Plume UserBubble.tsx：
// 顺序：时间 → 复制 → 撤回 → 编辑 → 分叉；悬停或键盘焦点落入时显现，按钮 26×26、间距 6px。
func (a *app) buildUserMessageActions(c *ui.Context, m *chatMessage, hoverTarget ui.Element, isLastUser, sessionRunning bool, p palette) {
	msgs := locales.In(c.Locale())
	reveal := fadeRevealPose(hoverTarget.Hovered() || hoverTarget.FocusWithin() || c.Now().Before(m.copiedUntil))
	actions := ui.Row(c.Key(fmt.Sprintf("actions-%d", m.id))).Height(26).Gap(6).AlignItems(ui.Center).
		AnimatePose(reveal, hoverFadeAnimation(a.reduceMotion(c)))
	actions.Children(func() {
		ui.Text(c, formatSentAtFor(msgs, m.createdAt, c.Now())).FontSize(12).TextColor(p.inkFaint).FontFeatures("tnum").
			Tooltip(m.createdAt.Format("2006/01/02 15:04:05"))
		a.copyMiniButton(c, m, p)
		if m.seq >= 0 {
			undoTip := msgs.ChatRevertEditLabel()
			if sessionRunning {
				undoTip = msgs.ChatRevertDisabledRunning()
			}
			a.miniActionButtonDisabled(c, fmt.Sprintf("revert-%d", m.id), iconUndo, msgs.ChatRevertEditLabel(), undoTip, sessionRunning, false, p, func() {
				a.requestRevertMessage(c, m, isLastUser)
			})

			editTip := msgs.ChatEditResendLabel()
			if sessionRunning {
				editTip = msgs.ChatEditDisabledRunning()
			} else if !isLastUser {
				editTip = msgs.ChatEditDisabledNotLast()
			}
			a.miniActionButtonDisabled(c, fmt.Sprintf("edit-%d", m.id), iconPencil, msgs.ChatEditResendLabel(), editTip, sessionRunning || !isLastUser, false, p, func() {
				a.beginInlineEdit(c, m)
			})

			// 分叉不动原会话，运行中也允许（对齐 ForkAction.tsx：Split 旋转 90°）。
			a.miniActionButtonDisabled(c, fmt.Sprintf("fork-user-%d", m.id), iconSplit, msgs.ChatForkHere(), msgs.ChatForkHere(), false, true, p, func() {
				a.forkAtMessage(m)
			})
		}
	})
}

// buildReplyActions 对齐旧 Plume MessageActions.tsx：时间 → 耗时与速率（带明细 Tooltip）→ 复制 → 分叉（移除多余整条引用键，保持克制）。
// turnHovered 为真时（单独成行的收尾页脚所在那一轮正被悬停）也显出来。
func (a *app) buildReplyActions(c *ui.Context, m *chatMessage, hoverTarget ui.Element, turnHovered bool, stats *turnFooterStats, sessionRunning bool, p palette) {
	msgs := locales.In(c.Locale())
	reveal := fadeRevealPose(turnHovered || hoverTarget.Hovered() || hoverTarget.FocusWithin() || c.Now().Before(m.copiedUntil))
	badge, badgeTip := formatTurnStatsBadgeFor(msgs, stats)
	actions := ui.Row(c.Key(fmt.Sprintf("actions-%d", m.id))).Height(26).Gap(6).AlignItems(ui.Center).
		AnimatePose(reveal, hoverFadeAnimation(a.reduceMotion(c)))
	actions.Children(func() {
		ui.Text(c, formatSentAtFor(msgs, m.createdAt, c.Now())).FontSize(12).TextColor(p.inkFaint).FontFeatures("tnum").
			Tooltip(m.createdAt.Format("2006/01/02 15:04:05"))
		if badge != "" {
			t := ui.Text(c, badge).Font("monospace").FontSize(12).TextColor(p.inkFaint).FontFeatures("tnum").Padding(2, 4)
			if badgeTip != "" {
				t.Tooltip(badgeTip)
			}
		}
		a.copyMiniButton(c, m, p)
		if m.seq >= 0 && len(m.toolCalls) == 0 && m.done {
			a.miniActionButtonDisabled(c, fmt.Sprintf("fork-%d", m.id), iconSplit, msgs.ChatForkHere(), msgs.ChatForkHere(), false, true, p, func() {
				a.forkAtMessage(m)
			})
		}
	})
}

func formatTurnStatsBadge(stats *turnFooterStats) (badge, tip string) {
	return formatTurnStatsBadgeFor(locales.In(i18n.Locale()), stats)
}

func formatTurnStatsBadgeFor(m locales.Messages, stats *turnFooterStats) (badge, tip string) {
	if stats == nil || stats.totalDuration <= 0 {
		return "", ""
	}
	decode := stats.decodeDuration
	if decode <= 0 {
		decode = stats.totalDuration
	}
	if stats.outputTokens > 0 && decode > 0 {
		badge = fmt.Sprintf("%s · %.1f tok/s", formatSpan(stats.totalDuration), float64(stats.outputTokens)/decode.Seconds())
	} else {
		badge = formatSpan(stats.totalDuration)
	}
	var lines []string
	if stats.modelDuration > 0 && stats.requestCount > 0 {
		lines = append(lines, m.ChatTurnMetaSummary(formatSpan(stats.totalDuration), formatSpan(stats.modelDuration), stats.requestCount))
	}
	if stats.outputTokens > 0 && decode > 0 {
		lines = append(lines, m.ChatTurnMetaDecode(stats.outputTokens, formatSpan(decode)))
	}
	return badge, strings.Join(lines, "\n")
}

func (a *app) miniActionButton(c *ui.Context, key string, icon *ui.SVG, tip string, p palette, onClick func()) {
	a.miniActionButtonDisabled(c, key, icon, tip, tip, false, false, p, onClick)
}

func (a *app) miniActionButtonDisabled(c *ui.Context, key string, icon *ui.SVG, label, tip string, disabled, rotate90 bool, p palette, onClick func()) {
	iconButton(c, p, iconButtonSpec{
		key:      key,
		icon:     icon,
		label:    label,
		tooltip:  tip,
		size:     26,
		iconSize: 12.5,
		radius:   p.rBtn,
		disabled: disabled,
		rotate90: rotate90,
		onClick:  onClick,
	})
}

// formatSentAt 对齐旧 Plume 的 formatSentAt：月、日、时刻，年份只在不是今年时才写。
func formatSentAt(at, now time.Time) string {
	return formatSentAtFor(locales.In(i18n.Locale()), at, now)
}

func formatSentAtFor(m locales.Messages, at, now time.Time) string {
	if at.Year() != now.Year() {
		return m.ChatDateWithYear(at, at.Format("15:04"))
	}
	return m.ChatDateThisYear(at, at.Format("15:04"))
}

func formatSpan(d time.Duration) string {
	seconds := d.Seconds()
	if seconds < 60 {
		return fmt.Sprintf("%.1fs", seconds)
	}
	whole := int(seconds)
	minutes := whole / 60
	if minutes >= 60 {
		return fmt.Sprintf("%dh %dm", minutes/60, minutes%60)
	}
	return fmt.Sprintf("%dm %02ds", minutes, whole%60)
}

func formatElapsed(d time.Duration) string {
	total := max(0, int(d.Seconds()))
	minutes := total / 60
	if minutes >= 60 {
		return fmt.Sprintf("%dh %dm", minutes/60, minutes%60)
	}
	if minutes > 0 {
		return fmt.Sprintf("%dm %02ds", minutes, total%60)
	}
	return fmt.Sprintf("%ds", total)
}

func formatTokens(n int) string {
	switch {
	case n >= 1_000_000_000:
		return fmt.Sprintf("%.1fB", float64(n)/1_000_000_000)
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	case n >= 1_000:
		return fmt.Sprintf("%.1fk", float64(n)/1_000)
	}
	return fmt.Sprintf("%d", n)
}

const (
	runningRowStall        = 2 * time.Second
	runningStreamStall     = 4 * time.Second
	runningSilentThreshold = 15 * time.Second
	runningPhraseInterval  = 4200 * time.Millisecond
	runningLongPatience    = 45 * time.Second
	runningToolHold        = 2 * time.Second

	charsPerToken  = 3.5
	liveRateWindow = 4 * time.Second
	liveRateSettle = 1200 * time.Millisecond

	streamTraceWidth     = 36
	streamTraceHeight    = 14
	streamTracePxPerSec  = 9.0
	streamTraceSpan      = 4 * time.Second
	streamTraceBin       = 200 * time.Millisecond
	streamTraceFullChars = 60.0
)

var (
	moodPhrases = map[string][]string{
		"listening":  {"Reading up", "Skimming", "Digging in", "Getting the lay of it", "Poking around the source"},
		"composing":  {"Writing", "Drafting", "Putting it down", "Getting it on paper", "Laying down code"},
		"shaping":    {"Reworking", "Editing", "Reshaping it", "Moving things around", "Knocking it into shape"},
		"working":    {"Running it", "Kicking it off", "Letting it rip", "Waiting on the shell", "Turning the crank"},
		"searching":  {"Hunting", "Rummaging", "Casting about", "Following the thread", "Combing through"},
		"solving":    {"Proving it", "Running the gauntlet", "Making sure", "Putting it through its paces"},
		"connecting": {"Having a look", "Reaching out"},
		"weaving":    {"Plotting", "Lining it up", "Sketching the order", "Working out the steps"},
		"breathing":  {"Thinking", "Mulling", "Turning it over", "Chewing on it", "Working it out", "Pondering"},
	}
	longPhrases     = []string{"Still at it", "This one's stubborn", "Taking its time", "Nearly there", "Wrestling with it"}
	runningTestHint = regexp.MustCompile(`(?i)\b(test|jest|vitest|pytest|spec|coverage)\b`)
)

type rateSample struct {
	at    time.Time
	chars int
}

type textArrival struct {
	at    time.Time
	chars int
}

func estimateTokens(text string) int {
	return int(math.Round(float64(utf8.RuneCountInString(text)) / charsPerToken))
}

func replyActiveBytesAndChars(m *chatMessage) (totalBytes, producedChars, draftChars int) {
	if m == nil {
		return 0, 0, 0
	}
	if strings.TrimSpace(m.text) != "" {
		n := utf8.RuneCountInString(m.text)
		totalBytes += len(m.text)
		producedChars += n
		draftChars += n
	}
	if strings.TrimSpace(m.thinking) != "" {
		n := utf8.RuneCountInString(m.thinking)
		totalBytes += len(m.thinking)
		producedChars += n
		draftChars += n
	}
	for _, tc := range m.toolCalls {
		if tc.partialInput != "" {
			totalBytes += len(tc.partialInput)
			draftChars += utf8.RuneCountInString(tc.partialInput)
		} else if len(tc.input) > 0 {
			totalBytes += len(tc.input)
			draftChars += utf8.RuneCountInString(string(tc.input))
		}
	}
	return totalBytes, producedChars, draftChars
}

func observeReplyProgress(m *chatMessage, now time.Time) {
	if m.runStartedAt.IsZero() {
		m.runStartedAt = now
	}
	totalBytes, producedChars, draftChars := replyActiveBytesAndChars(m)
	if m.progressAt.IsZero() {
		m.progressAt = now
		m.progressLen = totalBytes
		m.traceChars = draftChars
	}
	if totalBytes != m.progressLen {
		m.progressLen = totalBytes
		m.progressAt = now
		if grew := draftChars - m.traceChars; grew > 0 {
			m.arrivals = appendTextArrival(m.arrivals, now, grew)
		}
		m.traceChars = draftChars
	}
	if producedChars > 0 {
		m.rateSamples = pushRateSample(m.rateSamples, now, producedChars)
		if rateTrustworthy(m.rateSamples) {
			m.liveRate = rateFrom(m.rateSamples)
		}
	}
}

func appendTextArrival(arrivals []textArrival, now time.Time, chars int) []textArrival {
	cutoff := now.Add(-(streamTraceSpan + streamTraceBin))
	kept := arrivals[:0]
	for _, a := range arrivals {
		if !a.at.Before(cutoff) {
			kept = append(kept, a)
		}
	}
	return append(kept, textArrival{at: now, chars: chars})
}

func pushRateSample(samples []rateSample, at time.Time, chars int) []rateSample {
	if n := len(samples); n > 0 {
		last := samples[n-1]
		if chars < last.chars {
			return []rateSample{{at: at, chars: chars}}
		}
		if !at.After(last.at) {
			samples[n-1] = rateSample{at: at, chars: chars}
			return trimIdleRateHead(samples)
		}
	}
	next := append(samples, rateSample{at: at, chars: chars})
	cutoff := at.Add(-liveRateWindow)
	firstInside := len(next)
	for i, s := range next {
		if !s.at.Before(cutoff) {
			firstInside = i
			break
		}
	}
	if len(next)-firstInside >= 2 {
		next = compactRateSamples(next[firstInside:])
	} else if len(next) > 2 {
		next = compactRateSamples(next[len(next)-2:])
	}
	return trimIdleRateHead(next)
}

func trimIdleRateHead(samples []rateSample) []rateSample {
	head := 0
	for head+1 < len(samples) && samples[head+1].chars == samples[head].chars {
		head++
	}
	if limit := len(samples) - 2; head > limit {
		head = limit
	}
	if head <= 0 {
		return samples
	}
	return compactRateSamples(samples[head:])
}

func compactRateSamples(samples []rateSample) []rateSample {
	out := make([]rateSample, len(samples))
	copy(out, samples)
	return out
}

func rateFrom(samples []rateSample) float64 {
	if len(samples) < 2 {
		return 0
	}
	first, last := samples[0], samples[len(samples)-1]
	seconds := last.at.Sub(first.at).Seconds()
	if seconds <= 0 {
		return 0
	}
	chars := last.chars - first.chars
	if chars <= 0 {
		return 0
	}
	return float64(chars) / charsPerToken / seconds
}

func rateTrustworthy(samples []rateSample) bool {
	if len(samples) < 2 {
		return false
	}
	span := samples[len(samples)-1].at.Sub(samples[0].at)
	return span >= liveRateSettle && rateFrom(samples) > 0
}

func runningMood(toolName, summary string, retrying, writing bool) string {
	if retrying {
		return "connecting"
	}
	if summary != "" && runningTestHint.MatchString(summary) {
		return "solving"
	}
	name := strings.ToLower(strings.TrimSpace(toolName))
	if name != "" {
		if strings.Contains(name, "todo") || strings.Contains(name, "checklist") || name == "plan" || strings.HasSuffix(name, "_plan") {
			return "weaving"
		}
		switch name {
		case "read", "view":
			return "listening"
		case "write", "create":
			return "composing"
		case "edit", "modify":
			return "shaping"
		case "bash", "command", "watch":
			return "working"
		case "ls", "glob", "grep", "find", "search", "list":
			return "searching"
		case "job":
			return "breathing"
		}
		return "breathing"
	}
	if writing {
		return "composing"
	}
	return "breathing"
}

func runningPhraseForMood(mood string, elapsed time.Duration) string {
	tick := max(0, int(elapsed/runningPhraseInterval))
	if elapsed >= runningLongPatience {
		return longPhrases[tick%len(longPhrases)] + "…"
	}
	pool := moodPhrases[mood]
	if len(pool) == 0 {
		pool = moodPhrases["breathing"]
	}
	return pool[tick%len(pool)] + "…"
}

func runningStageStatus(awaiting bool, quiet time.Duration) (text string, warn bool) {
	return runningStageStatusFor(locales.In(i18n.Locale()), awaiting, quiet)
}

func runningStageStatusFor(m locales.Messages, awaiting bool, quiet time.Duration) (text string, warn bool) {
	if awaiting {
		if quiet >= runningSilentThreshold {
			return m.ChatRunningIdleInitial(), true
		}
		return "", false
	}
	if quiet >= runningStreamStall {
		return m.ChatRunningIdleQuiet(int(quiet.Seconds())), quiet >= runningSilentThreshold
	}
	return "", false
}

func nextRunningWake(elapsed, quietFor time.Duration, awaiting bool) time.Duration {
	wait := time.Second - elapsed%time.Second
	if nextPhrase := runningPhraseInterval - elapsed%runningPhraseInterval; nextPhrase < wait {
		wait = nextPhrase
	}
	if elapsed < runningLongPatience {
		if toLong := runningLongPatience - elapsed; toLong < wait {
			wait = toLong
		}
	}
	switch {
	case awaiting && quietFor < runningSilentThreshold:
		if toSilent := runningSilentThreshold - quietFor; toSilent < wait {
			wait = toSilent
		}
	case !awaiting && quietFor < runningStreamStall:
		if toStall := runningStreamStall - quietFor; toStall < wait {
			wait = toStall
		}
	case !awaiting:
		if nextQuietSec := time.Second - quietFor%time.Second; nextQuietSec < wait {
			wait = nextQuietSec
		}
	}
	return wait
}

// buildRunningIndicator 对齐旧 Plume RunningRow.tsx + RunningIndicator.tsx：
// - 等审批时切为 6 段虚线环 +「等待你的确认」；
// - 正在流式输出正文时占 24px 透明槽不晃动，断流满 2 秒重新浮现；
// - 思考与流式工具参数均驱动进展、心电图、估算 token 与速率，不再满 15s 误报静候回音；
// - 9 情绪 ThinkingOrb + SwapText(650ms 防闪) + CountUp 缓走。
func (a *app) buildRunningIndicator(c *ui.Context, view *sessionView, turnMsgs []*chatMessage, m *chatMessage, p palette) {
	msgs := locales.In(c.Locale())
	reduced := a.reduceMotion(c)
	if a.hasPendingApprovalForCurrent() {
		ui.Row(c.Key("run-waiting-approval")).Height(24).Gap(8).AlignItems(ui.Center).Children(func() {
			drawStatusSpinner(c, 14, p.inkMuted, reduced)
			ui.Text(c, msgs.ChatWaitingApproval()).FontSize(13).TextColor(p.inkMuted).SingleLine()
		})
		return
	}

	now := c.Now()
	if !m.done {
		observeReplyProgress(m, now)
	}

	// 收集本轮正在执行（含流式 pending）的工具。
	var activeCalls []*toolCallEntry
	for _, tm := range turnMsgs {
		for _, tc := range tm.toolCalls {
			if !tc.done && !isUnclassifiedPendingTool(tc) {
				activeCalls = append(activeCalls, tc)
			}
		}
	}
	toolsBusy := len(activeCalls) > 0
	retrying := m.retry != nil

	answering := strings.TrimSpace(m.text) != ""
	_, _, draftChars := replyActiveBytesAndChars(m)
	hasDraft := draftChars > 0
	quietFor := time.Duration(0)
	if !m.progressAt.IsZero() {
		quietFor = max(now.Sub(m.progressAt), 0)
	}
	stalled := !m.done && answering && quietFor >= runningRowStall
	if m.done || (answering && !stalled && !toolsBusy) {
		if !m.done {
			c.After(runningRowStall - quietFor)
		}
		ui.Box(c.Key(fmt.Sprintf("run-slot-%d", m.id))).Height(24)
		return
	}

	turnStart := m.runStartedAt
	if len(turnMsgs) > 0 && !turnMsgs[0].runStartedAt.IsZero() {
		turnStart = turnMsgs[0].runStartedAt
	}
	elapsed := max(now.Sub(turnStart), 0)
	awaiting := !hasDraft
	c.After(nextRunningWake(elapsed, quietFor, awaiting))

	mood := "breathing"
	var idlePhrase string
	var factKey string
	var factText string
	if retrying {
		mood = "connecting"
		factKey = "idle"
	} else if toolsBusy {
		toolName := activeCalls[len(activeCalls)-1].name
		toolSum := summarizeToolInput(toolName, activeCalls[len(activeCalls)-1].effectiveInput())
		mood = runningMood(toolName, toolSum, false, false)
		factText = describeRunningCallsFor(msgs, activeCalls, a.currentSessionCWD())
		if len(activeCalls) == 1 && activeCalls[0].id != "" {
			factKey = activeCalls[0].id
		} else if len(activeCalls) > 1 {
			factKey = "parallel"
		} else {
			factKey = "tool:" + factText
		}
		idlePhrase = runningPhraseForMood(mood, elapsed)
	} else {
		toolHintName, toolHintSummary := "", ""
		if !view.lastToolFinishedAt.IsZero() && now.Sub(view.lastToolFinishedAt) < runningToolHold {
			toolHintName = view.lastToolName
			toolHintSummary = view.lastToolSummary
		}
		mood = runningMood(toolHintName, toolHintSummary, retrying, answering)
		factKey = "idle"
		idlePhrase = runningPhraseForMood(mood, elapsed)
	}

	// 本轮累计已输出 token（含思考与工具参数估算；纯空白未开口时不计入）。
	tokens := 0
	if hasDraft {
		tokens += int(math.Round(float64(draftChars) / charsPerToken))
	}
	for _, tm := range turnMsgs {
		if tm == m {
			continue
		}
		if tm.outputTokens > 0 {
			tokens += tm.outputTokens
		} else {
			_, _, cDraft := replyActiveBytesAndChars(tm)
			if cDraft > 0 {
				tokens += int(math.Round(float64(cDraft) / charsPerToken))
			}
		}
	}

	streamStalled := !awaiting && !toolsBusy && quietFor >= runningStreamStall
	streaming := !awaiting && !streamStalled && !toolsBusy
	var statusText string
	var statusWarn bool
	if !toolsBusy && !retrying {
		statusText, statusWarn = runningStageStatusFor(msgs, awaiting, quietFor)
	}

	readout := func(text string, sep bool) {
		if sep {
			ui.Text(c, "·").FontSize(13).TextColor(p.inkFaint).Shrink(0)
		}
		ui.Text(c, text).FontSize(13).TextColor(p.inkFaint).FontFeatures("tnum").SingleLine().Shrink(0)
	}

	row := ui.Row(c.Key(fmt.Sprintf("run-%d", m.id))).Height(24).Gap(8).AlignItems(ui.Center).Clip()
	animateArrivalFade(c, row, motion.DurationSmall, motion.EaseOut, reduced)

	// 对齐原版 RunningIndicator useRunningFact：工具短语至少保持 650ms，快工具结束时不闪回闲话。
	said := ui.Local(row, "run-fact-texts", func() map[string]string { return map[string]string{} })
	heldFactKey := plumeHeldKey(c, row, "run-fact-key", factKey, 650*time.Millisecond, reduced)
	if factKey != "idle" && factText != "" {
		(*said)[factKey] = factText
	}
	for k := range *said {
		if k != heldFactKey && k != factKey {
			delete(*said, k)
		}
	}
	shownPhrase := ""
	phraseGlide := false
	if !retrying {
		if heldFactKey != "idle" {
			if heldText := (*said)[heldFactKey]; heldText != "" {
				shownPhrase = heldText
				phraseGlide = true
			}
		}
		if shownPhrase == "" {
			shownPhrase = idlePhrase
		}
	}
	shownTokens := tokens
	if tokens > 0 {
		shownTokens = max(1, int(math.Round(float64(plumeCountUp(c, row, "run-tokens", float32(tokens), 520*time.Millisecond, false, reduced)))))
	}
	shownRate := m.liveRate
	if (streaming || toolsBusy) && m.liveRate >= 0.05 {
		shownRate = float64(plumeCountUp(c, row, "run-rate", float32(m.liveRate), 240*time.Millisecond, true, reduced))
	}

	row.Children(func() {
		drawThinkingOrbForMood(c.Key("run-orb"), 20, mood, p, reduced)
		if shownPhrase != "" {
			plumeSwapText(c, fmt.Sprintf("run-swap-%d", m.id), shownPhrase, 13, p.inkMuted, p.ink, phraseGlide, reduced)
		}
		readout(formatElapsed(elapsed), shownPhrase != "")
		if shownTokens > 0 {
			readout("↓ "+formatTokens(shownTokens)+" tokens", true)
		}
		if (streaming || toolsBusy) && shownRate >= 0.05 {
			readout(fmt.Sprintf("%.1f tok/s", shownRate), true)
		}
		if streaming && len(m.arrivals) > 0 {
			ui.Text(c, "·").FontSize(13).TextColor(p.inkFaint).Shrink(0)
			drawStreamTrace(c, m.arrivals, p.accent, reduced)
		}
		if statusText != "" {
			ui.Text(c, "·").FontSize(13).TextColor(p.inkFaint).Shrink(0)
			baseCol, litCol := p.inkFaint, p.inkMuted
			if statusWarn {
				baseCol = p.warning
				litCol = p.warning.Mix(p.ink, 0.45)
			}
			plumeRollText(c, fmt.Sprintf("run-stage-%d", m.id), statusText, 13, baseCol, litCol, true, reduced)
		}
	})
}

func (a *app) copyMiniButton(c *ui.Context, m *chatMessage, p palette) {
	msgs := locales.In(c.Locale())
	copyIconButton(c, p, copyButtonSpec{
		key:      fmt.Sprintf("copy-%d", m.id),
		label:    msgs.CommonCopy(),
		tooltip:  msgs.ChatCopyMessageTooltip(),
		text:     m.text,
		until:    &m.copiedUntil,
		size:     26,
		iconSize: 12.5,
		radius:   p.rBtn,
	})
}

// userInputHistory 收集当前会话用户发过的历史文案（最新在前），供空输入框 ↑/↓ 翻阅。
func (a *app) userInputHistory() []string {
	view := a.currentView()
	if view == nil {
		return nil
	}
	var out []string
	for i := len(view.messages) - 1; i >= 0; i-- {
		if view.messages[i].mine {
			if t := strings.TrimSpace(view.messages[i].text); t != "" {
				out = append(out, t)
			}
		}
	}
	return out
}

// contextUsageSummary 计算当前会话最近一次回复的上下文占比与各项读数。
type contextUsageInfo struct {
	usedTokens  int
	windowTotal int
	ratio       float64
	input       int
	output      int
	cacheRead   int
	cacheWrite  int
}

func (a *app) currentContextUsage() (contextUsageInfo, bool) {
	model, ok := a.activeModel()
	if !ok || model.contextTokens <= 0 {
		return contextUsageInfo{}, false
	}
	view := a.currentView()
	if view == nil || len(view.messages) == 0 {
		return contextUsageInfo{}, false
	}
	lastUsageIdx := -1
	var lastUsage *llm.Usage
	for i := len(view.messages) - 1; i >= 0; i-- {
		if !view.messages[i].mine && view.messages[i].done && view.messages[i].usage != nil && view.messages[i].usage.Total > 0 {
			lastUsageIdx = i
			lastUsage = view.messages[i].usage
			break
		}
	}
	if lastUsage == nil {
		return contextUsageInfo{}, false
	}
	used := lastUsage.Total
	for i := lastUsageIdx + 1; i < len(view.messages); i++ {
		used += estimateTokens(view.messages[i].text)
	}
	return contextUsageInfo{
		usedTokens:  used,
		windowTotal: model.contextTokens,
		ratio:       float64(used) / float64(model.contextTokens),
		input:       lastUsage.Input,
		output:      lastUsage.Output,
		cacheRead:   lastUsage.CacheRead,
		cacheWrite:  lastUsage.CacheWrite,
	}, true
}

// buildComposer 对齐旧 Plume Composer.tsx + ComposerShell.tsx + QueuedMessages.tsx + QuoteChip.tsx + AttachmentStrip.tsx。
func (a *app) buildComposer(c *ui.Context, p palette, centered bool) {
	m := locales.In(c.Locale())
	view := a.currentView()
	loading := view != nil && view.loading
	running := view != nil && view.cancel != nil
	_, hasModel := a.activeModel()

	outer := ui.Row(c.Key("composer-dock")).FillWidth().Justify(ui.Center)
	maxW := a.chatMaxWidth()
	if centered {
		maxW = welcomeMaxWidth
	} else {
		// 和消息流一样量这一列自己的宽度（都是上一帧的布局），首帧新挂载未提交时回退到常驻的 chat-pane 宽度。
		outerW := outer.Bounds().W
		if outerW <= 0 {
			outerW = a.chatPaneHandle.Bounds(c).W
		}
		padLeft, padRight := chatColumnInsets(outerW, maxW)
		outer.Padding(0, padRight, 19, padLeft)
		if !a.composerArriveAt.IsZero() && !a.reduceMotion(c) {
			from := ui.Pose{}
			if c.Now().Sub(a.composerArriveAt) < freshWindow {
				from = ui.Pose{Y: 16, Fade: 1}
			}
			animateFrom(c, outer, from, ui.Pose{}, ui.Animation{Duration: plumeDurationBase, Ease: easePlumeOut})
		}
	}

	outer.Children(func() {
		ui.Column(c.Key("composer-stack")).Grow(1).MinWidth(0).MaxWidth(maxW).Gap(8).Children(func() {
			a.buildApprovalBanner(c, p)
			if view != nil && len(view.queue) > 0 {
				a.buildQueueStrip(c, view, p)
			}
			ui.Box(c.Key("composer-tray-wrap")).FillWidth().Children(func() {
				if centered {
					a.buildWelcomePeek(c, p)
				}
				trayRadius := min(2*p.rBtn, 16)
				// 外层灰色托盘包住顶部工作区条与内部输入卡片，只由外层投射阴影避免两层间出现暗缝（对齐旧 Plume .plume-composer-tray）。
				ui.Column(c.Key("composer-tray")).FillWidth().Radius(trayRadius).
					Background(p.composerTray).
					Shadow(0, 20, 25, -5, ui.RGBA(0, 0, 0, 0.05)).
					Shadow(0, 8, 10, -6, ui.RGBA(0, 0, 0, 0.05)).
					Children(func() {
						a.buildComposerWorkspaceBar(c, p)

						card := ui.Column(c.Key("composer-card")).FillWidth().Radius(trayRadius).
							Background(p.float).
							Transition(motion.HoverColors()).
							Bind(&a.composerHandle)
						cardFocused := a.composerHandle.FocusWithin(c)

						card.Children(func() {
							if a.inputHistoryCursor >= 0 {
								hist := a.userInputHistory()
								ui.Row(c.Key("history-banner")).FillWidth().Padding(10, 16, 0, 16).Gap(6).AlignItems(ui.Center).Children(func() {
									ui.Text(c, m.ChatHistoryPosition(a.inputHistoryCursor+1, len(hist))).FontSize(12).TextColor(p.inkFaint).FontFeatures("tnum")
								})
							}

							if len(a.quotes) > 0 {
								a.buildQuoteStrip(c, p)
							}
							if len(a.attachments) > 0 {
								a.buildAttachmentStrip(c, p)
							}

							placeholder := m.ChatComposerPlaceholder()
							if running {
								placeholder = m.ChatComposerPlaceholderBusy()
							}
							input := ui.TextAreaBase(c.Key("composer-input"), &a.input).
								Label(m.ChatComposerLabel()).Placeholder(placeholder).
								PlaceholderColor(p.inkFaint).
								FontSize(a.prefs.fontSizeValue()).LineHeight(20.0/14.0).TextColor(p.ink).CaretColor(p.ink).
								Padding(12, 16, 12, 16).Lines(2, 8).AutoFocus().
								Bind(&a.inputHandle)
							if input.Focused() {
								// 新挂载首帧 AutoFocus 同步落焦时父链尚未 commit，FocusWithin 会滞后一帧；
								// 这里同步计入聚焦态，避免首帧画暗灰边框、下帧再闪成强调色。
								cardFocused = true
							}
							if a.pendingDraft != "" || a.pendingDraftSet {
								input.ReplaceText(0, math.MaxInt, a.pendingDraft)
								a.pendingDraft = ""
								a.pendingDraftSet = false
							}
							if a.ac.pendingCursor >= 0 {
								pos := a.ac.pendingCursor
								input.SetTextSelection(pos, pos)
								a.ac.pendingCursor = -1
							} else if a.pendingFocusEnd {
								n := utf8.RuneCountInString(a.input)
								input.SetTextSelection(n, n)
								a.pendingFocusEnd = false
							}
							if a.pendingFocus {
								a.inputHandle.Focus(c)
								a.pendingFocus = false
							}
							a.syncComposerAutocomplete(c, input)
							input.OnTextKey(func(key ui.TextKey) bool {
								if a.handleAutocompleteTextKey(key) {
									return true
								}
								if key.Key == ui.KeyV && key.Mods == ui.Cmd {
									if a.tryPasteClipboardImage() {
										return true
									}
									return false
								}
								if key.Key == ui.KeyUp && key.Mods == 0 && len(a.attachments) == 0 && (strings.TrimSpace(key.Text()) == "" || a.inputHistoryCursor >= 0) {
									hist := a.userInputHistory()
									if len(hist) > 0 {
										if a.inputHistoryCursor < 0 {
											a.inputHistoryBackup = key.Text()
											a.inputHistoryCursor = 0
										} else if a.inputHistoryCursor+1 < len(hist) {
											a.inputHistoryCursor++
										}
										key.SetText(hist[a.inputHistoryCursor])
										return true
									}
								}
								if key.Key == ui.KeyDown && key.Mods == 0 && a.inputHistoryCursor >= 0 {
									hist := a.userInputHistory()
									a.inputHistoryCursor--
									if a.inputHistoryCursor < 0 {
										key.SetText(a.inputHistoryBackup)
										a.inputHistoryBackup = ""
									} else if a.inputHistoryCursor < len(hist) {
										key.SetText(hist[a.inputHistoryCursor])
									}
									return true
								}
								if key.Key == ui.KeyEscape && key.Mods == 0 && a.inputHistoryCursor >= 0 {
									a.inputHistoryCursor = -1
									a.inputHistoryBackup = ""
									key.SetText("")
									return true
								}
								if key.Key == ui.KeyEnter && (key.Mods == 0 || key.Mods == ui.Cmd) {
									text := strings.TrimSpace(key.Text())
									if text == "/clear" && len(a.attachments) == 0 && len(a.quotes) == 0 {
										key.SetText("")
										a.openSession("")
										return true
									}
									if loading || !hasModel || a.agent == nil || (text == "" && len(a.attachments) == 0 && len(a.quotes) == 0) {
										return true
									}
									key.SetText("")
									a.sendFromComposer(text)
									return true
								}
								return false
							})

							hasPayload := strings.TrimSpace(a.input) != "" || len(a.attachments) > 0 || len(a.quotes) > 0
							canSend := !loading && hasModel && a.agent != nil && hasPayload
							submit := func() {
								text := strings.TrimSpace(a.input)
								if loading || !hasModel || a.agent == nil || (text == "" && len(a.attachments) == 0 && len(a.quotes) == 0) {
									return
								}
								a.sendFromComposer(text)
							}

							ui.Row(c).Padding(0, 16, 12, 12).AlignItems(ui.Center).Gap(4).Children(func() {
								// 左侧工具栏：+ 添加附件按钮（对齐 useComposerAttachments Plus 16px）+ 权限签。
								attBtn := ui.ButtonBase(c.Key("composer-attach")).Size(28, 28).Radius(p.rBtn).Center().
									Cursor(ui.CursorPointer).Label(m.AppAttachDialogTitle()).Tooltip(m.ChatAttachTooltip()).
									Transition(motion.HoverColors())
								attFg := p.ink
								if attBtn.Hovered() {
									attBtn.Background(p.cardHover)
								}
								attBtn.Children(func() {
									ui.Icon(c, iconPlus).Size(16, 16).TextColor(attFg)
								})
								attBtn.OnClick(a.addAttachmentsFromDialog)
								a.buildPermissionTrigger(c, p)

								ui.Spacer(c)

								// 右侧工具栏：上下文圆环 + 模型选择 + 推理强度 + 原地互换的发送/停止按钮。
								if ctxInfo, ok := a.currentContextUsage(); ok {
									a.buildContextRingTrigger(c, ctxInfo, p)
								}
								if hasModel {
									a.buildModelTrigger(c, p)
									a.buildThinkingTrigger(c, p)
								} else {
									a.buildConnectMagpieButton(c, p)
								}

								// 发送与停止始终是同一枚 28×28 按钮（对齐 ComposerSend，不在旁边另冒药丸按钮）。
								action := ui.ButtonBase(c.Key("send-stop")).Size(28, 28).Radius(p.rBtn).Center()
								icon, iconSize, iconColor := iconSend, float32(15), p.shell
								switch {
								case running:
									bg := p.elevated
									if action.Hovered() {
										bg = p.cardHover
									}
									action.Background(bg).Cursor(ui.CursorPointer).Label(m.CommonStop()).Tooltip(m.CommonStop())
									icon, iconSize, iconColor = iconStop, 18, p.ink
									action.OnClick(a.stopCurrent)
								case canSend:
									bg := p.ink
									if action.Hovered() {
										bg = p.ink.Alpha(0.80)
									}
									action.Background(bg).Cursor(ui.CursorPointer).Label(m.CommonSend()).Tooltip(m.CommonSend())
									action.OnClick(submit)
								default:
									action.Background(p.ink.Alpha(0.50)).Disabled(true).Label(m.CommonSend()).Tooltip(m.CommonSend())
								}
								action.Children(func() {
									ui.Icon(c, icon).Size(iconSize, iconSize).TextColor(iconColor)
								})
							})
						})
						borderCol := p.ink.Alpha(0.10)
						if cardFocused {
							const accentWeight, inkAlpha = float32(0.34), float32(0.15)
							outAlpha := accentWeight + (1-accentWeight)*inkAlpha
							borderCol = p.ink.Mix(p.accent, accentWeight/outAlpha).Alpha(outAlpha)
						} else if card.Hovered() {
							borderCol = p.ink.Alpha(0.15)
						}
						card.Border(1, borderCol)
					})
			})
		})
	})
}

// buildQueueStrip 对齐旧 Plume QueuedMessages.tsx：
// 外圈单层轻描边卡片（rounded-xl bg-card/40 border-line-soft），无多余标题和每行套娃边框；
// 每行 32px，含拖拽排序手柄、截断预览文本与右侧紧凑图标按钮（现在就发 / 删除 / 编辑）。
func (a *app) buildQueueStrip(c *ui.Context, view *sessionView, p palette) {
	m := locales.In(c.Locale())
	running := view.cancel != nil
	statusText := m.ChatQueuePausedStatus()
	nowTip := m.ChatQueueSendNow()
	if running {
		statusText = m.ChatQueueWaitingStatus()
		nowTip = m.ChatQueueSendNowBusyTooltip()
	}
	sortable := len(view.queue) > 1
	const rowH float32 = 32

	ui.Column(c.Key("queue-strip")).FillWidth().Radius(p.rCard).Background(p.card.Alpha(0.65)).
		Border(1, p.lineSoft).Clip().Transition(motion.Collapse()).Role(ui.RoleList).Label(m.ChatQueueListLabel()).Children(func() {
		for i, item := range view.queue {
			q := item
			idx := i
			preview := strings.TrimSpace(q.Text)
			if nl := strings.IndexAny(preview, "\r\n"); nl >= 0 {
				preview = preview[:nl]
			}
			if preview == "" && len(q.Attachments) > 0 {
				preview = m.ChatQueueAttachmentsPreview(len(q.Attachments))
			}

			// 拖拽排序偏移量（对齐 QueuedMessages.tsx offsetOf）。
			var offsetY float32
			draggingThis := view.queueDragging && view.queueDragID == q.ID
			if view.queueDragging {
				switch {
				case idx == view.queueDragFrom:
					offsetY = view.queueDragDeltaY
				case view.queueDragFrom < view.queueDragTo && idx > view.queueDragFrom && idx <= view.queueDragTo:
					offsetY = -rowH
				case view.queueDragFrom > view.queueDragTo && idx >= view.queueDragTo && idx < view.queueDragFrom:
					offsetY = rowH
				}
			}

			row := ui.Row(c.Key("qitem-"+q.ID)).FillWidth().Height(rowH).Padding(0, 8).
				AlignItems(ui.Center).Gap(8).Transition(motion.HoverColors())
			if draggingThis {
				row.Background(p.cardHover).ZIndex(2).AnimatePose(ui.Pose{Y: offsetY}, ui.Animation{})
			} else {
				if row.Hovered() {
					row.Background(p.cardHover)
				}
				if offsetY != 0 {
					row.AnimatePose(ui.Pose{Y: offsetY}, animOrInstant(ui.Animation{Duration: 180 * time.Millisecond, Ease: easePlumeOut}, a.reduceMotion(c)))
				} else {
					row.AnimatePose(ui.Pose{}, ui.Animation{})
				}
			}

			row.Children(func() {
				// 拖拽手柄（多条时支持拖动排序与 ↑↓ 键调整顺序）。
				grip := ui.ButtonBase(c.Key("qgrip-"+q.ID)).Size(16, 24).Center().Disabled(!sortable).
					Label(m.ChatQueueDragTooltip())
				if sortable {
					grip.Cursor(ui.CursorGrab).Tooltip(m.ChatQueueDragTooltip())
				}
				gripFg := p.inkFaint
				if sortable && grip.Hovered() {
					gripFg = p.inkMuted
				}
				grip.Children(func() {
					ui.Icon(c, iconGripVertical).Size(13, 13).TextColor(gripFg)
				})
				if sortable {
					if _, dy, ok := grip.Dragged(); ok {
						if !view.queueDragging {
							view.queueDragging = true
							view.queueDragID = q.ID
							view.queueDragFrom = idx
							view.queueDragDeltaY = 0
						}
						if view.queueDragID == q.ID {
							minDelta := -float32(view.queueDragFrom) * rowH
							maxDelta := float32(len(view.queue)-1-view.queueDragFrom) * rowH
							view.queueDragDeltaY = min(max(view.queueDragDeltaY+dy, minDelta), maxDelta)
							target := min(max(view.queueDragFrom+int(math.Round(float64(view.queueDragDeltaY/rowH))), 0), len(view.queue)-1)
							view.queueDragTo = target
						}
					}
					if _, _, ended := grip.DragEnded(); ended && view.queueDragging && view.queueDragID == q.ID {
						from, to := view.queueDragFrom, view.queueDragTo
						view.queueDragging = false
						view.queueDragID = ""
						view.queueDragDeltaY = 0
						if from != to && from >= 0 && from < len(view.queue) {
							a.moveQueueItem(view, q.ID, to-from)
						}
					}
					if grip.Shortcut(0, ui.KeyUp) && idx > 0 {
						a.moveQueueItem(view, q.ID, -1)
					}
					if grip.Shortcut(0, ui.KeyDown) && idx+1 < len(view.queue) {
						a.moveQueueItem(view, q.ID, 1)
					}
				}

				ui.Text(c, preview).FontSize(13.5).TextColor(p.inkMuted).SingleLine().Grow(1).MinWidth(0).
					Tooltip(preview + "\n\n" + statusText)

				ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(4).Children(func() {
					a.queueIconButton(c, "qnow-"+q.ID, iconCornerDownLeft, m.ChatQueueSendNow(), nowTip, false, p, func() {
						a.sendQueueItemNow(view, q.ID)
					})
					a.queueIconButton(c, "qdel-"+q.ID, iconTrash2, m.ChatQueueDeleteItem(), m.ChatQueueDeleteItem(), true, p, func() {
						a.removeQueueItem(view, q.ID)
					})
					a.queueIconButton(c, "qedit-"+q.ID, iconPencil, m.ChatEditMessageLabel(), m.ChatEditMessageLabel(), false, p, func() {
						a.editQueueItem(c, view, q.ID)
					})
				})
			})
		}
	})
}

func (a *app) queueIconButton(c *ui.Context, key string, icon *ui.SVG, label, tip string, danger bool, p palette, onClick func()) {
	tone := iconToneGhost
	if danger {
		tone = iconToneDangerHover
	}
	iconButton(c, p, iconButtonSpec{
		key:      key,
		icon:     icon,
		label:    label,
		tooltip:  tip,
		size:     22,
		iconSize: 13.5,
		radius:   p.rSM,
		tone:     tone,
		onClick:  onClick,
	})
}

// buildQuoteStrip 对齐旧 Plume QuoteChip.tsx：
// 多条引用横向紧凑排列（每枚高 32px、最宽 240px、ClipboardPen 图标 + 首行截断 + 右侧 ×），点击签打开 6 行完整引文预览弹层。
func (a *app) buildQuoteStrip(c *ui.Context, p palette) {
	m := locales.In(c.Locale())
	ui.Row(c.Key("composer-quotes")).FillWidth().Wrap().Padding(10, 16, 0, 16).Gap(6).Children(func() {
		for i := range a.quotes {
			q := a.quotes[i]
			firstLine := q.text
			for _, line := range strings.Split(q.text, "\n") {
				if trimmed := strings.TrimSpace(line); trimmed != "" {
					firstLine = trimmed
					break
				}
			}
			isOpen := a.quotePreviewID == q.id
			chip := ui.Row(c.Key("quote-chip-"+q.id)).Height(32).MaxWidth(240).Radius(p.rBtn).
				Background(p.card).Border(1, p.lineSoft).AlignItems(ui.Center).
				Bind(&a.quotes[i].handle).Transition(motion.TagPop())
			fg := p.inkMuted
			if chip.Hovered() || isOpen {
				fg = p.ink
			}
			chip.Children(func() {
				openBtn := ui.ButtonBase(c.Key("quote-open-"+q.id)).FillHeight().Padding(0, 4, 0, 8).
					Gap(6).AlignItems(ui.Center).Cursor(ui.CursorPointer).Shrink(1).MinWidth(0).
					Label(m.ChatViewQuoteLabel(firstLine))
				openBtn.Children(func() {
					ui.Icon(c, iconClipboardPen).Size(12, 12).TextColor(fg).Shrink(0)
					ui.Text(c, firstLine).FontSize(12).TextColor(fg).SingleLine().Shrink(1).MinWidth(0)
				})
				openBtn.OnClick(func() {
					if a.quotePreviewID == q.id {
						a.quotePreviewID = ""
					} else {
						a.closeTransientPopovers()
						a.quotePreviewID = q.id
					}
				})

				rmBtn := ui.ButtonBase(c.Key("quote-clear-"+q.id)).FillHeight().Padding(0, 6).Center().
					Cursor(ui.CursorPointer).Shrink(0).Label(m.ChatRemoveQuote()).Tooltip(m.ChatRemoveQuote())
				rmFg := p.inkFaint
				if rmBtn.Hovered() {
					rmFg = p.ink
				}
				rmBtn.Children(func() {
					ui.Icon(c, iconClose).Size(12, 12).TextColor(rmFg)
				})
				rmBtn.OnClick(func() { a.removeQuote(q.id) })
			})
		}
	})
}

// buildAttachmentStrip 对齐旧 Plume AttachmentStrip.tsx + attachments.css：
// - 图片为 56×56 正方形圆角缩略图（点击进看图器预览）；
// - 文件为 32px 高横签（按扩展名显示图标 + 中间截断保留扩展名）；
// - 移除按钮 × 仅在悬停附件时在右上角淡入显现，平时无遮挡。
func (a *app) buildAttachmentStrip(c *ui.Context, p palette) {
	m := locales.In(c.Locale())
	var lbImages []lightboxImage
	imgIndexByID := map[string]int{}
	for _, item := range a.attachments {
		if item.isImage {
			imgIndexByID[item.id] = len(lbImages)
			lbImages = append(lbImages, lightboxImage{title: item.name, path: item.mediaPath})
		}
	}

	ui.Row(c.Key("composer-attachments")).FillWidth().Wrap().Padding(10, 16, 0, 16).GapX(8).GapY(12).AlignItems(ui.Center).Children(func() {
		for _, item := range a.attachments {
			att := item
			wrap := ui.Box(c.Key("att-wrap-" + att.id)).Shrink(0).Transition(motion.TagPop())
			hovered := wrap.Hovered()
			wrap.Children(func() {
				if att.isImage {
					if bmp, imgLoading := a.mediaBitmapState(att.mediaPath); bmp != nil || imgLoading {
						imgIdx := imgIndexByID[att.id]
						tile := ui.ButtonBase(c.Key("att-tile-"+att.id)).Size(56, 56).Radius(p.rBtn).
							Border(1, p.line).Background(p.card).Clip().Cursor(ui.CursorPointer).Center().
							Label(m.ChatPreviewImageLabel(att.name)).Tooltip(att.name)
						if tile.Hovered() {
							tile.Border(1, p.lineFloat).Opacity(0.92)
						}
						tile.Children(func() {
							if bmp != nil {
								ui.Image(c, bmp).Fill().Fit(ui.Cover)
							} else {
								ui.Icon(c, iconImage).Size(16, 16).TextColor(p.inkFaint)
							}
						})
						tile.OnClick(func() { a.openImageLightbox(lbImages, imgIdx) })
					} else {
						a.buildFileAttachmentChip(c, att, p)
					}
				} else {
					a.buildFileAttachmentChip(c, att, p)
				}

				// 右上角悬浮移除按钮：平时透明，悬停该附件时淡入（对齐 .plume-attachment-control）。
				rmReveal := fadeRevealPose(hovered)
				rm := ui.ButtonBase(c.Key("att-rm-"+att.id)).Absolute().Top(-6).Right(-6).Size(18, 18).
					Radius(9).Background(p.float).Border(1, p.line).Center().Cursor(ui.CursorPointer).
					Label(m.ChatRemoveAttachmentLabel(att.name)).Tooltip(m.ChatRemoveAttachmentTooltip(att.name)).
					AnimatePose(rmReveal, hoverFadeAnimation(a.reduceMotion(c)))
				rmFg := p.inkMuted
				if rm.Hovered() {
					rm.Background(p.cardHover)
					rmFg = p.ink
				}
				rm.Children(func() {
					ui.Icon(c, iconClose).Size(10, 10).TextColor(rmFg)
				})
				rm.OnClick(func() {
					next := a.attachments[:0]
					for _, x := range a.attachments {
						if x.id != att.id {
							next = append(next, x)
						}
					}
					a.attachments = next
				})
			})
		}
	})
}

func (a *app) buildFileAttachmentChip(c *ui.Context, att pendingAttachment, p palette) {
	ic, icCol := fileKindSVGAndColor(filepath.Ext(att.name), p)
	ui.Row(c.Key("att-file-"+att.id)).Height(32).MaxWidth(240).Padding(0, 12, 0, 8).Gap(6).
		Radius(p.rBtn).Background(p.card).Border(1, p.line).AlignItems(ui.Center).Tooltip(att.name).Children(func() {
		ui.Icon(c, ic).Size(14, 14).TextColor(icCol).Shrink(0)
		ui.Text(c, att.name).FontSize(12).TextColor(p.ink).SingleLine().TruncateMiddle().Shrink(1).MinWidth(0)
	})
}

// buildContextRingTrigger 对齐旧 Plume ContextMeter.tsx：14px 圆环，hover 不铺灰底（仅提透明度防糊掉轨道），>=80% 切红。
func (a *app) buildContextRingTrigger(c *ui.Context, info contextUsageInfo, p palette) {
	m := locales.In(c.Locale())
	pct := int(math.Round(min(max(info.ratio, 0), 1) * 100))
	tip := m.ChatContextUsageTooltip(pct, formatTokens(info.usedTokens), formatTokens(info.windowTotal))
	btn := ui.ButtonBase(c.Key("ctx-meter-btn")).Size(28, 28).Radius(p.rBtn).Center().
		Cursor(ui.CursorPointer).Label(m.ChatContextUsageLabel()).Tooltip(tip).Transition(motion.HoverColors()).
		Bind(&a.contextBtnHandle)
	if a.contextMenuOpen || btn.Hovered() {
		btn.Opacity(1.0)
	} else {
		btn.Opacity(0.80)
	}

	ratio := float32(min(max(info.ratio, 0), 1))
	trackCol := p.line
	arcCol := p.accent
	if info.ratio >= 0.80 {
		arcCol = p.danger
	}
	btn.Draw(func(painter *ui.Painter, r ui.Rect) {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		radius := float32(5.25) // 14px 视框内对应 24px 视框的 r=9
		strokeW := float32(2.0)
		track := (&ui.Path{}).Circle(cx, cy, radius)
		painter.StrokePath(track, strokeW, trackCol)
		if ratio > 0 {
			arc := (&ui.Path{}).Circle(cx, cy, radius).Cap(ui.RoundCap).Trim(0, max(float32(0.03), ratio))
			painter.StrokePath(arc, strokeW, arcCol)
		}
	})
	btn.OnClick(func() {
		open := !a.contextMenuOpen
		a.closeTransientPopovers()
		a.contextMenuOpen = open
	})
}

// buildConnectMagpieButton 在还没有模型时占着模型按钮的位置，点开设置里的模型页。
func (a *app) buildConnectMagpieButton(c *ui.Context, p palette) {
	m := locales.In(c.Locale())
	button := ui.ButtonBase(c.Key("connect-magpie")).Height(28).Padding(0, 8).Radius(p.rBtn).Gap(5).
		AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(m.ChatConnectMagpie()).Transition(motion.HoverColors())
	if button.Hovered() {
		button.Background(p.cardHover)
	}
	button.Children(func() {
		ui.Icon(c, iconLayers).Size(13, 13).TextColor(p.inkMuted)
		ui.Text(c, m.ChatConnectMagpie()).FontSize(13).TextColor(p.inkMuted).SingleLine()
	})
	button.OnClick(func() {
		a.settingsSection = secModels
		a.settingsOpen = true
	})
}
