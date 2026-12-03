// theme.go 是 internal/app 对 internal/ui/theme 与 internal/ui/icons 的轻量适配层，
// 保持业务层字段与图标变量兼容的同时，将色板、Oklab 插值、安全过渡与线性图标全部收口到独立 UI 基础包。
package app

import (
	"runtime"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/icons"
	"plume/internal/ui/theme"
)

// drawFrostedSurface 委托给 internal/ui/theme 的统一毛玻璃着色器实现。
func drawFrostedSurface(painter *ui.Painter, r ui.Rect, blur float32, tint, fallback ui.Color, radius float32) {
	theme.DrawFrostedSurface(painter, r, blur, tint, fallback, radius)
}

// drawFrostedSurfaceOpacity 以固定模糊半径配合整层不透明度绘制毛玻璃遮罩。
func drawFrostedSurfaceOpacity(painter *ui.Painter, r ui.Rect, blur float32, tint, fallback ui.Color, radius, opacity float32) {
	theme.DrawFrostedSurfaceOpacity(painter, r, blur, tint, fallback, radius, opacity)
}

// shortcutLabel 按平台生成快捷键文案：macOS 用 ⌘，Windows/Linux 用 Ctrl+。
func shortcutLabel(key string) string {
	if runtime.GOOS == "darwin" {
		return "⌘" + key
	}
	return "Ctrl+" + key
}

// ctrlShortcutLabel 按平台生成 Control 快捷键文案：macOS 用 ⌃，Windows/Linux 用 Ctrl+。
func ctrlShortcutLabel(key string) string {
	if runtime.GOOS == "darwin" {
		return "⌃" + key
	}
	return "Ctrl+" + key
}

// 窗口壳层几何参数。
const (
	railWidth           float32 = 48
	sidebarDefaultWidth float32 = 248
	sidebarMinWidth     float32 = 240
	sidebarMaxWidth     float32 = 420
	panelDefaultWidth   float32 = 420
	panelMinWidth       float32 = 300
	panelToggleRoom     float32 = 42
	contentMinWidth     float32 = 420
	compactWindowWidth  float32 = 760
	mainToolbarHeight   float32 = 40
	nativeHeaderHeight  float32 = 32
	cardInset           float32 = theme.CardInset
	contentMaxWidth     float32 = 864
	contentWideMaxWidth float32 = 1120
	welcomeMaxWidth     float32 = 672
)

// palette 是根包对 internal/ui/theme.Palette 的轻量视图，全部色板与过渡门面均收口于 internal/ui/theme。
type palette struct {
	core           theme.Palette
	dark           bool
	darkMix        float32
	animating      bool
	windowBg       ui.Color
	windowTint     ui.Color
	shell          ui.Color
	sidebar        ui.Color
	sidebarSurface ui.Color
	card           ui.Color
	cardHover      ui.Color
	elevated       ui.Color
	input          ui.Color
	float          ui.Color
	line           ui.Color
	lineSoft       ui.Color
	lineFloat      ui.Color
	ink            ui.Color
	inkMuted       ui.Color
	inkFaint       ui.Color
	accent         ui.Color
	accentDim      ui.Color
	onAccent       ui.Color
	violet         ui.Color
	ok             ui.Color
	warning        ui.Color
	danger         ui.Color
	bubbleUserBg   ui.Color
	composerTray   ui.Color
	codeBg         ui.Color
	codeFg         ui.Color
	inlineCodeBg   ui.Color
	inlineCodeFg   ui.Color
	backdropFrom   ui.Color
	backdropTo     ui.Color
	backdropAlpha  float32
	hasSkin        bool

	rXS     float32
	rSM     float32
	rBtn    float32
	rCard   float32
	rDialog float32
}

const (
	cornerRadius               = theme.CornerRadius
	themeTransitionDuration    = theme.DarkDuration
	themeAccentDuration        = theme.AccentDuration
	themeContrastDuration      = theme.ContrastDuration
	themeTransitionSnapEpsilon = theme.SnapEpsilon
)

