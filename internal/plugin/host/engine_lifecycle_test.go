package pluginhost

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

type v21MockLauncher struct {
	mu                 sync.Mutex
	peerAPIByPlugin    map[string]pluginapi.VersionRange
	negotiated         map[string]pluginapi.Version
	launchCount        map[string]int
	activeChild        map[string]*inProcMockChild
	onEngineModels     func(VerifiedImage, pluginapi.EngineModelsRequest) (pluginapi.EngineModelsResponse, *pluginapi.Error)
	onEngineTurn       func(<-chan struct{}, VerifiedImage, pluginapi.EngineTurnRequest, func(pluginapi.EngineTurnEvent)) (pluginapi.EngineTurnResult, *pluginapi.Error)
	onEngineSteer      func(VerifiedImage, pluginapi.EngineTurnSteerRequest) (pluginapi.EngineTurnSteerResponse, *pluginapi.Error)
	onEnginePermission func(VerifiedImage, pluginapi.EngineTurnPermissionRequest) (pluginapi.EngineTurnPermissionResponse, *pluginapi.Error)
	onEngineCancel     func(VerifiedImage, pluginapi.EngineTurnCancelBody)
	onProcessStdioEv   func(VerifiedImage, pluginapi.ProcessStdioEvent)
	nextPID            atomic.Int32
}

func newV21MockLauncher() *v21MockLauncher {
	return &v21MockLauncher{
		peerAPIByPlugin: make(map[string]pluginapi.VersionRange),
		negotiated:      make(map[string]pluginapi.Version),
		launchCount:     make(map[string]int),
		activeChild:     make(map[string]*inProcMockChild),
	}
}

func (l *v21MockLauncher) Available() bool { return true }

func (l *v21MockLauncher) crashPlugin(pluginID string) {
	l.mu.Lock()
	ch := l.activeChild[pluginID]
	l.mu.Unlock()
	if ch != nil {
		_ = ch.Kill()
	}
}

func (l *v21MockLauncher) launches(pluginID string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.launchCount[pluginID]
}

func (l *v21MockLauncher) selectedVersion(pluginID string) (pluginapi.Version, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	v, ok := l.negotiated[pluginID]
	return v, ok
}

func (l *v21MockLauncher) Launch(_ context.Context, img VerifiedImage, _ LaunchPolicy) (Child, error) {
	stdinR, stdinW := io.Pipe()
	stdoutR, stdoutW := io.Pipe()
	stderrR, stderrW := io.Pipe()
	child := &inProcMockChild{
		pid:    int(200000 + l.nextPID.Add(1)),
		stdinR: stdinR, stdinW: stdinW, stdoutR: stdoutR, stdoutW: stdoutW, stderrR: stderrR, stderrW: stderrW,
		stopCh: make(chan struct{}), doneCh: make(chan struct{}),
	}
	l.mu.Lock()
	l.launchCount[img.PluginID]++
	l.activeChild[img.PluginID] = child
	peerAPI := l.peerAPIByPlugin[img.PluginID]
	l.mu.Unlock()
	if peerAPI.Major == 0 {
		peerAPI = pluginapi.V2_13Range
	}
	go l.serveChild(child, img, peerAPI)
	return child, nil
}

