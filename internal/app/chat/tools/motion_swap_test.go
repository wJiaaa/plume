package tools_test

import (
	"encoding/json"
	"image"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/ui/tokens/theme"
)

// hasExactText 报告画面上有没有哪段字正好是 str（Tester.HasText 按子串匹配）。
func hasExactText(tt *ui.Tester, str string) bool {
	for _, got := range tt.Texts() {
		if got == str {
			return true
		}
	}
	return false
}

// hasTextContaining 报告画面上有没有哪段字含 sub（富文本整段是一个元素）。
func hasTextContaining(tt *ui.Tester, sub string) bool {
	for _, str := range tt.Texts() {
		if strings.Contains(str, sub) {
			return true
		}
	}
	return false
}

// TestSwapSameKeyOnlyEasesWidth 对齐旧 SwapText：swapKey 不变而字变长（参数流进来）不交叉淡入淡出，
// 只把宽度从此刻缓过去；swapKey 变了才挂旧句淡出层。
func TestSwapSameKeyOnlyEasesWidth(t *testing.T) {
	base, lit := s.Hex("#777777"), s.Hex("#eeeeee")
	keySig := ui.NewSignal("call:now")
	textSig := ui.NewSignal("正在浏览 ./")
	tt := ui.NewTester(func() {
		ui.Row().Style(s.Width(520), s.Height(32), s.Gap(6), s.Align(s.Center)).Children(func() {
			anim.PlumeSwapText("same-key", keySig, textSig, 13.5, base, lit, false, false)
			ui.Text("TAIL").Style(s.FontSize(12), s.SingleLine(true), s.NoShrink(true))
		})
	}, 520, 32)
	tail0, _ := tt.Find("TAIL")

	textSig.Set("正在浏览 ./internal/markdown/view_blocks.go")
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

	// 换了 key（跑着→跑完）才交叉淡入淡出：MyGo 1.0 原生 s.Exit 淡出层跳过 Texts()，通过真实像素帧演化核验 100ms 退出与 160ms 入场。
	keySig.Set("call:done")
	textSig.Set("浏览了 view_blocks.go")
	tt.Frame()
	if !tt.HasText("浏览了 view_blocks.go") {
		t.Fatalf("换 key 当帧应已挂载新句，画面上是 %q", tt.Texts())
	}
	swapPix := append([]byte(nil), tt.Image().Pix...)
	tt.Advance(50 * time.Millisecond)
	midPix := append([]byte(nil), tt.Image().Pix...)
	tt.Advance(250 * time.Millisecond)
	settledPix := tt.Image().Pix
	if string(swapPix) == string(settledPix) || string(midPix) == string(settledPix) {
		t.Fatalf("换 key 后应经过交叉淡入淡出过渡而非首帧瞬切")
	}
	assertCleanReactiveExt(t, tt)
}

// TestRunningReadoutOpensAndClosesSmoothly 对齐旧 Readout：读数开合时宽度和透明度一起走 300ms，
// 后面的读数被推过去而不是跳过去，收完卸掉。
func TestRunningReadoutOpensAndClosesSmoothly(t *testing.T) {
	_ = kit.PlumePalette(false, s.Hex("#339cff"), 0)
	openSig := ui.NewSignal(true)
	tt := ui.NewTester(func() {
		sep := anim.PlumeReadoutSeparator()
		ui.Row().Style(s.Width(420), s.Height(24), s.Align(s.Center)).Children(func() {
			ui.Text("HEAD").Style(s.FontSize(13), s.NoShrink(true))
			anim.PlumeReadout("rate", openSig, true, sep, false, func() {
				ui.Text("12.3 tok/s").Style(s.FontSize(13), s.NoShrink(true))
			})
			anim.PlumeReadout("tail", true, true, sep, false, func() {
				ui.Text("TAIL").Style(s.FontSize(13), s.NoShrink(true))
			})
		})
	}, 420, 24)
	tt.Advance(400 * time.Millisecond)
	tail0, _ := tt.Find("TAIL")

	openSig.Set(false)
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
	assertCleanReactiveExt(t, tt)
}

