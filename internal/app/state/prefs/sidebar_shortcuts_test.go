package prefs

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestSidebarShortcutsDefaultToggleEmptyAndPersist(t *testing.T) {
	const testOpsShortcut = "ext:com.example.ops:ops"
	if SidebarShortcutGallery != "ext:plume.image:gallery" ||
		SidebarShortcutPullRequests != "ext:plume.pull-requests:pull-requests" {
		t.Fatalf("内置侧栏独立页常量必须使用规范 ext:<pluginID>:<slotID> 格式：gallery=%q pr=%q",
			SidebarShortcutGallery, SidebarShortcutPullRequests)
	}
	var p Preferences
	wantTopDefault := []string{SidebarTopNavHome, SidebarShortcutPullRequests}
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

	// 全局互斥：将默认位于顶部导航的 pull-requests 加入快捷列表时，应自动从顶部导航迁出。
	if !loaded.ToggleSidebarShortcut(SidebarShortcutGallery) || !loaded.ToggleSidebarShortcut(SidebarShortcutPullRequests) {
		t.Fatal("添加 gallery 与 pull-requests 应返回 true")
	}
	if loaded.IsSidebarTopNavPinned(SidebarShortcutPullRequests) {
		t.Fatal("pull-requests 加入快捷列表后必须自动从顶部导航迁出以保持全局互斥")
	}
	loaded.ToggleSidebarShortcut("hidden-plugin")
	if !loaded.MoveSidebarShortcut([]string{SidebarShortcutGallery, SidebarShortcutPullRequests}, 1, 0) {
		t.Fatal("MoveSidebarShortcut 应成功交换顺序")
	}
	wantMoved := []string{SidebarShortcutPullRequests, SidebarShortcutGallery, "hidden-plugin"}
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
	if !loaded.ToggleSidebarTopNav(SidebarShortcutPullRequests) {
		t.Fatal("将 pull-requests 迁回顶部导航应返回 true")
	}
	if loaded.IsSidebarShortcutPinned(SidebarShortcutPullRequests) {
		t.Fatal("pull-requests 迁回顶部导航后应从快捷列表自动移除")
	}
	if !loaded.ToggleSidebarTopNav(testOpsShortcut) {
		t.Fatal("将市场页加入顶部导航应返回 true")
	}
	if loaded.MoveSidebarTopNav([]string{SidebarTopNavHome, SidebarShortcutPullRequests, testOpsShortcut}, 0, 2) {
		t.Fatal("内置 home 不可被拖拽离首位")
	}
	if !loaded.MoveSidebarTopNav([]string{SidebarTopNavHome, SidebarShortcutPullRequests, testOpsShortcut}, 2, 1) {
		t.Fatal("顶部导航非 home 项应支持拖拽重排")
	}
	if got := loaded.ResolvedSidebarTopNav(); !slices.Equal(got, []string{SidebarTopNavHome, testOpsShortcut, SidebarShortcutPullRequests}) {
		t.Fatalf("顶部导航重排结果不符：got=%v", got)
	}

	// 恢复全部默认。
	loaded.ResetAllSidebarNav()
	if got := loaded.ResolvedSidebarShortcuts(); !slices.Equal(got, wantListDefault) || loaded.HasCustomSidebarNav() {
		t.Fatalf("ResetAllSidebarNav 应恢复双入口默认：got=%v custom=%v", got, loaded.HasCustomSidebarNav())
	}
}

func TestSidebarTopNavLegacyMigrationAvoidsDuplicates(t *testing.T) {
	// 模拟老版本仅配置过 sidebarShortcuts（包含 pull-requests），升级后 sidebarTopNav 为 nil 时不得出现重复项。
	legacy := []string{SidebarShortcutExtensions, SidebarShortcutPullRequests}
	p := Preferences{SidebarShortcuts: &legacy}
	if got := p.ResolvedSidebarTopNav(); !slices.Equal(got, []string{SidebarTopNavHome}) {
		t.Fatalf("旧配置迁移时默认顶部导航应剔除快捷列表已有项，避免重复：got=%v", got)
	}
	if got := p.ResolvedSidebarShortcuts(); !slices.Equal(got, legacy) {
		t.Fatalf("旧配置快捷列表应保持原样：got=%v", got)
	}
}

