// session_attach_paste_test.go 验证剪贴板大段纯文本自动折成粘贴芯片、代码块豁免与多类型优先级契约。
package sessionctl

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	chatcomposer "plume/internal/app/chat/composer"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
)

func TestTryPasteClipboardLongTextFoldsAndRespectsCodeContext(t *testing.T) {
	a := &state.App{CurrentID: "sess-paste", DataDir: t.TempDir()}
	panes := a.EnsurePanes()
	cp := panes.Primary
	var clipText string
	a.Host.ReadClipboardText = func() string { return clipText }
	ctrl := &Controller{App: a, ChatComposer: &chatcomposer.Host{}}

	// 1. 短文本不拦截，交由编辑器按普通纯文本粘贴。
	clipText = "short text\nsecond line"
	if ctrl.TryPasteClipboardImageFor(cp) {
		t.Fatal("短文本不应被智能粘贴拦截")
	}
	if len(cp.EnsureComposer().Attachments) != 0 {
		t.Fatalf("短文本不应创建附件：%+v", cp.EnsureComposer().Attachments)
	}

	// 2. 超过 10 行的 CRLF 长文本自动折成 pasted-1.txt 内联芯片。
	clipText = strings.Repeat("log line\r\n", 11) + "last"
	if !ctrl.TryPasteClipboardImageFor(cp) {
		t.Fatal("达到行数阈值的长文本应自动折成芯片")
	}
	comp := cp.EnsureComposer()
	if len(comp.Attachments) != 1 {
		t.Fatalf("期望 1 枚粘贴附件，got=%+v", comp.Attachments)
	}
	att1 := comp.Attachments[0]
	if !att1.IsPastedText() || att1.Name != "pasted-1.txt" || strings.ContainsRune(att1.TextBody, '\r') {
		t.Fatalf("首枚粘贴附件元数据或换行归一化异常：%+v", att1)
	}
	if ids := comp.ComposerField.PresentChipIDs(); len(ids) != 1 || ids[0] != att1.Id {
		t.Fatalf("输入框应落位首枚粘贴芯片，got=%v", ids)
	}

	// 3. 再次粘贴单行 >= 400 字长文本，续编为 pasted-2.txt 并分配序号标签。
	clipText = strings.Repeat("字", kit.SmartPasteMinChars+20)
	if !ctrl.TryPasteClipboardImageFor(cp) {
		t.Fatal("单行超 400 字长文本应自动折成芯片")
	}
	if len(comp.Attachments) != 2 || comp.Attachments[1].Name != "pasted-2.txt" {
		t.Fatalf("第二枚粘贴块命名应递增为 pasted-2.txt，got=%+v", comp.Attachments)
	}

	// 4. 光标位于代码块内时跳过折叠，允许代码原样粘贴。
	codeDraft := "```go\nfmt.Println()\n```"
	comp.Input = codeDraft
	comp.ComposerField.SyncExternal(&comp.Input)
	comp.ComposerField.SetCaret(6) // 落在代码段内部
	if !comp.ComposerField.CaretInCode() {
		t.Fatal("测试前置：光标应位于围栏代码块内")
	}
	clipText = strings.Repeat("code\n", 12) + "end"
	if ctrl.TryPasteClipboardImageFor(cp) {
		t.Fatal("光标位于代码块内时不应拦截折叠粘贴文本")
	}
	if len(comp.Attachments) != 2 {
		t.Fatalf("代码块内跳过后附件数应保持 2，got=%d", len(comp.Attachments))
	}

	// 5. 系统文件剪贴板优先级高于长纯文本。
	sampleFile := filepath.Join(t.TempDir(), "sample.txt")
	if err := os.WriteFile(sampleFile, []byte("file content"), 0o644); err != nil {
		t.Fatal(err)
	}
	comp.Input = ""
	comp.ComposerField.SyncExternal(&comp.Input)
	a.Host.ReadClipboardFiles = func() ([]string, error) { return []string{sampleFile}, nil }
	if !ctrl.TryPasteClipboardImageFor(cp) {
		t.Fatal("剪贴板包含本地文件时应返回 true")
	}
	last := comp.Attachments[len(comp.Attachments)-1]
	if last.SourcePath != filepath.Clean(sampleFile) {
		t.Fatalf("本地文件应优先于纯文本，got=%+v", last)
	}
}
