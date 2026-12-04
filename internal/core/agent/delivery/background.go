// background.go 实现后台任务通知的 400ms 聚合窗口与防伪造安全边界头（DeliveredHeader）。
package delivery

import (
	"strings"
	"sync"
	"time"
)

const (
	// BackgroundCoalesceWindow 连续后台通知合并窗口，避免多个子任务同时结束触发连环模型请求。
	BackgroundCoalesceWindow = 400 * time.Millisecond
	// DeliveredHeader 标识后台自动投递通知的安全边界头，防止模型误判为用户手动输入。
	DeliveredHeader = "[Background delivery — automated notification from a finished background task or subagent, not a direct user message.]"
)

// BackgroundNotice 描述单条待聚合的后台完成通知。
type BackgroundNotice struct {
	SessionID string
	ChildID   string
	Summary   string
}

// BackgroundCoalescer 按会话聚合短时间内连续抵达的后台通知，窗口到期后一次性回调汇总正文。
type BackgroundCoalescer struct {
	window  time.Duration
	onFlush func(sessionID string, body string, childIDs []string)

	mu      sync.Mutex
	closed  bool
	pending map[string]*coalesceBucket
}

type coalesceBucket struct {
	notices []BackgroundNotice
	timer   *time.Timer
}

// NewBackgroundCoalescer 创建后台通知聚合器；window<=0 时默认使用 400ms。
func NewBackgroundCoalescer(window time.Duration, onFlush func(sessionID string, body string, childIDs []string)) *BackgroundCoalescer {
	if window <= 0 {
		window = BackgroundCoalesceWindow
	}
	return &BackgroundCoalescer{
		window:  window,
		onFlush: onFlush,
		pending: map[string]*coalesceBucket{},
	}
}

// Push 投递一条后台完成通知；若窗口内已有待发通知则并入同一批次并保持首次定时器。
func (c *BackgroundCoalescer) Push(n BackgroundNotice) {
	if strings.TrimSpace(n.SessionID) == "" || strings.TrimSpace(n.Summary) == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	b := c.pending[n.SessionID]
	if b == nil {
		b = &coalesceBucket{}
		c.pending[n.SessionID] = b
		sid := n.SessionID
		b.timer = time.AfterFunc(c.window, func() { c.flush(sid) })
	}
	b.notices = append(b.notices, n)
}

func (c *BackgroundCoalescer) flush(sessionID string) {
	c.mu.Lock()
	b := c.pending[sessionID]
	delete(c.pending, sessionID)
	closed := c.closed
	onFlush := c.onFlush
	c.mu.Unlock()
	if closed || b == nil || len(b.notices) == 0 || onFlush == nil {
		return
	}
	var lines []string
	var childIDs []string
	lines = append(lines, DeliveredHeader)
	for _, n := range b.notices {
		lines = append(lines, "- "+strings.TrimSpace(n.Summary))
		if n.ChildID != "" {
			childIDs = append(childIDs, n.ChildID)
		}
	}
	onFlush(sessionID, strings.Join(lines, "\n"), childIDs)
}

// Close 停止所有待触发定时器并阻止后续投递，防止进程退出或测试结束时 goroutine 泄漏。
func (c *BackgroundCoalescer) Close() {
	c.mu.Lock()
	c.closed = true
	for sid, b := range c.pending {
		if b.timer != nil {
			b.timer.Stop()
		}
		delete(c.pending, sid)
	}
	c.mu.Unlock()
}
