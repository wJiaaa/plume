// reply_transform_test.go 验证零 IPC 回复文本改写引擎的 prose/code/all 作用域隔离、版本递增、卸载恢复与超大文本保护。
package rules

import (
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/uischema"
)

func TestReplyTransformScopesProseCodeAndAll(t *testing.T) {
	var nilStore *Store
	nilStore.SetReplyTransformRules("vendor.nil", nil)
	nilStore.RemoveReplyTransformRules("vendor.nil")
	if nilStore.ReplyTransformVersion() != 0 || nilStore.HasReplyTransforms() {
		t.Fatal("nil store must report version 0 and HasReplyTransforms=false")
	}
	if got := nilStore.ApplyReplyTransforms("ISSUE-42"); got != "ISSUE-42" {
		t.Fatalf("nil store ApplyReplyTransforms must passthrough, got %q", got)
	}

	var st Store
	if st.ReplyTransformVersion() != 0 || st.HasReplyTransforms() {
		t.Fatal("zero-value store must report version 0 and HasReplyTransforms=false")
	}
	st.RemoveReplyTransformRules("missing")
	src := "See ISSUE-42 and inline `ISSUE-42`.\n```go\nconst id = \"ISSUE-42\"\n```\nEnd ISSUE-42."
	if got := st.ApplyReplyTransforms(src); got != src {
		t.Fatalf("zero-value store must passthrough, got:\n%s", got)
	}

	// 1. 默认 prose 作用域只改散文，不改行内代码与围栏代码块。
	st.SetReplyTransformRules("vendor.jira", []uischema.ReplyTransformRule{
		{ID: "link-issue", Match: `ISSUE-(\d+)`, Replace: `[ISSUE-$1](https://jira.example/ISSUE-$1)`},
	})
	v1 := st.ReplyTransformVersion()
	if v1 == 0 || !st.HasReplyTransforms() {
		t.Fatalf("expected reply transforms active with non-zero version, v=%d", v1)
	}
	gotProse := st.ApplyReplyTransforms(src)
	if !strings.Contains(gotProse, "See [ISSUE-42](https://jira.example/ISSUE-42)") ||
		!strings.Contains(gotProse, "End [ISSUE-42](https://jira.example/ISSUE-42).") {
		t.Fatalf("expected prose occurrences rewritten, got:\n%s", gotProse)
	}
	if !strings.Contains(gotProse, "`ISSUE-42`") || !strings.Contains(gotProse, `const id = "ISSUE-42"`) {
		t.Fatalf("prose scope must not rewrite inline or fenced code, got:\n%s", gotProse)
	}

	// 2. code 作用域仅改代码段，不改散文。
	st.SetReplyTransformRules("vendor.jira", []uischema.ReplyTransformRule{
		{ID: "code-only", Match: `ISSUE-(\d+)`, Replace: `TICKET-$1`, Scope: uischema.ReplyScopeCode},
	})
	if st.ReplyTransformVersion() <= v1 {
		t.Fatal("expected ReplyTransformVersion to increase on rule update")
	}
	gotCode := st.ApplyReplyTransforms(src)
	if !strings.Contains(gotCode, "See ISSUE-42 and inline `TICKET-42`.") ||
		!strings.Contains(gotCode, `const id = "TICKET-42"`) ||
		!strings.Contains(gotCode, "End ISSUE-42.") {
		t.Fatalf("unexpected code scope transform output:\n%s", gotCode)
	}

	// 3. all 作用域全文替换。
	st.SetReplyTransformRules("vendor.jira", []uischema.ReplyTransformRule{
		{ID: "all-scope", Match: `ISSUE-(\d+)`, Replace: `ALL-$1`, Scope: uischema.ReplyScopeAll},
	})
	vBeforeRemove := st.ReplyTransformVersion()
	gotAll := st.ApplyReplyTransforms(src)
	if strings.Contains(gotAll, "ISSUE-42") || strings.Count(gotAll, "ALL-42") != 4 {
		t.Fatalf("expected all 4 occurrences rewritten in all scope, got:\n%s", gotAll)
	}

	// 4. 移除插件规则后递增版本号并恢复原文透传。
	st.RemoveReplyTransformRules("vendor.jira")
	if st.ReplyTransformVersion() <= vBeforeRemove {
		t.Fatal("expected ReplyTransformVersion to increase on rule removal")
	}
	if st.HasReplyTransforms() {
		t.Fatal("expected HasReplyTransforms false after removal")
	}
	if out := st.ApplyReplyTransforms(src); out != src {
		t.Fatalf("expected passthrough after rule removal, got:\n%s", out)
	}
}

func TestReplyTransformOversizedInputPassthroughAndInvalidRuleSkipped(t *testing.T) {
	var st Store
	st.SetReplyTransformRules("vendor.test", []uischema.ReplyTransformRule{
		{ID: "bad-empty-match", Match: ".*", Replace: "X"},
		{ID: "valid", Match: "FOO", Replace: "BAR"},
	})
	if got := st.ApplyReplyTransforms("hello FOO"); got != "hello BAR" {
		t.Fatalf("expected valid rule applied while empty-matching rule skipped, got %q", got)
	}
	huge := strings.Repeat("FOO ", (MaxReplyTransformInputBytes/4)+16)
	if got := st.ApplyReplyTransforms(huge); got != huge {
		t.Fatal("oversized input exceeding MaxReplyTransformInputBytes must pass through unchanged")
	}
}

func TestReplyTransformLargeFencedBlockAndMultiRuleReuse(t *testing.T) {
	var st Store
	st.SetReplyTransformRules("vendor.multi", []uischema.ReplyTransformRule{
		{ID: "noop-1", Match: `NEVER_MATCH_ALPHA`, Replace: "X", Scope: uischema.ReplyScopeProse},
		{ID: "noop-2", Match: `NEVER_MATCH_BETA`, Replace: "Y", Scope: uischema.ReplyScopeCode},
		{ID: "prose-ticket", Match: `TICKET-(\d+)`, Replace: `[TICKET-$1](https://example.com/$1)`, Scope: uischema.ReplyScopeProse},
		{ID: "code-tag", Match: `OLD_CONST`, Replace: `NEW_CONST`, Scope: uischema.ReplyScopeCode},
	})

	var b strings.Builder
	b.WriteString("Header TICKET-7 and inline `OLD_CONST`.\n```go\n")
	for range 2000 {
		b.WriteString("const item = OLD_CONST // TICKET-7 must remain untouched\n")
	}
	b.WriteString("```\nFooter TICKET-9.\n")
	src := b.String()

	got := st.ApplyReplyTransforms(src)
	if !strings.Contains(got, "Header [TICKET-7](https://example.com/7) and inline `NEW_CONST`.") {
		t.Fatalf("expected header prose and inline code rewritten, got prefix=%q", got[:120])
	}
	if !strings.Contains(got, "Footer [TICKET-9](https://example.com/9).") {
		t.Fatalf("expected footer prose rewritten, got suffix=%q", got[len(got)-80:])
	}
	if strings.Contains(got, "OLD_CONST") {
		t.Fatal("expected all code-scope OLD_CONST occurrences rewritten")
	}
	if strings.Count(got, "// TICKET-7 must remain untouched") != 2000 {
		t.Fatalf("expected fenced code block TICKET-7 untouched across all 2000 lines, count=%d", strings.Count(got, "// TICKET-7 must remain untouched"))
	}
}
