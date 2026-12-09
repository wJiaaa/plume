// dropdown_chevron.go 提供全站统一的下拉/折叠指示箭头（DropdownChevron），
// 展开时围绕几何中心 (0.5, 0.5) 平滑旋转 0°→180°、关闭时对称旋回 180°→0°（150ms EasePlumeOut），
// 严格遵循 ReduceMotion 瞬切，供 form.Select、所有下拉触发器与折叠栏（含 Todo 顶栏）复用。
package action

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// DropdownChevronDuration 是全站下拉/折叠指示箭头 0°↔180° 对称旋转的标准时长。
const DropdownChevronDuration = 150 * time.Millisecond

// DropdownChevron 渲染全站统一的 0°↔180° 对称旋转下拉箭头。
// open 支持 bool / func() bool / *ui.Signal[bool] / *ui.Memo[bool] / *ui.Async[bool]；
// size <= 0 时默认 12；fg 为零值时继承父级 TextColor；reduced 为 true 时单帧瞬切。
func DropdownChevron[V ui.BoolValue](key string, open V, size float32, fg s.Color, reduced bool) ui.Element {
	return DropdownChevronDynamic(key, open, size, fg, func() bool { return reduced })
}

// DropdownChevronDynamic 渲染支持动态读取减弱动效偏好的 0°↔180° 对称旋转下拉箭头。
func DropdownChevronDynamic[V ui.BoolValue](key string, open V, size float32, fg s.Color, reduced func() bool) ui.Element {
	if size <= 0 {
		size = 12
	}
	readOpen, staticVal, isStatic := readBoolValue(open)
	attrs := make([]s.Attr, 0, 6)
	attrs = append(attrs,
		s.Width(size),
		s.Height(size),
		s.NoShrink(true),
		s.Origin(0.5, 0.5),
	)
	if fg.IsSet() {
		attrs = append(attrs, s.TextColor(fg))
	}

	if isStatic {
		if staticVal {
			attrs = append(attrs, s.Pose(s.Transform{Rotate: 180, OriginX: s.Frac(0.5), OriginY: s.Frac(0.5)}))
		}
		el := ui.Icon(icons.ChevronDown).Style(attrs...)
		if key != "" {
			el.Key(key)
		}
		return el
	}

	readReduced := reduced
	if readReduced == nil {
		readReduced = func() bool { return false }
	}
	rot := theme.AnimateToOrJump(func() float32 {
		if readOpen() {
			return 180
		}
		return 0
	}, ui.Animation{Duration: DropdownChevronDuration, Ease: theme.EasePlumeOut}, readReduced)

	attrs = append(attrs, ui.LivePose(func() s.Transform {
		return s.Transform{
			Rotate:  rot.Get(),
			OriginX: s.Frac(0.5),
			OriginY: s.Frac(0.5),
		}
	}))
	el := ui.Icon(icons.ChevronDown).Style(attrs...)
	if key != "" {
		el.Key(key)
	}
	return el
}

func readBoolValue[V ui.BoolValue](v V) (fn func() bool, staticVal bool, isStatic bool) {
	switch x := any(v).(type) {
	case bool:
		return nil, x, true
	case func() bool:
		if x == nil {
			return nil, false, true
		}
		return x, false, false
	case *ui.Signal[bool]:
		if x == nil {
			return nil, false, true
		}
		return x.Get, false, false
	case *ui.Memo[bool]:
		if x == nil {
			return nil, false, true
		}
		return x.Get, false, false
	case *ui.Async[bool]:
		if x == nil {
			return nil, false, true
		}
		return x.Get, false, false
	default:
		return nil, false, true
	}
}
