// page_header_scope_test.go 验证 UISlotPageHeader 的零重影顺序切换状态机、加载失败/空态隐藏与拖拽区保留，
// 以及 PlumeHost.setPanelScope 的类型声明导出、载荷归一化、非独立页拦截与隐藏/卸载自动清零契约。
package tsxhost

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/ui/tokens/markdownstyle"
	"plume/internal/ui/tokens/theme"
)

func TestPageHeaderFadeStateZeroGhostingAndInterruption(t *testing.T) {
	var st PageHeaderFadeState
	if st.SyncTarget("ext:p:a", false) {
		t.Fatal("initial SyncTarget must not start transition")
	}
	pair, outA, inA := st.Snapshot()
	if pair.CurrentID != "ext:p:a" || pair.ShowLeaving || outA != 0 || inA != 1 {
		t.Fatalf("unexpected initial snapshot: pair=%+v out=%.3f in=%.3f", pair, outA, inA)
	}

	// 页面 A -> 页面 B（开启动效）：旧层先退隐，新层待旧层退完后再淡入；每帧较淡层透明度严格 <= 0.05（实为 0）。
	if !st.SyncTarget("ext:p:b", false) {
		t.Fatal("expected transition when switching between two non-empty headers")
	}
	t0 := time.Unix(1700000000, 0)
	sawLeaving := false
	sawEntering := false
	prevIn := float32(-1)
	for ms := 0; ms <= 250; ms += 5 {
		now := t0.Add(time.Duration(ms) * time.Millisecond)
		p, oa, ia, running := st.Step(now, false)
		fainter := min(oa, ia)
		if fainter > 0.05 {
			t.Fatalf("t=%dms ghosting detected: outAlpha=%.3f inAlpha=%.3f (fainter=%.3f > 0.05)", ms, oa, ia, fainter)
		}
		if p.ShowLeaving {
			sawLeaving = true
			if ia != 0 {
				t.Fatalf("t=%dms entering alpha must remain 0 while leaving is visible, got %.3f", ms, ia)
			}
		} else if p.Active && ia > 0 {
			sawEntering = true
			if oa != 0 {
				t.Fatalf("t=%dms leaving alpha must be 0 during enter phase, got %.3f", ms, oa)
			}
			if prevIn >= 0 && ia+0.001 < prevIn {
				t.Fatalf("t=%dms enter alpha reversed: %.3f -> %.3f", ms, prevIn, ia)
			}
			prevIn = ia
		}
		if ms >= 220 && running {
			t.Fatalf("t=%dms expected steady state (running=false)", ms)
		}
	}
	if !sawLeaving || !sawEntering {
		t.Fatalf("expected both exit and enter phases observed: sawLeaving=%v sawEntering=%v", sawLeaving, sawEntering)
	}

	// 退场中段打断（B -> C，25ms 后切至 D）：全程保持较淡层透明度 <= 0.05 且最终稳定在 D。
	if !st.SyncTarget("ext:p:c", false) {
		t.Fatal("expected B -> C transition")
	}
	st.Step(t0, false)
	st.Step(t0.Add(25*time.Millisecond), false)
	if !st.SyncTarget("ext:p:d", false) {
		t.Fatal("expected mid-exit interruption to D")
	}
	t1 := t0.Add(30 * time.Millisecond)
	for ms := 0; ms <= 250; ms += 10 {
		p, oa, ia, running := st.Step(t1.Add(time.Duration(ms)*time.Millisecond), false)
		if min(oa, ia) > 0.05 {
			t.Fatalf("mid-exit interrupt t=%dms ghosting: out=%.3f in=%.3f", ms, oa, ia)
		}
		if ms >= 220 && (running || p.CurrentID != "ext:p:d") {
			t.Fatalf("mid-exit interrupt did not settle on D: pair=%+v running=%v", p, running)
		}
	}

	// 进场中段打断（D -> E，120ms 后切至 F）：E 作为新退场层先淡出再显 F，零重影。
	if !st.SyncTarget("ext:p:e", false) {
		t.Fatal("expected D -> E transition")
	}
	t2 := t1.Add(300 * time.Millisecond)
	st.Step(t2, false)
	st.Step(t2.Add(120*time.Millisecond), false)
	if !st.SyncTarget("ext:p:f", false) {
		t.Fatal("expected mid-enter interruption to F")
	}
	t3 := t2.Add(125 * time.Millisecond)
	for ms := 0; ms <= 250; ms += 10 {
		p, oa, ia, running := st.Step(t3.Add(time.Duration(ms)*time.Millisecond), false)
		if min(oa, ia) > 0.05 {
			t.Fatalf("mid-enter interrupt t=%dms ghosting: out=%.3f in=%.3f", ms, oa, ia)
		}
		if ms >= 220 && (running || p.CurrentID != "ext:p:f") {
			t.Fatalf("mid-enter interrupt did not settle on F: pair=%+v running=%v", p, running)
		}
	}

	// 切离至空页头或减弱动效下立即切换无过渡。
	if st.SyncTarget("", false) {
		t.Fatal("leaving to empty header must hide immediately")
	}
	if st.SyncTarget("ext:p:a", false) {
		t.Fatal("entering from empty header must show immediately")
	}
	if st.SyncTarget("ext:p:b", true) {
		t.Fatal("reduced motion must switch immediately")
	}
}

