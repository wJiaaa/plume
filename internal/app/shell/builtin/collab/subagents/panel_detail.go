// panel_detail.go 渲染子 Agent 面板的 RosterMenu 名单浮层、流内 TaskBrief 卡片、通用递归结构化 Report 与 WayBack 续跑按钮。
package subagents

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/shell/builtin/childchat"
	domain "plume/internal/plugin/builtin/collab/subagents"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	panelChevronDur  = 150 * time.Millisecond
	briefFoldRunes   = 420
	briefFoldLines   = 8
	briefCollapsedH  = float32(148)
	reportCopiedHold = 1600 * time.Millisecond
)

func (p *Plugin) buildRosterPopover(
	c *ui.Context, pal theme.Palette, msg msgBundle, key string,
	anchor ui.Handle, placement overlay.PopoverPlacement, width float32,
	parentID string, tasks []domain.TaskRecord, selectedID string,
	avatars map[string]display.Avatar, onClose func(),
) {
	overlay.Popover(c, pal, overlay.PopoverSpec{
		Key: key, AnchorHandle: anchor, Placement: placement, Align: overlay.AlignStart,
		Width: width, MaxHeight: overlay.PopoverMaxHeight, Surface: overlay.SurfaceMenu,
		Role: ui.RoleMenu, Label: msg.PanelTitle, OnClose: onClose,
		Body: func(_ ui.Element) {
			rowRadius := overlay.PopoverRowRadius(pal)
			now := c.Now()
			for _, item := range tasks {
				t := item
				waiting := p.hasPendingApproval(t.SessionID)
				metrics := p.taskMetrics(t, now)
				isSel := selectedID != "" && t.ID == selectedID
				desc := strings.TrimSpace(t.Description)
				if desc == "" {
					desc = msg.DefaultTaskTitle
				}
				row := ui.ButtonBase(c.Key(key+"-row-"+t.ID)).FillWidth().
					Padding(theme.Space6, theme.Space8).Radius(rowRadius).
					AlignItems(ui.Center).Cursor(ui.CursorPointer).
					Label(fmt.Sprintf("@%s %s", t.Agent, desc))
				bg := ui.Transparent
				if isSel || row.Hovered() {
					bg = pal.CardHover
				}
				pal.Hover(row.Background(bg))
				row.Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
						display.AgentAvatar(c, avatarFor(avatars, t.Agent), 20, taskAvatarMood(t.State, waiting))
						ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
							ui.Text(c, desc).FontSize(theme.FontCaption).FontWeight(theme.WeightMedium).
								TextColor(pal.Ink).SingleLine()
							meta := "@" + t.Agent + " · " + msg.taskCardStatus(t.State, waiting, true, metrics)
							metaCol := pal.InkFaint
							if t.State == domain.TaskFailed {
								metaCol = pal.Danger
							} else if waiting {
								metaCol = pal.Accent
							}
							ui.Text(c, meta).Font("monospace").FontSize(theme.FontLabel).FontFeatures("tnum").
								TextColor(metaCol).SingleLine()
						})
						if isSel {
							ui.Icon(c, icons.Check).Size(13, 13).TextColor(pal.Accent).Shrink(0)
						}
					})
				})
				row.OnClick(func() {
					if onClose != nil {
						onClose()
					}
					p.OpenPanelForTask(c, parentID, t.ID)
				})
			}
		},
	})
}

