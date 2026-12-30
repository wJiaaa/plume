// signals.go 集中管理后台任务面板的 MyGo 1.0 信号协调器、默认图标集合与运行时长格式化辅助，
// 使主面板与 Overlay 浮层按同一状态指针共享响应式信号，并随组件生命周期自动回收。
package diagnostics

import (
	"fmt"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/interaction/diagnostics"
	"plume/internal/ui/tokens/icons"
)

type tasksBridge struct {
	st             *statediag.JobsPanelState
	refs           int
	rev            *ui.Signal[uint64]
	filter         *ui.Signal[int]
	endedOpen      *ui.Signal[bool]
	fullLogOpen    *ui.Signal[bool]
	forceKillOpen  *ui.Signal[bool]
	busyJobID      *ui.Signal[string]
	selectedJobID  *ui.Signal[string]
	highlightJobID *ui.Signal[string]
	tick           *ui.Signal[time.Time]

	// seenRunning 记下面板开着时看到在跑的任务和子智能体（键带 "job:"/"sub:" 前缀）；finishSeen 是看着它们结束的时刻，
	// 结束后在「运行中」停 justFinishedHold 再挪去「已结束」。只在主线程读写。
	seenRunning map[string]bool
	finishSeen  map[string]time.Time
}

var tasksBridges sync.Map // map[*statediag.JobsPanelState]*tasksBridge（主线程按状态指针共享信号，零互斥锁）

func acquireTasksBridge(st *statediag.JobsPanelState, initNow time.Time) (*tasksBridge, bool) {
	var b *tasksBridge
	created := false
	if raw, ok := tasksBridges.Load(st); ok {
		b = raw.(*tasksBridge)
	} else {
		st.EnsureInit()
		cand := &tasksBridge{
			st:             st,
			rev:            ui.NewSignal[uint64](0),
			filter:         ui.NewSignal(int(st.Filter)),
			endedOpen:      ui.NewSignal(st.EndedOpen),
			fullLogOpen:    ui.NewSignal(st.FullLogDrawerOpen),
			forceKillOpen:  ui.NewSignal(st.ConfirmForceKill != nil),
			busyJobID:      ui.NewSignal(st.BusyJobID),
			selectedJobID:  ui.NewSignal(st.SelectedJobID),
			highlightJobID: ui.NewSignal(st.HighlightJobID),
			tick:           ui.NewSignal(initNow),
			seenRunning:    map[string]bool{},
			finishSeen:     map[string]time.Time{},
		}
		if actual, loaded := tasksBridges.LoadOrStore(st, cand); loaded {
			b = actual.(*tasksBridge)
		} else {
			b = cand
			created = true
		}
	}
	b.refs++

	ui.OnCleanup(func() {
		b.refs--
		if b.refs <= 0 {
			tasksBridges.CompareAndDelete(st, b)
		}
	})
	return b, created
}

func (b *tasksBridge) bump() {
	if b == nil {
		return
	}
	b.rev.Update(func(v uint64) uint64 { return v + 1 })
}

func (b *tasksBridge) syncFromState() {
	if b == nil || b.st == nil {
		return
	}
	st := b.st
	st.EnsureInit()
	b.filter.Set(int(st.Filter))
	b.endedOpen.Set(st.EndedOpen)
	b.fullLogOpen.Set(st.FullLogDrawerOpen)
	b.forceKillOpen.Set(st.ConfirmForceKill != nil)
	b.busyJobID.Set(st.BusyJobID)
	b.selectedJobID.Set(st.SelectedJobID)
	b.highlightJobID.Set(st.HighlightJobID)
	b.bump()
}

// SyncTasksState 在外部宿主或异步回调直接更新 JobsPanelState 后，
// 将普通状态字段同步推送至已挂载的后台任务面板与浮层 1.0 信号。
func SyncTasksState(st *statediag.JobsPanelState) {
	if st == nil {
		return
	}
	if raw, ok := tasksBridges.Load(st); ok {
		raw.(*tasksBridge).syncFromState()
	}
}

// watchRev 构造先订阅修订信号再读取派生值的响应式闭包，消除面板各视图重复的修订订阅样板。
func watchRev[T any](sig ui.Reader[uint64], read func() T) func() T {
	return func() T {
		_ = sig.Get()
		return read()
	}
}

func watchExternalRevision(rev ui.Reader[uint64], syncFn func()) {
	if rev == nil || syncFn == nil {
		return
	}
	first := true
	ui.Watch(rev.Get, func(_, _ uint64) {
		if first {
			first = false
			return
		}
		syncFn()
	})
}

// Icons 允许总装层注入扩展图标；未注入字段自动回退 internal/ui/tokens/icons 现有图标。
type Icons struct {
	Tasks       *ui.SVG
	Filter      *ui.SVG
	Refresh     *ui.SVG
	Stop        *ui.SVG
	ForceKill   *ui.SVG
	OpenBuiltin *ui.SVG
	OpenSystem  *ui.SVG
	Copy        *ui.SVG
	Terminal    *ui.SVG
	Alert       *ui.SVG
	Chevron     *ui.SVG
}

// Resolve 返回补齐默认图标后的 Icons 副本。
func (ic Icons) Resolve() Icons {
	pick := func(cur, fallback *ui.SVG) *ui.SVG {
		if cur != nil {
			return cur
		}
		return fallback
	}
	return Icons{
		Tasks:       pick(ic.Tasks, icons.ListTodo),
		Filter:      pick(ic.Filter, icons.ListFilter),
		Refresh:     pick(ic.Refresh, icons.RefreshCw),
		Stop:        pick(ic.Stop, icons.Stop),
		ForceKill:   pick(ic.ForceKill, icons.Close),
		OpenBuiltin: pick(ic.OpenBuiltin, icons.Globe),
		OpenSystem:  pick(ic.OpenSystem, icons.ExternalLink),
		Copy:        pick(ic.Copy, icons.Copy),
		Terminal:    pick(ic.Terminal, icons.SquareTerminal),
		Alert:       pick(ic.Alert, icons.CircleAlert),
		Chevron:     pick(ic.Chevron, icons.Chevron),
	}
}

// FormatElapsedSec 按整秒格式化运行时长（0s / 1m05s / 1h02m）。
func FormatElapsedSec(from, now time.Time) string {
	if from.IsZero() {
		return "0s"
	}
	sec := int(now.Sub(from) / time.Second)
	if sec < 0 {
		sec = 0
	}
	if sec < 60 {
		return fmt.Sprintf("%ds", sec)
	}
	if sec < 3600 {
		return fmt.Sprintf("%dm%02ds", sec/60, sec%60)
	}
	return fmt.Sprintf("%dh%02dm", sec/3600, (sec/60)%60)
}
