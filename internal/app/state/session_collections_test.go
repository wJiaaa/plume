// session_collections_test.go 覆盖 U01（会话摘要集合操作、嵌套指针隔离与修订号）及 U02（视图登记、冲突拦截、按指针摘除与草稿空 ID 隔离）。
package state

import (
	"slices"
	"testing"

	"plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent"
	"plume/internal/core/session"
)

func TestSessionSummaryCollectionsAndRevision(t *testing.T) {
	// 1. nil App 零恐慌安全。
	var nilApp *App
	nilApp.ReplaceSessionList([]session.Summary{{ID: "s1"}})
	if nilApp.InsertSessionSummary(session.Summary{ID: "s1"}, 0) {
		t.Fatal("nil App InsertSessionSummary 应返回 false")
	}
	if nilApp.PatchSessionSummary("s1", func(s *session.Summary) { s.Title = "x" }) {
		t.Fatal("nil App PatchSessionSummary 应返回 false")
	}
	nilApp.RemoveSessionSummaries(map[string]bool{"s1": true})
	if nilApp.SessionListRevision() != 0 {
		t.Fatalf("nil App 修订号应为 0，got=%d", nilApp.SessionListRevision())
	}
	if _, ok := nilApp.FindSession("s1"); ok {
		t.Fatal("nil App FindSession 应返回 false")
	}

	a := &App{}
	if a.SessionListRevision() != 0 {
		t.Fatalf("初始修订号应为 0，got=%d", a.SessionListRevision())
	}

	// 2. ReplaceSessionList：接管独占切片、保留顺序、推进修订号；空结果清空列表并推进修订号。
	initial := []session.Summary{
		{ID: "s2", Title: "第二", UpdatedAt: 200},
		{ID: "s1", Title: "第一", UpdatedAt: 100},
	}
	a.ReplaceSessionList(initial)
	if a.SessionListRevision() != 1 || len(a.Sessions) != 2 || a.Sessions[0].ID != "s2" || a.Sessions[1].ID != "s1" {
		t.Fatalf("ReplaceSessionList 接管结果异常：rev=%d sessions=%+v", a.SessionListRevision(), a.Sessions)
	}
	a.ReplaceSessionList([]session.Summary{})
	if a.SessionListRevision() != 2 || len(a.Sessions) != 0 {
		t.Fatalf("空切片 ReplaceSessionList 应清空列表并递增修订号：rev=%d len=%d", a.SessionListRevision(), len(a.Sessions))
	}
	a.ReplaceSessionList(nil)
	if a.SessionListRevision() != 3 || len(a.Sessions) != 0 {
		t.Fatalf("nil ReplaceSessionList 应保持清空并递增修订号：rev=%d len=%d", a.SessionListRevision(), len(a.Sessions))
	}

	// 3. InsertSessionSummary：首/中/尾插入、重复 ID、空/空白 ID、越界下标与输入指针隔离。
	inStop := &session.TurnStop{Reason: session.StopReasonError, Error: "initial-err"}
	inSpawn := &session.SpawnedFromInfo{SessionID: "parent-0", Name: "worker-1", ReportBack: true}
	if !a.InsertSessionSummary(session.Summary{
		ID:              "s-mid",
		Title:           "中位",
		Stop:            inStop,
		SpawnedFromMeta: inSpawn,
	}, 0) {
		t.Fatal("空列表 index=0 插入应成功")
	}
	inStop.Error = "mutated-outside"
	inSpawn.Name = "mutated-name"
	if got, ok := a.FindSession("s-mid"); !ok || got.Stop == nil || got.Stop.Error != "initial-err" || got.SpawnedFromMeta == nil || got.SpawnedFromMeta.Name != "worker-1" {
		t.Fatalf("InsertSessionSummary 必须隔离外部嵌套指针：got=%+v ok=%v", got, ok)
	}
	if !a.InsertSessionSummary(session.Summary{ID: "s-head", Title: "首位"}, 0) {
		t.Fatal("首位插入应成功")
	}
	if !a.InsertSessionSummary(session.Summary{ID: "s-tail", Title: "末尾"}, len(a.Sessions)) {
		t.Fatal("末尾插入应成功")
	}
	if !a.InsertSessionSummary(session.Summary{ID: "s-between", Title: "插中"}, 1) {
		t.Fatal("中间位置插入应成功")
	}
	wantOrder := []string{"s-head", "s-between", "s-mid", "s-tail"}
	gotOrder := make([]string, len(a.Sessions))
	for i, s := range a.Sessions {
		gotOrder[i] = s.ID
	}
	if !slices.Equal(gotOrder, wantOrder) {
		t.Fatalf("插入顺序异常：got=%v want=%v", gotOrder, wantOrder)
	}
	revAfterInsert := a.SessionListRevision()
	if revAfterInsert != 7 {
		t.Fatalf("4 次有效插入后修订号应为 7，got=%d", revAfterInsert)
	}

	// 拒绝空白 ID、越界下标、重复 ID，且不改动列表与修订号。
	for _, bad := range []struct {
		sum session.Summary
		idx int
	}{
		{sum: session.Summary{ID: ""}, idx: 0},
		{sum: session.Summary{ID: "   \t"}, idx: 0},
		{sum: session.Summary{ID: "s-neg"}, idx: -1},
		{sum: session.Summary{ID: "s-oob"}, idx: len(a.Sessions) + 1},
		{sum: session.Summary{ID: "s-mid", Title: "企图覆盖旧行"}, idx: 0},
	} {
		if a.InsertSessionSummary(bad.sum, bad.idx) {
			t.Fatalf("非法或重复插入应返回 false：sum=%+v idx=%d", bad.sum, bad.idx)
		}
	}
	if a.SessionListRevision() != revAfterInsert {
		t.Fatalf("被拒插入不得推进修订号：got=%d want=%d", a.SessionListRevision(), revAfterInsert)
	}
	if got, ok := a.FindSession("s-mid"); !ok || got.Title != "中位" || a.Sessions[2].ID != "s-mid" {
		t.Fatalf("重复 ID 必须保留原有行内容与顺序：got=%+v sessions=%+v", got, a.Sessions)
	}

	// 4. PatchSessionSummary：缺行/空 ID/nil 回调/改 ID 均拒且不推进修订号，嵌套指针双向完全隔离。
	if a.PatchSessionSummary("", func(s *session.Summary) { s.Pinned = true }) {
		t.Fatal("空 ID 补丁应返回 false")
	}
	if a.PatchSessionSummary("   ", func(s *session.Summary) { s.Pinned = true }) {
		t.Fatal("空白 ID 补丁应返回 false")
	}
	if a.PatchSessionSummary("s-missing", func(s *session.Summary) { s.Pinned = true }) {
		t.Fatal("缺失目标补丁应返回 false")
	}
	if a.PatchSessionSummary("s-mid", nil) {
		t.Fatal("nil 回调补丁应返回 false")
	}
	// 回调篡改 ID 时，即使同时改动了副本及嵌套指针字段，也必须整笔拒绝且不污染原行。
	if a.PatchSessionSummary("s-mid", func(s *session.Summary) {
		s.ID = "hijacked"
		s.Title = "污染标题"
		s.Stop.Error = "mutated-on-reject"
		s.SpawnedFromMeta.Name = "mutated-on-reject"
	}) {
		t.Fatal("篡改 ID 的补丁必须被拒绝")
	}
	if a.SessionListRevision() != revAfterInsert {
		t.Fatalf("被拒补丁不得推进修订号：got=%d want=%d", a.SessionListRevision(), revAfterInsert)
	}
	if got, ok := a.FindSession("s-mid"); !ok || got.Title != "中位" || got.Stop.Error != "initial-err" || got.SpawnedFromMeta.Name != "worker-1" {
		t.Fatalf("被拒补丁不得污染原行或嵌套指针：got=%+v", got)
	}

	// 合法补丁：保留内部传入指针并在返回后继续改写、以及写入外部指针后继续改写，均不得穿透到 App.Sessions。
	var leakedStop *session.TurnStop
	var leakedSpawn *session.SpawnedFromInfo
	extStop := &session.TurnStop{Reason: session.StopReasonAborted, Error: "clean-stop"}
	if !a.PatchSessionSummary("s-mid", func(s *session.Summary) {
		leakedStop = s.Stop
		leakedSpawn = s.SpawnedFromMeta
		s.Title = "已补丁标题"
		s.Pinned = true
		s.Stop = extStop
		s.SpawnedFromMeta.CallIn = "call-in-1"
	}) {
		t.Fatal("合法补丁应返回 true")
	}
	if a.SessionListRevision() != revAfterInsert+1 {
		t.Fatalf("有效补丁应递增修订号：got=%d want=%d", a.SessionListRevision(), revAfterInsert+1)
	}
	leakedStop.Error = "post-return-leak"
	leakedSpawn.CallIn = "post-return-leak"
	extStop.Error = "ext-post-return-leak"
	gotPatched, ok := a.FindSession("s-mid")
	if !ok || gotPatched.Title != "已补丁标题" || !gotPatched.Pinned ||
		gotPatched.Stop == nil || gotPatched.Stop.Error != "clean-stop" ||
		gotPatched.SpawnedFromMeta == nil || gotPatched.SpawnedFromMeta.CallIn != "call-in-1" {
		t.Fatalf("PatchSessionSummary 嵌套指针隔离失效：got=%+v", gotPatched)
	}
	// FindSession 返回值拷贝，不泄露切片元素地址。
	gotPatched.Title = "caller-local-edit"
	if check, ok := a.FindSession("s-mid"); !ok || check.Title != "已补丁标题" {
		t.Fatalf("修改 FindSession 返回副本不得影响内部列表：got=%+v", check)
	}
	if _, ok := a.FindSession(""); ok {
		t.Fatal("FindSession 空 ID 不得命中")
	}

	// 5. RemoveSessionSummaries：空/nil/无命中/false 键均不推进修订号；稳定过滤、清零尾部引用并推进一次修订号。
	revBeforeRemove := a.SessionListRevision()
	a.RemoveSessionSummaries(nil)
	a.RemoveSessionSummaries(map[string]bool{})
	a.RemoveSessionSummaries(map[string]bool{"not-exist": true, "s-head": false})
	if a.SessionListRevision() != revBeforeRemove || len(a.Sessions) != 4 {
		t.Fatalf("无效删除不得改动列表或修订号：rev=%d len=%d", a.SessionListRevision(), len(a.Sessions))
	}

	backing := a.Sessions[:cap(a.Sessions)]
	a.RemoveSessionSummaries(map[string]bool{"s-between": true, "s-mid": true, "s-tail": false, "ghost": true})
	if a.SessionListRevision() != revBeforeRemove+1 {
		t.Fatalf("实际删除应推进一次修订号：got=%d want=%d", a.SessionListRevision(), revBeforeRemove+1)
	}
	if len(a.Sessions) != 2 || a.Sessions[0].ID != "s-head" || a.Sessions[1].ID != "s-tail" {
		t.Fatalf("稳定过滤后剩余行与顺序异常：%+v", a.Sessions)
	}
	// 验证被缩容尾部元素已清零，无残余字符串或嵌套指针引用。
	for i := 2; i < 4; i++ {
		if backing[i].ID != "" || backing[i].Stop != nil || backing[i].SpawnedFromMeta != nil {
			t.Fatalf("尾部槽位 [%d] 未清零导致引用泄漏：%+v", i, backing[i])
		}
	}
	// 重复删除同一集合必须安全且不再推进修订号。
	revAfterRemove := a.SessionListRevision()
	a.RemoveSessionSummaries(map[string]bool{"s-between": true, "s-mid": true})
	if a.SessionListRevision() != revAfterRemove {
		t.Fatalf("重复删除不得再次推进修订号：got=%d want=%d", a.SessionListRevision(), revAfterRemove)
	}
}

