// Package extensions 实现 Plume Phase 6 活动栏多页面导航项、「扩展 / 插件市场」中心页
// （技能、连接器、v2 插件与全套弹窗）以及对话区 4 个扩展原生交互组件
// （MCP Elicitation 三出口表单卡、待审核项目钩子横幅与审查弹窗、500 条钩子运行记录弹窗、
// 上下文记忆文件只读预览弹窗）。全包通过独立 Host 结构体解耦 *state.App，严禁跨 L3 垂直域互引。
//
// doc.go 定义本地中文默认文案 Labels、复用图标集合 Icons 以及时间/路径/脱敏文本格式化辅助。
package extensions

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	extmarket "plume/internal/app/sidebar/extensions/market"
	stateext "plume/internal/app/state/extensions"
	"plume/internal/core/agent/runtime/hooks"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/oauth"
	coremarket "plume/internal/core/commands/market"
	"plume/internal/core/commands/skills"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// Icons 聚合扩展中心与对话区扩展组件引用的线形 SVG 图标（全部复用 internal/ui/tokens/icons）。
type Icons struct {
	Chat         *ui.SVG
	Extensions   *ui.SVG
	Skills       *ui.SVG
	Connectors   *ui.SVG
	Plugins      *ui.SVG
	Search       *ui.SVG
	Refresh      *ui.SVG
	Plus         *ui.SVG
	Close        *ui.SVG
	Chevron      *ui.SVG
	ChevronLeft  *ui.SVG
	Edit         *ui.SVG
	Trash        *ui.SVG
	Pin          *ui.SVG
	Globe        *ui.SVG
	Terminal     *ui.SVG
	Webhook      *ui.SVG
	History      *ui.SVG
	Brain        *ui.SVG
	BookOpen     *ui.SVG
	Alert        *ui.SVG
	Warning      *ui.SVG
	Check        *ui.SVG
	ShieldCheck  *ui.SVG
	ShieldAlert  *ui.SVG
	Lock         *ui.SVG
	Copy         *ui.SVG
	ExternalLink *ui.SVG
	CheckSquare  *ui.SVG
	Square       *ui.SVG
	Compare      *ui.SVG
	Code         *ui.SVG
	Layers       *ui.SVG
}

// Resolve 补齐未覆盖的默认图标，确保零空指针渲染。
func (ic Icons) Resolve() Icons {
	pick := func(v, def *ui.SVG) *ui.SVG {
		if v != nil {
			return v
		}
		return def
	}
	return Icons{
		Chat:         pick(ic.Chat, icons.MessagesSquare),
		Extensions:   pick(ic.Extensions, icons.Store),
		Skills:       pick(ic.Skills, icons.Sparkles),
		Connectors:   pick(ic.Connectors, icons.Plug),
		Plugins:      pick(ic.Plugins, icons.Layers),
		Search:       pick(ic.Search, icons.Search),
		Refresh:      pick(ic.Refresh, icons.RefreshCw),
		Plus:         pick(ic.Plus, icons.Plus),
		Close:        pick(ic.Close, icons.Close),
		Chevron:      pick(ic.Chevron, icons.Chevron),
		ChevronLeft:  pick(ic.ChevronLeft, icons.ChevronLeft),
		Edit:         pick(ic.Edit, icons.Pencil),
		Trash:        pick(ic.Trash, icons.Trash2),
		Pin:          pick(ic.Pin, icons.Pin),
		Globe:        pick(ic.Globe, icons.Globe),
		Terminal:     pick(ic.Terminal, icons.SquareTerminal),
		Webhook:      pick(ic.Webhook, icons.Webhook),
		History:      pick(ic.History, icons.History),
		Brain:        pick(ic.Brain, icons.Brain),
		BookOpen:     pick(ic.BookOpen, icons.BookOpen),
		Alert:        pick(ic.Alert, icons.CircleAlert),
		Warning:      pick(ic.Warning, icons.TriangleAlert),
		Check:        pick(ic.Check, icons.CheckCircle),
		ShieldCheck:  pick(ic.ShieldCheck, icons.ShieldCheck),
		ShieldAlert:  pick(ic.ShieldAlert, icons.ShieldAlert),
		Lock:         pick(ic.Lock, icons.Lock),
		Copy:         pick(ic.Copy, icons.Copy),
		ExternalLink: pick(ic.ExternalLink, icons.ExternalLink),
		CheckSquare:  pick(ic.CheckSquare, icons.CheckSquare),
		Square:       pick(ic.Square, icons.Square),
		Compare:      pick(ic.Compare, icons.GitCompare),
		Code:         pick(ic.Code, icons.Code2),
		Layers:       pick(ic.Layers, icons.Layers),
	}
}

