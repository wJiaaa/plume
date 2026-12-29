// types.go 定义 ExternalUIAdapter 的槽位目录条目、无锁预编译索引缓存、共享辅助与 TSX 宿主桥接契约。
package pluginui

import (
	"cmp"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"slices"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/app/shell/pluginui/htmlhost"
	"plume/internal/app/shell/pluginui/tsxhost"
	"plume/internal/app/state/environment"
	stateplugins "plume/internal/app/state/extensions/plugins"
)

const (
	// EventHostToolCardUpdated 重导出外部 TSX tool_card 通用上下文更新宿主事件名。
	EventHostToolCardUpdated = tsxhost.EventHostToolCardUpdated
	// EventHostSessionDeleted 重导出会话删除时向归属外部 TSX tool_card 推送的通用宿主事件名。
	EventHostSessionDeleted = tsxhost.EventHostSessionDeleted
)

// ExternalSlotEntry 描述已启用外部插件声明的单个 UI 槽位元信息，供壳层从目录快照投影传入。
type ExternalSlotEntry struct {
	PluginID     string
	Origin       string
	DisplayName  string
	Generation   string
	EnabledOrder uint64
	Slot         pluginapi.UISlotDecl
	BadgeCount   int
}

type slotCatalogCache struct {
	hasVersion                   bool
	version                      uint64
	metaVersion                  uint64
	invalidationSeq              uint64
	rawLen                       int
	fingerprint                  uint64
	byKind                       map[pluginapi.UISlotKind][]ExternalSlotEntry
	byKindPlugin                 map[pluginapi.UISlotKind]map[string][]ExternalSlotEntry
	byKey                        map[pluginapi.UISlotKind]map[string]ExternalSlotEntry
	toolIndex                    map[string]ExternalSlotEntry
	requestCardByTool            map[string]ExternalSlotEntry
	requestCardRank              map[string]int
	requestCardByQualifiedTool   map[string]ExternalSlotEntry
	requestCardQualifiedRank     map[string]int
	wildcardRequestCard          *ExternalSlotEntry
	codeBlockByLang              map[string]ExternalSlotEntry
	docViewerByExt               map[string]ExternalSlotEntry
	pageSidebarByPageID          map[string]ExternalSlotEntry
	pageHeaderByPageID           map[string]ExternalSlotEntry
	ownedSessionLinkPageByPlugin map[string]ExternalSlotEntry
	railPages                    []stateplugins.RailPageSpec
	railPagesEN                  []stateplugins.RailPageSpec
	railPageSet                  map[string]struct{}
	panelSpecs                   []stateplugins.PluginPanelSpec
	panelSpecsEN                 []stateplugins.PluginPanelSpec
	panelKindSet                 map[string]struct{}
	hasSettingsPlugin            map[string]bool
	selectionSlotCount           int
	hasConversationCards         bool
	hasWelcomeSlot               bool
	hasRailMeterSlot             bool
}

type slotSurfaceCache struct {
	catalog               *slotCatalogCache
	hasCatalogVer         bool
	catalogVer            uint64
	catalogFP             uint64
	metaVer               uint64
	invalidationSeq       uint64
	surfaceRev            uint64
	accentRGBA            uint32
	settingsNavEntriesZh  []stateplugins.SettingsNavEntry
	settingsNavEntriesEn  []stateplugins.SettingsNavEntry
	globalEnvSections     []environment.SectionSnapshot
	envSectionsBySession  map[string][]environment.SectionSnapshot
	sessionBadges         []stateplugins.SidebarBadge
	railMeters            []stateplugins.RailMeterItem
	nativeSettingsPlugins map[string]bool
	composerAboveSig      string
}

type railMeterMountMark struct {
	catalog  *slotCatalogCache
	mountVer uint64
}

func isTakeoverSlot(kind pluginapi.UISlotKind) bool {
	return kind == pluginapi.UISlotTerminalOpener || kind == pluginapi.UISlotTerminalRunner
}