func TestSessionViewOwnershipAndDraftIsolation(t *testing.T) {
	// 1. nil App 与无头 nil map 场景。
	var nilApp *App
	if v, created := nilApp.EnsureSessionView("s1"); v != nil || created {
		t.Fatalf("nil App EnsureSessionView 应返回 (nil, false)，got=(%v, %v)", v, created)
	}
	if nilApp.AttachSessionView("s1", &SessionView{}) {
		t.Fatal("nil App AttachSessionView 应返回 false")
	}
	if nilApp.DetachSessionView("s1", &SessionView{}) {
		t.Fatal("nil App DetachSessionView 应返回 false")
	}

	a := &App{draft: &SessionView{}} // 刻意保持 a.Views == nil 验证无头按需建 map
	if a.DetachSessionView("s1", &SessionView{Id: "s1"}) {
		t.Fatal("nil Views map 上 DetachSessionView 应返回 false")
	}

	// 2. 草稿空 ID 与空白 ID 隔离：绝不登记进 Views、不分配 Views map、不污染 Draft 与项目草稿槽。
	a.SelectDraftProject("proj-a")
	a.SaveSessionDraft("", SessionDraft{Text: "项目 A 空白草稿"})
	for _, blank := range []string{"", "   ", "\t\n"} {
		if v, created := a.EnsureSessionView(blank); v != nil || created {
			t.Fatalf("EnsureSessionView(%q) 必须返回 (nil, false)，got=(%v, %v)", blank, v, created)
		}
		if a.AttachSessionView(blank, a.draft) {
			t.Fatalf("AttachSessionView(%q, a.draft) 必须拒绝", blank)
		}
		if a.DetachSessionView(blank, a.draft) {
			t.Fatalf("DetachSessionView(%q, a.draft) 必须拒绝", blank)
		}
	}
	if a.Views != nil {
		t.Fatalf("空白 ID 拒绝路径不应提前分配 Views map：got=%v", a.Views)
	}
	if a.CurrentView() != a.draft || a.draft.Id != "" || a.SavedSessionDraft("").Text != "项目 A 空白草稿" {
		t.Fatalf("空白 ID 操作不得污染 Draft 或项目草稿：cur=%v draftId=%q saved=%+v", a.CurrentView(), a.draft.Id, a.SavedSessionDraft(""))
	}

	// 3. EnsureSessionView 新建默认值与存活复用（保留运行态与局部字段）。
	v1, created := a.EnsureSessionView("s1")
	if !created || v1 == nil {
		t.Fatalf("首次 EnsureSessionView 应新建并返回 true：v=%v created=%v", v1, created)
	}
	if v1.Id != "s1" || v1.GroupExpanded == nil || v1.QnavHovered != -1 || a.Views["s1"] != v1 {
		t.Fatalf("新建 SessionView 默认字段不符：%+v", v1)
	}
	v1.Loading = true
	v1.Queue = []session.QueueItem{{ID: "q1", Text: "queued"}}
	reused, created2 := a.EnsureSessionView("s1")
	if created2 || reused != v1 || !reused.Loading || len(reused.Queue) != 1 {
		t.Fatalf("EnsureSessionView 命中活实例必须原样复用：reused=%v created=%v", reused, created2)
	}

	// 4. AttachSessionView 契约：同指针幂等、异指针冲突零改动、ID 不匹配/nil/已释放拒绝、草稿转正绑定 Id。
	if !a.AttachSessionView("s1", v1) {
		t.Fatal("同 ID 同指针 AttachSessionView 应幂等返回 true")
	}
	conflictView := &SessionView{}
	if a.AttachSessionView("s1", conflictView) {
		t.Fatal("同 ID 异指针 AttachSessionView 必须拒绝替换")
	}
	if a.Views["s1"] != v1 || conflictView.Id != "" {
		t.Fatalf("冲突拒绝时原视图与传入视图均不得改动：stored=%v incomingId=%q", a.Views["s1"], conflictView.Id)
	}
	if a.AttachSessionView("s2", nil) {
		t.Fatal("nil 视图必须拒绝")
	}
	if a.AttachSessionView("s2", &SessionView{Id: "s-other"}) {
		t.Fatal("非空 view.Id 与目标 ID 不一致必须拒绝")
	}
	if a.AttachSessionView("s2", &SessionView{Disposed: true}) {
		t.Fatal("已释放视图必须拒绝登记")
	}
	draftPromote := &SessionView{GroupExpanded: map[string]bool{"g1": true}}
	if !a.AttachSessionView("s2", draftPromote) || draftPromote.Id != "s2" || a.Views["s2"] != draftPromote {
		t.Fatalf("草稿转正 AttachSessionView 应绑定 Id 并登记：view=%+v stored=%v", draftPromote, a.Views["s2"])
	}

	// 5. 已释放实例拒绝复用：EnsureSessionView 返回 (nil, false) 且不替换现有槽位。
	v1.Disposed = true
	if got, created := a.EnsureSessionView("s1"); got != nil || created {
		t.Fatalf("命中已释放实例必须拒绝复用：got=%v created=%v", got, created)
	}
	if a.Views["s1"] != v1 {
		t.Fatal("EnsureSessionView 拒绝已释放实例时不得擅自覆盖映射项")
	}
	if a.AttachSessionView("s1", v1) {
		t.Fatal("已释放视图即使同指针也不得重新 Attach")
	}

	// 6. DetachSessionView：按 ID 与指针双重核对；过期/错指针/nil/重复摘除返回 false。
	if a.DetachSessionView("s1", nil) {
		t.Fatal("nil expected 必须返回 false")
	}
	if a.DetachSessionView("s1", &SessionView{Id: "s1"}) {
		t.Fatal("不同指针 DetachSessionView 不得摘除当前实例")
	}
	if a.Views["s1"] != v1 {
		t.Fatal("错指针摘除失败后原映射必须保持不变")
	}
	if !a.DetachSessionView("s1", v1) {
		t.Fatal("匹配指针 DetachSessionView 应返回 true")
	}
	if _, exists := a.Views["s1"]; exists {
		t.Fatal("摘除后 s1 应从 Views 移除")
	}
	if a.DetachSessionView("s1", v1) {
		t.Fatal("重复摘除同一指针应返回 false")
	}

	// 摘除后可重新创建新实例，且旧指针不能误删新实例。
	v1Next, createdNext := a.EnsureSessionView("s1")
	if !createdNext || v1Next == nil || v1Next == v1 {
		t.Fatalf("摘除旧实例后应可新建独立实例：v=%v created=%v", v1Next, createdNext)
	}
	if a.DetachSessionView("s1", v1) {
		t.Fatal("过期旧指针不得误摘新登记实例")
	}
	if a.Views["s1"] != v1Next {
		t.Fatal("过期摘除失败后新实例应保持完整")
	}

	// 7. DiscardNewSessionView：空指针安全、nil App 仍置 Disposed、同 ID 替换保护与重复处置幂等。
	a.DiscardNewSessionView("s1", nil)
	nilApp.DiscardNewSessionView("s1", nil)
	if a.Views["s1"] != v1Next || v1Next.Disposed {
		t.Fatal("nil view 的 DiscardNewSessionView 不得影响现有活视图")
	}
	nilAppOrphan := &SessionView{Id: "s-nil-app"}
	nilApp.DiscardNewSessionView("s-nil-app", nilAppOrphan)
	if !nilAppOrphan.Disposed {
		t.Fatal("nil App 的 DiscardNewSessionView 仍须先置位 view.Disposed")
	}

	vDiscard, createdDiscard := a.EnsureSessionView("s-discard")
	if !createdDiscard || vDiscard == nil {
		t.Fatalf("EnsureSessionView(s-discard) 应新建视图：v=%v created=%v", vDiscard, createdDiscard)
	}
	a.DiscardNewSessionView("s-discard", vDiscard)
	if !vDiscard.Disposed || a.Views["s-discard"] != nil {
		t.Fatalf("DiscardNewSessionView 应置位 Disposed 并摘除登记项：disposed=%v stored=%v", vDiscard.Disposed, a.Views["s-discard"])
	}
	// 重复处置幂等，且同 ID 被新实例替换后旧指针处置仅置位旧实例、绝不误摘新实例。
	a.DiscardNewSessionView("s-discard", vDiscard)
	vSwapOld, _ := a.EnsureSessionView("s-swap")
	if !a.DetachSessionView("s-swap", vSwapOld) {
		t.Fatal("DetachSessionView(s-swap, vSwapOld) 应成功")
	}
	vSwapNew, createdSwapNew := a.EnsureSessionView("s-swap")
	if !createdSwapNew || vSwapNew == nil || vSwapNew == vSwapOld {
		t.Fatalf("应建立独立的新替换视图：v=%v created=%v", vSwapNew, createdSwapNew)
	}
	a.DiscardNewSessionView("s-swap", vSwapOld)
	if !vSwapOld.Disposed {
		t.Fatal("已被替换的旧实例经 DiscardNewSessionView 后仍应标记为 Disposed")
	}
	if a.Views["s-swap"] != vSwapNew || vSwapNew.Disposed {
		t.Fatalf("旧指针 DiscardNewSessionView 不得误摘或处置新替换实例：stored=%v newDisposed=%v", a.Views["s-swap"], vSwapNew.Disposed)
	}
}

