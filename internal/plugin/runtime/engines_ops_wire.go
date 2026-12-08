// engines_ops_wire.go 提供外部执行引擎按目录分桶斜杠命令入口、按全量/单插件清理会话存储与请求参数消毒辅助。
package pluginruntime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

// EngineSlashCommands 返回指定外部引擎最近一次同步缓存的斜杠命令快照。
func (rt *Runtime) EngineSlashCommands(providerID, managedBy string) []pluginapi.EngineSlashCommand {
	return rt.EngineSlashCommandsForCWD(providerID, managedBy, "")
}

// EngineSlashCommandsForCWD 返回指定外部引擎在目标工作目录下的斜杠命令快照（未命中时异步刷新且不阻塞调用方）。
func (rt *Runtime) EngineSlashCommandsForCWD(providerID, managedBy, cwd string) []pluginapi.EngineSlashCommand {
	if rt == nil || rt.agentReg == nil {
		return nil
	}
	return rt.agentReg.CommandsForCWD(providerID, managedBy, cwd)
}

// ClearPluginSessionStore 清理指定会话下全部插件持久化在 session_store 中的条目并推送 state.sync 通知。
func (rt *Runtime) ClearPluginSessionStore(ctx context.Context, sessionID string) error {
	if rt == nil || rt.capRouter == nil {
		return nil
	}
	_, err := rt.capRouter.ClearSessionStore(ctx, sessionID)
	return err
}

// ClearPluginSessionStoreForPlugin 仅清理指定插件在 session_store 中对应会话的绑定文件并向该插件推送 state.sync，
// 避免多引擎历史截断重置时误伤同一会话内其他无关插件的持久化状态。
func (rt *Runtime) ClearPluginSessionStoreForPlugin(ctx context.Context, pluginID, sessionID string) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if rt == nil || rt.dataDir == "" {
		return nil
	}
	pid, sid := strings.TrimSpace(pluginID), strings.TrimSpace(sessionID)
	if !isSafeStorageSegment(pid) || !isSafeStorageSegment(sid) {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid pluginId or sessionId")
	}
	root := filepath.Join(rt.dataDir, "plugin-data")
	plugDir := filepath.Join(root, pid)
	sessDir := filepath.Join(plugDir, "session-store")
	for _, dir := range []string{root, plugDir, sessDir} {
		info, err := os.Lstat(dir)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return pluginapi.NewError(pluginapi.CodePermissionDenied, "plugin session store path is not a regular directory")
		}
	}
	target := filepath.Join(sessDir, sid+".json")
	info, err := os.Lstat(target)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return pluginapi.NewError(pluginapi.CodePermissionDenied, "refusing symlink session store target")
	}
	if err := os.Remove(target); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	rt.onCapStateChanged(pid, "sessionStore", sid, "")
	return nil
}

func isSafeStorageSegment(raw string) bool {
	if raw == "" || raw == "." || raw == ".." || len(raw) > 200 {
		return false
	}
	if strings.ContainsAny(raw, `/\`) || strings.IndexByte(raw, 0) >= 0 || strings.Contains(raw, "..") {
		return false
	}
	return filepath.Base(raw) == raw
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
