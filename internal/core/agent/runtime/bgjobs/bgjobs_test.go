package bgjobs

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"plume/internal/core/workspace/sandbox"
	"plume/internal/core/workspace/scratch"
)

func TestBashRerouteDirectShortcutAndAdvice(t *testing.T) {
	allTools := func(name string) bool { return true }

	// 1. 无歧义当场改道。
	if sc := TranslateDirectShortcut("cat README.md", false, false, allTools); sc == nil || sc.Tool != "read" || sc.Args["path"] != "README.md" {
		t.Fatalf("cat README.md 应当场改道 read，got=%+v", sc)
	}
	if sc := TranslateDirectShortcut("ls -la src", false, false, allTools); sc == nil || sc.Tool != "ls" || sc.Args["path"] != "src" || sc.Args["all"] != true {
		t.Fatalf("ls -la src 应当场改道 ls，got=%+v", sc)
	}
	if sc := TranslateDirectShortcut("rg -n foo_bar internal", false, false, allTools); sc == nil || sc.Tool != "grep" || sc.Args["pattern"] != "foo_bar" {
		t.Fatalf("rg -n foo_bar internal 应当场改道 grep，got=%+v", sc)
	}
	if sc := TranslateDirectShortcut("cat README.md", true, false, allTools); sc != nil {
		t.Fatalf("带提权 escalate 时不得改道：%v", sc)
	}
	if sc := TranslateDirectShortcut("cat a.txt | head -n 5", false, false, allTools); sc != nil {
		t.Fatalf("含管道元字符不得当场改道：%v", sc)
	}

	// 2. 7 类拦截建议与 cd && 前缀提示。
	adviceCases := []struct {
		cmd    string
		want   string
		wantCD bool
	}{
		{"cat -n main.go", "read", false},
		{"head -n 20 main.go", "read", false},
		{"sed -n '10,40p' main.go", "read", false},
		{"grep -rn foo src", "grep", false},
		{"rg -n -g '*.go' foo src", "grep", false},
		{"find src -name '*.go' -type f", "glob", false},
		{"fd -e go main src", "glob", false},
		{"cd sub && ls -la", "ls", true},
	}
	for _, tc := range adviceCases {
		adv := CheckRerouteAdvice(tc.cmd, false, false, allTools)
		if adv == nil || adv.Tool != tc.want {
			t.Errorf("cmd=%q 期望改道 %q，got=%+v", tc.cmd, tc.want, adv)
			continue
		}
		if tc.wantCD && !strings.Contains(adv.Message, "`cd`") {
			t.Errorf("cmd=%q 应包含 cd 提示，got=%q", tc.cmd, adv.Message)
		}
	}

	// 3. 明确放行的命令（绝不误拦）。
	allowCases := []string{
		"tail -n 50 server.log",
		"grep -c foo main.go",
		"grep -v foo main.go",
		"rg -c foo src",
		"ls -R src",
		"ls -t src",
		"cat -A main.go",
		"fgrep foo main.go",
		"find . -name '*.tmp' -delete",
		"cat a.txt && echo done",
	}
	for _, cmd := range allowCases {
		if adv := CheckRerouteAdvice(cmd, false, false, allTools); adv != nil {
			t.Errorf("应放行命令 %q，却误拦：%v", cmd, adv)
		}
	}
}