func TestDraftViewOwnership(t *testing.T) {
	a := &App{}
	first := a.CreateDraftView()
	if first == nil || first.GroupExpanded == nil || first.QnavHovered != -1 || a.CreateDraftView() != nil || a.DraftView() != first {
		t.Fatal("新草稿覆盖了已有视图或缺失默认状态")
	}
	var replacement *SessionView
	if !a.DiscardDraftView(func(old *SessionView) {
		if old != first || a.DraftView() != nil {
			t.Fatal("必须先摘除再执行释放回调")
		}
		replacement = a.CreateDraftView()
	}) {
		t.Fatal("草稿未释放")
	}
	if replacement == nil || a.DetachDraftView(first) || a.DraftView() != replacement {
		t.Fatal("过期回调清掉了新草稿")
	}
	if !a.DetachDraftView(replacement) || a.DraftView() != nil || a.DetachDraftView(replacement) {
		t.Fatal("同一草稿只能摘除一次")
	}
}

func TestSessionHistoryTransitions(t *testing.T) {
	a := &App{Sessions: []session.Summary{{ID: "first"}, {ID: "closing"}, {ID: "last"}}}
	a.PushHistory("")
	a.PushHistory("first")
	a.PushHistory("gone")
	a.PushHistory("closing")
	a.PushHistory("last")
	a.SessionList.PendingDeletes = map[string]bool{"closing": true}
	if _, idx := a.HistorySnapshot(); a.CanStepHistory(0) || a.CanStepHistory(1) || !a.CanStepHistory(-1) || idx != 4 {
		t.Fatal("导航可用性检查移动了游标或边界错误")
	}
	if target, ok := a.StepHistory(-1); !ok || target != "first" || a.historyIdx != 1 {
		t.Fatal("后退应跳过缺失及正在删除的会话")
	}
	if target, ok := a.StepHistory(1); !ok || target != "last" {
		t.Fatal("前进应跳过相同的不可达会话")
	}
	a.StepHistory(-1)
	a.PushHistory("")
	a.ReplaceCurrentHistory("first", "wrong")
	if hist, idx := a.HistorySnapshot(); !slices.Equal(hist, []string{"", "first", ""}) || idx != 2 {
		t.Fatalf("另开分支或过期替换结果错误：%v", hist)
	}
	a.ReplaceCurrentHistory("", "last")
	a.PushHistory("first")
	a.RemoveHistorySessions(map[string]bool{"last": true})
	if hist, idx := a.HistorySnapshot(); !slices.Equal(hist, []string{"", "first"}) || idx != 1 {
		t.Fatalf("删除后未合并相邻项：%v", hist)
	}
	if id, ok := a.StepHistory(-1); !ok || id != "" {
		t.Fatal("空白页应可导航")
	}
	a.RemoveHistorySessions(map[string]bool{"first": true})
	if hist, idx := a.HistorySnapshot(); len(hist) != 1 || idx != 0 || a.CanStepHistory(-1) {
		t.Fatal("空白页游标异常")
	}
}

