// store_appearance.go 提供 prefs.Store 全部 36 项外观、字号、代码主题、动效、排版、流式与背景偏好的读写及派生访问器。
package prefs

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/core/appearance"
	"plume/internal/core/appearance/background"
	"plume/internal/ui/engines/markdown/syntax"
	"plume/internal/ui/tokens/codetheme"
	"plume/internal/ui/tokens/theme"
)

const (
	defaultInlineCodeLightBg = codetheme.DefaultInlineLightBg
	defaultInlineCodeLightFg = codetheme.DefaultInlineLightFg
	defaultInlineCodeDarkBg  = codetheme.DefaultInlineDarkBg
	defaultInlineCodeDarkFg  = codetheme.DefaultInlineDarkFg
)

var (
	motionSnapshotToPref   = MotionSnapshot.ToPref
	markdownSnapshotToPref = MarkdownStyleSnapshot.ToPref
	defaultAccentHex       = theme.ColorToHex(AccentPresets[0].Color)
)

func (s *Store) loadAppearance(p Preferences) {
	s.theme.set(p.Theme)
	s.lightAccentColor.set(p.LightAccentColor)
	s.darkAccentColor.set(p.DarkAccentColor)
	s.lightBackground.set(p.LightBackground)
	s.lightForeground.set(p.LightForeground)
	s.darkBackground.set(p.DarkBackground)
	s.darkForeground.set(p.DarkForeground)
	s.lightUIFont.set(p.LightUIFont)
	s.darkUIFont.set(p.DarkUIFont)
	s.codeFont.set(p.CodeFont)
	s.lightContrast.setPtr(p.LightContrast)
	s.darkContrast.setPtr(p.DarkContrast)
	s.usePointerCursor.setPtr(p.UsePointerCursor)
	s.homePixelFox.setPtr(p.HomePixelFox)
	s.fontSize.set(p.FontSize)
	s.wideChat.set(p.WideChat)
	s.todoPosition.set(p.TodoPosition)
	s.diffMarkers.set(p.DiffMarkers)
	s.codeLightTheme.set(p.CodeLightTheme)
	s.codeDarkTheme.set(p.CodeDarkTheme)
	s.codeFontSize.set(p.CodeFontSize)
	s.codeLineHeight.set(p.CodeLineHeight)
	s.codeLetterSpacing.set(p.CodeLetterSpacing)
	s.inlineCodeLightBg.set(p.InlineCodeLightBg)
	s.inlineCodeLightFg.set(p.InlineCodeLightFg)
	s.inlineCodeDarkBg.set(p.InlineCodeDarkBg)
	s.inlineCodeDarkFg.set(p.InlineCodeDarkFg)
	s.runningIndicator.set(p.RunningIndicator)
	s.reduceMotion.set(p.ReduceMotion)
	s.interactionMotion.set(optMapIn(p.InteractionMotion, InteractionMotionPref.Snapshot))
	s.markdownStyle.set(optMapIn(p.MarkdownStyle, MarkdownStylePref.Snapshot))
	s.streamText.set(optFromPtr(p.StreamText), streamTextEqual)
	s.vibrancy.setPtr(p.Vibrancy)
	s.fontSmoothing.setPtr(p.FontSmoothing)
	s.grain.set(p.Grain)
	s.chatBackground.set(optMapIn(p.ChatBackground, chatBackgroundToVal), chatBackgroundEqual)
}

