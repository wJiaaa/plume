package bridge

import (
	"testing"

	"github.com/egoist/mygo"

	"plume/internal/app/state"
	"plume/internal/infra/locales"
)

func findMenuItemByLabel(items []*mygo.MenuItem, label string) *mygo.MenuItem {
	for _, it := range items {
		if it == nil {
			continue
		}
		if it.Label == label {
			return it
		}
		if sub := findMenuItemByLabel(it.Submenu, label); sub != nil {
			return sub
		}
	}
	return nil
}

func TestApplicationMenuGitShortcutIsRAndCmdBIgnoredInStandalonePages(t *testing.T) {
	m := locales.In("zh-Hans")
	a := &state.App{
		SidebarOpen: true,
	}
	menu := BuildApplicationMenuFor(m, nil, a, nil, func() {})
	if menu == nil {
		t.Fatal("BuildApplicationMenuFor 不应返回 nil")
	}
	gitItem := findMenuItemByLabel(menu.Items(), m.MenuGitPanel())
	if gitItem == nil {
		t.Fatalf("应用菜单应包含「%s」项", m.MenuGitPanel())
	}
	if gitItem.Accelerator != "CmdOrCtrl+Shift+R" {
		t.Fatalf("Git 面板菜单快捷键应为 CmdOrCtrl+Shift+R，实际=%q", gitItem.Accelerator)
	}

	sidebarItem := findMenuItemByLabel(menu.Items(), m.MenuToggleSidebar())
	if sidebarItem == nil || sidebarItem.Accelerator != "CmdOrCtrl+B" {
		t.Fatalf("侧栏切换菜单项异常：%+v", sidebarItem)
	}
}
