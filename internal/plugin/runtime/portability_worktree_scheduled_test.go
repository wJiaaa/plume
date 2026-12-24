// portability_worktree_scheduled_test.go 验证 vcs/worktree 纯契约插件在仓库外独立 Go 1.22 模块
// 零源码改写构建后，经 InMemoryTransport 内置 v1.0.0、官方 Ed25519 签名 v2.0.0 真实 OS SandboxLauncher 沙箱接替、
// 第三方未授权密钥冒充拒载，以及卸载市场包无损回落内置 v1.0.0 的完整双路径闭环。
package pluginruntime

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	wt "plume/internal/core/workspace/gitutil/worktree"
	"plume/internal/plugin/builtin/vcs/worktree"
	pluginhost "plume/internal/plugin/host"
	"plume/internal/plugin/runtime/capext"
	capworktree "plume/internal/plugin/runtime/capext/worktree"
	"plume/internal/ui/engines/pluginsurface"
)

const (
	portableWorktreeOfficialKeyID   = "plume-official-worktree-k1"
	portableWorktreeThirdPartyKeyID = "third-party-worktree-k1"
	portableSpoofWorktreeID         = "plume.spoof-worktree"
)

type portabilityDeleteNoteResult struct {
	Show        bool     `json:"show"`
	Title       string   `json:"title,omitempty"`
	Detail      string   `json:"detail,omitempty"`
	Branch      string   `json:"branch,omitempty"`
	Uncommitted []string `json:"uncommitted,omitempty"`
	Unmerged    int      `json:"unmerged,omitempty"`
}

func portabilityRunGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Plume Portability Test",
		"GIT_AUTHOR_EMAIL=portability@plume.local",
		"GIT_COMMITTER_NAME=Plume Portability Test",
		"GIT_COMMITTER_EMAIL=portability@plume.local",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func initPortabilityGitRepo(t *testing.T) string {
	t.Helper()
	dir := e2eEvalDir(t.TempDir())
	portabilityRunGit(t, dir, "init", "-b", "main")
	// 禁用宿主机可能开启的全局 GPG 签名，确保临时仓库内 commit 与 merge 稳定可复现。
	portabilityRunGit(t, dir, "config", "commit.gpgsign", "false")
	portabilityRunGit(t, dir, "config", "user.name", "Plume Portability Test")
	portabilityRunGit(t, dir, "config", "user.email", "portability@plume.local")
	e2eWriteFile(t, filepath.Join(dir, "README.md"), []byte("plume portability base\n"), 0o600)
	portabilityRunGit(t, dir, "add", "README.md")
	portabilityRunGit(t, dir, "commit", "-m", "initial base commit")
	return dir
}

func invokeUIRPCResult[T any](t *testing.T, ctx context.Context, rt *Runtime, pluginID string, req pluginapi.UIRPCRequest) T {
	t.Helper()
	gen, seq := ensureTestSurfaceMounted(t, ctx, rt, pluginID, req.SurfaceID, req.SessionID, req.Method)
	resp, err := rt.InvokeUIRPC(ctx, pluginID, gen, seq, req)
	e2eMust(t, err, fmt.Sprintf("%s InvokeUIRPC(%s)", pluginID, req.Method))
	var out T
	e2eMust(t, json.Unmarshal(resp.Result, &out), fmt.Sprintf("%s decode %s result (%s)", pluginID, req.Method, string(resp.Result)))
	return out
}

func surfaceDocumentContainsText(doc uischema.Document, needle string) bool {
	if strings.Contains(doc.Title, needle) || strings.Contains(doc.Subtitle, needle) || strings.Contains(doc.Badge, needle) {
		return true
	}
	var walk func(nodes []uischema.Node) bool
	walk = func(nodes []uischema.Node) bool {
		for _, n := range nodes {
			if strings.Contains(n.Text, needle) || strings.Contains(n.Label, needle) || strings.Contains(n.Title, needle) {
				return true
			}
			if walk(n.Children) {
				return true
			}
		}
		return false
	}
	return walk(doc.Nodes)
}

