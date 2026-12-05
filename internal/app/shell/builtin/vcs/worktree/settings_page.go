// settings_page.go 实现 SettingsContributor，在「设置 › 工作树」中渲染目录、先获取、自动清理与上限及各项目工作树清单。
package worktree

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	wt "plume/internal/core/workspace/gitutil/worktree"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// BuildSettingsBody 渲染「设置 › 工作树」原生配置表单与各项目工作树管理列表。
func (p *Plugin) BuildSettingsBody(c *ui.Context, pal theme.Palette, m locales.Messages) {
	if c == nil || p.engine == nil {
		return
	}
	cfg := p.currentConfig()
	p.uiMu.Lock()
	if !p.settings.initialized {
		p.settings.initialized = true
		p.settings.rootDraft = cfg.RootDir
		p.settings.keepDraft = strconv.Itoa(cfg.KeepLimit)
		p.uiMu.Unlock()
		p.refreshManagedListAsync()
	} else {
		p.uiMu.Unlock()
	}

	reduced := pal.Reduced
	if p.app != nil {
		reduced = reduced || p.app.ReduceMotion(c)
	}

	ui.Column(c.Key("wt-settings-root")).FillWidth().Gap(theme.Space20).Children(func() {
		p.buildSettingsConfigCard(c, pal, m, cfg, reduced)
		p.buildSettingsManagedList(c, pal, m)
	})
}

