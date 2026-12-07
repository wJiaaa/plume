// settings_project_layers.go 负责常规页顶部的项目级配置覆写提示卡：按路径去重异步扫描 .plume/config.json 并展示覆写、放宽与拒绝项。
package dialog

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type projectLayerTarget struct {
	path string
	name string
}

func (a *view) deduplicatedProjectTargets() []projectLayerTarget {
	if len(a.Projects) == 0 {
		return nil
	}
	indexByPath := make(map[string]int, len(a.Projects))
	namesByIdx := make([][]string, 0, len(a.Projects))
	paths := make([]string, 0, len(a.Projects))
	for _, proj := range a.Projects {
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
			name: strings.Join(namesByIdx[i], " / "),
		}
	}
	return out
}

func projectLayersSignature(targets []projectLayerTarget, snap project.GlobalSnapshot) uint64 {
	h := fnv.New64a()
	if b, err := json.Marshal(snap); err == nil {
		_, _ = h.Write(b)
	}
	for _, t := range targets {
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(t.path))
		_, _ = h.Write([]byte{1})
		_, _ = h.Write([]byte(t.name))
	}
	return h.Sum64()
}

// ensureProjectLayersLoaded 在常规页打开或项目列表/全局偏好变化时异步扫描项目配置，渲染帧零阻塞 IO。
func (a *view) ensureProjectLayersLoaded() {
	targets := a.deduplicatedProjectTargets()
	snap := a.GlobalProjectSnapshot()
	sig := projectLayersSignature(targets, snap)
	st := &a.Settings.ProjectLayers

	if len(targets) == 0 {
		st.Loaded = true
		st.Loading = false
		st.Sig = sig
		st.Items = nil
		return
	}
	if st.Loaded && st.Sig == sig {
		return
	}
	if st.Loading && st.Sig == sig {
		return
	}
	st.Gen++
	gen := st.Gen
	st.Sig = sig
	st.Loading = true
	update := a.RT.DispatchFn()
	loadFound := func() []state.ProjectLayerCard {
		found := make([]state.ProjectLayerCard, 0, len(targets))
		for _, target := range targets {
			cfg := project.LoadProjectConfigWithGlobal(target.path, snap)
			if cfg.Found {
				found = append(found, state.ProjectLayerCard{
					Name: target.name,
					Cfg:  cfg,
				})
			}
		}
		return found
	}
	applyFound := func(found []state.ProjectLayerCard) {
		if a.Settings.ProjectLayers.Gen != gen {
			return
		}
		a.Settings.ProjectLayers.Items = found
		a.Settings.ProjectLayers.Loaded = true
		a.Settings.ProjectLayers.Loading = false
	}
	if update == nil {
		applyFound(loadFound())
		return
	}

	rt := a.RT
	lifeCtx := rt.LifeCtx
	rt.Spawn(func() {
		if lifeCtx != nil && lifeCtx.Err() != nil {
			return
		}
		found := loadFound()
		if lifeCtx != nil && lifeCtx.Err() != nil {
			return
		}
		update(func() { applyFound(found) })
	})
}

