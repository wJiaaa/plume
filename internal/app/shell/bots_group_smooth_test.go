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

	viewsbots "plume/internal/app/pluginviews/collab/bots"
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
	mu       sync.Mutex
	scripts  []string
	idx      int
	finished int
	gate     chan int
	done     chan struct{}
	onStart  func(idx int, history []llm.Message)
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
	m.mu.Lock()
	m.finished++
	m.mu.Unlock()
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

func (m *pacedRelayModel) finishedCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.finished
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
	frame        int
	tMs          int
	scrollY      float64
	dy           float64
	segChars     [4]int
	segLines     [4]int
	segContentY  [4]float64
	segPresent   [4]bool
	segOffscreen [4]bool
	segHasCopy   [4]bool
	segStatus    [4]string
}

func botsGroupScrollY(gid string) float64 {
	if st := viewsbots.GroupTimelineScroll(gid); st != nil {
		return float64(kit.ScrollY(st))
	}
	return 0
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

func saveCropStripVertical(t *testing.T, outPath string, frames []*image.RGBA, frameNums []int, cropX, cropY, cropW, cropH int, dark bool) {
	t.Helper()
	if len(frames) == 0 {
		return
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		t.Fatal(err)
	}
	b := frames[0].Bounds()
	scale := float64(b.Dx()) / 1080.0
	if scale < 1 {
		scale = 1
	}
	sx0 := max(0, int(math.Round(float64(cropX)*scale)))
	sy0 := max(0, int(math.Round(float64(cropY)*scale)))
	cw := int(math.Round(float64(cropW) * scale))
	ch := int(math.Round(float64(cropH) * scale))
	if sx0+cw > b.Dx() {
		sx0 = max(0, b.Dx()-cw)
	}
	if sy0+ch > b.Dy() {
		sy0 = max(0, b.Dy()-ch)
	}
	const gap = 4
	sheet := image.NewRGBA(image.Rect(0, 0, cw, len(frames)*ch+(len(frames)-1)*gap))
	sepCol := color.RGBA{208, 213, 221, 255}
	labelBg := color.RGBA{255, 255, 255, 240}
	labelFg := color.RGBA{180, 28, 28, 255}
	if dark {
		sepCol = color.RGBA{64, 69, 78, 255}
		labelBg = color.RGBA{28, 30, 36, 240}
		labelFg = color.RGBA{255, 160, 150, 255}
	}
	draw.Draw(sheet, sheet.Bounds(), &image.Uniform{sepCol}, image.Point{}, draw.Src)
	for i, img := range frames {
		if img == nil {
			continue
		}
		oy := i * (ch + gap)
		dstRect := image.Rect(0, oy, cw, oy+ch)
		draw.Draw(sheet, dstRect, img, image.Pt(sx0, sy0), draw.Src)
		label := fmt.Sprintf("#%d %dms", frameNums[i], frameNums[i]*16)
		lw := len(label)*7 + 12
		lr := image.Rect(cw-lw-8, oy+8, cw-8, oy+28)
		draw.Draw(sheet, lr, &image.Uniform{labelBg}, image.Point{}, draw.Src)
		d := &font.Drawer{
			Dst:  sheet,
			Src:  &image.Uniform{labelFg},
			Face: basicfont.Face7x13,
			Dot:  fixed.P(lr.Min.X+6, lr.Min.Y+14),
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
	t.Logf("导出原尺寸裁切帧条: %s (img=%dx%d scale=%.1fx crop=%d,%d+%dx%d frames=%d sheet=%dx%d)",
		outPath, b.Dx(), b.Dy(), scale, sx0, sy0, cw, ch, len(frames), sheet.Bounds().Dx(), sheet.Bounds().Dy())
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
				if !s.segOffscreen[seg] && !samples[i-1].segOffscreen[seg] && s.segChars[seg] > samples[i-1].segChars[seg] {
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
			} else if firstSeen[seg] && !s.segOffscreen[seg] {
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

func inspectGroupSegments(
	tt *ui.Tester,
	m locales.Messages,
	prefixes []string,
	scrollY, turnUserY float64,
	hasTurnUserY bool,
) (chars, lines [4]int, contentY [4]float64, present, hasCopy [4]bool, status [4]string) {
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
	accX := func(acc ui.AccessInfo) float32 {
		if acc.UnclippedBounds.W > 0 {
			return acc.UnclippedBounds.X
		}
		return acc.Bounds.X
	}
	accY := func(acc ui.AccessInfo) float64 {
		if acc.UnclippedBounds.H > 0 {
			return float64(acc.UnclippedBounds.Y)
		}
		return float64(acc.Bounds.Y)
	}
	var headers []headerHit
	for _, acc := range allAcc {
		if accX(acc) > 260 && (acc.Name == "小狐" || acc.Name == "小猫") {
			ay := accY(acc)
			if hasTurnUserY && ay+scrollY <= turnUserY {
				continue
			}
			headers = append(headers, headerHit{name: acc.Name, y: ay, h: float64(acc.Bounds.H)})
		}
	}
	sort.SliceStable(headers, func(i, j int) bool { return headers[i].y < headers[j].y })
	if !hasTurnUserY {
		// 跳过顶部背景轮小狐（始终位于背景回复「安全下撤」之前），之后按段正文前缀或顺序对应 0..3 四段。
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
	}
	prevSeg := -1
	for i := 0; i < len(headers); i++ {
		hd := headers[i]
		nextY := math.MaxFloat64
		if i+1 < len(headers) {
			nextY = headers[i+1].y
		}
		segIdx := -1
		for _, acc := range allAcc {
			if accX(acc) <= 260 {
				continue
			}
			ay := accY(acc)
			if ay < hd.y-4 || ay >= nextY-4 {
				continue
			}
			// headers 已按从上到下排序，段号必严格递增且与作者奇偶一致（小狐=0/2、小猫=1/3），
			// 避免前段 GrowingReply 裁剪区外未释放行的 UnclippedBounds 向下跨入后段导致误配。
			for k := prevSeg + 1; k < 4; k++ {
				wantName := "小狐"
				if k%2 == 1 {
					wantName = "小猫"
				}
				if hd.name != wantName {
					continue
				}
				if strings.Contains(acc.Name, prefixes[k]) || strings.Contains(acc.Value, prefixes[k]) {
					segIdx = k
					break
				}
			}
			if segIdx >= 0 {
				break
			}
		}
		if segIdx < 0 {
			for k := prevSeg + 1; k < 4; k++ {
				wantName := "小狐"
				if k%2 == 1 {
					wantName = "小猫"
				}
				if hd.name == wantName {
					segIdx = k
					break
				}
			}
		}
		if segIdx < 0 || segIdx >= 4 {
			continue
		}
		prevSeg = segIdx
		present[segIdx] = true
		contentY[segIdx] = hd.y + scrollY
		var stParts []string
		for _, acc := range allAcc {
			if accX(acc) <= 260 {
				continue
			}
			ay := accY(acc)
			if acc.Role == ui.RoleButton && acc.Name == m.CommonCopy() && ay >= hd.y-4 && ay < nextY-4 {
				hasCopy[segIdx] = true
			}
			if acc.Name == hd.name || math.Abs(ay-hd.y) > 12 {
				continue
			}
			if acc.Name == m.BotsWaitingToReply() || acc.Name == m.BotsJobRunning() || strings.Contains(acc.Name, "接力自") || clockTextRe.MatchString(acc.Name) {
				stParts = append(stParts, acc.Name)
			}
		}
		status[segIdx] = strings.Join(stParts, " ")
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

// mainPureStreamMax 仅统计主对话纯流式吐字区间的单帧最大正向位移（排除用户新发消息滑入的前 10 帧）。
func mainPureStreamMax(samples []smoothFrameSample) float64 {
	maxVal := 0.0
	for i := 1; i < len(samples); i++ {
		s, p := samples[i], samples[i-1]
		growing := false
		for k := range 4 {
			if s.segLines[k] > 0 && (p.segLines[k] > 0 || s.segLines[k] == 1) && s.segChars[k] > p.segChars[k] {
				growing = true
				break
			}
		}
		if growing && s.dy > maxVal {
			maxVal = s.dy
		}
	}
	return maxVal
}

// logHandoffTimings 打印三次交接各自「字放完 → 高度追平 → 后一位出第一个字」的帧号与毫秒数。
func logHandoffTimings(t *testing.T, label string, samples []smoothFrameSample) {
	t.Helper()
	if len(samples) == 0 {
		return
	}
	var maxChars [4]int
	for _, s := range samples {
		for k := range 4 {
			if s.segChars[k] > maxChars[k] {
				maxChars[k] = s.segChars[k]
			}
		}
	}
	for k := 1; k < 4; k++ {
		p := k - 1
		finalH := -1.0
		for i := len(samples) - 1; i >= 0; i-- {
			s := samples[i]
			if s.segPresent[p] && s.segPresent[k] {
				finalH = s.segContentY[k] - s.segContentY[p]
				break
			}
		}
		textDoneFrame, heightDoneFrame, nextFirstFrame := -1, -1, -1
		for _, s := range samples {
			if textDoneFrame < 0 && maxChars[p] > 0 && s.segLines[p] >= 34 && s.segChars[p] >= maxChars[p] {
				textDoneFrame = s.frame
			}
			if heightDoneFrame < 0 && textDoneFrame >= 0 && finalH > 0 && s.segPresent[p] && s.segPresent[k] {
				if math.Abs((s.segContentY[k]-s.segContentY[p])-finalH) <= 1.0 {
					heightDoneFrame = s.frame
				}
			}
			if nextFirstFrame < 0 && (s.segLines[k] > 0 || s.segChars[k] > 0) {
				nextFirstFrame = s.frame
			}
		}
		t.Logf("交接[%s] %d→%d: 字放完=#%d(%dms) 高度追平=#%d(%dms) 下段首字=#%d(%dms) finalH=%.1f",
			label, p, k, textDoneFrame, textDoneFrame*16, heightDoneFrame, heightDoneFrame*16, nextFirstFrame, nextFirstFrame*16, finalH)
	}
}

// assertGroupSmoothInvariants 校验验收断言 a、b、c、e、e2、h。
func assertGroupSmoothInvariants(t *testing.T, m locales.Messages, samples []smoothFrameSample, _ float64, checkOrderOnly bool) {
	t.Helper()
	sum := summarizeSamples("assert", samples)
	// b. 内容从不往下掉（反向位移不超过 1px）。
	if sum.drops > 0 {
		for i := 1; i < len(samples); i++ {
			if samples[i].dy < -1.0 || samples[i].dy > 36.0 {
				t.Logf("  drop/jump #%d dy=%.2f scroll=%.2f s0=%q s1=%q s2=%q s3=%q l0=%d l1=%d l2=%d l3=%d",
					samples[i].frame, samples[i].dy, samples[i].scrollY, samples[i].segStatus[0], samples[i].segStatus[1], samples[i].segStatus[2], samples[i].segStatus[3],
					samples[i].segLines[0], samples[i].segLines[1], samples[i].segLines[2], samples[i].segLines[3])
			}
		}
		t.Fatalf("断言 b 失败：出现 %d 次内容往下掉，最大反向位移 %.2fpx", sum.drops, sum.maxDrop)
	}
	// c. 每段从首次出现到结束每一帧头部都在；前一段 GrowingReply 完全停钟后（以切换前 20 帧到测试结束核验），本段内容位置漂移不超过 1px。
	if sum.missingFrames > 0 {
		var seen [4]bool
		logged := 0
		for _, s := range samples {
			for seg := range 4 {
				if s.segPresent[seg] {
					seen[seg] = true
				} else if seen[seg] && !s.segOffscreen[seg] && logged < 8 {
					logged++
					t.Logf("  missing #%d seg=%d scroll=%.1f present=%v off=%v y=%v st=%q",
						s.frame, seg, s.scrollY, s.segPresent, s.segOffscreen, s.segContentY, s.segStatus)
				}
			}
		}
		t.Fatalf("断言 c 失败：出现 %d 帧段落头部/头像缺失", sum.missingFrames)
	}
	for seg := range 4 {
		handoffIdx := -1
		for i := 1; i < len(samples); i++ {
			if clockTextRe.MatchString(strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(samples[i].segStatus[seg], "接力自 小狐 "), "接力自 小猫 "))) {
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
				locked = true
				baseY = s.segContentY[seg]
				continue
			}
			if d := math.Abs(s.segContentY[seg] - baseY); d > 1.0 {
				t.Fatalf("断言 c 失败：段 %d 在帧 %d 内容位置漂移 %.2f -> %.2f (screenY=%.1f)", seg, s.frame, baseY, s.segContentY[seg], screenY)
			}
		}
	}
	// e. 任一帧最多一段正文在变长；前一段没放完时后一段显示「等着接话」且没有正文。
	if sum.dualGrowFrames > 0 {
		t.Fatalf("断言 e 失败：出现 %d 帧两段同时出字", sum.dualGrowFrames)
	}
	var segFinished [4]bool
	for _, s := range samples {
		for p := range 4 {
			if s.segPresent[p] && s.segLines[p] >= 34 && !strings.Contains(s.segStatus[p], m.BotsJobRunning()) {
				segFinished[p] = true
			}
		}
		for k := 1; k < 4; k++ {
			if s.segLines[k] > 0 || s.segChars[k] > 0 {
				for p := 0; p < k; p++ {
					if s.segOffscreen[p] && segFinished[p] {
						continue
					}
					if s.segLines[p] < 34 || strings.Contains(s.segStatus[p], m.BotsJobRunning()) {
						t.Fatalf("断言 e 失败：帧 %d 前一段 %d 尚未放完（lines=%d status=%q），后一段 %d 已出字（lines=%d chars=%d）",
							s.frame, p, s.segLines[p], s.segStatus[p], k, s.segLines[k], s.segChars[k])
					}
				}
			}
		}
	}
	// e2. 从后一段出第一个字的那一帧起，前一段的高度不再变化（<=1px）。
	for k := 1; k < 4; k++ {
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
		locked := false
		var baseH float64
		for i := firstIdx; i < len(samples); i++ {
			s := samples[i]
			if !s.segPresent[p] || !s.segPresent[k] {
				continue
			}
			// AccessAll().Bounds.Y 在滚动到主窗口 40px 顶栏裁剪边（约 40.5px）时会被临时夹住 2~3 帧，随后恢复真实负坐标。
			if math.Abs((s.segContentY[k]-s.scrollY)-40.5) <= 1.0 || math.Abs((s.segContentY[p]-s.scrollY)-40.5) <= 1.0 {
				continue
			}
			h := s.segContentY[k] - s.segContentY[p]
			if !locked {
				locked, baseH = true, h
				continue
			}
			if d := math.Abs(h - baseH); d > 1.0 {
				t.Errorf("断言 e2 失败：段 %d→%d 交接后帧 %d 前一段高度变化 %.2f -> %.2f (diff=%.2fpx)", p, k, s.frame, baseH, h, d)
				for j := max(0, i-3); j < min(len(samples), i+4); j++ {
					x := samples[j]
					t.Logf("  e2明细 #%d dy=%.2f scroll=%.2f h=%.2f y%d=%.2f(scr=%.1f) y%d=%.2f(scr=%.1f) s%d=%q s%d=%q",
						x.frame, x.dy, x.scrollY, x.segContentY[k]-x.segContentY[p], p, x.segContentY[p], x.segContentY[p]-x.scrollY, k, x.segContentY[k], x.segContentY[k]-x.scrollY, p, x.segStatus[p], k, x.segStatus[k])
				}
				break
			}
		}
	}
	// h. 任一帧显示「等着接话」的段，除去间距后只有头部那么高（<=48px 含下一段顶间距），且没有复制按钮。
	hCopyReported, hSpanReported := false, false
	for _, s := range samples {
		for k := range 4 {
			if !strings.Contains(s.segStatus[k], m.BotsWaitingToReply()) {
				continue
			}
			if s.segHasCopy[k] && !hCopyReported {
				hCopyReported = true
				t.Errorf("断言 h 失败：帧 %d 段 %d 仍在「等着接话」却已出现复制按钮", s.frame, k)
			}
			if k+1 < 4 && s.segPresent[k] && s.segPresent[k+1] && !hSpanReported {
				if span := s.segContentY[k+1] - s.segContentY[k]; span > 48.0 {
					hSpanReported = true
					t.Errorf("断言 h 失败：帧 %d 段 %d 仍在「等着接话」但高度异常 span=%.2fpx (y%d=%.1f y%d=%.1f)",
						s.frame, k, span, k, s.segContentY[k], k+1, s.segContentY[k+1])
				}
			}
		}
	}
	// i1. 每段已显示的字数逐帧只增不减（已滚出虚拟列表上方 Overscan 窗口被正常卸载的完结历史段除外）。
	charDrops := 0
	for i := 1; i < len(samples); i++ {
		for k := range 4 {
			if samples[i].segOffscreen[k] || samples[i-1].segOffscreen[k] {
				continue
			}
			if samples[i].segChars[k] < samples[i-1].segChars[k] {
				charDrops++
				if charDrops <= 3 {
					t.Errorf("断言 i1 失败：帧 %d 段 %d 字数倒退 %d -> %d", samples[i].frame, k, samples[i-1].segChars[k], samples[i].segChars[k])
				}
			}
		}
	}
	// i2. 从轮到某人起（非「等着接话」且未进入正式时间态），任一帧都看得到「回复中 / 当前动作」或正文，不能两样都没有。
	i2Reported := false
	for k := range 4 {
		started := false
		for _, s := range samples {
			if !s.segPresent[k] {
				continue
			}
			st := s.segStatus[k]
			clean := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(st, "接力自 小狐 "), "接力自 小猫 "), "接力自 阿明 "))
			if strings.Contains(st, m.BotsWaitingToReply()) {
				continue
			}
			if clockTextRe.MatchString(clean) {
				break
			}
			started = true
			hasStatus := strings.Contains(st, m.BotsJobRunning()) || (clean != "" && !strings.Contains(st, m.BotsWaitingToReply()))
			hasBody := s.segChars[k] > 0 || s.segLines[k] > 0
			if started && !hasStatus && !hasBody && !i2Reported {
				i2Reported = true
				t.Errorf("断言 i2 失败：帧 %d 段 %d 既无「回复中/当前动作」也无正文 (status=%q chars=%d lines=%d)", s.frame, k, st, s.segChars[k], s.segLines[k])
			}
		}
	}
	if checkOrderOnly {
		return
	}
	// a. 跟随底部时所有帧位移 <=36px，且相邻两帧位移之差 <=12px。
	if sum.maxDy > 36.0 {
		t.Errorf("断言 a 失败：群聊最大单帧位移 %.2fpx 超过上限 36.00px", sum.maxDy)
	}
	maxDyDelta := 0.0
	maxDyDeltaFrame := -1
	for i := 1; i < len(samples); i++ {
		if d := math.Abs(samples[i].dy - samples[i-1].dy); d > maxDyDelta {
			maxDyDelta, maxDyDeltaFrame = d, samples[i].frame
		}
	}
	t.Logf("断言 a 统计：maxDy=%.2fpx maxDyDelta=%.2fpx (frame=%d)", sum.maxDy, maxDyDelta, maxDyDeltaFrame)
	if maxDyDelta > 12.0 {
		t.Errorf("断言 a 失败：帧 %d 相邻两帧位移之差 %.2fpx 超过上限 12.00px", maxDyDeltaFrame, maxDyDelta)
	}
}

func runGroupSmoothScenario(t *testing.T, scripts, prefixes []string, dark, reduced bool, shotDir, stripName, csvName string) (locales.Messages, []smoothFrameSample) {
	t.Helper()
	h, m, call, gid, _, _, waitUI := openScriptedBotsGroup(t, "顺滑测试群")
	h.tester.Resize(1080, 760)
	if reduced {
		h.app.Prefs.SetReduceMotion("on")
	}
	src := mygo.ThemeLight
	if dark {
		src = mygo.ThemeDark
	}
	appearancehost.SetThemeSource(&h.app.App, &h.app.appearanceHost, src)
	h.tester.SetDark(dark)
	h.notifyAll()
	h.settle()
	if reduced {
		h.tester.Advance(200 * time.Millisecond)
		h.tester.Frame()
	}

	const (
		bgUser   = "@小狐 先开个头，记录周末登山安排。"
		bgReply  = "好的，先建好周末登山记录，接下来分段补全：\n\n1. 装备检查\n2. 集合时间\n3. 沿途补给\n4. 雨天备选\n5. 安全下撤"
		turnUser = "@小狐 @小猫 按四段接力补全周末登山安排"
	)
	sendScriptedTurn(t, h, m, call, gid, bgUser, bgReply, waitUI, "安全下撤")
	baseScrollY := botsGroupScrollY(gid)

	rm := newPacedRelayModel(scripts)
	h.app.NewProviderModel = func(state.ComposerModel) agent.Model { return rm }
	call("bots.group.send", map[string]any{"id": gid, "text": turnUser}, nil)
	waitUI("第一段启动", func() bool { return rm.currentIdx() >= 1 })
	if !reduced {
		// 发送后先让 220ms 锚定滑行落稳（此时 rm.gate 未放行、尚未出字），避免把发送滑行尾帧混入接力速度断言。
		for range 16 {
			drainUpdatesBrief(h, 4*time.Millisecond)
			h.tester.Frame()
		}
	}

	type snapFrame struct {
		num int
		img *image.RGBA
	}
	var ring []snapFrame
	var handoffFrames []*image.RGBA
	var handoffNums []int
	handoffTriggered := false
	handoffRemain := 0
	handoffCropY := 300
	var edgeFrames []*image.RGBA
	var edgeNums []int
	edgeCropY := 300
	edgeCaptured := false
	prevSeg0Running := true
	useCropStrip := shotDir != ""

	var samples []smoothFrameSample
	prevScroll := 0.0
	prevFin := 0
	modelDoneFrame := [4]int{-1, -1, -1, -1}
	uiDoneFrame := [4]int{-1, -1, -1, -1}
	turnUserY, hasTurnUserY := 0.0, false
	var segSeen [4]bool
	var segVirtualOff [4]bool
	sampleFrame := func(frameNo int, sc, curDy float64) smoothFrameSample {
		if !hasTurnUserY {
			if r, ok := h.tester.Find(turnUser); ok {
				turnUserY = float64(r.Y) + sc
				hasTurnUserY = true
			}
		}
		chars, lines, contentY, present, hasCopy, status := inspectGroupSegments(h.tester, m, prefixes, sc, turnUserY, hasTurnUserY)
		var offscreen [4]bool
		for k := range 4 {
			if present[k] {
				segSeen[k] = true
				continue
			}
			// 仅当段 k 曾出现且其后继段顶边已滚出视口上方（整段 k 严格位于视口之上）时，视为虚拟列表 Overscan(2) 正常卸载。
			if segSeen[k] {
				aboveViewport := segVirtualOff[k]
				if !aboveViewport && k+1 < 4 && present[k+1] && contentY[k+1]-sc < 0 {
					aboveViewport = true
				}
				if aboveViewport {
					segVirtualOff[k] = true
					offscreen[k] = true
				}
			}
		}
		return smoothFrameSample{
			frame: frameNo, tMs: frameNo * 16, scrollY: sc, dy: curDy,
			segChars: chars, segLines: lines, segContentY: contentY,
			segPresent: present, segOffscreen: offscreen, segHasCopy: hasCopy, segStatus: status,
		}
	}
	for frame := 0; frame < 900; frame++ {
		step := 6
		if frame%5 == 0 || frame%5 == 2 {
			step = 7
		}
		select {
		case rm.gate <- step:
		default:
		}
		drainUpdatesBrief(h, 8*time.Millisecond)
		if reduced {
			// 模型刚发完时先等后端落库与回包事件进队列，只度量减少动效本身耗费的渲染帧数。
			if curFin := rm.finishedCount(); curFin > prevFin {
				prevFin = curFin
				for range 6 {
					drainUpdatesBrief(h, 10*time.Millisecond)
				}
			}
		}
		h.tester.Frame()

		scrollY := botsGroupScrollY(gid) - baseScrollY
		dy := scrollY - prevScroll
		if frame == 0 {
			// frame 0 前经过了 waitUI 跨帧等待，首样本只建立位移基线，不把发送滑行的累计位移计作单帧 dy。
			dy = 0
		}
		prevScroll = scrollY
		sm := sampleFrame(frame, scrollY, dy)
		lines, contentY, present, status := sm.segLines, sm.segContentY, sm.segPresent, sm.segStatus
		samples = append(samples, sm)
		fin := rm.finishedCount()
		for k := range 4 {
			if modelDoneFrame[k] < 0 && fin >= k+1 {
				modelDoneFrame[k] = frame
			}
			cleanSt := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(status[k], "接力自 小狐 "), "接力自 小猫 "))
			if uiDoneFrame[k] < 0 && clockTextRe.MatchString(cleanSt) {
				uiDoneFrame[k] = frame
			}
		}

		if shotDir != "" && stripName != "" {
			curSeg0Running := strings.Contains(status[0], m.BotsJobRunning())
			curImg := cloneSmoothRGBA(h.tester.Image())
			if useCropStrip && !dark && !edgeCaptured && present[1] && strings.Contains(status[1], m.BotsWaitingToReply()) && lines[0] >= 12 && lines[0] <= 24 {
				if len(edgeFrames) == 0 {
					edgeCropY = max(0, min(760-220, int(math.Round(contentY[1]-scrollY))-120))
				}
				edgeFrames = append(edgeFrames, curImg)
				edgeNums = append(edgeNums, frame)
				if len(edgeFrames) >= 3 {
					edgeCaptured = true
				}
			}
			if !handoffTriggered {
				// 捕获「第 1 位放完变时间、第 2 位接上变成回复中」那一帧：取前 3 + 当帧 + 后 2（共 6 帧）。
				if prevSeg0Running && !curSeg0Running && lines[0] >= 34 {
					handoffTriggered = true
					if present[1] {
						handoffCropY = max(0, min(760-220, int(math.Round(contentY[1]-scrollY))-120))
					}
					for _, rf := range ring {
						handoffFrames = append(handoffFrames, rf.img)
						handoffNums = append(handoffNums, rf.num)
					}
					handoffFrames = append(handoffFrames, curImg)
					handoffNums = append(handoffNums, frame)
					totalNeed := 6
					if !useCropStrip {
						totalNeed = 8
					}
					handoffRemain = totalNeed - len(handoffFrames)
				} else {
					ring = append(ring, snapFrame{num: frame, img: curImg})
					if len(ring) > 3 {
						ring = ring[1:]
					}
				}
			} else if handoffRemain > 0 {
				handoffFrames = append(handoffFrames, curImg)
				handoffNums = append(handoffNums, frame)
				handoffRemain--
			}
			prevSeg0Running = curSeg0Running
		}

		if rm.currentIdx() >= 4 && lines[3] >= 34 && !h.tester.HasText(m.BotsJobRunning()) && !h.tester.HasText(m.BotsWaitingToReply()) {
			for k := 1; k <= 15; k++ {
				h.tester.Frame()
				sc := botsGroupScrollY(gid) - baseScrollY
				samples = append(samples, sampleFrame(frame+k, sc, sc-prevScroll))
				prevScroll = sc
			}
			break
		}
	}
	close(rm.gate)
	if reduced {
		// 减少动效下每一段从模型发完到画面状态变成时间不得超过 4 帧（不依赖机器快慢与喂字总帧数）。
		for k := range 4 {
			lag := uiDoneFrame[k] - modelDoneFrame[k]
			t.Logf("减少动效段 %d: modelDone=#%d uiDone=#%d lag=%d", k, modelDoneFrame[k], uiDoneFrame[k], lag)
			if modelDoneFrame[k] < 0 || uiDoneFrame[k] < 0 || lag > 4 {
				t.Errorf("断言 f 失败：段 %d 从模型发完到画面画完滞后 %d 帧（modelDone=#%d uiDone=#%d，上限 4 帧）",
					k, lag, modelDoneFrame[k], uiDoneFrame[k])
			}
		}
	}
	if shotDir != "" {
		if csvName != "" {
			dumpSmoothCSV(t, filepath.Join(shotDir, csvName), samples)
		}
		if stripName != "" && len(handoffFrames) > 0 {
			if useCropStrip {
				saveCropStripVertical(t, filepath.Join(shotDir, stripName), handoffFrames, handoffNums, 260, handoffCropY, 620, 220, dark)
			} else {
				saveFrameStrip(t, filepath.Join(shotDir, stripName), handoffFrames, handoffNums)
			}
		}
		if useCropStrip && !dark && len(edgeFrames) > 0 {
			saveCropStripVertical(t, filepath.Join(shotDir, "edge-light.png"), edgeFrames, edgeNums, 260, edgeCropY, 620, 220, false)
		}
	}
	return m, samples
}

