// runner_test.go 验证后台搜索池的搜索引擎 URL 构造、公网与私网导航守卫以及验证页主线程委派回调。
package search

import (
	"strings"
	"testing"

	webpage "plume/internal/app/desktop/bridge/web/page"
	"plume/internal/app/state/kit/browserdata"
	"plume/internal/core/agent/runtime/websearch"
)

func TestSearchRunnerPoliciesAndURLBuilding(t *testing.T) {
	// 1. 默认 Bing 常规搜索与新闻搜索 URL。
	def := browserdata.DefaultBrowserSettings()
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
	for _, bad := range []string{
		"http://localhost:3000", "http://127.0.0.1/secret", "http://192.168.1.1/", "file:///tmp/a.html",
		"http://localhost./", "http://foo.localhost./", "http://127.0.0.1./", "http://100.64.0.1/", "http://198.18.0.1/",
		"http://127.1/", "http://0x7f000001/", "http://[::ffff:10.0.0.1]/", "http://[64:ff9b::a00:1]/", "http://printer.local./",
		"http://nas.lan/", "http://db.internal/", "http://intranet/", "http://:80/",
	} {
		if allowSearchSlotNavigation(pubPol, bad) {
			t.Fatalf("expected public article renderer to block %q", bad)
		}
	}
}

func TestGoogleSearchNavigationDomainBoundary(t *testing.T) {
	policy := &slotNavPolicy{engineID: "google"}
	for _, host := range []string{"google.com", "www.google.co.uk", "accounts.google.com.tw", "www.google.co.jp", "news.google.de"} {
		if !allowSearchSlotNavigation(policy, "https://"+host+"/") {
			t.Errorf("拒绝合法主机 %s", host)
		}
	}
	for _, host := range []string{"evil.google.attacker.com", "notgoogle.com", "google.com.example.org", "google.invalid", "google.co.example", "www.gstatic.com"} {
		if allowSearchSlotNavigation(policy, "https://"+host+"/") {
			t.Errorf("放行非 Google 搜索主机 %s", host)
		}
	}
}

func TestSearchVerificationDelegatesToAuthoritativeCallback(t *testing.T) {
	var (
		gotSID    string
		gotTarget webpage.ResolvedTarget
		calls     int
		onUI      bool
	)
	runner := NewRunner(Deps{
		ActiveSessionID: func() string { return "demo" },
		PostUI: func(fn func()) {
			onUI = true
			fn()
			onUI = false
		},
		OnOpenVerificationTab: func(sid string, target webpage.ResolvedTarget) {
			if !onUI {
				t.Error("OnOpenVerificationTab 必须在 PostUI 主线程上下文调用")
			}
			calls++
			gotSID = sid
			gotTarget = target
		},
	})
	defer runner.Close()

	runner.handoffVerificationToPanel("javascript:alert(1)")
	if calls != 0 {
		t.Fatalf("非 http/https 地址不得触发验证页回调，calls=%d", calls)
	}
	runner.handoffVerificationToPanel("https://www.google.com/sorry/")
	if calls != 1 || gotSID != "demo" || gotTarget.Kind != webpage.TargetHTTP || gotTarget.URL != "https://www.google.com/sorry/" {
		t.Fatalf("权威验证页回调参数不符：calls=%d sid=%q target=%+v", calls, gotSID, gotTarget)
	}
	runner.SetEnabled(false)
	runner.handoffVerificationToPanel("https://www.google.com/sorry/")
	if calls != 1 {
		t.Fatalf("搜索器停用后不得再触发验证页回调，calls=%d", calls)
	}
}
