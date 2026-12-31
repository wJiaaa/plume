// weather.go 定义天气内容：天空状况的识别、当前与逐时逐日数据，以及停留位置的读写（纯计算，不绘制）。
package figure

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"
)

// 天气内容问题的稳定诊断码。
const (
	ProblemWeatherEmpty = "weather_empty"
	ProblemWeatherKind  = "weather_kind"
	ProblemWeatherHours = "weather_hours"
)

// Sky 是天空状况，决定画面里出现什么。
type Sky uint8

// 画面支持的天空状况。
const (
	SkyUnknown Sky = iota
	SkyClear
	SkyPartly
	SkyCloudy
	SkyDrizzle
	SkyRain
	SkyDownpour
	SkyThunder
	SkySnow
	SkyFog
	SkyWind
)

// skyWords 按优先级排列：同时出现多个词时，以影响出行更大的为准。
var skyWords = []struct {
	sky   Sky
	words []string
}{
	{SkyThunder, []string{"雷", "thunder", "lightning"}},
	{SkySnow, []string{"雪", "冰雹", "snow", "sleet", "flurr", "hail", "blizzard"}},
	{SkyDownpour, []string{"暴雨", "大雨", "heavy", "downpour", "torrential", "storm"}},
	{SkyDrizzle, []string{"小雨", "毛毛雨", "零星", "drizzle", "light rain", "light shower"}},
	{SkyRain, []string{"雨", "rain", "shower"}},
	{SkyFog, []string{"雾", "霾", "沙", "尘", "fog", "haze", "mist", "smog", "dust"}},
	{SkyPartly, []string{"多云", "晴间", "晴转", "partly", "partial", "mostly", "few clouds", "scattered"}},
	{SkyCloudy, []string{"阴", "overcast", "cloud"}},
	{SkyClear, []string{"晴", "clear", "sun", "fair"}},
	{SkyWind, []string{"风", "wind", "gale", "breez"}},
}

// ParseSky 识别中英文天气说法；认不出时返回 SkyUnknown。
func ParseSky(text string) Sky {
	t := strings.ToLower(strings.TrimSpace(text))
	if t == "" {
		return SkyUnknown
	}
	for _, it := range skyWords {
		if slices.ContainsFunc(it.words, func(w string) bool { return strings.Contains(t, w) }) {
			return it.sky
		}
	}
	return SkyUnknown
}

// Reading 是一个可能缺失的数值；没有查到的数据保持缺失，不补数。
type Reading struct {
	Value float64
	Set   bool
}

// NewReading 把有效数字包装为读数。
func NewReading(v float64) Reading {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return Reading{}
	}
	return Reading{Value: v, Set: true}
}

// ParseDegrees 读取 18、"18°"、"-3 ℃" 这类气温写法；读不出数字时为缺失。
func ParseDegrees(text string) Reading {
	v, err := strconv.ParseFloat(strings.TrimRight(strings.TrimSpace(strings.ReplaceAll(text, "−", "-")), "°CFcf℃℉ "), 64)
	if err != nil {
		return Reading{}
	}
	return NewReading(v)
}

// Degrees 返回取整后的度数文字；缺失时为空。
func (r Reading) Degrees() string {
	if !r.Set {
		return ""
	}
	text := strconv.FormatFloat(math.Round(r.Value), 'f', 0, 64)
	if text == "-0" {
		text = "0"
	}
	return minusText(text) + "°"
}

// Moment 是某一时刻的天气；Text 为空时按天空状况显示标准说法。
type Moment struct {
	Hour Reading
	Temp Reading
	Sky  Sky
	Text string
}

// Day 是一天的预报；Hours 只包含查到的时刻。
type Day struct {
	Label     string
	Sky       Sky
	Text      string
	High, Low Reading
	Hours     []Moment
}

// Weather 是一地的天气。
type Weather struct {
	Place, Tip string
	Now        Moment
	Feels      Reading
	Humidity   string   // 只给了数字的湿度，如 "65%"；显示时补上「湿度」
	Facts      []string // 湿度、风等补充信息，按原文显示
	Days       []Day
}

// Normalize 整理时刻次序与高低温，并返回「诊断码: 说明」形式的内容问题。
func (w Weather) Normalize() (Weather, []string) {
	var problems []string
	add := func(code, msg string) {
		if text := code + ": " + msg; !slices.Contains(problems, text) {
			problems = append(problems, text)
		}
	}
	days := make([]Day, 0, len(w.Days))
	for _, d := range w.Days {
		if d.High.Set && d.Low.Set && d.High.Value < d.Low.Value {
			d.High, d.Low = d.Low, d.High
		}
		hours := slices.DeleteFunc(slices.Clone(d.Hours), func(m Moment) bool { return !m.Hour.Set || !m.Temp.Set })
		if len(hours) != len(d.Hours) {
			add(ProblemWeatherHours, "each entry of hours is [hour, temperature, kind]")
		}
		unwrapHours(hours)
		slices.SortStableFunc(hours, func(a, b Moment) int { return cmp.Compare(a.Hour.Value, b.Hour.Value) })
		for i := range hours {
			if hours[i].Sky == SkyUnknown {
				hours[i].Sky, hours[i].Text = d.Sky, d.Text
				if i > 0 {
					hours[i].Sky, hours[i].Text = hours[i-1].Sky, hours[i-1].Text
				}
			}
		}
		d.Hours = hours
		if d.Sky == SkyUnknown && len(hours) > 0 {
			d.Sky, d.Text = hours[len(hours)/2].Sky, hours[len(hours)/2].Text
		}
		if d.Sky == SkyUnknown {
			add(ProblemWeatherKind, "day \""+d.Label+"\" needs kind: clear partly cloudy drizzle rain heavy thunder snow fog wind")
		}
		days = append(days, d)
	}
	w.Days = days
	if w.Now.Sky == SkyUnknown && len(days) > 0 {
		w.Now.Sky, w.Now.Text = days[0].Sky, days[0].Text
	}
	if !w.Now.Temp.Set && len(days) == 0 {
		return w, []string{ProblemWeatherEmpty + ": <Weather> needs temp or at least one <Day>"}
	}
	if w.Now.Sky == SkyUnknown {
		add(ProblemWeatherKind, "<Weather> needs kind: clear partly cloudy drizzle rain heavy thunder snow fog wind")
	}
	return w, problems
}

