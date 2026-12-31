// notifications.go 统一协调多窗 Toast 所有权迁移票据、桌面通知去重与暂扣补发，以及系统防休眠保活策略。
package state

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
)

// WatchToastRev 响应式订阅待展示 Toast 队列的入队与迁移修订号。
func (a *App) WatchToastRev() uint64 {
	if a == nil {
		return 0
	}
	return kit.EnsureRevSignal(&a.HostRuntime.toastRev).Get()
}

// BumpToastRev 递增待展示 Toast 队列修订号，唤醒窗口根 Toast 消费者。
func (a *App) BumpToastRev() {
	if a != nil {
		kit.BumpRevSignal(&a.HostRuntime.toastRev)
	}
}

type toastWindowOwner struct {
	mounted   bool
	unmounted bool
	closing   bool
}

func (o *toastWindowOwner) alive() bool {
	return o == nil || (!o.closing && !o.unmounted)
}

func (o *toastWindowOwner) canConsume() bool {
	return o != nil && o.mounted && !o.closing && !o.unmounted
}

type toastTicket struct {
	id        string
	gen       int
	origClose func()
	owner     *toastWindowOwner
	closed    bool
}

type toastOwnershipState struct {
	counts      map[string]int
	generations map[string]int
	main        *toastWindowOwner
	popouts     map[any]*toastWindowOwner
	pending     map[*[]ui.Toast][]*toastTicket
}

func (a *App) ensureToastOwnership() *toastOwnershipState {
	if a.toastOwners == nil {
		a.toastOwners = &toastOwnershipState{
			counts:      map[string]int{},
			generations: map[string]int{},
			main:        &toastWindowOwner{},
			popouts:     map[any]*toastWindowOwner{},
			pending:     map[*[]ui.Toast][]*toastTicket{},
		}
	}
	return a.toastOwners
}

// ToastCount 返回当前同 ID 提示的累计次数，跨窗口迁移不增加次数。
func (a *App) ToastCount(id string) int {
	if a.toastOwners == nil {
		return 0
	}
	return a.toastOwners.counts[id]
}

func (a *App) toastOwnerFor(ownerKey any) *toastWindowOwner {
	st := a.ensureToastOwnership()
	if ownerKey == nil {
		return st.main
	}
	if o, ok := st.popouts[ownerKey]; ok && o != nil {
		return o
	}
	o := &toastWindowOwner{}
	st.popouts[ownerKey] = o
	return o
}

func (a *App) syncedToastTickets(queue *[]ui.Toast) []*toastTicket {
	st := a.ensureToastOwnership()
	tickets := st.pending[queue]
	if len(tickets) != len(*queue) {
		tickets = make([]*toastTicket, len(*queue))
		st.pending[queue] = tickets
	}
	return tickets
}

func (a *App) wrapToastOnClose(tk *toastTicket) func() {
	return func() {
		if tk.closed {
			return
		}
		tk.closed = true
		if tk.id != "" && a.toastOwners.generations[tk.id] == tk.gen {
			delete(a.toastOwners.counts, tk.id)
		}
		// 过期回调到达时检查归属窗口生命周期：已关闭/卸载的窗口不再执行业务清理回调。
		if !tk.owner.alive() {
			return
		}
		if tk.origClose != nil {
			tk.origClose()
		}
	}
}

func (a *App) enqueueToastInto(queue *[]ui.Toast, owner *toastWindowOwner, t ui.Toast, existing *toastTicket) {
	if queue == nil {
		return
	}
	tickets := a.syncedToastTickets(queue)
	tk := existing
	if tk == nil {
		tk = &toastTicket{id: t.ID, origClose: t.OnClose}
		if t.ID != "" {
			a.toastOwners.counts[t.ID]++
		}
		t.OnClose = a.wrapToastOnClose(tk)
	}
	// 迁移只改变归属和代次，迟到的旧回调不能清掉当前提示的计数。
	tk.owner = owner
	if tk.id != "" {
		a.toastOwners.generations[tk.id]++
		tk.gen = a.toastOwners.generations[tk.id]
	}

	if t.ID != "" {
		for i := range *queue {
			if (*queue)[i].ID == t.ID {
				(*queue)[i] = t
				tickets[i] = tk
				a.toastOwners.pending[queue] = tickets
				a.BumpToastRev()
				return
			}
		}
	}
	*queue = append(*queue, t)
	a.toastOwners.pending[queue] = append(tickets, tk)
	a.BumpToastRev()
}

