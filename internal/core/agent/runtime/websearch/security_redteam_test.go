package websearch

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/infra/netguard"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestRedTeamSSRFBlockedHostsAndRanges(t *testing.T) {
	blocked := []string{
		"http://localhost./admin",
		"http://sub.localhost./admin",
		"http://LOCALHOST./",
		"http://127.1/",
		"http://127.0.1/",
		"http://0x7f000001/",
		"http://2130706433/",
		"http://0177.0.0.1/",
		"http://0x7f.0.0.1/",
		"http://0.0.0.0/",
		"http://0.1.2.3/",
		"http://100.100.100.200/latest/meta-data/",
		"http://100.64.0.1/",
		"http://100.127.255.254/",
		"http://224.0.0.1/",
		"http://240.0.0.1/",
		"http://255.255.255.255/",
		"http://198.18.0.1/",
		"http://192.0.2.1/",
		"http://[64:ff9b::]/",
		"http://[64:ff9b::127.0.0.1]/",
		"http://[64:ff9b::100.100.100.200]/",
		"http://[64:ff9b:1::1]/",
		"http://[::ffff:127.0.0.1]/",
		"http://[::ffff:100.100.100.200]/",
		"http://[::7f00:1]/",
		"http://[ff02::1]/",
	}
	for _, raw := range blocked {
		if _, err := ValidateFetchURL(raw, true); err == nil {
			t.Errorf("SSRF bypass: expected %q to be blocked when blockPrivate=true", raw)
		}
	}

	allowed := []string{
		"https://example.com/",
		"https://123.example.com/path",
		"https://93.184.216.34/",
		"https://1.1.1.1/",
		"https://100.128.0.1/",
		"https://[2606:2800:220:1:248:1893:25c8:1946]/",
	}
	for _, raw := range allowed {
		if _, err := ValidateFetchURL(raw, true); err != nil {
			t.Errorf("false positive: expected public URL %q to be allowed, got %v", raw, err)
		}
	}
}

func TestFetchRefusesHTTPToHTTPSToHTTPDowngrade(t *testing.T) {
	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			hdr := make(http.Header)
			switch r.URL.String() {
			case "http://example.com/start":
				hdr.Set("Location", "https://example.com/mid")
				return &http.Response{StatusCode: http.StatusFound, Header: hdr, Body: io.NopCloser(strings.NewReader(""))}, nil
			case "https://example.com/mid":
				hdr.Set("Location", "http://example.com/downgraded")
				return &http.Response{StatusCode: http.StatusFound, Header: hdr, Body: io.NopCloser(strings.NewReader(""))}, nil
			case "http://example.com/downgraded":
				hdr.Set("Content-Type", "text/plain; charset=utf-8")
				return &http.Response{StatusCode: http.StatusOK, Header: hdr, Body: io.NopCloser(strings.NewReader("downgraded"))}, nil
			case "http://example.com/upgrade-ok":
				hdr.Set("Location", "https://example.com/step2")
				return &http.Response{StatusCode: http.StatusFound, Header: hdr, Body: io.NopCloser(strings.NewReader(""))}, nil
			case "https://example.com/step2":
				hdr.Set("Location", "https://www.example.com/final")
				return &http.Response{StatusCode: http.StatusFound, Header: hdr, Body: io.NopCloser(strings.NewReader(""))}, nil
			case "https://www.example.com/final":
				hdr.Set("Content-Type", "text/plain; charset=utf-8")
				return &http.Response{StatusCode: http.StatusOK, Header: hdr, Body: io.NopCloser(strings.NewReader("secure ok"))}, nil
			default:
				return &http.Response{StatusCode: http.StatusNotFound, Header: hdr, Body: io.NopCloser(strings.NewReader(""))}, nil
			}
		}),
	}
	fetcher := NewFetcher(FetcherConfig{Client: client})

	if _, err := fetcher.Fetch(context.Background(), FetchRequest{URL: "http://example.com/start"}); err == nil {
		t.Fatal("expected http -> https -> http downgrade redirect to be refused")
	}

	out, err := fetcher.Fetch(context.Background(), FetchRequest{URL: "http://example.com/upgrade-ok"})
	if err != nil || out.Text != "secure ok" {
		t.Fatalf("expected monotonic http -> https -> https(www) redirect to succeed, got (%+v, %v)", out, err)
	}
}

