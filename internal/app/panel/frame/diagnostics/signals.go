// signals.go 集中管理后台任务面板的 MyGo 1.0 信号协调器、默认图标集合与运行时长格式化辅助，
// 使主面板与 Overlay 浮层按同一状态指针共享响应式信号，并随组件生命周期自动回收。
package diagnostics

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/interaction/diagnostics"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/ui/tokens/icons"
)

type tasksBridge struct {
	st             *statediag.JobsPanelState
	refs           int
	disposed       bool
	sessionID      string
	sessionGen     uint64
	fullLogGen     uint64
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

	// tailInFlight 与 lastLineInFlight 按 jobID 记录在途异步读盘请求，防止 1s ticker 堆叠重入。只在主线程读写。
	tailInFlight     map[string]bool
	lastLineInFlight map[string]bool
	tempLogPaths     []string

	// revActiveID 与 revStandby 确保 BuildTasksPanel 与 BuildTasksOverlays 共享同一份外部修订单次订阅，
	// 并在主订阅卸载时把订阅权平滑移交给仍在挂载的候补视图。
	revNextID             uint64
	revActiveID           uint64
	revStandby            []uint64
	revPromoted           *ui.Signal[uint64]
	revWatchRegistrations int
	revSyncCount          int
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
			st:               st,
			sessionID:        st.SessionID,
			rev:              ui.NewSignal[uint64](0),
			filter:           ui.NewSignal(int(st.Filter)),
			endedOpen:        ui.NewSignal(st.EndedOpen),
			fullLogOpen:      ui.NewSignal(st.FullLogDrawerOpen),
			forceKillOpen:    ui.NewSignal(st.ConfirmForceKill != nil),
			busyJobID:        ui.NewSignal(st.BusyJobID),
			selectedJobID:    ui.NewSignal(st.SelectedJobID),
			highlightJobID:   ui.NewSignal(st.HighlightJobID),
			tick:             ui.NewSignal(initNow),
			seenRunning:      map[string]bool{},
			finishSeen:       map[string]time.Time{},
			tailInFlight:     map[string]bool{},
			lastLineInFlight: map[string]bool{},
			revPromoted:      ui.NewSignal[uint64](0),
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
			b.disposed = true
			b.cleanupTempLogFiles()
			tasksBridges.CompareAndDelete(st, b)
		}
	})
	return b, created
}

// syncSession 在会话切换时递增 sessionGen、裁剪在途标记与停留缓存，并回收旧会话遗留的临时日志文件。
func (b *tasksBridge) syncSession(sid string) {
	if b == nil || b.sessionID == sid {
		return
	}
	b.sessionID = sid
	b.sessionGen++
	b.fullLogGen++
	clear(b.seenRunning)
	clear(b.finishSeen)
	clear(b.tailInFlight)
	clear(b.lastLineInFlight)
	b.cleanupTempLogFiles()
}

// pruneGone 按全量未筛选的任务与子智能体列表裁剪已消失条目的输出缓存与运行态追踪，防止长会话无界增长。
func (b *tasksBridge) pruneGone(st *statediag.JobsPanelState, allJobs []bgjobs.JobSnapshot, allSubs []statediag.SubagentItem) {
	if b == nil {
		return
	}
	liveJobs := make(map[string]struct{}, len(allJobs))
	for _, j := range allJobs {
		if j.ID != "" {
			liveJobs[j.ID] = struct{}{}
		}
	}
	liveSubs := make(map[string]struct{}, len(allSubs))
	for _, sub := range allSubs {
		if sub.ID != "" {
			liveSubs[sub.ID] = struct{}{}
		}
	}
	if st != nil {
		for id := range st.Outputs {
			if _, ok := liveJobs[id]; !ok && id != st.FullLogJobID {
				delete(st.Outputs, id)
			}
		}
		for id := range st.ExpandedJobs {
			if _, ok := liveJobs[id]; !ok {
				delete(st.ExpandedJobs, id)
			}
		}
	}
	pruneKeyMap := func(m map[string]bool) {
		for k := range m {
			if id, ok := strings.CutPrefix(k, "job:"); ok {
				if _, alive := liveJobs[id]; !alive {
					delete(m, k)
				}
			} else if id, ok := strings.CutPrefix(k, "sub:"); ok {
				if _, alive := liveSubs[id]; !alive {
					delete(m, k)
				}
			}
		}
	}
	pruneKeyMap(b.seenRunning)
	for k := range b.finishSeen {
		if id, ok := strings.CutPrefix(k, "job:"); ok {
			if _, alive := liveJobs[id]; !alive {
				delete(b.finishSeen, k)
			}
		} else if id, ok := strings.CutPrefix(k, "sub:"); ok {
			if _, alive := liveSubs[id]; !alive {
				delete(b.finishSeen, k)
			}
		}
	}
}

func (b *tasksBridge) trackTempLog(path string) {
	if b == nil || path == "" || slices.Contains(b.tempLogPaths, path) {
		return
	}
	b.tempLogPaths = append(b.tempLogPaths, path)
}

func (b *tasksBridge) cleanupTempLogFiles() {
	if b == nil || len(b.tempLogPaths) == 0 {
		return
	}
	for _, p := range b.tempLogPaths {
		if p != "" {
			_ = os.Remove(p) // 清理已关闭抽屉或退出时的临时日志副本，文件已被删除时忽略
		}
	}
	b.tempLogPaths = nil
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

// watchExternalRevision 确保同一 tasksBridge 在面板主体与模态浮层同时挂载时仅注册单次外部修订订阅。
func (b *tasksBridge) watchExternalRevision(rev ui.Reader[uint64]) {
	if b == nil || rev == nil {
		return
	}
	c := ui.Current()
	b.revNextID++
	myID := b.revNextID
	register := func() {
		b.revWatchRegistrations++
		first := true
		ui.Watch(rev.Get, func(_, _ uint64) {
			if first {
				first = false
				return
			}
			b.revSyncCount++
			b.syncFromState()
		})
	}
	ui.OnCleanup(func() {
		b.revStandby = slices.DeleteFunc(b.revStandby, func(id uint64) bool { return id == myID })
		if b.revActiveID != myID {
			return
		}
		if len(b.revStandby) > 0 {
			nextID := b.revStandby[0]
			b.revStandby = b.revStandby[1:]
			b.revActiveID = nextID
			if c != nil {
				c.Post(func() {
					if !b.disposed && b.refs > 0 && b.revActiveID == nextID {
						b.revPromoted.Set(nextID)
					}
				})
			}
			return
		}
		b.revActiveID = 0
	})
	if b.revActiveID == 0 {
		b.revActiveID = myID
		register()
		return
	}
	b.revStandby = append(b.revStandby, myID)
	ui.Show(func() bool { return b.revPromoted.Get() == myID }, register)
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
