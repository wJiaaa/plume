// panel_files_ui_test.go 验证文件树面板、预览下拉文件树、内联新建/重命名、删除确认、后台刷新保焦与拖悬展开取消（零响应违规）。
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
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func assertNoReactiveIssues(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("发现未追踪信号读取 Untracked: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("发现绑定/视图内非法写信号 OwnedWrites: %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("发现静态无依赖副作用 StaticEffects: %v", se)
	}
}

func TestFilesPaneTreeCreateRenameConfirmAndPreviewTree(t *testing.T) {
	root := t.TempDir()
	subDir := filepath.Join(root, "pkg")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mainFile := filepath.Join(root, "main.go")
	subFile := filepath.Join(subDir, "util.go")
	if err := os.WriteFile(mainFile, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(subFile, []byte("package pkg\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	subNode := &FileTreeNode{
		Name:   "pkg",
		Path:   subDir,
		IsDir:  true,
		Loaded: true,
		Children: []*FileTreeNode{
			{Name: "util.go", Path: subFile, IsDir: false},
		},
	}
	rootNode := &FileTreeNode{
		Name:   filepath.Base(root),
		Path:   root,
		IsDir:  true,
		Loaded: true,
		Children: []*FileTreeNode{
			subNode,
			{Name: "main.go", Path: mainFile, IsDir: false},
		},
	}
	st := &TabState{
		ID:       1,
		RootPath: root,
		Roots:    []*FileTreeNode{rootNode},
		Visible:  true,
	}
	st.setDirExpanded(root, true)
	ref := statewf.PanelTabRef{
		ID:    1,
		Kind:  "files",
		Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID},
	}

	var openedPath, pickedPath string
	a := &state.App{}
	h := &Host{
		Deps: Deps{
			OpenFilePreview: func(fp string) { openedPath = fp },
		},
		tabs:         map[int]*TabState{1: st},
		previewTrees: map[string]*TabState{"prev-1": st},
	}
	p := theme.Compute(false, s.Hex("#3b82f6"), 0.5)
	p.Reduced = true

	tt := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(320), s.Height(s.Fill)).Children(func() {
				BuildFilesPane(a, h, ref)
			})
			ui.Column().Style(s.Width(280), s.Height(s.Fill)).Children(func() {
				BuildPreviewFileTree(a, h, "prev-tree", "prev-1", mainFile, func(path string) { pickedPath = path })
			})
		})
		BuildFilesConfirmDialogs(a, h)
	}, 640, 520)
	tt.Frame()
	tt.Frame()

	// 1. 点击子目录展开并显现子节点，点击文件触发预览回调。
	if !tt.HasText("main.go") {
		t.Fatalf("文件树应显示 main.go，texts=%v", tt.Texts())
	}
	if err := tt.Click("main.go"); err != nil {
		t.Fatalf("点击 main.go 失败: %v", err)
	}
	tt.Frame()
	if openedPath != mainFile && pickedPath != mainFile {
		t.Fatalf("点击文件应触发预览或选中回调：opened=%q picked=%q", openedPath, pickedPath)
	}
	if err := tt.Click("pkg"); err != nil {
		t.Fatalf("点击目录 pkg 失败: %v", err)
	}
	tt.Frame()
	if !st.isDirExpanded(subDir) || !tt.HasText("util.go") {
		t.Fatalf("展开目录 pkg 后应显示 util.go：open=%v texts=%v", st.isDirExpanded(subDir), tt.Texts())
	}

	// 2. 点击工具栏「新建文件」按钮：当前选中目录为 pkg，输入文件名并回车应在 pkg 下创建 hello.txt。
	m := locales.In("")
	if err := tt.Click(m.FilesNewFileLabel()); err != nil {
		t.Fatalf("点击新建文件按钮失败: %v", err)
	}
	tt.Frame()
	tt.Type("hello.txt")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	createdFile := filepath.Join(subDir, "hello.txt")
	if _, err := os.Stat(createdFile); err != nil {
		t.Fatalf("回车后应在选中目录 pkg 下创建 hello.txt: %v", err)
	}

	// 3. 触发内联重命名：把 main.go 改名为 app.go。
	StartFilesRename(a, h, st, mainFile)
	tt.Frame()
	if err := tt.Focus(m.FilesRenameLabel()); err != nil {
		t.Fatalf("聚焦内联重命名输入框失败: %v", err)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("app.go")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	renamedFile := filepath.Join(root, "app.go")
	if _, err := os.Stat(renamedFile); err != nil {
		t.Fatalf("内联重命名回车后应生成 app.go: %v", err)
	}

	// 4. 弹出永久删除确认框（不依赖 FileDeleteConfirmState.St）并点击确认删除刚创建的 hello.txt。
	RequestPermanentDeleteFiles(a, h, st, []string{createdFile})
	if dc := a.MainWindow().Confirms.PeekFileDelete(); dc == nil || len(dc.Paths) != 1 {
		t.Fatalf("FileDelete 确认框状态异常：%+v", dc)
	}
	if h.confirmDeleteTabs[state.MainWindowID] != 1 {
		t.Fatalf("Host 应按 windowID 记录待删除确认 tabID=1，got=%d", h.confirmDeleteTabs[state.MainWindowID])
	}
	tt.Frame()
	if err := tt.Click(m.FilesDeletePermanentLabel()); err != nil {
		t.Fatalf("点击永久删除确认按钮失败: %v", err)
	}
	tt.Frame()
	if _, err := os.Stat(createdFile); !os.IsNotExist(err) {
		t.Fatalf("确认永久删除后 hello.txt 应被移除，err=%v", err)
	}

	assertNoReactiveIssues(t, tt)
}

