// cron.go 实现 5 字段本地时间 Cron 纯手工解析器（含 JAN-DEC/SUN-SAT 与 vixie 日/周取或语义）以及人话频率翻译（非整除保留原式）。
package wakeups

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// CronSpec 表示已解析的 5 字段（分/时/日/月/周）Cron 表达式。
type CronSpec struct {
	Raw      string
	Minute   [60]bool
	Hour     [24]bool
	Day      [32]bool // 1..31
	Month    [13]bool // 1..12
	Weekday  [7]bool  // 0=Sun..6=Sat
	DayAny   bool
	WeekAny  bool
	FieldRaw [5]string
}

var monthNames = map[string]int{
	"JAN": 1, "FEB": 2, "MAR": 3, "APR": 4, "MAY": 5, "JUN": 6,
	"JUL": 7, "AUG": 8, "SEP": 9, "OCT": 10, "NOV": 11, "DEC": 12,
}

var weekdayNames = map[string]int{
	"SUN": 0, "MON": 1, "TUE": 2, "WED": 3, "THU": 4, "FRI": 5, "SAT": 6,
}

// ParseCron 解析标准 5 字段本地时间 cron；明确拒绝 L/W/?/@macro 等非标准扩展。
func ParseCron(expr string) (*CronSpec, error) {
	trimmed := strings.TrimSpace(expr)
	if trimmed == "" {
		return nil, fmt.Errorf("empty cron expression")
	}
	if strings.HasPrefix(trimmed, "@") {
		return nil, fmt.Errorf("cron macros such as %q are not supported; use 5 fields (min hour dom mon dow)", trimmed)
	}
	if strings.ContainsAny(trimmed, "?LW#") {
		return nil, fmt.Errorf("unsupported cron token (?/L/W/#) in %q", trimmed)
	}
	fields := strings.Fields(trimmed)
	if len(fields) != 5 {
		return nil, fmt.Errorf("cron expression must have exactly 5 fields (got %d): %q", len(fields), trimmed)
	}

	spec := &CronSpec{
		Raw:     strings.Join(fields, " "),
		DayAny:  fields[2] == "*",
		WeekAny: fields[4] == "*",
	}
	copy(spec.FieldRaw[:], fields)

	if err := parseCronField(fields[0], 0, 59, nil, func(v int) { spec.Minute[v] = true }); err != nil {
		return nil, fmt.Errorf("invalid minute field %q: %w", fields[0], err)
	}
	if err := parseCronField(fields[1], 0, 23, nil, func(v int) { spec.Hour[v] = true }); err != nil {
		return nil, fmt.Errorf("invalid hour field %q: %w", fields[1], err)
	}
	if err := parseCronField(fields[2], 1, 31, nil, func(v int) { spec.Day[v] = true }); err != nil {
		return nil, fmt.Errorf("invalid day-of-month field %q: %w", fields[2], err)
	}
	if err := parseCronField(fields[3], 1, 12, monthNames, func(v int) { spec.Month[v] = true }); err != nil {
		return nil, fmt.Errorf("invalid month field %q: %w", fields[3], err)
	}
	if err := parseCronField(fields[4], 0, 7, weekdayNames, func(v int) {
		if v == 7 {
			v = 0
		}
		spec.Weekday[v] = true
	}); err != nil {
		return nil, fmt.Errorf("invalid weekday field %q: %w", fields[4], err)
	}
	return spec, nil
}

func parseCronField(field string, minVal, maxVal int, names map[string]int, mark func(int)) error {
	parts := strings.Split(field, ",")
	for _, part := range parts {
		if part == "" {
			return fmt.Errorf("empty list element")
		}
		step := 1
		rangePart := part
		if slash := strings.IndexByte(part, '/'); slash >= 0 {
			rangePart = part[:slash]
			stepStr := part[slash+1:]
			n, err := strconv.Atoi(stepStr)
			if err != nil || n <= 0 {
				return fmt.Errorf("invalid step %q", stepStr)
			}
			step = n
		}
		var lo, hi int
		if rangePart == "*" {
			lo, hi = minVal, maxVal
		} else if dash := strings.IndexByte(rangePart, '-'); dash >= 0 {
			var err error
			lo, err = parseCronAtom(rangePart[:dash], minVal, maxVal, names)
			if err != nil {
				return err
			}
			hi, err = parseCronAtom(rangePart[dash+1:], minVal, maxVal, names)
			if err != nil {
				return err
			}
			if lo > hi {
				return fmt.Errorf("range start %d > end %d", lo, hi)
			}
		} else {
			v, err := parseCronAtom(rangePart, minVal, maxVal, names)
			if err != nil {
				return err
			}
			lo = v
			if strings.ContainsRune(part, '/') {
				hi = maxVal
			} else {
				hi = v
			}
		}
		for v := lo; v <= hi; v += step {
			mark(v)
		}
	}
	return nil
}

