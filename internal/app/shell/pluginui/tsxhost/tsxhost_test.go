// tsxhost_test.go 验证 tsxhost 的来源安全门控、防穿越只读资产挂载、Plume 公共组件桥接、异步 ui.rpc 闭环与卸载回收。
package tsxhost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/ui/tokens/markdownstyle"
	"plume/internal/ui/tokens/theme"
)

func writeStagedTSXFixture(t *testing.T, files map[string]string) (string, []pluginapi.AssetDigest) {
	t.Helper()
	dir := t.TempDir()
	uiDir := filepath.Join(dir, "ui")
	if err := os.MkdirAll(uiDir, 0o755); err != nil {
		t.Fatalf("mkdir ui: %v", err)
	}
	assets := make([]pluginapi.AssetDigest, 0, len(files))
	for rel, content := range files {
		full := filepath.Join(uiDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir parent: %v", err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
		sum := sha256.Sum256([]byte(content))
		assets = append(assets, pluginapi.AssetDigest{
			Path:   "ui/" + rel,
			SHA256: hex.EncodeToString(sum[:]),
			Size:   int64(len(content)),
		})
	}
	return uiDir, assets
}

func TestIsAllowedOriginBlocksCommunityAndBuiltin(t *testing.T) {
	for _, okOrigin := range []string{"market", "local", "env", "LOCAL"} {
		if !IsAllowedOrigin(okOrigin) {
			t.Fatalf("expected origin %q allowed", okOrigin)
		}
	}
	for _, blocked := range []string{"", "community", "builtin", "unknown"} {
		if IsAllowedOrigin(blocked) {
			t.Fatalf("expected origin %q blocked", blocked)
		}
	}
}

func TestControllerRendersTSXWithPlumeWidgetsAndRPC(t *testing.T) {
	src := `
import { Column, Row, Text, createSignal } from "mygo/ui"
import { PlumeHost, PlumeCard, PlumeBadge, PlumeButton, useSignal } from "mygo/go"

export default function Panel() {
  const [dark] = useSignal<boolean>("darkMode")
  const [quote, setQuote] = createSignal("Initial Quote")
  const info = PlumeHost.info()

  const loadNext = async () => {
    const res = await PlumeHost.rpc("quote.next", { step: 1 })
    if (res && typeof res.text === "string") {
      setQuote(res.text)
      PlumeHost.notify("Switched quote", "info")
    }
  }

  return (
    <PlumeCard variant="elevated" padX={16} padY={16} gap={10} style={{ width: "fill" }}>
      <Row style={{ width: "fill", align: "center", gap: 8 }}>
        <PlumeBadge text={() => info.pluginId} tone="info" dot />
        <PlumeBadge text={() => (dark() ? "Dark" : "Light")} tone="neutral" dot={false} />
      </Row>
      <Column style={{ width: "fill", gap: 6 }}>
        <Text>{quote()}</Text>
        <PlumeButton text="Next Quote" tone="primary" size="md" onClick={() => { void loadNext() }} />
      </Column>
    </PlumeCard>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"Panel.tsx": src})

	var mountCalls, rpcCalls, unmountCalls atomic.Int32
	var notifyCount atomic.Int32
	var seq atomic.Uint64

	ctrl := New(Host{
		StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
			if pluginID == "com.plumeai.daily-quote" {
				return uiDir, "gen-1", assets, true
			}
			return "", "", nil, false
		},
		AllocateMountSeq: func() uint64 { return seq.Add(1) },
		MountUI: func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
			mountCalls.Add(1)
			return nil, "inst-gen-1", nil
		},
		UnmountUI: func(_ context.Context, _ string, _ string, _ pluginapi.UIUnmountBody) error {
			unmountCalls.Add(1)
			return nil
		},
		InvokeUIRPC: func(_ context.Context, _ string, instGen string, mountSeq uint64, req pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
			if instGen != "inst-gen-1" || mountSeq == 0 || req.Method != "quote.next" {
				t.Errorf("unexpected rpc args: gen=%q seq=%d req=%+v", instGen, mountSeq, req)
			}
			rpcCalls.Add(1)
			return pluginapi.UIRPCResponse{Result: json.RawMessage(`{"text":"Stay hungry, stay foolish."}`)}, nil
		},
		Notify: func(_, _, _ string) { notifyCount.Add(1) },
		Locale: func() string { return "zh-Hans" },
	})
	defer ctrl.Close()

	darkSig := ui.NewSignal(false)
	spec := MountSpec{
		PluginID:   "com.plumeai.daily-quote",
		Origin:     "local",
		Generation: "gen-1",
		SurfaceID:  "ext:com.plumeai.daily-quote:panel",
		SlotID:     "panel",
		SlotKind:   pluginapi.UISlotPanel,
		UISlot:     uischema.SlotPanel,
		Entry:      "ui/Panel.tsx",
		Title:      "Daily Quote",
	}

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette {
			return theme.Compute(darkSig.Get(), theme.AccentBlue, 0.5)
		})
		theme.Bind(pal)
		markdownstyle.Bind(markdownstyle.StaticReader(markdownstyle.DefaultProfile()))
		theme.ApplyContext(pal.Peek())
		ui.Effect(func() { theme.ApplyContext(pal.Get()) })
		ctrl.Render(spec, true)
	}, 640, 420)
	defer tt.Close()

	for _, want := range []string{"com.plumeai.daily-quote", "Light", "Initial Quote", "Next Quote"} {
		if !tt.HasText(want) {
			t.Fatalf("missing text %q; texts=%q", want, tt.Texts())
		}
	}

	// 触发异步 PlumeHost.rpc 调通模拟 Go 插件后端
	if err := tt.Click("Next Quote"); err != nil {
		t.Fatalf("click Next Quote: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if tt.HasText("Stay hungry, stay foolish.") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !tt.HasText("Stay hungry, stay foolish.") {
		t.Fatalf("async rpc result not rendered; texts=%q", tt.Texts())
	}
	if mountCalls.Load() != 1 || rpcCalls.Load() != 1 || notifyCount.Load() != 1 {
		t.Fatalf("counts mount=%d rpc=%d notify=%d, want 1/1/1", mountCalls.Load(), rpcCalls.Load(), notifyCount.Load())
	}

	// 切换深色主题：不应重挂载丢失 RPC 更新后的语录状态
	darkSig.Set(true)
	tt.Frame()
	if !tt.HasText("Dark") || !tt.HasText("Stay hungry, stay foolish.") {
		t.Fatalf("theme toggle lost state or failed dark sync; texts=%q", tt.Texts())
	}

	// 卸载插件应异步触发 UnmountUI
	ctrl.UnmountPlugin("com.plumeai.daily-quote", "plugin_disabled")
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && unmountCalls.Load() == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	if unmountCalls.Load() != 1 {
		t.Fatalf("expected UnmountUI called once, got %d", unmountCalls.Load())
	}
}

func TestControllerRejectsCommunityOriginInUI(t *testing.T) {
	ctrl := New(Host{})
	spec := MountSpec{
		PluginID:  "com.thirdparty.untrusted",
		Origin:    "community",
		SurfaceID: "ext:com.thirdparty.untrusted:panel",
		Title:     "Untrusted TSX",
		Entry:     "ui/Panel.tsx",
	}
	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal)
		theme.ApplyContext(pal.Peek())
		ctrl.Render(spec, true)
	}, 480, 300)
	defer tt.Close()

	if !tt.HasText(ErrOriginBlocked.Error()) {
		t.Fatalf("expected origin blocked notice, texts=%q", tt.Texts())
	}
}
