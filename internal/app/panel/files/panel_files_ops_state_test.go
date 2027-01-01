// panel_files_ops_state_test.go 覆盖散聊切换防串会话、新建目录草稿隔离、异步操作取消与句柄预关闭、
// 移动/删除树状态清理、多冲突汇总、预览树实时高亮、Git 状态着色、.gitignore 置灰与监听降级横幅。
package files

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestFilesScratchBarSwitchSessionTargetsCurrentSessionAndLocale(t *testing.T) {
	dataDir := t.TempDir()
	chatRoot := filepath.Join(t.TempDir(), "chats")
	wsA := filepath.Join(chatRoot, workspace.ChatWorkspaceSessionPrefix+"sess-A")
	wsB := filepath.Join(chatRoot, workspace.ChatWorkspaceSessionPrefix+"sess-B")
	for _, d := range []string{wsA, wsB} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	a := &state.App{
		DataDir:   dataDir,
		CurrentID: "sess-A",
		Sessions: []session.Summary{
			{ID: "sess-A", CWD: wsA},
			{ID: "sess-B", CWD: wsB},
		},
	}
	a.Prefs.SetChatWorkspaceRoot(chatRoot)
	var promotedSID, promotedDir string
	st := &TabState{
		ID:       51,
		Owner:    statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-A"},
		RootPath: wsA,
		Roots:    []*FileTreeNode{{Name: "sess-A", Path: wsA, IsDir: true, Loaded: true}},
		Visible:  true,
	}
	h := &Host{
		Deps: Deps{
			PromoteChatWorkspace: func(sid, dir string) {
				promotedSID = sid
				promotedDir = dir
			},
		},
		tabs: map[int]*TabState{51: st},
	}
	ref := statewf.PanelTabRef{ID: 51, Kind: "files", Owner: st.Owner}
	palSig := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))

	tt := ui.NewTesterWith(func() {
		theme.Bind(palSig)
		ui.Current().Root().Style(s.Background(theme.ColorOf(palSig, func(cur theme.Palette) s.Color { return cur.Shell })))
		BuildFilesPane(a, h, ref)
	}, 420, 480, ui.TesterOptions{ReduceMotion: true})
	t.Cleanup(tt.Close)
	tt.Frame()

	m := locales.In("")
	if !tt.HasText(m.FilesScratchWorkspace()) || !tt.HasText(m.FilesPromoteToProject()) {
		t.Fatalf("散聊临时工作区条应使用本地化词条，texts=%v", tt.Texts())
	}

	// 切换到第二个散聊会话 sess-B（ui.Show 保持为 true 不重建子树），再点击「转为项目」，必须命中 sess-B 与 wsB。
	UpdateTabOwner(h, 51, statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-B"})
	RebindTab(a, h, 51, wsB, nil, true)
	tt.Frame()

	if err := tt.Click(m.FilesPromoteToProject()); err != nil {
		t.Fatalf("点击转为项目按钮失败：%v", err)
	}
	tt.Frame()
	if promotedSID != "sess-B" || filepath.Clean(promotedDir) != filepath.Clean(wsB) {
		t.Fatalf("切会话后点击转为项目误操作旧会话：got=(%q, %q) want=(%q, %q)", promotedSID, promotedDir, "sess-B", wsB)
	}
	assertNoReactiveIssues(t, tt)
}