func parseCronAtom(tok string, minVal, maxVal int, names map[string]int) (int, error) {
	up := strings.ToUpper(strings.TrimSpace(tok))
	if names != nil {
		if v, ok := names[up]; ok {
			return v, nil
		}
	}
	v, err := strconv.Atoi(up)
	if err != nil {
		return 0, fmt.Errorf("invalid token %q", tok)
	}
	if v < minVal || v > maxVal {
		return 0, fmt.Errorf("value %d out of range [%d..%d]", v, minVal, maxVal)
	}
	return v, nil
}

// Next 在 [earliest, limit] 闭区间内查找下一个满足该 5 字段表达式的本地时间（秒清零）。
func (c *CronSpec) Next(earliest, limit time.Time) (time.Time, bool) {
	if c == nil || limit.Before(earliest) {
		return time.Time{}, false
	}
	// 向上对齐到整分钟边界。
	t := earliest.Truncate(time.Minute)
	if t.Before(earliest) {
		t = t.Add(time.Minute)
	}
	for !t.After(limit) {
		if !c.Month[int(t.Month())] {
			// 跳至下月 1 日 00:00。
			t = time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, t.Location())
			continue
		}
		if !c.matchesDay(t) {
			t = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, t.Location())
			continue
		}
		if !c.Hour[t.Hour()] {
			t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour()+1, 0, 0, 0, t.Location())
			continue
		}
		if c.Minute[t.Minute()] {
			return t, true
		}
		t = t.Add(time.Minute)
	}
	return time.Time{}, false
}

func (c *CronSpec) matchesDay(t time.Time) bool {
	domMatch := c.Day[t.Day()]
	dowMatch := c.Weekday[int(t.Weekday())]
	// 标准 Vixie Cron 语义：dom 与 dow 均非 * 时取并集（任一命中即触发）。
	if !c.DayAny && !c.WeekAny {
		return domMatch || dowMatch
	}
	if !c.DayAny {
		return domMatch
	}
	if !c.WeekAny {
		return dowMatch
	}
	return true
}

// DescribeCron 将常见简单 5 字段 cron 译为人话频率（仅在 day=="*" && month=="*" 且步长整除 60/24 时翻译，非整除返回 "" 保留原式）。
func DescribeCron(expr string, zh bool) string {
	fields := strings.Fields(strings.TrimSpace(expr))
	if len(fields) != 5 {
		return ""
	}
	minF, hourF, domF, monF, dowF := fields[0], fields[1], fields[2], fields[3], fields[4]
	if domF != "*" || monF != "*" {
		return ""
	}
	// 1. 每分钟 / 每 N 分钟（仅 60 % n == 0）
	if hourF == "*" && dowF == "*" {
		if minF == "*" || minF == "*/1" {
			if zh {
				return "每分钟"
			}
			return "Every minute"
		}
		if strings.HasPrefix(minF, "*/") {
			if n, err := strconv.Atoi(minF[2:]); err == nil && n > 1 && 60%n == 0 {
				if zh {
					return fmt.Sprintf("每 %d 分钟", n)
				}
				return fmt.Sprintf("Every %d minutes", n)
			}
		}
		if m, ok := parseSimpleInt(minF, 0, 59); ok {
			if zh {
				return fmt.Sprintf("每小时 :%02d", m)
			}
			return fmt.Sprintf("Hourly at :%02d", m)
		}
		return ""
	}
	// 2. 每 N 小时 :MM（仅 24 % n == 0）
	if dowF == "*" && strings.HasPrefix(hourF, "*/") {
		m, okM := parseSimpleInt(minF, 0, 59)
		n, errN := strconv.Atoi(hourF[2:])
		if okM && errN == nil && n > 1 && 24%n == 0 {
			if zh {
				return fmt.Sprintf("每 %d 小时 :%02d", n, m)
			}
			return fmt.Sprintf("Every %d hours at :%02d", n, m)
		}
		return ""
	}
	// 3. 每天 / 工作日 / 每周 X HH:MM
	m, okM := parseSimpleInt(minF, 0, 59)
	h, okH := parseSimpleInt(hourF, 0, 23)
	if !okM || !okH {
		return ""
	}
	clock := fmt.Sprintf("%02d:%02d", h, m)
	switch strings.ToUpper(dowF) {
	case "*":
		if zh {
			return "每天 " + clock
		}
		return "Daily at " + clock
	case "1-5", "MON-FRI":
		if zh {
			return "工作日 " + clock
		}
		return "Weekdays at " + clock
	}
	if wd, err := parseCronAtom(dowF, 0, 7, weekdayNames); err == nil {
		if wd == 7 {
			wd = 0
		}
		zhDays := [7]string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}
		enDays := [7]string{"Sundays", "Mondays", "Tuesdays", "Wednesdays", "Thursdays", "Fridays", "Saturdays"}
		if zh {
			return fmt.Sprintf("每%s %s", zhDays[wd], clock)
		}
		return fmt.Sprintf("%s at %s", enDays[wd], clock)
	}
	return ""
}

func parseSimpleInt(s string, lo, hi int) (int, bool) {
	if s == "" {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	v, err := strconv.Atoi(s)
	return v, err == nil && v >= lo && v <= hi
}
