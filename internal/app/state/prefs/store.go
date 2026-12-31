// store.go 定义零值安全、全指针接收者的响应式偏好存储 prefs.Store，及其泛型惰性信号槽与深拷贝判等辅助。
package prefs

import (
	"bytes"
	"maps"
	"math"
	"slices"

	"github.com/egoist/mygo/ui"

	envview "plume/internal/app/state/environment"
	"plume/internal/core/llm"
	"plume/internal/ui/engines/markdown/syntax"
)

// optVal 用纯值包装可空偏好指针，既保留 nil 与显式默认值的区别，又避免按指针地址判等引发虚假重绘。
type optVal[T any] struct {
	set bool
	val T
}

type retryRuleVal struct {
	retries       optVal[int]
	strategy      llm.RetryStrategy
	intervalMs    int
	maxIntervalMs int
}

type retryPolicyVal struct {
	network  retryRuleVal
	upstream retryRuleVal
}

type chatBackgroundVal struct {
	file      string
	fit       string
	effect    string
	strength  float64
	onNewChat optVal[bool]
	inChat    optVal[bool]
}

// cell、fnCell 与特化值槽封装零值惰性初始化的 *ui.Signal，确保零值 Store 可直接订阅与写入。
type cell[T comparable] struct{ s *ui.Signal[T] }

func (c *cell[T]) get() T {
	if c.s == nil {
		var z T
		c.s = ui.NewSignal(z)
	}
	return c.s.Get()
}
func (c *cell[T]) peek() T {
	if c.s == nil {
		var z T
		return z
	}
	return c.s.Peek()
}
func (c *cell[T]) set(v T) {
	if c.s == nil {
		var z T
		if v == z {
			return
		}
		c.s = ui.NewSignal(v)
		return
	}
	c.s.Set(v)
}

type fnCell[T any] struct{ s *ui.Signal[T] }

func (c *fnCell[T]) get(eq func(T, T) bool) T {
	if c.s == nil {
		var z T
		c.s = ui.NewSignalFunc(z, eq)
	}
	return c.s.Get()
}
func (c *fnCell[T]) peek() T {
	if c.s == nil {
		var z T
		return z
	}
	return c.s.Peek()
}
func (c *fnCell[T]) set(v T, eq func(T, T) bool) {
	if c.s == nil {
		var z T
		if eq(v, z) {
			return
		}
		c.s = ui.NewSignalFunc(v, eq)
		return
	}
	c.s.Set(v)
}

type optCell[T comparable] struct{ cell[optVal[T]] }

func (c *optCell[T]) ptr() *T     { return optPtr(c.get()) }
func (c *optCell[T]) peekPtr() *T { return optPtr(c.peek()) }
func (c *optCell[T]) setPtr(p *T) { c.set(optFromPtr(p)) }
func (c *optCell[T]) setVal(v T)  { c.set(optVal[T]{set: true, val: v}) }
func (c *optCell[T]) or(def T) T {
	if o := c.get(); o.set {
		return o.val
	}
	return def
}

type float32Cell struct{ fnCell[float32] }

func (c *float32Cell) get() float32  { return c.fnCell.get(float32Equal) }
func (c *float32Cell) set(v float32) { c.fnCell.set(v, float32Equal) }

type optFloat64Cell struct{ fnCell[optVal[float64]] }

func (c *optFloat64Cell) ptr() *float64     { return optPtr(c.get(optFloat64Equal)) }
func (c *optFloat64Cell) peekPtr() *float64 { return optPtr(c.peek()) }
func (c *optFloat64Cell) setPtr(p *float64) { c.set(optFromPtr(p), optFloat64Equal) }

type stringSliceCell struct{ fnCell[[]string] }

func (c *stringSliceCell) get() []string       { return slices.Clone(c.fnCell.get(stringsEqual)) }
func (c *stringSliceCell) peekClone() []string { return slices.Clone(c.peek()) }
func (c *stringSliceCell) set(v []string)      { c.fnCell.set(slices.Clone(v), stringsEqual) }

type optStringsCell struct{ fnCell[optVal[[]string]] }

func (c *optStringsCell) ptr() *[]string     { return optMapOut(c.get(optStringsEqual), cloneStrings) }
func (c *optStringsCell) peekPtr() *[]string { return optMapOut(c.peek(), cloneStrings) }
func (c *optStringsCell) setPtr(p *[]string) { c.set(optMapIn(p, cloneStrings), optStringsEqual) }

