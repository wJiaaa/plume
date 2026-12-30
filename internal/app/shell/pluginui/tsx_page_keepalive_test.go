// tsx_page_keepalive_test.go 验证外部 TSX 独立页（含配套 page_sidebar）的有限保活池、surfaceVisible 信号、
// LRU 淘汰、离页空闲卸载以及插件停用清理。
package pluginui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

func TestTSXRailPageKeepAlivePreservesStateAndSurfaceVisible(t *testing.T) {
	mgr, rt, _ := newTestHarness(t)
	var mountPageCount atomic.Int32
	var mountSidebarCount atomic.Int32
	var unmountCount atomic.Int32
	var visRPCMu sync.Mutex
	var visHistory []bool

	rt.mountFn = func(_ context.Context, _ string, req pluginapi.UIMountRequest) (json.RawMessage, string, error) {
		if req.Kind == pluginapi.UISlotPageSidebar {
			mountSidebarCount.Add(1)
		} else {
			mountPageCount.Add(1)
		}
		return nil, "inst-ka-1", nil
	}
	rt.unmountFn = func(_, _ string, _ pluginapi.UIUnmountBody) error {
		unmountCount.Add(1)
		return nil
	}
	rt.rpcFn = func(_ string, req pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
		if req.Method == "ka.vis" {
			var in struct {
				Visible bool `json:"visible"`
			}
			_ = json.Unmarshal(req.Args, &in)
			visRPCMu.Lock()
			visHistory = append(visHistory, in.Visible)
			visRPCMu.Unlock()
		}
		return pluginapi.UIRPCResponse{Result: json.RawMessage(`{"ok":true}`)}, nil
	}

	const pluginID = "com.acme.ka"
	pageSrc := `
import { Column, Text, createSignal, createEffect } from "mygo/ui"
import { PlumeButton, PlumeHost, useSignal } from "mygo/go"

export default function KeepAlivePage() {
  const [surfaceVisible] = useSignal<boolean>("surfaceVisible")
  const [draftCount, setDraftCount] = createSignal(0)
  createEffect(() => {
    const vis = surfaceVisible()
    void PlumeHost.rpc("ka.vis", { visible: vis }).catch(() => {})
  })
  return (
    <Column style={{ width: "fill", height: "fill", gap: 6 }}>
      <Text>{() => "page-draft:" + String(draftCount()) + ":vis:" + String(surfaceVisible())}</Text>
      <PlumeButton text="IncDraft" onClick={() => setDraftCount(draftCount() + 1)} />
    </Column>
  )
}
`
	sidebarSrc := `
import { Column, Text, createSignal } from "mygo/ui"
import { PlumeButton } from "mygo/go"

export default function KeepAliveSidebar() {
  const [filter, setFilter] = createSignal("all")
  return (
    <Column style={{ width: "fill", gap: 6 }}>
      <Text>{() => "sb-filter:" + filter()}</Text>
      <PlumeButton text="PinFilter" onClick={() => setFilter("pinned")} />
    </Column>
  )
}
`
	stageMultiTSXFixture(t, rt, pluginID, "gen-1", map[string]string{
		"Page.tsx":    pageSrc,
		"Sidebar.tsx": sidebarSrc,
	})

	pageID := externalSlotKey(pluginID, "main")
	catalog := []ExternalSlotEntry{
		{
			PluginID: pluginID, DisplayName: "KA", Generation: "gen-1", Origin: "local",
			Slot: pluginapi.UISlotDecl{
				Kind: pluginapi.UISlotPage, ID: "main", Title: "KA",
				Presentation: pluginapi.PresentationTSX, Entry: "ui/Page.tsx",
			},
		},
		{
			PluginID: pluginID, DisplayName: "KA", Generation: "gen-1", Origin: "local",
			Slot: pluginapi.UISlotDecl{
				Kind: pluginapi.UISlotPageSidebar, ID: "hosts", PageID: "main", Title: "Hosts",
				Presentation: pluginapi.PresentationTSX, Entry: "ui/Sidebar.tsx",
			},
		},
	}
	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager:   mgr,
		Surfaces:  pluginsurface.NewState(nil),
		CatalogFn: func() []ExternalSlotEntry { return catalog },
	})
	defer adapter.CloseTSXHost()

	activePage := ui.NewSignal(pageID)
	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal, theme.AttachPointerCursor(ui.NewSignal(true)))

		c := ui.Current()
		first := true
		ui.Watch(activePage.Get, func(next, _ string) {
			if first {
				first = false
				if next != "" && c != nil {
					c.Post(func() { adapter.SyncActiveTSXRailPage(next) })
				}
				return
			}
			adapter.SyncActiveTSXRailPage(next)
		})

		keptPages := ui.NewMemoFunc(adapter.KeptTSXRailPages, slices.Equal)
		keptSidebars := ui.NewMemoFunc(adapter.KeptTSXRailPageSidebars, slices.Equal)
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Box().Key("sb-host").Style(s.Width(220), s.Height(s.Fill)).Children(func() {
				ui.For(keptSidebars, func(id string) string { return id }, func(pid string) {
					ui.Box().Key("sb-"+pid).Style(s.Width(s.Fill), s.Height(s.Fill)).Hidden(func() bool {
						return activePage.Get() != pid
					}).Children(func() {
						adapter.BuildRailPageSidebar(stateplugins.PageSidebarReq{
							PageID: pid, Width: 220,
						})
					})
				})
			})
			ui.Box().Key("page-host").Style(s.Grow(1), s.Height(s.Fill)).Children(func() {
				ui.For(keptPages, func(id string) string { return id }, func(pid string) {
					ui.Box().Key("pg-"+pid).Style(s.Width(s.Fill), s.Height(s.Fill)).Hidden(func() bool {
						return activePage.Get() != pid
					}).Children(func() {
						adapter.BuildRailPage(pid, 0, 0)
					})
				})
			})
		})
	}, 800, 500)
	defer tt.Close()

	waitForTestText(t, tt, "page-draft:0:vis:true")
	waitForTestText(t, tt, "sb-filter:all")

	// 在页面与侧栏内各自修改本地状态。
	if err := tt.Click("IncDraft"); err != nil {
		t.Fatalf("click IncDraft: %v", err)
	}
	if err := tt.Click("PinFilter"); err != nil {
		t.Fatalf("click PinFilter: %v", err)
	}
	waitForTestText(t, tt, "page-draft:1:vis:true")
	waitForTestText(t, tt, "sb-filter:pinned")

	// 先等首次可见上报送达：各次 rpc 互不排队，紧接着切离时两次上报可能乱序。
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		visRPCMu.Lock()
		gotTrue := len(visHistory) > 0 && visHistory[len(visHistory)-1]
		visRPCMu.Unlock()
		if gotTrue {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	visRPCMu.Lock()
	reportedVisible := len(visHistory) > 0 && visHistory[len(visHistory)-1]
	visRPCMu.Unlock()
	if !reportedVisible {
		t.Fatalf("expected surfaceVisible=true reported after mount, history=%v", visHistory)
	}

	// 切离独立页：页面与侧栏应转入隐藏态，surfaceVisible 切为 false，且不触发 UnmountUI。
	activePage.Set("")
	tt.Frame()
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		visRPCMu.Lock()
		gotFalse := len(visHistory) > 0 && !visHistory[len(visHistory)-1]
		visRPCMu.Unlock()
		if gotFalse {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	visRPCMu.Lock()
	lastHiddenVis := len(visHistory) > 0 && !visHistory[len(visHistory)-1]
	visRPCMu.Unlock()
	if !lastHiddenVis {
		t.Fatalf("expected surfaceVisible=false reported on page hide, history=%v", visHistory)
	}
	if unmountCount.Load() != 0 {
		t.Fatalf("expected kept-alive page not unmounted while hidden, unmountCount=%d", unmountCount.Load())
	}

	// 切回独立页：页面与侧栏原活体直接恢复，本地状态与挂载计数均保持不变，surfaceVisible 恢复 true。
	activePage.Set(pageID)
	tt.Frame()
	waitForTestText(t, tt, "page-draft:1:vis:true")
	waitForTestText(t, tt, "sb-filter:pinned")
	if mountPageCount.Load() != 1 || mountSidebarCount.Load() != 1 {
		t.Fatalf("expected single mount across hide/show, got page=%d sidebar=%d", mountPageCount.Load(), mountSidebarCount.Load())
	}
	if got := tt.Untracked(); len(got) != 0 {
		t.Fatalf("unexpected untracked signal reads: %v", got)
	}
	if got := tt.StaticEffects(); len(got) != 0 {
		t.Fatalf("unexpected static effects: %v", got)
	}
}

func TestTSXRailPageKeepAliveLRUEvictionAndIdleUnmountBothPageAndSidebar(t *testing.T) {
	mgr, rt, _ := newTestHarness(t)
	var unmountedMu sync.Mutex
	unmounted := map[string]int{}
	rt.mountFn = func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
		return nil, "inst-evict-1", nil
	}
	rt.unmountFn = func(_, _ string, body pluginapi.UIUnmountBody) error {
		unmountedMu.Lock()
		unmounted[body.SurfaceID]++
		unmountedMu.Unlock()
		return nil
	}

	src := `
import { Column, Text } from "mygo/ui"
export default function SimpleView() {
  return <Column><Text>alive</Text></Column>
}
`
	plugins := []string{"com.acme.p1", "com.acme.p2", "com.acme.p3"}
	var catalog []ExternalSlotEntry
	pageIDs := make([]string, 0, len(plugins))
	for _, pid := range plugins {
		stageTSXSourceFixture(t, rt, pid, "gen-1", "View.tsx", src)
		pageIDs = append(pageIDs, externalSlotKey(pid, "main"))
		catalog = append(catalog,
			ExternalSlotEntry{
				PluginID: pid, DisplayName: pid, Generation: "gen-1", Origin: "local",
				Slot: pluginapi.UISlotDecl{
					Kind: pluginapi.UISlotPage, ID: "main", Title: pid,
					Presentation: pluginapi.PresentationTSX, Entry: "ui/View.tsx",
				},
			},
			ExternalSlotEntry{
				PluginID: pid, DisplayName: pid, Generation: "gen-1", Origin: "local",
				Slot: pluginapi.UISlotDecl{
					Kind: pluginapi.UISlotPageSidebar, ID: "sb", PageID: "main", Title: "SB",
					Presentation: pluginapi.PresentationTSX, Entry: "ui/View.tsx",
				},
			},
		)
	}

	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager:   mgr,
		Surfaces:  pluginsurface.NewState(nil),
		CatalogFn: func() []ExternalSlotEntry { return catalog },
	})
	defer adapter.CloseTSXHost()
	// 先关闭空闲回收，只验证上限淘汰；否则机器繁忙时隐藏页会先因空闲被卸载。
	adapter.SetTSXPageKeepAliveLimits(2, 0)

	activePage := ui.NewSignal(pageIDs[0])
	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal)

		c := ui.Current()
		first := true
		ui.Watch(activePage.Get, func(next, _ string) {
			if first {
				first = false
				if next != "" && c != nil {
					c.Post(func() { adapter.SyncActiveTSXRailPage(next) })
				}
				return
			}
			adapter.SyncActiveTSXRailPage(next)
		})

		keptPages := ui.NewMemoFunc(adapter.KeptTSXRailPages, slices.Equal)
		keptSidebars := ui.NewMemoFunc(adapter.KeptTSXRailPageSidebars, slices.Equal)
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Box().Style(s.Width(180), s.Height(s.Fill)).Children(func() {
				ui.For(keptSidebars, func(id string) string { return id }, func(pid string) {
					ui.Box().Key("sb-"+pid).Style(s.Width(s.Fill), s.Height(s.Fill)).Hidden(func() bool {
						return activePage.Get() != pid
					}).Children(func() {
						adapter.BuildRailPageSidebar(stateplugins.PageSidebarReq{PageID: pid, Width: 180})
					})
				})
			})
			ui.Box().Style(s.Grow(1), s.Height(s.Fill)).Children(func() {
				ui.For(keptPages, func(id string) string { return id }, func(pid string) {
					ui.Box().Key("pg-"+pid).Style(s.Width(s.Fill), s.Height(s.Fill)).Hidden(func() bool {
						return activePage.Get() != pid
					}).Children(func() {
						adapter.BuildRailPage(pid, 0, 0)
					})
				})
			})
		})
	}, 720, 400)
	defer tt.Close()

	waitMounted := func(surfaceID string) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			if _, gen, _, ok := mgr.ActiveSurfaceIdentity(surfaceID); ok && gen == "inst-evict-1" {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for mount of %q", surfaceID)
	}
	waitUnmounted := func(surfaceID string) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			unmountedMu.Lock()
			cnt := unmounted[surfaceID]
			unmountedMu.Unlock()
			if cnt > 0 {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for UnmountUI of %q", surfaceID)
	}

	p1SidebarID := externalSlotKey("com.acme.p1", "sb")
	p2SidebarID := externalSlotKey("com.acme.p2", "sb")
	p3SidebarID := externalSlotKey("com.acme.p3", "sb")

	waitMounted(pageIDs[0])
	waitMounted(p1SidebarID)

	// 打开第 2 页与第 3 页：保活上限为 2，第 1 页及其配套侧栏必须被 LRU 淘汰并双双发送 UnmountUI。
	activePage.Set(pageIDs[1])
	waitMounted(pageIDs[1])
	waitMounted(p2SidebarID)

	activePage.Set(pageIDs[2])
	waitMounted(pageIDs[2])
	waitMounted(p3SidebarID)

	waitUnmounted(pageIDs[0])
	waitUnmounted(p1SidebarID)
	if kept := adapter.tsxKeepAlive.KeptPagesPeek(); !slices.Equal(kept, []string{pageIDs[1], pageIDs[2]}) {
		t.Fatalf("expected LRU kept pages [p2, p3], got %v", kept)
	}

	// 切离全部独立页：等待空闲超时（80ms）后，剩余隐藏页及其配套侧栏均应自动卸载并发送 UnmountUI。
	adapter.SetTSXPageKeepAliveLimits(2, 80*time.Millisecond)
	activePage.Set(pageIDs[1])
	tt.Frame()
	activePage.Set("")
	tt.Frame()
	waitUnmounted(pageIDs[1])
	waitUnmounted(p2SidebarID)
	waitUnmounted(pageIDs[2])
	waitUnmounted(p3SidebarID)
	if kept := adapter.tsxKeepAlive.KeptPagesPeek(); len(kept) != 0 {
		t.Fatalf("expected empty keep-alive pool after idle eviction, got %v", kept)
	}
}

