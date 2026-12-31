// mount_backoff.go 管理原生轻槽位与隔离 HTML 视图的按代际挂载去重、失败指数退避冷却、
// 按 MountSeq 水位隔离卸载与面板关闭前身份复核，防止限流或启动失败触发零退避重试风暴。
package htmlhost

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/wJiaaa/plume/pkg/pluginapi"
)

const (
	mountBackoffBase     = 2 * time.Second
	mountBackoffMax      = 30 * time.Second
	mountBackoffMaxShift = 4
)

type nativeSlotMount struct {
	genKey       string
	instanceGen  string
	mountSeq     uint64
	pending      bool
	graceExpired bool
}

type mountRetryState struct {
	pluginID  string
	genKey    string
	failures  int
	nextRetry time.Time
}

func mountBackoffDelay(failures int) time.Duration {
	if failures <= 1 {
		return mountBackoffBase
	}
	shift := min(failures-1, mountBackoffMaxShift)
	delay := mountBackoffBase << shift
	if delay > mountBackoffMax || delay <= 0 {
		return mountBackoffMax
	}
	return delay
}

func (m *Manager) canAttemptMountLocked(surfaceID, genKey string, now time.Time) bool {
	if m == nil || m.st == nil || len(m.st.mountBackoffs) == 0 {
		return true
	}
	rec, ok := m.st.mountBackoffs[surfaceID]
	if !ok || rec.genKey != genKey {
		return true
	}
	return !now.Before(rec.nextRetry)
}

func (m *Manager) recordMountFailureLocked(pluginID, surfaceID, genKey string, now time.Time, immediateBackoff bool) {
	if m == nil || m.st == nil || surfaceID == "" {
		return
	}
	if m.st.mountBackoffs == nil {
		m.st.mountBackoffs = map[string]mountRetryState{}
	}
	prev := m.st.mountBackoffs[surfaceID]
	failures := 1
	if prev.genKey == genKey && prev.failures > 0 {
		failures = prev.failures + 1
	}
	var nextRetry time.Time
	// 原生轻槽位与限流错误首次失败立即进入退避；非限流瞬态错误保留 1 次即时重试机会，自第 2 次连续失败起退避。
	if immediateBackoff || failures >= 2 {
		delayStep := failures
		if !immediateBackoff {
			delayStep = failures - 1
		}
		nextRetry = now.Add(mountBackoffDelay(delayStep))
	}
	m.st.mountBackoffs[surfaceID] = mountRetryState{
		pluginID:  pluginID,
		genKey:    genKey,
		failures:  failures,
		nextRetry: nextRetry,
	}
}

func (m *Manager) clearMountBackoffLocked(surfaceID string) {
	if m == nil || m.st == nil || len(m.st.mountBackoffs) == 0 {
		return
	}
	delete(m.st.mountBackoffs, surfaceID)
}

func clearPluginNativeMountsLocked(next *managerState, pluginID string) bool {
	deleted := false
	prefix := externalSlotPrefix + pluginID + ":"
	for k := range next.nativeMounts {
		if strings.HasPrefix(k, prefix) {
			delete(next.nativeMounts, k)
			deleted = true
		}
	}
	for k, rec := range next.mountBackoffs {
		if rec.pluginID == pluginID || strings.HasPrefix(k, prefix) {
			delete(next.mountBackoffs, k)
			deleted = true
		}
	}
	return deleted
}

func clearPluginNativeMountsBeforeLocked(next *managerState, pluginID string, maxMountSeq uint64) (deleted, remaining, metaChanged bool) {
	prefix := externalSlotPrefix + pluginID + ":"
	for k, rec := range next.nativeMounts {
		if !strings.HasPrefix(k, prefix) {
			continue
		}
		if rec.mountSeq > maxMountSeq {
			remaining = true
			continue
		}
		delete(next.nativeMounts, k)
		deleted = true
		if clearSurfaceSlotMetaLocked(next, k) {
			metaChanged = true
		}
	}
	return deleted, remaining, metaChanged
}

func (m *Manager) nextMountSeqLocked() uint64 {
	// 因为 TSX 表面通过 mountSeqAtomic 无锁分配序号，所以必须以 mountSeqAtomic 为唯一单调真源，防止回写覆盖已分配的更高序号。
	seq := m.mountSeqAtomic.Add(1)
	m.st.mountSeq = seq
	return seq
}

