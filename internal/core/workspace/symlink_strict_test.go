package workspace

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestNewIgnoredDirSetPreservesWorkspaceSemanticDiff(t *testing.T) {
	if len(defaultIgnoredDirs) != 13 {
		t.Fatalf("workspace defaultIgnoredDirs 应精确保持 13 项，got=%d", len(defaultIgnoredDirs))
	}
	for _, want := range []string{".git", "node_modules", "vendor", ".nuxt", ".turbo"} {
		if !defaultIgnoredDirs[want] {
			t.Fatalf("workspace defaultIgnoredDirs 缺少 %q", want)
		}
	}
	for _, toolsOnly := range []string{".build", "out", ".tox", ".mypy_cache", ".pytest_cache", "coverage"} {
		if defaultIgnoredDirs[toolsOnly] {
			t.Fatalf("workspace defaultIgnoredDirs 不应包含 tools 专属项 %q", toolsOnly)
		}
	}
	extra := NewIgnoredDirSet("custom_dir")
	if !extra["custom_dir"] || defaultIgnoredDirs["custom_dir"] {
		t.Fatal("NewIgnoredDirSet 应返回相互隔离的独立映射")
	}
}

func TestRelPathWithinStrictAndResolveSymlinkStrict(t *testing.T) {
	root := t.TempDir()
	realRoot, err := ResolveSymlinkStrict(root)
	if err != nil {
		t.Fatalf("ResolveSymlinkStrict(root) failed: %v", err)
	}
	child := filepath.Join(realRoot, "sub", "note.md")
	if !RelPathWithinStrict(realRoot, child) {
		t.Fatalf("expected %q strictly within %q", child, realRoot)
	}
	if RelPathWithinStrict(realRoot, realRoot) {
		t.Fatal("RelPathWithinStrict must reject equal root")
	}
	if RelPathWithinStrict(realRoot, filepath.Dir(realRoot)) {
		t.Fatal("RelPathWithinStrict must reject parent escape")
	}
	if runtime.GOOS == "windows" {
		return
	}

	outside := t.TempDir()
	dangling := filepath.Join(root, "dangling")
	if err := os.Symlink(filepath.Join(outside, "missing.txt"), dangling); err != nil {
		t.Fatalf("create dangling symlink: %v", err)
	}
	resolved, err := ResolveSymlinkStrict(dangling)
	if err != nil {
		t.Fatalf("ResolveSymlinkStrict(dangling) failed: %v", err)
	}
	if RelPathWithinStrict(realRoot, resolved) {
		t.Fatalf("dangling symlink target %q must escape %q", resolved, realRoot)
	}

	loopA := filepath.Join(root, "loop-a")
	loopB := filepath.Join(root, "loop-b")
	if err := os.Symlink(loopB, loopA); err != nil {
		t.Fatalf("create loopA: %v", err)
	}
	if err := os.Symlink(loopA, loopB); err != nil {
		t.Fatalf("create loopB: %v", err)
	}
	if _, err := ResolveSymlinkStrict(loopA); err == nil {
		t.Fatal("expected symlink loop error")
	}
}
