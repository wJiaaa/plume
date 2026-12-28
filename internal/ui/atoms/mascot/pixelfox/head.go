// head.go 实现像素狐狸头部、耳朵、表情五官的拼装以及歪头整格错切描边。

package pixelfox

import "math"

type cellKey struct {
	x int
	y int
}

type cellEntry struct {
	x       int
	y       int
	ch      byte
	deleted bool
}

// orderedCellMap 保持与 JS Map 相同的插入与覆写顺序，确保歪头错切与毛刺清理逐格一致。
type orderedCellMap struct {
	entries []cellEntry
	index   map[cellKey]int
}

func newOrderedCellMap(capHint int) *orderedCellMap {
	return &orderedCellMap{
		entries: make([]cellEntry, 0, capHint),
		index:   make(map[cellKey]int, capHint),
	}
}

func (m *orderedCellMap) set(x, y int, ch byte) {
	k := cellKey{x: x, y: y}
	if idx, ok := m.index[k]; ok {
		m.entries[idx].ch = ch
		m.entries[idx].deleted = false
		return
	}
	m.index[k] = len(m.entries)
	m.entries = append(m.entries, cellEntry{x: x, y: y, ch: ch})
}

func (m *orderedCellMap) has(x, y int) bool {
	idx, ok := m.index[cellKey{x: x, y: y}]
	return ok && !m.entries[idx].deleted
}

func (m *orderedCellMap) del(x, y int) {
	k := cellKey{x: x, y: y}
	if idx, ok := m.index[k]; ok {
		m.entries[idx].deleted = true
		delete(m.index, k)
	}
}

func skullInside(i, j int) bool {
	rowIdx := j - 3
	if rowIdx < 0 || rowIdx >= len(skullRows) {
		return false
	}
	row := skullRows[rowIdx]
	if i < 0 || i >= len(row) {
		return false
	}
	return row[i] != '.' && row[i] != 'K'
}

func (g *Grid) drawHead(s Pose, baseX, baseY int) {
	sh := signInt(s.Turn) * [3]int{0, 2, 3}[min(absInt(s.Turn), 2)]
	face := headCanvas{buf: newOrderedCellMap(512), pose: s, shift: sh}
	face.paintSkull()
	face.paintEars()
	face.paintHat(g.hat, g.hatLift)
	if s.Face {
		face.paintMuzzle()
		if !s.NoBlush {
			face.paintBlush()
		}
		face.paintEyes()
		face.paintNoseAndMouth()
	}
	dst := shearHead(face.buf, s.Tilt)
	for _, e := range dst.entries {
		if e.deleted {
			continue
		}
		ch := e.ch
		// 歪头错切后重新描边：四周有空格的格子就是新轮廓。
		if s.Tilt != 0 && ch != 'E' && ch < hatInkBase && dst.neighbors(e.x, e.y) < 4 {
			ch = 'K'
		}
		g.set(baseX+e.x, baseY+e.y, ch)
	}
}

// headCanvas 在头部自己的坐标里逐部位上色，shift 是转头时五官的横向偏移格数。
type headCanvas struct {
	buf   *orderedCellMap
	pose  Pose
	shift int
}

func (h headCanvas) paintSkull() {
	for j, row := range skullRows {
		for i := 0; i < 26 && i < len(row); i++ {
			ch := row[i]
			if ch == '.' {
				continue
			}
			if ch == 'C' && !h.pose.Face {
				ch = 'D'
			}
			h.buf.set(i, j+3, ch)
		}
	}
}

func (h headCanvas) paintEars() {
	h.paintEar(h.pose.EarL, false)
	h.paintEar(h.pose.EarR, true)
}

func (h headCanvas) paintEar(kind string, right bool) {
	sp, ok := earSprites[kind]
	if !ok {
		sp = earSprites["up"]
	}
	for j, row := range sp.rows {
		for i := 0; i < len(row); i++ {
			ch := row[i]
			if ch == '.' {
				continue
			}
			x := sp.ox + i
			if right {
				x = 25 - x
			}
			if !h.pose.Face && ch == 'P' {
				ch = 'O'
			}
			h.buf.set(x, j+sp.oy, ch)
		}
	}
}

// paintMask 把五官贴图画到脸上，超出头骨轮廓的格子不画。
func (h headCanvas) paintMask(rows []string, x, y int) {
	for j, row := range rows {
		for i := 0; i < len(row); i++ {
			if row[i] != '.' && skullInside(x+i, y+j) {
				h.buf.set(x+i, y+j, row[i])
			}
		}
	}
}

