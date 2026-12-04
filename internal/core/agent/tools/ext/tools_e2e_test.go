package ext_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/mcp"
	mcptransport "plume/internal/core/agent/runtime/mcp/transport"
	"plume/internal/core/agent/runtime/websearch"
	"plume/internal/core/agent/tools/ext"
	"plume/internal/core/commands/memory"
	"plume/internal/core/commands/skills"
	"plume/internal/core/commands/symbols"
	"plume/internal/core/workspace/resources"
)

func TestSkillToolExposureDedupCompactionAndPathExpansion(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	wsDir := t.TempDir()
	claudeHome := filepath.Join(t.TempDir(), "empty-claude")
	homeDir := filepath.Join(t.TempDir(), "empty-home")
	pluginRoot := t.TempDir()

	bundle, err := ext.NewBundle(ext.BundleConfig{
		DataDir:    dataDir,
		ClaudeHome: claudeHome,
		HomeDir:    homeDir,
		PluginsFn: func() []skills.PluginBundle {
			return []skills.PluginBundle{{ID: "demo-plug", Label: "Demo", Root: pluginRoot}}
		},
	})
	if err != nil {
		t.Fatalf("NewBundle: %v", err)
	}
	defer func() { _ = bundle.Close(ctx) }()

	reg := agent.NewRegistry()
	ext.RegisterTools(reg, bundle)

	// 1. 无任何技能时：隐藏 skill 工具与系统提示词目录。
	if ext.ShouldExposeSkillTool(bundle, wsDir) {
		t.Fatalf("expected ShouldExposeSkillTool=false when no skills installed")
	}
	filteredDefs, _, _ := ext.FilterTurnTools(reg.Definitions(), reg.ToolMetas(), bundle, "s1", wsDir)
	for _, d := range filteredDefs {
		if d.Name == "skill" {
			t.Fatalf("skill tool should be hidden when no skills are available")
		}
	}
	turnCtx := ext.BuildTurnContext(bundle, "s1", wsDir)
	if turnCtx.ExposeSkillTool || strings.Contains(turnCtx.CombinedText, "<available_skills>") {
		t.Fatalf("expected skill catalogue hidden when no skills installed, got: %q", turnCtx.CombinedText)
	}

	// 2. 安装项目技能与插件技能后：自动暴露，展开 ${CLAUDE_SKILL_DIR} 与 ${CLAUDE_PLUGIN_ROOT}。
	skillMD := writeTestSkill(
		t,
		filepath.Join(pluginRoot, "skills"),
		"deploy-check",
		"Verify deployment manifests and environment bindings safely before rollout.",
		"SkillDir=${CLAUDE_SKILL_DIR}\nPluginRoot=${CLAUDE_PLUGIN_ROOT}",
	)
	skillDir := filepath.Dir(skillMD)

	if !ext.ShouldExposeSkillTool(bundle, wsDir) {
		t.Fatalf("expected ShouldExposeSkillTool=true after installing skill")
	}
	filteredDefs, _, _ = ext.FilterTurnTools(reg.Definitions(), reg.ToolMetas(), bundle, "s1", wsDir)
	foundSkill := false
	for _, d := range filteredDefs {
		if d.Name == "skill" {
			foundSkill = true
		}
	}
	if !foundSkill {
		t.Fatalf("expected skill tool exposed after installing skill")
	}

	tool, ok := reg.Lookup("skill")
	if !ok {
		t.Fatal("skill tool not registered")
	}
	tc := makeToolContext("s1", wsDir, dataDir, agent.PermissionAuto, false)

	// 首次加载：展开两个路径变量。
	out1 := tool.Execute(ctx, tc, json.RawMessage(`{"name":"deploy-check","args":"check staging"}`))
	if out1.IsError {
		t.Fatalf("skill execute failed: %s", out1.Content)
	}
	if !strings.Contains(out1.Content, "SkillDir="+skillDir) {
		t.Fatalf("expected ${CLAUDE_SKILL_DIR} expanded to %s, got: %s", skillDir, out1.Content)
	}
	if !strings.Contains(out1.Content, "PluginRoot="+pluginRoot) {
		t.Fatalf("expected ${CLAUDE_PLUGIN_ROOT} expanded to %s, got: %s", pluginRoot, out1.Content)
	}

	// 同会话二次调用：去重提示。
	out2 := tool.Execute(ctx, tc, json.RawMessage(`{"name":"deploy-check"}`))
	if out2.IsError || !strings.Contains(out2.Content, "already loaded") {
		t.Fatalf("expected duplicate skill notice, got: %+v", out2)
	}

	// 压缩事件后：允许重新加载完整正文。
	bundle.OnSessionCompacted("s1")
	out3 := tool.Execute(ctx, tc, json.RawMessage(`{"name":"deploy-check"}`))
	if out3.IsError || !strings.Contains(out3.Content, "PluginRoot="+pluginRoot) {
		t.Fatalf("expected full skill body reloaded after compaction, got: %+v", out3)
	}
}

