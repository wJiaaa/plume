// memory_prompted_flush_test.go 验证记忆使用时间在回合结束和应用退出时落盘，写不下去会报给宿主。
package ext_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"plume/internal/core/agent/tools/ext"
	"plume/internal/core/commands/memory"
)

func TestMemoryPromptedTimesFlushOnTurnEndAndClose(t *testing.T) {
	now := time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC)
	dataDir, workDir := t.TempDir(), t.TempDir()
	var reported []error
	bundle, err := ext.NewBundle(ext.BundleConfig{
		DataDir:     dataDir,
		MemoryClock: func() time.Time { return now },
		OnError:     func(err error) { reported = append(reported, err) },
	})
	if err != nil {
		t.Fatal(err)
	}
	user, err := bundle.Memory.AddUserEntry("Prefers short answers")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(bundle.Memory.RootDir(), "prompted.json")
	savedAt := func() int64 {
		t.Helper()
		entry, err := memory.NewStore(dataDir, nil).GetEntry(context.Background(), "", memory.ScopeUser, "", user.ID)
		if err != nil {
			t.Fatal(err)
		}
		return entry.LastPromptedAt
	}

	bundle.OnTurnStarted("s1", workDir)
	bundle.Memory.MarkPromptedOnAccept([]string{user.ID}, "req-1")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("回合进行中不应写盘：%v", err)
	}
	bundle.OnTurnEnded("s1", workDir)
	if got := savedAt(); got != now.UnixMilli() {
		t.Fatalf("回合结束应落盘使用时间：got=%d want=%d", got, now.UnixMilli())
	}

	// 用非空目录占住目标路径，让写盘必然失败。
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(path, "busy"), 0o700); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	bundle.Memory.MarkPromptedOnAccept([]string{user.ID}, "req-2")
	bundle.OnTurnEnded("s1", workDir)
	if len(reported) != 1 {
		t.Fatalf("写盘失败应报给宿主：%v", reported)
	}

	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	if err := bundle.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := savedAt(); got != now.UnixMilli() {
		t.Fatalf("退出时应补写使用时间：got=%d want=%d", got, now.UnixMilli())
	}
}
