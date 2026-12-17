// bots_memory_test.go 验证 Bots 配置页的记忆读写：增改删落到核心项目记忆、修改不改错条、序号错位时拒绝，以及 Git 仓库共用提示。
package collab

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	viewsbots "plume/internal/app/state/extensions/views/collab/bots"
	"plume/internal/core/commands/memory"
)

func TestBotMemoryOpsWriteProjectMemoryOfBotFolder(t *testing.T) {
	store := memory.NewStore(t.TempDir(), nil)
	home := t.TempDir()
	run := func(op viewsbots.MemoryOp) (viewsbots.MemoryState, error) {
		err := applyBotMemoryOp(store, home, op)
		st, loadErr := loadBotMemory(store, home)
		if loadErr != nil {
			t.Fatalf("load: %v", loadErr)
		}
		return st, err
	}
	for _, text := range []string{"回答要简短", "用中文回答", "回答要简短一些"} {
		if _, err := run(viewsbots.MemoryOp{Kind: viewsbots.MemoryAdd, Text: text}); err != nil {
			t.Fatalf("add %q: %v", text, err)
		}
	}
	// 「回答要简短」被第三条包含：按文本替换会改错条，这里必须只改第三条。
	st, err := run(viewsbots.MemoryOp{Kind: viewsbots.MemoryEdit, Index: 2, Old: "回答要简短一些", Text: "回答控制在三句以内"})
	if err != nil || !slices.Equal(st.Entries, []string{"回答要简短", "用中文回答", "回答控制在三句以内"}) || !st.Enabled || st.SharedWith != "" {
		t.Fatalf("edit: err=%v state=%+v", err, st)
	}
	if _, err := run(viewsbots.MemoryOp{Kind: viewsbots.MemoryDelete, Index: 0, Old: "过期的内容"}); !errors.Is(err, errBotMemoryChanged) {
		t.Fatalf("序号对不上应拒绝删除，got %v", err)
	}
	st, err = run(viewsbots.MemoryOp{Kind: viewsbots.MemoryDelete, Index: 0, Old: "回答要简短"})
	if err != nil || !slices.Equal(st.Entries, []string{"用中文回答", "回答控制在三句以内"}) {
		t.Fatalf("delete: err=%v state=%+v", err, st)
	}
	// 新内容记不进去时旧条要记回去（排到最后），不能丢。
	if st, err := run(viewsbots.MemoryOp{Kind: viewsbots.MemoryEdit, Index: 0, Old: "用中文回答", Text: "  "}); err == nil || !slices.Equal(st.Entries, []string{"回答控制在三句以内", "用中文回答"}) {
		t.Fatalf("新内容记不进去时应恢复旧条: err=%v state=%+v", err, st)
	}
}

func TestBotMemoryReportsSharedGitRepository(t *testing.T) {
	store := memory.NewStore(t.TempDir(), nil)
	repo := t.TempDir()
	home := filepath.Join(repo, "bots", "b000000000001")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := loadBotMemory(store, home)
	if err != nil || st.SharedWith == "" || canonicalDir(st.SharedWith) != canonicalDir(repo) {
		t.Fatalf("目录在 Git 仓库里时应提示共用: err=%v state=%+v", err, st)
	}
}
