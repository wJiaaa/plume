// drag_and_workspace_bar_test.go 验证项目行拖拽实时边界与零覆盖层风暴，以及工作区条在输入通知下的锚点稳定性。
package projects

import (
	"slices"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/prefs"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestProjectDragUsesLiveBoundsAndDragYWithoutOverlayStorm(t *testing.T) {
	a := &state.App{
		Projects: []project.Project{
			{ID: "p1", Name: "项目一", Path: "/tmp/p1"},
			{ID: "p2", Name: "项目二", Path: "/tmp/p2"},
		},
	}
	p := theme.Compute(false, prefs.AccentPresets[0].Color, 0.5)
	p.Reduced = true
	type dragSignalSnap struct {
		drag     uint64
		menus    uint64
		projects uint64
		groups   uint64
		sessions uint64
	}
	sb := a.SidebarSignals()
	h := &Host{}
	signalNotifies := 0

	tester := ui.NewTester(func() {
		firstSig := true
		ui.Watch(func() dragSignalSnap {
			return dragSignalSnap{
				drag:     sb.WatchDrag(),
				menus:    sb.WatchMenus(),
				projects: sb.WatchProjects(),
				groups:   sb.WatchGroups(),
				sessions: sb.WatchSessions(),
			}
		}, func(_, _ dragSignalSnap) {
			if firstSig {
				firstSig = false
				return
			}
			signalNotifies++
		})
		projIDsMemo := ui.NewMemoFunc(func() []string {
			_ = sb.WatchProjects()
			ids := make([]string, len(a.Projects))
			for i, pr := range a.Projects {
				ids[i] = pr.ID
			}
			return ids
		}, slices.Equal)
		ui.Column().Style(s.Width(240)).Children(func() {
			ui.For(projIDsMemo, func(id string) string { return id }, func(projID string) {
				BuildSidebarProjectGroup(a, h, "proj-drag-", projID, ProjectStickyHooks{}, nil)
			})
		})
		BuildSidebarCarriedPill(a)
	}, 320, 220)
	tester.SetLocale("zh-Hans")
	t.Cleanup(func() { tester.SetLocale("") })
	tester.Frame()

	el1, _ := h.ViewState().ProjectEl("p1")
	el2, _ := h.ViewState().ProjectEl("p2")
	if !el1.Valid() || !el2.Valid() {
		t.Fatalf("项目分组挂载期应登记有效 ProjEls：p1=%v p2=%v", el1.Valid(), el2.Valid())
	}
	if h.ViewState().ProjectFallbackRectCount() != 0 {
		t.Fatalf("不得再在 Draw 中写入 ProjRects：count=%d", h.ViewState().ProjectFallbackRectCount())
	}

	r1, ok1 := tester.Find(locales.In("zh-Hans").SidebarProjectLabel("项目一"))
	r2, ok2 := tester.Find(locales.In("zh-Hans").SidebarProjectLabel("项目二"))
	if !ok1 || !ok2 {
		t.Fatalf("未找到项目行：ok=%v/%v", ok1, ok2)
	}

	// 启动拖拽。
	startPt := r1.Center()
	tester.Press(startPt, 0)
	tester.MoveTo(ui.Point{X: startPt.X, Y: startPt.Y + 6})
	tester.Frame()
	if !a.SessionList.ProjDrag.Started || a.SessionList.ProjDrag.DragY == nil {
		t.Fatalf("项目拖拽越过阈值应启动并初始化 DragY：%+v", a.SessionList.ProjDrag)
	}
	if signalNotifies == 0 {
		t.Fatal("启动拖拽必须触发真实侧栏信号通知（禁止永零假绿）")
	}
	notifiesAfterStart := signalNotifies

	// 同槽位内多次逐像素移动：DragY 实时更新，但侧栏/浮层信号不得每像素广播。
	for _, dy := range []float32{8, 10, 12} {
		y := startPt.Y + dy
		tester.MoveTo(ui.Point{X: startPt.X, Y: y})
		tester.Frame()
		if got := a.SessionList.ProjDrag.DragY.Peek(); got != y {
			t.Fatalf("ProjDrag.DragY 未跟手更新：want=%.1f got=%.1f", y, got)
		}
	}
	if signalNotifies != notifiesAfterStart {
		t.Fatalf("同槽像素移动不得广播侧栏/浮层信号：before=%d after=%d", notifiesAfterStart, signalNotifies)
	}

	// 拖过第二项中线并松手，依托 ProjEls.Bounds() 完成项目重排。
	dropPt := ui.Point{X: r2.Center().X, Y: r2.Y + r2.H - 2}
	tester.MoveTo(dropPt)
	tester.Frame()
	tester.Release(dropPt)
	tester.Frame()
	if a.Projects[0].ID != "p2" || a.Projects[1].ID != "p1" {
		t.Fatalf("基于 ProjEls.Bounds() 重排失败：got=[%s, %s]", a.Projects[0].ID, a.Projects[1].ID)
	}
	assertCleanProjectSignals(t, tester)
}

