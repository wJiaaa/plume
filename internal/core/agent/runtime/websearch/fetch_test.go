package websearch

import (
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"unicode/utf8"

	"plume/internal/core/workspace/scratch"
)

func TestSameSitePolicy(t *testing.T) {
	cases := []struct {
		from string
		to   string
		want bool
	}{
		{"http://example.com/a", "https://example.com/a", true},
		{"http://example.com:80/a", "https://example.com:443/a", true},
		{"https://example.com/a", "https://www.example.com/a", true},
		{"http://www.example.com/", "https://example.com/page", true},
		{"http://example.com:8080/a", "https://example.com:8080/b", true},
		// 拒绝降级、跨站、子域与换端口。
		{"https://example.com/", "http://example.com/", false},
		{"https://example.com/", "https://other.com/", false},
		{"https://example.com/", "https://evil.example.com/", false},
		{"http://example.com:8080/", "http://example.com/", false},
		{"http://example.com:8080/", "http://example.com:9090/", false},
	}
	for _, tc := range cases {
		u1, err := url.Parse(tc.from)
		if err != nil {
			t.Fatalf("parse %s: %v", tc.from, err)
		}
		u2, err := url.Parse(tc.to)
		if err != nil {
			t.Fatalf("parse %s: %v", tc.to, err)
		}
		if got := SameSite(u1, u2); got != tc.want {
			t.Errorf("SameSite(%s -> %s) = %v, want %v", tc.from, tc.to, got, tc.want)
		}
	}
}

func TestValidateFetchURLSecurity(t *testing.T) {
	badURLs := []string{
		"",
		"not a url",
		"file:///etc/passwd",
		"ftp://example.com/a",
		"javascript:alert(1)",
		"https://user:pass@example.com/secret",
		"http://admin@example.com/",
		"https://example.com/" + strings.Repeat("a", MaxURLLength),
	}
	for _, raw := range badURLs {
		if _, err := ValidateFetchURL(raw, false); err == nil {
			t.Errorf("expected ValidateFetchURL(%q) to fail", raw)
		}
	}
	// 错误信息不能暴露密码。
	_, err := ValidateFetchURL("https://alice:topsecret123@example.com/a", false)
	if err == nil || strings.Contains(err.Error(), "topsecret123") {
		t.Fatalf("URL credential error leaked password: %v", err)
	}
	// 可选私网防护。
	for _, priv := range []string{"http://127.0.0.1:8080/", "http://localhost/test", "http://10.0.0.5/api", "http://[::1]/x"} {
		if _, err := ValidateFetchURL(priv, true); err == nil {
			t.Errorf("expected private URL %q blocked when blockPrivate=true", priv)
		}
		if _, err := ValidateFetchURL(priv, false); err != nil {
			t.Errorf("expected local URL %q allowed when blockPrivate=false, got %v", priv, err)
		}
	}
}

