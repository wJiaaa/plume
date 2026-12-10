package theme_test

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// TestT2FontSyncDecoupledFromPaletteAndPropagatesToThemedBox 验证纯字体切换独立同步到窗口与 ThemedBox，
// 且不触发色板闭包重算、不触发根树重建。
func TestT2FontSyncDecoupledFromPaletteAndPropagatesToThemedBox(t *testing.T) {
	darkSig := ui.NewSignal(false)
	fontSig := ui.NewSignal("")
	mounts := 0
	palEvalCount := 0
	var rootCtx *ui.Context
	var previewFont string
	var previewCodeBg s.Color
	var res *theme.Resolver

	darkPreview := theme.Compute(true, theme.AccentViolet, 0.5)

	tt := ui.NewTesterWith(func() {
		mounts++
		rootCtx = ui.Current()
		res = theme.NewResolver(func() theme.Target {
			return theme.Target{
				Dark:     darkSig.Get(),
				Accent:   theme.AccentBlue,
				Contrast: 0.5,
				UIFont:   fontSig.Get(),
			}
		})
		theme.Bind(res)

		ui.Column().Style(
			s.Width(s.Fill), s.Height(s.Fill),
			s.Background(theme.Color(func(p theme.Palette) s.Color {
				palEvalCount++
				return p.Shell
			})),
		).Children(func() {
			ui.Text("主窗标题").Style(s.TextColor(s.Palette.Text))
			theme.ThemedBox(darkPreview, func() {
				c := ui.Current()
				ui.Box().Style(s.Width(80), s.Height(24)).Draw(func(painter *ui.Painter, r ui.Rect) {
					previewFont = painter.Theme().Font
					painter.Fill(r, theme.Peek().CodeBg, 0)
				})
				previewCodeBg = theme.Peek().CodeBg
				_ = c
				ui.Text("预览文字").Style(s.TextColor(s.Palette.Text))
			}).Style(s.Width(120), s.Height(40))
		})
	}, 240, 120, ui.TesterOptions{Now: time.Unix(1_000_000, 0)})
	defer tt.Close()

	tt.Frame()
	if mounts != 1 {
		t.Fatalf("初始挂载次数应为 1，got=%d", mounts)
	}
	if previewCodeBg != darkPreview.CodeBg {
		t.Fatalf("ThemedBox 内扩展色 CodeBg 应取预览色板：got=%+v want=%+v", previewCodeBg, darkPreview.CodeBg)
	}
	if got := ui.Untrack(rootCtx.Theme).Font; got != "" {
		t.Fatalf("初始窗口字体应为空，got=%q", got)
	}
	evalBeforeFont := palEvalCount

	// 纯切换 UIFont（颜色/明暗/对比度均不变）：必须同步窗口与 ThemedBox 字体，且色板闭包零重算、零重建。
	fontSig.Set("Helvetica")
	tt.Frame()
	if mounts != 1 {
		t.Fatalf("纯切换字体不得触发根树重建，got=%d", mounts)
	}
	if got := ui.Untrack(rootCtx.Theme).Font; got != "Helvetica" {
		t.Fatalf("纯切换字体后窗口 ui.Theme.Font 未同步：got=%q want=%q", got, "Helvetica")
	}
	if got := res.Font().Peek(); got != "Helvetica" {
		t.Fatalf("Resolver.Font() 未同步：got=%q want=%q", got, "Helvetica")
	}
	if previewFont != "Helvetica" {
		t.Fatalf("纯切换字体后 ThemedBox 字体未同步：got=%q want=%q", previewFont, "Helvetica")
	}
	if palEvalCount != evalBeforeFont {
		t.Fatalf("纯切换字体不应触发色板闭包重算：before=%d after=%d", evalBeforeFont, palEvalCount)
	}

	// 再次切换字体并检查零信号违规。
	fontSig.Set("Menlo")
	tt.Frame()
	if got := ui.Untrack(rootCtx.Theme).Font; got != "Menlo" || previewFont != "Menlo" {
		t.Fatalf("第二次切换字体未同步：root=%q preview=%q", got, previewFont)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("Untracked=%v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("OwnedWrites=%v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("StaticEffects=%v", se)
	}
}

// TestT2ThemedBoxDelayedListRowsAndNestedScopes 验证 ThemedBox 嵌套预览与延迟生成的列表行/Show 子树
// 无需手工 CaptureScope 也能读取到同一预览的 Plume 扩展色、原生色板及局部作用域标记。
func TestT2ThemedBoxDelayedListRowsAndNestedScopes(t *testing.T) {
	darkSig := ui.NewSignal(false)
	showLazy := ui.NewSignal(false)
	listItems := ui.NewSignalFunc([]string{}, func(a, b []string) bool { return len(a) == len(b) })

	outerDark := theme.Compute(true, theme.AccentViolet, 0.5)
	innerLight := theme.Compute(false, theme.AccentAmber, 0.5)
	overrideWith := theme.Compute(true, theme.AccentRose, 0.5)

	var lazyListPal, lazyShowPal, nestedListPal, withOverridePal theme.Palette
	var lazyRowScoped, lazyRowReduced bool

	tt := ui.NewTesterWith(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{
				Dark:     darkSig.Get(),
				Accent:   theme.AccentBlue,
				Contrast: 0.5,
			}
		})
		theme.Bind(res)

		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			theme.ThemedBox(outerDark, func() {
				// 同步 With 覆写优先级应高于外层 ThemedBox。
				theme.With(overrideWith, func() {
					withOverridePal = theme.Peek()
				})

				// 延迟打开的 Show 分支（无 CaptureScope）
				ui.Show(showLazy, func() {
					lazyShowPal = theme.Peek()
					ui.Text("lazy-show").Style(s.TextColor(s.Palette.Text))
				})

				// 延迟生成的 List 行（无 CaptureScope）
				ui.List(listItems, func(v string) string { return v }, func(v string, _ ui.ListRow) {
					lazyListPal = theme.Peek()
					_, lazyRowScoped = theme.Scoped()
					lazyRowReduced = ui.Untrack(theme.Reduced())
					box := ui.Box().Style(
						s.Width(40), s.Height(18),
						s.Background(theme.Color(func(p theme.Palette) s.Color { return p.CodeBg })),
						theme.LivePressMotion(),
					)
					theme.RepaintOnTheme(box)
				}).RowHeight(20).Style(s.Width(s.Fill), s.Height(24))

				// 内层明暗相反的嵌套 ThemedBox 及其延迟行
				theme.ThemedBox(innerLight, func() {
					ui.List(listItems, func(v string) string { return "in-" + v }, func(_ string, _ ui.ListRow) {
						nestedListPal = theme.Peek()
						ui.Box().Style(s.Width(40), s.Height(18), s.Background(s.Palette.Surface))
					}).RowHeight(20).Style(s.Width(s.Fill), s.Height(24))
				}).Style(s.Width(s.Fill), s.Height(28))
			}).Style(s.Width(s.Fill), s.Height(100))
		})
	}, 260, 140, ui.TesterOptions{Now: time.Unix(1_000_000, 0)})
	defer tt.Close()

	tt.Frame()
	if withOverridePal.Accent != overrideWith.Accent {
		t.Fatalf("同步 theme.With 应优先于外层 ThemedBox：got=%+v want=%+v", withOverridePal.Accent, overrideWith.Accent)
	}

	// 下一帧才触发 Show 和 List 行构建，并切换外层主窗为深色（确保延迟行仍读到各自 ThemedBox 色板，而非外层主窗）。
	showLazy.Set(true)
	listItems.Set([]string{"r1"})
	tt.Frame()

	if !lazyRowScoped {
		t.Fatalf("ThemedBox 内延迟生成的列表行中 theme.Scoped() 应返回 true")
	}
	if lazyRowReduced {
		t.Fatalf("默认 outerDark.Reduced=false，延迟行中 theme.Reduced() 应为 false")
	}
	if lazyListPal.CodeBg != outerDark.CodeBg || lazyListPal.Sidebar != outerDark.Sidebar || lazyListPal.InkFaint != outerDark.InkFaint || lazyListPal.Accent != outerDark.Accent {
		t.Fatalf("外层深色 ThemedBox 延迟列表行色板不匹配：got=(code=%v side=%v faint=%v acc=%v) want=(code=%v side=%v faint=%v acc=%v)",
			lazyListPal.CodeBg, lazyListPal.Sidebar, lazyListPal.InkFaint, lazyListPal.Accent,
			outerDark.CodeBg, outerDark.Sidebar, outerDark.InkFaint, outerDark.Accent)
	}
	if lazyShowPal.CodeBg != outerDark.CodeBg || lazyShowPal.Accent != outerDark.Accent {
		t.Fatalf("外层深色 ThemedBox 延迟 Show 分支色板不匹配：got=%+v want=%+v", lazyShowPal.Accent, outerDark.Accent)
	}
	if nestedListPal.Shell != innerLight.Shell || nestedListPal.CodeBg != innerLight.CodeBg || nestedListPal.Accent != innerLight.Accent {
		t.Fatalf("内层浅色嵌套 ThemedBox 延迟列表行色板不匹配：got=(shell=%v code=%v acc=%v) want=(shell=%v code=%v acc=%v)",
			nestedListPal.Shell, nestedListPal.CodeBg, nestedListPal.Accent,
			innerLight.Shell, innerLight.CodeBg, innerLight.Accent)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("Untracked=%v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("OwnedWrites=%v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("StaticEffects=%v", se)
	}
}

