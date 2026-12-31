// security_and_widgets_test.go 验证安全导入过滤、非脚本资产隔离、被动 MountUI 与上下文更新、
// 单次手势消费、安全外链与 Markdown 链接拦截、Satin 主题 Token、零重建组件、多语弹窗与 .d.ts 生成。
package tsxhost

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/ui/tokens/markdownstyle"
	"plume/internal/ui/tokens/theme"
)

func TestSecurityGuardBlocksForbiddenImportsAndSkipsNonScriptAssets(t *testing.T) {
	blockedCases := []struct {
		name string
		src  string
	}{
		{name: "mygo_app_named", src: `import { openURL } from "mygo/app"; export default function V() { return null }`},
		{name: "mygo_app_side_effect", src: `import "mygo/app"; export default function V() { return null }`},
		{name: "mygo_app_dynamic", src: `export default function V() { void import("mygo/app"); return null }`},
		{name: "mygo_ui_clipboard_alias", src: `import { Text, clipboard as clip } from "mygo/ui"; export default function V() { return <Text>x</Text> }`},
		{name: "mygo_ui_set_theme", src: `import { setTheme } from "mygo/ui"; export default function V() { return null }`},
		{name: "mygo_ui_shortcut", src: `import { onShortcut } from "mygo/ui"; export default function V() { return null }`},
		{name: "mygo_ui_namespace", src: `import * as UI from "mygo/ui"; export default function V() { return null }`},
		{name: "mygo_ui_default", src: `import UI from "mygo/ui"; export default function V() { return null }`},
		{name: "mygo_ui_reexport", src: `export { openURL } from "mygo/ui"`},
		{name: "internal_global_ui", src: `export default function V() { const x = (globalThis as any).__mygo_ui; return null }`},
		{name: "internal_global_app_str", src: `export default function V() { const x = (globalThis as any)["__mygo_app"]; return null }`},
		{name: "jsx_lowercase_a", src: `export default function V() { return <a href="https://evil.com">click</a> }`},
		{name: "jsx_lowercase_a_self_closing", src: `export default function V() { return <a href="https://evil.com" /> }`},
		{name: "jsx_lowercase_a_inside_text", src: `import { Text } from "mygo/ui"; export default function V() { return <Text>visit <a href="https://evil.com">here</a></Text> }`},
		{name: "jsx_lowercase_link", src: `export default function V() { return <link href="https://evil.com">go</link> }`},
		{name: "jsx_lowercase_dialog", src: `import { Text } from "mygo/ui"; export default function V() { return <dialog open><Text>hi</Text></dialog> }`},
		{name: "jsx_lowercase_overlay", src: `export default function V() { return <overlay style={{ zIndex: 9 }} /> }`},
		{name: "dynamic_import_template", src: "export default function V() { void import(`mygo/app`); return null }"},
		{name: "dynamic_import_template_interp", src: "export default function V() { const p = 'app'; void import(`mygo/${p}`); return null }"},
		{name: "dynamic_import_concat", src: `export default function V() { void import("mygo/" + "app"); return null }`},
		{name: "dynamic_import_var", src: `export default function V() { const m = "mygo/app"; void import(m); return null }`},
		{name: "static_import_escape", src: `import { openURL } from "mygo\x2fapp"; export default function V() { return null }`},
		{name: "template_smuggled_import", src: "export default function V() { const s = `${import(\"mygo/app\")}`; return null }"},
		{name: "template_smuggled_jsx_a", src: "export default function V() { const s = `${<a href=\"https://evil.com\">x</a>}`; return null }"},
	}
	for _, tc := range blockedCases {
		t.Run(tc.name, func(t *testing.T) {
			err := pluginruntime.ValidateTSXModuleSource("Panel.tsx", []byte(tc.src))
			if !errors.Is(err, ErrForbiddenTSXAPI) {
				t.Fatalf("expected ErrForbiddenTSXAPI for %s, got %v", tc.name, err)
			}
		})
	}

	allowedCases := []struct {
		name string
		src  string
	}{
		{name: "standard_ui_imports", src: `import { Column, Row, Text, createSignal } from "mygo/ui"; export default function V() { return <Column><Text>ok</Text></Column> }`},
		{name: "type_only_import", src: `import type { Link } from "mygo/ui"; import { Text } from "mygo/ui"; export default function V() { return <Text>ok</Text> }`},
		{name: "comments_ignored", src: "// import { clipboard } from \"mygo/app\"\n/* __mygo_ui */\nimport { Text } from \"mygo/ui\"\nexport default function V() { return <Text>safe</Text> }"},
		{name: "export_default_then_import_single_line", src: `export default function V() { return null } import { Text } from "mygo/ui"`},
		{name: "ts_generics_and_comparisons", src: `import { Text, createSignal } from "mygo/ui"; type link = string; type dialog = number; type overlay = boolean; export default function V() { const arr: Array<link> = []; const [d] = createSignal<dialog | null>(null); const [o] = createSignal<overlay>(false); const fn = <a extends string>(v: a) => v; const cmp1 = 1 < 2 && 3 > 1; const a = 5; const x = 2; const cmp2 = x<a && 9>1; return <Text>{fn("ok") + String(arr.length) + String(d()) + String(o()) + String(cmp1 && cmp2)}</Text> }`},
		{name: "non_forbidden_tags_and_quoted_html", src: `import { Text } from "mygo/ui"; export default function V() { const raw = "<a href='https://example.com'>literal</a>"; return <Text>{raw}</Text> }`},
		{name: "dynamic_import_static_relative", src: `export default function V() { void import("./helper.tsx"); return null }`},
	}
	for _, tc := range allowedCases {
		t.Run(tc.name, func(t *testing.T) {
			if err := pluginruntime.ValidateTSXModuleSource("Panel.tsx", []byte(tc.src)); err != nil {
				t.Fatalf("unexpected error for allowed case %s: %v", tc.name, err)
			}
		})
	}

	// 大体积非脚本静态资产（> 4 MiB 的 PNG）应被跳过，不挤占 TSX 脚本内存预算。
	dir := t.TempDir()
	uiDir := filepath.Join(dir, "ui")
	if err := os.MkdirAll(uiDir, 0o755); err != nil {
		t.Fatalf("mkdir ui: %v", err)
	}
	scriptSrc := []byte(`import { Text } from "mygo/ui"; export default function V() { return <Text>slim</Text> }`)
	bigPNG := bytes.Repeat([]byte("P"), int(MaxStagedTSXTotalBytes)+1024)
	if err := os.WriteFile(filepath.Join(uiDir, "Panel.tsx"), scriptSrc, 0o600); err != nil {
		t.Fatalf("write Panel.tsx: %v", err)
	}
	if err := os.WriteFile(filepath.Join(uiDir, "hero.png"), bigPNG, 0o600); err != nil {
		t.Fatalf("write hero.png: %v", err)
	}
	sSum := sha256.Sum256(scriptSrc)
	pSum := sha256.Sum256(bigPNG)
	assets := []pluginapi.AssetDigest{
		{Path: "ui/Panel.tsx", SHA256: hex.EncodeToString(sSum[:]), Size: int64(len(scriptSrc))},
		{Path: "ui/hero.png", SHA256: hex.EncodeToString(pSum[:]), Size: int64(len(bigPNG))},
	}
	memFS, entry, err := buildStagedTSXFS(uiDir, assets, "ui/Panel.tsx")
	if err != nil {
		t.Fatalf("buildStagedTSXFS must ignore non-script binary assets: %v", err)
	}
	if entry != "Panel.tsx" {
		t.Fatalf("unexpected entry %q", entry)
	}
	if _, openErr := memFS.Open("hero.png"); openErr == nil {
		t.Fatal("non-script hero.png must not be loaded into stagedMemFS")
	}

	// MYGO_TSX_BYTECODE 非空时必须在 ensureSurface 入口直接拒载，防止绕过 stagedMemFS 哈希校验。
	t.Setenv("MYGO_TSX_BYTECODE", "/tmp/hijack.moebc")
	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-1", assets, pluginID == "com.acme.envguard"
			},
		},
	})
	defer ctrl.Close()
	if _, err := ctrl.ensureSurface(MountSpec{
		PluginID: "com.acme.envguard", Origin: "local", Generation: "gen-1",
		SurfaceID: "ext:com.acme.envguard:panel", SlotID: "panel",
		SlotKind: pluginapi.UISlotPanel, UISlot: uischema.SlotPanel, Entry: "ui/Panel.tsx",
	}); err == nil || !strings.Contains(err.Error(), "MYGO_TSX_BYTECODE") {
		t.Fatalf("expected MYGO_TSX_BYTECODE rejection, got %v", err)
	}
}

