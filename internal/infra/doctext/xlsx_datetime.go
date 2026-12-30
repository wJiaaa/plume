// xlsx_datetime.go 实现 Excel 1900/1904 序列号日期与时间格式解析与格式化，配合 xlsx_format.go 共享给抽字与表格预览。
package doctext

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

type dateFmtFlags struct {
	hasAMPM bool
	hour12  int
	ampmStr string
	totHrs  int
	totMins int
	totSecs int
}

func isExcelDateTimeFormat(cleaned string) bool {
	inQuote := false
	escaped := false
	hasDateChar := false
	hasNumPlaceholder := false
	for i := 0; i < len(cleaned); i++ {
		ch := cleaned[i]
		if escaped {
			escaped = false
			continue
		}
		if ch == '\\' && !inQuote {
			escaped = true
			continue
		}
		if ch == '"' {
			inQuote = !inQuote
			continue
		}
		if inQuote {
			continue
		}
		switch ch {
		case 'y', 'Y', 'm', 'M', 'd', 'D', 'h', 'H', 's', 'S':
			hasDateChar = true
		case '#', '?':
			hasNumPlaceholder = true
		}
	}
	return hasDateChar && !hasNumPlaceholder
}

func excelSerialToTime(serial float64, date1904 bool) (time.Time, bool) {
	if serial < 0 || serial > 2958466 {
		return time.Time{}, false
	}
	days := int(math.Floor(serial))
	frac := serial - float64(days)
	secTotal := int(math.Round(frac * 86400))
	if secTotal >= 86400 {
		days++
		secTotal -= 86400
	}
	var base time.Time
	if date1904 {
		base = time.Date(1904, 1, 1, 0, 0, 0, 0, time.UTC)
	} else {
		// Excel 1900 历包含虚构闰日 1900-02-29（序列号 60），序列号 ≥ 61 相对 1899-12-30 精确对齐。
		base = time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)
		if days < 60 {
			base = time.Date(1899, 12, 31, 0, 0, 0, 0, time.UTC)
		}
	}
	return base.AddDate(0, 0, days).Add(time.Duration(secTotal) * time.Second), true
}

func formatExcelSerialDateTime(serial float64, date1904 bool, cleaned string) (string, bool) {
	tm, ok := excelSerialToTime(serial, date1904)
	if !ok {
		return "", false
	}
	flags := buildDateFmtFlags(serial, tm, cleaned)
	var out strings.Builder
	prevWasHour := false
	for i := 0; i < len(cleaned); {
		step, isHour := writeNextDateSegment(&out, cleaned, i, tm, flags, prevWasHour)
		if step <= 0 {
			break
		}
		if isHour {
			prevWasHour = true
		} else if isDateTokenByte(cleaned[i]) {
			prevWasHour = false
		}
		i += step
	}
	return strings.TrimSpace(out.String()), true
}

func buildDateFmtFlags(serial float64, tm time.Time, cleaned string) dateFmtFlags {
	lowAll := strings.ToLower(cleaned)
	hasAMPM := strings.Contains(lowAll, "am/pm") || strings.Contains(lowAll, "a/p")
	h12 := tm.Hour() % 12
	if h12 == 0 {
		h12 = 12
	}
	ampm := "AM"
	if tm.Hour() >= 12 {
		ampm = "PM"
	}
	totSecs := int(math.Round(serial * 86400))
	return dateFmtFlags{
		hasAMPM: hasAMPM,
		hour12:  h12,
		ampmStr: ampm,
		totHrs:  totSecs / 3600,
		totMins: totSecs / 60,
		totSecs: totSecs,
	}
}

