// contract_portability_test.go 通过仓库外独立 Go 1.22.0 模块编译真实外部子进程插件，
// 验证纯契约插件在测试进程内回环（InMemoryTransport）与外部 ProcessLauncher 双传输下的完全行为等价，
// 以及外置保留命名空间伪造、空入口可挂载槽位与废弃 host_native/nativeView 清单的严格拒载。
package pluginruntime

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"

	pluginhost "plume/internal/plugin/host"
	pluginlauncher "plume/internal/plugin/launcher"
)

const (
	portableImageID            = "official.image"
	portableReservedImageID    = "plume.image"
	portableLegacyNoEntryID    = "official.legacy-noentry"
	portableLegacyHostNativeID = "official.legacy-hostnative"
	portableLegacyNativeViewID = "official.legacy-nativeview"
	portableKeyID              = "portability-k1"
)

func portabilityRepoRoot(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	// internal/plugin/runtime/contract_portability_test.go 上溯三级即为仓库根目录。
	root := filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", "..", ".."))
	if _, err := os.Stat(filepath.Join(root, "pkg", "go.mod")); err != nil {
		t.Fatalf("resolved repo root %q missing pkg/go.mod: %v", root, err)
	}
	return root
}

func assertOutsideRepoRoot(t *testing.T, repoRoot, dir string) {
	t.Helper()
	rel, err := filepath.Rel(e2eEvalDir(repoRoot), e2eEvalDir(dir))
	if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		t.Fatalf("portable standalone module dir %q must live outside repo root %q", dir, repoRoot)
	}
}

func buildOutOfRepoInlinePlugin(t *testing.T, repoRoot, modulePath, mainSrc string) ([]byte, string) {
	t.Helper()
	modDir := e2eEvalDir(t.TempDir())
	assertOutsideRepoRoot(t, repoRoot, modDir)

	pkgDir := filepath.Join(repoRoot, "pkg")
	goMod := fmt.Sprintf(
		"module %s\n\ngo 1.22.0\n\nrequire github.com/wJiaaa/plume/pkg v0.0.0\n\nreplace github.com/wJiaaa/plume/pkg => %s\n",
		modulePath,
		filepath.ToSlash(pkgDir),
	)
	e2eWriteFile(t, filepath.Join(modDir, "go.mod"), []byte(goMod), 0o600)
	e2eWriteFile(t, filepath.Join(modDir, "cmd", "plugin", "main.go"), []byte(mainSrc), 0o600)

	outBin := filepath.Join(modDir, "portable-plugin"+e2eExeExt())
	cmd := exec.Command("go", "build", "-ldflags=-s -w", "-o", outBin, "./cmd/plugin")
	cmd.Dir = modDir
	cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0", "GOMAXPROCS=2")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("out-of-repo go build failed for %s: %v\n%s", modulePath, err, string(out))
	}

	binBytes, err := os.ReadFile(outBin)
	e2eMust(t, err, "read portable binary "+modulePath)
	return binBytes, e2eSHA256Hex(binBytes)
}

func preparePortableExternalPlugin(
	t *testing.T,
	pluginsDir string,
	manifest pluginapi.Manifest,
	binBytes []byte,
	binSHA string,
	uiFS fs.FS,
	priv ed25519.PrivateKey,
) (string, pluginapi.Manifest) {
	t.Helper()
	target := pluginhost.CurrentPlatform()
	artPath := "bin/" + target + "/plugin" + e2eExeExt()
	pluginDir := filepath.Join(pluginsDir, manifest.ID)
	e2eWriteFile(t, filepath.Join(pluginDir, filepath.FromSlash(artPath)), binBytes, 0o700)

	if uiFS != nil {
		err := fs.WalkDir(uiFS, "ui", func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				return nil
			}
			raw, err := fs.ReadFile(uiFS, p)
			if err != nil {
				return err
			}
			e2eWriteFile(t, filepath.Join(pluginDir, filepath.FromSlash(p)), raw, 0o600)
			return nil
		})
		e2eMust(t, err, "copy ui assets for "+manifest.ID)
	}

	manifest.Artifacts = map[string]pluginapi.Artifact{
		target: {
			Path:   artPath,
			SHA256: binSHA,
			Size:   int64(len(binBytes)),
		},
	}
	return pluginDir, manifest
}

