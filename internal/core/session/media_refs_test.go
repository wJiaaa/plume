// media_refs_test.go 覆盖 SQLite user_version 保护、损坏记录降级、media_refs 孤儿 GC 与完整 Markdown 导出。
package session

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"

	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/infra/storage/sqlitedb"
)

func TestSchemaVersionGuardRejectsFutureDBWithoutModifying(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "future.db")
	rawDB, err := sqlite.Open(ctx, dbPath, sqlite.OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	futureVer := CurrentSchemaVersion + 5
	if _, err := rawDB.Query(ctx, fmt.Sprintf("PRAGMA user_version = %d", futureVer)); err != nil {
		t.Fatal(err)
	}
	_ = rawDB.Close()

	store, err := Open(ctx, dbPath)
	if !errors.Is(err, ErrSchemaTooNew) {
		if store != nil {
			_ = store.Close()
		}
		t.Fatalf("打开更高版本的库应返回 ErrSchemaTooNew，got err=%v", err)
	}

	// 复核磁盘库未被修改（版本号仍为 futureVer，且未新建任何表）。
	checkDB, err := sqlite.Open(ctx, dbPath, sqlite.OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer checkDB.Close()
	rows, err := checkDB.Query(ctx, "PRAGMA user_version")
	if err != nil || len(rows.Values) == 0 || sqlitedb.RowOf(rows.Values[0]).Int(0) != futureVer {
		t.Fatalf("拒绝打开高版本库时不得修改 user_version：rows=%+v err=%v", rows, err)
	}
	tbls, err := checkDB.Query(ctx, "SELECT name FROM sqlite_master WHERE type='table'")
	if err != nil || len(tbls.Values) != 0 {
		t.Fatalf("拒绝打开高版本库时不得新建表，got=%+v err=%v", tbls, err)
	}
}

func TestCorruptedRecordDegradesWithoutBreakingSession(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	s, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Append(ctx, s.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: "第一条正常消息"}},
	}); err != nil {
		t.Fatal(err)
	}
	// 手工插入一条损坏 JSON 记录（seq=1），再插入一条正常记录（seq=2）。
	if err := store.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		_, err := rw.Execute(ctx, "INSERT INTO records (session_id, seq, body) VALUES (?, ?, ?)", s.ID, 1, "{corrupted-json")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Append(ctx, s.ID, llm.Message{
		Role:    llm.RoleAssistant,
		Content: []llm.Content{{Type: "text", Text: "后续正常回复"}},
	}); err != nil {
		t.Fatal(err)
	}

	recs, err := store.Records(ctx, s.ID)
	if err != nil {
		t.Fatalf("含单条损坏记录时不应崩整个会话加载：%v", err)
	}
	if len(recs) != 3 {
		t.Fatalf("应返回全部 3 条记录，got=%d", len(recs))
	}
	if recs[0].Message.Text() != "第一条正常消息" || recs[2].Message.Text() != "后续正常回复" {
		t.Fatalf("前后正常消息应完整保留：%q / %q", recs[0].Message.Text(), recs[2].Message.Text())
	}
	if recs[1].Message.Text() != locales.SessionRecordCorrupted() {
		t.Fatalf("损坏记录应降级为单行提示，got=%q", recs[1].Message.Text())
	}
}

