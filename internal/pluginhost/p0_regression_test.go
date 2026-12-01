package pluginhost

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"
)

// gatedLauncher 包装受控测试启动器，可在 Launch 期间可控阻塞/放行以确定性测试并发冷启动与 Close 竞态。
type gatedLauncher struct {
	inner     *testControlledLauncher
	onLaunch  func(ctx context.Context, img VerifiedImage) error
	launched  atomic.Int64
	afterHook func(pid int)
}

func (g *gatedLauncher) Available() bool { return g.inner.Available() }

func (g *gatedLauncher) Launch(ctx context.Context, img VerifiedImage, policy LaunchPolicy) (Child, error) {
	if g.onLaunch != nil {
		if err := g.onLaunch(ctx, img); err != nil {
			return nil, err
		}
	}
	ch, err := g.inner.Launch(ctx, img, policy)
	if err == nil {
		g.launched.Add(1)
		if g.afterHook != nil {
			g.afterHook(ch.PID())
		}
	}
	return ch, err
}

// P0-1a：两个不同插件并发冷启动、上限设为 1 时，原子名额预留确保仅 1 个成功、另 1 个返 busy、存活进程严格为 1。
func TestP0_1_ConcurrentGlobalAdmissionMaxOne(t *testing.T) {
	binBytes, binSHA, tpl := buildExternalFixture(t)
	pub, priv := generateTestKeypair(t)

	dataDir := t.TempDir()
	pluginsDir := filepath.Join(dataDir, "plugins")
	stagingDir := filepath.Join(dataDir, ".plugin-staging")
	installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{ID: "fixture.one", KeyID: "k1", PrivateKey: priv})
	installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{ID: "fixture.two", KeyID: "k1", PrivateKey: priv})

	base := newTestControlledLauncher(stagingDir, binSHA)
	firstEntered := make(chan struct{}, 2)
	releaseFirst := make(chan struct{})
	var enteredOnce sync.Once

	gl := &gatedLauncher{
		inner: base,
		onLaunch: func(ctx context.Context, _ VerifiedImage) error {
			enteredOnce.Do(func() { firstEntered <- struct{}{} })
			select {
			case <-releaseFirst:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	}

	host := New(Config{
		DataDir:    dataDir,
		StagingDir: stagingDir,
		Launcher:   gl,
		MaxRunning: 1,
		TrustPolicy: TrustPolicy{
			Keys: []TrustedKey{{KeyID: "k1", PublicKey: pub, AllowedPrefixes: []string{"fixture."}}},
		},
	})
	t.Cleanup(func() {
		_ = host.Close(context.Background())
		base.assertZeroResidualProcesses(t)
	})
	if _, err := host.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}

	errCh1 := make(chan error, 1)
	go func() {
		_, err := host.Call(context.Background(), "fixture.one/echo", json.RawMessage(`{"text":"first"}`))
		errCh1 <- err
	}()
	// 确保 fixture.one 正在 Starting（尚未完成 Launch/Handshake）。
	<-firstEntered

	// 此时第二个不同插件并发冷启动：因全局上限=1 已被原子预留，必须立刻返回 busy。
	_, err2 := host.Call(context.Background(), "fixture.two/echo", json.RawMessage(`{"text":"second"}`))
	close(releaseFirst)
	err1 := <-errCh1

	if err1 != nil {
		t.Fatalf("first plugin cold start expected success, got %v", err1)
	}
	var perr *pluginapi.Error
	if !errors.As(err2, &perr) || perr.Code != pluginapi.CodeBusy {
		t.Fatalf("second concurrent plugin with max=1 expected busy, got %v", err2)
	}
	if got := gl.launched.Load(); got != 1 {
		t.Fatalf("expected exactly 1 child launched with max=1, got %d", got)
	}
	if got := host.Stats().RunningProcs; got != 1 {
		t.Fatalf("expected live processes == 1, got %d", got)
	}
}

// P0-1b：启动进行中调用 Close 必须接管并撤销在途启动，Close 返回后零新增子进程；并发 Refresh/Close 有界退出。
func TestP0_1_CloseOwnsPendingStartAndConcurrentRefreshClose(t *testing.T) {
	binBytes, binSHA, tpl := buildExternalFixture(t)
	pub, priv := generateTestKeypair(t)

	dataDir := t.TempDir()
	pluginsDir := filepath.Join(dataDir, "plugins")
	stagingDir := filepath.Join(dataDir, ".plugin-staging")
	installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{ID: "fixture.pending", KeyID: "k1", PrivateKey: priv})

	base := newTestControlledLauncher(stagingDir, binSHA)
	inLaunch := make(chan struct{})
	unblockLaunch := make(chan struct{})
	var closeReturned atomic.Bool
	var launchedAfterClose atomic.Int64

	gl := &gatedLauncher{
		inner: base,
		onLaunch: func(_ context.Context, _ VerifiedImage) error {
			close(inLaunch)
			// 模拟启动器内部尚在收尾，在 unblockLaunch 后才返回（即便是忽略 ctx 的启动器，Close 也必须等其结束并立即回收）。
			<-unblockLaunch
			return nil
		},
		afterHook: func(_ int) {
			if closeReturned.Load() {
				launchedAfterClose.Add(1)
			}
		},
	}

	host := New(Config{
		DataDir:     dataDir,
		StagingDir:  stagingDir,
		Launcher:    gl,
		CloseBudget: 3 * time.Second,
		TrustPolicy: TrustPolicy{
			Keys: []TrustedKey{{KeyID: "k1", PublicKey: pub, AllowedPrefixes: []string{"fixture."}}},
		},
	})
	if _, err := host.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}

	callDone := make(chan error, 1)
	go func() {
		_, err := host.Call(context.Background(), "fixture.pending/echo", json.RawMessage(`{"text":"race"}`))
		callDone <- err
	}()
	<-inLaunch

	closeDone := make(chan error, 1)
	go func() {
		err := host.Close(context.Background())
		closeReturned.Store(true)
		closeDone <- err
	}()

	// Close 在启动未收束前不得提前返回成功。
	select {
	case err := <-closeDone:
		t.Fatalf("Close returned prematurely before pending start settled: err=%v", err)
	case <-time.After(60 * time.Millisecond):
	}

	// 同时并发调用 Refresh 验证锁序统一无死锁且受 Close 拦截。
	var refreshWG sync.WaitGroup
	for i := 0; i < 4; i++ {
		refreshWG.Add(1)
		go func() {
			defer refreshWG.Done()
			_, _ = host.Refresh(context.Background())
		}()
	}

	close(unblockLaunch)

	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatalf("Close failed: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Close deadlocked waiting for pending start")
	}
	refreshWG.Wait()
	if err := <-callDone; err == nil {
		t.Fatal("Call during Close must fail")
	}
	if launchedAfterClose.Load() != 0 {
		t.Fatalf("Close returned before launcher finished; children launched afterwards=%d", launchedAfterClose.Load())
	}
	if host.Stats().RunningProcs != 0 {
		t.Fatalf("expected 0 running procs after Close, got %d", host.Stats().RunningProcs)
	}
	base.assertZeroResidualProcesses(t)
}

type blockingBuiltin struct {
	callStarted chan struct{}
	callRelease chan struct{}
	hookStarted chan struct{}
	hookRelease chan struct{}
	hookDone    atomic.Int32
}

func (b *blockingBuiltin) Invoke(ctx context.Context, call pluginapi.ToolCall) (pluginapi.ToolResult, error) {
	if b.callStarted != nil {
		select {
		case b.callStarted <- struct{}{}:
		default:
		}
	}
	if b.callRelease != nil {
		select {
		case <-b.callRelease:
		case <-ctx.Done():
			return pluginapi.ToolResult{}, ctx.Err()
		}
	}
	return pluginapi.ToolResult{Output: call.Input}, nil
}

