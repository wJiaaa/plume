// approval.go 实现原生浏览器工具的站点/文件审批缓存、批准共享域、导航前置 CheckAgentNavigation 拦截
// 以及批处理短路保护；严格禁止将云元数据（ForceHuman / AllowAlways=false）写入任何已批白名单。
package tools

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"

	webpage "plume/internal/app/desktop/bridge/web/page"
	"plume/internal/app/state/kit/browserdata"
	"plume/internal/core/agent"
)

func (t *Toolkit) checkShortCircuit(sessionID string) (string, bool) {
	st := t.loadState().sessions[normalizeSessionKey(sessionID)]
	if st != nil && st.shortCircuitReason != "" {
		return st.shortCircuitReason, true
	}
	return "", false
}

func (t *Toolkit) recordShortCircuit(sessionID, reason string) {
	trimmed := strings.TrimSpace(reason)
	if trimmed == "" {
		return
	}
	key := normalizeSessionKey(sessionID)
	t.mutate(func(next *toolkitState) bool {
		st := next.ensureSession(key)
		if st.shortCircuitReason != "" {
			return false
		}
		st.shortCircuitReason = trimmed
		return true
	})
}

func (t *Toolkit) clearShortCircuit(sessionID string) {
	rawKey := normalizeSessionKey(sessionID)
	poolKey := normalizeSessionKey(t.resolvePoolSID(sessionID))
	t.mutate(func(next *toolkitState) bool {
		changed := false
		for _, k := range []string{rawKey, poolKey} {
			if st := next.sessions[k]; st != nil && st.shortCircuitReason != "" {
				st.shortCircuitReason = ""
				changed = true
			}
		}
		return changed
	})
}

func (t *Toolkit) approvalScope(sessionID string) string {
	if t != nil && t.opts.ResolveApprovalScope != nil {
		return strings.TrimSpace(t.opts.ResolveApprovalScope(sessionID))
	}
	return ""
}

// isTargetApproved 判断目标站点或本地文件是否已在当前会话/共享域获批。
// 云元数据目标（target.isMetadata）永不命中任何会话或共享域缓存，每次必须重新走人工确认。
func (t *Toolkit) isTargetApproved(sessionID string, target classifiedTarget) bool {
	if target.isMetadata {
		return false
	}
	state := t.loadState()
	if target.resolved.Kind == webpage.TargetHTTP {
		if scope := t.approvalScope(sessionID); scope != "" {
			if state.scopeOrigins[scope][target.origin] {
				return true
			}
		}
		if st := state.sessions[normalizeSessionKey(sessionID)]; st != nil && st.approvedOrigins[target.origin] {
			return true
		}
		if svc := t.Service(); svc != nil && svc.BrowserManager() != nil {
			return svc.BrowserManager().IsOriginApproved(sessionID, target.origin)
		}
		return false
	}
	if st := state.sessions[normalizeSessionKey(sessionID)]; st != nil && st.approvedFiles[target.resolved.LocalPath] {
		return true
	}
	if svc := t.Service(); svc != nil && svc.BrowserManager() != nil {
		return svc.BrowserManager().IsFileApproved(sessionID, target.resolved.LocalPath)
	}
	return false
}

// isOriginApprovedForNav 供 CheckAgentNavigation 使用的规范化已批检查回调；云元数据恒返回 false。
func (t *Toolkit) isOriginApprovedForNav(sessionID, rawOrigin string) bool {
	_, origin, host, ok := webpage.NormalizeOrigin(rawOrigin)
	if !ok || browserdata.IsCloudMetadataHost(host) {
		return false
	}
	state := t.loadState()
	if scope := t.approvalScope(sessionID); scope != "" && state.scopeOrigins[scope][origin] {
		return true
	}
	if st := state.sessions[normalizeSessionKey(sessionID)]; st != nil && st.approvedOrigins[origin] {
		return true
	}
	if svc := t.Service(); svc != nil && svc.BrowserManager() != nil {
		return svc.BrowserManager().IsOriginApproved(sessionID, origin)
	}
	return false
}

