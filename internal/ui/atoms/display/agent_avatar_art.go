// agent_avatar_art.go 定义子智能体形象的 16 种矢量轮廓、眼部坐标、颜料色值与 SVG 文档拼装逻辑（与 Electron 版 art.ts 完全对齐）。
package display

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
)

const avatarEyeHex = "#141417"

type avatarFaceSpec struct {
	x     float64
	y     float64
	gap   float64
	scale float64
}

type avatarShapeArt struct {
	d         string
	transform string
	face      avatarFaceSpec
}

// 16 种精调智能体颜料色值（与 mascot 16 色盘单一事实源对齐，去荧光感且浅/深双主题通透耐看）。
var avatarColorHexMap = map[AvatarColor]string{
	"blue":   "#2d6ff7",
	"green":  "#19975a",
	"pink":   "#d93884",
	"teal":   "#0f948e",
	"violet": "#7c52ec",
	"brown":  "#7a5338",
	"orange": "#e5781c",
	"red":    "#dc4444",
	"yellow": "#cf8f14",
	"indigo": "#4e56e5",
	"lime":   "#5c9c24",
	"sky":    "#1b8fd8",
	"rose":   "#e05176",
	"mint":   "#1ca374",
	"coral":  "#e65f40",
	"plum":   "#9c43b8",
}

// AvatarColorHex 返回指定形象颜色的十六进制颜料色值；未知色值回退为 blue。
func AvatarColorHex(color AvatarColor) string {
	if hex, ok := avatarColorHexMap[color]; ok {
		return hex
	}
	return avatarColorHexMap["blue"]
}

// AvatarColorUI 返回指定形象颜色对应的 MyGo ui.Color；未知色值回退为 blue。
func AvatarColorUI(color AvatarColor) style.Color {
	return style.Hex(AvatarColorHex(color))
}

var avatarShapeArtTable = buildAvatarShapeArtTable()

func buildAvatarShapeArtTable() map[AvatarShape]avatarShapeArt {
	return map[AvatarShape]avatarShapeArt{
		"circle": {
			d:    avatarCirclePath(50, 50, 40),
			face: avatarFaceSpec{x: 56, y: 43, gap: 15.5, scale: 1},
		},
		"drop": {
			d:         "M50 8C57 21 80 39 80 61A30 30 0 0 1 20 61C20 39 43 21 50 8Z",
			transform: "rotate(-16 50 58)",
			face:      avatarFaceSpec{x: 53, y: 58, gap: 14.5, scale: 0.95},
		},
		"squircle": {
			d:    "M50 12C80 12 88 20 88 50S80 88 50 88 12 80 12 50 20 12 50 12Z",
			face: avatarFaceSpec{x: 56, y: 44, gap: 15.5, scale: 1},
		},
		"blob": {
			d:    "M19 41C17 25 31 13 47 15C57 16 62 21 72 19C86 17 94 31 90 47C87 59 92 70 84 80C74 92 52 90 38 86C22 82 11 72 13 58C14 50 20 48 19 41Z",
			face: avatarFaceSpec{x: 58, y: 46, gap: 15.5, scale: 1},
		},
		"cloud": {
			d: strings.Join([]string{
				avatarCirclePath(29, 62, 16),
				avatarCirclePath(46, 45, 21),
				avatarCirclePath(66, 48, 16),
				avatarCirclePath(76, 63, 15),
				avatarRoundRectPath(26, 56, 52, 22, 11),
			}, ""),
			face: avatarFaceSpec{x: 54, y: 58, gap: 14.5, scale: 0.95},
		},
		"pill": {
			d:    avatarRoundRectPath(11, 30, 78, 42, 21),
			face: avatarFaceSpec{x: 57, y: 47, gap: 14.5, scale: 0.92},
		},
		"triangle": {
			d: avatarRoundedPolygonPath([][2]float64{
				{50, 12},
				{90, 84},
				{10, 84},
			}, 11),
			face: avatarFaceSpec{x: 53, y: 63, gap: 13.5, scale: 0.88},
		},
		"flower": {
			d:    avatarScallopedPath(5, 25, 19, 27),
			face: avatarFaceSpec{x: 55, y: 49, gap: 14.5, scale: 0.95},
		},
		"hexagon": {
			d:    avatarRoundedPolygonPath(avatarRingPoints(6, func(int) float64 { return 41 }, 50, 50), 10),
			face: avatarFaceSpec{x: 56, y: 46, gap: 15.5, scale: 1},
		},
		"ghost": {
			d: "M17 50C17 29 32 14 50 14C68 14 83 29 83 50V80C83 87 77 89 73 85L70 82C67 79 63 79 60 82L57 85C53 89 47 89 43 85" +
				"L40 82C37 79 33 79 30 82L27 85C23 89 17 87 17 80Z",
			face: avatarFaceSpec{x: 56, y: 45, gap: 15.5, scale: 1},
		},
		"star": {
			d: avatarRoundedPolygonPath(avatarRingPoints(10, func(idx int) float64 {
				if idx%2 == 0 {
					return 45
				}
				return 24
			}, 50, 53), 5),
			face: avatarFaceSpec{x: 53, y: 55, gap: 12.5, scale: 0.8},
		},
		"bean": {
			d:    "M13 53C13 33 27 22 42 25C51 27 55 32 63 30C77 26 89 36 89 53C89 73 72 84 51 84C30 84 13 73 13 53Z",
			face: avatarFaceSpec{x: 57, y: 55, gap: 15.5, scale: 1},
		},
		"arch": {
			d:    "M16 48A34 34 0 0 1 84 48V78Q84 86 76 86H24Q16 86 16 78Z",
			face: avatarFaceSpec{x: 56, y: 48, gap: 15.5, scale: 1},
		},
		"diamond": {
			d: avatarRoundedPolygonPath([][2]float64{
				{50, 7},
				{93, 50},
				{50, 93},
				{7, 50},
			}, 13),
			face: avatarFaceSpec{x: 54, y: 47, gap: 14.5, scale: 0.95},
		},
		"heart": {
			d:    "M50 87C43 81 11 61 11 37C11 23 21 13 34 13C42 13 47 17 50 23C53 17 58 13 66 13C79 13 89 23 89 37C89 61 57 81 50 87Z",
			face: avatarFaceSpec{x: 53, y: 43, gap: 15.5, scale: 0.95},
		},
		"burst": {
			d:    avatarScallopedPath(12, 36, 9.5, 37),
			face: avatarFaceSpec{x: 56, y: 46, gap: 14.5, scale: 0.95},
		},
	}
}