func TestWebSearchAndWebFetchToolsE2E(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	wsDir := t.TempDir()

	// 本地模拟搜索后端（返回 10 条验证截断到 ≤8 条）与模拟网页抓取服务器（含同站 3 跳与超长页）。
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tavily":
			items := make([]map[string]any, 0, 10)
			for i := range 10 {
				items = append(items, map[string]any{
					"url":     fmt.Sprintf("https://example.com/doc/%d", i+1),
					"title":   fmt.Sprintf("Doc %d", i+1),
					"content": fmt.Sprintf("Snippet %d", i+1),
				})
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"results": items})
		case "/hop1":
			http.Redirect(w, r, "/hop2", http.StatusFound)
		case "/hop2":
			http.Redirect(w, r, "/hop3", http.StatusFound)
		case "/hop3":
			http.Redirect(w, r, "/final", http.StatusFound)
		case "/final":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte("<html><body><h1>Hello Web</h1><p>Content after 3 hops.</p></body></html>"))
		case "/too-many-hops":
			http.Redirect(w, r, "/hop1", http.StatusFound)
		case "/cross-site":
			http.Redirect(w, r, "https://evil.example.org/escape", http.StatusFound)
		case "/huge":
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = w.Write([]byte(strings.Repeat("LONG_WEB_PAYLOAD_LINE_1234567890\n", 1600)))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	bundle, err := ext.NewBundle(ext.BundleConfig{
		DataDir:         dataDir,
		WebSearchClient: srv.Client(),
		WebSearchEndpoints: map[string]string{
			websearch.ProviderTavily: srvURL + "/tavily",
		},
		WebFetchClient: srv.Client(),
	})
	if err != nil {
		t.Fatalf("NewBundle: %v", err)
	}
	defer func() { _ = bundle.Close(ctx) }()

	reg := agent.NewRegistry()
	ext.RegisterTools(reg, bundle)

	searchTool, ok := reg.Lookup("web_search")
	if !ok || !searchTool.ReadOnly() {
		t.Fatal("web_search tool missing or not ReadOnly")
	}
	fetchTool, ok := reg.Lookup("web_fetch")
	if !ok || !fetchTool.ReadOnly() {
		t.Fatal("web_fetch tool missing or not ReadOnly")
	}

	tc := makeToolContext("s-web", wsDir, dataDir, agent.PermissionAuto, false)

	// 1. 多把 Key 且未选定默认源时，明确报 SEARCH_PROVIDER_AMBIGUOUS。
	if _, err := bundle.WebSearchStore.SetKey(websearch.KeyTavily, "tvly-secret-111"); err != nil {
		t.Fatal(err)
	}
	if _, err := bundle.WebSearchStore.SetKey(websearch.KeyBrave, "brave-secret-222"); err != nil {
		t.Fatal(err)
	}
	ambOut := searchTool.Execute(ctx, tc, json.RawMessage(`{"pattern":"plume go"}`))
	if !ambOut.IsError || !strings.Contains(ambOut.Content, websearch.ErrCodeProviderAmbiguous) {
		t.Fatalf("expected SEARCH_PROVIDER_AMBIGUOUS, got: %+v", ambOut)
	}

	// 2. 选定 Tavily 后，使用 QueryAliases（pattern/search）正常搜索、上限 ≤8 条且附不可信标注。
	if _, err := bundle.WebSearchStore.SetProvider(websearch.ProviderTavily); err != nil {
		t.Fatal(err)
	}
	okOut := searchTool.Execute(ctx, tc, json.RawMessage(`{"search":"plume architecture"}`))
	if okOut.IsError {
		t.Fatalf("web_search failed: %s", okOut.Content)
	}
	if !strings.Contains(okOut.Content, websearch.UntrustedContentNotice) {
		t.Fatalf("missing untrusted notice in web_search output")
	}
	var det struct {
		Count int `json:"count"`
	}
	if err := json.Unmarshal(okOut.Details, &det); err != nil || det.Count != websearch.DefaultMaxResults {
		t.Fatalf("expected count=%d, got err=%v det=%+v", websearch.DefaultMaxResults, err, det)
	}

	// 3. web_fetch 同站 3 跳成功 + 不可信标注；超过 3 跳和跨站跳转拒收。
	hopOut := fetchTool.Execute(ctx, tc, json.RawMessage(fmt.Sprintf(`{"url":%q}`, srvURL+"/hop1")))
	if hopOut.IsError || !strings.Contains(hopOut.Content, "Hello Web") || !strings.Contains(hopOut.Content, websearch.UntrustedContentNotice) {
		t.Fatalf("expected 3-hop fetch success with untrusted notice, got: %+v", hopOut)
	}
	tooManyOut := fetchTool.Execute(ctx, tc, json.RawMessage(fmt.Sprintf(`{"url":%q}`, srvURL+"/too-many-hops")))
	if !tooManyOut.IsError || !strings.Contains(tooManyOut.Content, "Too many redirects") {
		t.Fatalf("expected >3 hops rejected, got: %+v", tooManyOut)
	}
	crossOut := fetchTool.Execute(ctx, tc, json.RawMessage(fmt.Sprintf(`{"url":%q}`, srvURL+"/cross-site")))
	if !crossOut.IsError || !strings.Contains(crossOut.Content, "Refused a redirect") {
		t.Fatalf("expected cross-site redirect refused, got: %+v", crossOut)
	}

	// 4. web_fetch 超长全文落盘 scratch 并返回 artifact:// 指针，可经 Router 读回。
	hugeOut := fetchTool.Execute(ctx, tc, json.RawMessage(fmt.Sprintf(`{"url":%q}`, srvURL+"/huge")))
	if hugeOut.IsError || !strings.Contains(hugeOut.Content, "artifact://") {
		t.Fatalf("expected huge web_fetch spilled to artifact://, got: %+v", hugeOut)
	}
	var fetchDet struct {
		Truncated bool                 `json:"truncated"`
		Spill     *websearch.SpillInfo `json:"spill"`
	}
	if err := json.Unmarshal(hugeOut.Details, &fetchDet); err != nil || !fetchDet.Truncated || fetchDet.Spill == nil {
		t.Fatalf("expected spill metadata, got err=%v det=%+v", err, fetchDet)
	}
	router := resources.NewRouter()
	if err := router.Register(resources.NewArtifactHandler(bundle.Scratch.Artifacts())); err != nil {
		t.Fatal(err)
	}
	spilledRes, err := router.Resolve(ctx, fetchDet.Spill.Address, resources.Scope{SessionID: "s-web"})
	if err != nil || !strings.Contains(spilledRes.Content, "LONG_WEB_PAYLOAD_LINE_1234567890") {
		t.Fatalf("resolve spilled artifact failed: err=%v len=%d", err, len(spilledRes.Content))
	}
}

