// plugin_tsx_terminal_test.go 验证 trimTerminalTailLines 行数裁剪与脱敏行为。
package shell

import (
	"strings"
	"testing"

	"plume/internal/infra/redact"
)

func TestTrimTerminalTailLinesAndRedact(t *testing.T) {
	raw := "line1\r\nline2\r\nOPENAI_API_KEY=sk-1234567890abcdefghijklmnop\r\n\r\n"
	tail := redact.Text(trimTerminalTailLines(raw, 2))
	if strings.Contains(tail, "sk-1234567890") {
		t.Fatalf("expected secret redacted from terminal tail, got %q", tail)
	}
	if strings.Contains(tail, "line1") {
		t.Fatalf("expected line1 trimmed, got %q", tail)
	}
	if !strings.Contains(tail, "line2") {
		t.Fatalf("expected line2 preserved, got %q", tail)
	}
}
