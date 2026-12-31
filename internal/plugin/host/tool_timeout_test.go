// tool_timeout_test.go 验证工具超时后只结束不响应取消的插件进程，响应了的留着继续用。
package pluginhost

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

type echoOutput struct {
	Text string `json:"text"`
	PID  int    `json:"pid"`
}

func newTimeoutTestHost(t *testing.T, grace time.Duration) *Host {
	t.Helper()
	binBytes, binSHA, tpl := buildExternalFixture(t)
	pub, priv := generateTestKeypair(t)
	dataDir := t.TempDir()
	stagingDir := dataDir + "/.plugin-staging"
	installTestPlugin(t, dataDir+"/plugins", binBytes, binSHA, tpl, fixtureInstallOpts{ID: "fixture.slow", KeyID: "k1", PrivateKey: priv})
	launcher := newTestControlledLauncher(stagingDir, binSHA)
	h := New(Config{
		DataDir: dataDir, StagingDir: stagingDir, Launcher: launcher, CancelGrace: grace, CircuitThreshold: 3,
		TrustPolicy: TrustPolicy{Keys: []TrustedKey{{KeyID: "k1", PublicKey: pub, AllowedPrefixes: []string{"fixture."}}}},
	})
	t.Cleanup(func() {
		_ = h.Close(context.Background())
		launcher.assertZeroResidualProcesses(t)
	})
	if _, err := h.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	return h
}

func callEcho(t *testing.T, h *Host, input string) echoOutput {
	t.Helper()
	res, err := h.Call(context.Background(), "fixture.slow/echo", json.RawMessage(input))
	if err != nil {
		t.Fatalf("echo %s 失败：%v", input, err)
	}
	var out echoOutput
	if err := json.Unmarshal(res.Output, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func callUntilDeadline(t *testing.T, h *Host, tool string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	_, err := h.Call(ctx, "fixture.slow/"+tool, json.RawMessage(`{}`))
	var perr *pluginapi.Error
	if !errors.As(err, &perr) || perr.Code != pluginapi.CodeDeadlineExceeded {
		t.Fatalf("%s 应超时，got %v", tool, err)
	}
}

func TestToolTimeoutKeepsProcessThatAnswersCancel(t *testing.T) {
	const grace = 200 * time.Millisecond
	h := newTimeoutTestHost(t, grace)
	pid := callEcho(t, h, `{"text":"boot"}`).PID

	// 超时的同时还有别的调用在跑，它要能正常做完；这次调用故意跨过整个宽限期。
	other := make(chan error, 1)
	go func() {
		_, err := h.Call(context.Background(), "fixture.slow/echo", json.RawMessage(`{"text":"other","delay_ms":700}`))
		other <- err
	}()
	callUntilDeadline(t, h, "wait_cancel")
	if err := <-other; err != nil {
		t.Fatalf("同一个插件里别的调用不应受影响：%v", err)
	}
	if got := callEcho(t, h, `{"text":"after"}`); got.PID != pid {
		t.Fatalf("插件响应了取消，进程应留着：原来 %d，现在 %d", pid, got.PID)
	}

	// 进程虽然留着，超时照样计入熔断。
	callUntilDeadline(t, h, "wait_cancel")
	callUntilDeadline(t, h, "wait_cancel")
	_, err := h.Call(context.Background(), "fixture.slow/echo", json.RawMessage(`{"text":"blocked"}`))
	var perr *pluginapi.Error
	if !errors.As(err, &perr) || perr.Code != pluginapi.CodeCircuitOpen {
		t.Fatalf("连续三次超时应熔断，got %v", err)
	}
}

func TestToolTimeoutEndsProcessThatIgnoresCancel(t *testing.T) {
	h := newTimeoutTestHost(t, 100*time.Millisecond)
	pid := callEcho(t, h, `{"text":"boot"}`).PID
	callUntilDeadline(t, h, "hang")
	waitUntil(t, 5*time.Second, func() bool {
		_, alive := h.RunningPID("fixture.slow")
		return !alive
	}, "不响应取消的进程被结束")
	if got := callEcho(t, h, `{"text":"again"}`); got.PID == pid {
		t.Fatalf("应换了新进程，还是 %d", pid)
	}
}

func TestDefaultCancelGraceGivesPluginsTwoSeconds(t *testing.T) {
	h := New(Config{DataDir: t.TempDir()})
	t.Cleanup(func() { _ = h.Close(context.Background()) })
	if h.cfg.CancelGrace != 2*time.Second {
		t.Fatalf("超时后应给插件 2 秒收尾，got %s", h.cfg.CancelGrace)
	}
}
