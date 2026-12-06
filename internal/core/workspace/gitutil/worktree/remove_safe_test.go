package worktree

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestEngine_RemoveSafeRefusesDirtyAndRemovesClean(t *testing.T) {
	repo, _ := initRepoWithSubdir(t)
	dataDir := t.TempDir()
	eng := NewEngine(dataDir)

	ctx := context.Background()
	rec, err := eng.Create(ctx, CreateOptions{SessionID: "sess-dirty", SourceCWD: repo})
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	dirtyFile := filepath.Join(rec.Root, "unsaved.txt")
	if err := os.WriteFile(dirtyFile, []byte("precious work\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 含未提交文件时 RemoveSafe 必须拒绝并保留目录和文件。
	err = eng.RemoveSafe(ctx, "sess-dirty")
	if !errors.Is(err, ErrWorktreeDirty) {
		t.Fatalf("expected ErrWorktreeDirty, got %v", err)
	}
	if _, statErr := os.Stat(dirtyFile); statErr != nil {
		t.Fatalf("dirty file must be preserved after RemoveSafe refusal: %v", statErr)
	}
	if _, ok, _ := eng.Store().GetSession("sess-dirty"); !ok {
		t.Fatalf("session record must remain after RemoveSafe refusal")
	}

	// 清理未提交文件后，RemoveSafe 应安全删除工作树、分支与记录。
	if err := os.Remove(dirtyFile); err != nil {
		t.Fatal(err)
	}
	if err := eng.RemoveSafe(ctx, "sess-dirty"); err != nil {
		t.Fatalf("RemoveSafe on clean worktree failed: %v", err)
	}
	if _, statErr := os.Stat(rec.Root); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("expected clean worktree dir removed, stat err = %v", statErr)
	}
	if _, ok, _ := eng.Store().GetSession("sess-dirty"); ok {
		t.Fatalf("expected session record deleted after RemoveSafe")
	}
}
