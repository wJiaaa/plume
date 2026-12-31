// mermaid_gantt.go 解析 gantt 甘特图：按真实日期、依赖和时长算出每个任务的起止时间。
//
// 任何看不懂的日期、时长或依赖都返回错误，由界面显示源码；排期图宁可不画，也不能画错。
package diagram

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	maxGanttTasks = 300
	maxGanttSpan  = 200 * 366 * 24 * time.Hour
	// maxGanttExcludedDays 限制顺延天数，避免排除项覆盖每一天时停不下来。
	maxGanttExcludedDays = 5000
)

type ganttTask struct {
	section, name string
	start, end    time.Time
	done, crit    bool
	milestone     bool
}

type ganttChart struct {
	title string
	tasks []ganttTask
}

// ganttDraft 是还没算出起止时间的任务。
type ganttDraft struct {
	task       ganttTask
	id         string
	startSpec  string // 空表示接着上一个任务
	endSpec    string
	start, end time.Time
	resolved   bool
}

type ganttCalendar struct {
	layout       string
	inclusiveEnd bool
	weekendStart time.Weekday
	skipWeekend  bool
	skipWeekdays map[time.Weekday]bool
	skipDates    map[string]bool
	keepDates    map[string]bool
}

var (
	ganttTags = []string{"active", "done", "crit", "milestone", "vert"}
	// ganttIgnored 只影响外观，忽略它们不会让排期失真。
	ganttIgnored = []string{"axisFormat", "tickInterval", "todayMarker", "weekday", "topAxis", "displayMode", "accTitle:", "accDescr:"}

	ganttDurationRe = regexp.MustCompile(`^(\d+(?:\.\d+)?)(ms|s|m|h|d|w|M|y)$`)
	ganttTokenRe    = regexp.MustCompile(`YYYY|YY|MM|M|DD|D|HH|H|mm|m|ss|s|SSS|[A-Za-z]+`)
	ganttTokens     = map[string]string{
		"YYYY": "2006", "YY": "06", "MM": "01", "M": "1", "DD": "02", "D": "2",
		"HH": "15", "H": "15", "mm": "04", "m": "4", "ss": "05", "s": "5", "T": "T",
	}
	ganttWeekdays = map[string]time.Weekday{
		"sunday": time.Sunday, "monday": time.Monday, "tuesday": time.Tuesday, "wednesday": time.Wednesday,
		"thursday": time.Thursday, "friday": time.Friday, "saturday": time.Saturday,
	}
)

func parseGanttChart(lines []string) (*ganttChart, error) {
	gc := &ganttChart{}
	cal := &ganttCalendar{
		layout: "2006-01-02", weekendStart: time.Saturday,
		skipWeekdays: map[time.Weekday]bool{}, skipDates: map[string]bool{}, keepDates: map[string]bool{},
	}
	// 日期格式写在哪一行都对全图生效，所以先读完设置再读任务。
	rest, err := cal.readSettings(lines)
	if err != nil {
		return nil, err
	}
	var drafts []*ganttDraft
	ids := map[string]*ganttDraft{}
	section := ""
	for _, line := range rest {
		if title, ok := strings.CutPrefix(line, "title "); ok {
			gc.title = sanitizeMermaidLabel(title)
			continue
		}
		if name, ok := strings.CutPrefix(line, "section "); ok {
			section = sanitizeMermaidLabel(name)
			continue
		}
		d, err := parseGanttTask(line)
		if err != nil {
			return nil, err
		}
		d.task.section = section
		if d.id != "" {
			if ids[d.id] != nil {
				return nil, fmt.Errorf("gantt: duplicate task id %q", d.id)
			}
			ids[d.id] = d
		}
		if drafts = append(drafts, d); len(drafts) > maxGanttTasks {
			return nil, errors.New("gantt: too many tasks")
		}
	}
	if len(drafts) == 0 {
		return nil, errors.New("gantt chart has no tasks")
	}
	if err := cal.schedule(drafts, ids); err != nil {
		return nil, err
	}
	first, last := drafts[0].start, drafts[0].end
	for _, d := range drafts {
		d.task.start, d.task.end = d.start, d.end
		gc.tasks = append(gc.tasks, d.task)
		if d.start.Before(first) {
			first = d.start
		}
		if d.end.After(last) {
			last = d.end
		}
	}
	if last.Sub(first) > maxGanttSpan {
		return nil, errors.New("gantt: time span is too long")
	}
	return gc, nil
}

