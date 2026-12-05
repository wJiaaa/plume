package sessions

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/gitutil"
)

func TestVisibilityIsolationLinkedGroupAndResolveTarget(t *testing.T) {
	ctx := context.Background()

	self := session.Summary{
		ID:        "s-root",
		Title:     "主开发会话",
		ProjectID: "proj-alpha",
		CWD:       "/repo/main",
		CreatedAt: 100,
		UpdatedAt: 500,
	}
	sameProject := session.Summary{
		ID:        "s-proj",
		Title:     "接口评审",
		ProjectID: "proj-alpha",
		CWD:       "/other/dir",
		CreatedAt: 120,
		UpdatedAt: 400,
	}
	sameRepoWT := session.Summary{
		ID:        "s-wt",
		Title:     "Worktree 调试",
		ProjectID: "proj-other",
		CWD:       "/repo/wt-feature/sub/pkg",
		CreatedAt: 130,
		UpdatedAt: 450,
	}
	linkedChild := session.Summary{
		ID:        "s-child-spawn",
		Title:     "文档整理",
		ProjectID: "proj-unrelated",
		CWD:       "/tmp/isolated",
		SpawnedFromMeta: &session.SpawnedFromInfo{
			SessionID: "s-root",
			Name:      "docs-worker",
		},
		CreatedAt: 200,
		UpdatedAt: 300,
	}
	linkedGrand := session.Summary{
		ID:    "s-grand-spawn",
		Title: "二级派生任务",
		SpawnedFromMeta: &session.SpawnedFromInfo{
			SessionID: "s-child-spawn",
			Name:      "grand-worker",
		},
		CreatedAt: 250,
		UpdatedAt: 260,
	}
	archivedSameProj := session.Summary{
		ID:        "s-archived",
		Title:     "已归档会话",
		ProjectID: "proj-alpha",
		CWD:       "/repo/main",
		Archived:  true,
		CreatedAt: 110,
	}
	realChild := session.Summary{
		ID:              "s-subagent",
		Title:           "子智能体",
		ProjectID:       "proj-alpha",
		CWD:             "/repo/main",
		ParentSessionID: "s-root",
		Owner:           "subagents",
		CreatedAt:       115,
	}
	standaloneHelper := session.Summary{
		ID:        "s-standalone",
		Title:     "独立助手",
		ProjectID: "proj-alpha",
		Owner:     "ssh-helper",
		CreatedAt: 118,
	}
	looseA := session.Summary{
		ID:        "s-loose-a",
		Title:     "散聊 A",
		CWD:       "/Users/alice",
		CreatedAt: 140,
	}
	looseB := session.Summary{
		ID:        "s-loose-b",
		Title:     "散聊 B",
		CWD:       "/Users/alice",
		CreatedAt: 150,
	}

	all := []session.Summary{
		self, sameProject, sameRepoWT, linkedChild, linkedGrand,
		archivedSameProj, realChild, standaloneHelper, looseA, looseB,
	}

	mockCommonDir := func(_ context.Context, cwd string) (string, error) {
		switch {
		case strings.HasPrefix(cwd, "/repo/"):
			return "/repo/main/.git", nil
		default:
			return "", nil
		}
	}

	// 1. 验证 s-root 可见集合：同项目 + 同 CommonDir(worktree/子目录) + 同源链，严格排除归档/子会话/独立助手/散聊。
	visible := VisiblePeers(ctx, self, all, mockCommonDir)
	gotIDs := make([]string, 0, len(visible))
	for _, s := range visible {
		gotIDs = append(gotIDs, s.ID)
	}
	wantIncluded := []string{"s-child-spawn", "s-grand-spawn", "s-wt", "s-proj"}
	if !slices.Equal(gotIDs, wantIncluded) {
		t.Fatalf("VisiblePeers mismatch: got=%v want=%v", gotIDs, wantIncluded)
	}

	// 2. 验证散聊 / 主目录无项目会话互相严格不可见。
	if looseVis := VisiblePeers(ctx, looseA, all, mockCommonDir); len(looseVis) != 0 {
		t.Fatalf("loose home chat must not see any peers, got=%v", looseVis)
	}

	// 3. 验证 LinkedGroup 沿 SpawnOriginID 双向 BFS 找出完整连通组并按 CreatedAt 升序稳定排序。
	groupFromGrand := LinkedGroup(linkedGrand, all)
	groupIDs := make([]string, 0, len(groupFromGrand))
	for _, s := range groupFromGrand {
		groupIDs = append(groupIDs, s.ID)
	}
	wantGroup := []string{"s-root", "s-child-spawn", "s-grand-spawn"}
	if !slices.Equal(groupIDs, wantGroup) {
		t.Fatalf("LinkedGroup mismatch: got=%v want=%v", groupIDs, wantGroup)
	}

	// 4. 验证归档或子会话本身看不到任何 peer。
	if len(VisiblePeers(ctx, archivedSameProj, all, mockCommonDir)) != 0 {
		t.Fatal("archived session must see no peers")
	}
	if len(VisiblePeers(ctx, realChild, all, mockCommonDir)) != 0 {
		t.Fatal("child session must see no peers")
	}

	// 5. 验证 ResolveTarget 支持 ID、地址 `name [id]`、短名、唯一标题前缀及歧义候选提示。
	if got, err := ResolveTarget("s-proj", visible); err != nil || got.ID != "s-proj" {
		t.Fatalf("resolve by exact ID failed: got=%+v err=%v", got, err)
	}
	if got, err := ResolveTarget("docs-worker [s-child-spawn]", visible); err != nil || got.ID != "s-child-spawn" {
		t.Fatalf("resolve by address failed: got=%+v err=%v", got, err)
	}
	if got, err := ResolveTarget("DOCS-WORKER", visible); err != nil || got.ID != "s-child-spawn" {
		t.Fatalf("resolve by short name failed: got=%+v err=%v", got, err)
	}
	if got, err := ResolveTarget("worktree", visible); err != nil || got.ID != "s-wt" {
		t.Fatalf("resolve by unique title prefix failed: got=%+v err=%v", got, err)
	}
	if _, err := ResolveTarget("s-loose-a", visible); !errors.Is(err, ErrTargetNotFound) {
		t.Fatalf("invisible loose session must return ErrTargetNotFound, got=%v", err)
	}

	// 歧义标题前缀必须返回 ErrAmbiguousTarget 并列出全部候选。
	ambVisible := []session.Summary{
		{ID: "s-api-1", Title: "Backend API", SpawnedFromMeta: &session.SpawnedFromInfo{SessionID: "s-root", Name: "api-1"}},
		{ID: "s-api-2", Title: "Backend Auth", SpawnedFromMeta: &session.SpawnedFromInfo{SessionID: "s-root", Name: "api-2"}},
	}
	_, ambErr := ResolveTarget("Backend", ambVisible)
	if !errors.Is(ambErr, ErrAmbiguousTarget) {
		t.Fatalf("expected ErrAmbiguousTarget, got=%v", ambErr)
	}
	if !strings.Contains(ambErr.Error(), "s-api-1") || !strings.Contains(ambErr.Error(), "s-api-2") {
		t.Fatalf("ambiguous error must list candidate IDs, got=%q", ambErr.Error())
	}
}

