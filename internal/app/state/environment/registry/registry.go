// registry.go 实现注册制「环境卡片」引擎：SectionProvider 接口、ProviderContext 状态聚合与卡片/开关/浮层统一编排。
package registry

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/environment"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/agent/runtime/wakeups"
	"plume/internal/core/workspace/project/scripts"
	"plume/internal/infra/locales"
)

// SectionProvider 定义环境卡片单个分节的注册契约（ID、区域、排序、标题、条目构建与收起态 attention 探测）。
type SectionProvider interface {
	ID() environment.SectionID
	Place() environment.Place
	Order() int
	Title(ctx ProviderContext) string
	Build(ctx ProviderContext) environment.SectionSnapshot
	Attention(ctx ProviderContext) string
}

// RunningScriptInfo 描述环境卡片中某个正在运行的项目脚本及其已发现端口（用于 scripts 三态入口）。
type RunningScriptInfo struct {
	ScriptID string
	Name     string
	JobID    string
	Port     int
	URL      string
}

// PluginMenuEntry 描述「插件 >」子菜单中的单条扩展面板或独立插件页。
type PluginMenuEntry struct {
	Key     string
	Title   string
	Icon    *ui.SVG
	Group   string // "panel" | "page"
	OnClick func()
}

// SubagentItem 描述当前会话下单个子代理任务的摘要快照。
type SubagentItem struct {
	TaskID    string
	SessionID string
	Title     string
	Agent     string
	Elapsed   string
	Running   bool
	Failed    bool
}

// SideQuestionItem 描述当前会话派生的单条侧边提问会话摘要。
type SideQuestionItem struct {
	SessionID string
	Title     string
	Running   bool
}

// SkillItem 描述当前会话实际加载或调用过的单条技能摘要。
type SkillItem struct {
	Name        string
	FilePath    string
	DisplayPath string // 相对工作区或短路径，供 Tooltip 安全展示绝不裸露长临时路径
}

// RuntimeState 维护注册制新增分节的瞬态 UI 元素引用与防抖态（如脚本/插件下拉菜单锚点与停止/取消中标识）。
type RuntimeState struct {
	ScriptsMenuOpen bool
	ScriptsAnchor   ui.Element
	PluginsMenuOpen bool
	PluginsAnchor   ui.Element
	BusyJobID       string
	BusyWakeupID    string
	BusyScriptID    string

	rev *ui.Signal[uint64]
}

// RevSignal 返回内部瞬态修订号信号（惰性初始化），供 1.0 Retained 视图响应脚本菜单开关变化。
func (r *RuntimeState) RevSignal() *ui.Signal[uint64] {
	if r == nil {
		return nil
	}
	if r.rev == nil {
		r.rev = ui.NewSignal(uint64(0))
	}
	return r.rev
}

// Version 读取并订阅注册制新增分节的瞬态状态修订号。
func (r *RuntimeState) Version() uint64 {
	if r == nil {
		return 0
	}
	return r.RevSignal().Get()
}

// Touch 通知订阅了 RuntimeState 的 1.0 响应式视图更新。
func (r *RuntimeState) Touch() {
	if r != nil {
		sig := r.RevSignal()
		sig.Set(sig.Peek() + 1)
	}
}

// HasOpenMenu 报告注册制环境卡片是否有任意扩展子菜单（脚本或插件）处于打开态。
func (r *RuntimeState) HasOpenMenu() bool {
	return r != nil && (r.ScriptsMenuOpen || r.PluginsMenuOpen)
}

// CloseMenus 关闭新增分节打开的全部下拉菜单。
func (r *RuntimeState) CloseMenus() {
	if r == nil {
		return
	}
	changed := r.ScriptsMenuOpen || r.PluginsMenuOpen
	r.ScriptsMenuOpen = false
	r.PluginsMenuOpen = false
	if changed && r.rev != nil {
		r.Touch()
	}
}

