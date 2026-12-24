// v210_dispatch_test.go 验证宿主 v2.10 拦截器自定义超时（含 PhaseBoth）、排队与 RPC 预算物理隔离、
// CapSessionsRead 事件能力门控与路径最小披露剥离，以及 app.quitting 已就绪订阅者有界投递。
package pluginhost

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
)

func newV210InProcStream(m pluginapi.Manifest, setup func(*pluginsdk.Server)) func(ctx context.Context, in io.Reader, out io.Writer) error {
	return func(ctx context.Context, in io.Reader, out io.Writer) error {
		srv := pluginsdk.New(pluginapi.Identity{
			ID:      m.ID,
			Version: m.Version,
			API:     m.API,
		})
		if setup != nil {
			setup(srv)
		}
		return srv.RunStream(ctx, in, out)
	}
}

func TestV210ResolveInterceptorTimeoutAndQueueRPCDecoupling(t *testing.T) {
	// 1. 验证 Host.resolveInterceptorTimeoutMs 对 PhaseBoth / PhasePrompt / 缺省值的精确解析。
	host := New(Config{DataDir: t.TempDir()})
	t.Cleanup(func() { _ = host.Close(context.Background()) })

	m := pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              "plume.v210.queue",
		Version:         "1.0.0",
		DisplayName:     "Queue Test",
		API:             pluginapi.V2_13Range,
		Runtime:         pluginapi.RuntimeNativeBin,
		Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
		Interceptors: []pluginapi.InterceptorDecl{
			{Hook: pluginapi.InterceptToolExecute, Phase: pluginapi.PhaseBoth, TimeoutMs: 350},
			{Hook: pluginapi.InterceptToolApprove, Phase: pluginapi.PhasePrompt, TimeoutMs: 65000},
			{Hook: pluginapi.InterceptPromptSubmit, Phase: pluginapi.PhaseBefore},
		},
	}

	entered := make(chan string, 8)
	releaseHolders := make(chan struct{})
	var closeHolders sync.Once
	t.Cleanup(func() { closeHolders.Do(func() { close(releaseHolders) }) })

	if err := host.RegisterInProcessPlugin(InProcessPluginSpec{
		Manifest: m,
		RunStream: newV210InProcStream(m, func(srv *pluginsdk.Server) {
			_ = srv.OnIntercept(pluginapi.InterceptToolExecute, pluginapi.PhaseBefore, func(ctx context.Context, req pluginapi.HookInterceptRequest, _ *pluginsdk.Host) (pluginapi.HookInterceptResponse, error) {
				var p struct {
					Tag string `json:"tag"`
				}
				_ = json.Unmarshal(req.Payload, &p)
				entered <- p.Tag
				if p.Tag == "hold" {
					select {
					case <-releaseHolders:
					case <-ctx.Done():
						return pluginapi.HookInterceptResponse{}, ctx.Err()
					}
					return pluginapi.HookInterceptResponse{Action: "pass"}, nil
				}
				select {
				case <-time.After(160 * time.Millisecond):
					return pluginapi.HookInterceptResponse{Action: "pass"}, nil
				case <-ctx.Done():
					return pluginapi.HookInterceptResponse{}, ctx.Err()
				}
			})
		}),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := host.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}

	if got := host.resolveInterceptorTimeoutMs(m.ID, pluginapi.InterceptToolExecute, pluginapi.PhaseBefore); got != 350 {
		t.Fatalf("PhaseBoth should match PhaseBefore: got %d want 350", got)
	}
	if got := host.resolveInterceptorTimeoutMs(m.ID, pluginapi.InterceptToolExecute, pluginapi.PhaseAfter); got != 350 {
		t.Fatalf("PhaseBoth should match PhaseAfter: got %d want 350", got)
	}
	if got := host.resolveInterceptorTimeoutMs(m.ID, pluginapi.InterceptToolApprove, pluginapi.PhasePrompt); got != 65000 {
		t.Fatalf("PhasePrompt timeout mismatch: got %d want 65000", got)
	}
	if got := host.resolveInterceptorTimeoutMs(m.ID, pluginapi.InterceptPromptSubmit, pluginapi.PhaseBefore); got != 500 {
		t.Fatalf("default unset timeoutMs for prompt.submit must return 500ms, got %d", got)
	}

	// 2. 排队与 RPC 预算物理隔离：4 槽全满阻塞 180ms 后释放，第 5 请求拿到槽后获得独立 350ms RPC 预算并完成 160ms 处理。
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_, _ = host.Intercept(ctx, m.ID, pluginapi.HookInterceptRequest{
				Hook: pluginapi.InterceptToolExecute, Phase: pluginapi.PhaseBefore,
				Payload: json.RawMessage(`{"tag":"hold"}`),
			})
		}()
	}
	for i := 0; i < 4; i++ {
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for holder %d to enter", i)
		}
	}

	go func() {
		time.Sleep(180 * time.Millisecond)
		closeHolders.Do(func() { close(releaseHolders) })
	}()
	qCtx, qCancel := context.WithTimeout(context.Background(), 700*time.Millisecond)
	defer qCancel()
	resp, err := host.Intercept(qCtx, m.ID, pluginapi.HookInterceptRequest{
		Hook: pluginapi.InterceptToolExecute, Phase: pluginapi.PhaseBefore,
		Payload: json.RawMessage(`{"tag":"queued"}`),
	})
	wg.Wait()
	if err != nil || resp.Action != "pass" {
		t.Fatalf("queued intercept should get fresh RPC deadline and succeed: resp=%+v err=%v", resp, err)
	}

	// 3. 纯排队超时场景：占满 4 槽且不释放，第 5 请求超出排队上限返回 CodeBusy（而非 CodeDeadlineExceeded）。
	releaseHolders2 := make(chan struct{})
	var closeHolders2 sync.Once
	t.Cleanup(func() { closeHolders2.Do(func() { close(releaseHolders2) }) })
	host2 := New(Config{DataDir: t.TempDir()})
	t.Cleanup(func() { _ = host2.Close(context.Background()) })
	m2 := m
	m2.ID = "plume.v210.busy"
	m2.Interceptors = []pluginapi.InterceptorDecl{
		{Hook: pluginapi.InterceptPromptSubmit, Phase: pluginapi.PhaseBefore, TimeoutMs: 5000},
		{Hook: pluginapi.InterceptToolExecute, Phase: pluginapi.PhaseBefore, TimeoutMs: 120},
	}
	entered2 := make(chan struct{}, 8)
	if err := host2.RegisterInProcessPlugin(InProcessPluginSpec{
		Manifest: m2,
		RunStream: newV210InProcStream(m2, func(srv *pluginsdk.Server) {
			_ = srv.OnIntercept(pluginapi.InterceptPromptSubmit, pluginapi.PhaseBefore, func(ctx context.Context, _ pluginapi.HookInterceptRequest, _ *pluginsdk.Host) (pluginapi.HookInterceptResponse, error) {
				entered2 <- struct{}{}
				select {
				case <-releaseHolders2:
				case <-ctx.Done():
					return pluginapi.HookInterceptResponse{}, ctx.Err()
				}
				return pluginapi.HookInterceptResponse{Action: "pass"}, nil
			})
			_ = srv.OnIntercept(pluginapi.InterceptToolExecute, pluginapi.PhaseBefore, func(_ context.Context, _ pluginapi.HookInterceptRequest, _ *pluginsdk.Host) (pluginapi.HookInterceptResponse, error) {
				return pluginapi.HookInterceptResponse{Action: "pass"}, nil
			})
		}),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := host2.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	var wg2 sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg2.Add(1)
		go func() {
			defer wg2.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, _ = host2.Intercept(ctx, m2.ID, pluginapi.HookInterceptRequest{
				Hook: pluginapi.InterceptPromptSubmit, Phase: pluginapi.PhaseBefore, Payload: json.RawMessage(`{}`),
			})
		}()
	}
	for i := 0; i < 4; i++ {
		<-entered2
	}
	busyCtx, busyCancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer busyCancel()
	_, busyErr := host2.Intercept(busyCtx, m2.ID, pluginapi.HookInterceptRequest{
		Hook: pluginapi.InterceptToolExecute, Phase: pluginapi.PhaseBefore, Payload: json.RawMessage(`{}`),
	})
	closeHolders2.Do(func() { close(releaseHolders2) })
	wg2.Wait()
	var perr *pluginapi.Error
	if !errors.As(busyErr, &perr) || perr.Code != pluginapi.CodeBusy {
		t.Fatalf("queue saturation must return CodeBusy, got %v", busyErr)
	}

	// 4. Host.Intercept 必须在唤醒进程之前拒绝非法线协议 (hook, phase) 组合。
	invalidPairs := []struct {
		hook  pluginapi.InterceptorHook
		phase pluginapi.InterceptorPhase
	}{
		{pluginapi.InterceptToolApprove, pluginapi.PhaseAfter},
		{pluginapi.InterceptContextCompact, pluginapi.PhaseAfter},
		{pluginapi.InterceptPromptSubmit, pluginapi.PhaseAfter},
		{pluginapi.InterceptModelContext, pluginapi.PhaseAfter},
		{pluginapi.InterceptStepEnd, pluginapi.PhaseBefore},
		{pluginapi.InterceptToolExecute, pluginapi.PhaseBoth},
	}
	for _, pair := range invalidPairs {
		_, err := host2.Intercept(context.Background(), m2.ID, pluginapi.HookInterceptRequest{
			Hook: pair.hook, Phase: pair.phase, Payload: json.RawMessage(`{}`),
		})
		var ierr *pluginapi.Error
		if !errors.As(err, &ierr) || ierr.Code != pluginapi.CodeInvalidArgument {
			t.Fatalf("Host.Intercept(%s, %s) expected CodeInvalidArgument, got %v", pair.hook, pair.phase, err)
		}
	}
}

