// config_dialog_test.go 验证配置改成弹窗：群页与私聊页头部不再有「对话/配置」分段和常驻的轨迹开关，
// 齿轮按钮与左栏右键菜单都能打开配置弹窗，弹窗逐帧弹出、点「完成」逐帧收起后回到对话。
package bots

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/engines/pluginsurface"
)

func TestConfigDialogOpensFromHeaderAndMenuFrameByFrame(t *testing.T) {
	m := locales.In("zh-Hans")
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	bridge.groups = newGroupFake(seedGroup("g000000000001", "攻关小组", "b000000000001", "b000000000002"))
	// 关掉「减弱动态效果」，弹窗的弹出、收起动效才会逐帧走。
	e := newTraceEnv(t, bridge, host, func(string) pluginsurface.SessionTrace { return pluginsurface.SessionTrace{} }, false)
	e.click("攻关小组")
	ws := e.workspace()
	if e.tt.HasText(m.BotsTabChat()) || e.tt.HasText(m.BotsFlowShow()) || e.tt.HasText(m.BotsFlowTitle()) {
		t.Fatalf("群页头部不应再有「对话/配置」分段、轨迹开关或轨迹面板，texts=%q", e.tt.Texts())
	}

	// 齿轮按钮打开弹窗：当帧就挂上，之后几帧在做弹出动效，最终静止。
	gear, ok := e.tt.AccessByRole(ui.RoleButton, m.BotsTabConfig())
	if !ok {
		t.Fatalf("群页头部应有配置按钮，texts=%q", e.tt.Texts())
	}
	e.tt.ClickAt(gear.Bounds.Center())
	if !e.tt.HasText(m.CommonDone()) || !e.tt.HasText(m.BotsGroupOwner()) {
		t.Fatalf("点配置按钮应弹出群配置弹窗，texts=%q", e.tt.Texts())
	}
	stepUntilIdle(t, e, "弹窗弹出")

	// 点「完成」：弹窗逐帧收起后卸载，回到对话，消息流和输入框都还在。
	if err := e.tt.Click(m.CommonDone()); err != nil {
		t.Fatal(err)
	}
	stepUntilIdle(t, e, "弹窗收起")
	if e.tt.HasText(m.CommonDone()) || ws.tab.Peek() != tabChat || !e.tt.HasText(m.BotsGroupPlaceholder("攻关小组")) {
		t.Fatalf("点完成应关掉弹窗回到对话，tab=%d texts=%q", ws.tab.Peek(), e.tt.Texts())
	}

	// 左栏右键菜单的「配置」也能打开同一个弹窗。
	if err := e.tt.RightClick("攻关小组"); err != nil {
		t.Fatal(err)
	}
	e.settle()
	if err := e.tt.Click(m.BotsTabConfig()); err != nil {
		t.Fatal(err)
	}
	e.settle()
	if !e.tt.HasText(m.CommonDone()) || ws.tab.Peek() != tabConfig || ws.selected.Peek() != "g000000000001" {
		t.Fatalf("右键菜单的配置应打开群配置弹窗，texts=%q", e.tt.Texts())
	}
	// 焦点在群名输入框里、名字没改过时，Esc 直接关弹窗。
	e.tt.Key(0, ui.KeyEscape)
	stepUntilIdle(t, e, "Esc 收起")
	if e.tt.HasText(m.CommonDone()) {
		t.Fatalf("Esc 应关掉配置弹窗，texts=%q", e.tt.Texts())
	}

	// 私聊页同样没有分段，配置也在弹窗里。
	e.click("小猫")
	if e.tt.HasText(m.BotsTabChat()) {
		t.Fatalf("私聊页头部不应再有「对话/配置」分段，texts=%q", e.tt.Texts())
	}
	e.clickAccess(ui.RoleButton, m.BotsTabConfig())
	if !e.tt.HasText(m.CommonDone()) || !e.tt.HasText(m.BotsDeleteAgent()) {
		t.Fatalf("私聊页的配置按钮应弹出拍档配置弹窗，texts=%q", e.tt.Texts())
	}
	e.assertClean()
}

