// page_summary.go 渲染拉取请求「摘要」页：标题与 Byline、5 行元数据、Flat 折叠区（Markdown 描述/检查明细/活动入口）与 Markdown 主题配置。
package pullrequests

import (
	"fmt"
	"sort"
	"strings"

	s "github.com/egoist/mygo/style"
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
	pal theme.Palette, m locales.Messages,
	key string, pr forge.PRSummary, detail *forge.PRDetail, loading, reduced bool,
) {
	now := p.now()
	layout.NativeScroll(pal, "pr-detail-scroll-"+key, kit.EnsureScroll(&p.detailScroll), layout.NativeScrollOptions{
		Reduced: reduced, TopInset: 4, BottomInset: 10,
	}, func() {
		ui.Column().Key("pr-summary-body-"+key).Style(
			s.Width(s.Fill), s.Padding(theme.Space4, theme.Space20, theme.Space24, theme.Space20),
		).Children(func() {
			// 1. H1 标题
			ui.Text(pr.Title).Style(
				s.FontSize(18), s.FontWeight(theme.WeightSemibold), s.LineHeight(1.35), s.TextColor(pal.Ink),
			).Selectable()

			// 2. Byline：头像 + 作者 + · + 相对时间 + 仓库 #编号
			ui.Row().Key("pr-byline-"+key).Style(
				s.Width(s.Fill), s.Padding(theme.Space8, 0, theme.Space16, 0), s.Gap(theme.Space8), s.Align(s.Center),
			).Children(func() {
				p.buildAvatar(pal, pr.Author, pr.AuthorAvatar, pr.BaseURL, 17)
				if pr.Author != "" {
					ui.Text(pr.Author).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.InkMuted), s.SingleLine(true), s.NoShrink(true))
				}
				at := pr.CreatedAt
				if at.IsZero() {
					at = pr.UpdatedAt
				}
				if !at.IsZero() {
					ui.Text("·").Style(s.FontSize(theme.FontCaption), s.TextColor(pal.InkFaint), s.SingleLine(true), s.NoShrink(true))
					ui.Text(kit.SessionAgeFor(m, at, now)).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.InkFaint), s.SingleLine(true), s.NoShrink(true))
				}
				ui.Text(fmt.Sprintf("%s #%d", pr.RepoFullName, pr.Number)).Style(
					s.FontSize(theme.FontCaption), s.FontFeatures("tnum"),
					s.TextColor(pal.InkFaint), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
				)
			})

			// 3. 5 行对齐元数据（分支 / 审查者 / 评论 / 检查 / 状态）
			p.buildMetaGrid(pal, m, pr, detail)

			if loading && detail == nil {
				ui.Box().Style(s.Width(s.Fill), s.Padding(theme.Space16, 0)).Children(func() {
					ui.Text(m.PrRefreshing()).Style(s.FontSize(theme.FontSmall), s.TextColor(pal.InkFaint))
				})
				return
			}

			// 4. Flat 折叠分区（零背景卡片，仅区与区之间 1px LineSoft 顶线）
			ui.Column().Key("pr-summary-sections-"+key).Style(s.Width(s.Fill), s.Margin(theme.Space16, 0, theme.Space12, 0)).Children(func() {
				buildFlatDisclosure(pal, "pr-sec-desc-"+key, m.PrSectionDescription(), "", true, p.summaryOpen, reduced, nil, func() {
					p.summaryOpen = !p.summaryOpen
					p.bumpPage()
				}, func() {
					body := ""
					if detail != nil {
						body = strings.TrimSpace(detail.Body)
					}
					if body == "" {
						ui.Text(m.PrNoDescription()).Style(s.FontSize(theme.FontSmall), s.TextColor(pal.InkFaint))
						return
					}
					p.buildPRMarkdown(pal, "pr-desc-md-"+key, body)
				})

				var checks []forge.CheckItem
				if detail != nil {
					checks = detail.Checks
				}
				if len(checks) > 0 {
					buildFlatDisclosure(pal, "pr-sec-checks-"+key, m.PrSectionChecks(), fmt.Sprintf("%d", len(checks)), false, p.checksOpen, reduced, nil, func() {
						p.checksOpen = !p.checksOpen
						p.bumpPage()
					}, func() {
						p.buildChecksList(pal, m, key, checks)
					})
				}

				entries := buildActivityEntries(m, pr, detail)
				if len(entries) > 0 {
					var trailing func()
					if pr.WebURL != "" {
						trailing = func() {
							action.IconButton(pal, action.IconSpec{
								Key: "pr-act-ext-" + key, Icon: icons.ExternalLink, Label: m.PrAllInBrowser(), Tooltip: m.PrAllInBrowser(),
								Size: 22, IconSize: 12, Radius: pal.RSM, ShrinkZero: true,
								OnClick: func() { p.openURL(pr.WebURL) },
							})
						}
					}
					buildFlatDisclosure(pal, "pr-sec-activity-"+key, m.PrSectionActivity(), fmt.Sprintf("%d", len(entries)), false, p.activityOpen, reduced, trailing, func() {
						p.activityOpen = !p.activityOpen
						p.bumpPage()
					}, func() {
						p.buildActivityList(pal, m, key, pr.BaseURL, entries, now, reduced)
					})
				}
			})

			// 5. 底部轻量「询问 Agent」按钮
			ui.Row().Style(s.Width(s.Fill)).Children(func() {
				action.Button(pal, action.ButtonSpec{
					Key: "pr-ask-agent-btn", Label: m.PrAskAgent(), Icon: icons.MessageSquare, IconSize: 13,
					Tone: action.ToneGhost, Size: action.SizeSM,
					OnClick: func() { p.handoffPRToAgent(m, pr, detail, false) },
				})
			})
		})
	})
}

