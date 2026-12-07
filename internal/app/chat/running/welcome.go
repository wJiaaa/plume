// welcome.go 渲染新对话空状态欢迎页：居中柔灰渐变 Plume 双瓣羽毛 Logo + 个性化引导问候语 + 底部居中停靠输入框。
package running

import (
	"fmt"
	"os"
	"os/user"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

var (
	welcomeUserNameOnce sync.Once
	welcomeUserNameVal  string
)

func resolveWelcomeUserName() string {
	welcomeUserNameOnce.Do(func() {
		var displayName, username string
		if u, err := user.Current(); err == nil && u != nil {
			displayName = u.Name
			username = u.Username
		}
		if username == "" {
			if v := strings.TrimSpace(os.Getenv("USER")); v != "" {
				username = v
			} else {
				username = strings.TrimSpace(os.Getenv("USERNAME"))
			}
		}
		welcomeUserNameVal = formatWelcomeUserName(displayName, username)
	})
	return welcomeUserNameVal
}

// formatWelcomeUserName 从系统显示名与登录名中提取简短称呼（优先显示名首段，回退清洗后的登录名）。
func formatWelcomeUserName(displayName, username string) string {
	if name := cleanWelcomeName(displayName, false); name != "" {
		return name
	}
	return cleanWelcomeName(username, true)
}

func cleanWelcomeName(raw string, isUsername bool) string {
	str := strings.TrimSpace(raw)
	if str == "" {
		return ""
	}
	if i := strings.IndexByte(str, ','); i >= 0 {
		str = strings.TrimSpace(str[:i])
	}
	if i := strings.LastIndexByte(str, '\\'); i >= 0 {
		str = strings.TrimSpace(str[i+1:])
	}
	if str == "" {
		return ""
	}
	if parts := strings.Fields(str); len(parts) > 1 {
		str = parts[0]
	}
	if isUsername && isAllLowerASCII(str) {
		r, size := utf8.DecodeRuneInString(str)
		if r != utf8.RuneError && size > 0 {
			str = string(unicode.ToUpper(r)) + str[size:]
		}
	}
	return str
}

func isAllLowerASCII(str string) bool {
	if str == "" {
		return false
	}
	hasLetter := false
	for i := 0; i < len(str); i++ {
		ch := str[i]
		if ch >= 'a' && ch <= 'z' {
			hasLetter = true
			continue
		}
		if ch >= '0' && ch <= '9' || ch == '_' || ch == '-' || ch == '.' {
			continue
		}
		return false
	}
	return hasLetter
}

// Greeting 返回当前语言与本机用户对应的欢迎引导文案；无可用用户名时回退通用文案。
func Greeting(_ time.Time) string {
	return GreetingForName(locales.In(i18n.Locale()), resolveWelcomeUserName())
}

// GreetingForName 按指定语言与称呼生成欢迎引导文案，供界面渲染与单元测试复用。
func GreetingForName(m locales.Messages, name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return m.WelcomeHeroPromptGeneric()
	}
	return m.WelcomeHeroPrompt(name)
}

func greetingFor(m locales.Messages, _ time.Time) string {
	return GreetingForName(m, resolveWelcomeUserName())
}

type welcomeLayout struct {
	logoSize, heroGap, textGroupGap, composerGap float32
	heroSize, heroLH, heroTracking               float32
	subSize, subLH, subTracking                  float32
}

