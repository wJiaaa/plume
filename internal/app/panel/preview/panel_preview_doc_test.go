// panel_preview_doc_test.go 验证办公文档与 PDF 预览、WebView 安全导航、代码跳行高亮/滚动保持与 Leaf.Dispose 清理。
package preview

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/session"
	"plume/internal/infra/doctext/documents"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/codetheme"
	"plume/internal/ui/tokens/theme"
)

func buildMinimalXLSXForPreview(t *testing.T) []byte {
	t.Helper()
	return buildCustomXLSXForPreview(t, "预算", "项目名", "2048")
}

func buildCustomXLSXForPreview(t *testing.T, sheetName, headerText, numText string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	entries := map[string]string{
		"xl/workbook.xml":            `<?xml version="1.0"?><workbook xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="` + sheetName + `" sheetId="1" r:id="rId1"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<?xml version="1.0"?><Relationships><Relationship Id="rId1" Target="worksheets/sheet1.xml"/></Relationships>`,
		"xl/sharedStrings.xml":       `<?xml version="1.0"?><sst><si><t>` + headerText + `</t></si></sst>`,
		"xl/worksheets/sheet1.xml":   `<?xml version="1.0"?><worksheet><sheetData><row r="1"><c r="A1" t="s"><v>0</v></c><c r="B1"><v>` + numText + `</v></c></row></sheetData></worksheet>`,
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

func bindPreviewTestOpeners(a *state.App, h *Host) *Host {
	nextID := 0
	keys := map[string]statewf.PanelTabRef{}
	allocID := func(used func(int) bool) int {
		for {
			nextID++
			if !used(nextID) {
				return nextID
			}
		}
	}
	h.OpenPreviewTab = func(filePath string, init func(ref statewf.PanelTabRef, created bool) error) (statewf.PanelTabRef, bool) {
		clean := filepath.Clean(strings.TrimSpace(filePath))
		key := "preview:" + clean
		if existing, ok := keys[key]; ok && h.tabState(existing.ID) != nil {
			if init != nil {
				if err := init(existing, false); err != nil {
					return statewf.PanelTabRef{}, false
				}
			}
			return existing, true
		}
		id := allocID(func(cand int) bool { return h.tabState(cand) != nil })
		ref := statewf.PanelTabRef{
			ID:    id,
			Kind:  string(statewf.PanelPreview),
			Key:   key,
			Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: a.PanelSessionID()},
		}
		if init != nil {
			if err := init(ref, true); err != nil {
				return statewf.PanelTabRef{}, false
			}
		}
		keys[key] = ref
		return ref, true
	}
	h.OpenMemoryDocTab = func(sessionID, docID string, init func(ref statewf.PanelTabRef, created, active, poppedOut bool) error) (statewf.PanelTabRef, bool) {
		sid := strings.TrimSpace(sessionID)
		curSID := a.PanelSessionID()
		if sid == "" {
			sid = curSID
		}
		active := sid == "" || curSID == "" || sid == curSID
		key := sid + "\x00memory:" + strings.TrimSpace(docID)
		if existing, ok := keys[key]; ok && h.tabState(existing.ID) != nil {
			if init != nil {
				if err := init(existing, false, active, false); err != nil {
					return statewf.PanelTabRef{}, false
				}
			}
			return existing, active
		}
		id := allocID(func(cand int) bool { return h.tabState(cand) != nil })
		ref := statewf.PanelTabRef{
			ID:    id,
			Kind:  string(statewf.PanelPreview),
			Key:   "memory:" + strings.TrimSpace(docID),
			Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: sid},
		}
		if init != nil {
			if err := init(ref, true, active, false); err != nil {
				return statewf.PanelTabRef{}, false
			}
		}
		keys[key] = ref
		return ref, active
	}
	h.OpenReviewTab = func(init func(ref statewf.PanelTabRef, created bool) error) (statewf.PanelTabRef, bool) {
		key := "review"
		if existing, ok := keys[key]; ok && h.reviewState(existing.ID) != nil {
			if init != nil {
				if err := init(existing, false); err != nil {
					return statewf.PanelTabRef{}, false
				}
			}
			return existing, true
		}
		id := allocID(func(cand int) bool { return h.reviewState(cand) != nil })
		ref := statewf.PanelTabRef{
			ID:    id,
			Kind:  string(statewf.PanelReview),
			Key:   key,
			Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: a.PanelSessionID()},
		}
		if init != nil {
			if err := init(ref, true); err != nil {
				return statewf.PanelTabRef{}, false
			}
		}
		keys[key] = ref
		return ref, true
	}
	return h
}

func TestOpenMemoryDocumentPreviewAndRenderDocGrid(t *testing.T) {
	a := &state.App{}
	h := bindPreviewTestOpeners(a, &Host{})
	raw := buildMinimalXLSXForPreview(t)

	if err := OpenMemoryDocumentPreview(a, h, "sess-1", "doc-abc", "budget.xlsx", raw); err != nil {
		t.Fatalf("OpenMemoryDocumentPreview failed: %v", err)
	}
	ids := h.sortedTabIDs()
	if len(ids) != 1 {
		t.Fatalf("expected 1 open preview tab, count=%d", len(ids))
	}
	tabID := ids[0]
	st := h.tabState(tabID)
	if st == nil || st.Mode != ModeDocument || !st.Visible {
		t.Fatalf("expected visible ModeDocument state, got %+v", st)
	}

	// 同 docID 再次打开应复用既有标签，不重复创建。
	if err := OpenMemoryDocumentPreview(a, h, "sess-1", "doc-abc", "budget.xlsx", raw); err != nil {
		t.Fatalf("reopen memory doc failed: %v", err)
	}
	if len(h.tabs) != 1 {
		t.Fatalf("expected tab reuse, got %d tabs", len(h.tabs))
	}

	// 无头渲染整个预览面板，验证 docgrid 渲染出工作表名、单元格内容与只读内存文档标识。
	ref := statewf.PanelTabRef{ID: tabID, Kind: string(statewf.PanelPreview), Owner: st.Owner}
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildPreviewPane(a, h, ref)
		})
	}, 640, 400)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	for _, want := range []string{"budget.xlsx", "预算", "项目名", "2048"} {
		if !tester.HasText(want) {
			t.Fatalf("preview pane missing %q, texts=%q", want, tester.Texts())
		}
	}
	assertPreviewSignalHygiene(t, tester)
}

