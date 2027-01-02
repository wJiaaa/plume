// cards_view.go 渲染单词卡片：一叠卡片一次看一张，点卡片翻面，标记认识与否后换下一张，过完一轮给出小结。
package quiz

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// DeckLabels 是单词卡片自带的文案；{n}、{count} 为占位符。
type DeckLabels struct {
	Hint         string
	Known        string
	Unknown      string
	Position     string // 含 {n} 与 {count}
	Summary      string // 含 {n} 与 {count}
	Practice     string // 含 {n}
	Restart      string
	Remaining    string
	SpeakWord    string
	SpeakExample string
	StopSpeak    string
}

// WithDefaults 用中性英文缺省文案补齐空白项，供脱离宿主语言包的渲染使用。
func (l DeckLabels) WithDefaults() DeckLabels {
	for _, it := range []struct {
		dst *string
		def string
	}{
		{&l.Hint, "Tap to see the meaning"},
		{&l.Known, "I know it"},
		{&l.Unknown, "Don't know"},
		{&l.Position, "{n} / {count}"},
		{&l.Summary, "{n} of {count} remembered"},
		{&l.Practice, "Practice the {n} you missed"},
		{&l.Restart, "Start over"},
		{&l.Remaining, "Still learning"},
		{&l.SpeakWord, "Pronounce word"},
		{&l.SpeakExample, "Pronounce example"},
		{&l.StopSpeak, "Stop speaking"},
	} {
		if *it.dst == "" {
			*it.dst = it.def
		}
	}
	return l
}

// DeckSpec 描述卡片渲染所需的数据读取器与写回回调。
type DeckSpec struct {
	Key          string
	Deck         func() Deck
	Progress     func() DeckProgress
	SetProgress  func(DeckProgress)
	Interactive  func() bool
	Labels       DeckLabels
	RenderRich   func(key, markdown string)
	Swap         func(key string, text func() string) // 渲染一段会平滑换字的次要小字；为空时直接换
	Speech       *DeckSpeech                          // 可选外置发音能力；为空或不可用时不渲染播放按钮
	SpeechPrefix string                               // 本卡片组发音条目的稳定前缀；为空时回落至 Key 哈希
}

const (
	flipDuration  = 460 * time.Millisecond
	nextDuration  = 420 * time.Millisecond
	flipDegrees   = float32(180)
	flipDistance  = float32(1500) // 透视距离，越小翻转时近大远小越明显
	flipShrink    = float32(0.06) // 转到侧面时略微退后，边角不会伸到标题和按钮上
	cardMaxWidth  = float32(520)
	cardRadius    = theme.CornerRadius + 8
	cardMinHeight = float32(232)
	cardMaxHeight = float32(440)
	cardPadding   = theme.Space24 + theme.Space8
	cardPeek      = float32(7) // 后一张卡片在下方露出的高度
	maxPeek       = 2
	peekInset     = theme.Space12 // 后一张卡片比前一张每边窄多少
	flyDistance   = float32(300)
	flyDegrees    = float32(6)
	soundSize     = float32(17)
	exampleSize   = float32(15)
	markHeight    = float32(44)
	meterHeight   = float32(3)
	maxSegments   = 24 // 卡片更多时进度改为一整条
)

// 正面与释义从大到小依次试，取第一个放得下一行的字号；都放不下时用最小的并换行。
var (
	frontSizes = []float32{44, 36, 28, 22, 18}
	backSizes  = []float32{24, 20, 17}
)

type deckView struct {
	spec  DeckSpec
	pal   ui.Reader[theme.Palette]
	inner func() float32 // 卡片内可用宽度
	tall  func() float32 // 卡片高度，整组一致

	gone *ui.Signal[departed]
	fly  *ui.Animated
}

// cardSlot 标识当前画面；换卡、换轮或进入小结时整块重建，避免新卡沿用上一张的翻转角度而露出背面。
type cardSlot struct {
	idx, pos, count int
	done            bool
}

// departed 是刚标记完、正在移走的卡片；认识的向右，不认识的向左。
type departed struct {
	card        Card
	known, back bool
}

