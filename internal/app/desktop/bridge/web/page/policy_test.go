package page

import (
	"strings"
	"testing"

	"github.com/egoist/mygo"
)

func TestCanonicalMirrorOriginStaysOnSameSite(t *testing.T) {
	same := [][2]string{
		{"https://example.com", "https://www.example.com"},
		{"http://example.com", "https://www.example.com"},
		{"https://www.bing.com", "https://cn.bing.com"},
		{"https://zh.wikipedia.org", "https://zh.m.wikipedia.org"},
	}
	for _, p := range same {
		if !IsCanonicalMirrorOrigin(p[0], p[1]) {
			t.Errorf("%s 与 %s 是同一个站", p[0], p[1])
		}
	}
	different := [][2]string{
		{"https://example.com", "http://www.example.com"},
		{"https://example.com", "https://example.com:8443"},
		{"https://example.com", "https://example.com.evil.test"},
		{"https://zh.wikipedia.org", "https://en.wikipedia.org"},
		{"https://bing.com", "https://bing.com.evil.test"},
		{"http://127.0.0.1", "http://www.127.0.0.1"},
	}
	for _, p := range different {
		if IsCanonicalMirrorOrigin(p[0], p[1]) {
			t.Errorf("%s 与 %s 不能当成同一个站", p[0], p[1])
		}
	}
}

func TestAgentNavigationNeedsApprovalAcrossSites(t *testing.T) {
	approved := func(origin string) bool {
		return origin == "https://ok.example.org" || origin == "http://127.0.0.1:3000"
	}
	const from = "https://example.com/start"
	for _, next := range []string{"", "about:blank", "https://example.com/next", "https://www.example.com/", "https://ok.example.org/a", "http://127.0.0.1:3000/"} {
		if ok, why := CheckAgentNavigation(from, next, approved); !ok {
			t.Errorf("%q 应放行，被拦：%s", next, why)
		}
	}
	for _, next := range []string{"https://other.example.org/", "http://localhost:9000/", "http://169.254.169.254/latest", "file:///a.html", "javascript:alert(1)", LocalScheme + "://token/a.html"} {
		if ok, why := CheckAgentNavigation(from, next, approved); ok || why == "" {
			t.Errorf("%q 应拦下并说明原因", next)
		}
	}
	// 云元数据地址就算被批准过也不放行；本地页面只能在同一个令牌下跳转。
	if ok, _ := CheckAgentNavigation(from, "http://169.254.169.254/", func(string) bool { return true }); ok {
		t.Error("云元数据地址不能靠批准放行")
	}
	if ok, _ := CheckAgentNavigation(LocalScheme+"://one/a.html", LocalScheme+"://one/b.html", nil); !ok {
		t.Error("同一个本地页面内跳转应放行")
	}
	if ok, _ := CheckAgentNavigation(LocalScheme+"://one/a.html", LocalScheme+"://two/b.html", nil); ok {
		t.Error("跳到另一个本地页面应拦下")
	}
}

func TestSearchEngineHostMatching(t *testing.T) {
	for _, tc := range []struct {
		engine, origin, host string
		want                 bool
	}{
		{"bing", "", "cn.bing.com", true},
		{"bing", "", "evilbing.com", false},
		{"google", "", "www.google.co.jp", true},
		{"google", "", "google.com.evil.test", false},
		{"google", "", "google.evil", false},
		{"duckduckgo", "", "html.duckduckgo.com", true},
		{"baidu", "", "www.baidu.com", true},
		{"mine", "https://search.example.com/?q=%s", "search.example.com", true},
		{"mine", "https://search.example.com/?q=%s", "example.com", false},
	} {
		if got := IsAllowedEngineHost(tc.engine, tc.origin, tc.host); got != tc.want {
			t.Errorf("%s 对 %s：want %v got %v", tc.engine, tc.host, tc.want, got)
		}
	}
}

func TestURLKeysIgnoreMeaninglessDifferences(t *testing.T) {
	if a, b := CanonicalURLKey("HTTPS://Example.com:443/"), CanonicalURLKey("https://example.com"); a != b {
		t.Errorf("同一个地址应去重：%q %q", a, b)
	}
	if a, b := CanonicalURLKey("https://example.com/A"), CanonicalURLKey("https://example.com/a"); a == b {
		t.Error("路径区分大小写，不能去重")
	}
	if SitePermKey("https://Example.com", "Camera") != "https://example.com|camera" || SitePermKey("", "camera") != "" {
		t.Error("站点权限键不对")
	}
	if got := NormalizePermissionKinds([]mygo.Permission{" Camera ", "camera", "", "microphone"}); strings.Join(got, ",") != "camera,microphone" {
		t.Errorf("权限名应去重去空白，got %v", got)
	}
	for raw, want := range map[string]bool{"https://a.example.com/x": true, "http://a.example.com/": false, "https://b.example.com/": false, "https://a.example.com:8443/": false} {
		if got := SameAuthTarget("A.example.com", 443, raw); got != want {
			t.Errorf("登录提示对 %s：want %v got %v", raw, want, got)
		}
	}
}
