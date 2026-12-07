package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/resources"
	"plume/internal/core/workspace/scratch"
)

func TestScratchURI_ReadMarksFileReadForSubsequentEditAndWrite(t *testing.T) {
	ResetReadStateForTest()
	dataDir := t.TempDir()
	cwd := t.TempDir()
	mgr := scratch.NewManager(dataDir)
	sessDir, err := mgr.SessionDir("sess-scratch")
	if err != nil {
		t.Fatalf("SessionDir: %v", err)
	}
	if err := os.MkdirAll(sessDir, 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(sessDir, "notes.txt")
	if err := os.WriteFile(target, []byte("line1\nline2\nline3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pngTarget := filepath.Join(sessDir, "pic.png")
	// 最小合法 PNG 魔数头（8 字节签名 + 占位字节），触发图片识别并应登记 isText=false。
	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 0}
	if err := os.WriteFile(pngTarget, pngBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	binTarget := filepath.Join(sessDir, "raw.bin")
	if err := os.WriteFile(binTarget, []byte{0x00, 0x01, 0x02, 0xff, 0xfe}, 0o600); err != nil {
		t.Fatal(err)
	}

	router := resources.NewRouter()
	if err := router.Register(resources.NewScratchHandler(mgr)); err != nil {
		t.Fatalf("register scratch handler: %v", err)
	}

	tc := &agent.ToolContext{
		SessionID:  "sess-scratch",
		Scope:      workspace.Scope{CWD: cwd, DataDir: dataDir, ScratchDirs: []string{sessDir}},
		Permission: agent.PermissionAuto,
		Scratch:    mgr,
		Resources:  router,
	}

	// 1. 未读前直接 edit 应被写前先读拦截。
	editIn, _ := json.Marshal(map[string]any{"path": "scratch://notes.txt", "old_string": "line1", "new_string": "LINE1"})
	if preOut := (editTool{}).Execute(context.Background(), tc, editIn); !preOut.IsError {
		t.Fatalf("expected edit before read on existing scratch:// file to fail")
	}

	// 2. 带行区间读取 scratch://notes.txt:1-2 应登记正确磁盘键且 partial=true：允许 edit，但阻止整文件 write 覆写。
	rangeReadIn, _ := json.Marshal(map[string]any{"path": "SCRATCH://notes.txt:1-2"})
	if rangeOut := (readTool{}).Execute(context.Background(), tc, rangeReadIn); rangeOut.IsError {
		t.Fatalf("range read scratch:// failed: %s", rangeOut.Content)
	}
	writeIn, _ := json.Marshal(map[string]any{"path": "scratch://notes.txt", "content": "full rewrite\n"})
	if writePartial := (writeTool{}).Execute(context.Background(), tc, writeIn); !writePartial.IsError {
		t.Fatalf("expected full write after range-only scratch read to be rejected")
	}
	if editOut := (editTool{}).Execute(context.Background(), tc, editIn); editOut.IsError {
		t.Fatalf("edit scratch:// after range read failed: %s", editOut.Content)
	}

	// 3. 完整读取后应允许整文件 write 覆写。
	fullReadIn, _ := json.Marshal(map[string]any{"path": "scratch://notes.txt"})
	if readOut := (readTool{}).Execute(context.Background(), tc, fullReadIn); readOut.IsError {
		t.Fatalf("full read scratch:// failed: %s", readOut.Content)
	}
	if writeOut := (writeTool{}).Execute(context.Background(), tc, writeIn); writeOut.IsError {
		t.Fatalf("full write after complete read failed: %s", writeOut.Content)
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != "full rewrite\n" {
		t.Fatalf("unexpected written content: %q err=%v", string(got), err)
	}

	// 4. scratch 图片/二进制不得获得「已完整读取的文本」资格，后续文本 write 必须拒绝覆写。
	pngReadIn, _ := json.Marshal(map[string]any{"path": "scratch://pic.png"})
	if pngOut := (readTool{}).Execute(context.Background(), tc, pngReadIn); pngOut.IsError || len(pngOut.Images) != 1 {
		t.Fatalf("expected scratch://pic.png read as multimodal image, got err=%v images=%d content=%s", pngOut.IsError, len(pngOut.Images), pngOut.Content)
	}
	pngWriteIn, _ := json.Marshal(map[string]any{"path": "scratch://pic.png", "content": "overwrite binary"})
	if pngWrite := (writeTool{}).Execute(context.Background(), tc, pngWriteIn); !pngWrite.IsError {
		t.Fatalf("expected text write over scratch://pic.png to be rejected by non-text guard")
	}
	binReadIn, _ := json.Marshal(map[string]any{"path": "scratch://raw.bin"})
	if binOut := (readTool{}).Execute(context.Background(), tc, binReadIn); !binOut.IsError {
		t.Fatalf("expected binary scratch://raw.bin read to fail cleanly")
	}
	binWriteIn, _ := json.Marshal(map[string]any{"path": "scratch://raw.bin", "content": "overwrite binary"})
	if binWrite := (writeTool{}).Execute(context.Background(), tc, binWriteIn); !binWrite.IsError {
		t.Fatalf("expected text write over scratch://raw.bin to be rejected")
	}
}
