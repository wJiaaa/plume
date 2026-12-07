// settings_list.go 渲染工作树设置页的各项目托管列表与配置落盘/目录选择辅助。
package worktree

import (
	"fmt"
	"path/filepath"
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

func (p *Plugin) buildSettingsManagedList(pal theme.Palette, m locales.Messages) {
	ui.Dynamic(func() {
		_ = p.watchSettings()
		var items []wt.ManagedWorktree
		if cur := p.managed.Load(); cur != nil {
			items = append([]wt.ManagedWorktree(nil), (*cur)...)
		}
		loading := p.loadingList.Load()

		ui.Column().Key("wt-settings-list-sec").Style(s.Width(s.Fill), s.Gap(theme.Space10)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
				ui.Text(m.WtSettingsListTitle()).Style(
					s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightSemibold),
					s.TextColor(pal.Ink), s.Grow(1), s.MinWidth(0),
				)
				action.Button(pal, action.ButtonSpec{
					Key:      "wt-settings-refresh",
					Label:    m.WtSettingsRefresh(),
					Icon:     icons.RefreshCw,
					Tone:     action.ToneGhost,
					Size:     action.SizeXS,
					Disabled: loading,
					OnClick:  func() { p.refreshManagedListAsync() },
				})
			})

			if len(items) == 0 {
				ui.Box().Style(
					s.Width(s.Fill), s.Padding(theme.Space20), s.Radius(pal.RCard),
					s.Background(pal.Card), s.BorderWidth(1), s.BorderColor(pal.LineSoft),
					s.Align(s.Center), s.Justify(s.Center),
				).Children(func() {
					ui.Text(m.WtSettingsListEmpty()).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.InkMuted))
				})
				return
			}

			ui.Column().Style(
				s.Width(s.Fill), s.Radius(pal.RCard), s.Background(pal.Card),
				s.BorderWidth(1), s.BorderColor(pal.LineSoft), s.Overflow(s.Clip),
			).Children(func() {
				for i, item := range items {
					it := item
					if i > 0 {
						ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(pal.LineSoft))
					}
					p.buildManagedWorktreeRow(pal, m, it)
				}
			})
		})
	})
}

func (p *Plugin) buildManagedWorktreeRow(pal theme.Palette, m locales.Messages, item wt.ManagedWorktree) {
	rec := item.Record
	projLabel := p.projectDisplayName(rec.Project, rec.RepoRoot)
	statusText, statusCol := managedStatusBadge(item, pal, m)

	ui.Row().Key("wt-list-row-"+item.SessionID).Style(
		s.Width(s.Fill), s.Padding(10, 12), s.Gap(10), s.Align(s.Center),
	).Children(func() {
		ui.Icon(icons.GitFork).Style(s.Width(14), s.Height(14), s.TextColor(statusCol), s.NoShrink(true))
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Text(projLabel).Style(
					s.FontSize(12.5), s.FontWeight(theme.WeightMedium),
					s.TextColor(pal.Ink), s.SingleLine(true), s.NoShrink(true),
				)
				ui.Text(rec.Branch).Style(
					s.Font("monospace"), s.FontSize(11.5), s.TextColor(pal.InkMuted),
					s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				)
			})
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text(rec.Root).Style(
					s.Font("monospace"), s.FontSize(11), s.TextColor(pal.InkFaint),
					s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				).Tooltip(rec.Root)
				ui.Text(statusText).Style(s.FontSize(11), s.TextColor(statusCol), s.SingleLine(true), s.NoShrink(true))
				if item.Probe.UnmergedCount > 0 {
					ui.Text(m.WtSettingsStatusUnmerged(item.Probe.UnmergedCount)).Style(
						s.FontSize(11), s.TextColor(pal.Warning), s.SingleLine(true), s.NoShrink(true),
					)
				}
			})
		})
		ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.Gap(4)).Children(func() {
			action.IconButton(pal, action.IconSpec{
				Key:        "wt-row-reveal-" + item.SessionID,
				Icon:       icons.FolderOpen,
				Label:      m.WtMenuReveal(),
				Tooltip:    m.WtMenuReveal(),
				Size:       26,
				IconSize:   13,
				Radius:     pal.RBtn,
				Disabled:   !item.Probe.Exists || strings.TrimSpace(rec.Root) == "",
				ShrinkZero: true,
				OnClick: func() {
					if p.revealFn != nil && rec.Root != "" {
						p.revealFn(rec.Root)
					}
				},
			})
			action.IconButton(pal, action.IconSpec{
				Key:        "wt-row-del-" + item.SessionID,
				Icon:       icons.Trash2,
				Label:      m.WtSettingsDeleteConfirmTitle(),
				Tooltip:    m.WtSettingsDeleteConfirmTitle(),
				Size:       26,
				IconSize:   13,
				Radius:     pal.RBtn,
				Tone:       action.IconToneDangerHover,
				ShrinkZero: true,
				OnClick: func() {
					cp := item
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
		p.runUI(func() {
			p.saveConfigRootDir(picked)
		})
	}()
}
