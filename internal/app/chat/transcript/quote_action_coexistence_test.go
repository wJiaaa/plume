// quote_action_coexistence_test.go 验证划选悬浮工具栏中原生的「引用到输入框」「在侧聊追问」
// 与外部 UISlotQuoteAction 共存时的严格先后顺序、3 项溢出裁剪以及卸载重挂恢复。
package transcript

import (
	"slices"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/ui/tokens/theme"
)

func TestQuoteActionPopoverNativeBeforeExternalOverflowClipAndRemount(t *testing.T) {
	a := &state.App{CurrentID: "sess-q"}
	sv := &state.SessionView{Id: "sess-q"}
	sv.SelQuote.HasAnchor = true
	sv.SelQuote.Dismissed = false
	sv.SelQuote.AnchorLocalX = 120
	sv.SelQuote.AnchorTopDocY = 80
	sv.SelQuote.AnchorSpanH = 24
	a.Views = map[string]*state.SessionView{"sess-q": sv}

	cp := a.EnsurePanes().Primary
	cp.SessionID = "sess-q"
	cp.PaneRect = ui.Rect{X: 0, Y: 0, W: 640, H: 480}

	extItems := []stateplugins.SelectionActionItem{
		{Key: "ext:a:1", Label: "Ext-1"},
		{Key: "ext:a:2", Label: "Ext-2"},
		{Key: "ext:b:3", Label: "Ext-3"},
		{Key: "ext:b:4", Label: "Ext-4"},
	}
	revSig := ui.NewSignal(uint64(1))
	host := &Host{Deps: Deps{
		CanAskInSideChat: func(string) bool { return true },
		AskInSideChat:    func(string, string, string) {},
		PluginSlotsHost: PluginSlotsHost{
			SelectionActions: func(_ stateplugins.SelectionActionReq) []stateplugins.SelectionActionItem {
				return slices.Clone(extItems)
			},
		},
	},
	}

	pal := theme.Compute(false, s.RGB(37, 99, 235), 0.5)
	pal.Reduced = true
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		el := ui.Box().Key("sel-coexist-host").Style(s.Width(s.Fill), s.Height(s.Fill)).Focusable().AutoFocus()
		listRect := ui.Rect{X: 0, Y: 0, W: 640, H: 480}
		ui.Dynamic(func() {
			_ = revSig.Get()
			newView(a, host).buildSelectionQuoteHostCore(
				sv, cp, el,
				func() ui.Rect { return listRect },
				func() ui.Rect { return ui.Rect{X: 20, Y: 80, W: 300, H: 24} },
				nil,
				func() string { return "划选文本" },
				func() string { return "assistant" },
				func() float32 { return 0 },
				nil,
				nil,
				theme.Reader(),
			)
		})
	}, 640, 480)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	collectMenuItems := func() []string {
		var out []string
		for _, n := range tt.AccessAll() {
			if n.Role == ui.RoleMenuItem && n.Name != "" {
				out = append(out, n.Name)
			}
		}
		return out
	}

	// 1. 原生「引用到输入框」「在侧聊追问」排最前，外部 3 项按序排后，第 4 项 Ext-4 必须被裁剪。
	items := collectMenuItems()
	if len(items) != 5 {
		t.Fatalf("expected 2 native + 3 clipped external quote actions, got %v", items)
	}
	if items[2] != "Ext-1" || items[3] != "Ext-2" || items[4] != "Ext-3" {
		t.Fatalf("expected native items before [Ext-1 Ext-2 Ext-3], got %v", items)
	}
	if slices.Contains(items, "Ext-4") {
		t.Fatalf("4th external quote_action must be clipped, got %v", items)
	}

	// 2. 卸载全部外部 quote_action 后，仅余 2 个原生按钮，绝不影响原生划选动作。
	extItems = nil
	sv.SelQuote.Bump()
	revSig.Set(2)
	tt.Frame()
	tt.Frame()
	afterUnmount := collectMenuItems()
	if len(afterUnmount) != 2 || slices.Contains(afterUnmount, "Ext-1") {
		t.Fatalf("unmounting external quote_action must leave only 2 native actions, got %v", afterUnmount)
	}

	// 3. 重挂外部 quote_action 后恢复原生在前、外部在后顺序。
	extItems = []stateplugins.SelectionActionItem{
		{Key: "ext:a:1", Label: "Ext-1"},
		{Key: "ext:a:2", Label: "Ext-2"},
	}
	sv.SelQuote.Bump()
	revSig.Set(3)
	tt.Frame()
	tt.Frame()
	afterRemount := collectMenuItems()
	if len(afterRemount) != 4 || afterRemount[2] != "Ext-1" || afterRemount[3] != "Ext-2" {
		t.Fatalf("remounting external quote_action must restore order after native actions, got %v", afterRemount)
	}
}
