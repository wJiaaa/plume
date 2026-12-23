// header_pill.go 渲染主窗口顶栏自然宽度、克制主题色更新提示胶囊（零按压缩放、纯点击展开浮层、悬停仅做色彩与 Tooltip 反馈）。
package updater

import (
	"math"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	headerUpdatePillHeight   float32 = 24
	headerPopoverReopenGuard         = 150 * time.Millisecond
	headerPillMaxWidth       float32 = 180
	// headerPillChromeW = 左右内边距 9*2 + 左右边框 1*2 + 图标 12 + 图文间距 5。
	headerPillChromeW float32 = 37
)

func measurePillTextWidth(label string, c *ui.Context) float32 {
	var fam, lang string
	if c != nil {
		fam = c.Theme().Font
		lang = c.Locale()
	}
	font := ui.Font{Family: fam, Size: theme.FontCaption, Weight: int(theme.WeightMedium), Features: "tnum", Lang: lang}
	var width float32
	for _, glyph := range ui.Shape(label, font) {
		width = max(width, glyph.X+glyph.Advance)
	}
	return width
}

func headerUpdatePillMetrics(a *state.App, c *ui.Context) (pillW, textW float32) {
	if a == nil {
		return 0, 0
	}
	return headerUpdatePillMetricsFor(a.HostRuntime.Upd.Status, a.HostRuntime.Upd.Version, c)
}

func headerUpdatePillMetricsFor(status state.UpdateStatus, version string, c *ui.Context) (pillW, textW float32) {
	var loc string
	if c != nil {
		loc = c.Locale()
	}
	m := locales.In(loc)
	var rawW float32
	switch status {
	case state.UpdateDownloading:
		rawW = max(
			measurePillTextWidth(m.UpdaterHeaderDownloading(100), c),
			measurePillTextWidth(m.UpdaterHeaderDownloading(88), c),
		)
	case state.UpdatePaused:
		rawW = max(
			measurePillTextWidth(m.UpdaterHeaderPaused(100), c),
			measurePillTextWidth(m.UpdaterHeaderPaused(88), c),
		)
	case state.UpdateReady:
		rawW = measurePillTextWidth(m.UpdaterHeaderReady(), c)
	case state.UpdateError:
		rawW = measurePillTextWidth(m.UpdaterHeaderError(), c)
	default:
		rawW = measurePillTextWidth(m.UpdaterHeaderAvailable(strings.TrimPrefix(strings.TrimSpace(version), "v")), c)
	}
	// 上取整并留 6px 整形余量，确保 tnum/子像素取整下版本号等文案永不出现省略号截断。
	textW = float32(math.Ceil(float64(rawW))) + 6
	pillW = min(headerPillMaxWidth, headerPillChromeW+textW)
	return pillW, max(float32(0), pillW-headerPillChromeW)
}

func (a *view) onHeaderUpdatePillClick() {
	u := &a.app.HostRuntime.Upd
	if u.Status == state.UpdateReady {
		a.requestRelaunchConfirm()
		return
	}
	if u.HeaderPopoverOpen {
		a.closeHeaderUpdatePopover()
		return
	}
	// 点击胶囊关闭已展开浮层时，OnPressOutside 先于 OnClick 触发；保留 150ms 冷却避免同帧关后再弹。
	if time.Since(u.HeaderPopoverClosedAt) < headerPopoverReopenGuard {
		return
	}
	a.app.MainWindow().CloseTransientPopovers()
	u.HeaderPopoverOpen = true
	a.app.Signals.Notify(kit.DomainOverlays)
}

func (a *view) buildHeaderUpdatePillInline(rightMargin float32) {
	ui.Show(func() bool {
		a.app.Signals.Watch(kit.DomainOverlays)
		return a.hasHeaderUpdatePill()
	}, func() {
		var spec HeaderUpdatePillLayoutSpec
		if rightMargin > 0 {
			spec.OnHandle = nil
			a.buildHeaderUpdatePillCore(spec, s.Margin(0, rightMargin, 0, 0))
			return
		}
		a.buildHeaderUpdatePillCore(spec)
	})
}

