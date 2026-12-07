package screenshot

import (
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/infra/locales"
	"plume/internal/infra/platform/screencap"
	domain "plume/internal/plugin/builtin/ops/screenshot"
	eng "plume/internal/ui/engines/annotate"
	"plume/internal/ui/tokens/theme"
)

func makeRichDesktopScene(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			// 浅色渐变桌面背景 + 模拟应用窗口卡片，方便肉眼核查对比度与马赛克效果
			r := uint8(230 - (x*40)/max(1, w))
			g := uint8(234 - (y*30)/max(1, h))
			b := uint8(244 - ((x+y)*20)/max(1, w+h))
			if x >= 120 && x < 760 && y >= 70 && y < 480 {
				if y < 106 {
					r, g, b = 36, 40, 52
				} else if x >= 270 && x < 450 && y >= 295 && y < 355 {
					// 高对比彩条区域，用于直观验证涂抹式马赛克实时网格模糊效果
					if ((x/6)+(y/6))%2 == 0 {
						r, g, b = 239, 68, 68
					} else {
						r, g, b = 30, 64, 175
					}
				} else if ((x/24)+(y/24))%2 == 0 {
					r, g, b = 248, 250, 252
				} else {
					r, g, b = 226, 232, 240
				}
			}
			img.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: b, A: 255})
		}
	}
	return img
}

type passThroughStubWin struct {
	stubWin
	ignoreMouse bool
}

func (w *passThroughStubWin) SetIgnoreMouseEvents(v bool) {
	w.mu.Lock()
	w.ignoreMouse = v
	w.mu.Unlock()
}

func TestScreenshotBubbleClicksAboveAndBelow(t *testing.T) {
	img := makeRichDesktopScene(960, 640)
	app := &state.App{DataDir: t.TempDir()}
	plg := New(app, nil)

	// 1. 选区靠上 -> 工具栏在选区下方，属性气泡向下展开（BubbleBelow）
	sessBelow := &captureSession{
		res:       &screencap.CaptureResult{Image: img, Bounds: img.Bounds(), Scale: 1},
		fullBmp:   ui.NewBitmap(img),
		selection: image.Rect(160, 80, 760, 320),
	}
	enterAnnotatePhase(sessBelow)
	testerBelow := ui.NewTester(func() {
		plg.buildCaptureOverlayView(sessBelow)
	}, 960, 640)
	testerBelow.Frame()
	if err := testerBelow.Click("蓝色"); err != nil {
		t.Fatalf("BubbleBelow 蓝色色块无法点击: %v", err)
	}
	testerBelow.Frame()
	if sessBelow.doc.Color != eng.PresetColors[1] {
		t.Fatalf("点击 BubbleBelow 蓝色色块后颜色未切换: got=%+v want=%+v", sessBelow.doc.Color, eng.PresetColors[1])
	}
	if err := testerBelow.Click("粗"); err != nil {
		t.Fatalf("BubbleBelow 粗档位无法点击: %v", err)
	}
	testerBelow.Frame()
	if sessBelow.doc.Weight != 1.8 {
		t.Fatalf("点击 BubbleBelow 粗档位后权重未切换: got=%v want=1.8", sessBelow.doc.Weight)
	}
	assertCleanScreenshotSignals(t, testerBelow)

	// 2. 选区靠下 -> 工具栏自动翻到选区上方，属性气泡向上展开（BubbleAbove）
	sessAbove := &captureSession{
		res:       &screencap.CaptureResult{Image: img, Bounds: img.Bounds(), Scale: 1},
		fullBmp:   ui.NewBitmap(img),
		selection: image.Rect(160, 300, 760, 610),
	}
	enterAnnotatePhase(sessAbove)
	sessAbove.doc.SetActiveTool(eng.ToolText)
	testerAbove := ui.NewTester(func() {
		plg.buildCaptureOverlayView(sessAbove)
	}, 960, 640)
	testerAbove.Frame()
	if err := testerAbove.Click("浅黄"); err != nil {
		r, ok := testerAbove.Find("浅黄")
		t.Fatalf("BubbleAbove 文字浅黄底色无法点击 (find ok=%v rect=%+v): %v", ok, r, err)
	}
	testerAbove.Frame()
	if sessAbove.doc.TextBg != eng.TextBgPresets[3] {
		t.Fatalf("点击 BubbleAbove 浅黄底色未生效: got=%+v want=%+v", sessAbove.doc.TextBg, eng.TextBgPresets[3])
	}
	assertCleanScreenshotSignals(t, testerAbove)
}

