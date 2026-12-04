// panel_terminal_exec.go 实现纯 Go 的 bgjobs.TerminalExecutor 接口：方言环境变量注入、空闲标签复用、后台带 tag 打开、12B hex 退出码哨兵轮询与 CloseByTag 无确认关闭。
package terminal

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"plume/internal/app/state"
	"plume/internal/core/agent/runtime/bgjobs"
)

const defaultExitPollInterval = 80 * time.Millisecond

var _ bgjobs.TerminalExecutor = (*Executor)(nil)

// ptyTerm 抽象 mygo/plugins/terminal.Terminal 所需最小方法集，方便无头纯 Go 单测注入内存替身。
type ptyTerm interface {
	Paste(text string)
	Send(data []byte)
	History() []byte
	Text() string
	Title() string
	Close() error
	Done() <-chan struct{}
}

// ExecutorOptions 允许测试自定义哨兵轮询周期、Shell 方言探测与终端实例构造器。
type ExecutorOptions struct {
	PollInterval  time.Duration
	DetectDialect func() bgjobs.TerminalShellDialect
	CreateTerm    func(dir string, extraEnv map[string]string) (ptyTerm, error)
}

// Executor 维护托管终端标签元数据并实现 bgjobs.TerminalExecutor（全方法并发安全，零 cgo）。
type Executor struct {
	app           *state.App
	pollInterval  time.Duration
	detectDialect func() bgjobs.TerminalShellDialect
	createTerm    func(dir string, extraEnv map[string]string) (ptyTerm, error)

	mu        sync.Mutex
	seq       atomic.Uint64
	tabs      map[string]*managedTermTab
	byPanelID map[int]*managedTermTab
}

type managedTermTab struct {
	tabID       string
	panelTabID  int
	sessionID   string
	tag         string
	cwd         string
	title       string
	dialect     bgjobs.TerminalShellDialect
	panelTab    *state.PanelTab
	term        ptyTerm
	busyWaiting bool
	closed      bool
}

// NewExecutor 创建绑定到 state.App 的默认终端执行器。
func NewExecutor(a *state.App) *Executor {
	return NewExecutorWithOptions(a, ExecutorOptions{})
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
	return &Executor{
		app:           a,
		pollInterval:  poll,
		detectDialect: detect,
		createTerm:    opts.CreateTerm,
		tabs:          map[string]*managedTermTab{},
		byPanelID:     map[int]*managedTermTab{},
	}
}

// Run 向指定会话的空闲或新建终端派发命令，支持方言环境变量注入、后台带 tag 打开与 12B hex 退出码哨兵观测。
func (e *Executor) Run(ctx context.Context, opts bgjobs.TerminalRunOptions) (bgjobs.TerminalRunResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return bgjobs.TerminalRunResult{}, err
	}

	var target *managedTermTab
	reused := false
	if opts.ReuseIdle && strings.TrimSpace(opts.Tag) == "" {
		target = e.findIdleTab(opts.SessionID)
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
		e.prepareReusedTab(target, opts)
	} else {
		target, err = e.openManagedTab(opts, dialect)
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
		go e.watchExitSentinel(ctx, target, token, completionCh)
	}

	sendTerminalCommand(target.term, cmdline)

	return bgjobs.TerminalRunResult{
		TabID:      target.tabID,
		Completion: completionCh,
	}, nil
}

// Reveal 将指定托管终端标签切至前台显示（若面板区收起则自动展开）。
func (e *Executor) Reveal(sessionID, tabID string) {
	e.mu.Lock()
	mt := e.tabs[tabID]
	e.mu.Unlock()
	if mt == nil || mt.closed || e.app == nil {
		return
	}
	sid := sessionID
	if sid == "" {
		sid = mt.sessionID
	}
	e.runOnUI(func() {
		a := e.app
		if sid == "" || sid == a.CurrentID {
			a.DropActiveStartTab()
			a.PanelOpen = true
			a.ActivePanelTabID = mt.panelTabID
			if a.Bus.SyncCurrentSessionPanelPersistence != nil {
				a.Bus.SyncCurrentSessionPanelPersistence()
			}
			return
		}
		if a.SessionPanels == nil {
			return
		}
		if sp := a.SessionPanels[sid]; sp != nil {
			sp.Open = true
			sp.ActiveTabID = mt.panelTabID
		}
	})
}

// CloseByTag 无确认强制关闭指定会话下带有 tag 标记的全部托管终端标签（供归档或删除会话时调用）。
func (e *Executor) CloseByTag(sessionID, tag string) {
	cleanTag := strings.TrimSpace(tag)
	if cleanTag == "" {
		return
	}
	var matched []*managedTermTab
	e.mu.Lock()
	for id, mt := range e.tabs {
		if mt.tag != cleanTag {
			continue
		}
		if sessionID != "" && mt.sessionID != sessionID {
			continue
		}
		mt.closed = true
		delete(e.tabs, id)
		if mt.panelTabID != 0 {
			delete(e.byPanelID, mt.panelTabID)
		}
		matched = append(matched, mt)
	}
	e.mu.Unlock()
	if len(matched) == 0 {
		return
	}

	panelIDs := make(map[int]bool, len(matched))
	for _, mt := range matched {
		if mt.panelTabID != 0 {
			panelIDs[mt.panelTabID] = true
		}
		if mt.term != nil {
			_ = mt.term.Close()
		}
	}
	if e.app == nil {
		return
	}
	e.runOnUI(func() {
		e.detachClosedTabsLocked(sessionID, panelIDs)
	})
}

func (e *Executor) watchExitSentinel(ctx context.Context, mt *managedTermTab, token string, out chan<- bgjobs.TerminalExitResult) {
	defer func() {
		e.mu.Lock()
		mt.busyWaiting = false
		e.mu.Unlock()
		close(out)
	}()

	check := func() (int, bool) {
		if mt.term == nil {
			return 0, false
		}
		combined := string(mt.term.History()) + "\n" + mt.term.Text()
		return bgjobs.ParseExitSentinel(combined, token)
	}

	if code, ok := check(); ok {
		out <- bgjobs.TerminalExitResult{ExitCode: code, HasCode: true}
		return
	}

	ticker := time.NewTicker(e.pollInterval)
	defer ticker.Stop()
	var doneCh <-chan struct{}
	if mt.term != nil {
		doneCh = mt.term.Done()
	}

	for {
		select {
		case <-ctx.Done():
			out <- bgjobs.TerminalExitResult{HasCode: false, Err: ctx.Err()}
			return
		case <-doneCh:
			if code, ok := check(); ok {
				out <- bgjobs.TerminalExitResult{ExitCode: code, HasCode: true}
			} else {
				out <- bgjobs.TerminalExitResult{HasCode: false}
			}
			return
		case <-ticker.C:
			if code, ok := check(); ok {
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
