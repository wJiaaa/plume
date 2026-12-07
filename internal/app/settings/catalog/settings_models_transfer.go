// settings_models_transfer.go 渲染导入供应商预览弹窗（对齐 Electron ProviderImportModal）：逐行标明新增/覆盖与密钥去向，勾选后才写。
package catalog

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/core/llm/transfer"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildProviderImportDialog(p theme.Palette, m locales.Messages) {
	ui.DynamicOn(func() *state.ProviderImportModalState {
		_ = a.Signals.Watch(kit.DomainSettings)
		_ = a.Signals.Watch(kit.DomainOverlays)
		return a.Settings.SettingsModels.ImportModal
	}, func(d *state.ProviderImportModalState) {
		if d == nil {
			return
		}
		a.buildProviderImportDialogBody(d, p, m)
	})
}

func (a *view) buildProviderImportDialogBody(d *state.ProviderImportModalState, p theme.Palette, m locales.Messages) {
	closeModal := func() {
		a.Settings.SettingsModels.ImportModal = nil
		a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
	}
	selRev := ui.NewSignal(uint64(0))
	bump := func() { selRev.Set(selRev.Peek() + 1) }
	scrollSt := kit.EnsureScroll(&d.Scroll)

	computePlan := func() (chosen []llm.ProviderConfig, adds, replaces int, allSelected bool) {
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
		return chosen, adds, replaces, len(chosen) == len(d.Preview.Entries)
	}

	overlay.ModalDialog(p, overlay.ModalDialogSpec{
		DialogKey: "provider-import-dialog",
		Label:     m.ProviderTransferImportTitle(),
		Width:     560,
		EstHeight: 460,
		OnClose:   closeModal,
		Body: func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(theme.Space20), s.Gap(theme.Space12)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
					ui.Text(m.ProviderTransferImportTitle()).Style(s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink))
					display.Badge(p, display.BadgeSpec{
						Text:     fmt.Sprintf("%d", len(d.Preview.Entries)),
						Tone:     display.BadgeNeutral,
						FontSize: theme.FontMicro,
					})
				})

				ui.Dynamic(func() {
					_ = selRev.Get()
					_, _, _, allSelected := computePlan()
					selectLabel, selectIcon := m.SettingsArchivedSelectAll(), icons.Square
					if allSelected {
						selectLabel, selectIcon = m.SettingsArchivedDeselectAll(), icons.CheckSquare
					}
					ui.Row().Style(s.Width(s.Fill)).Children(func() {
						action.Button(p, action.ButtonSpec{
							Key:   "pimp-select-all",
							Label: selectLabel,
							Icon:  selectIcon,
							Tone:  action.ToneGhost,
							Size:  action.SizeSM,
							OnClick: func() {
								if d.Selected == nil {
									d.Selected = map[string]bool{}
								}
								for _, entry := range d.Preview.Entries {
									if allSelected {
										delete(d.Selected, entry.Provider.ID)
									} else {
										d.Selected[entry.Provider.ID] = true
									}
								}
								bump()
							},
						})
					})
				})

				layout.NativeScroll(p, "provider-import-scroll", scrollSt, layout.NativeScrollOptions{
					MaxHeight:   300,
					Reduced:     a.ReduceMotion(),
					TopInset:    4,
					BottomInset: 4,
				}, func() {
					ui.Dynamic(func() {
						_ = selRev.Get()
						ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
							for _, entry := range d.Preview.Entries {
								buildProviderImportRow(entry, d, bump, p, m)
							}
						})
					})
				})
				if d.Preview.Dropped > 0 {
					ui.Text(m.ProviderTransferDropped(d.Preview.Dropped)).Style(s.FontSize(theme.FontLabel), s.TextColor(p.InkFaint))
				}

				ui.Dynamic(func() {
					_ = selRev.Get()
					chosen, adds, replaces, _ := computePlan()
					ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
						// 上面选择的后果，放在按下去之前会看的地方。
						ui.Text(m.ProviderTransferImportPlan(adds, replaces)).Style(
							s.FontSize(theme.FontCaption), s.FontFeatures("tnum"),
							s.TextColor(p.InkMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
						)
						overlay.DialogActionButton(p, "pimp-cancel", m.CommonCancel(), overlay.DialogToneSecondary, false, closeModal)
						overlay.DialogActionButton(p, "pimp-ok", m.ProviderTransferImportSelected(len(chosen)), overlay.DialogTonePrimary, len(chosen) == 0, func() {
							setproviders.ConfirmProviderImport(a.App, a.host.Providers, chosen)
						})
					})
				})
			})
		},
	})
}

