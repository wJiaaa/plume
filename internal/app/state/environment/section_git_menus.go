// section_git_menus.go 渲染环境卡片 Git 分支搜索切换菜单、Git 快捷操作下拉菜单与默认分支推送二次确认弹窗。
package environment

import (
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	gitMenuIconSize    float32 = 14
	branchMenuIconSize float32 = 13
	branchSkeletonRows         = 5
	defaultBranchDlgW  float32 = 420
)

func buildBranchPopover(m locales.Messages, st *State, host Host) {
	cwd := strings.TrimSpace(host.CWD)
	if cwd == "" || !host.GitIsRepo || strings.TrimSpace(host.GitRepoProblem) != "" {
		ui.Current().Post(func() {
			st.BranchMenu = false
			st.BranchFocus = false
			st.Touch()
		})
		return
	}

	closeMenu := func() {
		st.BranchMenu = false
		st.BranchFocus = false
		st.SetBranchQuery("")
		st.Touch()
	}

	currentBranch := ""
	if host.GitStatus != nil {
		currentBranch = strings.TrimSpace(host.GitStatus.Branch)
	}
	querySig := st.BranchQuerySignal()
	scrollSt := st.EnsureBranchScroll()

	overlay.Popover(overlay.PopoverSpec{
		Key:            "env-branch-popover",
		Anchor:         st.BranchAnchor,
		Placement:      overlay.PlacementBottom,
		Align:          overlay.AlignStart,
		Width:          overlay.PopoverWidthWide,
		MinWidth:       overlay.PopoverWidthDefault,
		WidthMode:      overlay.WidthMatchAnchor,
		MaxHeight:      overlay.PopoverMaxHeight,
		Surface:        overlay.SurfaceMenu,
		SwallowOutside: true,
		Role:           ui.RoleMenu,
		Label:          func() string { return m.BranchMenuLabel() },
		ScrollState:    scrollSt,
		HandleEscape:   true,
		OnClose:        closeMenu,
		OnCard: func(card ui.Element) {
			card.OverlayShortcut(0, ui.KeyEscape, func() {
				if querySig.Peek() != "" {
					st.SetBranchQuery("")
					scrollSt.ScrollTo(0, 0)
				} else {
					closeMenu()
				}
			})
		},
		Header: func() {
			form.PopoverSearchBar(form.PopoverSearchSpec{
				BarKey:      "env-branch-search-bar",
				InputKey:    "env-branch-search-in",
				ClearKey:    "env-branch-search-clear",
				Query:       querySig,
				Ref:         &st.BranchSearch,
				Placeholder: func() string { return m.BranchMenuSearchPlaceholder() },
				AutoFocus:   true,
				OnChange: func(q string) {
					st.BranchQuery = q
				},
				OnClear:  func() { scrollSt.ScrollTo(0, 0) },
				OnEscape: closeMenu,
			})
		},
		Body: func(ui.Element) {
			type branchMenuKey struct {
				query    string
				ver      uint64
				list     *gitutil.BranchList
				localN   int
				remoteN  int
				firstLoc string
			}
			ui.DynamicOn(func() branchMenuKey {
				rawQuery := querySig.Get()
				ver := st.Version()
				var list *gitutil.BranchList
				if host.GitBranches != nil {
					list = host.GitBranches()
				}
				var localN, remoteN int
				var firstLoc string
				if list != nil {
					localN, remoteN = len(list.Local), len(list.Remote)
					if localN > 0 {
						firstLoc = list.Local[0]
					}
				}
				return branchMenuKey{query: rawQuery, ver: ver, list: list, localN: localN, remoteN: remoteN, firstLoc: firstLoc}
			}, func(k branchMenuKey) {
				rawQuery := k.query
				list := k.list
				needle := strings.ToLower(strings.TrimSpace(rawQuery))
				match := func(name string) bool {
					return needle == "" || strings.Contains(strings.ToLower(name), needle)
				}
				var local, remote []string
				if list != nil {
					for _, name := range list.Local {
						if match(name) {
							local = append(local, name)
						}
					}
					for _, name := range list.Remote {
						if match(name) {
							remote = append(remote, name)
						}
					}
				}
				sanitizedNew := SanitizeNewBranchName(rawQuery)
				exactMatch := sanitizedNew != "" && list != nil &&
					(slices.Contains(list.Local, sanitizedNew) || slices.Contains(list.Remote, sanitizedNew))
				canCreate := list != nil && sanitizedNew != "" && !exactMatch

				ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space2)).Children(func() {
					if list == nil {
						renderBranchSkeleton()
						return
					}
					if len(local) == 0 && len(remote) == 0 && !canCreate {
						emptyText := m.BranchMenuNoMatch()
						if len(list.Local) == 0 && len(list.Remote) == 0 {
							emptyText = m.BranchMenuNotGitRepo()
						}
						overlay.MenuEmpty(emptyText)
						return
					}
					if canCreate {
						targetNew := sanitizedNew
						overlay.MenuItem(overlay.MenuItemSpec{
							Key:           "env-branch-create-" + targetNew,
							Title:         func() string { return m.EnvGitCreateBranch(targetNew) },
							Tooltip:       func() string { return targetNew },
							Icon:          icons.Plus,
							IconSize:      branchMenuIconSize,
							IconSlotWidth: -1,
							TitleSize:     theme.FontSmall,
							OnClick: func() {
								closeMenu()
								if host.OnCreateBranch != nil {
									host.OnCreateBranch(cwd, targetNew)
								}
							},
						})
						if len(local) > 0 || len(remote) > 0 {
							overlay.MenuSeparator()
						}
					}
					for _, name := range local {
						renderEnvBranchItem(host, cwd, "env-branch-local-", name, name == currentBranch, closeMenu)
					}
					if len(remote) > 0 {
						overlay.MenuSection("env-branch-remote-hdr", m.BranchMenuRemoteSection(), theme.Space6)
						for _, name := range remote {
							renderEnvBranchItem(host, cwd, "env-branch-remote-", name, false, closeMenu)
						}
					}
				})
			})
		},
	})
}

