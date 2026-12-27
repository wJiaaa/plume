// home_backdrop.go 定义 home_backdrop 原生轻槽位的声明式首页背景：插件只声明像素小图和怎么动，逐帧绘制全由宿主完成。
package uischema

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/wJiaaa/plume/pkg/internal/strictjson"
)

const (
	// MaxBackdropInks 与 MaxBackdropSprites 是一份首页背景可声明的颜色数与像素小图数上限。
	MaxBackdropInks    = 16
	MaxBackdropSprites = 16
	// MaxBackdropSpriteSide 是单张像素小图的最大边长（格）。
	MaxBackdropSpriteSide = 24
	// MaxBackdropLayers 是一份首页背景的图层数上限。
	MaxBackdropLayers = 6
	// MaxBackdropParticles 是全部图层同屏粒子的合计上限；一次绽放按 BackdropBurstSparks 个计。
	MaxBackdropParticles = 60
	// BackdropBurstSparks 是宿主为一次绽放画出的火花数。
	BackdropBurstSparks = 18
	// MaxBackdropSpeed 是飘落与上升的最大速度（格/秒）。
	MaxBackdropSpeed = 120
	// MaxBackdropSway 是左右摇摆的最大幅度（格）。
	MaxBackdropSway = 24
	// MinBackdropGapMs 与 MaxBackdropGapMs 限定两次绽放的间隔（毫秒）。
	MinBackdropGapMs = 1000
	MaxBackdropGapMs = 600000
)

// BackdropMotion 表示一层小图的运动方式。
type BackdropMotion string

// BackdropFall 等常量定义宿主支持的四种运动方式。
const (
	BackdropFall  BackdropMotion = "fall"
	BackdropRise  BackdropMotion = "rise"
	BackdropBurst BackdropMotion = "burst"
	BackdropStill BackdropMotion = "still"
)

// BackdropInk 是小图里一个字符对应的颜色，深浅主题各一个。
type BackdropInk struct {
	Key   string `json:"key"`
	Light string `json:"light"`
	Dark  string `json:"dark"`
}

// BackdropSprite 是一张按字符行书写的像素小图，"." 表示透明。
type BackdropSprite struct {
	ID   string   `json:"id"`
	Rows []string `json:"rows"`
}

// BackdropAnchor 是静止小图顶边中点的位置：X 为从中心向两侧的百分比 [-100..100]，Y 为从上往下的百分比 [0..100]。
type BackdropAnchor struct {
	X int `json:"x"`
	Y int `json:"y"`
}

// BackdropLayer 描述一层小图用哪些图、怎么动、有多少。
// 飘落与上升用 Count、MinSpeed、MaxSpeed；绽放用 Count（同时最多几朵）与 MinGapMs、MaxGapMs；静止用 Anchors。
type BackdropLayer struct {
	Motion   BackdropMotion   `json:"motion"`
	Sprites  []string         `json:"sprites"`
	Count    int              `json:"count,omitempty"`
	MinSpeed int              `json:"minSpeed,omitempty"`
	MaxSpeed int              `json:"maxSpeed,omitempty"`
	Sway     int              `json:"sway,omitempty"`
	MinGapMs int              `json:"minGapMs,omitempty"`
	MaxGapMs int              `json:"maxGapMs,omitempty"`
	Anchors  []BackdropAnchor `json:"anchors,omitempty"`
	// SettleInk 非空时，飘落的小图会在输入框上沿薄薄积一层这个颜色。
	SettleInk string `json:"settleInk,omitempty"`
}

// HomeBackdropSpec 是 home_backdrop 文档的内容，仅允许且必须出现在 Slot == SlotHomeBackdrop 的文档上。
type HomeBackdropSpec struct {
	Inks    []BackdropInk    `json:"inks"`
	Sprites []BackdropSprite `json:"sprites"`
	Layers  []BackdropLayer  `json:"layers"`
}

// Clone 返回 HomeBackdropSpec 的深拷贝。
func (h *HomeBackdropSpec) Clone() *HomeBackdropSpec {
	if h == nil {
		return nil
	}
	out := &HomeBackdropSpec{
		Inks:    slices.Clone(h.Inks),
		Sprites: slices.Clone(h.Sprites),
		Layers:  slices.Clone(h.Layers),
	}
	for i := range out.Sprites {
		out.Sprites[i].Rows = slices.Clone(out.Sprites[i].Rows)
	}
	for i := range out.Layers {
		out.Layers[i].Sprites = slices.Clone(out.Layers[i].Sprites)
		out.Layers[i].Anchors = slices.Clone(out.Layers[i].Anchors)
	}
	return out
}

