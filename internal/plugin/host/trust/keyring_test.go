package trust

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"testing"
)

func TestReleasePolicyAndRevocationMergeDiscipline(t *testing.T) {
	pol := ReleasePolicy()
	if pol.AllowUnsignedDev {
		t.Fatal("正式发行策略默认绝不可开启 AllowUnsignedDev")
	}
	if len(pol.Keys) == 0 {
		t.Fatal("正式发行策略必须内置官方 Ed25519 公钥表")
	}
	for _, k := range pol.Keys {
		if len(k.PublicKey) != ed25519.PublicKeySize {
			t.Fatalf("内置公钥长度错误：%s len=%d", k.KeyID, len(k.PublicKey))
		}
	}

	// 验证外部配置不可复活已吊销密钥。
	pubA, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubB, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	base := []TrustedKey{{
		KeyID:           "revoked-old",
		PublicKey:       pubA,
		AllowedPrefixes: []string{"plume."},
		Revoked:         true,
	}}
	extraJSON, err := json.Marshal(KeyringFile{
		Version: 1,
		Keys: []KeyringEntry{
			{
				KeyID:           "revoked-old",
				PublicKeyBase64: base64.StdEncoding.EncodeToString(pubA),
				AllowedPrefixes: []string{"plume."},
				Revoked:         false,
			},
			{
				KeyID:           "partner-new",
				PublicKeyBase64: base64.StdEncoding.EncodeToString(pubB),
				AllowedPrefixes: []string{"com.partner."},
				Revoked:         false,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	extra, err := ParseKeyringJSON(extraJSON)
	if err != nil {
		t.Fatalf("ParseKeyringJSON 失败：%v", err)
	}
	merged := MergeKeyring(base, extra)
	if len(merged) != 2 {
		t.Fatalf("合并后期望 2 条公钥，got=%d", len(merged))
	}
	if !merged[0].Revoked {
		t.Fatal("安全违规：外部 keyring 配置复活了内置已吊销密钥")
	}
	if merged[1].KeyID != "partner-new" || merged[1].Revoked {
		t.Fatalf("新增伙伴公钥未正确合并：%+v", merged[1])
	}
}
