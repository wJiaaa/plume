// permission_session_override_test.go 覆盖单对话权限隔离、作用域隔离的完全访问确认窗及极简权限菜单排版。
package tools

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/agent"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestPermissionSessionScopedOverrideAndBypassConfirm(t *testing.T) {
	a := &state.App{CurrentID: "s1"}
	a.Prefs.SetPermissionMode(string(agent.PermissionAsk))
	var sessionCalls []struct {
		sid    string
		choice agent.PermissionMode
	}
	var defaultCalls []agent.PermissionMode
	h := &Host{Deps: Deps{
		SetSessionPermission: func(sid string, choice agent.PermissionMode) {
			sessionCalls = append(sessionCalls, struct {
				sid    string
				choice agent.PermissionMode
			}{sid: sid, choice: choice})
			a.AgentRuntime.Workflow.BeginSessionPermChange(sid, choice, false)
		},
		SetDefaultPermission: func(mode agent.PermissionMode) {
			defaultCalls = append(defaultCalls, mode)
			a.Prefs.SetPermissionMode(string(mode))
		},
	},
	}
	v := newView(a, h)

	// 1. 胶囊切到 auto 只改当前对话，绝不改写全局默认 Prefs.PermissionMode。
	v.requestSessionPermissionChangeFor(nil, "primary", "s1", agent.PermissionAuto)
	if a.Prefs.PermissionMode() != string(agent.PermissionAsk) {
		t.Fatalf("单对话切 auto 不应改写全局默认，prefs=%q", a.Prefs.PermissionMode())
	}
	if len(sessionCalls) != 1 || sessionCalls[0].sid != "s1" || sessionCalls[0].choice != agent.PermissionAuto {
		t.Fatalf("应通过 SetSessionPermission 写入单对话 auto，got=%+v", sessionCalls)
	}

	// 2. 单对话切入 bypass 先打开单对话作用域确认窗（IsGlobal=false），确认后按 Generation 精准生效。
	v.requestSessionPermissionChangeFor(nil, "primary", "s1", agent.PermissionBypass)
	win := a.MainWindow()
	if win.Confirms.PeekBypass() == nil || win.Confirms.PeekBypass().IsGlobal || win.Confirms.PeekBypass().TargetSessionID != "s1" {
		t.Fatalf("单对话切 bypass 应打开单对话确认窗，got=%+v", win.Confirms.PeekBypass())
	}
	gen := win.Confirms.PeekBypass().Generation
	// 错误代际不得误确认。
	v.confirmEnableBypassFor(win, gen+99)
	if win.Confirms.PeekBypass() == nil || len(sessionCalls) != 1 {
		t.Fatalf("过期代际不应触发单对话 bypass 确认")
	}
	v.confirmEnableBypassFor(win, gen)
	if win.Confirms.PeekBypass() != nil || len(sessionCalls) != 2 || sessionCalls[1].choice != agent.PermissionBypass {
		t.Fatalf("单对话 bypass 确认后应生效，confirm=%+v calls=%+v", win.Confirms.PeekBypass(), sessionCalls)
	}
	if a.Prefs.PermissionMode() != string(agent.PermissionAsk) {
		t.Fatalf("单对话开启 bypass 不得污染全局默认，prefs=%q", a.Prefs.PermissionMode())
	}

	// 3. 设置页发起全局完全访问确认窗（IsGlobal=true），确认后走 SetDefaultPermission。
	win.OpenGlobalBypassConfirm()
	if win.Confirms.PeekBypass() == nil || !win.Confirms.PeekBypass().IsGlobal {
		t.Fatalf("全局 bypass 应打开全局确认窗，got=%+v", win.Confirms.PeekBypass())
	}
	v.confirmEnableBypassFor(win, win.Confirms.PeekBypass().Generation)
	if len(defaultCalls) != 1 || defaultCalls[0] != agent.PermissionBypass || a.Prefs.PermissionMode() != string(agent.PermissionBypass) {
		t.Fatalf("确认全局 bypass 后应更新默认档位，defaultCalls=%+v prefs=%q", defaultCalls, a.Prefs.PermissionMode())
	}

	// 4. 在全局 bypass 下，从对话菜单把当前对话收紧回 auto，全局默认仍保持 bypass。
	v.requestSessionPermissionChangeFor(win, "primary", "s1", agent.PermissionAuto)
	if got := sessionCalls[len(sessionCalls)-1]; got.sid != "s1" || got.choice != agent.PermissionAuto {
		t.Fatalf("单对话收紧应把当前对话切回 auto，got=%+v", got)
	}
	if a.Prefs.PermissionMode() != string(agent.PermissionBypass) {
		t.Fatalf("单对话收紧 bypass 不应改写全局默认，prefs=%q", a.Prefs.PermissionMode())
	}
}

func TestPermissionMenuSubtitlesStaySingleLine(t *testing.T) {
	a := &state.App{CurrentID: "s-perm-width"}
	a.Prefs.SetPermissionMode(string(agent.PermissionBypass))
	cp := a.EnsurePanes().Primary
	cp.SessionID = "s-perm-width"
	p := theme.Compute(true, s.Hex("#339cff"), 0)
	p.Reduced = true
	h := &Host{}
	msgs := locales.In("zh-Hans")
	modes := []agent.PermissionMode{agent.PermissionAsk, agent.PermissionAuto, agent.PermissionBypass}

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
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
	}, 900, 560)
	defer func() {
		tt.SetLocale("")
		tt.Close()
	}()
	tt.SetLocale("zh-Hans")
	tt.Frame()

	// 完全访问生效时保持极简透明胶囊：呈现档位名，不附加额外退出按钮。
	if !tt.HasText(msgs.SettingsPermissionFull()) {
		t.Fatalf("完全访问态权限胶囊应显示档位名，texts=%q", tt.Texts())
	}

	ps := a.PaneScopeFor(cp)
	a.MainWindow().SetAnchorPane(cp)
	ps.SetPermOpen(true)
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
