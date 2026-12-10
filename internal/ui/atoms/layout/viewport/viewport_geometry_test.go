// viewport_geometry_test.go 验证不等高有序行可见区间、滚入视口偏移、长表 O(log n) 读取次数与零拷贝分配契约。
package viewport

import (
	"math/bits"
	"testing"
)

type rowSpan struct {
	top    float32
	bottom float32
}

func boundsOf(rows []rowSpan) func(i int) (float32, float32) {
	return func(i int) (float32, float32) {
		return rows[i].top, rows[i].bottom
	}
}

func linearVisibleRange(rows []rowSpan, scrollY, viewH, overscan float32) (int, int) {
	if len(rows) == 0 {
		return 0, 0
	}
	safeViewH := max(float32(0), viewH)
	safeOverscan := max(float32(0), overscan)
	minY := max(float32(0), scrollY-safeOverscan)
	maxY := scrollY + safeViewH + safeOverscan
	if maxY <= minY {
		return 0, 0
	}
	start, end := -1, 0
	for i, r := range rows {
		if r.bottom > minY && r.top < maxY {
			if start == -1 {
				start = i
			}
			end = i + 1
		}
	}
	if start == -1 {
		return 0, 0
	}
	return start, end
}

func TestVisibleRangeBoundariesAndTouchingEdges(t *testing.T) {
	threeRows := []rowSpan{
		{top: 0, bottom: 20},
		{top: 20, bottom: 50},
		{top: 50, bottom: 80},
	}
	singleRow := []rowSpan{
		{top: 0, bottom: 28},
	}
	// 模拟含组标题（24px）与折叠组（连续两个组标题，无子行）以及带 2px 间距的模型行。
	foldedAndTitled := []rowSpan{
		{top: 0, bottom: 24},    // 组 1 标题（已折叠）
		{top: 24, bottom: 48},   // 组 2 标题（已展开）
		{top: 48, bottom: 76},   // 组 2 行 0
		{top: 78, bottom: 106},  // 组 2 行 1（topGap=2）
		{top: 106, bottom: 130}, // 组 3 标题（已折叠）
	}
	withGap := []rowSpan{
		{top: 0, bottom: 20},
		{top: 30, bottom: 50},
	}

	cases := []struct {
		name      string
		rows      []rowSpan
		nilBounds bool
		scrollY   float32
		viewH     float32
		overscan  float32
		wantStart int
		wantEnd   int
	}{
		{
			name:      "exact touching middle row excludes top and bottom neighbors",
			rows:      threeRows,
			scrollY:   20,
			viewH:     30,
			overscan:  0,
			wantStart: 1,
			wantEnd:   2,
		},
		{
			name:      "empty list returns zero range",
			rows:      nil,
			scrollY:   20,
			viewH:     30,
			overscan:  10,
			wantStart: 0,
			wantEnd:   0,
		},
		{
			name:      "nil bounds callback returns zero range safely",
			rows:      threeRows,
			nilBounds: true,
			scrollY:   20,
			viewH:     30,
			overscan:  0,
			wantStart: 0,
			wantEnd:   0,
		},
		{
			name:      "intersects only last row at exact boundary",
			rows:      threeRows,
			scrollY:   50,
			viewH:     30,
			overscan:  0,
			wantStart: 2,
			wantEnd:   3,
		},
		{
			name:      "intersects only last row extending past content bottom",
			rows:      threeRows,
			scrollY:   65,
			viewH:     40,
			overscan:  0,
			wantStart: 2,
			wantEnd:   3,
		},
		{
			name:      "intersects only first row at exact boundary",
			rows:      threeRows,
			scrollY:   0,
			viewH:     20,
			overscan:  0,
			wantStart: 0,
			wantEnd:   1,
		},
		{
			name:      "viewport starts at last row bottom excludes all rows",
			rows:      threeRows,
			scrollY:   80,
			viewH:     30,
			overscan:  0,
			wantStart: 0,
			wantEnd:   0,
		},
		{
			name:      "single row partially visible",
			rows:      singleRow,
			scrollY:   10,
			viewH:     8,
			overscan:  0,
			wantStart: 0,
			wantEnd:   1,
		},
		{
			name:      "overscan expands into neighboring rows",
			rows:      threeRows,
			scrollY:   20,
			viewH:     30,
			overscan:  5,
			wantStart: 0,
			wantEnd:   3,
		},
		{
			name:      "folded groups and section headers occupy layout height",
			rows:      foldedAndTitled,
			scrollY:   20,
			viewH:     30,
			overscan:  0,
			wantStart: 0,
			wantEnd:   3,
		},
		{
			name:      "folded trailing header visible at bottom",
			rows:      foldedAndTitled,
			scrollY:   106,
			viewH:     24,
			overscan:  0,
			wantStart: 4,
			wantEnd:   5,
		},
		{
			name:      "viewport completely inside inter-row gap returns empty",
			rows:      withGap,
			scrollY:   20,
			viewH:     10,
			overscan:  0,
			wantStart: 0,
			wantEnd:   0,
		},
		{
			name:      "zero viewport and zero overscan returns empty",
			rows:      threeRows,
			scrollY:   30,
			viewH:     0,
			overscan:  0,
			wantStart: 0,
			wantEnd:   0,
		},
		{
			name:      "negative viewport and overscan clamped to zero",
			rows:      threeRows,
			scrollY:   30,
			viewH:     -10,
			overscan:  -5,
			wantStart: 0,
			wantEnd:   0,
		},
		{
			name:      "negative scroll clamps minY to zero and preserves visible head",
			rows:      threeRows,
			scrollY:   -10,
			viewH:     30,
			overscan:  0,
			wantStart: 0,
			wantEnd:   1,
		},
		{
			name:      "far negative scroll entirely above zero returns empty",
			rows:      threeRows,
			scrollY:   -50,
			viewH:     30,
			overscan:  0,
			wantStart: 0,
			wantEnd:   0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var bounds func(int) (float32, float32)
			if !tc.nilBounds {
				bounds = boundsOf(tc.rows)
			}
			gotStart, gotEnd := VisibleRange(len(tc.rows), bounds, tc.scrollY, tc.viewH, tc.overscan)
			if gotStart != tc.wantStart || gotEnd != tc.wantEnd {
				t.Fatalf("VisibleRange() = [%d, %d), want [%d, %d)", gotStart, gotEnd, tc.wantStart, tc.wantEnd)
			}
		})
	}
}