func (l *v21MockLauncher) serveChild(child *inProcMockChild, img VerifiedImage, peerAPI pluginapi.VersionRange) {
	var (
		writeMu sync.Mutex
		wg      sync.WaitGroup
	)
	writeEnv := func(env pluginapi.Envelope) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		return pluginapi.WriteFrame(child.stdoutW, env)
	}
	reply := func(id string, body any, perr *pluginapi.Error) {
		if perr != nil {
			_ = writeEnv(pluginapi.Envelope{V: pluginapi.ProtocolVersion, Kind: pluginapi.KindResponse, ID: id, OK: pluginapi.BoolPtr(false), Error: perr})
			return
		}
		raw, _ := json.Marshal(body)
		_ = writeEnv(pluginapi.Envelope{V: pluginapi.ProtocolVersion, Kind: pluginapi.KindResponse, ID: id, OK: pluginapi.BoolPtr(true), Body: raw})
	}
	defer func() {
		wg.Wait()
		_ = child.stdinR.Close()
		_ = child.stdoutW.Close()
		_ = child.stderrW.Close()
		close(child.doneCh)
	}()

	br := bufio.NewReaderSize(child.stdinR, 64*1024)
	for {
		env, err := pluginapi.ReadFrame(br)
		if err != nil {
			return
		}
		if env.Kind == pluginapi.KindNotify {
			switch env.Op {
			case pluginapi.OpEngineTurnCancel:
				if body, derr := pluginapi.DecodeEngineTurnCancelBody(env.Body); derr == nil && l.onEngineCancel != nil {
					l.onEngineCancel(img, body)
				}
			case pluginapi.OpProcessStdioEvent:
				if ev, derr := pluginapi.DecodeProcessStdioEvent(env.Body); derr == nil && l.onProcessStdioEv != nil {
					l.onProcessStdioEv(img, ev)
				}
			}
			continue
		}
		if env.Kind != pluginapi.KindRequest {
			continue
		}
		switch env.Op {
		case pluginapi.OpHello:
			req, derr := pluginapi.DecodeHelloRequest(env.Body)
			if derr != nil {
				return
			}
			sel, nerr := pluginapi.Negotiate(req.API, peerAPI)
			if nerr != nil {
				return
			}
			l.mu.Lock()
			l.negotiated[img.PluginID] = sel
			l.mu.Unlock()
			reply(env.ID, pluginapi.HelloResponse{
				PluginID: req.PluginID, PluginVersion: req.PluginVersion, ManifestSHA256: req.ManifestSHA256,
				Selected: sel, Nonce: req.Nonce, Concurrency: req.Concurrency,
			}, nil)
		case pluginapi.OpPing:
			reply(env.ID, struct{}{}, nil)
		case pluginapi.OpShutdown:
			reply(env.ID, struct{}{}, nil)
			return
		case pluginapi.OpToolCall:
			reply(env.ID, pluginapi.ToolResult{Content: "ok"}, nil)
		case pluginapi.OpEngineModels:
			req, _ := pluginapi.DecodeEngineModelsRequest(env.Body)
			wg.Add(1)
			go func(id string, r pluginapi.EngineModelsRequest) {
				defer wg.Done()
				var resp pluginapi.EngineModelsResponse
				var perr *pluginapi.Error
				if l.onEngineModels != nil {
					resp, perr = l.onEngineModels(img, r)
				}
				reply(id, resp, perr)
			}(env.ID, req)
		case pluginapi.OpEngineTurnStart:
			req, _ := pluginapi.DecodeEngineTurnRequest(env.Body)
			wg.Add(1)
			go func(id string, r pluginapi.EngineTurnRequest) {
				defer wg.Done()
				emit := func(ev pluginapi.EngineTurnEvent) {
					raw, _ := json.Marshal(ev)
					_ = writeEnv(pluginapi.Envelope{V: pluginapi.ProtocolVersion, Kind: pluginapi.KindNotify, Op: pluginapi.OpEngineTurnEvent, Body: raw})
				}
				res := pluginapi.EngineTurnResult{StopReason: "done"}
				var perr *pluginapi.Error
				if l.onEngineTurn != nil {
					res, perr = l.onEngineTurn(child.stopCh, img, r, emit)
				}
				reply(id, res, perr)
			}(env.ID, req)
		case pluginapi.OpEngineTurnSteer:
			req, _ := pluginapi.DecodeEngineTurnSteerRequest(env.Body)
			wg.Add(1)
			go func(id string, r pluginapi.EngineTurnSteerRequest) {
				defer wg.Done()
				resp := pluginapi.EngineTurnSteerResponse{Accepted: true}
				var perr *pluginapi.Error
				if l.onEngineSteer != nil {
					resp, perr = l.onEngineSteer(img, r)
				}
				reply(id, resp, perr)
			}(env.ID, req)
		case pluginapi.OpEngineTurnPermission:
			req, _ := pluginapi.DecodeEngineTurnPermissionRequest(env.Body)
			wg.Add(1)
			go func(id string, r pluginapi.EngineTurnPermissionRequest) {
				defer wg.Done()
				resp := pluginapi.EngineTurnPermissionResponse{Accepted: true, Generation: r.Generation}
				var perr *pluginapi.Error
				if l.onEnginePermission != nil {
					resp, perr = l.onEnginePermission(img, r)
				}
				reply(id, resp, perr)
			}(env.ID, req)
		}
	}
}

