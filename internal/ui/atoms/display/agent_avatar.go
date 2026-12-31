// agent_avatar.go 提供子智能体形象的数据模型、确定性分配算法与 MyGo 渲染原语（对齐 Electron AgentAvatar）。
package display

import (
	"sort"
	"strings"
	"unicode/utf16"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/mascot"
)

// AvatarShape 表示子智能体身体的矢量形状名称。
type AvatarShape string

// AvatarColor 表示子智能体身体的颜料颜色名称。
type AvatarColor string

// AvatarMood 表示子智能体当前状态对应的表情状态。
type AvatarMood string

const (
	AvatarMoodIdle      AvatarMood = "idle"
	AvatarMoodWorking   AvatarMood = "working"
	AvatarMoodWaiting   AvatarMood = "waiting"
	AvatarMoodListening AvatarMood = "listening"
	AvatarMoodThinking  AvatarMood = "thinking"
	AvatarMoodWriting   AvatarMood = "writing"
	AvatarMoodDone      AvatarMood = "done"
	AvatarMoodFailed    AvatarMood = "failed"
	AvatarMoodError     AvatarMood = "error"
	AvatarMoodStopped   AvatarMood = "stopped"
)

// AvatarShapes 按固定顺序枚举全部 16 种历史兼容形状（顺序参与确定性哈希索引）。
var AvatarShapes = []AvatarShape{
	"circle", "drop", "squircle", "blob", "cloud", "pill", "triangle", "flower",
	"hexagon", "ghost", "star", "bean", "arch", "diamond", "heart", "burst",
}

// MascotShapes 按固定顺序枚举 Arc 四大 Mascot 家族的规范持久化形状名。
var MascotShapes = []AvatarShape{
	"pebble", "ghost", "cube", "pixel",
}

// AvatarColors 按固定顺序枚举全部 16 种可用颜色（顺序参与确定性哈希索引）。
var AvatarColors = []AvatarColor{
	"blue", "green", "pink", "teal", "violet", "brown", "orange", "red",
	"yellow", "indigo", "lime", "sky", "rose", "mint", "coral", "plum",
}

// Avatar 表示一个完整的子智能体形象（形状 + 颜色）。
type Avatar struct {
	Shape AvatarShape
	Color AvatarColor
}

// AvatarSeed 表示参与批量形象分配的智能体条目。
type AvatarSeed struct {
	Name   string
	Avatar string
}

const (
	avatarStride = 97
	avatarCombos = 16 * 16
)

var (
	validAvatarShapes = makeAvatarShapeSet()
	validAvatarColors = makeAvatarColorSet()
)

// AvatarColorUI 返回指定形象颜色对应的 MyGo ui.Color（复用 mascot 16 色盘单一事实源）；未知色值回退为 blue。
func AvatarColorUI(color AvatarColor) style.Color {
	return mascot.ColorByName(string(color))
}

func makeAvatarShapeSet() map[AvatarShape]struct{} {
	set := make(map[AvatarShape]struct{}, len(AvatarShapes)+len(MascotShapes))
	for _, s := range AvatarShapes {
		set[s] = struct{}{}
	}
	for _, s := range MascotShapes {
		set[s] = struct{}{}
	}
	return set
}

func makeAvatarColorSet() map[AvatarColor]struct{} {
	set := make(map[AvatarColor]struct{}, len(AvatarColors))
	for _, c := range AvatarColors {
		set[c] = struct{}{}
	}
	return set
}

// ParseAvatar 将 "shape-color" 字符串解析为合法 Avatar；无法识别时返回 ok=false。
func ParseAvatar(raw string) (Avatar, bool) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	parts := strings.Split(trimmed, "-")
	if len(parts) != 2 {
		return Avatar{}, false
	}
	shape := AvatarShape(parts[0])
	color := AvatarColor(parts[1])
	if _, ok := validAvatarShapes[shape]; !ok {
		return Avatar{}, false
	}
	if _, ok := validAvatarColors[color]; !ok {
		return Avatar{}, false
	}
	return Avatar{Shape: shape, Color: color}, true
}

// FormatAvatar 将 Avatar 序列化为 "shape-color" 形式。
func FormatAvatar(a Avatar) string {
	return string(a.Shape) + "-" + string(a.Color)
}

// DistinctAvatarVariant 为同角色多实例任务分配不撞色的派生形象：
// slot <= 0 保持角色默认形象，slot > 0 保留角色家族形状并按与色盘长度互质的步长错开颜料色。
func DistinctAvatarVariant(base Avatar, slot int) Avatar {
	if slot <= 0 || len(AvatarColors) == 0 {
		return base
	}
	baseIdx := 0
	for i, c := range AvatarColors {
		if c == base.Color {
			baseIdx = i
			break
		}
	}
	return Avatar{Shape: base.Shape, Color: AvatarColors[(baseIdx+slot*3)%len(AvatarColors)]}
}

// avatarNameHash 使用与 Electron 完全一致的 UTF-16 FNV-1a 32 位哈希。
func avatarNameHash(name string) uint32 {
	var hash uint32 = 0x811c9dc5
	for _, codeUnit := range utf16.Encode([]rune(name)) {
		hash ^= uint32(codeUnit)
		hash *= 0x01000193
	}
	return hash
}

func avatarComboAt(index uint64) Avatar {
	at := int(index % avatarCombos)
	return Avatar{
		Shape: AvatarShapes[at%len(AvatarShapes)],
		Color: AvatarColors[at/len(AvatarShapes)],
	}
}

