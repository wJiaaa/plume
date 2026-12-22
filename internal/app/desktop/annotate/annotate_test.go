// annotate_test.go 验证图片标注弹窗回填输入框、保存原图、另存为取消/确认、编字态快捷键隔离与主题语言切换。
package annotate

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	eng "plume/internal/ui/engines/annotate"
	"plume/internal/ui/tokens/theme"
)

func writeSamplePNGFileSized(t *testing.T, path string, w, h int) {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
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

func writeSamplePNGFile(t *testing.T, path string) {
	t.Helper()
	writeSamplePNGFileSized(t, path, 64, 48)
}

func TestBubbleImageAnnotateInsertsIntoComposer(t *testing.T) {
	dir := t.TempDir()
	imgPath := filepath.Join(dir, "bubble.png")
	writeSamplePNGFile(t, imgPath)

	var fallbackSID, fallbackName string
	var fallbackRaw []byte
	h := &Host{
		MediaDir: func() string { return dir },
		AttachFallbackPNG: func(sessionID, outName string, raw []byte) error {
			fallbackSID, fallbackName = sessionID, outName
			fallbackRaw = append([]byte(nil), raw...)
			return nil
		},
	}
	Open(h, imgPath, true, "sess-1")
	if !HasOpen(h) {
		t.Fatal("expected annotate modal open")
	}
	sess := Active(h)
	sess.Doc.AddItem(eng.Item{Kind: eng.ToolRect, Start: eng.Point{X: 4, Y: 4}, End: eng.Point{X: 40, Y: 30}})

	// 验证真渲染不 panic
	tester := ui.NewTester(func() {
		BuildOverlay(h)
	}, 900, 640)
	tester.Frame()
	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if st := tester.StaticEffects(); len(st) > 0 {
		t.Fatalf("static effects: %v", st)
	}
	if ow := tester.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned writes: %v", ow)
	}

	// 提交气泡内标注 -> 必须以「标注图.png」回填至输入框附件
	m := locales.In("zh-Hans")
	if err := CommitInsertToComposer(h, m); err != nil {
		t.Fatalf("commit insert failed: %v", err)
	}
	if HasOpen(h) {
		t.Fatal("expected annotate modal closed after commit")
	}
	if fallbackSID != "sess-1" || fallbackName != "标注图.png" || len(fallbackRaw) == 0 {
		t.Fatalf("expected 标注图.png fallback attachment for sess-1, got sid=%q name=%q bytes=%d", fallbackSID, fallbackName, len(fallbackRaw))
	}
}