func TestScreenshotColorCopyToastPassThroughAndInsertComposer(t *testing.T) {
	img := makeRichDesktopScene(400, 300)
	img.SetNRGBA(60, 60, color.NRGBA{R: 0x12, G: 0x34, B: 0x56, A: 255})

	var copiedText string
	var attachedPaths []string
	app := &state.App{
		DataDir:   t.TempDir(),
		CurrentID: "sess-active",
		Host: state.HostBridgeState{
			WriteClipboardText:  func(s string) { copiedText = s },
			WriteClipboardImage: func([]byte) error { return nil },
		},
	}
	plg := New(app, &Host{
		ApplyComposerDraft: func(_ string, _ string, _ bool, paths []string) {
			attachedPaths = append(attachedPaths, paths...)
		},
	})
	win := &passThroughStubWin{}
	plg.captureWin.Store(&windowHandleRef{win: win})

	// 1. 选区前按 Cmd+C 取色：复制 #123456、切入居中确认卡并开启窗口鼠标穿透
	sess := &captureSession{
		res:      &screencap.CaptureResult{Image: img, Bounds: img.Bounds(), Scale: 1},
		fullBmp:  ui.NewBitmap(img),
		phase:    phasePick,
		hasHover: true,
		hoverX:   60,
		hoverY:   60,
	}
	plg.activeCapture.Store(sess)
	tester := ui.NewTester(func() {
		plg.buildCaptureOverlayView(sess)
	}, 400, 300)
	tester.Frame()
	tester.Key(ui.Cmd, ui.KeyC)
	tester.Frame()
	if copiedText != "#123456" {
		t.Fatalf("expected #123456 copied, got %q", copiedText)
	}
	if sess.phase != phaseToast || sess.toast == nil || !win.ignoreMouse {
		t.Fatalf("expected phaseToast + SetIgnoreMouseEvents(true), phase=%v toast=%+v ignoreMouse=%v", sess.phase, sess.toast, win.ignoreMouse)
	}
	assertCleanScreenshotSignals(t, tester)

	// 2. 开启自动插入输入框：完成截图应调用 ApplyComposerDraft 回填真实 PNG
	plg.updateSettings(func(s *domain.Settings) {
		s.InsertIntoComposer = true
	})
	sess2 := &captureSession{
		res:       &screencap.CaptureResult{Image: img, Bounds: img.Bounds(), Scale: 1},
		fullBmp:   ui.NewBitmap(img),
		selection: image.Rect(20, 20, 220, 160),
	}
	enterAnnotatePhase(sess2)
	plg.finishCaptureToClipboard(locales.In("zh-Hans"), sess2)
	if len(attachedPaths) != 1 {
		t.Fatalf("expected InsertIntoComposer to attach 1 PNG, got %v", attachedPaths)
	}
}

func TestScreenshotPinWindowOpensAtSelectionLogicalBounds(t *testing.T) {
	img := makeRichDesktopScene(1600, 1000)
	app := &state.App{DataDir: t.TempDir()}
	plg := New(app, nil)
	var pinWin *stubWin
	plg.SetTestHooks(&stubHotkeyBinder{}, func(opts mygo.WindowOptions) WindowHandle {
		pinWin = &stubWin{opts: opts}
		return pinWin
	})

	// Retina 2x: 逻辑桌面 (0,0)-(800,500)，像素选区 (200,100)-(600,400) -> 逻辑坐标 (100,50) 尺寸 200x150
	sess := &captureSession{
		res:       &screencap.CaptureResult{Image: img, Bounds: image.Rect(0, 0, 800, 500), Scale: 2.0},
		fullBmp:   ui.NewBitmap(img),
		selection: image.Rect(200, 100, 600, 400),
	}
	enterAnnotatePhase(sess)
	plg.pinCurrentCapture(locales.In("zh-Hans"), sess)
	if pinWin == nil {
		t.Fatal("expected pin window created")
	}
	want := mygo.Rectangle{X: 100, Y: 50, Width: 200, Height: 150}
	if !pinWin.setBnd || pinWin.bounds != want {
		t.Fatalf("pin window must open at exact selection logical bounds %+v, got setBnd=%v bounds=%+v", want, pinWin.setBnd, pinWin.bounds)
	}
	if pinWin.opts.DisableShadow {
		t.Fatal("pin window must keep system shadow enabled (DisableShadow=false)")
	}
}

