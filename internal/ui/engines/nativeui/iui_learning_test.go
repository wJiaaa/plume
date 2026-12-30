// iui_learning_test.go 校验学习类内容：测验判分、旧式公式计分的兼容、画图样板、复制文本与内容检查。
package nativeui

import (
	"os"
	"slices"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/engines/nativeui/dsl"
	"plume/internal/ui/tokens/theme"
)

func mountLearning(t *testing.T, src string, st *BlockState, w, h float32) (*ui.Tester, *[]Diagnostic) {
	t.Helper()
	pal := testPalette(false)
	var diags []Diagnostic
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Background(pal.Shell)).Children(func() {
			RenderLive(func() string { return src }, nil, st, RenderOptions{
				Key: "learn", PaneKey: "pane-learn", Interactive: func() bool { return true }, ReducedMotion: true,
				OnDiagnostics: func(d []Diagnostic, _ bool) { diags = append(diags, d...) },
			})
		})
	}, w, h)
	t.Cleanup(tt.Close)
	tt.Frame()
	return tt, &diags
}

func clickAll(t *testing.T, tt *ui.Tester, labels ...string) {
	t.Helper()
	for _, label := range labels {
		if err := tt.Click(label); err != nil {
			t.Fatalf("点击 %q 失败：%v，texts=%q", label, err, tt.Texts())
		}
		tt.Frame()
	}
}

func TestLearningSamplesRenderCleanly(t *testing.T) {
	for _, name := range []string{"js_quiz", "newton_third", "trig", "words", "web_architecture", "login_flow", "weather", "trip", "budget", "decide"} {
		for _, width := range []float32{800, 360} {
			tt, diags := mountLearning(t, loadIntelligentSample(t, name), NewBlockState(), width, 1600)
			if len(*diags) > 0 {
				t.Errorf("%s 宽 %.0f：不应有诊断 %+v", name, width, *diags)
			}
			for _, txt := range tt.Texts() {
				if r, ok := tt.Find(txt); ok && strings.TrimSpace(txt) != "" && (r.X < 15 || r.X+r.W > width-15) {
					t.Errorf("%s 宽 %.0f：文字 %q 超出正文宽度 %+v", name, width, txt, r)
				}
			}
		}
	}
}

func TestQuizScoresByProgram(t *testing.T) {
	src := `<Quiz title="小测" name="q">
  <Question prompt="1+1 等于几？" options={["一","二","三"]} answer="二" explain="一加一得二。" />
  <Question prompt="2+2 等于几？" options={["四","五"]} answer="A" />
</Quiz>`
	st := NewBlockState()
	tt, diags := mountLearning(t, src, st, 700, 700)
	if len(*diags) > 0 {
		t.Fatalf("不应有诊断：%+v", *diags)
	}
	if tt.HasText("一加一得二。") {
		t.Fatal("作答前不应露出解析")
	}
	clickAll(t, tt, "二")
	if !tt.HasText("一加一得二。") {
		t.Fatalf("点选后应立即给出解析，texts=%q", tt.Texts())
	}
	clickAll(t, tt, "五")
	if !tt.HasText("50 points") {
		t.Fatalf("答对一半应得 50 分，texts=%q", tt.Texts())
	}
	copied := RenderBlockForCopy(src, st)
	for _, want := range []string{"### 小测", "1. 1+1 等于几？", "- [x] B. 二", "- [x] B. 五", "> 一加一得二。"} {
		if !strings.Contains(copied, want) {
			t.Errorf("复制文本缺少 %q：\n%s", want, copied)
		}
	}
	if blank := RenderBlockForCopy(src, nil); strings.Contains(blank, "一加一得二。") || strings.Contains(blank, "[x]") {
		t.Errorf("未作答时复制文本不应带解析或勾选：\n%s", blank)
	}
}

