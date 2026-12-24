// server.go 实现 plume.bots 服务端装配（NewServer / ContractSpec）、工具注册、界面挂载登记、
// 记录变化通知，以及插件 KV 读写内存缓存（kvCache，配合 RetryQuota 经得起群聊突发）。
package bots

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
)

type mountedSurface struct {
	slotID   string
	mountSeq uint64
}

type botsPlugin struct {
	homeRoot string
	// run 标识这个插件实例；安排日志的每一行都带上它，重启后只收拾以前的实例留下的安排。
	run string

	// mu 只保护下列内存状态，持锁期间绝不调用 host。
	mu         sync.Mutex
	host       *pluginsdk.Host
	life       context.Context
	mounted    map[string]mountedSurface
	revs       map[string]uint64
	runtimes   map[string]*groupRuntime
	groupLocks map[string]chan struct{}

	// opMu 串行化记录的读改写与目录文件重写；持有期间只调用 Store 与文件系统，不与 mu 嵌套。
	opMu sync.Mutex

	// logMu 串行化群消息文件与安排日志的读写，并保护各群已分配的最大序号、编辑世代、撤回区间与安排摘要；持有期间只碰文件系统。
	logMu      sync.Mutex
	logSeq     map[string]int64
	logEpoch   map[string]int64
	logRevoked map[string][]seqRange
	plans      map[string]*groupPlan
	// gone 记着这次运行里删掉的群：之后迟到的写入（比如删群时正在回的成员回完了）一律丢掉，免得文件又被建回来。
	gone map[string]bool

	// toolsMu 串行化 propose_skill 与 remember 的登记同步，并保护 toolsOn（宿主当前是否已登记这两个工具）。
	toolsMu sync.Mutex
	toolsOn bool

	// kv 缓存记录、群组与记忆文档，读不再每次都走宿主能力。
	kv kvCache
}

// NewServer 构造发行身份参数化的「拍档」纯契约插件服务端与对应 v2.13 清单。
func NewServer(id pluginapi.Identity, opts Options) (*pluginsdk.Server, pluginapi.Manifest) {
	normID := normalizeIdentity(id)
	manifest := buildManifest(normID)
	srv := pluginsdk.New(normID)
	p := &botsPlugin{
		homeRoot:   strings.TrimSpace(opts.HomeRoot),
		run:        newRunID(),
		mounted:    make(map[string]mountedSurface),
		revs:       make(map[string]uint64),
		runtimes:   make(map[string]*groupRuntime),
		groupLocks: make(map[string]chan struct{}),
		logSeq:     make(map[string]int64),
		logEpoch:   make(map[string]int64),
		logRevoked: make(map[string][]seqRange),
		plans:      make(map[string]*groupPlan),
		gone:       make(map[string]bool),
	}
	// 在未启动的新 Server 上注册已静态预校验的回调，不会返回注册错误。
	_ = srv.OnStarted(p.handleStarted)
	_ = srv.OnUIMount(p.handleUIMount)
	_ = srv.OnUIUnmount(p.handleUIUnmount)
	_ = srv.OnUIRPC(p.handleUIRPC)
	_ = srv.OnIntercept(pluginapi.InterceptModelContext, pluginapi.PhaseBefore, p.handleModelContextIntercept)
	_ = srv.Tool(ToolProposeSkill, proposeSkillSchema, p.handleProposeSkill)
	_ = srv.Tool(ToolRemember, rememberSchema, p.handleRemember)
	return srv, manifest
}

// ContractSpec 返回供宿主壳层零 pluginsdk 导入装配的内置契约插件清单与双向流运行器。
// 每次调用流运行器均构造独立 Server 实例，热停用后重新启用时内存状态从 KV 重新收敛。
func ContractSpec(id pluginapi.Identity, opts Options) (pluginapi.Manifest, func(context.Context, io.Reader, io.Writer) error) {
	normID := normalizeIdentity(id)
	manifest := buildManifest(normID)
	return manifest, func(ctx context.Context, in io.Reader, out io.Writer) error {
		srv, _ := NewServer(normID, opts)
		return srv.RunStream(ctx, in, out)
	}
}

// handleStarted 记下宿主与插件会话的生命周期上下文（后台回复随它取消而结束），按现有记录登记工具，
// 再收拾上一次没做完的回复安排（见 reconcile）。
func (p *botsPlugin) handleStarted(ctx context.Context, host *pluginsdk.Host) {
	p.bindHost(host)
	p.mu.Lock()
	p.life = ctx
	p.mu.Unlock()
	p.syncTools(ctx, host)
	p.reconcile(ctx, host)
}

func (p *botsPlugin) bindHost(host *pluginsdk.Host) *pluginsdk.Host {
	p.mu.Lock()
	defer p.mu.Unlock()
	if host != nil {
		p.host = host
	}
	return p.host
}

