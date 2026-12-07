// settings_project_layers.go 负责常规页顶部的项目级配置覆写提示卡：按路径去重异步扫描 .plume/config.json 并展示覆写、放宽与拒绝项。
package dialog

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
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
		update(func() {
			applyFound(found)
			a.Signals.Notify(kit.DomainSettings)
		})
	})
}

func (a *view) buildProjectLayerCardsSection(p theme.Palette, m locales.Messages) {
	ui.Dynamic(func() {
		_ = a.Signals.Watch(kit.DomainSettings)
		a.ensureProjectLayersLoaded()
		if len(a.Settings.ProjectLayers.Items) == 0 {
			return
		}
		ui.Column().Key("set-project-layers").Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
			for idx, item := range a.Settings.ProjectLayers.Items {
				card := item
				cfg := card.Cfg
				ui.Column().Key(fmt.Sprintf("set-proj-layer-%d", idx)).Style(
					s.Width(s.Fill), s.Padding(14, 16), s.Gap(6),
					s.Radius(p.RCard), s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.LineSoft),
				).Children(func() {
					ui.Text(m.SettingsProjectConfigTitle(card.Name)).Style(s.FontSize(13), s.FontWeight(500), s.TextColor(p.Ink))
					ui.Text(cfg.Path).Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(p.InkFaint)).Selectable()

					if cfg.Error != "" {
						ui.Text(cfg.Error).Style(s.FontSize(12), s.TextColor(p.Danger)).Selectable()
					}
					if cfg.Error == "" && len(cfg.Overrides) == 0 && len(cfg.Loosened) == 0 && len(cfg.Refused) == 0 {
						ui.Text(m.SettingsProjectConfigNoOverrides()).Style(s.FontSize(12), s.TextColor(p.InkMuted))
					}
					for _, ov := range cfg.Overrides {
						ui.Column().Style(s.Width(s.Fill), s.Gap(2), s.Padding(2, 0)).Children(func() {
							ui.Text(ov.Key).Style(s.Font("monospace"), s.FontSize(12), s.TextColor(p.Ink))
							ui.Row().Style(s.Padding(0, 0, 0, 12), s.Gap(4), s.Wrap(true)).Children(func() {
								ui.Text(m.SettingsProjectConfigProjectVal()).Style(s.FontSize(12), s.TextColor(p.InkMuted))
								ui.Text(ov.ProjectValue).Style(s.Font("monospace"), s.FontSize(12), s.TextColor(p.Ink))
							})
							ui.Row().Style(s.Padding(0, 0, 0, 12), s.Gap(4), s.Wrap(true)).Children(func() {
								ui.Text(m.SettingsProjectConfigGlobalVal()).Style(s.FontSize(12), s.TextColor(p.InkMuted))
								ui.Text(ov.GlobalValue).Style(s.Font("monospace"), s.FontSize(12), s.TextColor(p.InkMuted))
								modeLabel := m.SettingsProjectConfigCovered()
								if ov.Kind == "array" {
									modeLabel = m.SettingsProjectConfigReplaced()
								}
								ui.Text(m.SettingsProjectConfigOverrodeMode(modeLabel)).Style(s.FontSize(12), s.TextColor(p.Accent))
							})
						})
					}
					for _, key := range cfg.Loosened {
						ui.Row().Style(s.Gap(6), s.Wrap(true)).Children(func() {
							ui.Text(key).Style(s.Font("monospace"), s.FontSize(12), s.TextColor(p.Ink))
							ui.Text(m.SettingsProjectConfigLoosened()).Style(s.FontSize(12), s.TextColor(p.InkMuted))
						})
					}
					for _, key := range cfg.Refused {
						ui.Row().Style(s.Gap(6), s.Wrap(true)).Children(func() {
							ui.Text(key).Style(s.Font("monospace"), s.FontSize(12), s.TextColor(p.Ink))
							ui.Text(m.SettingsProjectConfigRefused()).Style(s.FontSize(12), s.TextColor(p.InkMuted))
						})
					}
				})
			}
		})
	})
}