// 漏选时，没选的正确项不能和选中的长得一样，否则看着像全选对了却判错。
func TestQuizTellsMissedOptionsFromPickedOnes(t *testing.T) {
	src := `<Quiz name="q"><Question prompt="哪些是偶数？" options={["二","三","四"]} answer={["A","C"]} /></Quiz>`
	tt, _ := mountLearning(t, src, NewBlockState(), 700, 500)
	clickAll(t, tt, "四", "Check")
	if !tt.HasText("Not all of them. The answer is A, C") {
		t.Fatalf("只漏选时应说没选全，texts=%q", tt.Texts())
	}
	picked := map[string]bool{}
	for _, box := range tt.AccessAll() {
		if box.Role == ui.RoleCheckBox {
			picked[box.Name] = box.Checked
		}
	}
	if picked["A. 二"] || !picked["C. 四"] {
		t.Fatalf("读屏只应把用户选的念作已选中：%v", picked)
	}
}

// 早先的回答用公式拿选项字母和选择结果比较，而控件保存的是选项原文，全部答对也显示 0 分。
func TestFormulaScoringAcceptsOptionLetters(t *testing.T) {
	for _, op := range []string{"==", "==="} {
		src := `<State q1="" q2="" />
<Calc right={(q1 ` + op + ` "B" ? 1 : 0) + (q2 ` + op + ` "A" ? 1 : 0)} />
<Choice name="q1" label="第一题" options={["A. 甲","B. 乙"]} />
<Choice name="q2" label="第二题" options={["丙","丁"]} />
<Text>得分 {right * 50}</Text>`
		tt, _ := mountLearning(t, src, NewBlockState(), 700, 500)
		clickAll(t, tt, "B. 乙", "丙")
		if !tt.HasText("得分 100") {
			t.Errorf("%s：全部答对应得满分，texts=%q", op, tt.Texts())
		}
		clickAll(t, tt, "丁")
		if !tt.HasText("得分 50") {
			t.Errorf("%s：改错一题应扣分，texts=%q", op, tt.Texts())
		}
	}
}

func TestSliderMovesFigureAndReadouts(t *testing.T) {
	st := NewBlockState()
	tt, _ := mountLearning(t, loadIntelligentSample(t, "trig"), st, 800, 600)
	if !tt.HasText("0.574") {
		t.Fatalf("35 度的正弦应为 0.574，texts=%q", tt.Texts())
	}
	before := tt.Image()
	st.SetValue("a", 90.0)
	tt.Frame()
	if !tt.HasText("1.000") || !tt.HasText("不存在") {
		t.Fatalf("90 度时正弦为 1、正切不存在，texts=%q", tt.Texts())
	}
	if string(before.Pix) == string(tt.Image().Pix) {
		t.Fatal("改变角度后图形应跟着变化")
	}
}

