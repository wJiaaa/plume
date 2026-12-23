// tsx_slot_test.go 验证 ExternalUIAdapter 对 presentation="tsx" 槽位的零 WebView 挂载、异步 ui.rpc 转发、卸载清理，
// 以及可选环境变量驱动的真实外部二进制插件端到端视觉验收。
package pluginui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/appearance"
	"plume/internal/core/appearance/background"
	"plume/internal/infra/locales"
	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/plugin/runtime/capext"
	capextappearance "plume/internal/plugin/runtime/capext/appearancehost"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/markdownstyle"
	"plume/internal/ui/tokens/theme"
)

func TestExternalTSXSlotsZeroWebViewEndToEnd(t *testing.T) {
	mgr, rt, wvs := newTestHarness(t)
	var unmountCount atomic.Int32
	rt.unmountFn = func(_, _ string, _ pluginapi.UIUnmountBody) error {
		unmountCount.Add(1)
		return nil
	}
	rt.rpcFn = func(_ string, req pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
		if req.Method == "demo.ping" {
			return pluginapi.UIRPCResponse{Result: json.RawMessage(`{"reply":"pong-from-go"}`)}, nil
		}
		return pluginapi.UIRPCResponse{Result: json.RawMessage(`{}`)}, nil
	}

	const pluginID = "com.acme.tsx-demo"
	uiDir := filepath.Join(t.TempDir(), "ui")
	if err := os.MkdirAll(uiDir, 0o755); err != nil {
		t.Fatalf("mkdir ui: %v", err)
	}
	tsxSrc := []byte(`
import { Column, Text, createSignal } from "mygo/ui"
import { PlumeHost, PlumeButton } from "mygo/go"
export default function View() {
  const [msg, setMsg] = createSignal("tsx-mounted")
  const ping = async () => {
    const res = await PlumeHost.rpc("demo.ping", {})
    if (res && res.reply) setMsg(res.reply)
  }
  return (
    <Column style={{ width: "fill", gap: 6 }}>
      <Text>{msg()}</Text>
      <PlumeButton text="RunPing" tone="primary" size="sm" onClick={() => { void ping() }} />
    </Column>
  )
}
`)
	entryPath := filepath.Join(uiDir, "Panel.tsx")
	if err := os.WriteFile(entryPath, tsxSrc, 0o600); err != nil {
		t.Fatalf("write Panel.tsx: %v", err)
	}
	sum := sha256.Sum256(tsxSrc)
	rt.mu.Lock()
	rt.staged[pluginID] = stagedFixture{
		dir: uiDir,
		gen: "gen-tsx-1",
		assets: []pluginapi.AssetDigest{
			{Path: "ui/Panel.tsx", SHA256: hex.EncodeToString(sum[:]), Size: int64(len(tsxSrc))},
		},
	}
	rt.mu.Unlock()

	pageKey := externalSlotKey(pluginID, "main")
	panelKey := externalSlotKey(pluginID, "side")
	catalog := []ExternalSlotEntry{
		{
			PluginID: pluginID, DisplayName: "TSX Demo", Generation: "gen-tsx-1", Origin: "local",
			Slot: pluginapi.UISlotDecl{
				Kind: pluginapi.UISlotPage, ID: "main", Title: "TSX Page",
				Presentation: pluginapi.PresentationTSX, Entry: "ui/Panel.tsx",
			},
		},
		{
			PluginID: pluginID, DisplayName: "TSX Demo", Generation: "gen-tsx-1", Origin: "local",
			Slot: pluginapi.UISlotDecl{
				Kind: pluginapi.UISlotPanel, ID: "side", Title: "TSX Panel",
				Presentation: pluginapi.PresentationTSX, Entry: "ui/Panel.tsx",
			},
		},
		{
			PluginID: pluginID, DisplayName: "TSX Demo", Generation: "gen-tsx-1", Origin: "local",
			Slot: pluginapi.UISlotDecl{
				Kind: pluginapi.UISlotSettings, ID: "cfg", Title: "TSX Settings",
				Presentation: pluginapi.PresentationTSX, Entry: "ui/Panel.tsx",
			},
		},
	}

	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager:   mgr,
		Surfaces:  pluginsurface.NewState(nil),
		CatalogFn: func() []ExternalSlotEntry { return catalog },
	})

	if !adapter.IsNativeRailPage(pageKey) {
		t.Fatalf("expected IsNativeRailPage(%q) == true for tsx page", pageKey)
	}
	if !adapter.HasPanelKind(panelKey) || !adapter.HasPluginSettings(pluginID) {
		t.Fatal("expected panel and settings slots visible")
	}

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal)
		markdownstyle.Bind(markdownstyle.StaticReader(markdownstyle.DefaultProfile()))
		theme.ApplyContext(pal.Peek())
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			adapter.BuildPanelBody(locales.Messages{}, stateplugins.PanelBodyReq{
				Kind: panelKey, TabID: 3, SessionID: "sess-1", PanelW: 480, PanelH: 360, Shown: true,
			})
		})
	}, 520, 400)
	defer tt.Close()

	if !tt.HasText("tsx-mounted") {
		t.Fatalf("expected tsx panel rendered; texts=%q", tt.Texts())
	}
	if len(*wvs) != 0 {
		t.Fatalf("expected 0 webviews for tsx slot, got %d", len(*wvs))
	}

	if err := tt.Click("RunPing"); err != nil {
		t.Fatalf("click RunPing: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if tt.HasText("pong-from-go") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !tt.HasText("pong-from-go") {
		t.Fatalf("expected async ui.rpc response rendered; texts=%q", tt.Texts())
	}

	adapter.CleanupPanelTab(3, panelKey)
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && unmountCount.Load() == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	if unmountCount.Load() == 0 {
		t.Fatalf("expected CleanupPanelTab to trigger UnmountUI for tsx panel")
	}
}

