// panel_files_tree_state_test.go 验证文件树展开集合、多选集合与键盘游标的单源无环路行为及按需异步展开与改名联动。
package files

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/ui/tokens/theme"
)

func TestFileTreeSingleSourceExpandMultiSelectAndKeyboardCursor(t *testing.T) {
	root := t.TempDir()
	subDir := filepath.Join(root, "pkg")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	subFile := filepath.Join(subDir, "util.go")
	alphaFile := filepath.Join(root, "alpha.go")
	betaFile := filepath.Join(root, "beta.go")
	gammaFile := filepath.Join(root, "gamma.go")
	for _, fp := range []string{subFile, alphaFile, betaFile, gammaFile} {
		if err := os.WriteFile(fp, []byte("package demo\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	subNode := &FileTreeNode{
		Name:   "pkg",
		Path:   subDir,
		IsDir:  true,
		Loaded: true,
		Children: []*FileTreeNode{
			{Name: "util.go", Path: subFile},
		},
	}
	rootNode := &FileTreeNode{
		Name:   filepath.Base(root),
		Path:   root,
		IsDir:  true,
		Loaded: true,
		Children: []*FileTreeNode{
			subNode,
			{Name: "alpha.go", Path: alphaFile},
			{Name: "beta.go", Path: betaFile},
			{Name: "gamma.go", Path: gammaFile},
		},
	}
	st := &TabState{
		ID:       31,
		RootPath: root,
		Roots:    []*FileTreeNode{rootNode},
		Visible:  true,
	}
	st.setDirExpanded(root, true)
	ref := statewf.PanelTabRef{ID: 31, Kind: "files", Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID}}

	a := &state.App{}
	h := &Host{tabs: map[int]*TabState{31: st}}
	v := newView(a, h)
	palSig := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))

	tt := ui.NewTesterWith(func() {
		theme.Bind(palSig)
		ui.Current().Root().Style(s.Background(theme.ColorOf(palSig, func(cur theme.Palette) s.Color { return cur.Shell })))
		BuildFilesPane(a, h, ref)
	}, 420, 520, ui.TesterOptions{ReduceMotion: true})
	t.Cleanup(tt.Close)
	tt.Frame()

	revStart := a.PanelSignals().FilesRev.Peek()

	// 1. 点击 alpha.go 并用方向键移动游标：单源直写 cursorSig/selectedSet，零 FilesRev 往返同步。
	if err := tt.Click("alpha.go"); err != nil {
		t.Fatalf("点击 alpha.go 失败：%v", err)
	}
	tt.Frame()
	if st.selectedPath() != alphaFile || !slices.Equal(st.selectedPaths(), []string{alphaFile}) {
		t.Fatalf("点击 alpha.go 后单源选择态不符：cursor=%q selected=%v", st.selectedPath(), st.selectedPaths())
	}

	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if st.selectedPath() != betaFile || !slices.Equal(st.selectedPaths(), []string{betaFile}) {
		t.Fatalf("KeyDown 后应移至 beta.go：cursor=%q selected=%v", st.selectedPath(), st.selectedPaths())
	}

	// 2. Shift+Down 使用 TreeBase 原生 SelectMany 扩展范围多选，不触发 FilesRev 同步环。
	tt.Key(ui.Shift, ui.KeyDown)
	tt.Frame()
	wantRange := []string{betaFile, gammaFile}
	if st.selectedPath() != gammaFile || !slices.Equal(st.selectedPaths(), wantRange) {
		t.Fatalf("Shift+Down 后多选集合应为 [beta, gamma]：cursor=%q selected=%v", st.selectedPath(), st.selectedPaths())
	}
	if got := v.filesEffectiveSelection(st, betaFile); !slices.Equal(got, wantRange) {
		t.Fatalf("filesEffectiveSelection 应直接读取单源多选集合：got=%v want=%v", got, wantRange)
	}

	// 3. Cmd+A 使用 TreeBase 原生全选，覆盖当前可见的全部节点。
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Frame()
	wantAll := []string{root, alphaFile, betaFile, gammaFile, subDir}
	slices.Sort(wantAll)
	if !slices.Equal(st.selectedPaths(), wantAll) {
		t.Fatalf("Cmd+A 后应全选所有可见节点：got=%v want=%v", st.selectedPaths(), wantAll)
	}

	// 4. 普通点击 alpha.go 后 Shift-点击 gamma.go，验证鼠标范围多选与 Cmd-点击反选均写同一单源集合。
	if err := tt.Click("alpha.go"); err != nil {
		t.Fatalf("点击 alpha.go 失败：%v", err)
	}
	tt.Frame()
	tt.HoldModifiers(ui.Shift)
	if err := tt.Click("gamma.go"); err != nil {
		t.Fatalf("Shift-点击 gamma.go 失败：%v", err)
	}
	tt.HoldModifiers(0)
	tt.Frame()
	wantClickRange := []string{alphaFile, betaFile, gammaFile}
	if st.selectedPath() != gammaFile || !slices.Equal(st.selectedPaths(), wantClickRange) {
		t.Fatalf("Shift-点击范围多选结果不符：cursor=%q selected=%v", st.selectedPath(), st.selectedPaths())
	}

	tt.HoldModifiers(ui.Cmd)
	if err := tt.Click("beta.go"); err != nil {
		t.Fatalf("Cmd-点击反选 beta.go 失败：%v", err)
	}
	tt.HoldModifiers(0)
	tt.Frame()
	wantAfterToggle := []string{alphaFile, gammaFile}
	if !slices.Equal(st.selectedPaths(), wantAfterToggle) {
		t.Fatalf("Cmd-点击反选后集合不符：got=%v want=%v", st.selectedPaths(), wantAfterToggle)
	}

	// 5. 点击与键盘左右键展开/折叠已加载目录均直接读写 TabState.expandedSet，不经 FilesRev 镜像回环。
	if err := tt.Click("pkg"); err != nil {
		t.Fatalf("点击 pkg 展开失败：%v", err)
	}
	tt.Frame()
	if !st.isDirExpanded(subDir) || !tt.HasText("util.go") {
		t.Fatalf("点击 pkg 后应直接展开并显示 util.go：expanded=%v texts=%v", st.isDirExpanded(subDir), tt.Texts())
	}
	tt.Key(0, ui.KeyLeft)
	tt.Frame()
	if st.isDirExpanded(subDir) || tt.HasText("util.go") {
		t.Fatalf("KeyLeft 应直接折叠 pkg 并隐藏 util.go：expanded=%v texts=%v", st.isDirExpanded(subDir), tt.Texts())
	}
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if !st.isDirExpanded(subDir) || !tt.HasText("util.go") {
		t.Fatalf("KeyRight 应直接展开 pkg：expanded=%v texts=%v", st.isDirExpanded(subDir), tt.Texts())
	}

	if gotRev := a.PanelSignals().FilesRev.Peek(); gotRev != revStart {
		t.Fatalf("已加载目录展开折叠、鼠标/键盘多选与游标移动不得经 FilesRev 双向同步回环：before=%d after=%d", revStart, gotRev)
	}
	assertNoReactiveIssues(t, tt)
}

