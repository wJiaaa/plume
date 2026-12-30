package annotate

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func makeCheckeredImage(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			if ((x/4)+(y/4))%2 == 0 {
				img.SetNRGBA(x, y, color.NRGBA{R: 20, G: 180, B: 220, A: 255})
			} else {
				img.SetNRGBA(x, y, color.NRGBA{R: 240, G: 240, B: 245, A: 255})
			}
		}
	}
	return img
}

func TestAllEightToolsExportUndoAndPerItemProperties(t *testing.T) {
	src := makeCheckeredImage(200, 160)
	doc := NewDocument(200, 160)

	// 1. 逐一添加 8 种工具且设置每笔独立的线宽/字号/马赛克块大小
	penItem := doc.AddItem(Item{
		Kind: ToolPen, Color: PresetColors[0], StrokeWidth: 3,
		Points: []Point{{10, 10}, {30, 20}, {45, 15}},
	})
	lineItem := doc.AddItem(Item{
		Kind: ToolLine, Color: PresetColors[1], StrokeWidth: 6,
		Start: Point{10, 40}, End: Point{80, 40},
	})
	arrowItem := doc.AddItem(Item{
		Kind: ToolArrow, Color: PresetColors[2], StrokeWidth: 4,
		Start: Point{10, 70}, End: Point{90, 90},
	})
	rectItem := doc.AddItem(Item{
		Kind: ToolRect, Color: PresetColors[3], StrokeWidth: 5,
		Start: Point{110, 10}, End: Point{180, 60},
	})
	ellipseItem := doc.AddItem(Item{
		Kind: ToolEllipse, Color: PresetColors[4], StrokeWidth: 3,
		Start: Point{110, 70}, End: Point{185, 120},
	})
	stepItem := doc.AddItem(Item{
		Kind: ToolStep, Color: PresetColors[0], FontSize: 22,
		Start: Point{40, 130},
	})
	textItem := doc.AddItem(Item{
		Kind: ToolText, Color: PresetColors[4], FontSize: 18,
		Start: Point{70, 125}, Text: "HELLO WORLD", TextWidth: 90,
	})
	mosaicItem := doc.AddItem(Item{
		Kind: ToolMosaic, MosaicBlock: 16, MosaicBrush: 32,
		Points: []Point{{128, 136}, {160, 136}, {180, 144}},
	})

	if stepItem.StepNumber != 1 {
		t.Fatalf("expected first step number 1, got %d", stepItem.StepNumber)
	}
	if penItem.StrokeWidth == lineItem.StrokeWidth || mosaicItem.MosaicBlock != 16 {
		t.Fatal("expected independent per-item strokeWidth/mosaicBlock")
	}

	// 2. 验证线/箭头 2 点手柄、矩/椭圆 4 角手柄、文字右宽手柄与拖拽
	if len(arrowItem.Handles()) != 2 || len(lineItem.Handles()) != 2 {
		t.Fatalf("line/arrow must expose 2 endpoint handles")
	}
	if len(rectItem.Handles()) != 4 || len(ellipseItem.Handles()) != 4 {
		t.Fatalf("rect/ellipse must expose 4 corner handles")
	}
	if len(textItem.Handles()) != 1 || textItem.Handles()[0].Kind != HandleTextRight {
		t.Fatalf("text must expose 1 right-width handle")
	}
	if len(mosaicItem.Handles()) != 0 {
		t.Fatalf("brush mosaic must expose no corner handles, got %d", len(mosaicItem.Handles()))
	}

	// 测试手柄命中与无漂移形变
	doc.SelectedID = textItem.ID
	th := textItem.Handles()[0].Pos
	hitID, hitHandle := doc.HitTest(th.X, th.Y, 6)
	if hitID != textItem.ID || hitHandle != HandleTextRight {
		t.Fatalf("expected text right handle hit, got id=%d h=%v", hitID, hitHandle)
	}
	origText := doc.FindItem(textItem.ID).Clone()
	doc.ApplyDrag(textItem.ID, HandleTextRight, origText, 30, 0)
	if doc.FindItem(textItem.ID).TextWidth != 120 {
		t.Fatalf("expected text width 120 after drag, got %.1f", doc.FindItem(textItem.ID).TextWidth)
	}

	// 测试矩形右下角手柄拉伸
	doc.SelectedID = rectItem.ID
	origRect := doc.FindItem(rectItem.ID).Clone()
	doc.ApplyDrag(rectItem.ID, HandleBR, origRect, 10, 15)
	if got := doc.FindItem(rectItem.ID).Bounds(); got.W != 80 || got.H != 65 {
		t.Fatalf("expected rect resized to 80x65, got %+v", got)
	}

	// 3. 合成并导出 PNG，校验尺寸一致且马赛克块像素确实均值化
	pngBytes, err := ExportPNG(src, doc)
	if err != nil {
		t.Fatalf("export png failed: %v", err)
	}
	decoded, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		t.Fatalf("decode exported png: %v", err)
	}
	if decoded.Bounds().Dx() != 200 || decoded.Bounds().Dy() != 160 {
		t.Fatalf("unexpected exported bounds %v", decoded.Bounds())
	}
	// 验证马赛克网格块 (gx=8, gy=8 => x=128..143, y=128..143) 内像素一致
	c1 := decoded.At(130, 130)
	c2 := decoded.At(134, 130)
	if c1 != c2 {
		t.Fatalf("expected mosaic block uniform pixels, got %v vs %v", c1, c2)
	}

	// 4. 撤销栈回退
	before := len(doc.Items)
	if !doc.Undo() || len(doc.Items) != before-1 {
		t.Fatalf("undo failed: before=%d after=%d", before, len(doc.Items))
	}
}

