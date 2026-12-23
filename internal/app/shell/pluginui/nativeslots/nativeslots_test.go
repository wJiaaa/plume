// nativeslots_test.go 验证 PR-4 声明式侧栏底槽与居中原生模态窗的零进程启动、120ms 悬停防抖与早退取消、
// 200ms 跨隙保活、冷启动直开与 5s 超时反馈、两层 Esc/子弹窗隔离及插件停用即时释放。
package nativeslots

import (
	"fmt"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

type mountCall struct {
	PluginID   string
	Generation string
	SlotID     string
	SurfaceID  string
	Kind       pluginapi.UISlotKind
}

type unmountCall struct {
	PluginID  string
	SurfaceID string
	Reason    string
}

type testHarness struct {
	ctrl            *Controller
	surfaces        *pluginsurface.State
	tester          *ui.Tester
	mounts          []mountCall
	unmounts        []unmountCall
	actions         []uischema.ActionEvent
	prepareOpenCnt  int
	closePopCnt     int
	popoverBlocked  bool
	generationAlive bool
	footerItems     []FooterSlotItem
	modalItems      []ModalSlotItem
	overlayVer      *ui.Signal[uint64]
	catalogVer      *ui.Signal[uint64]
}

func newTestHarness(t *testing.T, footerItems []FooterSlotItem, modalItems []ModalSlotItem) *testHarness {
	t.Helper()
	h := &testHarness{
		generationAlive: true,
		footerItems:     footerItems,
		modalItems:      modalItems,
		overlayVer:      ui.NewSignal(uint64(0)),
		catalogVer:      ui.NewSignal(uint64(0)),
	}
	h.surfaces = pluginsurface.NewState(func(_, _, _, _ string, ev uischema.ActionEvent) error {
		h.actions = append(h.actions, ev)
		return nil
	})
	h.surfaces.SetGestureIssuer(func(_, _, _, actID, _ string) (string, error) {
		return "tok_" + actID, nil
	})
	h.ctrl = New(Host{
		Surfaces:       h.surfaces,
		CatalogVersion: h.catalogVer.Get,
		FooterSlots:    func() []FooterSlotItem { return h.footerItems },
		ModalSlots:     func() []ModalSlotItem { return h.modalItems },
		MountSlot: func(pluginID, generation, slotID, surfaceID string, kind pluginapi.UISlotKind) {
			h.mounts = append(h.mounts, mountCall{
				PluginID: pluginID, Generation: generation, SlotID: slotID, SurfaceID: surfaceID, Kind: kind,
			})
		},
		UnmountSlot: func(pluginID, surfaceID, reason string) {
			h.unmounts = append(h.unmounts, unmountCall{
				PluginID: pluginID, SurfaceID: surfaceID, Reason: reason,
			})
		},
		IsGenerationAlive: func(_, _ string) bool { return h.generationAlive },
		IsPopoverBlocked:  func() bool { return h.popoverBlocked },
		WatchOverlayVersion: func() uint64 {
			return h.overlayVer.Get()
		},
		CloseTransientPopovers: func() { h.closePopCnt++ },
		PrepareOpenModal:       func() { h.prepareOpenCnt++ },
		ReduceMotion:           func() bool { return true },
		OnStateChanged:         func() {},
	})

	pal := theme.Compute(false, s.Color{}, 50)
	pal.Reduced = true
	palSig := ui.NewSignal(pal)

	h.tester = ui.NewTesterWith(func() {
		theme.Bind(palSig)
		ui.Row().Key("ns-test-root").Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			ui.Column().Key("ns-test-sidebar").Style(
				s.Width(220), s.NoShrink(true), s.Height(s.Fill),
				s.Justify(s.End), s.Padding(12),
			).Children(func() {
				ui.Row().Key("ns-test-footer").Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.End)).Children(func() {
					h.ctrl.BuildFooterButtons("main-")
				})
			})
			ui.Column().Key("ns-test-stage").Style(s.Grow(1), s.Height(s.Fill)).Children(func() {
				ui.Text("主对话舞台").Style(s.FontSize(14))
			})
		})
		h.ctrl.BuildFooterPopover()
		h.ctrl.BuildModalOverlay()
	}, 900, 640, ui.TesterOptions{
		Preferences:  ui.Preferences{ReduceMotion: true},
		ReduceMotion: true,
	})
	h.tester.SetLocale("zh-Hans")
	h.tester.Frame()
	return h
}

