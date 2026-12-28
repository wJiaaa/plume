// grid.go 实现像素狐狸 84×76 逻辑格子的逐部位拼装、头部错切描边、旋转与镜像。

package pixelfox

import (
	"math"
	"strings"
)

// Pose 描述像素狐狸单帧的逐格拼装姿态参数，字段语义与样片 fox.js 的 Mini.rest 一一对应。
type Pose struct {
	Body     string
	Face     bool
	HX       float64
	HY       float64
	Tilt     int
	Turn     int
	FY       int
	EX       int
	EY       int
	Eyes     string
	Mouth    int
	EarL     string
	EarR     string
	ArmL     string
	ArmR     string
	Tail     int
	HideTail bool
	TX       float64
	Puff     bool
	NoBlush  bool
	Prop     string
	// PropA、PropB 是道具自己的参数：长纸为露出行数与已读行数，扒边爪子为身体下沉格数。
	PropA int
	PropB int
	Rot   int
	Flip  bool
}

// RestPose 返回默认的坐姿姿态。
func RestPose() Pose {
	return Pose{
		Body: "sit",
		Face: true,
		Eyes: "open",
		EarL: "up",
		EarR: "up",
	}
}

// Grid 保存像素狐狸拼装后的 84×76 颜色字符网格（0 表示透明空格）。
type Grid struct {
	Cells [GridHeight * GridWidth]byte

	hat     *Hat
	hatLift int
}

// NewGrid 创建一个空的像素狐狸格子画布。
func NewGrid() *Grid {
	return &Grid{}
}

// At 返回坐标 (x, y) 处的调色板字符；越界或透明返回 0。
func (g *Grid) At(x, y int) byte {
	if x < 0 || x >= GridWidth || y < 0 || y >= GridHeight {
		return 0
	}
	return g.Cells[y*GridWidth+x]
}

// DiffCount 返回当前网格与另一网格不一致的格子总数。
func (g *Grid) DiffCount(other *Grid) int {
	if other == nil {
		n := 0
		for _, c := range g.Cells {
			if c != 0 {
				n++
			}
		}
		return n
	}
	diff := 0
	for i := range g.Cells {
		if g.Cells[i] != other.Cells[i] {
			diff++
		}
	}
	return diff
}

func (g *Grid) set(x, y int, ch byte) {
	if x >= 0 && x < GridWidth && y >= 0 && y < GridHeight {
		g.Cells[y*GridWidth+x] = ch
	}
}

func (g *Grid) drawRows(rows []string, x, y int) {
	for j, row := range rows {
		for i := 0; i < len(row); i++ {
			if row[i] != '.' {
				g.set(x+i, y+j, row[i])
			}
		}
	}
}

func (g *Grid) drawArm(kind string, right bool, dy int) {
	a, ok := armSprites[kind]
	if !ok {
		return
	}
	rows := a.rows
	w := len(rows[0])
	if right {
		g.drawRows(mirrorRows(rows), GridCenterX-a.x-w, GridGroundY+a.y+dy)
		return
	}
	g.drawRows(rows, GridCenterX+a.x, GridGroundY+a.y+dy)
}

// Compose 按给定姿态拼装整只像素狐狸到 84×76 网格中。
func (g *Grid) Compose(s Pose) {
	clear(g.Cells[:])
	side := strings.HasPrefix(s.Body, "run") || s.Body == "bow" || s.Body == "prowl"
	hx := scaleU(s.HX)
	hy := scaleU(s.HY)

	switch {
	case side:
		g.composeSide(s, hx, hy)
	case s.Body == "ball":
		g.drawRows(ballRows, GridCenterX-11, GridGroundY-23)
		g.hat.each(g.hatLift, func(x, y int, cell byte) { g.set(GridCenterX+x, GridGroundY-21+y, cell) })
	case s.Body == "loaf":
		lift := 0
		if hy < 3 {
			lift = 1
		}
		headDrop := 1 - lift
		g.drawRows(loafRows, GridCenterX+1, GridGroundY-11-lift)
		g.drawHead(s, GridCenterX-17, GridGroundY-23+headDrop)
		g.drawRows(tailCurlRows, GridCenterX-3, GridGroundY-5)
	default:
		g.composeFront(s, hx, hy)
	}

	if s.Rot != 0 {
		orig := g.Cells
		cy := GridGroundY - 13
		n := s.Rot & 3
		clear(g.Cells[:])
		for y := 0; y < GridHeight; y++ {
			for x := 0; x < GridWidth; x++ {
				v := orig[y*GridWidth+x]
				if v == 0 {
					continue
				}
				a, b := x-GridCenterX, y-cy
				for i := 0; i < n; i++ {
					a, b = b, -a
				}
				g.set(GridCenterX+a, cy+b, v)
			}
		}
	}
	if s.Flip {
		orig := g.Cells
		for y := 0; y < GridHeight; y++ {
			for x := 0; x < GridWidth; x++ {
				q := 2*GridCenterX - 1 - x
				if q >= 0 && q < GridWidth {
					g.Cells[y*GridWidth+x] = orig[y*GridWidth+q]
				} else {
					g.Cells[y*GridWidth+x] = 0
				}
			}
		}
	}
}

