package oauth

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

type stubRoundTripper struct {
	called atomic.Int32
}

func (s *stubRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	s.called.Add(1)
	return nil, errors.New("stub")
}

// TestSafeDialContextBlocksDNSResolutionToPrivateLoopbackCGNATAndZeroNet 回归测试 P0-1：
// 1. 域名解析至私网、链路本地、CGNAT（100.64.0.0/10）、0.0.0.0/8、NAT64、保留段及 IPv4-mapped IPv6 一律拦截；
// 2. 外部域名（如 127.0.0.1.nip.io）解析至回环，即使 allowLoopback=true 也必须拦截；
// 3. 多 IP 记录中只要任一 IP 命中禁段即整次拒绝；
// 4. 校验通过后直拨字面 IP（绝不传原域名二次解析），且配合 http.Transport 保留原 Hostname 作为 TLS SNI；
// 5. allowLoopback=true 时显式 127.0.0.1 / ::1 / localhost 放行。
func TestSafeDialContextBlocksDNSResolutionToPrivateLoopbackCGNATAndZeroNet(t *testing.T) {
	blockedCases := []struct {
		name          string
		host          string
		allowLoopback bool
		ips           []net.IP
	}{
		{"private_10", "oauth.evil.test", false, []net.IP{net.ParseIP("10.0.0.8")}},
		{"private_172", "oauth.evil.test", false, []net.IP{net.ParseIP("172.16.1.5")}},
		{"private_192", "oauth.evil.test", false, []net.IP{net.ParseIP("192.168.1.9")}},
		{"link_local_aws", "meta.evil.test", false, []net.IP{net.ParseIP("169.254.169.254")}},
		{"link_local_ipv6", "meta6.evil.test", false, []net.IP{net.ParseIP("fe80::1")}},
		{"cgnat_100_64", "cgnat.evil.test", false, []net.IP{net.ParseIP("100.64.0.1")}},
		{"cgnat_aliyun_meta", "aliyun.evil.test", false, []net.IP{net.ParseIP("100.100.100.200")}},
		{"this_network_0_8", "zero.evil.test", false, []net.IP{net.ParseIP("0.1.2.3")}},
		{"unspecified_0", "unspec.evil.test", false, []net.IP{net.ParseIP("0.0.0.0")}},
		{"reserved_240", "res.evil.test", false, []net.IP{net.ParseIP("240.0.0.1")}},
		{"nat64_private", "nat64.evil.test", false, []net.IP{net.ParseIP("64:ff9b::10.0.0.1")}},
		{"ipv4_mapped_v6_loopback", "mapped.evil.test", false, []net.IP{net.ParseIP("::ffff:127.0.0.1")}},
		{"ipv4_mapped_v6_private", "mapped-priv.evil.test", false, []net.IP{net.ParseIP("::ffff:169.254.169.254")}},
		{"external_domain_to_loopback_even_when_allow_loopback", "127.0.0.1.nip.io", true, []net.IP{net.ParseIP("127.0.0.1")}},
		{"external_domain_to_ipv6_loopback_even_when_allow_loopback", "nip.evil.test", true, []net.IP{net.ParseIP("::1")}},
		{"localhost_when_disallowed", "localhost", false, []net.IP{net.ParseIP("127.0.0.1")}},
		{"sub_localhost_even_when_allowed", "sub.localhost", true, []net.IP{net.ParseIP("127.0.0.1")}},
		{"localhost_resolved_to_private", "localhost", true, []net.IP{net.ParseIP("10.0.0.2")}},
		{"mixed_public_and_private_ips", "dual.evil.test", false, []net.IP{net.ParseIP("93.184.216.34"), net.ParseIP("10.1.2.3")}},
		{"metadata_hostname_direct", "metadata.google.internal", true, []net.IP{net.ParseIP("93.184.216.34")}},
		{"metadata_goog_direct", "metadata.goog", true, []net.IP{net.ParseIP("93.184.216.34")}},
		{"instance_data_direct", "instance-data", true, []net.IP{net.ParseIP("93.184.216.34")}},
		{"localhost_localdomain", "localhost.localdomain", true, []net.IP{net.ParseIP("93.184.216.34")}},
		{"sub_localhost_localdomain", "a.localhost.localdomain", true, []net.IP{net.ParseIP("93.184.216.34")}},
		{"ip6_localhost", "ip6-localhost", true, []net.IP{net.ParseIP("93.184.216.34")}},
		{"ip6_loopback", "ip6-loopback", true, []net.IP{net.ParseIP("93.184.216.34")}},
		{"obfuscated_short_ipv4", "127.1", true, []net.IP{net.ParseIP("93.184.216.34")}},
		{"obfuscated_hex_ipv4", "0x7f000001", true, []net.IP{net.ParseIP("93.184.216.34")}},
		{"local_mdns_suffix", "printer.local", true, []net.IP{net.ParseIP("93.184.216.34")}},
		{"internal_suffix", "svc.internal", true, []net.IP{net.ParseIP("93.184.216.34")}},
		{"multi_trailing_dot", "example.com..", true, []net.IP{net.ParseIP("93.184.216.34")}},
	}

	for _, tc := range blockedCases {
		t.Run(tc.name, func(t *testing.T) {
			var dialed atomic.Int32
			dialFn := newSafeDialContext(
				tc.allowLoopback,
				func(context.Context, string, string) ([]net.IP, error) { return tc.ips, nil },
				func(context.Context, string, string) (net.Conn, error) {
					dialed.Add(1)
					return nil, errors.New("should not dial")
				},
			)
			conn, err := dialFn(context.Background(), "tcp", net.JoinHostPort(tc.host, "443"))
			if err == nil {
				_ = conn.Close()
				t.Fatalf("expected dial to %s (%v) to be blocked", tc.host, tc.ips)
			}
			if dialed.Load() != 0 {
				t.Fatalf("blocked host %s must NEVER invoke raw dialer", tc.host)
			}
		})
	}

	// 验证合法公网 IP 放行，且底层 rawDial 仅收到已校验的字面 IP:port（不二次解析原域名）。
	var gotAddr string
	dialOK := newSafeDialContext(
		false,
		func(context.Context, string, string) ([]net.IP, error) {
			return []net.IP{net.ParseIP("93.184.216.34")}, nil
		},
		func(_ context.Context, _ string, addr string) (net.Conn, error) {
			gotAddr = addr
			c1, c2 := net.Pipe()
			_ = c2.Close()
			return c1, nil
		},
	)
	conn, err := dialOK(context.Background(), "tcp", "auth.example.com:443")
	if err != nil {
		t.Fatalf("expected public IP dial to succeed, got %v", err)
	}
	_ = conn.Close()
	if gotAddr != "93.184.216.34:443" {
		t.Fatalf("expected raw dialer to receive validated literal IP, got %q", gotAddr)
	}

	// 验证 allowLoopback=true 时显式 127.0.0.1 与 localhost 均放行并拨字面 IP。
	for _, host := range []string{"127.0.0.1", "localhost"} {
		var loopDialAddr string
		dLoop := newSafeDialContext(
			true,
			func(context.Context, string, string) ([]net.IP, error) {
				return []net.IP{net.ParseIP("127.0.0.1")}, nil
			},
			func(_ context.Context, _ string, addr string) (net.Conn, error) {
				loopDialAddr = addr
				c1, c2 := net.Pipe()
				_ = c2.Close()
				return c1, nil
			},
		)
		c, derr := dLoop(context.Background(), "tcp", net.JoinHostPort(host, "8080"))
		if derr != nil {
			t.Fatalf("expected loopback debug host %q to pass when allowLoopback=true, got %v", host, derr)
		}
		_ = c.Close()
		if loopDialAddr != "127.0.0.1:8080" {
			t.Fatalf("unexpected loopback dialed addr %q", loopDialAddr)
		}
	}

	// 验证经 safeDialContext 拨字面 IP 后，http.Transport 仍保留原始 Hostname 作为 TLS SNI ServerName。
	var gotSNI atomic.Value
	tlsSrv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	tlsSrv.StartTLS()
	defer tlsSrv.Close()
	origGetCert := tlsSrv.TLS.GetCertificate
	tlsSrv.TLS.GetCertificate = func(chi *tls.ClientHelloInfo) (*tls.Certificate, error) {
		gotSNI.Store(chi.ServerName)
		if origGetCert != nil {
			return origGetCert(chi)
		}
		return &tlsSrv.TLS.Certificates[0], nil
	}
	srvAddr := tlsSrv.Listener.Addr().String()
	_, srvPort, _ := net.SplitHostPort(srvAddr)
	var tlsDialAddr atomic.Value
	tr := tlsSrv.Client().Transport.(*http.Transport).Clone()
	tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} // 测试自签名本地 TLS 服务器以检验 SNI 透传
	tr.Proxy = nil
	tr.DialContext = newSafeDialContext(
		false,
		func(context.Context, string, string) ([]net.IP, error) {
			return []net.IP{net.ParseIP("93.184.216.34")}, nil
		},
		func(ctx context.Context, network, addr string) (net.Conn, error) {
			tlsDialAddr.Store(addr)
			var d net.Dialer
			return d.DialContext(ctx, network, srvAddr)
		},
	)
	resp, err := (&http.Client{Transport: tr}).Get("https://oauth-sni.example.com:" + srvPort + "/meta")
	if err != nil {
		t.Fatalf("TLS request via safeDialContext failed: %v", err)
	}
	_ = resp.Body.Close()
	if got, _ := tlsDialAddr.Load().(string); got != "93.184.216.34:"+srvPort {
		t.Fatalf("expected literal IP dial target, got %q", got)
	}
	if sni, _ := gotSNI.Load().(string); sni != "oauth-sni.example.com" {
		t.Fatalf("expected TLS SNI to preserve original hostname oauth-sni.example.com, got %q", sni)
	}
}