func makeFooterSurface(pluginID, gen, slotID string, rev uint64) pluginsurface.Surface {
	return pluginsurface.Surface{
		Owner:      pluginID,
		OwnerName:  "换肤工坊",
		Generation: gen,
		SurfaceID:  SurfaceKey(pluginID, slotID),
		SlotID:     slotID,
		Revision:   rev,
		Document: uischema.Document{
			SchemaVersion: uischema.SchemaVersion,
			Slot:          uischema.SlotSidebarFooter,
			ID:            "footer_doc",
			Title:         "换肤工坊",
			Icon:          "palette",
			Footer: &uischema.FooterSpec{
				Icon:                        "palette",
				PopoverTitle:                "换肤工坊",
				PopoverWidth:                332,
				PopoverMaxHeight:            420,
				HeaderActionLabel:           "更多",
				HeaderActionID:              "open_studio",
				HeaderActionRequiresGesture: true,
			},
			Nodes: []uischema.Node{
				{
					Kind:           uischema.NodeSelect,
					ID:             "mode",
					Presentation:   "segmented",
					Value:          "",
					SubmitOnChange: true,
					Options: []uischema.Option{
						{ID: "system", Label: "跟随系统"},
						{ID: "light", Label: "浅色"},
						{ID: "dark", Label: "深色"},
					},
				},
				{
					Kind: uischema.NodeCardGrid,
					CardGrid: &uischema.CardGridSpec{
						Layout:       "compact",
						MinCardWidth: 140,
						Gap:          6,
						Items: []uischema.CardGridItem{
							{
								ID:              "clawd_dark",
								Title:           "Clawd 深色",
								Selected:        true,
								ActionID:        "pick_clawd_dark",
								RequiresGesture: true,
								Preview: &uischema.SwatchPreview{
									Bg: "#121316", Sidebar: "#181a1f", Accent: "#d97757",
								},
							},
						},
					},
				},
			},
		},
	}
}

func makeModalSurface(pluginID, gen, slotID string, rev uint64, sub *uischema.SubDialogSpec) pluginsurface.Surface {
	return pluginsurface.Surface{
		Owner:      pluginID,
		OwnerName:  "换肤工坊",
		Generation: gen,
		SurfaceID:  SurfaceKey(pluginID, slotID),
		SlotID:     slotID,
		Revision:   rev,
		Document: uischema.Document{
			SchemaVersion: uischema.SchemaVersion,
			Slot:          uischema.SlotModal,
			ID:            "studio_modal",
			Title:         "换肤工坊",
			Icon:          "palette",
			Modal: &uischema.ModalSpec{
				MaxWidth:        660,
				MaxHeight:       760,
				BackdropStyle:   "translucent",
				DismissActionID: "close_studio",
			},
			SubDialog: sub,
			Nodes: []uischema.Node{
				{
					Kind: uischema.NodeText,
					Text: "主题与背景工坊主体",
				},
			},
		},
	}
}

func TestFooterSlotZeroLaunchOnStartupAndOrderCap(t *testing.T) {
	items := make([]FooterSlotItem, 5)
	for i := range items {
		items[i] = FooterSlotItem{
			PluginID:    fmt.Sprintf("com.example.p%d", i+1),
			DisplayName: fmt.Sprintf("插件%d", i+1),
			Generation:  "g1",
			SlotID:      "footer",
			Title:       fmt.Sprintf("底槽入口%d", i+1),
			Icon:        "palette",
			Order:       i + 1,
		}
	}
	h := newTestHarness(t, items, nil)

	if len(h.mounts) != 0 {
		t.Fatalf("启动渲染底槽按钮不应拉起任何插件进程，got mounts=%d", len(h.mounts))
	}
	for i := 1; i <= MaxFooterItems; i++ {
		if _, ok := h.tester.Find(fmt.Sprintf("底槽入口%d", i)); !ok {
			t.Fatalf("前 %d 个静态底槽按钮应正常渲染，缺失 底槽入口%d", MaxFooterItems, i)
		}
	}
	if _, ok := h.tester.Find("底槽入口5"); ok {
		t.Fatalf("超过上限 %d 的第 5 个底槽入口不应渲染", MaxFooterItems)
	}
}

