// market_package_test.go 用真实签名规则验证市场安装：校验不过的包装不上，原来能用的旧版本还在。
package pluginruntime

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/core/commands/market"
	pluginhost "plume/internal/plugin/host"
	"plume/internal/plugin/host/trust"
)

func marketFixtureManifest(t *testing.T, id, version string, bin []byte, caps ...pluginapi.CapabilityGrant) []byte {
	t.Helper()
	target := pluginhost.CurrentPlatform()
	m := pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion, ID: id, Version: version, DisplayName: "Market Fixture",
		API: pluginapi.V2_15Range, Runtime: pluginapi.RuntimeNativeBin,
		Artifacts:    map[string]pluginapi.Artifact{target: {Path: localTestArtifactPath(target), SHA256: e2eSHA256Hex(bin), Size: int64(len(bin))}},
		Capabilities: caps,
	}
	e2eMust(t, m.Validate(), "manifest.Validate")
	raw, err := json.Marshal(m)
	e2eMust(t, err, "marshal manifest")
	return raw
}

func marketFixtureArchive(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, raw := range files {
		e2eMust(t, tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o700, Size: int64(len(raw))}), "tar header "+name)
		_, err := tw.Write(raw)
		e2eMust(t, err, "tar write "+name)
	}
	e2eMust(t, tw.Close(), "close tar")
	e2eMust(t, gz.Close(), "close gzip")
	return buf.Bytes()
}

func TestMarketUpdateFailingVerificationKeepsInstalledVersion(t *testing.T) {
	t.Setenv(EnvPluginPaths, "")
	const id = "com.plumeai.fixture"
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	e2eMust(t, err, "generate key")
	policy := pluginhost.TrustPolicy{Keys: []pluginhost.TrustedKey{{KeyID: "k-market", PublicKey: pub, AllowedPrefixes: []string{"com.plumeai"}}}}
	sign := func(raw []byte) []byte {
		sig, serr := trust.SignManifest(raw, "k-market", priv)
		e2eMust(t, serr, "sign manifest")
		return sig
	}

	binPath := localTestArtifactPath(pluginhost.CurrentPlatform())
	oldBin, newBin := []byte("plugin-v1\n"), []byte("plugin-v2\n")
	oldManifest := marketFixtureManifest(t, id, "1.0.0", oldBin)
	newManifest := marketFixtureManifest(t, id, "2.0.0", newBin)
	otherManifest := marketFixtureManifest(t, id, "2.0.1", newBin)

	cases := map[string]map[string][]byte{
		"签名对不上清单": {"manifest.json": newManifest, "manifest.sig": sign(otherManifest), binPath: newBin},
		"没有签名":    {"manifest.json": newManifest, binPath: newBin},
		"程序文件被换过": {"manifest.json": newManifest, "manifest.sig": sign(newManifest), binPath: []byte("tampered!\n")},
	}
	for name, files := range cases {
		t.Run(name, func(t *testing.T) {
			pkg := marketFixtureArchive(t, files)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(pkg) }))
			defer srv.Close()

			dataDir := t.TempDir()
			dest := filepath.Join(dataDir, "plugins", id)
			e2eWriteFile(t, filepath.Join(dest, "manifest.json"), oldManifest, 0o600)
			e2eWriteFile(t, filepath.Join(dest, "manifest.sig"), sign(oldManifest), 0o600)
			e2eWriteFile(t, filepath.Join(dest, filepath.FromSlash(binPath)), oldBin, 0o700)

			store := newMarketFixtureStore(dataDir, policy)
			client := market.NewClient(market.ClientOptions{CatalogURL: srv.URL + "/registry-v2.json"})
			_, err := store.Install(context.Background(), client, market.Entry{
				ID: id, Kind: market.KindPlugin, Name: "Fixture", Version: "2.0.0",
				Runtime: market.RuntimeNativeBin, ProtocolVersion: market.ProtocolVersionV2,
				BuildURL: srv.URL + "/fixture.tgz", BuildSHA256: e2eSHA256Hex(pkg), BuildSize: int64(len(pkg)),
			})
			if err == nil {
				t.Error("校验不过的包必须拒绝安装")
			}
			if raw, rerr := os.ReadFile(filepath.Join(dest, "manifest.json")); rerr != nil || !bytes.Equal(raw, oldManifest) {
				t.Errorf("旧版本应原样保留：err=%v manifest=%s", rerr, raw)
			}
			found, derr := trust.DiscoverPluginRoots(DefaultPluginRoots(dataDir), trust.NewVerifier(), policy, pluginapi.HostAPIRange, pluginhost.CurrentPlatform())
			if derr != nil || len(found) != 1 || found[0].Disabled() {
				t.Errorf("旧版本应仍能通过校验并可用：err=%v found=%+v", derr, found)
			}
		})
	}
}

func newMarketFixtureStore(dataDir string, policy pluginhost.TrustPolicy) *market.Store {
	store := market.NewStore(dataDir)
	store.SetPluginVerifier(func(dir string, origin market.PluginOrigin) (market.PluginPackage, error) {
		return verifyMarketPackage(dir, origin, policy)
	})
	return store
}

func TestVerifyMarketPackageReportsManifestPermissions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "stage-any-name")
	bin := []byte("community-plugin\n")
	binPath := localTestArtifactPath(pluginhost.CurrentPlatform())
	manifest := marketFixtureManifest(t, "vendor.tool", "1.0.0", bin,
		pluginapi.CapabilityGrant{Name: pluginapi.CapNetFetch, Domains: []string{"api.example.com"}},
		pluginapi.CapabilityGrant{Name: pluginapi.CapSessionsRead, Scope: "All"},
	)
	e2eWriteFile(t, filepath.Join(dir, "manifest.json"), manifest, 0o600)
	e2eWriteFile(t, filepath.Join(dir, filepath.FromSlash(binPath)), bin, 0o700)

	pkg, err := VerifyMarketPackage(dir, market.OriginCommunity)
	e2eMust(t, err, "verify community package")
	if got := pkg.Permissions.Labels(); pkg.ID != "vendor.tool" || !slices.Equal(got, []string{"net.fetch", "sessions.read (all)", "api.example.com"}) {
		t.Fatalf("应返回包内清单的真实权限：id=%q perms=%v", pkg.ID, got)
	}
	if _, err := VerifyMarketPackage(dir, market.OriginMarket); err == nil {
		t.Fatal("同一个没签名的包按官方源规则必须拒绝")
	}
	e2eWriteFile(t, filepath.Join(dir, filepath.FromSlash(binPath)), []byte("swapped\n"), 0o700)
	if _, err := VerifyMarketPackage(dir, market.OriginCommunity); err == nil {
		t.Fatal("程序文件和清单哈希对不上时，第三方包也必须拒绝")
	}
}
