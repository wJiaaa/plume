// widgets.go 收口应用层常用的 UI 按钮、输入框、开关、拖拽分隔条、空态与统计微控件入口。
package kit

import (
	"bytes"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/markdownstyle"
	"plume/internal/ui/tokens/theme"
)

// CopyIconButton 渲染带复制成功短暂打勾反馈的图标按钮（自动填充默认本地化标签），返回元素与反馈态信号。
func CopyIconButton(spec action.CopySpec) (ui.Element, *ui.Signal[bool]) {
	if spec.Label == nil {
		spec.Label = locales.CommonCopy
	}
	return action.CopyButton(spec)
}

// CopyPillButton 渲染固定宽度、零抖动的图标+文字复制按钮（自动填充默认本地化文案），返回元素与反馈态信号。
func CopyPillButton(spec action.CopyPillSpec) (ui.Element, *ui.Signal[bool]) {
	if spec.CopyText == nil {
		spec.CopyText = locales.CommonCopy
	}
	if spec.CopiedText == nil {
		spec.CopiedText = locales.CommonCopied
	}
	return action.CopyPillButton(spec)
}

// SearchInputBox 渲染带清除按钮的搜索输入框（自动填充默认响应式清除标签）。
func SearchInputBox(spec form.SearchBoxSpec) ui.Element {
	if spec.ClearLabel == nil {
		spec.ClearLabel = locales.CommonClearSearch
	}
	return form.SearchBox(spec)
}

// DateRangeCalendarLabels 返回当前界面语言的 DateRangePicker 日历弹层与触发按钮文案集合，
// 可直接作为 form.DateRangeSpec.CalendarLabels 响应式闭包传入，实现运行期切语言零重建。
func DateRangeCalendarLabels() form.DateRangeCalendarLabels {
	return DateRangeCalendarLabelsFor(locales.In(locales.ActiveLocale()))
}

// DateRangeCalendarLabelsFor 将指定语言消息集映射为 DateRangePicker 日历弹层与触发按钮文案集合。
func DateRangeCalendarLabelsFor(m locales.Messages) form.DateRangeCalendarLabels {
	return form.DateRangeCalendarLabels{
		OpenCalendar:    m.CalendarOpen("{label}"),
		Placeholder:     m.CalendarPlaceholder(),
		PrevMonth:       m.CalendarPrevMonth(),
		NextMonth:       m.CalendarNextMonth(),
		PrevYear:        m.CalendarPrevYear(),
		NextYear:        m.CalendarNextYear(),
		Today:           m.CalendarToday(),
		Clear:           m.CalendarClear(),
		YearSuffix:      m.CalendarYearSuffix(),
		YearMonthFormat: m.CalendarYearMonthFormat("{year}", "{month}"),
		Months: [12]string{
			m.CalendarMonthJan(),
			m.CalendarMonthFeb(),
			m.CalendarMonthMar(),
			m.CalendarMonthApr(),
			m.CalendarMonthMay(),
			m.CalendarMonthJun(),
			m.CalendarMonthJul(),
			m.CalendarMonthAug(),
			m.CalendarMonthSep(),
			m.CalendarMonthOct(),
			m.CalendarMonthNov(),
			m.CalendarMonthDec(),
		},
		Weekdays: [7]string{
			m.CalendarWeekdaySun(),
			m.CalendarWeekdayMon(),
			m.CalendarWeekdayTue(),
			m.CalendarWeekdayWed(),
			m.CalendarWeekdayThu(),
			m.CalendarWeekdayFri(),
			m.CalendarWeekdaySat(),
		},
	}
}

// WallNow 返回用于与持久化 Unix 时间戳做日历/相对时长比对的当前墙钟时间：
// 真机或显式设置了墙钟起点的测试直接返回 c.Now()；无头 ui.NewTester 默认 1970 虚拟单调时钟下回退 time.Now()。
func WallNow(c *ui.Context) time.Time {
	if c != nil {
		if now := c.Now(); now.Year() >= 2000 {
			return now
		}
	}
	return time.Now()
}

// StartIntervalTicker 在当前响应式作用域内按固定间隔触发回调，卸载时自动取消定时器。
func StartIntervalTicker(c *ui.Context, interval time.Duration, keepGoing func() bool, onTick func(time.Time)) {
	var cancel, arm func()
	arm = func() {
		cancel = c.After(interval, func() {
			cancel = nil
			onTick(c.Now())
			if keepGoing == nil || keepGoing() {
				arm()
			}
		})
	}
	arm()
	ui.OnCleanup(func() {
		if cancel != nil {
			cancel()
		}
	})
}