func TestV210EventCapabilityGatingPathStrippingAndQuitting(t *testing.T) {
	host := New(Config{DataDir: t.TempDir()})
	t.Cleanup(func() { _ = host.Close(context.Background()) })

	var (
		mu         sync.Mutex
		privEvents []pluginapi.HookEvent
		pubEvents  []pluginapi.HookEvent
		quitHits   atomic.Int32
	)
	privGot := make(chan pluginapi.EventHook, 8)
	pubGot := make(chan pluginapi.EventHook, 8)

	mPriv := pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              "plume.v210.priv",
		Version:         "1.0.0",
		DisplayName:     "Priv",
		API:             pluginapi.V2_13Range,
		Runtime:         pluginapi.RuntimeNativeBin,
		Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnStartup},
		Capabilities:    []pluginapi.CapabilityGrant{{Name: pluginapi.CapSessionsRead}},
		Callbacks: []pluginapi.HostCallback{
			pluginapi.CallbackTurnRecovered,
			pluginapi.CallbackAppQuitting,
		},
		Events: []pluginapi.EventHook{
			pluginapi.EventSessionOpened,
			pluginapi.EventSessionWorkspaceChanged,
		},
	}
	mPub := pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              "plume.v210.pub",
		Version:         "1.0.0",
		DisplayName:     "Pub",
		API:             pluginapi.V2_13Range,
		Runtime:         pluginapi.RuntimeNativeBin,
		Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnStartup},
		Callbacks: []pluginapi.HostCallback{
			pluginapi.CallbackAppQuitting,
		},
		Events: []pluginapi.EventHook{
			pluginapi.EventSessionOpened,
		},
	}

	if err := host.RegisterInProcessPlugin(InProcessPluginSpec{
		Manifest: mPriv,
		RunStream: newV210InProcStream(mPriv, func(srv *pluginsdk.Server) {
			for _, ev := range mPriv.Events {
				_ = srv.OnHook(string(ev), func(_ context.Context, e pluginapi.HookEvent) error {
					mu.Lock()
					privEvents = append(privEvents, e)
					mu.Unlock()
					privGot <- e.Name
					return nil
				})
			}
			_ = srv.OnTurnRecovered(func(_ context.Context, _ pluginapi.HostCallbackRequest, _ pluginapi.TurnRecoveredPayload, _ *pluginsdk.Host) error {
				privGot <- pluginapi.EventHook("turn.recovered")
				return nil
			})
			_ = srv.OnAppQuitting(func(_ context.Context, _ *pluginsdk.Host) error {
				quitHits.Add(1)
				privGot <- pluginapi.EventHook("app.quitting")
				return nil
			})
		}),
	}); err != nil {
		t.Fatal(err)
	}
	if err := host.RegisterInProcessPlugin(InProcessPluginSpec{
		Manifest: mPub,
		RunStream: newV210InProcStream(mPub, func(srv *pluginsdk.Server) {
			for _, ev := range mPub.Events {
				_ = srv.OnHook(string(ev), func(_ context.Context, e pluginapi.HookEvent) error {
					mu.Lock()
					pubEvents = append(pubEvents, e)
					mu.Unlock()
					pubGot <- e.Name
					return nil
				})
			}
			_ = srv.OnAppQuitting(func(_ context.Context, _ *pluginsdk.Host) error {
				quitHits.Add(1)
				pubGot <- pluginapi.EventHook("app.quitting")
				return nil
			})
		}),
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := host.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	host.StartAutoPlugins(context.Background())
	host.WaitAutoPlugins(context.Background())

	// 1. session.opened 携带 SessionPathPayload：有 CapSessionsRead 保留 Payload，无该权限自动剥离。
	pathPayload, _ := json.Marshal(pluginapi.SessionPathPayload{CWD: "/secret/project"})
	host.Emit(pluginapi.HookEvent{
		Name:      pluginapi.EventSessionOpened,
		EventID:   "ev-open-1",
		SessionID: "s1",
		Payload:   pathPayload,
	})
	<-privGot
	<-pubGot

	mu.Lock()
	var privOpen, pubOpen pluginapi.HookEvent
	for _, e := range privEvents {
		if e.Name == pluginapi.EventSessionOpened {
			privOpen = e
		}
	}
	for _, e := range pubEvents {
		if e.Name == pluginapi.EventSessionOpened {
			pubOpen = e
		}
	}
	mu.Unlock()
	if string(privOpen.Payload) == "" {
		t.Fatal("CapSessionsRead subscriber must receive SessionPathPayload")
	}
	if len(pubOpen.Payload) != 0 {
		t.Fatalf("subscriber without CapSessionsRead must have SessionPathPayload stripped, got %s", string(pubOpen.Payload))
	}

	// 2. turn.recovered 经 host.callback 定向交付：未订阅/无 CapSessionsRead 拒绝，有 CapSessionsRead 正常送达。
	recPayload, _ := json.Marshal(pluginapi.TurnRecoveredPayload{StopReason: "interrupted", CWD: "/secret/project"})
	if err := host.DeliverCallback(context.Background(), mPub.ID, pluginapi.HostCallbackRequest{
		Name: pluginapi.CallbackTurnRecovered, EventID: "ev-rec-pub", SessionID: "s1", TurnID: "turn-rec-1", Payload: recPayload,
	}); err == nil {
		t.Fatal("DeliverCallback(turn.recovered) without CapSessionsRead must fail")
	}
	if err := host.DeliverCallback(context.Background(), mPriv.ID, pluginapi.HostCallbackRequest{
		Name: pluginapi.CallbackTurnRecovered, EventID: "ev-rec-priv", SessionID: "s1", TurnID: "turn-rec-1", Payload: recPayload,
	}); err != nil {
		t.Fatalf("DeliverCallback(turn.recovered) with CapSessionsRead failed: %v", err)
	}
	<-privGot

	// 3. EnabledCallbackSubscribers 与 DeliverCallbackToReadyInstances(app.quitting)。
	subs := host.EnabledCallbackSubscribers(pluginapi.CallbackTurnRecovered, "")
	if len(subs) != 1 || subs[0] != mPriv.ID {
		t.Fatalf("unexpected EnabledCallbackSubscribers(turn.recovered): %v", subs)
	}
	delivered := host.DeliverCallbackToReadyInstances(context.Background(), pluginapi.HostCallbackRequest{
		Name: pluginapi.CallbackAppQuitting, EventID: "ev-quit",
	})
	if delivered != 2 {
		t.Fatalf("expected 2 ready subscribers for app.quitting, got %d", delivered)
	}
	<-privGot
	<-pubGot
	if quitHits.Load() != 2 {
		t.Fatalf("expected both subscribers to handle app.quitting, got %d", quitHits.Load())
	}
}
