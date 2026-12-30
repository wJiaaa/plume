// events_lifecycle.go 提供 tsxhost 的单飞挂载去重、后端 ui.publish 事件推送、子进程重启代际重置、受信任手势 RPC、弹窗控制与受控选图桥接。
package tsxhost

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	pluginruntime "plume/internal/plugin/runtime"
)

const (
	// trustedGestureWindow 限定用户直接点击/按键/拖放交互后允许签发高权限手势令牌的有效时间窗口。
	trustedGestureWindow = 2 * time.Second
	// singleFlightMountTimeout 防止单次底层插件冷启动卡死导致并发调用方永久等待。
	singleFlightMountTimeout = 10 * time.Second
)

type mountFlight struct {
	done chan struct{}
	id   *mountedIdentity
	err  error
}

func (rec *surfaceRecord) markTrustedInput() {
	if rec == nil {
		return
	}
	rec.lastTrustedInputNano.Store(time.Now().UnixNano())
}

func (rec *surfaceRecord) hasRecentTrustedInput() bool {
	if rec == nil {
		return false
	}
	ts := rec.lastTrustedInputNano.Load()
	if ts <= 0 {
		return false
	}
	elapsed := time.Since(time.Unix(0, ts))
	return elapsed >= 0 && elapsed <= trustedGestureWindow
}

func (rec *surfaceRecord) consumeTrustedInput() bool {
	if rec == nil {
		return false
	}
	for {
		ts := rec.lastTrustedInputNano.Load()
		if ts <= 0 {
			return false
		}
		elapsed := time.Since(time.Unix(0, ts))
		if elapsed < 0 || elapsed > trustedGestureWindow {
			rec.lastTrustedInputNano.CompareAndSwap(ts, 0)
			return false
		}
		// 单次消费瞬态用户激活，防止单次点击在 2s 窗口内被无限复用签发多枚高权限手势令牌。
		if rec.lastTrustedInputNano.CompareAndSwap(ts, 0) {
			return true
		}
	}
}

// importImage 统一经宿主受控通道发起异步选图或拖放导入；仅当宿主回传成功且表面未关闭时刷新瞬态用户激活，
// 避免用户在系统文件框中浏览超过 trustedGestureWindow 导致回调内的 rpcWithGesture 被误拒。
func (rec *surfaceRecord) importImage(host *Host, paths []string, deliver func(FileImportResult)) {
	if rec != nil && rec.closed.Load() {
		if deliver != nil {
			deliver(FileImportResult{Status: "error", Error: "tsx surface closed"})
		}
		return
	}
	if host == nil || host.Media.ImportImage == nil {
		if deliver != nil {
			deliver(FileImportResult{Status: "error", Error: "image import unavailable"})
		}
		return
	}
	pluginID, gen, surfID := "", "", ""
	if rec != nil {
		pluginID = rec.spec.PluginID
		gen = rec.spec.Generation
		surfID = rec.spec.SurfaceID
	}
	host.Media.ImportImage(pluginID, gen, surfID, paths, func(res FileImportResult) {
		if rec != nil {
			if rec.closed.Load() {
				return
			}
			// 因为系统文件框选图或拖放确认本身属于宿主已核验的真实用户交互（且浏览耗时无上界），
			// 所以仅在导入成功且持有有效 ImageRef 时授予一次新的瞬态激活，取消或失败绝不刷新手势窗口。
			if res.Status == "ok" && strings.TrimSpace(res.ImageRef) != "" {
				rec.markTrustedInput()
			}
		}
		if deliver != nil {
			deliver(res)
		}
	})
}

func (rec *surfaceRecord) deliverPathResult(allowAttachmentWhitelist bool, res PathPickResult, deliver func(PathPickResult)) {
	if rec != nil {
		if rec.closed.Load() {
			return
		}
		// 与选图一致：仅在用户明确选中或拖入合法非软链路径时刷新瞬态手势激活，并登记常规文件至插件附件白名单。
		if res.Status == "ok" && len(res.Paths) > 0 {
			rec.markTrustedInput()
			if allowAttachmentWhitelist && rec.bridge != nil && rec.bridge.ctrl != nil {
				rec.bridge.ctrl.authorizePluginPaths(rec.spec.PluginID, res.Paths)
			}
		}
	}
	if deliver != nil {
		deliver(res)
	}
}

