// panel_terminal_exec.go 实现纯 Go 的 bgjobs.TerminalExecutor 接口：权威方言环境变量注入、空闲标签预占复用、
// 后台带 tag 打开、OSC 133 优先 + 增量视口行扫退出码哨兵与零死锁 UI 调度。
package terminal

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent/runtime/bgjobs"
)

const defaultExitPollInterval = 80 * time.Millisecond

// ErrTabNotFound 表示指定的托管终端标签不存在或不属于目标会话。
var ErrTabNotFound = errors.New("managed terminal tab not found")

var _ bgjobs.TerminalExecutor = (*Executor)(nil)

// ptyTerm 抽象 mygo/plugins/terminal.Terminal 所需最小方法集，方便无头纯 Go 单测注入内存替身。
type ptyTerm interface {
	Paste(text string)
	Send(data []byte)
	Viewport() terminal.Viewport
	RowText(y int) string
	CursorRow() (int, bool)
	Text() string
	Title() string
	ShellStatus() terminal.ShellStatus
	Close() error
	Done() <-chan struct{}
}

// ExecutorOptions 允许测试自定义哨兵轮询周期、Shell 方言探测与终端实例构造器。
type ExecutorOptions struct {
	Host          *Host
	PollInterval  time.Duration
	DetectDialect func() bgjobs.TerminalShellDialect
	CreateTerm    func(dir string, extraEnv map[string]string) (ptyTerm, error)
}

// Executor 维护托管终端标签元数据并实现 bgjobs.TerminalExecutor（全方法并发安全，零 cgo）。
type Executor struct {
	boundUI       bool
	rt            *state.Runtime
	panelSignals  *statewf.PanelReactiveSignals
	currentID     func() string
	readPrefShell func() string
	notifyPopout  func()
	startTermTab  func(st *TabState, extraEnv map[string]string, onExit func(code int))
	host          *Host
	pollInterval  time.Duration
	detectDialect func() bgjobs.TerminalShellDialect
	createTerm    func(dir string, extraEnv map[string]string) (ptyTerm, error)

	mu        sync.Mutex
	seq       atomic.Uint64
	tabs      map[string]*managedTermTab
	byPanelID map[int]*managedTermTab
	onTabExit func(sessionID, tabID string, exitCode int)
}

type managedTermTab struct {
	tabID            string
	panelTabID       int
	sessionID        string
	tag              string
	cwd              string
	title            string
	dialect          bgjobs.TerminalShellDialect
	term             ptyTerm
	nativeExitHooked bool
	reserved         bool
	busyWaiting      bool
	watchIdleExit    bool
	sawRunning       bool
	closed           bool
	exitGen          uint64
	exitFiredGen     uint64
	onExit           func(tabID string, exitCode int)
	watchingDone     bool
	stopWatch        chan struct{}
	statusCh         chan terminal.ShellStatus
}

// NewExecutor 创建绑定到 state.App 的默认终端执行器。
func NewExecutor(a *state.App, h *Host) *Executor {
	return NewExecutorWithOptions(a, ExecutorOptions{Host: h})
}

// NewExecutorWithOptions 创建带可注入选项的终端执行器（常用于测试与自定义方言探测）。
func NewExecutorWithOptions(a *state.App, opts ExecutorOptions) *Executor {
	poll := opts.PollInterval
	if poll <= 0 {
		poll = defaultExitPollInterval
	}
	host := opts.Host.orEmpty()
	ex := &Executor{
		host:          host,
		pollInterval:  poll,
		detectDialect: opts.DetectDialect,
		createTerm:    opts.CreateTerm,
		tabs:          map[string]*managedTermTab{},
		byPanelID:     map[int]*managedTermTab{},
	}
	if a != nil {
		ex.boundUI = true
		ex.rt = a.RT
		ex.panelSignals = a.PanelSignals()
		ex.currentID = func() string { return a.PanelSessionID() }
		ex.readPrefShell = func() string { return ui.Untrack(a.Prefs.TerminalShell) }
		ex.notifyPopout = func() { a.NotifyPopoutWindows() }
		ex.startTermTab = func(st *TabState, extraEnv map[string]string, onExit func(code int)) {
			newView(a, host).startTerminalWithEnvAndExit(st, extraEnv, onExit)
		}
	}
	// 当宿主通过 Leaf.Dispose 关闭终端标签或终端读协程收到 OSC 133 状态时，自动同步至执行器。
	host.registerDisposeHook(ex.cleanupManagedByPanelID)
	host.setShellStatusHook(ex.onPanelShellStatus)
	return ex
}

