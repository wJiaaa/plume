// settings_models_transfer.go 渲染导入供应商预览弹窗（对齐 Electron ProviderImportModal）：逐行标明新增/覆盖与密钥去向，勾选后才写。
package catalog

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/llm"
	"plume/internal/core/llm/transfer"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"

	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildProviderImportDialog(c *ui.Context, p theme.Palette, m locales.Messages) {
	d := a.Settings.SettingsModels.ImportModal
	if d == nil {
		return
	}
	closeModal := func() { a.Settings.SettingsModels.ImportModal = nil }

	var chosen []llm.ProviderConfig
	adds, replaces := 0, 0
	for _, entry := range d.Preview.Entries {
		if !d.Selected[entry.Provider.ID] {
			continue
		}
		chosen = append(chosen, entry.Provider)
		if entry.Action == "replace" {
			replaces++
		} else {
			adds++
		}
	}
	allSelected := len(chosen) == len(d.Preview.Entries)

	overlay.ModalDialog(c, p, overlay.ModalDialogSpec{
		DialogKey: "provider-import-dialog",
		Label:     m.ProviderTransferImportTitle(),
		Width:     560,
		EstHeight: 460,
		OnClose:   closeModal,
		Body: func() {
			ui.Column(c).FillWidth().Padding(theme.Space20).Gap(theme.Space12).Children(func() {
				ui.Row(c).FillWidth().Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, m.ProviderTransferImportTitle()).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
					display.Badge(c, p, display.BadgeSpec{
						Text:     fmt.Sprintf("%d", len(d.Preview.Entries)),
						Tone:     display.BadgeNeutral,
						FontSize: theme.FontMicro,
					})
				})

				selectLabel, selectIcon := m.SettingsArchivedSelectAll(), icons.Square
				if allSelected {
					selectLabel, selectIcon = m.SettingsArchivedDeselectAll(), icons.CheckSquare
				}
				ui.Row(c).FillWidth().Children(func() {
					action.Button(c, p, action.ButtonSpec{
						Key:   "pimp-select-all",
						Label: selectLabel,
						Icon:  selectIcon,
						Tone:  action.ToneGhost,
						Size:  action.SizeSM,
						OnClick: func() {
							for _, entry := range d.Preview.Entries {
								if allSelected {
									delete(d.Selected, entry.Provider.ID)
								} else {
									d.Selected[entry.Provider.ID] = true
								}
							}
						},
					})
				})

				ui.Column(c).FillWidth().MaxHeight(300).Children(func() {
					layout.NativeScroll(c, p, "provider-import-scroll", &d.Scroll, layout.NativeScrollOptions{
						Reduced:     a.ReduceMotion(c),
						TopInset:    4,
						BottomInset: 4,
					}, func() {
						ui.Column(c).FillWidth().Gap(theme.Space6).Children(func() {
							for _, entry := range d.Preview.Entries {
								buildProviderImportRow(c, entry, d, p, m)
							}
						})
					})
				})
				if d.Preview.Dropped > 0 {
					ui.Text(c, m.ProviderTransferDropped(d.Preview.Dropped)).FontSize(theme.FontLabel).TextColor(p.InkFaint)
				}

				ui.Row(c).FillWidth().Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
					// 上面选择的后果，放在按下去之前会看的地方。
					ui.Text(c, m.ProviderTransferImportPlan(adds, replaces)).FontSize(theme.FontCaption).FontFeatures("tnum").
						TextColor(p.InkMuted).SingleLine().Grow(1).MinWidth(0)
					overlay.DialogActionButton(c, p, "pimp-cancel", m.CommonCancel(), overlay.DialogToneSecondary, false, closeModal)
					overlay.DialogActionButton(c, p, "pimp-ok", m.ProviderTransferImportSelected(len(chosen)), overlay.DialogTonePrimary, len(chosen) == 0, func() {
						setproviders.ConfirmProviderImport(a.App, a.host.Providers, chosen)
					})
				})
			})
		},
	})
}

func buildProviderImportRow(c *ui.Context, entry transfer.ProviderImportEntry, d *state.ProviderImportModalState, p theme.Palette, m locales.Messages) {
	id := entry.Provider.ID
	checked := d.Selected[id]
	row := ui.ButtonBase(c.Key("pimp-row-" + id)).FillWidth().Padding(theme.Space10).Radius(p.RBtn).
		Gap(theme.Space10).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(entry.Provider.Name).Checked(checked)
	bg, border := p.Card, p.Line
	switch {
	case checked:
		bg, border = p.Accent.Alpha(0.04), p.Accent.Alpha(0.4)
	case row.Hovered():
		bg = p.CardHover.Alpha(0.4)
	}
	p.Hover(row.Background(bg).Border(1, border)).Children(func() {
		cbIc, cbCol := icons.Square, p.InkFaint
		if checked {
			cbIc, cbCol = icons.CheckSquare, p.Accent
		}
		ui.Icon(c, cbIc).Size(16, 16).TextColor(cbCol).Shrink(0)
		ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
			ui.Row(c).FillWidth().Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, entry.Provider.Name).FontSize(theme.FontControl).TextColor(p.Ink).SingleLine().MinWidth(0)
				badgeTxt, badgeTone := m.ProviderTransferBadgeAdd(), display.BadgeNeutral
				if entry.Action == "replace" {
					badgeTxt, badgeTone = m.ProviderTransferBadgeReplace(), display.BadgeInfo
				}
				display.Badge(c, p, display.BadgeSpec{Text: badgeTxt, Tone: badgeTone, FontSize: theme.FontMicro})
			})
			ui.Text(c, entry.Provider.BaseURL).Font("monospace").FontSize(theme.FontLabel).TextColor(p.InkFaint).SingleLine().MinWidth(0)
			if entry.KeepsLocalKey && entry.HostChanged {
				ui.Row(c).FillWidth().Gap(theme.Space4).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, icons.TriangleAlert).Size(12, 12).TextColor(p.Warning).Shrink(0)
					ui.Text(c, m.ProviderTransferKeyKeptHostChanged()).FontSize(theme.FontCaption).TextColor(p.Warning).MaxLines(2).Grow(1).MinWidth(0)
				})
			}
		})
		ui.Box(c).Padding(theme.Space2, theme.Space6).Radius(p.RXS).Background(p.Shell).Shrink(0).Children(func() {
			ui.Text(c, m.ProviderTransferModelCount(entry.ModelCount)).Font("monospace").FontSize(theme.FontCaption).
				TextColor(p.InkFaint).SingleLine()
		})
		// 三种状态，因为「文件里没有 key」有两种意思：沿用本机的，或导入后要自己填。
		keyTip, keyCol := m.ProviderTransferKeyMissing(), p.Danger
		switch {
		case entry.HasAPIKey:
			keyTip, keyCol = m.ProviderTransferKeyIncluded(), p.Ok
		case entry.KeepsLocalKey:
			keyTip, keyCol = m.ProviderTransferKeyKept(), p.InkFaint
			if entry.HostChanged {
				keyTip = m.ProviderTransferKeyKeptHostChanged()
				keyCol = p.Warning
			}
		}
		ui.Box(c).Shrink(0).Label(keyTip).Tooltip(keyTip).Children(func() {
			ui.Icon(c, icons.Lock).Size(14, 14).TextColor(keyCol)
		})
	})
	row.OnClick(func() {
		if d.Selected[id] {
			delete(d.Selected, id)
		} else {
			d.Selected[id] = true
		}
	})
}
