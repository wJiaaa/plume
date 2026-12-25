// bots_group_smooth_relay_test.go 验证群聊接力三项细节的真实壳逐帧表现：
// 1. 底边渐隐底色与页面 Shell 一致且不盖住开口前后的头像像素（浅/深色）；
// 2. 同一拍档连续回复两条时的合并、续条状态行与无掉帧切换（含 same.csv 与原尺寸帧条）；
// 3. 三人群两人在等时折叠行按画面保持、轮到第二位时原地缩减与平滑长高（含 pile.csv 与原尺寸帧条）。
package shell

import (
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/shell/appearancehost"
	"plume/internal/app/state"
	"plume/internal/core/agent"
)

func absInt8Diff(a, b uint32) int {
	d := int(a>>8) - int(b>>8)
	if d < 0 {
		return -d
	}
	return d
}

func maxPixelDiff(a, b *image.RGBA, rect image.Rectangle) int {
	maxD := 0
	cl := rect.Intersect(a.Bounds()).Intersect(b.Bounds())
	for y := cl.Min.Y; y < cl.Max.Y; y++ {
		for x := cl.Min.X; x < cl.Max.X; x++ {
			r1, g1, b1, _ := a.At(x, y).RGBA()
			r2, g2, b2, _ := b.At(x, y).RGBA()
			d := max(absInt8Diff(r1, r2), max(absInt8Diff(g1, g2), absInt8Diff(b1, b2)))
			if d > maxD {
				maxD = d
			}
		}
	}
	return maxD
}

func buildShortRelayScript(prefix, topic string, nLines int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s：%s\n\n", prefix, topic)
	for i := range nLines {
		fmt.Fprintf(&b, "- [%s-%02d] 这是第 %02d 条简短测试内容用于逐帧验证\n", prefix, i+1, i+1)
	}
	return b.String()
}

func TestBotsGroupSmoothFadeColorAndAvatarUnchangedLight(t *testing.T) {
	checkBotsGroupFadeColorAndAvatar(t, "light", false)
}

func TestBotsGroupSmoothFadeColorAndAvatarUnchangedDark(t *testing.T) {
	checkBotsGroupFadeColorAndAvatar(t, "dark", true)
}

// checkBotsGroupFadeColorAndAvatar 验证放字途中空白列整列等于页面底色（Shell），
// 且后一位开口前后头像下半截像素保持不变（浅色与深色各测一次）。
func checkBotsGroupFadeColorAndAvatar(t *testing.T, name string, dark bool) {
	t.Helper()
	scripts, prefixes := buildRelayScripts()
	shotDir := strings.TrimSpace(os.Getenv("PLUME_SMOOTH_SHOT_DIR"))
	for _, tc := range []struct {
		name string
		dark bool
	}{{name: name, dark: dark}} {
		t.Run(tc.name, func(t *testing.T) {
			h, m, call, gid, _, _, waitUI := openScriptedBotsGroup(t, "底色头像测试群")
			h.tester.Resize(1080, 760)
			src := mygo.ThemeLight
			if tc.dark {
				src = mygo.ThemeDark
			}
			appearancehost.SetThemeSource(&h.app.App, &h.app.appearanceHost, src)
			h.tester.SetDark(tc.dark)
			h.notifyAll()
			h.settle()

			const (
				bgUser   = "@小狐 先开个头。"
				bgReply  = "好的，记录如下：\n\n1. 装备\n2. 集合\n3. 补给\n4. 备选\n5. 安全下撤"
				turnUser = "@小狐 @小猫 按四段接力补全"
			)
			sendScriptedTurn(t, h, m, call, gid, bgUser, bgReply, waitUI, "安全下撤")
			baseBgRect, ok := h.tester.Find(bgUser)
			if !ok {
				t.Fatal("找不到锚点用户消息")
			}
			baseBgY := float64(baseBgRect.Y)

			rm := newPacedRelayModel(scripts[:2])
			h.app.NewProviderModel = func(state.ComposerModel) agent.Model { return rm }
			call("bots.group.send", map[string]any{"id": gid, "text": turnUser}, nil)
			waitUI("第一段启动", func() bool { return rm.currentIdx() >= 1 })

			checkedFadeCol := false
			var baseAvatar *image.RGBA
			var avatarRect image.Rectangle
			var baseCatScreenY float64
			avatarChecks := 0
			var edgeFrames []*image.RGBA
			var edgeNums []int
			edgeCropY := 300
			prevSeg0Running := true

			for frame := 0; frame < 420; frame++ {
				select {
				case rm.gate <- 7:
				default:
				}
				drainUpdatesBrief(h, 8*time.Millisecond)
				h.tester.Frame()

				scrollY := 0.0
				if bgRect, ok := h.tester.Find(bgUser); ok {
					scrollY = baseBgY - float64(bgRect.Y)
				}
				_, lines, contentY, present, _, status := inspectGroupSegments(h.tester, m, prefixes, scrollY)
				img := cloneSmoothRGBA(h.tester.Image())

				// 放字途中取空白列（x=900）核验整列像素均等于页面底色 Shell。
				if present[1] && strings.Contains(status[1], m.BotsWaitingToReply()) && lines[0] >= 12 && lines[0] <= 24 {
					if !checkedFadeCol {
						checkedFadeCol = true
						bgR, bgG, bgB, _ := img.At(980, 220).RGBA()
						y0 := max(110, int(math.Round(contentY[0]-scrollY)))
						y1 := min(img.Bounds().Max.Y-80, int(math.Round(contentY[1]-scrollY))-4)
						worst, worstY := 0, y0
						for y := y0; y <= y1; y++ {
							r, g, b, _ := img.At(900, y).RGBA()
							d := max(absInt8Diff(r, bgR), max(absInt8Diff(g, bgG), absInt8Diff(b, bgB)))
							if d > worst {
								worst, worstY = d, y
							}
						}
						if worst > 1 {
							t.Errorf("底边渐隐空白列出现色差（非 Shell 底色）：mode=%s worst=%d at y=%d (bg=%d,%d,%d)",
								tc.name, worst, worstY, bgR>>8, bgG>>8, bgB>>8)
						}
					}
					if shotDir != "" && len(edgeFrames) < 3 {
						if len(edgeFrames) == 0 {
							edgeCropY = max(0, min(760-220, int(math.Round(contentY[1]-scrollY))-120))
						}
						edgeFrames = append(edgeFrames, img)
						edgeNums = append(edgeNums, frame)
					}
				}

				// 记录小猫「等着接话」时头像下半截区域（名字左缘左侧 38px 宽 28px，名字顶比头像顶低约 4px）。
				curSeg0Running := strings.Contains(status[0], m.BotsJobRunning())
				if present[1] && strings.Contains(status[1], m.BotsWaitingToReply()) && lines[0] >= 30 {
					for _, acc := range h.tester.AccessAll() {
						if acc.Bounds.X > 260 && acc.Name == "小猫" && math.Abs(float64(acc.Bounds.Y)-(contentY[1]-scrollY)) <= 8 {
							ax := int(math.Round(float64(acc.Bounds.X))) - 38
							ay := int(math.Round(float64(acc.Bounds.Y)))
							avatarRect = image.Rect(ax+6, ay+10, ax+22, ay+18)
							baseCatScreenY = float64(acc.Bounds.Y)
							baseAvatar = img
							break
						}
					}
				} else if baseAvatar != nil && !curSeg0Running && prevSeg0Running && avatarChecks == 0 {
					avatarChecks = 4
				}
				if avatarChecks > 0 && baseAvatar != nil && present[1] {
					var curAy float64
					for _, acc := range h.tester.AccessAll() {
						if acc.Bounds.X > 260 && acc.Name == "小猫" && math.Abs(float64(acc.Bounds.Y)-(contentY[1]-scrollY)) <= 8 {
							curAy = float64(acc.Bounds.Y)
							break
						}
					}
					if curAy > 0 {
						// 允许亚像素取整（±1px），重点抓头像下半截被渐隐蒙住造成的整片变淡。
						bestWorst := math.MaxInt
						var bestOff int
						for _, tryOff := range []int{int(math.Round(curAy-baseCatScreenY)) - 1, int(math.Round(curAy - baseCatScreenY)), int(math.Round(curAy-baseCatScreenY)) + 1} {
							w := 0
							for y := avatarRect.Min.Y; y < avatarRect.Max.Y; y++ {
								for x := avatarRect.Min.X; x < avatarRect.Max.X; x++ {
									r1, g1, b1, _ := baseAvatar.At(x, y).RGBA()
									r2, g2, b2, _ := img.At(x, y+tryOff).RGBA()
									d := max(absInt8Diff(r1, r2), max(absInt8Diff(g1, g2), absInt8Diff(b1, b2)))
									if d > w {
										w = d
									}
								}
							}
							if w < bestWorst {
								bestWorst, bestOff = w, tryOff
							}
						}
						if bestWorst > 2 {
							br, bg, bb, _ := baseAvatar.At(avatarRect.Min.X+8, avatarRect.Min.Y+4).RGBA()
							cr, cg, cb, _ := img.At(avatarRect.Min.X+8, avatarRect.Min.Y+4+bestOff).RGBA()
							t.Errorf("小猫开口帧 #%d 头像下半截像素变化：mode=%s worst=%d (rect=%v bestOff=%d base=%d,%d,%d cur=%d,%d,%d)",
								frame, tc.name, bestWorst, avatarRect, bestOff, br>>8, bg>>8, bb>>8, cr>>8, cg>>8, cb>>8)
							avatarChecks = 0
						} else {
							avatarChecks--
						}
					}
				}
				prevSeg0Running = curSeg0Running
				if checkedFadeCol && !prevSeg0Running && avatarChecks == 0 && (shotDir == "" || len(edgeFrames) >= 3) && lines[1] >= 10 {
					break
				}
			}
			close(rm.gate)
			if !checkedFadeCol {
				t.Fatal("未采样到放字途中空白列")
			}
			if shotDir != "" && len(edgeFrames) > 0 {
				saveCropStripVertical(t, filepath.Join(shotDir, "edge-"+tc.name+".png"), edgeFrames, edgeNums, 260, edgeCropY, 620, 220, tc.dark)
			}
		})
	}
}

