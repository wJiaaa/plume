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
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if i := strings.IndexByte(s, ','); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	if i := strings.LastIndexByte(s, '\\'); i >= 0 {
		s = strings.TrimSpace(s[i+1:])
	}
	if s == "" {
		return ""
	}
	if parts := strings.Fields(s); len(parts) > 1 {
		s = parts[0]
	}
	if isUsername && isAllLowerASCII(s) {
		r, size := utf8.DecodeRuneInString(s)
		if r != utf8.RuneError && size > 0 {
			s = string(unicode.ToUpper(r)) + s[size:]
		}
	}
	return s
}

func isAllLowerASCII(s string) bool {
	if s == "" {
		return false
	}
	hasLetter := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' {
			hasLetter = true
			continue
		}
		if c >= '0' && c <= '9' || c == '_' || c == '-' || c == '.' {
			continue
		}
		return false
	}
	return hasLetter
}

func timeGreeting(m locales.Messages, now time.Time) string {
	hour := now.Hour()
	switch {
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
	default:
		return m.WelcomeGreetingEvening()
	}
}

// Greeting 返回当前语言、本机时段与用户名对应的欢迎引导文案；无可用用户名时回退通用时段文案。
func Greeting(now time.Time) string {
	return GreetingFor(locales.In(i18n.Locale()), resolveWelcomeUserName(), now)
}

// GreetingFor 按指定语言、称呼与本机时间生成「时段问候 + 引导语」文案，供界面渲染与单元测试复用。
func GreetingFor(m locales.Messages, name string, now time.Time) string {
	g := timeGreeting(m, now)
	name = strings.TrimSpace(name)
	if name == "" {
		return m.WelcomeHeroPromptGeneric(g)
	}
	return m.WelcomeHeroPrompt(g, name)
}

// GreetingForName 按指定语言与称呼结合当前本机时间生成欢迎引导文案。
func GreetingForName(m locales.Messages, name string) string {
	return GreetingFor(m, name, time.Now())
}

func greetingFor(m locales.Messages, now time.Time) string {
	return GreetingFor(m, resolveWelcomeUserName(), now)
}

// buildWelcomeFor 渲染极简新对话欢迎页：
// 柔灰渐变 Plume 双瓣羽毛 Logo、个性化问候语、可选居中欢迎页扩展行与极简单层输入框整体光学垂直居中；
// 矮窗或多行草稿超出视口时由外层 NativeScroll 接管平滑纵向滚动。
func (a *view) buildWelcomeFor(c *ui.Context, p theme.Palette, cp *state.ChatPane, buildComposer func()) {
	m := locales.In(c.Locale())
	lineState := a.resolveWelcomeLine(c)
	hasWelcomeLine := lineState.loading || lineState.text != ""

	winW, _ := c.Size()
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
	logoSize := float32(70)
	heroGap := float32(16)
	textGroupGap := float32(8)
	composerGap := float32(28)
	if hasWelcomeLine {
		composerGap = 24
	}
	heroSize, heroLH, heroTracking := float32(24)*fontScale, float32(1.3), float32(-0.35)*fontScale
	subSize, subLH, subTracking := float32(14)*fontScale, float32(1.45), float32(-0.05)*fontScale
	if compact {
		logoSize = 56
		heroGap = 12
		textGroupGap = 6
		composerGap = 20
		if hasWelcomeLine {
			composerGap = 18
		}
		heroSize, heroLH, heroTracking = 19*fontScale, 1.3, -0.25*fontScale
		subSize, subLH, subTracking = 13*fontScale, 1.45, 0
	}

	welcomeShown := a.Composer.WelcomeShown
	welcomeScroll := &a.Composer.WelcomeScroll
	if cp != nil && !a.IsLegacyPrimaryPane(cp) {
		welcomeShown = cp.Composer.WelcomeShown
		welcomeScroll = &cp.Composer.WelcomeScroll
	}
	fallbackH := a.resolveWelcomeViewportHeight(c, cp)
	screenKey := fmt.Sprintf("welcome-screen-%d", welcomeShown)
	var viewportH float32
	anim.NativeScroll(c, p, paneScopedKey(cp, screenKey), welcomeScroll, anim.NativeScrollOptions{
		Reduced:         reduced,
		TopInset:        6,
		BottomInset:     6,
		OnScrollElement: func(sc ui.Element) { viewportH = sc.Bounds().H },
	}, func() {
		if viewportH <= 0 {
			viewportH = fallbackH
		}
		ui.Column(c).FillWidth().MinHeight(viewportH).AlignItems(ui.Center).Padding(0, 24, 24, 24).Children(func() {
			// 上 9 / 下 11 光学居中，让品牌标志、问候语与极简输入框整体稳落画布视觉中心。
			ui.Box(c).FillWidth().MinHeight(24).Grow(9)

			hero := ui.Column(paneKey(cp, c, "welcome-hero")).FillWidth().MaxWidth(kit.WelcomeMaxWidth).Shrink(0).
				AlignItems(ui.Center).Gap(heroGap)
			if !reduced {
				anim.AnimateFrom(c, hero, ui.Pose{Y: 10, Scale: 0.96, Fade: 1}, ui.Pose{}, ui.Animation{
					Duration: anim.PlumeDurationReveal,
					Ease:     anim.EasePlumeOut,
				})
			}
			hero.Children(func() {
				buildWelcomeBrandMark(c, p, cp, logoSize)
				ui.Column(paneKey(cp, c, "welcome-copy")).FillWidth().AlignItems(ui.Center).Gap(textGroupGap).Children(func() {
					ui.Text(paneKey(cp, c, "welcome-greeting"), greetingFor(m, c.Now())).
						FontSize(heroSize).FontWeight(theme.WeightRegular).
						LineHeight(heroLH).LetterSpacing(heroTracking).
						TextColor(p.Ink).TextAlign(ui.Center)
					a.buildWelcomeLine(c, p, cp, lineState, subSize, subLH, subTracking, reduced)
				})
			})

			ui.Box(c).Height(composerGap).Shrink(0)

			// 紧随问候语下方的垂直居中极简输入框；发送首条消息后通过非线性 FLIP 弹簧飞落到底部。
			ui.Box(paneKey(cp, c, "welcome-composer-wrap")).FillWidth().MaxWidth(kit.WelcomeMaxWidth).Shrink(0).Children(func() {
				if buildComposer != nil {
					buildComposer()
				} else if a.host.BuildComposer != nil {
					a.host.BuildComposer(c, p, true)
				}
			})

			ui.Box(c).FillWidth().MinHeight(24).Grow(11)
		})
	})
}

// resolveWelcomeViewportHeight 在新挂载首帧 sc.Bounds().H 尚未提交（为 0）时，
// 按「当前帧舞台净高 → 同窗格历史高度 → 窗口高度」优先级提供精确回退，避免 Grow(9) 塌缩引起输入框单帧跳闪。
func (a *view) resolveWelcomeViewportHeight(c *ui.Context, cp *state.ChatPane) float32 {
	if cp != nil && cp.StageH > 0 {
		return cp.StageH
	}
	if (cp == nil || a.IsLegacyPrimaryPane(cp)) && a.ChatSplit.StageH > 0 {
		return a.ChatSplit.StageH
	}
	if cp != nil && cp.PaneRect.H > 0 {
		return cp.PaneRect.H
	}
	if cp != nil {
		if h := cp.PaneHandle.Bounds(c).H; h > 0 {
			return h
		}
	}
	if _, winH := c.Size(); winH > 0 {
		return winH
	}
	return 0
}
