// lsp_page.go 渲染「设置 › 语言服务（LSP）」页面主体：简洁页头、工作区切换条与 5 大语言 LSP 探测区块。
package searchindex

import (
	"context"
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// BuildLSPPage 渲染「设置 › 语言服务（LSP）」主体页面。
func BuildLSPPage(st *LSPState, host LSPHost) {
	if st == nil {
		return
	}
	st.ensureSignals()
	ui.OnCleanup(func() {
		st.cancelCopiedTimer()
	})
	ui.Watch(st.projectMenuSig.Get, func(open, _ bool) {
		st.ProjectMenuOpen = open
	})

	ic := host.Icons.Resolve()
	wsMemo := ui.NewMemo(func() string {
		_ = st.rev.Get()
		ws, _ := activeWorkspace(st, host)
		return ws
	})

	ui.Column().Key("lsp-settings-page").Style(s.Width(s.Fill), s.Gap(theme.Space20)).Children(func() {
		table.PageHeader(table.PageHeaderSpec{
			Key:      "lsp-header",
			Icon:     icons.Code2,
			Title:    locales.SidxLSPTitle,
			Subtitle: locales.SidxLSPSubtitle,
		})

		ui.DynamicOn(wsMemo.Get, func(wsRoot string) {
			_, wsName := activeWorkspace(st, host)
			ensureLSPProbed(st, host, wsRoot)

			if wsRoot == "" {
				feedback.Banner(feedback.BannerSpec{
					Key:    "lsp-no-workspace",
					Tone:   feedback.BannerInfo,
					Icon:   ic.Folder,
					Detail: locales.SidxNoWorkspaceHint,
				})
			} else {
				buildWorkspaceBarCard(st, host, wsRoot, wsName, ic)
			}

			buildLSPSection(st, host, wsRoot, ic)
		})
	})
}

func activeWorkspace(st *LSPState, host LSPHost) (root, displayName string) {
	if st != nil && strings.TrimSpace(st.SelectedWorkspace) != "" {
		ws := strings.TrimSpace(st.SelectedWorkspace)
		for _, pr := range host.Projects {
			if pr.RootPath == ws {
				return ws, pr.Name
			}
		}
		return ws, filepath.Base(ws)
	}
	if ws := strings.TrimSpace(host.WorkspaceRoot); ws != "" {
		for _, pr := range host.Projects {
			if pr.RootPath == ws {
				return ws, pr.Name
			}
		}
		return ws, filepath.Base(ws)
	}
	if len(host.Projects) > 0 {
		return strings.TrimSpace(host.Projects[0].RootPath), host.Projects[0].Name
	}
	return "", ""
}

func shouldRunAsync(host LSPHost) bool {
	return host.Update != nil || host.RunAsync != nil
}

func dispatchAsync(host LSPHost, fn func()) {
	if host.RunAsync != nil {
		host.RunAsync(fn)
		return
	}
	go fn()
}

func applyOnHostUI(host LSPHost, fn func()) {
	if host.Update != nil {
		host.Update(fn)
		return
	}
	fn()
}

func hostBaseCtx(host LSPHost) context.Context {
	if host.LifeCtx != nil {
		return host.LifeCtx
	}
	return context.Background()
}

func buildWorkspaceBarCard(st *LSPState, host LSPHost, wsRoot, wsName string, ic Icons) {
	r := theme.Reader()
	ui.Row().Key("lsp-ws-toolbar").Style(
		s.Width(s.Fill), s.Padding(theme.Space12, theme.Space16),
		s.Align(s.Center), s.GapX(theme.Space12), s.GapY(theme.Space8), s.Wrap(true),
		s.BorderWidth(1), s.Overflow(s.Clip),
		table.SectionCardStyle(r),
	).Children(func() {
		if len(host.Projects) > 1 {
			buildWorkspaceSelectMenu(st, host, wsName, ic)
			ui.Text(wsRoot).Style(
				s.Font("monospace"),
				s.FontSize(theme.FontLabel),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
				s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.Shrink(1), s.MinWidth(0),
			)
			return
		}
		ui.Row().Style(s.Grow(1), s.Basis(200), s.MinWidth(0), s.MaxWidth(s.Percent(100)), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
			ui.Icon(ic.Folder).Style(s.Width(14), s.Height(14), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })), s.NoShrink(true))
			ui.Text(wsName).Style(
				s.FontSize(theme.FontControl),
				s.FontWeight(s.Weight(theme.WeightMedium)),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
				s.SingleLine(true), s.NoShrink(true),
			)
			ui.Text(wsRoot).Style(
				s.Font("monospace"),
				s.FontSize(theme.FontLabel),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
				s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
			)
		})
	})
}

func buildWorkspaceSelectMenu(st *LSPState, host LSPHost, wsName string, ic Icons) {
	scopedPal, hasScoped := theme.Scoped()
	sel := form.Select(form.SelectSpec{
		Key:   "lsp-ws-select",
		Value: func() string { return wsName },
		Width: 240,
		Open:  st.projectMenuSig.Get,
	}).Label(locales.SidxWorkspaceLabel)
	m := sel.MenuBase(st.projectMenuSig)
	// 因为 MenuBase 会将 RoleButton 改写为 RoleMenuButton，所以显式保持 RoleButton + HasPopup(PopupMenu) 以兼容既有无障碍契约。
	sel.Role(ui.RoleButton).HasPopup(ui.PopupMenu)
	place := overlay.MenuPopupPlacement(overlay.AlignStart, false)

	renderPopup := func(panel ui.Element) {
		panel.Label(locales.SidxWorkspaceLabel)
		wsRoot, _ := activeWorkspace(st, host)
		overlay.RenderMenuPopup(panel, overlay.MenuPopupSpec{
			Key:       "lsp-ws-popover",
			Anchor:    sel,
			Align:     overlay.AlignStart,
			Width:     260,
			MaxHeight: overlay.PopoverMaxHeight,
		}, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
				for _, raw := range host.Projects {
					pr := raw
					selected := pr.RootPath == wsRoot
					overlay.BindMenuItem(m.Item(), overlay.MenuItemSpec{
						Key:              "lsp-ws-opt-" + pr.ID,
						Title:            pr.Name,
						Label:            locales.SidxWorkspaceLabel() + " · " + pr.Name,
						Icon:             ic.Folder,
						IconSize:         14,
						Selected:         func() bool { return selected },
						ReserveCheckSlot: true,
						OnClick: func() {
							st.SelectWorkspace(pr.RootPath)
						},
					})
				}
			})
		})
	}

	m.Popup(func(panel ui.Element) {
		// 因为 MenuBase 弹层回调在独立 layer 根执行、脱离外层 theme.With 作用域，所以这里透传局部主题快照。
		if hasScoped {
			theme.With(scopedPal, func() { renderPopup(panel) })
			return
		}
		renderPopup(panel)
	}, place)
}
