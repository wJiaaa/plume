package display

import (
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func assertCleanReactive(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("存在未追踪信号读取：%v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("存在静态无效 Effect/Watch：%v", se)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("存在视图/绑定内非法信号写：%v", ow)
	}
}

func TestDisplayComponentsCardBadgeDiffAndCollapse(t *testing.T) {
	if got := FormatGroupedInt(18085); got != "18,085" {
		t.Fatalf("FormatGroupedInt(18085) = %q, want 18,085", got)
	}
	if got := FormatGroupedInt(-1234567); got != "-1,234,567" {
		t.Fatalf("FormatGroupedInt(-1234567) = %q, want -1,234,567", got)
	}

	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	rowCount := ui.NewSignal(1)
	tester := ui.NewTester(func() {
		c := ui.Current()
		c.Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(12)).Children(func() {
			Card(CardSpec{Key: "demo-card", Dividers: true}, func() {
				Badge(BadgeSpec{Key: "b-ok", Text: func() string { return "已完成" }, Tone: BadgeSuccess, Dot: true})
				MarkNumber(7)
				DiffStat(1280, 42, 12, 4, true, false)
			})
			Collapse("demo-collapse", true, true, func() {
				ui.Text("折叠区内部文本").Style(s.FontSize(12), s.TextColor(p.Ink))
			})
			RevealRows("demo-reveal", rowCount, true, false, func() {
				ui.Text("渐显行内容").Style(s.FontSize(12), s.TextColor(p.Ink), s.Height(24))
				ui.Show(func() bool { return rowCount.Get() > 1 }, func() {
					ui.Text("新增渐显行").Style(s.FontSize(12), s.TextColor(p.Ink), s.Height(24))
				})
			})
		})
	}, 600, 360)
	tester.Frame()
	rowCount.Set(2)
	tester.Advance(500 * time.Millisecond)

	for _, want := range []string{"已完成", "7", "+1,280", "−42", "折叠区内部文本", "渐显行内容", "新增渐显行"} {
		if !tester.HasText(want) {
			t.Fatalf("展示原子组件缺少预期文本 %q，实际=%q", want, tester.Texts())
		}
	}
	assertCleanReactive(t, tester)
}

func TestThemedImageZeroRebuildDarkMixAndTypedNilSafety(t *testing.T) {
	lightSVG := ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><rect width="24" height="24" fill="#ef4444"/></svg>`))
	darkSVG := ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><rect width="24" height="24" fill="#3b82f6"/></svg>`))
	var nilSVG *ui.SVG

	darkSig := ui.NewSignal(false)
	palMemo := ui.NewMemo(func() theme.Palette {
		return theme.Compute(darkSig.Get(), theme.AccentBlue, 0.5)
	})
	builds := 0
	tester := ui.NewTester(func() {
		builds++
		theme.Bind(palMemo)
		ui.Row().Style(s.Padding(8), s.Gap(8)).Children(func() {
			ThemedImage(ThemedImageSpec{Key: "dual-svg", Light: lightSVG, Dark: darkSVG, Size: 24})
			ThemedImage(ThemedImageSpec{Key: "single-typed-nil", Light: lightSVG, Dark: nilSVG, Size: 24})
		})
	}, 96, 48)
	t.Cleanup(tester.Close)
	tester.Frame()

	pxLight := tester.Image().RGBAAt(20, 20)
	if pxLight.R <= pxLight.B+40 {
		t.Fatalf("浅色态应优先渲染红色浅色图，got=%+v", pxLight)
	}
	beforeBuilds := builds
	darkSig.Set(true)
	tester.Frame()
	if builds != beforeBuilds {
		t.Fatalf("切换明暗主题不应重建 ThemedImage 子树：%d -> %d", beforeBuilds, builds)
	}
	pxDark := tester.Image().RGBAAt(20, 20)
	if pxDark.B <= pxDark.R+40 {
		t.Fatalf("深色态应平滑切至蓝色深色图，got=%+v", pxDark)
	}
	assertCleanReactive(t, tester)
}

func TestDisplayReactiveBadgeAndDividerTextFunc(t *testing.T) {
	lang := ui.NewSignal("zh")
	runs := 0
	tester := ui.NewTester(func() {
		runs++
		ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(8)).Children(func() {
			Badge(BadgeSpec{
				Key: "b-dyn",
				Text: func() string {
					if lang.Get() == "en" {
						return "Passed"
					}
					return "已通过"
				},
				Tone: BadgeSuccess,
				Dot:  true,
			})
			DividerRow(DividerRowSpec{
				Key: "d-dyn",
				Text: func() string {
					if lang.Get() == "en" {
						return "Compacted"
					}
					return "已压缩"
				},
			})
		})
	}, 420, 200)
	tester.Frame()
	if !tester.HasText("已通过") || !tester.HasText("已压缩") {
		t.Fatalf("初始中文文案缺失：%q", tester.Texts())
	}
	before := runs
	lang.Set("en")
	tester.Frame()
	if runs != before {
		t.Fatalf("响应式文案切换不应重建视图：%d -> %d", before, runs)
	}
	if !tester.HasText("Passed") || !tester.HasText("Compacted") {
		t.Fatalf("切换后文案未原地更新：%q", tester.Texts())
	}
	assertCleanReactive(t, tester)
}