func avatarNum(v float64) string {
	rounded := math.Round(v*100) / 100
	if rounded == 0 {
		rounded = 0
	}
	return strconv.FormatFloat(rounded, 'f', -1, 64)
}

func avatarCirclePath(cx, cy, r float64) string {
	return fmt.Sprintf("M%s %sa%s %s 0 1 1 %s 0a%s %s 0 1 1 %s 0Z",
		avatarNum(cx-r), avatarNum(cy),
		avatarNum(r), avatarNum(r), avatarNum(2*r),
		avatarNum(r), avatarNum(r), avatarNum(-2*r),
	)
}

func avatarRoundRectPath(x, y, w, h, r float64) string {
	return fmt.Sprintf(
		"M%s %sH%sA%s %s 0 0 1 %s %sV%sA%s %s 0 0 1 %s %sH%sA%s %s 0 0 1 %s %sV%sA%s %s 0 0 1 %s %sZ",
		avatarNum(x+r), avatarNum(y),
		avatarNum(x+w-r), avatarNum(r), avatarNum(r), avatarNum(x+w), avatarNum(y+r),
		avatarNum(y+h-r), avatarNum(r), avatarNum(r), avatarNum(x+w-r), avatarNum(y+h),
		avatarNum(x+r), avatarNum(r), avatarNum(r), avatarNum(x), avatarNum(y+h-r),
		avatarNum(y+r), avatarNum(r), avatarNum(r), avatarNum(x+r), avatarNum(y),
	)
}

func avatarRoundedPolygonPath(points [][2]float64, radius float64) string {
	toward := func(c, t [2]float64) string {
		length := math.Hypot(t[0]-c[0], t[1]-c[1])
		reach := math.Min(radius, length/2) / length
		return avatarNum(c[0]+(t[0]-c[0])*reach) + " " + avatarNum(c[1]+(t[1]-c[1])*reach)
	}
	var b strings.Builder
	n := len(points)
	for i, pt := range points {
		prev := points[(i-1+n)%n]
		next := points[(i+1)%n]
		if i == 0 {
			b.WriteByte('M')
		} else {
			b.WriteByte('L')
		}
		b.WriteString(toward(pt, prev))
		b.WriteByte('Q')
		b.WriteString(avatarNum(pt[0]))
		b.WriteByte(' ')
		b.WriteString(avatarNum(pt[1]))
		b.WriteByte(' ')
		b.WriteString(toward(pt, next))
	}
	b.WriteByte('Z')
	return b.String()
}

