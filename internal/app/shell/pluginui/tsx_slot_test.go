// tsx_slot_test.go 验证 ExternalUIAdapter 对 presentation="tsx" 槽位的零 WebView 挂载、异步 ui.rpc 转发、卸载清理，
// 以及可选环境变量驱动的真实外部二进制插件端到端视觉验收。
package pluginui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	pluginruntime "plume/internal/plugin/runtime"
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
