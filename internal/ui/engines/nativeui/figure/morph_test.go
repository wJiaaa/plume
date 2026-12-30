// morph_test.go 校验文字过渡：每一位按数位对齐、按大小决定方向、停稳后与普通文字一致，不该动时直接到位。
package figure

import (
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestPiecesNumberDigitsFromThePoint(t *testing.T) {
	digits := func(text string) (map[string]int, string) {
		parts, words, _ := pieces(text)
		out, joined := map[string]int{}, ""
		for _, part := range parts {
			if joined += part.text; part.digit >= 0 {
				out[part.key] = part.digit
			}
		}
		if joined != text {
			t.Errorf("%q 切开后应能拼回原文，得到 %q", text, joined)
		}
		return out, words
	}
	short, words := digits("a = −9.5 ℃")
	long, same := digits("a = 1,029.5 ℃")
	if words != same {
		t.Errorf("正负号、千分位与数字之外的文字相同，应视为只有数字变了：%q %q", words, same)
	}
	if short["0digit0"] != 9 || long["0digit0"] != 9 || long["0digit3"] != 1 || short["0digit-1"] != 5 || long["0digit-1"] != 5 {
		t.Errorf("位数不同时个位、十分位仍应对得上：%v %v", short, long)
	}
	if _, _, values := pieces("12-31 第 3 天"); len(values) != 3 || values[1] != 31 {
		t.Errorf("连字符不应读成负号：%v", values)
	}
}

func TestDigitsTurnTheShortWayTheNumberMoves(t *testing.T) {
	up := slot{digit: true, pos: resting(9)}
	if up.turn(0, 1); up.pos.to != 10 {
		t.Errorf("9 变大到 10 时个位应往上一格到 0，得到 %v", up.pos.to)
	}
	down := slot{digit: true, pos: resting(0)}
	if down.turn(9, -1); down.pos.to != -1 {
		t.Errorf("10 变小到 9 时个位应往下一格到 9，得到 %v", down.pos.to)
	}
	for i := range 200 { // 拖动滑块时每一帧都在换目标
		up.turn(i*7%10, 1)
		if gap := math.Abs(up.pos.to - up.pos.at); gap >= 10 {
			t.Fatalf("连续变化时不应越攒越多，第 %d 次差了 %v 格", i, gap)
		}
	}
}

type morphCase struct {
	from, to       string
	width          float32
	still, reduced bool
	end            bool
	atOnce         bool // 折了行就没有固定的数位可滚，直接换
}

func (c morphCase) mount(t *testing.T, text string) (*ui.Tester, *ui.Signal[string]) {
	t.Helper()
	pal := theme.Compute(false, s.RGB(51, 156, 255), 0.6)
	pal.Reduced = c.reduced
	value := ui.NewSignal(text)
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Column().Style(s.Width(s.Fill), s.Padding(20), s.Background(pal.Shell)).Children(func() {
			Morph(MorphSpec{
				Key: "m", Text: value.Get, Size: 24, End: c.end, Still: func() bool { return c.still },
				Ink: func(p theme.Palette) s.Color { return p.Ink },
			})
		})
	}, c.width, 160)
	t.Cleanup(tt.Close)
	tt.Frame()
	return tt, value
}

func TestMorphPassesThroughAndSettlesOnPlainText(t *testing.T) {
	for name, c := range map[string]morphCase{
		"数字":   {from: "3.95", to: "2.40", width: 300},
		"变负":   {from: "0.12", to: "−0.69", width: 300},
		"多出一位": {from: "98%", to: "104%", width: 300, end: true},
		"换字":   {from: "多云", to: "雷阵雨", width: 300},
		"折行":   {from: "一共走了 1234567 步，还差 20 步", to: "一共走了 1234599 步，还差 88 步", width: 180, atOnce: true},
	} {
		t.Run(name, func(t *testing.T) {
			tt, value := c.mount(t, c.from)
			before := tt.Image()
			if tt.FrameRequested() {
				t.Fatal("一打开就应是停稳的文字")
			}
			value.Set(c.to)
			tt.Advance(16 * time.Millisecond)
			if !tt.HasExactText(c.to) {
				t.Fatalf("过渡途中读屏也应读到新内容：%q", tt.Texts())
			}
			tt.Advance(120 * time.Millisecond)
			middle := tt.Image()
			tt.Advance(time.Second)
			if tt.FrameRequested() {
				t.Fatal("停稳后应停止出帧")
			}
			plain, _ := c.mount(t, c.to)
			settled, want := string(tt.Image().Pix), string(plain.Image().Pix)
			if settled != want {
				t.Fatal("停稳后应与直接打开时一样")
			}
			if passing := string(middle.Pix); passing == string(before.Pix) || (passing == want) != c.atOnce {
				t.Fatalf("中途画面不对：应直接换=%v", c.atOnce)
			}
		})
	}
}

func TestMorphChangesAtOnceWhenItShouldNotMove(t *testing.T) {
	for name, c := range map[string]morphCase{
		"减少动态效果": {from: "3.95", to: "2.40", width: 300, reduced: true},
		"还在生成":   {from: "3.9", to: "3.95", width: 300, still: true},
	} {
		tt, value := c.mount(t, c.from)
		value.Set(c.to)
		tt.Frame()
		plain, _ := c.mount(t, c.to)
		if string(tt.Image().Pix) != string(plain.Image().Pix) {
			t.Errorf("%s时应直接显示新内容", name)
		}
	}
}

func TestSkyEasesBetweenWeathersWithoutJumps(t *testing.T) {
	const frame = 1.0 / 60
	k := &sky{mix: skyMixes[SkyClear]}
	target := skyMixes[SkyDownpour]
	settled, prev := false, k.mix
	for i := 0; i < 240 && !settled; i++ {
		if i == 20 { // 还没变完又换了一天
			target = skyMixes[SkySnow]
		}
		settled = k.approach(target, frame)
		for part := range k.mix {
			if step := math.Abs(k.mix[part] - prev[part]); step > 0.09 {
				t.Fatalf("第 %d 帧第 %d 项一下变了 %.3f", i, part, step)
			}
			if v := k.mix[part]; v < -0.01 || v > 1.01 {
				t.Fatalf("第 %d 帧第 %d 项越界：%.3f", i, part, v)
			}
		}
		prev = k.mix
	}
	if !settled || k.mix != target {
		t.Fatalf("4 秒内应停在目标天气：%v", k.mix)
	}
}
