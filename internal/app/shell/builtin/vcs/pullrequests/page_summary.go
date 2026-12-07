// page_summary.go 渲染拉取请求「摘要」页：标题与 Byline、5 行元数据、Flat 折叠区（Markdown 描述/检查明细/活动入口）与 Markdown 主题配置。
package pullrequests

import (
	"fmt"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/plugin/builtin/vcs/pullrequests/forge"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (p *Plugin) buildSummaryView(
	c *ui.Context, pal theme.Palette, m locales.Messages,
	key string, pr forge.PRSummary, detail *forge.PRDetail, loading, reduced bool,
) {
	now := p.now()
	layout.NativeScroll(c, pal, "pr-detail-scroll-"+key, &p.detailScroll, layout.NativeScrollOptions{
		Reduced: reduced, TopInset: 4, BottomInset: 10,
	}, func() {
		ui.Column(c.Key("pr-summary-body-"+key)).FillWidth().
			Padding(theme.Space4, theme.Space20, theme.Space24, theme.Space20).Children(func() {
			// 1. H1 标题
			ui.Text(c, pr.Title).FontSize(18).FontWeight(theme.WeightSemibold).LineHeight(1.35).
				TextColor(pal.Ink).Selectable()

			// 2. Byline：头像 + 作者 + · + 相对时间 + 仓库 #编号
			ui.Row(c.Key("pr-byline-"+key)).FillWidth().Padding(theme.Space8, 0, theme.Space16, 0).
				Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
				p.buildAvatar(c, pal, pr.Author, pr.AuthorAvatar, pr.BaseURL, 17)
				if pr.Author != "" {
					ui.Text(c, pr.Author).FontSize(theme.FontCaption).TextColor(pal.InkMuted).SingleLine().Shrink(0)
				}
				at := pr.CreatedAt
				if at.IsZero() {
					at = pr.UpdatedAt
				}
				if !at.IsZero() {
					ui.Text(c, "·").FontSize(theme.FontCaption).TextColor(pal.InkFaint).SingleLine().Shrink(0)
					ui.Text(c, kit.SessionAgeFor(m, at, now)).FontSize(theme.FontCaption).TextColor(pal.InkFaint).SingleLine().Shrink(0)
				}
				ui.Text(c, fmt.Sprintf("%s #%d", pr.RepoFullName, pr.Number)).FontSize(theme.FontCaption).
					FontFeatures("tnum").TextColor(pal.InkFaint).SingleLine().Shrink(1).MinWidth(0)
			})

			// 3. 5 行对齐元数据（分支 / 审查者 / 评论 / 检查 / 状态）
			p.buildMetaGrid(c, pal, m, pr, detail)

			if loading && detail == nil {
				ui.Box(c).FillWidth().Padding(theme.Space16, 0).Children(func() {
					ui.Text(c, m.PrRefreshing()).FontSize(theme.FontSmall).TextColor(pal.InkFaint)
				})
				return
			}

			// 4. Flat 折叠分区（零背景卡片，仅区与区之间 1px LineSoft 顶线）
			ui.Column(c.Key("pr-summary-sections-"+key)).FillWidth().Margin(theme.Space16, 0, theme.Space12, 0).Children(func() {
				buildFlatDisclosure(c, pal, "pr-sec-desc-"+key, m.PrSectionDescription(), "", true, p.summaryOpen, reduced, nil, func() {
					p.summaryOpen = !p.summaryOpen
					c.Invalidate()
				}, func() {
					body := ""
					if detail != nil {
						body = strings.TrimSpace(detail.Body)
					}
					if body == "" {
						ui.Text(c, m.PrNoDescription()).FontSize(theme.FontSmall).TextColor(pal.InkFaint)
						return
					}
					p.buildPRMarkdown(c, pal, "pr-desc-md-"+key, body)
				})

				var checks []forge.CheckItem
				if detail != nil {
					checks = detail.Checks
				}
				if len(checks) > 0 {
					buildFlatDisclosure(c, pal, "pr-sec-checks-"+key, m.PrSectionChecks(), fmt.Sprintf("%d", len(checks)), false, p.checksOpen, reduced, nil, func() {
						p.checksOpen = !p.checksOpen
						c.Invalidate()
					}, func() {
						p.buildChecksList(c, pal, m, key, checks)
					})
				}

				entries := buildActivityEntries(m, pr, detail)
				if len(entries) > 0 {
					var trailing func()
					if pr.WebURL != "" {
						trailing = func() {
							action.IconButton(c, pal, action.IconSpec{
								Key: "pr-act-ext-" + key, Icon: icons.ExternalLink, Label: m.PrAllInBrowser(), Tooltip: m.PrAllInBrowser(),
								Size: 22, IconSize: 12, Radius: pal.RSM, ShrinkZero: true,
								OnClick: func() { p.openURL(pr.WebURL) },
							})
						}
					}
					buildFlatDisclosure(c, pal, "pr-sec-activity-"+key, m.PrSectionActivity(), fmt.Sprintf("%d", len(entries)), false, p.activityOpen, reduced, trailing, func() {
						p.activityOpen = !p.activityOpen
						c.Invalidate()
					}, func() {
						p.buildActivityList(c, pal, m, key, pr.BaseURL, entries, now, reduced)
					})
				}
			})

			// 5. 底部轻量「询问 Agent」按钮
			ui.Row(c).FillWidth().Children(func() {
				action.Button(c, pal, action.ButtonSpec{
					Key: "pr-ask-agent-btn", Label: m.PrAskAgent(), Icon: icons.MessageSquare, IconSize: 13,
					Tone: action.ToneGhost, Size: action.SizeSM,
					OnClick: func() { p.handoffPRToAgent(c, m, pr, detail, false) },
				})
			})
		})
	})
}

