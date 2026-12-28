// portability_helper_test.go 提供协作插件仓库外零改写编译、官方 Ed25519 签名接替、真实 OS SandboxLauncher 追踪
// 及 UI RPC 表面挂载辅助，用于验证 spawnsession / sidechat / subagents / sessions 经唯一 L3 协作服务的端到端便携性。
package collab

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/core/agent/delivery"
	"plume/internal/core/workspace/scratch"
	pluginhost "plume/internal/plugin/host"
	pluginlauncher "plume/internal/plugin/launcher"
	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/plugin/runtime/capext"
)

func portabilityRepoRoot(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", "..", "..", "..", ".."))
	if _, err := os.Stat(filepath.Join(root, "pkg", "go.mod")); err != nil {
		t.Fatalf("resolved repo root %q missing pkg/go.mod: %v", root, err)
	}
	return root
}

func e2eMust(t *testing.T, err error, desc string) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", desc, err)
	}
}

func e2eEvalDir(dir string) string {
	if resolved, err := filepath.EvalSymlinks(dir); err == nil && resolved != "" {
		return resolved
	}
	return filepath.Clean(dir)
}

func e2eExeExt() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}

func e2eWriteFile(t *testing.T, path string, data []byte, perm os.FileMode) {
	t.Helper()
	e2eMust(t, os.MkdirAll(filepath.Dir(path), 0o700), "mkdir "+path)
	e2eMust(t, os.WriteFile(path, data, perm), "write "+path)
}

func e2eWaitUntil(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out after %s waiting for: %s", timeout, desc)
}

func e2eFindEntry(rt *pluginruntime.Runtime, pluginID string) (pluginhost.PluginEntry, bool) {
	for _, e := range rt.Host().List().Plugins {
		if e.ID == pluginID {
			return e, true
		}
	}
	return pluginhost.PluginEntry{}, false
}

func findCatalogSnapshotEntry(rt *pluginruntime.Runtime, pluginID string) (pluginruntime.PluginEntry, bool) {
	for _, e := range rt.CatalogSnapshot() {
		if e.ID == pluginID {
			return e, true
		}
	}
	return pluginruntime.PluginEntry{}, false
}

func buildOutOfRepoPortablePlugin(
	t *testing.T,
	repoRoot, modulePath, subPkgName, srcPkgRel, mainSrc string,
) ([]byte, string) {
	t.Helper()
	modDir := e2eEvalDir(t.TempDir())
	rel, err := filepath.Rel(e2eEvalDir(repoRoot), modDir)
	if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		t.Fatalf("portable standalone module dir %q must live outside repo root %q", modDir, repoRoot)
	}

	srcDir := filepath.Join(repoRoot, filepath.FromSlash(srcPkgRel))
	dstPkgDir := filepath.Join(modDir, subPkgName)
	copiedGoFiles := 0
	walkErr := filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, wErr error) error {
		if wErr != nil {
			return wErr
		}
		subRel, rErr := filepath.Rel(srcDir, path)
		if rErr != nil {
			return rErr
		}
		if subRel == "." {
			return os.MkdirAll(dstPkgDir, 0o700)
		}
		targetPath := filepath.Join(dstPkgDir, subRel)
		if d.IsDir() {
			return os.MkdirAll(targetPath, 0o700)
		}
		if strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		raw, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		if mkErr := os.MkdirAll(filepath.Dir(targetPath), 0o700); mkErr != nil {
			return mkErr
		}
		if w2Err := os.WriteFile(targetPath, raw, 0o600); w2Err != nil {
			return w2Err
		}
		if strings.HasSuffix(d.Name(), ".go") {
			copiedGoFiles++
		}
		return nil
	})
	e2eMust(t, walkErr, "copy production package "+srcDir)
	if copiedGoFiles == 0 {
		t.Fatalf("no production .go files copied from %q", srcDir)
	}

	pkgDir := filepath.Join(repoRoot, "pkg")
	goMod := fmt.Sprintf(
		"module %s\n\ngo 1.22.0\n\nrequire github.com/wJiaaa/plume/pkg v0.0.0\n\nreplace github.com/wJiaaa/plume/pkg => %s\n",
		modulePath,
		filepath.ToSlash(pkgDir),
	)
	e2eWriteFile(t, filepath.Join(modDir, "go.mod"), []byte(goMod), 0o600)
	e2eWriteFile(t, filepath.Join(modDir, "cmd", "plugin", "main.go"), []byte(mainSrc), 0o600)

	outBin := filepath.Join(modDir, "portable-"+subPkgName+e2eExeExt())
	cmd := exec.Command("go", "build", "-ldflags=-s -w", "-o", outBin, "./cmd/plugin")
	cmd.Dir = modDir
	cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0", "GOMAXPROCS=2")
	if out, bErr := cmd.CombinedOutput(); bErr != nil {
		t.Fatalf("out-of-repo go build failed for %s: %v\n%s", modulePath, bErr, string(out))
	}

	binBytes, rErr := os.ReadFile(outBin)
	e2eMust(t, rErr, "read portable binary "+modulePath)
	sum := sha256.Sum256(binBytes)
	return binBytes, hex.EncodeToString(sum[:])
}

