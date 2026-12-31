// weather_test.go 校验天气数据：说法识别、时刻与气温读法、跨零点次序，以及动画随可见状态停下。
package figure

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestWeatherWordsAndNumbers(t *testing.T) {
	for text, want := range map[string]Sky{
		"晴": SkyClear, "晴转多云": SkyPartly, "阴": SkyCloudy, "小雨": SkyDrizzle, "中雨": SkyRain, "暴雨": SkyDownpour, "雷阵雨": SkyThunder,
		"大雪": SkySnow, "雾霾": SkyFog, "Partly cloudy": SkyPartly, "Heavy rain": SkyDownpour, "Overcast": SkyCloudy, "Sunny": SkyClear, "说不清": SkyUnknown,
	} {
		if got := ParseSky(text); got != want {
			t.Errorf("%q 应识别为 %d，得到 %d", text, want, got)
		}
	}
	for text, want := range map[string]float64{"14": 14, "14:30": 14.5, "2 pm": 14, "12 am": 0, "12 pm": 12, "8时": 8, "2026-12-29T09:00": 9} {
		if got := ParseClock(text); !got.Set || got.Value != want {
			t.Errorf("时刻 %q 应为 %v，得到 %+v", text, want, got)
		}
	}
	for text, want := range map[string]string{"-3 ℃": "−3°", "18.6": "19°", "-0.2": "0°", "暂无": "", "": ""} {
		if got := ParseDegrees(text).Degrees(); got != want {
			t.Errorf("气温 %q 应显示 %q，得到 %q", text, want, got)
		}
	}
}

func hourly(pairs ...float64) []Moment {
	var out []Moment
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, Moment{Hour: NewReading(pairs[i]), Temp: NewReading(pairs[i+1]), Sky: SkyCloudy})
	}
	return out
}

func TestWeatherHoursPastMidnightStayInOrder(t *testing.T) {
	w, problems := Weather{Now: Moment{Temp: NewReading(9), Sky: SkyClear}, Days: []Day{{Label: "今天", Sky: SkyClear, High: NewReading(3), Low: NewReading(12), Hours: hourly(22, 8, 23, 7, 0, 6, 1, 5)}}}.Normalize()
	if len(problems) > 0 {
		t.Fatalf("不应有问题：%v", problems)
	}
	d := w.Days[0]
	if d.High.Value != 12 || d.Low.Value != 3 {
		t.Errorf("高低温写反时应换回来：%+v", d)
	}
	if got := d.Hours[3]; got.Temp.Value != 5 || clockText(got.Hour.Value) != "1:00" || !got.night() {
		t.Errorf("零点之后的时刻应排在最后并按夜晚绘制：%+v", d.Hours)
	}
	for text, want := range map[string]stop{"": {now: true, hour: -1}, "0": {hour: -1}, "0@2": {hour: 2}, "0@9": {now: true, hour: -1}, "7": {now: true, hour: -1}} {
		if got := w.stopAt(text); got != want {
			t.Errorf("位置 %q 应为 %+v，得到 %+v", text, want, got)
		}
	}
}

// plainPress 是测试用的最简可点区域。
func plainPress(a PressArea) ui.Element {
	el := ui.ButtonBase().Key(a.Key).Label(a.Label).Style(a.Style...).Disabled(a.Disabled).OnClick(a.OnClick).OnHover(a.OnHover)
	if a.Children != nil {
		el.Children(a.Children)
	}
	return el
}

func mountWeather(t *testing.T, reduced bool) (*ui.Tester, func() string) {
	t.Helper()
	pal := theme.Compute(false, s.RGB(51, 156, 255), 0.6)
	pal.Reduced = reduced
	w, _ := Weather{Now: Moment{Temp: NewReading(9), Sky: SkyRain, Hour: NewReading(9)}, Days: []Day{{Label: "今天", Sky: SkyRain, Hours: hourly(8, 8, 9, 9, 10, 11, 11, 12)}}}.Normalize()
	var spot *ui.Signal[string]
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		spot = ui.NewSignal("")
		ui.Column().Style(s.Width(s.Fill)).Children(func() {
			WeatherView(WeatherSpec{
				Key: "w", Weather: func() Weather { return w }, Labels: WeatherLabels{}.WithDefaults(), Interactive: func() bool { return true },
				Spot: spot.Get, SetSpot: func(to string, _ bool) { spot.Set(to) }, Press: plainPress,
			})
		})
	}, 600, 420)
	t.Cleanup(tt.Close)
	tt.Frame()
	return tt, func() string { return spot.Peek() }
}

func TestWeatherMovesUnlessMotionIsReduced(t *testing.T) {
	for _, reduced := range []bool{false, true} {
		tt, _ := mountWeather(t, reduced)
		tt.Advance(200 * time.Millisecond)
		before := tt.Image()
		tt.Advance(400 * time.Millisecond)
		if moved := string(before.Pix) != string(tt.Image().Pix); moved == reduced {
			t.Errorf("减少动态效果=%v 时画面变化=%v", reduced, moved)
		}
	}
}

