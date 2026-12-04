// reconnect.go 实现 MCP 断线处理、指数退避重连（0.5s→30s 最多 8 次）、30s 稳定清零、
// 15s 重连宽限保留工具清单以及调用侧就绪等待唤醒逻辑。
package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"plume/internal/core/agent/runtime/mcp/oauth"
	"plume/internal/core/agent/runtime/mcp/transport"
)

func (m *Manager) handleUnexpectedClose(sl *slot, gen uint64, isShared bool, closeErr error) {
	m.mu.RLock()
	closed := m.closed
	m.mu.RUnlock()
	if closed {
		return
	}

	sl.mu.Lock()
	if sl.detached || sl.generation != gen || sl.state != StateConnected {
		sl.mu.Unlock()
		return
	}
	sl.client = nil
	sl.danglingCalls = make(map[*activeCall]struct{})
	// 连接稳定运行达到 StableWindow（默认 30s）后，重试计数器清零。
	if !sl.connectedAt.IsZero() && m.clock.Now().Sub(sl.connectedAt) >= m.policy.StableWindow {
		sl.attempt = 0
	}
	errMsg := "The server closed the connection."
	if closeErr != nil {
		errMsg = sanitizeTextWithSecrets(sl.secrets, closeErr.Error())
	}
	needRebuild := m.scheduleRetryLocked(sl, isShared, errMsg, true)
	sl.mu.Unlock()
	if needRebuild {
		m.goBackground(m.rebuildTools)
	}
}

func (m *Manager) handleConnectFailure(sl *slot, gen uint64, isShared bool, err error) {
	m.mu.RLock()
	closed := m.closed
	m.mu.RUnlock()
	if closed {
		return
	}

	var needsLogin *oauth.NeedsLoginError
	isUnauthorized := errors.As(err, &needsLogin) || errors.Is(err, transport.ErrUnauthorized)

	sl.mu.Lock()
	if sl.detached || sl.generation != gen {
		sl.mu.Unlock()
		return
	}
	sl.client = nil
	sanitizedErr := sanitizeTextWithSecrets(sl.secrets, err.Error())
	if isUnauthorized {
		sl.cancelTimersLocked()
		sl.attempt = 0
		sl.toolsPreserved = false
		sl.errMsg = sanitizedErr
		if needsLogin != nil {
			sl.loginReason = needsLogin.Reason
		} else {
			sl.loginReason = oauth.ReasonExpired
		}
		sl.setStateLocked(StateNeedsLogin)
		sl.mu.Unlock()
		if isShared {
			m.rebuildTools()
		}
		return
	}
	if sl.attempt > 0 {
		needRebuild := m.scheduleRetryLocked(sl, isShared, sanitizedErr, false)
		sl.mu.Unlock()
		if needRebuild {
			m.goBackground(m.rebuildTools)
		}
		return
	}
	sl.cancelTimersLocked()
	sl.toolsPreserved = false
	sl.errMsg = sanitizedErr
	sl.setStateLocked(StateFailed)
	sl.mu.Unlock()
	if isShared {
		m.rebuildTools()
	}
}

