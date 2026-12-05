package trust

import (
	"crypto/ed25519"
	"os"
	"testing"
)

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

func TestL115_IsPolicyTrustingManifestRejectsKnownInsecureTestKeys(t *testing.T) {
	_ = os.Setenv(DevAllowUnsignedEnv, "0")
	for idx, badPub := range knownInsecureTestPublicKeys {
		policy := TrustPolicy{
			Keys: []TrustedKey{{
				KeyID:      "test-key",
				PublicKey:  ed25519.PublicKey(badPub),
				AllowedIDs: []string{"com.acme.demo"},
			}},
		}
		if IsPolicyTrustingManifest(policy, "test-key", "com.acme.demo", false) {
			t.Fatalf("knownInsecureTestPublicKeys[%d] 绝不可被 IsPolicyTrustingManifest 信任", idx)
		}
	}
}