func TestMediaRefsAndGarbageCollectMedia(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	store, err := Open(ctx, filepath.Join(tmp, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	ver, err := store.SchemaVersion(ctx)
	if err != nil || ver != CurrentSchemaVersion {
		t.Fatalf("新建库 user_version 应为 %d，got=%d err=%v", CurrentSchemaVersion, ver, err)
	}

	s1, _ := store.Create(ctx)
	s2, _ := store.Create(ctx)
	_ = store.Append(ctx, s1.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "image", Path: "img-a.png", Name: "a.png"}},
	})
	_ = store.Append(ctx, s2.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "image", Path: "img-b.png", Name: "b.png"}},
	})

	mediaDir := llm.MediaRoot(tmp)
	blobsDir := llm.MediaBlobsDir(mediaDir)
	thumbsDir := llm.MediaThumbsDir(mediaDir)
	wireDir := llm.MediaWireDir(mediaDir)
	for _, d := range []string{blobsDir, thumbsDir, wireDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// 同时在持久化 _imagegen 作用域登记一张全局画廊图与 s1 共享：删除 s1 后画廊图不得被误删。
	if err := store.RecordMediaRef(ctx, "_imagegen", "img-gallery.png", "image/png"); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordMediaRef(ctx, s1.ID, "img-gallery.png", "image/png"); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-2 * time.Minute)
	for _, f := range []string{
		filepath.Join(blobsDir, "img-a.png"),
		filepath.Join(blobsDir, "img-b.png"),
		filepath.Join(blobsDir, "img-gallery.png"),
		filepath.Join(blobsDir, "img-draft.png"),
		filepath.Join(blobsDir, "img-orphan.png"),
		filepath.Join(thumbsDir, "img-a.800.jpg"),
		filepath.Join(thumbsDir, "img-a.128.jpg"),
		filepath.Join(thumbsDir, "img-b.800.jpg"),
		filepath.Join(thumbsDir, "img-orphan.800.jpg"),
		filepath.Join(wireDir, "img-orphan-800-512.jpg"),
	} {
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(f, oldTime, oldTime)
	}
	// 刚粘贴的新文件（<60s）与原子写入中的 .plume-tmp-* 临时文件绝不可被并发 GC 误删。
	freshPaste := filepath.Join(blobsDir, "img-fresh-paste.png")
	tmpThumb := filepath.Join(thumbsDir, ".plume-tmp-in-flight")
	_ = os.WriteFile(freshPaste, []byte("x"), 0o600)
	_ = os.WriteFile(tmpThumb, []byte("x"), 0o600)

	// 删除 s1（事务内原子清理 s1 的 media_refs，保留 _imagegen 持久化作用域），再跑 GC（keepSet 保护草稿 img-draft.png）。
	if err := store.Delete(ctx, s1.ID); err != nil {
		t.Fatal(err)
	}
	if hasS1, err := store.HasMediaRef(ctx, s1.ID, "img-gallery.png"); err != nil || hasS1 {
		t.Fatalf("删除 s1 后 s1 作用域归属应被清空：has=%v err=%v", hasS1, err)
	}
	if hasGen, err := store.HasMediaRef(ctx, "_imagegen", "img-gallery.png"); err != nil || !hasGen {
		t.Fatalf("删除 s1 后 _imagegen 持久化作用域归属必须保留：has=%v err=%v", hasGen, err)
	}
	removed, err := store.GarbageCollectMedia(ctx, mediaDir, map[string]bool{"img-draft.png": true})
	if err != nil {
		t.Fatal(err)
	}
	if removed != 6 { // img-a.png, img-a.800.jpg, img-a.128.jpg, img-orphan.png, img-orphan.800.jpg, img-orphan-800-512.jpg
		t.Fatalf("应清理 6 个超过宽限期的孤儿原图/缩略图/wire 缓存，got=%d", removed)
	}
	for _, mustExist := range []string{
		filepath.Join(blobsDir, "img-b.png"),
		filepath.Join(blobsDir, "img-gallery.png"),
		filepath.Join(thumbsDir, "img-b.800.jpg"),
		filepath.Join(blobsDir, "img-draft.png"),
		freshPaste,
		tmpThumb,
	} {
		if _, err := os.Stat(mustExist); err != nil {
			t.Fatalf("仍被引用/草稿/宽限期内/写入中的媒体不应被误删：%s err=%v", mustExist, err)
		}
	}
	// 验证 SQLite 导出同步写入 media_refs，恢复打开后不会误删引用图片。
	exportPath := filepath.Join(tmp, "exported.db")
	if err := store.ExportSessionSQLite(ctx, s2.ID, exportPath); err != nil {
		t.Fatalf("ExportSessionSQLite 失败：%v", err)
	}
	reopened, err := Open(ctx, exportPath)
	if err != nil {
		t.Fatalf("重新打开导出库失败：%v", err)
	}
	defer reopened.Close()
	refs, err := reopened.ReferencedMediaPaths(ctx)
	if err != nil || !refs["img-b.png"] {
		t.Fatalf("导出库应完整保留 media_refs，got=%+v err=%v", refs, err)
	}
	for _, mustGone := range []string{
		filepath.Join(blobsDir, "img-a.png"),
		filepath.Join(thumbsDir, "img-a.800.jpg"),
		filepath.Join(thumbsDir, "img-a.128.jpg"),
		filepath.Join(blobsDir, "img-orphan.png"),
		filepath.Join(thumbsDir, "img-orphan.800.jpg"),
		filepath.Join(wireDir, "img-orphan-800-512.jpg"),
	} {
		if _, err := os.Stat(mustGone); !os.IsNotExist(err) {
			t.Fatalf("孤儿媒体/缩略图应被清理：%s", mustGone)
		}
	}
}

