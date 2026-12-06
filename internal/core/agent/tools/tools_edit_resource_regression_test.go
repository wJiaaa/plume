package tools

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/resources"
	"plume/internal/core/workspace/scratch"
)

func TestEditEscapeNormalizationAndReindentGuard(t *testing.T) {
	// 1. 第 4 级转义匹配时，new_string 中的结构性 \n/\t 应同步还原，同时保留源字符串字面量内合法 \n。
	src := "func demo() {\n\ta := 1\n\tb := 2\n}\n"
	updated, count, strat, errMsg := applyFuzzyEdit(
		src,
		`func demo() {\n\ta := 1\n\tb := 2\n}`,
		`func demo() {\n\ta := 10\n\tmsg := "x\ny"\n}`,
		false,
	)
	if errMsg != "" || count != 1 || strat != stratEscapeNormalized {
		t.Fatalf("第 4 级转义匹配失败：strat=%s count=%d err=%s", strat, count, errMsg)
	}
	want := "func demo() {\n\ta := 10\n\tmsg := \"x\\ny\"\n}\n"
	if updated != want {
		t.Fatalf("第 4 级替换结果不符：\nwant=%q\ngot =%q", want, updated)
	}

	// 2. 第 5 级 \uXXXX Unicode 转义匹配时，new_string 的 \uXXXX 也应同规则还原。
	srcUni := "title := \"旧标题\"\n"
	uUpdated, uCount, uStrat, uErr := applyFuzzyEdit(srcUni, `title := "\u65e7\u6807\u9898"`, `title := "\u65b0\u6807\u9898"`, false)
	if uErr != "" || uCount != 1 || uStrat != stratUnicodeNormalized {
		t.Fatalf("第 5 级 Unicode 转义匹配失败：strat=%s count=%d err=%s", uStrat, uCount, uErr)
	}
	if uUpdated != "title := \"新标题\"\n" {
		t.Fatalf("第 5 级替换结果应同步还原 new_string Unicode 转义：got=%q", uUpdated)
	}

	// 3. reindentReplacement：当 new_string 已照原文件写好缩进时保持原样不动；仅与 old_string 同偏移才重缩进。
	origBlock := "        x := 1\n        y := 2"
	wrongOld := "    x := 1\n    y := 2"
	alreadyRightNew := "        x := 10\n        y := 20"
	if got := reindentReplacement(origBlock, wrongOld, alreadyRightNew); got != alreadyRightNew {
		t.Fatalf("new_string 已按原文件写好缩进时绝不能二次叠加缩进：\nwant=%q\ngot =%q", alreadyRightNew, got)
	}
	sameOffsetNew := "    x := 10\n    if ok {\n        y := 20\n    }"
	wantShifted := "        x := 10\n        if ok {\n            y := 20\n        }"
	if got := reindentReplacement(origBlock, wrongOld, sameOffsetNew); got != wantShifted {
		t.Fatalf("old/new 共享相同缩进偏移时应按原缩进整体平移：\nwant=%q\ngot =%q", wantShifted, got)
	}
}

func TestGlobAndGrepSupportAllRegisteredResourceSchemes(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	dataDir := t.TempDir()
	scratchMgr := scratch.NewManager(dataDir)
	sessDir, err := scratchMgr.EnsureSessionDir("sess-cur")
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(sessDir, "plan.md"), []byte("scratch needle here\n"), 0o600)
	meta, err := scratchMgr.Artifacts().Keep("sess-cur", "bash", "artifact line 1\nTARGET_ARTIFACT_TOKEN\n")
	if err != nil {
		t.Fatal(err)
	}

	router := resources.NewRouter()
	_ = router.Register(resources.NewScratchHandler(scratchMgr))
	_ = router.Register(resources.NewArtifactHandler(scratchMgr.Artifacts()))
	_ = router.Register(resources.NewSessionHandler(&resources.SessionProviderFunc{
		ListSessionsFn: func(context.Context) ([]resources.SessionSummary, error) {
			return []resources.SessionSummary{
				{ID: "sess-prev", Title: "历史排查", UpdatedAt: 200},
				{ID: "sess-cur", Title: "当前会话", UpdatedAt: 300},
			}, nil
		},
		LoadTranscriptFn: func(_ context.Context, sid string) ([]resources.TranscriptMessage, error) {
			if sid == "sess-prev" {
				return []resources.TranscriptMessage{
					{Role: resources.RoleUser, Text: "SESSION_SPECIAL_MARKER 排查结论"},
				}, nil
			}
			return nil, resources.ErrNotFound
		},
	}))
	_ = router.Register(&resources.FuncHandler{
		SchemeName: resources.SchemeMCP,
		Desc:       "MCP resources",
		ListFn: func(context.Context, resources.Scope) ([]resources.Entry, error) {
			return []resources.Entry{
				{Value: "mcp://docs/guide.md", Description: "Guide"},
				{Value: "mcp://docs/api.json", Description: "API"},
			}, nil
		},
		ResolveFn: func(_ context.Context, parsed resources.ParsedURL, _ resources.Scope) (resources.Resource, error) {
			if parsed.Path == "docs/guide.md" {
				return resources.Resource{URL: "mcp://docs/guide.md", Content: "MCP_GUIDE_NEEDLE\n"}, nil
			}
			return resources.Resource{URL: "mcp://docs/api.json", Content: `{"ok":true}`}, nil
		},
	})

	tc := &agent.ToolContext{
		SessionID:  "sess-cur",
		Scope:      workspace.Scope{CWD: ws, DataDir: dataDir, ScratchDirs: []string{sessDir}},
		Permission: agent.PermissionAuto,
		Resources:  router,
	}

	// glob: session://, artifact://, mcp://
	gSess := (globTool{}).Execute(ctx, tc, json.RawMessage(`{"pattern":"sess-*","path":"session://"}`))
	if gSess.IsError || !strings.Contains(gSess.Content, "session://sess-prev") || strings.Contains(gSess.Content, "sess-cur") {
		t.Fatalf("glob session:// 异常：%+v", gSess)
	}
	gMCP := (globTool{}).Execute(ctx, tc, json.RawMessage(`{"pattern":"**/*.md","path":"mcp://"}`))
	if gMCP.IsError || !strings.Contains(gMCP.Content, "mcp://docs/guide.md") || strings.Contains(gMCP.Content, "api.json") {
		t.Fatalf("glob mcp:// 异常：%+v", gMCP)
	}
	gArt := (globTool{}).Execute(ctx, tc, json.RawMessage(`{"pattern":"*","path":"artifact://"}`))
	if gArt.IsError || !strings.Contains(gArt.Content, "artifact://"+meta.ID) {
		t.Fatalf("glob artifact:// 异常：%+v", gArt)
	}

	// grep: session://, artifact://, mcp://
	rSess := (grepTool{}).Execute(ctx, tc, json.RawMessage(`{"pattern":"SESSION_SPECIAL_MARKER","path":"session://"}`))
	if rSess.IsError || !strings.Contains(rSess.Content, "session://sess-prev:1:") {
		t.Fatalf("grep session:// 异常：%+v", rSess)
	}
	rArt := (grepTool{}).Execute(ctx, tc, json.RawMessage(`{"pattern":"TARGET_ARTIFACT_TOKEN","path":"artifact://`+meta.ID+`"}`))
	if rArt.IsError || !strings.Contains(rArt.Content, "artifact://"+meta.ID+":2:") {
		t.Fatalf("grep artifact://<id> 异常：%+v", rArt)
	}
	rMCP := (grepTool{}).Execute(ctx, tc, json.RawMessage(`{"pattern":"MCP_GUIDE_NEEDLE","path":"mcp://"}`))
	if rMCP.IsError || !strings.Contains(rMCP.Content, "mcp://docs/guide.md:1:") {
		t.Fatalf("grep mcp:// 异常：%+v", rMCP)
	}
}

