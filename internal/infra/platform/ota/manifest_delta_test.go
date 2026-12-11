package ota

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSemVerAndAntiDowngrade(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.1.0", "0.1.1", -1},
		{"v0.1.1", "0.1.0", 1},
		{"1.2.3", "1.2.3", 0},
		{"1.2.3-beta.1", "1.2.3", -1},
		{"1.2.3-beta.2", "1.2.3-beta.10", -1},
		{"1.2.3-alpha", "1.2.3-beta", -1},
		{"1.2.3+build1", "1.2.3+build2", 0},
		{"2.0.0", "1.9.9", 1},
	}
	for _, tc := range cases {
		got, err := CompareSemVer(tc.a, tc.b)
		if err != nil {
			t.Fatalf("CompareSemVer(%q, %q) unexpected error: %v", tc.a, tc.b, err)
		}
		if got != tc.want {
			t.Fatalf("CompareSemVer(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}

	if hasUp, err := CheckUpgradeVersion("0.2.0", "0.1.9", false); err == nil || !errors.Is(err, ErrDowngradeRejected) || hasUp {
		t.Fatalf("降级版本必须被拒绝，got hasUp=%v err=%v", hasUp, err)
	}
	if hasUp, err := CheckUpgradeVersion("0.2.0", "0.1.9", true); err != nil || !hasUp {
		t.Fatalf("显式允许降级时应放行，got hasUp=%v err=%v", hasUp, err)
	}
	if hasUp, err := CheckUpgradeVersion("0.2.0", "0.2.0", false); err != nil || hasUp {
		t.Fatalf("同版本不应判定为有更新，got hasUp=%v err=%v", hasUp, err)
	}
	if hasUp, err := CheckUpgradeVersion("0.2.0", "0.2.1", false); err != nil || !hasUp {
		t.Fatalf("更高版本应判定为有更新，got hasUp=%v err=%v", hasUp, err)
	}
}

func TestManifestAndArtifactDualSignatureSecurity(t *testing.T) {
	pub, priv, _, _, err := GenerateKeyPair()
	if err != nil {
		t.Fatalf("GenerateKeyPair failed: %v", err)
	}

	// 严禁接受 RFC 8032 测试公钥或全零公钥。
	if _, err := ParsePublicKey("11qYAYKxCrfVS/7TyWQHOg7hcvPapiMlrwIaaPcHURo="); !errors.Is(err, ErrInsecurePublicKey) {
		t.Fatalf("必须拒绝 RFC 8032 测试公钥，got=%v", err)
	}
	zeroPub := base64.StdEncoding.EncodeToString(make([]byte, ed25519.PublicKeySize))
	if _, err := ParsePublicKey(zeroPub); !errors.Is(err, ErrInsecurePublicKey) {
		t.Fatalf("必须拒绝全零退化公钥，got=%v", err)
	}

	// 未注入 ldflags 时开发态默认安全禁用；明文 HTTP 远端端点同样必须禁用。
	if EmbeddedConfig().Enabled() {
		t.Fatal("默认未注入构建参数时 EmbeddedConfig().Enabled() 必须为 false")
	}
	pubB64 := base64.StdEncoding.EncodeToString(pub)
	if (BuildConfig{FeedURL: "http://example.com/update.json", PublicKeyB64: pubB64}).Enabled() {
		t.Fatal("明文 http:// 远端端点必须使 BuildConfig.Enabled() 返回 false")
	}
	if !(BuildConfig{FeedURL: "https://example.com/update.json", PublicKeyB64: pubB64}).Enabled() {
		t.Fatal("合法 https 端点与正式公钥应使 BuildConfig.Enabled() 返回 true")
	}

	tmpDir := t.TempDir()
	artPath := filepath.Join(tmpDir, "artifact.bin")
	origBytes := []byte("plume-signed-release-artifact-payload-v0.1.1")
	if err := os.WriteFile(artPath, origBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	artSHA, artSize, err := FileSHA256(artPath)
	if err != nil {
		t.Fatal(err)
	}
	artSig, err := SignDigest(priv, artSHA)
	if err != nil {
		t.Fatal(err)
	}

	manifest := UpdateManifest{
		SchemaVersion: ManifestSchemaVersion,
		Version:       "0.1.1",
		Channel:       ChannelStable,
		Platform:      "darwin",
		Arch:          "arm64",
		PublishedAt:   time.Now().UTC().Format(time.RFC3339),
		ReleaseNotes:  "Bug fixes",
		Full: FullAsset{
			URL:       "https://example.com/plume-0.1.1-darwin-arm64.tar.zst",
			Size:      artSize,
			SHA256:    artSHA,
			Signature: artSig,
			Format:    FormatTarZstd,
		},
	}
	if err := SignManifest(&manifest, priv); err != nil {
		t.Fatalf("SignManifest failed: %v", err)
	}
	if err := VerifyManifest(&manifest, pub); err != nil {
		t.Fatalf("VerifyManifest failed on valid manifest: %v", err)
	}
	if _, err := VerifyFileIntegrity(artPath, artSHA, artSig, pub); err != nil {
		t.Fatalf("VerifyFileIntegrity failed on valid artifact: %v", err)
	}

	// 篡改清单任意字段（如 ReleaseNotes 改 1 字节）必须被验签拒绝。
	tamperedManifest := manifest
	tamperedManifest.ReleaseNotes = "Bug fixez"
	if err := VerifyManifest(&tamperedManifest, pub); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("篡改清单 1 字节必须拒绝，got=%v", err)
	}

	// 篡改产物文件 1 字节必须被摘要校验拒绝。
	corruptBytes := append([]byte(nil), origBytes...)
	corruptBytes[len(corruptBytes)-1] ^= 0x01
	if err := os.WriteFile(artPath, corruptBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyFileIntegrity(artPath, artSHA, artSig, pub); !errors.Is(err, ErrDigestMismatch) {
		t.Fatalf("篡改产物 1 字节必须触发摘要错误，got=%v", err)
	}

	// 用伪造密钥签名或修改签名 1 字节必须被拒绝。
	otherPub, _, _, _, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyDigest(otherPub, artSHA, artSig); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("不同公钥验签必须拒绝，got=%v", err)
	}
}

func TestDeterministicBaselineHashAndArchiveSafety(t *testing.T) {
	dirA := t.TempDir()
	dirB := t.TempDir()

	// 在两个目录以不同顺序、不同时间戳写入相同业务树，并在 dirB 混入 .DS_Store 与 .old/.prev 瞬态杂项。
	filesA := map[string]struct {
		data string
		mode os.FileMode
	}{
		"Contents/Info.plist":   {"<plist>v0.1.0</plist>", 0o644},
		"Contents/MacOS/Plume":  {"#!/bin/sh\necho plume\n", 0o755},
		"Contents/MacOS/helper": {"binary-helper", 0o755},
	}
	for rel, spec := range filesA {
		pA := filepath.Join(dirA, filepath.FromSlash(rel))
		pB := filepath.Join(dirB, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(pA), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(pB), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(pA, []byte(spec.data), spec.mode); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(pB, []byte(spec.data), spec.mode); err != nil {
			t.Fatal(err)
		}
		oldTime := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
		newTime := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
		_ = os.Chtimes(pA, oldTime, oldTime)
		_ = os.Chtimes(pB, newTime, newTime)
	}
	if err := os.WriteFile(filepath.Join(dirB, ".DS_Store"), []byte("mac-junk"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirB, "Contents", "MacOS", "Plume.old"), []byte("stale"), 0o755); err != nil {
		t.Fatal(err)
	}

	hashA, err := ComputeBaselineHash(dirA)
	if err != nil {
		t.Fatalf("ComputeBaselineHash(dirA) failed: %v", err)
	}
	hashB, err := ComputeBaselineHash(dirB)
	if err != nil {
		t.Fatalf("ComputeBaselineHash(dirB) failed: %v", err)
	}
	if hashA.SHA256 != hashB.SHA256 || hashA.Size != hashB.Size {
		t.Fatalf("跨目录确定性基线哈希不一致: A=%+v B=%+v", hashA, hashB)
	}

	// 单文件二进制即使重命名也保持基线哈希一致（支持用户重命名 AppImage）。
	bin1 := filepath.Join(t.TempDir(), "Plume-0.1.0.AppImage")
	bin2 := filepath.Join(t.TempDir(), "my-plume.AppImage")
	payload := []byte("ELF-mock-appimage-content-1234567890")
	if err := os.WriteFile(bin1, payload, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin2, payload, 0o755); err != nil {
		t.Fatal(err)
	}
	h1, err := ComputeBaselineHash(bin1)
	if err != nil {
		t.Fatal(err)
	}
	h2, err := ComputeBaselineHash(bin2)
	if err != nil {
		t.Fatal(err)
	}
	if h1.SHA256 != h2.SHA256 {
		t.Fatalf("单二进制重命名后基线哈希不一致: %s vs %s", h1.SHA256, h2.SHA256)
	}

	// 验证 .tar.zst 打包与解包往返一致性。
	zstPath := filepath.Join(t.TempDir(), "bundle.tar.zst")
	canonRes, compRes, err := WriteDeterministicTarZstdFile(dirA, zstPath)
	if err != nil {
		t.Fatalf("WriteDeterministicTarZstdFile failed: %v", err)
	}
	if canonRes.SHA256 != hashA.SHA256 || compRes.Size <= 0 {
		t.Fatalf("tar.zst 规范摘要与 ComputeBaselineHash 不一致: %+v vs %+v", canonRes, hashA)
	}
	outDir := filepath.Join(t.TempDir(), "extracted")
	if _, err := ExtractPackage(zstPath, FormatTarZstd, outDir); err != nil {
		t.Fatalf("ExtractPackage failed: %v", err)
	}
	extractedHash, err := ComputeBaselineHash(outDir)
	if err != nil {
		t.Fatal(err)
	}
	if extractedHash.SHA256 != hashA.SHA256 {
		t.Fatalf("解包后目录基线哈希与原目录不一致: %s vs %s", extractedHash.SHA256, hashA.SHA256)
	}
}

func TestDeltaCreateAndApplyByteExactAndHighCompression(t *testing.T) {
	// 构造 4 MiB 近似真实二进制：随机不可压缩代码段 + 局部函数插入与整体地址偏移重定位。
	const size = 4 << 20
	rng := rand.New(rand.NewPCG(20261211, 17))
	oldData := make([]byte, size)
	for i := range oldData {
		oldData[i] = byte(rng.Uint32())
	}

	// 模拟常规迭代：头部少量修改 + 中段插入 4 KiB 新代码 + 后段每 256 字节处 4 字节相对地址偏移 +4096。
	newData := make([]byte, 0, size+4096)
	newData = append(newData, oldData[:size/2]...)
	newData[1024] ^= 0x5A
	newData[2048] = 0xEE
	inserted := make([]byte, 4096)
	for i := range inserted {
		inserted[i] = byte(rng.Uint32())
	}
	newData = append(newData, inserted...)
	tail := append([]byte(nil), oldData[size/2:]...)
	for off := 0; off+4 < len(tail); off += 256 {
		tail[off] += 0x10
	}
	newData = append(newData, tail...)

	var patchBuf bytes.Buffer
	meta, err := CreatePatch(oldData, newData, &patchBuf)
	if err != nil {
		t.Fatalf("CreatePatch failed: %v", err)
	}

	// 验证对不可压缩模拟二进制，补丁体积也比原体积缩减 >= 90%。
	ratio := float64(meta.PatchSize) / float64(len(newData))
	if ratio > 0.10 {
		t.Fatalf("差分补丁压缩率未达预期: patch=%d new=%d (ratio=%.2f%%)", meta.PatchSize, len(newData), ratio*100)
	}

	var restored bytes.Buffer
	gotSHA, gotSize, err := ApplyPatch(
		context.Background(),
		bytes.NewReader(oldData),
		int64(len(oldData)),
		bytes.NewReader(patchBuf.Bytes()),
		int64(patchBuf.Len()),
		&restored,
	)
	if err != nil {
		t.Fatalf("ApplyPatch failed: %v", err)
	}
	if gotSize != int64(len(newData)) || gotSHA != meta.NewSHA256 {
		t.Fatalf("还原元信息不匹配: size=%d/%d sha=%s/%s", gotSize, len(newData), gotSHA, meta.NewSHA256)
	}
	if !bytes.Equal(restored.Bytes(), newData) {
		t.Fatal("差分还原结果与新目标字节不完全一致")
	}

	// 篡改补丁体 1 字节必须报错拒绝。
	badPatch := append([]byte(nil), patchBuf.Bytes()...)
	badPatch[len(badPatch)-1] ^= 0xFF
	var badOut bytes.Buffer
	if _, _, err := ApplyPatch(
		context.Background(),
		bytes.NewReader(oldData),
		int64(len(oldData)),
		bytes.NewReader(badPatch),
		int64(len(badPatch)),
		&badOut,
	); err == nil {
		t.Fatal("篡改 1 字节补丁必须被拒绝")
	}
}
