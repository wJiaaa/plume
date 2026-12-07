// page_list.go 渲染拉取请求左侧列表栏：三态筛选顶栏、多账号 Pill 切换、无框搜索框、三分组折叠与状态图标叠加圆点行。
package pullrequests

import (
	"fmt"
	"strings"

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
	c *ui.Context, pal theme.Palette, m locales.Messages,
	accounts []domain.AccountView, snap domain.Snapshot, grouped domain.GroupedPRs,
	selectedKey string, fixedW float32, fullWidth bool,
) {
	reduced := pal.Reduced || (p.app != nil && p.app.ReduceMotion(c))
	refreshing := p.refreshing.Load()
	signedOut := len(accounts) == 0

	var enabledAccounts []domain.AccountView
	for _, a := range accounts {
		if a.Enabled {
			enabledAccounts = append(enabledAccounts, a)
		}
	}

	col := ui.Column(c.Key("pr-list-pane")).FillHeight().MinHeight(0).Background(pal.Shell)
	if fullWidth || fixedW <= 0 {
		col.Grow(1).MinWidth(0)
	} else {
		col.Width(fixedW).Shrink(0).BorderWidth(0, 1, 0, 0).BorderColor(pal.LineSoft)
	}

	col.Children(func() {
		// 1. 列表顶栏（44px，无底横线）：三态筛选按钮 + Spacer + 刷新/设置图标钮
		ui.Row(c.Key("pr-list-hdr")).Shrink(0).FillWidth().Height(44).
			Padding(0, theme.Space12).Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
			if !signedOut {
				cur := p.listFilter
				if cur == "" {
					cur = "all"
				}
				buildSubtlePillButton(c, pal, "pr-filter-all", m.PrFilterAll(), cur == "all", func() {
					p.listFilter = "all"
					c.Invalidate()
				})
				buildSubtlePillButton(c, pal, "pr-filter-reviewing", m.PrFilterReviewing(), cur == "reviewing", func() {
					p.listFilter = "reviewing"
					c.Invalidate()
				})
				buildSubtlePillButton(c, pal, "pr-filter-authored", m.PrGroupAuthored(), cur == "authored", func() {
					p.listFilter = "authored"
					c.Invalidate()
				})
			}
			ui.Spacer(c)
			if !signedOut {
				tip := m.PrRefresh()
				if refreshing {
					tip = m.PrRefreshing()
				}
				action.IconButton(c, pal, action.IconSpec{
					Key: "pr-refresh-btn", Icon: icons.RefreshCw, Label: tip, Tooltip: tip,
					Size: 26, IconSize: 13, Radius: pal.RBtn, Disabled: refreshing, ShrinkZero: true,
					OnClick: func() {
						p.triggerRefreshAsync(true)
						c.Invalidate()
					},
				})
				action.IconButton(c, pal, action.IconSpec{
					Key: "pr-settings-btn", Icon: icons.Settings2, Label: m.SettingsNavHosting(), Tooltip: m.SettingsNavHosting(),
					Size: 26, IconSize: 13, Radius: pal.RBtn, ShrinkZero: true,
					OnClick: func() { p.openHostingSettings(c) },
				})
			}
		})

		if signedOut {
			ui.Column(c.Key("pr-list-signed-out")).Grow(1).FillWidth().Padding(theme.Space24).
				Gap(theme.Space12).Center().Children(func() {
				ui.Text(c, m.PrEmptyNoAccountsTitle()).FontSize(theme.FontTitle).FontWeight(theme.WeightMedium).
					TextColor(pal.Ink).TextAlign(ui.Center)
				ui.Text(c, m.PrHostsSupported()).FontSize(theme.FontCaption).TextColor(pal.InkFaint).TextAlign(ui.Center)
				action.Button(c, pal, action.ButtonSpec{
					Key: "pr-open-hosting-settings", Label: m.PrEmptyAddAccount(), Icon: icons.UserPlus,
					Tone: action.ToneOutline, Size: action.SizeMD, OnClick: func() { p.openHostingSettings(c) },
				})
			})
			return
		}

		// 2. 仅当已启用账号数 ≥ 2 时展示横向账号切换条
		if len(enabledAccounts) > 1 {
			p.buildAccountPillStrip(c, pal, m, enabledAccounts, snap.AccountErrors)
		}

		// 3. 无描边圆角搜索框（对齐 .plume-field）
		p.buildListSearchBar(c, pal, m)

		// 4. 列表滚动区
		layout.NativeScroll(c, pal, "pr-list-scroll", &p.listScroll, layout.NativeScrollOptions{
			Reduced: reduced, TopInset: 2, BottomInset: 10,
		}, func() {
			ui.Column(c.Key("pr-list-body")).FillWidth().Padding(0, theme.Space8, theme.Space12, theme.Space8).Children(func() {
				for _, msg := range snap.AccountErrors {
					ui.Box(c.Key("pr-acct-err-notice")).FillWidth().Margin(theme.Space4, theme.Space4, theme.Space8, theme.Space4).
						Padding(theme.Space8, theme.Space12).Radius(pal.RBtn).Border(1, pal.Line).Children(func() {
						ui.Text(c, msg).FontSize(theme.FontCaption).TextColor(pal.Danger).LineHeight(1.45)
					})
					break
				}
				if grouped.Total() == 0 {
					ui.Box(c.Key("pr-empty-filtered")).FillWidth().Padding(48, theme.Space12).Center().Children(func() {
						ui.Text(c, m.PrEmptyListTitle()).FontSize(theme.FontSmall).TextColor(pal.InkFaint).TextAlign(ui.Center)
					})
					return
				}
				firstSection := true
				emit := func(group forge.PRGroup, title string, items []forge.PRSummary, showUnread bool) {
					if len(items) == 0 {
						return
					}
					p.buildPRGroupSection(c, pal, m, group, title, items, selectedKey, showUnread, firstSection, reduced)
					firstSection = false
				}
				emit(forge.GroupWaitingReview, m.PrGroupWaitingReview(), grouped.WaitingReview, true)
				emit(forge.GroupAuthored, m.PrGroupAuthored(), grouped.Authored, false)
				emit(forge.GroupReviewed, m.PrGroupReviewed(), grouped.Reviewed, false)
			})
		})
	})
}

