// signals.go 管理 plume.usage 设置页主线程独占的 MyGo 1.0 响应式信号初始化、状态同步与主题/语言读取辅助（零互斥锁）。
package usage

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func liveMessages(c *ui.Context, fallback locales.Messages) locales.Messages {
	if c != nil {
		return locales.In(c.Locale())
	}
	return fallback
}

func peekMessages(c *ui.Context, fallback locales.Messages) locales.Messages {
	if c != nil {
		return locales.In(ui.Untrack(c.Locale))
	}
	return fallback
}

func (p *Plugin) reduceMotionFn(r ui.Reader[theme.Palette]) func() bool {
	themeReduced := theme.ReducedOf(r)
	return func() bool {
		return (p.app != nil && p.app.ReduceMotion()) || themeReduced()
	}
}

func (p *Plugin) ensureSignals() {
	if p.revSig == nil {
		p.revSig = ui.NewSignal[uint64](0)
	}
	if p.rangeSig == nil {
		p.rangeSig = ui.NewSignal(p.rangeIdx)
	}
	if p.metricSig == nil {
		p.metricSig = ui.NewSignal(p.metricIdx)
	}
	if p.groupSig == nil {
		p.groupSig = ui.NewSignal(p.groupIdx)
	}
	if p.refreshSig == nil {
		p.refreshSig = ui.NewSignal(p.refreshIdx)
	}
	if p.querySig == nil {
		p.querySig = ui.NewSignal(p.filter.Query)
	}
	if p.startDateSig == nil {
		p.startDateSig = ui.NewSignal(p.filter.CustomStart)
	}
	if p.endDateSig == nil {
		p.endDateSig = ui.NewSignal(p.filter.CustomEnd)
	}
	if p.datePickerOpenSig == nil {
		p.datePickerOpenSig = ui.NewSignal(p.datePickerOpen)
	}
	if p.providerMenuOpenSig == nil {
		p.providerMenuOpenSig = ui.NewSignal(p.providerMenuOpen)
	}
	if p.loadingSig == nil {
		p.loadingSig = ui.NewSignal(p.loading.Load())
	}
	if p.exportBusySig == nil {
		p.exportBusySig = ui.NewSignal(p.exportBusy)
	}
	if p.stackedSelectedSig == nil {
		p.stackedSelectedSig = ui.NewSignal(p.stackedSelected)
	}
	if p.hoveredHeatSig == nil {
		p.hoveredHeatSig = ui.NewSignal(p.hoveredHeatIdx)
	}
}

func (p *Plugin) bumpUI() {
	if p.revSig != nil {
		p.revSig.Update(func(v uint64) uint64 { return v + 1 })
	}
}

func (p *Plugin) syncSignals() {
	if p.rangeSig != nil && p.rangeSig.Peek() != p.rangeIdx {
		p.rangeSig.Set(p.rangeIdx)
	}
	if p.metricSig != nil && p.metricSig.Peek() != p.metricIdx {
		p.metricSig.Set(p.metricIdx)
	}
	if p.groupSig != nil && p.groupSig.Peek() != p.groupIdx {
		p.groupSig.Set(p.groupIdx)
	}
	if p.refreshSig != nil && p.refreshSig.Peek() != p.refreshIdx {
		p.refreshSig.Set(p.refreshIdx)
	}
	if p.querySig != nil && p.querySig.Peek() != p.filter.Query {
		p.querySig.Set(p.filter.Query)
	}
	if p.startDateSig != nil && p.startDateSig.Peek() != p.filter.CustomStart {
		p.startDateSig.Set(p.filter.CustomStart)
	}
	if p.endDateSig != nil && p.endDateSig.Peek() != p.filter.CustomEnd {
		p.endDateSig.Set(p.filter.CustomEnd)
	}
	if p.datePickerOpenSig != nil && p.datePickerOpenSig.Peek() != p.datePickerOpen {
		p.datePickerOpenSig.Set(p.datePickerOpen)
	}
	if p.providerMenuOpenSig != nil && p.providerMenuOpenSig.Peek() != p.providerMenuOpen {
		p.providerMenuOpenSig.Set(p.providerMenuOpen)
	}
	if p.loadingSig != nil && p.loadingSig.Peek() != p.loading.Load() {
		p.loadingSig.Set(p.loading.Load())
	}
	if p.exportBusySig != nil && p.exportBusySig.Peek() != p.exportBusy {
		p.exportBusySig.Set(p.exportBusy)
	}
	if p.stackedSelectedSig != nil && p.stackedSelectedSig.Peek() != p.stackedSelected {
		p.stackedSelectedSig.Set(p.stackedSelected)
	}
	if p.hoveredHeatSig != nil && p.hoveredHeatSig.Peek() != p.hoveredHeatIdx {
		p.hoveredHeatSig.Set(p.hoveredHeatIdx)
	}
	p.bumpUI()
}
