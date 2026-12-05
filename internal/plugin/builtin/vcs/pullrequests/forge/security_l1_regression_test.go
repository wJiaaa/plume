// security_l1_regression_test.go 回归验证 [L1-12] 非同源头像禁代理直连、特殊 IPv4/IPv6 SSRF 地址段与 ValidateAvatarURL 凭据/端口校验。
package forge

import (
	"errors"
	"net/netip"
	"testing"
)

func TestL112_AvatarProxyDisabledSpecialCIDRsAndURLStrictValidation(t *testing.T) {
	// 1. 非同源头像必须禁用代理直连（Proxy == nil）；同源实例允许保留环境代理。
	trNonSame := newAvatarTransport(false, defaultLookupIP)
	if trNonSame.Proxy != nil {
		t.Fatal("非同源头像必须设置 Proxy: nil 禁用代理直连")
	}
	trSame := newAvatarTransport(true, defaultLookupIP)
	if trSame.Proxy == nil {
		t.Fatal("同源配置实例头像可保留系统代理解析")
	}

	// 2. isBlockedPrivateAddr 补全 IPv6 NAT64 / 6to4 / Teredo 及 IPv4 240.0.0.0/4、198.18.0.0/15。
	mustBlockIPs := []string{
		"64:ff9b::127.0.0.1",
		"64:ff9b::1",
		"64:ff9b:1::10.0.0.1",
		"2002:7f00:1::1",
		"2002:c0a8:101::1",
		"2001:0000:4136:e378:8000:63bf:3fff:fdd2",
		"240.0.0.1",
		"255.255.255.255",
		"198.18.0.1",
		"198.19.255.254",
		"::ffff:198.18.0.1",
		"100.64.0.1",
		"169.254.169.254",
		"127.0.0.1",
	}
	for _, raw := range mustBlockIPs {
		addr := netip.MustParseAddr(raw)
		if !isBlockedPrivateAddr(addr) {
			t.Errorf("特殊/私网/隧道 IP %s 必须被 isBlockedPrivateAddr 阻断", raw)
		}
	}
	for _, raw := range []string{"140.82.121.4", "2606:4700:4700::1111"} {
		if isBlockedPrivateAddr(netip.MustParseAddr(raw)) {
			t.Errorf("正常公网 IP %s 不应被误拦截", raw)
		}
	}

	// 3. ValidateAvatarURL 拒绝 u.User != nil 与非标准端口。
	badURLs := []struct {
		raw  string
		inst string
	}{
		{"https://user:pass@avatars.githubusercontent.com/u/1", "https://github.com"},
		{"https://user@git.corp.local/uploads/a.png", "https://git.corp.local"},
		{"https://avatars.githubusercontent.com:8443/u/1", "https://github.com"},
		{"https://github.com:22/u/1", "https://github.com"},
		{"http://avatars.githubusercontent.com:80/u/1", "https://github.com"},
		{"http://git.corp.local:8080/a.png", "http://git.corp.local"},
		{"https://git.corp.local:8443/a.png", "https://git.corp.local"},
	}
	for _, tc := range badURLs {
		if _, _, err := ValidateAvatarURL(tc.raw, tc.inst); !errors.Is(err, ErrAvatarOriginBlocked) {
			t.Errorf("ValidateAvatarURL(%q, %q) 应被拒绝，got=%v", tc.raw, tc.inst, err)
		}
	}

	// 合法端口放行：https 默认/443，同源 http 默认/80。
	if same, _, err := ValidateAvatarURL("https://avatars.githubusercontent.com:443/u/1", "https://github.com"); err != nil || same {
		t.Fatalf("合法 443 公共头像应放行：same=%v err=%v", same, err)
	}
	if same, _, err := ValidateAvatarURL("http://git.corp.local:80/uploads/a.png", "http://git.corp.local"); err != nil || !same {
		t.Fatalf("合法同源 http:80 头像应放行：same=%v err=%v", same, err)
	}
}
