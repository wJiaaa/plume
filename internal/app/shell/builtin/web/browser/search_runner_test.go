package browser

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/agent/runtime/websearch"
	domain "plume/internal/plugin/builtin/web/browser"
)

func TestMain(m *testing.M) {
	if os.Getenv("PLUME_LIVE_WEB_VERIFY") != "1" {
		os.Exit(m.Run())
	}
	os.Exit(runLiveMainThreadVerify())
}

func TestSearchRunnerPoliciesAndURLBuilding(t *testing.T) {
	// 1. 默认 Bing 常规搜索与新闻搜索 URL。
	def := domain.DefaultSettings()
	if u := buildAgentSearchURL(def, "北京今天天气", websearch.TopicGeneral); !strings.HasPrefix(u, "https://www.bing.com/search?q=") {
		t.Fatalf("unexpected bing general search URL: %q", u)
	}
	if u := buildAgentSearchURL(def, "AI math news", websearch.TopicNews); !strings.HasPrefix(u, "https://www.bing.com/news/search?q=") {
		t.Fatalf("unexpected bing news search URL: %q", u)
	}

	// 2. 后台搜索槽导航守卫：放行必应国际/中文镜像，严禁非 http(s)、私网回环与任意第三方跳转。
	bingPol := &slotNavPolicy{allowAnyPublic: false, engineID: "bing", origin: "https://www.bing.com"}
	for _, okURL := range []string{
		"about:blank",
		"https://www.bing.com/search?q=test",
		"https://cn.bing.com/search?q=test",
		"https://www.bing.com/news/search?q=ai",
	} {
		if !allowSearchSlotNavigation(bingPol, okURL) {
			t.Errorf("expected Bing search slot to allow %q", okURL)
		}
	}
	for _, badURL := range []string{
		"file:///etc/passwd",
		"javascript:alert(1)",
		"http://127.0.0.1:8080/admin",
		"http://169.254.169.254/latest/meta-data/",
		"http://10.0.0.1/",
		"https://evil.example.com/phish",
	} {
		if allowSearchSlotNavigation(bingPol, badURL) {
			t.Errorf("expected Bing search slot to block %q", badURL)
		}
	}

	// 3. 网页渲染兜底槽：放行公网 https，严禁私网与非 http(s)。
	pubPol := &slotNavPolicy{allowAnyPublic: true}
	if !allowSearchSlotNavigation(pubPol, "https://arxiv.org/list/math.HO/recent") {
		t.Fatal("expected public article renderer to allow https://arxiv.org")
	}
	for _, bad := range []string{"http://localhost:3000", "http://127.0.0.1/secret", "http://192.168.1.1/", "file:///tmp/a.html"} {
		if allowSearchSlotNavigation(pubPol, bad) {
			t.Fatalf("expected public article renderer to block %q", bad)
		}
	}

	// 4. 嵌入脚本包含 SERP 与 Article 提取入口。
	script := SearchPreloadScript()
	if !strings.Contains(script, "__plumeExtractSERP") || !strings.Contains(script, "__plumeExtractArticle") {
		t.Fatal("SearchPreloadScript missing SERP or article extractor hooks")
	}
}