func TestScreenshotShortcutRecorderAndSettingsParity(t *testing.T) {
	// 验证按键录制器组合键映射（含 macOS Physical 规避 Option 变音与 F10-F12）
	got := recordAcceleratorFromEvent(ui.KeyEvent{
		Key:      ui.KeyUnknown,
		Physical: ui.KeyA,
		Mods:     ui.Alt | ui.Shift,
	})
	if got != "Alt+Shift+A" {
		t.Fatalf("expected Alt+Shift+A, got %q", got)
	}
	if f12 := recordAcceleratorFromEvent(ui.KeyEvent{Key: ui.KeyF12}); f12 != "F12" {
		t.Fatalf("expected F12, got %q", f12)
	}
	if bare := recordAcceleratorFromEvent(ui.KeyEvent{Key: ui.KeyA}); bare != "" {
		t.Fatalf("bare letter without modifier must be ignored, got %q", bare)
	}

	// 验证双分区设置页渲染且清空快捷键后热键解绑
	app := &state.App{DataDir: t.TempDir()}
	plg := New(app, nil)
	binder := &stubHotkeyBinder{}
	plg.SetTestHooks(binder, nil)
	if err := plg.Activate(nil); err != nil {
		t.Fatal(err)
	}
	plg.applyShortcut("")
	if plg.currentSettings().ActiveShortcut() != "" || len(binder.bound) != 0 {
		t.Fatalf("clearing shortcut must unbind active hotkey: active=%q bound=%v", plg.currentSettings().ActiveShortcut(), binder.bound)
	}

	pal := theme.Compute(false, s.RGB(59, 130, 246), 0.6)
	m := locales.In("zh-Hans")
	tester := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.PaddingX(24), s.PaddingY(20), s.Background(pal.Shell)).Children(func() {
			plg.BuildSettingsBody(pal, m)
		})
	}, 720, 860)
	tester.Frame()
	assertCleanScreenshotSignals(t, tester)
}

