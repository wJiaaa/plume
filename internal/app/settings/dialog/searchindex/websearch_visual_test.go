// websearch_visual_test.go 验证网页搜索设置页在浅色/深色、中英文与窄窗下的真渲染几何边界，
// 并在设置 PLUME_WEBSEARCH_SNAPSHOT_DIR 时输出视觉核对 PNG（常规 go test 不落盘）。
package searchindex

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/core/agent/runtime/websearch"
	"plume/internal/infra/storage/vault"
	"plume/internal/ui/tokens/theme"
)

func TestWebSearchLayoutNoOverflowAcrossWidthsAndLocales(t *testing.T) {
	for _, tc := range []struct {
		name   string
		locale string
		w, h   int
	}{
		{"zh_normal", "zh-Hans", 780, 920},
		{"zh_narrow", "zh-Hans", 480, 1080},
		{"en_normal", "en", 780, 920},
		{"en_narrow", "en", 480, 1080},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			v := vault.New(dir)
			store, err := websearch.NewSettingsStore(websearch.DefaultSettingsPath(dir), v)
			if err != nil {
				t.Fatalf("创建 store 失败：%v", err)
			}
			_, _ = store.SetKey(websearch.KeyTavily, "tvly-demo-123456")
			_, _ = store.SetProvider(websearch.ProviderTavily)

			st := NewWebSearchState()
			st.ExpandedKey = websearch.KeyTavily
			host := WebSearchHost{
				Store:     store,
				Reduced:   true,
				OnOpenURL: func(string) {},
			}
			p := theme.Compute(true, theme.AccentBlue, 0.5)
			p.Reduced = true

			tester := ui.NewTester(func() {
				c := ui.Current()
				c.Root().Style(s.Background(p.Shell))
				ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center), s.Padding(20, 16, 24, 16)).Children(func() {
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.MaxWidth(720)).Children(func() {
						BuildWebSearchPage(st, host)
					})
				})
				BuildWebSearchOverlays(st, host)
			}, float32(tc.w), float32(tc.h))
			tester.SetDark(true)
			tester.SetLocale(tc.locale)
			tester.Frame()
			tester.Frame()

			for _, info := range tester.AccessAll() {
				if info.Bounds.W <= 0 || info.Bounds.H <= 0 {
					continue
				}
				if info.Bounds.X < -1 || info.Bounds.X+info.Bounds.W > float32(tc.w)+1 {
					t.Fatalf("%s 控件 %q 越出水平边界：bounds=%#v width=%d", tc.name, info.Name, info.Bounds, tc.w)
				}
			}

			keyField, ok := tester.AccessByRole(ui.RoleTextField, "Tavily API Key")
			if !ok {
				t.Fatalf("%s 展开抽屉后未找到 Tavily API Key 输入框", tc.name)
			}
			if keyField.Bounds.W < 150 {
				t.Fatalf("%s 密钥输入框被过度挤压：bounds=%#v", tc.name, keyField.Bounds)
			}
			assertNoReactiveIssues(t, tester)
		})
	}
}

