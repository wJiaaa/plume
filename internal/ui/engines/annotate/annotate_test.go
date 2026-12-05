package annotate

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"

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
		Kind: ToolText, Color: PresetColors[5], FontSize: 18,
		Start: Point{70, 125}, Text: "HELLO WORLD", TextWidth: 90,
	})
	mosaicItem := doc.AddItem(Item{
		Kind: ToolMosaic, MosaicBlock: 16,
		Start: Point{120, 125}, End: Point{190, 155},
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
	// 验证马赛克块 (120..135, 125..140) 内像素一致
	c1 := decoded.At(122, 127)
	c2 := decoded.At(126, 131)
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
	p := theme.Compute(true, ui.RGB(59, 130, 246), 0.6)

	tester := ui.NewTester(func(c *ui.Context) {
		ui.Column(c.Key("root")).Fill().Gap(8).Children(func() {
			BuildToolbar(c, "ann-tb", doc, p, ToolbarLabels{})
			BuildCanvas(c, "ann-cv", bmp, doc, st, p, "Type...")
		})
	}, 640, 480)
	tester.Frame()
}
