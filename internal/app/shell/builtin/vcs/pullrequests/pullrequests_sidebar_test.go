package pullrequests

import (
	"context"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/vcs/pullrequests"
	"plume/internal/plugin/builtin/vcs/pullrequests/forge"
	"plume/internal/ui/tokens/theme"
)

func TestPRSidebarInteractionsAndNoDuplicateColumn(t *testing.T) {
	var openedURLs []string
	a := &state.App{DataDir: t.TempDir(), SidebarOpen: true}
	mc := &mockClient{
		identity: forge.Identity{Username: "reviewer", DisplayName: "Reviewer"},
	}
	p := New(a, &Host{
		OpenURL: func(rawURL, _ string, _ bool) error {
			openedURLs = append(openedURLs, rawURL)
			return nil
		},
	})
	p.SetTestOverrides(func(forge.ClientOptions) (forge.Client, error) { return mc, nil }, nil, time.Now)
	if err := p.Activate(nil); err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	defer func() { _ = p.Deactivate(context.Background()) }()

	if !p.HasRailPageSidebar(domain.RailPageID) || p.HasRailPageSidebar("other") {
		t.Fatal("HasRailPageSidebar 应仅对 pull-requests 页面返回 true")
	}

	msg := locales.In("zh-Hans")
	pal := theme.Compute(false, s.Hex("#339cff"), 0.5)
	pal.Reduced = true

	acct, err := p.Service().VerifyAndSaveAccount(context.Background(), domain.AccountDraft{
		Platform: forge.PlatformGitHub, BaseURL: "https://github.com", Token: "pat_123456", Label: "公司 GitHub",
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	pr10 := forge.PRSummary{
		AccountID: acct.ID, AccountLabel: "公司 GitHub", Platform: forge.PlatformGitHub, BaseURL: "https://github.com",
		RepoFullName: "acme/core", Number: 10, Title: "Fix deadlock", Author: "bob",
		HeadBranch: "fix/deadlock", BaseBranch: "main", WebURL: "https://github.com/acme/core/pull/10",
		UpdatedAt: now, Groups: []forge.PRGroup{forge.GroupWaitingReview}, Checks: forge.CheckFailure,
	}
	pr11 := forge.PRSummary{
		AccountID: acct.ID, AccountLabel: "公司 GitHub", Platform: forge.PlatformGitHub, BaseURL: "https://github.com",
		RepoFullName: "acme/web", Number: 11, Title: "Add sidebar", Author: "reviewer",
		HeadBranch: "feat/sidebar", BaseBranch: "main", WebURL: "https://github.com/acme/web/pull/11",
		UpdatedAt: now.Add(-time.Minute), Groups: []forge.PRGroup{forge.GroupAuthored}, Checks: forge.CheckSuccess,
	}
	mc.prs = []forge.PRSummary{pr10, pr11}
	mc.details = map[int]forge.PRDetail{
		10: {Summary: pr10, Body: "Deadlock body"},
		11: {Summary: pr11, Body: "Sidebar body"},
	}
	p.Service().RefreshAll(context.Background())

	// 1. 验证 BuildRailPage 不再自绘二级左侧列表栏（零重复搜索框/三态筛选按钮）
	stageOnly := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(pal.Shell))
		p.BuildRailPage(pal, msg, domain.RailPageID, 960, 720)
	}, 960, 720)
	stageOnly.Frame()
	if stageOnly.HasText(msg.PrSearchPlaceholder()) || stageOnly.HasText(msg.PrFilterReviewing()) {
		t.Fatalf("BuildRailPage 不得再渲染二级 PR 列表侧栏，texts=%q", stageOnly.Texts())
	}

	// 2. 单独渲染左侧自定义主侧栏，精确验证三态筛选、分组折叠/展开、悬停外链按钮与搜索过滤
	sideTester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(pal.WindowBg))
		p.BuildRailPageSidebar(pal, msg, stateplugins.PageSidebarReq{
			PageID: domain.RailPageID, Width: 248, StickyBg: pal.WindowBg, ReducedMotion: true,
		})
	}, 248, 720)
	sideTester.Frame()

	// 三态筛选：切到「由我创建」后列表仅展示 Add sidebar，不展示 Fix deadlock
	if err := sideTester.Click(msg.PrGroupAuthored()); err != nil {
		t.Fatalf("click authored filter failed: %v", err)
	}
	sideTester.Frame()
	if p.listFilter != "authored" {
		t.Fatalf("期望切换到 authored 筛选，实际=%q", p.listFilter)
	}
	if sideTester.HasText("Fix deadlock") || !sideTester.HasText("Add sidebar") {
		t.Fatalf("authored 筛选下左侧栏应仅展示由我创建的 PR，texts=%q", sideTester.Texts())
	}
	if err := sideTester.Click(msg.PrFilterAll()); err != nil {
		t.Fatalf("click all filter failed: %v", err)
	}
	sideTester.Frame()

	// 折叠「等你审查」分组再展开
	if err := sideTester.Click(msg.PrGroupWaitingReview()); err != nil {
		t.Fatalf("click waiting review group header failed: %v", err)
	}
	sideTester.Frame()
	if !p.groupCollapsed[forge.GroupWaitingReview] {
		t.Fatal("点击「等你审查」分组标题后应进入折叠态")
	}
	if err := sideTester.Click(msg.PrGroupWaitingReview()); err != nil {
		t.Fatalf("click waiting review group header to expand failed: %v", err)
	}
	sideTester.Frame()
	if p.groupCollapsed[forge.GroupWaitingReview] {
		t.Fatal("再次点击「等你审查」分组标题后应恢复展开态")
	}

	// 悬停 PR 行浮现外部链接图标钮并点击打开外链
	rowRect, ok := sideTester.Find("Add sidebar")
	if !ok {
		t.Fatalf("未找到 PR 行 Add sidebar，texts=%q", sideTester.Texts())
	}
	sideTester.MoveTo(ui.Point{X: rowRect.X + 20, Y: rowRect.Y + rowRect.H/2})
	sideTester.Frame()
	if err := sideTester.Click(msg.PrOpenExternal()); err != nil {
		t.Fatalf("悬停 PR 行后点击外部链接按钮失败: %v", err)
	}
	if len(openedURLs) != 1 || openedURLs[0] != pr11.WebURL {
		t.Fatalf("期望打开 PR #11 外链，实际=%v", openedURLs)
	}

	// 搜索过滤命中与无命中空态
	p.setFilterQuery("deadlock")
	sideTester.Frame()
	if !sideTester.HasText("Fix deadlock") || sideTester.HasText("Add sidebar") {
		t.Fatalf("搜索过滤 deadlock 结果不符，texts=%q", sideTester.Texts())
	}
	p.setFilterQuery("non-existent-pr-xyz")
	sideTester.Frame()
	if !sideTester.HasText(msg.PrEmptyListTitle()) {
		t.Fatalf("无命中搜索应展示空态提示，texts=%q", sideTester.Texts())
	}
	assertCleanPRSignals(t, sideTester)
}
