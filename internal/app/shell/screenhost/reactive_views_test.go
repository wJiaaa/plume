// reactive_views_test.go 验证截屏窗零 win.Invalidate()、选区/标注/贴图窗响应式主题与零信号异常。
package screenhost

import (
	"context"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo"
	st "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/infra/platform/screencap"
	"plume/internal/plugin/runtime/capext"
	"plume/internal/ui/tokens/theme"
)

type fakeInvalidateWin struct {
	fakeWin
	shown       atomic.Int32
	shownCh     chan struct{}
	invalidated atomic.Int32
}

func (w *fakeInvalidateWin) Show() {
	w.shown.Add(1)
	if w.shownCh != nil {
		select {
		case w.shownCh <- struct{}{}:
		default:
		}
	}
}
func (w *fakeInvalidateWin) Invalidate() { w.invalidated.Add(1) }

func assertCleanScreenhostSignals(t *testing.T, tester *ui.Tester) {
	t.Helper()
	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected Untracked reads: %v", u)
	}
	if w := tester.OwnedWrites(); len(w) > 0 {
		t.Fatalf("unexpected OwnedWrites: %v", w)
	}
	if se := tester.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected StaticEffects: %v", se)
	}
}

func TestNoWindowInvalidateAndReactiveViews(t *testing.T) {
	// 1. 源码守卫：确认 screenhost 非测试生产文件已彻底清除 win.Invalidate() 0.10 残留。
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		raw, rErr := os.ReadFile(filepath.Clean(name))
		if rErr != nil {
			t.Fatal(rErr)
		}
		if strings.Contains(string(raw), ".Invalidate()") {
			t.Fatalf("production file %s still contains 0.10 .Invalidate() call", name)
		}
	}

	// 2. 截屏覆盖窗显窗回调不得调用 win.Invalidate()，仅通过响应式信号揭示。
	img := image.NewNRGBA(image.Rect(0, 0, 320, 240))
	for y := 0; y < 240; y++ {
		for x := 0; x < 320; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 40, G: 80, B: 140, A: 255})
		}
	}
	winCreatedCh := make(chan *fakeInvalidateWin, 1)
	svc := New(Config{
		PermissionAllowedFn: func() bool { return true },
		ReduceMotion:        func() bool { return true },
		CaptureScreenFn: func(context.Context) (*screencap.CaptureResult, error) {
			return &screencap.CaptureResult{
				Image:  img,
				Bounds: image.Rect(0, 0, 320, 240),
				Scale:  1,
			}, nil
		},
		WindowFactory: func(_ mygo.WindowOptions) WindowHandle {
			w := &fakeInvalidateWin{shownCh: make(chan struct{}, 1)}
			winCreatedCh <- w
			return w
		},
	})

	doneCh := make(chan capext.CaptureInteractiveResult, 1)
	go func() {
		res, _ := svc.CaptureInteractive(context.Background(), "com.test.shot", capext.CaptureInteractiveRequest{})
		doneCh <- res
	}()
	createdWin := <-winCreatedCh
	<-createdWin.shownCh
	if createdWin.invalidated.Load() != 0 {
		t.Fatalf("openCaptureOverlayWindow must not call win.Invalidate(), got %d", createdWin.invalidated.Load())
	}
	svc.closeCaptureWindow(captureOutcome{action: "cancel"})
	res := <-doneCh
	if res.Action != "cancel" {
		t.Fatalf("expected cancel outcome, got %+v", res)
	}

	// 3. 选区与标注阶段视图：绑定响应式 theme.Resolver，切换明暗与语言零信号异常。
	sess := &captureSession{
		ownerPlugin:   "com.test.shot",
		res:           &screencap.CaptureResult{Image: img, Bounds: image.Rect(0, 0, 320, 240), Scale: 1},
		fullBmp:       ui.NewBitmap(img),
		phase:         phasePick,
		showLoupe:     true,
		allowAnnotate: true,
		allowPin:      true,
		allowSave:     true,
		animateEnter:  true,
		doneCh:        make(chan captureOutcome, 1),
	}
	sess.initSignals()
	sess.revealed.Store(true)
	sess.revealedSig.Set(true)

	darkSig := ui.NewSignal(false)
	accentSig := ui.NewSignal(st.RGB(59, 130, 246))
	capTester := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{Dark: darkSig.Get(), Accent: accentSig.Get(), Contrast: 0.6, Reduced: true}
		})
		theme.Bind(res)
		svc.buildCaptureOverlayView(sess)
	}, 320, 240)
	capTester.SetLocale("zh-Hans")
	capTester.Frame()

	capTester.MoveTo(ui.Point{X: 80, Y: 70})
	capTester.Frame()
	darkSig.Set(true)
	accentSig.Set(st.RGB(239, 68, 68))
	capTester.SetLocale("en")
	capTester.Frame()

	// 切入标注阶段并再次切换主题与语言。
	sess.selection = image.Rect(20, 20, 200, 160)
	enterAnnotatePhase(sess)
	capTester.Frame()
	darkSig.Set(false)
	capTester.SetLocale("zh-Hans")
	capTester.Frame()
	assertCleanScreenhostSignals(t, capTester)

	// 4. 贴图窗口视图：悬停显示关闭钮并响应语言切换，零信号异常。
	pinTester := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{Dark: darkSig.Get(), Accent: st.RGB(59, 130, 246), Contrast: 0.6, Reduced: true}
		})
		theme.Bind(res)
		buildPinWindowView(ui.NewBitmap(img), func() {})
	}, 200, 160)
	pinTester.SetLocale("zh-Hans")
	pinTester.Frame()
	pinTester.MoveTo(ui.Point{X: 50, Y: 50})
	pinTester.Frame()
	if _, ok := pinTester.Find(locales.In("zh-Hans").ShotPinnedClose()); !ok {
		t.Fatal("expected Chinese pin close button label on hover")
	}
	pinTester.SetLocale("en")
	pinTester.Frame()
	if _, ok := pinTester.Find(locales.In("en").ShotPinnedClose()); !ok {
		t.Fatal("expected English pin close button label after reactive locale switch")
	}
	assertCleanScreenhostSignals(t, pinTester)
}