func (b *blockingBuiltin) OnHook(ctx context.Context, _ pluginapi.HookEvent) error {
	if b.hookStarted != nil {
		select {
		case b.hookStarted <- struct{}{}:
		default:
		}
	}
	if b.hookRelease != nil {
		select {
		case <-b.hookRelease:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	b.hookDone.Add(1)
	return nil
}

func (b *blockingBuiltin) OnAction(_ context.Context, _ uischema.ActionEvent) error { return nil }

// P0-1c：内置插件与外部共用同一单并发准入（并发第二调用立即返 busy）；慢内置 hook 不阻塞 Emit 广播者。
func TestP0_1_BuiltinSingleConcurrencyAndAsyncSlowHook(t *testing.T) {
	host := New(Config{DataDir: t.TempDir()})
	t.Cleanup(func() { _ = host.Close(context.Background()) })

	bb := &blockingBuiltin{
		callStarted: make(chan struct{}, 1),
		callRelease: make(chan struct{}),
		hookStarted: make(chan struct{}, 1),
		hookRelease: make(chan struct{}),
	}
	if err := host.RegisterBuiltin(builtinEchoManifest("plume.slow"), bb); err != nil {
		t.Fatal(err)
	}

	// 1. 并发内置 Call：第一个在运行，第二个必须立即返 busy。
	firstDone := make(chan error, 1)
	go func() {
		_, err := host.Call(context.Background(), "plume.slow/echo", json.RawMessage(`{"text":"first"}`))
		firstDone <- err
	}()
	<-bb.callStarted

	_, secondErr := host.Call(context.Background(), "plume.slow/echo", json.RawMessage(`{"text":"second"}`))
	var perr *pluginapi.Error
	if !errors.As(secondErr, &perr) || perr.Code != pluginapi.CodeBusy || !perr.Retryable || perr.RetryAfterMs != 100 {
		t.Fatalf("second simultaneous builtin call expected busy, got %v", secondErr)
	}
	close(bb.callRelease)
	if err := <-firstDone; err != nil {
		t.Fatalf("first builtin call failed: %v", err)
	}

	// 2. 慢内置 hook 必须异步派发，绝不阻塞 Emit 调用线程。
	t0 := time.Now()
	host.Emit(pluginapi.HookEvent{Name: pluginapi.HookSessionOpened, EventID: "e-slow", SessionRef: "s1"})
	if elapsed := time.Since(t0); elapsed > 50*time.Millisecond {
		t.Fatalf("Emit blocked on slow builtin hook: elapsed=%v", elapsed)
	}
	// 等后台 hookLoop 进入 OnHook，再放行确认后台完成。
	select {
	case <-bb.hookStarted:
	case <-time.After(1 * time.Second):
		t.Fatal("builtin async hook never started")
	}
	close(bb.hookRelease)
	waitUntil(t, 1*time.Second, func() bool { return bb.hookDone.Load() == 1 }, "slow builtin hook completion")
}

// P0-2a：对端在宿主截止前返回 deadline_exceeded / cancelled 终态错误时，必须立即释放业务槽，绝不卡死后续调用。
func TestP0_2_PeerTerminalDeadlineAndCancelledReleaseSlot(t *testing.T) {
	binBytes, binSHA, tpl := buildExternalFixture(t)
	pub, priv := generateTestKeypair(t)

	dataDir := t.TempDir()
	pluginsDir := filepath.Join(dataDir, "plugins")
	stagingDir := filepath.Join(dataDir, ".plugin-staging")
	installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{ID: "fixture.term", KeyID: "k1", PrivateKey: priv})

	launcher := newTestControlledLauncher(stagingDir, binSHA)
	host := New(Config{
		DataDir:     dataDir,
		StagingDir:  stagingDir,
		Launcher:    launcher,
		CancelGrace: 50 * time.Millisecond,
		TrustPolicy: TrustPolicy{
			Keys: []TrustedKey{{KeyID: "k1", PublicKey: pub, AllowedPrefixes: []string{"fixture."}}},
		},
	})
	t.Cleanup(func() {
		_ = host.Close(context.Background())
		launcher.assertZeroResidualProcesses(t)
	})
	if _, err := host.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}

	// 连续测试 4 次对端直接返回 deadline_exceeded 与 cancelled：每次后不仅立刻可用，也不应错误触发熔断。
	for i, code := range []pluginapi.Code{
		pluginapi.CodeDeadlineExceeded,
		pluginapi.CodeCancelled,
		pluginapi.CodeDeadlineExceeded,
		pluginapi.CodeDeadlineExceeded,
	} {
		_, err := host.Call(context.Background(), "fixture.term/return_err", json.RawMessage(fmt.Sprintf(`{"code":%q}`, code)))
		var perr *pluginapi.Error
		if !errors.As(err, &perr) || perr.Code != code {
			t.Fatalf("case %d expected peer terminal %s, got %v", i, code, err)
		}
		if i == 0 {
			// 即便超过 250ms 宽限期，也不应出现槽位残留或误杀进程。
			time.Sleep(80 * time.Millisecond)
		}
		res, err := host.Call(context.Background(), "fixture.term/echo", json.RawMessage(`{"text":"fresh"}`))
		if err != nil {
			t.Fatalf("fresh echo after peer terminal %s failed (slot leaked or tripped breaker): %v", code, err)
		}
		if string(res.Output) == "" {
			t.Fatal("empty echo output")
		}
	}
}

// P0-2b：预先已取消的 context 冷调用零启动、不计熔断；握手期用户主动取消同样中性不计熔断。
func TestP0_2_PreCancelledAndHandshakeCancelAreNeutral(t *testing.T) {
	binBytes, binSHA, tpl := buildExternalFixture(t)
	pub, priv := generateTestKeypair(t)

	dataDir := t.TempDir()
	pluginsDir := filepath.Join(dataDir, "plugins")
	stagingDir := filepath.Join(dataDir, ".plugin-staging")
	installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{ID: "fixture.cancel", KeyID: "k1", PrivateKey: priv})

	base := newTestControlledLauncher(stagingDir, binSHA)
	host := New(Config{
		DataDir:    dataDir,
		StagingDir: stagingDir,
		Launcher:   base,
		TrustPolicy: TrustPolicy{
			Keys: []TrustedKey{{KeyID: "k1", PublicKey: pub, AllowedPrefixes: []string{"fixture."}}},
		},
	})
	t.Cleanup(func() {
		_ = host.Close(context.Background())
		base.assertZeroResidualProcesses(t)
	})
	if _, err := host.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}

	// 1. 连续 3 次传入预先已取消的 ctx 冷调用：必须返回 cancelled、LaunchAttempts == 0、不触发熔断。
	for i := 0; i < 3; i++ {
		cctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := host.Call(cctx, "fixture.cancel/echo", json.RawMessage(`{"text":"never"}`))
		var perr *pluginapi.Error
		if !errors.As(err, &perr) || perr.Code != pluginapi.CodeCancelled {
			t.Fatalf("pre-cancelled call #%d expected cancelled, got %v", i, err)
		}
	}
	if got := host.Stats().LaunchAttempts; got != 0 {
		t.Fatalf("pre-cancelled cold calls must have 0 launch attempts, got %d", got)
	}

	// 随后普通调用必须正常成功（绝不 circuit_open）。
	res, err := host.Call(context.Background(), "fixture.cancel/echo", json.RawMessage(`{"text":"ok"}`))
	if err != nil {
		t.Fatalf("ordinary call after 3 pre-cancelled requests failed: %v", err)
	}
	if string(res.Output) == "" {
		t.Fatal("empty echo output")
	}

	// 2. 握手期连续 3 次用户主动取消：同样中性不计入熔断。
	base.setPluginEnv("fixture.cancel", "FIXTURE_MODE=hang_hello")
	_ = host.Close(context.Background())

	host2 := New(Config{
		DataDir:    dataDir,
		StagingDir: stagingDir,
		Launcher:   base,
		TrustPolicy: TrustPolicy{
			Keys: []TrustedKey{{KeyID: "k1", PublicKey: pub, AllowedPrefixes: []string{"fixture."}}},
		},
	})
	t.Cleanup(func() { _ = host2.Close(context.Background()) })
	if _, err := host2.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		hctx, hcancel := context.WithCancel(context.Background())
		go func() {
			time.Sleep(40 * time.Millisecond)
			hcancel()
		}()
		_, err := host2.Call(hctx, "fixture.cancel/echo", json.RawMessage(`{"text":"hs"}`))
		var perr *pluginapi.Error
		if !errors.As(err, &perr) || perr.Code != pluginapi.CodeCancelled {
			t.Fatalf("handshake caller cancel #%d expected cancelled, got %v", i, err)
		}
	}
	base.setPluginEnv("fixture.cancel") // 恢复正常模式
	if _, err := host2.Call(context.Background(), "fixture.cancel/echo", json.RawMessage(`{"text":"after_hs_cancel"}`)); err != nil {
		t.Fatalf("ordinary call after 3 handshake caller cancels must succeed (not circuit_open): %v", err)
	}
}

type blockingHostWriteCloser struct {
	unblock chan struct{}
	writes  chan []byte
}

func (b *blockingHostWriteCloser) Write(p []byte) (int, error) {
	<-b.unblock
	cp := make([]byte, len(p))
	copy(cp, p)
	b.writes <- cp
	return len(p), nil
}

func (b *blockingHostWriteCloser) Close() error { return nil }

type pipeChild struct {
	stdin  io.WriteCloser
	stdout io.ReadCloser
	stderr io.ReadCloser
	done   chan struct{}
}

func (p *pipeChild) PID() int              { return 999999 }
func (p *pipeChild) Stdin() io.WriteCloser { return p.stdin }
func (p *pipeChild) Stdout() io.ReadCloser { return p.stdout }
func (p *pipeChild) Stderr() io.ReadCloser { return p.stderr }
func (p *pipeChild) Kill() error {
	select {
	case <-p.done:
	default:
		close(p.done)
	}
	return nil
}
func (p *pipeChild) Wait() error {
	<-p.done
	return nil
}

