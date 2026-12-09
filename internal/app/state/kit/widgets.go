// widgets.go 收口应用层常用的 UI 按钮、输入框、开关、拖拽分隔条、空态与统计微控件入口。
package kit

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/theme"
)

const CopyFeedbackDuration = action.CopyFeedbackDuration

type (
	IconButtonTone   = action.IconTone
	IconButtonSpec   = action.IconSpec
	TooltipPlacement = theme.TooltipPlacement
	ActionButtonTone = action.ButtonTone
	ActionButtonSize = action.ButtonSize
	ActionButtonSpec = action.ButtonSpec
	CopyButtonSpec   = action.CopySpec
	EdgeResizerState = layout.EdgeResizerState
	EdgeResizerSpec  = layout.EdgeResizerSpec
	SearchInputSpec  = form.SearchBoxSpec
	PlaceholderSpec  = feedback.EmptySpec
)

const (
	IconToneGhost        = action.IconToneGhost
	IconToneMuted        = action.IconToneMuted
	IconToneActiveAccent = action.IconToneActiveAccent
	IconToneDangerHover  = action.IconToneDangerHover
	IconToneAccent       = action.IconToneAccent
	IconToneSubtle       = action.IconToneSubtle

	ActionToneOutline       = action.ToneOutline
	ActionToneCard          = action.ToneCard
	ActionToneSoft          = action.ToneSoft
	ActionToneSecondary     = action.ToneSecondary
	ActionTonePrimary       = action.TonePrimary
	ActionToneDanger        = action.ToneDanger
	ActionToneDangerOutline = action.ToneDangerOutline
	ActionToneGhost         = action.ToneGhost

	ActionSizeMD = action.SizeMD
	ActionSizeXS = action.SizeXS
	ActionSizeSM = action.SizeSM
	ActionSizeLG = action.SizeLG
	ActionSizeXL = action.SizeXL

	TooltipTop    = theme.TooltipTop
	TooltipBottom = theme.TooltipBottom
	TooltipRight  = theme.TooltipRight
	TooltipLeft   = theme.TooltipLeft
)

// IconButton 渲染标准图标按钮。
func IconButton(spec IconButtonSpec) ui.Element {
	return action.IconButton(spec)
}

// AnimatedIcon 渲染支持 Lucide Animated 风格悬停微动效的矢量图标。
func AnimatedIcon[H ui.BoolValue](key string, icon *ui.SVG, size float32, fg s.Color, hovered H) {
	action.AnimatedIcon(key, icon, size, fg, hovered)
}

// AnimatedIconGroup 渲染跟随外层 .Group() 悬停态的 Lucide Animated 矢量图标。
func AnimatedIconGroup(key string, icon *ui.SVG, size float32, fg s.Color) {
	action.AnimatedIconGroup(key, icon, size, fg)
}

// ActionButton 渲染标准文字/图标操作按钮。
func ActionButton(spec ActionButtonSpec) ui.Element {
	return action.Button(spec)
}

// CopyIconButton 渲染带复制成功短暂打勾反馈的图标按钮（自动填充默认本地化标签），返回元素与反馈态信号。
func CopyIconButton(spec CopyButtonSpec) (ui.Element, *ui.Signal[bool]) {
	if spec.Label == "" {
		spec.Label = locales.In(ui.Current().Locale()).CommonCopy()
	}
	return action.CopyButton(spec)
}

// CopyPillSpec 透传带文字标签的固定宽度复制按钮参数。
type CopyPillSpec = action.CopyPillSpec

// CopyPillButton 渲染固定宽度、零抖动的图标+文字复制按钮（自动填充默认本地化文案），返回元素与反馈态信号。
func CopyPillButton(spec CopyPillSpec) (ui.Element, *ui.Signal[bool]) {
	m := locales.In(ui.Current().Locale())
	if spec.CopyText == "" {
		spec.CopyText = m.CommonCopy()
	}
	if spec.CopiedText == "" {
		spec.CopiedText = m.CommonCopied()
	}
	if spec.Label == "" {
		spec.Label = spec.CopyText
	}
	return action.CopyPillButton(spec)
}

// BuildEdgeResizer 渲染带统一 CardInset 底边距的面板边缘拖拽调节器。
func BuildEdgeResizer(st *EdgeResizerState, spec EdgeResizerSpec) ui.Element {
	if spec.BottomInset == 0 {
		spec.BottomInset = CardInset
	}
	return layout.EdgeResizer(st, spec)
}

