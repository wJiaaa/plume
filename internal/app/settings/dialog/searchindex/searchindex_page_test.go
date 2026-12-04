// searchindex_page_test.go 无头测试网页搜索页与索引库/LSP 概览页：
// 6 大搜索源卡片、再次点击取消选源回到自动模式、多 Key 自动模式歧义 Banner、Vault 加密保存与显式清除、FocusBind 真失焦；
// 工作区符号统计、40,000 截断告警、重建索引、试搜 <2 字符拦截与 ≥2 字符查询跳转回调、5 语言 LSP 探测状态。
package searchindex

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	corelsp "plume/internal/core/agent/runtime/lsp"
	"plume/internal/core/agent/runtime/websearch"
	"plume/internal/core/commands/symbols"
	"plume/internal/infra/storage/vault"
	"plume/internal/ui/tokens/theme"
)

func TestWebSearchSixProvidersToggleAutoAmbiguousBannerVaultKeyAndFocusBind(t *testing.T) {
	dir := t.TempDir()
	v := vault.New(dir)
	store, err := websearch.NewSettingsStore(websearch.DefaultSettingsPath(dir), v)
	if err != nil {
		t.Fatalf("创建 websearch.SettingsStore 失败：%v", err)
	}

	st := WebSearchStateFor(nil)
	host := WebSearchHost{
		Store:   store,
		Reduced: true,
	}
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true

	tavilyFocused := false
	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		BuildWebSearchPage(c, p, st, host)
		BuildWebSearchOverlays(c, p, st, host)
		tavilyFocused = st.KeyHandles[websearch.KeyTavily].Focused(c)
	}, 900, 1100)

	tester.Frame()

	// 1. 验证精确 6 大搜索源全部渲染。
	for _, id := range websearch.ProviderIDs {
		if _, ok := tester.Find(id); !ok {
			t.Fatalf("网页搜索页缺少搜索源 %q，texts=%v", id, tester.Texts())
		}
	}

	// 2. 输入并保存 Tavily 与 Brave 两把 Key -> 磁盘必须加密存储（不含明文）且自动模式出现多 Key 歧义 Banner。
	st.FocusField = "key-tavily"
	tester.Frame()
	if !tavilyFocused {
		t.Fatal("设置 FocusField=key-tavily 后 Tavily 输入框应聚焦")
	}
	// 验证 FocusBind 按 Esc 真失焦。
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if st.FocusField != "" || tavilyFocused {
		t.Fatalf("密钥输入框按 Esc 应真失焦：focus=%q focused=%v", st.FocusField, tavilyFocused)
	}

	st.DraftKeys[websearch.KeyTavily] = "tvly-secret-123456"
	tester.Frame()
	if err := tester.Click("保存 Tavily 密钥"); err != nil {
		t.Fatalf("点击保存 Tavily 密钥失败：%v", err)
	}
	tester.Frame()

	st.DraftKeys[websearch.KeyBrave] = "brv-secret-654321"
	tester.Frame()
	if err := tester.Click("保存 Brave Search 密钥"); err != nil {
		t.Fatalf("点击保存 Brave Search 密钥失败：%v", err)
	}
	tester.Frame()

	// 磁盘 search.json 绝不含明文密钥。
	rawDisk, err := os.ReadFile(store.Path())
	if err != nil {
		t.Fatalf("读取 search.json 失败：%v", err)
	}
	if strings.Contains(string(rawDisk), "tvly-secret-123456") || strings.Contains(string(rawDisk), "brv-secret-654321") {
		t.Fatalf("search.json 严禁包含明文 API Key：%s", string(rawDisk))
	}

	// 自动模式下配置 2 把 Key 必须高亮多 Key 歧义 Banner。
	if _, ok := tester.Find("自动模式下已配置多把 API Key（SEARCH_PROVIDER_AMBIGUOUS）"); !ok {
		t.Fatalf("多 Key 自动模式应显示歧义提醒 Banner，texts=%v", tester.Texts())
	}

	// 3. 点击 Tavily 卡片设为默认源 -> 歧义 Banner 消失。
	if err := tester.Click("Tavily"); err != nil {
		t.Fatalf("点击 Tavily 设为默认失败：%v", err)
	}
	tester.Frame()
	if st.View.Provider != websearch.ProviderTavily {
		t.Fatalf("点击后默认源应为 tavily，got=%q", st.View.Provider)
	}
	if _, ok := tester.Find("自动模式下已配置多把 API Key（SEARCH_PROVIDER_AMBIGUOUS）"); ok {
		t.Fatal("显式选定默认源后多 Key 歧义提醒应消失")
	}

	// 4. 再次点击已选中的 Tavily -> 调用 ToggleProvider 取消选择回到自动模式 -> 歧义 Banner 恢复。
	if err := tester.Click("Tavily"); err != nil {
		t.Fatalf("再次点击 Tavily 取消选源失败：%v", err)
	}
	tester.Frame()
	if st.View.Provider != "" {
		t.Fatalf("再次点击已选源应回到自动模式（空串），got=%q", st.View.Provider)
	}
	if _, ok := tester.Find("自动模式下已配置多把 API Key（SEARCH_PROVIDER_AMBIGUOUS）"); !ok {
		t.Fatalf("取消选源回到自动模式后应重新显示歧义提醒 Banner，texts=%v", tester.Texts())
	}

	// 5. 点击显式清除按钮 -> 弹出二次确认弹窗（先取消不删，再次点击并确认清除）-> 仅剩 1 把 Key，歧义 Banner 消失。
	if err := tester.Click("清除 Brave Search 密钥"); err != nil {
		t.Fatalf("点击清除 Brave Search 密钥失败：%v", err)
	}
	tester.Frame()
	if st.ConfirmClearKey != websearch.KeyBrave || !st.View.Keys[websearch.KeyBrave] {
		t.Fatalf("点击清除密钥应先弹出二次确认而非直接删除：confirm=%q hasKey=%v", st.ConfirmClearKey, st.View.Keys[websearch.KeyBrave])
	}
	if err := tester.Click("取消"); err != nil {
		t.Fatalf("点击取消清除弹窗失败：%v", err)
	}
	tester.Frame()
	if st.ConfirmClearKey != "" || !st.View.Keys[websearch.KeyBrave] {
		t.Fatalf("取消后应保留 Brave Search 密钥：confirm=%q hasKey=%v", st.ConfirmClearKey, st.View.Keys[websearch.KeyBrave])
	}

	if err := tester.Click("清除 Brave Search 密钥"); err != nil {
		t.Fatalf("再次点击清除 Brave Search 密钥失败：%v", err)
	}
	tester.Frame()
	if err := tester.Click("清除"); err != nil {
		t.Fatalf("点击确认清除弹窗按钮失败：%v", err)
	}
	tester.Frame()
	if st.View.Keys[websearch.KeyBrave] {
		t.Fatal("二次确认清除后 Brave Search Key 状态应为 false")
	}
	if _, ok := tester.Find("自动模式下已配置多把 API Key（SEARCH_PROVIDER_AMBIGUOUS）"); ok {
		t.Fatal("清除后仅剩 1 把 Key 时不应再显示歧义提醒")
	}
}