func TestFilesInlineCreateBarIsolatesDraftAcrossDirectorySwitch(t *testing.T) {
	root := t.TempDir()
	dirA := filepath.Join(root, "dirA")
	dirB := filepath.Join(root, "dirB")
	for _, d := range []string{dirA, dirB} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	rootNode := &FileTreeNode{
		Name:   filepath.Base(root),
		Path:   root,
		IsDir:  true,
		Loaded: true,
		Children: []*FileTreeNode{
			{Name: "dirA", Path: dirA, IsDir: true, Loaded: true},
			{Name: "dirB", Path: dirB, IsDir: true, Loaded: true},
		},
	}
	st := &TabState{ID: 52, RootPath: root, Roots: []*FileTreeNode{rootNode}, Visible: true}
	st.setDirExpanded(root, true)
	a := &state.App{}
	h := &Host{tabs: map[int]*TabState{52: st}}
	v := newView(a, h)
	ref := statewf.PanelTabRef{ID: 52, Kind: "files", Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID}}
	palSig := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))

	tt := ui.NewTesterWith(func() {
		theme.Bind(palSig)
		ui.Current().Root().Style(s.Background(theme.ColorOf(palSig, func(cur theme.Palette) s.Color { return cur.Shell })))
		BuildFilesPane(a, h, ref)
	}, 420, 480, ui.TesterOptions{ReduceMotion: true})
	t.Cleanup(tt.Close)
	tt.Frame()

	// 在 dirA 开启新建并输入草稿，未提交时切换至 dirB 开启新建：必须清空旧草稿并建在 dirB。
	st.CreatingFile = true
	st.CreateBaseDir = dirA
	st.NewFileDraft = ""
	a.PanelSignals().BumpFiles()
	tt.Frame()
	if err := tt.Focus(locales.In("").FilesNewPathLabel()); err != nil {
		t.Fatalf("聚焦新建输入框失败：%v", err)
	}
	tt.Type("stale_a.txt")
	tt.Frame()
	if st.NewFileDraft != "stale_a.txt" {
		t.Fatalf("草稿应为 stale_a.txt，got=%q", st.NewFileDraft)
	}

	st.CreateBaseDir = dirB
	st.NewFileDraft = ""
	a.PanelSignals().BumpFiles()
	tt.Frame()
	if err := tt.Focus(locales.In("").FilesNewPathLabel()); err != nil {
		t.Fatalf("切换目录后聚焦新建输入框失败：%v", err)
	}
	tt.Type("fresh_b.txt")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()

	if _, err := os.Stat(filepath.Join(dirB, "fresh_b.txt")); err != nil {
		t.Fatalf("应在 dirB 下创建 fresh_b.txt：%v", err)
	}
	if _, err := os.Stat(filepath.Join(dirB, "stale_a.txtfresh_b.txt")); err == nil {
		t.Fatal("切目录新建不得残留上一个目录的未提交草稿")
	}
	_ = v
	assertNoReactiveIssues(t, tt)
}