func TestSessionIndexAndHiddenSubsessionsCache(t *testing.T) {
	a := &App{}
	a.ReplaceSessionList([]session.Summary{
		{ID: "root-1", Title: "根 1"},
		{ID: "root-2", Title: "根 2"},
		{ID: "sub-1", Title: "子 1", ParentSessionID: "root-1", Owner: "plume.subagent"},
		{ID: "sub-2", Title: "孙 2", ParentSessionID: "sub-1", Owner: "plume.subagent"},
		{ID: "sub-arch", Title: "已归档子", ParentSessionID: "root-1", Owner: "plume.subagent", Archived: true},
	})

	if got := a.ActiveHiddenSubsessionIDs("root-1"); !slices.Equal(got, []string{"sub-1", "sub-2"}) {
		t.Fatalf("ActiveHiddenSubsessionIDs(root-1) = %v, want [sub-1 sub-2]", got)
	}
	if got := a.AllHiddenSubsessionIDs("root-1"); !slices.Equal(got, []string{"sub-1", "sub-2", "sub-arch"}) {
		t.Fatalf("AllHiddenSubsessionIDs(root-1) = %v, want [sub-1 sub-2 sub-arch]", got)
	}
	if got := a.AllHiddenSubsessionIDs("sub-1"); !slices.Equal(got, []string{"sub-2"}) {
		t.Fatalf("AllHiddenSubsessionIDs(sub-1) = %v, want [sub-2]", got)
	}

	// PatchSessionSummary 归档 sub-2 后应自动刷新隐藏子会话缓存，且保持 FindSession O(1) 索引有效。
	if !a.PatchSessionSummary("sub-2", func(s *session.Summary) { s.Archived = true }) {
		t.Fatal("PatchSessionSummary(sub-2) 应成功")
	}
	if got := a.ActiveHiddenSubsessionIDs("root-1"); !slices.Equal(got, []string{"sub-1"}) {
		t.Fatalf("归档 sub-2 后 ActiveHiddenSubsessionIDs(root-1) = %v, want [sub-1]", got)
	}
	if sum, ok := a.FindSession("sub-2"); !ok || !sum.Archived {
		t.Fatalf("FindSession(sub-2) 应命中已归档副本：ok=%v sum=%+v", ok, sum)
	}

	// 兼容测试夹具直接覆写 a.Sessions（revision==0）并原地改写 Archived 字段。
	fixture := &App{
		Sessions: []session.Summary{
			{ID: "r1", Title: "R1"},
			{ID: "c1", Title: "C1", ParentSessionID: "r1", Owner: "plume.subagent"},
		},
	}
	if got := fixture.ActiveHiddenSubsessionIDs("r1"); !slices.Equal(got, []string{"c1"}) {
		t.Fatalf("夹具初始 ActiveHiddenSubsessionIDs = %v, want [c1]", got)
	}
	fixture.Sessions[1].Archived = true
	if got := fixture.ActiveHiddenSubsessionIDs("r1"); len(got) != 0 {
		t.Fatalf("夹具原地归档后 ActiveHiddenSubsessionIDs 应清空，got=%v", got)
	}
	fixture.Sessions[1].ID = "c1-renamed"
	if _, ok := fixture.FindSession("c1-renamed"); !ok {
		t.Fatal("夹具原地改名后 FindSession 仍应重建索引命中")
	}
}

