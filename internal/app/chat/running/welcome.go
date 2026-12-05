package running

import (
	"bytes"
	"fmt"
	"image"
	"image/draw"
	_ "image/png"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/assets"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// WelcomePrompt 对应旧 Plume Welcome.tsx 的四个快捷建议芯片。
type WelcomePrompt struct {
	Icon   *ui.SVG
	Label  string
	Prompt string
}

// WelcomePrompts 保留默认中文模板供测试兼容；界面渲染请走 localizedWelcomePrompts。
var WelcomePrompts = localizedWelcomePrompts(locales.In("zh-Hans"))

func localizedWelcomePrompts(m locales.Messages) []WelcomePrompt {
	return []WelcomePrompt{
		{
			Icon:   icons.Telescope,
			Label:  m.WelcomePromptUnderstandLabel(),
			Prompt: m.WelcomePromptUnderstandBody(),
		},
		{
			Icon:   icons.Hammer,
			Label:  m.WelcomePromptFeatureLabel(),
			Prompt: m.WelcomePromptFeatureBody(),
		},
		{
			Icon:   icons.RefreshCw,
			Label:  m.WelcomePromptReviewLabel(),
			Prompt: m.WelcomePromptReviewBody(),
		},
		{
			Icon:   icons.Bug,
			Label:  m.WelcomePromptDebugLabel(),
			Prompt: m.WelcomePromptDebugBody(),
		},
	}
}

var (
	welcomeMarkLightOnce sync.Once
	welcomeMarkLight     *ui.Bitmap

	welcomeMarkDarkStart sync.Once
	welcomeMarkDarkReady atomic.Pointer[ui.Bitmap]
)

// prewarmDarkWelcomeMark 在后台协程异步预烘焙深色柔光外轮廓，避免首次切暗色时阻塞主 UI 线程。
func prewarmDarkWelcomeMark() {
	welcomeMarkDarkStart.Do(func() {
		go func() {
			src, _, err := image.Decode(bytes.NewReader(assets.WelcomeMarkPNG()))
			if err != nil {
				return
			}
			if bmp := buildDarkWelcomeMark(src); bmp != nil {
				welcomeMarkDarkReady.Store(bmp)
			}
		}()
	})
}

// welcomeMarkBitmap 返回趴在输入框右上沿的半身像位图：
// 浅色直接解码原图并顺带在后台预烘焙深色柔光版；深色立即可用时返回柔光图，极端早帧回落原图绝不阻塞。
func welcomeMarkBitmap(dark bool) *ui.Bitmap {
	welcomeMarkLightOnce.Do(func() {
		bmp, err := ui.DecodeBitmap(assets.WelcomeMarkPNG())
		if err == nil {
			welcomeMarkLight = bmp
		}
	})
	prewarmDarkWelcomeMark()
	if !dark {
		return welcomeMarkLight
	}
	if bmp := welcomeMarkDarkReady.Load(); bmp != nil {
		return bmp
	}
	return welcomeMarkLight
}

// buildDarkWelcomeMark 对齐 composer.css：filter: drop-shadow(0 0 1.5px color-mix(in srgb, var(--plume-ink) 35%, transparent))。
// 480px 原图按 128px 显示，1.5 DIP 换算到原图约 5.625px 标准差。
func buildDarkWelcomeMark(src image.Image) *ui.Bitmap {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	nrgba := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(nrgba, nrgba.Bounds(), src, b.Min, draw.Src)

	const (
		sigma     = 1.5 * 480.0 / 128.0
		radius    = 12
		glowAlpha = 0.35
		glowShade = 238.0 / 255.0 // 深色 --plume-ink: #eeeeee
	)
	kernel := make([]float32, 2*radius+1)
	var sum float64
	for i := -radius; i <= radius; i++ {
		v := math.Exp(-float64(i*i) / (2 * sigma * sigma))
		kernel[i+radius] = float32(v)
		sum += v
	}
	for i := range kernel {
		kernel[i] = float32(float64(kernel[i]) / sum)
	}

	alpha := make([]float32, w*h)
	for y := range h {
		row := y * nrgba.Stride
		for x := range w {
			alpha[y*w+x] = float32(nrgba.Pix[row+x*4+3]) / 255.0
		}
	}

	tmp := make([]float32, w*h)
	for y := range h {
		base := y * w
		for x := range w {
			var acc float32
			for k := -radius; k <= radius; k++ {
				sx := x + k
				if sx >= 0 && sx < w {
					acc += alpha[base+sx] * kernel[k+radius]
				}
			}
			tmp[base+x] = acc
		}
	}

	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		row := y * nrgba.Stride
		outRow := y * out.Stride
		for x := range w {
			var blurA float32
			for k := -radius; k <= radius; k++ {
				sy := y + k
				if sy >= 0 && sy < h {
					blurA += tmp[sy*w+x] * kernel[k+radius]
				}
			}
			gA := blurA * glowAlpha
			gRGB := gA * glowShade

			sA := float32(nrgba.Pix[row+x*4+3]) / 255.0
			sR := (float32(nrgba.Pix[row+x*4+0]) / 255.0) * sA
			sG := (float32(nrgba.Pix[row+x*4+1]) / 255.0) * sA
			sB := (float32(nrgba.Pix[row+x*4+2]) / 255.0) * sA

			inv := 1 - sA
			oA := min(float32(1), sA+gA*inv)
			oR := min(oA, sR+gRGB*inv)
			oG := min(oA, sG+gRGB*inv)
			oB := min(oA, sB+gRGB*inv)

			out.Pix[outRow+x*4+0] = uint8(oR*255 + 0.5)
			out.Pix[outRow+x*4+1] = uint8(oG*255 + 0.5)
			out.Pix[outRow+x*4+2] = uint8(oB*255 + 0.5)
			out.Pix[outRow+x*4+3] = uint8(oA*255 + 0.5)
		}
	}
	return ui.NewBitmap(out)
}