func TestProjectDragPointerCancelClearsState(t *testing.T) {
	a := &state.App{
		Prefs: prefs.NewStore(prefs.DefaultPreferences()),
		Projects: []project.Project{
			{ID: "p1", Name: "项目甲", Path: "/tmp/p1"},
			{ID: "p2", Name: "项目乙", Path: "/tmp/p2"},
		},
	}
	h := &Host{}
	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	pal.Reduced = true

	tester := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		projIDsMemo := ui.NewMemoFunc(func() []string {
			_ = a.SidebarSignals().WatchProjects()
			ids := make([]string, len(a.Projects))
			for i, pr := range a.Projects {
				ids[i] = pr.ID
			}
			return ids
		}, slices.Equal)
		ui.Column().Style(s.Width(240)).Children(func() {
			ui.For(projIDsMemo, func(id string) string { return id }, func(projID string) {
				BuildSidebarProjectGroup(a, h, "proj-cancel-", projID, ProjectStickyHooks{}, nil)
			})
		})
		BuildSidebarCarriedPill(a)
	}, 320, 220)
	defer tester.Close()
	defer tester.SetLocale("")
	tester.SetLocale("zh-Hans")
	tester.Frame()

	r1, ok := tester.Find(locales.In("zh-Hans").SidebarProjectLabel("项目甲"))
	if !ok {
		t.Fatalf("未找到项目甲，texts=%v", tester.Texts())
	}

	start := r1.Center()
	tester.Press(start, 0)
	tester.MoveTo(ui.Point{X: start.X, Y: start.Y + 12})
	tester.Frame()
	if !a.SessionList.ProjDrag.Active || !a.SessionList.ProjDrag.Started {
		t.Fatalf("越过阈值后项目拖拽应启动：%+v", a.SessionList.ProjDrag)
	}

	tester.CancelPress()
	tester.Frame()
	if a.SessionList.ProjDrag.Active || a.SessionList.ProjDrag.Started {
		t.Fatalf("PointerCancel 后项目拖拽态必须彻底清零防卡死：%+v", a.SessionList.ProjDrag)
	}
	if a.Projects[0].ID != "p1" || a.Projects[1].ID != "p2" {
		t.Fatalf("PointerCancel 后项目顺序不得变动：got=[%s, %s]", a.Projects[0].ID, a.Projects[1].ID)
	}
	assertCleanProjectSignals(t, tester)
}

func TestWorkspaceBarPreservesAnchorOnComposerNotify(t *testing.T) {
	repoDir := t.TempDir()
	a := &state.App{
		Projects: []project.Project{{ID: "p1", Name: "Repo", Path: repoDir}},
		Prefs:    prefs.NewStore(prefs.DefaultPreferences()),
	}
	a.Prefs.SetSelectedProjectID("p1")
	a.Workspace.WorkspaceCache = map[string]*state.WorkspaceCacheEntry{
		repoDir: {
			HasGit:    true,
			GitStatus: gitutil.Status{IsRepo: true, Root: repoDir, Branch: "main"},
			HasCfg:    true,
		},
	}
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true

	tester := ui.NewTester(func() {
		ui.Box().Style(s.Width(600), s.Height(60)).Children(func() {
			BuildComposerWorkspaceBar(a, &Host{})
		})
	}, 640, 80)
	tester.SetLocale("zh-Hans")
	t.Cleanup(func() { tester.SetLocale("") })
	tester.Frame()

	beforeProj := a.Workspace.ProjectPickerHandle
	beforeBranch := a.Workspace.BranchChipHandle
	if !beforeProj.Valid() || !beforeBranch.Valid() {
		t.Fatalf("工作区条应挂载有效项目/分支锚点：proj=%v branch=%v", beforeProj.Valid(), beforeBranch.Valid())
	}

	// 模拟输入框频繁打字触发草稿修订号：快照未变时工作区条零重建，锚点句柄保持同一实例。
	for range 5 {
		a.PrimaryPane().EnsureComposer().ComposerSignals().BumpDraft()
		tester.Frame()
	}
	if a.Workspace.ProjectPickerHandle != beforeProj || a.Workspace.BranchChipHandle != beforeBranch {
		t.Fatal("无关输入框草稿刷新不得重建工作区条或替换锚点句柄")
	}
	assertCleanProjectSignals(t, tester)
}
