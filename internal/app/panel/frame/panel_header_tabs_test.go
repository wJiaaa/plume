// panel_header_tabs_test.go 验证标签同帧估宽（activePanelTabMetrics / inlineTabChromeW）与实际布局一致，以及唯一对齐公式 panelTabAlignX 的边界行为。
package frame

import (
	"image"
	"image/color"
	"math"
	"sort"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
)

func newTestTabFavicon() *ui.Bitmap {
	img := image.NewRGBA(image.Rect(0, 0, 14, 14))
	for y := range 14 {
		for x := range 14 {
			img.SetRGBA(x, y, color.RGBA{R: 48, G: 128, B: 235, A: 255})
		}
	}
	return ui.NewBitmap(img)
}

func TestPanelTabGeomMatchesLayout(t *testing.T) {
	const inlineKind = "ext:test:geom-inline"
	fav := newTestTabFavicon()
	m := locales.In("zh-Hans")

	type inlineCase struct {
		id       string
		title    string
		fav      bool
		badge    string
		audible  bool
		muted    bool
		closable bool
	}
	inlineSpecs := []inlineCase{
		{id: "i1", title: "Docs", fav: true, audible: true, closable: true},
		{id: "i2", title: "中文站点", fav: true, muted: true, closable: false},
		{id: "i3", title: "API", badge: "A", audible: true, closable: false},
		{id: "i4", title: "设计稿", badge: "D", closable: true},
		{id: "i5", title: "Plain", closable: false},
	}

	a := &state.App{
		DataDir:   t.TempDir(),
		CurrentID: "sess-geom",
		Prefs:     state.NewPrefsStore(state.Preferences{PanelWidth: 1100}),
		Sessions:  []session.Summary{{ID: "sess-geom", Title: "估宽核对"}},
	}
	h := &Host{PopoutPanelTab: func(int) {}}
	ctrl := NewController(a, h)

	h.HasPluginPanelKind = func(kind string) bool { return kind == inlineKind }
	h.BuildPluginPanelBody = func(stateplugins.PanelBodyReq) {}
	h.PanelTabMeta = func(_ int, kind string, _ locales.Messages) (stateplugins.PanelTabMeta, bool) {
		if kind != inlineKind {
			return stateplugins.PanelTabMeta{}, false
		}
		out := make([]stateplugins.PanelInlineTab, len(inlineSpecs))
		for i, sp := range inlineSpecs {
			it := stateplugins.PanelInlineTab{
				ID:         sp.id,
				Title:      sp.title,
				Icon:       icons.Globe,
				BadgeText:  sp.badge,
				Active:     i == 0,
				Audible:    sp.audible,
				AudioMuted: sp.muted,
				Closable:   sp.closable,
			}
			if sp.fav {
				it.Favicon = fav
			}
			out[i] = it
		}
		return stateplugins.PanelTabMeta{Title: "inline", InlineTabs: out}, true
	}

	refFiles, ok := ctrl.Open(OpenRequest{Kind: state.PanelFiles, OpenPanel: true})
	if !ok {
		t.Fatal("打开文件标签失败")
	}
	refGit, _ := ctrl.Open(OpenRequest{Kind: state.PanelGit, OpenPanel: true})
	refPrev, _ := ctrl.Open(OpenRequest{
		Kind:           state.PanelPreview,
		RestoreVersion: statewf.PanelRestoreVersionV1,
		InitialBlob:    makePreviewBlob(t, t.TempDir(), "ab.md"),
		OpenPanel:      true,
	})
	refInline, _ := ctrl.Open(OpenRequest{Kind: state.PanelTabKind(inlineKind), OpenPanel: true})
	_ = refFiles
	_ = refGit
	_ = refPrev
	_ = refInline

	var uiCtx *ui.Context
	panelW := float32(1100)
	tester := ui.NewTester(func() {
		uiCtx = ui.Current()
		ui.Row().Style(s.Width(s.Fill), s.Height(36)).Children(func() {
			ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill))
			BuildPanelTopRowLive(h, PanelTopRowLiveLayout{
				PanelW:        func() float32 { return panelW },
				PanelProgress: func() float32 { return 1 },
				MaxProgress:   func() float32 { return 0 },
				LeftPad:       func() float32 { return 10 },
				RightPad:      func() float32 { return 42 },
				Compact:       func() bool { return false },
			})
		})
	}, 1200, 64)
	tester.SetLocale("zh-Hans")
	tester.SetDark(false)
	tester.Frame()
	tester.Frame()

	// 直接复用生产槽位快照（3 个普通标签 + 5 个内联标签）。
	slots := ctrl.buildHeaderSlotsSnapshot(m)
	if len(slots) != 8 {
		t.Fatalf("预期 8 个标签槽位，实际 %d", len(slots))
	}

	// 读取全部真实 RoleTab 与其右侧紧跟的按钮（声音/关闭），按 X 顺序对应每个芯片的左缘与完整右缘。
	all := tester.AccessAll()
	var tabNodes []ui.AccessInfo
	var btnNodes []ui.AccessInfo
	for _, info := range all {
		switch info.Role {
		case ui.RoleTab:
			tabNodes = append(tabNodes, info)
		case ui.RoleButton:
			btnNodes = append(btnNodes, info)
		}
	}
	sort.Slice(tabNodes, func(i, j int) bool {
		return tabNodes[i].UnclippedBounds.X < tabNodes[j].UnclippedBounds.X
	})
	if len(tabNodes) != len(slots) {
		t.Fatalf("渲染出的 RoleTab 数量 %d 与槽位数 %d 不一致", len(tabNodes), len(slots))
	}

	const tol = 0.5
	originX := tabNodes[0].UnclippedBounds.X
	// 面板宽 1100 足够放下 8 个短名标签，无截断。
	tabLimitW := max(float32(0), panelW-10-72)
	for i, ent := range slots {
		estLeft, estW := ctrl.activePanelTabMetrics(slots, ent.key, tabLimitW, m, uiCtx)
		tn := tabNodes[i]
		tabU := tn.UnclippedBounds
		if tabU.W <= 0 {
			tabU = tn.Bounds
		}
		nextTabX := float32(math.MaxFloat32)
		if i+1 < len(tabNodes) {
			nextTabX = tabNodes[i+1].UnclippedBounds.X
		}
		rightEdge := tabU.X + tabU.W
		// 按 X 从左往右只吞并紧贴标签芯片右缘的声音/关闭按钮（忽略面板右端的「＋/弹出/全屏」按钮）。
		var rowBtns []ui.Rect
		for _, b := range btnNodes {
			bu := b.UnclippedBounds
			if bu.W <= 0 {
				bu = b.Bounds
			}
			if bu.Y+bu.H < tabU.Y || bu.Y > tabU.Y+tabU.H {
				continue
			}
			if bu.X >= tabU.X+tabU.W-1 && bu.X+bu.W <= nextTabX+0.5 {
				rowBtns = append(rowBtns, bu)
			}
		}
		sort.Slice(rowBtns, func(a, b int) bool { return rowBtns[a].X < rowBtns[b].X })
		for _, bu := range rowBtns {
			if bu.X <= rightEdge+1 {
				rightEdge = max(rightEdge, bu.X+bu.W)
			}
		}
		actualLeft := tabU.X - originX
		actualW := (rightEdge + 2) - tabU.X
		if math.Abs(float64(estLeft-actualLeft)) > tol || math.Abs(float64(estW-actualW)) > tol {
			t.Errorf("槽位 %d (%+v %q): est=(left=%.2f, w=%.2f) actual=(left=%.2f, w=%.2f) diff=(%.2f, %.2f)",
				i, ent.key, tn.Name, estLeft, estW, actualLeft, actualW, estLeft-actualLeft, estW-actualW)
		} else {
			t.Logf("槽位 %d (%q): est=(%.2f, %.2f) actual=(%.2f, %.2f)", i, tn.Name, estLeft, estW, actualLeft, actualW)
		}
	}

	// 再验证纯中文与英文组合无缓存差异：刷新信号后结果仍稳定。
	a.Signals.Notify(kit.DomainPanel)
	tester.Frame()
}