// markTargetApproved 将普通已审批目标记入会话白名单、共享域及 BrowserManager。
// 当目标为云元数据（isMetadata）或仅单次人工放行（!allowPersist）时绝不写入任何缓存。
func (t *Toolkit) markTargetApproved(sessionID string, target classifiedTarget, allowPersist bool) {
	if target.isMetadata || !allowPersist {
		return
	}
	key := normalizeSessionKey(sessionID)
	scope := t.approvalScope(sessionID)
	t.mutate(func(next *toolkitState) bool {
		st := next.ensureSession(key)
		if target.resolved.Kind == webpage.TargetHTTP {
			st.approvedOrigins[target.origin] = true
			if scope != "" {
				if next.scopeOrigins[scope] == nil {
					next.scopeOrigins[scope] = map[string]bool{}
				}
				next.scopeOrigins[scope][target.origin] = true
			}
			return true
		}
		st.approvedFiles[target.resolved.LocalPath] = true
		return true
	})
	if svc := t.Service(); svc != nil && svc.BrowserManager() != nil {
		if target.resolved.Kind == webpage.TargetLocalHTML {
			svc.BrowserManager().ApproveFile(sessionID, target.resolved.LocalPath)
		} else {
			svc.BrowserManager().ApproveOrigin(sessionID, target.origin)
		}
	}
}

// approveNavigationTarget 在发起任何真实网络导航或建页前先执行 CheckAgentNavigation 策略校验与人工审批：
// 1. 云元数据目标强制 MustAskHuman + BypassNonExempt + AllowAlways=false，批准后绝不写入任何白名单；
// 2. 普通未获批目标走 CheckAgentNavigation 拦截并弹出审批卡，拒绝时直接返回错误且不触发网络请求。
func (t *Toolkit) approveNavigationTarget(
	ctx context.Context,
	op *browserOp,
	poolSID string,
	currentURL string,
	target classifiedTarget,
	extraReason string,
) (bool, agent.ToolOutput) {
	if target.resolved.Kind == webpage.TargetHTTP {
		allowed, navReason := webpage.CheckAgentNavigation(currentURL, target.resolved.URL, func(origin string) bool {
			return t.isOriginApprovedForNav(poolSID, origin)
		})
		if allowed && !target.isMetadata {
			return true, agent.ToolOutput{}
		}
		if extraReason == "" {
			extraReason = navReason
		}
	} else if t.isTargetApproved(poolSID, target) {
		return true, agent.ToolOutput{}
	}
	if !target.isMetadata && t.useOncePermit(op, poolSID, targetApprovalKind(target), target.origin) {
		return true, agent.ToolOutput{}
	}

	ok, out := t.requestTargetApproval(ctx, op, poolSID, target, extraReason)
	if !ok {
		return false, out
	}
	// 仅对非云元数据目标持久化会话白名单；云元数据必须每次重新人工审批。
	t.markTargetApproved(poolSID, target, !target.isMetadata)
	return true, agent.ToolOutput{}
}

func targetApprovalKind(target classifiedTarget) string {
	if target.resolved.Kind == webpage.TargetLocalHTML {
		return "local_file"
	}
	return "navigation"
}

func (t *Toolkit) requestTargetApproval(
	ctx context.Context,
	op *browserOp,
	poolSID string,
	target classifiedTarget,
	hostDenyReason string,
) (bool, agent.ToolOutput) {
	kind := targetApprovalKind(target)
	reason := strings.TrimSpace(hostDenyReason)
	allowAlways := op.allowAlways(true)
	if target.isMetadata {
		reason = "Target matches cloud metadata / SSRF protection blocklist; human confirmation is required every time and cannot be permanently allowed."
		allowAlways = false
	}
	title := fmt.Sprintf("Open %s in built-in browser", target.label)
	if op.tc == nil {
		msg := fmt.Sprintf("approval context unavailable for %s", target.label)
		if op.plugin != nil && !target.isMetadata {
			// 插件不在工具调用里就没有审批卡可弹，把请求留在浏览器面板，用户在那里批准后插件再试。
			t.recordBlockedApproval(op, poolSID, kind, title, cmp.Or(reason, target.resolved.URL), target.origin, target.subject, allowAlways)
			msg = fmt.Sprintf("%s is not approved; the user can approve it in the browser panel, then try again", target.label)
		}
		t.tripShortCircuit(op, poolSID, msg)
		return false, agent.ToolOutput{Content: msg, IsError: true, Status: "denied"}
	}
	approvalID := t.recordPendingApproval(poolSID, kind, title, cmp.Or(reason, target.resolved.URL), target.origin, target.subject, allowAlways)
	dec, err := op.tc.Approve(ctx, agent.ApprovalRequest{
		ID:              approvalID,
		ToolName:        ToolBrowserOpen,
		Title:           title,
		Summary:         target.label,
		Reason:          reason,
		Detail:          target.resolved.URL,
		Subject:         target.subject,
		Plugin:          op.grantNamespace(),
		AllowAlways:     allowAlways,
		MustAskHuman:    target.isMetadata,
		BypassNonExempt: target.isMetadata,
	})
	t.removePendingApproval(poolSID, approvalID)
	if err != nil {
		t.tripShortCircuit(op, poolSID, err.Error())
		return false, op.fail(fmt.Errorf("approval error: %w", err))
	}
	if !dec.Approved() {
		msg := fmt.Sprintf("user denied opening %s in built-in browser", target.label)
		t.tripShortCircuit(op, poolSID, msg)
		return false, agent.BuildDeniedToolOutput(ctx, dec, reason, msg, msg)
	}
	return true, agent.ToolOutput{}
}

