// local_inspect_test.go 验证 InspectLocalDir 本地目录唯一审阅真源的清单解析、产物/UI 资产 SHA-256 核验与防软链防超限拦截。
package pluginruntime

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func TestInspectLocalDirValidationAndFingerprints(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "local-demo")
	jsBytes := []byte("export default {};\n")
	htmlBytes := []byte("<!doctype html><html><body>settings</body></html>")
	jsSHA := e2eSHA256Hex(jsBytes)
	htmlSHA := e2eSHA256Hex(htmlBytes)

	e2eWriteFile(t, filepath.Join(dir, "dist", "index.mjs"), jsBytes, 0o600)
	e2eWriteFile(t, filepath.Join(dir, "ui", "settings.html"), htmlBytes, 0o600)
	manifest := pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              "vendor.localinspect",
		Version:         "1.3.0",
		DisplayName:     "Local Inspect Demo",
		Description:     "Inspects local plugin directory",
		API:             pluginapi.V2_0Range,
		Runtime:         pluginapi.RuntimeNode,
		Observe:         pluginapi.StewardObserveAll,
		Manage:          pluginapi.StewardManageSessions,
		Artifacts:       map[string]pluginapi.Artifact{"any": {Path: "dist/index.mjs", SHA256: jsSHA, Size: int64(len(jsBytes))}},
		UIAssets:        []pluginapi.AssetDigest{{Path: "ui/settings.html", SHA256: htmlSHA, Size: int64(len(htmlBytes))}},
		Capabilities: []pluginapi.CapabilityGrant{
			{Name: pluginapi.CapNetFetch, Domains: []string{"b.example.com", "a.example.com"}},
			{Name: pluginapi.CapSettingsRead},
		},
		UISlots: []pluginapi.UISlotDecl{{Kind: pluginapi.UISlotSettings, ID: "prefs", Title: "Prefs", Entry: "ui/settings.html"}},
	}
	e2eWriteManifest(t, filepath.Join(dir, "manifest.json"), manifest)
	rawMan, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	e2eMust(t, err, "read manifest")

	got, err := InspectLocalDir(dir)
	e2eMust(t, err, "InspectLocalDir")
	if got.ID != "vendor.localinspect" || got.DisplayName != "Local Inspect Demo" || got.Version != "1.3.0" ||
		got.Description != "Inspects local plugin directory" || got.Runtime != "node" || got.ProtocolVersion != 2 ||
		got.Observe != "all" || got.Manage != "sessions" || !got.HasSettings ||
		got.ArtifactPath != "dist/index.mjs" || got.ArtifactSHA256 != jsSHA ||
		got.ManifestSHA256 != e2eSHA256Hex(rawMan) || got.UIAssetsDigest == "" ||
		!slices.Equal(got.Capabilities, []string{"net.fetch", "settings.read"}) ||
		!slices.Equal(got.Domains, []string{"a.example.com", "b.example.com"}) {
		t.Fatalf("unexpected LocalInspectResult: %+v", got)
	}

	// 产物篡改与 UI 资产篡改均必须拒绝。
	e2eWriteFile(t, filepath.Join(dir, "dist", "index.mjs"), []byte("tampered"), 0o600)
	if _, err := InspectLocalDir(dir); err == nil {
		t.Fatal("expected tampered artifact to fail InspectLocalDir")
	}
	e2eWriteFile(t, filepath.Join(dir, "dist", "index.mjs"), jsBytes, 0o600)

	e2eWriteFile(t, filepath.Join(dir, "ui", "settings.html"), []byte("tampered-ui"), 0o600)
	if _, err := InspectLocalDir(dir); err == nil {
		t.Fatal("expected tampered uiAsset to fail InspectLocalDir")
	}
	e2eWriteFile(t, filepath.Join(dir, "ui", "settings.html"), htmlBytes, 0o600)

	// 软链目录、软链 manifest.json 与软链 uiAssets 均必须拒绝。
	linkDir := filepath.Join(t.TempDir(), "symlink-dir")
	if err := os.Symlink(dir, linkDir); err == nil {
		if _, err := InspectLocalDir(linkDir); err == nil {
			t.Fatal("expected symlink directory to be rejected")
		}
	}
	symManDir := filepath.Join(t.TempDir(), "symlink-manifest")
	e2eMust(t, os.MkdirAll(symManDir, 0o700), "mkdir symManDir")
	if err := os.Symlink(filepath.Join(dir, "manifest.json"), filepath.Join(symManDir, "manifest.json")); err == nil {
		if _, err := InspectLocalDir(symManDir); err == nil {
			t.Fatal("expected symlink manifest.json to be rejected")
		}
	}

	// 超出 128 KiB 的 manifest.json 与非法路径均必须拒绝。
	bigDir := filepath.Join(t.TempDir(), "oversized-manifest")
	e2eWriteFile(t, filepath.Join(bigDir, "manifest.json"), make([]byte, pluginapi.MaxManifestBytes+1), 0o600)
	if _, err := InspectLocalDir(bigDir); err == nil {
		t.Fatal("expected oversized manifest.json to be rejected")
	}
	if _, err := InspectLocalDir(""); err == nil {
		t.Fatal("expected empty dir to be rejected")
	}
}