// SetOnTabExit 注册托管终端退出、停止或交互命令完成时的全局回调（始终经安全路径回到 UI 线程，用于清理 RunningScripts）。
func (e *Executor) SetOnTabExit(fn func(sessionID, tabID string, exitCode int)) {
	if e == nil {
		return
	}
	e.mu.Lock()
	e.onTabExit = fn
	e.mu.Unlock()
}

// Run 向指定会话的空闲或新建终端派发命令（后台线程安全，内部 runOnUI 支持 ctx/LifeCtx 取消防护）。
func (e *Executor) Run(ctx context.Context, opts bgjobs.TerminalRunOptions) (bgjobs.TerminalRunResult, error) {
	return e.runInternal(ctx, opts, false, nil)
}

// Reveal 将指定托管终端标签切至前台显示（采用非阻塞投递，即使在 UI 主线程误调也绝不死锁）。
func (e *Executor) Reveal(sessionID, tabID string) {
	e.revealInternal(sessionID, tabID, false)
}

// CloseByTag 无确认强制关闭指定会话下带有 tag 标记的全部托管终端标签。
// 底层 PTY 与元数据立即同步清理，UI 标签摘除采用非阻塞投递，确保在 UI 主线程（如归档/删除会话）调用绝不死锁。
func (e *Executor) CloseByTag(sessionID, tag string) {
	e.closeByTagInternal(sessionID, tag, false)
}

func (e *Executor) resolveDefaultDialect(ctx context.Context, onUI bool) (bgjobs.TerminalShellDialect, error) {
	if e.detectDialect != nil {
		return e.detectDialect(), nil
	}
	prefShell := ""
	if e.boundUI && e.readPrefShell != nil {
		if err := e.execUI(ctx, onUI, func() {
			prefShell = e.readPrefShell()
		}); err != nil {
			return "", err
		}
	}
	return resolveTerminalShell(prefShell, runtime.GOOS, nil).Dialect, nil
}

