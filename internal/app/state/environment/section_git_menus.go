// section_git_menus.go 渲染环境卡片 Git 分支搜索切换菜单、Git 快捷操作下拉菜单与默认分支推送二次确认弹窗。
package environment

import (
	"fmt"
	"slices"
	"strings"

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

func buildBranchPopover(c *ui.Context, p theme.Palette, m locales.Messages, st *State, host Host) {
	cwd := strings.TrimSpace(host.CWD)
	if cwd == "" || !host.GitIsRepo || strings.TrimSpace(host.GitRepoProblem) != "" {
		st.BranchMenu = false
		st.BranchFocus = false
		return
	}

	if st.BranchFocus {
		st.BranchFocus = false
		st.BranchSearch.Focus(c)
	}

	closeMenu := func() {
		st.BranchMenu = false
		st.BranchFocus = false
		st.BranchQuery = ""
		st.BranchSearch.CancelFocus(c)
	}

	menuW := overlay.PopoverWidthWide
	if r := st.BranchAnchor.Bounds(c); r.W > 0 {
		menuW = max(overlay.PopoverWidthDefault, r.W)
	}

	currentBranch := ""
	if host.GitStatus != nil {
		currentBranch = strings.TrimSpace(host.GitStatus.Branch)
	}
	list := host.GitBranches
	needle := strings.ToLower(strings.TrimSpace(st.BranchQuery))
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

	sanitizedNew := SanitizeNewBranchName(st.BranchQuery)
	exactMatch := sanitizedNew != "" && list != nil &&
		(slices.Contains(list.Local, sanitizedNew) || slices.Contains(list.Remote, sanitizedNew))
	canCreate := list != nil && sanitizedNew != "" && !exactMatch

	overlay.Popover(c, p, overlay.PopoverSpec{
		Key:          "env-branch-popover",
		AnchorHandle: st.BranchAnchor,
		Placement:    overlay.PlacementBottom,
		Align:        overlay.AlignStart,
		Width:        menuW,
		MaxHeight:    overlay.PopoverMaxHeight,
		Surface:      overlay.SurfaceMenu,
		Role:         ui.RoleMenu,
		Label:        m.BranchMenuLabel(),
		ScrollState:  &st.BranchScroll,
		HandleEscape: true,
		OnClose:      closeMenu,
		OnCard: func(card ui.Element) {
			if card.OverlayShortcut(0, ui.KeyEscape) {
				if st.BranchQuery != "" {
					st.BranchQuery = ""
					st.BranchScroll.Y = 0
				} else {
					closeMenu()
				}
			}
		},
		Header: func() {
			form.PopoverSearchBar(c, p, form.PopoverSearchSpec{
				BarKey:      "env-branch-search-bar",
				InputKey:    "env-branch-search-in",
				ClearKey:    "env-branch-search-clear",
				Query:       &st.BranchQuery,
				Handle:      &st.BranchSearch,
				Placeholder: m.BranchMenuSearchPlaceholder(),
				AutoFocus:   true,
				OnClear:     func() { st.BranchScroll.Y = 0 },
				OnEscape:    closeMenu,
			})
		},
		Body: func(ui.Element) {
			ui.Column(c).FillWidth().Gap(theme.Space2).Children(func() {
				if list == nil {
					renderBranchSkeleton(c, p)
					return
				}
				if len(local) == 0 && len(remote) == 0 && !canCreate {
					emptyText := m.BranchMenuNoMatch()
					if len(list.Local) == 0 && len(list.Remote) == 0 {
						emptyText = m.BranchMenuNotGitRepo()
					}
					overlay.MenuEmpty(c, p, emptyText)
					return
				}
				if canCreate {
					targetNew := sanitizedNew
					overlay.MenuItem(c, p, overlay.MenuItemSpec{
						Key:           "env-branch-create-" + targetNew,
						Title:         m.EnvGitCreateBranch(targetNew),
						Tooltip:       targetNew,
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
						overlay.MenuSeparator(c, p)
					}
				}
				for _, name := range local {
					renderEnvBranchItem(c, p, host, cwd, "env-branch-local-", name, name == currentBranch, closeMenu)
				}
				if len(remote) > 0 {
					overlay.MenuSection(c, p, "env-branch-remote-hdr", m.BranchMenuRemoteSection(), theme.Space6)
					for _, name := range remote {
						renderEnvBranchItem(c, p, host, cwd, "env-branch-remote-", name, false, closeMenu)
					}
				}
			})
		},
	})
}

func renderBranchSkeleton(c *ui.Context, p theme.Palette) {
	for i := range branchSkeletonRows {
		barW := float32(140 - i*16)
		ui.Row(c.Key(fmt.Sprintf("env-branch-skel-%d", i))).FillWidth().Height(30).
			Padding(0, theme.Space8).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(13, 13).Radius(p.RXS).Background(p.CardHover)
			ui.Box(c).Size(barW, 11).Radius(p.RXS).Background(p.CardHover)
		})
	}
}

