// morph.go 让一段短文字在内容变化时平滑过渡：只有数字变了就逐位滚动，其余情况旧字淡出、新字移入。
package figure

import (
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

const (
	morphTime  = 380 * time.Millisecond
	morphShift = float32(0.38) // 换字时上下移动的距离，占字号的比例
	morphOut   = float32(0.56) // 旧字在前半程淡完，新字随后才看得清，两组字不会糊在一起
	morphIn    = float32(0.14) // 新字从这里开始出现

	rollTime  = 560 * time.Millisecond // 从最后一次变化到完全停稳
	rollPace  = 18.0                   // 滚动快慢；临界阻尼，不会冲过头再弹回
	rollPitch = float32(0.56)          // 上下相邻两个数字的距离，占字号的比例
	rollFade  = 0.86                   // 离开多远完全看不见，以相邻两个数字的距离为 1

	rapidGap = 160 * time.Millisecond // 两次变化隔得比这还近就算连着在变
)

// Pace 分辨一次性的变化和连着在变：拖动、按住方向键、播放时隔几帧就变一次，显示必须直接跟上，过渡只会让它落在手的后面。
type Pace struct{ last time.Time }

// Rapid 记下此刻的一次变化，并报告它是否紧接着上一次。
func (p *Pace) Rapid(now time.Time) bool {
	rapid := !p.last.IsZero() && now.Sub(p.last) < rapidGap
	p.last = now
	return rapid
}

// Decimals 记住一个读数出现过几位小数（最多记两位），之后位数不足时补零：拖动经过 36 时写成 36.0，后面的单位不会左右跳。
type Decimals struct{ most int }

// Hold 返回补齐位数后的文字；开头不是数字时原样返回。
func (d *Decimals) Hold(text string) string {
	at := numeral.FindStringSubmatchIndex(text)
	if at == nil || at[0] > 0 {
		return text
	}
	frac := max(0, at[7]-at[6]-1)
	d.most = max(d.most, min(2, frac))
	if frac >= d.most {
		return text
	}
	pad := strings.Repeat("0", d.most-frac)
	if frac == 0 {
		pad = "." + pad
	}
	return text[:at[1]] + pad + text[at[1]:]
}

// MorphSpec 描述一段会平滑过渡的文字；靠左排，放不下时换行。
type MorphSpec struct {
	Key        string
	Text       func() string
	Font       []s.Attr // 字号以外的字体样式：字重、行高、数字等宽
	Size       float32
	Ink        func(theme.Palette) s.Color
	Before     func() bool // 往回看时新字从上方落下；为空时总从下方升起
	Still      func() bool // 为真时直接换，如内容还在生成、正被拖动；为空时只在连着变化时直接换
	NumberOnly bool        // 只有数字变化才过渡，其余直接换
	End        bool        // 靠右对齐：位数变化时右边不动
	Selectable bool
}

// departing 是正在淡出的旧字；head、tail 是与接替它的文字相同的首尾字数，这两段由新文字接着显示。
type departing struct {
	text       string
	start      time.Time
	show       float32
	y          float32
	dir        float32
	head, tail int
}

type morph struct {
	spec  MorphSpec
	font  s.Attr
	text  string
	start time.Time
	dir   float32
	head  int
	tail  int
	slide float32 // 结尾那段开始滑动时离新位置多远
	gone  []departing
	wheel []slot // 逐位滚动中的各格；为空表示不在滚动
	last  time.Time
	pace  Pace
}

// Morph 渲染一段会平滑过渡的文字。停下时就是普通文字，过渡途中由盖在上面的一层代画，读屏始终读到最新内容。
func Morph(spec MorphSpec) ui.Element {
	c, pal := ui.Current(), theme.Reader()
	m := &morph{spec: spec, text: ui.Untrack(spec.Text), font: s.Of(append([]s.Attr{s.FontSize(spec.Size)}, spec.Font...)...)}
	still := ui.NewMemo(theme.ReducedOf(pal))
	moving := ui.NewAnimated(1, ui.Animation{Duration: rollTime, Ease: ui.Linear})
	var over ui.Element
	box := ui.Box().Key(spec.Key).Style(s.MinWidth(0)).Children(func() {
		text := ui.Text(spec.Text).Style(m.font, s.MinWidth(0), s.TextColor(theme.ColorOf(pal, spec.Ink)), ui.LiveOpacity(func() float32 {
			if moving.Get() < 1 {
				return 0
			}
			return 1
		}))
		if spec.Selectable {
			text.Selectable()
		}
		over = ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Bottom(0)).IgnoreInput(true)
		over.Draw(func(p *ui.Painter, r ui.Rect) {
			if moving.Peek() < 1 {
				m.paint(p, r, spec.Ink(pal.Peek()))
			}
		})
	})
	theme.RepaintOn(over, pal)
	ui.Watch(spec.Text, func(next, _ string) {
		if next == m.text { // 挂载时的首次回调
			return
		}
		plain := m.pace.Rapid(c.Now()) || still.Peek() || spec.Still != nil && ui.Untrack(spec.Still)
		if plain || !m.change(next, c.Now(), moving.Peek() >= 1, func(text string) *ui.TextLayout { return c.ShapeText(text, m.font, 0) }) {
			m.text = next
			moving.Jump(1)
			return
		}
		moving.Jump(0)
		moving.Set(1)
		over.Repaint()
	})
	return box
}

