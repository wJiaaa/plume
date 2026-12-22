// bots_group_smooth_test.go 在真实壳与真实 plume.bots 插件下逐帧脚本化两位拍档接力 4 次（400 字/秒），
// 记录滚动量、每段头部与正文显示字数、并发出字与缺失帧数，并与同内容主对话对照及导出连续 8 帧对比条。
// 后续修复提交会把默认模式切为严格验收断言；测量布局耗时时包含 200 条历史消息并发流式场景。
package shell

import (
	"context"
	"encoding/csv"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"

	"plume/internal/app/shell/appearancehost"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

type smoothModelFunc func(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error)

func (f smoothModelFunc) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return f(ctx, history, onText)
}

// pacedRelayModel 按测试推进的 16ms 帧节拍确定性地吐出预设多段回复，避免 wall-clock 抖动。
type pacedRelayModel struct {
	mu      sync.Mutex
	scripts []string
	idx     int
	gate    chan int
	done    chan struct{}
	onStart func(idx int, history []llm.Message)
}

func newPacedRelayModel(scripts []string) *pacedRelayModel {
	return &pacedRelayModel{
		scripts: scripts,
		gate:    make(chan int, 16),
		done:    make(chan struct{}),
	}
}

func (m *pacedRelayModel) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	m.mu.Lock()
	if m.idx >= len(m.scripts) {
		m.mu.Unlock()
		return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopDone, Timestamp: time.Now().UnixMilli()}, nil
	}
	myIdx := m.idx
	script := m.scripts[myIdx]
	m.idx++
	cb := m.onStart
	m.mu.Unlock()
	if cb != nil {
		cb(myIdx, history)
	}
	runes := []rune(script)
	sent := 0
	var b strings.Builder
	for sent < len(runes) {
		select {
		case <-ctx.Done():
			return llm.Message{
				Role:       llm.RoleAssistant,
				Content:    []llm.Content{{Type: "text", Text: b.String()}},
				StopReason: llm.StopAborted,
				Timestamp:  time.Now().UnixMilli(),
			}, nil
		case step, ok := <-m.gate:
			if !ok {
				return llm.Message{
					Role:       llm.RoleAssistant,
					Content:    []llm.Content{{Type: "text", Text: b.String()}},
					StopReason: llm.StopDone,
					Timestamp:  time.Now().UnixMilli(),
				}, nil
			}
			end := min(len(runes), sent+step)
			if end > sent {
				chunk := string(runes[sent:end])
				sent = end
				b.WriteString(chunk)
				onText(chunk)
			}
		}
	}
	return llm.Message{
		Role:       llm.RoleAssistant,
		Content:    []llm.Content{{Type: "text", Text: b.String()}},
		StopReason: llm.StopDone,
		Timestamp:  time.Now().UnixMilli(),
	}, nil
}

func (m *pacedRelayModel) currentIdx() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.idx
}

