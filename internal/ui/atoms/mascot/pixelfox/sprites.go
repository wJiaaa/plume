// sprites.go 定义像素狐狸的调色板、逐格手绘部位图、小道具、蝴蝶与拱光常量。

package pixelfox

import (
	"image/color"

	"github.com/egoist/mygo/style"
)

const (
	// GridWidth 是像素狐狸逻辑格子画布宽度。
	GridWidth = 84
	// GridHeight 是像素狐狸逻辑格子画布高度。
	GridHeight = 76
	// GridCenterX 是像素狐狸逻辑格子水平中心列。
	GridCenterX = 42
	// GridGroundY 是像素狐狸脚底所踩的逻辑格子地面行。
	GridGroundY = 64
	// RefCellSize 是样片 home.js 原始设计所用的基准格宽（pt），用于全尺度比例换算与样片回归比对。
	RefCellSize = 2.25
	// DefaultCellSize 是正式版首页中每像素格对应的默认逻辑尺寸（pt，2x 屏下正好 3 物理像素）。
	DefaultCellSize = 1.5
	// SitLeftCells 是平时静坐与常规张望状态向左最大外伸格数。
	SitLeftCells = 14
	// RunLeftCells 是侧身奔跑/扑蝶等动作向左最大外伸格数。
	RunLeftCells = 28
	// TailRightCells 是默认坐姿下尾巴最右缘距座位中心的格数。
	TailRightCells = 18
	// SittingHeightCells 是默认坐姿从脚底到耳尖占用的逻辑格数（竖耳时为 31 格）。
	SittingHeightCells = 29
	// DefaultTailMarginRight 是默认坐姿尾巴右缘距输入框右边缘的逻辑间距（pt）。
	DefaultTailMarginRight = 44.0
	// DefaultSeatOffsetFromRight 是默认座位中心距输入框右边缘的逻辑距离（pt）。
	DefaultSeatOffsetFromRight = DefaultTailMarginRight + TailRightCells*DefaultCellSize
)

type earSprite struct {
	ox   int
	oy   int
	rows []string
}

type bodySprite struct {
	bx   int
	rows []string
	dx   int
	dy   int
}

type armSprite struct {
	x    int
	y    int
	rows []string
}

var paletteRGBA = map[byte]color.RGBA{
	'K': {R: 0xD2, G: 0x54, B: 0x1B, A: 0xFF},
	'O': {R: 0xF6, G: 0x89, B: 0x3B, A: 0xFF},
	'D': {R: 0xE6, G: 0x6F, B: 0x28, A: 0xFF},
	'W': {R: 0xFF, G: 0xF1, B: 0xDD, A: 0xFF},
	'C': {R: 0xF4, G: 0xD0, B: 0xA6, A: 0xFF},
	'P': {R: 0xFF, G: 0xA3, B: 0x9B, A: 0xFF},
	'E': {R: 0x36, G: 0x20, B: 0x1F, A: 0xFF},
	'H': {R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF},
	'M': {R: 0xA8, G: 0x38, B: 0x2C, A: 0xFF},
	'T': {R: 0xFF, G: 0x8D, B: 0x88, A: 0xFF},
	'R': {R: 0xE8, G: 0x38, B: 0x4F, A: 0xFF},
	'G': {R: 0xC5, G: 0xCB, B: 0xDA, A: 0xFF},
	'g': {R: 0x8E, G: 0x97, B: 0xAD, A: 0xFF},
	'L': {R: 0xEE, G: 0xF1, B: 0xF8, A: 0xFF},
	'b': {R: 0x5B, G: 0x8D, B: 0xEF, A: 0xFF},
	'y': {R: 0xFF, G: 0xC0, B: 0x44, A: 0xFF},
	'n': {R: 0x57, G: 0xC0, B: 0x8A, A: 0xFF},
	'r': {R: 0xE8, G: 0x38, B: 0x4F, A: 0xFF},
	'o': {R: 0xF6, G: 0x89, B: 0x3B, A: 0xFF},
}

