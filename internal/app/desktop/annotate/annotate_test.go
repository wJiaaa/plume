package annotate

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/infra/locales"
	eng "plume/internal/ui/engines/annotate"
	"plume/internal/ui/tokens/theme"
)

func writeSamplePNGFile(t *testing.T, path string) {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 64, 48))
	for y := range 48 {
		for x := range 64 {
			img.SetNRGBA(x, y, color.NRGBA{R: 220, G: 225, B: 235, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatalf("write png: %v", err)
	}
}

func TestBubbleImageAnnotateInsertsIntoComposer(t *testing.T) {
	dir := t.TempDir()
	imgPath := filepath.Join(dir, "bubble.png")
	writeSamplePNGFile(t, imgPath)

	app := &state.App{DataDir: dir, CurrentID: "sess-1"}
	Open(app, imgPath, true, "sess-1")
	if !HasOpen(app) {
		t.Fatal("expected annotate modal open")
	}
	sess := Active(app)
	sess.Doc.AddItem(eng.Item{Kind: eng.ToolRect, Start: eng.Point{X: 4, Y: 4}, End: eng.Point{X: 40, Y: 30}})

	// 验证真渲染不 panic
	p := theme.Compute(false, ui.RGB(59, 130, 246), 0.6)
	tester := ui.NewTester(func(c *ui.Context) {
		BuildOverlay(app, c, p)
	}, 900, 640)
	tester.Frame()

	// 提交气泡内标注 -> 必须以「标注图.png」回填至输入框附件
	m := locales.In("zh-Hans")
	if err := CommitInsertToComposer(app, m); err != nil {
		t.Fatalf("commit insert failed: %v", err)
	}
	if HasOpen(app) {
		t.Fatal("expected annotate modal closed after commit")
	}
	if len(app.Attachments) != 1 || app.Attachments[0].Name != "标注图.png" || !app.Attachments[0].IsImage {
		t.Fatalf("expected 标注图.png attachment in composer, got %+v", app.Attachments)
	}
}

func TestExternalImageAnnotateSavesOriginal(t *testing.T) {
	dir := t.TempDir()
	imgPath := filepath.Join(dir, "doc.png")
	writeSamplePNGFile(t, imgPath)
	before, _ := os.ReadFile(imgPath)

	app := &state.App{DataDir: dir}
	Open(app, imgPath, false, "")
	sess := Active(app)
	sess.Doc.AddItem(eng.Item{Kind: eng.ToolLine, Color: eng.PresetColors[0], StrokeWidth: 4, Start: eng.Point{X: 2, Y: 2}, End: eng.Point{X: 60, Y: 40}})

	if err := CommitSaveOriginal(app, locales.In("zh-Hans")); err != nil {
		t.Fatalf("commit save original failed: %v", err)
	}
	after, err := os.ReadFile(imgPath)
	if err != nil {
		t.Fatalf("read saved original: %v", err)
	}
	if bytes.Equal(before, after) {
		t.Fatal("expected saved original PNG to reflect annotations")
	}
}