func (e *Executor) runInternal(ctx context.Context, opts bgjobs.TerminalRunOptions, onUI bool, onExit func(tabID string, exitCode int)) (bgjobs.TerminalRunResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return bgjobs.TerminalRunResult{}, err
	}
	if err := e.lifeErr(); err != nil {
		return bgjobs.TerminalRunResult{}, err
	}

	var (
		target  *managedTermTab
		reused  bool
		dialect bgjobs.TerminalShellDialect
		err     error
	)
	if opts.ReuseIdle && strings.TrimSpace(opts.Tag) == "" {
		target, dialect, err = e.findIdleTab(ctx, opts.SessionID, onUI)
		if err != nil {
			return bgjobs.TerminalRunResult{}, err
		}
		reused = target != nil
	}
	releaseReserved := func() {
		if target == nil {
			return
		}
		e.mu.Lock()
		target.reserved = false
		e.mu.Unlock()
	}

	if dialect == "" {
		dialect, err = e.resolveDefaultDialect(ctx, onUI)
		if err != nil {
			releaseReserved()
			return bgjobs.TerminalRunResult{}, err
		}
	}

	token := ""
	if opts.WaitForExit {
		token = bgjobs.NewExitSentinelToken()
	}
	cmdCWD := ""
	if reused {
		cmdCWD = opts.CWD
	}
	cmdline, err := bgjobs.BuildTerminalCommand(dialect, cmdCWD, opts.Command, opts.Env, opts.WaitForExit, token)
	if err != nil {
		releaseReserved()
		// cmd.exe 不支持 waitForExit 或参数触发 fail-closed 时在创建任何终端前立即返回错误。
		return bgjobs.TerminalRunResult{}, err
	}

	if reused {
		if err := e.prepareReusedTab(ctx, target, opts, onUI); err != nil {
			releaseReserved()
			return bgjobs.TerminalRunResult{}, err
		}
	} else {
		target, err = e.openManagedTab(ctx, opts, dialect, onUI, onExit)
		if err != nil {
			return bgjobs.TerminalRunResult{}, err
		}
	}

	var completionCh chan bgjobs.TerminalExitResult
	var term ptyTerm
	var alreadyClosed bool
	e.mu.Lock()
	alreadyClosed = target.closed
	term = target.term
	if opts.WaitForExit && !alreadyClosed && term != nil {
		target.busyWaiting = true
	}
	e.mu.Unlock()

	if opts.WaitForExit {
		if alreadyClosed || term == nil {
			// 因为终端在启动或复用期间已并发关闭（term==nil），若继续起 watchExitSentinel 会造成 80ms ticker 泄漏且 completionCh 永不返回。
			releaseReserved()
			return bgjobs.TerminalRunResult{}, errors.New("terminal tab closed before command started")
		}
		drainShellStatus(target.statusCh)
		completionCh = make(chan bgjobs.TerminalExitResult, 1)
		go e.watchExitSentinel(ctx, target, token, onExit, completionCh)
	} else if reused {
		e.armTabExitCallback(target, onExit, true)
	} else {
		e.ensureTabDoneWatcher(target)
	}

	if !alreadyClosed && term != nil {
		sendTerminalCommand(term, cmdline)
	}
	releaseReserved()

	return bgjobs.TerminalRunResult{
		TabID:      target.tabID,
		Completion: completionCh,
	}, nil
}

func drainShellStatus(ch chan terminal.ShellStatus) {
	if ch == nil {
		return
	}
	for {
		select {
		case <-ch:
		default:
			return
		}
	}
}

type sentinelScanState struct {
	scannedOnce bool
	lastVP      terminal.Viewport
	lastCursor  int
}

func checkViewportExitSentinel(term ptyTerm, token, needle string) (int, bool, terminal.Viewport) {
	return checkViewportIncremental(term, token, needle, nil)
}

func checkViewportIncremental(term ptyTerm, token, needle string, state *sentinelScanState) (int, bool, terminal.Viewport) {
	vp := term.Viewport()
	if !vp.AtBottom || vp.Alt || vp.Rows <= 0 {
		if state != nil {
			state.scannedOnce = false
		}
		return 0, false, vp
	}
	// 哨兵总以换行结束，光标所在行可能只收到退出码的前几位。
	cursor, alt := term.CursorRow()
	if alt {
		if state != nil {
			state.scannedOnce = false
		}
		return 0, false, vp
	}
	if state != nil && state.scannedOnce && vp == state.lastVP && cursor == state.lastCursor {
		return 0, false, vp
	}

	yEnd := min(vp.Rows, cursor-vp.Top) - 1
	yStart := 0
	if state != nil && state.scannedOnce &&
		vp.Cols == state.lastVP.Cols && vp.Rows == state.lastVP.Rows &&
		cursor >= state.lastCursor && vp.Top >= state.lastVP.Top {
		overlap := 0
		if vp.Cols > 0 && vp.Cols < len(needle) {
			overlap = len(needle)/vp.Cols + 1
		}
		// 仅增量扫描上次水位之后新落定的视口行，避免静默/长输出期间反复扫描整屏。
		yStart = max(0, (state.lastCursor-1)-vp.Top-overlap)
	}
	if state != nil {
		state.scannedOnce = true
		state.lastVP = vp
		state.lastCursor = cursor
	}

	// 绝不把光标所在行（yEnd+1，尚未换行写完）拼入 nextRow，避免窄屏折行在退出码未写完前提前误命中。
	nextRow := ""
	for y := yEnd; y >= yStart; y-- {
		row := term.RowText(y)
		line := row
		if vp.Cols < len(needle) {
			line += nextRow
		}
		nextRow = row
		if !strings.Contains(line, needle) {
			continue
		}
		// RowText 保留末尾空格。哨兵顶到右边界时，只有 Text 能区分软折行和另起一行的数字。
		if !strings.HasSuffix(line, " ") {
			code, ok := checkFullExitSentinel(term, token, needle)
			return code, ok, vp
		}
		if code, ok := bgjobs.ParseExitSentinelPlain(line, token); ok {
			return code, true, vp
		}
	}
	return 0, false, vp
}