// validateHomeBackdrop 校验首页背景内容只出现在自己的槽位上，且启用时必须带内容。
func (d Document) validateHomeBackdrop() error {
	if d.HomeBackdrop == nil {
		if d.Slot == SlotHomeBackdrop && !d.Disabled {
			return fmt.Errorf("home_backdrop document requires homeBackdrop when enabled")
		}
		return nil
	}
	if d.Slot != SlotHomeBackdrop {
		return fmt.Errorf("homeBackdrop is only valid for home_backdrop slot, got %q", d.Slot)
	}
	return d.HomeBackdrop.Validate()
}

// Validate 校验颜色、小图尺寸、图层引用与同屏数量上限。
func (h HomeBackdropSpec) Validate() error {
	if n := len(h.Inks); n < 1 || n > MaxBackdropInks {
		return fmt.Errorf("homeBackdrop needs 1..%d inks, got %d", MaxBackdropInks, n)
	}
	inks := make(map[byte]bool, len(h.Inks))
	for i, ink := range h.Inks {
		if !isBackdropInkKey(ink.Key) {
			return fmt.Errorf("homeBackdrop ink %d: key %q must be one ASCII letter or digit", i, ink.Key)
		}
		if inks[ink.Key[0]] {
			return fmt.Errorf("homeBackdrop ink %q is declared twice", ink.Key)
		}
		if !isValidHexColor(ink.Light) || !isValidHexColor(ink.Dark) {
			return fmt.Errorf("homeBackdrop ink %q: light and dark must be hex colors", ink.Key)
		}
		inks[ink.Key[0]] = true
	}
	if n := len(h.Sprites); n < 1 || n > MaxBackdropSprites {
		return fmt.Errorf("homeBackdrop needs 1..%d sprites, got %d", MaxBackdropSprites, n)
	}
	sprites := make(map[string]bool, len(h.Sprites))
	for _, sp := range h.Sprites {
		if !isValidID(sp.ID) {
			return fmt.Errorf("homeBackdrop: invalid sprite id %q", sp.ID)
		}
		if sprites[sp.ID] {
			return fmt.Errorf("homeBackdrop sprite %q is declared twice", sp.ID)
		}
		if err := sp.validate(inks); err != nil {
			return fmt.Errorf("homeBackdrop sprite %q: %w", sp.ID, err)
		}
		sprites[sp.ID] = true
	}
	if n := len(h.Layers); n < 1 || n > MaxBackdropLayers {
		return fmt.Errorf("homeBackdrop needs 1..%d layers, got %d", MaxBackdropLayers, n)
	}
	total := 0
	for i, l := range h.Layers {
		n, err := l.validate(sprites, inks)
		if err != nil {
			return fmt.Errorf("homeBackdrop layer %d: %w", i, err)
		}
		total += n
	}
	if total > MaxBackdropParticles {
		return fmt.Errorf("homeBackdrop has %d particles in total, at most %d allowed", total, MaxBackdropParticles)
	}
	return nil
}

