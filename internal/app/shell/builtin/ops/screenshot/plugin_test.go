package screenshot

import (
	"context"
	"errors"
	"image"
	"image/color"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	"plume/internal/infra/platform/screencap"
	domain "plume/internal/plugin/builtin/ops/screenshot"
	eng "plume/internal/ui/engines/annotate"
	"plume/internal/ui/tokens/theme"
)

type stubCapturer struct {
	res *screencap.CaptureResult
}

func (s stubCapturer) CaptureScreen(context.Context) (*screencap.CaptureResult, error) {
	return s.res, nil
}
func (s stubCapturer) ListWindows(context.Context) ([]screencap.WindowRect, error) {
	return s.res.Windows, nil
}

type stubHotkeyBinder struct {
	mu      sync.Mutex
	failErr error
	bound   map[string]func()
}

func (b *stubHotkeyBinder) Register(acc string, fn func()) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.failErr != nil {
		return b.failErr
	}
	if b.bound == nil {
		b.bound = map[string]func(){}
	}
	b.bound[acc] = fn
	return nil
}

func (b *stubHotkeyBinder) Unregister(acc string) {
	b.mu.Lock()
	delete(b.bound, acc)
	b.mu.Unlock()
}

type stubWin struct {
	mu       sync.Mutex
	closed   bool
	onClosed []func()
	opts     mygo.WindowOptions
}

func (w *stubWin) Close() {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	w.closed = true
	cbs := append([]func(){}, w.onClosed...)
	w.mu.Unlock()
	for _, fn := range cbs {
		fn()
	}
}
func (w *stubWin) Focus() {}
func (w *stubWin) OnClosed(fn func()) func() {
	w.mu.Lock()
	w.onClosed = append(w.onClosed, fn)
	w.mu.Unlock()
	return func() {}
}

