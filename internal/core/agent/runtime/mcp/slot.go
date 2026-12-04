// slot.go 实现单台 MCP 服务的连接槽状态机：
// 指数退避重连（0.5s→30s 最多 8 次）、30s 稳定期清零重试计数、15s 重连宽限保留工具清单以及动态清单变更同步。
package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"plume/internal/core/agent/runtime/mcp/content"
	"plume/internal/core/agent/runtime/mcp/oauth"
	"plume/internal/core/agent/runtime/mcp/store"
	"plume/internal/core/agent/runtime/mcp/transport"
)

type activeCall struct {
	sessionID string
	callID    string
}

type slot struct {
	mu             sync.Mutex
	server         ServerConfig
	launchKey      string
	shared         bool
	state          ServerState
	generation     uint64
	client         *transport.Client
	tools          []transport.RawTool
	prompts        []content.PromptTemplate
	toolsPreserved bool
	errMsg         string
	stderr         []string
	missing        []string
	loginReason    LoginReason
	attempt        int
	connectedAt    time.Time
	retryTimer     Timer
	graceTimer     Timer
	stateCh        chan struct{}
	activeCalls    map[*activeCall]struct{}
	connectCancel  context.CancelFunc
}

func newSlot(server ServerConfig, launchKey string, shared bool) *slot {
	return &slot{
		server:      server.Clone(),
		launchKey:   launchKey,
		shared:      shared,
		state:       StateConnecting,
		stateCh:     make(chan struct{}),
		activeCalls: make(map[*activeCall]struct{}),
	}
}

func (s *slot) setStateLocked(next ServerState) {
	s.state = next
	if s.stateCh != nil {
		close(s.stateCh)
		s.stateCh = make(chan struct{})
	}
}

func (s *slot) cancelTimersLocked() {
	if s.retryTimer != nil {
		s.retryTimer.Stop()
		s.retryTimer = nil
	}
	if s.graceTimer != nil {
		s.graceTimer.Stop()
		s.graceTimer = nil
	}
}

func (m *Manager) stopSlot(sl *slot, next ServerState) {
	sl.mu.Lock()
	sl.generation++
	sl.cancelTimersLocked()
	cancel := sl.connectCancel
	sl.connectCancel = nil
	client := sl.client
	sl.client = nil
	hadTools := len(sl.tools) > 0
	sl.tools = nil
	sl.prompts = nil
	sl.toolsPreserved = false
	sl.attempt = 0
	sl.setStateLocked(next)
	isShared := sl.shared
	sl.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if client != nil {
		_ = client.Close()
	}
	if isShared && hadTools {
		m.rebuildTools()
	}
}

func (m *Manager) restartSlot(sl *slot) {
	m.stopSlot(sl, StateConnecting)
	m.mu.RLock()
	closed := m.closed
	m.mu.RUnlock()
	if closed {
		return
	}
	m.startSlot(sl)
}