func newOfficialPlumeTrustPolicy(t *testing.T, keyID string, prefixes []string) (pluginhost.TrustPolicy, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	e2eMust(t, err, "generate official plume ed25519 key")
	if strings.TrimSpace(keyID) == "" {
		keyID = "plume-official-test"
	}
	if len(prefixes) == 0 {
		prefixes = []string{"plume.", "com.plumeai."}
	}
	return pluginhost.TrustPolicy{
		Keys: []pluginhost.TrustedKey{{
			KeyID:              keyID,
			PublicKey:          pub,
			AllowedPrefixes:    slices.Clone(prefixes),
			AllowReservedPlume: true,
		}},
	}, priv
}

func addThirdPartyTrustKey(t *testing.T, policy *pluginhost.TrustPolicy, keyID string, prefixes []string) ed25519.PrivateKey {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	e2eMust(t, err, "generate third-party ed25519 key")
	policy.Keys = append(policy.Keys, pluginhost.TrustedKey{
		KeyID:              keyID,
		PublicKey:          pub,
		AllowedPrefixes:    slices.Clone(prefixes),
		AllowReservedPlume: false,
	})
	return priv
}

func attachPortableStubHTMLSlots(m pluginapi.Manifest) (pluginapi.Manifest, fs.FS) {
	uiMap := fstest.MapFS{}
	slots := slices.Clone(m.UISlots)
	assets := slices.Clone(m.UIAssets)
	for i := range slots {
		if !pluginapi.IsMountableViewSlot(slots[i].Kind) || strings.TrimSpace(slots[i].Entry) != "" {
			continue
		}
		entry := "ui/" + slots[i].ID + ".html"
		body := []byte("<!doctype html><html><body>" + slots[i].ID + "</body></html>")
		sum := sha256.Sum256(body)
		slots[i].Entry = entry
		uiMap[entry] = &fstest.MapFile{Data: body}
		assets = append(assets, pluginapi.AssetDigest{
			Path:   entry,
			SHA256: hex.EncodeToString(sum[:]),
			Size:   int64(len(body)),
		})
	}
	m.UISlots = slots
	m.UIAssets = assets
	if len(uiMap) == 0 {
		return m, nil
	}
	return m, uiMap
}

func assertExternalEmptyMountableRejected(t *testing.T, rawManifest pluginapi.Manifest) {
	t.Helper()
	ext := rawManifest
	ext.ID = "com.plumeai.reject-" + strings.TrimPrefix(rawManifest.ID, "plume.")
	ext.Artifacts = map[string]pluginapi.Artifact{
		pluginhost.CurrentPlatform(): {
			Path:   "bin/" + pluginhost.CurrentPlatform() + "/plugin",
			SHA256: strings.Repeat("a", 64),
			Size:   1024,
		},
	}
	raw, err := json.Marshal(ext)
	e2eMust(t, err, "marshal empty-entry external manifest "+ext.ID)
	if _, err := pluginapi.ParseManifest(raw); err == nil {
		t.Fatalf("external manifest %q with empty-entry mountable slot must be rejected by ParseManifest", ext.ID)
	}
}

