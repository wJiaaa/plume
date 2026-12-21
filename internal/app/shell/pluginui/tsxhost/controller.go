// controller.go 在主 UI 线程零锁管理外部 TSX 表面实例缓存、PlumeHost 异步 ui.rpc 桥接、主题同步与卸载回收。
package tsxhost

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	tsx "github.com/egoist/mygo-tsx"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type surfaceCacheKey struct {
	surfaceID  string
	pluginID   string
	generation string
	entry      string
}

type mountedIdentity struct {
	instanceGen string
	mountSeq    uint64
}

type surfaceRecord struct {
	key      surfaceCacheKey
	spec     MountSpec
	app      *tsx.App
	viewFn   func()
	darkMode *ui.Signal[bool]
	bridge   *pluginHostBridge
	identity atomic.Pointer[mountedIdentity]
	closed   atomic.Bool
}

// pluginHostBridge 通过 app.BindAs("PlumeHost", ...) 暴露给外部 TSX 插件调用宿主能力与后端 ui.rpc。
type pluginHostBridge struct {
	host *Host
	rec  *surfaceRecord
}

// Info 返回当前挂载表面的只读元信息（插件 ID、槽位、语言与代际）。
func (b *pluginHostBridge) Info() SurfaceInfo {
	loc := "zh-Hans"
	if b.host != nil && b.host.Locale != nil {
		if v := strings.TrimSpace(b.host.Locale()); v != "" {
			loc = v
		}
	}
	return SurfaceInfo{
		PluginID:   b.rec.spec.PluginID,
		SurfaceID:  b.rec.spec.SurfaceID,
		SlotID:     b.rec.spec.SlotID,
		Slot:       string(b.rec.spec.UISlot),
		Locale:     loc,
		Generation: b.rec.spec.Generation,
	}
}

// Notify 通过宿主统一轻提示通道向用户展示简短操作反馈。
func (b *pluginHostBridge) Notify(message, tone string) {
	msg := strings.TrimSpace(message)
	if msg == "" || b.host == nil || b.host.Notify == nil {
		return
	}
	b.host.Notify(b.rec.spec.PluginID, msg, strings.TrimSpace(tone))
}

// Rpc 异步经由宿主 MountUI + InvokeUIRPC 转发至插件 Go 子进程后端并返回解码后的 JSON 值。
func (b *pluginHostBridge) Rpc(ctx context.Context, method string, args any) (any, error) {
	if b.rec.closed.Load() {
		return nil, errors.New("tsx surface closed")
	}
	if b.host == nil || b.host.InvokeUIRPC == nil {
		return nil, errors.New("plugin runtime rpc unavailable")
	}
	method = strings.TrimSpace(method)
	if method == "" {
		return nil, errors.New("rpc method must not be empty")
	}
	id, err := b.ensureMounted(ctx)
	if err != nil {
		if b.host.OnError != nil {
			b.host.OnError(b.rec.spec.PluginID, err)
		}
		return nil, err
	}
	rawArgs := json.RawMessage(`{}`)
	if args != nil {
		encoded, merr := json.Marshal(args)
		if merr != nil {
			return nil, fmt.Errorf("marshal rpc args: %w", merr)
		}
		if len(bytes.TrimSpace(encoded)) > 0 {
			rawArgs = encoded
		}
	}
	resp, err := b.host.InvokeUIRPC(ctx, b.rec.spec.PluginID, id.instanceGen, id.mountSeq, pluginapi.UIRPCRequest{
		SurfaceID: b.rec.spec.SurfaceID,
		Method:    method,
		SessionID: b.rec.spec.SessionID,
		Args:      rawArgs,
	})
	if err != nil {
		if b.host.OnError != nil {
			b.host.OnError(b.rec.spec.PluginID, err)
		}
		return nil, err
	}
	trimmed := bytes.TrimSpace(resp.Result)
	if len(trimmed) == 0 {
		return map[string]any{}, nil
	}
	var out any
	if uerr := json.Unmarshal(trimmed, &out); uerr != nil {
		return string(trimmed), nil
	}
	return out, nil
}