func TestTSXRailPageHeaderJoinsKeepAliveAndEvictsCleanly(t *testing.T) {
	mgr, rt, _ := newTestHarness(t)
	var mu sync.Mutex
	mounted := map[string]int{}
	unmounted := map[string]int{}
	var hdrVisHistory []bool

	rt.mountFn = func(_ context.Context, _ string, req pluginapi.UIMountRequest) (json.RawMessage, string, error) {
		mu.Lock()
		mounted[req.SurfaceID]++
		mu.Unlock()
		return nil, "inst-hdr-ka", nil
	}
	rt.unmountFn = func(_, _ string, body pluginapi.UIUnmountBody) error {
		mu.Lock()
		unmounted[body.SurfaceID]++
		mu.Unlock()
		return nil
	}
	rt.rpcFn = func(_ string, req pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
		if req.Method == "hdr.vis" {
			var in struct {
				Visible bool `json:"visible"`
			}
			_ = json.Unmarshal(req.Args, &in)
			mu.Lock()
			hdrVisHistory = append(hdrVisHistory, in.Visible)
			mu.Unlock()
		}
		return pluginapi.UIRPCResponse{Result: json.RawMessage(`{"ok":true}`)}, nil
	}

	const pluginID = "com.acme.hdrka"
	pageSrc := `
import { Column, Text } from "mygo/ui"
export default function Page() {
  return <Column style={{ width: "fill", height: "fill" }}><Text>HdrKAPage</Text></Column>
}
`
	hdrSrc := `
import { Row, Text, createSignal, createEffect } from "mygo/ui"
import { PlumeButton, PlumeHost, useSignal } from "mygo/go"
export default function Header() {
  const [surfaceVisible] = useSignal<boolean>("surfaceVisible")
  const [n, setN] = createSignal(0)
  createEffect(() => {
    void PlumeHost.rpc("hdr.vis", { visible: surfaceVisible() }).catch(() => {})
  })
  return (
    <Row style={{ gap: 6, align: "center" }}>
      <Text>{() => "hdr-state:" + String(n()) + ":vis:" + String(surfaceVisible())}</Text>
      <PlumeButton text="BumpHdr" onClick={() => setN(n() + 1)} />
    </Row>
  )
}
`
	stageMultiTSXFixture(t, rt, pluginID, "gen-1", map[string]string{
		"Page.tsx":   pageSrc,
		"Header.tsx": hdrSrc,
	})
	pageID := externalSlotKey(pluginID, "main")
	hdrSurfID := externalSlotKey(pluginID, "top")
	catalog := []ExternalSlotEntry{
		{
			PluginID: pluginID, DisplayName: "HdrKA", Generation: "gen-1", Origin: "local",
			Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPage, ID: "main", Title: "Main", Presentation: pluginapi.PresentationTSX, Entry: "ui/Page.tsx"},
		},
		{
			PluginID: pluginID, DisplayName: "HdrKA", Generation: "gen-1", Origin: "local",
			Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPageHeader, ID: "top", PageID: "main", Title: "Top", Presentation: pluginapi.PresentationTSX, Entry: "ui/Header.tsx"},
		},
	}
	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager:   mgr,
		Surfaces:  pluginsurface.NewState(nil),
		CatalogFn: func() []ExternalSlotEntry { return catalog },
	})
	defer adapter.CloseTSXHost()
	// 先关闭空闲回收，避免验证切离/切回保活期间因高负载超过短 TTL 被提前淘汰重挂载。
	adapter.SetTSXPageKeepAliveLimits(2, 0)

	activePage := ui.NewSignal(pageID)
	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal, theme.AttachPointerCursor(ui.NewSignal(true)))
		c := ui.Current()
		first := true
		ui.Watch(activePage.Get, func(next, _ string) {
			if first {
				first = false
				if next != "" && c != nil {
					c.Post(func() { adapter.SyncActiveTSXRailPage(next) })
				}
				return
			}
			adapter.SyncActiveTSXRailPage(next)
		})
		keptPages := ui.NewMemoFunc(adapter.KeptTSXRailPages, slices.Equal)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Height(40), s.Align(s.Center)).Children(func() {
				BuildTSXPageHeaderStack(TSXPageHeaderStackSpec{
					ActivePageID: activePage.Get,
					KeptPageIDs:  adapter.KeptTSXRailPageHeaders,
					ReduceMotion: func() bool { return true },
					RenderHeader: func(pid string) { adapter.BuildTSXRailPageHeader(pid) },
				})
			})
			ui.Box().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
				ui.For(keptPages, func(id string) string { return id }, func(pid string) {
					ui.Box().Key("pg-"+pid).Style(s.Width(s.Fill), s.Height(s.Fill)).Hidden(func() bool {
						return activePage.Get() != pid
					}).Children(func() {
						adapter.BuildRailPage(pid, 0, 0)
					})
				})
			})
		})
	}, 640, 400)
	defer tt.Close()

	waitForTestText(t, tt, "hdr-state:0:vis:true")
	if err := tt.Click("BumpHdr"); err != nil {
		t.Fatalf("click BumpHdr: %v", err)
	}
	waitForTestText(t, tt, "hdr-state:1:vis:true")

	// 先等首次可见上报送达：各次 rpc 互不排队，紧接着切离时两次上报可能乱序。
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		mu.Lock()
		gotTrue := len(hdrVisHistory) > 0 && hdrVisHistory[len(hdrVisHistory)-1]
		mu.Unlock()
		if gotTrue {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	reportedVisible := len(hdrVisHistory) > 0 && hdrVisHistory[len(hdrVisHistory)-1]
	visHistorySnap := append([]bool(nil), hdrVisHistory...)
	mu.Unlock()
	if !reportedVisible {
		t.Fatalf("expected page_header surfaceVisible=true reported after mount, history=%v", visHistorySnap)
	}

	// 切离后页头 surfaceVisible 转 false 且不立即卸载。
	activePage.Set("")
	tt.Frame()
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		mu.Lock()
		gotFalse := len(hdrVisHistory) > 0 && !hdrVisHistory[len(hdrVisHistory)-1]
		mu.Unlock()
		if gotFalse {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	lastHiddenVis := len(hdrVisHistory) > 0 && !hdrVisHistory[len(hdrVisHistory)-1]
	visHistorySnap = append([]bool(nil), hdrVisHistory...)
	pUnHide, hUnHide := unmounted[pageID], unmounted[hdrSurfID]
	mu.Unlock()
	if !lastHiddenVis {
		t.Fatalf("expected page_header surfaceVisible=false reported on page hide, history=%v", visHistorySnap)
	}
	if pUnHide != 0 || hUnHide != 0 {
		t.Fatalf("expected kept-alive page and header not unmounted while hidden, got page=%d header=%d", pUnHide, hUnHide)
	}
	if tt.HasText("hdr-state:1:vis:false") || tt.HasText("hdr-state:1:vis:true") {
		t.Fatal("hidden page_header must not remain visible after leaving page")
	}

	// 切回后无重挂载且保留页头状态。
	activePage.Set(pageID)
	tt.Frame()
	waitForTestText(t, tt, "hdr-state:1:vis:true")
	mu.Lock()
	hdrMounts := mounted[hdrSurfID]
	mu.Unlock()
	if hdrMounts != 1 {
		t.Fatalf("expected page_header mounted once across hide/show, got %d", hdrMounts)
	}

	// 保活切回验证完成后再启用短空闲超时（80ms）：切离后 page 与 page_header 必须同步淘汰并发送 UnmountUI。
	adapter.SetTSXPageKeepAliveLimits(2, 80*time.Millisecond)
	activePage.Set("")
	tt.Frame()
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		mu.Lock()
		done := unmounted[pageID] > 0 && unmounted[hdrSurfID] > 0
		mu.Unlock()
		if done {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	mu.Lock()
	pUn, hUn := unmounted[pageID], unmounted[hdrSurfID]
	mu.Unlock()
	if pUn == 0 || hUn == 0 {
		t.Fatalf("expected both page and page_header unmounted after idle TTL, got page=%d header=%d", pUn, hUn)
	}
}

func stageMultiTSXFixture(t *testing.T, rt *fakeRuntime, pluginID, gen string, files map[string]string) {
	t.Helper()
	uiDir := filepath.Join(t.TempDir(), "ui")
	if err := os.MkdirAll(uiDir, 0o755); err != nil {
		t.Fatalf("mkdir ui: %v", err)
	}
	assets := make([]pluginapi.AssetDigest, 0, len(files))
	for name, src := range files {
		raw := []byte(src)
		if err := os.WriteFile(filepath.Join(uiDir, name), raw, 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		sum := sha256.Sum256(raw)
		assets = append(assets, pluginapi.AssetDigest{
			Path:   "ui/" + name,
			SHA256: hex.EncodeToString(sum[:]),
			Size:   int64(len(raw)),
		})
	}
	rt.mu.Lock()
	rt.staged[pluginID] = stagedFixture{dir: uiDir, gen: gen, assets: assets}
	rt.mu.Unlock()
}
