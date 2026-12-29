// ui_rules_ext.go 提供泛型零 IPC 清单规则同步器 manifestRuleSyncer、快照投递桥接与轻量槽位持久化缓存，
// 统一桥接 tool_line、skin、reply_transform 的热同步及 composer_item/welcome_line 的休眠态展示保活。
package pluginruntime

import (
	"bytes"
	"cmp"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/infra/storage/atomicfile"
	pluginhost "plume/internal/plugin/host"
	"plume/internal/ui/engines/pluginsurface"
)

type manifestRuleSyncer[T any] struct {
	setter func(owner string, items []T)
	owners map[string]struct{}
}

func attachManifestRules[T any](
	rt *Runtime,
	s *manifestRuleSyncer[T],
	fn func(string, []T),
	extract func([]pluginapi.UISlotDecl) ([]T, []syncDeferredError),
) {
	if rt == nil {
		return
	}
	rt.sessions.mu.Lock()
	s.setter = fn
	rt.sessions.mu.Unlock()
	if fn == nil || rt.host == nil {
		return
	}
	cat := rt.host.List()
	seenIDs := make(map[string]struct{}, len(cat.Plugins))
	var callbacks []func()
	var errs []syncDeferredError
	for _, p := range cat.Plugins {
		if isUntrustedBuiltinNamespaceSpoof(p) {
			continue
		}
		seenIDs[p.ID] = struct{}{}
		active := p.Status == pluginhost.StatusEnabled && !p.UserDisabled
		cb, itemErrs := collectManifestRuleSync(rt, s, p.ID, active, p.UISlots, extract)
		if cb != nil {
			callbacks = append(callbacks, cb)
		}
		errs = append(errs, itemErrs...)
	}
	if cb := collectManifestRulePrune(rt, s, seenIDs); cb != nil {
		callbacks = append(callbacks, cb)
	}
	for _, item := range errs {
		rt.reportError(item.op, item.err)
	}
	for _, cb := range callbacks {
		cb()
	}
}

func appendManifestRuleSync(deferred *syncDeferredWork, cb func(), errs []syncDeferredError) {
	if deferred == nil {
		return
	}
	if len(errs) > 0 {
		deferred.errors = append(deferred.errors, errs...)
	}
	if cb != nil {
		deferred.ruleCallbacks = append(deferred.ruleCallbacks, cb)
	}
}

// collectManifestRuleSync 仅更新规则归属表并返回延迟外部回调与解码错误，避免在持有 syncMu 时同步回调上层。
func collectManifestRuleSync[T any](
	rt *Runtime,
	s *manifestRuleSyncer[T],
	pluginID string,
	active bool,
	slots []pluginapi.UISlotDecl,
	extract func([]pluginapi.UISlotDecl) ([]T, []syncDeferredError),
) (func(), []syncDeferredError) {
	if rt == nil {
		return nil, nil
	}
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return nil, nil
	}
	rt.sessions.mu.RLock()
	setter := s.setter
	rt.sessions.mu.RUnlock()
	if setter == nil {
		return nil, nil
	}
	var items []T
	var errs []syncDeferredError
	if active {
		items, errs = extract(slots)
	}
	rt.sessions.mu.Lock()
	_, hadOwner := s.owners[pid]
	if len(items) > 0 {
		if s.owners == nil {
			s.owners = make(map[string]struct{})
		}
		s.owners[pid] = struct{}{}
	} else {
		delete(s.owners, pid)
	}
	rt.sessions.mu.Unlock()
	// 因为先前未持有规则且本次仍为空，所以跳过空派发，避免热启停时为全部无规则插件刷出冗余 UI 通知。
	if !hadOwner && len(items) == 0 {
		return nil, errs
	}
	return func() {
		setter(pid, items)
	}, errs
}

func collectManifestRulePrune[T any](rt *Runtime, s *manifestRuleSyncer[T], seenIDs map[string]struct{}) func() {
	if rt == nil {
		return nil
	}
	rt.sessions.mu.Lock()
	setter := s.setter
	var stale []string
	for id := range s.owners {
		if _, ok := seenIDs[id]; !ok {
			stale = append(stale, id)
			delete(s.owners, id)
		}
	}
	rt.sessions.mu.Unlock()
	if setter == nil || len(stale) == 0 {
		return nil
	}
	return func() {
		for _, id := range stale {
			setter(id, nil)
		}
	}
}

// AttachSkinManifests 绑定外部插件零 IPC 主题皮肤清单的同步目标（通常接入 skinstudio.Store.SetExternalSkins）。
// 传入非 nil 回调时立即同步一次当前已验证目录的全部 skin 声明。
func (rt *Runtime) AttachSkinManifests(fn func(owner string, skins []uischema.SkinManifest)) {
	attachManifestRules(rt, &rt.sessions.uiBridge.skins, fn, rt.extractSkinManifests)
}