func TestFileTreeSingleSourceUnloadedDirExpandAndRename(t *testing.T) {
	root := t.TempDir()
	lazyDir := filepath.Join(root, "lazy")
	if err := os.MkdirAll(lazyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	deepFile := filepath.Join(lazyDir, "deep.go")
	if err := os.WriteFile(deepFile, []byte("package lazy\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	uiQueue := make(chan func(), 32)
	a := &state.App{
		RT: state.NewRuntime(state.RuntimeOptions{Dispatch: func(fn func()) {
			uiQueue <- fn
		}}),
	}
	t.Cleanup(func() { a.RT.Close(time.Second, nil, nil) })

	lazyNode := &FileTreeNode{Name: "lazy", Path: lazyDir, IsDir: true, Loaded: false}
	rootNode := &FileTreeNode{
		Name:     filepath.Base(root),
		Path:     root,
		IsDir:    true,
		Loaded:   true,
		Children: []*FileTreeNode{lazyNode},
	}
	st := &TabState{
		ID:       32,
		RootPath: root,
		Roots:    []*FileTreeNode{rootNode},
		Visible:  true,
		TreeGen:  1,
	}
	st.setDirExpanded(root, true)
	ref := statewf.PanelTabRef{ID: 32, Kind: "files", Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID}}
	h := &Host{tabs: map[int]*TabState{32: st}}
	palSig := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))

	tt := ui.NewTesterWith(func() {
		theme.Bind(palSig)
		ui.Current().Root().Style(s.Background(theme.ColorOf(palSig, func(cur theme.Palette) s.Color { return cur.Shell })))
		BuildFilesPane(a, h, ref)
	}, 420, 480, ui.TesterOptions{ReduceMotion: true})
	t.Cleanup(tt.Close)
	tt.Frame()

	// 1. 聚焦树并用键盘移至未加载目录 lazy 后按 KeyRight：TreeBase 直接写入单源 expandedSet，并经 scheduleLoad 触发异步目录读取。
	if err := tt.Click(filepath.Base(root)); err != nil {
		t.Fatalf("点击根目录聚焦树失败：%v", err)
	}
	// 点击根目录会将其折叠，再次按 KeyRight 展开根目录并向下移至 lazy。
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if st.selectedPath() != lazyDir {
		t.Fatalf("KeyDown 应将键盘游标移至未加载目录 lazy：got=%q want=%q", st.selectedPath(), lazyDir)
	}
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if !st.isDirExpanded(lazyDir) {
		t.Fatal("按 KeyRight 后应写入单源 expandedSet")
	}
	waitDispatchCallback(t, uiQueue, "lazy dir load")()
	tt.Frame()
	if !tt.HasText("deep.go") {
		t.Fatalf("异步加载完成后应显示 deep.go：texts=%v", tt.Texts())
	}

	// 2. 重命名已展开且选中的目录 lazy -> lazy_v2：展开集合、选择集合与游标同步迁移至新路径。
	StartFilesRename(a, h, st, lazyDir)
	st.RenameDraft = "lazy_v2"
	CommitFilesRename(a, h, st)
	waitDispatchCallback(t, uiQueue, "commit rename lazy -> lazy_v2")()
	renamedDir := filepath.Join(root, "lazy_v2")
	if !st.isDirExpanded(renamedDir) || st.isDirExpanded(lazyDir) {
		t.Fatalf("重命名目录后单源展开集合应迁移至新路径：old=%v new=%v", st.isDirExpanded(lazyDir), st.isDirExpanded(renamedDir))
	}
	if st.selectedPath() != renamedDir || !slices.Equal(st.selectedPaths(), []string{renamedDir}) {
		t.Fatalf("重命名目录后单源选择与游标应迁移至新路径：cursor=%q selected=%v", st.selectedPath(), st.selectedPaths())
	}

	// 排空 refreshFilesPanel 触发的根目录与重命名子目录异步加载回调。
	waitDispatchCallback(t, uiQueue, "post-rename root refresh")()
	waitDispatchCallback(t, uiQueue, "post-rename lazy_v2 refresh")()
	tt.Frame()
	if !tt.HasText("lazy_v2") || !tt.HasText("deep.go") {
		t.Fatalf("重命名刷新后应保留展开态并展示 lazy_v2/deep.go：texts=%v", tt.Texts())
	}
	assertNoReactiveIssues(t, tt)
}