// DeckView 渲染一组单词卡片。
func DeckView(spec DeckSpec) ui.Element {
	spec.Labels = spec.Labels.WithDefaults()
	v := &deckView{
		spec: spec, pal: theme.Reader(),
		gone: ui.NewSignal(departed{}), fly: ui.NewAnimated(1, ui.Animation{Duration: nextDuration, Ease: ui.EaseInOut}),
	}
	root := ui.Column().Key(spec.Key).Style(s.Width(s.Fill), s.Align(s.Center))
	size := root.Size()
	v.inner = ui.NewMemo(func() float32 { return min(size.Get().Width, cardMaxWidth) - 2*cardPadding }).Get
	v.tall = ui.NewMemo(func() float32 { return measureCards(spec.Deck().Cards, v.inner(), v.speechEnabled()) }).Get
	ui.OnCleanup(v.stopDeckSpeech)
	slot := ui.NewMemo(func() cardSlot {
		idx, pos, count, ok := spec.Deck().Current(spec.Progress())
		return cardSlot{idx: idx, pos: pos, count: count, done: !ok}
	})
	root.Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.MaxWidth(cardMaxWidth), s.Gap(theme.Space12)).Children(func() {
			v.header(slot.Get)
			ui.DynamicOn(slot.Get, func(at cardSlot) {
				switch {
				case at.count == 0:
				case at.done:
					v.summary()
				default:
					v.card(at)
				}
			})
		})
	})
	return root
}

func (v *deckView) at(idx int) Card {
	if cards := v.spec.Deck().Cards; idx < len(cards) {
		return cards[idx]
	}
	return Card{}
}

func (v *deckView) locked() bool { return v.spec.Interactive == nil || !v.spec.Interactive() }

func (v *deckView) commit(next func(Deck, DeckProgress) DeckProgress) {
	if v.spec.SetProgress != nil {
		v.spec.SetProgress(next(ui.Untrack(v.spec.Deck), ui.Untrack(v.spec.Progress)))
	}
}

// header 显示标题、当前位置和逐张的进度：认识的绿、不认识的黄、正在看的深、没看的浅。
func (v *deckView) header(slot func() cardSlot) {
	ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space12), s.Align(s.Center)).Children(func() {
		ui.Text(func() string { return v.spec.Deck().Title }).Style(s.Grow(1), s.Basis(0), s.MinWidth(0),
			s.FontSize(theme.FontH3), s.FontWeight(theme.WeightSemibold), s.TextColor(s.Palette.Text))
		position := func() string {
			at := slot()
			return fill(v.spec.Labels.Position, "{n}", strconv.Itoa(min(at.pos+1, at.count)), "{count}", strconv.Itoa(at.count))
		}
		if v.spec.Swap != nil {
			v.spec.Swap(v.spec.Key+"-position", position)
			return
		}
		ui.Text(position).Style(s.NoShrink(true), s.FontSize(theme.FontSmall), s.FontFeatures("tnum"), s.TextColor(s.Palette.TextMuted))
	})
	ui.DynamicOn(func() int { return slot().count }, func(count int) {
		if count < 2 { // 只有一张时也留出这一行的高度，第二张写出来时卡片不会往下挪
			ui.Box().Style(s.Height(meterHeight))
			return
		}
		ui.Row().Key(v.spec.Key+"-meter").Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
			if count > maxSegments {
				v.segment(func(cur theme.Palette) s.Color { return cur.InkMuted }, func() float32 { return float32(slot().pos) })
				v.segment(restInk, func() float32 { return float32(count - slot().pos) })
				return
			}
			for i := range count {
				v.segment(func(cur theme.Palette) s.Color { return v.segmentInk(cur, slot(), i) }, func() float32 { return 1 })
			}
		})
	})
}

func (v *deckView) segment(ink func(theme.Palette) s.Color, share func() float32) {
	ui.Box().Style(s.Grow(share), s.Basis(0), s.MinWidth(0), s.Height(meterHeight), s.Radius(meterHeight/2), theme.HoverOf(v.pal),
		theme.StyleOf(v.pal, func(cur theme.Palette) s.Attr { return s.Background(ink(cur)) }))
}

func restInk(cur theme.Palette) s.Color { return cur.Ink.Alpha(theme.Lerp(0.10, 0.16, cur.DarkMix)) }

func (v *deckView) segmentInk(cur theme.Palette, at cardSlot, i int) s.Color {
	p := v.spec.Progress()
	round := v.spec.Deck().round(p)
	switch {
	case i >= len(round) || i > at.pos:
		return restInk(cur)
	case i == at.pos:
		return cur.Ink.Alpha(0.62)
	case p.Marks[questionKey(round[i])]:
		return cur.Ok
	}
	return cur.Warning
}