// TestDailyQuoteInstalledTSXEndToEnd 在显式设置 PLUME_TSX_PILOT_DIR 时启动真实外部插件二进制，
// 走完真实发现、SHA-256 staging、ProcessLauncher 子进程、ExternalUIAdapter 与 GPU 渲染截图。
func TestDailyQuoteInstalledTSXEndToEnd(t *testing.T) {
	pilotSrc := os.Getenv("PLUME_TSX_PILOT_DIR")
	if pilotSrc == "" {
		t.Skip("set PLUME_TSX_PILOT_DIR to run real subprocess daily-quote TSX end-to-end visual check")
	}
	if curTerm := os.Getenv("TERM"); curTerm == "" || curTerm == "dumb" {
		t.Setenv("TERM", "xterm-256color")
	}
	shotDir := os.Getenv("PLUME_TSX_PILOT_SHOTS")

	dataDir := t.TempDir()
	localDst := filepath.Join(dataDir, "local-plugins", "com.plumeai.daily-quote")
	if err := copyDirForTest(pilotSrc, localDst); err != nil {
		t.Fatalf("copy pilot plugin: %v", err)
	}

	rt := pluginruntime.New(dataDir, nil)
	if err := rt.RefreshAndSync(context.Background()); err != nil {
		t.Fatalf("runtime.RefreshAndSync: %v", err)
	}
	defer func() {
		_ = rt.Close(context.Background())
	}()

	var catalog []ExternalSlotEntry
	for _, cat := range rt.CatalogSnapshot() {
		if cat.ID != "com.plumeai.daily-quote" {
			continue
		}
		for _, sl := range cat.UISlots {
			catalog = append(catalog, ExternalSlotEntry{
				PluginID:    cat.ID,
				Origin:      cat.Origin,
				DisplayName: cat.Name,
				Generation:  cat.Generation,
				Slot:        sl,
			})
		}
	}
	if len(catalog) < 3 {
		t.Fatalf("expected 3 slots from real daily-quote plugin, got %d (%+v)", len(catalog), catalog)
	}

	mgr := NewManager(ManagerConfig{
		Runtime: rt,
		OnError: func(pid string, err error) {
			t.Errorf("pluginui error [%s]: %v", pid, err)
		},
	})
	defer mgr.Close()

	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager:   mgr,
		Surfaces:  pluginsurface.NewState(nil),
		CatalogFn: func() []ExternalSlotEntry { return catalog },
	})

	panelKey := externalSlotKey("com.plumeai.daily-quote", "daily-quote-panel")
	darkSig := ui.NewSignal(false)
	modeSig := ui.NewSignal("panel") // "panel" | "settings"

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette {
			return theme.Compute(darkSig.Get(), theme.AccentBlue, 0.5)
		})
		theme.Bind(pal)
		markdownstyle.Bind(markdownstyle.StaticReader(markdownstyle.DefaultProfile()))
		theme.ApplyContext(pal.Peek())
		ui.Effect(func() { theme.ApplyContext(pal.Get()) })

		ui.Column().Style(
			s.Width(s.Fill), s.Height(s.Fill),
			s.Background(theme.Color(func(pl theme.Palette) s.Color { return pl.Shell })),
		).Children(func() {
			ui.Dynamic(func() {
				if modeSig.Get() == "settings" {
					ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
						ui.Column().Style(s.Width(s.Fill), s.Padding(18)).Children(func() {
							adapter.BuildPluginSettingsBody("com.plumeai.daily-quote")
						})
					})
					return
				}
				adapter.BuildPanelBody(locales.Messages{}, stateplugins.PanelBodyReq{
					Kind: panelKey, TabID: 1, SessionID: "sess-real", PanelW: 480, PanelH: 700, Shown: true,
				})
			})
		})
	}, 520, 720)
	defer tt.Close()

	waitUntil := func(cond func() bool, label string) {
		t.Helper()
		deadline := time.Now().Add(12 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			if cond() {
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s; texts=%q", label, tt.Texts())
	}

	saveShot := func(name string) {
		tt.Advance(240 * time.Millisecond)
		if shotDir == "" {
			return
		}
		_ = os.MkdirAll(shotDir, 0o755)
		f, err := os.Create(filepath.Join(shotDir, name))
		if err != nil {
			t.Fatalf("create shot %s: %v", name, err)
		}
		defer func() { _ = f.Close() }()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatalf("encode shot %s: %v", name, err)
		}
	}

	// 1. 等待真实子进程返回今日语录（脱离加载占位文案）
	waitUntil(func() bool {
		return tt.HasText("今日语录") && !tt.HasText("正在加载今日语录...")
	}, "initial quote from real subprocess")
	saveShot("daily-01-panel-light.png")

	// 2. 点击「换一句」+「收藏」并切换深色主题
	if err := tt.Click("换一句"); err != nil {
		t.Fatalf("click 换一句: %v", err)
	}
	waitUntil(func() bool { return tt.HasText("已切换预览") }, "quote.next via real subprocess")

	if err := tt.Click("收藏"); err != nil {
		t.Fatalf("click 收藏: %v", err)
	}
	waitUntil(func() bool { return tt.HasText("已收藏") && tt.HasText("收藏 1") }, "quote.toggleFavorite via real subprocess")

	darkSig.Set(true)
	tt.Frame()
	saveShot("daily-02-panel-dark-fav.png")

	// 3. 切换渲染原生 TSX 设置页（ui/Settings.tsx）
	modeSig.Set("settings")
	waitUntil(func() bool {
		return tt.HasText("在新对话欢迎页展示每日一句") && tt.HasText("内置精选") && !tt.HasText("正在加载今日语录...")
	}, "real TSX settings page")
	saveShot("daily-03-settings-dark.png")
}

