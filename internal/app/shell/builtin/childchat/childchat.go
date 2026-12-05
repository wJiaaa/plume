// Package childchat 提供面向子会话右侧面板（如 subagents 与 side-chat）的轻量原生聊天包装器。
// 本包直接复用 chat/transcript 与 chat/composer 的 pane.ModeChild 模式，零重复实现消息流与输入框渲染，
// 同时保持 panel 与 chat 垂直业务域的零横向依赖边界，严禁反向导入 plume/internal/app/shell。
package childchat

import (
	"sync"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/composer"
	"plume/internal/app/chat/transcript"
	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
	"plume/internal/ui/tokens/theme"
)

const defaultPaneID = "child-pane"

// Options 描述单帧渲染子会话聊天窗格的隔离标识、尺寸、只读模式、可选插槽、输入框占位文案与审批认领钩子。
type Options struct {
	PaneID            string
	SessionID         string
	Width             float32
	Height            float32
	ReadOnly          bool
	Popout            bool
	Placeholder       string
	HeaderSlot        func(c *ui.Context, p theme.Palette)
	EmptySlot         func(c *ui.Context, p theme.Palette)
	AboveComposerSlot func(c *ui.Context, p theme.Palette)
	ClaimApprovals    bool
	OnClaim           func(sessionID, owner string) func()
}

type paneEntry struct {
	pane         *pane.ChatPane
	app          *state.App
	claimedSID   string
	claimRelease func()
}

// ChildPane 管理按 PaneID 隔离的子会话 *pane.ChatPane 实例与审批认领生命周期。
// 零值可直接使用，适合由面板标签页或内置插件持有并在关闭/停用时调用 Release/ReleaseAll 回收。
type ChildPane struct {
	mu    sync.Mutex
	panes map[string]*paneEntry
}

// New 创建新的子会话聊天窗格包装器。
func New() *ChildPane {
	return &ChildPane{
		panes: map[string]*paneEntry{},
	}
}

func normalizePaneID(id string) string {
	if id == "" {
		return defaultPaneID
	}
	return id
}

