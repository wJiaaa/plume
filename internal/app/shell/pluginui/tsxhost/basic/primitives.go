// primitives.go 实现 PlumeIcon（含旋转/品牌/文件图标）、PlumeEmptyState、PlumeCollapse、PlumeSkeleton 与 PlumeGradient 通用原语。
package basic

import (
	"math"
	"path/filepath"
	"strconv"
	"strings"

	tsx "github.com/egoist/mygo-tsx"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

type plumeIconProps struct {
	Key    string  `json:"key,omitempty"`
	Name   string  `json:"name"`
	Size   float64 `json:"size,omitempty"`
	Tone   string  `json:"tone,omitempty"`
	Color  string  `json:"color,omitempty"`
	Spin   bool    `json:"spin,omitempty"`
	Rotate float64 `json:"rotate,omitempty"`
}

type plumeEmptyStateProps struct {
	Key         string  `json:"key,omitempty"`
	Icon        string  `json:"icon,omitempty"`
	IconSize    float64 `json:"iconSize,omitempty"`
	Title       string  `json:"title,omitempty"`
	Subtitle    string  `json:"subtitle,omitempty"`
	ActionLabel string  `json:"actionLabel,omitempty"`
	ActionTone  string  `json:"actionTone,omitempty"`
}

type plumeCollapseProps struct {
	Key  string `json:"key,omitempty"`
	Open bool   `json:"open,omitempty"`
}

type plumeSkeletonProps struct {
	Key          string  `json:"key,omitempty"`
	Shape        string  `json:"shape,omitempty"`
	Width        float64 `json:"width,omitempty"`
	WidthPercent float64 `json:"widthPercent,omitempty"`
	Height       float64 `json:"height,omitempty"`
}

type plumeGradientProps struct {
	Key    string  `json:"key,omitempty"`
	From   string  `json:"from"`
	To     string  `json:"to"`
	Angle  float64 `json:"angle,omitempty"`
	Radius float64 `json:"radius,omitempty"`
	Oklab  bool    `json:"oklab,omitempty"`
}

type gradientRenderKey struct {
	from   string
	to     string
	angle  float32
	radius float32
	oklab  bool
}

func mountPlumeIcon(p tsx.Props) {
	pal := theme.Reader()
	reducedFn := theme.ReducedOf(pal)
	nameFn := p.StringFunc("name")
	sizeFn := p.FloatFunc("size", 14)
	toneFn := p.StringFunc("tone")
	colorFnProp := p.StringFunc("color")
	hasSpin := p.Has("spin")
	spinFn := p.BoolFunc("spin", false)
	hasRotate := p.Has("rotate")
	rotateFn := p.FloatFunc("rotate", 0)
	key := strings.TrimSpace(p.String("key"))

	box := ui.Box().Style(s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true))
	if key != "" {
		box.Key(key)
	}
	p.ApplyCommon(box)
	if hasRotate {
		rotAnim := theme.AnimateToOrJump(func() float32 {
			return float32(rotateFn())
		}, ui.Animation{Duration: motion.DurationSmall, Ease: motion.EaseOutStrong}, reducedFn)
		box.Style(ui.LivePose(ui.AnimatedPose{Rotate: rotAnim}))
	}

	renderSizedIcon := func(svg *ui.SVG, colorFn func() s.Color, spinning bool) {
		attrs := []s.Attr{
			s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				sz := float32(sizeFn())
				if sz <= 0 {
					sz = 14
				}
				return s.Of(s.Width(sz), s.Height(sz))
			}),
			s.TextColor(colorFn),
		}
		if spinning {
			degSig := ui.NewSignal(float32(0))
			loop := ui.OnFrame(func(f ui.Frame) bool {
				if ui.Untrack(reducedFn) {
					if degSig.Peek() != 0 {
						degSig.Set(0)
					}
					return false
				}
				dt := f.Delta.Seconds()
				if dt > 0 {
					degSig.Set(float32(math.Mod(float64(degSig.Peek())+dt*400.0, 360.0)))
				}
				return true
			})
			if ui.Untrack(reducedFn) {
				loop.Stop()
			}
			attrs = append(attrs, ui.LivePose(func() s.Transform {
				deg := degSig.Get()
				if deg == 0 {
					return s.Transform{}
				}
				return s.Transform{Rotate: deg, OriginX: s.Frac(0.5), OriginY: s.Frac(0.5)}
			}))
		}
		ui.Icon(svg).Style(attrs...)
	}

	box.Children(func() {
		ui.DynamicOn(nameFn, func(rawName string) {
			name := strings.TrimSpace(rawName)
			if brandID, isBrand := strings.CutPrefix(strings.ToLower(name), "brand:"); isBrand {
				b := lookupBrandBadge(brandID)
				sz := float32(ui.Untrack(sizeFn))
				if sz <= 0 {
					sz = 16
				}
				display.ThemedImage(display.ThemedImageSpec{
					Light: b.Light,
					Dark:  b.Dark,
					Size:  sz,
				})
				return
			}
			if filePath, isFile := strings.CutPrefix(name, "file:"); isFile {
				look := icons.FileLookFor(filepath.Base(strings.TrimSpace(filePath)), false, false)
				renderSizedIcon(look.Icon, theme.ColorOf(pal, func(cur theme.Palette) s.Color {
					return look.Color(cur.DarkMix)
				}), false)
				return
			}
			svg := icons.ByName(name)
			colFn := theme.ColorOf(pal, func(cur theme.Palette) s.Color {
				if raw := strings.TrimSpace(colorFnProp()); raw != "" {
					if strings.EqualFold(raw, "accentText") {
						return cur.OnAccent
					}
					if c, ok := parseCSSColor(raw); ok {
						return c
					}
				}
				return parseIconTintColor(cur, toneFn())
			})
			if !hasSpin {
				renderSizedIcon(svg, colFn, false)
				return
			}
			ui.Show(spinFn, func() {
				renderSizedIcon(svg, colFn, true)
			}, func() {
				renderSizedIcon(svg, colFn, false)
			})
		})
	})
}

