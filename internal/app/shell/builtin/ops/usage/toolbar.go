// toolbar.go 实现使用统计顶部筛选工具条（区间、自定义日期、供应商下拉、搜索、自动刷新与 CSV 导出）及 SettingsOverlayContributor。
package usage

import (
	"fmt"
	"strings"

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
	return p.providerMenuOpen || p.datePickerOpen
}

// ResetSettingsOverlays 在切换设置章节或关闭设置弹窗时收起使用统计页子浮层。
func (p *Plugin) ResetSettingsOverlays() {
	p.pageVisible.Store(false)
	p.providerMenuOpen = false
	p.datePickerOpen = false
}

// BuildSettingsOverlays 在宿主顶层 Overlay 中渲染供应商下拉选择菜单。
func (p *Plugin) BuildSettingsOverlays(c *ui.Context, pal theme.Palette, m locales.Messages) {
	p.syncPageVisible()
	if !p.providerMenuOpen || c == nil {
		return
	}
	overlay.Popover(c, pal, overlay.PopoverSpec{
		Key:          "usage-provider-popover",
		AnchorHandle: p.providerBtnHandle,
		Placement:    overlay.PlacementBottom,
		Align:        overlay.AlignStart,
		Width:        overlay.PopoverWidthDefault,
		MaxHeight:    280,
		Surface:      overlay.SurfaceMenu,
		HandleEscape: true,
		OnClose: func() {
			p.providerMenuOpen = false
		},
		Body: func(_ ui.Element) {
			ui.Column(c.Key("usage-provider-menu-list")).FillWidth().Gap(theme.Space2).Children(func() {
				p.buildProviderMenuItem(c, pal, "", m.UsageProviderAll())
				for _, prov := range p.report.Providers {
					p.buildProviderMenuItem(c, pal, prov, prov)
				}
			})
		},
	})
}

func (p *Plugin) buildProviderMenuItem(c *ui.Context, pal theme.Palette, value, label string) {
	selected := strings.EqualFold(p.filter.Provider, value)
	row := ui.ButtonBase(c.Key("usage-prov-opt-"+value)).FillWidth().Height(overlay.PopoverMenuRowH).
		Padding(0, theme.Space8).Radius(overlay.PopoverRowRadius(pal)).
		AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(label)
	bg := ui.Color{}
	if selected {
		bg = pal.AccentDim
	} else if row.Hovered() {
		bg = pal.CardHover
	}
	p.hoverRow(pal, row, bg)
	row.Children(func() {
		ui.Text(c, label).FontSize(theme.FontSmall).TextColor(pal.Ink).SingleLine().Grow(1).MinWidth(0)
		if selected {
			ui.Icon(c, icons.Check).Size(13, 13).TextColor(pal.Accent).Shrink(0)
		}
	})
	if row.Clicked() {
		p.filter.Provider = value
		p.providerMenuOpen = false
		p.recomputeReport()
		c.Invalidate()
	}
}

func (p *Plugin) hoverRow(pal theme.Palette, el ui.Element, bg ui.Color) {
	if bg.A > 0 {
		el.Background(bg)
	}
	pal.Hover(el)
}

