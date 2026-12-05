// scheduler.go 实现线程安全的定时任务运行时调度器：支持启动 5s 错过补跑一次、不叠跑守卫、手动执行与零泄漏退出。
package scheduled

import (
	"context"
	"strings"
	"sync"
	"time"
)

// Host 抽象调度器触发任务与查询会话活跃态所需的最小宿主契约，保持 L1 领域层零 UI 依赖。
type Host interface {
	IsSessionRunning(ctx context.Context, sessionID string) bool
	LaunchTask(ctx context.Context, task Task) (sessionID string, err error)
	OnStateChanged()
}

// TimerStopper 抽象定时触发器句柄，便于在单测中注入可控 AfterFunc 而无需真实等待。
type TimerStopper interface {
	Stop() bool
}

// Options 配置 Scheduler 的时钟、轮询间隔、启动补跑延迟及确定性测试注入钩子。
type Options struct {
	Clock               func() time.Time
	TickInterval        time.Duration
	StartupCatchupDelay time.Duration
	AfterFunc           func(d time.Duration, fn func()) TimerStopper
	TickCh              <-chan time.Time
	OnCheckDone         func(triggered int)
}

// Scheduler 负责定时检查到期任务、启动后补跑错过周期一次、防止同任务叠跑并响应会话结束与删除事件。
// 调度器自身绝不占用系统防休眠锁，仅在实际触发的会话轮次运行期间由宿主 AnyRunning() 决定防休眠状态。
type Scheduler struct {
	store               *Store
	host                Host
	clock               func() time.Time
	tickInterval        time.Duration
	startupCatchupDelay time.Duration
	afterFunc           func(d time.Duration, fn func()) TimerStopper
	tickCh              <-chan time.Time
	onCheckDone         func(triggered int)

	mu        sync.Mutex
	running   bool
	cancel    context.CancelFunc
	done      chan struct{}
	launching map[string]bool
}

// NewScheduler 构造绑定指定存储与宿主执行器的定时任务调度器。
func NewScheduler(store *Store, host Host, opts Options) *Scheduler {
	clock := opts.Clock
	if clock == nil {
		clock = time.Now
	}
	tickInterval := opts.TickInterval
	if tickInterval <= 0 {
		tickInterval = DefaultTickInterval
	}
	catchupDelay := opts.StartupCatchupDelay
	if catchupDelay == 0 {
		catchupDelay = DefaultStartupCatchupDelay
	}
	afterFn := opts.AfterFunc
	if afterFn == nil {
		afterFn = func(d time.Duration, fn func()) TimerStopper {
			return time.AfterFunc(d, fn)
		}
	}
	return &Scheduler{
		store:               store,
		host:                host,
		clock:               clock,
		tickInterval:        tickInterval,
		startupCatchupDelay: catchupDelay,
		afterFunc:           afterFn,
		tickCh:              opts.TickCh,
		onCheckDone:         opts.OnCheckDone,
		launching:           map[string]bool{},
	}
}

// Now 返回调度器当前时钟时刻。
func (s *Scheduler) Now() time.Time {
	if s == nil || s.clock == nil {
		return time.Now()
	}
	return s.clock()
}

// IsRunning 报告调度器后台循环当前是否处于活跃运行状态。
func (s *Scheduler) IsRunning() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

// Start 绑定传入上下文启动后台调度循环（重复调用幂等）。
// 启动经过 StartupCatchupDelay（默认 5 秒）后执行首次检查，对应用关闭期间错过的启用任务各补跑一次，
// 随后按 TickInterval 定期检查；ctx 取消或调用 Stop() 时立即退出并彻底回收协程与定时器。
func (s *Scheduler) Start(ctx context.Context) {
	if s == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	s.running = true
	s.cancel = cancel
	s.done = done
	s.mu.Unlock()

	catchupCh := make(chan struct{}, 1)
	var startupTimer TimerStopper
	catchupDone := false
	if s.startupCatchupDelay > 0 {
		startupTimer = s.afterFunc(s.startupCatchupDelay, func() {
			select {
			case catchupCh <- struct{}{}:
			default:
			}
		})
	} else {
		catchupDone = true
		catchupCh <- struct{}{}
	}

	var ticker *time.Ticker
	tickCh := s.tickCh
	if tickCh == nil {
		ticker = time.NewTicker(s.tickInterval)
		tickCh = ticker.C
	}

	go func() {
		defer func() {
			if startupTimer != nil {
				startupTimer.Stop()
			}
			if ticker != nil {
				ticker.Stop()
			}
			cancel()
			s.mu.Lock()
			if s.done == done {
				s.running = false
				s.cancel = nil
			}
			s.mu.Unlock()
			close(done)
		}()

		for {
			select {
			case <-runCtx.Done():
				return
			case <-catchupCh:
				catchupDone = true
				n := s.CheckDue(runCtx)
				if s.onCheckDone != nil {
					s.onCheckDone(n)
				}
			case <-tickCh:
				if !catchupDone {
					continue
				}
				n := s.CheckDue(runCtx)
				if s.onCheckDone != nil {
					s.onCheckDone(n)
				}
			}
		}
	}()
}