func buildProviderImportRow(entry transfer.ProviderImportEntry, d *state.ProviderImportModalState, onToggle func(), p theme.Palette, m locales.Messages) {
	id := entry.Provider.ID
	checked := d.Selected[id]
	bg, border := p.Card, p.Line
	hoverBg := p.CardHover.Alpha(0.4)
	if checked {
		bg, border = p.Accent.Alpha(0.04), p.Accent.Alpha(0.4)
		hoverBg = bg
	}
	row := ui.ButtonBase().Key("pimp-row-"+id).Style(
		s.Width(s.Fill), s.Padding(theme.Space10), s.Radius(p.RBtn),
		s.Gap(theme.Space10), s.Align(s.Center), s.Cursor(s.CursorPointer),
		s.Background(bg), s.BorderWidth(1), s.BorderColor(border),
		s.Hover(s.Background(hoverBg)),
		theme.HoverAttr(p.Animating),
	).Label(entry.Provider.Name).Checked(checked)
	row.Children(func() {
		cbIc, cbCol := icons.Square, p.InkFaint
		if checked {
			cbIc, cbCol = icons.CheckSquare, p.Accent
		}
		ui.Icon(cbIc).Style(s.Width(16), s.Height(16), s.TextColor(cbCol), s.NoShrink(true))
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
				ui.Text(entry.Provider.Name).Style(s.FontSize(theme.FontControl), s.TextColor(p.Ink), s.SingleLine(true), s.MinWidth(0))
				badgeTxt, badgeTone := m.ProviderTransferBadgeAdd(), display.BadgeNeutral
				if entry.Action == "replace" {
					badgeTxt, badgeTone = m.ProviderTransferBadgeReplace(), display.BadgeInfo
				}
				display.Badge(p, display.BadgeSpec{Text: badgeTxt, Tone: badgeTone, FontSize: theme.FontMicro})
			})
			ui.Text(entry.Provider.BaseURL).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.TextColor(p.InkFaint), s.SingleLine(true), s.MinWidth(0))
			if entry.KeepsLocalKey && entry.HostChanged {
				ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space4), s.Align(s.Center)).Children(func() {
					ui.Icon(icons.TriangleAlert).Style(s.Width(12), s.Height(12), s.TextColor(p.Warning), s.NoShrink(true))
					ui.Text(m.ProviderTransferKeyKeptHostChanged()).Style(
						s.FontSize(theme.FontCaption), s.TextColor(p.Warning), s.MaxLines(2), s.Grow(1), s.MinWidth(0),
					)
				})
			}
		})
		ui.Box().Style(s.Padding(theme.Space2, theme.Space6), s.Radius(p.RXS), s.Background(p.Shell), s.NoShrink(true)).Children(func() {
			ui.Text(m.ProviderTransferModelCount(entry.ModelCount)).Style(
				s.Font("monospace"), s.FontSize(theme.FontCaption), s.TextColor(p.InkFaint), s.SingleLine(true),
			)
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
		ui.Box().Style(s.NoShrink(true)).Label(keyTip).Tooltip(keyTip).Children(func() {
			ui.Icon(icons.Lock).Style(s.Width(14), s.Height(14), s.TextColor(keyCol))
		})
	})
	row.OnClick(func() {
		if d.Selected == nil {
			d.Selected = map[string]bool{}
		}
		if d.Selected[id] {
			delete(d.Selected, id)
		} else {
			d.Selected[id] = true
		}
		if onToggle != nil {
			onToggle()
		}
	})
}
