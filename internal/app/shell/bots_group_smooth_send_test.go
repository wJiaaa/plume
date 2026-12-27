// bots_group_smooth_send_test.go 逐帧验证群聊发送、编辑重发、滑行中断与并发再发、
// 原地编辑框打开/取消高度过渡，以及等首字扫光与「等着接话 → 回复中」像素不断档切换；
// 并在 PLUME_SMOOTH_SHOT_DIR 下导出与主对话并排比对的 CSV 与原尺寸帧条。
package shell

import (
	"context"
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/shell/appearancehost"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	collabbots "plume/internal/plugin/builtin/collab/bots"
)

func seedLongHistoryGroup(t *testing.T, groupName string, dark, reduced bool, rounds int) (*harness, locales.Messages, func(string, any, any), string, string, string, func(string, func() bool), string) {
	t.Helper()
	h, m, call, _, foxID, catID, waitUI := openScriptedBotsGroup(t, groupName+"-引导")
	h.tester.Resize(1080, 760)
	if reduced {
		h.app.Prefs.SetReduceMotion("on")
	} else {
		h.app.Prefs.SetReduceMotion("off")
	}
	src := mygo.ThemeLight
	if dark {
		src = mygo.ThemeDark
	}
	appearancehost.SetThemeSource(&h.app.App, &h.app.appearanceHost, src)
	h.tester.SetDark(dark)
	h.notifyAll()
	h.settle()

	var gRes struct {
		Group struct {
			ID string `json:"id"`
		} `json:"group"`
	}
	call("bots.groups.create", map[string]any{"name": groupName, "members": []string{foxID, catID}, "owner": foxID}, &gRes)
	gid := gRes.Group.ID

	at := time.Now().Add(-20 * time.Minute).UnixMilli()
	var msgs []collabbots.GroupMessage
	seq := int64(1)
	anchorText := "历史上第 01 轮提问记录"
	for i := 1; i <= rounds; i++ {
		q := fmt.Sprintf("历史上第 %02d 轮提问记录", i)
		msgs = append(msgs, collabbots.GroupMessage{Seq: seq, Author: collabbots.AuthorUser, Text: q, At: at + seq*1000})
		seq++
		author := foxID
		if i%2 == 0 {
			author = catID
		}
		reply := fmt.Sprintf("历史第 %02d 轮回复：这里留一段自然长度的中文说明，用于撑起一屏以上的聊天历史并稳定定位。\n\n包含第二段补充信息，让画面停在底部。", i)
		msgs = append(msgs, collabbots.GroupMessage{
			Seq: seq, Author: author, Text: reply, At: at + seq*1000,
			Round: seq - 1, ReplyTo: seq - 1, By: collabbots.AuthorUser,
		})
		seq++
	}
	seedBotsGroupTimelineFile(t, h.app.DataDir, gid, msgs)
	waitUI("长群出现在侧栏", func() bool {
		for _, a := range h.tester.AccessAll() {
			if a.Name == groupName {
				return true
			}
		}
		return false
	})
	if err := h.tester.Click(groupName); err != nil {
		t.Fatal(err)
	}
	lastMarker := fmt.Sprintf("历史第 %02d 轮回复", rounds)
	h.applyUntil("长群聊历史载入", func() bool {
		h.tester.Frame()
		return h.tester.HasText(lastMarker)
	})
	for range 12 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}
	return h, m, call, gid, foxID, catID, waitUI, anchorText
}

func measureMainSendCurve(t *testing.T, shotDir string) []smoothFrameSample {
	t.Helper()
	h := newHarness(t)
	h.tester.Resize(1080, 760)
	h.app.Prefs.SetReduceMotion("off")
	h.notifyAll()
	h.settle()
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
	h.settle()

	isTitleReq := func(history []llm.Message) bool {
		for _, msg := range history {
			for _, p := range msg.Content {
				if strings.Contains(p.Text, "标题") || strings.Contains(p.Text, "title") || strings.Contains(p.Text, "Title") {
					return true
				}
			}
		}
		return false
	}
	now := time.Now().Add(-20 * time.Minute)
	var msgs []llm.Message
	for i := 1; i <= 10; i++ {
		msgs = append(msgs,
			llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: fmt.Sprintf("历史上第 %02d 轮提问记录", i)}}, Timestamp: now.Add(time.Duration(i*2-1) * time.Second).UnixMilli()},
			llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: fmt.Sprintf("历史第 %02d 轮回复：这里留一段自然长度的中文说明，用于撑起一屏以上的聊天历史并稳定定位。\n\n包含第二段补充信息，让画面停在底部。", i)}}, StopReason: llm.StopDone, Timestamp: now.Add(time.Duration(i*2) * time.Second).UnixMilli()},
		)
	}
	sess := seedTestSession(t, h, "主对话发送基准", msgs)
	h.app.sessions.OpenSession(sess.ID)
	h.applyUntil("加载主对话历史", func() bool {
		v := h.app.CurrentView()
		return v != nil && !v.Loading && len(v.Messages) == 20
	})
	h.settle()
	for range 8 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}

	vp := h.app.TranscriptViewportFor(h.app.ActivePane(), h.app.CurrentView())
	vp.ScrollState.ScrollTo(0, math.MaxFloat32)
	for range 4 {
		h.tester.Frame()
	}
	baseY := float64(kit.ScrollY(vp.ScrollState))
	baseMaxY := float64(kit.ScrollMaxY(vp.ScrollState))
	t.Logf("main before send: y=%.2f maxY=%.2f viewH=%.2f", baseY, baseMaxY, vp.ListEl.Bounds().H)
	rm := newPacedRelayModel([]string{"主对话首段回复内容，用来确认第一位开口后画面停稳。"})
	h.app.NewProviderModel = func(state.ComposerModel) agent.Model {
		return smoothModelFunc(func(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
			if isTitleReq(history) {
				return llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "发送基准"}}, StopReason: llm.StopDone, Timestamp: time.Now().UnixMilli()}, nil
			}
			return rm.Stream(ctx, history, onText)
		})
	}
	const sent = "测试发送平滑滑到顶部留白处"
	h.app.turns.SendMessage(sent, nil, "")
	h.tester.Frame()

	var samples []smoothFrameSample
	var shotFrames []*image.RGBA
	var shotNums []int
	prevY := 0.0
	firstWordFrame := -1
	for f := 1; f <= 80; f++ {
		if f >= 19 && firstWordFrame < 0 {
			select {
			case rm.gate <- 10:
			default:
			}
			drainUpdatesBrief(h, 20*time.Millisecond)
		}
		h.tester.Frame()
		curY := float64(kit.ScrollY(vp.ScrollState)) - baseY
		chars := 0
		if h.tester.HasText("主对话首段回复内容") {
			chars = len([]rune("主对话首段回复内容"))
			if firstWordFrame < 0 {
				firstWordFrame = f
			}
		}
		samples = append(samples, smoothFrameSample{
			frame: f, tMs: f * 16, scrollY: curY, dy: curY - prevY,
			segChars: [4]int{chars},
		})
		if f == 1 || f == 5 || f == 16 {
			t.Logf("main f%d: curY=%.2f rawY=%.2f maxY=%.2f minH=%.2f", f, curY, kit.ScrollY(vp.ScrollState), kit.ScrollMaxY(vp.ScrollState), vp.TurnAnchor.MinHeight)
		}
		prevY = curY
		if shotDir != "" && (f == 1 || f == 4 || f == 8 || f == 16 || (firstWordFrame > 0 && f == firstWordFrame+1)) {
			shotFrames = append(shotFrames, cloneSmoothRGBA(h.tester.Image()))
			shotNums = append(shotNums, f)
		}
		if f >= 30 && firstWordFrame > 0 && f >= firstWordFrame+1 {
			break
		}
	}
	close(rm.gate)
	if firstWordFrame < 0 {
		t.Fatal("主对话发送后 80 帧内未渲染出首句回复")
	}
	if shotDir != "" {
		dumpSmoothCSV(t, filepath.Join(shotDir, "send-main.csv"), samples)
		if len(shotFrames) > 0 {
			saveCropStripVertical(t, filepath.Join(shotDir, "send-main-light.png"), shotFrames, shotNums, 260, 60, 820, 440, false)
		}
	}
	return samples
}