func TestExitStatusOutputBufferAndTerminalSentinel(t *testing.T) {
	if interp := InterpretExitStatus("rg pattern src", 1, false); interp.Failed {
		t.Fatalf("rg 退码 1 不应判为失败：%+v", interp)
	}
	if interp := InterpretExitStatus("git diff --quiet", 1, false); interp.Failed {
		t.Fatalf("git diff --quiet 退码 1 不应判为失败：%+v", interp)
	}
	if interp := InterpretExitStatus("echo hi", 137, false); !interp.Failed || !strings.Contains(interp.Meaning, "SIGKILL") {
		t.Fatalf("exit 137 应识别为 SIGKILL：%+v", interp)
	}

	// OutputBuffer 超长单行 + 错误摘录 + 0600 预览边界。
	buf := NewOutputBuffer(1)
	_, _ = buf.Write([]byte("line1\n" + strings.Repeat("x", MaxSingleLineChars+200) + "\n"))
	formatted, trunc := buf.Format(ModelOutputChars)
	if !trunc || !strings.Contains(formatted, "line 2 char_offset=") {
		t.Fatalf("超长单行应截断并带行号/列偏移：%q", formatted)
	}

	// terminal.exec cmd.exe waitForExit 报错与 POSIX 哨兵解析。
	if _, err := BuildTerminalCommand(TerminalShellCmd, "/tmp", "echo hi", nil, true, "tok"); err != ErrCmdExeWaitUnsupported {
		t.Fatalf("cmd.exe waitForExit 必须返回 ErrCmdExeWaitUnsupported，got=%v", err)
	}
	tok := NewExitSentinelToken()
	stmt, err := BuildTerminalCommand(TerminalShellPOSIX, "/tmp", "echo ok", map[string]string{"PLUME_PROJECT_ROOT": "/repo"}, true, tok)
	if err != nil || !strings.HasPrefix(stmt, " ") || !strings.Contains(stmt, "export PLUME_PROJECT_ROOT='/repo'") {
		t.Fatalf("POSIX 终端命令拼装异常：stmt=%q err=%v", stmt, err)
	}
	if code, ok := ParseExitSentinel("hello\x1b[32m\n__PLUME_EXIT_"+tok+"__:42\n", tok); !ok || code != 42 {
		t.Fatalf("退出码哨兵解析失败：code=%d ok=%v", code, ok)
	}
}

func TestManagerBackgroundLifecycleMonitorAndDevServerStanding(t *testing.T) {
	dataDir := t.TempDir()
	wsDir := t.TempDir()
	sm := scratch.NewManager(dataDir)

	deliveredCh := make(chan string, 4)
	mgr := NewManager(sm, func(sessionID, jobID, payload string) {
		deliveredCh <- payload
	}, nil)
	mgr.SetPollWaitInterval(30 * time.Millisecond)
	defer mgr.CloseAll()

	// 1. 后台命令运行、落 0600 日志、含密钥脱敏自动送达。
	snap, err := mgr.Launch(LaunchRequest{
		SessionID:       "sess-1",
		ToolCallID:      "tc-1",
		Kind:            KindCommand,
		Command:         "echo 'hello token=sk-proj-secret12345678901234567890'",
		Description:     "echo secret",
		CWD:             wsDir,
		Policy:          sandbox.Policy{Mode: sandbox.ModeFullAccess, WorkspaceRoot: wsDir},
		TopLevelDeliver: true,
	})
	if err != nil {
		t.Fatalf("启动后台任务失败：%v", err)
	}
	if snap.LogPath == "" {
		t.Fatal("后台任务应落盘 scratch/tool-output 日志")
	}
	if info, err := os.Stat(snap.LogPath); err != nil || info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("tool-output 日志权限应为 0600，got=%v err=%v", info, err)
	}

	// 等待自动送达完成（纯通道等待，零 time.Sleep）。
	var gotPayload string
	select {
	case gotPayload = <-deliveredCh:
	case <-time.After(5 * time.Second):
		t.Fatal("顶层会话后台任务结束后应自动送达")
	}
	if strings.Contains(gotPayload, "sk-proj-secret12345678901234567890") || !strings.Contains(gotPayload, "[secret]") {
		t.Fatalf("后台送达正文必须脱敏密钥：%q", gotPayload)
	}

	// 2. monitor 流式清洗 \r + ANSI 并达到 max_events 后自停。
	if clean := CleanMonitorLine("loading 10%\rloading 100%\x1b[32m done\x1b[0m  "); clean != "loading 100% done" {
		t.Fatalf("monitor 行清洗异常：%q", clean)
	}
	monDone := make(chan string, 2)
	monMgr := NewManager(sm, func(_, _, payload string) {
		monDone <- payload
	}, nil)
	defer monMgr.CloseAll()
	_, err = monMgr.Launch(LaunchRequest{
		SessionID:       "sess-mon",
		ToolCallID:      "tc-mon",
		Kind:            KindMonitor,
		Command:         "printf 'ev1\\nev2\\nev3\\n'; sleep 30",
		Description:     "watch events",
		CWD:             wsDir,
		Policy:          sandbox.Policy{Mode: sandbox.ModeFullAccess, WorkspaceRoot: wsDir},
		TopLevelDeliver: true,
		MaxEvents:       2,
		IdleTimeout:     5 * time.Second,
		GatherDelay:     20 * time.Millisecond,
		MinInterval:     40 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("启动 monitor 失败：%v", err)
	}
	select {
	case p := <-monDone:
		if !strings.Contains(p, "[Monitor stopped:") {
			t.Fatalf("monitor 触及 max_events 应自停并带停止说明：%q", p)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("等待 monitor 触及 max_events 自停超时")
	}

	// 3. Dev Server 输出本机 URL 自动标记 standing（PendingCount == 0 不挡闲置）。
	var d ServingDetector
	if !d.Feed("  Local:   \x1b[36mhttp://localhost:5173/app\x1b[0m\n") {
		t.Fatal("应识别带 ANSI 颜色的 localhost URL")
	}
	if urls := d.URLs(); len(urls) != 1 || urls[0].Port != 5173 {
		t.Fatalf("识别 URL 异常：%+v", urls)
	}

	// 4. 按需零 cgo 端口发现：起一个真实本机监听，确认 DiscoverEndpoints 对自身进程发现成功。
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) })}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()
	listenPort := ln.Addr().(*net.TCPAddr).Port

	eps := DiscoverEndpoints(context.Background(), []JobSnapshot{
		{ID: "self-job", PID: os.Getpid()},
	})
	foundSelfPort := false
	for _, ep := range eps["self-job"] {
		if ep.Port == listenPort && ep.IsHTTP {
			foundSelfPort = true
			break
		}
	}
	if !foundSelfPort {
		t.Fatalf("零 cgo 端口发现应检测到当前进程监听的端口 %d，got=%+v", listenPort, eps)
	}
	_ = filepath.Clean(dataDir)
}

