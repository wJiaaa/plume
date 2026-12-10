// t3_fields_boundary_test.go 覆盖 markdown.Options.Theme 单入口字段的静态、热更新与 nil 默认回退边界。
package markdown

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestT3MarkdownOptionsThemeBoundaries(t *testing.T) {
	th1 := &Theme{FontSize: 14, Text: s.Hex("#111111"), Link: s.Hex("#0066cc")}
	th2 := &Theme{FontSize: 16, Text: s.Hex("#eeeeee"), Link: s.Hex("#66aaff")}
	thSig := ui.NewSignal(th1)

	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(320), s.Gap(8)).Children(func() {
			View("动态主题正文", &Options{Theme: thSig.Get}).Key("t3-md-dyn")
			View("静态闭包正文", &Options{Theme: func() *Theme { return th1 }}).Key("t3-md-static")
			View("默认主题正文", &Options{}).Key("t3-md-nil")
		})
	}, 360, 200)
	defer tt.Close()
	tt.Frame()

	if !tt.HasText("动态主题正文") || !tt.HasText("静态闭包正文") || !tt.HasText("默认主题正文") {
		t.Fatalf("Markdown 三种 Theme 入口渲染不完整: %v", tt.Texts())
	}

	thSig.Set(th2)
	tt.Frame()
	thSig.Set(nil)
	tt.Frame()
	if !tt.HasText("动态主题正文") {
		t.Fatalf("Theme 热更新及回退 nil 后正文不应丢失: %v", tt.Texts())
	}

	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("Untracked: %v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("OwnedWrites: %v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("StaticEffects: %v", got)
	}
}