func TestGenerateScreenshotVisualSnapshots(t *testing.T) {
	outDir := os.Getenv("PLUME_SHOT_SNAP_DIR")
	if outDir == "" {
		return
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writePNG := func(name string, img image.Image) {
		t.Helper()
		f, err := os.Create(filepath.Join(outDir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
	}

	scene := makeRichDesktopScene(960, 620)
	app := &state.App{DataDir: t.TempDir()}
	plg := New(app, nil)
	plg.SetTestHooks(&stubHotkeyBinder{}, nil)
	_ = plg.Activate(nil)
	t.Cleanup(func() { _ = plg.Deactivate(t.Context()) })

	// 1. 选区前：悬停窗口高亮 + 居中尺寸胶囊 + 17×17 十字准线三行放大镜
	sPick := &captureSession{
		res: &screencap.CaptureResult{
			Image:   scene,
			Bounds:  scene.Bounds(),
			Scale:   1,
			Windows: []screencap.WindowRect{{ID: 1, Title: "Editor", Bounds: image.Rect(120, 70, 760, 480)}},
		},
		fullBmp:  ui.NewBitmap(scene),
		phase:    phasePick,
		hasHover: true,
		hoverX:   300,
		hoverY:   240,
	}
	t1 := ui.NewTester(func() { plg.buildCaptureOverlayView(sPick) }, 960, 620)
	t1.Frame()
	writePNG("01_pick_window_loupe.png", t1.Image())

	// 2. 原地选区标注（工具条在下 + BubbleBelow）：含平滑画笔、实心箭头、矩形、真椭圆、步骤 1/2、涂抹马赛克、浅黄胶囊字
	sAnn := &captureSession{
		res:       &screencap.CaptureResult{Image: scene, Bounds: scene.Bounds(), Scale: 1},
		fullBmp:   ui.NewBitmap(scene),
		selection: image.Rect(120, 70, 760, 420),
	}
	enterAnnotatePhase(sAnn)
	sAnn.doc.AddItem(eng.Item{Kind: eng.ToolPen, Color: eng.PresetColors[0], StrokeWidth: 4, Points: []eng.Point{{X: 150, Y: 140}, {X: 190, Y: 110}, {X: 240, Y: 155}, {X: 290, Y: 125}}})
	sAnn.doc.AddItem(eng.Item{Kind: eng.ToolArrow, Color: eng.PresetColors[0], StrokeWidth: 4, Start: eng.Point{X: 200, Y: 260}, End: eng.Point{X: 360, Y: 190}})
	sAnn.doc.AddItem(eng.Item{Kind: eng.ToolRect, Color: eng.PresetColors[1], StrokeWidth: 4, Start: eng.Point{X: 390, Y: 130}, End: eng.Point{X: 540, Y: 220}})
	sAnn.doc.AddItem(eng.Item{Kind: eng.ToolEllipse, Color: eng.PresetColors[2], StrokeWidth: 4, Start: eng.Point{X: 560, Y: 130}, End: eng.Point{X: 720, Y: 230}})
	sAnn.doc.AddItem(eng.Item{Kind: eng.ToolStep, Color: eng.PresetColors[0], Start: eng.Point{X: 175, Y: 310}})
	sAnn.doc.AddItem(eng.Item{Kind: eng.ToolStep, Color: eng.PresetColors[1], Start: eng.Point{X: 230, Y: 310}})
	sAnn.doc.AddItem(eng.Item{Kind: eng.ToolMosaic, MosaicBlock: 12, MosaicBrush: 32, Points: []eng.Point{{X: 300, Y: 320}, {X: 360, Y: 330}, {X: 430, Y: 320}}})
	sAnn.doc.AddItem(eng.Item{Kind: eng.ToolText, Color: eng.PresetColors[4], TextBg: eng.TextBgPresets[3], FontSize: 20, Start: eng.Point{X: 490, Y: 280}, Text: "原地对齐标注", TextWidth: 180})
	sAnn.doc.SelectedID = 0
	sAnn.doc.SetActiveTool(eng.ToolArrow)
	t2 := ui.NewTester(func() { plg.buildCaptureOverlayView(sAnn) }, 960, 620)
	t2.Frame()
	writePNG("02_annotate_below_bubble.png", t2.Image())

	// 3. 贴底选区（工具条自动翻转到选区上方 + BubbleAbove + 文字 4 档底色与棋盘格）
	sAbove := &captureSession{
		res:       &screencap.CaptureResult{Image: scene, Bounds: scene.Bounds(), Scale: 1},
		fullBmp:   ui.NewBitmap(scene),
		selection: image.Rect(140, 280, 820, 590),
	}
	enterAnnotatePhase(sAbove)
	sAbove.doc.AddItem(eng.Item{Kind: eng.ToolRect, Color: eng.PresetColors[0], StrokeWidth: 4, Start: eng.Point{X: 200, Y: 340}, End: eng.Point{X: 460, Y: 480}})
	sAbove.doc.SetActiveTool(eng.ToolText)
	t3 := ui.NewTester(func() { plg.buildCaptureOverlayView(sAbove) }, 960, 620)
	t3.Frame()
	writePNG("03_annotate_above_text_bubble.png", t3.Image())

	// 4. 居中 144×144 毛玻璃确认卡
	sToast := &captureSession{
		res:     &screencap.CaptureResult{Image: scene, Bounds: scene.Bounds(), Scale: 1},
		fullBmp: ui.NewBitmap(scene),
		phase:   phaseToast,
		toast:   &overlayToast{text: locales.In("zh-Hans").ShotToastColorCopied()},
	}
	t4 := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.RGB(232, 236, 244))).Children(func() {
			plg.buildCaptureOverlayView(sToast)
		})
	}, 480, 320)
	t4.Frame()
	writePNG("04_center_toast.png", t4.Image())

	// 5. 钉图窗口（含悬停右上角 24px 深色圆形关闭钮与 1px 内描边）
	cropped := screencap.CropImage(scene, image.Rect(120, 70, 520, 330))
	pinBmp := ui.NewBitmap(cropped)
	t5 := ui.NewTester(func() { plg.buildPinWindowView(pinBmp, func() {}) }, 400, 260)
	t5.MoveTo(ui.Point{X: 200, Y: 130})
	t5.Frame()
	writePNG("05_pinned_window_hover.png", t5.Image())

	// 6. 双分区设置页（快捷键与入口 + 保存与动作 + 按键录制器）
	palLight := theme.Compute(false, s.RGB(59, 130, 246), 0.6)
	m := locales.In("zh-Hans")
	t6 := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.PaddingX(28), s.PaddingY(20), s.Background(palLight.Shell)).Children(func() {
			plg.BuildSettingsBody(palLight, m)
		})
	}, 720, 860)
	t6.Frame()
	writePNG("06_settings_page.png", t6.Image())

	_ = time.Second
}

type tracingWin struct {
	stubWin
	events          []string
	simulateShiftOn bool
	setBoundsCalls  int
	readyCbs        []func()
}

