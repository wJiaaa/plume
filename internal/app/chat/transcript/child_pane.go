// child_pane.go 提供面向子会话嵌入式面板（如 subagents、side-chat 与只读观测视图）的通用原生聊天窗格组件。
// 核心入口为 NewChildPane、ChildPane.Build 与 BuildChildMarkdown，直接复用 ModeChild 消息流、输入与拖放管线。
// 插件页（拍档群聊）借 BuildSessionTurnTools、BuildSentAttachments 与 BuildSessionRequests 复用主对话的工具卡、附件和请求卡。
package transcript

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/composer"
	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/state"
	stateoverlay "plume/internal/app/state/interaction/overlay"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/llm"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/theme"
)

const defaultChildPaneID = "child-pane"

// ChildPaneOptions 描述嵌入式子会话聊天窗格的隔离标识、尺寸、读写/插话模式、可选插槽与审批认领钩子。
type ChildPaneOptions struct {
	PaneID             string
	SessionID          string
	Width              float32
	Height             float32
	ReadOnly           bool
	SteerMode          bool
	ComposerDisabled   bool
	ReadOnlyModelBadge bool
	ModelBadgeTip      string
	HidePermission     bool
	Popout             bool
	Placeholder        string
	HeaderSlot         func()
	EmptySlot          func()
	AboveComposerSlot  func()
	RenderFirstUserMsg func(msgText string, msgID int, maxW float32) bool
	RenderTurnFooter   func(maxW float32)
	FilterReplyText    func(msgID int, isLastReply bool, text string) string
	// UserText 非 nil 时改写用户消息显示的正文（气泡、复制与问题导航），见 pane.ChildHooks.UserText。
	UserText func(text string) string
	// WaitingText 非 nil 时替换等用户回应期间运行行的默认说法，见 pane.ChildHooks.WaitingText。
	WaitingText    func() string
	ClaimApprovals bool
	OnClaim        func(sessionID, owner string) func()
	// Visible 可选绑定外层保活容器的可见性信号（nil 视为始终可见）；隐藏时自动释放审批认领与拖放登记。
	Visible func() bool
}

// childPaneEntry 记录单个嵌入式子会话窗格的隔离状态；仅持有窄子状态指针与窗格回收回调，不持有 *state.App。
type childPaneEntry struct {
	pane          *pane.ChatPane
	composer      *state.ComposerUIState
	windowForPane func(*pane.ChatPane) *state.WindowScope
	claimedSID    string
	claimRelease  func()
	regGen        uint64
}

// ChildPane 管理按 PaneID 隔离的子会话 *pane.ChatPane 实例与审批认领生命周期（主线程 UI 独占，零锁）。
// 零值可直接使用，适合由面板标签页或业务宿主持有并在关闭/停用时调用 Release/ReleaseAll 回收。
type ChildPane struct {
	host  *Host
	panes map[string]*childPaneEntry
}

// NewChildPane 创建新的嵌入式子会话聊天窗格包装器。
func NewChildPane(h *Host) *ChildPane {
	return &ChildPane{
		host:  h,
		panes: map[string]*childPaneEntry{},
	}
}

// BuildChildMarkdown 复用主会话当前主题渲染静态只读 Markdown 正文（供子会话任务简报与最终报告卡片使用）。
func BuildChildMarkdown(a *state.App, key, text string) {
	BuildStaticMarkdown(a, key, text)
}

// BuildSentAttachments 按主对话用户气泡的样子画一条消息随附的本机文件：图片是能点开看大图的缩略图，
// 其它文件是带类型图标的芯片，点开与主对话的已发附件相同（工作区文件、视频进预览）。供插件页的用户消息使用。
func BuildSentAttachments(a *state.App, h *Host, key, sessionID string, paths []string) {
	v := newView(a, h)
	pal := theme.Reader()
	readMsgs := localeMsgsReader()
	m := &statetranscript.ChatMessage{}
	var refs []llm.FileAttachment
	for _, path := range paths {
		name := filepath.Base(path)
		kind := kit.DetectAttachmentKind(name, "")
		if kind == kit.AttachmentKindImage {
			m.Images = append(m.Images, llm.Content{Type: "image", Name: name, Path: path, SourcePath: path})
			continue
		}
		refs = append(refs, llm.FileAttachment{Name: name, Label: name, Path: path, Kind: string(kind)})
	}
	sent := kit.ResolveSentAttachments(m.Images, refs, "", ui.Untrack(readMsgs))
	lbImages := make([]stateoverlay.LightboxImage, 0, len(m.Images))
	for _, img := range m.Images {
		lbImages = append(lbImages, stateoverlay.LightboxImage{Title: img.Name, Path: img.Path, FromBubble: true})
	}
	ui.Column().Key(key).Style(s.Align(s.End), s.MaxWidth(s.Percent(100))).Children(func() {
		v.buildUserBubbleImagesFor(nil, m, sent, lbImages, readMsgs, pal, nil)
		v.buildSentFileChips(key, sessionID, sent)
	})
}