func (a *view) buildProjectLayerCardsSection(c *ui.Context, p theme.Palette, m locales.Messages) {
	a.ensureProjectLayersLoaded()
	if len(a.Settings.ProjectLayers.Items) == 0 {
		return
	}
	ui.Column(c.Key("set-project-layers")).FillWidth().Gap(10).Children(func() {
		for idx, item := range a.Settings.ProjectLayers.Items {
			card := item
			cfg := card.Cfg
			ui.Column(c.Key(fmt.Sprintf("set-proj-layer-%d", idx))).FillWidth().Padding(14, 16).Gap(6).
				Radius(p.RCard).Background(p.Card).Border(1, p.LineSoft).Children(func() {
				ui.Text(c, m.SettingsProjectConfigTitle(card.Name)).FontSize(13).FontWeight(500).TextColor(p.Ink)
				ui.Text(c, cfg.Path).Font("monospace").FontSize(11.5).TextColor(p.InkFaint).Selectable()

				if cfg.Error != "" {
					ui.Text(c, cfg.Error).FontSize(12).TextColor(p.Danger).Selectable()
				}
				if cfg.Error == "" && len(cfg.Overrides) == 0 && len(cfg.Loosened) == 0 && len(cfg.Refused) == 0 {
					ui.Text(c, m.SettingsProjectConfigNoOverrides()).FontSize(12).TextColor(p.InkMuted)
				}
				for _, ov := range cfg.Overrides {
					ui.Column(c).FillWidth().Gap(2).Padding(2, 0).Children(func() {
						ui.Text(c, ov.Key).Font("monospace").FontSize(12).TextColor(p.Ink)
						ui.Row(c).Padding(0, 0, 0, 12).Gap(4).Wrap().Children(func() {
							ui.Text(c, m.SettingsProjectConfigProjectVal()).FontSize(12).TextColor(p.InkMuted)
							ui.Text(c, ov.ProjectValue).Font("monospace").FontSize(12).TextColor(p.Ink)
						})
						ui.Row(c).Padding(0, 0, 0, 12).Gap(4).Wrap().Children(func() {
							ui.Text(c, m.SettingsProjectConfigGlobalVal()).FontSize(12).TextColor(p.InkMuted)
							ui.Text(c, ov.GlobalValue).Font("monospace").FontSize(12).TextColor(p.InkMuted)
							modeLabel := m.SettingsProjectConfigCovered()
							if ov.Kind == "array" {
								modeLabel = m.SettingsProjectConfigReplaced()
							}
							ui.Text(c, m.SettingsProjectConfigOverrodeMode(modeLabel)).FontSize(12).TextColor(p.Accent)
						})
					})
				}
				for _, key := range cfg.Loosened {
					ui.Row(c).Gap(6).Wrap().Children(func() {
						ui.Text(c, key).Font("monospace").FontSize(12).TextColor(p.Ink)
						ui.Text(c, m.SettingsProjectConfigLoosened()).FontSize(12).TextColor(p.InkMuted)
					})
				}
				for _, key := range cfg.Refused {
					ui.Row(c).Gap(6).Wrap().Children(func() {
						ui.Text(c, key).Font("monospace").FontSize(12).TextColor(p.Ink)
						ui.Text(c, m.SettingsProjectConfigRefused()).FontSize(12).TextColor(p.InkMuted)
					})
				}
			})
		}
	})
}

// buildChatWorkspaceRootRow 渲染通用设置页的「聊天临时工作区目录」行，支持原生目录选择、安全校验内联提示与一键恢复默认。
func (a *view) buildChatWorkspaceRootRow(c *ui.Context, p theme.Palette, m locales.Messages) {
	errMsg := ui.Local(c.Root(), "set-chat-ws-root-err", func() string { return "" })
	curRoot := a.ChatWorkspaceRoot()
	hasCustom := strings.TrimSpace(a.Prefs.ChatWorkspaceRoot) != ""
	detail := "无项目聊天写脚本或运行命令时使用的默认沙箱目录：" + curRoot
	kit.SettingsRow(c, "聊天临时工作区", detail, p, func() {
		ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
			kit.MiniActionButton(c, "set-chat-ws-reveal", icons.ExternalLink, m.SettingsRevealInFinder(), p, func() {
				mygo.Shell.ShowItemInFolder(curRoot)
			})
			if hasCustom {
				kit.SettingsButton(c, "set-chat-ws-reset", "恢复默认", p, func() {
					a.Prefs.ChatWorkspaceRoot = ""
					*errMsg = ""
					a.SavePreferences()
					a.PushToast(ui.Toast{Title: "已恢复默认聊天临时工作区目录", Type: "success"})
				})
			}
			kit.SettingsButton(c, "set-chat-ws-pick", "更改目录", p, func() {
				dlg := a.Host.OpenDirDialog
				if dlg == nil || a.RT == nil || !a.RT.HasDispatch() {
					return
				}
				update := a.RT.Dispatch
				go func() {
					paths, err := dlg(mygo.OpenDialogOptions{
						Title:     "选择聊天临时工作区根目录",
						Directory: true,
					})
					if err != nil || len(paths) == 0 {
						return
					}
					picked := paths[0]
					update(func() {
						valid, vErr := a.ValidateChatWorkspaceRoot(picked)
						if vErr != nil {
							*errMsg = "该目录不可作为聊天临时工作区（请勿选择系统目录、主目录本身或 Plume 数据目录）"
							a.PushToast(ui.Toast{Title: *errMsg, Type: "error"})
							return
						}
						*errMsg = ""
						a.Prefs.ChatWorkspaceRoot = valid
						a.SavePreferences()
						a.PushToast(ui.Toast{Title: "已更新聊天临时工作区目录", Type: "success"})
					})
				}()
			})
		})
	})
	if *errMsg != "" {
		ui.Row(c.Key("set-chat-ws-err-row")).FillWidth().Padding(0, 14, 10, 14).Children(func() {
			ui.Text(c, *errMsg).FontSize(12).TextColor(p.Danger)
		})
	}
}