// EnsureNativeSlotMounted 按 (surfaceID, generation) 去重异步触发一次 MountUI，唤醒 onDemand 原生轻槽位插件。
// 失败时记录指数退避冷却（2s → 30s），避免与宿主目录刷新形成零退避重试循环；换代或清理挂载时立即清零冷却。
func (m *Manager) EnsureNativeSlotMounted(pluginID, generation, slotID, surfaceID string, kind pluginapi.UISlotKind) {
	if m == nil || m.st == nil || m.cfg.Runtime == nil || pluginID == "" || surfaceID == "" {
		return
	}
	genKey, shouldMount := FirstNonEmptyStr(generation, "gen0"), false
	var mountSeq uint64
	now := m.now()
	m.mu.Lock()
	if !m.st.closed && m.st.nativeMounts[surfaceID].genKey != genKey && m.canAttemptMountLocked(surfaceID, genKey, now) {
		if m.st.nativeMounts == nil {
			m.st.nativeMounts = map[string]nativeSlotMount{}
		}
		mountSeq = m.nextMountSeqLocked()
		m.st.nativeMounts[surfaceID] = nativeSlotMount{genKey: genKey, mountSeq: mountSeq, pending: true}
		shouldMount = true
	}
	m.mu.Unlock()
	if !shouldMount {
		return
	}
	sessionID := m.CurrentSessionID()
	go func() {
		ctx, cancel := context.WithTimeout(m.lifeCtx, mountRPCTimeout)
		defer cancel()
		_, instGen, err := m.cfg.Runtime.MountUI(ctx, pluginID, pluginapi.UIMountRequest{
			SurfaceID: surfaceID, SlotID: slotID, Kind: kind, SessionID: sessionID, MountSeq: mountSeq,
		})
		if err != nil {
			m.failNativeSlotMount(pluginID, surfaceID, genKey, mountSeq, err)
			return
		}
		m.completeNativeSlotMount(pluginID, surfaceID, kind, mountSeq, strings.TrimSpace(instGen))
	}()
}

func (m *Manager) failNativeSlotMount(pluginID, surfaceID, genKey string, mountSeq uint64, err error) {
	now := m.now()
	changed := false
	m.mu.Lock()
	if m.st.nativeMounts[surfaceID].mountSeq == mountSeq {
		delete(m.st.nativeMounts, surfaceID)
		// 因为生命周期取消不是插件运行失败，所以仅对真实失败登记退避窗口，阻断 UIMountRev 驱动的即刻重入。
		if m.lifeCtx.Err() == nil && !errors.Is(err, context.Canceled) {
			m.recordMountFailureLocked(pluginID, surfaceID, genKey, now, true)
		}
		m.nativeMountVer.Add(1)
		changed = true
	}
	m.mu.Unlock()
	m.reportError(pluginID, err)
	// 因为挂载失败后配置区须立刻撤除加载骨架并隐藏不可用区块，所以解锁后主动通知视图刷新。
	if changed && m.lifeCtx.Err() == nil {
		m.invalidate()
	}
}

func (m *Manager) completeNativeSlotMount(pluginID, surfaceID string, kind pluginapi.UISlotKind, mountSeq uint64, cleanGen string) {
	shouldInvalidate := false
	scheduleGrace := false
	m.mu.Lock()
	if cleanGen != "" && isInstanceGenRevokedLocked(m.st, pluginID, cleanGen) {
		if m.st.nativeMounts[surfaceID].mountSeq == mountSeq {
			delete(m.st.nativeMounts, surfaceID)
			m.nativeMountVer.Add(1)
			shouldInvalidate = true
		}
	} else {
		if cur := m.st.nativeMounts[surfaceID]; cur.mountSeq == mountSeq {
			cur.instanceGen = cleanGen
			cur.pending = false
			cur.graceExpired = false
			m.st.nativeMounts[surfaceID] = cur
			scheduleGrace = kind == pluginapi.UISlotNativeSettings
		}
		m.clearMountBackoffLocked(surfaceID)
		shouldInvalidate = true
	}
	m.mu.Unlock()
	if scheduleGrace {
		m.scheduleNativeSlotGrace(surfaceID, mountSeq)
	}
	if kind == pluginapi.UISlotWelcomeLine && shouldInvalidate && cleanGen != "" {
		// 欢迎语推送已落入展示缓存，短暂宽限后主动释放挂载计数，允许 onDemand 插件正常空闲退出。
		m.scheduleWelcomeLineUnmount(pluginID, cleanGen, surfaceID, mountSeq)
	}
	if shouldInvalidate && m.lifeCtx.Err() == nil {
		m.invalidate()
	}
}

