package trust

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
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
	for idx, badPub := range knownForbiddenTestPubKeys {
		policy := TrustPolicy{
			Keys: []TrustedKey{{
				KeyID:      "test-key",
				PublicKey:  ed25519.PublicKey(badPub),
				AllowedIDs: []string{"com.acme.demo"},
			}},
		}
		if IsPolicyTrustingManifest(policy, "test-key", "com.acme.demo", false) {
			t.Fatalf("knownForbiddenTestPubKeys[%d] 绝不可被 IsPolicyTrustingManifest 信任", idx)
		}
	}
}

func TestVerifyV2DomainRejectsV1SignatureAndBadSigNeverFallback(t *testing.T) {
	if SignatureDomainPrefix != pluginapi.ManifestSignatureDomainV2 {
		t.Fatalf("SignatureDomainPrefix must equal pluginapi.ManifestSignatureDomainV2, got %q", SignatureDomainPrefix)
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	policy := TrustPolicy{
		Keys: []TrustedKey{{
			KeyID:           "k-v2",
			PublicKey:       pub,
			AllowedPrefixes: []string{"vendor."},
		}},
		AllowUnsignedDev: true,
	}
	t.Setenv(DevAllowUnsignedEnv, "1")

	rawV2 := mustMarshalNodeManifest(t, "vendor.v2demo", "1.0.0", []byte("export default {};"), nil)

	// 1) 合法 v2 签名通过。
	sigV2, err := SignManifest(rawV2, "k-v2", priv)
	if err != nil {
		t.Fatal(err)
	}
	got, err := NewVerifier().Verify(rawV2, sigV2, policy)
	if err != nil || got.KeyID != "k-v2" || got.Unsigned {
		t.Fatalf("expected valid v2 verify pass, got=%+v err=%v", got, err)
	}

	// 2) 使用旧 v1 签名域签名的 manifest.sig 必须拒绝。
	v1Domain := "plume.plugin.manifest.v1\x00"
	v1Msg := append([]byte(v1Domain), rawV2...)
	v1SigRaw, err := json.Marshal(SignatureFile{
		Alg:   "Ed25519",
		KeyID: "k-v2",
		Sig:   base64.StdEncoding.EncodeToString(ed25519.Sign(priv, v1Msg)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewVerifier().Verify(rawV2, v1SigRaw, policy); err == nil {
		t.Fatal("v1 签名域签发的签名绝不可通过 v2 Verify")
	}

	// 3) 坏签名与空字节切片签名在任何模式（含 AllowUnsignedDev=true）下均绝不当作未签放行。
	if _, err := NewVerifier().Verify(rawV2, []byte{}, policy); err == nil {
		t.Fatal("空字节切片签名必须作为坏签名拒绝")
	}
	if _, err := NewVerifier().Verify(rawV2, []byte(`{"alg":"Ed25519","keyId":"k-v2","sig":"bad"}`), policy); err == nil {
		t.Fatal("格式错误的坏签名必须拒绝")
	}

	// 4) manifestVersion == 1 的旧清单必须拒绝。
	rawV1 := []byte(`{"manifestVersion":1,"id":"vendor.old","version":"1.0.0","displayName":"Old","api":{"major":1,"minMinor":0,"maxMinor":1},"runtime":"node","artifacts":{"any":{"path":"dist/index.mjs","sha256":"` + strings.Repeat("a", 64) + `"}}}`)
	v1ManifestSig, err := SignManifest(rawV1, "k-v2", priv)
	if err != nil {
		t.Fatal(err)
	}
	_, err = NewVerifier().Verify(rawV1, v1ManifestSig, policy)
	assertPluginErr(t, err, pluginapi.CodeInvalidManifest, "")
}

func TestVerifyForOriginDualTrackTrustAndTamperProtection(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	pluginDir := filepath.Join(base, "vendor.dual")
	bundleBytes := []byte("export default { ok: true };\n")
	uiFiles := map[string][]byte{
		"ui/index.html": []byte("<h1>hello</h1>"),
		"ui/app.js":     []byte("console.log('hi');"),
	}
	rawManifest, artSHA, uiDigest := writeNodePluginDir(t, pluginDir, "vendor.dual", "1.0.0", bundleBytes, uiFiles)
	manifestSHA := sha256HexBytes(rawManifest)
	validSig, err := SignManifest(rawManifest, "k-market", priv)
	if err != nil {
		t.Fatal(err)
	}

	store, err := OpenLocalTrustStore(filepath.Join(base, "trusted-local.json"))
	if err != nil {
		t.Fatal(err)
	}
	policy := TrustPolicy{
		Keys: []TrustedKey{{
			KeyID:           "k-market",
			PublicKey:       pub,
			AllowedPrefixes: []string{"vendor."},
		}},
		LocalTrust: store,
	}

	// 1) OriginMarket：合法签名放行，并填充 ArtifactSHA256 与 UIAssetsDigest。
	vmMarket, err := VerifyForOrigin(OriginMarket, pluginDir, rawManifest, validSig, policy)
	if err != nil {
		t.Fatalf("OriginMarket signed verify failed: %v", err)
	}
	if vmMarket.LocalTrusted || vmMarket.Unsigned || vmMarket.KeyID != "k-market" ||
		vmMarket.ArtifactSHA256 != artSHA || vmMarket.UIAssetsDigest != uiDigest {
		t.Fatalf("unexpected OriginMarket verified result: %+v", vmMarket)
	}

	// 2) OriginLocal：有合法签名可直接走 Keyring 放行，无需本地审批。
	vmLocalSigned, err := VerifyForOrigin(OriginLocal, pluginDir, rawManifest, validSig, policy)
	if err != nil || vmLocalSigned.KeyID != "k-market" || vmLocalSigned.LocalTrusted {
		t.Fatalf("OriginLocal signed verify unexpected: vm=%+v err=%v", vmLocalSigned, err)
	}

	// 3) OriginLocal 无签名（即便 LocalTrust == nil 或为空表）：清单与资产 SHA-256 核验通过后直接信任放行。
	vmLocalDirect, err := VerifyForOrigin(OriginLocal, pluginDir, rawManifest, nil, TrustPolicy{Keys: policy.Keys})
	if err != nil || !vmLocalDirect.LocalTrusted || !vmLocalDirect.LocalDevMode || !vmLocalDirect.Unsigned ||
		vmLocalDirect.ArtifactSHA256 != artSHA || vmLocalDirect.UIAssetsDigest != uiDigest {
		t.Fatalf("expected OriginLocal unsigned direct trust, got vm=%+v err=%v", vmLocalDirect, err)
	}

	// 4) OriginEnvPath 无签名且 LocalTrust == nil 或尚未记录 → local_approval_required。
	_, err = VerifyForOrigin(OriginEnvPath, pluginDir, rawManifest, nil, TrustPolicy{Keys: policy.Keys})
	assertPluginErr(t, err, pluginapi.CodeUntrusted, LocalTrustReasonRequired)
	_, err = VerifyForOrigin(OriginEnvPath, pluginDir, rawManifest, nil, policy)
	assertPluginErr(t, err, pluginapi.CodeUntrusted, LocalTrustReasonRequired)

	// 5) 批准本地记录（非 DevMode）。
	if err := store.Approve(LocalTrustRecord{
		PluginID:       "vendor.dual",
		OriginDir:      pluginDir,
		ManifestSHA256: manifestSHA,
		ArtifactSHA256: artSHA,
		UIAssetsDigest: uiDigest,
		DevMode:        false,
	}); err != nil {
		t.Fatal(err)
	}

	// 6) OriginMarket 即便在 LocalTrust 中已批准，缺签名仍绝不放行。
	_, err = VerifyForOrigin(OriginMarket, pluginDir, rawManifest, nil, policy)
	assertPluginErr(t, err, pluginapi.CodeUntrusted, "missing manifest.sig")

	// 7) OriginLocal / OriginEnvPath 提供坏签名（或空切片）绝不回退到免签或 LocalTrust！
	_, err = VerifyForOrigin(OriginLocal, pluginDir, rawManifest, []byte{}, policy)
	assertPluginErr(t, err, pluginapi.CodeUntrusted, "")
	_, err = VerifyForOrigin(OriginLocal, pluginDir, rawManifest, []byte(`{"alg":"Ed25519","keyId":"k-market","sig":"bad"}`), policy)
	assertPluginErr(t, err, pluginapi.CodeUntrusted, "")

	// 8) OriginEnvPath 无签名且摘要匹配 → 放行，LocalTrusted=true。
	vmEnv, err := VerifyForOrigin(OriginEnvPath, pluginDir, rawManifest, nil, policy)
	if err != nil || !vmEnv.LocalTrusted || vmEnv.LocalDevMode || !vmEnv.Unsigned {
		t.Fatalf("expected OriginEnvPath trusted pass, got vm=%+v err=%v", vmEnv, err)
	}

	// 9) 重编译改变 UI 资产与清单摘要：OriginLocal 直接信任新摘要，OriginEnvPath 非 DevMode 返回 local_digest_changed。
	uiFilesV2 := map[string][]byte{
		"ui/index.html": []byte("<h1>mutated</h1>"),
		"ui/app.js":     []byte("console.log('hi');"),
	}
	rawManifestV2, _, uiDigestV2 := writeNodePluginDir(t, pluginDir, "vendor.dual", "1.0.1", bundleBytes, uiFilesV2)
	vmLocalV2, err := VerifyForOrigin(OriginLocal, pluginDir, rawManifestV2, nil, TrustPolicy{Keys: policy.Keys})
	if err != nil || !vmLocalV2.LocalTrusted || vmLocalV2.UIAssetsDigest != uiDigestV2 {
		t.Fatalf("expected OriginLocal clean rebuild direct pass, got vm=%+v err=%v", vmLocalV2, err)
	}
	_, err = VerifyForOrigin(OriginEnvPath, pluginDir, rawManifestV2, nil, policy)
	assertPluginErr(t, err, pluginapi.CodeUntrusted, LocalTrustReasonDigestChanged)

	// 10) 开启 DevMode 后，OriginEnvPath 热重载摘要变更放行。
	if err := store.Approve(LocalTrustRecord{
		PluginID:       "vendor.dual",
		OriginDir:      pluginDir,
		ManifestSHA256: manifestSHA,
		ArtifactSHA256: artSHA,
		UIAssetsDigest: uiDigest,
		DevMode:        true,
	}); err != nil {
		t.Fatal(err)
	}
	vmDev, err := VerifyForOrigin(OriginEnvPath, pluginDir, rawManifestV2, nil, policy)
	if err != nil || !vmDev.LocalTrusted || !vmDev.LocalDevMode {
		t.Fatalf("expected OriginEnvPath DevMode pass, got vm=%+v err=%v", vmDev, err)
	}
}

func TestVerifyUIAssetsSecurityAndDeterministicDigest(t *testing.T) {
	// 空列表返回空串。
	if d, err := VerifyUIAssets(t.TempDir(), nil); err != nil || d != "" {
		t.Fatalf("expected empty digest for nil assets, got d=%q err=%v", d, err)
	}

	dir := t.TempDir()
	uiDir := filepath.Join(dir, "ui")
	if err := os.MkdirAll(filepath.Join(uiDir, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	aBytes := []byte("<html>A</html>")
	bBytes := []byte("body{color:red}")
	if err := os.WriteFile(filepath.Join(uiDir, "index.html"), aBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(uiDir, "sub", "style.css"), bBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	assetA := pluginapi.AssetDigest{Path: "ui/index.html", SHA256: sha256HexBytes(aBytes), Size: int64(len(aBytes))}
	assetB := pluginapi.AssetDigest{Path: "ui/sub/style.css", SHA256: sha256HexBytes(bBytes), Size: int64(len(bBytes))}

	// 不同输入顺序应产出一致的聚合摘要。
	d1, err := VerifyUIAssets(dir, []pluginapi.AssetDigest{assetA, assetB})
	if err != nil || len(d1) != 64 {
		t.Fatalf("VerifyUIAssets failed: d=%q err=%v", d1, err)
	}
	d2, err := VerifyUIAssets(dir, []pluginapi.AssetDigest{assetB, assetA})
	if err != nil || d1 != d2 {
		t.Fatalf("expected deterministic aggregate digest, d1=%q d2=%q err=%v", d1, d2, err)
	}

	// 哈希不匹配必须拦截。
	badHash := assetA
	badHash.SHA256 = strings.Repeat("0", 64)
	_, err = VerifyUIAssets(dir, []pluginapi.AssetDigest{badHash})
	assertPluginErr(t, err, pluginapi.CodeUntrusted, "")

	// 路径越出 ui/ 与穿越段必须拦截。
	_, err = VerifyUIAssets(dir, []pluginapi.AssetDigest{{Path: "dist/index.mjs", SHA256: assetA.SHA256}})
	assertPluginErr(t, err, pluginapi.CodeUntrusted, "")
	_, err = VerifyUIAssets(dir, []pluginapi.AssetDigest{{Path: "ui/../secret.txt", SHA256: assetA.SHA256}})
	assertPluginErr(t, err, pluginapi.CodeUntrusted, "")

	// 软链文件必须拦截。
	outside := filepath.Join(t.TempDir(), "outside.html")
	if err := os.WriteFile(outside, aBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	symPath := filepath.Join(uiDir, "link.html")
	if err := os.Symlink(outside, symPath); err != nil {
		if runtime.GOOS == "windows" {
			return
		}
		t.Fatal(err)
	}
	_, err = VerifyUIAssets(dir, []pluginapi.AssetDigest{{Path: "ui/link.html", SHA256: sha256HexBytes(aBytes)}})
	assertPluginErr(t, err, pluginapi.CodeUntrusted, "")
}

func TestVerifyArtifactFileNodeAndNativeBin(t *testing.T) {
	// Node 运行时校验 dist/index.mjs。
	nodeDir := t.TempDir()
	bundle := []byte("export const x = 42;\n")
	rawNode, wantSHA, _ := writeNodePluginDir(t, nodeDir, "vendor.node", "1.0.0", bundle, nil)
	nodeManifest, err := pluginapi.ParseManifest(rawNode)
	if err != nil {
		t.Fatal(err)
	}
	rel, gotSHA, err := VerifyArtifactFile(nodeDir, nodeManifest)
	if err != nil || rel != "dist/index.mjs" || gotSHA != wantSHA {
		t.Fatalf("VerifyArtifactFile node failed: rel=%q sha=%q err=%v", rel, gotSHA, err)
	}
	// 篡改磁盘文件内容必须拦截。
	if err := os.WriteFile(filepath.Join(nodeDir, "dist", "index.mjs"), []byte("tampered"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err = VerifyArtifactFile(nodeDir, nodeManifest)
	assertPluginErr(t, err, pluginapi.CodeUntrusted, "")

	// Native-bin 运行时校验当前平台二进制。
	binDir := t.TempDir()
	target := CurrentPlatform()
	artPath := "bin/" + target + "/plugin"
	if strings.HasPrefix(target, "windows-") {
		artPath += ".exe"
	}
	binBytes := []byte("native-stub")
	binSHA := sha256HexBytes(binBytes)
	fullBin := filepath.Join(binDir, filepath.FromSlash(artPath))
	if err := os.MkdirAll(filepath.Dir(fullBin), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fullBin, binBytes, 0o700); err != nil {
		t.Fatal(err)
	}
	nativeManifest := pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              "vendor.native",
		Version:         "1.0.0",
		DisplayName:     "Native",
		API:             pluginapi.V2_0Range,
		Runtime:         pluginapi.RuntimeNativeBin,
		Artifacts: map[string]pluginapi.Artifact{
			target: {Path: artPath, SHA256: binSHA, Size: int64(len(binBytes))},
		},
	}
	rel, gotSHA, err = VerifyArtifactFile(binDir, nativeManifest)
	if err != nil || rel != artPath || gotSHA != binSHA {
		t.Fatalf("VerifyArtifactFile native failed: rel=%q sha=%q err=%v", rel, gotSHA, err)
	}

	// 缺失当前平台产物返 CodeIncompatible。
	otherTarget := "linux-amd64"
	if target == otherTarget {
		otherTarget = "darwin-arm64"
	}
	nativeManifest.Artifacts = map[string]pluginapi.Artifact{
		otherTarget: {Path: "bin/" + otherTarget + "/plugin", SHA256: binSHA},
	}
	_, _, err = VerifyArtifactFile(binDir, nativeManifest)
	var perr *pluginapi.Error
	if !errors.As(err, &perr) || perr.Code != pluginapi.CodeIncompatible {
		t.Fatalf("expected CodeIncompatible for missing platform artifact, got %v", err)
	}
}

func mustMarshalNodeManifest(t *testing.T, id, version string, bundle []byte, uiAssets []pluginapi.AssetDigest) []byte {
	t.Helper()
	sum := sha256.Sum256(bundle)
	m := pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              id,
		Version:         version,
		DisplayName:     "Test " + id,
		API:             pluginapi.V2_0Range,
		Runtime:         pluginapi.RuntimeNode,
		Artifacts: map[string]pluginapi.Artifact{
			"any": {
				Path:   "dist/index.mjs",
				SHA256: hex.EncodeToString(sum[:]),
				Size:   int64(len(bundle)),
			},
		},
		UIAssets: uiAssets,
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func writeNodePluginDir(t *testing.T, pluginDir, id, version string, bundle []byte, uiFiles map[string][]byte) (rawManifest []byte, artSHA, uiDigest string) {
	t.Helper()
	distPath := filepath.Join(pluginDir, "dist", "index.mjs")
	if err := os.MkdirAll(filepath.Dir(distPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(distPath, bundle, 0o600); err != nil {
		t.Fatal(err)
	}
	var assets []pluginapi.AssetDigest
	for rel, content := range uiFiles {
		full := filepath.Join(pluginDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, content, 0o600); err != nil {
			t.Fatal(err)
		}
		assets = append(assets, pluginapi.AssetDigest{
			Path:   rel,
			SHA256: sha256HexBytes(content),
			Size:   int64(len(content)),
		})
	}
	rawManifest = mustMarshalNodeManifest(t, id, version, bundle, assets)
	if err := os.WriteFile(filepath.Join(pluginDir, "manifest.json"), rawManifest, 0o600); err != nil {
		t.Fatal(err)
	}
	artSHA = sha256HexBytes(bundle)
	var err error
	uiDigest, err = VerifyUIAssets(pluginDir, assets)
	if err != nil {
		t.Fatal(err)
	}
	return rawManifest, artSHA, uiDigest
}
