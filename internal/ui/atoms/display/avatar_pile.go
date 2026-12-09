// avatar_pile.go 提供多子智能体头像叠堆（AvatarPile）与活体 Arc Mascot 桥接组件（AgentAvatarAnimated/AgentMascot/AgentMascotStatic）。
package display

import (
	"fmt"
	"math"
	"math/rand/v2"
	"strings"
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
	reduced := theme.ReducedOf(r)
	return s.Dynamic(func() s.Attr {
		if reduced() {
			return s.Attr{}
		}
		return attr
	})
}

// AvatarPile 渲染一组零外圈纯本体的 Arc Mascot 头像微叠堆；支持 FocusID 置顶、超额 +N 角标与悬停微扇开。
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
	slotCount := len(shown)
	if overflow > 0 {
		slotCount++
	}
	if slotCount == 0 {
		return ui.Element{}
	}

	key := opts.Key
	if key == "" {
		key = "avatar-pile"
	}
	// 无灰白圆币外框：直接按清爽紧凑步距错位排布纯本体 Mascot，零外圈描边、零套娃脏圈、零公转点穿模。
	step := max(float32(10), float32(math.Round(float64(size)*0.78)))
	r := theme.Reader()
	overflowBadgeAttr := theme.StyleOf(r, func(cur theme.Palette) s.Attr {
		badgeBg := cur.Elevated
		if badgeBg == cur.Card {
			badgeBg = cur.CardHover
		}
		return s.Of(s.Background(badgeBg), s.BorderColor(cur.LineSoft))
	})

	// 始终按展开态预留固定宽度，确保悬停扇开时右侧标题纹丝不动。
	const fanStep float32 = 2.5
	reservedW := size
	if slotCount > 1 {
		reservedW = size + float32(slotCount-1)*(step+fanStep)
	}
	host := ui.Box().Key(key).Group().Style(s.Width(reservedW), s.Height(size), s.NoShrink(true))
	spreadAttr := whenNotReduced(r, ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 180 * time.Millisecond, Ease: theme.EasePlumeOut}, Pose: true}))

	slotAttrs := func(idx int, isOverflow bool) []s.Attr {
		baseX := float32(idx) * step
		attrs := make([]s.Attr, 0, 14)
		attrs = append(attrs,
			s.Position(s.Absolute),
			s.Left(baseX), s.Top(0),
			s.Width(size), s.Height(size),
			s.Align(s.Center), s.Justify(s.Center),
			s.ZIndex(idx+1),
		)
		if isOverflow {
			attrs = append(attrs,
				s.Radius(size/2),
				s.BorderWidth(1),
				overflowBadgeAttr,
			)
		}
		if slotCount > 1 && idx > 0 {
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
			slotKey := fmt.Sprintf("%s-coin-%d-%s", key, idx, it.ID)
			shape, color, _ := normalizeAvatar(it.Avatar, it.Mood)
			st := MascotStateForMood(it.Mood)
			ui.Box().Key(slotKey).Style(slotAttrs(idx, false)...).Children(func() {
				mascot.View(st, mascot.Options{
					Key:          slotKey + "-av",
					Variant:      MascotVariantForShape(shape),
					Size:         size,
					ColorName:    string(color),
					Static:       isStaticMascotState(st),
					DisableHover: true,
					Seed:         avatarSeedFor(Avatar{Shape: shape, Color: color}) ^ uint32(idx*31),
				})
			})
		}
		if overflow > 0 {
			idx := len(shown)
			slotKey := fmt.Sprintf("%s-overflow", key)
			fontSize := max(float32(9), float32(math.Round(float64(size)*0.40)))
			ui.Box().Key(slotKey).Style(slotAttrs(idx, true)...).Children(func() {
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

// MascotVariantForShape 将规范家族名或历史 16 种持久化 AvatarShape 确定性无损映射为四大 Arc Mascot 家族。
func MascotVariantForShape(shape AvatarShape) mascot.Variant {
	switch AvatarShape(strings.ToLower(strings.TrimSpace(string(shape)))) {
	case "ghost", "drop", "triangle", "flower":
		return mascot.VariantGhost
	case "cube", "cloud", "hexagon", "diamond", "arch":
		return mascot.VariantCube
	case "pixel", "squircle", "pill", "star", "burst":
		return mascot.VariantPixel
	default:
		return mascot.VariantPebble
	}
}

// CanonicalShapeForVariant 返回指定四大 Mascot 家族对应的规范 AvatarShape 字符串。
func CanonicalShapeForVariant(v mascot.Variant) AvatarShape {
	switch mascot.NormalizeVariant(v) {
	case mascot.VariantGhost:
		return "ghost"
	case mascot.VariantCube:
		return "cube"
	case mascot.VariantPixel:
		return "pixel"
	default:
		return "pebble"
	}
}

// MascotVariantForAvatar 返回 Avatar 对应的四大 Mascot 家族枚举（供外部调用方一键透传）。
func MascotVariantForAvatar(av Avatar) mascot.Variant {
	return MascotVariantForShape(av.Shape)
}

// FreshMascotAvatar 从 4 大家族 × 16 精致色中随机挑选不与 taken 撞色/撞家族的新形象。
func FreshMascotAvatar(taken []Avatar) Avatar {
	return FreshMascotAvatarRand(taken, rand.IntN)
}

// FreshMascotAvatarRand 使用可注入随机数函数在 4 大家族 × 16 色中按防冲突优先级挑新形象。
func FreshMascotAvatarRand(taken []Avatar, nextInt func(int) int) Avatar {
	if nextInt == nil {
		nextInt = rand.IntN
	}
	type pair struct {
		v mascot.Variant
		c AvatarColor
	}
	usedPairs := make(map[pair]bool, len(taken))
	usedColors := make(map[AvatarColor]bool, len(taken))
	variantCount := make(map[mascot.Variant]int, len(MascotShapes))
	for _, face := range taken {
		v := MascotVariantForShape(face.Shape)
		usedPairs[pair{v: v, c: face.Color}] = true
		usedColors[face.Color] = true
		variantCount[v]++
	}
	minCount := int(^uint(0) >> 1)
	for _, sh := range MascotShapes {
		if cnt := variantCount[MascotVariantForShape(sh)]; cnt < minCount {
			minCount = cnt
		}
	}
	var tierBalanced, tierColor, tierPair, all []Avatar
	for _, sh := range MascotShapes {
		v := MascotVariantForShape(sh)
		for _, col := range AvatarColors {
			face := Avatar{Shape: sh, Color: col}
			all = append(all, face)
			if usedPairs[pair{v: v, c: col}] {
				continue
			}
			tierPair = append(tierPair, face)
			if !usedColors[col] {
				tierColor = append(tierColor, face)
				if variantCount[v] == minCount {
					tierBalanced = append(tierBalanced, face)
				}
			}
		}
	}
	pool := all
	for _, tier := range [][]Avatar{tierBalanced, tierColor, tierPair} {
		if len(tier) > 0 {
			pool = tier
			break
		}
	}
	return pool[max(0, min(len(pool)-1, nextInt(len(pool))))]
}

// AgentAvatarAnimated 渲染全状态活体 Arc Mascot 头像，无缝桥接 4 大家族、6 态连续运动学与悬停视线追踪。
func AgentAvatarAnimated[M AvatarMoodValue, H ui.BoolValue](key string, avatar Avatar, size float32, mood M, hostHovered H) ui.Element {
	return buildAgentMascot(key, avatar, size, mood, hostHovered, "", false)
}

// AgentMascot 是 AgentAvatarAnimated 的带无障碍语义标签版本，自动按 avatar.Shape 透传四大 Arc Mascot 家族。
func AgentMascot[M AvatarMoodValue, H ui.BoolValue](key string, avatar Avatar, size float32, mood M, hostHovered H, label string) ui.Element {
	return buildAgentMascot(key, avatar, size, mood, hostHovered, label, false)
}

// AgentMascotStatic 在静息态零空转停钟的前提下支持悬停视线追踪与动态微表情切换（供设置列表与选择器节能展示）。
func AgentMascotStatic[M AvatarMoodValue, H ui.BoolValue](key string, avatar Avatar, size float32, mood M, hostHovered H, label string) ui.Element {
	return buildAgentMascot(key, avatar, size, mood, hostHovered, label, true)
}

func buildAgentMascot[M AvatarMoodValue, H ui.BoolValue](key string, avatar Avatar, size float32, mood M, hostHovered H, label string, staticIdle bool) ui.Element {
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
		Key: key, Variant: MascotVariantForShape(shape), Size: size, ColorName: string(color),
		Static: staticIdle, Hovered: staticHover, HostHovered: hostHoverFn, Label: label,
		Seed: avatarSeedFor(Avatar{Shape: shape, Color: color}),
	}
	if staticMood {
		return mascot.View(MascotStateForMood(readMood()), opts)
	}
	return mascot.View(func() mascot.State {
		return MascotStateForMood(readMood())
	}, opts)
}