func (g *Grid) composeSide(s Pose, hx, hy int) {
	type sideSpec struct {
		torsoRaise int
		legFront   string
		legBack    string
		headX      int
		headY      int
	}
	var spec sideSpec
	switch s.Body {
	case "bow":
		spec = sideSpec{6, "f", "v", -19, -20}
	case "prowl":
		spec = sideSpec{2, "f", "v", -21, -21}
	case "run0":
		spec = sideSpec{2, "b", "f", -20, -25}
	case "run1":
		spec = sideSpec{3, "f", "b", -22, -27}
	default:
		spec = sideSpec{2, "v", "v", -20, -26}
	}

	ty := GridGroundY - 12 - spec.torsoRaise
	if s.Body != "bow" {
		slope := 0.1
		if s.Body == "run1" {
			slope = -0.18
		} else if s.Body == "prowl" {
			slope = -0.5 + 0.12*float64(s.Tail%3)
		}
		for j, row := range tailFlowRows {
			for i := 0; i < len(row); i++ {
				if row[i] != '.' {
					g.set(GridCenterX+10+i, ty-1+j+jsRound(slope*float64(i)), row[i])
				}
			}
		}
	} else {
		for j, row := range tailRows {
			shift := jsRound(float64(s.Tail) * float64(12-j) / 6.0)
			g.drawRows([]string{row}, GridCenterX+8+shift, ty-10+j)
		}
	}

	drawLeg := func(kind string, x, y int, far bool) {
		rows := legSprites[kind]
		if far {
			shaded := make([]string, len(rows))
			for j, row := range rows {
				shaded[j] = strings.ReplaceAll(row, "O", "D")
			}
			rows = shaded
		}
		if kind == "f" {
			x -= 3
		}
		g.drawRows(rows, x, y)
	}

	up := 0
	if s.Body == "run1" {
		up = -2
	}
	if s.Body != "bow" {
		drawLeg(spec.legFront, GridCenterX-6, GridGroundY-4+up, true)
		drawLeg(spec.legBack, GridCenterX+4, GridGroundY-4+up, true)
	}

	g.drawRows(torsoRows, GridCenterX-3, ty)
	if s.Body == "bow" {
		for i := 0; i < 6; i++ {
			g.drawRows([]string{"OOOOOOOOO"}, GridCenterX-3, ty+10+i)
		}
		g.drawRows(bowHindLegRows, GridCenterX+5, GridGroundY-8)
		g.drawRows(bowForePawRows, GridCenterX-24, GridGroundY-3)
	} else {
		drawLeg(spec.legFront, GridCenterX-10, GridGroundY-4+up, false)
		drawLeg(spec.legBack, GridCenterX+7, GridGroundY-4+up, false)
	}

	bowDrop := 0
	if s.Body == "bow" {
		bowDrop = 1
	}
	g.drawHead(s, GridCenterX+spec.headX+hx, GridGroundY+spec.headY+hy-2+bowDrop)
}

