// panel_terminal_exec_tabs.go 负责托管终端标签的空闲预占复用、先占位再启动 PTY、无确认摘除、命令派发与环境变量合并。
package terminal

import (
	"context"
	"fmt"
	"runtime"
	"sort"
	"strings"

	"github.com/egoist/mygo/plugins/terminal"

	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent/runtime/bgjobs"
)

func (e *Executor) detachClosedTabsOnUI(closed []closedTabRef) {
	for _, item := range closed {
		if st := e.host.tab(item.panelTabID); st != nil {
			cancelLinkSearch(st)
			st.Gen++
			if st.Term != nil {
				// 底层 PTY 已在释放阶段关闭，此处兜底清理并忽略重复关闭错误。
				_ = st.Term.Close()
				st.Term = nil
			}
			delete(e.host.tabs, item.panelTabID)
		}
		if e.host.CloseTab != nil && item.panelTabID > 0 {
			e.host.CloseTab(item.sessionID, item.panelTabID)
		}
	}
	if e.notifyPopout != nil {
		e.notifyPopout()
	}
	e.notifyTerminalMetaAndFrame()
}

// findIdleTab 查找当前会话主窗内可复用的空闲终端并在持锁期间原子置位 reserved 预占标志，
// 防止并发 Executor.Run(ReuseIdle: true) 同时命中同一终端并向同一 PTY 交错灌入命令。
func (e *Executor) findIdleTab(ctx context.Context, sessionID string, onUI bool) (*managedTermTab, bgjobs.TerminalShellDialect, error) {
	if !e.boundUI {
		mt, dialect := e.findIdleTabHeadless(sessionID)
		return mt, dialect, nil
	}
	var (
		found   *managedTermTab
		dialect bgjobs.TerminalShellDialect
	)
	err := e.execUI(ctx, onUI, func() {
		found, dialect = e.findIdleTabOnUI(sessionID)
	})
	if err != nil {
		return nil, "", err
	}
	return found, dialect, nil
}

func (e *Executor) findIdleTabOnUI(sessionID string) (*managedTermTab, bgjobs.TerminalShellDialect) {
	curSID := ""
	if e.currentID != nil {
		curSID = e.currentID()
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		sid = curSID
	}
	prefShell := ""
	if e.readPrefShell != nil {
		prefShell = e.readPrefShell()
	}
	ids := e.host.sessionTabIDs(sid, curSID)
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, id := range ids {
		st := e.host.tab(id)
		if st == nil || st.Exited || isPopoutOwner(st.Owner) {
			continue
		}
		if mt, dialect, ok := e.claimIdlePanelTabLocked(st, sessionID, prefShell); ok {
			return mt, dialect
		}
	}
	return nil, ""
}

func (e *Executor) claimIdlePanelTabLocked(st *TabState, sessionID, prefShell string) (*managedTermTab, bgjobs.TerminalShellDialect, bool) {
	if mt := e.byPanelID[st.ID]; mt != nil {
		if mt.closed || mt.tag != "" || mt.busyWaiting || mt.reserved || mt.term == nil {
			return nil, "", false
		}
		if !isTermIdle(mt.term, st.Title, st.Dir) {
			return nil, "", false
		}
		mt.reserved = true
		dialect := mt.dialect
		if dialect == "" {
			dialect = st.Dialect
		}
		return mt, dialect, true
	}
	if st.Term == nil || !isTermIdle(st.Term, st.Title, st.Dir) {
		return nil, "", false
	}
	tabDialect := st.Dialect
	if tabDialect == "" {
		if e.detectDialect != nil {
			tabDialect = e.detectDialect()
		} else {
			tabDialect = resolveTerminalShell(prefShell, runtime.GOOS, nil).Dialect
		}
	}
	tabID := fmt.Sprintf("term-%d", st.ID)
	mt := &managedTermTab{
		tabID:      tabID,
		panelTabID: st.ID,
		sessionID:  sessionID,
		cwd:        st.Dir,
		title:      st.CustomTitle,
		dialect:    tabDialect,
		term:       st.Term,
		reserved:   true,
		stopWatch:  make(chan struct{}),
		statusCh:   make(chan terminal.ShellStatus, 4),
	}
	e.tabs[tabID] = mt
	e.byPanelID[st.ID] = mt
	return mt, tabDialect, true
}

func (e *Executor) findIdleTabHeadless(sessionID string) (*managedTermTab, bgjobs.TerminalShellDialect) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, mt := range e.tabs {
		if mt.closed || mt.tag != "" || mt.busyWaiting || mt.reserved || mt.term == nil {
			continue
		}
		if sessionID != "" && mt.sessionID != sessionID {
			continue
		}
		if isTermIdle(mt.term, "", mt.cwd) {
			mt.reserved = true
			return mt, mt.dialect
		}
	}
	return nil, ""
}

