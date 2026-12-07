// flow_rows.go 实现对齐 Electron FlowRow 的 24px 无框过程行（Writing 写参扫光、Started/HandOff 跳转、Noted 终态记录）。
package spawnsession

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type spawnFlowRowSpec struct {
	key            string
	verb           string
	summary        string
	trailing       string
	trailingDanger bool
	running        bool
	showChevron    bool
	label          string
	reduced        bool
	onClick        func()
}

// buildSpawnFlowRow 渲染无边框、无底色、按内容自适应宽度且固定 24px 高的过程行（对齐 Electron FlowRow + flow.css）。
func buildSpawnFlowRow(c *ui.Context, pal theme.Palette, spec spawnFlowRowSpec) {
	renderInner := func(fg ui.Color) {
		ui.Row(c).AlignItems(ui.Center).Gap(6).MaxWidthPercent(100).Children(func() {
			ui.Icon(c, icons.SquarePen).Size(13, 13).TextColor(fg).Shrink(0)
			if spec.verb != "" {
				ui.Text(c, spec.verb).FontSize(13).TextColor(fg).SingleLine().Shrink(0)
			}
			if spec.verb != "" && spec.summary != "" {
				ui.Box(c).Size(2, 2).Radius(1).Background(fg.Alpha(0.45)).Shrink(0)
			}
			if spec.summary != "" {
				if spec.running {
					ui.Box(c).Shrink(1).MinWidth(0).Clip().Children(func() {
						anim.PlumeGlideText(c, spec.summary, 13, pal.InkFaint, pal.Ink, spec.reduced)
					})
				} else {
					ui.Text(c, spec.summary).FontSize(13).TextColor(fg).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
				}
			}
			if spec.trailing != "" {
				trailCol := fg
				if spec.trailingDanger {
					trailCol = pal.Danger
				}
				ui.Text(c, spec.trailing).FontSize(13).TextColor(trailCol).Margin(0, 0, 0, 2).SingleLine().Shrink(0)
			}
			if spec.showChevron {
				ui.Icon(c, icons.Chevron).Size(12, 12).TextColor(fg.Alpha(0.80)).Shrink(0)
			}
		})
	}

	if spec.onClick == nil {
		ui.Row(c.Key(spec.key)).AlignSelf(ui.Start).MaxWidthPercent(100).Height(24).
			AlignItems(ui.Center).Role(ui.RoleStatus).Children(func() {
			renderInner(pal.InkFaint)
		})
		return
	}

	ariaLabel := strings.TrimSpace(spec.label)
	if ariaLabel == "" {
		ariaLabel = strings.TrimSpace(spec.summary)
	}
	if ariaLabel == "" {
		ariaLabel = strings.TrimSpace(spec.verb)
	}
	btn := ui.ButtonBase(c.Key(spec.key)).AlignSelf(ui.Start).MaxWidthPercent(100).Height(24).
		Padding(0).Radius(pal.RSM).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(ariaLabel)
	fg := anim.ChevronHoverColor(pal, btn, "spawn-flow-fg", btn.Hovered() || btn.Focused(), pal.InkFaint, pal.InkMuted)
	pal.Hover(btn).Children(func() {
		renderInner(fg)
	})
	btn.OnClick(spec.onClick)
}

func (p *Plugin) buildWritingSpawnRow(c *ui.Context, pal theme.Palette, txt uiStrings, cardKey, title string) {
	reduced := pal.Reduced || (p.app != nil && p.app.ReduceMotion(c))
	buildSpawnFlowRow(c, pal, spawnFlowRowSpec{
		key:     cardKey + "-writing",
		verb:    txt.cardWritingPrefix,
		summary: strings.TrimSpace(title),
		running: true,
		reduced: reduced,
	})
}

func (p *Plugin) buildStartedFlowRow(c *ui.Context, pal theme.Palette, txt uiStrings, cardKey, verb, title, targetID string) {
	targetID = strings.TrimSpace(targetID)
	st := p.inspectStartedRowStatus(targetID)
	reduced := pal.Reduced || (p.app != nil && p.app.ReduceMotion(c))

	trailing := ""
	label := title
	if st.failed {
		trailing = txt.statusFailed
		if label != "" {
			label = label + " · " + txt.statusFailed
		} else {
			label = txt.statusFailed
		}
	}
	var onClick func()
	if targetID != "" {
		sid := targetID
		onClick = func() { p.openSession(sid) }
	}
	buildSpawnFlowRow(c, pal, spawnFlowRowSpec{
		key:            cardKey + "-started",
		verb:           verb,
		summary:        strings.TrimSpace(title),
		trailing:       trailing,
		trailingDanger: st.failed,
		running:        st.running,
		showChevron:    targetID != "",
		label:          label,
		reduced:        reduced,
		onClick:        onClick,
	})
}

func (p *Plugin) buildNotedFlowRow(c *ui.Context, pal theme.Palette, cardKey, verb, title, trailing string) {
	buildSpawnFlowRow(c, pal, spawnFlowRowSpec{
		key:      cardKey + "-noted",
		verb:     verb,
		summary:  strings.TrimSpace(title),
		trailing: trailing,
	})
}
