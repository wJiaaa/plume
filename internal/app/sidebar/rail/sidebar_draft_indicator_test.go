package rail

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/app/state/prefs"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func assertDraftInRowRight(t *testing.T, tester *ui.Tester, draftLabel, rowTitle string) {
	t.Helper()
	rowRect, ok := tester.Find(rowTitle)
	if !ok {
		t.Fatalf("未找到会话行 %q", rowTitle)
	}
	draftRect, ok := tester.Find(draftLabel)
	if !ok {
		t.Fatalf("会话行 %q 应显示草稿图标 %q", rowTitle, draftLabel)
	}
	cx := draftRect.X + draftRect.W/2
	cy := draftRect.Y + draftRect.H/2
	if cx < rowRect.X+rowRect.W/2 || cx > rowRect.X+rowRect.W || cy < rowRect.Y || cy > rowRect.Y+rowRect.H {
		t.Fatalf("草稿图标应位于会话行 %q 右侧：row=%+v draft=%+v", rowTitle, rowRect, draftRect)
	}
}

func TestSidebarDraftIndicatorRenderHoverSwitchAndClear(t *testing.T) {
	now := time.Date(2026, 12, 7, 18, 0, 0, 0, time.UTC)
	m := locales.In("zh-Hans")
	draftLabel := m.SidebarStatusDraft()

	a := &state.App{
		CurrentID: "s-a",
		Sessions: []session.Summary{
			{ID: "s-a", Title: "会话 A", MessageCount: 1, UpdatedAt: now.Add(-5 * time.Minute).UnixMilli()},
			{ID: "s-b", Title: "会话 B", MessageCount: 1, UpdatedAt: now.Add(-2 * time.Hour).UnixMilli()},
		},
		SessionList: sidebarsess.NewSessionListState(),
	}
	a.SaveSessionDraft("s-a", state.SessionDraft{Text: "当前会话已恢复草稿"})
	a.Composer.Input = "当前会话已恢复草稿"

	h := &Host{Deps: Deps{
		Sessions: &sidebarsess.Host{Deps: sidebarsess.Deps{
			HasPendingApprovalForSession: func(string) bool { return false },
			WatchAnyOverlayOpen:          func() bool { return false },
		}},
		IsSessionHighlightedInSidebar: func(sid string) bool { return sid == a.CurrentID },
		OpenSession: func(sid string) {
			if a.CurrentID == sid {
				return
			}
			a.SavePaneDraft(a.ActivePane())
			a.CommitActiveSession(sid)
			a.RestorePaneDraft(a.ActivePane())
		},
	}}

	nodes := []sidebarsess.SessionTreeNode{
		{Summary: a.Sessions[0]},
		{Summary: a.Sessions[1]},
	}
	pal := theme.Compute(false, prefs.AccentPresets[0].Color, 0.5)
	pal.Reduced = true

	tester := ui.NewTester(func() {
		ui.Box().Style(s.Width(280), s.Height(220), s.Padding(8)).Children(func() {
			buildStaticSessionTreeNodes(a, h, "sess-", "", nodes, false, now)
		})
	}, 320, 260)
	tester.SetLocale("zh-Hans")
	t.Cleanup(func() { tester.SetLocale("") })
	tester.Frame()

	ageA := kit.SessionAgeFor(m, now.Add(-5*time.Minute), now)
	ageB := kit.SessionAgeFor(m, now.Add(-2*time.Hour), now)

	// 1. 当前选中会话 A 即使存有草稿也不展示草稿图标，并保留相对时间。
	if _, ok := tester.Find(draftLabel); ok {
		t.Fatal("仅当前选中会话持有草稿时，侧栏不应渲染草稿图标")
	}
	if !tester.HasText(ageA) || !tester.HasText(ageB) {
		t.Fatalf("无未选中草稿时两行均应显示相对时间 (%q, %q)，实际文本=%q", ageA, ageB, tester.Texts())
	}

	// 2. 仅空白字符草稿不展示图标，保留相对时间。
	a.SaveSessionDraft("s-b", state.SessionDraft{Text: "  \t\n "})
	a.SidebarSignals().BumpSessions()
	a.Composer.ComposerSignals().BumpDraft()
	tester.Frame()
	if _, ok := tester.Find(draftLabel); ok {
		t.Fatal("仅空白字符的草稿不应渲染草稿图标")
	}
	if !tester.HasText(ageB) {
		t.Fatalf("空白草稿会话应保留相对时间 %q，实际文本=%q", ageB, tester.Texts())
	}

	// 3. 仅附件、仅引用与文本草稿在未选中时均渲染草稿图标并隐藏相对时间。
	for _, tc := range []struct {
		name  string
		draft state.SessionDraft
	}{
		{"附件草稿", state.SessionDraft{Attachments: []pane.PendingAttachment{{Name: "spec.md"}}}},
		{"引用草稿", state.SessionDraft{Quotes: []pane.DraftQuote{{Id: "q-1", Text: "引用片段"}}}},
		{"文本草稿", state.SessionDraft{Text: "未发送文本"}},
	} {
		a.SaveSessionDraft("s-b", tc.draft)
		a.SidebarSignals().BumpSessions()
		a.Composer.ComposerSignals().BumpDraft()
		tester.Frame()
		assertDraftInRowRight(t, tester, draftLabel, "会话 B")
		if tester.HasText(ageB) {
			t.Fatalf("%s 展示草稿图标时应隐藏相对时间 %q，实际文本=%q", tc.name, ageB, tester.Texts())
		}
		if !tester.HasText(ageA) {
			t.Fatalf("选中会话 A 应保持相对时间 %q，实际文本=%q", ageA, tester.Texts())
		}
	}

	// 4. 悬停在草稿行上隐藏草稿图标并浮出置顶/归档/更多按钮，移开后恢复草稿图标。
	rowB, ok := tester.Find("会话 B")
	if !ok {
		t.Fatal("未找到会话 B")
	}
	tester.MoveTo(ui.Point{X: rowB.X + rowB.W/2, Y: rowB.Y + rowB.H/2})
	tester.Frame()
	if _, ok := tester.Find(draftLabel); ok {
		t.Fatal("悬停展开操作按钮时应隐藏草稿图标避免重叠")
	}
	for _, actionLabel := range []string{
		m.SidebarPinSessionLabel("会话 B"),
		m.SidebarArchiveSessionLabel("会话 B"),
		m.SidebarSessionActionsLabel("会话 B"),
	} {
		if _, ok := tester.Find(actionLabel); !ok {
			t.Fatalf("悬停时应展示操作按钮 %q", actionLabel)
		}
	}
	tester.MoveTo(ui.Point{X: 310, Y: 250})
	tester.Frame()
	assertDraftInRowRight(t, tester, draftLabel, "会话 B")

	// 5. 点击会话 B 切换过去：B 成为当前会话不再显示草稿图标（恢复相对时间），原会话 A 因有草稿改为显示草稿图标（隐藏相对时间）。
	if err := tester.Click("会话 B"); err != nil {
		t.Fatalf("点击会话 B 失败: %v", err)
	}
	tester.MoveTo(ui.Point{X: 310, Y: 250})
	tester.Frame()
	if a.CurrentID != "s-b" {
		t.Fatalf("点击后应切换到 s-b，actual=%q", a.CurrentID)
	}
	assertDraftInRowRight(t, tester, draftLabel, "会话 A")
	if tester.HasText(ageA) {
		t.Fatalf("切离后带草稿的会话 A 应隐藏相对时间 %q，实际文本=%q", ageA, tester.Texts())
	}
	if !tester.HasText(ageB) {
		t.Fatalf("切入后成为选中态的会话 B 应显示相对时间 %q，实际文本=%q", ageB, tester.Texts())
	}

	// 6. 清空会话 A 草稿后，草稿图标消失并恢复相对时间。
	a.SaveSessionDraft("s-a", state.SessionDraft{})
	a.SidebarSignals().BumpSessions()
	a.Composer.ComposerSignals().BumpDraft()
	tester.Frame()
	if _, ok := tester.Find(draftLabel); ok {
		t.Fatal("清空草稿后不应再显示草稿图标")
	}
	if !tester.HasText(ageA) {
		t.Fatalf("清空草稿后会话 A 应恢复相对时间 %q，实际文本=%q", ageA, tester.Texts())
	}
	assertCleanRailSignals(t, tester)
}
