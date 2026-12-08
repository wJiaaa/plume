// engines_cache_test.go 实证单飞登录 PATH 缓存、纯本地 os.Stat cliBinaryStatDigest 指纹、
// _engine-catalog-cache.json 磁盘命中零子进程、空列表/报错绝不写正缓存及 Force:true 强刷暴露错误。
package extproviders

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func writeFakeExecutable(t *testing.T, dir, name string, content []byte) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	full := filepath.Join(dir, name)
	if err := os.WriteFile(full, content, 0o755); err != nil {
		t.Fatalf("write %s: %v", full, err)
	}
	return full
}

func TestAgentRegistryDiskCacheHitSpawnsZeroPluginRPCsAndInvalidatesOnFingerprintChange(t *testing.T) {
	dataDir := t.TempDir()
	homeDir := t.TempDir()
	binDir := filepath.Join(homeDir, ".agent-tools", "bin")
	binName := "demo-cli"
	if runtime.GOOS == "windows" {
		binName = "demo-cli.exe"
	}
	binPath := writeFakeExecutable(t, binDir, binName, []byte("#!/bin/sh\necho v1\n"))

	const pid = "com.example.cached"
	decl := []pluginapi.EngineDecl{{ID: "runner", DisplayName: "Demo Runner"}}
	meta := EnginePluginMetaFromCapabilities("1.0.0", "sha-manifest-v1", []pluginapi.CapabilityGrant{{
		Name:     pluginapi.CapProcessStdio,
		Binaries: []string{"demo-cli"},
		SearchHints: []pluginapi.BinarySearchHint{
			{Root: pluginapi.SearchHintRootHome, Subpath: ".agent-tools/bin"},
		},
	}})
	agentID := AgentID(pid, "runner")

	// 1. 首次冷启动未命中磁盘缓存：调用 1 次 ListEngineModels 并原子落盘。
	inv1 := newFakeEngineInvoker()
	inv1.models[pid] = []pluginapi.EngineModel{{EngineID: "runner", ModelID: "demo-1", Name: "Demo 1", ContextWindow: 128000}}
	inv1.commands[pid] = []pluginapi.EngineSlashCommand{{EngineID: "runner", Name: "inspect", Description: "Inspect repo"}}

	ar1 := NewAgentRegistry(AgentRegistryConfig{Invoker: inv1, DataDir: dataDir})
	ar1.envOverride = map[string]string{"HOME": homeDir, "PATH": ""}
	ar1.pathResolver = newLoginPathResolver(func() bool { return false }, nil, func() string { return "" }, runtime.GOOS)
	if _, err := ar1.SyncPlugin(pid, meta, decl); err != nil {
		t.Fatal(err)
	}
	models1 := ar1.ModelsForAgent(agentID)
	if len(models1) != 1 || models1[0].Model.ModelID != "demo-1" || inv1.callCount(pid) != 1 {
		t.Fatalf("cold start mismatch: models=%+v calls=%d", models1, inv1.callCount(pid))
	}
	cacheFile := EngineCatalogCachePath(dataDir)
	if _, err := os.Stat(cacheFile); err != nil {
		t.Fatalf("expected disk cache created at %s: %v", cacheFile, err)
	}

	// 2. 新建 AgentRegistry 模拟重启，同指纹命中磁盘缓存：拉起插件子进程 / ListEngineModels 次数必须严格为 0！
	inv2 := newFakeEngineInvoker()
	inv2.listErr[pid] = errors.New("must not be invoked on disk cache hit")
	ar2 := NewAgentRegistry(AgentRegistryConfig{Invoker: inv2, DataDir: dataDir})
	ar2.envOverride = map[string]string{"HOME": homeDir, "PATH": ""}
	ar2.pathResolver = newLoginPathResolver(func() bool { return false }, nil, func() string { return "" }, runtime.GOOS)
	if _, err := ar2.SyncPlugin(pid, meta, decl); err != nil {
		t.Fatal(err)
	}
	models2 := ar2.ModelsForAgent(agentID)
	if inv2.callCount(pid) != 0 {
		t.Fatalf("disk cache hit must spawn 0 plugin RPCs, got %d", inv2.callCount(pid))
	}
	if len(models2) != 1 || models2[0].Model.ModelID != "demo-1" {
		t.Fatalf("unexpected cached models: %+v", models2)
	}
	if info, ok := ar2.FindAgent(agentID); !ok || !info.FromCache || info.Status != AgentStatusReady || info.ModelCount != 1 {
		t.Fatalf("expected FromCache=true Ready agent info, got ok=%v info=%+v", ok, info)
	}
	if cmds := ar2.SlashCommands(agentID, ""); len(cmds) != 1 || cmds[0].Name != "inspect" {
		t.Fatalf("expected cached slash commands restored without RPC, got %+v", cmds)
	}

	// 3. 修改本地 CLI 二进制大小/mtime -> cliBinaryStatDigest 变化 -> 自动失效并触发 1 次重探测。
	future := time.Now().Add(5 * time.Second)
	writeFakeExecutable(t, binDir, binName, []byte("#!/bin/sh\necho v2-upgraded-binary\n"))
	if err := os.Chtimes(binPath, future, future); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	inv3 := newFakeEngineInvoker()
	inv3.models[pid] = []pluginapi.EngineModel{{EngineID: "runner", ModelID: "demo-2", Name: "Demo 2"}}
	ar3 := NewAgentRegistry(AgentRegistryConfig{Invoker: inv3, DataDir: dataDir})
	ar3.envOverride = map[string]string{"HOME": homeDir, "PATH": ""}
	ar3.pathResolver = newLoginPathResolver(func() bool { return false }, nil, func() string { return "" }, runtime.GOOS)
	if _, err := ar3.SyncPlugin(pid, meta, decl); err != nil {
		t.Fatal(err)
	}
	models3 := ar3.ModelsForAgent(agentID)
	if inv3.callCount(pid) != 1 || len(models3) != 1 || models3[0].Model.ModelID != "demo-2" {
		t.Fatalf("binary stat change must invalidate cache: calls=%d models=%+v", inv3.callCount(pid), models3)
	}

	// 4. 修改 manifestSHA256 -> 缓存失效并触发重探测。
	metaV2 := meta
	metaV2.ManifestSHA256 = "sha-manifest-v2"
	inv4 := newFakeEngineInvoker()
	inv4.models[pid] = []pluginapi.EngineModel{{EngineID: "runner", ModelID: "demo-3", Name: "Demo 3"}}
	ar4 := NewAgentRegistry(AgentRegistryConfig{Invoker: inv4, DataDir: dataDir})
	ar4.envOverride = map[string]string{"HOME": homeDir, "PATH": ""}
	ar4.pathResolver = newLoginPathResolver(func() bool { return false }, nil, func() string { return "" }, runtime.GOOS)
	if _, err := ar4.SyncPlugin(pid, metaV2, decl); err != nil {
		t.Fatal(err)
	}
	models4 := ar4.ModelsForAgent(agentID)
	if inv4.callCount(pid) != 1 || len(models4) != 1 || models4[0].Model.ModelID != "demo-3" {
		t.Fatalf("manifest SHA change must invalidate cache: calls=%d models=%+v", inv4.callCount(pid), models4)
	}
}

