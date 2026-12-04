// Package extensions 定义 Plume Phase 6 活动栏多页面导航、「扩展 / 插件市场」中心页、
// MCP Elicitation 三出口表单卡、待审核项目钩子横幅与审查弹窗、500 条钩子运行记录弹窗
// 以及上下文记忆文件只读预览弹窗的共享 UI 状态机（隶属 internal/app/state 共享内核，
// 零反向依赖 panel/settings/desktop/sidebar/chat/shell）。
//
// doc.go 定义布局宽度常量、活动栏页面枚举与导航切换状态。
package extensions

// 扩展中心与对话区扩展弹窗的规范尺寸常量（px）。
const (
	// ServerEditorWidth 是添加/编辑 MCP 服务器模态弹窗宽度。
	ServerEditorWidth float32 = 520
	// SkillEditorWidth 是编辑 SKILL.md 模态弹窗宽度。
	SkillEditorWidth float32 = 560
	// PendingHooksDialogWidth 是项目待审核钩子逐条审查弹窗宽度。
	PendingHooksDialogWidth float32 = 580
	// HookRunsModalWidth 是最近 500 条钩子运行记录查看弹窗宽度。
	HookRunsModalWidth float32 = 680
	// MemoryModalWidth 是上下文记忆文件只读预览弹窗宽度。
	MemoryModalWidth float32 = 620
	// MaxHookRunRecords 是钩子运行记录查看弹窗保留的最大条目上限。
	MaxHookRunRecords = 500
)

// SidebarPage 标识左侧活动栏当前激活的顶层主页面。
type SidebarPage string

const (
	// PageChats 表示主对话工作台页面（默认页面）。
	PageChats SidebarPage = "chats"
	// PageExtensions 表示「扩展 / 插件市场」中心页（技能 / 连接器 / 插件预留）。
	PageExtensions SidebarPage = "extensions"
)

// NormalizeSidebarPage 将空值或未知页面规范化为默认对话页 PageChats。
func NormalizeSidebarPage(page SidebarPage) SidebarPage {
	switch page {
	case PageExtensions:
		return PageExtensions
	default:
		return PageChats
	}
}

// SidebarNavState 维护活动栏顶层多页面切换状态，供 rail 与 shell 共享。
type SidebarNavState struct {
	ActivePage SidebarPage
}

// Page 返回规范化后的当前活动栏页面。
func (s *SidebarNavState) Page() SidebarPage {
	if s == nil {
		return PageChats
	}
	return NormalizeSidebarPage(s.ActivePage)
}

// IsChats 报告当前是否处于「对话」主页面。
func (s *SidebarNavState) IsChats() bool {
	return s.Page() == PageChats
}

// IsExtensions 报告当前是否处于「扩展 / 插件市场」中心页。
func (s *SidebarNavState) IsExtensions() bool {
	return s.Page() == PageExtensions
}

// SwitchTo 切换活动栏主页面；未知值自动归一化为 PageChats。
func (s *SidebarNavState) SwitchTo(page SidebarPage) {
	if s == nil {
		return
	}
	s.ActivePage = NormalizeSidebarPage(page)
}

// OpenExtensions 切换到「扩展 / 插件市场」中心页，并在提供 hub 时同步切换目标子标签。
func (s *SidebarNavState) OpenExtensions(hub *HubState, tab HubTab) {
	if s != nil {
		s.ActivePage = PageExtensions
	}
	if hub != nil && tab != "" {
		hub.SetTab(tab)
	}
}
