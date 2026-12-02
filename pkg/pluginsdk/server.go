package pluginsdk

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"sync"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"
)

// Host 是 SDK 暴露给插件 handler 的受控宿主回调接口。
// parentId 由 SDK 自动从 handler context 绑定，插件作者无需也不能伪造身份或授权状态。
type Host interface {
	Request(ctx context.Context, capability pluginapi.Capability, args json.RawMessage) (pluginapi.CapabilityResult, error)
	Publish(ctx context.Context, revision uint64, doc uischema.Document) error
}

// ToolHandler 处理来自宿主的单次工具调用。
type ToolHandler func(context.Context, pluginapi.ToolCall, Host) (pluginapi.ToolResult, error)

// HookHandler 处理来自宿主的只读生命周期钩子通知。
type HookHandler func(context.Context, pluginapi.HookEvent) error

// ActionHandler 处理用户显式触发的已验证 UI 文档动作。
type ActionHandler func(context.Context, uischema.ActionEvent, Host) error

// Server 是原生外部插件的协议服务端，封装握手、心跳、取消、单并发业务分派与有界帧读写。
type Server struct {
	identity pluginapi.Identity

	mu        sync.RWMutex
	serving   bool
	tools     map[string]ToolHandler
	toolSpecs map[string]pluginapi.ObjectSpec
	hooks     map[pluginapi.Hook]HookHandler
	onAction  ActionHandler
}

// New 构造绑定编译期插件身份与协议版本范围的 Server。
func New(identity pluginapi.Identity) *Server {
	return &Server{
		identity:  identity,
		tools:     make(map[string]ToolHandler),
		toolSpecs: make(map[string]pluginapi.ObjectSpec),
		hooks:     make(map[pluginapi.Hook]HookHandler),
	}
}

// WithManifest 将本地清单中的全部工具入参 Schema 绑定到 Server，
// 使 SDK 在调用任何 ToolHandler 前独立执行 ObjectSpec.ValidateValue 入参契约校验。
func (s *Server) WithManifest(manifest pluginapi.Manifest) error {
	if err := manifest.Validate(); err != nil {
		return err
	}
	if manifest.ID != s.identity.ID || manifest.Version != s.identity.Version {
		return pluginapi.NewError(pluginapi.CodeIncompatible, "manifest identity does not match server identity")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.serving {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "cannot bind manifest while server is running")
	}
	for _, td := range manifest.Tools {
		s.toolSpecs[td.Name] = cloneObjectSpec(td.InputSchema)
	}
	return nil
}

// Tool 注册本地工具名对应的处理函数。name 必须满足 localName 格式且不可重复注册。
// 注意：Server.Serve 要求每一个已注册工具都已通过 WithManifest 或 ToolWithSchema 绑定合法的输入 ObjectSpec；
// 未绑定输入 Schema 的工具会在 Serve 启动前被拒绝，且运行时分派绝不会跳过 Schema 校验。
func (s *Server) Tool(name string, fn ToolHandler) error {
	if !pluginapi.IsValidLocalName(name) {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("invalid tool name %q", name))
	}
	if fn == nil {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "tool handler must not be nil")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.serving {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "cannot register tool while server is running")
	}
	if _, exists := s.tools[name]; exists {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("duplicate tool handler %q", name))
	}
	s.tools[name] = fn
	return nil
}

// ToolWithSchema 注册本地工具处理函数并显式绑定其入参 ObjectSpec，
// SDK 在进入 fn 前校验入参契约（宿主仍继续独立复验）。
func (s *Server) ToolWithSchema(name string, inputSchema pluginapi.ObjectSpec, fn ToolHandler) error {
	if !pluginapi.IsValidLocalName(name) {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("invalid tool name %q", name))
	}
	if fn == nil {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "tool handler must not be nil")
	}
	if err := inputSchema.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.serving {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "cannot register tool while server is running")
	}
	if _, exists := s.tools[name]; exists {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("duplicate tool handler %q", name))
	}
	s.tools[name] = fn
	s.toolSpecs[name] = cloneObjectSpec(inputSchema)
	return nil
}

