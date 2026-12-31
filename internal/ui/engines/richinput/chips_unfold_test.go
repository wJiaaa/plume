// chips_unfold_test.go 验证富文本输入框内联芯片原地展开为纯文本及单步 Cmd+Z 撤销恢复契约。
package richinput

import (
	"testing"
)

func TestReplaceChipWithTextAndUndo(t *testing.T) {
	var st State
	chip := InlineChip{ID: "att-1", Label: "粘贴文本 · 12 行", CopyText: "line1\nline2"}
	val := "请看 【粘贴文本 · 12 行】 谢谢"
	st.SyncExternalWithChips(&val, []InlineChip{chip}, 400, 14, 21)

	if ids := st.PresentChipIDs(); len(ids) != 1 || ids[0] != "att-1" {
		t.Fatalf("初始应落位 1 枚芯片，got=%v", ids)
	}

	if !st.ReplaceChipWithText("att-1", "line1\nline2", &val) {
		t.Fatal("ReplaceChipWithText 应返回 true")
	}
	if want := "请看 line1\nline2 谢谢"; val != want {
		t.Fatalf("展开后文本不符：got=%q want=%q", val, want)
	}
	if ids := st.PresentChipIDs(); len(ids) != 0 {
		t.Fatalf("展开后芯片应消失，got=%v", ids)
	}

	// 单步 Undo 应将纯文本撤回为原始内联芯片。
	doc := st.EnsureDoc()
	doc.Undo()
	if ids := st.PresentChipIDs(); len(ids) != 1 || ids[0] != "att-1" {
		t.Fatalf("Undo 后应恢复原芯片，got=%v", ids)
	}
}