func TestAnnotateCanvasAndToolbarRender(t *testing.T) {
	src := makeCheckeredImage(120, 90)
	bmp := ui.NewBitmap(src)
	doc := NewDocument(120, 90)
	doc.AddItem(Item{Kind: ToolArrow, Start: Point{10, 10}, End: Point{80, 60}})
	st := &CanvasState{}

	tester := ui.NewTester(func() {
		ui.Column().Key("root").Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(8)).Children(func() {
			BuildFloatingToolbar("ann-tb", doc, ToolbarConfig{})
			BuildCanvasWithOptions("ann-cv", bmp, doc, st, func() string { return "Type..." }, CanvasOptions{ShowMosaic: true})
		})
	}, 640, 480)
	tester.Frame()
	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if w := tester.OwnedWrites(); len(w) > 0 {
		t.Fatalf("owned writes: %v", w)
	}
	if se := tester.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
}

func TestAnnotateMoveClampNoSquashUndoCancelAndTextSync(t *testing.T) {
	// L3-12: HandleMove 整体钳制包围盒，拖到边缘不得压扁矩形或画笔路径
	doc := NewDocument(200, 160)
	rectIt := doc.AddItem(Item{Kind: ToolRect, Start: Point{20, 30}, End: Point{100, 80}})
	origRect := doc.FindItem(rectIt.ID).Clone()
	doc.ApplyDrag(rectIt.ID, HandleMove, origRect, -100, -100)
	b := doc.FindItem(rectIt.ID).Bounds()
	if b.X != 0 || b.Y != 0 || b.W != 80 || b.H != 50 {
		t.Fatalf("rect squashed on left-top edge clamp: %+v", b)
	}
	doc.ApplyDrag(rectIt.ID, HandleMove, origRect, 500, 500)
	b = doc.FindItem(rectIt.ID).Bounds()
	if b.X != 120 || b.Y != 110 || b.W != 80 || b.H != 50 {
		t.Fatalf("rect squashed on right-bottom edge clamp: %+v", b)
	}

	penIt := doc.AddItem(Item{Kind: ToolPen, Points: []Point{{10, 10}, {40, 25}, {60, 50}}})
	origPen := doc.FindItem(penIt.ID).Clone()
	doc.ApplyDrag(penIt.ID, HandleMove, origPen, -200, 300)
	pb := doc.FindItem(penIt.ID).Bounds()
	if pb.W != 50 || pb.H != 40 {
		t.Fatalf("pen stroke squashed on edge clamp: %+v", pb)
	}

	// L3-12: CancelDrag 回滚已修改图形并弹出未完成撤销点
	beforeCancel := doc.FindItem(rectIt.ID).Clone()
	st := &CanvasState{
		Dragging:       true,
		DragMode:       dragEdit,
		DragItemID:     rectIt.ID,
		DragHandle:     HandleMove,
		DragOrig:       beforeCancel,
		DragUndoPushed: false,
	}
	undoBefore := len(doc.undoStack)
	doc.PushUndo()
	st.DragUndoPushed = true
	doc.ApplyDrag(rectIt.ID, HandleMove, beforeCancel, -30, -20)
	st.CancelDrag(doc)
	if len(doc.undoStack) != undoBefore {
		t.Fatalf("CancelDrag must pop uncommitted undo snapshot: got %d want %d", len(doc.undoStack), undoBefore)
	}
	if got := doc.FindItem(rectIt.ID).Bounds(); got != beforeCancel.Bounds() {
		t.Fatalf("CancelDrag must restore orig bounds: got %+v want %+v", got, beforeCancel.Bounds())
	}

	// L3-12: 文本编辑压入撤销栈，且 Undo 后 SyncTextSelection 自动回刷 TextDraft
	txtIt := doc.AddItem(Item{Kind: ToolText, Start: Point{20, 20}, Text: "初始", TextWidth: 100})
	doc.SelectedID = txtIt.ID
	sel := st.SyncTextSelection(doc)
	if sel == nil || st.TextDraft != "初始" {
		t.Fatalf("expected synced draft '初始', got %q", st.TextDraft)
	}
	st.TextDraft = "修改后中文"
	st.ApplyTextDraftChange(doc, sel)
	if doc.FindItem(txtIt.ID).Text != "修改后中文" {
		t.Fatalf("text change not applied")
	}
	if !doc.Undo() {
		t.Fatal("expected text edit to be undoable")
	}
	if doc.FindItem(txtIt.ID).Text != "初始" {
		t.Fatalf("expected text restored to '初始', got %q", doc.FindItem(txtIt.ID).Text)
	}
	st.SyncTextSelection(doc)
	if st.TextDraft != "初始" {
		t.Fatalf("TextDraft must sync after Undo, got %q", st.TextDraft)
	}
}