// hairline 画一条细分隔线；用墨色取透明度，深色纸面上也看得见。
func (v *deckView) hairline(attrs ...s.Attr) {
	ui.Box().PassThrough(true).Style(append(attrs, s.Width(s.Fill), s.Height(1), theme.StyleOf(v.pal, func(cur theme.Palette) s.Attr {
		return s.Background(cur.Ink.Alpha(theme.Lerp(0.10, 0.15, cur.DarkMix)))
	}))...)
}

func fitFont(sizes []float32, text string, inner float32) float32 {
	for _, size := range sizes {
		if ui.ShapeText(text, s.Of(s.FontSize(size), s.FontWeight(theme.WeightSemibold)), 0).Width <= inner {
			return size
		}
	}
	return sizes[len(sizes)-1]
}

// measureCards 取所有卡片正反面中最高的一面作为统一高度，翻面与换卡时下方内容不动。
func measureCards(cards []Card, inner float32, withSpeak bool) float32 {
	if inner < 40 {
		return cardMinHeight
	}
	tall := func(text string, size, line, gap, width float32) float32 {
		if text == "" {
			return 0
		}
		return ui.ShapeText(text, s.Of(s.FontSize(size), s.LineHeight(line)), width).Height + gap
	}
	backLineW := inner
	if withSpeak {
		backLineW = max(80, inner-speakButtonSize-theme.Space8)
	}
	need := cardMinHeight
	for _, c := range cards {
		subH := tall(c.Sub, soundSize, 1.5, theme.Space8, inner)
		if withSpeak {
			subH = max(subH, speakButtonSize+theme.Space8)
		}
		front := tall(c.Front, fitFont(frontSizes, c.Front, inner), 1.3, 0, inner) + subH + 2*theme.HeightSM
		back := max(tall(c.Front+"  "+c.Sub, soundSize, 1.5, 0, backLineW), speakButtonSize) + tall(c.Meaning(), fitFont(backSizes, c.Meaning(), inner), 1.4, theme.Space8, inner)
		if c.Example != "" {
			back += 2*theme.Space16 + max(tall(c.Example, exampleSize, 1.6, 0, backLineW), speakButtonSize) + tall(c.Translation, theme.FontTitle, 1.6, theme.Space4, inner)
		}
		need = max(need, front+2*cardPadding, back+2*cardPadding)
	}
	return min(cardMaxHeight, need)
}

// paper 是卡片纸面：浅色靠细边和柔和投影与正文区分，深色靠略亮的底色；depth 越大越靠后，投影也越轻。
func paper(cur theme.Palette, depth float32) s.Attr {
	base := cur.Shell.Mix(cur.Ink, theme.Lerp(0.014*depth, 0.075-0.018*depth, cur.DarkMix))
	near := 1 / (1 + depth)
	return s.Of(s.Background(base), s.BorderWidth(1), s.BorderColor(cur.Ink.Alpha(theme.Lerp(0.09, 0.12, cur.DarkMix))),
		s.Shadow(
			s.BoxShadow{Y: 1, Blur: 2, Color: s.RGBA(0, 0, 0, theme.Lerp(0.04, 0.18, cur.DarkMix))},
			s.BoxShadow{Y: 4, Blur: 10, Color: s.RGBA(0, 0, 0, theme.Lerp(0.035, 0.14, cur.DarkMix)*near)},
			s.BoxShadow{Y: 10, Blur: 24, Spread: -10, Color: s.RGBA(0, 0, 0, theme.Lerp(0.12, 0.30, cur.DarkMix)*near)},
		))
}

// card 画当前卡片：下方露出后面几张的边缘，上面是正在移走的上一张；换卡时整叠一起往前挪一位。
func (v *deckView) card(at cardSlot) {
	still := ui.Untrack(theme.ReducedOf(v.pal))
	rise := ui.NewAnimated(1, ui.Animation{Duration: nextDuration, Ease: ui.EaseInOut})
	if at.pos > 0 && !still {
		rise.Jump(0)
		rise.Set(1)
	}
	stack := func() float32 { return v.tall() + maxPeek*cardPeek }
	ui.Box().Key(v.spec.Key+"-stack").Style(s.Width(s.Fill), s.Height(stack)).Children(func() {
		for depth := min(maxPeek, at.count-at.pos-1); depth > 0; depth-- {
			d := float32(depth)
			ui.Box().Style(s.Position(s.Absolute), s.Left(d*peekInset), s.Right(d*peekInset), s.Top(d*cardPeek), s.Height(v.tall), s.Radius(cardRadius),
				ui.LivePose(func() s.Transform { return v.behind(rise.Get(), d) }),
				ui.LiveOpacity(func() float32 {
					if depth == maxPeek { // 最后面这张是刚露出来的
						return rise.Get()
					}
					return 1
				}),
				theme.StyleOf(v.pal, func(cur theme.Palette) s.Attr { return paper(cur, d) }))
		}
		v.current(at, rise)
		ui.Show(func() bool { return v.fly.Get() < 1 }, v.leaving)
	})
	v.controls(still)
}

