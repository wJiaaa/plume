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

func TestExternalEnginePluginRequiresAPI23(t *testing.T) {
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

	// 1. 声明了 Engines 但 api.maxMinor < 3（2.1 / 2.2）：无论市场已签或本地无签均返 CodeIncompatible。
	for _, tc := range []struct {
		name string
		api  pluginapi.VersionRange
	}{
		{"v21-engine", pluginapi.VersionRange{Major: 2, MinMinor: 0, MaxMinor: 1}},
		{"v22-engine", pluginapi.VersionRange{Major: 2, MinMinor: 0, MaxMinor: 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(marketRoot, "com.plumeai."+tc.name)
			raw := writeEngineManifestPluginDir(t, dir, "com.plumeai."+tc.name, tc.api, engines)
			sig, serr := SignManifest(raw, "k-official", officialPriv)
			if serr != nil {
				t.Fatal(serr)
			}
			_, err := VerifyForOrigin(OriginMarket, dir, raw, sig, policy)
			assertPluginErr(t, err, pluginapi.CodeIncompatible, "")

			// 坏签仍须优先返 CodeUntrusted，绝不绕过验签错误码。
			_, badErr := VerifyForOrigin(OriginMarket, dir, raw, flipSigByte(t, sig), policy)
			assertPluginErr(t, badErr, pluginapi.CodeUntrusted, "")

			// 无签名 OriginLocal 旧引擎同样返 CodeIncompatible。
			_, locErr := VerifyForOrigin(OriginLocal, dir, raw, nil, policy)
			assertPluginErr(t, locErr, pluginapi.CodeIncompatible, "")
		})
	}

	// 2. 升级至 v2.12 的外部引擎插件放行；非引擎插件在 VerifyForOrigin 阶段仍按清单语义校验。
	okEngDir := filepath.Join(marketRoot, "com.plumeai.v212eng")
	okEngRaw := writeEngineManifestPluginDir(t, okEngDir, "com.plumeai.v212eng", pluginapi.V2_12Range, engines)
	okEngSig, err := SignManifest(okEngRaw, "k-official", officialPriv)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(okEngDir, "manifest.sig"), okEngSig, 0o600); err != nil {
		t.Fatal(err)
	}
	vmEng, err := VerifyForOrigin(OriginMarket, okEngDir, okEngRaw, okEngSig, policy)
	if err != nil || vmEng.KeyID != "k-official" {
		t.Fatalf("v2.12 official engine should pass: vm=%+v err=%v", vmEng, err)
	}

	plainDir := filepath.Join(localRoot, "vendor.v211tool")
	plainRaw := writeEngineManifestPluginDir(t, plainDir, "vendor.v211tool", pluginapi.VersionRange{Major: 2, MinMinor: 0, MaxMinor: 11}, nil)
	if _, err := VerifyForOrigin(OriginLocal, plainDir, plainRaw, nil, policy); err != nil {
		t.Fatalf("VerifyForOrigin should validate manifest independently of HostAPIRange: %v", err)
	}

	// 3. DiscoverPluginRoots 端到端对旧 2.2 引擎与旧 2.11 工具均标 CodeIncompatible，仅 v2.12 引擎放行。
	oldDiscDir := filepath.Join(localRoot, "vendor.oldeng")
	writeEngineManifestPluginDir(t, oldDiscDir, "vendor.oldeng", pluginapi.VersionRange{Major: 2, MinMinor: 0, MaxMinor: 2}, engines)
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
	if p := byID["vendor.oldeng"]; p == nil || !p.Disabled() || p.DisabledCode != pluginapi.CodeIncompatible || !strings.Contains(p.DisabledReason, "2.3") {
		t.Fatalf("expected vendor.oldeng disabled with CodeIncompatible mentioning 2.3, got %+v", p)
	}
	if p := byID["vendor.v211tool"]; p == nil || !p.Disabled() || p.DisabledCode != pluginapi.CodeIncompatible {
		t.Fatalf("expected legacy v2.11 plugin disabled with CodeIncompatible under HostAPIRange v2.12, got %+v", p)
	}
	if p := byID["com.plumeai.v212eng"]; p == nil || p.Disabled() {
		t.Fatalf("expected com.plumeai.v212eng enabled, got %+v", p)
	}
}
