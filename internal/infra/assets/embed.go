// Package assets 统一内嵌 Plume 运行期视觉资产（厂商 SVG、官方插件/技能 PNG 图标、品牌 Logo、托盘图标与欢迎页半身像），零 UI 依赖。
package assets

import (
	"embed"
	"strings"
)

//go:embed brands/*.svg
var brandFS embed.FS

//go:embed plugins/*.png
var pluginIconFS embed.FS

var pluginIconKeys = []string{
	"approval", "ask-user", "browser", "commands", "compaction",
	"delivery", "diagnostics", "documents", "environment", "git",
	"mcp", "plan", "prompt", "scripts", "side-chat",
	"skills", "spawn-session", "subagents", "terminal", "title",
	"todo", "tools", "web",
}

//go:embed logo.png
var brandLogoPNG []byte

//go:embed tray-template.png
var trayTemplatePNG []byte

//go:embed tray.png
var trayColorPNG []byte

//go:embed welcome-mark.png
var welcomeMarkPNG []byte

// BrandLogoPNG 返回透明去底的 Plume 蓝紫渐变双瓣羽毛品牌 Logo PNG 原字节。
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

// PluginIconKeys 返回全部 23 枚内嵌官方插件/技能高清 PNG 图标的有序键名副本。
func PluginIconKeys() []string {
	out := make([]string, len(pluginIconKeys))
	copy(out, pluginIconKeys)
	return out
}

// PluginIconPNG 按官方图标键（如 browser / approval / terminal / subagents）返回内嵌 192×192 PNG 原字节。
func PluginIconPNG(key string) ([]byte, bool) {
	k := strings.TrimSpace(key)
	if k == "" || strings.ContainsAny(k, "/\\.") {
		return nil, false
	}
	data, err := pluginIconFS.ReadFile("plugins/" + k + ".png")
	if err != nil {
		return nil, false
	}
	return data, true
}
