// Package usage 实现 plume.usage 使用统计内置插件的 L3 原生设置页（对应 state.SecUsage）。
// 停用插件时撤下设置页，但底层 Agent 账本记录仍照常写入，不丢失任何用量数据。
//
// plugin.go 定义 Plugin 结构体、生命周期、异步账本刷新、自动刷新定时器和 CSV 导出流程。
package usage

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/usage"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const usagePluginPriority = 65

var (
	_ stateplugins.BuiltinPlugin              = (*Plugin)(nil)
	_ stateplugins.Prioritized                = (*Plugin)(nil)
	_ stateplugins.SettingsContributor        = (*Plugin)(nil)
	_ stateplugins.SettingsOverlayContributor = (*Plugin)(nil)
	_ stateplugins.SessionEventSubscriber     = (*Plugin)(nil)
)

type usageLifecycle struct {
	host      stateplugins.HostContext
	runCtx    context.Context
	runCancel context.CancelFunc
}

// Plugin 是 plume.usage 使用统计内置插件的 L3 设置页适配器。
type Plugin struct {
	app *state.App

	life        atomic.Pointer[usageLifecycle]
	enabled     atomic.Bool
	loading     atomic.Bool
	dirty       atomic.Bool
	pageVisible atomic.Bool

	// UI 交互态与主线程本地缓存（仅主线程读写）
	rawRecords        []session.SpendRecord
	rawSessions       []session.Summary
	loadedOnce        bool
	filter            domain.Filter
	rangeIdx          int
	metricIdx         int
	groupIdx          int
	refreshIdx        int // 0=手刷, 1=5s, 2=30s, 3=60s
	refreshSec        atomic.Int64
	searchHandle      ui.Element
	providerBtnHandle ui.Element
	providerMenuOpen  bool
	datePickerOpen    bool
	exportBusy        bool

	// 悬停与图例显隐状态
	stackedSelected int
	hiddenStacked   map[string]bool
	hiddenTokenPart map[string]bool
	hiddenTiming    map[string]bool
	hiddenHeatLvl   map[int]bool
	hoveredHeatIdx  int
	report          domain.Report
	reportSig       uint64

	// 1.0 响应式信号（主线程独占，惰性初始化，零锁）
	revSig              *ui.Signal[uint64]
	rangeSig            *ui.Signal[int]
	metricSig           *ui.Signal[int]
	groupSig            *ui.Signal[int]
	refreshSig          *ui.Signal[int]
	querySig            *ui.Signal[string]
	startDateSig        *ui.Signal[string]
	endDateSig          *ui.Signal[string]
	datePickerOpenSig   *ui.Signal[bool]
	providerMenuOpenSig *ui.Signal[bool]
	loadingSig          *ui.Signal[bool]
	exportBusySig       *ui.Signal[bool]
	stackedSelectedSig  *ui.Signal[int]
	hoveredHeatSig      *ui.Signal[int]
}

// New 构造绑定应用共享状态内核的使用统计内置插件实例。
func New(a *state.App) *Plugin {
	today := time.Now().Format("2006-01-02")
	weekAgo := time.Now().AddDate(0, 0, -6).Format("2006-01-02")
	return &Plugin{
		app: a,
		filter: domain.Filter{
			Range:       domain.Range7D,
			CustomStart: weekAgo,
			CustomEnd:   today,
			Metric:      domain.MetricTokens,
			GroupBy:     domain.GroupModel,
		},
		rangeIdx:        1, // 默认 7 天
		stackedSelected: -1,
		hoveredHeatIdx:  -1,
		hiddenStacked:   map[string]bool{},
		hiddenTokenPart: map[string]bool{},
		hiddenTiming:    map[string]bool{},
		hiddenHeatLvl:   map[int]bool{},
	}
}

// Manifest 声明 plume.usage 插件标识、双语名称、数据图标与热停用策略。
func (p *Plugin) Manifest() stateplugins.BuiltinManifest {
	return stateplugins.BuiltinManifest{
		ID:             domain.PluginID,
		Version:        "1.0.0",
		Name:           func(m locales.Messages) string { return m.UsagePluginName() },
		Desc:           func(m locales.Messages) string { return m.UsagePluginDesc() },
		Category:       stateplugins.CategoryWorkspace,
		Icon:           icons.BarChart3,
		DefaultEnabled: true,
		CanDisable:     true,
		Capabilities:   []string{"settings.page", "settings.overlay", "analytics.usage"},
	}
}