func TestGrepGitIgnoredExplicitDirAndGitLsFilesFallback(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("环境无 git")
	}
	ws := t.TempDir()
	dataDir := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = ws
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v %s", args, err, out)
		}
	}
	runGit("init")
	_ = os.WriteFile(filepath.Join(ws, ".gitignore"), []byte("ignored_custom/\nignored_file.log\n"), 0o644)
	_ = os.WriteFile(filepath.Join(ws, "tracked.go"), []byte("package main\n// COMMON_TOKEN\n"), 0o644)
	_ = os.MkdirAll(filepath.Join(ws, "ignored_custom"), 0o755)
	_ = os.WriteFile(filepath.Join(ws, "ignored_custom", "hidden.txt"), []byte("COMMON_TOKEN\nIGNORED_ONLY_TOKEN\n"), 0o644)
	_ = os.WriteFile(filepath.Join(ws, "ignored_file.log"), []byte("IGNORED_FILE_TOKEN\n"), 0o644)
	runGit("add", ".gitignore", "tracked.go")
	runGit("commit", "-m", "init")

	tc := &agent.ToolContext{
		SessionID:  "s-grep-git",
		Scope:      workspace.Scope{CWD: ws, DataDir: dataDir},
		Permission: agent.PermissionAuto,
	}

	// 1. 常规搜索（含 context=1 走 Go 回退路径）：应优先按 git ls-files 遵循 .gitignore，不命中 ignored_custom/。
	outNormal := (grepTool{}).Execute(context.Background(), tc, json.RawMessage(`{"pattern":"COMMON_TOKEN","context":1}`))
	if outNormal.IsError || !strings.Contains(outNormal.Content, "tracked.go") || strings.Contains(outNormal.Content, "ignored_custom") {
		t.Fatalf("常规 Go 回退 grep 应通过 git ls-files 遵循 .gitignore：%+v", outNormal)
	}

	// 2. 显式点名被 .gitignore 忽略的目录（走 rg 或 Go 回退均须命中）。
	outIgnoredDir := (grepTool{}).Execute(context.Background(), tc, json.RawMessage(`{"pattern":"IGNORED_ONLY_TOKEN","path":"ignored_custom"}`))
	if outIgnoredDir.IsError || !strings.Contains(outIgnoredDir.Content, "ignored_custom/hidden.txt:2:") {
		t.Fatalf("显式指定被 .gitignore 忽略目录时 grep 必须命中：%+v", outIgnoredDir)
	}

	// 3. 显式点名被 .gitignore 忽略的目录并走 Go 回退（context=1）。
	outIgnoredDirGo := (grepTool{}).Execute(context.Background(), tc, json.RawMessage(`{"pattern":"IGNORED_ONLY_TOKEN","path":"ignored_custom","context":1}`))
	if outIgnoredDirGo.IsError || !strings.Contains(outIgnoredDirGo.Content, "ignored_custom/hidden.txt:2:") {
		t.Fatalf("显式指定被 .gitignore 忽略目录时 Go 回退 grep 必须命中：%+v", outIgnoredDirGo)
	}
}
