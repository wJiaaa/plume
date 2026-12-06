package frame

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
)

func TestGitPanelCatalogShortcutAlignedToR(t *testing.T) {
	m := locales.In("zh-Hans")
	entries := listedPanelCatalog(m)
	var found *panelCatalogEntry
	for i := range entries {
		if entries[i].kind == state.PanelGit {
			found = &entries[i]
			break
		}
	}
	if found == nil {
		t.Fatal("面板目录应包含 Git 入口")
	}
	if found.tailKey != ui.KeyR {
		t.Fatalf("Git 面板 tailKey 应为 ui.KeyR，实际=%v", found.tailKey)
	}
	if !strings.HasSuffix(found.shortcutHint, "R") || strings.HasSuffix(found.shortcutHint, "G") {
		t.Fatalf("Git 面板快捷键文案应以 R 结尾而非 G，实际=%q", found.shortcutHint)
	}
}

func TestPanelWidthStrictlyIsolatedPerSessionWithDynamic40PercentDefault(t *testing.T) {
	a := &state.App{
		CurrentID: "sess-a",
		Prefs: state.Preferences{
			PanelWidth: 600, // 历史全局值不应干扰独立会话
			PanelSessions: map[string]state.SavedPanelState{
				"sess-a": {Open: true, Width: 520},
			},
		},
	}

	const winW, sideW float32 = 1400, 248
	avail := winW - kit.RailWidth - kit.CardInset - sideW

	// 1. 会话 A 使用自身记忆宽度 520。
	wA, _, _ := PanelWidthFor(a, winW, sideW)
	if wA != 520 {
		t.Fatalf("会话 A 应恢复自身记忆宽度 520，实际=%v", wA)
	}

	// 2. 切到未拖过宽度的会话 B：动态默认占工作区可用宽度 40%，绝不被会话 A 或全局 PanelWidth 污染。
	a.CurrentID = "sess-b"
	wB, minB, maxB := PanelWidthFor(a, winW, sideW)
	wantDefault := min(maxB, max(minB, float32(math.Round(float64(avail*0.4)))))
	if wB != wantDefault {
		t.Fatalf("未拖过宽度的会话 B 应动态默认占可用宽 40%% (%v)，实际=%v", wantDefault, wB)
	}

	// 3. 修改会话 B 的内存态宽度为 360 后，切回会话 A 仍保持 520，且全局 Prefs.PanelWidth 未被改写。
	a.Panels.SessionPanels = map[string]*state.SessionPanelState{
		"sess-b": {Open: true, Width: 360},
	}
	if wB2, _, _ := PanelWidthFor(a, winW, sideW); wB2 != 360 {
		t.Fatalf("会话 B 独立宽度应为 360，实际=%v", wB2)
	}
	a.CurrentID = "sess-a"
	if wA2, _, _ := PanelWidthFor(a, winW, sideW); wA2 != 520 {
		t.Fatalf("切回会话 A 应严格保持 520，实际=%v", wA2)
	}
	if a.Prefs.PanelWidth != 600 {
		t.Fatalf("单屏面板宽度读写不应改写全局 Prefs.PanelWidth，实际=%v", a.Prefs.PanelWidth)
	}
}