func assertPreviewSignalHygiene(t *testing.T, tester *ui.Tester) {
	t.Helper()
	if got := tester.Untracked(); len(got) > 0 {
		t.Fatalf("unexpected Untracked reads: %v", got)
	}
	if got := tester.OwnedWrites(); len(got) > 0 {
		t.Fatalf("unexpected OwnedWrites: %v", got)
	}
	if got := tester.StaticEffects(); len(got) > 0 {
		t.Fatalf("unexpected StaticEffects: %v", got)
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

	// 3. 危险协议与无 Host / Opaque 的畸形 http(s) URL 即使由用户点击也必须拦截且不打开
	for _, badURL := range []string{"file:///etc/passwd", "http:opaque-no-slashes", "https:///missing-host", "javascript:alert(1)"} {
		evDanger := &mygo.NavigateEvent{URL: badURL, UserInitiated: true}
		handleDocWebViewNavigate(evDanger, openFn)
		if !evDanger.DefaultPrevented() || len(opened) != 0 {
			t.Fatalf("%q must be blocked, prevented=%v opened=%v", badURL, evDanger.DefaultPrevented(), opened)
		}
	}

	// 4. 用户主动点击 https:// 应阻止 WebView 内部导航并交给 OpenURL
	evUser := &mygo.NavigateEvent{URL: "https://plume.dev/docs", UserInitiated: true}
	handleDocWebViewNavigate(evUser, openFn)
	if !evUser.DefaultPrevented() || len(opened) != 1 || opened[0] != "https://plume.dev/docs" {
		t.Fatalf("user https click should prevent nav and route to OpenURL, prevented=%v opened=%v", evUser.DefaultPrevented(), opened)
	}
}

func TestOpenMemoryDocumentPreviewSessionIsolationNoLeak(t *testing.T) {
	a := &state.App{CurrentID: "sess-active"}
	h := bindPreviewTestOpeners(a, &Host{})
	raw := buildMinimalXLSXForPreview(t)

	// 1. 后台会话 sess-bg 打开内存文档：不激活当前前台，归属 sess-bg 且 Visible=false。
	if err := OpenMemoryDocumentPreview(a, h, "sess-bg", "doc-shared", "bg.xlsx", raw); err != nil {
		t.Fatalf("bg OpenMemoryDocumentPreview failed: %v", err)
	}
	ids := h.sortedTabIDs()
	if len(ids) != 1 {
		t.Fatalf("expected 1 background tab, got %d", len(ids))
	}
	bgID := ids[0]
	bgSt := h.tabState(bgID)
	if bgSt == nil || bgSt.Visible || docMemorySessionID(bgSt) != "sess-bg" {
		t.Fatalf("后台会话内存文档应保持非激活且归属 sess-bg：st=%+v", bgSt)
	}

	// 同会话同 docID 再次打开应复用该会话内的既有标签
	if err := OpenMemoryDocumentPreview(a, h, "sess-bg", "doc-shared", "bg.xlsx", raw); err != nil {
		t.Fatalf("reopen bg doc failed: %v", err)
	}
	if len(h.tabs) != 1 {
		t.Fatalf("同会话同 docID 应复用标签，got=%d", len(h.tabs))
	}

	// 2. 当前激活会话 sess-active 打开同名 doc-shared，独立新建激活标签而不串扰 sess-bg。
	if err := OpenMemoryDocumentPreview(a, h, "sess-active", "doc-shared", "active.xlsx", raw); err != nil {
		t.Fatalf("active OpenMemoryDocumentPreview failed: %v", err)
	}
	ids = h.sortedTabIDs()
	if len(ids) != 2 {
		t.Fatalf("两个会话打开同 docID 应各自持有独立标签，got=%d", len(ids))
	}
	activeSt := h.tabState(ids[1])
	if activeSt == nil || !activeSt.Visible || activeSt.DocMemoryName != "active.xlsx" || docMemorySessionID(activeSt) != "sess-active" {
		t.Fatalf("当前会话应独立打开激活态 active.xlsx，got=%+v", activeSt)
	}
	if bgSt.DocMemoryName != "bg.xlsx" {
		t.Fatalf("sess-bg 的标签不应被覆盖，got=%q", bgSt.DocMemoryName)
	}
}

func TestLoadDiskDocumentPreviewZeroRaceWithCurrentID(t *testing.T) {
	dir := t.TempDir()
	xlsxPath := filepath.Join(dir, "sheet.xlsx")
	if err := os.WriteFile(xlsxPath, buildMinimalXLSXForPreview(t), 0o600); err != nil {
		t.Fatal(err)
	}
	uiQueue := make(chan func(), 16)
	a := &state.App{
		RT:        &state.Runtime{},
		CurrentID: "sess-doc-owner",
		Sessions:  []session.Summary{{ID: "sess-doc-owner", CWD: dir}},
	}
	a.RT.BindDispatch(func(fn func()) { uiQueue <- fn })
	h := &Host{}

	st := &TabState{
		Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-doc-owner"},
		Path:  xlsxPath,
	}
	h.setTabState(7, st)
	v := newView(a, h)
	v.loadFilePreview(st)

	// 加载飞行期间主线程切换 CurrentID，验证后台 loadDiskDocumentPreview 零 Data Race 且保留原所属会话。
	a.CurrentID = "sess-other"
	deadline := time.After(5 * time.Second)
	for st.Loading {
		select {
		case fn := <-uiQueue:
			fn()
		case <-deadline:
			t.Fatal("等待磁盘文档异步加载超时")
		}
	}
	if st.Mode != ModeDocument {
		t.Fatalf("磁盘 xlsx 应加载为 ModeDocument，got mode=%v err=%q", st.Mode, st.ErrText)
	}
	if gotSID := docMemorySessionID(st); gotSID != "sess-doc-owner" {
		t.Fatalf("异步加载应保留启动时捕获的所属会话 sess-doc-owner，got=%q", gotSID)
	}
}

func TestSameMemoryDocIDAcrossSessionsAndDisposeTabDocState(t *testing.T) {
	a := &state.App{CurrentID: "sess-a"}
	h := bindPreviewTestOpeners(a, &Host{})
	rawA := buildCustomXLSXForPreview(t, "表A", "甲会话指标", "101")
	rawB := buildCustomXLSXForPreview(t, "表B", "乙会话指标", "202")

	// 1. 会话 A 与会话 B 先后打开相同 docID（"doc-dup"），必须按会话隔离新建独立标签与 TabState.Doc。
	if err := OpenMemoryDocumentPreview(a, h, "sess-a", "doc-dup", "report-a.xlsx", rawA); err != nil {
		t.Fatalf("sess-a open failed: %v", err)
	}
	a.CurrentID = "sess-b"
	if err := OpenMemoryDocumentPreview(a, h, "sess-b", "doc-dup", "report-b.xlsx", rawB); err != nil {
		t.Fatalf("sess-b open failed: %v", err)
	}
	ids := h.sortedTabIDs()
	if len(ids) != 2 {
		t.Fatalf("不同会话打开相同内存文档 ID 应隔离为 2 个独立标签，got=%d", len(ids))
	}
	idA, idB := ids[0], ids[1]
	stA, stB := h.tabState(idA), h.tabState(idB)
	if idA == idB || docMemorySessionID(stA) != "sess-a" || docMemorySessionID(stB) != "sess-b" {
		t.Fatalf("tabID 或归属会话隔离异常：tabA=(%d,%q) tabB=(%d,%q)",
			idA, docMemorySessionID(stA), idB, docMemorySessionID(stB))
	}
	if stA.Doc == nil || stB.Doc == nil || stA.Doc == stB.Doc {
		t.Fatalf("不同标签应独立保存各自的 TabState.Doc：stA=%+v stB=%+v", stA.Doc, stB.Doc)
	}

	// 2. Leaf.Dispose 判空安全且精确回收目标 tabID，不影响另一会话标签的渲染数据。
	leaf := NewLeaf(a, h)
	leaf.Dispose(9999)
	leaf.Dispose(idA)
	if h.tabState(idA) != nil || stA.Doc != nil || stA.DocMemoryBytes != nil {
		t.Fatalf("Dispose(%d) 后应清理并移除 tabA：stA=%+v", idA, stA)
	}
	if h.tabState(idB) == nil || stB.Doc == nil || stB.Doc.Preview == nil {
		t.Fatal("Dispose(idA) 不应误删 tabB 的文档预览状态")
	}

	refB := statewf.PanelTabRef{ID: idB, Kind: string(statewf.PanelPreview), Owner: stB.Owner}
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildPreviewPane(a, h, refB)
		})
	}, 640, 400)
	tester.SetLocale("zh-Hans")
	tester.Frame()
	for _, want := range []string{"report-b.xlsx", "表B", "乙会话指标", "202"} {
		if !tester.HasText(want) {
			t.Fatalf("tabB 预览应完整保留乙会话表格内容 %q，texts=%q", want, tester.Texts())
		}
	}
	assertPreviewSignalHygiene(t, tester)
}

