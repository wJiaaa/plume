package memory

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestManagedMemoryMultilineLessonRoundTripAndLegacyFormat(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	repo := t.TempDir()
	clockNow := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)

	store := NewStore(dataDir, func() time.Time { return clockNow })
	if _, err := store.Learn(LearnInput{
		ProjectCWD: repo,
		Entry:      "Keep initial single line rule",
	}); err != nil {
		t.Fatalf("Learn failed: %v", err)
	}

	listed, err := store.ListManagedEntries(ctx, repo)
	if err != nil {
		t.Fatalf("ListManagedEntries failed: %v", err)
	}
	if len(listed.ProjectLessons) != 1 {
		t.Fatalf("expected 1 project lesson, got %d", len(listed.ProjectLessons))
	}
	lessonID := listed.ProjectLessons[0].ID

	// 3.1: 把一条项目教训改成三段多行文字，重开存储再读 → 仍是一条，内容一字不差。
	multiline := strings.Join([]string{
		"第一段：执行 Go 命令必须设置 GOWORK=off。",
		"",
		"第二段：检查顺序如下：",
		"- 先跑单包测试",
		"  保留子项缩进说明",
		"",
		"第三段：完成后核对磁盘文件内容。",
	}, "\n")
	clockNow = clockNow.Add(5 * time.Minute)
	updated, err := store.UpdateEntryContent(ctx, UpdateEntryInput{
		Scope:      ScopeProject,
		ProjectCWD: repo,
		ID:         lessonID,
		Content:    multiline,
	})
	if err != nil {
		t.Fatalf("UpdateEntryContent multiline failed: %v", err)
	}
	if updated.Content != multiline {
		t.Fatalf("updated content mismatch:\ngot:  %q\nwant: %q", updated.Content, multiline)
	}
	if updated.UpdatedAt != clockNow.UnixMilli() {
		t.Fatalf("expected UpdatedAt=%d, got %d", clockNow.UnixMilli(), updated.UpdatedAt)
	}

	// 重开新 Store 实例分别通过结构化列表与 LoadProjectMemory 读取，验证均为 1 条且一字不差。
	reopened := NewStore(dataDir, func() time.Time { return clockNow })
	reListed, err := reopened.ListManagedEntries(ctx, repo)
	if err != nil {
		t.Fatalf("reopened ListManagedEntries failed: %v", err)
	}
	if len(reListed.ProjectLessons) != 1 {
		t.Fatalf("expected 1 lesson after reopen, got %d", len(reListed.ProjectLessons))
	}
	if reListed.ProjectLessons[0].Content != multiline {
		t.Fatalf("reopened structured content mismatch:\ngot:  %q\nwant: %q", reListed.ProjectLessons[0].Content, multiline)
	}
	pm, err := reopened.LoadProjectMemory(repo)
	if err != nil {
		t.Fatalf("reopened LoadProjectMemory failed: %v", err)
	}
	if len(pm.LearnedEntries) != 1 {
		t.Fatalf("expected 1 learned.md entry after reopen, got %d (raw=%q)", len(pm.LearnedEntries), pm.LearnedRaw)
	}
	if pm.LearnedEntries[0].Content != multiline {
		t.Fatalf("reopened learned.md content mismatch:\ngot:  %q\nwant: %q", pm.LearnedEntries[0].Content, multiline)
	}

	// 即使删掉 entries.json 仅靠 learned.md 重建，多行教训仍一字不差还原为 1 条。
	_, projDir, err := reopened.ProjectDir(repo)
	if err != nil {
		t.Fatalf("ProjectDir failed: %v", err)
	}
	if err := os.Remove(filepath.Join(projDir, projectEntriesName)); err != nil {
		t.Fatalf("remove entries.json for pure markdown roundtrip: %v", err)
	}
	mdOnlyStore := NewStore(dataDir, func() time.Time { return clockNow })
	mdOnlyList, err := mdOnlyStore.ListManagedEntries(ctx, repo)
	if err != nil {
		t.Fatalf("mdOnly ListManagedEntries failed: %v", err)
	}
	if len(mdOnlyList.ProjectLessons) != 1 || mdOnlyList.ProjectLessons[0].Content != multiline {
		t.Fatalf("pure learned.md roundtrip mismatch: %+v", mdOnlyList.ProjectLessons)
	}

	// 兼容旧单行格式文件（覆盖 learned.md 并删除 entries.json 模拟旧版仅有 learned.md 的场景）。
	legacyMD := "# Project Learned Memory\n\n- Old bullet one\n* Old star two\nbare legacy line\n"
	if err := os.WriteFile(filepath.Join(projDir, learnedFileName), []byte(legacyMD), 0o600); err != nil {
		t.Fatalf("write legacy learned.md: %v", err)
	}
	_ = os.Remove(filepath.Join(projDir, projectEntriesName))
	legacyStore := NewStore(dataDir, func() time.Time { return clockNow })
	legacyList, err := legacyStore.ListManagedEntries(ctx, repo)
	if err != nil {
		t.Fatalf("legacy ListManagedEntries failed: %v", err)
	}
	wantLegacy := []string{"Old bullet one", "Old star two", "bare legacy line"}
	if len(legacyList.ProjectLessons) != len(wantLegacy) {
		t.Fatalf("expected %d legacy entries, got %d", len(wantLegacy), len(legacyList.ProjectLessons))
	}
	for i, want := range wantLegacy {
		if legacyList.ProjectLessons[i].Content != want {
			t.Fatalf("legacy entry[%d] = %q, want %q", i, legacyList.ProjectLessons[i].Content, want)
		}
	}
}

