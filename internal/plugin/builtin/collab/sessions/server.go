// server.go 实现 plume.sessions 纯 v2 契约插件服务端（NewServer / ContractSpec）：
// 承载 list_sessions / read_session / send_message 等工具、InterceptModelContext 静态提示词注入
// 与 native_settings 统计面板发布。
package sessions

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
	"github.com/wJiaaa/plume/pkg/uischema"
)

const settingsQueryTimeout = 5 * time.Second

type sessionsService struct {
	readyOnce sync.Once
	readyCh   chan struct{}

	// 锁序约定：publishMu（串行化同表面递增版本号与 ui.publish）-> mu（短持保护内存状态表）；
	// 所有宿主往返请求（PeerSessions）必须在锁外执行，避免双向 RPC 死锁。
	publishMu sync.Mutex
	mu        sync.Mutex

	host            *pluginsdk.Host
	locale          string
	settingsActive  bool
	mountedSettings map[string]mountedSettingsSurface
	unmountCount    uint64
	revs            map[string]uint64
}

// NewServer 构造发行身份参数化的 plume.sessions 纯契约插件服务端与对应 v2 清单。
func NewServer(id pluginapi.Identity) (*pluginsdk.Server, pluginapi.Manifest) {
	srv, manifest, _ := newServerWithService(id)
	return srv, manifest
}

func newServerWithService(id pluginapi.Identity) (*pluginsdk.Server, pluginapi.Manifest, *sessionsService) {
	normID := normalizeIdentity(id)
	manifest := buildManifest(normID)
	srv := pluginsdk.New(normID)

	svc := &sessionsService{
		readyCh:         make(chan struct{}),
		locale:          srv.Locale(),
		mountedSettings: make(map[string]mountedSettingsSurface),
		revs:            make(map[string]uint64),
	}

	// 以下注册项均使用静态有效标识符与非空回调，在未启动的新 Server 上恒定成功。
	_ = srv.OnStarted(svc.handleStarted)
	mustRegisterTool(ToolListSessions, srv.Tool(ToolListSessions, listSessionsSchema, svc.handleListSessions))
	mustRegisterTool(ToolReadSession, srv.Tool(ToolReadSession, readSessionSchema, svc.handleReadSession))
	mustRegisterTool(ToolSendMessage, srv.Tool(ToolSendMessage, sendMessageSchema, svc.handleSendMessage))
	mustRegisterTool(ToolDetachSession, srv.Tool(ToolDetachSession, detachSessionSchema, svc.handleDetachSession))
	mustRegisterTool(ToolSearchSessions, srv.Tool(ToolSearchSessions, searchSessionsSchema, svc.handleSearchSessions))
	mustRegisterTool(ToolStopSession, srv.Tool(ToolStopSession, stopSessionSchema, svc.handleStopSession))
	_ = srv.OnCommandList(svc.handleCommandList)
	_ = srv.OnCommand(InspectStatusCommandName, svc.handleInspectStatusCommand)
	_ = srv.OnIntercept(pluginapi.InterceptModelContext, pluginapi.PhaseBefore, svc.handleModelContextIntercept)
	_ = srv.OnUIMount(svc.handleUIMount)
	_ = srv.OnUIUnmount(svc.handleUIUnmount)
	_ = srv.OnLocaleChanged(svc.handleLocaleChanged)
	_ = srv.OnHook(string(pluginapi.EventTurnFinished), svc.handleLifecycleHook)
	_ = srv.OnHook(string(pluginapi.EventSessionDeleted), svc.handleLifecycleHook)
	_ = srv.OnHook(string(pluginapi.EventSessionArchived), svc.handleLifecycleHook)

	return srv, manifest, svc
}

func mustRegisterTool(name string, err error) {
	if err != nil {
		panic("sessions: register tool " + name + ": " + err.Error())
	}
}

// ContractSpec 返回便于应用壳层零 pluginsdk 导入装配的内置契约插件清单与双向流运行器。
// 每次调用运行器都会构造独立 Server 实例，确保热停用后重启用时 revision 与缓存重新收敛。
func ContractSpec(id pluginapi.Identity) (pluginapi.Manifest, func(context.Context, io.Reader, io.Writer) error) {
	normID := normalizeIdentity(id)
	manifest := buildManifest(normID)
	return manifest, func(ctx context.Context, in io.Reader, out io.Writer) error {
		srv, _ := NewServer(normID)
		return srv.RunStream(ctx, in, out)
	}
}

func (s *sessionsService) handleStarted(ctx context.Context, host *pluginsdk.Host) {
	s.readyOnce.Do(func() {
		defer close(s.readyCh)

		s.mu.Lock()
		s.host = host
		if host != nil {
			s.locale = host.Locale()
		}
		s.settingsActive = true
		s.mu.Unlock()

		// 启动初期若宿主尚未就绪或未开放回执查询，降级发布零统计设置文档，避免阻塞握手后的初始化。
		_ = s.refreshAndPublishSettings(ctx, host)
	})
}