func TestSingleflightLoginPathProbedAtMostOnceUnderConcurrency(t *testing.T) {
	dataDir := t.TempDir()
	binDir := t.TempDir()
	binName := "sf-cli"
	if runtime.GOOS == "windows" {
		binName = "sf-cli.exe"
	}
	writeFakeExecutable(t, binDir, binName, []byte("#!/bin/sh\necho ok\n"))

	var probeCalls atomic.Int32
	probeStarted := make(chan struct{}, 1)
	releaseProbe := make(chan struct{})
	resolver := newLoginPathResolver(
		func() bool { return true },
		func() string {
			probeCalls.Add(1)
			select {
			case probeStarted <- struct{}{}:
			default:
			}
			<-releaseProbe
			return binDir
		},
		func() string { return "/usr/bin:/bin" },
		"darwin",
	)

	// 直接并发 32 协程查询 Resolve()，验证登录 Shell PATH 最多探测 1 次。
	const workers = 32
	results := make([]string, workers)
	var wg sync.WaitGroup
	for i := range workers {
		wg.Go(func() { results[i] = resolver.Resolve() })
	}
	<-probeStarted
	close(releaseProbe)
	wg.Wait()

	if got := probeCalls.Load(); got != 1 {
		t.Fatalf("concurrent login PATH probe count = %d, want 1", got)
	}
	for i, res := range results {
		if res == "" || res != results[0] {
			t.Fatalf("worker %d got inconsistent PATH %q vs %q", i, res, results[0])
		}
	}

	// 进一步验证多插件并发 ModelsForAgent 复用同一个单飞登录 PATH 解析器，探测次数仍严格 <= 1。
	var regProbeCalls atomic.Int32
	regResolver := newLoginPathResolver(
		func() bool { return true },
		func() string {
			regProbeCalls.Add(1)
			return binDir
		},
		func() string { return "/usr/bin" },
		"darwin",
	)
	inv := newFakeEngineInvoker()
	ar := NewAgentRegistry(AgentRegistryConfig{Invoker: inv, DataDir: dataDir})
	ar.pathResolver = regResolver
	ar.goosOverride = "darwin"
	ar.envOverride = map[string]string{"PATH": "/usr/bin"}

	for i := range 6 {
		pid := "com.example.p" + string(rune('a'+i))
		inv.models[pid] = []pluginapi.EngineModel{{EngineID: "eng", ModelID: "m-" + pid, Name: "M"}}
		meta := EnginePluginMeta{Version: "1.0.0", ManifestSHA256: "sha", Binaries: []string{"sf-cli"}}
		if _, err := ar.SyncPlugin(pid, meta, []pluginapi.EngineDecl{{ID: "eng", DisplayName: pid}}); err != nil {
			t.Fatal(err)
		}
	}
	var qwg sync.WaitGroup
	for range 12 {
		qwg.Go(func() {
			if models := ar.AllEngineModels(); len(models) != 6 {
				t.Errorf("expected 6 models across plugins, got %d", len(models))
			}
		})
	}
	qwg.Wait()
	if got := regProbeCalls.Load(); got > 1 {
		t.Fatalf("concurrent AgentRegistry model queries probed login PATH %d times, want <= 1", got)
	}
}