func renderBranchSkeleton() {
	r := theme.Reader()
	skelAttr := theme.StyleOf(r, func(cur theme.Palette) s.Attr { return s.Of(s.Radius(cur.RXS), s.Background(cur.CardHover)) })
	for i := range branchSkeletonRows {
		barW := float32(140 - i*16)
		ui.Row().Key(fmt.Sprintf("env-branch-skel-%d", i)).Style(
			s.Width(s.Fill), s.Height(30), s.Padding(0, theme.Space8), s.Gap(theme.Space8), s.Align(s.Center),
		).Children(func() {
			ui.Box().Style(s.Width(13), s.Height(13), skelAttr)
			ui.Box().Style(s.Width(barW), s.Height(11), skelAttr)
		})
	}
}

func renderEnvBranchItem(host Host, cwd, keyPrefix, name string, isCurrent bool, closeMenu func()) {
	target := name
	syncText := ""
	if isCurrent && host.GitStatus != nil {
		var parts []string
		if host.GitStatus.Ahead > 0 {
			parts = append(parts, fmt.Sprintf("↑%d", host.GitStatus.Ahead))
		}
		if host.GitStatus.Behind > 0 {
			parts = append(parts, fmt.Sprintf("↓%d", host.GitStatus.Behind))
		}
		syncText = strings.Join(parts, " ")
	}
	overlay.MenuItem(overlay.MenuItemSpec{
		Key:           keyPrefix + name,
		Title:         func() string { return target },
		Tooltip:       func() string { return target },
		Icon:          icons.GitBranch,
		IconSize:      branchMenuIconSize,
		IconSlotWidth: -1,
		TitleSize:     theme.FontSmall,
		Monospace:     true,
		Selected:      func() bool { return isCurrent },
		TrailingText:  func() string { return syncText },
		TrailingSize:  branchMenuIconSize,
		OnClick: func() {
			closeMenu()
			if !isCurrent && host.OnSwitchBranch != nil {
				host.OnSwitchBranch(cwd, target)
			}
		},
	})
}

