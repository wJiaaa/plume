package table

import (
	"fmt"
	"image"
	"image/color"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func float32Ptr(v float32) *float32 { return &v }

func nonUniformPixels(img *image.RGBA) bool {
	b := img.Bounds()
	if b.Empty() {
		return false
	}
	first := img.RGBAAt(b.Min.X, b.Min.Y)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if img.RGBAAt(x, y) != first {
				return true
			}
		}
	}
	return false
}

func hasGreenishPixel(img *image.RGBA) bool {
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			px := img.RGBAAt(x, y)
			if int(px.G) > int(px.R)+40 && int(px.G) > int(px.B)+15 {
				return true
			}
		}
	}
	return false
}

func hasAccentBluePixel(img *image.RGBA) bool {
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			px := img.RGBAAt(x, y)
			if int(px.B) > int(px.R)+60 && px.B > 180 {
				return true
			}
		}
	}
	return false
}

func makeDemoIconBitmap() *ui.Bitmap {
	src := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := 2; y < 14; y++ {
		for x := 2; x < 14; x++ {
			src.SetNRGBA(x, y, color.NRGBA{R: 51, G: 156, B: 255, A: 255})
		}
	}
	return ui.NewBitmap(src)
}

func TestEnvironmentRowVariantsAndHoverAction(t *testing.T) {
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	mainClicks := 0
	actionClicks := 0
	progress := float32Ptr(0.65)
	urgentProgress := float32Ptr(0.25)

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Float))
		ui.Column().Style(s.Width(s.Fill), s.Padding(8), s.Gap(4)).Children(func() {
			EnvironmentRow(p, EnvironmentRowSpec{
				Key:         "row-running",
				Icon:        icons.Terminal,
				Title:       "dev-server",
				Fact:        ":3000",
				Running:     true,
				RingColor:   p.Float,
				ActionLabel: "停止",
				OnClick:     func() { mainClicks++ },
				OnAction:    func() { actionClicks++ },
			})
			EnvironmentRow(p, EnvironmentRowSpec{
				Key:      "row-stacked",
				Icon:     icons.Clock,
				Title:    "定时同步仓库",
				Detail:   "每天 09:30 自动拉取",
				Fact:     "12m",
				Progress: progress,
			})
			EnvironmentRow(p, EnvironmentRowSpec{
				Key:      "row-urgent",
				Icon:     icons.Bell,
				Title:    "超时倒计时检查",
				Fact:     "00:45",
				Progress: urgentProgress,
				Urgent:   true,
			})
		})
	}, 320, 220)

	tester.Frame()
	for _, want := range []string{"dev-server", ":3000", "定时同步仓库", "每天 09:30 自动拉取", "12m", "超时倒计时检查", "00:45"} {
		if !tester.HasText(want) {
			t.Fatalf("常态渲染缺少预期文本 %q，实际=%q", want, tester.Texts())
		}
	}
	if tester.HasText("停止") {
		t.Fatalf("未悬停时不应露出悬停动作按钮「停止」")
	}

	img := tester.Image()
	if !hasGreenishPixel(img) {
		t.Fatalf("Running=true 行未渲染出绿色状态点像素")
	}
	if !hasAccentBluePixel(img) {
		t.Fatalf("Urgent=true 行未渲染出强调色像素")
	}

	// 纯悬停进入应浮现「停止」并隐藏原 fact，移出后立即恢复原 fact 且卸载动作按钮。
	rect, ok := tester.Find("dev-server")
	if !ok {
		t.Fatalf("未找到 dev-server 文本边界")
	}
	tester.MoveTo(ui.Point{X: rect.X + 4, Y: rect.Y + 4})
	tester.Frame()
	if !tester.HasText("停止") {
		t.Fatalf("悬停行后应浮现「停止」动作按钮，实际=%q", tester.Texts())
	}
	if tester.HasText(":3000") {
		t.Fatalf("悬停浮现动作按钮时应隐藏原 fact「:3000」")
	}
	tester.MoveTo(ui.Point{X: 300, Y: 200})
	tester.Frame()
	if tester.HasText("停止") || !tester.HasText(":3000") {
		t.Fatalf("移出悬停后应隐藏「停止」并恢复「:3000」，实际=%q", tester.Texts())
	}

	// 点击常规主行触发 OnClick。
	if err := tester.Click("dev-server"); err != nil {
		t.Fatalf("点击主行失败：%v", err)
	}
	if mainClicks != 1 {
		t.Fatalf("点击主行应触发 OnClick=1，实际 %d", mainClicks)
	}

	// 悬停到该行并点击浮现的「停止」按钮，应触发 OnAction 且不增加 mainClicks。
	tester.MoveTo(ui.Point{X: rect.X + 4, Y: rect.Y + 4})
	tester.Frame()
	if err := tester.Click("停止"); err != nil {
		t.Fatalf("点击悬停动作按钮失败：%v", err)
	}
	if actionClicks != 1 {
		t.Fatalf("点击动作按钮应触发 OnAction=1，实际 %d", actionClicks)
	}
	if mainClicks != 1 {
		t.Fatalf("点击动作按钮不应误触发主行 OnClick，当前 mainClicks=%d", mainClicks)
	}

	// 点击空白处失焦并移出悬停后，动作按钮应卸载并恢复原 fact。
	tester.ClickAt(ui.Point{X: 300, Y: 200})
	tester.Frame()
	if tester.HasText("停止") || !tester.HasText(":3000") {
		t.Fatalf("失焦且移出后应隐藏「停止」并恢复「:3000」，实际=%q", tester.Texts())
	}
	assertCleanReactive(t, tester)
}

