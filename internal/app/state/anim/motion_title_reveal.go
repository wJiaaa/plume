// motion_title_reveal.go 实现对齐 Claude 桌面版的会话标题变更动效：
// 200ms 整体模糊淡出（blur 6 DIP）后，按字素簇以 30ms 错峰逐字 90ms 从模糊聚焦清晰；
// 稳态交回调用方 Steady 渲染，零额外节点、零离屏模糊层、0fps 停钟。
package anim

import (
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/motion"
)

const (
	// TitleRevealOutDuration 是旧标题整体模糊淡出时长（对齐 Claude 桌面版 200ms）。
	TitleRevealOutDuration = 200 * time.Millisecond
	// TitleRevealCharDuration 是单个字素聚焦显影时长（对齐 Claude 桌面版 90ms）。
	TitleRevealCharDuration = 90 * time.Millisecond
	// TitleRevealCharStagger 是相邻字素的错峰延迟步长（对齐 Claude 桌面版 30ms）。
	TitleRevealCharStagger = 30 * time.Millisecond
	// TitleRevealMaxBlur 是高斯模糊峰值半径，单位 DIP（对齐 Claude 桌面版 blur(6px)）。
	TitleRevealMaxBlur = 6.0
	// titleRevealMaxUnits 限制单次逐字拆分的上限，防止极端超长标题拖长总时长或占用过多瞬态层。
	titleRevealMaxUnits = 48
)

var (
	titleRevealOutEase = ui.CubicBezier(0, 0, 0.58, 1)
	titleRevealInEase  = ui.CubicBezier(0.215, 0.61, 0.355, 1)
)

type titleRevealPhase uint8

const (
	titleRevealIdle titleRevealPhase = iota
	titleRevealOut
	titleRevealIn
)

type titleRevealInput struct {
	display string
	raw     string
}

type titleRevealViewKey struct {
	phase titleRevealPhase
	gen   uint64
}

// TitleRevealSpec 配置单行标题变更时的两段式模糊显影动效与稳态渲染器。
type TitleRevealSpec struct {
	Key string
	// Text 返回当前展示标题（含空标题回退文案），须在响应式作用域内读取信号。
	Text func() string
	// RawTitle 可选，返回真实标题原值（不含占位回退）；为空时退化为与 Text 同值。
	// 提供后可在语言热切导致空标题占位文案变化时跳过改名动画。
	RawTitle func() string
	// Reduced 可选，返回额外减弱动效开关；与全局 motion.Profile.IsInstant() 取并集。
	Reduced func() bool
	// FontSize 返回字号（DIP）；为空时默认 14。
	FontSize func() float32
	Weight   s.Weight
	// LineHeight 可选，默认 1.2。
	LineHeight float32
	Color      func() s.Color
	// FillWidth 为真时占满剩余宽度（s.Grow(1), s.MinWidth(0)），否则按内容收缩（s.Shrink(1), s.MinWidth(0)）。
	FillWidth bool
	// Steady 可选，稳态（未播放动画）时替代默认单行 ui.Text 的渲染器（如侧栏 PlumeScrollTextWithClear）。
	Steady func()
}