func TestTranscriptItemEqual(t *testing.T) {
	msgA := &transcript.ChatMessage{Id: 1}
	msgB := &transcript.ChatMessage{Id: 2}
	callA := &transcript.ToolCallEntry{Id: "tc-1"}
	base := transcript.TranscriptItem{
		Kind:         transcript.ItemToolGroup,
		Key:          "grp-1",
		TopGap:       8,
		Turn:         2,
		Msg:          msgA,
		GroupKey:     "g-1",
		GroupMembers: []transcript.ToolGroupMember{{Call: callA, ThinkingMsg: msgA, ThinkingLive: true}},
		TurnMessages: []*transcript.ChatMessage{msgA},
		FromModel:    "a",
		ToModel:      "b",
	}
	same := base
	same.GroupMembers = []transcript.ToolGroupMember{{Call: callA, ThinkingMsg: msgA, ThinkingLive: true}}
	same.TurnMessages = []*transcript.ChatMessage{msgA}
	if !base.Equal(same) {
		t.Fatal("内容一致的 TranscriptItem 应判为相等")
	}

	diffSlice := same
	diffSlice.TurnMessages = []*transcript.ChatMessage{msgB}
	if base.Equal(diffSlice) {
		t.Fatal("TurnMessages 变化时应判为不等")
	}

	diffMember := same
	diffMember.GroupMembers = []transcript.ToolGroupMember{{Call: callA, ThinkingMsg: msgA, ThinkingLive: false}}
	if base.Equal(diffMember) {
		t.Fatal("GroupMembers 变化时应判为不等")
	}

	diffField := same
	diffField.ToModel = "c"
	if base.Equal(diffField) {
		t.Fatal("标量字段变化时应判为不等")
	}
}

