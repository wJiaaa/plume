package pluginhost

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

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