// PushToast 将提示定向推送至当前聚焦的未关闭独立子窗口，否则入队到主窗口待展示列表。
func (a *App) PushToast(t ui.Toast) {
	for _, sw := range a.SessionWindows {
		if sw != nil && !sw.Closing && sw.Win != nil && sw.Win.IsFocused() {
			a.EnqueueSessionWindowToast(sw, t)
			return
		}
	}
	if a.Host.PushPanelWindowToast != nil && a.Host.PushPanelWindowToast(t) {
		return
	}
	a.EnqueueToast(t)
}

// EnqueueToast 将提示加入主窗口待展示队列，支持按 ID 原地去重累加计数并绑定主窗生命周期。
func (a *App) EnqueueToast(t ui.Toast) {
	a.enqueueToastInto(&a.PendingToasts, a.toastOwnerFor(nil), t, nil)
}

// EnqueueSessionWindowToast 将提示入队至指定独立会话窗（已关闭时回退至主窗），同步触发信号与窗口帧唤醒。
func (a *App) EnqueueSessionWindowToast(sw *SessionPopoutWindow, t ui.Toast) {
	if sw == nil || sw.Closing {
		a.EnqueueToast(t)
		return
	}
	a.EnqueuePopoutToast(sw, &sw.PendingToasts, sw.Win, t)
}

// EnqueuePopoutToast 将提示绑定到已选定的会话窗或面板窗，入队后唤醒该窗口。
func (a *App) EnqueuePopoutToast(ownerKey any, pending *[]ui.Toast, win PopoutWindow, t ui.Toast) {
	a.enqueueToastInto(pending, a.toastOwnerFor(ownerKey), t, nil)
	if win != nil {
		win.Update(func() {})
	}
}

// DrainPopoutToasts 在独立弹出窗关闭前先标记其生命周期结束，并将尚未消费的 Toast 原子迁回主窗（保留既有同 ID 计数不重复累加）。
// 当对应弹出窗未曾挂载或已卸载时立即删除 popouts 映射项，避免永久强引用已关闭窗口；若仍挂载则留待根 ui.OnCleanup 释放。
func (a *App) DrainPopoutToasts(ownerKey any, pending *[]ui.Toast) {
	if ownerKey != nil && a.toastOwners != nil {
		if o, ok := a.toastOwners.popouts[ownerKey]; ok && o != nil {
			o.closing = true
			if !o.mounted {
				delete(a.toastOwners.popouts, ownerKey)
			}
		}
	}
	if pending == nil || len(*pending) == 0 {
		if pending != nil && a.toastOwners != nil {
			delete(a.toastOwners.pending, pending)
		}
		return
	}
	st := a.ensureToastOwnership()
	tickets := a.syncedToastTickets(pending)
	items := append([]ui.Toast(nil), (*pending)...)
	copiedTickets := append([]*toastTicket(nil), tickets...)
	*pending = (*pending)[:0]
	delete(st.pending, pending)

	mainOwner := a.toastOwnerFor(nil)
	for i, t := range items {
		a.enqueueToastInto(&a.PendingToasts, mainOwner, t, copiedTickets[i])
	}
}

// MountPendingToastConsumer 在窗口根作用域挂载待展示 Toast 消费者：仅确认当前窗口仍挂载存活时于 UI 线程消费一次。
func (a *App) MountPendingToastConsumer(c *ui.Context, ownerKey any, pending *[]ui.Toast, allow func() bool) {
	if a == nil || c == nil || pending == nil {
		return
	}
	owner := a.toastOwnerFor(ownerKey)
	if !owner.closing {
		owner.mounted = true
		owner.unmounted = false
	}
	scheduled := false
	ui.OnCleanup(func() {
		owner.mounted = false
		owner.unmounted = true
		if ownerKey != nil && owner.closing && a.toastOwners != nil && a.toastOwners.popouts[ownerKey] == owner {
			delete(a.toastOwners.popouts, ownerKey)
		}
	})
	canRun := func() bool {
		return owner.canConsume() && (allow == nil || allow()) && len(*pending) > 0
	}
	ui.Effect(func() {
		_ = a.WatchToastRev()
		allowed := allow == nil || allow()
		if scheduled || !owner.canConsume() || !allowed || len(*pending) == 0 {
			return
		}
		scheduled = true
		c.Post(func() {
			scheduled = false
			if !ui.Untrack(canRun) {
				return
			}
			items := append([]ui.Toast(nil), (*pending)...)
			*pending = (*pending)[:0]
			if a.toastOwners != nil {
				delete(a.toastOwners.pending, pending)
			}
			for _, t := range items {
				c.AddToast(t)
			}
		})
	})
}

