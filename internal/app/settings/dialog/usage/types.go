// types.go 定义原生使用统计模块标识、筛选条件、KPI、堆叠柱图、构成环图、缓存未命中与热力图模型。
package usage

import (
	"time"

	"plume/internal/core/session"
)

const (
	// PluginID 保持与历史偏好键（Prefs.PluginEnabled）兼容的内置模块标识符。
	PluginID = "plume.usage"
	// DefaultVersion 为原生内置使用统计模块在插件目录中的展示版本号。
	DefaultVersion = "1.0.0"
	// MinStreamMS 为计入有效吐字速度（stream_ms）的最小流式时长阈值（毫秒）。
	MinStreamMS int64 = session.MinStreamMS
	// OtherSeriesKey 标识堆叠柱状图中前 8 名之外合并的「其他」系列键。
	OtherSeriesKey = "__other__"
	// MaxStackedSeries 为堆叠柱状图保留的最大独立系列数（超出合入「其他」）。
	MaxStackedSeries = 8
	// CacheMissThreshold 为缓存未命中统计的噪声下限（与账本采集口径保持一致）。
	CacheMissThreshold = 1024
	// HeatmapWeeks 为年度热力图固定周列数。
	HeatmapWeeks = 53
)

// RangePreset 枚举使用统计页的时间区间预设。
type RangePreset string

// RangeToday 等常量定义使用统计页支持的时间区间预设枚举。
const (
	RangeToday  RangePreset = "today"
	Range7D     RangePreset = "7d"
	Range30D    RangePreset = "30d"
	RangeAll    RangePreset = "all"
	RangeCustom RangePreset = "custom"
)

// ChartMetric 枚举堆叠柱状图纵轴度量维度。
type ChartMetric string

// MetricTokens 等常量定义堆叠柱状图支持的 4 类度量维度。
const (
	MetricTokens   ChartMetric = "tokens"
	MetricCost     ChartMetric = "cost"
	MetricRequests ChartMetric = "requests"
	MetricSpeed    ChartMetric = "speed"
)

// GroupBy 枚举堆叠柱状图的系列分组维度。
type GroupBy string

// GroupModel 等常量定义堆叠柱状图支持的 3 类系列分组维度。
const (
	GroupModel         GroupBy = "model"
	GroupModelProvider GroupBy = "model_provider"
	GroupProvider      GroupBy = "provider"
)

// FilterCriteria 描述使用统计查询的纯值用户筛选条件（不含实时时钟 Now），
// 支持直接整体值比较以判断后台聚合结果是否可直接复用，避免新增筛选字段时遗漏比对。
type FilterCriteria struct {
	Range       RangePreset
	CustomStart string // YYYY-MM-DD（仅 RangeCustom 生效）
	CustomEnd   string // YYYY-MM-DD（仅 RangeCustom 生效）
	Provider    string // 空串表示全部供应商
	Query       string // 模型或供应商子串搜索（大小写不敏感）
	Metric      ChartMetric
	GroupBy     GroupBy
	Location    *time.Location
}

// Filter 描述一次使用统计查询与聚合的完整筛选条件（用户条件子结构 + 当次查询时钟 Now）。
type Filter struct {
	FilterCriteria
	Now time.Time
}

// KPIStats 汇总顶部 5 格核心指标。
type KPIStats struct {
	TotalTokens      int64 // 严格为 input + output + cacheWrite（不含 cacheRead）
	InputTokens      int64
	OutputTokens     int64
	CacheWriteTokens int64
	CacheReadTokens  int64

	RequestCount    int
	AvgTokensPerReq float64
	AvgCostPerReq   float64

	TotalCost     float64
	HasUnpriced   bool // 存在任意 priced=false 记录时置真，前端标「≥」
	UnpricedCount int

	CacheHitRate  float64 // cacheRead / (input + cacheRead + cacheWrite)
	CacheHitValid bool

	OutputSpeedTPS  float64 // 有效 stream_ms >= MinStreamMS 样本的 sum(output)/(sum(stream_ms)/1000)
	AvgFirstTokenMS float64
	SpeedSamples    int
	FirstTokenCount int
}