// unwrapHours 处理跨过零点的时刻：22、23、0、1 里的 0 和 1 属于次日，应排在后面。
func unwrapHours(hours []Moment) {
	shift := 0.0
	for i := 1; i < len(hours); i++ {
		if shift == 0 && hours[i-1].Hour.Value-hours[i].Hour.Value > 12 {
			shift = 24
		}
		hours[i].Hour.Value += shift
	}
}

// stop 是画面停留的位置：此刻、某一天，或某一天里的某个时刻。
type stop struct {
	now  bool
	day  int
	hour int // Hours 的下标；-1 表示整天
}

func (st stop) String() string {
	switch {
	case st.now:
		return ""
	case st.hour < 0:
		return strconv.Itoa(st.day)
	}
	return strconv.Itoa(st.day) + "@" + strconv.Itoa(st.hour)
}

// order 返回停留位置的先后，用来判断是往后看还是往回看；此刻与今天整天排在今天各时刻之前。
func (st stop) order() int {
	if st.now {
		return 0
	}
	return st.day*1000 + st.hour + 1
}

// stopAt 还原停留位置；数据已变化、位置不再存在时回到此刻。
func (w Weather) stopAt(text string) stop {
	home := stop{now: true, hour: -1}
	dayText, hourText, hasHour := strings.Cut(text, "@")
	day, err := strconv.Atoi(dayText)
	if err != nil || day < 0 || day >= len(w.Days) {
		return home
	}
	if !hasHour {
		return stop{day: day, hour: -1}
	}
	hour, err := strconv.Atoi(hourText)
	if err != nil || hour < 0 || hour >= len(w.Days[day].Hours) {
		return home
	}
	return stop{day: day, hour: hour}
}

// moment 返回指定位置应显示的天气。
func (w Weather) moment(at stop) Moment {
	if at.now || at.day >= len(w.Days) {
		if !w.Now.Temp.Set && len(w.Days) > 0 {
			return Moment{Temp: w.Days[0].High, Sky: w.Now.Sky, Text: w.Now.Text, Hour: w.Now.Hour}
		}
		return w.Now
	}
	d := w.Days[at.day]
	if at.hour >= 0 && at.hour < len(d.Hours) {
		return d.Hours[at.hour]
	}
	return Moment{Temp: d.High, Sky: d.Sky, Text: d.Text}
}

const (
	dawnHour = 6.0
	duskHour = 18.5
)

// night 报告该时刻是否按夜晚绘制；没有给出时刻时按白天。
func (m Moment) night() bool {
	hour := math.Mod(m.Hour.Value, 24)
	return m.Hour.Set && (hour < dawnHour || hour >= duskHour)
}

func clockText(hour float64) string {
	h := math.Mod(hour, 24)
	if h < 0 {
		h += 24
	}
	whole := math.Floor(h)
	minute := int(math.Round((h - whole) * 60))
	if minute >= 60 {
		minute -= 60
		whole = math.Mod(whole+1, 24)
	}
	text := strconv.Itoa(minute)
	if minute < 10 {
		text = "0" + text
	}
	return strconv.Itoa(int(whole)) + ":" + text
}

// ParseClock 读取 14、"14:30"、"2 pm"、"8时" 这类时刻写法。
func ParseClock(text string) Reading {
	t := strings.ToLower(strings.TrimSpace(text))
	if i := strings.LastIndexAny(t, " t"); i >= 0 && strings.Contains(t[i+1:], ":") {
		t = t[i+1:]
	}
	shift, halfDay := 0.0, false
	if rest, ok := strings.CutSuffix(t, "pm"); ok {
		t, shift, halfDay = strings.TrimSpace(rest), 12, true
	} else if rest, ok := strings.CutSuffix(t, "am"); ok {
		t, halfDay = strings.TrimSpace(rest), true
	}
	for _, mark := range []string{"：", "点", "时"} {
		t = strings.ReplaceAll(t, mark, ":")
	}
	hourText, minuteText, _ := strings.Cut(t, ":")
	hour, err := strconv.ParseFloat(strings.TrimSpace(hourText), 64)
	if err != nil || math.IsNaN(hour) || math.IsInf(hour, 0) || hour < 0 || hour > 24 {
		return Reading{}
	}
	if halfDay {
		hour = math.Mod(hour, 12) + shift
	}
	// 仅在冒号/时/点之后存在非空分钟段时严格校验，确保 "8时" 这类无分钟写法保持有效。
	if minStr := strings.Trim(minuteText, " 分"); minStr != "" {
		minute, err := strconv.ParseFloat(minStr, 64)
		if err != nil || math.IsNaN(minute) || math.IsInf(minute, 0) || minute < 0 || minute >= 60 {
			return Reading{}
		}
		if (hour == 24 && minute > 0) || hour+minute/60 > 24 {
			return Reading{}
		}
		hour += minute / 60
	}
	return NewReading(hour)
}