func TestFilesTreeBaseKeyboardNavigationAndA11y(t *testing.T) {
	root := t.TempDir()
	subDir := filepath.Join(root, "pkg")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	subFile := filepath.Join(subDir, "util.go")
	mainFile := filepath.Join(root, "main.go")
	for _, fp := range []string{subFile, mainFile} {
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
			{Name: "util.go", Path: subFile, IsDir: false},
		},
	}
	rootNode := &FileTreeNode{
		Name:   filepath.Base(root),
		Path:   root,
		IsDir:  true,
		Loaded: true,
		Children: []*FileTreeNode{
			subNode,
			{Name: "main.go", Path: mainFile, IsDir: false},
		},
	}
	st := &TabState{
		ID:       9,
		RootPath: root,
		Roots:    []*FileTreeNode{rootNode},
		Visible:  true,
	}
	st.setDirExpanded(root, true)
	ref := statewf.PanelTabRef{ID: 9, Kind: "files", Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID}}
	var openedPath string
	a := &state.App{}
	h := &Host{
		Deps: Deps{
			OpenFilePreview: func(fp string) { openedPath = fp },
		},
		tabs: map[int]*TabState{9: st},
	}
	p := theme.Compute(false, s.Hex("#3b82f6"), 0.5)
	p.Reduced = true

	tt := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildFilesPane(a, h, ref)
	}, 420, 480)
	defer tt.Close()
	tt.Frame()

	// 验证 TreeBase 原生无障碍树层级与可展开属性。
	if node, ok := tt.AccessByRole(ui.RoleTreeItem, "pkg"); !ok || node.Level != 2 || !node.Expandable || node.Expanded {
		t.Fatalf("pkg 的 TreeItem 无障碍属性异常: ok=%v node=%+v", ok, node)
	}

	// 点击根节点选中后，使用 TreeBase 原生键盘导航：Down→pkg，Right 展开 pkg，Right→util.go，Enter 预览，Left→pkg，Left 折叠。
	if err := tt.Click("main.go"); err != nil {
		t.Fatalf("点击 main.go 失败: %v", err)
	}
	tt.Frame()
	if st.selectedPath() != mainFile {
		t.Fatalf("点击 main.go 后应选中 main.go，got=%q", st.selectedPath())
	}

	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if st.selectedPath() != subDir {
		t.Fatalf("KeyUp 应移至 pkg，got=%q", st.selectedPath())
	}

	// 验证焦点已归位到单停点 TreeBase：此时按 Enter 应展开 pkg 而非误触发旧行 main.go 的点击。
	openedPath = ""
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if openedPath != "" {
		t.Fatalf("在 pkg 行按 Enter 不应误触发旧行 main.go 预览，got=%q", openedPath)
	}
	if !st.isDirExpanded(subDir) || !tt.HasText("util.go") {
		t.Fatalf("在 pkg 行按 Enter 应展开目录：open=%v texts=%v", st.isDirExpanded(subDir), tt.Texts())
	}
	// 再按一次 Left 折叠，验证 KeyRight 也能正常展开。
	tt.Key(0, ui.KeyLeft)
	tt.Frame()
	if st.isDirExpanded(subDir) {
		t.Fatal("KeyLeft 应先折叠 pkg")
	}

	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if !st.isDirExpanded(subDir) || !tt.HasText("util.go") {
		t.Fatalf("KeyRight 应展开 pkg 并显现 util.go: open=%v texts=%v", st.isDirExpanded(subDir), tt.Texts())
	}
	if node, ok := tt.AccessByRole(ui.RoleTreeItem, "pkg"); !ok || !node.Expanded {
		t.Fatalf("展开 pkg 后 TreeItem.Expanded 应为 true: ok=%v node=%+v", ok, node)
	}

	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if st.selectedPath() != subFile {
		t.Fatalf("再次 KeyRight 应进入子节点 util.go，got=%q", st.selectedPath())
	}

	tt.Key(0, ui.KeyLeft)
	tt.Frame()
	if st.selectedPath() != subDir {
		t.Fatalf("子节点按 KeyLeft 应回到父目录 pkg，got=%q", st.selectedPath())
	}

	tt.Key(0, ui.KeyLeft)
	tt.Frame()
	if st.isDirExpanded(subDir) {
		t.Fatalf("已展开目录按 KeyLeft 应折叠 pkg")
	}

	// 按 Down 回到 main.go 并回车触发预览。
	openedPath = ""
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if st.selectedPath() != mainFile {
		t.Fatalf("折叠后 KeyDown 应选中 main.go，got=%q", st.selectedPath())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if openedPath != mainFile {
		t.Fatalf("树焦点下按 Enter 应触发文件预览，got=%q", openedPath)
	}

	assertNoReactiveIssues(t, tt)
}