var (
	colorFlyOutline = color.RGBA{R: 0x4A, G: 0x4F, B: 0x66, A: 0xFF}
	colorDustLight  = color.RGBA{R: 0xC9, G: 0xCD, B: 0xD9, A: 0xFF}
	colorDustDark   = color.RGBA{R: 0x6A, G: 0x6F, B: 0x85, A: 0xFF}
)

// cheerArchColors 是夸奖时身后那圈拱光的色阶，从外到内渐淡；半透明，深浅主题下都不盖过狐狸本身。
var cheerArchColors = [4]color.RGBA{
	{R: 0xFF, G: 0xA2, B: 0x4F, A: 0xB8},
	{R: 0xFF, G: 0xAE, B: 0x62, A: 0x82},
	{R: 0xFF, G: 0xBC, B: 0x78, A: 0x50},
	{R: 0xFF, G: 0xCC, B: 0x92, A: 0x26},
}

// bayerMatrix 是 4×4 有序抖动阈值，供拱光淡出使用。
var bayerMatrix = [16]float64{
	0.5 / 16, 8.5 / 16, 2.5 / 16, 10.5 / 16,
	12.5 / 16, 4.5 / 16, 14.5 / 16, 6.5 / 16,
	3.5 / 16, 11.5 / 16, 1.5 / 16, 9.5 / 16,
	15.5 / 16, 7.5 / 16, 13.5 / 16, 5.5 / 16,
}

func rgbaToStyleColor(c color.RGBA) style.Color {
	return style.RGBA(c.R, c.G, c.B, float32(c.A)/255.0)
}

func mirrorRows(rows []string) []string {
	out := make([]string, len(rows))
	for j, row := range rows {
		b := []byte(row)
		for i, k := 0, len(b)-1; i < k; i, k = i+1, k-1 {
			b[i], b[k] = b[k], b[i]
		}
		out[j] = string(b)
	}
	return out
}

func leanRows(rows []string, split int) []string {
	out := make([]string, len(rows))
	for j, row := range rows {
		if j < split {
			out[j] = row + "."
		} else {
			out[j] = "." + row
		}
	}
	return out
}

var skullRows = []string{
	"..........KKKKKK..........",
	".......KKKOOOOOOKKK.......",
	".....KKOOOOOOOOOOOOKK.....",
	"....KOOOOOOOOOOOOOOOOK....",
	"...KOOOOOOOOOOOOOOOOOOK...",
	"...KOOOOOOOOOOOOOOOOOOK...",
	"...KOOOOOOOOOOOOOOOOOOK...",
	"..KOOOOOOOOOOOOOOOOOOOOK..",
	"..KOOOOOOOOOOOOOOOOOOOOK..",
	"..KOOOOOOOOOOOOOOOOOOOOK..",
	".KOOOOOOOOOOOOOOOOOOOOOOK.",
	".KOOOOOOOOOOOOOOOOOOOOOOK.",
	"KOOOOOOOOOOOOOOOOOOOOOOOOK",
	"KOOOOOOOOOOOOOOOOOOOOOOOOK",
	".KOOOOOOOOOOOOOOOOOOOOOOK.",
	"..KOOOOOOOOOOOOOOOOOOOOK..",
	"...KOOOOOOOOOOOOOOOOOOK...",
	"....KKCOOOOOOOOOOOOCKK....",
	"......KKKCCCCCCCCKKK......",
}

