// coordinator.go 在主线程统一协调会话状态卡片的启停恢复、回合事件、已读/归档/删除与审批等待集合差分。
package sessioncards

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
)

// Coordinator 封装主线程会话状态卡片协调器：内嵌 *Tracker 并私有持有待审批会话集合，
// 通过窄回调解耦设置开关、窗口可见性与时间戳读取，严禁导入 turnhost/desktop/settings。
type Coordinator struct {
	*Tracker
	app       *state.App
	isEnabled func() bool
	isVisible func(string) bool
	waiting   map[string]struct{}
}

// NewCoordinator 构造零锁会话状态卡片协调器（全部状态仅在 UI 主线程读写）。
func NewCoordinator(app *state.App, isEnabled func() bool, isVisible func(string) bool) *Coordinator {
	return &Coordinator{
		Tracker:   &Tracker{},
		app:       app,
		isEnabled: isEnabled,
		isVisible: isVisible,
	}
}

// Enabled 以非追踪方式报告会话状态卡片当前是否启用。
func (c *Coordinator) Enabled() bool {
	if c == nil || c.Tracker == nil || c.isEnabled == nil {
		return false
	}
	return ui.Untrack(c.isEnabled)
}

// Enable 在模块启用时扫描运行中视图与待审批请求恢复卡片状态；turnStart 可为 nil（回落至 now）。
func (c *Coordinator) Enable(turnStart func(v *state.SessionView, fallback time.Time) time.Time) {
	if c == nil || c.Tracker == nil || c.app == nil || !c.Enabled() {
		return
	}
	now := time.Now()
	for sid, v := range c.app.Views {
		sid = strings.TrimSpace(sid)
		if sid == "" || v == nil || v.Disposed || v.Cancel == nil {
			continue
		}
		if cur := ui.Untrack(func() Decoration {
			return c.DecorationFor(sid, false, false)
		}); cur.Status == Running || cur.Status == WaitingApproval {
			continue
		}
		start := now
		if turnStart != nil {
			start = turnStart(v, now)
		}
		c.OnTurnStarted(sid, start)
		if sum, ok := c.app.FindSession(sid); ok && sum.Archived {
			c.OnArchived(sid, true)
		}
	}
	c.SyncApprovals()
}

// Disable 在热停用时清空待审批等待集合与全部回合卡片状态。
func (c *Coordinator) Disable() {
	if c == nil {
		return
	}
	c.waiting = nil
	if c.Tracker != nil {
		c.OnDisabled()
	}
}

// RecordTurnStarted 记录新回合开始并清除该会话旧的审批等待标记。
func (c *Coordinator) RecordTurnStarted(sessionID string, start time.Time) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" || !c.Enabled() {
		return
	}
	delete(c.waiting, sid)
	c.OnTurnStarted(sid, start)
}

// RecordTurnFinished 记录回合结束；成功结束且会话当前可见时同步标记为已读。
func (c *Coordinator) RecordTurnFinished(sessionID string, completed bool, at time.Time) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return
	}
	delete(c.waiting, sid)
	if !c.Enabled() {
		return
	}
	c.OnTurnFinished(sid, completed, at)
	// 因为正在查看的会话完成时应立即可见已读语义，所以同步调用 OnViewed 转为 DoneViewed。
	if completed && c.isVisible != nil && c.isVisible(sid) {
		c.OnViewed(sid)
	}
}

// RecordViewed 将未读完成态会话标记为已查看。
func (c *Coordinator) RecordViewed(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" || !c.Enabled() {
		return
	}
	c.OnViewed(sid)
}

// RecordArchived 同步会话归档状态，避免归档期间继续展示状态卡片。
func (c *Coordinator) RecordArchived(sessionID string, archived bool) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" || c.Tracker == nil {
		return
	}
	c.OnArchived(sid, archived)
}

// RecordRemoved 在会话删除时同时清理待审批集合与卡片记录。
func (c *Coordinator) RecordRemoved(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return
	}
	delete(c.waiting, sid)
	if c.Tracker != nil {
		c.OnRemoved(sid)
	}
}

// SyncApprovals 按当前主线程待审批切片与上一次 waiting 集合做差分并更新冻结计时态。
func (c *Coordinator) SyncApprovals() {
	if c == nil || c.Tracker == nil || c.app == nil {
		return
	}
	if !c.Enabled() {
		c.waiting = nil
		return
	}
	now := time.Now()
	approvals := c.app.AgentRuntime.Approvals()
	curWaiting := make(map[string]struct{}, len(approvals))
	for _, pa := range approvals {
		if pa == nil || pa.Answering {
			continue
		}
		if sid := strings.TrimSpace(pa.Req.SessionID); sid != "" {
			curWaiting[sid] = struct{}{}
		}
	}
	for sid := range c.waiting {
		if _, still := curWaiting[sid]; !still {
			c.OnApprovalChanged(sid, false, now)
		}
	}
	for sid := range curWaiting {
		if _, had := c.waiting[sid]; !had {
			c.OnApprovalChanged(sid, true, now)
		}
	}
	if len(curWaiting) == 0 {
		c.waiting = nil
		return
	}
	c.waiting = curWaiting
}
