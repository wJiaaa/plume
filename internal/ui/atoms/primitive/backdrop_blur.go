// backdrop_blur.go 提供背景虚化与毛玻璃原子 BackdropBlur，统一分档模糊半径与无 GPU 软件降级策略。
// GPU 可用时调用 theme.DrawFrostedSurfaceOpacity 渲染实时毛玻璃，软件/无头模式平滑回退实底色，零 CPU ClipMask。
package primitive

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// BlurLevel 定义全站统一的毛玻璃背景虚化档位。
type BlurLevel uint8

const (
	BlurNone   BlurLevel = iota // 无虚化
	BlurSubtle                  // 轻度虚化（8px，内嵌工具条/提示条）
	BlurMedium                  // 中度虚化（16px，下拉菜单/浮层）
	BlurStrong                  // 强虚化（24px，全屏模态/灯箱工具条）
)

// BlurRadius 返回指定毛玻璃档位对应的像素模糊半径。
func BlurRadius(level BlurLevel) float32 {
	switch level {
	case BlurSubtle:
		return 8
	case BlurMedium:
		return 16
	case BlurStrong:
		return 24
	default:
		return 0
	}
}

// BackdropBlurSpec 描述毛玻璃背景虚化层的模糊档位、圆角、着色与不透明度读取器。
type BackdropBlurSpec struct {
	Key          string
	Level        BlurLevel
	Radius       RadiusToken
	CustomRadius float32
	Tint         func(theme.Palette) s.Color // GPU 实时毛玻璃叠加半透明着色（nil 使用默认 Float 半透色）
	Fallback     func(theme.Palette) s.Color // 无 GPU / 软件模式降级实底色（nil 回退 Float）
	Opacity      func() float32              // 可选整体不透明度 [0, 1]（Draw 内零追踪读取，nil 视为 1）
	ExtraStyle   []s.Attr
	Children     func()
}

// AttachBackdropBlur 将毛玻璃背景绘制挂接到已有元素 el 上，自动订阅主题切换重绘且严禁在 Draw 中追踪信号。
func AttachBackdropBlur(el ui.Element, spec BackdropBlurSpec) ui.Element {
	blur := BlurRadius(spec.Level)
	if blur <= 0 {
		return el
	}
	r := theme.Reader()
	theme.RepaintOnTheme(el)
	el.Draw(func(painter *ui.Painter, rect ui.Rect) {
		if rect.W <= 0 || rect.H <= 0 {
			return
		}
		cur := r.Peek()
		rad := spec.CustomRadius
		if rad <= 0 {
			rad = ResolveRadius(cur, spec.Radius)
		}
		tint := cur.Float.Alpha(theme.Lerp(0.82, 0.76, cur.DarkMix))
		if spec.Tint != nil {
			tint = spec.Tint(cur)
		}
		fallback := cur.Float
		if spec.Fallback != nil {
			fallback = spec.Fallback(cur)
		}
		opacity := float32(1)
		if spec.Opacity != nil {
			opacity = ui.Untrack(spec.Opacity)
		}
		theme.DrawFrostedSurfaceOpacity(painter, rect, blur, tint, fallback, rad, opacity)
	})
	return el
}

// BackdropBlur 创建独立毛玻璃虚化容器原子，支持内嵌子元素与降级实底渲染。
func BackdropBlur(spec BackdropBlurSpec) ui.Element {
	el := ui.Box().Key(spec.Key)
	if len(spec.ExtraStyle) > 0 {
		el.Style(spec.ExtraStyle...)
	}
	AttachBackdropBlur(el, spec)
	if spec.Children != nil {
		el.Children(spec.Children)
	}
	return el
}
