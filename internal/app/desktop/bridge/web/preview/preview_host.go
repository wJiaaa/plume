// preview_host.go 维护交互网页预览宿主的核心状态机、五元组 CallerPage 鉴权、
// 2s 一次性原生用户手势消费、快照创建/发布强门禁与离屏预检 Check；
// 通过 5 方法窄接口 SurfaceRegistry 访问宿主租约与表面注册表，严禁持有 Service 私有状态。
package preview

import (
	"context"
	"fmt"
	"maps"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"

	webpage "plume/internal/app/desktop/bridge/web/page"
	"plume/internal/app/desktop/bridge/web/preview/pagekit"
)

const (
	previewUserGestureWindow      = 2 * time.Second
	previewCheckCaptureTimeout    = 3 * time.Second
	previewCheckWinCaptureTimeout = 2 * time.Second
	previewSliceCaptureTimeout    = 5 * time.Second
	previewEvictCaptureTimeout    = 2 * time.Second
	previewCheckSettle            = 180 * time.Millisecond
	narrowCheckStep               = 30 * time.Millisecond
	narrowCheckTries              = 20

	previewMeasureJS = "window.__plumeMeasure ? window.__plumeMeasure() : ''"
)

// SurfaceRegistry 抽象宿主服务对插件租约、表面 MountSeq、工厂解析、面板判定与临时表面释放的最小事务契约。
type SurfaceRegistry interface {
	IsLeaseActive(webpage.Lease) bool
	EnsureSurfaceMountSeq(webpage.Lease, string, bool) uint64
	CurrentSurfaceMountSeq(webpage.Lease, string) uint64
	ResolveSurfaceFactory(webpage.Lease, string) (webpage.WebViewFactory, uint64)
	ReleaseTemporarySurface(webpage.PageBinding)
	IsPanelSurface(webpage.Lease, string) bool
}

// HostOptions 配置 PreviewHost 所需的窄依赖与回调（严禁反向传入 web.Service）。
type HostOptions struct {
	Registry           SurfaceRegistry
	Store              *PreviewStore
	LifeCtx            context.Context
	NewPreviewPage     func(ctx context.Context, req PageCreateRequest) (PageHandle, error)
	EnsureProtocols    func()
	DefaultNewWebView  webpage.WebViewFactory
	Now                func() time.Time
	ResolveSessionCWD  func(sessionID string) string
	OnPreviewPublished func(snap PreviewSnapshot)
	OnPreviewPage      func(sessionID, snapshotID string, ev PreviewPageEvent)
	PageTheme          func() pagekit.Theme
	DataDir            string
}

type boundPreviewPage struct {
	binding webpage.PageBinding
	isCheck bool
}

type previewSlot struct {
	wv        PageHandle
	binding   webpage.PageBinding
	lastTouch uint64
	creating  bool
}

type previewCardRuntime struct {
	seq               uint64
	snapshotID        string
	activeInChat      bool
	movedToPanel      bool
	checkingCount     int
	lastUserGestureAt time.Time
	chat              previewSlot
	panel             previewSlot
	posterPNG         []byte
	tweakValues       map[string]any
	tweakDirty        bool
	lastErr           string
	pageHeight        int // 网页在正文中自报的内容高度，0 表示还没量到
	fitHeight         int // 对话一屏能看到的高度，0 表示还不知道
}

func (rt *previewCardRuntime) slot(isPanel bool) *previewSlot {
	if isPanel {
		return &rt.panel
	}
	return &rt.chat
}

type previewHostState struct {
	disposed    bool
	gen         uint64
	nextCardSeq uint64
	touchSeq    uint64
	lastFit     int // 最近一次知道的对话一屏高度
	cards       map[string]previewCardRuntime
	boundPages  map[*mygo.Page]boundPreviewPage
}

