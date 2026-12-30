package environment

import (
	"math"
	"slices"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestPrefsNormalizationAndToggles(t *testing.T) {
	origHidden := []string{" git/branch ", "", "openIn", "git/branch"}
	origCollapsed := []string{"references", "  ", "references"}
	raw := Prefs{
		Open:      true,
		Hidden:    origHidden,
		Collapsed: origCollapsed,
	}

	norm := raw.Normalized()
	if !norm.Open {
		t.Fatalf("Normalized 不应丢失 Open=true")
	}
	if !slices.Equal(norm.Hidden, []string{"git/branch", "openIn"}) {
		t.Fatalf("Hidden 规范化结果异常: got=%v", norm.Hidden)
	}
	if !slices.Equal(norm.Collapsed, []string{"references"}) {
		t.Fatalf("Collapsed 规范化结果异常: got=%v", norm.Collapsed)
	}
	if !slices.Equal(origHidden, []string{" git/branch ", "", "openIn", "git/branch"}) {
		t.Fatalf("Normalized 不得原地修改原 Hidden 切片: got=%v", origHidden)
	}

	if !norm.IsHidden(SectionGitBranch) || norm.IsHidden(SectionReferences) {
		t.Fatalf("IsHidden 判定异常")
	}
	if !norm.IsCollapsed(SectionReferences) || norm.IsCollapsed(SectionOpenIn) {
		t.Fatalf("IsCollapsed 判定异常")
	}

	// 切换隐藏：先取消再加回，均不修改前值切片。
	afterUnhide := norm.ToggleHidden(SectionGitBranch)
	if afterUnhide.IsHidden(SectionGitBranch) || !slices.Equal(afterUnhide.Hidden, []string{"openIn"}) {
		t.Fatalf("ToggleHidden 移除失败: got=%v", afterUnhide.Hidden)
	}
	if !slices.Equal(norm.Hidden, []string{"git/branch", "openIn"}) {
		t.Fatalf("ToggleHidden 不得修改原切片: got=%v", norm.Hidden)
	}

	afterHide := afterUnhide.ToggleHidden(SectionGitActions)
	if !slices.Equal(afterHide.Hidden, []string{"openIn", "git/actions"}) {
		t.Fatalf("ToggleHidden 追加失败: got=%v", afterHide.Hidden)
	}

	// 切换折叠：移除最后一项应返回 nil，再追加恢复。
	afterExpand := norm.ToggleCollapsed(SectionReferences)
	if afterExpand.IsCollapsed(SectionReferences) || afterExpand.Collapsed != nil {
		t.Fatalf("ToggleCollapsed 清空后应为 nil: got=%v", afterExpand.Collapsed)
	}
	afterCollapse := afterExpand.ToggleCollapsed(SectionReferences)
	if !afterCollapse.IsCollapsed(SectionReferences) || !slices.Equal(afterCollapse.Collapsed, []string{"references"}) {
		t.Fatalf("ToggleCollapsed 重新折叠失败: got=%v", afterCollapse.Collapsed)
	}
}

func TestSortSectionsVisibleFilterAndMenuCatalog(t *testing.T) {
	input := []SectionSnapshot{
		{ID: SectionReferences, Place: PlaceOutput, Order: 90, Label: "引用", HasContent: true},
		{ID: "custom/foot", Place: PlaceFoot, Order: 10, Label: "注脚", HasContent: true},
		{ID: SectionGitActions, Place: PlaceVCS, Order: 20, Label: "Git 操作", HasContent: true},
		{ID: SectionOpenIn, Place: PlaceHead, Order: 0, Label: "打开方式", HasContent: true},
		{ID: SectionGitBranch, Place: PlaceVCS, Order: 10, Label: "分支", HasContent: true},
		{ID: "bg/tasks", Place: PlaceBackground, Order: 10, Label: "后台任务", HasContent: false},
		{ID: "unknown/extra", Place: Place("mystery"), Order: 1, Label: "扩展", HasContent: true},
		{ID: "bg/first", Place: PlaceBackground, Order: 10, Label: "同序靠后", HasContent: true},
	}
	origFirstID := input[0].ID

	sorted := SortSections(input)
	if input[0].ID != origFirstID {
		t.Fatalf("SortSections 不得原地修改入参切片")
	}
	wantOrder := []SectionID{
		SectionOpenIn,
		SectionGitBranch,
		SectionGitActions,
		"bg/tasks",
		"bg/first",
		SectionReferences,
		"custom/foot",
		"unknown/extra",
	}
	gotOrder := make([]SectionID, len(sorted))
	for i, s := range sorted {
		gotOrder[i] = s.ID
	}
	if !slices.Equal(gotOrder, wantOrder) {
		t.Fatalf("SortSections 顺序异常:\n got=%v\nwant=%v", gotOrder, wantOrder)
	}

	// VisibleSectionsByPlace：过滤隐藏与无内容。
	prefs := Prefs{Hidden: []string{string(SectionGitBranch)}}
	vcs := VisibleSectionsByPlace(prefs, input, PlaceVCS)
	if len(vcs) != 1 || vcs[0].ID != SectionGitActions {
		t.Fatalf("VisibleSectionsByPlace(PlaceVCS) 应仅剩 git/actions，got=%+v", vcs)
	}
	bg := VisibleSectionsByPlace(prefs, input, PlaceBackground)
	if len(bg) != 1 || bg[0].ID != "bg/first" {
		t.Fatalf("VisibleSectionsByPlace(PlaceBackground) 应过滤 HasContent=false，got=%+v", bg)
	}

	// MenuCatalog：保留隐藏与无内容项，按排序顺序并按 ID 去重。
	withDup := append(slices.Clone(input), SectionSnapshot{ID: SectionOpenIn, Place: PlaceHead, Order: 0, Label: "重复项"})
	catalog := MenuCatalog(withDup)
	if len(catalog) != len(wantOrder) {
		t.Fatalf("MenuCatalog 长度=%d，want=%d", len(catalog), len(wantOrder))
	}
	for i, wantID := range wantOrder {
		if catalog[i].ID != wantID {
			t.Fatalf("MenuCatalog[%d].ID = %q, want %q", i, catalog[i].ID, wantID)
		}
	}
}

func TestCollectAttentionAndHasAnyVisibleContent(t *testing.T) {
	sections := []SectionSnapshot{
		{ID: SectionReferences, Place: PlaceOutput, Order: 90, HasContent: true, Attention: "新产出"},
		{ID: "bg/watch", Place: PlaceBackground, Order: 5, HasContent: true, Attention: "  监控中  "},
		{ID: "bg/hidden", Place: PlaceBackground, Order: 1, HasContent: true, Attention: "应被隐藏忽略"},
		{ID: "bg/empty", Place: PlaceBackground, Order: 2, HasContent: false, Attention: "   "},
	}

	tests := []struct {
		name           string
		prefs          Prefs
		wantAttention  []string
		wantAnyVisible bool
	}{
		{
			name:           "隐藏节不提醒，收起节仍提醒且按排序顺序返回",
			prefs:          Prefs{Hidden: []string{"bg/hidden"}, Collapsed: []string{"bg/watch"}},
			wantAttention:  []string{"监控中", "新产出"},
			wantAnyVisible: true,
		},
		{
			name:           "全部有内容节均隐藏时进入空态",
			prefs:          Prefs{Hidden: []string{string(SectionReferences), "bg/watch", "bg/hidden"}},
			wantAttention:  nil,
			wantAnyVisible: false,
		},
		{
			name:           "仅存在无内容可见节时同样判定无内容",
			prefs:          Prefs{Hidden: []string{string(SectionReferences), "bg/watch", "bg/hidden"}},
			wantAttention:  nil,
			wantAnyVisible: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotAtt := CollectAttention(tc.prefs, sections)
			if !slices.Equal(gotAtt, tc.wantAttention) {
				t.Fatalf("CollectAttention = %v, want %v", gotAtt, tc.wantAttention)
			}
			if gotVis := HasAnyVisibleContent(tc.prefs, sections); gotVis != tc.wantAnyVisible {
				t.Fatalf("HasAnyVisibleContent = %v, want %v", gotVis, tc.wantAnyVisible)
			}
		})
	}
}