// Labels 定义扩展中心与对话区 4 个扩展交互组件的中文默认文案，支持宿主按需覆写本地化。
type Labels struct {
	RailChat        string
	RailExtensions  string
	HubRoot         string
	TabSkills       string
	TabConnectors   string
	TabPlugins      string
	Refresh         string
	AddConnector    string
	SearchSkills    string
	SearchConnector string
	SearchPlugins   string
	ClearSearch     string
	Back            string
	Cancel          string
	Save            string
	Delete          string
	Close           string
	Edit            string
	Copy            string
	OpenExternal    string
	ReadOnly        string

	// 技能页
	SkillsEmpty         string
	SkillsNoMatch       string
	CollectionEnableAll string
	SkillManualOnly     string
	SkillTrashTitle     string
	SkillTrashDetail    string
	SkillTrashConfirm   string
	SkillEditTitle      string
	ConflictSection     string
	ConflictWinner      string
	ConflictShadowed    string
	ConflictDiffBtn     string
	ConflictHideDiff    string
	ConflictUseThat     string

	// 连接器页
	ConnectorsEmpty      string
	ConnectorsNoMatch    string
	ConnectorPinned      string
	ConnectorPerSession  string
	ConnectorTrustRO     string
	ConnectorReconnect   string
	ConnectorToolsToggle string
	ConnectorAlwaysAllow string
	ConnectorOAuthLogin  string
	ConnectorOAuthReauth string
	ConnectorOAuthBusy   string
	ConnectorOAuthLogout string
	ConnectorDeleteTitle string
	ConnectorDeleteDesc  string
	MagpieTitle          string

	// 插件页
	PluginsPhaseTitle  string
	PluginsPhaseDetail string
	PluginsSavedTitle  string
	PluginsSavedEmpty  string

	// 对话区交互组件
	ElicitSubmit      string
	ElicitDecline     string
	ElicitCancel      string
	PendingHooksBtn   string
	PendingHooksTitle string
	PendingApprove    string
	PendingReject     string
	PendingApproveSel string
	PendingRejectSel  string
	HookRunsTitle     string
	HookRunsEmpty     string
	MemoryReadOnly    string
	MemoryNeverPrompt string
}