// behind 返回一张卡片从后一位挪到第 depth 位途中的位置与大小；rise 为进度。
func (v *deckView) behind(rise, depth float32) s.Transform {
	wide := v.inner() + 2*cardPadding - 2*depth*peekInset
	return s.Transform{Y: (1 - rise) * cardPeek, Scale: 1 - (1-rise)*2*peekInset/max(1, wide)}
}

func (v *deckView) current(at cardSlot, rise *ui.Animated) {
	turn := theme.AnimateToOrJump(func() float32 {
		if v.spec.Progress().Flipped {
			return 1
		}
		return 0
	}, ui.Animation{Duration: flipDuration, Ease: ui.EaseInOut}, theme.ReducedOf(v.pal))
	// 转过一半、卡片正好侧对时换内容，后半程再从另一侧转回正面，文字始终不会镜像。
	back := ui.NewMemo(func() bool { return turn.Get() >= 0.5 })
	cardHovered := ui.NewSignal(false)
	// 外层纸面容器承接 3D 翻转动画与纸面描边，内部把全卡翻卡热区与 PassThrough 内容层分层隔离：
	// 点击卡片空白或文字穿透到底层热区翻卡，点击卡片内播放按钮仅响应按钮自身，绝不误触发翻卡。
	ui.Box().Key(v.spec.Key+"-card-shell").Style(
		s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Height(v.tall), s.Radius(cardRadius), s.Perspective(flipDistance),
		s.RotateY(func() float32 {
			t := turn.Get()
			if t >= 0.5 {
				t--
			}
			return t * flipDegrees
		}),
		s.Scale(func() float32 { return 1 - flipShrink*float32(math.Sin(math.Pi*float64(turn.Get()))) }),
		ui.LivePose(func() s.Transform { return v.behind(rise.Get(), 0) }),
		theme.HoverOf(v.pal),
		s.Dynamic(func() s.Attr {
			cur := v.pal.Get()
			if cardHovered.Get() && !v.locked() {
				return s.Of(paper(cur, 0), s.BorderColor(cur.Ink.Alpha(theme.Lerp(0.20, 0.26, cur.DarkMix))))
			}
			return paper(cur, 0)
		}),
	).Children(func() {
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key: v.spec.Key + "-card",
			Label: func() string {
				c := v.at(at.idx)
				if back.Get() {
					return c.Back
				}
				return c.Front
			},
			Tone:         primitive.ToneBare,
			CustomRadius: cardRadius,
			Disabled:     v.locked,
			OnHover:      cardHovered.Set,
			OnClick: func() {
				v.commit(func(_ Deck, p DeckProgress) DeckProgress { return p.Flip() })
			},
			ExtraStyle: []s.Attr{s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Bottom(0)},
		})
		// 上一张大半移开之后文字才浮现，两张卡片的字不会叠在一起。
		ui.Column().PassThrough(true).Style(
			s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Bottom(0), s.Padding(cardPadding),
			ui.LiveOpacity(func() float32 { return ramp(rise.Get(), 0.4, 0.95) }),
		).Children(func() {
			ui.DynamicOn(back.Get, func(isBack bool) { v.face(ui.Untrack(func() Card { return v.at(at.idx) }), at.idx, isBack, at.pos) })
		})
	})
}

// ramp 把 v 在 from 到 to 之间的位置换算为 0 到 1。
func ramp(v, from, to float32) float32 { return min(1, max(0, (v-from)/(to-from))) }