func resolveLiveBadge(metaSnap map[string]htmlhost.SlotMeta, pluginID, slotID string, fallback int) int {
	if len(metaSnap) == 0 {
		return fallback
	}
	raw := strings.TrimSpace(slotID)
	if raw == "" {
		return fallback
	}
	pid := strings.TrimSpace(pluginID)
	if pid != "" && !strings.HasPrefix(raw, externalSlotPrefix) {
		if meta, ok := metaSnap[externalSlotKey(pid, raw)]; ok {
			if meta.HasBadge {
				return meta.BadgeCount
			}
			return fallback
		}
	}
	if meta, ok := metaSnap[raw]; ok && meta.HasBadge {
		return meta.BadgeCount
	}
	return fallback
}

func buildSlotCatalogCache(
	raw []ExternalSlotEntry,
	metaSnap map[string]htmlhost.SlotMeta,
	hasVer bool,
	ver, metaVer, invSeq, fp uint64,
) *slotCatalogCache {
	cache := &slotCatalogCache{
		hasVersion:                   hasVer,
		version:                      ver,
		metaVersion:                  metaVer,
		invalidationSeq:              invSeq,
		rawLen:                       len(raw),
		fingerprint:                  fp,
		byKind:                       make(map[pluginapi.UISlotKind][]ExternalSlotEntry),
		byKindPlugin:                 make(map[pluginapi.UISlotKind]map[string][]ExternalSlotEntry),
		byKey:                        make(map[pluginapi.UISlotKind]map[string]ExternalSlotEntry),
		toolIndex:                    make(map[string]ExternalSlotEntry),
		requestCardByTool:            make(map[string]ExternalSlotEntry),
		requestCardRank:              make(map[string]int),
		requestCardByQualifiedTool:   make(map[string]ExternalSlotEntry),
		requestCardQualifiedRank:     make(map[string]int),
		codeBlockByLang:              make(map[string]ExternalSlotEntry),
		docViewerByExt:               make(map[string]ExternalSlotEntry),
		pageSidebarByPageID:          make(map[string]ExternalSlotEntry),
		pageHeaderByPageID:           make(map[string]ExternalSlotEntry),
		ownedSessionLinkPageByPlugin: make(map[string]ExternalSlotEntry),
		hasSettingsPlugin:            make(map[string]bool),
	}
	type indexedEntry struct {
		entry ExternalSlotEntry
		idx   int
	}
	byKindIdx := make(map[pluginapi.UISlotKind][]indexedEntry)
	for i, e := range raw {
		if strings.TrimSpace(e.PluginID) != "" && strings.TrimSpace(e.Slot.ID) != "" {
			byKindIdx[e.Slot.Kind] = append(byKindIdx[e.Slot.Kind], indexedEntry{entry: e, idx: i})
		}
	}
	for kind, indexed := range byKindIdx {
		if isTakeoverSlot(kind) {
			// 接管类槽位按显式 Order 升序，同优先级下「后启用/后注册优先」，停用后自动回落前者。
			slices.SortStableFunc(indexed, func(x, y indexedEntry) int {
				return cmp.Or(
					cmp.Compare(x.entry.Slot.Order, y.entry.Slot.Order),
					cmp.Compare(y.entry.EnabledOrder, x.entry.EnabledOrder),
					cmp.Compare(y.idx, x.idx),
					cmp.Compare(y.entry.PluginID, x.entry.PluginID),
					cmp.Compare(y.entry.Slot.ID, x.entry.Slot.ID),
				)
			})
		} else {
			slices.SortStableFunc(indexed, func(x, y indexedEntry) int {
				return cmp.Or(
					cmp.Compare(x.entry.Slot.Order, y.entry.Slot.Order),
					cmp.Compare(x.entry.PluginID, y.entry.PluginID),
					cmp.Compare(x.entry.Slot.ID, y.entry.Slot.ID),
				)
			})
		}
		list := make([]ExternalSlotEntry, len(indexed))
		km := make(map[string]ExternalSlotEntry, len(indexed))
		byPlugin := make(map[string][]ExternalSlotEntry)
		for i, item := range indexed {
			e := item.entry
			e.BadgeCount = resolveLiveBadge(metaSnap, e.PluginID, e.Slot.ID, e.BadgeCount)
			list[i] = e
			km[externalSlotKey(e.PluginID, e.Slot.ID)] = e
			byPlugin[e.PluginID] = append(byPlugin[e.PluginID], e)
		}
		// 锁死所有预编译发布切片的 cap == len，防止调用方 append 覆写共享缓存底层数组。
		for pid, items := range byPlugin {
			byPlugin[pid] = slices.Clip(items)
		}
		list = slices.Clip(list)
		cache.byKind[kind] = list
		cache.byKindPlugin[kind] = byPlugin
		cache.byKey[kind] = km
		indexCompiledSlotKind(cache, kind, list)
	}
	return cache
}