// SplitPaneToggleButton 渲染侧栏/右侧面板折叠切换按钮。
func SplitPaneToggleButton[V ui.BoolValue, L ui.StringValue](key string, label, tip L, open V, rightSide bool, onClick func()) ui.Element {
	return layout.SplitPaneToggle(key, label, tip, open, rightSide, onClick)
}

// PlumeSwitch 渲染带平滑滑动旋钮的布尔开关。
func PlumeSwitch(key, label string, checked *ui.Signal[bool], onChange func(bool)) ui.Element {
	return form.Switch(key, label, checked, onChange)
}

// DrawWhiteKnob 绘制开关或滑块上的白色高光圆钮。
func DrawWhiteKnob(painter *ui.Painter, rect ui.Rect, radius float32, darkMix float32) {
	form.DrawWhiteKnob(painter, rect, radius, darkMix)
}

// SearchInputBox 渲染带清除按钮的搜索输入框（自动填充默认响应式清除标签）。
func SearchInputBox(spec SearchInputSpec) ui.Element {
	if spec.ClearLabel == "" && spec.ClearLabelFunc == nil {
		c := ui.Current()
		spec.ClearLabelFunc = func() string { return locales.In(c.Locale()).CommonClearSearch() }
	}
	return form.SearchBox(spec)
}

// PanelPlaceholder 渲染空状态提示块。
func PanelPlaceholder(spec PlaceholderSpec) {
	feedback.EmptyState(spec)
}

// DiffStat 渲染绿 +N / 红 −M 改动行数统计。
func DiffStat(added, removed int, fontSize, gap float32, grouped, showZero bool) {
	display.DiffStat(added, removed, fontSize, gap, grouped, showZero)
}

// StatusDot 渲染实心或空心状态指示圆点。
func StatusDot(size float32, col s.Color, hollow bool) ui.Element {
	return feedback.StatusDot(size, col, hollow)
}

// MarkNumber 渲染实心强调色圆形白字序号标（供计划审批卡与计划面板评论序号复用）。
func MarkNumber(n int) ui.Element {
	return display.MarkNumber(n)
}

// UIDomain 标识主窗口中可独立订阅的细粒度渲染域，状态变更仅触发对应域的保留模式子树更新。
type UIDomain uint8

const (
	DomainAll UIDomain = iota
	DomainTheme
	DomainLayout
	DomainSidebar
	DomainChat
	DomainComposer
	DomainPanel
	DomainSettings
	DomainOverlays
	DomainPlugins
	domainCount
)

// UISignals 是主线程独占的分域版本号信号表（零锁、零值可用、按域惰性分配）。
// 各大物理区域仅订阅自身域信号，实现流式输出与局部交互时的零无关重绘。
type UISignals struct {
	sigs [domainCount]*ui.Signal[uint64]
	all  *ui.Signal[uint64]
}

// Signal 返回指定渲染域的单调递增版本号信号（首次读取时惰性创建）。
func (u *UISignals) Signal(d UIDomain) *ui.Signal[uint64] {
	if u == nil {
		return nil
	}
	if d == DomainAll || d >= domainCount {
		if u.all == nil {
			u.all = ui.NewSignal[uint64](0)
		}
		return u.all
	}
	if u.sigs[d] == nil {
		u.sigs[d] = ui.NewSignal[uint64](0)
	}
	return u.sigs[d]
}

// Watch 在当前响应式上下文中读取目标渲染域版本号以建立细粒度依赖，返回当前修订号。
func (u *UISignals) Watch(d UIDomain) uint64 {
	if sig := u.Signal(d); sig != nil {
		return sig.Get()
	}
	return 0
}

// Notify 递增目标渲染域修订号；空参数或含 DomainAll 时唤醒全部已订阅域。
func (u *UISignals) Notify(domains ...UIDomain) {
	if u == nil {
		return
	}
	all := len(domains) == 0
	for _, d := range domains {
		if d == DomainAll {
			all = true
			break
		}
	}
	if all {
		for i := UIDomain(1); i < domainCount; i++ {
			if sig := u.sigs[i]; sig != nil {
				sig.Set(sig.Peek() + 1)
			}
		}
	} else {
		for _, d := range domains {
			if d > DomainAll && d < domainCount {
				sig := u.Signal(d)
				sig.Set(sig.Peek() + 1)
			}
		}
	}
	if u.all != nil {
		u.all.Set(u.all.Peek() + 1)
	}
}