func (e *Executor) prepareReusedTab(ctx context.Context, mt *managedTermTab, opts bgjobs.TerminalRunOptions, onUI bool) error {
	e.mu.Lock()
	if opts.Title != "" {
		mt.title = opts.Title
	}
	if opts.CWD != "" {
		mt.cwd = opts.CWD
	}
	e.mu.Unlock()
	if !e.boundUI {
		return nil
	}
	return e.execUI(ctx, onUI, func() {
		if st := e.host.tab(mt.panelTabID); st != nil && opts.Title != "" {
			st.CustomTitle = opts.Title
		}
		if opts.Reveal && e.host.RevealTab != nil && mt.panelTabID > 0 {
			sid := strings.TrimSpace(opts.SessionID)
			if sid == "" && e.currentID != nil {
				sid = e.currentID()
			}
			e.host.RevealTab(sid, mt.panelTabID)
		}
		if e.host.OnPersistNeeded != nil && mt.panelTabID > 0 {
			e.host.OnPersistNeeded(mt.panelTabID)
		}
		e.notifyTerminalMetaAndFrame()
	})
}

func (e *Executor) openManagedTab(
	ctx context.Context,
	opts bgjobs.TerminalRunOptions,
	dialect bgjobs.TerminalShellDialect,
	onUI bool,
	onExit func(tabID string, exitCode int),
) (*managedTermTab, error) {
	if !e.boundUI {
		if e.createTerm == nil {
			return nil, fmt.Errorf("terminal factory unavailable")
		}
		termInst, err := e.createTerm(opts.CWD, opts.Env)
		if err != nil {
			return nil, err
		}
		id := fmt.Sprintf("term-%d", e.seq.Add(1))
		mt := &managedTermTab{
			tabID:     id,
			sessionID: opts.SessionID,
			tag:       strings.TrimSpace(opts.Tag),
			cwd:       opts.CWD,
			title:     opts.Title,
			dialect:   dialect,
			term:      termInst,
			reserved:  true,
			stopWatch: make(chan struct{}),
			statusCh:  make(chan terminal.ShellStatus, 4),
		}
		e.mu.Lock()
		if !opts.WaitForExit {
			mt.exitGen = 1
			mt.onExit = onExit
			mt.watchIdleExit = onExit != nil || e.onTabExit != nil
		}
		e.tabs[id] = mt
		e.mu.Unlock()
		return mt, nil
	}

	var (
		created *managedTermTab
		openErr error
	)
	err := e.execUI(ctx, onUI, func() {
		created, openErr = e.openManagedTabOnUI(opts, dialect, onExit)
	})
	if err != nil {
		return nil, err
	}
	if openErr != nil {
		return nil, openErr
	}
	if created == nil {
		return nil, context.Canceled
	}
	return created, nil
}

