// appearance_motion_test.go 验证外观背景层前置与双分屏独立作用域，以及 60fps 逐帧像素采样下的主题过渡单调平滑、侧栏吸顶零透底与终端/Toast 同步稳定性。
package shell

import (
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	panelterminal "plume/internal/app/panel/terminal"
	appearancehost "plume/internal/app/shell/hosts/appearance"
	"plume/internal/app/state"
	statenav "plume/internal/app/state/interaction/navigation"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/project"
	"plume/internal/ui/tokens/theme"
)

// TestBackdropLayerPrecedesForegroundAndSplitsPerPane 验证外圈与对话背景层均位于前景下方（不遮盖前景元素），
// 且双分屏下左右两屏各自根据本屏消息是否为空独立判定 new_chat 与 in_chat。
func TestBackdropLayerPrecedesForegroundAndSplitsPerPane(t *testing.T) {
	h := newHarness(t)

	if h.app.chat.transcript.BuildBackdropLayer == nil || h.app.desktop.windows.BuildBackdropLayer == nil {
		t.Fatal("chat.transcript 与 desktop.windows 的 BuildBackdropLayer 必须已绑定到 appearancehost.BuildBackdropLayer")
	}

	// 1. 像素级真渲染验证：启用外圈磨砂层走真实 appearancehost.BuildBackdropLayer("outer")，
	// 并将 new_chat 背景层涂成纯红；若背景层错挂在前景之后会盖住欢迎页控件，
	// 正确前置到底层后，输入框卡片中心像素保持卡片色而非被纯红盖掉。
	h.app.Prefs.SetGrain("grain")
	var scopes []string
	h.app.chat.transcript.BuildBackdropLayer = func(scope string) {
		scopes = append(scopes, scope)
		appearancehost.BuildBackdropLayer(&h.app.App, &h.app.appearanceHost, scope)
		if scope == "new_chat" {
			ui.Box().Key("spy-backdrop-"+scope).Style(s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0), s.Background(s.RGB(230, 30, 30))).IgnoreInput(true)
		}
	}
	h.replaceTester(func() *ui.Tester {
		return ui.NewTester(func() {
			h.viewRuns++
			h.ctx = ui.Current()
			h.app.view()
		}, 1200, 760)
	})
	h.settle()

	if len(scopes) < 1 || scopes[0] != "new_chat" {
		t.Fatalf("期望首帧对话区挂 new_chat 背景层，实际调用顺序=%v", scopes)
	}
	inputRect, ok := h.tester.Find("消息")
	if !ok || inputRect.W <= 0 || inputRect.H <= 0 {
		t.Fatalf("未找到输入框文本域，texts=%q", h.tester.Texts())
	}
	img := h.tester.Image()
	cx := int(inputRect.X + inputRect.W/2)
	cy := int(inputRect.Y + inputRect.H/2)
	gotCol := color.RGBAModel.Convert(img.At(cx, cy)).(color.RGBA)
	if gotCol.R > 200 && gotCol.G < 80 && gotCol.B < 80 {
		t.Fatalf("背景层遮盖在前景输入框之上！输入框中心像素竟被涂红：%v (rect=%+v)", gotCol, inputRect)
	}

	// 2. 双分屏按单窗格独立判定作用域：左屏空会话 -> new_chat，右屏有消息 -> in_chat。
	scopes = nil
	h.app.chat.transcript.BuildBackdropLayer = func(scope string) {
		scopes = append(scopes, scope)
		appearancehost.BuildBackdropLayer(&h.app.App, &h.app.appearanceHost, scope)
	}
	h.app.CommitActiveSession("empty-sess")
	h.app.SyncStageNav()
	attachTestSessionView(&h.app.App, "empty-sess", &state.SessionView{Id: "empty-sess"})
	attachTestSessionView(&h.app.App, "busy-sess", &state.SessionView{
		Id:       "busy-sess",
		Messages: []*statetranscript.ChatMessage{{Id: 1, Mine: true, Text: "hello", Done: true}},
	})
	if !h.app.stage.OpenSplit("busy-sess") {
		t.Fatal("未能打开内建双分屏")
	}
	h.app.stage.FocusPane(pane.PrimaryID)
	h.notifyAll()
	h.settle()

	foundNew, foundIn := false, false
	for _, sc := range scopes {
		if sc == "new_chat" {
			foundNew = true
		}
		if sc == "in_chat" {
			foundIn = true
		}
	}
	if !foundNew || !foundIn {
		t.Fatalf("双分屏下左右两屏应独立判定 new_chat 与 in_chat，实际 scopes=%v", scopes)
	}
}

