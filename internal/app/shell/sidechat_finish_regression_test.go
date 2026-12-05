package shell

import (
	"context"
	"errors"
	"testing"

	"plume/internal/app/state"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	sidechatdomain "plume/internal/plugin/builtin/collab/sidechat"
)

func TestSideChatFinishDoesNotToastOrHijackMainStage(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()

	parent, err := h.app.Store.CreateWithOptions(ctx, session.CreateOptions{
		Title:       "主会话标题",
		TitleEdited: true,
	})
	if err != nil {
		t.Fatalf("创建主会话失败: %v", err)
	}
	other, err := h.app.Store.CreateWithOptions(ctx, session.CreateOptions{
		Title:       "后台普通会话",
		TitleEdited: true,
	})
	if err != nil {
		t.Fatalf("创建后台普通会话失败: %v", err)
	}
	side, err := h.app.Store.CreateWithOptions(ctx, session.CreateOptions{
		ParentID:    parent.ID,
		Owner:       sidechatdomain.OwnerID,
		Kind:        "sidechat",
		Title:       "侧边小问",
		TitleEdited: true,
	})
	if err != nil {
		t.Fatalf("创建 sidechat 子会话失败: %v", err)
	}
	orphanSide, err := h.app.Store.CreateWithOptions(ctx, session.CreateOptions{
		Owner:       sidechatdomain.OwnerID,
		Kind:        "sidechat",
		Title:       "无父侧边聊",
		TitleEdited: true,
	})
	if err != nil {
		t.Fatalf("创建无父 sidechat 失败: %v", err)
	}

	h.app.Sessions = append(h.app.Sessions, parent, other, side, orphanSide)
	h.app.openSession(parent.ID)
	h.app.PendingToasts = nil

	type desktopNotice struct {
		sessionID string
		title     string
		body      string
	}
	var notices []desktopNotice
	h.app.Prefs.SystemNotifications = boolPtr(true)
	h.app.NotifyDesktop = func(sessionID, title, body string) {
		notices = append(notices, desktopNotice{sessionID: sessionID, title: title, body: body})
	}

	// 1. sidechat 正常完成：不弹应用内 Toast、不标 ActivityDone，桌面通知折回父会话。
	sideView := &state.SessionView{Id: side.ID}
	h.app.Views[side.ID] = sideView
	h.app.finishReply(sideView, &state.ChatMessage{}, agent.TurnResult{
		Reply: llm.Message{StopReason: llm.StopDone},
		Stop:  session.TurnStop{Reason: session.StopReasonDone},
	}, nil)

	if len(h.app.PendingToasts) != 0 {
		t.Fatalf("sidechat 完成不应弹应用内 Toast，got=%+v", h.app.PendingToasts)
	}
	if act := h.app.SessionActivity(side.ID); act != state.ActivityNone {
		t.Fatalf("sidechat 完成不应写入侧栏 SessionActivity，got=%q", act)
	}
	if len(notices) != 1 || notices[0].sessionID != parent.ID || notices[0].title != parent.Title {
		t.Fatalf("sidechat 完成的桌面通知应折回父会话，got=%+v", notices)
	}

	// 2. sidechat 失败完成：同样不弹 Toast、不标 ActivityFailed，桌面通知折回父会话。
	notices = nil
	h.app.finishReply(sideView, &state.ChatMessage{}, agent.TurnResult{
		Reply: llm.Message{StopReason: llm.StopError},
		Stop:  session.TurnStop{Reason: session.StopReasonError, Error: "boom"},
	}, errors.New("boom"))
	if len(h.app.PendingToasts) != 0 {
		t.Fatalf("sidechat 失败不应弹应用内 Toast，got=%+v", h.app.PendingToasts)
	}
	if act := h.app.SessionActivity(side.ID); act != state.ActivityNone {
		t.Fatalf("sidechat 失败不应写入侧栏 SessionActivity，got=%q", act)
	}
	if len(notices) != 1 || notices[0].sessionID != parent.ID {
		t.Fatalf("sidechat 失败的桌面通知应折回父会话，got=%+v", notices)
	}

	// 3. 无父 sidechat 完成：不弹 Toast 也不发无效桌面通知。
	notices = nil
	orphanView := &state.SessionView{Id: orphanSide.ID}
	h.app.Views[orphanSide.ID] = orphanView
	h.app.finishReply(orphanView, &state.ChatMessage{}, agent.TurnResult{
		Reply: llm.Message{StopReason: llm.StopDone},
		Stop:  session.TurnStop{Reason: session.StopReasonDone},
	}, nil)
	if len(h.app.PendingToasts) != 0 {
		t.Fatalf("无父 sidechat 完成不应弹应用内 Toast，got=%+v", h.app.PendingToasts)
	}
	if len(notices) != 0 {
		t.Fatalf("无父 sidechat 不应发送桌面通知，got=%+v", notices)
	}

	// 4. 任何入口对 sidechat 调用 openSession：绝不把主舞台切成 sidechat，而是折回父会话；孤儿 sidechat 保持当前会话不变。
	h.app.openSession(other.ID)
	if h.app.CurrentID != other.ID {
		t.Fatalf("应先切到 other，got=%q", h.app.CurrentID)
	}
	h.app.openSession(side.ID)
	if h.app.CurrentID != parent.ID {
		t.Fatalf("openSession(sidechat) 应折回父会话 %q，却切到了 %q", parent.ID, h.app.CurrentID)
	}
	h.app.openSession(orphanSide.ID)
	if h.app.CurrentID != parent.ID {
		t.Fatalf("无父 sidechat 不应切走主舞台，want=%q got=%q", parent.ID, h.app.CurrentID)
	}

	// 5. 普通后台顶层会话跑完：保持原有 Toast、ActivityDone 与桌面通知行为不受影响。
	notices = nil
	h.app.PendingToasts = nil
	otherView := &state.SessionView{Id: other.ID}
	h.app.Views[other.ID] = otherView
	h.app.finishReply(otherView, &state.ChatMessage{}, agent.TurnResult{
		Reply: llm.Message{StopReason: llm.StopDone},
		Stop:  session.TurnStop{Reason: session.StopReasonDone},
	}, nil)
	if len(h.app.PendingToasts) != 1 || h.app.PendingToasts[0].ID != "session-done-"+other.ID {
		t.Fatalf("后台顶层会话完成仍应弹 Toast，got=%+v", h.app.PendingToasts)
	}
	if act := h.app.SessionActivity(other.ID); act != state.ActivityDone {
		t.Fatalf("后台顶层会话完成仍应标记 ActivityDone，got=%q", act)
	}
	if len(notices) != 1 || notices[0].sessionID != other.ID {
		t.Fatalf("后台顶层会话完成桌面通知应指向自身，got=%+v", notices)
	}
}