// TestToolRowSwapsWhenDoneAndSpinsOnlyWhenStarted 对齐旧 ToolGroup：
// 1. 一行从跑着变成跑完时原地交叉淡入淡出，句尾「失败」与标签连成一句；
// 2. 参数还在写、排着、等批准（没开跑）的行画工具图标不转圈，开跑了才转圈。
func TestToolRowSwapsWhenDoneAndSpinsOnlyWhenStarted(t *testing.T) {
	p := kit.PlumePalette(false, s.Hex("#339cff"), 0)
	input, _ := json.Marshal(map[string]any{"path": "motion.go"})
	waiting := &state.ToolCallEntry{Id: "w1", Name: "read", Input: input}
	started := &state.ToolCallEntry{Id: "s1", Name: "read", Input: input, StartedAt: time.Now()}
	a := &state.App{}
	sv := &state.SessionView{GroupExpanded: map[string]bool{"grp": true}}
	members := []state.ToolGroupMember{{Call: waiting}, {Call: started}}
	tt := ui.NewTester(func() {
		theme.With(p, func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(8)).Children(func() {
				chattools.BuildToolGroup(a, &chattools.Host{}, sv, "grp", members, true)
			})
		})
	}, 520, 240)
	tt.Advance(400 * time.Millisecond)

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
	a.Signals.Notify(kit.DomainChat)
	tt.Frame()
	if !hasTextContaining(tt, "失败") {
		t.Fatalf("跑完失败的行句尾应有「失败」，画面上是 %q", tt.Texts())
	}
	tt.Advance(400 * time.Millisecond)
	// 「失败」紧跟在标签后面、同一行，读起来是一句（旧 LabelWords + Marks）；
	// 分成两段字是为了变窄时先缩短标签，记号留到最后。
	texts, follows := tt.Texts(), false
	for i := 1; i < len(texts); i++ {
		follows = follows || texts[i-1] == "查看 motion.go" && texts[i] == "失败"
	}
	mark, _ := tt.Find("失败")
	row, _ := tt.Find("查看 motion.go")
	if !follows || mark.X <= row.X || mark.Y < row.Y-0.5 || mark.Y+mark.H > row.Y+row.H+0.5 {
		t.Fatalf("「失败」应紧跟标签、同一行连成一句，画面上是 %q（标签 %+v，记号 %+v）", texts, row, mark)
	}
	assertCleanReactiveExt(t, tt)
}

// TestToolGroupStreamWriteLinesNoShellDarkBoxOrWidthJitter 复现并防护流式写文件时胶囊末尾「行」字闪烁：
// 1. 同位数行数变化（110 -> 111 -> ... -> 125）不得因比例数字宽度差异引起胶囊宽度抖动；
// 2. 无论行号变化还是跨位增宽（99 -> 100），胶囊内部右缘渐隐都不得透出外层 Shell 黑块，且缩小态不画右缘遮罩。
func TestToolGroupStreamWriteLinesNoShellDarkBoxOrWidthJitter(t *testing.T) {
	makePartial := func(lines int) string {
		return `{"content":"` + strings.Repeat(`a\n`, lines-1) + `a`
	}
	p := kit.PlumePalette(true, s.Hex("#339cff"), 0)
	p.Shell = s.RGB(5, 5, 5)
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

	tt := ui.NewTester(func() {
		anim.ApplyPlumeThemeContextWithFont(p, "")
		theme.With(p, func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(8)).Children(func() {
				chattools.BuildToolGroup(a, &chattools.Host{}, view, "write-stream", members, true)
			})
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
	a.Signals.Notify(kit.DomainChat)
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
		a.Signals.Notify(kit.DomainChat)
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
	shell := s.RGB(10, 10, 10)
	pillBg := s.RGB(40, 40, 40)
	textSig := ui.NewSignal("正在新建文件 非常长的临时路径名称.html")
	tt := ui.NewTester(func() {
		p := kit.PlumePalette(true, s.Hex("#339cff"), 0)
		p.Shell = shell
		anim.ApplyPlumeThemeContextWithFont(p, "")
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(pillBg), s.Padding(8)).Children(func() {
			// 外层主题背景为 shell=10，若缩小态仍绘制右缘渐隐则会把 pillBg 拉暗到接近 10。
			anim.PlumeSwapText("shrink-no-fade", "same", textSig, 13, s.Hex("#cccccc"), s.Hex("#ffffff"), false, false)
		})
	}, 360, 48)
	tt.Advance(500 * time.Millisecond)

	textSig.Set("正在新建文件")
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
		t.Fatalf("变窄过渡期间不应画右缘遮罩：minR=%d，pillBg.R=%d shell.R=%d", minR, pillBg.R, shell.R)
	}
}

