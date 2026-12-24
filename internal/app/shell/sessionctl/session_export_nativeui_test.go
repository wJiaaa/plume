// session_export_nativeui_test.go 验证导出 Markdown 时智能界面块使用已保存和内存中的最新交互值。
package sessionctl

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/ui/engines/nativeui"
)

func TestExportMarkdownWithNativeUIEditedValue(t *testing.T) {
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "export.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	sum, err := store.Create(ctx)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	replyMD := strings.Join([]string{
		"当前配置如下：",
		"",
		"```ui",
		`<Slider name="ratio" label="比例" min="0" max="100" default="10" />`,
		"```",
	}, "\n")
	if err := store.Append(ctx, sum.ID, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "查看配置"}}}); err != nil {
		t.Fatalf("append user: %v", err)
	}
	if err := store.Append(ctx, sum.ID, llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: replyMD}}}); err != nil {
		t.Fatalf("append assistant: %v", err)
	}
	assistantSeq := -1
	if _, err := store.ExportMarkdownWithTransform(ctx, sum.ID, func(seq int, text string) string {
		assistantSeq = seq
		return text
	}); err != nil || assistantSeq < 0 {
		t.Fatalf("resolve assistant seq failed: seq=%d err=%v", assistantSeq, err)
	}

	// 数据库存的是 40，内存快照覆盖成 88（模拟尚未落库的最新拖动值）。
	diskState := nativeui.NewBlockState()
	diskState.SetValue("ratio", float64(40))
	if err := store.SaveNativeUIState(ctx, sum.ID, fmt.Sprintf("seq:%d:idx:3", assistantSeq), diskState.MarshalState()); err != nil {
		t.Fatalf("save state: %v", err)
	}
	memState := nativeui.NewBlockState()
	memState.SetValue("ratio", float64(88))
	memSnap := snapshotNativeUIStates(nil, map[string]*nativeui.BlockState{
		fmt.Sprintf("seq:%d:idx:3", assistantSeq): memState,
	})
	stateRaws := map[string]json.RawMessage{}
	stored, err := store.LoadNativeUIStates(ctx, sum.ID)
	if err != nil {
		t.Fatalf("load native ui states: %v", err)
	}
	for k, v := range stored {
		stateRaws[k] = v
	}
	for k, v := range memSnap {
		stateRaws[k] = v
	}

	md, err := store.ExportMarkdownWithTransform(ctx, sum.ID, func(seq int, text string) string {
		return nativeui.RenderMarkdownForCopyAtLine(text, func(line int) *nativeui.BlockState {
			raw, ok := stateRaws[fmt.Sprintf("seq:%d:idx:%d", seq, line)]
			if !ok || len(raw) == 0 {
				return nil
			}
			return nativeui.UnmarshalState(raw)
		})
	})
	if err != nil {
		t.Fatalf("export markdown: %v", err)
	}
	if !strings.Contains(md, "比例: 88") {
		t.Fatalf("exported markdown should contain latest edited value 88, got:\n%s", md)
	}
	if strings.Contains(md, "```ui") {
		t.Fatalf("exported markdown should render ui block to readable text, got:\n%s", md)
	}
}