// TestT2WindowBindingIsolationAndApplyContextSyncReuse 验证多窗口独立绑定互不串色，
// 且 ApplyContextWithFont 按窗口复用双缓冲同步器。
func TestT2WindowBindingIsolationAndApplyContextSyncReuse(t *testing.T) {
	lightPal := theme.Compute(false, theme.AccentBlue, 0.5)
	darkPal := theme.Compute(true, theme.AccentEmerald, 0.5)

	var win1Shell, win2Shell s.Color
	var win2Font string

	t1 := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{Dark: false, Accent: theme.AccentBlue, Contrast: 0.5, UIFont: "FontA"}
		})
		theme.Bind(res)
		win1Shell = theme.Peek().Shell
	}, 120, 80)
	defer t1.Close()

	fontSig := ui.NewSignal("FontB")
	t2 := ui.NewTester(func() {
		palSig := ui.NewSignal(darkPal)
		theme.Bind(palSig)
		c := ui.Current()
		ui.Effect(func() {
			p := palSig.Get()
			f := fontSig.Get()
			theme.ApplyContextWithFont(p, f)
			win2Font = ui.Untrack(c.Theme).Font
		})
		win2Shell = theme.Peek().Shell
	}, 120, 80)
	defer t2.Close()

	t1.Frame()
	t2.Frame()
	if win1Shell != lightPal.Shell || win2Shell != darkPal.Shell {
		t.Fatalf("两窗口主题绑定不应串色：win1=%v want=%v win2=%v want=%v", win1Shell, lightPal.Shell, win2Shell, darkPal.Shell)
	}
	if win2Font != "FontB" {
		t.Fatalf("ApplyContextWithFont 初始字体未生效：got=%q", win2Font)
	}
	fontSig.Set("FontC")
	t2.Frame()
	if win2Font != "FontC" {
		t.Fatalf("ApplyContextWithFont 切换字体未生效：got=%q", win2Font)
	}
}
