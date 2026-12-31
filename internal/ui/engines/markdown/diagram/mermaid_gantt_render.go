// mermaid_gantt_render.go 把算好起止时间的甘特图排成带时间轴的 SVG，横向位置与真实时间成正比。
package diagram

import (
	"fmt"
	"math"
	"strings"
	"time"
)

const (
	ganttPad       = 20.0
	ganttBarArea   = 380.0
	ganttRowHeight = 28.0
	ganttSection   = 26.0
	ganttAxis      = 24.0
	ganttLabelMin  = 96.0
	ganttLabelMax  = 200.0
	ganttFont      = 12.0
	ganttAxisFont  = 10.5
	ganttDiamond   = 6.0
	ganttMinBar    = 3.0
	ganttMaxTicks  = 9
)

type ganttTick struct {
	at    time.Time
	x     float64
	label string
}

type ganttBar struct {
	task    ganttTask
	x, y, w float64 // 里程碑的 x 是菱形中心
}

type ganttHeading struct {
	text string
	y    float64
}

type ganttLayoutResult struct {
	labelW, top, width, height float64
	bars                       []ganttBar
	headings                   []ganttHeading
	ticks                      []ganttTick
}

func layoutGantt(gc *ganttChart) ganttLayoutResult {
	first, last := gc.tasks[0].start, gc.tasks[0].end
	labelW := ganttLabelMin
	for _, t := range gc.tasks {
		if t.start.Before(first) {
			first = t.start
		}
		if t.end.After(last) {
			last = t.end
		}
		labelW = max(labelW, estimateTextWidth(t.name, ganttFont, false)+14)
	}
	if !last.After(first) {
		// 只有一个时间点时前后各留半天，让它落在中间。
		first, last = first.Add(-12*time.Hour), last.Add(12*time.Hour)
	}
	out := ganttLayoutResult{labelW: min(labelW, ganttLabelMax), top: ganttPad}
	if gc.title != "" {
		out.top += 26
	}
	x0 := ganttPad + out.labelW + ganttDiamond
	at := func(t time.Time) float64 {
		return x0 + float64(t.Sub(first))/float64(last.Sub(first))*ganttBarArea
	}
	y, section := out.top+ganttAxis, ""
	for i, t := range gc.tasks {
		if t.section != "" && (i == 0 || t.section != section) {
			out.headings = append(out.headings, ganttHeading{text: t.section, y: y})
			y += ganttSection
		}
		section = t.section
		bar := ganttBar{task: t, x: at(t.start), y: y}
		if t.milestone {
			bar.x = (at(t.start) + at(t.end)) / 2
		} else {
			bar.w = max(ganttMinBar, at(t.end)-bar.x)
		}
		out.bars = append(out.bars, bar)
		y += ganttRowHeight
	}
	out.ticks = ganttTicks(first, last, x0, ganttBarArea)
	out.width = x0 + ganttBarArea + ganttDiamond + ganttPad
	out.height = y + ganttPad
	return out
}

// ganttStep 是一种刻度间隔：months 为 0 时按 span 递增，否则按自然月。
type ganttStep struct {
	span   time.Duration
	months int
}

var ganttSteps = []ganttStep{
	{span: time.Second}, {span: 5 * time.Second}, {span: 15 * time.Second}, {span: time.Minute}, {span: 5 * time.Minute},
	{span: 15 * time.Minute}, {span: 30 * time.Minute}, {span: time.Hour}, {span: 3 * time.Hour}, {span: 6 * time.Hour},
	{span: 12 * time.Hour}, {span: 24 * time.Hour}, {span: 2 * 24 * time.Hour}, {span: 7 * 24 * time.Hour}, {span: 14 * 24 * time.Hour},
	{months: 1}, {months: 3}, {months: 6}, {months: 12}, {months: 24}, {months: 60}, {months: 120}, {months: 600},
}

// ganttTicks 选出文字互不重叠的最细刻度；跨度太短、对不上任何整点时用起止两端。
func ganttTicks(first, last time.Time, x0, width float64) []ganttTick {
	total := float64(last.Sub(first))
	place := func(t time.Time, label string) ganttTick {
		return ganttTick{at: t, x: x0 + float64(t.Sub(first))/total*width, label: label}
	}
	for _, step := range ganttSteps {
		unit := step.span
		if step.months > 0 {
			unit = time.Duration(step.months) * 30 * 24 * time.Hour
		}
		if total/float64(unit) > ganttMaxTicks+1 {
			continue
		}
		layout := ganttTickLayout(step, first, last)
		var ticks []ganttTick
		for t := step.floor(first); !t.After(last); t = step.next(t) {
			if !t.Before(first) {
				ticks = append(ticks, place(t, t.Format(layout)))
			}
		}
		if len(ticks) >= 2 && len(ticks) <= ganttMaxTicks && ganttTicksFit(ticks) {
			return ticks
		}
	}
	layout := "2006-01-02"
	if last.Sub(first) < 24*time.Hour {
		layout = "15:04:05"
	}
	return []ganttTick{place(first, first.Format(layout)), place(last, last.Format(layout))}
}