// AttachFollowListPhysics 为带自动跟底语义的虚拟列表统一挂载原生滚轮物理、Overlay 滚动条与拖拽脱离回调，
// 保证向上滚动与滑块按压第 0 帧立刻通知脱离跟底，并将拖拽态实时写入 userDragging 信号。
func AttachFollowListPhysics(
	key string, wrap, listEl ui.Element, st *ui.ScrollState,
	userDragging *ui.Signal[bool], topInset float32, bottomInset func() float32,
	onScrollEvent func(ui.ScrollEvent), onReleaseFollow func(),
) {
	layout.AttachNativeListPhysics(key, wrap, listEl, st, layout.NativeScrollOptions{
		TopInset: topInset, BottomInset: bottomInset,
		OnScrollEvent: func(ev ui.ScrollEvent) {
			if onScrollEvent != nil {
				onScrollEvent(ev)
			}
			if ev.DY < 0 && onReleaseFollow != nil {
				onReleaseFollow()
			}
		},
		OnUserDrag: onReleaseFollow,
		OnDragState: func(on bool) {
			if userDragging != nil {
				userDragging.Set(on)
			}
			if on && onReleaseFollow != nil {
				onReleaseFollow()
			}
		},
	})
}

const (
	diffImageMaxSide   = 1024
	diffImageMaxPixels = 64 * 1000 * 1000
)

// DecodeDiffImageBitmap 在校验像素上限防解压炸弹后，按最大边长 1024 缩放解码图片差异对比位图。
func DecodeDiffImageBitmap(raw []byte) (bmp *ui.Bitmap, w, h int) {
	if len(raw) == 0 {
		return nil, 0, 0
	}
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(raw)); err == nil {
		if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > diffImageMaxPixels {
			return nil, 0, 0
		}
	}
	b, err := ui.DecodeBitmapScaled(raw, diffImageMaxSide)
	if err != nil || b == nil {
		return nil, 0, 0
	}
	iw, ih := b.Size()
	return b, iw, ih
}

func releaseNotesMarkdownTheme(p theme.Palette) *markdown.Theme {
	winTh := ui.LightTheme()
	if p.DarkMix >= 0.5 {
		winTh = ui.DarkTheme()
	}
	th := markdown.DefaultTheme(winTh)
	th.FontSize = 12.5
	th.LineHeight = 1.55
	th.Text = p.InkMuted
	th.Strong = p.Ink
	th.StrongWeight = int(theme.WeightSemibold)
	th.Muted = p.InkFaint
	th.Link = p.Accent
	inlineSurf := markdownstyle.ResolveCompactInlineSurface(p)
	th.Code = inlineSurf.Foreground
	th.CodeBackground = inlineSurf.Background
	th.HideCodeBackground = inlineSurf.HideBackground
	th.CodePaddingX = inlineSurf.PaddingX
	th.CodeRadius = inlineSurf.Radius
	th.CodeRadiusExplicit = inlineSurf.RadiusExplicit
	th.CodeSize = 0.88
	th.InlineCodeMargin = inlineSurf.Margin
	th.InlineCodeInheritBold = inlineSurf.InheritBold
	th.BlockSpacing = 0.55
	th.ItemSpacing = 0.3
	th.ListIndent = 1.35
	th.QuoteBar = p.Line
	th.QuoteBarWidth = 2
	th.QuoteText = p.InkMuted
	th.Rule = p.LineSoft
	th.CodeBlockBackground = p.Card
	th.CodeBlockBorder = p.LineSoft
	th.Headings = [6]markdown.HeadingStyle{
		{Size: 1.12, Weight: int(theme.WeightSemibold), Color: p.Ink, Top: 0.7, Bottom: 0.3, LineHeight: 1.35},
		{Size: 1.06, Weight: int(theme.WeightSemibold), Color: p.Ink, Top: 0.65, Bottom: 0.25, LineHeight: 1.35},
		{Size: 1.0, Weight: int(theme.WeightSemibold), Color: p.Ink, Top: 0.55, Bottom: 0.2, LineHeight: 1.35},
		{Size: 1.0, Weight: int(theme.WeightMedium), Color: p.Ink, Top: 0.45, Bottom: 0.15, LineHeight: 1.35},
		{Size: 0.96, Weight: int(theme.WeightMedium), Color: p.InkMuted, Top: 0.4, Bottom: 0.15, LineHeight: 1.35},
		{Size: 0.94, Weight: int(theme.WeightMedium), Color: p.InkMuted, Top: 0.35, Bottom: 0.15, LineHeight: 1.35},
	}
	return th
}

// BuildReleaseNotesMarkdown 渲染适配浅/深主题的紧凑原生 Markdown 更新日志视图（由关于页与更新弹窗共用）。
func BuildReleaseNotesMarkdown(key, body string, onLink func(string)) {
	r := theme.Reader()
	opts := &markdown.Options{
		Theme:  func() *markdown.Theme { return releaseNotesMarkdownTheme(r.Get()) },
		OnLink: onLink,
	}
	ui.Box().Key(key).Style(s.Width(s.Fill)).Children(func() {
		markdown.View(body, opts)
	})
}
