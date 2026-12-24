// engine_turn_liveness_integration_test.go 集成验证真实 pluginhost.Host.StartEngineTurn + HostTransport + pluginsdk.Server 联通下：
// 1. 静默长回合在零事件且超短 onDemand 空闲回收窗口下不被宿主误杀；
// 2. 调用方 ctx 取消与显式 deadline 即时传播到插件且不触发插件熔断；
// 3. 插件控制通道 OpPing 失联时由进程监控层强杀并立即终止在途回合。
package pluginruntime

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"

	pluginhost "plume/internal/plugin/host"
)

type freezeableReader struct {
	r        io.Reader
	frozen   atomic.Bool
	unfreeze chan struct{}
	once     sync.Once
}

func newFreezeableReader(r io.Reader) *freezeableReader {
	return &freezeableReader{r: r, unfreeze: make(chan struct{})}
}

func (f *freezeableReader) freeze()  { f.frozen.Store(true) }
func (f *freezeableReader) release() { f.once.Do(func() { close(f.unfreeze) }) }
func (f *freezeableReader) Read(p []byte) (int, error) {
	if f.frozen.Load() {
		<-f.unfreeze
		return 0, io.EOF
	}
	return f.r.Read(p)
}

type sdkPipeChild struct {
	pid      int
	stdinW   *io.PipeWriter
	stdoutR  *io.PipeReader
	stderrR  *io.PipeReader
	reader   *freezeableReader
	cancel   context.CancelFunc
	done     chan error
	killOnce sync.Once
}

func (c *sdkPipeChild) PID() int              { return c.pid }
func (c *sdkPipeChild) Stdin() io.WriteCloser { return c.stdinW }
func (c *sdkPipeChild) Stdout() io.ReadCloser { return c.stdoutR }
func (c *sdkPipeChild) Stderr() io.ReadCloser { return c.stderrR }
func (c *sdkPipeChild) Wait() error           { return <-c.done }
func (c *sdkPipeChild) Kill() error {
	c.killOnce.Do(func() {
		c.reader.release()
		c.cancel()
		_ = c.stdinW.Close()
		_ = c.stdoutR.Close()
		_ = c.stderrR.Close()
	})
	return nil
}

type sdkEngineLauncher struct {
	mu          sync.Mutex
	nextPID     atomic.Int32
	activeChild *sdkPipeChild
	newServer   func() *pluginsdk.Server
}

func (l *sdkEngineLauncher) Available() bool { return true }

func (l *sdkEngineLauncher) Launch(_ context.Context, _ pluginhost.VerifiedImage, _ pluginhost.LaunchPolicy) (pluginhost.Child, error) {
	hostToPlugR, hostToPlugW := io.Pipe()
	plugToHostR, plugToHostW := io.Pipe()
	stderrR, stderrW := io.Pipe()
	_ = stderrW.Close()

	fr := newFreezeableReader(hostToPlugR)
	srvCtx, srvCancel := context.WithCancel(context.Background())
	srv := l.newServer()
	done := make(chan error, 1)
	go func() {
		err := srv.Serve(srvCtx, fr, plugToHostW)
		_ = plugToHostW.Close()
		_ = hostToPlugR.Close()
		done <- err
	}()

	child := &sdkPipeChild{
		pid:     int(300000 + l.nextPID.Add(1)),
		stdinW:  hostToPlugW,
		stdoutR: plugToHostR,
		stderrR: stderrR,
		reader:  fr,
		cancel:  srvCancel,
		done:    done,
	}
	l.mu.Lock()
	l.activeChild = child
	l.mu.Unlock()
	return child, nil
}

func (l *sdkEngineLauncher) freezeActiveChild() {
	l.mu.Lock()
	ch := l.activeChild
	l.mu.Unlock()
	if ch != nil {
		ch.reader.freeze()
	}
}

