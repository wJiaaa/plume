// proxy_retry_test.go 验证基于 mygo/netproxy 的系统代理路由、回环直连与清单瞬时 503 重试行为。
package ota

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
)

func TestResolveSystemProxyDelegatesToNetproxy(t *testing.T) {
	if got, err := resolveSystemProxy(nil); err != nil || got != nil {
		t.Fatalf("nil 请求应安全返回直连，got=%v err=%v", got, err)
	}

	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:7890")
	t.Setenv("NO_PROXY", "bypass.example.com")

	ghReq, err := http.NewRequest(http.MethodGet, "https://github.com/wJiaaa/plume/releases/latest/download/update-darwin-arm64.json", nil)
	if err != nil {
		t.Fatal(err)
	}
	gotProxy, err := resolveSystemProxy(ghReq)
	if err != nil || gotProxy == nil || gotProxy.String() != "http://127.0.0.1:7890" {
		t.Fatalf("GitHub HTTPS 请求应命中代理：got=%v err=%v", gotProxy, err)
	}

	loopReq, err := http.NewRequest(http.MethodGet, "http://127.0.0.1:18080/update.json", nil)
	if err != nil {
		t.Fatal(err)
	}
	if gotLoop, err := resolveSystemProxy(loopReq); err != nil || gotLoop != nil {
		t.Fatalf("回环地址应绕过代理直连，got=%v err=%v", gotLoop, err)
	}

	bypassReq, err := http.NewRequest(http.MethodGet, "https://bypass.example.com/update.json", nil)
	if err != nil {
		t.Fatal(err)
	}
	if gotBypass, err := resolveSystemProxy(bypassReq); err != nil || gotBypass != nil {
		t.Fatalf("命中 NO_PROXY 应绕过代理，got=%v err=%v", gotBypass, err)
	}

	if defaultOTAProxyTransport.Proxy == nil {
		t.Fatal("defaultOTAProxyTransport 应配置系统代理函数")
	}
	if defaultOTADirectTransport.Proxy != nil {
		t.Fatal("defaultOTADirectTransport 应保持直连无代理")
	}
}

