package pane

import (
	"fmt"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestWorkspaceFileRefCacheMultiSlotZeroEviction(t *testing.T) {
	var cache WorkspaceFileRefCache
	refA := WorkspaceFileRef{AbsPath: "/ws/a/main.go", RelPath: "main.go", Cwd: "/ws/a", Ok: true}
	refB := WorkspaceFileRef{AbsPath: "/ws/b/main.go", RelPath: "main.go", Cwd: "/ws/b", Ok: true}

	cache.Store("/ws/a", 1, "sess-a", 2, "main.go", refA)
	cache.Store("/ws/b", 1, "sess-b", 5, "main.go", refB)

	for i := 0; i < 100; i++ {
		gotA, okA := cache.Lookup("/ws/a", 1, "sess-a", 2, "main.go")
		if !okA || gotA.AbsPath != refA.AbsPath {
			t.Fatalf("第 %d 轮 sess-a 缓存未命中或串位：ok=%v ref=%+v", i, okA, gotA)
		}
		gotB, okB := cache.Lookup("/ws/b", 1, "sess-b", 5, "main.go")
		if !okB || gotB.AbsPath != refB.AbsPath {
			t.Fatalf("第 %d 轮 sess-b 缓存未命中或串位：ok=%v ref=%+v", i, okB, gotB)
		}
	}

	if got := cache.SlotCount(); got != 2 {
		t.Fatalf("双会话应保留 2 个槽位，got=%d", got)
	}
	if got := cache.SlotEvictions(); got != 0 {
		t.Fatalf("双会话同帧交替查询不应发生任何驱逐，evictions=%d", got)
	}
	if cache.SlotEntries("/ws/a", "sess-a") == 0 || cache.SlotEntries("/ws/b", "sess-b") == 0 {
		t.Fatal("双会话槽位应均保留已写入的文件签解析结果")
	}

	// 仅清理 /ws/a 不应影响 /ws/b 槽位。
	cache.ResetForCWD("/ws/a")
	if _, ok := cache.Lookup("/ws/a", 1, "sess-a", 2, "main.go"); ok {
		t.Fatal("ResetForCWD 后 /ws/a 槽位应失效")
	}
	if gotB, ok := cache.Lookup("/ws/b", 1, "sess-b", 5, "main.go"); !ok || gotB.AbsPath != refB.AbsPath {
		t.Fatalf("ResetForCWD(/ws/a) 不应清除 /ws/b 槽位：ok=%v ref=%+v", ok, gotB)
	}

	// 全量 Reset 应清空全部槽位。
	cache.Reset()
	if cache.SlotCount() != 0 || cache.SlotEntries("/ws/b", "sess-b") != 0 {
		t.Fatalf("Reset 后应彻底清空槽位：slots=%d entries=%d", cache.SlotCount(), cache.SlotEntries("/ws/b", "sess-b"))
	}
}

func TestWorkspaceFileRefCacheLRUEvictionAndPerSlotLimit(t *testing.T) {
	var cache WorkspaceFileRefCache
	for i := 0; i < FileRefCacheSlotLimit; i++ {
		cwd := fmt.Sprintf("/ws/%d", i)
		sid := fmt.Sprintf("s-%d", i)
		cache.Store(cwd, 1, sid, 0, "a.go", WorkspaceFileRef{AbsPath: cwd + "/a.go", Ok: true})
	}
	if cache.SlotCount() != FileRefCacheSlotLimit || cache.SlotEvictions() != 0 {
		t.Fatalf("填满 %d 槽不应提前淘汰：slots=%d evictions=%d", FileRefCacheSlotLimit, cache.SlotCount(), cache.SlotEvictions())
	}

	// 访问最老的槽 0 刷新其 LRU 热度，随后插入第 9 个槽应淘汰槽 1 而保留槽 0。
	if _, ok := cache.Lookup("/ws/0", 1, "s-0", 0, "a.go"); !ok {
		t.Fatal("刷新槽 0 应命中")
	}
	cache.Store("/ws/new", 1, "s-new", 0, "a.go", WorkspaceFileRef{AbsPath: "/ws/new/a.go", Ok: true})
	if cache.SlotCount() != FileRefCacheSlotLimit || cache.SlotEvictions() != 1 {
		t.Fatalf("插入第 9 槽应仅淘汰 1 个最久未用槽位：slots=%d evictions=%d", cache.SlotCount(), cache.SlotEvictions())
	}
	if _, ok := cache.Lookup("/ws/0", 1, "s-0", 0, "a.go"); !ok {
		t.Fatal("刚访问过的槽 0 不应被 LRU 淘汰")
	}
	if _, ok := cache.Lookup("/ws/1", 1, "s-1", 0, "a.go"); ok {
		t.Fatal("最久未用的槽 1 应被 LRU 淘汰")
	}

	// 单槽超过 FileRefCacheLimit 时只清空该槽，不波及其他槽位（槽 0 已有 1 条 "a.go"，再写 512 条在第 512 次写入前触发清空）。
	for i := 0; i < FileRefCacheLimit; i++ {
		cache.Store("/ws/0", 1, "s-0", 0, fmt.Sprintf("f%d.go", i), WorkspaceFileRef{AbsPath: fmt.Sprintf("/ws/0/f%d.go", i), Ok: true})
	}
	if got := cache.SlotEntries("/ws/0", "s-0"); got != 1 {
		t.Fatalf("超限单槽清空后应仅保留最新写入的 1 条，got=%d", got)
	}
	if _, ok := cache.Lookup("/ws/new", 1, "s-new", 0, "a.go"); !ok {
		t.Fatal("单槽超限清空不应波及兄弟槽位")
	}
}

func TestManagerMutualExclusionFocusAndLifecycle(t *testing.T) {
	var m Manager
	m.EnsureInit()
	if m.IsSplit() {
		t.Fatal("初始化默认应为单屏模式")
	}
	if active := m.Active(); active == nil || active.ID != PrimaryID || active.Mode != ModeFull {
		t.Fatalf("默认激活窗格应为 Primary ModeFull，got=%+v", active)
	}
	if !m.AssignSession(PrimaryID, "sess-1") {
		t.Fatal("应允许为主窗格绑定 sess-1")
	}

	// 同窗口互斥：副窗格严禁打开与主窗格相同的非空会话。
	if existing, ok := m.OpenSecondary("sess-1"); ok || existing != m.Primary || m.IsSplit() {
		t.Fatalf("同会话禁止双开：ok=%v existing=%v split=%v", ok, existing, m.IsSplit())
	}

	// 打开不同会话到副窗格并自动切换焦点。
	sec, ok := m.OpenSecondary("sess-2")
	if !ok || sec == nil || sec.ID != SecondaryID || !m.IsSplit() {
		t.Fatalf("打开不同会话副窗格失败：ok=%v sec=%+v", ok, sec)
	}
	if m.Active() != sec {
		t.Fatalf("OpenSecondary 后焦点应切到副窗格，got=%v", m.Active())
	}
	if !m.HasSession("sess-1") || !m.HasSession("sess-2") || m.HasSession("") || m.HasSession("sess-3") {
		t.Fatal("HasSession 判定异常")
	}
	if m.PaneForSession("sess-1") != m.Primary || m.PaneForSession("sess-2") != m.Secondary {
		t.Fatal("PaneForSession 映射异常")
	}
	if m.OtherPaneID(PrimaryID) != SecondaryID || m.OtherPaneID(SecondaryID) != PrimaryID || m.OtherPaneID("unknown") != "" {
		t.Fatal("OtherPaneID 返回异常")
	}

	// 尝试把主窗格改为副窗格已打开的 sess-2 必须被互斥校验拦截。
	if m.CanAssignSession(PrimaryID, "sess-2") || m.AssignSession(PrimaryID, "sess-2") {
		t.Fatal("AssignSession 必须禁止跨窗格绑定同一会话")
	}
	// OpenOrFocusSession 在目标会话已存在于另一窗格时应直接聚焦已有窗格。
	if got, focusedExisting := m.OpenOrFocusSession(PrimaryID, "sess-2"); !focusedExisting || got != m.Secondary || m.Active() != m.Secondary {
		t.Fatalf("OpenOrFocusSession 应聚焦已有副窗格：got=%v focusedExisting=%v active=%v", got, focusedExisting, m.Active())
	}

	// 焦点切换与左右互换（互换后焦点跟随原激活会话）。
	if !m.SetActive(PrimaryID) || m.Active() != m.Primary {
		t.Fatal("SetActive(PrimaryID) 失败")
	}
	if m.SetActive("ghost") {
		t.Fatal("SetActive 不应接受未知窗格 ID")
	}
	if !m.Swap() {
		t.Fatal("Swap 应成功")
	}
	if m.Primary.SessionID != "sess-2" || m.Secondary.SessionID != "sess-1" {
		t.Fatalf("Swap 后会话归属异常：primary=%q secondary=%q", m.Primary.SessionID, m.Secondary.SessionID)
	}
	if m.Active() != m.Secondary || m.Active().SessionID != "sess-1" {
		t.Fatalf("Swap 后焦点应继续跟随原激活会话 sess-1，got=%+v", m.Active())
	}

	// 关闭 Primary 时应把 Secondary 晋升为 Primary 并回退单屏。
	if !m.ClosePane(PrimaryID) || m.IsSplit() {
		t.Fatal("ClosePane(PrimaryID) 应回退到单屏")
	}
	if m.Primary == nil || m.Primary.ID != PrimaryID || m.Primary.SessionID != "sess-1" || m.Active() != m.Primary {
		t.Fatalf("关闭 Primary 后应晋升 Secondary：primary=%+v active=%+v", m.Primary, m.Active())
	}
}

func TestChatPaneScopedKeyAndWidgetIsolation(t *testing.T) {
	p1 := NewChatPane(PrimaryID, ModeFull)
	p2 := NewChatPane(SecondaryID, ModeFull)
	child := NewChatPane("side-1", ModeChild)

	if p1.ScopedKey("popover") == p2.ScopedKey("popover") {
		t.Fatalf("主副窗格同类浮层键必须隔离：%q == %q", p1.ScopedKey("popover"), p2.ScopedKey("popover"))
	}
	if child.ScopedKey("popover") == p1.ScopedKey("popover") || !child.IsChild() {
		t.Fatalf("子窗格键与模式异常：key=%q isChild=%v", child.ScopedKey("popover"), child.IsChild())
	}

	// 通过真实 MyGo 1.0 Tester 用相同局部名 "counter" 挂载两个窗格控件，验证 ScopedKey、Ref 与局部信号 100% 隔离。
	countA := ui.NewSignal(0)
	countB := ui.NewSignal(0)
	tester := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.ButtonBase().Key(p1.ScopedKey("counter")).Ref(&p1.PaneHandle).
				Style(s.Width(120), s.Height(32)).Label("PaneA").
				OnClick(func() { countA.Set(countA.Peek() + 1) })

			ui.ButtonBase().Key(p2.ScopedKey("counter")).Ref(&p2.PaneHandle).
				Style(s.Width(120), s.Height(32)).Label("PaneB").
				OnClick(func() { countB.Set(countB.Peek() + 1) })
		})
	}, 400, 120)

	tester.Frame()
	if !p1.PaneHandle.Valid() || !p2.PaneHandle.Valid() {
		t.Fatal("挂载后主副窗格 PaneHandle 均应有效")
	}
	if err := tester.Click("PaneA"); err != nil {
		t.Fatalf("点击 PaneA 失败：%v", err)
	}
	tester.Frame()
	if countA.Peek() != 1 || countB.Peek() != 0 {
		t.Fatalf("点击 PaneA 后仅 PaneA 计数应递增，got countA=%d countB=%d", countA.Peek(), countB.Peek())
	}
	if err := tester.Click("PaneB"); err != nil {
		t.Fatalf("点击 PaneB 失败：%v", err)
	}
	tester.Frame()
	if countA.Peek() != 1 || countB.Peek() != 1 {
		t.Fatalf("点击 PaneB 后应保持双方独立计数，got countA=%d countB=%d", countA.Peek(), countB.Peek())
	}
	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if se := tester.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
	if ow := tester.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned writes: %v", ow)
	}
}

