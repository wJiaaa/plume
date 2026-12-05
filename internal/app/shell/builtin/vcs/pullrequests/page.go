// page.go 实现 RailPageContributor：活动栏「拉取请求」入口与角标、宽窗 300px 可调/双击复位双栏与窄窗切换布局。
package pullrequests

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/vcs/pullrequests"
	"plume/internal/plugin/builtin/vcs/pullrequests/forge"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/overlay"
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

// BuildRailPage 渲染活动栏「拉取请求」主舞台页：宽窗可调双栏、窄窗返回切换、空态引导与浮层弹窗。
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

	// 若尚未连接任何账号，呈现整页空态引导前往「设置 › 代码托管」。
	if len(accounts) == 0 {
		ui.Column(c.Key("pr-page-empty-wrap")).Fill().Background(pal.Shell).Children(func() {
			feedback.EmptyState(c, pal, feedback.EmptySpec{
				Key:      "pr-page-no-accounts",
				Icon:     icons.GitPullRequestArrow,
				Title:    m.PrEmptyNoAccountsTitle(),
				Subtitle: m.PrEmptyNoAccountsSub(),
				Actions: func() {
					action.Button(c, pal, action.ButtonSpec{
						Key:   "pr-open-hosting-settings",
						Label: m.PrOpenHostingSettings(),
						Icon:  icons.Settings2,
						Tone:  action.TonePrimary,
						Size:  action.SizeMD,
						OnClick: func() {
							p.openHostingSettings(c)
						},
					})
				},
			})
		})
		return
	}

	p.uiMu.Lock()
	filterAcct := p.filterAccount
	filterQuery := p.filterQuery
	selectedKey := p.selectedKey
	inDetail := p.narrowInDetail
	listW := p.listWidth
	if listW < minListPaneWidth || listW > maxListPaneWidth {
		listW = defaultListPaneWidth
		p.listWidth = listW
	}
	p.uiMu.Unlock()

	grouped := domain.FilterAndGroup(snap.Items, domain.FilterOptions{
		AccountID: filterAcct,
		Query:     filterQuery,
	})

	// 查找当前选中 PR（在宽窗且无选中时自动选中首个可见条目）。
	var selectedPR *forge.PRSummary
	if selectedKey != "" {
		for i := range snap.Items {
			if snap.Items[i].Key() == selectedKey {
				cp := snap.Items[i]
				selectedPR = &cp
				break
			}
		}
	}
	if selectedPR == nil && !narrow {
		if first, ok := firstVisiblePR(grouped); ok {
			p.selectPR(c, first, false)
			cp := first
			selectedPR = &cp
		}
	}

	root := ui.Row(c.Key("pr-page")).Fill().MinWidth(0).MinHeight(0).Background(pal.Shell)
	root.Children(func() {
		if narrow {
			if inDetail && selectedPR != nil {
				p.buildDetailPane(c, pal, m, *selectedPR, width, true)
			} else {
				p.buildListPane(c, pal, m, accounts, snap, grouped, selectedKey, 0, true)
			}
			return
		}

		// 宽窗双栏：左列默认 300px，右缘无外观热区支持拖拽调宽与双击复位至 300px。
		p.uiMu.Lock()
		curW := p.listWidth
		p.uiMu.Unlock()
		if width > 0 && curW > width-340 {
			curW = max(minListPaneWidth, width-340)
		}

		p.buildListPane(c, pal, m, accounts, snap, grouped, selectedKey, curW, false)

		detailW := width - curW
		if detailW < 320 {
			detailW = 320
		}
		if selectedPR != nil {
			p.buildDetailPane(c, pal, m, *selectedPR, detailW, false)
		} else {
			p.buildEmptyDetailPane(c, pal, m)
		}

		p.uiMu.Lock()
		nextW, _ := layout.EdgeResizer(c, &p.listResizer, layout.EdgeResizerSpec{
			Key:          "pr-list-resizer",
			Label:        m.PrPageTitle(),
			Enabled:      true,
			CurWidth:     curW,
			MinWidth:     minListPaneWidth,
			MaxWidth:     maxListPaneWidth,
			DefaultWidth: defaultListPaneWidth,
			PrefWidth:    &p.listWidth,
			LeftX:        func(w float32) float32 { return w - 4 },
			OnReset: func() {
				p.listWidth = defaultListPaneWidth
				c.Invalidate()
			},
		})
		if nextW >= minListPaneWidth && nextW <= maxListPaneWidth {
			p.listWidth = nextW
		}
		p.uiMu.Unlock()
	})

	// 挂载账号筛选下拉与提交审查确认弹窗。
	p.buildAccountFilterPopover(c, pal, m, accounts)
	p.buildReviewConfirmDialog(c, pal, m)
}