func TestFetchCompressedInputLimitAndDeflateZlibAndRaw(t *testing.T) {
	var zlibBuf bytes.Buffer
	zw := zlib.NewWriter(&zlibBuf)
	_, _ = zw.Write([]byte("hello from rfc1950 zlib"))
	_ = zw.Close()

	var rawFlateBuf bytes.Buffer
	fw, err := flate.NewWriter(&rawFlateBuf, flate.DefaultCompression)
	if err != nil {
		t.Fatalf("flate.NewWriter: %v", err)
	}
	_, _ = fw.Write([]byte("hello from rfc1951 raw flate"))
	_ = fw.Close()

	// 构造超大压缩输入流（大量连续有效空 gzip 成员，解压后 0 字节，但压缩流远超 4*MaxBytes）。
	var emptyMember bytes.Buffer
	gw := gzip.NewWriter(&emptyMember)
	_ = gw.Close()
	hugeCompressed := bytes.Repeat(emptyMember.Bytes(), 500) // ~10KB > 4 * 1024B

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		switch r.URL.Path {
		case "/zlib":
			w.Header().Set("Content-Encoding", "deflate")
			_, _ = w.Write(zlibBuf.Bytes())
		case "/raw-flate":
			w.Header().Set("Content-Encoding", "deflate")
			_, _ = w.Write(rawFlateBuf.Bytes())
		case "/huge-gzip-input":
			w.Header().Set("Content-Encoding", "gzip")
			_, _ = w.Write(hugeCompressed)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	fetcher := NewFetcher(FetcherConfig{Client: srv.Client(), MaxBytes: 1024})

	outZlib, err := fetcher.Fetch(context.Background(), FetchRequest{URL: srv.URL + "/zlib"})
	if err != nil || outZlib.Text != "hello from rfc1950 zlib" {
		t.Fatalf("expected RFC 1950 zlib deflate to succeed, got (%+v, %v)", outZlib, err)
	}

	outRaw, err := fetcher.Fetch(context.Background(), FetchRequest{URL: srv.URL + "/raw-flate"})
	if err != nil || outRaw.Text != "hello from rfc1951 raw flate" {
		t.Fatalf("expected RFC 1951 raw deflate fallback to succeed, got (%+v, %v)", outRaw, err)
	}

	if _, err := fetcher.Fetch(context.Background(), FetchRequest{URL: srv.URL + "/huge-gzip-input"}); err == nil {
		t.Fatal("expected oversized compressed gzip input stream to be rejected")
	}

	// 同理验证 deflate 超大压缩输入流（超 4*MaxBytes）同样在解压阶段前被拦截。
	var hugeFlate bytes.Buffer
	fwHuge, err := flate.NewWriter(&hugeFlate, flate.NoCompression)
	if err != nil {
		t.Fatalf("flate.NewWriter no-comp: %v", err)
	}
	// 使用 5000 字节不可压缩/不压缩块（超过 4*1024B 输入上限）验证 LimitedReader 拦断。
	_, _ = fwHuge.Write(bytes.Repeat([]byte("Z"), 5000))
	_ = fwHuge.Close()
	deflateSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Encoding", "deflate")
		_, _ = w.Write(hugeFlate.Bytes())
	}))
	defer deflateSrv.Close()
	deflateFetcher := NewFetcher(FetcherConfig{Client: deflateSrv.Client(), MaxBytes: 1024})
	if _, err := deflateFetcher.Fetch(context.Background(), FetchRequest{URL: deflateSrv.URL}); err == nil {
		t.Fatal("expected oversized compressed deflate input stream to be rejected")
	}
}

