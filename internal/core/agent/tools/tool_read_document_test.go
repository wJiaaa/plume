package tools

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/core/workspace"
)

// 加密或结构不支持的 PDF 要说明真实原因；说成扫描件会让模型白做一遍 OCR，说成空文件则会漏掉内容。
func TestReadToolExplainsUnreadablePDF(t *testing.T) {
	samples, err := filepath.Abs(filepath.Join("..", "..", "..", "infra", "doctext", "testdata"))
	if err != nil {
		t.Fatal(err)
	}
	tc := &agent.ToolContext{
		SessionID:  "sess-pdf",
		Scope:      workspace.Scope{CWD: samples, DataDir: t.TempDir()},
		Permission: agent.PermissionAuto,
	}
	for name, want := range map[string]string{
		"libreoffice-encrypted.pdf": "is an encrypted PDF",
		"object-streams.pdf":        "does not support",
	} {
		args, _ := json.Marshal(map[string]string{"path": name})
		out := (readTool{}).Execute(context.Background(), tc, args)
		if !out.IsError || !strings.Contains(out.Content, want) || strings.Contains(out.Content, "no text layer") {
			t.Errorf("%s 的说明不对：%+v", name, out)
		}
	}
}