func setupSDKEngineHost(
	t *testing.T,
	pluginID, engineID string,
	cfg pluginhost.Config,
	newServer func() *pluginsdk.Server,
) (*pluginhost.Host, *sdkEngineLauncher) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	e2eMust(t, err, "keygen")
	dataDir := t.TempDir()
	dir := filepath.Join(dataDir, "plugins", pluginID)
	target := pluginhost.CurrentPlatform()
	artPath := "bin/" + target + "/plugin"
	if strings.HasPrefix(target, "windows-") {
		artPath += ".exe"
	}
	binBytes := []byte("sdk-e2e-engine-" + pluginID)
	sum := sha256.Sum256(binBytes)
	fullArt := filepath.Join(dir, filepath.FromSlash(artPath))
	e2eMust(t, os.MkdirAll(filepath.Dir(fullArt), 0o700), "mkdir artifact")
	e2eMust(t, os.WriteFile(fullArt, binBytes, 0o700), "write artifact")

	m := pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              pluginID,
		Version:         "1.0.0",
		DisplayName:     pluginID,
		API:             pluginapi.V2_12Range,
		Runtime:         pluginapi.RuntimeNativeBin,
		Artifacts:       map[string]pluginapi.Artifact{target: {Path: artPath, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(binBytes))}},
		Engines:         []pluginapi.EngineDecl{{ID: engineID, DisplayName: "SDK Demo Engine"}},
	}
	e2eMust(t, m.Validate(), "validate manifest")
	raw, err := json.Marshal(m)
	e2eMust(t, err, "marshal manifest")
	e2eMust(t, os.WriteFile(filepath.Join(dir, "manifest.json"), raw, 0o600), "write manifest.json")
	sig, err := pluginhost.SignManifest(raw, "k1", priv)
	e2eMust(t, err, "sign manifest")
	e2eMust(t, os.WriteFile(filepath.Join(dir, "manifest.sig"), sig, 0o600), "write manifest.sig")

	launcher := &sdkEngineLauncher{newServer: newServer}
	cfg.DataDir = dataDir
	cfg.Launcher = launcher
	cfg.TrustPolicy = pluginhost.TrustPolicy{
		Keys: []pluginhost.TrustedKey{{KeyID: "k1", PublicKey: pub, AllowedPrefixes: []string{"com.e2e."}}},
	}
	h := pluginhost.New(cfg)
	t.Cleanup(func() { _ = h.Close(context.Background()) })
	_, err = h.Refresh(context.Background())
	e2eMust(t, err, "host Refresh")
	return h, launcher
}