func (p *Plugin) buildAccountPillStrip(c *ui.Context, pal theme.Palette, m locales.Messages, accounts []domain.AccountView, acctErrs map[string]string) {
	ui.Row(c.Key("pr-acct-tabs")).Shrink(0).FillWidth().Padding(0, theme.Space12, theme.Space6, theme.Space12).
		Gap(theme.Space4).AlignItems(ui.Center).Wrap().Children(func() {
		buildSubtlePillButton(c, pal, "pr-acct-tab-all", m.PrFilterAll(), p.filterAccount == "", func() {
			p.filterAccount = ""
			c.Invalidate()
		})
		for _, acct := range accounts {
			a := acct
			active := p.filterAccount == a.ID
			btn := ui.ButtonBase(c.Key("pr-acct-tab-"+a.ID)).Height(26).MaxWidth(140).
				Padding(0, theme.Space8).Radius(pal.RBtn).Cursor(ui.CursorPointer).Shrink(0).Label(a.DisplayTitle())
			bg, fg := ui.Transparent, pal.InkMuted
			if active || btn.Hovered() {
				bg, fg = pal.CardHover, pal.Ink
			}
			pal.Hover(btn.Background(bg))
			btn.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).MinWidth(0).Children(func() {
					p.buildAvatar(c, pal, a.Username, a.AvatarURL, a.BaseURL, 14)
					ui.Text(c, a.DisplayTitle()).FontSize(theme.FontLabel).TextColor(fg).SingleLine().Shrink(1).MinWidth(0)
					if acctErrs[a.ID] != "" {
						ui.Box(c).Size(5, 5).Radius(3).Background(pal.Danger).Shrink(0)
					}
				})
			})
			btn.OnClick(func() {
				p.filterAccount = a.ID
				c.Invalidate()
			})
		}
	})
}

