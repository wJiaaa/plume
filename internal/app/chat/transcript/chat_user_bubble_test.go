package transcript

import (
	"math"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/llm"
	"plume/internal/ui/tokens/theme"
)

func TestUserBubbleReusesChipsUntilLocaleChanges(t *testing.T) {
	app := newWiringTestApp()
	pane := app.Composer.Panes.Primary
	pane.SessionID = "bubble"
	message := &statetranscript.ChatMessage{
		Id: 1, Mine: true, Text: "【图片 1】与【Image 1】",
		Images: []llm.Content{{Type: "image", Name: "shot.png"}},
	}
	session := &state.SessionView{Id: pane.SessionID, Messages: []*statetranscript.ChatMessage{message}}
	app.Views[session.Id] = session
	chips := map[ui.Element]map[int]string{}
	tester := ui.NewTester(func() {
		newView(app, &Host{}).buildUserBubbleFor(session, pane, message,
			func() bool { return true }, func() bool { return false }, false, nil, nil, nil,
			func() float32 { return 520 }, chips, nil)
	}, 640, 320)
	defer tester.Close()
	tester.SetLocale("zh-Hans")
	tester.Frame()
	if len(chips) != 1 || !tester.HasExactText("图片 1") {
		t.Fatalf("首次挂载未匹配中文芯片：%q", tester.Texts())
	}
	for paragraph := range chips {
		app.ViewSignal(session.Id, session).BumpMessages()
		tester.Frame()
		if _, reused := chips[paragraph]; !reused {
			t.Fatal("无关聊天更新重建了气泡段落")
		}
	}
	tester.SetLocale("en")
	tester.Frame()
	if len(chips) != 1 || !tester.HasExactText("Image 1") {
		t.Fatalf("切换语言后未更新自动编号芯片：%q", tester.Texts())
	}
	assertCleanReactive(t, tester)
}

func TestUserBubbleHoverHitExcludesLeftBlankArea(t *testing.T) {
	app := newWiringTestApp()
	app.Prefs.SetReduceMotion("on")
	cp := app.Composer.Panes.Primary
	cp.SessionID = "bubble-hover"
	msg := &statetranscript.ChatMessage{
		Id: 7, Seq: 1, Mine: true, Text: "短消息", Done: true,
		CreatedAt: time.Date(2026, 12, 18, 10, 6, 0, 0, time.Local),
	}
	sv := &state.SessionView{Id: cp.SessionID, Messages: []*statetranscript.ChatMessage{msg}}
	app.Views[sv.Id] = sv
	p := theme.Compute(false, s.Hex("#3b82f6"), 0)

	tt := ui.NewTester(func() {
		theme.Bind(ui.NewSignal(p))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
			newView(app, &Host{}).buildUserBubbleFor(sv, cp, msg,
				func() bool { return true }, func() bool { return false }, true, nil, nil, nil,
				func() float32 { return 560 }, nil, nil)
		})
	}, 640, 180)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()

	bubbleRect, ok := tt.Find("短消息")
	if !ok {
		t.Fatalf("未找到用户气泡文本，texts=%q", tt.Texts())
	}
	var copyRect ui.Rect
	for _, acc := range tt.AccessAll() {
		if acc.Role == ui.RoleButton && strings.Contains(acc.Name, "复制") {
			copyRect = acc.Bounds
			break
		}
	}
	if copyRect.W <= 0 || copyRect.H <= 0 {
		t.Fatalf("未找到复制按钮边界，texts=%q", tt.Texts())
	}
	countInk := func(r ui.Rect) int {
		img := tt.Image()
		b := img.Bounds()
		x0, y0 := max(b.Min.X, int(math.Floor(float64(r.X)))), max(b.Min.Y, int(math.Floor(float64(r.Y))))
		x1, y1 := min(b.Max.X, int(math.Ceil(float64(r.X+r.W)))), min(b.Max.Y, int(math.Ceil(float64(r.Y+r.H))))
		n := 0
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				off := img.PixOffset(x, y)
				if (int(img.Pix[off])+int(img.Pix[off+1])+int(img.Pix[off+2]))/3 < 235 {
					n++
				}
			}
		}
		return n
	}

	// 悬停在气泡左侧空白区，操作条必须保持不可见。
	tt.MoveTo(ui.Point{X: 12, Y: bubbleRect.Y + bubbleRect.H/2})
	tt.Frame()
	if ink := countInk(copyRect); ink != 0 {
		t.Fatalf("悬停在气泡左侧空白区不应显示操作条：ink=%d copyRect=%+v bubbleRect=%+v", ink, copyRect, bubbleRect)
	}

	// 悬停到气泡本体，操作条应显现。
	tt.MoveTo(ui.Point{X: bubbleRect.X + bubbleRect.W/2, Y: bubbleRect.Y + bubbleRect.H/2})
	tt.Frame()
	if ink := countInk(copyRect); ink == 0 {
		t.Fatalf("悬停在气泡本体时操作条应可见：copyRect=%+v", copyRect)
	}

	// 向下移到复制按钮，操作条仍保持可见。
	tt.MoveTo(ui.Point{X: copyRect.X + copyRect.W/2, Y: copyRect.Y + copyRect.H/2})
	tt.Frame()
	if ink := countInk(copyRect); ink == 0 {
		t.Fatalf("从气泡移至复制按钮时操作条应保持可见：copyRect=%+v", copyRect)
	}
	assertCleanReactive(t, tt)
}