// framesWithin 返回接下来 d 时间里窗口画了几帧；推进时钟的收尾会固定多画一帧，已扣掉。
func framesWithin(tt *ui.Tester, d time.Duration) int {
	before := tt.Stats().Frames
	tt.Advance(d)
	return max(0, tt.Stats().Frames-before-1)
}

func TestWeatherRestsWhenLeftAlone(t *testing.T) {
	tt, _ := mountWeather(t, false)
	if n := framesWithin(tt, 10*time.Second); n < 200 {
		t.Fatalf("刚出现时应一直在动，10 秒只画了 %d 帧", n)
	}
	tt.Advance(15 * time.Second)
	still := tt.Image()
	if n := framesWithin(tt, 2*time.Second); n != 0 || string(still.Pix) != string(tt.Image().Pix) {
		t.Fatalf("没人理以后应停住，2 秒里又画了 %d 帧", n)
	}

	tt.MoveTo(ui.Point{X: 40, Y: 40})
	if n := framesWithin(tt, time.Second); n < 20 || string(still.Pix) == string(tt.Image().Pix) {
		t.Fatalf("指针移上来应接着动，1 秒只画了 %d 帧", n)
	}
	// 指针停在上面不动也算没人理，否则鼠标搁在那儿就永远停不下来。
	tt.Advance(25 * time.Second)
	if n := framesWithin(tt, 2*time.Second); n != 0 {
		t.Fatalf("指针不动以后也应停住，2 秒里又画了 %d 帧", n)
	}
	tt.MoveTo(ui.Point{X: 60, Y: 60})
	if n := framesWithin(tt, time.Second); n < 20 {
		t.Fatalf("指针再动应接着动，1 秒只画了 %d 帧", n)
	}
}

func TestWeatherWakesWhenAnotherTimeIsPicked(t *testing.T) {
	var spot *ui.Signal[string]
	pal := theme.Compute(false, s.RGB(51, 156, 255), 0.6)
	days := []Day{{Label: "今天", Sky: SkyRain, High: NewReading(9)}, {Label: "明天", Sky: SkyClear, High: NewReading(12)}}
	w, _ := Weather{Now: Moment{Temp: NewReading(9), Sky: SkyRain}, Days: days}.Normalize()
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		spot = ui.NewSignal("")
		WeatherView(WeatherSpec{Key: "w", Weather: func() Weather { return w }, Spot: spot.Get, Press: plainPress})
	}, 600, 420)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Advance(25 * time.Second)
	if n := framesWithin(tt, 2*time.Second); n != 0 {
		t.Fatalf("应先停住，2 秒里又画了 %d 帧", n)
	}
	spot.Set("1")
	if n := framesWithin(tt, 5*time.Second); n < 100 {
		t.Fatalf("换一天后应重新动起来，5 秒只画了 %d 帧", n)
	}
}

func TestDraggingHoursPicksKnownMoments(t *testing.T) {
	tt, spot := mountWeather(t, true)
	var bar ui.Rect
	for _, box := range tt.AccessAll() {
		if box.Role == ui.RoleSlider {
			bar = box.Bounds
		}
	}
	if bar.W == 0 {
		t.Fatal("有逐时数据时应出现曲线")
	}
	tt.ClickAt(ui.Point{X: bar.X + bar.W - 4, Y: bar.Y + bar.H/2})
	tt.Frame()
	if spot() != "0@3" || !tt.HasText("12°") || !tt.HasText("今天 · 11:00") {
		t.Fatalf("点到末尾应显示最后一个已知时刻：spot=%q texts=%q", spot(), tt.Texts())
	}
}

func TestClockTextCarryAndParseClockValidation(t *testing.T) {
	for hour, want := range map[float64]string{
		13.995: "14:00",
		23.995: "0:00",
		0.0:    "0:00",
		14.5:   "14:30",
	} {
		if got := clockText(hour); got != want {
			t.Errorf("clockText(%v) = %q, want %q", hour, got, want)
		}
	}

	for text, want := range map[string]float64{
		"8时":    8,
		"8点":    8,
		"24:00": 24,
		"14:30": 14.5,
	} {
		if got := ParseClock(text); !got.Set || got.Value != want {
			t.Errorf("ParseClock(%q) = %+v, want %v", text, got, want)
		}
	}

	for _, bad := range []string{"14:-30", "14:60", "14:abc", "24:01", "24:30", "14:NaN"} {
		if got := ParseClock(bad); got.Set {
			t.Errorf("ParseClock(%q) 应判为无效，实际=%+v", bad, got)
		}
	}
}
