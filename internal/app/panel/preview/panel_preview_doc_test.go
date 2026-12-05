package preview

import (
	"archive/zip"
	"bytes"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/ui/tokens/theme"
)

func buildMinimalXLSXForPreview(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	entries := map[string]string{
		"xl/workbook.xml":            `<?xml version="1.0"?><workbook xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="预算" sheetId="1" r:id="rId1"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<?xml version="1.0"?><Relationships><Relationship Id="rId1" Target="worksheets/sheet1.xml"/></Relationships>`,
		"xl/sharedStrings.xml":       `<?xml version="1.0"?><sst><si><t>项目名</t></si></sst>`,
		"xl/worksheets/sheet1.xml":   `<?xml version="1.0"?><worksheet><sheetData><row r="1"><c r="A1" t="s"><v>0</v></c><c r="B1"><v>2048</v></c></row></sheetData></worksheet>`,
	}
	for k, v := range entries {
		w, err := zw.Create(k)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(v)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestOpenMemoryDocumentPreviewAndRenderDocGrid(t *testing.T) {
	a := &state.App{}
	raw := buildMinimalXLSXForPreview(t)

	if err := OpenMemoryDocumentPreview(a, nil, "sess-1", "doc-abc", "budget.xlsx", raw); err != nil {
		t.Fatalf("OpenMemoryDocumentPreview failed: %v", err)
	}
	if !a.PanelOpen || len(a.PanelTabs) != 1 {
		t.Fatalf("expected 1 open preview tab, open=%v count=%d", a.PanelOpen, len(a.PanelTabs))
	}
	tab := a.PanelTabs[0]
	if tab.Preview == nil || tab.Preview.Mode != state.PreviewDocument {
		t.Fatalf("expected PreviewDocument mode, got %+v", tab.Preview)
	}

	// 同 docID 再次打开应复用既有标签，不重复创建。
	if err := OpenMemoryDocumentPreview(a, nil, "sess-1", "doc-abc", "budget.xlsx", raw); err != nil {
		t.Fatalf("reopen memory doc failed: %v", err)
	}
	if len(a.PanelTabs) != 1 {
		t.Fatalf("expected tab reuse, got %d tabs", len(a.PanelTabs))
	}

	// 无头渲染整个预览面板，验证 docgrid 渲染出工作表名、单元格内容与只读内存文档标识。
	p := theme.Compute(false, ui.Hex("#339cff"), 0.5)
	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		ui.Column(c).Fill().Children(func() {
			BuildPreviewPane(a, c, tab, p)
		})
	}, 640, 400)
	tester.Frame()

	for _, want := range []string{"budget.xlsx", "预算", "项目名", "2048"} {
		if !tester.HasText(want) {
			t.Fatalf("preview pane missing %q, texts=%q", want, tester.Texts())
		}
	}
}

func TestHandleDocWebViewNavigateSecurityPolicy(t *testing.T) {
	var opened []string
	openFn := func(raw string) error {
		opened = append(opened, raw)
		return nil
	}

	// 1. about:blank 允许初始加载，不阻止也不触发外部打开
	evBlank := &mygo.NavigateEvent{URL: "about:blank", UserInitiated: false}
	handleDocWebViewNavigate(evBlank, openFn)
	if evBlank.DefaultPrevented() || len(opened) != 0 {
		t.Fatalf("about:blank should pass through, prevented=%v opened=%v", evBlank.DefaultPrevented(), opened)
	}

	// 2. 非用户触发的自动跳转必须拦截且绝不打开外链
	evAuto := &mygo.NavigateEvent{URL: "https://example.com/auto", UserInitiated: false}
	handleDocWebViewNavigate(evAuto, openFn)
	if !evAuto.DefaultPrevented() || len(opened) != 0 {
		t.Fatalf("non-user navigation must be blocked without opening, prevented=%v opened=%v", evAuto.DefaultPrevented(), opened)
	}

	// 3. 危险协议即使由用户点击也必须拦截且不打开
	evDanger := &mygo.NavigateEvent{URL: "file:///etc/passwd", UserInitiated: true}
	handleDocWebViewNavigate(evDanger, openFn)
	if !evDanger.DefaultPrevented() || len(opened) != 0 {
		t.Fatalf("file:// scheme must be blocked, prevented=%v opened=%v", evDanger.DefaultPrevented(), opened)
	}

	// 4. 用户主动点击 https:// 应阻止 WebView 内部导航并交给 Bus.OpenURL
	evUser := &mygo.NavigateEvent{URL: "https://plume.dev/docs", UserInitiated: true}
	handleDocWebViewNavigate(evUser, openFn)
	if !evUser.DefaultPrevented() || len(opened) != 1 || opened[0] != "https://plume.dev/docs" {
		t.Fatalf("user https click should prevent nav and route to OpenURL, prevented=%v opened=%v", evUser.DefaultPrevented(), opened)
	}
}