// greeting 按本机时间给出 6 个时段的问候（对齐旧 Plume Welcome.tsx 与 zh-CN.ts）。
func Greeting(now time.Time) string {
	return greetingFor(locales.In(i18n.Locale()), now)
}

func greetingFor(m locales.Messages, now time.Time) string {
	switch hour := now.Hour(); {
	case hour < 5:
		return m.WelcomeGreetingLateNight()
	case hour < 9:
		return m.WelcomeGreetingEarlyMorning()
	case hour < 11:
		return m.WelcomeGreetingMorning()
	case hour < 13:
		return m.WelcomeGreetingNoon()
	case hour < 18:
		return m.WelcomeGreetingAfternoon()
	}
	return m.WelcomeGreetingEvening()
}

// buildWelcome 对齐旧 Plume Welcome.tsx：
// 顶部按 max(16, 40% 窗高 - 150) 留白、整页可滚；左对齐问候和副标题（右边让出插图宽度）；
// 半身像趴在输入框右上沿露出肩膀以上；下方左对齐排四个快捷建议芯片，点击填入草稿并把光标移到末尾。
func (a *view) buildWelcomeFor(c *ui.Context, p theme.Palette, cp *state.ChatPane, buildComposer func()) {
	m := locales.In(c.Locale())
	sid := a.CurrentID
	if cp != nil {
		sid = cp.SessionID
	}
	subtitleKey := "default"
	subtitle := m.WelcomeSubtitleDefault()
	if curProj := a.ProjectForSession(sid); curProj != nil {
		subtitleKey = "project-" + curProj.ID
		subtitle = m.WelcomeSubtitleProject(curProj.Name)
	}
	if _, ok := a.ActiveModel(); !ok {
		subtitleKey = "connect"
		subtitle = m.WelcomeSubtitleConnectMagpie()
	}

	winW, winH := c.Size()
	compact := winW > 0 && winW < kit.CompactWindowWidth
	if a.Panes.IsSplit() && cp != nil {
		paneW := cp.StageW
		if paneW <= 0 {
			paneW = cp.PaneHandle.Bounds(c).W
		}
		if paneW > 0 && paneW < kit.CompactWindowWidth {
			compact = true
		}
	}
	reduced := a.ReduceMotion(c)

	fontScale := a.Prefs.FontSizeValue() / 14.0
	headerPadRight := float32(176) // pr-44
	heroSize, heroLH, heroTracking := float32(36)*fontScale, float32(1.15), float32(-0.9)*fontScale
	subSize, subLH, subTracking := float32(17)*fontScale, float32(1.4), float32(-0.17)*fontScale
	if compact {
		headerPadRight = 128 // pr-32
		heroSize, heroLH, heroTracking = 30*fontScale, 1.2, -0.66*fontScale
		subSize, subLH, subTracking = 14*fontScale, 1.7, 0
	}
	topGap := max(float32(16), winH*0.40-150)

	welcomeShown := a.WelcomeShown
	welcomeScroll := &a.WelcomeScroll
	if cp != nil && !a.IsLegacyPrimaryPane(cp) {
		welcomeShown = cp.Composer.WelcomeShown
		welcomeScroll = &cp.Composer.WelcomeScroll
	}
	screenKey := fmt.Sprintf("welcome-screen-%d", welcomeShown)
	var viewportH float32
	anim.NativeScroll(c, p, paneScopedKey(cp, screenKey), welcomeScroll, anim.NativeScrollOptions{
		Reduced:         reduced,
		TopInset:        6,
		BottomInset:     6,
		OnScrollElement: func(sc ui.Element) { viewportH = sc.Bounds().H },
	}, func() {
		ui.Column(c).FillWidth().MinHeight(viewportH).AlignItems(ui.Center).Padding(0, 24, 16, 24).Children(func() {
			ui.Box(c).FillWidth().Height(topGap).Shrink(0)

			// 问候与副标题：和输入框左缘对齐，右侧让出探头插图的宽度，长句换行也不压到插图。
			ui.Column(c).FillWidth().MaxWidth(kit.WelcomeMaxWidth).Shrink(0).Padding(0, headerPadRight, 0, 2).Gap(8).Children(func() {
				ui.Text(c, greetingFor(m, c.Now())).FontSize(heroSize).FontWeight(500).
					LineHeight(heroLH).LetterSpacing(heroTracking).TextColor(p.Ink)

				// 保留 1lh 最小高度，副标题切换时不把输入框往下推。
				ui.Box(c).FillWidth().MinHeight(subSize * subLH).Children(func() {
					line := ui.Text(paneKey(cp, c, "welcome-line-"+subtitleKey), subtitle).
						FontSize(subSize).LineHeight(subLH).LetterSpacing(subTracking).TextColor(p.InkMuted)
					if !reduced {
						anim.AnimateFrom(c, line, ui.Pose{Y: 6, Fade: 1}, ui.Pose{}, ui.Animation{
							Duration: anim.PlumeDurationSlow,
							Ease:     anim.EasePlumeOut,
						})
					}
				})
			})

			ui.Box(c).FillWidth().Height(28).Shrink(0) // mt-7

			// 输入框与趴在右上沿的半身像：半身像直接贴在灰色外层托盘 composer-tray 上沿。
			ui.Box(paneKey(cp, c, "welcome-composer-wrap")).FillWidth().MaxWidth(kit.WelcomeMaxWidth).Shrink(0).Children(func() {
				if buildComposer != nil {
					buildComposer()
				} else if a.Bus.BuildComposer != nil {
					a.Bus.BuildComposer(c, p, true)
				}
			})

			ui.Box(c).FillWidth().Height(24).Shrink(0) // mt-6

			// 四个快捷建议芯片：按 1/4 展开时长错峰展开，点击填入草稿并把光标移到末尾。
			ui.Row(paneKey(cp, c, "welcome-prompts")).FillWidth().MaxWidth(kit.WelcomeMaxWidth).Shrink(0).
				Wrap().AlignItems(ui.Center).GapX(16).GapY(12).Children(func() {
				for i, item := range localizedWelcomePrompts(m) {
					a.buildWelcomePromptChip(c, cp, i, item, reduced, p)
				}
			})

			ui.Box(c).FillWidth().MinHeight(16).Grow(1)
		})
	})
}

