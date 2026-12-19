// tasks_panel_rows_e2e_test.go 在真实壳里逐帧验收「后台任务」面板一行的动效：收起时标题下是最新一行输出（去掉颜色控制符，
// \r 覆盖的取最后一次），换行时旧行往上淡出、新行从下方淡入；展开收起走不回弹的弹簧，中途反向从当前高度接着走；任务跑完时
// 行首的运行指示缩放淡换成对勾并描一次，停一会儿再挪去「已结束」，「运行中」的条数滚动。开了「减少动效」都直接切换，字不丢。
// 设置 PLUME_DUMP_BOTS_GROUP_SHOTS=<目录> 时存整页图和逐帧（深色整轮按 PLUME_DUMP_BOTS_DARK=1 跑）。
package shell

import (
	"fmt"
	"image"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	panelframe "plume/internal/app/panel/frame"
	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/infra/locales"
)

const (
	tasksBuildTitle = "构建前端"
	tasksWatchTitle = "监听类型检查"
	tasksLine0      = "vite v5.4 building for production..."
	tasksLine1      = "✓ 128 modules transformed."
	tasksLine2      = "dist/assets/index.js  142.31 kB"
	tasksWatchLine  = "watching for file changes..."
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
			if dumpTheme() == "dark" {
				h.app.Prefs.Theme = "dark"
				h.tester.SetDark(true)
				h.notifyAll()
			}
			if reduced {
				h.app.Prefs.ReduceMotion = "on"
				h.notifyAll()
			}
			r := startTasksRows(t, h, c.sid, c.dir, name)
			panelframe.OpenTasksPanel(&h.app.App, &h.app.panels.frame, "")
			h.applyUntil("面板列出两条在跑的任务和它们的最新一行", func() bool {
				h.tester.Frame()
				return h.tester.HasExactText(tasksLine0) && h.tester.HasExactText(tasksWatchLine)
			})
			h.tester.MoveTo(ui.Point{X: 1, Y: 1})
			h.settle()
			if b, w := r.row(tasksBuildTitle), r.row(tasksWatchTitle); w.Y >= b.Y {
				t.Fatalf("后起的任务应排在前面：监听 %v，构建 %v", w, b)
			}
			r.shot("tasks-rows-running")
			if !reduced {
				w := r.row(tasksWatchTitle)
				h.tester.MoveTo(ui.Point{X: w.X + w.W/2, Y: w.Y + w.H/2})
				h.settle()
				r.shot("tasks-rows-hover")
				h.tester.MoveTo(ui.Point{X: 1, Y: 1})
				h.settle()
			}

			r.checkExpandReverse(reduced)
			r.checkLineSwap("go1", tasksLine0, tasksLine1, reduced, "line1")
			if strings.Contains(strings.Join(h.tester.Texts(), "\n"), "\x1b") {
				t.Fatalf("最新一行不该带颜色控制符：%q", h.tester.Texts())
			}
			r.checkLineSwap("go2", tasksLine1, tasksLine2, reduced, "line2")
			if h.tester.HasText("42.10 kB") {
				t.Fatalf("\\r 覆盖的进度只该留最后一次：%q", h.tester.Texts())
			}
			r.checkFinishAndMove(reduced)
			if !h.tester.HasText(m.DiagJobEnded()) || !h.tester.HasExactText(tasksBuildTitle) {
				t.Fatalf("跑完的任务停够后应挪去「已结束」：%q", h.tester.Texts())
			}
			h.tester.MoveTo(ui.Point{X: 1, Y: 1})
			h.settle()
			r.shot("tasks-rows-done")
		})
	}
}

// tasksRows 是逐帧验收用的两条后台任务：build 按闸门文件一步步输出，最后退出 0；watch 一直跑到测试结束。
type tasksRows struct {
	t                *testing.T
	h                *harness
	sid, dir, root   string
	variant          string
	build, watch     bgjobs.JobSnapshot
	shotsDir         string
	framesToKeepLine []int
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
		shotsDir:         strings.TrimSpace(os.Getenv("PLUME_DUMP_BOTS_GROUP_SHOTS")),
		framesToKeepLine: []int{0, 1, 2, 4, 6, 8, 12},
	}
	launch := func(cmd, desc string) bgjobs.JobSnapshot {
		job, err := h.app.RT.Ext.BgJobs.Launch(bgjobs.LaunchRequest{SessionID: sid, Kind: bgjobs.KindCommand, Command: cmd, Description: desc, CWD: dir})
		if err != nil {
			t.Fatalf("起后台任务 %s 失败：%v", desc, err)
		}
		t.Cleanup(func() { _ = h.app.RT.Ext.BgJobs.Kill(job.ID, true) })
		return job
	}
	r.build = launch("sh build.sh", tasksBuildTitle)
	time.Sleep(5 * time.Millisecond)
	r.watch = launch("sh watch.sh", tasksWatchTitle)
	r.waitLog(r.build, tasksLine0)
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

