// Package assets 统一内嵌 Plume 运行期视觉资产（厂商 SVG、品牌 Logo、托盘图标与欢迎页半身像），零 UI 依赖。
package assets

import "embed"

//go:embed brands/*.svg
var brandFS embed.FS

//go:embed logo.png
var brandLogoPNG []byte

//go:embed tray-template.png
var trayTemplatePNG []byte

//go:embed tray.png
var trayColorPNG []byte

//go:embed welcome-mark.png
var welcomeMarkPNG []byte

// BrandLogoPNG 返回透明去底的 Plume M3 品牌 Logo PNG 原字节。
func BrandLogoPNG() []byte {
	return brandLogoPNG
}

// TrayTemplatePNG 返回 macOS 菜单栏模板托盘图标 PNG 原字节。
func TrayTemplatePNG() []byte {
	return trayTemplatePNG
}

// TrayPNG 返回 Windows/Linux 彩色系统托盘图标 PNG 原字节。
func TrayPNG() []byte {
	return trayColorPNG
}

// WelcomeMarkPNG 返回欢迎页输入框右上角羽灵半身像 PNG 原字节。
func WelcomeMarkPNG() []byte {
	return welcomeMarkPNG
}

// BrandSVG 按厂商键（openai/claude/deepseek 等）返回对应内嵌 SVG 原字节。
func BrandSVG(key string) ([]byte, bool) {
	data, err := brandFS.ReadFile("brands/" + key + ".svg")
	if err != nil {
		return nil, false
	}
	return data, true
}
