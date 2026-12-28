// render.go 实现像素狐狸、小道具、蝴蝶与拱光的物理像素整数格绘制及 MyGo 原生视图封装。

package pixelfox

import (
	"image"
	"image/color"
	"math"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func cellPhysPx(cellSize, scale float64) int {
	if scale <= 0 {
		scale = 1
	}
	z := jsRound(cellSize * scale)
	if z < 1 {
		return 1
	}
	return z
}

// EffectiveCellSize 返回给定逻辑格宽与渲染缩放比下，单格在逻辑坐标系中实际绘制占用的宽度。
func EffectiveCellSize(cellSize, scale float64) float64 {
	if cellSize <= 0 {
		cellSize = DefaultCellSize
	}
	if scale <= 0 {
		scale = 1
	}
	return float64(cellPhysPx(cellSize, scale)) / scale
}

type rectFiller func(px, py, pw, ph int, col color.RGBA)

// Draw 使用 MyGo Painter 将像素狐狸、身后拱光、粒子与蝴蝶按物理像素整数格绘入画布。
// originX/originY 是狐狸默认座位中心落在地面线上的逻辑坐标（对应 home.js 中的 SEAT, COMP.y）。
func Draw(p *ui.Painter, c *Controller, originX, originY, cellSize, scale float32, dark bool) {
	if p == nil || c == nil {
		return
	}
	sc := float64(scale)
	if sc <= 0 {
		sc = float64(p.Scale())
		if sc <= 0 {
			sc = 1
		}
	}
	cell := float64(cellSize)
	if cell <= 0 {
		cell = c.layout.CellSize
	}
	fill := func(px, py, pw, ph int, col color.RGBA) {
		if pw <= 0 || ph <= 0 || col.A == 0 {
			return
		}
		p.Fill(ui.Rect{
			X: float32(px) / float32(sc),
			Y: float32(py) / float32(sc),
			W: float32(pw) / float32(sc),
			H: float32(ph) / float32(sc),
		}, rgbaToStyleColor(col), 0)
	}
	renderScene(fill, c, float64(originX), float64(originY), cell, sc, dark)
}

// RenderRGBA 将控制器当前帧按物理像素整数格光栅化为离屏 RGBA 图像。
func RenderRGBA(c *Controller, width, height int, originX, originY, cellSize, scale float64, dark bool, bg color.RGBA) *image.RGBA {
	if scale <= 0 {
		scale = 1
	}
	if cellSize <= 0 {
		cellSize = DefaultCellSize
	}
	imgW := jsRound(float64(width) * scale)
	imgH := jsRound(float64(height) * scale)
	if imgW < 1 {
		imgW = 1
	}
	if imgH < 1 {
		imgH = 1
	}
	img := image.NewRGBA(image.Rect(0, 0, imgW, imgH))
	fillSolidRGBA(img, bg)
	if c == nil {
		return img
	}
	renderScene(rgbaRectFiller(img), c, originX, originY, cellSize, scale, dark)
	return img
}

// RenderPoseRGBA 将单个静止姿态按物理像素整数格居中光栅化为离屏 RGBA 图像。
func RenderPoseRGBA(pose Pose, cellSize, scale float64, dark bool, bg color.RGBA) *image.RGBA {
	if scale <= 0 {
		scale = 1
	}
	if cellSize <= 0 {
		cellSize = DefaultCellSize
	}
	z := cellPhysPx(cellSize, scale)
	imgW := GridWidth * z
	imgH := GridHeight * z
	img := image.NewRGBA(image.Rect(0, 0, imgW, imgH))
	fillSolidRGBA(img, bg)

	g := NewGrid()
	g.Compose(pose)
	ox := float64(imgW) / (2.0 * scale)
	oy := float64(imgH-z*4) / scale
	drawGrid(rgbaRectFiller(img), g, ox, oy, 0, cellSize, scale, dark)
	return img
}

func renderScene(fill rectFiller, c *Controller, seatScreenX, seatScreenY, cell, scale float64, dark bool) {
	fx, fy, fh := c.Pos()
	seatX := c.layout.SeatX()
	ratio := cell / c.layout.CellSize
	if ratio <= 0 {
		ratio = 1
	}
	mapPoint := func(x, y float64) (float64, float64) {
		return seatScreenX + (x-seatX)*ratio, seatScreenY + (y-c.layout.CompY)*ratio
	}

	if active, u, fade := c.CheerArch(); active {
		drawCheerArch(fill, seatScreenX, seatScreenY+(fy-c.layout.CompY)*ratio, cell, scale, u, fade)
	}

	for _, pt := range c.parts {
		col := pt.Color
		if pt.Kind == "dot" {
			if dark {
				col = colorDustDark
			} else {
				col = colorDustLight
			}
		}
		if pt.Life > 0 && pt.Age/pt.Life > 0.75 {
			col.A = uint8(jsRound(float64(col.A) * 0.45))
		}
		mx, my := mapPoint(pt.X, pt.Y)
		drawGlyph(fill, pt.Kind, mx, my, cell, scale, col)
	}

	foxScreenX, foxScreenY := mapPoint(fx, fy)
	drawGrid(fill, c.Grid(), foxScreenX, foxScreenY, fh*ratio, cell, scale, dark)

	if bf := c.Butterfly(); bf.Active {
		bx, by := mapPoint(bf.X, bf.Y)
		drawButterfly(fill, bx, by, bf.Frame, cell, scale)
	}
}

func drawGrid(fill rectFiller, g *Grid, x, y, h, cell, scale float64, dark bool) {
	z := cellPhysPx(cell, scale)
	gx := jsRound(x * scale)
	g0 := jsRound(y * scale)
	gy := g0 - jsRound((h/cell)*float64(z))

	for row := 0; row < GridHeight; row++ {
		py := gy + (row-GridGroundY-1)*z
		if h < 0 && py+z > g0+1 {
			break
		}
		for col := 0; col < GridWidth; col++ {
			v := g.Cells[row*GridWidth+col]
			if v == 0 {
				continue
			}
			run := 1
			for col+run < GridWidth && g.Cells[row*GridWidth+col+run] == v {
				run++
			}
			c, ok := paletteRGBA[v]
			if v >= hatInkBase {
				c, ok = g.hat.color(v, dark)
			}
			if ok {
				fill(gx+(col-GridCenterX)*z, py, run*z, z, c)
			}
			col += run - 1
		}
	}
}

func drawGlyph(fill rectFiller, kind string, x, y, s, scale float64, col color.RGBA) {
	rows, ok := glyphSprites[kind]
	if !ok {
		return
	}
	z := cellPhysPx(s, scale)
	gx := jsRound(float64(jsRound(x/s)) * s * scale)
	gy := jsRound(float64(jsRound(y/s)) * s * scale)
	halfH := len(rows) >> 1
	for j, row := range rows {
		halfW := len(row) >> 1
		for i := 0; i < len(row); i++ {
			if row[i] == 'x' {
				fill(gx+(i-halfW)*z, gy+(j-halfH)*z, z, z, col)
			}
		}
	}
}

func drawButterfly(fill rectFiller, x, y float64, frame int, s, scale float64) {
	if frame < 0 || frame >= len(butterflySprites) {
		frame = 0
	}
	z := cellPhysPx(s, scale)
	gx := jsRound(float64(jsRound(x/s)) * s * scale)
	gy := jsRound(float64(jsRound(y/s)) * s * scale)
	for j, row := range butterflySprites[frame] {
		for i := 0; i < len(row); i++ {
			ch := row[i]
			if ch == '.' {
				continue
			}
			col := colorFlyOutline
			if ch != 'K' {
				col = paletteRGBA[ch]
			}
			fill(gx+(i-3)*z, gy+(j-2)*z, z, z, col)
		}
	}
}

func drawCheerArch(fill rectFiller, cx, cy, cell, scale, progress, fade float64) {
	z := cellPhysPx(cell, scale)
	gx := jsRound(cx * scale)
	gy := jsRound(cy * scale)
	for j := 0; j < 46; j++ {
		for i := -46; i < 46; i++ {
			d := math.Hypot(float64(i)+0.5, float64(j)+0.5)
			k := 45 - int(math.Floor(d))
			if k < 0 || k >= len(cheerArchColors) {
				continue
			}
			s := 1.0 - math.Atan2(float64(j)+0.5, float64(i)+0.5)/math.Pi
			if s < 1.0-progress {
				continue
			}
			if bayerMatrix[(i&3)+((j&3)<<2)] < fade {
				continue
			}
			fill(gx+i*z, gy-(j+1)*z, z, z, cheerArchColors[k])
		}
	}
}

func fillSolidRGBA(img *image.RGBA, bg color.RGBA) {
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			img.SetRGBA(x, y, bg)
		}
	}
}