func (rec *surfaceRecord) pickPaths(host *Host, opts PathPickOptions, deliver func(PathPickResult)) {
	if rec != nil && rec.closed.Load() {
		if deliver != nil {
			deliver(PathPickResult{Status: "error", Error: "tsx surface closed"})
		}
		return
	}
	if host == nil || host.Media.PickPaths == nil {
		if deliver != nil {
			deliver(PathPickResult{Status: "error", Error: "path picker unavailable"})
		}
		return
	}
	pluginID, gen, surfID := "", "", ""
	if rec != nil {
		pluginID = rec.spec.PluginID
		gen = rec.spec.Generation
		surfID = rec.spec.SurfaceID
	}
	host.Media.PickPaths(pluginID, gen, surfID, opts, func(res PathPickResult) {
		rec.deliverPathResult(!opts.Directory, res, deliver)
	})
}

func (rec *surfaceRecord) authorizeDroppedFiles(host *Host, paths []string, deliver func(PathPickResult)) {
	if rec != nil && rec.closed.Load() {
		if deliver != nil {
			deliver(PathPickResult{Status: "error", Error: "tsx surface closed"})
		}
		return
	}
	if host == nil || host.Media.AuthorizeDroppedFiles == nil {
		if deliver != nil {
			deliver(PathPickResult{Status: "error", Error: "file drop authorization unavailable"})
		}
		return
	}
	pluginID, gen, surfID := "", "", ""
	if rec != nil {
		pluginID = rec.spec.PluginID
		gen = rec.spec.Generation
		surfID = rec.spec.SurfaceID
	}
	host.Media.AuthorizeDroppedFiles(pluginID, gen, surfID, paths, func(res PathPickResult) {
		rec.deliverPathResult(true, res, deliver)
	})
}

// Rpc 异步经由宿主 MountUI + InvokeUIRPC 转发至插件 Go 子进程后端并返回解码后的 JSON 值。
func (b *pluginHostBridge) Rpc(ctx context.Context, method string, args any) (any, error) {
	if b.rec.closed.Load() {
		return nil, errors.New("tsx surface closed")
	}
	if b.host == nil || b.host.Lifecycle.InvokeUIRPC == nil {
		return nil, errors.New("plugin runtime rpc unavailable")
	}
	method = strings.TrimSpace(method)
	if method == "" {
		return nil, errors.New("rpc method must not be empty")
	}
	id, err := b.ensureMounted(ctx)
	if err != nil {
		b.reportError(err)
		return nil, err
	}
	return b.invokeRPCWithIdentity(ctx, id, method, args)
}

// RpcWithGesture 校验近期真实用户交互窗口后签发一次性宿主手势令牌并注入 RPC 参数，供需强用户手势的宿主写能力（如换肤、系统主题切换）使用。
func (b *pluginHostBridge) RpcWithGesture(ctx context.Context, method string, args any) (any, error) {
	if b.rec.closed.Load() {
		return nil, errors.New("tsx surface closed")
	}
	if b.host == nil || b.host.Lifecycle.InvokeUIRPC == nil {
		return nil, errors.New("plugin runtime rpc unavailable")
	}
	method = strings.TrimSpace(method)
	if method == "" {
		return nil, errors.New("rpc method must not be empty")
	}
	if !b.rec.consumeTrustedInput() {
		return nil, errors.New("user gesture required: call rpcWithGesture inside a direct user interaction")
	}
	if b.host.Lifecycle.IssueTSXGesture == nil && b.host.Lifecycle.IssueGesture == nil {
		return nil, errors.New("host gesture minting unavailable")
	}
	id, err := b.ensureMounted(ctx)
	if err != nil {
		b.reportError(err)
		return nil, err
	}
	token, gErr := b.mintGestureToken(id, method, "")
	if gErr != nil {
		return nil, gErr
	}
	if token == "" {
		return nil, errors.New("failed to mint host gesture token")
	}
	payload, err := mergeGestureArgs(args, b.rec.spec.SurfaceID, token)
	if err != nil {
		return nil, err
	}
	return b.invokeRPCWithIdentity(ctx, id, method, payload)
}

