package richinput

import (
	"testing"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestP2ResizeTriggersChipSyncAndLiveThemeRecolorsCodeBlock(t *testing.T) {
	var st State
	val := ui.NewSignal("```go\nfmt.Println(1)\n```")
	darkSig := ui.NewSignal(false)
	chips := []InlineChip{{ID: "att-1", Style: ChipStylePill, Label: "very-long-attachment-file-name-for-width-clamp.txt"}}
	mounts := 0

	tt := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{Dark: darkSig.Get(), Accent: theme.AccentBlue, Contrast: 0.5, Reduced: true}
		})
		theme.Bind(res)
		mounts++
		View(&st, val, res, Options{
			Key:       "p2-richinput",
			Label:     func() string { return "composer" },
			AutoFocus: true,
			Chips:     func() []InlineChip { return chips },
			ChipsVersion: func() int {
				return 1
			},
		})
	}, 520, 260)
	defer tt.Close()
	tt.Frame()

	wideW := st.lastAvailW
	if wideW <= 0 {
		t.Fatalf("expected positive initial lastAvailW, got %v", wideW)
	}

	// 保持 ChipsVersion 与 len(chips) 均不变，仅缩窄窗口宽度：必须重新同步芯片可用宽。
	tt.Resize(260, 260)
	tt.Frame()
	if st.lastAvailW >= wideW-100 {
		t.Fatalf("narrowing viewport did not re-sync chip availW: before=%v after=%v", wideW, st.lastAvailW)
	}

	// 切深色主题：0 重建且 LiveComposerTheme + CodeBlock spans 实时切换至深色文字色。
	darkSig.Set(true)
	tt.Advance(20 * time.Millisecond)
	tt.Frame()
	if mounts != 1 {
		t.Fatalf("theme switch must not remount richinput: mounts=%d", mounts)
	}
	gotCol := st.renderPalette.Ink
	wantDark := theme.Compute(true, theme.AccentBlue, 0.5).Ink
	if gotCol != wantDark {
		t.Fatalf("richinput renderPalette did not update to dark ink: got=%+v want=%+v", gotCol, wantDark)
	}
	// 验证 LiveComposerTheme 使用 s.Palette 语义令牌而非静态 RGB。
	lt := LiveComposerTheme(14, "monospace", 13)
	if lt.Caret != mygostyle.Palette.Text || lt.Selection != mygostyle.Palette.Selection {
		t.Fatalf("LiveComposerTheme must bind Caret/Selection to s.Palette tokens")
	}
	assertCleanReactive(t, tt)
}
