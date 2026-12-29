// display.go 实现 PlumeBadge、PlumeCard（含 sectionCard 变体）、PlumeCallout、PlumeSegmentedBar、PlumeMarkdown 与 PlumeScrollView。
package basic

import (
	"strings"
	"time"

	tsx "github.com/egoist/mygo-tsx"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/edgefade"
	"plume/internal/ui/atoms/layout"
	plumeMD "plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/codetheme"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type plumeBadgeProps struct {
	Text     string `json:"text"`
	Tone     string `json:"tone,omitempty"`
	Dot      bool   `json:"dot,omitempty"`
	Outlined bool   `json:"outlined,omitempty"`
}

type plumeCardProps struct {
	Key      string  `json:"key,omitempty"`
	Variant  string  `json:"variant,omitempty"`
	PadX     float64 `json:"padX,omitempty"`
	PadY     float64 `json:"padY,omitempty"`
	Gap      float64 `json:"gap,omitempty"`
	Dividers bool    `json:"dividers,omitempty"`
	Flush    bool    `json:"flush,omitempty"`
	Focused  bool    `json:"focused,omitempty"`
}

type plumeCalloutProps struct {
	Tone  string `json:"tone,omitempty"`
	Icon  string `json:"icon,omitempty"`
	Title string `json:"title,omitempty"`
	Text  string `json:"text,omitempty"`
}

type plumeSegmentedBarProps struct {
	Value float64 `json:"value"`
	Total float64 `json:"total,omitempty"`
	Tone  string  `json:"tone,omitempty"`
}

type plumeMarkdownProps struct {
	Key       string `json:"key,omitempty"`
	Source    string `json:"source"`
	SessionID string `json:"sessionId,omitempty"`
	Bubble    bool   `json:"bubble,omitempty"`
	Streaming bool   `json:"streaming,omitempty"`
}

type plumeScrollViewProps struct {
	Key          string    `json:"key,omitempty"`
	Label        string    `json:"label,omitempty"`
	TopInset     float64   `json:"topInset,omitempty"`
	BottomInset  float64   `json:"bottomInset,omitempty"`
	EdgeFade     bool      `json:"edgeFade,omitempty"`
	FollowBottom bool      `json:"followBottom,omitempty"`
	ScrollToY    float64   `json:"scrollToY,omitempty"`
	ScrollSeq    int       `json:"scrollSeq,omitempty"`
	OnScroll     func(any) `json:"onScroll,omitempty"`
}

type plumeScrollEvent struct {
	DX   float64 `json:"dx"`
	DY   float64 `json:"dy"`
	Y    float64 `json:"y"`
	MaxY float64 `json:"maxY"`
}

type scrollFollowSnap struct {
	follow bool
	maxY   float32
}

type scrollTargetSnap struct {
	seq  int
	y    float32
	maxY float32
}

func mountPlumeBadge(p tsx.Props) {
	textFn := p.StringFunc("text")
	toneFn := p.StringFunc("tone")
	dot := p.Bool("dot", true)
	outlined := p.Bool("outlined", false)
	ui.DynamicOn(func() display.BadgeTone {
		return parseBadgeTone(toneFn())
	}, func(tone display.BadgeTone) {
		el := display.Badge(display.BadgeSpec{
			Text:     textFn,
			Tone:     tone,
			Dot:      dot,
			Outlined: outlined,
		})
		p.ApplyStyle(el)
	})
}

func mountPlumeCard(p tsx.Props) {
	if p.Bool("flush", false) || p.Has("focused") || strings.EqualFold(strings.TrimSpace(p.String("variant")), "settings") {
		mountPlumeSectionCard(p)
		return
	}
	el := display.Card(display.CardSpec{
		Key:      strings.TrimSpace(p.String("key")),
		Variant:  parseCardVariant(p.String("variant")),
		PadX:     float32(p.Float("padX", 14)),
		PadY:     float32(p.Float("padY", 14)),
		Gap:      float32(p.Float("gap", 10)),
		Dividers: p.Bool("dividers", false),
	}, func() {
		p.MountChildren()
	})
	p.ApplyCommon(el)
}

// mountPlumeSectionCard 渲染支持零内边距通栏分割线、SettingsCard 表面与 300ms 聚焦高亮自动滚动的通用卡片容器。
func mountPlumeSectionCard(p tsx.Props) {
	pal := theme.Reader()
	reducedFn := theme.ReducedOf(pal)
	variant := strings.ToLower(strings.TrimSpace(p.String("variant")))
	hasFocus := p.Has("focused")
	focusedFn := p.BoolFunc("focused", false)
	dividers := p.Bool("dividers", false)
	flush := p.Bool("flush", false)
	key := strings.TrimSpace(p.String("key"))

	padX := float32(p.Float("padX", 14))
	padY := float32(p.Float("padY", 14))
	gap := float32(p.Float("gap", 10))
	if flush {
		padX, padY, gap = 0, 0, 0
	}

	baseBorder := func(cur theme.Palette) s.Color {
		switch variant {
		case "settings", "elevated":
			return cur.Line
		default:
			return cur.LineSoft
		}
	}
	baseBg := func(cur theme.Palette) s.Color {
		switch variant {
		case "settings":
			return cur.SettingsCard
		case "elevated":
			return cur.Shell
		case "subtle":
			return cur.Sidebar
		default:
			return cur.Card
		}
	}

	attrs := []s.Attr{
		s.Width(s.Fill),
		s.Overflow(s.Clip),
		s.BorderWidth(1),
	}
	if padX > 0 || padY > 0 {
		attrs = append(attrs, s.Padding(padY, padX))
	}
	if gap > 0 {
		attrs = append(attrs, s.Gap(gap))
	}
	if hasFocus {
		borderAnim := theme.AnimateColorTo(pal, func() s.Color {
			cur := pal.Get()
			if focusedFn() {
				return cur.Accent
			}
			return baseBorder(cur)
		}, ui.Animation{Duration: 300 * time.Millisecond, Ease: ui.CubicBezier(0.4, 0, 0.2, 1)})
		attrs = append(attrs,
			s.BorderColor(borderAnim.Get),
			theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
				return s.Of(s.Radius(cur.RCard), s.Background(baseBg(cur)))
			}),
		)
	} else {
		attrs = append(attrs, theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RCard), s.Background(baseBg(cur)), s.BorderColor(baseBorder(cur)))
		}))
	}

	card := ui.Column()
	if key != "" {
		card.Key(key)
	}
	card.Style(attrs...)
	if dividers {
		card.Dividers(s.Rule{Width: 1, Color: s.Palette.Border})
	}
	p.ApplyCommon(card)

	if hasFocus {
		ui.Watch(focusedFn, func(focused, prev bool) {
			if focused && !prev {
				var scrollAnim *ui.Animation
				if !ui.Untrack(reducedFn) {
					smooth := ui.Smooth
					scrollAnim = &smooth
				}
				card.ScrollIntoView(ui.ScrollIntoViewOptions{Animation: scrollAnim})
			}
		})
	}

	card.Children(func() {
		p.MountChildren()
	})
}

