// types.go 定义开始页的权威分区注册表、视图数据模型、宿主回调契约与双语文案。
package startpane

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// DefaultPreviewLimit 是每个动态分区未展开时的默认最大展示条数（超出后展示「查看全部」）。
const DefaultPreviewLimit = 4

// MaxExpandedItems 是单个分区展开时的安全渲染上限，避免超大仓库修改列表拖慢帧率。
const MaxExpandedItems = 80

// SectionID 唯一标识右侧面板「开始」页的一个动态分区，供显隐持久化、菜单目录与展开态共用。
type SectionID string

const (
	SectionPullRequests    SectionID = "pull_requests"
	SectionSubagents       SectionID = "subagents"
	SectionSideQuestions   SectionID = "side_questions"
	SectionBackgroundTasks SectionID = "background_tasks"
	SectionGoals           SectionID = "goals"
	SectionDocuments       SectionID = "documents"
	SectionArtifacts       SectionID = "artifacts"
	SectionLinks           SectionID = "links"
	SectionModifiedFiles   SectionID = "modified_files"
	SectionUploads         SectionID = "uploads"
	SectionSkillsUsed      SectionID = "skills_used"
)

// SectionSpec 描述权威分区注册表中的单条定义（顺序与 Customize Sections 下拉菜单严格一致）。
type SectionSpec struct {
	ID   SectionID
	Icon *ui.SVG
}

// SectionCatalog 定义全部 11 类动态分区的权威顺序表（单一事实源）。
var SectionCatalog = []SectionSpec{
	{ID: SectionPullRequests, Icon: icons.GitPullRequestArrow},
	{ID: SectionSubagents, Icon: icons.Bot},
	{ID: SectionSideQuestions, Icon: icons.MessagesSquare},
	{ID: SectionBackgroundTasks, Icon: icons.SquareTerminal},
	{ID: SectionGoals, Icon: icons.ListChecks},
	{ID: SectionDocuments, Icon: icons.FileText},
	{ID: SectionArtifacts, Icon: icons.Sparkles},
	{ID: SectionLinks, Icon: icons.Globe},
	{ID: SectionModifiedFiles, Icon: icons.FileDiff},
	{ID: SectionUploads, Icon: icons.CloudUpload},
	{ID: SectionSkillsUsed, Icon: icons.BookOpen},
}

// QuickEntry 描述开始页顶部快捷面板入口（平铺保留右侧淡色快捷键提示）。
type QuickEntry struct {
	Key          string
	Title        string
	Description  string
	Icon         *ui.SVG
	ShortcutHint string
	OnClick      func()
}

// Equal 按展示与身份字段比较两条快捷入口，跳过 OnClick 闭包避免 ui.For 退化为 reflect.DeepEqual 误判重建。
func (a QuickEntry) Equal(b QuickEntry) bool {
	return a.Key == b.Key &&
		a.Title == b.Title &&
		a.Description == b.Description &&
		a.Icon == b.Icon &&
		a.ShortcutHint == b.ShortcutHint
}

// PluginMenuItem 描述收纳在「插件 >」子菜单里的扩展面板或插件独立页入口。
type PluginMenuItem struct {
	Key          string
	Title        string
	Description  string
	Icon         *ui.SVG
	ShortcutHint string
	Group        string // "panel" 或 "page"
	OnClick      func()
}

// ItemTone 表示动态分区条目右侧微状态点/标签的语义色调。
type ItemTone uint8

const (
	ToneNeutral ItemTone = iota
	ToneAccent
	ToneOK
	ToneWarn
	ToneDanger
)

// SectionItem 描述动态分区中的单条可点击记录。
type SectionItem struct {
	Key        string
	Title      string
	Subtitle   string // 紧随主标题后的淡色路径/域/上下文短语（如 client / github.com）
	Trailing   string // 右侧元信息（如 :5192 / M / #42）
	Tooltip    string
	SearchText string // 额外供实时搜索匹配的完整路径/URL/关键词
	Icon       *ui.SVG
	IconColor  func(theme.Palette) s.Color // 可选响应式图标色回调，为 nil 时沿用默认中性图标色
	Tone       ItemTone
	Running    bool
	OnClick    func()
}

// SectionSnapshot 汇总单个动态分区在本帧的渲染数据。
type SectionSnapshot struct {
	ID           SectionID
	Items        []SectionItem
	TotalCount   int // 0 时取 len(Items)，允许超限截断时仍展示真实总数（如 730）
	Running      bool
	ViewAllLabel string // 可选：在展开态提供跳转到专属面板的二级入口文案
	OnViewAll    func()
}

// Count 返回分区的对外展示总数。
func (s SectionSnapshot) Count() int {
	if s.TotalCount > len(s.Items) {
		return s.TotalCount
	}
	return len(s.Items)
}