func (b *pluginHostBridge) invokeRPCWithIdentity(ctx context.Context, id *mountedIdentity, method string, args any) (any, error) {
	rawArgs := json.RawMessage(`{}`)
	if args != nil {
		encoded, merr := json.Marshal(args)
		if merr != nil {
			return nil, fmt.Errorf("marshal rpc args: %w", merr)
		}
		if len(bytes.TrimSpace(encoded)) > 0 {
			rawArgs = encoded
		}
	}
	resp, err := b.host.Lifecycle.InvokeUIRPC(ctx, b.rec.spec.PluginID, id.instanceGen, id.mountSeq, pluginapi.UIRPCRequest{
		SurfaceID: b.rec.spec.SurfaceID,
		Method:    method,
		SessionID: b.rec.currentSessionID(),
		Args:      rawArgs,
	})
	if err != nil {
		// 因为子进程退出/热换代与 OnInstanceStopped 回调间存在并发窗口，
		// 收到 process_exited 时立即原子清零当前失效身份，避免表面继续滞留在已失效代际上。
		var apiErr *pluginapi.Error
		if errors.As(err, &apiErr) && apiErr.Code == pluginapi.CodeProcessExited {
			if b.rec.identity.CompareAndSwap(id, nil) {
				b.rec.initialStateRaw.Store(nil)
				b.rec.pendingMounted.Store(nil)
			}
		}
		b.reportError(err)
		return nil, err
	}
	trimmed := bytes.TrimSpace(resp.Result)
	if len(trimmed) == 0 {
		return map[string]any{}, nil
	}
	var out any
	if uerr := json.Unmarshal(trimmed, &out); uerr != nil {
		return string(trimmed), nil
	}
	return out, nil
}

func (b *pluginHostBridge) mintGestureToken(id *mountedIdentity, actionID, targetID string) (string, error) {
	if b == nil || b.host == nil || b.rec == nil || id == nil {
		return "", errors.New("host gesture minting unavailable")
	}
	if b.host.Lifecycle.IssueTSXGesture != nil {
		tok, err := b.host.Lifecycle.IssueTSXGesture(b.rec.spec.PluginID, id.instanceGen, b.rec.spec.SurfaceID, id.mountSeq, actionID, targetID)
		return strings.TrimSpace(tok), err
	}
	if b.host.Lifecycle.IssueGesture != nil {
		return strings.TrimSpace(b.host.Lifecycle.IssueGesture(b.rec.spec.PluginID, id.instanceGen, b.rec.spec.SurfaceID, actionID, targetID)), nil
	}
	return "", errors.New("host gesture minting unavailable")
}

func (b *pluginHostBridge) eagerMount() {
	if b == nil || b.rec == nil || b.rec.closed.Load() {
		return
	}
	parent := b.rec.lifeCtx
	if parent == nil {
		parent = context.Background()
	}
	if _, err := b.ensureMounted(parent); err != nil && !b.rec.closed.Load() && !errors.Is(err, context.Canceled) {
		b.rec.setMountFailed(true)
		b.reportError(err)
	}
}
func (b *pluginHostBridge) reportError(err error) {
	if err != nil && b.host != nil && b.host.Lifecycle.OnError != nil {
		b.host.Lifecycle.OnError(b.rec.spec.PluginID, err)
	}
}

func (b *pluginHostBridge) ensureMounted(ctx context.Context) (*mountedIdentity, error) {
	return b.ensureMountedMode(ctx, true)
}