func TestContentProblemsAreReported(t *testing.T) {
	for code, src := range map[string]string{
		"quiz_empty":             `<Quiz title="空" />`,
		"quiz_few_options":       `<Quiz><Question prompt="甲" options={["一"]} answer="一" /></Quiz>`,
		"quiz_answer_mismatch":   `<Quiz><Question prompt="甲" options={["一","二"]} answer="三" /></Quiz>`,
		"figure_empty":           `<Figure x={[0,1]} y={[0,1]}></Figure>`,
		"figure_shape":           `<Figure><Arrow label="力" /></Figure>`,
		"figure_curve":           `<Figure x={[0,1]}><Curve fn="sin(" /></Figure>`,
		"figure_body":            `<Figure><Body kind="dragon" at={[0,0]} /></Figure>`,
		"figure_drag":            `<Figure><Point at={[0,0]} dragX="nope" /></Figure>`,
		"cards_empty":            `<Flashcards title="空" />`,
		"cards_empty_face":       `<Flashcards><Flashcard front="甲" /></Flashcards>`,
		"cards_no_pronunciation": `<Flashcards><Flashcard front="thrive" back="茁壮成长" /></Flashcards>`,
		"cards_duplicate":        `<Flashcards><Flashcard front="甲" back="一" /><Flashcard front="甲" back="二" /></Flashcards>`,
		"diagram_empty":          `<Diagram label="空" />`,
		"diagram_node_id":        `<Diagram><Node id="a" label="甲" /><Node id="a" label="乙" /></Diagram>`,
		"diagram_edge":           `<Diagram><Node id="a" label="甲" /><Edge from="a" to="b" /></Diagram>`,
		"weather_empty":          `<Weather place="杭州" />`,
		"weather_kind":           `<Weather place="杭州" temp={18} text="不知道" />`,
		"weather_hours":          `<Weather temp={18} kind="晴"><Day label="今天" kind="晴" hours={[[8,"暂无"]]} /></Weather>`,
		"figure_out_of_view":     `<Figure x={[-5,5]} y={[-1,1]} play={4}><Body kind="ball" at={[t*t*50, 0]} /></Figure>`,
	} {
		blk, _, err := ParseLenient(src, false)
		if err != nil {
			t.Errorf("%s：解析失败 %v", code, err)
			continue
		}
		_, _, diags, err := ResolveBlockLenient(blk, nil, false)
		if err != nil {
			t.Errorf("%s：求值失败 %v", code, err)
			continue
		}
		if !slices.ContainsFunc(diags, func(d Diagnostic) bool { return d.Code == code }) {
			t.Errorf("应报告 %s，实际 %+v", code, diags)
		}
		if _, _, streaming, err := ResolveBlockLenient(blk, nil, true); err == nil && slices.ContainsFunc(streaming, func(d Diagnostic) bool { return d.Code == code }) {
			t.Errorf("%s：内容还没写完时不应提前报告", code)
		}
	}
}

func TestReplyProblemsSkipsWhatIsCorrectedAutomatically(t *testing.T) {
	cases := []struct{ name, block, want string }{
		{"答案不在选项里", `<Quiz><Question prompt="1+1" options={["2","3"]} answer="4"/></Quiz>`, "quiz_answer_mismatch"},
		{"图形缺坐标", `<Figure x={[0,1]} y={[0,1]}><Line from={[0,0]}/></Figure>`, "figure_shape"},
		{"空内容", " ", "empty_block"},
		{"漏写结束标签可自动补上", `<Card title="a"><Text>好</Text>`, ""},
		{"多包一层的标签可自动拆开", `<Checks><Check label="护照"/><Check label="签证"/></Checks>`, ""},
		{"没有内容的未知标签要重写", `<Gauge value={3}/>`, "unknown_component"},
		{"坐标漏写方括号可自动补上", `<Figure x={[0,4]} y={[0,4]}><Point at={1+1, 2} label="A"/></Figure>`, ""},
		{"坐标套了引号可自动拆开", `<State a={3}/><Figure x={[0,4]} y={[0,4]}><Polygon points={"[[0,0],[a,0],[a,2]]"}/></Figure>`, ""},
		{"脚本语言写法", `<State a={3} on={false}/><If when={not on and a > 1}><Text>{a.toFixed(2) + " 米"}</Text></If>`, ""},
		{"引号没配对要重写", `<Stat label="吃了{"x"}+eaten+{"y"} kcal/天" value={1} unit="kg"/>`, "garbled_tag"},
		{"文字里提到脚本标签不算脚本", `<Diagram name="d"><Node id="a" label="解析" note="遇到 <script> 会暂停"/><Node id="b" label="绘制"/><Edge from="a" to="b"/></Diagram>`, ""},
		{"标题里的 JavaScript: 不算脚本", `<Quiz title="JavaScript: 5 道基础题"><Question prompt="1+1" options={["2","3"]} answer="A"/></Quiz>`, ""},
		{"真的脚本标签要拦下", `<Text>a</Text><script>alert(1)</script>`, "unsafe_payload"},
		{"脚本地址要拦下", `<Text>[点我](javascript:alert(1))</Text>`, "unsafe_payload"},
		{"带空格的脚本地址要拦下", `<Text label="javascript: alert(1)">a</Text>`, "unsafe_payload"},
		{"卡片写在容器外面可自动收回", `<Flashcards name="v" title="动词"/><Flashcard front="食べる" sub="たべる" back="吃"/><Flashcard front="見る" sub="みる" back="看"/>`, ""},
		{"公式里套算出来的数", "<State a={30}/><Formula tex={String.raw`\\sin^2 a = (\\text{${round(pow(sin(rad(a)),2)*100)/100}}) \\\\ \\text{it's ok}`}/>", ""},
		{"反引号文字", "<State n={3}/><Text label={`共 ${n} 天`}>好</Text>", ""},
		{"多写的属性可忽略", `<Text foo="1">好</Text>`, ""},
		{"正常内容", `<Quiz><Question prompt="1+1" options={["2","3"]} answer="A"/></Quiz>`, ""},
	}
	for _, tc := range cases {
		got := strings.Join(ReplyProblems("前文\n\n```ui\n"+tc.block+"\n```\n\n```go\nx := 1\n```\n"), "|")
		if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
			t.Errorf("%s：期望含 %q，实际 %q", tc.name, tc.want, got)
		}
	}
	for _, name := range []string{"js_quiz", "newton_third", "trig", "words", "web_architecture", "login_flow", "weather", "trip", "budget", "decide"} {
		raw, err := os.ReadFile("testdata/intelligent/" + name + ".ui")
		if err != nil {
			t.Fatal(err)
		}
		if got := BlockProblems(string(raw)); len(got) != 0 {
			t.Errorf("样板 %s 不应有问题：%v", name, got)
		}
	}
}