func installOfficialSignedPlumePlugin(
	t *testing.T,
	pluginsDir string,
	manifest pluginapi.Manifest,
	binBytes []byte,
	binSHA string,
	uiFS fs.FS,
	keyID string,
	priv ed25519.PrivateKey,
) string {
	t.Helper()
	target := pluginhost.CurrentPlatform()
	artPath := "bin/" + target + "/plugin" + e2eExeExt()
	pluginDir := filepath.Join(pluginsDir, manifest.ID)
	e2eMust(t, os.RemoveAll(pluginDir), "clean plugin dir "+manifest.ID)
	e2eWriteFile(t, filepath.Join(pluginDir, filepath.FromSlash(artPath)), binBytes, 0o700)

	if uiFS != nil {
		err := fs.WalkDir(uiFS, "ui", func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil || d.IsDir() {
				return walkErr
			}
			raw, rErr := fs.ReadFile(uiFS, p)
			if rErr != nil {
				return rErr
			}
			e2eWriteFile(t, filepath.Join(pluginDir, filepath.FromSlash(p)), raw, 0o600)
			return nil
		})
		e2eMust(t, err, "copy ui assets for "+manifest.ID)
	}

	manifest.Artifacts = map[string]pluginapi.Artifact{
		target: {Path: artPath, SHA256: binSHA, Size: int64(len(binBytes))},
	}
	if pluginapi.IsBuiltinNamespace(manifest.ID) {
		aliasCheck := manifest
		aliasCheck.ID = "b." + strings.TrimPrefix(manifest.ID, "plume.")
		e2eMust(t, aliasCheck.Validate(), "manifest.Validate (reserved alias) "+manifest.ID)
	} else {
		e2eMust(t, manifest.Validate(), "manifest.Validate "+manifest.ID)
	}
	rawManifest, err := json.Marshal(manifest)
	e2eMust(t, err, "marshal official manifest "+manifest.ID)
	e2eWriteFile(t, filepath.Join(pluginDir, "manifest.json"), rawManifest, 0o600)
	sigRaw, err := pluginhost.SignManifest(rawManifest, keyID, priv)
	e2eMust(t, err, "sign official manifest "+manifest.ID)
	e2eWriteFile(t, filepath.Join(pluginDir, "manifest.sig"), sigRaw, 0o600)
	return pluginDir
}

type e2eTrackedChild struct {
	pluginhost.Child
	done   chan struct{}
	once   sync.Once
	exited atomic.Bool
}

func (c *e2eTrackedChild) Wait() error {
	err := c.Child.Wait()
	c.exited.Store(true)
	c.once.Do(func() { close(c.done) })
	return err
}

type e2eTrackedLauncher struct {
	base     pluginhost.ProcessLauncher
	mu       sync.Mutex
	children []*e2eTrackedChild
}

func (l *e2eTrackedLauncher) Available() bool { return l.base != nil && l.base.Available() }

func (l *e2eTrackedLauncher) Launch(ctx context.Context, img pluginhost.VerifiedImage, policy pluginhost.LaunchPolicy) (pluginhost.Child, error) {
	raw, err := l.base.Launch(ctx, img, policy)
	if err != nil {
		return nil, err
	}
	ch := &e2eTrackedChild{Child: raw, done: make(chan struct{})}
	l.mu.Lock()
	l.children = append(l.children, ch)
	l.mu.Unlock()
	return ch, nil
}

func (l *e2eTrackedLauncher) assertZeroResidual(t *testing.T) {
	t.Helper()
	l.mu.Lock()
	children := slices.Clone(l.children)
	l.mu.Unlock()
	for _, ch := range children {
		tm := time.NewTimer(3 * time.Second)
		select {
		case <-ch.done:
			tm.Stop()
		case <-tm.C:
			t.Errorf("e2e child pid=%d did not finish Wait() before deadline", ch.PID())
			continue
		}
		e2eWaitUntil(t, 2*time.Second, fmt.Sprintf("child pid=%d exited", ch.PID()), func() bool {
			return ch.exited.Load()
		})
	}
}