func TestPDFWebViewUntrustedOptionsAndNavigatePolicy(t *testing.T) {
	dir := t.TempDir()
	pdfPath := filepath.Join(dir, "spec doc.pdf")
	if err := os.WriteFile(pdfPath, []byte("%PDF-1.4\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. 验证 ensurePDFWebView 强制零落盘临时会话与 Untrusted，并按方案 A 显式保留不设 DevToolsDisabled（保全 PDF 内置 Ctrl+F）。
	var gotOpts mygo.WebViewOptions
	factoryCalled := false
	a := &state.App{CurrentID: "sess-pdf"}
	st := &TabState{
		Path: pdfPath,
		NewWebView: func(opts mygo.WebViewOptions) (*mygo.WebView, error) {
			factoryCalled = true
			gotOpts = opts
			return nil, errors.New("headless stub")
		},
	}
	newView(a, nil).ensurePDFWebView(st)
	if !factoryCalled || !gotOpts.Page.Untrusted || gotOpts.Page.Session == nil || !gotOpts.Page.Session.IsEphemeral() {
		t.Fatalf("ensurePDFWebView 必须传入 Untrusted=true 与 EphemeralSession，called=%v opts=%+v", factoryCalled, gotOpts)
	}
	if gotOpts.Page.DevTools == mygo.DevToolsDisabled {
		t.Fatalf("PDF WebView 必须按方案 A 豁免 DevToolsDisabled 以保全内置 Ctrl+F，got opts=%+v", gotOpts.Page)
	}

	// 2. 验证 handlePDFWebViewNavigate 导航白名单策略
	var opened []string
	openFn := func(raw string) error {
		opened = append(opened, raw)
		return nil
	}

	targetURL := (&url.URL{Scheme: "file", Path: filepath.ToSlash(pdfPath), Fragment: "page=2"}).String()
	evSelf := &mygo.NavigateEvent{URL: targetURL, UserInitiated: false}
	handlePDFWebViewNavigate(evSelf, pdfPath, openFn)
	if evSelf.DefaultPrevented() || len(opened) != 0 {
		t.Fatalf("目标本地 PDF 自身及页内锚点应放行，prevented=%v opened=%v", evSelf.DefaultPrevented(), opened)
	}

	localhostURL := (&url.URL{Scheme: "file", Host: "localhost", Path: filepath.ToSlash(pdfPath), Fragment: "page=3"}).String()
	evLocalhost := &mygo.NavigateEvent{URL: localhostURL, UserInitiated: false}
	handlePDFWebViewNavigate(evLocalhost, pdfPath, openFn)
	if evLocalhost.DefaultPrevented() || len(opened) != 0 {
		t.Fatalf("file://localhost 同路径应放行，prevented=%v opened=%v", evLocalhost.DefaultPrevented(), opened)
	}

	// [R2-L1-05] 带非空远端 Host 的 file:// URL（Windows SMB UNC 绕过）即使 Path 与本地 PDF 相同也必须拦截。
	remoteHostURL := (&url.URL{Scheme: "file", Host: "attacker-smb.example", Path: filepath.ToSlash(pdfPath)}).String()
	evRemoteFile := &mygo.NavigateEvent{URL: remoteHostURL, UserInitiated: true}
	handlePDFWebViewNavigate(evRemoteFile, pdfPath, openFn)
	if !evRemoteFile.DefaultPrevented() || len(opened) != 0 {
		t.Fatalf("带远端 Host 的 file://%s 必须被拦截且绝不打开，prevented=%v opened=%v", "attacker-smb.example", evRemoteFile.DefaultPrevented(), opened)
	}

	evOtherFile := &mygo.NavigateEvent{URL: "file:///etc/passwd", UserInitiated: true}
	handlePDFWebViewNavigate(evOtherFile, pdfPath, openFn)
	if !evOtherFile.DefaultPrevented() || len(opened) != 0 {
		t.Fatalf("非目标本地 file:// 路径必须被拦截，prevented=%v opened=%v", evOtherFile.DefaultPrevented(), opened)
	}

	evAutoExt := &mygo.NavigateEvent{URL: "https://attacker.example/phish", UserInitiated: false}
	handlePDFWebViewNavigate(evAutoExt, pdfPath, openFn)
	if !evAutoExt.DefaultPrevented() || len(opened) != 0 {
		t.Fatalf("非用户点击的外链跳转必须被拦截且不打开，prevented=%v opened=%v", evAutoExt.DefaultPrevented(), opened)
	}

	evUserHTTP := &mygo.NavigateEvent{URL: "https://plume.dev/spec", UserInitiated: true}
	handlePDFWebViewNavigate(evUserHTTP, pdfPath, openFn)
	if !evUserHTTP.DefaultPrevented() || len(opened) != 1 || opened[0] != "https://plume.dev/spec" {
		t.Fatalf("用户点击 https 链接应阻止内嵌跳转并交由 OpenURL，prevented=%v opened=%v", evUserHTTP.DefaultPrevented(), opened)
	}
}

func TestPreviewEditorRevealScrollAndPDFBitmapKey(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "sample.go")
	var b strings.Builder
	for i := 1; i <= 80; i++ {
		fmt.Fprintf(&b, "line_%02d := %d\n", i, i)
	}
	content := b.String()
	if err := os.WriteFile(filePath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	st := &TabState{
		Path:       filePath,
		RelPath:    "sample.go",
		Mode:       ModeCode,
		Text:       content,
		Buf:        buildPreviewEditorBuffer(filePath, content),
		RevealLine: 5,
	}
	a := &state.App{}
	h := &Host{
		Deps: Deps{
			PlumeEditorTheme: func(p theme.Palette, bg s.Color) *editor.Theme { return &editor.Theme{} },
		},
	}
	h.setTabState(11, st)
	ref := statewf.PanelTabRef{ID: 11, Kind: string(statewf.PanelPreview)}

	lightPal := theme.Compute(false, theme.AccentBlue, 0.5)
	darkPal := theme.Compute(true, theme.AccentBlue, 0.5)
	var palSig *ui.Signal[theme.Palette]

	tt := ui.NewTesterWith(func() {
		palSig = ui.NewSignal(lightPal)
		theme.Bind(palSig)
		ui.Current().Root().Style(s.Background(theme.ColorOf(palSig, func(cur theme.Palette) s.Color { return cur.Shell })))
		BuildPreviewPane(a, h, ref)
	}, 640, 480, ui.TesterOptions{ReduceMotion: false})
	tt.Frame()

	// 1. 跳行高亮应直接作用于活跃挂载的窗格独占 editor.State，不挂临时 GutterMarks，淡出清零前后正文横坐标零位移。
	ed := st.activeEditor()
	if ed == nil || len(ed.LineBackgrounds) != 1 || ed.LineBackgrounds[0].First != 4 {
		t.Fatalf("首帧应在活跃窗格编辑器上设置第 5 行（索引 4）高亮，ed=%v", ed)
	}
	if len(ed.GutterMarks) != 0 {
		t.Fatalf("跳行高亮不应挂载会改变 gutter 宽度的临时 GutterMarks，got=%+v", ed.GutterMarks)
	}
	initTextX := ed.TextX()
	initAlpha := ed.LineBackgrounds[0].Color.A
	if initAlpha <= 0 {
		t.Fatalf("初始跳行高亮 alpha 应大于 0，got=%v", initAlpha)
	}
	// 推进到淡出中途（1400ms 停留 + 180ms 淡出）：高亮透明度应明显衰减。
	tt.Advance(1580 * time.Millisecond)
	if len(ed.LineBackgrounds) != 1 || ed.LineBackgrounds[0].Color.A >= initAlpha {
		t.Fatalf("淡出中途编辑器高亮 alpha 应衰减：init=%v cur=%+v", initAlpha, ed.LineBackgrounds)
	}
	// 推进超过总时长（1400+360ms）：高亮应彻底清除且编辑器正文起点 TextX 保持零位移。
	tt.Advance(300 * time.Millisecond)
	if st.RevealLine != 0 || len(ed.LineBackgrounds) != 0 || len(ed.GutterMarks) != 0 {
		t.Fatalf("淡出结束后应清空 RevealLine 与 LineBackgrounds：line=%d bgs=%+v marks=%+v", st.RevealLine, ed.LineBackgrounds, ed.GutterMarks)
	}
	if gotTextX := ed.TextX(); gotTextX != initTextX {
		t.Fatalf("跳行高亮淡出结束后正文横坐标不应位移：before=%v after=%v", initTextX, gotTextX)
	}

	// 2. jumpEditorToLine 跳行选区直接作用于活跃挂载的窗格编辑器。
	jumpEditorToLine(ed, content, 20)
	if got := ed.SelectedText(); got != "line_20 := 20" {
		t.Fatalf("jumpEditorToLine(20) 应选中第 20 行内容，got=%q", got)
	}

	// 3. 刷新前 capturePreviewScroll 能从真实挂载的窗格编辑器捕获非零滚动位。
	ed.SetScrollY(240)
	tt.Frame()
	if ed.ScrollY() <= 0 {
		t.Fatalf("挂载后的窗格编辑器应保持非零 ScrollY，got=%v", ed.ScrollY())
	}
	capturePreviewScroll(st)
	if st.PendingScrollY <= 0 {
		t.Fatalf("capturePreviewScroll 应捕获活跃编辑器的非零滚动位，got=%v", st.PendingScrollY)
	}

	// 4. PDF 降级首页位图就绪后，previewBodyKey 因包含 hasBitmap 立刻从占位切换到位图渲染。
	st.Mode = ModePDF
	st.PdfWebViewFailed = true
	st.Bitmap = nil
	a.PanelSignals().BumpPreview()
	tt.Frame()
	keyBefore := previewBodyKey{
		mode: st.Mode, contentGen: st.ContentGen, showSource: st.ShowSource,
		pdfFailed: st.PdfWebViewFailed, hasBitmap: st.Bitmap != nil,
	}
	if keyBefore.hasBitmap {
		t.Fatal("位图未就绪前 hasBitmap 应为 false")
	}
	st.Bitmap = ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 32, 32)))
	st.ImgW, st.ImgH = 32, 32
	a.PanelSignals().BumpPreview()
	tt.Frame()
	keyAfter := previewBodyKey{
		mode: st.Mode, contentGen: st.ContentGen, showSource: st.ShowSource,
		pdfFailed: st.PdfWebViewFailed, hasBitmap: st.Bitmap != nil,
	}
	if !keyAfter.hasBitmap || keyAfter == keyBefore {
		t.Fatal("PDF 降级位图就绪后 previewBodyKey.hasBitmap 应变化触发位图重绘")
	}

	// 5. 切深色主题原地响应且零响应式诊断违规。
	palSig.Set(darkPal)
	tt.Frame()
	assertPreviewSignalHygiene(t, tt)
}