// buildRelayScripts 生成 4 段自编虚构接力回复（每段 34 行短句，带段标以便逐帧精确统计字数与行数）。
func buildRelayScripts() ([]string, []string) {
	prefixes := []string{"狐一", "猫一", "狐二", "猫二"}
	topics := []string{
		"先核对周末去南山步道的装备清单，每行写一项提醒。",
		"收到装备清单，接着补一份出发时间和集合点安排。",
		"集合时间没问题，我把沿途补给和休息点拆开列出来。",
		"补给方案很稳，最后补充下撤路线和雨天备选计划。",
	}
	tails := []string{
		"@小猫 请接上出发和集合安排。",
		"@小狐 请补上补给和休息点。",
		"@小猫 请收尾下撤和备选方案。",
		"全部清单确认完毕，明早按点出发。",
	}
	items := []string{
		"带一只五十升双肩背包", "检查鞋底花纹是否磨损", "备两双美利奴羊毛厚袜",
		"装一升半温热淡盐水", "放两瓶电解质补充饮料", "带上轻薄防风冲锋外套",
		"塞一件折叠应急保温毯", "检查头灯电池是否满电", "多装两节备用五号电池",
		"带一支哨子以备联络用", "放两包咸味坚果能量棒", "切好两份苹果片密封好",
		"准备全麦面包与花生酱", "带少量纸巾和湿巾小包", "套上防雨背包罩收侧袋",
		"装一支轻便伸缩登山杖", "提前下载离线山径地图", "给手机充到百分之百电",
		"带上便携两万毫安电源", "装一根短款防折充电线", "放一小盒创可贴和纱布",
		"带一支舒缓蚊虫叮咬膏", "备一顶宽檐透气遮阳帽", "别忘带防紫外线墨镜盒",
		"装一支小型便携垃圾袋", "确认公交首班车发车点", "检查下山末班车时刻表",
		"留好一名山外联系人号", "核对当日早晚气温变化", "留意午后局部阵风提醒",
		"约定每走一小时休五分", "到观景平台统一核人数", "保持前后可见间距前行",
		"太阳落山前务必抵出口",
	}
	scripts := make([]string, 4)
	for i := range 4 {
		var b strings.Builder
		fmt.Fprintf(&b, "%s：%s\n\n", prefixes[i], topics[i])
		for li, item := range items {
			fmt.Fprintf(&b, "- [%s-%02d] %s\n", prefixes[i], li+1, item)
		}
		fmt.Fprintf(&b, "\n%s", tails[i])
		scripts[i] = b.String()
	}
	return scripts, prefixes
}

type smoothFrameSample struct {
	frame       int
	tMs         int
	scrollY     float64
	dy          float64
	segChars    [4]int
	segLines    [4]int
	segContentY [4]float64
	segPresent  [4]bool
	segStatus   [4]string
}

type smoothSummary struct {
	label          string
	frames         int
	maxDy          float64
	drops          int
	maxDrop        float64
	missingFrames  int
	dualGrowFrames int
	maxNewLines    int
	maxAvatarDrift float64
}

var clockTextRe = regexp.MustCompile(`^\d{2}:\d{2}$`)

func drainUpdatesBrief(h *harness, wait time.Duration) {
	deadline := time.Now().Add(wait)
	for {
		drained := false
		for {
			select {
			case fn := <-h.updates:
				fn()
				drained = true
			default:
				goto check
			}
		}
	check:
		if drained || time.Now().After(deadline) {
			return
		}
		time.Sleep(1 * time.Millisecond)
	}
}

func cloneSmoothRGBA(src *image.RGBA) *image.RGBA {
	if src == nil {
		return nil
	}
	dst := image.NewRGBA(src.Bounds())
	draw.Draw(dst, dst.Bounds(), src, src.Bounds().Min, draw.Src)
	return dst
}

func saveFrameStrip(t *testing.T, outPath string, frames []*image.RGBA, frameNums []int) {
	t.Helper()
	if len(frames) == 0 {
		return
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		t.Fatal(err)
	}
	const cols = 4
	rows := (len(frames) + cols - 1) / cols
	tw, th := frames[0].Bounds().Dx(), frames[0].Bounds().Dy()
	// 缩小至半尺寸便于横向 4 格清晰查看。
	cw, ch := tw/2, th/2
	sheet := image.NewRGBA(image.Rect(0, 0, cols*cw, rows*ch))
	draw.Draw(sheet, sheet.Bounds(), &image.Uniform{color.RGBA{220, 224, 230, 255}}, image.Point{}, draw.Src)
	for i, img := range frames {
		if img == nil {
			continue
		}
		col, row := i%cols, i/cols
		ox, oy := col*cw, row*ch
		// 简单 2x 采样缩小。
		for y := 0; y < ch-2; y++ {
			for x := 0; x < cw-2; x++ {
				sx, sy := x*2, y*2
				sheet.SetRGBA(ox+x+1, oy+y+1, img.RGBAAt(sx, sy))
			}
		}
		// 左上角标帧号和时间。
		label := fmt.Sprintf("#%d %.2fs", frameNums[i], float64(frameNums[i]*16)/1000.0)
		labelRect := image.Rect(ox+4, oy+4, ox+4+len(label)*7+8, oy+22)
		draw.Draw(sheet, labelRect, &image.Uniform{color.RGBA{255, 255, 255, 235}}, image.Point{}, draw.Src)
		d := &font.Drawer{
			Dst:  sheet,
			Src:  &image.Uniform{color.RGBA{200, 30, 30, 255}},
			Face: basicfont.Face7x13,
			Dot:  fixed.P(ox+8, oy+17),
		}
		d.DrawString(label)
	}
	f, err := os.Create(outPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, sheet); err != nil {
		t.Fatal(err)
	}
}

