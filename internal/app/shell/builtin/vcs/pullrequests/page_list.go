// page_list.go 渲染拉取请求左侧列表栏：三态筛选顶栏、多账号 Pill 切换、无框搜索框、三分组折叠与状态图标叠加圆点行。
package pullrequests

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/vcs/pullrequests"
	"plume/internal/plugin/builtin/vcs/pullrequests/forge"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (p *Plugin) buildListPane(
	pal theme.Palette, m locales.Messages,
	accounts []domain.AccountView, snap domain.Snapshot,
	selectedKey string, fixedW float32, fullWidth bool,
) {
	reduced := pal.Reduced || (p.app != nil && p.app.ReduceMotion())
	refreshing := p.refreshing.Load()
	signedOut := len(accounts) == 0

	var enabledAccounts []domain.AccountView
	for _, a := range accounts {
		if a.Enabled {
			enabledAccounts = append(enabledAccounts, a)
		}
	}

	colAttrs := []s.Attr{s.Height(s.Fill), s.MinHeight(0), s.Background(pal.Shell)}
	if fullWidth || fixedW <= 0 {
		colAttrs = append(colAttrs, s.Grow(1), s.MinWidth(0))
	} else {
		colAttrs = append(colAttrs, s.Width(fixedW), s.NoShrink(true), s.BorderWidth(0, 1, 0, 0), s.BorderColor(pal.LineSoft))
	}

	ui.Column().Key("pr-list-pane").Style(colAttrs...).Children(func() {
		// 1. 列表顶栏（44px，无底横线）：三态筛选按钮 + Spacer + 刷新/设置图标钮
		ui.Row().Key("pr-list-hdr").Style(
			s.NoShrink(true), s.Width(s.Fill), s.Height(44),
			s.Padding(0, theme.Space12), s.Gap(theme.Space2), s.Align(s.Center),
		).Children(func() {
			if !signedOut {
				cur := p.listFilter
				if cur == "" {
					cur = "all"
				}
				buildSubtlePillButton(pal, "pr-filter-all", m.PrFilterAll(), cur == "all", func() {
					p.listFilter = "all"
					p.bumpPage()
				})
				buildSubtlePillButton(pal, "pr-filter-reviewing", m.PrFilterReviewing(), cur == "reviewing", func() {
					p.listFilter = "reviewing"
					p.bumpPage()
				})
				buildSubtlePillButton(pal, "pr-filter-authored", m.PrGroupAuthored(), cur == "authored", func() {
					p.listFilter = "authored"
					p.bumpPage()
				})
			}
			ui.Spacer()
			if !signedOut {
				tip := m.PrRefresh()
				if refreshing {
					tip = m.PrRefreshing()
				}
				action.IconButton(pal, action.IconSpec{
					Key: "pr-refresh-btn", Icon: icons.RefreshCw, Label: tip, Tooltip: tip,
					Size: 26, IconSize: 13, Radius: pal.RBtn, Disabled: refreshing, ShrinkZero: true,
					OnClick: func() {
						p.triggerRefreshAsync(true)
						p.bumpPage()
					},
				})
				action.IconButton(pal, action.IconSpec{
					Key: "pr-settings-btn", Icon: icons.Settings2, Label: m.SettingsNavHosting(), Tooltip: m.SettingsNavHosting(),
					Size: 26, IconSize: 13, Radius: pal.RBtn, ShrinkZero: true,
					OnClick: func() { p.openHostingSettings() },
				})
			}
		})

		if signedOut {
			ui.Column().Key("pr-list-signed-out").Style(
				s.Grow(1), s.Width(s.Fill), s.Padding(theme.Space24),
				s.Gap(theme.Space12), s.Align(s.Center), s.Justify(s.Center),
			).Children(func() {
				ui.Text(m.PrEmptyNoAccountsTitle()).Style(
					s.FontSize(theme.FontTitle), s.FontWeight(theme.WeightMedium),
					s.TextColor(pal.Ink), s.TextAlign(s.Center),
				)
				ui.Text(m.PrHostsSupported()).Style(
					s.FontSize(theme.FontCaption), s.TextColor(pal.InkFaint), s.TextAlign(s.Center),
				)
				action.Button(pal, action.ButtonSpec{
					Key: "pr-open-hosting-settings", Label: m.PrEmptyAddAccount(), Icon: icons.UserPlus,
					Tone: action.ToneOutline, Size: action.SizeMD, OnClick: func() { p.openHostingSettings() },
				})
			})
			return
		}

		// 2. 仅当已启用账号数 ≥ 2 时展示横向账号切换条
		if len(enabledAccounts) > 1 {
			p.buildAccountPillStrip(pal, m, enabledAccounts, snap.AccountErrors)
		}

		// 3. 无描边圆角搜索框（对齐 .plume-field）
		p.buildListSearchBar(pal, m)

		// 4. 列表滚动区（订阅 filterQuerySig 增量过滤，不重建上方搜索框）
		layout.NativeScroll(pal, "pr-list-scroll", kit.EnsureScroll(&p.listScroll), layout.NativeScrollOptions{
			Reduced: reduced, TopInset: 2, BottomInset: 10,
		}, func() {
			ui.Column().Key("pr-list-body").Style(s.Width(s.Fill), s.Padding(0, theme.Space8, theme.Space12, theme.Space8)).Children(func() {
				ui.DynamicOn(p.filterQuerySig.Get, func(q string) {
					grouped := filterGroupedByTab(domain.FilterAndGroup(snap.Items, domain.FilterOptions{
						AccountID: p.filterAccount,
						Query:     q,
					}), p.listFilter)
					for _, msg := range snap.AccountErrors {
						ui.Box().Key("pr-acct-err-notice").Style(
							s.Width(s.Fill), s.Margin(theme.Space4, theme.Space4, theme.Space8, theme.Space4),
							s.Padding(theme.Space8, theme.Space12), s.Radius(pal.RBtn),
							s.BorderWidth(1), s.BorderColor(pal.Line),
						).Children(func() {
							ui.Text(msg).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.Danger), s.LineHeight(1.45))
						})
						break
					}
					if grouped.Total() == 0 {
						ui.Box().Key("pr-empty-filtered").Style(
							s.Width(s.Fill), s.Padding(48, theme.Space12), s.Align(s.Center), s.Justify(s.Center),
						).Children(func() {
							ui.Text(m.PrEmptyListTitle()).Style(s.FontSize(theme.FontSmall), s.TextColor(pal.InkFaint), s.TextAlign(s.Center))
						})
						return
					}
					firstSection := true
					emit := func(group forge.PRGroup, title string, items []forge.PRSummary, showUnread bool) {
						if len(items) == 0 {
							return
						}
						p.buildPRGroupSection(pal, m, group, title, items, selectedKey, q, showUnread, firstSection, reduced)
						firstSection = false
					}
					emit(forge.GroupWaitingReview, m.PrGroupWaitingReview(), grouped.WaitingReview, true)
					emit(forge.GroupAuthored, m.PrGroupAuthored(), grouped.Authored, false)
					emit(forge.GroupReviewed, m.PrGroupReviewed(), grouped.Reviewed, false)
				})
			})
		})
	})
}