func (p *Plugin) selectPR(c *ui.Context, pr forge.PRSummary, fromUser bool) {
	key := pr.Key()
	p.uiMu.Lock()
	changed := p.selectedKey != key
	p.selectedKey = key
	if fromUser {
		p.narrowInDetail = true
	}
	if changed {
		p.detailScroll = ui.ScrollState{}
	}
	p.uiMu.Unlock()

	p.loadPRDetailAsync(pr, false)
	if c != nil {
		c.Invalidate()
	}
}

// HasRailPageOverlay 报告拉取请求主舞台页内当前是否有确认弹窗或账号筛选下拉，
// 供宿主 Escape 快捷键优先交由页内浮层消费而非直接退出独立页。
func (p *Plugin) HasRailPageOverlay() bool {
	if p == nil {
		return false
	}
	p.uiMu.Lock()
	open := p.pendingConfirm != nil || p.acctMenuOpen
	p.uiMu.Unlock()
	return open
}

func (p *Plugin) openHostingSettings(c *ui.Context) {
	if p.app == nil {
		return
	}
	p.app.SettingsOpen = true
	p.app.SettingsSection = state.SecHosting
	p.app.SettingsScroll = ui.ScrollState{}
	p.syncPageVisibleFromUI()
	if c != nil {
		c.Invalidate()
	}
	p.requestRepaint()
}

func (p *Plugin) buildAccountFilterPopover(c *ui.Context, pal theme.Palette, m locales.Messages, accounts []domain.AccountView) {
	p.uiMu.Lock()
	open := p.acctMenuOpen
	anchor := p.acctMenuAnchor
	curID := p.filterAccount
	p.uiMu.Unlock()
	if !open {
		return
	}
	choose := func(id string) {
		p.uiMu.Lock()
		p.filterAccount = id
		p.acctMenuOpen = false
		p.uiMu.Unlock()
		c.Invalidate()
	}
	overlay.Popover(c, pal, overlay.PopoverSpec{
		Key:          "pr-account-filter-pop",
		AnchorHandle: anchor,
		Placement:    overlay.PlacementBottom,
		Align:        overlay.AlignStart,
		Width:        240,
		MaxHeight:    280,
		Surface:      overlay.SurfaceMenu,
		Role:         ui.RoleMenu,
		Label:        m.PrAllAccounts(),
		OnClose: func() {
			p.uiMu.Lock()
			p.acctMenuOpen = false
			p.uiMu.Unlock()
			c.Invalidate()
		},
		Body: func(_ ui.Element) {
			overlay.MenuItem(c, pal, overlay.MenuItemSpec{
				Key:      "pr-acct-all",
				Title:    m.PrAllAccounts(),
				Icon:     icons.Layers,
				IconSize: 14,
				Selected: curID == "",
				OnClick:  func() { choose("") },
			})
			overlay.MenuSeparator(c, pal)
			for _, acct := range accounts {
				a := acct
				sub := forge.MetaFor(a.Platform).DisplayName
				if !a.Enabled {
					sub += " · " + m.PrSettingsDisabled()
				}
				overlay.MenuItem(c, pal, overlay.MenuItemSpec{
					Key:      "pr-acct-opt-" + a.ID,
					Title:    a.DisplayTitle(),
					Subtitle: sub,
					Icon:     icons.GitPullRequestArrow,
					IconSize: 14,
					Selected: curID == a.ID,
					OnClick:  func() { choose(a.ID) },
				})
			}
		},
	})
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

func (p *Plugin) selectedAccountLabel(m locales.Messages, accounts []domain.AccountView, curID string) string {
	if strings.TrimSpace(curID) == "" {
		return m.PrAllAccounts()
	}
	for _, a := range accounts {
		if a.ID == curID {
			return a.DisplayTitle()
		}
	}
	return m.PrAllAccounts()
}
