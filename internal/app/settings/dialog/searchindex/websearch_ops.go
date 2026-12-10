// websearch_ops.go 实现网页搜索生效路由仲裁、Vault 加密密钥保存/清除、选源切换与清除确认弹窗。
package searchindex

import (
	"errors"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/core/agent/runtime/websearch"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

type webSearchRouting struct {
	isAuto           bool
	configuredKeys   []websearch.KeyID
	configuredNames  []string
	effectiveID      string
	isAmbiguous      bool
	pinnedMissingKey bool
	pinnedKeyID      websearch.KeyID
}

func resolveWebSearchRouting(view websearch.SettingsView, en bool) webSearchRouting {
	r := webSearchRouting{
		isAuto: strings.TrimSpace(view.Provider) == "",
	}
	for _, id := range websearch.KeyIDs {
		if view.Keys[id] {
			r.configuredKeys = append(r.configuredKeys, id)
			r.configuredNames = append(r.configuredNames, providerDisplayNameLocale(string(id), en))
		}
	}
	if !r.isAuto {
		r.effectiveID = view.Provider
		if spec, ok := providerMetaByID(view.Provider); ok && spec.NeedsKey && !view.Keys[spec.KeyID] {
			r.pinnedMissingKey = true
			r.pinnedKeyID = spec.KeyID
		}
		return r
	}
	switch len(r.configuredKeys) {
	case 0:
		r.effectiveID = websearch.ProviderBrowser
	case 1:
		r.effectiveID = string(r.configuredKeys[0])
	default:
		r.isAmbiguous = true
	}
	return r
}

func ensureWebSearchLoaded(st *WebSearchState, host WebSearchHost) {
	st.EnsureInit()
	var path string
	if host.Store != nil {
		path = host.Store.Path()
	}
	if st.Loaded && st.LoadedPath == path {
		return
	}
	st.Loaded = true
	st.LoadedPath = path
	st.LoadError = ""
	if host.Store == nil {
		st.View = websearch.SettingsView{Keys: map[websearch.KeyID]bool{}}
		return
	}
	view, err := host.Store.View()
	if err != nil {
		st.LoadError = err.Error()
		st.View = websearch.SettingsView{Keys: map[websearch.KeyID]bool{}}
		return
	}
	st.View = view
}

// ToggleSearchProvider 切换默认搜索源：再次点击已选中的源取消选择回到自动模式。
func ToggleSearchProvider(st *WebSearchState, host WebSearchHost, providerID string) error {
	if st == nil {
		return nil
	}
	st.ActionError = ""
	st.StatusNotice = ""
	if host.Store == nil {
		st.ActionError = host.Labels.Resolve().SearchStoreUnavailable
		st.bumpRev()
		return errors.New(st.ActionError)
	}
	view, err := host.Store.ToggleProvider(providerID)
	if err != nil {
		st.ActionError = err.Error()
		st.bumpRev()
		return err
	}
	st.View = view
	st.Loaded = true
	st.bumpRev()
	if host.OnChanged != nil {
		host.OnChanged(view)
	}
	return nil
}

// SetSearchProvider 显式设置默认搜索源；传入空串表示恢复自动选源模式。
func SetSearchProvider(st *WebSearchState, host WebSearchHost, providerID string) error {
	if st == nil {
		return nil
	}
	st.ActionError = ""
	st.StatusNotice = ""
	if host.Store == nil {
		st.ActionError = host.Labels.Resolve().SearchStoreUnavailable
		st.bumpRev()
		return errors.New(st.ActionError)
	}
	view, err := host.Store.SetProvider(providerID)
	if err != nil {
		st.ActionError = err.Error()
		st.bumpRev()
		return err
	}
	st.View = view
	st.Loaded = true
	st.bumpRev()
	if host.OnChanged != nil {
		host.OnChanged(view)
	}
	return nil
}

// SaveProviderKey 将用户输入的搜索 API Key 经 websearch.SettingsStore 加密落入 vault，并立即清空内存明文草稿。
func SaveProviderKey(st *WebSearchState, host WebSearchHost, keyID websearch.KeyID) error {
	if st == nil {
		return nil
	}
	st.EnsureInit()
	lbl := host.Labels.Resolve()
	st.ActionError = ""
	st.StatusNotice = ""
	if host.Store == nil {
		st.ActionError = lbl.SearchStoreUnavailable
		st.bumpRev()
		return errors.New(lbl.SearchStoreUnavailable)
	}
	raw := strings.TrimSpace(st.DraftKeys[keyID])
	if raw == "" {
		st.ActionError = lbl.KeyRequiredError
		st.bumpRev()
		return errors.New(lbl.KeyRequiredError)
	}
	view, err := host.Store.SetKey(keyID, raw)
	if err != nil {
		st.ActionError = err.Error()
		st.bumpRev()
		return err
	}
	st.setDraft(keyID, "")
	st.setShowPlain(keyID, false)
	st.setFocus("")
	if st.ExpandedKey == keyID {
		st.setExpanded("")
	}
	st.View = view
	st.Loaded = true
	st.bumpRev()
	if host.OnChanged != nil {
		host.OnChanged(view)
	}
	return nil
}

// ClearProviderKey 显式清除指定搜索源保存在 vault 中的加密 API Key。
func ClearProviderKey(st *WebSearchState, host WebSearchHost, keyID websearch.KeyID) error {
	if st == nil {
		return nil
	}
	st.EnsureInit()
	st.ActionError = ""
	st.StatusNotice = ""
	if host.Store == nil {
		st.ActionError = host.Labels.Resolve().SearchStoreUnavailable
		st.bumpRev()
		return errors.New(st.ActionError)
	}
	view, err := host.Store.SetKey(keyID, "")
	if err != nil {
		st.ActionError = err.Error()
		st.bumpRev()
		return err
	}
	st.setDraft(keyID, "")
	st.setShowPlain(keyID, false)
	st.setFocus("")
	if st.LastSavedKey == keyID {
		st.cancelSavedTimer()
		st.LastSavedKey = ""
		st.savedKeySig.Set("")
	}
	st.View = view
	st.Loaded = true
	st.bumpRev()
	if host.OnChanged != nil {
		host.OnChanged(view)
	}
	return nil
}

// BuildWebSearchOverlays 挂载网页搜索设置页的可选确认浮层。
func BuildWebSearchOverlays(st *WebSearchState, host WebSearchHost) {
	if st == nil {
		return
	}
	st.ensureSignals()
	c := ui.Current()
	ic := host.Icons.Resolve()
	type confirmKey struct {
		target websearch.KeyID
		loc    string
	}
	ui.DynamicOn(func() confirmKey {
		loc := ""
		if c != nil {
			loc = c.Locale()
		}
		return confirmKey{target: st.confirmSig.Get(), loc: loc}
	}, func(k confirmKey) {
		target := k.target
		if target == "" {
			return
		}
		en := isEnglishLocale(k.loc)
		lbl := host.Labels.ResolveForLocale(k.loc)
		name := providerDisplayNameLocale(string(target), en)
		overlay.ConfirmDialog(overlay.ConfirmDialogSpec{
			BackdropKey:  "websearch-clear-backdrop",
			DialogKey:    "websearch-clear-confirm",
			Icon:         ic.Trash,
			IconColor:    theme.Reader().Peek().Danger,
			Title:        lbl.ClearConfirmTitle(name),
			Detail:       lbl.ClearConfirmDetail,
			CancelKey:    "websearch-clear-cancel",
			CancelLabel:  func() string { return lbl.Cancel },
			ConfirmKey:   "websearch-clear-ok",
			ConfirmLabel: lbl.ClearKeyAction,
			ConfirmTone:  overlay.DialogToneDanger,
			OnCancel: func() {
				st.setConfirmClear("")
			},
			OnConfirm: func() {
				st.setConfirmClear("")
				_ = ClearProviderKey(st, host, target) // 错误写入 st.ActionError 横幅。
			},
		})
	})
}

func fieldBorder(p theme.Palette, focused, hovered bool) s.Color {
	if focused {
		return p.Accent.Alpha(0.55)
	}
	if hovered {
		return p.InkFaint.Alpha(0.55)
	}
	return p.Line
}
