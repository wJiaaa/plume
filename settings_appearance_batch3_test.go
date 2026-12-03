package main

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestBatch3AccentHexCompatPresetsAndFonts(t *testing.T) {
	// 老配置仅有 Accent 下标时无损继承。
	pLegacy := preferences{Accent: 2}
	if pLegacy.accentColor() != accentPresets[2].color {
		t.Fatalf("历史 Accent 下标 2 应映射到对应预设色：got=%+v", pLegacy.accentColor())
	}
	// 新字段 AccentColor 优先于历史 Accent 下标。
	pCustom := preferences{Accent: 2, AccentColor: "#FF5500"}
	if pCustom.accentColor() != ui.Hex("#FF5500") {
		t.Fatalf("自定义 AccentColor 应优先于下标：got=%+v", pCustom.accentColor())
	}

	// withHanFallback 应在 monospace 之前插入跨平台中文字体回退且不重复。
	stack := withHanFallback(`"JetBrains Mono", ui-monospace, Menlo, monospace`)
	if !strings.Contains(stack, `"PingFang SC"`) || !strings.Contains(stack, `"Microsoft YaHei UI"`) {
		t.Fatalf("withHanFallback 应补入中文回退字体：%s", stack)
	}
	if strings.Index(stack, `"PingFang SC"`) > strings.LastIndex(stack, "monospace") {
		t.Fatalf("中文字体回退应排在 monospace 之前：%s", stack)
	}
	if again := withHanFallback(stack); again != stack {
		t.Fatalf("withHanFallback 应幂等：%q vs %q", stack, again)
	}
}

func TestBatch3AppearanceThemeColorPopoverAndSkinReadOnly(t *testing.T) {
	h := newHarness(t)
	h.tester.SetDark(true)
	h.app.settingsOpen = true
	h.app.settingsSection = secAppearance
	h.settle()

	for _, want := range []string{"深色主题", "配色预设", "背景色", "前景色", "UI 字体", "代码字体"} {
		if !h.tester.HasText(want) {
			t.Fatalf("外观页第 3 批缺少预期文案 %q", want)
		}
	}

	// 点选 Moss 配色预设，应同时写入强调色与深色背景/前景色。
	if err := h.tester.Click("Moss"); err != nil {
		t.Fatalf("点击 Moss 预设失败：%v", err)
	}
	h.settle()
	if h.app.prefs.AccentColor != "#3ECF8E" || h.app.prefs.DarkBackground != "#121614" || h.app.prefs.DarkForeground != "#E6F2EC" {
		t.Fatalf("Moss 预设写入不完整：accent=%q bg=%q fg=%q", h.app.prefs.AccentColor, h.app.prefs.DarkBackground, h.app.prefs.DarkForeground)
	}

	// 打开强调色 Popover 取色器后点击设置窗外侧暗幕，必须只关取色器、不能误关设置弹窗！
	if err := h.tester.Click("强调色 color"); err != nil {
		t.Fatalf("点击强调色色块打开取色器失败：%v", err)
	}
	h.settle()
	if h.app.colorPickerKey != "set-color-accent" || !h.app.hasSettingsChildOverlay() {
		t.Fatalf("打开取色器后应登记为子浮层：key=%q childOverlay=%v", h.app.colorPickerKey, h.app.hasSettingsChildOverlay())
	}
	h.tester.ClickAt(8, 8)
	h.settle()
	if !h.app.settingsOpen {
		t.Fatal("打开取色浮层时点击设置外侧暗幕误关了整个设置弹窗")
	}
	if h.app.colorPickerKey != "" {
		t.Fatalf("点击外侧后应关闭取色浮层，实际 key=%q", h.app.colorPickerKey)
	}

	// 激活换肤工坊内置皮肤后，配色区应进入只读态并展示当前皮肤名，且保留用户原偏好。
	if len(h.app.skinStudio.view.Skins) > 0 {
		skinID := h.app.skinStudio.view.Skins[0].ID
		if !h.app.applySkinStudioID(&skinID) {
			t.Fatal("激活皮肤失败")
		}
		h.settle()
		if !h.tester.HasText("当前皮肤") {
			t.Fatal("皮肤激活时预设行应切换为「当前皮肤」只读展示")
		}
		if h.app.prefs.AccentColor != "#3ECF8E" {
			t.Fatalf("激活皮肤不应覆写用户原有自定义强调色，实际=%q", h.app.prefs.AccentColor)
		}
		h.app.applySkinStudioID(nil)
		h.settle()
	}

	// 自定义代码字体应同步进入 Markdown 主题。
	h.app.prefs.CodeFont = `"JetBrains Mono", ui-monospace, Menlo, monospace`
	th := h.app.replyMarkdownTheme(plumePalette(true, ui.Hex("#3ECF8E"), 0.6))
	if !strings.Contains(th.CodeFont, `"JetBrains Mono"`) || !strings.Contains(th.CodeFont, `"PingFang SC"`) {
		t.Fatalf("Markdown 主题未同步自定义代码字体与中文回退：%q", th.CodeFont)
	}
}
