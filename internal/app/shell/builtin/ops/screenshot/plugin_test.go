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
	s "github.com/egoist/mygo/style"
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
	bounds   mygo.Rectangle
	setBnd   bool
}

func (w *stubWin) SetBounds(r mygo.Rectangle) {
	w.mu.Lock()
	w.bounds = r
	w.setBnd = true
	w.mu.Unlock()
}

func (w *stubWin) SetPosition(x, y int) {
	w.mu.Lock()
	w.bounds.X = x
	w.bounds.Y = y
	w.setBnd = true
	w.mu.Unlock()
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

func assertCleanScreenshotSignals(t *testing.T, tr *ui.Tester) {
	t.Helper()
	if got := tr.Untracked(); len(got) > 0 {
		t.Fatalf("expected zero Untracked signal reads, got %v", got)
	}
	if got := tr.OwnedWrites(); len(got) > 0 {
		t.Fatalf("expected zero OwnedWrites, got %v", got)
	}
	if got := tr.StaticEffects(); len(got) > 0 {
		t.Fatalf("expected zero StaticEffects, got %v", got)
	}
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

	uiQ := make(chan func(), 16)
	app := &state.App{
		DataDir: t.TempDir(),
		RT: state.NewRuntime(state.RuntimeOptions{
			Dispatch: func(fn func()) {
				uiQ <- fn
			},
		}),
		Host: state.HostBridgeState{
			WriteClipboardImage: func(b []byte) error { clipBytes = append([]byte(nil), b...); return nil },
			WriteClipboardText:  func(string) {},
		},
	}
	drainUI := func() {
		for {
			select {
			case fn := <-uiQ:
				fn()
			default:
				return
			}
		}
	}
	plg := New(app, nil)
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
	drainUI()
	// 首次冲突应记录冲突状态并弹出 Toast
	if !plg.HotkeyStatus().Conflict || len(app.PendingToasts) == 0 {
		t.Fatalf("expected hotkey conflict & toast, status=%+v toasts=%d", plg.HotkeyStatus(), len(app.PendingToasts))
	}
	if !plg.Enabled() {
		t.Fatal("expected screenshot plugin enabled after Activate")
	}

	// 验证设置页渲染不 panic
	pal := theme.Compute(false, s.RGB(59, 130, 246), 0.6)
	m := locales.In("zh-Hans")
	setTester := ui.NewTester(func() {
		plg.BuildSettingsBody(pal, m)
	}, 640, 480)
	setTester.Frame()
	assertCleanScreenshotSignals(t, setTester)

	// 配置自动保存目录并触发全局截屏
	plg.updateSettings(func(s *domain.Settings) {
		s.SaveDir = saveDir
		s.AutoSave = true
	})

	plg.TriggerCapture()
	select {
	case fn := <-uiQ:
		fn()
		drainUI()
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for capture overlay UI dispatch")
	}
	select {
	case w := <-openedCh:
		if !w.opts.Frameless || !w.opts.Transparent || !w.opts.Panel || !w.opts.AlwaysOnTop {
			t.Fatalf("capture window must be frameless+transparent+panel+alwaysOnTop, got %+v", w.opts)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for capture overlay window")
	}

	// 验证选区阶段与标注阶段真渲染 + 标注后写入剪贴板与自动落盘
	sess := plg.activeCapture.Load()
	if sess == nil {
		t.Fatal("expected active capture session")
	}
	sess.hasHover, sess.hoverX, sess.hoverY = true, 40, 40
	pickTester := ui.NewTester(func() {
		plg.buildCaptureOverlayView(sess)
	}, 120, 90)
	pickTester.Frame()
	assertCleanScreenshotSignals(t, pickTester)

	sess.selection = image.Rect(10, 10, 90, 70)
	enterAnnotatePhase(sess)
	sess.doc.AddItem(eng.Item{Kind: eng.ToolArrow, Start: eng.Point{X: 5, Y: 5}, End: eng.Point{X: 60, Y: 40}})
	annTester := ui.NewTester(func() {
		plg.buildCaptureOverlayView(sess)
	}, 640, 480)
	annTester.Frame()
	assertCleanScreenshotSignals(t, annTester)

	// 测试钉图小窗创建与渲染
	plg.pinCurrentCapture(m, sess)
	select {
	case pinW := <-openedCh:
		if !pinW.opts.Frameless || !pinW.opts.AlwaysOnTop || !pinW.opts.Panel {
			t.Fatalf("pin window must be frameless+alwaysOnTop+panel, got %+v", pinW.opts)
		}
		pinTester := ui.NewTester(func() {
			plg.buildPinWindowView(sess.croppedBmp, pinW.Close)
		}, 200, 150)
		pinTester.Frame()
		assertCleanScreenshotSignals(t, pinTester)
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
	if plg.Enabled() {
		t.Fatal("Deactivate 后 Enabled 必须返回 false")
	}
	_ = domain.PluginID
}

func TestScreenshotDeactivateRaceBlocksLateOverlay(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 100, 80))
	app := &state.App{DataDir: t.TempDir()}
	plg := New(app, nil)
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
	if plg.Enabled() {
		t.Fatal("Deactivate 后 Enabled 必须为 false")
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
		DataDir: t.TempDir(),
		Host: state.HostBridgeState{
			WriteClipboardImage: func([]byte) error { clipCount++; return nil },
		},
	}
	plg := New(app, nil)

	// 1. 验证放大镜底部黑栏真实渲染出 HEX 色码与坐标文字（亮色像素存在）
	sessPick := &captureSession{
		res:      &screencap.CaptureResult{Image: img, Bounds: img.Bounds(), Scale: 1},
		fullBmp:  ui.NewBitmap(img),
		phase:    phasePick,
		hasHover: true,
		hoverX:   20,
		hoverY:   20,
	}
	pickTester := ui.NewTester(func() {
		plg.buildCaptureOverlayView(sessPick)
	}, 320, 260)
	pickTester.Frame()
	assertCleanScreenshotSignals(t, pickTester)
	shot := pickTester.Image()
	// 对齐旧版 132×132 放大镜：位于 (lx=38, ly=38)，宽 132，镜片高 132，底部三行读数区在 x∈[44,164], y∈[170,224]。
	brightPixels := 0
	for y := 170; y < 224 && y < shot.Bounds().Max.Y; y++ {
		for x := 44; x < 164 && x < shot.Bounds().Max.X; x++ {
			c := shot.RGBAAt(x, y)
			if c.R > 160 && c.G > 160 && c.B > 160 {
				brightPixels++
			}
		}
	}
	if brightPixels < 20 {
		t.Fatalf("放大镜底部黑栏应使用 painter.Text 真实渲染色码与坐标文字，当前亮像素=%d", brightPixels)
	}

	// 2. 验证编字态聚焦与失焦的快捷键分流，以及 Delete/Backspace 删除选中标注项
	sessAnn := &captureSession{
		res:       &screencap.CaptureResult{Image: img, Bounds: img.Bounds(), Scale: 1},
		fullBmp:   ui.NewBitmap(img),
		selection: image.Rect(10, 10, 200, 150),
	}
	enterAnnotatePhase(sessAnn)
	added := sessAnn.doc.AddItem(eng.Item{Kind: eng.ToolText, Start: eng.Point{X: 20, Y: 20}, Text: "hello"})
	sessAnn.doc.SelectedID = added.ID
	sessAnn.canvas.EditingTextID = added.ID

	annTester := ui.NewTester(func() {
		plg.buildCaptureOverlayView(sessAnn)
	}, 640, 480)
	annTester.Frame()
	sessAnn.canvas.FocusText()
	annTester.Frame()
	if !sessAnn.canvas.TextFocused() {
		t.Fatal("expected text input to be focused before testing focused shortcut guard")
	}

	// 2a. 文本输入框真实聚焦时，不应拦截 Cmd+Z / Delete / Backspace / Enter
	annTester.Key(ui.Cmd, ui.KeyZ)
	annTester.Frame()
	annTester.Key(0, ui.KeyDelete)
	annTester.Frame()
	annTester.Key(0, ui.KeyEnter)
	annTester.Frame()
	if clipCount != 0 || len(sessAnn.doc.Items) != 1 {
		t.Fatalf("文本输入框聚焦时不应拦截 Enter/Cmd+Z/Delete：clipCount=%d items=%d", clipCount, len(sessAnn.doc.Items))
	}

	// 2b. 点击画布外空白区使文本输入框失焦（EditingTextID 仍 != 0，但 !TextFocused()）时，
	// Delete/Backspace 应能删除选中标注项，Cmd+Z 应能撤销，Enter 应能正常完成写剪贴板。
	annTester.ClickAt(ui.Point{X: 4, Y: 4})
	annTester.Frame()
	if sessAnn.canvas.TextFocused() {
		t.Fatal("expected clicking outside text input to blur TextEl")
	}
	if sessAnn.canvas.EditingTextID == 0 {
		t.Fatal("expected EditingTextID to stay non-zero while text item remains selected")
	}
	annTester.Key(0, ui.KeyBackspace)
	annTester.Frame()
	if len(sessAnn.doc.Items) != 0 {
		t.Fatalf("失焦态按 Backspace 应删除选中标注项，当前 items=%d", len(sessAnn.doc.Items))
	}
	annTester.Key(ui.Cmd, ui.KeyZ)
	annTester.Frame()
	if len(sessAnn.doc.Items) != 1 {
		t.Fatalf("失焦态按 Cmd+Z 应恢复被删除标注项，当前 items=%d", len(sessAnn.doc.Items))
	}
	// 再测 Delete 键删除选中的非文本项
	rectItem := sessAnn.doc.AddItem(eng.Item{Kind: eng.ToolRect, Start: eng.Point{X: 10, Y: 10}, End: eng.Point{X: 60, Y: 50}})
	sessAnn.doc.SelectedID = rectItem.ID
	sessAnn.bump()
	annTester.Frame()
	annTester.Key(0, ui.KeyDelete)
	annTester.Frame()
	if len(sessAnn.doc.Items) != 1 {
		t.Fatalf("按 Delete 应删除选中矩形标注项，当前 items=%d", len(sessAnn.doc.Items))
	}

	annTester.Key(0, ui.KeyEnter)
	annTester.Frame()
	if clipCount != 1 {
		t.Fatalf("失焦态按 Enter 应触发完成写剪贴板，实际 clipCount=%d", clipCount)
	}
	assertCleanScreenshotSignals(t, annTester)
}

func TestScreenshotOverlayOriginZeroAvoidsMyGoAutoCenterAndUsesLogicalBounds(t *testing.T) {
	// R2-L3-02: Retina 2x 下 Image 为 2880x1800，逻辑 Bounds 为 (0,0)-(1440,900)。
	// 覆盖窗必须按逻辑 DIP 尺寸建窗，规避 MyGo X==0 && Y==0 自动 Center:true，并在建窗后精确落位 (0,0)。
	img := image.NewNRGBA(image.Rect(0, 0, 2880, 1800))
	app := &state.App{DataDir: t.TempDir()}
	plg := New(app, nil)
	var created *stubWin
	plg.SetTestHooks(&stubHotkeyBinder{}, func(opts mygo.WindowOptions) WindowHandle {
		created = &stubWin{opts: opts}
		return created
	})
	if err := plg.Activate(nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = plg.Deactivate(context.Background()) })

	plg.openCaptureOverlayWindow(&screencap.CaptureResult{
		Image:  img,
		Bounds: image.Rect(0, 0, 1440, 900),
		Scale:  2.0,
	})
	if created == nil {
		t.Fatal("expected capture overlay window to be created")
	}
	if created.opts.Width != 1440 || created.opts.Height != 900 {
		t.Fatalf("overlay window must use logical DIP size 1440x900, got %dx%d", created.opts.Width, created.opts.Height)
	}
	if created.opts.X == 0 && created.opts.Y == 0 {
		t.Fatalf("Bounds.Min==(0,0) must not pass X==0&&Y==0 to MyGo WindowOptions (triggers Center:true)")
	}
	wantBounds := mygo.Rectangle{X: 0, Y: 0, Width: 1440, Height: 900}
	if !created.setBnd || created.bounds != wantBounds {
		t.Fatalf("overlay window must be positioned back to %+v after creation, got setBnd=%v bounds=%+v", wantBounds, created.setBnd, created.bounds)
	}
}