func TestBotsGroupSmoothRelayFrames(t *testing.T) {
	scripts, prefixes := buildRelayScripts()
	shotDir := strings.TrimSpace(os.Getenv("PLUME_SMOOTH_SHOT_DIR"))
	prefixTag := strings.TrimSpace(os.Getenv("PLUME_SMOOTH_TAG"))
	if prefixTag == "" {
		prefixTag = "after"
	}

	// 1. 主对话对照。
	mainSum, mainSamples := measureMainChatSmooth(t, scripts, prefixes)
	mainStreamPeak := mainPureStreamMax(mainSamples)
	t.Logf("对照[主对话]: frames=%d maxDy=%.2f pureStreamMax=%.2f drops=%d maxDrop=%.2f maxNewLines=%d",
		mainSum.frames, mainSum.maxDy, mainStreamPeak, mainSum.drops, mainSum.maxDrop, mainSum.maxNewLines)
	if shotDir != "" {
		dumpSmoothCSV(t, filepath.Join(shotDir, prefixTag+"-main.csv"), mainSamples)
	}

	lightStrip := "handoff-light.png"
	darkStrip := "handoff-dark.png"
	if os.Getenv("PLUME_SMOOTH_BASELINE") == "1" {
		lightStrip = prefixTag + "-handoff-light.png"
		darkStrip = prefixTag + "-handoff-dark.png"
	}

	// 2. 群聊浅色并严格校验断言 a、b、c、e、e2、h。
	t.Run("light", func(t *testing.T) {
		m, lightSamples := runGroupSmoothScenario(t, scripts, prefixes, false, false, shotDir, lightStrip, prefixTag+"-group.csv")
		grpSum := summarizeSamples("group-"+prefixTag, lightSamples)
		t.Logf("群聊[%s-light]: frames=%d maxDy=%.2f mainStreamPeak=%.2f drops=%d maxDrop=%.2f missingFrames=%d dualGrowFrames=%d maxNewLines=%d",
			prefixTag, grpSum.frames, grpSum.maxDy, mainStreamPeak, grpSum.drops, grpSum.maxDrop, grpSum.missingFrames, grpSum.dualGrowFrames, grpSum.maxNewLines)
		logHandoffTimings(t, prefixTag+"-light", lightSamples)
		if os.Getenv("PLUME_SMOOTH_BASELINE") != "1" {
			assertGroupSmoothInvariants(t, m, lightSamples, mainStreamPeak, false)
		}
	})

	// 3. 仅在指定截图目录时补拍深色连续帧条（独立子测试隔离前一轮 harness 生命周期）。
	if shotDir != "" {
		t.Run("dark", func(t *testing.T) {
			dm, darkSamples := runGroupSmoothScenario(t, scripts, prefixes, true, false, shotDir, darkStrip, "")
			darkSum := summarizeSamples("group-"+prefixTag+"-dark", darkSamples)
			t.Logf("群聊[%s-dark]: frames=%d maxDy=%.2f mainStreamPeak=%.2f drops=%d maxDrop=%.2f missingFrames=%d dualGrowFrames=%d maxNewLines=%d",
				prefixTag, darkSum.frames, darkSum.maxDy, mainStreamPeak, darkSum.drops, darkSum.maxDrop, darkSum.missingFrames, darkSum.dualGrowFrames, darkSum.maxNewLines)
			if os.Getenv("PLUME_SMOOTH_BASELINE") != "1" {
				assertGroupSmoothInvariants(t, dm, darkSamples, mainStreamPeak, false)
			}
		})
	}
}

