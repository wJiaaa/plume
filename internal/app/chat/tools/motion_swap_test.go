package tools_test

import (
	"encoding/json"
	"image"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
)

// hasExactText 报告画面上有没有哪段字正好是 s（Tester.HasText 按子串匹配）。
func hasExactText(tt *ui.Tester, s string) bool {
	for _, got := range tt.Texts() {
		if got == s {
			return true
		}
	}
	return false
}

// hasTextContaining 报告画面上有没有哪段字含 sub（富文本整段是一个元素）。
func hasTextContaining(tt *ui.Tester, sub string) bool {
	for _, s := range tt.Texts() {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// TestSwapSameKeyOnlyEasesWidth 对齐旧 SwapText：swapKey 不变而字变长（参数流进来）不交叉淡入淡出，
// 只把宽度从此刻缓过去；swapKey 变了才挂旧句淡出层。旧实现按字比较，字一变就淡出淡入。
func TestSwapSameKeyOnlyEasesWidth(t *testing.T) {
	base, lit := ui.Hex("#777777"), ui.Hex("#eeeeee")
	key, text := "call:now", "正在浏览 ./"
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Row(c).Size(520, 32).Gap(6).AlignItems(ui.Center).Children(func() {
			anim.PlumeSwapText(c, "same-key", key, text, 13.5, base, lit, ui.Color{}, false, false)
			ui.Text(c, "TAIL").FontSize(12).SingleLine().Shrink(0)
		})
	}, 520, 32)
	tail0, _ := tt.Find("TAIL")

	text = "正在浏览 ./internal/markdown/view_blocks.go"
	tt.Frame()
	if hasExactText(tt, "正在浏览 ./") {
		t.Fatalf("同一 swapKey 字变长不应留旧句淡出层，画面上是 %q", tt.Texts())
	}
	tt.Advance(80 * time.Millisecond)
	tailMid, _ := tt.Find("TAIL")
	tt.Advance(300 * time.Millisecond)
	tailEnd, _ := tt.Find("TAIL")
	if !(tail0.X < tailMid.X && tailMid.X < tailEnd.X) || tailEnd.X-tail0.X < 100 {
		t.Fatalf("同一 swapKey 字变长时宽度应平滑推开后面的元素：t0=%.1f mid=%.1f end=%.1f", tail0.X, tailMid.X, tailEnd.X)
	}

	// 换了 key（跑着→跑完）才交叉淡入淡出：换句当帧旧句淡出层与新句同在。
	key, text = "call:done", "浏览了 view_blocks.go"
	tt.Frame()
	if !tt.HasText("正在浏览 ./internal/markdown/view_blocks.go") || !tt.HasText(text) {
		t.Fatalf("换 key 当帧应同时有旧句淡出层与新句，画面上是 %q", tt.Texts())
	}
	tt.Advance(150 * time.Millisecond)
	if tt.HasText("正在浏览 ./internal/markdown/view_blocks.go") {
		t.Fatalf("旧句淡出层 120ms 后应卸掉，画面上是 %q", tt.Texts())
	}
}

// TestRunningReadoutOpensAndClosesSmoothly 对齐旧 Readout：读数开合时宽度和透明度一起走 300ms，
// 后面的读数被推过去而不是跳过去，收完卸掉。旧实现硬进硬出。
func TestRunningReadoutOpensAndClosesSmoothly(t *testing.T) {
	p := kit.PlumePalette(false, ui.Hex("#339cff"), 0)
	open := true
	tt := ui.NewTester(func(c *ui.Context) {
		sep := anim.PlumeReadoutSeparator(c, p)
		ui.Row(c).Size(420, 24).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "HEAD").FontSize(13).Shrink(0)
			anim.PlumeReadout(c, p, "rate", open, true, sep, false, func() {
				ui.Text(c, "12.3 tok/s").FontSize(13).Shrink(0)
			})
			anim.PlumeReadout(c, p, "tail", true, true, sep, false, func() {
				ui.Text(c, "TAIL").FontSize(13).Shrink(0)
			})
		})
	}, 420, 24)
	tt.Advance(400 * time.Millisecond)
	tail0, _ := tt.Find("TAIL")

	open = false
	tt.Frame()
	tt.Advance(100 * time.Millisecond)
	tailMid, _ := tt.Find("TAIL")
	if !tt.HasText("12.3 tok/s") {
		t.Fatalf("收起的那一阵读数应照样画着，画面上是 %q", tt.Texts())
	}
	tt.Advance(300 * time.Millisecond)
	tailEnd, _ := tt.Find("TAIL")
	if tt.HasText("12.3 tok/s") {
		t.Fatalf("收完应卸掉读数，画面上是 %q", tt.Texts())
	}
	if !(tail0.X > tailMid.X && tailMid.X > tailEnd.X) {
		t.Fatalf("后面的读数应被平滑拉回而不是跳过去：t0=%.1f mid=%.1f end=%.1f", tail0.X, tailMid.X, tailEnd.X)
	}
}