func TestCollapsibleBlockSmoothHeightInterruptAndInertOnClose(t *testing.T) {
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	open := ui.NewSignal(false)
	clicks := 0

	tester := ui.NewTester(func() {
		c := ui.Current()
		c.Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(s.Fill), s.Padding(16)).Children(func() {
			ui.Text("标题行").Style(s.FontSize(13), s.TextColor(p.Ink), s.Height(28))
			CollapsibleBlock("blk", open, false, func() {
				btn := ui.ButtonBase().Key("blk-btn").Style(s.Width(s.Fill), s.Height(80)).Label("内部按钮")
				btn.OnClick(func() { clicks++ })
			})
			ui.Text("下方兄弟行").Style(s.FontSize(13), s.TextColor(p.Ink), s.Height(28))
		})
	}, 400, 300)
	tester.Frame()

	sibClosed, ok := tester.Find("下方兄弟行")
	if !ok {
		t.Fatal("找不到下方兄弟行")
	}

	// 展开：首帧不瞬跳满高、60ms 处于平滑中段。
	open.Set(true)
	tester.Frame()
	sibT0, _ := tester.Find("下方兄弟行")
	if math.Abs(float64(sibT0.Y-sibClosed.Y)) > 0.5 {
		t.Fatalf("展开首帧兄弟行不应瞬跳：closed=%.1f t0=%.1f", sibClosed.Y, sibT0.Y)
	}
	tester.Advance(60 * time.Millisecond)
	sibT60, _ := tester.Find("下方兄弟行")
	if !(sibT60.Y > sibClosed.Y+20 && sibT60.Y < sibClosed.Y+75) {
		t.Fatalf("展开 60ms 兄弟行应在中间高度：closed=%.1f t60=%.1f", sibClosed.Y, sibT60.Y)
	}

	// 展开途中打断收起：平滑回落，且收起途中内部按钮不响应点击。
	open.Set(false)
	tester.Advance(40 * time.Millisecond)
	sibRev40, _ := tester.Find("下方兄弟行")
	if !(sibRev40.Y < sibT60.Y-4 && sibRev40.Y > sibClosed.Y+2) {
		t.Fatalf("中途打断收起 40ms 应平滑回落：before=%.1f rev40=%.1f closed=%.1f", sibT60.Y, sibRev40.Y, sibClosed.Y)
	}
	_ = tester.Click("内部按钮")
	tester.Frame()
	if clicks != 0 {
		t.Fatalf("收起途中内部按钮不应接收点击，clicks=%d", clicks)
	}

	tester.Advance(320 * time.Millisecond)
	sibFinal, _ := tester.Find("下方兄弟行")
	if math.Abs(float64(sibFinal.Y-sibClosed.Y)) > 0.5 {
		t.Fatalf("收起落定后兄弟行应回到初始位置：got=%.1f want=%.1f", sibFinal.Y, sibClosed.Y)
	}
	if tester.HasText("内部按钮") {
		t.Fatal("彻底收起后内部内容应卸载")
	}
	assertCleanReactive(t, tester)
}

func TestDisplaySpecsBoundaries(t *testing.T) {
	pal := theme.Compute(false, s.Hex("#339cff"), 0.5)
	expanded := ui.NewSignal(false)
	badgeText := ui.NewSignal("草稿")
	divText := ui.NewSignal("今天")

	items := []AvatarPileItem{
		{ID: "a1", Avatar: Avatar{Shape: "pebble", Color: "blue"}},
		{ID: "a2", Avatar: Avatar{Shape: "ghost", Color: "green"}},
	}

	tt := ui.NewTester(func() {
		theme.With(pal, func() {
			ui.Column().Style(s.Width(320), s.Gap(8)).Children(func() {
				// 1. AvatarPileOptions: Expanded 动态 + nil 边界
				AvatarPile(AvatarPileOptions{
					Key:      "pile-spec-dyn",
					Items:    items,
					Size:     20,
					Max:      3,
					Expanded: expanded.Get,
				})
				AvatarPile(AvatarPileOptions{
					Key:   "pile-spec-nil",
					Items: items,
					Size:  20,
				})
				// 2. BadgeSpec: Text 动态 + 空串 + nil 边界
				Badge(BadgeSpec{Key: "badge-spec-dyn", Text: badgeText.Get, Tone: BadgeInfo})
				Badge(BadgeSpec{Key: "badge-spec-nil", Tone: BadgeNeutral})
				// 3. DividerRowSpec: Text 动态 + 空串 + nil 边界
				DividerRow(DividerRowSpec{Key: "div-spec-dyn", Text: divText.Get})
				DividerRow(DividerRowSpec{Key: "div-spec-nil"})
			})
		})
	}, 360, 260)
	defer tt.Close()
	tt.Frame()

	if !tt.HasText("草稿") || !tt.HasText("今天") {
		t.Fatalf("Badge/DividerRow 初始文案未渲染: %v", tt.Texts())
	}

	expanded.Set(true)
	badgeText.Set("运行中")
	divText.Set("昨天")
	tt.Frame()
	if !tt.HasText("运行中") || !tt.HasText("昨天") {
		t.Fatalf("热更新后 Badge/DividerRow 文案未刷新: %v", tt.Texts())
	}

	// 空串与 false 边界
	expanded.Set(false)
	badgeText.Set("")
	divText.Set("")
	tt.Frame()
	if tt.HasText("运行中") || tt.HasText("昨天") {
		t.Fatalf("置空后旧文案不应残留: %v", tt.Texts())
	}
	assertCleanReactive(t, tt)
}