func catalogFingerprint(raw []ExternalSlotEntry) uint64 {
	h := fnv.New64a()
	var buf [8]byte
	putU64 := func(v uint64) {
		binary.LittleEndian.PutUint64(buf[:], v)
		_, _ = h.Write(buf[:])
	}
	putStr := func(s string) {
		putU64(uint64(len(s)))
		_, _ = h.Write([]byte(s))
	}
	putSlice := func(xs []string) {
		putU64(uint64(len(xs)))
		for _, s := range xs {
			putStr(s)
		}
	}
	putU64(uint64(len(raw)))
	for _, e := range raw {
		putStr(e.PluginID)
		putStr(e.Origin)
		putStr(e.DisplayName)
		putStr(e.Generation)
		putStr(string(e.Slot.Kind))
		putStr(e.Slot.ID)
		putStr(e.Slot.Title)
		putStr(e.Slot.Entry)
		putStr(string(e.Slot.Presentation))
		putStr(e.Slot.Icon)
		putStr(e.Slot.PageID)
		putStr(string(e.Slot.NavPlacement))
		putStr(string(e.Slot.DefaultNavSlot))
		putStr(string(e.Slot.SettingsNavGroup))
		putU64(uint64(e.Slot.Order))
		putU64(e.EnabledOrder)
		putU64(uint64(e.BadgeCount))
		if e.Slot.MultiInstance {
			putU64(1)
		}
		if e.Slot.HandlesOwnedSessionLinks {
			putU64(2)
		}
		putSlice(e.Slot.Tools)
		putSlice(e.Slot.Languages)
		putSlice(e.Slot.Extensions)
	}
	return h.Sum64()
}

func descriptorFromEntry(e ExternalSlotEntry, surfaceID string, slot uischema.SlotKind, sessionID string) htmlhost.SurfaceDescriptor {
	return htmlhost.SurfaceDescriptor{
		PluginID: e.PluginID, DisplayName: e.DisplayName, Generation: e.Generation,
		SurfaceID: surfaceID, SlotID: e.Slot.ID, Slot: slot,
		Entry: e.Slot.Entry, Title: firstNonEmptyStr(e.Slot.Title, e.DisplayName, e.PluginID), Icon: e.Slot.Icon,
		SessionID: sessionID, Order: e.Slot.Order, MultiInstance: e.Slot.MultiInstance,
	}
}

func sanitizeSurfaceSegment(s string) string {
	var b strings.Builder
	b.Grow(min(len(s), 48))
	for i := 0; i < len(s) && b.Len() < 48; i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' {
			b.WriteByte(c)
		} else {
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), ".")
	if out == "" || out == "." || out == ".." || strings.Contains(out, "..") {
		return "item"
	}
	return out
}

func externalSlotKey(pluginID, slotID string) string {
	return externalSlotPrefix + strings.TrimSpace(pluginID) + ":" + strings.TrimSpace(slotID)
}

