// store_appearance.go 提供 prefs.Store 全部 35 项外观、字号、代码主题、动效、排版、流式与背景偏好的读写及派生访问器。
package prefs

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/core/appearance"
	"plume/internal/ui/engines/markdown/syntax"
	"plume/internal/ui/tokens/codetheme"
	"plume/internal/ui/tokens/theme"
)

const (
	icLBg, icLFg = codetheme.DefaultInlineLightBg, codetheme.DefaultInlineLightFg
	icDBg, icDFg = codetheme.DefaultInlineDarkBg, codetheme.DefaultInlineDarkFg
)

var mToP, mdToP, defAcc = MotionSnapshot.ToPref, MarkdownStyleSnapshot.ToPref, theme.ColorToHex(AccentPresets[0].Color)

func (s *Store) loadAppearance(p Preferences) {
	s.theme.set(p.Theme)
	s.accL.set(p.LightAccentColor)
	s.accD.set(p.DarkAccentColor)
	s.lightBg.set(p.LightBackground)
	s.lightFg.set(p.LightForeground)
	s.darkBg.set(p.DarkBackground)
	s.darkFg.set(p.DarkForeground)
	s.uiL.set(p.LightUIFont)
	s.uiD.set(p.DarkUIFont)
	s.codeFont.set(p.CodeFont)
	s.lightContrast.setPtr(p.LightContrast)
	s.darkContrast.setPtr(p.DarkContrast)
	s.ptrCursor.setPtr(p.UsePointerCursor)
	s.fontSize.set(p.FontSize)
	s.wideChat.set(p.WideChat)
	s.todoPos.set(p.TodoPosition)
	s.diffM.set(p.DiffMarkers)
	s.codeL.set(p.CodeLightTheme)
	s.codeD.set(p.CodeDarkTheme)
	s.codeSize.set(p.CodeFontSize)
	s.codeLH.set(p.CodeLineHeight)
	s.codeLS.set(p.CodeLetterSpacing)
	s.icLBg.set(p.InlineCodeLightBg)
	s.icLFg.set(p.InlineCodeLightFg)
	s.icDBg.set(p.InlineCodeDarkBg)
	s.icDFg.set(p.InlineCodeDarkFg)
	s.runInd.set(p.RunningIndicator)
	s.rm.set(p.ReduceMotion)
	s.motion.set(optMapIn(p.InteractionMotion, InteractionMotionPref.Snapshot))
	s.mdStyle.set(optMapIn(p.MarkdownStyle, MarkdownStylePref.Snapshot))
	s.stream.set(optFromPtr(p.StreamText), streamEq)
	s.vibrancy.setPtr(p.Vibrancy)
	s.fontSmooth.setPtr(p.FontSmoothing)
	s.grain.set(p.Grain)
	s.chatBg.set(optMapIn(p.ChatBackground, bgTo), bgEq)
}

func (s *Store) snapshotAppearance(p *Preferences) {
	p.Theme, p.Grain = s.theme.peek(), s.grain.peek()
	p.LightAccentColor, p.DarkAccentColor = s.accL.peek(), s.accD.peek()
	p.LightBackground, p.LightForeground = s.lightBg.peek(), s.lightFg.peek()
	p.DarkBackground, p.DarkForeground = s.darkBg.peek(), s.darkFg.peek()
	p.LightUIFont, p.DarkUIFont = s.uiL.peek(), s.uiD.peek()
	p.CodeFont = s.codeFont.peek()
	p.LightContrast, p.DarkContrast = s.lightContrast.peekPtr(), s.darkContrast.peekPtr()
	p.UsePointerCursor = s.ptrCursor.peekPtr()
	p.FontSize, p.WideChat = s.fontSize.peek(), s.wideChat.peek()
	p.TodoPosition, p.DiffMarkers = s.todoPos.peek(), s.diffM.peek()
	p.CodeLightTheme, p.CodeDarkTheme = s.codeL.peek(), s.codeD.peek()
	p.CodeFontSize = s.codeSize.peek()
	p.CodeLineHeight, p.CodeLetterSpacing = s.codeLH.peek(), s.codeLS.peek()
	p.InlineCodeLightBg, p.InlineCodeLightFg = s.icLBg.peek(), s.icLFg.peek()
	p.InlineCodeDarkBg, p.InlineCodeDarkFg = s.icDBg.peek(), s.icDFg.peek()
	p.RunningIndicator, p.ReduceMotion = s.runInd.peek(), s.rm.peek()
	p.InteractionMotion = optMapOut(s.motion.peek(), mToP)
	p.MarkdownStyle = optMapOut(s.mdStyle.peek(), mdToP)
	p.StreamText = optPtr(s.stream.peek())
	p.Vibrancy, p.FontSmoothing = s.vibrancy.peekPtr(), s.fontSmooth.peekPtr()
	p.ChatBackground = optMapOut(s.chatBg.peek(), bgFrom)
}