var earSprites = map[string]earSprite{
	"up": {
		ox: 2, oy: 0,
		rows: []string{
			".KK.....",
			"KOOK....",
			"KOOOK...",
			"KOPOOK..",
			"KOPPOOKK",
			"KOPPPOOO",
			"KOPPPOOO",
			".KOPPOOO",
		},
	},
	"perk": {
		ox: 2, oy: -2,
		rows: []string{
			".KK.....",
			"KOOK....",
			"KOOK....",
			"KOPOK...",
			"KOPOOK..",
			"KOPPOOKK",
			"KOPPOOKK",
			"KOPPPOOO",
			"KOPPPOOO",
			".KOPPOOO",
		},
	},
	"out": {
		ox: 0, oy: 1,
		rows: []string{
			".KKK......",
			".KOOKK....",
			".KOPOOK...",
			"..KOPPOKK.",
			"..KOPPPOOO",
			"..KOPPPOOO",
			"...KOPPOOO",
		},
	},
	"half": {
		ox: 0, oy: 3,
		rows: []string{
			".KKKK.....",
			"KOOOOKK...",
			"KOPPOOOKK.",
			".KOPPPOOOO",
			"..KOPPPOOO",
			"...KOOOOOO",
		},
	},
	"down": {
		ox: -3, oy: 7,
		rows: []string{
			"....KKKKK..",
			"..KKOOOOOOO",
			".KOOPPPOOOO",
			"KOPPPPOOOOO",
			"KOOOOKKOOOO",
			".KKKK..OOOO",
		},
	},
}

var eyeSprites = map[string][]string{
	"open":   {".EE.", "EHEE", "EEEE", "EEEE", ".EE."},
	"far":    {".E.", "HEE", "EEE", "EEE", ".E."},
	"wide":   {".EEE.", "EHHEE", "EHHEE", "EEEEE", "EEEEE", ".EEE."},
	"blink":  {"E..E", ".EE.", "...."},
	"half":   {"EEEE", "EHEE", ".EE."},
	"happy":  {".EEE.", "E...E", ".....", "....."},
	"sleep":  {"E...E", ".EEE.", "....."},
	"squint": {"EE..", "..EE", "EE..", "...."},
	"x":      {"E..E", ".EE.", ".EE.", "E..E"},
	"heart":  {"RR.RR", "RHRRR", "RRRRR", ".RRR.", "..R.."},
	"star":   {"..y..", ".yyy.", "yyyyy", ".yyy.", ".y.y."},
}

var mouthSprites = [][]string{
	{"K..K", ".KK."},
	{"KKKK", "KTTK", ".KK."},
	{".KK.", "KMMK", "KTTK", ".KK."},
	{"...K", ".KK."},
	{".KK.", "K..K"},
	{"K..K", ".KK.", ".TT."},
	{".KK.", ".KK."},
	{".KK."},
}

var stepLRows = []string{
	"...KOOCCCCCCOOK..",
	"...KOOWWWWWWOOK..",
	"...KOOWWWWWWOOK..",
	"..KOOOWWWWWWOOK..",
	".KOOOOOWWWWOOOK..",
	"KOOOOOOOOOOOOOK..",
	"KOOOKKKKKKOOOOK..",
	".KKK.....KOOOK...",
	".........KKKKK...",
}