func finalizeSignedManifestFiles(t *testing.T, pluginDir string, manifest pluginapi.Manifest, priv ed25519.PrivateKey) {
	t.Helper()
	rawManifest, err := json.Marshal(manifest)
	e2eMust(t, err, "marshal manifest "+manifest.ID)
	e2eWriteFile(t, filepath.Join(pluginDir, "manifest.json"), rawManifest, 0o600)

	sigRaw, err := pluginhost.SignManifest(rawManifest, portableKeyID, priv)
	e2eMust(t, err, "sign manifest "+manifest.ID)
	e2eWriteFile(t, filepath.Join(pluginDir, "manifest.sig"), sigRaw, 0o600)
}

func installSignedExternalPlugin(
	t *testing.T,
	pluginsDir string,
	manifest pluginapi.Manifest,
	binBytes []byte,
	binSHA string,
	uiFS fs.FS,
	priv ed25519.PrivateKey,
) string {
	t.Helper()
	pluginDir, ready := preparePortableExternalPlugin(t, pluginsDir, manifest, binBytes, binSHA, uiFS, priv)
	e2eMust(t, ready.Validate(), "manifest.Validate "+ready.ID)
	finalizeSignedManifestFiles(t, pluginDir, ready, priv)
	return pluginDir
}

func installForgedBuiltinNamespacePlugin(
	t *testing.T,
	pluginsDir string,
	manifest pluginapi.Manifest,
	binBytes []byte,
	binSHA string,
	uiFS fs.FS,
	priv ed25519.PrivateKey,
) string {
	t.Helper()
	pluginDir, forged := preparePortableExternalPlugin(t, pluginsDir, manifest, binBytes, binSHA, uiFS, priv)
	var perr *pluginapi.Error
	if err := forged.Validate(); !errors.As(err, &perr) || perr.Code != pluginapi.CodeInvalidManifest {
		t.Fatalf("forged %q must fail manifest.Validate with CodeInvalidManifest, got %v", forged.ID, err)
	}
	finalizeSignedManifestFiles(t, pluginDir, forged, priv)
	return pluginDir
}