func TestTSXSetPanelScopeLifecycleAndSlotGuards(t *testing.T) {
	dts, err := GeneratePluginTypeDefs()
	if err != nil {
		t.Fatalf("GeneratePluginTypeDefs: %v", err)
	}
	if !strings.Contains(dts, "setPanelScope(") || !strings.Contains(dts, "PanelScopeSpec") {
		t.Fatalf("generated .d.ts missing setPanelScope / PanelScopeSpec declaration")
	}

	projA := filepath.Join(t.TempDir(), "alpha")
	projB := filepath.Join(t.TempDir(), "beta")
	pageSrc := `
import { Column, Text } from "mygo/ui"
import { PlumeButton, PlumeHost } from "mygo/go"

export default function ScopePage() {
  const declare = () => {
    PlumeHost.setPanelScope({
      key: "  team-1  ",
      defaultProject: "` + filepath.ToSlash(projA) + `",
      projects: [
        { id: "p1", name: "Alpha", dir: "` + filepath.ToSlash(projA) + `" },
        { id: "dup", name: "Dup", dir: "` + filepath.ToSlash(projA) + `" },
        { id: "rel", name: "Rel", dir: "relative/path" },
        { id: "p2", dir: "` + filepath.ToSlash(projB) + `" }
      ],
      sessions: [
        { id: "s1", label: "Bot 1", member: "Bot 1", dir: "` + filepath.ToSlash(projA) + `" },
        { id: "s1", label: "Dup", member: "Dup" },
        { id: "s2", label: "Foreign", member: "Other" }
      ]
    })
  }
  const clearScope = () => {
    PlumeHost.setPanelScope(null)
  }
  return (
    <Column style={{ width: "fill", gap: 6 }}>
      <Text>ScopeReady</Text>
      <PlumeButton text="DeclareScope" onClick={declare} />
      <PlumeButton text="ClearScope" onClick={clearScope} />
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"Page.tsx": pageSrc})

	type scopeCall struct {
		pluginID, pageID, surfaceID string
		spec                        *PanelScopeSpec
	}
	var mu sync.Mutex
	var calls []scopeCall

	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pid string) (string, string, []pluginapi.AssetDigest, bool) {
				if pid == "com.acme.scope" {
					return uiDir, "gen-1", assets, true
				}
				return "", "", nil, false
			},
			SetPanelScope: func(pluginID, pageID, surfaceID string, scope *PanelScopeSpec) {
				mu.Lock()
				calls = append(calls, scopeCall{pluginID: pluginID, pageID: pageID, surfaceID: surfaceID, spec: scope})
				mu.Unlock()
			},
		},
	})
	defer ctrl.Close()

	const (
		pluginID    = "com.acme.scope"
		pageSurfID  = "ext:com.acme.scope:main"
		panelSurfID = "ext:com.acme.scope:side"
	)

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(
			pal,
			theme.AttachPointerCursor(ui.NewSignal(true)),
			markdownstyle.Attach(markdownstyle.StaticReader(markdownstyle.DefaultProfile())),
		)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ctrl.Render(MountSpec{
				PluginID:   pluginID,
				Generation: "gen-1",
				SurfaceID:  pageSurfID,
				SlotID:     "main",
				PageID:     pageSurfID,
				SlotKind:   pluginapi.UISlotPage,
				UISlot:     uischema.SlotPage,
				Entry:      "ui/Page.tsx",
			}, true)
		})
	}, 640, 400)
	defer tt.Close()

	if err := tt.Click("DeclareScope"); err != nil {
		t.Fatalf("click DeclareScope: %v", err)
	}
	tt.Frame()
	tt.Frame()

	mu.Lock()
	if len(calls) != 1 || calls[0].spec == nil {
		mu.Unlock()
		t.Fatalf("expected 1 SetPanelScope call, got %+v", calls)
	}
	got := calls[0]
	mu.Unlock()
	if got.pluginID != pluginID || got.pageID != pageSurfID || got.spec.Key != "team-1" {
		t.Fatalf("unexpected scope metadata: %+v", got)
	}
	if len(got.spec.Projects) != 2 || got.spec.Projects[0].Dir != filepath.Clean(projA) || got.spec.Projects[1].Name != filepath.Base(projB) {
		t.Fatalf("unexpected normalized projects: %+v", got.spec.Projects)
	}
	if len(got.spec.Sessions) != 2 || got.spec.Sessions[0].ID != "s1" || got.spec.Sessions[1].ID != "s2" {
		t.Fatalf("unexpected normalized sessions: %+v", got.spec.Sessions)
	}

	// 常驻独立页转入隐藏态（visible=false）时自动清零作用域，隐藏期内再次声明被静默拦截。
	ctrl.SetSurfaceVisible(pageSurfID, false)
	tt.Frame()
	mu.Lock()
	if len(calls) != 2 || calls[1].spec != nil {
		mu.Unlock()
		t.Fatalf("expected automatic nil scope clear on hide, calls=%+v", calls)
	}
	mu.Unlock()

	if err := tt.Click("DeclareScope"); err != nil {
		t.Fatalf("click DeclareScope while hidden: %v", err)
	}
	tt.Frame()
	mu.Lock()
	if len(calls) != 2 {
		mu.Unlock()
		t.Fatalf("hidden page must not publish non-nil panel scope, calls=%+v", calls)
	}
	mu.Unlock()

	// 恢复可见后再次声明，随后卸载表面必须自动清零作用域。
	ctrl.SetSurfaceVisible(pageSurfID, true)
	if err := tt.Click("DeclareScope"); err != nil {
		t.Fatalf("click DeclareScope after show: %v", err)
	}
	tt.Frame()
	ctrl.UnmountSurface(pageSurfID, "plugin_disabled")
	mu.Lock()
	if len(calls) != 4 || calls[2].spec == nil || calls[3].spec != nil {
		mu.Unlock()
		t.Fatalf("expected re-declare then unmount auto-clear, calls=%+v", calls)
	}
	mu.Unlock()

	// 非独立页槽位（panel）调用 PlumeHost.setPanelScope 必须被拒绝。
	ttPanel := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(
			pal,
			theme.AttachPointerCursor(ui.NewSignal(true)),
			markdownstyle.Attach(markdownstyle.StaticReader(markdownstyle.DefaultProfile())),
		)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ctrl.Render(MountSpec{
				PluginID:   pluginID,
				Generation: "gen-1",
				SurfaceID:  panelSurfID,
				SlotID:     "side",
				SlotKind:   pluginapi.UISlotPanel,
				UISlot:     uischema.SlotPanel,
				Entry:      "ui/Page.tsx",
			}, true)
		})
	}, 640, 400)
	defer ttPanel.Close()

	if err := ttPanel.Click("DeclareScope"); err != nil {
		t.Fatalf("click DeclareScope on panel slot: %v", err)
	}
	ttPanel.Frame()
	mu.Lock()
	afterPanelCount := len(calls)
	mu.Unlock()
	if afterPanelCount != 4 {
		t.Fatalf("non-page slot must not invoke SetPanelScope, got %d calls", afterPanelCount)
	}
}

func TestTSXPageHeaderFailureAndEmptyHideWithDragRegion(t *testing.T) {
	// 1. 资产缺失时 SlotPageHeader 不渲染大号降级卡，顶行保持空白且可拖拽。
	var errCount atomic.Int32
	ctrlMissing := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(string) (string, string, []pluginapi.AssetDigest, bool) {
				return "", "", nil, false
			},
			OnError: func(string, error) { errCount.Add(1) },
		},
	})
	defer ctrlMissing.Close()

	ttMissing := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal, theme.AttachPointerCursor(ui.NewSignal(true)))
		ui.Row().Style(s.Width(s.Fill), s.Height(40), s.Align(s.Center)).DragWindow().Children(func() {
			ctrlMissing.Render(MountSpec{
				PluginID:  "com.acme.missing",
				SurfaceID: "ext:com.acme.missing:hdr",
				SlotID:    "hdr",
				PageID:    "ext:com.acme.missing:main",
				SlotKind:  pluginapi.UISlotPageHeader,
				UISlot:    uischema.SlotPageHeader,
				Entry:     "ui/Header.tsx",
				Title:     "ShouldNotShowFallback",
			}, true)
		})
	}, 480, 80)
	defer ttMissing.Close()

	if errCount.Load() == 0 {
		t.Fatal("expected OnError called when staged assets missing")
	}
	if ttMissing.HasText("ShouldNotShowFallback") {
		t.Fatalf("SlotPageHeader must not render fallback card on load failure, texts=%q", ttMissing.Texts())
	}
	if !ttMissing.DragRegionAt(ui.Point{X: 200, Y: 20}) {
		t.Fatal("expected top row to remain draggable when SlotPageHeader fails to stage")
	}

	// 2. 异步 MountUI 失败后自动隐藏、不可点、读屏不可见，且空白区保持可拖拽。
	hdrSrc := `
import { Row, Text } from "mygo/ui"
import { PlumeButton } from "mygo/go"
export default function Header() {
  return (
    <Row style={{ gap: 6, align: "center" }}>
      <Text>HeaderLoaded</Text>
      <PlumeButton text="HeaderAction" onClick={() => {}} />
    </Row>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"Header.tsx": hdrSrc})
	ctrlFail := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pid string) (string, string, []pluginapi.AssetDigest, bool) {
				if pid == "com.acme.failhdr" {
					return uiDir, "gen-1", assets, true
				}
				return "", "", nil, false
			},
			MountUI: func(context.Context, string, pluginapi.UIMountRequest) (json.RawMessage, string, error) {
				return nil, "", errors.New("backend unavailable")
			},
		},
	})
	defer ctrlFail.Close()

	ttFail := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(
			pal,
			theme.AttachPointerCursor(ui.NewSignal(true)),
			markdownstyle.Attach(markdownstyle.StaticReader(markdownstyle.DefaultProfile())),
		)
		ui.Row().Style(s.Width(s.Fill), s.Height(40), s.Align(s.Center)).DragWindow().Children(func() {
			ctrlFail.Render(MountSpec{
				PluginID:   "com.acme.failhdr",
				Generation: "gen-1",
				SurfaceID:  "ext:com.acme.failhdr:hdr",
				SlotID:     "hdr",
				PageID:     "ext:com.acme.failhdr:main",
				SlotKind:   pluginapi.UISlotPageHeader,
				UISlot:     uischema.SlotPageHeader,
				Entry:      "ui/Header.tsx",
			}, true)
		})
	}, 480, 80)
	defer ttFail.Close()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		ttFail.Frame()
		if !ttFail.HasText("HeaderLoaded") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if ttFail.HasText("HeaderLoaded") {
		t.Fatal("expected SlotPageHeader to auto-hide after MountUI failure")
	}
	for _, info := range ttFail.AccessAll() {
		if info.Bounds.W > 0.5 && info.Bounds.H > 0.5 && (info.Name == "HeaderLoaded" || info.Name == "HeaderAction") {
			t.Fatalf("failed SlotPageHeader must be hidden from accessibility tree: %+v", info)
		}
	}
	if !ttFail.DragRegionAt(ui.Point{X: 120, Y: 20}) {
		t.Fatal("expected failed SlotPageHeader area to remain draggable")
	}
}
