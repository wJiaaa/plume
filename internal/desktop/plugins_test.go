package desktop

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"
	"plume/internal/llm"
	"plume/internal/pluginhost"
	"plume/internal/session"
	"plume/internal/ui/shell"
)

type desktopStreamBackend struct {
	deltas chan string
}

func (b *desktopStreamBackend) ListSessions(_ context.Context) ([]session.Summary, error) {
	return []session.Summary{{ID: "s1", Title: "流式测试", UpdatedAt: time.Now().UnixMilli()}}, nil
}

func (b *desktopStreamBackend) CreateSession(_ context.Context) (session.Summary, error) {
	return session.Summary{ID: "s1", Title: "流式测试", UpdatedAt: time.Now().UnixMilli()}, nil
}

func (b *desktopStreamBackend) LoadMessages(_ context.Context, _ string) ([]llm.Message, error) {
	return nil, nil
}

func (b *desktopStreamBackend) PrepareTurn(_ string) shell.TurnFunc {
	return func(ctx context.Context, _, _ string, onDelta func(string)) (llm.Message, error) {
		var full strings.Builder
		for part := range b.deltas {
			full.WriteString(part)
			onDelta(part)
		}
		return llm.Message{
			Role:       llm.RoleAssistant,
			Content:    []llm.Content{{Type: "text", Text: full.String()}},
			StopReason: llm.StopDone,
			Timestamp:  time.Now().UnixMilli(),
		}, nil
	}
}

type desktopFakeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*desktopFakeTimer
}

type desktopFakeTimer struct {
	clk     *desktopFakeClock
	fireAt  time.Time
	fn      func()
	stopped bool
	fired   bool
}

func newDesktopFakeClock(t0 time.Time) *desktopFakeClock {
	return &desktopFakeClock{now: t0}
}

func (c *desktopFakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *desktopFakeClock) AfterFunc(d time.Duration, fn func()) pluginhost.Stoppable {
	c.mu.Lock()
	tm := &desktopFakeTimer{clk: c, fireAt: c.now.Add(d), fn: fn}
	c.timers = append(c.timers, tm)
	c.mu.Unlock()
	return tm
}

func (t *desktopFakeTimer) Stop() bool {
	t.clk.mu.Lock()
	defer t.clk.mu.Unlock()
	if t.stopped || t.fired {
		return false
	}
	t.stopped = true
	return true
}

func (c *desktopFakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	var due []func()
	var keep []*desktopFakeTimer
	for _, tm := range c.timers {
		if tm.stopped {
			continue
		}
		if !tm.fireAt.After(c.now) {
			tm.fired = true
			due = append(due, tm.fn)
		} else {
			keep = append(keep, tm)
		}
	}
	c.timers = keep
	c.mu.Unlock()
	for _, fn := range due {
		fn()
	}
}

type desktopTestChild struct {
	cmd    *exec.Cmd
	pid    int
	stdin  io.WriteCloser
	stdout io.ReadCloser
	stderr io.ReadCloser
	exited atomic.Bool
}

func (c *desktopTestChild) PID() int              { return c.pid }
func (c *desktopTestChild) Stdin() io.WriteCloser { return c.stdin }
func (c *desktopTestChild) Stdout() io.ReadCloser { return c.stdout }
func (c *desktopTestChild) Stderr() io.ReadCloser { return c.stderr }
func (c *desktopTestChild) Wait() error {
	err := c.cmd.Wait()
	c.exited.Store(true)
	return err
}
func (c *desktopTestChild) Kill() error {
	return killDesktopTestChild(c.cmd, c.pid)
}

type desktopTestLauncher struct {
	stagingRoot string
	wantHash    string
	mu          sync.Mutex
	children    []*desktopTestChild
}

func (l *desktopTestLauncher) Available() bool { return true }