// Stop 取消调度器后台循环并阻塞等待其完全退出，确保无 goroutine 泄漏。
func (s *Scheduler) Stop() {
	s.StopContext(context.Background())
}

// StopContext 取消调度器后台循环并在给定 ctx 截止前等待其退出，避免关机或热停用阻塞 UI 主线程。
func (s *Scheduler) StopContext(ctx context.Context) {
	if s == nil {
		return
	}
	s.mu.Lock()
	cancel := s.cancel
	done := s.done
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if done == nil {
		return
	}
	if ctx == nil {
		<-done
		return
	}
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// Wait 阻塞等待最近一次启动的调度循环完全退出（常用于校验父 ctx 取消后的回收）。
func (s *Scheduler) Wait() {
	if s == nil {
		return
	}
	s.mu.Lock()
	done := s.done
	s.mu.Unlock()
	if done != nil {
		<-done
	}
}

// CheckDue 立即扫描所有已启用任务，对已到达或错过周期且上次会话已空闲的任务各触发一次。
// 返回本轮成功启动的任务数量（错过多个周期也仅补跑一次，避免爆发式连跑）。
func (s *Scheduler) CheckDue(ctx context.Context) int {
	if s == nil || s.store == nil || s.host == nil {
		return 0
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return 0
	}
	now := s.Now()
	tasks := s.store.List()
	triggered := 0
	for _, task := range tasks {
		if ctx.Err() != nil {
			break
		}
		if !WasMissedSince(task, now) {
			continue
		}
		if _, err := s.triggerTask(ctx, task.ID, now); err == nil {
			triggered++
		}
	}
	return triggered
}

// RunNow 立即手动触发指定 ID 的定时任务一次，同样严格遵守上次会话未闲不叠跑守卫。
func (s *Scheduler) RunNow(ctx context.Context, id string) (Task, error) {
	if s == nil || s.store == nil || s.host == nil {
		return Task{}, ErrHostUnavailable
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return s.triggerTask(ctx, id, s.Now())
}

// OnTurnFinished 在会话轮次结束时更新关联定时任务的最近状态、错误详情与未查看失败标记。
func (s *Scheduler) OnTurnFinished(sessionID string, failed bool, errMsg string) (Task, bool, error) {
	if s == nil || s.store == nil {
		return Task{}, false, nil
	}
	updated, matched, err := s.store.RecordTurnFinished(sessionID, failed, errMsg, s.Now())
	if matched && err == nil && s.host != nil {
		s.host.OnStateChanged()
	}
	return updated, matched, err
}

// OnSessionDeleted 在会话被删除时清理所有引用该会话的定时任务 LastSessionID。
func (s *Scheduler) OnSessionDeleted(sessionID string) (int, error) {
	if s == nil || s.store == nil {
		return 0, nil
	}
	n, err := s.store.ClearSessionRef(sessionID)
	if n > 0 && err == nil && s.host != nil {
		s.host.OnStateChanged()
	}
	return n, err
}

func (s *Scheduler) triggerTask(ctx context.Context, id string, now time.Time) (Task, error) {
	taskID := strings.TrimSpace(id)
	if taskID == "" {
		return Task{}, ErrTaskNotFound
	}
	if !s.beginLaunch(taskID) {
		return Task{}, ErrTaskAlreadyRunning
	}
	defer s.endLaunch(taskID)

	task, ok := s.store.Get(taskID)
	if !ok {
		return Task{}, ErrTaskNotFound
	}
	// 不叠跑守卫：上次触发的会话仍在运行则跳过本轮，绝不叠加开新会话。
	if task.LastSessionID != "" && s.host.IsSessionRunning(ctx, task.LastSessionID) {
		return Task{}, ErrTaskAlreadyRunning
	}

	sessionID, err := s.host.LaunchTask(ctx, task)
	if err != nil {
		// 若是宿主退出导致的上下文取消，不误记为业务失败提醒。
		if ctx.Err() != nil {
			return Task{}, err
		}
		updated, recErr := s.store.RecordLaunchError(task.ID, now, err.Error())
		if recErr == nil && s.host != nil {
			s.host.OnStateChanged()
		}
		return updated, err
	}

	// 若宿主已在启动 Turn 前原子预登记该会话，避免覆写快失败已结算的状态。
	if cur, exists := s.store.Get(task.ID); exists && cur.LastSessionID == sessionID {
		if s.host != nil {
			s.host.OnStateChanged()
		}
		return cur, nil
	}
	updated, recErr := s.store.RecordRunStarted(task.ID, sessionID, now)
	if recErr != nil {
		return Task{}, recErr
	}
	if s.host != nil {
		s.host.OnStateChanged()
	}
	return updated, nil
}

func (s *Scheduler) beginLaunch(taskID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.launching[taskID] {
		return false
	}
	s.launching[taskID] = true
	return true
}

func (s *Scheduler) endLaunch(taskID string) {
	s.mu.Lock()
	delete(s.launching, taskID)
	s.mu.Unlock()
}