func (p *Plugin) buildToolbar(c *ui.Context, pal theme.Palette, m locales.Messages) {
	reduced := p.app != nil && p.app.ReduceMotion(c)
	ui.Column(c.Key("usage-toolbar")).FillWidth().Gap(theme.Space8).Children(func() {
		// 第一行：区间分段器 + 自动刷新档位 + 手刷 + 导出 CSV
		ui.Row(c.Key("usage-toolbar-row1")).FillWidth().Wrap().Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
			rangeLabels := []string{
				m.UsageRangeToday(), m.UsageRange7D(), m.UsageRange30D(), m.UsageRangeAll(), m.UsageRangeCustom(),
			}
			if form.Segmented(c, pal, "usage-range-seg", &p.rangeIdx, rangeLabels, true, reduced) {
				if p.rangeIdx >= 0 && p.rangeIdx < len(rangeOrder) {
					p.filter.Range = rangeOrder[p.rangeIdx]
					p.recomputeReport()
					c.Invalidate()
				}
			}

			ui.Box(c).Grow(1).MinWidth(0)

			refreshLabels := []string{m.UsageAutoRefreshOff(), "5s", "30s", "60s"}
			if form.Segmented(c, pal, "usage-refresh-seg", &p.refreshIdx, refreshLabels, true, reduced) {
				if p.refreshIdx >= 0 && p.refreshIdx < len(refreshSteps) {
					p.refreshSec.Store(refreshSteps[p.refreshIdx])
				}
			}

			action.Button(c, pal, action.ButtonSpec{
				Key:      "usage-refresh-btn",
				Label:    m.UsageRefreshNow(),
				Icon:     icons.RefreshCw,
				Tone:     action.ToneOutline,
				Size:     action.SizeSM,
				Disabled: p.loading.Load(),
				OnClick: func() {
					p.dirty.Store(true)
					p.RefreshAsync()
				},
			})

			action.Button(c, pal, action.ButtonSpec{
				Key:      "usage-export-csv-btn",
				Label:    m.UsageExportCSV(),
				Icon:     icons.Download,
				Tone:     action.ToneOutline,
				Size:     action.SizeSM,
				Disabled: p.exportBusy || len(p.report.FilteredRows) == 0,
				OnClick: func() {
					p.exportCSVAsync(m)
				},
			})
		})

		// 第二行：供应商筛选按钮 + 模型/供应商搜索框
		ui.Row(c.Key("usage-toolbar-row2")).FillWidth().Wrap().Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
			provLabel := m.UsageProviderAll()
			if strings.TrimSpace(p.filter.Provider) != "" {
				provLabel = p.filter.Provider
			}
			provBtn := ui.ButtonBase(c.Key("usage-provider-btn")).Height(theme.HeightMD).
				Padding(0, theme.Space10).Gap(theme.Space6).Radius(pal.RBtn).
				Background(pal.Card).Border(1, pal.LineSoft).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).Bind(&p.providerBtnHandle).Label(provLabel)
			pal.Hover(provBtn)
			provBtn.Children(func() {
				ui.Icon(c, icons.ListFilter).Size(12.5, 12.5).TextColor(pal.InkMuted).Shrink(0)
				ui.Text(c, provLabel).FontSize(theme.FontSmall).TextColor(pal.Ink).NoWrap()
				ui.Icon(c, icons.ChevronDown).Size(12, 12).TextColor(pal.InkFaint).Shrink(0)
			})
			if provBtn.Clicked() {
				p.providerMenuOpen = !p.providerMenuOpen
				c.Invalidate()
			}

			prevQ := p.filter.Query
			searchBox := form.SearchBox(c, pal, form.SearchBoxSpec{
				BoxKey:      "usage-search-box",
				InputKey:    "usage-search-input",
				ClearKey:    "usage-search-clear",
				Query:       &p.filter.Query,
				Label:       m.UsageSearchPlaceholder(),
				Placeholder: m.UsageSearchPlaceholder(),
				Height:      theme.HeightMD,
				Handle:      &p.searchHandle,
			})
			searchBox.Grow(1).MinWidth(180)
			if p.filter.Query != prevQ {
				p.recomputeReport()
				c.Invalidate()
			}
		})

		// 自定义起止日期行（仅当区间选「自定义」时展开）
		if p.filter.Range == domain.RangeCustom {
			errText := ""
			if !p.report.RangeValid {
				errText = fmt.Sprintf("YYYY-MM-DD (%s ≤ %s)", p.filter.CustomStart, p.filter.CustomEnd)
			}
			form.DateRangePicker(c, pal, form.DateRangeSpec{
				Key:       "usage-custom-date",
				Start:     &p.filter.CustomStart,
				End:       &p.filter.CustomEnd,
				ErrorText: errText,
				Open:      &p.datePickerOpen,
				OnChange: func() {
					p.recomputeReport()
					c.Invalidate()
				},
			})
		}
	})
}