type envCell struct{ fnCell[optVal[envview.Prefs]] }

func (c *envCell) ptr() *envview.Prefs     { return optMapOut(c.get(envEqual), cloneEnvPrefs) }
func (c *envCell) peekPtr() *envview.Prefs { return optMapOut(c.peek(), cloneEnvPrefs) }
func (c *envCell) setPtr(p *envview.Prefs) { c.set(optMapIn(p, cloneEnvPrefs), envEqual) }
func (c *envCell) norm() envview.Prefs     { return c.get(envEqual).val.Normalized() }

type startCell struct{ fnCell[optVal[StartPanePrefs]] }

func (c *startCell) ptr() *StartPanePrefs {
	return optMapOut(c.get(startPaneEqual), cloneStartPane)
}
func (c *startCell) peekPtr() *StartPanePrefs {
	return optMapOut(c.peek(), cloneStartPane)
}
func (c *startCell) setPtr(p *StartPanePrefs) {
	c.set(optMapIn(p, cloneStartPane), startPaneEqual)
}

type panelCell struct {
	fnCell[map[string]SavedPanelState]
}

func (c *panelCell) get() map[string]SavedPanelState {
	return cloneMap(c.fnCell.get(panelEqual), clonePanel)
}
func (c *panelCell) peekClone() map[string]SavedPanelState {
	return cloneMap(c.peek(), clonePanel)
}
func (c *panelCell) set(v map[string]SavedPanelState) {
	c.fnCell.set(cloneMap(v, clonePanel), panelEqual)
}

type worktreeCell struct{ fnCell[map[string]bool] }

func (c *worktreeCell) get() map[string]bool       { return maps.Clone(c.fnCell.get(worktreeEqual)) }
func (c *worktreeCell) peekClone() map[string]bool { return maps.Clone(c.peek()) }
func (c *worktreeCell) set(v map[string]bool)      { c.fnCell.set(maps.Clone(v), worktreeEqual) }

// Store 以全量细粒度 MyGo 1.0 信号单源持有全部用户偏好（主线程独占，零互斥锁）。
// 全部方法严格采用指针接收者 (*Store)，确保 &state.App{} 零值即可直接订阅与写入而不 panic 或悬空。
type Store struct {
	// 外观、字体、配色与动效信号（36 字段，方法定义于 store_appearance.go）。
	theme             cell[string]
	lightAccentColor  cell[string]
	darkAccentColor   cell[string]
	lightBackground   cell[string]
	lightForeground   cell[string]
	darkBackground    cell[string]
	darkForeground    cell[string]
	lightUIFont       cell[string]
	darkUIFont        cell[string]
	codeFont          cell[string]
	lightContrast     optFloat64Cell
	darkContrast      optFloat64Cell
	usePointerCursor  optCell[bool]
	homePixelFox      optCell[bool]
	vibrancy          optCell[bool]
	fontSmoothing     optCell[bool]
	fontSize          cell[int]
	codeFontSize      cell[int]
	wideChat          cell[bool]
	todoPosition      cell[string]
	diffMarkers       cell[string]
	codeLightTheme    cell[string]
	codeDarkTheme     cell[string]
	codeLineHeight    float32Cell
	codeLetterSpacing float32Cell
	inlineCodeLightBg cell[string]
	inlineCodeLightFg cell[string]
	inlineCodeDarkBg  cell[string]
	inlineCodeDarkFg  cell[string]
	runningIndicator  cell[string]
	reduceMotion      cell[string]
	grain             cell[string]
	interactionMotion cell[optVal[MotionSnapshot]]
	markdownStyle     cell[optVal[MarkdownStyleSnapshot]]
	streamText        fnCell[optVal[syntax.StreamTextConfig]]
	chatBackground    fnCell[optVal[chatBackgroundVal]]

	// 通用、模型、侧栏、面板与插件信号（方法定义于 store_general.go）。
	model                    cell[string]
	imageModel               cell[string]
	titleModel               cell[string]
	thinkingEffort           cell[string]
	keepAwakePolicy          cell[string]
	permissionMode           cell[string]
	selectedProjectID        cell[string]
	chatWorkspaceRoot        cell[string]
	projectSortMode          cell[string]
	updateChannel            cell[string]
	preferredEditor          cell[string]
	showThinking             cell[bool]
	diffSplit                cell[bool]
	diffTreeView             cell[bool]
	collapseProjectOnArchive cell[bool]
	onboardingCompleted      cell[bool]
	foxIntroCompleted        cell[bool]
	autoTitle                optCell[bool]
	systemNotifications      optCell[bool]
	diffWrap                 optCell[bool]
	sessionGroupsEnabled     optCell[bool]
	marketAutoUpdate         optCell[bool]
	splitViewEnabled         optCell[bool]
	nativeUIEnabled          optCell[bool]
	updateCheckHours         optCell[int]
	personalization          optCell[PersonalizationPrefs]
	retryPolicy              cell[optVal[retryPolicyVal]]
	sidebarWidth             float32Cell
	panelWidth               float32Cell
	chatSplitRatio           float32Cell
	sidebarTopNav            optStringsCell
	sidebarShortcuts         optStringsCell
	starredModels            stringSliceCell
	collapsedSections        stringSliceCell
	collapsedThreads         stringSliceCell
	panelSessions            panelCell
	environmentCard          envCell
	startPane                startCell
	plugins                  fnCell[map[string]PluginPref]
	worktreeByProject        worktreeCell

	sessionCardsShowTimer       cell[bool]
	sessionCardsClearDoneOnView cell[bool]

	// 原生协作模块（开新会话 / 侧边聊天）偏好信号。
	spawnOffersEnabled        optCell[bool]
	spawnDismissedProposalIDs stringSliceCell
	sideChatDefaultModel      cell[string]
	sideChatConfirmCloseTab   optCell[bool]

	// 内置终端偏好信号。
	terminalShell        cell[string]
	terminalOptionAsAlt  cell[bool]
	terminalCursorStyle  cell[string]
	terminalCursorBlink  optCell[bool]
	terminalCopyOnSelect cell[bool]
}