func newPreviewHostState() *previewHostState {
	return &previewHostState{
		cards:      map[string]previewCardRuntime{},
		boundPages: map[*mygo.Page]boundPreviewPage{},
	}
}

func (s *previewHostState) clone() *previewHostState {
	out := &previewHostState{
		disposed:    s.disposed,
		gen:         s.gen,
		nextCardSeq: s.nextCardSeq,
		touchSeq:    s.touchSeq,
		lastFit:     s.lastFit,
		cards:       maps.Clone(s.cards),
		boundPages:  maps.Clone(s.boundPages),
	}
	if out.cards == nil {
		out.cards = map[string]previewCardRuntime{}
	}
	if out.boundPages == nil {
		out.boundPages = map[*mygo.Page]boundPreviewPage{}
	}
	return out
}

func (s *previewHostState) ensureCard(id string) previewCardRuntime {
	rt, ok := s.cards[id]
	if !ok {
		s.nextCardSeq++
		rt = previewCardRuntime{seq: s.nextCardSeq, snapshotID: id}
		s.cards[id] = rt
	}
	return rt
}

type evictedPreviewHandle struct {
	snapshotID string
	handle     PageHandle
}

// PreviewHost 无互斥锁管理交互网页的 Ephemeral 沙箱 WebView 池、五元组鉴权、预检、发布与 LRU 回收。
type PreviewHost struct {
	opts         HostOptions
	st           atomic.Pointer[previewHostState]
	temporarySeq atomic.Uint64
}

// NewPreviewHost 构造仅依赖 SurfaceRegistry 与窄回调的交互网页预览管理器。
func NewPreviewHost(opts HostOptions) *PreviewHost {
	h := &PreviewHost{opts: opts}
	h.st.Store(newPreviewHostState())
	return h
}

func (h *PreviewHost) now() time.Time {
	if h != nil && h.opts.Now != nil {
		return h.opts.Now()
	}
	return time.Now()
}

func (h *PreviewHost) loadState() *previewHostState {
	if cur := h.st.Load(); cur != nil {
		return cur
	}
	return newPreviewHostState()
}

func (h *PreviewHost) mutate(fn func(next *previewHostState) bool) {
	for {
		cur := h.st.Load()
		base := newPreviewHostState()
		if cur != nil {
			base = cur.clone()
		}
		if !fn(base) {
			return
		}
		if h.st.CompareAndSwap(cur, base) {
			return
		}
	}
}

// PoolStats 统计当前存活的对话流卡片 WebView 数与面板 WebView 数。
func (h *PreviewHost) PoolStats() PoolStats {
	st := h.loadState()
	stats := PoolStats{MaxChatCards: MaxActiveChatCardWebViews, MaxPanels: MaxActivePanelWebViews}
	for _, rt := range st.cards {
		if rt.chat.wv != nil && !rt.chat.wv.IsDestroyed() {
			stats.ActiveChatCards++
		}
		if rt.panel.wv != nil && !rt.panel.wv.IsDestroyed() {
			stats.ActivePanels++
		}
	}
	return stats
}

// IsMovedToPanel 报告指定预览快照当前是否处于右侧面板承载态。
func (h *PreviewHost) IsMovedToPanel(snapID string) bool {
	if h == nil {
		return false
	}
	rt, ok := h.loadState().cards[strings.TrimSpace(snapID)]
	return ok && rt.movedToPanel
}

// TweakDirty 报告指定预览快照是否存在尚未发送给模型的旋钮参数修改。
func (h *PreviewHost) TweakDirty(snapID string) bool {
	if h == nil {
		return false
	}
	rt, ok := h.loadState().cards[strings.TrimSpace(snapID)]
	return ok && rt.tweakDirty
}

// ClearTweakDirty 清除指定预览快照尚未发送的旋钮脏标记。
func (h *PreviewHost) ClearTweakDirty(snapID string) {
	if h == nil {
		return
	}
	id := strings.TrimSpace(snapID)
	if id == "" {
		return
	}
	h.mutate(func(next *previewHostState) bool {
		rt, ok := next.cards[id]
		if !ok || !rt.tweakDirty {
			return false
		}
		rt.tweakDirty = false
		next.cards[id] = rt
		return true
	})
}

