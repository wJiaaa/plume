package llm

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestMediaStoreWriteResolveAndSecurityGuards(t *testing.T) {
	dataDir := t.TempDir()
	mediaRoot := MediaRoot(dataDir)
	payload := []byte("hello-cas-blob-payload")

	id1, abs1, err := WriteMediaBlobAtomic(mediaRoot, ".PNG", payload)
	if err != nil {
		t.Fatalf("WriteMediaBlobAtomic failed: %v", err)
	}
	if !IsSafeMediaObjectID(id1) || filepath.Ext(id1) != ".png" {
		t.Fatalf("unexpected objectID: %q", id1)
	}
	if abs1 != filepath.Join(MediaBlobsDir(mediaRoot), id1) {
		t.Fatalf("unexpected blob path: %q", abs1)
	}

	// 同内容二次写入去重并刷新修改时间，防止并发 GC 误判为过期孤儿。
	past := time.Now().Add(-5 * time.Minute)
	if err := os.Chtimes(abs1, past, past); err != nil {
		t.Fatal(err)
	}
	id2, abs2, err := WriteMediaBlobAtomic(mediaRoot, ".png", payload)
	if err != nil || id2 != id1 || abs2 != abs1 {
		t.Fatalf("dedup write mismatch: id=%q/%q abs=%q/%q err=%v", id2, id1, abs2, abs1, err)
	}
	info, err := os.Stat(abs1)
	if err != nil || time.Since(info.ModTime()) > 10*time.Second {
		t.Fatalf("expected mtime refreshed on rewrite, got mod=%v err=%v", info.ModTime(), err)
	}

	resolved, rinfo, err := ResolveMediaBlobPath(mediaRoot, id1)
	if err != nil || resolved != abs1 || rinfo.Size() != int64(len(payload)) {
		t.Fatalf("ResolveMediaBlobPath mismatch: path=%q err=%v", resolved, err)
	}
	got, err := os.ReadFile(resolved)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("unexpected blob bytes: %q err=%v", got, err)
	}

	// 非法/穿越/多段对象 ID 一律拒绝。
	for _, bad := range []string{"", ".", "..", ".hidden.png", "a/b.png", "../escape.png", `a\b.png`, "bad:name.png"} {
		if IsSafeMediaObjectID(bad) {
			t.Fatalf("expected unsafe objectID rejected: %q", bad)
		}
		if _, _, err := ResolveMediaBlobPath(mediaRoot, bad); err == nil {
			t.Fatalf("expected ResolveMediaBlobPath to reject %q", bad)
		}
	}

	// 非单段相对路径在 ResolveWireImageBase64Budget 中按缺失静默跳过，不阻断既有会话对话。
	if mt, b64, err := ResolveWireImageBase64Budget(Content{Type: "image", Path: "old-sid/legacy.png", MediaType: "image/png"}, mediaRoot, 1); err != nil || mt != "" || b64 != "" {
		t.Fatalf("expected non-managed 2-segment path skipped cleanly, got mt=%q b64=%q err=%v", mt, b64, err)
	}

	// ExtractManagedMediaObjectID 支持单段 ID 与 <mediaRoot>/blobs/<id> 绝对路径。
	if gotID, ok := ExtractManagedMediaObjectID(mediaRoot, abs1); !ok || gotID != id1 {
		t.Fatalf("expected abs blob path extracted as %q, got %q ok=%v", id1, gotID, ok)
	}
	if _, ok := ExtractManagedMediaObjectID(mediaRoot, filepath.Join(dataDir, "other", id1)); ok {
		t.Fatalf("expected unrelated directory path rejected")
	}

	if runtime.GOOS != "windows" {
		outside := filepath.Join(t.TempDir(), "secret.png")
		if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(MediaBlobsDir(mediaRoot), "sym.png")
		if err := os.Symlink(outside, link); err != nil {
			t.Fatal(err)
		}
		if _, _, err := ResolveMediaBlobPath(mediaRoot, "sym.png"); err == nil {
			t.Fatal("expected symlink inside blobs/ rejected")
		}
	}
}