func TestHostStartEngineTurnSilentSurvivalCallerAbortNoBreakerAndPingLiveness(t *testing.T) {
	const (
		pluginID = "com.e2e.unbounded"
		engineID = "demo"
	)

	turnStarted := make(chan string, 16)
	turnCanceled := make(chan string, 16)
	releaseSilent := make(chan struct{})

	newServer := func() *pluginsdk.Server {
		srv := pluginsdk.New(pluginapi.Identity{ID: pluginID, Version: "1.0.0", API: pluginapi.V2_12Range})
		if err := srv.Engine(engineID, pluginsdk.EngineHandler{
			ListModels: func(_ context.Context, _ pluginapi.EngineModelsRequest, _ *pluginsdk.Host) (pluginapi.EngineModelsResponse, error) {
				return pluginapi.EngineModelsResponse{Models: []pluginapi.EngineModel{{ModelID: "m1", Name: "M1"}}}, nil
			},
			RunTurn: func(ctx context.Context, run pluginsdk.EngineTurnRun) (pluginapi.EngineTurnResult, error) {
				turnStarted <- run.Request.TurnID
				switch {
				case run.Request.TurnID == "turn-silent-ok":
					select {
					case <-releaseSilent:
						return pluginapi.EngineTurnResult{StopReason: "done", Text: "silent-ok"}, nil
					case <-ctx.Done():
						turnCanceled <- run.Request.TurnID
						return pluginapi.EngineTurnResult{}, ctx.Err()
					}
				case strings.HasPrefix(run.Request.TurnID, "turn-abort-"):
					<-ctx.Done()
					turnCanceled <- run.Request.TurnID
					return pluginapi.EngineTurnResult{}, ctx.Err()
				case run.Request.TurnID == "turn-ping-freeze":
					<-ctx.Done()
					return pluginapi.EngineTurnResult{}, ctx.Err()
				default:
					return pluginapi.EngineTurnResult{StopReason: "done", Text: "quick-ok"}, nil
				}
			},
		}); err != nil {
			t.Fatalf("register engine failed: %v", err)
		}
		return srv
	}

	// 配置极短 IdleTimeout (60ms) 与心跳间隔 (60ms / 超时 150ms)，
	// 同时验证：① 在途静默回合不被空闲回收或传输超时误杀；② 熔断器不会因调用方取消/deadline 开路；③ 真失联仍被 OpPing 回收。
	h, launcher := setupSDKEngineHost(t, pluginID, engineID, pluginhost.Config{
		IdleTimeout:         60 * time.Millisecond,
		HeartbeatInterval:   60 * time.Millisecond,
		HeartbeatTimeout:    150 * time.Millisecond,
		CircuitWindow:       30 * time.Second,
		CircuitOpenDuration: 30 * time.Second,
		CircuitThreshold:    3,
	}, newServer)

	// 1. 零事件静默等待超过 3 倍 IdleTimeout：通过真实 Host.StartEngineTurn 不得被误杀或空闲回收。
	type turnOutcome struct {
		res pluginapi.EngineTurnResult
		err error
	}
	silentCh := make(chan turnOutcome, 1)
	go func() {
		res, err := h.StartEngineTurn(context.Background(), pluginID, pluginapi.EngineTurnRequest{
			TurnID: "turn-silent-ok", SessionID: "s1", EngineID: engineID, Text: "long background task",
		}, nil)
		silentCh <- turnOutcome{res: res, err: err}
	}()
	select {
	case tid := <-turnStarted:
		if tid != "turn-silent-ok" {
			t.Fatalf("unexpected started turnId %q", tid)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for turn-silent-ok start")
	}
	quietTimer := time.NewTimer(220 * time.Millisecond)
	select {
	case out := <-silentCh:
		quietTimer.Stop()
		t.Fatalf("Host.StartEngineTurn killed silent turn prematurely: res=%+v err=%v", out.res, out.err)
	case <-quietTimer.C:
	}
	close(releaseSilent)
	select {
	case out := <-silentCh:
		if out.err != nil || out.res.Text != "silent-ok" {
			t.Fatalf("unexpected turn-silent-ok outcome: res=%+v err=%v", out.res, out.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for turn-silent-ok completion")
	}

	// 2. 连续 4 次调用方 deadline/cancel（超过 CircuitThreshold=3）：
	//    每次必须立刻传播 context.Canceled 到插件，且绝不触发 circuit_open 熔断。
	for i := 0; i < 4; i++ {
		tid := "turn-abort-dl-" + string(rune('a'+i))
		var (
			runCtx context.Context
			cancel context.CancelFunc
		)
		if i%2 == 0 {
			runCtx, cancel = context.WithTimeout(context.Background(), 40*time.Millisecond)
		} else {
			runCtx, cancel = context.WithCancel(context.Background())
		}
		errCh := make(chan error, 1)
		go func(c context.Context, turnID string) {
			_, err := h.StartEngineTurn(c, pluginID, pluginapi.EngineTurnRequest{
				TurnID: turnID, SessionID: "s1", EngineID: engineID, Text: "bounded",
			}, nil)
			errCh <- err
		}(runCtx, tid)
		select {
		case started := <-turnStarted:
			if started != tid {
				t.Fatalf("started = %q, want %q", started, tid)
			}
		case <-time.After(2 * time.Second):
			cancel()
			t.Fatalf("timed out waiting for %s start", tid)
		}
		if i%2 != 0 {
			cancel()
		}
		select {
		case err := <-errCh:
			cancel()
			var perr *pluginapi.Error
			wantCode := pluginapi.CodeDeadlineExceeded
			if i%2 != 0 {
				wantCode = pluginapi.CodeCancelled
			}
			if !errors.As(err, &perr) || perr.Code != wantCode {
				t.Fatalf("%s expected %q, got %v", tid, wantCode, err)
			}
		case <-time.After(2 * time.Second):
			cancel()
			t.Fatalf("timed out waiting for %s abort", tid)
		}
		select {
		case ctid := <-turnCanceled:
			if ctid != tid {
				t.Fatalf("canceled = %q, want %q", ctid, tid)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("pluginsdk.Server RunTurn ctx was not canceled for %s", tid)
		}
	}

	// 连续 4 次调用方中止后，下一正常回合必须立即可用（绝非 circuit_open）。
	quickRes, err := h.StartEngineTurn(context.Background(), pluginID, pluginapi.EngineTurnRequest{
		TurnID: "turn-after-aborts", SessionID: "s1", EngineID: engineID, Text: "health check",
	}, nil)
	if err != nil || quickRes.Text != "quick-ok" {
		t.Fatalf("turn after 4 caller aborts must succeed without circuit_open, got res=%+v err=%v", quickRes, err)
	}
	if got := <-turnStarted; got != "turn-after-aborts" {
		t.Fatalf("unexpected started turnId %q, want turn-after-aborts", got)
	}

	// 3. 真正卡死插件进程事件循环（停止应答控制通道 OpPing）：
	//    进程监控层在连续 2 次心跳超时后必须强杀实例并使在途 StartEngineTurn 返回 CodeProcessExited。
	freezeErrCh := make(chan error, 1)
	go func() {
		_, err := h.StartEngineTurn(context.Background(), pluginID, pluginapi.EngineTurnRequest{
			TurnID: "turn-ping-freeze", SessionID: "s1", EngineID: engineID, Text: "freeze plugin",
		}, nil)
		freezeErrCh <- err
	}()
	select {
	case tid := <-turnStarted:
		if tid != "turn-ping-freeze" {
			t.Fatalf("unexpected started turnId %q", tid)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for turn-ping-freeze start")
	}
	launcher.freezeActiveChild()

	select {
	case err := <-freezeErrCh:
		var perr *pluginapi.Error
		if !errors.As(err, &perr) || perr.Code != pluginapi.CodeProcessExited {
			t.Fatalf("expected CodeProcessExited after OpPing liveness failure, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Host.StartEngineTurn did not abort after plugin stopped answering OpPing")
	}
}
