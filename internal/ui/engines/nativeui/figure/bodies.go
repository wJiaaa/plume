// bodies.go 绘制受力与运动演示用的物体：箱子、小球、小车、人、火箭、墙、地面、星空与黑洞，统一色调和线宽。
package figure

import (
	"math"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/engines/nativeui/figure/space"
	"plume/internal/ui/tokens/theme"
)

// 物体种类；box、cart、person、wall 以底边中点定位，ball、rocket 以中心定位，ground 以地面线中点定位。
const (
	BodyBox    = "box"
	BodyBall   = "ball"
	BodyCart   = "cart"
	BodyPerson = "person"
	BodyRocket = "rocket"
	BodyWall   = "wall"
	BodyGround = "ground"
	BodyStars  = "stars"
	BodyHole   = "blackhole"
)

// KnownBody 报告物体种类是否受支持。
func KnownBody(kind string) bool {
	switch kind {
	case BodyBox, BodyBall, BodyCart, BodyPerson, BodyRocket, BodyWall, BodyGround, BodyStars, BodyHole:
		return true
	}
	return false
}

// bodySize 返回物体的宽高，缺省值按种类给出合适比例。
func bodySize(sh Shape) (w, h float64) {
	w, h = sh.W, sh.H
	ratio := 1.0
	switch sh.Body {
	case BodyCart:
		ratio = 0.6
	case BodyPerson:
		ratio = 2
	case BodyRocket:
		ratio = 2.6
	case BodyWall:
		ratio = 6
	case BodyGround:
		if w <= 0 {
			w = fallbackSpan
		}
		return w, 0
	}
	switch {
	case w <= 0 && h <= 0:
		w, h = 1, ratio
	case h <= 0:
		h = w * ratio
	case w <= 0:
		w = h / ratio
	}
	return w, h
}

func bodyBox(sh Shape) (x0, y0, x1, y1 float64) {
	w, h := bodySize(sh)
	at := sh.Points[0]
	switch sh.Body {
	case BodyBall:
		return at.X - w/2, at.Y - w/2, at.X + w/2, at.Y + w/2
	case BodyRocket:
		return at.X - w/2, at.Y - h/2, at.X + w/2, at.Y + h/2
	}
	return at.X - w/2, at.Y, at.X + w/2, at.Y + h
}

func (c *canvas) drawBody(sh Shape) {
	if len(sh.Points) == 0 || !sh.Points[0].finite() {
		return
	}
	if sh.Body == BodyStars {
		c.drawStars(sh)
		return
	}
	if sh.Body == BodyHole {
		c.drawHole(sh)
		return
	}
	x0, y0, x1, y1 := bodyBox(sh)
	left, bottom := c.m.At(Vec{x0, y0})
	right, top := c.m.At(Vec{x1, y1})
	r := ui.Rect{X: left, Y: top, W: right - left, H: bottom - top}
	col := faded(c.pal.Shell, c.ink(sh.Color, 3), 1-c.rest)
	draw := func() {
		switch sh.Body {
		case BodyBall:
			c.p.Fill(r, col.Alpha(c.tint()), r.W/2)
			c.p.Border(r, col, bodyStroke, r.W/2)
		case BodyCart:
			c.drawCart(r, col)
		case BodyPerson:
			c.drawPerson(r, col, sh.Flip)
		case BodyRocket:
			c.drawRocket(r, col, sh.Power)
		case BodyWall:
			c.drawWall(r, col)
		case BodyGround:
			c.drawGround(left, right, bottom, col)
		default:
			radius := min(float32(6), r.W/6, r.H/6)
			c.p.Fill(r, col.Alpha(c.tint()), radius)
			c.p.Border(r, col, bodyStroke, radius)
		}
	}
	if sh.Rotate != 0 {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		c.p.Transform(rotateAbout(cx, cy, -sh.Rotate), draw)
	} else {
		draw()
	}
	if sh.Body != BodyGround {
		taken := r
		if sh.Body == BodyRocket {
			taken.H += r.H * flameRatio * float32(max(0, sh.Power))
		}
		c.obstacles = append(c.obstacles, obstacle{rect: taken, hollow: sh.Body != BodyPerson && sh.Body != BodyRocket})
	}
	if sh.Label == "" {
		return
	}
	lay := c.layoutLabel(sh.Label, labelSize, s.Medium)
	inside := sh.Body == BodyBox || sh.Body == BodyBall || sh.Body == BodyCart
	if inside && lay.w+8 <= r.W && lay.h <= r.H {
		c.paintLabel(lay, r.X+(r.W-lay.w)/2, r.Y+(r.H-lay.h)/2, c.ink(sh.Color, 4.5), max(0, 1-2*c.rest), false)
		return
	}
	c.labels = append(c.labels, queuedLabel{lay: lay, col: c.ink(sh.Color, 4.5), body: true, anchor: [2]float32{r.X, r.Y}, spots: [][2]float32{
		{r.X + (r.W-lay.w)/2, r.Y - lay.h - 6},
		{r.X + r.W + 8, r.Y + (r.H-lay.h)/2},
		{r.X - lay.w - 8, r.Y + (r.H-lay.h)/2},
		{r.X + (r.W-lay.w)/2, r.Y + r.H + 6},
	}})
}

