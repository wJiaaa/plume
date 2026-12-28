// list.go 渲染工作树设置页的受管工作树清单与每行目录定位/删除两个标准操作钮。
package worktree

import (
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (st *settingsViewState) buildSettingsManagedList(r ui.Reader[theme.Palette]) {
	lineSoft := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })
	cardStyle := theme.StyleOf(r, func(cur theme.Palette) s.Attr {
		return s.Of(s.Radius(cur.RCard), s.Background(cur.SettingsCard), s.BorderColor(cur.SettingsCardBorder), theme.CardShadowAttr(cur.DarkMix))
	})

	snapMemo := ui.NewMemo(func() *[]ManagedItem {
		_ = st.revSig.Get()
		cp := append([]ManagedItem(nil), st.items...)
		return &cp
	})
	idsMemo := ui.NewMemoFunc(func() []string {
		items := *snapMemo.Get()
		ids := make([]string, len(items))
		for i, it := range items {
			ids[i] = it.SessionID
		}
		return ids
	}, slices.Equal)
	lookupItem := func(id string) (ManagedItem, int, bool) {
		items := *snapMemo.Get()
		for i, it := range items {
			if it.SessionID == id {
				return it, i, true
			}
		}
		return ManagedItem{}, -1, false
	}

	ui.Column().Key("wt-settings-list-sec").Style(s.Width(s.Fill), s.Gap(theme.Space10)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
			ui.Text(locales.WtSettingsListTitle).Style(
				s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightSemibold), s.TextColor(s.Palette.Text), s.Grow(1), s.MinWidth(0),
			)
			action.Button(action.ButtonSpec{
				Key:      "wt-settings-refresh",
				Label:    locales.WtSettingsRefresh,
				Icon:     icons.RefreshCw,
				Tone:     action.ToneGhost,
				Size:     action.SizeXS,
				Disabled: st.loadingListSig.Get,
				OnClick: func() {
					st.loadList(true)
				},
			})
		})

		ui.Show(func() bool { return len(idsMemo.Get()) == 0 }, func() {
			ui.Box().Style(
				s.Width(s.Fill), s.Padding(theme.Space20), s.BorderWidth(1), cardStyle,
				s.Align(s.Center), s.Justify(s.Center),
			).Children(func() {
				ui.Text(locales.WtSettingsListEmpty).Style(
					s.FontSize(theme.FontCaption), s.TextColor(s.Palette.TextMuted),
				)
			})
		})

		ui.Show(func() bool { return len(idsMemo.Get()) > 0 }, func() {
			ui.Column().Style(s.Width(s.Fill), s.BorderWidth(1), s.Overflow(s.Clip), cardStyle).Children(func() {
				ui.For(idsMemo, func(id string) string { return id }, func(sessionID string) {
					showDivider := func() bool {
						_, idx, ok := lookupItem(sessionID)
						return ok && idx > 0
					}
					ui.Show(showDivider, func() {
						ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(lineSoft))
					})
					st.buildManagedWorktreeRow(r, sessionID, lookupItem)
				})
			})
		})
	})
}

func (st *settingsViewState) buildManagedWorktreeRow(
	r ui.Reader[theme.Palette],
	sessionID string,
	lookup func(string) (ManagedItem, int, bool),
) {
	var initItem ManagedItem
	found := ui.Untrack(func() bool {
		var ok bool
		initItem, _, ok = lookup(sessionID)
		return ok
	})
	if !found {
		return
	}
	readItem := func() ManagedItem {
		if cur, _, ok := lookup(sessionID); ok {
			return cur
		}
		return initItem
	}

	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	statusColFn := func() s.Color {
		return resolveManagedStatusColor(readItem(), r)
	}

	ui.Row().Key("wt-list-row-"+sessionID).Style(
		s.Width(s.Fill), s.Padding(10, 12), s.Gap(10), s.Align(s.Center),
	).Children(func() {
		ui.Icon(icons.GitFork).Style(s.Width(14), s.Height(14), s.TextColor(statusColFn), s.NoShrink(true))
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Text(func() string {
					it := readItem()
					return projectDisplayName(it.ProjectName, it.Record.Project, it.Record.RepoRoot)
				}).Style(
					s.FontSize(12.5), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text), s.SingleLine(true), s.NoShrink(true),
				)
				ui.Text(func() string {
					it := readItem()
					return firstNonEmpty(it.Record.Branch, it.SessionID)
				}).Style(
					s.Font("monospace"), s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				)
			})
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text(func() string {
					it := readItem()
					if strings.TrimSpace(it.Record.Error) != "" && !it.Record.HasActiveWorktree() {
						return strings.TrimSpace(it.Record.Error)
					}
					return firstNonEmpty(it.Record.Root, it.Record.CWD)
				}).Style(
					s.Font("monospace"), s.FontSize(11), s.TextColor(inkFaint), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				).Tooltip(func() string {
					it := readItem()
					return firstNonEmpty(it.Record.Root, it.Record.CWD, it.Record.Error)
				})
				ui.Text(func() string {
					return managedStatusText(readItem())
				}).Style(s.FontSize(11), s.TextColor(statusColFn), s.SingleLine(true), s.NoShrink(true))
				ui.Show(func() bool { return readItem().Probe.UnmergedCount > 0 }, func() {
					ui.Text(func() string {
						return locales.WtSettingsStatusUnmerged(readItem().Probe.UnmergedCount)
					}).Style(s.FontSize(11), s.TextColor(s.Palette.Warning), s.SingleLine(true), s.NoShrink(true))
				})
			})
		})
		st.buildManagedRowActions(sessionID, readItem)
	})
}

func (st *settingsViewState) buildManagedRowActions(
	sessionID string,
	readItem func() ManagedItem,
) {
	isRowBusy := func() bool {
		return st.rowBusySig.Get() == sessionID
	}

	ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.Gap(4)).Children(func() {
		action.IconButton(action.IconSpec{
			Key:        "wt-row-reveal-" + sessionID,
			Icon:       icons.FolderOpen,
			Label:      revealMenuLabel,
			Tooltip:    revealMenuLabel,
			Size:       26,
			IconSize:   13,
			ShrinkZero: true,
			Disabled: func() bool {
				it := readItem()
				return st.host.RevealRoot == nil || !it.Probe.Exists || firstNonEmpty(it.Record.Root, it.Record.CWD) == ""
			},
			OnClick: func() {
				st.runRowReveal(sessionID)
			},
		})
		action.IconButton(action.IconSpec{
			Key:        "wt-row-del-" + sessionID,
			Icon:       icons.Trash2,
			Label:      locales.WtSettingsDeleteConfirmTitle,
			Tooltip:    locales.WtSettingsDeleteConfirmTitle,
			Size:       26,
			IconSize:   13,
			Tone:       action.IconToneDangerHover,
			ShrinkZero: true,
			Disabled:   isRowBusy,
			OnClick: func() {
				// 打开确认框瞬间按值冻结当前目标会话记录，后续切会话或列表刷新不得变更已锁定目标。
				cp := ui.Untrack(readItem)
				st.cleanConfirm = nil
				st.deleteConfirm = &cp
				st.bumpOverlay()
			},
		})
	})
}
