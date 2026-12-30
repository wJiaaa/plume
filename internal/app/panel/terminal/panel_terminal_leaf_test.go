// panel_terminal_leaf_test.go 覆盖终端叶子面板生命周期、Owner 过户、Snapshot 脱敏、无会话家目录链接守卫与 Dispose 清理。
package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	mygoterm "github.com/egoist/mygo/plugins/terminal"

	"plume/internal/app/state"
	stateprefs "plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/infra/locales"
)

func TestTerminalLeafLifecycleRestoreSnapshotSetVisibleDisposeAndOwnerUpdate(t *testing.T) {
	dir := t.TempDir()
	a := &state.App{}
	h := &Host{
		NewTerminal: func(opts mygoterm.Options) (*mygoterm.Terminal, error) {
			opts.Command = []string{"/bin/sh"}
			opts.Dir = dir
			opts.ShellIntegration = false
			return mygoterm.New(opts)
		},
	}
	leaf := NewLeaf(a, h)

	// 1. Restore 边界校验：非法 ref、不支持版本、畸形 JSON 必须拒绝且不污染私有表。
	if err := leaf.Restore(statewf.PanelTabRef{ID: 0, Kind: "terminal"}, statewf.PanelRestoreVersionV1, nil); err == nil {
		t.Fatal("非法 tabID=0 的 Restore 应返回错误")
	}
	if err := leaf.Restore(statewf.PanelTabRef{ID: 1, Kind: ""}, statewf.PanelRestoreVersionV1, nil); err == nil {
		t.Fatal("空 Kind 的 Restore 应返回错误")
	}
	ref := statewf.PanelTabRef{
		ID:    7,
		Kind:  "terminal",
		Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-a"},
	}
	if err := leaf.Restore(ref, 99, nil); err == nil {
		t.Fatal("不支持的 RestoreVersion 应返回错误")
	}
	if err := leaf.Restore(ref, statewf.PanelRestoreVersionV1, json.RawMessage(`{"dir":`)); err == nil {
		t.Fatal("非法 JSON RestoreBlob 应返回错误")
	}
	if h.tab(7) != nil {
		t.Fatal("失败的 Restore 不应残留 TabState")
	}

	// 2. 合法 v1 Restore 创建活 PTY，Snapshot 正确往返 dir 与 customTitle。
	blob := json.RawMessage(`{"dir":` + mustJSONQuote(t, dir) + `,"customTitle":"API Server"}`)
	if err := leaf.Restore(ref, statewf.PanelRestoreVersionV1, blob); err != nil {
		t.Fatalf("有效 v1 Restore 失败：%v", err)
	}
	st := h.tab(7)
	if st == nil || !HasLiveTerminal(h, 7) {
		t.Fatalf("Restore 后应建立活终端：st=%+v", st)
	}
	firstDone := st.Term.Done()
	if got := TabDisplayLabel(h, 7, locales.In("")); got != "API Server" {
		t.Fatalf("自定义标题应生效：got=%q", got)
	}
	st.Title = "node"
	if !NeedsCloseConfirm(a, h, 7) {
		t.Fatal("运行前台进程 node 时 NeedsCloseConfirm 应为 true")
	}
	if got := TabTooltip(h, 7); got != "node" {
		t.Fatalf("TabTooltip 应返回底层标题 node，got=%q", got)
	}
	if TabHandle(h, 7) == nil {
		t.Fatal("TabHandle 应返回非空元素指针")
	}

	snap, ok := leaf.Snapshot(7)
	if !ok {
		t.Fatal("Snapshot 应找到已恢复的终端标签")
	}
	if snap.Title != "API Server" || snap.RestoreVersion != statewf.PanelRestoreVersionV1 {
		t.Fatalf("Snapshot 元信息不符：%+v", snap)
	}
	var decoded terminalRestoreBlobV1
	if err := stateprefs.DecodePanelRestoreBlob(snap.RestoreBlob, &decoded); err != nil {
		t.Fatalf("解码 Snapshot.RestoreBlob 失败：%v", err)
	}
	if decoded.Dir != dir || decoded.CustomTitle != "API Server" {
		t.Fatalf("Snapshot 载荷往返不符：%+v", decoded)
	}
	if _, ok := leaf.Snapshot(999); ok {
		t.Fatal("未知 tabID 的 Snapshot 应返回 false")
	}

	// 3. SetVisible(false/true)：隐藏清查找聚焦瞬态，但保持活 PTY 零中断。
	st.SearchFocusPending = true
	leaf.SetVisible(7, false)
	if st.Visible || st.SearchFocusPending {
		t.Fatalf("SetVisible(false) 应置 Visible=false 并清 SearchFocusPending：vis=%v focus=%v", st.Visible, st.SearchFocusPending)
	}
	select {
	case <-firstDone:
		t.Fatal("SetVisible(false) 严禁中断活 PTY")
	default:
	}
	if !HasLiveTerminal(h, 7) {
		t.Fatal("隐藏期间终端应保持存活")
	}
	leaf.SetVisible(7, true)
	if !st.Visible {
		t.Fatal("SetVisible(true) 应恢复 Visible=true")
	}

	// 4. 重复 Restore 同 ID 必须先停旧 PTY 再重启，无旧进程泄漏。
	if err := leaf.Restore(ref, statewf.PanelRestoreVersionV1, nil); err != nil {
		t.Fatalf("同 ID 重复 Restore 失败：%v", err)
	}
	select {
	case <-firstDone:
	case <-time.After(3 * time.Second):
		t.Fatal("同 ID 重复 Restore 未关闭旧 PTY")
	}
	secondDone := h.tab(7).Term.Done()

	// 5. UpdateTabOwner 支持草稿过户与跨窗切换。
	UpdateTabOwner(h, 7, statewf.PanelOwnerKey{
		WindowID:  state.PanelWindowID(3),
		SessionID: "sess-adopted",
	})
	if h.tab(7).Owner.SessionID != "sess-adopted" || !isPopoutOwner(h.tab(7).Owner) {
		t.Fatalf("UpdateTabOwner 未更新 Owner：%+v", h.tab(7).Owner)
	}

	// 6. Dispose 彻底关闭 PTY、删除表项且二次调用幂等。
	leaf.Dispose(7)
	select {
	case <-secondDone:
	case <-time.After(3 * time.Second):
		t.Fatal("Dispose 应关闭底层 PTY")
	}
	if h.tab(7) != nil || HasLiveTerminal(h, 7) {
		t.Fatal("Dispose 后应从私有表移除该标签")
	}
	// 二次 Dispose 必须幂等不 panic。
	leaf.Dispose(7)
}