func (b *pluginHostBridge) ensureMountedMode(ctx context.Context, syncSiblings bool) (*mountedIdentity, error) {
	for {
		if b.rec.closed.Load() {
			return nil, errors.New("tsx surface closed")
		}
		if cur := b.rec.identity.Load(); cur != nil {
			return cur, nil
		}
		if inFlight := b.rec.mounting.Load(); inFlight != nil {
			select {
			case <-inFlight.done:
				if cur := b.rec.identity.Load(); cur != nil {
					return cur, nil
				}
				if inFlight.err != nil {
					return nil, inFlight.err
				}
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}

		flight := &mountFlight{done: make(chan struct{})}
		if !b.rec.mounting.CompareAndSwap(nil, flight) {
			continue
		}
		resetEpoch := b.rec.unboundedResetEpoch.Load()
		id, initialState, err := b.performMount()
		var emitState []byte
		if err == nil && id != nil {
			switch {
			case b.rec.closed.Load():
				b.unmountOrphanAsync(id)
				id = nil
				err = errors.New("tsx surface closed during mount")
			case b.rec.isMountStale(id.instanceGen, resetEpoch):
				id = nil
				err = errors.New("tsx plugin instance stopped during mount")
			default:
				b.rec.initialStateRaw.Store(&initialState)
				if len(initialState) > 0 && b.ctrl != nil {
					b.ctrl.saveViewCache(b.rec.spec.PluginID, b.rec.spec.Generation, initStateCachePrefix+b.rec.spec.SurfaceID, initialState)
				}
				b.rec.identity.Store(id)
				b.rec.setMountFailed(false)
				emitState = initialState
			}
		}
		flight.id = id
		flight.err = err
		b.rec.mounting.CompareAndSwap(flight, nil)
		close(flight.done)
		b.finishMountCommit(ctx, id, emitState, err, syncSiblings)
		return flight.id, flight.err
	}
}

func (b *pluginHostBridge) finishMountCommit(ctx context.Context, id *mountedIdentity, emitState []byte, err error, syncSiblings bool) {
	// 必须在 identity 提交并唤醒单飞等待者之后再投递 mounted 事件；
	// 先写入 pendingMounted 再检查 viewMounted，保证即使 eagerMount 早于 viewFn 完成也能在 markViewMounted 后必发一次。
	if err == nil && id != nil && len(emitState) > 0 && !b.rec.closed.Load() && b.rec.app != nil {
		payload := map[string]any{
			"initialState":       decodeJSONAny(emitState),
			"instanceGeneration": id.instanceGen,
			"mountSeq":           id.mountSeq,
		}
		b.rec.pendingMounted.Store(&payload)
	}
	// 挂载提交（或失败收尾）后统一调度排空待投递的 mounted / host.tool_card.updated / host.session.deleted。
	if b.rec.isHostEventReady() {
		b.rec.scheduleFlushPendingHostEvents()
	}
	// 因为同插件常由多个联动表面组成（如 page + page_sidebar），子进程重启后任一表面被交互唤醒时，
	// 须在首次 RPC 前把同插件仍在屏且待重挂的兄弟表面一并补挂到新代际，确保跨表面 ui.publish 首点即达。
	if err == nil && id != nil && syncSiblings {
		b.remountResetSiblings(ctx)
	}
}

func (b *pluginHostBridge) remountResetSiblings(ctx context.Context) {
	if b == nil || b.ctrl == nil || b.rec == nil || b.rec.closed.Load() {
		return
	}
	if b.rec.lastStoppedGen.Load() == 0 && b.rec.unboundedResetEpoch.Load() == 0 {
		return
	}
	snap := b.ctrl.liveSurfaces.Load()
	if snap == nil {
		return
	}
	pid := b.rec.spec.PluginID
	selfSID := b.rec.spec.SurfaceID
	for _, sib := range *snap {
		if sib == nil || sib.closed.Load() || sib.bridge == nil || sib.spec.PluginID != pid || sib.spec.SurfaceID == selfSID {
			continue
		}
		if sib.identity.Load() != nil {
			continue
		}
		sibCtx, cancel := context.WithTimeout(ctx, singleFlightMountTimeout)
		_, sErr := sib.bridge.ensureMountedMode(sibCtx, false)
		cancel()
		if sErr != nil && !sib.closed.Load() && !errors.Is(sErr, context.Canceled) {
			sib.bridge.reportError(sErr)
		}
	}
}

func (rec *surfaceRecord) recordStoppedGen(stoppedGen uint64) {
	if rec == nil {
		return
	}
	if stoppedGen == 0 {
		rec.unboundedResetEpoch.Add(1)
		return
	}
	for {
		cur := rec.lastStoppedGen.Load()
		if stoppedGen <= cur {
			return
		}
		if rec.lastStoppedGen.CompareAndSwap(cur, stoppedGen) {
			return
		}
	}
}

func (rec *surfaceRecord) isMountStale(instGen string, startEpoch uint64) bool {
	if rec == nil {
		return true
	}
	if rec.unboundedResetEpoch.Load() != startEpoch {
		return true
	}
	// 因为宿主真实实例代际标签格式为 "inst:<pluginID>:<gen>"，须经统一解析器提取单调代际号，
	// 防止在途 MountUI 在子进程停止后仍把已失效代际提交回表面。
	if parsed, ok := pluginruntime.ParseInstanceGenTag(rec.spec.PluginID, instGen); ok {
		return parsed <= rec.lastStoppedGen.Load()
	}
	return false
}

func (b *pluginHostBridge) performMount() (*mountedIdentity, []byte, error) {
	seq := b.rec.createdSeq
	if seq == 0 || !b.rec.initialSeqUsed.CompareAndSwap(false, true) {
		seq = 1
		if b.host.Lifecycle.AllocateMountSeq != nil {
			if next := b.host.Lifecycle.AllocateMountSeq(); next > 0 {
				seq = next
			}
		}
	}
	b.rec.latestMountSeq.Store(seq)
	instGen := b.rec.spec.Generation
	var initialState []byte
	if b.host.Lifecycle.MountUI != nil {
		parent := b.rec.lifeCtx
		if parent == nil {
			parent = context.Background()
		}
		mountCtx, cancel := context.WithTimeout(parent, singleFlightMountTimeout)
		defer cancel()
		rawState, gen, err := b.host.Lifecycle.MountUI(mountCtx, b.rec.spec.PluginID, pluginapi.UIMountRequest{
			SurfaceID: b.rec.spec.SurfaceID,
			SlotID:    b.rec.spec.SlotID,
			Kind:      b.rec.spec.SlotKind,
			SessionID: b.rec.currentSessionID(),
			Context:   b.rec.currentContextRaw(),
			MountSeq:  seq,
		})
		if err != nil {
			return nil, nil, err
		}
		initialState = bytes.Clone(bytes.TrimSpace(rawState))
		if trimmed := strings.TrimSpace(gen); trimmed != "" {
			instGen = trimmed
		}
	}
	return &mountedIdentity{instanceGen: instGen, mountSeq: seq}, initialState, nil
}

func (b *pluginHostBridge) unmountOrphanAsync(id *mountedIdentity) {
	if id == nil || b.host == nil || b.host.Lifecycle.UnmountUI == nil {
		return
	}
	unmountFn := b.host.Lifecycle.UnmountUI
	pluginID := b.rec.spec.PluginID
	body := pluginapi.UIUnmountBody{
		SurfaceID: b.rec.spec.SurfaceID,
		Reason:    "closed_during_mount",
		MountSeq:  id.mountSeq,
	}
	parentCtx := hostBaseCtx(b.host)
	go func() {
		ctx, cancel := context.WithTimeout(parentCtx, 3*time.Second)
		defer cancel()
		_ = unmountFn(ctx, pluginID, id.instanceGen, body) // 挂载竞态收尾清理失败可安全忽略
	}()
}

// DispatchPublishEvent 将插件后端发出的 ui.publish 事件经代际与挂载序号校验后推送至匹配的活跃 TSX 表面。
// 本方法可安全在非 UI 后台协程调用（通过只读不可变快照查找活跃记录，零互斥锁）。
func (c *Controller) DispatchPublishEvent(pluginID, instanceGen string, body pluginapi.UIPublishBody) bool {
	if c == nil {
		return false
	}
	sid := strings.TrimSpace(body.SurfaceID)
	eventName := strings.TrimSpace(body.Event)
	if sid == "" || eventName == "" {
		return false
	}
	snap := c.liveSurfaces.Load()
	if snap == nil {
		return false
	}
	rec, ok := (*snap)[sid]
	if !ok || rec == nil || rec.closed.Load() || rec.app == nil {
		return false
	}
	if pid := strings.TrimSpace(pluginID); pid != "" && rec.spec.PluginID != pid {
		return false
	}
	id := rec.identity.Load()
	if id == nil {
		return false
	}
	if gen := strings.TrimSpace(instanceGen); gen != "" && id.instanceGen != "" && id.instanceGen != gen {
		return false
	}
	if body.MountSeq != 0 && id.mountSeq != 0 && body.MountSeq != id.mountSeq {
		return false
	}
	var payload any = map[string]any{}
	if trimmed := bytes.TrimSpace(body.Payload); len(trimmed) > 0 {
		var decoded any
		if err := json.Unmarshal(trimmed, &decoded); err == nil {
			payload = decoded
		} else {
			payload = string(trimmed)
		}
	}
	rec.app.Emit(eventName, payload)
	return true
}

// ResetInstance 在插件子进程退出或空闲回收后原子清空对应实例代际的挂载缓存，确保后续 PlumeHost.rpc 自动重新挂载新子进程。
// 本方法可安全在后台运行时回调协程调用，零互斥锁。
func (c *Controller) ResetInstance(pluginID string, stoppedGen uint64) {
	if c == nil {
		return
	}
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return
	}
	c.clearViewCachePlugin(pid)
	snap := c.liveSurfaces.Load()
	if snap == nil {
		return
	}
	for _, rec := range *snap {
		if rec == nil || rec.spec.PluginID != pid {
			continue
		}
		rec.recordStoppedGen(stoppedGen)
		cur := rec.identity.Load()
		if cur == nil {
			continue
		}
		// 因为宿主实例代际标签为单调递增的 "inst:<pluginID>:<gen>"，
		// 仅当当前挂载代际严格新于 stoppedGen 时保留，防止乱序旧停止事件误清已重挂的新实例。
		if stoppedGen > 0 {
			if curGen, ok := pluginruntime.ParseInstanceGenTag(pid, cur.instanceGen); ok && curGen > stoppedGen {
				continue
			}
		}
		if rec.identity.CompareAndSwap(cur, nil) {
			rec.initialStateRaw.Store(nil)
			rec.pendingMounted.Store(nil)
		}
	}
}