const (
	bodyStroke float32 = 1.6
	flameRatio float32 = 0.42 // 推力为 1 时尾焰长度与箭体高度之比
)

func rotateAbout(cx, cy float32, deg float64) ui.Matrix {
	sin, cos := math.Sincos(deg * math.Pi / 180)
	fs, fc := float32(sin), float32(cos)
	return ui.Matrix{A: fc, B: fs, C: -fs, D: fc, X: cx - fc*cx + fs*cy, Y: cy - fs*cx - fc*cy}
}

func (c *canvas) drawCart(r ui.Rect, col s.Color) {
	wheel := min(r.H*0.3, r.W*0.16)
	deck := ui.Rect{X: r.X, Y: r.Y, W: r.W, H: r.H - wheel}
	radius := min(float32(6), deck.H/4)
	c.p.Fill(deck, col.Alpha(c.tint()), radius)
	c.p.Border(deck, col, bodyStroke, radius)
	for _, cx := range []float32{r.X + r.W*0.24, r.X + r.W*0.76} {
		w := ui.Rect{X: cx - wheel, Y: r.Y + r.H - 2*wheel, W: 2 * wheel, H: 2 * wheel}
		c.p.Fill(w, c.pal.Shell, wheel)
		c.p.Border(w, col, bodyStroke, wheel)
		c.p.Fill(ui.Rect{X: cx - 1.5, Y: r.Y + r.H - wheel - 1.5, W: 3, H: 3}, col, 1.5)
	}
}

// drawPerson 以圆头线条画出向前伸臂的人，默认面向右侧，flip 为真时面向左侧。
func (c *canvas) drawPerson(r ui.Rect, col s.Color, flip bool) {
	h := r.H
	cx := r.X + r.W/2
	dir := float32(1)
	if flip {
		dir = -1
	}
	at := func(dx, up float32) (float32, float32) { return cx + dir*dx*h, r.Y + r.H - up*h }
	limb := func(width float32, pts ...[2]float32) {
		var path ui.Path
		for i, pt := range pts {
			x, y := at(pt[0], pt[1])
			if i == 0 {
				path.MoveTo(x, y)
			} else {
				path.LineTo(x, y)
			}
		}
		path.Cap(ui.RoundCap).Join(ui.RoundJoin)
		c.p.StrokePath(&path, width*h, col)
	}
	limb(0.085, [2]float32{-0.01, 0.42}, [2]float32{0.09, 0.24}, [2]float32{0.05, 0.05})
	limb(0.085, [2]float32{-0.02, 0.42}, [2]float32{-0.07, 0.23}, [2]float32{-0.13, 0.05})
	limb(0.15, [2]float32{-0.02, 0.46}, [2]float32{0.015, 0.68})
	limb(0.07, [2]float32{0.02, 0.70}, [2]float32{0.13, 0.60}, [2]float32{0.25, 0.64})
	hx, hy := at(0.045, 0.89)
	hr := 0.085 * h
	c.p.Fill(ui.Rect{X: hx - hr, Y: hy - hr, W: 2 * hr, H: 2 * hr}, col, hr)
	for _, foot := range []float32{0.075, -0.11} {
		x0, y0 := at(foot-0.07, 0.012)
		x1, y1 := at(foot+0.07, 0.012)
		c.p.Line(x0, y0, x1, y1, max(1.5, 0.022*h), c.pal.InkMuted)
	}
}

