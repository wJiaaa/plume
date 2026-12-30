// lifecycle_boundary_test.go 验证 htmlhost.Manager 按实例代际与 MountSeq 水位隔离清理，
// 防止旧实例迟到停止或挂载失败重挂误伤新代际外置 HTML 页面、声明式轻槽位与 PTY 终端中继。
package htmlhost

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"
)

func TestClearStoppedInstanceMountsIsolatesGenerationAndTerminalRelays(t *testing.T) {
	rt := newFakeRuntime()
	genCh := make(chan string, 4)
	rt.mountFn = func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
		return nil, <-genCh, nil
	}
	var created []*fakeWebView
	mgr := NewManager(ManagerConfig{
		Runtime: rt,
		WebViewFactory: func(_ *mygo.Window, opts mygo.WebViewOptions) (WebViewHandle, error) {
			wv := newFakeWebView(opts)
			created = append(created, wv)
			return wv, nil
		},
	})
	t.Cleanup(mgr.Close)

	const pid = "com.demo.ops"
	const surfGen2 = "ext:com.demo.ops:page"
	const surfInFlight = "ext:com.demo.ops:sidebar"

	genCh <- "inst:com.demo.ops:2"
	instGen2, err := mgr.EnsureMounted(nil, SurfaceDescriptor{
		PluginID: pid, Generation: "v1", SurfaceID: surfGen2, SlotID: "page", Slot: uischema.SlotPage, Entry: "ui/page.html",
	})
	if err != nil || instGen2.mountSeq == 0 {
		t.Fatalf("expected gen2 html mount, err=%v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	gotGen, gotSeq, err := mgr.WaitSurfaceIdentity(ctx, pid, surfGen2)
	if err != nil || gotGen != "inst:com.demo.ops:2" || gotSeq != instGen2.mountSeq {
		t.Fatalf("unexpected committed identity: gen=%q seq=%d err=%v", gotGen, gotSeq, err)
	}

	pty := newFakePTYConn()
	t.Cleanup(func() { _ = pty.Close() })
	termConn := mgr.BorrowTerminalRelay(pid, "conn-gen2", pty)
	if termConn == nil {
		t.Fatal("BorrowTerminalRelay returned nil")
	}

	inFlightStarted := make(chan struct{})
	inFlightRelease := make(chan struct{})
	rt.mountFn = func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
		close(inFlightStarted)
		<-inFlightRelease
		return nil, "inst:com.demo.ops:2", nil
	}
	instFlight, err := mgr.EnsureMounted(nil, SurfaceDescriptor{
		PluginID: pid, Generation: "v1", SurfaceID: surfInFlight, SlotID: "sidebar", Slot: uischema.SlotPanel, Entry: "ui/sidebar.html",
	})
	if err != nil || instFlight.mountSeq == 0 {
		t.Fatalf("expected in-flight html mount, err=%v", err)
	}
	<-inFlightStarted

	mgr.ClearStoppedInstanceMounts(pid, 1, 2)
	mgr.ClearStoppedInstanceMounts(pid, 1, 0)

	if _, gen, seq, alive := mgr.ActiveSurfaceIdentity(surfGen2); !alive || gen != "inst:com.demo.ops:2" || seq != instGen2.mountSeq {
		t.Fatalf("stale gen1 stop harmed gen2 html view: alive=%v gen=%q seq=%d", alive, gen, seq)
	}
	if _, ok := mgr.Instance(surfInFlight); !ok {
		t.Fatal("stale gen1 stop must not cancel uncommitted newer html mount")
	}
	go func() { _, _ = pty.pw.Write([]byte("gen2-ok")) }()
	if got := readExactWithin(t, termConn, len("gen2-ok")); got != "gen2-ok" {
		t.Fatalf("stale gen1 stop must not break gen2 terminal relay, got=%q", got)
	}

	close(inFlightRelease)
	if g, s, wErr := mgr.WaitSurfaceIdentity(ctx, pid, surfInFlight); wErr != nil || g != "inst:com.demo.ops:2" || s != instFlight.mountSeq {
		t.Fatalf("in-flight gen2 mount should commit cleanly, got gen=%q seq=%d err=%v", g, s, wErr)
	}

	mgr.ClearStoppedInstanceMounts(pid, 2, 0)
	mgr.ClearStoppedInstanceMounts(pid, 2, 0)
	if _, _, _, alive := mgr.ActiveSurfaceIdentity(surfGen2); alive {
		t.Fatal("gen2 stop must clear gen2 committed html view")
	}
	if _, _, _, alive := mgr.ActiveSurfaceIdentity(surfInFlight); alive {
		t.Fatal("gen2 stop must clear all gen2 committed html views")
	}
	if !created[0].IsDestroyed() || !created[1].IsDestroyed() {
		t.Fatal("gen2 stop must destroy all gen2 WebView handles")
	}
	go func() { _, _ = pty.pw.Write([]byte("still")) }()
	if got := readExactWithin(t, termConn, len("still")); got != "still" {
		t.Fatalf("ClearStoppedInstanceMounts must leave terminal relay ownership to ReleaseTerminalRelay / UnmountPlugin, got=%q", got)
	}

	mgr.UnmountPlugin(pid, UnmountAllMountSeq)
	eofCh := make(chan error, 1)
	go func() {
		var buf [8]byte
		_, rErr := termConn.Read(buf[:])
		eofCh <- rErr
	}()
	select {
	case rErr := <-eofCh:
		if rErr != io.EOF {
			t.Fatalf("UnmountPlugin must close terminal relay with io.EOF, got %v", rErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("UnmountPlugin must stop remaining plugin terminal relays")
	}
}

func TestDispatchHTMLPublishEventRejectsStaleGenerationAndMountSeq(t *testing.T) {
	rt := newFakeRuntime()
	releaseMount := make(chan struct{})
	rt.mountFn = func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
		<-releaseMount
		return nil, "inst:com.demo.html:2", nil
	}
	invalidated := make(chan struct{}, 8)
	var created []*fakeWebView
	mgr := NewManager(ManagerConfig{
		Runtime: rt,
		OnInvalidate: func() {
			select {
			case invalidated <- struct{}{}:
			default:
			}
		},
		WebViewFactory: func(_ *mygo.Window, opts mygo.WebViewOptions) (WebViewHandle, error) {
			wv := newFakeWebView(opts)
			created = append(created, wv)
			return wv, nil
		},
	})
	t.Cleanup(mgr.Close)

	inst, err := mgr.EnsureMounted(nil, SurfaceDescriptor{
		PluginID: "com.demo.html", SurfaceID: "ext:com.demo.html:panel", Slot: uischema.SlotPanel, Entry: "ui/index.html",
	})
	if err != nil {
		t.Fatalf("EnsureMounted: %v", err)
	}
	if mgr.DispatchHTMLPublishEvent("com.demo.html", "inst:com.demo.html:1", pluginapi.UIPublishBody{
		SurfaceID: "ext:com.demo.html:panel", MountSeq: inst.mountSeq, Event: "early.stale", Payload: json.RawMessage(`{"v":0}`),
	}) {
		t.Fatal("uncommitted HTML surface must reject stale publish before generation commits")
	}
	close(releaseMount)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	gen, seq, err := mgr.WaitSurfaceIdentity(ctx, "com.demo.html", "ext:com.demo.html:panel")
	if err != nil || gen != "inst:com.demo.html:2" || seq != inst.mountSeq {
		t.Fatalf("unexpected html surface identity: gen=%q seq=%d err=%v", gen, seq, err)
	}

	before := created[0].evalCount()
	for _, tc := range []struct {
		gen string
		seq uint64
	}{
		{"inst:com.demo.html:1", seq},
		{"", seq},
		{"inst:com.demo.html:2", 0},
		{"inst:com.demo.html:2", seq + 1},
	} {
		if ok := mgr.DispatchHTMLPublishEvent("com.demo.html", tc.gen, pluginapi.UIPublishBody{
			SurfaceID: "ext:com.demo.html:panel", MountSeq: tc.seq, Event: "stale.event", Payload: json.RawMessage(`{"v":1}`),
		}); ok {
			t.Fatalf("expected stale HTML publish rejected for gen=%q seq=%d", tc.gen, tc.seq)
		}
	}
	if created[0].evalCount() != before {
		t.Fatalf("rejected HTML publishes must not eval script: before=%d after=%d", before, created[0].evalCount())
	}

	if !mgr.DispatchHTMLPublishEvent("com.demo.html", "inst:com.demo.html:2", pluginapi.UIPublishBody{
		SurfaceID: "ext:com.demo.html:panel", MountSeq: seq, Event: "live.event", Payload: json.RawMessage(`{"v":2}`),
	}) {
		t.Fatal("valid HTML publish must be accepted")
	}
	if created[0].evalCount() != before+1 {
		t.Fatalf("valid HTML publish must eval once: before=%d after=%d", before, created[0].evalCount())
	}
}

func TestClearStoppedInstanceMountsAndHTMLMountFailureGuards(t *testing.T) {
	rt := newFakeRuntime()
	var curInstGen atomic.Value
	curInstGen.Store("inst:com.codex.ui:2")
	rt.mountFn = func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
		return nil, curInstGen.Load().(string), nil
	}
	var created []*fakeWebView
	mgr := NewManager(ManagerConfig{
		Runtime: rt,
		WebViewFactory: func(_ *mygo.Window, opts mygo.WebViewOptions) (WebViewHandle, error) {
			wv := newFakeWebView(opts)
			created = append(created, wv)
			return wv, nil
		},
	})
	t.Cleanup(mgr.Close)

	const pid = "com.codex.ui"
	htmlInst1, err := mgr.EnsureMounted(nil, SurfaceDescriptor{
		PluginID: pid, Generation: "manifest-v1", SurfaceID: "ext:com.codex.ui:html", Slot: uischema.SlotPanel, Entry: "ui/index.html",
	})
	if err != nil {
		t.Fatalf("EnsureMounted html gen2: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if gen, _, wErr := mgr.WaitSurfaceIdentity(ctx, pid, "ext:com.codex.ui:html"); wErr != nil || gen != "inst:com.codex.ui:2" {
		t.Fatalf("unexpected html gen2 identity: gen=%q err=%v", gen, wErr)
	}
	mgr.ClearStoppedInstanceMounts(pid, 2, 3)
	if !created[0].IsDestroyed() {
		t.Fatal("ClearStoppedInstanceMounts must destroy HTML WebView bound to stopped gen2")
	}
	curInstGen.Store("inst:com.codex.ui:3")
	htmlInst2, err := mgr.EnsureMounted(nil, SurfaceDescriptor{
		PluginID: pid, Generation: "manifest-v1", SurfaceID: "ext:com.codex.ui:html", Slot: uischema.SlotPanel, Entry: "ui/index.html",
	})
	if err != nil || htmlInst2.mountSeq <= htmlInst1.mountSeq || len(created) < 2 {
		t.Fatalf("re-mount after instance stop must create fresh WebView: seq1=%d seq2=%d count=%d err=%v",
			htmlInst1.mountSeq, htmlInst2.mountSeq, len(created), err)
	}
	if gen, _, wErr := mgr.WaitSurfaceIdentity(ctx, pid, "ext:com.codex.ui:html"); wErr != nil || gen != "inst:com.codex.ui:3" {
		t.Fatalf("unexpected html gen3 identity: gen=%q err=%v", gen, wErr)
	}

	// 部分 UnmountPluginTracked 必须保护新挂载的 nativeMounts 与 SlotMeta。
	const partialPID = "com.codex.partial"
	oldSurf := "ext:com.codex.partial:old-panel"
	newSurf := "ext:com.codex.partial:new-panel"
	if _, err := mgr.EnsureMounted(nil, SurfaceDescriptor{
		PluginID: partialPID, Generation: "v1", SlotID: "old-panel", SurfaceID: oldSurf, Slot: uischema.SlotPanel, Entry: "ui/index.html",
	}); err != nil {
		t.Fatalf("mount old-panel failed: %v", err)
	}
	mgr.SetSlotTitle(partialPID, oldSurf, "Old Title")
	cutoff := mgr.CurrentMountSeq()
	if _, err := mgr.EnsureMounted(nil, SurfaceDescriptor{
		PluginID: partialPID, Generation: "v1", SlotID: "new-panel", SurfaceID: newSurf, Slot: uischema.SlotPanel, Entry: "ui/index.html",
	}); err != nil {
		t.Fatalf("mount new-panel failed: %v", err)
	}
	mgr.SetSlotTitle(partialPID, newSurf, "New Title")
	mgr.EnsureNativeSlotMounted(partialPID, "v1", "rail", "ext:com.codex.partial:rail", pluginapi.UISlotRailMeter)
	if cleared, _ := mgr.UnmountPluginTracked(partialPID, cutoff); cleared {
		t.Fatal("partial UnmountPluginTracked with newer mounts surviving must return false")
	}
	if _, exists := mgr.SlotMeta(partialPID, oldSurf); exists {
		t.Fatal("partial UnmountPluginTracked must clear removed old surface SlotMeta")
	}
	if meta, exists := mgr.SlotMeta(partialPID, newSurf); !exists || meta.Title != "New Title" {
		t.Fatalf("partial UnmountPluginTracked must preserve surviving new surface SlotMeta, got exists=%v meta=%+v", exists, meta)
	}
	mgr.mu.RLock()
	_, railSurvives := mgr.st.nativeMounts["ext:com.codex.partial:rail"]
	mgr.mu.RUnlock()
	if !railSurvives {
		t.Fatal("partial UnmountPluginTracked must preserve newer nativeMounts entry > cutoff")
	}

	// HTML MountUI 失败必须摘除失败对象以允许重试。
	rtHTML := newFakeRuntime()
	failOnce := atomic.Bool{}
	failOnce.Store(true)
	rtHTML.mountFn = func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
		if failOnce.Swap(false) {
			return nil, "", errors.New("simulated html mount failure")
		}
		return nil, "inst:com.codex.html:2", nil
	}
	mgrHTML := NewManager(ManagerConfig{
		Runtime: rtHTML,
		WebViewFactory: func(_ *mygo.Window, opts mygo.WebViewOptions) (WebViewHandle, error) {
			return newFakeWebView(opts), nil
		},
	})
	t.Cleanup(mgrHTML.Close)

	const retrySurf = "ext:com.codex.html:retry"
	failedInst, err := mgrHTML.EnsureMounted(nil, SurfaceDescriptor{
		PluginID: "com.codex.html", Generation: "v1", SurfaceID: retrySurf, Slot: uischema.SlotPanel, Entry: "ui/index.html",
	})
	if err != nil {
		t.Fatalf("EnsureMounted first attempt: %v", err)
	}
	<-failedInst.mountDone
	if _, stillPresent := mgrHTML.Instance(retrySurf); stillPresent {
		t.Fatal("failed HTML MountUI must detach failed instance instead of keeping it reusable")
	}
	freshInst, err := mgrHTML.EnsureMounted(nil, SurfaceDescriptor{
		PluginID: "com.codex.html", Generation: "v1", SurfaceID: retrySurf, Slot: uischema.SlotPanel, Entry: "ui/index.html",
	})
	if err != nil || freshInst.mountSeq <= failedInst.mountSeq {
		t.Fatalf("subsequent EnsureMounted after mount failure must create fresh instance: err=%v seq1=%d seq2=%d",
			err, failedInst.mountSeq, freshInst.mountSeq)
	}
	<-freshInst.mountDone

	// 在途旧页面 remote.call 等待期间表面被重挂替换时，必须拒绝执行而非借新页面身份转发 RPC。
	rtH4 := newFakeRuntime()
	blockOldMount := make(chan struct{})
	oldMountStarted := make(chan struct{}, 1)
	var h4MountCalls atomic.Int32
	var rpcCalls atomic.Int32
	rtH4.rpcFn = func(_ string, _ pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
		rpcCalls.Add(1)
		return pluginapi.UIRPCResponse{Result: json.RawMessage(`{"ok":true}`)}, nil
	}
	rtH4.mountFn = func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
		if h4MountCalls.Add(1) == 1 {
			select {
			case oldMountStarted <- struct{}{}:
			default:
			}
			<-blockOldMount
			return nil, "inst:com.codex.h4:1", nil
		}
		return nil, "inst:com.codex.h4:2", nil
	}
	mgrH4 := NewManager(ManagerConfig{
		Runtime: rtH4,
		WebViewFactory: func(_ *mygo.Window, opts mygo.WebViewOptions) (WebViewHandle, error) {
			return newFakeWebView(opts), nil
		},
	})
	t.Cleanup(mgrH4.Close)

	oldH4, err := mgrH4.EnsureMounted(nil, SurfaceDescriptor{
		PluginID: "com.codex.h4", Generation: "v1", SurfaceID: "ext:com.codex.h4:panel", Slot: uischema.SlotPanel, Entry: "ui/index.html",
	})
	if err != nil {
		t.Fatalf("EnsureMounted h4 old: %v", err)
	}
	<-oldMountStarted
	callDone := make(chan error, 1)
	go func() {
		_, cErr := mgrH4.HandleBridgeCall(context.Background(), "com.codex.h4", "ext:com.codex.h4:panel", oldH4.Page(), BridgeRequest{
			Kind: "remote.call", Method: "demo.op", Args: json.RawMessage(`{}`),
		})
		callDone <- cErr
	}()
	newH4, err := mgrH4.EnsureMounted(nil, SurfaceDescriptor{
		PluginID: "com.codex.h4", Generation: "v2", SurfaceID: "ext:com.codex.h4:panel", Slot: uischema.SlotPanel, Entry: "ui/index.html",
	})
	if err != nil || newH4.mountSeq <= oldH4.mountSeq {
		t.Fatalf("EnsureMounted h4 replacement failed: err=%v", err)
	}
	<-newH4.mountDone
	close(blockOldMount)
	if cErr := <-callDone; cErr == nil {
		t.Fatal("old page remote.call must fail when surface is replaced during wait")
	}
	if rpcCalls.Load() != 0 {
		t.Fatalf("replaced old page must not invoke RPC under newer surface identity, calls=%d", rpcCalls.Load())
	}
}
