package symbols

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock(t time.Time) *fakeClock { return &fakeClock{now: t} }

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func writeSrc(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestIndexerGitignoreLargeFileBinaryAndCacheTTL(t *testing.T) {
	ws := t.TempDir()
	// 根目录 .gitignore：忽略 gen/ 和 *.gen.go，但反选 !important.gen.go。
	writeSrc(t, filepath.Join(ws, ".gitignore"), []byte("# comment\ngen/\n*.gen.go\n!important.gen.go\n"))
	writeSrc(t, filepath.Join(ws, "src", "config.go"), []byte("package src\nfunc parseConfig() {}\nfunc parseCookie() {}\n"))
	writeSrc(t, filepath.Join(ws, "important.gen.go"), []byte("package main\nfunc KeptByNegation() {}\n"))
	writeSrc(t, filepath.Join(ws, "ignored.gen.go"), []byte("package main\nfunc IgnoredGen() {}\n"))
	writeSrc(t, filepath.Join(ws, "gen", "auto.go"), []byte("package gen\nfunc IgnoredDirFunc() {}\n"))
	// 默认忽略目录。
	writeSrc(t, filepath.Join(ws, "node_modules", "pkg", "index.ts"), []byte("export function IgnoredNodeMod() {}\n"))
	writeSrc(t, filepath.Join(ws, "vendor", "dep", "dep.go"), []byte("package dep\nfunc IgnoredVendor() {}\n"))
	writeSrc(t, filepath.Join(ws, "dist", "bundle.js"), []byte("function IgnoredDist() {}\n"))
	// > 800KB 文件必须跳过。
	oversized := "package big\nfunc TooBigFunc() {}\n" + strings.Repeat("// pad\n", int(MaxFileBytes/7)+100)
	writeSrc(t, filepath.Join(ws, "big.go"), []byte(oversized))
	// 二进制文件（含 NUL 字节）必须跳过。
	writeSrc(t, filepath.Join(ws, "bin.go"), []byte("package bin\n\x00\x01\x02func BinaryFunc() {}\n"))

	clk := newFakeClock(time.Date(2026, 7, 1, 9, 0, 0, 0, time.UTC))
	ix := NewIndexer(IndexerOptions{Clock: clk.Now})
	ctx := context.Background()

	idx, err := ix.GetOrBuild(ctx, ws)
	if err != nil {
		t.Fatalf("GetOrBuild failed: %v", err)
	}
	if idx.Stats.CacheHit {
		t.Fatalf("first build should not be a cache hit")
	}
	if idx.Stats.SkippedLarge != 1 || idx.Stats.SkippedBinary != 1 {
		t.Fatalf("expected SkippedLarge=1 SkippedBinary=1, got %+v", idx.Stats)
	}
	if idx.Stats.FileCount != 2 || idx.Stats.ByLanguage["go"] != 3 {
		t.Fatalf("unexpected file/lang stats: %+v", idx.Stats)
	}

	names := map[string]bool{}
	for _, s := range idx.Symbols {
		names[s.Name] = true
	}
	for _, want := range []string{"parseConfig", "parseCookie", "KeptByNegation"} {
		if !names[want] {
			t.Fatalf("missing expected symbol %q in %v", want, names)
		}
	}
	for _, forbid := range []string{"IgnoredGen", "IgnoredDirFunc", "IgnoredNodeMod", "IgnoredVendor", "IgnoredDist", "TooBigFunc", "BinaryFunc"} {
		if names[forbid] {
			t.Fatalf("ignored/oversized/binary symbol %q leaked into index", forbid)
		}
	}

	// 新建文件后在 9m59s 内仍命中 10 分钟缓存。
	writeSrc(t, filepath.Join(ws, "src", "added.ts"), []byte("export function FreshSymbol() {}\n"))
	clk.Advance(9*time.Minute + 59*time.Second)
	cached, err := ix.GetOrBuild(ctx, ws)
	if err != nil || !cached.Stats.CacheHit || cached.Stats.SymbolCount != 3 {
		t.Fatalf("expected 10m cache hit before TTL expiry: stats=%+v err=%v", cached.Stats, err)
	}

	// 满 10 分钟自动过期并重建，拾取新文件。
	clk.Advance(1 * time.Second)
	rebuilt, err := ix.GetOrBuild(ctx, ws)
	if err != nil || rebuilt.Stats.CacheHit || rebuilt.Stats.SymbolCount != 4 || rebuilt.Stats.ByLanguage["typescript"] != 1 {
		t.Fatalf("expected rebuild after 10m TTL: stats=%+v err=%v", rebuilt.Stats, err)
	}

	// 手动触发强制 Rebuild 在未过期时立即生效。
	writeSrc(t, filepath.Join(ws, "src", "extra.py"), []byte("def py_helper():\n    pass\n"))
	forced, err := ix.Rebuild(ctx, ws)
	if err != nil || forced.Stats.CacheHit || forced.Stats.SymbolCount != 5 || forced.Stats.ByLanguage["python"] != 1 {
		t.Fatalf("expected forced Rebuild to capture new python symbol: stats=%+v err=%v", forced.Stats, err)
	}
	if st, ok := ix.Stats(ws); !ok || st.SymbolCount != 5 || st.FileCount != 4 {
		t.Fatalf("unexpected Stats snapshot: ok=%v stats=%+v", ok, st)
	}
}

func TestIndexerHardCapAt40000Symbols(t *testing.T) {
	ws := t.TempDir()
	// 构造 41,000 个 Go 函数定义分散在多个合法大小的源文件（每文件 < 800KB），验证 40,000 硬上限。
	const files = 41
	const perFile = 1000
	for f := 0; f < files; f++ {
		var b strings.Builder
		b.WriteString("package captest\n")
		for i := 0; i < perFile; i++ {
			fmt.Fprintf(&b, "func Fn_%02d_%04d() {}\n", f, i)
		}
		writeSrc(t, filepath.Join(ws, fmt.Sprintf("f_%02d.go", f)), []byte(b.String()))
	}

	ix := NewIndexer(IndexerOptions{})
	idx, err := ix.GetOrBuild(context.Background(), ws)
	if err != nil {
		t.Fatalf("GetOrBuild cap test failed: %v", err)
	}
	if idx.Stats.SymbolCount != MaxSymbols || !idx.Stats.Truncated {
		t.Fatalf("expected hard cap at %d with Truncated=true, got count=%d truncated=%v", MaxSymbols, idx.Stats.SymbolCount, idx.Stats.Truncated)
	}

	toolRes := ExecuteTool(context.Background(), ix, ws, QueryOptions{Query: "Fn_00_0001"})
	if toolRes.IsError || !strings.Contains(toolRes.Output, "40000") || !strings.Contains(toolRes.Output, "grep") {
		t.Fatalf("expected tool result to warn about 40000 cap and grep fallback: %+v", toolRes)
	}
}

func TestQueryInteractiveMinCharsRankingFiltersAndConcurrency(t *testing.T) {
	ws := t.TempDir()
	writeSrc(t, filepath.Join(ws, "a.go"), []byte(`package a
func parseConfig() {}
func parseConfigStrict() {}
type ConfigParser struct{}
func (ConfigParser) parse() {}
const PARSE_MODE = 1
`))
	writeSrc(t, filepath.Join(ws, "b.ts"), []byte(`export function parseConfig() {}
export class UserStore {}
`))

	ix := NewIndexer(IndexerOptions{})
	ctx := context.Background()

	// UI 试搜（Interactive=true）要求查询 ≥ 2 个字符。
	for _, shortQ := range []string{"", " ", "p", "中"} {
		if _, err := QueryWorkspace(ctx, ix, ws, QueryOptions{Query: shortQ, Interactive: true}); !errors.Is(err, ErrQueryTooShort) {
			t.Fatalf("Interactive query %q should return ErrQueryTooShort, got %v", shortQ, err)
		}
	}

	// 2 字符起允许试搜，并按驼峰缩写匹配 parseConfig（rank 优于普通子串）。
	res, err := QueryWorkspace(ctx, ix, ws, QueryOptions{Query: "pC", Interactive: true})
	if err != nil {
		t.Fatalf("Interactive 2-char query failed: %v", err)
	}
	if len(res.Hits) == 0 || res.Hits[0].Symbol.Name != "parseConfig" {
		t.Fatalf("expected parseConfig ranked first for pC, got %+v", res.Hits)
	}

	// 精确 + 语言别名 + 类型别名过滤。
	filtered, err := QueryWorkspace(ctx, ix, ws, QueryOptions{
		Query:    "parseConfig",
		Exact:    true,
		Language: "ts",
		Kind:     "function",
	})
	if err != nil || len(filtered.Hits) != 1 || filtered.Hits[0].Symbol.File != "b.ts" {
		t.Fatalf("expected single exact TS function match, got %+v err=%v", filtered, err)
	}

	// ExecuteTool 转录摘要验证。
	toolOut := ExecuteTool(ctx, ix, ws, QueryOptions{Query: "UserStore"})
	if toolOut.IsError || toolOut.Summary != "查找符号 UserStore" || !strings.Contains(toolOut.Output, "b.ts:2 [typescript/class] UserStore") {
		t.Fatalf("unexpected ExecuteTool output: %+v", toolOut)
	}

	// 并发调用 GetOrBuild 与 QueryWorkspace 无数据竞态。
	ix.Invalidate(ws)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := QueryWorkspace(ctx, ix, ws, QueryOptions{Query: "parse", Language: "go"}); err != nil {
				t.Errorf("concurrent query failed: %v", err)
			}
		}()
	}
	wg.Wait()
}