func TestVisibilityRealGitWorktreeCommonDir(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary unavailable")
	}
	ctx := context.Background()
	tmp := t.TempDir()
	mainRepo := filepath.Join(tmp, "main-repo")
	if err := os.MkdirAll(filepath.Join(mainRepo, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}

	runGit := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=PlumeTest",
			"GIT_AUTHOR_EMAIL=test@plume.local",
			"GIT_COMMITTER_NAME=PlumeTest",
			"GIT_COMMITTER_EMAIL=test@plume.local",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}

	runGit(mainRepo, "init")
	if err := os.WriteFile(filepath.Join(mainRepo, "README.md"), []byte("hello\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(mainRepo, "add", "README.md")
	runGit(mainRepo, "commit", "-m", "init")

	wtDir := filepath.Join(tmp, "wt-branch")
	info, err := gitutil.AddWorktree(ctx, mainRepo, "plume/test-wt", wtDir)
	if err != nil {
		t.Fatalf("AddWorktree failed: %v", err)
	}
	t.Cleanup(func() { _ = gitutil.RemoveWorktree(ctx, mainRepo, info.Path, true) })

	nonRepoDir := filepath.Join(tmp, "plain-dir")
	if err := os.MkdirAll(nonRepoDir, 0o755); err != nil {
		t.Fatal(err)
	}

	sMain := session.Summary{ID: "s-main", Title: "Main", CWD: filepath.Join(mainRepo, "sub")}
	sWT := session.Summary{ID: "s-wt", Title: "WT", CWD: info.Path}
	sPlain := session.Summary{ID: "s-plain", Title: "Plain", CWD: nonRepoDir}

	vis := VisiblePeers(ctx, sMain, []session.Summary{sMain, sWT, sPlain}, nil)
	if len(vis) != 1 || vis[0].ID != "s-wt" {
		t.Fatalf("expected only worktree session visible via gitutil.CommonDir, got=%+v", vis)
	}
}

func TestReadSessionPaginationAndQuery(t *testing.T) {
	sum := session.Summary{ID: "s-target", Title: "架构讨论"}
	recs := []session.Record{
		{Seq: 0, Message: llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "<env>internal</env>"}}, Synthetic: true}},
		{Seq: 1, Message: llm.Message{Role: llm.RoleUser, DisplayText: "第一个问题：auth token 超时怎么处理？", Content: []llm.Content{{Type: "text", Text: "raw"}}}},
		{Seq: 2, Message: llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "建议给 auth token 增加 refresh 机制并缩短有效期。"}}}},
		{Seq: 3, Message: llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "好的，数据库迁移脚本放哪里？"}}}},
		{Seq: 4, Message: llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "迁移脚本放 schema.go，注意校验 auth 表索引。"}}}},
		{Seq: 5, Message: llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "请同步确认权限边界"}}, Synthetic: true}, Peer: &session.RecordPeerMeta{FromSessionID: "s-peer", FromLabel: "安全评审"}},
	}

	// 1. 验证默认跳过纯内部 Synthetic 消息，但保留带 Peer 元数据的消息。
	allPage := ReadSessionRecords(sum, recs, ReadOptions{})
	if allPage.MaxChars != DefaultMaxChars {
		t.Fatalf("expected DefaultMaxChars=%d, got=%d", DefaultMaxChars, allPage.MaxChars)
	}
	if allPage.TotalRecords != 5 || allPage.Returned != 5 || allPage.HasMore {
		t.Fatalf("unexpected full page stats: %+v", allPage)
	}
	if allPage.Entries[4].Role != "peer:安全评审" {
		t.Fatalf("expected peer role label, got=%q", allPage.Entries[4].Role)
	}

	// 2. 验证按 maxChars 分页（head 方向）与续页 NextOffset。
	page1 := ReadSessionRecords(sum, recs, ReadOptions{Start: "head", Offset: 0, MaxChars: 45})
	if page1.Returned == 0 || !page1.HasMore || page1.NextOffset != page1.Returned {
		t.Fatalf("unexpected page1: %+v", page1)
	}
	page2 := ReadSessionRecords(sum, recs, ReadOptions{Start: "head", Offset: page1.NextOffset, MaxChars: 45})
	if page2.Returned == 0 || page2.Entries[0].Seq <= page1.Entries[len(page1.Entries)-1].Seq {
		t.Fatalf("page2 must advance strictly after page1: p1=%+v p2=%+v", page1.Entries, page2.Entries)
	}

	// 3. 验证 tail 方向取最新 N 条并在页内保持正序输出。
	tailPage := ReadSessionRecords(sum, recs, ReadOptions{Start: "tail", Limit: 2})
	if tailPage.Returned != 2 || !tailPage.HasMore || tailPage.NextOffset != 2 {
		t.Fatalf("unexpected tailPage: %+v", tailPage)
	}
	if tailPage.Entries[0].Seq != 4 || tailPage.Entries[1].Seq != 5 {
		t.Fatalf("tail page must return [seq=4, seq=5] in chronological order, got=%+v", tailPage.Entries)
	}

	// 4. 验证关键词多词 AND 大小写不敏感过滤。
	qPage := ReadSessionRecords(sum, recs, ReadOptions{Query: "AUTH token"})
	if qPage.TotalMatched != 2 || qPage.Returned != 2 {
		t.Fatalf("expected 2 matches for 'AUTH token', got=%+v", qPage)
	}
	if qPage.Entries[0].Seq != 1 || qPage.Entries[1].Seq != 2 {
		t.Fatalf("unexpected matched seqs: %+v", qPage.Entries)
	}

	// 5. 验证单条超长消息不会卡死分页，会被截断标记 Truncated=true。
	tinyPage := ReadSessionRecords(sum, recs, ReadOptions{Start: "head", Offset: 0, MaxChars: 8})
	if tinyPage.Returned != 1 || !tinyPage.Entries[0].Truncated {
		t.Fatalf("oversized first entry must truncate instead of stalling: %+v", tinyPage)
	}
}

