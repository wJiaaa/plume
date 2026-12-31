// chips_cache_test.go 校验芯片删除、替换与清空时 chipVisuals 与 chipAttachments 的及时回收及撤销自绘兼容性。
package richinput

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func TestChipCacheEvictsDeletedAndReplacedChips(t *testing.T) {
	var st State
	c1 := InlineChip{ID: "att-1", Label: "alpha.go", Icon: icons.FileCode}
	c2 := InlineChip{ID: "att-2", Label: "beta.go", Icon: icons.FileCode}
	c3 := InlineChip{ID: "att-3", Label: "gamma.go", Icon: icons.FileCode}

	val := "查看 【alpha.go】 与 【beta.go】"
	st.SyncExternalWithChips(&val, []InlineChip{c1, c2}, 480, 14, 20.0/14.0)
	if len(st.chipVisuals) != 2 || len(st.chipAttachments) != 2 {
		t.Fatalf("初始芯片缓存数量异常：visuals=%d attachments=%d", len(st.chipVisuals), len(st.chipAttachments))
	}

	// 1. RemoveChipsByID 仅删除 att-1 时，缓存必须驱逐 att-1 并保留 att-2。
	if !st.RemoveChipsByID("att-1", &val) {
		t.Fatal("RemoveChipsByID(att-1) 应返回 true")
	}
	if _, ok := st.chipVisuals["att-1"]; ok {
		t.Fatal("RemoveChipsByID 后 chipVisuals 仍残留 att-1")
	}
	if _, ok := st.chipAttachments["att-1"]; ok {
		t.Fatal("RemoveChipsByID 后 chipAttachments 仍残留 att-1")
	}
	if _, ok := st.chipVisuals["att-2"]; !ok {
		t.Fatal("仍在正文中的 att-2 不应被误驱逐")
	}
	if _, ok := st.chipAttachments["att-2"]; !ok {
		t.Fatal("仍在正文中的 att-2 Attachment 不应被误驱逐")
	}

	// 2. ReplaceMarkdownWithChips 替换为新芯片 att-3 时，旧芯片 att-2 必须被驱逐。
	st.ReplaceMarkdownWithChips("改为 【gamma.go】", &val, []InlineChip{c3}, 480, 14, 20.0/14.0)
	if len(st.chipVisuals) != 1 || len(st.chipAttachments) != 1 {
		t.Fatalf("ReplaceMarkdownWithChips 后缓存应仅剩 att-3：visuals=%v attachments=%v", st.chipVisuals, st.chipAttachments)
	}
	if _, ok := st.chipVisuals["att-3"]; !ok {
		t.Fatal("替换后的 att-3 应保留在 chipVisuals")
	}

	// 3. SyncChipsInDoc(removeMissing=true) 移除文档中缺失芯片后，两张缓存表应清空。
	if !st.SyncChipsInDoc(nil, true, 480, 14, 20.0/14.0, &val) {
		t.Fatal("SyncChipsInDoc(removeMissing=true) 应移除 att-3")
	}
	if len(st.chipVisuals) != 0 || len(st.chipAttachments) != 0 {
		t.Fatalf("全部芯片移除后缓存应为空：visuals=%d attachments=%d", len(st.chipVisuals), len(st.chipAttachments))
	}

	// 4. 插入芯片后经 SetMarkdown 清空（如发送消息或切换会话），两张缓存表应归零。
	st.InsertChipsAtCaret([]InlineChip{c1, c2}, 480, 14, 20.0/14.0, &val)
	if len(st.chipVisuals) != 2 || len(st.chipAttachments) != 2 {
		t.Fatalf("重新插入后缓存数量异常：visuals=%d attachments=%d", len(st.chipVisuals), len(st.chipAttachments))
	}
	st.SetMarkdown("", &val)
	if len(st.chipVisuals) != 0 || len(st.chipAttachments) != 0 {
		t.Fatalf("SetMarkdown 清空后缓存应为空：visuals=%d attachments=%d", len(st.chipVisuals), len(st.chipAttachments))
	}
}

