package commands

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"
)

func TestParseFrontmatter(t *testing.T) {
	t.Run("single line, quotes, comments and block scalars", func(t *testing.T) {
		raw := "\uFEFF---\r\n" +
			"description: \"审一遍 \\\"代码\\\"\\n顺便检查\"\r\n" +
			"single: 'it''s fine'\r\n" +
			"argument-hint: <file>  # trailing comment\r\n" +
			"notes: |\r\n" +
			"  第一行\r\n" +
			"  第二行\r\n" +
			"folded: >-\r\n" +
			"  第一段\r\n" +
			"\r\n" +
			"  第二段\r\n" +
			"---\r\n\r\n正文\r\n"

		parsed := ParseFrontmatter(raw)
		if parsed.Unclosed {
			t.Fatalf("expected closed frontmatter")
		}
		wantFM := map[string]string{
			"description":   "审一遍 \"代码\"\n顺便检查",
			"single":        "it's fine",
			"argument-hint": "<file>",
			"notes":         "第一行\n第二行",
			"folded":        "第一段 第二段",
		}
		if !reflect.DeepEqual(parsed.Frontmatter, wantFM) {
			t.Fatalf("frontmatter mismatch:\ngot:  %#v\nwant: %#v", parsed.Frontmatter, wantFM)
		}
		if parsed.Body != "正文\n" {
			t.Fatalf("body = %q, want %q", parsed.Body, "正文\n")
		}
	})

	t.Run("unclosed frontmatter keeps full normalized text as body", func(t *testing.T) {
		raw := "\uFEFF---\r\ndescription: x\r\n正文"
		parsed := ParseFrontmatter(raw)
		if !parsed.Unclosed {
			t.Fatalf("expected Unclosed=true")
		}
		if len(parsed.Frontmatter) != 0 {
			t.Fatalf("expected empty frontmatter, got %#v", parsed.Frontmatter)
		}
		if parsed.Body != "---\ndescription: x\n正文" {
			t.Fatalf("body = %q", parsed.Body)
		}
	})

	t.Run("empty frontmatter and no frontmatter", func(t *testing.T) {
		empty := ParseFrontmatter("---\n---\n\nhello")
		if empty.Unclosed || len(empty.Frontmatter) != 0 || empty.Body != "hello" {
			t.Fatalf("empty frontmatter unexpected: %#v", empty)
		}
		plain := ParseFrontmatter("# 标题\n正文")
		if plain.Unclosed || len(plain.Frontmatter) != 0 || plain.Body != "# 标题\n正文" {
			t.Fatalf("plain markdown unexpected: %#v", plain)
		}
	})
}

