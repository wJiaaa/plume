package sessionops

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"plume/internal/core/llm"
	"plume/internal/core/session"
)

func openTestMediaSessionStore(t *testing.T, dataDir string) *session.Store {
	t.Helper()
	st, err := session.Open(context.Background(), filepath.Join(dataDir, "sessions.db"))
	if err != nil {
		t.Fatalf("open sessions.db: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func makeTestPNGBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{R: 20, G: 120, B: 240, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func TestPluginMediaStoreScopedOwnershipSecurityAndRange(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	sessStore := openTestMediaSessionStore(t, dataDir)
	sA, err := sessStore.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sB, err := sessStore.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	store := PluginMediaStore{DataDir: dataDir, Store: sessStore}

	pngBytes := bytes.Repeat([]byte("PNGDATA!"), 32*1024) // 256 KiB
	refA, err := store.Save(ctx, sA.ID, "image/png", pngBytes)
	if err != nil {
		t.Fatalf("Save sA failed: %v", err)
	}
	realPNG := makeTestPNGBytes(t, 48, 32)
	refGen, err := store.Save(ctx, ImageGenMediaSessionID, "image/png", realPNG)
	if err != nil {
		t.Fatalf("Save _imagegen failed: %v", err)
	}

	// 1. 同会话与持久化共享域 _imagegen 可正常读取。
	mt, got, err := store.Read(ctx, sA.ID, refA)
	if err != nil || mt != "image/png" || !bytes.Equal(got, pngBytes) {
		t.Fatalf("Read own session failed: mime=%q len=%d err=%v", mt, len(got), err)
	}
	if _, gotGen, err := store.Read(ctx, sB.ID, refGen); err != nil || !bytes.Equal(gotGen, realPNG) {
		t.Fatalf("Read shared _imagegen failed: err=%v", err)
	}

	// 2. 分片 ReadRange 拼装结果与原件逐字节一致。
	var reassembled []byte
	for off := 0; off < len(pngBytes); {
		rmt, chunk, total, rerr := store.ReadRange(ctx, sA.ID, refA, off, 70*1024)
		if rerr != nil {
			t.Fatalf("ReadRange offset=%d failed: %v", off, rerr)
		}
		if rmt != "image/png" || total != len(pngBytes) || len(chunk) == 0 {
			t.Fatalf("ReadRange meta mismatch: mime=%q total=%d chunk=%d", rmt, total, len(chunk))
		}
		reassembled = append(reassembled, chunk...)
		off += len(chunk)
	}
	if !bytes.Equal(reassembled, pngBytes) {
		t.Fatal("ReadRange reassembled bytes differ from original")
	}

	// 3. List 与 ListMeta 返回会话全部归属对象（包含用户消息登记的附件与插件 Save 落盘对象）及准确图像尺寸。
	if err := sessStore.Append(ctx, sA.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "image", MediaType: "image/png", Path: strings.TrimPrefix(refGen, "media://"+ImageGenMediaSessionID+"/")}},
	}); err != nil {
		t.Fatal(err)
	}
	listA, err := store.List(ctx, sA.ID)
	if err != nil || len(listA) != 2 {
		t.Fatalf("List sA expected 2 items, got %v err=%v", listA, err)
	}
	metaGen, err := store.ListMeta(ctx, ImageGenMediaSessionID)
	if err != nil || len(metaGen) != 1 || metaGen[0].Width != 48 || metaGen[0].Height != 32 {
		t.Fatalf("ListMeta _imagegen mismatch: %+v err=%v", metaGen, err)
	}

	// 4. 严禁跨会话读取、伪造 _session 命名空间、未登记孤立 blob 读取、路径穿越与软链逃逸。
	objA, err := store.ResolveAuthorizedObject(ctx, sA.ID, refA)
	if err != nil || !llm.IsSafeMediaObjectID(objA) {
		t.Fatalf("ResolveAuthorizedObject own failed: obj=%q err=%v", objA, err)
	}
	outside := filepath.Join(dataDir, "secret.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(llm.MediaBlobsDir(llm.MediaRoot(dataDir)), "escape.png")); err != nil {
		t.Fatal(err)
	}
	if err := sessStore.RecordMediaRef(ctx, sA.ID, "escape.png", "image/png"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		refA, // 用 sB 跨会话读取 sA
		"media://_session/" + objA,
		"media://" + sB.ID + "/" + objA, // 同 blob 但 sB 未登记归属
		"media://" + sB.ID + "/../secret.txt",
		"media://" + sB.ID + "/sub/a.png",
	} {
		if _, _, err := store.Read(ctx, sB.ID, bad); err == nil {
			t.Fatalf("expected Read denied for %q", bad)
		}
	}
	if _, _, err := store.Read(ctx, sA.ID, "media://"+sA.ID+"/escape.png"); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("expected symlink blob rejected with ErrPermission, got %v", err)
	}
	// 空会话 ID 仅可读取共享命名空间（_imagegen / _screencap），不可读任意会话。
	if _, _, err := store.Read(ctx, "", refA); err == nil {
		t.Fatal("empty sid must not read session-scoped media")
	}
	if _, gotEmpty, err := store.Read(ctx, "", refGen); err != nil || !bytes.Equal(gotEmpty, realPNG) {
		t.Fatalf("empty sid should read shared _imagegen media: err=%v", err)
	}

	// 5. 删除会话后其私有作用域归属立即清空且拒绝继续读取，同时持久化 _imagegen 保持有效。
	if err := sessStore.Delete(ctx, sA.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Read(ctx, sA.ID, refA); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("deleted session media must fail with ErrNotExist, got %v", err)
	}
	if _, gotGenAfter, err := store.Read(ctx, sB.ID, refGen); err != nil || !bytes.Equal(gotGenAfter, realPNG) {
		t.Fatalf("shared _imagegen must survive originating session deletion: err=%v", err)
	}

	// 6. 超过 16 MiB 的文件在读盘前按 Lstat 立即拒收。
	hugePath := filepath.Join(llm.MediaBlobsDir(llm.MediaRoot(dataDir)), "huge.png")
	f, err := os.Create(hugePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(MaxPluginMediaBytes + 1); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()
	if err := sessStore.RecordMediaRef(ctx, sB.ID, "huge.png", "image/png"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Read(ctx, sB.ID, "media://"+sB.ID+"/huge.png"); err == nil {
		t.Fatal("expected > 16 MiB file Read to fail")
	}
	if _, _, _, err := store.ReadRange(ctx, sB.ID, "media://"+sB.ID+"/huge.png", 0, 1024); err == nil {
		t.Fatal("expected > 16 MiB file ReadRange to fail")
	}

	// 7. 未注入 Store 时严格失败闭环（零内存 fallback）。
	noStore := PluginMediaStore{DataDir: dataDir}
	if _, err := noStore.Save(ctx, sB.ID, "image/png", realPNG); err == nil {
		t.Fatal("expected Save without Store to fail closed")
	}
	if _, _, err := noStore.Read(ctx, sB.ID, refGen); err == nil {
		t.Fatal("expected Read without Store to fail closed")
	}
}

func TestResolveAuthorizedDeviceMediaFileAndBoundedRead(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	sessStore := openTestMediaSessionStore(t, dataDir)
	store := PluginMediaStore{DataDir: dataDir, Store: sessStore}

	pngPayload := makeTestPNGBytes(t, 12, 12)
	ownRef, err := store.Save(ctx, "sess-a", "image/png", pngPayload)
	if err != nil {
		t.Fatalf("Save own png: %v", err)
	}
	otherRef, err := store.Save(ctx, "sess-b", "image/png", pngPayload)
	if err != nil {
		t.Fatalf("Save other png: %v", err)
	}
	txtRef, err := store.Save(ctx, "sess-a", "text/plain", []byte("plain text"))
	if err != nil {
		t.Fatalf("Save own txt: %v", err)
	}
	genRef, err := store.Save(ctx, ImageGenMediaSessionID, "image/png", pngPayload)
	if err != nil {
		t.Fatalf("Save _imagegen png: %v", err)
	}

	// 1. 本会话与共享 _imagegen 图片引用均允许解析并有界读取。
	for _, ref := range []string{ownRef, genRef} {
		absPath, err := store.ResolveAuthorizedDeviceMediaFile(ctx, "sess-a", ref)
		if err != nil {
			t.Fatalf("ResolveAuthorizedDeviceMediaFile(%q) failed: %v", ref, err)
		}
		got, err := ReadBoundedDeviceMediaBytes(absPath)
		if err != nil || !bytes.Equal(got, pngPayload) {
			t.Fatalf("ReadBoundedDeviceMediaBytes(%q) mismatch: len=%d err=%v", absPath, len(got), err)
		}
	}

	// 2. 跨会话、非图片扩展名与路径穿越引用均必须拒绝。
	for _, bad := range []string{otherRef, txtRef, "media://sess-a/../escape.png", "file:///etc/passwd"} {
		if _, err := store.ResolveAuthorizedDeviceMediaFile(ctx, "sess-a", bad); err == nil {
			t.Fatalf("expected ResolveAuthorizedDeviceMediaFile to reject %q", bad)
		}
	}

	// 3. 超过 MaxPluginMediaBytes（16 MiB）或不存在的文件在 ReadBoundedDeviceMediaBytes 中必须拒收。
	oversize := filepath.Join(dataDir, "oversize.png")
	f, err := os.Create(oversize)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(MaxPluginMediaBytes + 1); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()
	if _, err := ReadBoundedDeviceMediaBytes(oversize); err == nil {
		t.Fatal("expected ReadBoundedDeviceMediaBytes to reject > 16 MiB file")
	}
	if _, err := ReadBoundedDeviceMediaBytes(filepath.Join(dataDir, "missing.png")); err == nil {
		t.Fatal("expected ReadBoundedDeviceMediaBytes to fail on missing file")
	}
}