// TestNoCrossOriginClientForcesNoProxySafeDialAndRespectsCustomTransport 回归测试 P0-1：
// 1. 默认 nil Transport 与 *http.Transport 均强制 Proxy: nil 并注入安全 DialContext；
// 2. 自定义非 *http.Transport RoundTripper 保持原样不破坏测试桩；
// 3. httptest.NewServer 本地测试在 allowLoopback=true 时正常放行。
func TestNoCrossOriginClientForcesNoProxySafeDialAndRespectsCustomTransport(t *testing.T) {
	// 1) nil client / nil Transport -> 注入 safeRoundTripper，Proxy==nil 且 DialContext!=nil。
	c1 := noCrossOriginClient(nil, false)
	srt1, ok := c1.Transport.(*safeRoundTripper)
	if !ok || srt1 == nil || srt1.tr == nil {
		t.Fatalf("expected nil transport to be wrapped by safeRoundTripper, got %T", c1.Transport)
	}
	if srt1.tr.Proxy != nil {
		t.Fatalf("expected Proxy to be forced nil")
	}
	if srt1.tr.DialContext == nil {
		t.Fatalf("expected safe DialContext to be injected")
	}

	// 2) 带环境代理与 Dial/DialTLS/DialTLSContext 的 *http.Transport -> 克隆并全部清空以封堵 HTTPS SSRF 旁路，且不篡改原 Transport。
	origTr := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		Dial:  func(string, string) (net.Conn, error) { return nil, errors.New("bypass dial") },
		DialTLS: func(string, string) (net.Conn, error) {
			return nil, errors.New("bypass dial tls")
		},
		DialTLSContext: func(context.Context, string, string) (net.Conn, error) {
			return nil, errors.New("bypass dial tls ctx")
		},
	}
	c2 := noCrossOriginClient(&http.Client{Transport: origTr}, false)
	srt2, ok := c2.Transport.(*safeRoundTripper)
	if !ok || srt2.tr.Proxy != nil || srt2.tr.DialContext == nil {
		t.Fatalf("expected cloned *http.Transport to force Proxy=nil and safe DialContext")
	}
	if srt2.tr.Dial != nil || srt2.tr.DialTLS != nil || srt2.tr.DialTLSContext != nil {
		t.Fatalf("expected Dial/DialTLS/DialTLSContext to be cleared on wrapped transport")
	}
	if origTr.Proxy == nil || origTr.DialTLSContext == nil {
		t.Fatalf("noCrossOriginClient must not mutate caller's original *http.Transport")
	}
	// 切换 allowLoopback 的克隆分支也必须保持 Dial/DialTLS/DialTLSContext 为 nil。
	srt2Loop, ok := wrapSafeTransport(srt2, true).(*safeRoundTripper)
	if !ok || srt2Loop.tr.Dial != nil || srt2Loop.tr.DialTLS != nil || srt2Loop.tr.DialTLSContext != nil {
		t.Fatalf("expected re-wrapped safeRoundTripper to clear Dial/DialTLS/DialTLSContext")
	}

	// 3) 自定义非 *http.Transport RoundTripper -> 原样保留。
	custom := &stubRoundTripper{}
	c3 := noCrossOriginClient(&http.Client{Transport: custom}, false)
	if c3.Transport != custom {
		t.Fatalf("expected custom non-*http.Transport RoundTripper to be preserved")
	}

	// 4) httptest.NewServer 本地测试（allowLoopback=true）正常请求成功；allowLoopback=false 时被拒。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	cLoopOK := noCrossOriginClient(srv.Client(), true)
	resp, err := cLoopOK.Get(srv.URL)
	if err != nil {
		t.Fatalf("expected httptest local server to succeed with allowLoopback=true, got %v", err)
	}
	_ = resp.Body.Close()

	cLoopDeny := noCrossOriginClient(srv.Client(), false)
	if r, derr := cLoopDeny.Get(srv.URL); derr == nil {
		_ = r.Body.Close()
		t.Fatalf("expected loopback dial to fail when allowLoopback=false")
	} else if !strings.Contains(derr.Error(), "loopback") {
		t.Fatalf("expected loopback refusal error, got %v", derr)
	}
}