func summarizeSamples(label string, samples []smoothFrameSample) smoothSummary {
	sum := smoothSummary{label: label, frames: len(samples)}
	var firstSeen [4]bool
	var baseContentY [4]float64
	var hasBaseY [4]bool
	var maxSeenLine [4]int
	for i, s := range samples {
		if i > 0 {
			if s.dy > sum.maxDy {
				sum.maxDy = s.dy
			}
			if s.dy < -1.0 {
				sum.drops++
				if s.dy < sum.maxDrop {
					sum.maxDrop = s.dy
				}
			}
			growing := 0
			newLines := 0
			for seg := range 4 {
				if s.segChars[seg] > samples[i-1].segChars[seg] {
					growing++
				}
				if s.segLines[seg] > maxSeenLine[seg] {
					newLines += s.segLines[seg] - maxSeenLine[seg]
					maxSeenLine[seg] = s.segLines[seg]
				}
			}
			if growing >= 2 {
				sum.dualGrowFrames++
			}
			if newLines > sum.maxNewLines {
				sum.maxNewLines = newLines
			}
		} else {
			for seg := range 4 {
				maxSeenLine[seg] = s.segLines[seg]
			}
		}
		for seg := range 4 {
			if s.segPresent[seg] {
				firstSeen[seg] = true
				if !hasBaseY[seg] {
					hasBaseY[seg] = true
					baseContentY[seg] = s.segContentY[seg]
				} else if d := math.Abs(s.segContentY[seg] - baseContentY[seg]); d > sum.maxAvatarDrift {
					sum.maxAvatarDrift = d
				}
			} else if firstSeen[seg] {
				sum.missingFrames++
			}
		}
	}
	return sum
}

