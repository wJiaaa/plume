package trust

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReleasePolicyRejectsTestVectorKeysAndProtectsRevocations(t *testing.T) {
	pol := ReleasePolicy()
	if pol.AllowUnsignedDev {
		t.Fatal("正式发行策略默认绝不可开启 AllowUnsignedDev")
	}
	for _, k := range pol.Keys {
		if IsKnownInsecureTestKey(k.PublicKey) {
			t.Fatalf("安全违规：正式发行 keyring 禁止包含公开测试向量公钥 %s", k.KeyID)
		}
	}

	// 核查仓库 mygo.json 同样禁止包含已知公开测试向量公钥（P0-1 回归门禁）。
	mygoRaw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "mygo.json"))
	if err != nil {
		t.Fatalf("读取根目录 mygo.json 失败：%v", err)
	}
	if strings.Contains(string(mygoRaw), "11qYAYKxCrfVS/7TyWQHOg7hcvPapiMlrwIaaPcHURo=") {
		t.Fatal("安全违规：mygo.json 严禁硬编码 RFC 8032 公开测试向量公钥")
	}

	// 验证 ParseKeyringJSON 拒绝 RFC 8032 测试公钥。
	rfcJSON, _ := json.Marshal(KeyringFile{
		Version: 1,
		Keys: []KeyringEntry{{
			KeyID:           "rfc-test",
			PublicKeyBase64: "11qYAYKxCrfVS/7TyWQHOg7hcvPapiMlrwIaaPcHURo=",
			AllowedPrefixes: []string{"com.plume."},
		}},
	})
	if _, err := ParseKeyringJSON(rfcJSON); err == nil {
		t.Fatal("ParseKeyringJSON 必须拒绝已知公开测试向量公钥")
	}

	// 验证 MergeKeyring：
	// 1) 不可复活已吊销 KeyID；
	// 2) 不可换用新 KeyID 复活已吊销公钥字节；
	// 3) 不可覆盖内置活跃 KeyID 的公钥或扩大授权前缀。
	pubRevoked, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubActive, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubEvil, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubPartner, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	base := []TrustedKey{
		{
			KeyID:           "revoked-old",
			PublicKey:       pubRevoked,
			AllowedPrefixes: []string{"com.plume."},
			Revoked:         true,
		},
		{
			KeyID:           "active-official",
			PublicKey:       pubActive,
			AllowedPrefixes: []string{"com.plume."},
			Revoked:         false,
		},
	}
	extraJSON, err := json.Marshal(KeyringFile{
		Version: 1,
		Keys: []KeyringEntry{
			{
				KeyID:           "revoked-old",
				PublicKeyBase64: base64.StdEncoding.EncodeToString(pubRevoked),
				AllowedPrefixes: []string{"com.plume."},
				Revoked:         false,
			},
			{
				KeyID:           "renamed-revoked-bypass",
				PublicKeyBase64: base64.StdEncoding.EncodeToString(pubRevoked),
				AllowedPrefixes: []string{"com.plume."},
				Revoked:         false,
			},
			{
				KeyID:           "active-official",
				PublicKeyBase64: base64.StdEncoding.EncodeToString(pubEvil),
				AllowedPrefixes: []string{"com."},
				Revoked:         false,
			},
			{
				KeyID:           "partner-new",
				PublicKeyBase64: base64.StdEncoding.EncodeToString(pubPartner),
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
	if len(merged) != 3 {
		t.Fatalf("合并后期望 3 条（2 内置 + 1 合法新增，换名吊销公钥必被拦截），got=%d", len(merged))
	}
	if !merged[0].Revoked {
		t.Fatal("安全违规：外部 keyring 配置复活了内置已吊销密钥")
	}
	if !bytes.Equal(merged[1].PublicKey, pubActive) || len(merged[1].AllowedPrefixes) != 1 || merged[1].AllowedPrefixes[0] != "com.plume." {
		t.Fatalf("安全违规：外部 keyring 篡改了内置活跃 KeyID 的公钥或权限范围：%+v", merged[1])
	}
	if merged[2].KeyID != "partner-new" || merged[2].Revoked {
		t.Fatalf("新增伙伴公钥未正确合并：%+v", merged[2])
	}
}