var bodySprites = map[string]bodySprite{
	"sit": {
		bx: -8, dx: 0, dy: 0,
		rows: []string{
			"..KOOCCCCCCOOK..",
			"..KOOWWWWWWOOK..",
			"..KOOOWWWWOOOK..",
			".KOOOOWWWWOOOOK.",
			".KOODOWWWWODOOK.",
			"KOOODOOWWOODOOOK",
			"KOOKOOOKKOOOKOOK",
			".KKKKKKKKKKKKKK.",
		},
	},
	"crouch": {
		bx: -9, dx: 0, dy: 2,
		rows: []string{
			"..KOOOWWWWWWOOOK..",
			".KOOOOWWWWWWOOOOK.",
			"KOOODOOWWWWOODOOOK",
			"KOOODOOOWWOOODOOOK",
			"KOOKOOOKKKKOOOKOOK",
			".KKKKKKKKKKKKKKKK.",
		},
	},
	"tall": {
		bx: -7, dx: 0, dy: -3,
		rows: []string{
			".KOOCCCCCCOOK.",
			".KOOWWWWWWOOK.",
			".KOOWWWWWWOOK.",
			".KOOWWWWWWOOK.",
			".KOOOWWWWOOOK.",
			".KOOOWWWWOOOK.",
			"KOOOOWWWWOOOOK",
			"KOODOOWWOODOOK",
			"KOODOOOOOODOOK",
			"KOOKOOKKOOKOOK",
			".KKKKKKKKKKKK.",
		},
	},
	"stand": {
		bx: -7, dx: 0, dy: -1,
		rows: []string{
			".KOOCCCCCCOOK.",
			".KOOWWWWWWOOK.",
			".KOOWWWWWWOOK.",
			".KOOWWWWWWOOK.",
			".KOOOWWWWOOOK.",
			".KOOOOOOOOOOK.",
			".KOOOOKKOOOOK.",
			".KOOOK..KOOOK.",
			".KKKKK..KKKKK.",
		},
	},
	"stepL": {bx: -9, dx: -1, dy: -1, rows: stepLRows},
	"stepR": {bx: -8, dx: 1, dy: -1, rows: mirrorRows(stepLRows)},
	"air": {
		bx: -9, dx: 0, dy: -2,
		rows: []string{
			"...KOOCCCCCCOOK...",
			"...KOOWWWWWWOOK...",
			"...KOOWWWWWWOOK...",
			"...KOOWWWWWWOOK...",
			"...KOOOWWWWOOOK...",
			"...KOOOOOOOOOOK...",
			"...KOOOKKKKOOOK...",
			"...KOOOK..KOOOK...",
			"....KOOK..KOOK....",
			".....KK....KK.....",
		},
	},
	"split": {
		bx: -9, dx: 0, dy: -1,
		rows: []string{
			"...KOOCCCCCCOOK...",
			"...KOOWWWWWWOOK...",
			"...KOOWWWWWWOOK...",
			"..KOOOWWWWWWOOOK..",
			".KOOOOOWWWWOOOOOK.",
			"KOOOOOOOOOOOOOOOOK",
			"KOOOOKKKKKKKKOOOOK",
			"KOOOK........KOOOK",
			".KKK..........KKK.",
		},
	},
	"back": {
		bx: -8, dx: 0, dy: 0,
		rows: []string{
			"..KOOOOOOOOOOK..",
			"..KOOOOOOOOOOK..",
			"..KOOOOOOOOOOK..",
			".KOOOOOOOOOOOOK.",
			".KOOOOOOOOOOOOK.",
			"KOOOOOOOOOOOOOOK",
			"KOOOOOOOOOOOOOOK",
			".KKKKKKKKKKKKKK.",
		},
	},
}

var torsoRows = []string{
	"...KKKKKKKKK...",
	"OOOOOOOOOOOOKK.",
	"OOOOOOOOOOOOOOK",
	"OOOOOOOOOOOOOOK",
	"OOOOOOOOOOOOOOK",
	"OOOOOOOOOOOOOOK",
	"OOOOOOOOOOOOOOK",
	"WOOOOOOOOOOOOOK",
	"WWWWOOOOOOOOOK.",
	"CWWWWWWCOOOOOK.",
	"KKKKKKKKKKKKK..",
}

