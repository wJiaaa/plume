// page_detail.go 渲染拉取请求右侧详情壳层（44px 极简顶栏、摘要/代码切换、底部评审条接入）以及活动时间线组件。
package pullrequests

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/plugin/builtin/vcs/pullrequests/forge"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (p *Plugin) buildEmptyDetailPane(c *ui.Context, pal theme.Palette, m locales.Messages) {
	ui.Column(c.Key("pr-detail-empty")).Grow(1).MinWidth(0).FillHeight().Background(pal.Shell).Children(func() {
		ui.Box(c).FillWidth().Height(44).Shrink(0)
		ui.Box(c).Grow(1).FillWidth().Padding(theme.Space24).Center().Children(func() {
			ui.Text(c, m.PrSelectHintTitle()).FontSize(theme.FontSmall).TextColor(pal.InkFaint).TextAlign(ui.Center)
		})
	})
}

func (p *Plugin) buildDetailPane(c *ui.Context, pal theme.Palette, m locales.Messages, pr forge.PRSummary, paneWidth float32) {
	reduced := pal.Reduced || (p.app != nil && p.app.ReduceMotion(c))
	key := pr.Key()

	ent := p.details[key]
	if ent == nil {
		p.loadPRDetailAsync(pr, false)
		ent = p.details[key]
	}
	var (
		loading bool
		errText string
		detail  *forge.PRDetail
	)
	if ent != nil {
		loading, errText, detail = ent.loading, ent.errText, ent.detail
	}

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
		if curSummary.CreatedAt.IsZero() {
			curSummary.CreatedAt = pr.CreatedAt
		}
		if curSummary.UpdatedAt.IsZero() {
			curSummary.UpdatedAt = pr.UpdatedAt
		}
	}

	// 首次拿到该 PR 详情且存在失败检查时自动展开「检查」区，单条评论默认展开，对齐旧版 Electron 行为。
	if detail != nil && p.detailOpenedKey != key {
		p.detailOpenedKey = key
		if hasFailedChecks(detail.Checks) {
			p.checksOpen = true
		}
		if len(detail.Comments) == 1 {
			p.activityItemExp[commentEntryKey(detail.Comments[0], 0)] = true
		}
	}

	activeTab := p.detailTab
	if activeTab == "" {
		activeTab = "summary"
	}

	ui.Column(c.Key("pr-detail-pane-" + key)).Grow(1).MinWidth(0).FillHeight().Background(pal.Shell).Children(func() {
		// 1. 详情顶栏（44px，无底横线）：摘要/代码 Tab + 刷新/浏览器打开/Agent 审查图标钮
		ui.Row(c.Key("pr-detail-hdr-"+key)).Shrink(0).FillWidth().Height(44).
			Padding(0, theme.Space12).Gap(theme.Space4).AlignItems(ui.Center).Children(func() {
			buildSubtlePillButton(c, pal, "pr-tab-summary", m.PrSectionSummary(), activeTab == "summary", func() {
				p.detailTab = "summary"
				c.Invalidate()
			})
			buildSubtlePillButton(c, pal, "pr-tab-code", m.PrTabCode(), activeTab == "code", func() {
				p.detailTab = "code"
				c.Invalidate()
			})
			ui.Spacer(c)
			action.IconButton(c, pal, action.IconSpec{
				Key: "pr-detail-reload-btn", Icon: icons.RefreshCw, Label: m.PrReload(), Tooltip: m.PrReload(),
				Size: 26, IconSize: 13, Radius: pal.RBtn, Disabled: loading, ShrinkZero: true,
				OnClick: func() {
					p.loadPRDetailAsync(curSummary, true)
					c.Invalidate()
				},
			})
			if curSummary.WebURL != "" {
				action.IconButton(c, pal, action.IconSpec{
					Key: "pr-open-web-btn", Icon: icons.ExternalLink, Label: m.PrOpenExternal(), Tooltip: m.PrOpenExternal(),
					Size: 26, IconSize: 13, Radius: pal.RBtn, ShrinkZero: true,
					OnClick: func() { p.openURL(curSummary.WebURL) },
				})
			}
			action.IconButton(c, pal, action.IconSpec{
				Key: "pr-review-agent-btn", Icon: icons.Bot, Label: m.PrReviewWithAgent(), Tooltip: m.PrReviewWithAgent(),
				Size: 26, IconSize: 13, Radius: pal.RBtn, ShrinkZero: true,
				OnClick: func() { p.handoffPRToAgent(c, m, curSummary, detail, true) },
			})
		})

		if errText != "" {
			ui.Row(c.Key("pr-detail-err-"+key)).Shrink(0).FillWidth().
				Margin(theme.Space4, theme.Space16, theme.Space8, theme.Space16).
				Padding(theme.Space8, theme.Space12).Gap(theme.Space8).AlignItems(ui.Center).
				Radius(pal.RBtn).Border(1, pal.Line).Children(func() {
				ui.Text(c, errText).FontSize(theme.FontCaption).TextColor(pal.Danger).Grow(1).MinWidth(0).LineHeight(1.4)
				action.Button(c, pal, action.ButtonSpec{
					Key: "pr-detail-retry-" + key, Label: m.CommonRetry(), Tone: action.ToneOutline, Size: action.SizeXS,
					OnClick: func() {
						p.loadPRDetailAsync(curSummary, true)
						c.Invalidate()
					},
				})
			})
		}

		if activeTab == "code" {
			if detail != nil {
				p.buildPRDiffSection(c, pal, m, key, detail.Diff, paneWidth, reduced)
			} else {
				ui.Box(c).Grow(1).FillWidth().Center().Children(func() {
					txt := m.PrNoDiff()
					if loading {
						txt = m.PrRefreshing()
					}
					ui.Text(c, txt).FontSize(theme.FontSmall).TextColor(pal.InkFaint)
				})
			}
		} else {
			p.buildSummaryView(c, pal, m, key, curSummary, detail, loading, reduced)
		}

		p.buildReviewComposerBar(c, pal, m, curSummary)
	})
}