func TestScreenshotPluginHotkeyConflictCaptureAnnotateClipboardSaveAndPin(t *testing.T) {
	saveDir := t.TempDir()
	img := image.NewNRGBA(image.Rect(0, 0, 120, 90))
	for y := range 90 {
		for x := range 120 {
			img.SetNRGBA(x, y, color.NRGBA{R: 30, G: 90, B: 180, A: 255})
		}
	}
	restoreCap := screencap.SetCapturerForTest(stubCapturer{
		res: &screencap.CaptureResult{
			Image:   img,
			Bounds:  img.Bounds(),
			Scale:   1,
			Windows: []screencap.WindowRect{{ID: 1, Title: "Target", Bounds: image.Rect(10, 10, 100, 80)}},
		},
	})
	defer restoreCap()

	var clipBytes []byte
	var createdWins []*stubWin
	openedCh := make(chan *stubWin, 4)

	app := &state.App{
		DataDir:             t.TempDir(),
		WriteClipboardImage: func(b []byte) error { clipBytes = append([]byte(nil), b...); return nil },
		WriteClipboardText:  func(string) {},
	}
	plg := New(app)
	binder := &stubHotkeyBinder{failErr: errors.New("Alt+A already taken")}
	plg.SetTestHooks(binder, func(opts mygo.WindowOptions) WindowHandle {
		w := &stubWin{opts: opts}
		createdWins = append(createdWins, w)
		select {
		case openedCh <- w:
		default:
		}
		return w
	})

	reg := stateplugins.NewRegistry()
	if err := reg.Register(plg); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := reg.ActivateAll(nil); err != nil {
		t.Fatalf("activate: %v", err)
	}
	// 首次冲突应记录冲突状态并弹出 Toast
	if !plg.HotkeyStatus().Conflict || len(app.PendingToasts) == 0 {
		t.Fatalf("expected hotkey conflict & toast, status=%+v toasts=%d", plg.HotkeyStatus(), len(app.PendingToasts))
	}
	if app.Bus.OpenGlobalScreenshot == nil {
		t.Fatal("expected OpenGlobalScreenshot wired on Bus")
	}

	// 验证设置页渲染不 panic
	pal := theme.Compute(false, ui.RGB(59, 130, 246), 0.6)
	m := locales.In("zh-Hans")
	ui.NewTester(func(c *ui.Context) {
		plg.BuildSettingsBody(c, pal, m)
	}, 640, 480).Frame()

	// 配置自动保存目录并触发全局截屏
	plg.mu.Lock()
	plg.settings.SaveDir = saveDir
	plg.settings.AutoSave = true
	plg.mu.Unlock()

	app.Bus.OpenGlobalScreenshot()
	select {
	case w := <-openedCh:
		if !w.opts.Frameless || !w.opts.Transparent || !w.opts.Panel || !w.opts.AlwaysOnTop {
			t.Fatalf("capture window must be frameless+transparent+panel+alwaysOnTop, got %+v", w.opts)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for capture overlay window")
	}

	// 验证选区阶段与标注阶段真渲染 + 标注后写入剪贴板与自动落盘
	plg.mu.RLock()
	sess := plg.activeCapture
	plg.mu.RUnlock()
	if sess == nil {
		t.Fatal("expected active capture session")
	}
	sess.hasHover, sess.hoverX, sess.hoverY = true, 40, 40
	ui.NewTester(func(c *ui.Context) {
		plg.buildCaptureOverlayView(c, sess)
	}, 120, 90).Frame()

	sess.selection = image.Rect(10, 10, 90, 70)
	enterAnnotatePhase(sess)
	sess.doc.AddItem(eng.Item{Kind: eng.ToolArrow, Start: eng.Point{X: 5, Y: 5}, End: eng.Point{X: 60, Y: 40}})
	ui.NewTester(func(c *ui.Context) {
		plg.buildCaptureOverlayView(c, sess)
	}, 640, 480).Frame()

	// 测试钉图小窗创建与渲染
	plg.pinCurrentCapture(m, sess)
	select {
	case pinW := <-openedCh:
		if !pinW.opts.Frameless || !pinW.opts.AlwaysOnTop || !pinW.opts.Panel {
			t.Fatalf("pin window must be frameless+alwaysOnTop+panel, got %+v", pinW.opts)
		}
		ui.NewTester(func(c *ui.Context) {
			plg.buildPinWindowView(c, sess.croppedBmp, pinW.Close)
		}, 200, 150).Frame()
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for pin window")
	}

	// 测试完成写入剪贴板与自动保存落盘
	plg.finishCaptureToClipboard(m, sess)
	if len(clipBytes) == 0 {
		t.Fatal("expected annotated PNG written to clipboard")
	}
	entries, err := os.ReadDir(saveDir)
	if err != nil || len(entries) == 0 {
		t.Fatalf("expected auto-saved screenshot file in %s, err=%v entries=%d", saveDir, err, len(entries))
	}
	if err := plg.Deactivate(context.Background()); err != nil {
		t.Fatalf("deactivate failed: %v", err)
	}
	if app.Bus.OpenGlobalScreenshot != nil {
		t.Fatal("Deactivate 后必须清空 app.Bus.OpenGlobalScreenshot")
	}
	_ = domain.PluginID
}

func TestScreenshotDeactivateRaceBlocksLateOverlay(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 100, 80))
	app := &state.App{DataDir: t.TempDir()}
	plg := New(app)
	winCount := 0
	plg.SetTestHooks(&stubHotkeyBinder{}, func(opts mygo.WindowOptions) WindowHandle {
		winCount++
		return &stubWin{opts: opts}
	})
	if err := plg.Activate(nil); err != nil {
		t.Fatal(err)
	}
	plg.capturing.Store(true)
	if err := plg.Deactivate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if plg.capturing.Load() {
		t.Fatal("Deactivate 必须复位 capturing 为 false")
	}
	if app.Bus.OpenGlobalScreenshot != nil {
		t.Fatal("Deactivate 必须清空 Bus.OpenGlobalScreenshot")
	}

	// 模拟后台抓屏延迟完成后才回调 openCaptureOverlayWindow：插件已停用不得弹窗。
	plg.capturing.Store(true)
	plg.openCaptureOverlayWindow(&screencap.CaptureResult{Image: img, Bounds: img.Bounds(), Scale: 1})
	if winCount != 0 || plg.capturing.Load() {
		t.Fatalf("停用后迟到的覆盖窗回调必须拦截并复位 capturing：winCount=%d capturing=%v", winCount, plg.capturing.Load())
	}
}

