// mount_backoff_test.go 验证原生轻槽位与内置原生视图在 MountUI 失败时按指数退避冷却，且在成功、换代或清理后即时复位。
package pluginui

import (
	"context"
	"encoding/json"
	"errors"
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

func TestEnsureNativeSlotMountedExponentialBackoffAndReset(t *testing.T) {
	rt := newFakeRuntime()
	var mountErrMu sync.Mutex
	var mountErr error = pluginapi.NewError(pluginapi.CodeBusy, "maximum running plugin processes reached")
	errReported := make(chan error, 16)

	rt.mountFn = func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
		mountErrMu.Lock()
		err := mountErr
		mountErrMu.Unlock()
		if err != nil {
			return nil, "", err
		}
		return json.RawMessage(`{"ok":true}`), "inst-1", nil
	}

	var clockMu sync.Mutex
	now := time.Date(2026, 12, 16, 1, 0, 0, 0, time.UTC)
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	mgr := NewManager(ManagerConfig{
		Runtime: rt,
		OnError: func(_ string, err error) {
			errReported <- err
		},
	})
	t.Cleanup(mgr.Close)
	mgr.nowFn = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}

	// 1. 首次失败后进入 2s 冷却，窗口内连续调用绝不重入 MountUI。
	mgr.EnsureNativeSlotMounted("com.demo.quote", "gen1", "welcome", "ext:com.demo.quote:welcome", pluginapi.UISlotWelcomeLine)
	<-rt.mountCh
	<-errReported

	for i := 0; i < 5; i++ {
		mgr.EnsureNativeSlotMounted("com.demo.quote", "gen1", "welcome", "ext:com.demo.quote:welcome", pluginapi.UISlotWelcomeLine)
	}
	select {
	case req := <-rt.mountCh:
		t.Fatalf("unexpected retry during 2s backoff window: %+v", req)
	case <-time.After(40 * time.Millisecond):
	}

	// 2. 满 2s 后允许第 2 次尝试；再失败则退避翻倍至 4s，前进 3s 仍不得重入。
	advance(mountBackoffBase)
	mgr.EnsureNativeSlotMounted("com.demo.quote", "gen1", "welcome", "ext:com.demo.quote:welcome", pluginapi.UISlotWelcomeLine)
	<-rt.mountCh
	<-errReported

	advance(3 * time.Second)
	mgr.EnsureNativeSlotMounted("com.demo.quote", "gen1", "welcome", "ext:com.demo.quote:welcome", pluginapi.UISlotWelcomeLine)
	select {
	case req := <-rt.mountCh:
		t.Fatalf("unexpected retry before 4s exponential backoff elapsed: %+v", req)
	case <-time.After(40 * time.Millisecond):
	}

	// 3. 换代或 ClearNativeMounts 必须立即清零冷却，允许即刻重新挂载。
	mgr.ClearNativeMounts("com.demo.quote", 0, 0)
	mountErrMu.Lock()
	mountErr = nil
	mountErrMu.Unlock()
	mgr.EnsureNativeSlotMounted("com.demo.quote", "gen1", "welcome", "ext:com.demo.quote:welcome", pluginapi.UISlotWelcomeLine)
	select {
	case <-rt.mountCh:
	case <-time.After(time.Second):
		t.Fatal("expected immediate MountUI retry after ClearNativeMounts")
	}
}

func TestEnsureNativeViewMountedBackoffOnMountFailure(t *testing.T) {
	rt := newFakeRuntime()
	var attempts atomic.Int32
	errReported := make(chan error, 8)
	rt.mountFn = func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
		attempts.Add(1)
		return nil, "", pluginapi.NewError(pluginapi.CodeBusy, "maximum running plugin processes reached")
	}

	var clockMu sync.Mutex
	now := time.Date(2026, 12, 16, 1, 0, 0, 0, time.UTC)

	mgr := NewManager(ManagerConfig{
		Runtime: rt,
		OnError: func(_ string, err error) {
			errReported <- err
		},
	})
	t.Cleanup(mgr.Close)
	mgr.nowFn = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}

	nvCtx := NativeViewContext{
		PluginID:   "com.demo.nv",
		Generation: "gen1",
		Slot:       pluginapi.UISlotPanel,
		SlotID:     "panel",
		SurfaceID:  "ext:com.demo.nv:panel:1",
	}
	if _, ok := mgr.EnsureNativeViewMounted(nvCtx); !ok {
		t.Fatal("expected initial EnsureNativeViewMounted to succeed")
	}
	<-rt.mountCh
	<-errReported

	// 冷却期内重复挂载直接被退避拦截，不再派生 MountUI 协程。
	if _, ok := mgr.EnsureNativeViewMounted(nvCtx); ok {
		t.Fatal("expected EnsureNativeViewMounted to be gated during backoff window")
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("expected exactly 1 MountUI attempt during cooldown, got %d", got)
	}

	// 换代后立即放行重新挂载。
	nvCtx.Generation = "gen2"
	if _, ok := mgr.EnsureNativeViewMounted(nvCtx); !ok {
		t.Fatal("expected EnsureNativeViewMounted to retry immediately on new generation")
	}
	<-rt.mountCh
	<-errReported
	if got := attempts.Load(); got != 2 {
		t.Fatalf("expected 2nd MountUI attempt on gen2, got %d", got)
	}

	// 非限流瞬态错误允许内置原生视图立即重试 1 次，但连续第 2 次失败必须进入 2s 退避冷却。
	var transientAttempts atomic.Int32
	rt2 := newFakeRuntime()
	errCh2 := make(chan error, 8)
	rt2.mountFn = func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
		transientAttempts.Add(1)
		return nil, "", errors.New("transient mount rejection")
	}
	mgr2 := NewManager(ManagerConfig{
		Runtime: rt2,
		OnError: func(_ string, err error) { errCh2 <- err },
	})
	t.Cleanup(mgr2.Close)
	mgr2.nowFn = func() time.Time { return now }

	transientCtx := NativeViewContext{
		PluginID: "plume.worktree", Generation: "gen1", Slot: pluginapi.UISlotNativeSettings, SlotID: "settings", SurfaceID: "ext:plume.worktree:settings:transient",
	}
	if _, ok := mgr2.EnsureNativeViewMounted(transientCtx); !ok {
		t.Fatal("expected 1st transient attempt to start")
	}
	<-rt2.mountCh
	<-errCh2
	if _, ok := mgr2.EnsureNativeViewMounted(transientCtx); !ok {
		t.Fatal("expected 1 immediate retry for non-busy transient native view error")
	}
	<-rt2.mountCh
	<-errCh2
	if _, ok := mgr2.EnsureNativeViewMounted(transientCtx); ok {
		t.Fatal("expected backoff gating after 2 consecutive non-busy native view failures")
	}
	if got := transientAttempts.Load(); got != 2 {
		t.Fatalf("expected exactly 2 attempts before backoff, got %d", got)
	}
}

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
	mgr.unmountPluginTracked(auxID, 1)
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
