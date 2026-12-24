package nativeui

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func extractUIFences(md string) []string {
	lines := strings.Split(md, "\n")
	var blocks []string
	inUI := false
	fenceChar := byte(0)
	fenceLen := 0
	var cur strings.Builder

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !inUI {
			if len(trimmed) < 3 {
				continue
			}
			ch := trimmed[0]
			if ch != '`' && ch != '~' {
				continue
			}
			n := 0
			for n < len(trimmed) && trimmed[n] == ch {
				n++
			}
			if n < 3 {
				continue
			}
			info := strings.TrimSpace(trimmed[n:])
			if info == "" {
				continue
			}
			if strings.EqualFold(strings.Fields(info)[0], "ui") {
				inUI = true
				fenceChar = ch
				fenceLen = n
				cur.Reset()
			}
			continue
		}
		// 识别闭合围栏。
		if len(trimmed) >= fenceLen && trimmed[0] == fenceChar {
			n := 0
			for n < len(trimmed) && trimmed[n] == fenceChar {
				n++
			}
			if n >= fenceLen && strings.TrimSpace(trimmed[n:]) == "" {
				blocks = append(blocks, cur.String())
				inUI = false
				continue
			}
		}
		cur.WriteString(line)
		cur.WriteByte('\n')
	}
	if inUI && cur.Len() > 0 {
		blocks = append(blocks, cur.String())
	}
	return blocks
}

// TestOfflineEvalModelReplies 读 PLUME_NATIVEUI_EVAL_DIR 目录中的 *.md（模型回答原文），
// 逐份报告有没有界面块、解析成败与被修补的诊断条数；未设置环境变量时跳过。
func TestOfflineEvalModelReplies(t *testing.T) {
	dir := strings.TrimSpace(os.Getenv("PLUME_NATIVEUI_EVAL_DIR"))
	if dir == "" {
		t.Skip("PLUME_NATIVEUI_EVAL_DIR not set")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read eval dir %q: %v", dir, err)
	}
	var files []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".md") {
			files = append(files, e.Name())
		}
	}
	sort.Strings(files)
	if len(files) == 0 {
		t.Fatalf("no *.md files found in %q", dir)
	}
	for _, name := range files {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		blocks := extractUIFences(string(raw))
		if len(blocks) == 0 {
			t.Logf("[NO_UI] %s: blocks=0", name)
			continue
		}
		for i, src := range blocks {
			blk, pDiags, pErr := ParseLenient(src, false)
			if pErr != nil {
				t.Logf("[FAIL_PARSE] %s block#%d: repaired=%d err=%v", name, i+1, len(pDiags), pErr)
				continue
			}
			_, _, eDiags, eErr := ResolveBlockLenient(blk, nil, false)
			repaired := len(pDiags) + len(eDiags)
			if eErr != nil {
				t.Logf("[FAIL_EVAL] %s block#%d: repaired=%d err=%v", name, i+1, repaired, eErr)
				continue
			}
			t.Logf("[OK] %s block#%d: repaired=%d", name, i+1, repaired)
		}
	}
}