func (c *ganttCalendar) readSettings(lines []string) (rest []string, err error) {
	for _, line := range lines {
		word, value, _ := strings.Cut(line, " ")
		if word == "dateFormat" {
			if c.layout, err = ganttLayout(strings.TrimSpace(value)); err != nil {
				return nil, err
			}
		}
	}
	for _, line := range lines {
		word, value, _ := strings.Cut(line, " ")
		value = strings.TrimSpace(value)
		switch {
		case word == "dateFormat" || slices.Contains(ganttIgnored, word):
		case word == "inclusiveEndDates":
			c.inclusiveEnd = true
		case word == "weekend":
			day, ok := ganttWeekdays[strings.ToLower(value)]
			if !ok {
				return nil, fmt.Errorf("gantt: unknown weekend %q", value)
			}
			c.weekendStart = day
		case word == "excludes" || word == "includes":
			if err := c.readDays(word, value); err != nil {
				return nil, err
			}
		default:
			rest = append(rest, line)
		}
	}
	return rest, nil
}

func (c *ganttCalendar) readDays(word, value string) error {
	for _, item := range strings.FieldsFunc(value, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' }) {
		lower := strings.ToLower(item)
		day, isWeekday := ganttWeekdays[lower]
		date, dateErr := time.Parse(c.layout, item)
		if dateErr != nil {
			date, dateErr = time.Parse(time.DateOnly, item)
		}
		switch {
		case word == "excludes" && lower == "weekends":
			c.skipWeekend = true
		case word == "excludes" && isWeekday:
			c.skipWeekdays[day] = true
		case dateErr != nil:
			return fmt.Errorf("gantt: unknown %s item %q", word, item)
		case word == "excludes":
			c.skipDates[date.Format(time.DateOnly)] = true
		default:
			c.keepDates[date.Format(time.DateOnly)] = true
		}
	}
	return nil
}

func (c *ganttCalendar) excluded(day time.Time) bool {
	key := day.Format(time.DateOnly)
	if c.keepDates[key] {
		return false
	}
	weekend := day.Weekday() == c.weekendStart || day.Weekday() == (c.weekendStart+1)%7
	return (c.skipWeekend && weekend) || c.skipWeekdays[day.Weekday()] || c.skipDates[key]
}

// ganttLayout 把 dateFormat 的 dayjs 记号换成 Go 时间格式，出现不支持的记号时返回错误。
func ganttLayout(format string) (string, error) {
	if format == "" {
		return "", errors.New("gantt: empty dateFormat")
	}
	var bad string
	layout := ganttTokenRe.ReplaceAllStringFunc(format, func(tok string) string {
		if goTok, ok := ganttTokens[tok]; ok {
			return goTok
		}
		bad = tok
		return tok
	})
	if bad != "" {
		return "", fmt.Errorf("gantt: unsupported dateFormat token %q", bad)
	}
	return layout, nil
}

func parseGanttTask(line string) (*ganttDraft, error) {
	name, meta, ok := strings.Cut(line, ":")
	d := &ganttDraft{task: ganttTask{name: sanitizeMermaidLabel(name)}}
	if !ok || d.task.name == "" {
		return nil, fmt.Errorf("gantt: unrecognized line %q", line)
	}
	var fields []string
	for _, f := range strings.Split(meta, ",") {
		fields = append(fields, strings.TrimSpace(f))
	}
	for len(fields) > 0 && slices.Contains(ganttTags, fields[0]) {
		switch fields[0] {
		case "done":
			d.task.done = true
		case "crit":
			d.task.crit = true
		case "milestone", "vert":
			d.task.milestone = true
		}
		fields = fields[1:]
	}
	switch len(fields) {
	case 1:
		d.endSpec = fields[0]
	case 2:
		d.startSpec, d.endSpec = fields[0], fields[1]
	case 3:
		d.id, d.startSpec, d.endSpec = fields[0], fields[1], fields[2]
	default:
		return nil, fmt.Errorf("gantt: task %q has %d fields", d.task.name, len(fields))
	}
	if d.endSpec == "" || (len(fields) > 1 && d.startSpec == "") {
		return nil, fmt.Errorf("gantt: task %q misses its dates", d.task.name)
	}
	return d, nil
}

// schedule 反复推算，直到所有任务都有起止时间；依赖可以写在被依赖的任务前面，循环或缺失的依赖返回错误。
func (c *ganttCalendar) schedule(drafts []*ganttDraft, ids map[string]*ganttDraft) error {
	for left := len(drafts); left > 0; {
		progressed := false
		for i, d := range drafts {
			if d.resolved {
				continue
			}
			var prev *ganttDraft
			if i > 0 {
				prev = drafts[i-1]
			}
			ready, err := c.resolve(d, prev, ids)
			if err != nil {
				return fmt.Errorf("gantt: task %q: %w", d.task.name, err)
			}
			if ready {
				d.resolved, progressed = true, true
				left--
			}
		}
		if !progressed {
			return errors.New("gantt: circular task dependencies")
		}
	}
	return nil
}

