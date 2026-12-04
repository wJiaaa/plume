// setup_bar.go 渲染工作树初始化同步屏障期间输入框上方的等待状态条（运行中脚本名、实时整秒耗时与「查看终端」回调按钮）。
package scripts

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/diagnostics"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/theme"
)

// BuildSetupStatusBar 在工作树初始化同步等待期间渲染紧凑状态条；bar 未激活时直接返回。
func BuildSetupStatusBar(c *ui.Context, p theme.Palette, bar *statediag.SetupStatusBar, lbl Labels, ic Icons, now time.Time) {
	if bar == nil || !bar.Active {
		return
	}
	lbl = lbl.Resolve()
	ic = ic.Resolve()
	if now.IsZero() && c != nil {
		now = c.Now()
	}
	if c != nil {
		c.After(time.Second)
	}
	elapsed := formatSetupElapsed(bar.ElapsedSeconds(now))

	ui.Row(c.Key("scripts-setup-status-bar")).FillWidth().Padding(theme.Space8, theme.Space12).
		Gap(theme.Space8).AlignItems(ui.Center).Radius(p.RBtn).Background(p.Card).Border(1, p.LineSoft).Children(func() {
		feedback.StatusDot(c, 7, p.Accent, false)
		ui.Text(c, lbl.SetupRunning(bar.ScriptName)).FontSize(theme.FontCaption).TextColor(p.InkMuted).
			SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		ui.Text(c, elapsed).FontSize(theme.FontCaption).FontFeatures("tnum").TextColor(p.InkFaint).SingleLine().Shrink(0)
		action.Button(c, p, action.ButtonSpec{
			Key:      "scripts-setup-open-terminal",
			Label:    lbl.ViewTerminal,
			Icon:     ic.Terminal,
			Tone:     action.ToneOutline,
			Size:     action.SizeXS,
			Disabled: bar.OnOpenTerminal == nil,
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