func (p *Plugin) buildAccountPillStrip(pal theme.Palette, m locales.Messages, accounts []domain.AccountView, acctErrs map[string]string) {
	ui.Row().Key("pr-acct-tabs").Style(
		s.NoShrink(true), s.Width(s.Fill), s.Padding(0, theme.Space12, theme.Space6, theme.Space12),
		s.Gap(theme.Space4), s.Align(s.Center), s.Wrap(true),
	).Children(func() {
		buildSubtlePillButton(pal, "pr-acct-tab-all", m.PrFilterAll(), p.filterAccount == "", func() {
			p.filterAccount = ""
			p.bumpPage()
		})
		for _, acct := range accounts {
			a := acct
			active := p.filterAccount == a.ID
			bg, fg := s.Transparent, pal.InkMuted
			if active {
				bg, fg = pal.CardHover, pal.Ink
			}
			btn := ui.ButtonBase().Key("pr-acct-tab-"+a.ID).Group().Style(
				s.Height(26), s.MaxWidth(140), s.Padding(0, theme.Space8), s.Radius(pal.RBtn),
				s.Cursor(s.CursorPointer), s.NoShrink(true),
				s.Background(bg), s.Hover(s.Background(pal.CardHover)),
			).Label(a.DisplayTitle())
			pal.Hover(btn)
			btn.Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6), s.MinWidth(0)).Children(func() {
					p.buildAvatar(pal, a.Username, a.AvatarURL, a.BaseURL, 14)
					ui.Text(a.DisplayTitle()).Style(
						s.FontSize(theme.FontLabel), s.TextColor(fg), s.GroupHover(s.TextColor(pal.Ink)),
						s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
					)
					if acctErrs[a.ID] != "" {
						ui.Box().Style(s.Width(5), s.Height(5), s.Radius(3), s.Background(pal.Danger), s.NoShrink(true))
					}
				})
			})
			btn.OnClick(func() {
				p.filterAccount = a.ID
				p.bumpPage()
			})
		}
	})
}

