package sidechat

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/guard"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/gitutil"
)

func openTestSessionStore(t *testing.T) *session.Store {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "sessions.db")
	st, err := session.Open(context.Background(), dbPath)
	if err != nil {
		t.Fatalf("open session store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestBindingStoreAtomicPersistenceClosedGuardAndKeepOnly(t *testing.T) {
	dir := t.TempDir()
	bs, err := NewBindingStore(dir)
	if err != nil {
		t.Fatalf("NewBindingStore: %v", err)
	}

	// 1. 空标签（Side == nil）必须显式落盘为 null，防止误认领。
	emptyBind, err := bs.Open("tab-empty", "parent-1")
	if err != nil {
		t.Fatalf("Open empty tab: %v", err)
	}
	if emptyBind.Side != nil || emptyBind.Parent != "parent-1" {
		t.Fatalf("unexpected empty binding: %+v", emptyBind)
	}
	diskPath := filepath.Join(dir, "plugins", PluginID, "bindings.json")
	raw, err := os.ReadFile(diskPath)
	if err != nil {
		t.Fatalf("read bindings.json: %v", err)
	}
	if !strings.Contains(string(raw), `"side": null`) {
		t.Fatalf("expected explicit null side in bindings.json, got:\n%s", string(raw))
	}

	// 2. 绑定侧边子会话、多标签顺序与重启恢复。
	if _, err := bs.Bind("tab-1", "parent-1", "side-1"); err != nil {
		t.Fatalf("Bind tab-1: %v", err)
	}
	if _, err := bs.Bind("tab-2", "parent-1", "side-2"); err != nil {
		t.Fatalf("Bind tab-2: %v", err)
	}
	if first, ok := bs.FirstTab("parent-1"); !ok || first.TabID != "tab-empty" {
		t.Fatalf("expected earliest tab-empty, got %+v ok=%v", first, ok)
	}

	// 3. 关闭标签记入内存 closed 集合，迟到 Bind/Open 不可复活。
	removed, existed, err := bs.Close("tab-2")
	if err != nil || !existed || removed.SideID() != "side-2" {
		t.Fatalf("Close tab-2 failed: removed=%+v existed=%v err=%v", removed, existed, err)
	}
	if _, err := bs.Bind("tab-2", "parent-1", "side-2"); !errors.Is(err, ErrTabClosed) {
		t.Fatalf("expected ErrTabClosed on late Bind, got %v", err)
	}
	if _, err := bs.Open("tab-2", "parent-1"); !errors.Is(err, ErrTabClosed) {
		t.Fatalf("expected ErrTabClosed on late Open, got %v", err)
	}

	// 4. 重启后加载磁盘文件，并执行 KeepOnly 清理孤儿绑定。
	bs2, err := NewBindingStore(dir)
	if err != nil {
		t.Fatalf("reload BindingStore: %v", err)
	}
	if _, err := bs2.Bind("tab-orphan-parent", "dead-parent", "side-x"); err != nil {
		t.Fatalf("Bind orphan parent: %v", err)
	}
	if _, err := bs2.Bind("tab-orphan-side", "parent-1", "dead-side"); err != nil {
		t.Fatalf("Bind orphan side: %v", err)
	}
	live := map[string]bool{"parent-1": true, "side-1": true}
	pruned, err := bs2.KeepOnly(live)
	if err != nil || pruned != 2 {
		t.Fatalf("expected 2 orphans pruned, got pruned=%d err=%v", pruned, err)
	}
	if _, ok := bs2.Get("tab-1"); !ok {
		t.Fatal("live binding tab-1 should survive KeepOnly")
	}
	if b, ok := bs2.Get("tab-empty"); !ok || b.Side != nil {
		t.Fatalf("live empty binding tab-empty should survive KeepOnly, got %+v ok=%v", b, ok)
	}

	// 5. 并发压力测试（配合 -race 验证无数据竞争与原子 rename 不损毁 JSON）。
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			tid := "concurrent-" + string(rune('a'+idx))
			_, _ = bs2.Open(tid, "parent-1")
			_, _ = bs2.Bind(tid, "parent-1", "side-"+string(rune('a'+idx)))
			_, _ = bs2.Get(tid)
			_, _, _ = bs2.Close(tid)
		}(i)
	}
	wg.Wait()
	if _, err := NewBindingStore(dir); err != nil {
		t.Fatalf("bindings.json corrupted after concurrent writes: %v", err)
	}
}