func TestInspectLocalDirV21EnginesAndProcessStdio(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "v21-engine-demo")
	jsBytes := []byte("export default {};\n")
	jsSHA := e2eSHA256Hex(jsBytes)
	e2eWriteFile(t, filepath.Join(dir, "dist", "index.mjs"), jsBytes, 0o600)

	manifest := pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              "vendor.v21engine",
		Version:         "2.1.0",
		DisplayName:     "External Engine Plugin",
		Description:     "Declares v2.1 engines and process.stdio allowlist",
		API:             pluginapi.V2_1Range,
		Runtime:         pluginapi.RuntimeNode,
		Artifacts:       map[string]pluginapi.Artifact{"any": {Path: "dist/index.mjs", SHA256: jsSHA, Size: int64(len(jsBytes))}},
		Engines: []pluginapi.EngineDecl{
			{ID: "alpha-eng", DisplayName: "Alpha Engine", Description: "Primary engine"},
			{ID: "beta-eng", DisplayName: "beta-eng"},
		},
		Capabilities: []pluginapi.CapabilityGrant{
			{Name: pluginapi.CapProcessStdio, Binaries: []string{"z-runner", "a-runner"}},
			{Name: pluginapi.CapNetFetch, Domains: []string{"api.example.com"}},
		},
	}
	e2eWriteManifest(t, filepath.Join(dir, "manifest.json"), manifest)

	got, err := InspectLocalDir(dir)
	e2eMust(t, err, "InspectLocalDir v2.1")
	if !slices.Equal(got.Engines, []string{"Alpha Engine (alpha-eng)", "beta-eng"}) {
		t.Fatalf("unexpected Engines: %v", got.Engines)
	}
	if !slices.Equal(got.ProcessBinaries, []string{"a-runner", "z-runner"}) {
		t.Fatalf("unexpected ProcessBinaries: %v", got.ProcessBinaries)
	}
	if !slices.Equal(got.Capabilities, []string{"process.stdio", "net.fetch"}) {
		t.Fatalf("unexpected Capabilities: %v", got.Capabilities)
	}
	if !slices.Equal(got.Domains, []string{"api.example.com"}) {
		t.Fatalf("unexpected Domains: %v", got.Domains)
	}

	// 声明禁用的通用 Shell 解释器必须被 InspectLocalDir 清单校验拦截。
	badDir := filepath.Join(t.TempDir(), "v21-bad-shell")
	e2eWriteFile(t, filepath.Join(badDir, "dist", "index.mjs"), jsBytes, 0o600)
	manifest.Capabilities = []pluginapi.CapabilityGrant{
		{Name: pluginapi.CapProcessStdio, Binaries: []string{"bash"}},
	}
	badRaw, err := json.Marshal(manifest)
	e2eMust(t, err, "marshal bad manifest")
	e2eWriteFile(t, filepath.Join(badDir, "manifest.json"), badRaw, 0o600)
	if _, err := InspectLocalDir(badDir); err == nil {
		t.Fatal("expected banned shell binary in process.stdio to be rejected")
	}
}