func TestSidebarNavLegacyBareIDsDeserializeAndNormalize(t *testing.T) {
	// 1. 反序列化包含旧版裸 ID 与规范 ID 混排的 preferences.json，验证一次性映射、原序保留、去重与双栏互斥。
	rawJSON := `{
		"sidebarTopNav": ["home", "pull-requests", "ext:plume.pull-requests:pull-requests", "  "],
		"sidebarShortcuts": ["extensions", "gallery", "ext:plume.image:gallery", "pull-requests", "ext:com.acme.demo:board"]
	}`
	var p Preferences
	if err := json.Unmarshal([]byte(rawJSON), &p); err != nil {
		t.Fatalf("反序列化旧版侧栏偏好失败: %v", err)
	}
	wantTop := []string{
		SidebarTopNavHome,
		SidebarShortcutPullRequests,
	}
	if got := p.ResolvedSidebarTopNav(); !slices.Equal(got, wantTop) {
		t.Fatalf("顶部导航旧裸 ID 归一化结果不符：want=%v got=%v", wantTop, got)
	}
	wantList := []string{
		SidebarShortcutExtensions,
		SidebarShortcutGallery,
		"ext:com.acme.demo:board",
	}
	if got := p.ResolvedSidebarShortcuts(); !slices.Equal(got, wantList) {
		t.Fatalf("快捷列表旧裸 ID 归一化与互斥去重结果不符：want=%v got=%v", wantList, got)
	}
	if !p.IsSidebarTopNavPinned(SidebarShortcutPullRequests) || !p.IsSidebarShortcutPinned(SidebarShortcutGallery) {
		t.Fatal("归一化后应能以规范 ID 命中对应固定状态")
	}

	// 2. 历史仅配置过裸 ID sidebarShortcuts（sidebarTopNav 为 nil）时，默认顶部导航须正确识别并剔除重复项。
	var onlyShortcuts Preferences
	if err := json.Unmarshal([]byte(`{"sidebarShortcuts":["extensions","pull-requests"]}`), &onlyShortcuts); err != nil {
		t.Fatalf("反序列化仅含旧快捷列表的偏好失败: %v", err)
	}
	if got := onlyShortcuts.ResolvedSidebarTopNav(); !slices.Equal(got, []string{SidebarTopNavHome}) {
		t.Fatalf("旧裸 ID 快捷列表迁移时默认顶部导航应剔除重复项：got=%v", got)
	}
	wantOnlyList := []string{SidebarShortcutExtensions, SidebarShortcutPullRequests}
	if got := onlyShortcuts.ResolvedSidebarShortcuts(); !slices.Equal(got, wantOnlyList) {
		t.Fatalf("旧裸 ID 快捷列表应按原序映射为规范常量：want=%v got=%v", wantOnlyList, got)
	}

	// 3. 旧版出厂默认裸 ID 集合反序列化后不应误判为自定义偏离。
	var legacyDefault Preferences
	if err := json.Unmarshal([]byte(`{"sidebarTopNav":["home","pull-requests"],"sidebarShortcuts":["extensions","gallery"]}`), &legacyDefault); err != nil {
		t.Fatalf("反序列化旧版默认偏好失败: %v", err)
	}
	if legacyDefault.HasCustomSidebarTopNav() || legacyDefault.HasCustomSidebarShortcuts() || legacyDefault.HasCustomSidebarNav() {
		t.Fatal("旧版默认裸 ID 集合归一化后应与默认集合等价，HasCustomSidebar* 均应为 false")
	}
}

func TestPlaceSidebarNavAtReorderCrossZoneAndHiddenPreservation(t *testing.T) {
	const testOpsShortcut = "ext:com.example.ops:ops"
	var p Preferences
	// 1. 顶部导航内同区重排 + 保护 home 置首（即使传入 insertIdx=0）。
	if !p.PlaceSidebarTopNavAt([]string{SidebarTopNavHome, SidebarShortcutPullRequests, testOpsShortcut}, testOpsShortcut, 0) {
		t.Fatal("PlaceSidebarTopNavAt 应允许将市场页移至 home 之后首位")
	}
	wantTop := []string{SidebarTopNavHome, testOpsShortcut, SidebarShortcutPullRequests}
	if got := p.ResolvedSidebarTopNav(); !slices.Equal(got, wantTop) {
		t.Fatalf("home 必须始终置首：want=%v got=%v", wantTop, got)
	}
	// home 本身不可被移动。
	if p.PlaceSidebarTopNavAt(wantTop, SidebarTopNavHome, 2) {
		t.Fatal("home 绝不可被重排")
	}

	// 2. 跨区精确落位：将顶部导航的条目拖入快捷列表第 1 位（extensions 与 gallery 之间），自动从顶部导航迁出。
	if !p.PlaceSidebarShortcutAt([]string{SidebarShortcutExtensions, SidebarShortcutGallery}, testOpsShortcut, 1) {
		t.Fatal("PlaceSidebarShortcutAt 应支持跨区精确插位")
	}
	if p.IsSidebarTopNavPinned(testOpsShortcut) {
		t.Fatal("跨区移入快捷列表后应自动从顶部导航迁出")
	}
	wantList := []string{SidebarShortcutExtensions, testOpsShortcut, SidebarShortcutGallery}
	if got := p.ResolvedSidebarShortcuts(); !slices.Equal(got, wantList) {
		t.Fatalf("快捷列表插位顺序不符：want=%v got=%v", wantList, got)
	}

	// 3. 保留暂不可见（停用插件）的已固定顺序。
	p.SetSidebarShortcuts([]string{SidebarShortcutExtensions, "ext:hidden:tool", SidebarShortcutGallery})
	if !p.PlaceSidebarShortcutAt([]string{SidebarShortcutExtensions, SidebarShortcutGallery}, SidebarShortcutPullRequests, 1) {
		t.Fatal("应支持从未固定区拖入快捷列表并保留隐藏插件")
	}
	wantWithHidden := []string{SidebarShortcutExtensions, SidebarShortcutPullRequests, SidebarShortcutGallery, "ext:hidden:tool"}
	if got := p.ResolvedSidebarShortcuts(); !slices.Equal(got, wantWithHidden) {
		t.Fatalf("应保留暂不可见插件顺序：want=%v got=%v", wantWithHidden, got)
	}
}