func TestLoadFourLayerPriorityNamespacesAndDiagnostics(t *testing.T) {
	root := t.TempDir()
	cwd := filepath.Join(root, "repo")
	appData := filepath.Join(root, "appData")
	claudeHome := filepath.Join(root, "claudeHome")
	t.Setenv("CLAUDE_CONFIG_DIR", claudeHome)

	writeFile(t, filepath.Join(cwd, ".plume", "commands", "git", "commit.md"), "---\ndescription: 提交\nargument-hint: <msg>\nargumentHint: <ignored>\n---\n写提交说明")
	writeFile(t, filepath.Join(cwd, ".plume", "commands", "review.MD"), "# 审一遍改动\n\n$ARGUMENTS")
	writeFile(t, filepath.Join(cwd, ".plume", "commands", ".hidden.md"), "应忽略")
	writeFile(t, filepath.Join(cwd, ".plume", "commands", ".secret", "x.md"), "应忽略")
	// 深度校验：第 3 层有效（a/b/c.md），第 4 层超限忽略（a/b/c/d.md）。
	writeFile(t, filepath.Join(cwd, ".plume", "commands", "a", "b", "c.md"), "三层有效")
	writeFile(t, filepath.Join(cwd, ".plume", "commands", "a", "b", "c", "d.md"), "四层忽略")

	// 个人 Plume：同名 review 被项目 Plume 遮蔽，但 own 压过两个 Claude 目录。
	writeFile(t, filepath.Join(appData, "commands", "review.md"), "个人被遮蔽")
	writeFile(t, filepath.Join(appData, "commands", "own.md"), "个人优先于 Claude")
	writeFile(t, filepath.Join(appData, "commands", "Bad Name.md"), "坏名字")
	longLine := strings.Repeat("测", 210)
	writeFile(t, filepath.Join(appData, "commands", "long.md"), "## "+longLine+"\n\nbody")
	writeFile(t, filepath.Join(appData, "commands", "broken-fm.md"), "---\ndescription: unclosed\n正文内容")

	// 项目 Claude 与个人 Claude：按四层优先级依次降级。
	writeFile(t, filepath.Join(cwd, ".claude", "commands", "own.md"), "项目 Claude 被个人 Plume 遮蔽")
	writeFile(t, filepath.Join(cwd, ".claude", "commands", "claude-shared.md"), "项目 Claude 胜出")
	writeFile(t, filepath.Join(claudeHome, "commands", "claude-shared.md"), "个人 Claude 被遮蔽")
	writeFile(t, filepath.Join(claudeHome, "commands", "claude-only.md"), "---\nargumentHint: <id>\n---\n全局 Claude")

	res := LoadForWorkspace(appData, cwd)

	byName := make(map[string]DiskCommand, len(res.Commands))
	names := make([]string, 0, len(res.Commands))
	for _, cmd := range res.Commands {
		byName[cmd.Name] = cmd
		names = append(names, cmd.Name)
	}
	wantNames := []string{"a:b:c", "broken-fm", "claude-only", "claude-shared", "git:commit", "long", "own", "review"}
	if !reflect.DeepEqual(names, wantNames) {
		t.Fatalf("loaded names = %v, want %v", names, wantNames)
	}

	if got := byName["git:commit"]; got.Description != "提交" || got.ArgumentHint != "<msg>" || got.Scope != ScopeWorkspace || got.Origin != OriginPlume {
		t.Fatalf("git:commit unexpected: %#v", got)
	}
	if got := byName["review"]; got.Description != "审一遍改动" || got.Scope != ScopeWorkspace || got.Origin != OriginPlume {
		t.Fatalf("review unexpected: %#v", got)
	}
	if got := byName["own"]; got.Scope != ScopeUser || got.Origin != OriginPlume {
		t.Fatalf("own should come from user plume: %#v", got)
	}
	if got := byName["claude-shared"]; got.Scope != ScopeWorkspace || got.Origin != OriginClaude {
		t.Fatalf("claude-shared should come from workspace claude: %#v", got)
	}
	if got := byName["claude-only"]; got.ArgumentHint != "<id>" || got.Scope != ScopeUser || got.Origin != OriginClaude {
		t.Fatalf("claude-only unexpected: %#v", got)
	}
	if got := []rune(byName["long"].Description); len(got) != maxDescription || got[len(got)-1] != '…' {
		t.Fatalf("long description rune len = %d, tail = %q", len(got), string(got[len(got)-1]))
	}
	if got := byName["broken-fm"]; !strings.Contains(got.Content, "description: unclosed") {
		t.Fatalf("unclosed frontmatter file should still load body: %#v", got)
	}

	var problems []ProblemKind
	shadowDetails := make(map[string]string)
	for _, d := range res.Diagnostics {
		problems = append(problems, d.Problem)
		if d.Problem == ProblemShadowed {
			shadowDetails[d.Path] = d.Detail
		}
	}
	sort.Slice(problems, func(i, j int) bool { return problems[i] < problems[j] })
	wantProblems := []ProblemKind{
		ProblemBadName,
		ProblemShadowed,
		ProblemShadowed,
		ProblemShadowed,
		ProblemUnclosed,
	}
	if !reflect.DeepEqual(problems, wantProblems) {
		t.Fatalf("diagnostics = %v, want %v (%#v)", problems, wantProblems, res.Diagnostics)
	}
	if winner := shadowDetails[filepath.Join(appData, "commands", "review.md")]; winner != filepath.Join(cwd, ".plume", "commands", "review.MD") {
		t.Fatalf("review shadowed winner = %q", winner)
	}
	if winner := shadowDetails[filepath.Join(cwd, ".claude", "commands", "own.md")]; winner != filepath.Join(appData, "commands", "own.md") {
		t.Fatalf("own shadowed winner = %q", winner)
	}
}