func TestTabsOfSimilarHeightShareOneHeight(t *testing.T) {
	src := `<Tabs id="t"><Tab id="a" label="短"><Text>一行</Text></Tab>` +
		`<Tab id="b" label="长"><Text>第一行</Text><Text>第二行</Text><Text>第三行</Text></Tab>` +
		`<Tab id="c" label="很长"><Figure label="图" height={420} x={[0,1]} y={[0,1]}><Line from={[0,0]} to={[1,1]} /></Figure><Text>尾</Text></Tab></Tabs><Text>后面的文字</Text>`
	st := NewBlockState()
	tt, diags := mountLearning(t, src, st, 600, 800)
	below := func() float32 {
		t.Helper()
		for range 4 {
			tt.Frame()
		}
		for _, info := range tt.AccessAll() {
			if info.Name == "后面的文字" {
				return info.Bounds.Y
			}
		}
		t.Fatalf("没有找到页签后面的文字，texts=%q", tt.Texts())
		return 0
	}
	short := below()
	if len(*diags) > 0 {
		t.Fatalf("样例不应有诊断：%v", *diags)
	}
	if err := tt.Click("长"); err != nil {
		t.Fatal(err)
	}
	first := below()
	if first <= short {
		t.Fatalf("没看过的页签下方不应预先留白：%v -> %v", short, first)
	}
	if err := tt.Click("短"); err != nil {
		t.Fatal(err)
	}
	if got := below(); got != first {
		t.Fatalf("高度相近的页签来回切换时下方文字不应移动：%v -> %v", first, got)
	}
	if err := tt.Click("很长"); err != nil {
		t.Fatal(err)
	}
	if got := below(); got <= first+300 {
		t.Fatalf("高出很多的页签应按自己的高度展开：%v -> %v", first, got)
	}
	if err := tt.Click("短"); err != nil {
		t.Fatal(err)
	}
	if got := below(); got != first {
		t.Fatalf("回到矮的页签时不应留下大片空白：%v -> %v", first, got)
	}
}

