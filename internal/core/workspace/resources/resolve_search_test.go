package resources

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"plume/internal/core/workspace/scratch"
)

func TestNewDefaultRouterAndResolveSearchTargetAcrossSchemes(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	mgr := scratch.NewManager(dataDir)
	sessDir, err := mgr.EnsureSessionDir("sess-1")
	if err != nil {
		t.Fatal(err)
	}
	subDir := filepath.Join(sessDir, "notes")
	_ = os.MkdirAll(subDir, 0o700)
	_ = os.WriteFile(filepath.Join(subDir, "todo.md"), []byte("scratch line\n"), 0o600)
	artMeta, err := mgr.Artifacts().Keep("sess-1", "bash", "first\nARTIFACT_HIT\n")
	if err != nil {
		t.Fatal(err)
	}

	provider := &SessionProviderFunc{
		ListSessionsFn: func(context.Context) ([]SessionSummary, error) {
			return []SessionSummary{
				{ID: "sess-1", Title: "self", UpdatedAt: 300},
				{ID: "sess-old", Title: "old", UpdatedAt: 200},
			}, nil
		},
		LoadTranscriptFn: func(_ context.Context, sid string) ([]TranscriptMessage, error) {
			if sid == "sess-old" {
				return []TranscriptMessage{{Role: RoleUser, Text: "SESSION_HIT_TEXT"}}, nil
			}
			return nil, ErrNotFound
		},
	}

	r := NewRouter()
	if err := r.Register(NewScratchHandler(mgr)); err != nil {
		t.Fatalf("Register scratch failed: %v", err)
	}
	if err := r.Register(NewArtifactHandler(mgr.Artifacts())); err != nil {
		t.Fatalf("Register artifact failed: %v", err)
	}
	if err := r.Register(NewSessionHandler(provider)); err != nil {
		t.Fatalf("Register session failed: %v", err)
	}
	// 验证 RegisterSessionProvider 对重复注册返回 ErrDuplicateScheme，对空路由正常注册。
	r2 := NewRouter()
	if err := RegisterSessionProvider(r2, provider); err != nil {
		t.Fatalf("RegisterSessionProvider failed: %v", err)
	}
	if err := RegisterSessionProvider(r2, provider); err == nil {
		t.Fatal("重复注册 session:// 应报错")
	}

	_ = r.Register(&FuncHandler{
		SchemeName: SchemeMCP,
		Desc:       "MCP resources",
		ListFn: func(context.Context, Scope) ([]Entry, error) {
			return []Entry{
				{Value: "mcp://github/issues/1.md", Description: "issue 1"},
				{Value: "mcp://github/pulls/2.txt", Description: "pr 2"},
			}, nil
		},
		ResolveFn: func(_ context.Context, p ParsedURL, _ Scope) (Resource, error) {
			return Resource{URL: "mcp://" + p.Path, Content: "content of " + p.Path}, nil
		},
	})

	scope := Scope{SessionID: "sess-1", ScratchDir: sessDir}

	// 1. 普通本地路径 handled=false
	if _, handled, err := r.ResolveSearchTarget(ctx, "/tmp/demo", scope, false); handled || err != nil {
		t.Fatalf("普通路径不应被资源路由接管：handled=%v err=%v", handled, err)
	}

	// 2. scratch:// 解析为本机磁盘目录，FormatLocalURI 还原规范地址
	stScratch, handled, err := r.ResolveSearchTarget(ctx, "scratch://", scope, false)
	if err != nil || !handled || stScratch.LocalPath == "" || stScratch.Virtual {
		t.Fatalf("scratch:// 应解析为本机磁盘目录：%+v err=%v", stScratch, err)
	}
	if gotURI := stScratch.FormatLocalURI(filepath.Join(subDir, "todo.md")); gotURI != "scratch://notes/todo.md" {
		t.Fatalf("FormatLocalURI 不符：got=%q", gotURI)
	}

	// 3. session:// 与 artifact:// 展开为虚拟文件集合并支持内存 grep/glob
	stSess, handled, err := r.ResolveSearchTarget(ctx, "session://", scope, true)
	if err != nil || !handled || !stSess.Virtual || len(stSess.Files) != 1 {
		t.Fatalf("session:// 应展开为虚拟集合：%+v err=%v", stSess, err)
	}
	hits := GrepVirtualFiles(stSess, regexp.MustCompile("SESSION_HIT_TEXT"), nil, VirtualGrepOptions{Limit: 10})
	if len(hits) != 1 || !strings.Contains(hits[0], "session://sess-old:1:") {
		t.Fatalf("GrepVirtualFiles(session://) 异常：%v", hits)
	}

	stArt, handled, err := r.ResolveSearchTarget(ctx, "artifact://"+artMeta.ID, scope, true)
	if err != nil || !handled || !stArt.Virtual || len(stArt.Files) != 1 {
		t.Fatalf("artifact://<id> 应展开为单虚拟文件：%+v err=%v", stArt, err)
	}
	artHits := GrepVirtualFiles(stArt, regexp.MustCompile("ARTIFACT_HIT"), nil, VirtualGrepOptions{Limit: 10})
	if len(artHits) != 1 || !strings.Contains(artHits[0], "artifact://"+artMeta.ID+":2:") {
		t.Fatalf("GrepVirtualFiles(artifact://) 异常：%v", artHits)
	}

	// 4. mcp:// 前缀过滤与 SplitGlobURI 拆分
	pOut, patOut, split := SplitGlobURI(r, "", "mcp://github/**/*.md")
	if !split || pOut != "mcp://github" || patOut != "**/*.md" {
		t.Fatalf("SplitGlobURI 异常：p=%q pat=%q split=%v", pOut, patOut, split)
	}
	stMCP, handled, err := r.ResolveSearchTarget(ctx, pOut, scope, false)
	if err != nil || !handled || !stMCP.Virtual || len(stMCP.Files) != 2 {
		t.Fatalf("mcp://github 前缀展开异常：%+v err=%v", stMCP, err)
	}
	matched, total := MatchVirtualGlob(stMCP, regexp.MustCompile(`^(?:.*/)?[^/]*\.md$`), patOut, 10)
	if total != 1 || len(matched) != 1 || matched[0] != "mcp://github/issues/1.md" {
		t.Fatalf("MatchVirtualGlob 异常：matched=%v total=%d", matched, total)
	}
}
