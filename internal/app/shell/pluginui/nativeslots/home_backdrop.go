// home_backdrop.go 把插件声明的首页背景转成背景引擎的绘制数据。
package nativeslots

import (
	"image/color"
	"reflect"
	"strconv"
	"time"

	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/ui/engines/backdrop"
)

// HomeBackdropCompiler 把声明转成绘制数据并记住上一次的结果：内容没变就还给同一份，别的插件更新时画面不会重新开始。
type HomeBackdropCompiler struct {
	spec  *uischema.HomeBackdropSpec
	scene *backdrop.Scene
}

// Compile 转换一份已经通过契约校验的首页背景，spec 为空时返回空。
func (c *HomeBackdropCompiler) Compile(spec *uischema.HomeBackdropSpec) *backdrop.Scene {
	if spec == nil {
		return nil
	}
	if c.spec == nil || !reflect.DeepEqual(c.spec, spec) {
		c.spec, c.scene = spec, compileHomeBackdrop(spec)
	}
	return c.scene
}

func compileHomeBackdrop(spec *uischema.HomeBackdropSpec) *backdrop.Scene {
	inks, sprites := map[string]int{}, map[string]int{}
	scene := &backdrop.Scene{BurstSparks: uischema.BackdropBurstSparks}
	for i, ink := range spec.Inks {
		inks[ink.Key] = i
		scene.Inks = append(scene.Inks, backdrop.SceneInk{Light: parseInkColor(ink.Light), Dark: parseInkColor(ink.Dark)})
	}
	for i, sp := range spec.Sprites {
		sprites[sp.ID] = i
		scene.Sprites = append(scene.Sprites, compileBackdropSprite(sp, inks))
	}
	for _, l := range spec.Layers {
		out := backdrop.SceneLayer{
			Motion: backdropMotions[l.Motion], Count: l.Count,
			MinSpeed: float64(l.MinSpeed), MaxSpeed: float64(l.MaxSpeed), Sway: float64(l.Sway),
			MinGap: time.Duration(l.MinGapMs) * time.Millisecond, MaxGap: time.Duration(l.MaxGapMs) * time.Millisecond,
			SettleInk: -1,
		}
		for _, id := range l.Sprites {
			out.Sprites = append(out.Sprites, sprites[id])
		}
		for _, a := range l.Anchors {
			out.Anchors = append(out.Anchors, backdrop.SceneAnchor{X: float64(a.X) / 100, Y: float64(a.Y) / 100})
		}
		if l.SettleInk != "" {
			out.SettleInk = inks[l.SettleInk]
		}
		scene.Layers = append(scene.Layers, out)
	}
	return scene
}

var backdropMotions = map[uischema.BackdropMotion]backdrop.SceneMotion{
	uischema.BackdropFall:  backdrop.SceneFall,
	uischema.BackdropRise:  backdrop.SceneRise,
	uischema.BackdropBurst: backdrop.SceneBurst,
	uischema.BackdropStill: backdrop.SceneStill,
}

// compileBackdropSprite 把同一行里相邻的同色格合成一段，减少要画的矩形。
func compileBackdropSprite(sp uischema.BackdropSprite, inks map[string]int) backdrop.SceneSprite {
	out := backdrop.SceneSprite{W: len(sp.Rows[0]), H: len(sp.Rows)}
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