// CurrentMountSeq 无锁返回管理器当前已分配的最新单调 MountSeq，供停用与卸载回调同步采样清理水位。
func (m *Manager) CurrentMountSeq() uint64 {
	if m == nil {
		return 0
	}
	return m.mountSeqAtomic.Load()
}

// ClearStoppedInstanceMounts 在插件实例停止或空闲回收后按精确实例代际清理声明式轻槽位与隔离 HTML 视图挂载状态。
// stoppedGen > 0 时登记已停代际拦截在途旧代提交，且仅回收归属该已停代际的实例，绝不误伤更新代际实例或 PTY 终端中继。
func (m *Manager) ClearStoppedInstanceMounts(pluginID string, stoppedGen, activeGen uint64) {
	pid := strings.TrimSpace(pluginID)
	if m == nil || m.st == nil || pid == "" {
		return
	}
	stoppedTag := ""
	if stoppedGen > 0 {
		stoppedTag = fmt.Sprintf("inst:%s:%d", pid, stoppedGen)
	}
	m.mu.Lock()
	if stoppedTag != "" {
		markInstanceGenRevokedLocked(m.st, pid, stoppedTag)
		clearPluginLastPanelMountsLocked(m.st, pid, stoppedTag, UnmountAllMountSeq)
	} else if activeGen == 0 {
		clearPluginLastPanelMountsLocked(m.st, pid, "", UnmountAllMountSeq)
	}
	removedHTML, changed := detachStoppedHTMLInstancesLocked(m.st, pid, stoppedGen, activeGen, stoppedTag)
	if clearStoppedNativeMountsLocked(m.st, pid, stoppedTag) {
		m.nativeMountVer.Add(1)
		changed = true
	}
	if activeGen == 0 || (stoppedGen > 0 && activeGen == stoppedGen) {
		if clearPluginNativeMountsLocked(m.st, pid) {
			m.nativeMountVer.Add(1)
			changed = true
		}
		if clearPluginOverlaysLocked(m.st, pid) {
			changed = true
		}
	}
	m.mu.Unlock()
	if len(removedHTML) > 0 {
		m.teardownAll(removedHTML, "instance_stopped")
	}
	if changed {
		m.invalidate()
	}
}

func detachStoppedHTMLInstancesLocked(st *managerState, pid string, stoppedGen, activeGen uint64, stoppedTag string) ([]*SurfaceInstance, bool) {
	var removed []*SurfaceInstance
	changed := false
	for id, inst := range st.instances {
		if inst == nil || inst.desc.PluginID != pid {
			continue
		}
		shouldRemove := (stoppedGen > 0 && inst.instanceGeneration == stoppedTag) || (stoppedGen == 0 && activeGen == 0)
		if !shouldRemove {
			continue
		}
		if stale := detachSurfaceLocked(st, id); stale != nil {
			removed = append(removed, stale)
		}
		clearSurfaceGesturesLocked(st, id)
		clearSurfaceOverlaysLocked(st, id)
		changed = true
	}
	return removed, changed
}

// clearStoppedNativeMountsLocked 按精确已停代际清理声明式轻槽位去重记录，即使新代际已活跃也不阻塞轻槽位重挂。
func clearStoppedNativeMountsLocked(st *managerState, pid, stoppedTag string) bool {
	if stoppedTag == "" {
		return false
	}
	prefix := externalSlotPrefix + pid + ":"
	removed := false
	for k, rec := range st.nativeMounts {
		if strings.HasPrefix(k, prefix) && rec.instanceGen == stoppedTag {
			delete(st.nativeMounts, k)
			removed = true
		}
	}
	return removed
}