// TestBotsGroupSmoothSameAuthorConsecutive 覆盖场景 2a：同一拍档（小狐）连回两条并成一段，
// 核验只保留一个头像/名字、无排队独立行消失掉高、续条无正文期间有淡色状态行、字数不倒退且无双出字。
func TestBotsGroupSmoothSameAuthorConsecutive(t *testing.T) {
	shotDir := strings.TrimSpace(os.Getenv("PLUME_SMOOTH_SHOT_DIR"))
	s1 := buildShortRelayScript("狐甲", "第一条回复", 20)
	s2 := buildShortRelayScript("狐乙", "第二条续条", 20) + "\n两条均已完成。"
	runCase := func(t *testing.T, dark bool) {
		h, m, call, gid, _, _, waitUI := openScriptedBotsGroup(t, "同人连回测试群")
		h.tester.Resize(1080, 760)
		src := mygo.ThemeLight
		if dark {
			src = mygo.ThemeDark
		}
		appearancehost.SetThemeSource(&h.app.App, &h.app.appearanceHost, src)
		h.tester.SetDark(dark)
		h.notifyAll()
		h.settle()

		const bgUser = "@小猫 先打个招呼。"
		sendScriptedTurn(t, h, m, call, gid, bgUser, "你好，准备好了。", waitUI, "准备好了")
		baseBgRect, ok := h.tester.Find(bgUser)
		if !ok {
			t.Fatal("找不到锚点用户消息")
		}
		baseBgY := float64(baseBgRect.Y)

		rm := newPacedRelayModel([]string{s1, s2})
		h.app.NewProviderModel = func(state.ComposerModel) agent.Model { return rm }
		call("bots.group.send", map[string]any{"id": gid, "text": "@小狐 先写第一条"}, nil)
		waitUI("小狐第一条启动", func() bool { return rm.currentIdx() >= 1 })
		// 先等第 1 条用户消息自身的 220ms 发送锚定滑行落定，再从吐字起步记录并发插话与续条交接（不豁免第 2 条发送帧）。
		for range 16 {
			drainUpdatesBrief(h, 4*time.Millisecond)
			h.tester.Frame()
		}
		if bgRect, ok := h.tester.Find(bgUser); ok {
			baseBgY = float64(bgRect.Y)
		}

		sentSecond := false
		sendFrame := -1
		var samples []smoothFrameSample
		prevScroll := 0.0
		var ring []*image.RGBA
		var ringNums []int
		var shotFrames []*image.RGBA
		var shotNums []int
		var cropY = 300
		gotFirst2, gotDone2, capturedAfter := false, false, false
		turn2Idx := -1
		quietFrames := 0
		maxFoxHeaders := 0
		seenSecondRunningNoText := false
		sampleSame := func(f int, sc, curDy float64) (smoothFrameSample, int, int, int, int, bool, bool, string) {
			txt := strings.Join(h.tester.Texts(), "\n")
			curC0 := countPrefixChars(txt, "狐甲")
			curC1 := countPrefixChars(txt, "狐乙")
			curL0 := strings.Count(txt, "[狐甲-")
			curL1 := strings.Count(txt, "[狐乙-")
			foxHdr := 0
			var curFoxY float64
			for _, acc := range h.tester.AccessAll() {
				if acc.Bounds.X > 260 && acc.Name == "小狐" {
					foxHdr++
					if foxHdr == 1 {
						curFoxY = float64(acc.Bounds.Y) + sc
					}
				}
			}
			curRun := h.tester.HasText(m.BotsJobRunning())
			curWait := h.tester.HasText(m.BotsWaitingToReply())
			curSt := ""
			if curRun {
				curSt = m.BotsJobRunning()
			} else if curWait {
				curSt = m.BotsWaitingToReply()
			}
			return smoothFrameSample{
				frame: f, tMs: f * 16, scrollY: sc, dy: curDy,
				segChars: [4]int{curC0, curC1}, segLines: [4]int{curL0, curL1},
				segContentY: [4]float64{curFoxY, 0}, segPresent: [4]bool{foxHdr > 0, false},
				segStatus: [4]string{curSt, ""},
			}, curC0, curC1, curL0, curL1, curRun, curWait, txt
		}

		for frame := 0; frame < 600; frame++ {
			select {
			case rm.gate <- 6:
			default:
			}
			drainUpdatesBrief(h, 8*time.Millisecond)
			h.tester.Frame()

			scrollY := 0.0
			if bgRect, ok := h.tester.Find(bgUser); ok {
				scrollY = baseBgY - float64(bgRect.Y)
			}
			dy := scrollY - prevScroll
			prevScroll = scrollY

			sm, c0, c1, l0, l1, hasRunning, hasWaiting, allText := sampleSame(frame, scrollY, dy)
			foxHeaders := 0
			if sm.segPresent[0] {
				for _, acc := range h.tester.AccessAll() {
					if acc.Bounds.X > 260 && acc.Name == "小狐" {
						foxHeaders++
					}
				}
			}
			if foxHeaders > maxFoxHeaders {
				maxFoxHeaders = foxHeaders
			}
			if !sentSecond && l0 >= 3 && rm.currentIdx() == 1 {
				sentSecond = true
				sendFrame = frame
				call("bots.group.send", map[string]any{"id": gid, "text": "@小狐 再补第二条"}, nil)
			}
			if sentSecond && l0 >= 20 && l1 == 0 && c1 == 0 && hasRunning && !seenSecondRunningNoText {
				seenSecondRunningNoText = true
			}
			samples = append(samples, sm)

			if math.Abs(dy) <= 0.5 {
				quietFrames++
			} else {
				quietFrames = 0
			}
			doneTextReady := sentSecond && rm.currentIdx() >= 2 && rm.finishedCount() >= 2 &&
				l1 >= 20 && strings.Contains(allText, "两条均已完成。") && !hasRunning && !hasWaiting
			doneSettled := doneTextReady && quietFrames >= 3

			if shotDir != "" {
				img := cloneSmoothRGBA(h.tester.Image())
				// 定位第二条续条自己的「回复中」状态行（此时第一条已放完且其头部已滚出视口上方，屏幕 y > 120 的「回复中」即为续条自身）。
				subRunning := false
				subY := 0.0
				if l0 >= 20 && c0 >= 568 {
					for _, acc := range h.tester.AccessAll() {
						if acc.Bounds.X > 260 && acc.Name == m.BotsJobRunning() && acc.Bounds.Y > 120 {
							subRunning = true
							subY = float64(acc.Bounds.Y)
							break
						}
					}
				}
				// 严格取 6 帧：出现前 1 帧、出现当帧、出现后 1 帧、出第一个字、说完追平落定那帧、再后 1 帧。
				if turn2Idx < 0 && subRunning {
					turn2Idx = frame
					cropY = max(0, min(760-220, int(math.Round(subY))-110))
					if len(ring) > 0 {
						shotFrames = append(shotFrames, ring[len(ring)-1])
						shotNums = append(shotNums, ringNums[len(ringNums)-1])
					}
					shotFrames = append(shotFrames, img)
					shotNums = append(shotNums, frame)
				} else if turn2Idx >= 0 && frame == turn2Idx+1 {
					shotFrames = append(shotFrames, img)
					shotNums = append(shotNums, frame)
					if c1 > 0 && !gotFirst2 {
						gotFirst2 = true
					}
				} else if turn2Idx >= 0 && !gotFirst2 && c1 > 0 {
					gotFirst2 = true
					shotFrames = append(shotFrames, img)
					shotNums = append(shotNums, frame)
				} else if turn2Idx >= 0 && gotFirst2 && len(shotFrames) < 4 {
					shotFrames = append(shotFrames, img)
					shotNums = append(shotNums, frame)
				}
				if gotFirst2 && !gotDone2 && doneSettled {
					gotDone2 = true
					shotFrames = append(shotFrames, img)
					shotNums = append(shotNums, frame)
				} else if gotDone2 && !capturedAfter {
					capturedAfter = true
					shotFrames = append(shotFrames, img)
					shotNums = append(shotNums, frame)
				}
				ring = append(ring, img)
				ringNums = append(ringNums, frame)
				if len(ring) > 3 {
					ring = ring[1:]
					ringNums = ringNums[1:]
				}
			}

			if doneSettled && (shotDir == "" || capturedAfter) {
				for k := 1; k <= 8; k++ {
					h.tester.Frame()
					sc := 0.0
					if bgRect, ok := h.tester.Find(bgUser); ok {
						sc = baseBgY - float64(bgRect.Y)
					}
					tailSm, _, _, _, _, _, _, _ := sampleSame(frame+k, sc, sc-prevScroll)
					samples = append(samples, tailSm)
					prevScroll = sc
				}
				break
			}
		}
		close(rm.gate)

		sum := summarizeSamples("same", samples)
		charDrops := 0
		maxDyDelta := 0.0
		streamMaxDy := 0.0
		streamMaxDyDelta := 0.0
		for i := 1; i < len(samples); i++ {
			if samples[i].segChars[0] < samples[i-1].segChars[0] || samples[i].segChars[1] < samples[i-1].segChars[1] {
				charDrops++
			}
			d := math.Abs(samples[i].dy - samples[i-1].dy)
			if d > maxDyDelta {
				maxDyDelta = d
			}
			if samples[i].dy > streamMaxDy {
				streamMaxDy = samples[i].dy
			}
			if d > streamMaxDyDelta {
				streamMaxDyDelta = d
			}
			if d > 12.0 {
				t.Logf("  same-jump #%d dy=%.2f prevDy=%.2f d=%.2f scroll=%.2f l0=%d l1=%d",
					samples[i].frame, samples[i].dy, samples[i-1].dy, d, samples[i].scrollY, samples[i].segLines[0], samples[i].segLines[1])
			}
		}
		t.Logf("场景[same-%s]: frames=%d sendFrame=%d maxDy=%.2f(stream=%.2f) maxDyDelta=%.2f(stream=%.2f) drops=%d maxDrop=%.2f charDrops=%d maxFoxHeaders=%d seenSubStatus=%v",
			map[bool]string{false: "light", true: "dark"}[dark], sum.frames, sendFrame, sum.maxDy, streamMaxDy, maxDyDelta, streamMaxDyDelta, sum.drops, sum.maxDrop, charDrops, maxFoxHeaders, seenSecondRunningNoText)
		if shotDir != "" && !dark {
			dumpSmoothCSV(t, filepath.Join(shotDir, "same.csv"), samples)
		}
		if shotDir != "" && len(shotFrames) > 0 {
			name := "same-light.png"
			if dark {
				name = "same-dark.png"
			}
			saveCropStripVertical(t, filepath.Join(shotDir, name), shotFrames, shotNums, 260, cropY, 620, 220, dark)
		}
		if maxFoxHeaders > 1 {
			t.Errorf("同人连回两条不应出现两个小狐头像/名字：maxFoxHeaders=%d", maxFoxHeaders)
		}
		if sum.drops > 0 {
			t.Errorf("断言 b 失败：出现 %d 次内容往下掉，最大 %.2fpx", sum.drops, sum.maxDrop)
		}
		if streamMaxDy > 36.0 || streamMaxDyDelta > 12.0 {
			t.Errorf("断言 a 失败（含发送帧 #%d）：streamMaxDy=%.2f streamMaxDyDelta=%.2f", sendFrame, streamMaxDy, streamMaxDyDelta)
		}
		if sum.dualGrowFrames > 0 {
			t.Errorf("断言 e 失败：出现 %d 帧两条同时出字", sum.dualGrowFrames)
		}
		if charDrops > 0 {
			t.Errorf("断言 i1 失败：出现 %d 次字数倒退", charDrops)
		}
		// 核验 i2：第二条尚未出字且第一条已放完后，不能既无「回复中」又无正文。
		if !seenSecondRunningNoText && !dark {
			t.Logf("提示：未采样到第一条完、第二条未出字的中间帧（可能同步切换）")
		}
		for _, s := range samples {
			if s.segLines[0] >= 20 && s.segChars[1] == 0 && s.segStatus[0] == "" {
				// 忽略两条全部结束后的稳态。
				if s.frame < samples[len(samples)-1].frame-8 {
					t.Errorf("断言 i2 失败：帧 %d 第一条已完、第二条未出字，既无「回复中」也无正文", s.frame)
					break
				}
			}
		}
	}
	t.Run("light", func(t *testing.T) { runCase(t, false) })
	if shotDir != "" {
		t.Run("dark", func(t *testing.T) { runCase(t, true) })
	}
}

