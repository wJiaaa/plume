// preview_page.go 让回答中的网页融进对话：跟随应用配色、把网页自报的高度和悬停转给卡片，
// 并为发布前的检查提供看不见的窗口。
package panelctrl

import (
	"cmp"
	"context"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	deskweb "plume/internal/app/desktop/bridge/web"
	webpage "plume/internal/app/desktop/bridge/web/page"
	webprev "plume/internal/app/desktop/bridge/web/preview"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

// pageThemeStep 是换肤过渡期间两次改写网页配色的间隔；网页底色是实色，等过渡结束再换会先露出一块旧底色。
const pageThemeStep = 32 * time.Millisecond

func pageThemeOf(cur theme.Palette, pointerCursor bool) deskweb.PageTheme {
	page := overlay.InlinePageColor(cur)
	solid := func(c s.Color) string { return theme.ColorToHex(c.Over(page)) }
	white, chart := s.RGB(255, 255, 255), theme.ChartColors(cur)
	// 对象色块上常写白字，颜色要深到读得清；四个对象依次为蓝、橙、绿、紫，与原生图形的叫法一致。
	object := func(i int) string { return theme.ColorToHex(theme.EnsureContrast(chart[i], white, 3)) }
	return deskweb.PageTheme{
		Dark: cur.DarkMix > 0.5, PointerCursor: pointerCursor, Page: theme.ColorToHex(page), Text: solid(cur.Ink), Muted: solid(cur.InkMuted), Line: solid(cur.Line),
		Surface: solid(cur.Sidebar), Accent: solid(cur.Accent), OnFill: theme.ColorToHex(white), Good: solid(cur.Ok), Bad: solid(cur.Danger),
		Series: [4]string{object(0), object(3), object(1), object(2)},
	}
}

// PageTheme 返回网页当前该用的配色；还没有任何网页内容出现过时用默认浅色。
func (c *Controller) PageTheme() deskweb.PageTheme {
	if t := c.pageTheme.Load(); t != nil {
		return *t
	}
	return deskweb.DefaultPageTheme()
}

// WatchPageTheme 记下当前主题与控件光标偏好供网页使用；变化时让已打开的网页跟着换（须在 UI 主线程的构建期调用）。
func (c *Controller) WatchPageTheme() {
	ctx, pal, cursor := ui.Current(), theme.Reader(), theme.ControlCursor()
	var busy, stale bool
	var push func()
	push = func() {
		busy, stale = true, false
		ctx.After(pageThemeStep, func() {
			svc := c.Service()
			if svc == nil || c.deps.Spawn == nil {
				busy = false
				return
			}
			c.deps.Spawn(func() {
				svc.PreviewHost().ApplyTheme()
				ctx.Post(func() {
					busy = false
					if stale {
						push()
					}
				})
			})
		})
	}
	ui.Watch(func() deskweb.PageTheme {
		return pageThemeOf(pal.Get(), cursor() == s.CursorPointer)
	}, func(cur, _ deskweb.PageTheme) {
		prev := c.pageTheme.Swap(&cur)
		if prev == nil || *prev == cur {
			return
		}
		if busy {
			stale = true
			return
		}
		push()
	})
}

// PreviewSetFitHeight 把对话一屏能放的高度交给网页，由它把图收到一屏以内。
func (c *Controller) PreviewSetFitHeight(snapshotID string, height int) {
	svc := c.Service()
	if svc == nil {
		return
	}
	apply := svc.PreviewHost().SetFitHeight(snapshotID, height)
	if apply == nil || c.deps.Spawn == nil {
		return
	}
	ctx := context.Background()
	if c.deps.LifeCtx != nil {
		ctx = cmp.Or(c.deps.LifeCtx(), ctx)
	}
	c.deps.Spawn(func() { apply(ctx) })
}

// NotifyPreviewPage 接收正文中的网页报回的高度与悬停，转给正在显示它的卡片。
func (c *Controller) NotifyPreviewPage(snapshotID string, ev webprev.PreviewPageEvent) {
	id := strings.TrimSpace(snapshotID)
	if ev.HasHover {
		if ev.Inside {
			c.hoveredPage.Store(&id)
		} else {
			c.forgetPageHover(id)
		}
	}
	c.NotifyPreview()
}

func (c *Controller) forgetPageHover(snapshotID string) {
	if cur := c.hoveredPage.Load(); cur != nil && *cur == snapshotID {
		c.hoveredPage.CompareAndSwap(cur, nil)
	}
}

// PreviewHovered 报告指针是否在指定网页上。
func (c *Controller) PreviewHovered(snapshotID string) bool {
	cur := c.hoveredPage.Load()
	return cur != nil && *cur == strings.TrimSpace(snapshotID)
}

// NewCheckWindow 在始终不显示的窗口里创建网页：有真实宽高才量得准、截得到图，又不会打扰用户。
func (c *Controller) NewCheckWindow(opts mygo.WebViewOptions, width, height int) (check deskweb.CheckWindow, err error) {
	if c.deps.MainWindow == nil || c.deps.MainWindow() == nil || c.deps.CallUI == nil {
		return check, webpage.ErrDriverUnavailable
	}
	ran := c.deps.CallUI(context.Background(), func() {
		page := ui.NewSignal[*mygo.WebView](nil)
		win := mygo.NewWindow(mygo.WindowOptions{
			Title: "Plume", Width: width, Height: height, UseContentSize: true, Hidden: true, Frameless: true, SkipTaskbar: true,
			Content: ui.View(func() {
				ui.DynamicOn(page.Get, func(cur *mygo.WebView) {
					if cur != nil {
						ui.WebView(cur).Style(s.Width(s.Fill), s.Height(s.Fill))
					}
				})
			}),
		})
		if win == nil {
			err = webpage.ErrDriverUnavailable
			return
		}
		wv, wErr := win.NewWebView(opts)
		if wErr != nil {
			err = wErr
			win.Close()
			return
		}
		check = deskweb.CheckWindow{
			WebView: wv, Close: win.Close,
			// 系统不给隐藏的窗口出新画面，改完尺寸要主动画一帧，里面的网页才会按新宽度排版。
			Resize: func(next int) {
				win.SetContentSize(next, height)
				_, _ = win.CapturePage()
			},
		}
		page.Set(wv)
	})
	if !ran && err == nil {
		err = webpage.ErrDriverUnavailable
	}
	return check, err
}