// buildTaskBrief 渲染左对齐全宽「主 Agent 交代的任务」简报卡（Markdown 正文，长文折叠至 ~148px + 底渐隐 + 展开/收起）。
func (p *Plugin) buildTaskBrief(c *ui.Context, pal theme.Palette, msg msgBundle, idKey, body string) {
	keyBase := "subagents-brief-" + idKey
	long := utf8.RuneCountInString(body) > briefFoldRunes || strings.Count(body, "\n") >= briefFoldLines
	expanded := !long || p.ui.briefExpanded[idKey]

	card := ui.Column(c.Key(keyBase)).FillWidth().Radius(pal.RCard).
		Background(pal.Card).Border(1, pal.LineSoft).
		Padding(theme.Space6, 14, theme.Space10, 14).Gap(theme.Space6)
	card.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
			ui.Icon(c, icons.CornerRightDown).Size(13, 13).TextColor(pal.InkFaint).Shrink(0)
			ui.Text(c, msg.TaskBriefHeader).FontSize(theme.FontLabel).TextColor(pal.InkFaint).SingleLine()
		})
		bodyWrap := ui.Box(c.Key(keyBase + "-body")).FillWidth()
		if !expanded {
			bodyWrap.MaxHeight(briefCollapsedH).ClipY()
		}
		bodyWrap.Children(func() {
			childchat.BuildMarkdown(p.app, c, keyBase+"-md", body)
			if !expanded {
				ui.Box(c.Key(keyBase + "-fade")).Absolute().Bottom(0).Left(0).Right(0).Height(38).
					IgnoreInput(true).ZIndex(5).Draw(func(painter *ui.Painter, r ui.Rect) {
					painter.FillGradient(r, layout.EdgeFadeGradient(pal.Card, 0), 0)
				})
			}
		})
		if long {
			label := msg.ExpandAll
			if expanded {
				label = msg.CollapseText
			}
			toggle := ui.ButtonBase(c.Key(keyBase+"-toggle")).AlignSelf(ui.Start).
				Padding(theme.Space2, theme.Space4).Radius(pal.RSM).Cursor(ui.CursorPointer).Label(label)
			fg := pal.InkFaint
			if toggle.Hovered() {
				fg = pal.Ink
			}
			pal.Hover(toggle)
			toggle.Children(func() {
				ui.Text(c, label).FontSize(theme.FontLabel).TextColor(fg).SingleLine()
			})
			toggle.OnClick(func() {
				p.ui.briefExpanded[idKey] = !expanded
				c.Invalidate()
			})
		}
	})
}

// buildTurnReportAndWayBack 在子会话消息流末尾渲染回报卡片（或纯错误文本）与单枚上下文 WayBack 按钮。
func (p *Plugin) buildTurnReportAndWayBack(
	c *ui.Context, pal theme.Palette, msg msgBundle, tabID int, parentID string, t domain.TaskRecord, metrics domain.TaskMetrics,
) {
	sr, hasStructured := domain.ParseStructuredReport(t.Yielded)
	answer := strings.TrimSpace(t.ResultText)
	errText := strings.TrimSpace(t.Error)
	pureError := !hasStructured && answer == "" && len(t.YieldWarnings) == 0 && errText != ""
	hasReport := hasStructured || answer != "" || len(t.YieldWarnings) > 0
	// 严格对齐 Electron wayBack：正常完成（TaskDone 且非 incomplete）绝不显示 WayBack 按钮。
	needWayBack := !t.IsProviderNative() && !t.State.IsActive() && (metrics.Incomplete || t.State == domain.TaskFailed || t.State == domain.TaskStopped)
	showWayBack := needWayBack && (t.Resumable || t.State == domain.TaskFailed || t.State == domain.TaskStopped)
	if !hasReport && !pureError && !showWayBack {
		return
	}

	wrapKey := fmt.Sprintf("subagents-turnfooter-%d-%s", tabID, t.ID)
	ui.Column(c.Key(wrapKey)).FillWidth().Padding(theme.Space12, 0, theme.Space4, 0).Gap(theme.Space8).Children(func() {
		if pureError {
			ui.Row(c.Key(wrapKey + "-err")).FillWidth().AlignItems(ui.Start).Gap(theme.Space6).Children(func() {
				ui.Icon(c, icons.TriangleAlert).Size(14, 14).TextColor(pal.Danger).Shrink(0)
				ui.Text(c, errText).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(pal.Danger).Selectable().Grow(1).MinWidth(0)
			})
		} else if hasReport {
			p.buildReportCard(c, pal, msg, wrapKey+"-rep", t, metrics, sr, hasStructured, answer, errText)
		}
		if showWayBack {
			p.buildWayBackRow(c, pal, msg, wrapKey+"-wb", parentID, t)
		}
	})
}

