// panel_detail.go 渲染子 Agent 面板内的可折叠来源卡、结论优先最终报告与按严重度排序发现列表及未完成草稿续跑条。
package subagents

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	domain "plume/internal/plugin/builtin/collab/subagents"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const panelChevronDur = 150 * time.Millisecond

func (p *Plugin) buildCollapsibleSourceCard(c *ui.Context, pal theme.Palette, msg msgBundle, tabID int, t domain.TaskRecord) {
	p.uiMu.Lock()
	open := p.sourceOpen[t.ID]
	p.uiMu.Unlock()

	keyBase := fmt.Sprintf("subagents-src-%d-%s", tabID, t.ID)
	card := ui.Column(c.Key(keyBase)).FillWidth().Radius(pal.RBtn).
		Background(pal.Card).Border(1, pal.LineSoft).Clip()
	card.Children(func() {
		hdr := ui.ButtonBase(c.Key(keyBase+"-toggle")).FillWidth().Height(theme.HeightMD).
			Padding(0, theme.Space8).AlignItems(ui.Center).Cursor(ui.CursorPointer).
			Label(msg.SourceCardTitle).Expanded(open)
		bg := ui.Transparent
		if hdr.Hovered() {
			bg = pal.CardHover
		}
		pal.Hover(hdr.Background(bg))
		hdr.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
				deg := float32(0)
				if open {
					deg = 90
				}
				chev := ui.Icon(c.Key(keyBase+"-chev"), icons.Chevron).Size(12, 12).TextColor(pal.InkMuted).Shrink(0)
				theme.AnimatePoseOrInstant(chev, ui.Pose{Rotate: deg}, ui.Animation{
					Duration: panelChevronDur,
					Ease:     theme.EasePlumeOut,
				}, pal.Reduced)
				ui.Text(c, msg.SourceCardTitle).FontSize(theme.FontLabel).FontWeight(theme.WeightMedium).
					TextColor(pal.InkMuted).Grow(1).MinWidth(0).SingleLine()
				ui.Text(c, "agent://"+t.ID).Font("monospace").FontSize(theme.FontMicro).
					TextColor(pal.InkFaint).SingleLine()
			})
		})
		hdr.OnClick(func() {
			p.uiMu.Lock()
			p.sourceOpen[t.ID] = !open
			p.uiMu.Unlock()
			c.Invalidate()
		})

		display.Collapse(c, keyBase+"-body", open, pal.Reduced, func() {
			ui.Column(c).FillWidth().Padding(theme.Space8, theme.Space10).Gap(theme.Space4).
				BorderWidth(1, 0, 0, 0).BorderColor(pal.LineSoft).Children(func() {
				ui.Text(c, t.Prompt).FontSize(theme.FontCaption).LineHeight(1.45).
					TextColor(pal.Ink).Selectable()
			})
		})
	})
}

