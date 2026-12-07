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
func (p *Plugin) BuildRailPage(c *ui.Context, pal theme.Palette, m locales.Messages, pageID string, width, _ float32) {
	if c == nil || !p.enabled.Load() || pageID != domain.RailPageID {
		return
	}
	svc := p.Service()
	if svc == nil {
		return
	}
	p.observePageVisibilityAndFocus()

	accounts := svc.Store().List()
	snap := svc.Snapshot()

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
	if selectedPR == nil && len(accounts) > 0 {
		if first, ok := firstVisiblePR(visibleGrouped); ok {
			p.selectPR(c, first, false)
			cp := first
			selectedPR = &cp
		}
	}

	detailW := width
	if detailW < 320 {
		detailW = 320
	}

	root := ui.Row(c.Key("pr-page")).Fill().MinWidth(0).MinHeight(0).Background(pal.Shell)
	root.Children(func() {
		if len(accounts) == 0 {
			p.buildSignedOutStagePane(c, pal, m)
			return
		}
		if selectedPR != nil {
			p.buildDetailPane(c, pal, m, *selectedPR, detailW)
		} else {
			p.buildEmptyDetailPane(c, pal, m)
		}
	})
	p.buildReviewConfirmDialog(c, pal, m)
}

func (p *Plugin) buildSignedOutStagePane(c *ui.Context, pal theme.Palette, m locales.Messages) {
	ui.Column(c.Key("pr-stage-signed-out")).Grow(1).MinWidth(0).FillHeight().Background(pal.Shell).
		Padding(theme.Space24).Gap(theme.Space12).Center().Children(func() {
		ui.Icon(c, icons.GitPullRequestArrow).Size(24, 24).TextColor(pal.InkFaint)
		ui.Text(c, m.PrEmptyNoAccountsTitle()).FontSize(theme.FontTitle).FontWeight(theme.WeightMedium).
			TextColor(pal.Ink).TextAlign(ui.Center)
		ui.Text(c, m.PrHostsSupported()).FontSize(theme.FontCaption).TextColor(pal.InkFaint).TextAlign(ui.Center)
		action.Button(c, pal, action.ButtonSpec{
			Key: "pr-stage-open-hosting-settings", Label: m.PrEmptyAddAccount(), Icon: icons.UserPlus,
			Tone: action.ToneOutline, Size: action.SizeMD, OnClick: func() { p.openHostingSettings(c) },
		})
	})
}

func (p *Plugin) selectPR(c *ui.Context, pr forge.PRSummary, _ bool) {
	key := pr.Key()
	changed := p.selectedKey != key
	p.selectedKey = key
	if changed {
		p.detailScroll = ui.ScrollState{}
		p.codeScroll = ui.ScrollState{}
		p.detailOpenedKey = ""
		p.summaryOpen = true
		p.checksOpen = false
		p.activityOpen = false
		clear(p.activityItemExp)
	}
	p.loadPRDetailAsync(pr, false)
	if c != nil {
		c.Invalidate()
	}
}

// HasRailPageOverlay 报告拉取请求主舞台页内当前是否有确认弹窗，
// 供宿主 Escape 快捷键优先交由页内浮层消费而非直接退出独立页。
func (p *Plugin) HasRailPageOverlay() bool {
	if p == nil {
		return false
	}
	return p.pendingConfirm != nil
}

func (p *Plugin) openHostingSettings(c *ui.Context) {
	if p.app == nil {
		return
	}
	p.app.Settings.SettingsOpen = true
	p.app.Settings.SettingsSection = state.SecHosting
	p.app.Settings.SettingsScroll = ui.ScrollState{}
	p.syncPageVisibleFromUI()
	if c != nil {
		c.Invalidate()
	}
	p.requestRepaint()
}

func (p *Plugin) buildAvatar(c *ui.Context, pal theme.Palette, name, avatarURL, baseURL string, size float32) {
	if bmp := p.cachedAvatarBitmap(avatarURL, baseURL); bmp != nil {
		ui.Box(c).Size(size, size).Radius(size / 2).Background(pal.Card).Clip().Shrink(0).Children(func() {
			ui.Image(c, bmp).Fill().Fit(ui.Cover)
		})
		return
	}
	buildInitialAvatar(c, pal, name, size)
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
		p.dispatchUI(func() {
			p.avatarBitmaps[cacheKey] = bmp
			p.requestRepaint()
		})
	}()
	return nil
}

func buildInitialAvatar(c *ui.Context, pal theme.Palette, name string, size float32) {
	initial := "?"
	if trimmed := strings.TrimSpace(name); trimmed != "" {
		r, _ := utf8.DecodeRuneInString(trimmed)
		initial = strings.ToUpper(string(r))
	}
	ui.Box(c).Size(size, size).Radius(size / 2).Background(pal.Card).Center().Shrink(0).Children(func() {
		ui.Text(c, initial).FontSize(max(float32(9), size*0.54)).FontWeight(theme.WeightMedium).TextColor(pal.InkFaint).SingleLine()
	})
}