func TestHTMLToMarkdownAndEntities(t *testing.T) {
	if got := DecodeEntities("&amp;lt; &lt;tag&gt; &#65; &#x42;"); got != "&lt; <tag> A B" {
		t.Fatalf("DecodeEntities double-decode check failed: %q", got)
	}

	html := `<html><head><style>p{content:"'"}</style><script>if(a<b){c='x'}</script></head><body>
		<nav><a href="/">Skip Nav Noise</a></nav>
		<h2>Title</h2>
		<p>a &lt; b and 1<2 stays</p>
		<embed src="noop.swf">
		<ul><li>one<ul><li>nested</li></ul></li><li>two</li></ul>
		<table><tr><th>k</th><th>v</th></tr><tr><td>a</td><td>1</td></tr></table>
		<pre>line 1
  line 2</pre>
	</body></html>`
	got := HTMLToMarkdown(html)
	want := strings.Join([]string{
		"## Title",
		"",
		"a < b and 1<2 stays",
		"",
		"- one",
		"",
		"  - nested",
		"",
		"- two",
		"",
		"| k | v |",
		"| --- | --- |",
		"| a | 1 |",
		"",
		"```",
		"line 1",
		"  line 2",
		"```",
	}, "\n")
	if got != want {
		t.Fatalf("HTMLToMarkdown mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
	if strings.Contains(got, "Skip Nav Noise") || strings.Contains(got, "alert") {
		t.Fatalf("noise leaked into markdown: %s", got)
	}
}

func TestFetchRedirectsBoundariesAndContentTypes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/r1":
			http.Redirect(w, r, "/r2", http.StatusFound)
		case "/r2":
			http.Redirect(w, r, "/r3", http.StatusFound)
		case "/r3":
			http.Redirect(w, r, "/final", http.StatusFound)
		case "/r0":
			// 4 跳超限：r0 -> r1 -> r2 -> r3 -> final
			http.Redirect(w, r, "/r1", http.StatusFound)
		case "/cross":
			http.Redirect(w, r, "http://localhost:1/elsewhere", http.StatusFound)
		case "/final":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte("<h1>OK</h1><p>Done</p>"))
		case "/json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"a":1,"b":[2,3]}`))
		case "/xml":
			w.Header().Set("Content-Type", "application/xml")
			_, _ = w.Write([]byte(`<root><item>42</item></root>`))
		case "/bin":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write([]byte{0x89, 0x50, 0x4e, 0x47})
		case "/bad-charset":
			w.Header().Set("Content-Type", "text/plain; charset=x-unknown-999")
			_, _ = w.Write([]byte("hello"))
		case "/latin1":
			w.Header().Set("Content-Type", "text/plain; charset=iso-8859-1")
			_, _ = w.Write([]byte{'c', 'a', 'f', 0xe9})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	fetcher := NewFetcher(FetcherConfig{Client: srv.Client()})

	// 恰好 3 次同站跳转成功。
	out, err := fetcher.Fetch(context.Background(), FetchRequest{URL: srv.URL + "/r1"})
	if err != nil {
		t.Fatalf("3-hop same-site redirect failed: %v", err)
	}
	if !strings.HasSuffix(out.URL, "/final") || !strings.Contains(out.Text, "# OK\n\nDone") {
		t.Fatalf("unexpected 3-hop output: %+v", out)
	}
	if !strings.Contains(out.Formatted, UntrustedContentNotice) {
		t.Fatalf("missing untrusted notice: %s", out.Formatted)
	}

	// 第 4 次重定向拒绝。
	if _, err := fetcher.Fetch(context.Background(), FetchRequest{URL: srv.URL + "/r0"}); err == nil || !strings.Contains(err.Error(), "Too many redirects") {
		t.Fatalf("expected too many redirects error, got %v", err)
	}

	// 跨站重定向拒绝。
	if _, err := fetcher.Fetch(context.Background(), FetchRequest{URL: srv.URL + "/cross"}); err == nil || !strings.Contains(err.Error(), "leaves the original site") {
		t.Fatalf("expected cross-site redirect refusal, got %v", err)
	}

	// JSON 自动格式化缩进。
	jOut, err := fetcher.Fetch(context.Background(), FetchRequest{URL: srv.URL + "/json"})
	if err != nil || !strings.Contains(jOut.Text, "\n  \"a\": 1") {
		t.Fatalf("expected formatted JSON, got (%+v, %v)", jOut, err)
	}

	// XML 保留可读文本。
	xOut, err := fetcher.Fetch(context.Background(), FetchRequest{URL: srv.URL + "/xml"})
	if err != nil || !strings.Contains(xOut.Text, "<item>42</item>") {
		t.Fatalf("expected XML text, got (%+v, %v)", xOut, err)
	}

	// HTML format=raw 返回原文。
	rawOut, err := fetcher.Fetch(context.Background(), FetchRequest{URL: srv.URL + "/final", Format: FetchFormatRaw})
	if err != nil || rawOut.Text != "<h1>OK</h1><p>Done</p>" {
		t.Fatalf("expected raw HTML, got (%+v, %v)", rawOut, err)
	}

	// 二进制与未知字符集拒接。
	if _, err := fetcher.Fetch(context.Background(), FetchRequest{URL: srv.URL + "/bin"}); err == nil || !strings.Contains(err.Error(), "Unsupported content type") {
		t.Fatalf("expected binary rejection, got %v", err)
	}
	if _, err := fetcher.Fetch(context.Background(), FetchRequest{URL: srv.URL + "/bad-charset"}); err == nil || !strings.Contains(err.Error(), "Unsupported charset") {
		t.Fatalf("expected bad charset rejection, got %v", err)
	}
	latOut, err := fetcher.Fetch(context.Background(), FetchRequest{URL: srv.URL + "/latin1"})
	if err != nil || latOut.Text != "café" {
		t.Fatalf("expected latin1 decoded café, got (%+v, %v)", latOut, err)
	}
}