func TestAnnotateCJKExportAndPreviewText(t *testing.T) {
	// L3-12: 导出中文与常见符号绝不画成相同实心方块，且不同汉字渲染结果可区分
	makeBlank := func() *image.NRGBA {
		img := image.NewNRGBA(image.Rect(0, 0, 160, 80))
		for y := range 80 {
			for x := range 160 {
				img.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
			}
		}
		return img
	}
	doc1 := NewDocument(160, 80)
	doc1.AddItem(Item{Kind: ToolText, Color: PresetColors[0], FontSize: 24, Start: Point{12, 16}, Text: "一二三", TextWidth: 140})
	out1 := Composite(makeBlank(), doc1)

	doc2 := NewDocument(160, 80)
	doc2.AddItem(Item{Kind: ToolText, Color: PresetColors[0], FontSize: 24, Start: Point{12, 16}, Text: "中文标注!", TextWidth: 140})
	out2 := Composite(makeBlank(), doc2)

	nonWhite1, nonWhite2 := 0, 0
	for i := 0; i < len(out1.Pix); i += 4 {
		if out1.Pix[i] < 250 || out1.Pix[i+1] < 250 || out1.Pix[i+2] < 250 {
			nonWhite1++
		}
		if out2.Pix[i] < 250 || out2.Pix[i+1] < 250 || out2.Pix[i+2] < 250 {
			nonWhite2++
		}
	}
	if nonWhite1 == 0 || nonWhite2 == 0 {
		t.Fatalf("expected visible CJK pixels: out1=%d out2=%d", nonWhite1, nonWhite2)
	}
	if bytes.Equal(out1.Pix, out2.Pix) {
		t.Fatal("distinct CJK strings rendered identical pixels (likely tofu/solid boxes)")
	}

	// 验证预览画布对 ToolStep 步骤号与非选中态 ToolText 正常渲染不 panic
	src := makeBlank()
	bmp := ui.NewBitmap(src)
	pDoc := NewDocument(160, 80)
	pDoc.AddItem(Item{Kind: ToolStep, Color: PresetColors[0], FontSize: 20, Start: Point{40, 40}})
	pDoc.AddItem(Item{Kind: ToolText, Color: PresetColors[3], FontSize: 18, Start: Point{70, 20}, Text: "预览中文", TextWidth: 80})
	pDoc.SelectedID = 0 // 非选中态触发 painter.Text 预览渲染
	st := &CanvasState{}
	tester := ui.NewTester(func() {
		BuildCanvasWithOptions("ann-preview-cjk", bmp, pDoc, st, func() string { return "输入" }, CanvasOptions{ShowMosaic: true})
	}, 320, 200)
	tester.Frame()

	// 验证单击选中不产生位移时绝不污染撤销栈
	undoCount := len(pDoc.undoStack)
	st.ResetDrag()
	// 验证点击步骤圆心（在 320x200 中 160x80 Contain 映射后 scale=2, 40*2=80, y=20+40*2=100）
	tester.ClickAt(ui.Point{X: 80, Y: 100})
	tester.Frame()
	if len(pDoc.undoStack) != undoCount {
		t.Fatalf("0px click select must not push undo snapshot: before=%d after=%d", undoCount, len(pDoc.undoStack))
	}
	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if w := tester.OwnedWrites(); len(w) > 0 {
		t.Fatalf("owned writes: %v", w)
	}
	if se := tester.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
}