func TestManagedMemoryDeleteAndRestoreProjectLessonsOrderAndFiles(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	repo := t.TempDir()
	clockNow := time.Date(2026, 6, 1, 11, 0, 0, 0, time.UTC)

	store := NewStore(dataDir, func() time.Time { return clockNow })
	var revokedEvents []RevocationEvent
	store.SetRevocationHooks(RevocationHooks{
		OnEntriesRevoked: func(_ context.Context, ev RevocationEvent) error {
			revokedEvents = append(revokedEvents, ev)
			return nil
		},
	})

	for idx, text := range []string{"Lesson alpha", "Lesson beta", "Lesson gamma"} {
		clockNow = clockNow.Add(time.Duration(idx+1) * time.Minute)
		if _, err := store.Learn(LearnInput{ProjectCWD: repo, Entry: text}); err != nil {
			t.Fatalf("Learn(%q) failed: %v", text, err)
		}
	}

	before, err := store.ListManagedEntries(ctx, repo)
	if err != nil {
		t.Fatalf("ListManagedEntries before delete: %v", err)
	}
	if len(before.ProjectLessons) != 3 {
		t.Fatalf("expected 3 project lessons, got %d", len(before.ProjectLessons))
	}
	midBefore := before.ProjectLessons[1]

	// 3.2: 删掉中间一条再恢复 → 顺序、内容、时间与删除前相同，entries.json 与 learned.md 两处一致；
	// 删除触发历史遮蔽回调，恢复后不再撤销已遮蔽的历史对话。
	clockNow = clockNow.Add(10 * time.Minute)
	delRes, err := store.DeleteEntry(ctx, DeleteEntryInput{
		Scope:      ScopeProject,
		ProjectCWD: repo,
		ID:         midBefore.ID,
		Confirmed:  true,
	})
	if err != nil {
		t.Fatalf("DeleteEntry failed: %v", err)
	}
	if len(revokedEvents) != 1 || len(delRes.Revocation.AffectedIDs) != 1 || delRes.Revocation.AffectedIDs[0] != midBefore.ID {
		t.Fatalf("expected DeleteMemory revocation hook for %s, got events=%+v res=%+v", midBefore.ID, revokedEvents, delRes.Revocation)
	}
	revGenAfterDelete := delRes.Revocation.RevocationGen

	afterDel, err := store.ListManagedEntries(ctx, repo)
	if err != nil {
		t.Fatalf("ListManagedEntries after delete: %v", err)
	}
	if len(afterDel.ProjectLessons) != 2 || afterDel.ProjectLessons[0].Content != "Lesson alpha" || afterDel.ProjectLessons[1].Content != "Lesson gamma" {
		t.Fatalf("unexpected lessons after delete: %+v", afterDel.ProjectLessons)
	}

	// 验证删除后下一次请求不包含被删条目。
	idxAfterDel, err := store.BuildThinIndex(ctx, ThinIndexOptions{SessionID: "s-del", ProjectCWD: repo})
	if err != nil {
		t.Fatalf("BuildThinIndex after delete: %v", err)
	}
	if strings.Contains(idxAfterDel.Text, "Lesson beta") {
		t.Fatalf("deleted lesson must not appear in prompt index: %s", idxAfterDel.Text)
	}

	clockNow = clockNow.Add(10 * time.Minute)
	restored, err := store.RestoreEntry(ctx, RestoreEntryInput{
		ProjectCWD: repo,
		Snapshot:   delRes.Snapshot,
	})
	if err != nil {
		t.Fatalf("RestoreEntry failed: %v", err)
	}
	if restored.Content != midBefore.Content || restored.UpdatedAt != midBefore.UpdatedAt || restored.CreatedAt != midBefore.CreatedAt {
		t.Fatalf("restored entry mismatch:\ngot:  %+v\nwant: %+v", restored, midBefore)
	}
	if len(revokedEvents) != 1 {
		t.Fatalf("restore must not re-fire revocation or un-mask history, got %d events", len(revokedEvents))
	}

	// 检查撤销世代号不倒退（历史遮蔽状态保持）。
	idxAfterRestore, err := store.BuildThinIndex(ctx, ThinIndexOptions{SessionID: "s-del", ProjectCWD: repo})
	if err != nil {
		t.Fatalf("BuildThinIndex after restore: %v", err)
	}
	if idxAfterRestore.RevocationGen < revGenAfterDelete {
		t.Fatalf("RevocationGen regressed from %d to %d", revGenAfterDelete, idxAfterRestore.RevocationGen)
	}
	if !strings.Contains(idxAfterRestore.Text, "Lesson beta") {
		t.Fatalf("restored lesson must reappear on next request: %s", idxAfterRestore.Text)
	}

	// 验证 entries.json 与 learned.md 两处顺序、内容、时间完全一致。
	afterRestore, err := store.ListManagedEntries(ctx, repo)
	if err != nil {
		t.Fatalf("ListManagedEntries after restore: %v", err)
	}
	wantOrder := []string{"Lesson alpha", "Lesson beta", "Lesson gamma"}
	if len(afterRestore.ProjectLessons) != len(wantOrder) {
		t.Fatalf("expected 3 lessons after restore, got %d", len(afterRestore.ProjectLessons))
	}
	for i, want := range wantOrder {
		if afterRestore.ProjectLessons[i].Content != want {
			t.Fatalf("structured lesson[%d] = %q, want %q", i, afterRestore.ProjectLessons[i].Content, want)
		}
	}
	if afterRestore.ProjectLessons[1].UpdatedAt != midBefore.UpdatedAt {
		t.Fatalf("restored UpdatedAt = %d, want %d", afterRestore.ProjectLessons[1].UpdatedAt, midBefore.UpdatedAt)
	}
	_, projDir, err := store.ProjectDir(repo)
	if err != nil {
		t.Fatalf("ProjectDir: %v", err)
	}
	learnedRaw, err := os.ReadFile(filepath.Join(projDir, learnedFileName))
	if err != nil {
		t.Fatalf("read learned.md: %v", err)
	}
	diskLessons := parseLearnedMarkdown(string(learnedRaw))
	if len(diskLessons) != len(wantOrder) {
		t.Fatalf("learned.md entries = %v, want %v", diskLessons, wantOrder)
	}
	for i, want := range wantOrder {
		if diskLessons[i] != want {
			t.Fatalf("learned.md[%d] = %q, want %q", i, diskLessons[i], want)
		}
	}
	rawEntriesJSON, err := os.ReadFile(filepath.Join(projDir, projectEntriesName))
	if err != nil {
		t.Fatalf("read entries.json: %v", err)
	}
	var pDoc projectEntriesDoc
	if err := json.Unmarshal(rawEntriesJSON, &pDoc); err != nil {
		t.Fatalf("unmarshal entries.json: %v", err)
	}
	var activeJSON []string
	for _, e := range pDoc.Entries {
		if e.Status == StatusActive && (e.Kind == KindLesson || e.Kind == KindConvention) {
			activeJSON = append(activeJSON, e.Content)
		}
	}
	if strings.Join(activeJSON, "|") != strings.Join(wantOrder, "|") {
		t.Fatalf("entries.json active lessons = %v, want %v", activeJSON, wantOrder)
	}
}