func TestWebSearchVisualSnapshots(t *testing.T) {
	outDir := strings.TrimSpace(os.Getenv("PLUME_WEBSEARCH_SNAPSHOT_DIR"))
	if outDir == "" {
		t.Skip("仅在设置 PLUME_WEBSEARCH_SNAPSHOT_DIR 时输出网页搜索页快照")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("创建快照目录失败：%v", err)
	}

	renderScene := func(name, locale string, dark bool, w, h int, setup func(store *websearch.SettingsStore, st *WebSearchState)) {
		t.Helper()
		dir := t.TempDir()
		v := vault.New(dir)
		store, err := websearch.NewSettingsStore(websearch.DefaultSettingsPath(dir), v)
		if err != nil {
			t.Fatalf("初始化 store 失败：%v", err)
		}
		st := NewWebSearchState()
		if setup != nil {
			setup(store, st)
		}
		host := WebSearchHost{
			Store:     store,
			Reduced:   true,
			OnOpenURL: func(string) {},
		}
		p := theme.Compute(dark, theme.AccentBlue, 0.5)
		p.Reduced = true
		tester := ui.NewTester(func() {
			c := ui.Current()
			c.Root().Style(s.Background(p.Shell))
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center), s.Padding(24, 28, 32, 28)).Children(func() {
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.MaxWidth(720)).Children(func() {
					BuildWebSearchPage(st, host)
				})
			})
			BuildWebSearchOverlays(st, host)
		}, float32(w), float32(h))
		tester.SetDark(dark)
		if locale != "" {
			tester.SetLocale(locale)
		}
		tester.Frame()
		tester.Frame()

		if err := saveTestPNG(filepath.Join(outDir, name+".png"), tester.Image()); err != nil {
			t.Fatalf("写出 %s.png 失败：%v", name, err)
		}
	}

	renderScene("01_dark_default", "zh-Hans", true, 780, 900, nil)
	renderScene("02_light_configured_pinned", "zh-Hans", false, 780, 900, func(store *websearch.SettingsStore, _ *WebSearchState) {
		_, _ = store.SetKey(websearch.KeyTavily, "tvly-demo-123456")
		_, _ = store.SetProvider(websearch.ProviderTavily)
	})
	renderScene("03_dark_expanded_drawer", "zh-Hans", true, 780, 960, func(store *websearch.SettingsStore, st *WebSearchState) {
		_, _ = store.SetKey(websearch.KeyTavily, "tvly-demo-123456")
		_, _ = store.SetProvider(websearch.ProviderTavily)
		st.ExpandedKey = websearch.KeyTavily
	})
	renderScene("04_dark_ambiguous", "zh-Hans", true, 780, 960, func(store *websearch.SettingsStore, _ *WebSearchState) {
		_, _ = store.SetKey(websearch.KeyTavily, "tvly-demo-123456")
		_, _ = store.SetKey(websearch.KeyBrave, "brv-demo-654321")
	})
	renderScene("05_dark_missing_key", "zh-Hans", true, 780, 960, func(store *websearch.SettingsStore, st *WebSearchState) {
		_, _ = store.SetProvider(websearch.ProviderDeepSeek)
		st.ExpandedKey = websearch.KeyDeepSeek
	})
	renderScene("06_dark_narrow", "zh-Hans", true, 480, 1080, func(store *websearch.SettingsStore, st *WebSearchState) {
		_, _ = store.SetKey(websearch.KeyTavily, "tvly-demo-123456")
		_, _ = store.SetProvider(websearch.ProviderTavily)
		st.ExpandedKey = websearch.KeyTavily
	})
	renderScene("07_light_en", "en", false, 780, 900, func(store *websearch.SettingsStore, st *WebSearchState) {
		_, _ = store.SetKey(websearch.KeyBrave, "brv-demo-654321")
		st.ExpandedKey = websearch.KeyBrave
	})
}

func saveTestPNG(path string, img image.Image) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	encErr := png.Encode(f, img)
	closeErr := f.Close()
	if encErr != nil {
		return encErr
	}
	return closeErr
}

