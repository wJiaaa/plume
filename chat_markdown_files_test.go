package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func encodeTestFileLinkDest(absPath string, line int) string {
	if resolved, err := filepath.EvalSymlinks(absPath); err == nil {
		absPath = resolved
	}
	dest := "file://" + filepath.ToSlash(absPath)
	if line > 0 {
		dest += fmt.Sprintf("#L%d", line)
	}
	return dest
}

func TestWorkspaceIndexFindsDuplicateBasenames(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{"one/result.md", "two/result.md"} {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("ok"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var index workspaceIndexStore
	matches, ready := index.locate(root, "result.md", ui.Services{})
	if ready || matches != nil {
		t.Fatal("首轮查询应等待后台索引")
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		matches, ready = index.locate(root, "result.md", ui.Services{})
		if ready {
			break
		}
	}
	if !ready || len(matches) != 2 {
		t.Fatalf("重复文件索引结果=%v ready=%v", matches, ready)
	}
	if matches[0].relPath != "one/result.md" || matches[1].relPath != "two/result.md" {
		t.Fatalf("候选顺序=%v", matches)
	}
}

func TestResolveAbsoluteFileURLReusesWorkspaceIndex(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "demo.go")
	root, _ = filepath.Abs(root)
	markdownWorkspaceIndexes.mu.Lock()
	oldRoots := markdownWorkspaceIndexes.roots
	oldQueries := markdownWorkspaceIndexes.queries
	markdownWorkspaceIndexes.roots = map[string]*workspaceIndexEntry{
		filepath.Clean(root): {
			snapshot: &workspacePathSnapshot{
				byBase: map[string][]workspacePathMatch{
					"demo.go": {{absPath: path, relPath: "demo.go", kind: workspacePathFile}},
				},
				safeDirs: map[string]struct{}{"": {}},
				blocked:  map[string]struct{}{},
				complete: true,
			},
			at: time.Now(),
		},
	}
	markdownWorkspaceIndexes.queries = nil
	markdownWorkspaceIndexes.mu.Unlock()
	defer func() {
		markdownWorkspaceIndexes.mu.Lock()
		markdownWorkspaceIndexes.roots = oldRoots
		markdownWorkspaceIndexes.queries = oldQueries
		markdownWorkspaceIndexes.mu.Unlock()
	}()

	ref := (&app{}).resolveWorkspaceFileRef(root, encodeTestFileLinkDest(path, 3), ui.Services{})
	if !ref.ok || ref.absPath != path || ref.relPath != "demo.go" || ref.line != 3 {
		t.Fatalf("绝对 file URL 未复用工作区索引：%+v", ref)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("测试路径应不存在以证明解析未同步 Lstat：%v", err)
	}
}

func TestWorkspaceIndexReusesAbsoluteRootAlias(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "demo.go")
	if err := os.WriteFile(file, []byte("package demo"), 0o644); err != nil {
		t.Fatal(err)
	}
	aliasParent := t.TempDir()
	aliasRoot := filepath.Join(aliasParent, "workspace")
	if err := os.Symlink(root, aliasRoot); err != nil {
		t.Skipf("创建工作区别名失败：%v", err)
	}
	snapshot, err := buildWorkspacePathIndex(root)
	if err != nil {
		t.Fatal(err)
	}
	root, _ = filepath.Abs(root)
	index := workspaceIndexStore{roots: map[string]*workspaceIndexEntry{
		filepath.Clean(root): {snapshot: snapshot, at: time.Now()},
	}}
	matches, _, ready := index.locateWritten(root, filepath.Join(aliasRoot, "demo.go"), ui.Services{})
	deadline := time.Now().Add(time.Second)
	for !ready && time.Now().Before(deadline) {
		matches, _, ready = index.locateWritten(root, filepath.Join(aliasRoot, "demo.go"), ui.Services{})
	}
	if !ready || len(matches) != 1 || matches[0].relPath != "demo.go" {
		t.Fatalf("绝对工作区别名未复用索引：ready=%v matches=%v", ready, matches)
	}
}

func TestMarkdownFileLinkCaptionSupportsAbsoluteFileURLAndRelativeLabel(t *testing.T) {
	ref := workspaceFileRef{written: "/workspace/demo.go", relPath: "demo.go", line: 3}
	caption, line := markdownFileLinkCaption(ref, "demo.go")
	if caption != "demo.go" || line != ":3" {
		t.Fatalf("绝对 file URL 的相对代码标题=%q 行号=%q", caption, line)
	}
}

