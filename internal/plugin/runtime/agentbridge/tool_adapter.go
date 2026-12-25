// tool_adapter.go 实现外部插件工具到 agent.Tool / ToolMetadataProvider / TopLevelOnlyTool 的适配器、
// 调用上下文绑定与流式 tool.progress 转发。
package agentbridge

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
)

var callIDSeq atomic.Uint64

var (
	_ agent.Tool                 = (*externalTool)(nil)
	_ agent.ToolMetadataProvider = (*externalTool)(nil)
	_ agent.TopLevelOnlyTool     = (*externalTool)(nil)
)

// externalTool 将单个外部插件 ToolDef 适配为 agent.Registry 可发现与执行的标准工具。
type externalTool struct {
	bridge        *Bridge
	pluginID      string
	qualifiedName string
	def           pluginapi.ToolDef
	aliases       []string
	schema        map[string]any
	invoker       ToolInvoker
	binder        CallBinder
	removed       atomic.Bool
}

func newExternalTool(
	bridge *Bridge,
	pluginID string,
	qualifiedName string,
	def pluginapi.ToolDef,
	aliases []string,
	invoker ToolInvoker,
	binder CallBinder,
) *externalTool {
	cpDef := def
	if len(def.Aliases) > 0 {
		cpDef.Aliases = append([]string(nil), def.Aliases...)
	}
	if len(def.InputSchema) > 0 {
		cpDef.InputSchema = append(json.RawMessage(nil), def.InputSchema...)
	}
	var cpAliases []string
	if len(aliases) > 0 {
		cpAliases = append([]string(nil), aliases...)
	}
	return &externalTool{
		bridge:        bridge,
		pluginID:      pluginID,
		qualifiedName: qualifiedName,
		def:           cpDef,
		aliases:       cpAliases,
		schema:        parseInputSchema(def.InputSchema),
		invoker:       invoker,
		binder:        binder,
	}
}

func (t *externalTool) markRemoved()    { t.removed.Store(true) }
func (t *externalTool) isRemoved() bool { return t == nil || t.removed.Load() }

// Aliases 返回该工具解析后不与宿主冲突的别名元数据副本。
func (t *externalTool) Aliases() []string {
	if t == nil || len(t.aliases) == 0 {
		return nil
	}
	return append([]string(nil), t.aliases...)
}

// Definition 返回发给模型的标准 JSON Schema 工具声明（返回深拷贝避免并发修改）。
func (t *externalTool) Definition() llm.ToolDefinition {
	desc := strings.TrimSpace(t.def.Description)
	if desc == "" {
		desc = strings.TrimSpace(t.def.Title)
	}
	if desc == "" {
		desc = t.qualifiedName
	}
	return llm.ToolDefinition{
		Name:        t.qualifiedName,
		Description: desc,
		InputSchema: cloneJSONMap(t.schema),
	}
}

// ReadOnly 返回工具是否声明为只读（决定并发批执行及只读模式放行资格）。
func (t *externalTool) ReadOnly() bool {
	return t.def.ReadOnly
}

// Meta 返回用于工具排序、延迟分池与上下文用量分桶的插件工具元数据。
// 官方保留命名空间 plume.* 归属内置契约插件，默认直曝；若清单单向声明 Defer: true 则主动进入延迟池。
func (t *externalTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{
		Name:     t.qualifiedName,
		Kind:     prompt.ToolKind(strings.TrimSpace(t.def.Kind)),
		Plugin:   t.pluginID,
		Builtin:  strings.HasPrefix(strings.TrimSpace(t.pluginID), "plume."),
		Defer:    t.def.Defer,
		Category: strings.TrimSpace(t.def.Category),
	}
}

// TopLevelOnly 透传清单声明的顶层会话专属约束，子会话自动隔离隐藏。
func (t *externalTool) TopLevelOnly() bool {
	return t.def.TopLevelOnly
}

// SessionScope 透传清单声明的会话可见作用域（"" 或 "plugin_owned"）。
func (t *externalTool) SessionScope() string {
	return strings.TrimSpace(t.def.SessionScope)
}

