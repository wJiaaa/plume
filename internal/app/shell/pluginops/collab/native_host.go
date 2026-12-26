// native_host.go 为任何内置插件的原生视图装配宿主通用能力（pluginsurface.NativeHost）：会话状态快照与实时回复、
// 只认该插件自己会话的原生对话窗格（可把会话固定在某个模型上）、文本模型与模型菜单及全局权限。
// 动物头像等单插件专属资产通过 AnimalAvatars 单独装配，不进入通用 NativeHost。
// 这里不认识具体插件，所有会话相关的能力都按视图所属插件 ID 校验会话归属。
package collab

import (
	"cmp"
	"context"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	chattranscript "plume/internal/app/chat/transcript"
	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	corewf "plume/internal/core/agent/workflow"
	"plume/internal/core/session"
	"plume/internal/infra/assets"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/pluginsurface"
)

const (
	nativePreviewMaxRunes = 120
	nativeStoreLookup     = 250 * time.Millisecond
)

// ListRowFunc 是组合根注入的侧栏会话行绘制（与主对话会话列表同款），原样转给插件视图的 NativeHost.ListRow。
type ListRowFunc = func(pluginsurface.ListRowSpec)

// AnimalAvatarHost 封装内置动物头像键、位图与本地化名称查询，仅供拍档等显式消费头像的原生视图单独注入。
type AnimalAvatarHost struct {
	Keys   []string
	Bitmap func(key string) *ui.Bitmap
	Name   func(key string) string
}

// AnimalAvatars 返回内置动物头像资源访问器（不挂入通用 pluginsurface.NativeHost）。
func (h *Host) AnimalAvatars() AnimalAvatarHost {
	out := AnimalAvatarHost{
		Keys: assets.AnimalAvatarKeys(),
		Name: animalName,
	}
	if h != nil && h.app != nil {
		out.Bitmap = h.avatar
	}
	return out
}

// NativeHost 为视图 v 构造宿主通用能力；对话窗格随调用所在的视图构建体卸载回收。须在 UI 主线程的视图构建体内调用。
func (h *Host) NativeHost(v pluginsurface.View) pluginsurface.NativeHost {
	var out pluginsurface.NativeHost
	if h == nil || h.app == nil {
		return out
	}
	a, owner := h.app, strings.TrimSpace(v.PluginID)
	out.Session = func(sessionID string) pluginsurface.SessionInfo { return sessionInfo(a, owner, sessionID) }
	out.Live = func(sessionID string) pluginsurface.SessionLive { return sessionLive(a, owner, sessionID) }
	out.ListRow = h.deps.ListRow
	out.Trace = func(sessionID string) pluginsurface.SessionTrace { return sessionTrace(a, owner, sessionID) }
	out.Permission = func() string {
		return string(a.Prefs.ResolvedPermissionMode())
	}
	out.FontSize = a.Prefs.FontSizeValue
	out.Models = func() []pluginsurface.ModelInfo {
		_ = a.ModelCatalogRev()
		return modelInfos(a.Models)
	}
	out.DefaultModel = func() string {
		_ = a.ModelCatalogRev()
		_ = a.Prefs.Model()
		if m, ok := a.ActiveModel(); ok {
			return m.Id
		}
		return ""
	}
	if open := a.Host.OpenFileDialog; open != nil {
		out.PickFiles = func(done func(paths []string)) { pickFiles(a, open, done) }
	}
	out.Projects = func() []pluginsurface.ProjectInfo {
		_ = a.SidebarSignals().WatchProjects()
		return projectInfos(a)
	}
	if open := a.Host.OpenFileDialog; open != nil {
		out.PickFolder = func(done func(path string)) { pickFolder(a, open, done) }
	}
	if strip := h.deps.AttachmentStrip; strip != nil {
		out.AttachmentStrip = func(spec pluginsurface.AttachmentStripSpec) { strip(spec.Key, spec.Paths, spec.OnRemove) }
	}
	if declare := h.deps.Panels.DeclarePageScope; declare != nil {
		page := strings.TrimSpace(v.SurfaceID)
		out.PanelScope = func(sc pluginsurface.PanelScope) { declare(page, panelScopeState(owner, sc)) }
	}
	if open := h.deps.Panels.OpenTab; open != nil && owner != "" {
		out.OpenPanelTab = func(spec pluginsurface.PanelTabSpec) { openPluginPanelTab(open, owner, spec) }
	}
	render := h.newPickerRenderer(v)
	out.ModelMenu = func(spec pluginsurface.ModelMenuSpec) {
		render(pickerReq{
			key: spec.Key, selected: spec.Selected, width: spec.Width, noFollow: spec.FollowDefault == nil,
			noEngines: spec.NoEngines, followDefaultLabel: spec.FollowDefault, placeholder: spec.Placeholder,
			disabled: spec.Disabled, onSelect: spec.OnSelect,
		})
	}
	if h.transcript != nil {
		out.Chat = h.chatRenderer(v, owner)
		out.Requests = h.requestsRenderer(v, owner)
	}
	out.Markdown = h.markdownRenderer(owner)
	out.TurnTools = func(key, sessionID string, from, to int64) {
		sid := strings.TrimSpace(sessionID)
		if !ownsLoaded(a, owner, sid) {
			return
		}
		// 重启后成员会话还没载入时延后到下一拍在后台载入历史，避免在响应式构建体里同步写 ViewsRev 触发 OwnedWrites。
		if a.Views[sid] == nil && h.sessions != nil {
			if c := ui.Current(); c != nil {
				sessions := h.sessions
				c.Post(func() {
					if a.Views[sid] == nil {
						sessions.ShowSession(sid)
					}
				})
			} else {
				h.sessions.ShowSession(sid)
			}
		}
		chattranscript.BuildSessionTurnTools(a, h.transcript, key, sid, from, to)
	}
	out.Attachments = func(key string, paths []string) {
		chattranscript.BuildSentAttachments(a, h.transcript, key, "", absolutePaths(paths))
	}
	out.BackToBottom = func(spec pluginsurface.BackToBottomSpec) {
		chattranscript.BuildBackToBottom(a, spec.Key, spec.Scroll, spec.Unread, spec.OnReturn)
	}
	return out
}

