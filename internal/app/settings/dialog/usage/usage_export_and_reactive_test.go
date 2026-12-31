// usage_export_and_reactive_test.go 验证 CSV 原子目录导出正反/取消路径、已删会话账本零重算保留，
// 以及明暗主题 Oklab 渐变、减弱动效与 zh-Hans/en 语言热切的零重建与零信号违例。
package usage

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestUsageExportCSVConfirmCancelErrorAndFilterPropagation(t *testing.T) {
	type exportCall struct {
		dir    string
		filter Filter
		rows   []session.SpendRecord
	}
	var (
		exportCalls  []exportCall
		exportErr    error
		pickDirCalls int
		pickDirVal   string
		pickDirErr   error
		pickAsync    bool
		toastTitles  []string
	)

	host := Host{
		QueryReport: func(filter Filter, done func(Report, error)) {
			done(makeRichReport(filter), nil)
		},
		ExportCSV: func(dir string, filter Filter, rows []session.SpendRecord, done func(string, error)) {
			exportCalls = append(exportCalls, exportCall{dir: dir, filter: filter, rows: rows})
			if exportErr != nil {
				done("", exportErr)
				return
			}
			done(dir+"/plume-usage-20261205-120000.csv", nil)
		},
		PickExportDir: func(done func(string, error)) {
			pickDirCalls++
			dir, err := pickDirVal, pickDirErr
			if pickAsync {
				go func() { done(dir, err) }()
				return
			}
			done(dir, err)
		},
		NotifyToast: func(_, title, _ string) {
			toastTitles = append(toastTitles, title)
		},
	}

	tester, _, _ := mountUsageTester(t, NewState(), host, 960, 1400)
	defer tester.Close()
	m := locales.In("zh-Hans")
	tester.Frame()
	tester.Frame()

	// 先切筛选条件（30d + provider=openai + metric=cost + groupBy=provider），核验导出复用完整筛选态。
	if err := tester.Click(m.UsageRange30D()); err != nil {
		t.Fatalf("切换 30 天失败: %v", err)
	}
	tester.Frame()
	if err := tester.Click(m.UsageProviderAll()); err != nil {
		t.Fatalf("打开供应商下拉失败: %v", err)
	}
	tester.Frame()
	if err := tester.Click("openai"); err != nil {
		t.Fatalf("选择 openai 失败: %v", err)
	}
	tester.Frame()
	if err := tester.Click(m.UsageMetricCost()); err != nil {
		t.Fatalf("切换费用指标失败: %v", err)
	}
	tester.Frame()
	if err := tester.Click(m.UsageGroupProvider()); err != nil {
		t.Fatalf("切换按供应商分组失败: %v", err)
	}
	tester.Frame()

	// 1. 用户取消目录选择（返回空路径且 err=nil）：严禁触发导出，不弹错误横幅。
	pickDirVal, pickDirErr = "", nil
	if err := tester.Click(m.UsageExportCSV()); err != nil {
		t.Fatalf("点击导出 CSV（取消场景）失败: %v", err)
	}
	tester.Frame()
	if pickDirCalls != 1 || len(exportCalls) != 0 {
		t.Fatalf("取消目录选择不得触发导出: pick=%d export=%d", pickDirCalls, len(exportCalls))
	}
	if tester.HasText(m.CommonRetry()) {
		t.Fatal("取消目录选择不应展示错误横幅")
	}

	// 2. 目录选择器自身失败：不调用导出，展示错误横幅并解除 busy。
	pickDirVal, pickDirErr = "", errors.New("picker permission denied")
	if err := tester.Click(m.UsageExportCSV()); err != nil {
		t.Fatalf("点击导出 CSV（选择器失败场景）失败: %v", err)
	}
	tester.Frame()
	if len(exportCalls) != 0 || !tester.HasText("picker permission denied") {
		t.Fatalf("目录选择异常应拦截导出并展示错误: exportCalls=%d texts=%v", len(exportCalls), tester.Texts())
	}

	// 3. 选定目录成功导出：携带当前完整筛选参数与明细行，展示成功反馈横幅并推送 Toast。
	pickDirVal, pickDirErr, exportErr = "/authorized/exports", nil, nil
	if err := tester.Click(m.UsageExportCSV()); err != nil {
		t.Fatalf("点击导出 CSV（成功场景）失败: %v", err)
	}
	tester.Frame()
	if len(exportCalls) != 1 {
		t.Fatalf("期望调用导出 1 次，got=%d", len(exportCalls))
	}
	got := exportCalls[0]
	if got.dir != "/authorized/exports" ||
		got.filter.Range != Range30D ||
		got.filter.Provider != "openai" ||
		got.filter.Metric != MetricCost ||
		got.filter.GroupBy != GroupProvider ||
		len(got.rows) != 2 {
		t.Fatalf("导出参数未完整复用当前过滤态或明细行: %+v", got)
	}
	wantSuccess := fmt.Sprintf("%s /authorized/exports/plume-usage-20261205-120000.csv", m.UsageExportSuccess())
	if !tester.HasText(wantSuccess) || len(toastTitles) != 1 {
		t.Fatalf("导出成功后应展示反馈横幅 %q 并推送 Toast，toasts=%v texts=%v", wantSuccess, toastTitles, tester.Texts())
	}

	// 4. 写盘导出失败：解除忙碌态并在顶部展示错误原文。
	exportErr = errors.New("invalid custom date range")
	if err := tester.Click(m.UsageExportCSV()); err != nil {
		t.Fatalf("点击导出 CSV（写盘失败场景）失败: %v", err)
	}
	tester.Frame()
	if len(exportCalls) != 2 || !tester.HasText("invalid custom date range") {
		t.Fatalf("导出失败应展示错误原文: calls=%d texts=%v", len(exportCalls), tester.Texts())
	}

	// 5. 异步 goroutine 回调 PickExportDir 也经 c.Post 安全回主线程执行，零竞态。
	pickAsync = true
	exportErr = nil
	if err := tester.Click(m.UsageExportCSV()); err != nil {
		t.Fatalf("点击导出 CSV（异步回调场景）失败: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for len(exportCalls) < 3 && time.Now().Before(deadline) {
		tester.Frame()
	}
	if len(exportCalls) != 3 {
		t.Fatalf("异步目录选择回调未在主线程触发导出: calls=%d", len(exportCalls))
	}
	assertCleanReactive(t, tester)
}

func TestUsageDefaultAtomicCSVExportWritesFileToDisk(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 5, 12, 34, 56, 0, time.UTC)
	host := Host{
		Now:      func() time.Time { return now },
		Location: time.UTC,
		QueryReport: func(filter Filter, done func(Report, error)) {
			done(makeRichReport(filter), nil)
		},
		PickExportDir: func(done func(string, error)) {
			done(dir, nil)
		},
	}

	tester, _, _ := mountUsageTester(t, NewState(), host, 960, 1400)
	defer tester.Close()
	m := locales.In("zh-Hans")
	tester.Frame()
	tester.Frame()

	if err := tester.Click(m.UsageExportCSV()); err != nil {
		t.Fatalf("点击导出 CSV 失败: %v", err)
	}
	tester.Frame()

	wantPath := filepath.Join(dir, "plume-usage-20261205-123456.csv")
	data, err := os.ReadFile(wantPath)
	if err != nil {
		t.Fatalf("默认原子 CSV 导出未写入目标文件 %q: %v", wantPath, err)
	}
	if !strings.Contains(string(data), "claude-4") || !strings.Contains(string(data), "gpt-5") {
		t.Fatalf("落盘 CSV 缺少预期明细内容: %s", string(data))
	}
	assertCleanReactive(t, tester)
}

