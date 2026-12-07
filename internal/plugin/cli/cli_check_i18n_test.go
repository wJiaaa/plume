package plugincli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCheckPluginI18nGoAndJS(t *testing.T) {
	dir := t.TempDir()
	mustWrite := func(rel, content string) {
		t.Helper()
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// 词表文件、测试文件、注释、日志和 i18n-exempt 块应放行；业务代码中的硬编码中文与中文标点应检出。
	mustWrite("internal/ui/messages.go", `package ui
const title = "每周配额"
`)
	mustWrite("internal/ui/view_test.go", `package ui
const want = "中文测试断言"
`)
	mustWrite("internal/ui/view.go", `package ui
import "log"

// 中文注释不算违规。
func render() string {
	log.Println("调试日志中文不算违规")
	// i18n-exempt：匹配上游旧数据固定关键字。
	if s := "周"; s != "" {
		return "ok"
	}

	return "硬编码标题"
}
`)
	mustWrite("internal/ui/punct.go", `package ui
func join() string { return "、" }
`)
	mustWrite("src/messages.ts", `export const zh = { ok: "完成" };`)
	mustWrite("src/index.ts", `// 中文注释放行
console.log("调试日志放行");
// i18n-exempt：发给模型的提示词
const prompt = "只输出 JSON";

export const label = "前端硬编码";
`)

	violations, err := CheckPluginI18n(dir)
	if err != nil {
		t.Fatalf("CheckPluginI18n failed: %v", err)
	}
	if len(violations) != 3 {
		t.Fatalf("expected exactly 3 violations (view.go, punct.go, index.ts), got %d: %+v", len(violations), violations)
	}
	wantFiles := []string{"internal/ui/punct.go", "internal/ui/view.go", "src/index.ts"}
	for i, wf := range wantFiles {
		if violations[i].File != wf {
			t.Fatalf("violation[%d]: got file %q, want %q (%+v)", i, violations[i].File, wf, violations[i])
		}
	}
	if err := formatI18nViolations(violations); err == nil {
		t.Fatal("expected non-nil formatted error for violations")
	}
	if err := formatI18nViolations(nil); err != nil {
		t.Fatalf("expected nil formatted error for empty violations, got %v", err)
	}
}
