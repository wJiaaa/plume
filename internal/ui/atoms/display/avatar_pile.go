// avatar_pile.go 提供多子智能体头像叠堆（AvatarPile）与活体 AI Mascot 桥接组件（AgentAvatarAnimated/AgentMascot）。
package display

import (
	"fmt"
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/mascot"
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
}

// AvatarMoodValue 接受静态 AvatarMood、闭包、信号或 Memo，供 Retained 视图响应式追踪状态变化。
type AvatarMoodValue interface {
	AvatarMood | func() AvatarMood | *ui.Signal[AvatarMood] | *ui.Memo[AvatarMood]
}

// OrderAvatarPile 按聚焦项置顶（放到可见末尾，最贴近右侧标题）并截断到 maxCount；
// 溢出时预留 1 枚币给 +N（总币数不超过 max）。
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

// AvatarPile 渲染一组重叠圆形底盘的 AI Mascot 头像叠堆；支持 FocusID 置顶、超额 +N 币与悬停微扇开。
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
	faceSize := max(float32(12), float32(math.Round(float64(size)*0.82)))
	step := max(float32(8), float32(math.Round(float64(size)*0.68)))
	ring := max(float32(1.5), float32(math.Round(float64(size)*0.08)))
	r := theme.Reader()
	coinThemeAttr := theme.StyleOf(r, func(cur theme.Palette) s.Attr {
		surface := opts.Surface
		if !surface.IsSet() || surface.A == 0 {
			surface = cur.Card
		} else if surface.A < 255 {
			// 半透明边框会透出底下叠放的头像，合成到实底后再描边确保挖空视觉干净。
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
	spreadAttr := whenNotReduced(r, ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 180 * time.Millisecond, Ease: theme.EasePlumeOut}, Pose: true}))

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
			attrs = append(attrs, spreadAttr)
		}
		return attrs
	}

	host.Children(func() {
		for idx, it := range shown {
			coinKey := fmt.Sprintf("%s-coin-%d-%s", key, idx, it.ID)
			shape, color, _ := normalizeAvatar(it.Avatar, it.Mood)
			st := MascotStateForMood(it.Mood)
			ui.Box().Key(coinKey).Style(coinAttrs(idx)...).Children(func() {
				mascot.View(st, mascot.Options{
					Key:          coinKey + "-av",
					Size:         faceSize,
					ColorName:    string(color),
					Static:       isStaticMascotState(st),
					DisableHover: true,
					Seed:         avatarSeedFor(Avatar{Shape: shape, Color: color}) ^ uint32(idx*31),
				})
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
		if x == nil {
			return func() AvatarMood { return AvatarMoodIdle }, true
		}
		return x.Get, false
	case *ui.Memo[AvatarMood]:
		if x == nil {
			return func() AvatarMood { return AvatarMoodIdle }, true
		}
		return x.Get, false
	default:
		return func() AvatarMood { return AvatarMoodIdle }, true
	}
}

func resolveHostHoverReader[H ui.BoolValue](v H) (staticVal bool, dynamic func() bool) {
	switch x := any(v).(type) {
	case bool:
		return x, nil
	case func() bool:
		return false, x
	case *ui.Signal[bool]:
		if x != nil {
			return false, x.Get
		}
	case *ui.Memo[bool]:
		if x != nil {
			return false, x.Get
		}
	case *ui.Async[bool]:
		if x != nil {
			return false, x.Get
		}
	}
	return false, nil
}

// AgentAvatarAnimated 渲染全状态活体 AI Mascot 头像，无缝桥接 6 态连续运动学、420ms 状态融合与悬停视线追踪，
// 零外部 Scale/LivePose、零 clipMasker，实时遵守主题减弱动效与终态自动停钟。
func AgentAvatarAnimated[M AvatarMoodValue, H ui.BoolValue](key string, avatar Avatar, size float32, mood M, hostHovered H) ui.Element {
	return AgentMascot(key, avatar, size, mood, hostHovered, "")
}

// AgentMascot 是 AgentAvatarAnimated 的带无障碍语义标签版本，便于灵动岛胶囊、展开面板与右侧详情头直用。
func AgentMascot[M AvatarMoodValue, H ui.BoolValue](key string, avatar Avatar, size float32, mood M, hostHovered H, label string) ui.Element {
	if size <= 0 {
		size = 20
	}
	if key == "" {
		key = "agent-avatar-anim"
	}
	shape, color, _ := normalizeAvatar(avatar, AvatarMoodIdle)
	readMood, staticMood := avatarMoodReader(mood)
	staticHover, hostHoverFn := resolveHostHoverReader(hostHovered)
	opts := mascot.Options{
		Key:         key,
		Size:        size,
		ColorName:   string(color),
		Hovered:     staticHover,
		HostHovered: hostHoverFn,
		Label:       label,
		Seed:        avatarSeedFor(Avatar{Shape: shape, Color: color}),
	}
	if staticMood {
		return mascot.View(MascotStateForMood(readMood()), opts)
	}
	return mascot.View(func() mascot.State {
		return MascotStateForMood(readMood())
	}, opts)
}
