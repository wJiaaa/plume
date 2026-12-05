// native_scroll_regression_test.go 提供桌面壳层原生滚动与独立 Overlay 滚动块的真渲染级集成回归测试：
// 覆盖对话虚拟列表触控板橡皮筋拉伸与像素级复位、跨会话切换零串状态、长列表跨未测行原生滚轮滑行、
// ScrollTo 滚轮打断、减弱动态效果瞬切，以及设置页独立 Overlay 滚动条隐藏透传、右缘唤醒翻页与滑块拖拽。
package shell

import (
	"bytes"
	"fmt"
	"image"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/llm"
)

func cropImageRegion(img *image.RGBA, x0, y0, x1, y1 int) []byte {
	b := img.Bounds()
	x0, y0 = max(b.Min.X, x0), max(b.Min.Y, y0)
	x1, y1 = min(b.Max.X, x1), min(b.Max.Y, y1)
	rowBytes := (x1 - x0) * 4
	out := make([]byte, 0, rowBytes*(y1-y0))
	for y := y0; y < y1; y++ {
		off := img.PixOffset(x0, y)
		out = append(out, img.Pix[off:off+rowBytes]...)
	}
	return out
}

func TestNativeScrollTranscriptRubberbandWheelInterruptAndIsolation(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	h.app.SidebarOpen = false
	now := time.Now().UnixMilli()

	para := strings.Repeat("原生滚动真渲染回归测试段落，用于生成充足的对话内容高度。\n\n", 8)
	var longMsgs []llm.Message
	for i := range 10 {
		ts := now - int64((20-i)*10_000)
		longMsgs = append(longMsgs,
			llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: fmt.Sprintf("长对话问题 #%d", i+1)}}, Timestamp: ts},
			llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: para}}, StopReason: llm.StopDone, Timestamp: ts + 2_000},
		)
	}
	sA := seedTestSession(t, h, "原生滚动会话A", longMsgs)
	sB := seedTestSession(t, h, "原生滚动会话B", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "会话 B 首问"}}, Timestamp: now - 9_000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: para}}, StopReason: llm.StopDone, Timestamp: now - 7_000},
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "会话 B 追问"}}, Timestamp: now - 5_000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: para}}, StopReason: llm.StopDone, Timestamp: now - 3_000},
	})

	h.app.openSession(sA.ID)
	h.applyUntil("加载会话 A", func() bool {
		v := h.app.CurrentView()
		return v != nil && !v.Loading && len(v.Messages) == len(longMsgs)
	})
	h.settle()

	v := h.app.CurrentView()
	// 先停在对话顶部并等待滚动条完全淡出，捕获静止基线像素。
	v.ListState.ScrollTo(0, ui.Start)
	h.tester.Frame()
	h.settle()
	for range 80 {
		h.tester.Advance(16 * time.Millisecond)
	}
	if v.ScrollState.MaxY < 600 {
		t.Fatalf("长对话 MaxY 应大于 600，got=%.1f", v.ScrollState.MaxY)
	}
	cx, cy := float32(480), float32(280)
	// 先将指针停在目标点并等待 hover/滚动条稳定，确保拉伸前与回弹后的静止帧鼠标态完全一致。
	h.tester.Move(cx, cy)
	h.tester.Frame()
	for range 80 {
		h.tester.Advance(16 * time.Millisecond)
	}

	// 1. 顶部触控板下拉越界：ScrollState.Y 必须保持在 0，对话正文区域像素发生 GPU 下移，松手回弹且淡出后像素完全归位。
	restRegion := cropImageRegion(h.tester.Image(), 200, 80, 1000, 420)
	for range 4 {
		h.tester.Scroll(cx, cy, 0, -45)
		h.tester.Advance(16 * time.Millisecond)
	}
	if v.ScrollState.Y != 0 {
		t.Fatalf("顶部橡皮筋越界拉伸绝不可污染 ScrollState.Y，got=%.2f", v.ScrollState.Y)
	}
	stretchedRegion := cropImageRegion(h.tester.Image(), 200, 80, 1000, 420)
	if bytes.Equal(restRegion, stretchedRegion) {
		t.Fatal("顶部橡皮筋越界拉伸应通过纯 GPU Translate 真实下移对话正文像素")
	}
	// 等待回弹收敛 + 800ms 滚动条自动淡出（280ms）后，对话正文区域像素必须与静止基线完全一致（零亚像素残留）。
	for range 120 {
		h.tester.Advance(16 * time.Millisecond)
	}
	if v.ScrollState.Y != 0 {
		t.Fatalf("顶部橡皮筋回弹完成后 ScrollState.Y 应仍为 0，got=%.2f", v.ScrollState.Y)
	}
	settledRegion := cropImageRegion(h.tester.Image(), 200, 80, 1000, 420)
	if !bytes.Equal(restRegion, settledRegion) {
		t.Fatal("顶部橡皮筋回弹收敛并淡出滚动条后，对话正文区域像素应与初始静止帧完全一致（不得残留亚像素偏移）")
	}

	// 2. 长虚拟列表连续外接鼠标滚轮跨未测量行滑行：不得因行高重测被中途腰斩。
	h.tester.Wheel(cx, cy, 0, 140)
	h.tester.Advance(48 * time.Millisecond)
	midY := v.ScrollState.Y
	h.tester.Advance(220 * time.Millisecond)
	if midY <= 0 || midY >= 138 {
		t.Fatalf("外接鼠标滚轮中途应平滑推进 (0, 138)，got midY=%.2f", midY)
	}
	if math.Abs(float64(v.ScrollState.Y-140)) > 8 {
		t.Fatalf("长列表外接鼠标滚轮最终应收敛到 ~140，got=%.2f", v.ScrollState.Y)
	}
	// 连续滚动穿越更多未测量行，验证位移完整累计。
	beforeMulti := v.ScrollState.Y
	for range 4 {
		h.tester.Wheel(cx, cy, 0, 160)
		h.tester.Advance(32 * time.Millisecond)
	}
	h.tester.Advance(240 * time.Millisecond)
	if v.ScrollState.Y < beforeMulti+500 {
		t.Fatalf("长虚拟列表连续滚轮跨未测行不应被截断：before=%.1f after=%.1f", beforeMulti, v.ScrollState.Y)
	}

	// 3. 程序化 ScrollTo 动画中途拨动外接鼠标滚轮必须立即打断滑行。
	v.ScrollState.ScrollTo(0, 0, ui.Animation{Duration: 420 * time.Millisecond, Ease: ui.EaseOut})
	h.tester.Frame()
	h.tester.Advance(80 * time.Millisecond)
	if !v.ScrollState.Scrolling() {
		t.Fatal("ScrollTo 动画中途 st.Scrolling() 应为 true")
	}
	h.tester.Wheel(cx, cy, 0, 100)
	if v.ScrollState.Scrolling() {
		t.Fatal("外接鼠标滚轮必须能立即打断正在进行的 ScrollTo 动画")
	}

	// 4. 跨会话像素级隔离：先捕获干净会话 B 静止正文像素基线，再切回会话 A 拉出橡皮筋并立刻切至会话 B，
	// 断言会话 B 正文像素与干净基线 100% 字节一致（彻底证伪残余 Translate 串会话）。
	h.app.openSession(sB.ID)
	h.applyUntil("预载会话 B 基线", func() bool {
		vb := h.app.CurrentView()
		return vb != nil && vb.Id == sB.ID && !vb.Loading && len(vb.Messages) == 4
	})
	h.app.CurrentView().ListState.ScrollTo(0, ui.Start)
	h.tester.Move(cx, cy)
	h.tester.Frame()
	h.settle()
	for range 80 {
		h.tester.Advance(16 * time.Millisecond)
	}
	sessionBCleanPix := cropImageRegion(h.tester.Image(), 200, 80, 1000, 420)

	h.app.openSession(sA.ID)
	h.applyUntil("切回会话 A", func() bool {
		va := h.app.CurrentView()
		return va != nil && va.Id == sA.ID && !va.Loading
	})
	h.app.CurrentView().ListState.ScrollTo(0, ui.Start)
	h.tester.Frame()
	h.settle()
	for range 4 {
		h.tester.Scroll(cx, cy, 0, -50)
		h.tester.Advance(16 * time.Millisecond)
	}
	h.app.openSession(sB.ID)
	h.applyUntil("切换至会话 B", func() bool {
		vb := h.app.CurrentView()
		return vb != nil && vb.Id == sB.ID && !vb.Loading && len(vb.Messages) == 4
	})
	h.tester.Frame()
	sessionBFirstFramePix := cropImageRegion(h.tester.Image(), 200, 80, 1000, 420)
	if !bytes.Equal(sessionBCleanPix, sessionBFirstFramePix) {
		t.Fatal("会话 A 拉出橡皮筋后立即切换至会话 B，首帧正文像素即应与干净基线完全一致（不得串入 Translate 位移）")
	}

	// 5. 减弱动态效果：开启后滚轮应 1 帧直达目标且无越界橡皮筋。
	h.tester.SetPreferences(ui.Preferences{ReduceMotion: true})
	h.tester.Frame()
	vb := h.app.CurrentView()
	vb.ListState.ScrollTo(0, ui.Start)
	h.tester.Frame()
	h.settle()
	beforeRed := vb.ScrollState.Y
	h.tester.Wheel(cx, cy, 0, 100)
	h.tester.Frame()
	if math.Abs(float64(vb.ScrollState.Y-(beforeRed+100))) > 2 {
		t.Fatalf("减弱动态效果下滚轮应 1 帧直达目标：before=%.1f got=%.1f", beforeRed, vb.ScrollState.Y)
	}
}

