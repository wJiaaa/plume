// chat_tools_diff_test.go 验证 SummarizeToolInput 对任意外部引擎工具名的通用参数摘要兜底与优先级。
package tools

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSummarizeToolInputGenericFallback(t *testing.T) {
	longCmd := strings.Repeat("a", 65)
	cases := []struct {
		name  string
		tool  string
		input string
		want  string
	}{
		{
			name:  "edit_file extracts path over lower priority keys",
			tool:  "edit_file",
			input: `{"path":"internal/app/main.go","command":"ignored","pattern":"*.go","query":"q","label":"lbl"}`,
			want:  "internal/app/main.go",
		},
		{
			name:  "run_command extracts single-line command",
			tool:  "run_command",
			input: `{"command":"  go test ./...  ","label":"Run tests"}`,
			want:  "go test ./...",
		},
		{
			name:  "run_command truncates multiline command to first line",
			tool:  "run_command",
			input: `{"command":"git status\ngit diff --stat"}`,
			want:  "git status …",
		},
		{
			name:  "run_command truncates command longer than 60 runes",
			tool:  "run_command",
			input: `{"command":"` + longCmd + `"}`,
			want:  strings.Repeat("a", 60) + "…",
		},
		{
			name:  "whitespace command falls through to pattern",
			tool:  "search_files",
			input: `{"command":"   ","pattern":"**/*.go","query":"fallback"}`,
			want:  "**/*.go",
		},
		{
			name:  "query fallback when path command pattern absent",
			tool:  "web_search",
			input: `{"query":"golang cmp.Or","label":"search"}`,
			want:  "golang cmp.Or",
		},
		{
			name:  "subagent progress card falls back to label",
			tool:  "subagent",
			input: `{"label":"代码检索助手","childSessionId":"child-123"}`,
			want:  "代码检索助手",
		},
		{
			name:  "guardian_review falls back to action when standard keys absent",
			tool:  "guardian_review",
			input: `{"action":"git push --force","summary":"强制推送分支"}`,
			want:  "git push --force",
		},
		{
			name:  "guardian_review falls back to summary when action absent or blank",
			tool:  "guardian_review",
			input: `{"action":"   ","summary":"审核高风险命令"}`,
			want:  "审核高风险命令",
		},
		{
			name:  "label still takes priority over action and summary",
			tool:  "guardian_review",
			input: `{"label":"安全审核","action":"write","summary":"写入文件"}`,
			want:  "安全审核",
		},
		{
			name:  "unknown keys return empty string",
			tool:  "custom_tool",
			input: `{"foo":"bar"}`,
			want:  "",
		},
		{
			name:  "invalid json returns empty string",
			tool:  "edit_file",
			input: `{invalid`,
			want:  "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := SummarizeToolInput(tc.tool, json.RawMessage(tc.input))
			if got != tc.want {
				t.Fatalf("SummarizeToolInput(%q, %s) = %q, want %q", tc.tool, tc.input, got, tc.want)
			}
		})
	}
}
