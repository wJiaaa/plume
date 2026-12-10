// t3_fields_boundary_test.go 覆盖 nativeui.RenderOptions.Interactive 单入口字段的静态、动态热更新、nil 与 false 边界。
package nativeui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestT3NativeUIRenderOptionsInteractiveBoundaries(t *testing.T) {
	src := `<Card title="交互测试"><Button id="act1" send="已发送1">动作一</Button><Button id="act2" send="已发送2">动作二</Button></Card>`
	stDyn := NewBlockState()
	stNil := NewBlockState()
	interactive := ui.NewSignal(true)
	var dynSends, nilSends int

	tt := ui.NewTester(func() {
		if diag, err := Render(src, stDyn, RenderOptions{
			Key:         "t3-nui-dyn",
			Interactive: interactive.Get,
			OnSend:      func(_, _ string) bool { dynSends++; return true },
		}); err != nil || diag != nil {
			t.Fatalf("dyn render failed: err=%v diag=%+v", err, diag)
		}
		if diag, err := Render(`<Card title="静态只读"><Button id="act3" send="ok">只读按钮</Button></Card>`, stNil, RenderOptions{
			Key:    "t3-nui-nil",
			OnSend: func(_, _ string) bool { nilSends++; return true },
		}); err != nil || diag != nil {
			t.Fatalf("nil render failed: err=%v diag=%+v", err, diag)
		}
	}, 420, 320)
	defer tt.Close()
	tt.Frame()

	// Interactive=true 可触发发送；nil 默认 false 不可触发
	if err := tt.Click("动作一"); err != nil || dynSends != 1 {
		t.Fatalf("Interactive=true 应触发 OnSend: err=%v sends=%d", err, dynSends)
	}
	_ = tt.Click("只读按钮")
	if nilSends != 0 {
		t.Fatalf("Interactive=nil 默认 false 不应触发 OnSend，sends=%d", nilSends)
	}

	// 热更新为 false 后同节点原位禁用
	interactive.Set(false)
	tt.Frame()
	_ = tt.Click("动作二")
	if dynSends != 1 {
		t.Fatalf("Interactive 热更新为 false 后不应再触发 OnSend，sends=%d", dynSends)
	}

	// 再次热更新回 true 恢复交互
	interactive.Set(true)
	tt.Frame()
	if err := tt.Click("动作二"); err != nil || dynSends != 2 {
		t.Fatalf("Interactive 热更新回 true 后应恢复点击: err=%v sends=%d", err, dynSends)
	}
	assertCleanReactive(t, tt)
}