func TestPreviewCodeContextMenuAndStyle(t *testing.T) {
	shotDir := strings.TrimSpace(os.Getenv("PLUME_DUMP_PREVIEW_MENU_SHOTS"))
	dir := t.TempDir()
	filePath := filepath.Join(dir, "tracker.go")
	content := strings.Join([]string{
		"package tracker",
		"",
		"type turnTracker struct {",
		"\tsignals int",
		"}",
		"",
		"func (t *turnTracker) Count() int { return t.signals }",
		"",
		"func (t *turnTracker) MarkRow(key string, turn int) bool {",
		"\tif key == \"\" || turn <= 0 {",
		"\t\treturn false",
		"\t}",
		"\tt.signals += turn",
		"\treturn true",
		"}",
		"",
	}, "\n")
	if err := os.WriteFile(filePath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	buildTheme := func(p theme.Palette, bg s.Color) *editor.Theme {
		ct := codetheme.SyntaxColors(p, bg, codetheme.DefaultLightID, codetheme.DefaultDarkID)
		fg := ct.Text
		ct.LineNumber = fg.Alpha(0.42)
		ct.ActiveLineNumber = fg
		ct.ActiveLine = fg.Alpha(0.04)
		ct.ActiveLineGutter = fg.Alpha(0.05)
		ct.GutterBorder = fg.Alpha(0.08)
		ct.Selection = p.Accent.Alpha(0.22)
		ct.InactiveSelection = p.Accent.Alpha(0.14)
		ct.MatchingBracket = p.Accent.Alpha(0.28)
		ct.Match = p.Accent.Alpha(0.24)
		ct.CurrentMatch = p.Accent.Alpha(0.42)
		ct.Occurrence = p.Accent.Alpha(0.12)
		return ct
	}

	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		t.Run(mode, func(t *testing.T) {
			st := &TabState{
				Path:    filePath,
				RelPath: "internal/tracker/tracker.go",
				Mode:    ModeCode,
				Text:    content,
				Buf:     buildPreviewEditorBuffer(filePath, content),
				Wrap:    true,
			}
			a := &state.App{}
			h := &Host{Deps: Deps{PlumeEditorTheme: buildTheme}}
			h.setTabState(19, st)
			ref := statewf.PanelTabRef{ID: 19, Kind: string(statewf.PanelPreview)}

			pal := theme.Compute(dark, theme.AccentBlue, 0.5)
			tt := ui.NewTester(func() {
				palSig := ui.NewSignal(pal)
				theme.Bind(palSig)
				ui.Current().Root().Style(s.Background(theme.ColorOf(palSig, func(cur theme.Palette) s.Color { return cur.Shell })))
				BuildPreviewPane(a, h, ref)
			}, 560, 380)
			defer tt.Close()
			defer tt.SetLocale("")
			tt.SetDark(dark)
			tt.SetLocale("zh-Hans")
			tt.Frame()
			ed := st.activeEditor()
			if ed == nil {
				t.Fatalf("%s 预览挂载后应创建活跃 editor.State", mode)
			}
			ed.Select(18, 42)
			tt.Frame()

			tt.RightClickAt(ui.Point{X: 220, Y: 140})
			tt.Frame()
			tt.Frame()
			tt.Advance(220 * time.Millisecond)

			if tt.SystemMenu() != nil {
				t.Fatalf("%s 文件预览右键不应弹出系统原生菜单", mode)
			}
			var items []string
			for _, acc := range tt.AccessAll() {
				if acc.Role == ui.RoleMenuItem {
					items = append(items, acc.Name)
				}
			}
			for _, want := range []string{"复制", "全选", "查找", "复制相对路径", "在访达中显示", "用默认应用打开"} {
				if !slices.Contains(items, want) {
					t.Fatalf("%s 右键菜单缺少 %q，got=%v", mode, want, items)
				}
			}
			for _, forbid := range []string{"剪切", "粘贴", "选择", "折叠"} {
				if slices.Contains(items, forbid) {
					t.Fatalf("%s 右键菜单不应残留旧编辑器项 %q，got=%v", mode, forbid, items)
				}
			}

			if shotDir != "" {
				if err := os.MkdirAll(shotDir, 0o755); err != nil {
					t.Fatalf("mkdir %s: %v", shotDir, err)
				}
				f, err := os.Create(filepath.Join(shotDir, "preview_ctx_"+mode+".png"))
				if err != nil {
					t.Fatalf("create shot: %v", err)
				}
				if err := png.Encode(f, tt.Image()); err != nil {
					_ = f.Close()
					t.Fatalf("encode shot: %v", err)
				}
				_ = f.Close()
			}

			if err := tt.Click("复制相对路径"); err != nil {
				t.Fatalf("%s 点击「复制相对路径」失败：%v", mode, err)
			}
			tt.Frame()
			if got := tt.Clipboard(); got != st.RelPath {
				t.Fatalf("%s 复制相对路径后剪贴板应为 %q，got=%q", mode, st.RelPath, got)
			}
			assertPreviewSignalHygiene(t, tt)
		})
	}
}

