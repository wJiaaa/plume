// status_mascots.go 渲染灵动岛胶囊左侧的单只/多只紧凑微叠 #002 AI Mascot 视觉锚点，
// 以及展开卡片列表中每只子智能体的 22px 专属配色实时表情小精灵。
package status

import (
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/mascot"
	"plume/internal/ui/tokens/theme"
)

const (
	pillMascotSize     float32 = 18
	pillMascotStackMax         = 3
)

type pillMascotSlot struct {
	id        string
	colorName string
	state     mascot.State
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
		sig += sl.id + ":" + sl.colorName
	}
	return sig
}

// buildPillMascotCluster 在胶囊左侧渲染单只 18px 活体 AI Mascot，或多只（至多 3 只）紧凑微叠彩色 AI Mascot；
// 小精灵状态响应式跟随快照更新，无需销毁重建即可 420ms 无缝融合表情。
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
			if len(slots) == 1 {
				sl := slots[0]
				mascot.View(func() mascot.State {
					for _, it := range snapMemo.Get().Items {
						if it.ID == sl.id {
							return mascot.NormalizeState(it.MascotState)
						}
					}
					return sl.state
				}, mascot.Options{
					Key:          key + "-m0-" + sl.id,
					Size:         pillMascotSize,
					ColorName:    sl.colorName,
					Paused:       paused,
					DisableHover: true,
					HostHovered:  hostHover.Get,
				})
				return
			}

			// 多只微叠：20px 圆币底盘 + 16px 活体小精灵，悬停时轻盈微扇开且预留固定宽度零标题抖动。
			const coinSize float32 = 20
			const faceSize float32 = 16
			const step float32 = 13
			const fanStep float32 = 2
			reservedW := coinSize + float32(len(slots)-1)*(step+fanStep)
			spreadAnim := ui.Animate(&ui.Transition{
				Animation: ui.Animation{Duration: 180 * time.Millisecond, Ease: theme.EasePlumeOut},
				Pose:      true,
			})

			ui.Box().Key(key+"-stack").Style(s.Width(reservedW), s.Height(coinSize), s.NoShrink(true)).Children(func() {
				for idx, slot := range slots {
					sl, i := slot, idx
					attrs := []s.Attr{
						s.Position(s.Absolute), s.Left(float32(i) * step), s.Top(0),
						s.Width(coinSize), s.Height(coinSize), s.Radius(coinSize * 0.5),
						s.Align(s.Center), s.Justify(s.Center),
						s.BorderWidth(1.5),
						theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
							coinBg := cur.Elevated
							if coinBg == cur.Float {
								coinBg = cur.CardHover
							}
							parts := []s.Attr{s.Background(coinBg), s.BorderColor(cur.Float)}
							if i > 0 && !cur.Reduced {
								parts = append(parts, spreadAnim)
							}
							return s.Of(parts...)
						}),
						s.ZIndex(i + 1),
					}
					if i > 0 {
						dx := float32(i) * fanStep
						attrs = append(attrs, s.When(hostHover, s.X(dx)))
					}
					ui.Box().Key(fmt.Sprintf("%s-c%d-%s", key, i, sl.id)).Style(attrs...).Children(func() {
						mascot.View(func() mascot.State {
							for _, it := range snapMemo.Get().Items {
								if it.ID == sl.id {
									return mascot.NormalizeState(it.MascotState)
								}
							}
							return sl.state
						}, mascot.Options{
							Key:          fmt.Sprintf("%s-mc%d-%s", key, i, sl.id),
							Size:         faceSize,
							ColorName:    sl.colorName,
							Paused:       paused,
							DisableHover: true,
							HostHovered:  hostHover.Get,
						})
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
	const coinSize float32 = 20
	const step float32 = 13
	const fanStep float32 = 2
	return coinSize + float32(n-1)*(step+fanStep)
}

// buildAvatarMascotRow 渲染展开列表中单只智能体 22px 高辨识活体 AI Mascot。
func buildAvatarMascotRow(
	key string,
	avatar display.Avatar,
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
		Size:         22,
		ColorName:    colorName,
		Paused:       paused,
		DisableHover: true,
		HostHovered:  hostHover.Get,
	})
}
