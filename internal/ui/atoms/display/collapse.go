// collapse.go 提供平滑高度折叠容器（CollapsibleBlock / Collapse）与双级临界阻尼弹簧行露出（RevealRows）。
package display

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

const (
	collapseDuration = 240 * time.Millisecond
	revealRowsTauMs  = 70.0
)

func collapseBottomFade(base ui.Color) ui.LinearGradient {
	return ui.LinearGradient{
		Angle: 0,
		Stops: []ui.GradientStop{
			{Color: base.Alpha(1.00), At: 0.00},
			{Color: base.Alpha(0.88), At: 0.24},
			{Color: base.Alpha(0.56), At: 0.56},
			{Color: base.Alpha(0.18), At: 0.84},
			{Color: base.Alpha(0.00), At: 1.00},
		},
	}
}

// CollapseTransition 返回柔和展开上浮过渡（不保留收起残影，避免下方兄弟行上移重叠）。
func CollapseTransition() ui.ElementTransition {
	return ui.ElementTransition{
		Duration: 220 * time.Millisecond,
		Ease:     theme.EasePlumeOut,
		Enter:    &ui.Motion{Y: -4, Opacity: 0},
	}
}

// CollapsibleBlock 使用参与布局流的平滑高度裁切与透明度缓动展开/收起分组与说明块。
func CollapsibleBlock(c *ui.Context, key string, open, reduced bool, body func()) {
	Collapse(c, key, open, reduced, body)
}

// Collapse 以同步的 240ms 高度裁切与联动透明度缓动展开/收起内容：
// 消除收起中段透明度提前清零导致的空白残影空洞，并在裁切底边叠加柔化渐隐防止文字横向硬腰斩；
// 收起途中阻断内部输入（对齐 inert），返回上一帧露出的高度供调用方补偿滚动锚点。
func Collapse(c *ui.Context, key string, open, reduced bool, fn func()) float32 {
	target := float32(0)
	if open {
		target = 1
	}
	clip := ui.Column(c.Key(key)).FillWidth().Shrink(0)
	grow := theme.AnimateToOrJump(clip, "collapse-grow", target, ui.Animation{
		Duration:  collapseDuration,
		Ease:      theme.EasePlumeOut,
		NonMotion: true,
	}, reduced)
	if !open && grow == 0 {
		return 0
	}
	shown := clip.Bounds().H
	fade := float32(1)
	if grow < 1 {
		if open {
			fade = min(float32(1), grow*1.35)
		} else {
			fade = min(float32(1), grow*1.15)
		}
	}
	if fade < 1 {
		clip.Opacity(fade)
	}
	var body ui.Element
	clip.Children(func() {
		body = ui.Column(c.Key(key + "-body")).FillWidth().Shrink(0)
		if !open {
			body.IgnoreInput(true)
		}
		if fn != nil {
			body.Children(fn)
		}
		if grow > 0.02 && grow < 0.995 {
			clipH := grow * body.Bounds().H
			if clipH > 8 {
				fadeBg := c.Theme().Background
				if fadeBg.A > 0 {
					fadeH := min(float32(22), clipH*0.42)
					grad := collapseBottomFade(fadeBg)
					ui.Box(c.Key(key + "-clip-fade")).Absolute().Bottom(0).Left(0).Right(0).Height(fadeH).
						IgnoreInput(true).ZIndex(20).Draw(func(painter *ui.Painter, r ui.Rect) {
						painter.FillGradient(r, grad, 0)
					})
				}
			}
		}
	})
	if grow < 1 {
		body.Absolute().Top(0).Left(0).Right(0)
		clip.ClipY().Height(grow * body.Bounds().H)
	}
	return shown
}

// Spring 是一个临界阻尼弹簧的位置和速度（每毫秒），由 AdvanceSpring 推进。行露出和对话贴底追赶共用。
type Spring struct {
	At    float64
	Speed float64
}