// ProviderContext 汇聚当前会话环境卡片渲染与 attention 计算所需的全部只读快照与宿主回调。
type ProviderContext struct {
	Messages locales.Messages
	Labels   Labels
	Icons    Icons
	EnvState *environment.State
	Runtime  *RuntimeState
	Host     environment.Host
	Now      time.Time
	Opener   URLOpener

	// 快捷面板入口与「插件 >」子菜单（quickPanels 分节）
	QuickPanelsEnabled bool
	ReviewBadgeCount   int
	OnOpenReview       func()
	OnOpenFiles        func()
	OnOpenTerminal     func()
	PluginEntries      []PluginMenuEntry
	OnOpenPluginMarket func()

	// 实时会话上下文（子代理 / 侧边提问 / 已用技能）
	Subagents          []SubagentItem
	OnOpenSubagent     func(sessionID, taskID string)
	OnOpenAllSubagents func()
	SideQuestions      []SideQuestionItem
	OnOpenSideQuestion func(parentID, sideID string)
	Skills             []SkillItem
	OnOpenSkillFile    func(path string)

	// 项目脚本（scripts 分节）
	ProjectID         string
	Scripts           []scripts.ProjectScript
	PrimaryScript     *scripts.ProjectScript
	ImportableScripts []scripts.ProjectScript
	RunningScript     *RunningScriptInfo
	OnRunScript       func(script scripts.ProjectScript)
	OnStopScript      func(info RunningScriptInfo)
	OnEditScript      func(script scripts.ProjectScript)
	OnAddScript       func()
	OnImportScript    func(candidate scripts.ProjectScript)

	// 后台任务与监视（jobs 分节）
	Jobs      []bgjobs.JobSnapshot
	Endpoints map[string][]bgjobs.ServiceEndpoint
	JobsError string
	OnOpenJob func(sessionID, jobID string)
	OnStopJob func(sessionID, jobID string)

	// 定时/检查/轮询唤醒（wakeups 分节）
	Wakeups        []wakeups.Entry
	OnCancelWakeup func(sessionID, wakeupID string)

	// 压缩记录（compactions 页脚分节）
	CompactionCount int
	OnOpenTrace     func(sessionID string)
}

func (ctx ProviderContext) now() time.Time {
	if !ctx.Now.IsZero() {
		return ctx.Now
	}
	return ui.Current().Now()
}

func (ctx ProviderContext) prefs() environment.Prefs {
	if ctx.Host.PrefsFunc != nil {
		return ctx.Host.PrefsFunc()
	}
	return ctx.Host.Prefs
}

func (ctx ProviderContext) labels() Labels {
	return ctx.Labels.Resolve()
}

func (ctx ProviderContext) icons() Icons {
	return ctx.Icons.Resolve()
}

func (ctx ProviderContext) openURL(rawURL string) {
	u := strings.TrimSpace(rawURL)
	if u == "" || ctx.Opener == nil {
		return
	}
	_ = ctx.Opener.OpenURL(u, ctx.Host.SessionID) // 错误交由 Opener 实现自行通过 Toast/日志反馈。
}

// Registry 管理已注册的环境卡片分节提供器，负责排序、构建快照、汇总 attention 与委托渲染。
type Registry struct {
	providers []SectionProvider
}

// NewRegistry 创建空的环境卡片分节注册表。
func NewRegistry() *Registry {
	return &Registry{}
}

// NewDefaultRegistry 创建已注册全部内置分节（快捷入口 + 既有 5 节 + 实时上下文与运行节）的默认引擎。
func NewDefaultRegistry() *Registry {
	r := NewRegistry()
	r.Register(NewQuickPanelsProvider())
	RegisterLegacyProviders(r)
	r.Register(NewScriptsProvider())
	r.Register(NewSubagentsProvider())
	r.Register(NewSideQuestionsProvider())
	r.Register(NewJobsProvider())
	r.Register(NewWakeupsProvider())
	r.Register(NewSkillsProvider())
	r.Register(NewCompactionsProvider())
	return r
}

// Register 注册或替换同 ID 的分节提供器。
func (r *Registry) Register(provider SectionProvider) {
	if r == nil || provider == nil || provider.ID() == "" {
		return
	}
	for i, existing := range r.providers {
		if existing.ID() == provider.ID() {
			r.providers[i] = provider
			return
		}
	}
	r.providers = append(r.providers, provider)
}

// Unregister 移除指定 ID 的分节提供器。
func (r *Registry) Unregister(id environment.SectionID) {
	if r == nil || id == "" {
		return
	}
	for i, existing := range r.providers {
		if existing.ID() == id {
			r.providers = append(r.providers[:i], r.providers[i+1:]...)
			return
		}
	}
}

// Providers 返回按 Place 固定顺序与 Order 升序稳定排列的分节提供器切片副本。
func (r *Registry) Providers() []SectionProvider {
	if r == nil || len(r.providers) == 0 {
		return nil
	}
	out := append([]SectionProvider(nil), r.providers...)
	slices.SortStableFunc(out, func(a, b SectionProvider) int {
		if c := cmp.Compare(placeOrder(a.Place()), placeOrder(b.Place())); c != 0 {
			return c
		}
		return cmp.Compare(a.Order(), b.Order())
	})
	return out
}