// AttachReplyTransformRules 绑定外部插件零 IPC 回复文本改写规则的同步目标（通常接入 plugin/runtime/rules.Store.SetReplyTransformRules）。
// 传入非 nil 回调时立即同步一次当前已验证目录的全部 reply_transform 规则。
func (rt *Runtime) AttachReplyTransformRules(fn func(owner string, rules []uischema.ReplyTransformRule)) {
	attachManifestRules(rt, &rt.sessions.uiBridge.replyTransforms, fn, rt.extractReplyTransformRules)
}

func (rt *Runtime) syncSkinManifests(pluginID string, active bool, slots []pluginapi.UISlotDecl, deferred *syncDeferredWork) {
	cb, errs := collectManifestRuleSync(rt, &rt.sessions.uiBridge.skins, pluginID, active, slots, rt.extractSkinManifests)
	appendManifestRuleSync(deferred, cb, errs)
}

func (rt *Runtime) pruneRemovedSkinOwners(seenIDs map[string]struct{}, deferred *syncDeferredWork) {
	appendManifestRuleSync(deferred, collectManifestRulePrune(rt, &rt.sessions.uiBridge.skins, seenIDs), nil)
}

func (rt *Runtime) syncReplyTransformRules(pluginID string, active bool, slots []pluginapi.UISlotDecl, deferred *syncDeferredWork) {
	cb, errs := collectManifestRuleSync(rt, &rt.sessions.uiBridge.replyTransforms, pluginID, active, slots, rt.extractReplyTransformRules)
	appendManifestRuleSync(deferred, cb, errs)
}

func (rt *Runtime) pruneRemovedReplyTransformOwners(seenIDs map[string]struct{}, deferred *syncDeferredWork) {
	appendManifestRuleSync(deferred, collectManifestRulePrune(rt, &rt.sessions.uiBridge.replyTransforms, seenIDs), nil)
}

func (rt *Runtime) extractSkinManifests(slots []pluginapi.UISlotDecl) ([]uischema.SkinManifest, []syncDeferredError) {
	var skins []uischema.SkinManifest
	var errs []syncDeferredError
	for _, slot := range slots {
		if slot.Kind != pluginapi.UISlotSkin {
			continue
		}
		raw := bytes.TrimSpace(slot.Skin)
		if len(raw) == 0 || string(raw) == "null" {
			continue
		}
		sm, err := uischema.DecodeSkinManifest(raw)
		if err != nil {
			errs = append(errs, syncDeferredError{op: "skin decode/validate", err: err})
			continue
		}
		skins = append(skins, sm)
	}
	return skins, errs
}

func (rt *Runtime) extractReplyTransformRules(slots []pluginapi.UISlotDecl) ([]uischema.ReplyTransformRule, []syncDeferredError) {
	var rules []uischema.ReplyTransformRule
	var errs []syncDeferredError
	for _, slot := range slots {
		if slot.Kind != pluginapi.UISlotReplyTransform {
			continue
		}
		raw := bytes.TrimSpace(slot.ReplyTransform)
		if len(raw) == 0 || string(raw) == "null" {
			continue
		}
		var rule uischema.ReplyTransformRule
		if err := json.Unmarshal(raw, &rule); err != nil {
			errs = append(errs, syncDeferredError{op: "reply_transform decode", err: err})
			continue
		}
		if err := rule.Validate(); err != nil {
			errs = append(errs, syncDeferredError{op: "reply_transform validate", err: err})
			continue
		}
		rules = append(rules, rule)
	}
	return rules, errs
}

const slotCacheFileName = "plugin-slot-cache.json"

type slotCacheKey struct {
	pluginID string
	slot     uischema.SlotKind
	slotID   string
}

type cachedSlotEntry struct {
	PluginID   string            `json:"pluginId"`
	Slot       uischema.SlotKind `json:"slot"`
	SlotID     string            `json:"slotId"`
	Generation string            `json:"generation"`
	Locale     string            `json:"locale"`
	DayKey     string            `json:"dayKey,omitempty"`
	Document   uischema.Document `json:"document"`
}

type persistedSlotCacheFile struct {
	Version int               `json:"version"`
	Entries []cachedSlotEntry `json:"entries"`
}

type slotDocCache struct {
	path   string
	nowFn  func() time.Time
	mu     sync.RWMutex
	saveMu sync.Mutex
	items  map[slotCacheKey]cachedSlotEntry
}

