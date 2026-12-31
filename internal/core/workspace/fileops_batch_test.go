package workspace

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"
)

func TestFileOpExecutorAggregatesAllConflictsAndValidatesOldPath(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	srcDir := filepath.Join(root, "src")
	srcDir2 := filepath.Join(root, "src2")
	dstDir := filepath.Join(root, "dst")
	for _, d := range []string{srcDir, srcDir2, dstDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	a1 := filepath.Join(srcDir, "a.txt")
	b1 := filepath.Join(srcDir, "b.txt")
	c1 := filepath.Join(srcDir, "c.txt")
	c2 := filepath.Join(srcDir2, "c.txt")
	for _, p := range []string{a1, b1, c1, c2, filepath.Join(dstDir, "a.txt"), filepath.Join(dstDir, "b.txt")} {
		if err := os.WriteFile(p, []byte("data"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	exec := NewFileOpExecutor()
	res := exec.TransferBatch(context.Background(), BatchTransferRequest{
		Srcs:      []string{a1, b1, c1, c2},
		DstDir:    dstDir,
		Cut:       false,
		Overwrite: false,
		Roots:     []string{root},
	})
	wantConflicts := []string{"a.txt", "b.txt", "c.txt"}
	if !slices.Equal(res.Conflicts, wantConflicts) {
		t.Fatalf("批量冲突应汇总全部已有与批内碰撞文件名：got=%v want=%v", res.Conflicts, wantConflicts)
	}
	if len(res.Pairs) != 0 {
		t.Fatalf("存在未确认冲突时不得提前执行复制：%v", res.Pairs)
	}

	// 旧路径越界必须在 RenameFile 阶段被拒绝。
	outsideFile := filepath.Join(outside, "escape.txt")
	if err := os.WriteFile(outsideFile, []byte("out"), 0o600); err != nil {
		t.Fatal(err)
	}
	renRes := exec.RenameFile(context.Background(), RenameFileRequest{
		OldPath: outsideFile,
		NewName: "renamed.txt",
		Roots:   []string{root},
	})
	if renRes.Violation != FileOpViolationOutsideRoot {
		t.Fatalf("工作区外旧路径改名必须被拦截：got=%+v", renRes)
	}
	if _, err := os.Stat(outsideFile); err != nil {
		t.Fatalf("被拦截的越界原文件不应被改动：%v", err)
	}
}

func TestFileOpExecutorPathSerializationAndCancellation(t *testing.T) {
	root := t.TempDir()
	dirA := filepath.Join(root, "dirA")
	dirB := filepath.Join(root, "dirB")
	if err := os.MkdirAll(dirA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dirB, 0o755); err != nil {
		t.Fatal(err)
	}
	fileA := filepath.Join(dirA, "a.txt")
	fileB := filepath.Join(dirB, "b.txt")
	_ = os.WriteFile(fileA, []byte("a"), 0o600)
	_ = os.WriteFile(fileB, []byte("b"), 0o600)

	exec := NewFileOpExecutor()
	startedA := make(chan struct{})
	releaseA := make(chan struct{})
	enteredB := make(chan struct{})
	enteredOverlap := make(chan struct{})

	var wg sync.WaitGroup
	wg.Add(3)
	// 1. 占用 dirA。
	go func() {
		defer wg.Done()
		exec.DeleteBatch(context.Background(), BatchDeleteRequest{
			Paths: []string{fileA},
			Roots: []string{root},
			TrashFn: func(string) error {
				close(startedA)
				<-releaseA
				return nil
			},
		})
	}()
	<-startedA

	// 2. 非重叠路径 dirB 必须并发立即进入，不被 dirA 阻塞。
	go func() {
		defer wg.Done()
		exec.DeleteBatch(context.Background(), BatchDeleteRequest{
			Paths: []string{fileB},
			Roots: []string{root},
			TrashFn: func(string) error {
				close(enteredB)
				return nil
			},
		})
	}()
	select {
	case <-enteredB:
	case <-time.After(2 * time.Second):
		t.Fatal("非重叠路径操作不应被 dirA 阻塞")
	}

	// 3. 与 dirA 重叠的操作必须等待，且在等待期间支持 ctx 取消。
	cancelCtx, cancel := context.WithCancel(context.Background())
	overlapResCh := make(chan BatchDeleteResult, 1)
	go func() {
		defer wg.Done()
		overlapResCh <- exec.DeleteBatch(cancelCtx, BatchDeleteRequest{
			Paths: []string{dirA},
			Roots: []string{root},
			TrashFn: func(string) error {
				close(enteredOverlap)
				return nil
			},
		})
	}()

	select {
	case <-enteredOverlap:
		t.Fatal("与 dirA 重叠的操作在 dirA 未释放前不得并发进入")
	case <-time.After(60 * time.Millisecond):
	}
	cancel()
	res := <-overlapResCh
	if !res.Canceled {
		t.Fatalf("等待重叠路径锁时取消 ctx 应返回 Canceled=true：%+v", res)
	}
	close(releaseA)
	wg.Wait()
}