func (r *tasksRows) shot(name string) {
	if r.shotsDir != "" {
		dumpMenuShot(r.t, r.shotsDir, name+"-"+dumpTheme(), r.h.tester)
	}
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
	for i := 0; !h.tester.HasExactText(newLine); i++ {
		if i > 120 {
			r.t.Fatalf("面板每秒读一次最新一行，两秒内应换成「%s」：%q", newLine, h.tester.Texts())
		}
		h.tester.Frame()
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

// checkFinishAndMove 放开构建任务的最后一道闸门：行首的运行指示缩放淡换成对勾并描一次；它在「运行中」停一会儿（看得见对勾）
// 再挪去「已结束」，这时「运行中」的条数从 2 滚到 1。减少动效时对勾和条数都直接换。
func (r *tasksRows) checkFinishAndMove(reduced bool) {
	r.t.Helper()
	h, m := r.h, locales.In("zh-Hans")
	b := r.row(tasksBuildTitle)
	cy := int(b.Y + b.H/2)
	slot := image.Rect(int(b.X)-2, cy-9, int(b.X)+16, cy+9)
	countAt := r.groupCount(m.DiagJobRunning(), r.row(tasksWatchTitle))
	countBefore := h.tester.Image()
	if g := okPixels(countBefore, slot); g != 0 {
		r.t.Fatalf("在跑时行首不该有绿色：%d", g)
	}

	r.gate("done")
	h.applyUntil("构建任务跑完", func() bool { return r.finished(r.build.ID) })
	var greens []int
	keep := []int{0, 1, 2, 3, 4, 6, 8, 12, 23}
	h.applyUntil("面板看到构建任务跑完", func() bool {
		h.tester.Frame()
		return okPixels(h.tester.Image(), slot) > 0
	})
	checkAt := h.now()
	greens = append(greens, okPixels(h.tester.Image(), slot))
	r.frameShot("check", 0, keep)
	for i := 1; i < 24; i++ {
		h.tester.Frame()
		greens = append(greens, okPixels(h.tester.Image(), slot))
		r.frameShot("check", i, keep)
	}
	assertCheckAppears(r.t, greens, reduced)
	if b2 := r.row(tasksBuildTitle); b2.Y != b.Y {
		r.t.Fatalf("刚跑完的任务应先停在原处：%v → %v", b, b2)
	}

	// 停够了挪去「已结束」，「运行中」的条数开始滚动。
	var frames []*image.RGBA
	for i := 0; ; i++ {
		if i > 200 {
			r.t.Fatalf("跑完的任务停够后应挪去「已结束」：%q", h.tester.Texts())
		}
		h.tester.Frame()
		if slotDiff(countBefore, h.tester.Image(), countAt) > 0 {
			break
		}
	}
	if held := h.now().Sub(checkAt); held < 1500*time.Millisecond {
		r.t.Fatalf("跑完的任务应在「运行中」停一会儿再挪走，只停了 %v", held)
	}
	keepCount := []int{0, 1, 2, 3, 4, 6, 8, 15}
	frames = append(frames, h.tester.Image())
	r.frameShot("count", 0, keepCount)
	for i := 1; i < 16; i++ {
		h.tester.Frame()
		frames = append(frames, h.tester.Image())
		r.frameShot("count", i, keepCount)
	}
	after := frames[len(frames)-1]
	if reduced {
		if d := slotDiff(frames[0], after, countAt); d != 0 {
			r.t.Fatalf("减少动效时条数应直接换，第一帧还差 %d 个像素", d)
		}
		return
	}
	mid := 0
	for _, f := range frames[:len(frames)-1] {
		if slotDiff(f, countBefore, countAt) > 0 && slotDiff(f, after, countAt) > 0 {
			mid++
		}
	}
	if mid < 3 {
		r.t.Fatalf("条数应滚动走几帧，不是一下换掉：中间帧 %d", mid)
	}
}

// groupCount 是组头「title」后面条数所在的范围：组头那段字在这一组第一行的上方。
func (r *tasksRows) groupCount(title string, firstRow ui.Rect) image.Rectangle {
	r.t.Helper()
	for _, info := range r.h.tester.AccessAll() {
		b := info.Bounds
		if info.Name == title && b.Y < firstRow.Y && firstRow.Y-b.Y < 40 && b.X < firstRow.X {
			return image.Rect(int(b.X+b.W), int(b.Y)-3, int(b.X+b.W)+28, int(b.Y+b.H)+3)
		}
	}
	r.t.Fatalf("没找到组头「%s」：%q", title, r.h.tester.Texts())
	return image.Rectangle{}
}
