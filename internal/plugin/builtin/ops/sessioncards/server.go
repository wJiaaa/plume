// server.go 实现 plume.session-status-cards 的纯 v2 契约插件服务端（NewServer / ContractSpec）：
// 处理 KV 偏好持久化、native_settings 挂载与开关交互，以及会话生命周期 Hook 与 session.live 状态头到 session_mark 的实时发布与清理。
package sessioncards

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
	"github.com/wJiaaa/plume/pkg/uischema"
)

type sessionObsState struct {
	hasStatus          bool
	archived           bool
	lastLiveSeq        uint64
	lastFinishedTurnID string
	running            bool
	waitingCount       int
	done               bool
	active             bool
	startedAtMs        int64
	finishedAtMs       int64
	observedAtMs       int64
}

type cardService struct {
	tracker *Tracker
	now     func() time.Time

	readyOnce sync.Once
	readyCh   chan struct{}

	// 锁序：settingsMu（串行化 KV 写盘）-> opMu（串行化状态变更与递增 revision 的 ui.publish）。
	settingsMu sync.Mutex
	opMu       sync.Mutex

	host      *pluginsdk.Host
	locale    string
	settings  Settings
	sessions  map[string]*sessionObsState
	published map[string]uischema.SessionMarkSpec
	revs      map[string]uint64
}

// NewServer 构造发行身份参数化的会话状态卡片纯契约插件服务端与对应 v2 清单。
func NewServer(id pluginapi.Identity) (*pluginsdk.Server, pluginapi.Manifest) {
	return newServerWithClock(id, time.Now)
}

func newServerWithClock(id pluginapi.Identity, clock func() time.Time) (*pluginsdk.Server, pluginapi.Manifest) {
	if clock == nil {
		clock = time.Now
	}
	normID := normalizeIdentity(id)
	manifest := buildManifest(normID)
	srv := pluginsdk.New(normID)

	svc := &cardService{
		tracker:   NewTracker(),
		now:       clock,
		readyCh:   make(chan struct{}),
		locale:    srv.Locale(),
		sessions:  make(map[string]*sessionObsState),
		published: make(map[string]uischema.SessionMarkSpec),
		revs:      make(map[string]uint64),
	}

	// 以下注册仅校验静态非空回调且每项只注册一次，在未启动的新 Server 上恒定成功。
	_ = srv.OnStarted(svc.handleStarted)
	_ = srv.OnHook(string(pluginapi.EventSessionOpened), svc.handleHookEvent)
	_ = srv.OnHook(string(pluginapi.EventSessionDeleted), svc.handleHookEvent)
	_ = srv.OnHook(string(pluginapi.EventSessionArchived), svc.handleHookEvent)
	_ = srv.OnHook(string(pluginapi.EventTurnStarted), svc.handleHookEvent)
	_ = srv.OnHook(string(pluginapi.EventTurnFinished), svc.handleHookEvent)
	_ = srv.OnSessionLive(svc.handleSessionLive)
	_ = srv.OnUIMount(svc.handleUIMount)
	_ = srv.OnUIAction(svc.handleUIAction)
	_ = srv.OnLocaleChanged(svc.handleLocaleChanged)

	return srv, manifest
}

// ContractSpec 返回便于应用壳层零 pluginsdk 导入装配的内置契约插件清单与双向流运行器。
// 每次调用 RunStream 都会构造独立 Server 实例，确保热停用后重启用时 revision、已发布集合与 KV 重新收敛。
func ContractSpec(id pluginapi.Identity) (pluginapi.Manifest, func(context.Context, io.Reader, io.Writer) error) {
	normID := normalizeIdentity(id)
	manifest := buildManifest(normID)
	return manifest, func(ctx context.Context, in io.Reader, out io.Writer) error {
		srv, _ := NewServer(normID)
		return srv.RunStream(ctx, in, out)
	}
}

func (s *cardService) handleStarted(ctx context.Context, host *pluginsdk.Host) {
	s.readyOnce.Do(func() {
		defer close(s.readyCh)

		loaded := s.loadPersistedSettings(ctx, host)
		s.opMu.Lock()
		s.host = host
		if host != nil {
			s.locale = host.Locale()
		}
		s.settings = loaded
		_ = s.publishSettingsLocked(ctx, host) // 初始设置文档若遇连接关闭在后续挂载/交互重试
		s.opMu.Unlock()
	})
}