// leaving 画正在移走的卡片，动画结束后移除。
func (v *deckView) leaving() {
	g := v.gone.Peek()
	side := float32(-1)
	if g.known {
		side = 1
	}
	ui.Box().Key(v.spec.Key+"-gone").Style(
		s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Height(v.tall), s.Padding(cardPadding), s.Radius(cardRadius),
		ui.LivePose(func() s.Transform {
			k := v.fly.Get()
			return s.Transform{X: side * k * flyDistance, Y: k * k * 18, Rotate: side * k * flyDegrees}
		}),
		ui.LiveOpacity(func() float32 { return 1 - ramp(v.fly.Get(), 0.12, 0.72) }),
		theme.StyleOf(v.pal, func(cur theme.Palette) s.Attr { return paper(cur, 0) }),
	).Children(func() { v.face(g.card, -1, g.back, -1) })
}

// face 画卡片的一面；pos 为 0 时在正面提示怎么翻面。
func (v *deckView) face(c Card, idx int, back bool, pos int) {
	ui.Column().PassThrough(true).Style(s.Width(s.Fill), s.Height(s.Fill), s.Justify(s.Center)).Children(func() {
		if back {
			v.backFace(c, idx)
			return
		}
		v.frontFace(c, idx, pos)
	})
}

func (v *deckView) text(key, text string, attrs ...s.Attr) {
	if v.spec.RenderRich != nil && needsRich(text) {
		ui.Box().PassThrough(true).Style(s.MinWidth(0), s.MaxWidth(s.Percent(100))).Children(func() {
			v.spec.RenderRich(key, text)
		})
		return
	}
	ui.Text(text).PassThrough(true).Style(append([]s.Attr{s.MinWidth(0), s.MaxWidth(s.Percent(100))}, attrs...)...)
}

func (v *deckView) frontFace(c Card, idx, pos int) {
	ui.Column().PassThrough(true).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
		v.text(v.spec.Key+"-front", c.Front, s.TextAlign(s.Center), s.FontSize(func() float32 { return fitFont(frontSizes, c.Front, v.inner()) }),
			s.LineHeight(1.25), s.LetterSpacing(-0.4), s.FontWeight(theme.WeightSemibold), s.TextColor(s.Palette.Text))
		if c.Sub != "" {
			ui.Row().PassThrough(true).Style(s.Align(s.Center), s.Justify(s.Center), s.Gap(theme.Space6), s.MaxWidth(s.Percent(100))).Children(func() {
				v.text(v.spec.Key+"-sub", c.Sub, s.TextAlign(s.Center), s.FontSize(soundSize), s.LineHeight(1.5), s.TextColor(s.Palette.TextMuted))
				v.speakButton(idx, c.Front, SpeakWord, "-front-speak")
			})
		} else {
			v.speakButton(idx, c.Front, SpeakWord, "-front-speak")
		}
	})
	// 只在第一张提示怎么翻面，之后不再重复；越过内边距贴近卡片底边，不和音标挤在一起。
	if pos == 0 && !ui.Untrack(v.spec.Progress).Started() {
		ui.Row().PassThrough(true).Style(
			s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(theme.Space16-cardPadding),
			s.Justify(s.Center), s.Align(s.Center), s.Gap(theme.Space6),
		).Children(func() {
			ui.Icon(icons.RefreshCw).PassThrough(true).Style(s.Width(12), s.Height(12), s.TextColor(s.Palette.TextMuted))
			ui.Text(v.spec.Labels.Hint).PassThrough(true).Style(s.FontSize(theme.FontCaption), s.TextColor(s.Palette.TextMuted))
		})
	}
}

// backFace 像词典条目一样排：单词和音标、释义、例句和译文；启用外置发音插件时在词头与例句行右侧各提供精致播放按钮。
func (v *deckView) backFace(c Card, idx int) {
	ui.Column().PassThrough(true).Style(s.Width(s.Fill)).Children(func() {
		ui.Row().PassThrough(true).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
			ui.Row().PassThrough(true).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Wrap(true), s.Gap(theme.Space8), s.Align(s.Baseline)).Children(func() {
				v.text(v.spec.Key+"-word", c.Front, s.FontSize(soundSize), s.LineHeight(1.5), s.FontWeight(theme.WeightSemibold), s.TextColor(s.Palette.Text))
				if c.Sub != "" {
					v.text(v.spec.Key+"-sound", c.Sub, s.FontSize(exampleSize), s.LineHeight(1.5), s.TextColor(s.Palette.TextMuted))
				}
			})
			v.speakButton(idx, c.Front, SpeakWord, "-back-word-speak")
		})
		ui.Box().PassThrough(true).Style(s.Height(theme.Space8))
		v.meaning(c)
		if c.Example == "" {
			return
		}
		v.hairline(s.Margin(theme.Space16, 0))
		ui.Row().PassThrough(true).Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(theme.Space8)).Children(func() {
			ui.Column().PassThrough(true).Style(s.Grow(1), s.Basis(0), s.MinWidth(0)).Children(func() {
				v.example(c)
			})
			v.speakButton(idx, c.Example, SpeakExample, "-back-example-speak")
		})
		if c.Translation != "" {
			v.text(v.spec.Key+"-translation", c.Translation, s.Margin(theme.Space4, 0, 0, 0), s.FontSize(theme.FontTitle), s.LineHeight(1.6), s.TextColor(s.Palette.TextMuted))
		}
	})
}

