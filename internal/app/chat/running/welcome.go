package running

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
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
	lineState := a.resolveWelcomeLine(c, m, sid)

	winW, winH := c.Size()
	compact := winW > 0 && winW < kit.CompactWindowWidth
	if a.Composer.Panes.IsSplit() && cp != nil {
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
	heroSize, heroLH, heroTracking := float32(36)*fontScale, float32(1.15), float32(-0.9)*fontScale
	subSize, subLH, subTracking := float32(17)*fontScale, float32(1.4), float32(-0.17)*fontScale
	if compact {
		heroSize, heroLH, heroTracking = 30*fontScale, 1.2, -0.66*fontScale
		subSize, subLH, subTracking = 14*fontScale, 1.7, 0
	}
	topGap := max(float32(16), winH*0.40-150)

	welcomeShown := a.Composer.WelcomeShown
	welcomeScroll := &a.Composer.WelcomeScroll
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

			// 问候与副标题：和输入框左右缘自然对齐。
			ui.Column(c).FillWidth().MaxWidth(kit.WelcomeMaxWidth).Shrink(0).Padding(0, 2, 0, 2).Gap(8).Children(func() {
				ui.Text(c, greetingFor(m, c.Now())).FontSize(heroSize).FontWeight(500).
					LineHeight(heroLH).LetterSpacing(heroTracking).TextColor(p.Ink)

				// 保留 1lh 最小高度，副标题/每日一句占位与切换时不把输入框往下推。
				a.buildWelcomeSubtitleLine(c, p, cp, lineState, subSize, subLH, subTracking, reduced)
			})

			ui.Box(c).FillWidth().Height(28).Shrink(0) // mt-7

			// 居中对话输入框托盘。
			ui.Box(paneKey(cp, c, "welcome-composer-wrap")).FillWidth().MaxWidth(kit.WelcomeMaxWidth).Shrink(0).Children(func() {
				if buildComposer != nil {
					buildComposer()
				} else if a.host.BuildComposer != nil {
					a.host.BuildComposer(c, p, true)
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
			a.Composer.PendingDraft = prompt
			a.Composer.PendingFocusEnd = true
			a.Composer.InputHandle.Focus(c)
		})
	})
}
