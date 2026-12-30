package overlays

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
	"plume/internal/ui/tokens/theme"
)

type stubWorkspaceNav struct {
	openFile func(string)
}

func (s stubWorkspaceNav) OpenFilePreview(p string) {
	if s.openFile != nil {
		s.openFile(p)
	}
}

func (stubWorkspaceNav) OpenPlanPanel(string, string, string, string, string) {}
func (stubWorkspaceNav) OpenURL(string, string, bool) error                   { return nil }

func TestQuotePreviewPopoverAnchorsToInlineChipRectAndRemoves(t *testing.T) {
	a := &state.App{}
	a.Composer.Quotes = []pane.DraftQuote{
		{Id: "q-1", Text: "第一段被引用的长内容\n第二行补充细节", From: "assistant"},
	}
	a.Composer.QuotePreviewID = "q-1"
	anchor := ui.Rect{X: 120, Y: 240, W: 220, H: 20}
	a.Composer.QuoteChips.AnchorRect = anchor

	p := theme.Compute(true, theme.AccentBlue, 0.5)
	v := newView(a, nil)
	ps := a.MainWindow().EnsurePane(a.ActivePane())
	tt := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
			v.buildQuotePreviewPopoverFor(a.MainWindow(), ps)
		})
	}, 640, 360)
	tt.SetLocale("zh-Hans")
	for range 3 {
		tt.Frame()
	}
	assertReactiveClean(t, tt)

	if !tt.HasText("第二行补充细节") {
		t.Fatalf("引文预览弹窗应展示完整引文：texts=%q", tt.Texts())
	}
	if tt.HasText("助手消息") || tt.HasText("移除") {
		t.Fatalf("引文预览弹窗不应再显示底部来源文字或移除文字：texts=%q", tt.Texts())
	}
	popR, ok := tt.Find("对话引用")
	if !ok || popR.Y+popR.H > anchor.Y {
		t.Fatalf("引文预览弹窗应锚定在行内芯片矩形上方：anchor=%+v pop=%+v ok=%v", anchor, popR, ok)
	}
	rmR, okRm := tt.Find("删除这条引用")
	if !okRm || rmR.X < popR.X+popR.W-40 || rmR.Y > popR.Y+16 {
		t.Fatalf("移除图标钮应位于预览弹窗右上角：pop=%+v rm=%+v ok=%v", popR, rmR, okRm)
	}
	if dir := os.Getenv("PLUME_QUOTE_SNAPSHOT_DIR"); dir != "" {
		_ = os.MkdirAll(dir, 0o755)
		if f, err := os.Create(filepath.Join(dir, "quote-06-dark-preview-popover.png")); err == nil {
			_ = png.Encode(f, tt.Image())
			_ = f.Close()
		}
	}

	// 单行短引文截图校验：确认右上角 × 与首行文字垂直对齐。
	aSingle := &state.App{}
	aSingle.Composer.Quotes = []pane.DraftQuote{{Id: "q-s", Text: "工具执行与沙箱隔离、上下文压缩的", From: "assistant"}}
	aSingle.Composer.QuotePreviewID = "q-s"
	aSingle.Composer.QuoteChips.AnchorRect = anchor
	vSingle := newView(aSingle, nil)
	psSingle := aSingle.MainWindow().EnsurePane(aSingle.ActivePane())
	ttSingle := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
			vSingle.buildQuotePreviewPopoverFor(aSingle.MainWindow(), psSingle)
		})
	}, 640, 260)
	ttSingle.SetLocale("zh-Hans")
	for range 3 {
		ttSingle.Frame()
	}
	assertReactiveClean(t, ttSingle)
	if dir := os.Getenv("PLUME_QUOTE_SNAPSHOT_DIR"); dir != "" {
		if f, err := os.Create(filepath.Join(dir, "quote-07-dark-preview-single.png")); err == nil {
			_ = png.Encode(f, ttSingle.Image())
			_ = f.Close()
		}
	}

	// 点击弹窗内移除按钮应删掉引用并关闭预览态，且支持后续清理孤立芯片。
	if err := tt.Click("删除这条引用"); err != nil {
		t.Fatalf("点击预览弹窗内移除按钮失败：%v", err)
	}
	tt.Frame()
	assertReactiveClean(t, tt)
	if len(a.Composer.Quotes) != 0 || a.Composer.QuotePreviewID != "" {
		t.Fatalf("点击移除应删掉引文并关闭预览：quotes=%+v preview=%q", a.Composer.Quotes, a.Composer.QuotePreviewID)
	}
	if _, stashed := a.Composer.QuoteChips.Detached["q-1"]; !stashed {
		t.Fatal("移除后的引文应暂存至撤销池以备 Cmd+Z 恢复")
	}
}

func TestQuotePreviewPopoverShowsFileSourceAndOpensPreview(t *testing.T) {
	a := &state.App{}
	a.Composer.Quotes = []pane.DraftQuote{{
		Id:          "q-file",
		Text:        "return entropy(labels)",
		From:        "file",
		SourcePath:  "/ws/pkg/tree.go",
		SourceLabel: "pkg/tree.go",
		StartLine:   18,
		EndLine:     22,
	}}
	a.Composer.QuotePreviewID = "q-file"
	a.Composer.QuoteChips.AnchorRect = ui.Rect{X: 120, Y: 240, W: 220, H: 20}

	openedPath := ""
	h := &Host{
		Deps: Deps{
			OverlayCoreHost: OverlayCoreHost{
				WorkspaceNav: stubWorkspaceNav{openFile: func(path string) { openedPath = path }},
			},
		},
	}
	p := theme.Compute(true, theme.AccentBlue, 0.5)
	v := newView(a, h)
	ps := a.MainWindow().EnsurePane(a.ActivePane())
	tt := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
			v.buildQuotePreviewPopoverFor(a.MainWindow(), ps)
		})
	}, 640, 360)
	tt.SetLocale("zh-Hans")
	for range 3 {
		tt.Frame()
	}
	assertReactiveClean(t, tt)

	if !tt.HasText("pkg/tree.go:18-22") || !tt.HasText("return entropy(labels)") {
		t.Fatalf("文件引文预览弹窗应展示来源路径与引文正文：texts=%q", tt.Texts())
	}
	if err := tt.Click("pkg/tree.go:18-22"); err != nil {
		t.Fatalf("点击文件来源标失败：%v", err)
	}
	tt.Frame()
	if openedPath != "/ws/pkg/tree.go" || a.Composer.QuotePreviewID != "" {
		t.Fatalf("点击文件来源应打开文件预览并关闭弹层：opened=%q preview=%q", openedPath, a.Composer.QuotePreviewID)
	}
	assertReactiveClean(t, tt)
}
