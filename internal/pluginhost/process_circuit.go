// 外部插件滑动窗口熔断器与半开探针状态机。
package pluginhost

import (
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

// circuitBreaker 跟踪单插件 30s 滑动窗口内基础设施失败次数，满 3 次开路 30s，到期后允许一次半开探针。
type circuitBreaker struct {
	window       time.Duration
	openDuration time.Duration
	threshold    int

	failures     []time.Time
	recordedToks map[string]struct{}
	openUntil    time.Time
	halfOpen     bool
	probeActive  bool
}

func newCircuitBreaker(window, openDur time.Duration, threshold int) circuitBreaker {
	return circuitBreaker{
		window:       window,
		openDuration: openDur,
		threshold:    threshold,
		recordedToks: make(map[string]struct{}),
	}
}

func (cb *circuitBreaker) isOpen(now time.Time) (bool, int) {
	if !cb.openUntil.IsZero() && now.Before(cb.openUntil) {
		rem := cb.openUntil.Sub(now)
		ms := int((rem + time.Millisecond - 1) / time.Millisecond)
		if ms < 1 {
			ms = 1
		}
		return true, ms
	}
	return false, 0
}

// tryAcquireProbe 检查是否允许本次显式调用通过熔断器；若刚到半开窗口则标记探针占位。
func (cb *circuitBreaker) tryAcquireProbe(now time.Time) (isProbe bool, err *pluginapi.Error) {
	if open, retryMs := cb.isOpen(now); open {
		return false, pluginapi.NewRetryableError(pluginapi.CodeCircuitOpen, "plugin circuit breaker is open", retryMs)
	}
	if !cb.openUntil.IsZero() {
		if cb.probeActive {
			return false, pluginapi.NewError(pluginapi.CodeBusy, "plugin half-open probe in progress")
		}
		cb.halfOpen = true
		cb.probeActive = true
		return true, nil
	}
	return false, nil
}

func (cb *circuitBreaker) recordSuccess(wasProbe bool) {
	if wasProbe {
		cb.probeActive = false
		cb.halfOpen = false
		cb.openUntil = time.Time{}
		cb.failures = nil
		cb.recordedToks = make(map[string]struct{})
	}
}

func (cb *circuitBreaker) releaseProbeNeutral(wasProbe bool) {
	if wasProbe {
		cb.probeActive = false
	}
}

// recordInfraFailure 计入一次基础设施失败（同 failureToken 仅计一次），达阈值或半开探针失败则开路 30s。
func (cb *circuitBreaker) recordInfraFailure(now time.Time, token string, wasProbe bool) (opened bool) {
	if token != "" {
		if _, dup := cb.recordedToks[token]; dup {
			if wasProbe {
				cb.probeActive = false
			}
			return false
		}
		if len(cb.recordedToks) > 64 {
			cb.recordedToks = make(map[string]struct{})
		}
		cb.recordedToks[token] = struct{}{}
	}
	if wasProbe || cb.halfOpen {
		cb.probeActive = false
		cb.halfOpen = false
		cb.openUntil = now.Add(cb.openDuration)
		return true
	}
	cutoff := now.Add(-cb.window)
	kept := cb.failures[:0]
	for _, ts := range cb.failures {
		if !ts.Before(cutoff) {
			kept = append(kept, ts)
		}
	}
	kept = append(kept, now)
	cb.failures = kept
	if len(cb.failures) >= cb.threshold {
		cb.openUntil = now.Add(cb.openDuration)
		return true
	}
	return false
}