func TestCardSurfaceColorAndStateReset(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := theme.Compute(dark, s.Hex("#339cff"), 0.6)
		got := CardSurfaceColor(p)
		want := p.Float
		if got != want {
			t.Fatalf("dark=%v CardSurfaceColor=%+v, want %+v", dark, got, want)
		}
	}

	bodyScroll := ui.NewScrollState()
	branchScroll := ui.NewScrollState()
	tt := ui.NewTester(func() {
		ui.Row().Style(s.Width(200), s.Height(100)).Children(func() {
			ui.ScrollView().TrackScroll(bodyScroll).Style(s.Width(100), s.Height(100)).Children(func() {
				ui.Box().Style(s.Width(100), s.Height(600))
			})
			ui.ScrollView().TrackScroll(branchScroll).Style(s.Width(100), s.Height(100)).Children(func() {
				ui.Box().Style(s.Width(100), s.Height(600))
			})
		})
	}, 200, 100)
	bodyScroll.ScrollTo(0, 120)
	branchScroll.ScrollTo(0, 44)
	tt.Frame()
	st := &State{
		ActiveSessionID: "sess-1",
		ActiveCWD:       "/repo/a",
		BodyScroll:      bodyScroll,
		SectionsMenu:    true,
		OpenInMenu:      true,
		BranchMenu:      true,
		BranchQuery:     "feat",
		BranchScroll:    branchScroll,
		GitActionsMenu:  true,
		AllReferences:   true,
		GitWork: GitWorkState{
			InlineSuccess: "已推送",
			SuccessUntil:  time.Now().Add(time.Second),
			CommitOpen:    true,
			CommitMessage: "wip",
			ConfirmAction: &PendingGitActionConfirm{Action: GitActionPush, Branch: "main", IsDefaultBranch: true},
		},
	}
	if !st.HasOpenMenu() {
		t.Fatalf("HasOpenMenu 应为 true")
	}

	// 同会话同目录调用应幂等保留全部状态。
	st.ResetForSession("sess-1", "/repo/a")
	tt.Frame()
	if !st.HasOpenMenu() || st.BodyScroll.Y() != 120 || !st.AllReferences || st.GitWork.InlineSuccess != "已推送" {
		t.Fatalf("同会话同目录 ResetForSession 不应清态: %+v", st)
	}

	// 仅切目录：清理 Git 瞬态、分支搜索与目录相关菜单，保留 BodyScroll 与 AllReferences。
	st.ResetForSession("sess-1", "/repo/b")
	tt.Frame()
	if st.OpenInMenu || st.BranchMenu || st.GitActionsMenu || st.BranchQuery != "" || st.BranchScroll.Y() != 0 {
		t.Fatalf("切换目录后应关闭目录关联菜单与分支搜索: %+v", st)
	}
	if st.GitWork.InlineSuccess != "" || st.GitWork.CommitOpen || st.GitWork.ConfirmAction != nil {
		t.Fatalf("切换目录后应清理 GitWork 瞬态: %+v", st.GitWork)
	}
	if !st.SectionsMenu || st.BodyScroll.Y() != 120 || !st.AllReferences {
		t.Fatalf("同会话仅切目录不应误重置主体滚动或引用展开态")
	}

	// 切换会话：关闭全部菜单并重置主体滚动与引用展开态。
	st.ResetForSession("sess-2", "/repo/b")
	tt.Frame()
	if st.HasOpenMenu() || st.BodyScroll.Y() != 0 || st.AllReferences {
		t.Fatalf("切换会话后应重置全部菜单、滚动与引用展开: %+v", st)
	}
	if st.ActiveSessionID != "sess-2" || st.ActiveCWD != "/repo/b" {
		t.Fatalf("ActiveSessionID/ActiveCWD 未更新: %q %q", st.ActiveSessionID, st.ActiveCWD)
	}
}