func TestScreenshotPickWindowNegativeVirtualScreenAndRetina(t *testing.T) {
	// 1. Windows 左侧负坐标副屏 [-1920, 0) + 主屏 [0, 1920)
	winImg := image.NewNRGBA(image.Rect(0, 0, 3840, 1080))
	winRes := &screencap.CaptureResult{
		Image:  winImg,
		Bounds: image.Rect(-1920, 0, 1920, 1080),
		Scale:  1,
		Windows: []screencap.WindowRect{
			{ID: 1, Title: "LeftMonitorApp", Bounds: image.Rect(-1800, 100, -800, 700)},
		},
	}
	got, ok := pickWindowRectInImage(winRes, 200, 200)
	want := image.Rect(120, 100, 1120, 700)
	if !ok || got != want {
		t.Fatalf("Windows 负坐标副屏选窗错位：ok=%v got=%v want=%v", ok, got, want)
	}

	// 2. macOS Retina 2x 缩放
	retImg := image.NewNRGBA(image.Rect(0, 0, 2000, 1200))
	retRes := &screencap.CaptureResult{
		Image:  retImg,
		Bounds: image.Rect(0, 0, 1000, 600),
		Scale:  2,
		Windows: []screencap.WindowRect{
			{ID: 2, Title: "RetinaApp", Bounds: image.Rect(100, 50, 400, 300)},
		},
	}
	gotR, okR := pickWindowRectInImage(retRes, 300, 200)
	wantR := image.Rect(200, 100, 800, 600)
	if !okR || gotR != wantR {
		t.Fatalf("Retina 选窗映射错误：ok=%v got=%v want=%v", okR, gotR, wantR)
	}
}

func TestScreenshotAnnotateEditingTextShortcutsAndLoupeText(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 320, 260))
	for y := range 260 {
		for x := range 320 {
			img.SetNRGBA(x, y, color.NRGBA{R: 20, G: 40, B: 90, A: 255})
		}
	}
	var clipCount int
	app := &state.App{
		DataDir:             t.TempDir(),
		WriteClipboardImage: func([]byte) error { clipCount++; return nil },
	}
	plg := New(app)

	// 1. 验证放大镜底部黑栏真实渲染出 HEX 色码与坐标文字（亮色像素存在）
	sessPick := &captureSession{
		res:      &screencap.CaptureResult{Image: img, Bounds: img.Bounds(), Scale: 1},
		fullBmp:  ui.NewBitmap(img),
		phase:    phasePick,
		hasHover: true,
		hoverX:   20,
		hoverY:   20,
	}
	pickTester := ui.NewTester(func(c *ui.Context) {
		plg.buildCaptureOverlayView(c, sessPick)
	}, 320, 260)
	pickTester.Frame()
	shot := pickTester.Image()
	// 放大镜位于 (lx=38, ly=38)，宽 108，网格高 108，底部文字区在 x∈[68,144], y∈[146,178]。
	brightPixels := 0
	for y := 146; y < 178 && y < shot.Bounds().Max.Y; y++ {
		for x := 68; x < 144 && x < shot.Bounds().Max.X; x++ {
			c := shot.RGBAAt(x, y)
			if c.R > 160 && c.G > 160 && c.B > 160 {
				brightPixels++
			}
		}
	}
	if brightPixels < 20 {
		t.Fatalf("放大镜底部黑栏应使用 painter.Text 真实渲染色码与坐标文字，当前亮像素=%d", brightPixels)
	}

	// 2. 验证编字态 EditingTextID != 0 时不拦截 Enter / Cmd+Z
	sessAnn := &captureSession{
		res:       &screencap.CaptureResult{Image: img, Bounds: img.Bounds(), Scale: 1},
		fullBmp:   ui.NewBitmap(img),
		selection: image.Rect(10, 10, 200, 150),
	}
	enterAnnotatePhase(sessAnn)
	added := sessAnn.doc.AddItem(eng.Item{Kind: eng.ToolText, Start: eng.Point{X: 20, Y: 20}, Text: "hello"})
	sessAnn.canvas.EditingTextID = added.ID

	annTester := ui.NewTester(func(c *ui.Context) {
		plg.buildCaptureOverlayView(c, sessAnn)
	}, 640, 480)
	annTester.Frame()
	annTester.Key(ui.Cmd, ui.KeyZ)
	annTester.Frame()
	annTester.Key(0, ui.KeyEnter)
	annTester.Frame()
	if clipCount != 0 || len(sessAnn.doc.Items) != 1 {
		t.Fatalf("编字态不应拦截 Enter/Cmd+Z：clipCount=%d items=%d", clipCount, len(sessAnn.doc.Items))
	}

	// 退出编字态（取消选中文本项）后 Enter 正常完成并写剪贴板
	sessAnn.doc.SelectedID = 0
	sessAnn.canvas.EditingTextID = 0
	annTester.Frame()
	annTester.Key(0, ui.KeyEnter)
	annTester.Frame()
	if clipCount != 1 {
		t.Fatalf("退出编字态后按 Enter 应触发完成写剪贴板，实际 clipCount=%d", clipCount)
	}
}