func TestFooterSlotHover120msWarmupEarlyLeaveAndCrossGapGrace(t *testing.T) {
	const (
		pid    = "com.plumeai.skin-studio"
		gen    = "g1"
		slotID = "footer"
	)
	h := newTestHarness(t, []FooterSlotItem{{
		PluginID: pid, DisplayName: "换肤工坊", Generation: gen,
		SlotID: slotID, Title: "换肤工坊", Icon: "palette", ModalSlotID: "studio",
	}}, []ModalSlotItem{{
		PluginID: pid, DisplayName: "换肤工坊", Generation: gen,
		SlotID: "studio", Title: "换肤工坊", Icon: "palette",
	}})

	btnRect, ok := h.tester.Find("换肤工坊")
	if !ok {
		t.Fatal("未找到静态底槽按钮「换肤工坊」")
	}
	btnPt := ui.Point{X: btnRect.X + btnRect.W/2, Y: btnRect.Y + btnRect.H/2}
	awayPt := ui.Point{X: 700, Y: 100}

	// 1. 悬停第 0ms 并行预热（MountSlot 立即触发），未满 120ms 不弹出。
	h.tester.MoveTo(btnPt)
	if len(h.mounts) != 1 || h.mounts[0].Kind != pluginapi.UISlotSidebarFooter {
		t.Fatalf("悬停 t=0ms 应立即预热 sidebar_footer_item，got=%+v", h.mounts)
	}
	if h.ctrl.HasPopoverOpen() {
		t.Fatal("刚移入 0ms 不应立即弹出浮层")
	}

	// 2. 在 100ms 前移出按钮：取消计时器；晚到文档（140ms 后到达）绝不回弹。
	h.tester.Advance(50 * time.Millisecond)
	h.tester.MoveTo(awayPt)
	h.tester.Advance(100 * time.Millisecond)
	h.surfaces.SetSurfaces([]pluginsurface.Surface{makeFooterSurface(pid, gen, slotID, 1)})
	h.tester.Advance(80 * time.Millisecond)
	if h.ctrl.HasPopoverOpen() {
		t.Fatal("早于 120ms 移出按钮后，晚到首帧文档绝不应回弹浮层")
	}

	// 3. 重新悬停满 120ms：应弹出浮层，展示双色卡与三态分段器。
	h.tester.MoveTo(btnPt)
	h.tester.Advance(60 * time.Millisecond)
	if h.ctrl.HasPopoverOpen() {
		t.Fatal("悬停未满 120ms 时不应弹出浮层")
	}
	h.tester.Advance(80 * time.Millisecond)
	if !h.ctrl.HasPopoverOpen() {
		t.Fatal("悬停满 120ms 且首帧已就绪后应自动弹出快捷浮层")
	}
	for _, want := range []string{"跟随系统", "浅色", "深色", "Clawd 深色", "更多"} {
		if _, found := h.tester.Find(want); !found {
			t.Fatalf("底槽快捷浮层缺少文案 %q", want)
		}
	}

	// 4. 跨隙保活：离开按钮后在 200ms 内移入浮层卡片，浮层应保持打开。
	cardRect, ok := h.tester.Find("Clawd 深色")
	if !ok {
		t.Fatal("未定位到浮层内皮肤卡")
	}
	cardPt := ui.Point{X: cardRect.X + cardRect.W/2, Y: cardRect.Y + cardRect.H/2}
	h.tester.MoveTo(awayPt)
	h.tester.Advance(80 * time.Millisecond)
	if !h.ctrl.HasPopoverOpen() {
		t.Fatal("离开按钮后 200ms 跨隙宽限期内浮层不应提前关闭")
	}
	h.tester.MoveTo(cardPt)
	h.tester.Advance(260 * time.Millisecond)
	if !h.ctrl.HasPopoverOpen() {
		t.Fatal("指针移入浮层卡片后应持续保持打开")
	}

	// 5. 离开浮层卡片超过 200ms 后关闭，并在 2s 宽限后触发 UnmountSlot。
	h.tester.MoveTo(awayPt)
	h.tester.Advance(260 * time.Millisecond)
	if h.ctrl.HasPopoverOpen() {
		t.Fatal("离开浮层卡片超过 200ms 后应自动关闭")
	}
	h.tester.Advance(FooterUnmountGraceDelay + 100*time.Millisecond)
	if len(h.unmounts) == 0 {
		t.Fatal("浮层关闭超过卸载缓冲后应通知底层 UnmountSlot")
	}
}

