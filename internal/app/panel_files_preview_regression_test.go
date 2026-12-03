// panel_files_preview_regression_test.go 覆盖 P1-07 文件树与全量预览补齐的全部核心回归与安全边界。
package app

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/workspace"
)

func TestFilesPanelExtraRootCreateAndScopeSearch(t *testing.T) {
	h := newHarness(t)
	mainDir := t.TempDir()
	extraDir := t.TempDir()
	subA := filepath.Join(mainDir, "subA")
	subB := filepath.Join(mainDir, "subB")
	if err := os.MkdirAll(subA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(subB, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subA, "needle.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subB, "needle.go"), []byte("package b\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	st := &filesPanelState{rootPath: mainDir, extraRoots: []string{extraDir}}

	// 1. 支持向额外源目录新建文件与新建文件夹（BUG-7 回归）。
	st.creatingFile = true
	st.creatingDir = true
	st.createBaseDir = extraDir
	st.newFileDraft = "nested/dir"
	h.app.createNewFileInFilesPanel(nil, st)
	if info, err := os.Stat(filepath.Join(extraDir, "nested", "dir")); err != nil || !info.IsDir() {
		t.Fatalf("应支持在额外源目录新建文件夹：err=%v", err)
	}

	st.creatingFile = true
	st.creatingDir = false
	st.createBaseDir = extraDir
	st.newFileDraft = "nested/hello.txt"
	h.app.createNewFileInFilesPanel(nil, st)
	if _, err := os.Stat(filepath.Join(extraDir, "nested", "hello.txt")); err != nil {
		t.Fatalf("应支持在额外源目录新建文件：err=%v", err)
	}

	// 2. 拒绝向工作区外新建或把源根目录当作文件创建。
	outside := filepath.Join(t.TempDir(), "escape.txt")
	st.creatingFile = true
	st.creatingDir = false
	st.createBaseDir = mainDir
	st.newFileDraft = outside
	h.app.createNewFileInFilesPanel(nil, st)
	if _, err := os.Stat(outside); err == nil {
		t.Fatal("不应允许向所有源目录之外新建文件")
	}

	// 3. 范围搜索仅返回限定目录下的命中。
	st.searchScope = subA
	st.query = "needle"
	h.app.runFilesSearch(st)
	h.applyUntil("范围搜索完成", func() bool { return !st.searching && len(st.searchHits) > 0 })
	if len(st.searchHits) != 1 || filepath.Dir(st.searchHits[0].path) != subA {
		t.Fatalf("范围搜索应仅返回 subA 下结果，got=%+v", st.searchHits)
	}
}

func TestFilesPanelRenameCopyConflictAtomicRestoreAndDelete(t *testing.T) {
	h := newHarness(t)
	root := t.TempDir()
	srcFile := filepath.Join(root, "alpha.txt")
	dstDir := filepath.Join(root, "sub")
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(srcFile, []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	st := &filesPanelState{rootPath: root}

	// 打开预览标签，验证行内改名联动更新预览路径。
	h.app.openFilePreview(nil, srcFile)
	renamed := filepath.Join(root, "beta.txt")
	h.app.startFilesRename(nil, st, srcFile)
	st.renameDraft = "beta.txt"
	h.app.commitFilesRename(nil, st)
	if _, err := os.Stat(renamed); err != nil {
		t.Fatalf("行内改名失败：%v", err)
	}
	foundRenamed := false
	for _, tab := range h.app.panelTabs {
		if tab.kind == panelPreview && tab.preview != nil && filepath.Clean(tab.preview.path) == filepath.Clean(renamed) {
			foundRenamed = true
		}
	}
	if !foundRenamed {
		t.Fatal("改名后应联动更新已打开预览标签的路径")
	}

	// 创建副本自动命名。
	h.app.duplicateFilePaths(nil, st, []string{renamed})
	copy1 := filepath.Join(root, "beta copy.txt")
	if _, err := os.Stat(copy1); err != nil {
		t.Fatalf("应生成 beta copy.txt：%v", err)
	}
	h.app.duplicateFilePaths(nil, st, []string{renamed})
	copy2 := filepath.Join(root, "beta copy 2.txt")
	if _, err := os.Stat(copy2); err != nil {
		t.Fatalf("应生成 beta copy 2.txt：%v", err)
	}

	// 根目录受保护且禁止将目录移入自身子目录。
	if workspace.IsProtectedRoot(st.allRoots(), root) != true {
		t.Fatal("项目根目录应受保护")
	}
	if !workspace.IsSelfOrDescendant(root, dstDir) {
		t.Fatal("应识别把祖先目录移入子目录")
	}

	// 同名冲突弹确认框；确认替换覆写成功；失败时原子备份恢复原文件。
	conflictDst := filepath.Join(dstDir, "beta.txt")
	if err := os.WriteFile(conflictDst, []byte("old-target"), 0o644); err != nil {
		t.Fatal(err)
	}
	h.app.moveOrCopyFilePaths(nil, st, []string{renamed}, dstDir, false, false)
	if h.app.fileConflictConfirm == nil {
		t.Fatal("目标存在同名文件时应触发替换确认弹窗")
	}
	h.app.fileConflictConfirm = nil
	h.app.moveOrCopyFilePaths(nil, st, []string{renamed}, dstDir, false, true)
	gotBody, err := os.ReadFile(conflictDst)
	if err != nil || string(gotBody) != "v1" {
		t.Fatalf("确认替换后目标内容应为 v1，got=%q err=%v", gotBody, err)
	}

	// 验证 workspace.TransferWithAtomicBackup 失败恢复：用坏源（不存在）覆写已有目标，原目标必须保持完好。
	if err := workspace.TransferWithAtomicBackup(filepath.Join(root, "missing.txt"), conflictDst, false, true); err == nil {
		t.Fatal("复制不存在源应返回错误")
	}
	stillIntact, err := os.ReadFile(conflictDst)
	if err != nil || string(stillIntact) != "v1" {
		t.Fatalf("替换失败后应恢复原目标内容 v1，got=%q err=%v", stillIntact, err)
	}

	// 外部拖入复制到文件树。
	extFile := filepath.Join(t.TempDir(), "dropped.txt")
	if err := os.WriteFile(extFile, []byte("from-outside"), 0o644); err != nil {
		t.Fatal(err)
	}
	st.selectedPath = dstDir
	if !h.app.handleFilesDropCopy(st, []string{extFile}) {
		t.Fatal("外部拖入应复制文件进目标目录")
	}
	if _, err := os.Stat(filepath.Join(dstDir, "dropped.txt")); err != nil {
		t.Fatalf("未找到拖入复制后的文件：%v", err)
	}

	// 永久删除确认后删除磁盘文件并联动关闭已打开的预览标签。
	h.app.requestPermanentDeleteFiles(st, []string{renamed})
	if h.app.fileDeleteConfirm == nil {
		t.Fatal("永久删除应打开确认弹窗")
	}
	h.app.confirmPermanentDeleteFiles(nil)
	if _, err := os.Stat(renamed); !os.IsNotExist(err) {
		t.Fatalf("确认永久删除后文件应消失：err=%v", err)
	}
	for _, tab := range h.app.panelTabs {
		if tab.kind == panelPreview && tab.preview != nil && filepath.Clean(tab.preview.path) == filepath.Clean(renamed) {
			t.Fatal("永久删除文件后应自动关闭对应已打开预览标签")
		}
	}
}

func writeMinimalWAV(t *testing.T, path string) {
	t.Helper()
	// 16-bit mono 8000Hz，0.1 秒静音合法 WAV。
	const sampleRate = 8000
	const numSamples = 800
	dataSize := numSamples * 2
	buf := make([]byte, 44+dataSize)
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], uint32(36+dataSize))
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)
	binary.LittleEndian.PutUint16(buf[20:22], 1) // PCM
	binary.LittleEndian.PutUint16(buf[22:24], 1) // mono
	binary.LittleEndian.PutUint32(buf[24:28], sampleRate)
	binary.LittleEndian.PutUint32(buf[28:32], sampleRate*2)
	binary.LittleEndian.PutUint16(buf[32:34], 2)
	binary.LittleEndian.PutUint16(buf[34:36], 16)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], uint32(dataSize))
	if err := os.WriteFile(path, buf, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPreviewSafePathDocumentMarkdownAudioAndPersistence(t *testing.T) {
	h := newHarness(t)
	wsRoot := t.TempDir()
	outsideFile := filepath.Join(t.TempDir(), "readme.md")
	var longMD string
	longMD = "# Title\n\nSee `main.go`.\n\n"
	for i := 0; i < 80; i++ {
		longMD += "Line content for scrolling test.\n"
	}
	if err := os.WriteFile(outsideFile, []byte(longMD), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. 允许工作区外本机文件，但拦截 UNC 网络共享与系统设备路径。
	if err := workspace.IsSafeLocalPreviewPath(outsideFile, []string{wsRoot}); err != nil {
		t.Fatalf("应允许只读预览工作区外本机普通文件：%v", err)
	}
	for _, blocked := range []string{`\\server\share\a.txt`, `//server/share/a.txt`, `/dev/null`, `/proc/self/environ`, `C:\tmp\CON.txt`} {
		if err := workspace.IsSafeLocalPreviewPath(blocked, []string{wsRoot}); err == nil {
			t.Fatalf("应拦截危险路径 %q", blocked)
		}
	}

	// 2. Markdown 文件预览使用文档专用选项，不注册对话文件签（CodeLink / LinkIcon 均为 nil）。
	h.app.openFilePreview(nil, outsideFile)
	h.applyUntil("Markdown 预览加载完成", func() bool {
		tab := h.app.activePanelTab()
		return tab != nil && tab.preview != nil && tab.preview.mode == previewMarkdown
	})
	h.settle()
	mdTab := h.app.activePanelTab()
	if mdTab.preview.md.CodeLink != nil || mdTab.preview.md.LinkIcon != nil {
		t.Fatal("文件面板 Markdown 预览不得注册对话文件签（CodeLink/LinkIcon 应为 nil）")
	}

	// 3. 预览标签持久化并恢复滚动位置、Markdown 源码态与换行态。
	mdTab.preview.showSource = true
	mdTab.preview.wrap = false
	mdTab.preview.scrollState.Y = 148
	if mdTab.preview.ed != nil {
		mdTab.preview.ed.SetScrollY(148)
	}
	saved := h.app.panelStateForSave(true, 420, h.app.panelTabs, mdTab.id)
	if len(saved.Tabs) != 1 || !saved.Tabs[0].ShowSource || saved.Tabs[0].Wrap == nil || *saved.Tabs[0].Wrap != false || saved.Tabs[0].ScrollY < 140 {
		t.Fatalf("预览持久化应保存 showSource/wrap/scrollY，got=%+v", saved.Tabs)
	}
	h.app.prefs.PanelSessions = map[string]savedPanelState{"s-restore": saved}
	h.app.sessionPanels = map[string]*sessionPanelState{}
	h.app.restoreSessionPanelState("s-restore")
	h.applyUntil("恢复预览加载完成", func() bool {
		tab := h.app.activePanelTab()
		return tab != nil && tab.preview != nil && tab.preview.mode == previewMarkdown
	})
	restored := h.app.activePanelTab().preview
	if !restored.showSource || restored.wrap {
		t.Fatalf("恢复后 showSource/wrap 状态不符：showSource=%v wrap=%v", restored.showSource, restored.wrap)
	}

	// 4. 纯音频预览走 mygo/audio 流式解码并在关闭标签时安全清理句柄。
	wavPath := filepath.Join(wsRoot, "tone.wav")
	writeMinimalWAV(t, wavPath)
	h.app.openFilePreview(nil, wavPath)
	h.applyUntil("音频预览加载完成", func() bool {
		tab := h.app.activePanelTab()
		return tab != nil && tab.preview != nil && tab.preview.mode == previewAudio
	})
	audioTab := h.app.activePanelTab()
	if audioTab.preview.audioPlayer == nil {
		t.Fatal("合法 WAV 应成功打开 audio.Player")
	}
	audioTab.preview.cleanupMedia()
	if audioTab.preview.audioPlayer != nil || audioTab.preview.audioFile != nil {
		t.Fatal("cleanupMedia 应清空并关闭 audioPlayer 与 audioFile")
	}
	_ = ui.KeyEnter
}

func TestFileTreeCaseOnlyRenameAllowed(t *testing.T) {
	h := newHarness(t)
	root := t.TempDir()
	orig := filepath.Join(root, "readme.txt")
	if err := os.WriteFile(orig, []byte("case-test"), 0o644); err != nil {
		t.Fatal(err)
	}
	st := &filesPanelState{rootPath: root}
	h.app.startFilesRename(nil, st, orig)
	st.renameDraft = "README.txt"
	h.app.commitFilesRename(nil, st)
	if st.renamingPath != "" {
		t.Fatalf("纯大小写重命名不应被误判冲突而卡在编辑态，renamingPath=%q", st.renamingPath)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 || entries[0].Name() != "README.txt" {
		t.Fatalf("重命名后磁盘文件名应为 README.txt，entries=%v err=%v", entries, err)
	}
}

func TestFileTreeDragDownwardIntoSubdirWorks(t *testing.T) {
	h := newHarness(t)
	root := t.TempDir()
	topFile := filepath.Join(root, "a_top.txt")
	subDir := filepath.Join(root, "z_sub")
	if err := os.WriteFile(topFile, []byte("drag-me"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	st := &filesPanelState{rootPath: root, dragActivePath: topFile, dragSourcePaths: []string{topFile}}
	rows := []flatFileRow{
		{key: "node:" + topFile, kind: flatFileNode, node: &fileTreeNode{path: topFile, name: "a_top.txt", isDir: false}},
		{key: "node:" + subDir, kind: flatFileNode, node: &fileTreeNode{path: subDir, name: "z_sub", isDir: true}},
	}
	frameRects := map[string]ui.Rect{
		topFile: {X: 10, Y: 40, W: 220, H: 26},
		subDir:  {X: 10, Y: 68, W: 220, H: 26},
	}

	// 1. 向下拖到位于起点下方的 z_sub 目录，完整 frameRects 必须命中 z_sub。
	h.app.finalizeFileTreeDrag(nil, st, rows, frameRects, fileTreeDragSample{
		activeRendered: true, held: true, ptrX: 80, ptrY: 80,
	})
	if st.dragHoverDir != subDir {
		t.Fatalf("向下拖拽到下方目录应命中 %q，实际=%q", subDir, st.dragHoverDir)
	}

	// 2. 水平拖出文件面板边界，应立即清空 dragHoverDir。
	h.app.finalizeFileTreeDrag(nil, st, rows, frameRects, fileTreeDragSample{
		activeRendered: true, held: true, ptrX: 400, ptrY: 80,
	})
	if st.dragHoverDir != "" {
		t.Fatalf("拖出面板边界后 dragHoverDir 应清空，实际=%q", st.dragHoverDir)
	}

	// 3. 重新对准 z_sub 并松手，应实际将文件移入 z_sub 且清空拖拽态。
	h.app.finalizeFileTreeDrag(nil, st, rows, frameRects, fileTreeDragSample{
		activeRendered: true, held: true, ptrX: 80, ptrY: 80,
	})
	h.app.finalizeFileTreeDrag(nil, st, rows, frameRects, fileTreeDragSample{
		activeRendered: true, held: false, ended: true,
	})
	if st.dragActivePath != "" || st.dragHoverDir != "" {
		t.Fatalf("松手后拖拽态应彻底清空：active=%q hover=%q", st.dragActivePath, st.dragHoverDir)
	}
	if _, err := os.Stat(filepath.Join(subDir, "a_top.txt")); err != nil {
		t.Fatalf("向下拖拽松手后文件应已移入 z_sub：%v", err)
	}
}