func assertHostErrCode(t *testing.T, err error, want pluginapi.Code) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error code %q, got nil", want)
	}
	var perr *pluginapi.Error
	if !errors.As(err, &perr) {
		t.Fatalf("expected *pluginapi.Error(%q), got %T: %v", want, err, err)
	}
	if perr.Code != want {
		t.Fatalf("error code = %q, want %q (msg=%q)", perr.Code, want, perr.Message)
	}
}

func TestCatalogExposesClonedEnginesAndProcessStdioBinaries(t *testing.T) {
	pub, priv := generateTestKeypair(t)
	dataDir := t.TempDir()
	pluginsDir := filepath.Join(dataDir, "plugins")

	installSignedManifestPlugin(t, filepath.Join(pluginsDir, "demo.engine"), pluginapi.Manifest{
		ID: "demo.engine", Version: "1.0.0",
		API:         pluginapi.V2_13Range,
		DisplayName: "Demo Engine Plugin",
		Engines:     []pluginapi.EngineDecl{{ID: "demo-eng", DisplayName: "Demo Engine", Description: "External runner"}},
		Capabilities: []pluginapi.CapabilityGrant{
			{Name: pluginapi.CapProcessStdio, Binaries: []string{"tool-alpha", "tool-beta"}},
		},
	}, "k1", priv)

	host := New(Config{
		DataDir:     dataDir,
		TrustPolicy: TrustPolicy{Keys: []TrustedKey{{KeyID: "k1", PublicKey: pub, AllowedPrefixes: []string{"demo."}}}},
		Launcher:    newV21MockLauncher(),
	})
	defer func() { _ = host.Close(context.Background()) }()

	if _, err := host.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh failed: %v", err)
	}
	snap1 := host.List()
	if len(snap1.Plugins) != 1 || snap1.Plugins[0].Status != StatusEnabled {
		t.Fatalf("unexpected catalog plugins: %+v", snap1.Plugins)
	}
	p := snap1.Plugins[0]
	if len(p.Engines) != 1 || p.Engines[0].ID != "demo-eng" || p.Engines[0].DisplayName != "Demo Engine" {
		t.Fatalf("unexpected PluginEntry.Engines: %+v", p.Engines)
	}
	if len(p.Capabilities) != 1 || len(p.Capabilities[0].Binaries) != 2 || p.Capabilities[0].Binaries[0] != "tool-alpha" {
		t.Fatalf("unexpected PluginEntry.Capabilities: %+v", p.Capabilities)
	}

	// 篡改 List 返回快照中的切片，验证 cloneCatalog 与 cloneCapabilityGrants 深拷贝隔离。
	snap1.Plugins[0].Engines[0].DisplayName = "MUTATED"
	snap1.Plugins[0].Capabilities[0].Binaries[0] = "MUTATED"

	snap2 := host.List()
	if snap2.Plugins[0].Engines[0].DisplayName != "Demo Engine" {
		t.Fatalf("PluginEntry.Engines was not deep-cloned: %+v", snap2.Plugins[0].Engines)
	}
	if snap2.Plugins[0].Capabilities[0].Binaries[0] != "tool-alpha" {
		t.Fatalf("PluginEntry.Capabilities[].Binaries was not deep-cloned: %+v", snap2.Plugins[0].Capabilities)
	}
}