// TestToolCapsuleDoneSwapNoDoubleTextOverlap 回归验证 #011：
// 工具胶囊从运行中扫光（「正在更新待办」）切换为完成静息（「更新待办」）时，
// 走错峰净滚出/滚入过渡（ExitDuration=70ms + AfterExits），过渡期间旧句先淡尽再滑入新句，绝不同帧原地双字重影。
func TestToolCapsuleDoneSwapNoDoubleTextOverlap(t *testing.T) {
	p := kit.PlumePalette(false, s.Hex("#339cff"), 0)
	todoIn, _ := json.Marshal(map[string]any{"todos": []map[string]any{{"id": "1", "content": "核对", "status": "in_progress"}}})
	tc := &state.ToolCallEntry{Id: "todo-1", Name: "todo_write", Input: todoIn, StartedAt: time.Now()}
	a := &state.App{}
	sv := &state.SessionView{}
	members := []state.ToolGroupMember{{Call: tc}}

	tt := ui.NewTester(func() {
		anim.ApplyPlumeThemeContextWithFont(p, "")
		theme.With(p, func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(8)).Children(func() {
				chattools.BuildToolGroup(a, &chattools.Host{}, sv, "todo-swap", members, true)
			})
		})
	}, 320, 60)
	tt.SetLocale("zh-Hans")
	tt.Advance(400 * time.Millisecond)

	findPill := func() ui.Rect {
		for _, acc := range tt.AccessAll() {
			if acc.Role == ui.RoleButton && strings.Contains(acc.Name, "待办") {
				return acc.Bounds
			}
		}
		t.Fatalf("未找到待办工具胶囊，texts=%q", tt.Texts())
		return ui.Rect{}
	}
	pillRunning := findPill()
	// 记录纯文本区域像素均值：完成切换后在 T≈64ms（旧句 70ms 退尽前夕、新句被 AfterExits 保持透明）文字区域墨水应近乎清空，
	// 证明旧句与新句严格错峰分离、绝不同屏叠加。
	countTextInk := func(r ui.Rect) int {
		img := tt.Image()
		// 跳过左侧图标区（26px）与右侧箭头区（20px），仅采样胶囊文字主带。
		x0, x1 := int(r.X)+28, int(r.X+r.W)-22
		y0, y1 := int(r.Y)+4, int(r.Y+r.H)-4
		pillBg := p.Ink.Alpha(0.04).Over(p.Shell)
		bgLuma := (int(pillBg.R) + int(pillBg.G) + int(pillBg.B)) / 3
		n := 0
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				off := img.PixOffset(x, y)
				luma := (int(img.Pix[off]) + int(img.Pix[off+1]) + int(img.Pix[off+2])) / 3
				if bgLuma-luma > 16 {
					n++
				}
			}
		}
		return n
	}

	inkRunning := countTextInk(pillRunning)
	if inkRunning < 30 {
		t.Fatalf("运行中胶囊「正在更新待办」文字像素过少：%d", inkRunning)
	}

	tc.Done = true
	tc.FinishedAt = time.Now()
	a.Signals.Notify(kit.DomainChat)
	tt.Frame() // T=0ms

	minMidInk := inkRunning
	for step := 1; step <= 8; step++ {
		tt.Frame() // 每帧 +16ms：覆盖 16..128ms 错峰交接窗口
		curInk := countTextInk(findPill())
		if curInk < minMidInk {
			minMidInk = curInk
		}
	}
	// 若新旧文案并行叠字，中段文字像素密度只会叠加或维持高位；错峰分离则在 64–80ms 交接谷点明显回落至近乎清空。
	if minMidInk > inkRunning/4 {
		t.Fatalf("工具胶囊换句交接谷点墨水未清空（疑似新旧文案并行重叠）：running=%d minMid=%d", inkRunning, minMidInk)
	}
	tt.Advance(260 * time.Millisecond)
	if !tt.HasText("更新待办") {
		t.Fatalf("切换落定后应显示完成态「更新待办」，texts=%q", tt.Texts())
	}
	if settledInk := countTextInk(findPill()); settledInk < 20 {
		t.Fatalf("切换落定后完成态文字像素异常偏少：%d", settledInk)
	}
	assertCleanReactiveExt(t, tt)
}
