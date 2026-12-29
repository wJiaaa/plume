// iui_arrival_test.go 验证边生成边出现的内容最终与成品逐像素一致，且历史内容一打开就是成品、不播任何动画。
package nativeui

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

var arrivalSamples = map[string]string{
	"函数图": `<State a={1}/>
<Figure label="抛物线" x={[-4,4]} y={[-2,8]}>
<Curve y="a*x^2" color="blue" label="y=ax²"/>
<Point x={0} y={0} label="顶点"/>
<Line from={[-3,1]} to={[3,4]} dashed={true}/>
<Slider name="a" min={-2} max={2} step={0.1}/>
</Figure>`,
	"几何": `<Figure label="圆与三角形" x={[-6,6]} y={[-4,4]} equal={true}>
<Circle x={0} y={0} r={3}/>
<Polygon points={[[-3,0],[3,0],[0,3]]}/>
<Arrow from={[0,0]} to={[0,3]} label="r"/>
</Figure>`,
	"流程图": `<Diagram label="下单流程" note="先付款后发货">
<Node id="a" label="下单"/><Node id="b" label="付款"/><Node id="c" label="发货"/><Node id="d" label="取消"/>
<Edge from="a" to="b" label="确认"/><Edge from="b" to="c"/><Edge from="a" to="d" label="超时"/>
</Diagram>`,
	"时序图": `<Diagram label="登录" steps={true} kind="sequence">
<Node id="u" label="用户"/><Node id="s" label="服务器"/>
<Edge from="u" to="s" label="提交密码"/><Edge from="s" to="u" label="返回令牌"/><Edge from="u" to="s" label="携带令牌访问"/>
</Diagram>`,
	"柱图": `<Chart name="成绩" kind="bar" x="段" y=["人数"] data={[{"段":"及格","人数":3},{"段":"良好","人数":7},{"段":"优秀","人数":12}]}/>`,
	"折线": `<Chart name="气温" kind="line" x="月" y="北京,广州" data={[{"月":"1","北京":-3,"广州":14},{"月":"2","北京":0,"广州":15},{"月":"3","北京":7,"广州":18}]}/>`,
	"饼图": `<Chart name="支出" kind="pie" data={[{"label":"房租","value":42},{"label":"吃饭","value":26},{"label":"交通","value":8}]}/>`,
	"测验": `<Quiz title="小测" name="q">
<Question prompt="1+1 等于几？" options={["一","二","三"]} answer="二" explain="一加一得二。"/>
<Question prompt="2+2 等于几？" options={["四","五"]} answer="A"/>
</Quiz>`,
	"单词卡": `<Flashcards name="w" title="单词">
<Flashcard front="thrive" sub="/θraɪv/" pos="v." back="茁壮成长" example="Few plants thrive without sunlight." translation="没有阳光，很少有植物能长得好。"/>
<Flashcard front="subtle" sub="/ˈsʌtl/" back="细微的"/>
</Flashcards>`,
	"雷达": `<Chart name="能力" kind="radar" max={100} y={["甲"]} data={[{"项目":"速度","甲":90},{"项目":"力量","甲":70},{"项目":"传球","甲":85},{"项目":"射门","甲":78}]}/>`,
}

type arrivalHarness struct {
	*ui.Tester
	src  *ui.Signal[string]
	open *ui.Signal[bool]
}

func mountArrival(t *testing.T, src string, open bool) *arrivalHarness {
	t.Helper()
	h := &arrivalHarness{src: ui.NewSignal(src), open: ui.NewSignal(open)}
	pal := theme.Compute(false, s.Hex("#339cff"), 0.6)
	h.Tester = ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Background(pal.Shell)).Children(func() {
			RenderLive(h.src.Get, h.open.Get, NewBlockState(), RenderOptions{
				Key: "arrive", PaneKey: "arrive", Interactive: func() bool { return true }, Settled: !open,
			})
		})
	}, 720, 640)
	t.Cleanup(h.Close)
	h.Frame()
	h.Frame()
	return h
}

func TestArrivingContentEndsIdenticalToFinished(t *testing.T) {
	for name, src := range arrivalSamples {
		t.Run(name, func(t *testing.T) {
			finished := mountArrival(t, src, false)
			atOnce := finished.Image()
			if finished.FrameRequested() {
				t.Fatal("历史内容打开后不应播放动画")
			}
			finished.Advance(time.Second)
			if chartImagesDiffer(atOnce, finished.Image()) {
				t.Fatal("历史内容的第一帧应就是成品")
			}

			live, runes := mountArrival(t, "", true), []rune(src)
			moved := 0
			prev := live.Image()
			for n := 0; n < len(runes); n += 4 {
				live.src.Set(string(runes[:min(len(runes), n+4)]))
				live.Advance(16 * time.Millisecond)
				if now := live.Image(); chartImagesDiffer(prev, now) {
					moved, prev = moved+1, now
				}
			}
			live.src.Set(src)
			live.open.Set(false)
			for range 150 {
				live.Advance(16 * time.Millisecond)
				if now := live.Image(); chartImagesDiffer(prev, now) {
					moved, prev = moved+1, now
				}
			}
			if live.FrameRequested() {
				t.Fatal("写完并画好后应停止出帧")
			}
			if chartImagesDiffer(live.Image(), atOnce) {
				t.Fatal("生成过程结束后的画面应与成品逐像素一致")
			}
			if moved < 15 {
				t.Fatalf("内容只变化了 %d 帧，像是一下子蹦出来的", moved)
			}
		})
	}
}