func TestDefaultHostAPINegotiatesV20AndV21Plugins(t *testing.T) {
	pub, priv := generateTestKeypair(t)
	dataDir := t.TempDir()
	pluginsDir := filepath.Join(dataDir, "plugins")

	installSignedManifestPlugin(t, filepath.Join(pluginsDir, "demo.legacy"), pluginapi.Manifest{
		ID: "demo.legacy", Version: "1.0.0",
		API: pluginapi.VersionRange{Major: 2, MinMinor: 0, MaxMinor: 12}, DisplayName: "Legacy V2.12",
		Tools: []pluginapi.ToolDef{{Name: "ping", Description: "ping", InputSchema: json.RawMessage(`{"type":"object"}`)}},
	}, "k1", priv)
	installSignedManifestPlugin(t, filepath.Join(pluginsDir, "demo.v212tool"), pluginapi.Manifest{
		ID: "demo.v212tool", Version: "1.0.0", API: pluginapi.V2_13Range, DisplayName: "Tool V2.12",
		Tools: []pluginapi.ToolDef{{Name: "ping", Description: "ping", InputSchema: json.RawMessage(`{"type":"object"}`)}},
	}, "k1", priv)
	installSignedManifestPlugin(t, filepath.Join(pluginsDir, "demo.v212eng"), pluginapi.Manifest{
		ID: "demo.v212eng", Version: "1.0.0",
		API: pluginapi.V2_13Range, DisplayName: "Engine V2.12",
		Engines: []pluginapi.EngineDecl{{ID: "eng-v212", DisplayName: "Engine 2.12"}},
	}, "k1", priv)

	launcher := newV21MockLauncher()
	launcher.peerAPIByPlugin["demo.v212tool"] = pluginapi.V2_13Range
	launcher.peerAPIByPlugin["demo.v212eng"] = pluginapi.V2_13Range
	launcher.onEngineModels = func(_ VerifiedImage, _ pluginapi.EngineModelsRequest) (pluginapi.EngineModelsResponse, *pluginapi.Error) {
		return pluginapi.EngineModelsResponse{Models: []pluginapi.EngineModel{{EngineID: "eng-v212", ModelID: "m1", Name: "Model 1"}}}, nil
	}

	// HostAPI 留空，验证默认收紧为 V2_13Range：旧 2.12 插件返回 CodeIncompatible 拒载，v2.13 工具与引擎插件均正常协商 2.13。
	host := New(Config{
		DataDir:     dataDir,
		TrustPolicy: TrustPolicy{Keys: []TrustedKey{{KeyID: "k1", PublicKey: pub, AllowedPrefixes: []string{"demo."}}}},
		Launcher:    launcher,
	})
	defer func() { _ = host.Close(context.Background()) }()

	cat, err := host.Refresh(context.Background())
	if err != nil {
		t.Fatalf("Refresh failed: %v", err)
	}
	byID := make(map[string]PluginEntry, len(cat.Plugins))
	for _, p := range cat.Plugins {
		byID[p.ID] = p
	}
	if leg := byID["demo.legacy"]; leg.Status != StatusDisabled || leg.DisabledCode != pluginapi.CodeIncompatible {
		t.Fatalf("legacy v2.11 plugin must be disabled with CodeIncompatible, got %+v", leg)
	}
	if byID["demo.v212tool"].Status != StatusEnabled || byID["demo.v212eng"].Status != StatusEnabled {
		t.Fatalf("expected both v2.12 plugins enabled, got %+v", cat.Plugins)
	}
	if _, err := host.Call(context.Background(), "demo.v212tool/ping", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("v2.12 tool plugin Call failed: %v", err)
	}
	models, err := host.ListEngineModels(context.Background(), "demo.v212eng", pluginapi.EngineModelsRequest{EngineID: "eng-v212"})
	if err != nil || len(models.Models) != 1 || models.Models[0].ModelID != "m1" {
		t.Fatalf("v2.12 ListEngineModels failed: models=%+v err=%v", models, err)
	}
	if vTool, ok := launcher.selectedVersion("demo.v212tool"); !ok || vTool != (pluginapi.Version{Major: 2, Minor: 13}) {
		t.Fatalf("demo.v212tool negotiated = %v (ok=%v), want 2.13", vTool, ok)
	}
	if vEng, ok := launcher.selectedVersion("demo.v212eng"); !ok || vEng != (pluginapi.Version{Major: 2, Minor: 13}) {
		t.Fatalf("demo.v212eng negotiated = %v (ok=%v), want 2.13", vEng, ok)
	}
}

