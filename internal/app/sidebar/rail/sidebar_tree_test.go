// sidebar_tree_test.go 为 rail 包提供静态会话树渲染辅助入口及散聊区分页展开/收起回归测试。
package rail

import (
	"fmt"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	sidebarproj "plume/internal/app/sidebar/projects"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/app/state/prefs"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func buildStaticSessionTreeNodes(
	a *state.App,
	h *Host,
	keyPrefix, projectID string,
	nodes []sidebarsess.SessionTreeNode,
	draggable bool,
	now time.Time,
) {
	newView(a, h).buildLiveSessionTree(keyPrefix, "project", projectID, func() []sidebarsess.SessionTreeNode {
		return nodes
	}, draggable, now)
}

func TestSidebarLooseSessionsPaginationExpandCollapse(t *testing.T) {
	now := time.Now().UnixMilli()
	sessions := make([]session.Summary, 0, 25)
	for i := 1; i <= 25; i++ {
		sessions = append(sessions, session.Summary{
			ID:           fmt.Sprintf("loose-%02d", i),
			Title:        fmt.Sprintf("散聊条目-%02d", i),
			MessageCount: 1,
			UpdatedAt:    now - int64(i)*1000,
		})
	}
	a := &state.App{
		SidebarOpen: true,
		Prefs:       prefs.NewStore(prefs.DefaultPreferences()),
		Sessions:    sessions,
		SessionList: sidebarsess.NewSessionListState(),
	}
	sessHost := &sidebarsess.Host{Deps: sidebarsess.Deps{
		HasPendingApprovalForSession: func(string) bool { return false },
		WatchAnyOverlayOpen:          func() bool { return false },
	}}
	projHost := &sidebarproj.Host{Deps: sidebarproj.Deps{Sessions: sessHost}}
	railHost := Host{Deps: Deps{
		Projects: projHost,
		Sessions: sessHost,
	}}

	tester := ui.NewTester(func() {
		p := theme.Compute(false, theme.AccentBlue, 0.5)
		p.Reduced = true
		theme.Bind(theme.StaticReader(p))
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			renderSidebar(a, &railHost, 260, 1, 0)
		})
	}, 360, 1600)
	defer tester.Close()
	tester.SetLocale("zh-Hans")
	defer tester.SetLocale("")
	tester.Frame()

	// 默认仅挂载前 20 条，第 25 条隐藏且展示「展开显示（5）」。
	if !tester.HasText("散聊条目-01") || tester.HasText("散聊条目-25") {
		t.Fatalf("散聊区默认应仅显示前 20 条：has01=%v has25=%v", tester.HasText("散聊条目-01"), tester.HasText("散聊条目-25"))
	}
	m := locales.In("zh-Hans")
	if err := tester.Click(m.ShowMoreExpand(5)); err != nil {
		t.Fatalf("点击展开显示失败：%v", err)
	}
	tester.Frame()
	if !tester.HasText("散聊条目-25") {
		t.Fatal("点击展开后应显示第 25 条散聊")
	}

	if err := tester.Click(m.CommonCollapse()); err != nil {
		t.Fatalf("点击收起失败：%v", err)
	}
	tester.Frame()
	if tester.HasText("散聊条目-25") {
		t.Fatal("点击收起后应回到默认 20 条上限")
	}
	if got := tester.Untracked(); len(got) > 0 {
		t.Fatalf("散聊分页触发未追踪信号读：%v", got)
	}
	if got := tester.StaticEffects(); len(got) > 0 {
		t.Fatalf("散聊分页触发静态 Effect：%v", got)
	}
}