func (s *Store) snapshotAppearance(p *Preferences) {
	p.Theme = s.theme.peek()
	p.Grain = s.grain.peek()
	p.LightAccentColor = s.lightAccentColor.peek()
	p.DarkAccentColor = s.darkAccentColor.peek()
	p.LightBackground = s.lightBackground.peek()
	p.LightForeground = s.lightForeground.peek()
	p.DarkBackground = s.darkBackground.peek()
	p.DarkForeground = s.darkForeground.peek()
	p.LightUIFont = s.lightUIFont.peek()
	p.DarkUIFont = s.darkUIFont.peek()
	p.CodeFont = s.codeFont.peek()
	p.LightContrast = s.lightContrast.peekPtr()
	p.DarkContrast = s.darkContrast.peekPtr()
	p.UsePointerCursor = s.usePointerCursor.peekPtr()
	p.HomePixelFox = s.homePixelFox.peekPtr()
	p.FontSize = s.fontSize.peek()
	p.WideChat = s.wideChat.peek()
	p.TodoPosition = s.todoPosition.peek()
	p.DiffMarkers = s.diffMarkers.peek()
	p.CodeLightTheme = s.codeLightTheme.peek()
	p.CodeDarkTheme = s.codeDarkTheme.peek()
	p.CodeFontSize = s.codeFontSize.peek()
	p.CodeLineHeight = s.codeLineHeight.peek()
	p.CodeLetterSpacing = s.codeLetterSpacing.peek()
	p.InlineCodeLightBg = s.inlineCodeLightBg.peek()
	p.InlineCodeLightFg = s.inlineCodeLightFg.peek()
	p.InlineCodeDarkBg = s.inlineCodeDarkBg.peek()
	p.InlineCodeDarkFg = s.inlineCodeDarkFg.peek()
	p.RunningIndicator = s.runningIndicator.peek()
	p.ReduceMotion = s.reduceMotion.peek()
	p.InteractionMotion = optMapOut(s.interactionMotion.peek(), motionSnapshotToPref)
	p.MarkdownStyle = optMapOut(s.markdownStyle.peek(), markdownSnapshotToPref)
	p.StreamText = optPtr(s.streamText.peek())
	p.Vibrancy = s.vibrancy.peekPtr()
	p.FontSmoothing = s.fontSmoothing.peekPtr()
	p.ChatBackground = optMapOut(s.chatBackground.peek(), chatBackgroundFromVal)
}

// 原始外观偏好字段响应式读写器（全指针接收者，零值惰性可用）。