func TestPaneLazyScrollStatesAndReset(t *testing.T) {
	cp := NewChatPane(PrimaryID, ModeFull)
	if cp.Composer.InputHistoryCursor != -1 || cp.Composer.Ac.PendingCursor != -1 {
		t.Fatalf("NewChatPane 应初始化默认游标：hist=%d ac=%d", cp.Composer.InputHistoryCursor, cp.Composer.Ac.PendingCursor)
	}
	if cp.Composer.WelcomeScroll != nil || cp.Composer.AttachmentChips.StripScroll != nil || cp.Composer.Ac.Scroll != nil {
		t.Fatal("滚动状态默认应为 nil 并按需惰性创建")
	}
	w1 := cp.Composer.EnsureWelcomeScroll()
	if w1 == nil || cp.Composer.EnsureWelcomeScroll() != w1 {
		t.Fatal("EnsureWelcomeScroll 应幂等返回同一 *ui.ScrollState")
	}
	s1 := cp.Composer.AttachmentChips.EnsureStripScroll()
	if s1 == nil || cp.Composer.AttachmentChips.EnsureStripScroll() != s1 {
		t.Fatal("EnsureStripScroll 应幂等返回同一 *ui.ScrollState")
	}
	a1 := cp.Composer.Ac.EnsureScroll()
	if a1 == nil || cp.Composer.Ac.EnsureScroll() != a1 {
		t.Fatal("ComposerAutocompleteState.EnsureScroll 应幂等返回同一 *ui.ScrollState")
	}

	cp.Composer.AttachmentChips.Inserted = map[string]bool{"att-1": true}
	cp.Composer.AttachmentChips.Reset()
	if cp.Composer.AttachmentChips.Inserted != nil || cp.Composer.AttachmentChips.StripScroll != s1 || cp.Composer.AttachmentChips.Version != 1 {
		t.Fatalf("AttachmentChipSessionState.Reset 状态异常：inserted=%v scrollSame=%v ver=%d",
			cp.Composer.AttachmentChips.Inserted, cp.Composer.AttachmentChips.StripScroll == s1, cp.Composer.AttachmentChips.Version)
	}
}