func TestClampScrollY(t *testing.T) {
	cases := []struct {
		name     string
		scrollY  float32
		contentH float32
		viewH    float32
		want     float32
	}{
		{name: "in range", scrollY: 15, contentH: 100, viewH: 30, want: 15},
		{name: "negative scroll clamped to zero", scrollY: -20, contentH: 100, viewH: 30, want: 0},
		{name: "above maxScroll clamped", scrollY: 95, contentH: 100, viewH: 30, want: 70},
		{name: "content shorter than viewport", scrollY: 10, contentH: 20, viewH: 30, want: 0},
		{name: "negative contentH and viewH safe", scrollY: 10, contentH: -5, viewH: -10, want: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ClampScrollY(tc.scrollY, tc.contentH, tc.viewH); got != tc.want {
				t.Fatalf("ClampScrollY(%v, %v, %v) = %v, want %v", tc.scrollY, tc.contentH, tc.viewH, got, tc.want)
			}
		})
	}
}

func TestScrollOffsetForRow(t *testing.T) {
	cases := []struct {
		name      string
		rowTop    float32
		rowBottom float32
		scrollY   float32
		viewH     float32
		contentH  float32
		want      float32
	}{
		// 规格固定矩阵：viewH=30, scrollY=10, contentH=100（合法区间 [0, 70]）。
		{
			name:      "already visible row keeps current offset",
			rowTop:    12,
			rowBottom: 20,
			scrollY:   10,
			viewH:     30,
			contentH:  100,
			want:      10,
		},
		{
			name:      "row above viewport aligns top edge",
			rowTop:    2,
			rowBottom: 9,
			scrollY:   10,
			viewH:     30,
			contentH:  100,
			want:      2,
		},
		{
			name:      "row below viewport aligns bottom edge",
			rowTop:    45,
			rowBottom: 55,
			scrollY:   10,
			viewH:     30,
			contentH:  100,
			want:      25,
		},
		{
			name:      "exact viewport match needs no scroll",
			rowTop:    10,
			rowBottom: 40,
			scrollY:   10,
			viewH:     30,
			contentH:  100,
			want:      10,
		},
		{
			name:      "partially above viewport aligns top",
			rowTop:    5,
			rowBottom: 25,
			scrollY:   10,
			viewH:     30,
			contentH:  100,
			want:      5,
		},
		{
			name:      "partially below viewport aligns bottom",
			rowTop:    35,
			rowBottom: 50,
			scrollY:   10,
			viewH:     30,
			contentH:  100,
			want:      20,
		},
		{
			name:      "taller than viewport spanning both edges prefers top edge",
			rowTop:    10,
			rowBottom: 60,
			scrollY:   20,
			viewH:     30,
			contentH:  100,
			want:      10,
		},
		{
			name:      "taller than viewport aligned at top scrolls to bottom edge",
			rowTop:    10,
			rowBottom: 60,
			scrollY:   10,
			viewH:     30,
			contentH:  100,
			want:      30,
		},
		{
			name:      "taller than viewport starting inside viewport scrolls to bottom edge",
			rowTop:    10,
			rowBottom: 60,
			scrollY:   0,
			viewH:     30,
			contentH:  100,
			want:      30,
		},
		{
			name:      "taller than viewport above current offset aligns top edge",
			rowTop:    10,
			rowBottom: 60,
			scrollY:   50,
			viewH:     30,
			contentH:  100,
			want:      10,
		},
		{
			name:      "negative scrollY clamped before visibility check",
			rowTop:    12,
			rowBottom: 20,
			scrollY:   -20,
			viewH:     30,
			contentH:  100,
			want:      0,
		},
		{
			name:      "overflow scrollY clamped before visibility check",
			rowTop:    75,
			rowBottom: 90,
			scrollY:   200,
			viewH:     30,
			contentH:  100,
			want:      70,
		},
		{
			name:      "overflow scrollY scrolls back up to upper row",
			rowTop:    12,
			rowBottom: 20,
			scrollY:   200,
			viewH:     30,
			contentH:  100,
			want:      12,
		},
		{
			name:      "row exceeding content bottom clamps to maxScroll",
			rowTop:    85,
			rowBottom: 120,
			scrollY:   10,
			viewH:     30,
			contentH:  100,
			want:      70,
		},
		{
			name:      "content shorter than viewport always clamps to zero",
			rowTop:    5,
			rowBottom: 18,
			scrollY:   10,
			viewH:     30,
			contentH:  20,
			want:      0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ScrollOffsetForRow(tc.rowTop, tc.rowBottom, tc.scrollY, tc.viewH, tc.contentH)
			if got != tc.want {
				t.Fatalf("ScrollOffsetForRow([%v,%v), scrollY=%v, viewH=%v, contentH=%v) = %v, want %v",
					tc.rowTop, tc.rowBottom, tc.scrollY, tc.viewH, tc.contentH, got, tc.want)
			}
		})
	}
}