func TestIndexPageStatsTruncatedTrySearchMinTwoCharsOpenLineAndLSPProbe(t *testing.T) {
	ws := t.TempDir()
	goFile := filepath.Join(ws, "handler.go")
	src := "package demo\n\ntype HandleConfig struct{}\n\nfunc HandleRequest() {}\nfunc HelperAlpha() {}\n"
	if err := os.WriteFile(goFile, []byte(src), 0o600); err != nil {
		t.Fatalf("写入测试源码失败：%v", err)
	}

	indexer := symbols.NewIndexer(symbols.IndexerOptions{})
	queryCalls := 0
	var openedPath string
	var openedLine int

	st := IndexStateFor(nil)
	host := IndexHost{
		Indexer:       indexer,
		WorkspaceRoot: ws,
		Reduced:       true,
		QuerySymbols: func(ctx context.Context, workspaceRoot string, opts symbols.QueryOptions) (symbols.SearchResult, error) {
			queryCalls++
			return symbols.QueryWorkspace(ctx, indexer, workspaceRoot, opts)
		},
		OnOpenFileAtLine: func(filePath string, line int) {
			openedPath = filePath
			openedLine = line
		},
		LSPLookPath: func(_ string, lang corelsp.Language, cand corelsp.ServerCandidate, _ []string) (string, bool) {
			if lang == corelsp.LangGo && cand.Name == "gopls" {
				return "/usr/local/bin/gopls", true
			}
			return "", false
		},
		LSPEnvFunc: func() []string { return nil },
	}

	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	searchFocused := false
	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		BuildIndexPage(c, p, st, host)
		BuildIndexOverlays(c, p, st, host)
		searchFocused = st.SearchHandle.Focused(c)
	}, 920, 1180)

	tester.Frame()

	// 1. 点击「重建索引」构建索引并验证统计与语言分布。
	if err := tester.Click("重建索引"); err != nil {
		t.Fatalf("点击重建索引失败：%v", err)
	}
	tester.Frame()
	if !st.HasStats || st.Stats.FileCount != 1 || st.Stats.SymbolCount < 3 {
		t.Fatalf("重建索引统计异常：has=%v stats=%+v", st.HasStats, st.Stats)
	}
	if _, ok := tester.Find("go: 3"); !ok {
		t.Fatalf("语言分布应显示 go: 3，texts=%v", tester.Texts())
	}

	// 2. 试搜输入框 FocusBind 按 Esc 真失焦。
	st.FocusField = "index-query"
	tester.Frame()
	if !searchFocused {
		t.Fatal("设置 FocusField=index-query 后试搜框应获焦")
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if st.FocusField != "" || searchFocused {
		t.Fatalf("试搜框按 Esc 应真失焦：focus=%q focused=%v", st.FocusField, searchFocused)
	}

	// 3. 试搜 < 2 字符（"H"）：严格拦截，展示「请输入至少 2 个字符」，绝不触发 QuerySymbols！
	st.Query = "H"
	tester.Frame()
	if err := tester.Click("试搜"); err != nil {
		t.Fatalf("点击试搜失败：%v", err)
	}
	tester.Frame()
	if queryCalls != 0 {
		t.Fatalf("查询不足 2 个字符严禁触发 QuerySymbols，got calls=%d", queryCalls)
	}
	if _, ok := tester.Find("请输入至少 2 个字符"); !ok {
		t.Fatalf("不足 2 字符应提示「请输入至少 2 个字符」，texts=%v", tester.Texts())
	}

	// 4. 试搜 ≥ 2 字符（"Handle"）：触发查询并渲染结果，点击结果行触发 OnOpenFileAtLine。
	st.Query = "Handle"
	tester.Frame()
	if err := tester.Click("试搜"); err != nil {
		t.Fatalf("点击试搜（>=2 字符）失败：%v", err)
	}
	tester.Frame()
	if queryCalls != 1 {
		t.Fatalf("查询 >= 2 字符应触发 1 次 QuerySymbols，got=%d", queryCalls)
	}
	if _, ok := tester.Find("handler.go:5"); !ok {
		t.Fatalf("试搜结果应包含 handler.go:5，texts=%v", tester.Texts())
	}
	if err := tester.Click("HandleRequest handler.go:5"); err != nil {
		t.Fatalf("点击试搜结果行失败：%v", err)
	}
	if openedLine != 5 || !strings.HasSuffix(filepath.ToSlash(openedPath), "handler.go") {
		t.Fatalf("点击结果行回调路径/行号异常：path=%q line=%d", openedPath, openedLine)
	}

	// 5. 验证 LSP 探测卡片展示 Go 已检测到路径与缺失语言安装指引。
	if _, ok := tester.Find("/usr/local/bin/gopls"); !ok {
		t.Fatalf("LSP 卡片应展示 gopls 可执行路径，texts=%v", tester.Texts())
	}
	if _, ok := tester.Find("TypeScript / JavaScript"); !ok {
		t.Fatalf("LSP 卡片应展示 TypeScript / JavaScript 探测项，texts=%v", tester.Texts())
	}

	// 6. 验证 40,000 符号上限截断告警渲染。
	st.Stats.Truncated = true
	tester.Frame()
	if _, ok := tester.Find("已达 40,000 符号索引上限（已截断）"); !ok {
		t.Fatalf("Truncated=true 时应展示 40,000 符号截断告警，texts=%v", tester.Texts())
	}
}

