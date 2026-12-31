// tasks_panel_rows_flow_test.go 在真实壳层中逐帧验证「后台任务」面板行样式与动效：计时、最新行输出翻滚、悬停态、无回弹展开收起弹簧、完成态图标切换与减少动效瞬切。
// 设置 PLUME_DUMP_SHOTS=<目录> 时存整页图和逐帧（深色整轮按 PLUME_DUMP_DARK=1 跑）。
package shell

import (
	"fmt"
	"image"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	panelframe "plume/internal/app/panel/frame"
	diagpanel "plume/internal/app/panel/frame/diagnostics"
	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/infra/locales"
)

const (
	tasksBuildTitle = "构建前端"
	tasksLintTitle  = "检查依赖"
	tasksWatchTitle = "监听类型检查"
	tasksLine0      = "vite v5.4 building for production..."
	tasksLine1      = "✓ 128 modules transformed."
	tasksLine2      = "dist/assets/index.js  142.31 kB"
	tasksLintLine   = "resolving 312 packages..."
	tasksLintError  = "npm ERR! missing peer dependency react@18"
	// tasksWatchLine 特意写得很长，收起时标题下一行放不下，要截断加省略号。
	tasksWatchLine = "[tsc] Found 0 errors. Watching for file changes in packages/web/src/components/partners/group-chat and 37 other directories"
)

func TestTasksPanelRowsMotion(t *testing.T) {
	for _, reduced := range []bool{false, true} {
		name := "motion"
		if reduced {
			name = "reduced"
		}
		t.Run(name, func(t *testing.T) {
			c := openModeChat(t, agent.PermissionAsk)
			h, m := c.h, locales.In("zh-Hans")
			// 测试时钟默认从 1970 年起步，任务的启动时刻却是真时间，计时会一直是 0s；这里让测试时钟从现在起步，计时照真的走。
			h.replaceTester(func() *ui.Tester {
				return ui.NewTesterWith(func() {
					h.viewRuns++
					h.ctx = ui.Current()
					h.app.view()
				}, 1240, 760, ui.TesterOptions{Now: time.Now()})
			})
			if dumpTheme() == "dark" {
				h.app.Prefs.SetTheme("dark")
				h.tester.SetDark(true)
				h.notifyAll()
			}
			if reduced {
				h.app.Prefs.SetReduceMotion("on")
				h.notifyAll()
			}
			h.settle()
			r := startTasksRows(t, h, c.sid, c.dir, name)
			panelframe.OpenTasksPanel(&h.app.panels.frame, "")
			h.applyUntil("面板列出三条在跑的任务和它们的最新一行", func() bool {
				h.tester.Frame()
				return h.tester.HasExactText(tasksLine0) && h.tester.HasExactText(tasksLintLine) && h.tester.HasExactText(tasksWatchLine)
			})
			h.tester.MoveTo(ui.Point{X: 1, Y: 1})
			h.settle()
			if w, l, b := r.row(tasksWatchTitle), r.row(tasksLintTitle), r.row(tasksBuildTitle); w.Y >= l.Y || l.Y >= b.Y {
				t.Fatalf("后起的任务应排在前面：监听 %v，检查 %v，构建 %v", w, l, b)
			}
			r.shot("tasks-rows-running")
			if !reduced {
				r.checkHover()
			}
			r.checkTimerTicks()
			r.checkExpandReverse(reduced)
			r.checkLineSwap("go1", tasksLine0, tasksLine1, reduced, "line1")
			if strings.Contains(strings.Join(h.tester.Texts(), "\n"), "\x1b") {
				t.Fatalf("最新一行不该带颜色控制符：%q", h.tester.Texts())
			}
			r.checkLineSwap("go2", tasksLine1, tasksLine2, reduced, "line2")
			if h.tester.HasText("42.10 kB") {
				t.Fatalf("\\r 覆盖的进度只该留最后一次：%q", h.tester.Texts())
			}
			// 构建顺利跑完：对勾，停一会儿挪去「已结束」，「运行中」从 3 滚到 2。
			r.checkFinish(finishCase{
				job: r.build, title: tasksBuildTitle, gate: "done", kind: "check", what: "对勾", marker: okPixels,
				countTitle: m.DiagJobRunning(), countFirst: tasksWatchTitle,
			}, reduced)
			// 检查依赖出错退出：叉，停一会儿挪去「已结束」，「已结束」从 1 滚到 2。
			r.checkFinish(finishCase{
				job: r.lint, title: tasksLintTitle, gate: "fail", kind: "cross", what: "叉", marker: dangerPixels,
				countTitle: m.DiagJobEnded(), countFirst: tasksLintTitle, closing: tasksLintError,
			}, reduced)
			if !h.tester.HasText(m.DiagExitCode()+" 1") || !h.tester.HasExactText(tasksBuildTitle) {
				t.Fatalf("跑完的两条都应挪去「已结束」，出错的写退出码：%q", h.tester.Texts())
			}
			h.tester.MoveTo(ui.Point{X: 1, Y: 1})
			h.settle()
			r.shot("tasks-rows-done")
		})
	}
}

