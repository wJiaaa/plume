// tsxhost_test.go 验证 tsxhost 的防穿越只读资产挂载、Plume 公共组件桥接、异步 ui.rpc 闭环与卸载回收。
package tsxhost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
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
		Lifecycle: SurfaceLifecycleHost{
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
		},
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
		theme.Bind(pal, markdownstyle.Attach(markdownstyle.StaticReader(markdownstyle.DefaultProfile())))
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
	ctrl.UnmountPluginBefore("com.plumeai.daily-quote", math.MaxUint64, "plugin_disabled")
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && unmountCalls.Load() == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	if unmountCalls.Load() != 1 {
		t.Fatalf("expected UnmountUI called once, got %d", unmountCalls.Load())
	}
}

func TestControllerAllowsCommunityOriginInUI(t *testing.T) {
	src := `
import { Column, Text } from "mygo/ui"
export default function Panel() {
  return <Column><Text>Community TSX Ready</Text></Column>
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"Panel.tsx": src})
	var seq atomic.Uint64
	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-1", assets, pluginID == "com.thirdparty.community"
			},
			AllocateMountSeq: func() uint64 { return seq.Add(1) },
		},
	})
	defer ctrl.Close()
	spec := MountSpec{
		PluginID:   "com.thirdparty.community",
		Origin:     "community",
		Generation: "gen-1",
		SurfaceID:  "ext:com.thirdparty.community:panel",
		SlotID:     "panel",
		SlotKind:   pluginapi.UISlotPanel,
		UISlot:     uischema.SlotPanel,
		Title:      "Community TSX",
		Entry:      "ui/Panel.tsx",
	}
	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal)
		ctrl.Render(spec, true)
	}, 480, 300)
	defer tt.Close()

	if !tt.HasText("Community TSX Ready") {
		t.Fatalf("expected community origin TSX rendered cleanly, texts=%q", tt.Texts())
	}
}

func TestControllerPublishEventResetLocaleAndCleanup(t *testing.T) {
	src := `
import { Column, Text, createSignal } from "mygo/ui"
import { PlumeHost, PlumeButton, useSignal, onEvent } from "mygo/go"

export default function Settings() {
  const [loc] = useSignal<string>("locale")
  const [status, setStatus] = createSignal("boot")
  const [pushed, setPushed] = createSignal("none")

  onEvent("studio.updated", (payload: any) => {
    if (payload && typeof payload.skin === "string") {
      setPushed("skin:" + payload.skin)
    }
  })

  const burstLoad = async () => {
    const [a, b] = await Promise.all([
      PlumeHost.rpc("studio.state", { call: 1 }),
      PlumeHost.rpc("studio.state", { call: 2 }),
    ])
    setStatus("gen:" + String(a?.gen || "") + "+" + String(b?.gen || ""))
  }

  return (
    <Column style={{ width: "fill", gap: 6 }}>
      <Text>{() => "loc:" + loc()}</Text>
      <Text>{() => status()}</Text>
      <Text>{() => pushed()}</Text>
      <PlumeButton text="Burst RPC" tone="primary" onClick={() => { void burstLoad() }} />
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"Settings.tsx": src})

	var mountCalls, unmountCalls atomic.Int32
	var curGen atomic.Int64
	curGen.Store(1)
	var seq atomic.Uint64
	locSig := ui.NewSignal("zh-Hans")
	showSig := ui.NewSignal(true)

	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-1", assets, pluginID == "com.plumeai.test"
			},
			AllocateMountSeq: func() uint64 { return seq.Add(1) },
			MountUI: func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
				time.Sleep(25 * time.Millisecond)
				mountCalls.Add(1)
				if curGen.Load() == 1 {
					return nil, "inst:com.plumeai.test:1", nil
				}
				return nil, "inst:com.plumeai.test:2", nil
			},
			UnmountUI: func(_ context.Context, _ string, _ string, _ pluginapi.UIUnmountBody) error {
				unmountCalls.Add(1)
				return nil
			},
			InvokeUIRPC: func(_ context.Context, _ string, instGen string, _ uint64, _ pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
				return pluginapi.UIRPCResponse{Result: json.RawMessage(`{"gen":"` + instGen + `"}`)}, nil
			},
			Locale: locSig.Get,
		},
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.plumeai.test",
		Origin:     "local",
		Generation: "gen-1",
		SurfaceID:  "ext:com.plumeai.test:settings",
		SlotID:     "settings",
		SlotKind:   pluginapi.UISlotSettings,
		UISlot:     uischema.SlotSettings,
		Entry:      "ui/Settings.tsx",
		Title:      "Test Settings",
	}

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal)
		ui.Show(showSig.Get, func() {
			ctrl.Render(spec, true)
		})
	}, 520, 320)
	defer tt.Close()

	if !tt.HasText("loc:zh-Hans") {
		t.Fatalf("expected initial locale zh-Hans; texts=%q", tt.Texts())
	}

	// 并发两次初次 RPC 应合并为单次 MountUI（单飞去重）。
	if err := tt.Click("Burst RPC"); err != nil {
		t.Fatalf("click Burst RPC: %v", err)
	}
	waitText := func(want string) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			if tt.HasText(want) {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %q; texts=%q", want, tt.Texts())
	}
	waitText("gen:inst:com.plumeai.test:1+inst:com.plumeai.test:1")
	if mountCalls.Load() != 1 {
		t.Fatalf("expected single-flight mountCalls=1, got %d", mountCalls.Load())
	}

	// 错误代际/挂载序号的 ui.publish 应被拒绝，合法代际应精准送达 TSX onEvent。
	if ctrl.DispatchPublishEvent("com.plumeai.test", "inst:com.plumeai.test:999", pluginapi.UIPublishBody{
		SurfaceID: spec.SurfaceID,
		Event:     "studio.updated",
		Payload:   json.RawMessage(`{"skin":"wrong"}`),
	}) {
		t.Fatal("expected mismatched instanceGen publish rejected")
	}
	if !ctrl.DispatchPublishEvent("com.plumeai.test", "inst:com.plumeai.test:1", pluginapi.UIPublishBody{
		SurfaceID: spec.SurfaceID,
		Event:     "studio.updated",
		Payload:   json.RawMessage(`{"skin":"paper-ink"}`),
	}) {
		t.Fatal("expected valid publish accepted")
	}
	waitText("skin:paper-ink")

	// 切换语言应通过响应式 locale 信号原地刷新，不重挂载丢失状态。
	locSig.Set("en")
	tt.Frame()
	if !tt.HasText("loc:en") || !tt.HasText("skin:paper-ink") {
		t.Fatalf("locale switch failed or remounted surface; texts=%q", tt.Texts())
	}

	// 模拟子进程重启：ResetInstance 清空旧挂载代际后，再次 RPC 应重新 MountUI 到 gen 2。
	curGen.Store(2)
	ctrl.ResetInstance("com.plumeai.test", 1)
	if err := tt.Click("Burst RPC"); err != nil {
		t.Fatalf("click Burst RPC after reset: %v", err)
	}
	waitText("gen:inst:com.plumeai.test:2+inst:com.plumeai.test:2")
	if mountCalls.Load() != 2 {
		t.Fatalf("expected second MountUI after ResetInstance, got %d", mountCalls.Load())
	}

	// 乱序迟到的旧代际停止回调不得误清已重挂的更新代际。
	ctrl.ResetInstance("com.plumeai.test", 1)
	if _, gotGen, _, _, ok := ctrl.SurfaceIdentity(spec.SurfaceID); !ok || gotGen != "inst:com.plumeai.test:2" {
		t.Fatalf("late stop of gen 1 must preserve active gen 2, got ok=%v gen=%q", ok, gotGen)
	}

	// 离开设置页分支应经 OnCleanup 自动卸载表面并通知 UnmountUI。
	showSig.Set(false)
	tt.Frame()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && unmountCalls.Load() == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	if unmountCalls.Load() != 1 {
		t.Fatalf("expected OnCleanup to trigger UnmountUI once, got %d", unmountCalls.Load())
	}
}