func (p *Plugin) buildListSearchBar(c *ui.Context, pal theme.Palette, m locales.Messages) {
	ui.Box(c.Key("pr-search-wrap")).Shrink(0).FillWidth().Padding(theme.Space4, theme.Space12, theme.Space8, theme.Space12).Children(func() {
		box := ui.Row(c.Key("pr-search-box")).FillWidth().Height(theme.HeightDefault).
			Padding(0, theme.Space10).Gap(theme.Space6).Radius(pal.RBtn).AlignItems(ui.Center)
		bg := pal.Card
		if p.searchHandle.Focused(c) || box.Hovered() {
			bg = pal.CardHover
		}
		pal.Hover(box.Background(bg))
		box.Children(func() {
			ui.Icon(c, icons.Search).Size(13, 13).TextColor(pal.InkFaint).Shrink(0)
			inp := ui.TextInputBase(c.Key("pr-search-input"), &p.filterQuery).
				Label(m.PrSearchPlaceholder()).Placeholder(m.PrSearchPlaceholder()).
				PlaceholderColor(pal.InkFaint).FontSize(theme.FontSmall).TextColor(pal.Ink).
				Grow(1).MinWidth(0).Bind(&p.searchHandle).
				ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
			inp.OnTextKey(func(key ui.TextKey) bool {
				if key.Key == ui.KeyEscape && key.Mods == 0 && p.filterQuery != "" {
					p.filterQuery = ""
					c.Invalidate()
					return true
				}
				return false
			})
			if p.filterQuery != "" {
				action.IconButton(c, pal, action.IconSpec{
					Key: "pr-search-clear", Icon: icons.Close, Label: m.CommonCancel(),
					Size: 18, IconSize: 10.5, Radius: 9, ShrinkZero: true,
					OnClick: func() {
						p.filterQuery = ""
						c.Invalidate()
					},
				})
			}
		})
	})
}

func (p *Plugin) buildPRGroupSection(
	c *ui.Context, pal theme.Palette, m locales.Messages, group forge.PRGroup,
	title string, items []forge.PRSummary, selectedKey string, showUnreadDot, isFirst, reduced bool,
) {
	open := strings.TrimSpace(p.filterQuery) != "" || !p.groupCollapsed[group]
	topPad := theme.Space8
	if isFirst {
		topPad = theme.Space4
	}
	ui.Column(c.Key("pr-grp-"+string(group))).FillWidth().Padding(topPad, 0, 0, 0).Gap(theme.Space2).Children(func() {
		head := ui.ButtonBase(c.Key("pr-grp-hd-"+string(group))).FillWidth().Height(26).
			Padding(0, theme.Space8).Radius(pal.RBtn).Cursor(ui.CursorPointer).Expanded(open).Label(title)
		bg := ui.Transparent
		if head.Pressed() {
			bg = pal.Elevated
		} else if head.Hovered() {
			bg = pal.CardHover
		}
		pal.Hover(head.Background(bg))
		head.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space4).Children(func() {
				ui.Text(c, title).FontSize(theme.FontCaption).TextColor(pal.InkFaint).SingleLine().Shrink(0)
				chev := icons.Chevron
				if open {
					chev = icons.ChevronDown
				}
				ui.Icon(c, chev).Size(11, 11).TextColor(pal.InkFaint).Shrink(0)
				ui.Spacer(c)
				ui.Text(c, fmt.Sprintf("%d", len(items))).FontSize(theme.FontLabel).FontFeatures("tnum").
					TextColor(pal.InkFaint).SingleLine().Shrink(0)
			})
		})
		head.OnClick(func() {
			p.groupCollapsed[group] = !p.groupCollapsed[group]
			c.Invalidate()
		})
		display.CollapsibleBlock(c, "pr-grp-body-"+string(group), open, reduced, func() {
			ui.Column(c).FillWidth().Gap(theme.Space2).Children(func() {
				for _, item := range items {
					p.buildPRListRow(c, pal, m, group, item, item.Key() == selectedKey, showUnreadDot)
				}
			})
		})
	})
}

