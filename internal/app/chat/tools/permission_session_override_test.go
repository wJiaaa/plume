// permission_session_override_test.go 覆盖主对话切换权限档位时清掉会话级覆写，以及权限弹出菜单的布局与描述单行展示。
package tools

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestPermissionSwitchClearsSessionOverride(t *testing.T) {
	a := &state.App{Views: map[string]*state.SessionView{"s1": {PermOverride: agent.PermissionFull}}}
	a.Prefs.PermissionMode = string(agent.PermissionAsk)
	v := newView(a, &Host{})

	// 1. 会话覆写（计划批准「开启自动」或交接继承留下的）优先于全局设置，输入框显示的就是它。
	if got := v.sessionPermissionChoice("s1"); got != agent.PermissionFull {
		t.Fatalf("session override should win over global prefs, got %q", got)
	}

	// 2. 用户亲手切到「帮我批准」：全局设置改成 auto，会话覆写被清掉，这个会话立刻按 auto 跑。
	v.requestPermissionModeChangeFor(nil, "", "s1", agent.PermissionAuto)
	if a.Prefs.PermissionMode != string(agent.PermissionAuto) || a.Views["s1"].PermOverride != "" {
		t.Fatalf("switching to auto should save prefs and clear override: prefs=%q override=%q", a.Prefs.PermissionMode, a.Views["s1"].PermOverride)
	}
	if got := v.sessionPermissionChoice("s1"); got != agent.PermissionAuto {
		t.Fatalf("session should follow the newly chosen mode, got %q", got)
	}

	// 3. 切到「完全访问」先弹确认；确认后同样清掉会话覆写。
	a.Views["s1"].PermOverride = agent.PermissionAsk
	v.requestPermissionModeChangeFor(nil, "", "s1", agent.PermissionFull)
	win := a.MainWindow()
	if !win.Confirms.FullAccess || a.Prefs.PermissionMode != string(agent.PermissionAuto) {
		t.Fatalf("full access must wait for confirmation: confirm=%v prefs=%q", win.Confirms.FullAccess, a.Prefs.PermissionMode)
	}
	v.confirmEnableFullAccessFor(win)
	if a.Prefs.PermissionMode != string(agent.PermissionFull) || a.Views["s1"].PermOverride != "" {
		t.Fatalf("confirming full access should save prefs and clear override: prefs=%q override=%q", a.Prefs.PermissionMode, a.Views["s1"].PermOverride)
	}
	if got := v.sessionPermissionChoice("s1"); got != agent.PermissionFull {
		t.Fatalf("session should follow full access after confirmation, got %q", got)
	}
}

func TestPermissionMenuSubtitlesStaySingleLine(t *testing.T) {
	a := &state.App{CurrentID: "s-perm-width"}
	a.Prefs.PermissionMode = string(agent.PermissionFull)
	cp := a.EnsurePanes().Primary
	cp.SessionID = "s-perm-width"
	p := kit.PlumePalette(true, s.Hex("#339cff"), 0)
	p.Reduced = true
	h := &Host{}
	msgs := locales.In("zh-Hans")
	modes := []agent.PermissionMode{agent.PermissionAsk, agent.PermissionAuto, agent.PermissionFull}

	tt := ui.NewTester(func() {
		theme.With(p, func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20), s.Justify(s.End), s.Align(s.End)).Children(func() {
				// 单行基准文本，跨平台消除字形度量差异。
				ui.Text("ref-single-line").Key("perm-ref-line").Style(
					s.FontSize(theme.FontCaption),
					s.LineHeight(1.4),
					s.SingleLine(true),
				)
				BuildPermissionTriggerFor(a, h, false, cp)
			})
			BuildPermissionMenu(a, h)
		})
	}, 900, 560)
	defer func() {
		tt.SetLocale("")
		tt.Close()
	}()
	tt.SetLocale("zh-Hans")
	tt.Frame()

	ps := a.PaneScopeFor(cp)
	ps.PermOpen = true
	a.MainWindow().SetAnchorPane(cp)
	ps.SyncPermSignals()
	tt.Advance(120 * time.Millisecond)

	refRect, ok := tt.Find("ref-single-line")
	if !ok {
		t.Fatal("未找到单行基准文本")
	}
	menuRect, ok := tt.Find(msgs.PermMenuLabel())
	if !ok {
		t.Fatal("未找到权限弹出菜单")
	}
	if menuRect.W < PermissionMenuWidth-1.5 || menuRect.W > PermissionMenuWidth+1.5 {
		t.Fatalf("权限弹出菜单宽度 = %.2f, want %.2f (±1.5)", menuRect.W, PermissionMenuWidth)
	}
	for _, mode := range modes {
		desc := permissionModeDescFor(msgs, mode)
		actual, ok := tt.Find(desc)
		if !ok {
			t.Fatalf("找不到权限描述 %q", desc)
		}
		if actual.H > refRect.H+1.5 {
			t.Errorf("权限描述 %q 发生换行: actualH=%.2f singleLineH=%.2f (menuW=%.1f)",
				desc, actual.H, refRect.H, menuRect.W)
		}
	}
	assertCleanReactive(t, tt)
}