func TestControllerGestureModalStyleAndMediaWidgets(t *testing.T) {
	src := `
import { Column, Row, Text, createSignal } from "mygo/ui"
import {
  PlumeHost,
  PlumeButton,
  PlumeIconButton,
  PlumeCallout,
  PlumeSwitch,
  PlumeSegmented,
  PlumeImageRef,
  PlumeFileDrop,
} from "mygo/go"

export default function ModalView() {
  PlumeHost.setModalStyle({ maxWidth: 720, maxHeight: 780, backdropStyle: "translucent" })

  const [bgErr, setBgErr] = createSignal("")
  const [rpcState, setRpcState] = createSignal("idle")
  const [imgRef, setImgRef] = createSignal("")
  const [grain, setGrain] = createSignal(false)
  const [segA, setSegA] = createSignal(0)
  const [segB, setSegB] = createSignal(1)

  // 未经用户交互直接发起受保护写操作必须被宿主拒绝。
  void PlumeHost.rpcWithGesture("studio.apply", { skin: "bg-attempt" }).catch((err: any) => {
    setBgErr(String(err || "rejected"))
  })

  const applyWithClick = async () => {
    const res = await PlumeHost.rpcWithGesture("studio.apply", { skin: "tokyo" })
    setRpcState("applied:" + String(res?.token || ""))
  }

  return (
    <Column style={{ width: "fill", gap: 8, padding: 8 }}>
      <PlumeCallout tone="info" icon="sparkles" title="Studio" text={() => bgErr() ? "blocked-ok" : "waiting"} />
      <Text>{() => rpcState()}</Text>
      <Text>{() => "img:" + imgRef()}</Text>
      <Row style={{ width: "fill", gap: 8, align: "center" }}>
        <PlumeButton text="Apply Skin" icon="palette" tone="primary" onClick={() => { void applyWithClick() }} />
        <PlumeIconButton icon="close" label="Close Studio" onClick={() => PlumeHost.closeModal()} />
        <PlumeSwitch key="grain-sw" label="Grain" checked={grain()} onChange={(v: boolean) => setGrain(v)} />
      </Row>
      <Row style={{ width: "fill", gap: 8 }}>
        <PlumeSegmented labels="On,Off" selected={segA()} onChange={(i: number) => setSegA(i)} />
        <PlumeSegmented labels="On,Off" selected={segB()} onChange={(i: number) => setSegB(i)} />
      </Row>
      <Row style={{ width: "fill", gap: 8, align: "center" }}>
        <PlumeImageRef imageRef={imgRef()} width={48} height={32} fit="cover" />
        <PlumeFileDrop
          uploadLabel="Pick Wallpaper"
          dropHint="Drop image"
          compact
          onResult={(res: any) => {
            if (res && res.status === "ok") {
              setImgRef(String(res.imageRef || ""))
            }
          }}
        />
      </Row>
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"ModalView.tsx": src})

	imgRev := ui.NewSignal(uint64(0))
	rgba := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			rgba.SetRGBA(x, y, color.RGBA{R: 40, G: 120, B: 220, A: 255})
		}
	}
	bmp := ui.NewBitmap(rgba)

	var styleChanged, modalClosed atomic.Int32
	var seq atomic.Uint64

	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-1", assets, pluginID == "com.plumeai.skin-studio"
			},
			AllocateMountSeq: func() uint64 { return seq.Add(1) },
			MountUI: func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
				return nil, "inst-1", nil
			},
			InvokeUIRPC: func(_ context.Context, _ string, _ string, _ uint64, req pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
				var body map[string]any
				if err := json.Unmarshal(req.Args, &body); err != nil {
					return pluginapi.UIRPCResponse{}, err
				}
				tok, _ := body["gestureToken"].(string)
				if tok == "" || body["surfaceId"] != req.SurfaceID {
					t.Errorf("missing gestureToken/surfaceId in rpc args: %s", string(req.Args))
				}
				return pluginapi.UIRPCResponse{Result: json.RawMessage(`{"token":"` + tok + `"}`)}, nil
			},
			IssueGesture: func(pluginID, instanceGen, surfaceID, actionID, _ string) string {
				if pluginID != "com.plumeai.skin-studio" || instanceGen != "inst-1" || actionID != "studio.apply" {
					t.Errorf("unexpected gesture mint params: %s %s %s %s", pluginID, instanceGen, surfaceID, actionID)
				}
				return "gest-tok-42"
			},
			CloseModal: func(pluginID, slotID string) {
				if pluginID == "com.plumeai.skin-studio" && slotID == "studio" {
					modalClosed.Add(1)
				}
			},
			OnModalStyleChanged: func(_ string) {
				styleChanged.Add(1)
			},
			Locale: func() string { return "en" },
		},
		Media: MediaHost{
			ImportImage: func(_ string, _ string, _ string, _ []string, deliver func(FileImportResult)) {
				imgRev.Set(imgRev.Peek() + 1)
				deliver(FileImportResult{Status: "ok", ImageRef: "bg-opaque-01.png", FileName: "wall.png"})
			},
			ResolveImageRef: func(_ string, ref string, maxSide int) (*ui.Bitmap, bool) {
				if ref == "bg-opaque-01.png" && maxSide == 96 {
					return bmp, true
				}
				return nil, false
			},
			ImageReadyRev: imgRev.Get,
		},
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.plumeai.skin-studio",
		Origin:     "local",
		Generation: "gen-1",
		SurfaceID:  "ext:com.plumeai.skin-studio:studio",
		SlotID:     "studio",
		SlotKind:   pluginapi.UISlotModal,
		UISlot:     uischema.SlotModal,
		Entry:      "ui/ModalView.tsx",
		Title:      "Skin Studio",
	}

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal)
		ctrl.Render(spec, true)
	}, 640, 480)
	defer tt.Close()

	waitText := func(want string) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			if tt.HasText(want) {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %q; texts=%q", want, tt.Texts())
	}

	// 后台无用户手势调用必须被阻断。
	waitText("blocked-ok")

	// ModalStyle 应成功同步到宿主控制器。
	ms, ok := ctrl.ModalStyle(spec.SurfaceID)
	if !ok || ms.MaxWidth != 720 || ms.MaxHeight != 780 || ms.BackdropStyle != "translucent" {
		t.Fatalf("unexpected modal style: ok=%v style=%+v", ok, ms)
	}
	if styleChanged.Load() < 1 {
		t.Fatalf("expected OnModalStyleChanged invoked, got %d", styleChanged.Load())
	}

	// 点击按钮触发受信任手势 RPC，应成功签发并注入 gestureToken。
	if err := tt.Click("Apply Skin"); err != nil {
		t.Fatalf("click Apply Skin: %v", err)
	}
	waitText("applied:gest-tok-42")

	// 点击受控选图按钮，应收到不透明 ImageRef（不含路径）并驱动缩略图位图挂载。
	if err := tt.Click("Pick Wallpaper"); err != nil {
		t.Fatalf("click Pick Wallpaper: %v", err)
	}
	waitText("img:bg-opaque-01.png")

	// 点击关闭图标按钮应调用宿主 CloseModal。
	if err := tt.Click("Close Studio"); err != nil {
		t.Fatalf("click Close Studio: %v", err)
	}
	if modalClosed.Load() != 1 {
		t.Fatalf("expected CloseModal called once, got %d", modalClosed.Load())
	}
	if !strings.Contains(strings.Join(tt.Texts(), " "), "Studio") {
		t.Fatalf("expected callout title Studio in texts=%q", tt.Texts())
	}
}

func TestResetInstanceTagParsingSelfHealAndSiblingRemount(t *testing.T) {
	sidebarSrc := `
import { Column, Text, createSignal } from "mygo/ui"
import { PlumeHost, PlumeButton } from "mygo/go"
export default function SidebarView() {
  const [out, setOut] = createSignal("sb:idle")
  const selectItem = async () => {
    try {
      const r: any = await PlumeHost.rpc("pr.select", { itemId: "pr-42" })
      setOut("sb:ok:" + String(r?.gen || ""))
    } catch (e: any) {
      setOut("sb:err:" + String(e?.message ?? e))
    }
  }
  return (
    <Column style={{ width: "fill", gap: 4 }}>
      <Text>{() => out()}</Text>
      <PlumeButton text="SelectPR" onClick={() => { void selectItem() }} />
    </Column>
  )
}
`
	pageSrc := `
import { Column, Text, createSignal } from "mygo/ui"
import { PlumeHost, PlumeButton, onEvent } from "mygo/go"
export default function PageView() {
  const [selected, setSelected] = createSignal("page:none")
  const [rpcState, setRpcState] = createSignal("rpc:idle")
  onEvent("pr.selected", (payload: any) => {
    setSelected("page:" + String(payload?.itemId || ""))
  })
  const ping = async () => {
    try {
      const r: any = await PlumeHost.rpc("pr.ping", {})
      setRpcState("rpc:ok:" + String(r?.gen || ""))
    } catch (e: any) {
      setRpcState("rpc:err")
    }
  }
  return (
    <Column style={{ width: "fill", gap: 4 }}>
      <Text>{() => selected()}</Text>
      <Text>{() => rpcState()}</Text>
      <PlumeButton text="PingPage" onClick={() => { void ping() }} />
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{
		"SidebarView.tsx": sidebarSrc,
		"PageView.tsx":    pageSrc,
	})
	const pluginID = "com.plumeai.pull-requests"
	const sidebarSID = "ext:" + pluginID + ":sidebar"
	const pageSID = "ext:" + pluginID + ":page"

	var curGen atomic.Int64
	curGen.Store(1)
	var seq atomic.Uint64
	var mountedSeqByKey sync.Map
	var ctrl *Controller

	ctrl = New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pid string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-1", assets, pid == pluginID
			},
			AllocateMountSeq: func() uint64 { return seq.Add(1) },
			MountUI: func(_ context.Context, pid string, req pluginapi.UIMountRequest) (json.RawMessage, string, error) {
				tag := fmt.Sprintf("inst:%s:%d", pid, curGen.Load())
				mountedSeqByKey.Store(tag+"\x00"+req.SurfaceID, req.MountSeq)
				return nil, tag, nil
			},
			InvokeUIRPC: func(_ context.Context, pid, instGen string, _ uint64, req pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
				activeTag := fmt.Sprintf("inst:%s:%d", pid, curGen.Load())
				if instGen != activeTag {
					return pluginapi.UIRPCResponse{}, pluginapi.NewError(pluginapi.CodeProcessExited, "plugin instance generation is no longer active")
				}
				if req.Method == "pr.select" {
					if rawSeq, ok := mountedSeqByKey.Load(activeTag + "\x00" + pageSID); ok {
						if pageSeq, _ := rawSeq.(uint64); pageSeq > 0 {
							ctrl.DispatchPublishEvent(pid, activeTag, pluginapi.UIPublishBody{
								SurfaceID: pageSID,
								Event:     "pr.selected",
								MountSeq:  pageSeq,
								Payload:   json.RawMessage(`{"itemId":"pr-42"}`),
							})
						}
					}
				}
				return pluginapi.UIRPCResponse{Result: json.RawMessage(`{"gen":"` + instGen + `"}`)}, nil
			},
		},
	})
	defer ctrl.Close()

	sidebarSpec := MountSpec{
		PluginID: pluginID, Origin: "local", Generation: "gen-1",
		SurfaceID: sidebarSID, SlotID: "sidebar", SlotKind: pluginapi.UISlotPageSidebar,
		UISlot: uischema.SlotPage, Entry: "ui/SidebarView.tsx", Title: "Sidebar",
	}
	pageSpec := MountSpec{
		PluginID: pluginID, Origin: "local", Generation: "gen-1",
		SurfaceID: pageSID, SlotID: "page", SlotKind: pluginapi.UISlotPage,
		UISlot: uischema.SlotPage, Entry: "ui/PageView.tsx", Title: "Page",
	}

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal)
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ctrl.Render(sidebarSpec, true)
			ctrl.Render(pageSpec, true)
		})
	}, 640, 320)
	defer tt.Close()

	waitUntil := func(desc string, pred func() bool) {
		t.Helper()
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		deadline := time.After(2 * time.Second)
		for {
			tt.Frame()
			if pred() {
				return
			}
			select {
			case <-tick.C:
			case <-deadline:
				t.Fatalf("timed out waiting for %s; texts=%q", desc, tt.Texts())
			}
		}
	}

	// 1. 等待初始 gen 1 完成双表面 eagerMount。
	waitUntil("gen 1 mounts", func() bool {
		_, g1, _, _, ok1 := ctrl.SurfaceIdentity(sidebarSID)
		_, g2, _, _, ok2 := ctrl.SurfaceIdentity(pageSID)
		return ok1 && ok2 && g1 == "inst:"+pluginID+":1" && g2 == "inst:"+pluginID+":1"
	})

	// 2. 子进程换代至 gen 2 并触发 ResetInstance(pid, 1)；侧栏首点即须自动重挂双表面并将 pr.selected 送达右栏。
	curGen.Store(2)
	ctrl.ResetInstance(pluginID, 1)
	if err := tt.Click("SelectPR"); err != nil {
		t.Fatalf("click SelectPR: %v", err)
	}
	waitUntil("sibling page receives pr.selected on gen 2", func() bool {
		return tt.HasText("sb:ok:inst:"+pluginID+":2") && tt.HasText("page:pr-42")
	})

	// 3. 模拟竞态窗口：进程已换代至 gen 3 但尚未触发 ResetInstance，首次 RPC 收到 process_exited 后须自动清零旧身份，下次点击立即自愈。
	curGen.Store(3)
	if err := tt.Click("PingPage"); err != nil {
		t.Fatalf("click PingPage (stale gen 2): %v", err)
	}
	waitUntil("stale rpc error clears identity", func() bool {
		_, gotGen, _, _, _ := ctrl.SurfaceIdentity(pageSID)
		return tt.HasText("rpc:err") && gotGen == ""
	})
	if err := tt.Click("PingPage"); err != nil {
		t.Fatalf("click PingPage (self-heal to gen 3): %v", err)
	}
	waitUntil("self-heal remounts to gen 3", func() bool {
		return tt.HasText("rpc:ok:inst:" + pluginID + ":3")
	})
}