// scheduleRetryLocked 须在持有 sl.mu 时调用；返回值指示调用方在释放 sl.mu 后是否需要触发 rebuildTools，
// 严禁在持有 sl.mu 期间调用 m.goBackground（避免 sl.mu -> m.mu 逆向锁序）。
func (m *Manager) scheduleRetryLocked(sl *slot, isShared bool, errMsg string, startGrace bool) bool {
	if sl.detached {
		return false
	}
	sl.attempt++
	sl.errMsg = sanitizeTextWithSecrets(sl.secrets, errMsg)
	if sl.attempt > m.policy.MaxAttempts {
		sl.cancelTimersLocked()
		sl.attempt = 0
		sl.toolsPreserved = false
		sl.setStateLocked(StateFailed)
		return isShared
	}

	sl.setStateLocked(StateReconnecting)
	sl.generation++
	gen := sl.generation

	// 首次断线进入重连时启动 15s 工具清单保留宽限期；到期经 goBackground 纳入 bgWG 撤下旧工具表。
	if startGrace && len(sl.tools) > 0 {
		sl.toolsPreserved = true
		if sl.graceTimer != nil {
			sl.graceTimer.Stop()
		}
		sl.graceTimer = m.clock.AfterFunc(m.policy.ToolsGracePeriod, func() {
			m.goBackground(func() {
				sl.mu.Lock()
				expired := !sl.detached && sl.state == StateReconnecting && sl.toolsPreserved
				if expired {
					sl.toolsPreserved = false
				}
				sl.mu.Unlock()
				if expired && isShared {
					m.rebuildTools()
				}
			})
		})
	}

	delay := m.backoffDelay(sl.attempt)
	if sl.retryTimer != nil {
		sl.retryTimer.Stop()
	}
	sl.retryTimer = m.clock.AfterFunc(delay, func() {
		m.goBackground(func() {
			m.mu.RLock()
			c := m.closed
			m.mu.RUnlock()
			if c {
				return
			}
			sl.mu.Lock()
			match := !sl.detached && sl.generation == gen
			sl.mu.Unlock()
			if match {
				m.startSlot(sl)
			}
		})
	})
	return false
}

func (m *Manager) backoffDelay(attempt int) time.Duration {
	if attempt <= 1 {
		return m.policy.Base
	}
	d := m.policy.Base
	for i := 1; i < attempt; i++ {
		if d >= m.policy.Max/2 {
			return m.policy.Max
		}
		d *= 2
	}
	if d > m.policy.Max {
		return m.policy.Max
	}
	return d
}

func (m *Manager) waitSlotReady(ctx context.Context, sl *slot, overrideTimeout time.Duration) error {
	if ctx == nil {
		ctx = context.Background()
	}
	sl.mu.Lock()
	initialState := sl.state
	sl.mu.Unlock()

	if initialState != StateConnecting && initialState != StateReconnecting {
		return nil
	}
	waitLimit := overrideTimeout
	if waitLimit <= 0 {
		if initialState == StateConnecting {
			waitLimit = m.connectTimeout
		} else {
			waitLimit = m.policy.WaitTimeout
		}
	}
	deadline := m.clock.Now().Add(waitLimit)
	timeoutCh := make(chan struct{})
	tm := m.clock.AfterFunc(waitLimit, func() { close(timeoutCh) })
	defer tm.Stop()

	for {
		sl.mu.Lock()
		st := sl.state
		ch := sl.stateCh
		sl.mu.Unlock()
		if st != StateConnecting && st != StateReconnecting {
			return nil
		}
		if !m.clock.Now().Before(deadline) {
			return nil
		}
		select {
		case <-ch:
		case <-timeoutCh:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func sanitizeSlotText(sl *slot, msg string) string {
	var secrets []string
	if sl != nil {
		sl.mu.Lock()
		secrets = append([]string(nil), sl.secrets...)
		sl.mu.Unlock()
	}
	return sanitizeTextWithSecrets(secrets, msg)
}

func sanitizeTextWithSecrets(secrets []string, msg string) string {
	return transport.SanitizeText(msg, secrets)
}

func explainSlotStderr(sl *slot) string {
	sl.mu.Lock()
	defer sl.mu.Unlock()
	if sl.state == StateConnected || len(sl.stderr) == 0 {
		return ""
	}
	tail := sl.stderr
	if len(tail) > 5 {
		tail = tail[len(tail)-5:]
	}
	return "\n\nThe server's last stderr output:\n" + strings.Join(tail, "\n")
}

func formatApprovalArgs(args map[string]any) string {
	raw, err := json.MarshalIndent(args, "", "  ")
	if err != nil {
		return "{}"
	}
	return truncateUTF8Bytes(string(raw), 2000)
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	cut := 0
	for i := range s {
		if i > maxBytes {
			break
		}
		cut = i
	}
	if cut == 0 {
		// 单个多字节字符即超过 maxBytes 时退回空串，保持结果合法 UTF-8 且不越界。
		if _, size := utf8.DecodeRuneInString(s); size > maxBytes {
			return ""
		}
	}
	return s[:cut]
}
