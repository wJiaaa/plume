// status_mascots.go 渲染灵动岛共享 Header 左侧的单只/多只无边框紧凑 AI Mascot 视觉锚点，
// 以及展开卡片列表中每只子智能体的 22px 专属配色实时表情小精灵。
// 彻底移除灰白圆币外圈脏框，并为多只小精灵预留安全无穿模间距，杜绝公转光点遮挡邻近小精灵眼睛。
package status

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/mascot"
	"plume/internal/ui/tokens/theme"
)

const (
	pillMascotSize     float32 = 18
	pillMascotStep     float32 = 17 // 18px 画布配合 17px 步长：鹅卵石本体间保留安全呼吸缝，前只公转光点零穿模遮眼
	pillMascotFanStep  float32 = 2  // 悬停轻盈微展步长
	pillMascotStackMax         = 3
)

type pillMascotSlot struct {
	id        string
	colorName string
	variant   mascot.Variant
	state     mascot.State
}

// resolveMascotVariant 将 AgentItem.Variant 映射为四大 Arc Mascot 家族：
// 优先经 mascot.ParseVariant 直认规范家族名，否则经 display.MascotVariantForShape 兼容全部 16 种历史 shape 字符串，
// 为空时回退至 Avatar.Shape 对应的家族。
func resolveMascotVariant(rawVariant string, av display.Avatar) mascot.Variant {
	if trimmed := strings.TrimSpace(rawVariant); trimmed != "" {
		if v, ok := mascot.ParseVariant(trimmed); ok {
			return v
		}
		return display.MascotVariantForShape(display.AvatarShape(trimmed))
	}
	return display.MascotVariantForAvatar(av)
}

func selectPillMascots(items []AgentItem) []pillMascotSlot {
	if len(items) == 0 {
		return nil
	}
	out := make([]pillMascotSlot, 0, min(len(items), pillMascotStackMax))
	seenColor := make(map[string]bool, pillMascotStackMax)
	// 优先挑活跃态且配色不重复的前 3 只小精灵，确保多智能体并发色彩辨识度拉满。
	addPass := func(wantActive, dedupColor bool) {
		for _, it := range items {
			if len(out) >= pillMascotStackMax {
				return
			}
			isActive := it.State == StateWorking || it.State == StateNeedsInput || it.State == StatePaused
			if wantActive && !isActive {
				continue
			}
			exists := false
			for _, ex := range out {
				if ex.id == it.ID {
					exists = true
					break
				}
			}
			if exists {
				continue
			}
			col := string(it.Avatar.Color)
			if col == "" {
				col = "blue"
			}
			if dedupColor && seenColor[col] {
				continue
			}
			seenColor[col] = true
			out = append(out, pillMascotSlot{
				id:        it.ID,
				colorName: col,
				variant:   resolveMascotVariant(it.Variant, it.Avatar),
				state:     mascot.NormalizeState(it.MascotState),
			})
		}
	}
	addPass(true, true)
	addPass(true, false)
	addPass(false, true)
	addPass(false, false)
	return out
}

func pillMascotsSignature(slots []pillMascotSlot) string {
	if len(slots) == 0 {
		return ""
	}
	var sig string
	for i, sl := range slots {
		if i > 0 {
			sig += "|"
		}
		sig += sl.id + ":" + sl.colorName + ":" + string(sl.variant)
	}
	return sig
}

// pillMascotOpticalY 补偿各 Mascot 家族在 18px 紧凑画布内的固有本体重心偏置，
// 确保单只与多只小精灵在 2x Retina 胶囊中轴偏差均 ≤ 1px（≤ 0.5 DIP）。
func pillMascotOpticalY(v mascot.Variant) float32 {
	switch mascot.NormalizeVariant(v) {
	case mascot.VariantPebble:
		return -0.10
	case mascot.VariantGhost:
		return 0.15
	default:
		return 0
	}
}

