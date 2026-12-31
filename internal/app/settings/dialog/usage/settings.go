// settings.go 导出「设置 › 使用统计」原生模块入口 BuildPage、Host 与 State，
// 管理主线程零锁响应式状态、querySeq 防乱序异步查询、静默自动刷新、600ms 慢查骨架守卫与原生 CSV 原子导出。
package usage

import (
	"context"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// Host 定义「设置 › 使用统计」原生视图向设置宿主申请的最小强类型依赖契约。
type Host struct {
	// Store 提供默认会话库只读查询入口（LoadData 与 QueryReport 均为空时生效）。
	Store *session.Store
	// LoadData 在后台加载 fromMs 起的 spend 账本（0 表示从头）与全部会话摘要；为空时默认直查 Store。
	LoadData func(ctx context.Context, fromMs int64) ([]session.SpendRecord, []session.Summary, error)
	// QueryReport 可选接管异步统计聚合回调（主要用于无头 UI 单元测试）。
	QueryReport func(filter Filter, done func(Report, error))
	// ExportCSV 可选接管 CSV 落盘导出回调；为空时使用 ExportCSV + WriteExportCSVFile 原子写入。
	ExportCSV func(dir string, filter Filter, rows []session.SpendRecord, done func(savedPath string, err error))
	// RunAsync 在后台协程执行阻塞 I/O 并切回主线程调用 onDone；为空时同步内联执行。
	RunAsync func(work func() error, onDone func(error))
	// PickExportDir 弹出系统目录选择器供用户选择导出目录；取消时返回空路径与 nil。
	PickExportDir func(done func(string, error))
	// NotifyToast 可选在主线程推送 Toast 反馈。
	NotifyToast func(level, title, body string)
	// Shown 可选返回页面当前是否处于可见态的响应式读口，用于保活隐藏态停钟与切回静默刷新。
	Shown func() bool
	// BaseCtx 可选提供宿主取消上下文；为空时回退 context.Background()。
	BaseCtx func() context.Context
	// Now 可选注入时钟，便于单测固定时间区间。
	Now func() time.Time
	// Location 可选注入时区，为空时默认 time.Local。
	Location *time.Location
}

// State 持有使用统计页跨渲染帧的轻量浮层句柄，供设置弹窗统一查询与重置子浮层（主线程独占、零互斥锁）。
type State struct {
	active *usageViewState
}

// NewState 构造空的使用统计设置页状态句柄。
func NewState() *State {
	return &State{}
}

// HasChildOverlay 报告供应商筛选下拉或自定义日期浮层是否处于展开态。
func (s *State) HasChildOverlay() bool {
	if s == nil || s.active == nil || s.active.disposed {
		return false
	}
	return s.active.providerMenuOpenSig.Get() || s.active.datePickerOpenSig.Get()
}

// ResetOverlays 收起当前使用统计页所有展开中的子浮层。
func (s *State) ResetOverlays() {
	if s == nil || s.active == nil {
		return
	}
	if s.active.providerMenuOpenSig != nil && s.active.providerMenuOpenSig.Peek() {
		s.active.providerMenuOpenSig.Set(false)
	}
	if s.active.datePickerOpenSig != nil && s.active.datePickerOpenSig.Peek() {
		s.active.datePickerOpenSig.Set(false)
	}
}

type contentMode uint8

const (
	modeInitialLoading contentMode = iota
	modeInitialIdle
	modeEmpty
	modeData
)

type usageViewState struct {
	host         Host
	ctx          *ui.Context
	disposed     bool
	inFlight     bool
	querySeq     uint64
	aggregateSeq uint64 // 只认最后一次重算，筛选切得快时先发的结果作废

	searchTimerCancel  func()
	dateTimerCancel    func()
	refreshTimerCancel func()
	refreshDelayCancel func()
	exportBannerCancel func()
	errorFromExport    bool

	rangeSig            *ui.Signal[int]
	metricSig           *ui.Signal[int]
	groupSig            *ui.Signal[int]
	refreshSig          *ui.Signal[int]
	providerSig         *ui.Signal[string]
	querySig            *ui.Signal[string]
	startDateSig        *ui.Signal[string]
	endDateSig          *ui.Signal[string]
	providerMenuOpenSig *ui.Signal[bool]
	datePickerOpenSig   *ui.Signal[bool]
	loadingSig          *ui.Signal[bool]
	slowSkeletonSig     *ui.Signal[bool]
	exportBusySig       *ui.Signal[bool]
	hasLoadedSig        *ui.Signal[bool]
	filteredCountSig    *ui.Signal[int]
	rangeValidSig       *ui.Signal[bool]
	errorSig            *ui.Signal[string]
	exportSuccessSig    *ui.Signal[string]

	reportRevSig            *ui.Signal[uint64]
	stackedLegendRevSig     *ui.Signal[uint64]
	tokenLegendRevSig       *ui.Signal[uint64]
	timingLegendRevSig      *ui.Signal[uint64]
	heatmapLegendRevSig     *ui.Signal[uint64]
	hoveredBucketSig        *ui.Signal[int]
	hoveredStackedSeriesSig *ui.Signal[string]
	hoveredTokenKeySig      *ui.Signal[string]
	hoveredTimingKeySig     *ui.Signal[string]
	hoveredHeatSig          *ui.Signal[int]

	// 主线程独占快照与本地交互态（由 reportRevSig 与各分区 revSig 驱动响应式刷新）
	cachedRecs         []session.SpendRecord
	cachedSessions     []session.Summary
	cachedFromMs       int64 // cachedRecs 从什么时候读起，0 表示从头
	hasRawCache        bool
	providers          []string
	report             Report
	lastRevealInstant  bool
	lastHeatmapAnimate bool
	lastRangeIdx       int
	lastMetricIdx      int
	lastGroupIdx       int
	lastRefreshIdx     int
	hiddenStacked      map[string]bool
	hiddenTokenParts   map[string]bool
	hiddenTiming       map[string]bool
	hiddenHeatLevels   map[int]bool
}

func (h Host) canQuery() bool {
	return h.QueryReport != nil || h.LoadData != nil || h.Store != nil
}

func (h Host) nowTime(c *ui.Context) time.Time {
	if h.Now != nil {
		return h.Now()
	}
	if c != nil {
		return c.Now()
	}
	return time.Now()
}

func (h Host) location() *time.Location {
	if h.Location != nil {
		return h.Location
	}
	return time.Local
}

func newUsageViewState(host Host, c *ui.Context) *usageViewState {
	loc := host.location()
	localNow := host.nowTime(c).In(loc)
	todayStr := localNow.Format("2006-01-02")
	weekAgoStr := localNow.AddDate(0, 0, -6).Format("2006-01-02")

	initiallyShown := host.Shown == nil || ui.Untrack(host.Shown)
	initialLoading := host.canQuery() && initiallyShown

	return &usageViewState{
		host:                    host,
		ctx:                     c,
		rangeSig:                ui.NewSignal(rangeIdx7D),
		metricSig:               ui.NewSignal(0),
		groupSig:                ui.NewSignal(0),
		refreshSig:              ui.NewSignal(0),
		providerSig:             ui.NewSignal(""),
		querySig:                ui.NewSignal(""),
		startDateSig:            ui.NewSignal(weekAgoStr),
		endDateSig:              ui.NewSignal(todayStr),
		providerMenuOpenSig:     ui.NewSignal(false),
		datePickerOpenSig:       ui.NewSignal(false),
		loadingSig:              ui.NewSignal(initialLoading),
		slowSkeletonSig:         ui.NewSignal(false),
		exportBusySig:           ui.NewSignal(false),
		hasLoadedSig:            ui.NewSignal(false),
		filteredCountSig:        ui.NewSignal(0),
		rangeValidSig:           ui.NewSignal(true),
		errorSig:                ui.NewSignal(""),
		exportSuccessSig:        ui.NewSignal(""),
		reportRevSig:            ui.NewSignal[uint64](0),
		stackedLegendRevSig:     ui.NewSignal[uint64](0),
		tokenLegendRevSig:       ui.NewSignal[uint64](0),
		timingLegendRevSig:      ui.NewSignal[uint64](0),
		heatmapLegendRevSig:     ui.NewSignal[uint64](0),
		hoveredBucketSig:        ui.NewSignal(-1),
		hoveredStackedSeriesSig: ui.NewSignal(""),
		hoveredTokenKeySig:      ui.NewSignal(""),
		hoveredTimingKeySig:     ui.NewSignal(""),
		hoveredHeatSig:          ui.NewSignal(-1),
		lastRangeIdx:            rangeIdx7D,
		hiddenStacked:           map[string]bool{},
		hiddenTokenParts:        map[string]bool{},
		hiddenTiming:            map[string]bool{},
		hiddenHeatLevels:        map[int]bool{},
	}
}

func liveMsgs(c *ui.Context) locales.Messages {
	if c != nil {
		return locales.In(c.Locale())
	}
	return locales.In("")
}

func peekMsgs(c *ui.Context) locales.Messages {
	if c != nil {
		return locales.In(ui.Untrack(c.Locale))
	}
	return locales.In("")
}

func (st *usageViewState) isShown() bool {
	if st.host.Shown == nil {
		return true
	}
	return ui.Untrack(st.host.Shown)
}

func (st *usageViewState) currentFilter() Filter {
	rIdx := st.rangeSig.Peek()
	rng := Range7D
	if rIdx >= 0 && rIdx < len(rangeOrder) {
		rng = rangeOrder[rIdx]
	}
	mIdx := st.metricSig.Peek()
	metric := MetricTokens
	if mIdx >= 0 && mIdx < len(metricOrder) {
		metric = metricOrder[mIdx]
	}
	gIdx := st.groupSig.Peek()
	grp := GroupModel
	if gIdx >= 0 && gIdx < len(groupOrder) {
		grp = groupOrder[gIdx]
	}
	return Filter{
		FilterCriteria: FilterCriteria{
			Range:       rng,
			CustomStart: st.startDateSig.Peek(),
			CustomEnd:   st.endDateSig.Peek(),
			Provider:    st.providerSig.Peek(),
			Query:       st.querySig.Peek(),
			Metric:      metric,
			GroupBy:     grp,
			Location:    st.host.location(),
		},
		Now: st.host.nowTime(st.ctx),
	}
}

func (st *usageViewState) currentRefreshSec() int {
	idx := st.refreshSig.Peek()
	if idx < 0 || idx >= len(refreshSteps) {
		return 0
	}
	return refreshSteps[idx]
}

// BuildPage 渲染「设置 › 使用统计」原生设置主体（零插件协议、零镜像 DTO、零互斥锁、零重建主题/语言切换）。
func BuildPage(extState *State, host Host) {
	c := ui.Current()
	r := theme.Reader()
	st := newUsageViewState(host, c)
	if extState != nil {
		extState.active = st
	}

	ui.OnCleanup(func() {
		st.cleanup()
		if extState != nil && extState.active == st {
			extState.active = nil
		}
	})

	st.watchVisibility()

	// 因为构建体内严禁同步写 Signal 或派发同步回调，所以首屏查询通过 c.Post 在首帧后安全发起。
	if host.canQuery() && st.isShown() && c != nil {
		c.Post(func() {
			if !st.disposed && st.isShown() {
				st.reloadReport(false)
			}
		})
	}

	modeMemo := ui.NewMemo(func() contentMode {
		if st.slowSkeletonSig.Get() {
			return modeInitialLoading
		}
		hasLoaded := st.hasLoadedSig.Get()
		if !hasLoaded {
			if st.loadingSig.Get() && st.errorSig.Get() == "" {
				return modeInitialLoading
			}
			return modeInitialIdle
		}
		_ = st.reportRevSig.Get()
		if st.report.KPI.RequestCount == 0 && st.report.Heatmap.ActiveDays == 0 {
			return modeEmpty
		}
		return modeData
	})

	ui.Column().Key("usage-settings-body").Style(s.Width(s.Fill), s.Gap(14)).Children(func() {
		buildToolbar(st)
		buildUsageStatusBanners(st, c)
		buildUsageContentStage(st, r, c, modeMemo.Get)
	})
}

func buildUsageStatusBanners(st *usageViewState, c *ui.Context) {
	ui.Show(func() bool { return st.errorSig.Get() != "" }, func() {
		feedback.NoticeBar(feedback.NoticeBarSpec{
			Key:         "usage-status-banner",
			Tone:        feedback.NoticeDanger,
			Icon:        icons.CircleAlert,
			Text:        st.errorSig.Get,
			ActionLabel: func() string { return liveMsgs(c).CommonRetry() },
			ActionIcon:  icons.RefreshCw,
			OnAction: func() {
				if st.errorFromExport {
					st.triggerExportCSV()
					return
				}
				st.reloadReport(false)
			},
		})
	})

	ui.Show(func() bool { return st.exportSuccessSig.Get() != "" }, func() {
		feedback.NoticeBar(feedback.NoticeBarSpec{
			Key:  "usage-export-success-banner",
			Tone: feedback.NoticeSuccess,
			Icon: icons.CheckCircle,
			Text: st.exportSuccessSig.Get,
		})
	})
}

func buildUsageContentStage(st *usageViewState, r ui.Reader[theme.Palette], c *ui.Context, modeGet func() contentMode) {
	ui.Box().Key("usage-content-stage").Style(s.Width(s.Fill), s.Position(s.Relative)).Children(func() {
		ui.DynamicOn(modeGet, func(mode contentMode) {
			switch mode {
			case modeInitialLoading:
				buildUsageSkeleton(r, "usage-loading-skeleton")
			case modeEmpty:
				feedback.EmptyState(feedback.EmptySpec{
					Key:      "usage-empty-state",
					Icon:     icons.BarChart3,
					Title:    func() string { return liveMsgs(c).UsageEmpty() },
					Subtitle: func() string { return liveMsgs(c).UsagePluginDesc() },
				})
			case modeData:
				ui.Column().Key("usage-content-panels").Style(s.Width(s.Fill), s.Gap(14)).Children(func() {
					buildKPIGridSection(st)
					buildStackedChartCard(st)
					buildDonutChartsRow(st)
					buildCacheMissCard(st)
					buildHeatmapCard(st)
				})
			}
		})
		buildSkeletonCrossFadeOverlay(r, modeGet)
	})
}
