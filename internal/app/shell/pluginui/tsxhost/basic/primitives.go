// primitives.go 实现 PlumeIcon（含旋转/品牌/文件图标）、PlumeEmptyState、PlumeCollapse 与 PlumeSkeleton 通用原语。
package basic

import (
	"math"
	"path/filepath"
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

func mountPlumeIcon(p tsx.Props) {
	pal := theme.Reader()
	reducedFn := theme.ReducedOf(pal)
	nameFn := p.StringFunc("name")
	sizeFn := p.FloatFunc("size", 14)
	toneFn := p.StringFunc("tone")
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
