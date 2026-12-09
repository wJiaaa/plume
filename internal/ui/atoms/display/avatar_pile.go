// avatar_pile.go 提供多子智能体头像叠堆（AvatarPile）与单头像微动效（AgentAvatarAnimated），对齐 Electron AvatarPile/AgentAvatar。
package display

import (
	"fmt"
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// AvatarPileItem 描述叠堆中的单个子智能体头像条目。
type AvatarPileItem struct {
	ID     string
	Avatar Avatar
	Mood   AvatarMood
}

// AvatarPileOptions 配置头像叠堆的尺寸、最大展示数、焦点项、底面环色与悬停展开态。
type AvatarPileOptions struct {
	Key          string
	Items        []AvatarPileItem
	FocusID      string
	Size         float32
	Max          int
	Surface      s.Color
	Expanded     bool
	ExpandedFunc func() bool // 可选响应式展开判定，非空时优先于 Expanded
	Reduced      bool
}

// AvatarMoodValue 接受静态 AvatarMood、闭包、信号或 Memo，供 Retained 视图响应式追踪表情变化。
type AvatarMoodValue interface {
	AvatarMood | func() AvatarMood | *ui.Signal[AvatarMood] | *ui.Memo[AvatarMood]
}

// OrderAvatarPile 按聚焦项置顶（放到可见末尾，最贴近右侧标题）并截断到 maxCount；
// 溢出时预留 1 枚币给 +N（对齐 Electron AvatarPile：room = max - 1，总币数不超过 max）。
func OrderAvatarPile(items []AvatarPileItem, focusID string, maxCount int) (shown []AvatarPileItem, overflow int) {
	if len(items) == 0 {
		return nil, 0
	}
	if maxCount <= 0 {
		maxCount = 3
	}
	room := maxCount
	if len(items) > maxCount && maxCount > 1 {
		room = maxCount - 1
	}
	ordered := make([]AvatarPileItem, 0, len(items))
	if focusID != "" {
		focusIdx := -1
		for i, it := range items {
			if it.ID == focusID {
				focusIdx = i
				break
			}
		}
		if focusIdx >= 0 {
			rest := make([]AvatarPileItem, 0, len(items)-1)
			rest = append(rest, items[:focusIdx]...)
			rest = append(rest, items[focusIdx+1:]...)
			lead := room - 1
			if lead > len(rest) {
				lead = len(rest)
			}
			ordered = append(ordered, rest[:lead]...)
			ordered = append(ordered, items[focusIdx])
			ordered = append(ordered, rest[lead:]...)
		} else {
			ordered = append(ordered, items...)
		}
	} else {
		ordered = append(ordered, items...)
	}
	if len(ordered) <= maxCount {
		return ordered, 0
	}
	return ordered[:room], len(ordered) - room
}

func whenNotReduced(r ui.Reader[theme.Palette], attr s.Attr) s.Attr {
	return theme.StyleOf(r, func(cur theme.Palette) s.Attr {
		if cur.Reduced {
			return s.Attr{}
		}
		return attr
	})
}

// AvatarPile 渲染一组重叠圆形底盘的子智能体头像；支持 FocusID 置顶、超额 +N 币与悬停微扇开。
func AvatarPile(opts AvatarPileOptions) ui.Element {
	if len(opts.Items) == 0 {
		return ui.Element{}
	}
	size := opts.Size
	if size <= 0 {
		size = 22
	}
	maxCount := opts.Max
	if maxCount <= 0 {
		maxCount = 3
	}
	shown, overflow := OrderAvatarPile(opts.Items, opts.FocusID, maxCount)
	coinCount := len(shown)
	if overflow > 0 {
		coinCount++
	}
	if coinCount == 0 {
		return ui.Element{}
	}

	key := opts.Key
	if key == "" {
		key = "avatar-pile"
	}
	faceSize := max(float32(10), float32(math.Round(float64(size)*0.74)))
	step := max(float32(8), float32(math.Round(float64(size)*0.68)))
	ring := max(float32(1.5), float32(math.Round(float64(size)*0.08)))
	r := theme.Reader()
	coinThemeAttr := theme.StyleOf(r, func(cur theme.Palette) s.Attr {
		surface := opts.Surface
		if !surface.IsSet() || surface.A == 0 {
			surface = cur.Card
		} else if surface.A < 255 {
			// 半透明边框会透出底下叠放的头像，合成到实底后再描边确保挖空视觉干净（对齐 Electron motion.css）。
			surface = cur.Shell.Mix(surface.Alpha(1), float32(surface.A)/255.0)
		}
		coinBg := cur.Elevated
		if coinBg == surface {
			coinBg = cur.CardHover
		}
		return s.Of(s.Background(coinBg), s.BorderColor(surface))
	})

	// 始终按展开态预留固定宽度（size + (n-1)*(step + fan)），确保悬停扇开时右侧标题纹丝不动。
	const fanStep float32 = 2
	reservedW := size
	if coinCount > 1 {
		reservedW = size + float32(coinCount-1)*(step+fanStep)
	}
	host := ui.Box().Key(key).Group().Style(s.Width(reservedW), s.Height(size), s.NoShrink(true))
	var spreadAttr s.Attr
	if !opts.Reduced {
		spreadAttr = whenNotReduced(r, ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 180 * time.Millisecond, Ease: theme.EasePlumeOut}, Pose: true}))
	}

	coinAttrs := func(idx int) []s.Attr {
		attrs := make([]s.Attr, 0, 12)
		attrs = append(attrs,
			s.Position(s.Absolute), s.Left(float32(idx)*step), s.Top(0),
			s.Width(size), s.Height(size), s.Radius(size/2),
			s.Align(s.Center), s.Justify(s.Center),
			s.BorderWidth(ring), coinThemeAttr, s.ZIndex(idx+1),
		)
		if coinCount > 1 && idx > 0 {
			dx := float32(idx) * fanStep
			attrs = append(attrs, s.GroupHover(s.X(dx)))
			if opts.ExpandedFunc != nil {
				attrs = append(attrs, s.When(opts.ExpandedFunc, s.X(dx)))
			} else if opts.Expanded {
				attrs = append(attrs, s.X(dx))
			}
			if !opts.Reduced {
				attrs = append(attrs, spreadAttr)
			}
		}
		return attrs
	}

	host.Children(func() {
		for idx, it := range shown {
			coinKey := fmt.Sprintf("%s-coin-%d-%s", key, idx, it.ID)
			ui.Box().Key(coinKey).Style(coinAttrs(idx)...).Children(func() {
				agentAvatarAnimatedCore(coinKey+"-av", it.Avatar, faceSize, func() AvatarMood { return it.Mood }, true, false, false)
			})
		}
		if overflow > 0 {
			idx := len(shown)
			coinKey := fmt.Sprintf("%s-overflow", key)
			fontSize := max(float32(9), float32(math.Round(float64(size)*0.40)))
			ui.Box().Key(coinKey).Style(coinAttrs(idx)...).Children(func() {
				ui.Textf("+%d", overflow).Style(
					s.Font("monospace"), s.FontFeatures("tnum"),
					s.FontSize(fontSize), s.FontWeight(theme.WeightSemibold),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })), s.SingleLine(true),
				)
			})
		}
	})
	return host
}

