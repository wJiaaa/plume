// types.go 定义像素狐狸控制器的几何布局、粒子与蝴蝶状态类型、构造选项及只读状态访问器。

package pixelfox

import (
	"image/color"
	"math"
)

// Layout 定义像素狐狸相对宿主输入框的锚点几何参数。
type Layout struct {
	CompX               float64
	CompY               float64
	CompW               float64
	CompH               float64
	SeatOffsetFromRight float64
	CellSize            float64
	// Scale 为当前渲染缩放比（<=0 时按 1 处理），用于按实际绘制格宽计算动作外伸与包围盒。
	Scale float64
	// SafeMinX 为可选水平安全左边界（>0 时巡逻与扑蝶动作不向其左侧越界，避免侵入居中问候语）。
	SafeMinX float64
	// LeftClearance 为座位中心到左侧障碍物（如问候语右缘）的可用逻辑空隙（<=0 表示无限制）。
	LeftClearance float64
}

// EffectiveCellSize 返回当前布局缩放下实际绘制的单格逻辑宽度（cellPhysPx/scale）。
func (l Layout) EffectiveCellSize() float64 {
	return EffectiveCellSize(l.CellSize, l.Scale)
}

// DefaultLayout 返回正式版默认格宽（1.5pt）下的首页布局参数。
func DefaultLayout() Layout {
	return Layout{
		CompX:               415,
		CompY:               300,
		CompW:               690,
		CompH:               86,
		SeatOffsetFromRight: DefaultSeatOffsetFromRight,
		CellSize:            DefaultCellSize,
	}
}

// RefLayout 返回与样片 home.js 完全一致的 2.25pt 基准布局参数，供样片逐格回归使用。
func RefLayout() Layout {
	return Layout{
		CompX:               415,
		CompY:               300,
		CompW:               690,
		CompH:               86,
		SeatOffsetFromRight: 84,
		CellSize:            RefCellSize,
	}
}

// SeatX 返回像素狐狸默认坐姿的水平中心坐标。
func (l Layout) SeatX() float64 {
	return l.CompX + l.CompW - l.SeatOffsetFromRight
}

// Particle 表示由动作弹出的像素小道具或着地扬尘粒子。
type Particle struct {
	Kind    string
	X       float64
	Y       float64
	VX      float64
	VY      float64
	Gravity float64
	Age     float64
	Life    float64
	Color   color.RGBA
}

// Butterfly 表示扑蝶动作期间在输入框上方飞舞的像素蝴蝶状态。
type Butterfly struct {
	Active bool
	X      float64
	Y      float64
	Frame  int
}

// Option 配置像素狐狸控制器。
type Option func(*Controller)

// WithSeed 指定确定性伪随机种子（与样片 LCG 一致，常用于回归测试）。
func WithSeed(seed int64) Option {
	return func(c *Controller) {
		if seed <= 0 {
			seed = 7
		}
		c.rngSeed = seed % 2147483647
		if c.rngSeed <= 0 {
			c.rngSeed = 7
		}
	}
}

// WithLayout 指定自定义输入框锚点布局。
func WithLayout(l Layout) Option {
	return func(c *Controller) {
		if l.CellSize <= 0 {
			l.CellSize = DefaultCellSize
		}
		c.layout = l
	}
}

// WithInitialIdleDelay 覆盖首次自发闲时动作的等待时长（秒），便于宿主在启动初期保持安静过渡，
// 后续节奏仍严格沿用样片规则。
func WithInitialIdleDelay(sec float64) Option {
	return func(c *Controller) {
		if sec > 0 {
			c.nextAct = sec
		}
	}
}

// HeadCenterY 返回当前格子尺度下狐狸头部中心相对脚底的逻辑高度（pt）。
func (c *Controller) HeadCenterY() float64 {
	return headCenterY * c.sizeScale()
}

// HitRadius 返回当前格子尺度下的鼠标命中半径（pt），保证点击热区不小于 44×44pt（半径 >= 22pt）。
func (c *Controller) HitRadius() float64 {
	return math.Max(22.0, 44.0*c.sizeScale())
}

// HitTest 判断画布逻辑坐标 (x, y) 是否命中当前狐狸热区。
func (c *Controller) HitTest(x, y float64) bool {
	if c == nil {
		return false
	}
	return math.Hypot(x-c.foxX, y-(c.GroundY()-c.HeadCenterY())) <= c.HitRadius()
}

// Clock 返回控制器内部累计推进的动画时钟（秒）。
func (c *Controller) Clock() float64 {
	return c.clock
}

// Pose 返回当前帧的姿态。
func (c *Controller) Pose() Pose {
	return c.pose
}

// Grid 返回当前帧拼装完成的 84×76 格子缓冲。
func (c *Controller) Grid() *Grid {
	c.syncGrid()
	return c.grid
}

// Pos 返回狐狸当前的逻辑坐标 (x, y) 与离地高度 h。
func (c *Controller) Pos() (x, y, h float64) {
	return c.foxX, c.foxY, c.foxH
}

// Action 返回当前正在播放的动作名称与已播时长；空闲坐姿时名称为空串。
func (c *Controller) Action() (name string, elapsed float64) {
	if c.act == nil {
		return "", 0
	}
	return c.act.name, c.act.t
}

// Gaze 返回当前眼球注视方向。
func (c *Controller) Gaze() (gx, gy int) {
	return c.gazeX, c.gazeY
}

// HeadGaze 返回当前头部跟随方向（相对眼球滞后 0.11 秒）。
func (c *Controller) HeadGaze() (hx, hy int) {
	return c.headX, c.headY
}

// Particles 返回当前活跃粒子切片副本。
func (c *Controller) Particles() []Particle {
	if len(c.parts) == 0 {
		return nil
	}
	out := make([]Particle, len(c.parts))
	copy(out, c.parts)
	return out
}

// Butterfly 返回当前扑蝶小动作中的蝴蝶状态。
func (c *Controller) Butterfly() Butterfly {
	if c.act == nil {
		return Butterfly{}
	}
	return c.act.fly
}

// CheerArch 返回赞美动作期间身后拱光的进度与淡出参数。
func (c *Controller) CheerArch() (active bool, progress, fade float64) {
	if c.act == nil || c.act.name != "praise" || c.act.t <= 0.42 {
		return false, 0, 0
	}
	u := easeInOutCubic((c.act.t - 0.42) / 0.55)
	f := smoothstep(2.7, 3.35, c.act.t)
	return true, u, f
}
