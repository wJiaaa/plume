// toggle.go 渲染对话顶栏右侧的环境卡片开关按钮，并在卡片收起且存在提醒时展示强调色圆点与拼接提示。
package environment

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	toggleIconSize float32 = 15
	toggleDotSize  float32 = 6
	toggleDotTop   float32 = 4
	toggleDotRight float32 = 3
)

// BuildToggle 渲染 28×28 的环境卡片开关按钮：
// 卡片收起且存在未隐藏分区提醒时，将提醒短语以「 · 」拼接到无障碍标签与悬停提示，并在图标右上角叠加 6×6 强调色圆点。
func BuildToggle(p theme.Palette, m locales.Messages, st *State, host Host, sections []SectionSnapshot) {
	BuildToggleScoped(p, m, st, host, sections, "", true)
}

// BuildToggleScoped 按指定键前缀渲染环境卡片开关按钮，支持双分屏左右顶栏并行渲染而不发生键碰撞。
func BuildToggleScoped(p theme.Palette, m locales.Messages, st *State, host Host, sections []SectionSnapshot, keyPrefix string, bindHandle bool) {
	if st == nil {
		return
	}
	wrap := ui.Box().Key(keyPrefix+"env-toggle-wrap").Style(s.Width(theme.HeightMD), s.Height(theme.HeightMD), s.NoShrink(true))
	if bindHandle {
		// 捕获阶段记录按下态，确保点击顶栏开关关闭窄屏悬浮卡片时不被卡片 OnPressOutside 抢关重开。
		wrap.ObserveInput(func(ev ui.InputEvent) {
			switch ev.Kind {
			case ui.InputPointerDown:
				st.TogglePressedInside = true
			case ui.InputPointerUp:
				st.TogglePressedInside = false
			}
		})
	}
	wrap.Children(func() {
		type toggleState struct {
			open   bool
			label  string
			hasDot bool
		}
		stateMemo := ui.NewMemo(func() toggleState {
			_ = st.Version()
			prefs := host.currentPrefs()
			mode := host.Mode
			if st.LastStageWidth > 0 {
				mode = ResolveCardMode(st.LastStageWidth)
			}
			effectiveOpen := st.IsEffectiveOpen(mode, prefs)
			var noted []string
			if !effectiveOpen {
				noted = CollectAttention(prefs, sections)
			}
			return toggleState{
				open:   effectiveOpen,
				label:  buildToggleLabel(m.EnvToggleLabel(), noted),
				hasDot: len(noted) > 0,
			}
		})

		btnKey := keyPrefix + "env-toggle"
		btn := ui.ButtonBase().Key(btnKey).Group().Style(
			s.Width(theme.HeightMD), s.Height(theme.HeightMD), s.NoShrink(true),
			s.Radius(p.RBtn), s.Align(s.Center), s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				if stateMemo.Get().open {
					return s.Of(s.Background(p.Elevated), s.TextColor(p.Ink))
				}
				return s.Of(s.Background(s.Transparent), s.TextColor(p.Icon))
			}),
			s.Hover(s.Background(p.CardHover), s.TextColor(p.Ink)),
			s.Pressed(s.Background(p.Elevated), s.TextColor(p.Ink)),
			theme.HoverAttr(p.Animating),
		).Label(func() string { return stateMemo.Get().label }).Expanded(func() bool { return stateMemo.Get().open })
		theme.AttachTooltip(btn, func() string { return stateMemo.Get().label }, theme.TooltipTop)
		if bindHandle {
			btn.Ref(&st.ToggleBtn)
		}
		btn.Children(func() {
			action.AnimatedIconGroup(btnKey+"-anim", icons.SquareMenu, toggleIconSize, s.Color{}, p.Reduced)
		})
		btn.OnClick(func() {
			st.TogglePressedInside = false
			curMode := host.Mode
			if st.LastStageWidth > 0 {
				curMode = ResolveCardMode(st.LastStageWidth)
			}
			if curMode == ModeOverlay {
				st.OverlayOpen = !st.OverlayOpen
				if !st.OverlayOpen {
					st.CloseMenus()
					if host.OnCloseSubMenus != nil {
						host.OnCloseSubMenus()
					}
				}
				st.Touch()
				return
			}
			next := host.currentPrefs().Normalized()
			next.Open = !next.Open
			if !next.Open {
				st.CloseMenus()
				if host.OnCloseSubMenus != nil {
					host.OnCloseSubMenus()
				}
			}
			if host.OnSavePrefs != nil {
				host.OnSavePrefs(next)
			}
			st.Touch()
		})
		ui.Show(func() bool { return stateMemo.Get().hasDot }, func() {
			ui.Box().Key(keyPrefix+"env-toggle-dot").Style(
				s.Position(s.Absolute), s.Top(toggleDotTop), s.Right(toggleDotRight),
				s.Width(toggleDotSize), s.Height(toggleDotSize), s.Radius(toggleDotSize/2),
				s.Background(p.Accent),
			).IgnoreInput(true)
		})
	})
}

func buildToggleLabel(base string, noted []string) string {
	if len(noted) == 0 {
		return base
	}
	parts := make([]string, 0, len(noted)+1)
	parts = append(parts, base)
	parts = append(parts, noted...)
	return strings.Join(parts, " · ")
}

func buildEmptySectionsPrompt(p theme.Palette, m locales.Messages, st *State) {
	hoverAnim := theme.HoverAttr(p.Animating)
	ui.Column().Key("env-card-empty").Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(theme.Space6)).Children(func() {
		label := m.EnvChooseSections()
		btn := ui.ButtonBase().Key("env-card-choose-sections").Group().Style(
			s.Width(s.Fill), s.MinHeight(theme.HeightForm),
			s.Padding(0, theme.Space10), s.Radius(p.RBtn), s.Cursor(s.CursorPointer),
			s.Background(s.Transparent), s.Hover(s.Background(p.CardHover)), s.Pressed(s.Background(p.Elevated)),
			s.TextColor(p.InkFaint), s.Hover(s.TextColor(p.InkMuted)), s.Pressed(s.TextColor(p.InkMuted)),
			hoverAnim,
		).Label(label).Ref(&st.SectionsAnchor)
		btn.OnClick(func() {
			wasOpen := st.SectionsMenu && !st.UsePointAnchor
			st.CloseMenus()
			if !wasOpen {
				st.SectionsMenu = true
				st.UsePointAnchor = false
				st.Touch()
			}
		})
		btn.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.MinHeight(theme.HeightForm), s.Gap(theme.Space10), s.Align(s.Center)).Children(func() {
				ui.Icon(icons.Settings2).Style(s.Width(14), s.Height(14), s.NoShrink(true))
				ui.Text(label).Style(s.FontSize(theme.FontCaption), s.SingleLine(true))
			})
		})
	})
}
