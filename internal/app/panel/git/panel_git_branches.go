// panel_git_branches.go 渲染对齐 Electron BranchesView 的本地/远程分支列表、新建分支、删除与双分支 Diff 对比视图。
package git

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/enginecaps"
	"plume/internal/core/agent"
	llmops "plume/internal/core/llm/ops"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) loadGitBranches(st *state.GitPanelState, force bool) {
	if st == nil || !st.Status.IsRepo || st.Status.Root == "" {
		return
	}
	if !force && (st.BranchesLoaded || st.BranchesLoading) {
		return
	}
	st.BranchesLoading = true
	st.BranchesGen++
	gen := st.BranchesGen
	root := st.Status.Root
	update := a.RT.Dispatch
	go func() {
		list, err := gitutil.ListBranches(context.Background(), root)
		update(func() {
			if st.BranchesGen != gen {
				return
			}
			st.BranchesLoading = false
			st.BranchesLoaded = true
			if err != nil {
				st.Branches = gitutil.BranchList{}
				a.Signals.Notify(kit.DomainPanel)
				return
			}
			st.Branches = list
			a.Signals.Notify(kit.DomainPanel)
			if a.host.NotifyPopoutWindows != nil {
				a.host.NotifyPopoutWindows()
			}
		})
	}()
}

func (a *view) startGitBranchCompare(st *state.GitPanelState, base, head string) {
	if st == nil || !st.Status.IsRepo || st.Status.Root == "" || base == "" || head == "" {
		return
	}
	st.EnsureMaps()
	st.CompareBase = base
	st.CompareHead = head
	st.CompareLoading = true
	st.CompareFiles = nil
	st.CompareOpenFiles = map[string]bool{}
	st.CompareGen++
	a.Signals.Notify(kit.DomainPanel)
	gen := st.CompareGen
	root := st.Status.Root
	update := a.RT.Dispatch
	go func() {
		files, err := gitutil.RefDiffFiles(context.Background(), root, base, head)
		update(func() {
			if st.CompareGen != gen || st.CompareBase != base || st.CompareHead != head {
				return
			}
			st.CompareLoading = false
			if err != nil {
				st.CompareFiles = nil
				a.Signals.Notify(kit.DomainPanel)
				return
			}
			st.CompareFiles = files
			a.Signals.Notify(kit.DomainPanel)
			if a.host.NotifyPopoutWindows != nil {
				a.host.NotifyPopoutWindows()
			}
		})
	}()
}

func (a *view) toggleGitCompareFile(st *state.GitPanelState, base, head string, ch gitutil.RefFileChange) {
	st.EnsureMaps()
	key := "r:" + base + ".." + head + ":" + ch.Path
	if st.CompareOpenFiles[ch.Path] {
		delete(st.CompareOpenFiles, ch.Path)
		a.Signals.Notify(kit.DomainPanel)
		return
	}
	st.CompareOpenFiles[ch.Path] = true
	fileCopy := ch
	a.loadGitDiffCacheEntry(st, key, ch.Path, func(ctx context.Context, root string) (gitutil.FileDiffDetail, error) {
		return gitutil.RefFileDiffDetail(ctx, root, base, head, fileCopy)
	})
	a.Signals.Notify(kit.DomainPanel)
}

func (a *view) submitGitNewBranch(st *state.GitPanelState) {
	if st == nil {
		return
	}
	name := strings.TrimSpace(st.NewBranchName)
	if name == "" {
		return
	}
	a.runGitMutation(st, locales.GitBranchesNew(), func(ctx context.Context, root string) error {
		return gitutil.CreateBranch(ctx, root, name)
	}, func() {
		st.CreatingBranch = false
		st.NewBranchName = ""
		a.loadGitBranches(st, true)
	})
}

