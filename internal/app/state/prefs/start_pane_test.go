// start_pane_test.go 验证开始页自定义分区显隐偏好的清洗、不可变切换与 JSON 落盘兼容。
package prefs

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestStartPanePrefsToggleAndPersistence(t *testing.T) {
	var p Preferences
	if got := p.StartPanePrefs(); got.HiddenCount() != 0 {
		t.Fatalf("默认应零隐藏分区，实际=%d", got.HiddenCount())
	}

	next := p.StartPanePrefs().ToggleSectionHidden("links")
	if !next.IsSectionHidden("links") || next.IsSectionHidden("background_tasks") {
		t.Fatalf("切换 links 隐藏后状态异常: %+v", next)
	}
	next2 := next.ToggleSectionHidden("uploads")
	if next.HiddenCount() != 1 || next2.HiddenCount() != 2 {
		t.Fatalf("ToggleSectionHidden 不应修改旧切片: prev=%+v next=%+v", next, next2)
	}
	if !slices.Equal(next2.HiddenSections, []string{"links", "uploads"}) {
		t.Fatalf("隐藏列表顺序异常: %v", next2.HiddenSections)
	}

	// JSON 序列化与反序列化保持一致。
	p.StartPane = &next2
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}
	var decoded Preferences
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if !decoded.StartPanePrefs().IsSectionHidden("links") || !decoded.StartPanePrefs().IsSectionHidden("uploads") {
		t.Fatalf("反序列化后丢失隐藏分区: %+v", decoded.StartPane)
	}

	// 再次切换取消隐藏并测试 ShowAllSections。
	restored := decoded.StartPanePrefs().ToggleSectionHidden("links")
	if restored.IsSectionHidden("links") || !restored.IsSectionHidden("uploads") {
		t.Fatalf("取消隐藏 links 失败: %+v", restored)
	}
	all := restored.ShowAllSections()
	if all.HiddenCount() != 0 {
		t.Fatalf("ShowAllSections 后应归零，实际=%+v", all)
	}
}