func TestManagerPrimaryComposerBindingAndSwapCloseInvariants(t *testing.T) {
	shared := NewComposerUIState()
	var m Manager
	m.BindPrimaryComposer(shared)
	m.EnsureInit()

	if m.Primary == nil || m.Primary.Kind != PanePrimary || m.Primary.Composer != shared {
		t.Fatalf("Primary 必须绑定 PanePrimary 与唯一共享输入框容器：got=%+v", m.Primary)
	}
	m.Primary.SessionID = "sess-left"
	m.Primary.Composer.Input = "左侧草稿"
	m.Primary.CollapsedApprovalID = "req-left"

	sec, ok := m.OpenSecondary("sess-right")
	if !ok || sec == nil || sec.Kind != PaneSplit || sec.Composer == nil || sec.Composer == shared {
		t.Fatalf("Secondary 必须绑定 PaneSplit 与独立输入框容器：ok=%v sec=%+v", ok, sec)
	}
	sec.Composer.Input = "右侧草稿"
	sec.CollapsedApprovalID = "req-right"

	// 互换左右窗格后，Primary.Composer 仍须锁定 shared 容器且两侧会话与草稿精确互换。
	if !m.Swap() {
		t.Fatal("Swap 应成功")
	}
	if m.Primary.Composer != shared || m.Secondary.Composer == shared {
		t.Fatal("Swap 后主槽必须持续锁定 shared 容器，右槽保持独立容器")
	}
	if m.Primary.Kind != PanePrimary || m.Secondary.Kind != PaneSplit {
		t.Fatalf("Swap 后 PaneKind 异常：primary=%v secondary=%v", m.Primary.Kind, m.Secondary.Kind)
	}
	if m.Primary.SessionID != "sess-right" || m.Primary.Composer.Input != "右侧草稿" || m.Primary.CollapsedApprovalID != "req-right" {
		t.Fatalf("Swap 后左槽业务状态未互换：sid=%q input=%q collapsed=%q",
			m.Primary.SessionID, m.Primary.Composer.Input, m.Primary.CollapsedApprovalID)
	}
	if m.Secondary.SessionID != "sess-left" || m.Secondary.Composer.Input != "左侧草稿" || m.Secondary.CollapsedApprovalID != "req-left" {
		t.Fatalf("Swap 后右槽业务状态未互换：sid=%q input=%q collapsed=%q",
			m.Secondary.SessionID, m.Secondary.Composer.Input, m.Secondary.CollapsedApprovalID)
	}

	// 关闭 Primary 将 Secondary 晋升为 Primary 后，Primary.Composer 依然锁定 shared 且完整继承原右槽草稿。
	if !m.ClosePane(PrimaryID) || m.IsSplit() {
		t.Fatal("ClosePane(PrimaryID) 应回退为单屏")
	}
	if m.Primary.Composer != shared || m.Primary.Kind != PanePrimary || m.Primary.SessionID != "sess-left" || m.Primary.Composer.Input != "左侧草稿" {
		t.Fatalf("ClosePane(PrimaryID) 晋升后主槽不变量被破坏：primary=%+v input=%q", m.Primary, m.Primary.Composer.Input)
	}
}

