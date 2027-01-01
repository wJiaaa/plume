// welcome.go 渲染新对话空状态欢迎页：居中柔灰渐变 Plume 双瓣羽毛 Logo + 个性化引导问候语 + 底部居中停靠输入框。
package running

import (
	"os"
	"os/user"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

var (
	welcomeUserNameOnce     sync.Once
	welcomeUserNameVal      string
	welcomeUserNameOverride atomic.Pointer[string]
)

// SetWelcomeUserNameForTest 供单元测试注入固定欢迎页称呼并返回恢复函数，消除跨机器用户名宽度漂移。
func SetWelcomeUserNameForTest(name string) func() {
	val := name
	prev := welcomeUserNameOverride.Swap(&val)
	return func() {
		welcomeUserNameOverride.Store(prev)
	}
}

func resolveWelcomeUserName() string {
	if p := welcomeUserNameOverride.Load(); p != nil {
		return *p
	}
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

func greetingFor(m locales.Messages, now time.Time) string {
	return GreetingFor(m, resolveWelcomeUserName(), now)
}

type welcomeLayout struct {
	logoSize, heroGap, textGroupGap, composerGap float32
	heroSize, heroLH, heroTracking               float32
	subSize, subLH, subTracking                  float32
}

// welcomeTargetPane 返回首页内容所属的窗格；未指定时取当前活动窗格。
func (a *view) welcomeTargetPane(cp *pane.ChatPane) *pane.ChatPane {
	if cp != nil {
		return cp
	}
	return a.app.ActivePane()
}

func (a *view) welcomeDraftFor(cp *pane.ChatPane) *pane.ComposerDraftState {
	target := a.welcomeTargetPane(cp)
	if target != nil {
		return &target.EnsureComposer().ComposerDraftState
	}
	return &a.app.Composer.ComposerDraftState
}

func (a *view) newWelcomeLineMemo() *ui.Memo[welcomeLineState] {
	c := ui.Current()
	return ui.NewMemo(func() welcomeLineState {
		ps := a.app.PluginsSignals()
		_, _ = ps.WatchLightSlots(), ps.WatchCatalog()
		if a.app.PluginSurfaces != nil {
			_ = a.app.PluginSurfaces.Rev()
		}
		return a.resolveWelcomeLine(c.Locale())
	})
}

func (a *view) newWelcomeLayoutMemo(
	cp *pane.ChatPane,
	winSize, paneSize ui.Reader[ui.Size],
	lineMemo *ui.Memo[welcomeLineState],
) *ui.Memo[welcomeLayout] {
	return ui.NewMemo(func() welcomeLayout {
		_ = a.app.WatchStageNav()
		st := lineMemo.Get()
		hasWelcomeLine := st.loading || st.text != ""
		winW := winSize.Get().Width
		compact := winW > 0 && winW < kit.CompactWindowWidth
		if a.app.Composer.Panes.IsSplit() && cp != nil {
			paneW := cp.WatchStageW()
			if paneW <= 0 && paneSize != nil {
				paneW = paneSize.Get().Width
			}
			if paneW > 0 && paneW < kit.CompactWindowWidth {
				compact = true
			}
		}
		fs := a.app.Prefs.FontSizeValue() / 14.0
		if compact {
			cg := float32(20)
			if hasWelcomeLine {
				cg = 18
			}
			return welcomeLayout{56, 12, 6, cg, 19 * fs, 1.3, -0.25 * fs, 13 * fs, 1.45, 0}
		}
		cg := float32(28)
		if hasWelcomeLine {
			cg = 24
		}
		return welcomeLayout{70, 16, 8, cg, 24 * fs, 1.3, -0.35 * fs, 14 * fs, 1.45, -0.05 * fs}
	})
}

func (a *view) buildWelcomeHero(
	pal ui.Reader[theme.Palette],
	cp *pane.ChatPane,
	draft *pane.ComposerDraftState,
	mountedAt time.Time,
	lineMemo *ui.Memo[welcomeLineState],
	layoutMemo *ui.Memo[welcomeLayout],
	readRed func() bool,
) {
	c := ui.Current()
	welcomeShown := draft.WelcomeShown
	hero := ui.Column().Key(paneScopedKey(cp, "welcome-hero")).Style(
		s.Width(s.Fill), s.MaxWidth(kit.WelcomeMaxWidth), s.NoShrink(true), s.Align(s.Center),
		s.Gap(func() float32 { return layoutMemo.Get().heroGap }),
	)
	playEntrance := false
	if !ui.Untrack(readRed) && !pal.Peek().Animating && draft.WelcomeAnimatedShown != welcomeShown+1 {
		draft.WelcomeAnimatedShown = welcomeShown + 1
		prof := motion.Peek()
		if !prof.Reduced && !prof.Instant && prof.Content.Duration > 0 {
			playEntrance = true
			var fromTr s.Transform
			if prof.Content.OffsetDIP > 0 {
				fromTr.Y = prof.Content.OffsetDIP
			} else if prof.Content.StartScale > 0 && prof.Content.StartScale < 1 {
				fromTr.Scale = prof.Content.StartScale
			}
			anim.AnimateFrom(hero, fromTr, s.Transform{}, prof.Content.StartAlpha, 1, ui.Animation{
				Duration: prof.Content.Duration,
				Ease:     motion.Curve(prof.Content.Curve),
			})
		}
	}
	hero.Children(func() {
		a.buildHeroBrandMark(cp, layoutMemo, playEntrance, readRed)
		ui.Column().Key(paneScopedKey(cp, "welcome-copy")).Style(
			s.Width(s.Fill), s.Align(s.Center),
			s.Gap(func() float32 { return layoutMemo.Get().textGroupGap }),
		).Children(func() {
			greetEl := ui.Text(func() string { return greetingFor(locales.In(c.Locale()), mountedAt) }).Key(paneScopedKey(cp, "welcome-greeting")).Style(
				s.FontSize(func() float32 { return layoutMemo.Get().heroSize }),
				s.FontWeight(theme.WeightRegular),
				s.LineHeight(func() float32 { return layoutMemo.Get().heroLH }),
				s.LetterSpacing(func() float32 { return layoutMemo.Get().heroTracking }),
				s.TextColor(s.Palette.Text),
				s.TextAlign(s.Center),
			)
			if ps := a.app.PaneScopeFor(a.welcomeTargetPane(cp)); ps != nil {
				ps.WelcomeGreetingEl = greetEl
				ui.OnCleanup(func() {
					if ps.WelcomeGreetingEl == greetEl {
						ps.WelcomeGreetingEl = ui.Element{}
					}
				})
			}
			a.buildWelcomeLine(pal, cp, lineMemo,
				func() float32 { return layoutMemo.Get().subSize },
				func() float32 { return layoutMemo.Get().subLH },
				func() float32 { return layoutMemo.Get().subTracking },
				readRed,
			)
		})
	})
}

// buildHeroBrandMark 挂载首页羽毛标志，并登记它的位置供首次启动开场对齐。
// 开场一开始就给首页截图，截图里的羽毛必须已经停稳，所以那时不播落羽入场。
func (a *view) buildHeroBrandMark(cp *pane.ChatPane, layoutMemo *ui.Memo[welcomeLayout], playEntrance bool, readRed func() bool) {
	target := a.welcomeTargetPane(cp)
	intro := &a.app.WindowForPane(target).Intro
	mark := buildWelcomeBrandMark(welcomeBrandMarkSpec{
		Pane:         cp,
		Size:         func() s.Length { return s.Px(layoutMemo.Get().logoSize) },
		PlayEntrance: playEntrance && !intro.FoxSuppressed(),
		ReadReduced:  readRed,
		Painted:      intro.WatchLogoPainted,
	})
	if ps := a.app.PaneScopeFor(target); ps != nil {
		ps.WelcomeLogoEl = mark
		ui.OnCleanup(func() {
			if ps.WelcomeLogoEl == mark {
				ps.WelcomeLogoEl = ui.Element{}
			}
		})
	}
}

// buildPersistentComposerStage 在单一常驻容器内统一承载欢迎页 9:11 光学居中滚动与对话态底部停靠，
// 确保 buildComposer 在 ChatPane 全生命周期仅挂载一次，且多行草稿与审批卡增高在同一 Flex 排版内零滞后完成。
func (a *view) buildPersistentComposerStage(cp *pane.ChatPane, opts PersistentStageOptions, buildComposer func()) {
	c := ui.Current()
	pal := theme.Reader()
	palRed := theme.ReducedOf(pal)
	readRed := func() bool { return a.app.ReduceMotion() || palRed() }
	lineMemo := a.newWelcomeLineMemo()

	winSize := c.Size()
	var paneSize ui.Reader[ui.Size]
	if cp != nil && cp.PaneHandle != (ui.Element{}) {
		paneSize = cp.PaneHandle.Size()
	}
	layoutMemo := a.newWelcomeLayoutMemo(cp, winSize, paneSize, lineMemo)

	draft := a.welcomeDraftFor(cp)
	welcomeScroll := draft.EnsureWelcomeScroll()
	var scSize ui.Reader[ui.Size]
	viewportHMemo := ui.NewMemo(func() float32 {
		if h := a.liveWelcomeViewportHeight(cp); h > 0 {
			return h
		}
		if opts.StageSize != nil {
			if h := opts.StageSize.Get().Height; h > 0 {
				return h
			}
		}
		if scSize != nil {
			if h := scSize.Get().Height; h > 0 {
				return h
			}
		}
		if h := a.resolveWelcomeViewportHeight(cp, winSize); h > 0 {
			return h
		}
		return draft.WelcomeLastH
	})

	isNotCentered := func() bool { return !opts.Centered.Get() }
	var sc ui.Element

	// ShowSession("") 重置新对话时会把 draft.WelcomeScroll 置空；监听导航与草稿变更先同步请求滚回顶部，
	// 再于下一帧 AfterFrame（紧贴同帧 tracks.sync(true) 写回 y=0 之前）把常驻滚动状态回挂，避免帧前读到旧偏移。
	type scrollSyncKey struct {
		centered bool
		nav      statenav.StageNavSnapshot
		draftRev uint64
	}
	firstScrollSync := true
	ui.Watch(func() scrollSyncKey {
		var draftRev uint64
		if cp != nil {
			draftRev = cp.EnsureComposer().ComposerSignals().WatchDraftRev()
		}
		return scrollSyncKey{
			centered: opts.Centered.Get(),
			nav:      a.app.WatchStageNav(),
			draftRev: draftRev,
		}
	}, func(cur, _ scrollSyncKey) {
		if firstScrollSync {
			firstScrollSync = false
			return
		}
		if !cur.centered {
			if sc.Valid() {
				sc.ScrollTo(0, 0)
			}
			welcomeScroll.ScrollTo(0, 0)
			return
		}
		if draft.WelcomeScroll == nil {
			if sc.Valid() {
				sc.ScrollTo(0, 0)
			}
			welcomeScroll.ScrollTo(0, 0)
		}
	})
	ui.AfterFrame(func() {
		if ui.Untrack(opts.Centered.Get) && draft.WelcomeScroll == nil {
			draft.WelcomeScroll = welcomeScroll
		}
	})

	wrap := ui.Column().Key(paneScopedKey(cp, "composer-float-host")).Style(
		s.Position(s.Absolute),
		s.Left(0),
		s.ZIndex(28),
		s.Dynamic(func() s.Attr {
			if opts.Centered.Get() {
				return s.Of(s.Top(0), s.Bottom(0), s.Right(0), s.Overflow(s.Clip))
			}
			var dockW float32
			if opts.DockWidth != nil {
				dockW = opts.DockWidth.Get()
			}
			return s.Of(s.Right(s.Px(dockW)), s.Bottom(0), s.Overflow(s.Visible))
		}),
	).PassThrough(isNotCentered)

	wrap.Children(func() {
		sc = ui.Box().Key(paneScopedKey(cp, "welcome-scroll")).
			TrackScroll(welcomeScroll).
			Scrollbars(false).
			PassThrough(isNotCentered).
			Style(s.Dynamic(func() s.Attr {
				if opts.Centered.Get() {
					return s.Of(s.Width(s.Fill), s.Grow(1), s.Shrink(1), s.MinHeight(0), s.Overflow(s.Scroll))
				}
				return s.Of(s.Width(s.Fill), s.Overflow(s.Visible))
			}))
		scSize = sc.Size()
		sc.Children(func() {
			body := ui.Column().Key(paneScopedKey(cp, "welcome-body")).
				PassThrough(isNotCentered).
				Style(s.Dynamic(func() s.Attr {
					if opts.Centered.Get() {
						h := viewportHMemo.Get()
						if h > 0 {
							draft.WelcomeLastH = h
						}
						return s.Of(
							s.Width(s.Fill),
							s.MinHeight(s.Px(h)),
							s.Align(s.Center),
							s.Padding(0, 24, 24, 24),
						)
					}
					return s.Of(s.Width(s.Fill))
				}))
			// 指针坐标已由窗口根容器 rootEl.OnPointerMove 统一广播至 win.NotifyPointerMove；
			// 此处为对话态 PassThrough 透明壳，不重复挂 OnPointerMove 以免整块底栏落入 MyGo WebViewPlacement.Covers。
			body.Children(func() {
				ui.Show(opts.Centered.Get, func() {
					// 因为常驻宿主只在启动时挂载一次，所以须在每次真正进入欢迎页时采集当前时间以匹配当下时段问候。
					enteredAt := c.Now()
					a.buildHomeBackdrop(pal, cp, readRed)
					// 上 9 / 下 11 光学居中，让品牌标志、问候语与极简输入框整体稳落画布视觉中心。
					ui.Box().Style(s.Width(s.Fill), s.MinHeight(24), s.Grow(9))
					a.buildWelcomeHero(pal, cp, draft, enteredAt, lineMemo, layoutMemo, readRed)
					ui.Box().Style(s.Height(func() s.Length { return s.Px(layoutMemo.Get().composerGap) }), s.NoShrink(true))
				})
				ui.Box().Key(paneScopedKey(cp, "welcome-composer-wrap")).Style(
					s.Width(s.Fill),
					s.NoShrink(true),
					s.Dynamic(func() s.Attr {
						if opts.Centered.Get() {
							return s.MaxWidth(kit.WelcomeMaxWidth)
						}
						return s.Attr{}
					}),
				).PassThrough(true).Children(buildComposer)
				ui.Show(opts.Centered.Get, func() {
					ui.Box().Style(s.Width(s.Fill), s.MinHeight(24), s.Grow(11))
				})
			})
		})
		ui.Show(opts.Centered.Get, func() {
			layout.OverlayScrollbar(layout.OverlayScrollbarSpec{
				Key:           paneScopedKey(cp, "welcome-sb"),
				State:         welcomeScroll,
				ScrollElement: sc,
				ViewHeight:    viewportHMemo.Get,
				TopInset:      6,
				BottomInset:   func() float32 { return 6 },
			})
		})
	})
}

func (a *view) welcomeBannerHeight(cp *pane.ChatPane) float32 {
	target := a.welcomeTargetPane(cp)
	if target != nil && target.BannerH != nil {
		if h := target.BannerH(); h > 0 {
			return h
		}
	}
	return 0
}

func (a *view) liveWelcomeViewportHeight(cp *pane.ChatPane) float32 {
	// LiveStageH 仅在单栏非分屏布局形态下由面板堆叠容器绑定。
	if cp == nil || (cp.IsPrimary() && !a.app.Composer.Panes.IsSplit()) {
		if a.app.ChatSplit.LiveStageH != nil {
			if h := a.app.ChatSplit.LiveStageH(); h > 0 {
				return max(float32(0), h-a.welcomeBannerHeight(cp))
			}
		}
	}
	return 0
}

// resolveWelcomeViewportHeight 在新挂载首帧 sc.Size().Height 尚未提交（为 0）且无 LiveStageH 时，
// 按「同窗格历史高度 → 主舞台静态高度 → 窗口净高」优先级扣除顶部提示条高度提供精确回退，避免 Grow(9) 塌缩引起输入框单帧跳闪。
func (a *view) resolveWelcomeViewportHeight(cp *pane.ChatPane, winSize ui.Reader[ui.Size]) float32 {
	bannerH := a.welcomeBannerHeight(cp)
	if cp != nil && cp.StageH > 0 {
		return max(float32(0), cp.StageH-bannerH)
	}
	if cp == nil {
		if a.app.ChatSplit.StageH() > 0 {
			return max(float32(0), a.app.ChatSplit.StageH()-bannerH)
		}
	} else if cp.IsPrimary() && a.app.ChatSplit.StageH() > 0 {
		_ = a.app.EnsurePanes()
		if cp.StageH > 0 {
			return max(float32(0), cp.StageH-bannerH)
		}
	}
	if cp != nil && cp.PaneRect.H > 0 {
		return max(float32(0), cp.PaneRect.H-bannerH)
	}
	if cp != nil && cp.PaneHandle.Valid() {
		if h := cp.PaneHandle.Bounds().H; h > 0 {
			return max(float32(0), h-bannerH)
		}
	}
	if a.app.ChatPaneHandle.Valid() {
		if h := a.app.ChatPaneHandle.Bounds().H; h > 0 {
			return max(float32(0), h-bannerH)
		}
	}
	if winSize != nil {
		if wh := winSize.Get().Height - kit.MainToolbarHeight - kit.CardInset - 2; wh > 0 {
			return max(float32(0), wh-bannerH)
		}
	}
	return 0
}