func headerPillTone(cur theme.Palette, st state.UpdateStatus) (fg, bg, hoverBg, border, fill s.Color) {
	// 双主题下语义色叠在半透明底槽、悬停态与进度填充上易偏暗或偏亮，向 cur.Ink 做 Oklab 混色并收敛深色填充以保证全态对比度 >= 4.5:1。
	switch st {
	case state.UpdateReady:
		fg = cur.Ok.MixOklab(cur.Ink, theme.Lerp(0.54, 0.36, cur.DarkMix))
		bg = cur.Ok.Alpha(theme.Lerp(0.09, 0.16, cur.DarkMix))
		hoverBg = cur.Ok.Alpha(theme.Lerp(0.15, 0.23, cur.DarkMix))
		border = cur.Ok.Alpha(theme.Lerp(0.32, 0.42, cur.DarkMix))
		fill = cur.Ok.Alpha(theme.Lerp(0.14, 0.18, cur.DarkMix))
	case state.UpdatePaused:
		fg = cur.Warning.MixOklab(cur.Ink, theme.Lerp(0.46, 0.35, cur.DarkMix))
		bg = cur.Warning.Alpha(theme.Lerp(0.09, 0.15, cur.DarkMix))
		hoverBg = cur.Warning.Alpha(theme.Lerp(0.15, 0.22, cur.DarkMix))
		border = cur.Warning.Alpha(theme.Lerp(0.30, 0.40, cur.DarkMix))
		fill = cur.Warning.Alpha(theme.Lerp(0.14, 0.17, cur.DarkMix))
	case state.UpdateError:
		fg = cur.Danger.MixOklab(cur.Ink, theme.Lerp(0.46, 0.48, cur.DarkMix))
		bg = cur.Danger.Alpha(theme.Lerp(0.09, 0.14, cur.DarkMix))
		hoverBg = cur.Danger.Alpha(theme.Lerp(0.15, 0.22, cur.DarkMix))
		border = cur.Danger.Alpha(theme.Lerp(0.32, 0.40, cur.DarkMix))
		fill = cur.Danger.Alpha(theme.Lerp(0.14, 0.16, cur.DarkMix))
	default:
		fg = cur.Accent.MixOklab(cur.Ink, theme.Lerp(0.46, 0.50, cur.DarkMix))
		bg = cur.Accent.Alpha(theme.Lerp(0.08, 0.15, cur.DarkMix))
		hoverBg = cur.Accent.Alpha(theme.Lerp(0.14, 0.22, cur.DarkMix))
		border = cur.Accent.Alpha(theme.Lerp(0.26, 0.38, cur.DarkMix))
		fill = cur.Accent.Alpha(theme.Lerp(0.12, 0.16, cur.DarkMix))
	}
	return
}