// ModalStyle 返回指定活跃 TSX 模态窗已声明的尺寸上限与暗幕样式偏好。
func (c *Controller) ModalStyle(surfaceID string) (ModalStyle, bool) {
	if c == nil {
		return ModalStyle{}, false
	}
	snap := c.liveSurfaces.Load()
	if snap == nil {
		return ModalStyle{}, false
	}
	rec, ok := (*snap)[strings.TrimSpace(surfaceID)]
	if !ok || rec == nil || rec.closed.Load() {
		return ModalStyle{}, false
	}
	st := rec.modalStyle.Load()
	if st == nil {
		return ModalStyle{}, false
	}
	return *st, true
}

// IsSurfaceOpen 报告指定插件、代际与表面 ID 当前是否对应一个未关闭的活跃 TSX 表面（供异步图片导入回流核验）。
func (c *Controller) IsSurfaceOpen(pluginID, generation, surfaceID string) bool {
	if c == nil {
		return false
	}
	snap := c.liveSurfaces.Load()
	if snap == nil {
		return false
	}
	rec, ok := (*snap)[strings.TrimSpace(surfaceID)]
	if !ok || rec == nil || rec.closed.Load() {
		return false
	}
	if pid := strings.TrimSpace(pluginID); pid != "" && rec.spec.PluginID != pid {
		return false
	}
	if gen := strings.TrimSpace(generation); gen != "" && rec.spec.Generation != "" && rec.spec.Generation != gen {
		return false
	}
	return true
}