// P0-3：验证宿主侧 writer 单 FIFO 顺序（h:2 普通请求在先、h:3 控制心跳在后，绝不逆序）与并发 request 线上序号严格递增。
func TestP0_3_HostWriterAndTransportStrictlyMonotoneFIFO(t *testing.T) {
	// 1. 直接验证 hostBoundedWriter：阻塞写时先入队 h:2(普通) 再入队 h:3(控制)，放行后线序严格为 h:2 -> h:3。
	bw := &blockingHostWriteCloser{
		unblock: make(chan struct{}),
		writes:  make(chan []byte, 16),
	}
	w := newHostBoundedWriter(bw, nil)
	defer func() {
		select {
		case <-bw.unblock:
		default:
			close(bw.unblock)
		}
		w.close()
		<-w.done
	}()

	// 先发一帧占住 bw.Write。
	_ = w.enqueue(pluginapi.Envelope{V: 1, Kind: pluginapi.KindRequest, ID: "h:1", Op: pluginapi.OpHello, TimeoutMs: 1000, Body: json.RawMessage(`{}`)}, true)
	time.Sleep(15 * time.Millisecond)

	if err := w.enqueue(pluginapi.Envelope{V: 1, Kind: pluginapi.KindRequest, ID: "h:2", Op: pluginapi.OpToolCall, TimeoutMs: 5000, Body: json.RawMessage(`{"callId":"h:2","tool":"echo","input":{}}`)}, false); err != nil {
		t.Fatal(err)
	}
	if err := w.enqueue(pluginapi.Envelope{V: 1, Kind: pluginapi.KindRequest, ID: "h:3", Op: pluginapi.OpPing, TimeoutMs: 1000, Body: json.RawMessage(`{}`)}, true); err != nil {
		t.Fatal(err)
	}
	close(bw.unblock)

	var gotIDs []string
	for i := 0; i < 3; i++ {
		raw := <-bw.writes
		env, err := pluginapi.DecodeFrame(raw[:len(raw)-1])
		if err != nil {
			t.Fatal(err)
		}
		gotIDs = append(gotIDs, env.ID)
	}
	if gotIDs[0] != "h:1" || gotIDs[1] != "h:2" || gotIDs[2] != "h:3" {
		t.Fatalf("host writer broke FIFO monotone order: got %v, want [h:1 h:2 h:3]", gotIDs)
	}

	// 2. 并发通过 hostTransport 同时发起普通 tool.call 与控制 ping 请求，验证对端读到的 h:<seq> 严格单调递增。
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	errR, errW := io.Pipe()
	ch := &pipeChild{stdin: inW, stdout: outR, stderr: errR, done: make(chan struct{})}

	tr := newHostTransport(ch, transportCallbacks{pluginID: "p.mono", generation: "inst:1"})
	defer func() {
		tr.closeClean()
		_ = outW.Close()
		_ = errW.Close()
		_ = ch.Kill()
	}()

	const totalReqs = 24
	orderErr := make(chan error, 1)
	go func() {
		br := bufio.NewReader(inR)
		var lastSeq uint64
		for i := 0; i < totalReqs; i++ {
			env, err := pluginapi.ReadFrame(br)
			if err != nil {
				orderErr <- err
				return
			}
			prefix, seq, ok := pluginapi.ParseRequestID(env.ID)
			if !ok || prefix != 'h' || seq <= lastSeq {
				orderErr <- fmt.Errorf("wire order violated: prev=%d got=%q", lastSeq, env.ID)
				return
			}
			lastSeq = seq
			_ = pluginapi.WriteFrame(outW, pluginapi.Envelope{
				V: 1, Kind: pluginapi.KindResponse, ID: env.ID, OK: pluginapi.BoolPtr(true), Body: json.RawMessage(`{}`),
			})
		}
		orderErr <- nil
	}()

	var wg sync.WaitGroup
	for i := 0; i < totalReqs; i++ {
		wg.Add(1)
		ctrl := i%2 == 0
		go func(isCtrl bool) {
			defer wg.Done()
			op := pluginapi.OpToolCall
			body := json.RawMessage(`{"callId":"h:1","tool":"echo","input":{}}`)
			if isCtrl {
				op = pluginapi.OpPing
				body = json.RawMessage(`{}`)
			}
			_, _, err := tr.request(context.Background(), op, body, 2000, isCtrl, nil, nil)
			if err != nil {
				t.Errorf("concurrent request failed: %v", err)
			}
		}(ctrl)
	}
	wg.Wait()
	if err := <-orderErr; err != nil {
		t.Fatalf("transport concurrent wire sequence check failed: %v", err)
	}
}

// P0-4：正常空闲回收后新 PID 再发 revision 1 成功展示且 drops==0；旧代点击滞留到新版发同 ID/revision 时被拒、零串投。
func TestP0_4_PublishAfterNormalIdleAndQueuedActionGenerationIsolation(t *testing.T) {
	binBytes, binSHA, tpl := buildExternalFixture(t)
	pub, priv := generateTestKeypair(t)

	dataDir := t.TempDir()
	pluginsDir := filepath.Join(dataDir, "plugins")
	stagingDir := filepath.Join(dataDir, ".plugin-staging")
	installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
		ID: "fixture.gen", Version: "1.0.0", KeyID: "k1", PrivateKey: priv,
	})

	batch := NewUIBatch(UIBatchConfig{})
	launcher := newTestControlledLauncher(stagingDir, binSHA)
	host := New(Config{
		DataDir:           dataDir,
		StagingDir:        stagingDir,
		Launcher:          launcher,
		UIBatch:           batch,
		HeartbeatInterval: 40 * time.Millisecond,
		HeartbeatTimeout:  200 * time.Millisecond,
		IdleTimeout:       160 * time.Millisecond,
		ShutdownGrace:     300 * time.Millisecond,
		TrustPolicy: TrustPolicy{
			Keys: []TrustedKey{{KeyID: "k1", PublicKey: pub, AllowedPrefixes: []string{"fixture."}}},
		},
	})
	t.Cleanup(func() {
		_ = host.Close(context.Background())
		launcher.assertZeroResidualProcesses(t)
	})
	if _, err := host.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}

	// 1. 首次启动发布 revision 1，等待空闲回收，再次拉起新 PID 发 revision 1：必须成功呈现且 drops == 0。
	if _, err := host.Call(context.Background(), "fixture.gen/publish_ui", json.RawMessage(`{"kind":"card","doc_id":"shared","count":1,"start_rev":1}`)); err != nil {
		t.Fatal(err)
	}
	pid1, ok := host.RunningPID("fixture.gen")
	if !ok {
		t.Fatal("expected running PID #1")
	}
	waitUntil(t, 2*time.Second, func() bool {
		cur, exists := batch.LookupCurrent("fixture.gen", "shared")
		return exists && cur.Revision == 1
	}, "first run doc rev 1")

	waitUntil(t, 2*time.Second, func() bool {
		_, alive := host.RunningPID("fixture.gen")
		return !alive
	}, "idle recycle of PID #1")

	if _, err := host.Call(context.Background(), "fixture.gen/publish_ui", json.RawMessage(`{"kind":"card","doc_id":"shared","count":1,"start_rev":1}`)); err != nil {
		t.Fatal(err)
	}
	pid2, ok := host.RunningPID("fixture.gen")
	if !ok || pid2 == pid1 {
		t.Fatalf("expected new PID != %d after idle recycle, got %d", pid1, pid2)
	}
	waitUntil(t, 2*time.Second, func() bool {
		cur, exists := batch.LookupCurrent("fixture.gen", "shared")
		return exists && cur.Revision == 1
	}, "second run doc rev 1 after normal idle")
	if drops := batch.Stats().Dropped; drops != 0 {
		t.Fatalf("new PID publishing rev 1 after normal idle must have drops=0, got %d", drops)
	}

	// 2. 捕获 v1.0.0 当前在屏幕上的实例代际 genV1（模拟用户点击排队中），升级至 v1.0.1 发布相同 doc_id/revision。
	docV1, ok := batch.LookupCurrent("fixture.gen", "shared")
	if !ok {
		t.Fatal("expected v1.0.0 published doc")
	}
	genV1 := docV1.Generation

	installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
		ID: "fixture.gen", Version: "1.0.1", KeyID: "k1", PrivateKey: priv,
	})
	if _, err := host.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := host.Call(context.Background(), "fixture.gen/publish_ui", json.RawMessage(`{"kind":"card","doc_id":"shared","count":1,"start_rev":1}`)); err != nil {
		t.Fatalf("v1.0.1 publish_ui failed: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		cur, exists := batch.LookupCurrent("fixture.gen", "shared")
		return exists && cur.Generation != genV1 && cur.Revision == 1
	}, "v1.0.1 published same doc_id/rev with new generation")

	// 旧点击携带 v1.0.0 的 genV1：必须被拒绝，绝不能串投给 v1.0.1！
	queuedEv := uischema.ActionEvent{
		DocumentID: "shared",
		Revision:   1,
		ActionID:   "ack",
		Values:     map[string]json.RawMessage{},
	}
	if err := host.DispatchActionForGeneration(context.Background(), "fixture.gen", genV1, queuedEv); err == nil {
		t.Fatal("queued action from v1.0.0 generation must be rejected after upgrade to v1.0.1")
	}
	resV2, err := host.Call(context.Background(), "fixture.gen/echo", json.RawMessage(`{"text":"check_actions"}`))
	if err != nil {
		t.Fatal(err)
	}
	var outV2 struct {
		Actions int `json:"actions"`
	}
	_ = json.Unmarshal(resV2.Output, &outV2)
	if outV2.Actions != 0 {
		t.Fatalf("v1.0.1 must have received 0 actions from stale v1.0.0 click, got %d", outV2.Actions)
	}

	// 新点击携带 v1.0.1 的新实例代际：必须正常投递成功。
	docV2, ok := batch.LookupCurrent("fixture.gen", "shared")
	if !ok {
		t.Fatal("expected v1.0.1 doc")
	}
	if err := host.DispatchActionForGeneration(context.Background(), "fixture.gen", docV2.Generation, queuedEv); err != nil {
		t.Fatalf("valid action for v1.0.1 generation failed: %v", err)
	}
}

