// native_builtins_test.go 验证直连本体的原生内置模块目录投影、启停开关路由与不可禁用保护。
package actions

import (
	"testing"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
)

func TestNativeBuiltinsCatalogProjectionAndToggle(t *testing.T) {
	enabled := true
	locked := true
	var lastToggled bool

	h := New(Deps{
		NativeBuiltins: []NativeBuiltinSpec{
			{
				ID:          "plume.usage",
				Name:        func(m locales.Messages) string { return m.UsagePluginName() },
				Description: func(m locales.Messages) string { return m.UsagePluginDesc() },
				Version:     "1.0.0",
				Category:    stateplugins.CategoryExtension,
				Icon:        icons.BarChart3,
				CanDisable:  true,
				HasSettings: true,
				IsEnabled:   func() bool { return enabled },
				SetEnabled: func(on bool) error {
					enabled = on
					lastToggled = on
					return nil
				},
			},
			{
				ID:         "plume.core-locked",
				CanDisable: false,
				IsEnabled:  func() bool { return locked },
				SetEnabled: func(on bool) error {
					locked = on
					return nil
				},
			},
		},
	})
	defer h.Close()

	m := locales.In("zh-Hans")
	items := h.PluginCatalog(m)
	if len(items) != 2 {
		t.Fatalf("期望目录包含 2 个原生内置模块，got=%d (%+v)", len(items), items)
	}
	usageItem := items[0]
	if usageItem.ID != "plume.usage" ||
		usageItem.Source != stateplugins.SourceBuiltin ||
		usageItem.Runtime != "native" ||
		!usageItem.DesiredEnabled ||
		usageItem.Status != stateplugins.StatusEnabled ||
		!usageItem.CanDisable ||
		!usageItem.HasSettings {
		t.Fatalf("原生内置模块目录投影字段异常: %+v", usageItem)
	}
	if !h.HasNativeBuiltinSettings("plume.usage") || h.HasNativeBuiltinSettings("plume.core-locked") {
		t.Fatal("HasNativeBuiltinSettings 判定异常")
	}
	if !h.IsPluginEnabled("plume.usage") {
		t.Fatal("初始 plume.usage 应处于启用态")
	}

	// 热停用 plume.usage，目录状态与 IsPluginEnabled 立即同步更新。
	if err := h.SetPluginEnabled("plume.usage", false); err != nil {
		t.Fatalf("停用 plume.usage 失败: %v", err)
	}
	if lastToggled || h.IsPluginEnabled("plume.usage") {
		t.Fatal("停用 plume.usage 后 IsPluginEnabled 应返回 false")
	}
	itemsAfter := h.PluginCatalog(m)
	if itemsAfter[0].DesiredEnabled || itemsAfter[0].Status != stateplugins.StatusDisabled || itemsAfter[0].Phase != "stopped" {
		t.Fatalf("停用后目录状态未更新: %+v", itemsAfter[0])
	}

	// 不可禁用的原生内置模块必须拒绝关闭。
	if err := h.SetPluginEnabled("plume.core-locked", false); err == nil {
		t.Fatal("CanDisable=false 的原生内置模块必须拒绝停用")
	}
	if !locked {
		t.Fatal("不可禁用模块状态不应被修改")
	}
}