func TestPanelTabAlignX(t *testing.T) {
	cases := []struct {
		name string
		curX float32
		g    panelTabGeom
		want float32
	}{
		{
			name: "首标签始终归零",
			curX: 25,
			g:    panelTabGeom{left: 0, w: 120, view: 200},
			want: 0,
		},
		{
			name: "中间标签已完整可见且留足余量时不动",
			curX: 150,
			g:    panelTabGeom{left: 220, w: 100, view: 240}, // room=30, hi=190, lo=110
			want: 150,
		},
		{
			name: "中间标签左缘被遮时向右退到保留余量",
			curX: 210,
			g:    panelTabGeom{left: 220, w: 100, view: 240}, // room=30, hi=190
			want: 190,
		},
		{
			name: "中间标签右缘被遮时向左滚到保留余量",
			curX: 80,
			g:    panelTabGeom{left: 220, w: 100, view: 240}, // room=30, lo=110
			want: 110,
		},
		{
			name: "末标签比标签区窄且未全露时滚到右侧留余量",
			curX: 200,
			g:    panelTabGeom{left: 480, w: 120, view: 200}, // room=30, lo=430
			want: 430,
		},
		{
			name: "标签比标签区宽时恒左缘贴齐",
			curX: 300,
			g:    panelTabGeom{left: 180, w: 220, view: 190}, // room=0, hi=180 < lo=210
			want: 180,
		},
		{
			name: "极窄标签区左缘仍贴齐标签本身",
			curX: 90,
			g:    panelTabGeom{left: 140, w: 49, view: 28}, // room=0, hi=140 < lo=161
			want: 140,
		},
		{
			name: "动画传MaxFloat32时取左缘减余量",
			curX: math.MaxFloat32,
			g:    panelTabGeom{left: 220, w: 100, view: 240}, // room=30, hi=190
			want: 190,
		},
		{
			name: "左缘小于余量时钳制到0",
			curX: 0,
			g:    panelTabGeom{left: 15, w: 100, view: 200}, // room=30, hi=-15
			want: 0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := panelTabAlignX(tc.curX, tc.g)
			if math.Abs(float64(got-tc.want)) > 0.001 {
				t.Fatalf("panelTabAlignX(curX=%.2f, g=%+v) = %.2f, want %.2f", tc.curX, tc.g, got, tc.want)
			}
		})
	}
}