func TestEmptyModelsAndErrorsNeverWritePositiveDiskCache(t *testing.T) {
	dataDir := t.TempDir()
	const emptyPID = "com.example.empty"
	const errPID = "com.example.fail"

	inv := newFakeEngineInvoker()
	inv.models[emptyPID] = nil // 返回空模型列表
	inv.listErr[errPID] = errors.New("cli not authenticated")

	ar := NewAgentRegistry(AgentRegistryConfig{Invoker: inv, DataDir: dataDir})
	meta := EnginePluginMeta{Version: "1.0.0", ManifestSHA256: "sha-1"}
	_, _ = ar.SyncPlugin(emptyPID, meta, []pluginapi.EngineDecl{{ID: "e1", DisplayName: "Empty"}})
	_, _ = ar.SyncPlugin(errPID, meta, []pluginapi.EngineDecl{{ID: "e2", DisplayName: "Fail"}})

	if got := ar.AllEngineModels(); len(got) != 0 {
		t.Fatalf("expected 0 models, got %+v", got)
	}
	cachePath := EngineCatalogCachePath(dataDir)
	if _, err := os.Stat(cachePath); !errors.Is(err, os.ErrNotExist) {
		raw, _ := os.ReadFile(cachePath)
		t.Fatalf("empty/error results must never write positive disk cache, found file: %s", string(raw))
	}

	// 验证下次查询依然可穿透重探，而不会被负缓存锁死。
	inv.mu.Lock()
	inv.models[emptyPID] = []pluginapi.EngineModel{{EngineID: "e1", ModelID: "now-available", Name: "Now Available"}}
	inv.mu.Unlock()
	recovered := ar.ModelsForAgent(AgentID(emptyPID, "e1"))
	if len(recovered) != 1 || recovered[0].Model.ModelID != "now-available" {
		t.Fatalf("expected recovery after initial empty response, got %+v", recovered)
	}
}