func TestAnnotateRedoWeightsBrushMosaicShiftAndDynamicSteps(t *testing.T) {
	src := makeCheckeredImage(200, 160)
	doc := NewDocumentWithUnit(200, 160, 2.0)
	if doc.ActiveTool != ToolPen {
		t.Fatalf("default active tool must be ToolPen, got %q", doc.ActiveTool)
	}
	if len(PresetColors) != 5 {
		t.Fatalf("expected 5-color palette aligned with old version, got %d", len(PresetColors))
	}

	// 1. 撤销/重做与动态步骤序号重编
	s1 := doc.AddItem(Item{Kind: ToolStep, Start: Point{30, 30}})
	s2 := doc.AddItem(Item{Kind: ToolStep, Start: Point{60, 30}})
	s3 := doc.AddItem(Item{Kind: ToolStep, Start: Point{90, 30}})
	if doc.StepIndexFor(s1.ID) != 1 || doc.StepIndexFor(s2.ID) != 2 || doc.StepIndexFor(s3.ID) != 3 {
		t.Fatalf("unexpected initial step indices")
	}
	if !doc.DeleteItem(s2.ID) {
		t.Fatal("delete middle step failed")
	}
	if doc.StepIndexFor(s3.ID) != 2 {
		t.Fatalf("deleting step 2 must renumber step 3 to 2, got %d", doc.StepIndexFor(s3.ID))
	}
	if !doc.Undo() || doc.StepIndexFor(s3.ID) != 3 {
		t.Fatalf("undo must restore step 2 and renumber step 3 back to 3")
	}
	if !doc.CanRedo() || !doc.Redo() || doc.StepIndexFor(s3.ID) != 2 {
		t.Fatalf("redo must re-delete step 2 and renumber step 3 to 2")
	}

	// 2. Shift 几何约束（正方形 + 15° 吸附）
	sq := ConstrainEnd(ToolRect, Point{10, 10}, Point{50, 25}, true)
	if sq.X != 50 || sq.Y != 50 {
		t.Fatalf("Shift rect must constrain to square, got %+v", sq)
	}
	ln := ConstrainEnd(ToolLine, Point{0, 0}, Point{100, 10}, true)
	if ln.Y > 1 || ln.Y < -1 {
		t.Fatalf("Shift line near 0 deg must snap to horizontal, got %+v", ln)
	}

	// 3. 涂抹式马赛克笔刷 + 文字底色胶囊 + 区域裁切导出
	doc.SetWeight(1.8)
	doc.AddItem(Item{
		Kind:        ToolMosaic,
		MosaicBlock: 12,
		MosaicBrush: 28,
		Points:      []Point{{40, 80}, {70, 80}, {100, 80}},
	})
	doc.AddItem(Item{
		Kind:      ToolText,
		Color:     PresetColors[0],
		TextBg:    TextBgPresets[3],
		FontSize:  22,
		Start:     Point{20, 110},
		Text:      "高亮说明",
		TextWidth: 120,
	})
	region := CompositeRegion(src, doc, image.Rect(10, 10, 180, 150))
	if region == nil || region.Bounds().Dx() != 170 || region.Bounds().Dy() != 140 {
		t.Fatalf("unexpected CompositeRegion bounds: %v", region)
	}

	// 4. 实时预览与属性气泡（上/下方向）真渲染无 panic
	st := &CanvasState{}
	bmp := ui.NewBitmap(src)
	doc.SetActiveTool(ToolText)
	tester := ui.NewTester(func() {
		ui.Box().Key("root").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildCanvasWithOptions("cv", bmp, doc, st, func() string { return "输入" }, CanvasOptions{
				SrcImg:     src,
				ShowMosaic: true,
			})
			ui.Box().Key("tb-wrap").Style(s.Position(s.Absolute), s.Left(20), s.Top(80)).Children(func() {
				BuildFloatingToolbar("tb", doc, ToolbarConfig{
					BubbleSide: func() BubbleSide { return BubbleBelow },
					ViewportW:  func() float32 { return 800 },
					BarLeft:    func() float32 { return 20 },
					OnPin:      func() {},
					OnDownload: func() {},
					OnCancel:   func() {},
					OnConfirm:  func() {},
				})
			})
		})
	}, 800, 480)
	tester.Frame()
	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if w := tester.OwnedWrites(); len(w) > 0 {
		t.Fatalf("owned writes: %v", w)
	}
	if se := tester.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
}