func newRealSandboxLauncher(t *testing.T) *e2eTrackedLauncher {
	t.Helper()
	var base pluginhost.ProcessLauncher
	if tz := strings.TrimSpace(os.Getenv("TZ")); tz != "" {
		base = &pluginlauncher.Launcher{
			BaseEnv: func(context.Context) []string { return append(os.Environ(), "TZ="+tz) },
		}
	} else {
		base = pluginlauncher.New()
	}
	if !base.Available() {
		t.Fatalf("ProcessLauncher must be available on %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	return &e2eTrackedLauncher{base: base}
}

func assertCatalogPhaseReady(t *testing.T, rt *pluginruntime.Runtime, pluginID string, wantOrigin pluginhost.PluginOrigin) {
	t.Helper()
	e2eWaitUntil(t, 8*time.Second, pluginID+" reaches PhaseReady", func() bool {
		for _, e := range rt.CatalogSnapshot() {
			if e.ID == pluginID {
				return e.Origin == string(wantOrigin) && e.Status == "enabled" && e.Phase == string(pluginhost.PhaseReady)
			}
		}
		return false
	})
}

func assertForgedBuiltinNamespaceRejected(t *testing.T, rt *pluginruntime.Runtime, spoofID string) {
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

func assertOfficialMarketSupersedesBuiltin(t *testing.T, rt *pluginruntime.Runtime, pluginID, wantVersion string) int {
	t.Helper()
	entry, ok := e2eFindEntry(rt, pluginID)
	if !ok || entry.Origin != pluginhost.OriginMarket || entry.Version != wantVersion ||
		entry.Status != pluginhost.StatusEnabled || !entry.ReservedPlumeAuthorized {
		t.Fatalf("expected %q superseded by official market %s, got ok=%v entry=%+v", pluginID, wantVersion, ok, entry)
	}
	wantShadow := string(pluginhost.OriginBuiltin) + ":" + pluginID
	if !slices.Contains(entry.Shadows, wantShadow) {
		t.Fatalf("expected %q Shadows to record %q, got %v", pluginID, wantShadow, entry.Shadows)
	}
	var extPID int
	e2eWaitUntil(t, 12*time.Second, pluginID+" official market reaches PhaseReady with PID > 0", func() bool {
		cur, found := e2eFindEntry(rt, pluginID)
		if !found || cur.Origin != pluginhost.OriginMarket || cur.Version != wantVersion ||
			cur.Status != pluginhost.StatusEnabled || !cur.ReservedPlumeAuthorized || cur.Phase != pluginhost.PhaseReady {
			return false
		}
		curSnap, snapOK := findCatalogSnapshotEntry(rt, pluginID)
		if !snapOK || curSnap.Phase != string(pluginhost.PhaseReady) {
			return false
		}
		pid, running := rt.Host().RunningPID(pluginID)
		if !running || pid <= 0 || pid == os.Getpid() {
			return false
		}
		extPID = pid
		return true
	})
	return extPID
}

func assertFallbackToBuiltinInProcess(t *testing.T, rt *pluginruntime.Runtime, pluginID, wantVersion string) {
	t.Helper()
	entry, ok := e2eFindEntry(rt, pluginID)
	if !ok || entry.Origin != pluginhost.OriginBuiltin || entry.Version != wantVersion ||
		entry.Status != pluginhost.StatusEnabled || entry.ReservedPlumeAuthorized || entry.Phase == pluginhost.PhaseFaulted {
		t.Fatalf("expected %q lossless fallback to builtin %s, got ok=%v entry=%+v", pluginID, wantVersion, ok, entry)
	}
	e2eWaitUntil(t, 8*time.Second, pluginID+" external PID reclaimed to 0 on builtin fallback", func() bool {
		pid, _ := rt.Host().RunningPID(pluginID)
		if pid != 0 {
			return false
		}
		cur, found := e2eFindEntry(rt, pluginID)
		return found && cur.Origin == pluginhost.OriginBuiltin && cur.Version == wantVersion &&
			cur.Status == pluginhost.StatusEnabled && !cur.ReservedPlumeAuthorized
	})
}

func initPortabilityGitRepo(t *testing.T) string {
	t.Helper()
	dir := e2eEvalDir(t.TempDir())
	runGit := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Plume Portability Test",
			"GIT_AUTHOR_EMAIL=portability@plume.local",
			"GIT_COMMITTER_NAME=Plume Portability Test",
			"GIT_COMMITTER_EMAIL=portability@plume.local",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, string(out))
		}
	}
	runGit("init", "-b", "main")
	runGit("config", "commit.gpgsign", "false")
	runGit("config", "user.name", "Plume Portability Test")
	runGit("config", "user.email", "portability@plume.local")
	e2eWriteFile(t, filepath.Join(dir, "README.md"), []byte("plume portability base\n"), 0o600)
	runGit("add", "README.md")
	runGit("commit", "-m", "initial base commit")
	return dir
}