func (a *view) buildSentFileChips(key, sessionID string, sent []kit.SentAttachment) {
	hasVideoThumbs := a != nil && a.host != nil && a.host.Markdown != nil && a.host.Markdown.VideoThumbState != nil
	segs := make([]display.InlineChipSegment, 0, len(sent))
	for i, file := range sent {
		if file.IsImage {
			continue
		}
		if hasVideoThumbs && file.Kind == kit.AttachmentKindVideo && strings.TrimSpace(file.Path) != "" {
			continue
		}
		ic, iconColFn := kit.AttachmentIconAndColor(file.Name, file.Kind)
		segs = append(segs, display.InlineChipSegment{Chip: &display.InlineChipItem{
			Key: fmt.Sprintf("%s-chip-%d", key, i), Label: file.Label, Icon: ic, IconColor: iconColFn,
			OnClick: func() { composer.OpenSentAttachmentTargetFor(a.app, a.host.Composer, sessionID, file, nil) },
		}})
	}
	if len(segs) == 0 {
		return
	}
	display.InlineChipParagraph(display.InlineChipParagraphSpec{
		Key: key + "-chips", FontSize: 14, LineHeight: 24.0 / 14.0, MaxChipW: 240, Segments: segs,
	})
}

// BuildSessionTurnTools 用主对话的工具卡片渲染会话里一轮的工具调用，随回复推进实时更新，供插件原生视图在消息流里
// 展示成员做了什么；分组规则、键与流式动画都和主对话一致。from、to 是这一轮的起止时间（Unix 毫秒），规则见 turnSpan。
// 会话还没载入、或窗内找不到这一轮时不渲染。
func BuildSessionTurnTools(a *state.App, h *Host, key, sessionID string, from, to int64) {
	if a == nil || sessionID == "" {
		return
	}
	var toolsHost *chattools.Host
	if h != nil {
		toolsHost = h.Tools
	}
	ui.DynamicOn(func() *state.SessionView {
		_ = a.WatchViewsRev()
		return a.Views[sessionID]
	}, func(view *state.SessionView) {
		if view == nil {
			return
		}
		snap := ui.NewMemoFunc(func() turnToolSnap {
			if sig := a.ViewSignal(sessionID, view); sig != nil {
				_, _ = sig.WatchMessages(), sig.WatchRunning()
			}
			return turnToolGroups(view, a.IsRunning(sessionID), from, to)
		}, nil)
		keys := ui.NewMemoFunc(func() []string { return snap.Get().keys }, slices.Equal)
		ui.Column().Key(key).Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
			ui.For(keys, func(gk string) string { return gk }, func(gk string) {
				chattools.BuildToolGroupForLive(a, toolsHost, view, nil, gk,
					func() []statetranscript.ToolGroupMember { return snap.Get().groups[gk].Members },
					func() bool { return snap.Get().groups[gk].TailLive },
				)
			})
		})
	})
}

// SessionRequestsSpec 描述插件页里一组会话的请求卡怎么排、怎么标来源，字段含义见 chattools.SessionRequestsSpec。
type SessionRequestsSpec = chattools.SessionRequestsSpec

// BuildSessionRequests 在插件原生视图里渲染主对话同款的请求卡（批准、提问、确认计划），让拍档群聊在输入框上方就地处理。
// 外壳的插件叶子包只能经由本包复用聊天域的卡片，所以在这里转一层。
func BuildSessionRequests(a *state.App, h *Host, spec SessionRequestsSpec) {
	var toolsHost *chattools.Host
	if h != nil {
		toolsHost = h.Tools
	}
	chattools.BuildSessionRequests(a, toolsHost, spec)
}

