// home_backdrop.go 把插件声明的首页背景转成背景引擎的绘制数据。
package nativeslots

import (
	"image/color"
	"reflect"
	"slices"
	"strconv"
	"time"

	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/ui/atoms/mascot/pixelfox"
	"plume/internal/ui/engines/backdrop"
)

// HomeBackdropCompiler 把声明转成绘制数据并记住上一次的结果：内容没变就还给同一份，别的插件更新时画面不会重新开始。
type HomeBackdropCompiler struct {
	spec  *uischema.HomeBackdropSpec
	scene *backdrop.Scene
	hat   *pixelfox.Hat
}

// Compile 转换一份已经通过契约校验的首页背景，spec 为空时返回空。
func (c *HomeBackdropCompiler) Compile(spec *uischema.HomeBackdropSpec) *backdrop.Scene {
	if spec == nil {
		return nil
	}
	if c.spec == nil || !reflect.DeepEqual(c.spec, spec) {
		c.spec, c.scene, c.hat = spec, compileHomeBackdrop(spec), compileMascotHat(spec)
	}
	return c.scene
}

// CompileHat 转换同一份内容里给吉祥物戴的小帽，没有指定时返回空。
func (c *HomeBackdropCompiler) CompileHat(spec *uischema.HomeBackdropSpec) *pixelfox.Hat {
	if c.Compile(spec) == nil {
		return nil
	}
	return c.hat
}

func compileMascotHat(spec *uischema.HomeBackdropSpec) *pixelfox.Hat {
	at := slices.IndexFunc(spec.Sprites, func(sp uischema.BackdropSprite) bool { return sp.ID == spec.MascotHat })
	if at < 0 {
		return nil
	}
	hat, inks := &pixelfox.Hat{W: len(spec.Sprites[at].Rows[0]), H: len(spec.Sprites[at].Rows)}, map[byte]byte{}
	for i, ink := range spec.Inks {
		light, dark := parseInkColor(ink.Light), parseInkColor(ink.Dark)
		hat.Inks = append(hat.Inks, pixelfox.HatInk{Light: color.RGBA(light), Dark: color.RGBA(dark)})
		inks[ink.Key[0]] = byte(i + 1)
	}
	for _, row := range spec.Sprites[at].Rows {
		for x := range len(row) {
			hat.Cells = append(hat.Cells, inks[row[x]])
		}
	}
	return hat
}

func compileHomeBackdrop(spec *uischema.HomeBackdropSpec) *backdrop.Scene {
	inks, sprites := map[string]int{}, map[string]int{}
	var palette []backdrop.SceneInk
	var art []backdrop.SceneSprite
	var layers []backdrop.SceneLayer
	for i, ink := range spec.Inks {
		inks[ink.Key] = i
		palette = append(palette, backdrop.SceneInk{Light: parseInkColor(ink.Light), Dark: parseInkColor(ink.Dark), Twinkle: ink.Twinkle})
	}
	for i, sp := range spec.Sprites {
		sprites[sp.ID] = i
		art = append(art, compileBackdropSprite(sp, inks))
	}
	for _, l := range spec.Layers {
		out := backdrop.SceneLayer{
			Motion: backdropMotions[l.Motion], Count: l.Count,
			MinSpeed: float64(l.MinSpeed), MaxSpeed: float64(l.MaxSpeed), Sway: float64(l.Sway),
			MinGap: time.Duration(l.MinGapMs) * time.Millisecond, MaxGap: time.Duration(l.MaxGapMs) * time.Millisecond,
			Place: backdropPlaces[l.Place], Repeat: l.Repeat, SettleInk: -1,
		}
		for _, id := range l.Sprites {
			out.Sprites = append(out.Sprites, sprites[id])
		}
		for _, a := range l.Anchors {
			out.Anchors = append(out.Anchors, backdrop.SceneAnchor{From: backdropSides[a.From], X: float64(a.X), Y: float64(a.Y)})
		}
		if l.SettleInk != "" {
			out.SettleInk = inks[l.SettleInk]
		}
		layers = append(layers, out)
	}
	return backdrop.NewScene(palette, art, layers, uischema.BackdropBurstSparks)
}

var backdropMotions = map[uischema.BackdropMotion]backdrop.SceneMotion{
	uischema.BackdropFall:  backdrop.SceneFall,
	uischema.BackdropRise:  backdrop.SceneRise,
	uischema.BackdropBurst: backdrop.SceneBurst,
	uischema.BackdropStill: backdrop.SceneStill,
}

var backdropPlaces = map[uischema.BackdropPlace]backdrop.ScenePlace{
	uischema.BackdropTop:   backdrop.SceneTop,
	uischema.BackdropLedge: backdrop.SceneLedge,
}

var backdropSides = map[uischema.BackdropSide]backdrop.SceneSide{
	uischema.BackdropLeft:   backdrop.SceneLeft,
	uischema.BackdropCenter: backdrop.SceneCenter,
	uischema.BackdropRight:  backdrop.SceneRight,
}

// compileBackdropSprite 把同一行里相邻的同色格合成一段，减少要画的矩形。
func compileBackdropSprite(sp uischema.BackdropSprite, inks map[string]int) backdrop.SceneSprite {
	out := backdrop.SceneSprite{W: len(sp.Rows[0]), H: len(sp.Rows), Glow: -1}
	for y, row := range sp.Rows {
		for x := 0; x < len(row); {
			from := x
			for x < len(row) && row[x] == row[from] {
				x++
			}
			if row[from] != '.' {
				out.Runs = append(out.Runs, backdrop.SceneRun{X: from, Y: y, W: x - from, Ink: inks[row[from:from+1]]})
			}
		}
	}
	if sp.Glow != "" {
		out.Glow = inks[sp.Glow]
	}
	return out
}

// parseInkColor 解析 #RGB、#RRGGBB 与 #RRGGBBAA。
func parseInkColor(hex string) color.NRGBA {
	digits := hex[1:]
	if len(digits) == 3 {
		digits = string([]byte{digits[0], digits[0], digits[1], digits[1], digits[2], digits[2]})
	}
	if len(digits) == 6 {
		digits += "ff"
	}
	v, err := strconv.ParseUint(digits, 16, 32)
	if err != nil {
		return color.NRGBA{}
	}
	return color.NRGBA{R: uint8(v >> 24), G: uint8(v >> 16), B: uint8(v >> 8), A: uint8(v)}
}