func (p *Plugin) buildPRListRow(
	c *ui.Context, pal theme.Palette, m locales.Messages,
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
		c.After(exp.Sub(now))
	}

	btn := ui.ButtonBase(c.Key(fmt.Sprintf("pr-row-%s-%s", group, key))).FillWidth().
		Padding(theme.Space6, theme.Space8).Radius(pal.RBtn).Cursor(ui.CursorPointer).
		Label(fmt.Sprintf("%s #%d %s", item.RepoFullName, item.Number, item.Title))

	bg, dotRingBg := ui.Transparent, pal.Shell
	if btn.Pressed() {
		bg, dotRingBg = pal.Elevated, pal.Elevated
	} else if selected || btn.Hovered() {
		bg, dotRingBg = pal.CardHover, pal.CardHover
	} else if hasHL {
		alpha := theme.Lerp(0.10, 0.16, pal.DarkMix)
		bg = pal.Accent.Alpha(alpha)
		dotRingBg = pal.Shell.MixOklab(pal.Accent, alpha)
	}
	pal.Hover(btn.Background(bg))

	stIcon, stColor := prStatusIconAndColor(pal, item)
	relTime := ""
	if !item.UpdatedAt.IsZero() {
		relTime = kit.SessionAgeFor(m, item.UpdatedAt, now)
	}

	btn.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space10).Children(func() {
			// 左侧 22×22 状态图标 + 右下角检查圆点（带行底色描边）
			ui.Box(c).Size(22, 22).Center().Shrink(0).Children(func() {
				ui.Icon(c, stIcon).Size(14, 14).TextColor(stColor)
				if item.Checks != forge.CheckNone {
					ui.Box(c).Absolute().Right(-2).Bottom(-2).Size(10, 10).Radius(5).
						Background(dotRingBg).Center().Children(func() {
						ui.Box(c).Size(6, 6).Radius(3).Background(prCheckDotColor(pal, item.Checks))
					})
				}
			})

			ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
					ui.Text(c, item.Title).FontSize(theme.FontSmall).FontWeight(theme.WeightRegular).
						TextColor(pal.Ink).SingleLine().Grow(1).MinWidth(0)
					if unreadDot && hasHL {
						ui.Box(c).Size(5, 5).Radius(3).Background(pal.Accent).Shrink(0)
					}
					if relTime != "" {
						ui.Text(c, relTime).FontSize(theme.FontLabel).FontFeatures("tnum").
							TextColor(pal.InkFaint).SingleLine().Shrink(0)
					}
				})
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
					p.buildAvatar(c, pal, item.Author, item.AuthorAvatar, item.BaseURL, 13)
					ui.Text(c, item.RepoFullName).FontSize(theme.FontCaption).TextColor(pal.InkFaint).
						SingleLine().MaxWidthPercent(46).Shrink(0)
					if item.HeadBranch != "" {
						ui.Text(c, item.HeadBranch).Font("monospace").FontSize(theme.FontLabel).
							TextColor(pal.InkFaint).SingleLine().Grow(1).MinWidth(0)
					} else {
						ui.Spacer(c)
					}
					switch strings.ToUpper(item.ReviewState) {
					case "APPROVED":
						ui.Icon(c, icons.Check).Size(11, 11).TextColor(pal.Ok).Shrink(0)
					case "CHANGES_REQUESTED":
						ui.Icon(c, icons.TriangleAlert).Size(11, 11).TextColor(pal.Danger).Shrink(0)
					}
					if item.Additions > 0 || item.Deletions > 0 {
						display.DiffStat(c, pal, item.Additions, item.Deletions, theme.FontLabel, 4, false, false)
					}
				})
			})
		})
	})

	prCopy := item
	btn.OnClick(func() { p.selectPR(c, prCopy, true) })
}