func TestFlashcardsFlipMarkAndRepeatMissedOnes(t *testing.T) {
	src := `<Flashcards name="w" title="单词">
  <Flashcard front="thrive" sub="/θraɪv/" pos="v." back="茁壮成长" example="Few plants thrive without sunlight." translation="没有阳光，很少有植物能长得好。" />
  <Flashcard front="subtle" sub="/ˈsʌtl/" back="细微的" />
</Flashcards>`
	st := NewBlockState()
	tt, diags := mountLearning(t, src, st, 700, 500)
	if len(*diags) > 0 || tt.HasText("茁壮成长") {
		t.Fatalf("开头应只显示正面：diags=%+v texts=%q", *diags, tt.Texts())
	}
	clickAll(t, tt, "thrive")
	if !tt.HasText("v. 茁壮成长") || !tt.HasText("/θraɪv/") || !tt.HasText("没有阳光，很少有植物能长得好。") {
		t.Fatalf("翻面后应显示音标、释义和译文，texts=%q", tt.Texts())
	}
	clickAll(t, tt, "I know it", "Don't know")
	if !tt.HasText("1 of 2 remembered") || !tt.HasText("细微的") || !tt.HasText("/ˈsʌtl/") {
		t.Fatalf("过完应给出结果并列出不熟的，texts=%q", tt.Texts())
	}
	restored := NewBlockState()
	if err := restored.Restore(st.MarshalState()); err != nil {
		t.Fatal(err)
	}
	again, _ := mountLearning(t, src, restored, 700, 500)
	clickAll(t, again, "Practice the 1 you missed")
	if !again.HasText("subtle") || !again.HasText("1 / 1") || again.HasText("thrive") {
		t.Fatalf("再练只应包含不认识的，texts=%q", again.Texts())
	}
	clickAll(t, again, "I know it")
	if !again.HasText("2 of 2 remembered") {
		t.Fatalf("再练后应累计结果，texts=%q", again.Texts())
	}
	if copied := RenderBlockForCopy(src, nil); !strings.Contains(copied, "- **thrive** /θraɪv/：v. 茁壮成长。Few plants") {
		t.Errorf("复制文字应包含释义和例句：\n%s", copied)
	}
}

func TestDiagramShowsNoteAndWalksSteps(t *testing.T) {
	st := NewBlockState()
	tt, _ := mountLearning(t, loadIntelligentSample(t, "web_architecture"), st, 700, 700)
	clickAll(t, tt, "网关")
	if st.Spots["arch"] != "gate" || !tt.HasText("所有请求的入口：先验证登录，再按地址分给对应的服务。出现大量请求时在这里限流。") {
		t.Fatalf("点模块应显示它的说明：spot=%q texts=%q", st.Spots["arch"], tt.Texts())
	}
	clickAll(t, tt, "网关")
	if st.Spots["arch"] != "" {
		t.Fatalf("再点一次应取消选中：%q", st.Spots["arch"])
	}

	st = NewBlockState()
	tt, _ = mountLearning(t, loadIntelligentSample(t, "login_flow"), st, 700, 800)
	clickAll(t, tt, "Next", "Next", "不对，重发")
	if got := st.Spots["login"]; got != "open\nsend\ncheck\nsend" {
		t.Fatalf("分岔应按所选去路前进：%q", got)
	}
	clickAll(t, tt, "Back", "对", "不是", "Start over")
	if got := st.Spots["login"]; got != "" {
		t.Fatalf("走到头后应能从头开始：%q", got)
	}
}

func TestWeatherShowsOnlyKnownFigures(t *testing.T) {
	st := NewBlockState()
	tt, _ := mountLearning(t, loadIntelligentSample(t, "weather"), st, 700, 700)
	if !tt.HasText("18°") || !tt.HasText("杭州 · 今天 · 14:00") {
		t.Fatalf("应先显示此刻的天气，texts=%q", tt.Texts())
	}
	clickAll(t, tt, "周五")
	if !tt.HasText("杭州 · 周五") || !tt.HasText("Snow") || !tt.HasText("Low −2°") {
		t.Fatalf("点某一天应整块切换，texts=%q", tt.Texts())
	}
	daily := `<Weather place="杭州" temp={18} kind="多云"><Day label="今天" kind="雨" high={19} low={13} /><Day label="明天" kind="晴" high={15} low={9} /></Weather>`
	tt, _ = mountLearning(t, daily, NewBlockState(), 700, 500)
	for _, box := range tt.AccessAll() {
		if box.Role == ui.RoleSlider {
			t.Fatal("没有逐时数据时不应出现逐时曲线")
		}
	}
}