func (p *Plugin) buildMetaGrid(pal theme.Palette, m locales.Messages, pr forge.PRSummary, detail *forge.PRDetail) {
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

	ui.Column().Key("pr-meta-"+pr.Key()).Style(s.Width(s.Fill), s.Gap(theme.Space10)).Children(func() {
		buildMetaRow(pal, icons.GitBranch, m.PrMetaBranch(), func() {
			if pr.HeadBranch != "" {
				ui.Text(pr.HeadBranch).Style(s.Font("monospace"), s.FontSize(theme.FontCaption), s.TextColor(pal.Ink), s.SingleLine(true))
			}
			if pr.BaseBranch != "" {
				ui.Text("›").Style(s.FontSize(theme.FontCaption), s.TextColor(pal.InkFaint), s.SingleLine(true))
				ui.Text(pr.BaseBranch).Style(s.Font("monospace"), s.FontSize(theme.FontCaption), s.TextColor(pal.InkMuted), s.SingleLine(true))
			}
			if pr.Additions > 0 || pr.Deletions > 0 {
				display.DiffStat(pal, pr.Additions, pr.Deletions, theme.FontCaption, 5, false, false)
			}
			if fileCount > 0 {
				ui.Text(m.PrMetaFiles(fileCount)).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.InkFaint), s.SingleLine(true))
			}
		})

		buildMetaRow(pal, icons.Users, m.PrMetaReviewers(), func() {
			if len(reviewers) == 0 {
				ui.Text(m.PrMetaNoReviewers()).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.InkFaint), s.SingleLine(true))
				return
			}
			for _, rv := range reviewers {
				ui.Row().Style(
					s.NoShrink(true), s.Padding(theme.Space2, theme.Space6), s.Gap(theme.Space4),
					s.Radius(pal.RSM), s.Background(pal.Card), s.Align(s.Center),
				).Children(func() {
					ui.Text(rv.Login).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.Ink), s.SingleLine(true))
					ui.Text(prVerdictLabel(m, rv.State)).Style(
						s.FontSize(theme.FontCaption), s.TextColor(prVerdictColor(pal, rv.State)), s.SingleLine(true),
					)
				})
			}
		})

		buildMetaRow(pal, icons.MessageSquare, m.PrMetaComments(), func() {
			ui.Text(m.PrMetaCommentCount(commentCount)).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.Ink), s.SingleLine(true))
		})

		buildMetaRow(pal, icons.Circle, m.PrSectionChecks(), func() {
			label, col := prChecksSummaryText(pal, m, pr.Checks, checks)
			ui.Text(label).Style(s.FontSize(theme.FontCaption), s.TextColor(col), s.SingleLine(true))
		})

		buildMetaRow(pal, icons.GitPullRequest, m.PrMetaStatus(), func() {
			ui.Text(prMergeStatusLabel(m, pr)).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.Ink), s.SingleLine(true))
			for _, lb := range pr.Labels {
				ui.Box().Style(
					s.NoShrink(true), s.Padding(theme.Space2, theme.Space6), s.Radius(pal.RSM), s.Background(pal.Card),
				).Children(func() {
					ui.Text(lb).Style(s.FontSize(theme.FontLabel), s.TextColor(pal.InkMuted), s.SingleLine(true))
				})
			}
		})
	})
}

func buildMetaRow(pal theme.Palette, icon *ui.SVG, label string, value func()) {
	ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space12), s.Align(s.Start)).Children(func() {
		ui.Row().Style(s.Width(104), s.NoShrink(true), s.Padding(1, 0, 0, 0), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
			ui.Icon(icon).Style(s.Width(13), s.Height(13), s.TextColor(pal.InkFaint), s.NoShrink(true))
			ui.Text(label).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.InkFaint), s.SingleLine(true))
		})
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Wrap(true), s.Gap(theme.Space6), s.Align(s.Center)).Children(value)
	})
}

