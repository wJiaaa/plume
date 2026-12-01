package chat

import (
	"testing"
	"time"
)

func TestRunningHelpersAndRateWindow(t *testing.T) {
	if got := formatElapsed(65 * time.Second); got != "1m 05s" {
		t.Fatalf("formatElapsed(65s) = %q", got)
	}
	if got := formatTokens(12340); got != "12.3k" {
		t.Fatalf("formatTokens(12340) = %q", got)
	}
	if got := runningPhrase(false, 0); got != "Thinking…" {
		t.Fatalf("runningPhrase(thinking) = %q", got)
	}
	if got := runningPhrase(true, 0); got != "Writing…" {
		t.Fatalf("runningPhrase(writing) = %q", got)
	}
	if txt, warn := runningStageStatus(true, 15*time.Second); txt != "静候回音" || !warn {
		t.Fatalf("静候回音判定异常：txt=%q warn=%v", txt, warn)
	}
	if txt, warn := runningStageStatus(false, 4*time.Second); txt != "静候下文 4 秒" || warn {
		t.Fatalf("断流 4s 判定异常：txt=%q warn=%v", txt, warn)
	}

	t0 := time.Date(2026, 12, 1, 12, 0, 0, 0, time.Local)
	var samples []rateSample
	samples = pushRateSample(samples, t0, 10)
	samples = pushRateSample(samples, t0.Add(1500*time.Millisecond), 115)
	if !rateTrustworthy(samples) {
		t.Fatal("1.5s 持续增长后速率应可信")
	}
	if r := rateFrom(samples); r <= 19 || r >= 21 {
		t.Fatalf("期望速率约 20 tok/s，实际 %.2f", r)
	}
}