func TestManagedMemoryUserEditDeleteRestoreThreeFilesConsistent(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	clockNow := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	store := NewStore(dataDir, func() time.Time { return clockNow })

	var ids []string
	for idx, text := range []string{"User pref 1", "User pref 2", "User pref 3"} {
		clockNow = clockNow.Add(time.Duration(idx+1) * time.Minute)
		u, err := store.AddUserEntry(text)
		if err != nil {
			t.Fatalf("AddUserEntry(%q): %v", text, err)
		}
		ids = append(ids, u.ID)
	}

	// 3.3: 用户记忆编辑（含多行）、删除中间一条、再恢复 → user.json、user_entries.json、USER_MEMORY.md 三处一致。
	clockNow = clockNow.Add(5 * time.Minute)
	editedText := "User pref 2 line 1\n\nUser pref 2 line 2"
	edited, err := store.UpdateEntryContent(ctx, UpdateEntryInput{
		Scope:   ScopeUser,
		ID:      ids[1],
		Content: editedText,
	})
	if err != nil {
		t.Fatalf("UpdateEntryContent user failed: %v", err)
	}
	if edited.Content != editedText || edited.UpdatedAt != clockNow.UnixMilli() {
		t.Fatalf("unexpected edited user entry: %+v", edited)
	}

	assertUserFilesConsistent := func(want []string) {
		t.Helper()
		rawLegacy, err := os.ReadFile(filepath.Join(store.RootDir(), userJSONName))
		if err != nil {
			t.Fatalf("read user.json: %v", err)
		}
		var legacy []UserEntry
		if err := json.Unmarshal(rawLegacy, &legacy); err != nil {
			t.Fatalf("unmarshal user.json: %v", err)
		}
		if len(legacy) != len(want) {
			t.Fatalf("user.json len=%d want=%d (%+v)", len(legacy), len(want), legacy)
		}
		for i, w := range want {
			if legacy[i].Content != w {
				t.Fatalf("user.json[%d]=%q want=%q", i, legacy[i].Content, w)
			}
		}

		rawDoc, err := os.ReadFile(filepath.Join(store.RootDir(), userEntriesFileName))
		if err != nil {
			t.Fatalf("read user_entries.json: %v", err)
		}
		var uDoc userEntriesDoc
		if err := json.Unmarshal(rawDoc, &uDoc); err != nil {
			t.Fatalf("unmarshal user_entries.json: %v", err)
		}
		var active []string
		for _, e := range uDoc.Entries {
			if e.Status == StatusActive {
				active = append(active, e.Content)
			}
		}
		if len(active) != len(want) {
			t.Fatalf("user_entries.json active=%v want=%v", active, want)
		}
		for i, w := range want {
			if active[i] != w {
				t.Fatalf("user_entries.json[%d]=%q want=%q", i, active[i], w)
			}
		}

		rawMD, err := os.ReadFile(store.UserMemoryFilePath())
		if err != nil {
			t.Fatalf("read USER_MEMORY.md: %v", err)
		}
		parsedMD := parseLearnedMarkdown(string(rawMD))
		if len(parsedMD) != len(want) {
			t.Fatalf("USER_MEMORY.md parsed=%v want=%v (raw=%q)", parsedMD, want, string(rawMD))
		}
		for i, w := range want {
			if parsedMD[i] != w {
				t.Fatalf("USER_MEMORY.md[%d]=%q want=%q", i, parsedMD[i], w)
			}
		}
	}

	assertUserFilesConsistent([]string{"User pref 1", editedText, "User pref 3"})

	clockNow = clockNow.Add(5 * time.Minute)
	delRes, err := store.DeleteEntry(ctx, DeleteEntryInput{
		Scope:     ScopeUser,
		ID:        ids[1],
		Confirmed: true,
	})
	if err != nil {
		t.Fatalf("DeleteEntry user failed: %v", err)
	}
	assertUserFilesConsistent([]string{"User pref 1", "User pref 3"})

	clockNow = clockNow.Add(5 * time.Minute)
	restored, err := store.RestoreEntry(ctx, RestoreEntryInput{Snapshot: delRes.Snapshot})
	if err != nil {
		t.Fatalf("RestoreEntry user failed: %v", err)
	}
	if restored.UpdatedAt != edited.UpdatedAt || restored.CreatedAt != edited.CreatedAt || restored.Content != editedText {
		t.Fatalf("restored user entry mismatch: got=%+v want=%+v", restored, edited)
	}
	assertUserFilesConsistent([]string{"User pref 1", editedText, "User pref 3"})

	// 重开存储再读，多行用户记忆仍完整一致。
	reopened := NewStore(dataDir, func() time.Time { return clockNow })
	reList, err := reopened.ListManagedEntries(ctx, "")
	if err != nil {
		t.Fatalf("reopened ListManagedEntries user failed: %v", err)
	}
	if len(reList.UserEntries) != 3 || reList.UserEntries[1].Content != editedText || reList.UserEntries[1].UpdatedAt != edited.UpdatedAt {
		t.Fatalf("reopened user entries mismatch: %+v", reList.UserEntries)
	}
}