// change 从此刻的样子过渡到新文字；settled 表示上一次过渡已经停稳。报告是否需要过渡。
func (m *morph) change(next string, now time.Time, settled bool, shape func(string) *ui.TextLayout) bool {
	if settled {
		m.start, m.gone, m.wheel, m.slide = time.Time{}, nil, nil, 0
	}
	if m.text == "" || next == "" {
		return false
	}
	if len(m.gone) == 0 && m.roll(next, now, shape) {
		return true
	}
	if m.spec.NumberOnly {
		return false
	}
	m.wheel = nil
	m.swap(next, now, shape)
	return true
}

func (m *morph) paint(p *ui.Painter, r ui.Rect, ink s.Color) {
	p.AnimationFrame()
	if len(m.wheel) > 0 {
		m.step(p.Now())
		if lay := p.ShapeText(m.text, m.font, r.W+0.5); len(lay.Lines) > 1 { // 折了行就没有固定的数位可滚
			p.Text(lay, r.X, r.Y, ink)
			return
		}
		m.paintWheel(p, r, ink)
		return
	}
	m.paintSwap(p, r, ink)
}

// slot 是滚动文字里的一格：一位数字、一个符号，或夹在数字之间没变的文字。
type slot struct {
	key, glyph string
	digit      bool
	x          spring // 格子中点的横向位置；靠右对齐时从右边算起
	pos        spring // 数字转到了哪一位，个位数即为当前数字
	show       spring
}

// spring 是临界阻尼弹簧：中途改目标时接着当前速度走，不会顿一下。
type spring struct{ at, speed, to float64 }

func resting(at float64) spring { return spring{at: at, to: at} }

func (v *spring) step(dt float64) {
	gap, decay := v.at-v.to, math.Exp(-rollPace*dt)
	push := (v.speed + rollPace*gap) * dt
	v.at, v.speed = v.to+(gap+push)*decay, (v.speed-rollPace*push)*decay
}

// piece 是切开后的一小段文字，at 是它在原文里从第几个字开始；数字的 digit 为 0 到 9，其余为 -1。
type piece struct {
	key, text string
	at, digit int
	number    int // 属于第几个数，不属于任何数时为 -1
}

var numeral = regexp.MustCompile(`([-+\x{2212}]?)([0-9][0-9,]*)(\.[0-9]+)?`)

// pieces 把文字切成数字的每一位和其余部分。每一位按离小数点的距离编号，位数变了也对得上同一位；
// words 是去掉数字后剩下的文字，values 是各个数不计正负的大小。
func pieces(text string) (out []piece, words string, values []float64) {
	var rest strings.Builder
	at, done := 0, 0 // 已切到第几个字、第几个字节
	add := func(key, part string, digit, number int) {
		if part != "" {
			out = append(out, piece{key: key, text: part, at: at, digit: digit, number: number})
			at += len([]rune(part))
		}
	}
	word := func(part string) {
		add("word"+strconv.Itoa(len(values)), part, -1, -1)
		rest.WriteString(part)
	}
	for _, m := range numeral.FindAllStringSubmatchIndex(text, -1) {
		if joined := m[0] > 0 && m[3] > m[2] && isDigit(text[m[0]-1]); joined { // 如 12-31，中间是连字符
			m[0], m[2] = m[3], m[3]
		}
		word(text[done:m[0]])
		n, id := len(values), strconv.Itoa(len(values))
		add(id+"sign", text[m[2]:m[3]], -1, n)
		whole := text[m[4]:m[5]]
		place := len(whole) - strings.Count(whole, ",")
		for i := range len(whole) {
			if whole[i] == ',' {
				add(id+"comma"+strconv.Itoa(place), ",", -1, n)
				continue
			}
			place--
			add(id+"digit"+strconv.Itoa(place), whole[i:i+1], int(whole[i]-'0'), n)
		}
		if m[6] >= 0 {
			for i, r := range text[m[6]:m[7]] {
				if i == 0 {
					add(id+"point", ".", -1, n)
					continue
				}
				add(id+"digit"+strconv.Itoa(-i), string(r), int(r-'0'), n)
			}
		}
		value, _ := strconv.ParseFloat(strings.ReplaceAll(text[m[4]:m[1]], ",", ""), 64)
		values, done = append(values, value), m[1]
		rest.WriteByte(0)
	}
	word(text[done:])
	return out, rest.String(), values
}

