// cards_speak.go 定义单词卡片可选外置发音回调契约与精致克制的播放按钮渲染（复用 Lucide Volume2 声波微动效）。
package quiz

import (
	"hash/fnv"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/theme"
)

// SpeakKind 区分单词卡内点播朗读的条目类型（单词词头或例句）。
type SpeakKind string

const (
	// SpeakWord 表示朗读卡片正/背面的核心单词或词条。
	SpeakWord SpeakKind = "word"
	// SpeakExample 表示朗读卡片背面的例句。
	SpeakExample SpeakKind = "example"

	speakButtonSize = float32(28)
	speakIconSize   = float32(15)
)

// DeckSpeech 承载由上层按纯契约注入的外置朗读能力；为 nil 或 Enabled 返回 false 时，卡片保持纯净不显示任何播放按钮。
type DeckSpeech struct {
	// Enabled 响应式报告当前是否存在已启用且具备朗读能力的外部插件。
	Enabled func() bool
	// ActiveID 响应式返回当前正在播放的条目唯一标识；空串表示未在播放。
	ActiveID func() string
	// Toggle 触发指定条目的朗读或停止（同一条目再次点击由提供方停止，其他条目无缝切换）。
	Toggle func(itemID, text string, kind SpeakKind)
	// StopPrefix 在切换卡片、重开或卸载时按本卡片组前缀停止残留播放，绝不误停无关朗读。
	StopPrefix func(prefix string)
}

// SpeechPrefixFor 为单组单词卡构造紧凑且跨会话/跨块唯一的 ASCII 条目 ID 前缀（形如 "fc:a1b2c3d4:"）。
func SpeechPrefixFor(scopeKey string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(scopeKey))
	hex := strconv.FormatUint(uint64(h.Sum32()), 16)
	for len(hex) < 8 {
		hex = "0" + hex
	}
	return "fc:" + hex + ":"
}

func (v *deckView) speechPrefix() string {
	if p := strings.TrimSpace(v.spec.SpeechPrefix); p != "" {
		if !strings.HasSuffix(p, ":") {
			p += ":"
		}
		return p
	}
	return SpeechPrefixFor(v.spec.Key)
}

func (v *deckView) speechItemID(cardIdx int, kind SpeakKind) string {
	suffix := "w"
	if kind == SpeakExample {
		suffix = "e"
	}
	return v.speechPrefix() + strconv.Itoa(cardIdx) + ":" + suffix
}

func (v *deckView) speechEnabled() bool {
	return v.spec.Speech != nil && v.spec.Speech.Enabled != nil && v.spec.Speech.Enabled()
}

func (v *deckView) stopDeckSpeech() {
	sp := v.spec.Speech
	if sp == nil || sp.StopPrefix == nil {
		return
	}
	prefix := v.speechPrefix()
	if sp.ActiveID != nil {
		active := ui.Untrack(sp.ActiveID)
		if !strings.HasPrefix(active, prefix) {
			return
		}
	}
	sp.StopPrefix(prefix)
}

// speakButton 渲染卡片内克制的圆形朗读按钮；idx < 0（如飞走过渡卡）或待朗读文本为空时不渲染。
// 按钮与底层翻卡热区处于分层兄弟结构，点击仅触发朗读/停止，绝不误触发翻卡。
func (v *deckView) speakButton(idx int, text string, kind SpeakKind, keySuffix string) {
	trimmed := strings.TrimSpace(text)
	if idx < 0 || trimmed == "" || v.spec.Speech == nil {
		return
	}
	itemID := v.speechItemID(idx, kind)
	sp := v.spec.Speech
	showFn := func() bool { return sp.Enabled != nil && sp.Enabled() }
	ui.Show(showFn, func() {
		playing := ui.NewMemo(func() bool {
			return sp.ActiveID != nil && sp.ActiveID() == itemID
		})
		idleTip := v.spec.Labels.SpeakWord
		if kind == SpeakExample {
			idleTip = v.spec.Labels.SpeakExample
		}
		tipFn := func() string {
			if playing.Get() {
				return v.spec.Labels.StopSpeak
			}
			return idleTip
		}
		btnKey := v.spec.Key + "-" + strconv.Itoa(idx) + keySuffix
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:          btnKey,
			Label:        tipFn,
			Tooltip:      tipFn,
			Tone:         primitive.ToneSubtle,
			CustomRadius: speakButtonSize / 2,
			Width:        speakButtonSize,
			Height:       speakButtonSize,
			Align:        s.Center,
			Justify:      s.Center,
			ShrinkZero:   true,
			PressScale:   theme.PressScaleDown,
			Active:       playing.Get,
			Disabled:     v.locked,
			SurfaceStyle: []s.Attr{
				s.Dynamic(func() s.Attr {
					cur := v.pal.Get()
					if v.locked() {
						return s.TextColor(cur.Icon.Alpha(theme.IconDisabledAlpha))
					}
					if playing.Get() {
						accent := readable(cur, cur.Accent)
						return s.Of(
							s.Background(cur.AccentDim),
							s.BorderWidth(1),
							s.BorderColor(cur.Accent.Alpha(theme.Lerp(0.24, 0.36, cur.DarkMix))),
							s.TextColor(accent),
							s.Hover(
								s.Background(cur.Accent.Alpha(theme.Lerp(0.18, 0.26, cur.DarkMix))),
								s.TextColor(accent),
							),
						)
					}
					return s.Of(
						s.Background(s.Transparent),
						s.BorderWidth(1),
						s.BorderColor(s.Transparent),
						s.TextColor(cur.Icon),
						s.Hover(
							s.Background(cur.Ink.Alpha(theme.Lerp(0.06, 0.11, cur.DarkMix))),
							s.TextColor(cur.Ink),
						),
					)
				}),
			},
			OnClick: func() {
				if sp.Toggle != nil {
					sp.Toggle(itemID, trimmed, kind)
				}
			},
			Children: func(primitive.InteractiveState) {
				action.AnimatedVolumeIcon(btnKey+"-vol", speakIconSize, s.Color{}, playing.Get)
			},
		})
	})
}
