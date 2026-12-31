// pasted_text_popover_test.go 验证已发送用户气泡内粘贴文本芯片的只读预览弹层展开与复制/关闭交互契约。
package transcript

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/ui/tokens/theme"
)

func TestSentPastedTextPreviewPopoverOpensAndCloses(t *testing.T) {
	a := &state.App{}
	cp := a.ActivePane()
	p := theme.Compute(true, theme.AccentBlue, 0.5)

	var anchor ui.Element
	var ctrl *pastedTextPreviewController
	tt := ui.NewTester(func() {
		ctrl = newPastedTextPreviewController()
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(220, 0, 0, 80)).Children(func() {
			anchor = ui.Box().Style(s.Width(120), s.Height(22)).Children(func() {
				ui.Text("chip")
			})
			ctrl.Host(a, "ub-paste-test", cp)
		})
	}, 640, 380)
	tt.SetLocale("zh-Hans")
	tt.Frame()

	ctrl.Open(anchor, "粘贴文本 · 12 行", "first pasted line\nsecond pasted line")
	for range 3 {
		tt.Frame()
	}
	if !tt.HasText("粘贴文本") || !tt.HasText("second pasted line") || !tt.HasText("复制") {
		t.Fatalf("已发送粘贴文本只读弹层缺少标题、正文或复制按钮：texts=%q", tt.Texts())
	}

	if err := tt.Click("关闭"); err != nil {
		t.Fatalf("点击已发送粘贴弹层关闭按钮失败：%v", err)
	}
	for range 3 {
		tt.Frame()
	}
	if ctrl.sig.Peek() != nil {
		t.Fatalf("点击关闭后预览控制器状态应清空，got=%+v", ctrl.sig.Peek())
	}
}