// ownsLoaded 报告会话是 owner 自己的、且摘要已在内存里（只读校验，不补载任何状态）。
func ownsLoaded(a *state.App, owner, sessionID string) bool {
	_, ok := ownedSummary(a, owner, sessionID)
	return ok
}

// markdownRenderer 返回按主对话正文样式渲染插件正文的函数；只有 owner 自己的会话才按其工作区解析文件链接与图片。
func (h *Host) markdownRenderer(owner string) func(pluginsurface.MarkdownSpec) {
	a := h.app
	return func(spec pluginsurface.MarkdownSpec) {
		sid, cwd := strings.TrimSpace(spec.SessionID), ""
		if _, ok := ownedSummary(a, owner, sid); ok {
			cwd = ui.Untrack(func() string { return a.SessionCWD(sid) })
		} else {
			sid = ""
		}
		chattranscript.BuildSessionMarkdown(a, h.transcript, spec.Key, sid, cwd, spec.Text, spec.Stream, spec.Done, spec.Settled, spec.Bubble)
	}
}

// chatRenderer 返回只认 owner 自己会话的对话窗格渲染函数；同一视图里的可写窗格与只读窗格各占一个窗格 ID。
func (h *Host) chatRenderer(v pluginsurface.View, owner string) func(pluginsurface.ChatSpec) {
	a := h.app
	cp := chattranscript.NewChildPane(h.transcript)
	ui.OnCleanup(cp.ReleaseAll)
	surface := cmp.Or(strings.TrimSpace(v.SurfaceID), strings.TrimSpace(v.PaneID), strings.TrimSpace(v.WindowID))
	paneID, readOnlyPaneID := owner+"-chat|"+surface, owner+"-readonly|"+surface
	return func(spec pluginsurface.ChatSpec) {
		sid := strings.TrimSpace(spec.SessionID)
		ui.DynamicOn(func() bool {
			_ = a.SidebarSignals().WatchSessions()
			return ownsSession(a, owner, sid)
		}, func(owned bool) {
			if !owned {
				if spec.Unavailable != nil {
					spec.Unavailable()
				}
				return
			}
			if spec.ReadOnly {
				cp.Build(a, chattranscript.ChildPaneOptions{
					PaneID: readOnlyPaneID, SessionID: sid, Popout: v.Popout, ReadOnly: true, ReadOnlyModelBadge: true,
					EmptySlot: spec.EmptySlot, ClaimApprovals: !spec.NoRequests, UserText: spec.UserText,
					FilterReplyText: replyFilter(spec.ReplyText), WaitingText: spec.WaitingText,
				})
				return
			}
			if spec.Model != nil {
				h.pinSessionModel(sid, spec.Model)
			}
			cp.Build(a, chattranscript.ChildPaneOptions{
				PaneID: paneID, SessionID: sid, Popout: v.Popout, Placeholder: spec.Placeholder,
				EmptySlot: spec.EmptySlot, AboveComposerSlot: spec.AboveComposer, ClaimApprovals: !spec.NoRequests,
				ReadOnlyModelBadge: spec.Model != nil, ModelBadgeTip: spec.ModelTip, HidePermission: spec.HidePermission,
				UserText: spec.UserText, FilterReplyText: replyFilter(spec.ReplyText), WaitingText: spec.WaitingText,
			})
		})
	}
}

