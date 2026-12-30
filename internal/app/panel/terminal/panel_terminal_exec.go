// panel_terminal_exec.go 实现纯 Go 的 bgjobs.TerminalExecutor 接口：方言环境变量注入、空闲标签复用、后台带 tag 打开、12B hex 退出码哨兵轮询与零死锁 UI 调度。
package terminal

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/plugins/terminal"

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
	busyWaiting      bool
	closed           bool
	exitGen          uint64
	exitFiredGen     uint64
	onExit           func(tabID string, exitCode int)
	watchingDone     bool
	stopWatch        chan struct{}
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
	detect := opts.DetectDialect
	if detect == nil {
		detect = DetectTerminalDialect
	}
	host := opts.Host.orEmpty()
	ex := &Executor{
		host:          host,
		pollInterval:  poll,
		detectDialect: detect,
		createTerm:    opts.CreateTerm,
		tabs:          map[string]*managedTermTab{},
		byPanelID:     map[int]*managedTermTab{},
	}
	if a != nil {
		ex.boundUI = true
		ex.rt = a.RT
		ex.panelSignals = a.PanelSignals()
		ex.currentID = func() string { return a.PanelSessionID() }
		ex.notifyPopout = func() { a.NotifyPopoutWindows() }
		ex.startTermTab = func(st *TabState, extraEnv map[string]string, onExit func(code int)) {
			newView(a, host).startTerminalWithEnvAndExit(st, extraEnv, onExit)
		}
	}
	// 当宿主通过 Leaf.Dispose 关闭终端标签时，自动同步清理对应托管元数据与退出观察者。
	host.registerDisposeHook(ex.cleanupManagedByPanelID)
	return ex
}

// SetOnTabExit 注册托管终端退出或被停止时的全局回调（始终经安全路径回到 UI 线程，用于自动清理 RunningScripts）。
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
		target *managedTermTab
		reused bool
		err    error
	)
	if opts.ReuseIdle && strings.TrimSpace(opts.Tag) == "" {
		target, err = e.findIdleTab(ctx, opts.SessionID, onUI)
		if err != nil {
			return bgjobs.TerminalRunResult{}, err
		}
		reused = target != nil
	}

	dialect := e.detectDialect()
	if reused && target.dialect != "" {
		dialect = target.dialect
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
		// cmd.exe 不支持 waitForExit 时在创建任何终端前立即返回 ErrCmdExeWaitUnsupported。
		return bgjobs.TerminalRunResult{}, err
	}

	if reused {
		if err := e.prepareReusedTab(ctx, target, opts, onUI); err != nil {
			return bgjobs.TerminalRunResult{}, err
		}
	} else {
		target, err = e.openManagedTab(ctx, opts, dialect, onUI)
		if err != nil {
			return bgjobs.TerminalRunResult{}, err
		}
	}

	var completionCh chan bgjobs.TerminalExitResult
	if opts.WaitForExit {
		e.mu.Lock()
		target.busyWaiting = true
		e.mu.Unlock()
		completionCh = make(chan bgjobs.TerminalExitResult, 1)
		go e.watchExitSentinel(ctx, target, token, onExit, completionCh)
	} else {
		e.armTabExitCallback(target, onExit)
	}

	sendTerminalCommand(target.term, cmdline)

	return bgjobs.TerminalRunResult{
		TabID:      target.tabID,
		Completion: completionCh,
	}, nil
}

func checkViewportExitSentinel(term ptyTerm, token, needle string) (int, bool, terminal.Viewport) {
	vp := term.Viewport()
	if !vp.AtBottom || vp.Alt || vp.Rows <= 0 {
		return 0, false, vp
	}
	// 哨兵总以换行结束，光标所在行可能只收到退出码的前几位。
	cursor, alt := term.CursorRow()
	if alt {
		return 0, false, vp
	}
	nextRow := ""
	for y := min(vp.Rows, cursor-vp.Top) - 1; y >= 0; y-- {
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
		if code, ok := bgjobs.ParseExitSentinel(line, token); ok {
			return code, true, vp
		}
	}
	return 0, false, vp
}

