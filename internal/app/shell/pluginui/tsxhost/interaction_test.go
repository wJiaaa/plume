// interaction_test.go 验证 PlumeHost.copyText、pickFiles、pickDirectory 与 PlumeFileDropZone 的手势鉴权、延迟刷新与限额拦截。
package tsxhost

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/ui/tokens/theme"
)

func TestInteractionBridgeCopyPickAndDropZone(t *testing.T) {
	src := `
import { Column, Row, Text, createSignal } from "mygo/ui"
import { PlumeHost, PlumeButton, PlumeFileDropZone } from "mygo/go"

export default function InteractionView() {
  const [status, setStatus] = createSignal("idle")

  const runCopy = async () => {
    try {
      await PlumeHost.copyText("ops@example.com")
      setStatus("copy:ok")
    } catch (e: any) {
      setStatus("copy:err:" + String(e?.message ?? e))
    }
  }

  const runPickFiles = async () => {
    try {
      const res = await PlumeHost.pickFiles({ title: "Pick XLSX", extensions: ["xlsx"], multiple: true })
      if (res.status !== "ok") {
        setStatus("files:" + res.status)
        return
      }
      const out = await PlumeHost.rpcWithGesture("ops.import", { paths: res.paths })
      setStatus("files:ok:" + String(out?.count || 0))
    } catch (e: any) {
      setStatus("files:err:" + String(e?.message ?? e))
    }
  }

  const runPickDir = async () => {
    try {
      const res = await PlumeHost.pickDirectory({ title: "Pick Dir" })
      setStatus("dir:" + res.status + ":" + String((res.paths || []).join(",")))
    } catch (e: any) {
      setStatus("dir:err:" + String(e?.message ?? e))
    }
  }

  return (
    <Column style={{ width: "fill", gap: 8, padding: 8 }}>
      <Text>{() => status()}</Text>
      <Row style={{ width: "fill", gap: 8 }}>
        <PlumeButton text="Copy Host" onClick={() => { void runCopy() }} />
        <PlumeButton text="Pick Files" onClick={() => { void runPickFiles() }} />
        <PlumeButton text="Pick Dir" onClick={() => { void runPickDir() }} />
      </Row>
      <PlumeFileDropZone
        key="ops-drop"
        uploadLabel="Upload Local"
        dropHint="Drop files here"
        extensions="xlsx,csv"
        multiple
        onResult={(res: any) => {
          setStatus("drop:" + String(res?.status || "") + ":" + String((res?.paths || []).length))
        }}
      />
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"InteractionView.tsx": src})
	var copied atomic.Value
	var gotDirFlag atomic.Bool
	var seq atomic.Uint64
	pendingPick := make(chan func(PathPickResult), 8)

	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-1", assets, pluginID == "com.example.ops"
			},
			AllocateMountSeq: func() uint64 { return seq.Add(1) },
			MountUI: func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
				return nil, "inst-1", nil
			},
			InvokeUIRPC: func(_ context.Context, _ string, _ string, _ uint64, req pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
				var body struct {
					Paths []string `json:"paths"`
					Token string   `json:"gestureToken"`
				}
				_ = json.Unmarshal(req.Args, &body)
				if body.Token == "" {
					return pluginapi.UIRPCResponse{}, context.Canceled
				}
				raw, _ := json.Marshal(map[string]any{"count": len(body.Paths)})
				return pluginapi.UIRPCResponse{Result: raw}, nil
			},
			IssueGesture: func(_, _, _, _, _ string) string { return "tok-ok" },
			Locale:       func() string { return "en" },
		},
		Interaction: InteractionHost{
			CopyText: func(_ context.Context, pluginID, text string) error {
				copied.Store(pluginID + ":" + text)
				return nil
			},
		},
		Media: MediaHost{
			PickPaths: func(_ string, _ string, _ string, opts PathPickOptions, deliver func(PathPickResult)) {
				gotDirFlag.Store(opts.Directory)
				pendingPick <- deliver
			},
			AuthorizeDroppedFiles: func(_ string, _ string, _ string, paths []string, deliver func(PathPickResult)) {
				deliver(PathPickResult{Status: "ok", Paths: paths})
			},
		},
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.example.ops",
		Origin:     "local",
		Generation: "gen-1",
		SurfaceID:  "ext:com.example.ops:page",
		SlotID:     "page",
		SlotKind:   pluginapi.UISlotPage,
		UISlot:     uischema.SlotPage,
		Entry:      "ui/InteractionView.tsx",
		Title:      "Ops",
	}

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal, theme.AttachPointerCursor(ui.NewSignal(true)))
		ctrl.Render(spec, true)
	}, 640, 320)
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
	waitPick := func() func(PathPickResult) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			select {
			case deliver := <-pendingPick:
				return deliver
			default:
				tt.Frame()
				time.Sleep(5 * time.Millisecond)
			}
		}
		t.Fatal("timed out waiting for PickPaths trigger")
		return nil
	}

	rec := ctrl.surfaces[spec.SurfaceID]
	if rec == nil {
		t.Fatal("expected live surface record")
	}

	// 1. 直接无手势调用必须被拒绝。
	if err := rec.bridge.CopyText(context.Background(), "bad"); err == nil || !strings.Contains(err.Error(), "user gesture required") {
		t.Fatalf("expected gesture rejection for CopyText, got %v", err)
	}
	if _, err := rec.bridge.PickFiles(context.Background(), PathPickOptions{}); err == nil || !strings.Contains(err.Error(), "user gesture required") {
		t.Fatalf("expected gesture rejection for PickFiles, got %v", err)
	}
	if _, err := rec.bridge.PickDirectory(context.Background(), PathPickOptions{}); err == nil || !strings.Contains(err.Error(), "user gesture required") {
		t.Fatalf("expected gesture rejection for PickDirectory, got %v", err)
	}
	if err := rec.bridge.CopyText(context.Background(), strings.Repeat("x", MaxClipboardCopyBytes+1)); err == nil {
		t.Fatal("expected oversized clipboard text rejection")
	}

	// 2. 点击复制写入剪贴板。
	if err := tt.Click("Copy Host"); err != nil {
		t.Fatalf("click Copy Host: %v", err)
	}
	waitText("copy:ok")
	if got, _ := copied.Load().(string); got != "com.example.ops:ops@example.com" {
		t.Fatalf("unexpected copied text: %q", got)
	}

	// 3. 选择文件超过 2s 后返回 ok，必须刷新瞬态手势以便紧跟的 rpcWithGesture 成功。
	if err := tt.Click("Pick Files"); err != nil {
		t.Fatalf("click Pick Files: %v", err)
	}
	deliverFiles := waitPick()
	if gotDirFlag.Load() {
		t.Fatal("PickFiles must set Directory=false")
	}
	rec.lastTrustedInputNano.Store(time.Now().Add(-trustedGestureWindow - time.Second).UnixNano())
	deliverFiles(PathPickResult{Status: "ok", Paths: []string{"/tmp/hosts.xlsx", "/tmp/other.xlsx"}})
	waitText("files:ok:2")

	// 4. 选择目录。
	if err := tt.Click("Pick Dir"); err != nil {
		t.Fatalf("click Pick Dir: %v", err)
	}
	deliverDir := waitPick()
	if !gotDirFlag.Load() {
		t.Fatal("PickDirectory must set Directory=true")
	}
	deliverDir(PathPickResult{Status: "ok", Paths: []string{"/tmp/downloads"}})
	waitText("dir:ok:/tmp/downloads")

	// 5. PlumeFileDropZone 点击上传按钮。
	if err := tt.Click("Upload Local"); err != nil {
		t.Fatalf("click Upload Local: %v", err)
	}
	deliverZone := waitPick()
	deliverZone(PathPickResult{Status: "ok", Paths: []string{"/tmp/a.csv"}})
	waitText("drop:ok:1")

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked signal reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected static effects: %v", se)
	}
}