type activityEntry struct {
	key, kind, author, avatarURL, reviewState, sha, body string
	at                                                   time.Time
}

func commentEntryKey(cm forge.PRComment, idx int) string {
	if cm.ID != "" {
		return "c-" + cm.ID
	}
	return fmt.Sprintf("c-%d", idx)
}

func buildActivityEntries(m locales.Messages, pr forge.PRSummary, detail *forge.PRDetail) []activityEntry {
	var out []activityEntry
	if pr.Author != "" && !pr.CreatedAt.IsZero() {
		out = append(out, activityEntry{key: "opened", kind: "opened", author: pr.Author, at: pr.CreatedAt, body: m.PrActivityOpened(pr.Author)})
	}
	if detail != nil {
		for i, cm := range detail.Commits {
			out = append(out, activityEntry{
				key: fmt.Sprintf("k-%d", i), kind: "commit", author: cm.Author, sha: cm.SHA, body: cm.Headline, at: cm.CreatedAt,
			})
		}
		for i, cm := range detail.Comments {
			if cm.Kind == "system" {
				continue
			}
			out = append(out, activityEntry{
				key: commentEntryKey(cm, i), kind: "comment", author: cm.Author, avatarURL: cm.AuthorAvatar,
				reviewState: cm.ReviewState, body: cm.Body, at: cm.CreatedAt,
			})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].at.IsZero() || out[j].at.IsZero() {
			return false
		}
		return out[i].at.Before(out[j].at)
	})
	return out
}