func TestFilesBackgroundRefreshPreservesInlineRenameInput(t *testing.T) {
	root := t.TempDir()
	mainFile := filepath.Join(root, "main.go")
	otherFile := filepath.Join(root, "other.go")
	siblingFile := filepath.Join(root, "new_sibling.go")
	for _, fp := range []string{mainFile, otherFile} {
		if err := os.WriteFile(fp, []byte("package demo\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	rootNode := &FileTreeNode{
		Name:   filepath.Base(root),
		Path:   root,
		IsDir:  true,
		Loaded: true,
		Children: []*FileTreeNode{
			{Name: "main.go", Path: mainFile},
			{Name: "other.go", Path: otherFile},
		},
	}
	st := &TabState{
		ID:       1,
		RootPath: root,
		Roots:    []*FileTreeNode{rootNode},
		Visible:  true,
	}
	st.setDirExpanded(root, true)
	ref := statewf.PanelTabRef{ID: 1, Kind: "files"}
	a := &state.App{}
	h := &Host{tabs: map[int]*TabState{1: st}}

	lightPal := theme.Compute(false, theme.AccentBlue, 0.5)
	darkPal := theme.Compute(true, theme.AccentBlue, 0.5)
	var palSig *ui.Signal[theme.Palette]

	tt := ui.NewTesterWith(func() {
		palSig = ui.NewSignal(lightPal)
		theme.Bind(palSig)
		ui.Current().Root().Style(s.Background(theme.ColorOf(palSig, func(cur theme.Palette) s.Color { return cur.Shell })))
		BuildFilesPane(a, h, ref)
	}, 420, 480, ui.TesterOptions{ReduceMotion: true})
	tt.Frame()

	// 1. 启动 main.go 内联重命名，AutoFocus 聚焦并先输入前半段草稿。
	StartFilesRename(a, h, st, mainFile)
	tt.Frame()
	if !st.RenameInput.Valid() {
		t.Fatal("启动重命名后应挂载 RenameInput 元素")
	}
	origInput := st.RenameInput
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("renamed")
	tt.Frame()
	if st.RenameDraft != "renamed" {
		t.Fatalf("重命名草稿应为 renamed，got=%q", st.RenameDraft)
	}

	// 2. 模拟后台目录刷新：整组替换 rootNode.Children 为全新 *FileTreeNode 指针并插入新兄弟节点。
	rootNode.Children = []*FileTreeNode{
		{Name: "main.go", Path: mainFile},
		{Name: "new_sibling.go", Path: siblingFile},
		{Name: "other.go", Path: otherFile},
	}
	a.PanelSignals().BumpFiles()
	tt.Frame()

	if st.RenamingPath != mainFile {
		t.Fatalf("后台刷新后应仍处于 main.go 重命名态，got=%q", st.RenamingPath)
	}
	if st.RenameInput != origInput {
		t.Fatal("后台刷新替换节点指针不应销毁并重建正在编辑的内联重命名输入框")
	}
	if !tt.HasText("new_sibling.go") {
		t.Fatalf("后台刷新新增的兄弟文件应正常显现，texts=%v", tt.Texts())
	}

	// 3. 继续打字应落在同一聚焦输入框内，不丢焦不清空。
	tt.Type("_v2.go")
	tt.Frame()
	if st.RenameDraft != "renamed_v2.go" {
		t.Fatalf("刷新后继续输入应追加到同一重命名输入框，got=%q", st.RenameDraft)
	}

	palSig.Set(darkPal)
	tt.Frame()
	assertNoReactiveIssues(t, tt)
}

func TestFilesDragHoverCancelPreventsStaleExpand(t *testing.T) {
	root := t.TempDir()
	subDir := filepath.Join(root, "folder")
	fileA := filepath.Join(root, "a.txt")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileA, []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}

	subNode := &FileTreeNode{Name: "folder", Path: subDir, IsDir: true, Loaded: true}
	fileNode := &FileTreeNode{Name: "a.txt", Path: fileA, IsDir: false}
	rootNode := &FileTreeNode{
		Name:     filepath.Base(root),
		Path:     root,
		IsDir:    true,
		Loaded:   true,
		Children: []*FileTreeNode{subNode, fileNode},
	}
	st := &TabState{
		ID:       2,
		RootPath: root,
		Roots:    []*FileTreeNode{rootNode},
		Visible:  true,
	}
	st.setDirExpanded(root, true)
	ref := statewf.PanelTabRef{ID: 2, Kind: "files"}
	a := &state.App{}
	h := &Host{tabs: map[int]*TabState{2: st}}
	v := newView(a, h)

	rows := []FlatFileRow{
		{Key: "node:" + root, Kind: FlatFileNode, Depth: 0, IsRoot: true, Node: rootNode},
		{Key: "node:" + subDir, Kind: FlatFileNode, Depth: 1, Node: subNode},
		{Key: "node:" + fileA, Kind: FlatFileNode, Depth: 1, Node: fileNode},
	}
	rects := map[string]ui.Rect{
		subDir: {X: 10, Y: 40, W: 200, H: 26},
		fileA:  {X: 10, Y: 70, W: 200, H: 26},
	}

	triggerHover := ui.NewSignal(0)
	lightPal := theme.Compute(false, theme.AccentBlue, 0.5)
	var palSig *ui.Signal[theme.Palette]

	tt := ui.NewTesterWith(func() {
		palSig = ui.NewSignal(lightPal)
		theme.Bind(palSig)
		ui.Current().Root().Style(s.Background(theme.ColorOf(palSig, func(cur theme.Palette) s.Color { return cur.Shell })))
		BuildFilesPane(a, h, ref)
		first := true
		ui.Watch(triggerHover.Get, func(step, _ int) {
			if first {
				first = false
				return
			}
			switch step {
			case 1:
				// 悬停在未展开的 folder 上，挂起 600ms 展开定时器。
				st.DragActivePath = fileA
				st.DragSourcePaths = []string{fileA}
				v.finalizeFileTreeDrag(ui.Current(), st, rows, rects, FileTreeDragSample{
					ActiveRendered: true, Held: true, PtrX: 40, PtrY: 50,
				})
			case 2:
				// 拖离全部行，应立刻取消 600ms 定时器。
				v.finalizeFileTreeDrag(ui.Current(), st, rows, rects, FileTreeDragSample{
					ActiveRendered: true, Held: true, PtrX: 40, PtrY: 300,
				})
			case 3:
				// 再次悬停后调用 ResetFilesDragState，同样取消定时器。
				st.DragActivePath = fileA
				st.DragSourcePaths = []string{fileA}
				v.finalizeFileTreeDrag(ui.Current(), st, rows, rects, FileTreeDragSample{
					ActiveRendered: true, Held: true, PtrX: 40, PtrY: 50,
				})
				ResetFilesDragState(st)
			}
		})
	}, 420, 480, ui.TesterOptions{ReduceMotion: true})
	tt.Frame()

	// 场景 1：悬停 300ms 后拖离，再推进 700ms，目录绝不能被旧定时器误展开。
	triggerHover.Set(1)
	tt.Frame()
	if st.DragHoverDir != subDir || st.DragHoverCancel == nil {
		t.Fatalf("悬停折叠目录后应记录 DragHoverDir 与 DragHoverCancel：dir=%q cancel=%v", st.DragHoverDir, st.DragHoverCancel != nil)
	}
	tt.Advance(300 * time.Millisecond)
	if st.isDirExpanded(subDir) {
		t.Fatal("悬停 300ms（未满 600ms）时不应提前展开目录")
	}
	triggerHover.Set(2)
	tt.Frame()
	if st.DragHoverDir != "" || st.DragHoverCancel != nil {
		t.Fatalf("拖离行后应清空 DragHoverDir 并取消定时器：dir=%q cancel=%v", st.DragHoverDir, st.DragHoverCancel != nil)
	}
	tt.Advance(700 * time.Millisecond)
	if st.isDirExpanded(subDir) {
		t.Fatal("已取消的 600ms 拖悬定时器到期后不得误展开目录")
	}

	// 场景 2：悬停后直接 ResetFilesDragState，再推进 700ms 同样不误展开。
	triggerHover.Set(3)
	tt.Frame()
	if st.DragHoverCancel != nil {
		t.Fatal("ResetFilesDragState 后 DragHoverCancel 应已清空")
	}
	tt.Advance(700 * time.Millisecond)
	if st.isDirExpanded(subDir) {
		t.Fatal("ResetFilesDragState 取消定时器后目录不得误展开")
	}

	assertNoReactiveIssues(t, tt)
}