type surfaceMountKey struct {
	rt        *pluginruntime.Runtime
	pluginID  string
	surfaceID string
}

type surfaceMountRec struct {
	instGenNum uint64
	genTag     string
	seq        uint64
}

var (
	portSurfaceMu     sync.Mutex
	portSurfaceMounts = map[surfaceMountKey]surfaceMountRec{}
)

func recordTestSurfaceMount(rt *pluginruntime.Runtime, pluginID, surfaceID, genTag string, seq uint64) {
	portSurfaceMu.Lock()
	portSurfaceMounts[surfaceMountKey{rt: rt, pluginID: pluginID, surfaceID: surfaceID}] = surfaceMountRec{
		instGenNum: rt.InstanceGen(pluginID),
		genTag:     genTag,
		seq:        seq,
	}
	portSurfaceMu.Unlock()
}

func ensureTestSurfaceMounted(t *testing.T, ctx context.Context, rt *pluginruntime.Runtime, pluginID, surfaceID, sessionID, method string) (string, uint64) {
	t.Helper()
	switch method {
	case "sidechat.set_default_model", "sidechat.open_session", "subagents.select_task", "subagents.stop_task":
		return "", 0
	}
	key := surfaceMountKey{rt: rt, pluginID: pluginID, surfaceID: surfaceID}
	curGenNum := rt.InstanceGen(pluginID)
	portSurfaceMu.Lock()
	rec, ok := portSurfaceMounts[key]
	portSurfaceMu.Unlock()
	if ok && curGenNum > 0 && rec.instGenNum == curGenNum && rec.genTag != "" && rec.seq > 0 {
		return rec.genTag, rec.seq
	}
	kind := pluginapi.UISlotPage
	slotID := surfaceID
	for _, e := range rt.CatalogSnapshot() {
		if e.ID != pluginID {
			continue
		}
		for _, sl := range e.UISlots {
			if sl.ID == surfaceID {
				kind = sl.Kind
				slotID = sl.ID
				break
			}
		}
		break
	}
	_, genTag, err := rt.MountUI(ctx, pluginID, pluginapi.UIMountRequest{
		SurfaceID: surfaceID, SlotID: slotID, Kind: kind, SessionID: sessionID, MountSeq: 1,
	})
	e2eMust(t, err, fmt.Sprintf("mount surface %s/%s", pluginID, surfaceID))
	recordTestSurfaceMount(rt, pluginID, surfaceID, genTag, 1)
	return genTag, 1
}

func invokeUIRPCResult[T any](t *testing.T, ctx context.Context, rt *pluginruntime.Runtime, pluginID string, req pluginapi.UIRPCRequest) T {
	t.Helper()
	gen, seq := ensureTestSurfaceMounted(t, ctx, rt, pluginID, req.SurfaceID, req.SessionID, req.Method)
	resp, err := rt.InvokeUIRPC(ctx, pluginID, gen, seq, req)
	e2eMust(t, err, fmt.Sprintf("%s InvokeUIRPC(%s)", pluginID, req.Method))
	var out T
	e2eMust(t, json.Unmarshal(resp.Result, &out), fmt.Sprintf("%s decode %s result (%s)", pluginID, req.Method, string(resp.Result)))
	return out
}

