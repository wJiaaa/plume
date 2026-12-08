// tool_prewrite_test.go 验证非 Git 外部引擎写前采样与写后提交的安全红线及撤回还原。
package filechanges

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestObservedPreWriteSecurityGuardsAndUndo(t *testing.T) {
	ws := t.TempDir()
	dataDir := t.TempDir()
	mgr := NewManager(dataDir)
	lastAfter := map[string]*FileIdentity{}

	// 1. 符号链接必须被拒绝。
	realFile := filepath.Join(ws, "real.txt")
	linkFile := filepath.Join(ws, "link.txt")
	if err := os.WriteFile(realFile, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realFile, linkFile); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	symSnap := CaptureObservedPreWrite(ws, dataDir, "link.txt")
	symRef := CommitObservedToolWrite(mgr, "s1", ws, dataDir, symSnap, lastAfter)
	if symRef == nil || len(symRef.IDs) != 0 || !strings.Contains(symRef.Warning, "符号链接") {
		t.Fatalf("expected symlink rejected with warning, got %+v", symRef)
	}

	// 2. 二进制文件必须被拒绝。
	binFile := filepath.Join(ws, "blob.bin")
	if err := os.WriteFile(binFile, []byte{0x00, 0x01, 0x02}, 0o644); err != nil {
		t.Fatal(err)
	}
	binSnap := CaptureObservedPreWrite(ws, dataDir, "blob.bin")
	binRef := CommitObservedToolWrite(mgr, "s1", ws, dataDir, binSnap, lastAfter)
	if binRef == nil || len(binRef.IDs) != 0 || !strings.Contains(binRef.Warning, "二进制") {
		t.Fatalf("expected binary rejected with warning, got %+v", binRef)
	}

	// 3. 超过 2 MiB 的大文件必须被拒绝。
	bigFile := filepath.Join(ws, "big.txt")
	if err := os.WriteFile(bigFile, bytes.Repeat([]byte("a"), MaxObservedFileBytes+16), 0o644); err != nil {
		t.Fatal(err)
	}
	bigSnap := CaptureObservedPreWrite(ws, dataDir, "big.txt")
	bigRef := CommitObservedToolWrite(mgr, "s1", ws, dataDir, bigSnap, lastAfter)
	if bigRef == nil || len(bigRef.IDs) != 0 || !strings.Contains(bigRef.Warning, "2 MiB") {
		t.Fatalf("expected >2MiB rejected with warning, got %+v", bigRef)
	}

	// 4. DataDir 内文件（且在工作区外）必须被拒绝。
	internalFile := filepath.Join(dataDir, "secret.db")
	if err := os.WriteFile(internalFile, []byte("db"), 0o600); err != nil {
		t.Fatal(err)
	}
	dataSnap := CaptureObservedPreWrite(ws, dataDir, internalFile)
	dataRef := CommitObservedToolWrite(mgr, "s1", ws, dataDir, dataSnap, lastAfter)
	if dataRef == nil || len(dataRef.IDs) != 0 || dataRef.Warning == "" {
		t.Fatalf("expected DataDir/outside path rejected, got %+v", dataRef)
	}
	// 工作区内 DataDir 子目录同样必须命中敏感凭据拦截。
	inWsData := filepath.Join(ws, ".plume-data")
	if err := os.MkdirAll(inWsData, 0o755); err != nil {
		t.Fatal(err)
	}
	inWsDataFile := filepath.Join(inWsData, "state.db")
	if err := os.WriteFile(inWsDataFile, []byte("db"), 0o600); err != nil {
		t.Fatal(err)
	}
	inDataSnap := CaptureObservedPreWrite(ws, inWsData, ".plume-data/state.db")
	inDataRef := CommitObservedToolWrite(mgr, "s1", ws, inWsData, inDataSnap, lastAfter)
	if inDataRef == nil || len(inDataRef.IDs) != 0 || !strings.Contains(inDataRef.Warning, "敏感凭据") {
		t.Fatalf("expected in-workspace DataDir rejected, got %+v", inDataRef)
	}

	// 4b. 祖先软链目录、软链+.. 穿越、工作区外路径、硬链接与非法 UTF-8 均必须拦截。
	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "ext.txt")
	if err := os.WriteFile(outsideFile, []byte("secret-outside"), 0o644); err != nil {
		t.Fatal(err)
	}
	linkedSub := filepath.Join(ws, "linked_sub")
	if err := os.Symlink(outside, linkedSub); err == nil {
		ancSnap := CaptureObservedPreWrite(ws, dataDir, "linked_sub/ext.txt")
		if ancSnap.Warning == "" || ancSnap.Before != nil {
			t.Fatalf("expected symlink ancestor rejected without reading file, got %+v", ancSnap)
		}
		dotdotSnap := CaptureObservedPreWrite(ws, dataDir, "linked_sub/../"+filepath.Base(outside)+"/ext.txt")
		if dotdotSnap.Warning == "" || dotdotSnap.Before != nil {
			t.Fatalf("expected symlink+dotdot path rejected, got %+v", dotdotSnap)
		}
	}
	if outSnap := CaptureObservedPreWrite(ws, dataDir, "../outside.txt"); outSnap.Warning == "" {
		t.Fatalf("expected parent traversal rejected, got %+v", outSnap)
	}
	if homeSnap := CaptureObservedPreWrite(ws, dataDir, "~/outside-home.txt"); homeSnap.Warning == "" {
		t.Fatalf("expected ~/ outside cwd rejected, got %+v", homeSnap)
	}
	hardA := filepath.Join(ws, "hard_a.txt")
	hardB := filepath.Join(ws, "hard_b.txt")
	if err := os.WriteFile(hardA, []byte("hl"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(hardA, hardB); err == nil {
		hlSnap := CaptureObservedPreWrite(ws, dataDir, "hard_a.txt")
		if !strings.Contains(hlSnap.Warning, "硬链接") {
			t.Fatalf("expected hardlink rejected, got %+v", hlSnap)
		}
	}
	badUTF8 := filepath.Join(ws, "bad_utf8.txt")
	if err := os.WriteFile(badUTF8, []byte{0xff, 0xfe, 0x80}, 0o644); err != nil {
		t.Fatal(err)
	}
	if utfSnap := CaptureObservedPreWrite(ws, dataDir, "bad_utf8.txt"); !strings.Contains(utfSnap.Warning, "二进制") {
		t.Fatalf("expected invalid UTF-8 rejected, got %+v", utfSnap)
	}

	// 4c. 写前不存在，写后被替换为符号链接必须拒绝提交。
	postLink := filepath.Join(ws, "became_link.txt")
	preMissing := CaptureObservedPreWrite(ws, dataDir, "became_link.txt")
	if preMissing.Warning != "" {
		t.Fatalf("missing path pre-capture should succeed, got %+v", preMissing)
	}
	if err := os.Symlink(realFile, postLink); err == nil {
		postRef := CommitObservedToolWrite(mgr, "s1", ws, dataDir, preMissing, lastAfter)
		if postRef == nil || len(postRef.IDs) != 0 || !strings.Contains(postRef.Warning, "符号链接") {
			t.Fatalf("expected post-write symlink rejected, got %+v", postRef)
		}
	}

	// 5. 正常修改并无改动跳过。
	noteFile := filepath.Join(ws, "note.txt")
	if err := os.WriteFile(noteFile, []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	preNoop := CaptureObservedPreWrite(ws, dataDir, "note.txt")
	if ref := CommitObservedToolWrite(mgr, "s1", ws, dataDir, preNoop, lastAfter); ref != nil {
		t.Fatalf("unchanged file should return nil ref, got %+v", ref)
	}
	preEdit := CaptureObservedPreWrite(ws, dataDir, "note.txt")
	if err := os.WriteFile(noteFile, []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	editRef := CommitObservedToolWrite(mgr, "s1", ws, dataDir, preEdit, lastAfter)
	if editRef == nil || len(editRef.IDs) != 1 {
		t.Fatalf("expected 1 undoable ref, got %+v", editRef)
	}
	if _, err := mgr.UndoFiles("s1", ws, editRef.IDs, nil); err != nil {
		t.Fatalf("UndoFiles failed: %v", err)
	}
	if got, err := os.ReadFile(noteFile); err != nil || string(got) != "v1\n" {
		t.Fatalf("expected v1 after undo, got %q err=%v", string(got), err)
	}
}
