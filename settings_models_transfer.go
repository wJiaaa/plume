// settings_models_transfer.go 渲染导入供应商预览弹窗（对齐 Electron ProviderImportModal）：逐行标明新增/覆盖与密钥去向，勾选后才写。
package main

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"plume/internal/llm"
	"plume/internal/locales"
	"plume/internal/ui/action"
	"plume/internal/ui/data"
	"plume/internal/ui/overlay"
	"plume/internal/ui/theme"
)

func (a *app) buildProviderImportDialog(c *ui.Context, p palette, m locales.Messages) {
	d := a.settingsModels.importModal
	if d == nil {
		return
	}
	closeModal := func() { a.settingsModels.importModal = nil }

	var chosen []llm.ProviderConfig
	adds, replaces := 0, 0
	for _, entry := range d.preview.Entries {
		if !d.selected[entry.Provider.ID] {
			continue
		}
		chosen = append(chosen, entry.Provider)
		if entry.Action == "replace" {
			replaces++
		} else {
			adds++
		}
	}
	allSelected := len(chosen) == len(d.preview.Entries)

	overlay.ModalDialog(c, p.core, overlay.ModalDialogSpec{
		DialogKey: "provider-import-dialog",
		Label:     m.ProviderTransferImportTitle(),
		Width:     560,
		EstHeight: 460,
		OnClose:   closeModal,
		Body: func() {
			ui.Column(c).FillWidth().Padding(theme.Space20).Gap(theme.Space12).Children(func() {
				ui.Row(c).FillWidth().Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, m.ProviderTransferImportTitle()).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.ink)
					data.Badge(c, p.core, data.BadgeSpec{
						Text:     fmt.Sprintf("%d", len(d.preview.Entries)),
						Tone:     data.BadgeNeutral,
						FontSize: theme.FontMicro,
					})
				})

				selectLabel, selectIcon := m.SettingsArchivedSelectAll(), iconSquare
				if allSelected {
					selectLabel, selectIcon = m.SettingsArchivedDeselectAll(), iconCheckSquare
				}
				ui.Row(c).FillWidth().Children(func() {
					action.Button(c, p.core, action.ButtonSpec{
						Key:   "pimp-select-all",
						Label: selectLabel,
						Icon:  selectIcon,
						Tone:  action.ToneGhost,
						Size:  action.SizeSM,
						OnClick: func() {
							for _, entry := range d.preview.Entries {
								if allSelected {
									delete(d.selected, entry.Provider.ID)
								} else {
									d.selected[entry.Provider.ID] = true
								}
							}
						},
					})
				})

				ui.Column(c).FillWidth().MaxHeight(300).Children(func() {
					ui.Scroll(c.Key("provider-import-scroll")).Grow(1).MinHeight(0).FillWidth().TrackScroll(&d.scroll).Children(func() {
						ui.Column(c).FillWidth().Gap(theme.Space6).Children(func() {
							for _, entry := range d.preview.Entries {
								buildProviderImportRow(c, entry, d, p, m)
							}
						})
					})
				})
				if d.preview.Dropped > 0 {
					ui.Text(c, m.ProviderTransferDropped(d.preview.Dropped)).FontSize(theme.FontLabel).TextColor(p.inkFaint)
				}

				ui.Row(c).FillWidth().Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
					// 上面选择的后果，放在按下去之前会看的地方。
					ui.Text(c, m.ProviderTransferImportPlan(adds, replaces)).FontSize(theme.FontCaption).FontFeatures("tnum").
						TextColor(p.inkMuted).SingleLine().Grow(1).MinWidth(0)
					overlay.DialogActionButton(c, p.core, "pimp-cancel", m.CommonCancel(), overlay.DialogToneSecondary, false, closeModal)
					overlay.DialogActionButton(c, p.core, "pimp-ok", m.ProviderTransferImportSelected(len(chosen)), overlay.DialogTonePrimary, len(chosen) == 0, func() {
						a.confirmProviderImport(chosen)
					})
				})
			})
		},
	})
}

func buildProviderImportRow(c *ui.Context, entry llm.ProviderImportEntry, d *providerImportModalState, p palette, m locales.Messages) {
	id := entry.Provider.ID
	checked := d.selected[id]
	row := ui.ButtonBase(c.Key("pimp-row-" + id)).FillWidth().Padding(theme.Space10).Radius(p.rBtn).
		Gap(theme.Space10).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(entry.Provider.Name).Checked(checked)
	bg, border := p.card, p.line
	switch {
	case checked:
		bg, border = p.accent.Alpha(0.04), p.accent.Alpha(0.4)
	case row.Hovered():
		bg = p.cardHover.Alpha(0.4)
	}
	p.hover(row.Background(bg).Border(1, border)).Children(func() {
		cbIc, cbCol := iconSquare, p.inkFaint
		if checked {
			cbIc, cbCol = iconCheckSquare, p.accent
		}
		ui.Icon(c, cbIc).Size(16, 16).TextColor(cbCol).Shrink(0)
		ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
			ui.Row(c).FillWidth().Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, entry.Provider.Name).FontSize(theme.FontControl).TextColor(p.ink).SingleLine().MinWidth(0)
				badgeTxt, badgeTone := m.ProviderTransferBadgeAdd(), data.BadgeNeutral
				if entry.Action == "replace" {
					badgeTxt, badgeTone = m.ProviderTransferBadgeReplace(), data.BadgeInfo
				}
				data.Badge(c, p.core, data.BadgeSpec{Text: badgeTxt, Tone: badgeTone, FontSize: theme.FontMicro})
			})
			ui.Text(c, entry.Provider.BaseURL).Font("monospace").FontSize(theme.FontLabel).TextColor(p.inkFaint).SingleLine().MinWidth(0)
			if entry.KeepsLocalKey && entry.HostChanged {
				ui.Row(c).FillWidth().Gap(theme.Space4).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, iconTriangleAlert).Size(12, 12).TextColor(p.warning).Shrink(0)
					ui.Text(c, m.ProviderTransferKeyKeptHostChanged()).FontSize(theme.FontCaption).TextColor(p.warning).MaxLines(2).Grow(1).MinWidth(0)
				})
			}
		})
		ui.Box(c).Padding(theme.Space2, theme.Space6).Radius(p.rXS).Background(p.shell).Shrink(0).Children(func() {
			ui.Text(c, m.ProviderTransferModelCount(entry.ModelCount)).Font("monospace").FontSize(theme.FontCaption).
				TextColor(p.inkFaint).SingleLine()
		})
		// 三种状态，因为「文件里没有 key」有两种意思：沿用本机的，或导入后要自己填。
		keyTip, keyCol := m.ProviderTransferKeyMissing(), p.danger
		switch {
		case entry.HasAPIKey:
			keyTip, keyCol = m.ProviderTransferKeyIncluded(), p.ok
		case entry.KeepsLocalKey:
			keyTip, keyCol = m.ProviderTransferKeyKept(), p.inkFaint
			if entry.HostChanged {
				keyTip = m.ProviderTransferKeyKeptHostChanged()
				keyCol = p.warning
			}
		}
		ui.Box(c).Shrink(0).Label(keyTip).Tooltip(keyTip).Children(func() {
			ui.Icon(c, iconLock).Size(14, 14).TextColor(keyCol)
		})
	})
	row.OnClick(func() {
		if d.selected[id] {
			delete(d.selected, id)
		} else {
			d.selected[id] = true
		}
	})
}