func TestPromptHookOriginAndStaticRosterNoDynamicState(t *testing.T) {
	origin := session.Summary{ID: "s-origin", Title: "主设计", CreatedAt: 100}
	workerA := session.Summary{
		ID:        "s-a",
		Title:     "后端实现",
		CreatedAt: 200,
		SpawnedFromMeta: &session.SpawnedFromInfo{
			SessionID:  "s-origin",
			Name:       "backend",
			ReportBack: true,
		},
	}
	workerB := session.Summary{
		ID:        "s-b",
		Title:     "前端联调",
		CreatedAt: 300,
		SpawnedFromMeta: &session.SpawnedFromInfo{
			SessionID: "s-origin",
			Name:      "frontend",
		},
	}
	solo := session.Summary{ID: "s-solo", Title: "独立散聊", CreatedAt: 400}

	all := []session.Summary{origin, workerA, workerB, solo}
	var statusPhase atomic.Int32

	svc := NewService(HostDeps{
		ListSessions: func(context.Context) ([]session.Summary, error) { return all, nil },
		LiveStatus: func(sid string) SessionLiveInfo {
			if statusPhase.Load() == 0 {
				return SessionLiveInfo{Running: true, CurrentTodo: "步骤一"}
			}
			return SessionLiveInfo{WaitingApproval: true, WaitingReason: "rm -rf", CurrentTodo: "步骤二"}
		},
	})
	hook := svc.PromptHook()

	// 1. ORIGIN_SECTION：派生会话注入静态来源指引与 reportBack 收尾答复提示。
	staticSecs := hook.StaticPromptSections(agent.PromptHookContext{SessionID: workerA.ID})
	if len(staticSecs) != 1 || staticSecs[0].ID != OriginSectionID {
		t.Fatalf("expected 1 ORIGIN_SECTION, got=%+v", staticSecs)
	}
	for _, want := range []string{"主设计 [s-origin]", "read_session", "report-back", "send_message"} {
		if !strings.Contains(staticSecs[0].Text, want) {
			t.Fatalf("ORIGIN_SECTION missing %q:\n%s", want, staticSecs[0].Text)
		}
	}

	// 来源会话已归档时，不注入 ORIGIN_SECTION。
	archivedOrigin := origin
	archivedOrigin.Archived = true
	if _, ok := BuildOriginSection(workerA, []session.Summary{archivedOrigin, workerA}); ok {
		t.Fatal("ORIGIN_SECTION must not be emitted when origin is archived")
	}

	// 子会话绝不注入 ORIGIN_SECTION 或 ROSTER_SECTION。
	if secs := hook.StaticPromptSections(agent.PromptHookContext{SessionID: workerA.ID, IsChild: true}); len(secs) != 0 {
		t.Fatalf("child session must not receive ORIGIN_SECTION, got=%+v", secs)
	}
	if secs := hook.DynamicPromptSections(agent.PromptHookContext{SessionID: workerA.ID, IsChild: true}); len(secs) != 0 {
		t.Fatalf("child session must not receive ROSTER_SECTION, got=%+v", secs)
	}

	// 独立无关联会话不注入 ROSTER_SECTION。
	if secs := hook.DynamicPromptSections(agent.PromptHookContext{SessionID: solo.ID}); len(secs) != 0 {
		t.Fatalf("solo session must not receive ROSTER_SECTION, got=%+v", secs)
	}

	// 2. ROSTER_SECTION：只含稳定称呼与 ID，严禁含任何动态状态，状态变化前后字节级完全一致！
	rosterBefore := hook.DynamicPromptSections(agent.PromptHookContext{SessionID: workerA.ID})
	statusPhase.Store(1)
	rosterAfter := hook.DynamicPromptSections(agent.PromptHookContext{SessionID: workerA.ID})

	if len(rosterBefore) != 1 || len(rosterAfter) != 1 || rosterBefore[0].ID != RosterSectionID {
		t.Fatalf("expected single ROSTER_SECTION, before=%+v after=%+v", rosterBefore, rosterAfter)
	}
	if rosterBefore[0].Text != rosterAfter[0].Text {
		t.Fatalf("ROSTER_SECTION changed across live status transitions (breaks KV cache):\nbefore:\n%s\nafter:\n%s",
			rosterBefore[0].Text, rosterAfter[0].Text)
	}
	text := rosterBefore[0].Text
	for _, want := range []string{"Linked sessions", "主设计 [s-origin]", "frontend — 前端联调 [s-b]"} {
		if !strings.Contains(text, want) {
			t.Fatalf("ROSTER_SECTION missing %q:\n%s", want, text)
		}
	}
	for _, forbidden := range []string{"working", "waiting", "idle", "干活", "等人", "闲着", "步骤一", "步骤二", "rm -rf"} {
		if strings.Contains(strings.ToLower(text), strings.ToLower(forbidden)) {
			t.Fatalf("ROSTER_SECTION must NEVER contain dynamic runtime state %q:\n%s", forbidden, text)
		}
	}
}