func isDigit(b byte) bool { return b >= '0' && b <= '9' }

// roll 在只有数字变化时逐位滚到新数字：数值（不计正负）变大往上滚，变小往下滚；报告是否适用。
func (m *morph) roll(next string, now time.Time, shape func(string) *ui.TextLayout) bool {
	was, oldWords, from := pieces(m.text)
	is, words, to := pieces(next)
	old, lay := shape(m.text), shape(next)
	if len(to) == 0 || words != oldWords || len(old.Lines) != 1 || len(lay.Lines) != 1 {
		return false
	}
	if len(m.wheel) == 0 {
		for _, part := range was {
			m.wheel = append(m.wheel, m.slotOf(part, old, shape))
		}
	}
	wheel := make([]slot, 0, len(is)+2)
	for _, part := range is {
		dir := 1.0
		if part.number >= 0 && to[part.number] < from[part.number] {
			dir = -1
		}
		goal := m.slotOf(part, lay, shape)
		i := slices.IndexFunc(m.wheel, func(c slot) bool { return c.key == part.key })
		if i < 0 { // 多出来的一位：滚进来的同时淡入
			goal.show.at, goal.pos.at = 0, goal.pos.to-dir
			wheel = append(wheel, goal)
			continue
		}
		c := m.wheel[i]
		m.wheel = slices.Delete(m.wheel, i, i+1)
		c.glyph, c.x.to, c.show.to = goal.glyph, goal.x.to, 1
		c.turn(part.digit, dir)
		wheel = append(wheel, c)
	}
	for _, c := range m.wheel { // 少掉的位原地淡出
		c.show.to = 0
		wheel = append(wheel, c)
	}
	m.wheel, m.text, m.last = wheel, next, now
	return true
}

func (m *morph) slotOf(part piece, lay *ui.TextLayout, shape func(string) *ui.TextLayout) slot {
	left, _, _ := lay.Caret(part.at)
	if m.spec.End {
		left -= lay.Width
	}
	return slot{
		key: part.key, glyph: part.text, digit: part.digit >= 0,
		x: resting(float64(left + shape(part.text).Width/2)), pos: resting(float64(max(0, part.digit))), show: resting(1),
	}
}

// turn 让这一位朝 dir 的方向转到 digit；连续变化时最多差一圈，不会越攒越多。
func (c *slot) turn(digit int, dir float64) {
	if !c.digit {
		return
	}
	c.pos.to += dir * wrapTen(dir*(float64(digit)-c.pos.to))
	c.pos.at += 10 * math.Trunc((c.pos.to-c.pos.at)/10)
}

func wrapTen(v float64) float64 { return v - 10*math.Floor(v/10) }

func (m *morph) step(now time.Time) {
	dt := min(0.05, max(0, now.Sub(m.last).Seconds()))
	m.last = now
	for i := range m.wheel {
		c := &m.wheel[i]
		c.x.step(dt)
		c.pos.step(dt)
		c.show.step(dt * 1.6) // 多出或少掉的位、正负号早一点让出位置
	}
	m.wheel = slices.DeleteFunc(m.wheel, func(c slot) bool { return c.show.to == 0 && c.show.at < 0.01 })
}

func (m *morph) paintWheel(p *ui.Painter, r ui.Rect, ink s.Color) {
	base := p.ShapeText(m.text, m.font, 0).Lines[0].Baseline
	left := r.X
	if m.spec.End {
		left += r.W
	}
	draw := func(glyph string, x, y, show float64) {
		if show <= 0.004 {
			return
		}
		lay := p.ShapeText(glyph, m.font, 0)
		p.Text(lay, left+float32(x)-lay.Width/2, r.Y+base-lay.Lines[0].Baseline+float32(y), ink.Alpha(float32(show)))
	}
	pitch := float64(min(rollPitch*m.spec.Size, 9+0.18*m.spec.Size)) // 大字少滚一点，不碰到上下两行
	for _, c := range m.wheel {
		show := max(0, min(1, c.show.at))
		if !c.digit {
			draw(c.glyph, c.x.at, 0, show)
			continue
		}
		for n := math.Floor(c.pos.at); n <= math.Floor(c.pos.at)+1; n++ {
			off := n - c.pos.at
			seen := 1 - float64(smooth(float32(math.Abs(off)/rollFade)))
			draw(strconv.Itoa(int(wrapTen(n))), c.x.at, off*pitch, show*seen)
		}
	}
}

// arrival 返回新字此刻的显示程度与离位距离（以移动总距离为 1）。
func (m *morph) arrival(now time.Time) (show, off float32) {
	k := float32(now.Sub(m.start).Seconds() / morphTime.Seconds())
	if m.start.IsZero() || k >= 1 {
		return 1, 0
	}
	k = max(0, k)
	rest := 1 - k
	return smooth((k - morphIn) / (1 - morphIn)), rest * rest * rest
}