func mountPlumeCallout(p tsx.Props) {
	r := theme.Reader()
	toneFn := p.StringFunc("tone")
	iconFn := p.StringFunc("icon")
	titleFn := p.StringFunc("title")
	textFn := p.StringFunc("text")

	row := ui.Row().Style(
		s.Width(s.Fill), s.Padding(theme.Space8, theme.Space10), s.Gap(theme.Space8),
		s.Align(s.Start), s.BorderWidth(1),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			_, bg, border := parseCalloutColors(cur, toneFn())
			return s.Of(s.Radius(cur.RBtn), s.Background(bg), s.BorderColor(border))
		}),
	)
	p.ApplyCommon(row)
	row.Children(func() {
		accentFn := theme.ColorOf(r, func(cur theme.Palette) s.Color {
			accent, _, _ := parseCalloutColors(cur, toneFn())
			return accent
		})
		ui.DynamicOn(iconFn, func(iconName string) {
			if trimmed := strings.TrimSpace(iconName); trimmed != "" {
				ui.Icon(icons.ByName(trimmed)).Style(
					s.Width(14), s.Height(14), s.Margin(2, 0, 0, 0), s.NoShrink(true),
					s.TextColor(accentFn),
				)
				return
			}
			ui.Box().Style(
				s.Width(6), s.Height(6), s.Radius(3), s.Margin(5, 0, 0, 0), s.NoShrink(true),
				s.Background(accentFn),
			)
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space4)).Children(func() {
			ui.Show(func() bool { return strings.TrimSpace(titleFn()) != "" }, func() {
				ui.Text(titleFn).Style(
					s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightSemibold),
					s.TextColor(s.Palette.Text),
				)
			})
			ui.Show(func() bool { return strings.TrimSpace(textFn()) != "" }, func() {
				ui.Text(textFn).Style(
					s.FontSize(theme.FontCaption), s.LineHeight(1.45),
					s.TextColor(s.Palette.TextMuted),
				)
			})
			p.MountChildren()
		})
	})
}

type segBarValueKey struct {
	value float32
	total float32
	tone  string
}