// WallNow 返回用于与持久化 Unix 时间戳做日历/相对时长比对的当前墙钟时间：
// 真机或显式设置了墙钟起点的测试直接返回 c.Now()；无头 ui.NewTester 默认 1970 虚拟单调时钟下回退 time.Now()。
func WallNow(c *ui.Context) time.Time {
	if c != nil {
		if now := c.Now(); now.Year() >= 2000 {
			return now
		}
	}
	return time.Now()
}

// StreamSignals 承载单条流式助手消息的高频热路径细粒度信号，
// 使模型逐 token 输出仅重绘当前 Markdown/Thinking 视图，不影响侧栏、面板与历史消息。
type StreamSignals struct {
	Text     *ui.Signal[string]
	Thinking *ui.Signal[string]
	Done     *ui.Signal[bool]
	Progress *ui.Signal[uint64]
}

// NewStreamSignals 按当前快照初始化单条消息的流式响应式信号组。
func NewStreamSignals(text, thinking string, done bool) *StreamSignals {
	return &StreamSignals{
		Text:     ui.NewSignal(text),
		Thinking: ui.NewSignal(thinking),
		Done:     ui.NewSignal(done),
		Progress: ui.NewSignal[uint64](0),
	}
}

// Sync 将文本、思考与完成态增量同步到信号，并按需递增局部进度修订号。
func (st *StreamSignals) Sync(text, thinking string, done bool, bumpProgress bool) {
	if st == nil {
		return
	}
	if st.Text != nil && st.Text.Peek() != text {
		st.Text.Set(text)
	}
	if st.Thinking != nil && st.Thinking.Peek() != thinking {
		st.Thinking.Set(thinking)
	}
	if st.Done != nil && st.Done.Peek() != done {
		st.Done.Set(done)
	}
	if bumpProgress && st.Progress != nil {
		st.Progress.Set(st.Progress.Peek() + 1)
	}
}

// SetSignalIfChanged 仅在新值与当前信号值不同时写入，避免无意义触发下游响应式更新。
func SetSignalIfChanged[T comparable](sig *ui.Signal[T], v T) {
	if sig.Peek() != v {
		sig.Set(v)
	}
}

// StartIntervalTicker 在当前响应式作用域内按固定间隔触发回调，卸载时自动取消定时器。
func StartIntervalTicker(c *ui.Context, interval time.Duration, keepGoing func() bool, onTick func(time.Time)) {
	var cancel, arm func()
	arm = func() {
		cancel = c.After(interval, func() {
			cancel = nil
			onTick(c.Now())
			if keepGoing == nil || keepGoing() {
				arm()
			}
		})
	}
	arm()
	ui.OnCleanup(func() {
		if cancel != nil {
			cancel()
		}
	})
}

// ShouldUpdateFollowAnim 判断跟底弹簧动画参数是否发生显著变化，避免同参重复覆盖重置虚拟列表动画。
func ShouldUpdateFollowAnim(followSet bool, prev, next ui.Animation) bool {
	if !followSet {
		return true
	}
	if prev.Spring == next.Spring && prev.Duration == next.Duration {
		return false
	}
	if prev.Spring.Duration > 0 && next.Spring.Duration > 0 {
		return prev.Spring.Duration-next.Spring.Duration >= 15*time.Millisecond || next.Spring.Duration-prev.Spring.Duration >= 15*time.Millisecond
	}
	if prev.Spring.Stiffness > 0 && next.Spring.Stiffness > 0 {
		r := next.Spring.Stiffness / prev.Spring.Stiffness
		return r > 1.06 || r < 0.94
	}
	return true
}

// AttachFollowListPhysics 为带自动跟底语义的虚拟列表统一挂载原生滚轮物理、Overlay 滚动条与拖拽脱离回调，
// 保证向上滚动与滑块按压第 0 帧立刻通知脱离跟底，并将拖拽态实时写入 userDragging 信号。
func AttachFollowListPhysics(
	key string, wrap, listEl ui.Element, st *ui.ScrollState,
	userDragging *ui.Signal[bool], topInset, bottomInset float32,
	onScrollAny, onReleaseFollow func(),
) {
	layout.AttachNativeListPhysics(key, wrap, listEl, st, layout.NativeScrollOptions{
		TopInset: topInset, BottomInset: bottomInset,
		OnScrollEvent: func(ev ui.ScrollEvent) {
			if onScrollAny != nil {
				onScrollAny()
			}
			if ev.DY < 0 && onReleaseFollow != nil {
				onReleaseFollow()
			}
		},
		OnUserDrag: onReleaseFollow,
		OnDragState: func(on bool) {
			if userDragging != nil {
				userDragging.Set(on)
			}
			if on && onReleaseFollow != nil {
				onReleaseFollow()
			}
		},
	})
}
