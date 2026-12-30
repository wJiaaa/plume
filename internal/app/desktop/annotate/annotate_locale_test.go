// annotate_locale_test.go 验证图片标注浮层开启期间热切换语言时浮动工具条文案即时更新且零根重建。
package annotate

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestAnnotateToolbarFollowsLiveLocale(t *testing.T) {
	dir := t.TempDir()
	imgPath := filepath.Join(dir, "live-locale.png")
	writeSamplePNGFile(t, imgPath)

	h := &Host{Deps: Deps{MediaDir: func() string { return dir }}}
	Open(h, imgPath, true, "sess-locale")
	if !HasOpen(h) {
		t.Fatal("标注浮层应处于打开态")
	}
	defer Close(h)

	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	pal.Reduced = true
	rootBuilds := 0
	tt := ui.NewTester(func() {
		rootBuilds++
		theme.Bind(theme.StaticReader(pal))
		BuildOverlay(h)
	}, 960, 640)
	defer tt.Close()
	defer tt.SetLocale("")

	hasAccessName := func(name string) bool {
		for _, info := range tt.AccessAll() {
			if info.Name == name {
				return true
			}
		}
		return false
	}

	zh, en := locales.In("zh-Hans"), locales.In("en")
	tt.SetLocale("zh-Hans")
	tt.Frame()
	if !hasAccessName(zh.AnnotateToolPen()) || !hasAccessName(zh.AnnotateToolArrow()) {
		t.Fatalf("中文态标注工具条缺少画笔/箭头按钮，all=%+v", tt.AccessAll())
	}

	tt.SetLocale("en")
	tt.Frame()
	if !hasAccessName(en.AnnotateToolPen()) || !hasAccessName(en.AnnotateToolArrow()) {
		t.Fatalf("切至英文后标注工具条未实时更新，all=%+v", tt.AccessAll())
	}
	if hasAccessName(zh.AnnotateToolPen()) {
		t.Fatalf("切至英文后标注工具条仍残留中文标签 %q", zh.AnnotateToolPen())
	}

	tt.SetLocale("zh-Hans")
	tt.Frame()
	if !hasAccessName(zh.AnnotateToolPen()) {
		t.Fatalf("切回中文后标注工具条未恢复中文标签，all=%+v", tt.AccessAll())
	}
	if rootBuilds != 1 {
		t.Fatalf("标注浮层切语言不应触发根视图重建，rootBuilds=%d", rootBuilds)
	}
	if len(tt.Untracked()) > 0 || len(tt.OwnedWrites()) > 0 || len(tt.StaticEffects()) > 0 {
		t.Fatalf("标注浮层切语言产生响应式异常：untracked=%v owned=%v static=%v",
			tt.Untracked(), tt.OwnedWrites(), tt.StaticEffects())
	}
}
