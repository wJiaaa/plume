// Package agent 跑对话的一轮：把人的话写进会话，带着历史调模型，把回复写回会话。
//
// 现在一轮只有一次模型请求；工具、审批、钩子按旧实现 `packages/core/loop` 的流程往这里加。
package agent

import (
	"context"
	"time"

	"plume/internal/llm"
	"plume/internal/session"
)

// Model 是一轮用到的模型调用，`llm.Anthropic` 实现它，测试里换成假的。
type Model interface {
	Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error)
}

type Agent struct {
	store *session.Store
}

func New(store *session.Store) *Agent {
	return &Agent{store: store}
}

// Send 用 model 跑一轮：onText 收到回复的每一段正文，返回写进会话的那条回复。模型每轮由调用方给：人随时能在输入框换模型。
//
// 回复出错或被停下时，已经收到的部分照样写进会话（和旧实现一样），模型的错误随回复一起返回；
// 写会话失败时返回那个错误，这时回复没有存下。
func (a *Agent) Send(ctx context.Context, model Model, sessionID, text string, onText func(string)) (llm.Message, error) {
	user := llm.Message{
		Role:      llm.RoleUser,
		Content:   []llm.Content{{Type: "text", Text: text}},
		Timestamp: time.Now().UnixMilli(),
	}
	if err := a.store.Append(ctx, sessionID, user); err != nil {
		return llm.Message{}, err
	}
	history, err := a.store.Messages(ctx, sessionID)
	if err != nil {
		return llm.Message{}, err
	}
	reply, modelErr := model.Stream(ctx, history, onText)
	// 停下时 ctx 已经取消，写会话不能再用它，否则停下的回复存不下来。
	if err := a.store.Append(context.WithoutCancel(ctx), sessionID, reply); err != nil {
		return reply, err
	}
	return reply, modelErr
}