func (p *Plugin) buildMetaGrid(c *ui.Context, pal theme.Palette, m locales.Messages, pr forge.PRSummary, detail *forge.PRDetail) {
	var checks []forge.CheckItem
	var reviewers []forge.PRReviewer
	commentCount, fileCount := pr.CommentCount, pr.ChangedFiles
	if detail != nil {
		checks, reviewers = detail.Checks, detail.Reviewers
		if len(detail.Comments) > 0 || commentCount == 0 {
			commentCount = len(detail.Comments)
		}
		if detail.Diff.TotalFiles > 0 {
			fileCount = detail.Diff.TotalFiles
		} else if len(detail.Diff.Files) > 0 && fileCount == 0 {
			fileCount = len(detail.Diff.Files)
		}
	}

	ui.Column(c.Key("pr-meta-" + pr.Key())).FillWidth().Gap(theme.Space10).Children(func() {
		buildMetaRow(c, pal, icons.GitBranch, m.PrMetaBranch(), func() {
			if pr.HeadBranch != "" {
				ui.Text(c, pr.HeadBranch).Font("monospace").FontSize(theme.FontCaption).TextColor(pal.Ink).SingleLine()
			}
			if pr.BaseBranch != "" {
				ui.Text(c, "›").FontSize(theme.FontCaption).TextColor(pal.InkFaint).SingleLine()
				ui.Text(c, pr.BaseBranch).Font("monospace").FontSize(theme.FontCaption).TextColor(pal.InkMuted).SingleLine()
			}
			if pr.Additions > 0 || pr.Deletions > 0 {
				display.DiffStat(c, pal, pr.Additions, pr.Deletions, theme.FontCaption, 5, false, false)
			}
			if fileCount > 0 {
				ui.Text(c, m.PrMetaFiles(fileCount)).FontSize(theme.FontCaption).TextColor(pal.InkFaint).SingleLine()
			}
		})

		buildMetaRow(c, pal, icons.Users, m.PrMetaReviewers(), func() {
			if len(reviewers) == 0 {
				ui.Text(c, m.PrMetaNoReviewers()).FontSize(theme.FontCaption).TextColor(pal.InkFaint).SingleLine()
				return
			}
			for _, rv := range reviewers {
				ui.Row(c).Shrink(0).Padding(theme.Space2, theme.Space6).Gap(theme.Space4).Radius(pal.RSM).
					Background(pal.Card).AlignItems(ui.Center).Children(func() {
					ui.Text(c, rv.Login).FontSize(theme.FontCaption).TextColor(pal.Ink).SingleLine()
					ui.Text(c, prVerdictLabel(m, rv.State)).FontSize(theme.FontCaption).
						TextColor(prVerdictColor(pal, rv.State)).SingleLine()
				})
			}
		})

		buildMetaRow(c, pal, icons.MessageSquare, m.PrMetaComments(), func() {
			ui.Text(c, m.PrMetaCommentCount(commentCount)).FontSize(theme.FontCaption).TextColor(pal.Ink).SingleLine()
		})

		buildMetaRow(c, pal, icons.Circle, m.PrSectionChecks(), func() {
			label, col := prChecksSummaryText(pal, m, pr.Checks, checks)
			ui.Text(c, label).FontSize(theme.FontCaption).TextColor(col).SingleLine()
		})

		buildMetaRow(c, pal, icons.GitPullRequest, m.PrMetaStatus(), func() {
			ui.Text(c, prMergeStatusLabel(m, pr)).FontSize(theme.FontCaption).TextColor(pal.Ink).SingleLine()
			for _, lb := range pr.Labels {
				ui.Box(c).Shrink(0).Padding(theme.Space2, theme.Space6).Radius(pal.RSM).Background(pal.Card).Children(func() {
					ui.Text(c, lb).FontSize(theme.FontLabel).TextColor(pal.InkMuted).SingleLine()
				})
			}
		})
	})
}