func (c *canvas) drawRocket(r ui.Rect, col s.Color, power float64) {
	cx := r.X + r.W/2
	hullW := r.W * 0.56
	noseH := r.H * 0.3
	baseY := r.Y + r.H*0.86
	if power > 0 {
		c.drawFlame(cx, baseY, hullW*0.62, r.H*flameRatio*float32(min(1.6, power)))
	}
	for _, side := range []float32{-1, 1} {
		var fin ui.Path
		fin.MoveTo(cx+side*hullW*0.46, r.Y+r.H*0.56)
		fin.QuadTo(cx+side*r.W*0.5, r.Y+r.H*0.68, cx+side*r.W*0.5, r.Y+r.H)
		fin.LineTo(cx+side*hullW*0.3, baseY)
		fin.Close()
		c.p.FillPath(&fin, col)
	}
	var hull ui.Path
	hull.MoveTo(cx, r.Y)
	hull.CubeTo(cx+hullW*0.42, r.Y+noseH*0.5, cx+hullW*0.5, r.Y+noseH, cx+hullW*0.5, r.Y+noseH*1.5)
	hull.LineTo(cx+hullW*0.36, baseY)
	hull.LineTo(cx-hullW*0.36, baseY)
	hull.LineTo(cx-hullW*0.5, r.Y+noseH*1.5)
	hull.CubeTo(cx-hullW*0.5, r.Y+noseH, cx-hullW*0.42, r.Y+noseH*0.5, cx, r.Y)
	hull.Close().Join(ui.RoundJoin)
	c.p.FillPath(&hull, c.pal.Shell)
	c.p.FillPath(&hull, col.Alpha(c.tint()))
	c.p.StrokePath(&hull, bodyStroke, col)
	win := hullW * 0.19
	wy := r.Y + noseH*1.35
	c.p.Fill(ui.Rect{X: cx - win, Y: wy - win, W: 2 * win, H: 2 * win}, c.pal.Shell, win)
	c.p.Border(ui.Rect{X: cx - win, Y: wy - win, W: 2 * win, H: 2 * win}, col, bodyStroke, win)
}

// drawFlame 画两层尾焰；播放时按时间轻微伸缩，减弱动效或静止时保持定形。
func (c *canvas) drawFlame(cx, top, width, length float32) {
	flicker := float32(1)
	if c.playing && !c.reduced {
		flicker = 1 + 0.08*float32(math.Sin(c.time*37)) + 0.05*float32(math.Sin(c.time*61))
	}
	for _, layer := range []struct {
		w, l float32
		col  s.Color
	}{
		{width, length * flicker, c.ink("orange", 2)},
		{width * 0.5, length * 0.56 * flicker, c.ink("amber", 1.4)},
	} {
		var f ui.Path
		f.MoveTo(cx-layer.w/2, top)
		f.QuadTo(cx-layer.w*0.62, top+layer.l*0.45, cx, top+layer.l)
		f.QuadTo(cx+layer.w*0.62, top+layer.l*0.45, cx+layer.w/2, top)
		f.Close()
		c.p.FillPath(&f, layer.col)
	}
}

func (c *canvas) drawWall(r ui.Rect, col s.Color) {
	c.p.Fill(r, col.Alpha(c.tint()), 2)
	c.p.Clip(r, 2, func() {
		for y := r.Y - r.W; y < r.Y+r.H+r.W; y += 10 {
			c.p.StrokePolyline([][2]float32{{r.X, y + r.W}, {r.X + r.W, y}}, 1, col.Alpha(0.45))
		}
	})
	c.p.Border(r, col, bodyStroke, 2)
}

func (c *canvas) drawGround(left, right, y float32, col s.Color) {
	c.p.Line(left, y, right, y, bodyStroke, col)
	c.p.Clip(ui.Rect{X: left, Y: y, W: right - left, H: 8}, 0, func() {
		for x := left - 8; x < right; x += 12 {
			c.p.StrokePolyline([][2]float32{{x, y + 8}, {x + 8, y}}, 1, col.Alpha(0.5))
		}
	})
}