// tasksRows 是逐帧验收用的三条后台任务：build 按闸门文件一步步输出，最后退出 0；lint 等闸门后报错退出 1；
// watch 写一行很长的输出后一直跑到测试结束。
type tasksRows struct {
	t                  *testing.T
	h                  *harness
	sid, dir, root     string
	variant            string
	build, lint, watch bgjobs.JobSnapshot
	shotsDir           string
	framesToKeepLine   []int
}

func startTasksRows(t *testing.T, h *harness, sid, dir, variant string) *tasksRows {
	t.Helper()
	scripts := map[string]string{
		"build.sh": "echo '" + tasksLine0 + "'\n" +
			"until [ -f go1 ]; do sleep 0.05; done\n" +
			"printf '\\033[32m✓\\033[0m 128 modules transformed.\\n'\n" +
			"until [ -f go2 ]; do sleep 0.05; done\n" +
			"printf 'dist/assets/index.js  42.10 kB\\rdist/assets/index.js  142.31 kB\\n'\n" +
			"until [ -f done ]; do sleep 0.05; done\n",
		"lint.sh":  "echo '" + tasksLintLine + "'\nuntil [ -f fail ]; do sleep 0.05; done\necho '" + tasksLintError + "'\nexit 1\n",
		"watch.sh": "echo '" + tasksWatchLine + "'\nuntil [ -f stop ]; do sleep 0.05; done\n",
	}
	for name, body := range scripts {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r := &tasksRows{
		t: t, h: h, sid: sid, dir: dir, variant: variant,
		root:             h.app.RT.Data.ScratchMgr.Root(),
		shotsDir:         strings.TrimSpace(os.Getenv("PLUME_DUMP_SHOTS")),
		framesToKeepLine: []int{0, 1, 2, 4, 6, 8, 12},
	}
	launch := func(cmd, desc string) bgjobs.JobSnapshot {
		job, err := h.app.RT.Ext.BgJobs.Launch(bgjobs.LaunchRequest{SessionID: sid, Kind: bgjobs.KindCommand, Command: cmd, Description: desc, CWD: dir})
		if err != nil {
			t.Fatalf("起后台任务 %s 失败：%v", desc, err)
		}
		t.Cleanup(func() { _ = h.app.RT.Ext.BgJobs.Kill(job.ID, true) })
		time.Sleep(5 * time.Millisecond)
		return job
	}
	r.build = launch("sh build.sh", tasksBuildTitle)
	r.lint = launch("sh lint.sh", tasksLintTitle)
	r.watch = launch("sh watch.sh", tasksWatchTitle)
	r.waitLog(r.build, tasksLine0)
	r.waitLog(r.lint, tasksLintLine)
	r.waitLog(r.watch, tasksWatchLine)
	return r
}

// waitLog 等任务日志的最后一行写成 want：只按真实时间等、处理后台事件，不出帧，测试时钟不走，面板这时不会去读。
func (r *tasksRows) waitLog(job bgjobs.JobSnapshot, want string) {
	r.t.Helper()
	r.h.applyUntil("日志写到「"+want+"」", func() bool {
		line, _ := bgjobs.ReadLastLine(job.LogPath, r.root)
		return line == want
	})
}

func (r *tasksRows) gate(name string) {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(r.dir, name), nil, 0o600); err != nil {
		r.t.Fatal(err)
	}
}