// TestToolRowSwapsWhenDoneAndSpinsOnlyWhenStarted 对齐旧 ToolGroup：
// 1. 一行从跑着变成跑完时原地交叉淡入淡出，句尾「失败」与标签连成一句；
// 2. 参数还在写、排着、等批准（没开跑）的行画工具图标不转圈，开跑了才转圈。
func TestToolRowSwapsWhenDoneAndSpinsOnlyWhenStarted(t *testing.T) {
	p := kit.PlumePalette(false, ui.Hex("#339cff"), 0)
	input, _ := json.Marshal(map[string]any{"path": "motion.go"})
	waiting := &state.ToolCallEntry{Id: "w1", Name: "read", Input: input}
	started := &state.ToolCallEntry{Id: "s1", Name: "read", Input: input, StartedAt: time.Now()}
	a := &state.App{}
	view := &state.SessionView{GroupExpanded: map[string]bool{"grp": true}}
	members := []state.ToolGroupMember{{Call: waiting}, {Call: started}}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).FillWidth().Padding(8).Children(func() {
			chattools.BuildToolGroup(a, &chattools.Host{}, c, view, "grp", members, true, p)
		})
	}, 520, 240)
	tt.Advance(400 * time.Millisecond)

	// 行首图标那一格：两行的说法是同一句，按出现先后取两行（行按钮）的位置；图标在行左内边距 10 之后，13px 见方。
	var rows []ui.Rect
	for _, acc := range tt.AccessAll() {
		if acc.Role == ui.RoleButton && strings.HasPrefix(acc.Name, "正在查看") && acc.Bounds.Y > 30 {
			rows = append(rows, acc.Bounds)
		}
	}
	if len(rows) != 2 {
		t.Fatalf("应有两行跑着的读取，实际 %d 行，画面上是 %q", len(rows), tt.Texts())
	}
	iconAt := func(r ui.Rect) image.Rectangle {
		return image.Rect(int(r.X)+9, int(r.Y)+8, int(r.X)+25, int(r.Y+r.H)-8)
	}
	snapshot := func(rect image.Rectangle) []byte {
		img := tt.Image()
		var out []byte
		for y := rect.Min.Y; y < rect.Max.Y; y++ {
			for x := rect.Min.X; x < rect.Max.X; x++ {
				off := img.PixOffset(x, y)
				out = append(out, img.Pix[off:off+4]...)
			}
		}
		return out
	}
	waitIcon, startIcon := iconAt(rows[0]), iconAt(rows[1])
	w0, s0 := snapshot(waitIcon), snapshot(startIcon)
	tt.Advance(300 * time.Millisecond)
	if string(snapshot(waitIcon)) != string(w0) {
		t.Error("没开跑的行应画静止的工具图标，不转圈")
	}
	if string(snapshot(startIcon)) == string(s0) {
		t.Error("开跑的行应转圈")
	}

	// 跑完（失败）：换句当帧新旧两句同在，淡完只剩跑完的说法，「失败」和标签同一段字。
	started.Done, started.IsError = true, true
	tt.Frame()
	if !hasTextContaining(tt, "失败") {
		t.Fatalf("跑完失败的行句尾应有「失败」，画面上是 %q", tt.Texts())
	}
	tt.Advance(400 * time.Millisecond)
	if !hasTextContaining(tt, "motion.go失败") {
		t.Fatalf("「失败」应与标签连成一句（旧 LabelWords + Marks），画面上是 %q", tt.Texts())
	}
}