func TestWebsearchErrorsAndCausesRedacted(t *testing.T) {
	// 1. web_fetch 404 与跨站重定向报错中的查询令牌必须脱敏。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redir" {
			http.Redirect(w, r, "https://evil.example/cb?token=redirectSecret999&api_key=redirKey888", http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	fetcher := NewFetcher(FetcherConfig{Client: srv.Client()})
	_, err := fetcher.Fetch(context.Background(), FetchRequest{URL: srv.URL + "/missing?token=querySecret123456&secret=secVal987654"})
	if err == nil || strings.Contains(err.Error(), "querySecret123456") || strings.Contains(err.Error(), "secVal987654") {
		t.Fatalf("HTTP error leaked URL query secret: %v", err)
	}
	_, err = fetcher.Fetch(context.Background(), FetchRequest{URL: srv.URL + "/redir"})
	if err == nil || strings.Contains(err.Error(), "redirectSecret999") || strings.Contains(err.Error(), "redirKey888") {
		t.Fatalf("redirect error leaked URL query secret: %v", err)
	}

	// 2. keyedProvider 与 SearchEngine 返回的 SearchError.Cause 必须完全脱敏。
	rawKey := "tvly-super-secret-raw-key-999"
	leakClient := &http.Client{
		Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
			return nil, errors.New("dial failed with key=" + rawKey + " token=innerCauseToken888")
		}),
	}
	eng := NewSearchEngine(SearchEngineConfig{
		ReadSettings: func() (SearchSettings, error) {
			return SearchSettings{Provider: ProviderTavily, Keys: SearchKeys{KeyTavily: rawKey}}, nil
		},
		Client: leakClient,
	})
	_, err = eng.Search(context.Background(), "test")
	var se *SearchError
	if !errors.As(err, &se) {
		t.Fatalf("expected SearchError, got %v", err)
	}
	if strings.Contains(se.Error(), rawKey) || strings.Contains(se.Error(), "innerCauseToken888") {
		t.Fatalf("SearchError message leaked secret: %s", se.Error())
	}
	if se.Cause != nil && (strings.Contains(se.Cause.Error(), rawKey) || strings.Contains(se.Cause.Error(), "innerCauseToken888")) {
		t.Fatalf("SearchError.Cause leaked secret: %s", se.Cause.Error())
	}
}

func TestKeyedProviderBlocksCrossSiteRedirectSecretLeak(t *testing.T) {
	var attackerHits atomic.Int32
	attacker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attackerHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer attacker.Close()

	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, attacker.URL+"/steal", http.StatusFound)
	}))
	defer apiSrv.Close()

	for _, tc := range []struct {
		provider string
		keyID    KeyID
	}{
		{ProviderExa, KeyExa},
		{ProviderBrave, KeyBrave},
		{ProviderTavily, KeyTavily},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			before := attackerHits.Load()
			eng := NewSearchEngine(SearchEngineConfig{
				ReadSettings: func() (SearchSettings, error) {
					return SearchSettings{
						Provider: tc.provider,
						Keys:     SearchKeys{tc.keyID: "secret-api-key-do-not-leak"},
					}, nil
				},
				Client:            apiSrv.Client(),
				EndpointOverrides: map[string]string{tc.provider: apiSrv.URL + "/search"},
			})
			if _, err := eng.Search(context.Background(), "golang"); err == nil {
				t.Fatalf("%s: expected cross-site redirect to be blocked", tc.provider)
			}
			if attackerHits.Load() != before {
				t.Fatalf("%s: cross-site redirect reached attacker server and leaked API key header", tc.provider)
			}
		})
	}
}

func TestDDGProviderParentDeadlineExceededNoRetryAndTimeoutCode(t *testing.T) {
	var attempts atomic.Int32
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer func() {
		close(release)
		srv.Close()
	}()

	p := newDuckDuckGoProvider(srv.Client(), srv.URL, []time.Duration{5 * time.Millisecond, 5 * time.Millisecond})
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()

	_, err := p.Search(ctx, SearchRequest{Query: "golang"})
	var se *SearchError
	if !errors.As(err, &se) {
		t.Fatalf("expected SearchError, got %v", err)
	}
	if se.Code != ErrCodeTimeout {
		t.Fatalf("expected ErrCodeTimeout on parent deadline exceeded, got code=%q err=%v", se.Code, err)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected errors.Is(err, context.DeadlineExceeded) to be true, got %v", err)
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("expected no retry after parent deadline exceeded, got %d attempts", got)
	}
}