func TestManagedMemoryProjectSummaryEditDeleteRestore(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	repo := t.TempDir()
	clockNow := time.Date(2026, 6, 1, 13, 0, 0, 0, time.UTC)
	store := NewStore(dataDir, func() time.Time { return clockNow })

	sumEntry, err := store.UpsertEntry(ctx, repo, WritePolicy{}, Entry{
		Scope:     ScopeProject,
		Kind:      KindSummary,
		Ownership: OwnershipModelInferred,
		Source:    "summarizer",
		Content:   "## Overview\nOriginal project summary.",
	})
	if err != nil {
		t.Fatalf("UpsertEntry summary failed: %v", err)
	}

	// 3.4: 项目总结编辑、删除、恢复 → MEMORY.md 对应变化。
	clockNow = clockNow.Add(5 * time.Minute)
	newSummary := "## Overview\nUpdated architecture summary.\n\n## Conventions\nUse GOWORK=off."
	edited, err := store.UpdateEntryContent(ctx, UpdateEntryInput{
		Scope:      ScopeProject,
		ProjectCWD: repo,
		ID:         sumEntry.ID,
		Content:    newSummary,
	})
	if err != nil {
		t.Fatalf("UpdateEntryContent summary failed: %v", err)
	}
	if edited.UpdatedAt != clockNow.UnixMilli() {
		t.Fatalf("expected updated timestamp %d, got %d", clockNow.UnixMilli(), edited.UpdatedAt)
	}
	_, projDir, err := store.ProjectDir(repo)
	if err != nil {
		t.Fatalf("ProjectDir: %v", err)
	}
	summaryPath := filepath.Join(projDir, summaryFileName)
	rawAfterEdit, err := os.ReadFile(summaryPath)
	if err != nil {
		t.Fatalf("read MEMORY.md after edit: %v", err)
	}
	if strings.TrimSpace(string(rawAfterEdit)) != newSummary {
		t.Fatalf("MEMORY.md after edit mismatch:\ngot:  %q\nwant: %q", string(rawAfterEdit), newSummary)
	}

	clockNow = clockNow.Add(5 * time.Minute)
	delRes, err := store.DeleteEntry(ctx, DeleteEntryInput{
		Scope:      ScopeProject,
		ProjectCWD: repo,
		ID:         sumEntry.ID,
		Confirmed:  true,
	})
	if err != nil {
		t.Fatalf("DeleteEntry summary failed: %v", err)
	}
	if _, statErr := os.Stat(summaryPath); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("expected MEMORY.md removed after deleting sole summary, got err=%v", statErr)
	}

	clockNow = clockNow.Add(5 * time.Minute)
	restored, err := store.RestoreEntry(ctx, RestoreEntryInput{
		ProjectCWD: repo,
		Snapshot:   delRes.Snapshot,
	})
	if err != nil {
		t.Fatalf("RestoreEntry summary failed: %v", err)
	}
	if restored.UpdatedAt != edited.UpdatedAt || restored.Content != newSummary {
		t.Fatalf("restored summary mismatch: got=%+v want=%+v", restored, edited)
	}
	rawAfterRestore, err := os.ReadFile(summaryPath)
	if err != nil {
		t.Fatalf("read MEMORY.md after restore: %v", err)
	}
	if strings.TrimSpace(string(rawAfterRestore)) != newSummary {
		t.Fatalf("MEMORY.md after restore mismatch:\ngot:  %q\nwant: %q", string(rawAfterRestore), newSummary)
	}
}

