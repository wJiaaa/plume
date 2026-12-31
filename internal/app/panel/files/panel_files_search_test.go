// panel_files_search_test.go 覆盖文件名/内容双模式搜索、排除 scratch、嵌套 .gitignore、打分排序、键盘导航与跳行预览。
package files

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/session"
	"plume/internal/core/workspace/scratch"
	"plume/internal/ui/tokens/theme"
)

func TestFilesSearchExcludesLineageScratchAndKeepsSingleRootDisplay(t *testing.T) {
	projDir := t.TempDir()
	dataDir := t.TempDir()
	mgr := scratch.NewManager(dataDir)
	ownScratch, err := mgr.EnsureSessionDir("sess-search")
	if err != nil {
		t.Fatal(err)
	}
	projFile := filepath.Join(projDir, "needle.go")
	scratchFile := filepath.Join(ownScratch, "needle.go")
	if err := os.WriteFile(projFile, []byte("package proj\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(scratchFile, []byte("package scratch\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	uiQueue := make(chan func(), 16)
	rt := state.NewRuntime(state.RuntimeOptions{
		Dispatch: func(fn func()) { uiQueue <- fn },
	})
	rt.Data = &state.DataHub{ScratchMgr: mgr}
	a := &state.App{
		DataDir:   dataDir,
		CurrentID: "sess-search",
		Sessions:  []session.Summary{{ID: "sess-search", CWD: projDir}},
		RT:        rt,
	}
	t.Cleanup(func() { a.RT.Close(time.Second, nil, nil) })

	st := &TabState{
		RootPath: projDir,
		Query:    "needle",
	}
	v := newView(a, &Host{})
	v.runFilesSearch(st)
	waitDispatchCallback(t, uiQueue, "search without scratch")()

	if len(st.SearchHits) != 1 {
		t.Fatalf("默认搜索不得混入隐藏同脉 scratch 目录，got=%+v", st.SearchHits)
	}
	if st.SearchHits[0].Path != projFile || st.SearchHits[0].Rel != "needle.go" {
		t.Fatalf("单根工作区搜索结果不应错加根目录前缀：got=%+v wantPath=%q", st.SearchHits[0], projFile)
	}
}

func TestFilesSearchNestedGitignoreExcludesSubdirIgnoredFiles(t *testing.T) {
	ws := t.TempDir()
	sub := filepath.Join(ws, "pkg", "sub")
	genDir := filepath.Join(sub, "generated")
	if err := os.MkdirAll(genDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, ".gitignore"), []byte("*.secret.go\ngenerated/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	visibleFile := filepath.Join(sub, "visible.go")
	secretFile := filepath.Join(sub, "hidden.secret.go")
	genFile := filepath.Join(genDir, "auto.go")
	for _, fp := range []string{visibleFile, secretFile, genFile} {
		if err := os.WriteFile(fp, []byte("const sharedNeedle = 1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// 强制验证纯 Go 嵌套 ignore 兜底与 rg 两条路径。
	for _, forceGo := range []bool{false, true} {
		name := "default"
		if forceGo {
			name = "go_fallback"
		}
		t.Run(name, func(t *testing.T) {
			if forceGo {
				t.Setenv("PLUME_RIPGREP", "")
				t.Setenv("PATH", t.TempDir())
			}
			uiQueue := make(chan func(), 16)
			a := &state.App{
				RT: state.NewRuntime(state.RuntimeOptions{Dispatch: func(fn func()) { uiQueue <- fn }}),
			}
			t.Cleanup(func() { a.RT.Close(time.Second, nil, nil) })
			v := newView(a, &Host{})

			// 1. 文件名搜索跳过嵌套 .gitignore 规则命中的文件与目录，且精确子串命中排在首位。
			st := &TabState{RootPath: ws, Query: ".go", SearchMode: FileSearchModeName}
			v.runFilesSearch(st)
			waitDispatchCallback(t, uiQueue, "filename search nested gitignore")()
			if len(st.SearchHits) == 0 || st.SearchHits[0].Path != visibleFile {
				t.Fatalf("文件名搜索首项应为 visible.go：got=%+v", st.SearchHits)
			}
			for _, hit := range st.SearchHits {
				if hit.Path == secretFile || hit.Path == genFile {
					t.Fatalf("文件名搜索应跳过子目录 .gitignore 规则条目：hit=%+v", hit)
				}
			}

			// 2. 内容搜索同样跳过嵌套 .gitignore 规则命中的文件与目录。
			st.SearchMode = FileSearchModeContent
			st.Query = "sharedNeedle"
			v.runFilesSearch(st)
			waitDispatchCallback(t, uiQueue, "content search nested gitignore")()
			if len(st.ContentGroups) != 1 || st.ContentGroups[0].Path != visibleFile {
				t.Fatalf("内容搜索应跳过子目录 .gitignore 规则条目：got=%+v", st.ContentGroups)
			}
		})
	}
}

func TestFilesSearchFilenameScoringAndKeyboardNav(t *testing.T) {
	ws := t.TempDir()
	sub := filepath.Join(ws, "internal", "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	exactFile := filepath.Join(ws, "main.go")
	prefixFile := filepath.Join(ws, "main_helper.go")
	deepFile := filepath.Join(sub, "my_main_file.go")
	for _, fp := range []string{exactFile, prefixFile, deepFile} {
		if err := os.WriteFile(fp, []byte("package demo\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	uiQueue := make(chan func(), 32)
	a := &state.App{
		RT: state.NewRuntime(state.RuntimeOptions{Dispatch: func(fn func()) { uiQueue <- fn }}),
	}
	t.Cleanup(func() { a.RT.Close(time.Second, nil, nil) })

	var openedPath string
	st := &TabState{
		ID:       41,
		RootPath: ws,
		Roots:    []*FileTreeNode{{Name: filepath.Base(ws), Path: ws, IsDir: true, Loaded: true}},
		Visible:  true,
		Query:    "main.go",
	}
	h := &Host{
		Deps: Deps{OpenFilePreview: func(fp string) { openedPath = fp }},
		tabs: map[int]*TabState{41: st},
	}

	// 验证精确/前缀/子串打分排序：query="main" 时 main.go 排在 main_helper.go 之前，两者均排在深层子串之前。
	v := newView(a, h)
	st.Query = "main"
	st.PrevQuery = "main"
	v.runFilesSearch(st)
	waitDispatchCallback(t, uiQueue, "scored filename search")()
	if len(st.SearchHits) != 3 {
		t.Fatalf("应命中 3 个文件：got=%+v", st.SearchHits)
	}
	if st.SearchHits[0].Path != exactFile || st.SearchHits[1].Path != prefixFile || st.SearchHits[2].Path != deepFile {
		t.Fatalf("文件名打分排序顺序不符：got=%+v", st.SearchHits)
	}

	// 验证模糊子序列匹配（"mmf" 命中 my_main_file.go）。
	if _, ok := scoreFilenameMatch("internal/sub/my_main_file.go", "mmf"); !ok {
		t.Fatal("模糊子序列匹配应命中 my_main_file.go")
	}

	// 验证搜索框内键盘上下与回车导航打开选中项，以及 Escape 清空查询。
	ref := statewf.PanelTabRef{ID: 41, Kind: "files", Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID}}
	palSig := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))
	tt := ui.NewTesterWith(func() {
		theme.Bind(palSig)
		ui.Current().Root().Style(s.Background(theme.ColorOf(palSig, func(cur theme.Palette) s.Color { return cur.Shell })))
		BuildFilesPane(a, h, ref)
	}, 420, 480, ui.TesterOptions{ReduceMotion: true})
	t.Cleanup(tt.Close)
	tt.Frame()

	if !st.SearchInputHandle.Valid() {
		t.Fatal("搜索输入框应已挂载")
	}
	st.SearchInputHandle.Focus()
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if gotIdx := st.searchActiveIdxSig().Peek(); gotIdx != 1 {
		t.Fatalf("KeyDown 后活跃搜索索引应为 1，got=%d", gotIdx)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if openedPath != prefixFile {
		t.Fatalf("回车应打开索引 1 对应的文件 %q，got=%q", prefixFile, openedPath)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if st.Query != "" {
		t.Fatalf("Escape 应清空搜索词，got=%q", st.Query)
	}
	assertNoReactiveIssues(t, tt)
}

func TestFilesContentSearchGroupsMatchesAndJumpsToLine(t *testing.T) {
	ws := t.TempDir()
	fileA := filepath.Join(ws, "alpha.go")
	fileB := filepath.Join(ws, "beta.go")
	if err := os.WriteFile(fileA, []byte("package demo\nfunc alpha() {\n\treturn TargetNeedle\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileB, []byte("package demo\n// first\n// second\n// third\nvar x = targetneedle\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	uiQueue := make(chan func(), 32)
	a := &state.App{
		RT: state.NewRuntime(state.RuntimeOptions{Dispatch: func(fn func()) { uiQueue <- fn }}),
	}
	t.Cleanup(func() { a.RT.Close(time.Second, nil, nil) })

	var jumpedPath string
	var jumpedLine int
	var fallbackPath string
	st := &TabState{
		ID:        42,
		RootPath:  ws,
		Roots:     []*FileTreeNode{{Name: filepath.Base(ws), Path: ws, IsDir: true, Loaded: true}},
		Visible:   true,
		Query:     "targetNeedle",
		PrevQuery: "targetNeedle",
	}
	h := &Host{
		Deps: Deps{
			OpenFilePreview: func(fp string) { fallbackPath = fp },
			OpenFilePreviewAtLine: func(fp string, line int) {
				jumpedPath = fp
				jumpedLine = line
			},
		},
		tabs: map[int]*TabState{42: st},
	}

	SetFilesSearchMode(a, h, st, FileSearchModeContent)
	waitDispatchCallback(t, uiQueue, "content search across files")()
	if len(st.ContentGroups) != 2 {
		t.Fatalf("内容搜索应按文件聚合 2 个分组：got=%+v", st.ContentGroups)
	}

	ref := statewf.PanelTabRef{ID: 42, Kind: "files", Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID}}
	palSig := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))
	tt := ui.NewTesterWith(func() {
		theme.Bind(palSig)
		ui.Current().Root().Style(s.Background(theme.ColorOf(palSig, func(cur theme.Palette) s.Color { return cur.Shell })))
		BuildFilesPane(a, h, ref)
	}, 420, 480, ui.TesterOptions{ReduceMotion: true})
	t.Cleanup(tt.Close)
	tt.Frame()

	// 在搜索框按回车激活首条命中，验证调用 OpenFilePreviewAtLine 传入精准文件路径与 1-based 行号。
	st.SearchInputHandle.Focus()
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	wantFirst := st.ContentGroups[0].Matches[0]
	if jumpedPath != wantFirst.Path || jumpedLine != wantFirst.Line {
		t.Fatalf("内容搜索回车应精准跳行预览：got=(%q, %d) want=(%q, %d)", jumpedPath, jumpedLine, wantFirst.Path, wantFirst.Line)
	}
	if wantFirst.Path == fileA && wantFirst.Line != 3 {
		t.Fatalf("alpha.go 命中行号应为 3，got=%d", wantFirst.Line)
	}
	if wantFirst.Path == fileB && wantFirst.Line != 5 {
		t.Fatalf("beta.go 命中行号应为 5，got=%d", wantFirst.Line)
	}

	// OpenFilePreviewAtLine 为 nil 时安全回退到 OpenFilePreview。
	h.OpenFilePreviewAtLine = nil
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	wantSecond := st.ContentGroups[1].Matches[0]
	if fallbackPath != wantSecond.Path {
		t.Fatalf("OpenFilePreviewAtLine 为 nil 时应回退 OpenFilePreview：got=%q want=%q", fallbackPath, wantSecond.Path)
	}
	assertNoReactiveIssues(t, tt)
}