func TestSingleScreenNarrowWindowStacksPanelBelowChat(t *testing.T) {
	a := &state.App{
		CurrentID: "sess-narrow",
		Panels: state.PanelHostState{
			PanelOpen:        true,
			ActivePanelTabID: 1,
			PanelTabs:        []*state.PanelTab{{Id: 1, Kind: state.PanelStart}},
		},
	}
	h := &Host{SyncCurrentSessionPanelPersistence: func() {}}

	// 1. 可用宽 < ContentMinWidth(420) + PanelMinWidth(300) = 720 且高度足够时切为上下排；拉宽后自动恢复横排。
	if !ShouldStackSinglePanel(a, 640, 680, false) {
		t.Fatal("640px 窄工作区打开面板时应切换为上下排布局")
	}
	if ShouldStackSinglePanel(a, 760, 680, false) {
		t.Fatal("拉宽至 760px (>=720) 后应自动恢复左右横排布局")
	}
	if ShouldStackSinglePanel(a, 640, 680, true) {
		t.Fatal("面板全屏最大化时不应触发上下排布局")
	}

	// 2. 真渲染上下排：对话在上、面板在下、带 4px 间距、面板带标签行与纵向拖拽分隔热区。
	p := kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5)
	p.Reduced = true
	var chatRect, panelRect ui.Rect
	tester := ui.NewTester(func(c *ui.Context) {
		ui.Row(c).Width(640).Height(680).Children(func() {
			BuildSingleStackedLayout(a, h, c, p, 680, 1, false, func() {
				box := ui.Box(c.Key("test-chat-body")).Fill().Children(func() {
					ui.Text(c, "CHAT-TOP-BODY").FontSize(14).TextColor(p.Ink)
				})
				chatRect = box.Bounds()
			})
		})
		panelRect = a.Panels.PanelRect
	}, 660, 700)
	tester.SetLocale("zh-Hans")
	tester.Frame()
	tester.Frame()

	if !tester.HasText("CHAT-TOP-BODY") {
		t.Fatal("上下排上半部应渲染对话区内容")
	}
	m := locales.In("zh-Hans")
	if _, ok := tester.Find(m.PanelTabListLabel()); !ok {
		t.Fatalf("上下排面板顶部应渲染标签行，all=%+v", tester.AccessAll())
	}
	if _, ok := tester.Find(m.PanelResizeLabel()); !ok {
		t.Fatalf("上下排应渲染纵向拖拽调高分隔热区，all=%+v", tester.AccessAll())
	}
	if panelRect.Y <= chatRect.Y+chatRect.H {
		t.Fatalf("面板应位于对话下方并保留 4px 间距：chat=%+v panel=%+v", chatRect, panelRect)
	}
	gap := panelRect.Y - (chatRect.Y + chatRect.H)
	if gap < 3 || gap > 5 {
		t.Fatalf("对话与面板之间纵向间距应为 4px，实际=%v", gap)
	}
}

