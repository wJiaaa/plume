// visibility.go 实现侧边聊天跨会话互通与交办的可见性隔离规则（同 ProjectID / 同 Git CommonDir / SpawnOriginID 关联）。
package sidechat

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"plume/internal/core/session"
	"plume/internal/core/workspace/gitutil"
)

// PeerVisibilityCheck 校验目标会话 dst 对来源顶层主会话 src 是否可见。
// 仅放行未归档顶层会话，且必须满足以下条件之一：同 ProjectID、互为 SpawnOriginID 关联、或同 Git CommonDir（覆盖 worktree 与子目录）。
func PeerVisibilityCheck(ctx context.Context, src, dst session.Summary) (bool, string) {
	srcID := strings.TrimSpace(src.ID)
	dstID := strings.TrimSpace(dst.ID)
	if srcID == "" || dstID == "" || srcID == dstID {
		return false, "target must be a different session"
	}
	if dst.SessionKind() != session.SessionKindTop || dst.IsChild() || dst.IsSubsession() {
		return false, "target must be a top-level session"
	}
	if dst.Archived {
		return false, "target session is archived"
	}
	if src.Archived {
		return false, "source session is archived"
	}
	if srcProj := strings.TrimSpace(src.ProjectID); srcProj != "" && srcProj == strings.TrimSpace(dst.ProjectID) {
		return true, "project"
	}
	if isSpawnLinked(src, dst) {
		return true, "spawn"
	}
	srcCWD := strings.TrimSpace(src.CWD)
	dstCWD := strings.TrimSpace(dst.CWD)
	if srcCWD != "" && dstCWD != "" {
		srcCommon, err1 := gitutil.CommonDir(ctx, srcCWD)
		dstCommon, err2 := gitutil.CommonDir(ctx, dstCWD)
		if err1 == nil && err2 == nil && srcCommon != "" && srcCommon == dstCommon {
			return true, "git"
		}
	}
	return false, "target session is outside shared project, git repository, and spawn lineage"
}

func isSpawnLinked(a, b session.Summary) bool {
	aID, bID := strings.TrimSpace(a.ID), strings.TrimSpace(b.ID)
	aOrigin := strings.TrimSpace(a.SpawnOriginID())
	bOrigin := strings.TrimSpace(b.SpawnOriginID())
	if aOrigin != "" && aOrigin == bID {
		return true
	}
	if bOrigin != "" && bOrigin == aID {
		return true
	}
	if aOrigin != "" && bOrigin != "" && aOrigin == bOrigin {
		return true
	}
	return false
}

// ListVisiblePeers 从全部会话中筛选出对 parent 可见的未归档顶层兄弟会话。
func ListVisiblePeers(ctx context.Context, all []session.Summary, parent session.Summary) []session.Summary {
	var out []session.Summary
	for _, cand := range all {
		if ok, _ := PeerVisibilityCheck(ctx, parent, cand); ok {
			out = append(out, cand)
		}
	}
	return out
}

// ResolveVisiblePeer 先过滤可见顶层会话再按 ID、SpawnedFromMeta.Name 或标题解析，
// 防止跨项目存在性探测（Oracle）与不可见同名会话遮蔽本项目合法会话。
func ResolveVisiblePeer(ctx context.Context, all []session.Summary, parent session.Summary, targetQuery string) (session.Summary, error) {
	q := strings.TrimSpace(targetQuery)
	if q == "" {
		return session.Summary{}, errors.New("target session is required")
	}
	visible := ListVisiblePeers(ctx, all, parent)
	for i := range visible {
		if visible[i].ID == q {
			return visible[i], nil
		}
	}
	for i := range visible {
		if visible[i].SpawnedFromMeta != nil && strings.EqualFold(strings.TrimSpace(visible[i].SpawnedFromMeta.Name), q) {
			return visible[i], nil
		}
	}
	for i := range visible {
		if strings.EqualFold(strings.TrimSpace(visible[i].Title), q) {
			return visible[i], nil
		}
	}
	return session.Summary{}, fmt.Errorf("target session %q not found", q)
}

// FormatSideChatSenderLabel 生成侧边聊天向外寄信时的发件人显示标签：「主会话名（侧边聊天）」。
func FormatSideChatSenderLabel(parentTitle, parentID string) string {
	name := strings.TrimSpace(parentTitle)
	if name == "" {
		name = strings.TrimSpace(parentID)
	}
	if name == "" {
		name = "Main Chat"
	}
	return name + "（侧边聊天）"
}