func assertGlideSamples(t *testing.T, label string, samples []smoothFrameSample) int {
	t.Helper()
	start := 0
	for start < len(samples) && samples[start].scrollY <= 0.5 {
		start++
	}
	if start+16 > len(samples) {
		t.Fatalf("%s 滑行起点或后续帧数不足：start=%d total=%d", label, start, len(samples))
	}
	finalY := samples[len(samples)-1].scrollY
	if finalY <= 50 {
		t.Fatalf("%s 未产生预期的上推滑行：finalY=%.2f", label, finalY)
	}
	for i := 1; i < len(samples); i++ {
		if samples[i].scrollY < samples[i-1].scrollY-1.0 {
			t.Errorf("%s 滚动位置不单调：#%d %.2f -> #%d %.2f", label, samples[i-1].frame, samples[i-1].scrollY, samples[i].frame, samples[i].scrollY)
			break
		}
	}
	settleIdx := start + 15
	if math.Abs(samples[settleIdx].scrollY-finalY) > 1.0 {
		t.Errorf("%s 滑行第 16 帧尚未到位：f%d=%.2f final=%.2f diff=%.2f", label, samples[settleIdx].frame, samples[settleIdx].scrollY, finalY, math.Abs(samples[settleIdx].scrollY-finalY))
	}
	for i := settleIdx; i < len(samples); i++ {
		if math.Abs(samples[i].scrollY-finalY) > 1.0 {
			t.Errorf("%s 到位后第 %d 帧变化超过 1pt：cur=%.2f final=%.2f", label, samples[i].frame, samples[i].scrollY, finalY)
			break
		}
	}
	for _, s := range samples {
		if s.scrollY > finalY+1.0 {
			t.Errorf("%s 越过终点超过 1pt：#%d %.2f > final %.2f", label, s.frame, s.scrollY, finalY)
			break
		}
	}
	return start
}

func groupScrollOffset(t *testing.T, h *harness, anchorText string, baseAnchorY float64) float64 {
	t.Helper()
	if r, ok := h.tester.Find(anchorText); ok {
		return baseAnchorY - float64(r.Y)
	}
	// 如果第 01 轮已滚出可视区，改查历史上更靠后仍可见的锚点或直接读最后一条可见历史。
	return math.NaN()
}