func TestCorruptDiskCacheDiscardedAndRebuiltAtomically(t *testing.T) {
	dataDir := t.TempDir()
	cachePath := EngineCatalogCachePath(dataDir)
	if err := os.MkdirAll(filepath.Dir(cachePath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cachePath, []byte("{corrupt-json!!!"), 0o600); err != nil {
		t.Fatal(err)
	}

	const pid = "com.example.rebuild"
	inv := newFakeEngineInvoker()
	inv.models[pid] = []pluginapi.EngineModel{{EngineID: "eng", ModelID: "m1", Name: "M1"}}
	ar := NewAgentRegistry(AgentRegistryConfig{Invoker: inv, DataDir: dataDir})
	meta := EnginePluginMeta{Version: "1.0.0", ManifestSHA256: "sha-1"}
	_, _ = ar.SyncPlugin(pid, meta, []pluginapi.EngineDecl{{ID: "eng", DisplayName: "Rebuild"}})

	models := ar.ModelsForAgent(AgentID(pid, "eng"))
	if len(models) != 1 || models[0].Model.ModelID != "m1" || inv.callCount(pid) != 1 {
		t.Fatalf("expected fallback RPC and rebuild after corrupt cache: models=%+v calls=%d", models, inv.callCount(pid))
	}

	// 重建后新的 AgentRegistry 应能无报错命中磁盘缓存且 0 次 RPC。
	inv2 := newFakeEngineInvoker()
	ar2 := NewAgentRegistry(AgentRegistryConfig{Invoker: inv2, DataDir: dataDir})
	_, _ = ar2.SyncPlugin(pid, meta, []pluginapi.EngineDecl{{ID: "eng", DisplayName: "Rebuild"}})
	models2 := ar2.ModelsForAgent(AgentID(pid, "eng"))
	if inv2.callCount(pid) != 0 || len(models2) != 1 || models2[0].Model.ModelID != "m1" {
		t.Fatalf("rebuilt disk cache must serve hit with 0 RPCs: calls=%d models=%+v", inv2.callCount(pid), models2)
	}
}

func TestRefreshAgentBypassesCacheWithForceTrueAndExposesRealErrors(t *testing.T) {
	dataDir := t.TempDir()
	const pid = "com.example.force"
	agentID := AgentID(pid, "codex")
	meta := EnginePluginMeta{Version: "1.0.0", ManifestSHA256: "sha-1"}
	decls := []pluginapi.EngineDecl{{ID: "codex", DisplayName: "Codex"}}

	inv := newFakeEngineInvoker()
	inv.models[pid] = []pluginapi.EngineModel{{EngineID: "codex", ModelID: "gpt-v1", Name: "GPT v1"}}
	ar := NewAgentRegistry(AgentRegistryConfig{Invoker: inv, DataDir: dataDir})
	_, _ = ar.SyncPlugin(pid, meta, decls)

	// 先预热缓存。
	if got := ar.ModelsForAgent(agentID); len(got) != 1 || got[0].Model.ModelID != "gpt-v1" {
		t.Fatalf("warmup failed: %+v", got)
	}

	// 更新远端模型并调用 RefreshAgent：必须跳过内存/磁盘缓存并发送 Force:true + EngineID + CWD。
	inv.mu.Lock()
	inv.models[pid] = []pluginapi.EngineModel{{EngineID: "codex", ModelID: "gpt-v2", Name: "GPT v2"}}
	inv.commands[pid] = []pluginapi.EngineSlashCommand{{EngineID: "codex", Name: "proj-cmd", Description: "Local cmd"}}
	inv.mu.Unlock()

	refreshed, err := ar.RefreshAgent(context.Background(), agentID, "/ws/my-proj")
	if err != nil {
		t.Fatalf("RefreshAgent failed: %v", err)
	}
	if len(refreshed) != 1 || refreshed[0].Model.ModelID != "gpt-v2" {
		t.Fatalf("expected gpt-v2 after Force refresh, got %+v", refreshed)
	}
	reqs := inv.listReqs(pid)
	last := reqs[len(reqs)-1]
	if !last.Force || last.EngineID != "codex" || last.CWD != filepath.Clean("/ws/my-proj") {
		t.Fatalf("RefreshAgent must send Force:true + EngineID + CWD, got %+v", last)
	}
	// 新实例读取磁盘缓存应拿到刷新后的 gpt-v2（0 RPC）。
	invCheck := newFakeEngineInvoker()
	arCheck := NewAgentRegistry(AgentRegistryConfig{Invoker: invCheck, DataDir: dataDir})
	_, _ = arCheck.SyncPlugin(pid, meta, decls)
	if got := arCheck.ModelsForAgent(agentID); invCheck.callCount(pid) != 0 || len(got) != 1 || got[0].Model.ModelID != "gpt-v2" {
		t.Fatalf("disk cache should reflect refreshed gpt-v2 with 0 RPCs: calls=%d got=%+v", invCheck.callCount(pid), got)
	}

	// 当插件在 Force:true 强刷时报错，必须直接暴露真实错误给调用方，绝不吞错！
	wantErr := pluginapi.NewError(pluginapi.CodeProcessExited, "codex login expired")
	inv.mu.Lock()
	inv.listErr[pid] = wantErr
	inv.mu.Unlock()

	_, err = ar.RefreshAgent(context.Background(), agentID, "")
	if !errors.Is(err, wantErr) {
		t.Fatalf("RefreshAgent must expose real error without swallowing, got %v", err)
	}
	if info, ok := ar.FindAgent(agentID); !ok || info.Status != AgentStatusError || info.LastError != wantErr.Error() {
		t.Fatalf("expected AgentStatusError recorded after failed RefreshAgent, got ok=%v info=%+v", ok, info)
	}

	// 内置代理与不存在代理边界行为。
	if m, err := ar.RefreshAgent(context.Background(), DefaultHarnessID, ""); err != nil || len(m) != 0 {
		t.Fatalf("RefreshAgent(DefaultHarnessID) = (%+v, %v), want (nil, nil)", m, err)
	}
	if _, err := ar.RefreshAgent(context.Background(), "eng-missing-agent", ""); err == nil {
		t.Fatal("RefreshAgent(missing) must return error")
	}
}
