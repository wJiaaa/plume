// page.go 实现 RailPageContributor：独立页「拉取请求」入口与角标、主舞台详情壳层编排、共享头像与状态映射。
// 左侧拉取请求列表已通过 RailPageSidebarContributor（page_list.go）接管宿主左侧主侧边栏主体区，避免出现双侧边栏。
package pullrequests

import (
	"bytes"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/vcs/pullrequests"
	"plume/internal/plugin/builtin/vcs/pullrequests/forge"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// RailPages 向活动栏注册「拉取请求」页面入口，并上报「等你审查」待处理角标计数。
func (p *Plugin) RailPages(m locales.Messages) []stateplugins.RailPageSpec {
	if !p.enabled.Load() {
		p.pageVisible.Store(false)
		return nil
	}
	p.syncPageVisibleFromUI()
	badge := 0
	if svc := p.Service(); svc != nil {
		badge = svc.Snapshot().WaitingReviewCount()
	}
	return []stateplugins.RailPageSpec{{
		ID:         domain.RailPageID,
		Title:      m.PrPageTitle(),
		Tooltip:    m.PrPageTitle(),
		Icon:       icons.GitPullRequestArrow,
		BadgeCount: badge,
		Order:      railPageOrder,
	}}
}

// BuildRailPage 渲染「拉取请求」独立主舞台（详情区或未连接账号引导）；
// PR 列表与筛选/搜索由 BuildRailPageSidebar 渲染在宿主左侧主侧边栏中。
func (p *Plugin) BuildRailPage(pal theme.Palette, m locales.Messages, pageID string, width, _ float32) {
	if !p.enabled.Load() || pageID != domain.RailPageID {
		return
	}
	p.ensureSignals()
	revFn := func() [2]uint64 {
		var pv uint64
		if p.app != nil {
			pv = p.app.Signals.Watch(kit.DomainPlugins)
		}
		return [2]uint64{p.pageRev.Get(), pv}
	}

	ui.Row().Key("pr-page").Style(
		s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0), s.Background(pal.Shell),
	).Children(func() {
		ui.DynamicOn(revFn, func([2]uint64) {
			svc := p.Service()
			if svc == nil {
				return
			}
			p.inBuild = true
			defer func() { p.inBuild = false }()

			p.observePageVisibilityAndFocus()
			accounts, snap := svc.Store().List(), svc.Snapshot()
			if len(accounts) == 0 {
				p.buildSignedOutStagePane(pal, m)
				return
			}
			grouped := domain.FilterAndGroup(snap.Items, domain.FilterOptions{AccountID: p.filterAccount, Query: p.filterQuery})
			visibleGrouped := filterGroupedByTab(grouped, p.listFilter)
			var selectedPR *forge.PRSummary
			if p.selectedKey != "" {
				for i := range snap.Items {
					if snap.Items[i].Key() == p.selectedKey {
						cp := snap.Items[i]
						selectedPR = &cp
						break
					}
				}
			}
			if selectedPR == nil {
				if first, ok := firstVisiblePR(visibleGrouped); ok {
					p.selectPR(first, false)
					cp := first
					selectedPR = &cp
				}
			}
			if selectedPR != nil {
				p.buildDetailPane(pal, m, *selectedPR, max(float32(320), width))
			} else {
				p.buildEmptyDetailPane(pal, m)
			}
		})
	})
	ui.DynamicOn(p.pageRev.Get, func(uint64) {
		p.inBuild = true
		defer func() { p.inBuild = false }()
		p.buildReviewConfirmDialog(pal, m)
	})
}