func (m *Manager) startSlot(sl *slot) {
	sl.mu.Lock()
	m.mu.RLock()
	closed := m.closed
	m.mu.RUnlock()
	if closed {
		sl.mu.Unlock()
		return
	}
	sl.generation++
	gen := sl.generation
	declared := sl.server.Clone()
	isShared := sl.shared
	if sl.attempt > 0 {
		sl.setStateLocked(StateReconnecting)
	} else {
		sl.errMsg = ""
		sl.setStateLocked(StateConnecting)
	}
	sl.stderr = nil
	sl.missing = nil
	sl.loginReason = ""
	connectCtx, connectCancel := context.WithTimeout(context.Background(), m.connectTimeout)
	sl.connectCancel = connectCancel
	sl.mu.Unlock()

	defer connectCancel()

	isStale := func() bool {
		m.mu.RLock()
		c := m.closed
		m.mu.RUnlock()
		if c {
			return true
		}
		sl.mu.Lock()
		stale := sl.generation != gen
		sl.mu.Unlock()
		return stale
	}

	var baseEnv []string
	var envMap map[string]string
	if declared.Transport == TransportStdio || len(store.PlaceholdersOf(declared)) > 0 {
		baseEnv = m.baseEnvSlice()
		envMap = store.EnvSliceToMap(baseEnv)
	}
	missing := store.MissingFor(declared, envMap)
	if len(missing) > 0 {
		sl.mu.Lock()
		if sl.generation == gen {
			sl.missing = missing
			sl.attempt = 0
			sl.tools = nil
			sl.toolsPreserved = false
			sl.setStateLocked(StateMissing)
		}
		sl.mu.Unlock()
		if isShared {
			m.rebuildTools()
		}
		return
	}

	resolved := store.ResolveServer(declared, envMap)
	secrets := store.SecretValues(declared, envMap)

	var auth *oauth.Authorizer
	target := oauthTarget(resolved)
	if oauth.UsesOAuth(target.Transport, target.Headers) {
		auth = oauth.NewAuthorizer(m.oauthStore, target, nil, m.refresher, m.clock.Now)
	}

	onStderr := func(line string) {
		sl.mu.Lock()
		if sl.generation == gen {
			sl.stderr = append(sl.stderr, line)
			if len(sl.stderr) > transport.MaxStderrLines {
				sl.stderr = append([]string(nil), sl.stderr[len(sl.stderr)-transport.MaxStderrLines:]...)
			}
		}
		sl.mu.Unlock()
	}

	factory := m.opts.TransportFactory
	if factory == nil {
		factory = defaultTransportFor
	}
	tr, err := factory(resolved, baseEnv, secrets, onStderr, auth)
	if err != nil {
		m.handleConnectFailure(sl, gen, isShared, err)
		return
	}
	if isStale() {
		_ = tr.Close()
		return
	}

	client := transport.NewClient(tr)
	client.Session().OnRequest("elicitation/create", func(ctx context.Context, raw json.RawMessage) (any, error) {
		return m.handleElicitation(ctx, sl, declared, raw)
	})
	client.Session().OnClose(func(closeErr error) {
		m.handleUnexpectedClose(sl, gen, isShared, closeErr)
	})

	if err := client.Connect(connectCtx, transport.ClientInfo{Name: "plume", Version: "0.1.0"}, m.connectTimeout); err != nil {
		_ = client.Close()
		m.handleConnectFailure(sl, gen, isShared, err)
		return
	}
	if isStale() {
		_ = client.Close()
		return
	}

	tools, err := client.ListTools(connectCtx, m.connectTimeout)
	if err != nil {
		_ = client.Close()
		m.handleConnectFailure(sl, gen, isShared, err)
		return
	}
	prompts, _ := m.fetchPrompts(connectCtx, client)
	if isStale() {
		_ = client.Close()
		return
	}

	caps := client.Capabilities()
	if caps.Tools != nil && caps.Tools.ListChanged {
		client.Session().OnNotification("notifications/tools/list_changed", func(json.RawMessage) {
			m.goBackground(func() {
				lctx, lcancel := context.WithTimeout(context.Background(), m.connectTimeout)
				defer lcancel()
				updated, lerr := client.ListTools(lctx, m.connectTimeout)
				if lerr != nil {
					m.warnf(fmt.Sprintf("%s 的工具表变了，重新列出时出错：%v", declared.Name, lerr))
					return
				}
				sl.mu.Lock()
				if sl.generation != gen || sl.state != StateConnected {
					sl.mu.Unlock()
					return
				}
				sl.tools = updated
				sl.mu.Unlock()
				if isShared {
					m.rebuildTools()
				}
			})
		})
	}
	if caps.Prompts != nil && caps.Prompts.ListChanged {
		client.Session().OnNotification("notifications/prompts/list_changed", func(json.RawMessage) {
			m.goBackground(func() {
				pctx, pcancel := context.WithTimeout(context.Background(), m.connectTimeout)
				defer pcancel()
				if updated, perr := m.fetchPrompts(pctx, client); perr == nil {
					sl.mu.Lock()
					if sl.generation == gen && sl.state == StateConnected {
						sl.prompts = updated
					}
					sl.mu.Unlock()
				}
			})
		})
	}

	sl.mu.Lock()
	if sl.generation != gen {
		sl.mu.Unlock()
		_ = client.Close()
		return
	}
	sl.cancelTimersLocked()
	sl.client = client
	sl.tools = tools
	sl.prompts = prompts
	sl.toolsPreserved = true
	sl.errMsg = ""
	sl.connectedAt = m.clock.Now()
	sl.setStateLocked(StateConnected)
	sl.mu.Unlock()

	if isShared {
		m.rebuildTools()
	}
}

func (m *Manager) fetchPrompts(ctx context.Context, client *transport.Client) ([]content.PromptTemplate, error) {
	rawList, err := client.ListPrompts(ctx, m.connectTimeout)
	if err != nil {
		return nil, err
	}
	out := make([]content.PromptTemplate, 0, len(rawList))
	for _, p := range rawList {
		desc := p.Description
		if desc == "" {
			desc = p.Title
		}
		if desc == "" {
			desc = p.Name
		}
		args := make([]content.PromptArg, 0, len(p.Arguments))
		for _, a := range p.Arguments {
			args = append(args, content.PromptArg{
				Name:        a.Name,
				Description: a.Description,
				Required:    a.Required,
			})
		}
		out = append(out, content.PromptTemplate{
			Prompt:      p.Name,
			Description: desc,
			Arguments:   args,
		})
	}
	return out, nil
}
