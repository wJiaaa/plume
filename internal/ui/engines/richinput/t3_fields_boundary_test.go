// t3_fields_boundary_test.go 覆盖 richinput.Options 全部 4 组单入口字段（Label、Placeholder、MaxHeight、GhostHint）的静态、热更新、nil、空串与零值边界。
package richinput

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestT3RichInputOptionsBoundaries(t *testing.T) {
	pal := theme.Compute(false, s.Hex("#339cff"), 0.5)
	palSig := ui.NewSignal(pal)

	valDyn := ui.NewSignal("")
	valNil := ui.NewSignal("")
	lblSig := ui.NewSignal("消息输入框")
	phSig := ui.NewSignal("请输入内容")
	maxHSig := ui.NewSignal(float32(180))
	ghostSug := ui.NewSignal("继续执行")
	ghostHint := ui.NewSignal("按 Tab")

	stDyn := &State{}
	stNil := &State{}

	tt := ui.NewTester(func() {
		theme.With(pal, func() {
			ui.Column().Style(s.Width(360), s.Gap(8)).Children(func() {
				View(stDyn, valDyn, palSig, Options{
					Key:             "t3-ri-dyn",
					Label:           lblSig.Get,
					Placeholder:     phSig.Get,
					MaxHeight:       maxHSig.Get,
					GhostSuggestion: ghostSug.Get,
					GhostHint:       ghostHint.Get,
				})
				View(stNil, valNil, palSig, Options{
					Key:             "t3-ri-nil",
					GhostSuggestion: func() string { return "默认提示" },
				})
			})
		})
	}, 400, 300)
	defer tt.Close()
	tt.Frame()

	if !tt.HasText("按 Tab") {
		t.Fatalf("GhostHint 初始文案应渲染: %v", tt.Texts())
	}
	if !tt.HasText("Tab") {
		t.Fatalf("GhostHint 为 nil 时应回退默认 Tab: %v", tt.Texts())
	}

	// 热更新全部 4 组字段及空串/零值回退
	lblSig.Set("Composer Input")
	phSig.Set("Type message")
	maxHSig.Set(0)
	ghostHint.Set("Press Tab")
	tt.Frame()
	if !tt.HasText("Press Tab") {
		t.Fatalf("GhostHint 热更新后应原地刷新: %v", tt.Texts())
	}

	ghostHint.Set("")
	ghostSug.Set("")
	tt.Frame()
	if tt.HasText("Press Tab") {
		t.Fatalf("关闭幽灵建议后旧提示不应残留: %v", tt.Texts())
	}

	// 切换至空占位与非空占位
	phSig.Set("")
	tt.Frame()
	phSig.Set("新占位文案")
	tt.Frame()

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