// Resolve 补齐未覆写的中文默认文案。
func (l Labels) Resolve() Labels {
	d := func(v, def string) string {
		if strings.TrimSpace(v) != "" {
			return v
		}
		return def
	}
	return Labels{
		RailChat:             d(l.RailChat, "对话"),
		RailExtensions:       d(l.RailExtensions, "插件市场"),
		HubRoot:              d(l.HubRoot, "插件市场"),
		TabSkills:            d(l.TabSkills, "技能"),
		TabConnectors:        d(l.TabConnectors, "连接器"),
		TabPlugins:           d(l.TabPlugins, "插件"),
		Refresh:              d(l.Refresh, "刷新"),
		AddConnector:         d(l.AddConnector, "添加连接器"),
		SearchSkills:         d(l.SearchSkills, "搜索技能…"),
		SearchConnector:      d(l.SearchConnector, "搜索连接器…"),
		SearchPlugins:        d(l.SearchPlugins, "搜索插件…"),
		ClearSearch:          d(l.ClearSearch, "清空搜索"),
		Back:                 d(l.Back, "返回"),
		Cancel:               d(l.Cancel, "取消"),
		Save:                 d(l.Save, "保存"),
		Delete:               d(l.Delete, "删除"),
		Close:                d(l.Close, "关闭"),
		Edit:                 d(l.Edit, "编辑"),
		Copy:                 d(l.Copy, "复制"),
		OpenExternal:         d(l.OpenExternal, "在外部打开"),
		ReadOnly:             d(l.ReadOnly, "只读"),
		SkillsEmpty:          d(l.SkillsEmpty, "尚未发现自定义技能，可在工作区 .plume/skills 或个人技能目录中创建 SKILL.md。"),
		SkillsNoMatch:        d(l.SkillsNoMatch, "未找到匹配当前搜索条件的技能。"),
		CollectionEnableAll:  d(l.CollectionEnableAll, "整组开关"),
		SkillManualOnly:      d(l.SkillManualOnly, "仅手动触发"),
		SkillTrashTitle:      d(l.SkillTrashTitle, "将技能移至废纸篓？"),
		SkillTrashDetail:     d(l.SkillTrashDetail, "整个技能目录将被安全移至系统废纸篓，必要时可从废纸篓恢复。"),
		SkillTrashConfirm:    d(l.SkillTrashConfirm, "移至废纸篓"),
		SkillEditTitle:       d(l.SkillEditTitle, "编辑技能"),
		ConflictSection:      d(l.ConflictSection, "同名技能遮蔽对比"),
		ConflictWinner:       d(l.ConflictWinner, "当前优胜来源"),
		ConflictShadowed:     d(l.ConflictShadowed, "被遮蔽来源"),
		ConflictDiffBtn:      d(l.ConflictDiffBtn, "对比内容"),
		ConflictHideDiff:     d(l.ConflictHideDiff, "收起对比"),
		ConflictUseThat:      d(l.ConflictUseThat, "改用那个"),
		ConnectorsEmpty:      d(l.ConnectorsEmpty, "尚未配置 MCP 连接器，点击右上角「添加连接器」开始接入外部工具与资源。"),
		ConnectorsNoMatch:    d(l.ConnectorsNoMatch, "未找到匹配当前搜索条件的连接器。"),
		ConnectorPinned:      d(l.ConnectorPinned, "常驻"),
		ConnectorPerSession:  d(l.ConnectorPerSession, "每会话独立"),
		ConnectorTrustRO:     d(l.ConnectorTrustRO, "信任只读注解"),
		ConnectorReconnect:   d(l.ConnectorReconnect, "重连"),
		ConnectorToolsToggle: d(l.ConnectorToolsToggle, "工具与审批"),
		ConnectorAlwaysAllow: d(l.ConnectorAlwaysAllow, "始终允许"),
		ConnectorOAuthLogin:  d(l.ConnectorOAuthLogin, "OAuth 登录"),
		ConnectorOAuthReauth: d(l.ConnectorOAuthReauth, "重新授权"),
		ConnectorOAuthBusy:   d(l.ConnectorOAuthBusy, "正在授权…"),
		ConnectorOAuthLogout: d(l.ConnectorOAuthLogout, "退出登录"),
		ConnectorDeleteTitle: d(l.ConnectorDeleteTitle, "删除 MCP 连接器？"),
		ConnectorDeleteDesc:  d(l.ConnectorDeleteDesc, "将从配置中移除该连接器并断开其当前连接，操作不可撤销。"),
		MagpieTitle:          d(l.MagpieTitle, "Magpie 资源库接管"),
		PluginsPhaseTitle:    d(l.PluginsPhaseTitle, "v2 插件运行时（Node / Native 双轨）"),
		PluginsPhaseDetail:   d(l.PluginsPhaseDetail, "支持从市场安装、让 Agent 生成或从本地目录上传 v2 插件，并在 OS 沙箱隔离与权限指纹审阅后运行。"),
		PluginsSavedTitle:    d(l.PluginsSavedTitle, "配置文件已保留的 plugins 段条目"),
		PluginsSavedEmpty:    d(l.PluginsSavedEmpty, "当前 servers.json 中尚未保存任何 plugins 配置条目。"),
		ElicitSubmit:         d(l.ElicitSubmit, "提交"),
		ElicitDecline:        d(l.ElicitDecline, "拒绝提供"),
		ElicitCancel:         d(l.ElicitCancel, "取消"),
		PendingHooksBtn:      d(l.PendingHooksBtn, "逐条审查"),
		PendingHooksTitle:    d(l.PendingHooksTitle, "审查当前工作树待审核项目钩子"),
		PendingApprove:       d(l.PendingApprove, "批准信任"),
		PendingReject:        d(l.PendingReject, "拒绝"),
		PendingApproveSel:    d(l.PendingApproveSel, "批准所选"),
		PendingRejectSel:     d(l.PendingRejectSel, "拒绝所选"),
		HookRunsTitle:        d(l.HookRunsTitle, "钩子运行记录（最近 500 条）"),
		HookRunsEmpty:        d(l.HookRunsEmpty, "当前筛选条件下没有钩子运行记录。"),
		MemoryReadOnly:       d(l.MemoryReadOnly, "只读"),
		MemoryNeverPrompt:    d(l.MemoryNeverPrompt, "尚未进入提示词"),
	}
}