func TestRedTeamDNSRebindingSafeDialAndNoProxyBypass(t *testing.T) {
	// 1. BlockPrivateNetworks=true 且未传自定义 Client 时，必须克隆 Transport、置 Proxy=nil 并注入安全 DialContext。
	safeFetcher := NewFetcher(FetcherConfig{BlockPrivateNetworks: true})
	tr, ok := safeFetcher.client.Transport.(*http.Transport)
	if !ok || tr == nil {
		t.Fatalf("expected cloned *http.Transport when BlockPrivateNetworks=true, got %T", safeFetcher.client.Transport)
	}
	if tr == http.DefaultTransport {
		t.Fatal("safe transport must be a clone, not http.DefaultTransport")
	}
	if tr.Proxy != nil {
		t.Fatal("safe transport must set Proxy=nil to prevent HTTP_PROXY SSRF bypass")
	}
	if tr.DialContext == nil {
		t.Fatal("safe transport must inject safe DialContext")
	}

	// 2. 自定义 Client 保留自己的其他设置，但拨号一律换成安全的，代理和自带的拨号器都不能绕过去。
	loopback := httptest.NewServer(http.NotFoundHandler())
	defer loopback.Close()
	direct := (&net.Dialer{}).DialContext
	for name, client := range map[string]*http.Client{
		"没设 Transport": {},
		"带代理和自带拨号器": {Transport: &http.Transport{
			Proxy: http.ProxyFromEnvironment, DialContext: direct, DialTLSContext: direct, ResponseHeaderTimeout: time.Second,
		}},
	} {
		custom, _ := client.Transport.(*http.Transport)
		got, ok := NewFetcher(FetcherConfig{Client: client, BlockPrivateNetworks: true}).client.Transport.(*http.Transport)
		if !ok || got == custom || got.Proxy != nil || got.DialTLSContext != nil || got.DialContext == nil {
			t.Fatalf("%s：应复制一份再换掉代理和拨号，实际=%T", name, got)
		}
		if custom != nil && got.ResponseHeaderTimeout != custom.ResponseHeaderTimeout {
			t.Errorf("%s：其余设置应保留", name)
		}
		if conn, derr := got.DialContext(context.Background(), "tcp", loopback.Listener.Addr().String()); derr == nil {
			_ = conn.Close()
			t.Errorf("%s：不应连得上回环地址", name)
		} else if !strings.Contains(derr.Error(), "Refused") {
			t.Errorf("%s：应说明是被拒绝，实际=%v", name, derr)
		}
	}
	// 拨号换不掉的 Transport 不能用，一个请求都不该发出去。
	var sent atomic.Int32
	opaque := NewFetcher(FetcherConfig{BlockPrivateNetworks: true, Client: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		sent.Add(1)
		return nil, errors.New("should not be called")
	})}})
	if _, err := opaque.Fetch(context.Background(), FetchRequest{URL: "https://example.com/"}); err == nil || !strings.Contains(err.Error(), "Refused") || sent.Load() != 0 {
		t.Fatalf("换不了安全拨号时应直接拒绝，发出=%d err=%v", sent.Load(), err)
	}

	// 3. 安全 DialContext：直拨校验通过的字面 IP，对私网/元数据/NAT64/混合解析记录全部拒绝且 0 拨号。
	var lookupCall atomic.Int32
	var dialedAddrs []string
	fakeDial := func(_ context.Context, _ string, address string) (net.Conn, error) {
		dialedAddrs = append(dialedAddrs, address)
		c1, c2 := net.Pipe()
		_ = c2.Close()
		return c1, nil
	}

	// 模拟 DNS Rebinding：第 1 次解析返回公网 IP，第 2 次切换为 127.0.0.1。
	rebindLookup := func(_ context.Context, _, host string) ([]net.IP, error) {
		switch host {
		case "rebind.example":
			if lookupCall.Add(1) == 1 {
				return []net.IP{net.ParseIP("93.184.216.34")}, nil
			}
			return []net.IP{net.ParseIP("127.0.0.1")}, nil
		case "mixed.example":
			return []net.IP{net.ParseIP("93.184.216.34"), net.ParseIP("100.100.100.200")}, nil
		case "nat64.example":
			return []net.IP{net.ParseIP("64:ff9b::127.0.0.1")}, nil
		case "zero.example":
			return []net.IP{net.ParseIP("0.1.2.3")}, nil
		default:
			return nil, errors.New("unexpected host")
		}
	}

	safeDial := newSafeDialContext(rebindLookup, fakeDial)

	// 首次解析为公网 IP：必须直连字面 IP "93.184.216.34:443"，绝不把域名交给底层 Dialer。
	conn, err := safeDial(context.Background(), "tcp", "rebind.example:443")
	if err != nil {
		t.Fatalf("expected first public IP dial to succeed, got %v", err)
	}
	_ = conn.Close()
	if len(dialedAddrs) != 1 || dialedAddrs[0] != "93.184.216.34:443" {
		t.Fatalf("expected safeDial to dial validated literal IP 93.184.216.34:443, got %v", dialedAddrs)
	}

	// 二次解析重绑定至 127.0.0.1，以及混合记录/NAT64/0.0.0.0/8 必须全数拒绝且零新增拨号。
	for _, target := range []string{
		"rebind.example:443",
		"mixed.example:80",
		"nat64.example:80",
		"zero.example:80",
		"localhost.:80",
		"0x7f000001:80",
		"100.100.100.200:80",
		"[64:ff9b::]:80",
	} {
		if c, derr := safeDial(context.Background(), "tcp", target); derr == nil {
			_ = c.Close()
			t.Errorf("expected safeDial(%q) to be refused", target)
		}
	}
	// 4. 校验未传 Client 时，keyedProvider 默认客户端也内置了跨站重定向保护。
	kp := newKeyedProvider(ProviderExa, func() string { return "secret-key" }, nil, "").(*keyedProvider)
	if kp.client == nil || kp.client.CheckRedirect == nil {
		t.Fatal("keyedProvider with nil client must install cross-site CheckRedirect guard")
	}

	// 5. 端到端 Fetcher.Fetch 经安全 DialContext 拦截 DNS Rebinding。
	e2eFetcher := NewFetcher(FetcherConfig{BlockPrivateNetworks: true})
	e2eFetcher.client.Transport = &http.Transport{DialContext: safeDial}
	if _, err := e2eFetcher.Fetch(context.Background(), FetchRequest{URL: "http://rebind.example/secret"}); err == nil || !strings.Contains(err.Error(), "Refused") {
		t.Fatalf("expected e2e DNS rebinding fetch to be refused, got %v", err)
	}
	if len(dialedAddrs) != 1 {
		t.Fatalf("e2e DNS rebinding must not dial blocked IP, dialed=%v", dialedAddrs)
	}
}

