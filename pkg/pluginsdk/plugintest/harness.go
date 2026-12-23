// Package plugintest 提供基于 io.Pipe 真实 v2 线协议的纯内存假宿主测试框架。
// 开发者无需启动真实桌面宿主、无需落盘或派生子进程，即可在 go test ./... 中端到端测试工具、审批、CAS 文件读写、密钥、钩子与 UI 交互。
//
// harness.go 实现 Harness 核心生命周期、内存双工管道建立、自动 v2 hello 握手、优雅关闭与记录查询。
package plugintest

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
	"github.com/wJiaaa/plume/pkg/uischema"
)

const (
	defaultManifestSHA = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	defaultHelloNonce  = "fedcba9876543210fedcba9876543210"
	defaultTimeout     = 5 * time.Second
)

type hostRPCResp struct {
	body json.RawMessage
	err  *pluginapi.Error
}

// Harness 是直连真实 pluginsdk.Server 的纯内存假宿主测试底座。
type Harness struct {
	tb  testing.TB
	srv *pluginsdk.Server

	ctx    context.Context
	cancel context.CancelFunc

	writeMu sync.Mutex
	hostW   *io.PipeWriter
	hostR   *bufio.Reader
	p2hR    *io.PipeReader

	serveDone chan struct{}
	readDone  chan struct{}
	reqWG     sync.WaitGroup
	closeOnce sync.Once

	hello     pluginapi.HelloResponse
	timeout   time.Duration
	sessionID string
	cwd       string

	mu                 sync.Mutex
	closed             bool
	nextHostSeq        uint64
	nextCallSeq        uint64
	pendingHost        map[string]chan hostRPCResp
	activePluginReqs   map[string]context.CancelFunc
	progressByCall     map[string][]pluginapi.ToolProgress
	engineEventsByTurn map[string][]pluginapi.EngineTurnEvent
	onEngineEvent      func(pluginapi.EngineTurnEvent)
	publishedUIs       []pluginapi.UIPublishBody
	hostActions        []uischema.HostAction
	syncedTools        [][]pluginapi.ToolDef
	providerChanges    []pluginapi.ProviderChangedBody
	stateSyncs         []pluginapi.StateSyncBody

	backend *fakeBackend
}

// New 创建纯内存假宿主，通过 io.Pipe 直连 srv.RunStream 并自动完成 v2 hello 握手，
// 同时在 t.Cleanup 中自动发送 shutdown 优雅回收资源。
func New(t testing.TB, srv *pluginsdk.Server, opts ...Option) *Harness {
	t.Helper()
	if srv == nil {
		t.Fatal("plugintest.New requires non-nil *pluginsdk.Server")
	}

	cfg := harnessConfig{
		timeout:     defaultTimeout,
		sessionID:   "test-session",
		cwd:         "/workspace",
		concurrency: pluginapi.DefaultToolConcurrency,
		backend:     newFakeBackend(),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	cfg.backend.defaultCWD = cfg.cwd
	cfg.backend.pluginID = srv.Identity().ID

	h2pR, h2pW := io.Pipe()
	p2hR, p2hW := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())

	h := &Harness{
		tb:                 t,
		srv:                srv,
		ctx:                ctx,
		cancel:             cancel,
		hostW:              h2pW,
		hostR:              bufio.NewReaderSize(p2hR, 64*1024),
		p2hR:               p2hR,
		serveDone:          make(chan struct{}),
		readDone:           make(chan struct{}),
		timeout:            cfg.timeout,
		sessionID:          cfg.sessionID,
		cwd:                cfg.cwd,
		pendingHost:        make(map[string]chan hostRPCResp),
		activePluginReqs:   make(map[string]context.CancelFunc),
		progressByCall:     make(map[string][]pluginapi.ToolProgress),
		engineEventsByTurn: make(map[string][]pluginapi.EngineTurnEvent),
		onEngineEvent:      cfg.onEngineEvent,
		backend:            cfg.backend,
	}

	go func() {
		defer close(h.serveDone)
		_ = srv.RunStream(ctx, h2pR, p2hW)
		_ = p2hW.Close()
	}()
	go func() {
		defer close(h.readDone)
		h.runHostReadLoop()
	}()

	t.Cleanup(func() {
		h.Close()
	})

	id := srv.Identity()
	helloBody, err := json.Marshal(pluginapi.HelloRequest{
		PluginID:       id.ID,
		PluginVersion:  id.Version,
		ManifestSHA256: defaultManifestSHA,
		API:            pluginapi.HostAPIRange,
		Nonce:          defaultHelloNonce,
		Concurrency:    cfg.concurrency,
	})
	if err != nil {
		t.Fatalf("plugintest marshal hello failed: %v", err)
	}
	hctx, hcancel := context.WithTimeout(ctx, 3*time.Second)
	defer hcancel()
	respBody, err := h.sendRequest(hctx, pluginapi.OpHello, helloBody)
	if err != nil {
		t.Fatalf("plugintest v2 hello handshake failed: %v", err)
	}
	hr, err := pluginapi.DecodeHelloResponse(respBody)
	if err != nil {
		t.Fatalf("plugintest decode hello response failed: %v", err)
	}
	h.hello = hr
	return h
}

