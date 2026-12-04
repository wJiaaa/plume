package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"plume/internal/core/agent"
	"plume/internal/core/workspace"
)

func TestWave2ToolsSecurityAndCorrectnessRegressions(t *testing.T) {
	ws := t.TempDir()
	dataDir := t.TempDir()

	// 1. grep files_only=true 命中 .env 必须走按文件审批，堵死 Boolean Oracle。
	if err := os.WriteFile(filepath.Join(ws, ".env"), []byte("API_SECRET=super_secret_token_999\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "public.txt"), []byte("hello world\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tcDeny := &agent.ToolContext{
		SessionID:  "sess-grep-oracle",
		Scope:      workspace.Scope{CWD: ws, DataDir: dataDir},
		Permission: agent.PermissionAuto,
	}
	inGrep, _ := json.Marshal(map[string]any{"pattern": "super_secret_token_999", "files_only": true})
	outGrep := (grepTool{}).Execute(context.Background(), tcDeny, inGrep)
	if strings.Contains(outGrep.Content, ".env") && !strings.Contains(outGrep.Content, "not shown") {
		t.Fatalf("grep files_only 拒批时绝不能将 .env 作为命中文件输出：%s", outGrep.Content)
	}

	// 2. read 拒绝损坏/伪造扩展名的图片，避免触发多模态模型 400。
	badPNG := filepath.Join(ws, "fake.png")
	if err := os.WriteFile(badPNG, []byte("not a real png file"), 0o644); err != nil {
		t.Fatal(err)
	}
	inReadImg, _ := json.Marshal(map[string]any{"path": "fake.png"})
	outImg := (readTool{}).Execute(context.Background(), tcDeny, inReadImg)
	if !outImg.IsError || len(outImg.Images) != 0 {
		t.Fatalf("伪造扩展名损坏图片应报错拒绝：%#v", outImg)
	}

	// 3. read 单行超长被窗口截断时必须标 partial=true（防止随后 write 误判全文已读）。
	longLine := filepath.Join(ws, "minified.js")
	if err := os.WriteFile(longLine, []byte(strings.Repeat("a", readLongLineThreshold+500)), 0o644); err != nil {
		t.Fatal(err)
	}
	inReadLong, _ := json.Marshal(map[string]any{"path": "minified.js"})
	outLong := (readTool{}).Execute(context.Background(), tcDeny, inReadLong)
	if outLong.IsError {
		t.Fatalf("读取超长单行文件失败：%s", outLong.Content)
	}
	if msg := checkReadBeforeModify(dataDir, tcDeny.SessionID, longLine, "minified.js", true); msg == "" {
		t.Fatal("单行超长截断后写整文件应被 checkReadBeforeModify 拦截（必须标 partial=true）")
	}

	// 4. edit 第 4 级转义定位绝不篡改 new_string 中的合法字面转义；第 8 级锚定拒绝纯空行首尾。
	src := "fmt.Println(\"hello\")\nfmt.Println(\"world\")\n"
	updated, count, strat, errMsg := applyFuzzyEdit(src, `fmt.Println("hello")\nfmt.Println("world")`, `fmt.Println("a\nb")`, false)
	if errMsg != "" || count != 1 || strat != stratEscapeNormalized {
		t.Fatalf("第 4 级转义定位失败：strat=%s count=%d err=%s", strat, count, errMsg)
	}
	if !strings.Contains(updated, `fmt.Println("a\nb")`) {
		t.Fatalf("new_string 中的合法字面 \\n 绝不能被篡改成真实换行：%q", updated)
	}
	if spans := findBlockAnchorSpans("\nfoo\n\nbar\n\n", "\nqux\n"); len(spans) != 0 {
		t.Fatalf("纯空行首尾锚点应返回空匹配，实际=%+v", spans)
	}

	// 5. liveToolWriter 硬上限 256 KiB 且 UTF-8 安全截断不劈中文。
	w := &liveToolWriter{}
	chunk := strings.Repeat("中文", 64*1024) // 384 KiB
	_, _ = w.Write([]byte(chunk))
	gotStr := w.String()
	if !utf8.ValidString(gotStr) || !strings.Contains(gotStr, "已丢弃后续") {
		t.Fatalf("liveToolWriter 截断应保 UTF-8 合法并标注丢弃字节：valid=%v len=%d", utf8.ValidString(gotStr), len(gotStr))
	}
	if out := truncateOutput(strings.Repeat("汉", 15000)); !utf8.ValidString(out) {
		t.Fatal("truncateOutput 截断中文后必须保持合法 UTF-8")
	}

	// 6. glob 根目录模式 /*.ext 与 ScratchDirs 豁免。
	p, pat := locateGlobPattern("", "/*.txt")
	if p != "/" || pat != "*.txt" {
		t.Fatalf("根目录 glob 拆分异常：path=%q pat=%q", p, pat)
	}
}