func (b *pluginHostBridge) ensureMounted(ctx context.Context) (*mountedIdentity, error) {
	if cur := b.rec.identity.Load(); cur != nil {
		return cur, nil
	}
	var seq uint64 = 1
	if b.host.AllocateMountSeq != nil {
		seq = b.host.AllocateMountSeq()
	}
	instGen := b.rec.spec.Generation
	if b.host.MountUI != nil {
		_, gen, err := b.host.MountUI(ctx, b.rec.spec.PluginID, pluginapi.UIMountRequest{
			SurfaceID: b.rec.spec.SurfaceID,
			SlotID:    b.rec.spec.SlotID,
			Kind:      b.rec.spec.SlotKind,
			SessionID: b.rec.spec.SessionID,
			Context:   b.rec.spec.InitialContext,
			MountSeq:  seq,
		})
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(gen) != "" {
			instGen = strings.TrimSpace(gen)
		}
	}
	next := &mountedIdentity{instanceGen: instGen, mountSeq: seq}
	if b.rec.identity.CompareAndSwap(nil, next) {
		return next, nil
	}
	return b.rec.identity.Load(), nil
}

// Controller 仅在主 UI 线程读写，零互斥锁管理所有外部 TSX 视图表面的挂载缓存与清理。
type Controller struct {
	host     Host
	surfaces map[string]*surfaceRecord
}

// New 构造主线程独占的 TSX 视图宿主控制器。
func New(host Host) *Controller {
	return &Controller{
		host:     host,
		surfaces: make(map[string]*surfaceRecord),
	}
}

// Render 挂载并渲染单个外部插件的 presentation="tsx" 视图；来源受限或资产缺失时安全降级为空态反馈。
func (c *Controller) Render(spec MountSpec, fillHeight bool) {
	if c == nil {
		return
	}
	if !IsAllowedOrigin(spec.Origin) {
		renderFallbackCard(spec, ErrOriginBlocked.Error(), fillHeight)
		return
	}
	rec, err := c.ensureSurface(spec)
	if err != nil {
		if c.host.OnError != nil {
			c.host.OnError(spec.PluginID, err)
		}
		renderFallbackCard(spec, err.Error(), fillHeight)
		return
	}

	// 将当前窗口 Plume 主题明暗态同步至 TSX 共享 darkMode 信号，确保 Canvas 等自绘部件零重建跟随换肤。
	r := theme.Reader()
	ui.Watch(func() bool {
		return r.Get().DarkMix >= 0.5
	}, func(nextDark, _ bool) {
		if rec.darkMode.Peek() != nextDark {
			rec.darkMode.Set(nextDark)
		}
	})

	containerStyle := []s.Attr{s.Width(s.Fill)}
	if fillHeight {
		containerStyle = append(containerStyle, s.Grow(1), s.MinHeight(0), s.Overflow(s.Clip))
	}
	ui.Column().Key("ext-tsx-" + rec.key.surfaceID + "-" + rec.key.generation).Style(containerStyle...).Children(func() {
		// 用 Untrack 隔离外层动态容器（如面板/设置页切换）对 TSX 内部挂载信号的意外订阅。
		ui.Untrack(func() int {
			rec.viewFn()
			return 0
		})
	})
}

// UnmountSurface 关闭并清理指定表面 ID 的 TSX 实例，并异步通知插件后端执行 UnmountUI。
func (c *Controller) UnmountSurface(surfaceID, reason string) {
	if c == nil {
		return
	}
	sid := strings.TrimSpace(surfaceID)
	rec, ok := c.surfaces[sid]
	if !ok {
		return
	}
	delete(c.surfaces, sid)
	c.closeRecord(rec, reason)
}

// UnmountPlugin 关闭并清理属于目标插件的全部 TSX 实例。
func (c *Controller) UnmountPlugin(pluginID, reason string) {
	if c == nil {
		return
	}
	pid := strings.TrimSpace(pluginID)
	for sid, rec := range c.surfaces {
		if rec.spec.PluginID != pid {
			continue
		}
		delete(c.surfaces, sid)
		c.closeRecord(rec, reason)
	}
}

// Close 关闭全部活跃 TSX 实例并清空表面表。
func (c *Controller) Close() {
	if c == nil {
		return
	}
	for sid, rec := range c.surfaces {
		delete(c.surfaces, sid)
		c.closeRecord(rec, "host_closed")
	}
}