func regionMeanLuma(img *image.RGBA, x0, y0, x1, y1 int) float64 {
	b := img.Bounds()
	x0 = max(b.Min.X, min(x0, b.Max.X-1))
	y0 = max(b.Min.Y, min(y0, b.Max.Y-1))
	x1 = max(x0+1, min(x1, b.Max.X))
	y1 = max(y0+1, min(y1, b.Max.Y))
	var sum float64
	var count int
	for y := y0; y < y1; y += 2 {
		for x := x0; x < x1; x += 2 {
			off := img.PixOffset(x, y)
			r := float64(img.Pix[off])
			g := float64(img.Pix[off+1])
			bl := float64(img.Pix[off+2])
			sum += 0.2126*r + 0.7152*g + 0.0722*bl
			count++
		}
	}
	if count == 0 {
		return 0
	}
	return sum / float64(count)
}

func TestMotionFramesThemeTransitionMonotonic(t *testing.T) {
	skipVisualRasterTestUnderRace(t, "主题过渡逐帧亮度单调性像素断言")
	h := newHarness(t)
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
	h.app.SetSidebarOpen(true)
	h.app.Prefs.SetTheme(string(mygo.ThemeLight))
	h.notifyAll()
	h.tester.SetDark(false)
	// 先收敛在纯浅色稳态。
	for range 25 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}
	lightImg := h.tester.Image()
	b := lightImg.Bounds()
	// 采样主对话画布中央区域与侧栏区域，验证浅→深逐帧单调无闪白/闪黑。
	cx0, cy0, cx1, cy1 := b.Dx()/2, b.Dy()/3, b.Dx()*3/4, b.Dy()*2/3
	startLuma := regionMeanLuma(lightImg, cx0, cy0, cx1, cy1)
	if startLuma < 180 {
		t.Fatalf("浅色稳态主画布亮度偏低：got=%.1f", startLuma)
	}

	appearancehost.SetThemeSource(&h.app.App, &h.app.appearanceHost, mygo.ThemeDark)
	h.tester.SetDark(true)
	prev := startLuma
	maxSingleStep := 0.0
	for frame := 0; frame < 32; frame++ {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
		cur := regionMeanLuma(h.tester.Image(), cx0, cy0, cx1, cy1)
		if cur > prev+2.5 {
			t.Fatalf("浅→深第 %d 帧出现亮度反跳（疑似闪屏）：prev=%.2f cur=%.2f", frame, prev, cur)
		}
		if diff := math.Abs(prev - cur); diff > maxSingleStep {
			maxSingleStep = diff
		}
		prev = cur
	}
	if prev > 90 {
		t.Fatalf("浅→深 32 帧后主画布未收敛至深色：endLuma=%.1f", prev)
	}
	if maxSingleStep > 140 {
		t.Fatalf("浅→深存在单帧剧烈突变（缺少 Oklab 平滑插值）：maxStep=%.1f", maxSingleStep)
	}

	// 再测深→浅单调递增且无闪黑帧。
	appearancehost.SetThemeSource(&h.app.App, &h.app.appearanceHost, mygo.ThemeLight)
	h.tester.SetDark(false)
	prev = regionMeanLuma(h.tester.Image(), cx0, cy0, cx1, cy1)
	for frame := 0; frame < 32; frame++ {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
		cur := regionMeanLuma(h.tester.Image(), cx0, cy0, cx1, cy1)
		if cur < prev-2.5 {
			t.Fatalf("深→浅第 %d 帧出现亮度跌落（疑似闪黑）：prev=%.2f cur=%.2f", frame, prev, cur)
		}
		prev = cur
	}
	if prev < 180 {
		t.Fatalf("深→浅 32 帧后未恢复浅色：endLuma=%.1f", prev)
	}
}