// drawStars 画固定分布的星点，位置随 at 平移并在画布边缘循环，用来表现飞行而不让火箭离开画面。
func (c *canvas) drawStars(sh Shape) {
	dx, dy := c.m.lenX(sh.Points[0].X), -c.m.lenY(sh.Points[0].Y)
	col := faded(c.pal.Shell, c.pal.InkFaint, 1-c.rest)
	seed := uint32(2463534242)
	next := func() float32 {
		seed ^= seed << 13
		seed ^= seed >> 17
		seed ^= seed << 5
		return float32(seed%10007) / 10007
	}
	count := int(max(16, min(90, c.area.W*c.area.H/3600)))
	for range count {
		x, y, depth := next(), next(), 0.45+0.55*next()
		px := c.area.X + wrapInto(x*c.area.W+dx*depth, c.area.W)
		py := c.area.Y + wrapInto(y*c.area.H+dy*depth, c.area.H)
		r := 0.7 + depth
		c.p.Fill(ui.Rect{X: px - r, Y: py - r, W: 2 * r, H: 2 * r}, col.Alpha(0.35+0.45*depth), r)
	}
}

func wrapInto(v, size float32) float32 {
	if size <= 0 {
		return 0
	}
	m := float32(math.Mod(float64(v), float64(size)))
	if m < 0 {
		m += size
	}
	return m
}

// ---- 三维：带第三个坐标的球与线、太空里的火箭和黑洞交给 space 用显卡画 ----

// Flatten 决定这张图算不算三维：不算时丢掉多出来的第三个数，按平面图画。
//
// 平面图的坐标也常常带着多余的数（例如把算好的 [x, y, 深度] 直接当点用），不能见到三个数就当三维。只有写了
// view，或者没有坐标范围、坐标轴，并且每个图形都带第三个数时才是三维。
func (sc Scene) Flatten() Scene {
	if sc.ViewSet || !sc.framed() && sc.allDeep() {
		return sc
	}
	for i := range sc.Shapes {
		sc.Shapes[i].Depth = nil
	}
	return sc
}

func (sc Scene) framed() bool { return sc.X.Set || sc.Y.Set || sc.Axes || sc.Grid }

func (sc Scene) allDeep() bool {
	for _, sh := range sc.Shapes {
		if sh.Kind != KindLabel && len(sh.Depth) == 0 {
			return false
		}
	}
	return true
}

// spatial 报告画面里有没有三维内容。
func (sc Scene) spatial() bool { return sc.spaceKind() != "" }

// spaceKind 判断该用哪种三维画法：火箭只有和星空放在一起才算在太空里，单独出现时仍是平面示意图里的一个物体。
func (sc Scene) spaceKind() space.Kind {
	rocket, stars, deep := false, false, false
	for _, sh := range sc.Shapes {
		switch {
		case sh.Kind == KindBody && sh.Body == BodyHole:
			return space.KindHole
		case sh.Kind == KindBody && sh.Body == BodyRocket:
			rocket = true
		case sh.Kind == KindBody && sh.Body == BodyStars:
			stars = true
		}
		deep = deep || len(sh.Depth) > 0
	}
	switch {
	case rocket && stars:
		return space.KindRocket
	case deep:
		return space.KindMatter
	}
	return ""
}

// 各种景物最好看的初始角度，弧度。
var restingView = map[space.Kind][2]float64{
	space.KindRocket: {0.55, 0.10},
	space.KindHole:   {0.40, 0.17},
	space.KindMatter: {-0.50, 0.30},
}

func (sc Scene) spaceBase() space.Scene {
	out := space.Scene{Kind: sc.spaceKind()}
	out.Yaw, out.Pitch = restingView[out.Kind][0], restingView[out.Kind][1]
	if sc.ViewSet {
		out.Yaw, out.Pitch = sc.View[0]*math.Pi/180, sc.View[1]*math.Pi/180
	}
	return out
}

// at3 取图形第 i 个点的空间坐标。
func (sh Shape) at3(i int) space.Vec {
	z := 0.0
	if i < len(sh.Depth) {
		z = sh.Depth[i]
	}
	return space.Vec{sh.Points[i].X, sh.Points[i].Y, z}
}