func TestLoadDeliverAndUnreadableDiagnostics(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "focus.md"), "---\ndeliver: steer\n---\n只看 $ARGUMENTS")
	writeFile(t, filepath.Join(dir, "after.md"), "---\ndelivery: followUp\n---\n跑完测试")
	writeFile(t, filepath.Join(dir, "plain.md"), "---\ndeliver: prompt\n---\n审一遍")
	writeFile(t, filepath.Join(dir, "typo.md"), "---\ndeliver: steering\n---\n纠偏")
	// 显式写空 deliver 键时优先于 delivery，不回退。
	writeFile(t, filepath.Join(dir, "override.md"), "---\ndeliver:\ndelivery: steer\n---\n默认")

	unreadablePath := filepath.Join(dir, "secret.md")
	testUnreadable := runtime.GOOS != "windows" && os.Geteuid() != 0
	if testUnreadable {
		writeFile(t, unreadablePath, "无法读取")
		if err := os.Chmod(unreadablePath, 0o000); err != nil {
			t.Fatalf("chmod failed: %v", err)
		}
		t.Cleanup(func() { _ = os.Chmod(unreadablePath, 0o644) })
	}

	res := Load([]Source{{Dir: dir, Scope: ScopeUser, Origin: OriginPlume}})
	gotDeliver := make(map[string]Delivery)
	for _, cmd := range res.Commands {
		gotDeliver[cmd.Name] = cmd.Deliver
	}
	wantDeliver := map[string]Delivery{
		"after":    DeliveryFollowUp,
		"focus":    DeliverySteer,
		"override": DeliveryDefault,
		"plain":    DeliveryDefault,
		"typo":     DeliveryDefault,
	}
	if !reflect.DeepEqual(gotDeliver, wantDeliver) {
		t.Fatalf("deliveries = %#v, want %#v", gotDeliver, wantDeliver)
	}

	foundBadDeliver := false
	foundUnreadable := false
	for _, d := range res.Diagnostics {
		if d.Problem == ProblemBadDeliver && d.Detail == "steering" {
			foundBadDeliver = true
		}
		if d.Problem == ProblemUnreadable && d.Path == unreadablePath {
			foundUnreadable = true
		}
	}
	if !foundBadDeliver {
		t.Fatalf("expected badDeliver diagnostic, got %#v", res.Diagnostics)
	}
	if testUnreadable && !foundUnreadable {
		t.Fatalf("expected unreadable diagnostic, got %#v", res.Diagnostics)
	}
}

func TestLoadSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink test skipped on windows")
	}
	root := t.TempDir()
	dotfiles := filepath.Join(root, "dotfiles")
	dir := filepath.Join(root, "commands")
	if err := os.MkdirAll(filepath.Join(dotfiles, "ops"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dotfiles, "ship.md"), "发版")
	writeFile(t, filepath.Join(dotfiles, "ops", "deploy.md"), "部署")

	if err := os.Symlink(filepath.Join(dotfiles, "ship.md"), filepath.Join(dir, "ship.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dotfiles, "ops"), filepath.Join(dir, "ops")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dotfiles, "missing.md"), filepath.Join(dir, "broken.md")); err != nil {
		t.Fatal(err)
	}

	res := Load([]Source{{Dir: dir, Scope: ScopeUser, Origin: OriginPlume}})
	var names []string
	for _, cmd := range res.Commands {
		names = append(names, cmd.Name)
	}
	want := []string{"ops:deploy", "ship"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("symlink loaded names = %v, want %v", names, want)
	}
}