func TestPreviewDualPaneSharedBufferIndependentScrollSelectionWrapAndJump(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "shared.go")
	var b strings.Builder
	b.WriteString("package shared\n")
	for i := 2; i <= 100; i++ {
		fmt.Fprintf(&b, "func fn%03d() int { return %d }\n", i, i)
	}
	content := b.String()
	if err := os.WriteFile(filePath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	st := &TabState{
		Path:    filePath,
		RelPath: "shared.go",
		Mode:    ModeCode,
		Text:    content,
		Buf:     buildPreviewEditorBuffer(filePath, content),
		Wrap:    true,
	}
	a := &state.App{}
	h := &Host{
		Deps: Deps{
			PlumeEditorTheme: func(p theme.Palette, bg s.Color) *editor.Theme {
				return &editor.Theme{Background: bg, Text: p.Ink}
			},
		},
	}
	h.setTabState(25, st)
	ref := statewf.PanelTabRef{ID: 25, Kind: string(statewf.PanelPreview)}
	palSig := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))

	ttA := ui.NewTesterWith(func() {
		theme.Bind(palSig)
		BuildPreviewPane(a, h, ref)
	}, 640, 420, ui.TesterOptions{ReduceMotion: true})
	defer ttA.Close()
	ttA.Frame()

	ttB := ui.NewTesterWith(func() {
		theme.Bind(palSig)
		BuildPreviewPane(a, h, ref)
	}, 640, 420, ui.TesterOptions{ReduceMotion: true})
	defer ttB.Close()
	ttB.Frame()

	if len(st.mountedEds) != 2 {
		t.Fatalf("双窗格并发挂载同一预览标签应各自持有独立 editor.State，got=%d", len(st.mountedEds))
	}
	edA, edB := st.mountedEds[0].ed, st.mountedEds[1].ed
	if edA == edB || edA.Buffer != st.Buf || edB.Buffer != st.Buf {
		t.Fatalf("双窗格应独占不同 editor.State 且共享同一 st.Buf：sameEd=%v sameBuf=(%v,%v)",
			edA == edB, edA.Buffer == st.Buf, edB.Buffer == st.Buf)
	}

	// 1. 独立选区与独立滚动互不干扰（Select 会触发 revealFit 滚动到选区，因此先校验独立选区再设置滚动）。
	edA.Select(0, len("package"))
	edB.Select(len("package "), len("package shared"))
	ttA.Frame()
	ttB.Frame()
	if edA.SelectedText() != "package" || edB.SelectedText() != "shared" {
		t.Fatalf("双窗格选区应完全独立：a=%q b=%q", edA.SelectedText(), edB.SelectedText())
	}
	edA.SetScrollY(260)
	ttA.Frame()
	ttB.Frame()
	if edA.ScrollY() <= 0 || edB.ScrollY() != 0 {
		t.Fatalf("窗格 A 滚动不应干扰窗格 B：a=%v b=%v", edA.ScrollY(), edB.ScrollY())
	}

	// 2. 切换自动换行与主题通过响应式 Watch 原地同步两个窗格且不重建编辑器实例。
	st.Wrap = false
	a.PanelSignals().BumpPreview()
	dark := theme.Compute(true, theme.AccentBlue, 0.5)
	palSig.Set(dark)
	ttA.Frame()
	ttB.Frame()
	if edA.SoftWrap || edB.SoftWrap {
		t.Fatalf("切换 Wrap 后双窗格应原地关闭 SoftWrap：a=%v b=%v", edA.SoftWrap, edB.SoftWrap)
	}
	if edA.Theme.Background != dark.Shell || edB.Theme.Background != dark.Shell {
		t.Fatalf("切换主题后双窗格应同步刷新深色主题")
	}
	if len(st.mountedEds) != 2 || st.mountedEds[0].ed != edA || st.mountedEds[1].ed != edB {
		t.Fatal("切换 Wrap 与主题不得销毁重建双窗格的 editor.State 实例")
	}

	// 3. 跳行请求驱动双窗格同步跳转并亮起第 10 行高亮。
	st.TargetLine = 10
	st.JumpLine = 10
	st.JumpGen++
	st.RevealLine = 10
	st.RevealAt = time.Time{}
	a.PanelSignals().BumpPreview()
	ttA.Frame()
	ttB.Frame()
	wantLine10 := "func fn010() int { return 10 }"
	if edA.SelectedText() != wantLine10 || edB.SelectedText() != wantLine10 {
		t.Fatalf("跳行后双窗格均应选中第 10 行：a=%q b=%q", edA.SelectedText(), edB.SelectedText())
	}
	if len(edA.LineBackgrounds) != 1 || edA.LineBackgrounds[0].First != 9 ||
		len(edB.LineBackgrounds) != 1 || edB.LineBackgrounds[0].First != 9 {
		t.Fatalf("跳行后双窗格均应挂载第 10 行高亮：a=%+v b=%+v", edA.LineBackgrounds, edB.LineBackgrounds)
	}

	// 4. 高亮淡出结束后，在 st.RevealAt 为零值前提下重复跳向同一行，双窗格高亮均应重新亮起。
	fadeDur := previewRevealHold + previewRevealFade + 200*time.Millisecond
	ttA.Advance(fadeDur)
	ttB.Advance(fadeDur)
	if st.RevealLine != 0 || !st.RevealAt.IsZero() || len(edA.LineBackgrounds) != 0 || len(edB.LineBackgrounds) != 0 {
		t.Fatalf("高亮淡出后应清零状态与背景：line=%d at=%v a=%+v b=%+v",
			st.RevealLine, st.RevealAt, edA.LineBackgrounds, edB.LineBackgrounds)
	}
	st.TargetLine = 10
	st.JumpLine = 10
	st.JumpGen++
	st.RevealLine = 10
	st.RevealAt = time.Time{}
	a.PanelSignals().BumpPreview()
	ttA.Frame()
	ttB.Frame()
	if len(edA.LineBackgrounds) != 1 || edA.LineBackgrounds[0].First != 9 ||
		len(edB.LineBackgrounds) != 1 || edB.LineBackgrounds[0].First != 9 {
		t.Fatalf("淡出后零 RevealAt 重复跳同一行应重新亮起双窗格高亮：a=%+v b=%+v", edA.LineBackgrounds, edB.LineBackgrounds)
	}
	assertPreviewSignalHygiene(t, ttA)
	assertPreviewSignalHygiene(t, ttB)
}

