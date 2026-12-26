// collab_child_panes.go 提供侧边聊天与子智能体面板共享的子会话归属校验与 ChildPane 挂载构建器，减轻主壳 view.go 规模。
package turnhost

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	chattranscript "plume/internal/app/chat/transcript"
	viewssidechat "plume/internal/app/pluginviews/collab/sidechat"
	viewssubagents "plume/internal/app/pluginviews/collab/subagents"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/session"
	"plume/internal/ui/engines/pluginsurface"
)

const (
	collabSideChatPluginID  = "plume.side-chat"
	collabSubagentsPluginID = "plume.subagents"
)

func collabChildPaneID(v pluginsurface.View, fallback string) string {
	return cmp.Or(strings.TrimSpace(v.SurfaceID), strings.TrimSpace(v.PaneID), strings.TrimSpace(v.SlotID), fallback)
}

func mountOwnedChildPane(a *state.App, v pluginsurface.View, childID string, allowRebind bool, onOwned func()) {
	ui.DynamicOn(func() bool {
		_ = a.Signals.Signal(kit.DomainSidebar).Get()
		return CollabVerifyChildOwnership(a, v, childID, allowRebind)
	}, func(owned bool) {
		if owned {
			onOwned()
		}
	})
}

func collabChildOwnerMatches(pluginID, resolvedOwner string, hasTask bool, taskRec delivery.TaskRecord, gotParent string) bool {
	pid := strings.TrimSpace(pluginID)
	owner := strings.TrimSpace(resolvedOwner)
	taskOwner := strings.TrimSpace(taskRec.Owner)
	validTaskForParent := hasTask && strings.TrimSpace(taskRec.ParentSessionID) == gotParent

	switch {
	case strings.EqualFold(pid, collabSideChatPluginID):
		return strings.EqualFold(owner, collabSideChatPluginID)
	case strings.EqualFold(pid, collabSubagentsPluginID):
		if owner != "" {
			return strings.EqualFold(owner, collabSubagentsPluginID)
		}
		if !validTaskForParent {
			return false
		}
		if taskOwner != "" && !strings.EqualFold(taskOwner, collabSubagentsPluginID) {
			return false
		}
		return taskRec.Origin == "" || taskRec.Origin == delivery.TaskOriginLocal
	case pid == "":
		if owner != "" && !strings.EqualFold(owner, collabSideChatPluginID) && !strings.EqualFold(owner, collabSubagentsPluginID) {
			return false
		}
		if owner != "" && validTaskForParent && taskOwner != "" && !strings.EqualFold(owner, taskOwner) {
			return false
		}
		if owner == "" && validTaskForParent && taskOwner != "" &&
			!strings.EqualFold(taskOwner, collabSideChatPluginID) && !strings.EqualFold(taskOwner, collabSubagentsPluginID) {
			return false
		}
		return true
	default:
		return owner != "" && strings.EqualFold(owner, pid)
	}
}

// CollabVerifyChildOwnership 在主线程先验证 childID 的真实父会话与来源插件归属，全部通过后才按存储结果补齐摘要。
// 若 OnSessionCreated 尚未把新建子会话写入内存，则同步回查 SQLite Store 并在校验通过后经 InsertSessionSummary 补齐，
// 绝不在此处用 EnsureSessionView 预占未水合空壳视图，交由 ChildPane 挂载后统一经 ShowSession 加载历史；
// 也绝不在校验失败时写入状态或仅凭 TaskLedger 伪造数据库摘要。
func CollabVerifyChildOwnership(a *state.App, v pluginsurface.View, childID string, allowRebind bool) bool {
	cid := strings.TrimSpace(childID)
	if a == nil || cid == "" {
		return false
	}
	if existing := a.Views[cid]; existing != nil && existing.Disposed {
		return false
	}
	var (
		sum           session.Summary
		inMem         bool
		fromStore     bool
		gotParent     string
		resolvedOwner string
	)
	if found, ok := a.FindSession(cid); ok {
		sum = found
		inMem = true
	} else if a.RT != nil && a.RT.Data != nil && a.RT.Data.Store != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
		got, err := a.RT.Data.Store.Get(ctx, cid)
		cancel()
		if err == nil {
			sum = got
			fromStore = true
		}
	}
	if inMem || fromStore {
		gotParent = strings.TrimSpace(sum.ParentID())
		resolvedOwner = strings.TrimSpace(sum.Owner)
	}
	var (
		taskRec delivery.TaskRecord
		hasTask bool
	)
	if a.RT != nil && a.RT.Collab != nil && a.RT.Collab.Tasks() != nil {
		taskRec, hasTask = a.RT.Collab.Tasks().FindBySession(cid)
		if gotParent == "" && hasTask {
			gotParent = strings.TrimSpace(taskRec.ParentSessionID)
		}
	}
	if gotParent == "" {
		return false
	}
	ownerSess, sess := strings.TrimSpace(v.OwnerSessionID), strings.TrimSpace(v.SessionID)
	active := strings.TrimSpace(a.ActiveSessionID())
	parentMatched := false
	if allowRebind {
		parentMatched = gotParent == active || gotParent == ownerSess || gotParent == sess
	} else if ownerSess != "" || sess != "" {
		parentMatched = gotParent == ownerSess || gotParent == sess
	} else {
		parentMatched = gotParent == active
	}
	if !parentMatched || !collabChildOwnerMatches(v.PluginID, resolvedOwner, hasTask, taskRec, gotParent) {
		return false
	}
	if fromStore {
		// 待删会话拒绝补齐摘要，且不预占未水合空壳视图，避免后续 ShowSession 跳过 SQLite 历史加载。
		if a.SessionList.PendingDeletes[sum.ID] {
			return false
		}
		a.InsertSessionSummary(sum, 0)
	}
	return true
}