func (p *Plugin) buildReportCard(
	c *ui.Context, pal theme.Palette, msg msgBundle, repKey string,
	t domain.TaskRecord, metrics domain.TaskMetrics, sr domain.StructuredReport, hasStructured bool, answer, errText string,
) {
	// 严格对齐 Electron ui.tsx:480 优先级：partial（红框+警示） > !reported（常框+未送达） > reported（汇报给主 Agent）。
	partial := metrics.Incomplete || t.State == domain.TaskFailed
	borderCol := pal.LineSoft
	hdrIcon, hdrCol := icons.CornerLeftUp, pal.InkFaint
	hdrText := msg.ReportToParent
	if partial {
		borderCol = pal.Danger.Alpha(0.45)
		hdrIcon, hdrCol = icons.TriangleAlert, pal.Danger
		hdrText = msg.ReportIncomplete
	} else if !t.IsReported() {
		hdrText = msg.ReportUnsent
	}

	card := ui.Column(c.Key(repKey)).FillWidth().Radius(pal.RCard).Background(pal.Card).Border(1, borderCol).Padding(theme.Space8, 14, 14, 14).Gap(theme.Space8)
	now := c.Now()
	copied := now.Before(p.ui.copiedUntil[t.ID])
	if copied {
		c.After(p.ui.copiedUntil[t.ID].Sub(now))
	}

	card.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
			ui.Icon(c, hdrIcon).Size(13, 13).TextColor(hdrCol).Shrink(0)
			ui.Text(c, hdrText).FontSize(theme.FontLabel).TextColor(hdrCol).SingleLine().Grow(1).MinWidth(0)
			if metrics.ReportCopyText != "" {
				copyTip, ic, col := msg.CopyReportLabel, icons.Copy, pal.InkFaint
				if copied {
					copyTip, ic, col = msg.CopiedLabel, icons.Check, pal.Ok
				}
				copyBtn := ui.ButtonBase(c.Key(repKey+"-copy")).Size(22, 22).Radius(pal.RSM).Center().Cursor(ui.CursorPointer).Label(copyTip).Tooltip(copyTip)
				if !(card.Hovered() || copyBtn.Hovered() || copyBtn.Focused() || copied) {
					copyBtn.Opacity(0)
				}
				bg := ui.Transparent
				if copyBtn.Hovered() {
					bg = pal.CardHover
				}
				pal.Hover(copyBtn.Background(bg))
				copyBtn.Children(func() { ui.Icon(c, ic).Size(12, 12).TextColor(col).Shrink(0) })
				copyBtn.OnClick(func() {
					c.WriteClipboard(metrics.ReportCopyText)
					p.ui.copiedUntil[t.ID] = c.Now().Add(reportCopiedHold)
					c.Invalidate()
				})
			}
		})

		if partial && hasStructured {
			if note := incompleteReportNote(errText, answer); note != "" {
				ui.Text(c, note).FontSize(theme.FontLabel).LineHeight(1.4).TextColor(pal.Danger).Selectable()
			}
		}
		if hasStructured {
			p.buildStructuredReportBody(c, pal, msg, repKey, sr, 0)
		} else if answer != "" {
			childchat.BuildMarkdown(p.app, c, repKey+"-ans", answer)
		}

		if len(t.YieldWarnings) > 0 {
			ui.Column(c.Key(repKey+"-warns")).FillWidth().Padding(theme.Space8, theme.Space10).Gap(theme.Space4).
				Radius(pal.RBtn).Background(pal.Elevated).Border(1, pal.LineSoft).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
					ui.Icon(c, icons.TriangleAlert).Size(12, 12).TextColor(pal.InkMuted).Shrink(0)
					ui.Text(c, msg.warningsSummary(len(t.YieldWarnings))).FontSize(theme.FontLabel).FontWeight(theme.WeightMedium).TextColor(pal.InkMuted)
				})
				for _, w := range t.YieldWarnings {
					ui.Text(c, "• "+w).FontSize(theme.FontLabel).LineHeight(1.4).TextColor(pal.InkFaint)
				}
			})
		}
	})
}

