package prefs

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestSidebarShortcutsDefaultToggleEmptyAndPersist(t *testing.T) {
	var p Preferences
	wantTopDefault := []string{SidebarTopNavHome, SidebarShortcutScheduled, SidebarShortcutSSH}
	wantListDefault := []string{SidebarShortcutExtensions, SidebarShortcutGallery}
	if got := p.ResolvedSidebarTopNav(); !slices.Equal(got, wantTopDefault) {
		t.Fatalf("未自定义时应返回默认顶部导航集 %v，实际=%v", wantTopDefault, got)
	}
	if got := p.ResolvedSidebarShortcuts(); !slices.Equal(got, wantListDefault) {
		t.Fatalf("未自定义时应返回默认快捷集 %v，实际=%v", wantListDefault, got)
	}
	if p.HasCustomSidebarTopNav() || p.HasCustomSidebarShortcuts() || p.HasCustomSidebarNav() {
		t.Fatal("未自定义时 HasCustomSidebar* 均应为 false")
	}

	// 逐个移除全部默认快捷列表项后，应保持显式空列表（而非回退默认）。
	for _, id := range wantListDefault {
		if pinned := p.ToggleSidebarShortcut(id); pinned {
			t.Fatalf("移除 %q 后应返回 false", id)
		}
	}
	if got := p.ResolvedSidebarShortcuts(); len(got) != 0 {
		t.Fatalf("清空全部快捷项后应为空切片，实际=%v", got)
	}
	if !p.HasCustomSidebarShortcuts() {
		t.Fatal("主动清空后 HasCustomSidebarShortcuts 应为 true")
	}

	// JSON 序列化再反序列化后仍应保留空列表，不回退默认集合。
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("序列化偏好失败: %v", err)
	}
	var loaded Preferences
	if err := json.Unmarshal(raw, &loaded); err != nil {
		t.Fatalf("反序列化偏好失败: %v", err)
	}
	if loaded.SidebarShortcuts == nil || len(loaded.ResolvedSidebarShortcuts()) != 0 {
		t.Fatalf("持久化后应保留显式空快捷列表，实际=%v", loaded.ResolvedSidebarShortcuts())
	}

	// 全局互斥：将默认位于顶部导航的 ssh 加入快捷列表时，应自动从顶部导航迁出。
	if !loaded.ToggleSidebarShortcut(SidebarShortcutPullRequests) || !loaded.ToggleSidebarShortcut(SidebarShortcutSSH) {
		t.Fatal("添加 pull-requests 与 ssh 应返回 true")
	}
	if loaded.IsSidebarTopNavPinned(SidebarShortcutSSH) {
		t.Fatal("ssh 加入快捷列表后必须自动从顶部导航迁出以保持全局互斥")
	}
	loaded.ToggleSidebarShortcut("hidden-plugin")
	if !loaded.MoveSidebarShortcut([]string{SidebarShortcutPullRequests, SidebarShortcutSSH}, 1, 0) {
		t.Fatal("MoveSidebarShortcut 应成功交换顺序")
	}
	wantMoved := []string{SidebarShortcutSSH, SidebarShortcutPullRequests, "hidden-plugin"}
	if got := loaded.ResolvedSidebarShortcuts(); !slices.Equal(got, wantMoved) {
		t.Fatalf("拖拽排序应保留暂不可见的已固定项：want=%v got=%v", wantMoved, got)
	}

	// 顶部导航：home 永远不可移出且固定置首；加入快捷列表已有项时自动互斥迁出。
	if !loaded.ToggleSidebarTopNav(SidebarTopNavHome) {
		t.Fatal("内置 home 不可从顶部导航移出")
	}
	if loaded.ToggleSidebarShortcut(SidebarTopNavHome) {
		t.Fatal("内置 home 不可添加到快捷列表")
	}
	if !loaded.ToggleSidebarTopNav(SidebarShortcutSSH) {
		t.Fatal("将 ssh 迁回顶部导航应返回 true")
	}
	if loaded.IsSidebarShortcutPinned(SidebarShortcutSSH) {
		t.Fatal("ssh 迁回顶部导航后应从快捷列表自动移除")
	}
	if loaded.MoveSidebarTopNav([]string{SidebarTopNavHome, SidebarShortcutScheduled, SidebarShortcutSSH}, 0, 2) {
		t.Fatal("内置 home 不可被拖拽离首位")
	}
	if !loaded.MoveSidebarTopNav([]string{SidebarTopNavHome, SidebarShortcutScheduled, SidebarShortcutSSH}, 2, 1) {
		t.Fatal("顶部导航非 home 项应支持拖拽重排")
	}
	if got := loaded.ResolvedSidebarTopNav(); !slices.Equal(got, []string{SidebarTopNavHome, SidebarShortcutSSH, SidebarShortcutScheduled}) {
		t.Fatalf("顶部导航重排结果不符：got=%v", got)
	}

	// 恢复全部默认。
	loaded.ResetAllSidebarNav()
	if got := loaded.ResolvedSidebarShortcuts(); !slices.Equal(got, wantListDefault) || loaded.HasCustomSidebarNav() {
		t.Fatalf("ResetAllSidebarNav 应恢复双入口默认：got=%v custom=%v", got, loaded.HasCustomSidebarNav())
	}
}

func TestSidebarTopNavLegacyMigrationAvoidsDuplicates(t *testing.T) {
	// 模拟老版本仅配置过 sidebarShortcuts（包含 scheduled、ssh），升级后 sidebarTopNav 为 nil 时不得出现重复项。
	legacy := []string{SidebarShortcutExtensions, SidebarShortcutScheduled, SidebarShortcutSSH}
	p := Preferences{SidebarShortcuts: &legacy}
	if got := p.ResolvedSidebarTopNav(); !slices.Equal(got, []string{SidebarTopNavHome}) {
		t.Fatalf("旧配置迁移时默认顶部导航应剔除快捷列表已有项，避免重复：got=%v", got)
	}
	if got := p.ResolvedSidebarShortcuts(); !slices.Equal(got, legacy) {
		t.Fatalf("旧配置快捷列表应保持原样：got=%v", got)
	}
}
