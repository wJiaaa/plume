// panel_git_branch_rows.go 渲染分支视图的分组标题、工作区检出行、分支操作行、提交弹窗浮层及静默 fetch 取消控制。
package git

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func buildGitPlainGroupHeader(label string, count int, p theme.Palette, actions func()) {
	ui.Row().Style(s.Width(s.Fill), s.Padding(8, 6, 4, 6), s.Gap(6), s.Align(s.Center)).Children(func() {
		ui.Text(label).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(p.InkFaint), s.SingleLine(true), s.NoShrink(true))
		ui.Text(fmt.Sprintf("%d", count)).Style(s.FontSize(12), s.FontFeatures("tnum"), s.TextColor(p.InkFaint), s.SingleLine(true), s.NoShrink(true))
		ui.Spacer().Style(s.MinWidth(4))
		if actions != nil {
			ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.Gap(2)).Children(actions)
		}
	})
}

func (a *view) buildGitCheckoutRow(key string, st *state.GitPanelState, entry gitutil.WorktreeRef, p theme.Palette, m locales.Messages) {
	here := entry.Path == st.Status.Root || entry.Path == st.Cwd
	row := ui.ButtonBase().Key(key).Group().Style(
		s.Width(s.Fill), s.Padding(4, 6), s.Radius(p.RBtn), s.Cursor(s.CursorPointer),
		s.Background(s.Transparent), s.Hover(s.Background(p.CardHover)), theme.HoverAttr(p.Animating),
	).Label(entry.Label).Tooltip(entry.Path)

	textCol, markCol, branchCol := p.InkMuted, p.InkFaint, p.InkFaint
	if here {
		textCol, markCol, branchCol = p.Accent, p.Accent, p.Accent
	}
	ic := icons.FolderGit2
	if entry.IsWorktree {
		ic = icons.GitBranchPlus
	}
	brText := entry.Branch
	if brText == "" {
		brText = m.GitSyncDetached()
	}
	row.Children(func() {
		nameAttrs := []s.Attr{s.FontSize(13), s.TextColor(textCol), s.SingleLine(true), s.Grow(1), s.MinWidth(0)}
		if !here {
			nameAttrs = append(nameAttrs, s.GroupHover(s.TextColor(p.Ink)))
		}
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
			ui.Icon(ic).Style(s.Width(12), s.Height(12), s.TextColor(markCol), s.NoShrink(true))
			ui.Text(entry.Label).Style(nameAttrs...)
			ui.Text(brText).Style(s.FontSize(12), s.TextColor(branchCol), s.SingleLine(true), s.MaxWidth(150), s.NoShrink(true))
		})
	})
	row.OnClick(func() {
		if !here {
			a.switchGitPanelCWD(st, entry.Path)
		}
	})
}

