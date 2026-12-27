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
	buf := newOrderedCellMap(512)
	turn := s.Turn
	absTurn := absInt(turn)
	if absTurn > 2 {
		absTurn = 2
	}
	sh := signInt(turn) * [3]int{0, 2, 3}[absTurn]

	for j, row := range skullRows {
		for i := 0; i < 26 && i < len(row); i++ {
			ch := row[i]
			if ch == '.' {
				continue
			}
			if ch == 'C' && !s.Face {
				ch = 'D'
			}
			buf.set(i, j+3, ch)
		}
	}

	ears := [2]struct {
		key   string
		right bool
	}{
		{key: s.EarL, right: false},
		{key: s.EarR, right: true},
	}
	for _, ear := range ears {
		sp, ok := earSprites[ear.key]
		if !ok {
			sp = earSprites["up"]
		}
		for j, row := range sp.rows {
			for i := 0; i < len(row); i++ {
				ch := row[i]
				if ch == '.' {
					continue
				}
				c := sp.ox + i
				if ear.right {
					c = 25 - c
				}
				if !s.Face && ch == 'P' {
					ch = 'O'
				}
				buf.set(c, j+sp.oy, ch)
			}
		}
	}

	if s.Face {
		fy := s.FY
		paintInside := func(i, j int, ch byte) {
			if skullInside(i, j) {
				buf.set(i, j, ch)
			}
		}
		drawMask := func(rows []string, x, y int) {
			for j, row := range rows {
				for i := 0; i < len(row); i++ {
					if row[i] != '.' {
						paintInside(x+i, y+j, row[i])
					}
				}
			}
		}

		center := 12.5 + float64(sh) + float64(s.EX)*0.5
		for j := 14; j < 22; j++ {
			for i := 0; i < 26; i++ {
				if !skullInside(i, j) || skullRows[j-3][i] == 'C' {
					continue
				}
				d := math.Abs(float64(i) - center)
				bump := 0
				if d < 2.6 {
					bump = 2
				} else if d < 4.6 {
					bump = 1
				} else if i < 4 || i > 21 {
					bump = 1
				}
				bound := 17 - bump + fy
				if j >= bound && !(j == 16 && (i == 1 || i == 24)) {
					buf.set(i, j, 'W')
				}
			}
		}

		baseEyeY := 17 + fy + clampInt(s.EY, -1, 1)
		leftStart := 5 + sh + s.EX
		rightStart := 17 + sh + s.EX
		if !s.NoBlush {
			blushY := 19
			if fy > 0 {
				blushY = 20
			}
			blush := []string{"PP", "PP"}
			drawMask(blush, clampInt(4+sh, 2, 9), blushY)
			drawMask(blush, clampInt(20+sh, 15, 22), blushY)
		}

		lx := clampInt(leftStart, 3, 12)
		rx := clampInt(rightStart, 10, 19)
		drawEye := func(kind string, x int, right bool) {
			rows, ok := eyeSprites[kind]
			if !ok {
				rows = eyeSprites["open"]
			}
			far := lx < 4
			if right {
				far = rx > 18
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
			if len(rows[0]) == 5 {
				if right {
					if far {
						x--
					}
				} else if !far {
					x--
				}
			}
			wideShift := 0
			if kind == "wide" {
				wideShift = 1
			}
			drawMask(rows, x, baseEyeY-len(rows)+1+wideShift)
		}

		eyeL, eyeR := s.Eyes, s.Eyes
		switch s.Eyes {
		case "winkL":
			eyeL, eyeR = "happy", "open"
		case "winkR":
			eyeL, eyeR = "open", "happy"
		}
		drawEye(eyeL, lx, false)
		drawEye(eyeR, rx, true)

		nx := 12 + sh + (turn / 2)
		if s.EX != 0 {
			nx += signInt(s.EX)
		}
		drawMask([]string{"EE"}, nx, 17+fy)
		var mouth []string
		if fy > 0 && s.Mouth == 0 {
			mouth = mouthSprites[7]
		} else if s.Mouth >= 0 && s.Mouth < len(mouthSprites) {
			mouth = mouthSprites[s.Mouth]
		} else {
			mouth = mouthSprites[0]
		}
		drawMask(mouth, nx-1, 19+fy)
	}

	q := float64(s.Tilt) * 0.15
	dst := newOrderedCellMap(len(buf.entries))
	for _, e := range buf.entries {
		if e.deleted {
			continue
		}
		y := e.y + jsRound((float64(e.x)-12.5)*q)
		x := e.x - jsRound((float64(y)-14.0)*q)
		dst.set(x, y, e.ch)
	}
	if s.Tilt != 0 {
		snapshot := make([]cellKey, 0, len(dst.entries))
		for _, e := range dst.entries {
			if !e.deleted {
				snapshot = append(snapshot, cellKey{x: e.x, y: e.y})
			}
		}
		for _, k := range snapshot {
			neighbors := 0
			if dst.has(k.x, k.y+1) {
				neighbors++
			}
			if dst.has(k.x, k.y-1) {
				neighbors++
			}
			if dst.has(k.x+1, k.y) {
				neighbors++
			}
			if dst.has(k.x-1, k.y) {
				neighbors++
			}
			if neighbors < 2 {
				dst.del(k.x, k.y)
			}
		}
	}
	for _, e := range dst.entries {
		if e.deleted {
			continue
		}
		ch := e.ch
		if s.Tilt != 0 && ch != 'E' {
			if !dst.has(e.x, e.y-1) || !dst.has(e.x, e.y+1) || !dst.has(e.x+1, e.y) || !dst.has(e.x-1, e.y) {
				ch = 'K'
			}
		}
		g.set(baseX+e.x, baseY+e.y, ch)
	}
}