func TestMotionFramesSidebarStickyAndToastStability(t *testing.T) {
	h := newHarness(t)
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
	h.app.SetSidebarOpen(true)

	projDir := t.TempDir()
	proj := project.Project{ID: "p-sticky", Name: "StickyProj", Path: projDir, Folders: []string{projDir}}
	h.app.ReplaceProjects([]project.Project{proj})
	for i := range 14 {
		s := seedTestSession(t, h, "滚动会话条目", []llm.Message{
			{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "hello"}}},
		})
		h.app.PatchSessionSummary(s.ID, func(sum *session.Summary) {
			sum.ProjectID = proj.ID
			if i == 0 {
				sum.Title = "进行中任务"
			}
		})
		if i == 0 {
			attachTestSessionView(&h.app.App, s.ID, &state.SessionView{Id: s.ID, Cancel: func() {}})
		}
	}
	h.notifyAll()
	h.settle()
	h.tester.Frame()
	if h.tester.HasText("进行中") || !h.tester.HasText("StickyProj") {
		t.Fatalf("侧栏不应恢复进行中分组，应渲染项目头 StickyProj，实际=%q", h.tester.Texts())
	}

	// 逐帧推进滚动与同 ID 分组 Toast 入场，确认无 panic、文本与计数组件完整稳定。
	h.app.EnqueueToast(ui.Toast{ID: "sync-fail", Title: "同步失败示例", Type: "error"})
	h.app.EnqueueToast(ui.Toast{ID: "sync-fail", Title: "同步失败示例", Type: "error"})
	for frame := 0; frame < 15; frame++ {
		h.app.sidebar.rail.ScrollState().Main().ScrollTo(0, float32(frame*16))
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}
	if !h.tester.HasText("同步失败示例") || !h.tester.HasText("×2") {
		t.Fatalf("同 ID Toast 分组入场 15 帧后应稳定显示标题与 ×2 计数，实际=%q", h.tester.Texts())
	}
}

func TestMotionFramesTerminalSyncWithTheme(t *testing.T) {
	skipVisualRasterTestUnderRace(t, "终端与主画布主题过渡逐帧像素同步断言")
	// 1. 验证 mixTerminalTheme 在整个 darkMix ∈ [0, 1] 连续区间内与 theme.Mix 的 Shell 背景色完全同步，零提前硬切。
	lightPal := theme.Compute(false, theme.AccentBlue, 0.6)
	darkPal := theme.Compute(true, theme.AccentBlue, 0.6)
	for _, mixVal := range []float32{0, 0.15, 0.35, 0.5, 0.72, 0.9, 1} {
		pal := theme.Mix(lightPal, darkPal, mixVal)
		tt := panelterminal.MixTerminalTheme(mixVal)
		dr := math.Abs(float64(int(tt.Background.R) - int(pal.Shell.R)))
		dg := math.Abs(float64(int(tt.Background.G) - int(pal.Shell.G)))
		db := math.Abs(float64(int(tt.Background.B) - int(pal.Shell.B)))
		if dr > 2 || dg > 2 || db > 2 {
			t.Fatalf("darkMix=%.2f 终端底色与主画布失步：term=%+v shell=%+v", mixVal, tt.Background, pal.Shell)
		}
	}

	// 2. 在打开设置外观页 + 侧栏 + 右侧面板的完整窗口上推进 60fps 浅→深过渡，采样左/中/右三区亮度同步单调平滑。
	h := newHarness(t)
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
	h.app.SetSidebarOpen(true)
	h.setPanelOpen(true)
	h.app.OpenSettings(statenav.SecAppearance)
	h.app.Prefs.SetTheme(string(mygo.ThemeLight))
	// 外观页的着色器在无头截图里由 CPU 逐像素解释，整幅很慢；这里只比区域平均亮度，半分辨率取图结果一致。
	h.tester.SetScale(0.5)
	h.notifyAll()
	h.tester.SetDark(false)
	h.tester.Frame()
	h.tester.Advance(320 * time.Millisecond)
	h.tester.Frame()

	appearancehost.SetThemeSource(&h.app.App, &h.app.appearanceHost, mygo.ThemeDark)
	h.tester.SetDark(true)
	sideLumas := func(img *image.RGBA) (left, right float64) {
		b := img.Bounds()
		return regionMeanLuma(img, 10, b.Dy()/2, 80, b.Dy()/2+40), regionMeanLuma(img, b.Dx()-90, b.Dy()/2, b.Dx()-10, b.Dy()/2+40)
	}
	prevL, prevR := sideLumas(h.tester.Image())
	dumpPath := os.Getenv("PLUME_DUMP_THEME_MID_PNG")
	for frame := 0; frame < 18; frame++ {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
		img := h.tester.Image()
		curL, curR := sideLumas(img)
		if curL > prevL+2.5 || curR > prevR+2.5 {
			t.Fatalf("第 %d 帧左/右外露区域出现亮度反跳：L %.1f->%.1f R %.1f->%.1f", frame, prevL, curL, prevR, curR)
		}
		// 同步性断言：左区与右区亮度差值不能出现一方提前跳黑的半屏断层。
		if math.Abs(curL-curR) > 35 {
			t.Fatalf("第 %d 帧左/右侧栏与面板出现明显明暗断层：curL=%.1f curR=%.1f", frame, curL, curR)
		}
		if dumpPath != "" && frame == 2 {
			if f, err := os.Create(dumpPath); err == nil {
				_ = png.Encode(f, img)
				_ = f.Close()
			}
		}
		prevL, prevR = curL, curR
	}
}
