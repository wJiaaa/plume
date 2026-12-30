// tool_card_events_test.go 验证外部 TSX UISlotToolCard 的通用宿主事件推送（host.tool_card.updated / host.session.deleted）、
// 冷挂载在途合批自动投递、宽度初始信号、免重建原位更新以及 -race 并发安全。
package tsxhost

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/ui/tokens/theme"
)

func TestToolCardLiveUpdateAndSessionDeletedInPlace(t *testing.T) {
	src := `
import { Column, Text, createSignal } from "mygo/ui"
import { PlumeHost, useSignal, onEvent } from "mygo/go"

let setupCount = 0

export default function LiveToolCard() {
  setupCount += 1
  const init = PlumeHost.context() || PlumeHost.info().context || {}
  const [width] = useSignal<number>("surfaceWidth")
  const [state, setState] = createSignal(init)
  const [updates, setUpdates] = createSignal(0)
  const [deleted, setDeleted] = createSignal("")

  onEvent("host.tool_card.updated", (next: any) => {
    setUpdates((n) => n + 1)
    setState(next || {})
  })
  onEvent("host.session.deleted", (ev: any) => {
    setDeleted(String(ev?.sessionId || "deleted"))
  })

  return (
    <Column style={{ width: "fill", gap: 4 }}>
      <Text>{() => "setup:" + String(setupCount)}</Text>
      <Text>{() => "width:" + String(width())}</Text>
      <Text>{() => "status:" + String(state()?.status || "") + "|done:" + String(!!state()?.done) + "|err:" + String(!!state()?.isError)}</Text>
      <Text>{() => "live:" + String(state()?.liveOutput || "")}</Text>
      <Text>{() => "summary:" + String(state()?.summary || "")}</Text>
      <Text>{() => "updates:" + String(updates())}</Text>
      <Text>{() => "deleted:" + deleted()}</Text>
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"LiveToolCard.tsx": src})
	var mountCalls atomic.Int32
	var seq atomic.Uint64

	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-card-1", assets, pluginID == "com.acme.toolcard"
			},
			AllocateMountSeq: func() uint64 { return seq.Add(1) },
			MountUI: func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
				mountCalls.Add(1)
				return nil, "inst:com.acme.toolcard:1", nil
			},
			Locale: func() string { return "zh-Hans" },
		},
	})
	defer ctrl.Close()

	const surfaceID = "ext:com.acme.toolcard:card:call-1"
	spec := MountSpec{
		PluginID:       "com.acme.toolcard",
		Origin:         "local",
		Generation:     "gen-card-1",
		SurfaceID:      surfaceID,
		SlotID:         "card",
		SlotKind:       pluginapi.UISlotToolCard,
		UISlot:         uischema.SlotToolCard,
		Entry:          "ui/LiveToolCard.tsx",
		SessionID:      "sess-alpha",
		Width:          520,
		InitialContext: json.RawMessage(`{"sessionId":"sess-alpha","callId":"call-1","status":"pending","pending":true,"done":false,"isError":false,"liveOutput":"","summary":""}`),
	}

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal)
		ctrl.Render(spec, false)
	}, 520, 300)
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

	waitText("setup:1")
	waitText("width:520")
	waitText("status:pending|done:false|err:false")

	// 等待冷挂载提交完成
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, gen, _, _, ok := ctrl.SurfaceIdentity(surfaceID); ok && gen != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	// 1. 连续流式进度更新，必须原位投递而不重建表面
	prog1 := json.RawMessage(`{"sessionId":"sess-alpha","callId":"call-1","status":"running","pending":false,"done":false,"isError":false,"liveOutput":"step-1:draft","summary":"drafting"}`)
	if handled, pushed := ctrl.UpdateToolCardContext(surfaceID, prog1); !handled || !pushed {
		t.Fatalf("expected prog1 handled+pushed, got handled=%v pushed=%v", handled, pushed)
	}
	waitText("live:step-1:draft")
	waitText("updates:1")

	// 相同字节去重不得重复触发 host.tool_card.updated
	if handled, pushed := ctrl.UpdateToolCardContext(surfaceID, prog1); !handled || pushed {
		t.Fatalf("expected duplicate prog1 deduplicated, got handled=%v pushed=%v", handled, pushed)
	}
	tt.Frame()
	waitText("updates:1")

	prog2 := json.RawMessage(`{"sessionId":"sess-alpha","callId":"call-1","status":"running","pending":false,"done":false,"isError":false,"liveOutput":"step-2:refine","summary":"refining"}`)
	if handled, pushed := ctrl.UpdateToolCardContext(surfaceID, prog2); !handled || !pushed {
		t.Fatalf("expected prog2 handled+pushed, got handled=%v pushed=%v", handled, pushed)
	}
	waitText("live:step-2:refine")
	waitText("updates:2")

	// 2. 完成态跃迁
	doneRaw := json.RawMessage(`{"sessionId":"sess-alpha","callId":"call-1","status":"completed","pending":false,"done":true,"isError":false,"liveOutput":"step-2:refine","summary":"done-2-images"}`)
	if handled, pushed := ctrl.UpdateToolCardContext(surfaceID, doneRaw); !handled || !pushed {
		t.Fatalf("expected doneRaw handled+pushed, got handled=%v pushed=%v", handled, pushed)
	}
	waitText("status:completed|done:true|err:false")
	waitText("summary:done-2-images")
	waitText("updates:3")

	// 3. 错误态跃迁
	errRaw := json.RawMessage(`{"sessionId":"sess-alpha","callId":"call-1","status":"error","pending":false,"done":true,"isError":true,"liveOutput":"step-2:refine","summary":"upstream-failed"}`)
	if handled, pushed := ctrl.UpdateToolCardContext(surfaceID, errRaw); !handled || !pushed {
		t.Fatalf("expected errRaw handled+pushed, got handled=%v pushed=%v", handled, pushed)
	}
	waitText("status:error|done:true|err:true")
	waitText("summary:upstream-failed")
	waitText("updates:4")

	// 4. 非归属会话删除不得影响本卡片，归属会话删除应精准推送 host.session.deleted
	if sent := ctrl.DispatchHostEvent(pluginapi.UISlotToolCard, "", "sess-other", EventHostSessionDeleted, json.RawMessage(`{"sessionId":"sess-other"}`)); sent != 0 {
		t.Fatalf("other session delete must not hit sess-alpha card, sent=%d", sent)
	}
	tt.Frame()
	waitText("deleted:")

	if sent := ctrl.DispatchHostEvent(pluginapi.UISlotToolCard, "", "sess-alpha", EventHostSessionDeleted, json.RawMessage(`{"sessionId":"sess-alpha"}`)); sent != 1 {
		t.Fatalf("expected sess-alpha delete sent=1, got %d", sent)
	}
	waitText("deleted:sess-alpha")

	// 全程免重建：JS 根组件仅挂载 1 次，MountUI 仅调用 1 次。
	waitText("setup:1")
	if got := mountCalls.Load(); got != 1 {
		t.Fatalf("expected MountUI called once without rebuild, got %d", got)
	}
}

func TestToolCardColdMountCoalescingAndConcurrentClose(t *testing.T) {
	src := `
import { Column, Text, createSignal } from "mygo/ui"
import { PlumeHost, onEvent } from "mygo/go"

export default function CoalescedToolCard() {
  const init = PlumeHost.context() || {}
  const [phase, setPhase] = createSignal(String(init?.status || "init"))
  const [hits, setHits] = createSignal(0)

  onEvent("host.tool_card.updated", (next: any) => {
    setHits((n) => n + 1)
    setPhase(String(next?.status || ""))
  })

  return (
    <Column style={{ width: "fill", gap: 4 }}>
      <Text>{() => "phase:" + phase()}</Text>
      <Text>{() => "hits:" + String(hits())}</Text>
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"CoalescedToolCard.tsx": src})
	mountEntered := make(chan struct{})
	releaseMount := make(chan struct{})
	var seq atomic.Uint64

	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-cold", assets, pluginID == "com.acme.cold"
			},
			AllocateMountSeq: func() uint64 { return seq.Add(1) },
			MountUI: func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
				select {
				case <-mountEntered:
				default:
					close(mountEntered)
				}
				<-releaseMount
				return json.RawMessage(`{"ready":true}`), "inst:com.acme.cold:1", nil
			},
			Locale: func() string { return "en" },
		},
	})
	defer ctrl.Close()

	const surfaceID = "ext:com.acme.cold:card:call-cold"
	spec := MountSpec{
		PluginID:       "com.acme.cold",
		Origin:         "local",
		Generation:     "gen-cold",
		SurfaceID:      surfaceID,
		SlotID:         "card",
		SlotKind:       pluginapi.UISlotToolCard,
		UISlot:         uischema.SlotToolCard,
		Entry:          "ui/CoalescedToolCard.tsx",
		SessionID:      "sess-cold",
		InitialContext: json.RawMessage(`{"status":"pending","done":false}`),
	}

	showView := ui.NewSignal(false)
	var (
		rec     *surfaceRecord
		initErr error
	)
	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal)
		if rec == nil && initErr == nil {
			rec, initErr = ctrl.ensureSurface(spec)
		}
		ui.Show(showView.Get, func() {
			ctrl.Render(spec, false)
		})
	}, 480, 240)
	defer tt.Close()
	tt.Frame()
	if initErr != nil {
		t.Fatalf("ensureSurface failed: %v", initErr)
	}
	select {
	case <-mountEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for eager MountUI start")
	}

	// 1. viewMounted 之前并发写入多帧更新，须合批暂存且不提前发射。
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		idx := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			payload := json.RawMessage(fmt.Sprintf(`{"status":"step-%d","done":false}`, idx))
			ctrl.UpdateToolCardContext(surfaceID, payload)
		}()
	}
	wg.Wait()

	coalescedRaw := json.RawMessage(`{"status":"coalesced-pre-mount","done":false}`)
	if handled, pushed := ctrl.UpdateToolCardContext(surfaceID, coalescedRaw); !handled || !pushed {
		t.Fatalf("expected pre-viewMounted update accepted, handled=%v pushed=%v", handled, pushed)
	}
	if rec.pendingToolCardRaw.Load() == nil {
		t.Fatal("expected pre-viewMounted updates buffered in pendingToolCardRaw")
	}

	// Render 完成标记 viewMounted 后，合批的最新帧须在 MountUI 尚未返回时单次投递。
	showView.Set(true)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("phase:coalesced-pre-mount") || !tt.HasText("hits:1") {
		t.Fatalf("expected pre-viewMounted updates coalesced into 1 flush on viewMounted while MountUI pending; texts=%q", tt.Texts())
	}

	// 2. 视图已上屏时再次更新，不再等待 MountUI / rec.identity 提交即可原位推送。
	finalRaw := json.RawMessage(`{"status":"completed-final","done":true}`)
	if handled, pushed := ctrl.UpdateToolCardContext(surfaceID, finalRaw); !handled || !pushed {
		t.Fatalf("expected final update accepted while MountUI pending, handled=%v pushed=%v", handled, pushed)
	}
	tt.Frame()
	if !tt.HasText("phase:completed-final") || !tt.HasText("hits:2") {
		t.Fatalf("mounted view should receive host.tool_card.updated immediately without waiting on MountUI; texts=%q", tt.Texts())
	}

	// 释放 MountUI 提交后不得重复发射同一帧。
	close(releaseMount)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, gen, _, _, ok := ctrl.SurfaceIdentity(surfaceID); ok && gen != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	tt.Frame()
	if !tt.HasText("hits:2") {
		t.Fatalf("expected no duplicate emission after mount commit; texts=%q", tt.Texts())
	}

	// 并发推送与卸载不得触发竞态或 panic。
	doneRace := make(chan struct{})
	go func() {
		defer close(doneRace)
		for i := 0; i < 50; i++ {
			ctrl.UpdateToolCardContext(surfaceID, json.RawMessage(fmt.Sprintf(`{"status":"race-%d"}`, i)))
			ctrl.DispatchHostEvent(pluginapi.UISlotToolCard, "", "sess-cold", EventHostSessionDeleted, json.RawMessage(`{"sessionId":"sess-cold"}`))
		}
	}()
	ctrl.UnmountSurface(surfaceID, "test_done")
	<-doneRace
}