// meaning 显示释义，词性用小一号的浅色，不和释义抢。
func (v *deckView) meaning(c Card) {
	size := ui.NewMemo(func() float32 { return fitFont(backSizes, c.Meaning(), v.inner()) })
	attrs := []s.Attr{s.FontSize(size.Get), s.LineHeight(1.4), s.FontWeight(theme.WeightSemibold), s.TextColor(s.Palette.Text)}
	class := strings.TrimSuffix(c.Meaning(), c.Back)
	if class == "" || needsRich(c.Back) {
		v.text(v.spec.Key+"-back", c.Meaning(), attrs...)
		return
	}
	ui.RichText(func() {
		ui.Text(class).Style(s.FontSize(soundSize), s.FontWeight(theme.WeightRegular), s.TextColor(s.Palette.TextMuted))
		ui.Text(c.Back)
	}).PassThrough(true).Style(append(attrs, s.MinWidth(0), s.MaxWidth(s.Percent(100)))...)
}

// example 显示例句，并像用荧光笔那样把句中的单词标出来，便于一眼找到；不用蓝字，免得看成链接。
func (v *deckView) example(c Card) {
	attrs := []s.Attr{s.FontSize(exampleSize), s.LineHeight(1.6), s.TextColor(s.Palette.Text)}
	from := strings.Index(strings.ToLower(c.Example), strings.ToLower(c.Front))
	end := from + len(c.Front)
	if from < 0 || end > len(c.Example) || !strings.EqualFold(c.Example[from:end], c.Front) || needsRich(c.Example) {
		v.text(v.spec.Key+"-example", c.Example, attrs...)
		return
	}
	ui.RichText(func() {
		ui.Text(c.Example[:from])
		ui.Text(c.Example[from:end]).Style(s.FontWeight(theme.WeightMedium), s.Padding(0, 2), s.Radius(4), s.Background(theme.ColorOf(v.pal, func(cur theme.Palette) s.Color {
			return s.RGB(255, 204, 64).Alpha(theme.Lerp(0.38, 0.30, cur.DarkMix))
		})))
		ui.Text(c.Example[end:])
	}).PassThrough(true).Style(append(attrs, s.MinWidth(0), s.MaxWidth(s.Percent(100)))...)
}

func (v *deckView) controls(still bool) {
	mark := func(known bool) func() {
		return func() {
			v.stopDeckSpeech()
			p := ui.Untrack(v.spec.Progress)
			if idx, _, _, ok := ui.Untrack(v.spec.Deck).Current(p); ok && !still {
				v.gone.Set(departed{card: ui.Untrack(func() Card { return v.at(idx) }), known: known, back: p.Flipped})
				v.fly.Jump(0)
				v.fly.Set(1)
			}
			v.commit(func(d Deck, p DeckProgress) DeckProgress { return d.Mark(p, known) })
		}
	}
	v.row("-controls", func() {
		v.button("-unknown", v.spec.Labels.Unknown, icons.Close, primitive.ToneOutline, mark(false))
		v.button("-known", v.spec.Labels.Known, icons.Check, primitive.ToneOutline, mark(true))
	})
}

func (v *deckView) row(suffix string, build func()) {
	ui.Row().Key(v.spec.Key+suffix).Style(s.Width(s.Fill), s.Gap(theme.Space10)).Children(build)
}

