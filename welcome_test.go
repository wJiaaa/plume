package main

import (
	"image/color"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestWelcomeGreetingBuckets(t *testing.T) {
	cases := []struct {
		hour int
		want string
	}{
		{0, "夜深了"},
		{4, "夜深了"},
		{5, "早上好"},
		{8, "早上好"},
		{9, "上午好"},
		{10, "上午好"},
		{11, "中午好"},
		{12, "中午好"},
		{13, "下午好"},
		{17, "下午好"},
		{18, "晚上好"},
		{23, "晚上好"},
	}
	for _, tc := range cases {
		at := time.Date(2026, 11, 30, tc.hour, 15, 0, 0, time.Local)
		if got := greeting(at); got != tc.want {
			t.Errorf("hour=%d: greeting=%q, want %q", tc.hour, got, tc.want)
		}
	}
}

func TestWelcomeLayoutTitleAndMascot(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	h.settle()

	// 欢迎页：副标题为「想聊点什么？」，四个建议芯片全部就位。
	if !h.tester.HasText("想聊点什么？") {
		t.Fatalf("已接 Magpie 时欢迎页副标题应为「想聊点什么？」，画面上是 %q", h.tester.Texts())
	}
	for _, item := range welcomePrompts {
		if _, ok := h.tester.Find(item.label); !ok {
			t.Fatalf("找不到欢迎页建议芯片 %q，画面上是 %q", item.label, h.tester.Texts())
		}
	}

	// 欢迎页顶行不显示「新对话」标题；侧栏里的「新对话」按钮位于 40px 顶行下方。
	newChatBtn, ok := h.tester.Find("新对话")
	if !ok {
		t.Fatal("找不到侧栏新对话按钮")
	}
	if newChatBtn.Y < mainToolbarHeight {
		t.Fatalf("欢迎页顶行不应显示「新对话」标题，命中的 rect=%v", newChatBtn)
	}

	// 左对齐与居中宽度：问候、副标题、输入框、首个建议芯片左缘对齐，且输入框宽度不超过 672px。
	greetRect, ok := h.tester.Find(greeting(h.tester.Now()))
	if !ok {
		t.Fatal("找不到欢迎页问候语")
	}
	subRect, ok := h.tester.Find("想聊点什么？")
	if !ok {
		t.Fatal("找不到欢迎页副标题")
	}
	inputRect, ok := h.tester.Find("消息")
	if !ok {
		t.Fatal("找不到输入框")
	}
	chip0, ok := h.tester.Find(welcomePrompts[0].label)
	if !ok {
		t.Fatal("找不到首个建议芯片")
	}
	if math.Abs(float64(greetRect.X-subRect.X)) > 2 {
		t.Fatalf("问候与副标题应左对齐：greet=%v sub=%v", greetRect, subRect)
	}
	if math.Abs(float64(chip0.X-(inputRect.X-1))) > 3 {
		t.Fatalf("建议芯片应与输入框左缘对齐：chip=%v input=%v", chip0, inputRect)
	}
	if math.Abs(float64(greetRect.X-(chip0.X+2))) > 3 {
		t.Fatalf("问候左缘应与输入框（+2px pl-0.5）对齐：greet=%v chip=%v", greetRect, chip0)
	}
	// 输入框外框宽 672（内含左右各 1px 描边，文本域宽约 670），且水平居中在对话区内。
	if inputRect.W > welcomeMaxWidth+1 || inputRect.W < welcomeMaxWidth-4 {
		t.Fatalf("常规窗口下欢迎页输入框宽度应接近 %v，实际 %v", welcomeMaxWidth, inputRect)
	}
	paneLeft := railWidth + sidebarDefaultWidth
	paneRight := float32(1240) - cardInset
	paneCenter := (paneLeft + paneRight) / 2
	inputCenter := inputRect.X + inputRect.W/2
	if math.Abs(float64(inputCenter-paneCenter)) > 3 {
		t.Fatalf("欢迎页输入框应在对话区水平居中：paneCenter=%.1f inputCenter=%.1f", paneCenter, inputCenter)
	}
	// 顶部留白按 max(16, 40% 窗高 - 150) 计算（760 高时约 154px，加上 40px 顶行约 194px）。
	wantGreetY := mainToolbarHeight + max(float32(16), 760*0.40-150)
	if math.Abs(float64(greetRect.Y-wantGreetY)) > 8 {
		t.Fatalf("问候纵坐标应接近 %.1f（40%% 窗高 - 150），实际 %.1f", wantGreetY, greetRect.Y)
	}

	// 半身像在浅色与深色模式下都能在灰色外层托盘右上沿上方绘制出非背景像素，不被裁掉。
	projChip, ok := h.tester.Find("项目：聊天")
	if !ok {
		t.Fatalf("欢迎页托盘顶部应显示无项目态「聊天」切换签，画面上是 %q", h.tester.Texts())
	}
	trayTop := projChip.Y - 6
	checkPeekPixels := func(dark bool) {
		t.Helper()
		h.tester.SetDark(dark)
		h.settle()
		img := h.tester.Image()
		bg := img.RGBAAt(int(paneLeft+24), int(mainToolbarHeight+24))
		// 托盘顶边上方 92px 内、距右 32..160px 区间是半身像区域。
		x0 := int(inputRect.X + inputRect.W - 32 - 128)
		x1 := int(inputRect.X + inputRect.W - 32)
		y0 := int(trayTop - 92)
		y1 := int(trayTop - 4)
		diff := 0
		for y := y0; y < y1; y += 2 {
			for x := x0; x < x1; x += 2 {
				if colorDiff(img.RGBAAt(x, y), bg) > 12 {
					diff++
				}
			}
		}
		if diff < 80 {
			t.Fatalf("dark=%v 时托盘右上沿应绘出半身像（区域 %d..%d, %d..%d 仅 %d 个异色采样点，底色 %v）", dark, x0, x1, y0, y1, diff, bg)
		}
	}
	checkPeekPixels(false)
	checkPeekPixels(true)

	// 模型选择按钮与发送按钮位于输入框底栏右端，且模型按钮在发送按钮左侧。
	modelBtn, ok := h.tester.Find("模型 B")
	if !ok {
		t.Fatal("找不到模型选择按钮")
	}
	sendBtn, ok := h.tester.Find("发送")
	if !ok {
		t.Fatal("找不到发送按钮")
	}
	if modelBtn.X+modelBtn.W > sendBtn.X || sendBtn.X < inputRect.X+inputRect.W-60 {
		t.Fatalf("模型按钮应在发送按钮左侧、同排靠右：model=%v send=%v input=%v", modelBtn, sendBtn, inputRect)
	}
	if sendBtn.W != 28 || sendBtn.H != 28 {
		t.Fatalf("发送按钮尺寸应为 28×28，实际 %v", sendBtn)
	}

	// 窄窗（compact < 760px）：问候与副标题缩档、芯片自动换行不溢出。
	h.tester.SetDark(false)
	h.tester.Key(ui.Cmd, ui.KeyB)
	h.tester.SetSize(640, 620)
	h.settle()
	compactGreet, ok := h.tester.Find(greeting(h.tester.Now()))
	if !ok {
		t.Fatal("窄窗下找不到问候语")
	}
	if compactGreet.H >= greetRect.H {
		t.Fatalf("compact 档问候字号应小于常规档：regularH=%.1f compactH=%.1f", greetRect.H, compactGreet.H)
	}
	for _, item := range welcomePrompts {
		r, ok := h.tester.Find(item.label)
		if !ok {
			t.Fatalf("窄窗下找不到建议芯片 %q", item.label)
		}
		if r.X+r.W > 640-cardInset {
			t.Fatalf("窄窗下建议芯片 %q 超出窗口右缘：%v", item.label, r)
		}
	}
}

func TestWelcomePromptChipFillCaretUndoAndSend(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	h.settle()

	// 点击第一个建议芯片：填入草稿、不自动发送、聚焦输入框且光标落在末尾。
	if err := h.tester.Click(welcomePrompts[0].label); err != nil {
		t.Fatal(err)
	}
	h.tester.Frame()
	if h.app.currentView() != nil {
		t.Fatal("点击建议芯片应只填入草稿，不应直接发送")
	}
	if h.app.input != welcomePrompts[0].prompt {
		t.Fatalf("点击「%s」后草稿应为 %q，实际 %q", welcomePrompts[0].label, welcomePrompts[0].prompt, h.app.input)
	}

	// 紧接着直接打字应追加在末尾（证明焦点已回到输入框且光标位于末尾，而非开头）。
	h.tester.Type(" 补充")
	h.tester.Frame()
	wantEdited := welcomePrompts[0].prompt + " 补充"
	if h.app.input != wantEdited {
		t.Fatalf("点完芯片后继续输入应追加到末尾：got %q, want %q", h.app.input, wantEdited)
	}

	// 点击另一个建议芯片替换草稿，按 Cmd+Z 可撤销回上一份草稿。
	if err := h.tester.Click(welcomePrompts[3].label); err != nil {
		t.Fatal(err)
	}
	h.tester.Frame()
	if h.app.input != welcomePrompts[3].prompt {
		t.Fatalf("点击「%s」应替换草稿，实际 %q", welcomePrompts[3].label, h.app.input)
	}
	h.tester.Key(ui.Cmd, ui.KeyZ)
	h.tester.Frame()
	if h.app.input != wantEdited {
		t.Fatalf("Cmd+Z 应撤销回点击芯片前的草稿：got %q, want %q", h.app.input, wantEdited)
	}

	// 按回车发出后进入对话并显示顶行标题；再按 Cmd+N 回到欢迎页并清空顶行标题。
	h.tester.Key(0, ui.KeyEnter)
	h.applyUntil("会话建好", func() bool { return h.app.currentID != "" })
	close(h.model.next)
	h.applyUntil("回复答完", func() bool { return h.app.currentView().cancel == nil })
	h.applyUntil("侧栏拿到标题", func() bool { return len(h.app.sessions) == 1 })
	if !h.app.hasActiveChatTitle() {
		t.Fatal("进入会话后顶行应显示标题")
	}

	h.tester.Key(ui.Cmd, ui.KeyN)
	h.settle()
	if h.app.hasActiveChatTitle() {
		t.Fatal("Cmd+N 回到欢迎页后顶行不应显示标题")
	}
	if !h.tester.HasText("想聊点什么？") {
		t.Fatalf("回到欢迎页后应重新显示副标题，画面上是 %q", h.tester.Texts())
	}
}

func TestWelcomeScrollAndReduceMotion(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	h.tester.SetPreferences(ui.Preferences{ReduceMotion: true})
	// 很矮的窗口 + 多行草稿：欢迎页可滚动，滚到底部仍能看到建议芯片。
	h.tester.SetSize(1000, 380)
	h.app.input = strings.Repeat("多行测试输入用来撑高输入框。\n", 9)
	h.tester.Frame()

	if h.app.welcomeScroll.MaxY <= 0 {
		t.Fatalf("矮窗下多行输入时欢迎页应允许纵向滚动，MaxY=%.1f", h.app.welcomeScroll.MaxY)
	}
	// 在欢迎页空白处向下滚（避开多行文本域自身的滚动区），确认建议芯片滚入视口。
	h.tester.Scroll(railWidth+sidebarDefaultWidth+40, mainToolbarHeight+40, 0, 400)
	h.tester.Frame()
	if h.app.welcomeScroll.Y <= 0 {
		t.Fatalf("向下滚动欢迎页应更新滚动偏移，Y=%.1f MaxY=%.1f", h.app.welcomeScroll.Y, h.app.welcomeScroll.MaxY)
	}
	chip, ok := h.tester.Find(welcomePrompts[0].label)
	if !ok || chip.Y+chip.H > 380 {
		t.Fatalf("滚到底部后建议芯片应在视口内可见：ok=%v rect=%v", ok, chip)
	}

	// 回到新对话时重置欢迎页滚动位置。
	h.app.openSession("dummy")
	h.app.openSession("")
	if h.app.welcomeScroll.Y != 0 {
		t.Fatalf("切回新对话应重置欢迎页滚动偏移，实际 %.1f", h.app.welcomeScroll.Y)
	}
}

func colorDiff(a, b color.RGBA) int {
	abs := func(v int) int {
		if v < 0 {
			return -v
		}
		return v
	}
	return abs(int(a.R)-int(b.R)) + abs(int(a.G)-int(b.G)) + abs(int(a.B)-int(b.B))
}
