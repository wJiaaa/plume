// toggle.go 渲染对话顶栏右侧的环境卡片开关按钮，并在卡片收起且存在提醒时展示强调色圆点与拼接提示。
package environment

import (
	"strings"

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
func BuildToggle(c *ui.Context, p theme.Palette, m locales.Messages, st *State, host Host, sections []SectionSnapshot) {
	BuildToggleScoped(c, p, m, st, host, sections, "", true)
}

// BuildToggleScoped 按指定键前缀渲染环境卡片开关按钮，支持双分屏左右顶栏并行渲染而不发生键碰撞。
func BuildToggleScoped(c *ui.Context, p theme.Palette, m locales.Messages, st *State, host Host, sections []SectionSnapshot, keyPrefix string, bindHandle bool) {
	if st == nil {
		return
	}
	effectiveOpen := st.IsEffectiveOpen(host.Mode, host.Prefs)
	var noted []string
	if !effectiveOpen {
		noted = CollectAttention(host.Prefs, sections)
	}
	label := buildToggleLabel(m.EnvToggleLabel(), noted)

	var handle *ui.Handle
	if bindHandle {
		handle = &st.ToggleBtn
	}
	wrap := ui.Box(c.Key(keyPrefix+"env-toggle-wrap")).Size(theme.HeightMD, theme.HeightMD).Shrink(0)
	if bindHandle {
		st.TogglePressedInside = wrap.PressedInside()
	}
	wrap.Children(func() {
		action.IconButton(c, p, action.IconSpec{
			Key:         keyPrefix + "env-toggle",
			Icon:        icons.SquareMenu,
			Label:       label,
			Tooltip:     label,
			Size:        theme.HeightMD,
			IconSize:    toggleIconSize,
			Radius:      p.RBtn,
			Active:      effectiveOpen,
			Expanded:    effectiveOpen,
			HasExpanded: true,
			ShrinkZero:  true,
			Handle:      handle,
			OnClick: func() {
				if host.Mode == ModeOverlay {
					st.OverlayOpen = !st.OverlayOpen
					if !st.OverlayOpen {
						st.CloseMenus()
						if host.OnCloseSubMenus != nil {
							host.OnCloseSubMenus()
						}
					}
					return
				}
				next := host.Prefs.Normalized()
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
			},
		})
		if len(noted) > 0 {
			ui.Box(c.Key(keyPrefix+"env-toggle-dot")).Absolute().Top(toggleDotTop).Right(toggleDotRight).
				Size(toggleDotSize, toggleDotSize).Radius(toggleDotSize / 2).
				Background(p.Accent).IgnoreInput(true)
		}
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