// 原始外观偏好字段响应式读写器（全指针接收者，零值惰性可用）。

func (s *Store) Theme() string                             { return s.theme.get() }
func (s *Store) SetTheme(v string)                         { s.theme.set(v) }
func (s *Store) LightAccentColor() string                  { return s.accL.get() }
func (s *Store) SetLightAccentColor(v string)              { s.accL.set(v) }
func (s *Store) DarkAccentColor() string                   { return s.accD.get() }
func (s *Store) SetDarkAccentColor(v string)               { s.accD.set(v) }
func (s *Store) LightBackground() string                   { return s.lightBg.get() }
func (s *Store) SetLightBackground(v string)               { s.lightBg.set(v) }
func (s *Store) LightForeground() string                   { return s.lightFg.get() }
func (s *Store) SetLightForeground(v string)               { s.lightFg.set(v) }
func (s *Store) DarkBackground() string                    { return s.darkBg.get() }
func (s *Store) SetDarkBackground(v string)                { s.darkBg.set(v) }
func (s *Store) DarkForeground() string                    { return s.darkFg.get() }
func (s *Store) SetDarkForeground(v string)                { s.darkFg.set(v) }
func (s *Store) LightUIFont() string                       { return s.uiL.get() }
func (s *Store) SetLightUIFont(v string)                   { s.uiL.set(v) }
func (s *Store) DarkUIFont() string                        { return s.uiD.get() }
func (s *Store) SetDarkUIFont(v string)                    { s.uiD.set(v) }
func (s *Store) CodeFont() string                          { return s.codeFont.get() }
func (s *Store) SetCodeFont(v string)                      { s.codeFont.set(v) }
func (s *Store) LightContrast() *float64                   { return s.lightContrast.ptr() }
func (s *Store) SetLightContrast(v *float64)               { s.lightContrast.setPtr(v) }
func (s *Store) DarkContrast() *float64                    { return s.darkContrast.ptr() }
func (s *Store) SetDarkContrast(v *float64)                { s.darkContrast.setPtr(v) }
func (s *Store) UsePointerCursor() *bool                   { return s.ptrCursor.ptr() }
func (s *Store) SetUsePointerCursor(v *bool)               { s.ptrCursor.setPtr(v) }
func (s *Store) FontSize() int                             { return s.fontSize.get() }
func (s *Store) SetFontSize(v int)                         { s.fontSize.set(v) }
func (s *Store) WideChat() bool                            { return s.wideChat.get() }
func (s *Store) SetWideChat(v bool)                        { s.wideChat.set(v) }
func (s *Store) TodoPosition() string                      { return s.todoPos.get() }
func (s *Store) SetTodoPosition(v string)                  { s.todoPos.set(v) }
func (s *Store) DiffMarkers() string                       { return s.diffM.get() }
func (s *Store) SetDiffMarkers(v string)                   { s.diffM.set(v) }
func (s *Store) CodeLightTheme() string                    { return s.codeL.get() }
func (s *Store) SetCodeLightTheme(v string)                { s.codeL.set(v) }
func (s *Store) CodeDarkTheme() string                     { return s.codeD.get() }
func (s *Store) SetCodeDarkTheme(v string)                 { s.codeD.set(v) }
func (s *Store) CodeFontSize() int                         { return s.codeSize.get() }
func (s *Store) SetCodeFontSize(v int)                     { s.codeSize.set(v) }
func (s *Store) CodeLineHeight() float32                   { return s.codeLH.get() }
func (s *Store) SetCodeLineHeight(v float32)               { s.codeLH.set(v) }
func (s *Store) CodeLetterSpacing() float32                { return s.codeLS.get() }
func (s *Store) SetCodeLetterSpacing(v float32)            { s.codeLS.set(v) }
func (s *Store) InlineCodeLightBg() string                 { return s.icLBg.get() }
func (s *Store) SetInlineCodeLightBg(v string)             { s.icLBg.set(v) }
func (s *Store) InlineCodeLightFg() string                 { return s.icLFg.get() }
func (s *Store) SetInlineCodeLightFg(v string)             { s.icLFg.set(v) }
func (s *Store) InlineCodeDarkBg() string                  { return s.icDBg.get() }
func (s *Store) SetInlineCodeDarkBg(v string)              { s.icDBg.set(v) }
func (s *Store) InlineCodeDarkFg() string                  { return s.icDFg.get() }
func (s *Store) SetInlineCodeDarkFg(v string)              { s.icDFg.set(v) }
func (s *Store) RunningIndicator() string                  { return s.runInd.get() }
func (s *Store) SetRunningIndicator(v string)              { s.runInd.set(v) }
func (s *Store) ReduceMotion() string                      { return s.rm.get() }
func (s *Store) SetReduceMotion(v string)                  { s.rm.set(v) }
func (s *Store) Vibrancy() *bool                           { return s.vibrancy.ptr() }
func (s *Store) SetVibrancy(v *bool)                       { s.vibrancy.setPtr(v) }
func (s *Store) FontSmoothing() *bool                      { return s.fontSmooth.ptr() }
func (s *Store) SetFontSmoothing(v *bool)                  { s.fontSmooth.setPtr(v) }
func (s *Store) Grain() string                             { return s.grain.get() }
func (s *Store) SetGrain(v string)                         { s.grain.set(v) }
func (s *Store) InteractionMotion() *InteractionMotionPref { return optMapOut(s.motion.get(), mToP) }
func (s *Store) MarkdownStyle() *MarkdownStylePref         { return optMapOut(s.mdStyle.get(), mdToP) }
func (s *Store) StreamText() *syntax.StreamTextConfig      { return optPtr(s.stream.get(streamEq)) }
func (s *Store) ChatBackground() *ChatBackgroundPrefs      { return optMapOut(s.chatBg.get(bgEq), bgFrom) }
func (s *Store) SetChatBackground(v *ChatBackgroundPrefs)  { s.chatBg.set(optMapIn(v, bgTo), bgEq) }

