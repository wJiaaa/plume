// speed_footer_test.go 验证共享内联闪电图标与模型弹层底部「速度（标准 / 快速）」分段行的切换交互与零脏信号契约。
package overlay

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestBuildSpeedFooterAndInlineFastBolt(t *testing.T) {
	fastSig := ui.NewSignal(false)
	var changes []bool
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	palSig := ui.NewSignal(p)

	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		pal := theme.Reader()
		ui.Column().Style(s.Width(272), s.Padding(8), s.Gap(8)).Children(func() {
			ui.Show(fastSig.Get, func() {
				InlineFastBolt(pal, 11.5)
			})
			BuildSpeedFooter(SpeedFooterSpec{
				Key:           "shared-speed",
				Title:         func() string { return "速度" },
				StandardLabel: func() string { return "标准" },
				FastLabel:     func() string { return "快速" },
				FastTooltip:   func() string { return "优先通道加速响应" },
				IsFast:        fastSig.Get,
				OnChange: func(fast bool) {
					changes = append(changes, fast)
					fastSig.Set(fast)
				},
			})
		})
	}, 320, 180)
	defer tt.Close()

	tt.Frame()
	if err := tt.Click("快速"); err != nil {
		t.Fatalf("点击「快速」失败：%v", err)
	}
	tt.Frame()
	if !fastSig.Peek() || len(changes) != 1 || !changes[0] {
		t.Fatalf("点击「快速」后应切为 true，got fast=%v changes=%v", fastSig.Peek(), changes)
	}

	// 重复点击当前已激活档位不得重复触发 OnChange。
	if err := tt.Click("快速"); err != nil {
		t.Fatalf("重复点击「快速」失败：%v", err)
	}
	tt.Frame()
	if len(changes) != 1 {
		t.Fatalf("重复点击已激活档位不应再次回调，changes=%v", changes)
	}

	if err := tt.Click("标准"); err != nil {
		t.Fatalf("点击「标准」失败：%v", err)
	}
	tt.Frame()
	if fastSig.Peek() || len(changes) != 2 || changes[1] {
		t.Fatalf("点击「标准」后应切回 false，got fast=%v changes=%v", fastSig.Peek(), changes)
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected static effects: %v", se)
	}
}