// buildChatWorkspaceRootRow 渲染通用设置页的「聊天临时工作区目录」行，支持原生目录选择、安全校验内联提示与一键恢复默认。
func (a *view) buildChatWorkspaceRootRow(p theme.Palette, m locales.Messages) {
	errSig := ui.NewSignal("")
	ui.Dynamic(func() {
		_ = a.Signals.Watch(kit.DomainSettings)
		curRoot := a.ChatWorkspaceRoot()
		hasCustom := strings.TrimSpace(a.Prefs.ChatWorkspaceRoot) != ""
		detail := "无项目聊天写脚本或运行命令时使用的默认沙箱目录：" + curRoot
		kit.SettingsRow("聊天临时工作区", detail, p, func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
				kit.MiniActionButton("set-chat-ws-reveal", icons.ExternalLink, m.SettingsRevealInFinder(), p, func() {
					mygo.Shell.ShowItemInFolder(curRoot)
				})
				if hasCustom {
					kit.SettingsButton("set-chat-ws-reset", "恢复默认", p, func() {
						a.Prefs.ChatWorkspaceRoot = ""
						errSig.Set("")
						a.SavePreferences()
						a.PushToast(ui.Toast{Title: "已恢复默认聊天临时工作区目录", Type: "success"})
						a.Signals.Notify(kit.DomainSettings)
					})
				}
				kit.SettingsButton("set-chat-ws-pick", "更改目录", p, func() {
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
								msg := "该目录不可作为聊天临时工作区（请勿选择系统目录、主目录本身或 Plume 数据目录）"
								errSig.Set(msg)
								a.PushToast(ui.Toast{Title: msg, Type: "error"})
								return
							}
							errSig.Set("")
							a.Prefs.ChatWorkspaceRoot = valid
							a.SavePreferences()
							a.PushToast(ui.Toast{Title: "已更新聊天临时工作区目录", Type: "success"})
							a.Signals.Notify(kit.DomainSettings)
						})
					}()
				})
			})
		})
	})
	ui.Show(func() bool { return errSig.Get() != "" }, func() {
		ui.Row().Key("set-chat-ws-err-row").Style(s.Width(s.Fill), s.Padding(0, 14, 10, 14)).Children(func() {
			ui.Text(errSig).Style(s.FontSize(12), s.TextColor(p.Danger))
		})
	})
}

func formatAlwaysAllowSubject(m locales.Messages, grant agent.AlwaysAllowGrant) string {
	if rest, ok := strings.CutPrefix(grant.Subject, "read:"); ok {
		return m.SettingsAlwaysAllowRead(rest)
	}
	if rest, ok := strings.CutPrefix(grant.Subject, "write:"); ok {
		return m.SettingsAlwaysAllowWrite(rest)
	}
	if rest, ok := strings.CutPrefix(grant.Subject, "bash:"); ok {
		return m.SettingsAlwaysAllowBash(rest)
	}
	return grant.Subject
}

func formatAlwaysAllowOwner(m locales.Messages, plugin string) string {
	switch plugin {
	case "":
		return m.SettingsAlwaysAllowCore()
	case "plume.tools":
		return m.SettingsAlwaysAllowTools()
	default:
		return plugin
	}
}

func (a *view) buildAlwaysAllowRow(p theme.Palette, m locales.Messages) {
	ui.Dynamic(func() {
		_ = a.Signals.Watch(kit.DomainSettings)
		var grants []agent.AlwaysAllowGrant
		if a.RT != nil && a.RT.AlwaysAllow != nil {
			grants = a.RT.AlwaysAllow.List()
		}
		detail := m.SettingsAlwaysAllowEmpty()
		if len(grants) > 0 {
			detail = m.SettingsAlwaysAllowDetail()
		}
		ui.Column().Key("set-always-allow").Style(s.Width(s.Fill), s.Padding(14, 16), s.Gap(10)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.GapX(16), s.GapY(8), s.Align(s.Center)).Children(func() {
				ui.Column().Style(s.Grow(1), s.Basis(180), s.MinWidth(0), s.MaxWidth(s.Percent(100)), s.Gap(3)).Children(func() {
					ui.Text(m.SettingsAlwaysAllowTitle()).Style(s.FontSize(13.5), s.FontWeight(500), s.TextColor(p.Ink))
					ui.Text(detail).Style(s.FontSize(11.5), s.TextColor(p.InkFaint)).Selectable()
				})
				if len(grants) > 0 {
					action.Button(p, action.ButtonSpec{
						Key: "set-always-allow-clear", Label: m.SettingsAlwaysAllowClear(), Tone: action.ToneGhost, Size: action.SizeSM,
						OnClick: func() {
							if err := a.RT.AlwaysAllow.Clear(); err != nil {
								a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
							}
							a.Signals.Notify(kit.DomainSettings)
						},
					})
				}
			})
			if len(grants) > 0 {
				ui.Column().Style(s.Width(s.Fill)).Dividers(s.Rule{Width: 1, Color: p.LineSoft}).Children(func() {
					for idx, item := range grants {
						grant := item
						ui.Row().Key(fmt.Sprintf("set-aa-item-%d", idx)).Style(
							s.Width(s.Fill), s.Wrap(true), s.Padding(8, 0), s.GapX(12), s.GapY(6), s.Align(s.Center),
						).Children(func() {
							ui.Column().Style(s.Grow(1), s.Basis(180), s.MinWidth(0), s.MaxWidth(s.Percent(100)), s.Gap(2)).Children(func() {
								ui.Text(formatAlwaysAllowSubject(m, grant)).Style(s.Font("monospace"), s.FontSize(12), s.TextColor(p.Ink)).Selectable()
								ui.Text(formatAlwaysAllowOwner(m, grant.Plugin)).Style(s.FontSize(11), s.TextColor(p.InkFaint))
							})
							action.Button(p, action.ButtonSpec{
								Key: fmt.Sprintf("set-aa-revoke-%d", idx), Label: m.SettingsAlwaysAllowRevoke(), Tone: action.ToneGhost, Size: action.SizeSM,
								OnClick: func() {
									if err := a.RT.AlwaysAllow.Revoke(grant); err != nil {
										a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
									}
									a.Signals.Notify(kit.DomainSettings)
								},
							})
						})
					}
				})
			}
		})
	})
}
