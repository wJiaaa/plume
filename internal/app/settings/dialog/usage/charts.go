// charts.go 实现堆叠柱状图按小时/按天时间分桶、4 种度量指标计算以及前 8 系列之外合入「其他」的归并逻辑。
package usage

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"plume/internal/core/session"
)

type seriesAcc struct {
	tokens   int64
	cost     float64
	requests int
	speedOut int64
	speedMS  int64
}

func (a seriesAcc) metricValue(m ChartMetric) float64 {
	switch m {
	case MetricCost:
		return a.cost
	case MetricRequests:
		return float64(a.requests)
	case MetricSpeed:
		if a.speedMS <= 0 {
			return 0
		}
		return float64(a.speedOut) / (float64(a.speedMS) / 1000.0)
	default:
		return float64(a.tokens)
	}
}

func rankStackedSeries(rows []session.SpendRecord, f Filter) ([]string, map[string]bool) {
	rawTotals := map[string]*seriesAcc{}
	for _, r := range rows {
		key := seriesKey(r, f.GroupBy)
		acc := rawTotals[key]
		if acc == nil {
			acc = &seriesAcc{}
			rawTotals[key] = acc
		}
		addRecordToAcc(acc, r)
	}
	type rankedSeries struct {
		key string
		val float64
	}
	ranked := make([]rankedSeries, 0, len(rawTotals))
	for k, acc := range rawTotals {
		ranked = append(ranked, rankedSeries{key: k, val: acc.metricValue(f.Metric)})
	}
	slices.SortFunc(ranked, func(a, b rankedSeries) int {
		if a.val > b.val {
			return -1
		}
		if a.val < b.val {
			return 1
		}
		return strings.Compare(a.key, b.key)
	})

	topSet := map[string]bool{}
	var series []string
	hasOther := false
	for i, item := range ranked {
		if i < MaxStackedSeries {
			topSet[item.key] = true
			series = append(series, item.key)
		} else {
			hasOther = true
		}
	}
	if hasOther {
		series = append(series, OtherSeriesKey)
	}
	return series, topSet
}

func buildStackedChart(rows []session.SpendRecord, f Filter, fromMs, toMs int64, hourly bool) StackedChart {
	loc := f.Location
	if loc == nil {
		loc = time.Local
	}
	series, topSet := rankStackedSeries(rows, f)
	buckets := initTimeBuckets(rows, f, fromMs, toMs, hourly, loc)
	bucketAcc, bucketSpeedOut, bucketSpeedMS := populateStackedBuckets(rows, f, topSet, buckets, hourly, loc)
	return finalizeStackedChart(f, hourly, series, buckets, bucketAcc, bucketSpeedOut, bucketSpeedMS)
}

func populateStackedBuckets(
	rows []session.SpendRecord,
	f Filter,
	topSet map[string]bool,
	buckets []StackedBucket,
	hourly bool,
	loc *time.Location,
) ([]map[string]*seriesAcc, []int64, []int64) {
	idxByKey := make(map[string]int, len(buckets))
	for i, b := range buckets {
		idxByKey[b.Key] = i
	}
	bucketAcc := make([]map[string]*seriesAcc, len(buckets))
	bucketSpeedOut := make([]int64, len(buckets))
	bucketSpeedMS := make([]int64, len(buckets))
	for i := range buckets {
		bucketAcc[i] = map[string]*seriesAcc{}
	}

	for _, r := range rows {
		ts := time.UnixMilli(r.Timestamp).In(loc)
		bi, ok := idxByKey[bucketKeyForTime(ts, hourly)]
		if !ok {
			continue
		}
		sKey := seriesKey(r, f.GroupBy)
		if !topSet[sKey] {
			sKey = OtherSeriesKey
		}
		acc := bucketAcc[bi][sKey]
		if acc == nil {
			acc = &seriesAcc{}
			bucketAcc[bi][sKey] = acc
		}
		addRecordToAcc(acc, r)

		b := &buckets[bi]
		b.Requests++
		b.Tokens += effectiveTokens(r)
		b.Cost += safeCost(r.Cost)
		if !r.Priced {
			b.HasUnprice = true
		}
		if r.StreamMS != nil && *r.StreamMS >= MinStreamMS && r.Output > 0 {
			bucketSpeedOut[bi] += int64(r.Output)
			bucketSpeedMS[bi] += *r.StreamMS
		}
	}
	return bucketAcc, bucketSpeedOut, bucketSpeedMS
}