func TestManagerCloseAllWaitsForDoneAndSoftStopEscalates(t *testing.T) {
	t.Setenv("TERM_PROGRAM", "plume-test")
	wsDir := t.TempDir()
	sm := scratch.NewManager(t.TempDir())

	// 1. CloseAll 必须在返回前等待有限宽限 <-doneCh 完成子进程清理与日志文件关闭。
	closeMgr := NewManager(sm, nil, nil)
	snap1, err := closeMgr.Launch(LaunchRequest{
		SessionID: "sess-close",
		Kind:      KindCommand,
		Command:   "sleep 30",
		CWD:       wsDir,
		Policy:    sandbox.Policy{Mode: sandbox.ModeFullAccess, WorkspaceRoot: wsDir},
	})
	if err != nil {
		t.Fatalf("Launch sleep: %v", err)
	}
	closeMgr.mu.Lock()
	entry1 := closeMgr.jobs[snap1.ID]
	closeMgr.mu.Unlock()

	closeMgr.CloseAll()
	select {
	case <-entry1.doneCh:
	default:
		t.Fatal("CloseAll returned before background job doneCh closed")
	}
	if fin := entry1.snapshot(); fin.FinishedAt == nil || fin.Status != StatusStopped {
		t.Fatalf("CloseAll should leave job stopped and finished, got %+v", fin)
	}

	// 2. Unix 下屏蔽 SIGTERM 的后台任务经软停 Kill(id, false) 超时后必须自动升级 SIGKILL 并结束。
	if runtime.GOOS != "windows" {
		escMgr := NewManager(sm, nil, nil)
		escMgr.SetSoftStopGrace(120 * time.Millisecond)
		defer escMgr.CloseAll()

		snap2, err := escMgr.Launch(LaunchRequest{
			SessionID: "sess-softstop",
			Kind:      KindCommand,
			Command:   `trap '' TERM; printf 'ready\n'; sleep 60`,
			CWD:       wsDir,
			Policy:    sandbox.Policy{Mode: sandbox.ModeFullAccess, WorkspaceRoot: wsDir},
		})
		if err != nil {
			t.Fatalf("Launch trap TERM: %v", err)
		}
		escMgr.mu.Lock()
		entry2 := escMgr.jobs[snap2.ID]
		escMgr.mu.Unlock()

		// 通道等待子进程输出 ready 确保 trap 已就位（零 time.Sleep）。
		readyDeadline := time.NewTimer(5 * time.Second)
		defer readyDeadline.Stop()
		for {
			entry2.mu.Lock()
			hasReady := entry2.allBuf.TotalChars() > 0
			entry2.mu.Unlock()
			if hasReady {
				break
			}
			select {
			case <-entry2.wakeCh:
			case <-entry2.doneCh:
				t.Fatal("trap TERM process exited unexpectedly before soft stop")
			case <-readyDeadline.C:
				t.Fatal("timed out waiting for trap TERM process ready output")
			}
		}

		if err := escMgr.Kill(snap2.ID, false); err != nil {
			t.Fatalf("soft Kill failed: %v", err)
		}
		if st := entry2.snapshot().Status; st != StatusStopping && st != StatusStopped {
			t.Fatalf("expected StatusStopping/StatusStopped after soft Kill, got %q", st)
		}

		select {
		case <-entry2.doneCh:
		case <-time.After(3 * time.Second):
			t.Fatal("soft stop did not auto-escalate to SIGKILL within grace period")
		}
		if fin := entry2.snapshot(); fin.Status != StatusStopped || fin.FinishedAt == nil {
			t.Fatalf("expected job stopped after escalation, got %+v", fin)
		}
	}
}