func TestEnvironmentSplitRowModesStatesAndThemes(t *testing.T) {
	bmp := makeDemoIconBitmap()
	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		t.Run(mode, func(t *testing.T) {
			p := theme.Compute(dark, s.Hex("#339cff"), 0.5)
			splitMainClicks := 0
			splitMenuClicks := 0
			selectClicks := 0
			workingClicks := 0
			disabledClicks := 0
			hoverCount := 0
			openSig := ui.NewSignal(false)
			var splitAnchor ui.Element

			tester := ui.NewTester(func() {
				ui.Current().Root().Style(s.Background(p.Float))
				ui.Column().Style(s.Width(s.Fill), s.Padding(8), s.Gap(4)).Children(func() {
					EnvironmentSplitRow(p, EnvironmentSplitRowSpec{
						Key:         "split-open",
						IconBitmap:  bmp,
						Title:       "在 Zed 中打开",
						MenuLabel:   "选择打开方式",
						Anchor:      &splitAnchor,
						OpenFunc:    openSig.Get,
						OnClick:     func() { splitMainClicks++ },
						OnMenuClick: func() { splitMenuClicks++; openSig.Set(!openSig.Peek()) },
						OnHover:     func() { hoverCount++ },
					})
					EnvironmentSplitRow(p, EnvironmentSplitRowSpec{
						Key:         "select-branch",
						Icon:        icons.GitBranch,
						Title:       "feat/env-card",
						AriaLabel:   "当前分支：feat/env-card",
						Open:        true,
						OnMenuClick: func() { selectClicks++ },
					})
					EnvironmentSplitRow(p, EnvironmentSplitRowSpec{
						Key:      "split-working",
						Icon:     icons.CloudUpload,
						Title:    "正在推送…",
						Working:  true,
						HideMenu: true,
						OnClick:  func() { workingClicks++ },
					})
					EnvironmentSplitRow(p, EnvironmentSplitRowSpec{
						Key:      "split-disabled",
						Icon:     icons.GitCommit,
						Title:    "提交",
						Disabled: true,
						OnClick:  func() { disabledClicks++ },
					})
				})
			}, 300, 220)
			tester.SetDark(dark)
			tester.Frame()

			if !splitAnchor.Valid() {
				t.Fatalf("%s 主题下 Anchor 未捕获有效 ui.Element", mode)
			}
			if !nonUniformPixels(tester.Image()) {
				t.Fatalf("%s 主题下渲染结果为空白纯色", mode)
			}
			for _, want := range []string{"在 Zed 中打开", "feat/env-card", "正在推送…", "提交"} {
				if !tester.HasText(want) {
					t.Fatalf("%s 主题缺少文本 %q", mode, want)
				}
			}

			// 悬停进入分体行应仅触发一次 OnHover。
			if r, ok := tester.Find("在 Zed 中打开"); ok {
				tester.MoveTo(ui.Point{X: r.X + 4, Y: r.Y + 4})
				tester.Frame()
				tester.MoveTo(ui.Point{X: r.X + 12, Y: r.Y + 4})
				tester.Frame()
			}
			if hoverCount != 1 {
				t.Fatalf("%s 主题悬停进入边沿应触发 OnHover=1，实际 %d", mode, hoverCount)
			}

			// 点击分体行左半主按钮与右半菜单按钮。
			if err := tester.Click("在 Zed 中打开"); err != nil {
				t.Fatalf("点击分体主按钮失败：%v", err)
			}
			if splitMainClicks != 1 || splitMenuClicks != 0 {
				t.Fatalf("分体主按钮点击计数异常: main=%d menu=%d", splitMainClicks, splitMenuClicks)
			}
			if err := tester.Click("选择打开方式"); err != nil {
				t.Fatalf("点击分体菜单按钮失败：%v", err)
			}
			if splitMenuClicks != 1 || !openSig.Peek() {
				t.Fatalf("分体菜单按钮应触发 OnMenuClick=1 且切换 OpenFunc，实际 menu=%d open=%v", splitMenuClicks, openSig.Peek())
			}

			// 点击整行下拉按钮。
			if err := tester.Click("feat/env-card"); err != nil {
				t.Fatalf("点击整行下拉按钮失败：%v", err)
			}
			if selectClicks != 1 {
				t.Fatalf("整行下拉应触发 OnMenuClick=1，实际 %d", selectClicks)
			}

			// Working 与 Disabled 态锁定主按钮点击。
			if r, ok := tester.Find("正在推送…"); ok {
				tester.ClickAt(ui.Point{X: r.X + 4, Y: r.Y + 4})
			}
			if r, ok := tester.Find("提交"); ok {
				tester.ClickAt(ui.Point{X: r.X + 4, Y: r.Y + 4})
			}
			if workingClicks != 0 || disabledClicks != 0 {
				t.Fatalf("Working/Disabled 行不应触发 OnClick: working=%d disabled=%d", workingClicks, disabledClicks)
			}
			assertCleanReactive(t, tester)
		})
	}
}