// TestBotsGroupSmoothThreeMembersPile 覆盖场景 2b：三人权一次 @ 三位拍档，
// 验证前一位未说完前折叠行保持不变、轮到第二位时其行从 0 平滑长出且第三位原地只少一个名字高度不变。
func TestBotsGroupSmoothThreeMembersPile(t *testing.T) {
	shotDir := strings.TrimSpace(os.Getenv("PLUME_SMOOTH_SHOT_DIR"))
	h, m, call, gid, foxID, catID, waitUI := openScriptedBotsGroup(t, "三人接力群")
	h.tester.Resize(1080, 760)
	h.settle()

	active, ok := h.app.ActiveModel()
	if !ok {
		t.Fatal("缺少可用模型")
	}
	var mingRes struct {
		Bot struct {
			ID string `json:"id"`
		} `json:"bot"`
	}
	call("bots.create", map[string]any{"name": "阿明", "avatar": "bear", "model": active.Id, "memoryOff": true}, &mingRes)
	if mingRes.Bot.ID == "" {
		t.Fatal("创建第三个拍档失败")
	}
	var g3Res struct {
		Group struct {
			ID string `json:"id"`
		} `json:"group"`
	}
	call("bots.groups.create", map[string]any{"name": "三人群", "members": []string{foxID, catID, mingRes.Bot.ID}, "owner": foxID}, &g3Res)
	gid = g3Res.Group.ID
	waitUI("三人群出现", func() bool { return h.tester.HasText("三人群") })
	if err := h.tester.Click("三人群"); err != nil {
		t.Fatal(err)
	}
	h.settle()

	const bgUser = "@小狐 先开个头。"
	sendScriptedTurn(t, h, m, call, gid, bgUser, "好的，开好记录了。", waitUI, "开好记录了")
	baseBgRect, ok := h.tester.Find(bgUser)
	if !ok {
		t.Fatal("找不到锚点用户消息")
	}
	baseBgY := float64(baseBgRect.Y)

	p0 := buildShortRelayScript("狐一", "第一段", 22)
	p1 := buildShortRelayScript("猫二", "第二段", 22)
	p2 := buildShortRelayScript("明三", "第三段", 22)
	rm := newPacedRelayModel([]string{p0, p1, p2})
	h.app.NewProviderModel = func(state.ComposerModel) agent.Model { return rm }
	call("bots.group.send", map[string]any{"id": gid, "text": "@小狐 @小猫 @阿明 每位写一段"}, nil)
	waitUI("第一段启动", func() bool { return rm.currentIdx() >= 1 })

	var samples []smoothFrameSample
	prevScroll := 0.0
	var ring []*image.RGBA
	var ringNums []int
	var pileFrames []*image.RGBA
	var pileNums []int
	pileTriggered, pileRemain := false, 0
	pileCropY := 300
	sawPileBeforeCat := false
	pileBrokeEarly := false
	var catHandoffFrame = -1

	turnUserY := 0.0
	hasTurnUserY := false
	inspect3 := func(scrollY float64) (chars, lines [4]int, contentY [4]float64, present [4]bool, status [4]string, pileText string) {
		if !hasTurnUserY {
			if r, ok := h.tester.Find("@小狐 @小猫 @阿明 每位写一段"); ok {
				turnUserY = float64(r.Y) + scrollY
				hasTurnUserY = true
			}
		}
		txt := strings.Join(h.tester.Texts(), "\n")
		for i, pf := range []string{"狐一", "猫二", "明三"} {
			chars[i] = countPrefixChars(txt, pf)
			lines[i] = strings.Count(txt, "["+pf+"-")
		}
		allAcc := h.tester.AccessAll()
		type hd struct {
			name string
			y    float64
		}
		var hds []hd
		for _, a := range allAcc {
			if a.Bounds.X <= 260 {
				continue
			}
			if strings.Contains(a.Name, "小猫") && strings.Contains(a.Name, "阿明") {
				pileText = a.Name
			}
			if a.Name == "小狐" || a.Name == "小猫" || a.Name == "阿明" {
				cy := float64(a.Bounds.Y) + scrollY
				if hasTurnUserY && cy <= turnUserY {
					continue
				}
				hds = append(hds, hd{name: a.Name, y: float64(a.Bounds.Y)})
			}
		}
		sort.SliceStable(hds, func(i, j int) bool { return hds[i].y < hds[j].y })
		for i := 0; i < len(hds) && i < 3; i++ {
			present[i] = true
			contentY[i] = hds[i].y + scrollY
			var parts []string
			for _, a := range allAcc {
				if a.Bounds.X > 260 && a.Name != hds[i].name && math.Abs(float64(a.Bounds.Y)-hds[i].y) <= 12 {
					if a.Name == m.BotsWaitingToReply() || a.Name == m.BotsJobRunning() || clockTextRe.MatchString(a.Name) {
						parts = append(parts, a.Name)
					}
				}
			}
			status[i] = strings.Join(parts, " ")
		}
		return
	}

	for frame := 0; frame < 720; frame++ {
		select {
		case rm.gate <- 6:
		default:
		}
		drainUpdatesBrief(h, 8*time.Millisecond)
		h.tester.Frame()
		scrollY := 0.0
		if bgRect, ok := h.tester.Find(bgUser); ok {
			scrollY = baseBgY - float64(bgRect.Y)
		}
		dy := scrollY - prevScroll
		if frame == 0 {
			// frame 0 前经过了 waitUI 跨帧等待，首样本只建立位移基线，不把发送滑行的累计位移计作单帧 dy。
			dy = 0
		}
		prevScroll = scrollY
		chars, lines, contentY, present, status, pileText := inspect3(scrollY)
		samples = append(samples, smoothFrameSample{
			frame: frame, tMs: frame * 16, scrollY: scrollY, dy: dy,
			segChars: chars, segLines: lines, segContentY: contentY, segPresent: present, segStatus: status,
		})

		if lines[0] < 22 && pileText != "" {
			sawPileBeforeCat = true
		}
		if lines[0] < 22 && sawPileBeforeCat && pileText == "" && strings.Contains(status[0], m.BotsJobRunning()) {
			pileBrokeEarly = true
		}
		if catHandoffFrame < 0 && lines[0] >= 22 && strings.Contains(status[1], m.BotsJobRunning()) && !strings.Contains(status[0], m.BotsJobRunning()) {
			catHandoffFrame = frame
		}
		if shotDir != "" {
			img := cloneSmoothRGBA(h.tester.Image())
			if !pileTriggered && catHandoffFrame == frame {
				pileTriggered = true
				pileCropY = max(0, min(760-220, int(math.Round(contentY[1]-scrollY))-100))
				start := max(0, len(ring)-2)
				for i := start; i < len(ring); i++ {
					pileFrames = append(pileFrames, ring[i])
					pileNums = append(pileNums, ringNums[i])
				}
				pileFrames = append(pileFrames, img)
				pileNums = append(pileNums, frame)
				pileRemain = 4
			} else if pileRemain > 0 {
				pileFrames = append(pileFrames, img)
				pileNums = append(pileNums, frame)
				pileRemain--
			}
			ring = append(ring, img)
			ringNums = append(ringNums, frame)
			if len(ring) > 3 {
				ring = ring[1:]
				ringNums = ringNums[1:]
			}
		}

		if rm.currentIdx() >= 3 && lines[2] >= 22 && !h.tester.HasText(m.BotsJobRunning()) && !h.tester.HasText(m.BotsWaitingToReply()) {
			for k := 1; k <= 8; k++ {
				h.tester.Frame()
				sc := 0.0
				if bgRect, ok := h.tester.Find(bgUser); ok {
					sc = baseBgY - float64(bgRect.Y)
				}
				ch, ln, cy, pr, st, _ := inspect3(sc)
				samples = append(samples, smoothFrameSample{
					frame: frame + k, tMs: (frame + k) * 16, scrollY: sc, dy: sc - prevScroll,
					segChars: ch, segLines: ln, segContentY: cy, segPresent: pr, segStatus: st,
				})
				prevScroll = sc
			}
			break
		}
	}
	close(rm.gate)

	sum := summarizeSamples("pile", samples)
	charDrops := 0
	maxDyDelta := 0.0
	for i := 1; i < len(samples); i++ {
		for k := range 3 {
			if samples[i].segChars[k] < samples[i-1].segChars[k] {
				charDrops++
			}
		}
		if d := math.Abs(samples[i].dy - samples[i-1].dy); d > maxDyDelta {
			maxDyDelta = d
		}
	}
	t.Logf("场景[pile]: frames=%d maxDy=%.2f maxDyDelta=%.2f drops=%d maxDrop=%.2f charDrops=%d sawPile=%v brokeEarly=%v",
		sum.frames, sum.maxDy, maxDyDelta, sum.drops, sum.maxDrop, charDrops, sawPileBeforeCat, pileBrokeEarly)
	if shotDir != "" {
		dumpSmoothCSV(t, filepath.Join(shotDir, "pile.csv"), samples)
		if len(pileFrames) > 0 {
			saveCropStripVertical(t, filepath.Join(shotDir, "pile-light.png"), pileFrames, pileNums, 260, pileCropY, 620, 220, false)
		}
	}
	if pileBrokeEarly {
		t.Errorf("折叠行在前一位画面上还没说完前就散开了")
	}
	if sum.drops > 0 {
		t.Errorf("断言 b 失败：出现 %d 次内容往下掉，最大 %.2fpx", sum.drops, sum.maxDrop)
	}
	if sum.maxDy > 36.0 || maxDyDelta > 12.0 {
		t.Errorf("断言 a 失败：maxDy=%.2f maxDyDelta=%.2f", sum.maxDy, maxDyDelta)
	}
	if sum.dualGrowFrames > 0 {
		t.Errorf("断言 e 失败：出现 %d 帧两段同时出字", sum.dualGrowFrames)
	}
	if charDrops > 0 {
		t.Errorf("断言 i1 失败：出现 %d 次字数倒退", charDrops)
	}
}