func TestTranscriptItemEqualCompactionSnapshots(t *testing.T) {
	left := transcript.TranscriptItem{Kind: transcript.ItemCompaction, Key: "cmp-a"}
	right := left
	if !left.Equal(right) {
		t.Fatal("两侧压缩快照都为空时应相等")
	}
	left.Compaction = &session.CompactionRun{ID: "a", Status: "running"}
	if left.Equal(right) || right.Equal(left) {
		t.Fatal("仅一侧有压缩快照时应不相等")
	}
	right.Compaction = &session.CompactionRun{ID: "a", Status: "running"}
	if !left.Equal(right) {
		t.Fatal("内容相同的独立压缩快照应相等")
	}
	right.Compaction.Status = "done"
	if left.Equal(right) {
		t.Fatal("压缩状态改变后应不相等")
	}
}

func TestSessionSummaryCloneIsolatesTitleRefreshAndPeerGrants(t *testing.T) {
	a := &App{}
	inRefresh := &session.TitleRefreshState{
		CheckCount:    2,
		LastCheckTurn: 4,
		TitleTurn:     3,
		Disabled:      false,
	}
	inGrants := []string{"peer-a", "peer-b"}

	if !a.InsertSessionSummary(session.Summary{
		ID:           "s-iso",
		Title:        "原标题",
		TitleRefresh: inRefresh,
		PeerGrants:   inGrants,
	}, 0) {
		t.Fatal("InsertSessionSummary 应成功")
	}

	// 1. 插入后原地修改调用方持有的 TitleRefresh 与 PeerGrants，不得影响线上摘要。
	inRefresh.CheckCount = 99
	inRefresh.Disabled = true
	inGrants[0] = "peer-mutated-outside"

	got, ok := a.FindSession("s-iso")
	if !ok || got.TitleRefresh == nil || got.TitleRefresh.CheckCount != 2 || got.TitleRefresh.Disabled {
		t.Fatalf("InsertSessionSummary 未深拷贝 TitleRefresh：got=%+v", got.TitleRefresh)
	}
	if !slices.Equal(got.PeerGrants, []string{"peer-a", "peer-b"}) {
		t.Fatalf("InsertSessionSummary 未深拷贝 PeerGrants：got=%v", got.PeerGrants)
	}

	// 2. 被拒收的 PatchSessionSummary（回调篡改 ID）不得原地污染线上 TitleRefresh/PeerGrants，且不得推进修订号。
	revBeforeReject := a.SessionListRevision()
	if a.PatchSessionSummary("s-iso", func(s *session.Summary) {
		s.ID = "hijacked"
		s.TitleRefresh.CheckCount = 77
		s.TitleRefresh.Disabled = true
		s.PeerGrants[0] = "peer-hijacked"
		s.PeerGrants = append(s.PeerGrants, "peer-extra")
	}) {
		t.Fatal("篡改 ID 的 PatchSessionSummary 必须被拒绝")
	}
	if a.SessionListRevision() != revBeforeReject {
		t.Fatalf("被拒补丁不得推进 SessionListRevision：got=%d want=%d", a.SessionListRevision(), revBeforeReject)
	}
	afterReject, ok := a.FindSession("s-iso")
	if !ok || afterReject.TitleRefresh == nil || afterReject.TitleRefresh.CheckCount != 2 || afterReject.TitleRefresh.Disabled {
		t.Fatalf("被拒补丁原地污染了线上 TitleRefresh：got=%+v", afterReject.TitleRefresh)
	}
	if !slices.Equal(afterReject.PeerGrants, []string{"peer-a", "peer-b"}) {
		t.Fatalf("被拒补丁原地污染了线上 PeerGrants：got=%v", afterReject.PeerGrants)
	}

	// 3. 合法补丁双向隔离：回调保留内部指针/切片或写入外部引用并在返回后继续修改，均不得穿透到线上摘要。
	var leakedRefresh *session.TitleRefreshState
	var leakedGrants []string
	extRefresh := &session.TitleRefreshState{CheckCount: 3, TitleTurn: 6}
	extGrants := []string{"peer-x", "peer-y"}

	if !a.PatchSessionSummary("s-iso", func(s *session.Summary) {
		leakedRefresh = s.TitleRefresh
		leakedGrants = s.PeerGrants
		s.TitleRefresh = extRefresh
		s.PeerGrants = extGrants
	}) {
		t.Fatal("合法补丁应返回 true")
	}
	if a.SessionListRevision() != revBeforeReject+1 {
		t.Fatalf("有效补丁应递增 SessionListRevision：got=%d want=%d", a.SessionListRevision(), revBeforeReject+1)
	}

	leakedRefresh.CheckCount = 500
	leakedGrants[0] = "leaked-grant"
	extRefresh.CheckCount = 600
	extGrants[1] = "ext-mutated-grant"

	afterPatch, ok := a.FindSession("s-iso")
	if !ok || afterPatch.TitleRefresh == nil || afterPatch.TitleRefresh.CheckCount != 3 || afterPatch.TitleRefresh.TitleTurn != 6 {
		t.Fatalf("合法补丁提交后 TitleRefresh 未隔离外部修改：got=%+v", afterPatch.TitleRefresh)
	}
	if !slices.Equal(afterPatch.PeerGrants, []string{"peer-x", "peer-y"}) {
		t.Fatalf("合法补丁提交后 PeerGrants 未隔离外部修改：got=%v", afterPatch.PeerGrants)
	}
}

