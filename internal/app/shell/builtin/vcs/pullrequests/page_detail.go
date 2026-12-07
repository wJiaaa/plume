// page_detail.go 渲染拉取请求右侧详情壳层（44px 极简顶栏、摘要/代码切换、底部评审条接入）以及活动时间线组件。
package pullrequests

import (
	"fmt"
	"sort"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/plugin/builtin/vcs/pullrequests/forge"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (p *Plugin) buildEmptyDetailPane(pal theme.Palette, m locales.Messages) {
	ui.Column().Key("pr-detail-empty").Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Background(pal.Shell)).Children(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(44), s.NoShrink(true))
		ui.Box().Style(s.Grow(1), s.Width(s.Fill), s.Padding(theme.Space24), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Text(m.PrSelectHintTitle()).Style(s.FontSize(theme.FontSmall), s.TextColor(pal.InkFaint), s.TextAlign(s.Center))
		})
	})
}

func (p *Plugin) buildDetailPane(pal theme.Palette, m locales.Messages, pr forge.PRSummary, paneWidth float32, narrow bool) {
	reduced := pal.Reduced || (p.app != nil && p.app.ReduceMotion())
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

	ui.Column().Key("pr-detail-pane-"+key).Style(
		s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Background(pal.Shell),
	).Children(func() {
		// 1. 详情顶栏（44px，无底横线）：窄窗返回 + 展开占满标题 + 摘要/代码 Tab + 4 个紧凑图标钮
		ui.Row().Key("pr-detail-hdr-"+key).Style(
			s.NoShrink(true), s.Width(s.Fill), s.Height(44),
			s.Padding(0, theme.Space12), s.Gap(theme.Space4), s.Align(s.Center),
		).Children(func() {
			if narrow {
				action.IconButton(pal, action.IconSpec{
					Key: "pr-narrow-back", Icon: icons.ArrowLeft, Label: m.PrBack(), Tooltip: m.PrBack(),
					Size: 26, IconSize: 14, Radius: pal.RBtn, ShrinkZero: true,
					OnClick: func() {
						p.narrowInDetail = false
						p.bumpPage()
					},
				})
			}
			if p.expanded && !narrow {
				ui.Text(curSummary.Title).Style(
					s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium),
					s.TextColor(pal.Ink), s.SingleLine(true), s.Grow(1), s.MinWidth(0), s.Padding(0, theme.Space8, 0, 0),
				)
			}
			buildSubtlePillButton(pal, "pr-tab-summary", m.PrSectionSummary(), activeTab == "summary", func() {
				p.detailTab = "summary"
				p.bumpPage()
			})
			buildSubtlePillButton(pal, "pr-tab-code", m.PrTabCode(), activeTab == "code", func() {
				p.detailTab = "code"
				p.bumpPage()
			})
			if !p.expanded || narrow {
				ui.Spacer()
			}
			action.IconButton(pal, action.IconSpec{
				Key: "pr-detail-reload-btn", Icon: icons.RefreshCw, Label: m.PrReload(), Tooltip: m.PrReload(),
				Size: 26, IconSize: 13, Radius: pal.RBtn, Disabled: loading, ShrinkZero: true,
				OnClick: func() {
					p.loadPRDetailAsync(curSummary, true)
					p.bumpPage()
				},
			})
			if curSummary.WebURL != "" {
				action.IconButton(pal, action.IconSpec{
					Key: "pr-open-web-btn", Icon: icons.ExternalLink, Label: m.PrOpenExternal(), Tooltip: m.PrOpenExternal(),
					Size: 26, IconSize: 13, Radius: pal.RBtn, ShrinkZero: true,
					OnClick: func() { p.openURL(curSummary.WebURL) },
				})
			}
			action.IconButton(pal, action.IconSpec{
				Key: "pr-review-agent-btn", Icon: icons.Bot, Label: m.PrReviewWithAgent(), Tooltip: m.PrReviewWithAgent(),
				Size: 26, IconSize: 13, Radius: pal.RBtn, ShrinkZero: true,
				OnClick: func() { p.handoffPRToAgent(m, curSummary, detail, true) },
			})
			if !narrow {
				expIcon, expTip := icons.Maximize2, m.PrFillWidth()
				if p.expanded {
					expIcon, expTip = icons.Minimize2, m.PrShowList()
				}
				action.IconButton(pal, action.IconSpec{
					Key: "pr-expand-btn", Icon: expIcon, Label: expTip, Tooltip: expTip,
					Size: 26, IconSize: 13, Radius: pal.RBtn, ShrinkZero: true,
					OnClick: func() {
						p.expanded = !p.expanded
						p.bumpPage()
					},
				})
			}
		})

		if errText != "" {
			ui.Row().Key("pr-detail-err-"+key).Style(
				s.NoShrink(true), s.Width(s.Fill),
				s.Margin(theme.Space4, theme.Space16, theme.Space8, theme.Space16),
				s.Padding(theme.Space8, theme.Space12), s.Gap(theme.Space8), s.Align(s.Center),
				s.Radius(pal.RBtn), s.BorderWidth(1), s.BorderColor(pal.Line),
			).Children(func() {
				ui.Text(errText).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.Danger), s.Grow(1), s.MinWidth(0), s.LineHeight(1.4))
				action.Button(pal, action.ButtonSpec{
					Key: "pr-detail-retry-" + key, Label: m.CommonRetry(), Tone: action.ToneOutline, Size: action.SizeXS,
					OnClick: func() {
						p.loadPRDetailAsync(curSummary, true)
						p.bumpPage()
					},
				})
			})
		}

		if activeTab == "code" {
			if detail != nil {
				p.buildPRDiffSection(pal, m, key, detail.Diff, paneWidth, reduced)
			} else {
				ui.Box().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					txt := m.PrNoDiff()
					if loading {
						txt = m.PrRefreshing()
					}
					ui.Text(txt).Style(s.FontSize(theme.FontSmall), s.TextColor(pal.InkFaint))
				})
			}
		} else {
			p.buildSummaryView(pal, m, key, curSummary, detail, loading, reduced)
		}

		p.buildReviewComposerBar(pal, m, curSummary)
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