func buildGitActionsPopover(m locales.Messages, st *State, host Host) {
	cwd := strings.TrimSpace(host.CWD)
	if cwd == "" || !host.GitIsRepo || host.GitStatus == nil || strings.TrimSpace(host.GitRepoProblem) != "" {
		ui.Current().Post(func() {
			st.GitActionsMenu = false
			st.Touch()
		})
		return
	}

	status := *host.GitStatus
	busy := st.GitWork.Busy()
	items := BuildGitMenuItems(status, busy, m)
	notice := gitActionsMenuNotice(status, m)

	overlay.Popover(overlay.PopoverSpec{
		Key:            "env-git-actions-popover",
		Anchor:         st.GitActionsAnchor,
		Placement:      overlay.PlacementBottom,
		Align:          overlay.AlignEnd,
		Width:          overlay.PopoverWidthDefault,
		WidthMode:      overlay.WidthMatchAnchor,
		MaxHeight:      overlay.PopoverMaxHeight,
		Surface:        overlay.SurfaceMenu,
		SwallowOutside: true,
		Role:           ui.RoleMenu,
		Label:          func() string { return m.EnvGitMoreActions() },
		OnClose: func() {
			st.GitActionsMenu = false
			st.Touch()
		},
		Body: func(ui.Element) {
			if notice != "" {
				renderGitMenuNotice(notice)
			}
			for _, item := range items {
				it := item
				btn := overlay.MenuItem(overlay.MenuItemSpec{
					Key:      "env-git-act-" + it.ID,
					Title:    func() string { return it.Label },
					Icon:     gitActionSVG(it.Icon),
					IconSize: gitMenuIconSize,
					Disabled: it.Disabled,
					Tooltip:  func() string { return it.DisabledReason },
					OnClick: func() {
						st.GitActionsMenu = false
						st.Touch()
						if it.ID == "commit" {
							if host.OnOpenCommitDialog != nil {
								host.OnOpenCommitDialog(cwd)
							}
							return
						}
						triggerEnvGitAction(st, host, cwd, it.Action)
					},
				})
				if it.Disabled && it.DisabledReason != "" {
					btn.Tooltip(it.DisabledReason)
				}
			}
		},
	})
}

func gitActionsMenuNotice(st gitutil.Status, m locales.Messages) string {
	switch {
	case st.RemoteState == gitutil.RemoteDetached:
		return m.EnvGitDetachedNotice()
	case st.RemoteState == gitutil.RemoteInProgress:
		return m.GitSyncFinishFirst()
	case !HasWorkingChanges(st) && st.Behind > 0 && effectiveAhead(st) == 0:
		return m.EnvGitBehindBanner(st.Behind)
	default:
		return ""
	}
}

func renderGitMenuNotice(notice string) {
	r := theme.Reader()
	warnCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Warning })
	ui.Row().Key("env-git-menu-notice").Style(
		s.Width(s.Fill), s.Padding(theme.Space6, theme.Space8),
		s.Margin(0, 0, theme.Space4, 0), s.Gap(theme.Space6), s.Align(s.Start),
		s.Radius(overlay.PopoverRowRadius()),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Background(cur.Warning.Alpha(0.10)))
		}),
	).Children(func() {
		ui.Box().Style(s.Padding(theme.Space2, 0, 0, 0), s.NoShrink(true)).Children(func() {
			ui.Icon(icons.TriangleAlert).Style(s.Width(12), s.Height(12), s.TextColor(warnCol))
		})
		ui.Text(notice).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(warnCol), s.Grow(1), s.MinWidth(0))
	})
}

func buildDefaultBranchConfirmDialog(m locales.Messages, st *State, host Host) {
	confirm := st.GitWork.ConfirmDefault
	if confirm == nil {
		return
	}
	cwd := strings.TrimSpace(host.CWD)
	title := m.EnvGitDefaultBranchTitle()
	detail := m.EnvGitDefaultBranchPushBody(confirm.Branch)
	if confirm.IncludesCommit {
		detail = m.EnvGitDefaultBranchCommitPushBody(confirm.Branch)
	}
	onCancel := func() {
		st.GitWork.ConfirmDefault = nil
		st.Touch()
	}
	onConfirm := func() {
		pending := confirm.Action
		st.GitWork.ConfirmDefault = nil
		st.Touch()
		if host.OnGitAction != nil {
			host.OnGitAction(cwd, pending, "")
		}
	}

	r := theme.Reader()
	overlay.ModalDialog(overlay.ModalDialogSpec{
		DialogKey: "env-git-default-confirm",
		Label:     func() string { return title },
		Width:     defaultBranchDlgW,
		OnClose:   onCancel,
		Body: func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(theme.Space20, theme.Space20, 0, theme.Space20), s.Gap(theme.Space8)).Children(func() {
				ui.Text(title).Style(s.FontSize(theme.FontTitle), s.FontWeight(theme.WeightMedium), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })))
				ui.Text(detail).Style(s.FontSize(theme.FontControl), s.LineHeight(1.5), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })))
			})
			ui.Row().Style(s.Width(s.Fill), s.Padding(theme.Space20), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
				ui.Spacer()
				overlay.DialogActionButton("env-git-default-cancel", m.CommonCancel(), overlay.DialogToneSecondary, false, onCancel)
				overlay.DialogActionButton("env-git-default-ok", m.EnvGitDefaultBranchConfirm(), overlay.DialogTonePrimary, false, onConfirm)
			})
		},
	})
}