func TestPreviewScrollReturnToTopPersistsZeroAcrossRemountAndSnapshot(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "scroll_top.go")
	var b strings.Builder
	b.WriteString("package scrolltop\n")
	for i := 2; i <= 120; i++ {
		fmt.Fprintf(&b, "func line%03d() int { return %d }\n", i, i)
	}
	content := b.String()
	if err := os.WriteFile(filePath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	st := &TabState{
		Path:    filePath,
		RelPath: "scroll_top.go",
		Mode:    ModeCode,
		Text:    content,
		Buf:     buildPreviewEditorBuffer(filePath, content),
		Wrap:    true,
	}
	a := &state.App{}
	h := &Host{
		Deps: Deps{
			PlumeEditorTheme: func(p theme.Palette, bg s.Color) *editor.Theme {
				return &editor.Theme{Background: bg, Text: p.Ink}
			},
		},
	}
	h.setTabState(26, st)
	leaf := NewLeaf(a, h)
	ref := statewf.PanelTabRef{ID: 26, Kind: string(statewf.PanelPreview)}
	palSig := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))
	mountedSig := ui.NewSignal(true)

	tt := ui.NewTesterWith(func() {
		theme.Bind(palSig)
		ui.Show(mountedSig.Get, func() {
			BuildPreviewPane(a, h, ref)
		})
	}, 640, 360, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()

	ed1 := st.activeEditor()
	if ed1 == nil {
		t.Fatal("首次挂载应创建预览编辑器实例")
	}
	// 1. 滚到 240 后卸载，末窗格应保存 PendingScrollY=240。
	ed1.SetScrollY(240)
	tt.Frame()
	if ed1.ScrollY() != 240 {
		t.Fatalf("首次滚动应定位到 240，got=%v", ed1.ScrollY())
	}
	mountedSig.Set(false)
	tt.Frame()
	if len(st.mountedEds) != 0 || st.PendingScrollY != 240 {
		t.Fatalf("末窗格卸载应保存 PendingScrollY=240，mounted=%d pending=%v", len(st.mountedEds), st.PendingScrollY)
	}

	// 2. 重挂应恢复 240，并在挂载帧后清零 PendingScrollY 避免滞留。
	mountedSig.Set(true)
	tt.Frame()
	tt.Frame()
	ed2 := st.activeEditor()
	if ed2 == nil || ed2.ScrollY() != 240 {
		t.Fatalf("重挂后应恢复滚动位 240，ed=%v scrollY=%v", ed2, func() float64 {
			if ed2 == nil {
				return -1
			}
			return ed2.ScrollY()
		}())
	}
	if st.PendingScrollY != 0 {
		t.Fatalf("重挂消费 PendingScrollY 后应经 Post 清零，got=%v", st.PendingScrollY)
	}

	// 3. 用户滚回顶部 0 后卸载，PendingScrollY、Leaf.Snapshot 与再次重挂均必须保持 0。
	ed2.SetScrollY(0)
	tt.Frame()
	mountedSig.Set(false)
	tt.Frame()
	if st.PendingScrollY != 0 {
		t.Fatalf("滚回顶部卸载后 PendingScrollY 应无条件归零，got=%v", st.PendingScrollY)
	}
	assertSnapshotScrollZero := func(stage string) {
		t.Helper()
		snap, ok := leaf.Snapshot(26)
		if !ok {
			t.Fatalf("%s：Leaf.Snapshot(26) 应返回 true", stage)
		}
		var blob previewRestoreBlobV1
		if err := json.Unmarshal(snap.RestoreBlob, &blob); err != nil {
			t.Fatalf("%s：解码 Snapshot 失败：%v", stage, err)
		}
		if blob.ScrollY != 0 {
			t.Fatalf("%s：Snapshot.ScrollY 应为 0，got=%v", stage, blob.ScrollY)
		}
	}
	assertSnapshotScrollZero("卸载态")

	mountedSig.Set(true)
	tt.Frame()
	tt.Frame()
	ed3 := st.activeEditor()
	if ed3 == nil || ed3.ScrollY() != 0 {
		t.Fatalf("顶部卸载后再次重挂必须保持 0，不得回弹旧位：scrollY=%v", func() float64 {
			if ed3 == nil {
				return -1
			}
			return ed3.ScrollY()
		}())
	}
	assertSnapshotScrollZero("再次重挂态")
	assertPreviewSignalHygiene(t, tt)
}