func installSignedRawManifestPlugin(
	t *testing.T,
	pluginsDir, pluginID string,
	rawManifest, binBytes []byte,
	keyID string,
	priv ed25519.PrivateKey,
) {
	t.Helper()
	target := pluginhost.CurrentPlatform()
	artPath := "bin/" + target + "/plugin" + e2eExeExt()
	pluginDir := filepath.Join(pluginsDir, pluginID)
	e2eMust(t, os.RemoveAll(pluginDir), "clean raw plugin dir "+pluginID)
	e2eWriteFile(t, filepath.Join(pluginDir, filepath.FromSlash(artPath)), binBytes, 0o700)
	e2eWriteFile(t, filepath.Join(pluginDir, "manifest.json"), rawManifest, 0o600)
	sigRaw, err := pluginhost.SignManifest(rawManifest, keyID, priv)
	e2eMust(t, err, "sign raw manifest "+pluginID)
	e2eWriteFile(t, filepath.Join(pluginDir, "manifest.sig"), sigRaw, 0o600)
}

func assertExternalManifestRejected(t *testing.T, rt *Runtime, pluginID, wantReasonSubstr string) {
	t.Helper()
	entry, ok := e2eFindEntry(rt, pluginID)
	if !ok {
		t.Fatalf("expected invalid external %q to appear as rejected catalog entry", pluginID)
	}
	if entry.Status != pluginhost.StatusDisabled || entry.DisabledCode != pluginapi.CodeInvalidManifest {
		t.Fatalf("invalid external %q must be rejected with CodeInvalidManifest, got %+v", pluginID, entry)
	}
	if wantReasonSubstr != "" && !strings.Contains(entry.DisabledReason, wantReasonSubstr) {
		t.Fatalf("invalid external %q reason %q missing %q", pluginID, entry.DisabledReason, wantReasonSubstr)
	}
	if pid, running := rt.Host().RunningPID(pluginID); running || pid != 0 {
		t.Fatalf("invalid external %q must never start a process, running=%v pid=%d", pluginID, running, pid)
	}
}

func TestPortabilityWorktreeScheduled(t *testing.T) {
	t.Setenv(pluginapi.EnvPluginLocale, "")
	repoRoot := portabilityRepoRoot(t)

	t.Run("Worktree", func(t *testing.T) {
		runPortabilityWorktreeSubtest(t, repoRoot)
	})
}

