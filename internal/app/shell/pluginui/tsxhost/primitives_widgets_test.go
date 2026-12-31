// primitives_widgets_test.go 验证 PageKeepAlive 后台隐藏态自动释放、PlumeKeyScope IME 组合期按键礼让、
// PlumeTextField onBlur 与 PlumePopover onClose 零手势伪造、附件白名单拦截及 PlumeVirtualList 贴底与回底锚点。
package tsxhost

import (
	"context"
	"encoding/json"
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

	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/ui/tokens/theme"
)

func TestPageKeepAliveHiddenReleasesKeyScopeRequestsAndChatPane(t *testing.T) {
	src := `
import { Box, Column, Text, createSignal } from "mygo/ui"
import { PlumeChatPane, PlumeKeyScope, PlumeRequests } from "mygo/go"

export default function KeepAlivePage() {
  const [keys, setKeys] = createSignal("")
  return (
    <Column style={{ width: "fill", height: "fill", gap: 6, padding: 8 }}>
      <Text>{() => "keys:" + keys()}</Text>
      <PlumeKeyScope
        key="ka-keys"
        keys="F2,Enter"
        focusable
        onKey={(k: string) => setKeys((prev) => prev ? prev + "," + k : k)}
      >
        <Box focusable label="KeepAlive Row" style={{ width: "fill", height: 28, padding: 4 }}>
          <Text>item-row</Text>
        </Box>
      </PlumeKeyScope>
      <PlumeRequests key="ka-req" sessionIds='["sess-1"]' />
      <PlumeChatPane key="ka-chat" sessionId="sess-1" />
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"KeepAlivePage.tsx": src})
	var reqMounted atomic.Int32
	var reqCleaned atomic.Int32
	var chatVisibleFn atomic.Value
	var chatFieldEl atomic.Value

	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-ka", assets, pluginID == "com.example.ka"
			},
			MountUI: func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
				return nil, "inst-ka", nil
			},
			Locale: func() string { return "en" },
		},
		Chat: ChatEmbedHost{
			BuildRequests: func(_, _ string, opts RequestsOptions) {
				reqMounted.Add(1)
				ui.OnCleanup(func() { reqCleaned.Add(1) })
				ui.Text("RequestsMounted")
			},
			BuildChatPane: func(_, _ string, opts ChatPaneOptions) {
				if opts.Visible != nil {
					chatVisibleFn.Store(opts.Visible)
				}
				el := ui.Box().Focusable().Label("ChatInputTarget").Style()
				chatFieldEl.Store(el)
				el.Children(func() { ui.Text("ChatPaneBody") })
			},
		},
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.example.ka",
		Origin:     "local",
		Generation: "gen-ka",
		SurfaceID:  "ext:com.example.ka:page",
		SlotID:     "page",
		SlotKind:   pluginapi.UISlotPage,
		UISlot:     uischema.SlotPage,
		Entry:      "ui/KeepAlivePage.tsx",
	}

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal, theme.AttachPointerCursor(ui.NewSignal(true)))
		ctrl.Render(spec, true)
	}, 520, 360)
	defer tt.Close()
	tt.Frame()
	tt.Frame()

	if reqMounted.Load() != 1 || !tt.HasText("RequestsMounted") {
		t.Fatalf("expected PlumeRequests mounted while visible, mounted=%d texts=%v", reqMounted.Load(), tt.Texts())
	}
	visFn, _ := chatVisibleFn.Load().(func() bool)
	if visFn == nil || !visFn() {
		t.Fatal("expected PlumeChatPane Visible() == true while page active")
	}

	// 可见时 PlumeKeyScope 正常响应按键。
	if err := tt.Click("KeepAlive Row"); err != nil {
		t.Fatalf("click KeepAlive Row: %v", err)
	}
	tt.Key(0, ui.KeyF2)
	tt.Frame()
	if !tt.HasText("keys:F2") {
		t.Fatalf("expected F2 handled while visible, texts=%v", tt.Texts())
	}

	// 聚焦至聊天窗格内部后切入后台隐藏态（visible=false）：
	// PlumeRequests 应立即卸载释放认领、PlumeChatPane 焦点释放、PlumeKeyScope 失焦且不再截获按键。
	if err := tt.Click("ChatInputTarget"); err != nil {
		t.Fatalf("click ChatInputTarget: %v", err)
	}
	tt.Frame()
	ctrl.SetSurfaceVisible(spec.SurfaceID, false)
	tt.Frame()
	tt.Frame()

	if reqCleaned.Load() != 1 {
		t.Fatalf("expected PlumeRequests cleaned up on hidden state, cleaned=%d", reqCleaned.Load())
	}
	if visFn() {
		t.Fatal("expected PlumeChatPane Visible() == false while hidden")
	}
	if el, ok := chatFieldEl.Load().(ui.Element); ok && el.Valid() && el.Focused() {
		t.Fatal("expected PlumeChatPane child focus released when PageKeepAlive hides")
	}
	tt.Key(0, ui.KeyF2)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !tt.HasText("keys:F2") {
		t.Fatalf("PlumeKeyScope must ignore keys while surface hidden, texts=%v", tt.Texts())
	}

	// 切回可见态后 PlumeRequests 与 PlumeKeyScope 自动恢复。
	ctrl.SetSurfaceVisible(spec.SurfaceID, true)
	tt.Frame()
	tt.Frame()
	if reqMounted.Load() != 2 || !tt.HasText("RequestsMounted") {
		t.Fatalf("expected PlumeRequests remounted when visible again, mounted=%d", reqMounted.Load())
	}
	if err := tt.Click("KeepAlive Row"); err != nil {
		t.Fatalf("click KeepAlive Row after resume: %v", err)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !tt.HasText("keys:F2,Enter") {
		t.Fatalf("expected PlumeKeyScope resumed after visible=true, texts=%v", tt.Texts())
	}
}

func TestPlumeKeyScopeYieldsDuringIMEComposition(t *testing.T) {
	src := `
import { Box, Column, Text, createSignal } from "mygo/ui"
import { PlumeButton, PlumeKeyScope, PlumeTextField } from "mygo/go"

export default function IMEScopeDemo() {
  const [log, setLog] = createSignal("")
  const [query, setQuery] = createSignal("")
  const [comp, setComp] = createSignal(false)
  const add = (k: string) => setLog((p) => p ? p + "," + k : k)

  return (
    <Column style={{ width: "fill", padding: 10, gap: 6 }}>
      <Text>{() => "log:" + log() + "|q:" + query()}</Text>
      <PlumeButton text="StartComp" onClick={() => setComp(true)} />
      <PlumeButton text="EndComp" onClick={() => setComp(false)} />
      <PlumeKeyScope
        key="ime-scope"
        keys="Enter,Escape,ArrowUp,ArrowDown,ArrowLeft,ArrowRight,F2"
        composing={() => comp()}
        focusable
        onKey={(k: string) => add(k)}
      >
        <Box focusable label="ScopeTarget" style={{ width: "fill", height: 24 }}>
          <Text>row</Text>
        </Box>
        <PlumeTextField
          key="ime-tf"
          label="IME Input"
          value={query}
          onChange={(v: string) => setQuery(v)}
        />
      </PlumeKeyScope>
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"IMEScopeDemo.tsx": src})
	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-ime", assets, pluginID == "com.example.ime"
			},
			Locale: func() string { return "zh-Hans" },
		},
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.example.ime",
		Origin:     "local",
		Generation: "gen-ime",
		SurfaceID:  "ime-surface-1",
		SlotID:     "page",
		SlotKind:   pluginapi.UISlotPage,
		UISlot:     uischema.SlotPage,
		Entry:      "ui/IMEScopeDemo.tsx",
	}

	tt := mountInteractionTestSurface(t, ctrl, spec, 480, 320)
	defer tt.Close()
	tt.Frame()

	// 1. 显式组合态（composing=true）下 Enter / Escape / Arrow* 均礼让不截获，非组合功能键 F2 仍可响应。
	if err := tt.Click("StartComp"); err != nil {
		t.Fatalf("click StartComp: %v", err)
	}
	if err := tt.Click("ScopeTarget"); err != nil {
		t.Fatalf("click ScopeTarget: %v", err)
	}
	for _, k := range []ui.Key{ui.KeyEnter, ui.KeyEscape, ui.KeyUp, ui.KeyDown, ui.KeyLeft, ui.KeyRight} {
		tt.Key(0, k)
	}
	tt.Key(0, ui.KeyF2)
	tt.Frame()
	if !tt.HasText("log:F2|q:") {
		t.Fatalf("expected Enter/Escape/Arrows yielded while composing=true, texts=%v", tt.Texts())
	}

	// 结束组合后 Enter / ArrowDown 恢复正常触发。
	if err := tt.Click("EndComp"); err != nil {
		t.Fatalf("click EndComp: %v", err)
	}
	if err := tt.Click("ScopeTarget"); err != nil {
		t.Fatalf("click ScopeTarget after EndComp: %v", err)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if !tt.HasText("log:F2,Enter,ArrowDown|q:") {
		t.Fatalf("expected Enter and ArrowDown resumed after composing=false, texts=%v", tt.Texts())
	}

	// 2. 原生文本框 IME 组合态（tt.Compose）下 Enter / Escape / Arrow 礼让给输入法，Commit 后内容落盘且外层零误截获。
	if err := tt.Click("IME Input"); err != nil {
		t.Fatalf("click IME Input: %v", err)
	}
	tt.Compose("ni", 2)
	tt.Key(0, ui.KeyEnter)
	tt.Key(0, ui.KeyEscape)
	tt.Key(0, ui.KeyDown)
	tt.Type("你")
	tt.Frame()
	if !tt.HasText("log:F2,Enter,ArrowDown|q:你") {
		t.Fatalf("expected native IME composition to yield keys and commit text cleanly, texts=%v", tt.Texts())
	}
}