func smooth(k float32) float32 {
	k = max(0, min(1, k))
	return k * k * (3 - 2*k)
}

// swap 换成新文字，并从旧文字此刻的样子接着过渡，拖动时连续换字也不会闪。
func (m *morph) swap(next string, now time.Time, shape func(string) *ui.TextLayout) {
	old := m.text
	show, off := m.arrival(now)
	m.text = next
	dir := float32(1)
	if m.spec.Before != nil && m.spec.Before() {
		dir = -1
	}
	from, to := []rune(old), []rune(next)
	head, tail := sharedEnds(from, to)
	m.gone = append(m.gone, departing{text: old, start: now, show: show, y: m.dir * off, dir: dir, head: head, tail: tail})
	if len(m.gone) > 3 {
		m.gone = m.gone[len(m.gone)-3:]
	}
	was, _, _ := shape(old).Caret(len(from) - tail)
	is, _, _ := shape(next).Caret(len(to) - tail)
	m.slide = was + m.slide*off - is
	m.start, m.dir, m.head, m.tail = now, dir, head, tail
}

// sharedEnds 返回两段文字相同的开头与结尾各有几个字；不从组合字符中间断开。
func sharedEnds(a, b []rune) (head, tail int) {
	n := min(len(a), len(b))
	for head < n && a[head] == b[head] {
		head++
	}
	for head > 0 && (joins(a, head) || joins(b, head)) {
		head--
	}
	for tail < n-head && a[len(a)-1-tail] == b[len(b)-1-tail] {
		tail++
	}
	for tail > 0 && (joins(a, len(a)-tail) || joins(b, len(b)-tail)) {
		tail--
	}
	return head, tail
}

func joins(text []rune, at int) bool {
	return at < len(text) && (unicode.Is(unicode.M, text[at]) || text[at] == '\u200d' || at > 0 && text[at-1] == '\u200d')
}

func (m *morph) paintSwap(p *ui.Painter, r ui.Rect, ink s.Color) {
	lay := p.ShapeText(m.text, m.font, r.W+0.5)
	show, off := m.arrival(p.Now())
	shift := m.spec.Size * morphShift
	size := len([]rune(m.text))
	head, tail := m.head, m.tail
	if len(lay.Lines) > 1 { // 换行后首尾位置对不上，整段一起换
		head, tail = 0, 0
	}
	now := p.Now()
	m.gone = slices.DeleteFunc(m.gone, func(g departing) bool { return now.Sub(g.start) >= morphTime })
	for _, g := range m.gone {
		k := smooth(float32(now.Sub(g.start).Seconds()/morphTime.Seconds()) / morphOut)
		old, n := p.ShapeText(g.text, m.font, r.W+0.5), len([]rune(g.text))
		from, to := g.head, n-g.tail
		if len(lay.Lines) > 1 || len(old.Lines) > 1 {
			from, to = 0, n
		}
		paintRunes(p, old, r.X, r.Y+(g.y-g.dir*k)*shift, ink.Alpha(g.show*(1-k)), from, to)
	}
	paintRunes(p, lay, r.X, r.Y, ink, 0, head)
	paintRunes(p, lay, r.X, r.Y+m.dir*off*shift, ink.Alpha(show), head, size-tail)
	paintRunes(p, lay, r.X+m.slide*off, r.Y, ink, size-tail, size)
}

// paintRunes 只画排好的文字里 from 到 to 之间的字，其余位置留空。
func paintRunes(p *ui.Painter, lay *ui.TextLayout, x, y float32, ink s.Color, from, to int) {
	if from >= to {
		return
	}
	hidden := ink.Alpha(0)
	p.TextColored(lay, x, y, ink, func(i int) (s.Color, bool) { return hidden, i < from || i >= to })
}

const (
	settleTime  = 260 * time.Millisecond
	settleShift = float32(5)
)

// settle 按 key 重建一段内容，换上来的内容柔和浮现；第一次显示时直接就位。
func settle[K comparable](pal ui.Reader[theme.Palette], key func() K, build func(K)) {
	shown := false
	reduced := theme.ReducedOf(pal)
	ui.DynamicOn(key, func(at K) {
		rise := ui.NewAnimated(1, ui.Animation{Duration: settleTime, Ease: ui.EaseOut})
		if shown && !ui.Untrack(reduced) {
			rise.Jump(0)
			rise.Set(1)
		}
		shown = true
		ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space4), ui.LiveOpacity(rise),
			ui.LivePose(func() s.Transform { return s.Transform{Y: (1 - rise.Get()) * settleShift} })).Children(func() { build(at) })
	})
}
