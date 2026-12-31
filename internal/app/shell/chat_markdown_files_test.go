package shell

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	chatfilelink "plume/internal/app/chat/filelink"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/shell/turnhost/sessionops"
	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
	"plume/internal/app/state/prefs"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/project"
)

func encodeTestFileLinkDest(absPath string, line int) string {
	if resolved, err := filepath.EvalSymlinks(absPath); err == nil {
		absPath = resolved
	}
	dest := "file://" + filepath.ToSlash(absPath)
	if line > 0 {
		dest += fmt.Sprintf("#L%d", line)
	}
	return dest
}

func TestWorkspaceIndexFindsDuplicateBasenames(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{"one/result.md", "two/result.md"} {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("ok"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var index chatfilelink.WorkspaceIndexStore
	matches, ready := index.Locate(root, "result.md", nil)
	if ready || matches != nil {
		t.Fatal("首轮查询应等待后台索引")
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		matches, ready = index.Locate(root, "result.md", nil)
		if ready {
			break
		}
	}
	if !ready || len(matches) != 2 {
		t.Fatalf("重复文件索引结果=%v ready=%v", matches, ready)
	}
	if matches[0].RelPath != "one/result.md" || matches[1].RelPath != "two/result.md" {
		t.Fatalf("候选顺序=%v", matches)
	}
}

func TestResolveAbsoluteFileURLReusesWorkspaceIndex(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "demo.go")
	root, _ = filepath.Abs(root)
	chatfilelink.MarkdownWorkspaceIndexes.Mu.Lock()
	oldRoots := chatfilelink.MarkdownWorkspaceIndexes.Roots
	oldQueries := chatfilelink.MarkdownWorkspaceIndexes.Queries
	chatfilelink.MarkdownWorkspaceIndexes.Roots = map[string]*chatfilelink.WorkspaceIndexEntry{
		filepath.Clean(root): {
			Snapshot: &chatfilelink.WorkspacePathSnapshot{
				ByBase: map[string][]pane.WorkspacePathMatch{
					"demo.go": {{AbsPath: path, RelPath: "demo.go", Kind: pane.WorkspacePathFile}},
				},
				SafeDirs: map[string]struct{}{"": {}},
				Blocked:  map[string]struct{}{},
				Complete: true,
			},
			At: time.Now(),
		},
	}
	chatfilelink.MarkdownWorkspaceIndexes.Queries = nil
	chatfilelink.MarkdownWorkspaceIndexes.Mu.Unlock()
	defer func() {
		chatfilelink.MarkdownWorkspaceIndexes.Mu.Lock()
		chatfilelink.MarkdownWorkspaceIndexes.Roots = oldRoots
		chatfilelink.MarkdownWorkspaceIndexes.Queries = oldQueries
		chatfilelink.MarkdownWorkspaceIndexes.Mu.Unlock()
	}()

	ref := chatfilelink.ResolveWorkspaceFileRef(&state.App{}, nil, root, encodeTestFileLinkDest(path, 3), nil)
	if !ref.Ok || ref.AbsPath != path || ref.RelPath != "demo.go" || ref.Line != 3 {
		t.Fatalf("绝对 file URL 未复用工作区索引：%+v", ref)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("测试路径应不存在以证明解析未同步 Lstat：%v", err)
	}
}

func TestWorkspaceIndexReusesAbsoluteRootAlias(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "demo.go")
	if err := os.WriteFile(file, []byte("package demo"), 0o644); err != nil {
		t.Fatal(err)
	}
	aliasParent := t.TempDir()
	aliasRoot := filepath.Join(aliasParent, "workspace")
	if err := os.Symlink(root, aliasRoot); err != nil {
		t.Skipf("创建工作区别名失败：%v", err)
	}
	snapshot, err := chatfilelink.BuildWorkspacePathIndex(root)
	if err != nil {
		t.Fatal(err)
	}
	root, _ = filepath.Abs(root)
	index := chatfilelink.WorkspaceIndexStore{Roots: map[string]*chatfilelink.WorkspaceIndexEntry{
		filepath.Clean(root): {Snapshot: snapshot, At: time.Now()},
	}}
	matches, _, ready := index.LocateWritten(root, filepath.Join(aliasRoot, "demo.go"), nil)
	deadline := time.Now().Add(time.Second)
	for !ready && time.Now().Before(deadline) {
		matches, _, ready = index.LocateWritten(root, filepath.Join(aliasRoot, "demo.go"), nil)
	}
	if !ready || len(matches) != 1 || matches[0].RelPath != "demo.go" {
		t.Fatalf("绝对工作区别名未复用索引：ready=%v matches=%v", ready, matches)
	}
}

