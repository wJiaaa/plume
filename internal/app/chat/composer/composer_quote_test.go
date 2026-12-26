package composer

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/ui/tokens/theme"
)

func saveComposerSnapshotPNG(t *testing.T, dir, name string, tt *ui.Tester) {
	t.Helper()
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

func TestComposerInlineQuoteChipsFlowUndoAndPreviewAnchor(t *testing.T) {
	sv := &state.SessionView{Id: "s-quote"}
	a := &state.App{
		CurrentID: "s-quote",
		Views:     map[string]*state.SessionView{"s-quote": sv},
	}
	v := newView(a, nil)
	cp := a.EnsurePanes().Primary
	cp.SessionID = "s-quote"
	dark := true
	snapDir := os.Getenv("PLUME_QUOTE_SNAPSHOT_DIR")

	tt := ui.NewTester(func() {
		p := theme.Compute(dark, theme.AccentBlue, 0.5)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Justify(s.End)).Children(func() {
			v.buildComposerFor(PersistentOptions{}, cp)
		})
	}, 760, 260)
	settle := func() {
		for range 3 {
			tt.Frame()
		}
	}
	settle()

	// 1. 聚焦输入框并键入“测试”。
	inRect, ok := tt.Find("消息")
	if !ok {
		t.Fatalf("未找到输入框元素，texts=%q", tt.Texts())
	}
	tt.ClickAt(inRect.Center())
	tt.Frame()
	for _, r := range "测试" {
		tt.Type(string(r))
	}
	settle()

	// 2. 模拟划词引用第 1 段，校验自动在光标处落位行内引文芯片且无顶部独立引用条。
	a.Composer.NextQuoteID++
	a.Composer.Quotes = append(a.Composer.Quotes, state.DraftQuote{
		Id:            "q-1",
		Text:          "临时副本中还原这两处后，阶段 1 静态门禁已全部通过，目前正在跑阶段 2 双模块全量无头单测与 Windows 交叉编译，等跑完后查看完整结果。",
		From:          "assistant",
		PendingInsert: true,
	})
	a.Composer.ComposerSignals().BumpDraft()
	settle()

	if a.Composer.Input != "测试 【quote:q-1】" {
		t.Fatalf("第 1 条引用落位后的草稿异常：%q", a.Composer.Input)
	}
	if _, foundOld := tt.Find("查看引用：临时副本中还原这两处后，阶段 1 静态门禁已全部通过，目前正在跑阶段 2 双模块全量无头单测与 Windows 交叉编译，等跑完后查看完整结果。"); foundOld {
		t.Fatal("不应再渲染旧版顶部独立引用条")
	}
	r1 := a.Composer.ComposerField.ChipRect(pane.QuoteChipID("q-1"))
	if r1.W <= 0 || r1.H <= 0 {
		t.Fatalf("第 1 枚行内引文芯片应有合法绘制矩形：%+v", r1)
	}
	saveComposerSnapshotPNG(t, snapDir, "quote-01-dark-single.png", tt)

	// 3. 在第 1 条引用后直接输入“测试完全”，再追加第 2 条引用，还原参考视频的双引文混排效果。
	for _, r := range "测试完全" {
		tt.Type(string(r))
	}
	settle()
	a.Composer.NextQuoteID++
	a.Composer.Quotes = append(a.Composer.Quotes, state.DraftQuote{
		Id:            "q-2",
		Text:          "在干净的临时 worktree 中跑 make check 拦住了一个严重的编译问题：HEAD (2c8b6ab3) 在 internal/app/shell/view.go:180",
		From:          "assistant",
		PendingInsert: true,
	})
	a.Composer.ComposerSignals().BumpDraft()
	settle()

	if a.Composer.Input != "测试 【quote:q-1】测试完全 【quote:q-2】" {
		t.Fatalf("双引文混排草稿异常：%q", a.Composer.Input)
	}
	r1 = a.Composer.ComposerField.ChipRect(pane.QuoteChipID("q-1"))
	r2 := a.Composer.ComposerField.ChipRect(pane.QuoteChipID("q-2"))
	if r2.W <= 0 || r2.H <= 0 {
		t.Fatalf("第 2 枚行内引文芯片应有合法绘制矩形：%+v", r2)
	}
	saveComposerSnapshotPNG(t, snapDir, "quote-02-dark-double.png", tt)

	// 独立浅色测试器导出浅色主题双引文真渲染图（避免跨主题过渡残影）。
	lightTT := ui.NewTester(func() {
		p := theme.Compute(false, theme.AccentBlue, 0.5)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Justify(s.End)).Children(func() {
			v.buildComposerFor(PersistentOptions{}, cp)
		})
	}, 760, 260)
	for range 3 {
		lightTT.Frame()
	}
	saveComposerSnapshotPNG(t, snapDir, "quote-03-light-double.png", lightTT)
	assertCleanReactive(t, lightTT)

	// 4. 点击第 1 枚行内引文芯片应打开预览状态并记录芯片锚点矩形。
	settle()
	r1 = a.Composer.ComposerField.ChipRect(pane.QuoteChipID("q-1"))
	tt.ClickAt(ui.Point{X: r1.X + r1.W/2, Y: r1.Y + r1.H/2})
	settle()
	if a.Composer.QuotePreviewID != "q-1" || a.Composer.QuoteChips.AnchorRect.W <= 0 {
		t.Fatalf("点击行内引文芯片应激活预览态并记录锚点矩形：id=%q rect=%+v", a.Composer.QuotePreviewID, a.Composer.QuoteChips.AnchorRect)
	}
	saveComposerSnapshotPNG(t, snapDir, "quote-04-dark-active.png", tt)
	// 超过双击窗口后再次点击同一芯片，应关闭预览态。
	tt.Advance(600 * time.Millisecond)
	tt.ClickAt(ui.Point{X: r1.X + r1.W/2, Y: r1.Y + r1.H/2})
	settle()
	if a.Composer.QuotePreviewID != "" {
		t.Fatalf("再次点击应关闭预览态，实际 %q", a.Composer.QuotePreviewID)
	}

	// 5. 光标移至末尾，单次 Backspace 整枚删除第 2 条引用，Cmd+Z 从暂存池无损还原。
	a.Composer.ComposerField.SetCaretEnd()
	settle()
	tt.Key(0, ui.KeyBackspace)
	settle()
	if len(a.Composer.Quotes) != 1 || a.Composer.Quotes[0].Id != "q-1" || strings.Contains(a.Composer.Input, "quote:q-2") {
		t.Fatalf("退格应原子删除第 2 条引用：quotes=%+v input=%q", a.Composer.Quotes, a.Composer.Input)
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	settle()
	if len(a.Composer.Quotes) != 2 || a.Composer.Quotes[1].Id != "q-2" {
		t.Fatalf("Cmd+Z 应完整恢复被删引文：quotes=%+v input=%q", a.Composer.Quotes, a.Composer.Input)
	}

	// 6. 外部移除第 1 条引用（如预览弹窗移除按钮或 RemoveQuote），下一帧自动清理文档孤立芯片并收敛空格。
	a.Composer.RemoveQuoteByID("q-1")
	a.Composer.ComposerSignals().BumpDraft()
	settle()
	if len(a.Composer.Quotes) != 1 || strings.Contains(a.Composer.Input, "quote:q-1") || !strings.Contains(a.Composer.Input, "quote:q-2") {
		t.Fatalf("外部移除引文后应自动清理文档中对应芯片：quotes=%+v input=%q", a.Composer.Quotes, a.Composer.Input)
	}
	assertCleanReactive(t, tt)

	// 7. 窄栏（360px 侧边子会话宽度）下芯片宽度自动钳制不溢出。
	narrow := ui.NewTester(func() {
		p := kit.PlumePalette(true, theme.AccentBlue, 0.5)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Justify(s.End)).Children(func() {
			v.buildComposerFor(PersistentOptions{}, cp)
		})
	}, 360, 220)
	for range 3 {
		narrow.Frame()
	}
	nr := a.Composer.ComposerField.ChipRect(pane.QuoteChipID("q-2"))
	if nr.W <= 0 || nr.X+nr.W > 356 {
		t.Fatalf("窄栏下行内引文芯片不应溢出输入框边界：rect=%+v", nr)
	}
	saveComposerSnapshotPNG(t, snapDir, "quote-05-dark-narrow.png", narrow)
	assertCleanReactive(t, narrow)
}
