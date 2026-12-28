// panel_restore.go 负责 preferences.json 面板恢复状态（SavedPanelState / SavedPanelTab）的 RestoreBlob 解码与稳定 Key/Owner/ActiveKey 校验规范化。
package prefs

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

const (
	// CanonicalPanelKindSideChat 是纯契约插件 plume.side-chat 的右侧面板槽位键。
	CanonicalPanelKindSideChat = "ext:plume.side-chat:side-chat"
	// CanonicalPanelKindSubagents 是纯契约插件 plume.subagents 的右侧面板槽位键。
	CanonicalPanelKindSubagents = "ext:plume.subagents:subagents"
	// BuiltinPanelOwner 标识 Plume 内建原生面板标签的归属方。
	BuiltinPanelOwner = "builtin"
	// PanelRestoreBlobVersionV1 是现行内建叶子面板 RestoreBlob v1 载荷版本号。
	PanelRestoreBlobVersionV1 = 1
)

// DecodePanelRestoreBlob 将 SavedPanelTab.RestoreBlob 反序列化到 dst。
// raw 为空、纯空白或 JSON null 时返回 nil 且不改动 dst；dst 为 nil 或 JSON 无效时返回错误。
func DecodePanelRestoreBlob(raw json.RawMessage, dst any) error {
	if dst == nil {
		return errors.New("prefs: panel restore blob destination must not be nil")
	}
	cleaned := trimPanelRestoreBlob(raw)
	if len(cleaned) == 0 {
		return nil
	}
	return json.Unmarshal(cleaned, dst)
}

func normalizePanelSessions(prefs *Preferences) {
	if prefs == nil || len(prefs.PanelSessions) == 0 {
		return
	}
	for sid, sess := range prefs.PanelSessions {
		prefs.PanelSessions[sid] = normalizePanelSession(sess)
	}
}

func normalizePanelSession(sess SavedPanelState) SavedPanelState {
	if len(sess.Tabs) == 0 {
		// 因为落盘 JSON 时 tabs 带 omitempty 会省略空切片，这里统一归一化为 nil 并清空悬空 ActiveKey。
		sess.Tabs = nil
		sess.ActiveKey = ""
		return sess
	}

	tabs := slices.Clone(sess.Tabs)
	// 预先收集每个首次出现的显式非空 Key，避免前面缺失 Key 的标签自动编号时抢占后面已显式声明的 Key。
	reservedExplicit := collectReservedExplicitTabKeys(tabs)
	usedKeys := make(map[string]struct{}, len(tabs))

	for i := range tabs {
		tabs[i] = normalizePanelTab(tabs[i], usedKeys, reservedExplicit)
	}
	sess.Tabs = tabs
	normalizePanelActiveKey(&sess)
	return sess
}

func normalizePanelTab(
	tab SavedPanelTab,
	usedKeys map[string]struct{},
	reservedExplicit map[string]int,
) SavedPanelTab {
	kind := strings.TrimSpace(tab.Kind)
	tab.Kind = kind

	// 先规范化 RestoreBlob，确保后续为 preview 生成 Key 时能稳定读取其中的 filePath。
	normalizePanelTabRestoreBlob(&tab)
	normalizePanelTabKey(&tab, kind, usedKeys, reservedExplicit)
	normalizePanelTabOwner(&tab, kind)
	return tab
}

func normalizePanelTabRestoreBlob(tab *SavedPanelTab) {
	if cleaned := trimPanelRestoreBlob(tab.RestoreBlob); len(cleaned) > 0 {
		// 将带缩进的 RestoreBlob 压缩为紧凑 JSON，保证多次读取在内存中结构一致。
		tab.RestoreBlob = compactJSONBytes(cleaned)
		if tab.RestoreVersion <= 0 {
			tab.RestoreVersion = PanelRestoreBlobVersionV1
		}
		return
	}
	tab.RestoreBlob = nil
	tab.RestoreVersion = 0
}