func (w *tracingWin) ConfigureOverlay(title string) {
	w.events = append(w.events, "configure-overlay:"+title)
}

func (w *tracingWin) ConfigurePin(title string) {
	w.events = append(w.events, "configure-pin:"+title)
}

func (w *tracingWin) SetBounds(r mygo.Rectangle) {
	w.setBoundsCalls++
	w.events = append(w.events, "set-bounds")
	w.stubWin.SetBounds(r)
}

func (w *tracingWin) Bounds() mygo.Rectangle {
	if w.simulateShiftOn && w.setBoundsCalls == 1 {
		// 模拟窗口首次 Show 被系统菜单栏挤下 33px，触发 coverDisplay 二次矫正
		shifted := w.bounds
		shifted.Y += 33
		return shifted
	}
	return w.bounds
}

func (w *tracingWin) Show() {
	w.events = append(w.events, "show")
}

func (w *tracingWin) ShowInactive() {
	w.events = append(w.events, "show-inactive")
}

func (w *tracingWin) Focus() {
	w.events = append(w.events, "focus")
}

func (w *tracingWin) Invalidate() {
	w.events = append(w.events, "invalidate")
}

func (w *tracingWin) OnReadyToShow(fn func()) func() {
	w.readyCbs = append(w.readyCbs, fn)
	return func() {}
}

func (w *tracingWin) fireReady() {
	for _, fn := range w.readyCbs {
		fn()
	}
}

func TestOverlayAndPinWindowConfigureBeforeShowAndCoverDisplayRecheck(t *testing.T) {
	scene := makeRichDesktopScene(1512, 982)
	app := &state.App{DataDir: t.TempDir()}
	plg := New(app, nil)

	var wins []*tracingWin
	plg.SetTestHooks(&stubHotkeyBinder{}, func(opts mygo.WindowOptions) WindowHandle {
		w := &tracingWin{stubWin: stubWin{opts: opts}, simulateShiftOn: len(wins) == 0}
		wins = append(wins, w)
		return w
	})
	if err := plg.Activate(nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = plg.Deactivate(context.Background()) })

	res := &screencap.CaptureResult{
		Image:     scene,
		Bounds:    image.Rect(0, 0, 1512, 982),
		Scale:     1,
		Cursor:    image.Pt(300, 200),
		HasCursor: true,
	}
	plg.openCaptureOverlayWindow(res)
	if len(wins) != 1 {
		t.Fatalf("expected 1 overlay window, got %d", len(wins))
	}
	ov := wins[0]
	if !ov.opts.Hidden || !ov.opts.DisableMove {
		t.Fatalf("overlay must create hidden & non-movable before elevation: hidden=%v disableMove=%v", ov.opts.Hidden, ov.opts.DisableMove)
	}
	// 首帧 OnReadyToShow 到达前不得提前 Show/Focus，避免透明空窗闪屏与主窗提前失焦
	wantBeforeReady := []string{"configure-overlay:Plume Screenshot", "set-bounds"}
	if !slices.Equal(ov.events, wantBeforeReady) {
		t.Fatalf("overlay must wait for OnReadyToShow before showing: got=%v want=%v", ov.events, wantBeforeReady)
	}
	sess := plg.activeCapture.Load()
	if !sess.hasHover || sess.hoverX != 300 || sess.hoverY != 200 {
		t.Fatalf("initial cursor must seed hover before first frame: hasHover=%v pos=(%v,%v)", sess.hasHover, sess.hoverX, sess.hoverY)
	}
	if sess.revealed.Load() {
		t.Fatal("sess.revealed must stay false before OnReadyToShow fires")
	}

	ov.fireReady()
	wantOvEvents := []string{"configure-overlay:Plume Screenshot", "set-bounds", "show", "focus", "set-bounds", "invalidate"}
	if !slices.Equal(ov.events, wantOvEvents) {
		t.Fatalf("unexpected overlay lifecycle order after OnReadyToShow: got=%v want=%v", ov.events, wantOvEvents)
	}
	if !sess.revealed.Load() {
		t.Fatal("sess.revealed must be true after OnReadyToShow fires")
	}
	if ov.bounds != (mygo.Rectangle{X: 0, Y: 0, Width: 1512, Height: 982}) {
		t.Fatalf("unexpected final overlay bounds: %+v", ov.bounds)
	}

	// 验证钉图窗口同样先隐身去圆角再落位，等 OnReadyToShow 后才 ShowInactive（不抢焦点）
	sess.selection = image.Rect(120, 70, 520, 330)
	enterAnnotatePhase(sess)
	plg.pinCurrentCapture(locales.In("zh-Hans"), sess)
	if len(wins) != 2 {
		t.Fatalf("expected pin window to be created, got %d windows", len(wins))
	}
	pin := wins[1]
	if !pin.opts.Hidden || pin.opts.DisableShadow {
		t.Fatalf("pin window must create hidden with system shadow: hidden=%v disableShadow=%v", pin.opts.Hidden, pin.opts.DisableShadow)
	}
	wantPinBeforeReady := []string{"configure-pin:Plume Pin", "set-bounds"}
	if !slices.Equal(pin.events, wantPinBeforeReady) {
		t.Fatalf("pin window must wait for OnReadyToShow before showing: got=%v want=%v", pin.events, wantPinBeforeReady)
	}
	pin.fireReady()
	wantPinEvents := []string{"configure-pin:Plume Pin", "set-bounds", "show-inactive"}
	if !slices.Equal(pin.events, wantPinEvents) {
		t.Fatalf("unexpected pin lifecycle order: got=%v want=%v", pin.events, wantPinEvents)
	}
	if pin.bounds != (mygo.Rectangle{X: 120, Y: 70, Width: 400, Height: 260}) {
		t.Fatalf("unexpected pin bounds: %+v", pin.bounds)
	}
}