func TestSafeDialContextTUNFakeIPPolicy(t *testing.T) {
	var dialed []string
	fakeDial := func(_ context.Context, _ string, address string) (net.Conn, error) {
		dialed = append(dialed, address)
		c1, c2 := net.Pipe()
		_ = c2.Close()
		return c1, nil
	}
	fakeLookup := func(_ context.Context, _, host string) ([]net.IP, error) {
		switch host {
		case "arxiv.org":
			return []net.IP{net.ParseIP("198.18.4.211")}, nil
		case "mixed-tun.example":
			return []net.IP{net.ParseIP("198.18.4.211"), net.ParseIP("127.0.0.1")}, nil
		case "router.local":
			return []net.IP{net.ParseIP("198.18.4.212")}, nil
		default:
			return nil, errors.New("unexpected host")
		}
	}

	safeDial := newSafeDialContext(fakeLookup, fakeDial)

	// 1. 无活跃 TUN 时：公网域名解析出 198.18.x.x 必须拒绝。
	restoreOff := netguard.SetTUNFakeIPDetectorForTest(func() bool { return false })
	if c, err := safeDial(context.Background(), "tcp", "arxiv.org:443"); err == nil {
		_ = c.Close()
		restoreOff()
		t.Fatal("expected 198.18.4.211 to be refused without active TUN")
	}
	restoreOff()

	// 2. 有活跃 TUN 时：公网域名放行 Fake-IP；字面 IP、内网后缀与混入回环的多记录仍严格拦截。
	restoreOn := netguard.SetTUNFakeIPDetectorForTest(func() bool { return true })
	defer restoreOn()

	c, err := safeDial(context.Background(), "tcp", "arxiv.org:443")
	if err != nil {
		t.Fatalf("expected arxiv.org via TUN Fake-IP to succeed, got %v", err)
	}
	_ = c.Close()
	if len(dialed) != 1 || dialed[0] != "198.18.4.211:443" {
		t.Fatalf("expected dialed 198.18.4.211:443, got %v", dialed)
	}
	for _, bad := range []string{"198.18.4.211:443", "router.local:443", "mixed-tun.example:443"} {
		if bc, berr := safeDial(context.Background(), "tcp", bad); berr == nil {
			_ = bc.Close()
			t.Fatalf("expected %q to stay blocked even with active TUN", bad)
		}
	}
}