func TestExportMarkdownIncludesToolSummaryAndNonImageAttachment(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	s, _ := store.Create(ctx)
	_ = store.Append(ctx, s.ID, llm.Message{
		Role: llm.RoleUser,
		Content: []llm.Content{{
			Type: "text",
			Text: "```text\n// 附件：spec.txt\nhello\n```\n\n请检查",
		}},
	})
	_ = store.Append(ctx, s.ID, llm.Message{
		Role:  llm.RoleAssistant,
		Model: "claude-sonnet",
		Content: []llm.Content{
			{Type: "tool_use", ID: "call-1", Name: "read_file"},
			{Type: "text", Text: "检查完成。"},
		},
	})
	_ = store.Append(ctx, s.ID, llm.Message{
		Role: llm.RoleUser,
		Content: []llm.Content{{
			Type:      "tool_result",
			ToolUseID: "call-1",
			Name:      "read_file",
			Summary:   "读取 spec.txt (12 行)",
		}},
	})

	md, err := store.ExportMarkdown(ctx, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(md, "spec.txt") {
		t.Fatalf("Markdown 导出应包含非图片附件名 spec.txt，got:\n%s", md)
	}
	if !strings.Contains(md, "read_file") || !strings.Contains(md, "读取 spec.txt (12 行)") {
		t.Fatalf("Markdown 导出应包含工具调用摘要，got:\n%s", md)
	}
}

func TestGarbageCollectMediaProtectsImportedFileAttachmentsAndQueueFileRefs(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	store, err := Open(ctx, filepath.Join(tmp, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	mediaDir := llm.MediaRoot(tmp)
	blobsDir := llm.MediaBlobsDir(mediaDir)
	if err := os.MkdirAll(blobsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-5 * time.Minute)
	msgCopy := filepath.Join(blobsDir, "imported-msg.pdf")
	queuePathCopy := filepath.Join(blobsDir, "imported-queue.txt")
	queueIDCopy := filepath.Join(blobsDir, "imported-id.log")
	orphanFile := filepath.Join(blobsDir, "orphan-doc.txt")
	for _, f := range []string{msgCopy, queuePathCopy, queueIDCopy, orphanFile} {
		if err := os.WriteFile(f, []byte("payload"), 0o600); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(f, oldTime, oldTime)
	}

	s1, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Append(ctx, s1.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: "check doc"}},
		Attachments: []llm.FileAttachment{
			{Name: "doc.pdf", Path: msgCopy, Kind: "file"},
			{Name: "ws.txt", Path: "/workspace/ws.txt", Kind: "text"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	qItem, err := store.Enqueue(ctx, s1.ID, QueueItem{
		Text: "follow up",
		FileRefs: []llm.FileAttachment{
			{Name: "note.txt", Path: queuePathCopy, Kind: "text"},
			{Name: "app.log", Path: "imported-id.log", Kind: "text"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// GC 必须保留消息 Attachments 与队列 FileRefs 指向的托管 blobs 副本，仅清理孤儿文件。
	removed, err := store.GarbageCollectMedia(ctx, mediaDir, nil)
	if err != nil || removed != 1 {
		t.Fatalf("应仅删除 1 个孤儿文件，got removed=%d err=%v", removed, err)
	}
	for _, mustKeep := range []string{msgCopy, queuePathCopy, queueIDCopy} {
		if _, err := os.Stat(mustKeep); err != nil {
			t.Fatalf("仍在引用中的导入普通附件副本不得被 GC 误删：%s err=%v", mustKeep, err)
		}
	}
	if _, err := os.Stat(orphanFile); !os.IsNotExist(err) {
		t.Fatalf("孤儿文件应被清理：%s", orphanFile)
	}

	// 移除队列项并删除会话后，三份副本全部释放并被 GC 清理。
	if err := store.RemoveQueueItem(ctx, s1.ID, qItem.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.Delete(ctx, s1.ID); err != nil {
		t.Fatal(err)
	}
	removed2, err := store.GarbageCollectMedia(ctx, mediaDir, nil)
	if err != nil || removed2 != 3 {
		t.Fatalf("引用全部移除后应回收 3 份导入副本，got removed=%d err=%v", removed2, err)
	}
}

func TestGarbageCollectMediaAbortsOnQueueErrorOrCorruptQueueRow(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	store, err := Open(ctx, filepath.Join(tmp, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	mediaDir := llm.MediaRoot(tmp)
	blobsDir := llm.MediaBlobsDir(mediaDir)
	if err := os.MkdirAll(blobsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	queuedImg := filepath.Join(blobsDir, "queued-only.png")
	orphanImg := filepath.Join(blobsDir, "orphan-wait.png")
	oldTime := time.Now().Add(-5 * time.Minute)
	for _, f := range []string{queuedImg, orphanImg} {
		if err := os.WriteFile(f, []byte("img"), 0o600); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(f, oldTime, oldTime)
	}

	sum, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Enqueue(ctx, sum.ID, QueueItem{
		Text:        "pending with image",
		Attachments: []llm.Content{{Type: "image", Path: queuedImg, MediaType: "image/png"}},
	}); err != nil {
		t.Fatal(err)
	}

	// 1. queue 表存在损坏 JSON 行时，GC 必须中止报错且不删任何文件。
	if err := store.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		_, e := rw.Execute(ctx, "INSERT INTO queue (id, session_id, seq, body, created_at) VALUES (?, ?, ?, ?, ?)", "q-bad", sum.ID, 99, "{corrupt-queue", int64(100))
		return e
	}); err != nil {
		t.Fatal(err)
	}
	if removed, gcErr := store.GarbageCollectMediaWithGrace(ctx, mediaDir, nil, 0); gcErr == nil || removed != 0 {
		t.Fatalf("队列含损坏载荷时 GC 必须中止且不删文件: removed=%d err=%v", removed, gcErr)
	}
	for _, keep := range []string{queuedImg, orphanImg} {
		if _, statErr := os.Stat(keep); statErr != nil {
			t.Fatalf("队列损坏中止 GC 后文件必须完好保留：%s err=%v", keep, statErr)
		}
	}

	// 2. queue 表不可读（查询失败）时，GC 同样必须中止报错且不删任何文件。
	if err := store.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		_, dropErr := rw.Execute(ctx, "DROP TABLE queue")
		return dropErr
	}); err != nil {
		t.Fatal(err)
	}
	if removed, gcErr := store.GarbageCollectMediaWithGrace(ctx, mediaDir, nil, 0); gcErr == nil || removed != 0 {
		t.Fatalf("queue 查询失败时 GC 必须中止报错且不删任何文件，got removed=%d err=%v", removed, gcErr)
	}
	for _, keep := range []string{queuedImg, orphanImg} {
		if _, statErr := os.Stat(keep); statErr != nil {
			t.Fatalf("GC 中止后文件必须完好保留：%s err=%v", keep, statErr)
		}
	}
}