// P0-5：v1.0.0 服务中遇到签名正确但二进制截断/损坏的 v1.0.1 复扫，必须保留旧 PID 与已验证旧映像；删除与撤销仍立即撤旧。
func TestP0_5_IncompleteUpdateRetainsGoodImageAndRevokeDeleteTakeEffect(t *testing.T) {
	binBytes, binSHA, tpl := buildExternalFixture(t)
	pub, priv := generateTestKeypair(t)

	dataDir := t.TempDir()
	pluginsDir := filepath.Join(dataDir, "plugins")
	stagingDir := filepath.Join(dataDir, ".plugin-staging")
	installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
		ID: "fixture.upg", Version: "1.0.0", KeyID: "k1", PrivateKey: priv,
	})

	launcher := newTestControlledLauncher(stagingDir, binSHA)
	host := New(Config{
		DataDir:    dataDir,
		StagingDir: stagingDir,
		Launcher:   launcher,
		TrustPolicy: TrustPolicy{
			Keys: []TrustedKey{{KeyID: "k1", PublicKey: pub, AllowedPrefixes: []string{"fixture."}}},
		},
	})
	t.Cleanup(func() {
		_ = host.Close(context.Background())
		launcher.assertZeroResidualProcesses(t)
	})
	if _, err := host.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}

	// 1. 启动 v1.0.0 并确认正常服务。
	if _, err := host.Call(context.Background(), "fixture.upg/echo", json.RawMessage(`{"text":"v1_ok"}`)); err != nil {
		t.Fatalf("v1.0.0 echo failed: %v", err)
	}
	oldPID, ok := host.RunningPID("fixture.upg")
	if !ok || oldPID <= 0 {
		t.Fatal("expected v1.0.0 running PID")
	}

	// 2. 写入签名合法的 v1.0.1 清单，但二进制只写了一半（截断导致 sha256 不匹配）。
	installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
		ID:         "fixture.upg",
		Version:    "1.0.1",
		KeyID:      "k1",
		PrivateKey: priv,
		MutateBin: func(b []byte) []byte {
			return b[:len(b)/2]
		},
	})
	if _, err := host.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh with incomplete candidate returned unexpected fatal error: %v", err)
	}

	// 断言 v1.0.0 旧 PID 保持存活且后续调用继续由 v1.0.0 正常响应！
	nowPID, alive := host.RunningPID("fixture.upg")
	if !alive || nowPID != oldPID {
		t.Fatalf("known-good v1.0.0 PID must remain alive after incomplete update: oldPID=%d nowPID=%d alive=%v", oldPID, nowPID, alive)
	}
	res, err := host.Call(context.Background(), "fixture.upg/echo", json.RawMessage(`{"text":"still_v1"}`))
	if err != nil {
		t.Fatalf("known-good v1.0.0 must keep serving after incomplete update: %v", err)
	}
	var out struct {
		Text string `json:"text"`
		PID  int    `json:"pid"`
	}
	_ = json.Unmarshal(res.Output, &out)
	if out.PID != oldPID || out.Text != "still_v1" {
		t.Fatalf("expected response from retained oldPID=%d, got %+v", oldPID, out)
	}

	// 3. 补全合法的 v1.0.1 完整二进制后再次 Refresh：旧 PID 退休，下一次调用切到新 PID。
	installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
		ID: "fixture.upg", Version: "1.0.1", KeyID: "k1", PrivateKey: priv,
	})
	if _, err := host.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		_, stillAlive := host.RunningPID("fixture.upg")
		return !stillAlive
	}, "v1.0.0 retired after valid v1.0.1 staged")
	if _, err := host.Call(context.Background(), "fixture.upg/echo", json.RawMessage(`{"text":"v1_0_1"}`)); err != nil {
		t.Fatalf("valid v1.0.1 call failed: %v", err)
	}
	pidV2, ok := host.RunningPID("fixture.upg")
	if !ok || pidV2 == oldPID {
		t.Fatalf("expected new PID for v1.0.1, old=%d new=%d", oldPID, pidV2)
	}

	// 4. 显式删除插件目录后 Refresh：立即停止接单并回收进程。
	if err := os.RemoveAll(filepath.Join(pluginsDir, "fixture.upg")); err != nil {
		t.Fatal(err)
	}
	if _, err := host.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, stillAlive := host.RunningPID("fixture.upg"); stillAlive {
		t.Fatal("deleted plugin must be terminated immediately on Refresh")
	}
	if _, err := host.Call(context.Background(), "fixture.upg/echo", json.RawMessage(`{"text":"gone"}`)); err == nil {
		t.Fatal("deleted plugin must reject calls")
	}

	// 5. 撤销签名密钥后 Refresh：立即撤旧禁用。
	installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
		ID: "fixture.rev", Version: "1.0.0", KeyID: "k1", PrivateKey: priv,
	})
	if _, err := host.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := host.Call(context.Background(), "fixture.rev/echo", json.RawMessage(`{"text":"before_revoke"}`)); err != nil {
		t.Fatal(err)
	}
	host.cfg.TrustPolicy.Keys[0].Revoked = true
	if _, err := host.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, stillAlive := host.RunningPID("fixture.rev"); stillAlive {
		t.Fatal("revoked key plugin must be terminated immediately on Refresh")
	}
	_, err = host.Call(context.Background(), "fixture.rev/echo", json.RawMessage(`{"text":"after_revoke"}`))
	var perr *pluginapi.Error
	if !errors.As(err, &perr) || perr.Code != pluginapi.CodeUntrusted {
		t.Fatalf("revoked key plugin expected untrusted, got %v", err)
	}
}

// P0-1c：阻塞启动期间，所有并发/重复 Close 调用（含第二次调用）均必须共享等待全部启动与进程预留归零，
// 绝不可提前返回 nil；短超时调用者必须返回错误且不得破坏其他调用者与后台继续完成回收。
func TestP0_1_AllCloseCallersWaitForCleanup(t *testing.T) {
	binBytes, binSHA, tpl := buildExternalFixture(t)
	pub, priv := generateTestKeypair(t)

	dataDir := t.TempDir()
	pluginsDir := filepath.Join(dataDir, "plugins")
	stagingDir := filepath.Join(dataDir, ".plugin-staging")
	installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{ID: "fixture.closeall", KeyID: "k1", PrivateKey: priv})

	base := newTestControlledLauncher(stagingDir, binSHA)
	inLaunch := make(chan struct{})
	unblockLaunch := make(chan struct{})
	gl := &gatedLauncher{
		inner: base,
		onLaunch: func(_ context.Context, _ VerifiedImage) error {
			close(inLaunch)
			<-unblockLaunch
			return nil
		},
	}

	host := New(Config{
		DataDir:     dataDir,
		StagingDir:  stagingDir,
		Launcher:    gl,
		CloseBudget: 4 * time.Second,
		TrustPolicy: TrustPolicy{
			Keys: []TrustedKey{{KeyID: "k1", PublicKey: pub, AllowedPrefixes: []string{"fixture."}}},
		},
	})
	if _, err := host.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}

	callErrCh := make(chan error, 1)
	go func() {
		_, err := host.Call(context.Background(), "fixture.closeall/echo", json.RawMessage(`{"text":"pending"}`))
		callErrCh <- err
	}()
	<-inLaunch

	if got := host.Stats().RunningProcs; got != 1 {
		t.Fatalf("expected 1 startup reservation before Close, got %d", got)
	}

	// 第一个长超时 Close 与第二个并发长超时 Close 同时发起。
	close1Ch := make(chan error, 1)
	go func() {
		close1Ch <- host.Close(context.Background())
	}()
	close2Ch := make(chan error, 1)
	go func() {
		close2Ch <- host.Close(context.Background())
	}()

	// 第三个短超时 Close 在清理未完成时必须返回超时错误，绝不能提前返回 nil。
	shortCtx, shortCancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer shortCancel()
	if err := host.Close(shortCtx); err == nil {
		t.Fatalf("short-budget Close returned nil while startup reservation=%d still active", host.Stats().RunningProcs)
	}

	// 阻塞启动尚未放行前，第一与第二个 Close 均不得提前返回。
	select {
	case err := <-close1Ch:
		t.Fatalf("first Close returned early before cleanup settled: err=%v reserved=%d", err, host.Stats().RunningProcs)
	case err := <-close2Ch:
		t.Fatalf("second Close returned early before cleanup settled: err=%v reserved=%d", err, host.Stats().RunningProcs)
	case <-time.After(60 * time.Millisecond):
	}

	// 放行启动器后，两个 Close 均等待全部回收并归零后返回 nil。
	close(unblockLaunch)
	for i, ch := range []chan error{close1Ch, close2Ch} {
		select {
		case err := <-ch:
			if err != nil {
				t.Fatalf("Close caller #%d failed after unblock: %v", i+1, err)
			}
		case <-time.After(4 * time.Second):
			t.Fatalf("Close caller #%d timed out waiting for cleanup", i+1)
		}
	}
	if err := <-callErrCh; err == nil {
		t.Fatal("in-flight Call during Close must fail")
	}
	if got := host.Stats().RunningProcs; got != 0 {
		t.Fatalf("expected 0 reservations after all Close callers finished, got %d", got)
	}
	// 全部收尾完成后再次调用 Close 必须幂等返回 nil。
	if err := host.Close(context.Background()); err != nil {
		t.Fatalf("idempotent Close after cleanup failed: %v", err)
	}
	base.assertZeroResidualProcesses(t)
}

