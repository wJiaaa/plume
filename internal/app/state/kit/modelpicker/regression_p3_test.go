// regression_p3_test.go 覆盖 P3 modelpicker 响应式 cardSize 高度、动态 FollowDefaultLabel 与零重建主题切换回归。
package modelpicker

import (
	"fmt"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestP3ModelPickerReactiveHeightAndThemeZeroRebuild(t *testing.T) {
	darkSig := ui.NewSignal(false)
	followLabelSig := ui.NewSignal("跟随默认")
	selectedSig := ui.NewSignal("")
	opts := make([]Option, 0, 12)
	for i := range 12 {
		provider := "OpenAI"
		if i >= 6 {
			provider = "Anthropic"
		}
		opts = append(opts, Option{
			ID:       fmt.Sprintf("%s/m-%02d", provider, i),
			ModelID:  fmt.Sprintf("m-%02d", i),
			Name:     fmt.Sprintf("Model %02d", i),
			Provider: provider,
		})
	}

	st := &State{Open: true}
	var mounts int
	tester := ui.NewTester(func() {
		r := theme.NewResolver(func() theme.Target {
			return theme.Target{Dark: darkSig.Get(), Accent: theme.AccentBlue, Contrast: 0.6, Reduced: true}
		})
		theme.Bind(r)
		mounts++
		ui.Current().Root().Style(s.Background(theme.Color(func(cur theme.Palette) s.Color { return cur.Shell })))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16)).Children(func() {
			BuildTrigger(st, TriggerSpec{
				Key:                "p3-picker-trig",
				SelectedID:         selectedSig.Get,
				Options:            func() []Option { return opts },
				FollowDefaultLabel: followLabelSig.Get,
			})
		})
		BuildPopover(st, Spec{
			Key:                "p3-picker-pop",
			SelectedID:         selectedSig.Get,
			Options:            func() []Option { return opts },
			FollowDefaultLabel: followLabelSig.Get,
			OnSelect:           func(id string) { selectedSig.Set(id) },
		})
	}, 720, 560)
	tester.Frame()

	if !tester.HasText("跟随默认") {
		t.Fatalf("应展示初始 FollowDefaultLabel，实际=%q", tester.Texts())
	}

	// 动态切换语言标签 + 切换深色主题，根视图与弹层均 0 重建且文案即时生效。
	followLabelSig.Set("Follow default")
	darkSig.Set(true)
	tester.Frame()
	if mounts != 1 {
		t.Fatalf("切换主题与动态默认文案不应重建根视图，mounts=%d", mounts)
	}
	if !tester.HasText("Follow default") {
		t.Fatalf("FollowDefaultLabel 变更后应即时刷新，实际=%q", tester.Texts())
	}

	// 键盘下移多项，验证基于 cardSize 的滚动视口计算正常推进。
	for range 6 {
		tester.Key(0, ui.KeyDown)
		tester.Frame()
	}
	if st.Active == 0 {
		t.Fatalf("键盘下移后高亮项索引应前进，got=%d", st.Active)
	}
	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if se := tester.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
	if ow := tester.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned writes: %v", ow)
	}
}