func runPortabilityWorktreeSubtest(t *testing.T, repoRoot string) {
	ctx := context.Background()

	// 1. 仓库外独立 Go 1.22 模块零源码改动构建 vcs/worktree（仅依赖 github.com/wJiaaa/plume/pkg）。
	worktreeMainSrc := `package main

import (
	"context"
	"os"

	"example.com/portable-worktree/worktree"
	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func main() {
	srv, _ := worktree.NewServer(pluginapi.Identity{
		ID:      "plume.worktree",
		Version: "2.0.0",
		API:     pluginapi.V2_12Range,
	})
	if err := srv.Run(context.Background()); err != nil {
		os.Exit(1)
	}
}
`
	wtBin, wtSHA := buildOutOfRepoPortablePlugin(
		t,
		repoRoot,
		"example.com/portable-worktree",
		"worktree",
		"internal/plugin/builtin/vcs/worktree",
		worktreeMainSrc,
	)

	// 2. 初始化临时真实 Git 仓库、*wt.Coordinator、capworktree.NewCoordinatorWorktreeOps 与真实 SandboxLauncher。
	repo := initPortabilityGitRepo(t)
	dataDir := e2eEvalDir(t.TempDir())
	pluginsDir := filepath.Join(dataDir, "plugins")
	stagingDir := filepath.Join(dataDir, ".plugin-staging")

	coord := wt.NewCoordinator(dataDir)
	var activeMu sync.Mutex
	activeSessions := map[string]bool{}
	setSessionActive := func(sid string, active bool) {
		activeMu.Lock()
		activeSessions[sid] = active
		activeMu.Unlock()
	}
	worktreeOps := capworktree.NewCoordinatorWorktreeOps(coord, capworktree.CoordinatorWorktreeHooks{
		ActiveSessionIDs: func(context.Context) map[string]bool {
			activeMu.Lock()
			defer activeMu.Unlock()
			cp := make(map[string]bool, len(activeSessions))
			for k, v := range activeSessions {
				cp[k] = v
			}
			return cp
		},
	})

	policy, officialPriv := newOfficialPlumeTrustPolicy(t, portableWorktreeOfficialKeyID, []string{"plume.", "com.plumeai."})
	thirdPartyPriv := addThirdPartyTrustKey(t, &policy, portableWorktreeThirdPartyKeyID, []string{"plume.", "thirdparty."})

	// 安装第三方非官方密钥签发的伪造 plume.spoof-worktree，验证独立冒充 plume.* 被严格拒载。
	_, spoofManifest := worktree.NewServer(pluginapi.Identity{
		ID:      portableSpoofWorktreeID,
		Version: "2.0.0",
		API:     pluginapi.V2_12Range,
	})
	installOfficialSignedPlumePlugin(t, pluginsDir, spoofManifest, wtBin, wtSHA, nil, portableWorktreeThirdPartyKeyID, thirdPartyPriv)

	sandboxLauncher := newRealSandboxLauncher(t)
	var surfMu sync.Mutex
	surfState := pluginsurface.NewState(nil)
	var actionMu sync.Mutex
	var hostActions []uischema.HostAction

	rt := NewWithConfig(pluginhost.Config{
		DataDir:    dataDir,
		StagingDir: stagingDir,
		PluginRoots: []pluginhost.PluginRoot{
			{Origin: pluginhost.OriginMarket, Dir: pluginsDir},
		},
		Launcher:    sandboxLauncher,
		TrustPolicy: policy,
	}, func(fn func()) {
		surfMu.Lock()
		defer surfMu.Unlock()
		fn()
	})
	t.Cleanup(func() {
		_ = rt.Close(context.Background())
		sandboxLauncher.assertZeroResidual(t)
	})
	rt.Attach(surfState.SetSurfaces)
	rt.BindExtendedCapabilities(capext.Deps{
		WorktreeOps: worktreeOps,
		DataDir:     dataDir,
	})
	rt.SetHostActionBridge(func(_ context.Context, _ string, act uischema.HostAction) (json.RawMessage, error) {
		actionMu.Lock()
		hostActions = append(hostActions, act)
		actionMu.Unlock()
		return json.RawMessage(`{"ok":true}`), nil
	})

	builtinManifest, builtinRun := worktree.ContractSpec(pluginapi.Identity{
		ID:      worktree.PluginID,
		Version: "1.0.0",
		API:     pluginapi.V2_12Range,
	})
	e2eMust(t, rt.RegisterBuiltinContractPlugin(BuiltinContractSpec{
		Manifest:  builtinManifest,
		RunStream: builtinRun,
	}), "register builtin plume.worktree@1.0.0")

	e2eMust(t, rt.RefreshAndSync(ctx), "initial RefreshAndSync for plume.worktree")
	assertForgedBuiltinNamespaceRejected(t, rt, portableSpoofWorktreeID)

	// 路径 A：进程内 InMemoryTransport OriginBuiltin v1.0.0 完整工作树闭环。
	const sidBuiltin = "sess-wt-builtin"
	sel := true
	wsA, err := coord.PrepareTurnWorkspace(ctx, wt.TurnWorkspaceRequest{
		SessionID:        sidBuiltin,
		ProjectID:        "proj-wt",
		ProjectRoot:      repo,
		FallbackCWD:      repo,
		IsNewSession:     true,
		WorktreeSelected: &sel,
	})
	e2eMust(t, err, "PrepareTurnWorkspace for "+sidBuiltin)
	if !wsA.Created || wsA.CWD == "" || wsA.Record.Branch == "" {
		t.Fatalf("expected created worktree for %s, got %+v", sidBuiltin, wsA)
	}
	setSessionActive(sidBuiltin, true)

	// 提交 1 个新文件并制造 1 个未提交脏文件，随后逐项验证全部 UI RPC。
	e2eWriteFile(t, filepath.Join(wsA.CWD, "builtin_feature.txt"), []byte("builtin worktree commit\n"), 0o600)
	portabilityRunGit(t, wsA.CWD, "add", "builtin_feature.txt")
	portabilityRunGit(t, wsA.CWD, "commit", "-m", "builtin worktree change")
	e2eWriteFile(t, filepath.Join(wsA.CWD, "dirty_builtin.txt"), []byte("uncommitted builtin change\n"), 0o600)

	cfgBefore := invokeUIRPCResult[pluginapi.WorktreeConfigResponse](t, ctx, rt, worktree.PluginID, pluginapi.UIRPCRequest{
		SurfaceID: worktree.SettingsSlotID,
		Method:    "worktree.get_config",
	})
	if cfgBefore.ResolvedRootDir == "" || cfgBefore.Config.KeepLimit <= 0 {
		t.Fatalf("builtin worktree.get_config unexpected: %+v", cfgBefore)
	}
	assertCatalogPhaseReady(t, rt, worktree.PluginID, pluginhost.OriginBuiltin)
	if pid, running := rt.Host().RunningPID(worktree.PluginID); !running || pid != 0 {
		t.Fatalf("builtin plume.worktree must run in-process with pid=0, got running=%v pid=%d", running, pid)
	}
	if stats := rt.Host().Stats(); stats.RunningProcs != 0 {
		t.Fatalf("builtin plume.worktree must spawn 0 external procs, got %+v", stats)
	}

	cfgSaved := invokeUIRPCResult[pluginapi.WorktreeConfigResponse](t, ctx, rt, worktree.PluginID, pluginapi.UIRPCRequest{
		SurfaceID: worktree.SettingsSlotID,
		Method:    "worktree.save_config",
		Args:      json.RawMessage(`{"autoClean":true,"keepLimit":7,"fetchFirst":false}`),
	})
	if !cfgSaved.Config.AutoClean || cfgSaved.Config.KeepLimit != 7 || cfgSaved.Config.FetchFirst {
		t.Fatalf("builtin worktree.save_config unexpected: %+v", cfgSaved)
	}
	cfgReload := invokeUIRPCResult[pluginapi.WorktreeConfigResponse](t, ctx, rt, worktree.PluginID, pluginapi.UIRPCRequest{
		SurfaceID: worktree.SettingsSlotID,
		Method:    "worktree.get_config",
	})
	if !cfgReload.Config.AutoClean || cfgReload.Config.KeepLimit != 7 {
		t.Fatalf("builtin worktree.get_config after save unexpected: %+v", cfgReload)
	}

	statusA := invokeUIRPCResult[pluginapi.WorktreeStatusResponse](t, ctx, rt, worktree.PluginID, pluginapi.UIRPCRequest{
		SurfaceID: worktree.ComposerChipSlotID,
		SessionID: sidBuiltin,
		Method:    "worktree.status",
		Args:      json.RawMessage(`{"sessionId":"sess-wt-builtin","refresh":true}`),
	})
	if !statusA.HasActiveWorktree || statusA.Branch != wsA.Record.Branch || statusA.Base != "main" ||
		!statusA.Exists || !statusA.Dirty || statusA.UnmergedCount != 1 || !slices.Contains(statusA.Uncommitted, "dirty_builtin.txt") {
		t.Fatalf("builtin worktree.status unexpected: %+v", statusA)
	}

	listA := invokeUIRPCResult[pluginapi.WorktreeListResponse](t, ctx, rt, worktree.PluginID, pluginapi.UIRPCRequest{
		SurfaceID: worktree.SettingsSlotID,
		Method:    "worktree.list",
		Args:      json.RawMessage(`{"refresh":true}`),
	})
	if len(listA.Items) != 1 || listA.Items[0].SessionID != sidBuiltin || !listA.Items[0].Dirty || !listA.Items[0].Active || listA.Config.KeepLimit != 7 {
		t.Fatalf("builtin worktree.list unexpected: %+v", listA)
	}

	noteDirtyA := invokeUIRPCResult[portabilityDeleteNoteResult](t, ctx, rt, worktree.PluginID, pluginapi.UIRPCRequest{
		SurfaceID: worktree.DeleteNoteSlotID,
		SessionID: sidBuiltin,
		Method:    "session.deleteNote",
		Args:      json.RawMessage(`{"sessionId":"sess-wt-builtin"}`),
	})
	if !noteDirtyA.Show || noteDirtyA.Branch != wsA.Record.Branch || noteDirtyA.Unmerged != 1 ||
		!slices.Contains(noteDirtyA.Uncommitted, "dirty_builtin.txt") || !strings.Contains(noteDirtyA.Title, wsA.Record.Branch) {
		t.Fatalf("builtin dirty session.deleteNote unexpected: %+v", noteDirtyA)
	}

	// 提交脏文件后经 worktree.merge 合并回基分支 main，验证主仓真实落盘与 deleteNote 风险清零。
	portabilityRunGit(t, wsA.CWD, "add", "dirty_builtin.txt")
	portabilityRunGit(t, wsA.CWD, "commit", "-m", "commit builtin dirty file")
	mergeA := invokeUIRPCResult[pluginapi.WorktreeMergeResponse](t, ctx, rt, worktree.PluginID, pluginapi.UIRPCRequest{
		SurfaceID: worktree.ComposerChipSlotID,
		SessionID: sidBuiltin,
		Method:    "worktree.merge",
		Args:      json.RawMessage(`{"sessionId":"sess-wt-builtin"}`),
	})
	if mergeA.AlreadyUpToDate || mergeA.Commits != 2 || mergeA.BaseBranch != "main" || mergeA.SourceBranch != wsA.Record.Branch || mergeA.MergedCommit == "" {
		t.Fatalf("builtin worktree.merge unexpected: %+v", mergeA)
	}
	for _, f := range []string{"builtin_feature.txt", "dirty_builtin.txt"} {
		if _, statErr := os.Stat(filepath.Join(repo, f)); statErr != nil {
			t.Fatalf("expected merged file %q in main repo after builtin merge: %v", f, statErr)
		}
	}
	noteCleanA := invokeUIRPCResult[portabilityDeleteNoteResult](t, ctx, rt, worktree.PluginID, pluginapi.UIRPCRequest{
		SurfaceID: worktree.DeleteNoteSlotID,
		SessionID: sidBuiltin,
		Method:    "session.deleteNote",
		Args:      json.RawMessage(`{"sessionId":"sess-wt-builtin"}`),
	})
	if noteCleanA.Show || len(noteCleanA.Uncommitted) != 0 || noteCleanA.Unmerged != 0 {
		t.Fatalf("expected clean builtin session.deleteNote after merge, got %+v", noteCleanA)
	}

	// 对抗检查：无 AllowReservedPlume 的第三方密钥冒充更高版本 plume.worktree@3.0.0 绝不接替内置 1.0.0。
	_, thirdPartyV3 := worktree.NewServer(pluginapi.Identity{
		ID:      worktree.PluginID,
		Version: "3.0.0",
		API:     pluginapi.V2_12Range,
	})
	installOfficialSignedPlumePlugin(t, pluginsDir, thirdPartyV3, wtBin, wtSHA, nil, portableWorktreeThirdPartyKeyID, thirdPartyPriv)
	e2eMust(t, rt.RefreshAndSync(ctx), "RefreshAndSync after third-party plume.worktree@3.0.0")
	assertFallbackToBuiltinInProcess(t, rt, worktree.PluginID, "1.0.0")
	if stats := rt.Host().Stats(); stats.RunningProcs != 0 {
		t.Fatalf("third-party plume.worktree@3.0.0 must never launch external process, got %+v", stats)
	}

	// 路径 B：官方 Ed25519 签名 v2.0.0 独立二进制经真实 SandboxLauncher 接替运行（外部 PID > 0）。
	_, officialV2 := worktree.NewServer(pluginapi.Identity{
		ID:      worktree.PluginID,
		Version: "2.0.0",
		API:     pluginapi.V2_12Range,
	})
	installOfficialSignedPlumePlugin(t, pluginsDir, officialV2, wtBin, wtSHA, nil, portableWorktreeOfficialKeyID, officialPriv)
	e2eMust(t, rt.RefreshAndSync(ctx), "RefreshAndSync for official plume.worktree@2.0.0")

	const sidMarket = "sess-wt-market"
	wsB, err := coord.PrepareTurnWorkspace(ctx, wt.TurnWorkspaceRequest{
		SessionID:        sidMarket,
		ProjectID:        "proj-wt",
		ProjectRoot:      repo,
		FallbackCWD:      repo,
		IsNewSession:     true,
		WorktreeSelected: &sel,
	})
	e2eMust(t, err, "PrepareTurnWorkspace for "+sidMarket)
	if !wsB.Created || wsB.CWD == "" || wsB.Record.Branch == "" {
		t.Fatalf("expected created worktree for %s, got %+v", sidMarket, wsB)
	}
	setSessionActive(sidMarket, true)

	e2eWriteFile(t, filepath.Join(wsB.CWD, "market_feature.txt"), []byte("sandbox market commit\n"), 0o600)
	portabilityRunGit(t, wsB.CWD, "add", "market_feature.txt")
	portabilityRunGit(t, wsB.CWD, "commit", "-m", "sandbox market change")
	e2eWriteFile(t, filepath.Join(wsB.CWD, "dirty_market.txt"), []byte("sandbox dirty file\n"), 0o600)

	// plume.worktree 声明 ActivationOnDemand，首次 UI RPC 触发 SandboxLauncher 按需拉起外部 v2.0.0 进程。
	statusB := invokeUIRPCResult[pluginapi.WorktreeStatusResponse](t, ctx, rt, worktree.PluginID, pluginapi.UIRPCRequest{
		SurfaceID: worktree.ComposerChipSlotID,
		SessionID: sidMarket,
		Method:    "worktree.status",
		Args:      json.RawMessage(`{"sessionId":"sess-wt-market","refresh":true}`),
	})
	extPID := assertOfficialMarketSupersedesBuiltin(t, rt, worktree.PluginID, "2.0.0")
	if extPID <= 0 {
		t.Fatalf("expected external SandboxLauncher PID > 0 for plume.worktree@2.0.0, got %d", extPID)
	}
	if !statusB.HasActiveWorktree || statusB.Branch != wsB.Record.Branch || statusB.Base != "main" ||
		!statusB.Exists || !statusB.Dirty || statusB.UnmergedCount != 1 || !slices.Contains(statusB.Uncommitted, "dirty_market.txt") {
		t.Fatalf("market v2.0.0 worktree.status unexpected: %+v", statusB)
	}

	listB := invokeUIRPCResult[pluginapi.WorktreeListResponse](t, ctx, rt, worktree.PluginID, pluginapi.UIRPCRequest{
		SurfaceID: worktree.SettingsSlotID,
		Method:    "worktree.list",
		Args:      json.RawMessage(`{"refresh":true}`),
	})
	if len(listB.Items) != 2 || listB.Config.KeepLimit != 7 || !listB.Config.AutoClean {
		t.Fatalf("market v2.0.0 worktree.list unexpected (expected 2 items & preserved config): %+v", listB)
	}

	noteDirtyB := invokeUIRPCResult[portabilityDeleteNoteResult](t, ctx, rt, worktree.PluginID, pluginapi.UIRPCRequest{
		SurfaceID: worktree.DeleteNoteSlotID,
		SessionID: sidMarket,
		Method:    "session.deleteNote",
		Args:      json.RawMessage(`{"sessionId":"sess-wt-market"}`),
	})
	if !noteDirtyB.Show || noteDirtyB.Branch != wsB.Record.Branch || noteDirtyB.Unmerged != 1 ||
		!slices.Contains(noteDirtyB.Uncommitted, "dirty_market.txt") {
		t.Fatalf("market v2.0.0 dirty session.deleteNote unexpected: %+v", noteDirtyB)
	}

	// 脏树直接 merge 必须报错且不破坏未提交文件；提交后执行 merge 合并至 main 并验证幂等查询。
	wtGen, wtSeq := ensureTestSurfaceMounted(t, ctx, rt, worktree.PluginID, worktree.ComposerChipSlotID, sidMarket, "worktree.merge")
	if _, dirtyMergeErr := rt.InvokeUIRPC(ctx, worktree.PluginID, wtGen, wtSeq, pluginapi.UIRPCRequest{
		SurfaceID: worktree.ComposerChipSlotID,
		SessionID: sidMarket,
		Method:    "worktree.merge",
		Args:      json.RawMessage(`{"sessionId":"sess-wt-market"}`),
	}); dirtyMergeErr == nil {
		t.Fatal("market v2.0.0 worktree.merge on dirty worktree must fail")
	}

	portabilityRunGit(t, wsB.CWD, "add", "dirty_market.txt")
	portabilityRunGit(t, wsB.CWD, "commit", "-m", "commit market dirty file")
	mergeB := invokeUIRPCResult[pluginapi.WorktreeMergeResponse](t, ctx, rt, worktree.PluginID, pluginapi.UIRPCRequest{
		SurfaceID: worktree.ComposerChipSlotID,
		SessionID: sidMarket,
		Method:    "worktree.merge",
		Args:      json.RawMessage(`{"sessionId":"sess-wt-market"}`),
	})
	if mergeB.AlreadyUpToDate || mergeB.Commits != 2 || mergeB.BaseBranch != "main" || mergeB.SourceBranch != wsB.Record.Branch || mergeB.MergedCommit == "" {
		t.Fatalf("market v2.0.0 worktree.merge unexpected: %+v", mergeB)
	}
	for _, f := range []string{"market_feature.txt", "dirty_market.txt"} {
		if _, statErr := os.Stat(filepath.Join(repo, f)); statErr != nil {
			t.Fatalf("expected merged file %q in main repo after market merge: %v", f, statErr)
		}
	}
	mergeIdempotent := invokeUIRPCResult[pluginapi.WorktreeMergeResponse](t, ctx, rt, worktree.PluginID, pluginapi.UIRPCRequest{
		SurfaceID: worktree.ComposerChipSlotID,
		SessionID: sidMarket,
		Method:    "worktree.merge",
		Args:      json.RawMessage(`{"sessionId":"sess-wt-market"}`),
	})
	if !mergeIdempotent.AlreadyUpToDate {
		t.Fatalf("expected AlreadyUpToDate on second market worktree.merge, got %+v", mergeIdempotent)
	}
	noteCleanB := invokeUIRPCResult[portabilityDeleteNoteResult](t, ctx, rt, worktree.PluginID, pluginapi.UIRPCRequest{
		SurfaceID: worktree.DeleteNoteSlotID,
		SessionID: sidMarket,
		Method:    "session.deleteNote",
		Args:      json.RawMessage(`{"sessionId":"sess-wt-market"}`),
	})
	if noteCleanB.Show {
		t.Fatalf("expected clean market session.deleteNote after merge, got %+v", noteCleanB)
	}

	// 路径 C：卸载市场包后外部 PID 归 0 并无损回落内置 v1.0.0，继续正常响应 worktree.status。
	e2eMust(t, os.RemoveAll(filepath.Join(pluginsDir, worktree.PluginID)), "uninstall market plume.worktree")
	e2eMust(t, rt.RefreshAndSync(ctx), "RefreshAndSync after uninstalling market plume.worktree")
	assertFallbackToBuiltinInProcess(t, rt, worktree.PluginID, "1.0.0")
	if stats := rt.Host().Stats(); stats.RunningProcs != 0 {
		t.Fatalf("expected 0 external RunningProcs after plume.worktree fallback, got %+v", stats)
	}
	if entry, found := e2eFindEntry(rt, worktree.PluginID); !found || len(entry.Shadows) != 0 {
		t.Fatalf("expected plume.worktree Shadows cleared after uninstall, found=%v shadows=%v", found, entry.Shadows)
	}

	statusFallback := invokeUIRPCResult[pluginapi.WorktreeStatusResponse](t, ctx, rt, worktree.PluginID, pluginapi.UIRPCRequest{
		SurfaceID: worktree.ComposerChipSlotID,
		SessionID: sidMarket,
		Method:    "worktree.status",
		Args:      json.RawMessage(`{"sessionId":"sess-wt-market","refresh":true}`),
	})
	if !statusFallback.HasActiveWorktree || statusFallback.Branch != wsB.Record.Branch || statusFallback.Dirty || statusFallback.UnmergedCount != 0 {
		t.Fatalf("fallback builtin worktree.status unexpected: %+v", statusFallback)
	}
	assertCatalogPhaseReady(t, rt, worktree.PluginID, pluginhost.OriginBuiltin)
	if pid, running := rt.Host().RunningPID(worktree.PluginID); !running || pid != 0 {
		t.Fatalf("fallback builtin plume.worktree must run in-process with pid=0, got running=%v pid=%d", running, pid)
	}
	if stats := rt.Host().Stats(); stats.RunningProcs != 0 {
		t.Fatalf("fallback builtin plume.worktree must have 0 external RunningProcs, got %+v", stats)
	}
	actionMu.Lock()
	notifyCount := len(hostActions)
	actionMu.Unlock()
	if notifyCount == 0 {
		t.Fatal("expected worktree save_config/merge to emit HostActionNotify feedback")
	}
}