func TestFilesRebindAndMoveDeleteCleanTreeStates(t *testing.T) {
	root1 := t.TempDir()
	root2 := t.TempDir()
	srcDir := filepath.Join(root1, "src")
	dstDir := filepath.Join(root1, "dst")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		t.Fatal(err)
	}
	srcFile := filepath.Join(srcDir, "item.go")
	if err := os.WriteFile(srcFile, []byte("package src\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	a := &state.App{}
	h := &Host{}
	v := newView(a, h)
	st := &TabState{ID: 53, RootPath: root1}
	st.setDirExpanded(root1, true)
	st.setDirExpanded(srcDir, true)
	st.SetSelectedPath(srcFile)
	st.SearchScope = srcDir
	st.Clipboard = FileClipboard{Paths: []string{srcFile}, Cut: true}
	st.RenamingPath = srcFile

	// 1. 剪切移动 src -> dst/src 后，所有路径态（选择/游标/展开/SearchScope/RenamingPath）同步改写。
	if !v.moveOrCopyFilePaths(st, []string{srcDir}, dstDir, true, false) {
		t.Fatal("剪切移动目录应成功")
	}
	movedDir := filepath.Join(dstDir, "src")
	movedFile := filepath.Join(movedDir, "item.go")
	if st.selectedPath() != movedFile || !st.isDirExpanded(movedDir) || st.SearchScope != movedDir || st.RenamingPath != movedFile {
		t.Fatalf("移动后树状态未同步改写：sel=%q exp=%v scope=%q ren=%q",
			st.selectedPath(), st.isDirExpanded(movedDir), st.SearchScope, st.RenamingPath)
	}

	// 2. 永久删除 movedDir 后，全部悬空路径态必须清零。
	st.Clipboard = FileClipboard{Paths: []string{movedFile}, Cut: false}
	st.CreatingFile = true
	st.CreateBaseDir = movedDir
	v.requestPermanentDeleteFiles(st, []string{movedDir})
	v.confirmPermanentDeleteFiles()
	if st.selectedPath() != "" || len(st.selectedPaths()) != 0 || st.isDirExpanded(movedDir) ||
		len(st.Clipboard.Paths) != 0 || st.RenamingPath != "" || st.SearchScope != "" || st.CreatingFile {
		t.Fatalf("删除目录后残留悬空状态：sel=%q exp=%v clip=%+v ren=%q scope=%q creating=%v",
			st.selectedPath(), st.isDirExpanded(movedDir), st.Clipboard, st.RenamingPath, st.SearchScope, st.CreatingFile)
	}

	// 3. rebindFilesPanel 切换项目必须清空 SearchScope、新建与重命名态及监听上限提示。
	st.SearchScope = root1
	st.CreatingFile = true
	st.CreateBaseDir = root1
	st.NewFileDraft = "draft.go"
	st.RenamingPath = filepath.Join(root1, "x.go")
	st.RenameDraft = "y.go"
	st.WatchLimitHit = true
	v.rebindFilesPanel(st, root2, nil, false)
	if st.SearchScope != "" || st.CreatingFile || st.CreateBaseDir != "" || st.NewFileDraft != "" ||
		st.RenamingPath != "" || st.RenameDraft != "" || st.WatchLimitHit {
		t.Fatalf("切项目后未清空瞬态字段：scope=%q creating=%v ren=%q watchLimit=%v",
			st.SearchScope, st.CreatingFile, st.RenamingPath, st.WatchLimitHit)
	}
}

func TestFilesAsyncDeletePreClosesHandlesAndDisposeCancelsOp(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "locked.mp4")
	if err := os.WriteFile(target, []byte("video"), 0o600); err != nil {
		t.Fatal(err)
	}

	uiQueue := make(chan func(), 32)
	a := &state.App{
		RT: state.NewRuntime(state.RuntimeOptions{Dispatch: func(fn func()) { uiQueue <- fn }}),
	}
	t.Cleanup(func() { a.RT.Close(time.Second, nil, nil) })

	var closedPaths []string
	h := &Host{
		Deps: Deps{
			ClosePreviewTabsUnder: func(removed []string) {
				// 断言调用时目标文件尚未被后台删除（主线程先同步释放句柄）。
				if _, err := os.Stat(target); err != nil {
					t.Errorf("ClosePreviewTabsUnder 必须在后台删除前于主线程同步执行，但文件已缺失：%v", err)
				}
				closedPaths = append(closedPaths, removed...)
			},
		},
	}
	leaf := NewLeaf(a, h)
	ref := statewf.PanelTabRef{ID: 54, Kind: "files", Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID}}
	if err := leaf.Restore(ref, statewf.PanelRestoreVersionV1, nil); err != nil {
		t.Fatal(err)
	}
	st := h.tab(54)
	st.RootPath = root

	// 1. 确认永久删除：弹窗状态经 Confirms 信号同步就绪；确认后先关预览句柄，再由后台协程删除并 Dispatch 回主线程。
	RequestPermanentDeleteFiles(a, h, st, []string{target})
	if del := a.MainWindow().Confirms.PeekFileDelete(); del == nil || !slices.Equal(del.Paths, []string{target}) {
		t.Fatalf("请求永久删除后 Confirms.FileDelete 应同步写入目标路径：got=%+v", del)
	}
	ConfirmPermanentDeleteFiles(a, h)
	if !slices.Equal(closedPaths, []string{target}) {
		t.Fatalf("确认删除后必须先同步关闭预览句柄：got=%v want=%v", closedPaths, []string{target})
	}
	waitDispatchCallback(t, uiQueue, "async permanent delete finish")()
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("异步永久删除完成后文件应消失：err=%v", err)
	}

	// 2. Dispose 取消在途操作上下文。
	opID, opCtx := st.beginOp(kit.EnsureLifeCtx(&st.lifeCtx, &st.lifeCancel, a.RT.LifeContext()))
	if opID == 0 || opCtx.Err() != nil {
		t.Fatal("beginOp 应分配活跃上下文")
	}
	leaf.Dispose(54)
	select {
	case <-opCtx.Done():
	case <-time.After(time.Second):
		t.Fatal("Leaf.Dispose 必须取消所有在途异步文件操作上下文")
	}
}