func TestSessionIndexInvalidatesMiddleMutationByMonotonicRevision(t *testing.T) {
	a := &App{}
	a.ReplaceSessionList([]session.Summary{
		{ID: "root-1", Title: "Root"},
		{ID: "mid-old", Title: "Mid Old"},
		{ID: "sub-old", Title: "Sub Old", ParentSessionID: "root-1", Owner: "plume.subagent"},
		{ID: "tail-1", Title: "Tail"},
	})

	if _, ok := a.FindSession("mid-old"); !ok {
		t.Fatal("初始应命中 mid-old")
	}
	if got := a.ActiveHiddenSubsessionIDs("root-1"); !slices.Equal(got, []string{"sub-old"}) {
		t.Fatalf("初始隐藏子会话不符：got=%v", got)
	}

	// 保持总长度、首项 ID 与尾项 ID 完全不变，仅替换中间条目；单调修订号必须可靠失效全部缓存。
	a.ReplaceSessionList([]session.Summary{
		{ID: "root-1", Title: "Root"},
		{ID: "mid-new", Title: "Mid New"},
		{ID: "sub-new", Title: "Sub New", ParentSessionID: "root-1", Owner: "plume.subagent"},
		{ID: "tail-1", Title: "Tail"},
	})

	if _, ok := a.FindSession("mid-old"); ok {
		t.Fatal("替换中位条目后 mid-old 不得继续命中陈旧索引")
	}
	if _, ok := a.FindSession("mid-new"); !ok {
		t.Fatal("替换中位条目后应立即命中 mid-new")
	}
	if got := a.ActiveHiddenSubsessionIDs("root-1"); !slices.Equal(got, []string{"sub-new"}) {
		t.Fatalf("替换中位隐藏子会话后缓存未失效：got=%v want=[sub-new]", got)
	}
	if got := a.AllHiddenSubsessionIDs("root-1"); !slices.Equal(got, []string{"sub-new"}) {
		t.Fatalf("替换中位全部隐藏子会话后缓存未失效：got=%v want=[sub-new]", got)
	}
}