func (s *Store) Theme() string                  { return s.theme.get() }
func (s *Store) SetTheme(v string)              { s.theme.set(v) }
func (s *Store) LightAccentColor() string       { return s.lightAccentColor.get() }
func (s *Store) SetLightAccentColor(v string)   { s.lightAccentColor.set(v) }
func (s *Store) DarkAccentColor() string        { return s.darkAccentColor.get() }
func (s *Store) SetDarkAccentColor(v string)    { s.darkAccentColor.set(v) }
func (s *Store) LightBackground() string        { return s.lightBackground.get() }
func (s *Store) SetLightBackground(v string)    { s.lightBackground.set(v) }
func (s *Store) LightForeground() string        { return s.lightForeground.get() }
func (s *Store) SetLightForeground(v string)    { s.lightForeground.set(v) }
func (s *Store) DarkBackground() string         { return s.darkBackground.get() }
func (s *Store) SetDarkBackground(v string)     { s.darkBackground.set(v) }
func (s *Store) DarkForeground() string         { return s.darkForeground.get() }
func (s *Store) SetDarkForeground(v string)     { s.darkForeground.set(v) }
func (s *Store) LightUIFont() string            { return s.lightUIFont.get() }
func (s *Store) SetLightUIFont(v string)        { s.lightUIFont.set(v) }
func (s *Store) DarkUIFont() string             { return s.darkUIFont.get() }
func (s *Store) SetDarkUIFont(v string)         { s.darkUIFont.set(v) }
func (s *Store) CodeFont() string               { return s.codeFont.get() }
func (s *Store) SetCodeFont(v string)           { s.codeFont.set(v) }
func (s *Store) LightContrast() *float64        { return s.lightContrast.ptr() }
func (s *Store) SetLightContrast(v *float64)    { s.lightContrast.setPtr(v) }
func (s *Store) DarkContrast() *float64         { return s.darkContrast.ptr() }
func (s *Store) SetDarkContrast(v *float64)     { s.darkContrast.setPtr(v) }
func (s *Store) UsePointerCursor() *bool        { return s.usePointerCursor.ptr() }
func (s *Store) SetUsePointerCursor(v *bool)    { s.usePointerCursor.setPtr(v) }
func (s *Store) HomePixelFox() *bool            { return s.homePixelFox.ptr() }
func (s *Store) SetHomePixelFox(v *bool)        { s.homePixelFox.setPtr(v) }
func (s *Store) FontSize() int                  { return s.fontSize.get() }
func (s *Store) SetFontSize(v int)              { s.fontSize.set(v) }
func (s *Store) WideChat() bool                 { return s.wideChat.get() }
func (s *Store) SetWideChat(v bool)             { s.wideChat.set(v) }
func (s *Store) TodoPosition() string           { return s.todoPosition.get() }
func (s *Store) SetTodoPosition(v string)       { s.todoPosition.set(v) }
func (s *Store) DiffMarkers() string            { return s.diffMarkers.get() }
func (s *Store) SetDiffMarkers(v string)        { s.diffMarkers.set(v) }
func (s *Store) CodeLightTheme() string         { return s.codeLightTheme.get() }
func (s *Store) SetCodeLightTheme(v string)     { s.codeLightTheme.set(v) }
func (s *Store) CodeDarkTheme() string          { return s.codeDarkTheme.get() }
func (s *Store) SetCodeDarkTheme(v string)      { s.codeDarkTheme.set(v) }
func (s *Store) CodeFontSize() int              { return s.codeFontSize.get() }
func (s *Store) SetCodeFontSize(v int)          { s.codeFontSize.set(v) }
func (s *Store) CodeLineHeight() float32        { return s.codeLineHeight.get() }
func (s *Store) SetCodeLineHeight(v float32)    { s.codeLineHeight.set(v) }
func (s *Store) CodeLetterSpacing() float32     { return s.codeLetterSpacing.get() }
func (s *Store) SetCodeLetterSpacing(v float32) { s.codeLetterSpacing.set(v) }
func (s *Store) InlineCodeLightBg() string      { return s.inlineCodeLightBg.get() }
func (s *Store) SetInlineCodeLightBg(v string)  { s.inlineCodeLightBg.set(v) }
func (s *Store) InlineCodeLightFg() string      { return s.inlineCodeLightFg.get() }
func (s *Store) SetInlineCodeLightFg(v string)  { s.inlineCodeLightFg.set(v) }
func (s *Store) InlineCodeDarkBg() string       { return s.inlineCodeDarkBg.get() }
func (s *Store) SetInlineCodeDarkBg(v string)   { s.inlineCodeDarkBg.set(v) }
func (s *Store) InlineCodeDarkFg() string       { return s.inlineCodeDarkFg.get() }
func (s *Store) SetInlineCodeDarkFg(v string)   { s.inlineCodeDarkFg.set(v) }
func (s *Store) RunningIndicator() string       { return s.runningIndicator.get() }
func (s *Store) SetRunningIndicator(v string)   { s.runningIndicator.set(v) }
func (s *Store) ReduceMotion() string           { return s.reduceMotion.get() }
func (s *Store) SetReduceMotion(v string)       { s.reduceMotion.set(v) }
func (s *Store) Vibrancy() *bool                { return s.vibrancy.ptr() }
func (s *Store) SetVibrancy(v *bool)            { s.vibrancy.setPtr(v) }
func (s *Store) FontSmoothing() *bool           { return s.fontSmoothing.ptr() }
func (s *Store) SetFontSmoothing(v *bool)       { s.fontSmoothing.setPtr(v) }
func (s *Store) Grain() string                  { return s.grain.get() }
func (s *Store) SetGrain(v string)              { s.grain.set(v) }
func (s *Store) InteractionMotion() *InteractionMotionPref {
	return optMapOut(s.interactionMotion.get(), motionSnapshotToPref)
}
func (s *Store) MarkdownStyle() *MarkdownStylePref {
	return optMapOut(s.markdownStyle.get(), markdownSnapshotToPref)
}
func (s *Store) StreamText() *syntax.StreamTextConfig {
	return optPtr(s.streamText.get(streamTextEqual))
}
func (s *Store) ChatBackground() *ChatBackgroundPrefs {
	return optMapOut(s.chatBackground.get(chatBackgroundEqual), chatBackgroundFromVal)
}
func (s *Store) SetChatBackground(v *ChatBackgroundPrefs) {
	s.chatBackground.set(optMapIn(v, chatBackgroundToVal), chatBackgroundEqual)
}