func TestSlidersUpdateEveryNumberInCommonAsks(t *testing.T) {
	for _, tc := range []struct {
		sample, name string
		value        float64
		want         []string
	}{
		{"budget", "rent", 5000, []string{"固定支出", "5,000 元 (42%)", "3,000 元 (25%)", "4,000 元 (33%)"}},
		{"trip", "people", 4, []string{"2 间，1 晚，每间 420 元", "3,300"}},
		{"decide", "life", 5, []string{"按你的取舍，留在现在更合适"}},
	} {
		st := NewBlockState()
		tt, diags := mountLearning(t, loadIntelligentSample(t, tc.sample), st, 360, 1200)
		if len(*diags) > 0 {
			t.Fatalf("%s 不应有诊断：%+v", tc.sample, *diags)
		}
		st.SetValue(tc.name, tc.value)
		tt.Frame()
		tt.Frame()
		all := strings.Join(tt.Texts(), "\n")
		for _, want := range tc.want {
			if !strings.Contains(all, want) {
				t.Errorf("%s 改 %s 后应出现 %q，texts=%q", tc.sample, tc.name, want, tt.Texts())
			}
		}
	}
}

func TestTemplateTextKeepsTeXAndFillsNumbers(t *testing.T) {
	scope := map[string]any{"s": 0.7071, "name": "正弦"}
	for src, want := range map[string]string{
		"String.raw`\\sin a = \\text{${round(s*100)/100}}`": `\sin a = \text{0.71}`,
		"String.raw`a \\\\ b`":                              `a \\ b`,
		"`\\\\frac{1}{2} ${name}`":                          `\frac{1}{2} 正弦`,
		"`价格 \\$5，it's {ok}`":                               "价格 $5，it's {ok}",
		"`${s > 0.5 ? `大` : `小`}`":                          "大",
		"`长度 ` + 3":                                         "长度 3",
	} {
		got, err := dsl.EvalExprWithBudget(src, scope, dsl.NewEvalBudget(MaxEvalSteps), 0)
		if err != nil || got != want {
			t.Errorf("%s = %q（%v），期望 %q", src, got, err, want)
		}
	}
	for _, src := range []string{"`没写完", "`${1+}`", strings.Repeat("`${", 200)} {
		if _, err := dsl.EvalExprWithBudget(src, scope, dsl.NewEvalBudget(MaxEvalSteps), 0); err == nil {
			t.Errorf("%.20q 应报错", src)
		}
	}
}

// 两个页签各声明一次同名变量时，滑块、图形和算出来的数必须用同一个初值。
func TestRepeatedStateUsesFirstValueEverywhere(t *testing.T) {
	src := `<Tabs><Tab label="一"><State a={45}/><Stat label="x" value={a}/><Slider name="a" min={0} max={360}/></Tab>` +
		`<Tab label="二"><State a={90} amp={2}/><Stat label="y" value={a+amp}/></Tab></Tabs>`
	roots, defs, diags, err := ResolveLenient(src, nil, false)
	if err != nil || len(diags) > 0 {
		t.Fatalf("解析失败：%v %v", err, diags)
	}
	if defs["a"] != 45.0 || defs["amp"] != 2.0 {
		t.Fatalf("默认值应取第一次声明：%v", defs)
	}
	var stats []any
	var walk func([]*ResolvedNode)
	walk = func(list []*ResolvedNode) {
		for _, n := range list {
			if n.Type == CompStat {
				stats = append(stats, n.Props["value"])
			}
			walk(n.Children)
		}
	}
	walk(roots)
	if len(stats) != 2 || stats[0] != 45.0 || stats[1] != 47.0 {
		t.Fatalf("算出来的数应与滑块一致：%v", stats)
	}
}
