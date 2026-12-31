// viewport.go 定义单视口消息流状态 TranscriptViewport 与活跃回合最小高锚定 TranscriptTurnAnchor。
package transcript

import (
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
)

const (
	// TranscriptHoldDuration 在读者点开/收起内容后暂缓贴底跟随的窗口时长。
	TranscriptHoldDuration = 900 * time.Millisecond
	// TranscriptHoldAnimDuration 覆盖折叠展开 240ms 微动效与首尾布局补帧的锚定护航时长。
	TranscriptHoldAnimDuration = 320 * time.Millisecond
)

// TranscriptViewport 封装单视口列表滚动、回合锚定、问题导航与划词引用态，供主窗与独立窗隔离滚动。
type TranscriptViewport struct {
	ListEl              *ui.ListElement[TranscriptItem, string]
	ScrollState         *ui.ScrollState
	Returning           bool
	ReturnEndAt         time.Time
	ReturnGoal          float32
	HoldUntil           time.Time
	SlackHoldUntil      time.Time
	Slack               float32
	TurnAnchor          TranscriptTurnAnchor
	OnHold              func()
	ContentBelowView    float32
	ContentBottomY      float32 // 最后一条真实内容底边的窗口纵坐标，0 表示还没测到
	ReplySpill          ReplySpill
	UnreadWhileAway     int
	unreadSig           *ui.Signal[int]
	inlineBlocks        []*inlineBlock
	visibleHeight       float32
	visibleHeightSig    *ui.Signal[float32]
	QnavHovered         int
	QnavCenter          int
	QnavEngaged         bool
	QnavDismissed       bool
	QnavKeyboard        bool
	QnavLastCount       int
	SelQuote            SelectionQuoteState
	Window              kit.TranscriptWindow
	WindowTotalTurns    int
	WindowLeftBottom    bool
	PendingJumpMsgID    int
	JumpFlashMsgID      int
	JumpFlashGen        uint64
	OnJumpFlash         func(msgID int, gen uint64)
	PendingAnchorKey    string
	PendingScrollToEnd  bool
	LastFadeViewH       float32
	WindowCacheValid    bool
	WindowCacheSig      uint64
	WindowCacheCount    int
	WindowCacheStart    int
	WindowCacheEnd      int
	WindowCacheTotal    int
	WindowCacheItems    []TranscriptItem
	WindowCacheStripped []TranscriptItem
	WindowCacheGroups   map[string]TranscriptToolGroupMeta
	WindowCacheTail     TranscriptTailMeta
}

// TranscriptTurnAnchor 保存发送人类消息后当前回合的最小高锚定态（仅在主线程读写）。
// 通过把最新回合包成单一 MinHeight=targetSpace 列表行，使流式未满屏期间高度恒定零抖动、
// 超出目标净高后直接由列表原生 FollowEnd 平滑跟底，无需额外留白行或每帧反推补丁。
type TranscriptTurnAnchor struct {
	// MsgID 为当前锚定的用户消息 ID（<=0 表示未激活）。
	MsgID int
	// MinHeight 为当前锚定回合容器的最小高度（DIP），未冻结时等于目标净高，用户上滚冻结后随滚离裁切归零。
	MinHeight float32
	// PendingScroll 标记发送瞬间待消费的一次推顶定位/滑行请求。
	PendingScroll bool
	// FromHistoryWindow 标记发送时视口位于历史分窗，需直接切回最新并定位而非跨窗长滑。
	FromHistoryWindow bool
	// Gliding 标记发送后的视口平滑上推滑行正在进行中。
	Gliding bool
	// GlideEndAt 为本次平滑上推滑行的预计截止时间。
	GlideEndAt time.Time
	// Frozen 标记用户手动上滚接管后冻结锚定，仅随上滚裁掉视口外多余高度。
	Frozen bool
}