// SessionToolActivity 用主对话工具行的说法描述会话这一轮正在调用的工具（比如「正在读取 main.go」），供插件页在
// 「回复中」那一行显示当前动作，不露出内部工具名；没有进行中的工具调用时为空。
func SessionToolActivity(a *state.App, sessionID string) string {
	view := a.Views[sessionID]
	if view == nil {
		return ""
	}
	for i := len(view.Messages) - 1; i >= 0; i-- {
		m := view.Messages[i]
		if m == nil {
			continue
		}
		if m.Mine {
			break
		}
		for j := len(m.ToolCalls) - 1; j >= 0; j-- {
			if tc := m.ToolCalls[j]; tc != nil && !tc.Done {
				_ = tc.WatchDeltaRev()
				return chattools.FormatToolCallLabel(tc, true, a.SessionCWD(sessionID)).Text()
			}
		}
	}
	return ""
}

// turnToolSnap 是会话这一轮的工具分组：按出现先后的分组键，以及各组成员与是否仍在流式追加。
type turnToolSnap struct {
	keys   []string
	groups map[string]liveToolGroup
}

// turnToolGroups 只拿这一轮的消息分组，长会话流式输出时不必每次重排整段历史。只有最后一轮会随会话运行继续追加，
// 更早的轮次已经结束，卡片按收尾的样式显示。
func turnToolGroups(view *state.SessionView, running bool, from, to int64) turnToolSnap {
	out := turnToolSnap{groups: map[string]liveToolGroup{}}
	lo, hi, ok := turnSpan(view.Messages, from, to)
	if !ok {
		return out
	}
	running = running && hi == len(view.Messages)
	for _, it := range BuildTranscriptItems(view.Messages[lo:hi], running, false) {
		if it.Kind == statetranscript.ItemToolGroup {
			out.keys = append(out.keys, it.GroupKey)
			out.groups[it.GroupKey] = liveToolGroup{Members: it.GroupMembers, TailLive: it.SessionActive}
		}
	}
	return out
}

// turnSpan 返回一轮在消息列表里的范围 [lo, hi)，不含开头那条用户消息。from 为 0 时取最后一条用户消息之后的全部；
// 否则取开始时间落在 [from, to] 里的第一条用户消息，到窗后的下一条用户消息为止：窗内的插话仍算这一轮。
// 窗内没有用户消息（比如这次回复没来得及把输入发出去）时 ok 为 false，不能拿后面别的轮次充数。
func turnSpan(msgs []*statetranscript.ChatMessage, from, to int64) (lo, hi int, ok bool) {
	if from <= 0 {
		for i := len(msgs) - 1; i >= 0; i-- {
			if m := msgs[i]; m != nil && m.Mine {
				return i + 1, len(msgs), true
			}
		}
		return 0, len(msgs), true
	}
	lo = -1
	for i, m := range msgs {
		if m == nil || !m.Mine || m.CreatedAt.IsZero() {
			continue
		}
		at := m.CreatedAt.UnixMilli()
		inWindow := at >= from && (to <= 0 || at <= to)
		switch {
		case lo < 0 && inWindow:
			lo = i + 1
		case lo < 0 && at > from:
			return 0, 0, false
		case lo >= 0 && to > 0 && at > to:
			return lo, i, true
		}
	}
	if lo < 0 {
		return 0, 0, false
	}
	return lo, len(msgs), true
}

func normalizeChildPaneID(id string) string {
	if id == "" {
		return defaultChildPaneID
	}
	return id
}

func (cp *ChildPane) ensureEntry(paneID string) *childPaneEntry {
	id := normalizeChildPaneID(paneID)
	if cp.panes == nil {
		cp.panes = map[string]*childPaneEntry{}
	}
	entry, ok := cp.panes[id]
	if !ok || entry == nil {
		entry = &childPaneEntry{
			pane: pane.NewChatPane(id, pane.ModeChild),
		}
		cp.panes[id] = entry
	}
	if entry.pane == nil {
		entry.pane = pane.NewChatPane(id, pane.ModeChild)
	}
	entry.pane.ID = id
	entry.pane.Mode = pane.ModeChild
	return entry
}

// Pane 返回指定 PaneID 对应的隔离 *pane.ChatPane，不存在时按 ModeChild 惰性创建。
func (cp *ChildPane) Pane(paneID string) *pane.ChatPane {
	if cp == nil {
		return nil
	}
	return cp.ensureEntry(paneID).pane
}

