package bridge

import (
	"testing"

	"github.com/egoist/mygo"

	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

func TestTrayFiltersHiddenSubsessionsDynamicLabelsAndWindowsCloseFallback(t *testing.T) {
	sessions := []session.Summary{
		{ID: "top-1", Title: "主对话 1", UpdatedAt: 300},
		{ID: "arch-1", Title: "已归档", Archived: true, UpdatedAt: 400},
		{ID: "sub-1", Title: "子智能体", ParentSessionID: "top-1", Owner: "subagents", UpdatedAt: 500},
		{ID: "side-1", Title: "侧聊", ParentSessionID: "top-1", Owner: "side-chat", UpdatedAt: 600},
		{ID: "indep-1", Title: "独立插件会话", Owner: "ssh-agent", UpdatedAt: 700},
		{ID: "top-2", Title: "主对话 2", UpdatedAt: 200},
	}
	got := RecentSessionsForTray(sessions, 8)
	if len(got) != 2 || got[0].ID != "top-1" || got[1].ID != "top-2" {
		t.Fatalf("托盘最近会话应仅保留未归档顶层会话，实际=%+v", got)
	}

	m := locales.In("zh-Hans")
	if lbl := trayWindowActionLabel(m, true); lbl != m.TrayHideWindow() {
		t.Fatalf("窗口可见可隐藏态应展示隐藏文案，实际=%q", lbl)
	}
	if lbl := trayWindowActionLabel(m, false); lbl != m.TrayShowWindow() {
		t.Fatalf("窗口不可见态应展示显示文案，实际=%q", lbl)
	}

	if shouldPreventMainWindowClose("windows", false, false) {
		t.Fatal("Windows 托盘创建失败时关闭窗口应直接放行，不得拦截隐藏")
	}
	if !shouldPreventMainWindowClose("windows", false, true) {
		t.Fatal("Windows 已创建托盘对象且非退出态应拦截关窗隐藏到托盘")
	}
	for _, hasTray := range []bool{false, true} {
		if shouldPreventMainWindowClose("windows", true, hasTray) {
			t.Fatalf("Windows 主动退出时应放行关窗，hasTray=%v", hasTray)
		}
	}
	if shouldPreventMainWindowClose("darwin", true, true) {
		t.Fatal("应用主动退出态不应拦截关窗")
	}

	b := &DesktopBridge{
		sessions: func() []session.Summary { return sessions },
	}
	menu := b.BuildTrayMenuFor(m, func() {})
	seen := map[string]bool{}
	var checkItems func(items []*mygo.MenuItem)
	checkItems = func(items []*mygo.MenuItem) {
		for _, it := range items {
			if it.Type == mygo.MenuItemSeparator {
				continue
			}
			if it.ID == "" {
				t.Fatalf("托盘菜单项 %q 必须配置稳定 ID 以支持 OnMenuWillOpen 就地更新", it.Label)
			}
			if seen[it.ID] {
				t.Fatalf("托盘菜单项 ID 重复：%q", it.ID)
			}
			seen[it.ID] = true
			checkItems(it.Submenu)
		}
	}
	checkItems(menu.Items())
	for _, want := range []string{"tray.toggle-window", "tray.recent", "tray.recent.top-1", "tray.recent.top-2", "tray.quit"} {
		if !seen[want] {
			t.Fatalf("托盘菜单缺少预期稳定 ID：%q（实际=%v）", want, seen)
		}
	}
}