func (r *tasksRows) finished(id string) bool {
	for _, j := range r.h.app.RT.Ext.BgJobs.List(r.sid) {
		if j.ID == id {
			return j.FinishedAt != nil
		}
	}
	return false
}

// row 是标题为 title 的那行行头里的开关（图标、标题、来源那一块）。
func (r *tasksRows) row(title string) ui.Rect {
	r.t.Helper()
	info, ok := r.h.tester.AccessByRole(ui.RoleButton, title)
	if !ok {
		r.t.Fatalf("面板里应有「%s」这一行：%q", title, r.h.tester.Texts())
	}
	return info.Bounds
}

// shot 存一张整页图；减少动效那一轮的文件名多带 -reduced。
func (r *tasksRows) shot(name string) {
	if r.variant == "reduced" {
		name += "-reduced"
	}
	if r.shotsDir != "" {
		dumpMenuShot(r.t, r.shotsDir, name+"-"+dumpTheme(), r.h.tester)
	}
}

// checkHover 悬停整行时整行轻微高亮；再悬停到停止按钮上，按钮自己的底色浮出、图标变深，看得出是按钮。
func (r *tasksRows) checkHover() {
	r.t.Helper()
	h := r.h
	w := r.row(tasksWatchTitle)
	h.tester.MoveTo(ui.Point{X: w.X + w.W/2, Y: w.Y + w.H/2})
	h.settle()
	rowHover := h.tester.Image()
	r.shot("tasks-rows-hover")
	stop, ok := h.tester.AccessByRole(ui.RoleButton, locales.In("zh-Hans").DiagStop())
	if !ok || stop.Bounds.Y < w.Y-4 || stop.Bounds.Y > w.Y+w.H {
		r.t.Fatalf("监听那行右侧应常显停止按钮：%+v", stop)
	}
	b := stop.Bounds
	h.tester.MoveTo(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	h.settle()
	r.shot("tasks-rows-hover-stop")
	rect := image.Rect(int(b.X), int(b.Y), int(b.X+b.W), int(b.Y+b.H))
	after := h.tester.Image()
	if d := slotDiff(rowHover, after, rect); d < 10 {
		r.t.Fatalf("悬停到停止按钮上图标应明显变深，只变了 %d 个像素", d)
	}
	if d, half := diffOver(rowHover, after, rect, 6), rect.Dx()*rect.Dy()/2; d < half {
		r.t.Fatalf("悬停到停止按钮上应浮出按钮底色，盖住按钮大半块，只变了 %d 个像素（要 %d）", d, half)
	}
	h.tester.MoveTo(ui.Point{X: 1, Y: 1})
	h.settle()
}

// diffOver 数 r 内两张图任一通道差过 over 的像素。按钮悬停底色只比整行悬停深一档，差不到 slotDiff 的 30，单独数。
func diffOver(a, b image.Image, r image.Rectangle, over int) int {
	n := 0
	r = r.Intersect(a.Bounds()).Intersect(b.Bounds())
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			ar, ag, ab, _ := a.At(x, y).RGBA()
			br, bg, bb, _ := b.At(x, y).RGBA()
			if max(absDiff8(ar, br), absDiff8(ag, bg), absDiff8(ab, bb)) > over {
				n++
			}
		}
	}
	return n
}

