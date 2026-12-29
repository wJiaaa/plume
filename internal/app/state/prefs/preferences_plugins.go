// preferences_plugins.go 定义插件启停与授权持久化、插件表规范化以及双会话分屏比例与背景图偏好方法。
package prefs

import (
	"math"
	"slices"
	"strings"
)

const (
	// DefaultChatSplitRatio 是双会话分屏未配置时的默认左右宽度占比。
	DefaultChatSplitRatio float32 = 0.5
	// MinChatSplitRatio 是双会话分屏允许的最小左屏占比。
	MinChatSplitRatio float32 = 0.2
	// MaxChatSplitRatio 是双会话分屏允许的最大左屏占比。
	MaxChatSplitRatio float32 = 0.8
)

// IsSessionGroupsEnabled 返回侧栏是否启用纯逻辑会话分组能力（缺省 nil 表示开启）。
func (p Preferences) IsSessionGroupsEnabled() bool {
	return p.SessionGroupsEnabled == nil || *p.SessionGroupsEnabled
}

// SetSessionGroupsEnabled 显式设置侧栏纯逻辑会话分组开关状态。
func (p *Preferences) SetSessionGroupsEnabled(enabled bool) {
	if p == nil {
		return
	}
	p.SessionGroupsEnabled = BoolPtr(enabled)
}

// IsSplitViewEnabled 返回是否启用双会话分屏舞台能力（缺省 nil 表示开启）。
func (p Preferences) IsSplitViewEnabled() bool {
	return p.SplitViewEnabled == nil || *p.SplitViewEnabled
}

// SetSplitViewEnabled 显式设置双会话分屏舞台开关状态。
func (p *Preferences) SetSplitViewEnabled(enabled bool) {
	if p == nil {
		return
	}
	p.SplitViewEnabled = BoolPtr(enabled)
}

// IsNativeUIEnabled 返回是否启用原生界面块（```ui）与 :followup 下一步建议能力（缺省 nil 表示开启）。
func (p Preferences) IsNativeUIEnabled() bool {
	return p.NativeUIEnabled == nil || *p.NativeUIEnabled
}

// SetNativeUIEnabled 显式设置原生界面块与 :followup 开关状态。
func (p *Preferences) SetNativeUIEnabled(enabled bool) {
	if p == nil {
		return
	}
	p.NativeUIEnabled = BoolPtr(enabled)
}

// PluginPref 持久化单个插件的显式启停状态、高危权限显式授权与工具常驻直曝偏好。
type PluginPref struct {
	Enabled            *bool `json:"enabled,omitempty"`
	ExternalMCPGranted *bool `json:"externalMcpGranted,omitempty"`
	ToolsPinned        *bool `json:"toolsPinned,omitempty"`
}

// PluginEnabled 返回指定插件的持久化启停状态；未显式记录时回退到 defaultEnabled。
func (p Preferences) PluginEnabled(id string, defaultEnabled bool) bool {
	if len(p.Plugins) == 0 {
		return defaultEnabled
	}
	pref, ok := p.Plugins[strings.TrimSpace(id)]
	if !ok || pref.Enabled == nil {
		return defaultEnabled
	}
	return *pref.Enabled
}

// SetPluginEnabled 记录指定插件的显式启停状态。
func (p *Preferences) SetPluginEnabled(id string, enabled bool) {
	if p == nil {
		return
	}
	key := strings.TrimSpace(id)
	if key == "" {
		return
	}
	if p.Plugins == nil {
		p.Plugins = make(map[string]PluginPref)
	}
	cur := p.Plugins[key]
	cur.Enabled = BoolPtr(enabled)
	p.Plugins[key] = cur
}

// PluginExternalMCPGranted 返回指定插件是否已持久化外部托管 MCP 显式授权（默认 false）。
func (p Preferences) PluginExternalMCPGranted(id string) bool {
	if len(p.Plugins) == 0 {
		return false
	}
	pref, ok := p.Plugins[strings.TrimSpace(id)]
	return ok && pref.ExternalMCPGranted != nil && *pref.ExternalMCPGranted
}

// SetPluginExternalMCPGranted 持久化指定插件的外部托管 MCP 显式授权状态；撤销时清理该标记及空条目。
func (p *Preferences) SetPluginExternalMCPGranted(id string, granted bool) {
	if p == nil {
		return
	}
	key := strings.TrimSpace(id)
	if key == "" {
		return
	}
	if !granted {
		if len(p.Plugins) == 0 {
			return
		}
		cur, ok := p.Plugins[key]
		if !ok {
			return
		}
		cur.ExternalMCPGranted = nil
		if cur.Enabled == nil && cur.ToolsPinned == nil {
			delete(p.Plugins, key)
			if len(p.Plugins) == 0 {
				p.Plugins = nil
			}
			return
		}
		p.Plugins[key] = cur
		return
	}
	if p.Plugins == nil {
		p.Plugins = make(map[string]PluginPref)
	}
	cur := p.Plugins[key]
	cur.ExternalMCPGranted = BoolPtr(true)
	p.Plugins[key] = cur
}