// 兼容 Preferences 全部既有外观派生读方法与规范化写方法（仅订阅各方法实际依赖的细粒度信号）。

func (s *Store) VibrancyEnabled() bool             { return s.vibrancy.or(true) }
func (s *Store) FontSmoothingEnabled() bool        { return s.fontSmooth.or(false) }
func (s *Store) UsePointerCursorEnabled() bool     { return s.ptrCursor.or(false) }
func (s *Store) TodoInTranscript() bool            { return s.ResolvedTodoPosition() == TodoPositionTranscript }
func (s *Store) FontSizeValue() float32            { return dto{FontSize: s.fontSize.get()}.FontSizeValue() }
func (s *Store) CodeFontRaw() string               { return SanitizeFontStack(s.codeFont.get()) }
func (s *Store) GrainEnabled() bool                { return dto{Grain: s.grain.get()}.GrainEnabled() }
func (s *Store) LightBgHex() string                { return hexOr(s.lightBg.get(), DefaultLightBgHex) }
func (s *Store) LightFgHex() string                { return hexOr(s.lightFg.get(), DefaultLightFgHex) }
func (s *Store) DarkBgHex() string                 { return hexOr(s.darkBg.get(), DefaultDarkBgHex) }
func (s *Store) DarkFgHex() string                 { return hexOr(s.darkFg.get(), DefaultDarkFgHex) }
func (s *Store) ResolvedInlineCodeLightBg() string { return hexOr(s.icLBg.get(), icLBg) }
func (s *Store) ResolvedInlineCodeLightFg() string { return hexOr(s.icLFg.get(), icLFg) }
func (s *Store) ResolvedInlineCodeDarkBg() string  { return hexOr(s.icDBg.get(), icDBg) }
func (s *Store) ResolvedInlineCodeDarkFg() string  { return hexOr(s.icDFg.get(), icDFg) }
func (s *Store) CodeStyle() CodeStyle              { return s.codePrefs().CodeStyle() }
func (s *Store) ResetInteractionMotion()           { s.motion.set(optVal[MotionSnapshot]{}) }
func (s *Store) ChatBackgroundShowOnNewChat() bool { return s.chatBgShow(true) }
func (s *Store) ChatBackgroundShowInChat() bool    { return s.chatBgShow(false) }
func (s *Store) ReduceMotionMode() string          { return dto{ReduceMotion: s.rm.get()}.ReduceMotionMode() }
func (s *Store) DiffMarkersMode() string           { return dto{DiffMarkers: s.diffM.get()}.DiffMarkersMode() }
func (s *Store) DiffIndicators() editor.DiffIndicators {
	return dto{DiffMarkers: s.diffM.get()}.DiffIndicators()
}
func (s *Store) CodeLightThemeID() string {
	return dto{CodeLightTheme: s.codeL.get()}.CodeLightThemeID()
}
func (s *Store) CodeDarkThemeID() string { return dto{CodeDarkTheme: s.codeD.get()}.CodeDarkThemeID() }
func (s *Store) AccentHexFor(dark bool) string {
	return hexOr(s.pick(dark, &s.accL, &s.accD), defAcc)
}
func (s *Store) UiFontStackFor(dark bool) string {
	return SanitizeFontStack(s.pick(dark, &s.uiL, &s.uiD))
}
func (s *Store) MotionSnapshot() MotionSnapshot                   { return optOr(s.motion.get(), defMotion) }
func (s *Store) ResolvedInteractionMotion() InteractionMotionPref { return s.MotionSnapshot().ToPref() }
func (s *Store) MarkdownStyleSnapshot() MarkdownStyleSnapshot     { return optOr(s.mdStyle.get(), defMD) }
func (s *Store) ResolvedMarkdownStyle() MarkdownStylePref         { return s.MarkdownStyleSnapshot().ToPref() }
func (s *Store) RunningIndicatorStyle() string {
	return dto{RunningIndicator: s.runInd.get()}.RunningIndicatorStyle()
}
func (s *Store) ResolvedTodoPosition() string {
	return dto{TodoPosition: s.todoPos.get()}.ResolvedTodoPosition()
}
func (s *Store) CodeFontSizeValue() float32 {
	return dto{CodeFontSize: s.codeSize.get()}.CodeFontSizeValue()
}
func (s *Store) CodeLineHeightValue() float32 {
	return dto{CodeLineHeight: s.codeLH.get()}.CodeLineHeightValue()
}
func (s *Store) CodeLetterSpacingValue() float32 {
	return dto{CodeLetterSpacing: s.codeLS.get()}.CodeLetterSpacingValue()
}
func (s *Store) ResolvedStreamText() syntax.StreamTextConfig {
	return optOr(s.stream.get(streamEq), syntax.DefaultStreamTextConfig).Normalized()
}
func (s *Store) SetStreamText(cfg syntax.StreamTextConfig) {
	if s != nil {
		s.stream.set(optVal[syntax.StreamTextConfig]{set: true, val: cfg.Normalized()}, streamEq)
	}
}
func (s *Store) CodeAppearanceSnap(open bool) CodeAppearanceSnap {
	return s.codePrefs().CodeAppearanceSnap(open)
}
func (s *Store) ContrastValueFor(dark bool) float64 {
	if dark {
		return dto{DarkContrast: s.darkContrast.ptr()}.ContrastValueFor(true)
	}
	return dto{LightContrast: s.lightContrast.ptr()}.ContrastValueFor(false)
}
func (s *Store) ResolvedAccentColorFor(dark bool) style.Color {
	if col, ok := theme.ParseHex(s.pick(dark, &s.accL, &s.accD)); ok {
		return col
	}
	return AccentPresets[0].Color
}
func (s *Store) CustomBaseColors() theme.BaseColors {
	return dto{
		LightBackground: s.lightBg.get(), LightForeground: s.lightFg.get(),
		DarkBackground: s.darkBg.get(), DarkForeground: s.darkFg.get(),
	}.CustomBaseColors()
}
func (s *Store) InlineCodeSpec() codetheme.InlineSpec {
	return dto{
		MarkdownStyle: s.MarkdownStyle(), InlineCodeLightBg: s.icLBg.get(), InlineCodeLightFg: s.icLFg.get(),
		InlineCodeDarkBg: s.icDBg.get(), InlineCodeDarkFg: s.icDFg.get(),
	}.InlineCodeSpec()
}
func (s *Store) AppearanceColorsSnap() AppearanceColorsSnap {
	return AppearanceColorsSnap{s.AccentHexFor(false), s.AccentHexFor(true), s.LightBgHex(), s.DarkBgHex(), s.LightFgHex(), s.DarkFgHex()}
}
func (s *Store) AppearanceModeSnap() AppearanceModeSnap {
	return AppearanceModeSnap{s.ContrastValueFor(false), s.ContrastValueFor(true), s.UiFontStackFor(false), s.UiFontStackFor(true)}
}
func (s *Store) SetInteractionMotion(next InteractionMotionPref) {
	if s != nil {
		var p dto
		p.SetInteractionMotion(next)
		s.motion.set(optMapIn(p.InteractionMotion, InteractionMotionPref.Snapshot))
	}
}
func (s *Store) ReconcileMotionPluginOwner(owner string, view appearance.View) bool {
	if s == nil {
		return false
	}
	p := dto{InteractionMotion: optMapOut(s.motion.peek(), mToP)}
	if !p.ReconcileMotionPluginOwner(owner, view) {
		return false
	}
	s.motion.set(optMapIn(p.InteractionMotion, InteractionMotionPref.Snapshot))
	return true
}
func (s *Store) SetMarkdownStyle(next MarkdownStylePref) {
	if s != nil {
		var p dto
		p.SetMarkdownStyle(next)
		s.mdStyle.set(optMapIn(p.MarkdownStyle, MarkdownStylePref.Snapshot))
	}
}
func (s *Store) ResetMarkdownStyle() {
	if s != nil {
		s.mdStyle.set(optVal[MarkdownStyleSnapshot]{})
		s.icLBg.set("")
		s.icLFg.set("")
		s.icDBg.set("")
		s.icDFg.set("")
	}
}
func (s *Store) ReconcileMarkdownPluginOwner(owner string, view appearance.View) bool {
	if s == nil {
		return false
	}
	p := dto{MarkdownStyle: optMapOut(s.mdStyle.peek(), mdToP)}
	if !p.ReconcileMarkdownPluginOwner(owner, view) {
		return false
	}
	s.mdStyle.set(optMapIn(p.MarkdownStyle, MarkdownStylePref.Snapshot))
	return true
}

