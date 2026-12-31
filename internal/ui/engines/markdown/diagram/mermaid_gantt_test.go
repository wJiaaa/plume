package diagram

import (
	"math"
	"strings"
	"testing"
	"time"

	"plume/internal/ui/tokens/theme"
)

func parseGantt(t *testing.T, src string) *ganttChart {
	t.Helper()
	doc, err := ParseMermaid("gantt\n" + src)
	if err != nil {
		t.Fatalf("解析失败：%v\n%s", err, src)
	}
	return doc.Gantt
}

func ganttSpan(t *testing.T, gc *ganttChart, name string) (start, end string) {
	t.Helper()
	for _, task := range gc.tasks {
		if task.name == name {
			return task.start.Format("2006-01-02 15:04"), task.end.Format("2006-01-02 15:04")
		}
	}
	t.Fatalf("没有任务 %q", name)
	return "", ""
}

func TestGanttUsesRealDatesAndDependencies(t *testing.T) {
	for _, tc := range []struct{ name, src, task, start, end string }{
		{"编号、日期和时长", "A :a1, 2026-01-01, 3d", "A", "2026-01-01 00:00", "2026-01-04 00:00"},
		{"起止日期", "A :2026-01-01, 2026-03-31", "A", "2026-01-01 00:00", "2026-03-31 00:00"},
		{"单位不同长度不同", "A :2026-01-01, 3h", "A", "2026-01-01 00:00", "2026-01-01 03:00"},
		{"周", "A :2026-01-01, 3w", "A", "2026-01-01 00:00", "2026-01-22 00:00"},
		{"月按日历算，落在月末", "A :2026-01-31, 1M", "A", "2026-01-31 00:00", "2026-02-28 00:00"},
		{"小数时长", "A :2026-01-01, 1.5d", "A", "2026-01-01 00:00", "2026-01-02 12:00"},
		{"依赖", "A :a, 2026-01-01, 3d\nB :b, after a, 5d", "B", "2026-01-04 00:00", "2026-01-09 00:00"},
		{"依赖写在前面", "B :b, after a, 5d\nA :a, 2026-01-01, 3d", "B", "2026-01-04 00:00", "2026-01-09 00:00"},
		{"依赖多个取最晚", "A :a, 2026-01-01, 3d\nB :b, 2026-01-01, 9d\nC :after a b, 1d", "C", "2026-01-10 00:00", "2026-01-11 00:00"},
		{"直到某任务开始", "A :a, 2026-02-01, 3d\nB :2026-01-10, until a", "B", "2026-01-10 00:00", "2026-02-01 00:00"},
		{"接着上一个任务", "A :2026-01-01, 3d\nB :2d", "B", "2026-01-04 00:00", "2026-01-06 00:00"},
		{"接着上一个任务到某天", "A :2026-01-01, 3d\nB :2026-01-20", "B", "2026-01-04 00:00", "2026-01-20 00:00"},
		{"状态标签", "A :crit, done, a1, 2026-01-01, 3d", "A", "2026-01-01 00:00", "2026-01-04 00:00"},
		{"自定义日期格式", "dateFormat DD/MM/YYYY\nA :05/01/2026, 2d", "A", "2026-01-05 00:00", "2026-01-07 00:00"},
		{"含时刻的格式", "dateFormat YYYY-MM-DD HH:mm\nA :2026-01-05 09:30, 90m", "A", "2026-01-05 09:30", "2026-01-05 11:00"},
		{"跳过周末", "excludes weekends\nA :2026-01-01, 5d", "A", "2026-01-01 00:00", "2026-01-08 00:00"},
		{"跳过指定日期", "excludes 2026-01-02\nA :2026-01-01, 2d", "A", "2026-01-01 00:00", "2026-01-04 00:00"},
		{"写明结束日期时不顺延", "excludes weekends\nA :2026-01-01, 2026-01-06", "A", "2026-01-01 00:00", "2026-01-06 00:00"},
		{"结束日期算在内", "inclusiveEndDates\nA :2026-01-01, 2026-01-03", "A", "2026-01-01 00:00", "2026-01-04 00:00"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start, end := ganttSpan(t, parseGantt(t, tc.src), tc.task)
			if start != tc.start || end != tc.end {
				t.Fatalf("排期 = %s 到 %s，期望 %s 到 %s", start, end, tc.start, tc.end)
			}
		})
	}
}