func (a *view) buildWelcomePeekFor(c *ui.Context, p theme.Palette, cp *state.ChatPane) {
	lightBmp := welcomeMarkBitmap(false)
	darkBmp := welcomeMarkBitmap(true)
	if lightBmp == nil && darkBmp == nil {
		return
	}
	compact := a.isCompactPane(c, cp)
	reduced := a.ReduceMotion(c)
	peekRight, peekW, peekH, markSize := float32(32), float32(128), float32(92), float32(128)
	if compact {
		peekRight, peekW, peekH, markSize = 20, 96, 70, 96
	}
	d := p.DarkMix
	peek := ui.Box(paneKey(cp, c, "welcome-peek")).Absolute().Right(peekRight).Top(-peekH).
		Size(peekW, peekH).Clip().IgnoreInput(true)
	peek.Children(func() {
		holder := ui.Box(paneKey(cp, c, "welcome-mark")).Size(markSize, markSize)
		if !reduced {
			anim.AnimateFrom(c, holder, ui.Pose{YPercent: 24}, ui.Pose{}, ui.Animation{
				Duration: anim.PlumeDurationSlow,
				Ease:     anim.EasePlumeOut,
			})
		}
		holder.Children(func() {
			switch {
			case d <= kit.ThemeTransitionSnapEpsilon || darkBmp == nil:
				if lightBmp != nil {
					ui.Image(paneKey(cp, c, "welcome-mark-light"), lightBmp).Absolute().Left(0).Top(0).Size(markSize, markSize).Fit(ui.Contain)
				}
			case d >= 1-kit.ThemeTransitionSnapEpsilon || lightBmp == nil:
				ui.Image(paneKey(cp, c, "welcome-mark-dark"), darkBmp).Absolute().Left(0).Top(0).Size(markSize, markSize).Fit(ui.Contain)
			default:
				// 明暗切换期间交叉融合浅色原图与深色柔光外轮廓，消除柔光边缘瞬切。
				ui.Image(paneKey(cp, c, "welcome-mark-light"), lightBmp).Absolute().Left(0).Top(0).Size(markSize, markSize).Fit(ui.Contain).Opacity(1 - d)
				ui.Image(paneKey(cp, c, "welcome-mark-dark"), darkBmp).Absolute().Left(0).Top(0).Size(markSize, markSize).Fit(ui.Contain).Opacity(d)
			}
		})
	})
}