// buildPillMascotCluster 在共享 Header 左侧渲染单只 18px 活体 AI Mascot，或多只（至多 3 只）无外圈紧凑排列 AI Mascot；
// 小精灵状态响应式跟随快照更新，无需销毁重建即可 420ms 无缝融合表情，零灰白圆币脏框且公转光点不穿模。
func buildPillMascotCluster(
	key string,
	pal ui.Reader[theme.Palette],
	snapMemo *ui.Memo[Snapshot],
	hostHover *ui.Signal[bool],
	paused bool,
) {
	scopedPal, hasScoped := theme.Scoped()
	sigMemo := ui.NewMemo(func() string {
		return pillMascotsSignature(selectPillMascots(snapMemo.Get().Items))
	})
	ui.DynamicOn(sigMemo.Get, func(sig string) {
		if sig == "" {
			return
		}
		render := func() {
			slots := selectPillMascots(ui.Untrack(snapMemo.Get).Items)
			renderOne := func(mKey string, sl pillMascotSlot) {
				el := mascot.View(func() mascot.State {
					for _, it := range snapMemo.Get().Items {
						if it.ID == sl.id {
							return mascot.NormalizeState(it.MascotState)
						}
					}
					return sl.state
				}, mascot.Options{
					Key:          mKey,
					Variant:      sl.variant,
					Size:         pillMascotSize,
					ColorName:    sl.colorName,
					Paused:       paused,
					DisableHover: true,
					HostHovered:  hostHover.Get,
				})
				if oy := pillMascotOpticalY(sl.variant); oy != 0 {
					el.Style(s.Y(oy))
				}
			}

			if len(slots) == 1 {
				sl := slots[0]
				ui.Box().Key(key+"-single").Style(
					s.Width(pillMascotSize), s.Height(pillMascotSize),
					s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
				).Children(func() {
					renderOne(key+"-m0-"+sl.id+"-"+string(sl.variant), sl)
				})
				return
			}

			// 多只纯净无边框队列：外槽负责水平排布与悬停轻展，内层小精灵独立承载光学垂直居中偏移，互不覆盖。
			reservedW := pillMascotSize + float32(len(slots)-1)*(pillMascotStep+pillMascotFanStep)
			spreadAnim := ui.Animate(&ui.Transition{
				Animation: ui.Animation{Duration: 180 * time.Millisecond, Ease: theme.EasePlumeOut},
				Pose:      true,
			})
			readReduced := theme.ReducedOf(pal)

			ui.Box().Key(key+"-stack").Style(
				s.Width(reservedW), s.Height(pillMascotSize),
				s.Align(s.Center), s.NoShrink(true),
			).Children(func() {
				for idx, slot := range slots {
					sl, i := slot, idx
					attrs := []s.Attr{
						s.Position(s.Absolute), s.Left(float32(i) * pillMascotStep), s.Top(0), s.Bottom(0),
						s.Width(pillMascotSize), s.Align(s.Center), s.Justify(s.Center),
						s.ZIndex(i + 1),
					}
					if i > 0 {
						dx := float32(i) * pillMascotFanStep
						attrs = append(attrs, s.When(hostHover, s.X(dx)))
						if hasScoped {
							if !ui.Untrack(readReduced) {
								attrs = append(attrs, spreadAnim)
							}
						} else {
							attrs = append(attrs, s.Dynamic(func() s.Attr {
								if readReduced() {
									return s.Attr{}
								}
								return spreadAnim
							}))
						}
					}
					ui.Box().Key(fmt.Sprintf("%s-c%d-%s", key, i, sl.id)).Style(attrs...).Children(func() {
						renderOne(fmt.Sprintf("%s-mc%d-%s-%s", key, i, sl.id, sl.variant), sl)
					})
				}
			})
		}
		if hasScoped {
			theme.With(scopedPal, render)
			return
		}
		render()
	})
}

func pillMascotClusterWidth(items []AgentItem) float32 {
	n := len(selectPillMascots(items))
	if n <= 0 {
		return 0
	}
	if n == 1 {
		return pillMascotSize
	}
	return pillMascotSize + float32(n-1)*(pillMascotStep+pillMascotFanStep)
}

// buildAvatarMascotRow 渲染展开列表中单只智能体 22px 高辨识无外圈活体 AI Mascot。
func buildAvatarMascotRow(
	key string,
	avatar display.Avatar,
	rawVariant string,
	stateFn func() mascot.State,
	hostHover *ui.Signal[bool],
	paused bool,
) ui.Element {
	colorName := string(avatar.Color)
	if colorName == "" {
		colorName = "blue"
	}
	return mascot.View(stateFn, mascot.Options{
		Key:          key,
		Variant:      resolveMascotVariant(rawVariant, avatar),
		Size:         22,
		ColorName:    colorName,
		Paused:       paused,
		DisableHover: true,
		HostHovered:  hostHover.Get,
	})
}