// TitleRevealText 渲染带 Claude 桌面版同款「模糊消融 → 逐字聚焦」变更动效的单行标题。
// 首帧挂载静止不播动画；减弱动态效果或全局「瞬切」生效时直接落定；播完立即回到 Steady 且 0fps 停钟。
func TitleRevealText(spec TitleRevealSpec) {
	c := ui.Current()
	fontSizeFn := spec.FontSize
	if fontSizeFn == nil {
		fontSizeFn = func() float32 { return 14 }
	}
	lineH := spec.LineHeight
	if lineH <= 0 {
		lineH = 1.2
	}
	widthAttrs := []s.Attr{s.Shrink(1), s.MinWidth(0)}
	if spec.FillWidth {
		widthAttrs = []s.Attr{s.Grow(1), s.MinWidth(0)}
	}

	inputMemo := ui.NewMemo(func() titleRevealInput {
		display := ""
		if spec.Text != nil {
			display = spec.Text()
		}
		raw := display
		if spec.RawTitle != nil {
			raw = spec.RawTitle()
		}
		return titleRevealInput{display: display, raw: raw}
	})
	motionReader := motion.Reader()
	reducedMemo := ui.NewMemo(func() bool {
		if spec.Reduced != nil && spec.Reduced() {
			return true
		}
		return motionReader.Get().IsInstant()
	})

	initInput := ui.Untrack(inputMemo.Get)
	phase := titleRevealIdle
	shownText := initInput.display
	exitingText := ""
	targetText := initInput.display
	lastRaw := initInput.raw
	var units []string
	var phaseStart time.Time
	var gen uint64

	phaseSig := ui.NewSignal(titleRevealIdle)
	genSig := ui.NewSignal(uint64(0))
	elapsedSig := ui.NewSignal(time.Duration(0))

	snapIdle := func(display string) {
		shownText = display
		targetText = display
		exitingText = ""
		units = nil
		phase = titleRevealIdle
		elapsedSig.Set(0)
		phaseSig.Set(titleRevealIdle)
	}

	// 因为 ui.OnFrame 注册时会自动启动帧循环，首帧稳态需立即 Stop 保持 0fps 零唤醒，仅在标题真正变化时再 Start。
	loop := ui.OnFrame(func(f ui.Frame) bool {
		if phase == titleRevealIdle {
			return false
		}
		if reducedMemo.Peek() {
			snapIdle(targetText)
			return false
		}
		elapsed := max(f.Now.Sub(phaseStart), 0)
		switch phase {
		case titleRevealOut:
			if elapsed >= TitleRevealOutDuration {
				nextUnits := splitTitleRevealUnits(targetText)
				if len(nextUnits) == 0 {
					snapIdle(targetText)
					return false
				}
				shownText = targetText
				exitingText = ""
				units = nextUnits
				phase = titleRevealIn
				phaseStart = f.Now
				gen++
				elapsedSig.Set(0)
				genSig.Set(gen)
				phaseSig.Set(titleRevealIn)
				return true
			}
			elapsedSig.Set(elapsed)
			return true
		case titleRevealIn:
			totalIn := titleRevealInTotalDuration(len(units))
			if elapsed >= totalIn {
				snapIdle(targetText)
				return false
			}
			elapsedSig.Set(elapsed)
			return true
		default:
			return false
		}
	})
	loop.Stop()

	firstInput := true
	ui.Watch(inputMemo.Get, func(next, _ titleRevealInput) {
		if firstInput {
			firstInput = false
			return
		}
		if next.display == targetText {
			return
		}
		bothEmptyRaw := next.raw == "" && lastRaw == ""
		lastRaw = next.raw
		if bothEmptyRaw {
			// 语言切换改变空标题占位文案时不触发改名动画，稳态直接跟随新文案。
			targetText = next.display
			if phase == titleRevealIdle {
				shownText = next.display
			}
			return
		}
		if reducedMemo.Peek() || next.display == "" {
			loop.Stop()
			snapIdle(next.display)
			return
		}
		switch phase {
		case titleRevealIdle:
			if next.display == shownText {
				targetText = next.display
				return
			}
			exitingText = shownText
			targetText = next.display
			if exitingText == "" {
				nextUnits := splitTitleRevealUnits(targetText)
				if len(nextUnits) == 0 {
					snapIdle(targetText)
					return
				}
				shownText = targetText
				units = nextUnits
				phase = titleRevealIn
				phaseStart = c.Now()
				gen++
				elapsedSig.Set(0)
				genSig.Set(gen)
				phaseSig.Set(titleRevealIn)
				loop.Start()
				return
			}
			phase = titleRevealOut
			phaseStart = c.Now()
			gen++
			elapsedSig.Set(0)
			genSig.Set(gen)
			phaseSig.Set(titleRevealOut)
			loop.Start()
		case titleRevealOut:
			targetText = next.display
			if targetText == exitingText {
				loop.Stop()
				snapIdle(targetText)
			}
		case titleRevealIn:
			exitingText = shownText
			targetText = next.display
			phase = titleRevealOut
			phaseStart = c.Now()
			gen++
			elapsedSig.Set(0)
			genSig.Set(gen)
			phaseSig.Set(titleRevealOut)
			loop.Start()
		}
	})

	firstRed := true
	ui.Watch(reducedMemo.Get, func(reduced, _ bool) {
		if firstRed {
			firstRed = false
			return
		}
		if reduced && phase != titleRevealIdle {
			loop.Stop()
			snapIdle(targetText)
		}
	})

	ui.DynamicOn(func() titleRevealViewKey {
		return titleRevealViewKey{phase: phaseSig.Get(), gen: genSig.Get()}
	}, func(vk titleRevealViewKey) {
		switch vk.phase {
		case titleRevealOut:
			outText := exitingText
			outAttrs := []s.Attr{
				s.FontSize(fontSizeFn), s.FontWeight(spec.Weight), s.LineHeight(lineH),
				s.SingleLine(true),
				ui.LiveOpacity(func() float32 {
					return titleRevealOutOpacity(elapsedSig.Get())
				}),
			}
			if spec.Color != nil {
				outAttrs = append(outAttrs, s.TextColor(spec.Color))
			}
			outAttrs = append(outAttrs, widthAttrs...)
			ui.Text(outText).Key(spec.Key + "-out").Style(outAttrs...).Blur(func() float64 {
				return titleRevealOutBlur(elapsedSig.Get())
			})
		case titleRevealIn:
			curUnits := append([]string(nil), units...)
			inAttrs := []s.Attr{
				s.FontSize(fontSizeFn), s.FontWeight(spec.Weight), s.LineHeight(lineH),
				s.SingleLine(true),
			}
			if spec.Color != nil {
				inAttrs = append(inAttrs, s.TextColor(spec.Color))
			}
			inAttrs = append(inAttrs, widthAttrs...)
			ui.RichText(func() {
				for i, unit := range curUnits {
					delay := time.Duration(i) * TitleRevealCharStagger
					u := unit
					ui.Text(u).Style(
						s.Opacity(func() float32 {
							return titleRevealCharOpacity(elapsedSig.Get(), delay)
						}),
					).Blur(func() float64 {
						return titleRevealCharBlur(elapsedSig.Get(), delay)
					})
				}
			}).Key(spec.Key + "-in").Style(inAttrs...)
		default:
			if spec.Steady != nil {
				spec.Steady()
				return
			}
			steadyAttrs := []s.Attr{
				s.FontSize(fontSizeFn), s.FontWeight(spec.Weight), s.LineHeight(lineH),
				s.SingleLine(true),
			}
			if spec.Color != nil {
				steadyAttrs = append(steadyAttrs, s.TextColor(spec.Color))
			}
			steadyAttrs = append(steadyAttrs, widthAttrs...)
			ui.Text(spec.Text).Key(spec.Key + "-steady").Style(steadyAttrs...)
		}
	})
}