func buildFlatDisclosure(
	pal theme.Palette, key, title, count string,
	isFirst, open, reduced bool, trailing, onToggle, body func(),
) {
	secAttrs := []s.Attr{s.Width(s.Fill)}
	if !isFirst {
		secAttrs = append(secAttrs, s.BorderWidth(1, 0, 0, 0), s.BorderColor(pal.LineSoft))
	}
	ui.Column().Key(key).Style(secAttrs...).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space4)).Children(func() {
			// 对齐旧版 Disclosure：悬停不铺底色，仅加深箭头与标题色
			btn := ui.ButtonBase().Key(key+"-toggle").Group().Style(
				s.Grow(1), s.MinWidth(0), s.Padding(theme.Space10, theme.Space6, theme.Space10, 0), s.Cursor(s.CursorPointer),
			).Expanded(open).Label(title)
			btn.Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
					chev := icons.Chevron
					if open {
						chev = icons.ChevronDown
					}
					ui.Icon(chev).Style(s.Width(13), s.Height(13), s.TextColor(pal.InkFaint), s.GroupHover(s.TextColor(pal.InkMuted)), s.NoShrink(true))
					ui.Text(title).Style(
						s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium),
						s.TextColor(pal.InkMuted), s.GroupHover(s.TextColor(pal.Ink)),
						s.SingleLine(true), s.NoShrink(true),
					)
					if count != "" {
						ui.Text(count).Style(
							s.FontSize(theme.FontLabel), s.FontFeatures("tnum"),
							s.TextColor(pal.InkFaint), s.SingleLine(true), s.NoShrink(true),
						)
					}
					ui.Spacer()
				})
			})
			btn.OnClick(onToggle)
			if trailing != nil {
				trailing()
			}
		})
		display.CollapsibleBlock(key+"-body", open, reduced, func() {
			ui.Box().Style(s.Width(s.Fill), s.Padding(0, 0, theme.Space12, 0)).Children(body)
		})
	})
}

func (p *Plugin) buildChecksList(pal theme.Palette, m locales.Messages, prKey string, raw []forge.CheckItem) {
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

	ui.Column().Style(s.Width(s.Fill)).Children(func() {
		for i, ch := range checks {
			item := ch
			row := ui.Row().Key(fmt.Sprintf("pr-chk-%s-%d", prKey, i)).Group().Style(
				s.Width(s.Fill), s.Height(32), s.Padding(0, theme.Space4), s.Gap(theme.Space10),
				s.Align(s.Center), s.Radius(pal.RSM),
				s.Background(s.Transparent), s.Hover(s.Background(pal.CardHover)),
			)
			pal.Hover(row)

			ic, col, stText := prCheckItemLook(pal, m, item.Conclusion)
			row.Children(func() {
				ui.Icon(ic).Style(s.Width(13), s.Height(13), s.TextColor(col), s.NoShrink(true))
				ui.Text(item.Name).Style(s.FontSize(theme.FontSmall), s.TextColor(pal.Ink), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
				if item.URL != "" {
					ui.Box().Style(s.Opacity(0), s.GroupHover(s.Opacity(1)), s.NoShrink(true)).Children(func() {
						action.IconButton(pal, action.IconSpec{
							Key: fmt.Sprintf("pr-chk-url-%s-%d", prKey, i), Icon: icons.ExternalLink,
							Label: m.PrOpenExternal(), Tooltip: m.PrOpenExternal(), Size: 22, IconSize: 12, Radius: pal.RSM, ShrinkZero: true,
							OnClick: func() { p.openURL(item.URL) },
						})
					})
				}
				ui.Text(stText).Style(s.FontSize(theme.FontCaption), s.TextColor(col), s.SingleLine(true), s.NoShrink(true))
			})
		}
	})
}

func (p *Plugin) buildPRMarkdown(pal theme.Palette, key, body string) {
	opts := &markdown.Options{
		Theme: &markdown.Theme{
			FontSize: theme.FontSmall, LineHeight: 1.55,
			Text: pal.Ink, Muted: pal.InkMuted, Link: pal.Accent, Strong: pal.Ink,
			Code: pal.Ink, CodeBackground: pal.Card, CodeBlockBackground: pal.CodeBg, CodeBlockBorder: pal.LineSoft,
			Rule: pal.LineSoft, QuoteBar: pal.Line, QuoteText: pal.InkMuted,
			TableBorder: pal.LineSoft, TableHeader: pal.Card,
		},
		OnLink: func(raw string) { p.openURL(raw) },
	}
	ui.Box().Key(key).Style(s.Width(s.Fill)).Children(func() {
		markdown.View(body, opts).Key(key + "-v")
	})
}

func prCheckItemLook(pal theme.Palette, m locales.Messages, st forge.CheckState) (*ui.SVG, s.Color, string) {
	switch st {
	case forge.CheckSuccess:
		return icons.Check, pal.Ok, m.PrCheckPassed()
	case forge.CheckFailure:
		return icons.Close, pal.Danger, m.PrCheckFailed()
	default:
		return icons.CircleDashed, pal.InkFaint, m.PrCheckPending()
	}
}

func prChecksSummaryText(pal theme.Palette, m locales.Messages, agg forge.CheckState, checks []forge.CheckItem) (string, s.Color) {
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