func wrapPalette(tp theme.Palette) palette {
	return palette{
		core:           tp,
		dark:           tp.Dark,
		darkMix:        tp.DarkMix,
		animating:      tp.Animating,
		windowBg:       tp.WindowBg,
		windowTint:     tp.WindowTint,
		shell:          tp.Shell,
		sidebar:        tp.Sidebar,
		sidebarSurface: tp.SidebarSurface,
		card:           tp.Card,
		cardHover:      tp.CardHover,
		elevated:       tp.Elevated,
		input:          tp.Input,
		float:          tp.Float,
		line:           tp.Line,
		lineSoft:       tp.LineSoft,
		lineFloat:      tp.LineFloat,
		ink:            tp.Ink,
		inkMuted:       tp.InkMuted,
		inkFaint:       tp.InkFaint,
		accent:         tp.Accent,
		accentDim:      tp.AccentDim,
		onAccent:       tp.OnAccent,
		violet:         tp.Violet,
		ok:             tp.Ok,
		warning:        tp.Warning,
		danger:         tp.Danger,
		bubbleUserBg:   tp.BubbleUserBg,
		composerTray:   tp.ComposerTray,
		codeBg:         tp.CodeBg,
		codeFg:         tp.CodeFg,
		inlineCodeBg:   tp.InlineCodeBg,
		inlineCodeFg:   tp.InlineCodeFg,
		backdropFrom:   tp.BackdropFrom,
		backdropTo:     tp.BackdropTo,
		backdropAlpha:  tp.BackdropAlpha,
		hasSkin:        tp.HasSkin,
		rXS:            tp.RXS,
		rSM:            tp.RSM,
		rBtn:           tp.RBtn,
		rCard:          tp.RCard,
		rDialog:        tp.RDialog,
	}
}

func plumePalette(dark bool, accent ui.Color, contrast float64) palette {
	return wrapPalette(theme.Compute(dark, accent, contrast))
}

func plumePaletteWithColors(dark bool, accent ui.Color, contrast float64, base theme.BaseColors) palette {
	return wrapPalette(theme.ComputeWithColors(dark, accent, contrast, base))
}

func lerpFloat32(a, b, t float32) float32 { return theme.Lerp(a, b, t) }
func quantizedDarkMix(d float32) float32  { return theme.QuantizedDarkMix(d) }
func mixPalette(light, dark palette, t float32) palette {
	return wrapPalette(theme.Mix(light.core, dark.core, t))
}
func animatedPlumePalette(c *ui.Context, targetDark bool, targetAccent ui.Color, targetContrast float64, reduced bool) palette {
	return wrapPalette(theme.Resolve(c, targetDark, targetAccent, targetContrast, reduced))
}

func animatedPlumePaletteWithSkin(c *ui.Context, targetDark bool, targetAccent ui.Color, targetContrast float64, skin *theme.SkinOverride, reduced bool) palette {
	return wrapPalette(theme.ResolveWithSkin(c, targetDark, targetAccent, targetContrast, skin, reduced))
}

func animatedPlumePaletteWithSkinAndColors(c *ui.Context, targetDark bool, targetAccent ui.Color, targetContrast float64, base theme.BaseColors, skin *theme.SkinOverride, reduced bool) palette {
	return wrapPalette(theme.ResolveWithSkinAndColors(c, targetDark, targetAccent, targetContrast, base, skin, reduced))
}

func (p palette) windowOuterColor(vibrancy bool) ui.Color { return p.core.WindowOuterColor(vibrancy) }

// hover、hoverWith、motion、cacheLayer、animateColor 统一委托给 internal/ui/theme 过渡安全门面。
func (p palette) hover(el ui.Element) ui.Element { return p.core.Hover(el) }
func (p palette) hoverWith(el ui.Element, tr ui.ElementTransition) ui.Element {
	return p.core.HoverWith(el, tr)
}
func (p palette) motion(el ui.Element, tr ui.ElementTransition) ui.Element {
	return p.core.Motion(el, tr)
}
func (p palette) cacheLayer(el ui.Element) ui.Element { return p.core.CacheLayer(el) }
func (p palette) cacheLayerIf(el ui.Element, active bool) ui.Element {
	return p.core.CacheLayerIf(el, active)
}
func (p palette) animateColor(el ui.Element, key any, target ui.Color, anim ui.Animation) ui.Color {
	return p.core.AnimateColor(el, key, target, anim)
}