func cloneObjectSpec(spec pluginapi.ObjectSpec) pluginapi.ObjectSpec {
	cp := pluginapi.ObjectSpec{
		Type:                 spec.Type,
		AdditionalProperties: spec.AdditionalProperties,
	}
	if len(spec.Properties) > 0 {
		cp.Properties = make(map[string]pluginapi.FieldSpec, len(spec.Properties))
		for k, v := range spec.Properties {
			cp.Properties[k] = v
		}
	}
	if len(spec.Required) > 0 {
		cp.Required = append([]string(nil), spec.Required...)
	}
	return cp
}

// On 注册只读生命周期钩子处理函数。
func (s *Server) On(hook pluginapi.Hook, fn HookHandler) error {
	if !pluginapi.ValidHook(hook) {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unsupported hook %q", hook))
	}
	if fn == nil {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "hook handler must not be nil")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.serving {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "cannot register hook while server is running")
	}
	if _, exists := s.hooks[hook]; exists {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("duplicate hook handler %q", hook))
	}
	s.hooks[hook] = fn
	return nil
}

// OnAction 注册声明式 UI 动作处理函数。
func (s *Server) OnAction(fn ActionHandler) error {
	if fn == nil {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "action handler must not be nil")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.serving {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "cannot register action handler while server is running")
	}
	if s.onAction != nil {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "action handler already registered")
	}
	s.onAction = fn
	return nil
}

func (s *Server) getTool(name string) ToolHandler {
	s.mu.RLock()
	fn := s.tools[name]
	s.mu.RUnlock()
	return fn
}

func (s *Server) getToolSpec(name string) (pluginapi.ObjectSpec, bool) {
	s.mu.RLock()
	spec, ok := s.toolSpecs[name]
	s.mu.RUnlock()
	return spec, ok
}

func (s *Server) getHook(hook pluginapi.Hook) HookHandler {
	s.mu.RLock()
	fn := s.hooks[hook]
	s.mu.RUnlock()
	return fn
}

func (s *Server) getAction() ActionHandler {
	s.mu.RLock()
	fn := s.onAction
	s.mu.RUnlock()
	return fn
}

// Serve 在给定的双向流 in/out 上运行 Plume v1 协议主循环，直至收到 shutdown、stdin EOF、协议错误或 ctx 取消。
func (s *Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if in == nil || out == nil {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "in and out streams are required")
	}
	if err := s.identity.Validate(); err != nil {
		return err
	}

	s.mu.Lock()
	if s.serving {
		s.mu.Unlock()
		return pluginapi.NewError(pluginapi.CodeBusy, "server is already serving")
	}
	if err := s.validateRegisteredToolSchemasLocked(); err != nil {
		s.mu.Unlock()
		return err
	}
	s.serving = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.serving = false
		s.mu.Unlock()
	}()

	p := newPeer(ctx, s, out)
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		p.runReadLoop(in)
	}()

	select {
	case <-p.sessionCtx.Done():
	case <-readDone:
	}

	// 退出 Serve 前先取消并等待在途业务处理协程收尾，避免调用方重启或关闭资源时发生竞态。
	p.cancelSession()
	p.businessWG.Wait()
	p.writer.close()
	<-p.writer.done

	p.mu.Lock()
	termErr := p.termErr
	p.mu.Unlock()

	if termErr != nil {
		return termErr
	}
	select {
	case <-p.shutdownDone:
		return nil
	default:
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return nil
}

// Run 封装 os.Stdin 与 os.Stdout 调用 Serve。
func (s *Server) Run(ctx context.Context) error {
	return s.Serve(ctx, os.Stdin, os.Stdout)
}

func (s *Server) validateRegisteredToolSchemasLocked() error {
	if len(s.tools) == 0 {
		return nil
	}
	names := make([]string, 0, len(s.tools))
	for name := range s.tools {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		spec, ok := s.toolSpecs[name]
		if !ok {
			return pluginapi.NewError(pluginapi.CodeInvalidManifest, fmt.Sprintf("tool %q is missing an input schema; bind it via ToolWithSchema or WithManifest before Serve", name))
		}
		if err := spec.Validate(); err != nil {
			return pluginapi.NewError(pluginapi.CodeInvalidManifest, fmt.Sprintf("tool %q has invalid input schema: %v", name, err))
		}
	}
	return nil
}