var ballRows = []string{
	"...KK............KK...",
	"..KOOKKKKKKKKKKKKOOK..",
	"..KOPKOOOOOOOOOOKPOK..",
	"..KKOOOOOOOOOOOOOOKK..",
	"..KOOOOOOOOOOOOOOOOK..",
	".KOOOOOOOOOOOOOOOOOOK.",
	".KOOOEEEOOOOOOEEEOOOK.",
	"KOOOEOOOEOOOOEOOOEOOOK",
	"KOOOOOOOOWWWWOOOOOOOOK",
	"KOOWWWWWWWEEWWWWWWWOOK",
	"KWPPWWWWWWWWWWWWWWPPWK",
	"KWPPWWWWWKKKKWWWWWPPWK",
	"KKKKKKWWWWTTWWWWWWWWWK",
	"KWWWWOKKKKKKKKKKKKKKKK",
	"KWWWWWOOOOOOOOOOOOOOOK",
	".KWWWOOOOOOOOOOOOOOOK.",
	".KWWWWOOOOOOOOOOOOOOK.",
	"..KWWOOOOOOOOOOOOOOK..",
	"...KOOOOOOOOOOOOOOK...",
	"....KKOOOOOOOOOOKK....",
	"......KKKKKKKKKK......",
}

var loafRows = []string{
	"......KKKKKKKKK.....",
	"...KKKOOOOOOOOOKK...",
	"..KOOOOOOOOOOOOOOK..",
	".KOOOOOOOOOOOOOOOOK.",
	"KOOOOOOOOOOOOOOOOOOK",
	"KOOOOOOOOOOOOOOOOOOK",
	"KOOOOOOOOOOOOOOOOOOK",
	"KOOOOOOOOOOOOOOOOODK",
	"KOOOOOOOOOOOOOOOOODK",
	"KOOOOOOOOOOOOOOOODDK",
	"KOOOOOOOOOOOOOOODDDK",
	".KKKKKKKKKKKKKKKKKK.",
}

var bowHindLegRows = []string{
	".OOOOOK",
	".OOOOOK",
	".DOOOOK",
	".KOOOOK",
	".KOOOK.",
	".KOOOK.",
	"KOOOOK.",
	"KOKOOK.",
	"KKKKKK.",
}

var bowForePawRows = []string{
	"KKKKKKKKKKKKK",
	"KOOOOOOOOOOOO",
	"KOKOOOOOOOOOO",
	".KKKKKKKKKKKK",
}

var legFRows = []string{
	"...KOOOK",
	"..KOOOK.",
	".KOOOK..",
	"KOOOK...",
	"KKKK....",
}

var legSprites = map[string][]string{
	"v": {
		"KOOOK",
		"KOOOK",
		"KOOOK",
		"KOOOK",
		"KKKKK",
	},
	"f": legFRows,
	"b": mirrorRows(legFRows),
	"u": {
		"KOOOK",
		"KOOOK",
		".KKK.",
		".....",
		".....",
	},
}

var tailRows = []string{
	".........KKK",
	".......KKWWK",
	".....KKWWWK.",
	"....KWWWWWK.",
	"....KWWWWWWK",
	"....KWWWWWWK",
	"....KWWOWWWK",
	"....KOWOOWOK",
	"....KOOOOOOK",
	"...KOOOOOOOK",
	"..KOOOOOOODK",
	".KOOOOOOODK.",
	"KOOOOOOOODK.",
	"OOOOOOOODK..",
	"OOOOOODDK...",
	"KKKKKKKK....",
}

var tailFlowRows = []string{
	".....KKKKKKKK.....",
	"..KKKOOOOOOWWKKK..",
	"OOOOOOOOOOWWWWWWK.",
	"OOOOOOOOOOOWWWWWWK",
	"OOOOOOOOOOWWWWWWK.",
	"OODOOOOOOOOWWWKK..",
	"KKDDDOOOOOWWKK....",
	"..KKKKKKKKKK......",
}

var tailCurlRows = []string{
	".......KKKKKKKKKKK......",
	"...KKKKWOOOOOOOOOOKKK...",
	".KKWWWWWWOOOOOOOOOOOOKK.",
	"KWWWWWWWOOOOOOOOOOOOOOOK",
	".KCWWWWWWWOOOOOOOOOODDK.",
	"..KKKKKKKKKKKKKKKKKKKK..",
}

