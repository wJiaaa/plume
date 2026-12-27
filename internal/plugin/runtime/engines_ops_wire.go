// engines_ops_wire.go 提供外部执行引擎按目录分桶斜杠命令入口、按全量/单插件清理会话存储与请求参数消毒辅助。
package pluginruntime

import (
	"context"
	"errors"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

// EngineSlashCommands 返回指定外部引擎最近一次同步缓存的全局斜杠命令快照（按规范 AgentID 查表）。
func (rt *Runtime) EngineSlashCommands(agentID string) []pluginapi.EngineSlashCommand {
	return rt.EngineSlashCommandsForCWD(agentID, "")
}

// EngineSlashCommandsForCWD 返回指定外部引擎在目标工作目录下的斜杠命令快照（按规范 AgentID 查表，未命中时异步刷新且不阻塞调用方）。
func (rt *Runtime) EngineSlashCommandsForCWD(agentID, cwd string) []pluginapi.EngineSlashCommand {
	if rt == nil || rt.agentReg == nil {
		return nil
	}
	return rt.agentReg.SlashCommands(agentID, cwd)
}

// ClearPluginSessionStore 清理指定会话下全部插件持久化在 session_store 中的条目并推送 state.sync 通知。
func (rt *Runtime) ClearPluginSessionStore(ctx context.Context, sessionID string) error {
	if rt == nil || rt.capRouter == nil {
		return nil
	}
	_, err := rt.capRouter.ClearSessionStore(ctx, sessionID)
	return err
}

// ClearPluginSessionStoreForPlugin 经 capimpl 统一文件锁清理指定插件在 session_store 中对应会话的绑定文件并推送 state.sync，
// 避免多引擎历史截断重置时误伤同一会话内其他无关插件的持久化状态或与并发 KV 写入竞态。
func (rt *Runtime) ClearPluginSessionStoreForPlugin(ctx context.Context, pluginID, sessionID string) error {
	if rt == nil || rt.capRouter == nil {
		return nil
	}
	_, err := rt.capRouter.ClearSessionStoreForPlugin(ctx, pluginID, sessionID)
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

func isUnknownTurnContextErr(err error) bool {
	var perr *pluginapi.Error
	if !errors.As(err, &perr) || perr.Code != pluginapi.CodeInvalidArgument {
		return false
	}
	return strings.Contains(strings.ToLower(perr.Message), "turncontext")
}

// foldLegacyTurnContext 为尚未宣告 engine.turn_context.v1 的旧版外部引擎插件将 TurnContext
// 无损合入 SystemPromptAppend（严格受 MaxEngineSystemPromptBytes 约束），确保旧插件零报错平滑降级。
func foldLegacyTurnContext(req *pluginapi.EngineTurnRequest) {
	if req == nil {
		return
	}
	tc := strings.TrimSpace(req.TurnContext)
	req.TurnContext = ""
	if tc == "" {
		return
	}
	base := strings.TrimSpace(req.SystemPromptAppend)
	if base == "" {
		req.SystemPromptAppend = truncateUTF8Bytes(tc, pluginapi.MaxEngineSystemPromptBytes)
		return
	}
	combined := base + "\n\n" + tc
	if len(combined) <= pluginapi.MaxEngineSystemPromptBytes {
		req.SystemPromptAppend = combined
		return
	}
	// 优先保留尾部动态回合上下文（含 P0 撤回/中断通知），对静态前缀做 UTF-8 安全裁切避免超限拒包。
	const sep = "\n\n"
	if len(tc) >= pluginapi.MaxEngineSystemPromptBytes {
		req.SystemPromptAppend = truncateUTF8Bytes(tc, pluginapi.MaxEngineSystemPromptBytes)
		return
	}
	availBase := pluginapi.MaxEngineSystemPromptBytes - len(tc) - len(sep)
	if availBase <= 0 {
		req.SystemPromptAppend = tc
		return
	}
	req.SystemPromptAppend = truncateUTF8Bytes(base, availBase) + sep + tc
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && cut < len(s) && (s[cut]&0xc0) == 0x80 {
		cut--
	}
	return s[:cut]
}