// ResetTweaks 将指定预览快照的旋钮值重置为默认值、清零脏标记并下发给活跃预览页。
func (h *PreviewHost) ResetTweaks(snapID string, defaults map[string]any) {
	if h == nil {
		return
	}
	id := strings.TrimSpace(snapID)
	if id == "" {
		return
	}
	cp := maps.Clone(defaults)
	if cp == nil {
		cp = map[string]any{}
	}
	h.mutate(func(next *previewHostState) bool {
		rt := next.ensureCard(id)
		rt.tweakValues = maps.Clone(cp)
		rt.tweakDirty = false
		next.cards[id] = rt
		return true
	})
	h.ApplyTweaksToLiveWebView(id, cp)
}

// BindPage 将原生 *mygo.Page 与五元组强绑定（在 LoadURL 前调用，阻断首帧竞态 403）。
func (h *PreviewHost) BindPage(pg *mygo.Page, binding webpage.PageBinding, isCheck bool) {
	norm := binding.Normalize()
	if pg == nil || !norm.Valid() {
		return
	}
	h.mutate(func(next *previewHostState) bool {
		if next.disposed {
			return false
		}
		next.boundPages[pg] = boundPreviewPage{binding: norm, isCheck: isCheck}
		return true
	})
}

// UnbindPage 解除指定 *mygo.Page 的快照绑定。
func (h *PreviewHost) UnbindPage(pg *mygo.Page) {
	if pg == nil {
		return
	}
	h.mutate(func(next *previewHostState) bool {
		if _, ok := next.boundPages[pg]; !ok {
			return false
		}
		delete(next.boundPages, pg)
		return true
	})
}

// AuthorizeCallerPage 按五元组强校验请求来源 Page；forSend 为 true 时额外禁止预检页与预检中快照。
func (h *PreviewHost) AuthorizeCallerPage(snapID string, caller *mygo.Page, forSend bool) bool {
	id := strings.TrimSpace(snapID)
	if h == nil || h.opts.Registry == nil || h.opts.Store == nil || caller == nil || id == "" {
		return false
	}
	st := h.loadState()
	if st.disposed {
		return false
	}
	info, ok := st.boundPages[caller]
	if !ok {
		return false
	}
	b := info.binding
	if !b.Valid() || b.ResourceID != id || !h.opts.Registry.IsLeaseActive(b.Lease) {
		return false
	}
	if curSeq := h.opts.Registry.CurrentSurfaceMountSeq(b.Lease, b.SurfaceID); curSeq == 0 || curSeq != b.MountSeq {
		return false
	}
	snap, exists := h.opts.Store.Get(id)
	if !exists || snap.SessionID != b.SessionID {
		return false
	}
	if forSend {
		if info.isCheck {
			return false
		}
		if rt, exists := st.cards[id]; exists && rt.checkingCount > 0 {
			return false
		}
	}
	return true
}

// MarkUserGesture 记录指定预览快照的当前原生用户手势时间。
func (h *PreviewHost) MarkUserGesture(snapID string) {
	h.MarkUserGestureAt(snapID, h.now())
}

// MarkUserGestureAt 按指定时间记录真实用户手势。
func (h *PreviewHost) MarkUserGestureAt(snapID string, at time.Time) {
	id := strings.TrimSpace(snapID)
	if id == "" {
		return
	}
	h.mutate(func(next *previewHostState) bool {
		rt := next.ensureCard(id)
		rt.lastUserGestureAt = at
		next.cards[id] = rt
		return true
	})
}

