package pluginhost

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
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

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

// fakeClock 是确定性测试时钟，用于熔断 30s 窗口与 60Hz 手动帧合批验收。
type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*fakeTimer
}

type fakeTimer struct {
	clk     *fakeClock
	fireAt  time.Time
	fn      func()
	stopped bool
	fired   bool
}

func newFakeClock(start time.Time) *fakeClock {
	return &fakeClock{now: start}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) AfterFunc(d time.Duration, fn func()) Stoppable {
	c.mu.Lock()
	t := &fakeTimer{clk: c, fireAt: c.now.Add(d), fn: fn}
	c.timers = append(c.timers, t)
	c.mu.Unlock()
	return t
}

func (t *fakeTimer) Stop() bool {
	t.clk.mu.Lock()
	defer t.clk.mu.Unlock()
	if t.stopped || t.fired {
		return false
	}
	t.stopped = true
	return true
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	var due []func()
	var remain []*fakeTimer
	for _, t := range c.timers {
		if t.stopped {
			continue
		}
		if !t.fireAt.After(c.now) {
			t.fired = true
			due = append(due, t.fn)
		} else {
			remain = append(remain, t)
		}
	}
	c.timers = remain
	c.mu.Unlock()
	for _, fn := range due {
		fn()
	}
}

// compiledFixture 缓存本次 go test 进程内从 testdata/external 实时编译出的独立外部二进制。
var (
	compileFixtureOnce sync.Once
	compiledBinBytes   []byte
	compiledBinSHA     string
	compiledTemplate   string
	compileFixtureErr  error
)

func buildExternalFixture(t *testing.T) (binBytes []byte, binSHA string, manifestTpl string) {
	t.Helper()
	compileFixtureOnce.Do(func() {
		wd, err := os.Getwd()
		if err != nil {
			compileFixtureErr = err
			return
		}
		repoRoot := filepath.Clean(filepath.Join(wd, "..", "..", ".."))
		pkgDir := filepath.Join(repoRoot, "pkg")
		srcDir := filepath.Join(wd, "testdata", "external")

		tplBytes, err := os.ReadFile(filepath.Join(srcDir, "manifest.template.json"))
		if err != nil {
			compileFixtureErr = err
			return
		}
		compiledTemplate = string(tplBytes)

		tmpBuildDir, err := os.MkdirTemp("", "plume-fixture-build-*")
		if err != nil {
			compileFixtureErr = err
			return
		}
		defer os.RemoveAll(tmpBuildDir)

		mainSrc, err := os.ReadFile(filepath.Join(srcDir, "main.go"))
		if err != nil {
			compileFixtureErr = err
			return
		}
		if err := os.WriteFile(filepath.Join(tmpBuildDir, "main.go"), mainSrc, 0o600); err != nil {
			compileFixtureErr = err
			return
		}
		goMod := fmt.Sprintf("module example.invalid/plume-fixture\n\ngo 1.22.0\n\nrequire github.com/wJiaaa/plume/pkg v1.0.0\n\nreplace github.com/wJiaaa/plume/pkg => %s\n", filepath.ToSlash(pkgDir))
		if err := os.WriteFile(filepath.Join(tmpBuildDir, "go.mod"), []byte(goMod), 0o600); err != nil {
			compileFixtureErr = err
			return
		}

		outBin := filepath.Join(tmpBuildDir, "fixture-bin")
		if runtime.GOOS == "windows" {
			outBin += ".exe"
		}
		cmd := exec.Command("go", "build", "-ldflags=-s -w", "-o", outBin, ".")
		cmd.Dir = tmpBuildDir
		cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0", "GOMAXPROCS=2")
		if out, err := cmd.CombinedOutput(); err != nil {
			compileFixtureErr = fmt.Errorf("go build fixture failed: %v\n%s", err, string(out))
			return
		}
		// 预跑一次刚编译出的临时二进制，避免 macOS Apple Silicon 首次 CDHash 策略评估拖慢首个测试的 3s 握手预算。
		warm := exec.Command(outBin)
		warm.Env = []string{"FIXTURE_MODE=bad_frame"}
		_ = warm.Run()
		b, err := os.ReadFile(outBin)
		if err != nil {
			compileFixtureErr = err
			return
		}
		sum := sha256.Sum256(b)
		compiledBinBytes = b
		compiledBinSHA = hex.EncodeToString(sum[:])
	})
	if compileFixtureErr != nil {
		t.Fatalf("failed to compile external fixture binary: %v", compileFixtureErr)
	}
	return compiledBinBytes, compiledBinSHA, compiledTemplate
}