func TestManagerNoopSessionOpsSkipNotifyChanged(t *testing.T) {
	notified := 0
	mgr := NewManager(nil, nil, func(string) { notified++ })
	mgr.StopSession("empty-sess")
	mgr.CancelCalls("empty-sess", map[string]bool{"call-1": true})
	mgr.TerminateSession("empty-sess")
	if notified != 0 {
		t.Fatalf("无匹配任务的会话清理不应触发多余 onChanged 回调，got=%d", notified)
	}
}

// TestLastOutputLine 看最新一行怎么取：去掉颜色控制符，\r 覆盖的进度取最后一次，空行和只剩控制符的行跳过；
// 日志超过末尾那一段时从下一整行算起。
func TestLastOutputLine(t *testing.T) {
	cases := map[string]string{
		"":                                  "",
		"\n\n":                              "",
		"vite building\n":                   "vite building",
		"a\n\x1b[32m✓\x1b[0m 128 modules\n": "✓ 128 modules",
		"a\nindex.js 42 kB\rindex.js 142 kB\n\n   \n\x1b[0m\n": "index.js 142 kB",
		"done\nDownloading 10%\rDownloading 30%":               "Downloading 30%",
	}
	for in, want := range cases {
		if got := LastOutputLine(in); got != want {
			t.Fatalf("LastOutputLine(%q) = %q，应为 %q", in, got, want)
		}
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "job.log")
	big := strings.Repeat("x", lastLineBytes) + "\nfirst full line\nlast line\n"
	if err := os.WriteFile(path, []byte(big), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadLastLine(path, dir); err != nil || got != "last line" {
		t.Fatalf("ReadLastLine = %q, %v，应读到最后一行", got, err)
	}
	if _, err := ReadLastLine(filepath.Join(t.TempDir(), "other.log"), dir); err == nil {
		t.Fatal("临时目录以外的日志不该读")
	}
}

func TestOutputBufferUTF8RollingTailBoundariesAndErrorExcerpt(t *testing.T) {
	buf := NewOutputBuffer(1)
	// 写入超过 MemoryKeepChars（200K）的多字节中文与错误行，验证冻结切分与滚动淘汰均保持 UTF-8 合法且保留错误摘录。
	line := strings.Repeat("中", 40) + "\n"
	for i := range 3000 {
		if i == 2600 {
			_, _ = buf.Write([]byte("before context line\nFATAL: database checksum mismatch\nafter context line\n"))
			continue
		}
		_, _ = buf.Write([]byte(line))
	}
	for range 3500 {
		_, _ = buf.Write([]byte(line))
	}
	out, truncated := buf.Format(ModelOutputChars)
	if !truncated {
		t.Fatal("超长多字节输出必须标记 truncated")
	}
	if !utf8.ValidString(out) {
		t.Fatal("滚动尾窗切分后输出必须保持合法 UTF-8")
	}
	if !strings.Contains(out, "FATAL: database checksum mismatch") || !strings.Contains(out, "before context line") {
		t.Fatalf("中段错误及上下文未保留：%q", out)
	}
}

func TestManagerOnDoneOrderReentryAndLaunchFailureSkip(t *testing.T) {
	wsDir := t.TempDir()
	sm := scratch.NewManager(t.TempDir())
	mgr := NewManager(sm, nil, nil)
	mgr.SetPollWaitInterval(0)
	defer mgr.CloseAll()

	// 1. Launch 成功运行结束后：OnDone 必须在释放 entry.mu 后、关闭 doneCh 紧前无锁触发一次。
	var launchCalls atomic.Int32
	var sawFinishedInCallback atomic.Bool
	snap, err := mgr.Launch(LaunchRequest{
		SessionID: "sess-ondone",
		Kind:      KindCommand,
		Command:   "echo ok",
		CWD:       wsDir,
		Policy:    sandbox.Policy{Mode: sandbox.ModeFullAccess, WorkspaceRoot: wsDir},
		OnDone: func() {
			launchCalls.Add(1)
			// 回调内可安全重入 Manager/entry 读快照，验证未持 entry.mu。
			for _, item := range mgr.List("sess-ondone") {
				if item.FinishedAt != nil {
					sawFinishedInCallback.Store(true)
				}
			}
		},
	})
	if err != nil {
		t.Fatalf("Launch 失败：%v", err)
	}
	mgr.mu.Lock()
	entry := mgr.jobs[snap.ID]
	mgr.mu.Unlock()

	select {
	case <-entry.doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("等待 Launch 任务结束超时")
	}
	if got := launchCalls.Load(); got != 1 {
		t.Fatalf("doneCh 关闭时 OnDone 必须已恰好执行 1 次，got=%d", got)
	}
	if !sawFinishedInCallback.Load() {
		t.Fatal("OnDone 触发时任务终态字段应已提交并可读")
	}

	// 2. Adopt 接管任务结束后同样必须在关闭 doneCh 紧前无锁触发一次 OnDone。
	runCtx, cancel := context.WithCancel(context.Background())
	prep, err := sandbox.PrepareCommand(runCtx, sandbox.Policy{Mode: sandbox.ModeFullAccess, WorkspaceRoot: wsDir}, "echo adopted", wsDir)
	if err != nil {
		cancel()
		t.Fatalf("PrepareCommand 失败：%v", err)
	}
	pr, pw := io.Pipe()
	prep.Cmd.Stdout = pw
	prep.Cmd.Stderr = pw
	proc, err := prep.Start()
	if err != nil {
		_ = pw.Close()
		_ = pr.Close()
		cancel()
		t.Fatalf("Start 失败：%v", err)
	}
	var adoptCalls atomic.Int32
	adoptSnap := mgr.Adopt(LaunchRequest{
		SessionID: "sess-adopt",
		Kind:      KindCommand,
		Command:   "echo adopted",
		CWD:       wsDir,
		Policy:    sandbox.Policy{Mode: sandbox.ModeFullAccess, WorkspaceRoot: wsDir},
		OnDone: func() {
			adoptCalls.Add(1)
			_ = mgr.List("sess-adopt")
		},
	}, proc, cancel, "", nil, NewOutputBuffer(1), pr, pw)
	mgr.mu.Lock()
	adoptEntry := mgr.jobs[adoptSnap.ID]
	mgr.mu.Unlock()

	select {
	case <-adoptEntry.doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("等待 Adopt 任务结束超时")
	}
	if got := adoptCalls.Load(); got != 1 {
		t.Fatalf("Adopt 任务 doneCh 关闭时 OnDone 必须已恰好执行 1 次，got=%d", got)
	}

	// 3. Launch 启动失败时不得触发 OnDone，交由调用方自行释放。
	var failedCalls atomic.Int32
	outsideDir := t.TempDir()
	_, err = mgr.Launch(LaunchRequest{
		SessionID: "sess-launch-fail",
		Kind:      KindCommand,
		Command:   "echo fail",
		CWD:       outsideDir,
		Policy: sandbox.Policy{
			Mode:              sandbox.ModeFullAccess,
			ChatWorkspace:     true,
			ChatWorkspaceRoot: wsDir,
			DataDir:           wsDir,
		},
		OnDone: func() {
			failedCalls.Add(1)
		},
	})
	if err == nil {
		t.Fatal("越界 ChatWorkspace 启动 Launch 应返回错误")
	}
	if got := failedCalls.Load(); got != 0 {
		t.Fatalf("Launch 启动失败时不应执行 OnDone，got=%d", got)
	}
}

func TestReadFullLogHeadInvalidUTF8BoundedTime(t *testing.T) {
	dir := t.TempDir()

	// 1. 2 MiB 日志前部含非法 UTF-8 字节 0xFF，且 2 MiB 截断点恰切在 3 字节中文字符“中”（E4 B8 AD）中间。
	// 旧循环逐字节调 utf8.Valid 会退化为 O(N^2) 主线程卡死；新实现仅在截断点最多回退 3 字节，毫秒级完成。
	badPath := filepath.Join(dir, "invalid-utf8.log")
	payload := make([]byte, FullOutputViewBytes+64)
	for i := range payload {
		payload[i] = 'a'
	}
	payload[0] = 0xFF
	payload[128] = 0xFE
	// 在 FullOutputViewBytes 边界放置 3 字节中文“中”使截断点保留前 2 字节（E4 B8）。
	payload[FullOutputViewBytes-2] = 0xE4
	payload[FullOutputViewBytes-1] = 0xB8
	payload[FullOutputViewBytes] = 0xAD
	if err := os.WriteFile(badPath, payload, 0o600); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	text, truncated, err := ReadFullLogHead(badPath, dir)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("ReadFullLogHead 失败：%v", err)
	}
	if !truncated {
		t.Fatal("超过 2 MiB 日志应标记 truncated=true")
	}
	if len(text) != FullOutputViewBytes-2 {
		t.Fatalf("应仅裁掉截断点末尾 2 字节未闭合 UTF-8 前缀，got len=%d want=%d", len(text), FullOutputViewBytes-2)
	}
	if text[0] != 0xFF {
		t.Fatalf("不应破坏前部已读内容，got byte0=0x%x", text[0])
	}
	if elapsed > 2*time.Second {
		t.Fatalf("2 MiB 含非法 UTF-8 日志 ReadFullLogHead 耗时过长（疑似 O(N^2) 退化）：%v", elapsed)
	}

	// 2. 合法 UTF-8 日志被切在 4 字节 emoji 中间时，裁剪后必须整体为合法 UTF-8。
	validPath := filepath.Join(dir, "valid-utf8.log")
	validBuf := make([]byte, FullOutputViewBytes+16)
	for i := range validBuf {
		validBuf[i] = 'x'
	}
	copy(validBuf[FullOutputViewBytes-3:FullOutputViewBytes+1], []byte{0xF0, 0x9F, 0x98, 0x80})
	if err := os.WriteFile(validPath, validBuf, 0o600); err != nil {
		t.Fatal(err)
	}
	vText, vTrunc, err := ReadFullLogHead(validPath, dir)
	if err != nil || !vTrunc {
		t.Fatalf("合法 UTF-8 截断读取异常：trunc=%v err=%v", vTrunc, err)
	}
	if len(vText) != FullOutputViewBytes-3 || !utf8.ValidString(vText) {
		t.Fatalf("4 字节 emoji 被截断后应回退 3 字节并保持合法 UTF-8：len=%d valid=%v", len(vText), utf8.ValidString(vText))
	}
}