func TestControllerBaseCtxCancelsBackgroundActionsAndAssets(t *testing.T) {
	baseCtx, baseCancel := context.WithCancel(context.Background())
	openStarted := make(chan struct{})
	openCanceled := make(chan struct{})

	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			BaseCtx: func() context.Context { return baseCtx },
		},
		Interaction: InteractionHost{
			OpenURL: func(ctx context.Context, _, _, _ string, _ uint64, _, _ string, _ bool) error {
				close(openStarted)
				<-ctx.Done()
				close(openCanceled)
				return ctx.Err()
			},
		},
	})
	defer ctrl.Close()

	// openMarkdownLink 派生的后台协程必须绑定宿主 BaseCtx，宿主退出时立即取消而非干等 3s 超时。
	openMarkdownLink(&ctrl.host, nil, "https://example.com/doc")
	select {
	case <-openStarted:
	case <-time.After(time.Second):
		t.Fatal("等待 openMarkdownLink 触发 OpenURL 超时")
	}

	baseCancel()
	select {
	case <-openCanceled:
	case <-time.After(time.Second):
		t.Fatal("取消宿主 BaseCtx 后 openMarkdownLink 后台协程上下文未立即取消")
	}
	if ctrl.baseCtx.Err() == nil {
		t.Fatal("取消宿主 BaseCtx 后 Controller.baseCtx 必须同步取消")
	}

	// 已取消的生命周期上下文下，图片解码器应直接短路不再派发后台工作。
	if bmp, ok := ctrl.assetImages.resolve(&ctrl.host, ctrl.baseCtx, "ext.demo", "assets/demo.png", 256); ok || bmp != nil {
		t.Fatalf("已取消 lifeCtx 下图片解析应直接短路返回 (nil, false)，got=(%v, %v)", bmp, ok)
	}
}
