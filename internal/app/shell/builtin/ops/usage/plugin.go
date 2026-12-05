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
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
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

// Plugin 是 plume.usage 使用统计内置插件的 L3 设置页适配器。
type Plugin struct {
	app *state.App

	mu          sync.RWMutex
	host        stateplugins.HostContext
	runCtx      context.Context
	runCancel   context.CancelFunc
	enabled     atomic.Bool
	loading     atomic.Bool
	dirty       atomic.Bool
	pageVisible atomic.Bool
	rawRecords  []session.SpendRecord
	rawSessions []session.Summary
	loadedOnce  bool

	// UI 交互态（仅主线程读写）
	filter            domain.Filter
	rangeIdx          int
	metricIdx         int
	groupIdx          int
	refreshIdx        int // 0=手刷, 1=5s, 2=30s, 3=60s
	refreshSec        atomic.Int64
	searchHandle      ui.Handle
	providerBtnHandle ui.Handle
	providerMenuOpen  bool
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
	} else if p.app != nil && p.app.LifeCtx != nil {
		baseCtx = p.app.LifeCtx
	}
	runCtx, cancel := context.WithCancel(baseCtx)

	p.mu.Lock()
	oldCancel := p.runCancel
	p.host = ctx
	p.runCtx = runCtx
	p.runCancel = cancel
	p.mu.Unlock()
	if oldCancel != nil {
		oldCancel()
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

	p.mu.Lock()
	cancel := p.runCancel
	host := p.host
	p.runCancel = nil
	p.runCtx = nil
	p.host = nil
	p.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if host != nil {
		host.RequestRepaint()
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
	vis := p.app != nil && p.app.SettingsOpen && p.app.SettingsSection == state.SecUsage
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
	if !p.enabled.Load() || p.app == nil || p.app.Store == nil {
		return
	}
	if !p.loading.CompareAndSwap(false, true) {
		return
	}
	store := p.app.Store
	update := p.app.Update
	p.mu.RLock()
	ctx := p.runCtx
	p.mu.RUnlock()
	if ctx == nil {
		ctx = context.Background()
	}
	go func() {
		defer p.loading.Store(false)
		qCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		recs, rErr := store.QuerySpend(qCtx, 0, 0)
		sums, _ := store.List(qCtx)
		apply := func() {
			p.mu.Lock()
			if rErr == nil {
				p.rawRecords = recs
			}
			p.rawSessions = sums
			p.loadedOnce = true
			p.mu.Unlock()
			p.dirty.Store(false)
			p.recomputeReport()
		}
		if update != nil {
			update(apply)
		} else {
			apply()
		}
	}()
}

// SetTestData 直接注入内存账本与会话数据（供无头 UI 回归单测同步调用）。
func (p *Plugin) SetTestData(recs []session.SpendRecord, sums []session.Summary, now time.Time) {
	p.mu.Lock()
	p.rawRecords = recs
	p.rawSessions = sums
	p.loadedOnce = true
	p.mu.Unlock()
	p.dirty.Store(false)
	if !now.IsZero() {
		p.filter.Now = now
	}
	p.recomputeReport()
}

func (p *Plugin) ensureLoaded() {
	p.mu.RLock()
	loaded := p.loadedOnce
	p.mu.RUnlock()
	if !loaded || p.dirty.Load() {
		p.RefreshAsync()
	}
}

func (p *Plugin) recomputeReport() {
	p.mu.RLock()
	recs := p.rawRecords
	sums := p.rawSessions
	p.mu.RUnlock()

	f := p.filter
	if f.Now.IsZero() {
		f.Now = time.Now()
	}
	p.report = domain.Aggregate(recs, sums, f)
	if p.stackedSelected >= len(p.report.Stacked.Buckets) {
		p.stackedSelected = -1
	}
}

func (p *Plugin) exportCSVAsync(m locales.Messages) {
	if p.exportBusy || p.app == nil {
		return
	}
	rows := append([]session.SpendRecord(nil), p.report.FilteredRows...)
	saveFn := p.app.SaveFileDialog
	update := p.app.Update
	if saveFn == nil {
		return
	}
	p.exportBusy = true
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
		finish := func() {
			p.exportBusy = false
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
		}
		if update != nil {
			update(finish)
		} else {
			finish()
		}
	}()
}

// BuildSettingsBody 在「设置 › 使用统计」渲染完整工具条、KPI、堆叠柱状图、双环图、缓存未命中分析与 53 周热力图。
func (p *Plugin) BuildSettingsBody(c *ui.Context, pal theme.Palette, m locales.Messages) {
	p.syncPageVisible()
	if c == nil || !p.enabled.Load() {
		return
	}
	p.ensureLoaded()
	if p.report.Filter.Range == "" {
		p.recomputeReport()
	}

	ui.Column(c.Key("usage-settings-body")).FillWidth().Gap(theme.Space16).Children(func() {
		p.buildToolbar(c, pal, m)
		if p.report.KPI.RequestCount == 0 && p.report.Heatmap.ActiveDays == 0 {
			feedback.EmptyState(c, pal, feedback.EmptySpec{
				Key:      "usage-empty-state",
				Icon:     icons.BarChart3,
				Title:    m.UsageEmpty(),
				Subtitle: m.SettingsUsageIntro(),
			})
			return
		}
		p.buildKPIGrid(c, pal, m)
		p.buildStackedChartCard(c, pal, m)
		p.buildDonutChartsRow(c, pal, m)
		p.buildCacheMissCard(c, pal, m)
		p.buildHeatmapCard(c, pal, m)
	})
}