func TestLearnToolVisibilityAndSymbolToolCapFallback(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	wsDir := t.TempDir()

	// 写入多语言源码验证 symbol 索引和截断提示回落 grep。
	if err := os.WriteFile(filepath.Join(wsDir, "main.go"), []byte(`package demo
func AlphaRouter() {}
func BetaHandler() {}
func GammaService() {}
func DeltaWorker() {}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "app.ts"), []byte(`export class OrderController {
  createOrder() {}
}
`), 0o644); err != nil {
		t.Fatal(err)
	}

	bundle, err := ext.NewBundle(ext.BundleConfig{
		DataDir:        dataDir,
		SymbolsOptions: symbols.IndexerOptions{MaxSymbols: 3}, // 人为设小上限验证触顶提示回落 grep
	})
	if err != nil {
		t.Fatalf("NewBundle: %v", err)
	}
	defer func() { _ = bundle.Close(ctx) }()

	reg := agent.NewRegistry()
	ext.RegisterTools(reg, bundle)
	tc := makeToolContext("s-learn-sym", wsDir, dataDir, agent.PermissionAuto, false)

	// 1. 项目记忆开启时暴露 learn，且自动脱敏密钥与本机路径。
	if !ext.ShouldExposeLearnTool(bundle, wsDir) {
		t.Fatal("expected learn tool exposed when project memory enabled")
	}
	learnTool, _ := reg.Lookup("learn")
	learnOut := learnTool.Execute(ctx, tc, json.RawMessage(fmt.Sprintf(`{"entry":"Run go test in %s without token sk-ant-api03-1234567890abcdef123456"}`, wsDir)))
	if learnOut.IsError || !strings.HasPrefix(learnOut.Summary, "学习 ") {
		t.Fatalf("learn execute unexpected: %+v", learnOut)
	}
	if strings.Contains(learnOut.Content, "sk-ant-api03-") {
		t.Fatalf("secret leaked in learn output: %s", learnOut.Content)
	}

	// 2. 关闭项目记忆时隐藏 learn 工具，且强行调用报错。
	if err := bundle.Memory.SaveSettings(memory.Settings{UserEnabled: true, ProjectEnabled: false}); err != nil {
		t.Fatal(err)
	}
	if ext.ShouldExposeLearnTool(bundle, wsDir) {
		t.Fatal("expected learn tool hidden when project memory disabled")
	}
	defs, _, _ := ext.FilterTurnTools(reg.Definitions(), reg.ToolMetas(), bundle, "s-learn-sym", wsDir)
	for _, d := range defs {
		if d.Name == "learn" {
			t.Fatal("learn tool should be filtered out when project memory disabled")
		}
	}
	disabledOut := learnTool.Execute(ctx, tc, json.RawMessage(`{"entry":"another note"}`))
	if !disabledOut.IsError {
		t.Fatalf("expected error executing learn while project memory disabled, got: %+v", disabledOut)
	}

	// 3. symbol 工具只读检索 + 触顶提示回落 grep。
	symTool, ok := reg.Lookup("symbol")
	if !ok || !symTool.ReadOnly() {
		t.Fatal("symbol tool missing or not ReadOnly")
	}
	symOut := symTool.Execute(ctx, tc, json.RawMessage(`{"query":"Alpha"}`))
	if symOut.IsError || !strings.Contains(symOut.Content, "AlphaRouter") {
		t.Fatalf("expected symbol hit AlphaRouter, got: %+v", symOut)
	}
	if !strings.Contains(symOut.Content, "grep") {
		t.Fatalf("expected fallback to grep hint when symbol index truncated, got: %s", symOut.Content)
	}
}

func TestRegisterResourcesSkillAndMCPReadOnly(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	wsDir := t.TempDir()
	claudeHome := filepath.Join(t.TempDir(), "empty-claude")
	homeDir := filepath.Join(t.TempDir(), "empty-home")

	skillMD := writeTestSkill(
		t,
		filepath.Join(wsDir, ".plume", "skills"),
		"audit-sql",
		"Audit SQL queries for index usage and potential lock contention before release.",
		"Use reference at ${CLAUDE_SKILL_DIR}/references/rules.md",
	)
	refDir := filepath.Join(filepath.Dir(skillMD), "references")
	if err := os.MkdirAll(refDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(refDir, "rules.md"), []byte("Always parameterize queries."), 0o644); err != nil {
		t.Fatal(err)
	}

	docText := "hello from mcp resource"
	tr := &memMCPTransport{
		resources: []mcptransport.ResourceListing{{
			URI:         "docs://readme",
			Name:        "Readme",
			Description: "Project readme",
			MimeType:    "text/markdown",
		}},
		resData: map[string][]mcptransport.ResourceContent{
			"docs://readme": {{URI: "docs://readme", MimeType: "text/markdown", Text: &docText}},
		},
	}

	bundle, err := ext.NewBundle(ext.BundleConfig{
		DataDir:             dataDir,
		ClaudeHome:          claudeHome,
		HomeDir:             homeDir,
		MCPEnvProvider:      os.Environ,
		MCPTransportFactory: makeMCPFactory(map[string]*memMCPTransport{"srv1": tr}),
	})
	if err != nil {
		t.Fatalf("NewBundle: %v", err)
	}
	defer func() { _ = bundle.Close(ctx) }()

	bundle.MCP.Sync([]mcp.ServerConfig{{ID: "srv1", Name: "DocsSrv", Enabled: true, Transport: mcp.TransportStdio, Command: "mock"}}, false)
	waitUntil(t, 3*1e9, "mcp server connected", func() bool {
		return bundle.MCP.Status(mcp.ServerConfig{ID: "srv1", Enabled: true}).State == mcp.StateConnected
	})

	router := resources.NewRouter()
	if err := ext.RegisterResources(router, bundle, wsDir, nil); err != nil {
		t.Fatalf("RegisterResources: %v", err)
	}

	// skill:// 列举、正文、子文件与只读防写。
	skillList, err := router.Resolve(ctx, "skill://", resources.Scope{SessionID: "s1"})
	if err != nil || !strings.Contains(skillList.Content, "skill://audit-sql") {
		t.Fatalf("skill:// list unexpected: err=%v content=%s", err, skillList.Content)
	}
	skillRef, err := router.Resolve(ctx, "skill://audit-sql/references/rules.md", resources.Scope{SessionID: "s1"})
	if err != nil || !strings.Contains(skillRef.Content, "Always parameterize queries.") {
		t.Fatalf("skill:// subfile read unexpected: err=%v content=%s", err, skillRef.Content)
	}
	if err := router.Write(ctx, "skill://audit-sql/references/rules.md", "hack", resources.Scope{SessionID: "s1"}); err == nil {
		t.Fatal("expected writing to skill:// denied as read-only")
	}

	// mcp:// 列举、读取与只读防写。
	mcpList, err := router.Resolve(ctx, "mcp://", resources.Scope{SessionID: "s1"})
	if err != nil || !strings.Contains(mcpList.Content, "mcp://DocsSrv/docs://readme") {
		t.Fatalf("mcp:// list unexpected: err=%v content=%s", err, mcpList.Content)
	}
	mcpDoc, err := router.Resolve(ctx, "mcp://DocsSrv/docs://readme", resources.Scope{SessionID: "s1"})
	if err != nil || mcpDoc.Content != docText {
		t.Fatalf("mcp:// resolve unexpected: err=%v content=%q", err, mcpDoc.Content)
	}
	if err := router.Write(ctx, "mcp://DocsSrv/docs://readme", "hack", resources.Scope{SessionID: "s1"}); err == nil {
		t.Fatal("expected writing to mcp:// denied as read-only")
	}
}