func checkFullExitSentinel(term ptyTerm, token, needle string) (int, bool) {
	select {
	case <-term.Done():
		// 自然退出后不会再追加输出，Close 已释放底层缓冲时 Text 返回空串。
		return bgjobs.ParseExitSentinelPlain(term.Text(), token)
	default:
	}
	// 先记光标，避免把读完 Text 后才发生的换行当作旧片段已经写完。
	cursor, alt := term.CursorRow()
	text := term.Text()
	start := strings.LastIndex(text, needle)
	if start < 0 {
		return 0, false
	}
	// Text 会裁掉末尾空行。若哨兵仍在最后一行，原光标所在行必须已是空行。
	if !strings.Contains(text[start:], "\n") {
		vp := term.Viewport()
		if alt || vp.Alt || cursor < vp.Top || cursor >= vp.Total {
			return 0, false
		}
		// MyGo internal/vt.CellAt 从视口顶端寻址，允许读取下方未显示的行。空串表示读不到，空白行保留空格。
		row := term.RowText(cursor - vp.Top)
		if row == "" || strings.TrimSpace(row) != "" || term.Viewport() != vp {
			return 0, false
		}
	}
	return bgjobs.ParseExitSentinelPlain(text, token)
}

type exitSentinelScanner struct {
	term                  ptyTerm
	token                 string
	needle                string
	scrolledFallbackEvery int
	prevPhase             terminal.ShellPhase
	ticksSinceFull        int
	scanState             sentinelScanState
}

func (sc *exitSentinelScanner) check(shellIdleSignal bool) (int, bool) {
	if code, ok, vp := checkViewportIncremental(sc.term, sc.token, sc.needle, &sc.scanState); ok {
		return code, true
	} else {
		phase := sc.term.ShellStatus().Phase
		shellJustIdle := shellIdleSignal || (sc.prevPhase == terminal.ShellRunning && phase == terminal.ShellIdle)
		sc.prevPhase = phase
		if shellJustIdle {
			sc.ticksSinceFull = 0
			return checkFullExitSentinel(sc.term, sc.token, sc.needle)
		}
		// 仅当用户上滚历史、处于备用屏或视口未就绪时才按 1s 节流做全量回退；
		// 停留在底部的正常终端严禁触发 2s 无条件全量 Text() 或 burstScrolled 80ms 全量回退。
		if !vp.AtBottom || vp.Alt || vp.Rows <= 0 {
			sc.ticksSinceFull++
			if sc.ticksSinceFull >= sc.scrolledFallbackEvery {
				sc.ticksSinceFull = 0
				return checkFullExitSentinel(sc.term, sc.token, sc.needle)
			}
		} else {
			sc.ticksSinceFull = 0
		}
		return 0, false
	}
}

func (e *Executor) snapshotWatchTerm(mt *managedTermTab) (ptyTerm, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if mt.closed || mt.term == nil {
		return nil, false
	}
	return mt.term, true
}