// checkTimerTicks 逐帧往前走三跳：构建那行的计时每跳加一秒，两跳之间隔一秒。面板每秒取一次时刻来算，取的时刻和任务
// 起跑不在同一个整秒上，所以读数可以比此刻算出来的慢一格，但不能超前，也不能慢两格。
func (r *tasksRows) checkTimerTicks() {
	r.t.Helper()
	h := r.h
	exact := func(d time.Duration) string { return diagpanel.FormatElapsedSec(r.build.StartedAt, h.now().Add(d)) }
	// 前面刚快进过几秒，起步读数可能还慢一格；先等它自己跳一次，从那一刻开始量。
	prev := r.timerOf(tasksBuildTitle)
	for i := 0; r.timerOf(tasksBuildTitle) == prev; i++ {
		if i > 90 {
			r.t.Fatalf("计时应每秒走一格，等了一秒半还是 %s", prev)
		}
		h.tester.Frame()
	}
	prev, last := r.timerOf(tasksBuildTitle), h.now()
	for k := range 3 {
		for i := 0; ; i++ {
			if i > 90 {
				r.t.Fatalf("计时应每秒走一格，等了一秒半还是 %s", prev)
			}
			h.tester.Frame()
			cur := r.timerOf(tasksBuildTitle)
			if cur != exact(0) && cur != exact(-time.Second) {
				r.t.Fatalf("计时读数 %s 应是此刻的 %s 或慢一格", cur, exact(0))
			}
			if cur != prev {
				// 每跳隔一秒再多不到一帧；上一跳贴着整秒边界时，多出的这点会跨过两个整秒，读数该加二。
				step := int((last.Sub(r.build.StartedAt)%time.Second + h.now().Sub(last)) / time.Second)
				if prevSec, curSec := elapsedSec(r.t, prev), elapsedSec(r.t, cur); curSec != prevSec+step {
					r.t.Fatalf("计时这一跳应加 %d 秒：%s → %s", step, prev, cur)
				}
				prev = cur
				break
			}
		}
		if gap := h.now().Sub(last); gap < 900*time.Millisecond || gap > 1100*time.Millisecond {
			r.t.Fatalf("两跳之间应隔一秒，实际 %v", gap)
		}
		last = h.now()
		r.frameShot("timer", k, []int{0, 1, 2})
	}
}

// timerOf 读「title」那一行右侧的计时：和这一行的标题在同一条横线上、读起来像「12s」的那段字。
func (r *tasksRows) timerOf(title string) string {
	r.t.Helper()
	row := r.row(title)
	for _, info := range r.h.tester.AccessAll() {
		b := info.Bounds
		if mid := b.Y + b.H/2; mid > row.Y && mid < row.Y+row.H && b.X > row.X+row.W && elapsedPattern.MatchString(info.Name) {
			return info.Name
		}
	}
	r.t.Fatalf("「%s」那一行右侧应有计时：%q", title, r.h.tester.Texts())
	return ""
}

var elapsedPattern = regexp.MustCompile(`^\d+s$`)

// elapsedSec 把「12s」读回秒数；一分钟以内的计时只有这种写法。
func elapsedSec(t *testing.T, text string) int {
	t.Helper()
	n, err := strconv.Atoi(strings.TrimSuffix(text, "s"))
	if err != nil {
		t.Fatalf("计时读数 %q 应形如 12s", text)
	}
	return n
}

// frameShot 存第 i 帧（在 keep 里时）；减少动效只存头两帧，看得出是直接换的就够了。
func (r *tasksRows) frameShot(kind string, i int, keep []int) {
	if r.variant == "reduced" {
		keep = []int{0, 1}
	}
	if r.shotsDir != "" && slices.Contains(keep, i) {
		dumpMenuShot(r.t, r.shotsDir, fmt.Sprintf("tasks-%s-%s-f%02d-%s", kind, r.variant, i, dumpTheme()), r.h.tester)
	}
}

