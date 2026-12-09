// panel_plan_detail_overview.go 提供统一计划的轻量纯统计汇总与耗时格式化辅助。
package plan

import (
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	corewf "plume/internal/core/agent/workflow"
	"plume/internal/ui/tokens/theme"
)

func buildDraftModeTab(key string, labelFn func() string, activeFn func() bool, onClick func()) {
	pal := theme.Reader()
	btn := ui.ButtonBase().Key(key).Label(labelFn).Style(
		s.Height(theme.HeightXS), s.Padding(0, 8),
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true), s.Cursor(s.CursorPointer),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			if activeFn() {
				return s.Of(
					s.Radius(cur.RXS), s.Background(cur.Float), s.TextColor(cur.Ink),
					s.BorderWidth(1), s.BorderColor(cur.LineSoft), theme.HoverAttr(cur.Animating),
				)
			}
			return s.Of(
				s.Radius(cur.RXS), s.Background(s.Transparent), s.TextColor(cur.InkMuted),
				s.Hover(s.Background(cur.CardHover), s.TextColor(cur.Ink)), theme.HoverAttr(cur.Animating),
			)
		}),
	)
	btn.Children(func() {
		ui.Text(labelFn).Style(s.FontSize(theme.FontLabel), s.SingleLine(true))
	})
	btn.OnClick(onClick)
}

func buildDraftInputShell(pal ui.Reader[theme.Palette], padY, padX float32, child func()) {
	ui.Box().Style(
		s.Grow(1), s.MinWidth(0), s.Width(s.Fill), s.Padding(padY, padX), s.BorderWidth(1),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			return s.Of(
				s.Radius(cur.RSM), s.Background(cur.Input), s.BorderColor(cur.Line),
				s.FocusWithin(s.BorderColor(cur.Accent)), theme.HoverAttr(cur.Animating),
			)
		}),
	).Children(child)
}

func computePlanCounts(plan *corewf.UnifiedPlan) (done, skipped, failed, total, totalSec int) {
	if plan == nil {
		return 0, 0, 0, 0, 0
	}
	total = len(plan.Steps)
	for _, st := range plan.Steps {
		switch st.State {
		case corewf.TodoCompleted:
			done++
		case corewf.TodoSkipped:
			skipped++
		case corewf.TodoFailed:
			failed++
		}
		if st.DurationSec > 0 {
			totalSec += st.DurationSec
		}
	}
	if plan.Report != nil {
		if plan.Report.TotalDurationSec > totalSec {
			totalSec = plan.Report.TotalDurationSec
		}
		if done == 0 && skipped == 0 && failed == 0 {
			done, skipped, failed = plan.Report.CompletedCount, plan.Report.SkippedCount, plan.Report.FailedCount
		}
	}
	return
}

func collectAllPlanFiles(plan *corewf.UnifiedPlan) []string {
	if plan == nil {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	add := func(f string) {
		if clean := strings.TrimSpace(f); clean != "" && !seen[clean] {
			seen[clean] = true
			out = append(out, clean)
		}
	}
	if plan.Report != nil {
		for _, f := range plan.Report.FilesChanged {
			add(f)
		}
	}
	for _, st := range plan.Steps {
		for _, f := range st.Files {
			add(f)
		}
	}
	return slices.Clip(out)
}

func formatPlanDuration(sec int) string {
	if sec <= 0 {
		return ""
	}
	if sec < 60 {
		return fmt.Sprintf("%ds", sec)
	}
	mins, rem := sec/60, sec%60
	if mins < 60 {
		if rem == 0 {
			return fmt.Sprintf("%dm", mins)
		}
		return fmt.Sprintf("%dm %ds", mins, rem)
	}
	return fmt.Sprintf("%dh %02dm", mins/60, mins%60)
}