func writeNextDateSegment(out *strings.Builder, cleaned string, i int, tm time.Time, flags dateFmtFlags, prevWasHour bool) (int, bool) {
	ch := cleaned[i]
	if ch == '"' {
		end := strings.IndexByte(cleaned[i+1:], '"')
		if end < 0 {
			out.WriteString(cleaned[i+1:])
			return len(cleaned) - i, false
		}
		out.WriteString(cleaned[i+1 : i+1+end])
		return end + 2, false
	}
	if ch == '\\' && i+1 < len(cleaned) {
		out.WriteByte(cleaned[i+1])
		return 2, false
	}
	if ch == '[' {
		if end := strings.IndexByte(cleaned[i+1:], ']'); end >= 0 {
			tok := strings.ToLower(cleaned[i+1 : i+1+end])
			out.WriteString(formatElapsedToken(tok, flags))
			return end + 2, tok == "h" || tok == "hh"
		}
	}
	if len(cleaned)-i >= 5 && strings.EqualFold(cleaned[i:i+5], "am/pm") {
		out.WriteString(flags.ampmStr)
		return 5, false
	}
	if len(cleaned)-i >= 3 && strings.EqualFold(cleaned[i:i+3], "a/p") {
		out.WriteByte(flags.ampmStr[0])
		return 3, false
	}
	if isDateTokenByte(ch) {
		runEnd := i + 1
		for runEnd < len(cleaned) && toLowerASCII(cleaned[runEnd]) == toLowerASCII(ch) {
			runEnd++
		}
		token := strings.ToLower(cleaned[i:runEnd])
		isMinute := token[0] == 'm' && (prevWasHour || nextDateTokenIsSec(cleaned[runEnd:]))
		out.WriteString(formatDateToken(token, tm, flags, isMinute))
		return runEnd - i, token[0] == 'h'
	}
	out.WriteByte(ch)
	return 1, false
}

func formatElapsedToken(tok string, f dateFmtFlags) string {
	switch tok {
	case "h":
		return strconv.Itoa(f.totHrs)
	case "hh":
		return fmt.Sprintf("%02d", f.totHrs)
	case "m":
		return strconv.Itoa(f.totMins)
	case "mm":
		return fmt.Sprintf("%02d", f.totMins)
	case "s":
		return strconv.Itoa(f.totSecs)
	case "ss":
		return fmt.Sprintf("%02d", f.totSecs)
	default:
		return ""
	}
}

func formatDateToken(tok string, tm time.Time, f dateFmtFlags, isMinute bool) string {
	switch tok[0] {
	case 'y':
		if len(tok) <= 2 {
			return fmt.Sprintf("%02d", tm.Year()%100)
		}
		return fmt.Sprintf("%04d", tm.Year())
	case 'm':
		if isMinute {
			if len(tok) >= 2 {
				return fmt.Sprintf("%02d", tm.Minute())
			}
			return strconv.Itoa(tm.Minute())
		}
		switch len(tok) {
		case 1:
			return strconv.Itoa(int(tm.Month()))
		case 2:
			return fmt.Sprintf("%02d", int(tm.Month()))
		case 3:
			return tm.Month().String()[:3]
		default:
			return tm.Month().String()
		}
	case 'd':
		switch len(tok) {
		case 1:
			return strconv.Itoa(tm.Day())
		case 2:
			return fmt.Sprintf("%02d", tm.Day())
		case 3:
			return tm.Weekday().String()[:3]
		default:
			return tm.Weekday().String()
		}
	case 'h':
		hr := tm.Hour()
		if f.hasAMPM {
			hr = f.hour12
		}
		if len(tok) >= 2 {
			return fmt.Sprintf("%02d", hr)
		}
		return strconv.Itoa(hr)
	case 's':
		if len(tok) >= 2 {
			return fmt.Sprintf("%02d", tm.Second())
		}
		return strconv.Itoa(tm.Second())
	default:
		return tok
	}
}

func nextDateTokenIsSec(rest string) bool {
	for i := 0; i < len(rest); i++ {
		ch := toLowerASCII(rest[i])
		if ch == 's' {
			return true
		}
		if ch == 'y' || ch == 'd' || ch == 'h' || ch == 'm' {
			return false
		}
	}
	return false
}

func isDateTokenByte(b byte) bool {
	switch toLowerASCII(b) {
	case 'y', 'm', 'd', 'h', 's':
		return true
	default:
		return false
	}
}

func toLowerASCII(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + ('a' - 'A')
	}
	return b
}