func measureGroupSendScenario(t *testing.T, dark bool, shotDir string) ([]smoothFrameSample, float64) {
	t.Helper()
	h, m, call, gid, _, _, _, _ := seedLongHistoryGroup(t, "发送滑行群", dark, false, 10)
	// 用第 10 轮作为锚点，发送前已在视口内，滑行到位后仍保留在真虚拟列表 Overscan(2) 窗口内。
	trackText := "历史上第 10 轮提问记录"
	baseR, ok := h.tester.Find(trackText)
	if !ok {
		t.Fatalf("找不到追踪历史文本 %q", trackText)
	}
	baseAnchorY := float64(baseR.Y)
	t.Logf("group before send: baseAnchorY=%.2f", baseAnchorY)

	rm := newPacedRelayModel([]string{"小狐第一句回复内容，用来验证第一位开口后画面停稳。"})
	h.app.NewProviderModel = func(state.ComposerModel) agent.Model { return rm }
	const sent = "@小狐 测试发送平滑滑到顶部留白处"
	call("bots.group.send", map[string]any{"id": gid, "text": sent}, nil)
	deadline := time.Now().Add(2 * time.Second)
	for rm.currentIdx() < 1 && time.Now().Before(deadline) {
		drainUpdatesBrief(h, 5*time.Millisecond)
		time.Sleep(1 * time.Millisecond)
	}
	drainUpdatesBrief(h, 30*time.Millisecond)
	h.tester.Frame()

	var samples []smoothFrameSample
	var shotFrames []*image.RGBA
	var shotNums []int
	prevY := 0.0
	firstWordFrame := -1
	capturedReplyFrame := false
	for f := 1; f <= 80; f++ {
		if f >= 19 {
			select {
			case rm.gate <- 10:
			default:
			}
			drainUpdatesBrief(h, 20*time.Millisecond)
		}
		h.tester.Frame()
		curY := groupScrollOffset(t, h, trackText, baseAnchorY)
		if math.IsNaN(curY) {
			curY = prevY
		}
		chars := 0
		replyVisible := false
		if h.tester.HasText("小狐第一句回复内容") {
			chars = len([]rune("小狐第一句回复内容"))
			if firstWordFrame < 0 {
				firstWordFrame = f
			}
			// GrowingReply 展开且淡入完成后正文完整可见（约开口后 8 帧 / 128ms）。
			replyVisible = f >= firstWordFrame+8
		}
		st := ""
		if h.tester.HasText(m.BotsJobRunning()) {
			st = m.BotsJobRunning()
		}
		samples = append(samples, smoothFrameSample{
			frame: f, tMs: f * 16, scrollY: curY, dy: curY - prevY,
			segChars: [4]int{chars}, segStatus: [4]string{st},
		})
		prevY = curY
		if shotDir != "" {
			if f == 1 || f == 4 || f == 8 || f == 16 {
				shotFrames = append(shotFrames, cloneSmoothRGBA(h.tester.Image()))
				shotNums = append(shotNums, f)
			} else if !capturedReplyFrame && replyVisible {
				capturedReplyFrame = true
				shotFrames = append(shotFrames, cloneSmoothRGBA(h.tester.Image()))
				shotNums = append(shotNums, f)
			}
		}
		if f >= 30 && capturedReplyFrame {
			break
		}
	}
	close(rm.gate)
	if firstWordFrame < 0 || (shotDir != "" && !capturedReplyFrame) {
		t.Fatalf("群聊发送后 80 帧内未拍到开口后的清晰正文：firstWordFrame=%d captured=%v", firstWordFrame, capturedReplyFrame)
	}
	if shotDir != "" {
		if !dark {
			dumpSmoothCSV(t, filepath.Join(shotDir, "send.csv"), samples)
			saveCropStripVertical(t, filepath.Join(shotDir, "send-light.png"), shotFrames, shotNums, 260, 88, 820, 400, false)
		} else {
			saveCropStripVertical(t, filepath.Join(shotDir, "send-dark.png"), shotFrames, shotNums, 260, 88, 820, 400, true)
		}
	}
	return samples, prevY
}

// TestBotsGroupSmoothSendGlideMatchesMain 验证发送新消息后画面 220ms 滑到位并与主对话逐帧差 <= 2pt。
func TestBotsGroupSmoothSendGlideMatchesMain(t *testing.T) {
	shotDir := strings.TrimSpace(os.Getenv("PLUME_SMOOTH_SHOT_DIR"))
	mainSamples := measureMainSendCurve(t, shotDir)
	t.Run("light", func(t *testing.T) {
		grpSamples, finalY := measureGroupSendScenario(t, false, shotDir)
		mainFinal := mainSamples[len(mainSamples)-1].scrollY
		// 主对话 ui.List 存在首帧估算行高修正偏移（非滑行曲线部分），取各自滑行段 f1..f16 归一化进度与群聊总长比对。
		mainStart := 0
		for mainStart < len(mainSamples) && mainSamples[mainStart].scrollY <= 0.5 {
			mainStart++
		}
		mainGlideSpan := mainFinal
		if mainStart+2 < len(mainSamples) {
			// 由 f2-f1 与 EasePlumeOut(32/220)-EasePlumeOut(16/220) 的比例精确分离主对话滑行段总长与预跳基线（0.5068-0.3025=0.2043）。
			d2 := mainSamples[mainStart+1].scrollY - mainSamples[mainStart].scrollY
			if d2 > 0 {
				mainGlideSpan = d2 / 0.2043
			}
		}
		mainBaseJump := mainFinal - mainGlideSpan
		grpStart := assertGlideSamples(t, "send-light", grpSamples)
		maxDiff := 0.0
		for i := 0; i < 16 && mainStart+i < len(mainSamples) && grpStart+i < len(grpSamples); i++ {
			mainNorm := max(0, min(1, (mainSamples[mainStart+i].scrollY-mainBaseJump)/mainGlideSpan))
			wantGrp := mainNorm * finalY
			d := math.Abs(grpSamples[grpStart+i].scrollY - wantGrp)
			if d > maxDiff {
				maxDiff = d
			}
			if d > 2.0 {
				t.Errorf("发新消息滚动曲线与主对话第 %d 帧差超过 2pt：group=%.2f mainScaled=%.2f diff=%.2f",
					i+1, grpSamples[grpStart+i].scrollY, wantGrp, d)
				break
			}
		}
		t.Logf("send-main final=%.2f (glideSpan=%.2f baseJump=%.2f) f1=%.2f f4=%.2f f8=%.2f f16=%.2f | send-group final=%.2f f1=%.2f f4=%.2f f8=%.2f f16=%.2f | maxCurveDiff=%.2fpt",
			mainFinal, mainGlideSpan, mainBaseJump, mainSamples[0].scrollY, mainSamples[3].scrollY, mainSamples[7].scrollY, mainSamples[15].scrollY,
			finalY, grpSamples[0].scrollY, grpSamples[3].scrollY, grpSamples[7].scrollY, grpSamples[15].scrollY, maxDiff)
	})
	if shotDir != "" {
		t.Run("dark", func(t *testing.T) {
			grpSamples, _ := measureGroupSendScenario(t, true, shotDir)
			assertGlideSamples(t, "send-dark", grpSamples)
		})
	}
	t.Run("short_chat_no_scroll", func(t *testing.T) {
		h, m, call, gid, _, _, waitUI := openScriptedBotsGroup(t, "短群不滚")
		h.tester.Resize(1080, 760)
		h.settle()
		sendScriptedTurn(t, h, m, call, gid, "@小狐 你好", "你好，很高兴认识你。", waitUI, "很高兴认识你")
		r0, ok := h.tester.Find("@小狐 你好")
		if !ok {
			t.Fatal("找不到首句")
		}
		h.model = &scriptedModel{next: make(chan string, 1)}
		h.model.next <- "内容仍然没填满整屏。"
		close(h.model.next)
		call("bots.group.send", map[string]any{"id": gid, "text": "@小狐 第二句"}, nil)
		for range 20 {
			h.tester.Advance(16 * time.Millisecond)
			h.tester.Frame()
			if r, ok := h.tester.Find("@小狐 你好"); ok && math.Abs(float64(r.Y-r0.Y)) > 1.0 {
				t.Fatalf("内容未填满前不应滚动：baseY=%.2f curY=%.2f", r0.Y, r.Y)
			}
		}
	})
}