const (
	avatarCheerDur = 420 * time.Millisecond
	avatarShakeDur = 360 * time.Millisecond
)

func avatarMoodReader[M AvatarMoodValue](v M) (func() AvatarMood, bool) {
	switch x := any(v).(type) {
	case AvatarMood:
		return func() AvatarMood { return x }, true
	case func() AvatarMood:
		if x == nil {
			return func() AvatarMood { return AvatarMoodIdle }, true
		}
		return x, false
	case *ui.Signal[AvatarMood]:
		return x.Get, false
	case *ui.Memo[AvatarMood]:
		return x.Get, false
	default:
		return func() AvatarMood { return AvatarMoodIdle }, true
	}
}

func boolWhenAttr(cond any, attrs ...s.Attr) s.Attr {
	switch x := cond.(type) {
	case bool:
		return s.When(x, attrs...)
	case func() bool:
		return s.When(x, attrs...)
	case *ui.Signal[bool]:
		return s.When(x, attrs...)
	case *ui.Memo[bool]:
		return s.When(x, attrs...)
	case *ui.Async[bool]:
		return s.When(x.Get, attrs...)
	default:
		return s.Attr{}
	}
}

type avatarWatchSample struct {
	mood    AvatarMood
	reduced bool
}

func avatarMoodOpacity(m AvatarMood) float32 {
	switch m {
	case AvatarMoodWaiting:
		return 0.50
	case AvatarMoodStopped:
		return 0.75
	default:
		return 1
	}
}

// AgentAvatarAnimated 渲染带微动效的子智能体形象（工作态漂浮、等待态 2.6s 慢呼吸、悬停微抬、完成弹跳与失败轻抖），
// 严格遵守响应式减弱动效偏好并避免任何零时长回退动画。
func AgentAvatarAnimated[M AvatarMoodValue, H ui.BoolValue](key string, avatar Avatar, size float32, mood M, hostHovered H) ui.Element {
	readMood, staticMood := avatarMoodReader(mood)
	return agentAvatarAnimatedCore(key, avatar, size, readMood, staticMood, hostHovered, true)
}