// paintMuzzle 画下半张脸的白色毛，边界随转头方向移动并在中间拱起。
func (h headCanvas) paintMuzzle() {
	center := 12.5 + float64(h.shift) + float64(h.pose.EX)*0.5
	for j := 14; j < 22; j++ {
		for i := 0; i < 26; i++ {
			if !skullInside(i, j) || skullRows[j-3][i] == 'C' {
				continue
			}
			bump := 0
			if d := math.Abs(float64(i) - center); d < 2.6 {
				bump = 2
			} else if d < 4.6 || i < 4 || i > 21 {
				bump = 1
			}
			if j >= 17-bump+h.pose.FY && !(j == 16 && (i == 1 || i == 24)) {
				h.buf.set(i, j, 'W')
			}
		}
	}
}

func (h headCanvas) paintBlush() {
	y := 19
	if h.pose.FY > 0 {
		y = 20
	}
	blush := []string{"PP", "PP"}
	h.paintMask(blush, clampInt(4+h.shift, 2, 9), y)
	h.paintMask(blush, clampInt(20+h.shift, 15, 22), y)
}

func (h headCanvas) paintEyes() {
	eyeL, eyeR := h.pose.Eyes, h.pose.Eyes
	switch h.pose.Eyes {
	case "winkL":
		eyeL, eyeR = "happy", "open"
	case "winkR":
		eyeL, eyeR = "open", "happy"
	}
	lx := clampInt(5+h.shift+h.pose.EX, 3, 12)
	rx := clampInt(17+h.shift+h.pose.EX, 10, 19)
	h.paintEye(eyeL, lx, false, lx < 4)
	h.paintEye(eyeR, rx, true, rx > 18)
}

// paintEye 画一只眼睛；far 表示转头后这只眼贴近脸的边缘，换成窄一格的画法。
func (h headCanvas) paintEye(kind string, x int, right, far bool) {
	rows, ok := eyeSprites[kind]
	if !ok {
		rows = eyeSprites["open"]
	}
	if kind == "squint" && right {
		rows = mirrorRows(rows)
	}
	if kind == "open" && far {
		rows = eyeSprites["far"]
		if right {
			x++
		}
	}
	if len(rows[0]) == 5 && right == far {
		x--
	}
	y := 17 + h.pose.FY + clampInt(h.pose.EY, -1, 1) - len(rows) + 1
	if kind == "wide" {
		y++
	}
	h.paintMask(rows, x, y)
}

func (h headCanvas) paintNoseAndMouth() {
	s := h.pose
	nx := 12 + h.shift + s.Turn/2 + signInt(s.EX)
	h.paintMask([]string{"EE"}, nx, 17+s.FY)
	mouth := mouthSprites[0]
	if s.FY > 0 && s.Mouth == 0 {
		mouth = mouthSprites[7]
	} else if s.Mouth >= 0 && s.Mouth < len(mouthSprites) {
		mouth = mouthSprites[s.Mouth]
	}
	h.paintMask(mouth, nx-1, 19+s.FY)
}

// shearHead 按歪头角度逐格错切头部，再去掉错切留下的孤立毛刺。
func shearHead(src *orderedCellMap, tilt int) *orderedCellMap {
	q := float64(tilt) * 0.15
	dst := newOrderedCellMap(len(src.entries))
	for _, e := range src.entries {
		if e.deleted {
			continue
		}
		y := e.y + jsRound((float64(e.x)-12.5)*q)
		x := e.x - jsRound((float64(y)-14.0)*q)
		dst.set(x, y, e.ch)
	}
	if tilt == 0 {
		return dst
	}
	cells := make([]cellKey, 0, len(dst.entries))
	for _, e := range dst.entries {
		if !e.deleted {
			cells = append(cells, cellKey{x: e.x, y: e.y})
		}
	}
	for _, k := range cells {
		if dst.neighbors(k.x, k.y) < 2 {
			dst.del(k.x, k.y)
		}
	}
	return dst
}

// neighbors 返回一个格子上下左右有颜色的邻格数。
func (m *orderedCellMap) neighbors(x, y int) int {
	n := 0
	for _, d := range [4]cellKey{{x: 0, y: 1}, {x: 0, y: -1}, {x: 1, y: 0}, {x: -1, y: 0}} {
		if m.has(x+d.x, y+d.y) {
			n++
		}
	}
	return n
}