// UnmountPluginTracked 按 MountSeq 水位卸载目标插件的旧隔离 HTML 视图、轻槽位与元数据，
// 返回是否已清空整插件级状态以及本次实际摘除的 SurfaceID 集合，供上层同步清理关联面板关闭弹窗。
func (m *Manager) UnmountPluginTracked(pluginID string, maxMountSeq uint64) (clearedAll bool, removedSurfaces map[string]struct{}) {
	if pluginID = strings.TrimSpace(pluginID); m == nil || m.st == nil || pluginID == "" {
		return false, nil
	}
	var removed []*SurfaceInstance
	var stoppedRelays []*ptyRelay
	m.mu.Lock()
	removed, removedSurfaces, clearedAll, metaChanged, nativeMountDeleted := detachPluginBeforeLocked(m.st, pluginID, maxMountSeq)
	if clearedAll {
		var wholeMetaChanged, wholeNativeChanged bool
		stoppedRelays, wholeMetaChanged, wholeNativeChanged = clearWholePluginStateLocked(m.st, pluginID)
		metaChanged = metaChanged || wholeMetaChanged
		nativeMountDeleted = nativeMountDeleted || wholeNativeChanged
	}
	if metaChanged {
		m.slotMetaVer.Add(1)
	}
	if nativeMountDeleted {
		m.nativeMountVer.Add(1)
	}
	m.mu.Unlock()
	for _, rl := range stoppedRelays {
		rl.stop()
	}
	if len(removed) > 0 {
		m.teardownAll(removed, "plugin_disabled")
	}
	if len(removed) > 0 || len(stoppedRelays) > 0 {
		m.invalidate()
	}
	return clearedAll, removedSurfaces
}

func detachPluginBeforeLocked(
	st *managerState, pluginID string, maxMountSeq uint64,
) (removed []*SurfaceInstance, removedSurfaces map[string]struct{}, clearedAll, metaChanged, nativeMountDeleted bool) {
	clearedAll = true
	removedSurfaces = map[string]struct{}{}
	for id, inst := range st.instances {
		if inst == nil || inst.desc.PluginID != pluginID {
			continue
		}
		if inst.mountSeq > maxMountSeq {
			clearedAll = false
			continue
		}
		removed = append(removed, detachSurfaceLocked(st, id))
		delete(st.heights, id)
		clearSurfaceGesturesLocked(st, id)
		clearSurfaceOverlaysLocked(st, id)
		delete(st.lastPanelMounts, id)
		removedSurfaces[id] = struct{}{}
		if clearSurfaceSlotMetaLocked(st, id) {
			metaChanged = true
		}
	}
	nmDeleted, nmRemaining, nmMetaChanged := clearPluginNativeMountsBeforeLocked(st, pluginID, maxMountSeq)
	nativeMountDeleted = nmDeleted
	metaChanged = metaChanged || nmMetaChanged
	clearedAll = clearedAll && !nmRemaining
	clearPluginLastPanelMountsLocked(st, pluginID, "", maxMountSeq)
	smDeleted, smRemaining := clearPluginSlotMetaBeforeLocked(st, pluginID, maxMountSeq)
	metaChanged = metaChanged || smDeleted
	clearedAll = clearedAll && !smRemaining
	return removed, removedSurfaces, clearedAll, metaChanged, nativeMountDeleted
}

func clearWholePluginStateLocked(st *managerState, pluginID string) (stoppedRelays []*ptyRelay, metaChanged, nativeMountDeleted bool) {
	stoppedRelays = detachPluginTermRelaysLocked(st, pluginID)
	for pg, bind := range st.boundPages {
		if bind.pluginID == pluginID {
			delete(st.boundPages, pg)
		}
	}
	clearPluginGesturesLocked(st, pluginID)
	clearPluginOverlaysLocked(st, pluginID)
	metaChanged = clearPluginSlotMetaLocked(st, pluginID)
	nativeMountDeleted = clearPluginNativeMountsLocked(st, pluginID)
	return stoppedRelays, metaChanged, nativeMountDeleted
}

func shouldReportUnmountErr(reason string, err error) bool {
	if err == nil || reason == "instance_stopped" || reason == "mount_failed" {
		return false
	}
	if reason == "host_closed" {
		var perr *pluginapi.Error
		if errors.As(err, &perr) && perr.Code == pluginapi.CodeProcessExited {
			return false
		}
	}
	return true
}

func (m *Manager) authorizeCallerInstanceLocked(pluginID, surfaceID string, caller *mygo.Page) (*SurfaceInstance, bool) {
	if m.st == nil || m.st.closed || caller == nil || pluginID == "" || surfaceID == "" {
		return nil, false
	}
	bind, bound := m.st.boundPages[caller]
	if !bound || bind.pluginID != pluginID || bind.surfaceID != surfaceID {
		return nil, false
	}
	inst := m.st.instances[surfaceID]
	if inst != nil && inst.desc.PluginID == pluginID && inst.page == caller && inst.handle != nil {
		return inst, true
	}
	flushing := m.st.flushingPages[caller]
	if flushing != nil && flushing.desc.PluginID == pluginID && flushing.desc.SurfaceID == surfaceID && flushing.page == caller && flushing.handle != nil {
		return flushing, true
	}
	return nil, false
}

