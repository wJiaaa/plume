// theme_tokens.go 将 Plume Satin 语义色板与圆角投影为可比较结构 ThemeTokens，
// 并将主题、动效、指针光标、语言、窗口激活态与表面尺寸同步至外部 TSX 视图信号。
package tsxhost

import (
	"fmt"
	"math"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// ThemeTokens 封装暴露给外部 TSX 视图的 Satin 语义色板与圆角（全字段可比较，支持零重建信号增量同步）。
type ThemeTokens struct {
	Dark               bool    `json:"dark"`
	DarkMix            float32 `json:"darkMix"`
	Bg                 string  `json:"bg"`
	Shell              string  `json:"shell"`
	Sidebar            string  `json:"sidebar"`
	Card               string  `json:"card"`
	CardHover          string  `json:"cardHover"`
	Elevated           string  `json:"elevated"`
	SettingsCard       string  `json:"settingsCard"`
	SettingsCardBorder string  `json:"settingsCardBorder"`
	Input              string  `json:"input"`
	Ink                string  `json:"ink"`
	InkMuted           string  `json:"inkMuted"`
	InkFaint           string  `json:"inkFaint"`
	Icon               string  `json:"icon"`
	Accent             string  `json:"accent"`
	AccentDim          string  `json:"accentDim"`
	Line               string  `json:"line"`
	LineSoft           string  `json:"lineSoft"`
	Danger             string  `json:"danger"`
	Warning            string  `json:"warning"`
	Ok                 string  `json:"ok"`
	Violet             string  `json:"violet"`
	CodeBg             string  `json:"codeBg"`
	CodeFg             string  `json:"codeFg"`
	RadiusCard         float32 `json:"radiusCard"`
	RadiusBtn          float32 `json:"radiusBtn"`
	RadiusSM           float32 `json:"radiusSM"`
	RadiusXS           float32 `json:"radiusXS"`
}

func themeTokensFromPalette(p theme.Palette) ThemeTokens {
	return ThemeTokens{
		Dark:               p.DarkMix >= 0.5,
		DarkMix:            p.DarkMix,
		Bg:                 formatCSSColor(p.WindowBg),
		Shell:              formatCSSColor(p.Shell),
		Sidebar:            formatCSSColor(p.Sidebar),
		Card:               formatCSSColor(p.Card),
		CardHover:          formatCSSColor(p.CardHover),
		Elevated:           formatCSSColor(p.Elevated),
		SettingsCard:       formatCSSColor(p.SettingsCard),
		SettingsCardBorder: formatCSSColor(p.SettingsCardBorder),
		Input:              formatCSSColor(p.Input),
		Ink:                formatCSSColor(p.Ink),
		InkMuted:           formatCSSColor(p.InkMuted),
		InkFaint:           formatCSSColor(p.InkFaint),
		Icon:               formatCSSColor(p.Icon),
		Accent:             formatCSSColor(p.Accent),
		AccentDim:          formatCSSColor(p.AccentDim),
		Line:               formatCSSColor(p.Line),
		LineSoft:           formatCSSColor(p.LineSoft),
		Danger:             formatCSSColor(p.Danger),
		Warning:            formatCSSColor(p.Warning),
		Ok:                 formatCSSColor(p.Ok),
		Violet:             formatCSSColor(p.Violet),
		CodeBg:             formatCSSColor(p.CodeBg),
		CodeFg:             formatCSSColor(p.CodeFg),
		RadiusCard:         p.RCard,
		RadiusBtn:          p.RBtn,
		RadiusSM:           p.RSM,
		RadiusXS:           p.RXS,
	}
}

func formatCSSColor(c s.Color) string {
	if !c.IsSet() || c.A == 0 {
		return "transparent"
	}
	if c.A == 255 {
		return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
	}
	return fmt.Sprintf("rgba(%d,%d,%d,%.3f)", c.R, c.G, c.B, float64(c.A)/255.0)
}

type hostAmbientState struct {
	dark          bool
	reduced       bool
	pointer       bool
	locale        string
	tokens        ThemeTokens
	windowActive  bool
	windowHidden  bool
	surfaceWidth  float64
	surfaceHeight float64
}

func syncSurfaceAmbientSignals(c *Controller, rec *surfaceRecord, container ui.Element) {
	// 将主题色板、动效、指针光标、活跃语言、窗口激活/隐藏与表面实时尺寸合并到单一 Watch，
	// 避免空依赖静态 Effect，并确保布局变更与换肤零重建同步至 TSX 信号。
	r := theme.Reader()
	reducedFn := theme.ReducedOf(r)
	ctrlCursor := theme.ControlCursor()
	uiCtx := ui.Current()
	var winActiveR, winHiddenR ui.Reader[bool]
	if uiCtx != nil {
		winActiveR = uiCtx.WindowActive()
		winHiddenR = uiCtx.WindowHidden()
	}
	sizeR := container.Size()

	ui.Watch(func() hostAmbientState {
		p := r.Get()
		loc := ""
		if c.host.Locale != nil {
			loc = normalizeLocale(c.host.Locale())
		}
		winActive := true
		if winActiveR != nil {
			winActive = winActiveR.Get()
		}
		winHidden := false
		if winHiddenR != nil {
			winHidden = winHiddenR.Get()
		}
		curSize := sizeR.Get()
		return hostAmbientState{
			dark:          p.DarkMix >= 0.5,
			reduced:       reducedFn(),
			pointer:       ctrlCursor() == s.CursorPointer,
			locale:        loc,
			tokens:        themeTokensFromPalette(p),
			windowActive:  winActive,
			windowHidden:  winHidden,
			surfaceWidth:  math.Round(float64(curSize.Width)),
			surfaceHeight: math.Round(float64(curSize.Height)),
		}
	}, func(next, _ hostAmbientState) {
		if rec.darkMode.Peek() != next.dark {
			rec.darkMode.Set(next.dark)
		}
		if rec.reducedMotion.Peek() != next.reduced {
			rec.reducedMotion.Set(next.reduced)
		}
		if rec.pointerCursor.Peek() != next.pointer {
			rec.pointerCursor.Set(next.pointer)
		}
		if next.locale != "" && rec.locale.Peek() != next.locale {
			rec.locale.Set(next.locale)
		}
		if rec.themeTokens.Peek() != next.tokens {
			rec.themeTokens.Set(next.tokens)
		}
		if rec.windowActive != nil && rec.windowActive.Peek() != next.windowActive {
			rec.windowActive.Set(next.windowActive)
		}
		if rec.windowHidden != nil && rec.windowHidden.Peek() != next.windowHidden {
			rec.windowHidden.Set(next.windowHidden)
		}
		// 隐藏保活态下容器不参与布局且尺寸回落为 0，保留上次有效尺寸避免响应式窄屏布局误抖动。
		if rec.surfaceVisible == nil || rec.surfaceVisible.Peek() {
			if next.surfaceWidth > 0 && rec.surfaceWidth != nil && rec.surfaceWidth.Peek() != next.surfaceWidth {
				rec.surfaceWidth.Set(next.surfaceWidth)
			}
			if next.surfaceHeight > 0 && rec.surfaceHeight != nil && rec.surfaceHeight.Peek() != next.surfaceHeight {
				rec.surfaceHeight.Set(next.surfaceHeight)
			}
		}
	})
}

func renderFallbackCard(spec MountSpec, detail string, fillHeight bool) {
	r := theme.Reader()
	title := strings.TrimSpace(spec.Title)
	if title == "" {
		title = strings.TrimSpace(spec.DisplayName)
	}
	if title == "" {
		title = strings.TrimSpace(spec.PluginID)
	}
	heightAttr := s.MinHeight(180)
	if fillHeight {
		heightAttr = s.Grow(1)
	}
	ui.Column().Key("ext-tsx-fb-"+spec.SurfaceID).Style(
		s.Width(s.Fill), heightAttr, s.BorderWidth(1), s.Overflow(s.Clip),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Background(cur.Card), s.BorderColor(cur.LineSoft), s.Radius(cur.RCard))
		}),
	).Children(func() {
		feedback.EmptyState(feedback.EmptySpec{
			Key:      "ext-tsx-empty-" + spec.SurfaceID,
			Icon:     icons.ByName(spec.Icon),
			Title:    func() string { return title },
			Subtitle: func() string { return detail },
		})
	})
}