func TestPickPointerStateMachinePreventsClickFlashAndSupportsDrag(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 320, 240))
	for y := 0; y < 240; y++ {
		for x := 0; x < 320; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 250, G: 250, B: 250, A: 255})
		}
	}
	winBounds := image.Rect(40, 30, 260, 200)
	newSess := func() *captureSession {
		s := &captureSession{
			ownerPlugin: "com.test.shot",
			res: &screencap.CaptureResult{
				Image:   img,
				Bounds:  image.Rect(0, 0, 320, 240),
				Scale:   1,
				Windows: []screencap.WindowRect{{ID: 1, Title: "Target", Bounds: winBounds}},
			},
			fullBmp:       ui.NewBitmap(img),
			phase:         phasePick,
			showLoupe:     true,
			allowAnnotate: true,
			allowPin:      true,
			allowSave:     true,
			animateEnter:  true,
			doneCh:        make(chan captureOutcome, 1),
		}
		s.initSignals()
		s.revealed.Store(true)
		s.revealedSig.Set(true)
		return s
	}

	svc := New(Config{ReduceMotion: func() bool { return true }})
	darkSig := ui.NewSignal(false)

	// 1. 单击选窗：按下左键与 <10px 微抖动期间必须维持 pickPressPending（悬停挖空不消失、不落全屏压暗），松手直接切标注态。
	sess := newSess()
	tt := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{Dark: darkSig.Get(), Accent: st.RGB(59, 130, 246), Contrast: 0.6, Reduced: true}
		})
		theme.Bind(res)
		svc.buildCaptureOverlayView(sess)
	}, 320, 240)
	defer tt.Close()
	tt.Frame()

	tt.MoveTo(ui.Point{X: 120, Y: 100})
	tt.Frame()
	tt.Press(ui.Point{X: 120, Y: 100}, 0)
	if sess.pickState != pickPressPending || !sess.selection.Empty() {
		t.Fatalf("按下瞬间应停留 pickPressPending 且选区为空，got state=%v sel=%v", sess.pickState, sess.selection)
	}
	// 微抖 5px（< minSelectionPx=10）：仍不得进入拉框态。
	tt.MoveTo(ui.Point{X: 124, Y: 103})
	tt.Frame()
	if sess.pickState != pickPressPending || !sess.selection.Empty() {
		t.Fatalf("未达 10px 阈值前不得切入拉框态，got state=%v sel=%v", sess.pickState, sess.selection)
	}
	tt.Release(ui.Point{X: 124, Y: 103})
	if sess.phase != phaseAnnotate || sess.selection != winBounds || sess.pickState != pickIdle {
		t.Fatalf("单击松手应无闪切入标注态并命中悬停窗：phase=%v sel=%v state=%v", sess.phase, sess.selection, sess.pickState)
	}
	assertCleanScreenhostSignals(t, tt)

	// 2. 拉框选区：位移 >= 10px 切入 pickBoxDragging，中途 CancelPress 回退到 pickIdle，完整拉框松手以自定义矩形进入标注态。
	sess2 := newSess()
	tt2 := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{Dark: darkSig.Get(), Accent: st.RGB(59, 130, 246), Contrast: 0.6, Reduced: true}
		})
		theme.Bind(res)
		svc.buildCaptureOverlayView(sess2)
	}, 320, 240)
	defer tt2.Close()
	tt2.Frame()

	tt2.Press(ui.Point{X: 60, Y: 50}, 0)
	tt2.MoveTo(ui.Point{X: 180, Y: 140})
	tt2.Frame()
	if sess2.pickState != pickBoxDragging || sess2.selection != image.Rect(60, 50, 180, 140) {
		t.Fatalf("拖动超过阈值应进入 pickBoxDragging 并更新选区，got state=%v sel=%v", sess2.pickState, sess2.selection)
	}
	tt2.CancelPress()
	tt2.Frame()
	if sess2.pickState != pickIdle || !sess2.selection.Empty() || sess2.phase != phasePick {
		t.Fatalf("PointerCancel 应彻底归位至 pickIdle 且清空选区，got state=%v sel=%v phase=%v", sess2.pickState, sess2.selection, sess2.phase)
	}

	tt2.Press(ui.Point{X: 60, Y: 50}, 0)
	tt2.MoveTo(ui.Point{X: 180, Y: 140})
	tt2.Frame()
	tt2.Release(ui.Point{X: 180, Y: 140})
	if sess2.phase != phaseAnnotate || sess2.selection != image.Rect(60, 50, 180, 140) || sess2.pickState != pickIdle {
		t.Fatalf("拉框松手应以自定义选区进入标注态：phase=%v sel=%v state=%v", sess2.phase, sess2.selection, sess2.pickState)
	}
	assertCleanScreenhostSignals(t, tt2)
}