// ConsumeRecentUserGesture 原子校验并一次性消费 2s 窗口内的原生手势。
func (h *PreviewHost) ConsumeRecentUserGesture(snapID string, now time.Time) bool {
	id := strings.TrimSpace(snapID)
	if id == "" {
		return false
	}
	ok := false
	h.mutate(func(next *previewHostState) bool {
		ok = false
		rt, exists := next.cards[id]
		if !exists || rt.checkingCount > 0 || rt.lastUserGestureAt.IsZero() {
			return false
		}
		elapsed := now.Sub(rt.lastUserGestureAt)
		if elapsed < 0 {
			return false
		}
		rt.lastUserGestureAt = time.Time{}
		next.cards[id] = rt
		ok = elapsed <= previewUserGestureWindow
		return true
	})
	return ok
}

// BeginCheck 递增快照的离屏预检计数（预检期间绝对禁止 plume.send）。
func (h *PreviewHost) BeginCheck(snapID string) { h.adjustCheckCount(snapID, 1) }

// EndCheck 递减快照的离屏预检计数。
func (h *PreviewHost) EndCheck(snapID string) { h.adjustCheckCount(snapID, -1) }

func (h *PreviewHost) adjustCheckCount(snapID string, delta int) {
	id := strings.TrimSpace(snapID)
	if id == "" {
		return
	}
	h.mutate(func(next *previewHostState) bool {
		rt := next.ensureCard(id)
		if rt.checkingCount+delta < 0 {
			return false
		}
		rt.checkingCount += delta
		next.cards[id] = rt
		return true
	})
}

// CreateOrUpdate 创建或更新预览快照，支持 check:true 离屏预检与无异常凭 ID 发布门禁。
func (h *PreviewHost) CreateOrUpdate(ctx context.Context, lease webpage.Lease, req PreviewCreateRequest) (PreviewSnapshot, *PreviewCheckResult, error) {
	sid := webpage.NormalizeSessionID(req.SessionID)
	hasSource := strings.TrimSpace(req.HTML) != "" || len(req.Files) > 0 || strings.TrimSpace(req.Path) != ""
	id := strings.TrimSpace(req.ID)
	if id != "" {
		if err := ValidateSnapshotID(id); err != nil {
			return PreviewSnapshot{}, nil, err
		}
	}
	if !req.Check && !hasSource {
		return h.publishByID(sid, id, req)
	}
	snap, err := h.buildSnapshot(sid, id, req, hasSource)
	if err != nil {
		return PreviewSnapshot{}, nil, err
	}
	// 不论模型有没有要求检查，都先在看不见的窗口里按正文宽度画一遍；有毛病就退回给模型，不展示给用户。
	snap.Published = false
	savedPre, err := h.opts.Store.Upsert(snap)
	if err != nil {
		return PreviewSnapshot{}, nil, err
	}
	res, err := h.Check(ctx, lease, savedPre)
	if err != nil {
		return PreviewSnapshot{}, nil, err
	}
	saved, err := h.opts.Store.RecordCheckResult(savedPre.ID, res.OK(), res.AllErrors(), res.Height)
	if err == nil && res.Text != "" {
		saved, err = h.opts.Store.updateSnapshotByID(saved.ID, func(cp *PreviewSnapshot) { cp.Text = res.Text })
	}
	if err != nil || req.Check || !res.OK() {
		return saved, &res, err
	}
	saved, _, err = h.publishByID(sid, saved.ID, PreviewCreateRequest{})
	return saved, &res, err
}

func (h *PreviewHost) publishByID(sid, id string, req PreviewCreateRequest) (PreviewSnapshot, *PreviewCheckResult, error) {
	if id == "" {
		return PreviewSnapshot{}, nil, ErrInvalidSource
	}
	snap, ok := h.opts.Store.Get(id)
	if !ok || snap.SessionID != sid {
		return PreviewSnapshot{}, nil, ErrSnapshotNotFound
	}
	if !snap.Checked || !snap.CheckedOK {
		return PreviewSnapshot{}, nil, ErrPublishUnchecked
	}
	if err := applyPreviewMetaOverrides(&snap, req); err != nil {
		return PreviewSnapshot{}, nil, err
	}
	snap.Published = true
	saved, err := h.opts.Store.Upsert(snap)
	if err == nil && h.opts.OnPreviewPublished != nil {
		h.opts.OnPreviewPublished(saved)
	}
	return saved, nil, err
}