// PluginToolsPinned 返回指定外部插件的工具是否已持久化为用户常驻直曝（默认 false）。
func (p Preferences) PluginToolsPinned(id string) bool {
	if len(p.Plugins) == 0 {
		return false
	}
	pref, ok := p.Plugins[strings.TrimSpace(id)]
	return ok && pref.ToolsPinned != nil && *pref.ToolsPinned
}

// SetPluginToolsPinned 持久化指定插件的工具常驻直曝偏好；取消常驻时清理该标记及空条目。
func (p *Preferences) SetPluginToolsPinned(id string, pinned bool) {
	if p == nil {
		return
	}
	key := strings.TrimSpace(id)
	if key == "" {
		return
	}
	if !pinned {
		if len(p.Plugins) == 0 {
			return
		}
		cur, ok := p.Plugins[key]
		if !ok {
			return
		}
		cur.ToolsPinned = nil
		if cur.Enabled == nil && cur.ExternalMCPGranted == nil {
			delete(p.Plugins, key)
			if len(p.Plugins) == 0 {
				p.Plugins = nil
			}
			return
		}
		p.Plugins[key] = cur
		return
	}
	if p.Plugins == nil {
		p.Plugins = make(map[string]PluginPref)
	}
	cur := p.Plugins[key]
	cur.ToolsPinned = BoolPtr(true)
	p.Plugins[key] = cur
}

// normalizePluginPrefs 归整 Plugins 中的空白插件键名并清理全部标记均为空的无效条目。
func normalizePluginPrefs(p *Preferences) {
	if p == nil || len(p.Plugins) == 0 {
		return
	}
	for id, entry := range p.Plugins {
		if strings.TrimSpace(id) == "" || (entry.Enabled == nil && entry.ExternalMCPGranted == nil && entry.ToolsPinned == nil) {
			delete(p.Plugins, id)
		}
	}
	var padded []string
	for id := range p.Plugins {
		if strings.TrimSpace(id) != id {
			padded = append(padded, id)
		}
	}
	slices.Sort(padded)
	for _, id := range padded {
		entry := p.Plugins[id]
		delete(p.Plugins, id)
		trimmedID := strings.TrimSpace(id)
		if _, exists := p.Plugins[trimmedID]; !exists {
			p.Plugins[trimmedID] = entry
		}
	}
	if len(p.Plugins) == 0 {
		p.Plugins = nil
	}
}

// ResolvedChatSplitRatio 返回归一化后的双会话分屏比例：未配置或非法值回退 0.5，其余钳制到 [0.2, 0.8]。
func (p Preferences) ResolvedChatSplitRatio() float32 {
	r := float64(p.ChatSplitRatio)
	if math.IsNaN(r) || math.IsInf(r, 0) || p.ChatSplitRatio <= 0 {
		return DefaultChatSplitRatio
	}
	return min(max(p.ChatSplitRatio, MinChatSplitRatio), MaxChatSplitRatio)
}

// ChatBackgroundPrefs 持久化全局背景图配置（文件存于 <dataDir>/backgrounds/）。
type ChatBackgroundPrefs struct {
	File      string  `json:"file,omitempty"`
	Fit       string  `json:"fit,omitempty"`      // "cover" | "tile"
	Strength  float64 `json:"strength,omitempty"` // [0.05, 0.65]，默认 0.24
	Effect    string  `json:"effect,omitempty"`   // none|dither|ascii|halftone|scanlines|grid|haze
	OnNewChat *bool   `json:"onNewChat,omitempty"`
	InChat    *bool   `json:"inChat,omitempty"`
}

// GrainEnabled 返回是否开启全局磨砂质感层。
func (p Preferences) GrainEnabled() bool {
	return strings.EqualFold(strings.TrimSpace(p.Grain), "grain")
}

// ChatBackgroundShowOnNewChat 返回背景图是否在新对话欢迎页显示（缺省开启）。
func (p Preferences) ChatBackgroundShowOnNewChat() bool {
	return p.ChatBackground == nil || p.ChatBackground.OnNewChat == nil || *p.ChatBackground.OnNewChat
}

// ChatBackgroundShowInChat 返回背景图是否在已有对话区显示（缺省开启）。
func (p Preferences) ChatBackgroundShowInChat() bool {
	return p.ChatBackground == nil || p.ChatBackground.InChat == nil || *p.ChatBackground.InChat
}

// WorktreeEnabledForProject 返回指定项目是否记忆了新对话默认开启工作树。
func (p Preferences) WorktreeEnabledForProject(projectID string) bool {
	if len(p.WorktreeByProject) == 0 || strings.TrimSpace(projectID) == "" {
		return false
	}
	return p.WorktreeByProject[strings.TrimSpace(projectID)]
}
