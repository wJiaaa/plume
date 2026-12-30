// lifecycle.go 实现侧边聊天无 KV 会话生命周期（创建/枚举/消息检查/归属校验删除）、
// 面板纯值快照投影与派单候选同伴会话枚举（SQLite 单一事实源）。
package sidechat

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"plume/internal/app/shell/turnctl/collab"
	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/core/session"
)

// CreateSideChatSession 经宿主 Prefs 默认模型（回退父会话模型）创建新的侧聊子会话；Title 留空保留首轮自动命名。
// 若传入子会话 ID 则自动折叠至顶层父会话，并拒绝为已归档父会话创建新侧聊。
func (m *Module) CreateSideChatSession(ctx context.Context, parentID, initialPrompt string) (session.Summary, error) {
	if m == nil || m.svc == nil {
		return session.Summary{}, fmt.Errorf("%w: side-chat service unavailable", collab.ErrUnsupported)
	}
	parent, pid, err := resolveTopLevelParent(ctx, m.store(), parentID)
	if err != nil {
		return session.Summary{}, err
	}
	model := ""
	if m.cfg.DefaultModel != nil {
		model = strings.TrimSpace(m.cfg.DefaultModel())
	}
	promptText := strings.TrimSpace(initialPrompt)
	res, err := m.svc.Launch(ctx, collab.LaunchRequest{
		CallerOwner:     ModuleID,
		ParentSessionID: pid,
		ProjectID:       parent.ProjectID,
		CWD:             parent.CWD,
		Owner:           ModuleID,
		Role:            ModuleID,
		Kind:            "sidechat",
		Title:           "",
		Prompt:          promptText,
		StartTurn:       promptText != "",
		Model:           model,
		ThinkingEffort:  parent.ThinkingEffort,
	})
	if err != nil {
		return session.Summary{}, err
	}
	m.notifyListeners(pid)
	if st := m.store(); st != nil {
		if sum, gErr := st.Get(ctx, res.SessionID); gErr == nil {
			return sum, nil
		}
	}
	return session.Summary{
		ID:              res.SessionID,
		ParentSessionID: pid,
		Owner:           ModuleID,
		Title:           res.Title,
	}, nil
}