func (s *cardService) loadPersistedSettings(ctx context.Context, host *pluginsdk.Host) Settings {
	if host == nil {
		return Settings{}
	}
	raw, found, err := host.Store().Get(ctx, settingsKVKey)
	if err == nil && found && len(bytes.TrimSpace(raw)) > 0 {
		var loaded Settings
		if json.Unmarshal(raw, &loaded) == nil {
			return loaded
		}
	}
	return Settings{}
}

func (s *cardService) waitReady(ctx context.Context) error {
	select {
	case <-s.readyCh:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *cardService) handleUIMount(ctx context.Context, req pluginapi.UIMountRequest, host *pluginsdk.Host) error {
	if err := s.waitReady(ctx); err != nil {
		return err
	}
	if req.Kind != pluginapi.UISlotNativeSettings {
		return nil
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if s.host == nil && host != nil {
		s.host = host
	}
	return s.publishSettingsLocked(ctx, host)
}

func (s *cardService) handleLocaleChanged(ctx context.Context, locale string, host *pluginsdk.Host) error {
	if err := s.waitReady(ctx); err != nil {
		return err
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if s.host == nil && host != nil {
		s.host = host
	}
	s.locale = locale
	if err := s.publishSettingsLocked(ctx, s.host); err != nil {
		return err
	}
	s.reconcileAllSessionsLocked(ctx)
	return nil
}

func (s *cardService) handleUIAction(ctx context.Context, req pluginapi.UIActionRequest, host *pluginsdk.Host) error {
	if err := s.waitReady(ctx); err != nil {
		return err
	}
	ev, err := pluginsdk.DecodeUIActionEvent(req)
	if err != nil {
		return err
	}
	if ev.Slot != uischema.SlotNativeSettings || ev.DocumentID != settingsDocID {
		return nil
	}

	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()

	s.opMu.Lock()
	cur := s.settings
	targetHost := host
	if targetHost == nil {
		targetHost = s.host
	}
	s.opMu.Unlock()

	next, err := applySettingsAction(cur, ev.Values)
	if err != nil {
		return err
	}
	if targetHost != nil {
		if err := targetHost.Store().Set(ctx, settingsKVKey, next); err != nil {
			return err
		}
	}

	s.opMu.Lock()
	defer s.opMu.Unlock()
	if s.host == nil && targetHost != nil {
		s.host = targetHost
	}
	s.settings = next
	if err := s.publishSettingsLocked(ctx, s.host); err != nil {
		return err
	}
	s.reconcileAllSessionsLocked(ctx)
	return nil
}

func (s *cardService) handleHookEvent(ctx context.Context, ev pluginapi.HookEvent) error {
	if err := s.waitReady(ctx); err != nil {
		return err
	}
	sid := strings.TrimSpace(ev.SessionID)
	if sid == "" {
		return nil
	}

	s.opMu.Lock()
	defer s.opMu.Unlock()

	now := s.now()
	switch ev.Name {
	case pluginapi.EventTurnStarted:
		var tsMs int64
		turnID := strings.TrimSpace(ev.TurnID)
		if p, err := pluginapi.DecodeTurnStartedPayload(ev); err == nil {
			tsMs = p.TimestampMs
			if p.TurnID != "" {
				turnID = p.TurnID
			}
		}
		ts := timeFromMsOrNow(tsMs, now)
		st := s.ensureSessionLocked(sid)
		st.archived = false
		if turnID == "" || turnID != st.lastFinishedTurnID {
			st.lastFinishedTurnID = ""
		}
		// 因为 turn.started（hook.event）与状态快照（session.live）走独立通道并发派发，
		// 若同回合或更新回合已先进入待审批冻结态，迟到的 turn.started 不得清零 waitingCount 或抹掉冻结计时。
		if st.waitingCount > 0 && st.startedAtMs > 0 && ts.UnixMilli() <= st.startedAtMs {
			s.reconcileSessionLocked(ctx, sid, now)
			return nil
		}
		s.tracker.MarkTurnStarted(sid, ts)
		st.running = true
		st.done = false
		st.waitingCount = 0
		st.startedAtMs = ts.UnixMilli()
		st.finishedAtMs = 0
		s.reconcileSessionLocked(ctx, sid, ts)

	case pluginapi.EventTurnFinished:
		_, _ = pluginapi.DecodeTurnFinishedPayload(ev)
		outcome := strings.TrimSpace(string(ev.Outcome))
		s.tracker.MarkTurnFinished(sid, outcome, now)
		st := s.ensureSessionLocked(sid)
		if tid := strings.TrimSpace(ev.TurnID); tid != "" {
			st.lastFinishedTurnID = tid
		}
		st.running = false
		st.waitingCount = 0
		st.finishedAtMs = now.UnixMilli()
		st.done = ev.Outcome == pluginapi.OutcomeCompleted && !st.active
		s.reconcileSessionLocked(ctx, sid, now)

	case pluginapi.EventSessionOpened:
		s.tracker.MarkOpened(sid)
		if st := s.sessions[sid]; st != nil {
			st.done = false
		}
		s.reconcileSessionLocked(ctx, sid, now)

	case pluginapi.EventSessionDeleted:
		s.tracker.Delete(sid)
		delete(s.sessions, sid)
		s.reconcileSessionLocked(ctx, sid, now)

	case pluginapi.EventSessionArchived:
		p, err := pluginapi.DecodeSessionArchivedPayload(ev)
		if err != nil {
			return err
		}
		if p.Archived {
			_, hasSnap := s.tracker.Snapshot(sid)
			if s.sessions[sid] != nil || hasSnap {
				// 仅标记归档隐藏而不丢弃计时快照，以便取消归档（archived=false）时无缝恢复卡片状态。
				s.ensureSessionLocked(sid).archived = true
			}
			s.reconcileSessionLocked(ctx, sid, now)
		} else {
			if st := s.sessions[sid]; st != nil {
				st.archived = false
			}
			s.reconcileSessionLocked(ctx, sid, now)
		}
	}
	return nil
}

func (s *cardService) handleSessionLive(ctx context.Context, frame pluginapi.SessionLiveFrame) error {
	if err := s.waitReady(ctx); err != nil {
		return err
	}
	sid := strings.TrimSpace(frame.SessionID)
	if sid == "" {
		return nil
	}

	s.opMu.Lock()
	defer s.opMu.Unlock()
	s.applySessionLiveLocked(ctx, sid, frame, s.now())
	return nil
}

func (s *cardService) applySessionLiveLocked(ctx context.Context, sid string, frame pluginapi.SessionLiveFrame, now time.Time) {
	st := s.ensureSessionLocked(sid)
	// 单调 Seq 屏障：忽略序号落后或重复的初始补发/旧状态帧，防止旧快照覆盖更新状态。
	if frame.Seq > 0 && st.lastLiveSeq > 0 && frame.Seq <= st.lastLiveSeq {
		return
	}
	if frame.Seq > st.lastLiveSeq {
		st.lastLiveSeq = frame.Seq
	}
	tid := strings.TrimSpace(frame.TurnID)
	// 跨通道乱序防护：turn.finished 先到达后，同一已结束回合迟到的 running/waiting 实时帧不得复活运行或待审批态。
	if tid != "" && st.lastFinishedTurnID != "" && tid == st.lastFinishedTurnID && (frame.Running || frame.WaitingCount > 0) {
		return
	}
	if (frame.Running || frame.WaitingCount > 0) && tid != "" && tid != st.lastFinishedTurnID {
		st.lastFinishedTurnID = ""
	}
	// 状态卡片仅消费强类型状态头字段，显式忽略 TextDelta 正文增量。
	st.hasStatus = true
	st.running = frame.Running
	st.waitingCount = frame.WaitingCount
	st.active = frame.Active
	switch {
	case frame.Running || frame.WaitingCount > 0:
		st.done = frame.Done
	case frame.Done:
		st.done = true
	case frame.Active:
		st.done = false
	default:
		// 拖尾 FinishSession 空闲帧（!Running && WaitingCount == 0 && !Done && !Active）可能早于 ActivityDone 同步到达，
		// 保留由 EventTurnFinished 已确立的 st.done=true，避免完成绿卡被误清空。
	}
	if frame.StartedAtMs > 0 {
		st.startedAtMs = frame.StartedAtMs
	}
	if frame.FinishedAtMs > 0 {
		st.finishedAtMs = frame.FinishedAtMs
	}
	if frame.ObservedAtMs > 0 {
		st.observedAtMs = frame.ObservedAtMs
	}

	obsNow := timeFromMsOrNow(frame.ObservedAtMs, now)
	switch {
	case st.waitingCount > 0:
		var fallbackStart time.Time
		if st.startedAtMs > 0 {
			fallbackStart = time.UnixMilli(st.startedAtMs)
			// 上一轮已结束后若新回合的 waiting 帧先于 EventTurnStarted 到达，先刷新起点避免沿用上一轮旧 StartedAt。
			s.tracker.EnsureRunningStart(sid, fallbackStart)
		}
		s.tracker.FreezeElapsed(sid, obsNow, fallbackStart)
	default:
		s.tracker.ClearPaused(sid)
		if st.running {
			if st.startedAtMs > 0 {
				s.tracker.EnsureRunningStart(sid, time.UnixMilli(st.startedAtMs))
			}
		} else if st.done {
			var startT, finT time.Time
			if st.startedAtMs > 0 {
				startT = time.UnixMilli(st.startedAtMs)
			}
			if st.finishedAtMs > 0 {
				finT = time.UnixMilli(st.finishedAtMs)
			}
			s.tracker.recordCompletedFallback(sid, startT, finT)
		} else if st.active {
			s.tracker.MarkOpened(sid)
		}
	}

	s.reconcileSessionLocked(ctx, sid, obsNow)
}

func (s *cardService) ensureSessionLocked(sid string) *sessionObsState {
	st := s.sessions[sid]
	if st == nil {
		st = &sessionObsState{}
		s.sessions[sid] = st
	}
	return st
}

func (s *cardService) reconcileAllSessionsLocked(ctx context.Context) {
	seen := make(map[string]struct{}, len(s.sessions)+len(s.published))
	for sid := range s.sessions {
		seen[sid] = struct{}{}
	}
	for sid := range s.published {
		seen[sid] = struct{}{}
	}
	if len(seen) == 0 {
		return
	}
	ids := make([]string, 0, len(seen))
	for sid := range seen {
		ids = append(ids, sid)
	}
	slices.Sort(ids)
	now := s.now()
	for _, sid := range ids {
		s.reconcileSessionLocked(ctx, sid, now)
	}
}

func (s *cardService) reconcileSessionLocked(ctx context.Context, sid string, now time.Time) {
	if s.host == nil || sid == "" {
		return
	}
	spec, active := s.computeSessionMarkLocked(sid, now)
	if !active {
		if _, wasPublished := s.published[sid]; wasPublished {
			if err := s.clearRowMarkLocked(ctx, sid); err == nil {
				delete(s.published, sid)
			}
		}
		return
	}
	if prev, ok := s.published[sid]; ok && prev == spec {
		return
	}
	if err := s.publishRowMarkLocked(ctx, sid, spec); err == nil {
		s.published[sid] = spec
	}
}

func (s *cardService) computeSessionMarkLocked(sid string, now time.Time) (uischema.SessionMarkSpec, bool) {
	st := s.sessions[sid]
	if st != nil && st.archived {
		return uischema.SessionMarkSpec{}, false
	}
	snap, hasSnap := s.tracker.Snapshot(sid)
	txt := textsForLocale(s.locale)
	cfg := s.settings

	// 1. 待审批态优先级最高：琥珀色卡片 + 冻结耗时胶囊（开启 ShowTimer 时）+ 右侧问号图标。
	if st != nil && st.waitingCount > 0 {
		freezeNow := now
		if st.observedAtMs > 0 {
			freezeNow = time.UnixMilli(st.observedAtMs)
		}
		var fallbackStart time.Time
		if st.startedAtMs > 0 {
			fallbackStart = time.UnixMilli(st.startedAtMs)
		}
		dur := s.tracker.FreezeElapsed(sid, freezeNow, fallbackStart)
		spec := uischema.SessionMarkSpec{
			Tone:              uischema.ToneWarning,
			TrailingIcon:      "circle-help",
			TrailingTooltip:   txt.approvalTip,
			HideLeadingStatus: true,
			HideUpdatedAt:     true,
		}
		if cfg.EffectiveShowTimer() {
			spec.PillText = FormatElapsed(dur)
			spec.PillTooltip = txt.approvalTip
			spec.PillMono = true
		}
		return spec, true
	}

	// 2. 运行中会话保持宿主原生呼吸/旋转指示器，不覆盖卡片装饰。
	if (st != nil && st.running) || ((st == nil || !st.hasStatus) && hasSnap && snap.Running) {
		return uischema.SessionMarkSpec{}, false
	}

	// 3. 已完成卡片：未查看完成态，或用户关闭 ClearDoneOnView 后保留最近一次 completed 态。
	isUnreadDone := st != nil && st.done && !st.active
	isKeptDone := !cfg.EffectiveClearDoneOnView() &&
		((st != nil && st.done) || (hasSnap && !snap.Running && snap.Outcome == string(pluginapi.OutcomeCompleted)))
	if !isUnreadDone && !isKeptDone {
		return uischema.SessionMarkSpec{}, false
	}

	spec := uischema.SessionMarkSpec{
		Tone:              uischema.ToneSuccess,
		PillIcon:          "check",
		PillTooltip:       txt.doneUnreadTip,
		PillMono:          true,
		HideLeadingStatus: true,
		HideUpdatedAt:     true,
	}
	if cfg.EffectiveShowTimer() {
		if dur, ok := completedDuration(snap, hasSnap, st); ok {
			spec.PillText = FormatElapsed(dur)
		}
	}
	return spec, true
}

func completedDuration(snap TimingSnapshot, hasSnap bool, st *sessionObsState) (time.Duration, bool) {
	if hasSnap && snap.HasDuration {
		return snap.LastDuration, true
	}
	if st != nil && st.startedAtMs > 0 && st.finishedAtMs >= st.startedAtMs {
		return time.Duration(st.finishedAtMs-st.startedAtMs) * time.Millisecond, true
	}
	return 0, false
}

func (s *cardService) publishSettingsLocked(ctx context.Context, host *pluginsdk.Host) error {
	if host == nil {
		return nil
	}
	return s.publishDocLocked(ctx, host, settingsDocID, settingsDocID, buildSettingsDocument(s.locale, s.settings))
}

func (s *cardService) publishRowMarkLocked(ctx context.Context, sid string, spec uischema.SessionMarkSpec) error {
	doc := uischema.Document{
		SchemaVersion: uischema.SchemaVersion,
		Slot:          uischema.SlotSessionMark,
		ID:            rowDocumentID(sid),
		Priority:      pluginPriority,
		SessionMark:   spec.Clone(),
	}
	return s.publishDocLocked(ctx, s.host, rowSurfaceID(sid), string(uischema.SlotSessionMark), doc)
}

func (s *cardService) clearRowMarkLocked(ctx context.Context, sid string) error {
	// 因为宿主 uibatch 约定带 session:<sid>:<key> 作用域且 Disabled=true、无 Nodes 的文档为显式清空，
	// 所以此处发送 Disabled=true 空标记文档以立即删除旧记录并归还 MaxDocsPerPlugin 配额。
	doc := uischema.Document{
		SchemaVersion: uischema.SchemaVersion,
		Slot:          uischema.SlotSessionMark,
		ID:            rowDocumentID(sid),
		Priority:      pluginPriority,
		Disabled:      true,
		SessionMark:   &uischema.SessionMarkSpec{},
	}
	return s.publishDocLocked(ctx, s.host, rowSurfaceID(sid), string(uischema.SlotSessionMark), doc)
}

func (s *cardService) publishDocLocked(
	ctx context.Context,
	host *pluginsdk.Host,
	surfaceID, slotID string,
	doc uischema.Document,
) error {
	if host == nil {
		return nil
	}
	if err := doc.Validate(); err != nil {
		return err
	}
	rawDoc, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	if len(rawDoc) > uischema.MaxDocumentBytes {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "ui document exceeds 64 KiB limit")
	}
	s.revs[doc.ID]++
	rev := s.revs[doc.ID]
	return host.PublishUI(ctx, pluginapi.UIPublishBody{
		SurfaceID: surfaceID,
		SlotID:    slotID,
		Revision:  rev,
		Document:  rawDoc,
	})
}

func rowDocumentID(sessionID string) string {
	return "row:" + sessionID
}

func rowSurfaceID(sessionID string) string {
	scoped := "session:" + sessionID + ":row"
	if len(scoped) <= maxOpaqueSurfaceLen && !strings.ContainsAny(scoped, " \t\r\n") {
		return scoped
	}
	return rowDocumentID(sessionID)
}

func timeFromMsOrNow(ms int64, fallback time.Time) time.Time {
	if ms > 0 {
		return time.UnixMilli(ms)
	}
	if !fallback.IsZero() {
		return fallback
	}
	return time.Now()
}