func TestDocGridPreviewLocaleHotSwitchZeroRebuild(t *testing.T) {
	a := &state.App{}
	h := &Host{}
	prev := &documents.Preview{
		Kind:            documents.KindGrid,
		TotalTables:     3,
		TruncatedTables: true,
		Tables: []documents.GridTable{
			{
				Name:          "Metrics",
				Kind:          "sheet",
				Headers:       []string{"colA"},
				Rows:          [][]documents.Cell{{{Text: "v1"}}},
				TotalRows:     5,
				TotalCols:     4,
				TruncatedRows: true,
				TruncatedCols: true,
			},
		},
	}
	st := &TabState{
		Owner:   statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-dg-i18n"},
		Visible: true,
		TreeKey: previewTreeKey(31),
		RelPath: "metrics.xlsx",
		Mode:    ModeDocument,
		Doc:     buildDocRuntimeState(prev, "sess-dg-i18n"),
	}
	h.setTabState(31, st)
	ref := statewf.PanelTabRef{ID: 31, Kind: string(statewf.PanelPreview), Owner: st.Owner}
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)

	mounts := 0
	tt := ui.NewTester(func() {
		mounts++
		theme.Bind(theme.StaticReader(p))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildPreviewPane(a, h, ref)
		})
	}, 720, 420)
	defer tt.Close()

	tt.SetLocale("zh-Hans")
	tt.Frame()
	mZH := locales.In("zh-Hans")
	for _, want := range []string{
		mZH.DocPrevRowCountPartial(1, 5),
		mZH.DocPrevColTruncated(1, 4),
		mZH.DocPrevTableTruncated(1, 3),
		mZH.DocPrevReadOnlyBadge(),
	} {
		if !tt.HasText(want) {
			t.Fatalf("zh-Hans 预览缺少词条 %q，texts=%q", want, tt.Texts())
		}
	}

	tt.SetLocale("en")
	tt.Frame()
	if mounts != 1 {
		t.Fatalf("切换语言不得重建文档预览子树：mounts=%d", mounts)
	}
	mEN := locales.In("en")
	for _, want := range []string{
		mEN.DocPrevRowCountPartial(1, 5),
		mEN.DocPrevColTruncated(1, 4),
		mEN.DocPrevTableTruncated(1, 3),
		mEN.DocPrevReadOnlyBadge(),
	} {
		if !tt.HasText(want) {
			t.Fatalf("en 预览缺少词条 %q，texts=%q", want, tt.Texts())
		}
	}
	assertPreviewSignalHygiene(t, tt)
}

