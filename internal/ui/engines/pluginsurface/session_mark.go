// session_mark.go 暴露纯 L2 值类型的侧栏会话行装饰快照查询（SessionRowDecoration），
// 仅按唯一 Document.SessionMark 契约映射并计算内容指纹，避免 L3 侧栏直引 pkg/uischema。
package pluginsurface

import (
	"hash/fnv"
	"reflect"
	"slices"
	"strings"

	"github.com/wJiaaa/plume/pkg/uischema"
)

// SessionMarkTone 表示侧栏会话行装饰的纯 L2 语义色调等级，与 theme.Palette 语义色阶一一对应。
type SessionMarkTone string

// ToneNeutral 等常量定义侧栏会话行装饰支持的语义色调枚举。
const (
	ToneNeutral SessionMarkTone = "neutral"
	ToneInfo    SessionMarkTone = "info"
	ToneSuccess SessionMarkTone = "success"
	ToneWarning SessionMarkTone = "warning"
	ToneDanger  SessionMarkTone = "danger"
)

// SessionRowDecoration 是侧栏单条会话行从 session_mark 原生轻槽位解析出的纯 L2 值快照。
type SessionRowDecoration struct {
	Active            bool
	Owner             string
	Tone              SessionMarkTone
	HasPill           bool
	PillText          string
	PillIcon          string
	PillTooltip       string
	PillMono          bool
	TrailingIcon      string
	TrailingTooltip   string
	HideLeadingStatus bool
	HideUpdatedAt     bool
	HideDefaultBadges bool
}

// SessionRowDecoration 按优先级顺序查找匹配目标 sessionID 的有效 session_mark 侧栏行装饰快照。
// 仅匹配未禁用、携带 Document.SessionMark 且 Document.ID == "row:"+sessionID 的文档。
func (st *State) SessionRowDecoration(sessionID string) (SessionRowDecoration, bool) {
	if st == nil {
		return SessionRowDecoration{}, false
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return SessionRowDecoration{}, false
	}
	src := st.bySlot[uischema.SlotSessionMark]
	if len(src) == 0 {
		return SessionRowDecoration{}, false
	}
	rowDocID := "row:" + sid
	for _, surf := range src {
		if surf.Document.Disabled || surf.Document.SessionMark == nil {
			continue
		}
		if surf.SessionID != "" && surf.SessionID != sid {
			continue
		}
		if surf.Document.ID != rowDocID {
			continue
		}
		return buildSessionRowDecoration(surf.Owner, surf.Document.SessionMark), true
	}
	return SessionRowDecoration{}, false
}

// SurfaceChange 描述一次 SetSurfaces 替换后各关注槽位的变化标记，供宿主按需通知 UI 域。
type SurfaceChange struct {
	SessionMarkChanged bool
	StartPaneChanged   bool
	AnySurfaceChanged  bool
}

// SetSurfacesWithChange 替换快照并返回 session_mark、start_pane 与非空轻槽位变更标记。
// 因为 rail_meter、environment_section、session_badge、composer_* 与 native_settings 等槽位
// 经 ExternalUIAdapter.surfaceSnapshot(RevPeek) 缓存并由 PluginsSignals 轻槽位修订号驱动重绘，
// 所以非空快照更新或清空后须把 AnySurfaceChanged 置为 true，避免宿主漏发刷新信号。
func (st *State) SetSurfacesWithChange(surfaces []Surface) SurfaceChange {
	if st == nil {
		return SurfaceChange{}
	}
	hadAny := len(st.surfaces) > 0
	prevMarkFP := st.SessionMarkFingerprint()
	prevStartFP := st.StartPaneFingerprint()
	if st.tryApplyReplyHighlightOnlyUpdate(surfaces) {
		return SurfaceChange{}
	}
	st.SetSurfaces(surfaces)
	return SurfaceChange{
		SessionMarkChanged: st.SessionMarkFingerprint() != prevMarkFP,
		StartPaneChanged:   st.StartPaneFingerprint() != prevStartFP,
		AnySurfaceChanged:  hadAny || len(surfaces) > 0,
	}
}

