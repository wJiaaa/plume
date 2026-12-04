// websearch_ops.go 定义 6 大搜索源元数据、Vault 加密密钥保存/清除、选源切换与确认弹窗挂载。
package searchindex

import (
	"errors"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/agent/runtime/websearch"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

type providerMeta struct {
	ID          string
	Name        string
	Description string
	KeyID       websearch.KeyID
	NeedsKey    bool
	KeylessMode websearch.KeylessMode
}

var allProviderSpecs = []providerMeta{
	{
		ID:          websearch.ProviderTavily,
		Name:        "Tavily",
		Description: "专为 AI Agent 优化的联网搜索，返回干净正文摘要与高质量来源。",
		KeyID:       websearch.KeyTavily,
		NeedsKey:    true,
	},
	{
		ID:          websearch.ProviderDeepSeek,
		Name:        "DeepSeek",
		Description: "使用 DeepSeek 兼容搜索端点检索最新网页资讯。",
		KeyID:       websearch.KeyDeepSeek,
		NeedsKey:    true,
	},
	{
		ID:          websearch.ProviderBrave,
		Name:        "Brave Search",
		Description: "独立索引的高隐私网页搜索引擎，返回结构化结果与发布日期。",
		KeyID:       websearch.KeyBrave,
		NeedsKey:    true,
	},
	{
		ID:          websearch.ProviderExa,
		Name:        "Exa",
		Description: "语义神经网络搜索，适合技术文档、论文与深度资料检索。",
		KeyID:       websearch.KeyExa,
		NeedsKey:    true,
	},
	{
		ID:          websearch.ProviderDDGInstant,
		Name:        "DuckDuckGo 速答",
		Description: "无需 API Key，未配置任何密钥时作为自动选源默认后端提供即时百科与摘要。",
		KeylessMode: websearch.KeylessDefault,
	},
	{
		ID:          websearch.ProviderDuckDuckGo,
		Name:        "DuckDuckGo 网页",
		Description: "无需 API Key 的网页抓取模式，仅在显式选中时启用。",
		KeylessMode: websearch.KeylessOptional,
	},
}

func providerDisplayName(id string) string {
	for _, spec := range allProviderSpecs {
		if spec.ID == id {
			return spec.Name
		}
	}
	return id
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
		return errors.New(st.ActionError)
	}
	view, err := host.Store.ToggleProvider(providerID)
	if err != nil {
		st.ActionError = err.Error()
		return err
	}
	st.View = view
	st.Loaded = true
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
		return errors.New(lbl.SearchStoreUnavailable)
	}
	raw := strings.TrimSpace(st.DraftKeys[keyID])
	if raw == "" {
		st.ActionError = lbl.KeyRequiredError
		return errors.New(lbl.KeyRequiredError)
	}
	view, err := host.Store.SetKey(keyID, raw)
	if err != nil {
		st.ActionError = err.Error()
		return err
	}
	st.DraftKeys[keyID] = ""
	st.ShowPlain[keyID] = false
	st.FocusField = ""
	st.View = view
	st.Loaded = true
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
		return errors.New(st.ActionError)
	}
	view, err := host.Store.SetKey(keyID, "")
	if err != nil {
		st.ActionError = err.Error()
		return err
	}
	st.DraftKeys[keyID] = ""
	st.ShowPlain[keyID] = false
	st.FocusField = ""
	st.View = view
	st.Loaded = true
	if host.OnChanged != nil {
		host.OnChanged(view)
	}
	return nil
}

// BuildWebSearchOverlays 挂载网页搜索设置页的可选确认浮层。
func BuildWebSearchOverlays(c *ui.Context, p theme.Palette, st *WebSearchState, host WebSearchHost) {
	if st == nil || st.ConfirmClearKey == "" {
		return
	}
	lbl := host.Labels.Resolve()
	ic := host.Icons.Resolve()
	target := st.ConfirmClearKey
	name := providerDisplayName(string(target))

	overlay.ConfirmDialog(c, p, overlay.ConfirmDialogSpec{
		BackdropKey:  "websearch-clear-backdrop",
		DialogKey:    "websearch-clear-confirm",
		Icon:         ic.Trash,
		IconColor:    p.Danger,
		Title:        lbl.ClearConfirmTitle(name),
		Detail:       lbl.ClearConfirmDetail,
		CancelKey:    "websearch-clear-cancel",
		CancelLabel:  lbl.Cancel,
		ConfirmKey:   "websearch-clear-ok",
		ConfirmLabel: lbl.ClearKeyAction,
		ConfirmTone:  overlay.DialogToneDanger,
		OnCancel: func() {
			st.ConfirmClearKey = ""
		},
		OnConfirm: func() {
			st.ConfirmClearKey = ""
			_ = ClearProviderKey(st, host, target) // 错误写入 st.ActionError 横幅。
		},
	})
}

func buildCompactActionBtn(
	c *ui.Context,
	p theme.Palette,
	key, visibleText, accessLabel string,
	tone action.ButtonTone,
	disabled bool,
	onClick func(),
) {
	btn := ui.ButtonBase(c.Key(key)).Height(theme.HeightDefault).Padding(0, theme.Space10).
		Radius(p.RBtn).Center().Label(accessLabel).Disabled(disabled)
	if !disabled {
		btn.Cursor(ui.CursorPointer)
	}
	bg, fg, border := ui.Transparent, p.Ink, p.Line
	hasBorder := true
	switch tone {
	case action.TonePrimary:
		hasBorder = false
		bg, fg = p.Ink, p.Shell
		if !disabled && btn.Hovered() {
			bg = p.Ink.Mix(p.Shell, 0.16)
		}
	case action.ToneDangerOutline:
		bg, fg, border = ui.Transparent, p.Danger, p.Line
		if !disabled && btn.Hovered() {
			bg = p.Danger.Alpha(0.10)
			border = p.Danger.Alpha(0.50)
		}
	}
	if disabled {
		btn.Opacity(0.42)
	}
	p.Hover(btn.Background(bg))
	if hasBorder {
		btn.Border(1, border)
	}
	btn.Children(func() {
		ui.Text(c, visibleText).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(fg).SingleLine()
	})
	if !disabled && onClick != nil {
		btn.OnClick(onClick)
	}
}

func fieldBorder(p theme.Palette, focused, hovered bool) ui.Color {
	if focused {
		return p.Accent.Alpha(0.55)
	}
	if hovered {
		return p.InkFaint.Alpha(0.55)
	}
	return p.Line
}