// Priority 返回插件贡献派发优先级。
func (p *Plugin) Priority() int { return usagePluginPriority }

// Activate 激活使用统计插件并启动受生命周期约束的自动刷新后台循环。
func (p *Plugin) Activate(ctx stateplugins.HostContext) error {
	baseCtx := context.Background()
	if ctx != nil && ctx.Context() != nil {
		baseCtx = ctx.Context()
	} else if p.app != nil && p.app.RT != nil && p.app.RT.LifeCtx != nil {
		baseCtx = p.app.RT.LifeCtx
	}
	runCtx, cancel := context.WithCancel(baseCtx)

	old := p.life.Swap(&usageLifecycle{
		host:      ctx,
		runCtx:    runCtx,
		runCancel: cancel,
	})
	if old != nil && old.runCancel != nil {
		old.runCancel()
	}

	p.enabled.Store(true)
	p.dirty.Store(true)
	go p.autoRefreshLoop(runCtx)
	return nil
}

// Deactivate 停用使用统计插件：停止后台定时刷新并收起设置浮层（底层账本照常由 Agent 写入）。
func (p *Plugin) Deactivate(_ context.Context) error {
	p.enabled.Store(false)
	p.pageVisible.Store(false)
	p.ResetSettingsOverlays()
	p.bumpUI()

	old := p.life.Swap(nil)
	if old != nil {
		if old.runCancel != nil {
			old.runCancel()
		}
		if old.host != nil {
			old.host.RequestRepaint()
		}
	}
	return nil
}

// OnSessionEvent 在任意对话轮次完成或删除会话时标记用量账本需要刷新。
func (p *Plugin) OnSessionEvent(ev stateplugins.SessionEvent) {
	if !p.enabled.Load() {
		return
	}
	switch ev.Kind {
	case stateplugins.EventTurnFinished, stateplugins.EventSessionDeleted, stateplugins.EventSessionArchived:
		p.dirty.Store(true)
		if p.isUsagePageVisible() {
			p.RefreshAsync()
		}
	}
}

// syncPageVisible 仅在主线程 UI 帧同步设置页可见态到原子量，供后台自动刷新与事件回调无锁安全读取。
func (p *Plugin) syncPageVisible() {
	vis := p.app != nil && p.app.Settings.SettingsOpen && p.app.Settings.SettingsSection == state.SecUsage
	p.pageVisible.Store(vis)
}

func (p *Plugin) isUsagePageVisible() bool {
	return p.pageVisible.Load()
}

func (p *Plugin) autoRefreshLoop(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	var elapsed int64
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			sec := p.refreshSec.Load()
			if sec <= 0 {
				elapsed = 0
				continue
			}
			elapsed++
			if elapsed < sec {
				continue
			}
			elapsed = 0
			if p.isUsagePageVisible() {
				p.RefreshAsync()
			}
		}
	}
}

// RefreshAsync 在后台线程拉取全库 spend 账本与会话列表并推送回主线程重绘。
func (p *Plugin) RefreshAsync() {
	if !p.enabled.Load() || p.app == nil || p.app.RT == nil || p.app.RT.Data == nil || p.app.RT.Data.Store == nil {
		return
	}
	if !p.loading.CompareAndSwap(false, true) {
		return
	}
	rt := p.app.RT
	store := rt.Data.Store
	var ctx context.Context
	if st := p.life.Load(); st != nil {
		ctx = st.runCtx
	}
	if ctx == nil {
		ctx = context.Background()
	}
	rt.Spawn(func() {
		defer p.loading.Store(false)
		qCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		recs, rErr := store.QuerySpend(qCtx, 0, 0)
		sums, _ := store.List(qCtx)
		rt.PostUI(func() {
			if rErr == nil {
				p.rawRecords = recs
			}
			p.rawSessions = sums
			p.loadedOnce = true
			p.dirty.Store(false)
			p.recomputeReport()
		})
	})
}