func TestNativeScrollSettingsOverlayScrollbarWakePageAndDrag(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	h.app.SettingsOpen = true
	h.tester.Frame()
	h.settle()
	for range 80 {
		h.tester.Advance(16 * time.Millisecond)
	}

	if h.app.SettingsScroll.MaxY < 100 {
		t.Fatalf("设置页应存在足够溢出内容以检验原生滚动，got MaxY=%.1f", h.app.SettingsScroll.MaxY)
	}

	// 依据 settings.go 居中模态弹窗尺寸计算设置内容区精确右缘坐标（1240×760 -> left=32, w=1176, top=57, h=646）。
	b := h.tester.Image().Bounds()
	winW, winH := float32(b.Dx()), float32(b.Dy())
	dlgW := min(winW-64, float32(1280))
	dlgH := min(winH*0.85, float32(872))
	dlgLeft := float32(math.Round(float64((winW - dlgW) / 2)))
	dlgTop := float32(math.Round(float64((winH - dlgH) / 2)))
	edgeX := dlgLeft + dlgW - 5
	trackBottomY := dlgTop + dlgH - 36
	thumbStartY := dlgTop + 48 + 40

	// 1. 滚动条完全隐藏时，直接点击设置页最右缘（不提前移入唤醒）不得误触发 85% 翻页。
	h.tester.ClickAt(edgeX, trackBottomY)
	h.tester.Advance(250 * time.Millisecond)
	if h.app.SettingsScroll.Y > 1 {
		t.Fatalf("滚动条隐藏期直接点击最右缘不得误触发翻页，got Y=%.1f", h.app.SettingsScroll.Y)
	}

	// 2. 指针移入设置内容区最右缘唤醒独立 Overlay 滚动条并推进淡入（>12% 可见），随后点击下方轨道应平滑向下翻页。
	h.tester.Move(edgeX, trackBottomY)
	h.tester.Advance(64 * time.Millisecond)
	h.tester.ClickAt(edgeX, trackBottomY)
	for range 22 {
		h.tester.Advance(16 * time.Millisecond)
	}
	if h.app.SettingsScroll.Y < 80 {
		t.Fatalf("右缘唤醒并淡入可见后点击下方轨道应平滑向下翻页，got Y=%.1f", h.app.SettingsScroll.Y)
	}

	// 3. 在滑块位置按下并向下拖拽，应实时跟手带动设置页滚动，松手后正确清态。
	h.app.SettingsScroll.Y = 0
	h.tester.Frame()
	h.tester.Move(edgeX, thumbStartY)
	h.tester.Advance(64 * time.Millisecond)
	h.tester.Press(edgeX, thumbStartY)
	h.tester.Move(edgeX, thumbStartY+180)
	h.tester.Frame()
	h.tester.Release(edgeX, thumbStartY+180)
	h.tester.Frame()
	if h.app.SettingsScroll.Y < 60 {
		t.Fatalf("拖拽设置页独立 Overlay 滚动块应明显带动页面向下滚动，got Y=%.1f", h.app.SettingsScroll.Y)
	}
}
