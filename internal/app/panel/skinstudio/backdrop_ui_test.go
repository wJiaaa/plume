package skinstudio

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/skinstudio"
	"plume/internal/core/skinstudio/background"
	"plume/internal/ui/engines/backdrop"
	"plume/internal/ui/tokens/theme"
)

func assertCleanSkinSignals(t *testing.T, tester *ui.Tester) {
	t.Helper()
	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("发现未追踪信号读取 Untracked=%v", u)
	}
	if w := tester.OwnedWrites(); len(w) > 0 {
		t.Fatalf("发现在反应体内写信号 OwnedWrites=%v", w)
	}
	if se := tester.StaticEffects(); len(se) > 0 {
		t.Fatalf("发现无依赖静态 Effect StaticEffects=%v", se)
	}
}

func makeBackdropTestPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 16), G: uint8(y * 16), B: 180, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func TestSkinStudioBackdropCardAndLayerRender(t *testing.T) {
	dir := t.TempDir()
	raw := makeBackdropTestPNG(t)
	savedFile, err := background.SaveGlobalImage(dir, raw)
	if err != nil {
		t.Fatalf("save global image: %v", err)
	}

	app := &state.App{
		DataDir: dir,
		Prefs: state.Preferences{
			Grain: "grain",
			ChatBackground: &state.ChatBackgroundPrefs{
				File:     savedFile,
				Fit:      string(background.FitCover),
				Strength: background.DefaultStrength,
				Effect:   string(background.EffectDither),
			},
		},
	}
	h := &Host{NotifyPopoutWindows: func() {}}
	InitSkinStudio(app, h)

	app.SkinStudio.DialogOpen = true
	// 验证弹窗卡片与 3 个作用域背景层均可无错真渲染
	p := theme.Compute(false, s.RGB(59, 130, 246), 0.6)
	p.Reduced = true
	tester := ui.NewTester(func() {
		theme.With(p, func() {
			ui.Column().Key("root").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				BuildBackdropLayer(app, h, "outer")
				BuildBackdropLayer(app, h, "new_chat")
				BuildBackdropLayer(app, h, "in_chat")
			})
			BuildSkinStudioOverlay(app, h)
		})
	}, 720, 680)
	tester.SetPreferences(ui.Preferences{ReduceMotion: true})
	tester.Frame()
	assertCleanSkinSignals(t, tester)

	// 验证皮肤背景槽优先级高于全局图且互不覆盖
	dataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(raw)
	skin := skinstudio.BuiltinPresets()[0].ToSkin()
	skin.Name = "BG Priority Skin"
	skin.Background = &background.SkinBackground{
		DataURL:  dataURL,
		Fit:      background.FitTile,
		Strength: 0.38,
		Effect:   background.EffectScanlines,
	}
	if _, err := app.SkinStudio.Store.Save(skin, true); err != nil {
		t.Fatalf("save skin: %v", err)
	}
	(&view{App: app}).syncSkinStudioSnapshot()
	app.Signals.Notify(kit.DomainTheme, kit.DomainOverlays)
	skinKey, skinBG := (&view{App: app}).activeSkinBackground()
	eff, ok := background.ResolveEffective(dir, skinKey, skinBG, (&view{App: app}).resolveGlobalBackgroundConfig(), background.ScopeNewChat)
	if !ok || !eff.FromSkin || eff.Effect != background.EffectScanlines {
		t.Fatalf("expected skin bg priority, got ok=%v eff=%+v", ok, eff)
	}
	if app.Prefs.ChatBackground == nil || app.Prefs.ChatBackground.File != savedFile {
		t.Fatalf("global background slot should remain untouched, got %+v", app.Prefs.ChatBackground)
	}
	tester.Frame()
	assertCleanSkinSignals(t, tester)
}

