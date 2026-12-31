// serp_sample_test.go 验证复用的搜索槽只认这次搜索的结果页，不会把上一页的内容当成新结果。
package search

import (
	"encoding/json"
	"errors"
	"testing"

	"plume/internal/app/state/kit/browserdata"
	"plume/internal/core/agent/runtime/websearch"
)

func serpSample(t *testing.T, pageURL string, sources ...string) string {
	t.Helper()
	payload := serpEvalPayload{Ready: true, ReadyState: "complete", URL: pageURL}
	for _, u := range sources {
		payload.Sources = append(payload.Sources, websearch.SearchSource{URL: u, Title: u})
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestLateFinishOfPreviousSearchIsNotSampled(t *testing.T) {
	sampler := &serpSampler{pol: &slotNavPolicy{engineID: "bing", origin: "https://www.bing.com"}, query: "Go  iterators"}
	for _, stale := range []string{
		"https://www.bing.com/search?q=go+generics",
		"https://www.google.com/search?q=go+iterators",
		"https://cn.bing.com/",
	} {
		// 新页面还在路上，旧页面的完成事件迟到：finishedOnce 已为真，但仍在加载。
		if res, done, err := sampler.inspect(serpSample(t, stale, "https://old.example.com/"), true, true); done || err != nil {
			t.Fatalf("不能把 %s 当成这次搜索的结果：%+v %v", stale, res, err)
		}
	}
	if _, ok := sampler.onTimeout(); ok {
		t.Fatal("超时也不能拿旧页面的内容凑数")
	}
	res, done, err := sampler.inspect(serpSample(t, "https://cn.bing.com/search?q=go+iterators&form=QBLH", "https://go.dev/blog/range-functions"), true, false)
	if err != nil || !done || len(res.Sources) != 1 || res.Sources[0].URL != "https://go.dev/blog/range-functions" {
		t.Fatalf("应返回这次搜索的结果：%+v done=%v err=%v", res, done, err)
	}
}

func TestSearchLandingElsewhereEndsAsEmptyResult(t *testing.T) {
	// 必应新闻在部分地区会落到首页，首页的热点不是搜索结果，也不必等到超时。
	sampler := &serpSampler{pol: &slotNavPolicy{engineID: "bing", origin: "https://www.bing.com"}, query: "ai math"}
	raw := serpSample(t, "https://cn.bing.com/", "https://hot.example.com/")
	for i := range 4 {
		res, done, err := sampler.inspect(raw, true, false)
		if err != nil || len(res.Sources) != 0 || done != (i == 3) {
			t.Fatalf("第 %d 次取样不符：%+v done=%v err=%v", i+1, res, done, err)
		}
	}
}

func TestExpectedSERPMatchesEngineAndQuery(t *testing.T) {
	custom := &slotNavPolicy{engineID: "custom-1", origin: "http://192.168.1.5:8080"}
	cases := []struct {
		name, engine, pageURL string
		pol                   *slotNavPolicy
		want                  bool
	}{
		{name: "DuckDuckGo 改写空格", engine: "duckduckgo", pageURL: "https://duckduckgo.com/?q=go%20iterators&ia=web", want: true},
		{name: "百度参数名不同", engine: "baidu", pageURL: "https://www.baidu.com/s?wd=Go+Iterators&rsv_spt=1", want: true},
		{name: "查询词只是包含关系", engine: "google", pageURL: "https://www.google.com/search?q=go+iterators+tutorial", want: false},
		{name: "自定义引擎只核对主机", pol: custom, pageURL: "http://192.168.1.5:8080/results/go-iterators", want: true},
		{name: "自定义引擎换了主机", pol: custom, pageURL: "http://192.168.1.6:8080/results/go-iterators", want: false},
	}
	for _, tc := range cases {
		pol := tc.pol
		if pol == nil {
			pol = &slotNavPolicy{engineID: tc.engine}
		}
		if got := isExpectedSERP(pol, tc.pageURL, "go iterators"); got != tc.want {
			t.Errorf("%s：得到 %v", tc.name, got)
		}
	}
}

func TestSearchWallReportsVerificationPage(t *testing.T) {
	wallURL := ""
	sampler := &serpSampler{pol: &slotNavPolicy{engineID: "google"}, query: "go", onWall: func(u string) { wallURL = u }}
	raw, err := json.Marshal(serpEvalPayload{
		ReadyState: "complete", URL: "https://www.google.com/sorry/index?q=token",
		WallSignals: browserdata.WallSignals{Widgets: []browserdata.WallWidgetSignal{{ClassName: "g-recaptcha", Visible: true}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var se *websearch.SearchError
	if _, done, serr := sampler.inspect(string(raw), true, false); !done || !errors.As(serr, &se) || se.Code != websearch.ErrCodeRateLimited {
		t.Fatalf("验证页的网址不带查询词，仍要提示人机验证：done=%v err=%v", done, serr)
	}
	if wallURL != "https://www.google.com/sorry/index?q=token" {
		t.Fatalf("验证页没有交给右侧浏览器：%q", wallURL)
	}
}