// replyFilter 把插件给的回复改写函数接到窗格上；改写成空串时照原文，免得整条回复被当成该隐藏的。
func replyFilter(rewrite func(text string) string) func(int, bool, string) string {
	if rewrite == nil {
		return nil
	}
	return func(_ int, _ bool, text string) string {
		if out := rewrite(text); strings.TrimSpace(out) != "" {
			return out
		}
		return text
	}
}

// requestsRenderer 返回只认 owner 自己会话的请求卡渲染函数：别的插件或主对话的会话即使列进来也不承接。
func (h *Host) requestsRenderer(v pluginsurface.View, owner string) func(pluginsurface.RequestsSpec) {
	a := h.app
	surface := cmp.Or(strings.TrimSpace(v.SurfaceID), strings.TrimSpace(v.PaneID), strings.TrimSpace(v.WindowID))
	return func(spec pluginsurface.RequestsSpec) {
		if spec.SessionIDs == nil || owner == "" {
			return
		}
		chattranscript.BuildSessionRequests(a, h.transcript, chattranscript.SessionRequestsSpec{
			Key: owner + "-requests|" + surface + "|" + spec.Key,
			SessionIDs: func() []string {
				// 会话归属看侧栏会话信号：会话新建、归档或删掉时重算。
				_ = a.SidebarSignals().WatchSessions()
				var ids []string
				for _, id := range spec.SessionIDs() {
					if id = strings.TrimSpace(id); ownsLoaded(a, owner, id) {
						ids = append(ids, id)
					}
				}
				return ids
			},
			Source: spec.Source, Prefer: spec.Prefer, Focus: spec.Focus, Others: spec.Others,
		})
	}
}

// pinSessionModel 在挂载时和 model 变化时把会话的模型改成它，只写会话自己的选择，不动全局默认模型。
// 写入放到下一拍，避免在构建体里同步改状态。
func (h *Host) pinSessionModel(sessionID string, model func() string) {
	a, c := h.app, ui.Current()
	ui.Watch(func() string { return strings.TrimSpace(model()) }, func(want, _ string) {
		if want == "" || h.sessions == nil {
			return
		}
		apply := func() {
			if sum, ok := a.FindSession(sessionID); ok && strings.TrimSpace(sum.Model) != want && a.ModelIndexByID(want) >= 0 {
				h.sessions.SaveSelection(sessionID, session.ModelChange{Model: want})
			}
		}
		if c != nil {
			c.Post(apply)
		} else {
			apply()
		}
	})
}

// avatar 按键返回解码后的头像位图并缓存；未知键缓存 nil。只在 UI 主线程调用。
func (h *Host) avatar(key string) *ui.Bitmap {
	if bmp, ok := h.avatars[key]; ok {
		return bmp
	}
	var bmp *ui.Bitmap
	if raw, ok := assets.AnimalAvatarPNG(key); ok {
		if decoded, err := ui.DecodeBitmap(raw); err == nil {
			bmp = decoded
		}
	}
	if h.avatars == nil {
		h.avatars = map[string]*ui.Bitmap{}
	}
	h.avatars[key] = bmp
	return bmp
}

