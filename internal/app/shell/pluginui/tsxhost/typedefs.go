//go:build !mygo_noinspector

// typedefs.go 在开发/测试构建中基于宿主真实绑定生成外部 TSX 插件消费的 TypeScript 声明文件（.d.ts），
// 覆盖 PlumeHost（含 annotateMedia 等受控桥接）、共享信号及 PlumeImageRef（media:// / maxSide / fallback*）等组件。
package tsxhost

import (
	"os"
	"path/filepath"

	tsx "github.com/egoist/mygo-tsx"
	"github.com/egoist/mygo/ui"
)

// WritePluginTypeDefs 将 PlumeHost、全部共享信号与所有已注册 Plume* 原生组件的强类型 .d.ts 写入 path。
func WritePluginTypeDefs(path string) error {
	app := buildSchemaOnlyTSXApp()
	defer app.Close()
	return app.WriteTypes(path)
}

// GeneratePluginTypeDefs 返回当前 TSX 宿主全部绑定服务、共享信号与 Plume* 组件的 .d.ts 声明文本。
func GeneratePluginTypeDefs() (string, error) {
	dir, err := os.MkdirTemp("", "plume-tsx-dts-*")
	if err != nil {
		return "", err
	}
	defer func() {
		_ = os.RemoveAll(dir) // 临时目录清理失败不影响已读取的声明内容
	}()
	outPath := filepath.Join(dir, "plume-tsx.d.ts")
	if err := WritePluginTypeDefs(outPath); err != nil {
		return "", err
	}
	raw, err := os.ReadFile(outPath)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func buildSchemaOnlyTSXApp() *tsx.App {
	app := tsx.New(tsx.Options{
		Source:    "export default function Schema() { return null }",
		OnConsole: makeSafeConsoleHandler("schema", nil),
	})
	app.BindAs("PlumeHost", &pluginHostBridge{})
	tsx.BindSignal(app, "darkMode", ui.NewSignal(false))
	tsx.BindSignal(app, "locale", ui.NewSignal("zh-Hans"))
	tsx.BindSignal(app, "pointerCursor", ui.NewSignal(false))
	tsx.BindSignal(app, "reducedMotion", ui.NewSignal(false))
	tsx.BindSignal(app, "sessionId", ui.NewSignal(""))
	tsx.BindSignal(app, "theme", ui.NewSignal(ThemeTokens{}))
	tsx.BindSignal(app, "windowActive", ui.NewSignal(true))
	tsx.BindSignal(app, "windowHidden", ui.NewSignal(false))
	tsx.BindSignal(app, "surfaceVisible", ui.NewSignal(true))
	tsx.BindSignal(app, "surfaceWidth", ui.NewSignal(0.0))
	tsx.BindSignal(app, "surfaceHeight", ui.NewSignal(0.0))
	tsx.BindSignal(app, "fontSize", ui.NewSignal(14.0))
	tsx.BindSignal(app, "permissionMode", ui.NewSignal(""))
	registerPlumeWidgets(app, nil, nil)
	return app
}