func TestDraftQuoteFileSourceMetadataFormatting(t *testing.T) {
	chatQ := DraftQuote{Id: "q-1", Text: "普通对话引文", From: "assistant"}
	if chatQ.HasFileSource() || chatQ.SourceRef() != "" || chatQ.SourceShortRef() != "" {
		t.Fatalf("对话引用不应报告文件来源：%+v", chatQ)
	}
	if chatQ.ChipLabel() != "普通对话引文" || chatQ.CopyText() != "“普通对话引文”" {
		t.Fatalf("对话引用 ChipLabel/CopyText 异常：label=%q copy=%q", chatQ.ChipLabel(), chatQ.CopyText())
	}

	mdQ := DraftQuote{
		Id:          "q-md",
		Text:        "第一句  \n  第二句",
		From:        "file",
		SourcePath:  "/ws/docs/report.md",
		SourceLabel: "docs/report.md",
	}
	if !mdQ.HasFileSource() || mdQ.SourceRef() != "docs/report.md" || mdQ.SourceShortRef() != "report.md" {
		t.Fatalf("Markdown 文件引文来源定位异常：ref=%q short=%q", mdQ.SourceRef(), mdQ.SourceShortRef())
	}
	if mdQ.ChipLabel() != "report.md · 第一句 第二句" {
		t.Fatalf("Markdown 文件引文 ChipLabel 异常：%q", mdQ.ChipLabel())
	}

	codeQ := DraftQuote{
		Id:          "q-code",
		Text:        "return 42",
		From:        "file",
		SourcePath:  "/ws/pkg/calc.go",
		SourceLabel: "pkg/calc.go",
		StartLine:   12,
		EndLine:     15,
	}
	if codeQ.SourceRef() != "pkg/calc.go:12-15" || codeQ.SourceShortRef() != "calc.go:12-15" {
		t.Fatalf("代码文件引文来源定位异常：ref=%q short=%q", codeQ.SourceRef(), codeQ.SourceShortRef())
	}
	if codeQ.ChipLabel() != "calc.go:12-15 · return 42" || codeQ.CopyText() != "pkg/calc.go:12-15\n“return 42”" {
		t.Fatalf("代码文件引文 ChipLabel/CopyText 异常：label=%q copy=%q", codeQ.ChipLabel(), codeQ.CopyText())
	}
}