// TestBotsGroupSmoothRelayWaitRowExpand 验证「等着接话」名单从「小猫」变长为「小猫、阿明」时行身份保持不变：
// 名单变长前后各 5 帧屏幕位置变化 <= 1pt 且「小猫」全程可见，全流程满足 a、b、c、e、e2、h、i1、i2。
func TestBotsGroupSmoothRelayWaitRowExpand(t *testing.T) {
	shotDir := strings.TrimSpace(os.Getenv("PLUME_SMOOTH_SHOT_DIR"))
	h, m, call, gid, foxID, catID, waitUI := openScriptedBotsGroup(t, "接力扩列群")
	h.tester.Resize(1080, 760)
	h.settle()

	active, ok := h.app.ActiveModel()
	if !ok {
		t.Fatal("缺少可用模型")
	}
	var mingRes struct {
		Bot struct {
			ID string `json:"id"`
		} `json:"bot"`
	}
	call("bots.create", map[string]any{"name": "阿明", "avatar": "bear", "model": active.Id, "memoryOff": true}, &mingRes)
	if mingRes.Bot.ID == "" {
		t.Fatal("创建第三个拍档失败")
	}
	var g3Res struct {
		Group struct {
			ID string `json:"id"`
		} `json:"group"`
	}
	call("bots.groups.create", map[string]any{"name": "扩列三人群", "members": []string{foxID, catID, mingRes.Bot.ID}, "owner": foxID}, &g3Res)
	gid = g3Res.Group.ID
	waitUI("扩列三人群出现", func() bool { return h.tester.HasText("扩列三人群") })
	if err := h.tester.Click("扩列三人群"); err != nil {
		t.Fatal(err)
	}
	h.settle()

	const bgUser = "@小狐 先开个头。"
	sendScriptedTurn(t, h, m, call, gid, bgUser, "好的，开好记录了。", waitUI, "开好记录了")
	baseBgRect, ok := h.tester.Find(bgUser)
	if !ok {
		t.Fatal("找不到锚点用户消息")
	}
	baseBgY := float64(baseBgRect.Y)

	p0 := buildShortRelayScript("狐一", "第一段", 24) + "\n@阿明 请接着补第三段。"
	p1 := buildShortRelayScript("猫二", "第二段", 22)
	p2 := buildShortRelayScript("明三", "第三段", 22)
	rm := newPacedRelayModel([]string{p0, p1, p2})
	h.app.NewProviderModel = func(state.ComposerModel) agent.Model { return rm }
	call("bots.group.send", map[string]any{"id": gid, "text": "@小狐 @小猫 请先写前两段"}, nil)
	waitUI("第一段启动", func() bool { return rm.currentIdx() >= 1 })

	type waitRowSnap struct {
		frame    int
		catFound bool
		screenY  float64
		pile     bool
	}
	var waitSnaps []waitRowSnap
	var samples []smoothFrameSample
	prevScroll := 0.0
	var ring []*image.RGBA
	var ringNums []int
	var expandFrames []*image.RGBA
	var expandNums []int
	expandFrame, expandRemain, expandCropY := -1, 0, 300
	sawSoloCat, sawPile := false, false
	turnUserY, hasTurnUserY := 0.0, false

	targetLines := [3]int{24, 22, 22}
	sampleRelay3 := func(f int, sc, curDy float64) (smoothFrameSample, bool, float64, bool) {
		if !hasTurnUserY {
			if r, ok := h.tester.Find("@小狐 @小猫 请先写前两段"); ok {
				turnUserY = float64(r.Y) + sc
				hasTurnUserY = true
			}
		}
		txt := strings.Join(h.tester.Texts(), "\n")
		var chars, lines [4]int
		for i, pf := range []string{"狐一", "猫二", "明三"} {
			chars[i] = countPrefixChars(txt, pf)
			lines[i] = strings.Count(txt, "["+pf+"-")
		}
		allAcc := h.tester.AccessAll()
		type hd struct {
			name string
			y    float64
		}
		var hds []hd
		catFound, isPile := false, false
		catY := 0.0
		for _, a := range allAcc {
			if a.Bounds.X <= 260 {
				continue
			}
			cy := float64(a.Bounds.Y) + sc
			if hasTurnUserY && cy <= turnUserY {
				continue
			}
			if strings.Contains(a.Name, "小猫") && strings.Contains(a.Name, "阿明") {
				catFound, isPile = true, true
				catY = float64(a.Bounds.Y)
				hds = append(hds, hd{name: a.Name, y: float64(a.Bounds.Y)})
				continue
			}
			if a.Name == "小狐" || a.Name == "小猫" || a.Name == "阿明" {
				if a.Name == "小猫" && !catFound {
					catFound = true
					catY = float64(a.Bounds.Y)
				}
				hds = append(hds, hd{name: a.Name, y: float64(a.Bounds.Y)})
			}
		}
		sort.SliceStable(hds, func(i, j int) bool { return hds[i].y < hds[j].y })
		var contentY [4]float64
		var present, hasCopy [4]bool
		var status [4]string
		for i := 0; i < len(hds) && i < 3; i++ {
			present[i] = true
			contentY[i] = hds[i].y + sc
			nextY := math.MaxFloat64
			if i+1 < len(hds) {
				nextY = hds[i+1].y
			}
			var parts []string
			for _, a := range allAcc {
				if a.Bounds.X <= 260 {
					continue
				}
				ay := float64(a.Bounds.Y)
				if a.Role == ui.RoleButton && a.Name == m.CommonCopy() && ay >= hds[i].y-4 && ay < nextY-4 {
					hasCopy[i] = true
				}
				if a.Name == hds[i].name || math.Abs(ay-hds[i].y) > 12 {
					continue
				}
				if a.Name == m.BotsWaitingToReply() || a.Name == m.BotsJobRunning() || strings.Contains(a.Name, "接力自") || clockTextRe.MatchString(a.Name) {
					parts = append(parts, a.Name)
				}
			}
			status[i] = strings.Join(parts, " ")
		}
		return smoothFrameSample{
			frame: f, tMs: f * 16, scrollY: sc, dy: curDy,
			segChars: chars, segLines: lines, segContentY: contentY, segPresent: present, segHasCopy: hasCopy, segStatus: status,
		}, catFound, catY, isPile
	}

	for frame := 0; frame < 800; frame++ {
		select {
		case rm.gate <- 6:
		default:
		}
		drainUpdatesBrief(h, 8*time.Millisecond)
		h.tester.Frame()
		scrollY := 0.0
		if bgRect, ok := h.tester.Find(bgUser); ok {
			scrollY = baseBgY - float64(bgRect.Y)
		}
		dy := scrollY - prevScroll
		if frame == 0 {
			// frame 0 前经过了 waitUI 跨帧等待，首样本只建立位移基线，不把发送滑行的累计位移计作单帧 dy。
			dy = 0
		}
		prevScroll = scrollY

		sm, catFound, catY, isPile := sampleRelay3(frame, scrollY, dy)
		lines := sm.segLines
		samples = append(samples, sm)
		waitSnaps = append(waitSnaps, waitRowSnap{frame: frame, catFound: catFound, screenY: catY, pile: isPile})
		if catFound && !isPile && lines[0] < targetLines[0] {
			sawSoloCat = true
		}
		if sawSoloCat && isPile && !sawPile {
			sawPile = true
			expandFrame = frame
			expandCropY = max(0, min(760-220, int(math.Round(catY))-100))
			if shotDir != "" {
				start := max(0, len(ring)-2)
				for i := start; i < len(ring); i++ {
					expandFrames = append(expandFrames, ring[i])
					expandNums = append(expandNums, ringNums[i])
				}
				expandFrames = append(expandFrames, cloneSmoothRGBA(h.tester.Image()))
				expandNums = append(expandNums, frame)
				expandRemain = 3
			}
		} else if expandRemain > 0 && shotDir != "" {
			expandFrames = append(expandFrames, cloneSmoothRGBA(h.tester.Image()))
			expandNums = append(expandNums, frame)
			expandRemain--
		}
		if shotDir != "" {
			ring = append(ring, cloneSmoothRGBA(h.tester.Image()))
			ringNums = append(ringNums, frame)
			if len(ring) > 3 {
				ring = ring[1:]
				ringNums = ringNums[1:]
			}
		}

		if rm.currentIdx() >= 3 && lines[2] >= targetLines[2] && !h.tester.HasText(m.BotsJobRunning()) && !h.tester.HasText(m.BotsWaitingToReply()) {
			for k := 1; k <= 8; k++ {
				h.tester.Frame()
				sc := 0.0
				if bgRect, ok := h.tester.Find(bgUser); ok {
					sc = baseBgY - float64(bgRect.Y)
				}
				tailSm, _, _, _ := sampleRelay3(frame+k, sc, sc-prevScroll)
				samples = append(samples, tailSm)
				prevScroll = sc
			}
			break
		}
	}
	close(rm.gate)

	sum := summarizeSamples("relay3", samples)
	charDrops := 0
	maxDyDelta := 0.0
	for i := 1; i < len(samples); i++ {
		for k := range 3 {
			if samples[i].segChars[k] < samples[i-1].segChars[k] {
				charDrops++
			}
		}
		if d := math.Abs(samples[i].dy - samples[i-1].dy); d > maxDyDelta {
			maxDyDelta = d
		}
	}
	t.Logf("场景[relay3]: frames=%d maxDy=%.2f maxDyDelta=%.2f drops=%d maxDrop=%.2f charDrops=%d sawSoloCat=%v sawPile=%v expandFrame=%d",
		sum.frames, sum.maxDy, maxDyDelta, sum.drops, sum.maxDrop, charDrops, sawSoloCat, sawPile, expandFrame)
	if shotDir != "" {
		dumpSmoothCSV(t, filepath.Join(shotDir, "relay3.csv"), samples)
		if len(expandFrames) > 0 {
			saveCropStripVertical(t, filepath.Join(shotDir, "relay3-light.png"), expandFrames, expandNums, 260, expandCropY, 620, 220, false)
		}
	}
	if !sawSoloCat || !sawPile {
		t.Fatalf("未观察到等待名单从「小猫」变长为「小猫、阿明」：sawSoloCat=%v sawPile=%v", sawSoloCat, sawPile)
	}
	// 名单变长前后各 5 帧：这一行的屏幕位置变化 <= 1pt，「小猫」一直看得到。
	if expandFrame >= 0 {
		baseY := -1.0
		lo, hi := max(0, expandFrame-5), min(len(waitSnaps)-1, expandFrame+5)
		for i := lo; i <= hi; i++ {
			ws := waitSnaps[i]
			if !ws.catFound {
				t.Errorf("名单变长窗口帧 #%d 「小猫」消失", ws.frame)
				continue
			}
			if baseY < 0 {
				baseY = ws.screenY
				continue
			}
			if d := math.Abs(ws.screenY - baseY); d > 1.0 {
				t.Errorf("名单变长窗口帧 #%d 等待行屏幕位置漂移：base=%.2f cur=%.2f diff=%.2fpx (pile=%v)",
					ws.frame, baseY, ws.screenY, d, ws.pile)
			}
		}
	}
	if sum.drops > 0 {
		t.Errorf("断言 b 失败：出现 %d 次内容往下掉，最大 %.2fpx", sum.drops, sum.maxDrop)
	}
	// 断言 c：每段从首次出现到结束每一帧头部都在；前一段 GrowingReply 停钟后（以进入时间态前 20 帧到结尾核验），内容位置漂移 <= 1px。
	if sum.missingFrames > 0 {
		t.Errorf("断言 c 失败：出现 %d 帧段落头部/头像缺失", sum.missingFrames)
	}
	stripRelay := func(st string) string {
		return strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(st, "接力自 小狐 "), "接力自 小猫 "), "接力自 阿明 "))
	}
	for seg := range 3 {
		handoffIdx := -1
		for i := 1; i < len(samples); i++ {
			if clockTextRe.MatchString(stripRelay(samples[i].segStatus[seg])) {
				handoffIdx = i
				break
			}
		}
		if handoffIdx < 0 {
			continue
		}
		start := max(0, handoffIdx-20)
		var baseY float64
		locked := false
		for i := start; i < len(samples); i++ {
			s := samples[i]
			if !s.segPresent[seg] {
				continue
			}
			screenY := s.segContentY[seg] - s.scrollY
			if screenY <= 102 {
				continue
			}
			if !locked {
				locked, baseY = true, s.segContentY[seg]
				continue
			}
			if d := math.Abs(s.segContentY[seg] - baseY); d > 1.0 {
				t.Errorf("断言 c 失败：段 %d 在帧 %d 内容位置漂移 %.2f -> %.2f (screenY=%.1f)", seg, s.frame, baseY, s.segContentY[seg], screenY)
				break
			}
		}
	}
	if sum.maxDy > 36.0 || maxDyDelta > 12.0 {
		t.Errorf("断言 a 失败：maxDy=%.2f maxDyDelta=%.2f", sum.maxDy, maxDyDelta)
	}
	// 断言 e：任一帧最多一段正文在变长；前一段没放完时后一段须显示「等着接话」且无正文。
	if sum.dualGrowFrames > 0 {
		t.Errorf("断言 e 失败：出现 %d 帧两段同时出字", sum.dualGrowFrames)
	}
	eReported := false
	for _, s := range samples {
		if eReported {
			break
		}
		for k := 1; k < 3; k++ {
			for p := 0; p < k; p++ {
				prevUnfinished := s.segLines[p] < targetLines[p] || strings.Contains(s.segStatus[p], m.BotsJobRunning())
				if !prevUnfinished {
					continue
				}
				if s.segLines[k] > 0 || s.segChars[k] > 0 {
					eReported = true
					t.Errorf("断言 e 失败：帧 %d 前一段 %d 尚未放完（lines=%d/%d status=%q），后一段 %d 已出字（lines=%d chars=%d）",
						s.frame, p, s.segLines[p], targetLines[p], s.segStatus[p], k, s.segLines[k], s.segChars[k])
					break
				}
				if s.segPresent[k] && !strings.Contains(s.segStatus[k], m.BotsWaitingToReply()) {
					eReported = true
					t.Errorf("断言 e 失败：帧 %d 前一段 %d 尚未放完，已出现的后一段 %d 未显示「等着接话」（status=%q）",
						s.frame, p, k, s.segStatus[k])
					break
				}
			}
		}
	}
	if charDrops > 0 {
		t.Errorf("断言 i1 失败：出现 %d 次字数倒退", charDrops)
	}
	// 断言 h：任一帧显示「等着接话」的段，无复制按钮且除去间距后只有头部那么高（<=48.0px）。
	hCopyReported, hSpanReported := false, false
	for _, s := range samples {
		for k := range 3 {
			if !strings.Contains(s.segStatus[k], m.BotsWaitingToReply()) {
				continue
			}
			if s.segHasCopy[k] && !hCopyReported {
				hCopyReported = true
				t.Errorf("断言 h 失败：帧 %d 段 %d 仍在「等着接话」却已出现复制按钮", s.frame, k)
			}
			if k+1 < 3 && s.segPresent[k] && s.segPresent[k+1] && !hSpanReported {
				if math.Abs((s.segContentY[k]-s.scrollY)-40.5) <= 1.0 || math.Abs((s.segContentY[k+1]-s.scrollY)-40.5) <= 1.0 {
					continue
				}
				if span := s.segContentY[k+1] - s.segContentY[k]; span > 48.0 {
					hSpanReported = true
					t.Errorf("断言 h 失败：帧 %d 段 %d 仍在「等着接话」但高度异常 span=%.2fpx (y%d=%.1f y%d=%.1f)",
						s.frame, k, span, k, s.segContentY[k], k+1, s.segContentY[k+1])
				}
			}
		}
	}
	// 断言 i2：从轮到某人起（含段 0，非「等着接话」且未进入正式时间态），任一帧都看得到「回复中/当前动作」或正文。
	i2Reported := false
	for k := range 3 {
		for _, s := range samples {
			if !s.segPresent[k] {
				continue
			}
			st := s.segStatus[k]
			clean := stripRelay(st)
			if strings.Contains(st, m.BotsWaitingToReply()) {
				continue
			}
			if clockTextRe.MatchString(clean) {
				break
			}
			hasStatus := strings.Contains(st, m.BotsJobRunning()) || (clean != "" && !strings.Contains(st, m.BotsWaitingToReply()))
			hasBody := s.segChars[k] > 0 || s.segLines[k] > 0
			if !hasStatus && !hasBody && !i2Reported {
				i2Reported = true
				t.Errorf("断言 i2 失败：帧 %d 段 %d 既无「回复中/当前动作」也无正文 (status=%q chars=%d lines=%d)", s.frame, k, st, s.segChars[k], s.segLines[k])
			}
		}
	}
	// 断言 e2：后一段出第一个字起前一段高度不再变化（<=1px）。
	for k := 1; k < 3; k++ {
		p := k - 1
		firstIdx := -1
		for i, s := range samples {
			if s.segLines[k] > 0 || s.segChars[k] > 0 {
				firstIdx = i
				break
			}
		}
		if firstIdx < 0 {
			continue
		}
		locked, baseH := false, 0.0
		for i := firstIdx; i < len(samples); i++ {
			s := samples[i]
			if !s.segPresent[p] || !s.segPresent[k] {
				continue
			}
			if math.Abs((s.segContentY[k]-s.scrollY)-40.5) <= 1.0 || math.Abs((s.segContentY[p]-s.scrollY)-40.5) <= 1.0 {
				continue
			}
			hVal := s.segContentY[k] - s.segContentY[p]
			if !locked {
				locked, baseH = true, hVal
			} else if d := math.Abs(hVal - baseH); d > 1.0 {
				t.Errorf("断言 e2 失败：帧 %d 段 %d 出首字后前段高度变化 %.2f -> %.2f", s.frame, k, baseH, hVal)
				break
			}
		}
	}
}