func (l *desktopTestLauncher) Launch(_ context.Context, img pluginhost.VerifiedImage, policy pluginhost.LaunchPolicy) (pluginhost.Child, error) {
	rel, err := filepath.Rel(l.stagingRoot, filepath.Clean(img.StagedPath))
	if err != nil || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) || img.BinarySHA256 != l.wantHash {
		return nil, pluginapi.NewError(pluginapi.CodeUntrusted, "desktop test launcher rejected binary")
	}
	cmd := exec.Command(img.StagedPath)
	cmd.Dir = policy.TempDir
	cmd.Env = []string{
		"TMPDIR=" + policy.TempDir,
		"FIXTURE_ID=" + img.PluginID,
		"FIXTURE_VERSION=" + img.Version,
	}
	configureDesktopTestCmd(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		_ = stderr.Close()
		return nil, err
	}
	ch := &desktopTestChild{cmd: cmd, pid: cmd.Process.Pid, stdin: stdin, stdout: stdout, stderr: stderr}
	l.mu.Lock()
	l.children = append(l.children, ch)
	l.mu.Unlock()
	return ch, nil
}

func (l *desktopTestLauncher) assertZeroResidual(t *testing.T) {
	t.Helper()
	l.mu.Lock()
	children := append([]*desktopTestChild(nil), l.children...)
	l.mu.Unlock()
	for _, ch := range children {
		deadline := time.Now().Add(2 * time.Second)
		for {
			if ch.exited.Load() && !isDesktopTestPIDAlive(ch.pid) {
				break
			}
			if time.Now().After(deadline) {
				t.Errorf("desktop test left residual process pid=%d waited=%v", ch.pid, ch.exited.Load())
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
}

func compileDesktopFixture(t *testing.T) ([]byte, string, string) {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	repoRoot := filepath.Clean(filepath.Join(wd, "..", ".."))
	pkgDir := filepath.Join(repoRoot, "pkg")
	srcDir := filepath.Join(repoRoot, "internal", "pluginhost", "testdata", "external")

	tpl, err := os.ReadFile(filepath.Join(srcDir, "manifest.template.json"))
	if err != nil {
		t.Fatal(err)
	}
	mainSrc, err := os.ReadFile(filepath.Join(srcDir, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	buildDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(buildDir, "main.go"), mainSrc, 0o600); err != nil {
		t.Fatal(err)
	}
	goMod := fmt.Sprintf("module example.invalid/plume-fixture\n\ngo 1.22.0\n\nrequire github.com/wJiaaa/plume/pkg v1.0.0\n\nreplace github.com/wJiaaa/plume/pkg => %s\n", filepath.ToSlash(pkgDir))
	if err := os.WriteFile(filepath.Join(buildDir, "go.mod"), []byte(goMod), 0o600); err != nil {
		t.Fatal(err)
	}
	outBin := filepath.Join(buildDir, "fixture")
	if runtime.GOOS == "windows" {
		outBin += ".exe"
	}
	cmd := exec.Command("go", "build", "-ldflags=-s -w", "-o", outBin, ".")
	cmd.Dir = buildDir
	cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0", "GOMAXPROCS=2")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build desktop fixture failed: %v\n%s", err, out)
	}
	warm := exec.Command(outBin)
	warm.Env = []string{"FIXTURE_MODE=bad_frame"}
	_ = warm.Run()

	binBytes, err := os.ReadFile(outBin)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(binBytes)
	return binBytes, hex.EncodeToString(sum[:]), string(tpl)
}

func TestDesktopPluginProductionDenyAndEndToEndCoalescingNonBlockingUI(t *testing.T) {
	binBytes, binSHA, tpl := compileDesktopFixture(t)
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	dataDir := t.TempDir()
	pluginsDir := filepath.Join(dataDir, "plugins")
	stagingDir := filepath.Join(dataDir, ".plugin-staging")
	target := pluginhost.CurrentPlatform()
	artPath := "bin/" + target + "/plugin"
	if strings.HasPrefix(target, "windows-") {
		artPath += ".exe"
	}

	pluginDir := filepath.Join(pluginsDir, "fixture.example")
	if err := os.MkdirAll(filepath.Dir(filepath.Join(pluginDir, filepath.FromSlash(artPath))), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pluginDir, filepath.FromSlash(artPath)), binBytes, 0o700); err != nil {
		t.Fatal(err)
	}
	manifestStr := strings.NewReplacer(
		"{{ID}}", "fixture.example",
		"{{VERSION}}", "1.0.0",
		"{{DISPLAY_NAME}}", "桌面夹具插件",
		"{{TARGET}}", target,
		"{{ARTIFACT_PATH}}", artPath,
		"{{ARTIFACT_SHA256}}", binSHA,
	).Replace(tpl)
	rawManifest := []byte(manifestStr)
	if err := os.WriteFile(filepath.Join(pluginDir, "manifest.json"), rawManifest, 0o600); err != nil {
		t.Fatal(err)
	}
	sigRaw, err := pluginhost.SignManifest(rawManifest, "desk-k1", priv)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pluginDir, "manifest.sig"), sigRaw, 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. 核对生产装配默认拒绝启动任何外部二进制（即便空 keyring / 真实签名）。
	prodRT := newPluginRuntime(dataDir, func(fn func()) { fn() })
	defer prodRT.close(context.Background())
	if _, err := prodRT.host.Refresh(context.Background()); err != nil {
		t.Fatalf("prod refresh failed: %v", err)
	}
	if prodRT.host.Stats().LaunchAttempts != 0 || prodRT.host.Stats().RunningProcs != 0 {
		t.Fatalf("prod runtime must never launch subprocesses: %+v", prodRT.host.Stats())
	}

	// 2. 端到端接线：真实外部独立二进制 + 手动帧时钟 + shell.App + ui.Tester。
	clk := newDesktopFakeClock(time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC))
	var (
		updateMu    sync.Mutex
		updateQueue []func()
		windowCalls atomic.Int64
	)
	enqueueWindowUpdate := func(fn func()) {
		windowCalls.Add(1)
		updateMu.Lock()
		updateQueue = append(updateQueue, fn)
		updateMu.Unlock()
	}
	drainWindowUpdates := func() int {
		updateMu.Lock()
		fns := updateQueue
		updateQueue = nil
		updateMu.Unlock()
		for _, fn := range fns {
			fn()
		}
		return len(fns)
	}

	launcher := &desktopTestLauncher{stagingRoot: filepath.Clean(stagingDir), wantHash: binSHA}
	rt := newPluginRuntimeWithConfig(pluginhost.Config{
		DataDir:    dataDir,
		StagingDir: stagingDir,
		Launcher:   launcher,
		Clock:      clk,
		TrustPolicy: pluginhost.TrustPolicy{
			Keys: []pluginhost.TrustedKey{{
				KeyID:           "desk-k1",
				PublicKey:       pub,
				AllowedPrefixes: []string{"fixture."},
			}},
		},
	}, enqueueWindowUpdate)
	t.Cleanup(func() {
		_ = rt.close(context.Background())
		launcher.assertZeroResidual(t)
	})

	streamDelta := make(chan string, 8)
	var actionRPCs atomic.Int64
	app := shell.New(shell.Options{
		DataDir:      dataDir,
		InitialPrefs: shell.DefaultPreferences(),
		Backend:      &desktopStreamBackend{deltas: streamDelta},
		Update:       enqueueWindowUpdate,
		OnPluginAction: func(owner, generation string, ev uischema.ActionEvent) error {
			actionRPCs.Add(1)
			return rt.onAction(owner, generation, ev)
		},
	})
	rt.attachShell(app)
	t.Cleanup(app.Close)

	tester := ui.NewTester(app.View, 1240, 760)
	tester.Frame()

	if _, err := rt.host.Refresh(context.Background()); err != nil {
		t.Fatalf("refresh failed: %v", err)
	}

	// 3. 同一键一拍连续推送 1000 个合法新 revision：断言只向 Window.Update 投递 1 次并呈现 revision 1000。
	if _, err := rt.host.Call(context.Background(), "fixture.example/publish_ui", json.RawMessage(`{"kind":"card","doc_id":"live","count":1000,"start_rev":1}`)); err != nil {
		t.Fatalf("publish_ui 1000 failed: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		cur, ok := rt.host.UIBatch().LookupCurrent("fixture.example", "live")
		if ok && cur.Revision == 1000 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for revision 1000 in UIBatch")
		}
		time.Sleep(10 * time.Millisecond)
	}

	if gotUpdates := windowCalls.Load(); gotUpdates != 1 {
		t.Fatalf("1000 pushes within one frame tick must trigger exactly 1 Window.Update, got %d", gotUpdates)
	}
	if drained := drainWindowUpdates(); drained != 1 {
		t.Fatalf("expected 1 queued Window.Update callback, got %d", drained)
	}
	tester.Frame()

	if !tester.HasText("插件 · 桌面夹具插件") || !tester.HasText("修订 1000") {
		t.Fatalf("expected shell to render plugin name and rev 1000, texts=%q", tester.Texts())
	}

	// 4. 挂起真实外部 fixture 的 wait_cancel RPC 时，持续推进 shell 的多帧、滚轮、hover 和模拟流式文本：
	//    断言全过程零阻塞且新增 RPC 数为 0。
	streamDone := make(chan struct{})
	app.SetGateway(shell.GatewayStatus{
		Connected:    true,
		Models:       []shell.GatewayModel{{ID: "test/m1", Name: "M1", Context: 128000}},
		DefaultModel: "test/m1",
	})
	tester.Frame()

	rpcCtx, cancelRPC := context.WithCancel(context.Background())
	rpcDone := make(chan error, 1)
	go func() {
		_, err := rt.host.Call(rpcCtx, "fixture.example/wait_cancel", json.RawMessage(`{}`))
		rpcDone <- err
	}()
	time.Sleep(40 * time.Millisecond) // 确保 wait_cancel 正在真实子进程中挂起

	launchesBefore := rt.host.Stats().LaunchAttempts
	actionsBefore := actionRPCs.Load()

	// 发送一条对话并在 RPC 挂起期间持续推送模拟流式文本增量，同步进行滚轮、hover 与多帧推进。
	tester.Type("流式测试")
	tester.Key(0, ui.KeyEnter)
	go func() {
		defer close(streamDone)
		for i := 1; i <= 5; i++ {
			streamDelta <- fmt.Sprintf("流式片段%d ", i)
			time.Sleep(5 * time.Millisecond)
		}
		close(streamDelta)
	}()

	for i := 0; i < 8; i++ {
		drainWindowUpdates()
		tester.Move(float32(500+i*15), float32(300+i*10))
		tester.Scroll(600, 320, 0, -40)
		tester.Advance(16 * time.Millisecond)
		tester.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	<-streamDone
	streamDeadline := time.Now().Add(2 * time.Second)
	for !tester.HasText("流式片段5") {
		drainWindowUpdates()
		tester.Advance(100 * time.Millisecond)
		tester.Frame()
		if time.Now().After(streamDeadline) {
			t.Fatalf("expected streamed reply text while plugin RPC is hanging, texts=%q", tester.Texts())
		}
		time.Sleep(5 * time.Millisecond)
	}
	if rt.host.Stats().LaunchAttempts != launchesBefore || actionRPCs.Load() != actionsBefore {
		t.Fatalf("UI frames/scroll/hover/streaming must trigger 0 new RPCs: launches %d->%d actions %d->%d",
			launchesBefore, rt.host.Stats().LaunchAttempts, actionsBefore, actionRPCs.Load())
	}

	cancelRPC()
	err = <-rpcDone
	var perr *pluginapi.Error
	if !errors.As(err, &perr) || perr.Code != pluginapi.CodeCancelled {
		t.Fatalf("expected cancelled for hanging wait_cancel RPC, got %v", err)
	}

	// 5. 关闭宿主/窗口后迟到推送不再改变可见快照。
	if err := rt.close(context.Background()); err != nil {
		t.Fatalf("runtime close failed: %v", err)
	}
	if rt.host.UIBatch().Publish("fixture.example", "桌面夹具插件", "gen-late", 9999, uischema.Document{
		SchemaVersion: 1, Kind: uischema.KindCard, ID: "live", Title: "僵尸文档",
		Body: []uischema.Block{{Kind: uischema.BlockText, Text: "不应出现"}},
	}, 128) {
		t.Fatal("late publish after close must be rejected")
	}
	drainWindowUpdates()
	tester.Frame()
	if tester.HasText("僵尸文档") {
		t.Fatal("closed UI batch must not update shell snapshot")
	}
}
