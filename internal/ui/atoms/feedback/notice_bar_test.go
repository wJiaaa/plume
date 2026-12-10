// notice_bar_test.go 验证 feedback.NoticeBar 的语义级别渲染、明确中文/英文热切动作按钮、点击回调与双主题零重建。
package feedback

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestNoticeBarLocaleSwitchActionClickAndThemeSync(t *testing.T) {
	palSig := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))
	msgSig := ui.NewSignal("本轮执行已停止，可按需继续")
	actSig := ui.NewSignal("继续")
	clicked := 0
	rootBuilds := 0

	tt := ui.NewTester(func() {
		rootBuilds++
		theme.Bind(palSig)
		ui.Column().Style(s.Width(420), s.Padding(12)).Children(func() {
			NoticeBar(NoticeBarSpec{
				Key:         "resume-notice",
				Tone:        NoticeWarning,
				Text:        msgSig.Get,
				ActionLabel: actSig.Get,
				OnAction:    func() { clicked++ },
				Compact:     true,
			})
		})
	}, 440, 120)
	defer tt.Close()
	tt.Frame()

	if !tt.HasText("本轮执行已停止，可按需继续") || !tt.HasText("继续") {
		t.Fatalf("初始中文提示条文案或按钮未命中, texts=%v", tt.Texts())
	}
	if err := tt.Click("继续"); err != nil || clicked != 1 {
		t.Fatalf("点击继续按钮失败: err=%v clicked=%d", err, clicked)
	}

	lightPx := tt.Image().RGBAAt(20, 20)
	msgSig.Set("Turn stopped, continue when ready")
	actSig.Set("Continue")
	palSig.Set(theme.Compute(true, theme.AccentBlue, 0.5))
	tt.Frame()

	if rootBuilds != 1 {
		t.Fatalf("切语言与主题不应触发根重建, rootBuilds=%d", rootBuilds)
	}
	if !tt.HasText("Turn stopped, continue when ready") || !tt.HasText("Continue") {
		t.Fatalf("切换英文后提示条未原地更新, texts=%v", tt.Texts())
	}
	if err := tt.Click("Continue"); err != nil || clicked != 2 {
		t.Fatalf("英文态点击按钮失败: err=%v clicked=%d", err, clicked)
	}
	darkPx := tt.Image().RGBAAt(20, 20)
	if lightPx == darkPx {
		t.Fatalf("切深色主题后 NoticeBar 像素未变化: light=%v dark=%v", lightPx, darkPx)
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