func TestGanttFallsBackToSourceInsteadOfGuessing(t *testing.T) {
	for name, src := range map[string]string{
		"没有任务":     "title 空",
		"看不懂的日期":   "A :a1, 下周一, 3d",
		"日期与格式不符":  "dateFormat DD/MM/YYYY\nA :2026-01-05, 2d",
		"不支持的格式":   "dateFormat Do MMMM\nA :1st, 2d",
		"看不懂的时长":   "A :2026-01-01, 3dX",
		"非数字时长":    "A :2026-01-01, NaNd",
		"依赖不存在的任务": "A :after ghost, 3d",
		"循环依赖":     "A :a, after b, 1d\nB :b, after a, 1d",
		"首个任务没有起点": "A :3d",
		"字段过多":     "A :a, 2026-01-01, 3d, 5d",
		"结束早于开始":   "A :2026-03-01, 2026-01-01",
		"编号重复":     "A :a, 2026-01-01, 1d\nB :a, 2026-02-01, 1d",
		"不认识的行":    "A :2026-01-01, 1d\n随便一句话",
		"不认识的排除项":  "excludes 节假日\nA :2026-01-01, 1d",
		"跨度超出可画范围": "A :0001-01-01, 1d\nB :9000-01-01, 1d",
		"每天都被排除":   "excludes monday tuesday wednesday thursday friday saturday sunday\nA :2026-01-01, 1d",
	} {
		if _, err := ParseMermaid("gantt\n" + src); err == nil {
			t.Errorf("%s 应返回错误并显示源码", name)
		}
	}
}

func TestGanttBarsMatchTimeline(t *testing.T) {
	gc := parseGantt(t, "title 迭代排期\nsection 设计\n评审 :a, 2026-01-01, 10d\nsection 实现\n联调 :b, 2026-07-01, 20d\n发布 :milestone, 2026-07-21, 0d")
	layout := layoutGantt(gc)
	at := func(name string) ganttBar {
		for _, b := range layout.bars {
			if b.task.name == name {
				return b
			}
		}
		t.Fatalf("没有画出 %q", name)
		return ganttBar{}
	}
	review, joint, release := at("评审"), at("联调"), at("发布")
	pxPerDay := (joint.x - review.x) / 181 // 1 月 1 日到 7 月 1 日
	if math.Abs(joint.w/pxPerDay-20) > 0.5 {
		t.Fatalf("条的长度应按真实天数，联调 20 天画成了 %.1f 天", joint.w/pxPerDay)
	}
	if math.Abs((release.x-joint.x)/pxPerDay-20) > 0.5 || !release.task.milestone {
		t.Fatalf("里程碑应落在 7 月 21 日，实际=%+v", release)
	}
	if len(layout.ticks) < 2 {
		t.Fatalf("时间轴至少要有两个刻度，实际=%v", layout.ticks)
	}
	for _, tick := range layout.ticks {
		if want := review.x + tick.at.Sub(review.task.start).Hours()/24*pxPerDay; math.Abs(tick.x-want) > 0.5 {
			t.Fatalf("刻度 %s 的位置不对：%.1f，期望 %.1f", tick.label, tick.x, want)
		}
	}

	res, err := RenderMermaid("gantt\nsection 设计\n评审 :a, 2026-01-01, 10d\n联调 :after a, 5d", theme.Compute(false, theme.AccentBlue, 0))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"设计", "评审", "联调", "01-01"} {
		if !strings.Contains(res.RawSVG, want) {
			t.Errorf("图上应有 %q", want)
		}
	}
}

func TestGanttTicksStayReadable(t *testing.T) {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, span := range []time.Duration{
		20 * time.Minute, 3 * time.Hour, 26 * time.Hour, 5 * 24 * time.Hour, 40 * 24 * time.Hour,
		200 * 24 * time.Hour, 900 * 24 * time.Hour, 20 * 365 * 24 * time.Hour,
	} {
		ticks := ganttTicks(base, base.Add(span), 0, 360)
		if len(ticks) < 2 || len(ticks) > 9 {
			t.Errorf("跨度 %v 的刻度数 = %d，太少或太密", span, len(ticks))
		}
		for i := 1; i < len(ticks); i++ {
			gap := ticks[i].x - ticks[i-1].x
			if need := estimateTextWidth(ticks[i-1].label, ganttAxisFont, false) + 6; gap < need {
				t.Errorf("跨度 %v 的刻度 %q 与 %q 会重叠：间距 %.1f，需要 %.1f", span, ticks[i-1].label, ticks[i].label, gap, need)
			}
		}
	}
}
