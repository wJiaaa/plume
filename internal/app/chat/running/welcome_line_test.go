package running

import (
	"context"
	"math"
	"sync"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/ui/tokens/theme"
)

func assertCleanReactive(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("Untracked signal reads: %v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("OwnedWrites detected: %v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("StaticEffects detected: %v", got)
	}
}

type stubWelcomePlugin struct {
	mu           sync.Mutex
	has          bool
	text         string
	ready        bool
	refreshCalls int
}

func (p *stubWelcomePlugin) Manifest() stateplugins.BuiltinManifest {
	return stateplugins.BuiltinManifest{
		ID:             "plume.test-welcome",
		Version:        "1.0.0",
		DefaultEnabled: true,
		CanDisable:     true,
	}
}
func (p *stubWelcomePlugin) Activate(stateplugins.HostContext) error { return nil }
func (p *stubWelcomePlugin) Deactivate(context.Context) error        { return nil }
func (p *stubWelcomePlugin) HasWelcomeLine() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.has
}
func (p *stubWelcomePlugin) CurrentWelcomeLine(string) (string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.text, p.ready
}
func (p *stubWelcomePlugin) RefreshWelcomeLine(context.Context, string) {
	p.mu.Lock()
	p.refreshCalls++
	p.mu.Unlock()
}

func TestWelcomeLinePlaceholderFadeInAndDisable(t *testing.T) {
	reg := stateplugins.NewRegistry()
	stub := &stubWelcomePlugin{has: true, ready: false}
	if err := reg.Register(stub); err != nil {
		t.Fatalf("register stub: %v", err)
	}
	if err := reg.ActivateAll(nil); err != nil {
		t.Fatalf("activate stub: %v", err)
	}

	app := &state.App{
		RT:       &state.Runtime{Ext: &state.ExtensionHub{Plugins: reg}},
		Models:   []state.ComposerModel{{Id: "m1", Name: "TestModel"}},
		ModelIdx: 0,
	}

	p := theme.Compute(false, s.RGB(59, 130, 246), 0.6)
	host := &Host{
		BuildComposer: func(_ bool) {
			ui.Box().Key("test-composer").Style(s.Width(s.Fill), s.Height(80)).Label("test-composer-box")
		},
	}

	tester := ui.NewTester(func() {
		theme.With(p, func() {
			BuildWelcome(app, host)
		})
	}, 900, 680)

	// 1. 未就绪态：留 1 行空占位防输入框跳动，同时触发 RefreshWelcomeLine。
	tester.Frame()
	tester.Frame()
	rectLoading, ok := tester.Find("test-composer-box")
	if !ok {
		t.Fatal("未找到欢迎页居中输入框占位元素")
	}
	yLoading := rectLoading.Y
	stub.mu.Lock()
	calls := stub.refreshCalls
	stub.mu.Unlock()
	if calls == 0 {
		t.Fatal("expected RefreshWelcomeLine called when not ready")
	}

	// 2. 欢迎页扩展行就绪：原地淡入展示文案，输入框垂直坐标保持不变（零跳动）。
	stub.mu.Lock()
	stub.text = "Keep the surface calm."
	stub.ready = true
	stub.mu.Unlock()
	app.Signals.Notify(kit.DomainPlugins)

	tester.Frame()
	tester.Frame()
	if !tester.HasText("Keep the surface calm.") {
		t.Fatalf("expected welcome line text rendered in welcome view, texts=%q", tester.Texts())
	}
	rectReady, _ := tester.Find("test-composer-box")
	if math.Abs(float64(rectReady.Y-yLoading)) > 1.0 {
		t.Fatalf("composer jumped vertically on welcome line arrival: loadingY=%.2f readyY=%.2f", yLoading, rectReady.Y)
	}

	// 3. 欢迎页扩展行为空或插件停用：不回退渲染冗余旧副标题「想聊点什么？」。
	stub.mu.Lock()
	stub.text = "   "
	stub.ready = true
	stub.mu.Unlock()
	app.Signals.Notify(kit.DomainPlugins)
	tester.Frame()
	if tester.HasText("想聊点什么？") || tester.HasText("Keep the surface calm.") {
		t.Fatalf("empty welcome line should stay clean without legacy fallback, texts=%q", tester.Texts())
	}
}

func TestWelcomeFirstFrameComposerDoesNotCollapse(t *testing.T) {
	app := &state.App{
		Models:   []state.ComposerModel{{Id: "m1", Name: "TestModel"}},
		ModelIdx: 0,
	}
	app.ChatSplit.StageH = 680

	p := theme.Compute(true, s.RGB(59, 130, 246), 0.6)
	var paintedYs []float32
	host := &Host{
		BuildComposer: func(_ bool) {
			box := ui.Box().Key("test-composer").Style(s.Width(s.Fill), s.Height(86))
			box.DrawOver(func(_ *ui.Painter, r ui.Rect) {
				paintedYs = append(paintedYs, r.Y)
			})
		},
	}

	tester := ui.NewTester(func() {
		theme.With(p, func() {
			BuildWelcome(app, host)
		})
	}, 900, 680)
	tester.Frame()

	if len(paintedYs) == 0 {
		t.Fatal("expected composer box to paint on mount")
	}
	firstY := paintedYs[0]
	lastY := paintedYs[len(paintedYs)-1]
	if math.Abs(float64(firstY-lastY)) > 1.0 {
		t.Fatalf("welcome composer jumped on first frame: firstY=%.1f lastY=%.1f all=%v", firstY, lastY, paintedYs)
	}
	if firstY < 260 {
		t.Fatalf("welcome composer collapsed near top on first frame: firstY=%.1f", firstY)
	}
	assertCleanReactive(t, tester)
}