// solidColor 是三维物体的本色：材质不随页面深浅变，黑白也各有实色；碳灰、氮蓝、氧红、氢白等沿用化学惯例。
func solidColor(name string) s.Color {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "blue", "a":
		return s.RGB(38, 84, 237)
	case "red", "danger":
		return s.RGB(232, 40, 38)
	case "green", "success":
		return s.RGB(34, 160, 92)
	case "amber", "yellow", "gold":
		return s.RGB(240, 180, 32)
	case "orange", "coral", "b":
		return s.RGB(238, 112, 40)
	case "purple", "violet":
		return s.RGB(124, 72, 226)
	case "teal", "cyan":
		return s.RGB(20, 160, 170)
	case "sky":
		return s.RGB(86, 170, 246)
	case "pink":
		return s.RGB(236, 84, 150)
	case "white":
		return s.RGB(236, 239, 245)
	case "gray", "grey", "muted", "faint":
		return s.RGB(142, 148, 162)
	}
	return s.RGB(42, 46, 58)
}

const (
	pointBall  = 0.05 // 三维里的点画成多大的球，以整体半径为 1
	threadBall = 0.02
)

// matter 收集三维的球与棒；color 给出图形的颜色，grown 是各图形长出来的进度。
func (sc Scene) matter(color func(name string) s.Color, grown func(i int) float64) space.Scene {
	out := sc.spaceBase()
	for i, sh := range sc.Shapes {
		if len(sh.Depth) == 0 || len(sh.Points) == 0 {
			continue
		}
		size := grown(i)
		switch sh.Kind {
		case KindBody:
			w, _ := bodySize(sh)
			out.Balls = append(out.Balls, space.Ball{At: sh.at3(0), R: w / 2 * size, Color: color(sh.Color), Accent: sh.Power})
		case KindPoint:
			out.Balls = append(out.Balls, space.Ball{At: sh.at3(0), R: pointBall * size, Color: color(sh.Color)})
		case KindLine, KindArrow, KindCurve, KindPolygon:
			thick := threadBall
			if sh.Width > 0 {
				thick = float64(sh.Width) / 100
			}
			stick := space.Stick{R: thick * size, Lines: max(1, sh.Order), Arrow: sh.Kind == KindArrow}
			if sh.Color != "" {
				stick.Color = color(sh.Color)
			}
			for k := 1; k < len(sh.Points); k++ {
				stick.From, stick.To = sh.at3(k-1), sh.at3(k)
				out.Sticks = append(out.Sticks, stick)
			}
		}
	}
	return out
}

// fitSpace 按整个播放时段求出三维内容的取景，播放中镜头不忽近忽远。
func fitSpace(frames []Scene) space.Fit {
	plain := func(string) s.Color { return s.Color{} }
	full := func(int) float64 { return 1 }
	solids := make([]space.Scene, 0, len(frames))
	for _, fr := range frames {
		if fr.spaceKind() == space.KindMatter {
			solids = append(solids, fr.matter(plain, full))
		}
	}
	return space.FitBalls(solids)
}

// nightPalette 缓存深色色板：太空画面不随页面变浅，上面的箭头和文字要按深色底取色。
type nightPalette struct {
	accent s.Color
	pal    theme.Palette
	ready  bool
}

func (n *nightPalette) get(day theme.Palette) theme.Palette {
	if !n.ready || n.accent != day.Accent {
		n.accent, n.pal, n.ready = day.Accent, theme.Compute(true, day.Accent, 1), true
		n.pal.Shell = s.RGB(10, 12, 18)
	}
	return n.pal
}

