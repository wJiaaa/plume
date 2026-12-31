// memory_markdown_test.go 验证程序增、改、删一条记忆时只动对应的行，用户手写的标题、段落、表格和换行风格保持原样。
package memory

import (
	"context"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func entriesOf(raw string) []Entry {
	seen := map[string]bool{}
	var out []Entry
	for i, content := range parseLearnedMarkdown(raw) {
		if key := normalizeMemoryKey(content); !seen[key] {
			seen[key] = true
			out = append(out, Entry{ID: fmt.Sprintf("e%d", i), Content: content})
		}
	}
	return out
}

func markdownKeys(contents []string) []string {
	set := map[string]bool{}
	for _, content := range contents {
		set[normalizeMemoryKey(content)] = true
	}
	return slices.Sorted(maps.Keys(set))
}

func TestUpdateMarkdownTouchesOnlyChangedLines(t *testing.T) {
	index := func(entries []Entry, content string) int {
		i := slices.IndexFunc(entries, func(e Entry) bool { return e.Content == content })
		if i < 0 {
			t.Fatalf("找不到条目 %q", content)
		}
		return i
	}
	drop := func(content string) func([]Entry) []Entry {
		return func(e []Entry) []Entry { i := index(e, content); return slices.Delete(e, i, i+1) }
	}
	edit := func(from, to string) func([]Entry) []Entry {
		return func(e []Entry) []Entry { e[index(e, from)].Content = to; return e }
	}
	add := func(content string) func([]Entry) []Entry {
		return func(e []Entry) []Entry { return append(e, Entry{ID: "new", Content: content}) }
	}
	const doc = handwrittenMarkdown
	cases := []struct {
		name   string
		raw    string
		change func([]Entry) []Entry
		want   string
	}{
		{"unchanged", doc, func(e []Entry) []Entry { return e }, doc},
		{"append", doc, add("新的一条"), doc + "- 新的一条\n"},
		{"append multiline", doc, add("第一行\n\n第三行"), doc + "- 第一行\n  \n  第三行\n"},
		{"append without final newline", "# 标题\n段落", add("新的一条"), "# 标题\n段落\n- 新的一条\n"},
		{"delete paragraph", doc, drop("再动手。"), strings.Replace(doc, "再动手。\n", "", 1)},
		{"delete table row", doc, drop("| make | 构建 |"), strings.Replace(doc, "| make | 构建 |\n", "", 1)},
		{"delete repeated row", doc, drop("| --- | --- |"), strings.ReplaceAll(doc, "| --- | --- |\n", "")},
		{"delete multiline", doc, drop("用减号写的条目\n续行说明"), strings.Replace(doc, "- 用减号写的条目\n  续行说明\n", "", 1)},
		{"edit keeps star", doc, edit("用星号写的条目", "改过的条目"), strings.Replace(doc, "* 用星号写的条目", "* 改过的条目", 1)},
		{"edit keeps table", doc, edit("| go test | 测试 |", "| go vet | 检查 |"), strings.Replace(doc, "| go test | 测试 |", "| go vet | 检查 |", 1)},
		{"edit to heading text", doc, edit("再动手。", "# 不是标题"), strings.Replace(doc, "再动手。", "- # 不是标题", 1)},
		{"edit case only", "# A\n\n- foo\n", edit("foo", "Foo"), "# A\n\n- Foo\n"},
		{"crlf and bom", "\uFEFF# 标题\r\n\r\n- a\r\n- b\r\n", func(e []Entry) []Entry { return add("c")(drop("a")(e)) }, "\uFEFF# 标题\r\n\r\n- b\r\n- c\r\n"},
		{"delete last keeps own heading", "# 我的标题\n\n- a\n", drop("a"), "# 我的标题\n\n"},
		{"delete last drops default heading", learnedHeader + "- a\n", drop("a"), ""},
		{"empty file gets default heading", "", add("a"), learnedHeader + "- a\n"},
		{"restore between", "## X\n- a\n\n## Y\n- c\n", func(e []Entry) []Entry { return slices.Insert(e, 1, Entry{ID: "b", Content: "b"}) }, "## X\n- a\n- b\n\n## Y\n- c\n"},
		{"restore first", "## X\n- b\n", func(e []Entry) []Entry { return slices.Insert(e, 0, Entry{ID: "a", Content: "a"}) }, "## X\n- a\n- b\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base := entriesOf(tc.raw)
			got, changed := updateMarkdown(tc.raw, learnedHeader, base, tc.change(slices.Clone(base)))
			if got != tc.want || changed != (got != tc.raw) {
				t.Fatalf("changed=%v\n got: %q\nwant: %q", changed, got, tc.want)
			}
		})
	}
}