func TestSourcesAndDirs(t *testing.T) {
	if PersonalDir("") != "" || ProjectDir("") != "" {
		t.Fatalf("empty dirs should return empty string")
	}
	customClaude := filepath.Join(t.TempDir(), "custom-claude")
	t.Setenv("CLAUDE_CONFIG_DIR", customClaude)
	if ClaudeHome() != customClaude {
		t.Fatalf("ClaudeHome() = %q, want %q", ClaudeHome(), customClaude)
	}

	sources := Sources("/data", "/proj")
	if len(sources) != 4 {
		t.Fatalf("expected 4 sources, got %d: %#v", len(sources), sources)
	}
	wantOrder := []struct {
		dir    string
		scope  Scope
		origin Origin
	}{
		{filepath.Join("/proj", ".plume", "commands"), ScopeWorkspace, OriginPlume},
		{filepath.Join("/data", "commands"), ScopeUser, OriginPlume},
		{filepath.Join("/proj", ".claude", "commands"), ScopeWorkspace, OriginClaude},
		{filepath.Join(customClaude, "commands"), ScopeUser, OriginClaude},
	}
	for i, want := range wantOrder {
		if sources[i].Dir != want.dir || sources[i].Scope != want.scope || sources[i].Origin != want.origin {
			t.Fatalf("source[%d] = %#v, want %#v", i, sources[i], want)
		}
	}

	noCwd := Sources("/data", "")
	if len(noCwd) != 2 || noCwd[0].Scope != ScopeUser || noCwd[1].Origin != OriginClaude {
		t.Fatalf("Sources without cwd unexpected: %#v", noCwd)
	}
}

func TestSplitArgumentsAndExpandTemplate(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []string
	}{
		{name: "empty", in: "", want: nil},
		{name: "whitespace_only", in: " \t\n\u3000 ", want: nil},
		{name: "double_and_single_quotes", in: `a "b c" 'd e'`, want: []string{"a", "b c", "d e"}},
		{name: "empty_quotes", in: `"" '' a`, want: []string{"", "", "a"}},
		{name: "windows_backslash_path", in: `C:\foo\bar "C:\Program Files\Plume\bin"`, want: []string{`C:\foo\bar`, `C:\Program Files\Plume\bin`}},
		{name: "named_quoted_value", in: `k="v 1" m='v 2'`, want: []string{"k=v 1", "m=v 2"}},
		{name: "nested_other_quote", in: `"a 'b' c" 'x "y" z'`, want: []string{"a 'b' c", `x "y" z`}},
		{name: "unclosed_quote", in: `a "b c`, want: []string{"a", "b c"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := SplitArguments(tc.in)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("SplitArguments(%q) = %#v, want %#v", tc.in, got, tc.want)
			}
		})
	}

	if got := ExpandTemplate("看 $1 和 $2，全部是 $ARGUMENTS", `x "y z"`); got != `看 x 和 y z，全部是 x "y z"` {
		t.Fatalf("ExpandTemplate = %q", got)
	}
	if got := ExpandTemplate("全部 $@ 越界:$3 零:$0 保留:$ARGUMENTS2", "one"); got != "全部 one 越界: 零: 保留:$ARGUMENTS2" {
		t.Fatalf("ExpandTemplate $@/bounds = %q", got)
	}
	// 单遍替换：参数内的 $2 不会被再次替换。
	if got := ExpandTemplate("$1 / $2", "$2 b"); got != "$2 / b" {
		t.Fatalf("single-pass failed: %q", got)
	}
	if got := ExpandTemplate("审一遍", "src/a.ts"); got != "审一遍\n\nsrc/a.ts" {
		t.Fatalf("append rest failed: %q", got)
	}
	if got := ExpandTemplate("  审一遍  ", ""); got != "审一遍" {
		t.Fatalf("empty rest failed: %q", got)
	}
}