func makeVariableHeightRows(n int) ([]rowSpan, float32) {
	rows := make([]rowSpan, n)
	var y float32
	for i := range n {
		var h float32 = 28
		var gap float32 = 2
		switch {
		case i%25 == 0:
			h = 24 // 分组头
			gap = 0
		case i%25 == 1:
			gap = 0
		case i%7 == 0:
			h = 34 // 不等高行
		}
		y += gap
		rows[i] = rowSpan{top: y, bottom: y + h}
		y += h
	}
	return rows, y
}

func TestVisibleRangeLargeListLogarithmicReadsAndZeroAlloc(t *testing.T) {
	const totalRows = 10_000
	rows, totalH := makeVariableHeightRows(totalRows)
	// 两次标准二分查找，每次至多 ceil(log2(n+1)) 次比较。
	maxAllowedReads := 2 * bits.Len(uint(totalRows))

	offsets := []float32{0, 128, totalH * 0.25, totalH * 0.5, totalH * 0.75, totalH - 360, totalH}
	for _, scrollY := range offsets {
		reads := 0
		gotStart, gotEnd := VisibleRange(totalRows, func(i int) (float32, float32) {
			reads++
			return rows[i].top, rows[i].bottom
		}, scrollY, 371, 56)

		wantStart, wantEnd := linearVisibleRange(rows, scrollY, 371, 56)
		if gotStart != wantStart || gotEnd != wantEnd {
			t.Fatalf("scrollY=%.1f: VisibleRange = [%d, %d), linear want [%d, %d)",
				scrollY, gotStart, gotEnd, wantStart, wantEnd)
		}
		if reads > maxAllowedReads {
			t.Fatalf("scrollY=%.1f: bounds reads = %d, exceeds O(log n) upper bound %d",
				scrollY, reads, maxAllowedReads)
		}
		t.Logf("scrollY=%.1f visible=[%d,%d) reads=%d (O(log n) limit=%d)",
			scrollY, gotStart, gotEnd, reads, maxAllowedReads)
	}

	smallRows, _ := makeVariableHeightRows(10)
	smallAllocs := testing.AllocsPerRun(100, func() {
		_, _ = VisibleRange(len(smallRows), func(i int) (float32, float32) {
			return smallRows[i].top, smallRows[i].bottom
		}, 40, 371, 56)
	})
	largeAllocs := testing.AllocsPerRun(100, func() {
		_, _ = VisibleRange(len(rows), func(i int) (float32, float32) {
			return rows[i].top, rows[i].bottom
		}, totalH*0.5, 371, 56)
	})
	t.Logf("AllocsPerRun: 10 rows=%.1f, 10000 rows=%.1f", smallAllocs, largeAllocs)
	if smallAllocs != 0 || largeAllocs != 0 {
		t.Fatalf("expected 0 allocs/op without copying rows slice, got small=%.1f large=%.1f", smallAllocs, largeAllocs)
	}
}