// 根包图标兼容别名，底层统一指向 internal/ui/icons。
var (
	iconArrowLeft           = icons.ArrowLeft
	iconArrowRight          = icons.ArrowRight
	iconMessageSquare       = icons.MessageSquare
	iconMessagesSquare      = icons.MessagesSquare
	iconSquarePen           = icons.SquarePen
	iconChevron             = icons.Chevron
	iconSettings            = icons.Settings
	iconSend                = icons.Send
	iconStop                = icons.Stop
	iconCopy                = icons.Copy
	iconCheck               = icons.Check
	iconArrowDown           = icons.ArrowDown
	iconClose               = icons.Close
	iconPalette             = icons.Palette
	iconSun                 = icons.Sun
	iconMoon                = icons.Moon
	iconLayers              = icons.Layers
	iconInfo                = icons.Info
	iconSearch              = icons.Search
	iconChevronDown         = icons.ChevronDown
	iconStarFilled          = icons.StarFilled
	iconStar                = icons.Star
	iconGrid2x2             = icons.Grid2x2
	iconBox                 = icons.Box
	iconSquareTerminal      = icons.SquareTerminal
	iconPlus                = icons.Plus
	iconTelescope           = icons.Telescope
	iconHammer              = icons.Hammer
	iconRefreshCw           = icons.RefreshCw
	iconBug                 = icons.Bug
	iconPin                 = icons.Pin
	iconPinOff              = icons.PinOff
	iconArchive             = icons.Archive
	iconArchiveRestore      = icons.ArchiveRestore
	iconMoreHorizontal      = icons.MoreHorizontal
	iconPencil              = icons.Pencil
	iconMail                = icons.Mail
	iconMailOpen            = icons.MailOpen
	iconTrash2              = icons.Trash2
	iconTriangleAlert       = icons.TriangleAlert
	iconPlay                = icons.Play
	iconPause               = icons.Pause
	iconVolume2             = icons.Volume2
	iconVolumeX             = icons.VolumeX
	iconRepeat              = icons.Repeat
	iconMusic               = icons.Music
	iconFilm                = icons.Film
	iconGitFork             = icons.GitFork
	iconRotateCcw           = icons.RotateCcw
	iconPaperclip           = icons.Paperclip
	iconSparkles            = icons.Sparkles
	iconBell                = icons.Bell
	iconDownload            = icons.Download
	iconDatabase            = icons.Database
	iconSliders             = icons.Sliders
	iconSettings2           = icons.Settings2
	iconHardDrive           = icons.HardDrive
	iconListFilter          = icons.ListFilter
	iconMonitor             = icons.Monitor
	iconQuote               = icons.Quote
	iconChevronUp           = icons.ChevronUp
	iconArrowUpRight        = icons.ArrowUpRight
	iconFolderOpen          = icons.FolderOpen
	iconFileText            = icons.FileText
	iconImage               = icons.Image
	iconZap                 = icons.Zap
	iconUndo                = icons.Undo
	iconCheckSquare         = icons.CheckSquare
	iconSquare              = icons.Square
	iconListOrdered         = icons.ListOrdered
	iconFolder              = icons.Folder
	iconFolderPlus          = icons.FolderPlus
	iconFile                = icons.File
	iconFileCode            = icons.FileCode
	iconGitBranch           = icons.GitBranch
	iconGitCommit           = icons.GitCommit
	iconGitCommitVertical   = icons.GitCommitVertical
	iconColumns             = icons.Columns
	iconWrapText            = icons.WrapText
	iconShield              = icons.Shield
	iconShieldCheck         = icons.ShieldCheck
	iconShieldAlert         = icons.ShieldAlert
	iconLock                = icons.Lock
	iconWrench              = icons.Wrench
	iconExternalLink        = icons.ExternalLink
	iconCornerUpRight       = icons.CornerUpRight
	iconMinus               = icons.Minus
	iconEye                 = icons.Eye
	iconCode                = icons.Code
	iconCheckCircle         = icons.CheckCircle
	iconXCircle             = icons.XCircle
	iconFolderInput         = icons.FolderInput
	iconBrain               = icons.Brain
	iconCircleHelp          = icons.CircleHelp
	iconFilePlus            = icons.FilePlus
	iconFolderTree          = icons.FolderTree
	iconTerminal            = icons.Terminal
	iconHand                = icons.Hand
	iconCircleAlert         = icons.CircleAlert
	iconFolderLock          = icons.FolderLock
	iconGripVertical        = icons.GripVertical
	iconCornerDownLeft      = icons.CornerDownLeft
	iconClipboardPen        = icons.ClipboardPen
	iconClipboardPaste      = icons.ClipboardPaste
	iconPaintbrush          = icons.Paintbrush
	iconGlobe               = icons.Globe
	iconChevronLeft         = icons.ChevronLeft
	iconCompass             = icons.Compass
	iconMoveHorizontal      = icons.MoveHorizontal
	iconZoomIn              = icons.ZoomIn
	iconZoomOut             = icons.ZoomOut
	iconMaximize2           = icons.Maximize2
	iconMinimize2           = icons.Minimize2
	iconCircleStop          = icons.CircleStop
	iconFileJson            = icons.FileJson
	iconFileSearch          = icons.FileSearch
	iconFolderGit2          = icons.FolderGit2
	iconSplit               = icons.Split
	iconArrowDownToLine     = icons.ArrowDownToLine
	iconArrowUpFromLine     = icons.ArrowUpFromLine
	iconArrowRightLeft      = icons.ArrowRightLeft
	iconChevronsUpDown      = icons.ChevronsUpDown
	iconChevronsDownUp      = icons.ChevronsDownUp
	iconGitBranchPlus       = icons.GitBranchPlus
	iconGitCompare          = icons.GitCompare
	iconGitPullRequestArrow = icons.GitPullRequestArrow
	iconRows3               = icons.Rows3
	iconList                = icons.List
	iconChevronBold         = icons.ChevronBold
	iconClock               = icons.Clock
	iconCalendarPlus        = icons.CalendarPlus
	iconFileDown            = icons.FileDown
	iconEraser              = icons.Eraser
)
