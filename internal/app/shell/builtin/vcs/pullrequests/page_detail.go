// page_detail.go 渲染拉取请求右侧详情栏：窄窗返回键、操作工具条、可折叠摘要/检查/活动区块、Diff 视图与底栏接入。
package pullrequests

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/plugin/builtin/vcs/pullrequests/forge"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (p *Plugin) buildEmptyDetailPane(c *ui.Context, pal theme.Palette, m locales.Messages) {
	ui.Column(c.Key("pr-detail-empty")).Grow(1).MinWidth(0).FillHeight().Background(pal.Shell).Children(func() {
		feedback.EmptyState(c, pal, feedback.EmptySpec{
			Key:      "pr-select-hint",
			Icon:     icons.GitPullRequestArrow,
			Title:    m.PrSelectHintTitle(),
			Subtitle: m.PrSelectHintSub(),
		})
	})
}

func (p *Plugin) buildDetailPane(
	c *ui.Context,
	pal theme.Palette,
	m locales.Messages,
	pr forge.PRSummary,
	paneWidth float32,
	narrow bool,
) {
	reduced := pal.Reduced || (p.app != nil && p.app.ReduceMotion(c))
	key := pr.Key()

	p.uiMu.Lock()
	ent := p.details[key]
	if ent == nil {
		p.uiMu.Unlock()
		p.loadPRDetailAsync(pr, false)
		p.uiMu.Lock()
		ent = p.details[key]
	}
	var (
		loading bool
		errText string
		detail  *forge.PRDetail
	)
	if ent != nil {
		loading = ent.loading
		errText = ent.errText
		detail = ent.detail
	}
	sumOpen := p.summaryOpen
	chkOpen := p.checksOpen
	actOpen := p.activityOpen
	p.uiMu.Unlock()

	curSummary := pr
	if detail != nil && detail.Summary.Number > 0 {
		curSummary = detail.Summary
		if curSummary.AccountID == "" {
			curSummary.AccountID = pr.AccountID
		}
		if curSummary.AccountLabel == "" {
			curSummary.AccountLabel = pr.AccountLabel
		}
		if curSummary.BaseURL == "" {
			curSummary.BaseURL = pr.BaseURL
		}
	}

	ui.Column(c.Key("pr-detail-pane-" + key)).Grow(1).MinWidth(0).FillHeight().Background(pal.Shell).Children(func() {
		// 1. 详情顶栏：窄窗返回键 + 仓库与编号 + 询问/审查 Agent + 外链打开
		ui.Row(c.Key("pr-detail-hdr-"+key)).Shrink(0).FillWidth().Height(44).
			Padding(0, theme.Space12).Gap(theme.Space6).AlignItems(ui.Center).
			BorderWidth(0, 0, 1, 0).BorderColor(pal.LineSoft).Children(func() {
			if narrow {
				action.Button(c, pal, action.ButtonSpec{
					Key:   "pr-narrow-back",
					Label: m.PrBack(),
					Icon:  icons.ArrowLeft,
					Tone:  action.ToneGhost,
					Size:  action.SizeSM,
					OnClick: func() {
						p.uiMu.Lock()
						p.narrowInDetail = false
						p.uiMu.Unlock()
						c.Invalidate()
					},
				})
			}
			ui.Text(c, fmt.Sprintf("%s #%d", curSummary.RepoFullName, curSummary.Number)).
				FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).FontFeatures("tnum").
				TextColor(pal.InkMuted).SingleLine().Grow(1).MinWidth(0)

			action.Button(c, pal, action.ButtonSpec{
				Key:   "pr-ask-agent-btn",
				Label: m.PrAskAgent(),
				Icon:  icons.MessageSquare,
				Tone:  action.ToneOutline,
				Size:  action.SizeSM,
				OnClick: func() {
					p.handoffPRToAgent(c, m, curSummary, detail, false)
				},
			})
			action.Button(c, pal, action.ButtonSpec{
				Key:   "pr-review-agent-btn",
				Label: m.PrReviewWithAgent(),
				Icon:  icons.Sparkles,
				Tone:  action.TonePrimary,
				Size:  action.SizeSM,
				OnClick: func() {
					p.handoffPRToAgent(c, m, curSummary, detail, true)
				},
			})
			if curSummary.WebURL != "" {
				action.IconButton(c, pal, action.IconSpec{
					Key:        "pr-open-web-btn",
					Icon:       icons.ExternalLink,
					Label:      m.PrOpenExternal(),
					Tooltip:    m.PrOpenExternal(),
					Size:       26,
					IconSize:   14,
					Radius:     pal.RBtn,
					ShrinkZero: true,
					OnClick: func() {
						p.openURL(curSummary.WebURL)
					},
				})
			}
		})

		// 2. 可滚动主体：标题元数据 + 摘要/检查/活动折叠 + Diff 流
		layout.NativeScroll(c, pal, "pr-detail-scroll-"+key, &p.detailScroll, layout.NativeScrollOptions{
			Reduced:     reduced,
			TopInset:    6,
			BottomInset: 8,
		}, func() {
			ui.Column(c.Key("pr-detail-body-"+key)).FillWidth().
				Padding(theme.Space16, theme.Space20, theme.Space20, theme.Space20).
				Gap(theme.Space12).Children(func() {
				// 标题与作者首字徽章、分支流向、增删统计
				p.buildDetailTitleBlock(c, pal, m, curSummary)

				if errText != "" {
					feedback.Banner(c, pal, feedback.BannerSpec{
						Key:   "pr-detail-err-" + key,
						Tone:  feedback.BannerDanger,
						Icon:  icons.CircleAlert,
						Title: errText,
						Actions: func() {
							action.Button(c, pal, action.ButtonSpec{
								Key:   "pr-detail-retry-" + key,
								Label: m.CommonRetry(),
								Tone:  action.ToneOutline,
								Size:  action.SizeXS,
								OnClick: func() {
									p.loadPRDetailAsync(curSummary, true)
									c.Invalidate()
								},
							})
						},
					})
				}

				if loading && detail == nil {
					ui.Box(c).FillWidth().Padding(theme.Space16, 0).Center().Children(func() {
						ui.Text(c, m.PrRefreshing()).FontSize(theme.FontSmall).TextColor(pal.InkFaint)
					})
				}

				// 摘要折叠区
				p.buildCollapsibleSection(c, pal, "pr-sec-summary-"+key, m.PrSectionSummary(), "", sumOpen, reduced, func() {
					p.uiMu.Lock()
					p.summaryOpen = !p.summaryOpen
					p.uiMu.Unlock()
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
					ui.Text(c, body).FontSize(theme.FontSmall).LineHeight(1.55).TextColor(pal.Ink).Selectable()
				})

				// 检查折叠区
				var checks []forge.CheckItem
				if detail != nil {
					checks = detail.Checks
				}
				chkCount := ""
				if len(checks) > 0 {
					chkCount = fmt.Sprintf("%d", len(checks))
				}
				p.buildCollapsibleSection(c, pal, "pr-sec-checks-"+key, m.PrSectionChecks(), chkCount, chkOpen, reduced, func() {
					p.uiMu.Lock()
					p.checksOpen = !p.checksOpen
					p.uiMu.Unlock()
					c.Invalidate()
				}, func() {
					if len(checks) == 0 {
						ui.Text(c, m.PrNoChecks()).FontSize(theme.FontSmall).TextColor(pal.InkFaint)
						return
					}
					ui.Column(c).FillWidth().Gap(theme.Space6).Children(func() {
						for i, ch := range checks {
							item := ch
							ui.Row(c.Key(fmt.Sprintf("pr-chk-%s-%d", key, i))).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
								feedback.StatusDot(c, 6, checkStateColor(pal, item.Conclusion), false)
								ui.Text(c, item.Name).FontSize(theme.FontSmall).TextColor(pal.Ink).SingleLine().Grow(1).MinWidth(0)
								ui.Text(c, item.Status).FontSize(theme.FontLabel).TextColor(pal.InkMuted).SingleLine().Shrink(0)
								if item.URL != "" {
									action.IconButton(c, pal, action.IconSpec{
										Key:        fmt.Sprintf("pr-chk-url-%s-%d", key, i),
										Icon:       icons.ExternalLink,
										Label:      m.PrOpenExternal(),
										Tooltip:    m.PrOpenExternal(),
										Size:       20,
										IconSize:   12,
										Radius:     pal.RSM,
										ShrinkZero: true,
										OnClick:    func() { p.openURL(item.URL) },
									})
								}
							})
						}
					})
				})

				// 活动与评论折叠区
				var comments []forge.PRComment
				if detail != nil {
					comments = detail.Comments
				}
				actCount := ""
				if len(comments) > 0 {
					actCount = fmt.Sprintf("%d", len(comments))
				}
				p.buildCollapsibleSection(c, pal, "pr-sec-activity-"+key, m.PrSectionActivity(), actCount, actOpen, reduced, func() {
					p.uiMu.Lock()
					p.activityOpen = !p.activityOpen
					p.uiMu.Unlock()
					c.Invalidate()
				}, func() {
					if len(comments) == 0 {
						ui.Text(c, m.PrNoActivity()).FontSize(theme.FontSmall).TextColor(pal.InkFaint)
						return
					}
					ui.Column(c).FillWidth().Dividers(1, pal.LineSoft).Children(func() {
						for i, cm := range comments {
							ui.Column(c.Key(fmt.Sprintf("pr-cmt-%s-%d", key, i))).FillWidth().
								Padding(theme.Space8, 0).Gap(theme.Space4).Children(func() {
								ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
									buildInitialAvatar(c, pal, cm.Author, 18)
									ui.Text(c, "@"+cm.Author).FontSize(theme.FontLabel).FontWeight(theme.WeightMedium).
										TextColor(pal.Ink).SingleLine()
								})
								ui.Text(c, cm.Body).FontSize(theme.FontSmall).LineHeight(1.5).TextColor(pal.InkMuted).Selectable()
							})
						}
					})
				})

				// 代码 Diff 区块（复用 internal/ui/molecules/diffstream）
				if detail != nil {
					p.buildPRDiffSection(c, pal, m, key, detail.Diff, paneWidth, reduced)
				}
			})
		})

		// 3. 固定底部审查栏（评论 / 批准 / 请求修改，按 PR 隔离草稿）
		p.buildReviewComposerBar(c, pal, m, curSummary)
	})
}