func TestFooterSlotColdStartClickAndModalTimeout(t *testing.T) {
	const (
		pid = "com.plumeai.skin-studio"
		gen = "g1"
	)
	h := newTestHarness(t, []FooterSlotItem{{
		PluginID: pid, DisplayName: "换肤工坊", Generation: gen,
		SlotID: "footer", Title: "换肤工坊", Icon: "palette", ModalSlotID: "studio",
	}}, []ModalSlotItem{{
		PluginID: pid, DisplayName: "换肤工坊", Generation: gen,
		SlotID: "studio", Title: "换肤工坊", Icon: "palette",
	}})

	btnRect, ok := h.tester.Find("换肤工坊")
	if !ok {
		t.Fatal("未找到底槽图标按钮")
	}
	// 冷启动直击：悬停浮层从未发布文档，点击按钮仍须直接拉起 modal 槽位。
	if err := h.tester.Click("换肤工坊"); err != nil {
		t.Fatalf("点击底槽图标按钮失败: %v", err)
	}
	_ = btnRect
	if !h.ctrl.HasModalOpen() {
		t.Fatal("冷启动直击底槽按钮应立即打开关联模态窗")
	}
	if h.ctrl.HasPopoverOpen() {
		t.Fatal("点击直开模态窗时不应残留悬停浮层")
	}
	if h.prepareOpenCnt != 1 {
		t.Fatalf("打开模态窗应调用 PrepareOpenModal 清理冲突弹层，got=%d", h.prepareOpenCnt)
	}
	foundModalMount := false
	for _, mc := range h.mounts {
		if mc.Kind == pluginapi.UISlotModal && mc.SlotID == "studio" {
			foundModalMount = true
		}
	}
	if !foundModalMount {
		t.Fatalf("应触发 UISlotModal 挂载请求，got mounts=%+v", h.mounts)
	}
	if _, ok := h.tester.Find("加载中…"); !ok {
		t.Fatal("模态窗首帧文档未抵达前应展示加载中骨架反馈")
	}

	// 等待 5s 仍无首帧：进入超时态并显示「重试」按钮。
	h.tester.Advance(ModalSkeletonTimeout + 100*time.Millisecond)
	if _, ok := h.tester.Find("重试"); !ok {
		t.Fatal("超过 5s 未收到首帧文档时应显示超时重试按钮")
	}

	// 首帧抵达后无缝切入真实模态正文。
	h.surfaces.SetSurfaces([]pluginsurface.Surface{makeModalSurface(pid, gen, "studio", 1, nil)})
	h.tester.Frame()
	if _, ok := h.tester.Find("主题与背景工坊主体"); !ok {
		t.Fatal("模态首帧抵达后应立即渲染真实模态正文")
	}
}

