// visible_cards.go 接管各窗格对话流可见插件卡片与代码块表（零互斥锁、主线程独占），驱动离屏 WebView 回收。
package actions

import (
	"cmp"
	"maps"
	"sync/atomic"
	"weak"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/app/shell/pluginui"
	pluginruntime "plume/internal/plugin/runtime"
)

type enabledCardPluginSlots struct {
	pluginID string
	slots    []pluginapi.UISlotDecl
}

type cardSlotsCatalogCache struct {
	rt    *pluginruntime.Runtime
	ver   uint64
	items []enabledCardPluginSlots
}

type visiblePaneInputCache struct {
	rt                  *pluginruntime.Runtime
	mgr                 *pluginui.Manager
	catalogVer          uint64
	sessionID           string
	callIDs             map[string]struct{}
	deliverySeqs        map[int]struct{}
	conversationCardIDs map[string]struct{}
	codeBlocks          map[string]struct{}
}

type visibleHostSyncCache struct {
	host  weak.Pointer[Host]
	panes map[string]*visiblePaneInputCache
}

// visibleCardCatalogCache 与 visibleCardHostCache 均为零锁单指针缓存（不含 UI 指针键表）：
// 前者按 (Runtime, CatalogVersion) 复用已启用的对话流卡片槽位声明，消除逐帧 CatalogSnapshot 深拷贝；
// 后者按窗格记录上次同步输入，在视口卡片与目录版本未变时 O(1) 短路并免除 MarkCardVisible 写锁竞争。
var (
	visibleCardCatalogCache atomic.Pointer[cardSlotsCatalogCache]
	visibleCardHostCache    atomic.Pointer[visibleHostSyncCache]
)

func isVisibleCardSlotKind(kind pluginapi.UISlotKind) bool {
	switch uischema.SlotKind(kind) {
	case uischema.SlotToolCard, uischema.SlotAgentDelivery, uischema.SlotConversationCard, uischema.SlotCodeBlock:
		return true
	default:
		return false
	}
}

func enabledCardSlotsFor(rt *pluginruntime.Runtime) ([]enabledCardPluginSlots, uint64) {
	if rt == nil {
		return nil, 0
	}
	ver := rt.CatalogVersion()
	if ver > 0 {
		if cached := visibleCardCatalogCache.Load(); cached != nil && cached.rt == rt && cached.ver == ver {
			return cached.items, ver
		}
	}
	snap := rt.CatalogSnapshot()
	var items []enabledCardPluginSlots
	for _, e := range snap {
		if e.Status != "enabled" || len(e.UISlots) == 0 {
			continue
		}
		var cardSlots []pluginapi.UISlotDecl
		for _, slot := range e.UISlots {
			if isVisibleCardSlotKind(slot.Kind) {
				cardSlots = append(cardSlots, slot)
			}
		}
		if len(cardSlots) > 0 {
			items = append(items, enabledCardPluginSlots{pluginID: e.ID, slots: cardSlots})
		}
	}
	if ver > 0 && rt.CatalogVersion() == ver {
		visibleCardCatalogCache.Store(&cardSlotsCatalogCache{rt: rt, ver: ver, items: items})
	}
	return items, ver
}

func (h *Host) hostSyncCache() *visibleHostSyncCache {
	if cached := visibleCardHostCache.Load(); cached != nil && cached.host.Value() == h {
		return cached
	}
	fresh := &visibleHostSyncCache{
		host:  weak.Make(h),
		panes: map[string]*visiblePaneInputCache{},
	}
	visibleCardHostCache.Store(fresh)
	return fresh
}

func (c *visiblePaneInputCache) matches(
	rt *pluginruntime.Runtime,
	mgr *pluginui.Manager,
	catalogVer uint64,
	sessionID string,
	visible VisibleCards,
	codeBlocks map[string]struct{},
) bool {
	if c == nil || catalogVer == 0 {
		return false
	}
	return c.rt == rt &&
		c.mgr == mgr &&
		c.catalogVer == catalogVer &&
		c.sessionID == sessionID &&
		sameSet(c.callIDs, visible.CallIDs) &&
		sameSet(c.deliverySeqs, visible.DeliverySeqs) &&
		sameSet(c.conversationCardIDs, visible.ConversationCardIDs) &&
		sameSet(c.codeBlocks, codeBlocks)
}

func sameSet[K comparable](a, b map[K]struct{}) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if _, ok := b[k]; !ok {
			return false
		}
	}
	return true
}

func cloneSet[K comparable](src map[K]struct{}) map[K]struct{} {
	if len(src) == 0 {
		return nil
	}
	return maps.Clone(src)
}

