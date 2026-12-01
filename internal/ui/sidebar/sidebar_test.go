package sidebar

import (
	"testing"
	"time"

	"plume/internal/ui/design"
)

func TestWidthFor(t *testing.T) {
	w, maxW := WidthFor(0, 1240)
	if w != design.SidebarDefaultWidth || maxW != design.SidebarMaxWidth {
		t.Fatalf("默认宽度计算异常：w=%v maxW=%v", w, maxW)
	}
	// 窄窗只夹显示宽度。
	w, maxW = WidthFor(400, 760)
	if w != 340 || maxW != 340 {
		t.Fatalf("760px 窄窗应夹到 340：w=%v maxW=%v", w, maxW)
	}
	// 极窄窗不低于 SidebarMinWidth。
	w, maxW = WidthFor(300, 500)
	if w != design.SidebarMinWidth || maxW != design.SidebarMinWidth {
		t.Fatalf("极窄窗不应低于最小值：w=%v maxW=%v", w, maxW)
	}
}

func TestSessionAge(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.Local)
	cases := []struct {
		at   time.Time
		want string
	}{
		{now.Add(-10 * time.Second), "刚刚"},
		{now.Add(-5 * time.Minute), "5 分钟"},
		{now.Add(-3 * time.Hour), "3 小时"},
		{now.Add(-2 * 24 * time.Hour), "2 天"},
		{time.Date(2026, 10, 5, 9, 0, 0, 0, time.Local), "10月5日"},
		{time.Date(2025, 11, 1, 9, 0, 0, 0, time.Local), "2025年11月"},
	}
	for _, tc := range cases {
		if got := SessionAge(tc.at, now); got != tc.want {
			t.Fatalf("SessionAge(%v) = %q, want %q", tc.at, got, tc.want)
		}
	}
}