func (p *Plugin) buildListSearchBar(pal theme.Palette, m locales.Messages) {
	ui.Box().Key("pr-search-wrap").Style(
		s.NoShrink(true), s.Width(s.Fill), s.Padding(theme.Space4, theme.Space12, theme.Space8, theme.Space12),
	).Children(func() {
		box := ui.Row().Key("pr-search-box").Style(
			s.Width(s.Fill), s.Height(theme.HeightDefault), s.Padding(0, theme.Space10),
			s.Gap(theme.Space6), s.Radius(pal.RBtn), s.Align(s.Center),
			s.Background(pal.Card), s.Hover(s.Background(pal.CardHover)), s.FocusWithin(s.Background(pal.CardHover)),
		)
		pal.Hover(box)
		box.Children(func() {
			ui.Icon(icons.Search).Style(s.Width(13), s.Height(13), s.TextColor(pal.InkFaint), s.NoShrink(true))
			inp := ui.TextInputBase(p.filterQuerySig).
				Placeholder(m.PrSearchPlaceholder()).
				OnChange(func() {
					p.filterQuery = p.filterQuerySig.Peek()
				}).
				OnTextKey(func(key ui.TextKey) bool {
					if key.Key == ui.KeyEscape && key.Mods == 0 && p.filterQuerySig.Peek() != "" {
						p.filterQuery = ""
						p.filterQuerySig.Set("")
						return true
					}
					return false
				})
			inp.Key("pr-search-input").
				Label(m.PrSearchPlaceholder()).
				Ref(&p.searchEl).
				Style(
					s.FontSize(theme.FontSmall), s.TextColor(pal.Ink),
					s.PlaceholderColor(pal.InkFaint), s.Grow(1), s.MinWidth(0),
				).
				ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
			ui.Show(func() bool { return p.filterQuerySig.Get() != "" }, func() {
				action.IconButton(pal, action.IconSpec{
					Key: "pr-search-clear", Icon: icons.Close, Label: m.CommonCancel(),
					Size: 18, IconSize: 10.5, Radius: 9, ShrinkZero: true,
					OnClick: func() {
						p.filterQuery = ""
						p.filterQuerySig.Set("")
					},
				})
			})
		})
	})
}

func (p *Plugin) buildPRGroupSection(
	pal theme.Palette, m locales.Messages, group forge.PRGroup,
	title string, items []forge.PRSummary, selectedKey, query string, showUnreadDot, isFirst, reduced bool,
) {
	open := strings.TrimSpace(query) != "" || !p.groupCollapsed[group]
	topPad := theme.Space8
	if isFirst {
		topPad = theme.Space4
	}
	ui.Column().Key("pr-grp-"+string(group)).Style(s.Width(s.Fill), s.Padding(topPad, 0, 0, 0), s.Gap(theme.Space2)).Children(func() {
		head := ui.ButtonBase().Key("pr-grp-hd-"+string(group)).Style(
			s.Width(s.Fill), s.Height(26), s.Padding(0, theme.Space8), s.Radius(pal.RBtn),
			s.Cursor(s.CursorPointer), s.Background(s.Transparent),
			s.Hover(s.Background(pal.CardHover)), s.Pressed(s.Background(pal.Elevated)),
		).Expanded(open).Label(title)
		pal.Hover(head)
		head.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space4)).Children(func() {
				ui.Text(title).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.InkFaint), s.SingleLine(true), s.NoShrink(true))
				chev := icons.Chevron
				if open {
					chev = icons.ChevronDown
				}
				ui.Icon(chev).Style(s.Width(11), s.Height(11), s.TextColor(pal.InkFaint), s.NoShrink(true))
				ui.Spacer()
				ui.Text(fmt.Sprintf("%d", len(items))).Style(
					s.FontSize(theme.FontLabel), s.FontFeatures("tnum"),
					s.TextColor(pal.InkFaint), s.SingleLine(true), s.NoShrink(true),
				)
			})
		})
		head.OnClick(func() {
			p.groupCollapsed[group] = !p.groupCollapsed[group]
			p.bumpPage()
		})
		display.CollapsibleBlock("pr-grp-body-"+string(group), open, reduced, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space2)).Children(func() {
				for _, item := range items {
					p.buildPRListRow(pal, m, group, item, item.Key() == selectedKey, showUnreadDot)
				}
			})
		})
	})
}