func newRealSandboxLauncher(t *testing.T) *e2eTrackedLauncher {
	t.Helper()
	var base pluginhost.ProcessLauncher
	if tz := strings.TrimSpace(os.Getenv("TZ")); tz != "" {
		base = &pluginlauncher.Launcher{
			BaseEnv: func(context.Context) []string {
				return append(os.Environ(), "TZ="+tz)
			},
		}
	} else {
		base = pluginlauncher.New()
	}
	if !base.Available() {
		t.Fatalf("ProcessLauncher must be available on %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	return &e2eTrackedLauncher{base: base}
}

func assertCatalogPhaseReady(t *testing.T, rt *Runtime, pluginID string, wantOrigin pluginhost.PluginOrigin) {
	t.Helper()
	e2eWaitUntil(t, 8*time.Second, pluginID+" reaches PhaseReady", func() bool {
		for _, e := range rt.CatalogSnapshot() {
			if e.ID == pluginID {
				return e.Origin == string(wantOrigin) &&
					e.Status == "enabled" &&
					e.Phase == string(pluginhost.PhaseReady)
			}
		}
		return false
	})
}

func assertForgedBuiltinNamespaceRejected(t *testing.T, rt *Runtime, spoofID string) {
	t.Helper()
	entry, ok := e2eFindEntry(rt, spoofID)
	if !ok {
		t.Fatalf("expected forged external %q to be discovered as rejected entry", spoofID)
	}
	if entry.Status != pluginhost.StatusDisabled || entry.DisabledCode != pluginapi.CodeInvalidManifest {
		t.Fatalf("forged external %q must be rejected with CodeInvalidManifest, got %+v", spoofID, entry)
	}
	if !strings.Contains(entry.DisabledReason, "reserved plume.* namespace") {
		t.Fatalf("expected reserved namespace reason for %q, got %q", spoofID, entry.DisabledReason)
	}
	if pid, running := rt.Host().RunningPID(spoofID); running || pid != 0 {
		t.Fatalf("forged external %q must never start a process, pid=%d", spoofID, pid)
	}
}

type portableFixtureResult struct {
	ToolCount int      `json:"toolCount"`
	SlotIDs   []string `json:"slotIDs"`
}

func makePortableCardManifest(id, version string, withCardEntry bool, cardDigest *pluginapi.AssetDigest) pluginapi.Manifest {
	slot := pluginapi.UISlotDecl{
		Kind:  pluginapi.UISlotToolCard,
		ID:    "image-card",
		Title: "Image Card",
		Tools: []string{"image_generate"},
	}
	var assets []pluginapi.AssetDigest
	if withCardEntry && cardDigest != nil {
		slot.Entry = cardDigest.Path
		assets = []pluginapi.AssetDigest{*cardDigest}
	}
	return pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              id,
		Version:         version,
		DisplayName:     "Portable Image Fixture",
		API:             pluginapi.V2_15Range,
		Runtime:         pluginapi.RuntimeNativeBin,
		Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
		Capabilities: []pluginapi.CapabilityGrant{
			{Name: pluginapi.CapModelImage},
			{Name: pluginapi.CapMediaRW},
		},
		Tools: []pluginapi.ToolDef{{
			Name:        "image_generate",
			Title:       "Generate Image",
			Description: "Generate test image",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"prompt":{"type":"string"}}}`),
		}},
		UISlots:  []pluginapi.UISlotDecl{slot},
		UIAssets: assets,
	}
}

func runPortableFixtureFlow(
	t *testing.T,
	ctx context.Context,
	rt *Runtime,
	pluginID string,
	wantOrigin pluginhost.PluginOrigin,
) portableFixtureResult {
	t.Helper()

	_, err := rt.EnsurePluginReady(ctx, pluginID)
	e2eMust(t, err, pluginID+" EnsurePluginReady")
	assertCatalogPhaseReady(t, rt, pluginID, wantOrigin)
	if wantOrigin == pluginhost.OriginBuiltin {
		if pid, running := rt.Host().RunningPID(pluginID); !running || pid != 0 {
			t.Fatalf("in-proc %q must run via InMemoryTransport with pid=0, got running=%v pid=%d", pluginID, running, pid)
		}
		if stats := rt.Host().Stats(); stats.RunningProcs != 0 {
			t.Fatalf("in-proc %q must have 0 external OS RunningProcs, got %+v", pluginID, stats)
		}
	} else {
		pid, running := rt.Host().RunningPID(pluginID)
		if !running || pid <= 0 {
			t.Fatalf("external %q must run in real sandbox subprocess with PID > 0, got running=%v pid=%d", pluginID, running, pid)
		}
	}

	_, mountGen, err := rt.MountUI(ctx, pluginID, pluginapi.UIMountRequest{
		Kind:      pluginapi.UISlotToolCard,
		SurfaceID: "ext:" + pluginID + ":image-card:call-1",
		SlotID:    "image-card",
		MountSeq:  1,
	})
	e2eMust(t, err, pluginID+" mount image-card")

	e2eMust(t, rt.UnmountUI(ctx, pluginID, mountGen, pluginapi.UIUnmountBody{
		SurfaceID: "ext:" + pluginID + ":image-card:call-1",
		MountSeq:  1,
	}), pluginID+" unmount image-card")

	var res portableFixtureResult
	for _, entry := range rt.CatalogSnapshot() {
		if entry.ID != pluginID {
			continue
		}
		res.ToolCount = entry.ToolCount
		for _, sl := range entry.UISlots {
			res.SlotIDs = append(res.SlotIDs, string(sl.Kind)+":"+sl.ID)
		}
	}
	if res.ToolCount != 1 {
		t.Fatalf("%s expected ToolCount=1, got %d", pluginID, res.ToolCount)
	}
	return res
}

func TestContractPortabilityExternalVsInProc(t *testing.T) {
	t.Setenv(pluginapi.EnvPluginLocale, "")
	ctx := context.Background()
	repoRoot := portabilityRepoRoot(t)

	// 1. 在仓库外独立 Go 1.22.0 模块仅依赖 github.com/wJiaaa/plume/pkg 编译真实外部二进制。
	mainSrc := `package main

import (
	"context"
	"encoding/json"
	"os"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
)

func main() {
	srv := pluginsdk.New(pluginapi.Identity{
		ID:      "official.image",
		Version: "1.0.0",
		API:     pluginapi.V2_15Range,
	})
	_ = srv.Tool("image_generate", json.RawMessage("{\"type\":\"object\",\"properties\":{\"prompt\":{\"type\":\"string\"}}}"), func(_ context.Context, _ pluginsdk.ToolRun) (pluginapi.ToolResult, error) {
		return pluginapi.ToolResult{Content: "ok"}, nil
	})
	_ = srv.OnUIMount(func(_ context.Context, _ pluginapi.UIMountRequest, _ *pluginsdk.Host) error {
		return nil
	})
	if err := srv.Run(context.Background()); err != nil {
		os.Exit(1)
	}
}
`
	binBytes, binSHA := buildOutOfRepoInlinePlugin(t, repoRoot, "example.com/portable-image", mainSrc)

	// 2. 运行测试进程内 InMemoryTransport 路径（注入 DenyProcessLauncher 证明零外部子进程）。
	inProcRT := NewWithConfig(pluginhost.Config{
		DataDir:  e2eEvalDir(t.TempDir()),
		Launcher: pluginhost.DenyProcessLauncher{},
	}, func(fn func()) { fn() })
	t.Cleanup(func() { _ = inProcRT.Close(context.Background()) })

	inProcManifest := makePortableCardManifest(portableImageID, "1.0.0", false, nil)
	inProcRun := func(runCtx context.Context, in io.Reader, out io.Writer) error {
		srv := pluginsdk.New(pluginapi.Identity{
			ID:      portableImageID,
			Version: "1.0.0",
			API:     pluginapi.V2_15Range,
		})
		_ = srv.Tool("image_generate", json.RawMessage(`{"type":"object","properties":{"prompt":{"type":"string"}}}`), func(_ context.Context, _ pluginsdk.ToolRun) (pluginapi.ToolResult, error) {
			return pluginapi.ToolResult{Content: "ok"}, nil
		})
		_ = srv.OnUIMount(func(_ context.Context, _ pluginapi.UIMountRequest, _ *pluginsdk.Host) error {
			return nil
		})
		return srv.RunStream(runCtx, in, out)
	}
	e2eMust(t, inProcRT.RegisterTestInProcessPlugin(TestInProcessPluginSpec{
		Manifest:  inProcManifest,
		RunStream: inProcRun,
	}), "register test in-proc fixture")
	e2eMust(t, inProcRT.RefreshAndSync(ctx), "in-proc RefreshAndSync")

	inProcRes := runPortableFixtureFlow(t, ctx, inProcRT, portableImageID, pluginhost.OriginBuiltin)

	// 3. 运行外部发现 + 真实 OS SandboxLauncher 路径，同时验证伪造 plume.* 命名空间仍被拦截。
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	e2eMust(t, err, "generate ed25519 key")

	extDataDir := e2eEvalDir(t.TempDir())
	extPluginsDir := filepath.Join(extDataDir, "plugins")
	extStagingDir := filepath.Join(extDataDir, ".plugin-staging")

	cardHTML := []byte("<!doctype html><html><body>image card</body></html>")
	cardDigest := pluginapi.AssetDigest{
		Path:   "ui/card.html",
		SHA256: e2eSHA256Hex(cardHTML),
		Size:   int64(len(cardHTML)),
	}
	extManifest := makePortableCardManifest(portableImageID, "1.0.0", true, &cardDigest)
	cardFS := fstest.MapFS{"ui/card.html": &fstest.MapFile{Data: cardHTML}}
	installSignedExternalPlugin(t, extPluginsDir, extManifest, binBytes, binSHA, cardFS, priv)

	// 故意以合法 Ed25519 签名安装伪造 plume.image，验证外部发现保留命名空间红线不退让。
	spoofManifest := makePortableCardManifest(portableReservedImageID, "1.0.0", true, &cardDigest)
	installForgedBuiltinNamespacePlugin(t, extPluginsDir, spoofManifest, binBytes, binSHA, cardFS, priv)

	sandboxLauncher := newRealSandboxLauncher(t)
	extRT := NewWithConfig(pluginhost.Config{
		DataDir:    extDataDir,
		StagingDir: extStagingDir,
		PluginRoots: []pluginhost.PluginRoot{
			{Origin: pluginhost.OriginMarket, Dir: extPluginsDir},
		},
		Launcher: sandboxLauncher,
		TrustPolicy: pluginhost.TrustPolicy{
			Keys: []pluginhost.TrustedKey{{
				KeyID:           portableKeyID,
				PublicKey:       pub,
				AllowedPrefixes: []string{"official.", "plume."},
			}},
		},
	}, func(fn func()) { fn() })
	t.Cleanup(func() {
		_ = extRT.Close(context.Background())
		sandboxLauncher.assertZeroResidual(t)
	})
	e2eMust(t, extRT.RefreshAndSync(ctx), "external RefreshAndSync")
	assertForgedBuiltinNamespaceRejected(t, extRT, portableReservedImageID)

	extRes := runPortableFixtureFlow(t, ctx, extRT, portableImageID, pluginhost.OriginMarket)

	// 4. 逐字段比对双传输暴露的工具与槽位契约。
	bInit, _ := json.Marshal(inProcRes)
	eInit, _ := json.Marshal(extRes)
	if string(bInit) != string(eInit) {
		t.Fatalf("contract mismatch across transports:\nin-proc = %s\nexternal= %s", bInit, eInit)
	}
}

func TestContractExternalManifestRejectsLegacyNativePresentationAndEmptySettingsEntry(t *testing.T) {
	ctx := context.Background()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	e2eMust(t, err, "generate ed25519 key")

	extDataDir := e2eEvalDir(t.TempDir())
	extPluginsDir := filepath.Join(extDataDir, "plugins")
	extStagingDir := filepath.Join(extDataDir, ".plugin-staging")

	binBytes := []byte("dummy-native-binary-payload")
	binSHA := e2eSHA256Hex(binBytes)
	targetPlat := pluginhost.CurrentPlatform()
	artRelPath := "bin/" + targetPlat + "/plugin" + e2eExeExt()

	// 反例 1：外置包保留空入口 UISlotSettings，须被 ParseManifest 以 CodeInvalidManifest 拒载。
	rawNoEntry := fmt.Sprintf(
		`{"manifestVersion":2,"id":%q,"version":"1.0.0","displayName":"Legacy NoEntry","api":{"major":2,"minMinor":15,"maxMinor":15},"runtime":"native-bin","artifacts":{%q:{"path":%q,"sha256":%q,"size":%d}},"uiSlots":[{"kind":"settings","id":"prefs","title":"Prefs"}]}`,
		portableLegacyNoEntryID, targetPlat, artRelPath, binSHA, len(binBytes),
	)
	installSignedRawManifestPlugin(t, extPluginsDir, portableLegacyNoEntryID, []byte(rawNoEntry), binBytes, portableKeyID, priv)

	// 反例 2/3：外置清单声明废弃 presentation=host_native 或 nativeView 字段，均须返 CodeInvalidManifest 且零进程。
	rawHostNative := fmt.Sprintf(
		`{"manifestVersion":2,"id":%q,"version":"1.0.0","displayName":"Legacy HostNative","api":{"major":2,"minMinor":15,"maxMinor":15},"runtime":"native-bin","artifacts":{%q:{"path":%q,"sha256":%q,"size":%d}},"uiSlots":[{"kind":"settings","id":"prefs","title":"Prefs","entry":"ui/index.html","presentation":"host_native"}]}`,
		portableLegacyHostNativeID, targetPlat, artRelPath, binSHA, len(binBytes),
	)
	installSignedRawManifestPlugin(t, extPluginsDir, portableLegacyHostNativeID, []byte(rawHostNative), binBytes, portableKeyID, priv)

	rawNativeView := fmt.Sprintf(
		`{"manifestVersion":2,"id":%q,"version":"1.0.0","displayName":"Legacy NativeView","api":{"major":2,"minMinor":15,"maxMinor":15},"runtime":"native-bin","artifacts":{%q:{"path":%q,"sha256":%q,"size":%d}},"uiSlots":[{"kind":"settings","id":"prefs","title":"Prefs","entry":"ui/index.html","nativeView":"prefs"}]}`,
		portableLegacyNativeViewID, targetPlat, artRelPath, binSHA, len(binBytes),
	)
	installSignedRawManifestPlugin(t, extPluginsDir, portableLegacyNativeViewID, []byte(rawNativeView), binBytes, portableKeyID, priv)

	extRT := NewWithConfig(pluginhost.Config{
		DataDir:    extDataDir,
		StagingDir: extStagingDir,
		PluginRoots: []pluginhost.PluginRoot{
			{Origin: pluginhost.OriginMarket, Dir: extPluginsDir},
		},
		Launcher: pluginhost.DenyProcessLauncher{},
		TrustPolicy: pluginhost.TrustPolicy{
			Keys: []pluginhost.TrustedKey{{
				KeyID:           portableKeyID,
				PublicKey:       pub,
				AllowedPrefixes: []string{"official.", "plume."},
			}},
		},
	}, func(fn func()) { fn() })
	t.Cleanup(func() { _ = extRT.Close(context.Background()) })

	e2eMust(t, extRT.RefreshAndSync(ctx), "external legacy manifest RefreshAndSync")
	assertExternalManifestRejected(t, extRT, portableLegacyNoEntryID, "entry")
	assertExternalManifestRejected(t, extRT, portableLegacyHostNativeID, "")
	assertExternalManifestRejected(t, extRT, portableLegacyNativeViewID, "")
}