func TestScreenshotPluginSuspendedDuringOnboarding(t *testing.T) {
	app := &state.App{DataDir: t.TempDir()}
	app.Overlays.OnboardingOpen = true

	binder := &stubHotkeyBinder{}
	plg := New(app, nil)
	var opened bool
	plg.SetTestHooks(binder, func(opts mygo.WindowOptions) WindowHandle {
		opened = true
		return &stubWin{opts: opts}
	})
	if err := plg.Activate(nil); err != nil {
		t.Fatalf("activate: %v", err)
	}
	t.Cleanup(func() { _ = plg.Deactivate(context.Background()) })

	// 欢迎页打开期间不应抢占绑定系统全局热键，也不响应 TriggerCapture。
	binder.mu.Lock()
	boundCount := len(binder.bound)
	binder.mu.Unlock()
	if boundCount != 0 {
		t.Fatalf("expected no hotkey bound while onboarding is open, got %d", boundCount)
	}
	plg.TriggerCapture()
	if opened || len(app.PendingToasts) != 0 {
		t.Fatalf("expected TriggerCapture to be ignored during onboarding, opened=%v toasts=%d", opened, len(app.PendingToasts))
	}

	// 欢迎页结束并恢复截屏插件后，自动重新绑定默认全局热键。
	app.Overlays.OnboardingOpen = false
	plg.SetSuspended(false)
	binder.mu.Lock()
	_, hasBound := binder.bound[domain.DefaultShortcut]
	binder.mu.Unlock()
	if !hasBound {
		t.Fatalf("expected hotkey %q bound after SetSuspended(false)", domain.DefaultShortcut)
	}

	// 再次挂起（如设置页重开欢迎引导）应立即反注册全局热键。
	plg.SetSuspended(true)
	binder.mu.Lock()
	boundCount = len(binder.bound)
	binder.mu.Unlock()
	if boundCount != 0 {
		t.Fatalf("expected hotkey unbound after SetSuspended(true), got %d", boundCount)
	}
}