func TestBotHeaderAvatarHasDistinctConfigLabel(t *testing.T) {
	m := locales.In("zh-Hans")
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	e := newBotsEnv(t, bridge, host)
	e.click("小猫")
	var names []string
	for _, info := range e.tt.AccessAll() {
		if info.Role == ui.RoleButton && strings.Contains(info.Name, m.BotsTabConfig()) {
			names = append(names, info.Name)
		}
	}
	wantAvatar := "小猫 " + m.BotsTabConfig()
	if len(names) != 2 {
		t.Fatalf("拍档页顶行应恰好有头像和齿轮两个配置按钮，实际 %v", names)
	}
	hasAvatar, hasGear := false, false
	for _, n := range names {
		if n == wantAvatar {
			hasAvatar = true
		}
		if n == m.BotsTabConfig() {
			hasGear = true
		}
	}
	if !hasAvatar || !hasGear {
		t.Fatalf("头像读屏名应为 %q、齿轮为 %q，实际 %v", wantAvatar, m.BotsTabConfig(), names)
	}
	e.clickAccess(ui.RoleButton, wantAvatar)
	if !e.tt.HasText(m.CommonDone()) || !e.tt.HasText(m.BotsDeleteAgent()) {
		t.Fatalf("点击头像按钮应打开配置弹窗，texts=%q", e.tt.Texts())
	}
	e.assertClean()
}

func TestBuildTopHeaderHiddenOnLoadingErrorEmpty(t *testing.T) {
	m := locales.In("zh-Hans")
	for _, tc := range []struct {
		name string
		hold string
		err  bool
	}{
		{name: "loading", hold: rpcList},
		{name: "error", err: true},
		{name: "empty"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bridge, host := newFakeBridge(), newFakeHost()
			bridge.hold = tc.hold
			if tc.err {
				bridge.errs[rpcList] = errors.New("load boom")
			}
			tt := ui.NewTester(func() {
				v := pluginsurface.View{
					PluginID:  "plume.bots",
					SurfaceID: "ext:plume.bots:bots",
					WindowID:  "hdr-" + tc.name,
					Call:      bridge.call,
					Subscribe: bridge.subscribe,
				}
				deps := host.native()
				deps.HostedHeader = true
				ui.Column().Children(func() {
					BuildTopHeader(v, deps)
					BuildPage(v, deps)
				})
			}, 800, 600)
			t.Cleanup(tt.Close)
			tt.SetLocale("zh-Hans")
			for range 3 {
				tt.Frame()
			}
			if _, ok := tt.AccessByRole(ui.RoleButton, m.BotsTabConfig()); ok {
				t.Fatalf("%s 态下顶行不应显示配置齿轮", tc.name)
			}
			if tc.name == "empty" && !tt.HasText(m.BotsEmptyTitle()) {
				t.Fatalf("empty 态下正文应显示空状态标题")
			}
			if tc.name == "error" && !tt.HasText(m.CommonRetry()) {
				t.Fatalf("error 态下正文应显示重试按钮")
			}
		})
	}
}

// stepUntilIdle 逐帧推进，要求动效至少持续两帧且在 60 帧内停下。
func stepUntilIdle(t *testing.T, e *botsEnv, what string) {
	t.Helper()
	animated := 0
	for range 60 {
		e.tt.Frame()
		if !e.tt.Animating() {
			if animated < 2 {
				t.Fatalf("%s应逐帧过渡（至少两帧在动），实际 %d 帧", what, animated)
			}
			return
		}
		animated++
	}
	t.Fatalf("%s的动效 60 帧内没停下", what)
}

func TestBotPeerContactToggleAndJumpBackFocus(t *testing.T) {
	m := locales.In("zh-Hans")
	b1, b2 := twoBots()[0], twoBots()[1]
	bridge, host := newFakeBridge(b1, b2), newFakeHost()
	e := newBotsEnv(t, bridge, host)
	e.click(b1.Name)
	e.clickAccess(ui.RoleButton, m.BotsTabConfig())
	if !e.tt.HasText(m.BotsFieldPeerContact()) {
		t.Fatalf("拍档配置弹窗必须渲染「允许工作区会话联络」开关，texts=%q", e.tt.Texts())
	}
	sw, ok := e.tt.AccessByRole(ui.RoleSwitch, m.BotsFieldPeerContact())
	if !ok {
		t.Fatalf("未找到「允许工作区会话联络」开关控件，texts=%q", e.tt.Texts())
	}
	e.tt.ClickAt(sw.Bounds.Center())
	e.tt.Advance(autoSaveDelay + 100*time.Millisecond)
	e.settle()
	if !bridge.bots[0].AllowPeerContact {
		t.Fatalf("开启开关后必须通过 bots.update 持久化 allowPeerContact=true，got=%+v", bridge.bots[0])
	}

	// 验证 FocusSession 可将已挂载工作区立即切到目标拍档并回到对话页。
	if !FocusSession("w-test", b2.SessionID) {
		t.Fatalf("FocusSession 应受理目标拍档会话 %q", b2.SessionID)
	}
	e.settle()
	ws := e.workspace()
	if ws.selected.Peek() != b2.ID || ws.tab.Peek() != tabChat {
		t.Fatalf("FocusSession 应聚焦 %q 并切回对话标签，got selected=%q tab=%d", b2.ID, ws.selected.Peek(), ws.tab.Peek())
	}
	e.assertClean()
}