// ClearTurnAnchor 清空当前视口的回合最小高锚定态。
func (vp *TranscriptViewport) ClearTurnAnchor() {
	if vp == nil {
		return
	}
	vp.TurnAnchor = TranscriptTurnAnchor{}
}

// IsAtBottom 报告视口当前是否停在最末窗口的真实底端（含尚未撑满一屏的短会话且无残余 Slack），
// 供底部交付卡区分「贴底向上张开」与「离底原地展开」。
// 因为 ui.List.AtEnd 读取的是延迟至下一帧 beforeLayout 刷新的信号，所以优先以 ScrollState 实时几何位置为第一事实源。
func (vp *TranscriptViewport) IsAtBottom() bool {
	if vp == nil || vp.ListEl == nil || !vp.ListEl.Valid() {
		return false
	}
	if vp.Returning || vp.Window.HasLater(vp.WindowTotalTurns) || vp.Slack > 0.5 {
		return false
	}
	if vp.ScrollState != nil {
		curY := ui.Untrack(vp.ScrollState.Y)
		curMax := ui.Untrack(vp.ScrollState.MaxY)
		return curMax <= 0.5 || curMax-curY <= 2
	}
	return ui.Untrack(vp.ListEl.AtEnd)
}

// ToggleBottomCardViewport 协调最末端交付卡展开/收起时的视口锚定策略：
// 滚动条已在底端时清掉旧 Hold 交由原生 FollowEnd 保持底缘钉底（向上张开并在收起时对称回落），无需手动再滚；
// 滚动条已离开底端时回退至 HoldTranscript 原地锚定，保持当前阅读位置不变。
func (vp *TranscriptViewport) ToggleBottomCardViewport(now time.Time, shrinking float32) {
	if vp == nil {
		return
	}
	if !vp.IsAtBottom() {
		vp.HoldTranscript(now, shrinking)
		return
	}
	vp.HoldUntil = time.Time{}
	vp.SlackHoldUntil = time.Time{}
	vp.Slack = 0
	if vp.ListEl != nil && vp.ListEl.Valid() {
		vp.ListEl.ScrollToEnd()
	}
}

// AnchorSentMessage 在发送人类消息或运行中插话后激活本回合最小高锚定：
// 若当前位于历史分窗则切回最新窗口，清空瞬态跳转与旧 Slack，等待转录快照触发平滑上推与气泡落位弹出。
func (vp *TranscriptViewport) AnchorSentMessage(msgID int) {
	if vp == nil {
		return
	}
	if msgID <= 0 {
		vp.ResetToLatest()
		return
	}
	wasHistoryWindow := vp.Window.End > 0
	if wasHistoryWindow {
		vp.Window.End = 0
		vp.Window.Size = 0
	}
	vp.PendingJumpMsgID = 0
	vp.PendingAnchorKey = ""
	vp.PendingScrollToEnd = false
	vp.JumpFlashMsgID = 0
	vp.Returning = false
	vp.Slack = 0
	vp.ContentBelowView = 0
	vp.SetUnreadWhileAway(0)
	vp.HoldUntil = time.Time{}
	vp.SlackHoldUntil = time.Time{}
	vp.TurnAnchor = TranscriptTurnAnchor{
		MsgID:             msgID,
		PendingScroll:     true,
		FromHistoryWindow: wasHistoryWindow,
	}
}

// TriggerJumpFlash 登记一次历史跳转焦点闪光事件，通知对话流视口在目标气泡上播放外光环收光。
func (vp *TranscriptViewport) TriggerJumpFlash(msgID int) {
	if vp == nil || msgID <= 0 {
		return
	}
	vp.JumpFlashMsgID = msgID
	vp.JumpFlashGen++
	if vp.OnJumpFlash != nil {
		vp.OnJumpFlash(msgID, vp.JumpFlashGen)
	}
}