func checkFullExitSentinel(term ptyTerm, token, needle string) (int, bool) {
	select {
	case <-term.Done():
		// 自然退出后不会再追加输出，Close 已释放底层缓冲时 Text 返回空串。
		return bgjobs.ParseExitSentinel(term.Text(), token)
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
	return bgjobs.ParseExitSentinel(text, token)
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

	needle := "__PLUME_EXIT_" + token + "__:"
	atBottomFallbackEvery := max(1, int(2*time.Second/e.pollInterval))
	scrolledFallbackEvery := max(1, int(time.Second/e.pollInterval))
	prevTotal := 0
	prevPhase := terminal.ShellUnknown
	ticksSinceFull := 0

	checkHot := func() (int, bool) {
		if mt.term == nil {
			return 0, false
		}
		if code, ok, vp := checkViewportExitSentinel(mt.term, token, needle); ok {
			return code, true
		} else {
			ticksSinceFull++
			phase := mt.term.ShellStatus().Phase
			burstScrolled := prevTotal > 0 && vp.Rows > 0 && vp.Total-prevTotal >= vp.Rows
			shellJustIdle := prevPhase == terminal.ShellRunning && phase == terminal.ShellIdle
			prevTotal = vp.Total
			prevPhase = phase

			needFull := burstScrolled || shellJustIdle
			if !vp.AtBottom || vp.Alt || vp.Rows <= 0 {
				if ticksSinceFull >= scrolledFallbackEvery {
					needFull = true
				}
			} else if ticksSinceFull >= atBottomFallbackEvery {
				needFull = true
			}
			if needFull {
				ticksSinceFull = 0
				return checkFullExitSentinel(mt.term, token, needle)
			}
			return 0, false
		}
	}

	if code, ok := checkHot(); ok {
		exitCode = code
		out <- bgjobs.TerminalExitResult{ExitCode: code, HasCode: true}
		return
	}

	ticker := time.NewTicker(e.pollInterval)
	defer ticker.Stop()
	var doneCh <-chan struct{}
	if mt.term != nil {
		doneCh = mt.term.Done()
	}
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
			if code, ok := checkFullExitSentinel(mt.term, token, needle); ok {
				exitCode = code
				out <- bgjobs.TerminalExitResult{ExitCode: code, HasCode: true}
			} else {
				out <- bgjobs.TerminalExitResult{HasCode: false}
			}
			return
		case <-ticker.C:
			if code, ok := checkHot(); ok {
				exitCode = code
				out <- bgjobs.TerminalExitResult{ExitCode: code, HasCode: true}
				return
			}
		}
	}
}

// DetectTerminalDialect 根据当前平台与 Shell 环境变量推断交互终端的 Shell 方言。
func DetectTerminalDialect() bgjobs.TerminalShellDialect {
	return detectDialectFor(runtime.GOOS, os.Getenv("PLUME_SHELL"), os.Getenv("SHELL"), os.Getenv("COMSPEC"))
}

func detectDialectFor(goos, plumeShell, envShell, comspec string) bgjobs.TerminalShellDialect {
	pick := func(raw string) bgjobs.TerminalShellDialect {
		s := strings.TrimSpace(raw)
		if s == "" {
			return ""
		}
		base := strings.ToLower(strings.TrimSuffix(filepath.Base(strings.ReplaceAll(s, `\`, "/")), ".exe"))
		switch base {
		case "cmd":
			return bgjobs.TerminalShellCmd
		case "pwsh", "powershell":
			return bgjobs.TerminalShellPowerShell
		case "fish":
			return bgjobs.TerminalShellFish
		case "bash", "zsh", "sh", "dash", "ksh":
			return bgjobs.TerminalShellPOSIX
		default:
			return ""
		}
	}
	if d := pick(plumeShell); d != "" {
		return d
	}
	if d := pick(envShell); d != "" {
		return d
	}
	if goos == "windows" {
		if d := pick(comspec); d != "" {
			return d
		}
		return bgjobs.TerminalShellPowerShell
	}
	return bgjobs.TerminalShellPOSIX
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
