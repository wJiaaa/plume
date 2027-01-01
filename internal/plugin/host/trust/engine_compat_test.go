package trust

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func writeEngineManifestPluginDir(
	t *testing.T,
	pluginDir, id string,
	apiRange pluginapi.VersionRange,
	engines []pluginapi.EngineDecl,
) []byte {
	t.Helper()
	target := CurrentPlatform()
	artPath := "bin/" + target + "/plugin"
	if strings.HasPrefix(target, "windows-") {
		artPath += ".exe"
	}
	bundle := []byte("native-engine-stub\n")
	distPath := filepath.Join(pluginDir, filepath.FromSlash(artPath))
	if err := os.MkdirAll(filepath.Dir(distPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(distPath, bundle, 0o700); err != nil {
		t.Fatal(err)
	}
	m := pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              id,
		Version:         "1.0.0",
		DisplayName:     "Engine Fixture " + id,
		API:             apiRange,
		Runtime:         pluginapi.RuntimeNativeBin,
		Artifacts: map[string]pluginapi.Artifact{
			target: {
				Path:   artPath,
				SHA256: sha256HexBytes(bundle),
				Size:   int64(len(bundle)),
			},
		},
		Engines: engines,
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pluginDir, "manifest.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestExternalEnginePluginNegotiatesHostAPI215(t *testing.T) {
	officialPub, officialPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	base := t.TempDir()
	marketRoot := filepath.Join(base, "market")
	localRoot := filepath.Join(base, "local")

	engines := []pluginapi.EngineDecl{{ID: "acp", DisplayName: "ACP Engine"}}
	policy := TrustPolicy{
		Keys: []TrustedKey{
			{
				KeyID:           "k-official",
				PublicKey:       officialPub,
				AllowedPrefixes: []string{"com.plumeai"},
			},
		},
	}

	// 1. VerifyForOrigin 仅做清单与签名验证（独立于 HostAPIRange），坏签仍优先返回 CodeUntrusted。
	oldDir := filepath.Join(marketRoot, "com.plumeai.v22engine")
	oldRaw := writeEngineManifestPluginDir(t, oldDir, "com.plumeai.v22engine", pluginapi.VersionRange{Major: 2, MinMinor: 0, MaxMinor: 2}, engines)
	oldSig, serr := SignManifest(oldRaw, "k-official", officialPriv)
	if serr != nil {
		t.Fatal(serr)
	}
	if err := os.WriteFile(filepath.Join(oldDir, "manifest.sig"), oldSig, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyForOrigin(OriginMarket, oldDir, oldRaw, oldSig, policy); err != nil {
		t.Fatalf("VerifyForOrigin should validate manifest independently of HostAPIRange: %v", err)
	}
	_, badErr := VerifyForOrigin(OriginMarket, oldDir, oldRaw, flipSigByte(t, oldSig), policy)
	assertPluginErr(t, badErr, pluginapi.CodeUntrusted, "")

	// 2. DiscoverPluginRoots 统一由 HostAPIRange (v2.15) 协商拒绝旧引擎与旧工具，仅放行 v2.15。
	okEngDir := filepath.Join(marketRoot, "com.plumeai.v215eng")
	okEngRaw := writeEngineManifestPluginDir(t, okEngDir, "com.plumeai.v215eng", pluginapi.V2_15Range, engines)
	okEngSig, err := SignManifest(okEngRaw, "k-official", officialPriv)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(okEngDir, "manifest.sig"), okEngSig, 0o600); err != nil {
		t.Fatal(err)
	}
	plainDir := filepath.Join(localRoot, "vendor.v214tool")
	writeEngineManifestPluginDir(t, plainDir, "vendor.v214tool", pluginapi.VersionRange{Major: 2, MinMinor: 0, MaxMinor: 14}, nil)
	oldLocalEngDir := filepath.Join(localRoot, "vendor.oldeng")
	writeEngineManifestPluginDir(t, oldLocalEngDir, "vendor.oldeng", pluginapi.VersionRange{Major: 2, MinMinor: 0, MaxMinor: 2}, engines)

	got, err := DiscoverPluginRoots(
		[]PluginRoot{{Origin: OriginLocal, Dir: localRoot}, {Origin: OriginMarket, Dir: marketRoot}},
		NewVerifier(),
		policy,
		pluginapi.HostAPIRange,
		CurrentPlatform(),
	)
	if err != nil {
		t.Fatalf("DiscoverPluginRoots failed: %v", err)
	}
	byID := make(map[string]*DiscoveredPlugin, len(got))
	for _, p := range got {
		byID[p.ID] = p
	}
	for _, oldID := range []string{"com.plumeai.v22engine", "vendor.oldeng", "vendor.v214tool"} {
		if p := byID[oldID]; p == nil || !p.Disabled() || p.DisabledCode != pluginapi.CodeIncompatible {
			t.Fatalf("expected %s disabled with CodeIncompatible under HostAPIRange v2.15, got %+v", oldID, p)
		}
	}
	if p := byID["com.plumeai.v215eng"]; p == nil || p.Disabled() {
		t.Fatalf("expected com.plumeai.v215eng enabled, got %+v", p)
	}
}
