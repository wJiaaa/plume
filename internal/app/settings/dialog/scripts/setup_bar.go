// setup_bar.go 渲染工作树初始化同步屏障期间输入框上方的等待状态条（运行中脚本名、实时整秒耗时与「查看终端」回调按钮）。
package scripts

import (
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/diagnostics"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// BuildSetupStatusBar 在工作树初始化同步等待期间渲染紧凑状态条；bar 未激活时直接返回。
func BuildSetupStatusBar(bar *statediag.SetupStatusBar, ic Icons, now time.Time) {
	c := ui.Current()
	if bar == nil || !bar.Active {
		return
	}
	ic = ic.Resolve()

	mountClock := c.Now()
	baseNow := now
	if baseNow.IsZero() {
		baseNow = mountClock
	}
	elapsedSig := ui.NewSignal(bar.ElapsedSeconds(baseNow))

	var cancelTimer func()
	var scheduleTick func()
	scheduleTick = func() {
		cancelTimer = c.After(time.Second, func() {
			if !bar.Active {
				return
			}
			cur := baseNow.Add(c.Now().Sub(mountClock))
			elapsedSig.Set(bar.ElapsedSeconds(cur))
			scheduleTick()
		})
	}
	scheduleTick()
	ui.OnCleanup(func() {
		if cancelTimer != nil {
			cancelTimer()
			cancelTimer = nil
		}
	})

	r := theme.Reader()
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	accent := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })
	ui.Row().Key("scripts-setup-status-bar").Style(
		s.Width(s.Fill), s.Padding(theme.Space8, theme.Space12), s.Gap(theme.Space8),
		s.Align(s.Center), s.BorderWidth(1),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RBtn), s.Background(cur.SettingsCard), s.BorderColor(cur.SettingsCardBorder))
		}),
	).Children(func() {
		ui.Icon(icons.RefreshCw).Style(s.Width(13), s.Height(13), s.TextColor(accent), s.NoShrink(true))
		ui.Text(func() string { return locales.ScriptsSetupRunning(bar.ScriptName) }).Style(
			s.FontSize(theme.FontCaption), s.TextColor(inkMuted),
			s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
		)
		ui.Text(func() string {
			return formatSetupElapsed(elapsedSig.Get())
		}).Style(
			s.FontSize(theme.FontCaption), s.FontFeatures("tnum"),
			s.TextColor(inkFaint), s.SingleLine(true), s.NoShrink(true),
		)
		action.Button(action.ButtonSpec{
			Key:      "scripts-setup-open-terminal",
			Label:    locales.ScriptsViewTerminal,
			Icon:     ic.Terminal,
			Tone:     action.ToneOutline,
			Size:     action.SizeXS,
			Disabled: func() bool { return bar.OnOpenTerminal == nil },
			OnClick: func() {
				bar.TriggerOpenTerminal()
			},
		})
	})
}

func formatSetupElapsed(sec int) string {
	if sec < 60 {
		return fmt.Sprintf("%ds", sec)
	}
	return fmt.Sprintf("%dm%02ds", sec/60, sec%60)
}