func TestModalTranslucentBackdropSubDialogEscapeAndPluginDisable(t *testing.T) {
	const (
		pid = "com.plumeai.skin-studio"
		gen = "g1"
	)
	h := newTestHarness(t, nil, []ModalSlotItem{{
		PluginID: pid, DisplayName: "换肤工坊", Generation: gen,
		SlotID: "studio", Title: "换肤工坊", Icon: "palette",
	}})

	sub := &uischema.SubDialogSpec{
		ID:              "save_skin",
		Title:           "保存当前外观",
		ConfirmLabel:    "保存",
		CancelLabel:     "取消",
		SubmitActionID:  "confirm_save",
		DismissActionID: "cancel_save",
		Nodes: []uischema.Node{
			{
				Kind:        uischema.NodeInput,
				ID:          "skin_name",
				Label:       "皮肤名称",
				Required:    true,
				Placeholder: "输入名称",
			},
		},
	}
	modalSurf := makeModalSurface(pid, gen, "studio", 1, sub)
	h.surfaces.SetSurfaces([]pluginsurface.Surface{modalSurf})

	if !h.ctrl.OpenModal(pid, "studio") {
		t.Fatal("OpenModal 应成功打开已声明的模态窗")
	}
	h.tester.Frame()

	if _, ok := h.tester.Find("保存当前外观"); !ok {
		t.Fatal("内嵌子弹窗应渲染在主模态窗之上")
	}
	if !h.ctrl.IsSurfaceAlive(pid, gen, modalSurf.SurfaceID) {
		t.Fatal("打开中的模态窗表面应被识别为存活")
	}
	// 在子弹窗输入框写入草稿，后续验证插件停用关闭时草稿被彻底清空。
	if err := h.tester.Click("皮肤名称"); err != nil {
		t.Fatalf("聚焦子弹窗输入框失败: %v", err)
	}
	h.tester.Type("我的草稿主题")
	h.tester.Frame()

	// 1. 按 Esc：仅关闭上层子弹窗并触发取消动作，主模态窗保持打开。
	h.tester.Key(0, ui.KeyEscape)
	if !h.ctrl.HasModalOpen() {
		t.Fatal("子弹窗打开时按 Esc 只应关闭子弹窗，主模态窗必须保持打开")
	}
	if _, ok := h.tester.Find("保存当前外观"); ok {
		t.Fatal("按 Esc 后子弹窗应立即收起")
	}
	foundCancel := false
	for _, ev := range h.actions {
		if ev.ActionID == "cancel_save" {
			foundCancel = true
		}
	}
	if !foundCancel {
		t.Fatalf("关闭子弹窗应经独立取消通道派发 cancel_save，got=%+v", h.actions)
	}

	// 2. 重新打开新 ID 子弹窗，验证按下主遮罩不会穿透关闭主模态窗。
	sub2 := &uischema.SubDialogSpec{
		ID:              "import_skin",
		Title:           "导入皮肤",
		DismissActionID: "cancel_import",
		Nodes:           []uischema.Node{{Kind: uischema.NodeText, Text: "导入说明"}},
	}
	h.surfaces.SetSurfaces([]pluginsurface.Surface{makeModalSurface(pid, gen, "studio", 2, sub2)})
	h.tester.Frame()
	if _, ok := h.tester.Find("导入皮肤"); !ok {
		t.Fatal("新 ID 子弹窗应重新展示")
	}
	// 点击左上角空白遮罩位置，只应关闭子弹窗并置位防穿透，不关闭主模态窗。
	h.tester.ClickAt(ui.Point{X: 12, Y: 12})
	if !h.ctrl.HasModalOpen() {
		t.Fatal("点击子弹窗遮罩不应穿透关闭下层主模态窗")
	}

	// 3. 插件停用：立即撤下主模态窗、清空残留草稿并下发 plugin_disabled 卸载通知。
	h.ctrl.OnPluginDisabled(pid)
	h.tester.Frame()
	if h.ctrl.HasModalOpen() {
		t.Fatal("插件停用后应立即释放主模态窗，禁止残留暗幕锁死界面")
	}
	if h.ctrl.IsSurfaceAlive(pid, gen, modalSurf.SurfaceID) {
		t.Fatal("模态窗释放后 IsSurfaceAlive 应返回 false")
	}
	foundDisabledUnmount := false
	for _, u := range h.unmounts {
		if u.PluginID == pid && u.Reason == "plugin_disabled" {
			foundDisabledUnmount = true
		}
	}
	if !foundDisabledUnmount {
		t.Fatalf("插件停用应触发 reason=plugin_disabled 卸载通知，got=%+v", h.unmounts)
	}
	// 重新打开同代际同 ID 子弹窗时，之前输入的草稿必须已彻底清空（空提交应被必填校验拦截，不会带着旧草稿触发 confirm_save）。
	h.surfaces.SetSurfaces([]pluginsurface.Surface{makeModalSurface(pid, gen, "studio", 3, sub)})
	if !h.ctrl.OpenModal(pid, "studio") {
		t.Fatal("重新打开模态窗失败")
	}
	h.tester.Frame()
	beforeActs := len(h.actions)
	if err := h.tester.Click("保存"); err != nil {
		t.Fatalf("点击重开后的保存按钮失败: %v", err)
	}
	h.tester.Frame()
	if len(h.actions) != beforeActs {
		t.Fatalf("插件停用清理草稿后重开同 ID 子弹窗不应残留旧草稿并提交 confirm_save，got=%+v", h.actions[beforeActs:])
	}
}

func TestFooterSlotWarmupBreakdown(t *testing.T) {
	const (
		pid    = "com.plumeai.skin-studio"
		gen    = "g1"
		slotID = "footer"
	)
	h := newTestHarness(t, []FooterSlotItem{{
		PluginID: pid, DisplayName: "换肤工坊", Generation: gen,
		SlotID: slotID, Title: "换肤工坊", Icon: "palette",
	}}, nil)

	btnRect, ok := h.tester.Find("换肤工坊")
	if !ok {
		t.Fatal("未找到底槽图标按钮")
	}
	t0 := time.Now()
	h.tester.MoveTo(ui.Point{X: btnRect.X + btnRect.W/2, Y: btnRect.Y + btnRect.H/2})
	mountElapsed := time.Since(t0)
	if len(h.mounts) != 1 {
		t.Fatalf("预期立即触发 1 次并行预热挂载，got=%d", len(h.mounts))
	}

	// 模拟冷启动慢于 120ms：满 120ms 时进入等待首帧态，随后首帧一到立即弹出。
	h.tester.Advance(FooterHoverOpenDelay + 20*time.Millisecond)
	if h.ctrl.HasPopoverOpen() {
		t.Fatal("首帧未到达前不应弹出空白浮层")
	}
	tDoc := time.Now()
	h.surfaces.SetSurfaces([]pluginsurface.Surface{makeFooterSurface(pid, gen, slotID, 1)})
	h.tester.Frame()
	renderElapsed := time.Since(tDoc)
	if !h.ctrl.HasPopoverOpen() {
		t.Fatal("仍在悬停且等待首帧期间，文档抵达后应立即弹出浮层")
	}
	t.Logf("footer warmup breakdown: mount_dispatch=%v first_doc_to_open=%v", mountElapsed, renderElapsed)
}