// paintSpace 先画三维景物，再返回留给平面画法的内容；没有显卡加速时原样返回，由平面画法代替。
func (st *stage) paintSpace(c *canvas) Scene {
	sc := st.scene
	kind := sc.spaceKind()
	if kind == "" || !c.p.Accelerated() {
		return sc
	}
	grown := func(i int) float64 { return float64(c.flow.Grown(shapeBorn, i, 0)) }
	look := space.Look{Time: c.time, Dark: c.pal.DarkMix, Shown: 1, Radius: theme.CornerRadius, Reduced: c.reduced}
	solid := sc.spaceBase()
	if kind == space.KindMatter {
		solid = sc.matter(solidColor, grown)
		solid.Fit = st.fit
	} else {
		c.pal = st.night.get(c.pal)
	}
	flat := sc
	flat.Shapes = slices.Clone(sc.Shapes)
	for i, sh := range sc.Shapes {
		taken := len(sh.Depth) > 0
		switch {
		case sh.Kind != KindBody:
		case sh.Body == BodyHole:
			taken = true
			solid.Mass = 1
			if sh.W > 0 {
				solid.Mass = sh.W
			}
			look.Shown = float32(grown(i))
		case kind == space.KindRocket && sh.Body == BodyStars:
			taken = true
			solid.Climb = -sh.Points[0].Y
		case kind == space.KindRocket && sh.Body == BodyRocket:
			taken = true
			st.seatRocket(c, &solid, sh)
			look.Shown = float32(grown(i))
		}
		if taken {
			flat.Shapes[i] = Shape{}
			if sh.Label != "" && len(sh.Depth) > 0 {
				flat.Shapes[i] = st.tag(c, solid, sh)
			}
		}
	}
	st.orbit.Paint(c.p, c.clip, solid, look)
	return flat
}

// seatRocket 按图形坐标里的位置与高度，把三维火箭放到画面上的同一处。
func (st *stage) seatRocket(c *canvas, solid *space.Scene, sh Shape) {
	x, y := c.m.At(sh.Points[0])
	_, h := bodySize(sh)
	solid.SeatX = float64((x - c.clip.X - c.clip.W/2) / c.clip.H)
	solid.SeatY = float64((y - c.clip.Y - c.clip.H/2) / c.clip.H)
	solid.SeatH = float64(c.m.lenY(h) / c.clip.H)
	solid.Power, solid.Tint = sh.Power, c.ink(sh.Color, 1)
}

// tag 把三维图形的名称放到它此刻在画面上的位置。
func (st *stage) tag(c *canvas, solid space.Scene, sh Shape) Shape {
	yaw, pitch := st.orbit.Angles(solid)
	x, y := solid.Project(sh.at3(len(sh.Points)-1), yaw, pitch, float64(c.clip.W), float64(c.clip.H))
	at := c.m.Value(c.clip.X+float32(x), c.clip.Y+float32(y))
	return Shape{Kind: KindLabel, Points: []Vec{at}, Label: sh.Label, Color: "ink"}
}

func (st *stage) grabSpace(x, y float32) {
	if st.scene.spatial() {
		st.orbit.Grab(st.scene.spaceBase(), x, y, time.Now())
	}
}

func (st *stage) turnSpace(x, y float32) bool {
	if !st.orbit.Held() {
		return false
	}
	st.orbit.Drag(x, y, time.Now())
	st.el.Repaint()
	return true
}

func (st *stage) dropSpace() {
	if st.orbit.Held() {
		st.orbit.Drop(time.Now())
		st.el.Repaint()
	}
}

// keySpace 让方向键转动三维景物，与拖动等价。
func (st *stage) keySpace(dir Vec) bool {
	if !st.scene.spatial() {
		return false
	}
	step := keyAngleStep * math.Pi / 180
	st.orbit.Turn(st.scene.spaceBase(), dir.X*step, -dir.Y*step)
	st.el.Repaint()
	return true
}

// drawHole 是没有显卡加速时的黑洞示意：视界、光子环和一圈被压扁的吸积盘。
func (c *canvas) drawHole(sh Shape) {
	r := min(c.clip.W, c.clip.H) * 0.16 * float32(max(0.6, min(1.6, max(sh.W, 1))))
	cx, cy := c.clip.X+c.clip.W/2, c.clip.Y+c.clip.H/2
	for i := range 5 {
		ring := ringPoints(0, 0, r*(1.9+0.28*float32(i)))
		for k := range ring {
			ring[k] = [2]float32{cx + ring[k][0], cy + ring[k][1]*0.30}
		}
		c.p.StrokePolyline(ring, 2.4, c.ink("orange", 1.4).Alpha(0.85-0.15*float32(i)))
	}
	c.p.Fill(ui.Rect{X: cx - r, Y: cy - r, W: 2 * r, H: 2 * r}, c.pal.Ink, r)
	c.p.Border(ui.Rect{X: cx - r - 3, Y: cy - r - 3, W: 2*r + 6, H: 2*r + 6}, c.ink("amber", 1.4), 2, r+3)
}