func (s *sessionsService) waitReady(ctx context.Context) error {
	select {
	case <-s.readyCh:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *sessionsService) currentHost(fallback *pluginsdk.Host) *pluginsdk.Host {
	s.mu.Lock()
	defer s.mu.Unlock()
	if fallback != nil {
		if s.host == nil {
			s.host = fallback
		}
		return fallback
	}
	return s.host
}

func (s *sessionsService) currentLocale(host *pluginsdk.Host) string {
	s.mu.Lock()
	loc := s.locale
	s.mu.Unlock()
	if loc != "" {
		return loc
	}
	if host != nil {
		return host.Locale()
	}
	return pluginapi.LocaleZhHans
}

// --- 同步拦截器：InterceptModelContext ---

func (s *sessionsService) handleModelContextIntercept(
	ctx context.Context,
	req pluginapi.HookInterceptRequest,
	host *pluginsdk.Host,
) (pluginapi.HookInterceptResponse, error) {
	if host == nil || strings.TrimSpace(req.SessionID) == "" {
		return pluginapi.HookInterceptResponse{}, nil
	}

	var view pluginapi.ModelContextView
	if raw := bytes.TrimSpace(req.Payload); len(raw) > 0 && !bytes.Equal(raw, []byte("null")) {
		if decoded, err := pluginapi.DecodeModelContextView(raw); err == nil {
			view = decoded
		}
	}

	resp, err := fetchAllLinkedPeers(ctx, host)
	if err != nil {
		// 子会话或已归档会话被宿主拒绝 CapSessionPeer 时静默让渡，绝不阻断正常对话回合。
		return pluginapi.HookInterceptResponse{}, nil
	}
	if strings.TrimSpace(resp.Self.SessionID) == "" {
		resp.Self.SessionID = strings.TrimSpace(req.SessionID)
	}

	patch, changed := buildModelContextPatch(resp, view.OwnSections)
	if !changed {
		return pluginapi.HookInterceptResponse{}, nil
	}
	rawPatch, err := json.Marshal(patch)
	if err != nil {
		return pluginapi.HookInterceptResponse{}, pluginapi.NewError(pluginapi.CodeHandlerError, "marshal model.context patch failed")
	}
	return pluginapi.HookInterceptResponse{Patch: rawPatch}, nil
}

// --- 生命周期事件与语言切换（OnUIMount/OnUIUnmount 见 ui_lifecycle.go） ---

func (s *sessionsService) handleLifecycleHook(ctx context.Context, _ pluginapi.HookEvent) error {
	if err := s.waitReady(ctx); err != nil {
		return err
	}
	host := s.currentHost(nil)
	if host == nil {
		return nil
	}

	s.mu.Lock()
	active := s.settingsActive
	s.mu.Unlock()
	if active {
		// 异步生命周期钩子的统计刷新属尽力而为，失败留待下次挂载或事件触发时重试。
		_ = s.refreshAndPublishSettings(ctx, host)
	}
	return nil
}

func (s *sessionsService) handleLocaleChanged(ctx context.Context, locale string, host *pluginsdk.Host) error {
	if err := s.waitReady(ctx); err != nil {
		return err
	}
	targetHost := s.currentHost(host)

	s.mu.Lock()
	s.locale = pluginapi.NormalizeLocale(locale)
	active := s.settingsActive
	s.mu.Unlock()

	if active {
		return s.refreshAndPublishSettings(ctx, targetHost)
	}
	return nil
}

func (s *sessionsService) refreshAndPublishSettings(ctx context.Context, host *pluginsdk.Host) error {
	if host == nil {
		return nil
	}
	// 因为 pluginsdk 会从 ctx 的 callScope 自动回填单会话 SessionID/CallID，
	// 所以设置页全局脱敏统计必须脱离父 ctx 的 callScope（同时保留取消传播与超时上限），
	// 通过 sessions.peer/stats 获取不含第三方会话与原文预览的聚合计数。
	qCtx, cancelQuery := detachedGlobalQueryContext(ctx, settingsQueryTimeout)
	defer cancelQuery()

	stats := fetchPeerStats(qCtx, host)

	locale := s.currentLocale(host)
	doc := buildSettingsDocument(locale, stats)
	if err := doc.Validate(); err != nil {
		return err
	}
	rawDoc, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	if len(rawDoc) > uischema.MaxDocumentBytes {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "ui document exceeds 64 KiB limit")
	}

	s.publishMu.Lock()
	defer s.publishMu.Unlock()

	s.mu.Lock()
	s.revs[SettingsSlotID]++
	rev := s.revs[SettingsSlotID]
	s.mu.Unlock()

	return host.PublishUI(ctx, pluginapi.UIPublishBody{
		SurfaceID: SettingsSlotID,
		SlotID:    SettingsSlotID,
		Revision:  rev,
		Document:  rawDoc,
	})
}

func detachedGlobalQueryContext(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	qCtx, cancel := context.WithTimeout(context.Background(), timeout)
	if parent == nil {
		return qCtx, cancel
	}
	if parent.Err() != nil {
		cancel()
		return qCtx, cancel
	}
	stop := context.AfterFunc(parent, cancel)
	return qCtx, func() {
		stop()
		cancel()
	}
}