func TestUserBubbleInlineChipsFollowZeroRebuildThemeSwitch(t *testing.T) {
	app := newWiringTestApp()
	app.Prefs.SetReduceMotion("on")
	cp := app.Composer.Panes.Primary
	cp.SessionID = "bubble-theme"
	msg := &statetranscript.ChatMessage{
		Id: 9, Seq: 1, Mine: true, Done: true,
		Text:   "【图片 1】这个指示器的点赞和拉踩删掉吧",
		Images: []llm.Content{{Type: "image", Name: "shot.png"}},
	}
	sv := &state.SessionView{Id: cp.SessionID, Messages: []*statetranscript.ChatMessage{msg}}
	app.Views[sv.Id] = sv

	lightPal := theme.Compute(false, theme.AccentBlue, 0)
	darkPal := theme.Compute(true, theme.AccentBlue, 0)
	palSig := ui.NewSignal(lightPal)
	chips := map[ui.Element]map[int]string{}

	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Column().Style(
			s.Width(s.Fill), s.Height(s.Fill),
			s.Background(theme.ColorOf(palSig, func(cur theme.Palette) s.Color { return cur.Shell })),
		).Children(func() {
			newView(app, &Host{}).buildUserBubbleFor(sv, cp, msg,
				func() bool { return true }, func() bool { return false }, true, nil, nil, nil,
				func() float32 { return 560 }, chips, nil)
		})
	}, 640, 260)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()

	if len(chips) != 1 {
		t.Fatalf("首次挂载应注册 1 个内联芯片段落，got=%d", len(chips))
	}
	var initPara ui.Element
	for el := range chips {
		initPara = el
	}
	chipRect, ok := tt.Find("图片 1")
	if !ok || chipRect.W <= 0 || chipRect.H <= 0 {
		t.Fatalf("未找到内联图片芯片，texts=%q", tt.Texts())
	}
	paraRect := ui.Untrack(initPara.Bounds)
	if paraRect.W <= chipRect.W+20 {
		t.Fatalf("芯片段落宽度异常：para=%+v chip=%+v", paraRect, chipRect)
	}

	// 不重建气泡，直接经响应式主题信号从浅色切至深色，验证芯片文字与正文均切换为亮色前景。
	palSig.Set(darkPal)
	tt.SetDark(true)
	tt.Frame()

	if _, reused := chips[initPara]; !reused {
		t.Fatal("切换明暗主题不应重建用户消息气泡段落")
	}

	img := tt.Image()
	b := img.Bounds()
	countBrightGray := func(x0, y0, x1, y1 int) int {
		x0, y0 = max(b.Min.X, x0), max(b.Min.Y, y0)
		x1, y1 = min(b.Max.X, x1), min(b.Max.Y, y1)
		n := 0
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				px := img.RGBAAt(x, y)
				if px.R >= 160 && px.G >= 160 && px.B >= 160 &&
					absDiffInt(int(px.R), int(px.G)) <= 12 &&
					absDiffInt(int(px.G), int(px.B)) <= 12 {
					n++
				}
			}
		}
		return n
	}

	// 芯片右侧区域为「图片 1」标签文字（跳过左侧约 22px 图标与内边距）。
	chipLabelBright := countBrightGray(
		int(math.Floor(float64(chipRect.X+22))),
		int(math.Floor(float64(chipRect.Y))),
		int(math.Ceil(float64(chipRect.X+chipRect.W))),
		int(math.Ceil(float64(chipRect.Y+chipRect.H))),
	)
	if chipLabelBright < 15 {
		t.Fatalf("切至深色模式后芯片文字未切为亮色：brightPx=%d chipRect=%+v", chipLabelBright, chipRect)
	}

	// 芯片右方同段区域为用户消息正文。
	bodyBright := countBrightGray(
		int(math.Ceil(float64(chipRect.X+chipRect.W+4))),
		int(math.Floor(float64(paraRect.Y))),
		int(math.Ceil(float64(paraRect.X+paraRect.W))),
		int(math.Ceil(float64(paraRect.Y+paraRect.H))),
	)
	if bodyBright < 40 {
		t.Fatalf("切至深色模式后气泡正文未切为亮色：brightPx=%d paraRect=%+v chipRect=%+v", bodyBright, paraRect, chipRect)
	}
	assertCleanReactive(t, tt)
}