// Close 向插件发送优雅 shutdown 通知并回收全部内存管道与后台协程。
func (h *Harness) Close() {
	h.closeOnce.Do(func() {
		h.mu.Lock()
		alreadyClosed := h.closed
		h.mu.Unlock()
		if !alreadyClosed {
			sctx, scancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			_, _ = h.sendRequest(sctx, pluginapi.OpShutdown, json.RawMessage(`{}`))
			scancel()
		}
		h.cancel()
		_ = h.hostW.Close()
		_ = h.p2hR.Close()
		<-h.readDone
		h.reqWG.Wait()
		<-h.serveDone
	})
}

// Hello 返回握手阶段协商得到的 HelloResponse。
func (h *Harness) Hello() pluginapi.HelloResponse {
	return h.hello
}

// PublishedUIs 返回插件期间通过 ui.publish 发送的全部通知快照拷贝。
func (h *Harness) PublishedUIs() []pluginapi.UIPublishBody {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]pluginapi.UIPublishBody, len(h.publishedUIs))
	copy(out, h.publishedUIs)
	return out
}

// HostActions 返回插件期间通过 ui.host_action 成功触发的全部已校验宿主动作。
func (h *Harness) HostActions() []uischema.HostAction {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]uischema.HostAction, len(h.hostActions))
	copy(out, h.hostActions)
	return out
}

// SyncedTools 返回插件期间通过 tools.sync 动态推送的全部工具列表快照。
func (h *Harness) SyncedTools() [][]pluginapi.ToolDef {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([][]pluginapi.ToolDef, len(h.syncedTools))
	for i, list := range h.syncedTools {
		cp := make([]pluginapi.ToolDef, len(list))
		copy(cp, list)
		out[i] = cp
	}
	return out
}

// ProviderChanges 返回插件期间通过 provider.changed 发送的全部通知。
func (h *Harness) ProviderChanges() []pluginapi.ProviderChangedBody {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]pluginapi.ProviderChangedBody, len(h.providerChanges))
	copy(out, h.providerChanges)
	return out
}

// StateSyncs 返回插件期间通过 state.sync 推送的全部状态同步通知。
func (h *Harness) StateSyncs() []pluginapi.StateSyncBody {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]pluginapi.StateSyncBody, len(h.stateSyncs))
	copy(out, h.stateSyncs)
	return out
}

// EngineTurnEvents 返回指定引擎回合已收到的全部 engine.turn_event 流式事件拷贝。
func (h *Harness) EngineTurnEvents(turnID string) []pluginapi.EngineTurnEvent {
	h.mu.Lock()
	defer h.mu.Unlock()
	list := h.engineEventsByTurn[turnID]
	if len(list) == 0 {
		return nil
	}
	out := make([]pluginapi.EngineTurnEvent, len(list))
	copy(out, list)
	return out
}