func newSlotDocCache(dataDir string, nowFn func() time.Time) *slotDocCache {
	if nowFn == nil {
		nowFn = time.Now
	}
	var path string
	if dir := strings.TrimSpace(dataDir); dir != "" {
		path = filepath.Join(filepath.Clean(dir), slotCacheFileName)
	}
	c := &slotDocCache{
		path:  path,
		nowFn: nowFn,
		items: make(map[slotCacheKey]cachedSlotEntry),
	}
	c.loadFromDisk()
	return c
}

func (c *slotDocCache) loadFromDisk() {
	if c == nil || c.path == "" {
		return
	}
	raw, err := os.ReadFile(c.path)
	if err != nil {
		return
	}
	var disk persistedSlotCacheFile
	if json.Unmarshal(raw, &disk) != nil {
		return
	}
	for _, entry := range disk.Entries {
		pid := strings.TrimSpace(entry.PluginID)
		sid := strings.TrimSpace(entry.SlotID)
		if pid == "" || sid == "" || !isCacheableDisplaySlot(entry.Slot) {
			continue
		}
		if entry.Document.Validate() != nil {
			continue
		}
		entry.PluginID = pid
		entry.SlotID = sid
		entry.Locale = pluginapi.NormalizeLocale(entry.Locale)
		c.items[slotCacheKey{pluginID: pid, slot: entry.Slot, slotID: sid}] = entry
	}
}

func isCacheableDisplaySlot(slot uischema.SlotKind) bool {
	return slot == uischema.SlotComposerItem || slot == uischema.SlotWelcomeLine
}

func (c *slotDocCache) record(docs []pluginhost.PublishedDocument, genLookup func(string) string, locale string) {
	if c == nil || len(docs) == 0 {
		return
	}
	normLoc := pluginapi.NormalizeLocale(locale)
	dayKey := c.nowFn().Format("2006-01-02")
	changed := false

	c.mu.Lock()
	for _, d := range docs {
		if strings.TrimSpace(d.SessionID) != "" || !isCacheableDisplaySlot(d.Document.Slot) {
			continue
		}
		pid := strings.TrimSpace(d.PluginID)
		sid := strings.TrimSpace(d.Document.ID)
		if pid == "" || sid == "" {
			continue
		}
		catGen := strings.TrimSpace(genLookup(pid))
		if catGen == "" {
			continue
		}
		key := slotCacheKey{pluginID: pid, slot: d.Document.Slot, slotID: sid}
		next := cachedSlotEntry{
			PluginID:   pid,
			Slot:       d.Document.Slot,
			SlotID:     sid,
			Generation: catGen,
			Locale:     normLoc,
			Document:   d.Document.Clone(),
		}
		if d.Document.Slot == uischema.SlotWelcomeLine {
			next.DayKey = dayKey
		}
		if prev, exists := c.items[key]; !exists || !sameCachedSlotEntry(prev, next) {
			c.items[key] = next
			changed = true
		}
	}
	c.mu.Unlock()

	if changed {
		c.persist()
	}
}

func (c *slotDocCache) clearPlugin(pluginID string) {
	pid := strings.TrimSpace(pluginID)
	if c == nil || pid == "" {
		return
	}
	changed := false
	c.mu.Lock()
	for k := range c.items {
		if k.pluginID == pid {
			delete(c.items, k)
			changed = true
		}
	}
	c.mu.Unlock()
	if changed {
		c.persist()
	}
}

func (c *slotDocCache) persist() {
	if c == nil || c.path == "" {
		return
	}
	c.mu.RLock()
	entries := make([]cachedSlotEntry, 0, len(c.items))
	for _, entry := range c.items {
		cp := entry
		cp.Document = entry.Document.Clone()
		entries = append(entries, cp)
	}
	c.mu.RUnlock()

	slices.SortFunc(entries, func(a, b cachedSlotEntry) int {
		if v := cmp.Compare(a.PluginID, b.PluginID); v != 0 {
			return v
		}
		if v := cmp.Compare(string(a.Slot), string(b.Slot)); v != 0 {
			return v
		}
		return cmp.Compare(a.SlotID, b.SlotID)
	})
	raw, err := json.MarshalIndent(persistedSlotCacheFile{Version: 1, Entries: entries}, "", "  ")
	if err != nil {
		return
	}
	c.saveMu.Lock()
	// 轻量槽位缓存落盘失败记日志但不影响运行期渲染，下次推送将自动覆盖重写。
	if wErr := atomicfile.WritePrivate(c.path, append(raw, '\n')); wErr != nil {
		log.Printf("plume: pluginruntime persist slot cache %q failed: %v", c.path, wErr)
	}
	c.saveMu.Unlock()
}