// TestBotsGroupSmoothResendGlideAndVisible 验证编辑重发滑到位且全程任一帧都看得到编辑框或气泡。
func TestBotsGroupSmoothResendGlideAndVisible(t *testing.T) {
	shotDir := strings.TrimSpace(os.Getenv("PLUME_SMOOTH_SHOT_DIR"))
	h, m, call, gid, _, _, waitUI, _ := seedLongHistoryGroup(t, "编辑重发群", false, false, 10)
	// 先发送一轮长回复，让编辑框位于长回复上方。
	longReply := strings.Repeat("这是一段较长的旧回复，用来制造编辑重发时的高度落差。\n\n", 14) + "OLD-TAIL-END"
	sendScriptedTurn(t, h, m, call, gid, "@小狐 原问题文本", longReply, waitUI, "OLD-TAIL-END")
	// 往上滚到原问题可见并点击编辑。
	h.tester.Scroll(ui.Point{X: 600, Y: 360}, 0, -400)
	for range 6 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}
	origR, ok := h.tester.Find("@小狐 原问题文本")
	if !ok {
		t.Fatal("滚上去后找不到原问题")
	}
	h.tester.MoveTo(origR.Center())
	h.tester.Frame()
	var editBtn ui.AccessInfo
	for _, info := range h.tester.AccessAll() {
		if info.Role == ui.RoleButton && info.Name == m.BotsEditAgain() && info.Bounds.Y >= editBtn.Bounds.Y {
			editBtn = info
		}
	}
	if editBtn.Bounds.W == 0 {
		t.Fatal("找不到铅笔编辑按钮")
	}
	h.tester.ClickAt(editBtn.Bounds.Center())
	for range 12 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}
	trackText := "历史上第 10 轮提问记录"
	baseR, ok := h.tester.Find(trackText)
	if !ok {
		t.Fatal("找不到追踪历史文本")
	}
	baseAnchorY := float64(baseR.Y)

	rm := newPacedRelayModel([]string{"重发后的新回复首句。"})
	h.app.NewProviderModel = func(state.ComposerModel) agent.Model { return rm }
	h.tester.Key(0, ui.KeyEnter)

	var samples []smoothFrameSample
	var shotFrames []*image.RGBA
	var shotNums []int
	prevY := 0.0
	for f := 1; f <= 30; f++ {
		h.tester.Frame()
		drainUpdatesBrief(h, 10*time.Millisecond)
		// 任一帧必须能看到编辑框或气泡。
		_, hasEditor := h.tester.AccessByRole(ui.RoleTextField, m.ChatEditMessageLabel())
		hasBubble := h.tester.HasText("原问题文本")
		if !hasEditor && !hasBubble {
			t.Errorf("编辑重发第 %d 帧既看不到编辑框也看不到气泡", f)
		}
		curY := groupScrollOffset(t, h, trackText, baseAnchorY)
		if math.IsNaN(curY) {
			curY = prevY
		}
		samples = append(samples, smoothFrameSample{frame: f, tMs: f * 16, scrollY: curY, dy: curY - prevY})
		prevY = curY
		if shotDir != "" && (f == 1 || f == 4 || f == 8 || f == 16) {
			shotFrames = append(shotFrames, cloneSmoothRGBA(h.tester.Image()))
			shotNums = append(shotNums, f)
		}
	}
	close(rm.gate)
	if shotDir != "" {
		dumpSmoothCSV(t, filepath.Join(shotDir, "resend.csv"), samples)
		if len(shotFrames) > 0 {
			saveCropStripVertical(t, filepath.Join(shotDir, "resend-light.png"), shotFrames, shotNums, 260, 60, 820, 320, false)
		}
	}
	t.Logf("resend: f1=%.2f f4=%.2f f8=%.2f f16=%.2f final=%.2f",
		samples[0].scrollY, samples[3].scrollY, samples[7].scrollY, samples[15].scrollY, samples[len(samples)-1].scrollY)
	assertGlideSamples(t, "resend", samples)
}