func TestMarksRewindDeltaBudgetAndScanPagination(t *testing.T) {
	dir := t.TempDir()
	ms, err := NewMarkStore(dir)
	if err != nil {
		t.Fatalf("NewMarkStore: %v", err)
	}

	// 构造超出 12000 字符预算的主会话历史，验证增量截断保留最新条目且严格不超过 12000 字符。
	big := strings.Repeat("架构评审记录内容。", 400) // ~3600 runes
	recs := []session.Record{
		{Seq: 0, Message: llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "EARLIEST-0 " + big}}}},
		{Seq: 1, Message: llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "MID-1 " + big}}}},
		{Seq: 2, Message: llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "MID-2 " + big}}}},
		{Seq: 3, Message: llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "MID-3 " + big}}}},
		{Seq: 4, Message: llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "LATEST-4 final question"}}}},
	}
	delta := ExtractMainDelta(recs, ReadMark{ParentID: "p1", LastSeq: -1}, MaxDeltaChars)
	if !delta.HasDelta || !delta.Truncated || delta.OmittedCount == 0 {
		t.Fatalf("expected truncated delta, got %+v", delta)
	}
	if runeLen(delta.Text) > MaxDeltaChars {
		t.Fatalf("delta exceeded 12000 runes: got %d", runeLen(delta.Text))
	}
	if !strings.Contains(delta.Text, "LATEST-4") || !strings.Contains(delta.Text, "read_main_chat") {
		t.Fatalf("expected latest entry and read_main_chat hint, got:\n%s", delta.Text)
	}
	if err := ms.Set("side-1", delta.NextMark); err != nil {
		t.Fatalf("Set mark: %v", err)
	}

	// 再次无新消息提取：HasDelta 必须为 false。
	saved, ok := ms.Get("side-1")
	if !ok || saved.LastSeq != 4 {
		t.Fatalf("expected saved mark LastSeq=4, got %+v ok=%v", saved, ok)
	}
	noDelta := ExtractMainDelta(recs, saved, MaxDeltaChars)
	if noDelta.HasDelta {
		t.Fatalf("expected empty delta when no new messages, got %q", noDelta.Text)
	}

	// 模拟主会话撤回/编辑截断：只剩 seq 0..1 且 seq 1 文本被编辑改写。
	truncatedRecs := []session.Record{
		recs[0],
		{Seq: 1, Message: llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "EDITED-1 new answer"}}}},
	}
	if err := ms.OnParentTruncated("p1", truncatedRecs); err != nil {
		t.Fatalf("OnParentTruncated: %v", err)
	}
	rewoundMark, _ := ms.Get("side-1")
	if rewoundMark.LastSeq > 1 {
		t.Fatalf("expected mark rewound to <=1, got %+v", rewoundMark)
	}

	// 直接传入旧水位调用 ExtractMainDelta 亦必须自动检测回退并重演。
	rewoundDelta := ExtractMainDelta(truncatedRecs, saved, MaxDeltaChars)
	if !rewoundDelta.Rewound || !strings.Contains(rewoundDelta.Text, "EDITED-1 new answer") {
		t.Fatalf("expected rewound delta containing edited entry, got %+v", rewoundDelta)
	}

	// ScanMainChat 分页与关键词搜索校验（12000 字/页上限）。
	page := ScanMainChat(recs, ScanRequest{Query: "LATEST-4", MaxChars: 99999})
	if page.TotalMatches != 1 || page.Returned != 1 || !strings.Contains(page.Content, "LATEST-4") {
		t.Fatalf("unexpected query scan page: %+v", page)
	}
	pageLatest := ScanMainChat(recs, ScanRequest{Start: "latest", Offset: 0, Limit: 2, MaxChars: DefaultPageChars})
	if pageLatest.Returned != 2 || !pageLatest.HasMore || runeLen(pageLatest.Content) > DefaultPageChars {
		t.Fatalf("unexpected latest page: %+v", pageLatest)
	}

	// marks.json 重启持久化与 KeepOnly。
	ms2, err := NewMarkStore(dir)
	if err != nil {
		t.Fatalf("reload MarkStore: %v", err)
	}
	if pruned, err := ms2.KeepOnly(map[string]bool{"p1": true}); err != nil || pruned != 1 {
		t.Fatalf("expected dead side-1 mark pruned, got pruned=%d err=%v", pruned, err)
	}
}

