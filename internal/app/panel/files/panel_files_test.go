// panel_files_test.go 覆盖文件树异步目录加载的代次归属、收起后刷新防 Loading 卡死及新代次在途加载隔离。
package files

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"plume/internal/app/state"
	"plume/internal/infra/locales"
)

func waitDispatchCallback(t *testing.T, ch <-chan func(), label string) func() {
	t.Helper()
	select {
	case cb := <-ch:
		return cb
	case <-time.After(3 * time.Second):
		t.Fatalf("等待主线程回调超时：%s", label)
		return nil
	}
}

func TestFileTreeCollapsedSlowLoadDoesNotStickAfterWatcherRefresh(t *testing.T) {
	rootDir := t.TempDir()
	subDir := filepath.Join(rootDir, "slow-sub")
	nestedDir := filepath.Join(subDir, "deep")
	if err := os.MkdirAll(nestedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	subFile := filepath.Join(subDir, "inside.txt")
	if err := os.WriteFile(subFile, []byte("ok\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	uiQueue := make(chan func(), 32)
	a := &state.App{
		RT: state.NewRuntime(state.RuntimeOptions{Dispatch: func(fn func()) {
			uiQueue <- fn
		}}),
	}
	t.Cleanup(func() { a.RT.Close(time.Second, nil, nil) })

	v := newView(a, &Host{})
	rootNode := &FileTreeNode{Name: filepath.Base(rootDir), Path: rootDir, IsDir: true}
	st := &TabState{
		RootPath: rootDir,
		Roots:    []*FileTreeNode{rootNode},
		TreeGen:  1,
	}
	st.setDirExpanded(rootDir, true)

	// 1. 首次加载根目录，得到未展开且未加载的子目录 slow-sub。
	v.loadFileTreeDir(st, rootNode, st.expandedPathMap())
	waitDispatchCallback(t, uiQueue, "initial root load")()

	subNode := findFileTreeNode(st.Roots, subDir)
	if subNode == nil || subNode.Loaded || subNode.Loading {
		t.Fatalf("初始子目录状态异常：sub=%+v", subNode)
	}

	// 2. 用户展开 slow-sub 发起慢加载（TreeGen=1），在旧 goroutine 回调到达前用户又将其收起。
	st.setDirExpanded(subDir, true)
	v.loadFileTreeDir(st, subNode, nil)
	if !subNode.Loading {
		t.Fatal("展开未加载目录后应置位 Loading=true")
	}
	staleSubLoadCB := waitDispatchCallback(t, uiQueue, "stale slow-sub load")
	st.setDirExpanded(subDir, false)

	// 3. 文件监听触发刷新：递增 TreeGen=2，仅重拉仍展开的 rootNode。
	v.refreshFilesPanel(st)
	if st.TreeGen != 2 {
		t.Fatalf("refreshFilesPanel 应递增 TreeGen 至 2，got=%d", st.TreeGen)
	}
	refreshRootCB := waitDispatchCallback(t, uiQueue, "refresh root load")

	// 4. 旧代次 slow-sub 回调迟到早退，随后新代次 root 刷新回调完成并通过 prevByPath 复用折叠的 subNode。
	staleSubLoadCB()
	refreshRootCB()

	reusedSub := findFileTreeNode(st.Roots, subDir)
	if reusedSub != subNode {
		t.Fatalf("刷新应通过 prevByPath 复用原有子目录节点指针")
	}
	if reusedSub.Loading {
		t.Fatal("折叠子目录在旧代次早退并经新代次复用后不得滞留 Loading=true")
	}

	// 5. 用户再次展开 slow-sub：collectFlatTreeRows 必须判定需要加载（不再永久卡死在 Loading 行）。
	st.setDirExpanded(subDir, true)
	rows, needLoad := collectFlatTreeRows(st, locales.In(""), false)
	for _, r := range rows {
		if r.Kind == flatFileLoading {
			t.Fatalf("再次展开折叠目录前不应残留 Loading 占位行：rows=%+v", rows)
		}
	}
	if len(needLoad) != 1 || needLoad[0] != reusedSub {
		t.Fatalf("再次展开折叠目录必须重新触发加载：needLoad=%+v", needLoad)
	}

	// 6. 实际重新加载后应正常展示 inside.txt 且清零 Loading。
	v.loadFileTreeDir(st, reusedSub, nil)
	waitDispatchCallback(t, uiQueue, "re-expanded slow-sub load")()
	if reusedSub.Loading || !reusedSub.Loaded || findFileTreeNode(st.Roots, subFile) == nil {
		t.Fatalf("重新展开加载完成后应呈现子文件：loading=%v loaded=%v children=%d", reusedSub.Loading, reusedSub.Loaded, len(reusedSub.Children))
	}
}

func TestFileTreeLoadingGenerationProtectsActiveLoadAndClearsStaleSubtree(t *testing.T) {
	rootDir := t.TempDir()
	parentDir := filepath.Join(rootDir, "parent")
	deepDir := filepath.Join(parentDir, "deep")
	if err := os.MkdirAll(deepDir, 0o755); err != nil {
		t.Fatal(err)
	}

	uiQueue := make(chan func(), 32)
	a := &state.App{
		RT: state.NewRuntime(state.RuntimeOptions{Dispatch: func(fn func()) {
			uiQueue <- fn
		}}),
	}
	t.Cleanup(func() { a.RT.Close(time.Second, nil, nil) })

	v := newView(a, &Host{})
	rootNode := &FileTreeNode{Name: filepath.Base(rootDir), Path: rootDir, IsDir: true}
	st := &TabState{
		RootPath: rootDir,
		Roots:    []*FileTreeNode{rootNode},
		TreeGen:  1,
	}
	st.setDirExpanded(rootDir, true)
	st.setDirExpanded(parentDir, true)

	// 初始展开 root -> parent，并启动 deep 的 gen=1 慢加载。
	v.loadFileTreeDir(st, rootNode, st.expandedPathMap())
	waitDispatchCallback(t, uiQueue, "root gen=1")()
	parentNode := findFileTreeNode(st.Roots, parentDir)
	if parentNode == nil {
		t.Fatal("未加载出 parent 目录")
	}
	waitDispatchCallback(t, uiQueue, "parent gen=1")()
	deepNode := findFileTreeNode(st.Roots, deepDir)
	if deepNode == nil {
		t.Fatal("未加载出 deep 目录")
	}

	st.setDirExpanded(deepDir, true)
	v.loadFileTreeDir(st, deepNode, nil)
	staleDeepCB := waitDispatchCallback(t, uiQueue, "deep gen=1")

	// 场景 A：用户收起外层 parent 后，经外部递增 TreeGen（模拟预览下拉树刷新）仅重拉 root。
	// 旧代次 deep 的回调尚未执行，root 刷新通过 prevByPath 复用 parent 时必须递归清掉子树滞留的旧代次 Loading。
	st.setDirExpanded(parentDir, false)
	st.TreeGen++
	v.loadFileTreeDir(st, rootNode, map[string]bool{rootDir: true})
	waitDispatchCallback(t, uiQueue, "root gen=2")()

	if deepNode.Loading {
		t.Fatal("prevByPath 复用折叠父节点时必须清理其子树中归属旧代次的滞留 Loading")
	}

	// 场景 B：在 gen=2 下立即重新加载 deep，随后 gen=1 的过期回调才到达主线程。
	// 过期回调不得误清当前 gen=2 正在进行的 Loading 状态。
	st.setDirExpanded(deepDir, true)
	v.loadFileTreeDir(st, deepNode, nil)
	activeDeepCB := waitDispatchCallback(t, uiQueue, "deep gen=2")
	if !deepNode.Loading {
		t.Fatal("gen=2 新加载发起后 deepNode.Loading 应为 true")
	}

	staleDeepCB()
	if !deepNode.Loading {
		t.Fatal("旧代次过期回调早退时不得误清当前代次活跃的 Loading 状态")
	}

	activeDeepCB()
	if deepNode.Loading || !deepNode.Loaded {
		t.Fatalf("当前代次加载完成后应清零 Loading 并置位 Loaded：loading=%v loaded=%v", deepNode.Loading, deepNode.Loaded)
	}

	// 场景 C：无续接加载任务时，外部递增 TreeGen 后旧代次回调早退必须清掉自身滞留 Loading，且不改写内容。
	otherDir := filepath.Join(rootDir, "other")
	if err := os.MkdirAll(otherDir, 0o755); err != nil {
		t.Fatal(err)
	}
	otherNode := &FileTreeNode{Name: "other", Path: otherDir, IsDir: true}
	st.setDirExpanded(otherDir, true)
	v.loadFileTreeDir(st, otherNode, nil)
	staleOtherCB := waitDispatchCallback(t, uiQueue, "other stale load")
	if !otherNode.Loading {
		t.Fatal("otherNode.Loading 应已置位")
	}
	st.TreeGen++
	staleOtherCB()
	if otherNode.Loading || otherNode.Loaded || len(otherNode.Children) != 0 {
		t.Fatalf("无续接任务时旧代次早退应仅清零 Loading 且不写回内容：loading=%v loaded=%v children=%d", otherNode.Loading, otherNode.Loaded, len(otherNode.Children))
	}
}

func TestFileTreeSameGenDuplicateLoadGuardAndSupersededCallback(t *testing.T) {
	rootDir := t.TempDir()
	targetDir := filepath.Join(rootDir, "pkg")
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	firstFile := filepath.Join(targetDir, "first.go")
	if err := os.WriteFile(firstFile, []byte("package pkg\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	uiQueue := make(chan func(), 32)
	a := &state.App{
		RT: state.NewRuntime(state.RuntimeOptions{Dispatch: func(fn func()) {
			uiQueue <- fn
		}}),
	}
	t.Cleanup(func() { a.RT.Close(time.Second, nil, nil) })

	v := newView(a, &Host{})
	node := &FileTreeNode{Name: "pkg", Path: targetDir, IsDir: true}
	st := &TabState{
		RootPath: rootDir,
		Roots:    []*FileTreeNode{node},
		TreeGen:  1,
	}

	// 1. 同一 TreeGen 下节点已在 Loading 时，重复请求必须被拒收且不得派发多余后台读盘。
	if !v.loadFileTreeDir(st, node, nil) {
		t.Fatal("首次目录加载应返回 true")
	}
	if v.loadFileTreeDir(st, node, nil) {
		t.Fatal("同 TreeGen 在途重复目录加载必须返回 false 并被拒收")
	}
	firstCB := waitDispatchCallback(t, uiQueue, "same-gen first load")
	select {
	case <-uiQueue:
		t.Fatal("被拒收的同代重复请求不应再向主线程投递回调")
	case <-time.After(40 * time.Millisecond):
	}

	// 2. 同 TreeGen 下若后续有新加载接管（loadSeq 递增），旧加载回调无论是先到还是晚到，
	// 都不得误清活跃 Loading 或以旧快照覆盖较新的 Children。
	secondFile := filepath.Join(targetDir, "second.go")
	if err := os.WriteFile(secondFile, []byte("package pkg\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	node.Loading = false
	if !v.loadFileTreeDir(st, node, nil) {
		t.Fatal("同代新一次接管加载应返回 true")
	}
	secondCB := waitDispatchCallback(t, uiQueue, "same-gen superseding load")

	// 旧回调先到：被 loadSeq 拦截，Loading 保持 true 且不写入旧快照。
	firstCB()
	if !node.Loading || len(node.Children) != 0 {
		t.Fatalf("被接管的同代旧回调不应清零 Loading 或写入旧子节点：loading=%v children=%d", node.Loading, len(node.Children))
	}

	// 新回调落定：包含 second.go 并清零 Loading。
	secondCB()
	if node.Loading || !node.Loaded || findFileTreeNode(st.Roots, secondFile) == nil {
		t.Fatalf("接管加载完成后应包含 second.go 并清零 Loading：loading=%v loaded=%v children=%d", node.Loading, node.Loaded, len(node.Children))
	}

	// 3. 再次验证新回调先完成、旧回调晚到时，旧回调不得覆盖较新 Children。
	thirdFile := filepath.Join(targetDir, "third.go")
	if !v.loadFileTreeDir(st, node, nil) {
		t.Fatal("第三轮基线加载应返回 true")
	}
	olderCB := waitDispatchCallback(t, uiQueue, "older same-gen load")
	if err := os.WriteFile(thirdFile, []byte("package pkg\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	node.Loading = false
	if !v.loadFileTreeDir(st, node, nil) {
		t.Fatal("较新同代加载应返回 true")
	}
	newerCB := waitDispatchCallback(t, uiQueue, "newer same-gen load")
	newerCB()
	if findFileTreeNode(st.Roots, thirdFile) == nil {
		t.Fatal("较新加载完成后应包含 third.go")
	}
	olderCB()
	if findFileTreeNode(st.Roots, thirdFile) == nil {
		t.Fatal("晚到的旧加载回调不得覆盖较新加载写入的 third.go")
	}
}

func TestFilesSearchSubdirScopeHonorsWorkspaceRootGitignore(t *testing.T) {
	wsRoot := t.TempDir()
	subDir := filepath.Join(wsRoot, "src", "ui")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsRoot, ".gitignore"), []byte("*.gen.go\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "keep.go"), []byte("package ui\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "skip.gen.go"), []byte("package ui\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	uiQueue := make(chan func(), 8)
	app := &state.App{
		RT: state.NewRuntime(state.RuntimeOptions{Dispatch: func(fn func()) {
			uiQueue <- fn
		}}),
	}
	t.Cleanup(func() { app.RT.Close(time.Second, nil, nil) })
	st := &TabState{
		RootPath:    wsRoot,
		SearchScope: subDir,
		Query:       ".go",
	}
	v := newView(app, &Host{})
	v.runFilesSearch(st)
	cb := waitDispatchCallback(t, uiQueue, "subdir scoped search")
	cb()

	if len(st.SearchHits) != 1 || st.SearchHits[0].Rel != "keep.go" {
		t.Fatalf("子目录搜索应继承工作区根 .gitignore 过滤 skip.gen.go，got=%+v", st.SearchHits)
	}
}