// TestBotsGroupSmoothSendInterruptSecondAndReduced 验证滑动途中用户滚动停下、途中又发一条平滑插入、减少动效直达。
func TestBotsGroupSmoothSendInterruptSecondAndReduced(t *testing.T) {
	t.Run("interrupt_by_scroll", func(t *testing.T) {
		h, _, call, gid, _, _, waitUI, _ := seedLongHistoryGroup(t, "打断滑行群", false, false, 10)
		trackText := "历史上第 10 轮提问记录"
		baseR, _ := h.tester.Find(trackText)
		baseAnchorY := float64(baseR.Y)
		rm := newPacedRelayModel([]string{"打断测试回复。"})
		h.app.NewProviderModel = func(state.ComposerModel) agent.Model { return rm }
		call("bots.group.send", map[string]any{"id": gid, "text": "@小狐 触发滑行"}, nil)
		waitUI("滑行开始", func() bool { return rm.currentIdx() >= 1 })
		for range 3 {
			h.tester.Advance(16 * time.Millisecond)
			h.tester.Frame()
		}
		h.tester.Scroll(ui.Point{X: 600, Y: 360}, 0, -140)
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
		stoppedY := groupScrollOffset(t, h, trackText, baseAnchorY)
		for range 15 {
			h.tester.Advance(16 * time.Millisecond)
			h.tester.Frame()
		}
		close(rm.gate)
		afterY := groupScrollOffset(t, h, trackText, baseAnchorY)
		if math.IsNaN(stoppedY) || math.IsNaN(afterY) || afterY > stoppedY+4 {
			t.Fatalf("滑动途中用户滚动后不应拉回：stopped=%.2f after=%.2f", stoppedY, afterY)
		}
	})

	t.Run("second_send_during_glide", func(t *testing.T) {
		h, _, call, gid, _, _, _, _ := seedLongHistoryGroup(t, "滑行期连发群", false, false, 10)
		trackText := "历史上第 10 轮提问记录"
		baseR, ok := h.tester.Find(trackText)
		if !ok {
			t.Fatalf("找不到追踪历史文本 %q", trackText)
		}
		baseAnchorY := float64(baseR.Y)
		rm := newPacedRelayModel([]string{"第一轮回复。", "第二轮回复。"})
		h.app.NewProviderModel = func(state.ComposerModel) agent.Model { return rm }
		const firstQ = "@小狐 滑行第一条消息"
		const secondQ = "@小狐 滑行途中第二条"
		call("bots.group.send", map[string]any{"id": gid, "text": firstQ}, nil)
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			drainUpdatesBrief(h, 4*time.Millisecond)
			h.tester.Frame()
			if _, ok := h.tester.Find(firstQ); ok {
				break
			}
			time.Sleep(1 * time.Millisecond)
		}
		// 第 1 条刚挂载且仍在 220ms 滑行前段时，立即发出第 2 条（可能早于异步 refreshConv 返回 rounds）。
		call("bots.group.send", map[string]any{"id": gid, "text": secondQ}, nil)

		var samples []smoothFrameSample
		prevY := groupScrollOffset(t, h, trackText, baseAnchorY)
		if math.IsNaN(prevY) {
			prevY = 0
		}
		sawSecond := false
		for f := 1; f <= 30; f++ {
			drainUpdatesBrief(h, 6*time.Millisecond)
			h.tester.Frame()
			img := h.tester.Image()
			curY := groupScrollOffset(t, h, trackText, baseAnchorY)
			if math.IsNaN(curY) {
				curY = prevY
			}
			samples = append(samples, smoothFrameSample{frame: f, tMs: f * 16, scrollY: curY, dy: curY - prevY})
			prevY = curY
			r1, ok1 := h.tester.Find(firstQ)
			r2, ok2 := h.tester.Find(secondQ)
			if ok2 {
				rect2 := image.Rect(int(r2.X)-2, int(r2.Y)-2, int(r2.X+r2.W)+2, int(r2.Y+r2.H)+2)
				ink2 := countInkPixels(img, rect2)
				if ink2 > 0 {
					sawSecond = true
					if !ok1 {
						t.Errorf("第 %d 帧第 2 条已显示但找不到第 1 条气泡", f)
					} else {
						rect1 := image.Rect(int(r1.X)-2, int(r1.Y)-2, int(r1.X+r1.W)+2, int(r1.Y+r1.H)+2)
						if ink1 := countInkPixels(img, rect1); ink1 <= 0 {
							t.Errorf("第 %d 帧显隐倒挂：下方第 2 条可见（ink=%d），上方第 1 条却隐身（ink=%d）", f, ink2, ink1)
						}
					}
				}
			}
		}
		close(rm.gate)
		if !sawSecond {
			t.Fatal("未观察到滑行途中发出的第 2 条气泡")
		}
		assertGlideSamples(t, "second-send-during-glide", samples)
	})

	t.Run("reduced_motion_instant", func(t *testing.T) {
		h, _, call, gid, _, _, waitUI, _ := seedLongHistoryGroup(t, "减少动效发送群", false, true, 10)
		trackText := "历史上第 10 轮提问记录"
		baseR, _ := h.tester.Find(trackText)
		baseAnchorY := float64(baseR.Y)
		rm := newPacedRelayModel([]string{"减少动效回复。"})
		h.app.NewProviderModel = func(state.ComposerModel) agent.Model { return rm }
		call("bots.group.send", map[string]any{"id": gid, "text": "@小狐 减少动效发送"}, nil)
		waitUI("减少动效触发", func() bool { return rm.currentIdx() >= 1 })
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
		y1 := groupScrollOffset(t, h, trackText, baseAnchorY)
		for range 16 {
			h.tester.Advance(16 * time.Millisecond)
			h.tester.Frame()
		}
		close(rm.gate)
		yEnd := groupScrollOffset(t, h, trackText, baseAnchorY)
		if math.IsNaN(y1) || math.IsNaN(yEnd) || math.Abs(yEnd-y1) > 1.0 {
			t.Fatalf("减少动效发送应首帧直达终点：y1=%.2f yEnd=%.2f", y1, yEnd)
		}
	})
}

