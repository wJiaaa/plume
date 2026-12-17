// bots_deps.go 为 Bots（plume.bots）原生页面与左栏装配宿主依赖：动物头像位图、私聊会话状态快照、
// 只认 Bots 独立会话的私聊窗格、与输入框同一路径的模型切换，以及全局权限档位。
package collab

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	chattranscript "plume/internal/app/chat/transcript"
	"plume/internal/app/state"
	viewsbots "plume/internal/app/state/extensions/views/collab/bots"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/infra/assets"
	"plume/internal/ui/engines/pluginsurface"
)

const (
	botsPreviewMaxRunes = 120
	botsStoreLookup     = 250 * time.Millisecond
)

// botAvatar 按键返回解码后的头像位图并缓存；未知键缓存 nil。只在 UI 主线程调用。
func (h *Host) botAvatar(key string) *ui.Bitmap {
	if bmp, ok := h.botAvatars[key]; ok {
		return bmp
	}
	var bmp *ui.Bitmap
	if raw, ok := assets.AnimalAvatarPNG(key); ok {
		if decoded, err := ui.DecodeBitmap(raw); err == nil {
			bmp = decoded
		}
	}
	if h.botAvatars == nil {
		h.botAvatars = map[string]*ui.Bitmap{}
	}
	h.botAvatars[key] = bmp
	return bmp
}

// NewBotsSidebarDeps 为 Bots 左栏构造只读依赖：头像、会话状态与全局权限。
func (h *Host) NewBotsSidebarDeps() viewsbots.Deps {
	deps := viewsbots.Deps{AvatarKeys: assets.AnimalAvatarKeys()}
	if h == nil || h.app == nil {
		return deps
	}
	a := h.app
	deps.Avatar = h.botAvatar
	deps.SessionMeta = func(sessionID string) viewsbots.SessionMeta { return botSessionMeta(a, sessionID) }
	deps.GlobalPermission = func() string {
		_ = a.Signals.Signal(kit.DomainSettings).Get()
		return string(a.Prefs.ResolvedPermissionMode())
	}
	return deps
}

// NewBotsViewDeps 为 Bots 主页构造依赖，私聊窗格随页面卸载回收。须在 UI 主线程的视图构建体内调用。
func (h *Host) NewBotsViewDeps(v pluginsurface.View) viewsbots.Deps {
	deps := h.NewBotsSidebarDeps()
	if h == nil || h.app == nil || h.transcript == nil {
		return deps
	}
	a := h.app
	cp := chattranscript.NewChildPane(h.transcript)
	ui.OnCleanup(cp.ReleaseAll)
	paneID := "bots-chat|" + cmp.Or(strings.TrimSpace(v.SurfaceID), strings.TrimSpace(v.PaneID), strings.TrimSpace(v.WindowID))
	deps.BuildChat = func(spec viewsbots.ChatSpec) {
		sid := strings.TrimSpace(spec.SessionID)
		ui.DynamicOn(func() bool {
			_ = a.Signals.Signal(kit.DomainSidebar).Get()
			return botsOwnsSession(a, v.PluginID, sid)
		}, func(owned bool) {
			if !owned {
				if spec.Unavailable != nil {
					spec.Unavailable()
				}
				return
			}
			cp.Build(a, chattranscript.ChildPaneOptions{
				PaneID: paneID, SessionID: sid, Popout: v.Popout, Placeholder: spec.Placeholder,
				EmptySlot: spec.EmptySlot, ClaimApprovals: true,
			})
		})
	}
	render := h.newPickerRenderer(v)
	deps.ModelPicker = func(o viewsbots.ModelPickerOptions) {
		render(pickerReq{
			key: o.Key, selected: o.Selected, width: o.Width,
			followDefaultLabel: o.FollowDefaultLabel, disabled: o.Disabled, onSelect: o.OnSelect,
		})
	}
	deps.SetSessionModel = func(sessionID, modelID string) {
		h.setBotSessionModel(cp.Lookup(paneID), sessionID, modelID)
	}
	return deps
}