func TestMarkdownFileLinkCaptionKeepsDescriptionsAndLines(t *testing.T) {
	ref := workspaceFileRef{written: "docs/result.md", line: 42, endLine: 50}
	caption, line := markdownFileLinkCaption(ref, "docs/result.md")
	if caption != "result.md" || line != ":42-50" {
		t.Fatalf("路径标题=%q 行号=%q", caption, line)
	}
	caption, line = markdownFileLinkCaption(ref, "实现说明")
	if caption != "" || line != "" {
		t.Fatalf("说明文字不应被替换：标题=%q 行号=%q", caption, line)
	}
}

func TestWorkspacePathRejectsParentSymlink(t *testing.T) {
	root := t.TempDir()
	external := t.TempDir()
	if err := os.WriteFile(filepath.Join(external, "secret.md"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "linked")
	if err := os.Symlink(external, link); err != nil {
		t.Skipf("创建符号链接失败：%v", err)
	}
	if !workspacePathHasSymlink(root, "linked/secret.md") {
		t.Fatal("父级符号链接应被拒绝")
	}
	if _, err := os.Stat(filepath.Join(link, "secret.md")); err != nil {
		t.Fatalf("测试符号链接目标不可读：%v", err)
	}
}

func TestWorkspacePathAllowedStaysInsideWorkspace(t *testing.T) {
	root := t.TempDir()
	inside := filepath.Join(root, "docs", "result.md")
	outside := filepath.Join(filepath.Dir(root), "result.md")
	for path, want := range map[string]bool{
		inside:           true,
		outside:          false,
		"../secret":      false,
		"//server/share": false,
	} {
		if got := workspacePathAllowed(root, path); got != want {
			t.Fatalf("路径 %q 安全性=%v，期望=%v", path, got, want)
		}
	}
}

func TestWorkspaceIndexRejectsSymlinkedParent(t *testing.T) {
	root := t.TempDir()
	external := t.TempDir()
	if err := os.WriteFile(filepath.Join(external, "secret.md"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, filepath.Join(root, "linked")); err != nil {
		t.Skipf("创建符号链接失败：%v", err)
	}
	index, err := buildWorkspacePathIndex(root)
	if err != nil {
		t.Fatal(err)
	}
	if index.pathSafe("linked/secret.md") {
		t.Fatal("索引安全快照不应允许符号链接父目录")
	}
	if matches := locateWorkspaceQuery(root, "linked/secret.md"); len(matches) != 0 {
		t.Fatalf("fallback 扫描穿过符号链接：%v", matches)
	}
}

func TestWorkspaceFallbackScanConcurrencyIsBounded(t *testing.T) {
	var index workspaceIndexStore
	var active atomic.Int32
	var peak atomic.Int32
	release := make(chan struct{})
	entered := make(chan struct{}, workspaceScanConcurrency+2)
	done := make(chan struct{}, workspaceScanConcurrency+2)
	for i := 0; i < workspaceScanConcurrency+2; i++ {
		go func() {
			index.acquireScanSlot()
			n := active.Add(1)
			for old := peak.Load(); n > old && !peak.CompareAndSwap(old, n); old = peak.Load() {
			}
			entered <- struct{}{}
			<-release
			active.Add(-1)
			index.releaseScanSlot()
			done <- struct{}{}
		}()
	}
	for i := 0; i < workspaceScanConcurrency; i++ {
		select {
		case <-entered:
		case <-time.After(time.Second):
			t.Fatal("等待扫描占满并发槽超时")
		}
	}
	if got := peak.Load(); got != workspaceScanConcurrency {
		t.Fatalf("并发扫描峰值=%d，期望=%d", got, workspaceScanConcurrency)
	}
	close(release)
	for i := 0; i < workspaceScanConcurrency+2; i++ {
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("等待并发扫描退出超时")
		}
	}
}

func TestWorkspaceIndexRejectsUnsafeQueries(t *testing.T) {
	var index workspaceIndexStore
	for _, query := range []string{"../secret", "a/../secret", "*.go", `\\server\share\a.go`} {
		matches, ready := index.locate(t.TempDir(), query, ui.Services{})
		if !ready || matches != nil {
			t.Fatalf("查询 %q 应被拒绝：matches=%v ready=%v", query, matches, ready)
		}
	}
}
