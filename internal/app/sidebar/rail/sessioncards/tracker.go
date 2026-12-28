// tracker.go 记录当前回合起点及审批、完成与归档状态，仅在状态切换时通知侧栏。
package sessioncards

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
)

// Status 区分原生运行指示器、审批卡片及完成卡片，零值表示没有装饰。
type Status uint8

const (
	// Running 保持宿主的运行指示器。
	Running Status = iota + 1
	// WaitingApproval 使用进入审批时的定格耗时。
	WaitingApproval
	// Done 标记尚未查看的成功回合。
	Done
	// DoneViewed 保留已查看的完成绿框，提示不再标记为未读。
	DoneViewed
)

// Decoration 是会话行的可比较快照，运行中的行只使用原生指示器。
type Decoration struct {
	Status   Status
	PillText string
}

type turn struct {
	start    time.Time
	status   Status
	elapsed  time.Duration
	archived bool
}

// Tracker 的零值可用。宿主须在 UI 主线程串行投递事件和读取装饰，首次使用后不可复制。
type Tracker struct {
	turns map[string]turn
	rev   ui.Signal[uint64]
}

func (t *Tracker) changed() {
	t.rev.Set(t.rev.Peek() + 1)
}

// OnTurnStarted 用新回合替换旧卡片，重复投递同一起点不能解除审批冻结。
func (t *Tracker) OnTurnStarted(sessionID string, start time.Time) {
	if sessionID == "" {
		return
	}
	if start.IsZero() {
		start = time.Now()
	}
	if t.turns[sessionID].start.Equal(start) {
		return
	}
	if t.turns == nil {
		t.turns = make(map[string]turn)
	}
	t.turns[sessionID] = turn{start: start, status: Running}
	t.changed()
}

// OnApprovalChanged 只在进入审批时定格读数；未登记起点时以 at 补建审批记录，再次审批和完成时仍按本轮起点计算总耗时。
func (t *Tracker) OnApprovalChanged(sessionID string, waiting bool, at time.Time) {
	if sessionID == "" {
		return
	}
	cur := t.turns[sessionID]
	switch {
	case waiting && cur.status == 0:
		if at.IsZero() {
			at = time.Now()
		}
		if t.turns == nil {
			t.turns = make(map[string]turn)
		}
		cur = turn{start: at, status: WaitingApproval}
	case waiting && cur.status == Running:
		cur.status = WaitingApproval
		cur.elapsed = elapsedSince(cur.start, at)
	case !waiting && cur.status == WaitingApproval:
		cur.status = Running
		cur.elapsed = 0
	default:
		return
	}
	t.turns[sessionID] = cur
	t.changed()
}

// OnTurnFinished 仅为成功结束的回合保留完成提示。已在查看的会话由宿主同步调用 OnViewed。
func (t *Tracker) OnTurnFinished(sessionID string, completed bool, at time.Time) {
	cur := t.turns[sessionID]
	if cur.status != Running && cur.status != WaitingApproval {
		return
	}
	if !completed {
		t.OnRemoved(sessionID)
		return
	}
	cur.status = Done
	cur.elapsed = elapsedSince(cur.start, at)
	t.turns[sessionID] = cur
	t.changed()
}

// OnViewed 将未查看的完成态转为已查看态，保留记录以支持设置项实时双向切换绿框显隐。
func (t *Tracker) OnViewed(sessionID string) {
	cur := t.turns[sessionID]
	if cur.status != Done {
		return
	}
	cur.status = DoneViewed
	t.turns[sessionID] = cur
	t.changed()
}

// OnArchived 标记归档隐藏或解除归档恢复，保留原回合计时与状态以便取消归档时无缝恢复卡片。
func (t *Tracker) OnArchived(sessionID string, archived bool) {
	cur, ok := t.turns[sessionID]
	if !ok || cur.archived == archived {
		return
	}
	cur.archived = archived
	t.turns[sessionID] = cur
	t.changed()
}

// OnRemoved 清理永久删除或非成功结束的会话，迟到的结束事件不会重建它。
func (t *Tracker) OnRemoved(sessionID string) {
	if _, ok := t.turns[sessionID]; ok {
		delete(t.turns, sessionID)
		t.changed()
	}
}

// OnDisabled 在热停用时释放全部回合状态，保留已挂载行的订阅。
func (t *Tracker) OnDisabled() {
	hadCards := len(t.turns) > 0
	t.turns = nil
	if hadCards {
		t.changed()
	}
}

// DecorationFor 订阅状态修订号，侧栏按快照值判等，时间滴答不参与装饰更新。
func (t *Tracker) DecorationFor(sessionID string, showTimer, clearDoneOnView bool) Decoration {
	_ = t.rev.Get()
	cur := t.turns[sessionID]
	if cur.archived || (cur.status == DoneViewed && clearDoneOnView) {
		return Decoration{}
	}
	dec := Decoration{Status: cur.status}
	if showTimer && cur.status != 0 && cur.status != Running {
		dec.PillText = formatElapsed(cur.elapsed)
	}
	return dec
}

func elapsedSince(start, at time.Time) time.Duration {
	if at.IsZero() {
		at = time.Now()
	}
	return max(0, at.Sub(start))
}

func formatElapsed(d time.Duration) string {
	seconds := int(d / time.Second)
	if seconds >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", seconds/3600, seconds/60%60, seconds%60)
	}
	return fmt.Sprintf("%02d:%02d", seconds/60, seconds%60)
}
