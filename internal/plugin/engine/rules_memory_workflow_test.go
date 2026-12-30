package engine

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/tools/ext"
	"plume/internal/core/commands/memory"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/plugin/harness"
)

type workflowCaptureModel struct {
	mu      sync.Mutex
	systems []string
}

func (m *workflowCaptureModel) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return m.StreamWithOptions(ctx, history, llm.StreamOptions{}, llm.StreamCallbacks{OnText: onText})
}

func (m *workflowCaptureModel) StreamWithOptions(_ context.Context, _ []llm.Message, opts llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error) {
	m.mu.Lock()
	m.systems = append(m.systems, llm.JoinSystemSegments(opts.System))
	m.mu.Unlock()
	reply := llm.Message{
		Role:       llm.RoleAssistant,
		Content:    []llm.Content{{Type: "text", Text: "ack"}},
		StopReason: llm.StopDone,
	}
	if cb.OnText != nil {
		cb.OnText("ack")
	}
	return reply, nil
}

func runGitChecked(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, string(out))
	}
	return string(out)
}

func TestRulesAndMemoryRealGitWorktreeFullWorkflow(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	workspaceRoot := t.TempDir()
	mainRepo := filepath.Join(workspaceRoot, "main-repo")
	worktreeDir := filepath.Join(workspaceRoot, "wt-feature")
	if err := os.MkdirAll(mainRepo, 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. 使用真实 git 命令初始化主仓并创建 git worktree。
	runGitChecked(t, mainRepo, "init")
	runGitChecked(t, mainRepo, "config", "user.name", "Plume Test")
	runGitChecked(t, mainRepo, "config", "user.email", "plume-test@example.com")
	if err := os.WriteFile(filepath.Join(mainRepo, "README.md"), []byte("# demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitChecked(t, mainRepo, "add", "README.md")
	runGitChecked(t, mainRepo, "commit", "-m", "init repo")
	runGitChecked(t, mainRepo, "worktree", "add", "-b", "feat-worktree", worktreeDir)

	// 2. 在主仓保存共用规范与「仅自己」规范，并验证从 worktree 读出一致。
	const sharedRule = "SHARED_REPO_RULE: run GOWORK=off go test"
	const personalRule = "PERSONAL_ONLY_RULE: explain concise diff first"
	savedShared, err := prompt.SaveProjectInstruction(prompt.SaveProjectInstructionInput{
		CWD:     mainRepo,
		DataDir: dataDir,
		Scope:   prompt.InstructionScopeShared,
		Content: sharedRule + "\n",
	})
	if err != nil {
		t.Fatalf("SaveProjectInstruction shared: %v", err)
	}
	if filepath.Base(savedShared.Path) != "AGENTS.md" {
		t.Fatalf("expected shared rule created as AGENTS.md, got %s", savedShared.Path)
	}
	savedPersonal, err := prompt.SaveProjectInstruction(prompt.SaveProjectInstructionInput{
		CWD:     mainRepo,
		DataDir: dataDir,
		Scope:   prompt.InstructionScopePersonal,
		Content: personalRule + "\n",
	})
	if err != nil {
		t.Fatalf("SaveProjectInstruction personal: %v", err)
	}
	readPersonalFromWT, err := prompt.ReadProjectInstruction(prompt.ReadProjectInstructionInput{
		CWD:     worktreeDir,
		DataDir: dataDir,
		Scope:   prompt.InstructionScopePersonal,
	})
	if err != nil {
		t.Fatalf("ReadProjectInstruction personal from worktree: %v", err)
	}
	if readPersonalFromWT.Content != personalRule+"\n" {
		t.Fatalf("worktree personal rule mismatch: got=%q want=%q", readPersonalFromWT.Content, personalRule+"\n")
	}

	// 初始化真实会话库与记忆存储（挂载真实 ext 钩子与撤销遮蔽计数）。
	sessStore, err := session.Open(ctx, filepath.Join(dataDir, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer sessStore.Close()

	clockNow := time.Date(2026, 6, 2, 9, 0, 0, 0, time.UTC)
	memStore := memory.NewStore(dataDir, func() time.Time { return clockNow })
	var revokedEvents []memory.RevocationEvent
	memStore.SetRevocationHooks(memory.RevocationHooks{
		OnEntriesRevoked: func(_ context.Context, ev memory.RevocationEvent) error {
			revokedEvents = append(revokedEvents, ev)
			return nil
		},
	})

	if _, err := memStore.AddUserEntry("USER_MEM_PREF: reply in Simplified Chinese"); err != nil {
		t.Fatalf("AddUserEntry: %v", err)
	}
	if _, err := memStore.Learn(memory.LearnInput{
		ProjectCWD: mainRepo,
		Entry:      "INITIAL_LESSON_V1: check pre-commit hooks",
	}); err != nil {
		t.Fatalf("Learn: %v", err)
	}
	if _, err := memStore.UpsertEntry(ctx, mainRepo, memory.WritePolicy{}, memory.Entry{
		Scope:     memory.ScopeProject,
		Kind:      memory.KindSummary,
		Ownership: memory.OwnershipUserExplicit,
		Content:   "PROJECT_SUMMARY_NOTE: single-process native app",
	}); err != nil {
		t.Fatalf("UpsertEntry summary: %v", err)
	}

	reg := agent.NewRegistry()
	ext.RegisterHooks(reg, &ext.Bundle{Memory: memStore, DataDir: dataDir})
	k := agent.NewKernel(sessStore, reg)
	k.SetPresetStore(prompt.NewPresetStore(dataDir, nil))
	h := harness.NewDefaultHarness(k)

	// 3. 内置对话在主仓跑第 1 轮（假供应商抓请求）。
	sumBuiltin, err := sessStore.CreateWithOptions(ctx, session.CreateOptions{CWD: mainRepo})
	if err != nil {
		t.Fatal(err)
	}
	model := &workflowCaptureModel{}
	var est1 *session.ContextEstimate
	if _, err := h.RunTurn(ctx, model, agent.TurnRequest{
		SessionID: sumBuiltin.ID,
		Text:      "turn 1",
		Scope:     workspace.Scope{CWD: mainRepo, DataDir: dataDir},
	}, agent.TurnCallbacks{
		OnContextEstimate: func(est session.ContextEstimate) {
			cp := est
			est1 = &cp
		},
	}); err != nil {
		t.Fatalf("builtin turn 1 failed: %v", err)
	}
	sys1 := model.systems[0]
	sharedPos := strings.Index(sys1, sharedRule)
	personalPos := strings.Index(sys1, personalRule)
	if sharedPos < 0 || personalPos < 0 || personalPos <= sharedPos {
		t.Fatalf("turn 1 ordering invalid: sharedPos=%d personalPos=%d", sharedPos, personalPos)
	}
	if !strings.Contains(sys1, "INITIAL_LESSON_V1") || !strings.Contains(sys1, "USER_MEM_PREF") || !strings.Contains(sys1, "PROJECT_SUMMARY_NOTE") {
		t.Fatalf("turn 1 missing expected memory entries:\n%s", sys1)
	}
	if est1 == nil {
		t.Fatalf("expected context estimate on turn 1")
	}
	var hasSharedFile, hasPersonalFile bool
	for _, f := range est1.MemoryFiles {
		if f.Kind == "conventions" && strings.HasSuffix(filepath.ToSlash(f.Path), "/AGENTS.md") {
			hasSharedFile = true
		}
		if f.Kind == "conventions" && filepath.ToSlash(f.Path) == filepath.ToSlash(savedPersonal.Path) {
			hasPersonalFile = true
		}
	}
	if !hasSharedFile || !hasPersonalFile {
		t.Fatalf("turn 1 context estimate missing convention files: %+v", est1.MemoryFiles)
	}

	// 4. 外部引擎编排在 worktree 跑一轮：验证包含「仅自己」且不重复塞入 AGENTS.md。
	sumExt, err := sessStore.CreateWithOptions(ctx, session.CreateOptions{CWD: worktreeDir})
	if err != nil {
		t.Fatal(err)
	}
	coreExt, _, _ := PrepareExternalModelContext(k, agent.TurnRequest{
		SessionID: sumExt.ID,
		Scope:     workspace.Scope{CWD: worktreeDir, DataDir: dataDir},
	}, false, nil)
	if !strings.Contains(coreExt, personalRule) {
		t.Fatalf("external engine core prompt missing personal rule:\n%s", coreExt)
	}
	if strings.Contains(coreExt, sharedRule) {
		t.Fatalf("external engine core prompt must not duplicate AGENTS.md:\n%s", coreExt)
	}

	// 5. 编辑 → 删除 → 恢复项目教训，并在同一内置会话连续发消息核验每轮抓取到的系统提示词。
	managed, err := memStore.ListManagedEntries(ctx, worktreeDir)
	if err != nil {
		t.Fatalf("ListManagedEntries: %v", err)
	}
	if len(managed.ProjectLessons) != 1 {
		t.Fatalf("expected 1 project lesson, got %d", len(managed.ProjectLessons))
	}
	lessonID := managed.ProjectLessons[0].ID

	clockNow = clockNow.Add(5 * time.Minute)
	const fakeSecret = "sk-proj-99887766554433221100aabbccddeeff11223344"
	editedText := "EDITED_LESSON_V2_PARA1\n\nEDITED_LESSON_V2_PARA2 with key " + fakeSecret + "\n\nEDITED_LESSON_V2_PARA3"
	edited, err := memStore.UpdateEntryContent(ctx, memory.UpdateEntryInput{
		Scope:      memory.ScopeProject,
		ProjectCWD: worktreeDir,
		ID:         lessonID,
		Content:    editedText,
	})
	if err != nil {
		t.Fatalf("UpdateEntryContent: %v", err)
	}
	if strings.Contains(edited.Content, fakeSecret) {
		t.Fatalf("edited lesson did not redact secret: %q", edited.Content)
	}

	// 第 2 轮：同一会话立即使用编辑后的多行内容（旧内容消失、无密钥明文）。
	if _, err := h.RunTurn(ctx, model, agent.TurnRequest{
		SessionID: sumBuiltin.ID,
		Text:      "turn 2 after edit",
		Scope:     workspace.Scope{CWD: mainRepo, DataDir: dataDir},
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("builtin turn 2 failed: %v", err)
	}
	sys2 := model.systems[1]
	if strings.Contains(sys2, "INITIAL_LESSON_V1") || !strings.Contains(sys2, "EDITED_LESSON_V2_PARA1") || !strings.Contains(sys2, "EDITED_LESSON_V2_PARA3") {
		t.Fatalf("turn 2 did not reflect edited multiline lesson:\n%s", sys2)
	}
	if strings.Contains(sys2, fakeSecret) {
		t.Fatalf("turn 2 leaked raw secret")
	}

	// 删除该教训并验证历史遮蔽回调触发、第 3 轮提示词不再包含它。
	clockNow = clockNow.Add(5 * time.Minute)
	delRes, err := memStore.DeleteEntry(ctx, memory.DeleteEntryInput{
		Scope:      memory.ScopeProject,
		ProjectCWD: worktreeDir,
		ID:         lessonID,
		Confirmed:  true,
	})
	if err != nil {
		t.Fatalf("DeleteEntry: %v", err)
	}
	if len(revokedEvents) != 1 || !slices.Contains(revokedEvents[0].EntryIDs, lessonID) {
		t.Fatalf("expected revocation callback for deleted lesson, got %+v", revokedEvents)
	}
	if _, err := h.RunTurn(ctx, model, agent.TurnRequest{
		SessionID: sumBuiltin.ID,
		Text:      "turn 3 after delete",
		Scope:     workspace.Scope{CWD: mainRepo, DataDir: dataDir},
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("builtin turn 3 failed: %v", err)
	}
	sys3 := model.systems[2]
	if strings.Contains(sys3, "EDITED_LESSON_V2_PARA1") {
		t.Fatalf("turn 3 still contained deleted lesson:\n%s", sys3)
	}

	// 恢复该教训：不还原已遮蔽历史（回调数仍为 1），第 4 轮提示词重新用上恢复后的多行内容。
	clockNow = clockNow.Add(5 * time.Minute)
	restored, err := memStore.RestoreEntry(ctx, memory.RestoreEntryInput{
		ProjectCWD: worktreeDir,
		Snapshot:   delRes.Snapshot,
	})
	if err != nil {
		t.Fatalf("RestoreEntry: %v", err)
	}
	if restored.UpdatedAt != edited.UpdatedAt || restored.Content != edited.Content {
		t.Fatalf("restored lesson mismatch: got=%+v want=%+v", restored, edited)
	}
	if len(revokedEvents) != 1 {
		t.Fatalf("restore must not alter revocation history events, got %d", len(revokedEvents))
	}
	if _, err := h.RunTurn(ctx, model, agent.TurnRequest{
		SessionID: sumBuiltin.ID,
		Text:      "turn 4 after restore",
		Scope:     workspace.Scope{CWD: mainRepo, DataDir: dataDir},
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("builtin turn 4 failed: %v", err)
	}
	sys4 := model.systems[3]
	if !strings.Contains(sys4, "EDITED_LESSON_V2_PARA1") || !strings.Contains(sys4, "EDITED_LESSON_V2_PARA3") {
		t.Fatalf("turn 4 missing restored multiline lesson:\n%s", sys4)
	}

	// 6. 核验真实 git status：主仓只有 AGENTS.md 一处变化，worktree 零未跟踪变化。
	mainStatus := strings.TrimSpace(runGitChecked(t, mainRepo, "status", "--porcelain"))
	wtStatus := strings.TrimSpace(runGitChecked(t, worktreeDir, "status", "--porcelain"))
	if mainStatus != "?? AGENTS.md" {
		t.Fatalf("expected main repo git status to be exactly '?? AGENTS.md', got %q", mainStatus)
	}
	if wtStatus != "" {
		t.Fatalf("expected worktree git status empty, got %q", wtStatus)
	}
	t.Logf("workflow verified: turn1_bytes=%d sharedPos=%d personalPos=%d extCore_bytes=%d revokedEvents=%d mainStatus=%q wtStatus=%q",
		len(sys1), sharedPos, personalPos, len(coreExt), len(revokedEvents), mainStatus, wtStatus)
}
