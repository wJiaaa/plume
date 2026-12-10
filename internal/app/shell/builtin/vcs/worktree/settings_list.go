// settings_list.go 渲染工作树设置页的各项目托管列表与配置落盘/目录选择辅助。
package worktree

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	wt "plume/internal/core/workspace/gitutil/worktree"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (p *Plugin) buildSettingsManagedList(r ui.Reader[theme.Palette], c *ui.Context) {
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	lineSoft := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })
	cardStyle := theme.StyleOf(r, func(cur theme.Palette) s.Attr {
		return s.Of(s.Radius(cur.RCard), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
	})

	snapMemo := ui.NewMemo(func() *[]wt.ManagedWorktree {
		_ = p.watchSettings()
		cur := p.managed.Load()
		if cur == nil {
			empty := []wt.ManagedWorktree(nil)
			return &empty
		}
		cp := append([]wt.ManagedWorktree(nil), (*cur)...)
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
	lookupItem := func(id string) (wt.ManagedWorktree, int, bool) {
		items := *snapMemo.Get()
		for i, it := range items {
			if it.SessionID == id {
				return it, i, true
			}
		}
		return wt.ManagedWorktree{}, -1, false
	}

	ui.Column().Key("wt-settings-list-sec").Style(s.Width(s.Fill), s.Gap(theme.Space10)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
			ui.Text(wtLocFn(c, locales.Messages.WtSettingsListTitle)).Style(
				s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightSemibold), s.TextColor(ink), s.Grow(1), s.MinWidth(0),
			)
			action.Button(action.ButtonSpec{
				Key:      "wt-settings-refresh",
				Label:    wtLocFn(c, locales.Messages.WtSettingsRefresh),
				Icon:     icons.RefreshCw,
				Tone:     action.ToneGhost,
				Size:     action.SizeXS,
				Disabled: p.settingsBool(func() bool { return p.loadingList.Load() }),
				OnClick:  func() { p.refreshManagedListAsync() },
			})
		})

		ui.Show(func() bool { return len(idsMemo.Get()) == 0 }, func() {
			ui.Box().Style(
				s.Width(s.Fill), s.Padding(theme.Space20), s.BorderWidth(1), cardStyle,
				s.Align(s.Center), s.Justify(s.Center),
			).Children(func() {
				ui.Text(wtLocFn(c, locales.Messages.WtSettingsListEmpty)).Style(s.FontSize(theme.FontCaption), s.TextColor(inkMuted))
			})
		})

		ui.Show(func() bool { return len(idsMemo.Get()) > 0 }, func() {
			ui.Column().Style(s.Width(s.Fill), s.BorderWidth(1), s.Overflow(s.Clip), cardStyle).Children(func() {
				ui.For(idsMemo, func(id string) string { return id }, func(sessionID string) {
					showDividerFn := func() bool {
						_, idx, ok := lookupItem(sessionID)
						return ok && idx > 0
					}
					ui.Show(showDividerFn, func() {
						ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(lineSoft))
					})
					p.buildManagedWorktreeRow(r, c, sessionID, lookupItem)
				})
			})
		})
	})
}

