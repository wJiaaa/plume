// panel_scope_test.go 验证面板认哪个会话：没被插件页借用时跟着分屏里聚焦的那一侧，借用时只认借用的作用域。
package frame

import (
	"testing"

	"plume/internal/app/state"
)

func TestCurrentPanelSessionFollowsFocusedSplitUnlessBorrowed(t *testing.T) {
	a := &state.App{CurrentID: "sess-right"}
	a.EnsureSplitStage().OpenSplit("sess-left", "sess-right", 1280)
	ctrl := NewController(a, &Host{})
	if got := ctrl.currentPanelSessionID(); got != "sess-right" {
		t.Fatalf("没声明作用域时面板应跟着分屏里聚焦的那一侧：got %q", got)
	}
	a.CurrentID = "sess-left"
	if got := ctrl.currentPanelSessionID(); got != "sess-left" {
		t.Fatalf("焦点换到另一侧后面板应跟过去：got %q", got)
	}

	key := state.PanelScopeKey("ext:plume.bots:bots", "g1")
	a.SetPanelScope(&state.PanelScope{Key: key})
	if got := ctrl.currentPanelSessionID(); got != key {
		t.Fatalf("插件页借用面板时不应再认分屏聚焦的会话：got %q want %q", got, key)
	}
	a.SetPanelScope(nil)
	if got := ctrl.currentPanelSessionID(); got != "sess-left" {
		t.Fatalf("取消借用后应回到分屏聚焦的那一侧：got %q", got)
	}
}
