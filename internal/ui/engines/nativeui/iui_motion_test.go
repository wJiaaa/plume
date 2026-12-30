// iui_motion_test.go 校验互动内容的过渡：作答后平滑让位，恢复的内容一打开就在原位，读数位数固定。
package nativeui

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

const motionQuiz = `<Quiz title="小测" name="q">
  <Question prompt="1+1 等于几？" options={["一","二","三"]} answer="二" explain="一加一得二。" />
  <Question prompt="2+2 等于几？" options={["四","五"]} answer="A" />
</Quiz>`

func mountMotion(t *testing.T, src string, st *BlockState) *ui.Tester {
	t.Helper()
	pal := testPalette(false)
	pal.Reduced = false
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Background(pal.Shell)).Children(func() {
			RenderLive(func() string { return src }, nil, st, RenderOptions{
				Key: "motion", PaneKey: "motion", Interactive: func() bool { return true }, Settled: true,
			})
		})
	}, 700, 700)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()
	return tt
}

func TestAnswerSlidesLaterQuestionsDown(t *testing.T) {
	st := NewBlockState()
	tt := mountMotion(t, motionQuiz, st)
	before := tt.Image()
	clickAll(t, tt, "二")
	frames, prev := 0, before
	for range 60 {
		tt.Advance(16 * time.Millisecond)
		if now := tt.Image(); chartImagesDiffer(prev, now) {
			frames, prev = frames+1, now
		}
	}
	if frames < 8 {
		t.Fatalf("解析出现时画面只变化了 %d 帧，像是一下子跳过去的", frames)
	}
	tt.MoveTo(ui.Point{X: 1, Y: 1})
	tt.Advance(time.Second)

	again := mountMotion(t, motionQuiz, st)
	first := again.Image()
	if again.FrameRequested() {
		t.Fatal("恢复已作答的测验不应重播动画")
	}
	again.Advance(time.Second)
	if chartImagesDiffer(first, again.Image()) {
		t.Fatal("恢复已作答的测验，第一帧就应在最终位置")
	}
	if !again.HasText("一加一得二。") || !again.HasText("1 of 2 answered") {
		t.Fatalf("恢复后应保留解析与进度，texts=%q", again.Texts())
	}
}

func TestReadoutsKeepTheirWidthWhileDragging(t *testing.T) {
	for _, c := range []struct {
		value, step float64
		want        string
	}{
		{4, 0.05, "4.00"}, {3.95, 0.05, "3.95"}, {4.2, 0.1, "4.2"}, {4, 1, "4"}, {-3, 0.5, "-3.0"}, {12000, 100, "12,000"},
	} {
		if got := sliderText(c.value, c.step); got != c.want {
			t.Errorf("步长 %v 时 %v 应显示 %q，得到 %q", c.step, c.value, c.want, got)
		}
	}
	for text, want := range map[string]string{"-0.72": "−0.72", "-": "-", "-abc": "-abc", "3-4": "3-4", "": ""} {
		if got := minusSign(text); got != want {
			t.Errorf("%q 应显示 %q，得到 %q", text, want, got)
		}
	}
}

func TestStatAndSliderShareOneNumberOnEveryStep(t *testing.T) {
	src := `<State a={0.5} />
<Row><Stat label="正弦" value={num(sin(a), 2)}/></Row>
<Slider name="a" label="角" min={-3} max={3} step={0.5}/>`
	tt := mountMotion(t, src, NewBlockState())
	slider := func() ui.Rect {
		for _, box := range tt.AccessAll() {
			if box.Role == ui.RoleSlider {
				return box.Bounds
			}
		}
		t.Fatal("应有滑块")
		return ui.Rect{}
	}()
	tt.ClickAt(ui.Point{X: slider.X + 1, Y: slider.Y + slider.H/2})
	tt.Advance(16 * time.Millisecond)
	if !tt.HasExactText("−3.0") || !tt.HasExactText("−0.14") {
		t.Fatalf("拖到最左时滑块与数值应立刻同步，负号写法一致：%q", tt.Texts())
	}
}