func titleRevealInTotalDuration(unitCount int) time.Duration {
	if unitCount <= 0 {
		return 0
	}
	return time.Duration(unitCount-1)*TitleRevealCharStagger + TitleRevealCharDuration
}

func clamp01(v float32) float32 {
	return min(float32(1), max(float32(0), v))
}

func titleRevealOutProgress(elapsed time.Duration) float32 {
	if elapsed <= 0 {
		return 0
	}
	if elapsed >= TitleRevealOutDuration {
		return 1
	}
	raw := float32(elapsed) / float32(TitleRevealOutDuration)
	return clamp01(titleRevealOutEase(raw))
}

func titleRevealOutOpacity(elapsed time.Duration) float32 {
	return 1 - titleRevealOutProgress(elapsed)
}

func titleRevealOutBlur(elapsed time.Duration) float64 {
	p := titleRevealOutProgress(elapsed)
	if p <= 0.001 || p >= 0.999 {
		return 0
	}
	return TitleRevealMaxBlur * float64(p)
}

func titleRevealCharProgress(elapsed, delay time.Duration) float32 {
	if elapsed <= delay {
		return 0
	}
	dt := elapsed - delay
	if dt >= TitleRevealCharDuration {
		return 1
	}
	raw := float32(dt) / float32(TitleRevealCharDuration)
	return clamp01(titleRevealInEase(raw))
}