// TestBotsGroupSmoothInlineEditNoJitter 验证打开和取消编辑框时首帧即最终高度（<=0.5pt），过渡约 160ms 单帧 <= 12pt 且文字不空。
func TestBotsGroupSmoothInlineEditNoJitter(t *testing.T) {
	shotDir := strings.TrimSpace(os.Getenv("PLUME_SMOOTH_SHOT_DIR"))
	runCase := func(t *testing.T, dark bool) {
		h, m, call, gid, _, _, waitUI := openScriptedBotsGroup(t, "编辑不抖群")
		h.tester.Resize(1080, 760)
		src := mygo.ThemeLight
		if dark {
			src = mygo.ThemeDark
		}
		appearancehost.SetThemeSource(&h.app.App, &h.app.appearanceHost, src)
		h.tester.SetDark(dark)
		h.notifyAll()
		h.settle()
		const q = "@小狐 这是一段两行左右的测试文字，用来验证原地打开编辑框时首帧高度准确不跳动。"
		sendScriptedTurn(t, h, m, call, gid, q, "第一轮简短回复。", waitUI, "第一轮简短回复")
		sendScriptedTurn(t, h, m, call, gid, "@小狐 垫底问题", "垫底回复用于观察下方位移。", waitUI, "垫底回复用于观察下方位移")
		// 编辑最后一条 3 行消息（含自动折行），真实触发编辑框首帧错高与高度过渡。
		const targetQ = "@小狐 这是第一行稍长的测试问题说明文本。\n第二行补充更多上下文细节用于检查多行高度。\n第三行确认打开和取消都很顺滑。"
		sendScriptedTurn(t, h, m, call, gid, targetQ, "收到。", waitUI, "收到。")

		findEdH := func() (float32, bool) {
			info, ok := h.tester.AccessByRole(ui.RoleTextField, m.ChatEditMessageLabel())
			if !ok {
				return 0, false
			}
			return info.Bounds.H, true
		}
		hasTargetText := func() bool {
			for _, a := range h.tester.AccessAll() {
				if strings.Contains(a.Name, "第三行确认打开和取消都很顺滑。") || strings.Contains(a.Value, "第三行确认打开和取消都很顺滑。") {
					return true
				}
			}
			return h.tester.HasText("第三行确认打开和取消都很顺滑。")
		}
		origR, ok := h.tester.Find("第三行确认打开和取消都很顺滑。")
		if !ok {
			origR, ok = h.tester.Find(targetQ)
		}
		if !ok {
			t.Fatalf("找不到待编辑消息，texts=%q", h.tester.Texts())
		}
		h.tester.MoveTo(origR.Center())
		h.tester.Frame()
		var editBtn ui.AccessInfo
		for _, info := range h.tester.AccessAll() {
			if info.Role == ui.RoleButton && info.Name == m.BotsEditAgain() && info.Bounds.Y >= editBtn.Bounds.Y {
				editBtn = info
			}
		}
		baseReplyY := float32(0)
		if rr, ok := h.tester.Find("收到。"); ok {
			baseReplyY = rr.Y
		}
		h.tester.ClickAt(editBtn.Bounds.Center())

		var heights []float32
		var replyYs []float32
		var samples []smoothFrameSample
		var shotFrames []*image.RGBA
		var shotNums []int
		for f := 1; f <= 16; f++ {
			if f > 1 {
				h.tester.Frame()
			}
			edH, hasEd := findEdH()
			if !hasEd {
				t.Errorf("打开编辑第 %d 帧编辑框不可见", f)
			}
			heights = append(heights, edH)
			ry := float32(0)
			if rr, ok := h.tester.Find("收到。"); ok {
				ry = rr.Y
			}
			replyYs = append(replyYs, ry)
			dy := 0.0
			if f > 1 {
				dy = float64(ry - replyYs[f-2])
			} else if baseReplyY > 0 {
				dy = float64(ry - baseReplyY)
			}
			samples = append(samples, smoothFrameSample{frame: f, tMs: f * 16, scrollY: float64(ry), dy: dy})
			if !hasTargetText() {
				t.Errorf("打开编辑第 %d 帧看不到那段文字", f)
			}
			if shotDir != "" && (f == 1 || f == 2 || f == 5 || f == 10) {
				shotFrames = append(shotFrames, cloneSmoothRGBA(h.tester.Image()))
				shotNums = append(shotNums, f)
			}
		}
		if len(heights) >= 2 && math.Abs(float64(heights[1]-heights[0])) > 0.5 {
			t.Errorf("编辑框首帧高度不是最终高度：f1=%.2f f2=%.2f diff=%.2f", heights[0], heights[1], heights[1]-heights[0])
		}
		if len(heights) >= 10 && math.Abs(float64(heights[len(heights)-1]-heights[0])) > 0.5 {
			t.Errorf("编辑框首帧与终帧高度差超过 0.5pt：f1=%.2f f16=%.2f", heights[0], heights[len(heights)-1])
		}
		if baseReplyY > 0 && len(replyYs) > 0 {
			if d := math.Abs(float64(replyYs[0] - baseReplyY)); d > 12.0 {
				t.Errorf("打开编辑第 1 帧下方内容单帧位移超过 12pt：%.2f -> %.2f (diff=%.2f)", baseReplyY, replyYs[0], d)
			}
		}
		for i := 1; i < len(replyYs); i++ {
			if d := math.Abs(float64(replyYs[i] - replyYs[i-1])); d > 12.0 {
				t.Errorf("打开编辑第 %d 帧下方内容单帧位移超过 12pt：%.2f -> %.2f (diff=%.2f)", i+1, replyYs[i-1], replyYs[i], d)
			}
		}
		// 取消编辑
		cancelBaseY := replyYs[len(replyYs)-1]
		h.tester.Key(0, ui.KeyEscape)
		var cancelYs []float32
		for f := 1; f <= 16; f++ {
			if f > 1 {
				h.tester.Frame()
			}
			if !hasTargetText() {
				t.Errorf("取消编辑第 %d 帧看不到那段文字", f)
			}
			ry := float32(0)
			if rr, ok := h.tester.Find("收到。"); ok {
				ry = rr.Y
			}
			cancelYs = append(cancelYs, ry)
			prev := cancelBaseY
			if f > 1 {
				prev = cancelYs[f-2]
			}
			if d := math.Abs(float64(ry - prev)); d > 12.0 {
				t.Errorf("取消编辑第 %d 帧下方内容单帧位移超过 12pt：%.2f -> %.2f (diff=%.2f)", f, prev, ry, d)
			}
		}
		if shotDir != "" {
			if !dark {
				dumpSmoothCSV(t, filepath.Join(shotDir, "edit.csv"), samples)
				saveCropStripVertical(t, filepath.Join(shotDir, "edit-light.png"), shotFrames, shotNums, 260, 120, 820, 260, false)
			} else {
				saveCropStripVertical(t, filepath.Join(shotDir, "edit-dark.png"), shotFrames, shotNums, 260, 120, 820, 260, true)
			}
		}
		t.Logf("edit-%s: h=[%.1f, %.1f, %.1f, ..., %.1f] openDy0=%.1f", map[bool]string{false: "light", true: "dark"}[dark], heights[0], heights[1], heights[2], heights[len(heights)-1], replyYs[0]-baseReplyY)
	}
	t.Run("light", func(t *testing.T) { runCase(t, false) })
	if shotDir != "" {
		t.Run("dark", func(t *testing.T) { runCase(t, true) })
	}
}