func collectReservedExplicitTabKeys(tabs []SavedPanelTab) map[string]int {
	reserved := make(map[string]int, len(tabs))
	for i := range tabs {
		key := strings.TrimSpace(tabs[i].Key)
		if key == "" {
			continue
		}
		if _, exists := reserved[key]; !exists {
			reserved[key] = i
		}
	}
	return reserved
}

func normalizePanelTabKey(
	tab *SavedPanelTab,
	kind string,
	usedKeys map[string]struct{},
	reservedExplicit map[string]int,
) {
	if explicit := strings.TrimSpace(tab.Key); explicit != "" {
		if _, exists := usedKeys[explicit]; !exists {
			usedKeys[explicit] = struct{}{}
			tab.Key = explicit
			return
		}
	}
	generated := allocatePanelTabKey(kind, tab.RestoreBlob, usedKeys, reservedExplicit)
	usedKeys[generated] = struct{}{}
	tab.Key = generated
}

func allocatePanelTabKey(
	kind string,
	restoreBlob json.RawMessage,
	usedKeys map[string]struct{},
	reservedExplicit map[string]int,
) string {
	isTaken := func(candidate string) bool {
		if _, used := usedKeys[candidate]; used {
			return true
		}
		_, reserved := reservedExplicit[candidate]
		return reserved
	}

	switch kind {
	case "terminal":
		for n := 1; ; n++ {
			candidate := fmt.Sprintf("terminal:%d", n)
			if !isTaken(candidate) {
				return candidate
			}
		}
	case "preview":
		if fp := extractPreviewFilePath(restoreBlob); fp != "" {
			base := "preview:" + fp
			if !isTaken(base) {
				return base
			}
			for n := 2; ; n++ {
				candidate := fmt.Sprintf("%s#%d", base, n)
				if !isTaken(candidate) {
					return candidate
				}
			}
		}
		for n := 1; ; n++ {
			candidate := fmt.Sprintf("preview:%d", n)
			if !isTaken(candidate) {
				return candidate
			}
		}
	default:
		base := kind
		if base == "" {
			base = "tab"
		}
		if !isTaken(base) {
			return base
		}
		for n := 2; ; n++ {
			candidate := fmt.Sprintf("%s:%d", base, n)
			if !isTaken(candidate) {
				return candidate
			}
		}
	}
}

func extractPreviewFilePath(restoreBlob json.RawMessage) string {
	var blob struct {
		FilePath string `json:"filePath"`
	}
	if err := DecodePanelRestoreBlob(restoreBlob, &blob); err != nil {
		return ""
	}
	return strings.TrimSpace(blob.FilePath)
}

func normalizePanelTabOwner(tab *SavedPanelTab, kind string) {
	if trimmed := strings.TrimSpace(tab.Owner); trimmed != "" {
		tab.Owner = trimmed
		return
	}
	tab.Owner = inferPanelTabOwner(kind)
}

func inferPanelTabOwner(kind string) string {
	if strings.HasPrefix(kind, "ext:") {
		rest := strings.TrimPrefix(kind, "ext:")
		pluginID, _, _ := strings.Cut(rest, ":")
		return strings.TrimSpace(pluginID)
	}
	switch kind {
	case "files", "git", "terminal", "preview", "plan", "review", "tasks", "browser", "web-preview":
		return BuiltinPanelOwner
	default:
		return ""
	}
}

func normalizePanelActiveKey(sess *SavedPanelState) {
	if len(sess.Tabs) == 0 {
		sess.ActiveKey = ""
		return
	}
	if explicit := strings.TrimSpace(sess.ActiveKey); explicit != "" && hasPanelTabKey(sess.Tabs, explicit) {
		sess.ActiveKey = explicit
		return
	}
	sess.ActiveKey = sess.Tabs[0].Key
}

func hasPanelTabKey(tabs []SavedPanelTab, key string) bool {
	for i := range tabs {
		if tabs[i].Key == key {
			return true
		}
	}
	return false
}

func trimPanelRestoreBlob(raw json.RawMessage) json.RawMessage {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	return trimmed
}

func compactJSONBytes(raw json.RawMessage) json.RawMessage {
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return bytes.Clone(raw)
	}
	return buf.Bytes()
}