func titleRevealCharOpacity(elapsed, delay time.Duration) float32 {
	return titleRevealCharProgress(elapsed, delay)
}

func titleRevealCharBlur(elapsed, delay time.Duration) float64 {
	p := titleRevealCharProgress(elapsed, delay)
	// 尚未开始显影（全透明）或已完全清晰时归零模糊，仅波峰处 3–4 个字申请瞬态模糊层。
	if p <= 0.001 || p >= 0.999 {
		return 0
	}
	return TitleRevealMaxBlur * float64(1-p)
}

// splitTitleRevealUnits 按扩展字素簇拆分标题；遇到需连写塑形的 RTL 或复杂脚本时按词块合并，避免打断连字。
func splitTitleRevealUnits(text string) []string {
	if text == "" {
		return nil
	}
	clusters := splitGraphemeClusters(text)
	if hasComplexShapingScript(text) {
		clusters = groupClustersByWord(clusters)
	}
	if len(clusters) > titleRevealMaxUnits {
		tail := strings.Join(clusters[titleRevealMaxUnits-1:], "")
		clusters = append(clusters[:titleRevealMaxUnits-1], tail)
	}
	return clusters
}

func splitGraphemeClusters(text string) []string {
	runes := []rune(text)
	if len(runes) == 0 {
		return nil
	}
	out := make([]string, 0, len(runes))
	for i := 0; i < len(runes); {
		start := i
		r := runes[i]
		i++
		// 区域指示符（国旗 Emoji）成对归并为一个字素簇。
		if isRegionalIndicator(r) && i < len(runes) && isRegionalIndicator(runes[i]) {
			i++
		}
		for i < len(runes) {
			next := runes[i]
			if next == '\u200D' {
				i++
				if i < len(runes) {
					i++
				}
				continue
			}
			if isClusterExtender(next) {
				i++
				continue
			}
			break
		}
		out = append(out, string(runes[start:i]))
	}
	return out
}

func isRegionalIndicator(r rune) bool {
	return r >= 0x1F1E6 && r <= 0x1F1FF
}

func isClusterExtender(r rune) bool {
	if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Mc, r) {
		return true
	}
	if r >= 0xFE00 && r <= 0xFE0F {
		return true
	}
	if r >= 0x1F3FB && r <= 0x1F3FF {
		return true
	}
	return r == 0x20E3 || r == 0x200C
}

func hasComplexShapingScript(text string) bool {
	for _, r := range text {
		if r < utf8.RuneSelf {
			continue
		}
		if unicode.In(r,
			unicode.Arabic,
			unicode.Hebrew,
			unicode.Syriac,
			unicode.Thaana,
			unicode.Devanagari,
			unicode.Bengali,
			unicode.Gurmukhi,
			unicode.Gujarati,
			unicode.Oriya,
			unicode.Tamil,
			unicode.Telugu,
			unicode.Kannada,
			unicode.Malayalam,
			unicode.Sinhala,
			unicode.Thai,
			unicode.Lao,
			unicode.Myanmar,
			unicode.Khmer,
		) {
			return true
		}
	}
	return false
}

func groupClustersByWord(clusters []string) []string {
	out := make([]string, 0, len(clusters))
	for _, cl := range clusters {
		isSpace := strings.TrimSpace(cl) == ""
		if len(out) > 0 && (strings.TrimSpace(out[len(out)-1]) == "") == isSpace {
			out[len(out)-1] += cl
			continue
		}
		out = append(out, cl)
	}
	return out
}