func (e *Executor) openManagedTabOnUI(
	opts bgjobs.TerminalRunOptions,
	dialect bgjobs.TerminalShellDialect,
	onExit func(tabID string, exitCode int),
) (*managedTermTab, error) {
	sid := strings.TrimSpace(opts.SessionID)
	if sid == "" && e.currentID != nil {
		sid = e.currentID()
	}
	var termInst ptyTerm
	if e.createTerm != nil {
		var err error
		termInst, err = e.createTerm(opts.CWD, opts.Env)
		if err != nil {
			return nil, err
		}
	}

	if e.host.OpenTerminalTab == nil {
		if termInst != nil {
			// 因为未注入面板打开回调无法挂载托管标签，此处主动释放已预建句柄并忽略重复关闭错误。
			_ = termInst.Close()
		}
		return nil, fmt.Errorf("open terminal tab unavailable")
	}

	var (
		mt      *managedTermTab
		initErr error
	)
	_, ok := e.host.OpenTerminalTab(sid, opts.Reveal, func(ref statewf.PanelTabRef) error {
		st := e.host.ensureTab(ref)
		if owner := ref.Owner.Normalized(); owner != (statewf.PanelOwnerKey{}) {
			st.Owner = owner
		}
		if strings.TrimSpace(st.Owner.SessionID) == "" && sid != "" {
			st.Owner = st.Owner.WithSession(sid)
		}
		st.Dir = opts.CWD
		st.DirIsFallbackHome = false
		st.CustomTitle = strings.TrimSpace(opts.Title)

		ptID := st.ID
		tabID := fmt.Sprintf("term-%d", ptID)
		nativeHooked := e.createTerm == nil && e.rt != nil && e.rt.HasDispatch()
		candidate := &managedTermTab{
			tabID:            tabID,
			panelTabID:       ptID,
			sessionID:        opts.SessionID,
			tag:              strings.TrimSpace(opts.Tag),
			cwd:              st.Dir,
			title:            st.CustomTitle,
			dialect:          dialect,
			term:             termInst,
			nativeExitHooked: nativeHooked,
			reserved:         true,
			stopWatch:        make(chan struct{}),
			statusCh:         make(chan terminal.ShellStatus, 4),
		}

		// 因为 PTY 可能在启动完成前极速退出并立即回调 OnExit，所以必须先完成 e.tabs/e.byPanelID 占位注册与退出钩子挂接，
		// 启动失败时再原子回滚并返回非 nil 错误，让 Controller.Open 不挂空壳标签。
		e.mu.Lock()
		if !opts.WaitForExit {
			candidate.exitGen = 1
			candidate.onExit = onExit
			candidate.watchIdleExit = onExit != nil || e.onTabExit != nil
		}
		e.tabs[tabID] = candidate
		e.byPanelID[ptID] = candidate
		e.mu.Unlock()

		if e.createTerm == nil {
			e.startTermTab(st, opts.Env, func(code int) {
				e.handleNaturalTabExit(tabID, code, true)
			})
			if st.InitErr != "" || st.Term == nil {
				e.rollbackPlaceholderTab(candidate)
				initErr = fmt.Errorf("start terminal failed: %s", st.InitErr)
				return initErr
			}
			e.mu.Lock()
			if !candidate.closed {
				candidate.term = st.Term
				if st.Dialect != "" {
					candidate.dialect = st.Dialect
				}
			}
			e.mu.Unlock()
		}
		mt = candidate
		return nil
	})
	if initErr != nil {
		return nil, initErr
	}
	if !ok || mt == nil {
		if termInst != nil {
			// 因为宿主拒绝创建标签，此处主动释放已预建句柄并忽略重复关闭错误。
			_ = termInst.Close()
		}
		return nil, fmt.Errorf("open terminal tab failed")
	}
	return mt, nil
}

func (e *Executor) rollbackPlaceholderTab(mt *managedTermTab) {
	e.mu.Lock()
	mt.closed = true
	mt.watchIdleExit = false
	mt.sawRunning = false
	mt.exitFiredGen = mt.exitGen
	mt.onExit = nil
	delete(e.tabs, mt.tabID)
	if mt.panelTabID != 0 {
		delete(e.byPanelID, mt.panelTabID)
	}
	closeWatchSignal(mt)
	e.mu.Unlock()

	if mt.panelTabID != 0 {
		delete(e.host.tabs, mt.panelTabID)
	}
}

func isTermIdle(term ptyTerm, panelTitle, dir string) bool {
	if term == nil {
		return false
	}
	select {
	case <-term.Done():
		return false
	default:
	}
	// 备用屏（vim/less/htop 等交互 TUI）一律判定忙碌，绝不向备用屏误灌命令。
	if term.Viewport().Alt {
		return false
	}
	// 优先采信 OSC 133 原生 Shell 状态；仅在未报告（ShellUnknown）时回退标题猜测。
	switch term.ShellStatus().Phase {
	case terminal.ShellIdle:
		return true
	case terminal.ShellRunning:
		return false
	}
	if panelTitle != "" && extractTerminalProcessNameForDir(panelTitle, dir) != "" {
		return false
	}
	if liveTitle := strings.TrimSpace(term.Title()); liveTitle != "" && extractTerminalProcessNameForDir(liveTitle, dir) != "" {
		return false
	}
	return true
}

func sendTerminalCommand(term ptyTerm, cmdline string) {
	if term == nil || strings.TrimSpace(cmdline) == "" {
		return
	}
	if strings.ContainsAny(cmdline, "\r\n") {
		term.Paste(cmdline)
		term.Send([]byte("\r"))
		return
	}
	term.Send([]byte(cmdline + "\r"))
}

func mergeTerminalEnv(base []string, extra map[string]string) []string {
	if len(extra) == 0 {
		return base
	}
	ci := runtime.GOOS == "windows"
	m := make(map[string]string, len(base)+len(extra))
	for _, kv := range base {
		if idx := strings.IndexByte(kv, '='); idx > 0 {
			m[kv[:idx]] = kv[idx+1:]
		}
	}
	keys := make([]string, 0, len(extra))
	for k := range extra {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if ci {
			for existing := range m {
				if existing != k && strings.EqualFold(existing, k) {
					delete(m, existing)
				}
			}
		}
		m[k] = extra[k]
	}
	out := make([]string, 0, len(m))
	for k, v := range m {
		out = append(out, k+"="+v)
	}
	sort.Strings(out)
	return out
}