// SetGlobalChatBackground 按规范化后的核心背景图配置写入全局聊天背景偏好（bg 为 nil 或文件名非法时清空）。
func (s *Store) SetGlobalChatBackground(bg *background.GlobalConfig) {
	if s == nil {
		return
	}
	if bg == nil || !background.IsValidFileName(bg.File) {
		s.SetChatBackground(nil)
		return
	}
	onNew := bg.OnNewChat
	inChat := bg.InChat
	s.SetChatBackground(&ChatBackgroundPrefs{
		File:      bg.File,
		Fit:       string(background.NormalizeFit(bg.Fit)),
		Strength:  background.NormalizeStrength(bg.Strength),
		Effect:    string(background.NormalizeEffect(bg.Effect)),
		OnNewChat: &onNew,
		InChat:    &inChat,
	})
}

// 兼容 Preferences 全部既有外观派生读方法与规范化写方法（仅订阅各方法实际依赖的细粒度信号）。

func (s *Store) VibrancyEnabled() bool         { return s.vibrancy.or(true) }
func (s *Store) FontSmoothingEnabled() bool    { return s.fontSmoothing.or(false) }
func (s *Store) UsePointerCursorEnabled() bool { return s.usePointerCursor.or(false) }
func (s *Store) HomePixelFoxEnabled() bool     { return s.homePixelFox.or(true) }
func (s *Store) TodoInTranscript() bool        { return s.ResolvedTodoPosition() == TodoPositionTranscript }
func (s *Store) FontSizeValue() float32 {
	return Preferences{FontSize: s.fontSize.get()}.FontSizeValue()
}
func (s *Store) CodeFontRaw() string { return SanitizeFontStack(s.codeFont.get()) }
func (s *Store) GrainEnabled() bool  { return Preferences{Grain: s.grain.get()}.GrainEnabled() }
func (s *Store) LightBgHex() string  { return hexOr(s.lightBackground.get(), DefaultLightBgHex) }
func (s *Store) LightFgHex() string  { return hexOr(s.lightForeground.get(), DefaultLightFgHex) }
func (s *Store) DarkBgHex() string   { return hexOr(s.darkBackground.get(), DefaultDarkBgHex) }
func (s *Store) DarkFgHex() string   { return hexOr(s.darkForeground.get(), DefaultDarkFgHex) }
func (s *Store) ResolvedInlineCodeLightBg() string {
	return hexOr(s.inlineCodeLightBg.get(), defaultInlineCodeLightBg)
}
func (s *Store) ResolvedInlineCodeLightFg() string {
	return hexOr(s.inlineCodeLightFg.get(), defaultInlineCodeLightFg)
}
func (s *Store) ResolvedInlineCodeDarkBg() string {
	return hexOr(s.inlineCodeDarkBg.get(), defaultInlineCodeDarkBg)
}
func (s *Store) ResolvedInlineCodeDarkFg() string {
	return hexOr(s.inlineCodeDarkFg.get(), defaultInlineCodeDarkFg)
}
func (s *Store) CodeStyle() CodeStyle              { return s.codePrefs().CodeStyle() }
func (s *Store) ResetInteractionMotion()           { s.interactionMotion.set(optVal[MotionSnapshot]{}) }
func (s *Store) ChatBackgroundShowOnNewChat() bool { return s.chatBackgroundShow(true) }
func (s *Store) ChatBackgroundShowInChat() bool    { return s.chatBackgroundShow(false) }
func (s *Store) ReduceMotionMode() string {
	return Preferences{ReduceMotion: s.reduceMotion.get()}.ReduceMotionMode()
}
func (s *Store) DiffMarkersMode() string {
	return Preferences{DiffMarkers: s.diffMarkers.get()}.DiffMarkersMode()
}
func (s *Store) DiffIndicators() editor.DiffIndicators {
	return Preferences{DiffMarkers: s.diffMarkers.get()}.DiffIndicators()
}
func (s *Store) CodeLightThemeID() string {
	return Preferences{CodeLightTheme: s.codeLightTheme.get()}.CodeLightThemeID()
}
func (s *Store) CodeDarkThemeID() string {
	return Preferences{CodeDarkTheme: s.codeDarkTheme.get()}.CodeDarkThemeID()
}
func (s *Store) AccentHexFor(dark bool) string {
	return hexOr(s.pickByThemeMode(dark, &s.lightAccentColor, &s.darkAccentColor), defaultAccentHex)
}
func (s *Store) UiFontStackFor(dark bool) string {
	return SanitizeFontStack(s.pickByThemeMode(dark, &s.lightUIFont, &s.darkUIFont))
}

