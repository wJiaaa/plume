// settings_appearance_fonts.go 管理 UI 字体与代码字体偏好、withHanFallback 中文回退链、本机等宽字体异步探测及外观设置行。
package appearance

import (
	"fmt"
	"plume/internal/app/state/kit"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/theme"
)

const defaultSystemMonoStack = `ui-monospace, "SF Mono", Menlo, "Cascadia Mono", Consolas, monospace`

type codeFontOption struct {
	label     string
	useSystem bool
	family    string // 空表示系统等宽
	stack     string
}

var builtinCodeFontOptions = []codeFontOption{
	{useSystem: true, stack: defaultSystemMonoStack},
	{label: "JetBrains Mono", family: "JetBrains Mono", stack: `"JetBrains Mono", ui-monospace, Menlo, monospace`},
	{label: "SF Mono", family: "SF Mono", stack: `"SF Mono", ui-monospace, Menlo, monospace`},
	{label: "Menlo", family: "Menlo", stack: `Menlo, ui-monospace, monospace`},
	{label: "Monaco", family: "Monaco", stack: `Monaco, ui-monospace, monospace`},
	{label: "Fira Code", family: "Fira Code", stack: `"Fira Code", ui-monospace, Menlo, monospace`},
	{label: "Cascadia Code", family: "Cascadia Code", stack: `"Cascadia Code", ui-monospace, Consolas, monospace`},
	{label: "Source Code Pro", family: "Source Code Pro", stack: `"Source Code Pro", ui-monospace, Menlo, monospace`},
	{label: "IBM Plex Mono", family: "IBM Plex Mono", stack: `"IBM Plex Mono", ui-monospace, Menlo, monospace`},
	{label: "Roboto Mono", family: "Roboto Mono", stack: `"Roboto Mono", ui-monospace, Menlo, monospace`},
	{label: "Consolas", family: "Consolas", stack: `Consolas, ui-monospace, monospace`},
}

