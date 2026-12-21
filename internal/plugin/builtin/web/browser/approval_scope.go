// approval_scope.go 实现批准共享域：宿主在工具调用里带上会话所属的批准共享域（如同一个拍档群），
// 同一域里任一会话批准过的网站，其他会话打开时不再重复询问；没带域的会话照旧各问各的。
// 只共享网站来源：本地文件、页面脚本（eval）和云元数据地址仍按会话单独批准；「始终允许」本来就是全局的，不受影响。
package browser

import (
	"context"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
)

// approvalScopes 记着每个会话带的批准共享域和每个域里批准过的网站来源，受 browserPlugin.mu 保护。
type approvalScopes struct {
	bySession map[string]string          // 会话 → 批准共享域
	origins   map[string]map[string]bool // 批准共享域 → 批准过的网站来源
}

// scoped 包一层工具处理函数：执行前先记下这次调用带的批准共享域。
func (p *browserPlugin) scoped(h pluginsdk.ToolHandler) pluginsdk.ToolHandler {
	return func(ctx context.Context, run pluginsdk.ToolRun) (pluginapi.ToolResult, error) {
		p.noteApprovalScope(run.Call.SessionID, run.Call.ApprovalScope)
		return h(ctx, run)
	}
}

// noteApprovalScope 记下会话的批准共享域；宿主每次调用都带会话上记的同一个值，空值表示这个会话不和别的会话共享。
func (p *browserPlugin) noteApprovalScope(sessionID, scope string) {
	key, scope := normalizeSessionKey(sessionID), strings.TrimSpace(scope)
	p.mu.Lock()
	defer p.mu.Unlock()
	if scope == "" {
		delete(p.scopes.bySession, key)
		return
	}
	if p.scopes.bySession == nil {
		p.scopes.bySession = map[string]string{}
	}
	p.scopes.bySession[key] = scope
}

// scopeApprovedLocked 判断会话所在的批准共享域里是否已有会话批准过这个网站来源；调用方持有 p.mu。
func (p *browserPlugin) scopeApprovedLocked(sessionID, origin string) bool {
	scope := p.scopes.bySession[normalizeSessionKey(sessionID)]
	return scope != "" && p.scopes.origins[scope][origin]
}

// shareApprovalLocked 把会话批准的网站来源记到它所在的批准共享域里；云元数据地址不共享。调用方持有 p.mu。
func (p *browserPlugin) shareApprovalLocked(sessionID, origin string) {
	scope := p.scopes.bySession[normalizeSessionKey(sessionID)]
	if scope == "" || origin == "" || isCloudMetadataURL(origin) {
		return
	}
	if p.scopes.origins == nil {
		p.scopes.origins = map[string]map[string]bool{}
	}
	if p.scopes.origins[scope] == nil {
		p.scopes.origins[scope] = map[string]bool{}
	}
	p.scopes.origins[scope][origin] = true
}