func prStatusIconAndColor(pal theme.Palette, item forge.PRSummary) (*ui.SVG, ui.Color) {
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

func prCheckDotColor(pal theme.Palette, st forge.CheckState) ui.Color {
	switch st {
	case forge.CheckSuccess:
		return pal.Ok
	case forge.CheckFailure:
		return pal.Danger
	default:
		return pal.InkFaint
	}
}

func (p *Plugin) buildSidebarPRRow(
	c *ui.Context, pal theme.Palette, m locales.Messages, kp string,
	group forge.PRGroup, item forge.PRSummary, selected, unreadDot, reduced bool,
) {
	key, now := item.Key(), p.now()
	exp, hasHL := p.highlightUntil[key]
	if hasHL && !now.Before(exp) {
		delete(p.highlightUntil, key)
		hasHL = false
	} else if hasHL {
		c.After(exp.Sub(now))
	}

	rowKey := fmt.Sprintf("%spr-row-%s-%s", kp, group, key)
	shell := ui.Box(c.Key(rowKey)).FillWidth().Radius(pal.RBtn)
	hovered := shell.Hovered()
	reveal := hovered || shell.FocusWithin()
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

	pressed := false
	shell.Children(func() {
		rightPad := float32(8)
		if reveal && item.WebURL != "" {
			rightPad = 34
		}
		mainBtn := ui.ButtonBase(c.Key(rowKey+"-btn")).FillWidth().Padding(6, rightPad, 6, 10).Radius(pal.RBtn).
			Cursor(ui.CursorPointer).Label(fmt.Sprintf("%s %s", subRepo, item.Title))
		pressed = mainBtn.Pressed()
		theme.ApplyPressMotion(mainBtn, pressed, reduced)
		theme.AttachTooltip(c, mainBtn, tip, theme.TooltipRight)
		mainBtn.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Icon(c, stIcon).Size(14, 14).TextColor(stColor).Shrink(0)
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Children(func() {
						weight := theme.WeightRegular
						if selected {
							weight = theme.WeightMedium
						}
						ui.Text(c, item.Title).FontSize(13).FontWeight(weight).TextColor(pal.Ink).SingleLine().Grow(1).MinWidth(0)
						if !reveal && unreadDot && hasHL {
							ui.Box(c).Size(5, 5).Radius(2.5).Background(pal.Accent).Shrink(0)
						}
						if !reveal && relTime != "" {
							ui.Text(c, relTime).FontSize(11).FontFeatures("tnum").TextColor(pal.InkFaint).SingleLine().Shrink(0)
						}
					})
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Children(func() {
						p.buildAvatar(c, pal, item.Author, item.AuthorAvatar, item.BaseURL, 13)
						ui.Text(c, subRepo).FontSize(11.5).TextColor(pal.InkMuted).SingleLine().Grow(1).MinWidth(0)
						if !reveal {
							if item.Checks != forge.CheckNone {
								ui.Box(c).Size(6, 6).Radius(3).Background(prCheckDotColor(pal, item.Checks)).Shrink(0)
							}
							switch strings.ToUpper(item.ReviewState) {
							case "APPROVED":
								ui.Icon(c, icons.Check).Size(11, 11).TextColor(pal.Ok).Shrink(0)
							case "CHANGES_REQUESTED":
								ui.Icon(c, icons.TriangleAlert).Size(11, 11).TextColor(pal.Danger).Shrink(0)
							}
							if item.Additions > 0 || item.Deletions > 0 {
								display.DiffStat(c, pal, item.Additions, item.Deletions, 11, 3, false, false)
							}
						}
					})
				})
			})
		})
		prCopy := item
		mainBtn.OnClick(func() {
			p.selectPR(c, prCopy, true)
			if kp != "" && p.app != nil {
				p.app.SidebarOpen = false
			}
		})
		if reveal && item.WebURL != "" {
			url := item.WebURL
			pal.Motion(
				ui.Row(c.Key(rowKey+"-hover-actions")).Absolute().Right(6).Top(0).Bottom(0).AlignItems(ui.Center).Gap(2),
				anim.HoverRevealTransition(),
			).Children(func() {
				kit.SidebarSmallIconButton(c, rowKey+"-ext", m.PrOpenExternal(), m.PrOpenExternal(), icons.ExternalLink, false, pal, func() {
					p.openURL(url)
				}, nil)
			})
		}
	})

	bg := ui.Transparent
	switch {
	case pressed:
		bg = pal.Elevated
	case selected && hovered:
		bg = pal.Ink.Alpha(theme.Lerp(0.085, 0.14, pal.DarkMix))
	case selected:
		bg = pal.Ink.Alpha(theme.Lerp(0.06, 0.11, pal.DarkMix))
	case hovered:
		bg = pal.CardHover
	case hasHL:
		bg = pal.Accent.Alpha(theme.Lerp(0.10, 0.16, pal.DarkMix))
	}
	pal.Hover(shell.Background(bg))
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
