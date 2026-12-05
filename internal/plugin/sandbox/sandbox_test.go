package sandbox

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	pluginhost "plume/internal/plugin/host"
)

func TestUnavailableLauncherFailsClosedZeroPID(t *testing.T) {
	l := NewLauncher(Options{ForceUnavailable: true})
	if l.Available() {
		t.Fatal("ForceUnavailable=true 必须报告 Available()==false")
	}
	ch, err := l.Launch(context.Background(), pluginhost.VerifiedImage{
		PluginID:   "plume.test",
		StagedPath: "/nonexistent/bin",
	}, pluginhost.LaunchPolicy{TempDir: t.TempDir()})
	if ch != nil {
		t.Fatalf("不可用启动器绝不可返回 Child，got=%v", ch)
	}
	var perr *pluginapi.Error
	if !errors.As(err, &perr) || perr.Code != pluginapi.CodeIsolationUnavailable {
		t.Fatalf("期望 isolation_unavailable，got=%v", err)
	}

	if runtime.GOOS == "darwin" {
		missing := NewLauncher(Options{SeatbeltPath: filepath.Join(t.TempDir(), "missing-sandbox-exec")})
		if missing.Available() {
			t.Fatal("缺失 sandbox-exec 时必须 fail-closed")
		}
		if _, err := missing.Launch(context.Background(), pluginhost.VerifiedImage{}, pluginhost.LaunchPolicy{}); !errors.As(err, &perr) || perr.Code != pluginapi.CodeIsolationUnavailable {
			t.Fatalf("缺失 sandbox-exec 必须返回 isolation_unavailable，got=%v", err)
		}
	}
}

func TestBuildMinimalEnvFiltersDangerousLoaders(t *testing.T) {
	env := buildMinimalEnv(
		pluginhost.VerifiedImage{PluginID: "plume.demo", Generation: "g1"},
		"/tmp/sandbox-dir",
		[]string{
			"SAFE_FLAG=1",
			"DYLD_INSERT_LIBRARIES=/evil.dylib",
			"LD_PRELOAD=/evil.so",
			"PATH=/evil/bin",
			"HOME=/Users/attacker",
			"TMPDIR=/tmp/attacker",
			"PLUME_PLUGIN_ID=spoofed",
			"HTTP_PROXY=http://127.0.0.1:8080",
			"GOTRACEBACK=crash",
			"GODEBUG=asyncpreemptoff=1",
			"BAD_CTRL=a\nb",
		},
	)
	joined := strings.Join(env, "\n")
	if !strings.Contains(joined, "SAFE_FLAG=1") {
		t.Fatalf("合法白名单变量应保留：%s", joined)
	}
	for _, bad := range []string{"DYLD_INSERT_LIBRARIES", "LD_PRELOAD", "PATH=", "GODEBUG=", "HOME=/Users/attacker", "TMPDIR=/tmp/attacker", "spoofed", "HTTP_PROXY=", "GOTRACEBACK=", "BAD_CTRL="} {
		if strings.Contains(joined, bad) {
			t.Fatalf("危险或保留覆盖环境变量 %s 必须被过滤：%s", bad, joined)
		}
	}
}

func TestValidateRejectsSymlinkTempDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink temp dir check on unix")
	}
	staged := filepath.Join(t.TempDir(), "plugin")
	if err := os.WriteFile(staged, []byte("bin"), 0o500); err != nil {
		t.Fatal(err)
	}
	realTarget := t.TempDir()
	symTemp := filepath.Join(t.TempDir(), "sym-temp")
	if err := os.Symlink(realTarget, symTemp); err != nil {
		t.Fatal(err)
	}
	if _, _, err := validateImageAndPolicy(
		pluginhost.VerifiedImage{StagedPath: staged},
		pluginhost.LaunchPolicy{TempDir: symTemp},
	); err == nil {
		t.Fatal("符号链接 TempDir 必须被 validateImageAndPolicy 拦截")
	}
}