func measureMainChatSmooth(t *testing.T, scripts, prefixes []string) (smoothSummary, []smoothFrameSample) {
	t.Helper()
	h := newHarness(t)
	h.tester.Resize(1080, 760)
	h.settle()
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
	h.settle()

	// 主对话会把首个 LLM 调用兼用于自动生成会话标题；按提示过滤，避免标题请求抢走正文脚本。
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
	titleSafeModel := func(inner agent.Model) agent.Model {
		return smoothModelFunc(func(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
			if isTitleReq(history) {
				return llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "登山安排"}}, StopReason: llm.StopDone, Timestamp: time.Now().UnixMilli()}, nil
			}
			return inner.Stream(ctx, history, onText)
		})
	}

	// 先发一段背景轮次撑出顶部锚点。
	const bgUser = "先开个头，记录周末登山安排。"
	const bgReply = "好的，先建好周末登山记录，接下来分段补全：\n\n1. 装备检查\n2. 集合时间\n3. 沿途补给\n4. 雨天备选\n5. 安全下撤"
	bgModel := &scriptedModel{next: make(chan string, 1)}
	bgModel.next <- bgReply
	close(bgModel.next)
	h.app.NewProviderModel = func(state.ComposerModel) agent.Model { return titleSafeModel(bgModel) }
	h.sendByEnter(bgUser)
	h.applyUntil("背景回复完成", func() bool {
		v := h.app.CurrentView()
		return v != nil && len(v.Messages) >= 2 && v.Messages[1].Done && !h.app.IsRunning(h.app.CurrentID)
	})
	h.settle()
	if !h.tester.HasText("安全下撤") {
		t.Fatalf("主对话背景回复完成后未显示预期文字，当前=%q", h.tester.Texts())
	}

	baseBgRect, ok := h.tester.Find(bgUser)
	if !ok {
		t.Fatal("主对话找不到顶部锚点消息")
	}
	baseBgY := float64(baseBgRect.Y)

	var samples []smoothFrameSample
	prevScroll := 0.0
	frameNo := 0
	for seg := range 4 {
		rm := newPacedRelayModel([]string{scripts[seg]})
		h.app.NewProviderModel = func(state.ComposerModel) agent.Model { return titleSafeModel(rm) }
		h.app.turns.SendMessage(fmt.Sprintf("请继续第 %d 段安排", seg+1), nil, "")
		wantMsgs := 2 * (seg + 2)
		h.applyUntil("主对话助手占位就绪", func() bool {
			v := h.app.CurrentView()
			return h.app.IsRunning(h.app.CurrentID) && v != nil && len(v.Messages) >= wantMsgs
		})
		totalRunes := utf8.RuneCountInString(scripts[seg])
		sent := 0
		for tick := 0; tick < 600; tick++ {
			if sent < totalRunes {
				step := 6
				if tick%5 == 0 || tick%5 == 2 {
					step = 7
				}
				rm.gate <- step
				sent += step
				drainUpdatesBrief(h, 20*time.Millisecond)
			}
			h.tester.Frame()
			scrollY := float64(kit.ScrollY(h.app.CurrentView().ScrollState))
			if bgRect, ok := h.tester.Find(bgUser); ok {
				if sy := baseBgY - float64(bgRect.Y); sy >= 0 && scrollY == 0 {
					scrollY = sy
				}
			}
			dy := scrollY - prevScroll
			prevScroll = scrollY
			txt := strings.Join(h.tester.Texts(), "\n")
			var sm smoothFrameSample
			sm.frame = frameNo
			sm.tMs = frameNo * 16
			sm.scrollY = scrollY
			sm.dy = dy
			for k := range 4 {
				sm.segLines[k] = strings.Count(txt, "["+prefixes[k]+"-")
				if k <= seg {
					sm.segChars[k] = countPrefixChars(txt, prefixes[k])
				}
			}
			samples = append(samples, sm)
			frameNo++
			if sent >= totalRunes && !h.app.IsRunning(h.app.CurrentID) && sm.segLines[seg] >= 34 {
				// 多跑 12 帧观察收尾。
				for range 12 {
					h.tester.Frame()
					sc := float64(kit.ScrollY(h.app.CurrentView().ScrollState))
					samples = append(samples, smoothFrameSample{frame: frameNo, tMs: frameNo * 16, scrollY: sc, dy: sc - prevScroll})
					prevScroll = sc
					frameNo++
				}
				break
			}
		}
	}
	return summarizeSamples("main-chat", samples), samples
}

func countPrefixChars(allText, prefix string) int {
	n := 0
	for _, line := range strings.Split(allText, "\n") {
		if strings.Contains(line, prefix) {
			n += utf8.RuneCountInString(line)
		}
	}
	return n
}