func avatarRingPoints(count int, radius func(int) float64, cx, cy float64) [][2]float64 {
	pts := make([][2]float64, count)
	for i := 0; i < count; i++ {
		angle := -math.Pi/2 + float64(i)*2*math.Pi/float64(count)
		r := radius(i)
		pts[i] = [2]float64{cx + r*math.Cos(angle), cy + r*math.Sin(angle)}
	}
	return pts
}

func avatarScallopedPath(count int, orbit, petal, core float64) string {
	var b strings.Builder
	b.WriteString(avatarCirclePath(50, 50, core))
	for _, pt := range avatarRingPoints(count, func(int) float64 { return orbit }, 50, 50) {
		b.WriteString(avatarCirclePath(pt[0], pt[1], petal))
	}
	return b.String()
}

func avatarEyeMarkup(mood AvatarMood) string {
	switch mood {
	case AvatarMoodDone:
		return `<path d="M-5 2.6Q0 -5.2 5 2.6" fill="none" stroke="` + avatarEyeHex + `" stroke-width="3.4" stroke-linecap="round"/>`
	case AvatarMoodFailed:
		return `<path d="M-3.8 -3.8L3.8 3.8M3.8 -3.8L-3.8 3.8" fill="none" stroke="` + avatarEyeHex + `" stroke-width="3.1" stroke-linecap="round"/>`
	case AvatarMoodStopped:
		return `<path d="M-4.6 -0.6Q0 3 4.6 -0.6" fill="none" stroke="` + avatarEyeHex + `" stroke-width="3.1" stroke-linecap="round"/>`
	case AvatarMoodWaiting:
		return `<rect x="-3.8" y="-2.4" width="7.6" height="4.8" rx="2.4" fill="` + avatarEyeHex + `"/>`
	default:
		return `<rect x="-3.6" y="-7.4" width="7.2" height="14.8" rx="3.6" fill="` + avatarEyeHex + `"/>`
	}
}

// desaturateHex 按 Rec.709 亮度对 #rrggbb 颜料做去饱和插值（对齐 Electron stopped 态 filter: saturate(0.25)）。
func desaturateHex(hex string, sat float64) string {
	s := strings.TrimPrefix(strings.TrimSpace(hex), "#")
	if len(s) != 6 {
		return hex
	}
	r, errR := strconv.ParseUint(s[0:2], 16, 8)
	g, errG := strconv.ParseUint(s[2:4], 16, 8)
	b, errB := strconv.ParseUint(s[4:6], 16, 8)
	if errR != nil || errG != nil || errB != nil {
		return hex
	}
	rf, gf, bf := float64(r), float64(g), float64(b)
	lum := 0.2126*rf + 0.7152*gf + 0.0722*bf
	clamp := func(v float64) uint8 {
		if v < 0 {
			return 0
		}
		if v > 255 {
			return 255
		}
		return uint8(math.Round(v))
	}
	return fmt.Sprintf("#%02x%02x%02x",
		clamp(lum+(rf-lum)*sat),
		clamp(lum+(gf-lum)*sat),
		clamp(lum+(bf-lum)*sat),
	)
}

func buildAgentAvatarSVGBytes(shape AvatarShape, color AvatarColor, mood AvatarMood, boost float64) []byte {
	art, ok := avatarShapeArtTable[shape]
	if !ok {
		switch shape {
		case "cube", "pixel":
			art = avatarShapeArtTable["squircle"]
		default:
			art = avatarShapeArtTable["circle"]
		}
	}
	fill := AvatarColorHex(color)
	if mood == AvatarMoodStopped {
		fill = desaturateHex(fill, 0.25)
	}
	gap := art.face.gap * (1 + (boost-1)*0.6)
	scale := art.face.scale * boost
	eyeMarkup := avatarEyeMarkup(mood)

	var b strings.Builder
	b.Grow(640)
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100">`)
	b.WriteString(`<path d="`)
	b.WriteString(art.d)
	b.WriteString(`" fill="`)
	b.WriteString(fill)
	b.WriteByte('"')
	if art.transform != "" {
		b.WriteString(` transform="`)
		b.WriteString(art.transform)
		b.WriteByte('"')
	}
	b.WriteString(`/>`)
	for _, ex := range [2]float64{art.face.x - gap/2, art.face.x + gap/2} {
		b.WriteString(`<g transform="translate(`)
		b.WriteString(avatarNum(ex))
		b.WriteByte(' ')
		b.WriteString(avatarNum(art.face.y))
		b.WriteString(`) rotate(10) scale(`)
		b.WriteString(avatarNum(scale))
		b.WriteString(`)">`)
		b.WriteString(eyeMarkup)
		b.WriteString(`</g>`)
	}
	b.WriteString(`</svg>`)
	return []byte(b.String())
}