func TestAnnotateRetainedInteractions(t *testing.T) {
	src := makeCheckeredImage(200, 160)
	bmp := ui.NewBitmap(src)
	doc := NewDocument(200, 160)
	st := &CanvasState{}
	dragEvents := 0
	var lastDragDX float32

	tester := ui.NewTester(func() {
		ui.Column().Key("root").Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(8)).Children(func() {
			BuildFloatingToolbar("tb", doc, ToolbarConfig{
				BubbleSide: func() BubbleSide { return BubbleBelow },
				ViewportW:  func() float32 { return 800 },
				BarLeft:    func() float32 { return 0 },
				OnBarDrag: func(dx, dy float32, held, canceled bool) {
					dragEvents++
					lastDragDX += dx
				},
			})
			BuildCanvasWithOptions("cv", bmp, doc, st, func() string { return "输入标注" }, CanvasOptions{ShowMosaic: true})
		})
	}, 800, 520)
	tester.Frame()

	// 1. 点击工具栏切换为矩形工具，再在画布上拖拽创建一个矩形
	if err := tester.Click("Rect"); err != nil {
		t.Fatalf("click Rect tool failed: %v", err)
	}
	if doc.ActiveTool != ToolRect {
		t.Fatalf("expected active tool ToolRect, got %q", doc.ActiveTool)
	}
	tester.Press(ui.Point{X: 250, Y: 200}, 0)
	tester.MoveTo(ui.Point{X: 350, Y: 280})
	tester.Release(ui.Point{X: 350, Y: 280})
	tester.Frame()
	if len(doc.Items) != 1 || doc.Items[0].Kind != ToolRect {
		t.Fatalf("expected 1 rect item after drag, got %+v", doc.Items)
	}

	// 2. 切换为文字工具，点击画布创建文字项并自动聚焦输入，⌘Enter 提交
	if err := tester.Click("Text"); err != nil {
		t.Fatalf("click Text tool failed: %v", err)
	}
	tester.ClickAt(ui.Point{X: 420, Y: 260})
	tester.Frame()
	if st.EditingTextID == 0 || !st.TextFocused() {
		t.Fatalf("expected new text item focused: editing=%d focused=%v", st.EditingTextID, st.TextFocused())
	}
	tester.Type("标注OK")
	tester.Frame()
	if sel := doc.FindItem(st.EditingTextID); sel == nil || sel.Text != "标注OK" {
		t.Fatalf("expected text draft synced to doc, got %+v", sel)
	}
	tester.Key(ui.Cmd, ui.KeyEnter)
	tester.Frame()
	if st.TextFocused() {
		t.Fatal("expected Cmd+Enter to blur inline text editor")
	}

	// 3. 点击撤销按钮验证工具栏响应式交互
	if err := tester.Click("Undo"); err != nil {
		t.Fatalf("click Undo failed: %v", err)
	}
	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if w := tester.OwnedWrites(); len(w) > 0 {
		t.Fatalf("owned writes: %v", w)
	}
	if se := tester.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
	_ = dragEvents
	_ = lastDragDX
}