func TestFetch2MBLimitAndGzipBombAndScratchSpill(t *testing.T) {
	// 构造高压缩比 gzip（解压后 2MB + 1024B，压缩后很小）验证流式解压上限。
	var gzBomb bytes.Buffer
	gw := gzip.NewWriter(&gzBomb)
	_, _ = gw.Write(bytes.Repeat([]byte("A"), MaxFetchBytes+1024))
	_ = gw.Close()
	bombBytes := gzBomb.Bytes()

	longText := strings.Repeat("a", 40_000) + "TAIL_AFTER_CUT"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/over2mb":
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = w.Write(bytes.Repeat([]byte("x"), MaxFetchBytes+1))
		case "/gzip-bomb":
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Header().Set("Content-Encoding", "gzip")
			_, _ = w.Write(bombBytes)
		case "/long":
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = w.Write([]byte(longText))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	mgr := scratch.NewManager(t.TempDir())
	fetcher := NewFetcher(FetcherConfig{
		Client:  srv.Client(),
		Scratch: mgr,
	})

	// 明文超 2MB 拒接。
	if _, err := fetcher.Fetch(context.Background(), FetchRequest{URL: srv.URL + "/over2mb"}); err == nil || !strings.Contains(err.Error(), "2 MB limit") {
		t.Fatalf("expected 2 MB limit error, got %v", err)
	}

	// Gzip 解压超 2MB 拒接（防压缩炸弹）。
	if _, err := fetcher.Fetch(context.Background(), FetchRequest{URL: srv.URL + "/gzip-bomb"}); err == nil || !strings.Contains(err.Error(), "2 MB limit") {
		t.Fatalf("expected gzip 2 MB limit error, got %v", err)
	}

	// 超长正文截断并安全落盘至 scratch/spill/。
	out, err := fetcher.Fetch(context.Background(), FetchRequest{
		URL:        srv.URL + "/long",
		SessionID:  "sess-fetch-1",
		ReaderTool: "read",
	})
	if err != nil {
		t.Fatalf("long fetch failed: %v", err)
	}
	if !out.Truncated || out.Spill == nil || !strings.HasPrefix(out.Spill.Address, "artifact://") {
		t.Fatalf("expected truncated output with spill pointer, got %+v", out)
	}
	if out.Spill.Characters != len(longText) {
		t.Fatalf("unexpected spill char count: %d != %d", out.Spill.Characters, len(longText))
	}
	saved, err := os.ReadFile(out.Spill.Path)
	if err != nil {
		t.Fatalf("read spill file: %v", err)
	}
	if string(saved) != longText {
		t.Fatalf("spill file content mismatch: len=%d want=%d", len(saved), len(longText))
	}
	if !strings.Contains(out.Formatted, out.Spill.Address) || strings.Contains(out.Formatted, "TAIL_AFTER_CUT") {
		t.Fatalf("formatted output should reference spill address and clip tail")
	}
}

func TestDecodeBodyTextSanitizesInvalidUTF8(t *testing.T) {
	raw := append([]byte("中文标题"), 0xE7, 0xA6, '\n')
	for _, ct := range []string{"text/plain", "text/plain; charset=utf-8"} {
		got, err := DecodeBodyText(raw, ct, false, nil)
		if err != nil {
			t.Fatalf("DecodeBodyText(%q) failed: %v", ct, err)
		}
		if !utf8.ValidString(got) {
			t.Fatalf("DecodeBodyText(%q) returned invalid UTF-8: %x", ct, []byte(got))
		}
		if !strings.Contains(got, "中文标题\uFFFD") {
			t.Fatalf("DecodeBodyText(%q) unexpected text: %q", ct, got)
		}
	}
}
