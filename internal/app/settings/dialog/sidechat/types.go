// types.go 定义侧边聊天原生设置页的标识常量与直连宿主 Prefs 的窄 Host 契约。
package sidechat

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit/modelpicker"
)

// PluginID 是侧边聊天原生协作模块的稳定标识。
const PluginID = "plume.side-chat"

// Host 汇集侧边聊天设置页直连宿主 Prefs 的最小读写与订阅回调，杜绝任何插件 KV 或双写镜像。
type Host struct {
	// KeyPrefix 为同屏多实例提供稳定组件键前缀，留空时默认 "sidechat-settings"。
	KeyPrefix string
	// Models 返回当前可用于侧边聊天的模型候选项（透传给 shared modelpicker）。
	Models func() []modelpicker.Option
	// DefaultModel 读取宿主 Prefs 中持久化的侧聊默认模型 ID（空串表示跟随主会话）。
	DefaultModel func() string
	// SetDefaultModel 将侧聊默认模型 ID 写入宿主 Prefs 并落盘（空串表示跟随主会话）。
	SetDefaultModel func(modelID string) error
	// ConfirmCloseTab 读取宿主 Prefs 中的「关闭非空侧聊标签前确认」开关（缺省视为 true）。
	ConfirmCloseTab func() bool
	// SetConfirmCloseTab 将「关闭非空侧聊标签前确认」开关写入宿主 Prefs 并落盘。
	SetConfirmCloseTab func(confirm bool) error
	// ModuleEnabled 报告侧边聊天功能当前是否处于启用态（为 nil 时视为启用）。
	ModuleEnabled func() bool
	// FollowMainHint 可选：为「跟随主会话」菜单项右侧提供当前继承的主会话模型名提示。
	FollowMainHint func() string
	// WatchPrefs 可选：订阅宿主 Prefs 外部变更并在触发时回刷设置页信号，返回取消函数。
	WatchPrefs func(c *ui.Context, fn func()) func()
}

func (h Host) readDefaultModel() string {
	if h.DefaultModel == nil {
		return ""
	}
	return h.DefaultModel()
}

func (h Host) readConfirmClose() bool {
	if h.ConfirmCloseTab == nil {
		return true
	}
	return h.ConfirmCloseTab()
}

func (h Host) isEnabled() bool {
	if h.ModuleEnabled == nil {
		return true
	}
	return h.ModuleEnabled()
}