// Lookup 只读查找已创建的子会话 *pane.ChatPane，不存在时返回 nil。
func (cp *ChildPane) Lookup(paneID string) *pane.ChatPane {
	if cp == nil {
		return nil
	}
	id := normalizeChildPaneID(paneID)
	if entry := cp.panes[id]; entry != nil {
		return entry.pane
	}
	return nil
}

// FocusComposer 将键盘焦点移至指定 PaneID 对应的子会话输入框。
func (cp *ChildPane) FocusComposer(paneID string) {
	if cp == nil {
		return
	}
	if p := cp.Lookup(paneID); p != nil && p.Composer.InputHandle != (ui.Element{}) {
		p.Composer.InputHandle.Focus()
	}
}

func unregisterVisibleChildPane(comp *state.ComposerUIState, target *pane.ChatPane) {
	if comp == nil || target == nil {
		return
	}
	comp.VisibleChildPanes = slices.DeleteFunc(comp.VisibleChildPanes, func(existing *pane.ChatPane) bool {
		return existing == target || (target.ID != "" && existing != nil && existing.ID == target.ID)
	})
}

// Release 释放指定 PaneID 的审批认领句柄、注销可见子窗格并移除其缓存的 ChatPane 状态。
func (cp *ChildPane) Release(paneID string) {
	if cp == nil {
		return
	}
	id := normalizeChildPaneID(paneID)
	entry := cp.panes[id]
	delete(cp.panes, id)
	if entry == nil {
		return
	}
	release := entry.claimRelease
	entry.claimRelease = nil
	entry.claimedSID = ""
	unregisterVisibleChildPane(entry.composer, entry.pane)
	if entry.windowForPane != nil {
		if win := entry.windowForPane(entry.pane); win != nil {
			win.DisposePane(id)
		}
	}
	if release != nil {
		release()
	}
}

// ReleaseAll 释放全部子会话窗格的审批认领句柄并清空缓存（供面板关闭或宿主停用时调用）。
func (cp *ChildPane) ReleaseAll() {
	if cp == nil {
		return
	}
	type paneDisposeTarget struct {
		win *state.WindowScope
		id  string
	}
	var releases []func()
	var disposeTargets []paneDisposeTarget
	for id, entry := range cp.panes {
		if entry != nil {
			unregisterVisibleChildPane(entry.composer, entry.pane)
			if entry.windowForPane != nil {
				if win := entry.windowForPane(entry.pane); win != nil {
					disposeTargets = append(disposeTargets, paneDisposeTarget{win: win, id: id})
				}
			}
			if entry.claimRelease != nil {
				releases = append(releases, entry.claimRelease)
				entry.claimRelease = nil
				entry.claimedSID = ""
			}
		}
		delete(cp.panes, id)
	}
	for _, tgt := range disposeTargets {
		tgt.win.DisposePane(tgt.id)
	}
	for _, fn := range releases {
		fn()
	}
}

func (cp *ChildPane) syncClaim(a *state.App, entry *childPaneEntry, paneID string, opts ChildPaneOptions) {
	onClaim := opts.OnClaim
	if onClaim == nil && a != nil && a.RT != nil && a.RT.Collab != nil && a.RT.Collab.ApprovalClaims != nil {
		onClaim = a.RT.Collab.ApprovalClaims.Claim
	}
	wantClaim := opts.ClaimApprovals && opts.SessionID != "" && onClaim != nil

	curSID := entry.claimedSID
	curRelease := entry.claimRelease

	if !wantClaim {
		if curRelease == nil {
			return
		}
		if entry.claimedSID == curSID {
			entry.claimedSID = ""
			entry.claimRelease = nil
		}
		curRelease()
		return
	}

	if curSID == opts.SessionID && curRelease != nil {
		return
	}

	// 因为审批认领按引用计数判定归属，所以必须先认领新会话再释放旧句柄，避免切换瞬间归零闪烁。
	newRelease := onClaim(opts.SessionID, paneID)
	oldRelease := entry.claimRelease
	entry.claimedSID = opts.SessionID
	entry.claimRelease = newRelease
	if oldRelease != nil {
		oldRelease()
	}
	// 非对话页底部的全局审批条按认领挑选要显示的审批，认领变了要让它重挑，免得同一条审批在窗格里和底部各出现一次。
	ui.Current().Post(func() { a.BumpApprovals() })
}