func TestFloatingToolbarBubbleAboveClickable(t *testing.T) {
	doc := NewDocument(300, 200)
	doc.ActiveTool = ToolPen
	origWidth := doc.StrokeWidth
	p := theme.Compute(false, s.RGB(59, 130, 246), 0.5)
	p.Reduced = true

	tester := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			BuildFloatingToolbar("tb-above", doc, ToolbarConfig{
				BubbleSide: func() BubbleSide { return BubbleAbove },
				Labels: ToolbarLabels{
					Pen: "Pen", Thick: "Thick", ColorBlue: "Blue",
				},
			})
		})
	}, 640, 260)
	tester.Frame()

	if err := tester.Click("Thick"); err != nil {
		t.Fatalf("BubbleAbove 线宽按钮应可点击（不得被 s.Px 钳零遮挡）: %v", err)
	}
	if err := tester.Click("Blue"); err != nil {
		t.Fatalf("BubbleAbove 颜色按钮应可点击: %v", err)
	}
	if doc.StrokeWidth <= origWidth || doc.Color != PresetColors[1] {
		t.Fatalf("点击 BubbleAbove 气泡后属性未更新: width=%v (orig=%v) color=%v", doc.StrokeWidth, origWidth, doc.Color)
	}
}

func TestSystemFontSetLoadsFullFallbackChain(t *testing.T) {
	fonts := globalSystemFonts.load()
	// 当前宿主至少存在多个系统字体候选时，不应在命中首个中文字体后提前 break 丢弃回退链。
	var existing int
	for _, p := range candidateSystemFontPaths() {
		if _, err := os.Stat(p); err == nil {
			existing++
		}
	}
	if existing >= 2 && len(fonts) < 2 {
		t.Fatalf("系统存在 %d 个候选字体文件，但回退链仅加载了 %d 个", existing, len(fonts))
	}
}

func TestDrawFallbackRuneRendersCleanMissingBox(t *testing.T) {
	col := color.NRGBA{R: 255, G: 0, B: 0, A: 255}
	img1 := image.NewNRGBA(image.Rect(0, 0, 48, 48))
	img2 := image.NewNRGBA(image.Rect(0, 0, 48, 48))
	adv1 := drawFallbackRune(img1, '\U000F0001', 4, 4, 3, 24, col)
	adv2 := drawFallbackRune(img2, '\U000F0002', 4, 4, 3, 24, col)
	if adv1 != adv2 || !bytes.Equal(img1.Pix, img2.Pix) {
		t.Fatalf("缺失字形应统一渲染空心缺字框（□），绝不能按码点哈希伪造随机笔画：adv1=%d adv2=%d", adv1, adv2)
	}
	// 缺字框内部中心点应为空心透明，边界处应有绘制像素。
	center := img1.NRGBAAt(14, 14)
	if center.A != 0 {
		t.Fatalf("缺字框内部应为空心，中心像素 alpha=%d", center.A)
	}
	hasInk := false
	for i := 3; i < len(img1.Pix); i += 4 {
		if img1.Pix[i] > 0 {
			hasInk = true
			break
		}
	}
	if !hasInk {
		t.Fatal("缺字框边框未绘制任何可见像素")
	}
}
