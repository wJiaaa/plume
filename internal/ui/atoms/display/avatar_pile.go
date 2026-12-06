// avatar_pile.go 提供多子智能体头像叠堆（AvatarPile）与单头像微动效（AgentAvatarAnimated），对齐 Electron AvatarPile/AgentAvatar。
package display

import (
	"fmt"
	"math"
	"time"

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
	Key      string
	Items    []AvatarPileItem
	FocusID  string
	Size     float32
	Max      int
	Surface  ui.Color
	Expanded bool
	Reduced  bool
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

// AvatarPile 渲染一组重叠圆形底盘的子智能体头像；支持 FocusID 置顶、超额 +N 币与悬停微扇开。
func AvatarPile(c *ui.Context, p theme.Palette, opts AvatarPileOptions) ui.Element {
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
	surface := opts.Surface
	if surface.A == 0 {
		surface = p.Card
	} else if surface.A < 255 {
		// 半透明边框会透出底下叠放的头像，合成到实底后再描边确保挖空视觉干净（对齐 Electron motion.css）。
		surface = p.Shell.Mix(surface.Alpha(1), float32(surface.A)/255.0)
	}
	coinBg := p.Elevated
	if coinBg == surface {
		coinBg = p.CardHover
	}
	reduced := opts.Reduced || p.Reduced

	// 始终按展开态预留固定宽度（size + (n-1)*(step + fan)），确保悬停扇开时右侧标题纹丝不动。
	const fanStep float32 = 2
	reservedW := size
	if coinCount > 1 {
		reservedW = size + float32(coinCount-1)*(step+fanStep)
	}
	host := ui.Box(c.Key(key)).Width(reservedW).Height(size).Shrink(0)
	fanned := coinCount > 1 && (opts.Expanded || host.Hovered())
	spreadTarget := float32(0)
	if fanned {
		spreadTarget = fanStep
	}
	spreadAnim := ui.Animation{Duration: 180 * time.Millisecond, Ease: theme.EasePlumeOut}

	host.Children(func() {
		for idx, it := range shown {
			baseX := float32(idx) * step
			coinKey := fmt.Sprintf("%s-coin-%d-%s", key, idx, it.ID)
			coin := ui.Box(c.Key(coinKey)).
				Absolute().Left(baseX).Top(0).
				Size(size, size).Radius(size/2).Center().
				Background(coinBg).Border(ring, surface).
				ZIndex(idx + 1)
			dx := float32(idx) * spreadTarget
			theme.AnimatePoseOrInstant(coin, ui.Pose{X: dx}, spreadAnim, reduced)
			coin.Children(func() {
				agentAvatarAnimatedCore(c, coinKey+"-av", it.Avatar, faceSize, it.Mood, p, false, false)
			})
		}
		if overflow > 0 {
			idx := len(shown)
			baseX := float32(idx) * step
			coinKey := fmt.Sprintf("%s-overflow", key)
			coin := ui.Box(c.Key(coinKey)).
				Absolute().Left(baseX).Top(0).
				Size(size, size).Radius(size/2).Center().
				Background(coinBg).Border(ring, surface).
				ZIndex(idx + 1)
			dx := float32(idx) * spreadTarget
			theme.AnimatePoseOrInstant(coin, ui.Pose{X: dx}, spreadAnim, reduced)
			fontSize := max(float32(9), float32(math.Round(float64(size)*0.40)))
			coin.Children(func() {
				ui.Text(c, fmt.Sprintf("+%d", overflow)).
					Font("monospace").FontFeatures("tnum").
					FontSize(fontSize).FontWeight(600).
					TextColor(p.InkMuted).SingleLine()
			})
		}
	})
	return host
}

type avatarMotionState struct {
	initialized bool
	lastMood    AvatarMood
	reactKind   uint8 // 0=none, 1=cheer, 2=shake
	reactStart  time.Time
}

const (
	avatarCheerDur = 420 * time.Millisecond
	avatarShakeDur = 360 * time.Millisecond
)

// AgentAvatarAnimated 渲染带微动效的子智能体形象（工作态漂浮、等待态 2.6s 慢呼吸、悬停微抬、完成弹跳与失败轻抖），
// 严格遵守 p.Reduced 减弱动效偏好并避免任何零时长回退动画。
func AgentAvatarAnimated(c *ui.Context, key string, avatar Avatar, size float32, mood AvatarMood, p theme.Palette, hostHovered bool) ui.Element {
	return agentAvatarAnimatedCore(c, key, avatar, size, mood, p, hostHovered, true)
}

func agentAvatarAnimatedCore(c *ui.Context, key string, avatar Avatar, size float32, mood AvatarMood, p theme.Palette, hostHovered, interactive bool) ui.Element {
	if size <= 0 {
		size = 20
	}
	if key == "" {
		key = "agent-avatar-anim"
	}
	wrap := ui.Box(c.Key(key)).Size(size, size).Shrink(0).Center()
	if p.Reduced {
		wrap.Children(func() {
			AgentAvatar(c, avatar, size, mood)
		})
		return wrap
	}

	st := ui.Local(wrap, "avatar-motion", func() avatarMotionState { return avatarMotionState{} })
	now := c.Now()
	if !st.initialized {
		st.initialized = true
		st.lastMood = mood
	} else if st.lastMood != mood {
		wasActive := st.lastMood == AvatarMoodWorking || st.lastMood == AvatarMoodWaiting
		if wasActive && mood == AvatarMoodDone {
			st.reactKind = 1
			st.reactStart = now
		} else if wasActive && (mood == AvatarMoodFailed || mood == AvatarMoodStopped) {
			st.reactKind = 2
			st.reactStart = now
		}
		st.lastMood = mood
	}

	var pose ui.Pose
	hovered := interactive && (hostHovered || wrap.Hovered())
	switch st.reactKind {
	case 1:
		elapsed := now.Sub(st.reactStart)
		if elapsed < avatarCheerDur {
			t := float64(elapsed) / float64(avatarCheerDur)
			wave := math.Sin(math.Pi * t)
			pose.Y = -float32(wave) * max(float32(1.5), size*0.12)
			pose.Scale = 1 + float32(wave)*0.08
			c.After(33 * time.Millisecond)
		} else {
			st.reactKind = 0
		}
	case 2:
		elapsed := now.Sub(st.reactStart)
		if elapsed < avatarShakeDur {
			t := float64(elapsed) / float64(avatarShakeDur)
			amp := (1 - t) * float64(max(float32(1.5), size*0.10))
			pose.X = float32(math.Sin(3*math.Pi*t) * amp)
			c.After(33 * time.Millisecond)
		} else {
			st.reactKind = 0
		}
	}

	continuous := false
	if st.reactKind == 0 {
		if hovered {
			pose.Y = -max(float32(0.8), size*0.05)
			pose.Scale = 1.07
		} else if mood == AvatarMoodWorking {
			continuous = true
			sec := float64(now.UnixMilli()%3600) / 1000.0
			pose.Y = -float32(math.Sin(2*math.Pi*sec/1.8)) * max(float32(0.5), size*0.04)
			pose.X = float32(math.Sin(2*math.Pi*sec/3.6)) * max(float32(0.25), size*0.02)
			c.After(33 * time.Millisecond)
		} else if mood == AvatarMoodWaiting {
			continuous = true
			sec := float64(now.UnixMilli()%2600) / 1000.0
			pose.Scale = float32(0.975 + 0.025*math.Cos(2*math.Pi*sec/2.6))
			c.After(50 * time.Millisecond)
		}
	}

	wrap.Children(func() {
		av := AgentAvatar(c, avatar, size, mood)
		anim := ui.Animation{Duration: 150 * time.Millisecond, Ease: theme.EasePlumeOut}
		theme.AnimatePoseOrInstant(av, pose, anim, st.reactKind != 0 || continuous)
	})
	return wrap
}