func (a *view) buildGitBranchesView(tab *state.PanelTab, st *state.GitPanelState, p theme.Palette) {
	c := ui.Current()
	m := locales.In(c.Locale())
	if !st.BranchesLoaded && !st.BranchesLoading {
		c.Post(func() { a.loadGitBranches(st, false) })
	}
	if st.BranchesLoading && len(st.Branches.Local) == 0 && len(st.Branches.Remote) == 0 {
		ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Text(m.CommonLoading()).Style(s.FontSize(12.5), s.TextColor(p.InkFaint))
		})
		return
	}

	sc := kit.EnsureScroll(&st.BranchesScroll)
	host := ui.Box().Key(fmt.Sprintf("git-br-wrap-%d", tab.Id)).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
	hostSize := host.Size()

	host.Children(func() {
		layout.NativeScroll(p, fmt.Sprintf("git-br-scroll-%d", tab.Id), sc, layout.NativeScrollOptions{
			Reduced: a.ReduceMotion() || p.Reduced, TopInset: 4, BottomInset: 4,
		}, func() {
			ui.DynamicOn(func() bool {
				return a.gitCanSplitWidth(hostSize.Get().Width)
			}, func(canSplit bool) {
				ui.Column().Key(fmt.Sprintf("git-br-list-%d", tab.Id)).Style(s.Width(s.Fill), s.Padding(4, 6, 10, 6)).Children(func() {
					if st.CompareBase != "" && st.CompareHead != "" {
						a.buildGitBranchCompareView(tab.Id, st, canSplit, p, m)
						return
					}
					a.buildGitBranchListView(tab.Id, st, p, m)
				})
			})
		}).Style(s.Width(s.Fill), s.Height(s.Fill))
		buildGitScrollFades(fmt.Sprintf("git-br-fade-%d", tab.Id), sc, hostSize, p.Shell, len(st.CompareOpenFiles) == 0)
	})
}

func (a *view) buildGitBranchCompareView(tabID int, st *state.GitPanelState, canSplit bool, p theme.Palette, m locales.Messages) {
	var totalAdd, totalRem int
	for _, f := range st.CompareFiles {
		totalAdd += f.Added
		totalRem += f.Removed
	}
	ui.Row().Key(fmt.Sprintf("git-cmp-head-%d", tabID)).Style(
		s.Width(s.Fill), s.Padding(6, 4, 8, 4), s.Gap(6), s.Margin(0, 0, 4, 0),
		s.Align(s.Center), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.LineSoft),
	).Children(func() {
		kit.IconButton(p, kit.IconButtonSpec{
			Key: fmt.Sprintf("git-cmp-back-%d", tabID), Icon: icons.ArrowLeft,
			Label: m.GitBranchesBack(), Tooltip: m.GitBranchesBack(),
			Size: 22, IconSize: 13, Radius: p.RBtn, ShrinkZero: true,
			OnClick: func() {
				st.CompareBase = ""
				st.CompareHead = ""
				st.CompareFiles = nil
				a.Signals.Notify(kit.DomainPanel)
			},
		})
		ui.Text(st.CompareBase).Style(s.FontSize(13), s.TextColor(p.Ink), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
		ui.Text("→").Style(s.FontSize(12.5), s.TextColor(p.InkFaint), s.SingleLine(true), s.NoShrink(true))
		ui.Text(st.CompareHead).Style(s.FontSize(13), s.TextColor(p.Ink), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
		ui.Spacer().Style(s.MinWidth(4))
		if !st.CompareLoading {
			gitDiffStatRow(p, totalAdd, totalRem, false)
		}
	})

	switch {
	case st.CompareLoading:
		ui.Box().Style(s.Width(s.Fill), s.Padding(24, 12), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Text(m.GitBranchesComparing()).Style(s.FontSize(13), s.TextColor(p.InkFaint))
		})
	case len(st.CompareFiles) == 0:
		ui.Box().Style(s.Width(s.Fill), s.Padding(24, 12), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Text(m.GitBranchesIdentical()).Style(s.FontSize(13), s.TextColor(p.InkFaint))
		})
	default:
		for _, f := range st.CompareFiles {
			fc := f
			item := gitutil.DiffItem{
				Key:  "r:" + st.CompareBase + ".." + st.CompareHead + ":" + fc.Path,
				Path: fc.Path, OldPath: fc.OldPath, Status: fc.Status,
				Added: fc.Added, Removed: fc.Removed, Binary: fc.Binary,
			}
			a.buildGitDiffFileItem(tabID, st, item, st.CompareOpenFiles[fc.Path], 10, true, canSplit, false, func() {
				a.toggleGitCompareFile(st, st.CompareBase, st.CompareHead, fc)
			}, nil, p)
		}
	}
}