// Build 以 pane.ModeChild 模式渲染子会话完整聊天区（含可选头部插槽、消息流、输入框上方插槽、拖放与富文本输入）。
func (cp *ChildPane) Build(a *state.App, opts ChildPaneOptions) {
	if cp == nil || a == nil {
		return
	}
	id := normalizeChildPaneID(opts.PaneID)
	entry := cp.ensureEntry(id)
	entry.composer = &a.Composer
	entry.windowForPane = a.WindowForPane
	chatPane := entry.pane
	chatPane.Mode = pane.ModeChild
	prevSID := chatPane.SessionID
	if prevSID != opts.SessionID {
		// 切换子会话前先落存旧会话草稿，再为新绑定会话回填已保存的草稿（如划选提问写入的引用草稿）。
		if prevSID != "" {
			a.SavePaneDraft(chatPane)
		}
		chatPane.SessionID = opts.SessionID
		if opts.SessionID != "" {
			comp := chatPane.EnsureComposer()
			hasLocal := comp.Input != "" || len(comp.Attachments) > 0 || len(comp.Quotes) > 0
			if prevSID != "" || (!hasLocal && a.HasSessionDraft(opts.SessionID)) {
				a.RestorePaneDraft(chatPane)
			}
		}
	} else {
		chatPane.SessionID = opts.SessionID
	}
	if sid := opts.SessionID; sid != "" && a.Views[sid] == nil && cp.host != nil && cp.host.EnsureSessionLoaded != nil {
		loadFn := cp.host.EnsureSessionLoaded
		// 因为 ShowSession 会创建视图并通知对话域信号，所以放到下一拍执行，避免构建体内同步写信号。
		ui.Current().Post(func() {
			if a.Views[sid] == nil {
				loadFn(sid)
			}
		})
	}
	chatPane.Composer.PlaceholderOverride = opts.Placeholder
	chatPane.Child = pane.ChildHooks{
		ReadOnly:           opts.ReadOnly,
		SteerMode:          opts.SteerMode,
		ComposerDisabled:   opts.ComposerDisabled,
		ReadOnlyModelBadge: opts.ReadOnlyModelBadge,
		ModelBadgeTip:      opts.ModelBadgeTip,
		HidePermission:     opts.HidePermission,
		RenderFirstUserMsg: opts.RenderFirstUserMsg,
		RenderTurnFooter:   opts.RenderTurnFooter,
		FilterReplyText:    opts.FilterReplyText,
		UserText:           opts.UserText,
		WaitingText:        opts.WaitingText,
	}
	if opts.Width > 0 {
		// 因为构建体内同步写既有信号会触发 OwnedWrites，所以仅在首次构造时直接落值，已有信号改由 c.Post 同步。
		if chatPane.StageWSig == nil {
			chatPane.StageW = opts.Width
		} else if diff := chatPane.StageWSig.Peek() - opts.Width; diff > 0.5 || diff < -0.5 {
			chatPane.StageW = opts.Width
			w := opts.Width
			ui.Current().Post(func() { chatPane.SetStageW(w) })
		}
	}
	canWrite := !opts.ReadOnly && !opts.ComposerDisabled
	cp.bindVisibilityAndClaim(a, entry, id, chatPane, opts, canWrite)

	rootAttrs := []s.Attr{s.Background(s.Palette.Background), s.Overflow(s.Clip)}
	// 因为停靠面板与弹出窗由外层容器掌宽，所以仅在显式定宽高时锁定尺寸，避免单帧滞后引发裁切或右侧空缝。
	if opts.Width > 0 && opts.Height > 0 {
		rootAttrs = append(rootAttrs, s.Width(opts.Width), s.NoShrink(true))
	} else {
		rootAttrs = append(rootAttrs, s.Grow(1), s.MinWidth(0), s.Width(s.Fill))
	}
	if opts.Height > 0 {
		rootAttrs = append(rootAttrs, s.Height(opts.Height), s.NoShrink(true))
	} else {
		rootAttrs = append(rootAttrs, s.Grow(1), s.MinHeight(0), s.Height(s.Fill))
	}
	root := ui.Column().Key("childchat-root-" + id).Style(rootAttrs...)
	if opts.Width <= 0 {
		ui.AfterFrame(func() {
			if root.Valid() {
				if rect := root.Bounds(); rect.W > 0 {
					// 通过 SetStageW 同步响应式信号（含 0.5px 防抖，稳态零写入），避免拖拽调宽后下游仍读旧 StageW。
					chatPane.SetStageW(rect.W)
				}
			}
		})
	}

	root.Children(func() {
		if opts.HeaderSlot != nil {
			ui.Column().Key(chatPane.ScopedKey("childchat-header")).Style(s.Width(s.Fill), s.NoShrink(true)).Children(func() {
				opts.HeaderSlot()
			})
		}

		// 默认读写模式且无额外空态或输入框上方插槽时直接委托 BuildChatPaneFor（完整复用拖放与 ModeChild 管线）。
		if canWrite && opts.EmptySlot == nil && opts.AboveComposerSlot == nil {
			ui.Row().Key(chatPane.ScopedKey("childchat-body")).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Stretch)).Children(func() {
				BuildChatPaneFor(a, cp.host, chatPane)
			})
			return
		}

		cp.buildCustomChildPaneBody(a, chatPane, opts, canWrite)
	})
}