// ResolveDesktopNotifySessionID 将系统桌面通知会话折回到未归档顶层父会话；独立插件会话或找不到有效父会话时返回 false。
func (a *App) ResolveDesktopNotifySessionID(sessionID string) (string, bool) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" || a == nil {
		return "", false
	}
	s, ok := a.FindSession(sid)
	if !ok {
		return sid, true
	}
	target := s
	if s.IsChild() {
		seen := map[string]bool{s.ID: true}
		cur := s
		for cur.IsChild() {
			pid := strings.TrimSpace(cur.ParentSessionID)
			if pid == "" || seen[pid] {
				return "", false
			}
			seen[pid] = true
			parent, found := a.FindSession(pid)
			if !found {
				return "", false
			}
			cur = parent
		}
		target = cur
	}
	if target.Archived || strings.TrimSpace(target.Owner) != "" {
		return "", false
	}
	return target.ID, true
}

// MarkPendingDoneNotify 标记指定会话的完成桌面通知正等待活跃后台任务全部结束。
func (a *App) MarkPendingDoneNotify(sessionID string) {
	if a == nil || sessionID == "" {
		return
	}
	if a.HostRuntime.pendingDoneNotify == nil {
		a.HostRuntime.pendingDoneNotify = map[string]bool{}
	}
	a.HostRuntime.pendingDoneNotify[sessionID] = true
}

// ClearPendingDoneNotify 清理指定会话的待补发完成通知标记（新回合启动或已即时通知时调用）。
func (a *App) ClearPendingDoneNotify(sessionID string) {
	if a == nil || sessionID == "" || a.HostRuntime.pendingDoneNotify == nil {
		return
	}
	delete(a.HostRuntime.pendingDoneNotify, sessionID)
}

// AlertSoundKind 标识后台轻提示音的触发场景。
type AlertSoundKind uint8

const (
	// AlertSoundDone 表示对话轮次完成或出错收束时的轻提示音。
	AlertSoundDone AlertSoundKind = iota
	// AlertSoundApproval 表示会话等待审批、提问或计划确认时的轻提示音。
	AlertSoundApproval
	// AlertSoundPreview 表示在设置页开启开关时的单次试听轻提示音。
	AlertSoundPreview
)

// PlayAlertSound 触发指定场景的轻量提示音：后台场景仅在用户开启提示音开关时委托宿主播放（失焦门控由桌面桥接统一执行）。
func (a *App) PlayAlertSound(kind AlertSoundKind) bool {
	if a == nil || a.Host.PlayAlertSound == nil {
		return false
	}
	if kind != AlertSoundPreview && !a.Prefs.NotificationSoundEnabled() {
		return false
	}
	a.Host.PlayAlertSound(kind)
	return true
}

// TryFlushPendingDoneNotify 在活跃后台任务全部收束且无待唤醒跟进轮时，补发此前暂扣的完成桌面通知与后台轻提示音。
func (a *App) TryFlushPendingDoneNotify(sessionID, title, body string) bool {
	if a == nil || sessionID == "" || !a.HostRuntime.pendingDoneNotify[sessionID] {
		return false
	}
	if a.RT != nil && a.RT.Ext != nil && a.RT.Ext.BgJobs != nil && a.RT.Ext.BgJobs.PendingCount(sessionID) > 0 {
		return false
	}
	if v := a.Views[sessionID]; v != nil && v.Cancel != nil {
		delete(a.HostRuntime.pendingDoneNotify, sessionID)
		return false
	}
	if a.RT != nil && a.RT.Agent != nil && a.RT.Agent.DeliveryBus().PendingBackgroundNoticeCount(sessionID) > 0 {
		return false
	}
	delete(a.HostRuntime.pendingDoneNotify, sessionID)
	targetID, ok := a.ResolveDesktopNotifySessionID(sessionID)
	if !ok {
		return false
	}
	notified := false
	if a.Prefs.NotificationsEnabled() && a.Host.NotifyDesktop != nil {
		a.Host.NotifyDesktop(targetID, title, body)
		notified = true
	}
	if a.PlayAlertSound(AlertSoundDone) {
		notified = true
	}
	return notified
}

