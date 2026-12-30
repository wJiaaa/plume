// session_export_nativeui_test.go 验证导出 Markdown 时智能界面块使用已保存和内存中的最新交互值。
package sessionctl

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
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
	if _, err := store.ExportMarkdownWithTransform(ctx, sum.ID, session.ExportRewrite{Reply: func(seq int, text string) string {
		assistantSeq = seq
		return text
	}}); err != nil || assistantSeq < 0 {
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

	md, err := store.ExportMarkdownWithTransform(ctx, sum.ID, session.ExportRewrite{Reply: func(seq int, text string) string {
		return nativeui.RenderMarkdownForCopyAtLine(text, func(line int) *nativeui.BlockState {
			raw, ok := stateRaws[fmt.Sprintf("seq:%d:idx:%d", seq, line)]
			if !ok || len(raw) == 0 {
				return nil
			}
			return nativeui.UnmarshalState(raw)
		})
	}})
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

// 网页内容导出后应是文字加图片：图片存进文档旁边的文件夹，正文按相对路径引用。
func TestExportMarkdownKeepsPageAsImageAndText(t *testing.T) {
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "export.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	sum, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, msg := range []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "设计首页"}}},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "tool_use", ID: "t1", Name: "preview"}, {Type: "tool_use", ID: "t2", Name: "read"}}},
		{Role: llm.RoleUser, Content: []llm.Content{
			{Type: "tool_result", ToolUseID: "t1", Summary: "已展示：首页", Details: json.RawMessage(`{"page":true}`)},
			{Type: "tool_result", ToolUseID: "t2", Summary: "读了 3 行", Details: json.RawMessage(`{"page":false}`)},
		}},
	} {
		if err := store.Append(ctx, sum.ID, msg); err != nil {
			t.Fatal(err)
		}
	}
	pages := pageFiles{dst: filepath.Join(t.TempDir(), "首页 讨论.md"), read: func(details json.RawMessage) (string, []byte, bool) {
		if strings.Contains(string(details), "true") {
			return "**首页**\n\n早上七点", []byte("png"), true
		}
		return "", nil, false
	}}
	md, err := store.ExportMarkdownWithTransform(ctx, sum.ID, session.ExportRewrite{ToolContent: pages.add})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(md, "**首页**\n\n早上七点\n\n![](<首页 讨论-images/1.png>)") || strings.Contains(md, "已展示：首页") {
		t.Errorf("网页应换成文字加图片：\n%s", md)
	}
	if !strings.Contains(md, "读了 3 行") {
		t.Errorf("其他工具仍应保留摘要：\n%s", md)
	}
	if err := pages.write(); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(filepath.Join(filepath.Dir(pages.dst), "首页 讨论-images", "1.png")); err != nil || string(raw) != "png" {
		t.Errorf("图片应存在文档旁边：%q %v", raw, err)
	}
}
