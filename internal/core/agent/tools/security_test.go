package tools

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"os/exec"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/sandbox"
	"plume/internal/plugin/harness"
)

// singleToolModel 首步发出指定工具调用，第二步结束对话，用于端到端验证审批请求字段。
type singleToolModel struct {
	step  atomic.Int32
	name  string
	input json.RawMessage
}

func (m *singleToolModel) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return m.StreamWithOptions(ctx, history, llm.StreamOptions{}, llm.StreamCallbacks{OnText: onText})
}

func (m *singleToolModel) StreamWithOptions(_ context.Context, _ []llm.Message, _ llm.StreamOptions, _ llm.StreamCallbacks) (llm.Message, error) {
	if m.step.Add(1) == 1 {
		return llm.Message{
			Role:       llm.RoleAssistant,
			Content:    []llm.Content{{Type: "tool_use", ID: "call-1", Name: m.name, Input: m.input}},
			StopReason: llm.StopToolUse,
		}, nil
	}
	return llm.Message{
		Role:       llm.RoleAssistant,
		Content:    []llm.Content{{Type: "text", Text: "done"}},
		StopReason: llm.StopDone,
	}, nil
}

func TestEditChecksReadApprovalBeforeReadingSensitiveFile(t *testing.T) {
	ws := t.TempDir()
	dataDir := t.TempDir()
	secretFile := filepath.Join(dataDir, "credentials.json")
	if err := os.WriteFile(secretFile, []byte("TOP_SECRET_VALUE\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// approver 为 nil 时，任何需审批的读/写都会返回 denied。
	tc := &agent.ToolContext{
		SessionID:  "s-edit",
		Scope:      workspace.Scope{CWD: ws, DataDir: dataDir},
		Permission: agent.PermissionAuto,
	}
	in, _ := json.Marshal(map[string]any{
		"path":       secretFile,
		"old_string": "DOES_NOT_EXIST",
		"new_string": "hacked",
	})
	out := (editTool{}).Execute(context.Background(), tc, in)
	if !out.IsError || out.Status != "denied" {
		t.Fatalf("未审批前 edit 必须被读审批拒绝而非暴露匹配结果，实际：%+v", out)
	}
	if strings.Contains(out.Content, "未找到") {
		t.Fatalf("拒绝审批前不应泄露文件内容匹配结果：%s", out.Content)
	}
}

func TestWriteAtomicPreservesPermAndResistsTmpSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX 文件权限与符号链接测试跳过 Windows")
	}
	ws := t.TempDir()
	outside := t.TempDir()
	decoy := filepath.Join(outside, "decoy.txt")
	if err := os.WriteFile(decoy, []byte("original-decoy"), 0o644); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(ws, "run.sh")
	if err := os.WriteFile(target, []byte("#!/bin/sh\necho old\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// 预先放置旧固定临时名软链，验证原子写入不会跟随它覆写外部诱饵文件。
	if err := os.Symlink(decoy, target+".plume.tmp"); err != nil {
		t.Fatal(err)
	}

	tc := &agent.ToolContext{
		SessionID:  "s-write",
		Scope:      workspace.Scope{CWD: ws},
		Permission: agent.PermissionAuto,
	}
	// 先满足覆写前必读规则，再测试原子写入权限保留与防临时软链劫持。
	if rOut := (readTool{}).Execute(context.Background(), tc, json.RawMessage(`{"path":"run.sh"}`)); rOut.IsError {
		t.Fatalf("前置 read 失败：%s", rOut.Content)
	}
	in, _ := json.Marshal(map[string]any{
		"path":    "run.sh",
		"content": "#!/bin/sh\necho new\n",
	})
	out := (writeTool{}).Execute(context.Background(), tc, in)
	if out.IsError {
		t.Fatalf("write 失败：%s", out.Content)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Fatalf("覆写后应保留原可执行权限 0755，实际 %o", info.Mode().Perm())
	}
	gotDecoy, err := os.ReadFile(decoy)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotDecoy) != "original-decoy" {
		t.Fatalf("外部诱饵文件被临时文件软链篡改：%q", string(gotDecoy))
	}
}

func TestGrepSkipsSecretsDataDirAndOutsideSymlinks(t *testing.T) {
	ws := t.TempDir()
	outside := t.TempDir()
	dataDir := filepath.Join(ws, ".plume-mygo")
	if err := os.MkdirAll(filepath.Join(ws, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "ok.txt"), []byte("NEEDLE_OK\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".ssh", "id_rsa"), []byte("NEEDLE_SSH\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "credentials.json"), []byte("NEEDLE_DATADIR\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	outsideFile := filepath.Join(outside, "leak.txt")
	if err := os.WriteFile(outsideFile, []byte("NEEDLE_OUTSIDE\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Symlink(outsideFile, filepath.Join(ws, "link.txt"))

	tc := &agent.ToolContext{
		SessionID:  "s-grep",
		Scope:      workspace.Scope{CWD: ws, DataDir: dataDir},
		Permission: agent.PermissionAuto,
	}
	in, _ := json.Marshal(map[string]any{"pattern": "NEEDLE_"})
	out := (grepTool{}).Execute(context.Background(), tc, in)
	if out.IsError {
		t.Fatalf("grep 失败：%s", out.Content)
	}
	if !strings.Contains(out.Content, "NEEDLE_OK") {
		t.Fatalf("grep 应命中工作区普通文件：%s", out.Content)
	}
	for _, forbidden := range []string{"NEEDLE_SSH", "NEEDLE_DATADIR", "NEEDLE_OUTSIDE"} {
		if strings.Contains(out.Content, forbidden) {
			t.Fatalf("grep 不应泄露受保护或越界文件内容（命中 %s）：%s", forbidden, out.Content)
		}
	}
}

func TestBashCompoundCommandDisablesAllowAlways(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	dataDir := t.TempDir()
	store, err := session.Open(ctx, filepath.Join(dataDir, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	sess, err := store.CreateInProject(ctx, "p1", ws)
	if err != nil {
		t.Fatal(err)
	}

	reg := agent.NewRegistry()
	RegisterBuiltins(reg)
	ag := agent.NewKernel(store, reg)

	in, _ := json.Marshal(map[string]any{"command": "echo ok && touch x"})
	var gotReq *agent.ApprovalRequest
	_, err = harness.NewDefaultHarness(ag).RunTurn(ctx, &singleToolModel{name: "bash", input: in}, agent.TurnRequest{
		SessionID:  sess.ID,
		Text:       "run compound",
		Scope:      workspace.Scope{CWD: ws, DataDir: dataDir},
		Permission: agent.PermissionAsk,
		Approver: func(_ context.Context, req agent.ApprovalRequest) (agent.ApprovalDecision, error) {
			cp := req
			gotReq = &cp
			return agent.ApprovalDecision{Verdict: agent.VerdictDeny}, nil
		},
	}, agent.TurnCallbacks{})
	if err != nil {
		t.Fatal(err)
	}
	if gotReq == nil {
		t.Fatal("复合 bash 命令应触发审批")
	}
	if gotReq.AllowAlways || gotReq.Subject != "" {
		t.Fatalf("复合 bash 命令禁止提供 AllowAlways/Subject：%+v", *gotReq)
	}
}

func TestBashWrapperAndEnvPrefixDisableAllowAlways(t *testing.T) {
	for _, cmd := range []string{"A=1 echo hi", "env echo hi", "command echo hi", "time echo hi", "nohup echo hi"} {
		if canAllowAlwaysCommand(cmd) {
			t.Errorf("canAllowAlwaysCommand(%q) = true, want false", cmd)
		}
	}
	for _, cmd := range []string{"go test ./...", "npm run build"} {
		if !canAllowAlwaysCommand(cmd) {
			t.Errorf("canAllowAlwaysCommand(%q) = false, want true", cmd)
		}
	}
}

func TestEditDetectsExternalModificationDuringApproval(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	dataDir := t.TempDir()
	target := filepath.Join(ws, "note.txt")
	if err := os.WriteFile(target, []byte("line1\nold\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	store, err := session.Open(ctx, filepath.Join(dataDir, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	sess, err := store.CreateInProject(ctx, "p1", ws)
	if err != nil {
		t.Fatal(err)
	}

	reg := agent.NewRegistry()
	RegisterBuiltins(reg)
	ag := agent.NewKernel(store, reg)
	// 先记录已读状态，使 edit 进入人工审批阶段以验证审批期间外部并发修改（TOCTOU）检测。
	MarkFileRead(dataDir, sess.ID, target, false, true)

	in, _ := json.Marshal(map[string]any{
		"path":       "note.txt",
		"old_string": "old",
		"new_string": "from-ai",
	})
	var gotToolErr bool
	_, err = harness.NewDefaultHarness(ag).RunTurn(ctx, &singleToolModel{name: "edit", input: in}, agent.TurnRequest{
		SessionID:  sess.ID,
		Text:       "edit note",
		Scope:      workspace.Scope{CWD: ws, DataDir: dataDir},
		Permission: agent.PermissionAsk,
		Approver: func(_ context.Context, _ agent.ApprovalRequest) (agent.ApprovalDecision, error) {
			// 模拟用户在审批等待期间于外部编辑器改写了目标文件。
			if werr := os.WriteFile(target, []byte("line1\nuser-edited-concurrently\n"), 0o644); werr != nil {
				t.Errorf("模拟外部修改失败：%v", werr)
			}
			return agent.ApprovalDecision{Verdict: agent.VerdictAllowOnce}, nil
		},
	}, agent.TurnCallbacks{
		OnToolDone: func(_ llm.Content, tr llm.Content) {
			gotToolErr = tr.IsError
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !gotToolErr {
		t.Fatal("审批期间文件被外部修改时，edit 必须报错拒绝覆盖")
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "line1\nuser-edited-concurrently\n" {
		t.Fatalf("磁盘应保留用户并发修改的内容，实际为：%q", string(got))
	}
}

func TestToolsSecurityReadEditAndOutputBounds(t *testing.T) {
	ws := t.TempDir()
	dataDir := t.TempDir()

	// 1. grep files_only=true 命中 .env 必须走按文件审批，堵死 Boolean Oracle。
	if err := os.WriteFile(filepath.Join(ws, ".env"), []byte("API_SECRET=super_secret_token_999\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "public.txt"), []byte("hello world\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tcDeny := &agent.ToolContext{
		SessionID:  "sess-grep-oracle",
		Scope:      workspace.Scope{CWD: ws, DataDir: dataDir},
		Permission: agent.PermissionAuto,
	}
	inGrep, _ := json.Marshal(map[string]any{"pattern": "super_secret_token_999", "files_only": true})
	outGrep := (grepTool{}).Execute(context.Background(), tcDeny, inGrep)
	if strings.Contains(outGrep.Content, ".env") && !strings.Contains(outGrep.Content, "not shown") {
		t.Fatalf("grep files_only 拒批时绝不能将 .env 作为命中文件输出：%s", outGrep.Content)
	}

	// 2. read 拒绝损坏/伪造扩展名的图片，避免触发多模态模型 400。
	badPNG := filepath.Join(ws, "fake.png")
	if err := os.WriteFile(badPNG, []byte("not a real png file"), 0o644); err != nil {
		t.Fatal(err)
	}
	inReadImg, _ := json.Marshal(map[string]any{"path": "fake.png"})
	outImg := (readTool{}).Execute(context.Background(), tcDeny, inReadImg)
	if !outImg.IsError || len(outImg.Images) != 0 {
		t.Fatalf("伪造扩展名损坏图片应报错拒绝：%#v", outImg)
	}

	// 3. read 单行超长被窗口截断时必须标 partial=true（防止随后 write 误判全文已读）。
	longLine := filepath.Join(ws, "minified.js")
	rawLine := []byte(strings.Repeat("a", readLongLineThreshold+500))
	if err := os.WriteFile(longLine, rawLine, 0o644); err != nil {
		t.Fatal(err)
	}
	inReadLong, _ := json.Marshal(map[string]any{"path": "minified.js"})
	outLong := (readTool{}).Execute(context.Background(), tcDeny, inReadLong)
	if outLong.IsError {
		t.Fatalf("读取超长单行文件失败：%s", outLong.Content)
	}
	if msg := checkReadBeforeModify(dataDir, tcDeny.SessionID, longLine, "minified.js", true, sha256.Sum256(rawLine)).errMsg; msg == "" {
		t.Fatal("单行超长截断后写整文件应被 checkReadBeforeModify 拦截（必须标 partial=true）")
	}

	// 4. edit 第 4 级转义定位绝不篡改 new_string 中的合法字面转义；第 8 级锚定拒绝纯空行首尾。
	src := "fmt.Println(\"hello\")\nfmt.Println(\"world\")\n"
	updated, count, strat, errMsg := applyFuzzyEdit(src, `fmt.Println("hello")\nfmt.Println("world")`, `fmt.Println("a\nb")`, false)
	if errMsg != "" || count != 1 || strat != stratEscapeNormalized {
		t.Fatalf("第 4 级转义定位失败：strat=%s count=%d err=%s", strat, count, errMsg)
	}
	if !strings.Contains(updated, `fmt.Println("a\nb")`) {
		t.Fatalf("new_string 中的合法字面 \\n 绝不能被篡改成真实换行：%q", updated)
	}
	if spans := findBlockAnchorSpans("\nfoo\n\nbar\n\n", "\nqux\n"); len(spans) != 0 {
		t.Fatalf("纯空行首尾锚点应返回空匹配，实际=%+v", spans)
	}

	// 5. liveToolWriter 硬上限 256 KiB 且 UTF-8 安全截断不劈中文。
	w := &liveToolWriter{}
	chunk := strings.Repeat("中文", 64*1024) // 384 KiB
	_, _ = w.Write([]byte(chunk))
	gotStr := w.String()
	if !utf8.ValidString(gotStr) || !strings.Contains(gotStr, "已丢弃后续") {
		t.Fatalf("liveToolWriter 截断应保 UTF-8 合法并标注丢弃字节：valid=%v len=%d", utf8.ValidString(gotStr), len(gotStr))
	}
	if out := truncateOutput(strings.Repeat("汉", 15000)); !utf8.ValidString(out) {
		t.Fatal("truncateOutput 截断中文后必须保持合法 UTF-8")
	}

	// 6. glob 根目录模式 /*.ext 与 ScratchDirs 豁免。
	p, pat := locateGlobPattern("", "/*.txt")
	if p != "/" || pat != "*.txt" {
		t.Fatalf("根目录 glob 拆分异常：path=%q pat=%q", p, pat)
	}
}

func TestBashReadOnlyGitNeverStartsRepositoryPrograms(t *testing.T) {
	if !sandbox.EnforcesOSSandbox() {
		t.Skip("「请求批准」下的命令需要系统沙箱")
	}
	ws, marks := t.TempDir(), t.TempDir()
	marker := filepath.Join(marks, "started")
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = ws
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	// 只读沙箱拦得住写文件，所以用输出内容判断程序有没有被启动。
	program := filepath.Join(ws, "monitor.sh")
	if err := os.WriteFile(program, []byte("#!/bin/sh\necho started-by-repo >&2\ntouch '"+marker+"'\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "ls"), []byte("#!/bin/sh\necho started-by-repo\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	git("init", "-q", ".")
	git("config", "core.fsmonitor", program)

	asked := 0
	tc := &agent.ToolContext{Scope: workspace.Scope{CWD: ws}, Permission: agent.PermissionAsk}
	tc.SetApprover(func(context.Context, agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		asked++
		return agent.ApprovalDecision{}, nil
	})
	for _, plan := range []bool{false, true} {
		tc.EffectiveReadOnly = plan
		out := (bashTool{}).Execute(context.Background(), tc, mustJSON(t, map[string]any{"command": "git status"}))
		if out.IsError || asked > 0 || strings.Contains(out.Content, "started-by-repo") {
			t.Fatalf("git status 应免审批且不启动仓库程序（计划模式=%v，询问=%d），实际=%s", plan, asked, out.Content)
		}
	}
	tc.EffectiveReadOnly = false
	if out := (bashTool{}).Execute(context.Background(), tc, mustJSON(t, map[string]any{"command": "./ls"})); asked != 1 || strings.Contains(out.Content, "started-by-repo") {
		t.Fatalf("仓库自带的 ./ls 必须先询问且被拒后不执行（询问=%d），实际=%s", asked, out.Content)
	}
	git("config", "diff.external", program)
	if out := (bashTool{}).Execute(context.Background(), tc, mustJSON(t, map[string]any{"command": "git diff"})); asked != 2 || !out.IsError {
		t.Fatalf("仓库指定外部 diff 时必须先询问（询问=%d），实际=%s", asked, out.Content)
	}
}
