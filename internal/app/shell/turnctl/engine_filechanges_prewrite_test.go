// engine_filechanges_prewrite_test.go 验证非 Git 目录下外部引擎仅发 tool_start 路径与空 DiffOld/DiffNew 时的写前快照与一键撤回。
package turnctl

import (
	"context"
	"encoding/json"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"plume/internal/app/state"
	"plume/internal/core/session"
)

func TestPluginEngineNonGitPreWriteSnapshotAndUndo(t *testing.T) {
	ws := t.TempDir() // 纯非 Git 目录
	existingPath := filepath.Join(ws, "existing.txt")
	deletedPath := filepath.Join(ws, "obsolete.txt")
	createdPath := filepath.Join(ws, "created.txt")
	secretPath := filepath.Join(ws, ".env")
	if err := os.WriteFile(existingPath, []byte("old-content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(deletedPath, []byte("to-be-deleted\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secretPath, []byte("API_KEY=old\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	runner := newMockEngineRunner()
	runner.onRun = func(_ context.Context, _ string, req pluginapi.EngineTurnRequest, emit func(pluginapi.EngineTurnEvent)) (pluginapi.EngineTurnResult, error) {
		inputRaw, _ := json.Marshal(map[string]any{
			"path": "existing.txt",
			"changes": []map[string]any{
				{"path": "existing.txt", "kind": "update"},
				{"path": "created.txt", "kind": "add"},
				{"path": "obsolete.txt", "kind": "delete"},
				{"path": ".env", "kind": "update"},
			},
		})
		emit(pluginapi.EngineTurnEvent{
			Kind:       "tool_start",
			ToolCallID: "fc-codex-1",
			ToolName:   "edit",
			ToolInput:  inputRaw,
		})
		if err := os.WriteFile(existingPath, []byte("new-content\n"), 0o644); err != nil {
			return pluginapi.EngineTurnResult{}, err
		}
		if err := os.WriteFile(createdPath, []byte("brand-new\n"), 0o644); err != nil {
			return pluginapi.EngineTurnResult{}, err
		}
		if err := os.Remove(deletedPath); err != nil {
			return pluginapi.EngineTurnResult{}, err
		}
		if err := os.WriteFile(secretPath, []byte("API_KEY=new\n"), 0o600); err != nil {
			return pluginapi.EngineTurnResult{}, err
		}
		// 模拟真实 Codex 行为：tool_done 仅带 DiffPath，DiffOld 与 DiffNew 均为空。
		emit(pluginapi.EngineTurnEvent{
			Kind:       "tool_done",
			ToolCallID: "fc-codex-1",
			ToolName:   "edit",
			ToolOutput: "applied patch",
			DiffPath:   "existing.txt",
		})
		emit(pluginapi.EngineTurnEvent{Kind: "text", Text: "修改完成。"})
		return pluginapi.EngineTurnResult{StopReason: "done"}, nil
	}

	tc, _, a, st, updates, engModel := newEngineTestHarness(t, runner)
	sum, err := st.CreateInProject(context.Background(), "proj-nongit", ws)
	if err != nil {
		t.Fatal(err)
	}
	a.ReplaceSessionList([]session.Summary{sum})
	view := &state.SessionView{Id: sum.ID}
	a.Views[sum.ID] = view

	tc.StartTurn(view, "更新非 Git 目录文件", nil, false, engModel)
	waitCond(t, updates, "非 Git 外部引擎轮次完成", func() bool {
		return view.Cancel == nil && len(view.Messages) == 3 && view.Messages[2].Done
	})
	drainUpdates(updates)

	storedRefs := collectStoredChangeRefs(t, st, sum.ID)
	ids := flattenRefIDs(storedRefs)
	if len(ids) != 3 {
		t.Fatalf("非 Git 写前快照应记录 3 个普通文件（改/增/删）并拒绝 .env，got ids=%d refs=%+v", len(ids), storedRefs)
	}
	reply := view.Messages[2]
	if reply.FileChanges == nil || !strings.Contains(reply.FileChanges.Warning, "敏感凭据") {
		t.Fatalf("涉及 .env 应保留敏感文件告警，got=%+v", reply.FileChanges)
	}

	restored, err := a.RT.Data.FileChanges.UndoFiles(sum.ID, ws, ids, nil)
	if err != nil || len(restored) != 3 {
		t.Fatalf("UndoFiles 失败: restored=%v err=%v", restored, err)
	}
	if raw, err := os.ReadFile(existingPath); err != nil || string(raw) != "old-content\n" {
		t.Fatalf("existing.txt 未恢复原内容: got=%q err=%v", string(raw), err)
	}
	if raw, err := os.ReadFile(deletedPath); err != nil || string(raw) != "to-be-deleted\n" {
		t.Fatalf("obsolete.txt 删除后未恢复: got=%q err=%v", string(raw), err)
	}
	if _, err := os.Stat(createdPath); !os.IsNotExist(err) {
		t.Fatalf("created.txt 撤回后应被删除，err=%v", err)
	}
	if raw, err := os.ReadFile(secretPath); err != nil || string(raw) != "API_KEY=new\n" {
		t.Fatalf(".env 不应被自动撤回修改，got=%q err=%v", string(raw), err)
	}

	// 验证多文件 changes[] 叠加单文件 DiffPath/DiffOld/DiffNew 时，第二个文件的写前快照不被丢弃。
	fileA := filepath.Join(ws, "multi_a.txt")
	fileB := filepath.Join(ws, "multi_b.txt")
	if err := os.WriteFile(fileA, []byte("a1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileB, []byte("b1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runner.onRun = func(_ context.Context, _ string, req pluginapi.EngineTurnRequest, emit func(pluginapi.EngineTurnEvent)) (pluginapi.EngineTurnResult, error) {
		inRaw, _ := json.Marshal(map[string]any{
			"changes": []map[string]any{{"path": "multi_a.txt"}, {"path": "multi_b.txt"}},
		})
		emit(pluginapi.EngineTurnEvent{Kind: "tool_start", ToolCallID: "fc-m", ToolName: "edit", ToolInput: inRaw})
		_ = os.WriteFile(fileA, []byte("a2\n"), 0o644)
		_ = os.WriteFile(fileB, []byte("b2\n"), 0o644)
		emit(pluginapi.EngineTurnEvent{Kind: "tool_done", ToolCallID: "fc-m", ToolName: "edit", DiffPath: "multi_a.txt", DiffOld: "a1\n", DiffNew: "a2\n"})
		emit(pluginapi.EngineTurnEvent{Kind: "text", Text: "done"})
		return pluginapi.EngineTurnResult{StopReason: "done"}, nil
	}
	tc.StartTurn(view, "多文件单 DiffPath", nil, false, engModel)
	waitCond(t, updates, "第二轮完成", func() bool {
		return view.Cancel == nil && len(view.Messages) >= 5 && view.Messages[len(view.Messages)-1].Done
	})
	drainUpdates(updates)
	r5 := view.Messages[len(view.Messages)-1].FileChanges
	if r5 == nil || len(r5.IDs) != 2 {
		t.Fatalf("多文件 changes[] 搭配单 DiffPath 应同时保留两个文件快照，got=%+v", r5)
	}
	if _, err := a.RT.Data.FileChanges.UndoFiles(sum.ID, ws, r5.IDs, nil); err != nil {
		t.Fatalf("UndoFiles multi failed: %v", err)
	}
	if rawB, err := os.ReadFile(fileB); err != nil || string(rawB) != "b1\n" {
		t.Fatalf("multi_b.txt 未还原: got=%q err=%v", string(rawB), err)
	}
}