func renderEnvBranchItem(c *ui.Context, p theme.Palette, host Host, cwd, keyPrefix, name string, isCurrent bool, closeMenu func()) {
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
	overlay.MenuItem(c, p, overlay.MenuItemSpec{
		Key:           keyPrefix + name,
		Title:         name,
		Tooltip:       name,
		Icon:          icons.GitBranch,
		IconSize:      branchMenuIconSize,
		IconSlotWidth: -1,
		TitleSize:     theme.FontSmall,
		Monospace:     true,
		Selected:      isCurrent,
		TrailingText:  syncText,
		TrailingSize:  branchMenuIconSize,
		OnClick: func() {
			closeMenu()
			if !isCurrent && host.OnSwitchBranch != nil {
				host.OnSwitchBranch(cwd, target)
			}
		},
	})
}

func buildGitActionsPopover(c *ui.Context, p theme.Palette, m locales.Messages, st *State, host Host) {
	cwd := strings.TrimSpace(host.CWD)
	if cwd == "" || !host.GitIsRepo || host.GitStatus == nil || strings.TrimSpace(host.GitRepoProblem) != "" {
		st.GitActionsMenu = false
		return
	}

	status := *host.GitStatus
	busy := st.GitWork.Busy()
	items := BuildGitMenuItems(status, busy, m)
	notice := gitActionsMenuNotice(status, m)

	menuW := overlay.PopoverWidthDefault
	if r := st.GitActionsAnchor.Bounds(c); r.W > 0 {
		menuW = r.W
	}

	overlay.Popover(c, p, overlay.PopoverSpec{
		Key:          "env-git-actions-popover",
		AnchorHandle: st.GitActionsAnchor,
		Placement:    overlay.PlacementBottom,
		Align:        overlay.AlignEnd,
		Width:        menuW,
		MaxHeight:    overlay.PopoverMaxHeight,
		Surface:      overlay.SurfaceMenu,
		Role:         ui.RoleMenu,
		Label:        m.EnvGitMoreActions(),
		OnClose: func() {
			st.GitActionsMenu = false
		},
		Body: func(ui.Element) {
			if notice != "" {
				renderGitMenuNotice(c, p, notice)
			}
			for _, item := range items {
				it := item
				btn := overlay.MenuItem(c, p, overlay.MenuItemSpec{
					Key:      "env-git-act-" + it.ID,
					Title:    it.Label,
					Icon:     gitActionSVG(it.Icon),
					IconSize: gitMenuIconSize,
					Disabled: it.Disabled,
					Tooltip:  it.DisabledReason,
					OnClick: func() {
						st.GitActionsMenu = false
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

func renderGitMenuNotice(c *ui.Context, p theme.Palette, notice string) {
	ui.Row(c.Key("env-git-menu-notice")).FillWidth().Padding(theme.Space6, theme.Space8).
		Margin(0, 0, theme.Space4, 0).Gap(theme.Space6).AlignItems(ui.Start).
		Radius(overlay.PopoverRowRadius(p)).Background(p.Warning.Alpha(0.10)).Children(func() {
		ui.Box(c).Padding(theme.Space2, 0, 0, 0).Shrink(0).Children(func() {
			ui.Icon(c, icons.TriangleAlert).Size(12, 12).TextColor(p.Warning)
		})
		ui.Text(c, notice).FontSize(theme.FontCaption).LineHeight(1.4).TextColor(p.Warning).Grow(1).MinWidth(0)
	})
}

func buildDefaultBranchConfirmDialog(c *ui.Context, p theme.Palette, m locales.Messages, st *State, host Host) {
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
	}
	onConfirm := func() {
		pending := confirm.Action
		st.GitWork.ConfirmDefault = nil
		if host.OnGitAction != nil {
			host.OnGitAction(cwd, pending, "")
		}
	}

	overlay.ModalDialog(c, p, overlay.ModalDialogSpec{
		DialogKey: "env-git-default-confirm",
		Label:     title,
		Width:     defaultBranchDlgW,
		OnClose:   onCancel,
		Body: func() {
			ui.Column(c).FillWidth().Padding(theme.Space20, theme.Space20, 0, theme.Space20).Gap(theme.Space8).Children(func() {
				ui.Text(c, title).FontSize(theme.FontTitle).FontWeight(theme.WeightMedium).TextColor(p.Ink)
				ui.Text(c, detail).FontSize(theme.FontControl).LineHeight(1.5).TextColor(p.InkMuted)
			})
			ui.Row(c).FillWidth().Padding(theme.Space20).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
				ui.Spacer(c)
				overlay.DialogActionButton(c, p, "env-git-default-cancel", m.CommonCancel(), overlay.DialogToneSecondary, false, onCancel)
				overlay.DialogActionButton(c, p, "env-git-default-ok", m.EnvGitDefaultBranchConfirm(), overlay.DialogTonePrimary, false, onConfirm)
			})
		},
	})
}