func TestTSXModalOpensWithoutSkeletonTimeoutAndUnmountsOnClose(t *testing.T) {
	const (
		pid    = "com.plumeai.skin-studio"
		gen    = "g1"
		slotID = "studio"
	)
	surfaces := pluginsurface.NewState(nil)
	var (
		renderCalls  int
		unmountCalls int
		unmountReas  string
		declMounts   int
	)
	var ctrl *Controller
	ctrl = New(Host{
		Surfaces: surfaces,
		ModalSlots: func() []ModalSlotItem {
			return []ModalSlotItem{{
				PluginID:     pid,
				Origin:       "local",
				DisplayName:  "换肤工坊",
				Generation:   gen,
				SlotID:       slotID,
				Title:        "换肤工坊",
				Icon:         "palette",
				Presentation: pluginapi.PresentationTSX,
				Entry:        "ui/StudioModal.tsx",
			}}
		},
		MountSlot: func(_, _, _, _ string, _ pluginapi.UISlotKind) {
			declMounts++
		},
		RenderTSXModal: func(item ModalSlotItem) {
			renderCalls++
			ui.Column().Key("tsx-modal-stub").Children(func() {
				ui.Text("TSX Studio Ready: " + item.Entry)
			})
		},
		UnmountTSXModal: func(_ string, reason string) {
			unmountCalls++
			unmountReas = reason
		},
		TSXModalStyle: func(_ string) (float32, float32, string, bool) {
			return 720, 780, "translucent", true
		},
		ReduceMotion: func() bool { return true },
	})

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal)
		theme.ApplyContext(pal.Peek())
		ctrl.BuildModalOverlay()
	}, 960, 720)
	defer tt.Close()

	if !ctrl.OpenModal(pid, slotID) {
		t.Fatal("OpenModal should open TSX modal slot")
	}
	tt.Frame()
	if declMounts != 0 {
		t.Fatalf("TSX modal must not trigger declarative MountSlot, got %d", declMounts)
	}
	if renderCalls != 1 {
		t.Fatalf("expected RenderTSXModal called once, got %d", renderCalls)
	}
	if !tt.HasText("TSX Studio Ready: ui/StudioModal.tsx") {
		t.Fatalf("missing TSX modal body; texts=%q", tt.Texts())
	}

	// 超过 5s 后也不应触发声明式加载超时骨架，且 RefreshModalStyle 不应重建 TSX 表面。
	tt.Advance(ModalSkeletonTimeout + 200*time.Millisecond)
	ctrl.RefreshModalStyle()
	tt.Frame()
	if renderCalls != 1 {
		t.Fatalf("RefreshModalStyle must not remount TSX modal, renderCalls=%d", renderCalls)
	}
	if tt.HasText("重试") {
		t.Fatalf("TSX modal must never show declarative timeout fallback; texts=%q", tt.Texts())
	}

	// 关闭模态窗必须调用 UnmountTSXModal。
	ctrl.CloseModal(pid, slotID)
	tt.Frame()
	if ctrl.HasModalOpen() {
		t.Fatal("modal should be closed")
	}
	if unmountCalls != 1 || unmountReas != "modal_closed" {
		t.Fatalf("expected UnmountTSXModal(modal_closed) once, got count=%d reason=%q", unmountCalls, unmountReas)
	}
}

