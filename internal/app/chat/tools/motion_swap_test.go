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
			anim.PlumeSwapText(c, "same-key", key, text, 13.5, base, lit, false, false)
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