func (m *Manager) authorizeCallerInstance(pluginID, surfaceID string, caller *mygo.Page) (*SurfaceInstance, bool) {
	pluginID, surfaceID = strings.TrimSpace(pluginID), strings.TrimSpace(surfaceID)
	if m == nil || m.st == nil || caller == nil || pluginID == "" || surfaceID == "" {
		return nil, false
	}
	m.mu.RLock()
	inst, ok := m.authorizeCallerInstanceLocked(pluginID, surfaceID, caller)
	var handle WebViewHandle
	if ok {
		handle = inst.handle
	}
	m.mu.RUnlock()
	// 因为严禁持锁调用 WebView 句柄方法，所以在解锁后再核验 IsDestroyed。
	if !ok || handle.IsDestroyed() {
		return nil, false
	}
	return inst, true
}

func (m *Manager) waitAuthorizedInstanceIdentity(
	ctx context.Context, pluginID, surfaceID string, caller *mygo.Page, authInst *SurfaceInstance,
) (string, uint64, error) {
	if m == nil || m.st == nil || authInst == nil {
		return "", 0, pluginapi.NewError(pluginapi.CodePermissionDenied, "unauthorized caller page")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if authInst.mountDone != nil {
		select {
		case <-authInst.mountDone:
		case <-ctx.Done():
			return "", 0, ctx.Err()
		}
	}
	m.mu.RLock()
	cur, ok := m.authorizeCallerInstanceLocked(pluginID, surfaceID, caller)
	valid := ok && cur == authInst
	gen, seq := authInst.instanceGeneration, authInst.mountSeq
	mountErr, handle := authInst.mountErr, authInst.handle
	m.mu.RUnlock()
	if !valid || handle.IsDestroyed() {
		return "", 0, pluginapi.NewError(pluginapi.CodePermissionDenied, "caller surface replaced or unmounted")
	}
	if mountErr != nil {
		return "", 0, mountErr
	}
	if gen == "" || seq == 0 {
		return "", 0, pluginapi.NewError(pluginapi.CodeProcessExited, "plugin surface mount incomplete")
	}
	return gen, seq, nil
}

func (m *Manager) failPendingHTMLMount(surfaceID string, inst *SurfaceInstance, mountSeq uint64, err error) {
	if m == nil || m.st == nil || inst == nil {
		return
	}
	var stale *SurfaceInstance
	m.mu.Lock()
	inst.mountErr = err
	if !m.st.closed && m.st.instances[surfaceID] == inst && inst.mountSeq == mountSeq {
		stale = detachSurfaceLocked(m.st, surfaceID)
		clearSurfaceGesturesLocked(m.st, surfaceID)
		clearSurfaceOverlaysLocked(m.st, surfaceID)
	}
	m.mu.Unlock()
	m.reportError(inst.desc.PluginID, err)
	if stale != nil {
		m.teardownInstance(stale, "mount_failed")
		m.invalidate()
	}
}

// VerifyPanelCloseIdentity 核验挂起面板关闭确认框对应的插件表面身份是否仍然有效，
// 防止面板已重挂或换代后迟到的确认弹窗误发 panel.beforeClose(delete:true)。
func (m *Manager) VerifyPanelCloseIdentity(pluginID, surfaceID, wantGen string, wantSeq uint64, hadActive bool) (instGen string, mountSeq uint64, ok bool) {
	if m == nil || m.st == nil || pluginID == "" || surfaceID == "" {
		return "", 0, false
	}
	curPID, curGen, curSeq, active := m.ActiveSurfaceIdentity(surfaceID)
	if active {
		if curPID != pluginID {
			return "", 0, false
		}
		if wantSeq > 0 && curSeq != wantSeq {
			return "", 0, false
		}
		if wantGen != "" && curGen != "" && curGen != wantGen {
			return "", 0, false
		}
		return FirstNonEmptyStr(curGen, wantGen), cmp.Or(curSeq, wantSeq), true
	}
	if hadActive {
		return "", 0, false
	}
	activeGen := m.activePluginGeneration(pluginID)
	if wantGen != "" && activeGen != "" && activeGen != wantGen {
		return "", 0, false
	}
	// 未挂载静态确认 RPC 须成对传空代际与零序号，避免 CleanupPlugin 水位 mountSeq 触发 CodeInvalidArgument。
	if wantGen == "" {
		return "", 0, true
	}
	return wantGen, wantSeq, true
}