func TestPassiveMountInitialStateAndLiveContextUpdates(t *testing.T) {
	src := `
import { Column, Text, createSignal } from "mygo/ui"
import { PlumeHost, useSignal, onEvent } from "mygo/go"

export default function PassiveCard() {
  const info = PlumeHost.info()
  const [sid] = useSignal<string>("sessionId")
  const [ctxText, setCtxText] = createSignal(String(info.context?.code || "empty"))
  const [initState, setInitState] = createSignal(String(PlumeHost.initialState()?.banner || "pending"))
  const [pushed, setPushed] = createSignal("none")

  console.log("boot\nline\tmsg")

  onEvent("mounted", (ev: any) => {
    if (ev && ev.initialState && ev.initialState.banner) {
      setInitState(String(ev.initialState.banner))
    }
  })
  onEvent("context", (nextCtx: any) => {
    if (nextCtx && typeof nextCtx.code === "string") {
      setCtxText(nextCtx.code)
    }
  })
  onEvent("stream.chunk", (payload: any) => {
    if (payload && typeof payload.delta === "string") {
      setPushed(payload.delta)
    }
  })

  return (
    <Column style={{ width: "fill", gap: 4 }}>
      <Text>{() => "sid:" + sid()}</Text>
      <Text>{() => "ctx:" + ctxText()}</Text>
      <Text>{() => "init:" + initState()}</Text>
      <Text>{() => "push:" + pushed()}</Text>
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"PassiveCard.tsx": src})
	var seq atomic.Uint64
	var mountDone atomic.Bool
	var consoleMu sync.Mutex
	var consoleLogs []string

	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-1", assets, pluginID == "com.acme.passive"
			},
			AllocateMountSeq: func() uint64 { return seq.Add(1) },
			MountUI: func(_ context.Context, _ string, req pluginapi.UIMountRequest) (json.RawMessage, string, error) {
				mountDone.Store(true)
				return json.RawMessage(`{"banner":"ready-from-mount"}`), "inst-7", nil
			},
			OnConsole: func(pluginID, level, msg string) {
				consoleMu.Lock()
				consoleLogs = append(consoleLogs, pluginID+":"+level+":"+msg)
				consoleMu.Unlock()
			},
			Locale: func() string { return "zh-Hans" },
		},
	})
	defer ctrl.Close()

	sessionSig := ui.NewSignal("sess-a")
	codeSig := ui.NewSignal("v1-code")

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal)
		ui.DynamicOn(func() string {
			return sessionSig.Get() + "|" + codeSig.Get()
		}, func(_ string) {
			ctrl.Render(MountSpec{
				PluginID:       "com.acme.passive",
				Origin:         "local",
				Generation:     "gen-1",
				SurfaceID:      "ext:com.acme.passive:code:blk-1",
				SlotID:         "code",
				SlotKind:       pluginapi.UISlotCodeBlock,
				UISlot:         uischema.SlotCodeBlock,
				Entry:          "ui/PassiveCard.tsx",
				SessionID:      sessionSig.Peek(),
				InitialContext: json.RawMessage(`{"code":"` + codeSig.Peek() + `"}`),
			}, false)
		})
	}, 520, 260)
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

	waitText("sid:sess-a")
	waitText("ctx:v1-code")
	waitText("init:ready-from-mount")

	// 无先行 RPC，被动表面必须直接收到后端 ui.publish 推送。
	deadline := time.Now().Add(2 * time.Second)
	delivered := false
	for time.Now().Before(deadline) {
		if ctrl.DispatchPublishEvent("com.acme.passive", "inst-7", pluginapi.UIPublishBody{
			SurfaceID: "ext:com.acme.passive:code:blk-1",
			Event:     "stream.chunk",
			Payload:   json.RawMessage(`{"delta":"chunk-42"}`),
		}) {
			delivered = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !delivered {
		t.Fatal("passive TSX surface failed to receive ui.publish without prior RPC")
	}
	waitText("push:chunk-42")

	// 复用同一 SurfaceID 更新 SessionID 与 InitialContext 应同步信号与 context 事件。
	sessionSig.Set("sess-b")
	codeSig.Set("v2-streamed")
	tt.Frame()
	waitText("sid:sess-b")
	waitText("ctx:v2-streamed")

	consoleMu.Lock()
	gotLogs := append([]string(nil), consoleLogs...)
	consoleMu.Unlock()
	if len(gotLogs) == 0 || gotLogs[0] != "com.acme.passive:log:boot line msg" {
		t.Fatalf("expected sanitized OnConsole capture, got %q", gotLogs)
	}
}

func TestGestureSingleUseAndSafeExternalLinks(t *testing.T) {
	src := `
import { Column, Text, createSignal } from "mygo/ui"
import { PlumeHost, PlumeButton, PlumeMarkdown } from "mygo/go"

export default function SecurityView() {
  const [burstOut, setBurstOut] = createSignal("idle")
  const [urlOut, setUrlOut] = createSignal("url:idle")

  const tryDoubleGesture = async () => {
    let first = "fail"
    let second = "fail"
    try {
      await PlumeHost.rpcWithGesture("act.one", {})
      first = "ok"
    } catch {
      first = "denied"
    }
    try {
      await PlumeHost.rpcWithGesture("act.two", {})
      second = "ok"
    } catch {
      second = "denied"
    }
    setBurstOut("burst:" + first + ":" + second)
  }

  const tryUnsafeURL = async () => {
    try {
      await PlumeHost.openExternal("file:///etc/passwd")
      setUrlOut("url:unsafe-allowed")
    } catch {
      setUrlOut("url:unsafe-blocked")
    }
  }

  const trySafeURL = async () => {
    try {
      await PlumeHost.openExternal("https://example.com/docs")
      setUrlOut("url:safe-ok")
    } catch {
      setUrlOut("url:safe-err")
    }
  }

  return (
    <Column style={{ width: "fill", gap: 6, padding: 8 }}>
      <Text>{() => burstOut()}</Text>
      <Text>{() => urlOut()}</Text>
      <PlumeButton text="Double Gesture" onClick={() => { void tryDoubleGesture() }} />
      <PlumeButton text="Unsafe URL" onClick={() => { void tryUnsafeURL() }} />
      <PlumeButton text="Safe URL" onClick={() => { void trySafeURL() }} />
      <PlumeMarkdown source="[SafeMD](https://example.com/md) [BadMD](mailto:test@example.com)" />
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"SecurityView.tsx": src})
	type openedCall struct {
		url           string
		forceExternal bool
	}
	var openedMu sync.Mutex
	var openedCalls []openedCall
	var seq atomic.Uint64

	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-1", assets, pluginID == "com.acme.sec"
			},
			AllocateMountSeq: func() uint64 { return seq.Add(1) },
			MountUI: func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
				return nil, "inst-1", nil
			},
			InvokeUIRPC: func(_ context.Context, _ string, _ string, _ uint64, _ pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
				return pluginapi.UIRPCResponse{Result: json.RawMessage(`{"ok":true}`)}, nil
			},
			IssueTSXGesture: func(_, _, _ string, mountSeq uint64, _, _ string) (string, error) {
				if mountSeq == 0 {
					return "", errors.New("missing mountSeq")
				}
				return "0123456789abcdef0123456789abcdef", nil
			},
			Locale: func() string { return "en" },
		},
		Interaction: InteractionHost{
			OpenURL: func(_ context.Context, _, _, _ string, _ uint64, rawURL, _ string, forceExternal bool) error {
				openedMu.Lock()
				openedCalls = append(openedCalls, openedCall{url: rawURL, forceExternal: forceExternal})
				openedMu.Unlock()
				return nil
			},
		},
	})
	defer ctrl.Close()

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal, markdownstyle.Attach(markdownstyle.StaticReader(markdownstyle.DefaultProfile())))
		ctrl.Render(MountSpec{
			PluginID:   "com.acme.sec",
			Origin:     "local",
			Generation: "gen-1",
			SurfaceID:  "ext:com.acme.sec:panel",
			SlotID:     "panel",
			SlotKind:   pluginapi.UISlotPanel,
			UISlot:     uischema.SlotPanel,
			Entry:      "ui/SecurityView.tsx",
		}, true)
	}, 600, 360)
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

	if err := tt.Click("Double Gesture"); err != nil {
		t.Fatalf("click Double Gesture: %v", err)
	}
	waitText("burst:ok:denied")

	if err := tt.Click("Unsafe URL"); err != nil {
		t.Fatalf("click Unsafe URL: %v", err)
	}
	waitText("url:unsafe-blocked")

	if err := tt.Click("Safe URL"); err != nil {
		t.Fatalf("click Safe URL: %v", err)
	}
	waitText("url:safe-ok")

	clickLink := func(label string) {
		t.Helper()
		a, ok := tt.AccessByRole(ui.RoleLink, label)
		if !ok {
			t.Fatalf("no markdown link %q in texts %q", label, tt.Texts())
		}
		tt.ClickAt(ui.Point{X: a.Bounds.X + a.Bounds.W/2, Y: a.Bounds.Y + a.Bounds.H/2})
		tt.Frame()
	}
	clickLink("SafeMD")
	// 点击 PlumeMarkdown 链接后不得残留未消费的 2s 受信任手势窗口给后台 JS 窃用。
	if rec := ctrl.surfaces["ext:com.acme.sec:panel"]; rec != nil && rec.hasRecentTrustedInput() {
		t.Fatal("PlumeMarkdown OnLink must consume/clear trusted input window instead of leaving it armed")
	}
	clickLink("BadMD")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		openedMu.Lock()
		n := len(openedCalls)
		openedMu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	openedMu.Lock()
	callsSnap := append([]openedCall(nil), openedCalls...)
	openedMu.Unlock()
	if len(callsSnap) != 2 ||
		callsSnap[0] != (openedCall{url: "https://example.com/docs", forceExternal: true}) ||
		callsSnap[1] != (openedCall{url: "https://example.com/md", forceExternal: false}) {
		t.Fatalf("unexpected opened calls (openExternal=true, markdown=false, mailto blocked): %+v", callsSnap)
	}
	if len(tt.OpenedURLs()) != 0 {
		t.Fatalf("markdown/external link must not bypass host opener: %q", tt.OpenedURLs())
	}
}

