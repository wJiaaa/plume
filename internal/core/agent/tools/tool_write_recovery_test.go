// 验证文本读写的快照、匹配、编码与工作区安全边界。
package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/approval"
)

func readNote(t *testing.T, content string) (*agent.ToolContext, string) {
	t.Helper()
	tc, _ := modeToolContext(t, agent.PermissionAuto, approval.AttendanceInteractive)
	path := filepath.Join(tc.Scope.CWD, "note.txt")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if out := (readTool{}).Execute(t.Context(), tc, []byte(`{"path":"note.txt"}`)); out.IsError {
		t.Fatal(out.Content)
	}
	return tc, path
}

func TestWriteAllowsMtimeChangeWhenContentHashUnchanged(t *testing.T) {
	tc, path := readNote(t, "原文\r\n")
	ResetReadStateForTest()
	changed := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, changed, changed); err != nil {
		t.Fatal(err)
	}
	if out := (writeTool{}).Execute(t.Context(), tc, writeArgs(t, "note.txt", "更新\n")); out.IsError {
		t.Fatal(out.Content)
	}
}

func TestWriteRejectsExternalContentMutation(t *testing.T) {
	tc, path := readNote(t, "abc")
	if err := os.WriteFile(path, []byte("xyz"), 0o600); err != nil {
		t.Fatal(err)
	}
	changed := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, changed, changed); err != nil {
		t.Fatal(err)
	}
	out := (writeTool{}).Execute(t.Context(), tc, writeArgs(t, "note.txt", "updated"))
	if !out.IsError || !strings.Contains(out.Content, "外部修改") {
		t.Fatal(out.Content)
	}
}