func TestBackdropReadSafeRejectsSymlinkOutsideRootAndOversize(t *testing.T) {
	dataDir := t.TempDir()
	bgDir := background.Dir(dataDir)
	if err := os.MkdirAll(bgDir, 0o700); err != nil {
		t.Fatal(err)
	}

	// 1. 合法文件应正常读取
	raw := makeBackdropTestPNG(t)
	goodPath := filepath.Join(bgDir, "chat-100-1.png")
	if err := os.WriteFile(goodPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := readSafeGlobalBackdropFile(dataDir, goodPath)
	if err != nil || !bytes.Equal(got, raw) {
		t.Fatalf("合法全局背景图应读取成功：err=%v len=%d", err, len(got))
	}

	// 2. 软链文件必须被 os.Lstat 拦截
	outsideFile := filepath.Join(t.TempDir(), "secret.png")
	if err := os.WriteFile(outsideFile, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(bgDir, "chat-200-1.png")
	if err := os.Symlink(outsideFile, linkPath); err != nil {
		t.Fatalf("create symlink: %v", err)
	}
	if _, err := readSafeGlobalBackdropFile(dataDir, linkPath); err == nil {
		t.Fatal("backgrounds 目录下的软链文件必须被拒绝")
	}

	// 3. 根目录外路径必须被拒绝
	if _, err := readSafeGlobalBackdropFile(dataDir, outsideFile); err == nil {
		t.Fatal("backgrounds 根目录外文件必须被拒绝")
	}

	// 4. 超过 MaxGlobalFileBytes 的文件必须返回 ErrFileTooLarge
	bigPath := filepath.Join(bgDir, "chat-300-1.png")
	f, err := os.Create(bigPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(background.MaxGlobalFileBytes + 16); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()
	if _, err := readSafeGlobalBackdropFile(dataDir, bigPath); !errors.Is(err, background.ErrFileTooLarge) {
		t.Fatalf("超大背景文件应返回 ErrFileTooLarge，实际=%v", err)
	}
}

func TestBackdropGenGuardAndApplyNilClearsCache(t *testing.T) {
	dir := t.TempDir()
	raw := makeBackdropTestPNG(t)
	savedFile, err := background.SaveGlobalImage(dir, raw)
	if err != nil {
		t.Fatal(err)
	}

	// 1. 验证 ApplySkinStudioID(app, nil)（外观重置路径，即使 Store==nil）必须清空离屏缓存并递增 gen。
	syncApp := &state.App{
		DataDir: dir,
		Prefs: state.Preferences{
			ChatBackground: &state.ChatBackgroundPrefs{
				File: savedFile, Fit: string(background.FitCover),
				Strength: background.DefaultStrength, Effect: string(background.EffectDither),
			},
		},
	}
	syncHost := &Host{}
	p := theme.Compute(false, s.RGB(59, 130, 246), 0.6)
	tester := ui.NewTester(func() {
		theme.With(p, func() {
			BuildBackdropLayer(syncApp, syncHost, "new_chat")
		})
	}, 200, 200)
	tester.Frame()
	assertCleanSkinSignals(t, tester)

	rt := syncHost.ensureBackdropRuntime()
	beforeLen := rt.cache.Len()
	beforeGen := rt.gen.Load()
	if beforeLen == 0 {
		t.Fatal("渲染背景后离屏缓存应至少包含 1 条烘焙纹理")
	}
	ApplySkinStudioID(syncApp, syncHost, nil)
	afterLen := rt.cache.Len()
	afterGen := rt.gen.Load()
	if afterLen != 0 || afterGen <= beforeGen {
		t.Fatalf("外观重置调用 ApplySkinStudioID(nil) 应清空缓存并递增世代号：len=%d gen=%d->%d", afterLen, beforeGen, afterGen)
	}

	// 2. 验证并发异步加载期间调用 ClearBackdropCache，旧加载结果绝不回写进新世代缓存。
	uiQueue := make(chan func(), 8)
	asyncApp := &state.App{
		DataDir: dir,
		RT:      &state.Runtime{},
	}
	asyncApp.RT.BindDispatch(func(fn func()) { uiQueue <- fn })
	asyncHost := &Host{}
	asyncRT := asyncHost.ensureBackdropRuntime()
	eff := background.EffectiveLayer{
		CacheKey: "global:" + savedFile,
		FilePath: filepath.Join(background.Dir(dir), savedFile),
		Effect:   background.EffectDither,
	}
	v := &view{App: asyncApp, host: asyncHost}
	v.loadBackdropResource(asyncRT, eff, backdrop.Effect(eff.Effect))
	// 立刻清空缓存，递增世代号
	ClearBackdropCache(asyncHost)
	// 若旧加载尚未退出，给其完成机会，验证不会把旧图写回新世代缓存
	select {
	case fn := <-uiQueue:
		fn()
	case <-time.After(150 * time.Millisecond):
	}
	finalLen := asyncRT.cache.Len()
	finalLoading := len(asyncRT.loading)
	if finalLen != 0 || finalLoading != 0 {
		t.Fatalf("ClearBackdropCache 后的过期后台加载绝不可回写旧缓存或残留 loading：len=%d loading=%d", finalLen, finalLoading)
	}
}