// animalName 返回头像动物的名字，随界面语言变化。
func animalName(key string) string {
	names := map[string]func() string{
		"fox": locales.AvatarNameFox, "cat": locales.AvatarNameCat, "shiba": locales.AvatarNameShiba,
		"owl": locales.AvatarNameOwl, "bear": locales.AvatarNameBear, "rabbit": locales.AvatarNameRabbit,
		"panda": locales.AvatarNamePanda, "otter": locales.AvatarNameOtter, "penguin": locales.AvatarNamePenguin,
		"koala": locales.AvatarNameKoala, "deer": locales.AvatarNameDeer, "squirrel": locales.AvatarNameSquirrel,
		"whale": locales.AvatarNameWhale, "hedgehog": locales.AvatarNameHedgehog, "duck": locales.AvatarNameDuck,
		"sheep": locales.AvatarNameSheep,
	}
	if fn := names[strings.TrimSpace(key)]; fn != nil {
		return fn()
	}
	return ""
}

func modelInfos(models []state.ComposerModel) []pluginsurface.ModelInfo {
	out := make([]pluginsurface.ModelInfo, 0, len(models))
	for _, m := range models {
		if id := strings.TrimSpace(m.Id); id != "" {
			out = append(out, pluginsurface.ModelInfo{
				ID: id, ModelID: strings.TrimSpace(m.ModelID), Name: strings.TrimSpace(m.Name),
				Provider: strings.TrimSpace(m.Provider), Engine: m.EngineMeta().IsExternalEngine(),
			})
		}
	}
	return out
}

// ownedSummary 返回内存里归 owner 所有的独立会话摘要，规则与面板作用域共用 state.App.OwnedSession。
func ownedSummary(a *state.App, owner, sessionID string) (session.Summary, bool) {
	return a.OwnedSession(owner, sessionID)
}

// sessionLive 读取会话此刻的回复：是否在跑、是否等审批、当前动作、最新正文（流式时读流）与这一轮的失败原因。
// 先订阅会话目录并校验归属，鉴权通过后再按 sid 建槽订阅消息/运行态与审批修订号。
func sessionLive(a *state.App, owner, sessionID string) pluginsurface.SessionLive {
	sid := strings.TrimSpace(sessionID)
	if a == nil || sid == "" || owner == "" {
		return pluginsurface.SessionLive{}
	}
	// 因为未归属或未知会话 ID 不应污染 App.sessionSignals，所以先订阅会话目录并完成归属鉴权，再建槽订阅细粒度信号。
	_ = a.SidebarSignals().WatchSessions()
	if _, ok := ownedSummary(a, owner, sid); !ok {
		return pluginsurface.SessionLive{}
	}
	_ = a.WatchViewsRev()
	_ = a.WatchApprovalsRev()
	if sig := a.SessionSignal(sid); sig != nil {
		_, _ = sig.WatchMessages(), sig.WatchRunning()
	}
	live := pluginsurface.SessionLive{Running: a.IsRunning(sid)}
	var msgs []*state.ChatMessage
	if view := a.Views[sid]; view != nil {
		msgs = view.Messages
	}
	meta := state.DeriveChildSessionLiveMeta(sid, a.AgentRuntime.Approvals, msgs)
	// 当前动作照主对话工具行的说法写，不用工具的内部名字（read、todo_write 这类）。
	live.AwaitingApproval = meta.WaitingApproval
	live.Activity = cmp.Or(chattranscript.SessionToolActivity(a, sid), meta.CurrentActivity)
	for i := len(msgs) - 1; i >= 0; i-- {
		msg := msgs[i]
		if msg == nil {
			continue
		}
		if msg.Mine {
			break
		}
		if live.Failure == "" && !live.Running {
			live.Failure = strings.TrimSpace(msg.Failed)
		}
		if live.Text == "" {
			live.Text = strings.TrimSpace(replyText(msg))
		}
	}
	return live
}