func (c *ganttCalendar) resolve(d, prev *ganttDraft, ids map[string]*ganttDraft) (ready bool, err error) {
	switch refs, isRef := strings.CutPrefix(d.startSpec, "after "); {
	case d.startSpec == "":
		if prev == nil {
			return false, errors.New("first task has no start date")
		}
		if !prev.resolved {
			return false, nil
		}
		d.start = prev.end
	case isRef:
		var ok bool
		if d.start, ok, err = ganttRefTime(refs, ids, func(t *ganttDraft) time.Time { return t.end }, time.Time.After); !ok || err != nil {
			return false, err
		}
	default:
		if d.start, err = time.Parse(c.layout, d.startSpec); err != nil {
			return false, err
		}
	}
	refs, isRef := strings.CutPrefix(d.endSpec, "until ")
	amount := ganttDurationRe.FindStringSubmatch(d.endSpec)
	switch {
	case isRef:
		var ok bool
		if d.end, ok, err = ganttRefTime(refs, ids, func(t *ganttDraft) time.Time { return t.start }, time.Time.Before); !ok || err != nil {
			return false, err
		}
	case amount != nil:
		if d.end, err = addGanttDuration(d.start, amount[1], amount[2]); err != nil {
			return false, err
		}
		if d.end, err = c.postpone(d.start, d.end); err != nil {
			return false, err
		}
	default:
		if d.end, err = time.Parse(c.layout, d.endSpec); err != nil {
			return false, err
		}
		if c.inclusiveEnd {
			d.end = d.end.AddDate(0, 0, 1)
		}
	}
	if d.end.Before(d.start) {
		return false, errors.New("ends before it starts")
	}
	return true, nil
}

// ganttRefTime 取一组任务里最晚的结束或最早的开始；有任务还没算出来时 ok 为 false。
func ganttRefTime(refs string, ids map[string]*ganttDraft, pick func(*ganttDraft) time.Time, better func(a, b time.Time) bool) (at time.Time, ok bool, err error) {
	names := strings.Fields(refs)
	if len(names) == 0 {
		return at, false, errors.New("dependency has no task id")
	}
	for i, id := range names {
		dep := ids[id]
		if dep == nil {
			return at, false, fmt.Errorf("unknown task id %q", id)
		}
		if !dep.resolved {
			return at, false, nil
		}
		if t := pick(dep); i == 0 || better(t, at) {
			at = t
		}
	}
	return at, true, nil
}

func addGanttDuration(start time.Time, number, unit string) (time.Time, error) {
	n, err := strconv.ParseFloat(number, 64)
	if err != nil || n > 1e6 {
		return start, fmt.Errorf("duration %s%s is out of range", number, unit)
	}
	if unit == "M" || unit == "y" {
		months := n
		if unit == "y" {
			months = n * 12
		}
		if months != float64(int(months)) || months > 12*200 {
			return start, fmt.Errorf("duration %s%s is not a whole number of months", number, unit)
		}
		moved := start.AddDate(0, int(months), 0)
		if moved.Day() != start.Day() {
			moved = moved.AddDate(0, 0, -moved.Day()) // 目标月没有这一天时落在月末
		}
		return moved, nil
	}
	base := map[string]time.Duration{
		"ms": time.Millisecond, "s": time.Second, "m": time.Minute, "h": time.Hour, "d": 24 * time.Hour, "w": 7 * 24 * time.Hour,
	}[unit]
	if length := n * float64(base); length <= float64(maxGanttSpan) {
		return start.Add(time.Duration(length)), nil
	}
	return start, fmt.Errorf("duration %s%s is too long", number, unit)
}

// postpone 按排除的日子顺延按时长写的任务，规则与 Mermaid 一致：从次日起每遇到一个排除日就多加一天。
func (c *ganttCalendar) postpone(start, end time.Time) (time.Time, error) {
	if !c.skipWeekend && len(c.skipWeekdays) == 0 && len(c.skipDates) == 0 {
		return end, nil
	}
	skipped := 0
	for day := start.AddDate(0, 0, 1); !day.After(end); day = day.AddDate(0, 0, 1) {
		if !c.excluded(day) {
			continue
		}
		end = end.AddDate(0, 0, 1)
		if skipped++; skipped > maxGanttExcludedDays {
			return end, errors.New("every day is excluded")
		}
	}
	return end, nil
}