func (a *view) buildWelcomePromptChip(c *ui.Context, cp *state.ChatPane, index int, item WelcomePrompt, reduced bool, p theme.Palette) {
	// 外层按 32px 高裁剪，配合 Y: -12 → 0 形成自上而下的展开，且动画帧只重绘、不重跑视图。
	ui.Box(paneKey(cp, c, fmt.Sprintf("welcome-chip-clip-%d", index))).Height(32).Shrink(0).Clip().Children(func() {
		chip := ui.ButtonBase(paneKey(cp, c, fmt.Sprintf("welcome-chip-%d", index))).Height(32).Padding(0, 12).
			Radius(p.RBtn).Gap(6).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(item.Label)
		borderCol := p.Ink.Alpha(0.10)
		bgCol := ui.Transparent
		contentCol := p.Ink.Alpha(0.70)
		if chip.Hovered() {
			borderCol = p.Ink.Alpha(0.15)
			bgCol = p.Float.Alpha(0.50)
			contentCol = p.Ink
		}
		p.Hover(chip.Border(1, borderCol).Background(bgCol))
		if !reduced {
			delay := time.Duration(index) * (anim.PlumeDurationReveal / 4)
			anim.AnimateFrom(c, chip, ui.Pose{Y: -12, Fade: 1}, ui.Pose{}, ui.Animation{
				Duration: anim.PlumeDurationReveal,
				Ease:     anim.EasePlumeOut,
				Delay:    delay,
			})
		}
		chip.Children(func() {
			p.Hover(ui.Icon(c, item.Icon).Size(16, 16).TextColor(contentCol).Shrink(0))
			p.Hover(ui.Text(c, item.Label).FontSize(14).TextColor(contentCol).MaxWidth(256).SingleLine())
		})
		prompt := item.Prompt
		chip.OnClick(func() {
			if cp != nil && !a.IsLegacyPrimaryPane(cp) {
				cp.Composer.PendingDraft = prompt
				cp.Composer.PendingFocusEnd = true
				cp.Composer.InputHandle.Focus(c)
				return
			}
			a.PendingDraft = prompt
			a.PendingFocusEnd = true
			a.InputHandle.Focus(c)
		})
	})
}