func applyPreviewMetaOverrides(snap *PreviewSnapshot, req PreviewCreateRequest) error {
	if strings.TrimSpace(req.Title) != "" {
		snap.Title = strings.TrimSpace(req.Title)
	}
	if req.Height > 0 {
		snap.Height = clampPreviewHeight(req.Height)
	}
	if len(req.State) > 0 {
		normState, err := ValidateStateJSON(req.State)
		if err != nil {
			return err
		}
		snap.State = normState
	}
	return nil
}

func (h *PreviewHost) buildSnapshot(sid, id string, req PreviewCreateRequest, hasSource bool) (PreviewSnapshot, error) {
	snap := PreviewSnapshot{ID: id, SessionID: sid}
	if id != "" {
		if existing, ok := h.opts.Store.Get(id); ok {
			if existing.SessionID != sid {
				return PreviewSnapshot{}, ErrSnapshotNotFound
			}
			snap = existing
		}
	}
	if err := applyPreviewMetaOverrides(&snap, req); err != nil {
		return PreviewSnapshot{}, err
	}
	if !hasSource {
		if snap.SourceKind == "" {
			return PreviewSnapshot{}, ErrInvalidSource
		}
		return snap, nil
	}
	srcCount := 0
	if strings.TrimSpace(req.HTML) != "" {
		srcCount++
	}
	if len(req.Files) > 0 {
		srcCount++
	}
	if strings.TrimSpace(req.Path) != "" {
		srcCount++
	}
	if srcCount > 1 {
		return PreviewSnapshot{}, fmt.Errorf("preview: specify only one of html, files, or path")
	}
	snap.Checked = false
	snap.CheckedOK = false
	snap.LastCheckErrors = nil
	snap.HTML = ""
	snap.Files = nil
	snap.LocalPath = ""
	switch {
	case strings.TrimSpace(req.HTML) != "":
		snap.SourceKind = SourceHTML
		snap.HTML = req.HTML
	case len(req.Files) > 0:
		cleanFiles, err := SanitizeVirtualFiles(req.Files)
		if err != nil {
			return PreviewSnapshot{}, err
		}
		snap.SourceKind = SourceFiles
		snap.Files = cleanFiles
	case strings.TrimSpace(req.Path) != "":
		cwd := req.CWD
		if strings.TrimSpace(cwd) == "" && h.opts.ResolveSessionCWD != nil {
			cwd = h.opts.ResolveSessionCWD(sid)
		}
		realPath, allowedRoots, err := webpage.ValidateLocalHTMLPathWithRoots(req.Path, cwd, h.opts.DataDir, req.ExtraRoots)
		if err != nil {
			return PreviewSnapshot{}, err
		}
		snap.SourceKind = SourceLocalPath
		snap.LocalPath = realPath
		snap.AllowedRoots = allowedRoots
	}
	return snap, nil
}

// 同一快照的并发预检和截图各自占用独立表面，避免先完成者撤销另一页的协议授权。
func (h *PreviewHost) temporaryBinding(lease webpage.Lease, snap PreviewSnapshot, prefix string) webpage.PageBinding {
	if h.opts.Registry == nil {
		return webpage.PageBinding{}
	}
	surfaceID := fmt.Sprintf("%s%s:%d", prefix, snap.ID, h.temporarySeq.Add(1))
	return webpage.PageBinding{
		Lease: lease.Normalize(), SessionID: webpage.NormalizeSessionID(snap.SessionID),
		ResourceID: snap.ID, SurfaceID: surfaceID, MountSeq: h.opts.Registry.EnsureSurfaceMountSeq(lease, surfaceID, false),
	}
}

