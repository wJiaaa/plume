// provider_scripts.go 实现环境卡片页头「项目脚本」（scripts）分节提供器：
// 支持未配置、停止待运行（分体主按钮+下拉菜单）、运行中+端口三态入口与独立脚本下拉 Popover，且不点亮 attention。
package registry

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/environment"
	"plume/internal/core/workspace/project/scripts"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/theme"
)

type scriptsProvider struct{}

// NewScriptsProvider 返回环境卡片页头「项目脚本」分节提供器（PlaceHead, Order 10）。
func NewScriptsProvider() SectionProvider { return scriptsProvider{} }

func (scriptsProvider) ID() environment.SectionID { return SectionScripts }
func (scriptsProvider) Place() environment.Place  { return environment.PlaceHead }
func (scriptsProvider) Order() int                { return 10 }
func (scriptsProvider) Title(ctx ProviderContext) string {
	return ctx.labels().SectionScripts
}

// Attention 始终返回空字符串：项目脚本（含运行中 dev server）不点亮顶栏 attention。
func (scriptsProvider) Attention(ProviderContext) string { return "" }

func (scriptsProvider) Build(c *ui.Context, p theme.Palette, ctx ProviderContext) environment.SectionSnapshot {
	lbl := ctx.labels()
	snap := environment.SectionSnapshot{
		ID:    SectionScripts,
		Place: environment.PlaceHead,
		Order: 10,
		Label: lbl.SectionScripts,
	}
	if !ctx.Host.HasProject && strings.TrimSpace(ctx.ProjectID) == "" {
		return snap
	}
	snap.HasContent = true
	snap.Running = ctx.RunningScript != nil
	snap.ItemCount = len(ctx.Scripts)
	snap.Render = func(c *ui.Context, p theme.Palette) {
		renderScriptsEntry(c, p, ctx)
	}
	return snap
}

func resolvePrimaryScript(ctx ProviderContext) (scripts.ProjectScript, bool) {
	if ctx.PrimaryScript != nil {
		return *ctx.PrimaryScript, true
	}
	for _, s := range ctx.Scripts {
		if !s.RunOnWorktreeCreate {
			return s, true
		}
	}
	if len(ctx.Scripts) > 0 {
		return ctx.Scripts[0], true
	}
	return scripts.ProjectScript{}, false
}

func renderScriptsEntry(c *ui.Context, p theme.Palette, ctx ProviderContext) {
	lbl := ctx.labels()
	ic := ctx.icons()
	rt := ctx.Runtime
	menuOpen := rt != nil && rt.ScriptsMenuOpen
	var anchor *ui.Handle
	if rt != nil {
		anchor = &rt.ScriptsAnchor
	}
	toggleMenu := func() {
		if ctx.EnvState != nil {
			ctx.EnvState.CloseMenus()
		}
		if rt != nil {
			rt.ScriptsMenuOpen = !rt.ScriptsMenuOpen
		}
	}

	// 态 1：运行中 + 端口（优先展示当前运行的项目脚本、端口签点击经 URLOpener 打开、悬停单条停止）。
	if ctx.RunningScript != nil {
		run := *ctx.RunningScript
		fact := ""
		tip := run.Name
		var onClick func()
		if run.Port > 0 {
			fact = fmt.Sprintf(":%d", run.Port)
		}
		targetURL := strings.TrimSpace(run.URL)
		if targetURL == "" && run.Port > 0 {
			targetURL = fmt.Sprintf("http://127.0.0.1:%d/", run.Port)
		}
		if targetURL != "" {
			tip = lbl.OpenPortTip(targetURL)
			onClick = func() { ctx.openURL(targetURL) }
		} else if run.JobID != "" && ctx.OnOpenJob != nil {
			sid := ctx.Host.SessionID
			jid := run.JobID
			onClick = func() { ctx.OnOpenJob(sid, jid) }
		}
		var onStop func()
		if ctx.OnStopScript != nil {
			onStop = func() { ctx.OnStopScript(run) }
		}
		table.EnvironmentRow(c, p, table.EnvironmentRowSpec{
			Key:            "env-scripts-running",
			Icon:           ic.Terminal,
			Title:          run.Name,
			Fact:           fact,
			Running:        true,
			RingColor:      environment.CardSurfaceColor(p),
			Tip:            tip,
			OnClick:        onClick,
			ActionLabel:    lbl.StopAction,
			ActionDisabled: rt != nil && rt.BusyScriptID == run.ScriptID && run.ScriptID != "",
			OnAction:       onStop,
		})
		return
	}

	// 态 2：已配置（停止态）——左半一键运行主脚本，右半下拉菜单列出全部脚本/编辑/待导入/添加。
	if primary, ok := resolvePrimaryScript(ctx); ok {
		prim := primary
		table.EnvironmentSplitRow(c, p, table.EnvironmentSplitRowSpec{
			Key:       "env-scripts-split",
			Icon:      ic.ScriptIcon(prim.Icon),
			Title:     prim.Name,
			Tip:       lbl.RunScriptTip(prim.Name),
			AriaLabel: lbl.SectionScripts,
			MenuLabel: lbl.ScriptActions,
			Open:      menuOpen,
			Anchor:    anchor,
			OnClick: func() {
				if rt != nil {
					rt.ScriptsMenuOpen = false
				}
				if ctx.OnRunScript != nil {
					ctx.OnRunScript(prim)
				}
			},
			OnMenuClick: toggleMenu,
		})
		return
	}

	// 态 3a：未配置但仓库 .plume/scripts.json 有可导入项——整行下拉按钮。
	if len(ctx.ImportableScripts) > 0 {
		table.EnvironmentSplitRow(c, p, table.EnvironmentSplitRowSpec{
			Key:         "env-scripts-import-entry",
			Icon:        ic.Configure,
			Title:       lbl.SectionScripts,
			AriaLabel:   lbl.SectionScripts,
			MenuLabel:   lbl.ScriptActions,
			Open:        menuOpen,
			Anchor:      anchor,
			OnMenuClick: toggleMenu,
		})
		return
	}

	// 态 3b：未配置且无可导入项——整行「添加项目脚本」入口。
	table.EnvironmentRow(c, p, table.EnvironmentRowSpec{
		Key:   "env-scripts-empty-add",
		Icon:  ic.Add,
		Title: lbl.AddProjectScript,
		OnClick: func() {
			if ctx.OnAddScript != nil {
				ctx.OnAddScript()
			}
		},
	})
}