func lookupBrandBadge(id string) *icons.BrandBadge {
	switch strings.ToLower(strings.TrimSpace(id)) {
	case "github":
		return icons.BadgeGitHub
	case "gitlab":
		return icons.BadgeGitLab
	case "gitee":
		return icons.BadgeGitee
	case "gitea", "forgejo":
		return icons.BadgeGitea
	case "google":
		return icons.BadgeGoogle
	case "bing":
		return icons.BadgeBing
	case "postgres", "postgresql":
		return icons.BadgePostgreSQL
	case "weather":
		return icons.BadgeWeather
	case "stackoverflow":
		return icons.BadgeStackOverflow
	case "mdn":
		return icons.BadgeMDN
	case "wikipedia":
		return icons.BadgeWikipedia
	case "youtube":
		return icons.BadgeYouTube
	default:
		return icons.BadgeGit
	}
}

func parseIconTintColor(cur theme.Palette, tone string) s.Color {
	switch strings.ToLower(strings.TrimSpace(tone)) {
	case "muted":
		return cur.InkMuted
	case "faint":
		return cur.InkFaint
	case "icon":
		return cur.Icon
	case "accent":
		return cur.Accent
	case "danger":
		return cur.Danger
	case "warning":
		return cur.Warning
	case "success":
		return cur.Ok
	case "violet":
		return cur.Violet
	case "white":
		return s.RGB(255, 255, 255)
	case "inverse":
		return cur.Shell
	default:
		return cur.Ink
	}
}

func mountPlumeCollapse(p tsx.Props) {
	key := strings.TrimSpace(p.String("key"))
	if key == "" {
		key = nextKey("plume-col")
	}
	openFn := p.BoolFunc("open", false)
	reducedFn := theme.ReducedOf(theme.Reader())
	display.CollapseDynamic(key, openFn, reducedFn, func() {
		p.MountChildren()
	})
}

func mountPlumeSkeleton(p tsx.Props) {
	key := strings.TrimSpace(p.String("key"))
	if key == "" {
		key = nextKey("plume-sk")
	}
	shape := feedback.SkeletonRect
	switch strings.ToLower(strings.TrimSpace(p.String("shape"))) {
	case "text":
		shape = feedback.SkeletonText
	case "pill":
		shape = feedback.SkeletonPill
	case "circle":
		shape = feedback.SkeletonCircle
	case "ring":
		shape = feedback.SkeletonRing
	}
	var width s.Length
	if wp := p.Float("widthPercent", 0); wp > 0 {
		width = s.Percent(float32(wp))
	} else if w := p.Float("width", 0); w > 0 {
		width = s.Px(float32(w))
	}
	spec := feedback.SkeletonSpec{
		Key:    key,
		Shape:  shape,
		Width:  width,
		Height: float32(p.Float("height", 0)),
	}
	feedback.Skeleton(spec)
}

