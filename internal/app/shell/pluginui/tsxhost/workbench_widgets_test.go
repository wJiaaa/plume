// workbench_widgets_test.go 验证 14 个通用 TSX 工作台组件、asset:// 静态图安全解码缓存、
// 同插件 local_bus 跨表面隔离与清理、宿主只读查询/环境信号/主题 Token 以及 .d.ts 声明完整性。
package tsxhost

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/app/state/kit"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

func makeTinyTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 48, G: 132, B: 246, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func TestWorkbenchBasicFormEmbeddedAndPopoverWidgets(t *testing.T) {
	src := `
import { Column, Row, Text, createSignal } from "mygo/ui"
import {
  PlumeActionRow,
  PlumeButton,
  PlumeChatPane,
  PlumeChatSlot,
  PlumeChip,
  PlumeComposer,
  PlumeComposerSlot,
  PlumeComposerToolButton,
  PlumeContextMenu,
  PlumeCopyButton,
  PlumeDialog,
  PlumeGrowingReply,
  PlumeIcon,
  PlumeIconButton,
  PlumeInlineConfirm,
  PlumeListRow,
  PlumeMarkdown,
  PlumePopover,
  PlumePopoverSlot,
  PlumeRequests,
  PlumeSectionBlock,
  PlumeSectionHeader,
  PlumeSectionSlot,
  PlumeSelect,
  PlumeSettingRow,
  PlumeTextField,
} from "mygo/go"

export default function WorkbenchShowcase() {
  const [chipHit, setChipHit] = createSignal(0)
  const [confirmOpen, setConfirmOpen] = createSignal(true)
  const [confirmed, setConfirmed] = createSignal(0)
  const [popOpen, setPopOpen] = createSignal(true)
  const [draft, setDraft] = createSignal("hello team")
  const [sent, setSent] = createSignal(0)
  const [toolHit, setToolHit] = createSignal(0)
  const [sel, setSel] = createSignal("a")
  const [ctxSeq, setCtxSeq] = createSignal(0)

  return (
    <Column style={{ width: "fill", height: "fill", padding: 8, gap: 6 }}>
      <Text>{() => "chip=" + String(chipHit()) + "|conf=" + String(confirmed()) + "|sent=" + String(sent()) + "|tool=" + String(toolHit())}</Text>

      <PlumeSectionHeader title="Workbench Header">
        <PlumeIcon name="sparkles" size={14} color="accentText" />
      </PlumeSectionHeader>

      <PlumeSectionBlock title="Section One" hasAction={true}>
        <PlumeSectionSlot name="action">
          <PlumeIconButton key="wb-ib" icon="settings" label="BadgeBtn" badge={3} onClick={() => setCtxSeq((n) => n + 1)} />
        </PlumeSectionSlot>
        <PlumeSectionSlot name="body">
          <PlumeSettingRow icon="bot" title="Setting Title" detail="Setting Detail">
            <PlumeChip key="wb-chip" label="PickMe" selected={true} onClick={() => setChipHit((n) => n + 1)} />
          </PlumeSettingRow>
          <PlumeActionRow key="wb-ar" alwaysShown={true}>
            <PlumeCopyButton key="wb-copy" label="CopyPayload" text="copied-secret-payload" />
          </PlumeActionRow>
          <PlumeGrowingReply key="wb-grow" live={true}>
            <PlumeMarkdown key="wb-md" source="streaming **reply**" streaming={true} />
          </PlumeGrowingReply>
        </PlumeSectionSlot>
      </PlumeSectionBlock>

      <PlumeListRow
        key="wb-row"
        title="Partner Row"
        status="unread"
        selected={true}
        pinned={true}
        onPin={() => {}}
        dragGroup="wb-drag"
        dragId="row-1"
      >
        <Text>Av</Text>
      </PlumeListRow>

      <PlumeInlineConfirm
        key="wb-ic"
        open={() => confirmOpen()}
        question="Delete item?"
        confirmLabel="YesDelete"
        cancelLabel="KeepIt"
        onConfirm={() => { setConfirmed((n) => n + 1); setConfirmOpen(false) }}
        onCancel={() => setConfirmOpen(false)}
      >
        <Text>RowUnderConfirm</Text>
      </PlumeInlineConfirm>

      <PlumeSelect
        key="wb-sel"
        value={() => sel()}
        options='[{"value":"a","label":"Alpha"},{"value":"b","label":"Beta"}]'
        dimDisabled={false}
        disabled={true}
        onChange={(v: string) => setSel(v)}
      />
      <PlumeTextField
        key="wb-tf"
        value={() => draft()}
        inline={true}
        fontWeight="semibold"
        muted={true}
        onChange={(v: string) => setDraft(v)}
      />

      <PlumeComposer
        key="wb-comp"
        value={() => draft()}
        placeholder="Write..."
        headerSlot={true}
        headerShown={true}
        leadingSlot={true}
        trailingSlot={true}
        canSend={true}
        sendLabel="SendNow"
        mentions='[{"key":"fox","name":"Fox","avatar":"asset://avatars/fox.png"}]'
        onChange={(v: string) => setDraft(v)}
        onSend={() => setSent((n) => n + 1)}
      >
        <PlumeComposerSlot name="header"><Text>CompHeader</Text></PlumeComposerSlot>
        <PlumeComposerSlot name="leading">
          <PlumeComposerToolButton key="wb-ctb" icon="paperclip" label="AttachFile" onClick={() => setToolHit((n) => n + 1)} />
        </PlumeComposerSlot>
        <PlumeComposerSlot name="trailing"><Text>CompTrail</Text></PlumeComposerSlot>
      </PlumeComposer>

      <PlumePopover
        key="wb-pop"
        open={() => popOpen()}
        customBody={true}
        onClose={() => setPopOpen(false)}
      >
        <PlumePopoverSlot name="trigger"><Text>PopTrigger</Text></PlumePopoverSlot>
        <PlumePopoverSlot name="body"><Text>CustomPopoverBody</Text></PlumePopoverSlot>
      </PlumePopover>

      <PlumeRequests
        key="wb-req"
        sessionIds='["sess-1","sess-2"]'
        sourceMap='{"sess-1":"Partner A"}'
        prefer="sess-1"
        focusSeq={2}
        others={true}
      />

      <PlumeChatPane
        key="wb-chat"
        paneId="custom-pane-1"
        sessionId="sess-1"
        title="Partner Chat"
        hidePermission={true}
        claimApprovals={true}
        emptySlot={true}
        aboveComposer={true}
      >
        <PlumeChatSlot name="empty"><Text>PaneEmpty</Text></PlumeChatSlot>
        <PlumeChatSlot name="aboveComposer"><Text>PaneAbove</Text></PlumeChatSlot>
      </PlumeChatPane>

      <PlumeContextMenu
        key="wb-ctx"
        items='[{"id":"x","title":"CtxItem"}]'
        openAtX={20}
        openAtY={20}
        openSeq={() => ctxSeq()}
      />

      <PlumeDialog key="wb-dlg" open={false} title="FlushDlg" estHeight={420} flush={true}>
        <Text>DlgBody</Text>
      </PlumeDialog>
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"WorkbenchShowcase.tsx": src})

	var mu sync.Mutex
	copiedCh := make(chan string, 1)
	var gotListRow pluginsurface.ListRowSpec
	var listRowCalls int
	var gotReq RequestsOptions
	var gotMD MarkdownOptions
	var gotPane ChatPaneOptions

	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-wb", assets, pluginID == "com.example.wb"
			},
			OnError: func(_ string, err error) {
				t.Errorf("unexpected tsx runtime error: %v", err)
			},
			Locale: func() string { return "en" },
		},
		Interaction: InteractionHost{
			CopyText: func(_ context.Context, _, text string) error {
				select {
				case copiedCh <- text:
				default:
				}
				return nil
			},
			BuildListRow: func(spec pluginsurface.ListRowSpec) {
				mu.Lock()
				listRowCalls++
				gotListRow = spec
				mu.Unlock()
				ui.Text("ListRow:" + spec.Title())
			},
		},
		Chat: ChatEmbedHost{
			BuildRequests: func(_, _ string, opts RequestsOptions) {
				mu.Lock()
				gotReq = opts
				mu.Unlock()
				ui.Text("ReqHookMounted")
			},
			BuildMarkdown: func(_, _ string, opts MarkdownOptions) bool {
				mu.Lock()
				gotMD = opts
				mu.Unlock()
				ui.Text("MDHook:" + opts.Source())
				return true
			},
			BuildChatPane: func(_, _ string, opts ChatPaneOptions) {
				mu.Lock()
				gotPane = opts
				mu.Unlock()
				ui.Text("PaneHook:" + opts.PaneID)
				if opts.EmptySlot != nil {
					opts.EmptySlot()
				}
				if opts.AboveComposerSlot != nil {
					opts.AboveComposerSlot()
				}
			},
		},
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.example.wb",
		Origin:     "local",
		Generation: "gen-wb",
		SurfaceID:  "ext:com.example.wb:page",
		SlotID:     "page",
		SlotKind:   pluginapi.UISlotPage,
		UISlot:     uischema.SlotPage,
		Entry:      "ui/WorkbenchShowcase.tsx",
	}

	tt := mountInteractionTestSurface(t, ctrl, spec, 720, 720)
	defer tt.Close()
	tt.Frame()
	tt.Frame()

	for _, want := range []string{
		"Workbench Header", "Section One", "Setting Title", "Setting Detail",
		"PickMe", "ListRow:Partner Row", "Delete item?", "CompHeader", "CompTrail",
		"PopTrigger", "CustomPopoverBody", "ReqHookMounted", "MDHook:streaming **reply**",
		"PaneEmpty", "PaneAbove",
	} {
		if !tt.HasText(want) {
			t.Fatalf("expected rendered text %q, texts=%v", want, tt.Texts())
		}
	}

	mu.Lock()
	if listRowCalls == 0 || gotListRow.Selected == nil || !gotListRow.Selected() ||
		gotListRow.Pinned == nil || !gotListRow.Pinned() ||
		gotListRow.Status == nil || gotListRow.Status() != pluginsurface.RowUnread {
		t.Fatalf("unexpected BuildListRow spec: calls=%d spec=%+v", listRowCalls, gotListRow)
	}
	if !gotReq.Others || gotReq.Prefer() != "sess-1" || gotReq.Source("sess-1") != "Partner A" || gotReq.Focus == nil || gotReq.Focus() != 2 {
		t.Fatalf("unexpected BuildRequests opts: others=%v prefer=%q src=%q", gotReq.Others, gotReq.Prefer(), gotReq.Source("sess-1"))
	}
	if gotMD.Streaming == nil || !gotMD.Streaming() {
		t.Fatal("expected BuildMarkdown Streaming callback returning true")
	}
	if !strings.HasSuffix(gotPane.PaneID, "-custom-pane-1") || !gotPane.HidePermission || gotPane.Title != "Partner Chat" {
		t.Fatalf("unexpected BuildChatPane opts: paneID=%q hidePerm=%v title=%q", gotPane.PaneID, gotPane.HidePermission, gotPane.Title)
	}
	mu.Unlock()

	if err := tt.Click("PickMe"); err != nil {
		t.Fatalf("click PlumeChip: %v", err)
	}
	if err := tt.Click("CopyPayload"); err != nil {
		t.Fatalf("click PlumeCopyButton: %v", err)
	}
	tt.Advance(350 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("YesDelete"); err != nil {
		t.Fatalf("click PlumeInlineConfirm: %v", err)
	}
	if err := tt.Click("AttachFile"); err != nil {
		t.Fatalf("click PlumeComposerToolButton: %v", err)
	}
	tt.Frame()
	tt.Frame()

	if !strings.Contains(strings.Join(tt.Texts(), " "), "chip=1|conf=1|sent=0|tool=1") {
		t.Fatalf("expected chip/confirm/tool callbacks fired, texts=%v", tt.Texts())
	}
	// PlumeCopyButton 经 copyWidgetTextAsync 在后台协程异步调用 CopyText，须通过通道限时等待而非立即读变量。
	select {
	case gotCopied := <-copiedCh:
		if gotCopied != "copied-secret-payload" {
			t.Fatalf("expected PlumeCopyButton to copy text, got %q", gotCopied)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for PlumeCopyButton async CopyText callback")
	}
}

func TestAssetImageDecodeWhitelistSecurityAndPluginIsolation(t *testing.T) {
	dir := t.TempDir()
	uiDir := filepath.Join(dir, "ui")
	avatarsDir := filepath.Join(uiDir, "avatars")
	if err := os.MkdirAll(avatarsDir, 0o755); err != nil {
		t.Fatalf("mkdir avatars: %v", err)
	}
	pngBytes := makeTinyTestPNG(t, 24, 24)
	foxPath := filepath.Join(avatarsDir, "fox.png")
	secretPath := filepath.Join(avatarsDir, "secret.png")
	badPath := filepath.Join(avatarsDir, "bad.png")
	linkPath := filepath.Join(avatarsDir, "link.png")
	for _, item := range []struct {
		path string
		data []byte
	}{
		{foxPath, pngBytes},
		{secretPath, pngBytes},
		{badPath, []byte("not-a-valid-png")},
	} {
		if err := os.WriteFile(item.path, item.data, 0o600); err != nil {
			t.Fatalf("write %s: %v", item.path, err)
		}
	}
	if err := os.Symlink(foxPath, linkPath); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	makeDigest := func(rel string, data []byte) pluginapi.AssetDigest {
		sum := sha256.Sum256(data)
		return pluginapi.AssetDigest{Path: rel, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(data))}
	}
	assetsA := []pluginapi.AssetDigest{
		makeDigest("ui/avatars/fox.png", pngBytes),
		makeDigest("ui/avatars/bad.png", []byte("not-a-valid-png")),
		makeDigest("ui/avatars/link.png", pngBytes),
	}

	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				if pluginID == "com.example.a" {
					return uiDir, "gen-a", assetsA, true
				}
				return "", "", nil, false
			},
		},
	})
	defer ctrl.Close()

	// 1. 合法白名单资产支持 asset://avatars/fox.png 异步解码并缓存。
	_, _ = ctrl.assetImages.resolve(&ctrl.host, ctrl.baseCtx, "com.example.a", "asset://avatars/fox.png", 32)
	var bmp *ui.Bitmap
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		var ok bool
		if bmp, ok = ctrl.assetImages.resolve(&ctrl.host, ctrl.baseCtx, "com.example.a", "asset://ui/avatars/fox.png", 32); ok && bmp != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if bmp == nil {
		t.Fatal("expected whitelisted asset://avatars/fox.png to decode into bitmap")
	}

	// 2. 未声明、路径穿越、符号链接与坏图必须全部拦截。
	for _, blocked := range []string{
		"asset://avatars/secret.png",
		"asset://../secret.png",
		"asset://avatars/link.png",
		"asset://avatars/bad.png",
		"file:///etc/hosts",
	} {
		for range 5 {
			if got, ok := ctrl.assetImages.resolve(&ctrl.host, ctrl.baseCtx, "com.example.a", blocked, 32); ok || got != nil {
				t.Fatalf("blocked asset ref %q must not resolve", blocked)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}

	// 3. 跨插件隔离：插件 B 不可读取插件 A 的缓存。
	if got, ok := ctrl.assetImages.resolve(&ctrl.host, ctrl.baseCtx, "com.example.b", "asset://avatars/fox.png", 32); ok || got != nil {
		t.Fatal("plugin B must not read plugin A decoded asset cache")
	}

	// 4. UnmountPluginBefore 清空插件 A 缓存与计数。
	ctrl.UnmountPluginBefore("com.example.a", math.MaxUint64, "disabled")
	var remaining int
	ctrl.assetImages.entries.Range(func(k, _ any) bool {
		if ck, ok := k.(assetImageCacheKey); ok && ck.pluginID == "com.example.a" {
			remaining++
		}
		return true
	})
	if remaining != 0 {
		t.Fatalf("expected UnmountPluginBefore to clear all asset cache entries for plugin A, remaining=%d", remaining)
	}
}

func TestLocalBusPluginIsolationAndUnmountCleanup(t *testing.T) {
	srcSender := `
import { Column, Text } from "mygo/ui"
import { PlumeButton, PlumeHost } from "mygo/go"

export default function SenderView() {
  return (
    <Column style={{ width: "fill", gap: 4 }}>
      <PlumeButton
        text="PublishA"
        onClick={() => {
          PlumeHost.setLocalState("selected", { id: "bot-7" })
          PlumeHost.publishLocal("ping", { n: 42 })
        }}
      />
      <Text>SenderReady</Text>
    </Column>
  )
}
`
	srcReceiver := `
import { Column, Text, createSignal } from "mygo/ui"
import { PlumeHost, onEvent } from "mygo/go"

export default function ReceiverView() {
  const [st, setSt] = createSignal("none")
  const [msg, setMsg] = createSignal("none")
  onEvent("localState", (ev: any) => {
    if (ev?.key === "selected") {
      const cur = PlumeHost.getLocalState("selected")
      setSt(String(cur?.id || ""))
    }
  })
  onEvent("local", (ev: any) => {
    if (ev?.topic === "ping") {
      setMsg(String(ev?.payload?.n || ""))
    }
  })
  return (
    <Column style={{ width: "fill" }}>
      <Text>{() => "st=" + st() + "|msg=" + msg()}</Text>
    </Column>
  )
}
`
	dirA, assetsA := writeStagedTSXFixture(t, map[string]string{
		"Sender.tsx":   srcSender,
		"Receiver.tsx": srcReceiver,
	})
	dirB, assetsB := writeStagedTSXFixture(t, map[string]string{
		"Receiver.tsx": srcReceiver,
	})

	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				switch pluginID {
				case "com.example.a":
					return dirA, "gen-a", assetsA, true
				case "com.example.b":
					return dirB, "gen-b", assetsB, true
				default:
					return "", "", nil, false
				}
			},
			Locale: func() string { return "en" },
			OnError: func(_ string, err error) {
				t.Errorf("unexpected tsx runtime error: %v", err)
			},
		},
	})
	defer ctrl.Close()

	specA1 := MountSpec{PluginID: "com.example.a", Origin: "local", Generation: "gen-a", SurfaceID: "ext:com.example.a:page", SlotID: "page", SlotKind: pluginapi.UISlotPage, UISlot: uischema.SlotPage, Entry: "ui/Sender.tsx"}
	specA2 := MountSpec{PluginID: "com.example.a", Origin: "local", Generation: "gen-a", SurfaceID: "ext:com.example.a:sidebar", SlotID: "sidebar", SlotKind: pluginapi.UISlotPageSidebar, UISlot: uischema.SlotPageSidebar, Entry: "ui/Receiver.tsx"}
	specB1 := MountSpec{PluginID: "com.example.b", Origin: "local", Generation: "gen-b", SurfaceID: "ext:com.example.b:page", SlotID: "page", SlotKind: pluginapi.UISlotPage, UISlot: uischema.SlotPage, Entry: "ui/Receiver.tsx"}

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal, theme.AttachPointerCursor(ui.NewSignal(true)))
		ui.Column().Children(func() {
			ctrl.Render(specA1, false)
			ctrl.Render(specA2, false)
			ctrl.Render(specB1, false)
		})
	}, 480, 320)
	defer tt.Close()
	tt.Frame()

	if err := tt.Click("PublishA"); err != nil {
		t.Fatalf("click PublishA: %v", err)
	}
	tt.Frame()
	tt.Frame()

	texts := tt.Texts()
	var sawA2, sawB1Intact bool
	for _, txt := range texts {
		if txt == "st=bot-7|msg=42" {
			sawA2 = true
		}
		if txt == "st=none|msg=none" {
			sawB1Intact = true
		}
	}
	if !sawA2 || !sawB1Intact {
		t.Fatalf("expected sibling surface A2 updated and foreign plugin B1 isolated, texts=%v", texts)
	}
	if got := ctrl.localStore.get("com.example.b", "selected"); got != nil {
		t.Fatalf("plugin B must not observe plugin A local state, got=%v", got)
	}

	ctrl.UnmountPluginBefore("com.example.a", math.MaxUint64, "disabled")
	if got := ctrl.localStore.get("com.example.a", "selected"); got != nil {
		t.Fatalf("UnmountPluginBefore must clear plugin A local state, got=%v", got)
	}
}

func TestHostQueriesAmbientSignalsThemeTokensAndTypeDefs(t *testing.T) {
	src := `
import { Column, Text } from "mygo/ui"
import { PlumeHost, useSignal } from "mygo/go"

export default function AmbientQueryView() {
  const [th] = useSignal<any>("theme")
  const [fs] = useSignal<number>("fontSize")
  const [pm] = useSignal<string>("permissionMode")
  const models = PlumeHost.models()
  const defModel = PlumeHost.defaultModel()
  const projects = PlumeHost.projects()
  return (
    <Column style={{ width: "fill" }}>
      <Text>
        {() =>
          "m=" + String(models.length) + ":" + (models[0]?.id || "") +
          "|def=" + defModel +
          "|p=" + String(projects.length) + ":" + (projects[0]?.name || "") +
          "|fs=" + String(fs()) +
          "|pm=" + pm() +
          "|sbg=" + String(Boolean(th().settingsBg)) +
          "|bub=" + String(Boolean(th().bubbleUserBg)) +
          "|rb=" + String(Number(th().radiusBubble || 0) > 0) +
          "|dm=" + String(typeof th().darkMix === "number")
        }
      </Text>
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"AmbientQueryView.tsx": src})
	fsSig := ui.NewSignal(float32(15))
	pmSig := ui.NewSignal("auto")

	ctrl := NewControllerFromAdapter(AdapterDeps{
		StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
			return uiDir, "gen-q", assets, pluginID == "com.example.q"
		},
		MountUI: func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
			return nil, "inst-q", nil
		},
		ChatPane: func() ChatPaneBridge {
			return ChatPaneBridge{
				FontSize:       fsSig.Get,
				PermissionMode: pmSig.Get,
				ModelCatalog: func() ModelCatalogSnapshot {
					return ModelCatalogSnapshot{
						DefaultModel: "gpt-5",
						Models: []kit.ModelPickerOption{
							{ID: "gpt-5", ModelID: "gpt-5", Name: "GPT-5", Provider: "OpenAI", Window: "128K"},
						},
					}
				},
				Projects: func() []HostProjectInfo {
					return []HostProjectInfo{{ID: "p1", Name: "Plume", Path: "/workspace/plume"}}
				},
			}
		},
		Locale: func() string { return "en" },
		OnError: func(_ string, err error) {
			t.Errorf("unexpected tsx runtime error: %v", err)
		},
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.example.q",
		Origin:     "local",
		Generation: "gen-q",
		SurfaceID:  "ext:com.example.q:page",
		SlotID:     "page",
		SlotKind:   pluginapi.UISlotPage,
		UISlot:     uischema.SlotPage,
		Entry:      "ui/AmbientQueryView.tsx",
	}

	tt := mountInteractionTestSurface(t, ctrl, spec, 520, 240)
	defer tt.Close()
	tt.Frame()
	tt.Frame()

	want := "m=1:gpt-5|def=gpt-5|p=1:Plume|fs=15|pm=auto|sbg=true|bub=true|rb=true|dm=true"
	if !tt.HasText(want) {
		t.Fatalf("expected ambient signals, host queries and theme tokens %q, texts=%v", want, tt.Texts())
	}

	// 动态更新 fontSize 与 permissionMode 应自动反映至 TSX 信号。
	fsSig.Set(17)
	pmSig.Set("bypass")
	tt.Frame()
	tt.Frame()
	wantUpdated := "m=1:gpt-5|def=gpt-5|p=1:Plume|fs=17|pm=bypass|sbg=true|bub=true|rb=true|dm=true"
	if !tt.HasText(wantUpdated) {
		t.Fatalf("expected reactive fontSize/permissionMode update %q, texts=%v", wantUpdated, tt.Texts())
	}

	dts, err := GeneratePluginTypeDefs()
	if err != nil {
		t.Fatalf("GeneratePluginTypeDefs: %v", err)
	}
	for _, sym := range []string{
		"PlumeActionRow", "PlumeCopyButton", "PlumeGrowingReply",
		"PlumeSectionBlock", "PlumeSectionHeader", "PlumeSectionSlot", "PlumeSettingRow", "PlumeChip",
		"PlumeComposer", "PlumeComposerSlot", "PlumeComposerToolButton", "PlumeInlineConfirm",
		"PlumeListRow", "PlumeChatSlot", "PlumePopoverSlot",
		"getLocalState", "setLocalState", "publishLocal",
		"models", "defaultModel", "projects",
		"fontSize", "permissionMode", "settingsBg", "bubbleUserBg", "radiusBubble", "darkMix",
	} {
		if !strings.Contains(dts, sym) {
			t.Fatalf("expected GeneratePluginTypeDefs to contain %q", sym)
		}
	}
	for _, banned := range []string{"PlumeSlot", "scopeKey", "virtualRow"} {
		if strings.Contains(dts, banned) {
			t.Fatalf("GeneratePluginTypeDefs must not export removed symbol %q", banned)
		}
	}
}