// runLiveMainThreadVerify 在主线程启动真实隐藏 MyGo 窗口验证 WKWebView 必应搜索、天气卡片、新闻与 TUN web_fetch。
func runLiveMainThreadVerify() int {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()

	// 1. 实测 web_fetch 在本机 TUN Fake-IP 环境下放行公网域名，同时严格拒绝本机/字面 Fake-IP。
	fetcher := websearch.NewFetcher(websearch.FetcherConfig{BlockPrivateNetworks: true})
	for _, pubURL := range []string{
		"https://arxiv.org/list/math.HO/recent",
		"https://news.google.com/rss/search?q=AI+mathematics&hl=en-US&gl=US&ceid=US:en",
		"https://api.open-meteo.com/v1/forecast?latitude=39.9042&longitude=116.4074&current_weather=true",
	} {
		out, err := fetcher.Fetch(ctx, websearch.FetchRequest{URL: pubURL})
		if err != nil {
			fmt.Fprintf(os.Stderr, "FAIL web_fetch(%s): %v\n", pubURL, err)
			return 1
		}
		fmt.Printf("LIVE web_fetch OK %s status=%d bytes=%d len=%d\n", pubURL, out.Status, out.Bytes, len(out.Text))
	}
	for _, blocked := range []string{"http://127.0.0.1:9/", "http://198.18.4.210/", "http://169.254.169.254/latest/meta-data/"} {
		if _, err := fetcher.Fetch(ctx, websearch.FetchRequest{URL: blocked}); err == nil {
			fmt.Fprintf(os.Stderr, "FAIL web_fetch(%s) should be refused\n", blocked)
			return 1
		}
	}

	// 2. 启动隐藏原生窗口，真机跑 WKWebView 后台搜索池。
	tmpDir, _ := os.MkdirTemp("", "plume-live-search-*")
	defer func() { _ = os.RemoveAll(tmpDir) }()

	exitCode := 0
	mygo.App.OnReady(func() {
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:  "Plume Live Search Probe",
			Width:  1024,
			Height: 720,
			Hidden: true,
			Content: ui.View(func() {
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill))
			}),
		})
		app := &state.App{DataDir: tmpDir}
		app.Host.NewWebView = win.NewWebView
		plug := New(app, &Host{MainWindow: func() *mygo.Window { return win }})
		plug.enabled.Store(true)

		go func() {
			defer func() {
				plug.searchRunner.Close()
				win.Close()
				mygo.App.Quit()
			}()
			eng := websearch.NewSearchEngine(websearch.SearchEngineConfig{
				ReadSettings:   func() (websearch.SearchSettings, error) { return websearch.SearchSettings{}, nil },
				BrowserBackend: plug.searchRunner,
			})
			for _, tc := range []struct {
				name  string
				query string
				topic string
			}{
				{"weather_zh", "北京今天天气", websearch.TopicGeneral},
				{"ai_math_news", "AI 数学 最新进展 新闻", websearch.TopicNews},
				{"en_general", "Go programming language release notes", websearch.TopicGeneral},
			} {
				t0 := time.Now()
				out, err := eng.SearchWithRequest(ctx, websearch.SearchRequest{Query: tc.query, Topic: tc.topic})
				if err != nil {
					fmt.Fprintf(os.Stderr, "FAIL search[%s]: %v\n", tc.name, err)
					exitCode = 1
					return
				}
				fmt.Printf("LIVE search[%s] provider=%s count=%d elapsed=%s answer=%q\n", tc.name, out.ProviderID, out.Count, time.Since(t0).Round(time.Millisecond), truncateForLog(out.Result.Content, 140))
				for i, src := range out.Result.Sources {
					if i < 3 {
						fmt.Printf("  [%d] %s | %s | %s\n", i+1, src.Title, src.URL, truncateForLog(src.Snippet, 90))
					}
				}
				if out.Count == 0 && strings.TrimSpace(out.Result.Content) == "" {
					fmt.Fprintf(os.Stderr, "FAIL search[%s]: empty result\n", tc.name)
					exitCode = 1
					return
				}
			}

			// 3. 实测后台 WebView 渲染兜底抓取动态/常规网页，并严格校验不串味到旧搜索页。
			t0 := time.Now()
			rp, err := plug.searchRunner.RenderPage(ctx, "https://techcrunch.com/category/artificial-intelligence/")
			if err != nil {
				fmt.Fprintf(os.Stderr, "FAIL RenderPage: %v\n", err)
				exitCode = 1
				return
			}
			if !strings.Contains(strings.ToLower(rp.URL), "techcrunch.com") || len(rp.Text) < 500 {
				fmt.Fprintf(os.Stderr, "FAIL RenderPage stale/empty: url=%q title=%q len=%d\n", rp.URL, rp.Title, len(rp.Text))
				exitCode = 1
				return
			}
			fmt.Printf("LIVE RenderPage OK url=%s title=%q htmlLen=%d elapsed=%s\n", rp.URL, rp.Title, len(rp.Text), time.Since(t0).Round(time.Millisecond))
		}()
	})
	if err := mygo.App.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "mygo.App.Run: %v\n", err)
		return 1
	}
	return exitCode
}

func truncateForLog(s string, max int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= max {
		return string(r)
	}
	return string(r[:max]) + "…"
}