func rgbaRectFiller(img *image.RGBA) rectFiller {
	b := img.Bounds()
	return func(px, py, pw, ph int, col color.RGBA) {
		if pw <= 0 || ph <= 0 || col.A == 0 {
			return
		}
		x0 := max(px, b.Min.X)
		y0 := max(py, b.Min.Y)
		x1 := min(px+pw, b.Max.X)
		y1 := min(py+ph, b.Max.Y)
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				if col.A == 0xFF {
					img.SetRGBA(x, y, col)
					continue
				}
				dst := img.RGBAAt(x, y)
				a := float64(col.A) / 255.0
				inv := 1.0 - a
				img.SetRGBA(x, y, color.RGBA{
					R: uint8(jsRound(float64(col.R)*a + float64(dst.R)*inv)),
					G: uint8(jsRound(float64(col.G)*a + float64(dst.G)*inv)),
					B: uint8(jsRound(float64(col.B)*a + float64(dst.B)*inv)),
					A: 0xFF,
				})
			}
		}
	}
}

// WidgetOptions 配置原生像素狐狸视图的尺寸、绘制锚点与主题。
type WidgetOptions struct {
	Width    float32
	Height   float32
	SeatX    float32
	SeatY    float32
	CellSize float32
	Dark     bool
}

// Widget 返回一个无布局侵入的 MyGo 原生绘制节点，用于在指定坐标叠画像素狐狸。
func Widget(c *Controller, opts WidgetOptions) ui.Element {
	el := ui.Box()
	if opts.Width > 0 {
		el.Style(style.Width(opts.Width))
	}
	if opts.Height > 0 {
		el.Style(style.Height(opts.Height))
	}
	el.Draw(func(p *ui.Painter, bounds ui.Rect) {
		if c == nil || bounds.W <= 0 || bounds.H <= 0 {
			return
		}
		cell := opts.CellSize
		if cell <= 0 {
			cell = float32(c.layout.CellSize)
		}
		Draw(p, c, bounds.X+opts.SeatX, bounds.Y+opts.SeatY, cell, p.Scale(), opts.Dark)
	})
	return el
}