type slowWaitChild struct {
	Child
	waitEntered chan struct{}
	releaseWait chan struct{}
	enterOnce   sync.Once
}

func (c *slowWaitChild) Wait() error {
	c.enterOnce.Do(func() {
		close(c.waitEntered)
	})
	<-c.releaseWait
	return c.Child.Wait()
}

type slowWaitLauncher struct {
	inner       *testControlledLauncher
	waitEntered chan struct{}
	releaseWait chan struct{}
}

func (l *slowWaitLauncher) Available() bool { return l.inner.Available() }

func (l *slowWaitLauncher) Launch(ctx context.Context, img VerifiedImage, policy LaunchPolicy) (Child, error) {
	ch, err := l.inner.Launch(ctx, img, policy)
	if err != nil {
		return nil, err
	}
	return &slowWaitChild{
		Child:       ch,
		waitEntered: l.waitEntered,
		releaseWait: l.releaseWait,
	}, nil
}

// P0-1d：Refresh 锁内摘表后正在锁外慢回收旧实例期间调用 Close，Close 必须汇入并等待该实例 Wait 释放预留后才返回 nil。
func TestP0_1_CloseJoinsRefreshCleanup(t *testing.T) {
	binBytes, binSHA, tpl := buildExternalFixture(t)
	pub, priv := generateTestKeypair(t)

	dataDir := t.TempDir()
	pluginsDir := filepath.Join(dataDir, "plugins")
	stagingDir := filepath.Join(dataDir, ".plugin-staging")
	installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{ID: "fixture.refclose", KeyID: "k1", PrivateKey: priv})

	base := newTestControlledLauncher(stagingDir, binSHA)
	waitEntered := make(chan struct{})
	releaseWait := make(chan struct{})
	swl := &slowWaitLauncher{
		inner:       base,
		waitEntered: waitEntered,
		releaseWait: releaseWait,
	}

	host := New(Config{
		DataDir:       dataDir,
		StagingDir:    stagingDir,
		Launcher:      swl,
		ShutdownGrace: 150 * time.Millisecond,
		CloseBudget:   4 * time.Second,
		TrustPolicy: TrustPolicy{
			Keys: []TrustedKey{{KeyID: "k1", PublicKey: pub, AllowedPrefixes: []string{"fixture."}}},
		},
	})
	t.Cleanup(func() {
		select {
		case <-releaseWait:
		default:
			close(releaseWait)
		}
		_ = host.Close(context.Background())
		base.assertZeroResidualProcesses(t)
	})
	if _, err := host.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}

	// 启动实例并确认已进入 Wait 协程。
	if _, err := host.Call(context.Background(), "fixture.refclose/echo", json.RawMessage(`{"text":"hi"}`)); err != nil {
		t.Fatalf("initial echo failed: %v", err)
	}
	<-waitEntered

	// 删除目录并后台发起 Refresh：Refresh 锁内摘除实例，锁外 terminate 阻塞在 Wait 未放行。
	if err := os.RemoveAll(filepath.Join(pluginsDir, "fixture.refclose")); err != nil {
		t.Fatal(err)
	}
	refreshDone := make(chan error, 1)
	go func() {
		_, err := host.Refresh(context.Background())
		refreshDone <- err
	}()

	// 等到 Refresh 已把插件从目录摘除，但实例预留仍为 1。
	waitUntil(t, 2*time.Second, func() bool {
		return len(host.List().Plugins) == 0
	}, "Refresh removed deleted plugin from catalog")
	if got := host.Stats().RunningProcs; got != 1 {
		t.Fatalf("expected 1 outstanding reservation during Refresh cleanup, got %d", got)
	}

	// 短预算 Close 必须报错，绝不能在 Refresh 清理未完成时误报 nil。
	shortCtx, shortCancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer shortCancel()
	if err := host.Close(shortCtx); err == nil {
		t.Fatalf("short Close returned nil during Refresh cleanup; outstanding reservations=%d", host.Stats().RunningProcs)
	}

	// 两个长预算 Close 均必须阻塞直到 Refresh 摘除的实例真正 Wait 返回并释放预留。
	close1Ch := make(chan error, 1)
	close2Ch := make(chan error, 1)
	go func() { close1Ch <- host.Close(context.Background()) }()
	go func() { close2Ch <- host.Close(context.Background()) }()

	select {
	case err := <-close1Ch:
		t.Fatalf("first Close returned early during Refresh cleanup: err=%v reserved=%d", err, host.Stats().RunningProcs)
	case err := <-close2Ch:
		t.Fatalf("second Close returned early during Refresh cleanup: err=%v reserved=%d", err, host.Stats().RunningProcs)
	case <-time.After(60 * time.Millisecond):
	}

	// 放行 Wait，Close 与 Refresh 必须全部干净完成且预留归 0。
	close(releaseWait)
	for i, ch := range []chan error{close1Ch, close2Ch} {
		select {
		case err := <-ch:
			if err != nil {
				t.Fatalf("Close caller #%d failed after Wait released: %v", i+1, err)
			}
		case <-time.After(4 * time.Second):
			t.Fatalf("Close caller #%d timed out after Wait released", i+1)
		}
	}
	select {
	case err := <-refreshDone:
		if err != nil {
			t.Fatalf("Refresh returned error: %v", err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("Refresh did not finish after Wait released")
	}
	if got := host.Stats().RunningProcs; got != 0 {
		t.Fatalf("expected 0 reservations after Close joined Refresh cleanup, got %d", got)
	}
	base.assertZeroResidualProcesses(t)
}

// P0-5b：签名撤销必须按各代自身 signerKeyID 精准处理：
// 1. 撤销旧代签名 key 时，即便旧代正处于忙退役（retired）也必须立即摘除停止，不等在途调用自然结束；
// 2. 在用当前代签名 key 仍受信时，磁盘出现用另一把已撤销 key 签名的新候选被拒，绝不可误停或退休仍在服务的受信当前代。
func TestP0_5_RefreshTrustAcrossGenerations(t *testing.T) {
	binBytes, binSHA, tpl := buildExternalFixture(t)

	t.Run("retired_shutdown", func(t *testing.T) {
		pubA, privA := generateTestKeypair(t)
		dataDir := t.TempDir()
		pluginsDir := filepath.Join(dataDir, "plugins")
		stagingDir := filepath.Join(dataDir, ".plugin-staging")
		installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
			ID: "fixture.retire", Version: "1.0.0", KeyID: "keyA", PrivateKey: privA,
		})

		launcher := newTestControlledLauncher(stagingDir, binSHA)
		host := New(Config{
			DataDir:       dataDir,
			StagingDir:    stagingDir,
			Launcher:      launcher,
			ShutdownGrace: 500 * time.Millisecond,
			TrustPolicy: TrustPolicy{
				Keys: []TrustedKey{{KeyID: "keyA", PublicKey: pubA, AllowedPrefixes: []string{"fixture."}}},
			},
		})
		t.Cleanup(func() {
			_ = host.Close(context.Background())
			launcher.assertZeroResidualProcesses(t)
		})
		if _, err := host.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}

		// 启动 v1.0.0 并发起一个不会自行结束的忙调用（wait_cancel）。
		if _, err := host.Call(context.Background(), "fixture.retire/echo", json.RawMessage(`{"text":"boot"}`)); err != nil {
			t.Fatalf("v1.0.0 boot failed: %v", err)
		}
		busyCallCh := make(chan error, 1)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			_, err := host.Call(ctx, "fixture.retire/wait_cancel", json.RawMessage(`{}`))
			busyCallCh <- err
		}()
		waitUntil(t, 2*time.Second, func() bool {
			host.mu.RLock()
			ep := host.externals["fixture.retire"]
			host.mu.RUnlock()
			if ep == nil {
				return false
			}
			ep.mu.Lock()
			busy := ep.slotBusy
			ep.mu.Unlock()
			return busy
		}, "v1.0.0 entered busy wait_cancel call")

		// 升级到同密钥 keyA 签名的 v1.0.1 并 Refresh：忙中的 v1.0.0 进入 ep.retired 等待排干。
		installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
			ID: "fixture.retire", Version: "1.0.1", KeyID: "keyA", PrivateKey: privA,
		})
		if _, err := host.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
		host.mu.RLock()
		ep := host.externals["fixture.retire"]
		host.mu.RUnlock()
		ep.mu.Lock()
		retiredCount := len(ep.retired)
		ep.mu.Unlock()
		if retiredCount != 1 {
			t.Fatalf("expected 1 busy retired generation before revoke, got %d", retiredCount)
		}

		// 撤销 keyA 并 Refresh：目录禁用且忙退役实例必须被立即摘除并停止。
		host.cfg.TrustPolicy.Keys[0].Revoked = true
		cat, err := host.Refresh(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(cat.Plugins) != 1 || cat.Plugins[0].Status != StatusDisabled {
			t.Fatalf("expected revoked plugin disabled in catalog, got %+v", cat.Plugins)
		}
		ep.mu.Lock()
		retiredAfter := len(ep.retired)
		ep.mu.Unlock()
		if retiredAfter != 0 {
			t.Fatalf("revoked retired generation was not removed and stopped: retired=%d", retiredAfter)
		}
		select {
		case err := <-busyCallCh:
			if err == nil {
				t.Fatal("busy call on revoked retired generation must fail")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("busy call on revoked retired generation was not terminated promptly")
		}
		if got := host.Stats().RunningProcs; got != 0 {
			t.Fatalf("expected 0 running procs after revoking retired generation, got %d", got)
		}
	})

	t.Run("retired_shutdown_keep_trusted_v2", func(t *testing.T) {
		pubA, privA := generateTestKeypair(t)
		pubB, privB := generateTestKeypair(t)
		dataDir := t.TempDir()
		pluginsDir := filepath.Join(dataDir, "plugins")
		stagingDir := filepath.Join(dataDir, ".plugin-staging")
		installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
			ID: "fixture.split", Version: "1.0.0", KeyID: "keyA", PrivateKey: privA,
		})

		launcher := newTestControlledLauncher(stagingDir, binSHA)
		host := New(Config{
			DataDir:       dataDir,
			StagingDir:    stagingDir,
			Launcher:      launcher,
			ShutdownGrace: 500 * time.Millisecond,
			TrustPolicy: TrustPolicy{
				Keys: []TrustedKey{
					{KeyID: "keyA", PublicKey: pubA, AllowedPrefixes: []string{"fixture."}},
					{KeyID: "keyB", PublicKey: pubB, AllowedPrefixes: []string{"fixture."}},
				},
			},
		})
		t.Cleanup(func() {
			_ = host.Close(context.Background())
			launcher.assertZeroResidualProcesses(t)
		})
		if _, err := host.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
		if _, err := host.Call(context.Background(), "fixture.split/echo", json.RawMessage(`{"text":"v1"}`)); err != nil {
			t.Fatal(err)
		}
		busyCallCh := make(chan error, 1)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			_, err := host.Call(ctx, "fixture.split/wait_cancel", json.RawMessage(`{}`))
			busyCallCh <- err
		}()
		waitUntil(t, 2*time.Second, func() bool {
			host.mu.RLock()
			ep := host.externals["fixture.split"]
			host.mu.RUnlock()
			ep.mu.Lock()
			busy := ep.slotBusy
			ep.mu.Unlock()
			return busy
		}, "v1.0.0 busy")

		// 用仍受信的 keyB 部署 v1.0.1，v1.0.0 (keyA) 退入 retired。
		installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
			ID: "fixture.split", Version: "1.0.1", KeyID: "keyB", PrivateKey: privB,
		})
		if _, err := host.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}

		// 仅撤销旧代 keyA，保留新代 keyB：v1.0.0 忙退役实例必须立即停止，而 v1.0.1 (keyB) 继续可用。
		host.cfg.TrustPolicy.Keys[0].Revoked = true
		cat, err := host.Refresh(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(cat.Plugins) != 1 || cat.Plugins[0].Status != StatusEnabled || cat.Plugins[0].Version != "1.0.1" {
			t.Fatalf("trusted keyB v1.0.1 must remain enabled, got %+v", cat.Plugins)
		}
		select {
		case err := <-busyCallCh:
			if err == nil {
				t.Fatal("revoked keyA retired call must fail")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("revoked keyA retired instance was not terminated")
		}
		// keyB 的 v1.0.1 仍可正常调用。
		if _, err := host.Call(context.Background(), "fixture.split/echo", json.RawMessage(`{"text":"v2_ok"}`)); err != nil {
			t.Fatalf("trusted keyB v1.0.1 call failed: %v", err)
		}
	})

	t.Run("keep_trusted_current", func(t *testing.T) {
		pubA, privA := generateTestKeypair(t)
		pubB, privB := generateTestKeypair(t)
		dataDir := t.TempDir()
		pluginsDir := filepath.Join(dataDir, "plugins")
		stagingDir := filepath.Join(dataDir, ".plugin-staging")
		installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
			ID: "fixture.keep", Version: "1.0.0", KeyID: "keyA", PrivateKey: privA,
		})

		launcher := newTestControlledLauncher(stagingDir, binSHA)
		host := New(Config{
			DataDir:    dataDir,
			StagingDir: stagingDir,
			Launcher:   launcher,
			TrustPolicy: TrustPolicy{
				Keys: []TrustedKey{
					{KeyID: "keyA", PublicKey: pubA, AllowedPrefixes: []string{"fixture."}, Revoked: false},
					{KeyID: "keyB", PublicKey: pubB, AllowedPrefixes: []string{"fixture."}, Revoked: true},
				},
			},
		})
		t.Cleanup(func() {
			_ = host.Close(context.Background())
			launcher.assertZeroResidualProcesses(t)
		})
		if _, err := host.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
		if _, err := host.Call(context.Background(), "fixture.keep/echo", json.RawMessage(`{"text":"v1"}`)); err != nil {
			t.Fatalf("initial trusted call failed: %v", err)
		}
		oldPID, ok := host.RunningPID("fixture.keep")
		if !ok || oldPID <= 0 {
			t.Fatal("expected live PID for trusted keyA v1.0.0")
		}
		oldGen, ok := host.InstanceGeneration("fixture.keep")
		if !ok {
			t.Fatal("expected instance generation for trusted keyA v1.0.0")
		}

		// 磁盘写入由已撤销 keyB 签名的新候选 v1.0.1，刷新必须仅拒绝候选，完整保留 keyA 的在用实例继续服务。
		installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
			ID: "fixture.keep", Version: "1.0.1", KeyID: "keyB", PrivateKey: privB,
		})
		cat, err := host.Refresh(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(cat.Plugins) != 1 || cat.Plugins[0].Status != StatusEnabled || cat.Plugins[0].Version != "1.0.0" {
			t.Fatalf("trusted keyA v1.0.0 must stay enabled in catalog after rejecting revoked keyB candidate, got %+v", cat.Plugins)
		}
		nowPID, alive := host.RunningPID("fixture.keep")
		nowGen, _ := host.InstanceGeneration("fixture.keep")
		if !alive || nowPID != oldPID || nowGen != oldGen {
			t.Fatalf("trusted current instance must not be stopped or retired: old=(%d,%s) now=(%d,%s,alive=%v)", oldPID, oldGen, nowPID, nowGen, alive)
		}
		host.mu.RLock()
		ep := host.externals["fixture.keep"]
		host.mu.RUnlock()
		ep.mu.Lock()
		retiredCount := len(ep.retired)
		ep.mu.Unlock()
		if retiredCount != 0 {
			t.Fatalf("trusted current instance must not be retired, got retired=%d", retiredCount)
		}

		res, err := host.Call(context.Background(), "fixture.keep/echo", json.RawMessage(`{"text":"still_trusted"}`))
		if err != nil {
			t.Fatalf("trusted keyA v1.0.0 must continue serving: %v", err)
		}
		var out struct {
			Text string `json:"text"`
			PID  int    `json:"pid"`
		}
		_ = json.Unmarshal(res.Output, &out)
		if out.PID != oldPID || out.Text != "still_trusted" {
			t.Fatalf("expected continued service from oldPID=%d, got %+v", oldPID, out)
		}
	})
}