func agentAvatarAnimatedCore(key string, avatar Avatar, size float32, readMood func() AvatarMood, staticMood bool, hostHovered any, interactive bool) ui.Element {
	c := ui.Current()
	if size <= 0 {
		size = 20
	}
	if key == "" {
		key = "agent-avatar-anim"
	}
	var tier uint8
	switch {
	case size <= 18:
		tier = 2
	case size <= 26:
		tier = 1
	}

	r := theme.Reader()
	themeReduced := theme.ReducedOf(r)
	wrapAttrs := []s.Attr{s.Width(size), s.Height(size), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)}
	if interactive {
		lift := -max(float32(0.8), size*0.05)
		wrapAttrs = append(wrapAttrs, whenNotReduced(r, s.Of(
			s.Hover(s.Y(lift), s.Scale(1.07)),
			boolWhenAttr(hostHovered, s.Y(lift), s.Scale(1.07)),
			ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 150 * time.Millisecond, Ease: theme.EasePlumeOut}, Pose: true}),
		)))
	}

	wrap := ui.Box().Key(key).Style(wrapAttrs...)

	curMood := ui.Untrack(readMood)
	buildAvatarImage := func(extraAttrs ...s.Attr) {
		attrs := make([]s.Attr, 0, 4+len(extraAttrs))
		attrs = append(attrs, s.Width(size), s.Height(size), s.NoShrink(true))
		if staticMood {
			if op := avatarMoodOpacity(curMood); op < 1 {
				attrs = append(attrs, s.Opacity(op))
			}
			attrs = append(attrs, extraAttrs...)
			ui.Image(agentAvatarSVGTier(avatar, curMood, tier)).Fit(ui.Contain).Style(attrs...)
			return
		}
		attrs = append(attrs, s.Opacity(func() float32 { return avatarMoodOpacity(readMood()) }))
		attrs = append(attrs, extraAttrs...)
		ui.Image(func() ui.ImageSource { return agentAvatarSVGTier(avatar, readMood(), tier) }).Fit(ui.Contain).Style(attrs...)
	}

	if !theme.IsBound() && r.Peek().Reduced {
		wrap.Children(func() { buildAvatarImage() })
		return wrap
	}

	poseSig := ui.NewSignal(s.Transform{})
	var reactKind uint8 // 0=none, 1=cheer, 2=shake
	var reactStart time.Time

	needsLoop := func(m AvatarMood) bool {
		return !r.Peek().Reduced && (reactKind != 0 || m == AvatarMoodWorking || m == AvatarMoodWaiting)
	}

	loop := ui.OnFrame(func(f ui.Frame) bool {
		if r.Peek().Reduced {
			reactKind = 0
			poseSig.Set(s.Transform{})
			return false
		}
		var pose s.Transform
		switch reactKind {
		case 1:
			elapsed := f.Now.Sub(reactStart)
			if elapsed < avatarCheerDur {
				t := float64(elapsed) / float64(avatarCheerDur)
				wave := math.Sin(math.Pi * t)
				pose.Y = -float32(wave) * max(float32(1.5), size*0.12)
				pose.Scale = 1 + float32(wave)*0.08
				poseSig.Set(pose)
				return true
			}
			reactKind = 0
		case 2:
			elapsed := f.Now.Sub(reactStart)
			if elapsed < avatarShakeDur {
				t := float64(elapsed) / float64(avatarShakeDur)
				amp := (1 - t) * float64(max(float32(1.5), size*0.10))
				pose.X = float32(math.Sin(3*math.Pi*t) * amp)
				poseSig.Set(pose)
				return true
			}
			reactKind = 0
		}

		switch curMood {
		case AvatarMoodWorking:
			sec := float64(f.Now.UnixMilli()%3600) / 1000.0
			pose.Y = -float32(math.Sin(2*math.Pi*sec/1.8)) * max(float32(0.5), size*0.04)
			pose.X = float32(math.Sin(2*math.Pi*sec/3.6)) * max(float32(0.25), size*0.02)
			poseSig.Set(pose)
			return true
		case AvatarMoodWaiting:
			sec := float64(f.Now.UnixMilli()%2600) / 1000.0
			pose.Scale = float32(0.975 + 0.025*math.Cos(2*math.Pi*sec/2.6))
			poseSig.Set(pose)
			return true
		default:
			poseSig.Set(s.Transform{})
			return false
		}
	})
	if !needsLoop(curMood) {
		loop.Stop()
	}
	ui.OnCleanup(loop.Stop)

	if !staticMood {
		ui.Watch(func() avatarWatchSample {
			return avatarWatchSample{mood: readMood(), reduced: themeReduced()}
		}, func(next, prev avatarWatchSample) {
			curMood = next.mood
			if next.reduced {
				reactKind = 0
			} else if next.mood != prev.mood && (prev.mood == AvatarMoodWorking || prev.mood == AvatarMoodWaiting) {
				if next.mood == AvatarMoodDone {
					reactKind, reactStart = 1, c.Now()
				} else if next.mood == AvatarMoodFailed || next.mood == AvatarMoodStopped {
					reactKind, reactStart = 2, c.Now()
				}
			}
			if !next.reduced && needsLoop(curMood) {
				loop.Start()
			} else {
				loop.Stop()
				poseSig.Set(s.Transform{})
			}
		})
	}

	wrap.Children(func() { buildAvatarImage(ui.LivePose(poseSig)) })
	return wrap
}
