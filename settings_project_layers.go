// settings_project_layers.go 负责常规页顶部的项目级配置覆写提示卡：按路径去重异步扫描 .plume/config.json 并展示覆写、放宽与拒绝项。
package main

import (
	"fmt"
	"hash/fnv"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/project"
)

type projectLayerTarget struct {
	path string
	name string
}

type projectLayerCard struct {
	name string
	cfg  project.ProjectConfig
}

type projectLayersState struct {
	loaded  bool
	loading bool
	gen     int
	sig     uint64
	items   []projectLayerCard
}

func (a *app) deduplicatedProjectTargets() []projectLayerTarget {
	if len(a.projects) == 0 {
		return nil
	}
	indexByPath := make(map[string]int, len(a.projects))
	namesByIdx := make([][]string, 0, len(a.projects))
	paths := make([]string, 0, len(a.projects))
	for _, proj := range a.projects {
		clean := filepath.Clean(strings.TrimSpace(proj.Path))
		if clean == "" || clean == "." {
			continue
		}
		if idx, exists := indexByPath[clean]; exists {
			namesByIdx[idx] = append(namesByIdx[idx], proj.Name)
			continue
		}
		indexByPath[clean] = len(paths)
		paths = append(paths, clean)
		namesByIdx = append(namesByIdx, []string{proj.Name})
	}
	out := make([]projectLayerTarget, len(paths))
	for i, p := range paths {
		out[i] = projectLayerTarget{
			path: p,
			name: strings.Join(namesByIdx[i], "、"),
		}
	}
	return out
}

func projectLayersSignature(targets []projectLayerTarget, globalPerm string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(globalPerm))
	for _, t := range targets {
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(t.path))
		_, _ = h.Write([]byte{1})
		_, _ = h.Write([]byte(t.name))
	}
	return h.Sum64()
}

// ensureProjectLayersLoaded 在常规页打开或项目列表/全局权限变化时异步扫描项目配置，渲染帧零阻塞 IO。
func (a *app) ensureProjectLayersLoaded() {
	targets := a.deduplicatedProjectTargets()
	globalPerm := string(a.prefs.permissionMode())
	sig := projectLayersSignature(targets, globalPerm)
	st := &a.projectLayers

	if len(targets) == 0 {
		st.loaded = true
		st.loading = false
		st.sig = sig
		st.items = nil
		return
	}
	if st.loaded && st.sig == sig {
		return
	}
	if st.loading && st.sig == sig {
		return
	}
	st.gen++
	gen := st.gen
	st.sig = sig
	st.loading = true
	update := a.update

	go func() {
		found := make([]projectLayerCard, 0, len(targets))
		for _, target := range targets {
			cfg := project.LoadProjectConfig(target.path, globalPerm)
			if cfg.Found {
				found = append(found, projectLayerCard{
					name: target.name,
					cfg:  cfg,
				})
			}
		}
		apply := func() {
			if a.projectLayers.gen != gen {
				return
			}
			a.projectLayers.items = found
			a.projectLayers.loaded = true
			a.projectLayers.loading = false
		}
		if update != nil {
			update(apply)
		} else {
			apply()
		}
	}()
}

func (a *app) buildProjectLayerCardsSection(c *ui.Context, p palette, m locales.Messages) {
	a.ensureProjectLayersLoaded()
	if len(a.projectLayers.items) == 0 {
		return
	}
	ui.Column(c.Key("set-project-layers")).FillWidth().Gap(10).Children(func() {
		for idx, item := range a.projectLayers.items {
			card := item
			cfg := card.cfg
			ui.Column(c.Key(fmt.Sprintf("set-proj-layer-%d", idx))).FillWidth().Padding(14, 16).Gap(6).
				Radius(p.rCard).Background(p.card).Border(1, p.lineSoft).Children(func() {
				ui.Text(c, m.SettingsProjectConfigTitle(card.name)).FontSize(13).FontWeight(500).TextColor(p.ink)
				ui.Text(c, cfg.Path).Font("monospace").FontSize(11.5).TextColor(p.inkFaint).Selectable()

				if cfg.Error != "" {
					ui.Text(c, cfg.Error).FontSize(12).TextColor(p.danger).Selectable()
				}
				if cfg.Error == "" && len(cfg.Overrides) == 0 && len(cfg.Loosened) == 0 && len(cfg.Refused) == 0 {
					ui.Text(c, m.SettingsProjectConfigNoOverrides()).FontSize(12).TextColor(p.inkMuted)
				}
				for _, ov := range cfg.Overrides {
					ui.Column(c).FillWidth().Gap(2).Padding(2, 0).Children(func() {
						ui.Text(c, ov.Key).Font("monospace").FontSize(12).TextColor(p.ink)
						ui.Row(c).Padding(0, 0, 0, 12).Gap(4).Wrap().Children(func() {
							ui.Text(c, m.SettingsProjectConfigProjectVal()).FontSize(12).TextColor(p.inkMuted)
							ui.Text(c, ov.ProjectValue).Font("monospace").FontSize(12).TextColor(p.ink)
						})
						ui.Row(c).Padding(0, 0, 0, 12).Gap(4).Wrap().Children(func() {
							ui.Text(c, m.SettingsProjectConfigGlobalVal()).FontSize(12).TextColor(p.inkMuted)
							ui.Text(c, ov.GlobalValue).Font("monospace").FontSize(12).TextColor(p.inkMuted)
							ui.Text(c, m.SettingsProjectConfigOverrode()).FontSize(12).TextColor(p.accent)
						})
					})
				}
				for _, key := range cfg.Loosened {
					ui.Row(c).Gap(6).Wrap().Children(func() {
						ui.Text(c, key).Font("monospace").FontSize(12).TextColor(p.ink)
						ui.Text(c, m.SettingsProjectConfigLoosened()).FontSize(12).TextColor(p.inkMuted)
					})
				}
				for _, key := range cfg.Refused {
					ui.Row(c).Gap(6).Wrap().Children(func() {
						ui.Text(c, key).Font("monospace").FontSize(12).TextColor(p.ink)
						ui.Text(c, m.SettingsProjectConfigRefused()).FontSize(12).TextColor(p.inkMuted)
					})
				}
			})
		}
	})
}