// ViewData 汇聚渲染右侧面板「开始」页及其浮层所需的全部只读快照。
// 当 DataForLocale 非空时，Quick/PluginItems/Sections 按窗口当前语言实时解析，避免切语言重建整页与搜索框。
type ViewData struct {
	KeyPrefix     string
	ScrollKey     string
	Scroll        *ui.ScrollState
	Quick         []QuickEntry
	PluginItems   []PluginMenuItem
	Sections      []SectionSnapshot
	Reduced       bool
	DataForLocale func(locale string) ViewData
}

// Host 定义开始页所需的显式行为回调（零跨业务域反向依赖）。
type Host struct {
	// Revision 为开始页与浮层共享的响应式修订号（通常传入 a.Signals.Signal(kit.DomainPanel)）。
	Revision            *ui.Signal[uint64]
	OnNotify            func()
	IsSectionHidden     func(id SectionID) bool
	ToggleSectionHidden func(id SectionID)
	ShowAllSections     func()
	HiddenCount         func() int
	OpenBrowserOmnibox  func(raw string)
	OpenPluginMarket    func()
}

// Labels 承载开始页全部中英文双语界面文案。
type Labels struct {
	SearchPlaceholder  string
	ClearSearch        string
	CustomizeSections  string
	ShowAllSections    string
	PluginsEntry       string
	PluginsEmpty       string
	PluginsGroupPanels string
	PluginsGroupPages  string
	OpenPluginMarket   string
	ViewAll            string
	ShowLess           string
	OpenInPanel        string
	AllHiddenHint      string
	RestoreAllSections string
	ToggleSectionAria  func(title string) string
	OpenURLInBrowser   func(raw string) string
	SearchInBrowser    func(raw string) string
	SectionTitles      map[SectionID]string
}

// LabelsFor 按当前语言返回规范的中英文双语文案表。
func LabelsFor(locale string) Labels {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(locale)), "zh") {
		return Labels{
			SearchPlaceholder:  "搜索或输入网址",
			ClearSearch:        "清除搜索",
			CustomizeSections:  "自定义分区",
			ShowAllSections:    "全部显示",
			PluginsEntry:       "插件",
			PluginsEmpty:       "暂无额外扩展入口",
			PluginsGroupPanels: "扩展面板",
			PluginsGroupPages:  "扩展工作区",
			OpenPluginMarket:   "打开插件市场",
			ViewAll:            "查看全部",
			ShowLess:           "收起",
			OpenInPanel:        "在面板中查看",
			AllHiddenHint:      "当前会话分区均已隐藏",
			RestoreAllSections: "恢复显示",
			ToggleSectionAria:  func(title string) string { return "切换显示分区 " + title },
			OpenURLInBrowser:   func(raw string) string { return fmt.Sprintf("在内置浏览器打开 %q", raw) },
			SearchInBrowser:    func(raw string) string { return fmt.Sprintf("在内置浏览器搜索 %q", raw) },
			SectionTitles: map[SectionID]string{
				SectionPullRequests:    "拉取请求",
				SectionSubagents:       "子代理",
				SectionSideQuestions:   "侧边聊天",
				SectionBackgroundTasks: "后台任务",
				SectionGoals:           "计划与定时",
				SectionDocuments:       "文档",
				SectionArtifacts:       "产物",
				SectionLinks:           "链接",
				SectionModifiedFiles:   "修改的文件",
				SectionUploads:         "上传内容",
				SectionSkillsUsed:      "使用过的技能",
			},
		}
	}
	return Labels{
		SearchPlaceholder:  "Search or enter a URL",
		ClearSearch:        "Clear search",
		CustomizeSections:  "Customize Sections",
		ShowAllSections:    "Show all",
		PluginsEntry:       "Plugins",
		PluginsEmpty:       "No extra plugin surfaces",
		PluginsGroupPanels: "Extension Panels",
		PluginsGroupPages:  "Extension Views",
		OpenPluginMarket:   "Open Plugin Marketplace",
		ViewAll:            "View all",
		ShowLess:           "Show less",
		OpenInPanel:        "Open panel",
		AllHiddenHint:      "All active sections are hidden",
		RestoreAllSections: "Restore all",
		ToggleSectionAria:  func(title string) string { return "Toggle section " + title },
		OpenURLInBrowser:   func(raw string) string { return fmt.Sprintf("Open %q in Browser", raw) },
		SearchInBrowser:    func(raw string) string { return fmt.Sprintf("Search %q in Browser", raw) },
		SectionTitles: map[SectionID]string{
			SectionPullRequests:    "Pull Requests",
			SectionSubagents:       "Subagents",
			SectionSideQuestions:   "Side Questions",
			SectionBackgroundTasks: "Background Tasks",
			SectionGoals:           "Goals",
			SectionDocuments:       "Documents",
			SectionArtifacts:       "Artifacts",
			SectionLinks:           "Links",
			SectionModifiedFiles:   "Modified Files",
			SectionUploads:         "Uploads",
			SectionSkillsUsed:      "Skills Used",
		},
	}
}

// SectionTitle 返回指定分区 ID 对应的本地化展示标题。
func (l Labels) SectionTitle(id SectionID) string {
	if title := strings.TrimSpace(l.SectionTitles[id]); title != "" {
		return title
	}
	return string(id)
}