func TestMatchRankResolveAndDedupe(t *testing.T) {
	if !ValidCommandName("git:commit-v2") || ValidCommandName("Bad_Name") || ValidCommandName("git:") || ValidCommandName("-a") {
		t.Fatalf("ValidCommandName behavior mismatch")
	}
	if !ValidCreateName("my-cmd-1") || ValidCreateName("git:commit") || ValidCreateName("my_cmd") {
		t.Fatalf("ValidCreateName behavior mismatch")
	}

	inv, ok := ParseInvocation("/Clear")
	if !ok || inv != (Invocation{Trigger: '/', Name: "clear", Rest: ""}) {
		t.Fatalf("ParseInvocation /Clear = %#v, %v", inv, ok)
	}
	inv, ok = ParseInvocation("$pdf 填表\n第二行  ")
	if !ok || inv != (Invocation{Trigger: '$', Name: "pdf", Rest: "填表\n第二行"}) {
		t.Fatalf("ParseInvocation $pdf = %#v, %v", inv, ok)
	}
	for _, tc := range []struct {
		input string
		want  Invocation
	}{
		{input: "/review\u3000main.go", want: Invocation{Trigger: '/', Name: "review", Rest: "main.go"}},
		{input: "/clear\u00a0extra", want: Invocation{Trigger: '/', Name: "clear", Rest: "extra"}},
		{input: "/review\u3000\u00a0", want: Invocation{Trigger: '/', Name: "review", Rest: ""}},
		{input: "$pdf\u3000第一页\n第二页", want: Invocation{Trigger: '$', Name: "pdf", Rest: "第一页\n第二页"}},
	} {
		got, ok := ParseInvocation(tc.input)
		if !ok || got != tc.want {
			t.Fatalf("ParseInvocation(%q) = %#v, %v; want %#v, true", tc.input, got, ok, tc.want)
		}
	}
	for _, nonInv := range []string{"", "/", "$", "普通消息", "/usr/bin", " /clear", "/review/bar", "/review中文", "/review\x80"} {
		if got, ok := ParseInvocation(nonInv); ok {
			t.Fatalf("expected false for %q, got %#v", nonInv, got)
		}
	}

	entries := []Entry{
		{Name: "doc", Description: "查找 commit 历史"},      // rank 4: description contains
		{Name: "precommit", Description: "钩子"},          // rank 3: name contains
		{Name: "git:commit-amend", Description: "修改提交"}, // rank 2: segment prefix
		{Name: "commit-msg", Description: "提交信息"},       // rank 1: name prefix
		{Name: "commit", Description: "直接提交"},           // rank 0: exact
		{Name: "unrelated", Description: "无关"},          // excluded
	}

	unfiltered := RankEntries(entries, "   ")
	if !reflect.DeepEqual(unfiltered, entries) {
		t.Fatalf("empty term should return copy of entries")
	}
	unfiltered[0].Name = "mutated"
	if entries[0].Name != "doc" {
		t.Fatalf("RankEntries empty term did not copy slice")
	}

	ranked := RankEntries(entries, "commit")
	var rankedNames []string
	for _, e := range ranked {
		rankedNames = append(rankedNames, e.Name)
	}
	wantRanked := []string{"commit", "commit-msg", "git:commit-amend", "precommit", "doc"}
	if !reflect.DeepEqual(rankedNames, wantRanked) {
		t.Fatalf("ranked = %v, want %v", rankedNames, wantRanked)
	}

	// ResolveEntry：精确、大小写不敏感、唯一末段、多末段冲突不猜。
	resolvePool := []Entry{
		{Name: "clear", Action: ActionClear},
		{Name: "git:commit"},
		{Name: "ops:deploy"},
		{Name: "k8s:deploy"},
	}
	if e, ok := ResolveEntry(resolvePool, "CLEAR"); !ok || e.Name != "clear" {
		t.Fatalf("exact case-insensitive resolve failed: %#v %v", e, ok)
	}
	if e, ok := ResolveEntry(resolvePool, "commit"); !ok || e.Name != "git:commit" {
		t.Fatalf("unique tail resolve failed: %#v %v", e, ok)
	}
	if _, ok := ResolveEntry(resolvePool, "deploy"); ok {
		t.Fatalf("ambiguous tail should not resolve")
	}
	if _, ok := ResolveEntry(resolvePool, "svn:commit"); ok {
		t.Fatalf("namespaced query should not match tail")
	}

	deduped := DedupeEntries(
		[]Entry{{Name: "clear", Action: ActionClear}, {Name: "commands", Action: ActionManage}},
		[]Entry{{Name: "CLEAR", Description: "disk"}, {Name: "review", Description: "disk"}},
	)
	if len(deduped) != 3 || deduped[0].Action != ActionClear || deduped[2].Name != "review" {
		t.Fatalf("DedupeEntries unexpected: %#v", deduped)
	}
}

