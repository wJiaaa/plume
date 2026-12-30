// media_widgets_test.go 验证 PlumeFileDrop 与 PlumeHost.pickImage 在异步选图超过手势窗口后的瞬态激活刷新与安全边界。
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

func TestMediaImportRefreshesGestureAfterDialogDelay(t *testing.T) {
	src := `
import { Column, Row, Text, createSignal } from "mygo/ui"
import { PlumeHost, PlumeButton, PlumeFileDrop } from "mygo/go"

export default function MediaGestureView() {
  const [dropState, setDropState] = createSignal("drop:idle")
  const [bridgeState, setBridgeState] = createSignal("bridge:idle")
  let dropSeq = 0
  let bridgeSeq = 0

  const commitAfterImport = async (prefix: string, seq: number, res: any, setOut: (v: string) => void) => {
    try {
      const ref = String(res?.imageRef || "")
      const out = await PlumeHost.rpcWithGesture("studio.setBackdrop", { imageRef: ref, from: prefix })
      setOut(prefix + "#" + seq + ":ok:" + ref + ":" + String(out?.token || ""))
    } catch (e: any) {
      setOut(prefix + "#" + seq + ":err:" + String(e?.message ?? e))
    }
  }

  const runBridgePick = async () => {
    const seq = ++bridgeSeq
    try {
      const res = await PlumeHost.pickImage()
      await commitAfterImport("bridge", seq, res, setBridgeState)
    } catch (e: any) {
      setBridgeState("bridge#" + seq + ":pickerr:" + String(e?.message ?? e))
    }
  }

  return (
    <Column style={{ width: "fill", gap: 8, padding: 8 }}>
      <Text>{() => dropState()}</Text>
      <Text>{() => bridgeState()}</Text>
      <Row style={{ width: "fill", gap: 8, align: "center" }}>
        <PlumeFileDrop
          key="bg-drop"
          compact
          uploadLabel="Pick Wallpaper"
          dropHint="Drop image"
          onResult={(res: any) => {
            const seq = ++dropSeq
            void commitAfterImport("drop", seq, res, setDropState)
          }}
        />
        <PlumeButton
          text="Bridge Pick"
          tone="card"
          size="sm"
          onClick={() => {
            void runBridgePick()
          }}
        />
      </Row>
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"MediaGestureView.tsx": src})

	pendingImports := make(chan func(FileImportResult), 8)
	var seq atomic.Uint64
	var gestureSeq atomic.Int32
	localeSig := ui.NewSignal("en")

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
				from, _ := body["from"].(string)
				return pluginapi.UIRPCResponse{
					Result: json.RawMessage(`{"token":"` + from + `-` + tok + `"}`),
				}, nil
			},
			IssueGesture: func(pluginID, instanceGen, surfaceID, actionID, _ string) string {
				if pluginID != "com.plumeai.skin-studio" || instanceGen != "inst-1" || actionID != "studio.setBackdrop" {
					t.Errorf("unexpected gesture mint params: %s %s %s %s", pluginID, instanceGen, surfaceID, actionID)
				}
				if gestureSeq.Add(1) == 1 {
					return "tok1"
				}
				return "tok2"
			},
			Locale: localeSig.Get,
		},
		Media: MediaHost{
			ImportImage: func(_ string, _ string, _ string, _ []string, deliver func(FileImportResult)) {
				pendingImports <- deliver
			},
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
		Entry:      "ui/MediaGestureView.tsx",
		Title:      "Skin Studio",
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

	waitImport := func() func(FileImportResult) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			select {
			case deliver := <-pendingImports:
				return deliver
			default:
				tt.Frame()
				time.Sleep(5 * time.Millisecond)
			}
		}
		t.Fatal("timed out waiting for ImportImage trigger")
		return nil
	}

	rec := ctrl.surfaces[spec.SurfaceID]
	if rec == nil {
		t.Fatalf("expected live surfaceRecord for %q", spec.SurfaceID)
	}
	expireGestureWindow := func() {
		expired := time.Now().Add(-trustedGestureWindow - time.Second).UnixNano()
		rec.lastTrustedInputNano.Store(expired)
	}

	// 1. PlumeFileDrop：模拟在系统选图框停留超过 2s 后确认选中图片，必须刷新瞬态激活并成功提交 rpcWithGesture。
	if err := tt.Click("Pick Wallpaper"); err != nil {
		t.Fatalf("click Pick Wallpaper: %v", err)
	}
	deliverDropOK := waitImport()
	expireGestureWindow()
	deliverDropOK(FileImportResult{Status: "ok", ImageRef: "chat-1700000000000-1.png", FileName: "wall.png"})
	waitText("drop#1:ok:chat-1700000000000-1.png:drop-tok1")

	// 2. PlumeFileDrop：选图取消、导入失败或空 imageRef 均不得刷新手势窗口，后续 rpcWithGesture 必须被拒。
	for i, tc := range []struct {
		name string
		res  FileImportResult
	}{
		{name: "canceled", res: FileImportResult{Status: "canceled"}},
		{name: "error", res: FileImportResult{Status: "error", Error: "unsupported format"}},
		{name: "empty_ref", res: FileImportResult{Status: "ok", ImageRef: "   "}},
	} {
		if err := tt.Click("Pick Wallpaper"); err != nil {
			t.Fatalf("click Pick Wallpaper (%s): %v", tc.name, err)
		}
		deliver := waitImport()
		expireGestureWindow()
		deliver(tc.res)
		waitText("drop#" + string(rune('2'+i)) + ":err:user gesture required")
	}

	// 3. PlumeHost.pickImage：模拟系统选图框停留超过 2s 后返回 ok，Promise 续体中的 rpcWithGesture 必须成功。
	if err := tt.Click("Bridge Pick"); err != nil {
		t.Fatalf("click Bridge Pick: %v", err)
	}
	deliverBridgeOK := waitImport()
	expireGestureWindow()
	deliverBridgeOK(FileImportResult{Status: "ok", ImageRef: "chat-1700000000000-2.png", FileName: "bridge.png"})
	waitText("bridge#1:ok:chat-1700000000000-2.png:bridge-tok2")

	// 4. PlumeHost.pickImage：用户取消选图后，Promise 续体不得借此获得手势权限。
	if err := tt.Click("Bridge Pick"); err != nil {
		t.Fatalf("click Bridge Pick (cancel): %v", err)
	}
	deliverBridgeCancel := waitImport()
	expireGestureWindow()
	deliverBridgeCancel(FileImportResult{Status: "canceled"})
	waitText("bridge#2:err:user gesture required")

	// 5. 已关闭表面收到迟到的 ok 导入回传不得刷新手势时间戳或触发崩溃。
	if err := tt.Click("Pick Wallpaper"); err != nil {
		t.Fatalf("click Pick Wallpaper (closed): %v", err)
	}
	deliverAfterClose := waitImport()
	expireGestureWindow()
	beforeClosedTS := rec.lastTrustedInputNano.Load()
	ctrl.UnmountSurface(spec.SurfaceID, "modal_closed")
	deliverAfterClose(FileImportResult{Status: "ok", ImageRef: "chat-1700000000000-3.png", FileName: "late.png"})
	if got := rec.lastTrustedInputNano.Load(); got != beforeClosedTS {
		t.Fatalf("closed surface must not refresh trusted input timestamp: before=%d after=%d", beforeClosedTS, got)
	}
	if rec.hasRecentTrustedInput() {
		t.Fatal("closed surface must not hold recent trusted input after late import")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked signal reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected static effects: %v", se)
	}
	if !strings.Contains(strings.Join(tt.Texts(), " "), "bridge#2:err:user gesture required") {
		t.Fatalf("unexpected final texts=%q", tt.Texts())
	}
}
