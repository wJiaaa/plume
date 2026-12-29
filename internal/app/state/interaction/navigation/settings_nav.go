// settings_nav.go 定义设置弹窗左侧导航与命令面板共享的分组标识（SettingsSectionID）及导航分组元数据（SettingsNavGroups）。
package navigation

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
)

// SettingsSectionID 标识设置弹窗左侧导航的各个分组。
type SettingsSectionID string

// 设置弹窗各分组 ID 常量。
const (
	SecAppearance      SettingsSectionID = "appearance"      // 外观与主题
	SecReading         SettingsSectionID = "reading"         // 阅读排版与 Markdown 渲染风格
	SecMotion          SettingsSectionID = "motion"          // 交互动效与减少动态效果
	SecStreaming       SettingsSectionID = "streaming"       // 流式对话文字入场与等待效果
	SecGeneral         SettingsSectionID = "general"         // 常规与项目配置层
	SecPersonalization SettingsSectionID = "personalization" // 个性化（全局指令、语气、身份预设）
	SecModels          SettingsSectionID = "models"          // 模型与供应商
	SecDefaultModels   SettingsSectionID = "default-models"  // 默认模型（对话、生图、标题、记忆与侧边聊天）
	SecAgents          SettingsSectionID = "agents"          // 智能体与子智能体配置
	SecCommands        SettingsSectionID = "commands"        // 自定义斜杠命令
	SecPlugins         SettingsSectionID = "plugins"         // 内置与外部插件管理
	SecWebSearch       SettingsSectionID = "web-search"      // 网页搜索源与密钥
	SecMemory          SettingsSectionID = "memory"          // 长期记忆（用户与项目）
	SecScripts         SettingsSectionID = "scripts"         // 项目脚本
	SecWorktree        SettingsSectionID = "worktree"        // Git 工作树
	SecBrowser         SettingsSectionID = "browser"         // 内置浏览器
	SecUsage           SettingsSectionID = "usage"           // 使用统计
	SecStorage         SettingsSectionID = "storage"         // 本地存储与清理
	SecArchived        SettingsSectionID = "archived"        // 已归档会话
	SecAbout           SettingsSectionID = "about"           // 关于与更新
)

// SettingsNavItem 定义设置侧栏及命令面板共享的单个导航分组条目。
type SettingsNavItem struct {
	ID    SettingsSectionID
	Label func(locales.Messages) string
	Icon  *ui.SVG
}

// SettingsNavGroup 定义设置左侧导航的一个一级分组及其下属条目集合。
type SettingsNavGroup struct {
	ID    string
	Title func(locales.Messages) string
	Items []SettingsNavItem
}

// SettingsNavGroups 按展示顺序枚举设置弹窗与命令面板共享的全部一级导航分组元数据。
var SettingsNavGroups = []SettingsNavGroup{
	{
		ID:    "basic",
		Title: func(m locales.Messages) string { return m.SettingsNavGroupBasic() },
		Items: []SettingsNavItem{
			{ID: SecGeneral, Label: func(m locales.Messages) string { return m.SettingsNavGeneral() }, Icon: icons.Settings2},
			{ID: SecAppearance, Label: func(m locales.Messages) string { return m.SettingsNavAppearance() }, Icon: icons.Palette},
			{ID: SecReading, Label: func(m locales.Messages) string { return m.SettingsNavReading() }, Icon: icons.BookOpen},
			{ID: SecMotion, Label: func(m locales.Messages) string { return m.SettingsNavMotion() }, Icon: icons.Zap},
			{ID: SecStreaming, Label: func(m locales.Messages) string { return m.SettingsNavStreaming() }, Icon: icons.Activity},
			{ID: SecModels, Label: func(m locales.Messages) string { return m.SettingsNavModels() }, Icon: icons.Layers},
			{ID: SecDefaultModels, Label: func(m locales.Messages) string { return m.SettingsNavDefaultModels() }, Icon: icons.Sliders},
			{ID: SecPersonalization, Label: func(m locales.Messages) string { return m.SettingsNavPersonalization() }, Icon: icons.Sparkles},
			{ID: SecMemory, Label: func(m locales.Messages) string { return m.SettingsNavMemory() }, Icon: icons.Brain},
		},
	},
	{
		ID:    "agent",
		Title: func(m locales.Messages) string { return m.SettingsNavGroupAgent() },
		Items: []SettingsNavItem{
			{ID: SecAgents, Label: func(m locales.Messages) string { return m.SettingsNavAgents() }, Icon: icons.Bot},
			{ID: SecCommands, Label: func(m locales.Messages) string { return m.SettingsNavCommands() }, Icon: icons.SquareTerminal},
			{ID: SecWebSearch, Label: func(m locales.Messages) string { return m.SettingsNavWebSearch() }, Icon: icons.Globe},
			{ID: SecBrowser, Label: func(m locales.Messages) string { return m.SettingsNavBrowser() }, Icon: icons.Compass},
			{ID: SecPlugins, Label: func(m locales.Messages) string { return m.SettingsNavPlugins() }, Icon: icons.Box},
		},
	},
	{
		ID:    "vcs",
		Title: func(m locales.Messages) string { return m.SettingsNavGroupVCS() },
		Items: []SettingsNavItem{
			{ID: SecScripts, Label: func(m locales.Messages) string { return m.SettingsNavScripts() }, Icon: icons.PlayOutline},
			{ID: SecWorktree, Label: func(m locales.Messages) string { return m.SettingsNavWorktree() }, Icon: icons.GitFork},
		},
	},
	{
		ID:    "data",
		Title: func(m locales.Messages) string { return m.SettingsNavGroupData() },
		Items: []SettingsNavItem{
			{ID: SecUsage, Label: func(m locales.Messages) string { return m.SettingsNavUsage() }, Icon: icons.BarChart3},
			{ID: SecStorage, Label: func(m locales.Messages) string { return m.SettingsNavStorage() }, Icon: icons.HardDrive},
		},
	},
	{
		ID:    "about",
		Title: func(m locales.Messages) string { return m.SettingsNavGroupAbout() },
		Items: []SettingsNavItem{
			{ID: SecAbout, Label: func(m locales.Messages) string { return m.SettingsNavAbout() }, Icon: icons.Info},
			{ID: SecArchived, Label: func(m locales.Messages) string { return m.SettingsNavArchived() }, Icon: icons.Archive},
		},
	},
}
