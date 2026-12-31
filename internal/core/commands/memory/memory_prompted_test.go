// memory_prompted_test.go 验证发消息只更新使用时间：记忆正文文件不被改写，时间合并后限频落盘，旧字段里的时间会搬过来。
package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// handwrittenMarkdown 含标题、段落、表格、重复行、空行和不同列表写法，任何格式化都会让它变样。
const handwrittenMarkdown = "# 我的笔记\n\n## Build\n\n先看这一段说明，\n再动手。\n\n| 命令 | 用途 |\n| --- | --- |\n| make | 构建 |\n\n" +
	"* 用星号写的条目\n- 用减号写的条目\n  续行说明\n\n## Test\n\n| 命令 | 用途 |\n| --- | --- |\n| go test | 测试 |\n\n\n"

func snapshotFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		out[filepath.Base(p)] = string(raw)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func newHandwrittenStore(t *testing.T, clk *fakeClock) (store *Store, repo, learnedPath string) {
	t.Helper()
	store, repo = NewStore(t.TempDir(), clk.Now), t.TempDir()
	if _, err := store.AddUserEntry("Prefers short answers"); err != nil {
		t.Fatal(err)
	}
	res, err := store.Learn(LearnInput{ProjectCWD: repo, Entry: "Run the linter first"})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{store.UserMemoryFilePath(), res.LearnedPath} {
		if err := os.WriteFile(p, []byte(handwrittenMarkdown), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return store, repo, res.LearnedPath
}

func acceptStep(t *testing.T, store *Store, repo, reqID string) ThinIndexResult {
	t.Helper()
	idx, err := store.BuildThinIndex(context.Background(), ThinIndexOptions{SessionID: "s1", ProjectCWD: repo, MemoryAccess: "read"})
	if err != nil || len(idx.EntryIDs) == 0 {
		t.Fatalf("记忆段构造失败：%+v err=%v", idx, err)
	}
	store.MarkPromptedOnAccept(idx.EntryIDs, reqID)
	return idx
}

func TestAcceptedMessagesKeepHandwrittenMarkdown(t *testing.T) {
	clk := newFakeClock(time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC))
	store, repo, learnedPath := newHandwrittenStore(t, clk)
	for msg := range 3 {
		clk.Advance(time.Minute)
		idx := acceptStep(t, store, repo, fmt.Sprintf("msg-%d", msg))
		if err := store.FlushPromptedIfDue(); err != nil {
			t.Fatal(err)
		}
		for _, p := range []string{store.UserMemoryFilePath(), learnedPath} {
			if raw, err := os.ReadFile(p); err != nil || string(raw) != handwrittenMarkdown {
				t.Fatalf("第 %d 条消息后 %s 被改写：\n%s\nerr=%v", msg+1, filepath.Base(p), raw, err)
			}
		}
		for _, ref := range idx.Refs {
			ent, err := store.GetEntry(context.Background(), repo, ref.Scope, "", ref.ID)
			if err != nil || ent.LastPromptedAt != clk.Now().UnixMilli() {
				t.Fatalf("使用时间没有更新：%+v err=%v", ent, err)
			}
		}
	}
	if ref := acceptStep(t, store, repo, "msg-2").Files; len(ref) != 2 || ref[0].LastPromptedAt != clk.Now().UnixMilli() {
		t.Fatalf("记忆文件的使用时间异常：%+v", ref)
	}
}

func TestTurnStepsWritePromptedTimesOnce(t *testing.T) {
	clk := newFakeClock(time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC))
	store, repo, _ := newHandwrittenStore(t, clk)
	// 手改之后第一次读取会把新内容登记进结构化条目，之后不应再有任何写入。
	acceptStep(t, store, repo, "warm-up")
	before := snapshotFiles(t, store.RootDir())

	written := map[string]int{}
	store.writeFile = func(path string, data []byte, perm os.FileMode) error {
		written[filepath.Base(path)]++
		return atomicWriteFile(path, data, perm)
	}
	for step := range 20 {
		clk.Advance(40 * time.Second)
		acceptStep(t, store, repo, fmt.Sprintf("step-%d", step))
	}
	if len(written) != 0 {
		t.Fatalf("回合进行中不应写盘：%v", written)
	}
	if err := store.FlushPromptedIfDue(); err != nil {
		t.Fatal(err)
	}
	if len(written) != 1 || written[promptedFileName] != 1 {
		t.Fatalf("一轮最多写一次时间文件：%v", written)
	}
	after := snapshotFiles(t, store.RootDir())
	delete(after, promptedFileName)
	if len(after) != len(before) {
		t.Fatalf("文件集合变了：before=%d after=%d", len(before), len(after))
	}
	for name, raw := range before {
		if after[name] != raw {
			t.Fatalf("%s 不应变化", name)
		}
	}
}