// checkExpandReverse 点开排在前面的监听任务，弹簧走几帧后再点收起：下面那行的位置逐帧连续变化，反向时从当前高度接着走，
// 不跳到底也不跳回原处；完整展开时不冲过头。减少动效时一下展开、一下收起。
func (r *tasksRows) checkExpandReverse(reduced bool) {
	r.t.Helper()
	h := r.h
	base := r.row(tasksBuildTitle).Y
	offset := func() float32 { return r.row(tasksBuildTitle).Y - base }
	click := func() {
		w := r.row(tasksWatchTitle)
		h.tester.ClickAt(ui.Point{X: w.X + w.W/2, Y: w.Y + w.H/2})
		h.tester.MoveTo(ui.Point{X: 1, Y: 1})
	}
	keep := []int{0, 1, 2, 3, 4, 5, 6, 8, 10, 14, 20}
	var ys []float32
	click()
	const openFrames = 5
	for i := range openFrames {
		h.tester.Frame()
		ys = append(ys, offset())
		r.frameShot("expand", i, keep)
	}
	click()
	for i := range 40 {
		h.tester.Frame()
		ys = append(ys, offset())
		r.frameShot("expand", openFrames+i, keep)
	}
	if ys[len(ys)-1] != 0 {
		r.t.Fatalf("收起后下面那行应回到原处：%v", ys)
	}
	// 再完整展开一次量出展开后的高度，顺便看弹簧不冲过头。
	click()
	var full []float32
	for range 40 {
		h.tester.Frame()
		full = append(full, offset())
	}
	top := full[len(full)-1]
	if top <= 20 {
		r.t.Fatalf("展开后应在细分隔线下列出命令和输出：%v", full)
	}
	r.shot("tasks-rows-expanded")
	click()
	h.settle()
	if offset() != 0 {
		r.t.Fatalf("再收起后下面那行应回到原处：%v", offset())
	}
	if reduced {
		if ys[0] != top || ys[openFrames-1] != top || ys[openFrames] != 0 || full[0] != top {
			r.t.Fatalf("减少动效时展开收起应直接切换：中途反向 %v，完整展开 %v", ys, full)
		}
		return
	}
	if slices.Max(full) > top+0.5 {
		r.t.Fatalf("展开的弹簧不该冲过头：%v（终点 %v）", full, top)
	}
	peak := slices.Max(ys[:openFrames+2])
	if ys[0] <= 0 || ys[0] >= top || peak >= top*0.95 {
		r.t.Fatalf("展开应逐帧变高，中途反向时还没展开完：%v（展开后 %v）", ys, top)
	}
	step := float32(0)
	for i := 1; i < openFrames; i++ {
		step = max(step, ys[i]-ys[i-1])
	}
	for i := 1; i < len(ys); i++ {
		if d := ys[i] - ys[i-1]; d > step*1.5+1 || -d > top/2 {
			r.t.Fatalf("中途反向应从当前高度接着走，不该跳：第 %d 帧 %v → %v（%v）", i, ys[i-1], ys[i], ys)
		}
	}
}

// drainUpdates 消费当前已送回主线程队列的异步回调（如后台任务日志最新行读盘结果）。
func (r *tasksRows) drainUpdates() bool {
	ran := false
	for {
		select {
		case fn := <-r.h.updates:
			fn()
			ran = true
		default:
			return ran
		}
	}
}

// waitOneUpdate 等待一条后台异步回包落主线程并排空其余就绪项，避免虚拟时钟快进过快错过异步读盘结果。
func (r *tasksRows) waitOneUpdate(timeout time.Duration) bool {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case fn := <-r.h.updates:
		fn()
		r.drainUpdates()
		return true
	case <-timer.C:
		return false
	}
}

// checkLineSwap 放开闸门 gate 让构建任务写出新的一行，再逐帧走到面板这一跳读到它：有动效时旧行往上淡出、新行从下方淡入，
// 有几帧是两者之间的样子；减少动效时第一帧就换好，新字在。
func (r *tasksRows) checkLineSwap(gate, oldLine, newLine string, reduced bool, kind string) {
	r.t.Helper()
	h := r.h
	at, ok := h.tester.Find(oldLine)
	if !ok {
		r.t.Fatalf("换行前标题下应是「%s」：%q", oldLine, h.tester.Texts())
	}
	region := image.Rect(int(at.X)-2, int(at.Y)-5, int(at.X)+300, int(at.Y+at.H)+5)
	before := h.tester.Image()
	r.gate(gate)
	r.waitLog(r.build, newLine)
	start := h.now()
	waitedAsync := 0
	for i := 0; ; i++ {
		if i > 120 {
			r.t.Fatalf("面板每秒读一次最新一行，两秒内应换成「%s」：%q", newLine, h.tester.Texts())
		}
		r.drainUpdates()
		h.tester.Frame()
		if h.tester.HasExactText(newLine) {
			break
		}
		// 面板每秒 tick 异步读盘后经 h.updates 回传主线程；虚拟时钟跨过 1.1 秒仍未见新行时短暂等待回包，避免快机空转错过。
		if waitedAsync < 5 && h.now().Sub(start) >= 1100*time.Millisecond {
			waitedAsync++
			r.waitOneUpdate(200 * time.Millisecond)
		}
	}
	frames := []*image.RGBA{h.tester.Image()}
	r.frameShot(kind, 0, r.framesToKeepLine)
	for i := 1; i < 20; i++ {
		h.tester.Frame()
		frames = append(frames, h.tester.Image())
		r.frameShot(kind, i, r.framesToKeepLine)
	}
	after := frames[len(frames)-1]
	if h.tester.HasExactText(oldLine) || !h.tester.HasExactText(newLine) {
		r.t.Fatalf("换完后标题下只该是「%s」：%q", newLine, h.tester.Texts())
	}
	if slotDiff(before, after, region) == 0 {
		r.t.Fatalf("换行前后这一行应不一样")
	}
	if reduced {
		if d := slotDiff(frames[0], after, region); d != 0 {
			r.t.Fatalf("减少动效时应直接换成新的一行，第一帧还差 %d 个像素", d)
		}
		return
	}
	mid := 0
	for _, f := range frames[:len(frames)-1] {
		if slotDiff(f, before, region) > 0 && slotDiff(f, after, region) > 0 {
			mid++
		}
	}
	if mid < 3 {
		r.t.Fatalf("换行应旧行淡出、新行淡入走几帧，不是一下换掉：中间帧 %d", mid)
	}
}