func TestPlanCardStateRightPlanDockedSingleSourceReadOnly(t *testing.T) {
	var st PlanCardState
	liveSig := ui.NewSignal(false)
	gen1 := st.BindRightPlanDocked(liveSig.Get)

	var seen bool
	tt := ui.NewTester(func() {
		ui.Effect(func() {
			seen = st.IsRightPlanDocked()
		})
	}, 200, 80)
	defer tt.Close()
	tt.Frame()

	if seen || st.PeekRightPlanDocked() {
		t.Fatalf("初始绑定停靠态应为 false：seen=%v peek=%v", seen, st.PeekRightPlanDocked())
	}
	liveSig.Set(true)
	tt.Frame()
	if !seen || !st.PeekRightPlanDocked() {
		t.Fatalf("绑定真源切为 true 后响应式与 Peek 均应同步：seen=%v peek=%v", seen, st.PeekRightPlanDocked())
	}
	if st.rightPlanDockedSig != nil {
		t.Fatal("绑定实时真源时 IsRightPlanDocked 必须纯只读，不得暗中初始化私有信号")
	}

	// 新一代绑定后，旧代际解绑必须被忽略。
	nextSig := ui.NewSignal(true)
	gen2 := st.BindRightPlanDocked(nextSig.Get)
	st.UnbindRightPlanDocked(gen1)
	if !st.PeekRightPlanDocked() {
		t.Fatal("旧代际 UnbindRightPlanDocked 不得解绑新代际真源")
	}
	st.UnbindRightPlanDocked(gen2)
	if st.PeekRightPlanDocked() {
		t.Fatal("匹配代际解绑后停靠态应归为 false")
	}

	// 未绑定时走本地信号，同样可响应式读写。
	st.SetRightPlanDocked(true)
	if !st.PeekRightPlanDocked() {
		t.Fatal("本地信号置 true 后 PeekRightPlanDocked 应为 true")
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned writes: %v", ow)
	}
}