func TestMarkdownFileLinkCaptionSupportsAbsoluteFileURLAndRelativeLabel(t *testing.T) {
	ref := pane.WorkspaceFileRef{Written: "/workspace/demo.go", RelPath: "demo.go", Line: 3}
	caption, line := chatfilelink.MarkdownFileLinkCaption(ref, "demo.go")
	if caption != "demo.go" || line != ":3" {
		t.Fatalf("绝对 file URL 的相对代码标题=%q 行号=%q", caption, line)
	}
}

func TestMarkdownFileLinkCaptionKeepsDescriptionsAndLines(t *testing.T) {
	ref := pane.WorkspaceFileRef{Written: "docs/result.md", Line: 42, EndLine: 50}
	caption, line := chatfilelink.MarkdownFileLinkCaption(ref, "docs/result.md")
	if caption != "result.md" || line != ":42-50" {
		t.Fatalf("路径标题=%q 行号=%q", caption, line)
	}
	caption, line = chatfilelink.MarkdownFileLinkCaption(ref, "实现说明")
	if caption != "" || line != "" {
		t.Fatalf("说明文字不应被替换：标题=%q 行号=%q", caption, line)
	}
}

func TestWorkspacePathRejectsParentSymlink(t *testing.T) {
	root := t.TempDir()
	external := t.TempDir()
	if err := os.WriteFile(filepath.Join(external, "secret.md"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "linked")
	if err := os.Symlink(external, link); err != nil {
		t.Skipf("创建符号链接失败：%v", err)
	}
	if !chatfilelink.WorkspacePathHasSymlink(root, "linked/secret.md") {
		t.Fatal("父级符号链接应被拒绝")
	}
	if _, err := os.Stat(filepath.Join(link, "secret.md")); err != nil {
		t.Fatalf("测试符号链接目标不可读：%v", err)
	}
}

func TestWorkspacePathAllowedStaysInsideWorkspace(t *testing.T) {
	root := t.TempDir()
	inside := filepath.Join(root, "docs", "result.md")
	outside := filepath.Join(filepath.Dir(root), "result.md")
	for path, want := range map[string]bool{
		inside:           true,
		outside:          false,
		"../secret":      false,
		"//server/share": false,
	} {
		if got := chatfilelink.WorkspacePathAllowed(root, path); got != want {
			t.Fatalf("路径 %q 安全性=%v，期望=%v", path, got, want)
		}
	}
}

func TestWorkspaceIndexRejectsSymlinkedParent(t *testing.T) {
	root := t.TempDir()
	external := t.TempDir()
	if err := os.WriteFile(filepath.Join(external, "secret.md"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, filepath.Join(root, "linked")); err != nil {
		t.Skipf("创建符号链接失败：%v", err)
	}
	index, err := chatfilelink.BuildWorkspacePathIndex(root)
	if err != nil {
		t.Fatal(err)
	}
	if index.PathSafe("linked/secret.md") {
		t.Fatal("索引安全快照不应允许符号链接父目录")
	}
	if matches := chatfilelink.LocateWorkspaceQuery(root, "linked/secret.md"); len(matches) != 0 {
		t.Fatalf("fallback 扫描穿过符号链接：%v", matches)
	}
}

func TestWorkspaceFallbackScanConcurrencyIsBounded(t *testing.T) {
	var index chatfilelink.WorkspaceIndexStore
	var active atomic.Int32
	var peak atomic.Int32
	release := make(chan struct{})
	entered := make(chan struct{}, chatfilelink.WorkspaceScanConcurrency+2)
	done := make(chan struct{}, chatfilelink.WorkspaceScanConcurrency+2)
	for i := 0; i < chatfilelink.WorkspaceScanConcurrency+2; i++ {
		go func() {
			index.AcquireScanSlot()
			n := active.Add(1)
			for old := peak.Load(); n > old && !peak.CompareAndSwap(old, n); old = peak.Load() {
			}
			entered <- struct{}{}
			<-release
			active.Add(-1)
			index.ReleaseScanSlot()
			done <- struct{}{}
		}()
	}
	for i := 0; i < chatfilelink.WorkspaceScanConcurrency; i++ {
		select {
		case <-entered:
		case <-time.After(time.Second):
			t.Fatal("等待扫描占满并发槽超时")
		}
	}
	if got := peak.Load(); got != chatfilelink.WorkspaceScanConcurrency {
		t.Fatalf("并发扫描峰值=%d，期望=%d", got, chatfilelink.WorkspaceScanConcurrency)
	}
	close(release)
	for i := 0; i < chatfilelink.WorkspaceScanConcurrency+2; i++ {
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("等待并发扫描退出超时")
		}
	}
}

func TestWorkspaceIndexRejectsUnsafeQueries(t *testing.T) {
	var index chatfilelink.WorkspaceIndexStore
	for _, query := range []string{"../secret", "a/../secret", "*.go", `\\server\share\a.go`} {
		matches, ready := index.Locate(t.TempDir(), query, nil)
		if !ready || matches != nil {
			t.Fatalf("查询 %q 应被拒绝：matches=%v ready=%v", query, matches, ready)
		}
	}
}

func TestToolDoneDoesNotFlickerRenderedFileLinks(t *testing.T) {
	dir := t.TempDir()
	for _, rel := range []string{"main.go", "internal/app/shell/run.go", "internal/app/state/app.go"} {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("package demo\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	h := newHarness(t)
	h.app.Prefs.SetAutoTitle(prefs.BoolPtr(false))
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")

	replyText := "进度小结：入口 `main.go` 与 `internal/app/shell/run.go`，核心状态目录 `internal/app/state`，稍后新增 `internal/app/shell/added.go`。\n\n后续锚点段落"
	now := time.Now().UnixMilli()
	s := seedTestSession(t, h, "文件签防闪烁", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "梳理架构"}}, Timestamp: now - 2000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: replyText}}, StopReason: llm.StopDone, Timestamp: now - 1000},
	})
	h.app.PatchSessionSummary(s.ID, func(sum *session.Summary) {
		sum.CWD = dir
	})
	h.app.sessions.OpenSession(s.ID)
	h.applyUntil("加载会话", func() bool {
		v := h.app.CurrentView()
		return v != nil && !v.Loading && len(v.Messages) == 2
	})
	h.settle()

	waitFrameUntil := func(what string, cond func() bool) {
		t.Helper()
		ticker := time.NewTicker(5 * time.Millisecond)
		defer ticker.Stop()
		deadline := time.After(3 * time.Second)
		for {
			for len(h.updates) > 0 {
				(<-h.updates)()
			}
			h.tester.Frame()
			if cond() {
				return
			}
			select {
			case <-ticker.C:
			case <-deadline:
				t.Fatalf("等待%s超时", what)
			}
		}
	}

	waitFrameUntil("初始文件短链就绪", func() bool {
		return h.tester.HasText("run.go") && !h.tester.HasText("internal/app/shell/run.go")
	})
	if !h.tester.HasText("internal/app/shell/added.go") {
		t.Fatal("新增文件创建前应显示原始路径")
	}
	anchorBefore, ok := h.tester.Find("后续锚点段落")
	if !ok {
		t.Fatal("未找到后续锚点段落")
	}

	addedPath := filepath.Join(dir, "internal", "app", "shell", "added.go")
	if err := os.WriteFile(addedPath, []byte("package shell\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	resumeScans := pauseWorkspaceScans(t, &chatfilelink.MarkdownWorkspaceIndexes)

	view := h.app.CurrentView()
	curReply := view.Messages[len(view.Messages)-1]
	cbs, _ := turnhost.BuildTurnCallbacks(turnhost.CallbackDeps{
		App:               &h.app.App,
		View:              view,
		CurReply:          &curReply,
		ScopeCWD:          dir,
		SessionID:         s.ID,
		Update:            func(fn func()) { fn() },
		UpdateAndNotify:   func(fn func()) { fn() },
		RecordTouchedFile: sessionops.RecordTouchedFile,
	})
	// 使用会触发工作区刷新的非只读命令（echo 属只读白名单不会触发重扫），且命令文案不含 added.go 路径字面以免干扰下方断言。
	cbs.OnToolDone(
		llm.Content{ID: "call-1", Name: "bash", Input: json.RawMessage(`{"command":"touch .plume-touch"}`)},
		llm.Content{ID: "call-1", Result: "ok"},
	)

	h.tester.Frame()
	if h.tester.HasText("internal/app/shell/run.go") {
		t.Fatal("OnToolDone 后首帧文件短链退回为原始路径 internal/app/shell/run.go（触发整窗闪烁）")
	}
	anchorDuring, ok := h.tester.Find("后续锚点段落")
	if !ok {
		t.Fatal("工具完成后未找到后续锚点段落")
	}
	if anchorDuring.Y != anchorBefore.Y {
		t.Fatalf("OnToolDone 后首帧下方内容纵向跳动：beforeY=%v duringY=%v", anchorBefore.Y, anchorDuring.Y)
	}

	resumeScans()
	waitFrameUntil("后台重扫完成后新增文件升格为短链", func() bool {
		return h.tester.HasText("稍后新增 \uFFFC\u2060added.go。") && !h.tester.HasText("internal/app/shell/added.go")
	})
}

func TestColdSessionOpenPrewarmsFileLinkIconsWithoutReflow(t *testing.T) {
	dir := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	for _, rel := range []string{
		"internal/app/shell/arc_chat_experience_test.go",
		"internal/app/chat/transcript/chat_turn_anchor_test.go",
		"internal/ui/atoms/action/btn.go",
		"internal/ui/tokens/icons/icon.go",
		"internal/app/shell/run.go",
	} {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("package demo\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	h := newHarness(t)
	h.app.Prefs.SetAutoTitle(prefs.BoolPtr(false))
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")

	absLink := chatfilelink.EncodeFileLinkDest(filepath.Join(dir, "internal/app/shell/arc_chat_experience_test.go"), 0)
	replyText := fmt.Sprintf(
		"- 测试锚点：\n  - [arc_chat_experience_test.go](%s)：删除赞/踩互斥断言\n  - [chat_turn_anchor_test.go](internal/app/chat/transcript/chat_turn_anchor_test.go)：改为检查复制按钮\n- 验证：已检查 `internal/ui/atoms/action`、`internal/ui/tokens/icons` 与 `internal/app/shell/run.go`。\n\n后续锚点段落",
		absLink,
	)
	now := time.Now().UnixMilli()
	s := seedTestSession(t, h, "冷启动文件图标首帧防抖", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "检查文件修改"}}, Timestamp: now - 2000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: replyText}}, StopReason: llm.StopDone, Timestamp: now - 1000},
	})
	h.app.PatchSessionSummary(s.ID, func(sum *session.Summary) {
		sum.CWD = dir
	})

	// 冷切入：MarkdownWorkspaceIndexes 尚无 dir 快照。
	// 只消费主线程加载回包直到消息落入视图，不提前触发 Frame，以便精确检验真正的首帧渲染。
	h.app.sessions.OpenSession(s.ID)
	loadDeadline := time.After(5 * time.Second)
	for {
		v := h.app.CurrentView()
		if v != nil && !v.Loading && len(v.Messages) == 2 {
			break
		}
		select {
		case fn := <-h.updates:
			fn()
		case <-loadDeadline:
			t.Fatal("等待冷加载会话回包超时")
		}
	}

	// 在首帧渲染前暂停后台扫描槽，确保首帧命中预热快照而非依赖渲染期间才懒启动的扫描。
	resumeScans := pauseWorkspaceScans(t, &chatfilelink.MarkdownWorkspaceIndexes)

	const (
		firstItemText  = "\uFFFC\u2060arc_chat_experience_test.go：删除赞/踩互斥断言"
		secondItemText = "\uFFFC\u2060chat_turn_anchor_test.go：改为检查复制按钮"
		verifyItemText = "验证：已检查 \uFFFC\u2060action、\uFFFC\u2060icons 与 \uFFFC\u2060run.go。"
	)
	h.tester.Frame()
	if !h.tester.HasText(firstItemText) {
		t.Fatalf("冷启动首帧 file:// 文件链接缺失文件图标，texts=%q", h.tester.Texts())
	}
	if !h.tester.HasText(secondItemText) {
		t.Fatalf("冷启动首帧相对路径文件链接缺失文件图标，texts=%q", h.tester.Texts())
	}
	if !h.tester.HasText(verifyItemText) || h.tester.HasText("internal/app/shell/run.go") {
		t.Fatalf("冷启动首帧行内代码路径尚未解析为短链，texts=%q", h.tester.Texts())
	}
	linkBefore, ok := h.tester.Find(firstItemText)
	if !ok {
		t.Fatalf("首帧未找到文件链接段落，texts=%q", h.tester.Texts())
	}
	verifyBefore, ok := h.tester.Find(verifyItemText)
	if !ok {
		t.Fatalf("首帧未找到验证段落，texts=%q", h.tester.Texts())
	}
	anchorBefore, ok := h.tester.Find("后续锚点段落")
	if !ok {
		t.Fatalf("首帧未找到后续锚点段落，texts=%q", h.tester.Texts())
	}

	// 放行扫描槽并推进后续帧，确认链接几何尺寸与下方段落纵坐标零抖动。
	resumeScans()
	h.settle()
	for range 3 {
		h.tester.Frame()
	}
	linkAfter, ok := h.tester.Find(firstItemText)
	if !ok {
		t.Fatalf("稳态帧未找到文件链接段落，texts=%q", h.tester.Texts())
	}
	verifyAfter, ok := h.tester.Find(verifyItemText)
	if !ok {
		t.Fatalf("稳态帧未找到验证段落，texts=%q", h.tester.Texts())
	}
	anchorAfter, ok := h.tester.Find("后续锚点段落")
	if !ok {
		t.Fatalf("稳态帧未找到后续锚点段落，texts=%q", h.tester.Texts())
	}
	if linkAfter != linkBefore {
		t.Fatalf("文件链接首帧后发生抖动：before=%+v after=%+v", linkBefore, linkAfter)
	}
	if verifyAfter != verifyBefore {
		t.Fatalf("验证段落首帧后发生重排抖动：before=%+v after=%+v", verifyBefore, verifyAfter)
	}
	if anchorAfter.Y != anchorBefore.Y {
		t.Fatalf("后续段落首帧后发生纵向跳动：beforeY=%v afterY=%v", anchorBefore.Y, anchorAfter.Y)
	}
}