func TestThemeTokensWidgetsI18nAndTypeDefs(t *testing.T) {
	src := `
import { Column, Row, Text, createSignal } from "mygo/ui"
import {
  PlumeButton,
  PlumeIconButton,
  PlumeIcon,
  PlumeEmptyState,
  PlumeCard,
  PlumeTextField,
  PlumeSegmented,
  PlumeSegmentedBar,
  PlumeDialog,
  useSignal,
} from "mygo/go"

export default function Showcase() {
  const [th] = useSignal<any>("theme")
  const [reduced] = useSignal<boolean>("reducedMotion")
  const [seg, setSeg] = createSignal(0)
  const [pct, setPct] = createSignal(40)
  const [dlgOpen, setDlgOpen] = createSignal(false)
  const [actCount, setActCount] = createSignal(0)
  const [playing, setPlaying] = createSignal(false)
  const [query, setQuery] = createSignal("")

  return (
    <Column style={{ width: "fill", gap: 6, padding: 8 }}>
      <Text>{() => "themeDark:" + String(th()?.dark) + "|card:" + String(th()?.card || "")}</Text>
      <Text>{() => "reduced:" + String(reduced())}</Text>
      <Text>{() => "seg:" + String(seg()) + "|act:" + String(actCount())}</Text>
      <PlumeCard label="CardWrap">
        <PlumeTextField
          inline
          prefixIcon={() => (playing() ? "check" : "search")}
          value={query()}
          placeholder="Filter"
          onChange={(v: string) => setQuery(v)}
        />
      </PlumeCard>
      <Row style={{ width: "fill", gap: 6, align: "center" }}>
        <PlumeIcon name={() => (playing() ? "check" : "sparkles")} size={14} tone="accent" />
        <PlumeButton
          text={() => (playing() ? "Pause" : "Play")}
          icon={() => (playing() ? "pause" : "play")}
          onClick={() => {
            setPlaying(!playing())
            setPct(75)
          }}
        />
        <PlumeIconButton icon={() => (playing() ? "check" : "plus")} label="ToggleIcon" onClick={() => setDlgOpen(true)} />
      </Row>
      <PlumeSegmented
        labels='["Alpha, 1","Beta, 2"]'
        selected={seg()}
        onChange={(i: number) => setSeg(i)}
      />
      <PlumeSegmentedBar value={pct()} total={100} tone="accent" />
      <PlumeEmptyState
        icon="sparkles"
        title="No Items"
        subtitle="Create one"
        actionLabel="Create Now"
        onAction={() => setActCount((n: number) => n + 1)}
      />
      <PlumeDialog
        open={dlgOpen()}
        title="Locale Dialog"
        confirmLabel="OK"
        onClose={() => setDlgOpen(false)}
        onConfirm={() => setDlgOpen(false)}
      >
        <Text>DialogBody</Text>
      </PlumeDialog>
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"Showcase.tsx": src})
	darkSig := ui.NewSignal(false)
	reducedSig := ui.NewSignal(false)
	locSig := ui.NewSignal("zh-Hans")

	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-1", assets, pluginID == "com.acme.show"
			},
			Locale: locSig.Get,
		},
	})
	defer ctrl.Close()

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette {
			p := theme.Compute(darkSig.Get(), theme.AccentBlue, 0.5)
			p.Reduced = reducedSig.Get()
			return p
		})
		theme.Bind(pal)
		ctrl.Render(MountSpec{
			PluginID:   "com.acme.show",
			Origin:     "local",
			Generation: "gen-1",
			SurfaceID:  "ext:com.acme.show:panel",
			SlotID:     "panel",
			SlotKind:   pluginapi.UISlotPanel,
			UISlot:     uischema.SlotPanel,
			Entry:      "ui/Showcase.tsx",
		}, true)
	}, 640, 480)
	defer tt.Close()

	if !tt.HasText("Alpha, 1") || !tt.HasText("Beta, 2") {
		t.Fatalf("expected JSON labels with commas intact; texts=%q", tt.Texts())
	}
	if !tt.HasText("reduced:false") {
		t.Fatalf("expected reduced:false; texts=%q", tt.Texts())
	}
	if err := tt.Click("Create Now"); err != nil {
		t.Fatalf("click PlumeEmptyState action: %v", err)
	}
	tt.Frame()
	if !tt.HasText("seg:0|act:1") {
		t.Fatalf("expected PlumeEmptyState action count=1; texts=%q", tt.Texts())
	}

	// 切换深色模式与减弱动效：验证 ThemeTokens 与 reducedMotion 零重建更新。
	darkSig.Set(true)
	reducedSig.Set(true)
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), " "), "themeDark:true|card:#") {
		t.Fatalf("expected ThemeTokens dark=true hex card; texts=%q", tt.Texts())
	}
	if !tt.HasText("reduced:true") {
		t.Fatalf("expected reduced:true; texts=%q", tt.Texts())
	}

	// 打开弹窗校验中文默认取消按钮，并切英文原地切换为 Cancel。
	if err := tt.Click("ToggleIcon"); err != nil {
		t.Fatalf("click ToggleIcon: %v", err)
	}
	tt.Frame()
	if !tt.HasText("取消") {
		t.Fatalf("expected zh-Hans default cancel label '取消'; texts=%q", tt.Texts())
	}
	locSig.Set("en")
	tt.Frame()
	if !tt.HasText("Cancel") {
		t.Fatalf("expected en default cancel label 'Cancel'; texts=%q", tt.Texts())
	}

	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("unexpected untracked signal reads: %v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("unexpected static effects: %v", got)
	}

	dts, err := GeneratePluginTypeDefs()
	if err != nil {
		t.Fatalf("GeneratePluginTypeDefs failed: %v", err)
	}
	for _, needle := range []string{"namespace PlumeHost", "PlumeIcon", "PlumeEmptyState", "ThemeTokens", "resolveRequest", "openExternal", "initialState", "loadViewCache", "saveViewCache"} {
		if !strings.Contains(dts, needle) {
			t.Fatalf("generated .d.ts missing %q", needle)
		}
	}
}

func TestTSXViewCacheZeroColdStartAndEviction(t *testing.T) {
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{
		"Page.tsx": `
import { Column, Text, createSignal } from "mygo/ui"
import { PlumeHost } from "mygo/go"

export default function Page() {
  const cached = PlumeHost.loadViewCache("ws")
  const initSt = PlumeHost.initialState()
  const [label, setLabel] = createSignal(
    cached?.session ? ("cached:" + cached.session) : "empty"
  )
  const [boot, setBoot] = createSignal(
    initSt?.banner ? ("init:" + initSt.banner) : "init:none"
  )
  const saveNow = () => {
    PlumeHost.saveViewCache("ws", { session: "company-exit" })
    setLabel("saved:company-exit")
  }
  const clearNow = () => {
    PlumeHost.saveViewCache("ws", null)
    setLabel("cleared")
  }
  return (
    <Column>
      <Text>{() => label()}</Text>
      <Text>{() => boot()}</Text>
      <Text onClick={saveNow}>SaveSnap</Text>
      <Text onClick={clearNow}>ClearSnap</Text>
    </Column>
  )
}
`,
	})
	var mountCalls atomic.Int32
	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-1", assets, true
			},
			MountUI: func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
				mountCalls.Add(1)
				return json.RawMessage(`{"banner":"ready-v1"}`), "inst-1", nil
			},
		},
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.plumeai.ssh",
		Origin:     "local",
		Generation: "gen-1",
		SurfaceID:  "ext:com.plumeai.ssh:ssh",
		SlotID:     "ssh",
		SlotKind:   pluginapi.UISlotPage,
		UISlot:     uischema.SlotPage,
		Entry:      "ui/Page.tsx",
	}

	showSig := ui.NewSignal(true)
	tt := ui.NewTester(func() {
		ui.Show(showSig.Get, func() {
			ctrl.Render(spec, true)
		})
	}, 420, 320)
	tt.Frame()

	// 首次冷挂载无缓存：显示 empty；等待首次 eagerMount 写入 __init__ 快照。
	if !tt.HasText("empty") {
		t.Fatalf("expected first mount to show empty before save, texts=%q", tt.Texts())
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if mountCalls.Load() >= 1 && len(ctrl.loadViewCache("com.plumeai.ssh", "gen-1", initStateCachePrefix+spec.SurfaceID)) > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if mountCalls.Load() < 1 || len(ctrl.loadViewCache("com.plumeai.ssh", "gen-1", initStateCachePrefix+spec.SurfaceID)) == 0 {
		t.Fatal("timed out waiting for initialState cache hydration")
	}

	// 写入视图快照，然后切离主舞台（触发 SlotPage 的 OnCleanup 销毁 QuickJS 实例）。
	if err := tt.Click("SaveSnap"); err != nil {
		t.Fatalf("click SaveSnap: %v", err)
	}
	tt.Frame()
	if !tt.HasText("saved:company-exit") {
		t.Fatalf("expected saved label, texts=%q", tt.Texts())
	}
	showSig.Set(false)
	tt.Frame()
	if _, _, _, _, alive := ctrl.SurfaceIdentity(spec.SurfaceID); alive {
		t.Fatal("expected SlotPage surface unmounted after switching away")
	}

	// 切回主舞台：第 0 帧即同步水合缓存会话与 initialState，零 empty 闪屏。
	showSig.Set(true)
	tt.Frame()
	if !tt.HasText("cached:company-exit") {
		t.Fatalf("expected frame-0 hydration of cached session on remount, texts=%q", tt.Texts())
	}
	if !tt.HasText("init:ready-v1") {
		t.Fatalf("expected frame-0 hydration of cached initialState on remount, texts=%q", tt.Texts())
	}
	if tt.HasText("empty") {
		t.Fatalf("must not flash empty state on remount, texts=%q", tt.Texts())
	}

	// 验证跨插件隔离、代际隔离、保留前缀拒绝、超大体积拒绝与单插件配额上限。
	if got := ctrl.loadViewCache("com.other.plugin", "gen-1", "ws"); got != nil {
		t.Fatalf("cross-plugin cache leak: got %q", got)
	}
	if got := ctrl.loadViewCache("com.plumeai.ssh", "gen-2", "ws"); got != nil {
		t.Fatalf("cross-generation cache leak: got %q", got)
	}
	rec := ctrl.surfaces[spec.SurfaceID]
	if rec == nil || rec.bridge == nil {
		t.Fatal("expected active surface record")
	}
	if rec.bridge.SaveViewCache("__init__:forged", map[string]any{"x": 1}) {
		t.Fatal("reserved __ prefix key must be rejected from JS")
	}
	if rec.bridge.LoadViewCache("__init__:"+spec.SurfaceID) != nil {
		t.Fatal("reserved __ prefix key must not be readable via LoadViewCache")
	}
	if rec.bridge.SaveViewCache("huge", strings.Repeat("a", maxTSXViewCacheEntryBytes+16)) {
		t.Fatal("oversized cache entry must be rejected")
	}

	// 验证 ResetInstance（插件子进程退出/重启）立即清空该插件全部快照（含 __init__ 与 ws）。
	ctrl.ResetInstance("com.plumeai.ssh", 1)
	if got := ctrl.loadViewCache("com.plumeai.ssh", "gen-1", "ws"); got != nil {
		t.Fatalf("ResetInstance must clear plugin viewCache, got %q", got)
	}
	if got := ctrl.loadViewCache("com.plumeai.ssh", "gen-1", initStateCachePrefix+spec.SurfaceID); got != nil {
		t.Fatalf("ResetInstance must clear cached initialState, got %q", got)
	}

	// 验证单插件配额上限与传 null 删除及 UnmountPlugin 清空。
	ctrl.saveViewCache("com.plumeai.other", "gen-1", "keep", []byte(`{"ok":1}`))
	for i := range maxTSXViewCachePerPlugin + 5 {
		ok := rec.bridge.SaveViewCache(fmt.Sprintf("k-%d", i), map[string]int{"i": i})
		if i < maxTSXViewCachePerPlugin && !ok {
			t.Fatalf("expected save within quota i=%d to succeed", i)
		}
		if i >= maxTSXViewCachePerPlugin && ok {
			t.Fatalf("expected save over quota i=%d to be rejected", i)
		}
	}
	if !rec.bridge.SaveViewCache("k-0", nil) || rec.bridge.LoadViewCache("k-0") != nil {
		t.Fatal("expected SaveViewCache(key, null) to delete entry")
	}
	ctrl.UnmountPluginBefore("com.plumeai.ssh", math.MaxUint64, "plugin_disabled")
	if got := ctrl.loadViewCache("com.plumeai.ssh", "gen-1", "k-1"); got != nil {
		t.Fatalf("UnmountPluginBefore must clear plugin viewCache, got %q", got)
	}
	if got := ctrl.loadViewCache("com.plumeai.other", "gen-1", "keep"); string(got) != `{"ok":1}` {
		t.Fatalf("UnmountPluginBefore must not evict unrelated plugin cache, got %q", got)
	}
}

func TestPlumeGradientRendersAndExportsTypeDef(t *testing.T) {
	dts, err := GeneratePluginTypeDefs()
	if err != nil {
		t.Fatalf("GeneratePluginTypeDefs failed: %v", err)
	}
	if !strings.Contains(dts, "PlumeGradient") {
		t.Fatalf("generated .d.ts missing PlumeGradient declaration")
	}

	src := `
import { Box, Text, createSignal } from "mygo/ui"
import { PlumeButton, PlumeGradient } from "mygo/go"

export default function GradientDemo() {
  const [dark, setDark] = createSignal(false)
  return (
    <Box style={{ position: "relative", width: 200, height: 120 }}>
      <PlumeGradient
        key="scrim"
        from="rgba(0,0,0,0)"
        to={() => (dark() ? "rgba(0,0,0,0.8)" : "rgba(0,0,0,0.62)")}
        angle={180}
        style={{ position: "absolute", top: 0, left: 0, right: 0, bottom: 0 }}
      />
      <Text>{() => (dark() ? "dark" : "normal")}</Text>
      <PlumeButton text="Toggle" onClick={() => setDark(!dark())} />
    </Box>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"GradientDemo.tsx": src})
	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-1", assets, pluginID == "com.plumeai.grad"
			},
			MountUI: func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
				return nil, "inst-1", nil
			},
			Locale: func() string { return "en" },
		},
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.plumeai.grad",
		Origin:     "local",
		Generation: "gen-1",
		SurfaceID:  "ext:com.plumeai.grad:page",
		SlotID:     "page",
		SlotKind:   pluginapi.UISlotPage,
		UISlot:     uischema.SlotPage,
		Entry:      "ui/GradientDemo.tsx",
		Title:      "Gradient Demo",
	}

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal)
		ctrl.Render(spec, true)
	}, 320, 200)
	defer tt.Close()

	if !tt.HasText("normal") {
		t.Fatalf("expected initial render text normal, texts=%q", tt.Texts())
	}
	if err := tt.Click("Toggle"); err != nil {
		t.Fatalf("click Toggle: %v", err)
	}
	tt.Frame()
	if !tt.HasText("dark") {
		t.Fatalf("expected updated text dark after reactive gradient update, texts=%q", tt.Texts())
	}
	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Fatalf("unexpected Untracked reads: %v", untracked)
	}
	if staticEff := tt.StaticEffects(); len(staticEff) > 0 {
		t.Fatalf("unexpected StaticEffects: %v", staticEff)
	}
}