func TestTerminalLeafSnapshotOmitsFallbackHomeAndDisposeCleansExecutorMetadata(t *testing.T) {
	homeDir, err := os.UserHomeDir()
	if err != nil || homeDir == "" {
		t.Skip("cannot resolve user home dir")
	}

	a := &state.App{}
	h := &Host{
		NewTerminal: func(opts mygoterm.Options) (*mygoterm.Terminal, error) {
			return nil, os.ErrInvalid
		},
	}
	leaf := NewLeaf(a, h)

	// 1. 无会话空 blob 回退默认家目录时，Snapshot 必须把 dir 置空，避免把家目录落盘。
	draftRef := statewf.PanelTabRef{ID: 11, Kind: "terminal"}
	if err := leaf.Restore(draftRef, 0, nil); err != nil {
		t.Fatalf("空 blob Restore 失败：%v", err)
	}
	st := h.tab(11)
	if st == nil || !st.DirIsFallbackHome {
		t.Fatalf("空会话空目录应标记 DirIsFallbackHome：%+v", st)
	}
	snap, ok := leaf.Snapshot(11)
	if !ok {
		t.Fatal("Snapshot 应命中标签 11")
	}
	var decoded terminalRestoreBlobV1
	if err := stateprefs.DecodePanelRestoreBlob(snap.RestoreBlob, &decoded); err != nil {
		t.Fatalf("解码 Snapshot 失败：%v", err)
	}
	if decoded.Dir != "" {
		t.Fatalf("fallback home 不应写入 Snapshot.RestoreBlob.dir，got=%q", decoded.Dir)
	}
	leaf.Dispose(11)

	// 2. Dispose 同步清理 Executor 中关联的托管元数据并触发退出回调。
	frame := newFakePanelFrame(func() string { return a.CurrentID })
	a.CurrentID = "s1"
	execHost := frame.bindHost(&Host{})
	execLeaf := NewLeaf(a, execHost)
	exec := NewExecutorWithOptions(a, ExecutorOptions{
		Host:          execHost,
		PollInterval:  10 * time.Millisecond,
		DetectDialect: func() bgjobs.TerminalShellDialect { return bgjobs.TerminalShellPOSIX },
		CreateTerm: func(dir string, extraEnv map[string]string) (ptyTerm, error) {
			return newFakePTYTerm(dir, extraEnv), nil
		},
	})
	exitFired := 0
	res, err := exec.RunFromUIWithExit(context.Background(), bgjobs.TerminalRunOptions{
		SessionID: "s1",
		CWD:       t.TempDir(),
		Command:   "echo hi",
		Tag:       "dev",
	}, func(string, int) {
		exitFired++
	})
	if err != nil {
		t.Fatalf("RunFromUIWithExit 失败：%v", err)
	}
	panelID := frame.session("s1").tabIDs[0]
	execLeaf.Dispose(panelID)
	if exitFired != 1 {
		t.Fatalf("Leaf.Dispose 应清理关联托管元数据并触发 1 次退出回调，got=%d", exitFired)
	}
	if err := exec.StopTab("s1", res.TabID); !errors.Is(err, ErrTabNotFound) {
		t.Fatalf("Dispose 清理后 StopTab 应返回 ErrTabNotFound，got=%v", err)
	}
}