func TestEvictColdSessionViewsProtectsPinnedAndBusyAndEvictsOldest(t *testing.T) {
	a := &App{
		CurrentID: "s-current",
		SessionWindows: map[string]*SessionPopoutWindow{
			"s-popout": {SessionID: "s-popout"},
		},
	}
	a.Composer.Panes.Primary = &pane.ChatPane{ID: pane.PrimaryID, SessionID: "s-current"}
	a.Composer.Panes.Secondary = &pane.ChatPane{ID: pane.SecondaryID, SessionID: "s-split"}
	a.Composer.VisibleChildPanes = []*pane.ChatPane{{ID: "child-1", SessionID: "s-child"}}
	a.AgentRuntime.EnqueueApproval(&PendingApproval{
		Req: agent.ApprovalRequest{ID: "ap-1", SessionID: "s-approval"},
	})

	attach := func(id string) *SessionView {
		v, created := a.EnsureSessionView(id)
		if !created || v == nil {
			t.Fatalf("创建测试视图 %s 失败", id)
		}
		return v
	}

	// 受保护与忙碌会话视图：无论顺序如何都不得被驱逐。
	attach("s-current")
	attach("s-split")
	attach("s-child")
	attach("s-popout")
	attach("s-approval")
	attach("s-deleting")
	a.SessionList.PendingDeletes = map[string]bool{"s-deleting": true}
	attach("s-running").Cancel = func() {}
	attach("s-loading").Loading = true
	attach("s-compacting").Compacting = true
	attach("s-queued").Queue = []session.QueueItem{{ID: "q1"}}
	attach("s-watchers").ActiveStreamWatchers = 1

	// 冷会话视图：随后再次触碰 s-cold-1，使最老的两个依次为 s-cold-2、s-cold-3。
	cold1 := attach("s-cold-1")
	cold2 := attach("s-cold-2")
	cold3 := attach("s-cold-3")
	cold4 := attach("s-cold-4")
	a.TouchSessionView("s-cold-1")

	if evicted := a.EvictColdSessionViews(2); evicted != 2 {
		t.Fatalf("应恰好驱逐 2 个最久未用冷视图，实际 evicted=%d", evicted)
	}
	for _, evictedID := range []string{"s-cold-2", "s-cold-3"} {
		if a.Views[evictedID] != nil {
			t.Fatalf("最久未用冷视图 %s 应已从 Views 摘除", evictedID)
		}
	}
	if !cold2.Disposed || !cold3.Disposed {
		t.Fatalf("被驱逐的旧视图应标记为 Disposed：cold2=%v cold3=%v", cold2.Disposed, cold3.Disposed)
	}
	if a.Views["s-cold-1"] != cold1 || a.Views["s-cold-4"] != cold4 {
		t.Fatalf("最近访问的冷视图 s-cold-1 / s-cold-4 应保留")
	}
	for _, protectedID := range []string{
		"s-current", "s-split", "s-child", "s-popout", "s-approval", "s-deleting",
		"s-running", "s-loading", "s-compacting", "s-queued", "s-watchers",
	} {
		if a.Views[protectedID] == nil {
			t.Fatalf("受保护或忙碌会话 %s 不得被驱逐", protectedID)
		}
	}

	// 被驱逐的冷会话再次打开时可正常新建视图重新水合。
	reopened, created := a.EnsureSessionView("s-cold-2")
	if !created || reopened == nil || reopened == cold2 || reopened.Disposed {
		t.Fatalf("被驱逐会话重开应分配全新有效视图：created=%v view=%p old=%p", created, reopened, cold2)
	}
}
