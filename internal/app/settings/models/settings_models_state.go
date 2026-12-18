// settings_models_state.go 定义模型设置页的共享常量、API 格式映射、供应商官方品牌徽章与密码输入框辅助组件。
package models

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/core/providers/magpie"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

var providerAPIFormats = []llm.APIFormat{
	llm.APIOpenAIResponses,
	llm.APIOpenAIChat,
	llm.APIAnthropicMessages,
}

var providerAPIFormatLabels = []string{
	"Responses",
	"Chat Completions",
	"Messages",
}

func apiFormatIndex(api llm.APIFormat, fallback int) int {
	for i, f := range providerAPIFormats {
		if f == api {
			return i
		}
	}
	return fallback
}

func providerBrand(prov llm.ProviderConfig) kit.ModelBrand {
	var modelIDs []string
	if len(prov.Models) > 0 {
		modelIDs = make([]string, len(prov.Models))
		for i := range prov.Models {
			modelIDs[i] = prov.Models[i].ModelID
		}
	}
	return kit.BrandOfProvider(prov.Name, prov.BaseURL, modelIDs)
}

func buildProviderBrandBadge(prov llm.ProviderConfig, size float32) {
	kit.BuildProviderBrandBadge(providerBrand(prov), prov.API, size, !prov.Enabled)
}

type passwordFieldSpec struct {
	boxKey      string
	inputKey    string
	label       string
	placeholder func() string
	value       *ui.Signal[string]
	showPlain   *ui.Signal[bool]
	ref         *ui.Element
	onChange    func(string)
	onSubmit    func()
	onTextKey   func(ui.TextKey) bool
}

// buildPasswordTextField 渲染等宽密码单行输入框，响应式切换明文/密文掩码且保持焦点不断。
func buildPasswordTextField(spec passwordFieldSpec) {
	r := theme.Reader()
	box := ui.Row().Key(spec.boxKey).Style(
		s.Width(s.Fill), s.Height(theme.HeightForm), s.Padding(0, theme.Space8), s.Gap(theme.Space6),
		s.BorderWidth(1), s.Align(s.Center),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(
				s.Radius(cur.RBtn), s.Background(cur.Input), s.BorderColor(cur.Line),
				s.Hover(s.BorderColor(cur.InkFaint.Alpha(0.55))),
				s.FocusWithin(s.BorderColor(cur.InkFaint.Alpha(0.55))),
				theme.HoverWithAttr(motion.FieldFocusSpec(), cur.Animating),
			)
		}),
	)
	box.Children(func() {
		ti := ui.TextInputBase(spec.value).
			Placeholder(spec.placeholder).
			Password(func() bool { return !spec.showPlain.Get() })
		if spec.onTextKey != nil {
			ti.OnTextKey(spec.onTextKey)
		}
		if spec.onSubmit != nil {
			ti.OnSubmit(spec.onSubmit)
		}
		if spec.onChange != nil {
			ti.OnChange(func() { spec.onChange(spec.value.Peek()) })
		}
		el := ti.Key(spec.inputKey).
			Label(spec.label).
			Style(
				s.PlaceholderColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
				s.Font("monospace"),
				s.FontSize(theme.FontControl),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
				s.Grow(1), s.MinWidth(0),
			).
			ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
		if spec.ref != nil {
			el.Ref(spec.ref)
		}
	})
}

func mergeMagpieFetchedModels(existing, fetched []magpie.Model) []magpie.Model {
	byID := make(map[string]magpie.Model, len(existing))
	for _, m := range existing {
		byID[m.ID] = m
	}
	out := make([]magpie.Model, 0, len(fetched))
	for _, m := range fetched {
		if prev, ok := byID[m.ID]; ok {
			if m.Context <= 0 && prev.Context > 0 {
				m.Context = prev.Context
			}
			if m.Name == m.ID && prev.Name != "" && prev.Name != prev.ID {
				m.Name = prev.Name
			}
		}
		out = append(out, m)
	}
	return out
}

func (a *view) pickedMagpieModelIDs(prov llm.ProviderConfig) []string {
	var out []string
	for _, mod := range prov.Models {
		if a.app.Settings.SettingsModels.SelectedModels[mod.ModelID] {
			out = append(out, mod.ModelID)
		}
	}
	return out
}