func TestFileTreeUnloadedDirWithNilRuntimeDoesNotSpin(t *testing.T) {
	root := t.TempDir()
	rootNode := &FileTreeNode{Name: filepath.Base(root), Path: root, IsDir: true, Loaded: false}
	st := &TabState{
		RootPath:      root,
		Roots:         []*FileTreeNode{rootNode},
		isPreviewTree: true,
	}
	st.setDirExpanded(root, true)

	a := &state.App{} // RT 为 nil，模拟无后台调度器的测试/早期挂载窗口。
	h := &Host{previewTrees: map[string]*TabState{"prev": st}}
	palSig := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))

	tt := ui.NewTesterWith(func() {
		theme.Bind(palSig)
		BuildPreviewFileTree(a, h, "prev-nil-rt", "prev", "", nil)
	}, 320, 360, ui.TesterOptions{ReduceMotion: true})
	t.Cleanup(tt.Close)

	modalRevBefore := a.PanelSignals().PanelModalRev.Peek()
	tt.Frame()
	tt.Frame()
	if got := a.PanelSignals().PanelModalRev.Peek(); got != modalRevBefore {
		t.Fatalf("RT 为 nil 无法发起目录加载时不得空推 PanelModalRev 引发死循环：before=%d after=%d", modalRevBefore, got)
	}
	assertNoReactiveIssues(t, tt)
}

func TestFileTreeRenameDirectoryMigratesDescendantSelectionCursorAnchorAndExpanded(t *testing.T) {
	root := t.TempDir()
	srcDir := filepath.Join(root, "src")
	srcSub := filepath.Join(srcDir, "sub")
	srcFileA := filepath.Join(srcDir, "a.go")
	srcFileB := filepath.Join(srcSub, "b.go")
	siblingDir := filepath.Join(root, "src2")
	siblingFile := filepath.Join(siblingDir, "keep.go")
	libDir := filepath.Join(root, "lib")
	libSub := filepath.Join(libDir, "sub")
	libFileA := filepath.Join(libDir, "a.go")
	libFileB := filepath.Join(libSub, "b.go")

	st := &TabState{RootPath: root}
	st.setDirExpanded(srcDir, true)
	st.setDirExpanded(srcSub, true)
	st.setDirExpanded(siblingDir, true)
	st.SetSelectedPath(srcFileA)
	st.selectedSet().Add(treeNodeKey(srcFileB))
	st.selectedSet().Add(treeNodeKey(siblingFile))

	st.renameNodePath(srcDir, libDir)

	if st.selectedPath() != libFileA {
		t.Fatalf("重命名目录 src -> lib 后游标应迁移至 %q，got=%q", libFileA, st.selectedPath())
	}
	if st.anchorPath != libFileA {
		t.Fatalf("重命名目录 src -> lib 后范围选择锚点应迁移至 %q，got=%q", libFileA, st.anchorPath)
	}
	wantSelected := []string{libFileA, libFileB, siblingFile}
	slices.Sort(wantSelected)
	if got := st.selectedPaths(); !slices.Equal(got, wantSelected) {
		t.Fatalf("重命名目录 src -> lib 后多选集合应迁移子孙且保留无关前缀兄弟：got=%v want=%v", got, wantSelected)
	}
	if !st.isDirExpanded(libDir) || !st.isDirExpanded(libSub) || !st.isDirExpanded(siblingDir) {
		t.Fatalf("重命名目录后展开态应迁移至 lib 与 lib/sub 并保留 src2：expanded=%v", st.expandedPathMap())
	}
	if st.isDirExpanded(srcDir) || st.isDirExpanded(srcSub) {
		t.Fatalf("重命名目录后旧展开键 src/src/sub 应移除：expanded=%v", st.expandedPathMap())
	}
}