func (p *Plugin) buildStructuredReportBody(c *ui.Context, pal theme.Palette, msg msgBundle, keyBase string, sr domain.StructuredReport, depth int) {
	if len(sr.Flags) > 0 {
		ui.Row(c).FillWidth().Wrap().Gap(theme.Space6).AlignItems(ui.Center).Children(func() {
			for i, fl := range sr.Flags {
				if fl.IsPassed {
					ic, txt, bg, fg := icons.Check, msg.PassedTrue, pal.Ok.Alpha(0.14), pal.Ok
					if !fl.Value {
						ic, txt, bg, fg = icons.Close, msg.PassedFalse, pal.Danger.Alpha(0.14), pal.Danger
					}
					ui.Row(c.Key(fmt.Sprintf("%s-fl-%d", keyBase, i))).Shrink(0).Padding(theme.Space2, theme.Space8).Gap(theme.Space4).
						Radius(pal.RSM).Background(bg).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, ic).Size(12, 12).TextColor(fg).Shrink(0)
						ui.Text(c, txt).FontSize(theme.FontLabel).FontWeight(theme.WeightMedium).TextColor(fg).SingleLine()
					})
				} else {
					val := msg.BoolNo
					if fl.Value {
						val = msg.BoolYes
					}
					ui.Text(c, fmt.Sprintf("%s · %s", msg.structuredKeyLabel(fl.Key), val)).FontSize(theme.FontLabel).TextColor(pal.InkMuted).SingleLine()
				}
			}
		})
	}
	if sr.Summary != "" {
		childchat.BuildMarkdown(p.app, c, keyBase+"-sum", sr.Summary)
	}
	for i, kv := range sr.Scalars {
		ui.Row(c.Key(fmt.Sprintf("%s-kv-%d", keyBase, i))).FillWidth().Gap(theme.Space8).AlignItems(ui.Start).Children(func() {
			ui.Text(c, msg.structuredKeyLabel(kv.Key)).FontSize(theme.FontLabel).TextColor(pal.InkFaint).Shrink(0)
			valTxt := ui.Text(c, kv.Value).FontSize(theme.FontCaption).TextColor(pal.Ink).Selectable().Grow(1).MinWidth(0)
			if looksLikePathOrCmd(kv.Value) || strings.EqualFold(kv.Key, "command") {
				valTxt.Font("monospace")
			}
		})
	}
	section := func(k, heading string, body func()) {
		ui.Column(c.Key(k)).FillWidth().Gap(theme.Space4).Padding(theme.Space6, 0, 0, 0).
			BorderWidth(1, 0, 0, 0).BorderColor(pal.LineSoft).Children(func() {
			ui.Text(c, heading).FontSize(theme.FontLabel).TextColor(pal.InkFaint)
			body()
		})
	}
	for li, list := range sr.Lists {
		if list.Empty {
			ui.Row(c.Key(fmt.Sprintf("%s-empty-%d", keyBase, li))).FillWidth().Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, msg.structuredKeyLabel(list.Key)).FontSize(theme.FontLabel).TextColor(pal.InkFaint).Shrink(0)
				ui.Text(c, msg.EmptyValue).FontSize(theme.FontLabel).TextColor(pal.InkFaint)
			})
			continue
		}
		cnt := len(list.Records) + len(list.PlainItems)
		section(fmt.Sprintf("%s-list-%d", keyBase, li), fmt.Sprintf("%s · %d", msg.structuredKeyLabel(list.Key), cnt), func() {
			for ri, rec := range list.Records {
				p.buildStructuredRecordRow(c, pal, msg, fmt.Sprintf("%s-l%d-r%d", keyBase, li, ri), ri, list.Ordered, rec, depth)
			}
			for _, item := range list.PlainItems {
				t := ui.Text(c, "• "+item).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(pal.Ink).Selectable()
				if looksLikePathOrCmd(item) {
					t.Font("monospace")
				}
			}
		})
	}
	for ti, sec := range sr.LongTexts {
		section(fmt.Sprintf("%s-txt-%d", keyBase, ti), msg.structuredKeyLabel(sec.Key), func() {
			childchat.BuildMarkdown(p.app, c, fmt.Sprintf("%s-txtmd-%d", keyBase, ti), sec.Value)
		})
	}
	for ni, n := range sr.Nested {
		section(fmt.Sprintf("%s-nest-%d", keyBase, ni), msg.structuredKeyLabel(n.Key), func() {
			ui.Column(c).FillWidth().Gap(theme.Space6).Padding(theme.Space2, 0, 0, theme.Space10).
				BorderWidth(0, 0, 0, 2).BorderColor(pal.LineSoft).Children(func() {
				p.buildStructuredReportBody(c, pal, msg, fmt.Sprintf("%s-n%d", keyBase, ni), n.Body, depth+1)
			})
		})
	}
}

