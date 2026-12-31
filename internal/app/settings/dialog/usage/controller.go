// controller.go 承载「设置 › 使用统计」原生模块的异步账本查询、querySeq 防乱序、
// 600ms 慢查骨架守卫、保活可见态静默刷新、防抖搜索与原生 CSV 原子导出流程控制。
package usage

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/session"
)

func (st *usageViewState) cancelSearchDebounce() {
	if st.searchTimerCancel != nil {
		st.searchTimerCancel()
		st.searchTimerCancel = nil
	}
}

func (st *usageViewState) stopAutoRefresh() {
	if st.refreshTimerCancel != nil {
		st.refreshTimerCancel()
		st.refreshTimerCancel = nil
	}
}

func (st *usageViewState) cancelRefreshDelay() {
	if st.refreshDelayCancel != nil {
		st.refreshDelayCancel()
		st.refreshDelayCancel = nil
	}
}

func (st *usageViewState) clearExportSuccess() {
	if st.exportBannerCancel != nil {
		st.exportBannerCancel()
		st.exportBannerCancel = nil
	}
	if st.exportSuccessSig.Peek() != "" {
		st.exportSuccessSig.Set("")
	}
}

func (st *usageViewState) scheduleAutoRefresh() {
	st.stopAutoRefresh()
	if st.disposed || st.ctx == nil || !st.isShown() {
		return
	}
	sec := st.currentRefreshSec()
	if sec <= 0 {
		return
	}
	st.refreshTimerCancel = st.ctx.After(time.Duration(sec)*time.Second, func() {
		st.refreshTimerCancel = nil
		if st.disposed || !st.isShown() || st.currentRefreshSec() != sec {
			return
		}
		if !st.inFlight && !st.loadingSig.Peek() {
			// 自动定时刷新走后台静默重拉，绝不禁用操作钮、不切回骨架屏、不打断用户悬停看图。
			st.reloadReport(true)
		}
		st.scheduleAutoRefresh()
	})
}

func (st *usageViewState) scheduleSearchQuery(query string) {
	st.cancelSearchDebounce()
	if strings.TrimSpace(query) == "" || st.ctx == nil {
		st.loadReport()
		return
	}
	st.searchTimerCancel = st.ctx.After(searchDebounceDelay, func() {
		st.searchTimerCancel = nil
		if st.disposed {
			return
		}
		st.loadReport()
	})
}

// loadReport 响应筛选/指标/分组/搜索变更：若已缓存原始账本快照且非自定义 QueryReport 桩，直接内存重算零 SQLite 扫描。
// 注意绝不递增 querySeq 或提前清零 inFlight，避免打断并丢弃仍在后台运行的 reloadReport 新鲜账本。
func (st *usageViewState) loadReport() {
	if st.disposed || !st.host.canQuery() {
		return
	}
	if filter := st.currentFilter(); st.host.QueryReport == nil && st.hasRawCache && st.cachedFromMs <= ledgerFrom(filter) {
		if !st.inFlight {
			st.cancelRefreshDelay()
			st.slowSkeletonSig.Set(false)
			// 首屏还没有任何结果时继续显示加载中，不闪一下空页面。
			st.loadingSig.Set(!st.hasLoadedSig.Peek())
		}
		st.errorFromExport = false
		st.errorSig.Set("")
		st.clearExportSuccess()
		st.aggregateCached(filter)
		return
	}
	st.reloadReport(false)
}

// ledgerFrom 返回这组筛选条件要读到多早的账本，0 表示从头读。
// 热力图固定画最近 53 周，所以平时读这一段；选「全部」或更早的自定义日期时才从头读。
func ledgerFrom(f Filter) int64 {
	recent := f.Now.AddDate(0, 0, -(HeatmapWeeks+1)*7).UnixMilli()
	if from, _, _, valid := resolveRange(f); valid && from < recent {
		return 0
	}
	return recent
}

// aggregateCached 用已经读出来的账本按 filter 重算。账本大时要几十毫秒，所以放后台；算完时又有新的筛选就作废。
func (st *usageViewState) aggregateCached(filter Filter) {
	st.aggregateSeq++
	seq, recs, sessions := st.aggregateSeq, st.cachedRecs, st.cachedSessions
	var rep Report
	work := func() error {
		rep = Aggregate(recs, sessions, filter)
		return nil
	}
	done := func(error) {
		if st.disposed || seq != st.aggregateSeq {
			return
		}
		if !st.inFlight {
			st.loadingSig.Set(false)
		}
		st.revealReport(rep, false)
	}
	if st.host.RunAsync == nil {
		done(work())
		return
	}
	st.host.RunAsync(work, done)
}