func (p *Plugin) buildManagedWorktreeRow(
	r ui.Reader[theme.Palette], c *ui.Context,
	sessionID string, lookup func(string) (wt.ManagedWorktree, int, bool),
) {
	var initItem wt.ManagedWorktree
	found := ui.Untrack(func() bool {
		var ok bool
		initItem, _, ok = lookup(sessionID)
		return ok
	})
	if !found {
		return
	}
	readItem := func() wt.ManagedWorktree {
		if cur, _, ok := lookup(sessionID); ok {
			return cur
		}
		return initItem
	}

	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	warn := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Warning })
	statusColFn := func() s.Color {
		_, col := managedStatusBadge(readItem(), r.Get(), wtLocNow(c))
		return col
	}

	ui.Row().Key("wt-list-row-"+sessionID).Style(s.Width(s.Fill), s.Padding(10, 12), s.Gap(10), s.Align(s.Center)).Children(func() {
		ui.Icon(icons.GitFork).Style(s.Width(14), s.Height(14), s.TextColor(statusColFn), s.NoShrink(true))
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Text(func() string {
					rec := readItem().Record
					return p.projectDisplayName(rec.Project, rec.RepoRoot)
				}).Style(s.FontSize(12.5), s.FontWeight(theme.WeightMedium), s.TextColor(ink), s.SingleLine(true), s.NoShrink(true))
				ui.Text(func() string { return readItem().Record.Branch }).Style(
					s.Font("monospace"), s.FontSize(11.5), s.TextColor(inkMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				)
			})
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text(func() string { return readItem().Record.Root }).Style(
					s.Font("monospace"), s.FontSize(11), s.TextColor(inkFaint), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				).Tooltip(func() string { return readItem().Record.Root })
				ui.Text(func() string {
					txt, _ := managedStatusBadge(readItem(), r.Peek(), locales.In(c.Locale()))
					return txt
				}).Style(s.FontSize(11), s.TextColor(statusColFn), s.SingleLine(true), s.NoShrink(true))
				ui.Show(func() bool { return readItem().Probe.UnmergedCount > 0 }, func() {
					ui.Text(func() string {
						return locales.WtSettingsStatusUnmerged(readItem().Probe.UnmergedCount)
					}).Style(s.FontSize(11), s.TextColor(warn), s.SingleLine(true), s.NoShrink(true))
				})
			})
		})
		ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.Gap(4)).Children(func() {
			action.IconButton(action.IconSpec{
				Key:        "wt-row-reveal-" + sessionID,
				Icon:       icons.FolderOpen,
				Label:      wtLocFn(c, locales.Messages.WtMenuReveal),
				Tooltip:    wtLocFn(c, locales.Messages.WtMenuReveal),
				Size:       26,
				IconSize:   13,
				ShrinkZero: true,
				Disabled: func() bool {
					it := readItem()
					return !it.Probe.Exists || strings.TrimSpace(it.Record.Root) == ""
				},
				OnClick: func() {
					if root := ui.Untrack(readItem).Record.Root; p.revealFn != nil && root != "" {
						p.revealFn(root)
					}
				},
			})
			action.IconButton(action.IconSpec{
				Key:        "wt-row-del-" + sessionID,
				Icon:       icons.Trash2,
				Label:      wtLocFn(c, locales.Messages.WtSettingsDeleteConfirmTitle),
				Tooltip:    wtLocFn(c, locales.Messages.WtSettingsDeleteConfirmTitle),
				Size:       26,
				IconSize:   13,
				Tone:       action.IconToneDangerHover,
				ShrinkZero: true,
				OnClick: func() {
					cp := ui.Untrack(readItem)
					p.settings.deleteConfirm = &cp
					p.notifyOverlayUI()
				},
			})
		})
	})
}

func managedStatusBadge(item wt.ManagedWorktree, pal theme.Palette, m locales.Messages) (string, s.Color) {
	switch {
	case item.Record.Detached || !item.Probe.Exists:
		return m.WtSettingsStatusDetached(), pal.InkFaint
	case item.Probe.Conflicted:
		return m.WtSettingsStatusConflict(), pal.Warning
	case item.Probe.Dirty:
		return m.WtSettingsStatusDirty(len(item.Probe.Uncommitted)), pal.Warning
	default:
		return m.WtSettingsStatusClean(), pal.Ok
	}
}

func (p *Plugin) projectDisplayName(projectID, repoRoot string) string {
	if p.app != nil && strings.TrimSpace(projectID) != "" {
		for _, pr := range p.app.Projects {
			if pr.ID == projectID && strings.TrimSpace(pr.Name) != "" {
				return pr.Name
			}
		}
	}
	if strings.TrimSpace(repoRoot) != "" {
		return filepath.Base(filepath.Clean(repoRoot))
	}
	return fmt.Sprintf("Project %s", projectID)
}

func (p *Plugin) saveConfig(cfg wt.Config) {
	norm := cfg.Normalize()
	if p.engine != nil {
		_ = p.engine.SaveConfig(norm)
	}
	normCopy := norm
	p.cfg.Store(&normCopy)
	p.settings.rootDraft = norm.RootDir
	p.settings.keepDraft = strconv.Itoa(norm.KeepLimit)
	p.notifySettingsUI()
	p.requestRepaint()
}

func (p *Plugin) saveConfigRootDir(raw string) {
	cfg := p.currentConfig()
	cfg.RootDir = strings.TrimSpace(raw)
	p.saveConfig(cfg)
}

func (p *Plugin) saveConfigKeepLimit(val int) {
	cfg := p.currentConfig()
	if val < wt.MinKeepLimit {
		val = wt.MinKeepLimit
	}
	if val > wt.MaxKeepLimit {
		val = wt.MaxKeepLimit
	}
	cfg.KeepLimit = val
	p.saveConfig(cfg)
}

func (p *Plugin) commitKeepDraft(raw string) {
	trimmed := strings.TrimSpace(raw)
	n, err := strconv.Atoi(trimmed)
	if err != nil {
		cur := p.currentConfig()
		p.settings.keepDraft = strconv.Itoa(cur.KeepLimit)
		p.notifySettingsUI()
		return
	}
	p.saveConfigKeepLimit(n)
}

func (p *Plugin) pickRootDirFromDialog() {
	if p.app == nil || p.app.Host.OpenDirDialog == nil {
		return
	}
	dlg := p.app.Host.OpenDirDialog
	go func() {
		paths, err := dlg(mygo.OpenDialogOptions{Directory: true})
		if err != nil || len(paths) == 0 || strings.TrimSpace(paths[0]) == "" {
			return
		}
		picked := strings.TrimSpace(paths[0])
		p.runUI(func() { p.saveConfigRootDir(picked) })
	}()
}