// PendingApprovals 返回指定会话池当前挂起的浏览器受阻审批列表副本。
func (t *Toolkit) PendingApprovals(sessionID string) []PendingApproval {
	poolSID := t.resolvePoolSID(sessionID)
	st := t.loadState().sessions[normalizeSessionKey(poolSID)]
	if st == nil || len(st.pendingApprovals) == 0 {
		return nil
	}
	return append([]PendingApproval(nil), st.pendingApprovals...)
}

// ResolvePanelApproval 结算浏览器面板横幅上的人工审批操作并移除对应待审条目。
// 安全不变量：仅当 approved && always && ap.AllowAlways 且非 eval 且非云元数据主机时才写入会话白名单；
// 点「允许一次」（always==false）只留下一次性凭据，供被拦的发起方重试一次；任何云元数据目标两样都不给，避免击穿单次审批与 SSRF 防护。
func (t *Toolkit) ResolvePanelApproval(sessionID, approvalID string, approved, always bool) {
	if t == nil || strings.TrimSpace(approvalID) == "" {
		return
	}
	poolSID := t.resolvePoolSID(sessionID)
	ap, found := t.popPendingApproval(poolSID, approvalID)
	if !found || !approved || strings.EqualFold(ap.Kind, "eval") {
		return
	}
	if !always || !ap.AllowAlways {
		t.grantOncePermit(poolSID, ap)
		return
	}
	rawOrigin := strings.TrimSpace(ap.Origin)
	if rawOrigin == "" {
		return
	}
	if ap.Kind == "local_file" {
		if target, err := classifyTarget(rawOrigin, webpage.PolicyOptions{
			CWD:     t.resolveCWD(nil, poolSID),
			DataDir: t.opts.DataDir,
		}); err == nil && target.resolved.Kind == webpage.TargetLocalHTML {
			t.markTargetApproved(poolSID, target, true)
			t.clearShortCircuit(poolSID)
		}
		return
	}
	_, canonical, host, ok := webpage.NormalizeOrigin(rawOrigin)
	if !ok || browserdata.IsCloudMetadataHost(host) {
		return
	}
	t.markTargetApproved(poolSID, classifiedTarget{
		resolved: webpage.ResolvedTarget{Kind: webpage.TargetHTTP, URL: canonical},
		origin:   canonical,
		host:     host,
	}, true)
	t.clearShortCircuit(poolSID)
}

func (t *Toolkit) popPendingApproval(poolSID, approvalID string) (PendingApproval, bool) {
	key := normalizeSessionKey(poolSID)
	var matched PendingApproval
	removed := false
	t.mutate(func(next *toolkitState) bool {
		matched = PendingApproval{}
		removed = false
		st := next.sessions[key]
		if st == nil || len(st.pendingApprovals) == 0 {
			return false
		}
		kept := make([]PendingApproval, 0, len(st.pendingApprovals))
		for _, item := range st.pendingApprovals {
			if item.ApprovalID == approvalID {
				matched = item
				removed = true
				continue
			}
			kept = append(kept, item)
		}
		if !removed {
			return false
		}
		st.pendingApprovals = kept
		return true
	})
	if removed && t.opts.OnPendingChanged != nil {
		t.opts.OnPendingChanged(poolSID)
	}
	return matched, removed
}

// recordPendingApproval 把有审批卡在等的请求同步显示到浏览器面板，返回与审批卡共用的编号。
func (t *Toolkit) recordPendingApproval(poolSID, kind, title, summary, origin, subject string, allowAlways bool) string {
	return t.putPendingApproval(poolSID, "", kind, title, summary, origin, subject, allowAlways)
}

// recordBlockedApproval 把已经被拦下、没有审批卡在等的请求留在浏览器面板，用户批准后由发起方重试。
func (t *Toolkit) recordBlockedApproval(op *browserOp, poolSID, kind, title, summary, origin, subject string, allowAlways bool) {
	t.putPendingApproval(poolSID, op.requester(), kind, title, summary, origin, subject, allowAlways)
}