// ResolvedUIFontStackFor 返回指定明暗模式下已净化并补齐中文字体回退的界面字体栈（未配置时返回空串）。
func (s *Store) ResolvedUIFontStackFor(dark bool) string {
	if s == nil {
		return ""
	}
	if raw := s.UiFontStackFor(dark); raw != "" {
		return WithHanFallback(raw)
	}
	return ""
}
func (s *Store) MotionSnapshot() MotionSnapshot {
	return optOr(s.interactionMotion.get(), defaultMotionSnapshot)
}
func (s *Store) ResolvedInteractionMotion() InteractionMotionPref {
	return s.MotionSnapshot().ToPref()
}
func (s *Store) MarkdownStyleSnapshot() MarkdownStyleSnapshot {
	return optOr(s.markdownStyle.get(), defaultMarkdownSnapshot)
}
func (s *Store) ResolvedMarkdownStyle() MarkdownStylePref {
	return s.MarkdownStyleSnapshot().ToPref()
}
func (s *Store) RunningIndicatorStyle() string {
	return Preferences{RunningIndicator: s.runningIndicator.get()}.RunningIndicatorStyle()
}
func (s *Store) ResolvedTodoPosition() string {
	return Preferences{TodoPosition: s.todoPosition.get()}.ResolvedTodoPosition()
}
func (s *Store) CodeFontSizeValue() float32 {
	return Preferences{CodeFontSize: s.codeFontSize.get()}.CodeFontSizeValue()
}
func (s *Store) CodeLineHeightValue() float32 {
	return Preferences{CodeLineHeight: s.codeLineHeight.get()}.CodeLineHeightValue()
}
func (s *Store) CodeLetterSpacingValue() float32 {
	return Preferences{CodeLetterSpacing: s.codeLetterSpacing.get()}.CodeLetterSpacingValue()
}
func (s *Store) ResolvedStreamText() syntax.StreamTextConfig {
	return optOr(s.streamText.get(streamTextEqual), syntax.DefaultStreamTextConfig).Normalized()
}
func (s *Store) SetStreamText(cfg syntax.StreamTextConfig) {
	if s != nil {
		s.streamText.set(optVal[syntax.StreamTextConfig]{set: true, val: cfg.Normalized()}, streamTextEqual)
	}
}
func (s *Store) CodeAppearanceSnap(open bool) CodeAppearanceSnap {
	return s.codePrefs().CodeAppearanceSnap(open)
}
func (s *Store) ContrastValueFor(dark bool) float64 {
	if dark {
		return Preferences{DarkContrast: s.darkContrast.ptr()}.ContrastValueFor(true)
	}
	return Preferences{LightContrast: s.lightContrast.ptr()}.ContrastValueFor(false)
}
func (s *Store) ResolvedAccentColorFor(dark bool) style.Color {
	if col, ok := theme.ParseHex(s.pickByThemeMode(dark, &s.lightAccentColor, &s.darkAccentColor)); ok {
		return col
	}
	return AccentPresets[0].Color
}
func (s *Store) CustomBaseColors() theme.BaseColors {
	return Preferences{
		LightBackground: s.lightBackground.get(),
		LightForeground: s.lightForeground.get(),
		DarkBackground:  s.darkBackground.get(),
		DarkForeground:  s.darkForeground.get(),
	}.CustomBaseColors()
}
func (s *Store) InlineCodeSpec() codetheme.InlineSpec {
	return Preferences{
		MarkdownStyle:     s.MarkdownStyle(),
		InlineCodeLightBg: s.inlineCodeLightBg.get(),
		InlineCodeLightFg: s.inlineCodeLightFg.get(),
		InlineCodeDarkBg:  s.inlineCodeDarkBg.get(),
		InlineCodeDarkFg:  s.inlineCodeDarkFg.get(),
	}.InlineCodeSpec()
}
func (s *Store) AppearanceColorsSnap() AppearanceColorsSnap {
	return AppearanceColorsSnap{
		LightAccent: s.AccentHexFor(false),
		DarkAccent:  s.AccentHexFor(true),
		LightBg:     s.LightBgHex(),
		DarkBg:      s.DarkBgHex(),
		LightFg:     s.LightFgHex(),
		DarkFg:      s.DarkFgHex(),
	}
}
func (s *Store) AppearanceModeSnap() AppearanceModeSnap {
	return AppearanceModeSnap{
		LightContrast: s.ContrastValueFor(false),
		DarkContrast:  s.ContrastValueFor(true),
		LightUIFont:   s.UiFontStackFor(false),
		DarkUIFont:    s.UiFontStackFor(true),
	}
}
func (s *Store) SetInteractionMotion(next InteractionMotionPref) {
	if s != nil {
		var p Preferences
		p.SetInteractionMotion(next)
		s.interactionMotion.set(optMapIn(p.InteractionMotion, InteractionMotionPref.Snapshot))
	}
}
func (s *Store) ReconcileMotionPluginOwner(owner string, view appearance.View) bool {
	if s == nil {
		return false
	}
	p := Preferences{InteractionMotion: optMapOut(s.interactionMotion.peek(), motionSnapshotToPref)}
	if !p.ReconcileMotionPluginOwner(owner, view) {
		return false
	}
	s.interactionMotion.set(optMapIn(p.InteractionMotion, InteractionMotionPref.Snapshot))
	return true
}
func (s *Store) SetMarkdownStyle(next MarkdownStylePref) {
	if s != nil {
		var p Preferences
		p.SetMarkdownStyle(next)
		s.markdownStyle.set(optMapIn(p.MarkdownStyle, MarkdownStylePref.Snapshot))
	}
}
func (s *Store) ResetMarkdownStyle() {
	if s != nil {
		s.markdownStyle.set(optVal[MarkdownStyleSnapshot]{})
		s.inlineCodeLightBg.set("")
		s.inlineCodeLightFg.set("")
		s.inlineCodeDarkBg.set("")
		s.inlineCodeDarkFg.set("")
	}
}
func (s *Store) ReconcileMarkdownPluginOwner(owner string, view appearance.View) bool {
	if s == nil {
		return false
	}
	p := Preferences{MarkdownStyle: optMapOut(s.markdownStyle.peek(), markdownSnapshotToPref)}
	if !p.ReconcileMarkdownPluginOwner(owner, view) {
		return false
	}
	s.markdownStyle.set(optMapIn(p.MarkdownStyle, MarkdownStylePref.Snapshot))
	return true
}

