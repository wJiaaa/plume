// yield_report_test.go 验证结构化 yield 报告解析、严重度排序、复制文本渲染与 <subagent_result> 块格式化。
package collabdata

import (
	"encoding/json"
	"strings"
	"testing"

	"plume/internal/core/agent/delivery"
)

func TestParseStructuredReportPriorityAndSeveritySorting(t *testing.T) {
	if _, ok := ParseStructuredReport(json.RawMessage(`"not-an-object"`)); ok {
		t.Fatal("非 JSON 对象不应解析为结构化报告")
	}
	if _, ok := ParseStructuredReport(json.RawMessage(`{}`)); ok {
		t.Fatal("空 JSON 对象不应返回 ok=true")
	}

	raw := json.RawMessage(`{
		"notes": "line1\nline2",
		"passed": true,
		"summary": "All checks passed with 2 observations",
		"command": "go test ./...",
		"findings": [
			{"severity": "low", "title": "Style nit", "file": "a.go", "line": 12, "detail": "Rename var"},
			{"severity": "critical", "title": "Nil deref", "path": "b.go", "start_line": 48, "detail": "Guard pointer", "tags": ["safety", "crash"], "extraNote": "Must fix", "score": 9.5},
			{"severity": "high", "title": "Race condition", "location": "c.go", "startLine": 7, "message": "Use actor"}
		],
		"steps": [
			{"title": "Run tests", "detail": "go test -race"}
		],
		"risks": [],
		"meta": {"owner": "audit", "nestedFlag": false}
	}`)

	rep, ok := ParseStructuredReport(raw)
	if !ok {
		t.Fatal("合法结构化 yield 报告应解析成功")
	}
	if len(rep.Flags) != 1 || !rep.Flags[0].IsPassed || !rep.Flags[0].Value {
		t.Fatalf("passed 布尔标记解析错误：%+v", rep.Flags)
	}
	if rep.Summary != "All checks passed with 2 observations" {
		t.Fatalf("Summary 解析错误：%q", rep.Summary)
	}
	if len(rep.Scalars) != 1 || rep.Scalars[0].Key != "command" {
		t.Fatalf("Scalars 解析错误：%+v", rep.Scalars)
	}
	if len(rep.LongTexts) != 1 || rep.LongTexts[0].Key != "notes" {
		t.Fatalf("多行文本应归入 LongTexts：%+v", rep.LongTexts)
	}
	if len(rep.Lists) != 3 {
		t.Fatalf("期望 3 个列表区块（findings/steps/risks），got=%d", len(rep.Lists))
	}

	findings := rep.Lists[0]
	if findings.Key != "findings" || len(findings.Records) != 3 {
		t.Fatalf("findings 应排在列表首位且含 3 条记录：%+v", findings)
	}
	if findings.Records[0].Severity != "critical" || findings.Records[1].Severity != "high" || findings.Records[2].Severity != "low" {
		t.Fatalf("findings 应按严重度降序排列：got=[%s, %s, %s]",
			findings.Records[0].Severity, findings.Records[1].Severity, findings.Records[2].Severity)
	}
	if findings.Records[0].Path != "b.go:48" || len(findings.Records[0].Chips) != 2 || len(findings.Records[0].Texts) != 1 || len(findings.Records[0].Extras) != 1 {
		t.Fatalf("critical 记录明细字段抽取不完整：%+v", findings.Records[0])
	}
	if !rep.Lists[1].Ordered || rep.Lists[1].Key != "steps" {
		t.Fatalf("steps 列表应标记 Ordered=true：%+v", rep.Lists[1])
	}
	if !rep.Lists[2].Empty || rep.Lists[2].Key != "risks" {
		t.Fatalf("空数组 risks 应标记 Empty=true：%+v", rep.Lists[2])
	}
	if len(rep.Nested) != 1 || rep.Nested[0].Key != "meta" {
		t.Fatalf("嵌套对象 meta 解析错误：%+v", rep.Nested)
	}
}

