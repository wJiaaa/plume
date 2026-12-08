// engines_ops_wire.go 定义外部执行引擎纯 Go 标量传输结构、按目录分桶斜杠命令入口与会话存储清理门面。
package pluginruntime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

// EngineMediaRef 描述随外部引擎回合传递的媒体附件引用（纯 Go 标量契约）。
type EngineMediaRef struct {
	Ref      string
	MediaURI string
	MIME     string
	Filename string
	Bytes    int64
}

// EngineMCPServer 描述宿主向外部引擎透传的单条 HTTP MCP 服务器配置（纯 Go 标量契约）。
type EngineMCPServer struct {
	Name    string
	URL     string
	Headers map[string]string
}

// EngineSlashCommand 描述外部执行引擎暴露的单条 `/` 斜杠命令元数据（纯 Go 标量契约）。
type EngineSlashCommand struct {
	EngineID     string
	Name         string
	Description  string
	ArgumentHint string
}

// EngineTurnInput 描述发起外部执行引擎单回合流式执行所需的全部参数。
type EngineTurnInput struct {
	TurnID             string
	SessionID          string
	EngineID           string
	ModelID            string
	Text               string
	DisplayText        string
	CWD                string
	ExtraRoots         []string
	PermissionMode     string
	ThinkingEffort     string
	ReadOnly           bool
	Continue           bool
	Action             string
	ResetSession       bool
	KeepTurns          int
	SourceSessionID    string
	Attachments        []EngineMediaRef
	SystemPromptAppend string
	Briefing           string
	MCPServers         []EngineMCPServer
}

// EngineTurnEvent 描述外部执行引擎回合执行期间上行的单条流式事件。
type EngineTurnEvent struct {
	TurnID       string
	SessionID    string
	Kind         string
	Text         string
	ToolCallID   string
	ToolName     string
	ToolInput    json.RawMessage
	ToolOutput   string
	DiffPath     string
	DiffOld      string
	DiffNew      string
	IsError      bool
	Attempt      int
	MaxAttempts  int
	RetryAfterMs int
	UsedTokens   int
	WindowTokens int
}

// EngineTurnOutput 描述外部执行引擎单回合结束后的终态结果与 token 用量。
type EngineTurnOutput struct {
	StopReason       string
	ErrorMessage     string
	Text             string
	Thinking         string
	InputTokens      int
	OutputTokens     int
	CacheReadTokens  int
	CacheWriteTokens int
}

// EngineTurnSteerInput 描述向运行中的外部引擎回合追加指令的输入参数。
type EngineTurnSteerInput struct {
	TurnID, SessionID, EngineID, Text, PermissionMode string
	ReadOnly                                          *bool
}

// EngineSlashCommands 返回指定外部引擎供应商最近一次同步缓存的斜杠命令快照。
func (rt *Runtime) EngineSlashCommands(providerID, managedBy string) []EngineSlashCommand {
	return rt.EngineSlashCommandsForCWD(providerID, managedBy, "")
}

// EngineSlashCommandsForCWD 返回指定外部引擎在目标工作目录下的斜杠命令快照（未命中时异步刷新且不阻塞调用方）。
func (rt *Runtime) EngineSlashCommandsForCWD(providerID, managedBy, cwd string) []EngineSlashCommand {
	if rt == nil || rt.engineHub == nil {
		return nil
	}
	raw := rt.engineHub.CommandsForCWD(providerID, managedBy, cwd)
	return mapPluginSlashCommands(raw)
}

func mapPluginSlashCommands(raw []pluginapi.EngineSlashCommand) []EngineSlashCommand {
	if len(raw) == 0 {
		return nil
	}
	out := make([]EngineSlashCommand, len(raw))
	for i, c := range raw {
		out[i] = EngineSlashCommand{EngineID: c.EngineID, Name: c.Name, Description: c.Description, ArgumentHint: c.ArgumentHint}
	}
	return out
}

// ClearPluginSessionStore 清理指定会话下全部插件持久化在 session_store 中的条目并推送 state.sync 通知。
func (rt *Runtime) ClearPluginSessionStore(ctx context.Context, sessionID string) error {
	if rt == nil || rt.capRouter == nil {
		return nil
	}
	_, err := rt.capRouter.ClearSessionStore(ctx, sessionID)
	return err
}

func sanitizeEngineExtraRoots(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, min(len(raw), pluginapi.MaxEngineExtraRoots))
	for _, r := range raw {
		t := strings.TrimSpace(r)
		if t == "" || len(t) > 4096 || strings.IndexByte(t, 0) >= 0 {
			continue
		}
		if _, dup := seen[t]; dup {
			continue
		}
		seen[t] = struct{}{}
		out = append(out, t)
		if len(out) >= pluginapi.MaxEngineExtraRoots {
			break
		}
	}
	return out
}

func isUnknownExtraRootsErr(err error) bool {
	var perr *pluginapi.Error
	if !errors.As(err, &perr) || perr.Code != pluginapi.CodeInvalidArgument {
		return false
	}
	return strings.Contains(strings.ToLower(perr.Message), "extraroots")
}