// Execute 执行外部插件工具：依次执行移除拦截、只读模式守卫、CallContext 绑定、进度流转发与富结果映射。
func (t *externalTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	if t.isRemoved() {
		return agent.ToolOutput{
			Content: fmt.Sprintf("External plugin tool %s has been removed or unloaded.", t.qualifiedName),
			IsError: true,
			Summary: fmt.Sprintf("%s: unavailable", t.qualifiedName),
		}
	}
	if tc != nil && tc.EffectiveReadOnly && !t.def.ReadOnly {
		return agent.ToolOutput{
			Content: fmt.Sprintf("Tool %s is blocked in read-only mode because it is not declared read-only.", t.qualifiedName),
			IsError: true,
			Status:  "denied",
			Summary: fmt.Sprintf("%s: denied in read-only mode", t.qualifiedName),
		}
	}
	if t.invoker == nil {
		return agent.ToolOutput{
			Content: fmt.Sprintf("External plugin invoker is unavailable for tool %s.", t.qualifiedName),
			IsError: true,
			Summary: fmt.Sprintf("%s: invoker unavailable", t.qualifiedName),
		}
	}
	if ctx == nil {
		ctx = context.Background()
	}

	callID := resolveCallID(tc)
	if t.binder != nil {
		t.binder.BindCall(callID, t.pluginID, "", 0, tc)
		if tb, ok := t.binder.(interface{ BindCallTool(string, string) }); ok {
			tb.BindCallTool(callID, t.qualifiedName)
		}
		defer t.binder.UnbindCall(callID)
	}

	call := buildToolCall(callID, t.def.Name, tc, input)
	call.ApprovalScope = sessionApprovalScope(ctx, tc)
	onProgress := func(p pluginapi.ToolProgress) {
		if tc == nil {
			return
		}
		if chunk := formatToolProgress(p); chunk != "" {
			tc.EmitOutput(chunk)
		}
	}

	res, err := t.invoker.CallToolWithContext(ctx, t.qualifiedName, call, onProgress)
	if err != nil {
		return mapInvokeError(t.qualifiedName, err)
	}
	var resolveMedia MediaRefResolver
	if t.bridge != nil {
		resolveMedia = t.bridge.resolveMedia
	}
	return mapToolResult(ctx, call.SessionID, resolveMedia, res)
}

func buildToolCall(callID, localName string, tc *agent.ToolContext, input json.RawMessage) pluginapi.ToolCall {
	trimmed := bytes.TrimSpace(input)
	if len(trimmed) == 0 {
		trimmed = json.RawMessage(`{}`)
	} else {
		trimmed = append(json.RawMessage(nil), trimmed...)
	}
	call := pluginapi.ToolCall{
		CallID: callID,
		Tool:   localName,
		Input:  trimmed,
	}
	if tc != nil {
		call.SessionID = tc.SessionID
		call.CWD = tc.Scope.CWD
		call.ReadOnly = tc.EffectiveReadOnly
		call.PermissionMode = string(tc.Permission)
	}
	return call
}

// sessionApprovalScope 取会话上记的批准共享域（插件开会话或开轮时给的），工具调用带上它，同一域里的会话可以共用批准过的东西；
// 读不到会话时不带，插件照旧按会话单独批准。宿主只把它发给内置插件（见 plugin/host 的工具分发）。
func sessionApprovalScope(ctx context.Context, tc *agent.ToolContext) string {
	if tc == nil || tc.Store == nil || tc.SessionID == "" {
		return ""
	}
	sum, err := tc.Store.Get(ctx, tc.SessionID)
	if err != nil {
		return ""
	}
	return sum.ApprovalScope
}

func resolveCallID(tc *agent.ToolContext) string {
	if tc != nil {
		if id := strings.TrimSpace(tc.CallID); id != "" {
			return id
		}
	}
	seq := callIDSeq.Add(1)
	var b [6]byte
	if _, err := rand.Read(b[:]); err == nil {
		return fmt.Sprintf("extcall-%d-%s", seq, hex.EncodeToString(b[:]))
	}
	return fmt.Sprintf("extcall-%d", seq)
}

func formatToolProgress(p pluginapi.ToolProgress) string {
	stage := strings.TrimSpace(p.Stage)
	msg := strings.TrimSpace(p.Message)

	var header string
	switch {
	case stage != "" && msg != "":
		header = fmt.Sprintf("[%s] %s", stage, msg)
	case stage != "":
		header = fmt.Sprintf("[%s]", stage)
	case msg != "":
		header = msg
	}
	if p.Percent > 0 && p.Percent <= 100 {
		pct := strconv.FormatFloat(p.Percent, 'f', -1, 64) + "%"
		if header != "" {
			header += " (" + pct + ")"
		} else {
			header = pct
		}
	}

	if p.Chunk != "" {
		if header == "" {
			return p.Chunk
		}
		return header + "\n" + p.Chunk
	}
	if header == "" {
		return ""
	}
	return header + "\n"
}