func TestSingleScreenStackedPanelStaysStackedWhileClosing(t *testing.T) {
	a := &state.App{
		CurrentID: "sess-closing",
		Panels: state.PanelHostState{
			PanelOpen:        false, // 刚点击收起面板，动画仍在 1->0 途中
			ActivePanelTabID: 1,
			PanelTabs:        []*state.PanelTab{{Id: 1, Kind: state.PanelStart}},
		},
	}
	h := &Host{SyncCurrentSessionPanelPersistence: func() {}}

	if !ShouldStackSinglePanel(a, 640, 680, false) {
		t.Fatal("窄窗关闭面板动画途中（PanelOpen=false）仍应维持上下排布局，防止面板瞬间跳回右侧并排")
	}
	if ShouldStackSinglePanel(a, 760, 680, false) {
		t.Fatal("宽窗关闭面板时不应触发上下排布局")
	}
	if ShouldStackSinglePanel(a, 640, 680, true) {
		t.Fatal("全屏最大化态不应触发上下排布局")
	}

	// 验证 BuildMainStageLayout 在横排/上下排切换与面板开合期间：
	// 1. 对话子树不被重挂载（AnimateFrom 不重播、聚焦输入框不丢焦）；
	// 2. 面板在底部以中间高度平滑收起，落位后清空 PanelRect 与 PanelLastBodyW。
	p := kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5)
	stacked := false
	progress := float32(0)
	a.Panels.PanelOpen = false
	a.Panels.PanelLastBodyW = 360
	var inputH ui.Handle
	var inputFocused bool
	var draft string
	var chipRect ui.Rect
	tester := ui.NewTester(func(c *ui.Context) {
		ui.Row(c).Width(640).Height(680).Children(func() {
			BuildMainStageLayout(a, h, c, p, 680, progress, 0, stacked, false, func() {
				ui.Column(c.Key("chat-col")).Grow(1).MinWidth(0).FillHeight().Children(func() {
					chip := ui.Box(c.Key("welcome-chip")).Size(80, 28).Background(p.Accent)
					chipRect = chip.Bounds()
					anim.AnimateFrom(c, chip, ui.Pose{Y: -12, Fade: 1}, ui.Pose{}, ui.Animation{
						Duration: 300 * time.Millisecond,
						Ease:     anim.EasePlumeOut,
					})
					ui.TextInput(c.Key("chat-input"), &draft).Height(32).Bind(&inputH)
				})
			})
		})
		inputFocused = inputH.Focused(c)
	}, 660, 700)
	tester.SetLocale("zh-Hans")
	tester.Frame()
	tester.ClickAt(40, 44)
	for range 25 {
		tester.Advance(20 * time.Millisecond)
		tester.Frame()
	}
	if !inputFocused {
		t.Fatal("前置条件失败：点击后输入框应已获得焦点")
	}
	chipPixelDiff := func() int {
		img := tester.Image()
		cx, cy := int(chipRect.X+chipRect.W/2), int(chipRect.Y+chipRect.H/2)
		cr, cg, cb, _ := img.At(cx, cy).RGBA()
		dr := int(cr>>8) - int(p.Shell.R)
		if dr < 0 {
			dr = -dr
		}
		dg := int(cg>>8) - int(p.Shell.G)
		if dg < 0 {
			dg = -dg
		}
		db := int(cb>>8) - int(p.Shell.B)
		if db < 0 {
			db = -db
		}
		return max(dr, max(dg, db))
	}
	if d := chipPixelDiff(); d < 40 {
		t.Fatalf("前置条件失败：入场完成后 welcome-chip 应完全显色，色差=%d rect=%+v", d, chipRect)
	}

	// 切到窄窗堆叠并打开面板：首帧 welcome-chip 不得闪回透明、输入框不丢焦、PanelLastBodyW 归零。
	stacked = true
	a.Panels.PanelOpen = true
	progress = 1
	tester.Frame()
	if !inputFocused {
		t.Fatal("切换至上下排并打开面板后输入框不应丢失焦点")
	}
	if d := chipPixelDiff(); d < 40 {
		t.Fatalf("切换至上下排首帧 welcome-chip 不应因重挂载重播淡入动画，色差=%d", d)
	}
	tester.Frame()
	if a.Panels.PanelLastBodyW != 0 {
		t.Fatalf("进入上下排模式后应清零历史横排 PanelLastBodyW，实际=%v", a.Panels.PanelLastBodyW)
	}
	openH := a.Panels.PanelRect.H
	if openH < 200 {
		t.Fatalf("展开后底部面板应具正常高度：panel=%+v", a.Panels.PanelRect)
	}

	// 关闭动画中段（PanelOpen=false, progress=0.5）：仍在底部渲染且高度约减半，输入框焦点保持。
	a.Panels.PanelOpen = false
	progress = 0.5
	tester.Frame()
	tester.Frame()
	if !inputFocused {
		t.Fatal("关闭底部面板途中输入框不应丢失焦点")
	}
	if a.Panels.PanelRect.H <= 10 || a.Panels.PanelRect.H >= openH-20 {
		t.Fatalf("关闭中段面板高度应在 0 与展开高度之间平滑缩小：mid=%v open=%v", a.Panels.PanelRect.H, openH)
	}

	// 关闭落位（progress=0）：清空 PanelRect，首帧不重挂载。
	progress = 0
	tester.Frame()
	if a.Panels.PanelRect.H != 0 || a.Panels.PanelRect.W != 0 {
		t.Fatalf("关闭落位后应清空 PanelRect，实际=%+v", a.Panels.PanelRect)
	}
	if !inputFocused || chipPixelDiff() < 40 {
		t.Fatalf("关闭落位后对话区不应重挂载：focused=%v chipDiff=%d", inputFocused, chipPixelDiff())
	}
}