func inspectGroupSegments(tt *ui.Tester, m locales.Messages, prefixes []string, scrollY float64) (chars, lines [4]int, contentY [4]float64, present [4]bool, status [4]string) {
	allAcc := tt.AccessAll()
	texts := tt.Texts()
	allText := strings.Join(texts, "\n")
	for i := range 4 {
		lines[i] = strings.Count(allText, "["+prefixes[i]+"-")
		chars[i] = countPrefixChars(allText, prefixes[i])
	}
	type headerHit struct {
		name string
		y    float64
		h    float64
	}
	var headers []headerHit
	for _, acc := range allAcc {
		if acc.Bounds.X > 260 && (acc.Name == "小狐" || acc.Name == "小猫") {
			headers = append(headers, headerHit{name: acc.Name, y: float64(acc.Bounds.Y), h: float64(acc.Bounds.H)})
		}
	}
	sort.SliceStable(headers, func(i, j int) bool { return headers[i].y < headers[j].y })
	// 跳过顶部背景轮小狐（始终位于背景回复「安全下撤」之前），之后严格按出现顺序对应 0..3 四段。
	if bgRect, ok := tt.Find("安全下撤"); ok {
		filtered := headers[:0]
		for _, hd := range headers {
			if hd.y > float64(bgRect.Y) {
				filtered = append(filtered, hd)
			}
		}
		headers = filtered
	} else if len(headers) > 4 {
		headers = headers[len(headers)-4:]
	}
	for i := 0; i < len(headers) && i < 4; i++ {
		hd := headers[i]
		present[i] = true
		contentY[i] = hd.y + scrollY
		var stParts []string
		for _, acc := range allAcc {
			if acc.Bounds.X <= 260 || acc.Name == hd.name {
				continue
			}
			if math.Abs(float64(acc.Bounds.Y)-hd.y) > 12 {
				continue
			}
			if acc.Name == m.BotsWaitingToReply() || acc.Name == m.BotsJobRunning() || strings.Contains(acc.Name, "接力自") || clockTextRe.MatchString(acc.Name) {
				stParts = append(stParts, acc.Name)
			}
		}
		status[i] = strings.Join(stParts, " ")
	}
	return
}

func dumpSmoothCSV(t *testing.T, path string, samples []smoothFrameSample) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	w := csv.NewWriter(f)
	_ = w.Write([]string{"frame", "t_ms", "scroll_y", "dy", "c0", "c1", "c2", "c3", "l0", "l1", "l2", "l3", "p0", "p1", "p2", "p3", "y0", "y1", "y2", "y3", "s0", "s1", "s2", "s3"})
	for _, s := range samples {
		_ = w.Write([]string{
			strconv.Itoa(s.frame), strconv.Itoa(s.tMs),
			fmt.Sprintf("%.2f", s.scrollY), fmt.Sprintf("%.2f", s.dy),
			strconv.Itoa(s.segChars[0]), strconv.Itoa(s.segChars[1]), strconv.Itoa(s.segChars[2]), strconv.Itoa(s.segChars[3]),
			strconv.Itoa(s.segLines[0]), strconv.Itoa(s.segLines[1]), strconv.Itoa(s.segLines[2]), strconv.Itoa(s.segLines[3]),
			strconv.FormatBool(s.segPresent[0]), strconv.FormatBool(s.segPresent[1]), strconv.FormatBool(s.segPresent[2]), strconv.FormatBool(s.segPresent[3]),
			fmt.Sprintf("%.1f", s.segContentY[0]), fmt.Sprintf("%.1f", s.segContentY[1]), fmt.Sprintf("%.1f", s.segContentY[2]), fmt.Sprintf("%.1f", s.segContentY[3]),
			s.segStatus[0], s.segStatus[1], s.segStatus[2], s.segStatus[3],
		})
	}
	w.Flush()
}