// setBotSessionModel 经输入框模型菜单的同一入口切换会话模型，执行引擎锁与重发确认等规则只在那里维护。
// 私聊窗格尚未建立或已换绑别的会话时不做任何事。
func (h *Host) setBotSessionModel(pane *state.ChatPane, sessionID, modelID string) {
	a := h.app
	if a == nil || h.deps.ChooseModelForPane == nil || pane == nil || pane.SessionID != sessionID {
		return
	}
	idx := slices.IndexFunc(a.Models, func(m state.ComposerModel) bool { return m.Id == modelID })
	if idx < 0 {
		return
	}
	h.deps.ChooseModelForPane(pane, idx)
}

// botsOwnsSession 校验会话确实是 Bots 的独立会话：归属渲染本视图的插件（与宿主的会话归属口径一致）、
// 没有父会话、未归档。内存里还没有时回查存储，校验通过后才补载摘要与视图，失败时不写任何状态。
func botsOwnsSession(a *state.App, ownerPluginID, sessionID string) bool {
	sid, owner := strings.TrimSpace(sessionID), strings.TrimSpace(ownerPluginID)
	if a == nil || sid == "" || owner == "" {
		return false
	}
	if existing := a.Views[sid]; existing != nil && existing.Disposed {
		return false
	}
	sum, ok := a.FindSession(sid)
	fromStore := false
	if !ok && a.RT != nil && a.RT.Data != nil && a.RT.Data.Store != nil {
		ctx, cancel := context.WithTimeout(context.Background(), botsStoreLookup)
		got, err := a.RT.Data.Store.Get(ctx, sid)
		cancel()
		if err == nil {
			sum, ok, fromStore = got, true, true
		}
	}
	if !ok || sum.Archived || strings.TrimSpace(sum.ParentSessionID) != "" ||
		!strings.EqualFold(strings.TrimSpace(sum.Owner), owner) {
		return false
	}
	if fromStore {
		if view, _ := a.EnsureSessionView(sum.ID); view == nil {
			return false
		}
		a.InsertSessionSummary(sum, 0)
	}
	return true
}

// botSessionMeta 读取私聊会话的状态快照；订阅侧栏与对话信号，会话状态变化时调用方随之重算。
func botSessionMeta(a *state.App, sessionID string) viewsbots.SessionMeta {
	sid := strings.TrimSpace(sessionID)
	if a == nil || sid == "" {
		return viewsbots.SessionMeta{}
	}
	_ = a.Signals.Signal(kit.DomainSidebar).Get()
	_ = a.Signals.Signal(kit.DomainChat).Get()
	sum, ok := a.FindSession(sid)
	if !ok {
		return viewsbots.SessionMeta{}
	}
	meta := viewsbots.SessionMeta{
		Exists:    !sum.Archived,
		UpdatedAt: sum.UpdatedAt,
		Running:   a.IsRunning(sid),
		Failed:    sum.Stop != nil && sum.Stop.Reason == session.StopReasonError,
		ModelID:   strings.TrimSpace(sum.Model),
	}
	for _, pa := range a.AgentRuntime.Approvals {
		if pa != nil && pa.Req.SessionID == sid {
			meta.AwaitingApproval = true
			break
		}
	}
	if view := a.Views[sid]; view != nil && !meta.Running {
		preview, failed := botLastMessage(view.Messages)
		meta.Preview = preview
		meta.Failed = meta.Failed || failed
	}
	return meta
}

// botLastMessage 返回最近一句话的单行摘要，以及最后一条回复是否失败。
func botLastMessage(msgs []*state.ChatMessage) (string, bool) {
	failed := false
	for i := len(msgs) - 1; i >= 0; i-- {
		if msg := msgs[i]; msg != nil {
			failed = !msg.Mine && msg.Failed != ""
			break
		}
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		msg := msgs[i]
		if msg == nil {
			continue
		}
		if text := strings.Join(strings.Fields(msg.SpokenText()), " "); text != "" {
			if utf8.RuneCountInString(text) > botsPreviewMaxRunes {
				text = string([]rune(text)[:botsPreviewMaxRunes]) + "…"
			}
			return text, failed
		}
	}
	return "", failed
}
