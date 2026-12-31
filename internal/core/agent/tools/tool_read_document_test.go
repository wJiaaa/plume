package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/core/workspace"
)

// 加密或结构不支持的 PDF 要说明真实原因；说成扫描件会让模型白做一遍 OCR，说成空文件则会漏掉内容。
func TestReadToolExplainsUnreadablePDF(t *testing.T) {
	samples := t.TempDir()
	locked, err := os.ReadFile(filepath.Join("..", "..", "..", "infra", "doctext", "testdata", "macos-password.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	// 页面在、内容流却解不开：两种读法都读不出，也不是扫描件。
	broken := "%PDF-1.4\n1 0 obj <</Type/Catalog/Pages 2 0 R>> endobj\n2 0 obj <</Type/Pages/Kids[3 0 R]/Count 1>> endobj\n" +
		"3 0 obj <</Type/Page/Parent 2 0 R/Contents 4 0 R>> endobj\n4 0 obj <</Length 9/Filter/ASCII85Decode>>\nstream\nGarg^;:'~\nendstream endobj\n"
	for name, raw := range map[string][]byte{"locked.pdf": locked, "broken.pdf": []byte(broken)} {
		if err := os.WriteFile(filepath.Join(samples, name), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	tc := &agent.ToolContext{
		SessionID:  "sess-pdf",
		Scope:      workspace.Scope{CWD: samples, DataDir: t.TempDir()},
		Permission: agent.PermissionAuto,
	}
	for name, want := range map[string]string{
		"locked.pdf": "is an encrypted PDF",
		"broken.pdf": "does not support",
	} {
		args, _ := json.Marshal(map[string]string{"path": name})
		out := (readTool{}).Execute(context.Background(), tc, args)
		if !out.IsError || !strings.Contains(out.Content, want) || strings.Contains(out.Content, "no text layer") {
			t.Errorf("%s 的说明不对：%+v", name, out)
		}
	}
}