func mountPlumeSegmentedBar(p tsx.Props) {
	pal := theme.Reader()
	valFn := p.FloatFunc("value", 0)
	totalFn := p.FloatFunc("total", 100)
	toneFn := p.StringFunc("tone")

	// 因为明暗主题过渡期间 pal.Get() 每帧变化，严禁以主题色板驱动 ui.DynamicOn 重建子树；
	// 改用 Draw + Peek() + theme.RepaintOn + ui.Watch 触发局部重绘，实现零重建丝滑换肤与数值更新。
	const barH float32 = 7
	bar := ui.Box().Style(
		s.Width(s.Fill), s.Height(barH), s.Radius(barH/2), s.Overflow(s.Clip),
		s.Background(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineSoft })),
	)
	p.ApplyStyle(bar)
	bar.Draw(func(painter *ui.Painter, rect ui.Rect) {
		if rect.W <= 0 || rect.H <= 0 {
			return
		}
		tot := float32(ui.Untrack(totalFn))
		if tot <= 0 {
			tot = 100
		}
		v := float32(ui.Untrack(valFn))
		if v <= 0 {
			return
		}
		if v > tot {
			v = tot
		}
		w := rect.W * (v / tot)
		if w < 4 {
			w = min(float32(4), rect.W)
		}
		pl := pal.Peek()
		col := pl.Accent
		switch strings.ToLower(strings.TrimSpace(ui.Untrack(toneFn))) {
		case "warning":
			col = pl.Warning
		case "success":
			col = pl.Ok
		case "danger":
			col = pl.Danger
		}
		segR := min(rect.H/2, w/2)
		painter.Fill(ui.Rect{X: rect.X, Y: rect.Y, W: w, H: rect.H}, col, segR)
	})
	theme.RepaintOn(bar, pal)
	ui.Watch(func() segBarValueKey {
		return segBarValueKey{
			value: float32(valFn()),
			total: float32(totalFn()),
			tone:  strings.ToLower(strings.TrimSpace(toneFn())),
		}
	}, func(_, _ segBarValueKey) {
		bar.Repaint()
	})
}

func renderFallbackMarkdown(sourceFn func() string, h Hooks) {
	ctx := ui.Current()
	opts := &plumeMD.Options{
		Theme: func() *plumeMD.Theme {
			pl := theme.Reader().Get()
			base := plumeMD.DefaultTheme(ui.Untrack(ctx.Theme))
			th := *base
			th.Text = pl.Ink
			th.Muted = pl.InkMuted
			th.Link = pl.Accent
			th.Rule = pl.Line
			th.TableBorder = pl.Line
			th.TableHeader = pl.Card
			th.CodeColors = codetheme.SyntaxColors(pl, pl.CodeBg, codetheme.DefaultLightID, codetheme.DefaultDarkID)
			return &th
		},
		OnLink: func(dest string) {
			if h.OpenLink != nil {
				h.OpenLink(dest)
			}
		},
	}
	if h.OpenImage != nil {
		opts.OpenImage = func(info plumeMD.ImageInfo) {
			title := info.Alt
			if title == "" {
				title = info.Title
			}
			h.OpenImage(info.URL, title)
		}
	}
	// 隔离初始化阶段对 ctx.Theme 的同步读取，防止泄漏至外层动态容器导致切主题重挂载。
	ui.Untrack(func() *plumeMD.ViewElement {
		return plumeMD.View(sourceFn, opts)
	})
}

type markdownHostKey struct {
	sessionID string
	streaming bool
}

func mountPlumeMarkdown(p tsx.Props, h Hooks) {
	baseKey := strings.TrimSpace(p.String("key"))
	if baseKey == "" {
		baseKey = nextKey("plume-md")
	}
	sourceFn := p.StringFunc("source")
	sessionIDFn := p.StringFunc("sessionId")
	bubble := p.Bool("bubble", false)
	hasStreaming := p.Has("streaming")
	streamingFn := p.BoolFunc("streaming", false)

	box := ui.Column().Key(baseKey).Style(s.Width(s.Fill))
	p.ApplyCommon(box)
	box.Children(func() {
		if h.BuildMarkdown != nil {
			ui.DynamicOn(func() markdownHostKey {
				return markdownHostKey{
					sessionID: strings.TrimSpace(sessionIDFn()),
					streaming: hasStreaming && streamingFn(),
				}
			}, func(cur markdownHostKey) {
				var streamFlag func() bool
				if cur.streaming {
					streamFlag = streamingFn
				}
				if h.BuildMarkdown(MarkdownOptions{
					Key:       baseKey + "-host",
					SessionID: cur.sessionID,
					Source:    sourceFn,
					Bubble:    bubble,
					Streaming: streamFlag,
					OnLink:    h.OpenLink,
				}) {
					return
				}
				renderFallbackMarkdown(sourceFn, h)
			})
			return
		}
		renderFallbackMarkdown(sourceFn, h)
	})
}