func TestFetchVerifiedManifestRetriesTransient503(t *testing.T) {
	pub, priv, _, _, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	srcDir := t.TempDir()
	distDir := t.TempDir()
	if err := WritePrivateKeyFile(srcDir+"/Plume", []byte("binary-v032")); err != nil {
		t.Fatal(err)
	}
	out, err := BuildReleaseArtifacts(ReleaseBuildOptions{
		Version:    "0.3.2",
		Channel:    ChannelStable,
		Platform:   runtime.GOOS,
		Arch:       runtime.GOARCH,
		SourcePath: srcDir,
		OutputDir:  distDir,
		BaseURL:    "https://github.com/wJiaaa/plume/releases/download/v0.3.2",
		PrivateKey: priv,
	})
	if err != nil {
		t.Fatalf("BuildReleaseArtifacts: %v", err)
	}
	rawManifest, err := os.ReadFile(out.ManifestPath)
	if err != nil {
		t.Fatal(err)
	}

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if hits.Add(1) == 1 {
			http.Error(w, "temporary gateway timeout", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(rawManifest)
	}))
	defer srv.Close()

	eng, err := NewEngine(EngineConfig{
		CurrentVersion: "0.3.1",
		CurrentAppPath: srcDir,
		ManifestURL:    srv.URL + "/update.json",
		PublicKey:      pub,
		WorkDir:        t.TempDir(),
		HTTPClient:     srv.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := eng.Check(context.Background())
	if err != nil {
		t.Fatalf("首次 503 后自动重试应成功，实际失败：%v", err)
	}
	if !res.Available || res.TargetVersion != "0.3.2" {
		t.Fatalf("检查结果异常：%+v", res)
	}
	if hits.Load() != 2 {
		t.Fatalf("期望精确发生 1 次失败 + 1 次重试，实际请求次数=%d", hits.Load())
	}
}

func TestEnginePrepareFallsBackToDirectOnProxyFailure(t *testing.T) {
	pub, priv, _, _, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	v1Dir := filepath.Join(root, "v1")
	v2Dir := filepath.Join(root, "v2")
	shared := bytes.Repeat([]byte("PLUME-PROXY-FALLBACK-SEGMENT-"), 10000)
	for _, item := range []struct {
		dir, ver string
	}{{v1Dir, "0.3.1"}, {v2Dir, "0.3.2"}} {
		if err := os.MkdirAll(filepath.Join(item.dir, "Contents", "MacOS"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(item.dir, "Contents", "Info.plist"), []byte("<plist>"+item.ver+"</plist>"), 0o644); err != nil {
			t.Fatal(err)
		}
		data := append(append([]byte(nil), shared...), []byte(item.ver)...)
		if err := os.WriteFile(filepath.Join(item.dir, "Contents", "MacOS", "Plume"), data, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	pubDir := filepath.Join(root, "pub")
	const baseURL = "https://updates.example.com/v0.3.2"
	_, err = BuildReleaseArtifacts(ReleaseBuildOptions{
		Version:    "0.3.2",
		Channel:    ChannelStable,
		Platform:   "darwin",
		Arch:       "arm64",
		SourcePath: v2Dir,
		OutputDir:  pubDir,
		BaseURL:    baseURL,
		PrivateKey: priv,
		Previous:   []PreviousBaseline{{Version: "0.3.1", Path: v1Dir}},
	})
	if err != nil {
		t.Fatalf("BuildReleaseArtifacts: %v", err)
	}
	// 启动本地 HTTPS 源站与已关闭的本机代理端口，走真实 Transport 触发 proxyconnect 故障并回落直连。
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := filepath.Base(r.URL.Path)
		raw, rerr := os.ReadFile(filepath.Join(pubDir, name))
		if rerr != nil {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(raw)
	}))
	defer srv.Close()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedProxyURL, err := url.Parse("http://" + ln.Addr().String())
	if err != nil {
		_ = ln.Close()
		t.Fatal(err)
	}
	_ = ln.Close()

	origProxy := defaultOTAProxyTransport
	origDirect := defaultOTADirectTransport
	t.Cleanup(func() {
		defaultOTAProxyTransport = origProxy
		defaultOTADirectTransport = origDirect
	})

	var proxyHits, directHits atomic.Int32
	proxyTr := srv.Client().Transport.(*http.Transport).Clone()
	proxyTr.Proxy = func(*http.Request) (*url.URL, error) {
		proxyHits.Add(1)
		return closedProxyURL, nil
	}
	directTr := srv.Client().Transport.(*http.Transport).Clone()
	directTr.Proxy = nil
	origDial := directTr.DialContext
	defaultOTAProxyTransport = proxyTr
	defaultOTADirectTransport = directTr

	// 强制替换清单与产物下载地址至本地 TLS 源站域名（使用非回环占位 Host 并重写拨号目标，使 Proxy 生效）。
	srvAddr := srv.Listener.Addr().String()
	const fakeHost = "updates.example.com"
	redirectToLocal := func(base func(context.Context, string, string) (net.Conn, error)) func(context.Context, string, string) (net.Conn, error) {
		return func(ctx context.Context, network, addr string) (net.Conn, error) {
			if host, _, splitErr := net.SplitHostPort(addr); splitErr == nil && host == fakeHost {
				addr = srvAddr
			}
			if base != nil {
				return base(ctx, network, addr)
			}
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		}
	}
	directTr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		directHits.Add(1)
		return redirectToLocal(origDial)(ctx, network, addr)
	}

	eng, err := NewEngine(EngineConfig{
		CurrentVersion: "0.3.1",
		CurrentAppPath: v1Dir,
		ManifestURL:    baseURL + "/" + ManifestFileName("darwin", "arm64"),
		PublicKey:      pub,
		Channel:        ChannelStable,
		Platform:       "darwin",
		Arch:           "arm64",
		WorkDir:        filepath.Join(root, "work-delta"),
	})
	if err != nil {
		t.Fatal(err)
	}
	chk, err := eng.Check(context.Background())
	if err != nil {
		t.Fatalf("Engine.Check 代理失败后应自动回落直连：%v", err)
	}
	if chk.MatchedPatch == nil {
		t.Fatal("期望命中增量补丁")
	}

	// 1. 增量下载路径：默认客户端遇代理故障必须回落直连成功。
	directTr.CloseIdleConnections()
	proxyHits.Store(0)
	directHits.Store(0)
	prepDelta, err := eng.Prepare(context.Background(), chk, nil)
	if err != nil {
		t.Fatalf("Engine.Prepare(delta) 代理失败后应回落直连：%v", err)
	}
	if prepDelta.Mode != ModeDelta || proxyHits.Load() == 0 || directHits.Load() == 0 {
		t.Fatalf("期望增量路径命中代理故障并回落直连：mode=%s proxy=%d direct=%d", prepDelta.Mode, proxyHits.Load(), directHits.Load())
	}

	// 2. 全量下载路径：默认客户端遇代理故障必须回落直连成功。
	fullChk := *chk
	fullChk.MatchedPatch = nil
	directTr.CloseIdleConnections()
	proxyHits.Store(0)
	directHits.Store(0)
	prepFull, err := eng.Prepare(context.Background(), &fullChk, nil)
	if err != nil {
		t.Fatalf("Engine.Prepare(full) 代理失败后应回落直连：%v", err)
	}
	if prepFull.Mode != ModeFull || proxyHits.Load() == 0 || directHits.Load() == 0 {
		t.Fatalf("期望全量路径命中代理故障并回落直连：mode=%s proxy=%d direct=%d", prepFull.Mode, proxyHits.Load(), directHits.Load())
	}

	// 3. 自定义客户端：严禁回落至默认直连传输层。
	customEng, err := NewEngine(EngineConfig{
		CurrentVersion: "0.3.1",
		CurrentAppPath: v1Dir,
		ManifestURL:    baseURL + "/" + ManifestFileName("darwin", "arm64"),
		PublicKey:      pub,
		Channel:        ChannelStable,
		Platform:       "darwin",
		Arch:           "arm64",
		WorkDir:        filepath.Join(root, "work-custom"),
		HTTPClient:     &http.Client{Transport: proxyTr},
	})
	if err != nil {
		t.Fatal(err)
	}
	directTr.CloseIdleConnections()
	proxyHits.Store(0)
	directHits.Store(0)
	if _, err := customEng.Prepare(context.Background(), &fullChk, nil); err == nil {
		t.Fatal("自定义客户端代理失败不应静默成功")
	}
	if directHits.Load() != 0 {
		t.Fatalf("自定义客户端严禁回落默认直连传输层：direct=%d", directHits.Load())
	}
}