func (a *view) buildHeaderUpdatePillCore(spec HeaderUpdatePillLayoutSpec, hostAttrs ...s.Attr) {
	c := ui.Current()
	r := theme.Reader()
	localeFn := func() string {
		if c != nil {
			return c.Locale()
		}
		return ""
	}
	msgsFn := func() locales.Messages { return locales.In(localeFn()) }
	type pillDisplaySnap struct {
		status  state.UpdateStatus
		version string
		ratio   float32
		speed   float64
		popover bool
	}
	var lastVisible pillDisplaySnap
	var hasLastVisible bool
	// 消失过渡期间底层状态已回落为空闲，沿用最后一次可见快照以免文案、图标与色调闪回默认「更新 v」。
	displayMemo := ui.NewMemo(func() pillDisplaySnap {
		a.app.Signals.Watch(kit.DomainOverlays)
		u := a.app.HostRuntime.Upd
		if a.hasHeaderUpdatePill() {
			lastVisible = pillDisplaySnap{
				status:  u.Status,
				version: u.Version,
				ratio:   a.updateProgressRatio(),
				speed:   u.SpeedBytesPerSec,
				popover: u.HeaderPopoverOpen,
			}
			hasLastVisible = true
			return lastVisible
		}
		if hasLastVisible {
			snap := lastVisible
			snap.popover = u.HeaderPopoverOpen
			return snap
		}
		return pillDisplaySnap{
			status:  u.Status,
			version: u.Version,
			ratio:   a.updateProgressRatio(),
			speed:   u.SpeedBytesPerSec,
			popover: u.HeaderPopoverOpen,
		}
	})
	statusMemo := ui.NewMemo(func() state.UpdateStatus {
		return displayMemo.Get().status
	})
	reducedFn := func() bool { return r.Get().Reduced }
	progAnim := theme.AnimateToOrJump(func() float32 {
		d := displayMemo.Get()
		if d.status != state.UpdateDownloading && d.status != state.UpdatePaused {
			return 0
		}
		return d.ratio
	}, ui.Animation{Spring: ui.SpringOptions{Duration: 220 * time.Millisecond, Bounce: 0}}, reducedFn)

	labelFn := func() string {
		d := displayMemo.Get()
		m := msgsFn()
		switch d.status {
		case state.UpdateDownloading:
			return m.UpdaterHeaderDownloading(int(math.Round(float64(d.ratio * 100))))
		case state.UpdatePaused:
			return m.UpdaterHeaderPaused(int(math.Round(float64(d.ratio * 100))))
		case state.UpdateReady:
			return m.UpdaterHeaderReady()
		case state.UpdateError:
			return m.UpdaterHeaderError()
		default:
			return m.UpdaterHeaderAvailable(strings.TrimPrefix(strings.TrimSpace(d.version), "v"))
		}
	}
	tooltipFn := func() string {
		d := displayMemo.Get()
		if d.popover {
			return ""
		}
		m := msgsFn()
		ver := strings.TrimPrefix(strings.TrimSpace(d.version), "v")
		pct := int(math.Round(float64(d.ratio * 100)))
		switch d.status {
		case state.UpdateDownloading:
			if spd := state.FormatByteSpeed(d.speed); spd != "" {
				return m.UpdaterHeaderTooltipDownloadingSpeed(ver, pct, spd)
			}
			return m.UpdaterHeaderTooltipDownloading(ver, pct)
		case state.UpdatePaused:
			return m.UpdaterHeaderTooltipPaused(ver, pct)
		case state.UpdateReady:
			return m.UpdaterHeaderTooltipReady(ver)
		case state.UpdateError:
			return m.UpdaterHeaderTooltipError()
		default:
			if ver == "" {
				return m.UpdaterDialogTitle()
			}
			return m.UpdaterHeaderTooltip(ver)
		}
	}

	metricsMemo := ui.NewMemo(func() [2]float32 {
		d := displayMemo.Get()
		_ = localeFn()
		pw, tw := headerUpdatePillMetricsFor(d.status, d.version, c)
		return [2]float32{pw, tw}
	})
	readPillW := func() float32 {
		if spec.Width != nil {
			return max(float32(0), spec.Width())
		}
		return metricsMemo.Get()[0]
	}
	readAlpha := func() float32 {
		if spec.ContentAlpha != nil {
			return max(float32(0), min(float32(1), spec.ContentAlpha()))
		}
		return 1
	}

	styleAttrs := append([]s.Attr{
		s.Width(func() s.Length { return s.Px(readPillW()) }),
		s.MaxWidth(headerPillMaxWidth),
		s.Overflow(s.Clip),
		// 宽过渡压到小于默认内边距/边框时同步钳制，避免 MyGo 强制外宽大于目标槽宽而挤碰左侧按钮或切平圆角。
		s.Padding(func() s.Edges {
			w := readPillW()
			return s.Pad(0, min(float32(9), w/2))
		}),
		s.BorderWidth(func() float32 {
			return min(float32(1), readPillW()/2)
		}),
		s.Gap(5),
		ui.LiveOpacity(readAlpha),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			fg, bg, hoverBg, border, _ := headerPillTone(cur, statusMemo.Get())
			return s.Of(
				s.TextColor(fg),
				s.Background(bg),
				s.BorderColor(border),
				s.Hover(s.Background(hoverBg)),
				s.Pressed(s.Background(hoverBg)),
				theme.HoverAttr(cur.Animating),
			)
		}),
	}, hostAttrs...)

	btn := primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:              "header-update-pill",
		Label:            labelFn,
		Tooltip:          tooltipFn,
		TooltipPlacement: theme.TooltipBottom,
		Tone:             primitive.ToneBare,
		Radius:           primitive.RadiusPill,
		Height:           headerUpdatePillHeight,
		Justify:          s.Center,
		ShrinkZero:       true,
		Expanded: func() bool {
			a.app.Signals.Watch(kit.DomainOverlays)
			return a.app.HostRuntime.Upd.HeaderPopoverOpen
		},
		ExtraStyle: styleAttrs,
		OnClick:    a.onHeaderUpdatePillClick,
	})
	if spec.IgnoreInput != nil {
		btn.IgnoreInput(spec.IgnoreInput)
	}
	if spec.OnHandle != nil {
		spec.OnHandle(btn)
	} else {
		btn.Ref(&a.app.HostRuntime.Upd.HeaderBtnHandle)
	}
	btn.Draw(func(painter *ui.Painter, rect ui.Rect) {
		st := statusMemo.Peek()
		if st != state.UpdateDownloading && st != state.UpdatePaused {
			return
		}
		ratio := progAnim.Peek()
		if ratio <= 0.005 {
			return
		}
		_, _, _, _, fill := headerPillTone(r.Peek(), st)
		inner := ui.Rect{X: rect.X + 1, Y: rect.Y + 1, W: max(float32(0), rect.W-2), H: max(float32(0), rect.H-2)}
		if inner.W <= 0 || inner.H <= 0 {
			return
		}
		rad := inner.H / 2
		fillW := inner.W * min(ratio, 1)
		// 进度填充采用圆角胶囊配合内裁切，避免在高百分比进入右侧弧段时出现生硬的垂直切线。
		painter.Clip(inner, rad, func() {
			painter.Fill(ui.Rect{X: inner.X, Y: inner.Y, W: fillW, H: inner.H}, fill, min(rad, fillW/2))
		})
	})
	theme.RepaintOn(btn, r)
	firstProg := true
	ui.Watch(func() [2]float32 {
		return [2]float32{progAnim.Get(), float32(statusMemo.Get())}
	}, func(_, _ [2]float32) {
		if firstProg {
			firstProg = false
			return
		}
		btn.Repaint()
	})

	btn.Children(func() {
		ui.DynamicOn(statusMemo.Get, func(st state.UpdateStatus) {
			ic := icons.ArrowDownToLine
			switch st {
			case state.UpdateReady:
				ic = icons.RotateCw
			case state.UpdatePaused:
				ic = icons.PauseOutline
			case state.UpdateError:
				ic = icons.CircleAlert
			}
			ui.Icon(ic).Style(s.Width(12), s.Height(12), s.NoShrink(true))
		})
		ui.Text(labelFn).Style(
			s.Width(func() s.Length { return s.Px(metricsMemo.Get()[1]) }),
			s.TextAlign(s.Center),
			s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.SingleLine(true), s.FontFeatures("tnum"),
		)
	})
}