func (g *Grid) composeFront(s Pose, hx, hy int) {
	sp, ok := bodySprites[s.Body]
	if !ok {
		sp = bodySprites["sit"]
	}
	if !s.HideTail && s.Body != "back" {
		tailLift := 0
		if len(sp.rows) > 9 || s.Body == "air" || s.Body == "split" {
			tailLift = -2
		}
		g.drawSideTail(s, tailLift)
	}

	g.drawRows(sp.rows, GridCenterX+sp.bx, GridGroundY-len(sp.rows)+1)
	if s.ArmL == "out" || s.ArmL == "hip" {
		g.drawArm(s.ArmL, false, hy+sp.dy)
	}
	if s.ArmR == "out" || s.ArmR == "hip" {
		g.drawArm(s.ArmR, true, hy+sp.dy)
	}

	g.drawHead(s, GridCenterX-13+sp.dx+hx, GridGroundY-28+sp.dy+hy)
	if s.Body == "back" {
		g.drawBackTail(s.Tail)
	}
	switch s.Prop {
	case "laptop":
		g.drawRows(laptopRows, GridCenterX-10, GridGroundY-8)
	case propScroll:
		g.drawScroll(s.PropA, s.PropB)
	case propEdgePaws:
		g.drawEdgePaws(s.PropA)
	}
	if s.ArmL != "" && s.ArmL != "out" && s.ArmL != "hip" {
		g.drawArm(s.ArmL, false, hy+sp.dy)
	}
	if s.ArmR != "" && s.ArmR != "out" && s.ArmR != "hip" {
		g.drawArm(s.ArmR, true, hy+sp.dy)
	}
}

// drawSideTail 画身侧的尾巴，越靠尾尖随摆动偏得越多，尾根固定不动。
func (g *Grid) drawSideTail(s Pose, lift int) {
	baseX := GridCenterX + 6 + scaleU(s.TX)
	for j, row := range tailRows {
		dx := 0
		if j < 13 {
			dx = jsRound(float64(s.Tail) * (float64(13-j) / 13.0) * 1.6)
		}
		if s.Puff && j < 12 {
			row = puffTailRow(row)
		}
		g.drawRows([]string{row}, baseX+dx, GridGroundY-15+j+lift)
	}
}

// drawBackTail 画背对屏幕时盖在身体前面的尾巴，左缘补一道描边与身体分开。
func (g *Grid) drawBackTail(swing int) {
	for j, row := range tailRows {
		if len(row) > 0 && row[0] == 'O' {
			row = "K" + row[1:]
		}
		shift := jsRound(float64(swing) * float64(13-min(j, 13)) / 8.0)
		g.drawRows([]string{row}, GridCenterX-5+shift, GridGroundY-15+j)
	}
}

// puffTailRow 复现 fox.js 炸毛时的尾巴加宽替换：
// r.replace(/^(\.*)\.K(.)/, '$1K$2$2').replace(/(.)K(\.*)$/, '$1$1K$2').slice(0, 13)
func puffTailRow(row string) string {
	s := row
	// 1) /^(\.*)\.K(.)/ -> '$1K$2$2'
	dotCount := 0
	for dotCount < len(s) && s[dotCount] == '.' {
		dotCount++
	}
	if dotCount >= 1 && dotCount+1 < len(s) && s[dotCount] == 'K' {
		ch := s[dotCount+1]
		s = s[:dotCount-1] + "K" + string([]byte{ch, ch}) + s[dotCount+2:]
	}
	// 2) /(.)K(\.*)$/ -> '$1$1K$2'
	endDots := len(s)
	for endDots > 0 && s[endDots-1] == '.' {
		endDots--
	}
	if endDots >= 2 && s[endDots-1] == 'K' {
		ch := s[endDots-2]
		s = s[:endDots-2] + string([]byte{ch, ch}) + "K" + s[endDots:]
	}
	if len(s) > 13 {
		s = s[:13]
	}
	return s
}

func jsRound(v float64) int {
	return int(math.Floor(v + 0.5))
}

func scaleU(v float64) int {
	if v == 0 {
		return 0
	}
	s := 1
	if v < 0 {
		s = -1
		v = -v
	}
	return s * jsRound(v*1.4-0.01)
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func signInt(v int) int {
	if v > 0 {
		return 1
	}
	if v < 0 {
		return -1
	}
	return 0
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