func (p *Plugin) buildFinalReportCard(c *ui.Context, pal theme.Palette, msg msgBundle, tabID int, t domain.TaskRecord, metrics domain.TaskMetrics) {
	structured, hasStructured := domain.ExtractStructuredSummary(t.Yielded)
	hasResultText := strings.TrimSpace(t.ResultText) != ""
	if !hasStructured && !hasResultText && len(t.YieldWarnings) == 0 && t.Error == "" {
		return
	}

	repBase := fmt.Sprintf("subagents-report-%d-%s", tabID, t.ID)
	ui.Column(c.Key(repBase)).FillWidth().Padding(theme.Space8, theme.Space10).
		Gap(theme.Space6).Radius(pal.RBtn).Background(pal.Card).Border(1, pal.LineSoft).Children(func() {
		ui.Row(c.Key(repBase + "-hdr")).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
			ui.Text(c, msg.ReportTitle).FontSize(theme.FontLabel).FontWeight(theme.WeightSemibold).
				TextColor(pal.InkMuted).SingleLine().Grow(1).MinWidth(0)
			if metrics.Incomplete {
				display.Badge(c, pal, display.BadgeSpec{
					Key:      repBase + "-incomplete",
					Text:     msg.IncompleteReportBadge,
					Tone:     display.BadgeWarning,
					FontSize: theme.FontMicro,
				})
			}
			if metrics.ReportCopyText != "" {
				action.CopyButton(c, pal, action.CopySpec{
					Key:     repBase + "-copy",
					Label:   msg.CopyReportLabel,
					Tooltip: msg.CopyReportLabel,
					Text:    metrics.ReportCopyText,
					Size:    theme.HeightXS,
				})
			}
		})

		// 结论优先展示。
		conclusion := structured.Conclusion
		if conclusion == "" {
			conclusion = strings.TrimSpace(t.ResultText)
		}
		if conclusion == "" && t.Error != "" {
			conclusion = t.Error
		}
		if conclusion != "" {
			ui.Text(c, conclusion).FontSize(theme.FontSmall).LineHeight(1.45).
				TextColor(pal.Ink).Selectable()
		}

		// 按严重度排序展示结构化发现列表。
		if len(structured.Findings) > 0 {
			ui.Column(c.Key("subagents-findings-"+t.ID)).FillWidth().Gap(theme.Space4).
				Padding(theme.Space4, 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(pal.LineSoft).Children(func() {
				ui.Text(c, fmt.Sprintf("%s (%d)", msg.FindingsTitle, len(structured.Findings))).
					FontSize(theme.FontLabel).FontWeight(theme.WeightMedium).TextColor(pal.InkMuted)
				for idx, f := range structured.Findings {
					ui.Row(c.Key(fmt.Sprintf("finding-%s-%d", t.ID, idx))).FillWidth().
						Gap(theme.Space6).AlignItems(ui.Start).Children(func() {
						display.Badge(c, pal, display.BadgeSpec{
							Text:     strings.ToUpper(f.Severity),
							Tone:     severityTone(f.Severity),
							FontSize: theme.FontMicro,
						})
						ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
							title := f.Title
							if f.Location != "" {
								title += " · " + f.Location
							}
							ui.Text(c, title).FontSize(theme.FontCaption).FontWeight(theme.WeightMedium).TextColor(pal.Ink)
							if f.Detail != "" {
								ui.Text(c, f.Detail).FontSize(theme.FontLabel).LineHeight(1.4).TextColor(pal.InkMuted)
							}
						})
					})
				}
			})
		}

		if len(t.YieldWarnings) > 0 {
			ui.Text(c, msg.WarningsTitle+": "+strings.Join(t.YieldWarnings, "; ")).
				FontSize(theme.FontLabel).TextColor(pal.Warning)
		}
	})
}

func (p *Plugin) buildIncompleteActionBar(c *ui.Context, pal theme.Palette, msg msgBundle, parentID string, t domain.TaskRecord) {
	ui.Column(c.Key("subagents-incomplete-"+t.ID)).FillWidth().Padding(theme.Space8, theme.Space10).
		Gap(theme.Space6).Background(pal.Card).BorderWidth(1, 0, 0, 0).BorderColor(pal.LineSoft).Children(func() {
		ui.Text(c, msg.IncompleteHint).FontSize(theme.FontLabel).TextColor(pal.InkMuted)
		ui.Row(c).FillWidth().Gap(theme.Space8).AlignItems(ui.Center).Wrap().Children(func() {
			if t.Resumable {
				action.Button(c, pal, action.ButtonSpec{
					Key:   "subagents-continue-draft-" + t.ID,
					Label: msg.ContinueBtn,
					Icon:  icons.Play,
					Tone:  action.ToneSecondary,
					Size:  action.SizeSM,
					OnClick: func() {
						// 严格仅写入父会话主输入框草稿，绝不自动发送。
						p.DraftInParentComposer(c, parentID, msg.continueDraft(t), msg.DraftFilledToast)
					},
				})
			}
			action.Button(c, pal, action.ButtonSpec{
				Key:   "subagents-redispatch-draft-" + t.ID,
				Label: msg.RedispatchBtn,
				Icon:  icons.RotateCcw,
				Tone:  action.ToneOutline,
				Size:  action.SizeSM,
				OnClick: func() {
					// 严格仅写入父会话主输入框草稿，绝不自动发送。
					p.DraftInParentComposer(c, parentID, msg.redispatchDraft(t), msg.DraftFilledToast)
				},
			})
		})
	})
}