func TestManageHelpers(t *testing.T) {
	root := t.TempDir()
	appData := filepath.Join(root, "appData")
	project := filepath.Join(root, "repo")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}

	if IsAbsoluteProject("relative/repo") != "" || IsAbsoluteProject("") != "" {
		t.Fatalf("non-absolute project should return empty")
	}
	if IsAbsoluteProject(project+string(filepath.Separator)) != filepath.Clean(project) {
		t.Fatalf("IsAbsoluteProject should clean absolute path")
	}

	if _, err := EnsureFolder(appData, "relative", ScopeWorkspace); !errors.Is(err, ErrScopeNeedsProject) {
		t.Fatalf("EnsureFolder without abs project = %v, want ErrScopeNeedsProject", err)
	}
	if _, err := CreateFile(appData, "", ScopeWorkspace, "ship", "body"); !errors.Is(err, ErrScopeNeedsProject) {
		t.Fatalf("CreateFile without project = %v, want ErrScopeNeedsProject", err)
	}
	if _, err := CreateFile(appData, project, ScopeUser, "Bad_Name", "body"); !errors.Is(err, ErrInvalidName) {
		t.Fatalf("CreateFile invalid name = %v, want ErrInvalidName", err)
	}

	created, err := CreateFile(appData, project, ScopeWorkspace, "ship-it", "内容")
	if err != nil {
		t.Fatalf("CreateFile failed: %v", err)
	}
	if created != filepath.Join(project, ".plume", "commands", "ship-it.md") {
		t.Fatalf("created path = %q", created)
	}
	if _, err := CreateFile(appData, project, ScopeWorkspace, "ship-it", "重复"); !errors.Is(err, ErrAlreadyExists) {
		t.Fatalf("duplicate CreateFile = %v, want ErrAlreadyExists", err)
	}

	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(root, "claude"))
	writeFile(t, filepath.Join(project, ".plume", "commands", "Bad Name.md"), "bad")
	writeFile(t, filepath.Join(project, ".claude", "commands", "from-claude.md"), "claude")
	res := LoadForWorkspace(appData, project)

	known := KnownPaths(res)
	if !known[created] || !known[filepath.Join(project, ".plume", "commands", "Bad Name.md")] {
		t.Fatalf("KnownPaths missing expected files: %#v", known)
	}
	if known[filepath.Join(root, "unrelated.md")] {
		t.Fatalf("KnownPaths should not contain unrelated path")
	}

	taken := TakenPlumeNames(res.Commands)
	if !taken[ScopeWorkspace]["ship-it"] {
		t.Fatalf("TakenPlumeNames should include workspace plume command: %#v", taken)
	}
	if taken[ScopeWorkspace]["from-claude"] {
		t.Fatalf("TakenPlumeNames must ignore claude origin commands: %#v", taken)
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}