func panelSurfaceID(kind string, tabID int, multi bool) string {
	if multi {
		return fmt.Sprintf("%s:%d", kind, tabID)
	}
	return kind
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

func marshalRaw(v any) (json.RawMessage, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeHandlerError, err.Error())
	}
	return json.RawMessage(raw), nil
}

func firstNodeSummaryText(nodes []uischema.Node) string {
	for _, n := range nodes {
		if t := firstNonEmptyStr(n.Text, n.Title, n.Label); t != "" {
			return t
		}
		if sub := firstNodeSummaryText(n.Children); sub != "" {
			return sub
		}
	}
	return ""
}

// TSXInteractionHooks 封装 shell 层向外部 TSX 视图注入的受控剪贴板写入、文件/目录选择器与拖放文件核验回调。
type TSXInteractionHooks = tsxhost.InteractionBridge

// TSXPathPickOptions 与 TSXPathPickResult 重导出 TSX 宿主文件/目录选择器契约，避免壳层反向依赖 tsxhost。
type TSXPathPickOptions = tsxhost.PathPickOptions

// TSXPathPickResult 重导出 TSX 宿主文件/目录选择结果类型。
type TSXPathPickResult = tsxhost.PathPickResult

// MaxTSXClipboardCopyBytes 重导出 PlumeHost.copyText 单次剪贴板写入字节上限（1 MiB）。
const MaxTSXClipboardCopyBytes = tsxhost.MaxClipboardCopyBytes

// TSXChatPaneHooks 重导出 TSX 宿主受限嵌入式聊天窗格桥接回调集合。
type TSXChatPaneHooks = tsxhost.ChatPaneBridge

// TSXChatPaneOptions 重导出 TSX 宿主嵌入式聊天窗格配置参数。
type TSXChatPaneOptions = tsxhost.ChatPaneOptions

// BindTSXChatPane 注入或清理外部 TSX 视图使用的受限专属会话聊天窗格回调。
func (a *ExternalUIAdapter) BindTSXChatPane(hooks TSXChatPaneHooks) {
	if a == nil {
		return
	}
	a.tsxChatPane = hooks
}

// TSXTerminalHooks 重导出 TSX 宿主通用流式原生终端桥接回调集合。
type TSXTerminalHooks = tsxhost.TerminalBridge

// BindTSXTerminal 注入或清理外部 TSX 视图使用的通用流式原生终端回调。
func (a *ExternalUIAdapter) BindTSXTerminal(hooks TSXTerminalHooks) {
	if a == nil {
		return
	}
	a.tsxTerminal = hooks
}

// BindTSXInteraction 注入或清理外部 TSX 视图使用的受控剪贴板与本地文件/目录选择桥接回调。
func (a *ExternalUIAdapter) BindTSXInteraction(hooks TSXInteractionHooks) {
	if a == nil {
		return
	}
	a.tsxInteraction = hooks
}

func (a *ExternalUIAdapter) buildRailPageSidebarTSX(entry ExternalSlotEntry, sid string, initCtx json.RawMessage) bool {
	if a == nil || entry.Slot.Presentation != pluginapi.PresentationTSX {
		return false
	}
	sessionID := ""
	if a.cfg.Manager != nil {
		sessionID = a.cfg.Manager.CurrentSessionID()
	}
	return a.mountTSXSlot(entry, sid, uischema.SlotPageSidebar, sessionID, a.resolveWindowID("", false), false, initCtx, true)
}

// WriteTSXPluginTypeDefs 导出当前 TSX 宿主的完整 TypeScript 声明文件至 path（供命令行与开发工具链调用）。
func WriteTSXPluginTypeDefs(path string) error {
	return tsxhost.WritePluginTypeDefs(path)
}

// GenerateTSXPluginTypeDefs 生成当前 TSX 宿主的完整 TypeScript 声明文本（供 stdout 输出与校验使用）。
func GenerateTSXPluginTypeDefs() (string, error) {
	return tsxhost.GeneratePluginTypeDefs()
}