// TestBotsGroupSmoothReducedMotion 校验断言 f：开启减少动效后直接到位、无逐帧动画，且 c、e 仍成立。
func TestBotsGroupSmoothReducedMotion(t *testing.T) {
	scripts, prefixes := buildRelayScripts()
	m, samples := runGroupSmoothScenario(t, scripts, prefixes, false, true, "", "", "")
	sum := summarizeSamples("reduced", samples)
	t.Logf("群聊[reduced]: frames=%d maxDy=%.2f drops=%d missingFrames=%d dualGrowFrames=%d",
		sum.frames, sum.maxDy, sum.drops, sum.missingFrames, sum.dualGrowFrames)
	assertGroupSmoothInvariants(t, m, samples, 0, true)
}

// TestBotsGroupSmoothUnfollowStopsScroll 校验断言 g：用户往上翻以后，画面不动且不再跟随到底部。
func TestBotsGroupSmoothUnfollowStopsScroll(t *testing.T) {
	scripts, prefixes := buildRelayScripts()
	h, m, call, gid, _, _, waitUI := openScriptedBotsGroup(t, "回看测试群")
	h.tester.Resize(1080, 760)
	h.settle()
	const (
		bgUser  = "@小狐 先开个头。"
		bgReply = "好的，先建好记录。\n\n1. 装备\n2. 集合\n3. 补给\n4. 备选\n5. 下撤"
	)
	sendScriptedTurn(t, h, m, call, gid, bgUser, bgReply, waitUI, "下撤")
	baseBgRect, ok := h.tester.Find(bgUser)
	if !ok {
		t.Fatal("找不到顶部锚点用户消息")
	}
	baseBgY := float64(baseBgRect.Y)

	rm := newPacedRelayModel(scripts[:1])
	h.app.NewProviderModel = func(state.ComposerModel) agent.Model { return rm }
	call("bots.group.send", map[string]any{"id": gid, "text": "@小狐 写完整清单"}, nil)
	waitUI("开始输出", func() bool { return rm.currentIdx() >= 1 })

	scrollY := func() float64 {
		r, ok := h.tester.Find(bgUser)
		if !ok {
			t.Fatal("丢失顶部锚点")
		}
		return baseBgY - float64(r.Y)
	}
	// 先推进到产生滚动。
	for range 120 {
		select {
		case rm.gate <- 7:
		default:
		}
		drainUpdatesBrief(h, 6*time.Millisecond)
		h.tester.Frame()
		if scrollY() > 260 {
			break
		}
	}
	if scrollY() <= 200 {
		t.Fatalf("吐字后应先产生滚动：scrollY=%.1f", scrollY())
	}

	// 用户往上翻 420px。
	tlPt := ui.Point{X: 600, Y: 360}
	h.tester.Scroll(tlPt, 0, -420)
	for range 4 {
		h.tester.Frame()
	}
	lockedY := scrollY()

	// 继续喂 15 帧新字：画面必须停在 lockedY 不动，不再跟随到底部。
	for range 15 {
		select {
		case rm.gate <- 7:
		default:
		}
		drainUpdatesBrief(h, 6*time.Millisecond)
		h.tester.Frame()
	}
	close(rm.gate)
	afterY := scrollY()
	if math.Abs(afterY-lockedY) > 1.0 {
		t.Fatalf("断言 g 失败：用户往上翻后画面不应再动或跟随：locked=%.2f after=%.2f", lockedY, afterY)
	}
	_ = prefixes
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

	// 1. 连续实时发出 100 轮（200 条）后再流式回复第 201 条。
	measure40 := func(label string) {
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
		waitUI("流式测量结束", func() bool { return !h.tester.HasText(m.BotsJobRunning()) })
		h.settle()
		t.Logf("%s 单帧平均耗时=%.3fms (共 %d 帧)", label, float64(total.Microseconds())/1000.0/nFrames, nFrames)
	}
	measure40("200条实时历史+流式")
}

