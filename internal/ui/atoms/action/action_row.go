// action_row.go 提供主对话与群聊共用的消息操作行组件，统一高度、按钮尺寸、间距与悬停显隐动效。
package action

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

const (
	// ActionRowHeight 是主对话与群聊消息操作行的统一高度。
	ActionRowHeight float32 = 30
	// ActionRowButtonSize、ActionRowIconSize 是操作行常规图标按钮的统一尺寸。
	ActionRowButtonSize float32 = 30
	ActionRowIconSize   float32 = 15
	// ActionRowReplyGap、ActionRowUserGap 分别是回复操作行与用户操作行的按钮间距。
	ActionRowReplyGap float32 = 4
	ActionRowUserGap  float32 = 6
	// ActionRowReplyOffsetX 是回复操作行左缘对齐正文时的默认水平偏移。
	ActionRowReplyOffsetX float32 = -8
)

// ActionRowSpec 描述消息操作行的尺寸偏移、显隐触发器与按钮插槽。
type ActionRowSpec struct {
	Key             string
	Gap             float32
	OffsetX         float32
	AlwaysStatic    bool             // 为 true 时固定常显且不挂 LiveOpacity，保留主对话最新一条合成路径
	AlwaysShown     func() bool      // 响应式常显判断（如群聊最新一条会随新消息到来变为历史消息）
	Hovered         func() bool      // 外层消息命中区悬停状态（经 FocusTarget 真实指针移动门控）
	ExternalHovered func() bool      // 可选外部跨行悬停状态（须由调用方自行过滤滚动伪悬停，不经 FocusTarget 指针门控）
	FocusTarget     ui.Element       // 可选聚焦目标；内部 FocusWithin 时保持操作行可见
	Copied          *ui.Signal[bool] // 可选复制反馈信号；为 true 时保持显示（1800ms）
	Reduced         func() bool      // 有效减少动效读取器；为空时读取 theme.Reduced()
	Children        func()
}

// ActionRow 渲染主对话与群聊共用的消息操作行：
// 常显或满足悬停、内部聚焦、复制反馈时显示；旧消息按 120ms EaseOut 淡入淡出，减少动效时直接切换。
func ActionRow(spec ActionRowSpec) ui.Element {
	gap := spec.Gap
	if gap <= 0 {
		gap = ActionRowReplyGap
	}
	attrs := []s.Attr{s.Height(ActionRowHeight), s.Gap(gap), s.MaxWidth(s.Percent(100)), s.MinWidth(0)}
	if spec.OffsetX != 0 {
		attrs = append(attrs, s.Margin(0, 0, 0, spec.OffsetX))
	}
	attrs = append(attrs, s.Align(s.Center))
	if !spec.AlwaysStatic {
		redFn := spec.Reduced
		if redFn == nil {
			redFn = theme.Reduced()
		}
		hovered := gateHoverByPointerMove(spec.FocusTarget, spec.Hovered)
		alpha := theme.AnimateToOrJump(func() float32 {
			vis := (spec.AlwaysShown != nil && spec.AlwaysShown()) ||
				(spec.Copied != nil && spec.Copied.Get()) ||
				(hovered != nil && hovered()) ||
				(spec.ExternalHovered != nil && spec.ExternalHovered()) ||
				(spec.FocusTarget != (ui.Element{}) && spec.FocusTarget.FocusWithin())
			if vis {
				return 1
			}
			return 0
		}, theme.HoverFadeAnimation(), redFn)
		attrs = append(attrs, ui.LiveOpacity(alpha))
	}
	row := ui.Row().Key(spec.Key).Style(attrs...)
	if spec.Children != nil {
		row.Children(spec.Children)
	}
	return row
}

// gateHoverByPointerMove 过滤滚动或布局重排引发的伪悬停：MyGo 的 rehover() 只触发 OnHover 而不触发
// OnPointerMove，因此只在目标元素收到真实指针移动（排除纯修饰键变化）后才放行 hovered。
func gateHoverByPointerMove(target ui.Element, hovered func() bool) func() bool {
	if hovered == nil || target == (ui.Element{}) {
		return hovered
	}
	c := ui.Current()
	moved := ui.NewSignal(false)
	var lastMods ui.Modifiers
	var modsTracked bool
	if c != nil {
		lastMods = ui.Untrack(c.Modifiers)
		modsTracked = true
	}
	target.OnPointerMove(func(_, _ float32) {
		if c != nil {
			curMods := ui.Untrack(c.Modifiers)
			if modsTracked && curMods != lastMods {
				lastMods = curMods
				return
			}
			lastMods = curMods
			modsTracked = true
		}
		if !moved.Peek() {
			moved.Set(true)
		}
	})
	first := true
	ui.Watch(hovered, func(in, _ bool) {
		if first {
			first = false
			return
		}
		if !in && moved.Peek() {
			moved.Set(false)
		}
	})
	return func() bool {
		return hovered() && moved.Get()
	}
}