func (p *botsPlugin) handleUIMount(_ context.Context, req pluginapi.UIMountRequest, host *pluginsdk.Host) error {
	p.bindHost(host)
	sid := strings.TrimSpace(req.SurfaceID)
	if sid == "" || req.MountSeq == 0 {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if cur, ok := p.mounted[sid]; ok && cur.mountSeq > req.MountSeq {
		// 因为异步重挂可能让旧序号晚于新序号到达，所以忽略落后的挂载请求。
		return nil
	}
	p.mounted[sid] = mountedSurface{slotID: strings.TrimSpace(req.SlotID), mountSeq: req.MountSeq}
	return nil
}

func (p *botsPlugin) handleUIUnmount(_ context.Context, body pluginapi.UIUnmountBody, _ *pluginsdk.Host) error {
	sid := strings.TrimSpace(body.SurfaceID)
	p.mu.Lock()
	defer p.mu.Unlock()
	cur, ok := p.mounted[sid]
	if !ok {
		return nil
	}
	// 因为旧挂载的卸载可能晚于新挂载提交，所以指定 mountSeq 时只注销精确匹配的记录。
	if body.MountSeq > 0 && cur.mountSeq != body.MountSeq {
		return nil
	}
	delete(p.mounted, sid)
	delete(p.revs, sid)
	return nil
}

// notifyChanged 向除 excludeSurfaceID 外的已挂载界面推送 bots.changed；推送失败不影响本次操作结果。
func (p *botsPlugin) notifyChanged(ctx context.Context, host *pluginsdk.Host, excludeSurfaceID string) {
	p.notify(ctx, host, excludeSurfaceID, EventChanged, "")
}

// notify 向除 excludeSurfaceID 外的已挂载界面推送事件；groupID 非空时随载荷带上，供界面只刷新这个群。
func (p *botsPlugin) notify(ctx context.Context, host *pluginsdk.Host, excludeSurfaceID, event, groupID string) {
	if host == nil {
		return
	}
	payload := json.RawMessage(`{}`)
	if groupID != "" {
		if raw, err := json.Marshal(map[string]string{"groupId": groupID}); err == nil {
			payload = raw
		}
	}
	type target struct {
		surfaceID string
		slotID    string
		mountSeq  uint64
		rev       uint64
	}
	exclude := strings.TrimSpace(excludeSurfaceID)
	p.mu.Lock()
	targets := make([]target, 0, len(p.mounted))
	for sid, m := range p.mounted {
		if sid == exclude {
			continue
		}
		p.revs[sid]++
		targets = append(targets, target{surfaceID: sid, slotID: m.slotID, mountSeq: m.mountSeq, rev: p.revs[sid]})
	}
	p.mu.Unlock()
	for _, t := range targets {
		_ = host.PublishUI(ctx, pluginapi.UIPublishBody{
			SurfaceID: t.surfaceID,
			SlotID:    t.slotID,
			MountSeq:  t.mountSeq,
			Revision:  t.rev,
			Event:     event,
			Payload:   payload,
		})
	}
}

// kvCache 记着每个键最近一次读到或写入的内容，「宿主里没有这个键」也记。
// 插件是这份数据唯一的写入者，写入成功时同步更新缓存，所以缓存始终和宿主一致；
// 读写都在锁内完成，不会出现旧的读结果覆盖新写入的情况。
type kvCache struct {
	mu      sync.Mutex
	entries map[string]kvEntry
}

type kvEntry struct {
	raw   json.RawMessage
	found bool
}

// get 先查缓存，没有再向宿主读并记下；读失败不记。返回的内容只读，调用方不得修改。
func (c *kvCache) get(ctx context.Context, host *pluginsdk.Host, key string) (json.RawMessage, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.entries[key]; ok {
		return e.raw, e.found, nil
	}
	var (
		raw   json.RawMessage
		found bool
	)
	err := pluginsdk.RetryQuota(ctx, func() (err error) {
		raw, found, err = host.Store().Get(ctx, key)
		return err
	})
	if err != nil {
		return nil, false, err
	}
	c.put(key, raw, found)
	return raw, found, nil
}

// set 写入宿主，成功后更新缓存；失败时丢掉这个键的缓存，下次重新读。
func (c *kvCache) set(ctx context.Context, host *pluginsdk.Host, key string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := pluginsdk.RetryQuota(ctx, func() error { return host.Store().Set(ctx, key, json.RawMessage(raw)) }); err != nil {
		delete(c.entries, key)
		return err
	}
	c.put(key, raw, true)
	return nil
}

func (c *kvCache) delete(ctx context.Context, host *pluginsdk.Host, key string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := pluginsdk.RetryQuota(ctx, func() error { return host.Store().Delete(ctx, key) }); err != nil {
		delete(c.entries, key)
		return err
	}
	c.put(key, nil, false)
	return nil
}

func (c *kvCache) put(key string, raw json.RawMessage, found bool) {
	if c.entries == nil {
		c.entries = map[string]kvEntry{}
	}
	c.entries[key] = kvEntry{raw: raw, found: found}
}
