// toolbar.go 实现使用统计顶部筛选工具条（区间、自定义日期、供应商下拉、搜索、自动刷新与 CSV 导出）及 SettingsOverlayContributor。
package usage

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/usage"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

var (
	rangeOrder   = []domain.RangePreset{domain.RangeToday, domain.Range7D, domain.Range30D, domain.RangeAll, domain.RangeCustom}
	refreshSteps = []int64{0, 5, 30, 60}
)

// HasSettingsOverlay 报告供应商筛选下拉浮层或自定义日期日历弹层是否打开，防止外侧点击或 Escape 误关设置弹窗。
func (p *Plugin) HasSettingsOverlay() bool {
	p.syncPageVisible()
	provOpen := p.providerMenuOpen || (p.providerMenuOpenSig != nil && p.providerMenuOpenSig.Peek())
	dateOpen := p.datePickerOpen || (p.datePickerOpenSig != nil && p.datePickerOpenSig.Peek())
	return provOpen || dateOpen
}

// ResetSettingsOverlays 在切换设置章节或关闭设置弹窗时收起使用统计页子浮层。
func (p *Plugin) ResetSettingsOverlays() {
	p.pageVisible.Store(false)
	p.providerMenuOpen = false
	p.datePickerOpen = false
	if p.providerMenuOpenSig != nil {
		p.providerMenuOpenSig.Set(false)
	}
	if p.datePickerOpenSig != nil {
		p.datePickerOpenSig.Set(false)
	}
}

func (p *Plugin) setProviderMenuOpen(open bool) {
	p.providerMenuOpen = open
	if p.providerMenuOpenSig != nil {
		p.providerMenuOpenSig.Set(open)
	}
}

// BuildSettingsOverlays 在宿主顶层 Overlay 中渲染供应商下拉选择菜单。
func (p *Plugin) BuildSettingsOverlays(pal theme.Palette, m locales.Messages) {
	p.syncPageVisible()
	p.ensureSignals()
	overlay.PopoverHost(pal, func() bool {
		return p.providerMenuOpenSig.Get() || p.providerMenuOpen
	}, overlay.PopoverHostOptions{}, func() {
		overlay.Popover(pal, overlay.PopoverSpec{
			Key:          "usage-provider-popover",
			Anchor:       p.providerBtnHandle,
			Placement:    overlay.PlacementBottom,
			Align:        overlay.AlignStart,
			Width:        overlay.PopoverWidthDefault,
			MaxHeight:    280,
			Surface:      overlay.SurfaceMenu,
			HandleEscape: true,
			OnClose: func() {
				p.setProviderMenuOpen(false)
			},
			Body: func(_ ui.Element) {
				ui.DynamicOn(p.revSig.Get, func(uint64) {
					ui.Column().Key("usage-provider-menu-list").Style(s.Width(s.Fill), s.Gap(theme.Space2)).Children(func() {
						p.buildProviderMenuItem(pal, "", m.UsageProviderAll())
						for _, prov := range p.report.Providers {
							p.buildProviderMenuItem(pal, prov, prov)
						}
					})
				})
			},
		})
	})
}

func (p *Plugin) buildProviderMenuItem(pal theme.Palette, value, label string) {
	selected := strings.EqualFold(p.filter.Provider, value)
	attrs := []s.Attr{
		s.Width(s.Fill), s.Height(overlay.PopoverMenuRowH),
		s.Padding(0, theme.Space8), s.Radius(overlay.PopoverRowRadius(pal)),
		s.Align(s.Center), s.Cursor(s.CursorPointer),
	}
	if selected {
		attrs = append(attrs, s.Background(pal.AccentDim))
	} else {
		attrs = append(attrs, s.Background(s.Transparent), s.Hover(s.Background(pal.CardHover)))
	}
	row := ui.ButtonBase().Key("usage-prov-opt-" + value).Style(attrs...).Label(label)
	pal.Hover(row).Children(func() {
		ui.Text(label).Style(
			s.FontSize(theme.FontSmall), s.TextColor(pal.Ink),
			s.SingleLine(true), s.Grow(1), s.MinWidth(0),
		)
		if selected {
			ui.Icon(icons.Check).Style(s.Width(13), s.Height(13), s.TextColor(pal.Accent), s.NoShrink(true))
		}
	})
	row.OnClick(func() {
		p.filter.Provider = value
		p.setProviderMenuOpen(false)
		p.recomputeReport()
	})
}