func (c *Controller) ensureSurface(spec MountSpec) (*surfaceRecord, error) {
	if c.host.StagedUIAssets == nil {
		return nil, errors.New("staged uiAssets resolver unavailable")
	}
	stagedDir, stagedGen, assets, ok := c.host.StagedUIAssets(spec.PluginID)
	if !ok || strings.TrimSpace(stagedDir) == "" {
		return nil, errors.New("staged uiAssets not ready for plugin")
	}
	gen := strings.TrimSpace(stagedGen)
	if gen == "" {
		gen = strings.TrimSpace(spec.Generation)
	}
	spec.Generation = gen
	key := surfaceCacheKey{
		surfaceID:  strings.TrimSpace(spec.SurfaceID),
		pluginID:   strings.TrimSpace(spec.PluginID),
		generation: gen,
		entry:      strings.TrimSpace(spec.Entry),
	}
	if cur, exists := c.surfaces[key.surfaceID]; exists {
		if cur.key == key && !cur.closed.Load() {
			return cur, nil
		}
		delete(c.surfaces, key.surfaceID)
		c.closeRecord(cur, "generation_replaced")
	}

	memFS, relEntry, err := buildStagedTSXFS(stagedDir, assets, spec.Entry)
	if err != nil {
		return nil, err
	}
	darkInitial := false
	if r := theme.Reader(); r != nil {
		darkInitial = r.Peek().DarkMix >= 0.5
	}
	darkSig := ui.NewSignal(darkInitial)

	app := tsx.New(tsx.Options{
		FS:          memFS,
		Entry:       relEntry,
		MemoryLimit: DefaultMemoryLimitBytes,
		OnError: func(runErr error) {
			if c.host.OnError != nil {
				c.host.OnError(spec.PluginID, runErr)
			}
		},
	})
	rec := &surfaceRecord{
		key:      key,
		spec:     spec,
		app:      app,
		darkMode: darkSig,
	}
	rec.bridge = &pluginHostBridge{host: &c.host, rec: rec}

	app.BindAs("PlumeHost", rec.bridge)
	tsx.BindSignal(app, "darkMode", darkSig)
	RegisterPlumeWidgets(app)
	rec.viewFn = app.ViewFunc(relEntry)

	c.surfaces[key.surfaceID] = rec
	return rec, nil
}

func (c *Controller) closeRecord(rec *surfaceRecord, reason string) {
	if rec == nil || !rec.closed.CompareAndSwap(false, true) {
		return
	}
	if rec.app != nil {
		rec.app.Close()
	}
	id := rec.identity.Load()
	if id == nil || c.host.UnmountUI == nil {
		return
	}
	unmountFn := c.host.UnmountUI
	pluginID := rec.spec.PluginID
	instGen := id.instanceGen
	body := pluginapi.UIUnmountBody{
		SurfaceID: rec.spec.SurfaceID,
		Reason:    strings.TrimSpace(reason),
		MountSeq:  id.mountSeq,
	}
	go func() {
		// UnmountUI 通知后端释放槽位状态，超时受控，不阻塞 UI 主线程卸载。
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = unmountFn(ctx, pluginID, instGen, body) // 清理路径尽力通知后端，进程已退出时可安全忽略
	}()
}

func renderFallbackCard(spec MountSpec, detail string, fillHeight bool) {
	r := theme.Reader()
	title := strings.TrimSpace(spec.Title)
	if title == "" {
		title = strings.TrimSpace(spec.DisplayName)
	}
	if title == "" {
		title = strings.TrimSpace(spec.PluginID)
	}
	heightAttr := s.MinHeight(180)
	if fillHeight {
		heightAttr = s.Grow(1)
	}
	ui.Column().Key("ext-tsx-fb-"+spec.SurfaceID).Style(
		s.Width(s.Fill), heightAttr, s.BorderWidth(1), s.Overflow(s.Clip),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Background(cur.Card), s.BorderColor(cur.LineSoft), s.Radius(cur.RCard))
		}),
	).Children(func() {
		feedback.EmptyState(feedback.EmptySpec{
			Key:      "ext-tsx-empty-" + spec.SurfaceID,
			Icon:     icons.ByName(spec.Icon),
			Title:    func() string { return title },
			Subtitle: func() string { return detail },
		})
	})
}