func TestCardBodyLastSectionVerticalSymmetry(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.6)
	p.Reduced = true

	type rowRefs struct {
		subRow    ui.Element
		linkedRow ui.Element
		footRow   ui.Element
	}

	makeSections := func(refs *rowRefs, withFoot bool) []SectionSnapshot {
		secs := []SectionSnapshot{
			{
				ID:         "bg/subagents",
				Place:      PlaceBackground,
				Order:      5,
				Label:      "子代理",
				HasContent: true,
				Render: func() {
					ui.Box().Key("sub-row").Ref(&refs.subRow).Style(s.Width(s.Fill), s.Height(26)).Children(func() {
						ui.Text("列出规范索引与验证命令").Style(s.FontSize(theme.FontCaption), s.TextColor(p.Ink))
					})
				},
			},
			{
				ID:         "bg/linked",
				Place:      PlaceBackground,
				Order:      20,
				Label:      "关联会话",
				HasContent: true,
				Render: func() {
					ui.Box().Key("linked-row").Ref(&refs.linkedRow).Style(s.Width(s.Fill), s.Height(26)).Children(func() {
						ui.Text("关联会话条目").Style(s.FontSize(theme.FontCaption), s.TextColor(p.Ink))
					})
				},
			},
		}
		if withFoot {
			secs = append(secs, SectionSnapshot{
				ID:         "foot/compactions",
				Place:      PlaceFoot,
				Order:      10,
				Label:      "压缩记录",
				HasContent: true,
				Render: func() {
					ui.Box().Key("foot-row").Ref(&refs.footRow).Style(s.Width(s.Fill), s.Height(26)).Children(func() {
						ui.Text("已压缩 1 次").Style(s.FontSize(theme.FontCaption), s.TextColor(p.Ink))
					})
				},
			})
		}
		return secs
	}

	renderCase := func(t *testing.T, live, collapsedLast, withFoot bool) (*State, *rowRefs, *ui.Tester) {
		t.Helper()
		m := testMessages()
		st := &State{}
		st.SetDockedActive(live)
		refs := &rowRefs{}
		prefs := Prefs{Open: true}
		if collapsedLast {
			prefs.Collapsed = []string{"bg/linked"}
		}
		secs := makeSections(refs, withFoot)
		bodySecs := append(VisibleSectionsByPlace(prefs, secs, PlaceBackground), VisibleSectionsByPlace(prefs, secs, PlaceOutput)...)
		footSecs := VisibleSectionsByPlace(prefs, secs, PlaceFoot)

		tt := ui.NewTester(func() {
			ui.Current().Root().Style(s.Background(p.Shell))
			ui.Box().Key("stage").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				if live {
					ui.Column().Key("dock-col").Style(s.Width(280)).Children(func() {
						BuildCardLive(st, CardLiveSpec{
							Context: func() ContextHost {
								return ContextHost{
									SessionID: "sess-sym",
									CWD:       "/work/plume",
									Reduced:   true,
									Mode:      ModeDocked,
									Prefs:     func() Prefs { return prefs },
								}
							},
							MaxAvailHeight: func() float32 { return 500 },
							Quick:          CardBandSource{Key: func() CardBandKey { return CardBandKey{} }},
							Head:           CardBandSource{Key: func() CardBandKey { return CardBandKey{} }},
							VCS:            CardBandSource{Key: func() CardBandKey { return CardBandKey{} }},
							Body: CardBandSource{
								Key:   func() CardBandKey { return CardBandKey{Sig: 1, HasVisible: len(bodySecs) > 0, SessionID: "sess-sym"} },
								Build: func() []SectionSnapshot { return bodySecs },
							},
							Foot: CardBandSource{
								Key:   func() CardBandKey { return CardBandKey{Sig: 1, HasVisible: len(footSecs) > 0, SessionID: "sess-sym"} },
								Build: func() []SectionSnapshot { return footSecs },
							},
						})
					})
					return
				}
				host := Host{
					ContextHost: ContextHost{
						SessionID: "sess-sym",
						CWD:       "/work/plume",
						Reduced:   true,
						Mode:      ModeDocked,
						Prefs:     func() Prefs { return prefs },
					},
				}
				BuildCard(m, st, host, 800, secs)
			})
		}, 800, 560)
		tt.Frame()
		tt.Frame()
		return st, refs, tt
	}

	assertNear := func(t *testing.T, name string, got, want float32) {
		t.Helper()
		if math.Abs(float64(got-want)) > 0.5 {
			t.Fatalf("%s = %.2f, want %.2f (±0.5)", name, got, want)
		}
	}

	for _, mode := range []struct {
		name string
		live bool
	}{
		{name: "floating", live: false},
		{name: "docked_live", live: true},
	} {
		t.Run(mode.name+"/collapsed_last_without_foot", func(t *testing.T) {
			st, refs, tt := renderCase(t, mode.live, true, false)
			cardRect := st.CardHandle.Bounds()
			subRow := refs.subRow.Bounds()
			linkedHdr, ok := tt.Find("关联会话")
			if !ok {
				t.Fatalf("未找到收起末组标题，texts=%q", tt.Texts())
			}
			// 上一组内容行底 -> env-sec(2) + group1(4) + group2顶边框(1) = 7px 后进入 group2 内边距。
			dividerInnerY := subRow.Y + subRow.H + theme.Space2 + theme.Space4 + 1
			topGap := linkedHdr.Y - dividerInnerY
			bottomGap := (cardRect.Y + cardRect.H - 1) - (linkedHdr.Y + linkedHdr.H)
			assertNear(t, "收起末组标题顶部到分隔线内距", topGap, theme.Space4)
			assertNear(t, "收起末组标题底部到卡片底边框内距", bottomGap, topGap)
			assertCleanTester(t, tt)
		})

		t.Run(mode.name+"/collapsed_last_with_foot", func(t *testing.T) {
			_, refs, tt := renderCase(t, mode.live, true, true)
			linkedHdr, ok := tt.Find("关联会话")
			if !ok {
				t.Fatalf("未找到收起末组标题")
			}
			footRow := refs.footRow.Bounds()
			// 末组底距(4) + 页脚顶边框(1) + 页脚顶距(4) = 9px，不应夹带额外滚动体底白。
			gapToFoot := footRow.Y - (linkedHdr.Y + linkedHdr.H)
			assertNear(t, "收起末组标题底部到页脚首行间距", gapToFoot, theme.Space4+1+theme.Space4)
			assertCleanTester(t, tt)
		})

		t.Run(mode.name+"/expanded_last_without_foot", func(t *testing.T) {
			st, refs, tt := renderCase(t, mode.live, false, false)
			cardRect := st.CardHandle.Bounds()
			linkedRow := refs.linkedRow.Bounds()
			// 展开末组内容行底 -> env-sec(2) + group(4) = 6px，与组间分隔线上方底距一致。
			bottomGap := (cardRect.Y + cardRect.H - 1) - (linkedRow.Y + linkedRow.H)
			assertNear(t, "展开末组内容行到底边框内距", bottomGap, theme.Space2+theme.Space4)
			assertCleanTester(t, tt)
		})
	}
}

func TestResetForSessionOutsideWindowClearsBranchQueryWithoutPanic(t *testing.T) {
	st := &State{ActiveSessionID: "s1", ActiveCWD: "/repo/a", BranchQuery: "feat", branchQuerySig: ui.NewSignal("feat")}
	st.ResetForSession("s2", "/repo/b")
	if st.BranchQuery != "" || st.branchQuerySig.Peek() != "" {
		t.Fatalf("窗外切换会话应清空分支筛选且不 panic：plain=%q sig=%q", st.BranchQuery, st.branchQuerySig.Peek())
	}
}