func TestPromptedTimesAreThrottledAndFlushedOnExit(t *testing.T) {
	clk := newFakeClock(time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC))
	store, repo, _ := newHandwrittenStore(t, clk)
	writes := 0
	fail := false
	store.writeFile = func(path string, data []byte, perm os.FileMode) error {
		if filepath.Base(path) != promptedFileName {
			return atomicWriteFile(path, data, perm)
		}
		writes++
		if fail {
			return errors.New("disk full")
		}
		return atomicWriteFile(path, data, perm)
	}
	ids := acceptStep(t, store, repo, "turn-1").EntryIDs
	if err := store.FlushPromptedIfDue(); err != nil || writes != 1 {
		t.Fatalf("第一轮结束应写一次：writes=%d err=%v", writes, err)
	}
	clk.Advance(10 * time.Second)
	acceptStep(t, store, repo, "turn-2")
	if err := store.FlushPromptedIfDue(); err != nil || writes != 1 {
		t.Fatalf("30 秒内不应再写：writes=%d err=%v", writes, err)
	}

	fail = true
	if err := store.FlushPrompted(); err == nil {
		t.Fatal("写不下去时必须报错")
	}
	fail = false
	if err := store.FlushPrompted(); err != nil || writes != 3 {
		t.Fatalf("退出时应补写上次没写成的时间：writes=%d err=%v", writes, err)
	}
	if err := store.FlushPrompted(); err != nil || writes != 3 {
		t.Fatalf("没有新时间时不应重复写：writes=%d err=%v", writes, err)
	}

	reopened := NewStore(filepath.Dir(store.RootDir()), clk.Now)
	ent, err := reopened.GetEntry(context.Background(), repo, ScopeUser, "", ids[0])
	if err != nil || ent.LastPromptedAt != clk.Now().UnixMilli() {
		t.Fatalf("重开后应读回使用时间：%+v err=%v", ent, err)
	}
}

func TestUnreadablePromptedTimesDoNotBlockMemory(t *testing.T) {
	clk := newFakeClock(time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC))
	store, repo, _ := newHandwrittenStore(t, clk)
	path := filepath.Join(store.RootDir(), promptedFileName)
	if err := os.WriteFile(path, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	acceptStep(t, store, repo, "turn-1")
	if err := store.FlushPrompted(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || !json.Valid(raw) {
		t.Fatalf("损坏的时间文件应被重写：%s err=%v", raw, err)
	}
}

// TestLegacyPromptedTimesMoveToOwnFile 用旧版本写出的四份文件验证使用时间会搬进 prompted.json，正文文件之后不再携带时间。
func TestLegacyPromptedTimesMoveToOwnFile(t *testing.T) {
	const userAt, lessonAt, summaryAt = int64(1_700_000_001_000), int64(1_700_000_002_000), int64(1_700_000_003_000)
	clk := newFakeClock(time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC))
	store, repo := NewStore(t.TempDir(), clk.Now), t.TempDir()
	canonical, dir, err := store.ProjectDir(repo)
	if err != nil {
		t.Fatal(err)
	}
	userMD, learnedMD, summaryMD := "# User Memory\n\n- U\n", "# Project Learned Lessons\n\n- L\n", "S\n"
	legacy := map[string]any{
		filepath.Join(store.RootDir(), userEntriesFileName): userEntriesDoc{
			MarkdownHash: hashMarkdown(userMD),
			Entries:      []Entry{{ID: "u1", Scope: ScopeUser, Kind: KindPreference, Status: StatusActive, Ownership: OwnershipUserExplicit, Content: "U", LastPromptedAt: userAt}},
		},
		filepath.Join(store.RootDir(), userJSONName): []UserEntry{{ID: "u1", Content: "U", LastPromptedAt: userAt}},
		filepath.Join(dir, projectEntriesName): projectEntriesDoc{
			CanonicalPath: canonical, LearnedHash: hashMarkdown(learnedMD), SummaryHash: hashMarkdown(summaryMD),
			Entries: []Entry{
				{ID: "l1", Scope: ScopeProject, Kind: KindLesson, Status: StatusActive, Ownership: OwnershipProjectConvention, Content: "L", LastPromptedAt: lessonAt},
				{ID: "s1", Scope: ScopeProject, Kind: KindSummary, Status: StatusActive, Ownership: OwnershipModelInferred, Content: "S", LastPromptedAt: summaryAt},
			},
		},
		filepath.Join(dir, projectMetaName): ProjectMeta{CanonicalPath: canonical, LearnedLastPromptedAt: lessonAt, SummaryLastPromptedAt: summaryAt},
	}
	for path, doc := range legacy {
		raw, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		if err := atomicWriteFile(path, raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for path, text := range map[string]string{
		store.UserMemoryFilePath():          userMD,
		filepath.Join(dir, learnedFileName): learnedMD,
		filepath.Join(dir, summaryFileName): summaryMD,
	} {
		if err := atomicWriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	assertTimes := func(s *Store) {
		t.Helper()
		managed, err := s.ListManagedEntries(context.Background(), repo)
		if err != nil {
			t.Fatal(err)
		}
		if managed.UserEntries[0].LastPromptedAt != userAt || managed.ProjectLessons[0].LastPromptedAt != lessonAt || managed.ProjectSummaries[0].LastPromptedAt != summaryAt {
			t.Fatalf("旧时间丢失：%+v", managed)
		}
		users, err := s.ListUserEntries()
		if err != nil || users[0].LastPromptedAt != userAt {
			t.Fatalf("用户记忆旧时间丢失：%+v err=%v", users, err)
		}
		pm, err := s.LoadProjectMemory(repo)
		if err != nil || pm.LearnedLastPromptedAt != lessonAt || pm.SummaryLastPromptedAt != summaryAt {
			t.Fatalf("项目记忆旧时间丢失：%+v err=%v", pm, err)
		}
	}
	assertTimes(store)

	// 改动正文后旧字段会去掉，时间只剩 prompted.json 一份；重开仍能读到。
	if _, err := store.AddUserEntry("U2"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Learn(LearnInput{ProjectCWD: repo, Entry: "L2"}); err != nil {
		t.Fatal(err)
	}
	files := snapshotFiles(t, store.RootDir())
	for _, name := range []string{userEntriesFileName, userJSONName, projectEntriesName} {
		if strings.Contains(files[name], "lastPromptedAt") {
			t.Fatalf("%s 不应再携带使用时间：%s", name, files[name])
		}
	}
	assertTimes(NewStore(filepath.Dir(store.RootDir()), clk.Now))
}