func TestCaptureOverlayFadeInFromZeroOnHiddenFirstFrame(t *testing.T) {
	// 纯白底图，方便精确测量压暗层透明度从 0 -> 中间态 -> 0.30 的像素变化，
	// 同时验证初始光标命中窗口内部始终保持 100% 原亮度（不先全黑再亮回）。
	scene := image.NewNRGBA(image.Rect(0, 0, 400, 300))
	for y := range 300 {
		for x := range 400 {
			scene.SetNRGBA(x, y, color.NRGBA{R: 240, G: 240, B: 240, A: 255})
		}
	}
	app := &state.App{DataDir: t.TempDir()}
	plg := New(app, nil)
	sess := &captureSession{
		res: &screencap.CaptureResult{
			Image:   scene,
			Bounds:  scene.Bounds(),
			Scale:   1,
			Windows: []screencap.WindowRect{{ID: 1, Title: "Main", Bounds: image.Rect(100, 60, 340, 240)}},
		},
		fullBmp:      ui.NewBitmap(scene),
		phase:        phasePick,
		hasHover:     true,
		hoverX:       200,
		hoverY:       150,
		animateEnter: true,
	}

	tester := ui.NewTester(func() {
		plg.buildCaptureOverlayView(sess)
	}, 400, 300)

	// 1. 隐身首帧（!revealed）：底图 100% 原始亮度，窗口外像素无压暗
	tester.Frame()
	outHidden := tester.Image().RGBAAt(20, 20)
	if outHidden.R < 235 {
		t.Fatalf("hidden first frame must not paint dim overlay (avoid flash), got outside R=%d", outHidden.R)
	}

	// 2. 上屏后推进至 150ms 淡入中段（MyGo 1.0 Frame/Advance 各推进 16ms 刷新周期）：
	// 窗外半压暗，窗内保持 100% 原始亮度。
	sess.markRevealed()
	tester.Frame()
	tester.Advance(30 * time.Millisecond)
	outMid := tester.Image().RGBAAt(20, 20)
	inMid := tester.Image().RGBAAt(150, 120)
	if outMid.R >= outHidden.R-5 || outMid.R <= 170 {
		t.Fatalf("expected partial dim mid-fade (170 < R < %d), got R=%d", outHidden.R-5, outMid.R)
	}
	if inMid.R < 235 {
		t.Fatalf("hovered window interior must remain 100%% bright throughout fade-in, got R=%d", inMid.R)
	}

	// 3. 推进至 200ms 稳态：窗外落定到约 30% 压暗（240 * 0.70 ≈ 168），窗内仍保持 100% 原亮度
	tester.Advance(200 * time.Millisecond)
	tester.Frame()
	outFinal := tester.Image().RGBAAt(20, 20)
	inFinal := tester.Image().RGBAAt(150, 120)
	if outFinal.R > 176 || outFinal.R < 160 {
		t.Fatalf("expected settled ~30%% dim outside window (~168), got R=%d", outFinal.R)
	}
	if inFinal.R < 235 {
		t.Fatalf("hovered window interior must stay un-dimmed after fade settles, got R=%d", inFinal.R)
	}
	assertCleanScreenshotSignals(t, tester)
}