// NewStore 用给定的持久化偏好 DTO 初始化并返回新的响应式 Store 值。
func NewStore(p Preferences) Store {
	var s Store
	s.Load(p)
	return s
}

// Load 将持久化偏好 DTO 差量写入全部内部信号；已有订阅连接不断开，未变化项不触发通知。
func (s *Store) Load(p Preferences) {
	if s != nil {
		s.loadAppearance(p)
		s.loadGeneral(p)
	}
}

// Snapshot 无追踪（Peek）导出全部偏好的深拷贝 DTO，供持久化落盘与跨线程只读配置发布。
func (s *Store) Snapshot() Preferences {
	if s == nil {
		return Preferences{}
	}
	var p Preferences
	s.snapshotAppearance(&p)
	s.snapshotGeneral(&p)
	return p
}

// Reset 将全部偏好信号恢复为出厂默认偏好（DefaultPreferences），并保持既有订阅连接不断开。
func (s *Store) Reset() {
	if s != nil {
		s.Load(DefaultPreferences())
	}
}

func optFromPtr[T any](p *T) optVal[T] { return optMapIn(p, func(v T) T { return v }) }
func optPtr[T any](o optVal[T]) *T     { return optMapOut(o, func(v T) T { return v }) }
func optMapIn[A, B any](p *A, fn func(A) B) optVal[B] {
	if p == nil {
		return optVal[B]{}
	}
	return optVal[B]{set: true, val: fn(*p)}
}
func optMapOut[A, B any](o optVal[A], fn func(A) B) *B {
	if !o.set {
		return nil
	}
	v := fn(o.val)
	return &v
}
func optOr[T any](o optVal[T], def func() T) T {
	if o.set {
		return o.val
	}
	return def()
}
func optEq[T any](a, b optVal[T], eq func(T, T) bool) bool {
	return a.set == b.set && (!a.set || eq(a.val, b.val))
}
func cloneMap[K comparable, V any](src map[K]V, fn func(V) V) map[K]V {
	if src == nil {
		return nil
	}
	out := make(map[K]V, len(src))
	for k, v := range src {
		out[k] = fn(v)
	}
	return out
}
func cloneStrings(src []string) []string { return slices.Clone(src) }
func float32Equal(a, b float32) bool {
	return a == b || (math.IsNaN(float64(a)) && math.IsNaN(float64(b)))
}
func float64Equal(a, b float64) bool             { return a == b || (math.IsNaN(a) && math.IsNaN(b)) }
func optFloat64Equal(a, b optVal[float64]) bool  { return optEq(a, b, float64Equal) }
func stringsEqual(a, b []string) bool            { return (a == nil) == (b == nil) && slices.Equal(a, b) }
func optStringsEqual(a, b optVal[[]string]) bool { return optEq(a, b, stringsEqual) }
func worktreeEqual(a, b map[string]bool) bool    { return (a == nil) == (b == nil) && maps.Equal(a, b) }
func cloneEnvPrefs(p envview.Prefs) envview.Prefs {
	return envview.Prefs{
		Open:      p.Open,
		Hidden:    slices.Clone(p.Hidden),
		Collapsed: slices.Clone(p.Collapsed),
	}
}
func envEqual(a, b optVal[envview.Prefs]) bool {
	return optEq(a, b, func(x, y envview.Prefs) bool {
		return x.Open == y.Open && stringsEqual(x.Hidden, y.Hidden) && stringsEqual(x.Collapsed, y.Collapsed)
	})
}
func cloneStartPane(p StartPanePrefs) StartPanePrefs {
	return StartPanePrefs{HiddenSections: slices.Clone(p.HiddenSections)}
}
func startPaneEqual(a, b optVal[StartPanePrefs]) bool {
	return optEq(a, b, func(x, y StartPanePrefs) bool {
		return stringsEqual(x.HiddenSections, y.HiddenSections)
	})
}
func clonePanel(in SavedPanelState) SavedPanelState {
	out := SavedPanelState{Open: in.Open, Width: in.Width, ActiveKey: in.ActiveKey}
	if in.Tabs != nil {
		out.Tabs = make([]SavedPanelTab, len(in.Tabs))
		for i, tab := range in.Tabs {
			tab.RestoreBlob = bytes.Clone(tab.RestoreBlob)
			out.Tabs[i] = tab
		}
	}
	return out
}
func panelTabEqual(a, b SavedPanelTab) bool {
	return a.Key == b.Key && a.Kind == b.Kind && a.Owner == b.Owner && a.Title == b.Title &&
		a.RestoreVersion == b.RestoreVersion && (a.RestoreBlob == nil) == (b.RestoreBlob == nil) &&
		bytes.Equal(a.RestoreBlob, b.RestoreBlob)
}
func panelEqual(a, b map[string]SavedPanelState) bool {
	return (a == nil) == (b == nil) && maps.EqualFunc(a, b, func(x, y SavedPanelState) bool {
		return x.Open == y.Open && float32Equal(x.Width, y.Width) && x.ActiveKey == y.ActiveKey &&
			(x.Tabs == nil) == (y.Tabs == nil) && slices.EqualFunc(x.Tabs, y.Tabs, panelTabEqual)
	})
}
func clonePluginPref(v PluginPref) PluginPref {
	return PluginPref{
		Enabled:            optPtr(optFromPtr(v.Enabled)),
		ExternalMCPGranted: optPtr(optFromPtr(v.ExternalMCPGranted)),
		ToolsPinned:        optPtr(optFromPtr(v.ToolsPinned)),
	}
}
func pluginsEqual(a, b map[string]PluginPref) bool {
	return (a == nil) == (b == nil) && maps.EqualFunc(a, b, func(x, y PluginPref) bool {
		return optFromPtr(x.Enabled) == optFromPtr(y.Enabled) &&
			optFromPtr(x.ExternalMCPGranted) == optFromPtr(y.ExternalMCPGranted) &&
			optFromPtr(x.ToolsPinned) == optFromPtr(y.ToolsPinned)
	})
}
func retryToVal(p llm.RetryPolicy) retryPolicyVal {
	net := p.Network
	up := p.Upstream
	return retryPolicyVal{
		network: retryRuleVal{
			retries:       optFromPtr(net.Retries),
			strategy:      net.Strategy,
			intervalMs:    net.IntervalMs,
			maxIntervalMs: net.MaxIntervalMs,
		},
		upstream: retryRuleVal{
			retries:       optFromPtr(up.Retries),
			strategy:      up.Strategy,
			intervalMs:    up.IntervalMs,
			maxIntervalMs: up.MaxIntervalMs,
		},
	}
}
func retryFromVal(v retryPolicyVal) llm.RetryPolicy {
	net := v.network
	up := v.upstream
	return llm.RetryPolicy{
		Network: llm.RetryRule{
			Retries:       optPtr(net.retries),
			Strategy:      net.strategy,
			IntervalMs:    net.intervalMs,
			MaxIntervalMs: net.maxIntervalMs,
		},
		Upstream: llm.RetryRule{
			Retries:       optPtr(up.retries),
			Strategy:      up.strategy,
			IntervalMs:    up.intervalMs,
			MaxIntervalMs: up.maxIntervalMs,
		},
	}
}