// SetTestData 直接注入内存账本与会话数据（供无头 UI 回归单测同步调用）。
func (p *Plugin) SetTestData(recs []session.SpendRecord, sums []session.Summary, now time.Time) {
	p.rawRecords = recs
	p.rawSessions = sums
	p.loadedOnce = true
	p.dirty.Store(false)
	if !now.IsZero() {
		p.filter.Now = now
	}
	p.recomputeReport()
}

func (p *Plugin) ensureLoaded() {
	if !p.loadedOnce || p.dirty.Load() {
		p.RefreshAsync()
	}
}

func (p *Plugin) computeReportData() {
	f := p.filter
	if f.Now.IsZero() {
		f.Now = time.Now()
	}
	p.report = domain.Aggregate(p.rawRecords, p.rawSessions, f)
	if p.stackedSelected >= len(p.report.Stacked.Buckets) {
		p.stackedSelected = -1
	}
}

func (p *Plugin) recomputeReport() {
	p.computeReportData()
	p.syncSignals()
}

func (p *Plugin) exportCSVAsync(m locales.Messages) {
	if p.exportBusy || p.app == nil {
		return
	}
	rows := append([]session.SpendRecord(nil), p.report.FilteredRows...)
	saveFn := p.app.Host.SaveFileDialog
	rt := p.app.RT
	if saveFn == nil {
		return
	}
	p.exportBusy = true
	if p.exportBusySig != nil {
		p.exportBusySig.Set(true)
	}
	defaultName := "plume-usage-" + time.Now().Format("20060102-150405") + ".csv"
	go func() {
		path, err := saveFn(mygo.SaveDialogOptions{
			Title:       m.UsageExportCSV(),
			DefaultPath: defaultName,
			Filters:     []mygo.FileFilter{{Name: "CSV", Extensions: []string{"csv"}}},
		})
		var writeErr error
		if err == nil && strings.TrimSpace(path) != "" {
			if !strings.HasSuffix(strings.ToLower(path), ".csv") {
				path += ".csv"
			}
			var raw []byte
			raw, writeErr = domain.ExportCSV(rows, time.Local)
			if writeErr == nil {
				if mkErr := os.MkdirAll(filepath.Dir(path), 0o755); mkErr != nil {
					writeErr = mkErr
				} else {
					writeErr = os.WriteFile(path, raw, 0o600)
				}
			}
		}
		rt.PostUI(func() {
			p.exportBusy = false
			if p.exportBusySig != nil {
				p.exportBusySig.Set(false)
			}
			if err != nil {
				p.app.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
				return
			}
			if strings.TrimSpace(path) == "" {
				return
			}
			if writeErr != nil {
				p.app.PushToast(ui.Toast{Title: writeErr.Error(), Type: "error"})
				return
			}
			p.app.PushToast(ui.Toast{Title: m.UsageExportSuccess(), Type: "success"})
		})
	}()
}

// BuildSettingsBody 在「设置 › 使用统计」渲染完整工具条、KPI、堆叠柱状图、双环图、缓存未命中分析与 53 周热力图。
func (p *Plugin) BuildSettingsBody(m locales.Messages) {
	p.syncPageVisible()
	if !p.enabled.Load() {
		return
	}
	p.ensureLoaded()
	if p.report.Filter.Range == "" {
		p.computeReportData()
	}
	p.ensureSignals()

	c := ui.Current()
	ui.Show(func() bool {
		_ = p.revSig.Get()
		return p.enabled.Load()
	}, func() {
		ui.Column().Key("usage-settings-body").Style(s.Width(s.Fill), s.Gap(theme.Space16)).Children(func() {
			p.buildToolbar(m)
			ui.DynamicOn(p.revSig.Get, func(uint64) {
				if p.report.KPI.RequestCount == 0 && p.report.Heatmap.ActiveDays == 0 {
					ui.DynamicOn(c.Locale, func(loc string) {
						lm := locales.In(loc)
						feedback.EmptyState(feedback.EmptySpec{
							Key:      "usage-empty-state",
							Icon:     icons.BarChart3,
							Title:    func() string { return lm.UsageEmpty() },
							Subtitle: func() string { return lm.SettingsUsageIntro() },
						})
					})
					return
				}
				p.buildKPIGrid(m)
				p.buildStackedChartCard(m)
				p.buildDonutChartsRow(m)
				p.buildCacheMissCard(m)
				p.buildHeatmapCard(m)
			})
		})
	})
}