func TestSideChatChangesNotifyOnceAndReAlertAfterSideTruncate(t *testing.T) {
	ctx := context.Background()
	store := openTestSessionStore(t)
	parent, err := store.CreateInProject(ctx, "proj-1", t.TempDir())
	if err != nil {
		t.Fatalf("create parent: %v", err)
	}
	side, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ParentID: parent.ID,
		Owner:    OwnerID,
		Kind:     "sidechat",
	})
	if err != nil {
		t.Fatalf("create side child: %v", err)
	}

	// 侧边聊天修改了 pkg/foo.go。
	_, err = store.AppendReturningSeq(ctx, side.ID, llm.Message{
		Role: llm.RoleUser,
		Content: []llm.Content{{
			Type:      "tool_result",
			ToolUseID: "call-edit-1",
			Name:      "edit",
			Changes:   &llm.FileChangeRef{Paths: []string{"pkg/foo.go"}},
		}},
	})
	if err != nil {
		t.Fatalf("append side edit: %v", err)
	}

	tracker := NewChangeTracker()
	// 1. 首次提醒主会话。
	notice1 := tracker.BuildParentNotice(ctx, store, parent.ID)
	if !strings.Contains(notice1, "<side-chat-changes>") || !strings.Contains(notice1, "pkg/foo.go") {
		t.Fatalf("expected first <side-chat-changes> notice, got %q", notice1)
	}
	// 2. 无新改动时同一批改动只提醒一次。
	if notice2 := tracker.BuildParentNotice(ctx, store, parent.ID); notice2 != "" {
		t.Fatalf("expected duplicate change notice suppressed, got %q", notice2)
	}

	// 3. 侧边聊天被撤回/编辑截断后，下次必须重发一次 <side-chat-changes> 提醒主会话重读。
	if _, err := store.TruncateFrom(ctx, side.ID, 0); err != nil {
		t.Fatalf("truncate side session: %v", err)
	}
	tracker.OnSideTruncated(parent.ID, side.ID)
	notice3 := tracker.BuildParentNotice(ctx, store, parent.ID)
	if !strings.Contains(notice3, "<side-chat-changes>") || !strings.Contains(notice3, "reverted or truncated") || !strings.Contains(notice3, "pkg/foo.go") {
		t.Fatalf("expected re-alert notice after side-chat truncation, got %q", notice3)
	}
	// 4. 重发一次后再次调用不重复刷屏。
	if notice4 := tracker.BuildParentNotice(ctx, store, parent.ID); notice4 != "" {
		t.Fatalf("expected no repeated alert after re-alert delivered, got %q", notice4)
	}
}

type stubParentController struct {
	mu         sync.Mutex
	status     ParentStatus
	stopped    int
	resumed    int
	store      *session.Store
	enqueued   []session.QueueItem
	synthNotes []string
	clearedCnt int
}

func (s *stubParentController) Status(string) ParentStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

func (s *stubParentController) Stop(context.Context, string) error {
	s.mu.Lock()
	s.stopped++
	s.status.Running = false
	s.mu.Unlock()
	return nil
}

func (s *stubParentController) Resume(context.Context, string) error {
	s.mu.Lock()
	s.resumed++
	s.status.Running = true
	s.mu.Unlock()
	return nil
}

func (s *stubParentController) EnqueueFromChild(ctx context.Context, parentID, childID, title, instruction string) (session.QueueItem, error) {
	item, err := s.store.Enqueue(ctx, parentID, session.QueueItem{
		Text:        instruction,
		Preview:     title,
		DisplayText: instruction,
		Origin:      "child",
		ChildID:     childID,
		FromPlugin:  PluginID,
	})
	if err != nil {
		return session.QueueItem{}, err
	}
	s.mu.Lock()
	s.enqueued = append(s.enqueued, item)
	s.mu.Unlock()
	return item, nil
}

