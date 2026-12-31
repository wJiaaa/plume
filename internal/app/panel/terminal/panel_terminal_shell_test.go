// panel_terminal_shell_test.go 覆盖单点 Shell 解析、分方言安全转义、CleanShellCommand 状态机、
// 绝对/相对路径链接解析与异步后缀检索、以及主窗空闲复用与忙碌/弹出窗隔离行为。
package terminal

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	mygoterm "github.com/egoist/mygo/plugins/terminal"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/workspace/project"
)

func TestResolveTerminalFileLinkAbsoluteUnblockedAndUniqueSuffixFallback(t *testing.T) {
	dataDir := t.TempDir()
	root := t.TempDir()

	// 1. 绝对路径即使落在 DataDir 或命中 .env 规则，终端 ⌘+点击也允许只读直开本机存在文件。
	dataFile := filepath.Join(dataDir, "settings.json")
	if err := os.WriteFile(dataFile, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	envFile := filepath.Join(root, ".env")
	if err := os.WriteFile(envFile, []byte("FOO=bar\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 2. 相对路径直接拼接不存在时，回退受限深度路径结尾唯一匹配。
	deepFile := filepath.Join(root, "packages", "web", "src", "components", "Button.tsx")
	if err := os.MkdirAll(filepath.Dir(deepFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(deepFile, []byte("export {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// 同名不唯一文件：应拒绝模糊匹配。
	dupA := filepath.Join(root, "a", "dup.go")
	dupB := filepath.Join(root, "b", "dup.go")
	for _, p := range []string{dupA, dupB} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("package x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// 段边界保护：myButton.tsx 不应被 Button.tsx 误命中。
	segFile := filepath.Join(root, "src", "superwidget.go")
	if err := os.MkdirAll(filepath.Dir(segFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(segFile, []byte("package src\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	proj := project.Project{ID: "p1", Name: "P1", Path: root}
	a := &state.App{
		DataDir: dataDir,
	}
	a.ReplaceProjects([]project.Project{proj})
	a.Prefs.SetSelectedProjectID(proj.ID)
	h := &Host{
		tabs: map[int]*TabState{
			1: {ID: 1, Dir: root},
		},
	}

	if got, line, ok := ResolveTerminalFileLink(a, h, 1, dataFile+":3"); !ok || got != filepath.Clean(dataFile) || line != 3 {
		t.Fatalf("终端 ⌘ 点 DataDir 绝对路径应放行直开：ok=%v got=%q line=%d", ok, got, line)
	}
	if got, _, ok := ResolveTerminalFileLink(a, h, 1, envFile); !ok || got != filepath.Clean(envFile) {
		t.Fatalf("终端 ⌘ 点 .env 绝对路径应放行直开：ok=%v got=%q", ok, got)
	}
	if _, _, ok := ResolveTerminalFileLink(a, h, 1, "/dev/null"); ok {
		t.Fatal("/dev/null 等系统设备伪路径仍应被安全校验阻断")
	}

	gotDeep, lineDeep, ok := ResolveTerminalFileLink(a, h, 1, "components/Button.tsx:42")
	if !ok || gotDeep != filepath.Clean(deepFile) || lineDeep != 42 {
		t.Fatalf("相对路径直拼不存在时应命中唯一结尾匹配：ok=%v got=%q line=%d", ok, gotDeep, lineDeep)
	}
	if _, _, ok := ResolveTerminalFileLink(a, h, 1, "dup.go:1"); ok {
		t.Fatal("存在多个同名结尾候选时不唯一，应返回 ok=false")
	}
	if _, _, ok := ResolveTerminalFileLink(a, h, 1, "widget.go"); ok {
		t.Fatal("结尾匹配必须遵守路径段边界，widget.go 不应误命中 superwidget.go")
	}
}

func TestResolveTerminalShellPriorityAndFailClosedQuoting(t *testing.T) {
	// 1. cmd.exe fail-closed 转义：拒控制符、双引号与双百分号，保留合法含空格/单百分号路径。
	if got := bgjobs.QuoteTerminalPaths(bgjobs.TerminalShellCmd, []string{
		`C:\Users\my app\a.txt`,
		`C:\b"c.txt`,
		`C:\tmp\%PATH%\x.txt`,
		"C:\\tmp\\a\ncalc.exe",
		`C:\tmp\100% done.txt`,
	}); got != `"C:\Users\my app\a.txt" "C:\tmp\100% done.txt" ` {
		t.Fatalf("cmd fail-closed 转义不符：got=%q", got)
	}
	if got := bgjobs.QuoteTerminalPaths(bgjobs.TerminalShellPowerShell, []string{`C:\Users\o'neil\file 1.txt`}); got != `'C:\Users\o''neil\file 1.txt' ` {
		t.Fatalf("powershell 单引号转义不符：got=%q", got)
	}
	if got := bgjobs.QuoteTerminalPaths(bgjobs.TerminalShellPOSIX, []string{"/tmp/simple.txt", "/tmp/my file's (1).md"}); got != `/tmp/simple.txt '/tmp/my file'\''s (1).md' ` {
		t.Fatalf("posix 单引号转义不符：got=%q", got)
	}
	if got := bgjobs.QuoteTerminalPaths(bgjobs.TerminalShellCmd, []string{"", "   "}); got != "" {
		t.Fatalf("空路径切片应返回空串，got=%q", got)
	}

	// 2. resolveTerminalShellWith 优先级：Windows 对齐 MyGo（偏好 -> PLUME_SHELL -> pwsh -> powershell -> cmd），绝不让 COMSPEC 反压 PowerShell。
	winEnv := func(vals map[string]string) func(string) string {
		return func(k string) string { return vals[k] }
	}
	lookFrom := func(found map[string]string) func(string) (string, error) {
		return func(name string) (string, error) {
			if p, ok := found[name]; ok {
				return p, nil
			}
			return "", errors.New("not found")
		}
	}

	// 标准 Windows 零配置（COMSPEC=cmd.exe，同时存在 pwsh.exe 与 powershell.exe）必须命中 pwsh。
	gotWinPwsh := resolveTerminalShellWith("", "windows", winEnv(map[string]string{
		"COMSPEC": `C:\Windows\System32\cmd.exe`,
	}), lookFrom(map[string]string{
		"pwsh.exe":       `C:\Program Files\PowerShell\7\pwsh.exe`,
		"powershell.exe": `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`,
		"cmd.exe":        `C:\Windows\System32\cmd.exe`,
	}))
	if gotWinPwsh.Dialect != bgjobs.TerminalShellPowerShell || len(gotWinPwsh.Command) != 1 || gotWinPwsh.Command[0] != `C:\Program Files\PowerShell\7\pwsh.exe` {
		t.Fatalf("Windows 零配置应优先 pwsh 而非 COMSPEC：%+v", gotWinPwsh)
	}

	// 无 pwsh 但有 Windows PowerShell 时仍必须命中 powershell 而非 COMSPEC。
	gotWinPS := resolveTerminalShellWith("", "windows", winEnv(map[string]string{
		"COMSPEC": `C:\Windows\System32\cmd.exe`,
	}), lookFrom(map[string]string{
		"powershell.exe": `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`,
		"cmd.exe":        `C:\Windows\System32\cmd.exe`,
	}))
	if gotWinPS.Dialect != bgjobs.TerminalShellPowerShell || len(gotWinPS.Command) != 1 || gotWinPS.Command[0] != `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe` {
		t.Fatalf("Windows 缺 pwsh 时应优先 powershell 而非 COMSPEC：%+v", gotWinPS)
	}

	// 仅在 pwsh 与 powershell 均不可用时回退 COMSPEC / cmd.exe。
	gotWinCmd := resolveTerminalShellWith("", "windows", winEnv(map[string]string{
		"COMSPEC": `C:\Windows\System32\cmd.exe`,
	}), lookFrom(map[string]string{
		`C:\Windows\System32\cmd.exe`: `C:\Windows\System32\cmd.exe`,
	}))
	if gotWinCmd.Dialect != bgjobs.TerminalShellCmd || len(gotWinCmd.Command) != 1 || gotWinCmd.Command[0] != `C:\Windows\System32\cmd.exe` {
		t.Fatalf("Windows 无 PowerShell 时应回退 cmd.exe：%+v", gotWinCmd)
	}

	// 偏好 Shell 优先级高于 PLUME_SHELL，PLUME_SHELL 高于平台默认。
	gotPref := resolveTerminalShellWith("/opt/homebrew/bin/fish", "darwin", winEnv(map[string]string{
		"PLUME_SHELL": "/bin/bash",
		"SHELL":       "/bin/zsh",
	}), nil)
	if gotPref.Dialect != bgjobs.TerminalShellFish || len(gotPref.Command) != 2 || gotPref.Command[0] != "/opt/homebrew/bin/fish" || gotPref.Command[1] != "-l" {
		t.Fatalf("偏好 Shell 应最高优先并以登录模式启动：%+v", gotPref)
	}
	gotPlumeEnv := resolveTerminalShellWith("", "windows", winEnv(map[string]string{
		"PLUME_SHELL": `C:\Program Files\Git\bin\bash.exe`,
		"COMSPEC":     `C:\Windows\System32\cmd.exe`,
	}), nil)
	if gotPlumeEnv.Dialect != bgjobs.TerminalShellPOSIX || len(gotPlumeEnv.Command) != 1 || gotPlumeEnv.Command[0] != `C:\Program Files\Git\bin\bash.exe` {
		t.Fatalf("PLUME_SHELL 应高于平台默认：%+v", gotPlumeEnv)
	}
}

func TestCleanShellCommandPreservesHeredocQuotesAndContinuations(t *testing.T) {
	// 1. heredoc 正文中的空行、缩进、# 注释与 $ 前缀必须原样保留。
	heredocInput := "# 顶层注释\n$ cat <<'EOF' > script.sh\n#!/bin/bash\n# heredoc comment\n\n  $ keep indented prompt\nEOF\n$ echo done\n"
	wantHeredoc := "cat <<'EOF' > script.sh\n#!/bin/bash\n# heredoc comment\n\n  $ keep indented prompt\nEOF\necho done"
	if got := CleanShellCommand(heredocInput); got != wantHeredoc {
		t.Fatalf("heredoc 清理破坏了正文：\ngot:\n%q\nwant:\n%q", got, wantHeredoc)
	}

	// 2. <<-EOF 容忍制表符缩进结束标记，<<< here-string 不误触发 heredoc。
	tabHeredoc := "cat <<-END\n\t# keep\n\tEND\n# drop comment\ncat <<< 'hello'\n"
	wantTab := "cat <<-END\n\t# keep\n\tEND\ncat <<< 'hello'"
	if got := CleanShellCommand(tabHeredoc); got != wantTab {
		t.Fatalf("<<- heredoc 或 <<< here-string 解析异常：\ngot:\n%q\nwant:\n%q", got, wantTab)
	}

	// 3. 多行引号与反斜杠续行原样保留内部内容，行内 # 注释中的撇号不误开引号。
	multiInput := "$ echo ok # don't open quote\n# 丢弃顶层注释\n$ curl -s \\\n  -H \"X-Test: 1\" \\\n  https://example.com\npython3 -c \"\n# keep inside double quote\nprint('hi')\n\"\n"
	wantMulti := "echo ok # don't open quote\ncurl -s \\\n  -H \"X-Test: 1\" \\\n  https://example.com\npython3 -c \"\n# keep inside double quote\nprint('hi')\n\""
	if got := CleanShellCommand(multiInput); got != wantMulti {
		t.Fatalf("多行引号或反斜杠续行清理异常：\ngot:\n%q\nwant:\n%q", got, wantMulti)
	}
}

func TestTerminalOpenLinkUsesPopoutOwnerSessionID(t *testing.T) {
	var gotURL, gotSID string
	var gotForceExt bool

	a := &state.App{CurrentID: "sess-main"}
	a.MainWindow().ShiftHeld = true
	h := &Host{
		Deps: Deps{
			OpenURL: func(rawURL, sessionID string, forceExternal bool) error {
				gotURL, gotSID, gotForceExt = rawURL, sessionID, forceExternal
				return nil
			},
		},
		tabs: map[int]*TabState{
			31: {
				ID: 31,
				Owner: statewf.PanelOwnerKey{
					WindowID:  state.PanelWindowID(1),
					SessionID: "sess-popout-term",
				},
			},
		},
	}

	if !HandleTerminalOpenLink(a, h, 31, "https://plume.dev/docs") {
		t.Fatal("HandleTerminalOpenLink 应消费合法 https 链接")
	}
	if gotURL != "https://plume.dev/docs" || gotSID != "sess-popout-term" || !gotForceExt {
		t.Fatalf("弹出终端窗跳转外链必须优先传 Owner.SessionID 与 ShiftHeld：url=%q sid=%q forceExt=%v", gotURL, gotSID, gotForceExt)
	}
}

func TestTerminalOpenLinkRunsSuffixFallbackOffMainThreadAndCancelsOnDispose(t *testing.T) {
	root := t.TempDir()
	deepFile := filepath.Join(root, "packages", "web", "src", "Widget.tsx")
	if err := os.MkdirAll(filepath.Dir(deepFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(deepFile, []byte("export {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	uiQueue := make(chan func(), 16)
	a := &state.App{
		RT:        state.NewRuntime(state.RuntimeOptions{Dispatch: func(fn func()) { uiQueue <- fn }}),
		CurrentID: "s1",
	}
	t.Cleanup(func() { a.RT.Close(time.Second, nil, nil) })

	openedCh := make(chan struct {
		path string
		line int
	}, 4)
	h := &Host{
		Deps: Deps{
			OpenFilePreviewAtLine: func(filePath string, line int) {
				openedCh <- struct {
					path string
					line int
				}{path: filePath, line: line}
			},
		},
		tabs: map[int]*TabState{
			1: {ID: 1, Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "s1"}, Dir: root},
		},
	}

	// 1. 相对后缀匹配应异步执行并在回主线程后打开文件预览，主线程不阻塞直返。
	if !HandleTerminalOpenLink(a, h, 1, "src/Widget.tsx:19") {
		t.Fatal("相对路径后缀匹配应交由后台异步检索并返回 true")
	}
	select {
	case fn := <-uiQueue:
		fn()
	case <-time.After(3 * time.Second):
		t.Fatal("等待后台后缀检索回主线程超时")
	}
	select {
	case got := <-openedCh:
		if got.path != filepath.Clean(deepFile) || got.line != 19 {
			t.Fatalf("后台后缀检索打开结果异常：%+v want=(%q, 19)", got, deepFile)
		}
	default:
		t.Fatal("回主线程后应回调 OpenFilePreviewAtLine")
	}

	// 2. 在后台检索结果排入 UI 队列后立即 Dispose，迟到闭包必须被世代号拦截不误开预览。
	if !HandleTerminalOpenLink(a, h, 1, "src/Widget.tsx:25") {
		t.Fatal("二次后缀检索应启动")
	}
	var pending func()
	select {
	case pending = <-uiQueue:
	case <-time.After(3 * time.Second):
		t.Fatal("等待二次检索入队超时")
	}
	NewLeaf(a, h).Dispose(1)
	pending()
	select {
	case stale := <-openedCh:
		t.Fatalf("Dispose 后过期的后缀检索闭包不应误开文件预览：%+v", stale)
	default:
	}
}

func TestOpenInDirReusesIdleDockedTerminalAndSkipsBusyOrPopout(t *testing.T) {
	if got, err := bgjobs.FormatTerminalCDCommand(bgjobs.TerminalShellPOSIX, `/tmp/my dir's/app`); err != nil || got != `cd -- '/tmp/my dir'\''s/app'` {
		t.Fatalf("POSIX cd 转义不符：got=%q err=%v", got, err)
	}
	if got, err := bgjobs.FormatTerminalCDCommand(bgjobs.TerminalShellPowerShell, `C:\Users\o'neil\proj`); err != nil || got != `Set-Location -LiteralPath 'C:\Users\o''neil\proj'` {
		t.Fatalf("PowerShell cd 转义不符：got=%q err=%v", got, err)
	}
	if got, err := bgjobs.FormatTerminalCDCommand(bgjobs.TerminalShellCmd, `C:\work\my app`); err != nil || got != `cd /d "C:\work\my app"` {
		t.Fatalf("cmd cd 转义不符：got=%q err=%v", got, err)
	}

	var sentState *TabState
	var sentCmd string
	origSend := sendTerminalCD
	sendTerminalCD = func(st *TabState, cmdline string) bool {
		sentState = st
		sentCmd = cmdline
		return true
	}
	defer func() { sendTerminalCD = origSend }()

	targetDir := t.TempDir()
	a := &state.App{CurrentID: "s1"}
	frame := newFakePanelFrame(func() string { return a.CurrentID })
	startedCount := 0
	h := frame.bindHost(&Host{
		Deps: Deps{
			NewTerminal: func(opts mygoterm.Options) (*mygoterm.Terminal, error) {
				startedCount++
				return nil, os.ErrInvalid
			},
		},
	})
	existing := &TabState{
		ID:      10,
		Number:  1,
		Owner:   statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "s1"},
		Dialect: bgjobs.TerminalShellPowerShell,
		Dir:     "/tmp",
		Term:    &mygoterm.Terminal{},
	}
	h.tabs = map[int]*TabState{10: existing}
	frame.session("s1").tabIDs = []int{10}

	// 1. 主窗空闲终端：应复用并按固化 Dialect（PowerShell）发送 cd。
	OpenInDir(a, h, targetDir)
	wantPSCD, _ := bgjobs.FormatTerminalCDCommand(bgjobs.TerminalShellPowerShell, targetDir)
	if startedCount != 0 || len(frame.session("s1").tabIDs) != 1 {
		t.Fatalf("主窗空闲终端应被复用：started=%d tabs=%v", startedCount, frame.session("s1").tabIDs)
	}
	if sentState != existing || sentCmd != wantPSCD {
		t.Fatalf("复用终端应按固化 PowerShell 方言发送安全 cd：st=%v cmd=%q want=%q", sentState, sentCmd, wantPSCD)
	}

	// 2. 正在运行前台程序（标题 node / 或 OSC 133 Running / 或备用屏）时绝不复用，必须新建。
	existing.Title = "node"
	sentCmd = ""
	OpenInDir(a, h, targetDir)
	if startedCount != 1 || sentCmd != "" {
		t.Fatalf("忙碌终端绝不可被 OpenInDir 复用灌入 stdin：started=%d sentCmd=%q", startedCount, sentCmd)
	}

	// 3. 弹出独立副窗的空闲终端绝不可被复用，必须新建主窗终端。
	existing.Title = ""
	existing.Owner = statewf.PanelOwnerKey{WindowID: state.PanelWindowID(2), SessionID: "s1"}
	sentCmd = ""
	OpenInDir(a, h, targetDir)
	if startedCount != 2 || sentCmd != "" {
		t.Fatalf("已弹出副窗终端绝不可被 OpenInDir 复用：started=%d sentCmd=%q", startedCount, sentCmd)
	}

	// 4. 切回主窗但已退出时同样回落新建终端标签。
	existing.Owner = statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "s1"}
	existing.Exited = true
	sentCmd = ""
	OpenInDir(a, h, targetDir)
	if startedCount != 3 || sentCmd != "" {
		t.Fatalf("已退出终端应新建终端标签：started=%d sentCmd=%q", startedCount, sentCmd)
	}
}