func (p *Plugin) buildSignedOutStagePane(pal theme.Palette, m locales.Messages) {
	ui.Column().Key("pr-stage-signed-out").Style(
		s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Background(pal.Shell),
		s.Padding(theme.Space24), s.Gap(theme.Space12), s.Align(s.Center), s.Justify(s.Center),
	).Children(func() {
		ui.Icon(icons.GitPullRequestArrow).Style(s.Width(24), s.Height(24), s.TextColor(pal.InkFaint))
		ui.Text(m.PrEmptyNoAccountsTitle()).Style(s.FontSize(theme.FontTitle), s.FontWeight(theme.WeightMedium), s.TextColor(pal.Ink), s.TextAlign(s.Center))
		ui.Text(m.PrHostsSupported()).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.InkFaint), s.TextAlign(s.Center))
		action.Button(pal, action.ButtonSpec{
			Key: "pr-stage-open-hosting-settings", Label: m.PrEmptyAddAccount(), Icon: icons.UserPlus,
			Tone: action.ToneOutline, Size: action.SizeMD, OnClick: func() { p.openHostingSettings() },
		})
	})
}

func (p *Plugin) selectPR(pr forge.PRSummary, _ bool) {
	key := pr.Key()
	changed := p.selectedKey != key
	p.selectedKey = key
	if changed {
		p.detailScroll, p.codeScroll, p.detailOpenedKey = nil, nil, ""
		p.summaryOpen, p.checksOpen, p.activityOpen = true, false, false
		clear(p.activityItemExp)
	}
	p.loadPRDetailAsync(pr, false)
	p.bumpPage()
}

// HasRailPageOverlay 报告拉取请求主舞台页内当前是否有确认弹窗，供宿主 Escape 快捷键优先交由页内浮层消费。
func (p *Plugin) HasRailPageOverlay() bool { return p != nil && p.pendingConfirm != nil }

func (p *Plugin) openHostingSettings() {
	if p.app == nil {
		return
	}
	p.app.Settings.SettingsOpen, p.app.Settings.SettingsSection, p.app.Settings.SettingsScroll = true, state.SecHosting, nil
	p.syncPageVisibleFromUI()
	p.app.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
	p.requestRepaint()
}

// buildSubtlePillButton 渲染详情顶栏摘要/代码切换按钮。
func buildSubtlePillButton(pal theme.Palette, key, label string, active bool, onClick func()) {
	bg, fg := s.Transparent, pal.InkMuted
	if active {
		bg, fg = pal.CardHover, pal.Ink
	}
	btn := ui.ButtonBase().Key(key).Group().Style(
		s.Height(26), s.Padding(0, theme.Space10), s.Radius(pal.RBtn), s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(s.CursorPointer), s.NoShrink(true), s.Background(bg), s.Hover(s.Background(pal.CardHover)), s.Pressed(s.Background(pal.Elevated)),
	).Label(label)
	pal.Hover(btn)
	btn.Children(func() {
		ui.Text(label).Style(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightRegular), s.TextColor(fg), s.GroupHover(s.TextColor(pal.Ink)), s.SingleLine(true))
	})
	if onClick != nil {
		btn.OnClick(onClick)
	}
}

func (p *Plugin) buildAvatar(pal theme.Palette, name, avatarURL, baseURL string, size float32) {
	if bmp := p.cachedAvatarBitmap(avatarURL, baseURL); bmp != nil {
		ui.Box().Style(s.Width(size), s.Height(size), s.Radius(size/2), s.Background(pal.Card), s.Overflow(s.Clip), s.NoShrink(true)).Children(func() {
			ui.Image(bmp).Fit(ui.Cover).Style(s.Width(s.Fill), s.Height(s.Fill))
		})
		return
	}
	buildInitialAvatar(pal, name, size)
}

func (p *Plugin) cachedAvatarBitmap(avatarURL, baseURL string) *ui.Bitmap {
	u := strings.TrimSpace(avatarURL)
	if u == "" || p.app == nil || p.app.RT == nil || !p.app.RT.HasDispatch() {
		return nil
	}
	cacheKey := strings.TrimSpace(baseURL) + "\x00" + u
	if bmp, ok := p.avatarBitmaps[cacheKey]; ok {
		return bmp
	}
	if p.avatarAsked[cacheKey] {
		return nil
	}
	p.avatarAsked[cacheKey] = true
	svc := p.Service()
	if svc == nil {
		return nil
	}
	go func() {
		raw, ok := svc.FetchAvatarCached(p.activeCtx(), u, baseURL)
		if !ok || len(raw) == 0 {
			return
		}
		img, _, err := image.Decode(bytes.NewReader(raw))
		if err != nil {
			return
		}
		bmp := ui.NewBitmap(img)
		p.dispatchUI(func() { p.avatarBitmaps[cacheKey] = bmp; p.requestRepaint() })
	}()
	return nil
}