func ganttTicksFit(ticks []ganttTick) bool {
	for i := 1; i < len(ticks); i++ {
		if ticks[i].x-ticks[i-1].x < estimateTextWidth(ticks[i-1].label, ganttAxisFont, false)+10 {
			return false
		}
	}
	return true
}

func (s ganttStep) floor(t time.Time) time.Time {
	day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	switch {
	case s.months >= 12:
		years := s.months / 12
		return time.Date(t.Year()-t.Year()%years, 1, 1, 0, 0, 0, 0, time.UTC)
	case s.months > 0:
		month := (int(t.Month())-1)/s.months*s.months + 1
		return time.Date(t.Year(), time.Month(month), 1, 0, 0, 0, 0, time.UTC)
	case s.span >= 7*24*time.Hour:
		return day.AddDate(0, 0, -(int(day.Weekday())+6)%7) // 周从周一起
	case s.span >= 24*time.Hour:
		return day
	default:
		return day.Add(t.Sub(day).Truncate(s.span))
	}
}

func (s ganttStep) next(t time.Time) time.Time {
	if s.months > 0 {
		return t.AddDate(0, s.months, 0)
	}
	return t.Add(s.span)
}

func ganttTickLayout(step ganttStep, first, last time.Time) string {
	sameDay := first.Format(time.DateOnly) == last.Format(time.DateOnly)
	switch {
	case step.months >= 12:
		return "2006"
	case step.months > 0:
		return "2006-01"
	case step.span >= 24*time.Hour:
		if first.Year() != last.Year() {
			return "2006-01-02"
		}
		return "01-02"
	case step.span < time.Minute:
		return "15:04:05"
	case sameDay:
		return "15:04"
	default:
		return "01-02 15:04"
	}
}

func renderGanttSVG(gc *ganttChart, pal MermaidPalette) (string, float64, float64) {
	l := layoutGantt(gc)
	var sb strings.Builder
	sb.Grow(2048 + len(l.bars)*320)
	text := func(x, y, size float64, extra, fill, s string) {
		fmt.Fprintf(&sb, `<text x="%s" y="%s" font-family="sans-serif" font-size="%s"%s fill="%s">%s</text>`,
			fmtF(x), fmtF(y), fmtF(size), extra, fill, escapeXML(s))
	}
	fmt.Fprintf(&sb, `<svg xmlns="http://www.w3.org/2000/svg" width="%[1]s" height="%[2]s" viewBox="0 0 %[1]s %[2]s">`, fmtF(l.width), fmtF(l.height))
	fmt.Fprintf(&sb, `<rect x="0" y="0" width="%s" height="%s" rx="10" fill="%s"/>`, fmtF(l.width), fmtF(l.height), pal.Surface)
	if gc.title != "" {
		text(ganttPad, ganttPad+13, 14, ` font-weight="600"`, pal.Text, gc.title)
	}
	for _, tick := range l.ticks {
		fmt.Fprintf(&sb, `<line x1="%[1]s" y1="%[2]s" x2="%[1]s" y2="%[3]s" stroke="%[4]s" stroke-width="0.8"/>`,
			fmtF(tick.x), fmtF(l.top+ganttAxis-6), fmtF(l.height-ganttPad), pal.Border)
		half := estimateTextWidth(tick.label, ganttAxisFont, false) / 2
		text(math.Min(tick.x-half, l.width-ganttPad/2-2*half), l.top+10, ganttAxisFont, "", pal.Muted, tick.label)
	}
	for _, h := range l.headings {
		text(ganttPad, h.y+17, 11, ` font-weight="600"`, pal.Muted, h.text)
	}
	for _, b := range l.bars {
		text(ganttPad, b.y+18, ganttFont, "", pal.Text, truncateToWidth(b.task.name, l.labelW-10, ganttFont))
		fill, opacity := pal.Series[0], ""
		if b.task.crit {
			fill = pal.Series[4]
		}
		if b.task.done {
			opacity = ` fill-opacity="0.45"`
		}
		if b.task.milestone {
			cx, cy, r := b.x, b.y+ganttRowHeight/2, ganttDiamond
			fmt.Fprintf(&sb, `<path d="M%s %sL%s %sL%s %sL%s %sZ" fill="%s"%s/>`,
				fmtF(cx), fmtF(cy-r), fmtF(cx+r), fmtF(cy), fmtF(cx), fmtF(cy+r), fmtF(cx-r), fmtF(cy), fill, opacity)
			continue
		}
		fmt.Fprintf(&sb, `<rect x="%s" y="%s" width="%s" height="14" rx="%s" fill="%s"%s/>`,
			fmtF(b.x), fmtF(b.y+7), fmtF(b.w), fmtF(math.Min(4, b.w/2)), fill, opacity)
	}
	sb.WriteString(`</svg>`)
	return sb.String(), l.width, l.height
}

func truncateToWidth(s string, width, size float64) string {
	if estimateTextWidth(s, size, false) <= width {
		return s
	}
	runes := []rune(s)
	for len(runes) > 1 && estimateTextWidth(string(runes)+"…", size, false) > width {
		runes = runes[:len(runes)-1]
	}
	return strings.TrimSpace(string(runes)) + "…"
}
