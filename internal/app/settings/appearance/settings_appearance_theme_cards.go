// settings_appearance_theme_cards.go 使用 theme.ThemedBox 渲染浅色/深色/跟随系统主题预览缩略图卡，确保取色与换肤时零重建。
package appearance

import (
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildThemeSourceCards(m locales.Messages) {
	r := theme.Reader()
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })

	lightPal := theme.Compute(false, theme.AccentBlue, 0.5)
	darkPal := theme.Compute(true, theme.AccentBlue, 0.5)

	resolveSelection := func() (selected mygo.ThemeSource, hasSkin bool) {
		_, skinBase, ok := a.activeStudioSkinInfo(m)
		if ok {
			if skinBase == "dark" {
				return mygo.ThemeDark, true
			}
			return mygo.ThemeLight, true
		}
		sel := mygo.ThemeSource(a.Prefs.Theme)
		if sel != mygo.ThemeLight && sel != mygo.ThemeDark {
			sel = mygo.ThemeSystem
		}
		return sel, false
	}

	previewAccent := func() s.Color {
		if _, _, ok := a.activeStudioSkinInfo(m); ok {
			return r.Peek().Accent
		}
		return a.Prefs.ResolvedAccentColorFor(a.effectiveDarkMode())
	}

	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		ui.Text(m.SettingsThemeTitle()).Style(s.FontSize(12), s.FontWeight(theme.WeightMedium), s.TextColor(inkMuted), s.Padding(0, 2))
		ui.Row().Style(s.Width(s.Fill), s.Gap(12), s.Align(s.Stretch)).Children(func() {
			themeLabels := kit.ThemeOptionLabels(m)
			for i, src := range kit.ThemeSources {
				source := src
				label := themeLabels[i]
				hasSkinFn := func() bool {
					_ = a.appearanceRevision()
					_, ok := resolveSelection()
					return ok
				}
				card := ui.ButtonBase().Key("set-theme-card-"+string(source)).Style(
					s.Grow(1), s.MinWidth(0), s.Padding(6, 6, 8, 6), s.BorderWidth(1),
					s.Dynamic(func() s.Attr {
						_ = a.appearanceRevision()
						cur := r.Get()
						sel, hasSkin := resolveSelection()
						selected := sel == source
						borderCol := cur.Line
						if selected {
							borderCol = cur.Ink
						}
						attrs := []s.Attr{s.Radius(cur.RCard), s.Background(cur.Card), s.BorderColor(borderCol)}
						if hasSkin {
							attrs = append(attrs, s.Opacity(0.75))
						} else {
							attrs = append(attrs, s.Cursor(s.CursorPointer), theme.HoverAttr(cur.Animating))
							if !selected {
								attrs = append(attrs, s.Hover(s.BorderColor(cur.InkFaint)))
							}
						}
						return s.Of(attrs...)
					}),
				).Disabled(hasSkinFn).Label(label)
				card.Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(7), s.Align(s.Center)).Children(func() {
						boxPal := lightPal
						if source == mygo.ThemeDark {
							boxPal = darkPal
						}
						theme.ThemedBox(boxPal, func() {
							localR := theme.Reader()
							canvas := ui.Box().Style(
								s.Width(s.Fill), s.Height(74), s.Overflow(s.Clip),
								theme.StyleOf(r, func(cur theme.Palette) s.Attr { return s.Radius(cur.RSM) }),
							)
							canvas.Draw(func(painter *ui.Painter, rect ui.Rect) {
								drawThemePreviewMini(painter, rect, source, lightPal, darkPal, localR.Peek(), previewAccent())
							})
							theme.RepaintOn(canvas, r)
							firstSync := true
							ui.Watch(a.appearanceRevision, func(_, _ appearanceRev) {
								if firstSync {
									firstSync = false
									return
								}
								canvas.Repaint()
							})
						}).Style(s.Width(s.Fill))
						ui.Text(label).Style(s.FontSize(12.5), s.FontWeight(theme.WeightMedium), s.TextColor(ink))
					})
				})
				card.OnClick(func() {
					if _, hasSkin := resolveSelection(); hasSkin {
						return
					}
					a.setThemeSource(source)
					a.Signals.Notify(kit.DomainSettings, kit.DomainTheme)
				})
			}
		})
	})
}

func drawThemePreviewMini(painter *ui.Painter, rect ui.Rect, source mygo.ThemeSource, lightPal, darkPal, scopedPal theme.Palette, accent s.Color) {
	type miniScheme struct {
		shell, card, bar, line s.Color
	}
	schemeOf := func(pal theme.Palette) miniScheme {
		return miniScheme{shell: pal.Shell, card: pal.Card, bar: pal.Sidebar, line: pal.Line}
	}
	light := schemeOf(lightPal)
	dark := schemeOf(darkPal)

	drawHalf := func(sc miniScheme) {
		w, h := rect.W, rect.H
		painter.Fill(rect, sc.shell, 0)
		painter.Fill(ui.Rect{X: rect.X, Y: rect.Y, W: w * 0.33, H: h}, sc.bar, 0)
		painter.Fill(ui.Rect{X: rect.X + w*0.38, Y: rect.Y + h*0.13, W: w * 0.54, H: h * 0.06}, sc.line, 2)
		painter.Fill(ui.Rect{X: rect.X + w*0.38, Y: rect.Y + h*0.28, W: w * 0.54, H: h * 0.60}, sc.card, 4)
		for _, bar := range [3]struct {
			y, bw float32
			c     s.Color
		}{{0.38, 0.28, sc.line}, {0.50, 0.38, sc.line}, {0.63, 0.24, accent.Alpha(0.88)}} {
			painter.Fill(ui.Rect{X: rect.X + w*0.43, Y: rect.Y + h*bar.y, W: w * bar.bw, H: h * 0.05}, bar.c, 2)
		}
	}

	switch source {
	case mygo.ThemeLight, mygo.ThemeDark:
		drawHalf(schemeOf(scopedPal))
	default:
		drawHalf(dark)
		var diag ui.Path
		diag.MoveTo(rect.X, rect.Y)
		diag.LineTo(rect.X+rect.W, rect.Y)
		diag.LineTo(rect.X, rect.Y+rect.H)
		diag.Close()
		painter.ClipPath(&diag, func() {
			drawHalf(light)
		})
		painter.Line(rect.X+rect.W, rect.Y, rect.X, rect.Y+rect.H, 0.75, light.line.Alpha(0.55))
	}
}