func TestIndexPageAsyncRebuildSearchGenerationCancelAndLSPProbe(t *testing.T) {
	ws := t.TempDir()
	uiQueue := make(chan func(), 32)
	drainOne := func() {
		select {
		case fn := <-uiQueue:
			fn()
		case <-time.After(3 * time.Second):
			t.Fatal("等待异步 UI 回调超时")
		}
	}

	rebuildStarted := make(chan struct{}, 1)
	rebuildRelease := make(chan struct{})
	lspRelease := make(chan struct{})

	firstQueryStarted := make(chan struct{}, 1)
	firstQueryCanceled := make(chan struct{}, 1)
	secondQueryDone := make(chan struct{}, 1)

	st := IndexStateFor(nil)
	host := IndexHost{
		WorkspaceRoot: ws,
		Reduced:       true,
		Update: func(fn func()) {
			uiQueue <- fn
		},
		OnRebuildIndex: func(ctx context.Context, root string) (symbols.IndexStats, error) {
			rebuildStarted <- struct{}{}
			select {
			case <-rebuildRelease:
			case <-ctx.Done():
				return symbols.IndexStats{}, ctx.Err()
			}
			return symbols.IndexStats{
				WorkspaceRoot: root,
				FileCount:     4,
				SymbolCount:   19,
				ByLanguage:    map[string]int{"go": 19},
			}, nil
		},
		QuerySymbols: func(ctx context.Context, root string, opts symbols.QueryOptions) (symbols.SearchResult, error) {
			if opts.Query == "OldSlow" {
				firstQueryStarted <- struct{}{}
				<-ctx.Done()
				firstQueryCanceled <- struct{}{}
				return symbols.SearchResult{}, ctx.Err()
			}
			defer func() { secondQueryDone <- struct{}{} }()
			return symbols.SearchResult{
				TotalMatches: 1,
				Hits: []symbols.SearchHit{
					{Symbol: symbols.Symbol{Name: "FreshSymbol", Kind: symbols.KindFunc, Language: "go", File: "fresh.go", Line: 12}},
				},
			}, nil
		},
		ProbeLSP: func(workspaceRoot string) []LSPProbeStatus {
			<-lspRelease
			return []LSPProbeStatus{
				{Language: corelsp.LangGo, DisplayName: "Go", Found: true, ServerName: "gopls", BinaryPath: "/opt/bin/gopls"},
			}
		},
	}

	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		BuildIndexPage(c, p, st, host)
	}, 920, 1080)

	// 1. 首帧异步触发 LSP 探测，绝不阻塞 UI 主线程。
	tester.Frame()
	if !st.LSPProbing {
		t.Fatal("配置 Host.Update 后 LSP 探测应以异步后台任务执行")
	}
	close(lspRelease)
	drainOne()
	tester.Frame()
	if st.LSPProbing || len(st.LSPStatuses) != 1 || st.LSPStatuses[0].BinaryPath != "/opt/bin/gopls" {
		t.Fatalf("异步 LSP 探测完成后应更新状态：probing=%v statuses=%+v", st.LSPProbing, st.LSPStatuses)
	}

	// 2. 点击「重建索引」立即进入 Rebuilding=true 且按钮显示「正在重建…」，不卡主线程。
	if err := tester.Click("重建索引"); err != nil {
		t.Fatalf("点击重建索引失败：%v", err)
	}
	<-rebuildStarted
	tester.Frame()
	if !st.Rebuilding {
		t.Fatal("异步重建期间 st.Rebuilding 应保持 true")
	}
	if _, ok := tester.Find("正在重建…"); !ok {
		t.Fatalf("异步重建期间按钮应显示「正在重建…」，texts=%v", tester.Texts())
	}
	close(rebuildRelease)
	drainOne()
	tester.Frame()
	if st.Rebuilding || !st.HasStats || st.Stats.SymbolCount != 19 {
		t.Fatalf("异步重建回主线程后应更新统计并结束 Rebuilding：rebuilding=%v stats=%+v", st.Rebuilding, st.Stats)
	}

	// 3. 试搜代际取消：发起慢搜索 OldSlow，再发起 FreshSymbol，旧查询 ctx 必须立即取消且结果以 FreshSymbol 为准。
	st.Query = "OldSlow"
	if err := RunInteractiveSearch(st, host, ws); err != nil {
		t.Fatalf("发起第 1 次异步试搜失败：%v", err)
	}
	<-firstQueryStarted
	st.Query = "FreshSymbol"
	if err := RunInteractiveSearch(st, host, ws); err != nil {
		t.Fatalf("发起第 2 次异步试搜失败：%v", err)
	}
	select {
	case <-firstQueryCanceled:
	case <-time.After(2 * time.Second):
		t.Fatal("新一代搜索发起后，上一代在途搜索 ctx 必须被取消")
	}
	<-secondQueryDone
	drainOne()
	tester.Frame()
	if st.Searching || !st.HasResult || st.LastQuery != "FreshSymbol" || len(st.Result.Hits) != 1 || st.Result.Hits[0].Symbol.Name != "FreshSymbol" {
		t.Fatalf("异步试搜结果异常：searching=%v last=%q res=%+v", st.Searching, st.LastQuery, st.Result)
	}
}