func (p *Plugin) buildStructuredRecordRow(c *ui.Context, pal theme.Palette, msg msgBundle, key string, ri int, ordered bool, rec domain.StructuredRecordItem, depth int) {
	row := ui.Row(c.Key(key)).FillWidth().Gap(theme.Space6).AlignItems(ui.Start).Padding(theme.Space8, 0)
	if ri > 0 {
		row.BorderWidth(1, 0, 0, 0).BorderColor(pal.LineSoft)
	}
	row.Children(func() {
		if ordered {
			ui.Box(c).Width(16).Shrink(0).AlignItems(ui.End).Children(func() {
				ui.Text(c, strconv.Itoa(ri+1)).Font("monospace").FontSize(theme.FontLabel).FontFeatures("tnum").TextColor(pal.InkFaint).SingleLine()
			})
		}
		ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space4).Children(func() {
			if rec.Severity != "" || rec.Path != "" {
				ui.Row(c).FillWidth().Wrap().Gap(theme.Space6).AlignItems(ui.Center).Children(func() {
					if rec.Severity != "" {
						bg, fg := severityStyle(rec.Severity, pal)
						ui.Box(c).Shrink(0).Padding(1, theme.Space6).Radius(pal.RSM).Background(bg).Children(func() {
							ui.Text(c, msg.severityLabel(rec.Severity)).FontSize(theme.FontMicro).FontWeight(theme.WeightMedium).TextColor(fg).SingleLine()
						})
					}
					if rec.Path != "" {
						ui.Text(c, rec.Path).Font("monospace").FontSize(theme.FontLabel).TextColor(pal.InkMuted).Selectable()
					}
				})
			}
			if rec.Title != "" {
				ui.Text(c, rec.Title).FontSize(theme.FontCaption).FontWeight(theme.WeightMedium).TextColor(pal.Ink).Selectable()
			}
			if rec.Prose != "" {
				if strings.ContainsAny(rec.Prose, "`*_[]") {
					childchat.BuildMarkdown(p.app, c, key+"-prose", rec.Prose)
				} else {
					ui.Text(c, rec.Prose).FontSize(theme.FontLabel).LineHeight(1.45).TextColor(pal.InkMuted).Selectable()
				}
			}
			for ti, tx := range rec.Texts {
				if strings.ContainsAny(tx.Value, "`*_[]") {
					ui.Text(c, msg.structuredKeyLabel(tx.Key)).FontSize(theme.FontLabel).TextColor(pal.InkFaint)
					childchat.BuildMarkdown(p.app, c, fmt.Sprintf("%s-tx-%d", key, ti), tx.Value)
				} else {
					ui.RichText(c, ui.Span{Text: msg.structuredKeyLabel(tx.Key) + " · ", Size: theme.FontLabel, Color: pal.InkFaint}, ui.Span{Text: tx.Value, Size: theme.FontLabel, Color: pal.InkMuted}).LineHeight(1.45)
				}
			}
			if len(rec.Chips) > 0 {
				ui.Row(c).FillWidth().Wrap().Gap(theme.Space4).Children(func() {
					for _, ch := range rec.Chips {
						display.Badge(c, pal, display.BadgeSpec{Text: ch, Tone: display.BadgeNeutral, FontSize: theme.FontMicro})
					}
				})
			}
			if len(rec.Extras) > 0 {
				parts := make([]string, 0, len(rec.Extras))
				for _, ex := range rec.Extras {
					parts = append(parts, fmt.Sprintf("%s %s", msg.structuredKeyLabel(ex.Key), ex.Value))
				}
				ui.Text(c, strings.Join(parts, " · ")).FontSize(theme.FontLabel).TextColor(pal.InkFaint).Selectable()
			}
			for ni, n := range rec.Nested {
				ui.Column(c).FillWidth().Gap(theme.Space4).Padding(theme.Space2, 0, 0, theme.Space10).BorderWidth(0, 0, 0, 2).BorderColor(pal.LineSoft).Children(func() {
					ui.Text(c, msg.structuredKeyLabel(n.Key)).FontSize(theme.FontLabel).TextColor(pal.InkFaint)
					p.buildStructuredReportBody(c, pal, msg, fmt.Sprintf("%s-rn-%d", key, ni), n.Body, depth+1)
				})
			}
		})
	})
}