func buildScriptsMenuPopover(c *ui.Context, p theme.Palette, ctx ProviderContext) {
	rt := ctx.Runtime
	if rt == nil {
		return
	}
	lbl := ctx.labels()
	ic := ctx.icons()
	menuW := overlay.PopoverWidthDefault
	if r := rt.ScriptsAnchor.Bounds(c); r.W > 0 {
		menuW = r.W
	}
	overlay.Popover(c, p, overlay.PopoverSpec{
		Key:          "env-scripts-popover",
		AnchorHandle: rt.ScriptsAnchor,
		Placement:    overlay.PlacementBottom,
		Align:        overlay.AlignStart,
		Width:        menuW,
		MaxHeight:    overlay.PopoverMaxHeight,
		Surface:      overlay.SurfaceMenu,
		Role:         ui.RoleMenu,
		Label:        lbl.ScriptActions,
		OnClose: func() {
			rt.ScriptsMenuOpen = false
		},
		Body: func(ui.Element) {
			for i, raw := range ctx.Scripts {
				sc := raw
				renderScriptMenuRow(c, p, fmt.Sprintf("env-script-item-%d-%s", i, sc.ID), sc, ctx)
			}
			if len(ctx.ImportableScripts) > 0 {
				if len(ctx.Scripts) > 0 {
					overlay.MenuSeparator(c, p)
				}
				overlay.MenuSection(c, p, "env-scripts-repo-head", lbl.FromRepoFile, theme.Space4)
				for i, raw := range ctx.ImportableScripts {
					cand := raw
					overlay.MenuItem(c, p, overlay.MenuItemSpec{
						Key:          fmt.Sprintf("env-script-import-%d", i),
						Title:        cand.Name,
						Icon:         ic.ScriptIcon(cand.Icon),
						IconSize:     14,
						TrailingIcon: ic.Import,
						Tooltip:      lbl.ImportLabel(cand.Name),
						OnClick: func() {
							rt.ScriptsMenuOpen = false
							if ctx.OnImportScript != nil {
								ctx.OnImportScript(cand)
							}
						},
					})
				}
			}
			if len(ctx.Scripts) > 0 || len(ctx.ImportableScripts) > 0 {
				overlay.MenuSeparator(c, p)
			}
			overlay.MenuItem(c, p, overlay.MenuItemSpec{
				Key:      "env-script-add",
				Title:    lbl.AddScript,
				Icon:     ic.Add,
				IconSize: 14,
				OnClick: func() {
					rt.ScriptsMenuOpen = false
					if ctx.OnAddScript != nil {
						ctx.OnAddScript()
					}
				},
			})
		},
	})
}

func renderScriptMenuRow(c *ui.Context, p theme.Palette, key string, sc scripts.ProjectScript, ctx ProviderContext) {
	lbl := ctx.labels()
	ic := ctx.icons()
	rt := ctx.Runtime
	row := ui.Row(c.Key(key)).FillWidth().Height(overlay.PopoverMenuRowH).AlignItems(ui.Center).
		Radius(overlay.PopoverRowRadius(p)).Padding(0, theme.Space4, 0, 0)
	hovered := row.Hovered()
	bg := ui.Transparent
	if hovered {
		bg = p.CardHover
	}
	p.Hover(row.Background(bg))
	row.Children(func() {
		runBtn := ui.ButtonBase(c.Key(key+"-run")).Grow(1).MinWidth(0).FillHeight().
			Padding(0, theme.Space8).AlignItems(ui.Center).Cursor(ui.CursorPointer).
			Role(ui.RoleMenuItem).Label(sc.Name)
		runBtn.OnClick(func() {
			if rt != nil {
				rt.ScriptsMenuOpen = false
			}
			if ctx.OnRunScript != nil {
				ctx.OnRunScript(sc)
			}
		})
		runBtn.Children(func() {
			ui.Row(c).FillWidth().Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, ic.ScriptIcon(sc.Icon)).Size(14, 14).TextColor(p.InkMuted).Shrink(0)
				ui.Text(c, sc.Name).FontSize(theme.FontTitle).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
			})
		})
		if ctx.OnEditScript != nil {
			action.IconButton(c, p, action.IconSpec{
				Key:      key + "-edit",
				Icon:     ic.Edit,
				Label:    lbl.EditScriptLabel(sc.Name),
				Tooltip:  lbl.EditScriptLabel(sc.Name),
				Size:     22,
				IconSize: 12,
				Radius:   p.RSM,
				Tone:     action.IconToneMuted,
				OnClick: func() {
					if rt != nil {
						rt.ScriptsMenuOpen = false
					}
					ctx.OnEditScript(sc)
				},
			})
		}
	})
}