func (p *Plugin) buildSettingsConfigCard(c *ui.Context, pal theme.Palette, m locales.Messages, cfg wt.Config, reduced bool) {
	resolved := p.engine.ResolvedRootDir(cfg)
	p.uiMu.Lock()
	cleaning := p.settings.cleaning
	p.uiMu.Unlock()

	ui.Column(c.Key("wt-settings-card")).FillWidth().Padding(theme.Space16).Gap(theme.Space16).
		Radius(pal.RCard).Background(pal.Card).Border(1, pal.LineSoft).Children(func() {
		// 1. 存放目录（支持相对家目录解析 + 选择目录按钮）
		ui.Column(c).FillWidth().Gap(theme.Space6).Children(func() {
			ui.Text(c, m.WtSettingsRootLabel()).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(pal.Ink)
			ui.Text(c, m.WtSettingsRootDesc()).FontSize(theme.FontLabel).LineHeight(1.4).TextColor(pal.InkMuted)
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
				ui.Row(c).Grow(1).MinWidth(0).Height(32).Padding(0, 10).Radius(pal.RBtn).
					Background(pal.Input).Border(1, pal.Line).AlignItems(ui.Center).Children(func() {
					in := ui.TextInputBase(c.Key("wt-cfg-root-in"), &p.settings.rootDraft).
						Label(m.WtSettingsRootLabel()).Placeholder(m.WtSettingsRootPlaceholder()).
						PlaceholderColor(pal.InkFaint).FontSize(12.5).TextColor(pal.Ink).
						Grow(1).MinWidth(0).Bind(&p.settings.rootInput)
					in.OnTextKey(func(k ui.TextKey) bool {
						if k.Mods == 0 && k.Key == ui.KeyEnter {
							p.saveConfigRootDir(k.Text())
							return true
						}
						return false
					})
					if !in.Focused() && strings.TrimSpace(p.settings.rootDraft) != cfg.RootDir {
						p.saveConfigRootDir(p.settings.rootDraft)
					}
				})
				action.Button(c, pal, action.ButtonSpec{
					Key:     "wt-cfg-root-choose",
					Label:   m.WtSettingsRootChoose(),
					Icon:    icons.FolderOpen,
					Tone:    action.ToneOutline,
					Size:    action.SizeSM,
					OnClick: func() { p.pickRootDirFromDialog() },
				})
			})
			ui.Text(c, m.WtSettingsRootResolved(resolved)).Font("monospace").FontSize(11.5).TextColor(pal.InkFaint).SingleLine()
		})

		ui.Box(c).FillWidth().Height(1).Background(pal.LineSoft)

		// 2. 创建前先获取远端更新（默认关）
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space12).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
				ui.Text(c, m.WtSettingsFetchLabel()).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(pal.Ink)
				ui.Text(c, m.WtSettingsFetchDesc()).FontSize(theme.FontLabel).LineHeight(1.4).TextColor(pal.InkMuted)
			})
			form.Switch(c, pal, "wt-cfg-fetch-switch", m.WtSettingsFetchLabel(), cfg.FetchFirst, reduced, func(next bool) {
				updated := p.currentConfig()
				updated.FetchFirst = next
				p.saveConfig(updated)
			})
		})

		ui.Box(c).FillWidth().Height(1).Background(pal.LineSoft)

		// 3. 自动清理已归档工作树（默认关）
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space12).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
				ui.Text(c, m.WtSettingsAutoCleanLabel()).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(pal.Ink)
				ui.Text(c, m.WtSettingsAutoCleanDesc()).FontSize(theme.FontLabel).LineHeight(1.4).TextColor(pal.InkMuted)
			})
			form.Switch(c, pal, "wt-cfg-autoclean-switch", m.WtSettingsAutoCleanLabel(), cfg.AutoClean, reduced, func(next bool) {
				updated := p.currentConfig()
				updated.AutoClean = next
				p.saveConfig(updated)
			})
		})

		ui.Box(c).FillWidth().Height(1).Background(pal.LineSoft)

		// 4. 保留上限 1..100 + 立即清理
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space12).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
				ui.Text(c, m.WtSettingsKeepLimitLabel()).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(pal.Ink)
				ui.Text(c, m.WtSettingsKeepLimitDesc()).FontSize(theme.FontLabel).LineHeight(1.4).TextColor(pal.InkMuted)
			})
			ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Shrink(0).Children(func() {
				action.IconButton(c, pal, action.IconSpec{
					Key:        "wt-cfg-keep-dec",
					Icon:       icons.Minus,
					Label:      "-",
					Size:       26,
					IconSize:   12,
					Radius:     pal.RBtn,
					Disabled:   cfg.KeepLimit <= wt.MinKeepLimit,
					ShrinkZero: true,
					OnClick:    func() { p.saveConfigKeepLimit(cfg.KeepLimit - 1) },
				})
				ui.Row(c).Width(54).Height(28).Padding(0, 8).Radius(pal.RBtn).
					Background(pal.Input).Border(1, pal.Line).AlignItems(ui.Center).Children(func() {
					in := ui.TextInputBase(c.Key("wt-cfg-keep-in"), &p.settings.keepDraft).
						Label(m.WtSettingsKeepLimitLabel()).Font("monospace").FontSize(12.5).
						TextColor(pal.Ink).Grow(1).MinWidth(0).Bind(&p.settings.keepInput)
					in.OnTextKey(func(k ui.TextKey) bool {
						if k.Mods == 0 && k.Key == ui.KeyEnter {
							p.commitKeepDraft(k.Text())
							return true
						}
						return false
					})
					if !in.Focused() && strings.TrimSpace(p.settings.keepDraft) != strconv.Itoa(cfg.KeepLimit) {
						p.commitKeepDraft(p.settings.keepDraft)
					}
				})
				action.IconButton(c, pal, action.IconSpec{
					Key:        "wt-cfg-keep-inc",
					Icon:       icons.Plus,
					Label:      "+",
					Size:       26,
					IconSize:   12,
					Radius:     pal.RBtn,
					Disabled:   cfg.KeepLimit >= wt.MaxKeepLimit,
					ShrinkZero: true,
					OnClick:    func() { p.saveConfigKeepLimit(cfg.KeepLimit + 1) },
				})
				action.Button(c, pal, action.ButtonSpec{
					Key:      "wt-cfg-clean-now",
					Label:    m.WtSettingsCleanNow(),
					Tone:     action.ToneOutline,
					Size:     action.SizeSM,
					Disabled: cleaning,
					OnClick:  func() { p.runManualClean() },
				})
			})
		})
	})
}