func TestTSXModalPreservesContentAndTranslucentStyleDuringExitAnimation(t *testing.T) {
	const (
		pid    = "com.plumeai.skin-studio"
		gen    = "g1"
		slotID = "studio"
	)
	surfaces := pluginsurface.NewState(nil)
	var (
		renderCalls  int
		unmountCalls int
		unmountReas  string
	)
	ctrl := New(Host{
		Surfaces: surfaces,
		ModalSlots: func() []ModalSlotItem {
			return []ModalSlotItem{{
				PluginID:     pid,
				Origin:       "local",
				DisplayName:  "换肤工坊",
				Generation:   gen,
				SlotID:       slotID,
				Title:        "换肤工坊",
				Icon:         "palette",
				Presentation: pluginapi.PresentationTSX,
				Entry:        "ui/StudioModal.tsx",
			}}
		},
		RenderTSXModal: func(_ ModalSlotItem) {
			renderCalls++
			ui.Column().Key("tsx-exit-stub").Children(func() {
				ui.Text("TSX Live Body During Exit")
			})
		},
		UnmountTSXModal: func(_ string, reason string) {
			unmountCalls++
			unmountReas = reason
		},
		TSXModalStyle: func(_ string) (float32, float32, string, bool) {
			return 660, 760, "translucent", true
		},
		ReduceMotion: func() bool { return false },
	})

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(true, theme.AccentBlue, 0.5) })
		theme.Bind(pal)
		theme.ApplyContext(pal.Peek())
		ctrl.BuildModalOverlay()
	}, 960, 720)
	defer tt.Close()

	if !ctrl.OpenModal(pid, slotID) {
		t.Fatal("OpenModal should open TSX modal")
	}
	tt.Advance(260 * time.Millisecond)
	if !tt.HasText("TSX Live Body During Exit") {
		t.Fatalf("expected TSX modal rendered; texts=%q", tt.Texts())
	}

	// 关闭后退场动画进行中（30ms）：HasModalOpen 立即为 false，但内容不得秒空、暗幕快照须保持 translucent、且尚未提前卸载 TSX。
	ctrl.CloseModal(pid, slotID)
	tt.Advance(30 * time.Millisecond)
	if ctrl.HasModalOpen() {
		t.Fatal("HasModalOpen must immediately report false on close")
	}
	if !tt.HasText("TSX Live Body During Exit") {
		t.Fatalf("modal body vanished before exit animation completed; texts=%q", tt.Texts())
	}
	if ctrl.closingModal == nil || !ctrl.closingModal.translucent {
		t.Fatalf("expected closingModal translucent snapshot preserved during exit, got %+v", ctrl.closingModal)
	}
	if unmountCalls != 0 {
		t.Fatalf("TSX instance must not unmount before exit animation finishes, got %d", unmountCalls)
	}
	if renderCalls != 1 {
		t.Fatalf("exit animation must not rebuild TSX content, got renderCalls=%d", renderCalls)
	}

	// 退场动画完成后（再推进 400ms）：Overlay 卸载并精准触发一次 UnmountTSXModal。
	tt.Advance(400 * time.Millisecond)
	if unmountCalls != 1 || unmountReas != "modal_closed" {
		t.Fatalf("expected single deferred UnmountTSXModal(modal_closed) after exit, got count=%d reason=%q", unmountCalls, unmountReas)
	}
	if ctrl.closingModal != nil {
		t.Fatalf("expected closingModal cleared after exit, got %+v", ctrl.closingModal)
	}
}

