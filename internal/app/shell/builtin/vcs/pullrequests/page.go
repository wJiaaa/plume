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

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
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
func (p *Plugin) BuildRailPage(pal theme.Palette, m locales.Messages, pageID string, width, _ float32) {
	if !p.enabled.Load() || pageID != domain.RailPageID {
		return
	}
	svc := p.Service()
	if svc == nil {
		return
	}
	p.ensureSignals()

	ui.Row().Key("pr-page").Style(
		s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0), s.Background(pal.Shell),
	).Children(func() {
		ui.DynamicOn(p.pageRev.Get, func(uint64) {
			p.inBuild = true
			defer func() { p.inBuild = false }()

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
					p.selectPR(first, false)
					cp := first
					selectedPR = &cp
				}
			}

			if narrow {
				if p.narrowInDetail && selectedPR != nil {
					p.buildDetailPane(pal, m, *selectedPR, width, true)
				} else {
					p.buildListPane(pal, m, accounts, snap, p.selectedKey, 0, true)
				}
				return
			}
			if !p.expanded {
				p.buildListPane(pal, m, accounts, snap, p.selectedKey, curW, false)
			}
			detailW := width
			if !p.expanded {
				detailW = width - curW
			}
			if detailW < 320 {
				detailW = 320
			}
			if selectedPR != nil {
				p.buildDetailPane(pal, m, *selectedPR, detailW, false)
			} else {
				p.buildEmptyDetailPane(pal, m)
			}
			if !p.expanded {
				layout.EdgeResizer(&p.listResizer, layout.EdgeResizerSpec{
					Key: "pr-list-resizer", Label: m.PrPageTitle(), Enabled: true,
					CurWidth: curW, MinWidth: minListPaneWidth, MaxWidth: maxListPaneWidth, DefaultWidth: defaultListPaneWidth,
					PrefWidth: &p.listWidth, LeftX: func(w float32) float32 { return w - 4 },
					OnChange: func(nextW float32) {
						if nextW >= minListPaneWidth && nextW <= maxListPaneWidth {
							p.listWidth = nextW
							p.bumpPage()
						}
					},
					OnReset: func() {
						p.listWidth = defaultListPaneWidth
						p.bumpPage()
					},
				})
			}
		})
	})
	ui.DynamicOn(p.pageRev.Get, func(uint64) {
		p.inBuild = true
		defer func() { p.inBuild = false }()
		p.buildReviewConfirmDialog(pal, m)
	})
}

func (p *Plugin) selectPR(pr forge.PRSummary, fromUser bool) {
	key := pr.Key()
	changed := p.selectedKey != key
	p.selectedKey = key
	if fromUser {
		p.narrowInDetail = true
	}
	if changed {
		p.detailScroll = nil
		p.codeScroll = nil
		p.detailOpenedKey = ""
		p.summaryOpen = true
		p.checksOpen = false
		p.activityOpen = false
		clear(p.activityItemExp)
	}
	p.loadPRDetailAsync(pr, false)
	p.bumpPage()
}

// HasRailPageOverlay 报告拉取请求主舞台页内当前是否有确认弹窗或下拉浮层，
// 供宿主 Escape 快捷键优先交由页内浮层消费而非直接退出独立页。
func (p *Plugin) HasRailPageOverlay() bool {
	if p == nil {
		return false
	}
	return p.pendingConfirm != nil || p.acctMenuOpen
}

func (p *Plugin) openHostingSettings() {
	if p.app == nil {
		return
	}
	p.app.Settings.SettingsOpen = true
	p.app.Settings.SettingsSection = state.SecHosting
	p.app.Settings.SettingsScroll = nil
	p.syncPageVisibleFromUI()
	p.app.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
	p.requestRepaint()
}

// buildSubtlePillButton 渲染对齐旧版 Electron button.variant.subtle + pressed 风格的顶栏/分组切换按钮。
func buildSubtlePillButton(pal theme.Palette, key, label string, active bool, onClick func()) {
	bg, fg := s.Transparent, pal.InkMuted
	if active {
		bg, fg = pal.CardHover, pal.Ink
	}
	btn := ui.ButtonBase().Key(key).Group().Style(
		s.Height(26), s.Padding(0, theme.Space10), s.Radius(pal.RBtn),
		s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true),
		s.Background(bg), s.Hover(s.Background(pal.CardHover)), s.Pressed(s.Background(pal.Elevated)),
	).Label(label)
	pal.Hover(btn)
	btn.Children(func() {
		ui.Text(label).Style(
			s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightRegular),
			s.TextColor(fg), s.GroupHover(s.TextColor(pal.Ink)), s.SingleLine(true),
		)
	})
	if onClick != nil {
		btn.OnClick(onClick)
	}
}

func (p *Plugin) buildAvatar(pal theme.Palette, name, avatarURL, baseURL string, size float32) {
	if bmp := p.cachedAvatarBitmap(avatarURL, baseURL); bmp != nil {
		ui.Box().Style(
			s.Width(size), s.Height(size), s.Radius(size/2), s.Background(pal.Card),
			s.Overflow(s.Clip), s.NoShrink(true),
		).Children(func() {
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
		p.dispatchUI(func() {
			p.avatarBitmaps[cacheKey] = bmp
			p.requestRepaint()
		})
	}()
	return nil
}

func buildInitialAvatar(pal theme.Palette, name string, size float32) {
	initial := "?"
	if trimmed := strings.TrimSpace(name); trimmed != "" {
		r, _ := utf8.DecodeRuneInString(trimmed)
		initial = strings.ToUpper(string(r))
	}
	ui.Box().Style(
		s.Width(size), s.Height(size), s.Radius(size/2), s.Background(pal.Card),
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
	).Children(func() {
		ui.Text(initial).Style(
			s.FontSize(max(float32(9), size*0.54)), s.FontWeight(theme.WeightMedium),
			s.TextColor(pal.InkFaint), s.SingleLine(true),
		)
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