func TestAllocateQuoteIDSkipsExistingAndDetached(t *testing.T) {
	var draft ComposerDraftState
	draft.Quotes = []DraftQuote{{Id: "sq-1", Text: "已恢复引文"}}
	draft.StashDetachedQuote(DraftQuote{Id: "sq-2", Text: "待撤销引文"})

	if got := draft.NextUniqueQuoteID("sq"); got != "sq-3" {
		t.Fatalf("NextUniqueQuoteID 应跳过已有与待撤销 ID：want=sq-3 got=%q", got)
	}
	if draft.nextQuoteID != 3 {
		t.Fatalf("nextQuoteID 计数器应同步推进至 3，got=%d", draft.nextQuoteID)
	}
	if a1, a2 := draft.AllocAttachmentID(), draft.AllocAttachmentID(); a1 != "att-1" || a2 != "att-2" || a1 == a2 {
		t.Fatalf("AllocAttachmentID 应单调递增且唯一，got=%q, %q", a1, a2)
	}
	if q := draft.AllocQuoteID(); q != "q-4" {
		t.Fatalf("AllocQuoteID 应复用唯一计数器推进至 q-4，got=%q", q)
	}
	if got := AllocateQuoteID("", []DraftQuote{{Id: "q-1"}}, nil, nil); got != "q-2" {
		t.Fatalf("空前缀应回落 q 并跳过既有 ID：want=q-2 got=%q", got)
	}
}