// buildWelcomeFor 渲染极简新对话欢迎页：
// 柔灰渐变 Plume 双瓣羽毛 Logo、个性化问候语、可选居中「每日一句」与极简单层输入框整体光学垂直居中；
// 矮窗或多行草稿超出视口时由外层 NativeScroll 接管平滑纵向滚动。
func (a *view) buildWelcomeFor(p theme.Palette, cp *state.ChatPane, buildComposer func()) {
	c := ui.Current()
	loc := c.Locale()
	m, reduced := locales.In(loc), a.ReduceMotion() || p.Reduced
	lineMemo := ui.NewMemo(func() welcomeLineState {
		_ = a.Signals.Watch(kit.DomainPlugins)
		return a.resolveWelcomeLine(loc)
	})

	winSize := c.Size()
	var paneSize ui.Reader[ui.Size]
	if cp != nil && cp.PaneHandle != (ui.Element{}) {
		paneSize = cp.PaneHandle.Size()
	}
	layoutMemo := ui.NewMemo(func() welcomeLayout {
		st := lineMemo.Get()
		hasQuote := st.loading || st.text != ""
		winW := winSize.Get().Width
		compact := winW > 0 && winW < kit.CompactWindowWidth
		if a.Composer.Panes.IsSplit() && cp != nil {
			paneW := cp.StageW
			if paneW <= 0 && paneSize != nil {
				paneW = paneSize.Get().Width
			}
			if paneW > 0 && paneW < kit.CompactWindowWidth {
				compact = true
			}
		}
		fs := a.Prefs.FontSizeValue() / 14.0
		if compact {
			cg := float32(20)
			if hasQuote {
				cg = 18
			}
			return welcomeLayout{56, 12, 6, cg, 19 * fs, 1.3, -0.25 * fs, 13 * fs, 1.45, 0}
		}
		cg := float32(28)
		if hasQuote {
			cg = 24
		}
		return welcomeLayout{70, 16, 8, cg, 24 * fs, 1.3, -0.35 * fs, 14 * fs, 1.45, -0.05 * fs}
	})

	draft := &a.Composer.ComposerDraftState
	if cp != nil && !a.IsLegacyPrimaryPane(cp) {
		draft = &cp.Composer.ComposerDraftState
	}
	welcomeShown := draft.WelcomeShown
	welcomeScroll := draft.EnsureWelcomeScroll()
	screenKey := fmt.Sprintf("welcome-screen-%d", welcomeShown)
	var scSize ui.Reader[ui.Size]
	anim.NativeScroll(p, paneScopedKey(cp, screenKey), welcomeScroll, anim.NativeScrollOptions{
		Reduced:         reduced,
		TopInset:        6,
		BottomInset:     6,
		OnScrollElement: func(sc ui.Element) { scSize = sc.Size() },
	}, func() {
		ui.Column().Style(
			s.Width(s.Fill),
			s.MinHeight(func() s.Length {
				if scSize != nil {
					if h := scSize.Get().Height; h > 0 {
						draft.WelcomeLastH = h
						return s.Px(h)
					}
				}
				if cp != nil && cp.PaneRect.H > 0 {
					draft.WelcomeLastH = cp.PaneRect.H
					return s.Px(cp.PaneRect.H)
				}
				if a.ChatPaneHandle.Valid() {
					if h := a.ChatPaneHandle.Bounds().H; h > 0 {
						draft.WelcomeLastH = h
						return s.Px(h)
					}
				}
				if draft.WelcomeLastH > 0 {
					return s.Px(draft.WelcomeLastH)
				}
				if wh := winSize.Get().Height - kit.MainToolbarHeight - kit.CardInset - 2; wh > 0 {
					return s.Px(wh)
				}
				return s.Px(0)
			}),
			s.Align(s.Center),
			s.Padding(0, 24, 24, 24),
		).Children(func() {
			// 上 9 / 下 11 光学居中，让品牌标志、问候语与极简输入框整体稳落画布视觉中心。
			ui.Box().Style(s.Width(s.Fill), s.MinHeight(24), s.Grow(9))

			hero := ui.Column().Key(paneScopedKey(cp, "welcome-hero")).Style(
				s.Width(s.Fill), s.MaxWidth(kit.WelcomeMaxWidth), s.NoShrink(true), s.Align(s.Center),
				s.Gap(func() float32 { return layoutMemo.Get().heroGap }),
			)
			if !reduced && !p.Animating && draft.WelcomeAnimatedShown != welcomeShown+1 {
				draft.WelcomeAnimatedShown = welcomeShown + 1
				anim.AnimateFrom(hero, s.Transform{Y: 10, Scale: 0.96}, s.Transform{}, 0, 1, ui.Animation{
					Duration: anim.PlumeDurationReveal,
					Ease:     anim.EasePlumeOut,
				})
			}
			hero.Children(func() {
				buildWelcomeBrandMark(p, cp, func() s.Length { return s.Px(layoutMemo.Get().logoSize) })
				ui.Column().Key(paneScopedKey(cp, "welcome-copy")).Style(
					s.Width(s.Fill), s.Align(s.Center),
					s.Gap(func() float32 { return layoutMemo.Get().textGroupGap }),
				).Children(func() {
					ui.Text(greetingFor(m, c.Now())).Key(paneScopedKey(cp, "welcome-greeting")).Style(
						s.FontSize(func() float32 { return layoutMemo.Get().heroSize }),
						s.FontWeight(theme.WeightRegular),
						s.LineHeight(func() float32 { return layoutMemo.Get().heroLH }),
						s.LetterSpacing(func() float32 { return layoutMemo.Get().heroTracking }),
						s.TextColor(p.Ink),
						s.TextAlign(s.Center),
					)
					a.buildWelcomeQuoteLine(p, cp, lineMemo,
						func() float32 { return layoutMemo.Get().subSize },
						func() float32 { return layoutMemo.Get().subLH },
						func() float32 { return layoutMemo.Get().subTracking },
						reduced,
					)
				})
			})

			ui.Box().Style(s.Height(func() s.Length { return s.Px(layoutMemo.Get().composerGap) }), s.NoShrink(true))

			// 紧随问候语下方的垂直居中极简输入框；发送首条消息后通过非线性 FLIP 弹簧飞落到底部。
			ui.Box().Key(paneScopedKey(cp, "welcome-composer-wrap")).Style(
				s.Width(s.Fill), s.MaxWidth(kit.WelcomeMaxWidth), s.NoShrink(true),
			).Children(func() {
				if buildComposer != nil {
					buildComposer()
				} else if a.host.BuildComposer != nil {
					a.host.BuildComposer(p, true)
				}
			})

			ui.Box().Style(s.Width(s.Fill), s.MinHeight(24), s.Grow(11))
		})
	})
}