// StackedBucket 描述堆叠柱状图的单个时间桶（小时或天）。
type StackedBucket struct {
	Key        string
	Label      string
	StartMs    int64
	EndMs      int64
	Values     map[string]float64
	Total      float64
	Requests   int
	Tokens     int64
	Cost       float64
	SpeedTPS   float64
	HasUnprice bool
}

// StackedChart 描述堆叠柱状图的时间桶序列与最多 Top 8 +「其他」的系列列表。
type StackedChart struct {
	Hourly  bool
	Metric  ChartMetric
	GroupBy GroupBy
	Series  []string
	Totals  map[string]float64
	Shares  map[string]float64 // 仅可加总指标（Tokens/Cost/Requests）计算各系列占总计比例；Speed 为 nil
	Buckets []StackedBucket
}

// PartSlice 描述 10 类 Token 构成或 4 段耗时构成中的单个分段。
type PartSlice struct {
	Key   string
	Value float64
	Share float64
}

// TokenBreakdown 汇总 10 类 Token 构成与输入缓存三项占比（缓存读取、缓存写入、未缓存）。
type TokenBreakdown struct {
	Slices             []PartSlice
	TotalParts         float64
	PromptTotal        int64
	CacheReadTokens    int64
	CacheWriteTokens   int64
	UncachedTokens     int64
	CacheInputShare    float64 // cacheRead / (input + cacheRead + cacheWrite)
	CacheWriteShare    float64 // cacheWrite / (input + cacheRead + cacheWrite)
	UncachedInputShare float64 // input / (input + cacheRead + cacheWrite)
}

// TimingBreakdown 汇总 4 段耗时构成以及会话/轮次/工具计数。
type TimingBreakdown struct {
	WaitFirstMS      int64
	ThinkingMS       int64
	ReplyMS          int64
	ToolMS           int64
	TotalMS          int64
	Slices           []PartSlice
	SessionCount     int // 含已归档会话
	ArchivedSessions int
	TotalTurns       int
	TotalTools       int
	TotalToolErrors  int
}

// CacheMissCauseStat 汇总单类缓存未命中原因的次数、漏命 Token、占比与多花美元。
type CacheMissCauseStat struct {
	Cause      session.CacheMissCause
	Count      int
	MissTokens int64
	Share      float64
	MissCost   float64
}

// CacheMissSummary 汇总缓存未命中分析（仅计入 MissTokens >= 1024 样本）。
type CacheMissSummary struct {
	Threshold       int
	MissCount       int
	TotalMissTokens int64
	TotalPrompt     int64
	MissRate        float64
	TotalMissCost   float64
	ByCause         []CacheMissCauseStat
}

// HeatmapCell 描述 53 周按天热力图中的单日格子。
type HeatmapCell struct {
	Date     string // YYYY-MM-DD
	Week     int    // 0..52
	Weekday  int    // 0=周日 .. 6=周六
	InFuture bool   // 未来日期不渲染活跃值
	Tokens   int64
	Cost     float64
	Requests int
	Level    int // 0..4 热度等级
}

// HeatmapMonthLabel 标记月份起始列索引。
type HeatmapMonthLabel struct {
	Week  int
	Month int
}

// Heatmap 描述 53 周按天热力图（不受时间区间筛选影响，仅受供应商/搜索筛选）。
type Heatmap struct {
	Weeks       int
	Cells       []HeatmapCell
	MonthLabels []HeatmapMonthLabel
	MaxTokens   int64
	ActiveDays  int
}

// Report 汇聚一次使用统计查询的完整聚合视图，同时持有当前筛选后的明细供 CSV 导出复用。
type Report struct {
	Filter        Filter
	RangeStartMs  int64
	RangeEndMs    int64
	RangeValid    bool
	Providers     []string
	FilteredCount int
	FilteredRows  []session.SpendRecord
	KPI           KPIStats
	Stacked       StackedChart
	TokenParts    TokenBreakdown
	Timing        TimingBreakdown
	CacheMiss     CacheMissSummary
	Heatmap       Heatmap
}