// RecordUnreadIfAway 在视口未钉在末尾窗口或滚离底部超过 8px 时累加未读计数，供「回到底部」提示点展示。
func (vp *TranscriptViewport) RecordUnreadIfAway() {
	if vp == nil {
		return
	}
	if vp.TurnAnchor.PendingScroll || vp.TurnAnchor.Gliding {
		return
	}
	atEnd := vp.ListEl != nil && vp.ListEl.AtEnd()
	if vp.Window.HasLater(vp.WindowTotalTurns) || (!atEnd && vp.ContentBelowView > 8) {
		vp.SetUnreadWhileAway(vp.UnreadWhileAway + 1)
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
	vp.PendingJumpMsgID = 0
	vp.PendingAnchorKey = ""
	vp.PendingScrollToEnd = true
	vp.JumpFlashMsgID = 0
	vp.Returning = false
	vp.Slack = 0
	vp.ContentBelowView = 0
	vp.SetUnreadWhileAway(0)
	vp.HoldUntil = time.Time{}
	vp.SlackHoldUntil = time.Time{}
	vp.ClearTurnAnchor()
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
	if shrinking > 0 && kit.ScrollY(vp.ScrollState) > 0.5 {
		curY := kit.ScrollY(vp.ScrollState)
		curMax := kit.ScrollMaxY(vp.ScrollState)
		realDist := max(float32(0), curMax-curY-vp.Slack)
		if need := shrinking - realDist; need > 0.5 {
			vp.Slack += need
			if viewH := vp.SelQuote.ListRect.H; viewH > 0 && vp.Slack > viewH {
				vp.Slack = viewH
			}
			vp.SlackHoldUntil = now.Add(TranscriptHoldAnimDuration)
		}
	}
	if vp.OnHold != nil {
		vp.OnHold()
	}
}

// WatchUnreadWhileAway 响应式订阅本视口离底期间累计的新消息条数。
func (vp *TranscriptViewport) WatchUnreadWhileAway() int {
	if vp == nil {
		return 0
	}
	return kit.WatchLazySignal(&vp.unreadSig, vp.UnreadWhileAway)
}

// SetUnreadWhileAway 在主线程更新本视口离底未读计数并同步原生信号。
func (vp *TranscriptViewport) SetUnreadWhileAway(n int) {
	if vp != nil {
		kit.SetLazySignal(&vp.UnreadWhileAway, &vp.unreadSig, n)
	}
}

// AtEndLive 报告本视口是否已挂载对话流列表并停留在末尾（含尚未撑满一屏的短对话流）。
// 本方法使用 ui.Untrack 读取列表与滚动信号，可在主线程非响应式回调（如 Dispatch）中安全调用。
func (vp *TranscriptViewport) AtEndLive() bool {
	if vp == nil || vp.ListEl == nil {
		return false
	}
	// 因为本方法可能在非响应式主线程回调（如 Dispatch）中调用，所以必须用 ui.Untrack 读取列表与滚动信号。
	if ui.Untrack(vp.ListEl.AtEnd) {
		return true
	}
	return vp.ScrollState == nil || ui.Untrack(vp.ScrollState.MaxY) <= 1
}

// ReplySpill 记录正在输出的回复有多少像素还画在自己的行外：行高平滑追赶时，后面的行按它下移，不会压住正文。
type ReplySpill struct {
	msgID int
	px    *ui.Signal[float32]
}

// SetReplySpill 更新某条回复露在行外的高度；别的回复仍占用时，清零请求不生效。
func (vp *TranscriptViewport) SetReplySpill(msgID int, px float32) {
	if vp == nil {
		return
	}
	r := &vp.ReplySpill
	if r.px == nil {
		r.px = ui.NewSignal(float32(0))
	}
	if px <= 0 && r.msgID != msgID {
		return
	}
	r.msgID = msgID
	r.px.Set(px)
}

// Watch 响应式返回占用的回复与露出高度。
func (r *ReplySpill) Watch() (msgID int, px float32) {
	if r.px == nil {
		r.px = ui.NewSignal(float32(0))
	}
	return r.msgID, r.px.Get()
}