// Check 在临时 Ephemeral 沙箱 WebView 中离屏预检快照。
func (h *PreviewHost) Check(ctx context.Context, lease webpage.Lease, snap PreviewSnapshot) (PreviewCheckResult, error) {
	h.BeginCheck(snap.ID)
	defer h.EndCheck(snap.ID)

	binding := h.temporaryBinding(lease, snap, "preview-check:")
	if binding.MountSeq == 0 {
		return PreviewCheckResult{}, webpage.ErrLeaseRevoked
	}
	defer h.opts.Registry.ReleaseTemporarySurface(binding)
	wv, err := h.createSandboxedHandleAndWait(ctx, binding, true, h.opts.DefaultNewWebView)
	if err != nil {
		return PreviewCheckResult{}, err
	}
	if wv == nil {
		return PreviewCheckResult{Height: max(snap.Height, 320), Width: pagekit.CheckWidth}, nil
	}
	defer h.destroyHandle(wv)

	res := PreviewCheckResult{Height: max(snap.Height, 320), Width: pagekit.CheckWidth}
	if wv.Page() != nil {
		// 等脚本把首屏画完再量；看不见的窗口里动画帧不会持续触发，只能按时间等。
		settle := time.NewTimer(previewCheckSettle)
		defer settle.Stop()
		select {
		case <-ctx.Done():
			return PreviewCheckResult{}, ctx.Err()
		case <-settle.C:
		}
	}
	if val, evalErr := wv.EvalContext(ctx, previewMeasureJS); evalErr == nil {
		if m, ok := pagekit.ParseMeasure(val); ok {
			if m.Width > 0 {
				res.Width = m.Width
			}
			if h := max(m.ContentHeight, 0); h > 0 {
				res.Height = h
			} else if m.Height > 0 {
				res.Height = m.Height
			}
			res.Exceptions, res.ConsoleErrors = m.Exceptions, m.ConsoleErrors
			res.LayoutIssues, res.Text = m.LayoutIssues(), m.Text
		}
	}
	capTimeout := previewCheckCaptureTimeout
	if runtime.GOOS == "windows" {
		capTimeout = previewCheckWinCaptureTimeout
	}
	capGate := wv.CaptureGate()
	if capGate == nil {
		capGate = &webpage.CaptureGate{}
	}
	if shot, cErr := capGate.Run(ctx, capTimeout, wv.CapturePage); cErr == nil && len(shot) > 0 {
		res.ScreenshotPNG = pagekit.FlattenPNG(shot, h.theme().Page)
		h.StorePoster(snap.ID, res.ScreenshotPNG)
	}
	if len(res.LayoutIssues) == 0 {
		res.LayoutIssues = narrowLayoutIssues(ctx, wv)
	}
	return res, nil
}

func clampPreviewHeight(h int) int {
	if h < 120 {
		return 120
	}
	if h > 2400 {
		return 2400
	}
	return h
}

// narrowLayoutIssues 把检查窗口收到侧栏宽度再量一次，报告只在窄处出现的版面毛病；换不了宽度时不判断。
func narrowLayoutIssues(ctx context.Context, wv PageHandle) []string {
	r, ok := wv.(interface{ Resize(width int) bool })
	if !ok || !r.Resize(pagekit.NarrowWidth) {
		return nil
	}
	tick := time.NewTicker(narrowCheckStep)
	defer tick.Stop()
	for range narrowCheckTries {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
		val, err := wv.EvalContext(ctx, previewMeasureJS)
		if err != nil {
			return nil
		}
		if m, ok := pagekit.ParseMeasure(val); ok && m.ViewportWidth == pagekit.NarrowWidth {
			return m.LayoutIssues()
		}
	}
	return nil
}