// CollabSideChatChildPair 为侧边聊天原生面板构造子会话对话区渲染器与引用追加回调。
func CollabSideChatChildPair(
	a *state.App,
	transcript *chattranscript.Host,
	v pluginsurface.View,
) (func(string, func()), func(string, string, string) bool) {
	cp := chattranscript.NewChildPane(transcript)
	ui.OnCleanup(cp.ReleaseAll)
	paneID := collabChildPaneID(v, "sidechat-child")
	buildChild := func(childSessionID string, aboveComposer func()) {
		if childID := strings.TrimSpace(childSessionID); childID != "" {
			mountOwnedChildPane(a, v, childID, false, func() {
				cp.Build(a, chattranscript.ChildPaneOptions{
					PaneID: paneID, SessionID: childID, Popout: v.Popout,
					Placeholder:       ui.Untrack(viewssidechat.ComposerPlaceholder),
					EmptySlot:         func() { viewssidechat.BuildEmptyState("sidechat-empty-" + paneID) },
					AboveComposerSlot: aboveComposer, ClaimApprovals: true,
				})
			})
		}
	}
	addQuote := func(childSessionID, quoteText, fromLabel string) bool {
		text, p := strings.TrimSpace(quoteText), cp.Pane(paneID)
		if text == "" || p == nil {
			return false
		}
		p.SessionID = cmp.Or(strings.TrimSpace(childSessionID), p.SessionID)
		if fromLabel != "user" {
			fromLabel = "assistant"
		}
		p.Composer.NextQuoteID++
		p.Composer.Quotes = append(p.Composer.Quotes, state.DraftQuote{
			Id: fmt.Sprintf("scq-%d", p.Composer.NextQuoteID), Text: text, From: fromLabel, PendingInsert: true,
		})
		if p.Composer.InputHandle.Valid() {
			p.Composer.InputHandle.Focus()
		}
		a.PanelSignals().BumpFrame()
		a.Signals.Notify(kit.DomainComposer)
		return true
	}
	return buildChild, addQuote
}

// CollabSubagentChildBuilder 为子智能体原生面板构造 SteerMode 子会话对话区渲染器。
func CollabSubagentChildBuilder(
	a *state.App,
	transcript *chattranscript.Host,
	v pluginsurface.View,
) func(childSessionID string, cfg viewssubagents.ChildPaneConfig) {
	cp := chattranscript.NewChildPane(transcript)
	ui.OnCleanup(cp.ReleaseAll)
	paneID := collabChildPaneID(v, "subagents-child")
	return func(childSessionID string, cfg viewssubagents.ChildPaneConfig) {
		childID := strings.TrimSpace(childSessionID)
		if childID == "" {
			if cfg.ComposerDisabled {
				cp.Build(a, chattranscript.ChildPaneOptions{
					PaneID: paneID, Popout: v.Popout, SteerMode: true, ComposerDisabled: true,
					Placeholder: cfg.Placeholder, EmptySlot: cfg.EmptySlot, ClaimApprovals: false,
				})
			}
			return
		}
		mountOwnedChildPane(a, v, childID, true, func() {
			// 因为子智能体审批必须冒泡到主对话输入框上方而非困在侧栏，所以 ClaimApprovals 保持 false。
			cp.Build(a, chattranscript.ChildPaneOptions{
				PaneID: paneID, SessionID: childID, Popout: v.Popout, SteerMode: true,
				ComposerDisabled: cfg.ComposerDisabled, ReadOnlyModelBadge: cfg.ReadOnlyModelBadge,
				ModelBadgeTip: cfg.ModelBadgeTip, Placeholder: cfg.Placeholder, EmptySlot: cfg.EmptySlot,
				RenderFirstUserMsg: cfg.RenderFirstUserMsg, RenderTurnFooter: cfg.RenderTurnFooter,
				FilterReplyText: cfg.FilterReplyText, ClaimApprovals: false,
			})
		})
	}
}

// SessionViewTimestamps 从会话视图中提取最近轮次的开始与结束毫秒时间戳，供插件会话状态广播复用。
func SessionViewTimestamps(v *state.SessionView, running bool) (startedAtMs, finishedAtMs int64) {
	if v == nil {
		return 0, 0
	}
	if !v.TurnRun.StartedAt.IsZero() {
		startedAtMs = v.TurnRun.StartedAt.UnixMilli()
	}
	for i := len(v.Messages) - 1; i >= 0; i-- {
		msg := v.Messages[i]
		if msg == nil || (msg.Done && running) {
			continue
		}
		if startedAtMs == 0 {
			if !msg.RunStartedAt.IsZero() {
				startedAtMs = msg.RunStartedAt.UnixMilli()
			} else if !msg.StartedAt.IsZero() {
				startedAtMs = msg.StartedAt.UnixMilli()
			}
		}
		if msg.Done && !msg.FinishedAt.IsZero() {
			finishedAtMs = msg.FinishedAt.UnixMilli()
			break
		}
	}
	return startedAtMs, finishedAtMs
}