// button 渲染卡片下方等宽的按钮；带图标时，颜色与上方进度一致，悬停时底色也带一点这个颜色。
func (v *deckView) button(suffix, label string, icon *ui.SVG, tone primitive.BoxTone, click func()) {
	mark := func(cur theme.Palette) s.Color {
		switch icon {
		case icons.Check:
			return readable(cur, cur.Ok)
		case icons.Close:
			return readable(cur, cur.Warning)
		}
		return cur.Ink
	}
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key: v.spec.Key + suffix, Label: func() string { return label }, Tone: tone, CustomRadius: theme.CornerRadius + 4, Height: markHeight,
		Padding: s.Padding(0, theme.Space12), Gap: theme.Space8, Align: s.Center, Justify: s.Center, Disabled: v.locked, OnClick: click,
		ExtraStyle: []s.Attr{s.Grow(1), s.Basis(0), s.MinWidth(0), theme.StyleOf(v.pal, func(cur theme.Palette) s.Attr {
			if tone != primitive.ToneOutline || v.locked() {
				return s.Of()
			}
			return s.Of(s.BorderColor(cur.Ink.Alpha(theme.Lerp(0.12, 0.18, cur.DarkMix))),
				s.Hover(s.BorderColor(mark(cur).Alpha(0.5)), s.Background(mark(cur).Alpha(theme.Lerp(0.05, 0.09, cur.DarkMix)))))
		})},
		Children: func(st primitive.InteractiveState) {
			if icon != nil {
				ui.Icon(icon).Style(s.Width(16), s.Height(16), s.NoShrink(true), s.TextColor(theme.ColorOf(v.pal, mark)))
			}
			ui.Text(label).Style(s.FontSize(theme.FontTitle), s.FontWeight(theme.WeightMedium), s.SingleLine(true), s.TextColor(st.Fg))
		},
	})
}

// summary 在一轮过完后列出还不熟的卡片，并给出再练和重来。
func (v *deckView) summary() {
	labels := v.spec.Labels
	deck, p := ui.Untrack(v.spec.Deck), ui.Untrack(v.spec.Progress)
	unknown := deck.Unknown(p)
	fresh := !ui.Untrack(v.fly.Settled) // 刚标记完最后一张时柔和出现；重新打开对话时直接就在那里
	ui.Column().Key(v.spec.Key+"-summary").Style(risingIn(fresh),
		s.Width(s.Fill), s.MinHeight(func() float32 { return v.tall() + maxPeek*cardPeek }), s.Justify(s.Center)).Children(func() {
		ui.Text(fill(labels.Summary, "{n}", strconv.Itoa(deck.Known(p)), "{count}", strconv.Itoa(len(deck.Cards)))).Style(
			s.FontSize(theme.FontDisplay), s.LineHeight(1.4), s.FontWeight(theme.WeightSemibold), s.FontFeatures("tnum"), s.TextColor(s.Palette.Text))
		if len(unknown) == 0 {
			return
		}
		ui.Text(labels.Remaining).Style(s.Margin(theme.Space16, 0, theme.Space8, 0), s.FontSize(theme.FontSmall), s.TextColor(s.Palette.TextMuted))
		for _, i := range slices.Clone(unknown) {
			v.missed(deck.Cards[i])
		}
	})
	v.row("-again", func() {
		v.button("-restart", labels.Restart, nil, primitive.ToneOutline, func() {
			v.stopDeckSpeech()
			v.commit(func(Deck, DeckProgress) DeckProgress { return DeckProgress{} })
		})
		if len(unknown) > 0 {
			v.button("-practice", fill(labels.Practice, "{n}", strconv.Itoa(len(unknown))), nil, primitive.TonePrimary, func() {
				v.stopDeckSpeech()
				v.commit(func(d Deck, p DeckProgress) DeckProgress { return d.Again(p) })
			})
		}
	})
}

// missed 是小结里一行还不熟的卡片：左边单词和音标，右边释义。
func (v *deckView) missed(c Card) {
	v.hairline()
	ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space16), s.Align(s.Baseline), s.Padding(theme.Space10, 0)).Children(func() {
		ui.Row().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Wrap(true), s.Gap(theme.Space8), s.Align(s.Baseline)).Children(func() {
			ui.Text(c.Front).Style(s.MinWidth(0), s.FontSize(theme.FontTitle), s.LineHeight(1.5), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text))
			if c.Sub != "" {
				ui.Text(c.Sub).Style(s.MinWidth(0), s.FontSize(theme.FontControl), s.LineHeight(1.5), s.TextColor(s.Palette.TextMuted))
			}
		})
		ui.Text(c.Meaning()).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.FontSize(theme.FontTitle), s.LineHeight(1.5), s.TextColor(s.Palette.TextMuted))
	})
}
