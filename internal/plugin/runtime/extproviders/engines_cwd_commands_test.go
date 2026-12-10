// engines_cwd_commands_test.go 验证 AgentRegistry.CommandsForCWD 按工作目录异步缓存、特性门控、负缓存退避与并发失效隔离。
package extproviders

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

type featureFakeInvoker struct {
	*fakeEngineInvoker
	mu       sync.Mutex
	features map[string]map[string]bool
	known    map[string]bool
}

func (f *featureFakeInvoker) PluginHasFeature(pluginID, feature string) (bool, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.known[pluginID] {
		return false, false
	}
	return f.features[pluginID][feature], true
}

func TestAgentRegistryCommandsForCWDAndInvalidation(t *testing.T) {
	var (
		mu      sync.Mutex
		reqCWDs []string
		notify  = make(chan string, 8)
	)
	inv := newFakeEngineInvoker()
	inv.listFn = func(_ context.Context, _ string, req pluginapi.EngineModelsRequest) (pluginapi.EngineModelsResponse, error) {
		mu.Lock()
		reqCWDs = append(reqCWDs, req.CWD)
		mu.Unlock()
		cmds := []pluginapi.EngineSlashCommand{{EngineID: "codex", Name: "global-cmd", Description: "global"}}
		if req.CWD == "/ws/proj-a" {
			cmds = append(cmds, pluginapi.EngineSlashCommand{EngineID: "codex", Name: "proj-a-skill", Description: "local"})
		}
		return pluginapi.EngineModelsResponse{
			Models:   []pluginapi.EngineModel{{EngineID: "codex", ModelID: "m1", Name: "M1"}},
			Commands: cmds,
		}, nil
	}

	hub := NewAgentRegistry(AgentRegistryConfig{Invoker: inv})
	hub.SetBaseContext(t.Context())
	hub.OnCWDCommandsChanged(func(pid string) {
		select {
		case notify <- pid:
		default:
		}
	})

	if _, err := hub.SyncPlugin("com.plumeai.codex", EnginePluginMeta{}, []pluginapi.EngineDecl{{ID: "codex", DisplayName: "Codex"}}); err != nil {
		t.Fatal(err)
	}
	_ = hub.AllEngineModels()

	provID := AgentID("com.plumeai.codex", "codex")
	initial := hub.SlashCommands(provID, "/ws/proj-a")
	if len(initial) != 1 || initial[0].Name != "global-cmd" {
		t.Fatalf("expected non-blocking global fallback on first miss, got %+v", initial)
	}

	select {
	case <-notify:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for async cwd commands fetch")
	}

	cached := hub.SlashCommands(provID, "/ws/proj-a")
	if len(cached) != 2 || cached[1].Name != "proj-a-skill" {
		t.Fatalf("expected project-local command after async fetch, got %+v", cached)
	}

	hub.OnProviderChanged("com.plumeai.codex")
	_ = hub.SlashCommands(provID, "/ws/proj-a")
	select {
	case <-notify:
	case <-time.After(2 * time.Second):
		t.Fatal("expected cache invalidated after OnProviderChanged")
	}

	mu.Lock()
	sawProjA := 0
	for _, c := range reqCWDs {
		if c == "/ws/proj-a" {
			sawProjA++
		}
	}
	mu.Unlock()
	if sawProjA < 2 {
		t.Fatalf("expected >=2 engine.models calls with cwd=/ws/proj-a, got %v", reqCWDs)
	}
}