func (p *Plugin) buildActivityList(c *ui.Context, pal theme.Palette, m locales.Messages, prKey, baseURL string, entries []activityEntry, now time.Time, reduced bool) {
	ui.Column(c).FillWidth().Gap(theme.Space6).Children(func() {
		for _, ent := range entries {
			e := ent
			rel := ""
			if !e.at.IsZero() {
				rel = kit.SessionAgeFor(m, e.at, now)
			}
			if e.kind == "opened" || e.kind == "commit" {
				ic, icCol := icons.GitCommit, pal.InkFaint
				if e.kind == "opened" {
					ic, icCol = icons.GitPullRequest, pal.Ok
				}
				ui.Row(c.Key("pr-ev-"+prKey+"-"+e.key)).FillWidth().Padding(theme.Space4, theme.Space12).
					Gap(theme.Space10).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, ic).Size(13, 13).TextColor(icCol).Shrink(0)
					ui.Text(c, e.body).FontSize(theme.FontSmall).TextColor(pal.InkMuted).SingleLine().Grow(1).MinWidth(0)
					if e.kind == "commit" && e.author != "" {
						ui.Text(c, e.author).FontSize(theme.FontCaption).TextColor(pal.InkFaint).SingleLine().Shrink(0)
					}
					if e.sha != "" {
						ui.Text(c, e.sha).Font("monospace").FontSize(theme.FontCaption).TextColor(pal.InkFaint).SingleLine().Shrink(0)
					}
					if rel != "" {
						ui.Text(c, rel).FontSize(theme.FontCaption).TextColor(pal.InkFaint).SingleLine().Shrink(0)
					}
				})
				continue
			}

			// 评论/审查：对齐旧版 framed Disclosure（透明底 + 1px LineSoft 细边圆角框）
			hasBody := strings.TrimSpace(e.body) != ""
			isOpen := p.activityItemExp[e.key] && hasBody
			ui.Column(c.Key("pr-cmt-"+prKey+"-"+e.key)).FillWidth().Radius(pal.RBtn).Border(1, pal.LineSoft).Clip().Children(func() {
				hd := ui.ButtonBase(c.Key("pr-cmt-hd-"+prKey+"-"+e.key)).FillWidth().
					Padding(theme.Space8, theme.Space12).Cursor(ui.CursorPointer).Expanded(isOpen).Label(e.author)
				chevCol := pal.InkFaint
				if hd.Hovered() {
					chevCol = pal.InkMuted
				}
				hd.Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
						chev := icons.Chevron
						if isOpen {
							chev = icons.ChevronDown
						}
						ui.Icon(c, chev).Size(12, 12).TextColor(chevCol).Shrink(0)
						p.buildAvatar(c, pal, e.author, e.avatarURL, baseURL, 18)
						ui.Text(c, e.author).FontSize(theme.FontSmall).TextColor(pal.Ink).SingleLine().Shrink(0)
						if e.reviewState != "" {
							ui.Text(c, prVerdictLabel(m, e.reviewState)).FontSize(theme.FontCaption).TextColor(pal.InkFaint).SingleLine().Shrink(0)
						}
						if !isOpen {
							preview := firstBodyLine(e.body)
							if preview == "" {
								preview = m.PrActivityNoText()
							}
							ui.Text(c, preview).FontSize(theme.FontCaption).TextColor(pal.InkFaint).SingleLine().Grow(1).MinWidth(0)
						} else {
							ui.Spacer(c)
						}
						if rel != "" {
							ui.Text(c, rel).FontSize(theme.FontCaption).TextColor(pal.InkFaint).SingleLine().Shrink(0)
						}
					})
				})
				hd.OnClick(func() {
					if hasBody {
						p.activityItemExp[e.key] = !p.activityItemExp[e.key]
						c.Invalidate()
					}
				})
				display.CollapsibleBlock(c, "pr-cmt-body-"+prKey+"-"+e.key, isOpen, reduced, func() {
					ui.Box(c).FillWidth().Padding(0, theme.Space12, theme.Space12, theme.Space12).Children(func() {
						p.buildPRMarkdown(c, pal, "pr-cmt-md-"+prKey+"-"+e.key, e.body)
					})
				})
			})
		}
	})
}

func hasFailedChecks(checks []forge.CheckItem) bool {
	for _, ch := range checks {
		if ch.Conclusion == forge.CheckFailure {
			return true
		}
	}
	return false
}

func firstBodyLine(body string) string {
	for _, line := range strings.Split(body, "\n") {
		cleaned := strings.TrimSpace(strings.TrimLeft(line, "#>-* \t"))
		if cleaned != "" {
			return cleaned
		}
	}
	return strings.TrimSpace(body)
}

func prVerdictLabel(m locales.Messages, st string) string {
	switch strings.ToUpper(st) {
	case "APPROVED":
		return m.PrVerdictApproved()
	case "CHANGES_REQUESTED":
		return m.PrActionRequestChanges()
	case "REQUESTED":
		return m.PrVerdictRequested()
	case "DISMISSED":
		return m.PrVerdictDismissed()
	default:
		return m.PrVerdictCommented()
	}
}

func prVerdictColor(pal theme.Palette, st string) ui.Color {
	switch strings.ToUpper(st) {
	case "APPROVED":
		return pal.Ok
	case "CHANGES_REQUESTED":
		return pal.Danger
	default:
		return pal.InkFaint
	}
}

// buildSubtlePillButton 渲染详情顶栏摘要/代码切换按钮。
func buildSubtlePillButton(c *ui.Context, pal theme.Palette, key, label string, active bool, onClick func()) {
	btn := ui.ButtonBase(c.Key(key)).Height(26).Padding(0, theme.Space10).Radius(pal.RBtn).
		Center().Cursor(ui.CursorPointer).Shrink(0).Label(label)
	bg, fg := ui.Transparent, pal.InkMuted
	if active {
		bg, fg = pal.CardHover, pal.Ink
	} else if btn.Pressed() {
		bg, fg = pal.Elevated, pal.Ink
	} else if btn.Hovered() {
		bg, fg = pal.CardHover, pal.Ink
	}
	pal.Hover(btn.Background(bg))
	btn.Children(func() {
		ui.Text(c, label).FontSize(theme.FontSmall).FontWeight(theme.WeightRegular).TextColor(fg).SingleLine()
	})
	if onClick != nil {
		btn.OnClick(onClick)
	}
}
