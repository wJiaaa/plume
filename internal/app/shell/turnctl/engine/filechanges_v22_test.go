// filechanges_v22_test.go 验证非 Git 目录下 v2.2 file_will_write 与 file_changed 全五态 PreImageState 语义与无伪造快照约束。
package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/core/agent"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/filechanges"
)

func TestFileObserverV22PreImageStatesNonGit(t *testing.T) {
	ctx := context.Background()

	t.Run("missing_new_empty_file_undoes_by_deleting", func(t *testing.T) {
		ws, dataDir := t.TempDir(), t.TempDir()
		fcMgr := filechanges.NewManager(dataDir)
		obs, err := BeginFileObservation(ctx, fcMgr, agent.TurnRequest{
			SessionID: "s-missing", Scope: workspace.Scope{CWD: ws, DataDir: dataDir},
		}, false, dataDir)
		if err != nil {
			t.Fatal(err)
		}
		defer obs.Close()

		target := filepath.Join(ws, "created_empty.txt")
		obs.RecordFileWillWrite(pluginapi.EngineTurnEvent{Kind: "file_will_write", DiffPath: "created_empty.txt", PreImageState: pluginapi.EngineFilePreImageMissing})
		if err := os.WriteFile(target, []byte(""), 0o644); err != nil {
			t.Fatal(err)
		}
		obs.RecordFileChanged(pluginapi.EngineTurnEvent{Kind: "file_changed", DiffPath: "created_empty.txt", PreImageState: pluginapi.EngineFilePreImageMissing})
		ref := obs.Finish(ctx)
		obs.Close()
		if ref == nil || len(ref.IDs) != 1 {
			t.Fatalf("expected 1 snapshot for newly created empty file, got %+v", ref)
		}
		if _, err := fcMgr.UndoFiles("s-missing", ws, ref.IDs, nil); err != nil {
			t.Fatalf("UndoFiles failed: %v", err)
		}
		if _, err := os.Stat(target); !os.IsNotExist(err) {
			t.Fatalf("newly created empty file must be deleted on undo, err=%v", err)
		}
	})

	t.Run("empty_existing_file_undoes_to_empty_without_deleting", func(t *testing.T) {
		ws, dataDir := t.TempDir(), t.TempDir()
		target := filepath.Join(ws, "was_empty.txt")
		if err := os.WriteFile(target, []byte(""), 0o644); err != nil {
			t.Fatal(err)
		}
		fcMgr := filechanges.NewManager(dataDir)
		obs, err := BeginFileObservation(ctx, fcMgr, agent.TurnRequest{
			SessionID: "s-empty", Scope: workspace.Scope{CWD: ws, DataDir: dataDir},
		}, false, dataDir)
		if err != nil {
			t.Fatal(err)
		}
		defer obs.Close()

		obs.RecordFileWillWrite(pluginapi.EngineTurnEvent{Kind: "file_will_write", DiffPath: "was_empty.txt", PreImageState: pluginapi.EngineFilePreImageEmpty})
		if err := os.WriteFile(target, []byte("filled\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		obs.RecordFileChanged(pluginapi.EngineTurnEvent{Kind: "file_changed", DiffPath: "was_empty.txt", PreImageState: pluginapi.EngineFilePreImageEmpty})
		ref := obs.Finish(ctx)
		obs.Close()
		if ref == nil || len(ref.IDs) != 1 {
			t.Fatalf("expected 1 snapshot for pre-existing empty file, got %+v", ref)
		}
		if _, err := fcMgr.UndoFiles("s-empty", ws, ref.IDs, nil); err != nil {
			t.Fatalf("UndoFiles failed: %v", err)
		}
		raw, err := os.ReadFile(target)
		if err != nil || string(raw) != "" {
			t.Fatalf("pre-existing empty file must be restored empty (not deleted), got=%q err=%v", string(raw), err)
		}
	})

	t.Run("deleted_and_emptied_files_restore_original_content", func(t *testing.T) {
		ws, dataDir := t.TempDir(), t.TempDir()
		delPath := filepath.Join(ws, "gone.txt")
		clrPath := filepath.Join(ws, "cleared.txt")
		if err := os.WriteFile(delPath, []byte("original-gone\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(clrPath, []byte("original-cleared\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		fcMgr := filechanges.NewManager(dataDir)
		obs, err := BeginFileObservation(ctx, fcMgr, agent.TurnRequest{
			SessionID: "s-del", Scope: workspace.Scope{CWD: ws, DataDir: dataDir},
		}, false, dataDir)
		if err != nil {
			t.Fatal(err)
		}
		defer obs.Close()

		obs.RecordFileWillWrite(pluginapi.EngineTurnEvent{Kind: "file_will_write", DiffPath: "gone.txt", PreImageState: pluginapi.EngineFilePreImagePresent})
		obs.RecordFileWillWrite(pluginapi.EngineTurnEvent{Kind: "file_will_write", DiffPath: "cleared.txt", PreImageState: pluginapi.EngineFilePreImagePresent})
		if err := os.Remove(delPath); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(clrPath, []byte(""), 0o644); err != nil {
			t.Fatal(err)
		}
		obs.RecordFileChanged(pluginapi.EngineTurnEvent{Kind: "file_changed", DiffPath: "gone.txt", PreImageState: pluginapi.EngineFilePreImageDeleted})
		obs.RecordFileChanged(pluginapi.EngineTurnEvent{Kind: "file_changed", DiffPath: "cleared.txt", PreImageState: pluginapi.EngineFilePreImageDeleted})
		ref := obs.Finish(ctx)
		obs.Close()
		if ref == nil || len(ref.IDs) != 2 {
			t.Fatalf("expected 2 snapshots for deleted+emptied files, got %+v", ref)
		}
		if _, err := fcMgr.UndoFiles("s-del", ws, ref.IDs, nil); err != nil {
			t.Fatalf("UndoFiles failed: %v", err)
		}
		if got, err := os.ReadFile(delPath); err != nil || string(got) != "original-gone\n" {
			t.Fatalf("deleted file not restored: got=%q err=%v", string(got), err)
		}
		if got, err := os.ReadFile(clrPath); err != nil || string(got) != "original-cleared\n" {
			t.Fatalf("cleared file not restored: got=%q err=%v", string(got), err)
		}
	})

	t.Run("unknown_preimage_blackbox_write_never_fabricates_snapshot", func(t *testing.T) {
		ws, dataDir := t.TempDir(), t.TempDir()
		target := filepath.Join(ws, "blackbox.txt")
		if err := os.WriteFile(target, []byte("mutated-by-blackbox\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		fcMgr := filechanges.NewManager(dataDir)
		obs, err := BeginFileObservation(ctx, fcMgr, agent.TurnRequest{
			SessionID: "s-unknown", Scope: workspace.Scope{CWD: ws, DataDir: dataDir},
		}, false, dataDir)
		if err != nil {
			t.Fatal(err)
		}
		defer obs.Close()

		obs.RecordFileChanged(pluginapi.EngineTurnEvent{
			Kind:          "file_changed",
			DiffPath:      "blackbox.txt",
			DiffNew:       "mutated-by-blackbox\n",
			PreImageState: pluginapi.EngineFilePreImageUnknown,
		})
		ref := obs.Finish(ctx)
		obs.Close()
		if ref == nil || len(ref.IDs) != 0 || !strings.Contains(ref.Warning, "不支持自动快照撤回") {
			t.Fatalf("unknown pre-image in non-Git dir must record honest warning with 0 fabricated IDs, got %+v", ref)
		}
	})
}
