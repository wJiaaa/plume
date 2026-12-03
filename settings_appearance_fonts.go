// settings_appearance_fonts.go 管理 UI 字体与代码字体偏好、withHanFallback 中文回退链、本机等宽字体异步探测及外观设置行。
package main

import (
	"fmt"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/ui/form"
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

var hanFallbackFamilies = []string{
	`"Microsoft YaHei UI"`,
	`"Microsoft YaHei"`,
	`"PingFang SC"`,
	`"Noto Sans CJK SC"`,
}

type appearanceFontsState struct {
	probeStarted    bool
	probed          bool
	allFamilies     map[string]bool // lower-case family name -> installed
	extraMono       []string
	codeCustomOpen  bool
	uiFontEditing   bool
	uiFontDraft     string
	uiFontHandle    ui.Handle
	codeFontEditing bool
	codeFontDraft   string
	codeFontHandle  ui.Handle
}

// withHanFallback 在等宽字体栈的通用 monospace 之前补入跨平台中文无衬线回退，避免 Windows/macOS 混排生硬回落。
func withHanFallback(stack string) string {
	trimmed := strings.TrimSpace(stack)
	if trimmed == "" {
		return "monospace"
	}
	parts := splitFontStack(trimmed)
	present := make(map[string]bool, len(parts))
	for _, p := range parts {
		present[strings.ToLower(unquoteFontName(p))] = true
	}
	var missing []string
	for _, han := range hanFallbackFamilies {
		if !present[strings.ToLower(unquoteFontName(han))] {
			missing = append(missing, han)
		}
	}
	if len(missing) == 0 {
		return trimmed
	}
	monoIdx := -1
	for i, p := range parts {
		if strings.EqualFold(unquoteFontName(p), "monospace") {
			monoIdx = i
			break
		}
	}
	out := make([]string, 0, len(parts)+len(missing))
	if monoIdx >= 0 {
		out = append(out, parts[:monoIdx]...)
		out = append(out, missing...)
		out = append(out, parts[monoIdx:]...)
	} else {
		out = append(out, parts...)
		out = append(out, missing...)
	}
	return strings.Join(out, ", ")
}

func splitFontStack(stack string) []string {
	raw := strings.Split(stack, ",")
	out := make([]string, 0, len(raw))
	for _, part := range raw {
		if s := strings.TrimSpace(part); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func unquoteFontName(name string) string {
	return strings.Trim(strings.TrimSpace(name), `"'`)
}

func collapseSpaces(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func localMonoFontStack(family string) string {
	return fmt.Sprintf(`"%s", ui-monospace, Menlo, "PingFang SC", monospace`, family)
}

func (a *app) resolvedCodeFont() string {
	raw := a.prefs.codeFontRaw()
	if raw == "" {
		return "monospace"
	}
	return withHanFallback(raw)
}

// ensureMonoFontsProbed 仅触发一次后台系统字体探测，绝不在渲染帧主线程同步调用 ui.FontFamilies()。
func (a *app) ensureMonoFontsProbed() {
	st := &a.appearanceFonts
	if st.probeStarted {
		return
	}
	st.probeStarted = true
	update := a.update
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
		apply := func() {
			a.appearanceFonts.allFamilies = all
			a.appearanceFonts.extraMono = extras
			a.appearanceFonts.probed = true
		}
		if update != nil {
			update(apply)
		} else {
			apply()
		}
	}()
}

func (a *app) codeFontAvailable(opt codeFontOption) bool {
	if opt.family == "" || !a.appearanceFonts.probed {
		return true
	}
	return a.appearanceFonts.allFamilies[strings.ToLower(opt.family)]
}

func (a *app) matchCodeFontOption(stack string) (codeFontOption, bool) {
	norm := collapseSpaces(stack)
	if norm == "" || norm == collapseSpaces(defaultSystemMonoStack) {
		return builtinCodeFontOptions[0], true
	}
	for _, opt := range builtinCodeFontOptions {
		if collapseSpaces(opt.stack) == norm {
			return opt, true
		}
	}
	for _, fam := range a.appearanceFonts.extraMono {
		s := localMonoFontStack(fam)
		if collapseSpaces(s) == norm {
			return codeFontOption{label: fam, family: fam, stack: s}, true
		}
	}
	return codeFontOption{}, false
}

func (a *app) codeFontMenuOptions(curOpt codeFontOption, matched bool) []codeFontOption {
	out := make([]codeFontOption, 0, len(builtinCodeFontOptions)+len(a.appearanceFonts.extraMono))
	for _, opt := range builtinCodeFontOptions {
		if a.codeFontAvailable(opt) || (matched && opt.stack == curOpt.stack) {
			out = append(out, opt)
		}
	}
	for _, fam := range a.appearanceFonts.extraMono {
		out = append(out, codeFontOption{label: fam, family: fam, stack: localMonoFontStack(fam)})
	}
	return out
}

func (a *app) buildUIFontRow(c *ui.Context, p palette, m locales.Messages) {
	st := &a.appearanceFonts
	saved := a.prefs.uiFontStack()
	if !st.uiFontEditing {
		st.uiFontDraft = saved
	}
	a.settingsRow(c, m.SettingsAppearanceUIFontTitle(), "", p, func() {
		ui.Box(c).Width(220).Children(func() {
			prev := st.uiFontDraft
			_, input := form.TextField(c, p.core, form.TextFieldSpec{
				BoxKey:      "set-uifont-box",
				InputKey:    "set-uifont",
				Value:       &st.uiFontDraft,
				Label:       m.SettingsAppearanceUIFontTitle(),
				Placeholder: m.SettingsAppearanceUIFontPlaceholder(),
				Handle:      &st.uiFontHandle,
			})
			focused := input.Focused()
			if st.uiFontDraft != prev {
				st.uiFontEditing = true
				a.prefs.UIFont = sanitizeFontStack(st.uiFontDraft)
				a.savePreferences()
				a.notifyPopoutWindows()
			}
			if st.uiFontEditing && !focused {
				st.uiFontEditing = false
				st.uiFontDraft = a.prefs.uiFontStack()
			}
		})
	})
}

func (a *app) buildCodeFontRows(c *ui.Context, p palette, m locales.Messages) {
	a.ensureMonoFontsProbed()
	st := &a.appearanceFonts
	savedRaw := a.prefs.codeFontRaw()
	matchedOpt, matched := a.matchCodeFontOption(savedRaw)
	showCustom := st.codeCustomOpen || (savedRaw != "" && !matched)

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
	a.settingsRow(c, m.SettingsCodeFontTitle(), m.SettingsCodeFontDetail(), p, func() {
		sel := form.Select(c, p.core, form.SelectSpec{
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
					st.codeCustomOpen = false
					st.codeFontEditing = false
					if choice.useSystem {
						a.prefs.CodeFont = ""
					} else {
						a.prefs.CodeFont = choice.stack
					}
					a.savePreferences()
					a.notifyPopoutWindows()
				}
			}
			menu.Separator()
			if menu.Item(m.SettingsCodeFontCustom()).Checked(showCustom).Chosen() {
				st.codeCustomOpen = true
				st.codeFontDraft = savedRaw
			}
		})
	})

	if showCustom {
		if !st.codeFontEditing {
			st.codeFontDraft = savedRaw
		}
		a.settingsRow(c, m.SettingsCodeFontCustomStackTitle(), m.SettingsCodeFontCustomStackDetail(), p, func() {
			ui.Box(c).Width(240).Children(func() {
				prev := st.codeFontDraft
				_, input := form.TextField(c, p.core, form.TextFieldSpec{
					BoxKey:      "set-codefont-custom-box",
					InputKey:    "set-codefont-custom",
					Value:       &st.codeFontDraft,
					Label:       m.SettingsCodeFontCustomStackTitle(),
					Placeholder: `"Fira Code", ui-monospace, Menlo, monospace`,
					Handle:      &st.codeFontHandle,
				})
				input.Font("monospace")
				focused := input.Focused()
				if st.codeFontDraft != prev {
					st.codeFontEditing = true
					st.codeCustomOpen = true
					a.prefs.CodeFont = sanitizeFontStack(st.codeFontDraft)
					a.savePreferences()
					a.notifyPopoutWindows()
				}
				if st.codeFontEditing && !focused {
					st.codeFontEditing = false
					st.codeFontDraft = a.prefs.codeFontRaw()
				}
			})
		})
	}
}