func TestTextFieldBlurAndPopoverCloseDoNotArmTrustedGesture(t *testing.T) {
	src := `
import { Box, Column, Text, createSignal } from "mygo/ui"
import { PlumeButton, PlumeHost, PlumePopover, PlumeTextField } from "mygo/go"

export default function GestureBoundaryDemo() {
  const [blurRes, setBlurRes] = createSignal("blur:idle")
  const [closeRes, setCloseRes] = createSignal("close:idle")
  const [popOpen, setPopOpen] = createSignal(false)
  const [val, setVal] = createSignal("abc")

  const probe = async (name: string, setOut: (v: string) => void) => {
    try {
      await PlumeHost.rpcWithGesture("probe." + name, {})
      setOut(name + ":forged")
    } catch {
      setOut(name + ":denied")
    }
  }

  return (
    <Column style={{ width: "fill", padding: 10, gap: 6 }}>
      <Text>{() => blurRes() + "|" + closeRes()}</Text>
      <PlumeTextField
        key="tf-blur"
        label="Probe Input"
        value={val}
        onChange={(v: string) => setVal(v)}
        onBlur={() => { void probe("blur", setBlurRes) }}
      />
      <PlumeButton text="OpenPop" onClick={() => setPopOpen(true)} />
      <PlumePopover
        key="pop-close"
        open={popOpen}
        items='[{"id":"a","title":"Alpha"}]'
        onClose={() => {
          setPopOpen(false)
          void probe("close", setCloseRes)
        }}
      >
        <Text>Anchor</Text>
      </PlumePopover>
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"GestureBoundaryDemo.tsx": src})
	var seq atomic.Uint64
	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-gb", assets, pluginID == "com.example.gb"
			},
			AllocateMountSeq: func() uint64 { return seq.Add(1) },
			MountUI: func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
				return nil, "inst-gb", nil
			},
			InvokeUIRPC: func(_ context.Context, _, _ string, _ uint64, _ pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
				return pluginapi.UIRPCResponse{Result: json.RawMessage(`{"ok":true}`)}, nil
			},
			IssueTSXGesture: func(_, _, _ string, _ uint64, _, _ string) (string, error) {
				return "0123456789abcdef0123456789abcdef", nil
			},
			Locale: func() string { return "en" },
		},
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.example.gb",
		Origin:     "local",
		Generation: "gen-gb",
		SurfaceID:  "gb-surface-1",
		SlotID:     "page",
		SlotKind:   pluginapi.UISlotPage,
		UISlot:     uischema.SlotPage,
		Entry:      "ui/GestureBoundaryDemo.tsx",
	}

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal, theme.AttachPointerCursor(ui.NewSignal(true)))
		ui.Column().Children(func() {
			// 放置在 TSX 表面之外的宿主控件：点击它失焦插件输入框或关闭浮层时，插件表面未收到用户点击。
			ui.Box().Focusable().Label("HostOutsideTarget").Children(func() { ui.Text("HostOutside") })
			ctrl.Render(spec, true)
		})
	}, 480, 360)
	defer tt.Close()
	tt.Frame()

	waitHas := func(want string) {
		t.Helper()
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			if tt.HasText(want) {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %q; texts=%v", want, tt.Texts())
	}

	// 聚焦输入框后清空手势窗口，再点击 TSX 表面外的宿主区域触发失焦：onBlur 不得伪造受信任手势。
	if err := tt.Click("Probe Input"); err != nil {
		t.Fatalf("click Probe Input: %v", err)
	}
	tt.Frame()
	rec := ctrl.surfaces[spec.SurfaceID]
	rec.consumeTrustedInput()
	if err := tt.Click("HostOutsideTarget"); err != nil {
		t.Fatalf("click HostOutsideTarget to blur Probe Input: %v", err)
	}
	waitHas("blur:denied|close:idle")
	if rec.hasRecentTrustedInput() {
		t.Fatal("PlumeTextField onBlur must not arm trusted input")
	}

	// 打开 Popover 后清空手势窗口，再点击 TSX 表面外的宿主区域关闭弹层：onClose 不得伪造受信任手势。
	if err := tt.Click("OpenPop"); err != nil {
		t.Fatalf("click OpenPop: %v", err)
	}
	tt.Frame()
	tt.Frame()
	rec.consumeTrustedInput()
	if err := tt.Click("HostOutsideTarget"); err != nil {
		t.Fatalf("click HostOutsideTarget to close Popover: %v", err)
	}
	waitHas("blur:denied|close:denied")
	if rec.hasRecentTrustedInput() {
		t.Fatal("PlumePopover onClose must not arm trusted input")
	}
}

func TestPlumeAttachmentStripAndAttachmentsEnforcePathWhitelist(t *testing.T) {
	dir := t.TempDir()
	allowedPick := filepath.Join(dir, "picked.png")
	allowedDrop := filepath.Join(dir, "dropped.pdf")
	unpicked := filepath.Join(dir, "secret.txt")
	symlinkPath := filepath.Join(dir, "link.png")
	otherPluginFile := filepath.Join(dir, "other.png")
	subDir := filepath.Join(dir, "folder")
	for _, f := range []string{allowedPick, allowedDrop, unpicked, otherPluginFile} {
		if err := os.WriteFile(f, []byte("data"), 0o600); err != nil {
			t.Fatalf("write %s: %v", f, err)
		}
	}
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", subDir, err)
	}
	if err := os.Symlink(allowedPick, symlinkPath); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	allPathsJSON, _ := json.Marshal([]string{
		allowedPick,
		allowedDrop,
		unpicked,
		symlinkPath,
		otherPluginFile,
		subDir,
		"/etc/hosts",
	})
	src := `
import { Column, Text, createSignal } from "mygo/ui"
import { PlumeAttachmentStrip, PlumeAttachments, PlumeButton, PlumeHost } from "mygo/go"

const CANDIDATES = ` + string(allPathsJSON) + `

export default function AttachmentDemo() {
  const [paths, setPaths] = createSignal(CANDIDATES)
  const [removed, setRemoved] = createSignal("none")
  const [dirDone, setDirDone] = createSignal(false)
  const pickNow = async () => {
    await PlumeHost.pickFiles({ multiple: true })
    setPaths([...CANDIDATES])
  }
  const pickDir = async () => {
    await PlumeHost.pickDirectory({})
    setPaths([...CANDIDATES])
    setDirDone(true)
  }
  return (
    <Column style={{ width: "fill", padding: 8, gap: 6 }}>
      <Text>{() => "removed:" + removed()}</Text>
      <Text>{() => (dirDone() ? "dir:done" : "dir:idle")}</Text>
      <PlumeButton text="PickAllowed" onClick={() => { void pickNow() }} />
      <PlumeButton text="PickFolder" onClick={() => { void pickDir() }} />
      <PlumeAttachmentStrip
        key="att-strip"
        paths={() => JSON.stringify(paths())}
        onRemove={(p: string) => setRemoved(p)}
      />
      <PlumeAttachments key="att-sent" sessionId="sess-1" paths={() => JSON.stringify(paths())} />
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"AttachmentDemo.tsx": src})
	var mu sync.Mutex
	var stripGot []string
	var sentGot []string

	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-att", assets, pluginID == "com.example.att"
			},
			Locale: func() string { return "en" },
		},
		Media: MediaHost{
			PickPaths: func(_, _, _ string, opts PathPickOptions, deliver func(PathPickResult)) {
				if opts.Directory {
					deliver(PathPickResult{Status: "ok", Paths: []string{subDir}})
					return
				}
				deliver(PathPickResult{Status: "ok", Paths: []string{allowedPick}})
			},
		},
		Chat: ChatEmbedHost{
			BuildAttachmentStrip: func(_, _, _ string, paths func() []string, onRemove func(string)) bool {
				ui.DynamicOn(func() string {
					return strings.Join(paths(), "\x00")
				}, func(_ string) {
					cur := ui.Untrack(paths)
					mu.Lock()
					stripGot = append([]string(nil), cur...)
					mu.Unlock()
					ui.Column().Children(func() {
						for _, p := range cur {
							target := p
							ui.Text("strip:" + filepath.Base(p)).OnClick(func() { onRemove(target) })
						}
					})
				})
				return true
			},
			BuildSentAttachments: func(_, _, _, _ string, paths []string) bool {
				mu.Lock()
				sentGot = append([]string(nil), paths...)
				mu.Unlock()
				for _, p := range paths {
					ui.Text("sent:" + filepath.Base(p))
				}
				return true
			},
		},
	})
	defer ctrl.Close()

	// 另一插件的白名单路径不得跨插件可见。
	ctrl.authorizePluginPaths("com.other.plugin", []string{otherPluginFile})

	spec := MountSpec{
		PluginID:   "com.example.att",
		Origin:     "local",
		Generation: "gen-att",
		SurfaceID:  "att-surface-1",
		SlotID:     "page",
		SlotKind:   pluginapi.UISlotPage,
		UISlot:     uischema.SlotPage,
		Entry:      "ui/AttachmentDemo.tsx",
	}

	tt := mountInteractionTestSurface(t, ctrl, spec, 520, 360)
	defer tt.Close()
	tt.Frame()

	// 初始尚未授权任何文件：白名单外路径必须全部拦截。
	mu.Lock()
	if len(stripGot) != 0 || len(sentGot) != 0 {
		t.Fatalf("expected all unwhitelisted paths blocked initially, strip=%v sent=%v", stripGot, sentGot)
	}
	mu.Unlock()

	// 目录选择器结果不得进入附件文件白名单。
	if err := tt.Click("PickFolder"); err != nil {
		t.Fatalf("click PickFolder: %v", err)
	}
	dirDeadline := time.Now().Add(time.Second)
	for time.Now().Before(dirDeadline) {
		tt.Frame()
		if tt.HasText("dir:done") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !tt.HasText("dir:done") {
		t.Fatalf("PickFolder did not finish in time, texts=%v", tt.Texts())
	}
	mu.Lock()
	if len(stripGot) != 0 {
		t.Fatalf("PickDirectory must not authorize paths for PlumeAttachmentStrip, got %v", stripGot)
	}
	mu.Unlock()

	// 通过 pickFiles 授权 allowedPick，并模拟 fileDrop 授权 allowedDrop。
	ctrl.authorizePluginPaths("com.example.att", []string{allowedDrop})
	if err := tt.Click("PickAllowed"); err != nil {
		t.Fatalf("click PickAllowed: %v", err)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if tt.HasText("strip:picked.png") && tt.HasText("sent:dropped.pdf") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	gotStrip := append([]string(nil), stripGot...)
	gotSent := append([]string(nil), sentGot...)
	mu.Unlock()
	if len(gotStrip) != 2 || gotStrip[0] != allowedPick || gotStrip[1] != allowedDrop {
		t.Fatalf("expected only whitelisted regular files in strip, got %v", gotStrip)
	}
	if len(gotSent) != 2 || gotSent[0] != allowedPick || gotSent[1] != allowedDrop {
		t.Fatalf("expected only whitelisted regular files in sent attachments, got %v", gotSent)
	}

	// 点击删除回调应把路径传回 TSX。
	if err := tt.Click("strip:picked.png"); err != nil {
		t.Fatalf("click strip:picked.png: %v", err)
	}
	tt.Frame()
	if !tt.HasText("removed:" + allowedPick) {
		t.Fatalf("expected onRemove called with %q, texts=%v", allowedPick, tt.Texts())
	}

	// TOCTOU 防护：若已授权文件后续被替换为符号链接，二次 Lstat 必须拦截。
	if err := os.Remove(allowedDrop); err != nil {
		t.Fatalf("remove allowedDrop: %v", err)
	}
	if err := os.Symlink(unpicked, allowedDrop); err != nil {
		t.Fatalf("replace with symlink: %v", err)
	}
	if got := ctrl.filterAuthorizedPluginPaths("com.example.att", []string{allowedDrop}); len(got) != 0 {
		t.Fatalf("symlink replacement after authorization must be blocked, got %v", got)
	}

	// UnmountPluginBefore 全量卸载必须清空该插件的路径白名单。
	ctrl.UnmountPluginBefore("com.example.att", math.MaxUint64, "disabled")
	if got := ctrl.filterAuthorizedPluginPaths("com.example.att", []string{allowedPick}); len(got) != 0 {
		t.Fatalf("UnmountPluginBefore must clear plugin path whitelist, got %v", got)
	}
}

func TestPlumeVirtualListChildrenFollowBottomAndBackToBottom(t *testing.T) {
	src := `
import { Box, Column, For, Row, Text, createSignal } from "mygo/ui"
import { PlumeButton, PlumeVirtualList } from "mygo/go"

export default function VirtualListDemo() {
  const initialKeys: string[] = []
  for (let i = 1; i <= 30; i++) {
    initialKeys.push("r-" + String(i))
  }
  const [keys, setKeys] = createSignal<string[]>(initialKeys)
  const [follow, setFollow] = createSignal(true)
  const [unread, setUnread] = createSignal(true)
  const [returned, setReturned] = createSignal(0)
  const [scrolled, setScrolled] = createSignal(0)
  const [rangeEnd, setRangeEnd] = createSignal(0)
  const [row1Text] = createSignal("row-1-v1")
  const [row2Text, setRow2Text] = createSignal("row-2-v1")
  const [row1Mounts, setRow1Mounts] = createSignal(0)

  const appendFive = () => {
    const cur = keys()
    const next = [...cur]
    for (let i = cur.length + 1; i <= cur.length + 5; i++) {
      next.push("r-" + String(i))
    }
    setKeys(next)
  }

  return (
    <Column style={{ width: "fill", height: "fill", padding: 8, gap: 6 }}>
      <Row style={{ width: "fill", gap: 6 }}>
        <PlumeButton text="UpdateRow2" size="xs" onClick={() => setRow2Text("row-2-v2")} />
        <PlumeButton text="AppendMore" size="xs" onClick={appendFive} />
      </Row>
      <Text>
        {() =>
          "r1mounts=" + String(row1Mounts()) +
          "|ret=" + String(returned()) +
          "|follow=" + String(follow()) +
          "|scr=" + String(scrolled() > 0) +
          "|rng=" + String(rangeEnd() > 0)
        }
      </Text>
      <PlumeVirtualList
        key="vlist-top"
        label="Top Virtual List"
        followBottom={false}
        showBackToBottom={false}
        edgeFade="none"
        style={{ width: "fill", height: 140 }}
      >
        <Column style={{ width: "fill" }}>
          <For each={() => keys()} keyFn={(k) => k}>
            {(k) => {
              if (k === "r-1") {
                setRow1Mounts((n) => n + 1)
              }
              return (
                <Box label={"VRow " + k} style={{ width: "fill", height: 32, padding: 4 }}>
                  <Text>
                    {() => {
                      if (k === "r-1") return row1Text()
                      if (k === "r-2") return row2Text()
                      return "item:" + k
                    }}
                  </Text>
                </Box>
              )
            }}
          </For>
        </Column>
      </PlumeVirtualList>
      <PlumeVirtualList
        key="vlist-bottom"
        label="Bottom Virtual List"
        followEnd={true}
        followBottom={() => follow()}
        unread={() => unread()}
        showBackToBottom={true}
        edgeFade="deep"
        showBarOnHover={false}
        paddingTop={4}
        paddingBottom={4}
        itemCount={() => keys().length}
        estimatedRowHeight={32}
        onScroll={() => setScrolled((n) => n + 1)}
        onVisibleRange={(ev: any) => setRangeEnd(Number(ev?.end || 0))}
        onFollowChange={(v: boolean) => setFollow(Boolean(v))}
        onReturnToBottom={() => {
          setUnread(false)
          setFollow(true)
          setReturned((n) => n + 1)
        }}
        style={{ width: "fill", height: 140 }}
      >
        <Column style={{ width: "fill" }}>
          <For each={() => keys()} keyFn={(k) => k}>
            {(k) => (
              <Box label={"BRow " + k} style={{ width: "fill", height: 32, padding: 4 }}>
                <Text>{"bottom:" + k}</Text>
              </Box>
            )}
          </For>
        </Column>
      </PlumeVirtualList>
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"VirtualListDemo.tsx": src})
	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-vl", assets, pluginID == "com.example.vl"
			},
			OnError: func(_ string, err error) {
				t.Errorf("unexpected tsx runtime error: %v", err)
			},
			Locale: func() string { return "en" },
		},
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.example.vl",
		Origin:     "local",
		Generation: "gen-vl",
		SurfaceID:  "vl-surface-1",
		SlotID:     "page",
		SlotKind:   pluginapi.UISlotPage,
		UISlot:     uischema.SlotPage,
		Entry:      "ui/VirtualListDemo.tsx",
	}

	tt := mountInteractionTestSurface(t, ctrl, spec, 520, 420)
	defer tt.Close()
	tt.Frame()
	tt.Frame()

	// 1. followBottom={false} 不得误启自动滚底，首行 r-1 保持在顶部可见，且追加行后仍停留在顶部。
	if !tt.HasText("row-1-v1") || !tt.HasText("row-2-v1") {
		t.Fatalf("expected followBottom=false list to stay at top showing r-1/r-2, texts=%v", tt.Texts())
	}
	if err := tt.Click("AppendMore"); err != nil {
		t.Fatalf("click AppendMore: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("row-1-v1") {
		t.Fatalf("followBottom=false list must not auto-scroll to bottom on append, texts=%v", tt.Texts())
	}

	// 2. 局部行信号订阅：更新 r-2 的局部信号仅刷新 r-2 文本，绝不重挂 r-1 行函数。
	if !strings.Contains(strings.Join(tt.Texts(), " "), "r1mounts=1|ret=0|") {
		t.Fatalf("expected initial r1mounts=1 and ret=0, texts=%v", tt.Texts())
	}
	if err := tt.Click("UpdateRow2"); err != nil {
		t.Fatalf("click UpdateRow2: %v", err)
	}
	tt.Frame()
	if !tt.HasText("row-2-v2") {
		t.Fatalf("expected row-2 updated to row-2-v2, texts=%v", tt.Texts())
	}
	if !strings.Contains(strings.Join(tt.Texts(), " "), "r1mounts=1|ret=0|") {
		t.Fatalf("updating row-2 local signal must not re-mount row-1, texts=%v", tt.Texts())
	}

	// 3. followEnd/followBottom=true 列表初始贴底且派发 onVisibleRange；向上滚轮触发 onScroll 与 onFollowChange(false)，
	// 露出回底按钮后点击应触发 onReturnToBottom。
	if !tt.HasText("bottom:r-35") {
		t.Fatalf("expected followEnd list pinned at bottom r-35, texts=%v", tt.Texts())
	}
	if !strings.Contains(strings.Join(tt.Texts(), " "), "rng=true") {
		t.Fatalf("expected onVisibleRange invoked, texts=%v", tt.Texts())
	}
	bottomRect, ok := tt.Find("Bottom Virtual List")
	if !ok {
		t.Fatal("expected Bottom Virtual List bounds")
	}
	center := ui.Point{X: bottomRect.X + bottomRect.W/2, Y: bottomRect.Y + bottomRect.H/2}
	for range 6 {
		tt.Wheel(center, 0, -120, true, 0)
		tt.Frame()
	}
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), " "), "follow=false|scr=true") {
		t.Fatalf("expected wheel up to fire onScroll and onFollowChange(false), texts=%v", tt.Texts())
	}
	if err := tt.Click("Scroll to bottom"); err != nil {
		t.Fatalf("expected BackToBottom button clickable after scrolling away: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), " "), "ret=1|follow=true") {
		t.Fatalf("expected onReturnToBottom invoked and follow restored, texts=%v", tt.Texts())
	}
}

func TestPlumeModelSelectFollowDefaultNoEnginesAndThinking(t *testing.T) {
	src := `
import { Column, Text, createSignal } from "mygo/ui"
import { PlumeModelSelect } from "mygo/go"

export default function ModelSelectDemo() {
  const [model, setModel] = createSignal("")
  const [effort, setEffort] = createSignal("low")
  const [openLog, setOpenLog] = createSignal("")
  return (
    <Column style={{ width: "fill", height: "fill", padding: 12, gap: 8 }}>
      <Text>{() => "model=" + model() + "|effort=" + effort() + "|open=" + openLog()}</Text>
      <PlumeModelSelect
        key="ms-demo"
        label="Agent Model"
        value={() => model()}
        thinkingEffort={() => effort()}
        showThinking
        followDefault
        noEngines
        onChange={(id: string) => setModel(id)}
        onThinkingChange={(e: string) => setEffort(e)}
        onOpenChange={(open: boolean) => setOpenLog((p) => (p ? p + "," : "") + String(open))}
      />
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"ModelSelectDemo.tsx": src})
	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-ms", assets, pluginID == "com.example.ms"
			},
			Locale: func() string { return "en" },
		},
		Chat: ChatEmbedHost{
			ModelCatalog: func() ModelCatalogSnapshot {
				return ModelCatalogSnapshot{
					DefaultModel:  "gpt-5",
					DefaultEffort: "medium",
					Models: []kit.ModelPickerOption{
						{
							ID:               "gpt-5",
							ModelID:          "gpt-5",
							Name:             "GPT-5",
							Provider:         "OpenAI",
							SupportsThinking: true,
							ThinkingOptions: []llm.ThinkingOption{
								{ID: "low", Label: "Low"},
								{ID: "medium", Label: "Medium"},
								{ID: "high", Label: "High"},
							},
						},
						{
							ID:               "claude-4",
							ModelID:          "claude-4",
							Name:             "Claude 4",
							Provider:         "Anthropic",
							SupportsThinking: true,
							ThinkingOptions: []llm.ThinkingOption{
								{ID: "low", Label: "Low"},
								{ID: "high", Label: "High"},
							},
						},
						{
							ID:               "ext-harness",
							ModelID:          "ext-harness",
							Name:             "External Engine",
							Provider:         "Harness",
							IsExternalEngine: true,
						},
					},
				}
			},
		},
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.example.ms",
		Origin:     "local",
		Generation: "gen-ms",
		SurfaceID:  "ms-surface-1",
		SlotID:     "page",
		SlotKind:   pluginapi.UISlotPage,
		UISlot:     uischema.SlotPage,
		Entry:      "ui/ModelSelectDemo.tsx",
	}

	tt := mountInteractionTestSurface(t, ctrl, spec, 520, 420)
	defer tt.Close()
	tt.Frame()

	// 点击模型选择器打开菜单：noEngines 必须隐藏外部引擎 External Engine，显示普通模型 Claude 4。
	if err := tt.Click("Agent Model"); err != nil {
		t.Fatalf("click Agent Model trigger: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	tt.Frame()
	if tt.HasText("External Engine") {
		t.Fatalf("noEngines=true must hide external harness engines, texts=%v", tt.Texts())
	}
	if !tt.HasText("Claude 4") {
		t.Fatalf("expected Claude 4 option visible in PlumeModelSelect popup, texts=%v", tt.Texts())
	}
	if err := tt.Click("Claude 4"); err != nil {
		t.Fatalf("click Claude 4: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("model=claude-4|effort=low|open=true,false") {
		t.Fatalf("expected selected model updated to claude-4 with onOpenChange true,false, texts=%v", tt.Texts())
	}
}
