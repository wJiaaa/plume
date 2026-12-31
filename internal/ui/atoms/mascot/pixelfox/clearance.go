// clearance.go 负责动作空隙过滤、动作池查询及发送消息反应的安全降级。

package pixelfox

import (
	"math"
)

// seatActionCells 是坐在原位的小动作最大左伸格数。
const seatActionCells = 14

// IdlePoolNames 返回闲时动作池中全部去重动作名称（保持声明顺序）。
func IdlePoolNames() []string {
	seen := make(map[string]bool, len(idleActionPool))
	out := make([]string, 0, len(idleActionPool))
	for _, n := range idleActionPool {
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out
}

// ClickPoolNames 返回点击反应池中全部动作名称。
func ClickPoolNames() []string {
	out := make([]string, len(clickReactionPool))
	copy(out, clickReactionPool)
	return out
}

// ActionMaxLeftCells 返回指定动作（含道具与粒子）的最大左伸格数；未知动作返回 0。
func ActionMaxLeftCells(name string) int {
	if def, ok := actionTable[name]; ok {
		return def.maxLeftCells
	}
	return 0
}

// ActionNames 返回全部已注册动作名称列表。
func ActionNames() []string {
	return []string{
		"lookAround", "blep", "stretch", "scratch", "chase", "dance",
		"peek", "doze", "laugh", "shy", "pounce", "patrol", "sneeze",
		"earWiggle", "yawn", "nap", "tailWag", "winkHop",
		"startle", "dizzy", "greet", "praise", "error", "question",
		"code", "codeAlt", "long", "readScroll", "flip", "inspect",
	}
}

// ActionFitsClearance 判断指定动作在当前缩放与左侧空隙下是否不会向左侵入障碍物区域。
func (c *Controller) ActionFitsClearance(name string) bool {
	def, ok := actionTable[name]
	if !ok {
		return false
	}
	if c.layout.LeftClearance <= 0 {
		return true
	}
	eff := c.layout.EffectiveCellSize()
	return float64(def.maxLeftCells)*eff <= c.layout.LeftClearance
}

// SeatClearance 返回只够原地小动作的左侧空隙，填进 Layout.LeftClearance 后不会再走开或掏出大道具。
func SeatClearance(cellSize float64) float64 {
	return seatActionCells*cellSize + 0.5
}

func (c *Controller) pickFittingAction(pool []string, avoid string) (string, bool) {
	opts := make([]string, 0, len(pool))
	for _, n := range pool {
		if c.ActionFitsClearance(n) && n != avoid {
			opts = append(opts, n)
		}
	}
	if len(opts) == 0 {
		for _, n := range pool {
			if c.ActionFitsClearance(n) {
				opts = append(opts, n)
			}
		}
	}
	if len(opts) == 0 {
		return "", false
	}
	idx := int(math.Floor(c.nextRand() * float64(len(opts))))
	if idx >= len(opts) {
		idx = len(opts) - 1
	}
	return opts[idx], true
}

// ClassifyText 按样片规则为纯文本发送内容分类并返回对应反应类别名。
func ClassifyText(s string) string {
	return string(ClassifySend(SendInput{Text: s}))
}

// SendMessage 触发发送消息后的反应动作与轻微下压弹跳；若当前空隙放不下分类动作则自动降级为安全原地反应。
func (c *Controller) SendMessage(text string) string {
	_, act := c.SendMessageInput(SendInput{Text: text})
	return act
}

// pixelBox 累计已绘制方块的外接矩形，单位为物理像素；z 是一个逻辑格的边长。
type pixelBox struct {
	z                      int
	minX, minY, maxX, maxY int
}

func (b *pixelBox) include(px, py int) {
	b.minX, b.minY = min(b.minX, px), min(b.minY, py)
	b.maxX, b.maxY = max(b.maxX, px+b.z), max(b.maxY, py+b.z)
}

// includeSprite 计入以 (cx, cy) 为中心格的小图案，skip 是不画的字符。
func (b *pixelBox) includeSprite(rows []string, cx, cy int, halfW, halfH int, skip byte) {
	for j, row := range rows {
		for i := 0; i < len(row); i++ {
			if row[i] != skip {
				b.include(cx+(i-halfW)*b.z, cy+(j-halfH)*b.z)
			}
		}
	}
}

// PixelBounds 返回当前帧像素狐狸（含活跃道具、蝴蝶与拱光）按实际绘制格宽计算的精确可见外接矩形。
func (c *Controller) PixelBounds() (minX, minY, maxX, maxY float64, ok bool) {
	if c == nil {
		return 0, 0, 0, 0, false
	}
	cell, scale := c.layout.CellSize, c.layout.Scale
	if cell <= 0 {
		cell = DefaultCellSize
	}
	if scale <= 0 {
		scale = 1
	}
	box := pixelBox{z: cellPhysPx(cell, scale), minX: math.MaxInt, minY: math.MaxInt, maxX: math.MinInt, maxY: math.MinInt}
	c.includeBody(&box, cell, scale)
	if active, u, fade := c.CheerArch(); active && fade < 1 {
		c.includeCheerArch(&box, u, scale)
	}
	// 小图案先吸附到逻辑格再放大，与绘制时的取整一致。
	snap := func(v float64) int { return jsRound(float64(jsRound(v/cell)) * cell * scale) }
	for _, pt := range c.parts {
		if rows, exists := glyphSprites[pt.Kind]; exists {
			for j, row := range rows {
				box.includeSprite([]string{row}, snap(pt.X), snap(pt.Y)+(j-len(rows)>>1)*box.z, len(row)>>1, 0, '.')
			}
		}
	}
	if bf := c.Butterfly(); bf.Active {
		frame := bf.Frame
		if frame < 0 || frame >= len(butterflySprites) {
			frame = 0
		}
		box.includeSprite(butterflySprites[frame], snap(bf.X), snap(bf.Y), 3, 2, '.')
	}
	if box.maxX <= box.minX || box.maxY <= box.minY {
		return 0, 0, 0, 0, false
	}
	return float64(box.minX) / scale, float64(box.minY) / scale, float64(box.maxX) / scale, float64(box.maxY) / scale, true
}

func (c *Controller) includeBody(box *pixelBox, cell, scale float64) {
	g := c.Grid()
	gx, ground := jsRound(c.foxX*scale), jsRound(c.foxY*scale)
	gy := ground - jsRound((c.foxH/cell)*float64(box.z))
	for row := 0; row < GridHeight; row++ {
		py := gy + (row-GridGroundY-1)*box.z
		// 往输入框里钻时，地面线以下的部分被遮住，不计入。
		if c.foxH < 0 && py+box.z > ground+1 {
			break
		}
		for col := 0; col < GridWidth; col++ {
			if g.Cells[row*GridWidth+col] != 0 {
				box.include(gx+(col-GridCenterX)*box.z, py)
			}
		}
	}
}

// includeCheerArch 计入夸奖时从右往左展开的拱光，u 是展开进度。
func (c *Controller) includeCheerArch(box *pixelBox, u, scale float64) {
	cx, cy := jsRound(c.layout.SeatX()*scale), jsRound(c.foxY*scale)
	for j := 0; j < 46; j++ {
		for i := -46; i < 46; i++ {
			x, y := float64(i)+0.5, float64(j)+0.5
			k := 45 - int(math.Floor(math.Hypot(x, y)))
			if k < 0 || k >= len(cheerArchColors) || 1.0-math.Atan2(y, x)/math.Pi < 1.0-u {
				continue
			}
			box.include(cx+i*box.z, cy-(j+1)*box.z)
		}
	}
}