func TestBuildReportCopyTextStructuredFallbackAndError(t *testing.T) {
	raw := json.RawMessage(`{
		"passed": false,
		"summary": "Build failed",
		"steps": [{"title": "Compile", "detail": "failed"}],
		"findings": [{"severity": "high", "title": "Undefined symbol", "path": "main.go", "line": 9, "detail": "missing import"}],
		"risks": []
	}`)
	copyText := BuildReportCopyText(raw, "fallback result", "fallback err")
	for _, want := range []string{
		"passed: false",
		"Build failed",
		"[HIGH] Undefined symbol (main.go:9): missing import",
		"1. Compile: failed",
		"risks: (none)",
	} {
		if !strings.Contains(copyText, want) {
			t.Fatalf("复制文本缺少 %q：\n%s", want, copyText)
		}
	}

	if got := BuildReportCopyText(nil, "  plain answer  ", "err"); got != "plain answer" {
		t.Fatalf("无结构化 yield 时应回退 ResultText，got=%q", got)
	}
	if got := BuildReportCopyText(nil, "", "  boom  "); got != "boom" {
		t.Fatalf("无 ResultText 时应回退 Error，got=%q", got)
	}
}

func TestFormatSubagentResultBlockIncludesMetadataAndWarnings(t *testing.T) {
	block := FormatSubagentResultBlock(TaskSnapshot{
		TaskRecord: delivery.TaskRecord{
			ID:            "sa-1",
			Agent:         "reviewer",
			State:         delivery.TaskFailed,
			Description:   "Audit PR",
			StopReason:    "error",
			Error:         "context deadline exceeded",
			YieldWarnings: []string{"missing field summary"},
			ResultText:    "Partial findings",
		},
	})
	for _, want := range []string{
		`<subagent_result id="sa-1" agent="reviewer" status="failed">`,
		"Description: Audit PR",
		"StopReason: error",
		"Error: context deadline exceeded",
		"Warnings: missing field summary",
		"Partial findings",
		"</subagent_result>",
	} {
		if !strings.Contains(block, want) {
			t.Fatalf("FormatSubagentResultBlock 缺少 %q：\n%s", want, block)
		}
	}

	errOnly := FormatSubagentResultBlock(TaskSnapshot{
		TaskRecord: delivery.TaskRecord{
			ID:    "sa-2",
			Agent: "general",
			State: delivery.TaskFailed,
			Error: "crashed",
		},
	})
	if !strings.Contains(errOnly, "Error: crashed\n</subagent_result>") {
		t.Fatalf("仅含错误时应把错误写入正文而非空输出：\n%s", errOnly)
	}
}

func TestStructuredReportUtilityHelpers(t *testing.T) {
	if StructuredSeverityRank("p0") != 0 || StructuredSeverityRank("warn") != 4 || StructuredSeverityRank("unknown") != 8 {
		t.Fatal("StructuredSeverityRank 权重映射异常")
	}
	if got := HumanizeStructuredKey("start_line"); got != "start line" {
		t.Fatalf("snake_case 转换错误：%q", got)
	}
	if got := HumanizeStructuredKey("changedFiles"); got != "changed Files" {
		t.Fatalf("camelCase 转换错误：%q", got)
	}
	if !LooksLikePathOrCommand("internal/app/state/types.go") || !LooksLikePathOrCommand("go test ./...") {
		t.Fatal("路径与命令应被识别为等宽候选项")
	}
	if LooksLikePathOrCommand("plain sentence with spaces") || LooksLikePathOrCommand("line1\nline2") {
		t.Fatal("普通句子或多行文本不应被识别为路径或命令")
	}
	if got := IncompleteReportNote("", "First paragraph\n\nSecond paragraph"); got != "First paragraph" {
		t.Fatalf("应截取回复首段，got=%q", got)
	}
	if got := IncompleteReportNote("explicit error", "answer"); got != "explicit error" {
		t.Fatalf("存在错误文本时应优先返回错误文本，got=%q", got)
	}
}