func absDiffInt(a, b int) int {
	if a > b {
		return a - b
	}
	return b - a
}

func TestUserBubbleSkillMentionCoexistsWithInlineMath(t *testing.T) {
	app := newWiringTestApp()
	app.Prefs.SetReduceMotion("on")
	app.Composer.Ac.Skills = []pane.LocalSkill{
		{Name: "plan", Path: "/tmp/skills/plan/SKILL.md"},
		{Name: "review", Path: "/tmp/skills/review/SKILL.md"},
	}
	cp := app.Composer.Panes.Primary
	cp.SessionID = "bubble-skill-math"
	msg := &statetranscript.ChatMessage{
		Id:   12,
		Seq:  1,
		Mine: true,
		Done: true,
		Text: "先用 $plan 和 $review 检查，再计算 $x^2$ 结果。",
	}
	sv := &state.SessionView{Id: cp.SessionID, Messages: []*statetranscript.ChatMessage{msg}}
	app.Views[sv.Id] = sv
	chips := map[ui.Element]map[int]string{}

	tt := ui.NewTester(func() {
		newView(app, &Host{}).buildUserBubbleFor(sv, cp, msg,
			func() bool { return true }, func() bool { return false }, false, nil, nil, nil,
			func() float32 { return 560 }, chips, nil)
	}, 640, 240)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()

	// 两枚技能引用均应保留为技能芯片，不得被单美元公式吞没。
	if !tt.HasText("$plan") || !tt.HasText("$review") {
		t.Fatalf("技能引用芯片缺失：texts=%q", tt.Texts())
	}
	// 行内公式 $x^2$ 应被渲染为公式内联对象（不再残留原始字面量 "$x^2$"）。
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, "$x^2$") {
			t.Fatalf("行内公式 $x^2$ 不应退化为原始文本：texts=%q", tt.Texts())
		}
	}
	assertCleanReactive(t, tt)
}