func mustJSONQuote(t *testing.T, v string) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

type blockingTermConn struct {
	once   sync.Once
	closed chan struct{}
}

func newBlockingTermConn() *blockingTermConn {
	return &blockingTermConn{closed: make(chan struct{})}
}

func (c *blockingTermConn) Read(_ []byte) (int, error) {
	<-c.closed
	return 0, io.EOF
}

func (c *blockingTermConn) Write(p []byte) (int, error) {
	return len(p), nil
}

func (c *blockingTermConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return nil
}

func TestTerminalNativeShellStatusDrivesCloseConfirmLabelAndIdle(t *testing.T) {
	uiQueue := make(chan func(), 32)
	drainUI := func() {
		for {
			select {
			case fn := <-uiQueue:
				fn()
			default:
				return
			}
		}
	}

	a := &state.App{
		RT: state.NewRuntime(state.RuntimeOptions{Dispatch: func(fn func()) { uiQueue <- fn }}),
	}
	t.Cleanup(func() { a.RT.Close(time.Second, nil, nil) })

	popoutNotifies := 0
	a.Host.NotifyPopoutWindows = func() { popoutNotifies++ }
	h := &Host{
		NewTerminal: func(opts mygoterm.Options) (*mygoterm.Terminal, error) {
			opts.Conn = newBlockingTermConn()
			opts.ShellIntegration = false
			return mygoterm.New(opts)
		},
	}
	leaf := NewLeaf(a, h)
	ref := statewf.PanelTabRef{
		ID:    21,
		Kind:  "terminal",
		Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "s1"},
	}
	if err := leaf.Restore(ref, statewf.PanelRestoreVersionV1, nil); err != nil {
		t.Fatalf("Restore 失败：%v", err)
	}
	defer leaf.Dispose(21)

	st := h.tab(21)
	if st == nil || st.Term == nil {
		t.Fatal("应创建活终端")
	}
	m := locales.In("zh-CN")
	baseTitle := m.PanelTerminalTabTitle(1)

	// 1. 初始未收到 OSC 133（ShellUnknown）时保留标题回退：设置 OSC 0=node 触发关标签确认与进程后缀。
	st.Term.Feed([]byte("\x1b]0;node\a"))
	drainUI()
	if st.ShellStatus.Phase != mygoterm.ShellUnknown {
		t.Fatalf("未收到 OSC 133 前应为 ShellUnknown，got=%+v", st.ShellStatus)
	}
	if !NeedsCloseConfirm(a, h, 21) {
		t.Fatal("ShellUnknown 下 OSC 标题为 node 时 NeedsCloseConfirm 应为 true")
	}
	if got := TabDisplayLabel(h, 21, m); got != baseTitle+" · node" {
		t.Fatalf("ShellUnknown 下标签标题应附带进程名：got=%q", got)
	}
	if isTermIdle(st.Term, st.Title, st.Dir) {
		t.Fatal("ShellUnknown 且标题为 node 时 isTermIdle 应为 false")
	}

	// 2. 收到 OSC 133 提示符标记进入 ShellIdle：即使 prompt 标题像进程名也不误判为忙碌。
	st.Term.Feed([]byte("\x1b]133;A\a\x1b]133;B\a\x1b]0;starship-feature\a"))
	drainUI()
	if st.ShellStatus.Phase != mygoterm.ShellIdle {
		t.Fatalf("OSC 133;A/B 后应为 ShellIdle，got=%+v", st.ShellStatus)
	}
	if NeedsCloseConfirm(a, h, 21) {
		t.Fatal("ShellIdle 下即使自定义标题为 starship-feature 也不应弹出关闭确认")
	}
	if got := TabDisplayLabel(h, 21, m); got != baseTitle {
		t.Fatalf("ShellIdle 下不应残留假进程后缀：want=%q got=%q", baseTitle, got)
	}
	if !isTermIdle(st.Term, st.Title, st.Dir) {
		t.Fatal("ShellIdle 下 isTermIdle 应为 true")
	}

	// 3. 收到 OSC 133;C 进入 ShellRunning：即使标题仍是 zsh，也必须判定忙碌并阻止误关/复用。
	st.Term.Feed([]byte("\x1b]0;zsh\a\x1b]133;C\a"))
	drainUI()
	if st.ShellStatus.Phase != mygoterm.ShellRunning {
		t.Fatalf("OSC 133;C 后应为 ShellRunning，got=%+v", st.ShellStatus)
	}
	if !NeedsCloseConfirm(a, h, 21) {
		t.Fatal("ShellRunning 下即使标题为 zsh 也必须需要关闭确认")
	}
	if isTermIdle(st.Term, st.Title, st.Dir) {
		t.Fatal("ShellRunning 下 isTermIdle 必须为 false")
	}

	// 4. 运行中子进程更新 OSC 标题为 npm 时，标签展示具体进程后缀。
	st.Term.Feed([]byte("\x1b]0;npm\a"))
	drainUI()
	if got := TabDisplayLabel(h, 21, m); got != baseTitle+" · npm" {
		t.Fatalf("ShellRunning 下应结合标题显示运行进程后缀：got=%q", got)
	}

	// 5. 命令结束（OSC 133;D;0 + A）回到 ShellIdle：同步退出码、解除确认、清除后缀并恢复可复用。
	st.Term.Feed([]byte("\x1b]133;D;0\a\x1b]133;A\a"))
	drainUI()
	if st.ShellStatus.Phase != mygoterm.ShellIdle || !st.ShellStatus.HasExitCode || st.ShellStatus.ExitCode != 0 {
		t.Fatalf("OSC 133;D;0 后应同步 ShellIdle 与 ExitCode=0，got=%+v", st.ShellStatus)
	}
	if NeedsCloseConfirm(a, h, 21) {
		t.Fatal("命令结束后回到 ShellIdle 不应继续要求关闭确认")
	}
	if got := TabDisplayLabel(h, 21, m); got != baseTitle {
		t.Fatalf("命令结束后回到 ShellIdle 不应继续挂旧进程后缀 npm：got=%q", got)
	}
	if !isTermIdle(st.Term, st.Title, st.Dir) {
		t.Fatal("命令结束后回到 ShellIdle 应恢复 isTermIdle=true")
	}
	if popoutNotifies == 0 {
		t.Fatal("OnShellStatus 变更后应通知弹出窗同步刷新")
	}

	// 6. 终端完全重置（RIS）清回 ShellUnknown，恢复标题兜底逻辑。
	st.Term.Feed([]byte("\x1bc\x1b]0;vim\a"))
	drainUI()
	if st.ShellStatus.Phase != mygoterm.ShellUnknown {
		t.Fatalf("RIS 重置后应回到 ShellUnknown，got=%+v", st.ShellStatus)
	}
	if !NeedsCloseConfirm(a, h, 21) {
		t.Fatal("RIS 回到 ShellUnknown 后应按标题 vim 兜底需要关闭确认")
	}
}

