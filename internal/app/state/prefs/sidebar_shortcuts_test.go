package prefs

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestSidebarShortcutsDefaultToggleEmptyAndPersist(t *testing.T) {
	var p Preferences
	wantDefault := []string{SidebarShortcutExtensions, SidebarShortcutScheduled, SidebarShortcutGallery}
	if got := p.ResolvedSidebarShortcuts(); !slices.Equal(got, wantDefault) {
		t.Fatalf("未自定义时应返回默认快捷集 %v，实际=%v", wantDefault, got)
	}
	if p.HasCustomSidebarShortcuts() {
		t.Fatal("未自定义时 HasCustomSidebarShortcuts 应为 false")
	}

	// 逐个移除全部默认项后，应保持显式空列表（而非回退默认）。
	for _, id := range wantDefault {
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

	// 新增快捷项与拖拽排序。
	if !loaded.ToggleSidebarShortcut("pullrequests") || !loaded.ToggleSidebarShortcut("ssh") {
		t.Fatal("添加 pullrequests 与 ssh 应返回 true")
	}
	loaded.ToggleSidebarShortcut("hidden-plugin")
	if !loaded.MoveSidebarShortcut([]string{"pullrequests", "ssh"}, 1, 0) {
		t.Fatal("MoveSidebarShortcut 应成功交换顺序")
	}
	wantMoved := []string{"ssh", "pullrequests", "hidden-plugin"}
	if got := loaded.ResolvedSidebarShortcuts(); !slices.Equal(got, wantMoved) {
		t.Fatalf("拖拽排序应保留暂不可见的已固定项：want=%v got=%v", wantMoved, got)
	}

	// 恢复默认。
	loaded.ResetSidebarShortcuts()
	if got := loaded.ResolvedSidebarShortcuts(); !slices.Equal(got, wantDefault) || loaded.HasCustomSidebarShortcuts() {
		t.Fatalf("ResetSidebarShortcuts 应恢复默认：got=%v custom=%v", got, loaded.HasCustomSidebarShortcuts())
	}
}