func (cp *ChildPane) ensureEntry(paneID string) *paneEntry {
	id := normalizePaneID(paneID)
	cp.mu.Lock()
	defer cp.mu.Unlock()
	if cp.panes == nil {
		cp.panes = map[string]*paneEntry{}
	}
	entry, ok := cp.panes[id]
	if !ok || entry == nil {
		entry = &paneEntry{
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
	id := normalizePaneID(paneID)
	cp.mu.Lock()
	defer cp.mu.Unlock()
	if entry := cp.panes[id]; entry != nil {
		return entry.pane
	}
	return nil
}

// FocusComposer 将键盘焦点移至指定 PaneID 对应的子会话输入框。
func (cp *ChildPane) FocusComposer(c *ui.Context, paneID string) {
	if cp == nil || c == nil {
		return
	}
	if p := cp.Lookup(paneID); p != nil {
		p.Composer.InputHandle.Focus(c)
	}
}

// Release 释放指定 PaneID 的审批认领句柄并移除其缓存的 ChatPane 状态。
func (cp *ChildPane) Release(paneID string) {
	if cp == nil {
		return
	}
	id := normalizePaneID(paneID)
	cp.mu.Lock()
	entry := cp.panes[id]
	delete(cp.panes, id)
	var release func()
	var appRef *state.App
	if entry != nil {
		release = entry.claimRelease
		appRef = entry.app
		entry.claimRelease = nil
		entry.claimedSID = ""
	}
	cp.mu.Unlock()
	if appRef != nil && appRef.AnchorPaneID == id {
		appRef.ClearAnchorPane()
	}
	if release != nil {
		release()
	}
}

// ReleaseAll 释放全部子会话窗格的审批认领句柄并清空缓存（供插件 Deactivate 调用）。
func (cp *ChildPane) ReleaseAll() {
	if cp == nil {
		return
	}
	cp.mu.Lock()
	var releases []func()
	var anchorClears []*state.App
	for id, entry := range cp.panes {
		if entry != nil {
			if entry.app != nil && entry.app.AnchorPaneID == id {
				anchorClears = append(anchorClears, entry.app)
			}
			if entry.claimRelease != nil {
				releases = append(releases, entry.claimRelease)
				entry.claimRelease = nil
				entry.claimedSID = ""
			}
		}
		delete(cp.panes, id)
	}
	cp.mu.Unlock()
	for _, a := range anchorClears {
		a.ClearAnchorPane()
	}
	for _, fn := range releases {
		fn()
	}
}

func (cp *ChildPane) syncClaim(a *state.App, entry *paneEntry, paneID string, opts Options) {
	onClaim := opts.OnClaim
	if onClaim == nil && a != nil && a.AgentRuntime.ApprovalClaims != nil {
		onClaim = a.AgentRuntime.ApprovalClaims.Claim
	}
	wantClaim := opts.ClaimApprovals && opts.SessionID != "" && onClaim != nil

	cp.mu.Lock()
	curSID := entry.claimedSID
	curRelease := entry.claimRelease
	cp.mu.Unlock()

	if !wantClaim {
		if curRelease == nil {
			return
		}
		cp.mu.Lock()
		if entry.claimedSID == curSID {
			entry.claimedSID = ""
			entry.claimRelease = nil
		}
		cp.mu.Unlock()
		curRelease()
		return
	}

	if curSID == opts.SessionID && curRelease != nil {
		return
	}

	// 先认领新会话再释放旧句柄，避免审批认领引用计数在切换会话瞬间归零闪烁。
	newRelease := onClaim(opts.SessionID, paneID)
	cp.mu.Lock()
	oldRelease := entry.claimRelease
	entry.claimedSID = opts.SessionID
	entry.claimRelease = newRelease
	cp.mu.Unlock()
	if oldRelease != nil {
		oldRelease()
	}
}

// Build 以 pane.ModeChild 模式渲染子会话完整聊天区（含可选头部插槽、消息流、输入框上方插槽与富文本输入）。
func (cp *ChildPane) Build(a *state.App, c *ui.Context, p theme.Palette, opts Options) {
	if cp == nil || a == nil || c == nil {
		return
	}
	id := normalizePaneID(opts.PaneID)
	entry := cp.ensureEntry(id)
	cp.mu.Lock()
	entry.app = a
	cp.mu.Unlock()
	chatPane := entry.pane
	chatPane.Mode = pane.ModeChild
	chatPane.SessionID = opts.SessionID
	chatPane.Composer.PlaceholderOverride = opts.Placeholder
	if opts.Width > 0 {
		chatPane.StageW = opts.Width
	}
	cp.syncClaim(a, entry, id, opts)

	root := ui.Column(c.Key("childchat-root-" + id)).Background(p.Shell).Clip()
	if opts.Width > 0 {
		root.Width(opts.Width).Shrink(0)
	} else {
		root.Grow(1).MinWidth(0).FillWidth()
	}
	if opts.Height > 0 {
		root.Height(opts.Height).Shrink(0)
	} else {
		root.Grow(1).MinHeight(0).FillHeight()
	}
	if opts.Width <= 0 {
		if b := root.Bounds(); b.W > 0 {
			chatPane.StageW = b.W
		}
	}

	root.Children(func() {
		if opts.HeaderSlot != nil {
			ui.Column(chatPane.Key(c, "childchat-header")).FillWidth().Shrink(0).Children(func() {
				opts.HeaderSlot(c, p)
			})
		}

		// 默认读写模式且无额外空态或输入框上方插槽时直接委托 BuildChatPaneFor（完整复用拖放与 ModeChild 管线）。
		if !opts.ReadOnly && opts.EmptySlot == nil && opts.AboveComposerSlot == nil {
			ui.Row(chatPane.Key(c, "childchat-body")).Grow(1).MinHeight(0).FillWidth().AlignItems(ui.Stretch).Children(func() {
				transcript.BuildChatPaneFor(a, c, p, chatPane)
			})
			if !opts.Popout {
				a.RegisterVisibleChildPane(chatPane)
			}
			return
		}

		paneEl := ui.Column(chatPane.Key(c, "childchat-pane")).Grow(1).MinHeight(0).FillWidth().Background(p.Shell).Bind(&chatPane.PaneHandle)
		chatPane.PaneRect = paneEl.Bounds()
		modalOpen := a.Bus.HasModalBackdropOpen != nil && a.Bus.HasModalBackdropOpen()
		dragOver := false
		if !opts.ReadOnly {
			if !opts.Popout {
				a.RegisterVisibleChildPane(chatPane)
			}
			if !modalOpen {
				if files := paneEl.DroppedFiles(); len(files) > 0 {
					if a.Bus.AttachFilePathsFor != nil {
						a.Bus.AttachFilePathsFor(chatPane, files)
					} else if a.Bus.AttachFilePaths != nil {
						a.Bus.AttachFilePaths(files)
					}
				}
				dragOver = paneEl.FileDragOver()
			}
		}
		paneEl.Children(func() {
			sv := a.ViewForPane(chatPane)
			if sv != nil && !sv.Loading && len(sv.Messages) > 0 {
				transcript.BuildTranscriptFor(a, c, sv, chatPane, p)
			} else if opts.EmptySlot != nil && (sv == nil || !sv.Loading) {
				opts.EmptySlot(c, p)
			} else {
				ui.Box(chatPane.Key(c, "transcript-wrap")).Grow(1).MinHeight(0).FillWidth()
			}
			if opts.AboveComposerSlot != nil {
				ui.Column(chatPane.Key(c, "above-composer-slot")).FillWidth().Shrink(0).Children(func() {
					opts.AboveComposerSlot(c, p)
				})
			}
			if !opts.ReadOnly {
				composer.BuildComposerFor(a, c, p, chatPane)
			}
			if dragOver {
				transcript.BuildFileDropOverlay(c, chatPane.Key(c, "chat-drop-overlay"), p)
			}
		})
	})
}