func collapseSpaces(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func localMonoFontStack(family string) string {
	return fmt.Sprintf(`"%s", ui-monospace, Menlo, "PingFang SC", monospace`, family)
}

// ensureMonoFontsProbed 仅触发一次后台系统字体探测，绝不在渲染帧主线程同步调用 ui.FontFamilies()。
func (a *view) ensureMonoFontsProbed() {
	st := &a.Settings.AppearanceFonts
	if st.ProbeStarted {
		return
	}
	st.ProbeStarted = true
	update := a.RT.DispatchFn()
	if update == nil {
		// 无主线程派发回调（如无头单测）时不在后台协程直接写状态，避免与渲染帧竞态。
		return
	}
	go func() {
		fams := ui.FontFamilies()
		all := make(map[string]bool, len(fams))
		presetNames := make(map[string]bool, len(builtinCodeFontOptions))
		for _, opt := range builtinCodeFontOptions {
			if opt.family != "" {
				presetNames[strings.ToLower(opt.family)] = true
			}
		}
		var extras []string
		seenExtra := map[string]bool{}
		for _, fam := range fams {
			name := strings.TrimSpace(fam.Name)
			if name == "" || strings.Contains(name, `"`) {
				continue
			}
			lower := strings.ToLower(name)
			all[lower] = true
			if fam.Monospaced && !presetNames[lower] && !seenExtra[lower] {
				seenExtra[lower] = true
				extras = append(extras, name)
			}
		}
		sort.Strings(extras)
		update(func() {
			a.Settings.AppearanceFonts.AllFamilies = all
			a.Settings.AppearanceFonts.ExtraMono = extras
			a.Settings.AppearanceFonts.Probed = true
		})
	}()
}

func (a *view) codeFontAvailable(opt codeFontOption) bool {
	if opt.family == "" || !a.Settings.AppearanceFonts.Probed {
		return true
	}
	return a.Settings.AppearanceFonts.AllFamilies[strings.ToLower(opt.family)]
}

func (a *view) matchCodeFontOption(stack string) (codeFontOption, bool) {
	norm := collapseSpaces(stack)
	if norm == "" || norm == collapseSpaces(defaultSystemMonoStack) {
		return builtinCodeFontOptions[0], true
	}
	for _, opt := range builtinCodeFontOptions {
		if collapseSpaces(opt.stack) == norm {
			return opt, true
		}
	}
	for _, fam := range a.Settings.AppearanceFonts.ExtraMono {
		s := localMonoFontStack(fam)
		if collapseSpaces(s) == norm {
			return codeFontOption{label: fam, family: fam, stack: s}, true
		}
	}
	return codeFontOption{}, false
}

func (a *view) codeFontMenuOptions(curOpt codeFontOption, matched bool) []codeFontOption {
	out := make([]codeFontOption, 0, len(builtinCodeFontOptions)+len(a.Settings.AppearanceFonts.ExtraMono))
	for _, opt := range builtinCodeFontOptions {
		if a.codeFontAvailable(opt) || (matched && opt.stack == curOpt.stack) {
			out = append(out, opt)
		}
	}
	for _, fam := range a.Settings.AppearanceFonts.ExtraMono {
		out = append(out, codeFontOption{label: fam, family: fam, stack: localMonoFontStack(fam)})
	}
	return out
}

func (a *view) buildUIFontRow(c *ui.Context, p theme.Palette, m locales.Messages, darkMode bool) {
	st := &a.Settings.AppearanceFonts
	saved := a.Prefs.UiFontStackFor(darkMode)
	if !st.UiFontEditing {
		st.UiFontDraft = saved
	}
	kit.SettingsRow(c, m.SettingsAppearanceUIFontTitle(), "", p, func() {
		ui.Box(c).Width(220).Children(func() {
			prev := st.UiFontDraft
			_, input := form.TextField(c, p, form.TextFieldSpec{
				BoxKey:      "set-uifont-box",
				InputKey:    "set-uifont",
				Value:       &st.UiFontDraft,
				Label:       m.SettingsAppearanceUIFontTitle(),
				Placeholder: m.SettingsAppearanceUIFontPlaceholder(),
				Handle:      &st.UiFontHandle,
			})
			focused := input.Focused()
			if st.UiFontDraft != prev {
				st.UiFontEditing = true
				sanitized := state.SanitizeFontStack(st.UiFontDraft)
				if darkMode {
					a.Prefs.DarkUIFont = sanitized
				} else {
					a.Prefs.LightUIFont = sanitized
				}
				a.SavePreferences()
				a.host.NotifyPopoutWindows()
			}
			if st.UiFontEditing && !focused {
				st.UiFontEditing = false
				st.UiFontDraft = a.Prefs.UiFontStackFor(darkMode)
			}
		})
	})
}

func (a *view) buildCodeFontRows(c *ui.Context, p theme.Palette, m locales.Messages) {
	a.ensureMonoFontsProbed()
	st := &a.Settings.AppearanceFonts
	savedRaw := a.Prefs.CodeFontRaw()
	matchedOpt, matched := a.matchCodeFontOption(savedRaw)
	showCustom := st.CodeCustomOpen || (savedRaw != "" && !matched)

	optionLabel := func(opt codeFontOption) string {
		name := opt.label
		if opt.useSystem {
			name = m.SettingsCodeFontSystem()
		}
		if !a.codeFontAvailable(opt) {
			return m.SettingsCodeFontNotInstalled(name)
		}
		return name
	}

	curLabel := m.SettingsCodeFontCustom()
	if !showCustom && matched {
		curLabel = optionLabel(matchedOpt)
	}

	options := a.codeFontMenuOptions(matchedOpt, matched)
	kit.SettingsRow(c, m.SettingsCodeFontTitle(), m.SettingsCodeFontDetail(), p, func() {
		sel := form.Select(c, p, form.SelectSpec{
			Key:   "set-code-font",
			Label: m.SettingsCodeFontTitle(),
			Value: curLabel,
			Width: 210,
		})
		sel.Menu(func(menu *ui.Menu) {
			for _, item := range options {
				choice := item
				checked := !showCustom && matched && choice.stack == matchedOpt.stack
				if menu.Item(optionLabel(choice)).Checked(checked).Chosen() {
					st.CodeCustomOpen = false
					st.CodeFontEditing = false
					if choice.useSystem {
						a.Prefs.CodeFont = ""
					} else {
						a.Prefs.CodeFont = choice.stack
					}
					a.SavePreferences()
					a.host.NotifyPopoutWindows()
				}
			}
			menu.Separator()
			if menu.Item(m.SettingsCodeFontCustom()).Checked(showCustom).Chosen() {
				st.CodeCustomOpen = true
				st.CodeFontDraft = savedRaw
			}
		})
	})

	if showCustom {
		if !st.CodeFontEditing {
			st.CodeFontDraft = savedRaw
		}
		kit.SettingsRow(c, m.SettingsCodeFontCustomStackTitle(), m.SettingsCodeFontCustomStackDetail(), p, func() {
			ui.Box(c).Width(240).Children(func() {
				prev := st.CodeFontDraft
				_, input := form.TextField(c, p, form.TextFieldSpec{
					BoxKey:      "set-codefont-custom-box",
					InputKey:    "set-codefont-custom",
					Value:       &st.CodeFontDraft,
					Label:       m.SettingsCodeFontCustomStackTitle(),
					Placeholder: `"Fira Code", ui-monospace, Menlo, monospace`,
					Handle:      &st.CodeFontHandle,
				})
				input.Font("monospace")
				focused := input.Focused()
				if st.CodeFontDraft != prev {
					st.CodeFontEditing = true
					st.CodeCustomOpen = true
					a.Prefs.CodeFont = state.SanitizeFontStack(st.CodeFontDraft)
					a.SavePreferences()
					a.host.NotifyPopoutWindows()
				}
				if st.CodeFontEditing && !focused {
					st.CodeFontEditing = false
					st.CodeFontDraft = a.Prefs.CodeFontRaw()
				}
			})
		})
	}
}