func buildMetaRow(c *ui.Context, pal theme.Palette, icon *ui.SVG, label string, value func()) {
	ui.Row(c).FillWidth().Gap(theme.Space12).AlignItems(ui.Start).Children(func() {
		ui.Row(c).Width(104).Shrink(0).Padding(1, 0, 0, 0).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, icon).Size(13, 13).TextColor(pal.InkFaint).Shrink(0)
			ui.Text(c, label).FontSize(theme.FontCaption).TextColor(pal.InkFaint).SingleLine()
		})
		ui.Row(c).Grow(1).MinWidth(0).Wrap().Gap(theme.Space6).AlignItems(ui.Center).Children(value)
	})
}

func buildFlatDisclosure(
	c *ui.Context, pal theme.Palette, key, title, count string,
	isFirst, open, reduced bool, trailing, onToggle, body func(),
) {
	sec := ui.Column(c.Key(key)).FillWidth()
	if !isFirst {
		sec.BorderWidth(1, 0, 0, 0).BorderColor(pal.LineSoft)
	}
	sec.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space4).Children(func() {
			// 对齐旧版 Disclosure：悬停不铺底色，仅加深箭头与标题色
			btn := ui.ButtonBase(c.Key(key+"-toggle")).Grow(1).MinWidth(0).
				Padding(theme.Space10, theme.Space6, theme.Space10, 0).Cursor(ui.CursorPointer).Expanded(open).Label(title)
			chevCol, titleCol := pal.InkFaint, pal.InkMuted
			if btn.Hovered() {
				chevCol, titleCol = pal.InkMuted, pal.Ink
			}
			btn.Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
					chev := icons.Chevron
					if open {
						chev = icons.ChevronDown
					}
					ui.Icon(c, chev).Size(13, 13).TextColor(chevCol).Shrink(0)
					ui.Text(c, title).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).
						TextColor(titleCol).SingleLine().Shrink(0)
					if count != "" {
						ui.Text(c, count).FontSize(theme.FontLabel).FontFeatures("tnum").
							TextColor(pal.InkFaint).SingleLine().Shrink(0)
					}
					ui.Spacer(c)
				})
			})
			btn.OnClick(onToggle)
			if trailing != nil {
				trailing()
			}
		})
		display.CollapsibleBlock(c, key+"-body", open, reduced, func() {
			ui.Box(c).FillWidth().Padding(0, 0, theme.Space12, 0).Children(body)
		})
	})
}