func TestChipUndoRendersAfterCacheEviction(t *testing.T) {
	pal := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0))
	var st State
	value := ui.NewSignal("测试")
	c1 := InlineChip{ID: "u-1", Label: "first.md", Icon: icons.FileCode}
	c2 := InlineChip{ID: "u-2", Label: "second.md", Icon: icons.FileCode}
	chips := []InlineChip{c1, c2}

	tt := ui.NewTester(func() {
		View(&st, value, pal, Options{
			Key:          "chip-cache-undo",
			Label:        func() string { return "缓存撤销测试框" },
			AutoFocus:    true,
			PadTop:       8,
			PadRight:     12,
			PadBottom:    8,
			PadLeft:      12,
			Chips:        func() []InlineChip { return chips },
			ChipsVersion: func() int { return 1 },
		})
	}, 480, 160)
	t.Cleanup(tt.Close)
	tt.Frame()

	st.SetCaretEnd()
	st.InsertChipsAtCaret(chips, 440, 14, 20.0/14.0, nil)
	tt.Frame()
	if len(st.chipVisuals) != 2 || len(st.chipAttachments) != 2 {
		t.Fatalf("插入两枚芯片后缓存异常：visuals=%d attachments=%d", len(st.chipVisuals), len(st.chipAttachments))
	}

	// 退格删除第二枚芯片后，缓存立即驱逐 u-2。
	st.SetCaretEnd()
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if _, ok := st.chipVisuals["u-2"]; ok {
		t.Fatal("退格删除 u-2 后 chipVisuals 不应继续保留 u-2")
	}
	if _, ok := st.chipAttachments["u-2"]; ok {
		t.Fatal("退格删除 u-2 后 chipAttachments 不应继续保留 u-2")
	}

	// Cmd+Z 撤销恢复 u-2 后，附件 Draw 兜底仍可正常自绘并登记绘制矩形。
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	if !slices.Equal(st.PresentChipIDs(), []string{"u-1", "u-2"}) {
		t.Fatalf("撤销后正文应恢复两枚芯片，got=%v", st.PresentChipIDs())
	}
	if r := st.ChipRect("u-2"); r.W <= 0 || r.H <= 0 {
		t.Fatalf("撤销恢复的芯片 u-2 应完成正常自绘，rect=%+v", r)
	}
	assertCleanReactive(t, tt)
}

func TestSyncChipsInDocRebindsAttachmentAllFieldsAndSafeMetaCompare(t *testing.T) {
	var st State
	c1 := InlineChip{ID: "att-1", Label: "alpha.go", CopyText: "copy-v1", Icon: icons.FileCode}
	val := "查看 【alpha.go】"
	st.SyncExternalWithChips(&val, []InlineChip{c1}, 480, 14, 20.0/14.0)

	// 模拟撤销栈带回的独立旧 Attachment 指针（残留额外字段 URL/KeepBuilt 与旧 CopyText）。
	var docAt *richtext.Attachment
	for _, para := range st.EnsureDoc().Text().Paragraphs() {
		for _, r := range para.Runs {
			if r.Attributes.Attachment != nil {
				docAt = r.Attributes.Attachment
			}
		}
	}
	if docAt == nil {
		t.Fatal("文档中未找到芯片 Attachment")
	}
	docAt.URL = "stale://url"
	docAt.KeepBuilt = true
	docAt.Data = ChipMeta{ID: "att-1", CopyText: "stale-copy"}
	// 令缓存指向另一实例，强制走 prevAt != at 原地覆盖路径。
	st.chipAttachments["att-1"] = &richtext.Attachment{}

	if !st.SyncChipsInDoc([]InlineChip{c1}, false, 480, 14, 20.0/14.0, &val) {
		t.Fatal("旧 Attachment 存在 URL/KeepBuilt/Data 偏差时 SyncChipsInDoc 应报告变更")
	}
	if st.chipAttachments["att-1"] != docAt {
		t.Fatal("SyncChipsInDoc 应将文档旧指针原位收编回缓存")
	}
	if docAt.URL != "" || docAt.KeepBuilt {
		t.Fatalf("*prevAt = *at 应覆盖清零残留的 URL/KeepBuilt 字段：%+v", docAt)
	}
	if meta, ok := docAt.Data.(ChipMeta); !ok || meta.CopyText != "copy-v1" {
		t.Fatalf("Attachment.Data 应同步更新为最新 ChipMeta：got=%#v", docAt.Data)
	}

	// chipMetaDataEqual 对不可比较动态类型（切片/函数）绝不可 panic。
	if chipMetaDataEqual([]int{1}, []int{1}) {
		t.Fatal("非 ChipMeta 切片不应判等")
	}
	if chipMetaDataEqual(func() {}, ChipMeta{ID: "att-1"}) {
		t.Fatal("func 与 ChipMeta 不应判等")
	}
	if !chipMetaDataEqual(nil, nil) {
		t.Fatal("双 nil 应判等")
	}
}
