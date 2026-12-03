package trust

import "testing"

func TestSignatureTrailingJunkAndPrefixBoundary(t *testing.T) {
	junk := []byte(`{"alg":"Ed25519","keyId":"k1","sig":"AAAA"} JUNK`)
	if _, err := parseStrictSignatureFile(junk); err == nil {
		t.Fatal("签名文件末尾非法垃圾文本应被拒绝")
	}

	key := TrustedKey{AllowedPrefixes: []string{"com.acme"}}
	if !key.allowsPluginID("com.acme.demo") {
		t.Fatal("com.acme 应允许 com.acme.demo")
	}
	if key.allowsPluginID("com.acmeevil.plugin") {
		t.Fatal("com.acme 不应越权匹配 com.acmeevil.plugin")
	}
}