func buildInitialAvatar(pal theme.Palette, name string, size float32) {
	initial := "?"
	if trimmed := strings.TrimSpace(name); trimmed != "" {
		r, _ := utf8.DecodeRuneInString(trimmed)
		initial = strings.ToUpper(string(r))
	}
	ui.Box().Style(s.Width(size), s.Height(size), s.Radius(size/2), s.Background(pal.Card), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
		ui.Text(initial).Style(s.FontSize(max(float32(9), size*0.54)), s.FontWeight(theme.WeightMedium), s.TextColor(pal.InkFaint), s.SingleLine(true))
	})
}

func prStatusIconAndColor(pal theme.Palette, item forge.PRSummary) (*ui.SVG, s.Color) {
	switch strings.ToUpper(item.State) {
	case "MERGED":
		return icons.GitMerge, pal.Violet
	case "CLOSED":
		return icons.GitPullRequestClosed, pal.Danger
	default:
		if item.Draft {
			return icons.GitPullRequestDraft, pal.InkFaint
		}
		return icons.GitPullRequest, pal.Ok
	}
}
func prCheckDotColor(pal theme.Palette, st forge.CheckState) s.Color {
	switch st {
	case forge.CheckSuccess:
		return pal.Ok
	case forge.CheckFailure:
		return pal.Danger
	default:
		return pal.InkFaint
	}
}
func prVerdictColor(pal theme.Palette, st string) s.Color {
	switch strings.ToUpper(st) {
	case "APPROVED":
		return pal.Ok
	case "CHANGES_REQUESTED":
		return pal.Danger
	default:
		return pal.InkFaint
	}
}