func (a *view) buildGitBranchListView(tabID int, st *state.GitPanelState, p theme.Palette, m locales.Messages) {
	current := st.Branches.Current
	if current == "" {
		current = st.Status.Branch
	}

	if len(st.Worktrees) > 1 {
		buildGitPlainGroupHeader(m.GitBranchesWorkspace(), len(st.Worktrees), p, nil)
		for i, wt := range st.Worktrees {
			a.buildGitCheckoutRow(fmt.Sprintf("git-chk-%d-%d", tabID, i), st, wt, p, m)
		}
	}

	buildGitPlainGroupHeader(m.GitBranchesLocal(), len(st.Branches.Local), p, func() {
		ic, tip := icons.GitBranchPlus, m.GitBranchesNew()
		if st.CreatingBranch {
			ic, tip = icons.Close, m.GitBranchesCancelNew()
		}
		kit.IconButton(p, kit.IconButtonSpec{
			Key: fmt.Sprintf("git-br-new-toggle-%d", tabID), Icon: ic, Label: tip, Tooltip: tip,
			Size: 22, IconSize: 13, Radius: p.RBtn, Disabled: st.Busy, ShrinkZero: true,
			OnClick: func() {
				st.CreatingBranch = !st.CreatingBranch
				st.NewBranchName = ""
				a.Signals.Notify(kit.DomainPanel)
				if st.CreatingBranch {
					ui.Current().Post(func() {
						if st.NewBranchInput.Valid() {
							st.NewBranchInput.Focus()
						}
					})
				}
			},
		})
	})

	if st.CreatingBranch {
		nameSig := ui.NewSignal(st.NewBranchName)
		ui.Row().Key(fmt.Sprintf("git-br-new-form-%d", tabID)).Style(
			s.Width(s.Fill), s.Padding(0, 4, 6, 4), s.Gap(6), s.Align(s.Center),
		).Children(func() {
			ui.Row().Style(
				s.Grow(1), s.MinWidth(0), s.Height(26), s.Padding(0, 10), s.Radius(p.RBtn),
				s.Background(p.Card), s.Align(s.Center),
			).Children(func() {
				in := ui.TextInputBase(nameSig).
					Placeholder(m.GitBranchesNamePlaceholder()).
					OnChange(func() { st.NewBranchName = nameSig.Peek() }).
					OnTextKey(func(k ui.TextKey) bool {
						if k.Mods == 0 && k.Key == ui.KeyEnter && strings.TrimSpace(k.Text()) != "" {
							st.NewBranchName = k.Text()
							a.submitGitNewBranch(st)
							return true
						}
						if k.Mods == 0 && k.Key == ui.KeyEscape {
							st.CreatingBranch = false
							st.NewBranchName = ""
							a.Signals.Notify(kit.DomainPanel)
							return true
						}
						return false
					})
				in.Key(fmt.Sprintf("git-br-new-in-%d", tabID)).Style(
					s.Grow(1), s.MinWidth(0), s.FontSize(12.5), s.TextColor(p.Ink), s.PlaceholderColor(p.InkFaint),
				).Label(m.GitBranchesNew()).Ref(&st.NewBranchInput)
			})
			ui.DynamicOn(func() bool {
				return st.Busy || strings.TrimSpace(nameSig.Get()) == ""
			}, func(disabled bool) {
				kit.ActionButton(p, kit.ActionButtonSpec{
					Key: fmt.Sprintf("git-br-new-ok-%d", tabID), Label: m.GitBranchesCreateAndSwitch(),
					Tooltip: m.GitBranchesCreateAndSwitch(), Icon: icons.GitBranchPlus, IconSize: 13.5,
					Tone: kit.ActionTonePrimary, Size: kit.ActionSizeSM, Disabled: disabled,
					OnClick: func() {
						st.NewBranchName = nameSig.Peek()
						a.submitGitNewBranch(st)
					},
				})
			})
		})
	}

	for _, br := range st.Branches.Local {
		a.buildGitBranchRow(tabID, st, br, br == current, false, current, p, m)
	}

	// 将上游分支补回远端比较列表，便于直接对比本地与上游差异（对齐 BranchesView.tsx）。
	remotes := st.Branches.Remote
	if up := st.Status.Upstream; up != "" {
		found := false
		for _, r := range remotes {
			if r == up {
				found = true
				break
			}
		}
		if !found {
			remotes = append([]string{up}, remotes...)
		}
	}
	if len(remotes) > 0 {
		buildGitPlainGroupHeader(m.GitBranchesRemote(), len(remotes), p, nil)
		for _, br := range remotes {
			a.buildGitBranchRow(tabID, st, br, false, true, current, p, m)
		}
	}
}