func (st *usageViewState) runQuery(filter Filter, done func(Report, []session.SpendRecord, []session.Summary, error)) {
	if st.host.QueryReport != nil {
		st.host.QueryReport(filter, func(rep Report, err error) {
			done(rep, nil, nil, err)
		})
		return
	}
	loadFn := st.host.LoadData
	store := st.host.Store
	if loadFn == nil && store == nil {
		done(Report{}, nil, nil, errors.New("usage data source unavailable"))
		return
	}
	baseCtx := context.Background()
	if st.host.BaseCtx != nil {
		if c := st.host.BaseCtx(); c != nil {
			baseCtx = c
		}
	}
	var (
		out      Report
		recs     []session.SpendRecord
		sessions []session.Summary
	)
	work := func() error {
		ctx, cancel := context.WithTimeout(baseCtx, 15*time.Second)
		defer cancel()
		var err error
		if loadFn != nil {
			recs, sessions, err = loadFn(ctx, ledgerFrom(filter))
		} else {
			recs, err = store.QuerySpend(ctx, ledgerFrom(filter), 0)
			if err == nil {
				sessions, err = store.List(ctx)
			}
		}
		if err != nil {
			return err
		}
		out = Aggregate(recs, sessions, filter)
		return nil
	}
	if st.host.RunAsync != nil {
		st.host.RunAsync(work, func(err error) { done(out, recs, sessions, err) })
		return
	}
	err := work()
	done(out, recs, sessions, err)
}

// reloadReport 强制重新读取底层账本（首屏、手动刷新、自动定时刷新、切回可见态与失败重试）。
func (st *usageViewState) reloadReport(silent bool) {
	if st.disposed || !st.host.canQuery() {
		return
	}
	st.querySeq++
	seq := st.querySeq
	st.inFlight = true
	st.cancelRefreshDelay()

	isFirstLoad := !st.hasLoadedSig.Peek()
	if !silent {
		st.loadingSig.Set(true)
		st.errorFromExport = false
		st.errorSig.Set("")
		st.clearExportSuccess()
		if !isFirstLoad && st.ctx != nil {
			// 已有数据时原地保持 5 张 KPI 与图表稳定展示，仅极端慢查询超 600ms 才温和退回等高骨架屏。
			st.refreshDelayCancel = st.ctx.After(refreshSlowSkeletonDelay, func() {
				st.refreshDelayCancel = nil
				if !st.disposed && st.loadingSig.Peek() && seq == st.querySeq {
					st.slowSkeletonSig.Set(true)
				}
			})
		}
	}

	filter := st.currentFilter()
	st.runQuery(filter, func(rep Report, recs []session.SpendRecord, sessions []session.Summary, callErr error) {
		st.finishQuery(seq, silent, filter, rep, recs, sessions, callErr)
	})
}

func (st *usageViewState) finishQuery(
	seq uint64, silent bool, filter Filter, rep Report, recs []session.SpendRecord, sessions []session.Summary, callErr error,
) {
	if st.disposed || seq != st.querySeq {
		return
	}
	st.inFlight = false
	st.cancelRefreshDelay()
	st.slowSkeletonSig.Set(false)
	if !silent {
		st.loadingSig.Set(false)
	}
	if callErr != nil {
		if !silent {
			st.errorFromExport = false
			st.errorSig.Set(callErr.Error())
		}
		return
	}
	wasFirst := !st.hasLoadedSig.Peek()
	if st.host.QueryReport == nil {
		st.cachedRecs = recs
		st.cachedSessions = sessions
		st.cachedFromMs = ledgerFrom(filter)
		st.hasRawCache = true
		// 异步重拉期间若用户未变更筛选条件，直接复用后台线程产出的 rep；变了就按最新条件重来，
		// 新条件要更早的账本时 loadReport 会再读一次。
		if st.currentFilter().FilterCriteria != filter.FilterCriteria {
			st.loadReport()
			return
		}
	}
	st.aggregateSeq++ // 用旧账本算的结果晚到也不能盖掉这次的
	st.revealReport(rep, wasFirst || silent)
}

// revealReport 换上新结果。首次揭幕与静默自动刷新直接到位；用户主动切换筛选条件时播放 220ms 紧凑入场生长动效。
func (st *usageViewState) revealReport(rep Report, instant bool) {
	st.lastRevealInstant = instant
	st.lastHeatmapAnimate = !instant
	st.applyReport(rep)
}

func (st *usageViewState) applyReport(rep Report) {
	st.providers = slices.Clone(rep.Providers)
	st.report = rep
	st.filteredCountSig.Set(rep.FilteredCount)
	st.rangeValidSig.Set(rep.RangeValid)
	st.hasLoadedSig.Set(true)

	if hb := st.hoveredBucketSig.Peek(); hb >= len(st.report.Stacked.Buckets) {
		st.hoveredBucketSig.Set(-1)
	}
	if hh := st.hoveredHeatSig.Peek(); hh >= len(st.report.Heatmap.Cells) {
		st.hoveredHeatSig.Set(-1)
	}
	st.hoveredStackedSeriesSig.Set("")
	st.hoveredTokenKeySig.Set("")
	st.hoveredTimingKeySig.Set("")

	st.reportRevSig.Update(func(v uint64) uint64 { return v + 1 })
	st.stackedLegendRevSig.Update(func(v uint64) uint64 { return v + 1 })
	st.tokenLegendRevSig.Update(func(v uint64) uint64 { return v + 1 })
	st.timingLegendRevSig.Update(func(v uint64) uint64 { return v + 1 })
	st.heatmapLegendRevSig.Update(func(v uint64) uint64 { return v + 1 })
}