func (p *Plugin) buildSettingsManagedList(c *ui.Context, pal theme.Palette, m locales.Messages) {
	p.mu.RLock()
	items := append([]wt.ManagedWorktree(nil), p.managed...)
	p.mu.RUnlock()
	p.uiMu.Lock()
	loading := p.settings.loadingList
	p.uiMu.Unlock()

	ui.Column(c.Key("wt-settings-list-sec")).FillWidth().Gap(theme.Space10).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			ui.Text(c, m.WtSettingsListTitle()).FontSize(theme.FontSmall).FontWeight(theme.WeightSemibold).TextColor(pal.Ink).Grow(1).MinWidth(0)
			action.Button(c, pal, action.ButtonSpec{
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
			ui.Box(c).FillWidth().Padding(theme.Space20).Radius(pal.RCard).Background(pal.Card).Border(1, pal.LineSoft).Center().Children(func() {
				ui.Text(c, m.WtSettingsListEmpty()).FontSize(theme.FontCaption).TextColor(pal.InkMuted)
			})
			return
		}

		ui.Column(c).FillWidth().Radius(pal.RCard).Background(pal.Card).Border(1, pal.LineSoft).Clip().Children(func() {
			for i, item := range items {
				it := item
				if i > 0 {
					ui.Box(c).FillWidth().Height(1).Background(pal.LineSoft)
				}
				p.buildManagedWorktreeRow(c, pal, m, it)
			}
		})
	})
}

func (p *Plugin) buildManagedWorktreeRow(c *ui.Context, pal theme.Palette, m locales.Messages, item wt.ManagedWorktree) {
	rec := item.Record
	projLabel := p.projectDisplayName(rec.Project, rec.RepoRoot)
	statusText, statusCol := managedStatusBadge(item, pal, m)

	ui.Row(c.Key("wt-list-row-"+item.SessionID)).FillWidth().Padding(10, 12).Gap(10).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, icons.GitFork).Size(14, 14).TextColor(statusCol).Shrink(0)
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, projLabel).FontSize(12.5).FontWeight(theme.WeightMedium).TextColor(pal.Ink).SingleLine().Shrink(0)
				ui.Text(c, rec.Branch).Font("monospace").FontSize(11.5).TextColor(pal.InkMuted).SingleLine().Grow(1).MinWidth(0)
			})
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, rec.Root).Font("monospace").FontSize(11).TextColor(pal.InkFaint).SingleLine().Grow(1).MinWidth(0).Tooltip(rec.Root)
				ui.Text(c, statusText).FontSize(11).TextColor(statusCol).SingleLine().Shrink(0)
				if item.Probe.UnmergedCount > 0 {
					ui.Text(c, m.WtSettingsStatusUnmerged(item.Probe.UnmergedCount)).FontSize(11).TextColor(pal.Warning).SingleLine().Shrink(0)
				}
			})
		})
		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(4).Children(func() {
			action.IconButton(c, pal, action.IconSpec{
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
			action.IconButton(c, pal, action.IconSpec{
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
					p.uiMu.Lock()
					p.settings.deleteConfirm = &cp
					p.uiMu.Unlock()
					c.Invalidate()
				},
			})
		})
	})
}

func managedStatusBadge(item wt.ManagedWorktree, pal theme.Palette, m locales.Messages) (string, ui.Color) {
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
	p.mu.Lock()
	p.cfg = norm
	p.mu.Unlock()
	p.uiMu.Lock()
	p.settings.rootDraft = norm.RootDir
	p.settings.keepDraft = strconv.Itoa(norm.KeepLimit)
	p.uiMu.Unlock()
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
		p.uiMu.Lock()
		p.settings.keepDraft = strconv.Itoa(cur.KeepLimit)
		p.uiMu.Unlock()
		return
	}
	p.saveConfigKeepLimit(n)
}

func (p *Plugin) pickRootDirFromDialog() {
	if p.app == nil || p.app.OpenDirDialog == nil {
		return
	}
	dlg := p.app.OpenDirDialog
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