func (e *Executor) watchExitSentinel(ctx context.Context, mt *managedTermTab, token string, onExit func(tabID string, exitCode int), out chan<- bgjobs.TerminalExitResult) {
	exitCode := -1
	defer func() {
		e.mu.Lock()
		mt.busyWaiting = false
		e.mu.Unlock()
		e.dispatchExitCallback(mt.sessionID, mt.tabID, exitCode, onExit, false)
		close(out)
	}()

	term, ok := e.snapshotWatchTerm(mt)
	if !ok {
		out <- bgjobs.TerminalExitResult{HasCode: false, Err: context.Canceled}
		return
	}

	sc := exitSentinelScanner{
		term:                  term,
		token:                 token,
		needle:                "__PLUME_EXIT_" + token + "__:",
		scrolledFallbackEvery: max(1, int(time.Second/e.pollInterval)),
		prevPhase:             terminal.ShellUnknown,
	}
	if code, ok := sc.check(false); ok {
		exitCode = code
		out <- bgjobs.TerminalExitResult{ExitCode: code, HasCode: true}
		return
	}

	ticker := time.NewTicker(e.pollInterval)
	defer ticker.Stop()
	doneCh := term.Done()
	statusCh := mt.statusCh
	sawRunningStatus := false
	lifeDone := e.lifeDone()

	for {
		select {
		case <-ctx.Done():
			out <- bgjobs.TerminalExitResult{HasCode: false, Err: ctx.Err()}
			return
		case <-lifeDone:
			out <- bgjobs.TerminalExitResult{HasCode: false, Err: e.lifeErr()}
			return
		case <-doneCh:
			if code, ok := checkFullExitSentinel(term, token, sc.needle); ok {
				exitCode = code
				out <- bgjobs.TerminalExitResult{ExitCode: code, HasCode: true}
			} else {
				out <- bgjobs.TerminalExitResult{HasCode: false}
			}
			return
		case st := <-statusCh:
			if st.Phase == terminal.ShellRunning {
				sawRunningStatus = true
				continue
			}
			if st.Phase == terminal.ShellIdle && (sawRunningStatus || st.HasExitCode) {
				if code, ok := sc.check(true); ok {
					exitCode = code
					out <- bgjobs.TerminalExitResult{ExitCode: code, HasCode: true}
					return
				}
			}
		case <-ticker.C:
			if code, ok := sc.check(false); ok {
				exitCode = code
				out <- bgjobs.TerminalExitResult{ExitCode: code, HasCode: true}
				return
			}
		}
	}
}

func (e *Executor) execUI(ctx context.Context, onUI bool, fn func()) error {
	if onUI {
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		if err := e.lifeErr(); err != nil {
			return err
		}
		fn()
		return nil
	}
	return e.runOnUI(ctx, fn)
}

func (e *Executor) runOnUI(ctx context.Context, fn func()) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := e.lifeErr(); err != nil {
		return err
	}
	if !e.rt.CallUI(ctx, fn) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := e.lifeErr(); err != nil {
			return err
		}
		return context.Canceled
	}
	return nil
}

func (e *Executor) postOnUI(fn func()) {
	if fn == nil || e.lifeErr() != nil {
		return
	}
	e.rt.PostUI(fn)
}

func (e *Executor) lifeDone() <-chan struct{} {
	if e.rt != nil && e.rt.LifeCtx != nil {
		return e.rt.LifeCtx.Done()
	}
	return nil
}

func (e *Executor) notifyTerminalMetaAndFrame() {
	if e == nil || e.panelSignals == nil {
		return
	}
	e.panelSignals.BumpTerminal()
	e.panelSignals.BumpTabMeta()
	e.panelSignals.BumpFrame()
}

func (e *Executor) lifeErr() error {
	if e.rt != nil && e.rt.LifeCtx != nil {
		return e.rt.LifeCtx.Err()
	}
	return nil
}