func (t *Toolkit) putPendingApproval(poolSID, blockedBy, kind, title, summary, origin, subject string, allowAlways bool) string {
	normKind := cmp.Or(strings.ToLower(strings.TrimSpace(kind)), "navigation")
	normOrigin := strings.TrimSpace(origin)
	if isBlankOrUncommittedURL(normOrigin) {
		return ""
	}
	if _, canonical, host, ok := webpage.NormalizeOrigin(normOrigin); ok {
		normOrigin = canonical
		if browserdata.IsCloudMetadataHost(host) {
			allowAlways = false
		}
	}
	key := normalizeSessionKey(poolSID)
	var id string
	t.mutate(func(next *toolkitState) bool {
		st := next.ensureSession(key)
		now := time.Now().Unix()
		for i, item := range st.pendingApprovals {
			if strings.EqualFold(item.Kind, normKind) && strings.EqualFold(item.Origin, normOrigin) {
				id = item.ApprovalID
				if item.blockedBy == "" {
					// 同一站点已有审批卡在等，点了由卡片放行，不能再额外攒下一次。
					blockedBy = ""
				}
				st.pendingApprovals[i] = PendingApproval{
					ApprovalID:  item.ApprovalID,
					Kind:        normKind,
					Title:       browserdata.SanitizeSingleLine(title, 256),
					Summary:     browserdata.SanitizeSingleLine(summary, 512),
					Origin:      normOrigin,
					Subject:     strings.TrimSpace(subject),
					AllowAlways: item.AllowAlways && allowAlways,
					CreatedAt:   now,
					blockedBy:   blockedBy,
				}
				return true
			}
		}
		next.approvalSeq++
		id = fmt.Sprintf("appr-%d", next.approvalSeq)
		st.pendingApprovals = append(st.pendingApprovals, PendingApproval{
			ApprovalID:  id,
			Kind:        normKind,
			Title:       browserdata.SanitizeSingleLine(title, 256),
			Summary:     browserdata.SanitizeSingleLine(summary, 512),
			Origin:      normOrigin,
			Subject:     strings.TrimSpace(subject),
			AllowAlways: allowAlways,
			CreatedAt:   now,
			blockedBy:   blockedBy,
		})
		if len(st.pendingApprovals) > 32 {
			st.pendingApprovals = st.pendingApprovals[len(st.pendingApprovals)-32:]
		}
		return true
	})
	if t.opts.OnPendingChanged != nil {
		t.opts.OnPendingChanged(poolSID)
	}
	return id
}

func (t *Toolkit) removePendingApproval(poolSID, approvalID string) {
	if strings.TrimSpace(approvalID) == "" {
		return
	}
	key := normalizeSessionKey(poolSID)
	removed := false
	t.mutate(func(next *toolkitState) bool {
		removed = false
		st := next.sessions[key]
		if st == nil || len(st.pendingApprovals) == 0 {
			return false
		}
		kept := make([]PendingApproval, 0, len(st.pendingApprovals))
		for _, item := range st.pendingApprovals {
			if item.ApprovalID == approvalID {
				removed = true
				continue
			}
			kept = append(kept, item)
		}
		if !removed {
			return false
		}
		st.pendingApprovals = kept
		return true
	})
	if removed && t.opts.OnPendingChanged != nil {
		t.opts.OnPendingChanged(poolSID)
	}
}

func (t *Toolkit) clearPendingApprovalsForOrigin(poolSID, kind, rawURL string) {
	_, canonical, _, _ := webpage.NormalizeOrigin(rawURL)
	target := cmp.Or(canonical, strings.TrimSpace(rawURL))
	if target == "" {
		return
	}
	normKind := strings.ToLower(strings.TrimSpace(kind))
	key := normalizeSessionKey(poolSID)
	changed := false
	t.mutate(func(next *toolkitState) bool {
		changed = false
		st := next.sessions[key]
		if st == nil || len(st.pendingApprovals) == 0 {
			return false
		}
		kept := make([]PendingApproval, 0, len(st.pendingApprovals))
		for _, item := range st.pendingApprovals {
			if (normKind == "" || strings.EqualFold(item.Kind, normKind)) && strings.EqualFold(item.Origin, target) {
				changed = true
				continue
			}
			kept = append(kept, item)
		}
		if !changed {
			return false
		}
		st.pendingApprovals = kept
		return true
	})
	if changed && t.opts.OnPendingChanged != nil {
		t.opts.OnPendingChanged(poolSID)
	}
}

func shortCircuitOutput(op, reason string) agent.ToolOutput {
	msg := fmt.Sprintf("short-circuited %s: previous browser action in this reply failed (%s); inspect current page state before continuing", op, reason)
	return agent.ToolOutput{Content: msg, IsError: true, Summary: "short-circuited browser action"}
}
