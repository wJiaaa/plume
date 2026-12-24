// todo_substep_test.go 纯 Go 单测验证多智能体/测试/浏览器/通用工具子活动提取、流式 JSON 容错与多步区间追踪器。
package workflow

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestBuildSubstepFromToolInputCoversAllMultiAgentAndFallbackTools(t *testing.T) {
	cases := []struct {
		name       string
		in         TodoToolInputSnapshot
		wantKind   string
		wantSubstr string
		wantState  TodoSubstepState
	}{
		{
			name: "task running with empty summary",
			in: TodoToolInputSnapshot{
				ID:    "tc-1",
				Name:  "task",
				Input: json.RawMessage(`{"subagent_type":"general","description":"编写路由模块"}`),
				Done:  false,
			},
			wantKind:   "agent",
			wantSubstr: "@general · 编写路由模块",
			wantState:  TodoSubstepRunning,
		},
		{
			name: "qualified plume subagents task streaming partial input",
			in: TodoToolInputSnapshot{
				ID:           "tc-2",
				Name:         "plume.subagents/task",
				PartialInput: `{"subagent_type":"explore","description":"扫描鉴权中间件`,
				Done:         false,
			},
			wantKind:   "agent",
			wantSubstr: "@explore · 扫描鉴权中间件",
			wantState:  TodoSubstepRunning,
		},
		{
			name: "native subagent with completely empty input never dropped",
			in: TodoToolInputSnapshot{
				ID:   "tc-3",
				Name: "subagent",
				Done: false,
			},
			wantKind:   "agent",
			wantSubstr: "",
			wantState:  TodoSubstepRunning,
		},
		{
			name: "spawn_session tool",
			in: TodoToolInputSnapshot{
				ID:    "tc-4",
				Name:  "plume.spawn-session/spawn_session",
				Input: json.RawMessage(`{"title":"独立重构存储层"}`),
				Done:  true,
			},
			wantKind:   "agent",
			wantSubstr: "独立重构存储层",
			wantState:  TodoSubstepDone,
		},
		{
			name: "bash running tests classified as test",
			in: TodoToolInputSnapshot{
				ID:          "tc-5",
				Name:        "bash",
				Command:     "go test -race ./internal/api/...",
				Description: "运行 12 个限流测试",
				Done:        true,
				Failed:      true,
			},
			wantKind:   "test",
			wantSubstr: "运行 12 个限流测试",
			wantState:  TodoSubstepFailed,
		},
		{
			name: "bash running build classified as run",
			in: TodoToolInputSnapshot{
				ID:          "tc-6",
				Name:        "bash",
				Command:     "go build ./...",
				BashSummary: "go build ./...",
				Done:        true,
			},
			wantKind:   "run",
			wantSubstr: "go build ./...",
			wantState:  TodoSubstepDone,
		},
		{
			name: "browser tool classified as web",
			in: TodoToolInputSnapshot{
				ID:    "tc-7",
				Name:  "browser_navigate",
				Input: json.RawMessage(`{"url":"https://uiarc.dev/components/agent-plan"}`),
				Done:  true,
			},
			wantKind:   "web",
			wantSubstr: "uiarc.dev",
			wantState:  TodoSubstepDone,
		},
		{
			name: "unknown mcp tool falls back to description then humanized name",
			in: TodoToolInputSnapshot{
				ID:    "tc-8",
				Name:  "mcp__github__list_issues",
				Input: json.RawMessage(`{"query":"label:bug"}`),
				Done:  true,
			},
			wantKind:   "other",
			wantSubstr: "github · list issues · label:bug",
			wantState:  TodoSubstepDone,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := BuildSubstepFromToolInput(tc.in)
			if !ok {
				t.Fatalf("BuildSubstepFromToolInput 不应静默丢弃工具 %q", tc.in.Name)
			}
			if got.Kind != tc.wantKind {
				t.Fatalf("Kind = %q, want %q (got=%+v)", got.Kind, tc.wantKind, got)
			}
			if got.State != tc.wantState {
				t.Fatalf("State = %d, want %d (got=%+v)", got.State, tc.wantState, got)
			}
			text := got.Literal
			if text == "" {
				text = got.Target
			}
			if tc.wantSubstr != "" && !strings.Contains(text, tc.wantSubstr) {
				t.Fatalf("提取文案 %q 应包含 %q (got=%+v)", text, tc.wantSubstr, got)
			}
		})
	}
}

func TestStepSpanTrackerPreservesAllCompletedAndReenteredStepSpans(t *testing.T) {
	tr := NewStepSpanTracker()
	tr.Advance("s1", TodoToolPos{Msg: 1, Call: 0})
	tr.Advance("s2", TodoToolPos{Msg: 2, Call: 0})
	tr.Advance("s1", TodoToolPos{Msg: 3, Call: 1})
	tr.Advance("s3", TodoToolPos{Msg: 4, Call: 0})

	if len(tr.Spans["s1"]) != 2 {
		t.Fatalf("重入步骤 s1 应保留 2 段区间，实际=%+v", tr.Spans["s1"])
	}
	if tr.Spans["s1"][0].End != (TodoToolPos{Msg: 2, Call: 0}) || tr.Spans["s1"][1].End != (TodoToolPos{Msg: 4, Call: 0}) {
		t.Fatalf("s1 区间封口不正确：%+v", tr.Spans["s1"])
	}
	if len(tr.Spans["s2"]) != 1 || tr.Spans["s2"][0].End != (TodoToolPos{Msg: 3, Call: 1}) {
		t.Fatalf("已完成步骤 s2 应完整封口留存，实际=%+v", tr.Spans["s2"])
	}
	if len(tr.Spans["s3"]) != 1 || tr.Spans["s3"][0].End.Msg != -1 {
		t.Fatalf("当前活跃步骤 s3 区间应保持开放，实际=%+v", tr.Spans["s3"])
	}
}