// sessionTrace 读取会话此刻的执行轨迹：计划里的待办与进行中的那一步、正在调用的工具、上下文压缩。
// 先订阅会话目录并校验归属，鉴权通过后再按 sid 建槽订阅会话细粒度信号与计划信号。
func sessionTrace(a *state.App, owner, sessionID string) pluginsurface.SessionTrace {
	sid := strings.TrimSpace(sessionID)
	if a == nil || sid == "" || owner == "" {
		return pluginsurface.SessionTrace{}
	}
	// 因为未归属或未知会话 ID 不应污染 App.sessionSignals，所以先订阅会话目录并完成归属鉴权，再建槽订阅细粒度信号。
	_ = a.SidebarSignals().WatchSessions()
	if _, ok := ownedSummary(a, owner, sid); !ok {
		return pluginsurface.SessionTrace{}
	}
	_ = a.WatchViewsRev()
	if sig := a.SessionSignal(sid); sig != nil {
		_, _, _ = sig.WatchMessages(), sig.WatchRunning(), sig.WatchTodo()
	}
	var tr pluginsurface.SessionTrace
	// 因为计划管理器可能还没建，先补建再订阅，否则拿到的是不会再变的临时信号。
	a.AgentRuntime.Workflow.EnsureInit()
	plans := a.AgentRuntime.Workflow.Plans
	_ = plans.SessionSignal(sid).Get()
	if plan := plans.ActivePlan(sid); plan != nil {
		for _, st := range plan.Steps {
			tr.Todos = append(tr.Todos, pluginsurface.TraceTodo{Title: strings.TrimSpace(st.Title), State: string(st.State)})
			if tr.Step == "" && st.State == corewf.TodoInProgress {
				tr.Step = cmp.Or(strings.TrimSpace(st.ActiveForm), strings.TrimSpace(st.Title))
			}
		}
	}
	view := a.Views[sid]
	if view == nil {
		return tr
	}
	// Compacting 由压缩阶段回调统一置位与清除，是唯一可信的「正在压缩」；完成的记录只取最近一次时间。
	tr.Compacting = view.Compacting
	for _, run := range view.CompactionRuns {
		if run.Status == "done" {
			tr.CompactedAt = max(tr.CompactedAt, run.At)
		}
	}
	for i := len(view.Messages) - 1; i >= 0 && tr.Tool == ""; i-- {
		msg := view.Messages[i]
		if msg == nil {
			continue
		}
		if msg.Mine {
			break
		}
		for j := len(msg.ToolCalls) - 1; j >= 0; j-- {
			if tc := msg.ToolCalls[j]; tc != nil && !tc.Done {
				tr.Tool = tc.Name
				break
			}
		}
	}
	return tr
}

// replyText 返回一条回复的正文；还在流式输出时读流信号，正文随之逐字更新。
func replyText(msg *state.ChatMessage) string {
	if !msg.Done && msg.Stream != nil && msg.Stream.Text != nil {
		return msg.Stream.Text.Get()
	}
	return msg.Text
}