func mountPlumeScrollView(p tsx.Props) {
	key := strings.TrimSpace(p.String("key"))
	if key == "" {
		key = nextKey("plume-scroll")
	}
	topInset := float32(p.Float("topInset", 6))
	bottomInset := float32(p.Float("bottomInset", 12))
	scrollSt := ui.NewScrollState()
	onScroll := p.Callback("onScroll")

	opts := layout.NativeScrollOptions{
		Label:       strings.TrimSpace(p.String("label")),
		TopInset:    topInset,
		BottomInset: func() float32 { return bottomInset },
	}
	if p.Bool("edgeFade", false) {
		opts.OnScrollElement = func(sc ui.Element) {
			edgefade.AttachVerticalScroll(sc, scrollSt, 14, 22)
		}
	}
	if onScroll != nil {
		opts.OnScrollEvent = func(ev ui.ScrollEvent) {
			onScroll(plumeScrollEvent{
				DX:   float64(ev.DX),
				DY:   float64(ev.DY),
				Y:    float64(ui.Untrack(scrollSt.Y)),
				MaxY: float64(ui.Untrack(scrollSt.MaxY)),
			})
		}
	}

	el := layout.NativeScroll(key, scrollSt, opts, func() {
		p.MountChildren()
	})
	// 因为 ApplyCommon 仍会覆写 wrap.OnScroll 与 Key 破坏 NativeScroll 滚轮回调与包装键，
	// 所以此处仅应用外部 style 属性。
	p.ApplyStyle(el)

	if p.Has("followBottom") {
		followBottomFn := p.BoolFunc("followBottom", false)
		// 通过 ui.Watch 在布局产出有效 MaxY 或跟底开关切换后再调用 ScrollTo，避免在构建期写状态。
		ui.Watch(func() scrollFollowSnap {
			return scrollFollowSnap{
				follow: followBottomFn(),
				maxY:   scrollSt.MaxY(),
			}
		}, func(cur, _ scrollFollowSnap) {
			if cur.follow && cur.maxY > 0 {
				scrollSt.ScrollTo(0, cur.maxY)
			}
		})
	}

	if p.Has("scrollSeq") {
		seqFn := p.FloatFunc("scrollSeq", 0)
		yFn := p.FloatFunc("scrollToY", 0)
		appliedSeq := 0
		// 用 scrollSeq 触发一次性程序化定位；目标非零时等待首次布局产出 MaxY，支持重挂载后的延迟定位且不干扰后续手动滚动。
		ui.Watch(func() scrollTargetSnap {
			return scrollTargetSnap{
				seq:  int(seqFn()),
				y:    float32(yFn()),
				maxY: scrollSt.MaxY(),
			}
		}, func(cur, _ scrollTargetSnap) {
			if cur.seq <= 0 || cur.seq == appliedSeq {
				return
			}
			target := max(float32(0), cur.y)
			if target > 0 {
				if cur.maxY <= 0 {
					return
				}
				if target > cur.maxY {
					target = cur.maxY
				}
			}
			appliedSeq = cur.seq
			scrollSt.ScrollTo(0, target)
		})
	}
}

func parseCalloutColors(p theme.Palette, tone string) (accent, bg, border s.Color) {
	switch strings.ToLower(strings.TrimSpace(tone)) {
	case "info":
		accent = p.Accent
	case "success":
		accent = p.Ok
	case "warning":
		accent = p.Warning
	case "danger":
		accent = p.Danger
	default:
		return p.InkMuted, p.Elevated, p.LineSoft
	}
	bg = accent.Alpha(theme.Lerp(0.08, 0.12, p.DarkMix))
	border = accent.Alpha(theme.Lerp(0.22, 0.30, p.DarkMix))
	return accent, bg, border
}

func parseBadgeTone(t string) display.BadgeTone {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "info":
		return display.BadgeInfo
	case "success":
		return display.BadgeSuccess
	case "warning":
		return display.BadgeWarning
	case "danger":
		return display.BadgeDanger
	default:
		return display.BadgeNeutral
	}
}

func parseCardVariant(v string) display.CardVariant {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "elevated":
		return display.CardElevated
	case "subtle":
		return display.CardSubtle
	default:
		return display.CardSurface
	}
}