type memKillErrChild struct {
	pid         int
	stdinW      *io.PipeWriter
	stdoutR     *io.PipeReader
	stderrR     *io.PipeReader
	stdoutW     *io.PipeWriter
	stderrW     *io.PipeWriter
	stdinR      *io.PipeReader
	killErr     error
	releaseWait <-chan struct{}
	doneOnce    sync.Once
	doneCh      chan struct{}
	killCalled  atomic.Int32
}

func newMemKillErrChild(pid int, killErr error, releaseWait <-chan struct{}) *memKillErrChild {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	errR, errW := io.Pipe()
	c := &memKillErrChild{
		pid:         pid,
		stdinW:      inW,
		stdoutR:     outR,
		stderrR:     errR,
		stdoutW:     outW,
		stderrW:     errW,
		stdinR:      inR,
		killErr:     killErr,
		releaseWait: releaseWait,
		doneCh:      make(chan struct{}),
	}
	go c.serve()
	return c
}

func (c *memKillErrChild) serve() {
	br := bufio.NewReader(c.stdinR)
	for {
		env, err := pluginapi.ReadFrame(br)
		if err != nil {
			return
		}
		if env.Kind != pluginapi.KindRequest {
			continue
		}
		switch env.Op {
		case pluginapi.OpHello:
			req, err := pluginapi.DecodeHelloRequest(env.Body)
			if err != nil {
				return
			}
			body, _ := json.Marshal(pluginapi.HelloResponse{
				PluginID:       req.PluginID,
				PluginVersion:  req.PluginVersion,
				ManifestSHA256: req.ManifestSHA256,
				Selected:       pluginapi.Version{Major: 1, Minor: 0},
				Nonce:          req.Nonce,
			})
			_ = pluginapi.WriteFrame(c.stdoutW, pluginapi.Envelope{
				V: 1, Kind: pluginapi.KindResponse, ID: env.ID, OK: pluginapi.BoolPtr(true), Body: body,
			})
		case pluginapi.OpToolCall:
			_ = pluginapi.WriteFrame(c.stdoutW, pluginapi.Envelope{
				V: 1, Kind: pluginapi.KindResponse, ID: env.ID, OK: pluginapi.BoolPtr(true),
				Body: json.RawMessage(`{"output":{"text":"ok","pid":99999,"hooks":0,"actions":0}}`),
			})
		case pluginapi.OpPing:
			_ = pluginapi.WriteFrame(c.stdoutW, pluginapi.Envelope{
				V: 1, Kind: pluginapi.KindResponse, ID: env.ID, OK: pluginapi.BoolPtr(true),
				Body: json.RawMessage(`{}`),
			})
		case pluginapi.OpShutdown:
			// 故意不回复也不退出，确保宿主在 ShutdownGrace 后进入 Kill 清理路径。
		}
	}
}