// testControlledLauncher 是仅存在于 *_test.go 中的测试受控启动器：
// 固定允许的 staging 根路径与预期二进制摘要，清空继承环境并显式列白名单，不接受任意程序。
// 它只验证协议传输与进程生命周期，不宣称为生产 OS 沙箱。
type testControlledLauncher struct {
	allowedStagingRoot string
	mu                 sync.Mutex
	allowedHashes      map[string]bool
	extraEnvByPlugin   map[string][]string
	launchedPIDs       []int
	launchedChildren   []*osProcessChild
}

func newTestControlledLauncher(stagingRoot string, allowedHashes ...string) *testControlledLauncher {
	m := make(map[string]bool, len(allowedHashes))
	for _, h := range allowedHashes {
		m[h] = true
	}
	return &testControlledLauncher{
		allowedStagingRoot: filepath.Clean(stagingRoot),
		allowedHashes:      m,
		extraEnvByPlugin:   make(map[string][]string),
	}
}

func (l *testControlledLauncher) allowHash(h string) {
	l.mu.Lock()
	l.allowedHashes[h] = true
	l.mu.Unlock()
}

func (l *testControlledLauncher) setPluginEnv(pluginID string, kv ...string) {
	l.mu.Lock()
	l.extraEnvByPlugin[pluginID] = append([]string(nil), kv...)
	l.mu.Unlock()
}

func (l *testControlledLauncher) Available() bool { return true }

func (l *testControlledLauncher) Launch(_ context.Context, img VerifiedImage, policy LaunchPolicy) (Child, error) {
	cleanPath := filepath.Clean(img.StagedPath)
	rel, err := filepath.Rel(l.allowedStagingRoot, cleanPath)
	if err != nil || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return nil, pluginapi.NewError(pluginapi.CodeUntrusted, "test launcher rejected path outside staging root")
	}

	l.mu.Lock()
	hashOK := l.allowedHashes[img.BinarySHA256]
	extraEnv := append([]string(nil), l.extraEnvByPlugin[img.PluginID]...)
	l.mu.Unlock()
	if !hashOK {
		return nil, pluginapi.NewError(pluginapi.CodeUntrusted, "test launcher rejected unexpected binary hash")
	}

	cmd := exec.Command(cleanPath)
	cmd.Dir = policy.TempDir
	// 清空继承环境，仅显式注入受控白名单环境变量。
	env := []string{
		"TMPDIR=" + policy.TempDir,
		"FIXTURE_ID=" + img.PluginID,
		"FIXTURE_VERSION=" + img.Version,
	}
	env = append(env, extraEnv...)
	cmd.Env = env
	configureTestChildCmd(cmd)

	// 使用独立 os.Pipe 而非 cmd.StdinPipe/StdoutPipe/StderrPipe：
	// 宿主会在独立协程中与 readStdoutLoop 并发调用 child.Wait()，若使用 cmd.StdoutPipe，
	// cmd.Wait() 会在子进程退出瞬间关闭 stdout 读端，截断尚未读完的大帧/坏帧缓冲。
	stdinR, stdinW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		_ = stdinR.Close()
		_ = stdinW.Close()
		return nil, err
	}
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		_ = stdinR.Close()
		_ = stdinW.Close()
		_ = stdoutR.Close()
		_ = stdoutW.Close()
		return nil, err
	}
	cmd.Stdin = stdinR
	cmd.Stdout = stdoutW
	cmd.Stderr = stderrW
	if err := cmd.Start(); err != nil {
		_ = stdinR.Close()
		_ = stdinW.Close()
		_ = stdoutR.Close()
		_ = stdoutW.Close()
		_ = stderrR.Close()
		_ = stderrW.Close()
		return nil, err
	}
	// 子进程已继承子端 fd，父进程立即关闭子端以确保子进程退出后读端正常收到 EOF。
	_ = stdinR.Close()
	_ = stdoutW.Close()
	_ = stderrW.Close()
	pid := cmd.Process.Pid
	child := &osProcessChild{
		cmd:    cmd,
		pid:    pid,
		stdin:  stdinW,
		stdout: stdoutR,
		stderr: stderrR,
	}
	l.mu.Lock()
	l.launchedPIDs = append(l.launchedPIDs, pid)
	l.launchedChildren = append(l.launchedChildren, child)
	l.mu.Unlock()

	return child, nil
}