func (st *usageViewState) runExport(dir string, filter Filter, rows []session.SpendRecord, done func(string, error)) {
	if st.host.ExportCSV != nil {
		st.host.ExportCSV(dir, filter, rows, done)
		return
	}
	loc := st.host.location()
	now := st.host.nowTime(st.ctx).In(loc)
	rowsCopy := slices.Clone(rows)
	var savedPath string
	work := func() error {
		csvBytes, err := ExportCSV(rowsCopy, loc)
		if err != nil {
			return err
		}
		filename := resolveExportFilename("", now)
		savedPath, err = WriteExportCSVFile(dir, filename, csvBytes)
		return err
	}
	if st.host.RunAsync != nil {
		st.host.RunAsync(work, func(err error) { done(savedPath, err) })
		return
	}
	err := work()
	done(savedPath, err)
}

func (st *usageViewState) triggerExportCSV() {
	if st.disposed || st.exportBusySig.Peek() || st.loadingSig.Peek() || st.filteredCountSig.Peek() <= 0 {
		return
	}
	if st.host.PickExportDir == nil {
		return
	}
	filter := st.currentFilter()
	rows := slices.Clone(st.report.FilteredRows)
	st.exportBusySig.Set(true)
	st.errorFromExport = false
	st.errorSig.Set("")
	st.clearExportSuccess()

	dispatchUI := func(fn func()) {
		if st.ctx != nil {
			st.ctx.Post(fn)
			return
		}
		fn()
	}

	st.host.PickExportDir(func(dir string, pickErr error) {
		dispatchUI(func() {
			st.handlePickedExportDir(dir, pickErr, filter, rows)
		})
	})
}

func (st *usageViewState) handlePickedExportDir(dir string, pickErr error, filter Filter, rows []session.SpendRecord) {
	if st.disposed {
		return
	}
	if pickErr != nil {
		st.exportBusySig.Set(false)
		st.errorFromExport = true
		st.errorSig.Set(pickErr.Error())
		return
	}
	cleanDir := strings.TrimSpace(dir)
	if cleanDir == "" {
		// 用户取消目录选择：仅解除忙碌态，不写盘，不报错误。
		st.exportBusySig.Set(false)
		return
	}
	st.runExport(cleanDir, filter, rows, func(savedPath string, err error) {
		st.finishExport(savedPath, err)
	})
}

func (st *usageViewState) finishExport(savedPath string, err error) {
	if st.disposed {
		return
	}
	st.exportBusySig.Set(false)
	if err != nil {
		st.errorFromExport = true
		st.errorSig.Set(err.Error())
		return
	}
	title := peekMsgs(st.ctx).UsageExportSuccess()
	msg := title
	if clean := strings.TrimSpace(savedPath); clean != "" {
		msg = fmt.Sprintf("%s %s", title, clean)
	}
	st.exportSuccessSig.Set(msg)
	if st.host.NotifyToast != nil {
		st.host.NotifyToast("success", title, strings.TrimSpace(savedPath))
	}
	if st.ctx != nil {
		st.exportBannerCancel = st.ctx.After(exportSuccessBannerTTL, func() {
			st.exportBannerCancel = nil
			if !st.disposed {
				st.exportSuccessSig.Set("")
			}
		})
	}
}

func (st *usageViewState) cleanup() {
	st.disposed = true
	st.inFlight = false
	st.querySeq++
	st.cancelSearchDebounce()
	st.cancelCustomDateDebounce()
	st.stopAutoRefresh()
	st.cancelRefreshDelay()
	if st.exportBannerCancel != nil {
		st.exportBannerCancel()
		st.exportBannerCancel = nil
	}
}

func (st *usageViewState) watchVisibility() {
	if st.host.Shown == nil {
		return
	}
	// 因为 ui.Watch 挂载期会同步触发首帧，所以用 first 守卫跳过首帧，避免在构建体内写信号。
	firstShown := true
	ui.Watch(st.host.Shown, func(shown, _ bool) {
		if firstShown {
			firstShown = false
			return
		}
		if st.disposed {
			return
		}
		if !shown {
			st.stopAutoRefresh()
			st.providerMenuOpenSig.Set(false)
			st.datePickerOpenSig.Set(false)
			return
		}
		if !st.hasLoadedSig.Peek() && !st.loadingSig.Peek() {
			st.reloadReport(false)
		} else if st.hasLoadedSig.Peek() && !st.inFlight && !st.loadingSig.Peek() {
			// 保活隐藏态重新切回时在后台静默重拉最新账本，避免停留在旧快照。
			st.reloadReport(true)
		}
		st.scheduleAutoRefresh()
	})
}
