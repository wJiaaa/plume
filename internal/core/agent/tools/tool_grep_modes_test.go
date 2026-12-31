// 验证 grep 在 ripgrep、Go 遍历与虚拟资源上的输出、授权和分页语义。
package tools

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"plume/internal/core/agent"
	"plume/internal/core/workspace/approval"
	"plume/internal/core/workspace/resources"
)

func testGrepBackends(t *testing.T, run func(*testing.T, *agent.ToolContext)) {
	t.Helper()
	rg, err := exec.LookPath("rg")
	t.Run("ripgrep", func(t *testing.T) {
		if err != nil {
			t.Skip("未安装 rg")
		}
		t.Setenv("PLUME_RIPGREP", rg)
		tc, _ := modeToolContext(t, agent.PermissionAuto, approval.AttendanceInteractive)
		run(t, tc)
	})
	t.Run("Go", func(t *testing.T) {
		t.Setenv("PLUME_RIPGREP", "")
		t.Setenv("PATH", t.TempDir())
		tc, _ := modeToolContext(t, agent.PermissionAuto, approval.AttendanceInteractive)
		run(t, tc)
	})
}

func grepFixture(t *testing.T, tc *agent.ToolContext, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(tc.Scope.CWD, name), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestGrepOutputModesContentFilesCount(t *testing.T) {
	testGrepBackends(t, func(t *testing.T, tc *agent.ToolContext) {
		grepFixture(t, tc, "a.go", "hit hit\nno\nhit\n")
		grepFixture(t, tc, ".env", "hit\n")
		for _, c := range []struct{ args, want string }{
			{`{}`, "a.go:1: hit hit\na.go:3: hit"},
			{`{"output_mode":"content","files_only":true}`, "a.go:1: hit hit\na.go:3: hit"},
			{`{"output_mode":"files_with_matches"}`, "a.go"},
			{`{"files_only":true}`, "a.go"},
			{`{"outputMode":"count"}`, "a.go:2"},
		} {
			args := map[string]any{"pattern": "hit", "glob": "*"}
			if err := json.Unmarshal([]byte(c.args), &args); err != nil {
				t.Fatal(err)
			}
			asked := 0
			tc.SetApprover(func(context.Context, agent.ApprovalRequest) (agent.ApprovalDecision, error) {
				asked++
				return agent.ApprovalDecision{Verdict: agent.VerdictDeny}, nil
			})
			out := (grepTool{}).Execute(t.Context(), tc, mustJSON(t, args))
			if out.IsError || out.Content != c.want || asked != 1 {
				t.Errorf("%s: %q，审批 %d 次", c.args, out.Content, asked)
			}
		}
	})
}

func TestGrepMultilineTypeAndOffsetPagination(t *testing.T) {
	testGrepBackends(t, func(t *testing.T, tc *agent.ToolContext) {
		grepFixture(t, tc, "a.go", "pre\nstart\nend\nstart\nend\n")
		grepFixture(t, tc, "b.txt", "start\nend\n")
		for _, c := range []struct{ args, want string }{
			{`{"pattern":"start.*?end","multiline":true,"fileType":"go","offset":1,"limit":1}`, "a.go:4: start\nend\n[已跳过前 1 条，显示 1 条]"},
			{`{"pattern":"start","type":"go","offset":1,"limit":1}`, "a.go:4: start\n[已跳过前 1 条，显示 1 条]"},
			{`{"pattern":"start","file_type":"go","output_mode":"count"}`, "a.go:2"},
			{`{"pattern":"start","type":"go","glob":"*","output_mode":"files_with_matches"}`, "a.go"},
			{`{"pattern":"start","type":"go","path":"b.txt"}`, "未找到匹配内容。"},
			{`{"pattern":"start","output_mode":"count","limit":1,"offset":1}`, "b.txt:1\n[已跳过前 1 条，显示 1 条]"},
			{`{"pattern":"start","output_mode":"files_with_matches","limit":1,"offset":1}`, "b.txt\n[已跳过前 1 条，显示 1 条]"},
			{`{"pattern":"start","type":"go","limit":1}`, "a.go:2: start\n[已跳过前 0 条，显示 1 条]"},
		} {
			out := (grepTool{}).Execute(t.Context(), tc, []byte(c.args))
			if out.IsError || out.Content != c.want {
				t.Errorf("%s: %q", c.args, out.Content)
			}
		}
	})
}

func TestGrepVirtualResourcesOutputModesAndOffset(t *testing.T) {
	tc, _ := modeToolContext(t, agent.PermissionAuto, approval.AttendanceInteractive)
	tc.Resources = resources.NewRouter()
	err := tc.Resources.Register(&resources.FuncHandler{
		SchemeName: resources.SchemeMCP,
		ListFn: func(context.Context, resources.Scope) ([]resources.Entry, error) {
			return []resources.Entry{{Value: "mcp://docs/a.md"}, {Value: "mcp://docs/b.md"}}, nil
		},
		ResolveFn: func(_ context.Context, p resources.ParsedURL, _ resources.Scope) (resources.Resource, error) {
			return resources.Resource{URL: "mcp://" + p.Path, Content: "hit\nhit\n"}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for mode, want := range map[string]string{"count": "mcp://docs/b.md:2", "files_with_matches": "mcp://docs/b.md", "content": "mcp://docs/a.md:2: hit"} {
		args := map[string]any{"pattern": "hit", "path": "mcp://", "output_mode": mode, "limit": 1, "offset": 1}
		out := (grepTool{}).Execute(t.Context(), tc, mustJSON(t, args))
		if out.IsError || out.Content != want+"\n[已跳过前 1 条，显示 1 条]" {
			t.Errorf("%s: %q", mode, out.Content)
		}
	}
}

func TestGrepRetriesResourceExhaustionAndKeepsInterruptedHits(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("使用 POSIX 测试脚本")
	}
	tc, _ := modeToolContext(t, agent.PermissionAuto, approval.AttendanceInteractive)
	fake := filepath.Join(t.TempDir(), "rg")
	t.Setenv("PLUME_RIPGREP", fake)
	script := `#!/bin/sh
case " $* " in
 *' -j 1 '*) printf '%s:3\n' "$sample" ;;
 *) echo 'Resource temporarily unavailable (os error 11)' >&2; exit 2 ;;
esac
`
	t.Setenv("sample", filepath.Join(tc.Scope.CWD, "sample.go"))
	grepFixture(t, tc, "sample.go", "unrelated")
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	args := []byte(`{"pattern":"needle","output_mode":"count"}`)
	if out := (grepTool{}).Execute(t.Context(), tc, args); out.IsError || out.Content != "sample.go:3" {
		t.Fatal(out.Content)
	}
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nprintf '%s:3\\n' \"$sample\"\nexec sleep 10\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	out := (grepTool{}).Execute(ctx, tc, args)
	if out.IsError || !strings.Contains(out.Content, "sample.go:3") || !strings.Contains(out.Content, "部分结果") {
		t.Fatal(out.Content)
	}
}

func TestGrepSanitizesNonUTF8FileContent(t *testing.T) {
	testGrepBackends(t, func(t *testing.T, tc *agent.ToolContext) {
		// GBK/非法 UTF-8 字节与 ASCII 关键词混合且无 NUL 字节，grep 结果必须始终为合法 UTF-8。
		raw := append([]byte("needle_marker "), 0xD6, 0xD0, 0xE7, 0xA6, '\n')
		if err := os.WriteFile(filepath.Join(tc.Scope.CWD, "legacy.txt"), raw, 0o600); err != nil {
			t.Fatal(err)
		}
		out := (grepTool{}).Execute(t.Context(), tc, []byte(`{"pattern":"needle_marker","path":"legacy.txt"}`))
		if out.IsError {
			t.Fatalf("grep 检索含非 UTF-8 文本行不应报错：%s", out.Content)
		}
		if !utf8.ValidString(out.Content) {
			t.Fatalf("grep 输出包含非法 UTF-8 字节：%x", []byte(out.Content))
		}
		if !strings.Contains(out.Content, "needle_marker") {
			t.Fatalf("grep 应命中有效关键词：%q", out.Content)
		}
	})
}