func (a *view) buildGitBranchRow(tabID int, st *state.GitPanelState, name string, current, remote bool, headBranch string, p theme.Palette, m locales.Messages) {
	scope := "l"
	if remote {
		scope = "r"
	}
	rowKey := fmt.Sprintf("git-br-%d-%s-%s", tabID, scope, name)
	hovered := ui.NewSignal(false)
	row := ui.Row().Key(rowKey).Group().Style(
		s.Width(s.Fill), s.Height(30), s.Padding(0, 6), s.Radius(p.RSM),
		s.Align(s.Center), s.Gap(6),
		s.Background(s.Transparent), s.Hover(s.Background(p.CardHover)), theme.HoverAttr(p.Animating),
	)
	row.OnHover(func(in bool) { hovered.Set(in) })

	markCol, nameCol := p.InkFaint, p.InkMuted
	if current {
		markCol, nameCol = p.Accent, p.Ink
	}
	branchCopy := name
	row.Children(func() {
		ui.Icon(icons.GitBranch).Style(s.Width(12), s.Height(12), s.TextColor(markCol), s.NoShrink(true))
		nameAttrs := []s.Attr{s.FontSize(13), s.TextColor(nameCol), s.SingleLine(true), s.Grow(1), s.MinWidth(0)}
		if !current {
			nameAttrs = append(nameAttrs, s.GroupHover(s.TextColor(p.Ink)))
		}
		ui.Text(branchCopy).Style(nameAttrs...)

		if current {
			ui.Text(m.GitBranchesCurrent()).Style(s.FontSize(12), s.TextColor(p.InkFaint), s.SingleLine(true), s.NoShrink(true))
			return
		}
		ui.Show(hovered, func() {
			ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.Gap(2)).Children(func() {
				if headBranch != "" && headBranch != branchCopy {
					kit.IconButton(p, kit.IconButtonSpec{
						Key: rowKey + "-cmp", Icon: icons.GitCompare,
						Label: m.GitBranchesCompare(), Tooltip: m.GitBranchesCompare(),
						Size: 22, IconSize: 12, Radius: p.RBtn, ShrinkZero: true,
						OnClick: func() { a.startGitBranchCompare(st, branchCopy, headBranch) },
					})
				}
				if !remote {
					kit.IconButton(p, kit.IconButtonSpec{
						Key: rowKey + "-del", Icon: icons.Trash2,
						Label: m.GitBranchesDelete(), Tooltip: m.GitBranchesDelete(),
						Size: 22, IconSize: 12, Radius: p.RBtn, Tone: kit.IconToneDangerHover, Disabled: st.Busy, ShrinkZero: true,
						OnClick: func() {
							st.DeleteBranchConfirm = branchCopy
							a.Signals.Notify(kit.DomainOverlays)
						},
					})
				}
				swIcon, swTip := icons.ArrowRightLeft, m.GitBranchesSwitchTo()
				if remote {
					swIcon, swTip = icons.GitPullRequestArrow, m.GitBranchesCheckoutRemote()
				}
				kit.IconButton(p, kit.IconButtonSpec{
					Key: rowKey + "-sw", Icon: swIcon, Label: swTip, Tooltip: swTip,
					Size: 22, IconSize: 13, Radius: p.RBtn, Disabled: st.Busy, ShrinkZero: true,
					OnClick: func() {
						a.runGitMutation(st, swTip, func(ctx context.Context, root string) error {
							return gitutil.SwitchBranch(ctx, root, branchCopy)
						}, func() {
							a.loadGitBranches(st, true)
						})
					},
				})
			})
		})
	})
}

func (a *view) buildGitCommitTargetBranchRow(tabID int, st *state.GitPanelState, newBrSig *ui.Signal[string], branch string, disabled func() bool, p theme.Palette, m locales.Messages) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
		ui.Text(m.GitCommitTo()).Style(s.FontSize(12.5), s.TextColor(p.InkMuted), s.SingleLine(true), s.NoShrink(true))
		ui.DynamicOn(func() bool {
			_ = a.Signals.Watch(kit.DomainOverlays)
			return st.CommitTargetNew
		}, func(targetNew bool) {
			if targetNew {
				ui.Row().Style(
					s.Grow(1), s.MinWidth(0), s.Height(28), s.Padding(0, 6, 0, 8), s.Gap(6),
					s.Align(s.Center), s.Radius(p.RBtn), s.BorderWidth(1), s.BorderColor(p.LineFloat),
				).Children(func() {
					ui.Icon(icons.GitBranch).Style(s.Width(13), s.Height(13), s.TextColor(p.InkFaint), s.NoShrink(true))
					in := ui.TextInputBase(newBrSig).
						Placeholder(m.GitCommitNewBranchPlaceholder()).
						OnChange(func() { st.CommitNewBranch = newBrSig.Peek() }).
						OnTextKey(func(k ui.TextKey) bool {
							if k.Mods == 0 && k.Key == ui.KeyEscape {
								st.CommitTargetNew = false
								st.CommitNewBranch = ""
								a.Signals.Notify(kit.DomainOverlays)
								return true
							}
							return false
						})
					in.Key(fmt.Sprintf("git-new-br-in-%d", tabID)).Style(
						s.Grow(1), s.MinWidth(0), s.FontSize(13), s.TextColor(p.Ink), s.PlaceholderColor(p.InkFaint),
					).Label(m.GitCommitNewBranch()).Disabled(disabled).Ref(&st.CommitNewBranchInput)
					kit.IconButton(p, kit.IconButtonSpec{
						Key: fmt.Sprintf("git-new-br-cancel-%d", tabID), Icon: icons.Close,
						Label: m.CommonCancel(), Size: 20, IconSize: 12, Radius: p.RSM,
						OnClick: func() {
							st.CommitTargetNew = false
							st.CommitNewBranch = ""
							a.Signals.Notify(kit.DomainOverlays)
						},
					})
				})
				return
			}
			menuOpen := func() bool {
				_ = a.Signals.Watch(kit.DomainOverlays)
				return st.CommitBranchMenuOpen
			}
			brBtn := ui.ButtonBase().Key(fmt.Sprintf("git-target-br-%d", tabID)).Style(
				s.Height(26), s.Padding(0, 8), s.Radius(p.RBtn), s.Cursor(s.CursorPointer),
				s.Background(func() s.Color {
					if menuOpen() {
						return p.CardHover
					}
					return s.Transparent
				}),
				s.Hover(s.Background(p.CardHover)), theme.HoverAttr(p.Animating),
			).Disabled(disabled).Label(branch).Expanded(menuOpen).Ref(&st.CommitBranchAnchor)
			brBtn.Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(5)).Children(func() {
					ui.Icon(icons.GitBranch).Style(s.Width(13), s.Height(13), s.TextColor(p.InkFaint), s.NoShrink(true))
					ui.Text(branch).Style(s.FontSize(13), s.FontWeight(500), s.TextColor(p.Ink), s.SingleLine(true), s.MaxWidth(260))
					kit.DropdownChevron(fmt.Sprintf("git-cm-br-chev-%d", tabID), menuOpen, 12, p.InkMuted, p.Reduced)
				})
			})
			brBtn.OnClick(func() {
				st.CommitBranchMenuOpen = !st.CommitBranchMenuOpen
				a.Signals.Notify(kit.DomainOverlays)
			})
		})
	})
}