func (p *Plugin) buildDetailTitleBlock(c *ui.Context, pal theme.Palette, m locales.Messages, pr forge.PRSummary) {
	ui.Column(c.Key("pr-detail-title-blk-" + pr.Key())).FillWidth().Gap(theme.Space8).Children(func() {
		ui.Text(c, pr.Title).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(pal.Ink).Selectable()
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Wrap().Children(func() {
			buildInitialAvatar(c, pal, pr.Author, 20)
			if pr.Author != "" {
				ui.Text(c, "@"+pr.Author).FontSize(theme.FontCaption).FontWeight(theme.WeightMedium).TextColor(pal.Ink)
			}
			if pr.HeadBranch != "" || pr.BaseBranch != "" {
				ui.Text(c, fmt.Sprintf("%s → %s", pr.HeadBranch, pr.BaseBranch)).
					Font("monospace").FontSize(11.5).TextColor(pal.InkMuted)
			}
			display.Badge(c, pal, display.BadgeSpec{
				Key:  "pr-check-badge-" + pr.Key(),
				Text: envCheckLabel(m, pr.Checks),
				Tone: checkBadgeTone(pr.Checks),
				Dot:  pr.Checks != forge.CheckNone,
			})
			if pr.Additions > 0 || pr.Deletions > 0 {
				display.DiffStat(c, pal, pr.Additions, pr.Deletions, 12, 6, false, false)
			}
		})
	})
}