func (p *Plugin) buildChecksList(c *ui.Context, pal theme.Palette, m locales.Messages, prKey string, raw []forge.CheckItem) {
	checks := append([]forge.CheckItem(nil), raw...)
	rank := func(st forge.CheckState) int {
		switch st {
		case forge.CheckFailure:
			return 0
		case forge.CheckPending:
			return 1
		default:
			return 2
		}
	}
	sort.SliceStable(checks, func(i, j int) bool {
		ri, rj := rank(checks[i].Conclusion), rank(checks[j].Conclusion)
		if ri != rj {
			return ri < rj
		}
		return checks[i].Name < checks[j].Name
	})

	ui.Column(c).FillWidth().Children(func() {
		for i, ch := range checks {
			item := ch
			row := ui.Row(c.Key(fmt.Sprintf("pr-chk-%s-%d", prKey, i))).FillWidth().Height(32).
				Padding(0, theme.Space4).Gap(theme.Space10).AlignItems(ui.Center).Radius(pal.RSM)
			hovered := row.Hovered()
			bg := ui.Transparent
			if hovered {
				bg = pal.CardHover
			}
			pal.Hover(row.Background(bg))

			ic, col, stText := prCheckItemLook(pal, m, item.Conclusion)
			row.Children(func() {
				ui.Icon(c, ic).Size(13, 13).TextColor(col).Shrink(0)
				ui.Text(c, item.Name).FontSize(theme.FontSmall).TextColor(pal.Ink).SingleLine().Grow(1).MinWidth(0)
				if item.URL != "" && hovered {
					action.IconButton(c, pal, action.IconSpec{
						Key: fmt.Sprintf("pr-chk-url-%s-%d", prKey, i), Icon: icons.ExternalLink,
						Label: m.PrOpenExternal(), Tooltip: m.PrOpenExternal(), Size: 22, IconSize: 12, Radius: pal.RSM, ShrinkZero: true,
						OnClick: func() { p.openURL(item.URL) },
					})
				}
				ui.Text(c, stText).FontSize(theme.FontCaption).TextColor(col).SingleLine().Shrink(0)
			})
		}
	})
}

func (p *Plugin) buildPRMarkdown(c *ui.Context, pal theme.Palette, key, body string) {
	wrap := ui.Box(c.Key(key)).FillWidth()
	holder := ui.Local(wrap, "pr-md-opts", func() struct{ opts markdown.Options } { return struct{ opts markdown.Options }{} })
	holder.opts.Theme = &markdown.Theme{
		FontSize: theme.FontSmall, LineHeight: 1.55,
		Text: pal.Ink, Muted: pal.InkMuted, Link: pal.Accent, Strong: pal.Ink,
		Code: pal.Ink, CodeBackground: pal.Card, CodeBlockBackground: pal.CodeBg, CodeBlockBorder: pal.LineSoft,
		Rule: pal.LineSoft, QuoteBar: pal.Line, QuoteText: pal.InkMuted,
		TableBorder: pal.LineSoft, TableHeader: pal.Card,
	}
	if holder.opts.OnLink == nil {
		holder.opts.OnLink = func(raw string) { p.openURL(raw) }
	}
	wrap.Children(func() {
		markdown.View(c.Key(key+"-v"), body, &holder.opts)
	})
}

func prCheckItemLook(pal theme.Palette, m locales.Messages, st forge.CheckState) (*ui.SVG, ui.Color, string) {
	switch st {
	case forge.CheckSuccess:
		return icons.Check, pal.Ok, m.PrCheckPassed()
	case forge.CheckFailure:
		return icons.Close, pal.Danger, m.PrCheckFailed()
	default:
		return icons.CircleDashed, pal.InkFaint, m.PrCheckPending()
	}
}

func prChecksSummaryText(pal theme.Palette, m locales.Messages, agg forge.CheckState, checks []forge.CheckItem) (string, ui.Color) {
	if len(checks) == 0 {
		switch agg {
		case forge.CheckFailure:
			return m.PrEnvCheckFailure(), pal.Danger
		case forge.CheckSuccess:
			return m.PrEnvCheckSuccess(), pal.Ok
		case forge.CheckPending:
			return m.PrEnvCheckPending(), pal.InkFaint
		default:
			return m.PrNoChecks(), pal.InkFaint
		}
	}
	failed, pending := 0, 0
	for _, ch := range checks {
		if ch.Conclusion == forge.CheckFailure {
			failed++
		} else if ch.Conclusion == forge.CheckPending {
			pending++
		}
	}
	if failed > 0 {
		return m.PrChecksFailedSummary(failed, len(checks)), pal.Danger
	}
	if pending > 0 {
		return m.PrChecksRunningSummary(pending, len(checks)), pal.InkFaint
	}
	return m.PrChecksPassedSummary(len(checks)), pal.Ok
}

func prMergeStatusLabel(m locales.Messages, pr forge.PRSummary) string {
	switch strings.ToUpper(pr.State) {
	case "MERGED":
		return m.PrStateMerged()
	case "CLOSED":
		return m.PrStateClosed()
	}
	if pr.Draft {
		return m.PrStateDraft()
	}
	if strings.EqualFold(pr.Mergeable, "CONFLICTING") {
		return m.PrStateConflicted()
	}
	return m.PrStateReviewable()
}
