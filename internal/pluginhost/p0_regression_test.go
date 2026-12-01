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