func (c *memKillErrChild) PID() int              { return c.pid }
func (c *memKillErrChild) Stdin() io.WriteCloser { return c.stdinW }
func (c *memKillErrChild) Stdout() io.ReadCloser { return c.stdoutR }
func (c *memKillErrChild) Stderr() io.ReadCloser { return c.stderrR }
func (c *memKillErrChild) Kill() error {
	c.killCalled.Add(1)
	c.doneOnce.Do(func() {
		_ = c.stdinR.Close()
		_ = c.stdoutW.Close()
		_ = c.stderrW.Close()
		close(c.doneCh)
	})
	return c.killErr
}
func (c *memKillErrChild) Wait() error {
	<-c.doneCh
	if c.releaseWait != nil {
		<-c.releaseWait
	}
	return nil
}

type memChildLauncher struct {
	newChild func() Child
}

func (l *memChildLauncher) Available() bool { return true }
func (l *memChildLauncher) Launch(_ context.Context, _ VerifiedImage, _ LaunchPolicy) (Child, error) {
	return l.newChild(), nil
}

// P0-1e：后台共享关停必须保留 Child.Kill 返回的非超时清理错误，并将同一个最终结果返回给所有未超时的首次、并发与重复 Close 调用者；
// 正常清理时首次与重复 Close 返回 nil，短预算超时仍返回超时错。
func TestP0_1_CloseReportsCleanupErrorToAllCallers(t *testing.T) {
	binBytes, binSHA, tpl := buildExternalFixture(t)
	pub, priv := generateTestKeypair(t)

	t.Run("kill_error_reported_to_all_callers", func(t *testing.T) {
		dataDir := t.TempDir()
		pluginsDir := filepath.Join(dataDir, "plugins")
		stagingDir := filepath.Join(dataDir, ".plugin-staging")
		installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
			ID: "fixture.killerr", Version: "1.0.0", KeyID: "k1", PrivateKey: priv,
		})

		errCleanupBoom := errors.New("mock child kill cleanup failed")
		var child *memKillErrChild
		host := New(Config{
			DataDir:       dataDir,
			StagingDir:    stagingDir,
			ShutdownGrace: 20 * time.Millisecond,
			CloseBudget:   2 * time.Second,
			Launcher: &memChildLauncher{newChild: func() Child {
				child = newMemKillErrChild(99999, errCleanupBoom, nil)
				return child
			}},
			TrustPolicy: TrustPolicy{
				Keys: []TrustedKey{{KeyID: "k1", PublicKey: pub, AllowedPrefixes: []string{"fixture."}}},
			},
		})
		if _, err := host.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
		if _, err := host.Call(context.Background(), "fixture.killerr/echo", json.RawMessage(`{"text":"boot"}`)); err != nil {
			t.Fatalf("boot call failed: %v", err)
		}
		if got := host.Stats().RunningProcs; got != 1 {
			t.Fatalf("expected 1 running proc before Close, got %d", got)
		}

		// 并发发起首次与第二次 Close：两者均须等到清理结束且都收到同一个非超时清理错误。
		err1Ch := make(chan error, 1)
		err2Ch := make(chan error, 1)
		go func() { err1Ch <- host.Close(context.Background()) }()
		go func() { err2Ch <- host.Close(context.Background()) }()

		err1 := <-err1Ch
		err2 := <-err2Ch
		if !errors.Is(err1, errCleanupBoom) {
			t.Fatalf("first Close must return cleanup error %v, got %v", errCleanupBoom, err1)
		}
		if !errors.Is(err2, errCleanupBoom) {
			t.Fatalf("concurrent second Close must return same cleanup error %v, got %v", errCleanupBoom, err2)
		}
		if got := host.Stats().RunningProcs; got != 0 {
			t.Fatalf("expected 0 reservations after Wait completed, got %d", got)
		}
		if child == nil || child.killCalled.Load() == 0 {
			t.Fatal("expected Child.Kill to be invoked")
		}
		// 清理完成后再次重复调用 Close，仍须返回同一个非 nil 清理错误，绝不静默返回 nil。
		err3 := host.Close(context.Background())
		if !errors.Is(err3, errCleanupBoom) {
			t.Fatalf("repeated Close must return same cleanup error %v, got %v", errCleanupBoom, err3)
		}
	})

	t.Run("normal_cleanup_nil_and_short_budget_timeout", func(t *testing.T) {
		dataDir := t.TempDir()
		pluginsDir := filepath.Join(dataDir, "plugins")
		stagingDir := filepath.Join(dataDir, ".plugin-staging")
		installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
			ID: "fixture.killok", Version: "1.0.0", KeyID: "k1", PrivateKey: priv,
		})

		releaseWait := make(chan struct{})
		host := New(Config{
			DataDir:       dataDir,
			StagingDir:    stagingDir,
			ShutdownGrace: 20 * time.Millisecond,
			CloseBudget:   2 * time.Second,
			Launcher: &memChildLauncher{newChild: func() Child {
				return newMemKillErrChild(99998, nil, releaseWait)
			}},
			TrustPolicy: TrustPolicy{
				Keys: []TrustedKey{{KeyID: "k1", PublicKey: pub, AllowedPrefixes: []string{"fixture."}}},
			},
		})
		t.Cleanup(func() {
			select {
			case <-releaseWait:
			default:
				close(releaseWait)
			}
			_ = host.Close(context.Background())
		})
		if _, err := host.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
		if _, err := host.Call(context.Background(), "fixture.killok/echo", json.RawMessage(`{"text":"boot"}`)); err != nil {
			t.Fatalf("boot call failed: %v", err)
		}

		// 短预算调用者必须因超时返错。
		shortCtx, shortCancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
		defer shortCancel()
		if err := host.Close(shortCtx); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("short-budget Close expected deadline exceeded, got %v", err)
		}

		// 长预算首次与重复调用等待 Wait 放行后统一返回 nil。
		long1Ch := make(chan error, 1)
		long2Ch := make(chan error, 1)
		go func() { long1Ch <- host.Close(context.Background()) }()
		go func() { long2Ch <- host.Close(context.Background()) }()

		time.Sleep(30 * time.Millisecond)
		close(releaseWait)

		if err := <-long1Ch; err != nil {
			t.Fatalf("normal cleanup first long Close expected nil, got %v", err)
		}
		if err := <-long2Ch; err != nil {
			t.Fatalf("normal cleanup second long Close expected nil, got %v", err)
		}
		if err := host.Close(context.Background()); err != nil {
			t.Fatalf("normal cleanup repeated Close expected nil, got %v", err)
		}
		if got := host.Stats().RunningProcs; got != 0 {
			t.Fatalf("expected 0 reservations after normal Close, got %d", got)
		}
	})
}

// helloGateReader 截获真实外部夹具写出的第一行 hello 响应并在 release 放行前暂停，
// 精确复现「已过 stageVerifiedBinary 摘要核验且夹具已返回握手数据、宿主尚未发布 Ready」窗口。
type helloGateReader struct {
	inner     io.ReadCloser
	br        *bufio.Reader
	arrived   chan struct{}
	release   <-chan struct{}
	closedCh  chan struct{}
	closeOnce sync.Once
	arrOnce   sync.Once
	buffered  []byte
	gated     bool
}

func newHelloGateReader(inner io.ReadCloser, arrived chan struct{}, release <-chan struct{}) *helloGateReader {
	return &helloGateReader{
		inner:    inner,
		br:       bufio.NewReader(inner),
		arrived:  arrived,
		release:  release,
		closedCh: make(chan struct{}),
	}
}

func (r *helloGateReader) Read(p []byte) (int, error) {
	if !r.gated {
		r.gated = true
		line, err := r.br.ReadBytes('\n')
		if len(line) > 0 {
			r.buffered = line
			r.arrOnce.Do(func() { close(r.arrived) })
			select {
			case <-r.release:
			case <-r.closedCh:
				return 0, io.EOF
			}
		}
		if err != nil && len(r.buffered) == 0 {
			return 0, err
		}
	}
	if len(r.buffered) > 0 {
		n := copy(p, r.buffered)
		r.buffered = r.buffered[n:]
		return n, nil
	}
	return r.br.Read(p)
}

func (r *helloGateReader) Close() error {
	r.closeOnce.Do(func() { close(r.closedCh) })
	return r.inner.Close()
}

type helloGateChild struct {
	Child
	stdout *helloGateReader
}