func TestAgentRegistryCommandsForCWDLegacyGateNegativeCacheAndABAGuard(t *testing.T) {
	// 1. 旧版插件握手已知不支持 engine.ext.v1：零 CWD RPC。
	var legacyCWDCalls atomic.Int32
	base := newFakeEngineInvoker()
	base.listFn = func(_ context.Context, _ string, req pluginapi.EngineModelsRequest) (pluginapi.EngineModelsResponse, error) {
		if req.CWD != "" {
			legacyCWDCalls.Add(1)
		}
		return pluginapi.EngineModelsResponse{
			Models:   []pluginapi.EngineModel{{EngineID: "codex", ModelID: "m1", Name: "M1"}},
			Commands: []pluginapi.EngineSlashCommand{{EngineID: "codex", Name: "global"}},
		}, nil
	}
	fInv := &featureFakeInvoker{
		fakeEngineInvoker: base,
		features:          map[string]map[string]bool{"legacy.plug": {}},
		known:             map[string]bool{"legacy.plug": true},
	}
	hub := NewAgentRegistry(AgentRegistryConfig{Invoker: fInv})
	_, _ = hub.SyncPlugin("legacy.plug", EnginePluginMeta{}, []pluginapi.EngineDecl{{ID: "codex", DisplayName: "Codex"}})
	_ = hub.AllEngineModels()
	provID := AgentID("legacy.plug", "codex")
	for range 5 {
		got := hub.SlashCommands(provID, "/ws/p1")
		if len(got) != 1 || got[0].Name != "global" {
			t.Fatalf("expected global fallback, got %+v", got)
		}
	}
	if legacyCWDCalls.Load() != 0 {
		t.Fatalf("known legacy plugin must receive 0 cwd RPCs, got %d", legacyCWDCalls.Load())
	}

	// 2. 未知特性插件首次返回 CodeInvalidArgument（unknown field cwd）：写入负缓存停止后续 RPC 风暴。
	var invalidCalls atomic.Int32
	invDone := make(chan struct{}, 2)
	inv2 := newFakeEngineInvoker()
	inv2.listFn = func(_ context.Context, _ string, req pluginapi.EngineModelsRequest) (pluginapi.EngineModelsResponse, error) {
		if req.CWD != "" {
			invalidCalls.Add(1)
			select {
			case invDone <- struct{}{}:
			default:
			}
			return pluginapi.EngineModelsResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, `engine.models: unknown field "cwd"`)
		}
		return pluginapi.EngineModelsResponse{
			Models:   []pluginapi.EngineModel{{EngineID: "codex", ModelID: "m1", Name: "M1"}},
			Commands: []pluginapi.EngineSlashCommand{{EngineID: "codex", Name: "global"}},
		}, nil
	}
	hub2 := NewAgentRegistry(AgentRegistryConfig{Invoker: inv2})
	_, _ = hub2.SyncPlugin("old.plug", EnginePluginMeta{}, []pluginapi.EngineDecl{{ID: "codex", DisplayName: "Codex"}})
	_ = hub2.AllEngineModels()
	prov2 := AgentID("old.plug", "codex")
	_ = hub2.SlashCommands(prov2, "/ws/p2")
	<-invDone
	// 等待 goroutine 落入负缓存。
	deadline := time.After(time.Second)
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		hub2.cwdCache.mu.Lock()
		marked := hub2.cwdCache.unsupported[prov2] && !hub2.cwdCache.inflight[prov2+"\x00/ws/p2"]
		hub2.cwdCache.mu.Unlock()
		if marked {
			break
		}
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatal("timed out waiting for unsupported cwd negative cache")
		}
	}
	for range 10 {
		_ = hub2.SlashCommands(prov2, "/ws/p2")
	}
	if invalidCalls.Load() != 1 {
		t.Fatalf("CodeInvalidArgument must stop retries after 1 attempt, got %d", invalidCalls.Load())
	}

	// 3. 在途请求期间触发 OnProviderChanged：世代号拦截陈旧结果回写，且不误伤其他插件。
	inFlightEntered := make(chan struct{}, 1)
	releaseInFlight := make(chan struct{})
	inv3 := newFakeEngineInvoker()
	inv3.listFn = func(_ context.Context, pid string, req pluginapi.EngineModelsRequest) (pluginapi.EngineModelsResponse, error) {
		if pid == "plug.a" && req.CWD == "/ws/aba" {
			select {
			case inFlightEntered <- struct{}{}:
			default:
			}
			<-releaseInFlight
			return pluginapi.EngineModelsResponse{
				Models:   []pluginapi.EngineModel{{EngineID: "codex", ModelID: "m1", Name: "M1"}},
				Commands: []pluginapi.EngineSlashCommand{{EngineID: "codex", Name: "stale-skill"}},
			}, nil
		}
		if req.CWD == "/ws/err" {
			return pluginapi.EngineModelsResponse{}, errors.New("transient rpc timeout")
		}
		return pluginapi.EngineModelsResponse{
			Models:   []pluginapi.EngineModel{{EngineID: "codex", ModelID: "m1", Name: "M1"}},
			Commands: []pluginapi.EngineSlashCommand{{EngineID: "codex", Name: "fresh"}},
		}, nil
	}
	hub3 := NewAgentRegistry(AgentRegistryConfig{Invoker: inv3})
	_, _ = hub3.SyncPlugin("plug.a", EnginePluginMeta{}, []pluginapi.EngineDecl{{ID: "codex", DisplayName: "A"}})
	_, _ = hub3.SyncPlugin("plug.b", EnginePluginMeta{}, []pluginapi.EngineDecl{{ID: "codex", DisplayName: "B"}})
	provA := AgentID("plug.a", "codex")
	provB := AgentID("plug.b", "codex")
	bReady := make(chan struct{}, 2)
	hub3.OnCWDCommandsChanged(func(pid string) {
		if pid == "plug.b" {
			select {
			case bReady <- struct{}{}:
			default:
			}
		}
	})
	_ = hub3.SlashCommands(provB, "/ws/keep-b")
	select {
	case <-bReady:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for plug.b cwd cache")
	}

	_ = hub3.SlashCommands(provA, "/ws/aba")
	<-inFlightEntered
	hub3.OnProviderChanged("plug.a")
	close(releaseInFlight)
	deadline2 := time.After(time.Second)
	tick2 := time.NewTicker(5 * time.Millisecond)
	defer tick2.Stop()
	for {
		hub3.cwdCache.mu.Lock()
		done := !hub3.cwdCache.inflight[provA+"\x00/ws/aba"]
		hub3.cwdCache.mu.Unlock()
		if done {
			break
		}
		select {
		case <-tick2.C:
		case <-deadline2:
			t.Fatal("timed out waiting for stale in-flight cwd fetch to settle")
		}
	}
	hub3.cwdCache.mu.Lock()
	_, hasStaleA := hub3.cwdCache.entries[provA+"\x00/ws/aba"]
	_, hasKeptB := hub3.cwdCache.entries[provB+"\x00/ws/keep-b"]
	hub3.cwdCache.mu.Unlock()
	if hasStaleA {
		t.Fatal("in-flight fetch started before OnProviderChanged must not write stale entry")
	}
	if !hasKeptB {
		t.Fatal("OnProviderChanged(plug.a) must not wipe plug.b cwd cache")
	}

	// RemovePlugin 必须清理对应插件缓存。
	_, _ = hub3.RemovePlugin("plug.b")
	hub3.cwdCache.mu.Lock()
	_, hasAfterRemoveB := hub3.cwdCache.entries[provB+"\x00/ws/keep-b"]
	hub3.cwdCache.mu.Unlock()
	if hasAfterRemoveB {
		t.Fatal("RemovePlugin must clear cwd cache for removed plugin")
	}
}