// AdvanceSpring 是临界阻尼弹簧朝 target 走 dtMs 毫秒的精确解（对齐旧 Plume spring.ts advance），步长再大也不冲过头、不发散。
func AdvanceSpring(s *Spring, target, omega, dtMs float64) {
	offset := s.At - target
	decay := math.Exp(-omega * dtMs)
	pull := s.Speed + omega*offset
	s.At = target + (offset+pull*dtMs)*decay
	s.Speed = (s.Speed - omega*pull*dtMs) * decay
}

type revealRowsState struct {
	initialized   bool
	seenRows      int
	pendingRows   int
	pendingFrames int
	lastTotalH    float64
	ramp          Spring
	shown         Spring
	lastAt        time.Time
	active        bool
}

// RevealRows 使用双级串联临界阻尼弹簧实现连续新增行的顺滑露出（位置、速度与加速度全程连续）。
func RevealRows(c *ui.Context, key string, rowCount int, live, reduced bool, fn func()) {
	clip := ui.Column(c.Key(key)).FillWidth().Shrink(0)
	st := ui.Local(clip, "reveal-rows", func() revealRowsState { return revealRowsState{} })

	var inner ui.Element
	clip.Children(func() {
		inner = ui.Column(c.Key(key + "-inner")).FillWidth().Shrink(0)
		if fn != nil {
			inner.Children(fn)
		}
	})

	now := c.Now()
	innerH := float64(inner.Bounds().H)

	if reduced {
		st.initialized = true
		st.seenRows = rowCount
		st.pendingRows = 0
		st.pendingFrames = 0
		st.lastTotalH = innerH
		st.ramp = Spring{}
		st.shown = Spring{}
		st.lastAt = now
		st.active = false
		return
	}
	if !st.initialized {
		st.initialized = true
		st.seenRows = rowCount
		st.lastTotalH = innerH
		st.lastAt = now
		return
	}

	if rowCount > st.seenRows {
		if live && st.lastTotalH > 0 {
			st.pendingRows += rowCount - st.seenRows
			st.pendingFrames = 0
			st.active = true
			if st.lastAt.IsZero() {
				st.lastAt = now
			}
			c.AnimationFrame()
		} else {
			st.lastTotalH = innerH
		}
		st.seenRows = rowCount
	} else if rowCount < st.seenRows {
		st.seenRows = rowCount
		st.pendingRows = 0
		st.pendingFrames = 0
		st.lastTotalH = innerH
		st.ramp = Spring{}
		st.shown = Spring{}
		st.active = false
		st.lastAt = now
		return
	}

	if !st.active {
		if innerH > 0 {
			st.lastTotalH = innerH
		}
		st.lastAt = now
		return
	}

	if st.pendingRows > 0 {
		if innerH > st.lastTotalH+0.5 {
			added := innerH - st.lastTotalH
			st.ramp.At += added
			st.shown.At += added
			st.lastTotalH = innerH
			st.pendingRows = 0
			st.pendingFrames = 0
		} else {
			// 新增行未引起总高度增长时最多等 2 帧即解除等待，避免永久空转 AnimationFrame。
			st.pendingFrames++
			if st.pendingFrames >= 2 {
				st.lastTotalH = innerH
				st.pendingRows = 0
				st.pendingFrames = 0
			}
		}
	}

	dtMs := float64(now.Sub(st.lastAt)) / float64(time.Millisecond)
	if dtMs > 50 {
		dtMs = 50
	}
	st.lastAt = now

	if st.pendingRows == 0 && dtMs > 0 {
		omega := 1.0 / revealRowsTauMs
		AdvanceSpring(&st.ramp, 0, omega, dtMs)
		AdvanceSpring(&st.shown, st.ramp.At, 2*omega, dtMs)
		if st.shown.At < 0.5 && st.ramp.At < 0.5 {
			st.ramp = Spring{}
			st.shown = Spring{}
			st.active = false
			st.lastTotalH = innerH
			return
		}
	}

	visibleH := max(0.0, st.lastTotalH-st.shown.At)
	inner.Absolute().Top(0).Left(0).Right(0)
	clip.ClipY().Height(float32(visibleH))
	c.AnimationFrame()
}
