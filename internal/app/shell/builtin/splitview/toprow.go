// toprow.go 实现 StageTopRowContributor：在 macOS 窗口顶行绘制双屏标题栏与 20px 居中竖线。
package splitview

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	splitdomain "plume/internal/plugin/builtin/splitview"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// BuildStageTopRow 在 macOS 窗口顶行绘制左右双屏标题栏与居中 20px 竖向分隔线；
// 窄屏退化单屏时返回 false，由宿主回落到标准单屏顶行（避免出现双层标题栏）。
func (p *Plugin) BuildStageTopRow(
	width, stageH, leftPad, rightPad float32,
	renderTitle func(req stateplugins.StagePaneTopRowReq),
) bool {
	if !p.enabled.Load() || !p.ctrl.Active() || p.app == nil {
		return false
	}
	winW := p.windowWidth()
	if winW <= 0 {
		winW = width
	}
	initLay := p.ctrl.ComputeLayout(p.app.CurrentID, winW, width)
	if !initLay.SplitRendered || len(initLay.Panes) < 2 {
		return false
	}
	r := theme.Reader()
	readMsgs := p.messagesReader()
	lineFloatCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineFloat })
	rev := p.ensureRev()
	layMemo := ui.NewMemoFunc(func() splitdomain.Layout {
		rev.Get()
		ww := p.reactiveWindowWidth(width)
		w := width
		if ww > 0 && ww < w {
			w = ww
		}
		return p.ctrl.ComputeLayout(p.app.CurrentID, ww, w)
	}, layoutEqual)
	ui.Show(func() bool {
		return p.enabled.Load() && p.ctrl.Active() && layMemo.Get().SplitRendered
	}, func() {
		ui.Row().Key("split-top-row").Style(
			s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Align(s.Stretch),
		).Children(func() {
			p.buildTopRowPane(r, readMsgs, splitdomain.SideLeft, layMemo, stageH, leftPad, 10, renderTitle)
			ui.Box().Key("split-top-divider").Style(
				s.Width(splitdomain.DividerWidth), s.NoShrink(true), s.Height(s.Fill),
				s.Align(s.Center), s.Justify(s.Center),
			).Children(func() {
				ui.Box().Style(s.Width(splitdomain.DividerWidth), s.Height(splitTopDividerHeight), s.Background(lineFloatCol))
			})
			p.buildTopRowPane(r, readMsgs, splitdomain.SideRight, layMemo, stageH, 10, rightPad, renderTitle)
		})
	})
	return true
}

func (p *Plugin) buildTopRowPane(
	r ui.Reader[theme.Palette],
	readMsgs func() locales.Messages,
	side splitdomain.Side,
	layMemo *ui.Memo[splitdomain.Layout],
	stageH, padLeft, padRight float32,
	renderTitle func(req stateplugins.StagePaneTopRowReq),
) {
	slotMemo := ui.NewMemo(func() splitdomain.PaneSlot {
		sl, _ := slotForSide(layMemo.Get(), side)
		return sl
	})
	initSlot := ui.Untrack(slotMemo.Get)
	slotID := initSlot.PaneID
	if slotID == "" {
		if side == splitdomain.SideRight {
			slotID = splitdomain.PaneRightID
		} else {
			slotID = splitdomain.PaneLeftID
		}
	}
	attrs := []s.Attr{
		s.Height(s.Fill), s.Align(s.Stretch),
		s.Opacity(func() float32 {
			if !slotMemo.Get().Focused {
				return splitHeaderDimOpacity
			}
			return 1
		}),
	}
	if side == splitdomain.SideLeft {
		attrs = append(attrs, s.Width(func() s.Length { return s.Px(slotMemo.Get().Width) }), s.NoShrink(true))
	} else {
		attrs = append(attrs, s.Grow(1), s.MinWidth(0))
	}
	if renderTitle == nil {
		attrs = append(attrs, s.Align(s.Center), s.Gap(theme.Space6), s.Padding(0, padRight, 0, padLeft))
	}
	row := ui.Row().Key("split-top-" + slotID).Style(attrs...)
	if renderTitle == nil {
		row.DragWindow()
	}
	focusPane := func() {
		p.FocusPane(slotID)
	}
	row.ObserveInput(func(ev ui.InputEvent) {
		if !ui.Untrack(slotMemo.Get).Focused && (ev.Kind == ui.InputPointerDown || ev.Kind == ui.InputKeyDown) {
			focusPane()
		}
	})
	row.Children(func() {
		ui.DynamicOn(func() string {
			return slotMemo.Get().SessionID
		}, func(string) {
			sl := ui.Untrack(slotMemo.Get)
			sid := sl.SessionID
			req := stateplugins.StagePaneTopRowReq{
				PaneID:       sideToPaneID(side),
				SessionID:    sid,
				Focused:      sl.Focused,
				Split:        true,
				Side:         side.String(),
				Width:        sl.Width,
				Height:       stageH,
				PadLeft:      padLeft,
				PadRight:     padRight,
				CloseTipFunc: locales.SplitClosePane,
				OnClose: func() {
					p.CloseScreen(sid)
				},
				OnFocus: focusPane,
			}
			if renderTitle != nil {
				renderTitle(req)
				return
			}
			p.buildFallbackTopTitle(r, readMsgs, sl, req)
		})
	})
}

func (p *Plugin) buildFallbackTopTitle(
	r ui.Reader[theme.Palette],
	readMsgs func() locales.Messages,
	slot splitdomain.PaneSlot,
	req stateplugins.StagePaneTopRowReq,
) {
	if slot.SessionID != "" {
		ui.Icon(icons.Folder).Style(
			s.Width(15), s.Height(15),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Icon })),
			s.NoShrink(true),
		)
	}
	ui.Text(func() string {
		return p.resolveSessionTitle(slot.SessionID, readMsgs())
	}).Style(
		s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium),
		s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
		s.MaxLines(1), s.Shrink(1), s.MinWidth(0),
	)
	ui.Spacer().Style(s.MinWidth(4))
	closeTipFn := func() string { return readMsgs().SplitClosePane() }
	kit.IconButton(kit.IconButtonSpec{
		Key:         "split-close-" + slot.PaneID,
		Icon:        icons.Close,
		LabelFunc:   closeTipFn,
		TooltipFunc: closeTipFn,
		Size:        28,
		IconSize:    13,
		ShrinkZero:  true,
		OnClick: func() {
			if req.OnClose != nil {
				req.OnClose()
			}
		},
	})
}