// HashedAvatar 根据智能体名称确定性地计算形象，并按四级优先级避开 taken 中已占用的形状与颜色。
func HashedAvatar(name string, taken []Avatar) Avatar {
	used := make(map[Avatar]bool, len(taken))
	shapes := make(map[AvatarShape]bool, len(taken))
	colors := make(map[AvatarColor]bool, len(taken))
	for _, face := range taken {
		used[face] = true
		shapes[face.Shape] = true
		colors[face.Color] = true
	}
	start := uint64(avatarNameHash(name))
	accept := [4]func(Avatar) bool{
		func(f Avatar) bool { return !shapes[f.Shape] && !colors[f.Color] },
		func(f Avatar) bool { return !shapes[f.Shape] },
		func(f Avatar) bool { return !colors[f.Color] },
		func(Avatar) bool { return true },
	}
	for _, fits := range accept {
		for step := 0; step < avatarCombos; step++ {
			candidate := avatarComboAt(start + uint64(step)*avatarStride)
			if !used[candidate] && fits(candidate) {
				return candidate
			}
		}
	}
	return avatarComboAt(start)
}

// AssignAvatars 为一组智能体分配确定性且与输入顺序无关的形象。
// 显式指定或由 fallback 提供的合法形象优先落座，其余按名称字典序依次调用 HashedAvatar。
func AssignAvatars(agents []AvatarSeed, fallback func(name string) string) map[string]Avatar {
	assigned := make(map[string]Avatar, len(agents))
	taken := make([]Avatar, 0, len(agents))
	unnamedSet := make(map[string]struct{})
	unnamed := make([]string, 0)

	for _, agent := range agents {
		if _, ok := assigned[agent.Name]; ok {
			continue
		}
		own, ok := ParseAvatar(agent.Avatar)
		if !ok && fallback != nil {
			own, ok = ParseAvatar(fallback(agent.Name))
		}
		if ok {
			assigned[agent.Name] = own
			taken = append(taken, own)
			continue
		}
		if _, seen := unnamedSet[agent.Name]; !seen {
			unnamedSet[agent.Name] = struct{}{}
			unnamed = append(unnamed, agent.Name)
		}
	}

	sort.Strings(unnamed)
	for _, name := range unnamed {
		if _, ok := assigned[name]; ok {
			continue
		}
		face := HashedAvatar(name, taken)
		assigned[name] = face
		taken = append(taken, face)
	}
	return assigned
}

func normalizeAvatar(avatar Avatar, mood AvatarMood) (AvatarShape, AvatarColor, AvatarMood) {
	shape := avatar.Shape
	if _, ok := validAvatarShapes[shape]; !ok {
		shape = "circle"
	}
	color := avatar.Color
	if _, ok := validAvatarColors[color]; !ok {
		color = "blue"
	}
	switch mood {
	case AvatarMoodIdle, AvatarMoodWorking, AvatarMoodWaiting, AvatarMoodDone, AvatarMoodFailed, AvatarMoodStopped:
	case AvatarMoodListening:
		mood = AvatarMoodWaiting
	case AvatarMoodThinking, AvatarMoodWriting:
		mood = AvatarMoodWorking
	case AvatarMoodError:
		mood = AvatarMoodFailed
	default:
		mood = AvatarMoodIdle
	}
	return shape, color, mood
}

// MascotStateForMood 将 Plume 子智能体 AvatarMood 映射为 Mascot 的 6 态 + stopped 状态。
func MascotStateForMood(mood AvatarMood) mascot.State {
	switch mood {
	case AvatarMoodWaiting, AvatarMoodListening:
		return mascot.StateListening
	case AvatarMoodWorking, AvatarMoodThinking:
		return mascot.StateThinking
	case AvatarMoodWriting:
		return mascot.StateWriting
	case AvatarMoodDone:
		return mascot.StateDone
	case AvatarMoodFailed, AvatarMoodError:
		return mascot.StateError
	case AvatarMoodStopped:
		return mascot.StateStopped
	default:
		return mascot.StateIdle
	}
}

func avatarSeedFor(av Avatar) uint32 {
	seed := avatarNameHash(FormatAvatar(av))
	if seed == 0 {
		return 1
	}
	return seed
}

func isStaticMascotState(st mascot.State) bool {
	switch st {
	case mascot.StateListening, mascot.StateThinking, mascot.StateWriting:
		return false
	default:
		return true
	}
}

// AgentAvatar 使用四大 Arc Mascot 矢量引擎渲染指定尺寸与状态的子智能体形象；
// 自动从 avatar.Shape 映射家族造型，静息/终态严格停钟，零外圈描边且全尺寸支持明暗双主题白眼对比。
func AgentAvatar(avatar Avatar, size float32, mood AvatarMood) ui.Element {
	if size <= 0 {
		size = 20
	}
	shape, color, _ := normalizeAvatar(avatar, mood)
	st := MascotStateForMood(mood)
	return mascot.View(st, mascot.Options{
		Key:       "agent-mascot-" + FormatAvatar(Avatar{Shape: shape, Color: color}),
		Variant:   MascotVariantForShape(shape),
		Size:      size,
		ColorName: string(color),
		Static:    isStaticMascotState(st),
		Seed:      avatarSeedFor(Avatar{Shape: shape, Color: color}),
	})
}