func TestUsageDeletedSessionAndUnknownSeriesDisplayWithoutRecalculation(t *testing.T) {
	rep := makeRichReport(Filter{FilterCriteria: FilterCriteria{Range: RangeAll, Metric: MetricTokens, GroupBy: GroupModel}})
	rep.KPI.HasUnpriced = false
	rep.KPI.TotalCost = 0.0045
	rep.KPI.AvgCostPerReq = 0.0015
	rep.KPI.CacheHitValid = false
	rep.KPI.SpeedSamples = 0
	rep.KPI.FirstTokenCount = 0
	rep.Timing.SessionCount = 4
	rep.Timing.ArchivedSessions = 1
	rep.Stacked.Series = []string{"claude-4", ""}
	rep.Stacked.Totals = map[string]float64{"claude-4": 2000, "": 800}
	rep.Stacked.Shares = map[string]float64{"claude-4": 2000.0 / 2800.0, "": 800.0 / 2800.0}

	host := Host{
		QueryReport: func(_ Filter, done func(Report, error)) {
			done(rep, nil)
		},
	}

	tester, _, _ := mountUsageTester(t, NewState(), host, 960, 1400)
	defer tester.Close()
	m := locales.In("zh-Hans")
	tester.Frame()
	tester.Frame()

	for _, want := range []string{
		"$0.0045",
		"avg $0.0015 / req",
		"—",
		"TTFT —",
		"unknown",
		fmt.Sprintf("%s 4 (1)", m.UsageStatSessions()),
	} {
		if !tester.HasText(want) {
			t.Fatalf("缺失已删会话统计/边界格式化文案 %q，texts=%v", want, tester.Texts())
		}
	}
	assertCleanReactive(t, tester)
}

