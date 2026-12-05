// extensions_hub_state.go 定义「扩展 / 插件市场」中心页的壳层状态、分类页签切换、
// 面包屑下钻与三类独立搜索状态（带 FocusBind 句柄，互不串扰）。
package extensions

import (
	"context"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/commands/skills"
)

// HubTab 标识「扩展 / 插件市场」中心页的三个一级分类子页签。
type HubTab string

const (
	// TabSkills 表示「技能」管理页（开放）。
	TabSkills HubTab = "skills"
	// TabConnectors 表示「连接器（MCP）」管理页（开放）。
	TabConnectors HubTab = "connectors"
	// TabPlugins 表示「插件市场」预留页（Phase 10 开放，展示已保留配置段）。
	TabPlugins HubTab = "plugins"
)

// NormalizeHubTab 归一化分类页签，缺省返回 TabSkills。
func NormalizeHubTab(tab HubTab) HubTab {
	switch tab {
	case TabConnectors:
		return TabConnectors
	case TabPlugins:
		return TabPlugins
	default:
		return TabSkills
	}
}

// BreadcrumbItem 描述扩展中心顶部面包屑中的单级路径节点。
type BreadcrumbItem struct {
	ID                string
	Label             string
	TargetTab         HubTab
	DrillCollectionID string
}

// HubState 汇总「扩展 / 插件市场」中心页的全部交互与浮层状态。
type HubState struct {
	ActiveTab         HubTab
	DrillCollectionID string
	SelectedServerID  string

	// 三类各自独立搜索状态与 FocusBind 句柄，切页时互不覆盖、互不串扰。
	SkillsQuery            string
	SkillsSearchHandle     ui.Handle
	SkillsFocusField       string
	ConnectorsQuery        string
	ConnectorsSearchHandle ui.Handle
	ConnectorsFocusField   string
	PluginsQuery           string
	PluginsSearchHandle    ui.Handle
	PluginsFocusField      string

	ExpandedCollections map[string]bool
	ExpandedServerTools map[string]bool
	OAuthInFlight       map[string]bool
	OAuthCancels        map[string]context.CancelFunc
	OAuthGen            map[string]uint64
	oauthGenSeq         uint64
	InlineEdits         map[string]*InlineConnectorDraft
	PluginVarEditors    map[string]*PluginVarsDraft

	DiffConflict       *SkillConflictDiffState
	TrashTarget        *skills.Skill
	SkillEditor        SkillEditorState
	ServerEditor       ServerEditorState
	DeleteServerTarget *mcp.ServerConfig

	ActionError  string
	ActionNotice string
	HubScroll    ui.ScrollState
	Market       HubMarketState
}

// EnsureInit 惰性初始化默认页签与内部映射表，避免空 map 写入。
func (s *HubState) EnsureInit() {
	if s == nil {
		return
	}
	s.ActiveTab = NormalizeHubTab(s.ActiveTab)
	s.Market.EnsureInit()
	if s.ExpandedCollections == nil {
		s.ExpandedCollections = map[string]bool{}
	}
	if s.ExpandedServerTools == nil {
		s.ExpandedServerTools = map[string]bool{}
	}
	if s.OAuthInFlight == nil {
		s.OAuthInFlight = map[string]bool{}
	}
	if s.OAuthCancels == nil {
		s.OAuthCancels = map[string]context.CancelFunc{}
	}
	if s.OAuthGen == nil {
		s.OAuthGen = map[string]uint64{}
	}
	if s.InlineEdits == nil {
		s.InlineEdits = map[string]*InlineConnectorDraft{}
	}
	if s.PluginVarEditors == nil {
		s.PluginVarEditors = map[string]*PluginVarsDraft{}
	}
}

// SetTab 切换扩展中心分类页签；离开技能页时退出合集下钻，退出详情页并保留三类各自独立搜索词与筛选态。
func (s *HubState) SetTab(tab HubTab) {
	if s == nil {
		return
	}
	s.EnsureInit()
	next := NormalizeHubTab(tab)
	s.Market.CloseMenu()
	s.Market.FocusedEntryID = ""
	if s.ActiveTab == next {
		return
	}
	s.BlurAllSearches()
	s.ActiveTab = next
	if next != TabSkills {
		s.DrillCollectionID = ""
	}
	s.HubScroll.Y = 0
}

