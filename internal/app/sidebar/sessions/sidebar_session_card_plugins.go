// sidebar_session_card_plugins.go 负责会话悬停卡的子会话按创建插件用量聚合、缓存与插件显示元信息解析。
package sessions

import (
	"context"
	"sort"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
)

type sessionCardUsageCell struct {
	icon  *ui.SVG
	label string
	value string
}

type sessionPluginUsagePart struct {
	Owner  string
	Tokens int
}

type hoverPluginPartsKey struct {
	hc  *state.SidebarHoverCardState
	sid string
}

type hoverPluginPartsEntry struct {
	sig   uint64
	parts []sessionPluginUsagePart
}

var (
	hoverPluginPartsMu    sync.RWMutex
	hoverPluginPartsCache = map[hoverPluginPartsKey]hoverPluginPartsEntry{}
)

func hoverPluginPartsMatch(hc *state.SidebarHoverCardState, sid string, sig uint64) bool {
	hoverPluginPartsMu.RLock()
	e, ok := hoverPluginPartsCache[hoverPluginPartsKey{hc: hc, sid: sid}]
	hoverPluginPartsMu.RUnlock()
	return ok && e.sig == sig
}

func setHoverPluginParts(hc *state.SidebarHoverCardState, sid string, sig uint64, parts []sessionPluginUsagePart) {
	hoverPluginPartsMu.Lock()
	if len(hoverPluginPartsCache) > 256 {
		clear(hoverPluginPartsCache)
	}
	hoverPluginPartsCache[hoverPluginPartsKey{hc: hc, sid: sid}] = hoverPluginPartsEntry{
		sig:   sig,
		parts: append([]sessionPluginUsagePart(nil), parts...),
	}
	hoverPluginPartsMu.Unlock()
}

func getHoverPluginParts(hc *state.SidebarHoverCardState, sid string) ([]sessionPluginUsagePart, bool) {
	hoverPluginPartsMu.RLock()
	e, ok := hoverPluginPartsCache[hoverPluginPartsKey{hc: hc, sid: sid}]
	hoverPluginPartsMu.RUnlock()
	if !ok {
		return nil, false
	}
	return e.parts, true
}

func subsessionOwnerPlugin(s session.Summary) string {
	if owner := strings.TrimSpace(s.Owner); owner != "" {
		return owner
	}
	switch strings.ToLower(strings.TrimSpace(s.Kind)) {
	case "subagent":
		return "plume.subagents"
	case "sidechat":
		return "plume.side-chat"
	default:
		return ""
	}
}

func sortedPluginUsageParts(byOwner map[string]int) []sessionPluginUsagePart {
	if len(byOwner) == 0 {
		return nil
	}
	out := make([]sessionPluginUsagePart, 0, len(byOwner))
	for owner, tokens := range byOwner {
		out = append(out, sessionPluginUsagePart{Owner: owner, Tokens: tokens})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Owner < out[j].Owner })
	return out
}

// loadSubsessionPluginUsage 从会话库聚合父会话下各隐藏子会话按创建插件归类的 token 用量（优先 spend 账本，缺省回退 Stats）。
func loadSubsessionPluginUsage(ctx context.Context, store *session.Store, parentID string, memChildren []session.Summary) []sessionPluginUsagePart {
	seen := make(map[string]session.Summary, len(memChildren))
	for _, ch := range memChildren {
		seen[ch.ID] = ch
	}
	if store != nil {
		if dbChildren, err := store.ListChildren(ctx, parentID); err == nil {
			for _, ch := range dbChildren {
				if ch.ID != "" && ch.ID != parentID {
					seen[ch.ID] = ch
				}
			}
		}
	}
	if len(seen) == 0 {
		return nil
	}
	byOwner := map[string]int{}
	for _, ch := range seen {
		if ctx.Err() != nil {
			return nil
		}
		owner := subsessionOwnerPlugin(ch)
		if owner == "" {
			continue
		}
		tokens := 0
		if sp, err := store.SessionSpend(ctx, ch.ID); err == nil && sp.Entries > 0 {
			tokens = sp.Usage.Input + sp.Usage.Output + sp.Usage.CacheWrite
		} else if st, err := store.Stats(ctx, ch.ID); err == nil {
			tokens = sessionFreshTokens(st)
		}
		byOwner[owner] += tokens
	}
	return sortedPluginUsageParts(byOwner)
}

func (a *view) collectHoverSubsessions(parentID string, parentUpdatedAt int64) (uint64, []session.Summary) {
	h := kit.FnvMixUint64(14695981039346656037, uint64(parentUpdatedAt))
	var children []session.Summary
	for _, s := range a.Sessions {
		if s.ID == "" || s.ID == parentID || !IsHiddenSubsession(s) {
			continue
		}
		if s.ParentSessionID == parentID || a.rootTopLevelParent(s) == parentID {
			children = append(children, s)
			h = kit.FnvMixString(h, s.ID)
			h = kit.FnvMixString(h, subsessionOwnerPlugin(s))
			h = kit.FnvMixUint64(h, uint64(s.UpdatedAt))
			h = kit.FnvMixUint64(h, uint64(s.MessageCount))
		}
	}
	return h, children
}

func (a *view) memoryPluginUsageParts(children []session.Summary) []sessionPluginUsagePart {
	if len(children) == 0 {
		return nil
	}
	byOwner := map[string]int{}
	for _, ch := range children {
		owner := subsessionOwnerPlugin(ch)
		if owner == "" {
			continue
		}
		byOwner[owner] += 0
	}
	return sortedPluginUsageParts(byOwner)
}

func (a *view) sessionHoverPluginParts(summary session.Summary) []sessionPluginUsagePart {
	if parts, ok := getHoverPluginParts(&a.SessionList.HoverCard, summary.ID); ok {
		return parts
	}
	_, children := a.collectHoverSubsessions(summary.ID, summary.UpdatedAt)
	return a.memoryPluginUsageParts(children)
}

func (a *view) pluginDisplayMeta(owner string, m locales.Messages) (string, *ui.SVG) {
	if a.AgentRuntime.Plugins != nil {
		if plug, ok := a.AgentRuntime.Plugins.Plugin(owner); ok && plug != nil {
			mf := plug.Manifest()
			ic := mf.Icon
			if ic == nil {
				ic = icons.Puzzle
			}
			return mf.DisplayName(m), ic
		}
		for _, ov := range a.AgentRuntime.Plugins.Catalog(m) {
			if ov.ID == owner {
				ic := ov.Icon
				if ic == nil {
					ic = icons.Puzzle
				}
				return ov.Name, ic
			}
		}
	}
	switch owner {
	case "plume.subagents":
		return "子智能体", icons.Bot
	case "plume.side-chat":
		return "侧边聊天", icons.MessagesSquare
	default:
		return strings.TrimPrefix(owner, "plume."), icons.Puzzle
	}
}