func (s *stubParentController) ClearChildQueue(ctx context.Context, parentID string) (int, error) {
	n := clearChildQueueInStore(ctx, s.store, parentID)
	s.mu.Lock()
	s.clearedCnt += n
	s.mu.Unlock()
	return n, nil
}

func (s *stubParentController) AppendSyntheticNote(ctx context.Context, parentID, text string) error {
	_, err := s.store.AppendRecord(ctx, parentID, session.Record{
		Origin:     "child",
		FromPlugin: PluginID,
		Message: llm.Message{
			Role:      llm.RoleUser,
			Synthetic: true,
			Timestamp: time.Now().UnixMilli(),
			Content:   []llm.Content{{Type: "text", Text: text}},
		},
	})
	if err == nil {
		s.mu.Lock()
		s.synthNotes = append(s.synthNotes, text)
		s.mu.Unlock()
	}
	return err
}

func initGitRepoWithWorktree(t *testing.T) (repoDir, wtDir string) {
	t.Helper()
	base := t.TempDir()
	repoDir = filepath.Join(base, "repo")
	wtDir = filepath.Join(base, "wt-feature")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit := func(dir string, args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Tester", "GIT_AUTHOR_EMAIL=t@example.com",
			"GIT_COMMITTER_NAME=Tester", "GIT_COMMITTER_EMAIL=t@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	runGit(repoDir, "init")
	if err := os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(repoDir, "add", "README.md")
	runGit(repoDir, "commit", "-m", "init")
	if _, err := gitutil.AddWorktree(context.Background(), repoDir, "feature-sidechat", wtDir); err != nil {
		t.Fatalf("AddWorktree: %v", err)
	}
	return repoDir, wtDir
}

func TestToolsBoundariesControlDispatchSendAndPromptHook(t *testing.T) {
	ctx := context.Background()
	store := openTestSessionStore(t)
	repoDir, wtDir := initGitRepoWithWorktree(t)

	parent, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ProjectID: "proj-a",
		CWD:       repoDir,
		Title:     "重构架构主会话",
	})
	if err != nil {
		t.Fatal(err)
	}
	side, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ParentID: parent.ID,
		Owner:    OwnerID,
		Kind:     "sidechat",
		CWD:      repoDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	otherPluginChild, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ParentID: parent.ID,
		Owner:    "plume.subagents",
		Kind:     "subagent",
	})
	if err != nil {
		t.Fatal(err)
	}
	peerSameWT, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ProjectID: "proj-other",
		CWD:       wtDir,
		Title:     "Worktree 兄弟会话",
	})
	if err != nil {
		t.Fatal(err)
	}
	peerUnrelated, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ProjectID: "",
		CWD:       t.TempDir(),
		Title:     "无关散聊",
	})
	if err != nil {
		t.Fatal(err)
	}
	peerSpawned, err := store.CreateWithOptions(ctx, session.CreateOptions{
		CWD:   t.TempDir(),
		Title: "派生子任务会话",
		SpawnedFrom: &session.SpawnedFromInfo{
			SessionID: parent.ID,
			Name:      "worker-api",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. AllowToolForSession 严格仅放行 Owner == "plume.side-chat" 的真子会话。
	for _, name := range []string{ToolReadMainChat, ToolControlMain, ToolDispatchTask, ToolSendToSession} {
		if !AllowToolForSession(store, nil, side.ID, name) {
			t.Fatalf("side-chat child must be allowed tool %s", name)
		}
		if AllowToolForSession(store, nil, parent.ID, name) {
			t.Fatalf("top-level session must NOT be allowed side-chat tool %s", name)
		}
		if AllowToolForSession(store, nil, otherPluginChild.ID, name) {
			t.Fatalf("subagent child must NOT be allowed side-chat tool %s", name)
		}
	}
	if !AllowToolForSession(store, nil, parent.ID, "read") {
		t.Fatal("non-side-chat tool should not be blocked by side-chat filter")
	}

	// 装配工具依赖。
	childTasks := delivery.NewChildTaskTracker()
	ledger := delivery.NewLetterLedger()
	hub := delivery.NewCollabHub(delivery.CollabHubOptions{Ledger: ledger})
	defer hub.Close()
	pacer := guard.NewPeerPacer()
	parentCtrl := &stubParentController{
		store:  store,
		status: ParentStatus{Running: true, Title: parent.Title},
	}
	tools := NewTools(ToolDeps{
		Store:        store,
		Parent:       parentCtrl,
		ChildTasks:   childTasks,
		LetterLedger: ledger,
		CollabHub:    hub,
		PeerPacer:    pacer,
	})
	byName := map[string]agent.Tool{}
	for _, tl := range tools {
		byName[tl.Definition().Name] = tl
		mp, ok := tl.(agent.ToolMetadataProvider)
		if !ok || mp.Meta().Plugin != PluginID || !mp.Meta().Builtin {
			t.Fatalf("tool %s missing Builtin/Plugin ToolMeta", tl.Definition().Name)
		}
	}

	sideTC := &agent.ToolContext{SessionID: side.ID, CallID: "call-1", Store: store}

	// 2. 写入主会话历史并用 read_main_chat 分页读取。
	_, _ = store.AppendReturningSeq(ctx, parent.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: "请把侧边聊天的权限矩阵收紧"}},
	})
	readOut := byName[ToolReadMainChat].Execute(ctx, sideTC, json.RawMessage(`{"query":"权限矩阵"}`))
	if readOut.IsError || !strings.Contains(readOut.Content, "权限矩阵") {
		t.Fatalf("read_main_chat failed: %+v", readOut)
	}

	// 3. dispatch_task: direct=true 直接入父队列并登记 ChildTasks；direct=false 留交办卡。
	directOut := byName[ToolDispatchTask].Execute(ctx, sideTC, json.RawMessage(`{"title":"修复竞态","instruction":"为缓存加互斥锁","direct":true}`))
	if directOut.IsError {
		t.Fatalf("dispatch_task direct failed: %+v", directOut)
	}
	if tasks := childTasks.ListForChild(side.ID); len(tasks) != 1 || tasks[0].Status != delivery.ChildTaskQueued {
		t.Fatalf("expected 1 queued child task, got %+v", tasks)
	}
	cardOut := byName[ToolDispatchTask].Execute(ctx, sideTC, json.RawMessage(`{"title":"补充文档","instruction":"写完架构说明"}`))
	if cardOut.IsError {
		t.Fatalf("dispatch_task card failed: %+v", cardOut)
	}
	var cardPayload DispatchCardPayload
	if err := json.Unmarshal(cardOut.Details, &cardPayload); err != nil || cardPayload.Mode != "card" {
		t.Fatalf("expected DispatchCard mode=card, got %s err=%v", string(cardOut.Details), err)
	}

	// 同时给父会话加一条普通用户排队项，确认 discardPlan 仅清 origin:"child" 不误删用户普通排队。
	_, _ = store.Enqueue(ctx, parent.ID, session.QueueItem{Text: "用户自己排的话", Origin: "user"})

	// 4. control_main: pause + discardPlan 清 origin:"child" 队列、作废 ChildTasks、写 synthetic 取消声明。
	pauseOut := byName[ToolControlMain].Execute(ctx, sideTC, json.RawMessage(`{"action":"pause","discardPlan":true}`))
	if pauseOut.IsError {
		t.Fatalf("control_main pause failed: %+v", pauseOut)
	}
	if parentCtrl.stopped != 1 || parentCtrl.clearedCnt != 1 {
		t.Fatalf("expected stopped=1 clearedCnt=1, got stopped=%d cleared=%d", parentCtrl.stopped, parentCtrl.clearedCnt)
	}
	if q, _ := store.ListQueue(ctx, parent.ID); len(q) != 1 || q[0].Origin != "user" {
		t.Fatalf("discardPlan should keep user queue items and clear origin=child, got %+v", q)
	}
	if tasks := childTasks.ListForParent(parent.ID); len(tasks) != 1 || tasks[0].Status != delivery.ChildTaskCancelled {
		t.Fatalf("discardPlan must cancel pending ChildTasks, got %+v", tasks)
	}
	if len(parentCtrl.synthNotes) != 1 {
		t.Fatalf("expected synthetic cancellation note written to parent, got %+v", parentCtrl.synthNotes)
	}
	resumeOut := byName[ToolControlMain].Execute(ctx, sideTC, json.RawMessage(`{"action":"resume"}`))
	if resumeOut.IsError || parentCtrl.resumed != 1 {
		t.Fatalf("control_main resume failed: %+v resumed=%d", resumeOut, parentCtrl.resumed)
	}

	// 5. send_to_session: 同 Git CommonDir（worktree）与 SpawnOriginID 放行，发件人显示「主会话名（侧边聊天）」，无关散聊拒绝，30s 原文去重生效。
	sendWT := byName[ToolSendToSession].Execute(ctx, sideTC, json.RawMessage(`{"to":"`+peerSameWT.ID+`","message":"请同步检查 worktree 构建"}`))
	if sendWT.IsError {
		t.Fatalf("send_to_session across shared git worktree failed: %+v", sendWT)
	}
	if !strings.Contains(sendWT.Content, "重构架构主会话（侧边聊天）") {
		t.Fatalf("expected formatted side-chat sender label, got %q", sendWT.Content)
	}
	if recs := ledger.ListForSession(peerSameWT.ID); len(recs) != 1 || recs[0].Letter.FromLabel != "重构架构主会话（侧边聊天）" {
		t.Fatalf("unexpected letter ledger entry: %+v", recs)
	}
	// 同文重复发送被 PeerPacer 拦截。
	dupOut := byName[ToolSendToSession].Execute(ctx, sideTC, json.RawMessage(`{"to":"`+peerSameWT.ID+`","message":"请同步检查 worktree 构建"}`))
	if !dupOut.IsError {
		t.Fatalf("expected duplicate peer message rejected by PeerPacer, got %+v", dupOut)
	}
	// SpawnOriginID 短名路由放行。
	sendSpawn := byName[ToolSendToSession].Execute(ctx, sideTC, json.RawMessage(`{"to":"worker-api","message":"请补充接口契约"}`))
	if sendSpawn.IsError || !strings.Contains(sendSpawn.Content, peerSpawned.ID) {
		t.Fatalf("send_to_session to spawn-linked peer %s failed: %+v", peerSpawned.ID, sendSpawn)
	}
	// 无关散聊必须被拒绝。
	sendUnrelated := byName[ToolSendToSession].Execute(ctx, sideTC, json.RawMessage(`{"to":"`+peerUnrelated.ID+`","message":"越权探测"}`))
	if !sendUnrelated.IsError {
		t.Fatalf("expected unrelated session rejected, got %+v", sendUnrelated)
	}

	// 6. PromptHook: 侧边聊天注入静态身份 + 主会话增量 + 主会话 Plan 只读自动同步拦截写工具。
	marks, _ := NewMarkStore("")
	changes := NewChangeTracker()
	planMode := true
	hook := NewHook(HookDeps{
		Store:      store,
		Marks:      marks,
		Changes:    changes,
		IsPlanMode: func(sid string) bool { return sid == parent.ID && planMode },
	})
	pctx := agent.PromptHookContext{SessionID: side.ID, ParentID: parent.ID, IsChild: true}
	statics := hook.PromptHook.StaticPromptSections(pctx)
	if len(statics) != 1 || statics[0].ID != "sidechat:identity" {
		t.Fatalf("unexpected static sections: %+v", statics)
	}
	dyns := hook.PromptHook.DynamicPromptSections(pctx)
	foundDelta, foundRO := false, false
	for _, s := range dyns {
		if s.ID == "sidechat:main_delta" && strings.Contains(s.Text, "权限矩阵") {
			foundDelta = true
		}
		if s.ID == "sidechat:readonly_sync" {
			foundRO = true
		}
	}
	if !foundDelta || !foundRO {
		t.Fatalf("expected both main_delta and readonly_sync sections, got %+v", dyns)
	}
	// Plan 只读同步拦截写工具，但放行 read_main_chat 与只读 dispatch_task(direct=false)。
	if blocked := hook.BeforeTool(ctx, sideTC, llm.Content{Name: "write", Input: json.RawMessage(`{"path":"a.go"}`)}); blocked == nil || !blocked.IsError {
		t.Fatalf("expected write tool blocked when parent in Plan Mode, got %+v", blocked)
	}
	if allowed := hook.BeforeTool(ctx, sideTC, llm.Content{Name: ToolReadMainChat}); allowed != nil {
		t.Fatalf("read_main_chat should stay allowed in Plan Mode, got %+v", allowed)
	}
}