// finishCase 是一次「任务跑完」：放开 job 的闸门 gate，行首该换成 marker 数得出的那种颜色的图标（对勾绿、叉红），
// 停够后挪去「已结束」，countTitle 那组的条数滚动；countFirst 是挪完后那一组的第一行，用来找组头。
type finishCase struct {
	job                    bgjobs.JobSnapshot
	title, gate, kind      string
	what                   string
	marker                 func(image.Image, image.Rectangle) int
	countTitle, countFirst string
	closing                string // 收尾时才打出来的那行，挪走前要换上来；最后一行早已显示的留空
}

// checkFinish 放开闸门：行首的运行指示缩放淡换成对勾（描一次）或叉；它在「运行中」原地停一会儿（看得见对勾或叉）再挪去「已结束」，
// 这时组的条数滚动。减少动效时图标和条数都直接换。
func (r *tasksRows) checkFinish(fc finishCase, reduced bool) {
	r.t.Helper()
	h := r.h
	b := r.row(fc.title)
	cy := int(b.Y + b.H/2)
	slot := image.Rect(int(b.X)-2, cy-9, int(b.X)+16, cy+9)
	if n := fc.marker(h.tester.Image(), slot); n != 0 {
		r.t.Fatalf("在跑时行首不该已经有%s的颜色：%d", fc.what, n)
	}

	r.gate(fc.gate)
	h.applyUntil(fc.title+"跑完", func() bool { return r.finished(fc.job.ID) })
	keep := []int{0, 1, 2, 3, 4, 6, 8, 12, 23}
	h.applyUntil("面板看到"+fc.title+"跑完", func() bool {
		h.tester.Frame()
		return fc.marker(h.tester.Image(), slot) > 0
	})
	doneAt := h.now()
	counts := []int{fc.marker(h.tester.Image(), slot)}
	r.frameShot(fc.kind, 0, keep)
	for i := 1; i < 24; i++ {
		h.tester.Frame()
		counts = append(counts, fc.marker(h.tester.Image(), slot))
		r.frameShot(fc.kind, i, keep)
	}
	assertGlyphAppears(r.t, fc.what, counts, reduced)
	if b2 := r.row(fc.title); b2.Y != b.Y {
		r.t.Fatalf("刚跑完的任务应先停在原处：%v → %v", b, b2)
	}

	// 停够了挪去「已结束」：从挪动的那一帧起看组头的条数。停着的时候收尾那行（比如报错原文）要换上来，换好后存一张。
	shownAt := -1
	waitedClosing := 0
	for i := 0; r.row(fc.title).Y == b.Y; i++ {
		if i > 200 {
			r.t.Fatalf("跑完的任务停够后应挪去「已结束」：%q", h.tester.Texts())
		}
		r.drainUpdates()
		h.tester.Frame()
		if shownAt < 0 && fc.closing != "" && h.tester.HasExactText(fc.closing) {
			shownAt = i
		}
		// 收尾行依赖停留期间的 1 秒 tick 异步读盘回传；跨过 1.1 秒仍未收到时短暂等待回包，避免虚拟时钟提前跑完停留窗口。
		if shownAt < 0 && fc.closing != "" && waitedClosing < 5 && h.now().Sub(doneAt) >= 1100*time.Millisecond {
			waitedClosing++
			r.waitOneUpdate(200 * time.Millisecond)
		}
		if shownAt >= 0 && i == shownAt+20 && r.row(fc.title).Y == b.Y {
			r.shot("tasks-rows-held-" + fc.kind)
		}
	}
	if fc.closing != "" && shownAt < 0 {
		r.t.Fatalf("收尾那行「%s」应在挪去「已结束」之前换上来：%q", fc.closing, h.tester.Texts())
	}
	if held := h.now().Sub(doneAt); held < 1500*time.Millisecond {
		r.t.Fatalf("跑完的任务应在「运行中」停一会儿再挪走，只停了 %v", held)
	}
	kind := "count-" + fc.kind
	keepCount := []int{0, 1, 2, 3, 4, 6, 8, 15}
	frames := []*image.RGBA{h.tester.Image()}
	r.frameShot(kind, 0, keepCount)
	for i := 1; i < 16; i++ {
		h.tester.Frame()
		frames = append(frames, h.tester.Image())
		r.frameShot(kind, i, keepCount)
	}
	countAt := r.groupCount(fc.countTitle, r.row(fc.countFirst))
	first, after := frames[0], frames[len(frames)-1]
	if slotDiff(first, after, countAt) == 0 && !reduced {
		r.t.Fatalf("挪组后「%s」的条数应变", fc.countTitle)
	}
	if reduced {
		if d := slotDiff(first, after, countAt); d != 0 {
			r.t.Fatalf("减少动效时条数应直接换，第一帧还差 %d 个像素", d)
		}
		return
	}
	mid := 0
	for _, f := range frames[1 : len(frames)-1] {
		if slotDiff(f, first, countAt) > 0 && slotDiff(f, after, countAt) > 0 {
			mid++
		}
	}
	if mid < 3 {
		r.t.Fatalf("「%s」的条数应滚动走几帧，不是一下换掉：中间帧 %d", fc.countTitle, mid)
	}
}