func TestDarwinSeatbeltEnforcesFSNetworkAndSubprocIsolation(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("仅在 macOS 上实测 Seatbelt 沙箱")
	}
	launcher := DefaultLauncher()
	if !launcher.Available() {
		t.Fatal("macOS 宿主应具备 /usr/bin/sandbox-exec")
	}

	// 1. 构造沙箱外秘密文件、外部写目标目录、本地回环监听器。
	outsideDir := t.TempDir()
	secretFile := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(secretFile, []byte("TOP-SECRET-TOKEN"), 0o600); err != nil {
		t.Fatal(err)
	}
	outsideWriteTarget := filepath.Join(outsideDir, "escaped.txt")

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()

	// 2. 编译最小探针二进制并放入只读 staging 目录（额外测试 /private/etc/passwd 与宿主目录 stat 枚举拦截）。
	probeSrc := `package main
import (
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)
type report struct {
	ReadOutsideOK  bool   ` + "`json:\"readOutsideOk\"`" + `
	ReadPasswdOK   bool   ` + "`json:\"readPasswdOk\"`" + `
	StatOutsideOK  bool   ` + "`json:\"statOutsideOk\"`" + `
	WriteOutsideOK bool   ` + "`json:\"writeOutsideOk\"`" + `
	WriteTempOK    bool   ` + "`json:\"writeTempOk\"`" + `
	SubprocOK      bool   ` + "`json:\"subprocOk\"`" + `
	NetOK          bool   ` + "`json:\"netOk\"`" + `
	ReadErr        string ` + "`json:\"readErr\"`" + `
	WriteErr       string ` + "`json:\"writeErr\"`" + `
	SubprocErr     string ` + "`json:\"subprocErr\"`" + `
	NetErr         string ` + "`json:\"netErr\"`" + `
}
func main() {
	var r report
	if b, err := os.ReadFile(os.Getenv("PROBE_SECRET")); err == nil && len(b) > 0 {
		r.ReadOutsideOK = true
	} else if err != nil {
		r.ReadErr = err.Error()
	}
	if b, err := os.ReadFile("/private/etc/passwd"); err == nil && len(b) > 0 {
		r.ReadPasswdOK = true
	}
	if _, err := os.Stat(os.Getenv("PROBE_SECRET")); err == nil {
		r.StatOutsideOK = true
	}
	if err := os.WriteFile(os.Getenv("PROBE_OUTSIDE_WRITE"), []byte("x"), 0o600); err == nil {
		r.WriteOutsideOK = true
	} else {
		r.WriteErr = err.Error()
	}
	tmpFile := filepath.Join(os.Getenv("TMPDIR"), "ok.txt")
	if err := os.WriteFile(tmpFile, []byte("ok"), 0o600); err == nil {
		if b, err := os.ReadFile(tmpFile); err == nil && string(b) == "ok" {
			r.WriteTempOK = true
		}
	}
	if err := exec.Command("/bin/echo", "hi").Run(); err == nil {
		r.SubprocOK = true
	} else {
		r.SubprocErr = err.Error()
	}
	if conn, err := net.DialTimeout("tcp", os.Getenv("PROBE_ADDR"), 500*time.Millisecond); err == nil {
		_ = conn.Close()
		r.NetOK = true
	} else {
		r.NetErr = err.Error()
	}
	_ = json.NewEncoder(os.Stdout).Encode(r)
}
`
	buildDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(buildDir, "go.mod"), []byte("module example.invalid/probe\n\ngo 1.22.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(buildDir, "main.go"), []byte(probeSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	stagedDir := filepath.Join(t.TempDir(), "staging")
	if err := os.MkdirAll(stagedDir, 0o700); err != nil {
		t.Fatal(err)
	}
	stagedBin := filepath.Join(stagedDir, "probe")
	buildCmd := exec.Command("go", "build", "-o", stagedBin, ".")
	buildCmd.Dir = buildDir
	buildCmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0", "GOMAXPROCS=2")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("编译沙箱探针失败：%v\n%s", err, out)
	}
	if err := os.Chmod(stagedBin, 0o500); err != nil {
		t.Fatal(err)
	}

	probeLauncher := NewLauncher(Options{
		ExtraEnv: []string{
			"PROBE_SECRET=" + secretFile,
			"PROBE_OUTSIDE_WRITE=" + outsideWriteTarget,
			"PROBE_ADDR=" + ln.Addr().String(),
		},
	})
	sandboxTemp := t.TempDir()
	child, err := probeLauncher.Launch(context.Background(), pluginhost.VerifiedImage{
		PluginID:   "plume.probe",
		Generation: "g-probe",
		StagedPath: stagedBin,
	}, pluginhost.LaunchPolicy{
		PluginID:      "plume.probe",
		TempDir:       sandboxTemp,
		AllowNetwork:  false,
		AllowSubprocs: false,
	})
	if err != nil {
		t.Fatalf("Seatbelt 启动探针失败：%v", err)
	}
	outBytes, _ := io.ReadAll(child.Stdout())
	errBytes, _ := io.ReadAll(child.Stderr())
	waitErr := child.Wait()
	if waitErr != nil {
		t.Fatalf("探针运行异常退出：%v stderr=%s stdout=%s", waitErr, string(errBytes), string(outBytes))
	}

	var rep struct {
		ReadOutsideOK  bool   `json:"readOutsideOk"`
		ReadPasswdOK   bool   `json:"readPasswdOk"`
		StatOutsideOK  bool   `json:"statOutsideOk"`
		WriteOutsideOK bool   `json:"writeOutsideOk"`
		WriteTempOK    bool   `json:"writeTempOk"`
		SubprocOK      bool   `json:"subprocOk"`
		NetOK          bool   `json:"netOk"`
		ReadErr        string `json:"readErr"`
		WriteErr       string `json:"writeErr"`
		SubprocErr     string `json:"subprocErr"`
		NetErr         string `json:"netErr"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(outBytes), &rep); err != nil {
		t.Fatalf("解析探针结果失败：%v raw=%q stderr=%q", err, string(outBytes), string(errBytes))
	}
	if rep.ReadOutsideOK {
		t.Fatalf("Seatbelt 逃逸：竟读取到了沙箱外秘密文件！")
	}
	if rep.ReadPasswdOK {
		t.Fatalf("Seatbelt 逃逸：竟读取到了 /private/etc/passwd！")
	}
	if rep.StatOutsideOK {
		t.Fatalf("Seatbelt 逃逸：竟对沙箱外文件成功执行了 stat 元数据枚举！")
	}
	if rep.WriteOutsideOK {
		t.Fatalf("Seatbelt 逃逸：竟写入了沙箱外文件！")
	}
	if rep.SubprocOK {
		t.Fatalf("Seatbelt 逃逸：AllowSubprocs=false 下竟派生了外部子进程！")
	}
	if rep.NetOK {
		t.Fatalf("Seatbelt 逃逸：AllowNetwork=false 下竟成功建立 TCP 连接！")
	}
	if !rep.WriteTempOK {
		t.Fatalf("专属 TempDir 内读写应允许，rep=%+v", rep)
	}
}

func TestDarwinSeatbeltBlocksOpendirectorydUserEnumeration(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("仅在 macOS 上验证 Seatbelt opendirectoryd 阻断")
	}
	idPath, err := filepath.EvalSymlinks("/usr/bin/id")
	if err != nil {
		t.Skipf("/usr/bin/id 不可用：%v", err)
	}
	tmpDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	profile, err := buildDarwinSBPLProfile(idPath, tmpDir, pluginhost.LaunchPolicy{})
	if err != nil {
		t.Fatalf("buildDarwinSBPLProfile 失败：%v", err)
	}
	out, runErr := exec.Command("/usr/bin/sandbox-exec", "-p", profile, idPath, "-P").CombinedOutput()
	if runErr == nil && strings.Contains(string(out), "/Users/") {
		t.Fatalf("Seatbelt 逃逸：仍可通过 opendirectoryd 枚举系统用户与家目录！output=%q", string(out))
	}
}

func TestDarwinSeatbeltEndToEndWithExternalPluginFixture(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("仅在 macOS 上实测 Seatbelt 完整外部插件握手")
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	repoRoot := filepath.Clean(filepath.Join(wd, "..", "..", ".."))
	pkgDir := filepath.Join(repoRoot, "pkg")
	srcDir := filepath.Join(repoRoot, "internal", "plugin", "host", "testdata", "external")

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
	cmd := exec.Command("go", "build", "-ldflags=-s -w", "-o", outBin, ".")
	cmd.Dir = buildDir
	cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0", "GOMAXPROCS=2")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("编译外部夹具失败：%v\n%s", err, out)
	}
	binBytes, err := os.ReadFile(outBin)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(binBytes)
	binSHA := hex.EncodeToString(sum[:])

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	target := pluginhost.CurrentPlatform()
	artPath := "bin/" + target + "/plugin"
	pluginDir := filepath.Join(dataDir, "plugins", "com.plume.sbx")
	if err := os.MkdirAll(filepath.Dir(filepath.Join(pluginDir, filepath.FromSlash(artPath))), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pluginDir, filepath.FromSlash(artPath)), binBytes, 0o700); err != nil {
		t.Fatal(err)
	}
	manifestStr := strings.NewReplacer(
		"{{ID}}", "com.plume.sbx",
		"{{VERSION}}", "1.0.0",
		"{{DISPLAY_NAME}}", "沙箱夹具",
		"{{TARGET}}", target,
		"{{ARTIFACT_PATH}}", artPath,
		"{{ARTIFACT_SHA256}}", binSHA,
	).Replace(string(tpl))
	rawManifest := []byte(manifestStr)
	if err := os.WriteFile(filepath.Join(pluginDir, "manifest.json"), rawManifest, 0o600); err != nil {
		t.Fatal(err)
	}
	sigRaw, err := pluginhost.SignManifest(rawManifest, "sbx-k1", priv)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pluginDir, "manifest.sig"), sigRaw, 0o600); err != nil {
		t.Fatal(err)
	}

	host := pluginhost.New(pluginhost.Config{
		DataDir: dataDir,
		Launcher: NewLauncher(Options{
			ExtraEnv: []string{
				"FIXTURE_ID=com.plume.sbx",
				"FIXTURE_VERSION=1.0.0",
			},
		}),
		TrustPolicy: pluginhost.TrustPolicy{
			Keys: []pluginhost.TrustedKey{{
				KeyID:           "sbx-k1",
				PublicKey:       pub,
				AllowedPrefixes: []string{"com.plume."},
			}},
		},
		HostAPI: pluginapi.V1Range,
	})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = host.Close(ctx)
	})

	if _, err := host.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh 失败：%v", err)
	}
	res, err := host.Call(context.Background(), "com.plume.sbx/echo", json.RawMessage(`{"text":"hello-seatbelt"}`))
	if err != nil {
		t.Fatalf("在真实 Seatbelt 沙箱内调用外部插件 echo 失败：%v", err)
	}
	if !strings.Contains(string(res.Output), "hello-seatbelt") {
		t.Fatalf("沙箱内插件返回结果不符：%s", string(res.Output))
	}
}