// TestSkinStudioInstalledTSXEndToEnd 在显式设置 PLUME_SKIN_STUDIO_PILOT_DIR 时于临时沙箱内构建并运行真实
// com.plumeai.skin-studio 外部子进程，完整验证新 pkg/pluginapi 清单解析、nativeslots 半透明 TSX 模态窗、
// 真实加密手势校验、受控壁纸导入与缩略图预览、AI 工具 ui.publish 实时推送以及明/暗真渲染视觉输出。
func TestSkinStudioInstalledTSXEndToEnd(t *testing.T) {
	pilotSrc := os.Getenv("PLUME_SKIN_STUDIO_PILOT_DIR")
	if pilotSrc == "" {
		t.Skip("set PLUME_SKIN_STUDIO_PILOT_DIR to run real subprocess skin-studio TSX end-to-end visual check")
	}
	if curTerm := os.Getenv("TERM"); curTerm == "" || curTerm == "dumb" {
		t.Setenv("TERM", "xterm-256color")
	}
	shotDir := os.Getenv("PLUME_SKIN_STUDIO_PILOT_SHOTS")

	dataDir := t.TempDir()
	localDst := filepath.Join(dataDir, "local-plugins", "com.plumeai.skin-studio")
	if err := copyDirForTest(pilotSrc, localDst); err != nil {
		t.Fatalf("copy skin-studio plugin: %v", err)
	}

	// 1. 先用新版本 pkg/pluginapi.ParseManifest 严格校验源清单本身，再把真实插件二进制编译进临时副本并更新临时清单摘要。
	manifestPath := filepath.Join(localDst, "manifest.json")
	origManifestRaw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("read skin-studio manifest: %v", err)
	}
	parsedOrig, err := pluginapi.ParseManifest(origManifestRaw)
	if err != nil {
		t.Fatalf("new pkg/pluginapi.ParseManifest rejected skin-studio manifest.json: %v", err)
	}
	if parsedOrig.ID != "com.plumeai.skin-studio" || parsedOrig.Version != "0.2.0" {
		t.Fatalf("unexpected manifest identity: %s@%s", parsedOrig.ID, parsedOrig.Version)
	}

	targetPlatform := runtime.GOOS + "-" + runtime.GOARCH
	binRel := filepath.ToSlash(filepath.Join("bin", targetPlatform, "plugin"))
	binFull := filepath.Join(localDst, filepath.FromSlash(binRel))
	if err := os.MkdirAll(filepath.Dir(binFull), 0o755); err != nil {
		t.Fatalf("mkdir bin dir: %v", err)
	}
	buildCmd := exec.Command("go", "build", "-o", binFull, ".")
	buildCmd.Dir = pilotSrc
	buildCmd.Env = append(os.Environ(), "GOWORK=off")
	if out, berr := buildCmd.CombinedOutput(); berr != nil {
		t.Fatalf("build skin-studio plugin binary failed: %v\n%s", berr, string(out))
	}
	binBytes, err := os.ReadFile(binFull)
	if err != nil {
		t.Fatalf("read built binary: %v", err)
	}
	binSum := sha256.Sum256(binBytes)

	var manifestObj map[string]any
	if err := json.Unmarshal(origManifestRaw, &manifestObj); err != nil {
		t.Fatalf("unmarshal manifest map: %v", err)
	}
	manifestObj["artifacts"] = map[string]any{
		targetPlatform: map[string]any{
			"path":   binRel,
			"sha256": hex.EncodeToString(binSum[:]),
			"size":   int64(len(binBytes)),
		},
	}
	patchedManifest, err := json.MarshalIndent(manifestObj, "", "  ")
	if err != nil {
		t.Fatalf("marshal patched manifest: %v", err)
	}
	if err := os.WriteFile(manifestPath, patchedManifest, 0o600); err != nil {
		t.Fatalf("write patched manifest: %v", err)
	}

	// 2. 启动真实插件运行时、真实 appearance 服务、真实加密手势校验器与 ui.publish 推送闭环。
	rt := pluginruntime.New(dataDir, nil)
	defer func() {
		_ = rt.Close(context.Background())
	}()

	svc := appearance.NewService(dataDir, nil)
	var (
		prefMu   sync.Mutex
		curTheme = "system"
		curBG    *background.GlobalConfig
		curGrain = ""
	)
	rt.BindExtendedCapabilities(capext.Deps{
		DataDir: dataDir,
		Appearance: &capextappearance.Deps{
			Service: svc,
			DataDir: dataDir,
			ReadHostState: func() capextappearance.HostPrefsSnapshot {
				prefMu.Lock()
				defer prefMu.Unlock()
				var bgCopy *background.GlobalConfig
				if curBG != nil {
					cp := *curBG
					bgCopy = &cp
				}
				return capextappearance.HostPrefsSnapshot{
					ThemeSource:    curTheme,
					ResolvedDark:   curTheme == "dark",
					GlobalBackdrop: bgCopy,
					Grain:          curGrain,
				}
			},
			SetGlobalBackdrop: func(bg *background.GlobalConfig) error {
				prefMu.Lock()
				defer prefMu.Unlock()
				if bg == nil {
					curBG = nil
					return nil
				}
				cp := *bg
				curBG = &cp
				return nil
			},
			SetGrain: func(g string) error {
				prefMu.Lock()
				defer prefMu.Unlock()
				curGrain = g
				return nil
			},
			SetSystemTheme: func(src string) error {
				prefMu.Lock()
				defer prefMu.Unlock()
				_, _ = svc.ClearOverride()
				curTheme = src
				return nil
			},
		},
	})

	mgr := NewManager(ManagerConfig{
		Runtime: rt,
		OnError: func(pid string, err error) {
			t.Errorf("pluginui error [%s]: %v", pid, err)
		},
	})
	defer mgr.Close()

	rt.SetHostActionGestureVerifier(func(pluginID, generation, surfaceID, actionID, targetID, token string) bool {
		return mgr.VerifyHostActionGesture(pluginID, generation, surfaceID, actionID, targetID, token)
	})
	rt.SetUIHTMLPublishCallback(func(pluginID, instanceGen string, body pluginapi.UIPublishBody) {
		mgr.DispatchTSXPublishEvent(pluginID, instanceGen, body)
	})

	if err := rt.RefreshAndSync(context.Background()); err != nil {
		t.Fatalf("runtime.RefreshAndSync: %v", err)
	}

	var catalog []ExternalSlotEntry
	for _, cat := range rt.CatalogSnapshot() {
		if cat.ID != "com.plumeai.skin-studio" {
			continue
		}
		for _, sl := range cat.UISlots {
			catalog = append(catalog, ExternalSlotEntry{
				PluginID:    cat.ID,
				Origin:      cat.Origin,
				DisplayName: cat.Name,
				Generation:  cat.Generation,
				Slot:        sl,
			})
		}
	}
	if len(catalog) < 2 {
		t.Fatalf("expected footer + modal slots from skin-studio, got %d (%+v)", len(catalog), catalog)
	}

	// 准备一张真实 PNG 并通过宿主 background.SaveGlobalImageFromFile 落盘生成真实不透明 ImageRef。
	thumbImg := image.NewRGBA(image.Rect(0, 0, 80, 48))
	for y := 0; y < 48; y++ {
		for x := 0; x < 80; x++ {
			thumbImg.SetRGBA(x, y, color.RGBA{
				R: uint8(45 + x*2),
				G: uint8(90 + y*2),
				B: uint8(185 - x),
				A: 255,
			})
		}
	}
	srcPNG := filepath.Join(t.TempDir(), "horizon.png")
	if f, err := os.Create(srcPNG); err != nil {
		t.Fatalf("create sample png: %v", err)
	} else {
		if err := png.Encode(f, thumbImg); err != nil {
			_ = f.Close()
			t.Fatalf("encode sample png: %v", err)
		}
		_ = f.Close()
	}
	thumbBmp := ui.NewBitmap(thumbImg)
	surfaces := pluginsurface.NewState(nil)
	imageReadyRev := ui.NewSignal(uint64(0))
	var savedImageRef atomic.Value

	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager:   mgr,
		Surfaces:  surfaces,
		CatalogFn: func() []ExternalSlotEntry { return catalog },
	})
	defer adapter.CloseTSXHost()
	adapter.BindNativeSlots(NativeSlotsHooks{
		IsGenerationAlive: func(pluginID, _ string) bool { return rt.IsPluginEnabled(pluginID) },
		ReduceMotion:      func() bool { return true },
	})
	adapter.BindTSXMedia(TSXMediaHooks{
		ResolveImageRef: func(_ string, ref string, _ int) (*ui.Bitmap, bool) {
			if cur, _ := savedImageRef.Load().(string); cur != "" && ref == cur {
				return thumbBmp, true
			}
			return nil, false
		},
		ImageReadyRev: imageReadyRev.Get,
		ImportImage: func(_, _, _ string, _ []string, deliver func(status, imageRef, fileName, errMsg string)) {
			savedRef, err := background.SaveGlobalImageFromFile(dataDir, srcPNG)
			if err != nil {
				deliver("error", "", "", err.Error())
				return
			}
			savedImageRef.Store(savedRef)
			imageReadyRev.Set(imageReadyRev.Peek() + 1)
			deliver("ok", savedRef, "horizon.png", "")
		},
	})

	darkSig := ui.NewSignal(false)
	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette {
			return theme.Compute(darkSig.Get(), theme.AccentBlue, 0.5)
		})
		theme.Bind(pal)
		markdownstyle.Bind(markdownstyle.StaticReader(markdownstyle.DefaultProfile()))
		theme.ApplyContext(pal.Peek())
		ui.Effect(func() { theme.ApplyContext(pal.Get()) })

		// 底层模拟 Plume 窗口主界面，验证换肤工坊半透明暗幕可透见后方界面。
		ui.Row().Style(
			s.Width(s.Fill), s.Height(s.Fill),
			s.Background(theme.Color(func(pl theme.Palette) s.Color { return pl.Shell })),
		).Children(func() {
			ui.Column().Style(
				s.Width(200), s.Height(s.Fill), s.Padding(16), s.Gap(10),
				s.Background(theme.Color(func(pl theme.Palette) s.Color { return pl.Sidebar })),
				s.BorderWidth(0, 1, 0, 0),
				s.BorderColor(theme.Color(func(pl theme.Palette) s.Color { return pl.Line })),
			).Children(func() {
				ui.Text("Plume Workspace").Style(s.FontSize(13), s.FontWeight(s.Semibold))
				ui.Text("Live preview behind translucent modal").Style(s.FontSize(11))
			})
			ui.Column().Style(s.Grow(1), s.Height(s.Fill), s.Padding(24), s.Gap(12)).Children(func() {
				ui.Text("Plume Chat Canvas").Style(s.FontSize(18), s.FontWeight(s.Semibold))
			})
		})
		adapter.BuildNativeSlotOverlays()
	}, 940, 840)
	defer tt.Close()

	waitUntil := func(cond func() bool, label string) {
		t.Helper()
		deadline := time.Now().Add(12 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			if cond() {
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s; texts=%q", label, tt.Texts())
	}

	saveShot := func(name string) {
		tt.Advance(200 * time.Millisecond)
		if shotDir == "" {
			return
		}
		_ = os.MkdirAll(shotDir, 0o755)
		f, err := os.Create(filepath.Join(shotDir, name))
		if err != nil {
			t.Fatalf("create shot %s: %v", name, err)
		}
		defer func() { _ = f.Close() }()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatalf("encode shot %s: %v", name, err)
		}
	}

	// 3. 打开原生 TSX 换肤工坊模态窗，等待 12 套内置皮肤全部渲染就绪（确认已移除多余徽章与搜索栏）。
	if !adapter.OpenNativeModal("com.plumeai.skin-studio", "studio") {
		t.Fatal("OpenNativeModal(com.plumeai.skin-studio, studio) returned false")
	}
	waitUntil(func() bool {
		return tt.HasText("换肤工坊") && tt.HasText("配色皮肤") && tt.HasText("Clawd 深色") && tt.HasText("薄荷清晨")
	}, "initial skin-studio TSX modal render")
	if tt.HasText("已启用皮肤") || tt.HasText("系统默认") || tt.HasText("Search skins") {
		t.Fatalf("unexpected removed header badge or search bar present; texts=%q", tt.Texts())
	}
	saveShot("skin-01-modal-light.png")

	// 4. 点击应用「Clawd 深色」：验证真实手势令牌签发/核验与 appearance.write 生效，并出现末尾虚线「保存当前外观」卡。
	if err := tt.Click("Clawd 深色"); err != nil {
		t.Fatalf("click Clawd 深色: %v", err)
	}
	waitUntil(func() bool {
		sk, ok := svc.View().ActiveSkin()
		return tt.HasText("保存当前外观") && ok && sk.ID == "dark-clawd"
	}, "apply Clawd dark skin with verified gesture")
	darkSig.Set(true)
	tt.Frame()
	saveShot("skin-02-modal-dark-active.png")

	// 5. 点击「选择背景图」：验证受控不透明 ImageRef 导入、缩略图渲染、连续浓度滑杆与滤镜切换。
	if err := tt.Click("选择背景图"); err != nil {
		t.Fatalf("click 选择背景图: %v", err)
	}
	waitUntil(func() bool {
		return tt.HasText("24%") && tt.HasText("抖动像素") && tt.HasText("清除背景")
	}, "backdrop controls expanded after controlled image pick")
	if err := tt.Click("抖动像素"); err != nil {
		t.Fatalf("click 抖动像素 filter: %v", err)
	}
	waitUntil(func() bool {
		prefMu.Lock()
		defer prefMu.Unlock()
		return curBG != nil && curBG.Effect == "dither"
	}, "backdrop filter switched to dither")
	saveShot("skin-03-backdrop-dark.png")

	// 6. 模拟 AI 调用 skin_studio_theme 工具创建「AI Sunset」，验证 ui.publish 实时推入已打开的 TSX 模态窗。
	aiInput := json.RawMessage(`{
		"action": "apply",
		"name": "AI Sunset",
		"base": "dark",
		"colors": {
			"bgRoot": "#1F1418", "bgMain": "#191013", "bgSidebar": "#26181D",
			"bgElevated": "#2C1D22", "bgHover": "#36242A", "bgActive": "#402A31",
			"textPrimary": "#F7E9E6", "textSecondary": "#CEB1AD", "textTertiary": "#9E7E7A",
			"accent": "#F07A5B", "accentDim": "#4B2620", "border": "#3B282E"
		}
	}`)
	toolRes, err := rt.Host().Call(context.Background(), "com.plumeai.skin-studio/skin_studio_theme", aiInput)
	if err != nil || toolRes.IsError {
		t.Fatalf("skin_studio_theme Call failed: res=%+v err=%v", toolRes, err)
	}
	waitUntil(func() bool {
		return tt.HasText("AI Sunset")
	}, "real-time studio.updated push from AI tool")

	// 7. 打开嵌入式「导入 JSON」子弹窗并截屏校验。
	if err := tt.Click("导入 JSON"); err != nil {
		t.Fatalf("click 导入 JSON: %v", err)
	}
	waitUntil(func() bool {
		return tt.HasText("导入配色 JSON") && tt.HasText("导入并应用")
	}, "import sub-dialog opened")
	saveShot("skin-04-import-dialog.png")

	if err := tt.Click("取消"); err != nil {
		t.Fatalf("click 取消: %v", err)
	}
	waitUntil(func() bool { return !tt.HasText("导入配色 JSON") }, "import sub-dialog closed")

	// 8. 关闭换肤工坊模态窗，核验释放干净。
	if err := tt.Click("关闭"); err != nil {
		t.Fatalf("click 关闭: %v", err)
	}
	tt.Frame()
	if adapter.HasNativeModalOpen() {
		t.Fatal("expected skin-studio TSX modal closed cleanly")
	}
}

func copyDirForTest(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer func() { _ = in.Close() }()
		info, err := d.Info()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode())
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			_ = out.Close()
			return err
		}
		return out.Close()
	})
}