func TestFilesDropCopyExtraRootsOnlyAndMultiConflictDialog(t *testing.T) {
	extraDir := t.TempDir()
	srcDir := t.TempDir()
	f1 := filepath.Join(srcDir, "a.txt")
	f2 := filepath.Join(srcDir, "b.txt")
	for _, p := range []string{f1, f2} {
		if err := os.WriteFile(p, []byte("new"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"a.txt", "b.txt"} {
		if err := os.WriteFile(filepath.Join(extraDir, name), []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// 仅配置 ExtraRoots（RootPath 为空）时 HandleFilesDropCopy 也必须生效并汇总全部 2 个冲突项。
	a := &state.App{}
	st := &TabState{ID: 55, RootPath: "", ExtraRoots: []string{extraDir}}
	h := &Host{tabs: map[int]*TabState{55: st}}
	if !HandleFilesDropCopy(a, h, st, []string{f1, f2}) {
		t.Fatal("仅 ExtraRoots 场景 HandleFilesDropCopy 应正常触发")
	}
	gotNames := h.peekConfirmConflictNames(state.MainWindowID)
	if !slices.Equal(gotNames, []string{"a.txt", "b.txt"}) {
		t.Fatalf("批量同名冲突应汇总全部冲突项：got=%v", gotNames)
	}

	palSig := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))
	tt := ui.NewTesterWith(func() {
		theme.Bind(palSig)
		ui.Current().Root().Style(s.Background(theme.ColorOf(palSig, func(cur theme.Palette) s.Color { return cur.Shell })))
		BuildFilesConfirmDialogs(a, h)
	}, 520, 360, ui.TesterOptions{ReduceMotion: true})
	t.Cleanup(tt.Close)
	tt.Frame()

	joined := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(joined, "a.txt") || !strings.Contains(joined, "b.txt") {
		t.Fatalf("多文件冲突确认框必须同时展示所有冲突文件名，texts=%q", joined)
	}
	if err := tt.Click(locales.In("").FilesConflictReplace()); err != nil {
		t.Fatalf("点击替换按钮失败：%v", err)
	}
	tt.Frame()
	for _, name := range []string{"a.txt", "b.txt"} {
		body, err := os.ReadFile(filepath.Join(extraDir, name))
		if err != nil || string(body) != "new" {
			t.Fatalf("确认替换后 %s 应更新为 new：body=%q err=%v", name, string(body), err)
		}
	}
	assertNoReactiveIssues(t, tt)
}

func TestFilesPreviewPopoverUpdatesCurrentHighlightOnFileSwitch(t *testing.T) {
	root := t.TempDir()
	fileA := filepath.Join(root, "a.go")
	fileB := filepath.Join(root, "b.go")
	for _, p := range []string{fileA, fileB} {
		if err := os.WriteFile(p, []byte("package demo\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	st := &TabState{
		RootPath: root,
		Roots: []*FileTreeNode{{
			Name:   filepath.Base(root),
			Path:   root,
			IsDir:  true,
			Loaded: true,
			Children: []*FileTreeNode{
				{Name: "a.go", Path: fileA},
				{Name: "b.go", Path: fileB},
			},
		}},
		isPreviewTree: true,
	}
	st.setDirExpanded(root, true)
	st.setPreviewOpenPath(fileA)

	a := &state.App{}
	h := &Host{previewTrees: map[string]*TabState{"pop-1": st}}
	palSig := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))
	tt := ui.NewTesterWith(func() {
		theme.Bind(palSig)
		ui.Current().Root().Style(s.Background(theme.ColorOf(palSig, func(cur theme.Palette) s.Color { return cur.Shell })))
		BuildPreviewFileTree(a, h, "pop", "pop-1", fileA, nil)
	}, 320, 360, ui.TesterOptions{ReduceMotion: true})
	t.Cleanup(tt.Close)
	tt.Frame()

	if got := st.previewOpenPathSig("").Peek(); got != fileA {
		t.Fatalf("初始预览高亮路径应为 %q，got=%q", fileA, got)
	}
	// 切换当前预览文件为 fileB 后，已挂载下拉树应实时响应更新预览高亮信号。
	PreparePreviewFileTree(a, h, "pop-1", root, nil, fileB)
	tt.Frame()
	if got := st.previewOpenPathSig("").Peek(); got != fileB {
		t.Fatalf("切换预览文件后下拉树当前高亮信号应实时更新为 %q，got=%q", fileB, got)
	}
	assertNoReactiveIssues(t, tt)
}

func TestFilesGitStatusGitignoreDimmingWatchLimitAndDragNoPanelRev(t *testing.T) {
	root := t.TempDir()
	srcDir := filepath.Join(root, "src")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("*.log\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	modFile := filepath.Join(srcDir, "mod.go")
	newFile := filepath.Join(root, "new.go")
	ignFile := filepath.Join(root, "debug.log")
	for _, p := range []string{modFile, newFile, ignFile} {
		if err := os.WriteFile(p, []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	uiQueue := make(chan func(), 32)
	a := &state.App{
		RT: state.NewRuntime(state.RuntimeOptions{Dispatch: func(fn func()) { uiQueue <- fn }}),
	}
	t.Cleanup(func() { a.RT.Close(time.Second, nil, nil) })

	rootNode := &FileTreeNode{Name: filepath.Base(root), Path: root, IsDir: true}
	st := &TabState{ID: 56, RootPath: root, Roots: []*FileTreeNode{rootNode}, Visible: true, TreeGen: 1}
	st.setDirExpanded(root, true)
	st.setDirExpanded(srcDir, true)
	h := &Host{tabs: map[int]*TabState{56: st}}
	v := newView(a, h)

	// 1. 后台加载目录同步标记 .gitignore Ignored 状态（零渲染期磁盘 IO）。
	v.loadFileTreeDir(st, rootNode, st.expandedPathMap())
	waitDispatchCallback(t, uiQueue, "load root with gitignore")()
	waitDispatchCallback(t, uiQueue, "load src with gitignore")()

	if n := st.nodeForPath(ignFile); n == nil || !n.Ignored {
		t.Fatalf("debug.log 应在后台加载阶段标记 Ignored=true：node=%+v", n)
	}
	if n := st.nodeForPath(newFile); n == nil || n.Ignored {
		t.Fatalf("new.go 不应标记为 Ignored：node=%+v", n)
	}

	// 2. 提交 Git 状态并验证文件与祖先目录着色映射，以及 ErrWatchLimit 降级横幅展示。
	gen := a.BeginGitStatusProbe(root, false)
	a.CommitGitStatus(root, gen, gitutil.Status{
		IsRepo: true,
		Root:   root,
		Changes: []gitutil.FileChange{
			{Path: "src/mod.go", WorkTree: 'M', Unstaged: true},
			{Path: "new.go", WorkTree: '?', Untracked: true, Unstaged: true},
		},
	})
	decor := v.collectGitDecorations([]string{root})
	if decor.statusFor(modFile) != fileGitModified || decor.statusFor(srcDir) != fileGitModified || decor.statusFor(newFile) != fileGitAdded {
		t.Fatalf("Git 状态着色映射异常：mod=%v src=%v new=%v", decor.statusFor(modFile), decor.statusFor(srcDir), decor.statusFor(newFile))
	}

	v.handleWatchError(st, st.WatchGen, root, mygo.ErrWatchLimit, a.RT.DispatchFn())
	waitDispatchCallback(t, uiQueue, "watch limit degrade")()
	if !st.WatchLimitHit {
		t.Fatal("遇 ErrWatchLimit 应置位 WatchLimitHit 非阻塞提示态")
	}

	ref := statewf.PanelTabRef{ID: 56, Kind: "files", Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID}}
	palSig := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))
	tt := ui.NewTesterWith(func() {
		theme.Bind(palSig)
		ui.Current().Root().Style(s.Background(theme.ColorOf(palSig, func(cur theme.Palette) s.Color { return cur.Shell })))
		BuildFilesPane(a, h, ref)
	}, 420, 480, ui.TesterOptions{ReduceMotion: true})
	t.Cleanup(tt.Close)
	tt.Frame()

	if !tt.HasText(locales.In("").FilesWatchLimitBanner()) {
		t.Fatalf("遇 ErrWatchLimit 应展示非阻塞提示横幅，texts=%v", tt.Texts())
	}
	if !tt.HasText("M") || !tt.HasText("U") {
		t.Fatalf("Git 状态变更文件应展示对应状态徽标，texts=%v", tt.Texts())
	}

	// 3. 拖拽悬停目录变更仅写独立 dragHoverDirSig，绝不触发全局 FilesRev 刷新。
	revBefore := a.PanelSignals().FilesRev.Peek()
	st.DragActivePath = newFile
	st.DragSourcePaths = []string{newFile}
	v.applyFileTreeDrag(nil, st, st.nodeForPath(srcDir), FileTreeDragSample{ActiveRendered: true, Held: true})
	if st.DragHoverDir != srcDir || st.dragHoverDirSig().Peek() != srcDir {
		t.Fatalf("拖拽悬停应更新 dragHoverDir 信号：field=%q sig=%q", st.DragHoverDir, st.dragHoverDirSig().Peek())
	}
	v.applyFileTreeDrag(nil, st, nil, FileTreeDragSample{ActiveRendered: true, Canceled: true})
	if a.PanelSignals().FilesRev.Peek() != revBefore {
		t.Fatalf("拖拽悬停变更与取消不应再调用 notifyPanel 递增 FilesRev：before=%d after=%d", revBefore, a.PanelSignals().FilesRev.Peek())
	}
	assertNoReactiveIssues(t, tt)
}