func TestWebSearchCardHoverFlushWithTopAndBottomBorders(t *testing.T) {
	dir := t.TempDir()
	v := vault.New(dir)
	store, err := websearch.NewSettingsStore(websearch.DefaultSettingsPath(dir), v)
	if err != nil {
		t.Fatalf("创建 store 失败：%v", err)
	}

	st := NewWebSearchState()
	host := WebSearchHost{
		Store:     store,
		Reduced:   true,
		OnOpenURL: func(string) {},
	}
	p := theme.Compute(true, theme.AccentBlue, 0.5)
	p.Reduced = true

	tester := ui.NewTester(func() {
		theme.With(p, func() {
			c := ui.Current()
			c.Root().Style(s.Background(p.Shell))
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center), s.Padding(20, 16, 24, 16)).Children(func() {
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.MaxWidth(720)).Children(func() {
					BuildWebSearchPage(st, host)
				})
			})
			BuildWebSearchOverlays(st, host)
		})
	}, 780, 960)
	defer tester.Close()
	tester.SetDark(true)
	tester.SetLocale("zh-Hans")
	tester.Frame()
	tester.Frame()

	tavilyRect, ok := tester.Find("Tavily")
	if !ok {
		t.Fatal("未找到首行 Tavily 文本")
	}
	exaRect, ok := tester.Find("Exa")
	if !ok {
		t.Fatal("未找到末行 Exa 文本")
	}

	// 取行内右侧留白列（避开左侧文字与最右「配置密钥」按钮）采样卡片边框与行背景色。
	sampleX := 540
	idleImg := tester.Image()
	shellPx := idleImg.RGBAAt(10, 10)
	pxDist := func(a, b color.RGBA) int {
		abs := func(v int) int {
			if v < 0 {
				return -v
			}
			return v
		}
		return max(abs(int(a.R)-int(b.R)), abs(int(a.G)-int(b.G)), abs(int(a.B)-int(b.B)))
	}

	// 取卡片内部空闲像素作基准；深色模式下 CardShadowAttr 会在底边外侧绘制偏蓝微投影（如 {24,24,27}），
	// 因此以像素更接近 shellPx 而非卡片底色（且非边框）判定离开卡片，避免把投影算入 cardBotY。
	cardPx := idleImg.RGBAAt(sampleX, int(exaRect.Y+exaRect.H/2))
	outsideCard := func(px color.RGBA) bool {
		return pxDist(px, shellPx) < pxDist(px, cardPx)
	}

	cardTopY := -1
	for y := int(tavilyRect.Y); y >= 0; y-- {
		if outsideCard(idleImg.RGBAAt(sampleX, y)) {
			cardTopY = y + 1
			break
		}
	}
	if cardTopY < 0 {
		t.Fatalf("未能从 Tavily (y=%.1f) 向上定位卡片顶边", tavilyRect.Y)
	}

	cardBotY := -1
	for y := int(exaRect.Y + exaRect.H); y < idleImg.Bounds().Max.Y; y++ {
		if outsideCard(idleImg.RGBAAt(sampleX, y)) {
			cardBotY = y - 1
			break
		}
	}
	if cardBotY < 0 {
		t.Fatalf("未能从 Exa (y=%.1f) 向下定位卡片底边", exaRect.Y+exaRect.H)
	}

	// 1. 悬停首行 Tavily：紧贴 1px 顶边框内侧（cardTopY+1 与 cardTopY+2）均须呈现悬停底色，不可残留空隙。
	tester.MoveTo(ui.Point{X: float32(sampleX), Y: tavilyRect.Y + tavilyRect.H/2})
	tester.Advance(250 * time.Millisecond)
	tester.Frame()
	hovTopImg := tester.Image()
	topInterior := hovTopImg.RGBAAt(sampleX, cardTopY+10)
	if pxDist(topInterior, idleImg.RGBAAt(sampleX, cardTopY+10)) < 3 {
		t.Fatalf("悬停首行后未观察到明显背景变色：idle=%v hover=%v", idleImg.RGBAAt(sampleX, cardTopY+10), topInterior)
	}
	for _, offset := range []int{1, 2} {
		y := cardTopY + offset
		nearBorder := hovTopImg.RGBAAt(sampleX, y)
		if d := pxDist(nearBorder, topInterior); d > 2 {
			t.Fatalf("首行悬停顶部存在空隙：cardTopY=%d nearBorder(y=%d)=%v interior(y=%d)=%v dist=%d",
				cardTopY, y, nearBorder, cardTopY+10, topInterior, d)
		}
	}

	// 2. 悬停末行 Exa：紧贴 1px 底边框内侧（cardBotY-1 与 cardBotY-2）均须呈现悬停底色，不可残留空隙。
	tester.MoveTo(ui.Point{X: float32(sampleX), Y: exaRect.Y + exaRect.H/2})
	tester.Advance(250 * time.Millisecond)
	tester.Frame()
	hovBotImg := tester.Image()
	botInterior := hovBotImg.RGBAAt(sampleX, cardBotY-10)
	if pxDist(botInterior, idleImg.RGBAAt(sampleX, cardBotY-10)) < 3 {
		t.Fatalf("悬停末行后未观察到明显背景变色：idle=%v hover=%v", idleImg.RGBAAt(sampleX, cardBotY-10), botInterior)
	}
	for _, offset := range []int{1, 2} {
		y := cardBotY - offset
		nearBorder := hovBotImg.RGBAAt(sampleX, y)
		if d := pxDist(nearBorder, botInterior); d > 2 {
			t.Fatalf("末行悬停底部存在空隙：cardBotY=%d nearBorder(y=%d)=%v interior(y=%d)=%v dist=%d",
				cardBotY, y, nearBorder, cardBotY-10, botInterior, d)
		}
	}

	assertNoReactiveIssues(t, tester)
}