func (p *Plugin) buildCollapsibleSection(
	c *ui.Context,
	pal theme.Palette,
	key, title, count string,
	open, reduced bool,
	onToggle func(),
	body func(),
) {
	display.Card(c, pal, display.CardSpec{Key: key + "-card"}, func() {
		ui.Column(c).FillWidth().Children(func() {
			btn := ui.ButtonBase(c.Key(key+"-toggle")).FillWidth().Height(34).
				Padding(0, theme.Space12).Cursor(ui.CursorPointer).Expanded(open).Label(title)
			bg := ui.Transparent
			if btn.Hovered() {
				bg = pal.CardHover
			}
			pal.Hover(btn.Background(bg))
			btn.Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
					chev := icons.Chevron
					if open {
						chev = icons.ChevronDown
					}
					ui.Icon(c, chev).Size(12, 12).TextColor(pal.InkFaint).Shrink(0)
					ui.Text(c, title).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).
						TextColor(pal.Ink).SingleLine().Grow(1).MinWidth(0)
					if count != "" {
						ui.Text(c, count).FontSize(11.5).FontFeatures("tnum").TextColor(pal.InkFaint).SingleLine().Shrink(0)
					}
				})
			})
			btn.OnClick(onToggle)

			display.CollapsibleBlock(c, key+"-body", open, reduced, func() {
				ui.Box(c).FillWidth().Padding(theme.Space10, theme.Space12).
					BorderWidth(1, 0, 0, 0).BorderColor(pal.LineSoft).Children(body)
			})
		})
	})
}

func buildInitialAvatar(c *ui.Context, pal theme.Palette, name string, size float32) {
	initial := "?"
	if trimmed := strings.TrimSpace(name); trimmed != "" {
		r, _ := utf8.DecodeRuneInString(trimmed)
		initial = strings.ToUpper(string(r))
	}
	ui.Box(c).Size(size, size).Radius(size / 2).Background(pal.Accent.Alpha(0.14)).Center().Shrink(0).Children(func() {
		ui.Text(c, initial).FontSize(size * 0.52).FontWeight(theme.WeightSemibold).TextColor(pal.Accent).SingleLine()
	})
}

func checkBadgeTone(st forge.CheckState) display.BadgeTone {
	switch st {
	case forge.CheckSuccess:
		return display.BadgeSuccess
	case forge.CheckFailure:
		return display.BadgeDanger
	case forge.CheckPending:
		return display.BadgeWarning
	default:
		return display.BadgeNeutral
	}
}