func TestDocWebViewIsolatedSessionAndPDFRepathDestroysWebView(t *testing.T) {
	dir := t.TempDir()

	// 1. ensureDocWebView 必须强制零落盘临时会话、Untrusted 与 DevToolsDisabled。
	var gotDocOpts mygo.WebViewOptions
	docCalled := false
	a := &state.App{CurrentID: "sess-doc-iso"}
	docSt := &TabState{
		Mode: ModeDocument,
		NewWebView: func(opts mygo.WebViewOptions) (*mygo.WebView, error) {
			docCalled = true
			gotDocOpts = opts
			return nil, errors.New("headless stub")
		},
	}
	rt := &docPreviewRuntimeState{
		SessionID: "sess-doc-iso",
		Preview:   &documents.Preview{Kind: documents.KindHTML, HTML: "<h1>Doc</h1>"},
	}
	newView(a, nil).ensureDocWebView(docSt, rt)
	if !docCalled || !gotDocOpts.Page.Untrusted || gotDocOpts.Page.Session == nil || !gotDocOpts.Page.Session.IsEphemeral() {
		t.Fatalf("ensureDocWebView 必须强制 Untrusted 与 EphemeralSession：called=%v opts=%+v", docCalled, gotDocOpts)
	}
	if gotDocOpts.Page.DevTools != mygo.DevToolsDisabled {
		t.Fatalf("ensureDocWebView 必须强制禁用 DevTools：got=%v", gotDocOpts.Page.DevTools)
	}

	// 2. RepathTabs 重命名 PDF 文件时应对称销毁旧 PdfWebView、复位失败态并递增 ContentGen。
	oldPDF := filepath.Join(dir, "spec-v1.pdf")
	newPDF := filepath.Join(dir, "spec-v2.pdf")
	h := &Host{}
	pdfWV := &mygo.WebView{}
	var destroyed []*mygo.WebView
	prevDestroy := destroyPreviewWebView
	destroyPreviewWebView = func(wv *mygo.WebView) {
		if wv != nil {
			destroyed = append(destroyed, wv)
		}
	}
	t.Cleanup(func() { destroyPreviewWebView = prevDestroy })

	pdfSt := &TabState{
		Owner:            statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-doc-iso"},
		Path:             oldPDF,
		RelPath:          "spec-v1.pdf",
		Mode:             ModePDF,
		PdfWebView:       pdfWV,
		PdfWebViewFailed: true,
		ContentGen:       3,
	}
	h.setTabState(41, pdfSt)

	RepathTabs(a, h, oldPDF, newPDF)
	if pdfSt.Path != newPDF {
		t.Fatalf("RepathTabs 应更新 PDF 路径为 %q，got=%q", newPDF, pdfSt.Path)
	}
	if pdfSt.PdfWebView != nil || pdfSt.PdfWebViewFailed {
		t.Fatalf("RepathTabs 应销毁并清空旧 PdfWebView 与失败标记：wv=%v failed=%v", pdfSt.PdfWebView != nil, pdfSt.PdfWebViewFailed)
	}
	if len(destroyed) != 1 || destroyed[0] != pdfWV {
		t.Fatalf("RepathTabs 应调用旧 PdfWebView 销毁逻辑，got=%d", len(destroyed))
	}
	if pdfSt.ContentGen != 4 {
		t.Fatalf("RepathTabs 销毁 PdfWebView 后应递增 ContentGen，got=%d want=4", pdfSt.ContentGen)
	}
}

func TestOpenBlockPreviewDetachedKeepsVisibleAndBumpsPreview(t *testing.T) {
	a := &state.App{CurrentID: "sess-other"}
	closeMenuCalls := 0
	a.Host.ClosePanelAddMenu = func() { closeMenuCalls++ }
	ref := statewf.PanelTabRef{
		ID:    77,
		Kind:  string(statewf.PanelPreview),
		Key:   "memory:blk-pop",
		Owner: statewf.PanelOwnerKey{WindowID: "pop-blk-77", SessionID: "sess-bg"},
	}
	h := &Host{
		Deps: Deps{
			OpenMemoryDocTab: func(_ string, _ string, init func(ref statewf.PanelTabRef, created, active, poppedOut bool) error) (statewf.PanelTabRef, bool) {
				if err := init(ref, false, false, true); err != nil {
					return statewf.PanelTabRef{}, false
				}
				return ref, true
			},
		},
	}
	h.setTabState(ref.ID, &TabState{Owner: ref.Owner, Visible: true, TreeKey: previewTreeKey(ref.ID)})

	previewBefore := a.PanelSignals().PreviewRev.Peek()
	OpenBlockPreview(a, h, "sess-bg", "blk-pop", "刷新后图表", func() {})
	st := h.tabState(ref.ID)
	if st == nil || !st.Visible {
		t.Fatalf("非激活会话复开已弹出 BlockPreview 不得把 Visible 覆写为 false：%+v", st)
	}
	if a.PanelSignals().PreviewRev.Peek() <= previewBefore {
		t.Fatal("非激活会话复开已弹出 BlockPreview 必须推进 PreviewRev")
	}
	if closeMenuCalls != 0 {
		t.Fatalf("非激活会话复开已弹出 BlockPreview 不应关闭主窗添加菜单，got=%d", closeMenuCalls)
	}
}