func generateCommitMessageThreeTier(
	ctx context.Context,
	ag *agent.Kernel,
	plan commitGenPlan,
	runOneshot func(ctx context.Context, model state.ComposerModel, sessionID, cwd, systemPrompt, userPrompt string) (string, pluginapi.EngineTurnUsage, error),
	sessionID, root, patch, source, locale string,
) (string, error) {
	switch plan.tier {
	case commitGenTierDirect:
		msg, reply, err := llmops.GenerateCommitMessage(ctx, plan.directModel, sessionID, patch, source, locale)
		if ag != nil && strings.TrimSpace(sessionID) != "" {
			_ = ag.RecordSpend(ctx, agent.SpendRecordFromReply(sessionID, plan.modelCfg.ProviderID, plan.modelCfg.ModelID, plan.pricing, reply))
		}
		return msg, err
	case commitGenTierOneshot:
		if runOneshot == nil || !enginecaps.SupportsOneshotText(plan.modelCfg) {
			return "", errors.New(plan.reason)
		}
		if strings.TrimSpace(patch) == "" {
			return "", errors.New("commit patch is empty")
		}
		sysPrompt, userPrompt := llmops.BuildCommitPrompt(patch, source, locale)
		startedAt := time.Now().UnixMilli()
		raw, usage, err := runOneshot(ctx, plan.modelCfg, sessionID, root, sysPrompt, userPrompt)
		recordCommitOneshotSpend(ctx, ag, sessionID, plan.modelCfg, plan.pricing, usage, startedAt)
		if err != nil {
			return "", err
		}
		if cleaned := llmops.CleanCommitMessage(raw); cleaned != "" {
			return cleaned, nil
		}
		return "", errors.New("external engine returned empty commit message")
	default:
		return "", errors.New(cmp.Or(plan.reason, locales.EnvGitGenerateFailed()))
	}
}

func (a *view) directCommitModelCandidates() []state.ComposerModel {
	out := make([]state.ComposerModel, 0, len(a.Models)+3)
	addByID := func(want string) {
		if w := strings.TrimSpace(want); w != "" {
			for _, m := range a.Models {
				if m.Id == w || m.ModelID == w {
					out = append(out, m)
					return
				}
			}
		}
	}
	if active, ok := a.ActiveModel(); ok {
		out = append(out, active)
	}
	addByID(a.Prefs.TitleModel)
	addByID(a.Prefs.Model)
	return append(out, a.Models...)
}

func (a *view) finishCommitGenIntoDialog(st *state.GitPanelState, msg string, err error) {
	st.Busy, st.CommitAction = false, ""
	if err != nil || strings.TrimSpace(msg) == "" {
		desc := ""
		if err != nil {
			desc = err.Error()
		}
		a.PushToast(ui.Toast{Title: locales.EnvGitGenerateFailed(), Description: desc, Type: "error"})
	} else {
		st.CommitMsg = strings.TrimSpace(msg)
	}
	a.Signals.Notify(kit.DomainOverlays, kit.DomainPanel)
}
