// security_l1_regression_test.go 回归验证 [L1-16] filechanges 祖先软链检查、Canonical 前 Lstat 与硬链接撤销降级保护。
package filechanges

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"plume/internal/core/llm"
)

func TestL116_SymlinkAncestorsPreCanonicalLstatAndHardlinkUndoProtection(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink/hardlink unix regression")
	}
	ws := t.TempDir()
	outside := t.TempDir()
	dataDir := t.TempDir()
	mgr := NewManager(dataDir)

	// 1. sampleFileForObservation 必须拒绝中间祖先目录含符号链接的文件，绝不读取外部内容。
	outsideFile := filepath.Join(outside, "ext.txt")
	if err := os.WriteFile(outsideFile, []byte("secret-outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(ws, "linked_sub")
	if err := os.Symlink(outside, linkDir); err != nil {
		t.Fatal(err)
	}
	ent, n, warn := sampleFileForObservation(ws, filepath.Join(linkDir, "ext.txt"), dataDir)
	if ent.content != nil || ent.skipped != "nonregular" || n != 0 || warn == "" {
		t.Fatalf("中间祖先软链文件必须跳过采样：ent=%+v n=%d warn=%q", ent, n, warn)
	}

	// 2. CaptureBeforeToolWrite 必须在 Canonical 前执行 os.Lstat，识别目标软链并降级警告（不得解引用后读出外部内容）。
	symFile := filepath.Join(ws, "sym.txt")
	if err := os.Symlink(outsideFile, symFile); err != nil {
		t.Fatal(err)
	}
	release, before, _, capWarn, err := mgr.CaptureBeforeToolWrite(symFile, dataDir)
	if err != nil {
		t.Fatalf("CaptureBeforeToolWrite 意外失败：%v", err)
	}
	release()
	if before != nil || capWarn == "" {
		t.Fatalf("符号链接目标必须在 Canonical 前被 Lstat 拦下并降级：before=%v warn=%q", before, capWarn)
	}

	// 3. 撤销校验检测到 Nlink > 1 硬链接时必须降级拒绝自动撤销。
	realFile := filepath.Join(ws, "doc.txt")
	if err := os.WriteFile(realFile, []byte("v1"), 0o600); err != nil {
		t.Fatal(err)
	}
	rel, beforePtr, beforeStat, preWarn, err := mgr.CaptureBeforeToolWrite(realFile, dataDir)
	if err != nil || preWarn != "" {
		t.Fatalf("正常文件采样失败：warn=%q err=%v", preWarn, err)
	}
	if err := os.WriteFile(realFile, []byte("v2"), 0o600); err != nil {
		rel()
		t.Fatal(err)
	}
	ref := mgr.RecordAfterToolWrite("s1", ws, realFile, beforePtr, beforeStat, "v2", preWarn)
	rel()
	if ref == nil || len(ref.IDs) != 1 {
		t.Fatalf("正常写入应记录快照：ref=%+v", ref)
	}

	// 写入后为该文件添加硬链接（使 Nlink == 2），预演与执行撤销均须降级保护拒绝。
	hardlink := filepath.Join(ws, "doc_hardlink.txt")
	if err := os.Link(realFile, hardlink); err != nil {
		t.Fatal(err)
	}
	plan := mgr.ComputeRevertPlan("s1", ws, []*llm.FileChangeRef{ref})
	if plan.AllSafe() || len(plan.Files) != 1 || plan.Files[0].Problem != ProblemOutside {
		t.Fatalf("硬链接文件预演应降级为 ProblemOutside：plan=%+v", plan)
	}
	if _, err := mgr.UndoFiles("s1", ws, ref.IDs, nil); err == nil {
		t.Fatal("含硬链接的目标文件绝不可自动撤销")
	}
	gotRaw, err := os.ReadFile(realFile)
	if err != nil || string(gotRaw) != "v2" {
		t.Fatalf("拒绝撤销后文件内容应保持 v2，got=%q err=%v", string(gotRaw), err)
	}
}