func TestHostEngineDelegatesAndNonBlockingSteer(t *testing.T) {
	pub, priv := generateTestKeypair(t)
	dataDir := t.TempDir()
	pluginsDir := filepath.Join(dataDir, "plugins")

	installSignedManifestPlugin(t, filepath.Join(pluginsDir, "demo.plain"), pluginapi.Manifest{
		ID: "demo.plain", Version: "1.0.0", API: pluginapi.V2_13Range, DisplayName: "Plain Tool Plugin",
		Tools: []pluginapi.ToolDef{{Name: "echo", Description: "echo", InputSchema: json.RawMessage(`{"type":"object"}`)}},
	}, "k1", priv)
	installSignedManifestPlugin(t, filepath.Join(pluginsDir, "demo.eng"), pluginapi.Manifest{
		ID: "demo.eng", Version: "1.0.0", API: pluginapi.V2_13Range, DisplayName: "Single-Slot Engine",
		Engines: []pluginapi.EngineDecl{{ID: "runner", DisplayName: "Runner"}},
		Limits:  &pluginapi.ResourceLimits{MaxToolConcurrency: 1},
	}, "k1", priv)

	turnStarted := make(chan struct{}, 1)
	turnRelease := make(chan struct{})
	cancelSeen := make(chan pluginapi.EngineTurnCancelBody, 1)
	stdioSeen := make(chan pluginapi.ProcessStdioEvent, 1)

	launcher := newV21MockLauncher()
	launcher.onEngineTurn = func(stopCh <-chan struct{}, _ VerifiedImage, req pluginapi.EngineTurnRequest, emit func(pluginapi.EngineTurnEvent)) (pluginapi.EngineTurnResult, *pluginapi.Error) {
		emit(pluginapi.EngineTurnEvent{TurnID: req.TurnID, SessionID: req.SessionID, Kind: "text", Text: "working"})
		select {
		case turnStarted <- struct{}{}:
		default:
		}
		select {
		case <-turnRelease:
			return pluginapi.EngineTurnResult{StopReason: "done", Text: "finished"}, nil
		case <-stopCh:
			return pluginapi.EngineTurnResult{StopReason: "aborted"}, nil
		}
	}
	launcher.onEngineSteer = func(_ VerifiedImage, req pluginapi.EngineTurnSteerRequest) (pluginapi.EngineTurnSteerResponse, *pluginapi.Error) {
		return pluginapi.EngineTurnSteerResponse{Accepted: true, Message: "ok:" + req.Text}, nil
	}
	launcher.onEnginePermission = func(_ VerifiedImage, req pluginapi.EngineTurnPermissionRequest) (pluginapi.EngineTurnPermissionResponse, *pluginapi.Error) {
		return pluginapi.EngineTurnPermissionResponse{Accepted: true, Generation: req.Generation, Message: "perm:" + req.PermissionMode}, nil
	}
	launcher.onEngineCancel = func(_ VerifiedImage, body pluginapi.EngineTurnCancelBody) { cancelSeen <- body }
	launcher.onProcessStdioEv = func(_ VerifiedImage, ev pluginapi.ProcessStdioEvent) { stdioSeen <- ev }

	host := New(Config{
		DataDir:     dataDir,
		TrustPolicy: TrustPolicy{Keys: []TrustedKey{{KeyID: "k1", PublicKey: pub, AllowedPrefixes: []string{"demo."}}}},
		Launcher:    launcher,
	})
	defer func() { _ = host.Close(context.Background()) }()

	if _, err := host.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh failed: %v", err)
	}

	// 非引擎插件与未声明 engineId 必须在冷启动前被拒绝。
	_, err := host.ListEngineModels(context.Background(), "demo.plain", pluginapi.EngineModelsRequest{})
	assertHostErrCode(t, err, pluginapi.CodeUnsupported)
	if launcher.launches("demo.plain") != 0 {
		t.Fatalf("non-engine plugin should not be launched")
	}
	_, err = host.ListEngineModels(context.Background(), "demo.eng", pluginapi.EngineModelsRequest{EngineID: "missing"})
	assertHostErrCode(t, err, pluginapi.CodeNotFound)
	if launcher.launches("demo.eng") != 0 {
		t.Fatalf("engine plugin with unknown engineId should not be launched")
	}

	// 插件未运行时：Steer/UpdateEnginePermission/SendProcessStdioEvent 返回 process_exited，CancelEngineTurn 静默返回 nil。
	_, err = host.SteerEngineTurn(context.Background(), "demo.eng", pluginapi.EngineTurnSteerRequest{
		TurnID: "t0", SessionID: "s0", EngineID: "runner", Text: "hi",
	})
	assertHostErrCode(t, err, pluginapi.CodeProcessExited)
	_, err = host.UpdateEnginePermission(context.Background(), "demo.eng", pluginapi.EngineTurnPermissionRequest{
		TurnID: "t0", SessionID: "s0", EngineID: "runner", PermissionMode: "auto", Generation: 1,
	})
	assertHostErrCode(t, err, pluginapi.CodeProcessExited)
	_, err = host.UpdateEnginePermission(context.Background(), "demo.eng", pluginapi.EngineTurnPermissionRequest{
		TurnID: "t0", SessionID: "s0", EngineID: "runner", PermissionMode: "full", Generation: 1,
	})
	assertHostErrCode(t, err, pluginapi.CodeInvalidArgument)
	_, err = host.UpdateEnginePermission(context.Background(), "demo.eng", pluginapi.EngineTurnPermissionRequest{
		TurnID: "t0", SessionID: "s0", EngineID: "runner", PermissionMode: "bypass", Generation: 0,
	})
	assertHostErrCode(t, err, pluginapi.CodeInvalidArgument)
	assertHostErrCode(t, host.SendProcessStdioEvent("demo.eng", pluginapi.ProcessStdioEvent{ProcID: "p1", Kind: "exit"}), pluginapi.CodeProcessExited)
	if err := host.CancelEngineTurn("demo.eng", pluginapi.EngineTurnCancelBody{TurnID: "t0", SessionID: "s0"}); err != nil {
		t.Fatalf("CancelEngineTurn on idle plugin should return nil, got %v", err)
	}

	// 启动独占工具槽（MaxToolConcurrency=1）的长回合。
	evCh := make(chan pluginapi.EngineTurnEvent, 4)
	type turnOutcome struct {
		res pluginapi.EngineTurnResult
		err error
	}
	turnDone := make(chan turnOutcome, 1)
	go func() {
		res, err := host.StartEngineTurn(context.Background(), "demo.eng", pluginapi.EngineTurnRequest{
			TurnID: "t1", SessionID: "s1", EngineID: "runner", Text: "go",
		}, func(ev pluginapi.EngineTurnEvent) { evCh <- ev })
		turnDone <- turnOutcome{res: res, err: err}
	}()

	select {
	case <-turnStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for engine turn to start")
	}

	// 第二个并发回合应命中单工具槽 busy，而 SteerEngineTurn 走 hookSem 不得被阻塞。
	_, busyErr := host.StartEngineTurn(context.Background(), "demo.eng", pluginapi.EngineTurnRequest{
		TurnID: "t2", SessionID: "s1", EngineID: "runner", Text: "second",
	}, nil)
	assertHostErrCode(t, busyErr, pluginapi.CodeBusy)

	steerResp, err := host.SteerEngineTurn(context.Background(), "demo.eng", pluginapi.EngineTurnSteerRequest{
		TurnID: "t1", SessionID: "s1", EngineID: "runner", Text: "refine",
	})
	if err != nil || !steerResp.Accepted || steerResp.Message != "ok:refine" {
		t.Fatalf("SteerEngineTurn during active turn failed: resp=%+v err=%v", steerResp, err)
	}
	permResp, err := host.UpdateEnginePermission(context.Background(), "demo.eng", pluginapi.EngineTurnPermissionRequest{
		TurnID: "t1", SessionID: "s1", EngineID: "runner", PermissionMode: "bypass", Generation: 2,
	})
	if err != nil || !permResp.Accepted || permResp.Generation != 2 || permResp.Message != "perm:bypass" {
		t.Fatalf("UpdateEnginePermission during active turn failed: resp=%+v err=%v", permResp, err)
	}

	if err := host.SendProcessStdioEvent("demo.eng", pluginapi.ProcessStdioEvent{ProcID: "proc-9", Kind: "stdout", Text: "line1"}); err != nil {
		t.Fatalf("SendProcessStdioEvent failed: %v", err)
	}
	select {
	case got := <-stdioSeen:
		if got.ProcID != "proc-9" || got.Text != "line1" {
			t.Fatalf("unexpected stdio event: %+v", got)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for process.stdio_event")
	}

	if err := host.CancelEngineTurn("demo.eng", pluginapi.EngineTurnCancelBody{TurnID: "t1", SessionID: "s1", Reason: "manual"}); err != nil {
		t.Fatalf("CancelEngineTurn failed: %v", err)
	}
	select {
	case got := <-cancelSeen:
		if got.TurnID != "t1" || got.Reason != "manual" {
			t.Fatalf("unexpected cancel body: %+v", got)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for engine.turn_cancel")
	}

	close(turnRelease)
	select {
	case out := <-turnDone:
		if out.err != nil || out.res.StopReason != "done" || out.res.Text != "finished" {
			t.Fatalf("StartEngineTurn outcome = %+v", out)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for turn completion")
	}
	select {
	case ev := <-evCh:
		if ev.Kind != "text" || ev.Text != "working" {
			t.Fatalf("unexpected streamed event: %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("missing streamed engine.turn_event")
	}
}

func TestOnInstanceStoppedFiresOnceAcrossCrashDisableAndHostClose(t *testing.T) {
	pub, priv := generateTestKeypair(t)
	dataDir := t.TempDir()
	pluginsDir := filepath.Join(dataDir, "plugins")

	installSignedManifestPlugin(t, filepath.Join(pluginsDir, "demo.life"), pluginapi.Manifest{
		ID: "demo.life", Version: "1.0.0", API: pluginapi.V2_13Range, DisplayName: "Lifecycle Plugin",
		Engines: []pluginapi.EngineDecl{{ID: "eng", DisplayName: "Eng"}},
	}, "k1", priv)

	launcher := newV21MockLauncher()
	launcher.onEngineModels = func(_ VerifiedImage, _ pluginapi.EngineModelsRequest) (pluginapi.EngineModelsResponse, *pluginapi.Error) {
		return pluginapi.EngineModelsResponse{Models: []pluginapi.EngineModel{{EngineID: "eng", ModelID: "m", Name: "M"}}}, nil
	}

	type stoppedEvent struct {
		pluginID string
		gen      uint64
	}
	var (
		mu     sync.Mutex
		counts = make(map[stoppedEvent]int)
		host   *Host
	)
	stoppedCh := make(chan stoppedEvent, 8)
	recordTo := func(dst chan<- stoppedEvent) func(string, uint64) {
		return func(pluginID string, instanceGen uint64) {
			// 回调内重入宿主只读查询，验证触发时未持有任何 L1/L2/L3 锁，绝不死锁。
			if host != nil {
				_ = host.List()
				_ = host.Stats()
			}
			ev := stoppedEvent{pluginID: pluginID, gen: instanceGen}
			mu.Lock()
			counts[ev]++
			mu.Unlock()
			dst <- ev
		}
	}

	host = New(Config{
		DataDir:           dataDir,
		TrustPolicy:       TrustPolicy{Keys: []TrustedKey{{KeyID: "k1", PublicKey: pub, AllowedPrefixes: []string{"demo."}}}},
		Launcher:          launcher,
		OnInstanceStopped: recordTo(stoppedCh),
	})
	if _, err := host.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh failed: %v", err)
	}

	// 1. 进程崩溃：OnInstanceStopped 精确触发一次。
	if _, err := host.ListEngineModels(context.Background(), "demo.life", pluginapi.EngineModelsRequest{}); err != nil {
		t.Fatalf("first start failed: %v", err)
	}
	gen1, ok := host.InstanceGen("demo.life")
	if !ok || gen1 == 0 {
		t.Fatalf("expected active instanceGen after start")
	}
	launcher.crashPlugin("demo.life")
	select {
	case ev := <-stoppedCh:
		if ev.pluginID != "demo.life" || ev.gen != gen1 {
			t.Fatalf("crash stopped event = %+v, want gen=%d", ev, gen1)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for OnInstanceStopped on crash")
	}
	pollTick := time.NewTicker(5 * time.Millisecond)
	defer pollTick.Stop()
	pollTimeout := time.After(2 * time.Second)
	for {
		if _, alive := host.InstanceGen("demo.life"); !alive {
			break
		}
		select {
		case <-pollTick.C:
		case <-pollTimeout:
			t.Fatal("timed out waiting for crashed instance detach")
		}
	}

	// 2. 通过 SetInstanceStoppedCallback 替换回调，再测 SetUserEnabled(false) 停用路径。
	disableStoppedCh := make(chan stoppedEvent, 4)
	host.SetInstanceStoppedCallback(recordTo(disableStoppedCh))
	if _, err := host.ListEngineModels(context.Background(), "demo.life", pluginapi.EngineModelsRequest{}); err != nil {
		t.Fatalf("second start failed: %v", err)
	}
	gen2, ok := host.InstanceGen("demo.life")
	if !ok || gen2 <= gen1 {
		t.Fatalf("expected strictly increasing gen2 > %d, got %d", gen1, gen2)
	}
	if err := host.SetUserEnabled(context.Background(), "demo.life", false); err != nil {
		t.Fatalf("SetUserEnabled(false) failed: %v", err)
	}
	select {
	case ev := <-disableStoppedCh:
		if ev.pluginID != "demo.life" || ev.gen != gen2 {
			t.Fatalf("disable stopped event = %+v, want gen=%d", ev, gen2)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for OnInstanceStopped on disable")
	}

	// 3. 重新启用并启动，再测 Host.Close 路径：Close 返回前即精确触发一次。
	if err := host.SetUserEnabled(context.Background(), "demo.life", true); err != nil {
		t.Fatalf("SetUserEnabled(true) failed: %v", err)
	}
	if _, err := host.ListEngineModels(context.Background(), "demo.life", pluginapi.EngineModelsRequest{}); err != nil {
		t.Fatalf("third start failed: %v", err)
	}
	gen3, ok := host.InstanceGen("demo.life")
	if !ok || gen3 <= gen2 {
		t.Fatalf("expected strictly increasing gen3 > %d, got %d", gen2, gen3)
	}
	if err := host.Close(context.Background()); err != nil {
		t.Fatalf("Host.Close failed: %v", err)
	}
	select {
	case ev := <-disableStoppedCh:
		if ev.pluginID != "demo.life" || ev.gen != gen3 {
			t.Fatalf("close event = %+v, want gen=%d", ev, gen3)
		}
	default:
		t.Fatal("expected OnInstanceStopped to fire before Host.Close returns")
	}

	mu.Lock()
	defer mu.Unlock()
	for _, gen := range []uint64{gen1, gen2, gen3} {
		ev := stoppedEvent{pluginID: "demo.life", gen: gen}
		if counts[ev] != 1 {
			t.Fatalf("stopped callback count for %+v = %d, want 1", ev, counts[ev])
		}
	}
}