// ownsSession 校验会话确实是 owner 的独立会话：归属渲染本视图的插件（与宿主的会话归属口径一致）、
// 没有父会话、未归档。内存里还没有时回查存储，校验通过后才补载摘要与视图，失败时不写任何状态。
func ownsSession(a *state.App, owner, sessionID string) bool {
	sid := strings.TrimSpace(sessionID)
	if a == nil || sid == "" || owner == "" {
		return false
	}
	if existing := a.Views[sid]; existing != nil && existing.Disposed {
		return false
	}
	sum, ok := a.FindSession(sid)
	fromStore := false
	if !ok && a.RT != nil && a.RT.Data != nil && a.RT.Data.Store != nil {
		ctx, cancel := context.WithTimeout(context.Background(), nativeStoreLookup)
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

// sessionInfo 读取会话的状态快照；先订阅会话目录并校验归属，鉴权通过后再按 sid 建槽订阅细粒度信号。
func sessionInfo(a *state.App, owner, sessionID string) pluginsurface.SessionInfo {
	sid := strings.TrimSpace(sessionID)
	if a == nil || sid == "" || owner == "" {
		return pluginsurface.SessionInfo{}
	}
	_ = a.SidebarSignals().WatchSessions()
	sum, ok := ownedSummary(a, owner, sid)
	if !ok {
		return pluginsurface.SessionInfo{}
	}
	_ = a.WatchViewsRev()
	_ = a.WatchApprovalsRev()
	if sig := a.SessionSignal(sid); sig != nil {
		_, _ = sig.WatchMessages(), sig.WatchRunning()
	}
	info := pluginsurface.SessionInfo{
		Exists:    true,
		UpdatedAt: sum.UpdatedAt,
		Running:   a.IsRunning(sid),
		Failed:    sum.Stop != nil && sum.Stop.Reason == session.StopReasonError,
		ModelID:   strings.TrimSpace(sum.Model),
	}
	for _, pa := range a.AgentRuntime.Approvals {
		if pa != nil && pa.Req.SessionID == sid {
			info.AwaitingApproval = true
			break
		}
	}
	if view := a.Views[sid]; view != nil && !info.Running {
		preview, failed := lastMessage(view.Messages)
		info.Preview = preview
		info.Failed = info.Failed || failed
	}
	return info
}

// lastMessage 返回最近一句话的单行摘要，以及最后一条回复是否失败。
func lastMessage(msgs []*state.ChatMessage) (string, bool) {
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
			if utf8.RuneCountInString(text) > nativePreviewMaxRunes {
				text = string([]rune(text)[:nativePreviewMaxRunes]) + "…"
			}
			return text, failed
		}
	}
	return "", failed
}

// pickFiles 在后台线程弹出与主对话相同标题的选择文件对话框，避免阻塞 UI；选好后回到 UI 主线程交给 done。
func pickFiles(a *state.App, open func(mygo.OpenDialogOptions) ([]string, error), done func(paths []string)) {
	go func() {
		paths, err := open(mygo.OpenDialogOptions{Title: locales.AppAttachDialogTitle(), Multiple: true})
		if err != nil || len(paths) == 0 || a.RT == nil {
			return
		}
		a.RT.Dispatch(func() { done(paths) })
	}()
}

// pickFolder 在后台线程弹出选择文件夹对话框，避免阻塞 UI；选好后回到 UI 主线程交给 done。
func pickFolder(a *state.App, open func(mygo.OpenDialogOptions) ([]string, error), done func(path string)) {
	go func() {
		paths, err := open(mygo.OpenDialogOptions{Title: locales.CommonChooseFolder(), Directory: true})
		if err != nil || len(paths) == 0 || a.RT == nil {
			return
		}
		a.RT.Dispatch(func() { done(paths[0]) })
	}()
}

// projectInfos 按会话列表的顺序列出项目的标识、名称与主目录。
func projectInfos(a *state.App) []pluginsurface.ProjectInfo {
	out := make([]pluginsurface.ProjectInfo, 0, len(a.Projects))
	for _, p := range a.Projects {
		out = append(out, pluginsurface.ProjectInfo{ID: p.ID, Name: p.Name, Path: p.Path})
	}
	return out
}

// absolutePaths 只留本机绝对路径：附件来自插件数据，相对路径没有可靠的解析基准。
func absolutePaths(paths []string) []string {
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		if p = strings.TrimSpace(p); filepath.IsAbs(p) {
			out = append(out, filepath.Clean(p))
		}
	}
	return out
}

// openPluginPanelTab 在右侧面板打开插件 owner 的 panel 槽位标签并展开面板：同槽位同 Key 只开一个，再次打开即聚焦并更新标题。
func openPluginPanelTab(open func(PanelOpenRequest) (statewf.PanelTabRef, bool), owner string, spec pluginsurface.PanelTabSpec) {
	slot := strings.TrimSpace(spec.Slot)
	if slot == "" {
		return
	}
	kind := "ext:" + owner + ":" + slot
	key := kind
	if k := strings.TrimSpace(spec.Key); k != "" {
		key = kind + ":" + k
	}
	open(PanelOpenRequest{
		Kind: state.PanelTabKind(kind), Key: key, PluginID: owner, Title: strings.TrimSpace(spec.Title),
		Multiple: true, OpenPanel: true,
	})
}