func (p *Plugin) buildPRListRow(
	pal theme.Palette, m locales.Messages,
	group forge.PRGroup, item forge.PRSummary, selected, unreadDot bool,
) {
	key := item.Key()
	now := p.now()
	exp, hasHL := p.highlightUntil[key]
	if hasHL && !now.Before(exp) {
		delete(p.highlightUntil, key)
		hasHL = false
	}
	if hasHL {
		ui.OnCleanup(ui.Current().After(exp.Sub(now), func() { p.bumpPage() }))
	}

	bg, dotRingBg := s.Transparent, pal.Shell
	if selected {
		bg, dotRingBg = pal.CardHover, pal.CardHover
	} else if hasHL {
		alpha := theme.Lerp(0.10, 0.16, pal.DarkMix)
		bg = pal.Accent.Alpha(alpha)
		dotRingBg = pal.Shell.MixOklab(pal.Accent, alpha)
	}
	btn := ui.ButtonBase().Key(fmt.Sprintf("pr-row-%s-%s", group, key)).Group().Style(
		s.Width(s.Fill), s.Padding(theme.Space6, theme.Space8), s.Radius(pal.RBtn),
		s.Cursor(s.CursorPointer), s.Background(bg),
		s.Hover(s.Background(pal.CardHover)), s.Pressed(s.Background(pal.Elevated)),
	).Label(fmt.Sprintf("%s #%d %s", item.RepoFullName, item.Number, item.Title))
	pal.Hover(btn)

	stIcon, stColor := prStatusIconAndColor(pal, item)
	relTime := ""
	if !item.UpdatedAt.IsZero() {
		relTime = kit.SessionAgeFor(m, item.UpdatedAt, now)
	}

	btn.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space10)).Children(func() {
			// 左侧 22×22 状态图标 + 右下角检查圆点（带行底色描边）
			ui.Box().Style(s.Width(22), s.Height(22), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
				ui.Icon(stIcon).Style(s.Width(14), s.Height(14), s.TextColor(stColor))
				if item.Checks != forge.CheckNone {
					ui.Box().Style(
						s.Position(s.Absolute), s.Right(-2), s.Bottom(-2),
						s.Width(10), s.Height(10), s.Radius(5),
						s.Background(dotRingBg), s.GroupHover(s.Background(pal.CardHover)),
						s.Align(s.Center), s.Justify(s.Center),
					).Children(func() {
						ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(prCheckDotColor(pal, item.Checks)))
					})
				}
			})

			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
					ui.Text(item.Title).Style(
						s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightRegular),
						s.TextColor(pal.Ink), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
					)
					if unreadDot && hasHL {
						ui.Box().Style(s.Width(5), s.Height(5), s.Radius(3), s.Background(pal.Accent), s.NoShrink(true))
					}
					if relTime != "" {
						ui.Text(relTime).Style(
							s.FontSize(theme.FontLabel), s.FontFeatures("tnum"),
							s.TextColor(pal.InkFaint), s.SingleLine(true), s.NoShrink(true),
						)
					}
				})
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
					p.buildAvatar(pal, item.Author, item.AuthorAvatar, item.BaseURL, 13)
					ui.Text(item.RepoFullName).Style(
						s.FontSize(theme.FontCaption), s.TextColor(pal.InkFaint),
						s.SingleLine(true), s.MaxWidth(s.Percent(46)), s.NoShrink(true),
					)
					if item.HeadBranch != "" {
						ui.Text(item.HeadBranch).Style(
							s.Font("monospace"), s.FontSize(theme.FontLabel),
							s.TextColor(pal.InkFaint), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
						)
					} else {
						ui.Spacer()
					}
					switch strings.ToUpper(item.ReviewState) {
					case "APPROVED":
						ui.Icon(icons.Check).Style(s.Width(11), s.Height(11), s.TextColor(pal.Ok), s.NoShrink(true))
					case "CHANGES_REQUESTED":
						ui.Icon(icons.TriangleAlert).Style(s.Width(11), s.Height(11), s.TextColor(pal.Danger), s.NoShrink(true))
					}
					if item.Additions > 0 || item.Deletions > 0 {
						display.DiffStat(pal, item.Additions, item.Deletions, theme.FontLabel, 4, false, false)
					}
				})
			})
		})
	})

	prCopy := item
	btn.OnClick(func() { p.selectPR(prCopy, true) })
}
