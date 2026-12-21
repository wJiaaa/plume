// permission_session_override_test.go 覆盖主对话切换权限档位时清掉会话级覆写，让刚选的档位立刻对当前会话生效。
package tools

import (
	"testing"

	"plume/internal/app/state"
	"plume/internal/core/agent"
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