type portabilityReviewSessionOps struct {
	scratchMgr *scratch.Manager
}

func (o *portabilityReviewSessionOps) ScratchDir(_ context.Context, sessionID string) (string, error) {
	return o.scratchMgr.EnsureSessionDir(sessionID)
}
func (o *portabilityReviewSessionOps) ActiveSession(context.Context) (pluginapi.ActiveSessionContext, error) {
	return pluginapi.ActiveSessionContext{}, nil
}
func (o *portabilityReviewSessionOps) ListJobs(context.Context, string) (any, error) {
	return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "unused")
}
func (o *portabilityReviewSessionOps) StopJob(context.Context, string, string) error {
	return pluginapi.NewError(pluginapi.CodeUnsupported, "unused")
}
func (o *portabilityReviewSessionOps) JobOutput(context.Context, string, string) (string, error) {
	return "", pluginapi.NewError(pluginapi.CodeUnsupported, "unused")
}
func (o *portabilityReviewSessionOps) ListWakeups(context.Context, string) (any, error) {
	return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "unused")
}
func (o *portabilityReviewSessionOps) ScheduleWakeup(context.Context, capext.WakeupScheduleRequest) (capext.WakeupInfo, error) {
	return capext.WakeupInfo{}, pluginapi.NewError(pluginapi.CodeUnsupported, "unused")
}
func (o *portabilityReviewSessionOps) CancelWakeup(context.Context, string, string) error {
	return pluginapi.NewError(pluginapi.CodeUnsupported, "unused")
}
func (o *portabilityReviewSessionOps) CompactSession(context.Context, string, string) (any, error) {
	return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "unused")
}
func (o *portabilityReviewSessionOps) LaunchSession(context.Context, json.RawMessage) (any, error) {
	return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "unused")
}
func (o *portabilityReviewSessionOps) StartSession(context.Context, string, string) (any, error) {
	return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "unused")
}
func (o *portabilityReviewSessionOps) WaitSession(context.Context, string, time.Duration) (any, error) {
	return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "unused")
}
func (o *portabilityReviewSessionOps) ReportSession(context.Context, string) (any, error) {
	return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "unused")
}
func (o *portabilityReviewSessionOps) SteerSession(context.Context, string, string) error {
	return pluginapi.NewError(pluginapi.CodeUnsupported, "unused")
}
func (o *portabilityReviewSessionOps) SendSession(context.Context, string, string) (string, error) {
	return "", pluginapi.NewError(pluginapi.CodeUnsupported, "unused")
}
func (o *portabilityReviewSessionOps) DraftSession(context.Context, string, string) error {
	return pluginapi.NewError(pluginapi.CodeUnsupported, "unused")
}
func (o *portabilityReviewSessionOps) StopSession(context.Context, string) error {
	return pluginapi.NewError(pluginapi.CodeUnsupported, "unused")
}
func (o *portabilityReviewSessionOps) ListModels(context.Context) (any, error) {
	return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "unused")
}
func (o *portabilityReviewSessionOps) ListProjects(context.Context) (any, error) {
	return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "unused")
}
func (o *portabilityReviewSessionOps) PendingApproval(context.Context, string) (any, error) {
	return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "unused")
}

type portabilityPeerOps struct {
	mu       sync.Mutex
	live     map[string]capext.PeerLiveInfo
	sent     []delivery.PeerLetter
	receipts []delivery.LetterReceipt
}

func (p *portabilityPeerOps) LiveStatuses(_ context.Context, sessionIDs []string) map[string]capext.PeerLiveInfo {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make(map[string]capext.PeerLiveInfo, len(sessionIDs))
	for _, id := range sessionIDs {
		if info, ok := p.live[id]; ok {
			out[id] = info
		}
	}
	return out
}

func (p *portabilityPeerOps) OnLetterSent(letter delivery.PeerLetter, receipt delivery.LetterReceipt) {
	p.mu.Lock()
	p.sent = append(p.sent, letter)
	p.receipts = append(p.receipts, receipt)
	p.mu.Unlock()
}
