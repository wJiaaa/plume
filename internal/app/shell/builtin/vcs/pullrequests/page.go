// page.go 实现 RailPageContributor：活动栏「拉取请求」入口与角标、纯平双栏布局（默认 300px 可调/双击复位、支持展开占满）、共享头像与状态映射。
package pullrequests

import (
	"bytes"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/vcs/pullrequests"
	"plume/internal/plugin/builtin/vcs/pullrequests/forge"
	"plume/internal/ui/atoms/layout"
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

// BuildRailPage 渲染活动栏「拉取请求」主舞台页：对齐旧版 Electron 双栏纯平结构、展开占满与窄窗切换。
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
	narrow := width > 0 && width < narrowBreakWidth

	listW := p.listWidth
	if listW < minListPaneWidth || listW > maxListPaneWidth {
		listW = defaultListPaneWidth
		p.listWidth = listW
	}
	curW := listW
	if width > 0 && curW > width-340 {
		curW = max(minListPaneWidth, width-340)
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
	if selectedPR == nil && !narrow && len(accounts) > 0 {
		if first, ok := firstVisiblePR(visibleGrouped); ok {
			p.selectPR(c, first, false)
			cp := first
			selectedPR = &cp
		}
	}

	root := ui.Row(c.Key("pr-page")).Fill().MinWidth(0).MinHeight(0).Background(pal.Shell)
	root.Children(func() {
		if narrow {
			if p.narrowInDetail && selectedPR != nil {
				p.buildDetailPane(c, pal, m, *selectedPR, width, true)
			} else {
				p.buildListPane(c, pal, m, accounts, snap, visibleGrouped, p.selectedKey, 0, true)
			}
			return
		}
		if !p.expanded {
			p.buildListPane(c, pal, m, accounts, snap, visibleGrouped, p.selectedKey, curW, false)
		}
		detailW := width
		if !p.expanded {
			detailW = width - curW
		}
		if detailW < 320 {
			detailW = 320
		}
		if selectedPR != nil {
			p.buildDetailPane(c, pal, m, *selectedPR, detailW, false)
		} else {
			p.buildEmptyDetailPane(c, pal, m)
		}
		if !p.expanded {
			nextW, _ := layout.EdgeResizer(c, &p.listResizer, layout.EdgeResizerSpec{
				Key: "pr-list-resizer", Label: m.PrPageTitle(), Enabled: true,
				CurWidth: curW, MinWidth: minListPaneWidth, MaxWidth: maxListPaneWidth, DefaultWidth: defaultListPaneWidth,
				PrefWidth: &p.listWidth, LeftX: func(w float32) float32 { return w - 4 },
				OnReset: func() {
					p.listWidth = defaultListPaneWidth
					c.Invalidate()
				},
			})
			if nextW >= minListPaneWidth && nextW <= maxListPaneWidth {
				p.listWidth = nextW
			}
		}
	})
	p.buildReviewConfirmDialog(c, pal, m)
}

func (p *Plugin) selectPR(c *ui.Context, pr forge.PRSummary, fromUser bool) {
	key := pr.Key()
	changed := p.selectedKey != key
	p.selectedKey = key
	if fromUser {
		p.narrowInDetail = true
	}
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

// HasRailPageOverlay 报告拉取请求主舞台页内当前是否有确认弹窗或下拉浮层，
// 供宿主 Escape 快捷键优先交由页内浮层消费而非直接退出独立页。
func (p *Plugin) HasRailPageOverlay() bool {
	if p == nil {
		return false
	}
	return p.pendingConfirm != nil || p.acctMenuOpen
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

// buildSubtlePillButton 渲染对齐旧版 Electron button.variant.subtle + pressed 风格的顶栏/分组切换按钮。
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