func TestCollectStartupWorkspaceCWDsPrioritizesActiveSessionsAndDedups(t *testing.T) {
	projects := []project.Project{
		{Path: "/ws/proj-a"},
		{Path: "/ws/proj-b"},
		{Path: "/ws/proj-c"},
		{Path: "/ws/proj-d"},
	}
	sessions := []session.Summary{
		{ID: "s-arch", CWD: "/ws/archived", Archived: true},
		{ID: "s-child", CWD: "/ws/child", ParentSessionID: "s-main", Owner: "subagent"},
		{ID: "s-1", CWD: "/ws/proj-b/"},
		{ID: "s-2", CWD: "/ws/recent"},
		{ID: "s-dup", CWD: "/ws/proj-b"},
	}
	got := collectStartupWorkspaceCWDs(projects, sessions, 4)
	want := []string{"/ws/proj-b", "/ws/recent", "/ws/proj-a", "/ws/proj-c"}
	if len(got) != len(want) {
		t.Fatalf("got=%v want=%v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("index %d: got=%q want=%q (all=%v)", i, got[i], want[i], got)
		}
	}
}

func pauseWorkspaceScans(t *testing.T, index *chatfilelink.WorkspaceIndexStore) func() {
	t.Helper()
	for range chatfilelink.WorkspaceScanConcurrency {
		index.AcquireScanSlot()
	}
	held := true
	release := func() {
		if !held {
			return
		}
		held = false
		for range chatfilelink.WorkspaceScanConcurrency {
			index.ReleaseScanSlot()
		}
	}
	t.Cleanup(release)
	return release
}