// RecordVisiblePluginCodeBlock 记录本帧指定窗格内已渲染的插件代码块标识，
// 供随后的 SyncVisiblePluginCards 合并消费并自动清空本帧暂存集合（须在 UI 主线程调用）。
func (h *Host) RecordVisiblePluginCodeBlock(paneID, blockID string) {
	if h == nil || h.closed.Load() || blockID == "" {
		return
	}
	paneKey := cmp.Or(paneID, "primary")
	if h.frameCodeBlocks == nil {
		h.frameCodeBlocks = map[string]map[string]struct{}{}
	}
	if h.frameCodeBlocks[paneKey] == nil {
		h.frameCodeBlocks[paneKey] = map[string]struct{}{}
	}
	h.frameCodeBlocks[paneKey][blockID] = struct{}{}
}

// SyncVisiblePluginCards 根据本帧对话流虚拟列表实际渲染的调用、投递、对话富卡与代码块集合，
// 同步 pluginui.Manager 卡片视口可见态，并在卡片离开全部窗格视口后触发离屏回收（须在 UI 主线程调用）。
func (h *Host) SyncVisiblePluginCards(paneID, sessionID string, visible VisibleCards) {
	if h == nil || h.closed.Load() {
		return
	}
	mgr := h.pluginUIMgr()
	if mgr == nil {
		return
	}
	paneKey := cmp.Or(paneID, "primary")
	var codeBlocks map[string]struct{}
	if h.frameCodeBlocks != nil {
		codeBlocks = h.frameCodeBlocks[paneKey]
		delete(h.frameCodeBlocks, paneKey)
	}
	hasAny := len(visible.CallIDs) > 0 ||
		len(visible.DeliverySeqs) > 0 ||
		len(visible.ConversationCardIDs) > 0 ||
		len(codeBlocks) > 0

	rt := h.pluginRT()
	var cardSlots []enabledCardPluginSlots
	var catalogVer uint64
	if rt != nil && hasAny {
		cardSlots, catalogVer = enabledCardSlotsFor(rt)
	}

	syncCache := h.hostSyncCache()
	if len(cardSlots) == 0 {
		delete(syncCache.panes, paneKey)
		if h.visibleCards == nil || len(h.visibleCards[paneKey]) == 0 {
			return
		}
		prev := h.visibleCards[paneKey]
		delete(h.visibleCards, paneKey)
		for oldID := range prev {
			if !hasVisibleCardElsewhere(h.visibleCards, paneKey, oldID) {
				mgr.MarkCardVisible(oldID, false)
			}
		}
		return
	}

	if prevInput := syncCache.panes[paneKey]; prevInput.matches(rt, mgr, catalogVer, sessionID, visible, codeBlocks) {
		return
	}

	cur := map[string]struct{}{}
	for _, entry := range cardSlots {
		pluginui.CollectVisibleCardSurfaceIDs(
			entry.pluginID, entry.slots, sessionID,
			visible.CallIDs, visible.DeliverySeqs, visible.ConversationCardIDs, codeBlocks,
			cur,
		)
	}
	for sid := range cur {
		mgr.MarkCardVisible(sid, true)
	}
	if catalogVer > 0 {
		syncCache.panes[paneKey] = &visiblePaneInputCache{
			rt:                  rt,
			mgr:                 mgr,
			catalogVer:          catalogVer,
			sessionID:           sessionID,
			callIDs:             cloneSet(visible.CallIDs),
			deliverySeqs:        cloneSet(visible.DeliverySeqs),
			conversationCardIDs: cloneSet(visible.ConversationCardIDs),
			codeBlocks:          cloneSet(codeBlocks),
		}
	} else {
		delete(syncCache.panes, paneKey)
	}
	if h.visibleCards == nil && len(cur) == 0 {
		return
	}
	if h.visibleCards == nil {
		h.visibleCards = map[string]map[string]struct{}{}
	}
	prev := h.visibleCards[paneKey]
	if len(cur) == 0 {
		delete(h.visibleCards, paneKey)
	} else {
		h.visibleCards[paneKey] = cur
	}
	for oldID := range prev {
		if _, still := cur[oldID]; still {
			continue
		}
		if !hasVisibleCardElsewhere(h.visibleCards, paneKey, oldID) {
			mgr.MarkCardVisible(oldID, false)
		}
	}
}

func hasVisibleCardElsewhere(all map[string]map[string]struct{}, skipPane, surfaceID string) bool {
	for pane, set := range all {
		if _, ok := set[surfaceID]; pane != skipPane && ok {
			return true
		}
	}
	return false
}
