// chat_dividers.go 渲染对话流中的上下文压缩分隔行（CompactionRow）与跨模型切换分隔行（ModelSwitchRow）。
package transcript

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit/pane"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildCompactionRowFor(c *ui.Context, cp *pane.ChatPane, run *session.CompactionRun, p theme.Palette) {
	if run == nil {
		return
	}
	m := locales.In(c.Locale())
	var text string
	col := p.InkFaint
	switch run.Status {
	case "running":
		text = m.CompactRunning()
		col = p.Accent
	case "failed":
		text = m.CompactFailed(run.Error)
		col = p.Danger
	case "cancelled":
		text = m.CompactCancelled()
	default:
		if run.Via == "fallback" || run.Via == "dropped" {
			text = m.CompactDoneLocal(run.BeforeMsgs, run.AfterMsgs)
		} else {
			text = m.CompactDoneSummary(run.BeforeMsgs, run.AfterMsgs)
		}
	}
	detail := strings.TrimSpace(run.Note)
	display.DividerRow(c, p, display.DividerRowSpec{
		Key:    paneScopedKey(cp, "cmp-div-"+run.ID),
		Icon:   icons.Minimize2,
		Text:   text,
		Detail: detail,
		Color:  col,
	})
}

func (a *view) buildModelSwitchRowFor(c *ui.Context, cp *pane.ChatPane, key, fromModel, toModel string, p theme.Palette) {
	m := locales.In(c.Locale())
	display.DividerRow(c, p, display.DividerRowSpec{
		Key:   paneScopedKey(cp, "msw-div-"+key),
		Icon:  icons.RefreshCw,
		Text:  m.ModelSwitchDivider(fromModel, toModel),
		Color: p.InkFaint,
	})
}