func scopeLabelSkill(scope skills.SkillScope, origin skills.SkillOrigin) string {
	switch scope {
	case skills.SkillScopeWorkspace:
		return "项目 · " + string(origin)
	case skills.SkillScopeUser:
		return "个人 · " + string(origin)
	case skills.SkillScopeMagpie:
		return "Magpie 只读"
	case skills.SkillScopePlugin:
		return "插件合集"
	default:
		return string(scope)
	}
}

func serverStateColor(p theme.Palette, state mcp.ServerState) s.Color {
	switch state {
	case mcp.StateConnected:
		return p.Ok
	case mcp.StateConnecting, mcp.StateReconnecting:
		return p.Accent
	case mcp.StateNeedsLogin:
		return p.Warning
	case mcp.StateFailed, mcp.StateMissing:
		return p.Danger
	default:
		return p.InkFaint
	}
}

func serverStateLabel(st mcp.ServerStatus) string {
	switch st.State {
	case mcp.StateConnected:
		return "已连接"
	case mcp.StateConnecting:
		return "连接中"
	case mcp.StateReconnecting:
		if st.Attempt != nil && st.Attempt.Of > 0 {
			return fmt.Sprintf("重连中 (%d/%d)", st.Attempt.At, st.Attempt.Of)
		}
		return "重连中"
	case mcp.StateNeedsLogin:
		return loginReasonText(st.LoginReason)
	case mcp.StateMissing:
		return "缺少变量"
	case mcp.StateFailed:
		return "连接失败"
	case mcp.StateDisabled:
		return "已停用"
	default:
		return string(st.State)
	}
}

var (
	loginReasonLabels = map[oauth.LoginReason]string{
		oauth.ReasonExpired: "授权已过期",
		oauth.ReasonScope:   "需补充权限",
		oauth.ReasonIssuer:  "需重新验证",
	}
	hookStatusLabels = map[hooks.RunStatus]string{
		hooks.RunStatusOK:        "正常",
		hooks.RunStatusBlocked:   "已阻断",
		hooks.RunStatusUntrusted: "未信任",
		hooks.RunStatusFailed:    "失败",
		hooks.RunStatusTimeout:   "超时",
		hooks.RunStatusAsync:     "后台",
	}
)

func loginReasonText(r oauth.LoginReason) string {
	if lbl, ok := loginReasonLabels[r]; ok {
		return lbl
	}
	return "需要 OAuth 登录"
}