// ListSideChatSessionsForParent 从 SQLite 列出指定父会话下全部未归档侧聊子会话（按创建时间升序）。
func (m *Module) ListSideChatSessionsForParent(ctx context.Context, parentID string) ([]session.Summary, error) {
	st := m.store()
	pid := strings.TrimSpace(parentID)
	if st == nil || pid == "" {
		return nil, nil
	}
	all, err := st.List(ctx)
	if err != nil {
		return nil, err
	}
	var out []session.Summary
	for _, sum := range all {
		if !sum.Archived && isSideChatSummary(sum) && strings.TrimSpace(sum.ParentID()) == pid {
			out = append(out, sum)
		}
	}
	slices.SortFunc(out, func(a, b session.Summary) int {
		if c := cmp.Compare(a.CreatedAt, b.CreatedAt); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return out, nil
}

// SideSessionHasMessages 报告指定侧聊子会话是否已有消息；查询异常时保守返回 true 以保留关闭确认保护。
func (m *Module) SideSessionHasMessages(ctx context.Context, sideID string) bool {
	sid := strings.TrimSpace(sideID)
	st := m.store()
	if sid == "" || st == nil {
		return false
	}
	sum, err := st.Get(ctx, sid)
	if err != nil {
		return !errors.Is(err, session.ErrSessionNotFound)
	}
	if sum.MessageCount > 0 {
		return true
	}
	recs, rErr := st.Records(ctx, sid)
	if rErr != nil {
		return !errors.Is(rErr, session.ErrSessionNotFound)
	}
	return len(recs) > 0
}

// DeleteSideChatSession 校验侧聊归属后清理内存状态并从 SQLite 删除子会话。
func (m *Module) DeleteSideChatSession(ctx context.Context, sideID string) error {
	sid := strings.TrimSpace(sideID)
	st := m.store()
	if sid == "" || st == nil {
		return nil
	}
	sum, err := st.Get(ctx, sid)
	if err != nil {
		if errors.Is(err, session.ErrSessionNotFound) {
			m.OnSessionDeleted(ctx, sid)
			return nil
		}
		return err
	}
	if !isSideChatSummary(sum) {
		return fmt.Errorf("%w: refusing to delete non-sidechat session %q", collab.ErrPermissionDenied, sid)
	}
	m.OnSessionDeleted(ctx, sid)
	if _, err := st.DeleteTree(ctx, sid); err != nil && !errors.Is(err, session.ErrSessionNotFound) {
		return err
	}
	if m.cfg.OnSessionDeleted != nil {
		m.cfg.OnSessionDeleted(sid)
	}
	m.notifyListeners(sum.ParentID())
	return nil
}

func resolveTopLevelParent(ctx context.Context, st *session.Store, rawParentID string) (session.Summary, string, error) {
	pid := strings.TrimSpace(rawParentID)
	if !isSafeID(pid) {
		return session.Summary{}, "", fmt.Errorf("%w: parentSessionId is required", collab.ErrInvalidArgument)
	}
	if st == nil {
		return session.Summary{}, pid, nil
	}
	seen := make(map[string]bool)
	curID := pid
	for {
		if seen[curID] {
			return session.Summary{}, "", fmt.Errorf("%w: cyclic parent chain for %q", collab.ErrInvalidArgument, pid)
		}
		seen[curID] = true
		sum, err := st.Get(ctx, curID)
		if err != nil {
			return session.Summary{}, "", err
		}
		if sum.Archived {
			return session.Summary{}, "", fmt.Errorf("%w: cannot create side-chat for archived session %q", collab.ErrInvalidArgument, sum.ID)
		}
		if !sum.IsChild() {
			return sum, sum.ID, nil
		}
		nextParent := strings.TrimSpace(sum.ParentID())
		if !isSafeID(nextParent) {
			return sum, sum.ID, nil
		}
		curID = nextParent
	}
}

// PanelSnapshot 生成面向 panel/sidechat 的原生纯值快照（零 pluginapi / 零 KV 重复状态）。
func (m *Module) PanelSnapshot(
	ctx context.Context,
	parentID, childID string,
	confirmPending bool,
) collabdata.SideChatPanelSnapshot {
	pid := strings.TrimSpace(parentID)
	cid := strings.TrimSpace(childID)
	title := ""
	if cid != "" && m.store() != nil {
		if sum, err := m.store().Get(ctx, cid); err == nil {
			title = strings.TrimSpace(sum.Title)
			pid = cmp.Or(pid, strings.TrimSpace(sum.ParentID()))
		}
		m.ensureChildHydrated(ctx, cid, pid)
	}
	return collabdata.SideChatPanelSnapshot{
		ParentSessionID:     pid,
		ChildSessionID:      cid,
		Title:               title,
		Unread:              m.IsSideUnread(cid),
		ConfirmClosePending: confirmPending,
		Dispatches:          m.dispatches.visibleForChild(cid),
		UpdatedAt:           m.now().UnixMilli(),
	}
}

// ListDispatchPeers 枚举同父未归档顶层派生会话，供 dispatch_task 确认卡去向 #2 消费。
func (m *Module) ListDispatchPeers(ctx context.Context, parentID, childID string) []collabdata.SideChatPeerOption {
	st := m.store()
	pid := strings.TrimSpace(parentID)
	cid := strings.TrimSpace(childID)
	if st == nil || pid == "" {
		return nil
	}
	if cid != "" {
		m.ensureChildHydrated(ctx, cid, pid)
	}
	all, err := st.List(ctx)
	if err != nil {
		return nil
	}
	tracked := map[string]bool{}
	if cid != "" {
		m.spawnedBySide.Range(func(k, v any) bool {
			if strings.HasPrefix(k.(string), cid+"\x00") {
				tracked[v.(string)] = true
			}
			return true
		})
	}
	var raw []collabdata.SideChatPeerOption
	for _, sum := range all {
		if sum.ID == "" || sum.ID == pid || sum.Archived || sum.IsChild() {
			continue
		}
		callIn := ""
		if sum.SpawnedFromMeta != nil {
			callIn = strings.TrimSpace(sum.SpawnedFromMeta.CallIn)
		}
		origin := strings.TrimSpace(sum.SpawnOriginID())
		if !tracked[sum.ID] && (cid == "" || callIn != cid) && (origin != pid || (callIn != "" && cid != "" && callIn != cid)) {
			continue
		}
		raw = append(raw, collabdata.SideChatPeerOption{
			SessionID: sum.ID,
			Title:     cmp.Or(strings.TrimSpace(sum.Title), sum.ID),
			CallIn:    callIn,
		})
	}
	return collabdata.EligiblePeers(cid, raw)
}

func truncateRunesTail(s string, maxChars int) string {
	if maxChars <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= maxChars {
		return s
	}
	if maxChars == 1 {
		return "…"
	}
	return "…" + string(r[len(r)-(maxChars-1):])
}

func mergeUniqueStrings(a, b []string) []string {
	set := make(map[string]struct{}, len(a)+len(b))
	out := make([]string, 0, len(a)+len(b))
	for _, src := range [][]string{a, b} {
		for _, item := range src {
			if item == "" {
				continue
			}
			if _, ok := set[item]; !ok {
				set[item] = struct{}{}
				out = append(out, item)
			}
		}
	}
	sort.Strings(out)
	return out
}

func newRandomID(prefix string) string {
	var buf [6]byte
	_, _ = rand.Read(buf[:])
	return prefix + "-" + hex.EncodeToString(buf[:])
}

func isSafeID(id string) bool {
	trimmed := strings.TrimSpace(id)
	return trimmed != "" && !strings.ContainsAny(trimmed, "/\\\x00")
}