func TestManagedMemoryRedactionSizeLimitsAndNextTurnPrompt(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	repo := t.TempDir()
	clockNow := time.Date(2026, 6, 1, 14, 0, 0, 0, time.UTC)
	store := NewStore(dataDir, func() time.Time { return clockNow })

	u, err := store.AddUserEntry("Initial user note")
	if err != nil {
		t.Fatalf("AddUserEntry: %v", err)
	}
	if _, err := store.Learn(LearnInput{ProjectCWD: repo, Entry: "Initial lesson note"}); err != nil {
		t.Fatalf("Learn: %v", err)
	}
	sum, err := store.UpsertEntry(ctx, repo, WritePolicy{}, Entry{
		Scope:     ScopeProject,
		Kind:      KindSummary,
		Ownership: OwnershipUserExplicit,
		Content:   "Initial summary note",
	})
	if err != nil {
		t.Fatalf("UpsertEntry summary: %v", err)
	}
	listed, err := store.ListManagedEntries(ctx, repo)
	if err != nil {
		t.Fatalf("ListManagedEntries: %v", err)
	}
	lessonID := listed.ProjectLessons[0].ID

	// 3.5: 正文里写假密钥保存 → 落盘内容已脱敏（项目教训与用户记忆均检查）。
	fakeKey := "sk-proj-1234567890abcdef1234567890abcdef12345678"
	editedLesson, err := store.UpdateEntryContent(ctx, UpdateEntryInput{
		Scope:      ScopeProject,
		ProjectCWD: repo,
		ID:         lessonID,
		Content:    "Use API key " + fakeKey + " in staging",
	})
	if err != nil {
		t.Fatalf("UpdateEntryContent lesson with secret: %v", err)
	}
	if strings.Contains(editedLesson.Content, fakeKey) {
		t.Fatalf("lesson content was not redacted: %q", editedLesson.Content)
	}
	_, projDir, _ := store.ProjectDir(repo)
	diskLearned, _ := os.ReadFile(filepath.Join(projDir, learnedFileName))
	diskEntries, _ := os.ReadFile(filepath.Join(projDir, projectEntriesName))
	if strings.Contains(string(diskLearned), fakeKey) || strings.Contains(string(diskEntries), fakeKey) {
		t.Fatalf("raw secret leaked to project disk files")
	}

	editedUser, err := store.UpdateEntryContent(ctx, UpdateEntryInput{
		Scope:   ScopeUser,
		ID:      u.ID,
		Content: "Token=" + fakeKey,
	})
	if err != nil {
		t.Fatalf("UpdateEntryContent user with secret: %v", err)
	}
	if strings.Contains(editedUser.Content, fakeKey) {
		t.Fatalf("user content was not redacted: %q", editedUser.Content)
	}
	diskUserMD, _ := os.ReadFile(store.UserMemoryFilePath())
	if strings.Contains(string(diskUserMD), fakeKey) {
		t.Fatalf("raw secret leaked to USER_MEMORY.md")
	}

	// 3.6: 内容超过上限 → 返回错误，原内容不变（单条教训超 500 runes + 总结超 32 KiB + 用户记忆超 500 runes）。
	prevLessonContent := editedLesson.Content
	if _, err := store.UpdateEntryContent(ctx, UpdateEntryInput{
		Scope:      ScopeProject,
		ProjectCWD: repo,
		ID:         lessonID,
		Content:    strings.Repeat("超", MaxLearnEntryRunes+1),
	}); !errors.Is(err, ErrEntryTooLong) {
		t.Fatalf("expected ErrEntryTooLong for lesson, got %v", err)
	}
	gotLesson, _ := store.GetEntry(ctx, repo, ScopeProject, "", lessonID)
	if gotLesson.Content != prevLessonContent {
		t.Fatalf("lesson mutated on oversize error: got=%q want=%q", gotLesson.Content, prevLessonContent)
	}

	prevUserContent := editedUser.Content
	if _, err := store.UpdateEntryContent(ctx, UpdateEntryInput{
		Scope:   ScopeUser,
		ID:      u.ID,
		Content: strings.Repeat("长", MaxLearnEntryRunes+1),
	}); !errors.Is(err, ErrEntryTooLong) {
		t.Fatalf("expected ErrEntryTooLong for user memory, got %v", err)
	}
	gotUser, _ := store.GetEntry(ctx, "", ScopeUser, "", u.ID)
	if gotUser.Content != prevUserContent {
		t.Fatalf("user entry mutated on oversize error: got=%q want=%q", gotUser.Content, prevUserContent)
	}

	if _, err := store.UpdateEntryContent(ctx, UpdateEntryInput{
		Scope:      ScopeProject,
		ProjectCWD: repo,
		ID:         sum.ID,
		Content:    strings.Repeat("A", MaxMemoryFileBytes+10),
	}); !errors.Is(err, ErrStorageLimitExceeded) {
		t.Fatalf("expected ErrStorageLimitExceeded for summary, got %v", err)
	}
	gotSum, _ := store.GetEntry(ctx, repo, ScopeProject, "", sum.ID)
	if gotSum.Content != "Initial summary note" {
		t.Fatalf("summary mutated on oversize error: got=%q", gotSum.Content)
	}

	// 验证 learned.md 整体字节数接近上限时，编辑超总字节上限报错且原内容不变。
	budgetRepo := t.TempDir()
	chunk := strings.Repeat("字", 460) // ~1384 字节/条，23 条 ≈ 31.8 KiB，加上 490 字后超 32 KiB
	for i := range 23 {
		if _, err := store.Learn(LearnInput{
			ProjectCWD: budgetRepo,
			Entry:      chunk + string(rune('a'+i)),
		}); err != nil {
			t.Fatalf("Learn budget fill %d: %v", i, err)
		}
	}
	if _, err := store.Learn(LearnInput{ProjectCWD: budgetRepo, Entry: "Short tail entry"}); err != nil {
		t.Fatalf("Learn short tail: %v", err)
	}
	budgetList, _ := store.ListManagedEntries(ctx, budgetRepo)
	tailEntry := budgetList.ProjectLessons[len(budgetList.ProjectLessons)-1]
	if _, err := store.UpdateEntryContent(ctx, UpdateEntryInput{
		Scope:      ScopeProject,
		ProjectCWD: budgetRepo,
		ID:         tailEntry.ID,
		Content:    strings.Repeat("满", 490),
	}); !errors.Is(err, ErrStorageLimitExceeded) {
		t.Fatalf("expected ErrStorageLimitExceeded when learned.md exceeds 32 KiB, got %v", err)
	}
	gotTail, _ := store.GetEntry(ctx, budgetRepo, ScopeProject, "", tailEntry.ID)
	if gotTail.Content != "Short tail entry" {
		t.Fatalf("tail lesson mutated on total-bytes overflow: got=%q", gotTail.Content)
	}

	// 失败后重试合法内容应成功。
	const updatedNextTurn = "Use fresh verified command make check-fast"
	// 先冻结同一会话首轮提示词。
	snap1, err := store.SnapshotForSession("sess-live", repo)
	if err != nil {
		t.Fatalf("SnapshotForSession before edit: %v", err)
	}
	idx1, err := store.BuildThinIndex(ctx, ThinIndexOptions{SessionID: "sess-live", ProjectCWD: repo})
	if err != nil {
		t.Fatalf("BuildThinIndex before edit: %v", err)
	}
	if strings.Contains(idx1.Text, updatedNextTurn) || strings.Contains(FormatPromptSection(snap1).Text, updatedNextTurn) {
		t.Fatalf("unexpected pre-edit content in prompt")
	}

	// 3.7: 编辑后同一会话发下一条消息 → 提示词用的是新内容。
	if _, err := store.UpdateEntryContent(ctx, UpdateEntryInput{
		Scope:      ScopeProject,
		ProjectCWD: repo,
		ID:         lessonID,
		Content:    updatedNextTurn,
	}); err != nil {
		t.Fatalf("retry UpdateEntryContent failed: %v", err)
	}
	snap2, err := store.SnapshotForSession("sess-live", repo)
	if err != nil {
		t.Fatalf("SnapshotForSession after edit: %v", err)
	}
	idx2, err := store.BuildThinIndex(ctx, ThinIndexOptions{SessionID: "sess-live", ProjectCWD: repo})
	if err != nil {
		t.Fatalf("BuildThinIndex after edit: %v", err)
	}
	if !strings.Contains(idx2.Text, updatedNextTurn) {
		t.Fatalf("next-turn BuildThinIndex missing updated content: %s", idx2.Text)
	}
	if !strings.Contains(FormatPromptSection(snap2).Text, updatedNextTurn) {
		t.Fatalf("next-turn SnapshotForSession missing updated content: %s", FormatPromptSection(snap2).Text)
	}
}