func TestMountedEventBufferedUntilViewMountedAndQuotaReleasedOnCancel(t *testing.T) {
	// 1. eagerMount 先于 viewFn 完成时，mounted 事件须缓冲并在 markViewMounted 后必发一次。
	src := `
import { Column, Text, createSignal } from "mygo/ui"
import { onEvent } from "mygo/go"

export default function MountedOrderView() {
  const [count, setCount] = createSignal(0)
  const [ready, setReady] = createSignal("")
  onEvent("mounted", (ev: any) => {
    setCount((n) => n + 1)
    setReady(String(ev?.initialState?.greeting || ""))
  })
  return (
    <Column style={{ width: "fill", gap: 4 }}>
      <Text>{() => "mounted:" + String(count())}</Text>
      <Text>{() => "greeting:" + ready()}</Text>
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"MountedOrderView.tsx": src})
	var seq atomic.Uint64
	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-eager", assets, pluginID == "com.acme.eager"
			},
			AllocateMountSeq: func() uint64 { return seq.Add(1) },
			MountUI: func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
				return json.RawMessage(`{"greeting":"hello"}`), "inst:com.acme.eager:1", nil
			},
			Locale: func() string { return "en" },
		},
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.acme.eager",
		Origin:     "local",
		Generation: "gen-eager",
		SurfaceID:  "ext:com.acme.eager:panel",
		SlotID:     "panel",
		SlotKind:   pluginapi.UISlotPanel,
		UISlot:     uischema.SlotPanel,
		Entry:      "ui/MountedOrderView.tsx",
	}
	showView := ui.NewSignal(false)
	var (
		rec     *surfaceRecord
		initErr error
	)
	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal)
		if rec == nil && initErr == nil {
			rec, initErr = ctrl.ensureSurface(spec)
		}
		ui.Show(showView.Get, func() {
			ctrl.Render(spec, false)
		})
	}, 400, 200)
	defer tt.Close()
	tt.Frame()
	if initErr != nil {
		t.Fatalf("ensureSurface failed: %v", initErr)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if rec.pendingMounted.Load() != nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if rec.pendingMounted.Load() == nil {
		t.Fatal("expected eagerMount to buffer mounted payload before viewFn runs")
	}

	showView.Set(true)
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if tt.HasText("greeting:hello") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !tt.HasText("mounted:1") || !tt.HasText("greeting:hello") {
		t.Fatalf("expected buffered mounted event delivered once after viewFn, texts=%q", tt.Texts())
	}

	// 2. asset_images 解码遇到取消或换代未入缓存时，必须经 defer 递减配额计数且不泄漏槽位。
	imgDir, imgAssets := writeStagedTSXFixture(t, map[string]string{"icon.png": "not-a-valid-png"})
	imgHost := &Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return imgDir, "gen-img", imgAssets, pluginID == "com.acme.img"
			},
		},
	}
	var store pluginAssetImageStore
	key := assetImageCacheKey{pluginID: "com.acme.img", generation: "gen-img", relPath: "ui/icon.png", maxSide: 64}

	// 场景 A：pre-canceled resolve 提前返回，不预留槽位。
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if bmp, ok := store.resolve(imgHost, canceledCtx, "com.acme.img", "asset://ui/icon.png", 64); bmp != nil || ok {
		t.Fatalf("canceled resolve must return nil,false; got bmp=%v ok=%v", bmp, ok)
	}
	if _, exists := store.counts.Load("com.acme.img"); exists {
		t.Fatal("pre-canceled resolve must not reserve quota slot")
	}

	// 场景 B：已预留槽位后因 context 取消未入缓存，defer 须释放 inflight 并把计数归零。
	cnt, reserved := store.reserveSlot("com.acme.img")
	if !reserved || cnt.Load() != 1 {
		t.Fatalf("expected reserved quota=1, reserved=%v cnt=%d", reserved, cnt.Load())
	}
	store.inflight.Store(key, struct{}{})
	ep := store.pluginEpoch("com.acme.img")
	if bmp, ok := store.decodeAndCacheAsset(canceledCtx, key, imgDir, 64, cnt, ep, ep.Load(), nil); bmp != nil || ok {
		t.Fatalf("canceled decode must return nil,false; got bmp=%v ok=%v", bmp, ok)
	}
	if cnt.Load() != 0 {
		t.Fatalf("expected canceled decode to decrement quota to 0, got %d", cnt.Load())
	}
	if _, busy := store.inflight.Load(key); busy {
		t.Fatal("expected canceled decode to release inflight mark")
	}

	// 场景 C：已预留槽位后因 epoch 换代未入缓存，defer 须同样归还计数且不写入 entries。
	cnt2, reserved2 := store.reserveSlot("com.acme.img")
	if !reserved2 || cnt2.Load() != 1 {
		t.Fatalf("expected second reserved quota=1, reserved=%v cnt=%d", reserved2, cnt2.Load())
	}
	store.inflight.Store(key, struct{}{})
	staleEpoch := ep.Load()
	ep.Add(1)
	if bmp, ok := store.decodeAndCacheAsset(context.Background(), key, imgDir, 64, cnt2, ep, staleEpoch, nil); bmp != nil || ok {
		t.Fatalf("stale-epoch decode must return nil,false; got bmp=%v ok=%v", bmp, ok)
	}
	if cnt2.Load() != 0 {
		t.Fatalf("expected stale-epoch decode to decrement quota to 0, got %d", cnt2.Load())
	}
	if _, cached := store.entries.Load(key); cached {
		t.Fatal("stale-epoch decode must not pollute entries cache")
	}
}