func (p *Plugin) buildActivityList(pal theme.Palette, m locales.Messages, prKey, baseURL string, entries []activityEntry, now time.Time, reduced bool) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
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
				ui.Row().Key("pr-ev-"+prKey+"-"+e.key).Style(
					s.Width(s.Fill), s.Padding(theme.Space4, theme.Space12), s.Gap(theme.Space10), s.Align(s.Center),
				).Children(func() {
					ui.Icon(ic).Style(s.Width(13), s.Height(13), s.TextColor(icCol), s.NoShrink(true))
					ui.Text(e.body).Style(s.FontSize(theme.FontSmall), s.TextColor(pal.InkMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
					if e.kind == "commit" && e.author != "" {
						ui.Text(e.author).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.InkFaint), s.SingleLine(true), s.NoShrink(true))
					}
					if e.sha != "" {
						ui.Text(e.sha).Style(s.Font("monospace"), s.FontSize(theme.FontCaption), s.TextColor(pal.InkFaint), s.SingleLine(true), s.NoShrink(true))
					}
					if rel != "" {
						ui.Text(rel).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.InkFaint), s.SingleLine(true), s.NoShrink(true))
					}
				})
				continue
			}

			// 评论/审查：对齐旧版 framed Disclosure（透明底 + 1px LineSoft 细边圆角框）
			hasBody := strings.TrimSpace(e.body) != ""
			isOpen := p.activityItemExp[e.key] && hasBody
			ui.Column().Key("pr-cmt-"+prKey+"-"+e.key).Style(
				s.Width(s.Fill), s.Radius(pal.RBtn), s.BorderWidth(1), s.BorderColor(pal.LineSoft), s.Overflow(s.Clip),
			).Children(func() {
				hd := ui.ButtonBase().Key("pr-cmt-hd-"+prKey+"-"+e.key).Group().Style(
					s.Width(s.Fill), s.Padding(theme.Space8, theme.Space12), s.Cursor(s.CursorPointer),
				).Expanded(isOpen).Label(e.author)
				hd.Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
						chev := icons.Chevron
						if isOpen {
							chev = icons.ChevronDown
						}
						ui.Icon(chev).Style(s.Width(12), s.Height(12), s.TextColor(pal.InkFaint), s.GroupHover(s.TextColor(pal.InkMuted)), s.NoShrink(true))
						p.buildAvatar(pal, e.author, e.avatarURL, baseURL, 18)
						ui.Text(e.author).Style(s.FontSize(theme.FontSmall), s.TextColor(pal.Ink), s.SingleLine(true), s.NoShrink(true))
						if e.reviewState != "" {
							ui.Text(prVerdictLabel(m, e.reviewState)).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.InkFaint), s.SingleLine(true), s.NoShrink(true))
						}
						if !isOpen {
							preview := firstBodyLine(e.body)
							if preview == "" {
								preview = m.PrActivityNoText()
							}
							ui.Text(preview).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.InkFaint), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
						} else {
							ui.Spacer()
						}
						if rel != "" {
							ui.Text(rel).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.InkFaint), s.SingleLine(true), s.NoShrink(true))
						}
					})
				})
				hd.OnClick(func() {
					if hasBody {
						p.activityItemExp[e.key] = !p.activityItemExp[e.key]
						p.bumpPage()
					}
				})
				display.CollapsibleBlock("pr-cmt-body-"+prKey+"-"+e.key, isOpen, reduced, func() {
					ui.Box().Style(s.Width(s.Fill), s.Padding(0, theme.Space12, theme.Space12, theme.Space12)).Children(func() {
						p.buildPRMarkdown(pal, "pr-cmt-md-"+prKey+"-"+e.key, e.body)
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
