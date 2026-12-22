// tsx_cli_test.go 验证主进程无头开发者参数（--emit-tsx-types）与生产态限频脱敏 TSX console 日志回调。
package shell

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTryRunUtilityCLIEmitTSXTypes(t *testing.T) {
	if handled, code := tryRunUtilityCLI(nil, nil, nil); handled || code != 0 {
		t.Fatalf("empty args must not be intercepted: handled=%v code=%d", handled, code)
	}
	if handled, code := tryRunUtilityCLI([]string{"--unrelated"}, nil, nil); handled || code != 0 {
		t.Fatalf("unrelated args must not be intercepted: handled=%v code=%d", handled, code)
	}

	outPath := filepath.Join(t.TempDir(), "types", "plume-tsx.d.ts")
	var stdout, stderr bytes.Buffer
	handled, code := tryRunUtilityCLI([]string{"--emit-tsx-types", outPath}, &stdout, &stderr)
	if !handled || code != 0 {
		t.Fatalf("expected --emit-tsx-types file success, handled=%v code=%d stderr=%s", handled, code, stderr.String())
	}
	raw, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read generated dts: %v", err)
	}
	content := string(raw)
	for _, needle := range []string{"namespace PlumeHost", "PlumeIcon", "PlumeEmptyState", "ThemeTokens", "resolveRequest", "openExternal"} {
		if !strings.Contains(content, needle) {
			t.Fatalf("generated dts file missing %q", needle)
		}
	}

	stdout.Reset()
	stderr.Reset()
	handled, code = tryRunUtilityCLI([]string{"--emit-tsx-types=-"}, &stdout, &stderr)
	if !handled || code != 0 || !strings.Contains(stdout.String(), "namespace PlumeHost") {
		t.Fatalf("expected --emit-tsx-types=- stdout output, handled=%v code=%d stderr=%s", handled, code, stderr.String())
	}
}

func TestNewTSXConsoleLoggerFiltersRedactsAndRateLimits(t *testing.T) {
	var buf bytes.Buffer
	origOut := log.Writer()
	origFlags := log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	defer func() {
		log.SetOutput(origOut)
		log.SetFlags(origFlags)
	}()

	logger := newTSXConsoleLogger()
	logger("com.acme.demo", "log", "noisy info ignored")
	logger("com.acme.demo", "debug", "noisy debug ignored")
	if buf.Len() != 0 {
		t.Fatalf("log/debug levels must be suppressed in production logger, got %q", buf.String())
	}

	logger("com.acme.demo", "warn", "Authorization: Bearer secret-token-1234567890")
	if strings.Contains(buf.String(), "secret-token-1234567890") || !strings.Contains(buf.String(), "[secret]") {
		t.Fatalf("expected secret redaction in console warn, got %q", buf.String())
	}

	for i := 0; i < 30; i++ {
		logger("com.acme.demo", "error", "repeated boom")
	}
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 20 {
		t.Fatalf("expected rate limit cap of 20 log lines per window, got %d", len(lines))
	}
	if !strings.Contains(lines[len(lines)-1], "(rate-limited)") {
		t.Fatalf("expected final capped line to note rate limit, got %q", lines[len(lines)-1])
	}
}