var fistRows = []string{
	".KKKK.",
	"KOOOOK",
	"KOOOOK",
	"KOKOOK",
	".KKKK.",
}

var waveRows = []string{
	".KKKKK.....",
	"KOOOOOK....",
	"KOPOPOK....",
	"KOOOOOK....",
	"KOPPPOOK...",
	"KOOPOOOOK..",
	".KOOOOOOOK.",
	"..KKOOOOOO.",
	"....KKOOOO.",
}

var cheerRows = []string{
	".KKKKK......",
	"KOOOOOK.....",
	"KOPOPOK.....",
	"KOOOOOK.....",
	"KOPPPOK.....",
	"KOOPOOOK....",
	".KOOOOOK....",
	".KOOOOOOK...",
	"..KOOOOOOK..",
	"...KOOOOOO..",
	"....KKOOOO..",
}

var outRows = []string{
	".KKKKK...",
	"KOOOOOOOO",
	"KOOOOOOOO",
	"KOOOOOOOO",
	".KKKKKKO.",
}

var hipRows = []string{
	"...KK",
	"..KOO",
	".KOOO",
	"KOOOO",
	"KOOOO",
	".KKOO",
	"...KK",
}

var armSprites = map[string]armSprite{
	"up":    {x: -17, y: -14, rows: waveRows},
	"up2":   {x: -18, y: -14, rows: leanRows(waveRows, 5)},
	"high":  {x: -17, y: -20, rows: cheerRows},
	"high2": {x: -18, y: -21, rows: leanRows(cheerRows, 6)},
	"mouth": {x: -6, y: -10, rows: fistRows},
	"chin":  {x: -8, y: -8, rows: fistRows},
	"out":   {x: -14, y: -8, rows: outRows},
	"hip":   {x: -11, y: -7, rows: hipRows},
	"type":  {x: -9, y: -4, rows: fistRows},
	"type2": {x: -9, y: -3, rows: fistRows},
}

var laptopRows = []string{
	".gggggggggggggggggg.",
	"gLGGGGGGGGGGGGGGGGGg",
	"gGGGGGGGGGGGGGGGGGGg",
	"gGGGGGGGGLLGGGGGGGGg",
	"gGGGGGGGLLLLGGGGGGGg",
	"gGGGGGGGLLLGGGGGGGGg",
	"gGGGGGGGLGGGGGGGGGGg",
	"gGGGGGGGGGGGGGGGGGGg",
	"gggggggggggggggggggg",
}

var glyphSprites = map[string][]string{
	"heart": {".xx.xx.", "xxxxxxx", "xxxxxxx", ".xxxxx.", "..xxx..", "...x..."},
	"star":  {"...x...", "...x...", "..xxx..", "xxxxxxx", "..xxx..", "...x...", "...x..."},
	"note":  {"..xxxx", "..x..x", "..x..x", "..x..x", "xxx.xx", "xx..xx"},
	"!":     {"xxx", "xxx", "xxx", ".x.", "...", ".x.", ".x."},
	"?":     {".xxx.", "xx.xx", "...xx", "..xx.", "..x..", ".....", "..x.."},
	"z":     {"xxxxx", "...x.", "..x..", ".x...", "xxxxx"},
	"bulb":  {"..xxx..", ".xxxxx.", ".xxxxx.", ".xxxxx.", "..xxx..", ".......", "..xxx.."},
	"c1":    {"xxxxx...."},
	"c2":    {"xxx.xxxxx"},
	"c3":    {"x.xxxx..."},
	"pic":   {"xxxxxxx", "x....xx", "x..x..x", "x.xxx.x", "xxxxxxx"},
	"dot":   {"xx", "xx"},
}

var butterflySprites = [2][]string{
	{"bb...bb", "bLb.bLb", ".bbKbb.", "..bKb..", ".bbKbb."},
	{"..b.b..", "..bKb..", "..bKb..", "...K...", "..bKb.."},
}