func countInkPixels(img *image.RGBA, rect image.Rectangle) int {
	cl := rect.Intersect(img.Bounds())
	if cl.Empty() {
		return 0
	}
	bgR, bgG, bgB, _ := img.At(min(img.Bounds().Max.X-2, cl.Max.X+16), cl.Min.Y+cl.Dy()/2).RGBA()
	ink := 0
	for y := cl.Min.Y; y < cl.Max.Y; y++ {
		for x := cl.Min.X; x < cl.Max.X; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			d := max(absInt8Diff(r, bgR), max(absInt8Diff(g, bgG), absInt8Diff(b, bgB)))
			if d > 12 {
				ink++
			}
		}
	}
	return ink
}

// TestBotsGroupSmoothWaitStatusGlideAndSwap 验证「回复中」扫光走动、「等着接话→回复中」任一帧都有字、
// 头像名字不动、减少动效静止且说完后不留空转循环。
func TestBotsGroupSmoothWaitStatusGlideAndSwap(t *testing.T) {
	shotDir := strings.TrimSpace(os.Getenv("PLUME_SMOOTH_SHOT_DIR"))
	runCase := func(t *testing.T, dark bool) {
		h, m, call, gid, _, _, waitUI := openScriptedBotsGroup(t, "等首字扫光群")
		h.tester.Resize(1080, 760)
		src := mygo.ThemeLight
		if dark {
			src = mygo.ThemeDark
		}
		appearancehost.SetThemeSource(&h.app.App, &h.app.appearanceHost, src)
		h.tester.SetDark(dark)
		h.notifyAll()
		h.settle()

		rm := newPacedRelayModel([]string{buildShortRelayScript("狐一", "第一段", 8), buildShortRelayScript("猫二", "第二段", 8)})
		h.app.NewProviderModel = func(state.ComposerModel) agent.Model { return rm }
		call("bots.group.send", map[string]any{"id": gid, "text": "@小狐 @小猫 接力"}, nil)
		waitUI("小狐开跑", func() bool { return rm.currentIdx() >= 1 })
		// 先推进 8 帧让 userBubble 与小狐段首 StartFromZero 排版停稳，确保 statusRect 精确框住「回复中」文字。
		for range 8 {
			h.tester.Frame()
		}

		// 1. 取小狐「回复中」扫光走过的 3 帧（覆盖完整 1.8s 周期挑选最显著变化）。
		var statusRect image.Rectangle
		var runFrames []*image.RGBA
		var runNums []int
		for _, acc := range h.tester.AccessAll() {
			if acc.Bounds.X > 260 && acc.Name == m.BotsJobRunning() {
				statusRect = image.Rect(int(acc.Bounds.X)-2, int(acc.Bounds.Y)-2, int(acc.Bounds.X+acc.Bounds.W)+8, int(acc.Bounds.Y+acc.Bounds.H)+2)
				break
			}
		}
		if statusRect.Empty() {
			t.Fatal("找不到「回复中」状态文字")
		}
		if ink := countInkPixels(h.tester.Image(), statusRect); ink <= 0 {
			t.Fatalf("「回复中」状态区域停稳后无墨水像素：rect=%v ink=%d", statusRect, ink)
		}
		// 覆盖完整 1.8s 扫光周期（10×12 帧），挑选亮度变化最显著的连续 3 帧，避免起始相位落入暗区偶发失败。
		var sampled []*image.RGBA
		var sampledNums []int
		for i := range 10 {
			for range 12 {
				h.tester.Frame()
			}
			sampled = append(sampled, cloneSmoothRGBA(h.tester.Image()))
			sampledNums = append(sampledNums, (i+1)*12)
		}
		bestIdx, bestDiff := 0, -1
		for i := 0; i+2 < len(sampled); i++ {
			d := max(maxPixelDiff(sampled[i], sampled[i+1], statusRect), maxPixelDiff(sampled[i+1], sampled[i+2], statusRect))
			if d > bestDiff {
				bestDiff, bestIdx = d, i
			}
		}
		runFrames = sampled[bestIdx : bestIdx+3]
		runNums = sampledNums[bestIdx : bestIdx+3]
		if bestDiff < 12 {
			t.Errorf("「回复中」状态文字扫光没有动静（1.8s 周期最大像素差 %d < 12）", bestDiff)
		}

		// 1.5 验证「等着接话」保持静止（无扫光）。
		var waitRect image.Rectangle
		for _, acc := range h.tester.AccessAll() {
			if acc.Bounds.X > 260 && acc.Name == m.BotsWaitingToReply() {
				waitRect = image.Rect(int(acc.Bounds.X)-2, int(acc.Bounds.Y)-2, int(acc.Bounds.X+acc.Bounds.W)+8, int(acc.Bounds.Y+acc.Bounds.H)+2)
				break
			}
		}
		if !waitRect.Empty() {
			wImg0 := cloneSmoothRGBA(h.tester.Image())
			for range 12 {
				h.tester.Frame()
			}
			wImg1 := cloneSmoothRGBA(h.tester.Image())
			if d := maxPixelDiff(wImg0, wImg1, waitRect); d > 2 {
				t.Errorf("「等着接话」应保持静止无扫光：maxPixelDiff=%d", d)
			}
		}

		// 2. 放完小狐，逐帧抓小猫「等着接话 → 回复中」切换前后各 1 帧并按像素判断任一帧都有字。
		var catRect image.Rectangle
		var swapFrames []*image.RGBA
		var swapNums []int
		var prevImg *image.RGBA
		prevWaiting := false
		sawSwap := false
		prevCatNameX, prevCatNameY := float32(-1), float32(-1)
		prevCatStatusY := float32(-1)
		for f := 1; f <= 160; f++ {
			select {
			case rm.gate <- 10:
			default:
			}
			drainUpdatesBrief(h, 8*time.Millisecond)
			h.tester.Frame()
			img := cloneSmoothRGBA(h.tester.Image())

			curWaiting := false
			curCatRunning := false
			curCatNameX, curCatNameY := float32(-1), float32(-1)
			curCatStatusY := float32(-1)
			for _, acc := range h.tester.AccessAll() {
				if acc.Bounds.X <= 260 {
					continue
				}
				if acc.Name == "小猫" {
					curCatNameX, curCatNameY = acc.Bounds.X, acc.Bounds.Y
				}
				if acc.Name == m.BotsWaitingToReply() {
					curWaiting = true
					curCatStatusY = acc.Bounds.Y
					catRect = image.Rect(int(acc.Bounds.X)-2, int(acc.Bounds.Y)-2, int(acc.Bounds.X+acc.Bounds.W)+8, int(acc.Bounds.Y+acc.Bounds.H)+2)
				}
				if curCatNameY >= 0 && acc.Name == m.BotsJobRunning() && math.Abs(float64(acc.Bounds.Y-curCatNameY)) <= 8 {
					curCatRunning = true
					curCatStatusY = acc.Bounds.Y
				}
			}
			if prevWaiting && !curWaiting && curCatRunning && !sawSwap {
				sawSwap = true
				if prevCatNameX >= 0 && curCatNameX >= 0 {
					dx := math.Abs(float64(curCatNameX - prevCatNameX))
					dy := math.Abs(float64(curCatNameY - prevCatNameY))
					relPrev := prevCatStatusY - prevCatNameY
					relCur := curCatStatusY - curCatNameY
					relDiff := math.Abs(float64(relCur - relPrev))
					t.Logf("swap f=%d: catName=(%.2f,%.2f)->(%.2f,%.2f) dx=%.2f dy=%.2f statusRel=%.2f->%.2f",
						f, prevCatNameX, prevCatNameY, curCatNameX, curCatNameY, dx, dy, relPrev, relCur)
					if dx > 0.5 || relDiff > 0.5 || dy > 1.0 {
						t.Errorf("切换瞬间小猫名字或状态偏移过大：prev=(%.2f,%.2f) cur=(%.2f,%.2f) relDiff=%.2f",
							prevCatNameX, prevCatNameY, curCatNameX, curCatNameY, relDiff)
					}
				}
				swapFrames = append(swapFrames, prevImg, img)
				swapNums = append(swapNums, f-1, f)
				if ink := countInkPixels(img, catRect); ink <= 0 {
					t.Errorf("「等着接话 → 回复中」切换帧 #%d 像素为空（ink=0, rect=%v）", f, catRect)
				}
				// 再抓后 1 帧。
				h.tester.Frame()
				nextImg := cloneSmoothRGBA(h.tester.Image())
				swapFrames = append(swapFrames, nextImg)
				swapNums = append(swapNums, f+1)
				if ink := countInkPixels(nextImg, catRect); ink <= 0 {
					t.Errorf("「等着接话 → 回复中」切换后 1 帧像素为空（ink=0）")
				}
				break
			}
			prevWaiting = curWaiting
			prevCatNameX, prevCatNameY = curCatNameX, curCatNameY
			prevCatStatusY = curCatStatusY
			prevImg = img
		}
		close(rm.gate)
		if !sawSwap {
			t.Fatal("未抓到小猫「等着接话 → 回复中」切换瞬间")
		}
		// 3. 等整轮说完变成时间后，连续 12 帧确认状态位置不再扫光空转。
		waitUI("全部回复完成", func() bool {
			for _, acc := range h.tester.AccessAll() {
				if acc.Bounds.X > 260 && (acc.Name == m.BotsJobRunning() || acc.Name == m.BotsWaitingToReply()) {
					return false
				}
			}
			return true
		})
		for range 8 {
			h.tester.Frame()
		}
		doneImg0 := cloneSmoothRGBA(h.tester.Image())
		for range 12 {
			h.tester.Frame()
		}
		doneImg1 := cloneSmoothRGBA(h.tester.Image())
		if d := maxPixelDiff(doneImg0, doneImg1, catRect); d > 1 {
			t.Errorf("说完后状态区域仍发生像素变化（扫光未停）：maxPixelDiff=%d", d)
		}
		if shotDir != "" {
			all := append(runFrames, swapFrames...)
			nums := append(runNums, swapNums...)
			name := "wait-light.png"
			if dark {
				name = "wait-dark.png"
			}
			cropY := max(0, min(statusRect.Min.Y, catRect.Min.Y)-24)
			cropH := max(140, min(760-cropY, max(statusRect.Max.Y, catRect.Max.Y)-cropY+28))
			saveCropStripVertical(t, filepath.Join(shotDir, name), all, nums, 260, cropY, 620, cropH, dark)
		}
	}
	t.Run("light", func(t *testing.T) { runCase(t, false) })
	if shotDir != "" {
		t.Run("dark", func(t *testing.T) { runCase(t, true) })
	}
	t.Run("reduced_motion", func(t *testing.T) {
		h, m, call, gid, _, _, waitUI := openScriptedBotsGroup(t, "减少动效扫光群")
		h.tester.Resize(1080, 760)
		h.tester.SetPreferences(ui.Preferences{ReduceMotion: true})
		h.notifyAll()
		h.settle()
		rm := newPacedRelayModel([]string{buildShortRelayScript("狐一", "短答", 4)})
		h.app.NewProviderModel = func(state.ComposerModel) agent.Model { return rm }
		call("bots.group.send", map[string]any{"id": gid, "text": "@小狐 你好"}, nil)
		waitUI("小狐开跑", func() bool { return rm.currentIdx() >= 1 })
		var statusRect image.Rectangle
		for _, acc := range h.tester.AccessAll() {
			if acc.Bounds.X > 260 && acc.Name == m.BotsJobRunning() {
				statusRect = image.Rect(int(acc.Bounds.X)-2, int(acc.Bounds.Y)-2, int(acc.Bounds.X+acc.Bounds.W)+8, int(acc.Bounds.Y+acc.Bounds.H)+2)
				break
			}
		}
		if statusRect.Empty() {
			t.Fatal("找不到「回复中」")
		}
		img0 := cloneSmoothRGBA(h.tester.Image())
		for range 12 {
			h.tester.Frame()
		}
		img1 := cloneSmoothRGBA(h.tester.Image())
		close(rm.gate)
		if d := maxPixelDiff(img0, img1, statusRect); d > 1 {
			t.Errorf("减少动效时「回复中」不应扫光：maxPixelDiff=%d", d)
		}
	})
}