func buildBenchEnvironmentRowsView(p theme.Palette) func() {
	noop := func() {}
	progA := float32Ptr(0.72)
	progB := float32Ptr(0.18)

	rows := make([]EnvironmentRowSpec, 7)
	for i := range rows {
		spec := EnvironmentRowSpec{
			Key:     fmt.Sprintf("item-%d", i),
			Icon:    icons.Terminal,
			Title:   fmt.Sprintf("后台任务 #%d", i+1),
			Fact:    fmt.Sprintf(":300%d", i),
			Running: i < 2,
			OnClick: noop,
		}
		switch i {
		case 0:
			spec.ActionLabel = "停止"
			spec.OnAction = noop
		case 1:
			spec.Detail = "npm run dev -- --port 3001"
			spec.Progress = progA
		case 2:
			spec.Progress = progB
			spec.Urgent = true
		}
		rows[i] = spec
	}

	return func() {
		ui.Current().Root().Style(s.Background(p.Float))
		ui.Column().Style(s.Width(s.Fill), s.Padding(6), s.Gap(2)).Children(func() {
			EnvironmentSplitRow(p, EnvironmentSplitRowSpec{
				Key:         "open-in",
				Icon:        icons.SquareArrowOutUpRight,
				Title:       "在 Zed 中打开",
				MenuLabel:   "切换打开方式",
				OnClick:     noop,
				OnMenuClick: noop,
			})
			EnvironmentSplitRow(p, EnvironmentSplitRowSpec{
				Key:         "branch",
				Icon:        icons.GitBranch,
				Title:       "feat/env-card-primitives",
				OnMenuClick: noop,
			})
			EnvironmentSplitRow(p, EnvironmentSplitRowSpec{
				Key:         "git-actions",
				Icon:        icons.CloudUpload,
				Title:       "提交并推送",
				MenuLabel:   "更多 Git 操作",
				OnClick:     noop,
				OnMenuClick: noop,
			})
			for i := range rows {
				EnvironmentRow(p, rows[i])
			}
		})
	}
}

func BenchmarkEnvironmentRowsFrame(b *testing.B) {
	p := theme.Compute(true, s.Hex("#339cff"), 0.5)
	tester := ui.NewTester(buildBenchEnvironmentRowsView(p), 280, 420)
	tester.Frame()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tester.Frame()
	}
}

func BenchmarkEnvironmentRowsHoverSwitch(b *testing.B) {
	p := theme.Compute(true, s.Hex("#339cff"), 0.5)
	tester := ui.NewTester(buildBenchEnvironmentRowsView(p), 280, 420)
	tester.Frame()

	// 在无动作行之间交替悬停，实测 1.0 零绑定 s.Hover/s.GroupHover 的交互帧开销。
	targets := make([]ui.Point, 0, 4)
	for _, label := range []string{"后台任务 #3", "后台任务 #4", "后台任务 #5", "后台任务 #6"} {
		if r, ok := tester.Find(label); ok {
			targets = append(targets, ui.Point{X: r.X + 8, Y: r.Y + r.H/2})
		}
	}
	if len(targets) < 2 {
		b.Fatalf("未定位到足够的行目标：%d", len(targets))
	}

	before := tester.Stats()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tester.MoveTo(targets[i%len(targets)])
	}
	after := tester.Stats()
	if b.N > 0 {
		b.ReportMetric(float64(after.Bindings-before.Bindings)/float64(b.N), "bindings/op")
		b.ReportMetric(float64(after.Restyled-before.Restyled)/float64(b.N), "restyled/op")
		b.ReportMetric(float64(after.Painted-before.Painted)/float64(b.N), "painted/op")
	}
}