// TestUpdateMarkdownStaysInSyncUnderRandomEdits 随机增删改上千次，写回后的条目必须与目标一致，标题行一行不少。
func TestUpdateMarkdownStaysInSyncUnderRandomEdits(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	texts := []string{"普通一条", "带\n续行", "带\n\n空行", "| a | b |", "* 星号开头", "- 减号开头", "# 井号开头", "Mixed Case", "1. 编号"}
	starts := []string{handwrittenMarkdown, strings.ReplaceAll(handwrittenMarkdown, "\n", "\r\n"), "段落\n  续行\n## 尾标题", ""}
	headings := func(raw string) []string {
		var out []string
		for _, line := range strings.Split(normalizeMarkdownText(raw), "\n") {
			if strings.HasPrefix(line, "#") && line != strings.TrimSpace(learnedHeader) {
				out = append(out, line)
			}
		}
		return out
	}
	for round := range 200 {
		raw := starts[round%len(starts)]
		base := entriesOf(raw)
		wantHeadings := headings(raw)
		for step := range 12 {
			next := slices.Clone(base)
			content := fmt.Sprintf("%s %d-%d", texts[rng.IntN(len(texts))], round, step)
			switch op := rng.IntN(3); {
			case op == 0 || len(next) == 0:
				next = slices.Insert(next, rng.IntN(len(next)+1), Entry{ID: fmt.Sprintf("n%d", step), Content: content})
			case op == 1:
				next[rng.IntN(len(next))].Content = content
			default:
				i := rng.IntN(len(next))
				next = slices.Delete(next, i, i+1)
			}
			out, _ := updateMarkdown(raw, learnedHeader, base, next)
			var wantContents []string
			for _, e := range next {
				wantContents = append(wantContents, e.Content)
			}
			if got, want := markdownKeys(parseLearnedMarkdown(out)), markdownKeys(wantContents); !slices.Equal(got, want) {
				t.Fatalf("条目对不上：\n from %q\n   to %q\n  got %q\n want %q", raw, out, got, want)
			}
			if got := headings(out); !slices.Equal(got, wantHeadings) {
				t.Fatalf("标题变了：%q -> %q\n%q", wantHeadings, got, out)
			}
			raw, base = out, next
		}
	}
}

