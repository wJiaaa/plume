// page_render_test.go 验证网页抓取降级对登录页、普通网页与最终落点的判断。
package search

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"strings"
	"testing"

	"plume/internal/app/state/kit/browserdata"
	"plume/internal/core/agent/runtime/websearch"
	"plume/internal/infra/netguard"
)

func articleSample(t *testing.T, pageURL, text string, inputTypes ...string) string {
	t.Helper()
	payload := articleEvalPayload{Ready: true, ReadyState: "complete", URL: pageURL, Text: text}
	for _, typ := range inputTypes {
		payload.WallSignals.Inputs = append(payload.WallSignals.Inputs, browserdata.WallInputSignal{Type: typ, Visible: true})
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestRenderedSignInPageAsksForBrowserOpen(t *testing.T) {
	signInText := strings.Repeat("Sign in to continue. ", 8)
	article := strings.Repeat("正文内容足够长。", 120)
	const requested = "https://mail.example.com/inbox"
	cases := []struct {
		name, pageURL, text string
		inputs              []string
		wantSignIn          bool
	}{
		{name: "原地显示登录表单", pageURL: requested, text: signInText, inputs: []string{"text", "password"}, wantSignIn: true},
		{name: "跳到登录子域名", pageURL: "https://accounts.example.com/v3/identifier", text: signInText, inputs: []string{"email"}, wantSignIn: true},
		{name: "跳到登录路径", pageURL: "https://mail.example.com/users/sign_in", text: signInText, wantSignIn: true},
		{name: "单页应用的登录路由", pageURL: "https://mail.example.com/#/login?next=inbox", text: signInText, wantSignIn: true},
		{name: "页头带登录框的普通网页", pageURL: requested, text: article, inputs: []string{"text", "password"}},
		{name: "普通网页", pageURL: requested, text: signInText},
		{name: "文档路径里带 authentication", pageURL: "https://mail.example.com/docs/authentication", text: signInText},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sampler := &articleSampler{requestedURL: requested}
			raw := articleSample(t, tc.pageURL, tc.text, tc.inputs...)
			for range 5 {
				page, done, err := sampler.inspect(raw, true, false)
				if !done {
					continue
				}
				if tc.wantSignIn != errors.Is(err, websearch.ErrSignInRequired) || (!tc.wantSignIn && page.Text == "") {
					t.Fatalf("判断不符：page=%+v err=%v", page, err)
				}
				return
			}
			t.Fatal("页面稳定后应给出结论")
		})
	}
}

func TestSignInFormWithLateArticleKeepsWaiting(t *testing.T) {
	const pageURL = "https://forum.example.com/thread/1"
	sampler := &articleSampler{requestedURL: pageURL}
	if _, done, err := sampler.inspect(articleSample(t, pageURL, "登录 注册", "password"), true, false); done || err != nil {
		t.Fatalf("正文还没出来时不能急着断定是登录页：done=%v err=%v", done, err)
	}
	page, done, err := sampler.inspect(articleSample(t, pageURL, strings.Repeat("楼主发言。", 200), "password"), true, false)
	if err != nil || !done || !strings.Contains(page.Text, "楼主发言") {
		t.Fatalf("正文出来后应正常返回：%+v done=%v err=%v", page, done, err)
	}
}

func TestLandedHostResolutionIsCheckedBeforeReturningText(t *testing.T) {
	resolved := map[string][]netip.Addr{
		"public.example.com":  {netip.MustParseAddr("93.184.216.34")},
		"rebind.example.com":  {netip.MustParseAddr("192.168.1.10")},
		"mixed.example.com":   {netip.MustParseAddr("93.184.216.34"), netip.MustParseAddr("10.0.0.8")},
		"cgnat.example.com":   {netip.MustParseAddr("100.64.0.1")},
		"mapped.example.com":  {netip.MustParseAddr("::ffff:127.0.0.1")},
		"proxied.example.com": {netip.MustParseAddr("198.18.0.23")},
	}
	runner := NewRunner(Deps{LookupIP: func(_ context.Context, _, host string) ([]netip.Addr, error) {
		if addrs, ok := resolved[host]; ok {
			return addrs, nil
		}
		return nil, errors.New("no such host")
	}})
	defer runner.Close()

	check := func(rawURL string, want bool) {
		t.Helper()
		if got := runner.landedOnPublicHost(t.Context(), rawURL); got != want {
			t.Errorf("landedOnPublicHost(%q) = %v，期望 %v", rawURL, got, want)
		}
	}
	restore := netguard.SetTUNFakeIPDetectorForTest(func() bool { return true })
	check("https://public.example.com/a", true)
	check("https://public.example.com./a", true)
	check("https://rebind.example.com/", false)
	check("https://mixed.example.com/", false)
	check("https://cgnat.example.com/", false)
	check("https://mapped.example.com/", false)
	check("http://localhost./", false)
	check("http://198.18.0.23/", false)
	// 开着代理时，公网域名解析到 Fake-IP 是正常的。
	check("https://proxied.example.com/", true)
	// 本机解析不出来、只能经系统代理访问的网站照常放行。
	check("https://proxy-only.example.com/", true)
	restore()

	defer netguard.SetTUNFakeIPDetectorForTest(func() bool { return false })()
	check("https://proxied.example.com/", false)
}