// tryApplyReplyHighlightOnlyUpdate 检查本次快照更新是否仅变更了 SlotReplyAction 的实时高亮字段：
// 若所有其他槽位与按钮元数据（图标/提示/常驻态）均未变化，则走零全局抖动快路径，仅刷新目标回复高亮与挂载修订号。
func (st *State) tryApplyReplyHighlightOnlyUpdate(surfaces []Surface) bool {
	if st == nil || len(st.surfaces) == 0 || len(surfaces) != len(st.surfaces) {
		return false
	}
	next := make([]Surface, len(surfaces))
	for i, s := range surfaces {
		next[i] = cloneSurface(s)
	}
	slices.SortStableFunc(next, compareSurfaces)
	highlightChanged := false
	for i := range next {
		a, b := st.surfaces[i], next[i]
		if a.Owner != b.Owner || a.OwnerName != b.OwnerName || a.Generation != b.Generation ||
			a.SurfaceID != b.SurfaceID || a.SlotID != b.SlotID || a.SessionID != b.SessionID {
			return false
		}
		if a.Document.Slot == uischema.SlotReplyAction && b.Document.Slot == uischema.SlotReplyAction &&
			a.Document.ReplyAction != nil && b.Document.ReplyAction != nil {
			aCopy, bCopy := a.Document, b.Document
			aRA, bRA := *a.Document.ReplyAction, *b.Document.ReplyAction
			aRA.Highlight, bRA.Highlight = nil, nil
			aCopy.ReplyAction, bCopy.ReplyAction = &aRA, &bRA
			if !reflect.DeepEqual(aCopy, bCopy) {
				return false
			}
			if !reflect.DeepEqual(a.Document.ReplyAction.Highlight, b.Document.ReplyAction.Highlight) {
				highlightChanged = true
			}
			continue
		}
		if a.Revision != b.Revision || !reflect.DeepEqual(a.Document, b.Document) {
			return false
		}
	}
	if !highlightChanged {
		return false
	}
	bySlot := make(map[uischema.SlotKind][]Surface)
	for _, cp := range next {
		bySlot[cp.Document.Slot] = append(bySlot[cp.Document.Slot], cp)
	}
	st.surfaces = next
	st.bySlot = bySlot
	st.bumpReplyHighlightRev()
	st.syncMountedSurfaces()
	return true
}

// SessionMarkFingerprint 返回当前全部有效 session_mark 快照的确定性内容指纹，
// 供应用壳层在 SetSurfaces 更新后精确判定侧栏行装饰是否变化，避免无变更时误刷侧栏。
func (st *State) SessionMarkFingerprint() uint64 {
	if st == nil {
		return 0
	}
	src := st.bySlot[uischema.SlotSessionMark]
	if len(src) == 0 {
		return 0
	}
	h := fnv.New64a()
	writeStr := func(s string) {
		var b [8]byte
		n := uint64(len(s))
		for i := range b {
			b[i] = byte(n >> (i * 8))
		}
		_, _ = h.Write(b[:]) // hash.Hash.Write 永不返回错误
		_, _ = h.Write([]byte(s))
	}
	writeU64 := func(v uint64) {
		var b [8]byte
		for i := range b {
			b[i] = byte(v >> (i * 8))
		}
		_, _ = h.Write(b[:]) // hash.Hash.Write 永不返回错误
	}
	writeBool := func(v bool) {
		if v {
			_, _ = h.Write([]byte{1}) // hash.Hash.Write 永不返回错误
			return
		}
		_, _ = h.Write([]byte{0}) // hash.Hash.Write 永不返回错误
	}
	count := uint64(0)
	for _, surf := range src {
		sm := surf.Document.SessionMark
		if sm == nil {
			continue
		}
		count++
		doc := surf.Document
		writeStr(surf.Owner)
		writeStr(surf.Generation)
		writeStr(surf.SurfaceID)
		writeStr(surf.SessionID)
		writeU64(surf.Revision)
		writeStr(doc.ID)
		writeBool(doc.Disabled)
		writeStr(string(sm.Tone))
		writeStr(sm.PillText)
		writeStr(sm.PillIcon)
		writeStr(sm.PillTooltip)
		writeBool(sm.PillMono)
		writeStr(sm.TrailingIcon)
		writeStr(sm.TrailingTooltip)
		writeBool(sm.HideLeadingStatus)
		writeBool(sm.HideUpdatedAt)
		writeBool(sm.HideDefaultBadges)
	}
	if count == 0 {
		return 0
	}
	writeU64(count)
	return h.Sum64()
}

func (st *State) sessionMarkTooltip(surf Surface) string {
	if sm := surf.Document.SessionMark; sm != nil {
		if tip := strings.TrimSpace(sm.PillTooltip); tip != "" {
			return tip
		}
		if tip := strings.TrimSpace(sm.TrailingTooltip); tip != "" {
			return tip
		}
	}
	if owner := surfaceOwnerLabel(surf); owner != "" {
		return st.text(TextPluginOwnerPrefix, owner)
	}
	return ""
}

func buildSessionRowDecoration(owner string, sm *uischema.SessionMarkSpec) SessionRowDecoration {
	return SessionRowDecoration{
		Active:            true,
		Owner:             owner,
		Tone:              mapSessionMarkTone(sm.Tone),
		HasPill:           sm.PillText != "" || sm.PillIcon != "",
		PillText:          sm.PillText,
		PillIcon:          sm.PillIcon,
		PillTooltip:       sm.PillTooltip,
		PillMono:          sm.PillMono,
		TrailingIcon:      sm.TrailingIcon,
		TrailingTooltip:   sm.TrailingTooltip,
		HideLeadingStatus: sm.HideLeadingStatus,
		HideUpdatedAt:     sm.HideUpdatedAt,
		HideDefaultBadges: sm.HideDefaultBadges,
	}
}

func mapSessionMarkTone(tone uischema.Tone) SessionMarkTone {
	switch tone {
	case uischema.ToneInfo:
		return ToneInfo
	case uischema.ToneSuccess:
		return ToneSuccess
	case uischema.ToneWarning:
		return ToneWarning
	case uischema.ToneDanger:
		return ToneDanger
	default:
		return ToneNeutral
	}
}
