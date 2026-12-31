package filechanges

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"plume/internal/core/llm"
)

// writeWithTool 模拟文件工具写一次文件，返回这次写入的记录。
func writeWithTool(t *testing.T, mgr *Manager, ws, dataDir, path, content string) *llm.FileChangeRef {
	t.Helper()
	release, before, stat, warn, err := mgr.CaptureBeforeToolWrite(path, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	ref := mgr.RecordAfterToolWrite("s1", ws, path, before, stat, content, warn)
	if ref == nil || len(ref.IDs) != 1 {
		t.Fatalf("写入应留下记录，实际=%+v", ref)
	}
	return ref
}

func TestUndoTreatsIdenticalContentAsUnmodified(t *testing.T) {
	ws, dataDir := t.TempDir(), t.TempDir()
	mgr := NewManager(dataDir)
	touched, replaced, between := filepath.Join(ws, "touched.txt"), filepath.Join(ws, "replaced.txt"), filepath.Join(ws, "between.txt")
	for _, p := range []string{touched, replaced, between} {
		if err := os.WriteFile(p, []byte("原文\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	later := time.Now().Add(time.Minute)
	touch := func(p string) {
		t.Helper()
		if err := os.Chtimes(p, later, later); err != nil {
			t.Fatal(err)
		}
	}
	refs := []*llm.FileChangeRef{
		writeWithTool(t, mgr, ws, dataDir, touched, "改后\n"),
		writeWithTool(t, mgr, ws, dataDir, replaced, "改后\n"),
		writeWithTool(t, mgr, ws, dataDir, between, "第一次\n"),
	}
	touch(touched)
	// 编辑器另存、格式化工具原样写回时会换成一个新文件。
	tmp := replaced + ".tmp"
	if err := os.WriteFile(tmp, []byte("改后\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, replaced); err != nil {
		t.Fatal(err)
	}
	touch(between)
	refs = append(refs, writeWithTool(t, mgr, ws, dataDir, between, "第二次\n"))

	if plan := mgr.ComputeRevertPlan("s1", ws, refs); !plan.AllSafe() || len(plan.Files) != 3 {
		t.Fatalf("内容没变就应能撤回，实际=%+v", plan)
	}
	var ids []string
	for _, r := range refs {
		ids = append(ids, r.IDs...)
	}
	if _, err := mgr.UndoFiles("s1", ws, ids, nil); err != nil {
		t.Fatalf("内容没变就应能撤回：%v", err)
	}
	for _, p := range []string{touched, replaced, between} {
		if got, err := os.ReadFile(p); err != nil || string(got) != "原文\n" {
			t.Fatalf("%s 应恢复原文，实际=%q err=%v", filepath.Base(p), got, err)
		}
	}
}

func TestUndoRefusesWhenContentChangedWithSameTimeAndSize(t *testing.T) {
	ws, dataDir := t.TempDir(), t.TempDir()
	mgr := NewManager(dataDir)
	p := filepath.Join(ws, "a.txt")
	ref := writeWithTool(t, mgr, ws, dataDir, p, "aaaa")
	info, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("用户"[:3]+"b"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.UndoFiles("s1", ws, ref.IDs, nil); err == nil {
		t.Fatal("大小和时间都对得上、内容却变了，绝不能撤")
	}
}

func TestUndoKeepsPermissionChangedByUser(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 没有可执行权限位")
	}
	ws, dataDir := t.TempDir(), t.TempDir()
	mgr := NewManager(dataDir)
	script, broken := filepath.Join(ws, "run.sh"), filepath.Join(ws, "sub", "b.txt")
	if err := os.WriteFile(script, []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(broken), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(broken, []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	ref := writeWithTool(t, mgr, ws, dataDir, script, "v2")
	other := writeWithTool(t, mgr, ws, dataDir, broken, "v2")
	if err := os.Chmod(script, 0o755); err != nil {
		t.Fatal(err)
	}
	mode := func() os.FileMode {
		info, err := os.Stat(script)
		if err != nil {
			t.Fatal(err)
		}
		return info.Mode().Perm()
	}

	// 第二个文件写不进去时整批撤销，已经退回的文件要连权限一起还原。
	if err := os.Chmod(filepath.Dir(broken), 0o555); err != nil {
		t.Fatal(err)
	}
	_, err := mgr.UndoFiles("s1", ws, append(append([]string(nil), ref.IDs...), other.IDs...), nil)
	if cerr := os.Chmod(filepath.Dir(broken), 0o755); cerr != nil {
		t.Fatal(cerr)
	}
	if err == nil {
		t.Skip("以 root 运行时目录权限不生效")
	}
	if got, _ := os.ReadFile(script); string(got) != "v2" || mode() != 0o755 {
		t.Fatalf("整批失败应还原内容和权限，实际=%q %v", got, mode())
	}

	if _, err := mgr.UndoFiles("s1", ws, ref.IDs, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(script); string(got) != "v1" || mode() != 0o755 {
		t.Fatalf("撤回内容不应丢掉用户加的可执行权限，实际=%q %v", got, mode())
	}
}

func TestUndoRefusesHardLinkedFile(t *testing.T) {
	ws, dataDir := t.TempDir(), t.TempDir()
	mgr := NewManager(dataDir)
	p, linked := filepath.Join(ws, "a.txt"), filepath.Join(ws, "linked.txt")
	ref := writeWithTool(t, mgr, ws, dataDir, p, "v1")
	if err := os.Link(p, linked); err != nil {
		t.Skipf("文件系统不支持硬链接：%v", err)
	}
	if id, err := statFileIdentity(p); err != nil || id.Nlink != 2 || id.Ino == 0 {
		t.Fatalf("应读到文件号和链接数，实际=%+v err=%v", id, err)
	}
	if plan := mgr.ComputeRevertPlan("s1", ws, []*llm.FileChangeRef{ref}); len(plan.Files) != 1 || plan.Files[0].Problem != ProblemOutside {
		t.Fatalf("硬链接文件不能自动撤回，实际=%+v", plan)
	}
	if _, err := mgr.UndoFiles("s1", ws, ref.IDs, nil); err == nil {
		t.Fatal("硬链接文件不能自动撤回")
	}
	if _, _, _, warn, err := captureAndRelease(mgr, p, dataDir); err != nil || warn == "" {
		t.Fatalf("写入硬链接文件前应说明不能撤回，提示=%q err=%v", warn, err)
	}
}

func captureAndRelease(mgr *Manager, path, dataDir string) (released bool, before *string, stat *FileIdentity, warn string, err error) {
	release, before, stat, warn, err := mgr.CaptureBeforeToolWrite(path, dataDir)
	if release != nil {
		release()
		released = true
	}
	return released, before, stat, warn, err
}

func TestCommandOutsideGitIsMarkedWithoutBlockingUndo(t *testing.T) {
	ws, dataDir := t.TempDir(), t.TempDir()
	mgr := NewManager(dataDir)
	p := filepath.Join(ws, "a.txt")
	edit := writeWithTool(t, mgr, ws, dataDir, p, "v1")

	obs, err := mgr.BeginCommandObservation(context.Background(), "s1", ws, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "by-command.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	ref := obs.Finish(context.Background())
	if ref == nil || !ref.NoGit || ref.HasRecord() {
		t.Fatalf("没有 Git 的目录跑过写命令应留下标记，实际=%+v", ref)
	}
	plan := mgr.ComputeRevertPlan("s1", ws, []*llm.FileChangeRef{edit, ref})
	if !plan.NoGit || !plan.AllSafe() || len(plan.Files) != 1 {
		t.Fatalf("只提示，不妨碍撤回工具改过的文件，实际=%+v", plan)
	}
	if cp := llm.CloneFileChangeRef(ref); cp == nil || !cp.NoGit {
		t.Fatalf("复制记录时标记不能丢，实际=%+v", cp)
	}
}