// assertGlyphAppears 断言跑完后行首换上的图标（对勾或叉）出现：有动效时逐帧变多、有中间帧；减少动效时第一帧就画全。
func assertGlyphAppears(t *testing.T, what string, counts []int, reduced bool) {
	t.Helper()
	final := counts[len(counts)-1]
	if final < 8 {
		t.Fatalf("跑完后行首应画出%s：%v", what, counts)
	}
	if reduced {
		if counts[0] != final {
			t.Fatalf("减少动效时%s应直接画全：%v", what, counts)
		}
		return
	}
	mid := 0
	for i, n := range counts {
		if i > 0 && n+final/10 < counts[i-1] {
			t.Fatalf("%s应逐帧画出，不该回头：%v", what, counts)
		}
		if n > 0 && n < final {
			mid++
		}
	}
	if counts[0] >= final || mid < 2 {
		t.Fatalf("%s应缩放淡入，而不是一下出现：%v", what, counts)
	}
}

// dangerPixels 数图里 r 这块偏红的像素，叉用危险色画，其余图标是灰的或蓝紫的。
func dangerPixels(img image.Image, r image.Rectangle) int {
	n := 0
	r = r.Intersect(img.Bounds())
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			cr, cg, cb, _ := img.At(x, y).RGBA()
			if red := int(cr >> 8); red > int(cg>>8)+50 && red > int(cb>>8)+40 {
				n++
			}
		}
	}
	return n
}

// groupCount 是组头「title」连同后面条数的范围：组头在这一组第一行的上方；能收起的组头是一整个按钮，所以连标题一起框上，
// 标题不变，变的只有条数。
func (r *tasksRows) groupCount(title string, firstRow ui.Rect) image.Rectangle {
	r.t.Helper()
	for _, info := range r.h.tester.AccessAll() {
		b := info.Bounds
		if info.Name == title && b.Y < firstRow.Y && firstRow.Y-b.Y < 40 && b.X < firstRow.X {
			return image.Rect(int(b.X)-2, int(b.Y)-3, int(b.X+b.W)+30, int(b.Y+b.H)+3)
		}
	}
	r.t.Fatalf("没找到组头「%s」：%q", title, r.h.tester.Texts())
	return image.Rectangle{}
}