func (a *view) buildGitCommitDialogPopovers(tabID int, st *state.GitPanelState, branch string, p theme.Palette, m locales.Messages) {
	overlay.PopoverHost(p, func() bool {
		_ = a.Signals.Watch(kit.DomainOverlays)
		return st.CommitBranchMenuOpen
	}, overlay.PopoverHostOptions{}, func() {
		locals := st.Branches.Local
		if len(locals) == 0 && branch != "" {
			locals = []string{branch}
		}
		overlay.Popover(p, overlay.PopoverSpec{
			Key: fmt.Sprintf("git-cm-br-menu-%d", tabID), Anchor: st.CommitBranchAnchor,
			Placement: overlay.PlacementBottom, Align: overlay.AlignStart,
			Width: overlay.PopoverWidthDefault, MaxHeight: 260, Label: m.GitCommitTo(),
			OnClose: func() {
				st.CommitBranchMenuOpen = false
				a.Signals.Notify(kit.DomainOverlays)
			},
			Body: func(ui.Element) {
				overlay.MenuSection(p, "", m.GitCommitTo(), 4)
				for _, name := range locals {
					bName := name
					overlay.MenuItem(p, overlay.MenuItemSpec{
						Key: fmt.Sprintf("git-cm-br-%d-%s", tabID, bName), Title: bName,
						Icon: icons.GitBranch, IconSize: 12, Selected: bName == branch,
						OnClick: func() {
							st.CommitBranchMenuOpen = false
							st.CommitTargetNew = false
							a.Signals.Notify(kit.DomainOverlays)
							if bName == branch {
								return
							}
							a.runGitMutation(st, m.GitBranchesSwitchTo(), func(ctx context.Context, root string) error {
								return gitutil.SwitchBranch(ctx, root, bName)
							}, nil)
						},
					})
				}
				overlay.MenuSeparator(p)
				overlay.MenuItem(p, overlay.MenuItemSpec{
					Key: fmt.Sprintf("git-cm-br-new-%d", tabID), Title: m.GitCommitNewBranch(),
					Icon: icons.Plus, IconSize: 12,
					OnClick: func() {
						st.CommitBranchMenuOpen = false
						st.CommitTargetNew = true
						st.CommitNewBranch = ""
						a.Signals.Notify(kit.DomainOverlays)
						ui.Current().Post(func() {
							if st.CommitNewBranchInput.Valid() {
								st.CommitNewBranchInput.Focus()
							}
						})
					},
				})
			},
		})
	})

	overlay.PopoverHost(p, func() bool {
		_ = a.Signals.Watch(kit.DomainOverlays)
		return st.CommitLangMenuOpen
	}, overlay.PopoverHostOptions{}, func() {
		overlay.Popover(p, overlay.PopoverSpec{
			Key: fmt.Sprintf("git-cm-lang-menu-%d", tabID), Anchor: st.CommitLangAnchor,
			Placement: overlay.PlacementBottom, Align: overlay.AlignEnd, Width: 150, MaxHeight: 180,
			Label: m.GitP8CommitLangTitle(),
			OnClose: func() {
				st.CommitLangMenuOpen = false
				a.Signals.Notify(kit.DomainOverlays)
			},
			Body: func(ui.Element) {
				for _, choice := range []commitLangChoice{commitLangAuto, commitLangZh, commitLangEn} {
					ch := choice
					overlay.MenuItem(p, overlay.MenuItemSpec{
						Key:      fmt.Sprintf("git-cm-lang-%d-%s", tabID, string(ch)),
						Title:    commitLangLabel(ch, m),
						Selected: commitLangChoice(st.CommitLang) == ch,
						OnClick: func() {
							st.CommitLang = string(ch)
							st.CommitLangMenuOpen = false
							a.Signals.Notify(kit.DomainOverlays)
						},
					})
				}
			},
		})
	})
}