// NotifyApprovalDesktop 按单次调用/请求标识去重发送桌面审批或人工请求通知，并同步触发后台轻提示音。
func (a *App) NotifyApprovalDesktop(sessionID, dedupKey, title, body string) {
	if a == nil || (a.Host.NotifyDesktop == nil && a.Host.PlayAlertSound == nil) {
		return
	}
	wantDesktop := a.Prefs.NotificationsEnabled() && a.Host.NotifyDesktop != nil
	wantSound := a.Prefs.NotificationSoundEnabled() && a.Host.PlayAlertSound != nil
	// 因为桌面通知与提示音均关闭时不产生任何实际提醒，所以必须先于去重表写入短路返回，
	// 避免提前污染 notifiedApprovalKeys 导致用户随后开启开关时误吞同一审批提醒。
	if !wantDesktop && !wantSound {
		return
	}
	targetID, ok := a.ResolveDesktopNotifySessionID(sessionID)
	if !ok {
		return
	}
	key := strings.TrimSpace(dedupKey)
	if key != "" {
		scopedKey := targetID + "\x00" + key
		if a.HostRuntime.notifiedApprovalKeys == nil {
			a.HostRuntime.notifiedApprovalKeys = map[string]bool{}
		}
		if a.HostRuntime.notifiedApprovalKeys[scopedKey] {
			return
		}
		if len(a.HostRuntime.notifiedApprovalOrder) >= 256 {
			for _, old := range a.HostRuntime.notifiedApprovalOrder[:64] {
				delete(a.HostRuntime.notifiedApprovalKeys, old)
			}
			a.HostRuntime.notifiedApprovalOrder = append([]string(nil), a.HostRuntime.notifiedApprovalOrder[64:]...)
		}
		a.HostRuntime.notifiedApprovalKeys[scopedKey] = true
		a.HostRuntime.notifiedApprovalOrder = append(a.HostRuntime.notifiedApprovalOrder, scopedKey)
	}
	if wantDesktop {
		a.Host.NotifyDesktop(targetID, title, body)
	}
	if wantSound {
		a.PlayAlertSound(AlertSoundApproval)
	}
}

// NeedsKeepAwake 返回当前是否存在正在执行的对话轮次、运行中的独立后台任务或托管项目脚本。
func (a *App) NeedsKeepAwake() bool {
	if a == nil {
		return false
	}
	if a.AnyRunning() {
		return true
	}
	if a.RT != nil && a.RT.Ext != nil && a.RT.Ext.BgJobs != nil && a.RT.Ext.BgJobs.HasAnyRunning() {
		return true
	}
	return len(a.AgentRuntime.RunningScripts) > 0
}

// HasActiveUpdateTasks 返回是否存在正在运行的 AI 对话、独立后台任务、托管脚本或活跃终端会话，
// 用于在「重启后更新」二次确认弹窗中决定是否提示用户重启将中断进行中的任务。
func (a *App) HasActiveUpdateTasks() bool {
	if a == nil {
		return false
	}
	if a.NeedsKeepAwake() {
		return true
	}
	return a.Host.HasActiveTerminals != nil && a.Host.HasActiveTerminals()
}

// SyncKeepAwake 根据防休眠策略档位与运行态（含主对话与活跃后台任务）同步系统保活锁。
func (a *App) SyncKeepAwake() {
	want := a.Prefs.KeepAwakeEnabled() && a.NeedsKeepAwake()
	wantDisplay := want && a.Prefs.KeepAwakeDisplayEnabled()
	if want == a.HostRuntime.keepAwakeActive && wantDisplay == a.HostRuntime.keepAwakeDisplayActive {
		return
	}
	a.HostRuntime.keepAwakeActive = want
	a.HostRuntime.keepAwakeDisplayActive = wantDisplay
	if a.Host.SetKeepAwake != nil {
		a.Host.SetKeepAwake(want, wantDisplay)
	}
}