func finalizeStackedChart(
	f Filter,
	hourly bool,
	series []string,
	buckets []StackedBucket,
	bucketAcc []map[string]*seriesAcc,
	bucketSpeedOut, bucketSpeedMS []int64,
) StackedChart {
	chart := StackedChart{
		Hourly:  hourly,
		Metric:  f.Metric,
		GroupBy: f.GroupBy,
		Series:  series,
		Totals:  map[string]float64{},
		Buckets: buckets,
	}
	finalSeriesAcc := make(map[string]*seriesAcc, len(series))
	for i := range buckets {
		b := &buckets[i]
		b.Values = make(map[string]float64, len(bucketAcc[i]))
		for sKey, acc := range bucketAcc[i] {
			v := acc.metricValue(f.Metric)
			if v > 0 {
				b.Values[sKey] = v
				b.Total += v
			}
			tot := finalSeriesAcc[sKey]
			if tot == nil {
				tot = &seriesAcc{}
				finalSeriesAcc[sKey] = tot
			}
			tot.tokens += acc.tokens
			tot.cost += acc.cost
			tot.requests += acc.requests
			tot.speedOut += acc.speedOut
			tot.speedMS += acc.speedMS
		}
		if bucketSpeedMS[i] > 0 {
			b.SpeedTPS = float64(bucketSpeedOut[i]) / (float64(bucketSpeedMS[i]) / 1000.0)
		}
	}
	for _, sKey := range series {
		if acc := finalSeriesAcc[sKey]; acc != nil {
			chart.Totals[sKey] = acc.metricValue(f.Metric)
		}
	}
	if f.Metric != MetricSpeed {
		var grandTotal float64
		for _, sKey := range series {
			grandTotal += chart.Totals[sKey]
		}
		chart.Shares = make(map[string]float64, len(series))
		for _, sKey := range series {
			if grandTotal > 0 {
				chart.Shares[sKey] = chart.Totals[sKey] / grandTotal
			}
		}
	}
	return chart
}

func addRecordToAcc(acc *seriesAcc, r session.SpendRecord) {
	acc.tokens += effectiveTokens(r)
	acc.cost += safeCost(r.Cost)
	acc.requests++
	if r.StreamMS != nil && *r.StreamMS >= MinStreamMS && r.Output > 0 {
		acc.speedOut += int64(r.Output)
		acc.speedMS += *r.StreamMS
	}
}

func seriesKey(r session.SpendRecord, g GroupBy) string {
	prov := strings.TrimSpace(r.Provider)
	model := strings.TrimSpace(r.Model)
	if prov == "" {
		prov = "unknown"
	}
	if model == "" {
		model = "unknown"
	}
	switch g {
	case GroupProvider:
		return prov
	case GroupModelProvider:
		return model + " · " + prov
	default:
		return model
	}
}

func bucketKeyForTime(t time.Time, hourly bool) string {
	if hourly {
		return fmt.Sprintf("%s %02d", t.Format("2006-01-02"), t.Hour())
	}
	return t.Format("2006-01-02")
}

func initTimeBuckets(rows []session.SpendRecord, f Filter, fromMs, toMs int64, hourly bool, loc *time.Location) []StackedBucket {
	now := f.Now.In(loc)
	var startT, endT time.Time
	if fromMs > 0 && toMs > 0 {
		startT = time.UnixMilli(fromMs).In(loc)
		endT = time.UnixMilli(toMs).In(loc)
	} else if len(rows) > 0 {
		minTs, maxTs := rows[0].Timestamp, rows[0].Timestamp
		for _, r := range rows[1:] {
			if r.Timestamp < minTs {
				minTs = r.Timestamp
			}
			if r.Timestamp > maxTs {
				maxTs = r.Timestamp
			}
		}
		startT = time.UnixMilli(minTs).In(loc)
		endT = time.UnixMilli(maxTs).In(loc)
	} else {
		dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
		startT = dayStart.AddDate(0, 0, -6)
		endT = dayStart
	}

	if hourly {
		day := time.Date(startT.Year(), startT.Month(), startT.Day(), 0, 0, 0, 0, loc)
		out := make([]StackedBucket, 24)
		for h := 0; h < 24; h++ {
			hs := day.Add(time.Duration(h) * time.Hour)
			out[h] = StackedBucket{
				Key:     bucketKeyForTime(hs, true),
				Label:   fmt.Sprintf("%02d:00", h),
				StartMs: hs.UnixMilli(),
				EndMs:   hs.Add(time.Hour - time.Millisecond).UnixMilli(),
			}
		}
		return out
	}

	cur := time.Date(startT.Year(), startT.Month(), startT.Day(), 0, 0, 0, 0, loc)
	last := time.Date(endT.Year(), endT.Month(), endT.Day(), 0, 0, 0, 0, loc)
	// 防止极端历史数据跨度数十年产生过多空桶，上限截断至最近 366 天。
	if last.Sub(cur) > 366*24*time.Hour {
		cur = last.AddDate(0, 0, -365)
	}
	var out []StackedBucket
	for !cur.After(last) {
		out = append(out, StackedBucket{
			Key:     cur.Format("2006-01-02"),
			Label:   cur.Format("01-02"),
			StartMs: cur.UnixMilli(),
			EndMs:   cur.Add(24*time.Hour - time.Millisecond).UnixMilli(),
		})
		cur = cur.AddDate(0, 0, 1)
	}
	return out
}
