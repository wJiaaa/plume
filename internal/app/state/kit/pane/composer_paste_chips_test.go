// composer_paste_chips_test.go 验证草稿中粘贴文本芯片的唯一命名、原地编辑、移除与展开在不误删其他芯片时的行为契约。
package pane

import (
	"strings"
	"testing"

	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
)

func TestPastedAttachmentEditUnfoldAndRemovePreservesOtherChips(t *testing.T) {
	m := locales.In("zh-Hans")
	body1 := strings.Repeat("alpha\n", 10) + "end1"
	body2 := strings.Repeat("beta\n", 11) + "end2"

	draft := &ComposerDraftState{
		Quotes: []DraftQuote{
			{Id: "q-1", Text: "引文内容", From: "assistant"},
		},
		Attachments: []PendingAttachment{
			{Id: "att-1", Name: "pasted-1.txt", Kind: kit.AttachmentKindText, MediaType: "text/plain", TextBody: body1, TotalChars: len([]rune(body1))},
			{Id: "att-2", Name: "pasted-2.txt", Kind: kit.AttachmentKindText, MediaType: "text/plain", TextBody: body2, TotalChars: len([]rune(body2))},
		},
		PastePreviewID: "att-2",
	}
	RelabelAttachmentsWithLocale(draft.Attachments, m)
	draft.Input = "前文 【" + draft.Quotes[0].ChipToken() + "】 【" + draft.Attachments[0].Label + "】 【" + draft.Attachments[1].Label + "】 尾文"
	allInitChips := append(draft.InlineAttachmentChips(m), draft.InlineQuoteChips(icons.QuoteOpen)...)
	draft.ComposerField.SyncExternalWithChips(&draft.Input, allInitChips, 480, 14, 21)
	draft.SyncInsertedChips()

	if got := draft.NextUniquePastedName(); got != "pasted-3.txt" {
		t.Fatalf("NextUniquePastedName=%q want pasted-3.txt", got)
	}

	// 编辑粘贴块正文应刷新 TextBody、TotalChars 与芯片标签；空空白输入应被拒改。
	if draft.UpdatePastedAttachmentText("att-1", "   \n  ", m, 480, 14, 21) {
		t.Fatal("纯空白文本不应覆写粘贴正文")
	}
	if !draft.UpdatePastedAttachmentText("att-1", "one\r\ntwo\r\nthree", m, 480, 14, 21) {
		t.Fatal("UpdatePastedAttachmentText 应返回 true")
	}
	if draft.Attachments[0].TextBody != "one\ntwo\nthree" || draft.Attachments[0].Label != "粘贴文本 · 3 行" {
		t.Fatalf("更新后附件元数据不符：%+v", draft.Attachments[0])
	}

	// 移除 att-1：仅移除 att-1、顺延 att-2 为无序号标签，且绝不误删引文芯片 q-1。
	removed, closedPreview := draft.RemoveAttachmentChipByID("att-1", m, 480, 14, 21)
	if !removed || closedPreview {
		t.Fatalf("RemoveAttachmentChipByID=(%v,%v), want (true,false)", removed, closedPreview)
	}
	if _, stashed := draft.AttachmentChips.Detached["att-1"]; !stashed {
		t.Fatal("移除后的 att-1 应暂存至撤销池")
	}
	if got := draft.NextUniquePastedName(); got != "pasted-3.txt" {
		t.Fatalf("暂存池中的 pasted-1.txt 仍应参与防重名，got=%q", got)
	}
	if len(draft.Attachments) != 1 || draft.Attachments[0].Label != "粘贴文本 · 12 行" {
		t.Fatalf("移除首枚粘贴块后剩余块应顺延重编，got=%+v", draft.Attachments)
	}
	assertChipPresent(t, draft.ComposerField.PresentChipIDs(), "quote:q-1")
	assertChipPresent(t, draft.ComposerField.PresentChipIDs(), "att-2")

	// 展开 att-2：原地替换为纯文本、关闭预览并继续保留 quote:q-1 芯片。
	unfolded, closedPreview := draft.UnfoldPastedAttachment("att-2", m, 480, 14, 21)
	if !unfolded || !closedPreview || draft.PastePreviewID != "" {
		t.Fatalf("UnfoldPastedAttachment=(%v,%v) preview=%q", unfolded, closedPreview, draft.PastePreviewID)
	}
	if len(draft.Attachments) != 0 {
		t.Fatalf("展开后待发附件应清空，got=%+v", draft.Attachments)
	}
	if !strings.Contains(draft.Input, body2) {
		t.Fatalf("展开后正文应包含原粘贴文本：input=%q", draft.Input)
	}
	assertChipPresent(t, draft.ComposerField.PresentChipIDs(), "quote:q-1")
}

func assertChipPresent(t *testing.T, ids []string, want string) {
	t.Helper()
	for _, id := range ids {
		if id == want {
			return
		}
	}
	t.Fatalf("期望芯片 %q 仍在文档中，实际=%v", want, ids)
}
