package desktop

import (
	"context"
	"os"
	"sync"
	"time"

	"plume/internal/agent"
	"plume/internal/llm"
	"plume/internal/magpie"
	"plume/internal/session"
	"plume/internal/ui/shell"
)

// modelFactory 按当轮网关和模型 id 构造流式模型客户端。
type modelFactory func(gateway magpie.Gateway, modelID string) agent.Model

func anthropicModel(gateway magpie.Gateway, modelID string) agent.Model {
	// Magpie 的网关替 Chat Completions、Responses、Anthropic Messages 都做翻译，哪个模型都能走 Messages 协议。
	return llm.NewAnthropic(llm.AnthropicConfig{BaseURL: gateway.BaseURL, APIKey: gateway.APIKey, Model: modelID})
}

// gatewayBridge 是装配层向主壳提供的唯一后端实现：全量网关凭据（含 BaseURL/APIKey）留在装配层，
// 每次发起对话时按发起时刻的网关与模型快照绑定当轮客户端，后续凭据变更仅影响下一轮。
type gatewayBridge struct {
	store    *session.Store
	agent    *agent.Agent
	newModel modelFactory

	mu      sync.RWMutex
	gateway magpie.Gateway
}

func newGatewayBridge(store *session.Store, factory modelFactory) *gatewayBridge {
	return &gatewayBridge{
		store:    store,
		agent:    agent.New(store),
		newModel: factory,
	}
}

func (b *gatewayBridge) setGateway(gateway magpie.Gateway) {
	b.mu.Lock()
	b.gateway = gateway
	b.mu.Unlock()
}

func (b *gatewayBridge) ListSessions(ctx context.Context) ([]session.Summary, error) {
	return b.store.List(ctx)
}

func (b *gatewayBridge) CreateSession(ctx context.Context) (session.Summary, error) {
	return b.store.Create(ctx)
}

func (b *gatewayBridge) LoadMessages(ctx context.Context, sessionID string) ([]llm.Message, error) {
	return b.store.Messages(ctx, sessionID)
}

func (b *gatewayBridge) PrepareTurn(modelID string) shell.TurnFunc {
	if b.agent == nil {
		return nil
	}
	b.mu.RLock()
	gw := b.gateway
	b.mu.RUnlock()
	turnModel := b.newModel(gw, modelID)
	turnAgent := b.agent
	return func(ctx context.Context, sessionID, text string, onDelta func(string)) (llm.Message, error) {
		return turnAgent.Send(ctx, turnModel, sessionID, text, onDelta)
	}
}

// toShellGateway 剥离 BaseURL 与 APIKey，只向主壳传递展示和模型选择所需的只读状态。
func toShellGateway(gateway magpie.Gateway) shell.GatewayStatus {
	status := shell.GatewayStatus{
		Connected:    gateway.Connected,
		DefaultModel: gateway.DefaultModel,
	}
	if len(gateway.Models) > 0 {
		status.Models = make([]shell.GatewayModel, len(gateway.Models))
		for i, m := range gateway.Models {
			status.Models[i] = shell.GatewayModel{
				ID:      m.ID,
				Name:    m.Name,
				Context: m.Context,
			}
		}
	}
	return status
}

// watchGateway 每秒看一眼 credentials.json，变了就重读：Magpie 在 Agent 页换模型、改网关，下一轮就用上。
// 读不了、读不懂时保留上一次读到的网关，原因显示在设置的模型页。
func watchGateway(dataDir string, update func(fn func()), bridge *gatewayBridge, a *shell.App) {
	path := magpie.CredentialsPath(dataDir)
	var seen os.FileInfo
	for {
		info, err := os.Stat(path)
		changed := err == nil && (seen == nil || !info.ModTime().Equal(seen.ModTime()) || info.Size() != seen.Size())
		if changed || (err != nil && seen != nil) {
			seen = info
			gateway, readErr := magpie.Read(dataDir)
			update(func() {
				if readErr != nil {
					a.SetGatewayError(readErr.Error())
					return
				}
				if bridge != nil {
					bridge.setGateway(gateway)
				}
				a.SetGateway(toShellGateway(gateway))
			})
		}
		time.Sleep(time.Second)
	}
}
