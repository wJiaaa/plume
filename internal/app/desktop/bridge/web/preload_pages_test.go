// preload_pages_test.go 在真浏览器里跑注入脚本的样页：开放的 Shadow DOM、同源 iframe、两类富文本编辑器。
// 要一个 Chrome 类浏览器，所以默认跳过；设 PLUME_TEST_CHROME=<浏览器程序路径> 后运行。
package web

import (
	"context"
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestPreloadReachesShadowDOMFramesAndRichEditors(t *testing.T) {
	chrome := strings.TrimSpace(os.Getenv("PLUME_TEST_CHROME"))
	if chrome == "" {
		t.Skip("没设 PLUME_TEST_CHROME，跳过真浏览器样页")
	}
	pages := http.NewServeMux()
	pages.Handle("/", http.FileServer(http.Dir("testdata/automation")))
	pages.HandleFunc("/preload.js", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		_, _ = w.Write([]byte(BrowserPreloadScript())) // 测试服务器写失败会表现为脚本缺失，由断言兜住
	})
	same := httptest.NewServer(pages)
	defer same.Close()
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<p>跨源正文</p><button>跨源按钮</button>")) // 同上
	}))
	defer other.Close()

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, chrome,
		"--headless=new", "--disable-gpu", "--no-first-run", "--window-size=1000,900",
		"--user-data-dir="+t.TempDir(), "--virtual-time-budget=8000", "--dump-dom",
		same.URL+"/page.html?other="+url.QueryEscape(other.URL),
	).Output()
	if err != nil {
		t.Fatalf("浏览器没跑起来：%v", err)
	}
	found := regexp.MustCompile(`(?s)<pre id="result">(.*?)</pre>`).FindSubmatch(out)
	var results []struct {
		Name   string `json:"name"`
		OK     bool   `json:"ok"`
		Detail string `json:"detail"`
	}
	if found == nil || json.Unmarshal([]byte(html.UnescapeString(string(found[1]))), &results) != nil || len(results) == 0 {
		t.Fatalf("样页没给出结果：%.400s", out)
	}
	for _, r := range results {
		if !r.OK {
			t.Errorf("%s：%s", r.Name, r.Detail)
		}
	}
	t.Logf("共检查 %d 项", len(results))
}
