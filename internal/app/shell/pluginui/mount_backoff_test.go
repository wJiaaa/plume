// mount_backoff_test.go 验证跨外部 TSX 与声明式轻槽位重挂期间 MountSeq 全局单调递增且旧水位清理不误伤新挂载。
package pluginui

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/markdownstyle"
	"plume/internal/ui/tokens/theme"
)

func TestMountSeqMonotonicAcrossTSXAndDeclarativeRemount(t *testing.T) {
	mgr, rt, _ := newTestHarness(t)

	var seqMu sync.Mutex
	surfaceSeq := map[string]uint64{}
	unmountedSeq := map[string]uint64{}
	unmountNotified := make(chan string, 8)
	var listCalls atomic.Int32

	rt.mountFn = func(_ context.Context, _ string, req pluginapi.UIMountRequest) (json.RawMessage, string, error) {
		seqMu.Lock()
		defer seqMu.Unlock()
		if req.MountSeq > 0 {
			if req.MountSeq < surfaceSeq[req.SurfaceID] || req.MountSeq <= unmountedSeq[req.SurfaceID] {
				return nil, "", pluginapi.NewError(pluginapi.CodeCancelled, "ui mount request is stale or superseded")
			}
			surfaceSeq[req.SurfaceID] = req.MountSeq
		}
		return json.RawMessage(`{"ok":true}`), "inst:com.plumeai.gallery:1", nil
	}
	rt.unmountFn = func(_, _ string, body pluginapi.UIUnmountBody) error {
		seqMu.Lock()
		if body.MountSeq > unmountedSeq[body.SurfaceID] {
			unmountedSeq[body.SurfaceID] = body.MountSeq
		}
		seqMu.Unlock()
		unmountNotified <- body.SurfaceID
		return nil
	}
	rt.rpcFn = func(_ string, req pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
		if req.Method == "gallery.list" {
			n := listCalls.Add(1)
			if n == 1 {
				return pluginapi.UIRPCResponse{Result: json.RawMessage(`{"label":"gallery-first"}`)}, nil
			}
			return pluginapi.UIRPCResponse{Result: json.RawMessage(`{"label":"gallery-remounted"}`)}, nil
		}
		return pluginapi.UIRPCResponse{Result: json.RawMessage(`{}`)}, nil
	}

	const galleryID = "com.plumeai.gallery"
	const auxID = "com.acme.tsx-aux"
	gallerySrc := `
import { Column, Text, createSignal } from "mygo/ui"
import { PlumeHost } from "mygo/go"
function Banner(props: { status: () => string }) {
  return <Text>{() => props.status()}</Text>
}
export default function GalleryView() {
  const [status, setStatus] = createSignal("loading")
  void PlumeHost.rpc("gallery.list", {}).then(
    (res: any) => setStatus(String(res?.label || "empty")),
    (err: any) => setStatus("err:" + String(err?.message || err)),
  )
  return <Column><Banner status={status} /></Column>
}
`
	auxSrc := `
import { Text } from "mygo/ui"
export default function AuxView() {
  return <Text>aux-ready</Text>
}
`
	stageTSXSourceFixture(t, rt, galleryID, "gen-1", "GalleryPage.tsx", gallerySrc)
	stageTSXSourceFixture(t, rt, auxID, "gen-1", "Aux.tsx", auxSrc)

	galleryEntry := ExternalSlotEntry{
		PluginID: galleryID, DisplayName: "Gallery", Generation: "gen-1", Origin: "local",
		Slot: pluginapi.UISlotDecl{
			Kind: pluginapi.UISlotPage, ID: "gallery", Title: "Gallery",
			Presentation: pluginapi.PresentationTSX, Entry: "ui/GalleryPage.tsx",
		},
	}
	auxEntry := ExternalSlotEntry{
		PluginID: auxID, DisplayName: "Aux", Generation: "gen-1", Origin: "local",
		Slot: pluginapi.UISlotDecl{
			Kind: pluginapi.UISlotPage, ID: "aux", Title: "Aux",
			Presentation: pluginapi.PresentationTSX, Entry: "ui/Aux.tsx",
		},
	}
	catalog := []ExternalSlotEntry{galleryEntry, auxEntry}
	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager:   mgr,
		Surfaces:  pluginsurface.NewState(nil),
		CatalogFn: func() []ExternalSlotEntry { return catalog },
	})
	defer adapter.CloseTSXHost()

	gallerySID := externalSlotKey(galleryID, "gallery")
	auxSID := externalSlotKey(auxID, "aux")
	showGallery := ui.NewSignal(true)
	showAux := ui.NewSignal(true)

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(
			pal,
			theme.AttachPointerCursor(ui.NewSignal(true)),
			markdownstyle.Attach(markdownstyle.StaticReader(markdownstyle.DefaultProfile())),
		)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Show(showAux.Get, func() {
				adapter.mountTSXSlot(auxEntry, auxSID, uischema.SlotPage, "sess-1", "", false, nil, false)
			})
			ui.Show(showGallery.Get, func() {
				adapter.mountTSXSlot(galleryEntry, gallerySID, uischema.SlotPage, "sess-1", "", false, nil, true)
			})
		})
	}, 640, 420)
	defer tt.Close()

	waitForText := func(want string) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			if tt.HasText(want) {
				return
			}
			tt.Advance(10 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %q; texts=%q", want, tt.Texts())
	}

	// 1. 两个 TSX 页面挂载后 mountSeqAtomic 已推进至 >= 2。
	waitForText("gallery-first")
	tsxSeqBefore := mgr.CurrentMountSeq()
	if tsxSeqBefore < 2 {
		t.Fatalf("expected TSX mounts to advance CurrentMountSeq >= 2, got %d", tsxSeqBefore)
	}

	// 2. 切离画廊页面触发 UnmountUI，登记 unmountedSeq[gallerySID] >= 2。
	showGallery.Set(false)
	tt.Frame()
	for {
		select {
		case sid := <-unmountNotified:
			if sid == gallerySID {
				goto unmounted
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for gallery TSX UnmountUI")
		}
	}
unmounted:

	// 3. 挂载声明式轻槽位并写入 SlotMeta：不得将 mountSeqAtomic 回退到更小值，也不得给新槽位打上过期旧序号。
	mgr.EnsureNativeSlotMounted("com.demo.quote", "gen-1", "welcome", "ext:com.demo.quote:welcome", pluginapi.UISlotWelcomeLine)
	for {
		select {
		case declReq := <-rt.mountCh:
			if declReq.SurfaceID != "ext:com.demo.quote:welcome" {
				continue
			}
			if declReq.MountSeq <= tsxSeqBefore {
				t.Fatalf("declarative MountSeq rolled backwards: got %d, want > %d", declReq.MountSeq, tsxSeqBefore)
			}
			goto declMounted
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for declarative slot MountUI")
		}
	}
declMounted:
	mgr.SetSlotBadge(auxID, "aux", 5)
	mgr.UnmountPluginTracked(auxID, 1)
	if meta, ok := mgr.SlotMeta(auxID, "aux"); !ok || !meta.HasBadge || meta.BadgeCount != 5 {
		t.Fatalf("expected newer TSX slotMeta preserved across older cutoff cleanup, ok=%v got=%+v", ok, meta)
	}

	// 4. 重新切回画廊页面：必须分配严格递增的新 MountSeq，绝不触发 stale or superseded。
	showGallery.Set(true)
	waitForText("gallery-remounted")

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected static effects: %v", se)
	}
}