func TestProgramEditsKeepHandwrittenMarkdown(t *testing.T) {
	clk := newFakeClock(time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC))
	store, repo, learnedPath := newHandwrittenStore(t, clk)
	ctx := context.Background()

	// 程序在用户手改之后直接新增，中间没有任何一次读取。
	if _, err := store.Learn(LearnInput{ProjectCWD: repo, Entry: "程序新增"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddUserEntry("程序新增"); err != nil {
		t.Fatal(err)
	}
	assertFiles := func(want string) {
		t.Helper()
		for _, p := range []string{learnedPath, store.UserMemoryFilePath()} {
			if raw, err := os.ReadFile(p); err != nil || string(raw) != want {
				t.Fatalf("%s 内容不符：\n got: %q\nwant: %q\nerr=%v", p, raw, want, err)
			}
		}
	}
	assertFiles(handwrittenMarkdown + "- 程序新增\n")

	managed, err := store.ListManagedEntries(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	pick := func(entries []Entry, content string) string {
		t.Helper()
		for _, e := range entries {
			if e.Content == content {
				return e.ID
			}
		}
		t.Fatalf("找不到条目 %q", content)
		return ""
	}
	var restore []DeletedEntrySnapshot
	for _, in := range []DeleteEntryInput{
		{Scope: ScopeProject, ProjectCWD: repo, ID: pick(managed.ProjectLessons, "再动手。"), Confirmed: true},
		{Scope: ScopeUser, ID: pick(managed.UserEntries, "再动手。"), Confirmed: true},
	} {
		res, err := store.DeleteEntry(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		restore = append(restore, res.Snapshot)
	}
	assertFiles(strings.Replace(handwrittenMarkdown, "再动手。\n", "", 1) + "- 程序新增\n")
	for _, snap := range restore {
		if _, err := store.RestoreEntry(ctx, RestoreEntryInput{ProjectCWD: repo, Snapshot: snap}); err != nil {
			t.Fatal(err)
		}
	}
	assertFiles(strings.Replace(handwrittenMarkdown, "再动手。\n", "- 再动手。\n", 1) + "- 程序新增\n")

	// 整类清空连用户写的标题一起清掉。
	for _, req := range []DeleteMemoryRequest{
		{Scope: ScopeUser, Confirmed: true},
		{Scope: ScopeProject, ProjectCWD: repo, Kinds: []EntryKind{KindLesson, KindConvention}, Confirmed: true},
	} {
		if _, err := store.DeleteMemory(ctx, req); err != nil {
			t.Fatal(err)
		}
	}
	assertFiles("")
}

func TestHandwrittenProjectWithoutEntriesKeepsStableIDs(t *testing.T) {
	clk := newFakeClock(time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC))
	store, repo := NewStore(t.TempDir(), clk.Now), t.TempDir()
	_, dir, err := store.ProjectDir(repo)
	if err != nil {
		t.Fatal(err)
	}
	if err := atomicWriteFile(dir+"/"+learnedFileName, []byte(handwrittenMarkdown), 0o600); err != nil {
		t.Fatal(err)
	}
	first := acceptStep(t, store, repo, "msg-1")
	second := acceptStep(t, store, repo, "msg-2")
	if !slices.Equal(first.EntryIDs, second.EntryIDs) || first.Text != second.Text {
		t.Fatalf("两次读取的编号与顺序应一致：\n%s\n%s", first.Text, second.Text)
	}
	if files := snapshotFiles(t, store.RootDir()); len(files) != 1 || files[learnedFileName] != handwrittenMarkdown {
		t.Fatalf("发消息不应写任何记忆文件：%v", slices.Sorted(maps.Keys(files)))
	}
	ent, err := store.GetEntry(context.Background(), repo, ScopeProject, "", first.EntryIDs[0])
	if err != nil || ent.LastPromptedAt != clk.Now().UnixMilli() {
		t.Fatalf("使用时间应能对上条目：%+v err=%v", ent, err)
	}
}

// 在 Markdown 里改几个字，还是原来那条：编号、创建时间不变，别的地方引用的 memory:// 地址不断。
func TestEditingALineKeepsTheEntryIdentity(t *testing.T) {
	entry := func(id, content string) Entry {
		return Entry{ID: id, Scope: ScopeProject, Kind: KindLesson, Revision: 1, Ownership: OwnershipProjectConvention, Status: StatusActive, CreatedAt: 100, UpdatedAt: 100, Content: content}
	}
	existing := []Entry{
		entry("lint", "提交前先跑 make check-fast"),
		entry("port", "本地服务用 8080 端口"),
		entry("gone", "周五不要发版"),
	}
	got := reconcileBulletsWithMarkdown(existing, ScopeProject, KindLesson, []string{
		"本地服务用 9090 端口", "提交前先跑 make check-fast 和单测", "图标一律用 SVG",
	}, OwnershipUserExplicit, "markdown_edit", 200)

	byID := map[string]Entry{}
	var added []Entry
	for _, e := range got {
		if e.ID == "lint" || e.ID == "port" || e.ID == "gone" {
			byID[e.ID] = e
		} else {
			added = append(added, e)
		}
	}
	for id, content := range map[string]string{"lint": "提交前先跑 make check-fast 和单测", "port": "本地服务用 9090 端口"} {
		e := byID[id]
		if e.Status != StatusActive || e.Content != content || e.CreatedAt != 100 || e.UpdatedAt != 200 || e.Revision != 2 || e.Ownership != OwnershipUserExplicit {
			t.Errorf("%s 应原地更新：%+v", id, e)
		}
	}
	if byID["gone"].Status != StatusRevoked {
		t.Errorf("删掉的行仍要撤销：%+v", byID["gone"])
	}
	if len(added) != 1 || added[0].Content != "图标一律用 SVG" || added[0].CreatedAt != 200 {
		t.Errorf("全新的行才新建条目：%+v", added)
	}
}
