// screenshot_composer_regression_test.go 验证 L4-01：输入框底部截图快捷按钮门控、点击接线与窄栏退让防溢出。
package shell

import (
	"context"
	"testing"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/agent"
)

type stubScreenshotPlugin struct{}

func (p *stubScreenshotPlugin) Manifest() stateplugins.BuiltinManifest {
	return stateplugins.BuiltinManifest{
		ID:             "plume.screenshot",
		Version:        "1.0.0",
		DefaultEnabled: true,
		CanDisable:     true,
	}
}
func (p *stubScreenshotPlugin) Activate(stateplugins.HostContext) error { return nil }
func (p *stubScreenshotPlugin) Deactivate(context.Context) error        { return nil }

// TestScreenshotComposerButtonVisibilityClickAndNarrowFit 验证截图按钮随偏好与插件开关显隐、点击触发 OpenGlobalScreenshot，
// 且在极窄三栏中按 Level 2 自动收起不挤出发送按钮。
func TestScreenshotComposerButtonVisibilityClickAndNarrowFit(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	h.app.Prefs.PermissionMode = string(agent.PermissionFull)

	reg := stateplugins.NewRegistry()
	if err := reg.Register(&stubScreenshotPlugin{}); err != nil {
		t.Fatal(err)
	}
	reg.ConfigureEnabled(func(string, bool) bool { return true })
	h.app.RT.Plugins = reg

	triggered := 0
	h.app.chat.composer.OpenGlobalScreenshot = func() { triggered++ }

	// 1. 默认偏好关闭：不显示截图按钮。
	h.app.Prefs.ScreenshotInComposer = state.BoolPtr(false)
	h.notifyAll()
	h.tester.Resize(1280, 760)
	h.settle()
	if _, ok := h.tester.Find("截图"); ok {
		t.Fatal("偏好关闭时输入框不应显示截图按钮")
	}

	// 2. 打开偏好 + 插件启用：显示截图按钮且点击调用 Bus.OpenGlobalScreenshot。
	h.app.Prefs.ScreenshotInComposer = state.BoolPtr(true)
	h.notifyAll()
	h.settle()
	shotRect, ok := h.tester.Find("截图")
	if !ok || shotRect.W <= 0 {
		t.Fatalf("偏好开启且插件启用时应显示截图按钮，texts=%q", h.tester.Texts())
	}
	if err := h.tester.Click("截图"); err != nil {
		t.Fatalf("点击截图按钮失败: %v", err)
	}
	h.settle()
	if triggered != 1 {
		t.Fatalf("点击截图按钮应调用 OpenGlobalScreenshot 1 次，实际=%d", triggered)
	}

	// 3. 热停用 plume.screenshot 插件：立即隐藏按钮。
	if err := reg.SetEnabled("plume.screenshot", false, func(string) stateplugins.HostContext { return nil }); err != nil {
		t.Fatal(err)
	}
	h.notifyAll()
	h.settle()
	if _, ok := h.tester.Find("截图"); ok {
		t.Fatal("停用 plume.screenshot 后输入框不应再显示截图按钮")
	}
	if err := reg.SetEnabled("plume.screenshot", true, func(string) stateplugins.HostContext { return nil }); err != nil {
		t.Fatal(err)
	}

	// 4. 窄栏下按 4 级宽度退让收起，发送按钮绝不溢出卡片右边界。
	h.app.SidebarOpen = true
	h.app.Panels.PanelOpen = true
	h.app.Prefs.PanelWidth = 340
	h.notifyAll()
	h.tester.Resize(960, 760)
	h.settle()
	inputRect, ok := h.tester.Find("消息")
	if !ok {
		t.Fatal("窄栏下未找到输入框")
	}
	sendRect, ok := h.tester.Find("发送")
	if !ok {
		t.Fatal("窄栏下未找到发送按钮")
	}
	if sendRect.X+sendRect.W > inputRect.X+inputRect.W+1-8 {
		t.Fatalf("窄栏下开启截图按钮偏好后发送按钮溢出卡片边界：send=%+v input=%+v", sendRect, inputRect)
	}
}
