// harness_test.go 提供规范与记忆弹窗的无头测试夹具：临时仓库、真实存储、同步后台执行与按需截图。
package knowledge

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	corememory "plume/internal/core/commands/memory"
	"plume/internal/ui/tokens/theme"
)

type fixture struct {
	t        *testing.T
	tt       *ui.Tester
	ctl      *Controller
	store    *corememory.Store
	dataDir  string
	repo     string
	now      time.Time
	pal      *ui.Signal[theme.Palette]
	global   *ui.Signal[string] // 所有项目通用的规范
	rules    int                // 跳到个性化页的次数
	settings int                // 跳到记忆设置的次数
}

func palette(dark bool) theme.Palette {
	p := theme.Compute(dark, theme.AccentBlue, 0.5)
	p.Reduced = true
	return p
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{t: t, ctl: &Controller{}, dataDir: t.TempDir(), repo: filepath.Join(t.TempDir(), "shop-web"), now: time.Now()}
	if err := os.MkdirAll(filepath.Join(f.repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.store = corememory.NewStore(f.dataDir, func() time.Time { return f.now })
	f.pal = ui.NewSignal(palette(false))
	f.global = ui.NewSignal("")
	host := Host{
		DataDir: f.dataDir, Store: f.store,
		GlobalRules: f.global.Get, SaveGlobalRules: f.global.Set,
		OpenGlobalRules: func() { f.rules++ }, OpenMemorySettings: func() { f.settings++ },
		Spawn: func(work func()) { work() },
	}
	f.tt = ui.NewTester(func() {
		theme.Bind(f.pal)
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(func() s.Color { return f.pal.Get().Shell })).Children(func() {
			Build(f.ctl, "main", func() Host { return host })
		})
	}, 1000, 680)
	f.tt.SetLocale("zh-Hans")
	t.Cleanup(func() {
		f.tt.SetLocale("")
		if u, w, e := f.tt.Untracked(), f.tt.OwnedWrites(), f.tt.StaticEffects(); len(u)+len(w)+len(e) > 0 {
			t.Errorf("响应式检查异常：untracked=%v writes=%v static=%v", u, w, e)
		}
		f.tt.Close()
	})
	f.settle()
	return f
}

func (f *fixture) settle() {
	for range 5 {
		f.tt.Frame()
	}
	f.tt.Advance(400 * time.Millisecond)
	f.tt.Frame()
}

func (f *fixture) open(kind Kind, cwd string) {
	f.t.Helper()
	f.ctl.Open(Target{Kind: kind, WindowID: "main", CWD: cwd, ProjectName: "shop-web"})
	f.settle()
}

func (f *fixture) click(label string) {
	f.t.Helper()
	if err := f.tt.Click(label); err != nil {
		f.t.Fatalf("点击 %q 失败：%v，画面=%q", label, err, f.tt.Texts())
	}
	f.settle()
}

func (f *fixture) want(texts ...string) {
	f.t.Helper()
	for _, w := range texts {
		if !f.tt.HasText(w) {
			f.t.Fatalf("画面缺少 %q，实际=%q", w, f.tt.Texts())
		}
	}
}

func (f *fixture) wantNo(texts ...string) {
	f.t.Helper()
	for _, w := range texts {
		if f.tt.HasText(w) {
			f.t.Fatalf("画面不应出现 %q，实际=%q", w, f.tt.Texts())
		}
	}
}

func (f *fixture) closed() bool {
	return ui.Untrack(func() bool { return f.ctl.Watch("main").Kind == KindNone })
}

// snap 在设置 PLUME_KNOWLEDGE_SNAP_DIR 时导出当前画面的浅色、深色两张 2x 截图。
func (f *fixture) snap(name string) {
	f.t.Helper()
	dir := strings.TrimSpace(os.Getenv("PLUME_KNOWLEDGE_SNAP_DIR"))
	if dir == "" {
		return
	}
	f.tt.SetScale(2)
	for _, dark := range []bool{true, false} {
		f.pal.Set(palette(dark))
		f.settle()
		suffix := "light"
		if dark {
			suffix = "dark"
		}
		out, err := os.Create(filepath.Join(dir, name+"-"+suffix+".png"))
		if err != nil {
			f.t.Fatal(err)
		}
		if err := png.Encode(out, f.tt.Image()); err != nil {
			f.t.Fatal(err)
		}
		if err := out.Close(); err != nil {
			f.t.Fatal(err)
		}
	}
	f.tt.SetScale(1)
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// strictWallClock 报告是否处于独占性能模式；平时机器可能正忙，墙钟耗时只记录、不判失败。
func strictWallClock() bool { return os.Getenv("PLUME_PERF_STRICT") == "1" }