func (c *helloGateChild) Stdout() io.ReadCloser { return c.stdout }
func (c *helloGateChild) Kill() error {
	_ = c.stdout.Close()
	return c.Child.Kill()
}

type helloGateLauncher struct {
	inner   *testControlledLauncher
	arrived chan struct{}
	release <-chan struct{}
}

func (l *helloGateLauncher) Available() bool { return l.inner.Available() }
func (l *helloGateLauncher) Launch(ctx context.Context, img VerifiedImage, policy LaunchPolicy) (Child, error) {
	ch, err := l.inner.Launch(ctx, img, policy)
	if err != nil {
		return nil, err
	}
	return &helloGateChild{
		Child:  ch,
		stdout: newHelloGateReader(ch.Stdout(), l.arrived, l.release),
	}, nil
}

// P0-5c：首次冷启动通过 stageVerifiedBinary 摘要复核后、尚未发布 Ready 的握手窗口期内：
// 1. 磁盘仅出现由已撤销 keyB 签名的更新候选时，Refresh 仅拒候选，保留受信 A 可用且不取消在途启动，原 echo 调用成功；
// 2. 撤销 A 自身 keyA 时，Refresh 立即取消 A 的在途启动、目录禁用、原调用失败；
// 3. 尚未完成 stageVerifiedBinary 摘要验证的映像绝不被视为可用旧版。
func TestP0_5_TrustedStartWithRejectedCandidateAndSelfRevoke(t *testing.T) {
	binBytes, binSHA, tpl := buildExternalFixture(t)

	t.Run("keep_trusted_in_flight_start", func(t *testing.T) {
		pubA, privA := generateTestKeypair(t)
		pubB, privB := generateTestKeypair(t)
		dataDir := t.TempDir()
		pluginsDir := filepath.Join(dataDir, "plugins")
		stagingDir := filepath.Join(dataDir, ".plugin-staging")
		installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
			ID: "fixture.inflight", Version: "1.0.0", KeyID: "keyA", PrivateKey: privA,
		})

		base := newTestControlledLauncher(stagingDir, binSHA)
		helloArrived := make(chan struct{})
		releaseHello := make(chan struct{})
		host := New(Config{
			DataDir:    dataDir,
			StagingDir: stagingDir,
			Launcher: &helloGateLauncher{
				inner:   base,
				arrived: helloArrived,
				release: releaseHello,
			},
			TrustPolicy: TrustPolicy{
				Keys: []TrustedKey{
					{KeyID: "keyA", PublicKey: pubA, AllowedPrefixes: []string{"fixture."}, Revoked: false},
					{KeyID: "keyB", PublicKey: pubB, AllowedPrefixes: []string{"fixture."}, Revoked: true},
				},
			},
		})
		t.Cleanup(func() {
			select {
			case <-releaseHello:
			default:
				close(releaseHello)
			}
			_ = host.Close(context.Background())
			base.assertZeroResidualProcesses(t)
		})
		if _, err := host.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}

		type callResult struct {
			res pluginapi.ToolResult
			err error
		}
		callCh := make(chan callResult, 1)
		go func() {
			res, err := host.Call(context.Background(), "fixture.inflight/echo", json.RawMessage(`{"text":"hello_a"}`))
			callCh <- callResult{res: res, err: err}
		}()

		// 等待 A 完成 stageVerifiedBinary 摘要复核、拉起真实夹具且夹具已返回 hello，但宿主尚未发布 Ready。
		select {
		case <-helloArrived:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for fixture hello response")
		}
		if st, ok := host.State("fixture.inflight"); !ok || st != StateStarting {
			t.Fatalf("expected plugin in StateStarting before handshake release, got (%v, %v)", st, ok)
		}

		// 磁盘写入仅由已撤销 keyB 签名的更新候选 B，执行 Refresh。
		installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
			ID: "fixture.inflight", Version: "1.0.1", KeyID: "keyB", PrivateKey: privB,
		})
		cat, err := host.Refresh(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(cat.Plugins) != 1 || cat.Plugins[0].Status != StatusEnabled || cat.Plugins[0].Version != "1.0.0" {
			t.Fatalf("trusted in-flight A must stay enabled in catalog after rejecting revoked keyB candidate, got %+v", cat.Plugins)
		}
		host.mu.RLock()
		ep := host.externals["fixture.inflight"]
		host.mu.RUnlock()
		ep.mu.Lock()
		startStillActive := ep.startCancel != nil
		ep.mu.Unlock()
		if !startStillActive {
			t.Fatal("trusted in-flight start of A must NOT be cancelled by rejected candidate B")
		}

		// 放行握手响应，原 echo 调用必须正常完成且实例进入 Ready。
		close(releaseHello)
		got := <-callCh
		if got.err != nil {
			t.Fatalf("original echo call on trusted A failed after rejecting candidate B: %v", got.err)
		}
		var out struct {
			Text string `json:"text"`
			PID  int    `json:"pid"`
		}
		if err := json.Unmarshal(got.res.Output, &out); err != nil || out.Text != "hello_a" || out.PID <= 0 {
			t.Fatalf("unexpected echo output from trusted A: %s err=%v", string(got.res.Output), err)
		}
		if st, ok := host.State("fixture.inflight"); !ok || st != StateReady {
			t.Fatalf("expected plugin StateReady after call succeeded, got (%v, %v)", st, ok)
		}
	})

	t.Run("cancel_when_self_revoked_during_start", func(t *testing.T) {
		pubA, privA := generateTestKeypair(t)
		dataDir := t.TempDir()
		pluginsDir := filepath.Join(dataDir, "plugins")
		stagingDir := filepath.Join(dataDir, ".plugin-staging")
		installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
			ID: "fixture.selfrev", Version: "1.0.0", KeyID: "keyA", PrivateKey: privA,
		})

		base := newTestControlledLauncher(stagingDir, binSHA)
		helloArrived := make(chan struct{})
		releaseHello := make(chan struct{})
		host := New(Config{
			DataDir:    dataDir,
			StagingDir: stagingDir,
			Launcher: &helloGateLauncher{
				inner:   base,
				arrived: helloArrived,
				release: releaseHello,
			},
			TrustPolicy: TrustPolicy{
				Keys: []TrustedKey{{KeyID: "keyA", PublicKey: pubA, AllowedPrefixes: []string{"fixture."}, Revoked: false}},
			},
		})
		t.Cleanup(func() {
			select {
			case <-releaseHello:
			default:
				close(releaseHello)
			}
			_ = host.Close(context.Background())
			base.assertZeroResidualProcesses(t)
		})
		if _, err := host.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}

		callErrCh := make(chan error, 1)
		go func() {
			_, err := host.Call(context.Background(), "fixture.selfrev/echo", json.RawMessage(`{"text":"must_abort"}`))
			callErrCh <- err
		}()

		select {
		case <-helloArrived:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for fixture hello response")
		}

		// 撤销 A 自身 keyA 后 Refresh：立即取消 A 的在途启动、目录禁用、原调用失败。
		host.cfg.TrustPolicy.Keys[0].Revoked = true
		cat, err := host.Refresh(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(cat.Plugins) != 1 || cat.Plugins[0].Status != StatusDisabled {
			t.Fatalf("self-revoked plugin must be disabled in catalog, got %+v", cat.Plugins)
		}
		select {
		case err := <-callErrCh:
			if err == nil {
				t.Fatal("original call must fail when A's own signing key is revoked during start")
			}
		case <-time.After(3 * time.Second):
			t.Fatal("self-revoked in-flight start was not cancelled promptly")
		}
		waitUntil(t, 2*time.Second, func() bool {
			return host.Stats().RunningProcs == 0
		}, "self-revoked in-flight process reaped")
	})

	t.Run("unverified_image_not_treated_as_usable", func(t *testing.T) {
		pubA, privA := generateTestKeypair(t)
		pubB, privB := generateTestKeypair(t)
		dataDir := t.TempDir()
		pluginsDir := filepath.Join(dataDir, "plugins")
		stagingDir := filepath.Join(dataDir, ".plugin-staging")
		installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
			ID: "fixture.unverified", Version: "1.0.0", KeyID: "keyA", PrivateKey: privA,
		})

		host := New(Config{
			DataDir:    dataDir,
			StagingDir: stagingDir,
			Launcher:   DenySandboxLauncher{},
			TrustPolicy: TrustPolicy{
				Keys: []TrustedKey{
					{KeyID: "keyA", PublicKey: pubA, AllowedPrefixes: []string{"fixture."}, Revoked: false},
					{KeyID: "keyB", PublicKey: pubB, AllowedPrefixes: []string{"fixture."}, Revoked: true},
				},
			},
		})
		t.Cleanup(func() { _ = host.Close(context.Background()) })
		if _, err := host.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}

		// 从未执行过 stageVerifiedBinary（未验摘要）的插件，磁盘被替换为已撤销 keyB 的候选时，绝不可保留未验旧版。
		installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
			ID: "fixture.unverified", Version: "1.0.1", KeyID: "keyB", PrivateKey: privB,
		})
		cat, err := host.Refresh(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(cat.Plugins) != 1 || cat.Plugins[0].Status != StatusDisabled {
			t.Fatalf("unverified plugin without staged binary must become disabled on rejected candidate, got %+v", cat.Plugins)
		}
	})
}
