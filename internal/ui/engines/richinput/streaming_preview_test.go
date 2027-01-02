package richinput

import (
	"testing"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"plume/internal/ui/tokens/theme"
)

func TestStreamingPreviewLifecycleAndSingleUndo(t *testing.T) {
	var st State
	val := "前缀，后缀"
	st.SetMarkdown(val, &val)
	// 将光标放到「前缀，」之后（rune 偏移 3）
	st.SetCaret(3)

	st.BeginStreamingPreview(&val)
	if !st.HasStreamingPreview() {
		t.Fatal("BeginStreamingPreview 后 HasStreamingPreview 应为 true")
	}

	st.UpdateStreamingPreview("今天", &val)
	if val != "前缀，今天后缀" {
		t.Fatalf("首次流式预览文本不符: got=%q", val)
	}
	ts, te, ok := findStreamingPreviewRange(st.EnsureDoc().Text())
	if !ok || ts != 3 || te != 5 {
		t.Fatalf("浅灰标签范围不符: ok=%v start=%d end=%d", ok, ts, te)
	}

	// 模拟多次流式纠错与标点增量更新
	st.UpdateStreamingPreview("今天天气", &val)
	st.UpdateStreamingPreview("今天天气真不错", &val)
	if val != "前缀，今天天气真不错后缀" {
		t.Fatalf("连续流式更新结果不符: got=%q", val)
	}
	_, caret := st.Selection()
	if caret != 10 {
		t.Fatalf("流式更新后光标应停在预览末尾 10，got=%d", caret)
	}

	// 定稿：浅灰标签消失，转为普通深色正文，且单步 Undo 即可完整撤回整句输入
	st.CommitStreamingPreview("今天天气真不错！", &val)
	if st.HasStreamingPreview() {
		t.Fatal("CommitStreamingPreview 后 HasStreamingPreview 应为 false")
	}
	if val != "前缀，今天天气真不错！后缀" {
		t.Fatalf("定稿文本不符: got=%q", val)
	}
	if _, _, hasTag := findStreamingPreviewRange(st.EnsureDoc().Text()); hasTag {
		t.Fatal("定稿后文档中不应残留 StreamingPreviewTag")
	}

	st.EnsureDoc().Undo()
	if got := st.PlainText(); got != "前缀，后缀" {
		t.Fatalf("定稿后单步 Undo 应完整回退到录音前正文，got=%q", got)
	}
}

func TestStreamingPreviewCancelRestoresSelection(t *testing.T) {
	var st State
	val := "hello world"
	st.SetMarkdown(val, &val)
	st.EnsureDoc().SetSelection(6, 11) // 选中 "world"

	st.BeginStreamingPreview(&val)
	st.UpdateStreamingPreview("plume", &val)
	if val != "hello plume" {
		t.Fatalf("覆盖选区流式预览不符: got=%q", val)
	}

	st.CancelStreamingPreview(&val)
	if val != "hello world" {
		t.Fatalf("取消流式预览应完整恢复原选区正文: got=%q", val)
	}
	if st.HasStreamingPreview() {
		t.Fatal("取消后不应保持 previewActive")
	}
}

func TestStreamingPreviewSurvivesManualEditDuringCapture(t *testing.T) {
	var st State
	val := "开头"
	st.SetMarkdown(val, &val)
	st.SetCaretEnd()

	st.BeginStreamingPreview(&val)
	st.UpdateStreamingPreview("草稿一", &val)

	// 模拟用户在录音过程中手动在开头插入两个字
	st.EnsureDoc().Edit(func(e *richtext.Edit) {
		e.ReplaceString(0, 0, "【注】", richtext.Attributes{})
	})

	st.UpdateStreamingPreview("草稿二", &val)
	if got := st.PlainText(); got != "【注】开头草稿二" {
		t.Fatalf("手工编辑后流式预览应按标签重定位，got=%q", got)
	}
	st.CommitStreamingPreview("最终稿", &val)
	if got := st.PlainText(); got != "【注】开头最终稿" {
		t.Fatalf("手工编辑后定稿结果不符，got=%q", got)
	}
}

func TestStreamingPreviewViewTagStyleRendersCleanly(t *testing.T) {
	pal := theme.Compute(false, mygostyle.Hex("#339cff"), 0.5)
	palSig := ui.NewSignal(pal)
	valSig := ui.NewSignal("")
	var st State

	tt := ui.NewTester(func() {
		ui.Current().Root().Style(mygostyle.Background(pal.Input))
		View(&st, valSig, palSig, Options{Key: "voice-preview-test", FontSize: 16})
	}, 480, 160)
	defer tt.Close()

	// 1. 同一段中同时渲染左侧已确认深黑字与右侧流式浅灰字，通过真像素亮度断言流式灰字显著浅于深黑正文。
	val := "黑"
	st.SetMarkdown(val, &val)
	st.SetCaretEnd()
	st.BeginStreamingPreview(&val)
	st.UpdateStreamingPreview("灰", &val)
	tt.Frame()
	if valSig.Peek() != "黑灰" {
		t.Fatalf("视图 doc.Version 监听应同步流式文本到 value signal，got=%q", valSig.Peek())
	}
	imgMix := tt.Image()
	darkMinLuma := 255
	grayMinLuma := 255
	b := imgMix.Bounds()
	// "黑" 位于前段 x∈[0,24)，"灰" 位于紧随其后的 x∈[24,52)（均在首行 y∈[0,36)）
	for y := b.Min.Y; y < min(b.Max.Y, b.Min.Y+36); y++ {
		for x := b.Min.X; x < min(b.Max.X, b.Min.X+52); x++ {
			r, g, bl, _ := imgMix.At(x, y).RGBA()
			luma := int((r>>8)*299+(g>>8)*587+(bl>>8)*114) / 1000
			if x < b.Min.X+22 {
				if luma < darkMinLuma {
					darkMinLuma = luma
				}
			} else if x >= b.Min.X+24 {
				if luma < grayMinLuma {
					grayMinLuma = luma
				}
			}
		}
	}
	if darkMinLuma > 70 {
		t.Fatalf("已确认深黑正文最暗像素亮度应 <= 70，got=%d", darkMinLuma)
	}
	if grayMinLuma < 105 || grayMinLuma <= darkMinLuma+55 {
		t.Fatalf("语音流式预览文字必须渲染为明显浅灰色（与深黑正文拉出显著反差）：darkMin=%d grayMin=%d", darkMinLuma, grayMinLuma)
	}

	// 2. 定稿后浅灰文字立刻转为正常深黑色，像素亮度显著变暗至与正文一致。
	st.CommitStreamingPreview("灰", &val)
	tt.Frame()
	if valSig.Peek() != "黑灰" {
		t.Fatalf("定稿后 value signal 应同步为最终文本，got=%q", valSig.Peek())
	}
	imgCommitted := tt.Image()
	committedRightMinLuma := 255
	for y := b.Min.Y; y < min(b.Max.Y, b.Min.Y+36); y++ {
		for x := b.Min.X + 24; x < min(b.Max.X, b.Min.X+52); x++ {
			r, g, bl, _ := imgCommitted.At(x, y).RGBA()
			luma := int((r>>8)*299+(g>>8)*587+(bl>>8)*114) / 1000
			if luma < committedRightMinLuma {
				committedRightMinLuma = luma
			}
		}
	}
	if committedRightMinLuma > 70 {
		t.Fatalf("定稿后语音文字应立即变为深黑色（<=70），got=%d", committedRightMinLuma)
	}
	assertCleanReactive(t, tt)
}