func (p *Plugin) buildToolbar(pal theme.Palette, m locales.Messages) {
	reduced := p.app != nil && p.app.ReduceMotion()
	ui.Column().Key("usage-toolbar").Style(s.Width(s.Fill), s.Gap(theme.Space8)).Children(func() {
		// 第一行：区间分段器 + 自动刷新档位 + 手刷 + 导出 CSV
		ui.Row().Key("usage-toolbar-row1").Style(
			s.Width(s.Fill), s.Wrap(true), s.Gap(theme.Space8), s.Align(s.Center),
		).Children(func() {
			rangeLabels := []string{
				m.UsageRangeToday(), m.UsageRange7D(), m.UsageRange30D(), m.UsageRangeAll(), m.UsageRangeCustom(),
			}
			form.Segmented(pal, "usage-range-seg", p.rangeSig, rangeLabels, true, reduced, func(idx int) {
				p.rangeIdx = idx
				if idx >= 0 && idx < len(rangeOrder) {
					p.filter.Range = rangeOrder[idx]
					p.recomputeReport()
				}
			})

			ui.Box().Style(s.Grow(1), s.MinWidth(0))

			refreshLabels := []string{m.UsageAutoRefreshOff(), "5s", "30s", "60s"}
			form.Segmented(pal, "usage-refresh-seg", p.refreshSig, refreshLabels, true, reduced, func(idx int) {
				p.refreshIdx = idx
				if idx >= 0 && idx < len(refreshSteps) {
					p.refreshSec.Store(refreshSteps[idx])
				}
			})

			ui.Dynamic(func() {
				loading := p.loadingSig.Get() || p.loading.Load()
				exportBusy := p.exportBusySig.Get()
				_ = p.revSig.Get()
				action.Button(pal, action.ButtonSpec{
					Key:      "usage-refresh-btn",
					Label:    m.UsageRefreshNow(),
					Icon:     icons.RefreshCw,
					Tone:     action.ToneOutline,
					Size:     action.SizeSM,
					Disabled: loading,
					OnClick: func() {
						p.dirty.Store(true)
						p.RefreshAsync()
					},
				})
				action.Button(pal, action.ButtonSpec{
					Key:      "usage-export-csv-btn",
					Label:    m.UsageExportCSV(),
					Icon:     icons.Download,
					Tone:     action.ToneOutline,
					Size:     action.SizeSM,
					Disabled: exportBusy || len(p.report.FilteredRows) == 0,
					OnClick: func() {
						p.exportCSVAsync(m)
					},
				})
			})
		})

		// 第二行：供应商筛选按钮 + 模型/供应商搜索框
		ui.Row().Key("usage-toolbar-row2").Style(
			s.Width(s.Fill), s.Wrap(true), s.Gap(theme.Space8), s.Align(s.Center),
		).Children(func() {
			provLabelFn := func() string {
				_ = p.revSig.Get()
				if strings.TrimSpace(p.filter.Provider) != "" {
					return p.filter.Provider
				}
				return m.UsageProviderAll()
			}
			provBtn := ui.ButtonBase().Key("usage-provider-btn").Style(
				s.Height(theme.HeightMD), s.Padding(0, theme.Space10), s.Gap(theme.Space6),
				s.Radius(pal.RBtn), s.Background(pal.Card), s.BorderWidth(1), s.BorderColor(pal.LineSoft),
				s.Hover(s.Background(pal.CardHover)), s.Align(s.Center), s.Cursor(s.CursorPointer),
			).Ref(&p.providerBtnHandle).Label(provLabelFn)
			pal.Hover(provBtn).Children(func() {
				ui.Icon(icons.ListFilter).Style(s.Width(12.5), s.Height(12.5), s.TextColor(pal.InkMuted), s.NoShrink(true))
				ui.Text(provLabelFn).Style(s.FontSize(theme.FontSmall), s.TextColor(pal.Ink), s.NoWrap(true))
				action.DropdownChevron("usage-provider-chev", func() bool { return p.providerMenuOpenSig.Get() || p.providerMenuOpen }, 12, pal.InkFaint, pal.Reduced)
			})
			provBtn.OnClick(func() {
				p.setProviderMenuOpen(!p.providerMenuOpen)
			})

			searchBox := form.SearchBox(pal, form.SearchBoxSpec{
				BoxKey:      "usage-search-box",
				InputKey:    "usage-search-input",
				ClearKey:    "usage-search-clear",
				Query:       p.querySig,
				Label:       m.UsageSearchPlaceholder(),
				Placeholder: m.UsageSearchPlaceholder(),
				Height:      theme.HeightMD,
				Ref:         &p.searchHandle,
				OnChange: func(q string) {
					if p.filter.Query != q {
						p.filter.Query = q
						p.recomputeReport()
					}
				},
			})
			searchBox.Style(s.Grow(1), s.MinWidth(180))
		})

		// 自定义起止日期行（仅当区间选「自定义」时展开）
		ui.Show(func() bool {
			_ = p.revSig.Get()
			return p.filter.Range == domain.RangeCustom
		}, func() {
			form.DateRangePicker(pal, form.DateRangeSpec{
				Key:   "usage-custom-date",
				Start: p.startDateSig,
				End:   p.endDateSig,
				Open:  p.datePickerOpenSig,
				ErrorFunc: func() string {
					_ = p.revSig.Get()
					if p.report.RangeValid {
						return ""
					}
					return fmt.Sprintf("YYYY-MM-DD (%s ≤ %s)", p.filter.CustomStart, p.filter.CustomEnd)
				},
				OnChange: func() {
					p.filter.CustomStart = p.startDateSig.Peek()
					p.filter.CustomEnd = p.endDateSig.Peek()
					p.datePickerOpen = p.datePickerOpenSig.Peek()
					p.recomputeReport()
				},
			})
		})
	})
}