func sameCachedSlotEntry(a, b cachedSlotEntry) bool {
	if a.PluginID != b.PluginID || a.Slot != b.Slot || a.SlotID != b.SlotID ||
		a.Generation != b.Generation || a.Locale != b.Locale || a.DayKey != b.DayKey {
		return false
	}
	ra, errA := json.Marshal(a.Document)
	rb, errB := json.Marshal(b.Document)
	return errA == nil && errB == nil && bytes.Equal(ra, rb)
}

func (rt *Runtime) deliverSnapshot(docs []pluginhost.PublishedDocument) {
	rt.recordCachedSlotDocs(docs)
	rt.sessions.mu.RLock()
	setter := rt.sessions.setSurfaces
	rt.sessions.mu.RUnlock()
	if setter == nil {
		return
	}
	if len(docs) == 0 {
		setter(nil)
		return
	}
	surfaces := make([]pluginsurface.Surface, len(docs))
	for i, d := range docs {
		surfaces[i] = pluginsurface.Surface{
			Owner:      d.PluginID,
			OwnerName:  d.DisplayName,
			Generation: d.Generation,
			SurfaceID:  d.SurfaceID,
			SlotID:     d.SlotID,
			SessionID:  d.SessionID,
			Revision:   d.Revision,
			Document:   d.Document,
		}
	}
	setter(surfaces)
}

func (rt *Runtime) recordCachedSlotDocs(docs []pluginhost.PublishedDocument) {
	if rt == nil || rt.slotCache == nil || len(docs) == 0 {
		return
	}
	locale := pluginapi.LocaleZhHans
	var gens map[string]string
	if rt.host != nil {
		locale = rt.host.CurrentLocale()
		cat := rt.host.List()
		gens = make(map[string]string, len(cat.Plugins))
		for _, p := range cat.Plugins {
			gens[p.ID] = p.Generation
		}
	}
	rt.slotCache.record(docs, func(pid string) string { return gens[pid] }, locale)
}

// CachedComposerItem 返回同安装代际下最近一次持久化的 composer_item 快照及语言标识，
// 供休眠态 onDemand 插件在输入框渲染静态兜底入口或遵循用户隐藏开关。
func (rt *Runtime) CachedComposerItem(pluginID, slotID, generation string) (uischema.Document, string, bool) {
	if rt == nil || rt.slotCache == nil {
		return uischema.Document{}, "", false
	}
	pid := strings.TrimSpace(pluginID)
	sid := strings.TrimSpace(slotID)
	gen := strings.TrimSpace(generation)
	if pid == "" || sid == "" || gen == "" {
		return uischema.Document{}, "", false
	}
	rt.slotCache.mu.RLock()
	entry, ok := rt.slotCache.items[slotCacheKey{pluginID: pid, slot: uischema.SlotComposerItem, slotID: sid}]
	rt.slotCache.mu.RUnlock()
	if !ok || entry.Generation != gen {
		return uischema.Document{}, "", false
	}
	return entry.Document.Clone(), entry.Locale, true
}

// CachedWelcomeLine 返回同安装代际、同语言且当日有效的 welcome_line 快照，
// 供欢迎页在插件空闲回收或冷启动期间零进程直出语录。
func (rt *Runtime) CachedWelcomeLine(pluginID, slotID, generation, locale string) (uischema.Document, bool) {
	if rt == nil || rt.slotCache == nil {
		return uischema.Document{}, false
	}
	pid := strings.TrimSpace(pluginID)
	sid := strings.TrimSpace(slotID)
	gen := strings.TrimSpace(generation)
	if pid == "" || sid == "" || gen == "" {
		return uischema.Document{}, false
	}
	normLoc := pluginapi.NormalizeLocale(locale)
	today := rt.slotCache.nowFn().Format("2006-01-02")
	rt.slotCache.mu.RLock()
	entry, ok := rt.slotCache.items[slotCacheKey{pluginID: pid, slot: uischema.SlotWelcomeLine, slotID: sid}]
	rt.slotCache.mu.RUnlock()
	if !ok || entry.Generation != gen || entry.Locale != normLoc || entry.DayKey != today {
		return uischema.Document{}, false
	}
	return entry.Document.Clone(), true
}

// ClearCachedSlots 清除指定插件的轻量展示槽位持久化缓存（仅在停用或卸载时调用，进程空闲回收时保留）。
func (rt *Runtime) ClearCachedSlots(pluginID string) {
	if rt == nil || rt.slotCache == nil {
		return
	}
	rt.slotCache.clearPlugin(pluginID)
}