func (cp *ChildPane) buildCustomChildPaneBody(
	a *state.App,
	chatPane *pane.ChatPane,
	opts ChildPaneOptions,
	canWrite bool,
) {
	dragOver := ui.NewSignal(false)
	isModalOpen := func() bool {
		return cp.host != nil && cp.host.OverlayState != nil && cp.host.OverlayState.HasModalBackdropOpen()
	}
	paneEl := ui.Column().Key(chatPane.ScopedKey("childchat-pane")).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Background(s.Palette.Background))
	chatPane.PaneHandle = paneEl
	chatPane.InitApprovalHost(false, false)
	ui.AfterFrame(func() {
		if paneEl.Valid() {
			chatPane.PaneRect = paneEl.Bounds()
		}
	})
	if canWrite {
		paneEl.OnFileDragOver(func(over bool) {
			dragOver.Set(over && !isModalOpen())
		}).OnFileDrop(func(files []string) {
			dragOver.Set(false)
			if isModalOpen() || len(files) == 0 {
				return
			}
			if cp.host != nil && cp.host.AttachFilePaths != nil {
				cp.host.AttachFilePaths(chatPane, files)
			}
		})
	}

	bodyMode := ui.NewMemo(func() int {
		_, _ = a.WatchViewsRev(), a.SidebarSignals().WatchSessions()
		sv := a.ViewForPane(chatPane)
		if sig := a.ViewSignal(chatPane.SessionID, sv); sig != nil {
			_, _ = sig.WatchMessages(), sig.WatchRunning()
		}
		if sv != nil && !sv.Loading && len(sv.Messages) > 0 {
			return 2
		}
		if opts.EmptySlot != nil && (sv == nil || !sv.Loading) {
			if sv == nil && cp.host != nil && cp.host.EnsureSessionLoaded != nil {
				if sum, ok := a.FindSession(chatPane.SessionID); ok && sum.MessageCount > 0 {
					return 0
				}
			}
			return 1
		}
		return 0
	})
	paneEl.Children(func() {
		ui.DynamicOn(bodyMode.Get, func(mode int) {
			switch mode {
			case 2:
				if sv := a.ViewForPane(chatPane); sv != nil {
					BuildTranscriptFor(a, cp.host, sv, chatPane)
				}
			case 1:
				opts.EmptySlot()
			default:
				ui.Box().Key(chatPane.ScopedKey("transcript-wrap")).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
			}
		})
		if opts.AboveComposerSlot != nil {
			ui.Column().Key(chatPane.ScopedKey("above-composer-slot")).Style(s.Width(s.Fill), s.NoShrink(true)).Children(func() {
				opts.AboveComposerSlot()
			})
		}
		if !opts.ReadOnly {
			var compHost *composer.Host
			if cp.host != nil {
				compHost = cp.host.Composer
			}
			composer.BuildComposerFor(a, compHost, chatPane)
		} else if opts.ClaimApprovals && cp.host != nil {
			// 只读窗格认领了这个会话的审批，就得能在这里当场批准或拒绝：没有输入框，审批卡单独放在底部。
			ui.Column().Key(chatPane.ScopedKey("readonly-approval")).Style(
				s.Width(s.Fill), s.NoShrink(true), s.Padding(0, theme.Space12, theme.Space12, theme.Space12),
			).Children(func() { chattools.BuildApprovalBannerFor(a, cp.host.Tools, chatPane) })
		}
		ui.Show(dragOver, func() {
			BuildFileDropOverlay(chatPane.ScopedKey("chat-drop-overlay"))
		})
	})
}