func (l *testControlledLauncher) assertZeroResidualProcesses(t *testing.T) {
	t.Helper()
	l.mu.Lock()
	children := append([]*osProcessChild(nil), l.launchedChildren...)
	l.mu.Unlock()
	for _, ch := range children {
		deadline := time.After(2 * time.Second)
		tick := time.NewTicker(10 * time.Millisecond)
	waitChild:
		for {
			if ch.exited.Load() && !isTestPIDAlive(ch.pid) {
				break
			}
			select {
			case <-tick.C:
			case <-deadline:
				t.Errorf("residual child process still alive: pid=%d waited=%v", ch.pid, ch.exited.Load())
				break waitChild
			}
		}
		tick.Stop()
	}
}

type osProcessChild struct {
	cmd    *exec.Cmd
	pid    int
	stdin  io.WriteCloser
	stdout io.ReadCloser
	stderr io.ReadCloser
	exited atomic.Bool
}

func (c *osProcessChild) PID() int              { return c.pid }
func (c *osProcessChild) Stdin() io.WriteCloser { return c.stdin }
func (c *osProcessChild) Stdout() io.ReadCloser { return c.stdout }
func (c *osProcessChild) Stderr() io.ReadCloser { return c.stderr }
func (c *osProcessChild) Wait() error {
	err := c.cmd.Wait()
	c.exited.Store(true)
	return err
}
func (c *osProcessChild) Kill() error {
	return killTestChildProcess(c.cmd, c.pid)
}

type fixtureInstallOpts struct {
	DirName      string
	ID           string
	Version      string
	DisplayName  string
	Target       string
	ArtifactPath string
	ArtifactSHA  string
	KeyID        string
	PrivateKey   ed25519.PrivateKey
	SkipSig      bool
	MutateJSON   func(string) string
	MutateSig    func([]byte) []byte
	MutateBin    func([]byte) []byte
}

