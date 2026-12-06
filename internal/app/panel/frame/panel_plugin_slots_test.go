package frame

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/ui/tokens/theme"
)

type stubStagePlugin struct {
	active bool
}

func (p *stubStagePlugin) Manifest() stateplugins.BuiltinManifest {
	return stateplugins.BuiltinManifest{
		ID:             "plume.test-panel-stage",
		Version:        "1.0.0",
		DefaultEnabled: true,
		CanDisable:     true,
	}
}
func (p *stubStagePlugin) Activate(stateplugins.HostContext) error { return nil }
func (p *stubStagePlugin) Deactivate(context.Context) error        { return nil }
func (p *stubStagePlugin) IsStageActive() bool                     { return p.active }
func (p *stubStagePlugin) ActiveSessionID() string                 { return "" }
func (p *stubStagePlugin) VisibleSessionIDs() []string             { return nil }
func (p *stubStagePlugin) BuildStageBody(*ui.Context, theme.Palette, float32, float32, func(stateplugins.PaneRenderReq)) bool {
	return p.active
}

func TestPanelWidthForReservesDualSplitWidthWithoutAffectingSingleScreen(t *testing.T) {
	reg := stateplugins.NewRegistry()
	stub := &stubStagePlugin{active: false}
	if err := reg.Register(stub); err != nil {
		t.Fatal(err)
	}
	reg.ConfigureEnabled(func(string, bool) bool { return true })

	a := &state.App{
		Prefs: state.Preferences{PanelWidth: 500},
		RT:    &state.Runtime{Plugins: reg},
	}

	avail1500 := float32(1500) - kit.RailWidth - kit.CardInset - 248

	// 1. 单屏模式：100% 保持既有计算公式。
	wSingle, minSingle, maxSingle := PanelWidthFor(a, 1500, 248)
	if wSingle != 500 || minSingle != kit.PanelMinWidth || maxSingle != avail1500-kit.ContentMinWidth {
		t.Fatalf("单屏公式不应变化：got=(%v, %v, %v)", wSingle, minSingle, maxSingle)
	}

	// 2. 双分屏激活：在 1240px（avail=936 >= 642+260）下为中央双屏预留 2*320+2 = 642px，右侧面板最小压到 260px，三栏仍可共存。
	stub.active = true
	avail1240 := float32(1240) - kit.RailWidth - kit.CardInset - 248
	wSplit, minSplit, maxSplit := PanelWidthFor(a, 1240, 248)
	wantMax := avail1240 - (splitPaneMinWidth*2 + 2)
	if wSplit != wantMax || minSplit != splitPanelMinWidth || maxSplit != wantMax {
		t.Fatalf("1240px 双分屏下应为两屏预留 642px 并允许面板压到 260px：got=(%v, %v, %v) wantMax=%v", wSplit, minSplit, maxSplit, wantMax)
	}
	if avail1240-wSplit < splitPaneMinWidth*2+1 {
		t.Fatalf("双分屏剩余舞台宽不足 641px：%v", avail1240-wSplit)
	}

	// 3. 更窄窗口（1160px, available=856 < 642+260）无法同时容纳双屏与 260px 面板，优雅退回常规单屏最小内容宽公式。
	avail1160 := float32(1160) - kit.RailWidth - kit.CardInset - 248
	wNarrow, minNarrow, maxNarrow := PanelWidthFor(a, 1160, 248)
	if minNarrow != kit.PanelMinWidth || maxNarrow != avail1160-kit.ContentMinWidth || wNarrow != maxNarrow {
		t.Fatalf("过窄窗口回落常规公式不符：got=(%v, %v, %v) wantMax=%v", wNarrow, minNarrow, maxNarrow, avail1160-kit.ContentMinWidth)
	}
}

func TestClosePanelReturnsFocusToActiveSplitPaneOrLegacyInput(t *testing.T) {
	a := &state.App{
		Panels: state.PanelHostState{
			PanelOpen:        true,
			ActivePanelTabID: 1,
			PanelTabs:        []*state.PanelTab{{Id: 1, Kind: state.PanelStart}},
		},
	}
	h := &Host{SyncCurrentSessionPanelPersistence: func() {}}
	a.EnsurePanes()
	sec, ok := a.Composer.Panes.OpenSecondary("s2")
	if !ok {
		t.Fatal("预期成功打开副分屏")
	}

	var legacyText, secText, panelText string
	var panelInputHandle ui.Handle
	var focusPanel, closeNow, forceCloseLast bool
	var legacyFocused, secFocused bool

	tester := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() {
			ui.TextInputBase(c.Key("legacy-in"), &legacyText).Bind(&a.Composer.InputHandle)
			if a.Composer.Panes.IsSplit() {
				ui.TextInputBase(c.Key("sec-in"), &secText).Bind(&sec.Composer.InputHandle)
			}
			ui.Box(c.Key("panel-box")).Bind(&a.Panels.PanelHandle).Children(func() {
				ui.TextInputBase(c.Key("panel-in"), &panelText).Bind(&panelInputHandle)
			})
			if focusPanel {
				focusPanel = false
				panelInputHandle.Focus(c)
			}
			if closeNow {
				closeNow = false
				(&view{App: a, host: h}).closePanel(c)
			}
			if forceCloseLast {
				forceCloseLast = false
				ForceClosePanelTab(a, h, c, 2)
			}
			legacyFocused = a.Composer.InputHandle.Focused(c)
			secFocused = sec.Composer.InputHandle.Focused(c)
		})
	}, 640, 480)

	// 1. 双分屏激活且副屏为焦点时，从面板内关闭面板应将焦点归还副屏输入框而非全局 a.InputHandle。
	tester.Frame()
	focusPanel = true
	tester.Frame()
	tester.Frame()
	closeNow = true
	tester.Frame()
	tester.Frame()
	if !secFocused || legacyFocused {
		t.Fatalf("双分屏关闭面板应回焦当前激活窗格输入框：secFocused=%v legacyFocused=%v", secFocused, legacyFocused)
	}

	// 2. 收起为单屏后，关闭最后一个面板标签应回焦单屏全局 a.InputHandle。
	a.Composer.Panes.ClosePane(sec.ID)
	a.Panels.PanelOpen = true
	a.Panels.PanelTabs = []*state.PanelTab{{Id: 2, Kind: state.PanelStart}}
	a.Panels.ActivePanelTabID = 2
	focusPanel = true
	tester.Frame()
	tester.Frame()
	forceCloseLast = true
	tester.Frame()
	tester.Frame()
	if !legacyFocused {
		t.Fatal("单屏关闭最后一个面板标签应回焦 a.InputHandle")
	}
}
