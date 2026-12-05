package frame

import (
	"math"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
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
	a.SessionPanels = map[string]*state.SessionPanelState{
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
		CurrentID:        "sess-narrow",
		PanelOpen:        true,
		ActivePanelTabID: 1,
		PanelTabs:        []*state.PanelTab{{Id: 1, Kind: state.PanelStart}},
	}
	a.Bus.SyncCurrentSessionPanelPersistence = func() {}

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
			BuildSingleStackedLayout(a, c, p, 680, 1, false, func() {
				box := ui.Box(c.Key("test-chat-body")).Fill().Children(func() {
					ui.Text(c, "CHAT-TOP-BODY").FontSize(14).TextColor(p.Ink)
				})
				chatRect = box.Bounds()
			})
		})
		panelRect = a.PanelRect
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