func (a *view) cancelSilentGitFetch(st *state.GitPanelState) {
	if st == nil {
		return
	}
	if st.SilentFetchCancel != nil {
		st.SilentFetchCancel()
		st.SilentFetchCancel = nil
	}
	if st.SilentFetching {
		st.SilentFetching = false
		a.Signals.Notify(kit.DomainPanel)
	}
}

// triggerSilentGitFetch 在面板打开或刷新后异步静默拉取远端跟踪计数，绑定独立取消句柄允许 UI 随时停止。
func (a *view) triggerSilentGitFetch(st *state.GitPanelState, root string) {
	if st == nil || strings.TrimSpace(root) == "" {
		return
	}
	rt := a.RT
	if !rt.HasDispatch() {
		return
	}
	baseCtx := rt.LifeCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	if baseCtx.Err() != nil {
		return
	}
	a.cancelSilentGitFetch(st)
	fetchCtx, cancel := context.WithCancel(baseCtx)
	st.SilentFetchCancel = cancel
	st.SilentFetching = true
	cleanRoot := filepath.Clean(root)
	rt.Spawn(func() {
		dist, ok := gitutil.SilentFetch(fetchCtx, cleanRoot)
		rt.Dispatch(func() {
			if fetchCtx.Err() == nil && st.SilentFetchCancel != nil {
				st.SilentFetchCancel = nil
				st.SilentFetching = false
			} else if fetchCtx.Err() != nil {
				st.SilentFetching = false
			}
			if !ok || fetchCtx.Err() != nil || !st.Status.IsRepo || filepath.Clean(st.Status.Root) != cleanRoot {
				a.Signals.Notify(kit.DomainPanel)
				return
			}
			if dist.Upstream != "" {
				st.Status.Upstream, st.Status.Ahead, st.Status.Behind = dist.Upstream, dist.Ahead, dist.Behind
				if st.Status.Unpushed != nil {
					v := dist.Ahead
					st.Status.Unpushed = &v
				}
				st.StatusRev++
				if a.Workspace.GitStatus != nil && filepath.Clean(a.Workspace.GitStatus.Root) == cleanRoot {
					cp := st.Status
					a.Workspace.GitStatus = &cp
				}
				if a.host.NotifyPopoutWindows != nil {
					a.host.NotifyPopoutWindows()
				}
			}
			a.Signals.Notify(kit.DomainPanel)
		})
	})
}

func (a *view) buildGitCommitGenButton(tabID int, st *state.GitPanelState, initGenCap commitGenPlan, genDisabled func() bool, p theme.Palette) {
	genLabel := "AI 生成"
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(ui.Current().Locale())), "en") {
		genLabel = "Generate"
	}
	genBtn := ui.ButtonBase().Key(fmt.Sprintf("git-cm-gen-%d", tabID)).Style(
		s.Height(24), s.Padding(0, 8), s.Radius(p.RSM), s.Cursor(s.CursorPointer),
		s.Background(func() s.Color {
			if genDisabled() {
				return p.Shell
			}
			return p.Card
		}),
		s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Hover(s.Background(p.CardHover)), theme.HoverAttr(p.Animating),
	).Disabled(genDisabled).Label(genLabel)
	if !initGenCap.canGenerate() {
		genBtn.Tooltip(initGenCap.reason)
	}
	genBtn.Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
			ui.Icon(icons.Sparkles).Style(s.Width(11.5), s.Height(11.5), s.TextColor(p.InkFaint), s.NoShrink(true))
			ui.Text(genLabel).Style(s.FontSize(11.5), s.TextColor(func() s.Color {
				if genDisabled() {
					return p.InkFaint
				}
				return p.InkMuted
			}), s.SingleLine(true))
		})
	})
	genBtn.OnClick(func() { a.generateCommitMessageIntoDialog(st) })
}