func TestFooterSlotButtonIconCenteredInsideActiveSurface(t *testing.T) {
	item := FooterSlotItem{
		PluginID:    "plume.theme",
		Generation:  "g1",
		SlotID:      "theme_palette",
		DisplayName: "主题外观",
		Title:       "主题外观",
		Icon:        "palette",
	}
	h := newTestHarness(t, []FooterSlotItem{item}, nil)
	defer h.tester.Close()

	// 激活悬停浮层，使底槽按钮进入 Active 浅灰底态。
	h.surfaces.SetSurfaces([]pluginsurface.Surface{makeFooterSurface(item.PluginID, item.Generation, item.SlotID, 1)})
	h.ctrl.openPopoverImmediate(item, item.SurfaceID())
	h.tester.Frame()

	btnAcc, ok := h.tester.AccessNamed("主题外观")
	if !ok {
		t.Fatalf("未找到侧栏底槽插件按钮，nodes=%v", h.tester.Texts())
	}
	r := btnAcc.Bounds
	img := h.tester.Image()
	scale := float32(img.Bounds().Dx()) / 900.0
	lumaAt := func(x, y float32) float64 {
		px := img.RGBAAt(int(x*scale), int(y*scale))
		return 0.299*float64(px.R) + 0.587*float64(px.G) + 0.114*float64(px.B)
	}

	// 校验按钮左右上角均被 Active 浅灰底色对称覆盖，避免 surface 被空内容挤到左侧成竖胶囊。
	bgLuma := lumaAt(r.X-8, r.Y+4)
	leftSurf := lumaAt(r.X+4, r.Y+4)
	rightSurf := lumaAt(r.X+r.W-4, r.Y+4)
	if bgLuma-leftSurf < 4 || bgLuma-rightSurf < 4 {
		t.Fatalf("底槽按钮激活态背景应铺满左右两侧：bg=%.1f left=%.1f right=%.1f bounds=%+v", bgLuma, leftSurf, rightSurf, r)
	}
	if diff := leftSurf - rightSurf; diff > 3 || diff < -3 {
		t.Fatalf("底槽按钮左右背景亮度应基本对称，不应偏向一侧：left=%.1f right=%.1f", leftSurf, rightSurf)
	}

	// 统计图标深色前景像素的水平质心，确保图标居中落在 30x30 视觉层内而非被挤到右侧。
	var sumX, count float64
	x0 := int((r.X + 2) * scale)
	x1 := int((r.X + r.W - 2) * scale)
	y0 := int((r.Y + 2) * scale)
	y1 := int((r.Y + r.H - 2) * scale)
	inkThresh := leftSurf - 25
	for py := y0; py < y1; py++ {
		for px := x0; px < x1; px++ {
			c := img.RGBAAt(px, py)
			luma := 0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B)
			if luma < inkThresh {
				sumX += float64(px) / float64(scale)
				count++
			}
		}
	}
	if count < 10 {
		t.Fatalf("按钮内未检测到足够图标前景像素：count=%.0f", count)
	}
	centroidX := sumX / count
	centerX := float64(r.X + r.W/2)
	if dx := centroidX - centerX; dx > 2.5 || dx < -2.5 {
		t.Fatalf("底槽图标应居中位于 30x30 按钮内：centroidX=%.2f centerX=%.2f dx=%.2f bounds=%+v", centroidX, centerX, dx, r)
	}
	if got := h.tester.Untracked(); len(got) > 0 {
		t.Fatalf("存在未追踪信号读取：%v", got)
	}
	if got := h.tester.StaticEffects(); len(got) > 0 {
		t.Fatalf("存在静态副作用：%v", got)
	}
}

func TestTSXModalChildOverlayProtectsEscapeAndBackdrop(t *testing.T) {
	const (
		pid    = "com.plumeai.skin-studio"
		slotID = "studio_modal"
	)
	surfaces := pluginsurface.NewState(nil)
	childOverlayOpen := true
	ctrl := New(Host{
		Surfaces: surfaces,
		ModalSlots: func() []ModalSlotItem {
			return []ModalSlotItem{{
				PluginID:     pid,
				Origin:       "market",
				DisplayName:  "换肤工坊",
				Generation:   "g1",
				SlotID:       slotID,
				Title:        "换肤工坊",
				Presentation: pluginapi.PresentationTSX,
				Entry:        "ui/StudioModal.tsx",
			}}
		},
		RenderTSXModal: func(_ ModalSlotItem) {
			ui.Column().Key("tsx-child-guard-stub").Children(func() {
				ui.Text("TSX Modal Guard Body")
			})
		},
		HasTSXOverlay: func(surfaceID string) bool {
			return surfaceID == SurfaceKey(pid, slotID) && childOverlayOpen
		},
		ReduceMotion: func() bool { return true },
	})

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal)
		theme.ApplyContext(pal.Peek())
		ctrl.BuildModalOverlay()
	}, 960, 720)
	defer tt.Close()

	if !ctrl.OpenModal(pid, slotID) {
		t.Fatal("OpenModal should open TSX modal")
	}
	tt.Frame()
	if !ctrl.HasModalOpen() {
		t.Fatal("expected TSX modal open")
	}

	// TSX 子弹层打开期间，按 Escape 与点击遮罩外侧均不得误关外层模态窗。
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if !ctrl.HasModalOpen() {
		t.Fatal("TSX 子弹层开启期间按 Escape 不得关闭父模态窗")
	}
	tt.ClickAt(ui.Point{X: 8, Y: 8})
	tt.Frame()
	if !ctrl.HasModalOpen() {
		t.Fatal("TSX 子弹层开启期间点击暗幕遮罩不得关闭父模态窗")
	}

	// 子弹层关闭后，按 Escape 应正常关闭外层 TSX 模态窗。
	childOverlayOpen = false
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if ctrl.HasModalOpen() {
		t.Fatal("TSX 子弹层关闭后按 Escape 应正常关闭父模态窗")
	}
}
