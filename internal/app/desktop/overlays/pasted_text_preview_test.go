// pasted_text_preview_test.go 验证输入框粘贴文本芯片预览弹层的锚点展示、展开为纯文本与移除交互契约。
package overlays

import (
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestPastedTextPreviewPopoverUnfoldAndRemove(t *testing.T) {
	body := strings.Repeat("error line\n", 11) + "tail"
	makeApp := func() (*state.App, *pane.ChatPane, *state.PaneScope) {
		a := &state.App{}
		cp := a.ActivePane()
		comp := cp.EnsureComposer()
		att := pane.PendingAttachment{
			Id:         "att-1",
			Name:       "pasted-1.txt",
			Kind:       kit.AttachmentKindText,
			MediaType:  "text/plain",
			TextBody:   body,
			TotalChars: len([]rune(body)),
		}
		comp.Attachments = []pane.PendingAttachment{att}
		pane.RelabelAttachmentsWithLocale(comp.Attachments, locales.In("zh-Hans"))
		comp.Input = "请分析 【" + comp.Attachments[0].Label + "】"
		comp.ComposerField.SyncExternalWithChips(&comp.Input, comp.InlineAttachmentChips(locales.In("zh-Hans")), 420, 14, 21)
		comp.SyncInsertedChips()
		comp.PastePreviewID = "att-1"
		comp.AttachmentChips.AnchorRect = ui.Rect{X: 100, Y: 310, W: 140, H: 20}
		ps := a.MainWindow().EnsurePane(cp)
		return a, cp, ps
	}

	p := theme.Compute(true, theme.AccentBlue, 0.5)

	// 1. 打开预览弹层并点击「展开为纯文本」，验证原文原位展开、芯片卸下与撤销池保留。
	a1, cp1, ps1 := makeApp()
	v1 := newView(a1, nil)
	tt1 := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
			v1.buildPastedTextPreviewPopoverFor(a1.MainWindow(), ps1)
		})
	}, 720, 420)
	tt1.SetLocale("zh-Hans")
	for range 3 {
		tt1.Frame()
	}
	assertReactiveClean(t, tt1)
	if !tt1.HasText("粘贴文本") || !tt1.HasText("展开为纯文本") {
		t.Fatalf("粘贴预览弹层缺少标题或展开按钮：texts=%q", tt1.Texts())
	}
	if err := tt1.Click("展开为纯文本"); err != nil {
		t.Fatalf("点击展开为纯文本失败：%v", err)
	}
	tt1.Frame()
	assertReactiveClean(t, tt1)
	comp1 := cp1.EnsureComposer()
	if comp1.PastePreviewID != "" || len(comp1.Attachments) != 0 {
		t.Fatalf("展开后应关闭预览并清空待发粘贴附件：preview=%q atts=%+v", comp1.PastePreviewID, comp1.Attachments)
	}
	if !strings.Contains(comp1.Input, body) {
		t.Fatalf("展开后输入框正文应包含原粘贴文本：input=%q", comp1.Input)
	}

	// 2. 打开预览弹层并点击「移除」，验证附件卸载、预览关闭且芯片从文档移除。
	a2, cp2, ps2 := makeApp()
	v2 := newView(a2, nil)
	tt2 := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
			v2.buildPastedTextPreviewPopoverFor(a2.MainWindow(), ps2)
		})
	}, 720, 420)
	tt2.SetLocale("zh-Hans")
	for range 3 {
		tt2.Frame()
	}
	assertReactiveClean(t, tt2)
	if err := tt2.Click("移除"); err != nil {
		t.Fatalf("点击移除按钮失败：%v", err)
	}
	tt2.Frame()
	assertReactiveClean(t, tt2)
	comp2 := cp2.EnsureComposer()
	if comp2.PastePreviewID != "" || len(comp2.Attachments) != 0 {
		t.Fatalf("移除后应关闭预览并清空附件：preview=%q atts=%+v", comp2.PastePreviewID, comp2.Attachments)
	}
	if _, stashed := comp2.AttachmentChips.Detached["att-1"]; !stashed {
		t.Fatal("移除后附件应暂存撤销池以支持 Cmd+Z 恢复")
	}
}