func (p *Plugin) buildSidebarPRRow(pal theme.Palette, m locales.Messages, kp string, group forge.PRGroup, item forge.PRSummary, selected, unreadDot, reduced bool) {
	key, now := item.Key(), p.now()
	exp, hasHL := p.highlightUntil[key]
	if hasHL && !now.Before(exp) {
		delete(p.highlightUntil, key)
		hasHL = false
	} else if hasHL {
		ui.OnCleanup(ui.Current().After(exp.Sub(now), func() { p.bumpPage() }))
	}
	rowKey, hoveredSig := fmt.Sprintf("%spr-row-%s-%s", kp, group, key), ui.NewSignal(false)
	var shell ui.Element
	reveal := func() bool { return hoveredSig.Get() || (shell.Valid() && shell.FocusWithin()) }
	bg, hoverBg := s.Transparent, pal.CardHover
	switch {
	case selected:
		bg, hoverBg = pal.Ink.Alpha(theme.Lerp(0.06, 0.11, pal.DarkMix)), pal.Ink.Alpha(theme.Lerp(0.085, 0.14, pal.DarkMix))
	case hasHL:
		bg = pal.Accent.Alpha(theme.Lerp(0.10, 0.16, pal.DarkMix))
	}
	shell = ui.Box().Key(rowKey).Ref(&shell).Style(
		s.Width(s.Fill), s.Radius(pal.RBtn), s.Background(bg), s.Hover(s.Background(hoverBg)), s.Pressed(s.Background(pal.Elevated)),
	).OnHover(hoveredSig.Set)
	pal.Hover(shell)
	stIcon, stColor := prStatusIconAndColor(pal, item)
	relTime := ""
	if !item.UpdatedAt.IsZero() {
		relTime = kit.SessionAgeFor(m, item.UpdatedAt, now)
	}
	subRepo := fmt.Sprintf("%s #%d", item.RepoFullName, item.Number)
	tip := fmt.Sprintf("%s\n%s", subRepo, item.Title)
	if item.Author != "" {
		tip += "\n" + item.Author
	}
	if item.HeadBranch != "" {
		tip += " · " + item.HeadBranch
	}
	shell.Children(func() {
		mainBtn := ui.ButtonBase().Key(rowKey+"-btn").Style(
			s.Width(s.Fill), s.Radius(pal.RBtn), s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				if reveal() && item.WebURL != "" {
					return s.Padding(6, 34, 6, 10)
				}
				return s.Padding(6, 8, 6, 10)
			}),
		).Label(fmt.Sprintf("%s %s", subRepo, item.Title))
		theme.ApplyPressMotion(mainBtn, reduced)
		theme.AttachTooltip(mainBtn, tip, theme.TooltipRight)
		mainBtn.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Icon(stIcon).Style(s.Width(14), s.Height(14), s.TextColor(stColor), s.NoShrink(true))
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(5)).Children(func() {
						weight := theme.WeightRegular
						if selected {
							weight = theme.WeightMedium
						}
						ui.Text(item.Title).Style(s.FontSize(13), s.FontWeight(weight), s.TextColor(pal.Ink), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
						ui.Show(func() bool { return !reveal() }, func() {
							if unreadDot && hasHL {
								ui.Box().Style(s.Width(5), s.Height(5), s.Radius(2.5), s.Background(pal.Accent), s.NoShrink(true))
							}
							if relTime != "" {
								ui.Text(relTime).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(pal.InkFaint), s.SingleLine(true), s.NoShrink(true))
							}
						})
					})
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(5)).Children(func() {
						p.buildAvatar(pal, item.Author, item.AuthorAvatar, item.BaseURL, 13)
						ui.Text(subRepo).Style(s.FontSize(11.5), s.TextColor(pal.InkMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
						ui.Show(func() bool { return !reveal() }, func() {
							if item.Checks != forge.CheckNone {
								ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(prCheckDotColor(pal, item.Checks)), s.NoShrink(true))
							}
							switch strings.ToUpper(item.ReviewState) {
							case "APPROVED":
								ui.Icon(icons.Check).Style(s.Width(11), s.Height(11), s.TextColor(pal.Ok), s.NoShrink(true))
							case "CHANGES_REQUESTED":
								ui.Icon(icons.TriangleAlert).Style(s.Width(11), s.Height(11), s.TextColor(pal.Danger), s.NoShrink(true))
							}
							if item.Additions > 0 || item.Deletions > 0 {
								display.DiffStat(pal, item.Additions, item.Deletions, 11, 3, false, false)
							}
						})
					})
				})
			})
		})
		prCopy := item
		mainBtn.OnClick(func() {
			p.selectPR(prCopy, true)
			if kp != "" && p.app != nil {
				p.app.SidebarOpen = false
			}
		})
		if item.WebURL != "" {
			url := item.WebURL
			ui.Show(reveal, func() {
				pal.Motion(
					ui.Row().Key(rowKey+"-hover-actions").Style(s.Position(s.Absolute), s.Right(6), s.Top(0), s.Bottom(0), s.Align(s.Center), s.Gap(2)),
					anim.HoverRevealTransition(),
				).Children(func() {
					kit.SidebarSmallIconButton(rowKey+"-ext", m.PrOpenExternal(), m.PrOpenExternal(), icons.ExternalLink, false, pal, func() { p.openURL(url) }, nil)
				})
			})
		}
	})
}

func filterGroupedByTab(g domain.GroupedPRs, tab string) domain.GroupedPRs {
	switch tab {
	case "reviewing":
		return domain.GroupedPRs{WaitingReview: g.WaitingReview}
	case "authored":
		return domain.GroupedPRs{Authored: g.Authored}
	default:
		return g
	}
}
func firstVisiblePR(g domain.GroupedPRs) (forge.PRSummary, bool) {
	if len(g.WaitingReview) > 0 {
		return g.WaitingReview[0], true
	}
	if len(g.Authored) > 0 {
		return g.Authored[0], true
	}
	if len(g.Reviewed) > 0 {
		return g.Reviewed[0], true
	}
	return forge.PRSummary{}, false
}
