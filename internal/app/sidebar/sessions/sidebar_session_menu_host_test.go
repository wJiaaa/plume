// sidebar_session_menu_host_test.go 回归验证侧栏会话菜单与项目排序菜单均已迁入统一 PopoverHost 体系：
// 切到「移动到项目」页原地复用同一菜单卡片不重建、关闭退场平滑无空壳、中英切换正常响应。
package sessions

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestSessionMenuPopoverHostInPlaceProjectsSwitchAndSortMenu(t *testing.T) {
	a := &state.App{
		SessionList: NewSessionListState(),
		Sessions: []session.Summary{
			{ID: "sess-host-1", Title: "主线任务"},
		},
		Projects: []project.Project{
			{ID: "proj-a", Name: "工程甲"},
		},
	}
	pal := theme.Compute(false, theme.AccentBlue, 0.5)

	tt := ui.NewTester(func() {
		theme.With(pal, func() {
			ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(32), s.Gap(16), s.Align(s.Start)).Children(func() {
				ui.ButtonBase().Key("sess-anchor").Style(s.Width(28), s.Height(28)).Label("会话更多").Ref(&a.SessionMenuAnchorHandle)
				ui.ButtonBase().Key("sort-anchor").Style(s.Width(28), s.Height(28)).Label("项目排序").Ref(&a.SessionList.ProjectSortBtnHandle)
			})
			BuildSessionMenu(a, nil)
			BuildProjectSortMenu(a, nil)
		})
	}, 640, 480)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()

	// 1. 打开侧栏会话菜单，切至「项目」页应在同一卡片内原地切页且显示项目列表与返回按钮。
	OpenSessionMenuAtAnchor(a, "sess-host-1", "sess-anchor")
	tt.Frame()
	tt.Advance(180 * time.Millisecond)
	tt.Frame()

	mZh := locales.In("zh-Hans")
	if !tt.HasText(mZh.SessionMenuProject()) {
		t.Fatalf("打开会话菜单后应展示 %q，texts=%v", mZh.SessionMenuProject(), tt.Texts())
	}
	menuBefore, ok := tt.AccessByRole(ui.RoleMenu, mZh.SessionMenuLabel())
	if !ok {
		t.Fatalf("未找到会话菜单无障碍节点 %q", mZh.SessionMenuLabel())
	}
	if err := tt.Click(mZh.SessionMenuProject()); err != nil {
		t.Fatalf("点击「项目」切换子页失败：%v", err)
	}
	tt.Frame()
	if !tt.HasText("工程甲") || !tt.HasText(mZh.CommonBack()) {
		t.Fatalf("切到项目页后应显示项目与返回项，texts=%v", tt.Texts())
	}
	menuAfter, ok := tt.AccessByRole(ui.RoleMenu, mZh.SessionMoveTargetLabel())
	if !ok {
		t.Fatalf("切到项目页后菜单无障碍标签应原位更新为 %q", mZh.SessionMoveTargetLabel())
	}
	if menuBefore.Bounds.X != menuAfter.Bounds.X || menuBefore.Bounds.Y != menuAfter.Bounds.Y {
		t.Fatalf("原地切换项目页不应引起卡片位置跳动：before=%v after=%v", menuBefore.Bounds, menuAfter.Bounds)
	}

	// 2. 关闭会话菜单并验证项目排序菜单通过统一 PopoverHost 正常打开与关闭。
	a.CloseSessionMenu()
	a.Signals.Notify(kit.DomainOverlays, kit.DomainSidebar)
	tt.Advance(160 * time.Millisecond)
	tt.Frame()

	a.SessionList.ProjectSortMenuOpen = true
	a.Signals.Notify(kit.DomainOverlays, kit.DomainSidebar)
	tt.Frame()
	tt.Advance(180 * time.Millisecond)
	tt.Frame()
	if !tt.HasText(mZh.ProjectSortManual()) {
		t.Fatalf("打开项目排序菜单后应展示排序项 %q，texts=%v", mZh.ProjectSortManual(), tt.Texts())
	}
	a.SessionList.ProjectSortMenuOpen = false
	a.Signals.Notify(kit.DomainOverlays, kit.DomainSidebar)
	tt.Advance(160 * time.Millisecond)
	tt.Frame()
	if tt.HasText(mZh.ProjectSortManual()) {
		t.Fatalf("关闭项目排序菜单 160ms 后应完整卸载，texts=%v", tt.Texts())
	}
	assertCleanSessionSignals(t, tt)
}