func generateTestKeypair(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

func installTestPlugin(t *testing.T, pluginsRoot string, binBytes []byte, binSHA, tpl string, opts fixtureInstallOpts) string {
	t.Helper()
	if opts.ID == "" {
		opts.ID = "fixture.example"
	}
	if opts.DirName == "" {
		opts.DirName = opts.ID
	}
	if opts.Version == "" {
		opts.Version = "1.0.0"
	}
	if opts.DisplayName == "" {
		opts.DisplayName = "Fixture Example"
	}
	if opts.Target == "" {
		opts.Target = CurrentPlatform()
	}
	if opts.ArtifactPath == "" {
		if strings.HasPrefix(opts.Target, "windows-") {
			opts.ArtifactPath = "bin/" + opts.Target + "/plugin.exe"
		} else {
			opts.ArtifactPath = "bin/" + opts.Target + "/plugin"
		}
	}
	if opts.ArtifactSHA == "" {
		opts.ArtifactSHA = binSHA
	}
	if opts.KeyID == "" {
		opts.KeyID = "test-key-1"
	}

	pluginDir := filepath.Join(pluginsRoot, opts.DirName)
	binFull := filepath.Join(pluginDir, filepath.FromSlash(opts.ArtifactPath))
	if err := os.MkdirAll(filepath.Dir(binFull), 0o700); err != nil {
		t.Fatal(err)
	}
	writeBin := append([]byte(nil), binBytes...)
	if opts.MutateBin != nil {
		writeBin = opts.MutateBin(writeBin)
	}
	if err := os.WriteFile(binFull, writeBin, 0o700); err != nil {
		t.Fatal(err)
	}

	manifestStr := strings.NewReplacer(
		"{{ID}}", opts.ID,
		"{{VERSION}}", opts.Version,
		"{{DISPLAY_NAME}}", opts.DisplayName,
		"{{TARGET}}", opts.Target,
		"{{ARTIFACT_PATH}}", opts.ArtifactPath,
		"{{ARTIFACT_SHA256}}", opts.ArtifactSHA,
	).Replace(tpl)
	if opts.MutateJSON != nil {
		manifestStr = opts.MutateJSON(manifestStr)
	}
	rawManifest := []byte(manifestStr)
	if err := os.WriteFile(filepath.Join(pluginDir, "manifest.json"), rawManifest, 0o600); err != nil {
		t.Fatal(err)
	}

	if !opts.SkipSig && opts.PrivateKey != nil {
		sigRaw, err := SignManifest(rawManifest, opts.KeyID, opts.PrivateKey)
		if err != nil {
			t.Fatal(err)
		}
		if opts.MutateSig != nil {
			sigRaw = opts.MutateSig(sigRaw)
		}
		if err := os.WriteFile(filepath.Join(pluginDir, "manifest.sig"), sigRaw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return pluginDir
}

func TestControlledLauncherWaitPreservesBufferedStdoutAfterExit(t *testing.T) {
	binBytes, binSHA, _ := buildExternalFixture(t)

	stagingDir := t.TempDir()
	binName := "fixture-bin"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	stagedPath := filepath.Join(stagingDir, binName)
	if err := os.WriteFile(stagedPath, binBytes, 0o700); err != nil {
		t.Fatalf("write staged fixture binary failed: %v", err)
	}
	img := VerifiedImage{
		PluginID:     "fixture.waitdrain",
		Version:      "1.0.0",
		Runtime:      pluginapi.RuntimeNativeBin,
		BinarySHA256: binSHA,
		Generation:   "test-gen",
		StagedPath:   stagedPath,
		Size:         int64(len(binBytes)),
	}

	launcher := newTestControlledLauncher(stagingDir, binSHA)
	launcher.setPluginEnv("fixture.waitdrain", "FIXTURE_MODE=bad_frame")

	child, err := launcher.Launch(context.Background(), img, LaunchPolicy{
		PluginID:   "fixture.waitdrain",
		Generation: img.Generation,
		TempDir:    t.TempDir(),
	})
	if err != nil {
		t.Fatalf("Launch failed: %v", err)
	}
	defer func() {
		_ = child.Stdin().Close()
		_ = child.Stdout().Close()
		_ = child.Stderr().Close()
		launcher.assertZeroResidualProcesses(t)
	}()

	// 宿主 Wait 协程与 readStdoutLoop 并发运行：Wait 返回后绝不能关闭 Stdout 读端，
	// 否则退出前已写入内核管道缓冲的坏帧/超大帧会被截断成 file already closed 并误判为 process_exited。
	if err := child.Wait(); err != nil {
		t.Fatalf("Wait failed: %v", err)
	}
	got, err := io.ReadAll(child.Stdout())
	if err != nil {
		t.Fatalf("Stdout read after Wait must drain buffered bytes instead of failing: %v", err)
	}
	if string(got) != "{not valid json\n" {
		t.Fatalf("expected buffered bad_frame payload, got %q", string(got))
	}
}