func TestNoSessionTerminalFallbackHomeDisablesFileLinkHighlightAndOpen(t *testing.T) {
	homeDir, err := os.UserHomeDir()
	if err != nil || homeDir == "" {
		t.Skip("cannot resolve user home dir")
	}
	var gotOpts mygoterm.Options
	a := &state.App{}
	h := &Host{
		NewTerminal: func(opts mygoterm.Options) (*mygoterm.Terminal, error) {
			gotOpts = opts
			return nil, os.ErrInvalid
		},
	}

	ref1 := statewf.PanelTabRef{ID: 1, Kind: "terminal"}
	StartTab(a, h, ref1, "")
	st1 := h.tab(1)
	if st1 == nil || !st1.DirIsFallbackHome {
		t.Fatal("无活动会话回退默认家目录时应置位 DirIsFallbackHome")
	}
	if gotOpts.OpenLink != nil {
		t.Fatal("无活动会话回退默认家目录时不应设置 terminal.Options.OpenLink，避免把家目录路径画成可点击链接")
	}
	if HandleTerminalOpenLink(a, h, 1, filepath.Join(homeDir, ".zshrc")) {
		t.Fatal("无活动会话回退默认家目录时 HandleTerminalOpenLink 不应打开家目录路径")
	}

	// 重启恢复场景：即使旧配置里曾把家目录落盘到无会话终端的 Dir，重启后仍必须保持家目录链接守卫。
	ref3 := statewf.PanelTabRef{ID: 3, Kind: "terminal"}
	gotOpts = mygoterm.Options{}
	StartTab(a, h, ref3, homeDir)
	st3 := h.tab(3)
	if st3 == nil || !st3.DirIsFallbackHome {
		t.Fatal("无活动会话且 Dir 等于家目录的重启恢复终端应补标 DirIsFallbackHome")
	}
	if gotOpts.OpenLink != nil {
		t.Fatal("无活动会话且 Dir 等于家目录的重启恢复终端不应开启 OpenLink")
	}

	// 有显式工作目录或活动会话时，应正常开启 OpenLink。
	workDir := t.TempDir()
	ref2 := statewf.PanelTabRef{ID: 2, Kind: "terminal"}
	gotOpts = mygoterm.Options{}
	StartTab(a, h, ref2, workDir)
	st2 := h.tab(2)
	if st2 == nil || st2.DirIsFallbackHome {
		t.Fatal("显式工作目录的终端不应标记 DirIsFallbackHome")
	}
	if gotOpts.OpenLink == nil {
		t.Fatal("存在工作目录的本地终端应启用 OpenLink")
	}
}