func TestExternalImageAnnotateSavesOriginal(t *testing.T) {
	dir := t.TempDir()
	imgPath := filepath.Join(dir, "doc.png")
	writeSamplePNGFile(t, imgPath)
	before, _ := os.ReadFile(imgPath)

	h := &Host{MediaDir: func() string { return dir }}
	Open(h, imgPath, false, "")
	sess := Active(h)
	sess.Doc.AddItem(eng.Item{Kind: eng.ToolLine, Color: eng.PresetColors[0], StrokeWidth: 4, Start: eng.Point{X: 2, Y: 2}, End: eng.Point{X: 60, Y: 40}})

	if err := CommitSaveOriginal(h, locales.In("zh-Hans")); err != nil {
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

func TestAnnotateSaveAsCancelKeepsModalAndSuccessCloses(t *testing.T) {
	dir := t.TempDir()
	imgPath := filepath.Join(dir, "src.png")
	writeSamplePNGFile(t, imgPath)

	// 1. 系统保存框点取消：不得关闭标注弹窗，保留标注内容。
	canceled := make(chan struct{})
	h := &Host{
		MediaDir: func() string { return dir },
		SaveFileDialog: func(mygo.SaveDialogOptions) (string, error) {
			close(canceled)
			return "", nil
		},
	}
	Open(h, imgPath, false, "")
	sess := Active(h)
	sess.Doc.AddItem(eng.Item{Kind: eng.ToolRect, Start: eng.Point{X: 2, Y: 2}, End: eng.Point{X: 30, Y: 20}})

	if err := CommitSaveAs(h, locales.In("zh-Hans")); err != nil {
		t.Fatalf("CommitSaveAs cancel err: %v", err)
	}
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("等待保存对话框超时")
	}
	if !HasOpen(h) || len(Active(h).Doc.Items) != 1 {
		t.Fatal("保存框取消后必须保持标注弹窗打开且不丢标注")
	}

	// 2. 系统保存框确认且写盘成功：写入文件并关闭弹窗。
	outPath := filepath.Join(dir, "out.png")
	done := make(chan struct{})
	h.SaveFileDialog = func(mygo.SaveDialogOptions) (string, error) {
		return outPath, nil
	}
	h.PostUI = func(fn func()) {
		fn()
		close(done)
	}
	if err := CommitSaveAs(h, locales.In("zh-Hans")); err != nil {
		t.Fatalf("CommitSaveAs confirm err: %v", err)
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("等待另存为完成回调超时")
	}
	if HasOpen(h) {
		t.Fatal("另存为写盘成功后应自动关闭标注弹窗")
	}
	if _, err := os.Stat(outPath); err != nil {
		t.Fatalf("另存为目标文件应已落盘: %v", err)
	}
}

func TestAnnotateTextBoxDeleteCmdZAndApplyComposerDraft(t *testing.T) {
	dir := t.TempDir()
	imgPath := filepath.Join(dir, "bubble.png")
	writeSamplePNGFile(t, imgPath)

	var draftSID string
	var draftAttachName string
	h := &Host{
		MediaDir: func() string { return dir },
		ApplyComposerDraft: func(sid, _ string, _ bool, attachPaths []string) {
			draftSID = sid
			if len(attachPaths) > 0 {
				draftAttachName = filepath.Base(attachPaths[0])
			}
		},
	}
	Open(h, imgPath, true, "sess-right")
	sess := Active(h)
	added := sess.Doc.AddItem(eng.Item{Kind: eng.ToolText, Text: "标注文字", TextWidth: 120, Start: eng.Point{X: 10, Y: 10}})
	sess.Doc.SelectedID = added.ID

	tester := ui.NewTester(func() {
		BuildOverlay(h)
	}, 900, 640)
	tester.Frame()

	// 1. 聚焦文字输入框（编字态）：Cmd+Z 必须放行给输入框，不得触发 Doc.Undo() 误删整个文字框。
	sess.Canvas.SyncTextSelection(sess.Doc)
	sess.Canvas.FocusText()
	tester.Frame()
	tester.Key(ui.Cmd, ui.KeyZ)
	tester.Frame()
	if len(sess.Doc.Items) != 1 {
		t.Fatalf("编字态按 Cmd+Z 不得撤销删除画布文字框，items=%d", len(sess.Doc.Items))
	}

	// 2. 非聚焦输入框态选中文字框：按 Delete 应删除该文字框并清理 EditingTextID。
	sess.Canvas.BlurText()
	tester.ClickAt(ui.Point{X: 4, Y: 4})
	tester.Frame()
	tester.Key(0, ui.KeyDelete)
	tester.Frame()
	if len(sess.Doc.Items) != 0 || sess.Canvas.EditingTextID != 0 {
		t.Fatalf("选中文字框且未聚焦输入框时按 Delete 应删除文字框：items=%d editing=%d", len(sess.Doc.Items), sess.Canvas.EditingTextID)
	}

	// 3. 提交回填应走 Host.ApplyComposerDraft 并携带目标分屏会话 ID 与「标注图.png」。
	if err := CommitInsertToComposer(h, locales.In("zh-Hans")); err != nil {
		t.Fatalf("CommitInsertToComposer failed: %v", err)
	}
	if draftSID != "sess-right" || draftAttachName != "标注图.png" {
		t.Fatalf("应走 ApplyComposerDraft 同步目标会话附件：sid=%q name=%q", draftSID, draftAttachName)
	}
}

func TestOpenWithCallbackDeliversPNGWithoutTouchingComposer(t *testing.T) {
	dir := t.TempDir()
	imgPath := filepath.Join(dir, "gallery.png")
	writeSamplePNGFile(t, imgPath)
	before, err := os.ReadFile(imgPath)
	if err != nil {
		t.Fatalf("read sample png: %v", err)
	}

	var gotPNG []byte
	callbackCalls := 0
	draftCalls := 0
	fallbackCalls := 0
	var toasts []ui.Toast
	h := &Host{
		MediaDir: func() string { return dir },
		ApplyComposerDraft: func(string, string, bool, []string) {
			draftCalls++
		},
		AttachFallbackPNG: func(string, string, []byte) error {
			fallbackCalls++
			return nil
		},
		PushToast: func(toast ui.Toast) {
			toasts = append(toasts, toast)
		},
	}

	OpenWithCallback(h, imgPath, "sess-1", func(raw []byte) {
		callbackCalls++
		gotPNG = append([]byte(nil), raw...)
	})
	if !HasOpen(h) {
		t.Fatal("expected annotate modal open")
	}
	sess := Active(h)
	sess.Doc.AddItem(eng.Item{Kind: eng.ToolRect, Color: eng.PresetColors[0], StrokeWidth: 4, Start: eng.Point{X: 4, Y: 4}, End: eng.Point{X: 40, Y: 30}})

	m := locales.In("zh-Hans")
	tester := ui.NewTester(func() {
		BuildOverlay(h)
	}, 900, 640)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	if err := tester.Click(m.AnnotateDoneInsert()); err != nil {
		t.Fatalf("click primary insert button: %v", err)
	}
	tester.Frame()

	if callbackCalls != 1 || len(gotPNG) == 0 {
		t.Fatalf("expected OnAttach callback once with PNG bytes, calls=%d len=%d", callbackCalls, len(gotPNG))
	}
	decoded, err := png.Decode(bytes.NewReader(gotPNG))
	if err != nil {
		t.Fatalf("OnAttach payload must be valid PNG: %v", err)
	}
	if decoded.Bounds().Dx() != 64 || decoded.Bounds().Dy() != 48 {
		t.Fatalf("unexpected PNG bounds: %v", decoded.Bounds())
	}
	if bytes.Equal(before, gotPNG) {
		t.Fatal("expected exported PNG to include annotation marks")
	}
	if HasOpen(h) {
		t.Fatal("expected annotate modal closed after callback commit")
	}
	if draftCalls != 0 || fallbackCalls != 0 {
		t.Fatalf("expected composer attachments untouched, draftCalls=%d fallbackCalls=%d", draftCalls, fallbackCalls)
	}
	if len(toasts) != 0 {
		t.Fatalf("expected no composer-insert toast pushed, got %+v", toasts)
	}
}

func TestAnnotateShortcutsUnmountedWhileTextFocused(t *testing.T) {
	dir := t.TempDir()
	imgPath := filepath.Join(dir, "sample.png")
	writeSamplePNGFileSized(t, imgPath, 240, 160)

	h := &Host{MediaDir: func() string { return dir }}
	Open(h, imgPath, true, "sess-1")
	sess := Active(h)

	palSig := ui.NewSignal(theme.Compute(false, s.RGB(59, 130, 246), 0.6))
	tester := ui.NewTester(func() {
		theme.Bind(palSig)
		BuildOverlay(h)
	}, 900, 640)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	// 1. 挂载后新增并聚焦文字输入框（编字态）：按 Backspace 必须送入输入框删掉末尾字符而非被全局 Shortcut 吞掉或删掉整个文字框。
	added := sess.Doc.AddItem(eng.Item{
		Kind:      eng.ToolText,
		Text:      "abc",
		TextWidth: 24,
		Start:     eng.Point{X: 12, Y: 12},
	})
	sess.Doc.SelectedID = added.ID
	sess.Canvas.SyncTextSelection(sess.Doc)
	sess.Canvas.FocusText()
	tester.Frame()
	tester.Frame()

	origX := sess.Doc.FindItem(added.ID).Start.X
	tester.Key(0, ui.KeyBackspace)
	tester.Frame()
	if len(sess.Doc.Items) != 1 {
		t.Fatalf("编字态按 Backspace 不得删除画布文字框，items=%d", len(sess.Doc.Items))
	}
	if sess.Canvas.TextDraft != "ab" {
		t.Fatalf("编字态按 Backspace 应正常删字（不得被全局快捷键吞掉），got TextDraft=%q want=%q", sess.Canvas.TextDraft, "ab")
	}

	// 编字态按左方向键不得微调图形坐标。
	tester.Key(0, ui.KeyLeft)
	tester.Frame()
	if gotX := sess.Doc.FindItem(added.ID).Start.X; gotX != origX {
		t.Fatalf("编字态按方向键不得触发图形微调：origX=%.1f gotX=%.1f", origX, gotX)
	}

	// 2. 按 Esc 仅退出文字编辑态，不关闭标注模态窗；随后方向键微调与 Backspace 删除恢复生效。
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if !HasOpen(h) || sess.Canvas.TextFocused() {
		t.Fatalf("编字态按 Esc 应仅失焦文字框并保持标注打开：open=%v focused=%v", HasOpen(h), sess.Canvas.TextFocused())
	}
	tester.Key(0, ui.KeyRight)
	tester.Frame()
	if gotX := sess.Doc.FindItem(added.ID).Start.X; gotX <= origX {
		t.Fatalf("退焦后方向键应恢复微调选中图形：origX=%.1f gotX=%.1f", origX, gotX)
	}

	// 3. 切换语言与主题时标题与按钮实时更新且零响应式违规。
	palSig.Set(theme.Compute(true, s.RGB(59, 130, 246), 0.6))
	tester.SetLocale("en")
	tester.Frame()
	if !tester.HasText(locales.In("en").AnnotateTitle()) {
		t.Fatalf("切换英文后批注标题应更新为 %q，texts=%q", locales.In("en").AnnotateTitle(), tester.Texts())
	}

	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("Untracked=%v", u)
	}
	if st := tester.StaticEffects(); len(st) > 0 {
		t.Fatalf("StaticEffects=%v", st)
	}
	if ow := tester.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("OwnedWrites=%v", ow)
	}
}