func hookStatusLabel(st hooks.RunStatus) string {
	if lbl, ok := hookStatusLabels[st]; ok {
		return lbl
	}
	return string(st)
}

func shortPath(p string) string {
	clean := strings.TrimSpace(p)
	if clean == "" {
		return ""
	}
	base, parent := filepath.Base(clean), filepath.Base(filepath.Dir(clean))
	if parent == "." || parent == string(filepath.Separator) || parent == "" {
		return base
	}
	return parent + "/" + base
}

func formatTimestamp(ts time.Time) string {
	if ts.IsZero() {
		return ""
	}
	return ts.Local().Format("2006-01-02 15:04:05")
}

func formatDurationMs(ms int64) string {
	if ms < 1000 {
		return strconv.FormatInt(ms, 10) + "ms"
	}
	return fmt.Sprintf("%.2fs", float64(ms)/1000)
}

func pickOr[T any](fn func() T, fallback T) T {
	if fn != nil {
		return fn()
	}
	return fallback
}

func (h HubHost) projects() []stateext.ProjectOption { return pickOr(h.ProjectsFunc, h.Projects) }
func (h HubHost) skillResult() skills.SkillLoadResult {
	return pickOr(h.SkillResultFunc, h.SkillResult)
}
func (h HubHost) connectors() []stateext.ConnectorItem { return pickOr(h.ConnectorsFunc, h.Connectors) }
func (h HubHost) pluginSources() []coremarket.ResolvedPluginSource {
	return pickOr(h.PluginSourcesFunc, h.PluginSources)
}
func (h HubHost) pluginMeta() map[string]stateext.InstalledPluginMeta {
	return pickOr(h.PluginMetaFunc, h.PluginMeta)
}
func (h HubHost) stewardActiveID() string {
	return pickOr(h.StewardActiveFunc, h.StewardActivePluginID)
}
func (h HubHost) stewardDisplayName() string {
	return pickOr(h.StewardDisplayNameFunc, h.StewardDisplayName)
}

func liveLocaleLabel(explicit string, pick func(locales.Messages) string) func() string {
	if strings.TrimSpace(explicit) != "" {
		return func() string { return explicit }
	}
	c := ui.Current()
	return func() string { return pick(locales.In(c.Locale())) }
}

func isEnglishUI(c *ui.Context) bool {
	if c == nil {
		return false
	}
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(c.Locale())), "en")
}

// pickExtText 返回按窗口语言实时切换的中英双语文案读取器；若 explicit 非空则尊重宿主显式覆写。
func pickExtText(c *ui.Context, explicit, zh, en string) func() string {
	if strings.TrimSpace(explicit) != "" {
		return func() string { return explicit }
	}
	return func() string {
		if isEnglishUI(c) {
			return en
		}
		return zh
	}
}

// extTextNow 在点击/保存等一次性事件回调中读取事件发生时刻的窗口语言，不触发构建期订阅。
func extTextNow(c *ui.Context, zh, en string) string {
	if c != nil && strings.HasPrefix(strings.ToLower(strings.TrimSpace(ui.Untrack(c.Locale))), "en") {
		return en
	}
	return zh
}

// connectorSubPanelStyle 返回连接器卡片底部展开子面板（工具、就地编辑、插件变量）的统一容器样式。
func connectorSubPanelStyle(lc extmarket.LiveColors) []s.Attr {
	return []s.Attr{
		s.Width(s.Fill),
		s.Padding(theme.Space10, theme.Space12),
		s.Gap(theme.Space8),
		s.BorderWidth(1, 0, 0, 0),
		lc.InputPanel(),
	}
}

// connectorToolRowStyle 返回连接器工具与简略工具条目的统一行容器样式。
func connectorToolRowStyle(boxAttr s.Attr) []s.Attr {
	return []s.Attr{
		s.Width(s.Fill),
		s.Padding(theme.Space6, theme.Space8),
		s.BorderWidth(1),
		boxAttr,
		s.Align(s.Center),
		s.Gap(theme.Space8),
	}
}