// mountPlumeGradient 渲染纯 GPU 线性渐变叠层（直接调用 ui.Painter.FillGradient，零 CPU 遮罩与分条叠色）。
func mountPlumeGradient(p tsx.Props) {
	fromFn := p.StringFunc("from")
	toFn := p.StringFunc("to")
	angleFn := p.FloatFunc("angle", 180)
	radiusFn := p.FloatFunc("radius", 0)
	oklab := p.Bool("oklab", false)
	key := strings.TrimSpace(p.String("key"))

	ui.DynamicOn(func() gradientRenderKey {
		return gradientRenderKey{
			from:   strings.TrimSpace(fromFn()),
			to:     strings.TrimSpace(toFn()),
			angle:  float32(angleFn()),
			radius: float32(radiusFn()),
			oklab:  oklab,
		}
	}, func(st gradientRenderKey) {
		fromCol := parseGradientColor(st.from)
		toCol := parseGradientColor(st.to)
		box := ui.Box()
		if key != "" {
			box.Key(key)
		}
		box.IgnoreInput(true)
		p.ApplyStyle(box)
		box.Draw(func(painter *ui.Painter, rect ui.Rect) {
			if rect.W <= 0 || rect.H <= 0 {
				return
			}
			painter.FillGradient(rect, ui.LinearGradient{
				Angle: st.angle,
				From:  fromCol,
				To:    toCol,
				Oklab: st.oklab,
			}, st.radius)
		})
	})
}

func parseGradientColor(raw string) s.Color {
	if c, ok := parseCSSColor(raw); ok {
		return c
	}
	return s.Transparent
}

func parseCSSColor(raw string) (s.Color, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return s.Transparent, false
	}
	if strings.EqualFold(trimmed, "transparent") {
		return s.Transparent, true
	}
	if col, ok := theme.ParseHex(trimmed); ok {
		return col, true
	}
	hexBody := strings.TrimPrefix(trimmed, "#")
	if len(hexBody) == 8 {
		v, err := strconv.ParseUint(hexBody, 16, 32)
		if err == nil {
			r := uint8((v >> 24) & 0xff)
			g := uint8((v >> 16) & 0xff)
			b := uint8((v >> 8) & 0xff)
			a := float32(v&0xff) / 255.0
			return s.RGBA(r, g, b, a), true
		}
	}
	low := strings.ToLower(trimmed)
	var inner string
	hasAlpha := false
	switch {
	case strings.HasPrefix(low, "rgba(") && strings.HasSuffix(low, ")"):
		inner = trimmed[5 : len(trimmed)-1]
		hasAlpha = true
	case strings.HasPrefix(low, "rgb(") && strings.HasSuffix(low, ")"):
		inner = trimmed[4 : len(trimmed)-1]
	default:
		return s.Transparent, false
	}
	parts := strings.Split(inner, ",")
	if (!hasAlpha && len(parts) != 3) || (hasAlpha && len(parts) != 4) {
		return s.Transparent, false
	}
	r, errR := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
	g, errG := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
	b, errB := strconv.ParseFloat(strings.TrimSpace(parts[2]), 64)
	if errR != nil || errG != nil || errB != nil {
		return s.Transparent, false
	}
	a := 1.0
	if hasAlpha {
		parsedA, errA := strconv.ParseFloat(strings.TrimSpace(parts[3]), 64)
		if errA != nil {
			return s.Transparent, false
		}
		a = max(0.0, min(1.0, parsedA))
	}
	clampByte := func(v float64) uint8 {
		return uint8(math.Round(max(0.0, min(255.0, v))))
	}
	return s.RGBA(clampByte(r), clampByte(g), clampByte(b), float32(a)), true
}

func mountPlumeEmptyState(p tsx.Props, h Hooks) {
	key := strings.TrimSpace(p.String("key"))
	if key == "" {
		key = nextKey("plume-empty")
	}
	iconFn := p.StringFunc("icon")
	titleFn := p.StringFunc("title")
	subFn := p.StringFunc("subtitle")
	actionLabelFn := p.StringFunc("actionLabel")
	actionToneFn := p.StringFunc("actionTone")
	iconSize := float32(p.Float("iconSize", 28))
	onAction := p.Callback("onAction")

	box := ui.Column().Key(key+"-wrap").Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center))
	p.ApplyStyle(box)
	box.Children(func() {
		ui.DynamicOn(iconFn, func(iconName string) {
			var svg *ui.SVG
			if trimmed := strings.TrimSpace(iconName); trimmed != "" {
				svg = icons.ByName(trimmed)
			}
			var actionsFn func()
			if onAction != nil || p.Has("actionLabel") {
				actionsFn = func() {
					ui.Show(func() bool { return strings.TrimSpace(actionLabelFn()) != "" }, func() {
						ui.DynamicOn(func() action.ButtonTone {
							return parseButtonTone(actionToneFn())
						}, func(tone action.ButtonTone) {
							action.Button(action.ButtonSpec{
								Key:   key + "-act",
								Label: actionLabelFn,
								Tone:  tone,
								Size:  action.SizeSM,
								OnClick: func() {
									h.markTrustedInput()
									if onAction != nil {
										onAction()
									}
								},
							})
						})
					})
				}
			}
			feedback.EmptyState(feedback.EmptySpec{
				Key:      key,
				Icon:     svg,
				IconSize: iconSize,
				Title:    titleFn,
				Subtitle: subFn,
				Actions:  actionsFn,
			})
		})
	})
}