// TestBotsGroupSmoothSwitchSessionWhileStreaming 验证放字半途切到别的群组，后台全写完后切回无残留状态、正文完整且继续放完。
func TestBotsGroupSmoothSwitchSessionWhileStreaming(t *testing.T) {
	scripts, prefixes := buildRelayScripts()
	h, m, call, gid, foxID, catID, waitUI := openScriptedBotsGroup(t, "切走测试群")
	h.tester.Resize(1080, 760)
	h.settle()

	var otherRes struct {
		Group struct {
			ID string `json:"id"`
		} `json:"group"`
	}
	call("bots.groups.create", map[string]any{"name": "临时切换群", "members": []string{foxID, catID}, "owner": foxID}, &otherRes)
	if otherRes.Group.ID == "" {
		t.Fatal("创建临时切换群失败")
	}

	rm := newPacedRelayModel(scripts)
	h.app.NewProviderModel = func(state.ComposerModel) agent.Model { return rm }
	call("bots.group.send", map[string]any{"id": gid, "text": "@小狐 @小猫 四段接力"}, nil)
	waitUI("第一段启动", func() bool { return rm.currentIdx() >= 1 })

	for range 30 {
		select {
		case rm.gate <- 7:
		default:
		}
		drainUpdatesBrief(h, 6*time.Millisecond)
		h.tester.Frame()
	}

	// 切到另一个群，在后台把 4 段全部吐完。
	if err := h.tester.Click("临时切换群"); err != nil {
		t.Fatalf("未能切换到临时切换群：%v", err)
	}
	h.settle()
	for rm.currentIdx() < 4 {
		select {
		case rm.gate <- 40:
		default:
		}
		drainUpdatesBrief(h, 6*time.Millisecond)
		h.tester.Frame()
	}
	for range 40 {
		select {
		case rm.gate <- 40:
		default:
		}
		drainUpdatesBrief(h, 6*time.Millisecond)
		h.tester.Frame()
	}
	close(rm.gate)
	// 等后台群状态全部落定。
	waitUI("后台全部完成", func() bool {
		var st struct {
			Rounds []struct {
				Jobs []struct {
					State string `json:"state"`
				} `json:"jobs"`
			} `json:"rounds"`
		}
		call("bots.group.state", map[string]any{"id": gid}, &st)
		if len(st.Rounds) == 0 || len(st.Rounds[len(st.Rounds)-1].Jobs) < 4 {
			return false
		}
		for _, j := range st.Rounds[len(st.Rounds)-1].Jobs {
			if j.State == "running" || j.State == "queued" || j.State == "waiting" {
				return false
			}
		}
		return true
	})

	// 切回原群并推进，最终不得残留「回复中」「等着接话」，4 段 34 行正文必须完整。
	if err := h.tester.Click("切走测试群"); err != nil {
		t.Fatalf("未能切回切走测试群：%v", err)
	}
	h.settle()
	for range 500 {
		drainUpdatesBrief(h, 6*time.Millisecond)
		h.tester.Frame()
		allText := strings.Join(h.tester.Texts(), "\n")
		if strings.Count(allText, "["+prefixes[3]+"-34]") >= 1 && !h.tester.HasText(m.BotsJobRunning()) && !h.tester.HasText(m.BotsWaitingToReply()) {
			break
		}
	}
	if h.tester.HasText(m.BotsJobRunning()) || h.tester.HasText(m.BotsWaitingToReply()) {
		t.Fatalf("切回后残留进行中或等待状态：running=%v waiting=%v", h.tester.HasText(m.BotsJobRunning()), h.tester.HasText(m.BotsWaitingToReply()))
	}
	// 真虚拟列表（Overscan=2）在停底时仅挂载可见窗口附近段落，自顶到底逐屏巡检确认 4 段全部 34 行正文完整且无残留状态。
	st := viewsbots.GroupTimelineScroll(gid)
	if st == nil {
		t.Fatal("切回后未找到群聊时间线滚动状态")
	}
	var seenLines [4]map[int]bool
	for i := range 4 {
		seenLines[i] = map[int]bool{}
	}
	collectVisible := func() {
		if h.tester.HasText(m.BotsJobRunning()) || h.tester.HasText(m.BotsWaitingToReply()) {
			t.Fatalf("切回巡检期间残留进行中或等待状态：running=%v waiting=%v", h.tester.HasText(m.BotsJobRunning()), h.tester.HasText(m.BotsWaitingToReply()))
		}
		txt := strings.Join(h.tester.Texts(), "\n")
		for i := range 4 {
			for li := 1; li <= 34; li++ {
				if strings.Contains(txt, fmt.Sprintf("[%s-%02d]", prefixes[i], li)) {
					seenLines[i][li] = true
				}
			}
		}
	}
	collectVisible()
	maxY := kit.ScrollMaxY(st)
	for y := float32(0); y <= maxY+400; y += 400 {
		target := min(y, maxY)
		st.ScrollTo(0, target)
		h.tester.Frame()
		h.tester.Frame()
		collectVisible()
		if target >= maxY {
			break
		}
	}
	for i := range 4 {
		if n := len(seenLines[i]); n < 34 {
			t.Fatalf("切回后段 %d 正文不完整：lines=%d (期望 34)", i, n)
		}
	}
}