// TestToolGroupStreamWriteLinesNoShellDarkBoxOrWidthJitter 复现并防护流式写文件时胶囊末尾「行」字闪烁：
// 1. 同位数行数变化（110 -> 111 -> ... -> 125）不得因比例数字宽度差异引起胶囊宽度抖动；
// 2. 无论行号变化还是跨位增宽（99 -> 100），胶囊内部右缘渐隐都不得透出外层 Shell 黑块，且缩小态不画右缘遮罩。
func TestToolGroupStreamWriteLinesNoShellDarkBoxOrWidthJitter(t *testing.T) {
	makePartial := func(lines int) string {
		return `{"content":"` + strings.Repeat(`a\n`, lines-1) + `a`
	}
	p := kit.PlumePalette(true, ui.Hex("#339cff"), 0)
	p.Shell = ui.RGB(5, 5, 5)
	pillBg := p.Ink.Alpha(0.06).Over(p.Shell)

	a := &state.App{}
	view := &state.SessionView{}
	tc := &state.ToolCallEntry{
		Id:           "w1",
		Name:         "write",
		Pending:      true,
		PartialInput: makePartial(99),
	}
	members := []state.ToolGroupMember{{Call: tc}}

	tt := ui.NewTester(func(c *ui.Context) {
		anim.ApplyPlumeThemeContextWithFont(c, p, "")
		ui.Column(c).Fill().Background(p.Shell).Padding(8).Children(func() {
			chattools.BuildToolGroup(a, &chattools.Host{}, c, view, "write-stream", members, true, p)
		})
	}, 420, 60)
	tt.SetScale(2)
	tt.Advance(500 * time.Millisecond)

	findPillBounds := func() ui.Rect {
		for _, acc := range tt.AccessAll() {
			if acc.Role == ui.RoleButton && strings.HasPrefix(acc.Name, "正在新建文件") {
				return acc.Bounds
			}
		}
		t.Fatalf("未找到流式写文件胶囊按钮，实际文本=%q", tt.Texts())
		return ui.Rect{}
	}

	assertNoShellDarkBoxInsidePill := func(stage string) {
		b := findPillBounds()
		img := tt.Image()
		// 胶囊物理像素矩形（2x 缩放），避开左右圆角端帽与上下 3px 边缘，只检查文本行所在的中段内部区域。
		x0 := int((b.X + 26) * 2)
		x1 := int((b.X + b.W - 8) * 2)
		y0 := int((b.Y + 4) * 2)
		y1 := int((b.Y + b.H - 4) * 2)
		minR := 255
		minX, minY := -1, -1
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				if r := int(img.Pix[img.PixOffset(x, y)]); r < minR {
					minR, minX, minY = r, x, y
				}
			}
		}
		// 胶囊底色约 RGB(19,19,19)，外层 Shell 为 RGB(5,5,5)；任何比胶囊底色低超过 2 的像素都意味着错把 Shell 色画进了胶囊。
		if minR < int(pillBg.R)-2 {
			t.Fatalf("%s 胶囊内部出现低于胶囊底色的暗块：minR=%d at (%d,%d)，pillBg.R=%d shell.R=%d",
				stage, minR, minX, minY, pillBg.R, p.Shell.R)
		}
	}

	// 1. 跨位增宽（99 -> 100）：宽度合理增大，但过渡帧内胶囊里绝不能出现外层 Shell 暗块。
	tc.PartialInput = makePartial(100)
	tt.Frame()
	for _, step := range []time.Duration{16 * time.Millisecond, 32 * time.Millisecond, 64 * time.Millisecond} {
		assertNoShellDarkBoxInsidePill("99->100 增宽过渡")
		tt.Advance(step)
	}
	tt.Advance(400 * time.Millisecond)

	// 2. 同位数递增（100 -> 125，包含 109->110->111->112 与 116->117->118）：胶囊宽度保持稳定且全程无暗块。
	baseW := findPillBounds().W
	for lines := 101; lines <= 125; lines++ {
		tc.PartialInput = makePartial(lines)
		tt.Frame()
		assertNoShellDarkBoxInsidePill("同位数递增首帧")
		tt.Advance(16 * time.Millisecond)
		assertNoShellDarkBoxInsidePill("同位数递增次帧")
		tt.Advance(16 * time.Millisecond)
		if gotW := findPillBounds().W; gotW < baseW-0.5 || gotW > baseW+0.5 {
			t.Fatalf("已写 %d 行时胶囊宽度发生抖动：got=%.3f base=%.3f", lines, gotW, baseW)
		}
	}
}

// TestSwapShrinkDoesNotMaskVisibleTail 验证同一 swapKey 变窄（w > targetW）时不画右缘遮罩，
// 防止原本完整可见的末尾字形被渐隐条误盖。
func TestSwapShrinkDoesNotMaskVisibleTail(t *testing.T) {
	shell := ui.RGB(10, 10, 10)
	pillBg := ui.RGB(40, 40, 40)
	text := "正在新建文件 非常长的临时路径名称.html"
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).Fill().Background(pillBg).Padding(8).Children(func() {
			// 刻意传入对比明显的 fadeBg=shell，若缩小态仍绘制右缘渐隐则会把 pillBg 拉暗到接近 10。
			anim.PlumeSwapText(c, "shrink-no-fade", "same", text, 13, ui.Hex("#cccccc"), ui.Hex("#ffffff"), shell, false, false)
		})
	}, 360, 48)
	tt.Advance(500 * time.Millisecond)

	text = "正在新建文件"
	tt.Frame()
	tt.Advance(16 * time.Millisecond)
	img := tt.Image()
	minR := 255
	for y := 10; y < 38; y++ {
		for x := 8; x < 350; x++ {
			if r := int(img.Pix[img.PixOffset(x, y)]); r < minR {
				minR = r
			}
		}
	}
	if minR < int(pillBg.R)-2 {
		t.Fatalf("变窄过渡期间不应画右缘遮罩：minR=%d，pillBg.R=%d fadeBg.R=%d", minR, pillBg.R, shell.R)
	}
}