// QueryPtr 返回指定分类页签对应的独立搜索字符串指针。
func (s *HubState) QueryPtr(tab HubTab) *string {
	switch NormalizeHubTab(tab) {
	case TabConnectors:
		return &s.ConnectorsQuery
	case TabPlugins:
		return &s.PluginsQuery
	default:
		return &s.SkillsQuery
	}
}

// QueryFor 返回指定分类页签当前的独立搜索词。
func (s *HubState) QueryFor(tab HubTab) string {
	if s == nil {
		return ""
	}
	return *s.QueryPtr(tab)
}

// SetQuery 更新指定分类页签的独立搜索词，不影响另外两类的搜索词。
func (s *HubState) SetQuery(tab HubTab, query string) {
	if s == nil {
		return
	}
	*s.QueryPtr(tab) = query
}

// SearchHandleFor 返回指定分类页签对应的搜索输入框 ui.Handle。
func (s *HubState) SearchHandleFor(tab HubTab) *ui.Handle {
	switch NormalizeHubTab(tab) {
	case TabConnectors:
		return &s.ConnectorsSearchHandle
	case TabPlugins:
		return &s.PluginsSearchHandle
	default:
		return &s.SkillsSearchHandle
	}
}

// FocusFieldPtr 返回指定分类页签对应的 FocusBind 字符串指针。
func (s *HubState) FocusFieldPtr(tab HubTab) *string {
	switch NormalizeHubTab(tab) {
	case TabConnectors:
		return &s.ConnectorsFocusField
	case TabPlugins:
		return &s.PluginsFocusField
	default:
		return &s.SkillsFocusField
	}
}

// SearchFocusTag 返回指定分类页签搜索框在 FocusBind 中使用的稳定焦点标识。
func SearchFocusTag(tab HubTab) string {
	switch NormalizeHubTab(tab) {
	case TabConnectors:
		return "hub-search-connectors"
	case TabPlugins:
		return "hub-search-plugins"
	default:
		return "hub-search-skills"
	}
}

// BlurAllSearches 将三类搜索框的 FocusBind 字段统一置空，用于页签切换与按 Esc 真失焦。
func (s *HubState) BlurAllSearches() {
	if s == nil {
		return
	}
	s.SkillsFocusField = ""
	s.ConnectorsFocusField = ""
	s.PluginsFocusField = ""
}

// Breadcrumbs 生成扩展中心顶部面包屑路径（插件市场 › 分类 [› 详情/合集名称]）。
func (s *HubState) Breadcrumbs(rootLabel, tabLabel, leafLabel string) []BreadcrumbItem {
	tab := TabSkills
	drill := ""
	focused := ""
	if s != nil {
		tab = NormalizeHubTab(s.ActiveTab)
		drill = strings.TrimSpace(s.DrillCollectionID)
		focused = strings.TrimSpace(s.Market.FocusedEntryID)
	}
	out := []BreadcrumbItem{
		{ID: "root", Label: rootLabel, TargetTab: TabPlugins},
		{ID: "tab-" + string(tab), Label: tabLabel, TargetTab: tab},
	}
	if focused != "" {
		lbl := strings.TrimSpace(leafLabel)
		if lbl == "" {
			lbl = focused
		}
		out = append(out, BreadcrumbItem{
			ID:        "detail-" + focused,
			Label:     lbl,
			TargetTab: tab,
		})
		return out
	}
	if tab == TabSkills && drill != "" {
		lbl := strings.TrimSpace(leafLabel)
		if lbl == "" {
			lbl = drill
		}
		out = append(out, BreadcrumbItem{
			ID:                "col-" + drill,
			Label:             lbl,
			TargetTab:         TabSkills,
			DrillCollectionID: drill,
		})
	}
	return out
}

// EnterCollection 下钻到指定技能合集详情视图。
func (s *HubState) EnterCollection(collectionID string) {
	if s == nil {
		return
	}
	s.EnsureInit()
	s.ActiveTab = TabSkills
	s.DrillCollectionID = strings.TrimSpace(collectionID)
	s.HubScroll.Y = 0
}

// ExitCollection 退出技能合集下钻视图，回到技能全览。
func (s *HubState) ExitCollection() {
	if s == nil {
		return
	}
	s.DrillCollectionID = ""
	s.HubScroll.Y = 0
}
