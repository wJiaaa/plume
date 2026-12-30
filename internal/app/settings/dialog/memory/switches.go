// switches.go 渲染记忆设置页顶部卡片：个人规范入口、自动记忆开关与空闲时自动总结开关。
package memory

import (
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

// autoHighlightDuration 是从别处跳来时「自动记忆」一行保持高亮的时长，之后淡出。
const autoHighlightDuration = 2 * time.Second

func buildSwitchesCard(r ui.Reader[theme.Palette], st *State, host Host) {
	watchAutoHighlight(st)
	autoSumDisabledReason := strings.TrimSpace(host.AutoSummarizeDisabledReason)
	ui.Column().Key("memory-switches-card").Style(
		s.Width(s.Fill), s.BorderWidth(1), s.Overflow(s.Clip),
		table.SectionCardStyle(r),
	).Children(func() {
		buildCardRow(r, cardRowSpec{
			Key: "memory-personal-rules", Title: locales.MemPersonalRulesTitle, Detail: locales.MemPersonalRulesDetail,
			Control: func() {
				action.Button(action.ButtonSpec{
					Key: "memory-personal-rules-edit", Label: locales.MemPersonalRulesEdit, Tone: action.ToneSecondary,
					OnClick: func() {
						if host.OnEditPersonalRules != nil {
							host.OnEditPersonalRules()
						}
					},
				})
			},
		})
		buildSwitchRow(r, "memory-sw-auto", locales.MemAutoTitle, locales.MemAutoDetail, "", st.autoMemorySig, st.watchAutoHighlight, func(on bool) {
			next := st.Settings
			next.UserEnabled, next.ProjectEnabled = on, on
			_ = SaveSettings(st, host, next) // 错误写入 st.ActionError 横幅。
		})
		buildSwitchRow(r, "memory-sw-autosum", locales.MemSwitchAutoSumTitle, locales.MemSwitchAutoSumDetail, autoSumDisabledReason, st.autoSumEnabledSig, nil, func(on bool) {
			if autoSumDisabledReason != "" {
				return
			}
			next := st.Settings
			next.AutoSummarizeEnabled = on
			_ = SaveSettings(st, host, next) // 错误写入 st.ActionError 横幅。
		})
	})
}

func watchAutoHighlight(st *State) {
	c := ui.Current()
	var cancel func()
	stop := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	ui.Watch(st.watchAutoHighlight, func(on, _ bool) {
		stop()
		if on {
			cancel = c.After(autoHighlightDuration, func() {
				cancel = nil
				st.setAutoHighlight(false)
			})
		}
	})
	ui.OnCleanup(func() {
		stop()
		// 高亮途中离开页面时直接作废，避免下次从导航正常进来又亮一次。
		st.autoHighlight, st.autoHighlightSig = false, nil
	})
}

func buildSwitchRow(
	r ui.Reader[theme.Palette], key string, title, detail func() string, disabledReason string,
	checked *ui.Signal[bool], highlight func() bool, onChange func(bool),
) {
	disabled := strings.TrimSpace(disabledReason) != ""
	buildCardRow(r, cardRowSpec{
		Key: key, Title: title, Detail: detail, DisabledReason: disabledReason, Highlight: highlight,
		Control: func() {
			sw := form.SwitchDisabled(key, func() string { return locales.MemSwitchAria(title()) }, checked, disabled, onChange)
			if disabled {
				sw.Tooltip(disabledReason)
			}
		},
	})
}

type cardRowSpec struct {
	Key            string
	Title, Detail  func() string
	DisabledReason string
	Highlight      func() bool
	Control        func()
}

func buildCardRow(r ui.Reader[theme.Palette], spec cardRowSpec) {
	disabled := strings.TrimSpace(spec.DisabledReason) != ""
	attrs := []s.Attr{s.Width(s.Fill), s.Padding(theme.Space12, theme.Space16), s.Align(s.Center), s.Gap(theme.Space12)}
	if spec.Highlight != nil {
		glow := theme.AnimateToOrJump(func() float32 {
			if spec.Highlight() {
				return 1
			}
			return 0
		}, ui.Animation{Duration: motion.DurationLarge, Ease: motion.EaseOut}, theme.ReducedOf(r))
		attrs = append(attrs, s.Background(func() s.Color {
			cur := r.Get()
			return cur.Accent.Alpha(theme.Lerp(0.10, 0.18, cur.DarkMix) * glow.Get())
		}))
	}
	titleCol := s.Palette.Text
	if disabled {
		titleCol = s.Palette.TextMuted
	}
	ui.Row().Key(spec.Key + "-row").Style(attrs...).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space4)).Children(func() {
			ui.Text(spec.Title).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(titleCol))
			ui.Text(spec.Detail).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(s.Palette.TextMuted))
			if disabled {
				ui.Text(spec.DisabledReason).Key(spec.Key+"-disabled-reason").Style(
					s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(s.Palette.Warning),
				)
			}
		})
		spec.Control()
	})
}