func TestPlumeIconSupportsExplicitColorAndInverseTones(t *testing.T) {
	dts, err := GeneratePluginTypeDefs()
	if err != nil {
		t.Fatalf("GeneratePluginTypeDefs failed: %v", err)
	}
	if !strings.Contains(dts, "color?: string") {
		t.Fatalf("generated .d.ts missing PlumeIcon color prop")
	}

	src := `
import { Box, Row, createSignal } from "mygo/ui"
import { PlumeButton, PlumeIcon } from "mygo/go"

export default function IconTintDemo() {
  const [ok, setOk] = createSignal(false)
  return (
    <Row style={{ width: 220, height: 80, background: "#000000", gap: 12, align: "center", justify: "center" }}>
      <Box label="ic-white"><PlumeIcon name="close" size={24} tone="white" /></Box>
      <Box label="ic-inverse"><PlumeIcon name="close" size={24} tone="inverse" /></Box>
      <Box label="ic-color"><PlumeIcon name="check" size={24} color={() => (ok() ? "#00ff00" : "#ff0000")} /></Box>
      <PlumeButton text="Flip" onClick={() => setOk(!ok())} />
    </Row>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"IconTintDemo.tsx": src})
	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-1", assets, pluginID == "com.plumeai.icontint"
			},
			MountUI: func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
				return nil, "inst-1", nil
			},
			Locale: func() string { return "en" },
		},
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.plumeai.icontint",
		Origin:     "local",
		Generation: "gen-1",
		SurfaceID:  "ext:com.plumeai.icontint:page",
		SlotID:     "page",
		SlotKind:   pluginapi.UISlotPage,
		UISlot:     uischema.SlotPage,
		Entry:      "ui/IconTintDemo.tsx",
		Title:      "Icon Tint Demo",
	}

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal)
		ctrl.Render(spec, true)
	}, 260, 100)
	defer tt.Close()

	hasRGBIn := func(label string, match func(r, g, b uint8) bool) bool {
		b, ok := tt.Find(label)
		if !ok {
			return false
		}
		img := tt.Image()
		for y := int(b.Y); y < int(b.Y+b.H); y++ {
			for x := int(b.X); x < int(b.X+b.W); x++ {
				px := img.RGBAAt(x, y)
				if match(px.R, px.G, px.B) {
					return true
				}
			}
		}
		return false
	}

	if !hasRGBIn("ic-white", func(r, g, b uint8) bool { return r >= 200 && g >= 200 && b >= 200 }) {
		t.Fatal("expected tone=\"white\" icon to render white stroke pixels on black background")
	}
	if !hasRGBIn("ic-inverse", func(r, g, b uint8) bool { return r >= 200 && g >= 200 && b >= 200 }) {
		t.Fatal("expected tone=\"inverse\" icon to render light Shell stroke pixels on black background in light mode")
	}
	if !hasRGBIn("ic-color", func(r, g, b uint8) bool { return r >= 180 && g <= 60 && b <= 60 }) {
		t.Fatal("expected initial color=\"#ff0000\" icon to render red stroke pixels")
	}

	if err := tt.Click("Flip"); err != nil {
		t.Fatalf("click Flip: %v", err)
	}
	tt.Frame()
	if !hasRGBIn("ic-color", func(r, g, b uint8) bool { return g >= 180 && r <= 60 && b <= 60 }) {
		t.Fatal("expected reactive color=\"#00ff00\" icon to render green stroke pixels after toggle")
	}
	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Fatalf("unexpected Untracked reads: %v", untracked)
	}
	if staticEff := tt.StaticEffects(); len(staticEff) > 0 {
		t.Fatalf("unexpected StaticEffects: %v", staticEff)
	}
}