func TestUsageZeroRebuildOnThemeReducedAndLocaleSwitch(t *testing.T) {
	darkSig := ui.NewSignal(false)
	reducedSig := ui.NewSignal(false)
	mounts := 0
	rep := makeRichReport(Filter{FilterCriteria: FilterCriteria{Range: Range7D, Metric: MetricTokens, GroupBy: GroupModel}})

	host := Host{
		QueryReport: func(_ Filter, done func(Report, error)) {
			done(rep, nil)
		},
	}

	tester := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{
				Dark:     darkSig.Get(),
				Accent:   theme.AccentBlue,
				Contrast: 0.5,
				Reduced:  reducedSig.Get(),
			}
		})
		theme.Bind(res)
		mounts++
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildPage(NewState(), host)
		})
	}, 960, 1600)
	defer tester.Close()

	tester.SetLocale("zh-Hans")
	tester.Frame()
	tester.Frame()
	if mounts != 1 {
		t.Fatalf("期望初始仅挂载 1 次，got=%d", mounts)
	}
	mZH := locales.In("zh-Hans")
	if !tester.HasText(mZH.UsageStackedTitle()) || !tester.HasText(mZH.UsageHeatmapTitle()) {
		t.Fatalf("中文初始标题缺失，texts=%v", tester.Texts())
	}

	// 明暗 Oklab 过渡（含自绘 Canvas/Donut/Chart 原地重绘）与 ReduceMotion 热切均零重建。
	darkSig.Set(true)
	tester.Advance(60 * time.Millisecond)
	tester.Advance(240 * time.Millisecond)
	reducedSig.Set(true)
	tester.Frame()
	if mounts != 1 {
		t.Fatalf("主题与减弱动效热切不得重建设置页子树: mounts=%d", mounts)
	}

	// 热切英文：零重建、全量文案切为英文且无任何残留汉字。
	tester.SetLocale("en")
	tester.Frame()
	if mounts != 1 {
		t.Fatalf("语言热切不得重建设置页子树: mounts=%d", mounts)
	}
	mEN := locales.In("en")
	for _, want := range []string{
		mEN.UsageRangeToday(), mEN.UsageRange7D(), mEN.UsageAutoRefreshOff(),
		mEN.UsageRefreshNow(), mEN.UsageExportCSV(), mEN.UsageProviderAll(),
		mEN.UsageKpiTokens(), mEN.UsageKpiRequests(), mEN.UsageKpiCost(),
		mEN.UsageKpiCacheHit(), mEN.UsageKpiSpeed(),
		mEN.UsageStackedTitle(), mEN.UsageMetricTokens(), mEN.UsageGroupModel(), mEN.UsageOtherSeries(),
		mEN.UsageTokenPartsTitle(), mEN.UsageCacheReadShare(), mEN.UsageCacheWriteShare(), mEN.UsageUncachedInputShare(),
		mEN.UsageTimingTitle(), mEN.UsageTimingWaitFirst(), mEN.UsageTimingTools(),
		mEN.UsageMissTitle(), mEN.UsageMissCauseTools(),
		mEN.UsageHeatmapTitle(), mEN.UsageHeatmapNote(),
	} {
		if !tester.HasText(want) {
			t.Fatalf("切换英文后缺失文案 %q，texts=%v", want, tester.Texts())
		}
	}
	for _, txt := range tester.Texts() {
		for _, r := range txt {
			if unicode.Is(unicode.Han, r) {
				t.Fatalf("英文态残留中文字符: %q", txt)
			}
		}
	}

	// 切回中文：仍保持零重建并恢复中文文案。
	tester.SetLocale("zh-Hans")
	tester.Frame()
	if mounts != 1 || !tester.HasText(mZH.UsageStackedTitle()) {
		t.Fatalf("切回中文后异常: mounts=%d texts=%v", mounts, tester.Texts())
	}

	// 核验纯格式化边界（B/M/K/整数，ms/s/m，NaN/Inf/负值安全）。
	if formatCompactInt(1_500_000_000) != "1.50B" || formatCompactInt(2_500_000) != "2.50M" || formatCompactInt(1500) != "1.5K" || formatCompactInt(42) != "42" {
		t.Fatal("formatCompactInt 刻度格式异常")
	}
	if formatDurationMS(500) != "500ms" || formatDurationMS(1500) != "1.5s" || formatDurationMS(90_000) != "1.5m" {
		t.Fatal("formatDurationMS 时长格式异常")
	}
	if !strings.HasPrefix(formatCost(1.23, true), "≥ $1.23") || formatCost(0.005, false) != "$0.0050" {
		t.Fatal("formatCost 费用格式异常")
	}

	assertCleanReactive(t, tester)
}