// BuildSections 遍历全部已注册提供器构建本帧环境卡片分区快照，自动对齐 Attention 与元数据。
func (r *Registry) BuildSections(ctx ProviderContext) []environment.SectionSnapshot {
	ordered := r.Providers()
	if len(ordered) == 0 {
		return nil
	}
	out := make([]environment.SectionSnapshot, 0, len(ordered))
	for _, prov := range ordered {
		snap := prov.Build(ctx)
		if snap.ID == "" {
			snap.ID = prov.ID()
		}
		if snap.Place == "" {
			snap.Place = prov.Place()
		}
		if snap.Order == 0 {
			snap.Order = prov.Order()
		}
		if snap.Label == "" {
			snap.Label = prov.Title(ctx)
		}
		if snap.Attention == "" {
			snap.Attention = strings.TrimSpace(prov.Attention(ctx))
		}
		out = append(out, snap)
	}
	return out
}

// CollectAttention 无需构建完整卡片 UI，直接按排序顺序汇总未隐藏分节的 attention 提醒短语。
func (r *Registry) CollectAttention(ctx ProviderContext) []string {
	ordered := r.Providers()
	if len(ordered) == 0 {
		return nil
	}
	prefs := ctx.prefs()
	var out []string
	for _, prov := range ordered {
		if prefs.IsHidden(prov.ID()) {
			continue
		}
		if note := strings.TrimSpace(prov.Attention(ctx)); note != "" {
			out = append(out, note)
		}
	}
	return out
}

// BuildToggle 渲染顶栏环境卡片开关按钮，并在收起态以注册表全部未隐藏分节的 attention 点亮圆点。
func (r *Registry) BuildToggle(ctx ProviderContext) {
	if ctx.EnvState == nil {
		return
	}
	// 仅构建轻量快照用于 BuildToggle 汇总 attention（收起时不必渲染主体）。
	ordered := r.Providers()
	snaps := make([]environment.SectionSnapshot, 0, len(ordered))
	for _, prov := range ordered {
		snaps = append(snaps, environment.SectionSnapshot{
			ID:        prov.ID(),
			Place:     prov.Place(),
			Order:     prov.Order(),
			Label:     prov.Title(ctx),
			Attention: strings.TrimSpace(prov.Attention(ctx)),
		})
	}
	environment.BuildToggle(ctx.Messages, ctx.EnvState, ctx.Host, snaps)
}

// BuildCard 渲染完整注册制环境卡片主体（含右键显隐菜单与全隐藏管理入口）。
func (r *Registry) BuildCard(ctx ProviderContext, stageWidth float32) []environment.SectionSnapshot {
	if ctx.EnvState == nil {
		return nil
	}
	sections := r.BuildSections(ctx)
	host := ctx.Host
	if rt := ctx.Runtime; rt != nil {
		prevFn, prevBool := host.HasOpenSubMenuFunc, host.HasOpenSubMenu
		host.HasOpenSubMenuFunc = func() bool {
			_ = rt.Version()
			if rt.ScriptsMenuOpen || rt.PluginsMenuOpen {
				return true
			}
			if prevFn != nil {
				return prevFn()
			}
			return prevBool
		}
	}
	environment.BuildCard(ctx.Messages, ctx.EnvState, host, stageWidth, sections)
	return sections
}

// BuildOverlays 挂载环境卡片全部子浮层（既有子菜单/右键显隐菜单/默认分支确认 + scripts 下拉菜单）。
func (r *Registry) BuildOverlays(ctx ProviderContext, sections []environment.SectionSnapshot) {
	if ctx.EnvState == nil {
		return
	}
	if len(sections) == 0 {
		sections = r.BuildSections(ctx)
	}
	environment.BuildOverlays(ctx.Messages, ctx.EnvState, ctx.Host, sections)
	if rt := ctx.Runtime; rt != nil {
		ui.Show(func() bool {
			_ = rt.Version()
			return rt.ScriptsMenuOpen
		}, func() {
			buildScriptsMenuPopover(ctx)
		})
		ui.Show(func() bool {
			_ = rt.Version()
			return rt.PluginsMenuOpen
		}, func() {
			buildPluginsMenuPopover(ctx)
		})
	}
}

func placeOrder(place environment.Place) int {
	switch place {
	case environment.PlaceHead:
		return 0
	case environment.PlaceVCS:
		return 1
	case environment.PlaceBackground:
		return 2
	case environment.PlaceOutput:
		return 3
	case environment.PlaceFoot:
		return 4
	default:
		return 5
	}
}