func isBackdropInkKey(k string) bool {
	if len(k) != 1 {
		return false
	}
	c := k[0]
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

func (sp BackdropSprite) validate(inks map[byte]bool) error {
	if n := len(sp.Rows); n < 1 || n > MaxBackdropSpriteSide {
		return fmt.Errorf("needs 1..%d rows, got %d", MaxBackdropSpriteSide, n)
	}
	width, painted := len(sp.Rows[0]), false
	if width < 1 || width > MaxBackdropSpriteSide {
		return fmt.Errorf("rows must be 1..%d cells wide, got %d", MaxBackdropSpriteSide, width)
	}
	for y, row := range sp.Rows {
		if len(row) != width {
			return fmt.Errorf("row %d is %d cells wide, want %d", y, len(row), width)
		}
		for x := 0; x < len(row); x++ {
			if row[x] == '.' {
				continue
			}
			if !inks[row[x]] {
				return fmt.Errorf("row %d uses undeclared ink %q", y, row[x])
			}
			painted = true
		}
	}
	if !painted {
		return fmt.Errorf("has no painted cell")
	}
	return nil
}

// validate 校验一层引用的小图、颜色与摇摆幅度，并返回它占用的同屏粒子数。
func (l BackdropLayer) validate(sprites map[string]bool, inks map[byte]bool) (int, error) {
	if n := len(l.Sprites); n < 1 || n > MaxBackdropSprites {
		return 0, fmt.Errorf("needs 1..%d sprites, got %d", MaxBackdropSprites, n)
	}
	for _, id := range l.Sprites {
		if !sprites[id] {
			return 0, fmt.Errorf("uses undeclared sprite %q", id)
		}
	}
	if l.Sway < 0 || l.Sway > MaxBackdropSway {
		return 0, fmt.Errorf("sway %d out of range [0..%d]", l.Sway, MaxBackdropSway)
	}
	if l.SettleInk != "" && (l.Motion != BackdropFall || len(l.SettleInk) != 1 || !inks[l.SettleInk[0]]) {
		return 0, fmt.Errorf("settleInk %q must be a declared ink on a fall layer", l.SettleInk)
	}
	if err := l.checkMotionFields(); err != nil {
		return 0, err
	}
	return l.particles()
}

// checkMotionFields 拒绝写了却不会生效的字段。
func (l BackdropLayer) checkMotionFields() error {
	moving := l.Motion == BackdropFall || l.Motion == BackdropRise
	if !moving && (l.MinSpeed != 0 || l.MaxSpeed != 0) {
		return fmt.Errorf("minSpeed and maxSpeed are only valid for fall and rise")
	}
	if l.Motion != BackdropBurst && (l.MinGapMs != 0 || l.MaxGapMs != 0) {
		return fmt.Errorf("minGapMs and maxGapMs are only valid for burst")
	}
	if l.Motion != BackdropStill && len(l.Anchors) > 0 {
		return fmt.Errorf("anchors are only valid for still")
	}
	if l.Motion == BackdropStill && l.Count != 0 {
		return fmt.Errorf("still uses anchors instead of count")
	}
	return nil
}

// particles 校验运动参数的范围，并返回这一层同屏最多有多少粒子。
func (l BackdropLayer) particles() (int, error) {
	switch l.Motion {
	case BackdropFall, BackdropRise:
		if l.MinSpeed < 1 || l.MaxSpeed < l.MinSpeed || l.MaxSpeed > MaxBackdropSpeed {
			return 0, fmt.Errorf("speed range [%d..%d] must lie in [1..%d]", l.MinSpeed, l.MaxSpeed, MaxBackdropSpeed)
		}
		return l.Count, checkBackdropCount(l.Count, MaxBackdropParticles)
	case BackdropBurst:
		if l.MinGapMs < MinBackdropGapMs || l.MaxGapMs < l.MinGapMs || l.MaxGapMs > MaxBackdropGapMs {
			return 0, fmt.Errorf("gap range [%d..%d] ms must lie in [%d..%d]", l.MinGapMs, l.MaxGapMs, MinBackdropGapMs, MaxBackdropGapMs)
		}
		return l.Count * BackdropBurstSparks, checkBackdropCount(l.Count, MaxBackdropParticles/BackdropBurstSparks)
	case BackdropStill:
		for _, a := range l.Anchors {
			if a.X < -100 || a.X > 100 || a.Y < 0 || a.Y > 100 {
				return 0, fmt.Errorf("anchor (%d, %d) out of range", a.X, a.Y)
			}
		}
		return len(l.Anchors), checkBackdropCount(len(l.Anchors), MaxBackdropParticles)
	default:
		return 0, fmt.Errorf("unsupported motion %q", l.Motion)
	}
}

func checkBackdropCount(n, limit int) error {
	if n < 1 || n > limit {
		return fmt.Errorf("count %d out of range [1..%d]", n, limit)
	}
	return nil
}

// decodeHomeBackdrop 严格解码 homeBackdrop 字段；没有这个字段时返回空。
func decodeHomeBackdrop(node *strictjson.Node) (*HomeBackdropSpec, error) {
	if node == nil {
		return nil, nil
	}
	if err := checkBackdropFields(node, "inks", "sprites", "layers"); err != nil {
		return nil, err
	}
	for _, list := range []struct {
		key    string
		fields []string
	}{
		{"inks", []string{"key", "light", "dark"}},
		{"sprites", []string{"id", "rows"}},
		{"layers", []string{"motion", "sprites", "count", "minSpeed", "maxSpeed", "sway", "minGapMs", "maxGapMs", "anchors", "settleInk"}},
	} {
		for i, item := range backdropItems(node.Get(list.key)) {
			if err := checkBackdropFields(item, list.fields...); err != nil {
				return nil, fmt.Errorf("%s[%d]: %w", list.key, i, err)
			}
			for j, a := range backdropItems(item.Get("anchors")) {
				if err := checkBackdropFields(a, "x", "y"); err != nil {
					return nil, fmt.Errorf("%s[%d].anchors[%d]: %w", list.key, i, j, err)
				}
			}
		}
	}
	h := &HomeBackdropSpec{}
	if err := json.Unmarshal(node.CloneRaw(), h); err != nil {
		return nil, fmt.Errorf("has a field of the wrong type: %w", err)
	}
	return h, nil
}

func backdropItems(node *strictjson.Node) []*strictjson.Node {
	if node == nil {
		return nil
	}
	return node.Elems
}

// checkBackdropFields 逐级核对字段名，因为标准库解码不区分大小写，单靠它会放过写错的字段。
func checkBackdropFields(node *strictjson.Node, allowed ...string) error {
	if node.Kind != strictjson.KindObject {
		return fmt.Errorf("must be a JSON object")
	}
	for _, f := range node.Fields {
		if !slices.Contains(allowed, f.Key) {
			return fmt.Errorf("unknown field %q", f.Key)
		}
		if f.Value.Kind == strictjson.KindNull {
			return fmt.Errorf("field %q must not be null", f.Key)
		}
	}
	return nil
}