func TestBotsGroupSmoothRelayFrames(t *testing.T) {
	scripts, prefixes := buildRelayScripts()
	const (
		groupName = "顺滑测试群"
		bgUser    = "@小狐 先开个头，记录周末登山安排。"
		bgReply   = "好的，先建好周末登山记录，接下来分段补全：\n\n1. 装备检查\n2. 集合时间\n3. 沿途补给\n4. 雨天备选\n5. 安全下撤"
		turnUser  = "@小狐 @小猫 按四段接力补全周末登山安排"
	)
	shotDir := strings.TrimSpace(os.Getenv("PLUME_SMOOTH_SHOT_DIR"))
	prefixTag := strings.TrimSpace(os.Getenv("PLUME_SMOOTH_TAG"))
	if prefixTag == "" {
		prefixTag = "before"
	}

	// 先量对照组主对话。
	mainSum, mainSamples := measureMainChatSmooth(t, scripts, prefixes)
	t.Logf("对照[主对话]: frames=%d maxDy=%.2f drops=%d maxDrop=%.2f maxNewLines=%d",
		mainSum.frames, mainSum.maxDy, mainSum.drops, mainSum.maxDrop, mainSum.maxNewLines)
	if shotDir != "" {
		dumpSmoothCSV(t, filepath.Join(shotDir, prefixTag+"-main.csv"), mainSamples)
	}

	// 真实壳 + 真实 plume.bots 插件。
	h, m, call, gid, _, _, waitUI := openScriptedBotsGroup(t, groupName)
	h.tester.Resize(1080, 760)
	h.settle()
	appearancehost.SetThemeSource(&h.app.App, &h.app.appearanceHost, mygo.ThemeLight)
	h.tester.SetDark(false)
	h.notifyAll()
	h.settle()

	sendScriptedTurn(t, h, m, call, gid, bgUser, bgReply, waitUI, "安全下撤")
	baseBgRect, ok := h.tester.Find(bgUser)
	if !ok {
		t.Fatal("群聊找不到顶部锚点用户消息")
	}
	baseBgY := float64(baseBgRect.Y)

	rm := newPacedRelayModel(scripts)
	h.app.NewProviderModel = func(cm state.ComposerModel) agent.Model {
		return rm
	}
	h.model = &scriptedModel{next: make(chan string)}
	// 注意：bots_group 通过 h.model 还是 NewProviderModel 取模型？openScriptedBotsGroup 挂载的 NewProviderModel 始终返回 h.model，
	// 因此直接替换 h.app.NewProviderModel 确保 4 次接力全部走 pacedRelayModel。
	call("bots.group.send", map[string]any{"id": gid, "text": turnUser}, nil)
	waitUI("第一段启动", func() bool { return rm.currentIdx() >= 1 })

	// 滚动环形帧缓冲，捕获「第 1 段放完、第 2 段开始出字」前后连续 8 帧。
	type snapFrame struct {
		num int
		img *image.RGBA
	}
	var ring []snapFrame
	var handoffFrames []*image.RGBA
	var handoffNums []int
	handoffTriggered := false
	handoffRemain := 0

	var samples []smoothFrameSample
	prevScroll := 0.0
	for frame := 0; frame < 900; frame++ {
		// 每 16ms 喂约 6.4 个 rune（≈400 字/秒），按帧推进。
		step := 6
		if frame%5 == 0 || frame%5 == 2 {
			step = 7
		}
		select {
		case rm.gate <- step:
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
		chars, lines, contentY, present, status := inspectGroupSegments(h.tester, m, prefixes, scrollY)
		sm := smoothFrameSample{
			frame: frame, tMs: frame * 16, scrollY: scrollY, dy: dy,
			segChars: chars, segLines: lines, segContentY: contentY, segPresent: present, segStatus: status,
		}
		samples = append(samples, sm)

		if shotDir != "" {
			if !handoffTriggered {
				curImg := cloneSmoothRGBA(h.tester.Image())
				if lines[1] > 0 {
					handoffTriggered = true
					for _, rf := range ring {
						handoffFrames = append(handoffFrames, rf.img)
						handoffNums = append(handoffNums, rf.num)
					}
					handoffFrames = append(handoffFrames, curImg)
					handoffNums = append(handoffNums, frame)
					handoffRemain = 8 - len(handoffFrames)
				} else {
					ring = append(ring, snapFrame{num: frame, img: curImg})
					if len(ring) > 4 {
						ring = ring[1:]
					}
				}
			} else if handoffRemain > 0 {
				handoffFrames = append(handoffFrames, cloneSmoothRGBA(h.tester.Image()))
				handoffNums = append(handoffNums, frame)
				handoffRemain--
			}
		}

		// 若 4 段全部启动且第 4 段全部 34 行显示完毕且无「回复中」「等着接话」，多跑 15 帧收尾结束。
		if rm.currentIdx() >= 4 && lines[3] >= 34 && !h.tester.HasText(m.BotsJobRunning()) && !h.tester.HasText(m.BotsWaitingToReply()) {
			for k := 1; k <= 15; k++ {
				h.tester.Frame()
				sc := 0.0
				if bgRect, ok := h.tester.Find(bgUser); ok {
					sc = baseBgY - float64(bgRect.Y)
				}
				ch, ln, cy, pr, st := inspectGroupSegments(h.tester, m, prefixes, sc)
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

	grpSum := summarizeSamples("group-"+prefixTag, samples)
	t.Logf("群聊[%s]: frames=%d maxDy=%.2f drops=%d maxDrop=%.2f missingFrames=%d dualGrowFrames=%d maxNewLines=%d maxAvatarDrift=%.2f",
		prefixTag, grpSum.frames, grpSum.maxDy, grpSum.drops, grpSum.maxDrop, grpSum.missingFrames, grpSum.dualGrowFrames, grpSum.maxNewLines, grpSum.maxAvatarDrift)
	if shotDir != "" {
		dumpSmoothCSV(t, filepath.Join(shotDir, prefixTag+"-group.csv"), samples)
		if len(handoffFrames) > 0 {
			saveFrameStrip(t, filepath.Join(shotDir, prefixTag+"-handoff-light.png"), handoffFrames, handoffNums)
		}
	}
}

func TestBotsGroupLayoutCost200(t *testing.T) {
	const groupName = "二百条群"
	h, m, call, gid, _, _, waitUI := openScriptedBotsGroup(t, groupName)
	h.tester.Resize(1080, 760)
	h.settle()

	// 先写入 100 轮（200 条历史消息）。
	for i := range 100 {
		h.model = &scriptedModel{next: make(chan string, 1)}
		h.model.next <- fmt.Sprintf("第 %d 条历史回复，留一点自然长度用于测量每帧布局耗时。", i+1)
		close(h.model.next)
		call("bots.group.send", map[string]any{"id": gid, "text": fmt.Sprintf("@小狐 历史 %d", i+1)}, nil)
		marker := fmt.Sprintf("第 %d 条历史回复", i+1)
		waitUI(marker, func() bool { return h.tester.HasText(marker) && !h.tester.HasText(m.BotsJobRunning()) })
	}
	h.settle()

	// 开始第 201 条流式回复并测量 40 帧耗时。
	rm := newPacedRelayModel([]string{strings.Repeat("这是一段正在流式输出的较长句子，用于统计群聊每帧布局开销。\n", 20)})
	h.app.NewProviderModel = func(state.ComposerModel) agent.Model { return rm }
	call("bots.group.send", map[string]any{"id": gid, "text": "@小狐 流式测量"}, nil)
	waitUI("流式测量启动", func() bool { return rm.currentIdx() >= 1 })

	var total time.Duration
	const nFrames = 40
	for range nFrames {
		select {
		case rm.gate <- 7:
		default:
		}
		drainUpdatesBrief(h, 4*time.Millisecond)
		t0 := time.Now()
		h.tester.Frame()
		total += time.Since(t0)
	}
	close(rm.gate)
	t.Logf("200条历史+流式 单帧平均耗时=%.3fms (共 %d 帧)", float64(total.Microseconds())/1000.0/nFrames, nFrames)
}