func (s *Store) pick(dark bool, l, d *cell[string]) string {
	if dark {
		return d.get()
	}
	return l.get()
}
func (s *Store) codePrefs() dto {
	return dto{
		MarkdownStyle: s.MarkdownStyle(), CodeFont: s.codeFont.get(), CodeFontSize: s.codeSize.get(),
		CodeLineHeight: s.codeLH.get(), CodeLetterSpacing: s.codeLS.get(), CodeLightTheme: s.codeL.get(), CodeDarkTheme: s.codeD.get(),
		InlineCodeLightBg: s.icLBg.get(), InlineCodeLightFg: s.icLFg.get(), InlineCodeDarkBg: s.icDBg.get(), InlineCodeDarkFg: s.icDFg.get(),
	}
}
func (s *Store) chatBgShow(onNew bool) bool {
	o := s.chatBg.get(bgEq)
	if !o.set {
		return true
	}
	if onNew {
		return !o.val.onNewChat.set || o.val.onNewChat.val
	}
	return !o.val.inChat.set || o.val.inChat.val
}
func defMotion() MotionSnapshot    { return DefaultInteractionMotion().Snapshot() }
func defMD() MarkdownStyleSnapshot { return DefaultMarkdownStyle().Snapshot() }
func hexOr(raw, def string) string {
	if norm, ok := theme.CanonicalHex(raw); ok {
		return norm
	}
	return def
}
func streamEq(a, b optVal[syntax.StreamTextConfig]) bool {
	return optEq(a, b, func(x, y syntax.StreamTextConfig) bool {
		return x.Effect == y.Effect && x.WaitIndicator == y.WaitIndicator && x.SoftEdge == y.SoftEdge &&
			x.Decode == y.Decode && x.PixelTrail == y.PixelTrail &&
			x.BlurIn.Duration == y.BlurIn.Duration && x.BlurIn.Unit == y.BlurIn.Unit && x.BlurIn.Speed == y.BlurIn.Speed &&
			f64Eq(x.BlurIn.Blur, y.BlurIn.Blur) && x.Rise.Duration == y.Rise.Duration &&
			x.Rise.Unit == y.Rise.Unit && x.Rise.Speed == y.Rise.Speed && f64Eq(x.Rise.Distance, y.Rise.Distance)
	})
}
func bgTo(b ChatBackgroundPrefs) chatBgVal {
	return chatBgVal{b.File, b.Fit, b.Effect, b.Strength, optFromPtr(b.OnNewChat), optFromPtr(b.InChat)}
}
func bgFrom(v chatBgVal) ChatBackgroundPrefs {
	return ChatBackgroundPrefs{v.file, v.fit, v.strength, v.effect, optPtr(v.onNewChat), optPtr(v.inChat)}
}
func bgEq(a, b optVal[chatBgVal]) bool {
	return optEq(a, b, func(x, y chatBgVal) bool {
		return x.file == y.file && x.fit == y.fit && f64Eq(x.strength, y.strength) &&
			x.effect == y.effect && x.onNewChat == y.onNewChat && x.inChat == y.inChat
	})
}