func TestEditRecoversStaleReadWhenExactMatchUnique(t *testing.T) {
	tc, path := readNote(t, "first\ntarget\n")
	if err := os.WriteFile(path, []byte("external\r\ntarget\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := (editTool{}).Execute(t.Context(), tc, []byte(`{"path":"note.txt","old_string":"target","new_string":"done"}`))
	got, err := os.ReadFile(path)
	if out.IsError || !strings.Contains(out.Content, "精确匹配安全应用") || err != nil || string(got) != "external\r\ndone\r\n" {
		t.Fatalf("%s, %q, %v", out.Content, got, err)
	}
}

func TestEditRejectsStaleReadWhenFuzzyOrAmbiguous(t *testing.T) {
	tc, path := readNote(t, "target")
	for _, c := range []struct{ text, old string }{{"target target", "target"}, {"other\n  target", "    target"}, {"unrelated", "target"}} {
		if err := os.WriteFile(path, []byte(c.text), 0o600); err != nil {
			t.Fatal(err)
		}
		args := mustJSON(t, map[string]string{"path": "note.txt", "old_string": c.old, "new_string": "done"})
		out := (editTool{}).Execute(t.Context(), tc, args)
		if !out.IsError || !strings.Contains(out.Content, "外部修改") || !strings.Contains(out.Content, "重新 read") {
			t.Fatal(out.Content)
		}
	}
}

func TestEditRejectsOversizedFileAndNonUTF8Encoding(t *testing.T) {
	tc, path := readNote(t, "first")
	for msg, raw := range map[string]string{"10 MiB": strings.Repeat("x", 10*1024*1024+1), "GBK": "x\xd6\xd0", "UTF-16 Big-Endian": "\xfe\xff\x00x", "二进制": "x\x00"} {
		if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		out := (editTool{}).Execute(t.Context(), tc, []byte(`{"path":"note.txt","old_string":"x","new_string":"y"}`))
		if !out.IsError || !strings.Contains(out.Content, msg) {
			t.Fatalf("期望 %s，得到 %s", msg, out.Content)
		}
	}
}

func TestEditDeleteWholeLineConsumesTrailingNewline(t *testing.T) {
	for _, c := range []struct{ text, old, want string }{
		{"a\nb\nc\n", "b", "a\nc\n"}, {"ab\nc", "b", "a\nc"}, {"b\nb\nend", "b", "end"}, {"b\n\nend", "b\n", "\nend"},
	} {
		got, _, _, msg := applyFuzzyEdit(c.text, c.old, "", true)
		if msg != "" || got != c.want {
			t.Fatalf("%q 删除 %q 得到 %q，%s", c.text, c.old, got, msg)
		}
	}
}

func TestEditBidirectionalUnicodeEscapeMatching(t *testing.T) {
	for _, c := range []struct{ text, old, repl, want string }{
		{`\u4e2d\u6587`, "中文", "中国", `\u4e2d\u56fd`},
		{`a\u4E2D\u6587`, "a中文", "中国", `\u4E2D\u56FD`},
		{`\u4E2d\u6587`, "中文", "中国", `\u4E2d\u56fd`},
		{"中文", `\u4e2d\u6587`, `\u4e2d\u56fd`, "中国"},
		{`\\u4e2d \u4e2d`, "中", "国", `\\u4e2d \u56fd`},
	} {
		got, _, strategy, msg := applyFuzzyEdit(c.text, c.old, c.repl, false)
		if msg != "" || strategy != stratUnicodeNormalized || got != c.want {
			t.Fatalf("%q 得到 %q，%s", c.text, got, msg)
		}
	}
}

func TestReadClassifiesLegacyEncodingAndUTF16(t *testing.T) {
	tc, _ := modeToolContext(t, agent.PermissionAuto, approval.AttendanceInteractive)
	for msg, raw := range map[string]string{"UTF-16 Big-Endian": "\xfe\xff\x00a", "UTF-16 Little-Endian": "\xff\xfea\x00", "二进制文件": "a\x00", "GBK": "\xd6\xd0"} {
		if err := os.WriteFile(filepath.Join(tc.Scope.CWD, "note.txt"), []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		out := (readTool{}).Execute(t.Context(), tc, []byte(`{"path":"note.txt"}`))
		if !out.IsError || !strings.Contains(out.Content, msg) {
			t.Fatalf("期望 %s，得到 %s", msg, out.Content)
		}
	}
}

func TestReadCloudPlaceholderDetection(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("仅 macOS 检测未分配磁盘块的文件")
	}
	tc, path := readNote(t, "")
	if err := os.Truncate(path, 1024*1024); err != nil {
		t.Fatal(err)
	}
	for _, out := range []agent.ToolOutput{
		(readTool{}).Execute(t.Context(), tc, []byte(`{"path":"note.txt"}`)),
		(editTool{}).Execute(t.Context(), tc, []byte(`{"path":"note.txt","old_string":"x","new_string":"y"}`)),
	} {
		if !out.IsError || !strings.Contains(out.Content, "Finder") {
			t.Fatal(out.Content)
		}
	}
}

func TestWriteSubagentBlocksWorkspaceReportMarkdown(t *testing.T) {
	tc, _ := modeToolContext(t, agent.PermissionAuto, approval.AttendanceInteractive)
	tc.Scope.ScratchDirs = []string{t.TempDir()}
	tc.IsSubagent = true
	for _, path := range []string{"REPORT.md", "SUMMARY_01.md", "doc/findings.md", "Analysis.MD"} {
		out := (writeTool{}).Execute(t.Context(), tc, writeArgs(t, path, "draft"))
		if !out.IsError || !strings.Contains(out.Content, "scratch://") {
			t.Fatalf("%s: %s", path, out.Content)
		}
	}
	for _, path := range []string{"scratch://REPORT.md", "README.md"} {
		if out := (writeTool{}).Execute(t.Context(), tc, writeArgs(t, path, "draft")); out.IsError {
			t.Fatal(out.Content)
		}
	}
	tc.IsSubagent = false
	if out := (writeTool{}).Execute(t.Context(), tc, writeArgs(t, "REPORT.md", "ok")); out.IsError {
		t.Fatal(out.Content)
	}
}

func TestFindRipgrepBinaryRejectsWorkspacePathHijack(t *testing.T) {
	tc, _ := modeToolContext(t, agent.PermissionAuto, approval.AttendanceInteractive)
	allowed, scratch, trusted := t.TempDir(), t.TempDir(), t.TempDir()
	tc.Scope.AllowedPaths = []string{allowed}
	tc.Scope.ScratchDirs = []string{scratch}
	dirs := []string{tc.Scope.CWD, allowed, scratch, trusted}
	name := "rg"
	if runtime.GOOS == "windows" {
		name = "rg.exe"
	}
	for _, dir := range dirs {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("unused"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PLUME_RIPGREP", "")
	t.Setenv("PATH", strings.Join(dirs, string(os.PathListSeparator)))
	if got := workspace.FindRipgrepBinary(tc.Scope); got != workspace.Canonical(filepath.Join(trusted, name)) {
		t.Fatalf("rg=%q", got)
	}
}

func TestEditStaleReplaceAllPreservesOtherChanges(t *testing.T) {
	tc, path := readNote(t, "old\nold")
	if err := os.WriteFile(path, []byte("other\nold\nold"), 0o600); err != nil {
		t.Fatal(err)
	}
	args := []byte(`{"path":"note.txt","old_string":"old","new_string":"new","replace_all":true}`)
	out := (editTool{}).Execute(t.Context(), tc, args)
	if out.IsError || out.DiffNew != "other\nnew\nnew" || !strings.Contains(out.Content, "精确匹配安全应用") {
		t.Fatal(out.Content)
	}
}

func TestWriteSnapshotWithoutContentHashUsesMetadata(t *testing.T) {
	tc, path := readNote(t, "abc")
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	old := map[string]readFileRecord{workspace.Canonical(path): {MtimeNs: st.ModTime().UnixNano(), Size: st.Size(), IsText: true}}
	if err := writeFileAtomic(readStateFilePath(tc.Scope.DataDir, tc.SessionID), mustJSON(t, old)); err != nil {
		t.Fatal(err)
	}
	ResetReadStateForTest()
	if verdict := checkReadBeforeModify(tc.Scope.DataDir, tc.SessionID, path, "note.txt", true, [32]byte{}); verdict.errMsg != "" {
		t.Fatal(verdict.errMsg)
	}
	changed := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, changed, changed); err != nil {
		t.Fatal(err)
	}
	if out := (writeTool{}).Execute(t.Context(), tc, writeArgs(t, "note.txt", "updated")); !out.IsError || !strings.Contains(out.Content, "外部修改") {
		t.Fatal(out.Content)
	}
}

func TestWriteAtomicVerifiesDiskSize(t *testing.T) {
	path := filepath.Join(t.TempDir(), "target")
	if err := verifyWrittenSize(path, 5); err == nil || !strings.Contains(err.Error(), "写盘完整性校验失败") {
		t.Fatalf("缺失文件校验: %v", err)
	}
	if err := writeFileAtomic(path, []byte("12345")); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, 2); err != nil {
		t.Fatal(err)
	}
	if err := verifyWrittenSize(path, 5); err == nil || !strings.Contains(err.Error(), "实际 2 字节，预期 5 字节") {
		t.Fatalf("截断校验: %v", err)
	}
}

func TestEditAfterTimestampChangeKeepsQuoteMatching(t *testing.T) {
	tc, path := readNote(t, "“原文”\n")
	changed := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, changed, changed); err != nil {
		t.Fatal(err)
	}
	args := mustJSON(t, map[string]string{"path": "note.txt", "old_string": `"原文"`, "new_string": `"更新"`})
	out := (editTool{}).Execute(t.Context(), tc, args)
	if out.IsError || out.DiffNew != "“更新”\n" || strings.Contains(out.Content, "外部修改") {
		t.Fatalf("%s, %q", out.Content, out.DiffNew)
	}
}

func TestEditStaleReadChecksDiskAfterApproval(t *testing.T) {
	tc, path := readNote(t, "before\nold")
	tc.Permission = agent.PermissionAsk
	if err := os.WriteFile(path, []byte("external\nold"), 0o600); err != nil {
		t.Fatal(err)
	}
	tc.SetApprover(func(context.Context, agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		err := os.WriteFile(path, []byte("during approval\nold"), 0o600)
		return agent.ApprovalDecision{Verdict: agent.VerdictAllowOnce}, err
	})
	out := (editTool{}).Execute(t.Context(), tc, []byte(`{"path":"note.txt","old_string":"old","new_string":"new"}`))
	got, err := os.ReadFile(path)
	if !out.IsError || err != nil || string(got) != "during approval\nold" {
		t.Fatalf("%s，%q，%v", out.Content, got, err)
	}
}

func TestEditBlockAnchorRejectsDilutedMiddleLine(t *testing.T) {
	disk := strings.Join([]string{
		"func calc(v int) int {",
		"\ta := v + 1",
		"\tb := a + 2",
		"\tc := b + 3",
		"\td := c + 4",
		"\te := d + 5",
		"\tf := e + 6",
		"\tg := f + 7",
		"\treturn handleCompletelyDifferentBranch(g)",
		"}",
	}, "\n")
	dilutedOld := strings.Join([]string{
		"func calc(v int) int {",
		"\ta := v + 1",
		"\tb := a + 2",
		"\tc := b + 3",
		"\td := c + 4",
		"\te := d + 5",
		"\tf := e + 6",
		"\tg := f + 7",
		"\treturn g",
		"}",
	}, "\n")
	if _, _, _, msg := applyFuzzyEdit(disk, dilutedOld, "replaced", false); msg == "" {
		t.Fatal("单行差异过大的长代码块不应通过 block_anchor 均值稀释")
	}

	minorOld := strings.Join([]string{
		"func calc(v int) int {",
		"\ttotalCount := computeValue(v)",
		"\treturn totalCount",
		"}",
	}, "\n")
	minorDisk := strings.Join([]string{
		"func calc(v int) int {",
		"\ttotalCount := computeValues(v)",
		"\treturn totalCount",
		"}",
	}, "\n")
	got, count, strat, msg := applyFuzzyEdit(minorDisk, minorOld, "func calc(v int) int {\n\treturn v\n}", false)
	if msg != "" || count != 1 || strat != stratBlockAnchor || !strings.Contains(got, "return v") {
		t.Fatalf("轻微字符漂移应命中 block_anchor：got=%q count=%d strat=%q msg=%s", got, count, strat, msg)
	}
}

func TestEditSurfacesMatchStrategyDetailsAndFuzzyNotice(t *testing.T) {
	type editDet struct {
		Kind           string `json:"kind"`
		MatchStrategy  string `json:"matchStrategy"`
		StaleRecovered bool   `json:"staleRecovered"`
	}
	parseDet := func(t *testing.T, raw json.RawMessage) editDet {
		t.Helper()
		var d editDet
		if err := json.Unmarshal(raw, &d); err != nil {
			t.Fatalf("解析 edit Details 失败：%v raw=%s", err, string(raw))
		}
		return d
	}

	// 1. 精确匹配：Details 记录 exact，不附加容错提示。
	tc, path := readNote(t, "func demo() {\n\ttotalCount := computeValues(1)\n\treturn totalCount\n}\n")
	outExact := (editTool{}).Execute(t.Context(), tc, mustJSON(t, map[string]string{
		"path": "note.txt", "old_string": "func demo()", "new_string": "func sample()",
	}))
	if outExact.IsError || strings.Contains(outExact.Content, "容错匹配命中") {
		t.Fatalf("精确匹配异常：%s", outExact.Content)
	}
	if d := parseDet(t, outExact.Details); d.Kind != "edit" || d.MatchStrategy != string(stratExact) || d.StaleRecovered {
		t.Fatalf("精确匹配 Details 异常：%+v", d)
	}

	// 2. 外部修改后精确恢复：Details 记录 exact + staleRecovered=true，不附加容错提示。
	if err := os.WriteFile(path, []byte("// external\nfunc sample() {\n\ttotalCount := computeValues(1)\n\treturn totalCount\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	outStale := (editTool{}).Execute(t.Context(), tc, mustJSON(t, map[string]string{
		"path": "note.txt", "old_string": "func sample()", "new_string": "func target()",
	}))
	if outStale.IsError || strings.Contains(outStale.Content, "容错匹配命中") {
		t.Fatalf("外部修改精确恢复异常：%s", outStale.Content)
	}
	if d := parseDet(t, outStale.Details); d.MatchStrategy != string(stratExact) || !d.StaleRecovered {
		t.Fatalf("外部修改精确恢复 Details 异常：%+v", d)
	}

	// 3. block_anchor 容错命中：Details 记录 block_anchor，且输出带核对提示。
	outFuzzy := (editTool{}).Execute(t.Context(), tc, mustJSON(t, map[string]string{
		"path":       "note.txt",
		"old_string": "func target() {\n\ttotalCount := computeValue(1)\n\treturn totalCount\n}",
		"new_string": "func target() {\n\treturn 2\n}",
	}))
	if outFuzzy.IsError || !strings.Contains(outFuzzy.Content, "容错匹配命中") || !strings.Contains(outFuzzy.Content, "block_anchor") {
		t.Fatalf("block_anchor 应输出容错核对提示：%s", outFuzzy.Content)
	}
	if d := parseDet(t, outFuzzy.Details); d.MatchStrategy != string(stratBlockAnchor) || d.StaleRecovered {
		t.Fatalf("block_anchor Details 异常：%+v", d)
	}
}