func TestManagedMemoryEdgeCasesAuthIsolationAndIdempotency(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	repoA := t.TempDir()
	repoB := t.TempDir()
	store := NewStore(dataDir, nil)

	// 空数据列举不报错。
	empty, err := store.ListManagedEntries(ctx, repoA)
	if err != nil {
		t.Fatalf("ListManagedEntries empty failed: %v", err)
	}
	if len(empty.UserEntries) != 0 || len(empty.ProjectLessons) != 0 || len(empty.ProjectSummaries) != 0 {
		t.Fatalf("expected all empty lists, got %+v", empty)
	}

	if _, err := store.Learn(LearnInput{ProjectCWD: repoA, Entry: "Only in project A"}); err != nil {
		t.Fatalf("Learn repoA: %v", err)
	}
	listA, _ := store.ListManagedEntries(ctx, repoA)
	entryA := listA.ProjectLessons[0]

	// 没权限的人：只读、隔离态或角色只读记忆权限均被拒绝。
	for _, policy := range []WritePolicy{
		{ReadOnly: true},
		{IsolatedContext: true},
		{MemoryAccess: "read"},
		{MemoryAccess: "none"},
	} {
		if _, err := store.UpdateEntryContent(ctx, UpdateEntryInput{
			Scope: ScopeProject, ProjectCWD: repoA, ID: entryA.ID, Content: "Denied edit", Policy: policy,
		}); !errors.Is(err, ErrWriteForbidden) {
			t.Fatalf("UpdateEntryContent policy=%+v expected ErrWriteForbidden, got %v", policy, err)
		}
		if _, err := store.DeleteEntry(ctx, DeleteEntryInput{
			Scope: ScopeProject, ProjectCWD: repoA, ID: entryA.ID, Confirmed: true, Policy: policy,
		}); !errors.Is(err, ErrWriteForbidden) {
			t.Fatalf("DeleteEntry policy=%+v expected ErrWriteForbidden, got %v", policy, err)
		}
	}

	// 未确认删除报错。
	if _, err := store.DeleteEntry(ctx, DeleteEntryInput{
		Scope: ScopeProject, ProjectCWD: repoA, ID: entryA.ID, Confirmed: false,
	}); !errors.Is(err, ErrConfirmationRequired) {
		t.Fatalf("expected ErrConfirmationRequired, got %v", err)
	}

	// 别的项目的数据不能交叉读取、编辑、删除或恢复。
	listB, err := store.ListManagedEntries(ctx, repoB)
	if err != nil {
		t.Fatalf("ListManagedEntries repoB: %v", err)
	}
	if len(listB.ProjectLessons) != 0 {
		t.Fatalf("project B leaked entries from project A: %+v", listB.ProjectLessons)
	}
	if _, err := store.UpdateEntryContent(ctx, UpdateEntryInput{
		Scope: ScopeProject, ProjectCWD: repoB, ID: entryA.ID, Content: "Cross-project hijack",
	}); !errors.Is(err, ErrEntryNotFound) {
		t.Fatalf("expected ErrEntryNotFound editing project A entry via project B, got %v", err)
	}

	// 空内容编辑报错。
	if _, err := store.UpdateEntryContent(ctx, UpdateEntryInput{
		Scope: ScopeProject, ProjectCWD: repoA, ID: entryA.ID, Content: "   \n  ",
	}); !errors.Is(err, ErrEmptyEntry) {
		t.Fatalf("expected ErrEmptyEntry, got %v", err)
	}

	// 重复提交相同编辑幂等，不会多出条目。
	for range 2 {
		if _, err := store.UpdateEntryContent(ctx, UpdateEntryInput{
			Scope: ScopeProject, ProjectCWD: repoA, ID: entryA.ID, Content: "Idempotent content",
		}); err != nil {
			t.Fatalf("repeated UpdateEntryContent failed: %v", err)
		}
	}
	afterDupEdit, _ := store.ListManagedEntries(ctx, repoA)
	if len(afterDupEdit.ProjectLessons) != 1 || afterDupEdit.ProjectLessons[0].Content != "Idempotent content" {
		t.Fatalf("unexpected entries after duplicate edit: %+v", afterDupEdit.ProjectLessons)
	}

	// 删除后重复删除返回 ErrEntryNotFound；跨项目恢复被拒；重复恢复幂等。
	delRes, err := store.DeleteEntry(ctx, DeleteEntryInput{
		Scope: ScopeProject, ProjectCWD: repoA, ID: entryA.ID, Confirmed: true,
	})
	if err != nil {
		t.Fatalf("DeleteEntry repoA: %v", err)
	}
	if _, err := store.DeleteEntry(ctx, DeleteEntryInput{
		Scope: ScopeProject, ProjectCWD: repoA, ID: entryA.ID, Confirmed: true,
	}); !errors.Is(err, ErrEntryNotFound) {
		t.Fatalf("expected ErrEntryNotFound on duplicate delete, got %v", err)
	}
	if _, err := store.RestoreEntry(ctx, RestoreEntryInput{
		ProjectCWD: repoB,
		Snapshot:   delRes.Snapshot,
	}); !errors.Is(err, ErrEntryNotFound) {
		t.Fatalf("expected ErrEntryNotFound restoring project A snapshot into project B, got %v", err)
	}
	if _, err := store.RestoreEntry(ctx, RestoreEntryInput{
		ProjectCWD: repoA,
		Snapshot:   delRes.Snapshot,
		Policy:     WritePolicy{ReadOnly: true},
	}); !errors.Is(err, ErrWriteForbidden) {
		t.Fatalf("expected ErrWriteForbidden on read-only restore, got %v", err)
	}
	for range 2 {
		if _, err := store.RestoreEntry(ctx, RestoreEntryInput{
			ProjectCWD: repoA,
			Snapshot:   delRes.Snapshot,
		}); err != nil {
			t.Fatalf("idempotent RestoreEntry failed: %v", err)
		}
	}
	afterDupRestore, _ := store.ListManagedEntries(ctx, repoA)
	if len(afterDupRestore.ProjectLessons) != 1 || afterDupRestore.ProjectLessons[0].Content != "Idempotent content" {
		t.Fatalf("unexpected entries after duplicate restore: %+v", afterDupRestore.ProjectLessons)
	}
}

// TestLearnedMarkdownKeepsMultilineEntryAfterTrailingSpaceTrim 验证外部编辑器去掉空行缩进后，多段记忆仍解析为同一条。
func TestLearnedMarkdownKeepsMultilineEntryAfterTrailingSpaceTrim(t *testing.T) {
	want := []string{"第一段\n\n第二段\n\n\n第三段", "另一条"}
	rendered := renderLearnedMarkdown(want)
	if got := parseLearnedMarkdown(rendered); !slices.Equal(got, want) {
		t.Fatalf("原样往返不一致：got=%q want=%q", got, want)
	}
	lines := strings.Split(rendered, "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " ")
	}
	if got := parseLearnedMarkdown(strings.Join(lines, "\n")); !slices.Equal(got, want) {
		t.Fatalf("去掉行尾空格后条目被拆开：got=%q want=%q", got, want)
	}
	legacy := "# Learned\n\n- 甲\n\n- 乙\n丙\n"
	if got := parseLearnedMarkdown(legacy); !slices.Equal(got, []string{"甲", "乙", "丙"}) {
		t.Fatalf("旧格式解析变化：got=%q", got)
	}
}
