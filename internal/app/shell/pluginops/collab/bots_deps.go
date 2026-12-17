// bots_deps.go 为 Bots（plume.bots）原生页面与左栏装配宿主依赖：动物头像位图、私聊会话状态快照、
// 只认 Bots 独立会话的私聊窗格（群成员会话以只读窗格查看）、群成员回复的实时状态、模型显示名、
// 与输入框同一路径的模型切换，以及全局权限档位。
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
	deps.MemberLive = func(sessionID string) viewsbots.MemberLive { return botMemberLive(a, sessionID) }
	deps.ModelLabel = h.botModelLabel
	return deps
}

// botModelLabel 返回模型的显示名；空 ID 表示跟随默认，返回当前默认模型的名字。
func (h *Host) botModelLabel(modelID string) string {
	a := h.app
	_ = a.Signals.Signal(kit.DomainSettings).Get()
	m, ok := a.ActiveModel()
	if id := strings.TrimSpace(modelID); id != "" {
		if m, ok = h.FindModelByIDOrModelID(id); !ok {
			return id
		}
	}
	if !ok {
		return ""
	}
	return cmp.Or(strings.TrimSpace(m.Name), strings.TrimSpace(m.ModelID), m.Id)
}

// botMemberLive 读取群成员会话此刻的回复：是否在跑、是否等审批、当前动作、最新正文（流式时读流）与本轮输出 tokens。
// 订阅对话与浮层信号，在响应式上下文里调用会随回复推进重算。
func botMemberLive(a *state.App, sessionID string) viewsbots.MemberLive {
	sid := strings.TrimSpace(sessionID)
	if a == nil || sid == "" {
		return viewsbots.MemberLive{}
	}
	_ = a.Signals.Signal(kit.DomainChat).Get()
	_ = a.Signals.Signal(kit.DomainOverlays).Get()
	live := viewsbots.MemberLive{Running: a.IsRunning(sid)}
	if sum, ok := a.FindSession(sid); ok {
		live.ModelID = strings.TrimSpace(sum.Model)
	}
	var msgs []*state.ChatMessage
	if view := a.Views[sid]; view != nil {
		msgs = view.Messages
	}
	meta := state.DeriveChildSessionLiveMeta(sid, a.AgentRuntime.Approvals, msgs)
	live.AwaitingApproval, live.Activity = meta.WaitingApproval, meta.CurrentActivity
	for i := len(msgs) - 1; i >= 0; i-- {
		msg := msgs[i]
		if msg == nil {
			continue
		}
		if msg.Mine {
			break
		}
		live.Tokens += msg.OutputTokens
		if live.Text == "" {
			live.Text = strings.TrimSpace(botReplyText(msg))
		}
	}
	return live
}

// botReplyText 返回一条回复的正文；还在流式输出时读流信号，正文随之逐字更新。
func botReplyText(msg *state.ChatMessage) string {
	if !msg.Done && msg.Stream != nil && msg.Stream.Text != nil {
		return msg.Stream.Text.Get()
	}
	return msg.Text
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
	surface := cmp.Or(strings.TrimSpace(v.SurfaceID), strings.TrimSpace(v.PaneID), strings.TrimSpace(v.WindowID))
	paneID, memberPaneID := "bots-chat|"+surface, "bots-member|"+surface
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
			if spec.ReadOnly {
				cp.Build(a, chattranscript.ChildPaneOptions{
					PaneID: memberPaneID, SessionID: sid, Popout: v.Popout, ReadOnly: true, ReadOnlyModelBadge: true,
					EmptySlot: spec.EmptySlot, ClaimApprovals: true,
				})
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
	deps.Memory = h.botMemory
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