func (s *Store) pickByThemeMode(dark bool, lightCell, darkCell *cell[string]) string {
	if dark {
		return darkCell.get()
	}
	return lightCell.get()
}
func (s *Store) codePrefs() Preferences {
	return Preferences{
		MarkdownStyle:     s.MarkdownStyle(),
		CodeFont:          s.codeFont.get(),
		CodeFontSize:      s.codeFontSize.get(),
		CodeLineHeight:    s.codeLineHeight.get(),
		CodeLetterSpacing: s.codeLetterSpacing.get(),
		CodeLightTheme:    s.codeLightTheme.get(),
		CodeDarkTheme:     s.codeDarkTheme.get(),
		InlineCodeLightBg: s.inlineCodeLightBg.get(),
		InlineCodeLightFg: s.inlineCodeLightFg.get(),
		InlineCodeDarkBg:  s.inlineCodeDarkBg.get(),
		InlineCodeDarkFg:  s.inlineCodeDarkFg.get(),
	}
}
func (s *Store) chatBackgroundShow(onNew bool) bool {
	o := s.chatBackground.get(chatBackgroundEqual)
	if !o.set {
		return true
	}
	if onNew {
		return !o.val.onNewChat.set || o.val.onNewChat.val
	}
	return !o.val.inChat.set || o.val.inChat.val
}
func defaultMotionSnapshot() MotionSnapshot          { return DefaultInteractionMotion().Snapshot() }
func defaultMarkdownSnapshot() MarkdownStyleSnapshot { return DefaultMarkdownStyle().Snapshot() }
func hexOr(raw, def string) string {
	if norm, ok := theme.CanonicalHex(raw); ok {
		return norm
	}
	return def
}
func streamTextEqual(a, b optVal[syntax.StreamTextConfig]) bool {
	return optEq(a, b, func(x, y syntax.StreamTextConfig) bool {
		return x.Effect == y.Effect && x.WaitIndicator == y.WaitIndicator && x.SoftEdge == y.SoftEdge &&
			x.Decode == y.Decode && x.PixelTrail == y.PixelTrail &&
			x.BlurIn.Duration == y.BlurIn.Duration && x.BlurIn.Unit == y.BlurIn.Unit && x.BlurIn.Speed == y.BlurIn.Speed &&
			float64Equal(x.BlurIn.Blur, y.BlurIn.Blur) && x.Rise.Duration == y.Rise.Duration &&
			x.Rise.Unit == y.Rise.Unit && x.Rise.Speed == y.Rise.Speed && float64Equal(x.Rise.Distance, y.Rise.Distance)
	})
}
func chatBackgroundToVal(b ChatBackgroundPrefs) chatBackgroundVal {
	return chatBackgroundVal{
		file:      b.File,
		fit:       b.Fit,
		effect:    b.Effect,
		strength:  b.Strength,
		onNewChat: optFromPtr(b.OnNewChat),
		inChat:    optFromPtr(b.InChat),
	}
}
func chatBackgroundFromVal(v chatBackgroundVal) ChatBackgroundPrefs {
	return ChatBackgroundPrefs{
		File:      v.file,
		Fit:       v.fit,
		Strength:  v.strength,
		Effect:    v.effect,
		OnNewChat: optPtr(v.onNewChat),
		InChat:    optPtr(v.inChat),
	}
}
func chatBackgroundEqual(a, b optVal[chatBackgroundVal]) bool {
	return optEq(a, b, func(x, y chatBackgroundVal) bool {
		return x.file == y.file && x.fit == y.fit && float64Equal(x.strength, y.strength) &&
			x.effect == y.effect && x.onNewChat == y.onNewChat && x.inChat == y.inChat
	})
}