// TestBotsGroupSmoothUnfollowDuringCatchup 验证前一位还在追高度时用户往上翻，后一位照常开口且画面不动。
func TestBotsGroupSmoothUnfollowDuringCatchup(t *testing.T) {
	scripts, prefixes := buildRelayScripts()
	h, m, call, gid, _, _, waitUI := openScriptedBotsGroup(t, "追高回看群")
	h.tester.Resize(1080, 760)
	h.settle()
	const (
		bgUser  = "@小狐 先开个头。"
		bgReply = "好的，先建好记录。\n\n1. 装备\n2. 集合\n3. 补给\n4. 备选\n5. 下撤"
	)
	sendScriptedTurn(t, h, m, call, gid, bgUser, bgReply, waitUI, "下撤")
	baseBgRect, ok := h.tester.Find(bgUser)
	if !ok {
		t.Fatal("找不到顶部锚点用户消息")
	}
	baseBgY := float64(baseBgRect.Y)

	rm := newPacedRelayModel(scripts[:2])
	h.app.NewProviderModel = func(state.ComposerModel) agent.Model { return rm }
	call("bots.group.send", map[string]any{"id": gid, "text": "@小狐 @小猫 接力两段"}, nil)
	waitUI("第一段启动", func() bool { return rm.currentIdx() >= 1 })

	scrollY := func() float64 {
		r, ok := h.tester.Find(bgUser)
		if !ok {
			t.Fatal("丢失顶部锚点")
		}
		return baseBgY - float64(r.Y)
	}
	// 快速喂完第一段，趁它还在放字或追高度时往上翻。
	for range 160 {
		select {
		case rm.gate <- 12:
		default:
		}
		drainUpdatesBrief(h, 6*time.Millisecond)
		h.tester.Frame()
		allText := strings.Join(h.tester.Texts(), "\n")
		if strings.Count(allText, "["+prefixes[0]+"-") >= 28 {
			break
		}
	}
	h.tester.Scroll(ui.Point{X: 600, Y: 360}, 0, -480)
	for range 4 {
		h.tester.Frame()
	}
	lockedY := scrollY()

	// 继续喂完第二段，确认第二段能正常开口并放完，同时画面停在 lockedY 不动。
	for range 260 {
		select {
		case rm.gate <- 14:
		default:
		}
		drainUpdatesBrief(h, 6*time.Millisecond)
		h.tester.Frame()
		allText := strings.Join(h.tester.Texts(), "\n")
		if strings.Count(allText, "["+prefixes[1]+"-") >= 34 && !h.tester.HasText(m.BotsJobRunning()) {
			break
		}
	}
	close(rm.gate)
	afterY := scrollY()
	if math.Abs(afterY-lockedY) > 1.0 {
		t.Fatalf("追高时往上翻后画面发生了移动：locked=%.2f after=%.2f", lockedY, afterY)
	}
	allText := strings.Join(h.tester.Texts(), "\n")
	if strings.Count(allText, "["+prefixes[1]+"-") < 34 {
		t.Fatalf("追高时往上翻后，后一位没有正常开口放完：seg1Lines=%d", strings.Count(allText, "["+prefixes[1]+"-"))
	}
}
