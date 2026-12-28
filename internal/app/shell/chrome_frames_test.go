// chrome_frames_test.go 在任意宿主系统上对三端（含 Linux 按钮在左）主窗口做全场景逐帧断言：
// 不重叠、不侵入窗口按钮区、单向零反转、无单帧跳变（边缘跟随按容器边缘位移为准）、停稳 3s 无尾跳、悬停按下稳固。
package shell

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	panelframe "plume/internal/app/panel/frame"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

type frameElem struct {
	id                 string
	name               string
	region             string // top, side, body
	role               int    // 1=按钮 2=顶行文字 4=分隔条
	followPanelTopLeft bool   // 面板顶栏左段跟随左缘的元素：项目切换器、标签、标签关闭按钮、「＋」
	b                  ui.Rect
	u                  ui.Rect
}

type frameSnap struct {
	elems             map[string]frameElem
	winW              float32
	sideEdgeX         float32
	panelEdgeX        float32
	panelPickerEdgeX  float32
	hasPanelPicker    bool
	panelTabListEdgeX float32
	hasPanelTabList   bool
	stageW            float32
	drawerEdgeX       float32
	panelOpen         bool
	panelClipW        float32
}

type frameScene struct {
	kind   string // side, panel, drag, resize, pill, page, fs, drawer, hover
	name   string
	frames []frameSnap
	hover  string
}

func frameElemKey(name string, b ui.Rect, winW float32, m locales.Messages) string {
	switch {
	case strings.Contains(name, "侧边栏") && !strings.Contains(name, "宽"):
		return "侧栏开关"
	case name == m.PanelToggleOpen() || name == m.PanelToggleClose():
		return "面板开关"
	case strings.HasPrefix(name, "更新 v"), strings.HasPrefix(name, "下载中"), strings.HasPrefix(name, "已暂停"), name == "重启后更新", name == "更新失败":
		if winW > 0 && b.X >= winW-320 {
			return "更新按钮#角"
		}
		return "更新按钮"
	case name == m.PanelFullScreenLabel() || name == m.PanelExitFullScreenLabel():
		return "面板全屏"
	}
	if r := []rune(name); len(r) > 22 {
		return string(r[:22])
	}
	return name
}

func frameSmoothstep01(t float32) float32 {
	u := min(float32(1), max(float32(0), t))
	return u * u * (3 - 2*u)
}

// framePanelTopAlpha 与 panel_view.go 的 panelTopClipAlpha 保持一致，用来排除收起/打开末段已淡隐的面板顶部控件。
func framePanelTopAlpha(clipW, pp float32, open bool) float32 {
	if pp >= 0.999 {
		return 1
	}
	wAlpha := frameSmoothstep01((clipW - 76) / 72)
	if wAlpha <= 0 {
		return 0
	}
	if open {
		return min(wAlpha, frameSmoothstep01((pp-0.18)/0.56))
	}
	return min(wAlpha, frameSmoothstep01((pp-0.42)/0.50))
}

func isPanelHeaderControlName(name string, m locales.Messages) bool {
	return name == "面板全屏" ||
		name == m.PanelAddLabel() ||
		name == m.PanelPopoutLabel() ||
		name == m.ProjectPickerLabel() ||
		name == m.PanelTabListLabel()
}

type frameRig struct {
	t                 *testing.T
	h                 *harness
	prof              chromeTestProfile
	m                 locales.Messages
	winW              float32
	scenes            int
	cur               *frameScene
	panelOpen         bool
	panelClosedStageW float32
	panelOpenDiff     float32
}

func (r *frameRig) panelClipW() float32 {
	edge := r.panelEdgeX()
	if edge <= 0 {
		return 0
	}
	rightPad := r.prof.rightZone + 36
	return max(float32(0), r.winW-rightPad-edge)
}

func (r *frameRig) sideEdgeX() float32 {
	if r.h.app.mainFrameHandle.Valid() {
		return r.h.app.mainFrameHandle.Bounds().X
	}
	return 0
}

func (r *frameRig) panelEdgeX() float32 {
	if r.h.app.mainFrameHandle.Valid() && r.h.app.ChatSplit.StageW > 0 {
		return r.h.app.mainFrameHandle.Bounds().X + r.h.app.ChatSplit.StageW
	}
	return 0
}

func isPanelTopLeftFollower(role ui.AccessRole, rawName string, m locales.Messages) bool {
	switch role {
	case ui.RoleTab:
		return true
	case ui.RoleButton:
		if rawName == m.ProjectPickerLabel() || rawName == m.PanelAddLabel() {
			return true
		}
		if before, after, ok := strings.Cut(m.PanelCloseTabLabel("\x00"), "\x00"); ok && (before != "" || after != "") {
			return len(rawName) > len(before)+len(after) &&
				strings.HasPrefix(rawName, before) &&
				strings.HasSuffix(rawName, after)
		}
	}
	return false
}

func (r *frameRig) snap() frameSnap {
	seen := map[string]int{}
	elems := map[string]frameElem{}
	sideEdge := r.sideEdgeX()
	var drawerEdge float32
	var pickerEdgeX, tabListEdgeX float32
	var hasPicker, hasTabList bool
	if info, ok := r.h.tester.AccessByRole(ui.RoleNavigation, r.m.SidebarNavLabel()); ok && info.Bounds.W > 0.5 {
		drawerEdge = info.Bounds.X + info.Bounds.W
	}
	for _, in := range r.h.tester.AccessAll() {
		if in.UnclippedBounds.Y < kit.MainToolbarHeight-0.5 && in.UnclippedBounds.W > 0.5 && in.UnclippedBounds.H > 0.5 {
			if !hasPicker && in.Role == ui.RoleButton && in.Name == r.m.ProjectPickerLabel() {
				pickerEdgeX, hasPicker = in.UnclippedBounds.X, true
			}
			if !hasTabList && in.Role == ui.RoleTabList && in.Name == r.m.PanelTabListLabel() {
				tabListEdgeX, hasTabList = in.UnclippedBounds.X, true
			}
		}
		if in.Name == "" || in.Bounds.W <= 0.5 || in.Bounds.H <= 0.5 {
			continue
		}
		role := 0
		switch in.Role {
		case ui.RoleButton, ui.RoleTab, ui.RoleLink, ui.RoleSwitch, ui.RoleMenuItem, ui.RoleToggleButton, ui.RoleMenuButton, ui.RolePopUpButton:
			role = 1
		case ui.RoleText, ui.RoleHeading:
			if in.Bounds.Y >= kit.MainToolbarHeight-0.5 {
				continue
			}
			role = 2
		case ui.RoleSplitter:
			role = 4
		default:
			continue
		}
		region := "body"
		if in.Bounds.Y < kit.MainToolbarHeight-0.5 {
			region = "top"
		} else if in.Bounds.X < sideEdge-0.5 {
			region = "side"
		}
		k := frameElemKey(in.Name, in.Bounds, r.winW, r.m)
		id := fmt.Sprintf("%s|%d|%s", region, role, k)
		if region == "body" && role == 1 {
			// 正文可能存在多条消息的同名操作按钮，按纵坐标分桶避免裁切前后串号。
			id = fmt.Sprintf("%s@%d", id, int(math.Round(float64(in.UnclippedBounds.Y)/20)))
		}
		seen[id]++
		if seen[id] > 1 {
			id = fmt.Sprintf("%s#%d", id, seen[id])
		}
		elems[id] = frameElem{
			id:                 id,
			name:               k,
			region:             region,
			role:               role,
			followPanelTopLeft: region == "top" && isPanelTopLeftFollower(in.Role, in.Name, r.m),
			b:                  in.Bounds,
			u:                  in.UnclippedBounds,
		}
	}
	return frameSnap{
		elems:             elems,
		winW:              r.winW,
		sideEdgeX:         sideEdge,
		panelEdgeX:        r.panelEdgeX(),
		panelPickerEdgeX:  pickerEdgeX,
		hasPanelPicker:    hasPicker,
		panelTabListEdgeX: tabListEdgeX,
		hasPanelTabList:   hasTabList,
		stageW:            r.h.app.ChatSplit.StageW,
		drawerEdgeX:       drawerEdge,
		panelOpen:         r.panelOpen,
		panelClipW:        r.panelClipW(),
	}
}

func (r *frameRig) begin(kind, name string) {
	r.cur = &frameScene{kind: kind, name: fmt.Sprintf("%s/%s", r.prof.name, name)}
}

func (r *frameRig) rec() {
	r.cur.frames = append(r.cur.frames, r.snap())
}

func (r *frameRig) frame() {
	pumpHarnessUpdates(r.h)
	r.h.tester.Frame()
	r.rec()
}

func (r *frameRig) end() {
	r.scenes++
	// 动画停下后再走 3 秒，校验位置不再变化（尾跳 <= 0.5px）。
	pumpHarnessUpdates(r.h)
	r.h.tester.Advance(3 * time.Second)
	pumpHarnessUpdates(r.h)
	r.h.tester.Frame()
	r.panelOpen = r.h.app.panelCtrl.IsPanelOpen()
	r.rec()
	r.assertScene(r.cur)
}

func (r *frameRig) run(kind, name string, n int, act, mid func()) {
	r.begin(kind, name)
	r.panelOpen = r.h.app.panelCtrl.IsPanelOpen()
	r.rec()
	act()
	pumpHarnessUpdates(r.h)
	r.panelOpen = r.h.app.panelCtrl.IsPanelOpen()
	r.rec()
	for i := 2; i <= n; i++ {
		if i == 8 && mid != nil {
			mid()
			pumpHarnessUpdates(r.h)
			r.panelOpen = r.h.app.panelCtrl.IsPanelOpen()
		}
		r.frame()
	}
	r.end()
}

func (r *frameRig) at(key string) (ui.Point, bool) {
	for _, el := range r.snap().elems {
		if el.name == key && el.role == 1 {
			return el.b.Center(), true
		}
	}
	return ui.Point{}, false
}

func (r *frameRig) click(key string) func() {
	return func() {
		p, ok := r.at(key)
		if !ok {
			r.t.Errorf("[%s] 找不到可点控件 %q（场景 %s）", r.prof.name, key, r.cur.name)
			return
		}
		r.h.tester.ClickAt(p)
	}
}

func (r *frameRig) drag(name string, rightmost bool, dx float32, steps int) {
	var pick *frameElem
	for _, el := range r.snap().elems {
		if el.role == 4 && el.b.H > el.b.W {
			c := el
			if pick == nil || (c.b.X > pick.b.X) == rightmost {
				pick = &c
			}
		}
	}
	if pick == nil {
		r.t.Errorf("[%s] 找不到竖直分隔条（场景 %s）", r.prof.name, name)
		return
	}
	p := ui.Point{X: pick.b.X + pick.b.W/2, Y: 420}
	r.h.tester.MoveTo(p)
	r.h.settle()
	r.begin("drag", name)
	r.rec()
	r.h.tester.PressButton(p, 0, 1)
	for i := 1; i <= steps; i++ {
		r.h.tester.MoveTo(ui.Point{X: p.X + dx*float32(i)/float32(steps), Y: p.Y})
		r.frame()
	}
	r.h.tester.ReleaseButton(ui.Point{X: p.X + dx, Y: p.Y}, 0)
	for range 4 {
		r.frame()
	}
	r.end()
}

func (r *frameRig) resize(name string, from, to, step float32) {
	r.begin("resize", name)
	for w := from; (step < 0 && w >= to) || (step > 0 && w <= to); w += step {
		r.winW = w
		r.h.tester.Resize(w, 760)
		r.frame()
	}
	// 步长除不尽时补一次到目标宽度，避免后续场景整体偏几像素。
	r.winW = to
	r.h.tester.Resize(to, 760)
	r.frame()
	r.end()
}

func (r *frameRig) rectInside(a, b ui.Rect) bool {
	ox := min(a.X+a.W, b.X+b.W) - max(a.X, b.X)
	oy := min(a.Y+a.H, b.Y+b.H) - max(a.Y, b.Y)
	return ox > 0 && oy > 0 && ox*oy >= 0.95*a.W*a.H
}

func (r *frameRig) assertScene(sc *frameScene) {
	t := r.t
	const (
		topH = kit.MainToolbarHeight
		tol  = float32(0.5)
	)
	n := len(sc.frames)
	if n < 2 {
		return
	}
	oldSide := map[string]bool{}
	newSide := map[string]bool{}
	if sc.kind == "page" {
		for _, el := range sc.frames[0].elems {
			if el.role == 1 && el.region == "side" {
				oldSide[el.id] = true
			}
		}
		for _, el := range sc.frames[n-1].elems {
			if el.role == 1 && el.region == "side" {
				newSide[el.id] = true
			}
		}
	}
	// 按真实 StageW 几何反推面板开合进度（最大化/还原期间 PanelProgress 恒为 1，不跳过）。
	isOpenClose := sc.kind == "panel" && (strings.Contains(sc.name, "打开面板") || strings.Contains(sc.name, "收起面板"))
	isPureOpen := isOpenClose && strings.Contains(sc.name, "打开面板") && !strings.Contains(sc.name, "中途")
	isPureClose := isOpenClose && strings.Contains(sc.name, "收起面板")
	var closedStageW, openDiff float32
	if isPureOpen {
		closedStageW = sc.frames[0].stageW
		openDiff = sc.frames[0].stageW - sc.frames[n-1].stageW
		if openDiff > 1 {
			r.panelClosedStageW = closedStageW
			r.panelOpenDiff = openDiff
		}
	} else if isPureClose {
		closedStageW = sc.frames[n-1].stageW
		openDiff = sc.frames[n-1].stageW - sc.frames[0].stageW
		if openDiff > 1 {
			r.panelClosedStageW = closedStageW
			r.panelOpenDiff = openDiff
		}
	} else if isOpenClose {
		closedStageW = sc.frames[0].stageW
		openDiff = r.panelOpenDiff
	}
	// 1. 每帧检查：不重叠、不进窗口按钮区（按真实进度反推淡出透明度，排除已不可见的面板顶部控件）。
	for fi, fs := range sc.frames {
		skipPanelTop := false
		if isOpenClose && openDiff > 1 {
			pp := max(float32(0), min(float32(1), (closedStageW-fs.stageW)/openDiff))
			alpha := framePanelTopAlpha(fs.panelClipW, pp, fs.panelOpen)
			skipPanelTop = alpha <= 0.05
		}
		var btns, texts []frameElem
		for _, el := range fs.elems {
			if skipPanelTop && isPanelHeaderControlName(el.name, r.m) && el.b.Y < topH {
				continue
			}
			if el.role == 1 {
				btns = append(btns, el)
			} else if el.role == 2 {
				texts = append(texts, el)
			}
		}
		for i := 0; i < len(btns); i++ {
			a := btns[i]
			if a.b.Y < topH-tol {
				isWinBtn := r.prof.customButtons && isWindowsCaptionBtnName(a.name, r.m)
				if !isWinBtn {
					if r.prof.leftZone > 0 && sc.kind != "fs" && a.b.X < r.prof.leftZone-tol {
						t.Errorf("%s 第 %d 帧: 按钮 %q (%+v) 伸进左侧窗口按钮区 %.1f", sc.name, fi, a.name, a.b, r.prof.leftZone)
					}
					if r.prof.rightZone > 0 && a.b.X+a.b.W > fs.winW-r.prof.rightZone+tol {
						t.Errorf("%s 第 %d 帧: 按钮 %q (%+v) 伸进右侧窗口按钮区 (winW=%.1f rz=%.1f)", sc.name, fi, a.name, a.b, fs.winW, r.prof.rightZone)
					}
				}
			}
			for j := i + 1; j < len(btns); j++ {
				b := btns[j]
				if sc.kind == "drawer" && a.b.Y >= topH-tol && b.b.Y >= topH-tol {
					continue
				}
				if sc.kind == "page" && fi <= 4 {
					// sidebar_body_slide 旧层 60ms 内淡出、新层退完再淡入，前 4 帧仅豁免旧层独有与新层独有元素间的跨层重叠。
					aOldOnly := oldSide[a.id] && !newSide[a.id]
					aNewOnly := newSide[a.id] && !oldSide[a.id]
					bOldOnly := oldSide[b.id] && !newSide[b.id]
					bNewOnly := newSide[b.id] && !oldSide[b.id]
					if (aOldOnly && bNewOnly) || (aNewOnly && bOldOnly) {
						continue
					}
				}
				if hit, ox, oy := rectsOverlapArea(a.b, b.b, tol); hit {
					if (r.rectInside(a.b, b.b) && b.b.W*b.b.H > 1.8*a.b.W*a.b.H) || (r.rectInside(b.b, a.b) && a.b.W*a.b.H > 1.8*b.b.W*b.b.H) {
						continue
					}
					t.Errorf("%s 第 %d 帧: 按钮重叠 %.1f×%.1f: %q(%+v) vs %q(%+v)", sc.name, fi, ox, oy, a.name, a.b, b.name, b.b)
				}
			}
		}
		for _, tx := range texts {
			if r.prof.leftZone > 0 && sc.kind != "fs" && tx.b.X < r.prof.leftZone-tol {
				t.Errorf("%s 第 %d 帧: 顶行文字 %q (%+v) 伸进左侧窗口按钮区", sc.name, fi, tx.name, tx.b)
			}
			if r.prof.rightZone > 0 && tx.b.X+tx.b.W > fs.winW-r.prof.rightZone+tol {
				t.Errorf("%s 第 %d 帧: 顶行文字 %q (%+v) 伸进右侧窗口按钮区", sc.name, fi, tx.name, tx.b)
			}
			for _, bt := range btns {
				if bt.b.Y >= topH-tol {
					continue
				}
				if hit, ox, oy := rectsOverlapArea(tx.b, bt.b, tol); hit {
					if r.rectInside(tx.b, bt.b) || strings.Contains(tx.name, bt.name) || strings.Contains(bt.name, tx.name) {
						continue
					}
					t.Errorf("%s 第 %d 帧: 顶行文字与按钮重叠 %.1f×%.1f: %q(%+v) vs %q(%+v)", sc.name, fi, ox, oy, tx.name, tx.b, bt.name, bt.b)
				}
			}
		}
	}

	// 2–5. 跨帧轨迹：方向不反转、单帧位移 <= max(24% 行程, 容器边缘位移)、顶行不纵移、停稳 3s 无尾跳、悬停稳固。
	isMid := strings.Contains(sc.name, "中途")
	isMaxRestore := sc.kind == "panel" && (strings.Contains(sc.name, "最大化") || strings.Contains(sc.name, "还原"))
	// 整个最大化/还原场景固定选用同一个左缘来源（均取 UnclippedBounds.X），避免帧间切换来源掩盖跳变。
	var panelTopSource string
	readPanelTopEdge := func(fs frameSnap) (float32, bool) {
		switch panelTopSource {
		case "picker":
			return fs.panelPickerEdgeX, fs.hasPanelPicker
		case "tablist":
			return fs.panelTabListEdgeX, fs.hasPanelTabList
		default:
			return 0, false
		}
	}
	if isMaxRestore {
		switch {
		case sc.frames[0].hasPanelPicker:
			panelTopSource = "picker"
		case sc.frames[0].hasPanelTabList:
			panelTopSource = "tablist"
		}
		if panelTopSource == "" {
			t.Errorf("%s: 帧 0 缺少面板顶栏左缘参照（切换器或标签列表）", sc.name)
		} else {
			type edgePt struct {
				fi int
				x  float32
			}
			var edgePts []edgePt
			for fi, fs := range sc.frames {
				if x, ok := readPanelTopEdge(fs); ok {
					edgePts = append(edgePts, edgePt{fi: fi, x: x})
				}
			}
			if len(edgePts) >= 2 {
				if edgePts[len(edgePts)-1].fi == n-1 && edgePts[len(edgePts)-2].fi == n-2 {
					if diff := math.Abs(float64(edgePts[len(edgePts)-1].x - edgePts[len(edgePts)-2].x)); diff > float64(tol) {
						t.Errorf("%s: 面板顶栏左缘(%s)停下 3 秒后位置变化 prev=%.2f cur=%.2f", sc.name, panelTopSource, edgePts[len(edgePts)-2].x, edgePts[len(edgePts)-1].x)
					}
				}
				loX, hiX := edgePts[0].x, edgePts[0].x
				for _, p := range edgePts[1:] {
					loX, hiX = min(loX, p.x), max(hiX, p.x)
				}
				edgeSpan := hiX - loX
				edgeNet := edgePts[len(edgePts)-1].x - edgePts[0].x
				edgeDir := float32(1)
				if edgeNet < 0 {
					edgeDir = -1
				}
				for i := 1; i < len(edgePts); i++ {
					if edgePts[i].fi != edgePts[i-1].fi+1 {
						continue
					}
					dx := edgePts[i].x - edgePts[i-1].x
					if !isMid && math.Abs(float64(edgeNet)) > float64(tol) && dx*edgeDir < -tol {
						t.Errorf("%s 第 %d 帧: 面板顶栏左缘(%s)横向反转 prev=%.2f cur=%.2f net=%.2f", sc.name, edgePts[i].fi, panelTopSource, edgePts[i-1].x, edgePts[i].x, edgeNet)
					}
					if edgeSpan >= 8 && float32(math.Abs(float64(dx))) > edgeSpan*0.24+tol {
						t.Errorf("%s 第 %d 帧: 面板顶栏左缘(%s)横向单帧跳变 %.2fpx (span=%.2f limit=%.2f)", sc.name, edgePts[i].fi, panelTopSource, dx, edgeSpan, edgeSpan*0.24+tol)
					}
				}
			}
		}
	}
	if sc.kind == "panel" && (strings.Contains(sc.name, "对话页 面板最大化") || strings.Contains(sc.name, "对话页 面板还原") ||
		strings.Contains(sc.name, "新对话页 面板最大化") || strings.Contains(sc.name, "新对话页 面板还原")) {
		envLabel := r.m.EnvToggleLabel()
		hasEnv := func(fs frameSnap) bool {
			for _, el := range fs.elems {
				if el.role == 1 && el.name == envLabel {
					return true
				}
			}
			return false
		}
		prev := hasEnv(sc.frames[0])
		appears, disappears := 0, 0
		for fi := 1; fi < n; fi++ {
			cur := hasEnv(sc.frames[fi])
			if !prev && cur {
				appears++
			} else if prev && !cur {
				disappears++
			}
			prev = cur
		}
		switch {
		case isMid:
			if appears > 1 || disappears > 1 {
				t.Errorf("%s: 「%s」出现/消失次数异常: appears=%d disappears=%d", sc.name, envLabel, appears, disappears)
			}
		case strings.Contains(sc.name, "面板最大化"):
			if appears > 0 || disappears > 1 {
				t.Errorf("%s: 最大化时「%s」只允许消失一次: appears=%d disappears=%d", sc.name, envLabel, appears, disappears)
			}
		case strings.Contains(sc.name, "面板还原"):
			if appears > 1 || disappears > 0 {
				t.Errorf("%s: 还原时「%s」只允许出现一次: appears=%d disappears=%d", sc.name, envLabel, appears, disappears)
			}
		}
	}
	if sc.kind == "panel" && strings.Contains(sc.name, "tsx-rail") && (strings.Contains(sc.name, "最大化") || strings.Contains(sc.name, "还原")) {
		var minX, maxX, minW, maxW float32
		seen := false
		for _, fs := range sc.frames {
			for _, el := range fs.elems {
				if el.role == 1 && el.name == chromeTSXBtnText {
					if !seen {
						minX, maxX, minW, maxW = el.u.X, el.u.X, el.u.W, el.u.W
						seen = true
					} else {
						minX, maxX = min(minX, el.u.X), max(maxX, el.u.X)
						minW, maxW = min(minW, el.u.W), max(maxW, el.u.W)
					}
				}
			}
		}
		if seen && (maxX-minX > tol || maxW-minW > tol) {
			t.Errorf("%s: 常驻 TSX 页在面板最大化/还原期间未被冻结: x=[%.2f,%.2f] w=[%.2f,%.2f]", sc.name, minX, maxX, minW, maxW)
		}
	}
	ids := map[string]bool{}
	for _, fs := range sc.frames {
		for id, el := range fs.elems {
			if el.role == 1 || el.role == 2 {
				ids[id] = true
			}
		}
	}
	for id := range ids {
		type pt struct {
			fi int
			el frameElem
		}
		var pts []pt
		for fi, fs := range sc.frames {
			if el, ok := fs.elems[id]; ok {
				pts = append(pts, pt{fi: fi, el: el})
			}
		}
		if len(pts) < 2 {
			continue
		}
		name := pts[0].el.name
		// 停下后 3s 尾跳检查（最后两帧分别是动画停下帧与 +3s 帧）。
		if sc.kind != "hover" && pts[len(pts)-1].fi == n-1 && pts[len(pts)-2].fi == n-2 {
			a, b := pts[len(pts)-2].el.u, pts[len(pts)-1].el.u
			if math.Abs(float64(b.X-a.X)) > float64(tol) || math.Abs(float64(b.Y-a.Y)) > float64(tol) {
				t.Errorf("%s: %q 停下 3 秒后位置变化 prev=%+v cur=%+v", sc.name, name, a, b)
			}
		}
		if sc.kind == "hover" {
			// 悬停和按下时：别的元素不动，自己的中心也不动。
			minCX, maxCX := pts[0].el.u.Center().X, pts[0].el.u.Center().X
			minCY, maxCY := pts[0].el.u.Center().Y, pts[0].el.u.Center().Y
			for _, p := range pts[1:] {
				c := p.el.u.Center()
				minCX, maxCX = min(minCX, c.X), max(maxCX, c.X)
				minCY, maxCY = min(minCY, c.Y), max(maxCY, c.Y)
			}
			if maxCX-minCX > tol || maxCY-minCY > tol {
				kind := "带动"
				if name == sc.hover {
					kind = "自移"
				}
				t.Errorf("%s: %q 中心发生%s dx=%.2f dy=%.2f", sc.name, name, kind, maxCX-minCX, maxCY-minCY)
			}
			continue
		}
		if pts[0].el.role != 1 && pts[0].el.u.Y >= topH {
			continue
		}
		loX, hiX := pts[0].el.u.X, pts[0].el.u.X
		loY, hiY := pts[0].el.u.Y, pts[0].el.u.Y
		for _, p := range pts[1:] {
			loX, hiX = min(loX, p.el.u.X), max(hiX, p.el.u.X)
			loY, hiY = min(loY, p.el.u.Y), max(hiY, p.el.u.Y)
		}
		spanX, spanY := hiX-loX, hiY-loY
		// 顶行按钮上下不动。
		if pts[0].el.role == 1 && pts[0].el.u.Y < topH && (sc.kind == "side" || sc.kind == "panel" || sc.kind == "pill" || sc.kind == "resize") {
			if spanY > tol {
				t.Errorf("%s: 顶行按钮 %q 上下移动 %.2fpx", sc.name, name, spanY)
			}
		}
		if spanX <= tol {
			continue
		}
		netX := pts[len(pts)-1].el.u.X - pts[0].el.u.X
		dir := float32(1)
		if netX < 0 {
			dir = -1
		}
		checkDir := !isMid && (sc.kind == "side" || sc.kind == "panel" || sc.kind == "drawer" || sc.kind == "fs" || sc.kind == "pill") && math.Abs(float64(netX)) > float64(tol)
		checkJump := (sc.kind == "side" || sc.kind == "panel" || sc.kind == "drawer" || sc.kind == "fs" || sc.kind == "pill") && spanX >= 8
		for i := 1; i < len(pts); i++ {
			if pts[i].fi != pts[i-1].fi+1 {
				continue
			}
			dx := pts[i].el.u.X - pts[i-1].el.u.X
			if checkDir && dx*dir < -tol {
				t.Errorf("%s 第 %d 帧: %q 横向反转 prev=%.2f cur=%.2f net=%.2f", sc.name, pts[i].fi, name, pts[i-1].el.u.X, pts[i].el.u.X, netX)
			}
			if checkJump {
				prevF, curF := sc.frames[pts[i-1].fi], sc.frames[pts[i].fi]
				sideStep := float32(math.Abs(float64(curF.sideEdgeX - prevF.sideEdgeX)))
				panelStep := float32(math.Abs(float64(curF.panelEdgeX - prevF.panelEdgeX)))
				panelLimit := panelStep
				if panelStep > 0 {
					// 顶行 topW = round(panelW*p) 与主框 BasePanelW = round((panelW-2)*p) 滑行帧至多差 1px 舍入。
					panelLimit = panelStep + 1
				}
				if isMaxRestore && pts[0].el.followPanelTopLeft {
					if prevTop, okP := readPanelTopEdge(prevF); okP {
						if curTop, okC := readPanelTopEdge(curF); okC {
							// 仅切换器、标签、关闭按钮与「＋」真正跟随面板顶栏左缘，其余按钮不享受左缘放宽。
							topStep := float32(math.Abs(float64(curTop - prevTop)))
							panelStep = max(panelStep, topStep)
							panelLimit = max(panelLimit, topStep)
						}
					}
				}
				drawerStep := float32(0)
				if sc.kind == "drawer" {
					drawerStep = float32(math.Abs(float64(curF.drawerEdgeX - prevF.drawerEdgeX)))
				}
				// 随面板、侧栏或抽屉边缘移动的元素，以对应边缘本帧位移为准。
				limit := max(spanX*0.24, max(sideStep, max(panelLimit, drawerStep))) + tol
				if float32(math.Abs(float64(dx))) > limit {
					t.Errorf("%s 第 %d 帧: %q 横向单帧跳变 %.2fpx (span=%.2f sideStep=%.2f panelStep=%.2f drawerStep=%.2f)", sc.name, pts[i].fi, name, dx, spanX, sideStep, panelStep, drawerStep)
				}
			}
		}
	}
}

func TestMainWindowFramesMacWindows(t *testing.T) {
	checkMainWindowFrames(t, mainChromeProfiles[0], mainChromeProfiles[2])
}

func TestMainWindowFramesLinux(t *testing.T) {
	checkMainWindowFrames(t, mainChromeProfiles[3], mainChromeProfiles[4]) // linux-right、linux-left
}

func checkMainWindowFrames(t *testing.T, profiles ...chromeTestProfile) {
	t.Helper()
	m := locales.In("zh-Hans")
	for _, prof := range profiles {
		t.Run(prof.name, func(t *testing.T) {
			h := newHarness(t)
			h.app.platformOS = prof.goos
			h.app.Prefs.SetReduceMotion("off")
			h.tester.SetLocale("zh-Hans")
			h.tester.SetTitleBar(prof.bar)
			h.tester.Resize(1240, 760)
			h.settle()

			r := &frameRig{t: t, h: h, prof: prof, m: m, winW: 1240}
			call, modelID := openBotsShell(t, h)
			mk := func(name, avatar string) string {
				var res struct {
					Bot struct {
						ID string `json:"id"`
					} `json:"bot"`
				}
				call("bots.create", map[string]any{"name": name, "avatar": avatar, "model": modelID, "memoryOff": true}, &res)
				return res.Bot.ID
			}
			x, y := mk("拍档甲", "fox"), mk("拍档乙", "cat")
			call("bots.groups.create", map[string]any{"name": "另一群", "members": []string{y, x}, "owner": y}, nil)
			call("bots.groups.create", map[string]any{"name": "测试群", "members": []string{x, y}, "owner": x}, nil)
			h.applyUntil("群出现在侧栏", func() bool { h.tester.Frame(); return h.tester.HasText("测试群") })
			if err := h.tester.Click("测试群"); err != nil {
				t.Fatal(err)
			}
			h.applyUntil("面板开关出现", func() bool { h.tester.Frame(); _, ok := r.at("面板开关"); return ok })

			now := time.Now().UnixMilli()
			mkMsg := func(u, a string) []llm.Message {
				return []llm.Message{
					{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: u}}, Timestamp: now - 2000},
					{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: a}}, Timestamp: now - 1000},
				}
			}
			s1 := seedTestSession(t, h, "整理季度报告的数据口径", mkMsg("帮我对齐三张表", "已经对齐。"))
			s2 := seedTestSession(t, h, "修复登录页的按钮对齐", mkMsg("按钮没对齐", "改好了。"))
			h.app.Prefs.SetSessionGroupsEnabled(true)
			h.app.SessionList.Groups.Items = []session.Group{
				{ID: "g1", Name: "冲刺组"},
				{ID: "g2", Name: "调研组"},
			}
			seedNamedGroupSession(t, h, "g1", "分组里的会话")
			refreshHarnessSessions(t, h)
			open := func(id string) func() {
				return func() {
					h.app.sessions.OpenSession(id)
					h.notifyAll()
					h.tester.Frame()
				}
			}
			loaded := func(id string) {
				h.applyUntil("会话加载", func() bool { v := h.app.Views[id]; return v != nil && !v.Loading })
				h.settle()
			}
			open(s1.ID)()
			loaded(s1.ID)
			open(s2.ID)()
			loaded(s2.ID)

			setUpd := func(u state.UpdateState) func() {
				return func() {
					h.app.HostRuntime.Upd = u
					h.app.BumpUpd()
					h.tester.Frame()
				}
			}
			avail := state.UpdateState{Status: state.UpdateAvailable, Version: "0.3.15", FullSize: 30 << 20}
			maxi := func(v bool) func() {
				return func() {
					panelframe.SetPanelMaximized(&h.app.panels.frame, v)
					h.syncLayoutSignals()
					h.tester.Frame()
				}
			}
			setUpd(avail)()
			h.settle()

			runPage := func(page string, hasPanel bool) {
				r.run("side", page+" 收起侧栏", 28, r.click("侧栏开关"), nil)
				r.run("side", page+" 展开侧栏", 28, r.click("侧栏开关"), nil)
				r.run("side", page+" 收起侧栏中途再点", 32, r.click("侧栏开关"), r.click("侧栏开关"))
				if hasPanel {
					r.run("panel", page+" 打开面板", 28, r.click("面板开关"), nil)
					r.run("side", page+" 面板开着收起侧栏", 28, r.click("侧栏开关"), nil)
					r.run("side", page+" 面板开着展开侧栏", 28, r.click("侧栏开关"), nil)
					r.run("panel", page+" 面板最大化", 28, maxi(true), nil)
					r.run("side", page+" 面板最大化时收起侧栏", 28, r.click("侧栏开关"), nil)
					r.run("side", page+" 面板最大化时展开侧栏", 28, r.click("侧栏开关"), nil)
					r.run("panel", page+" 面板还原", 28, maxi(false), nil)
					r.run("panel", page+" 面板最大化中途还原", 32, maxi(true), maxi(false))
					if page == "对话页" {
						r.drag(page+" 拖宽面板", true, -100, 12)
						r.drag(page+" 拖窄面板", true, 100, 12)
					}
					r.run("panel", page+" 收起面板", 28, r.click("面板开关"), nil)
					r.run("panel", page+" 打开面板中途再点", 32, r.click("面板开关"), r.click("面板开关"))
				}
			}

			toBots := r.click("拍档")
			market := r.click("插件市场")

			runUpdatePillLifecycle := func(page string) {
				setUpd(state.UpdateState{})()
				h.settle()
				r.run("pill", page+" 更新出现", 18, setUpd(avail), nil)
				dl := avail
				dl.Status, dl.Total, dl.Downloaded = state.UpdateDownloading, 100<<20, 1<<20
				r.run("pill", page+" 更新变下载中", 18, setUpd(dl), nil)
				if basePill, ok := findUpdatePillBounds(h.tester); !ok {
					t.Errorf("[%s] %s 下载中找不到更新胶囊", prof.name, page)
				} else {
					for _, pct := range []int{1, 5, 9, 10, 15, 42, 99, 100} {
						d := dl
						d.Downloaded = int64(pct) << 20
						setUpd(d)()
						pumpHarnessUpdates(h)
						if cur, ok := findUpdatePillBounds(h.tester); !ok || math.Abs(float64(cur.X-basePill.X)) > 0.5 || math.Abs(float64((cur.X+cur.W)-(basePill.X+basePill.W))) > 0.5 {
							t.Errorf("[%s] %s 进度 %d%% 更新按钮左右边移动: base=%+v cur=%+v", prof.name, page, pct, basePill, cur)
						}
					}
				}
				rd := avail
				rd.Status = state.UpdateReady
				r.run("pill", page+" 更新变重启", 18, setUpd(rd), nil)
				r.run("pill", page+" 更新消失", 18, setUpd(state.UpdateState{}), nil)
				setUpd(avail)()
				h.settle()
			}

			runPage("对话页", true)
			r.drag("对话页 拖宽侧栏", false, 80, 12)
			r.drag("对话页 拖窄侧栏", false, -80, 12)
			runUpdatePillLifecycle("对话页")
			r.resize("对话页 拖窄窗口", 1240, 760, -40)
			r.resize("对话页 拖宽窗口", 760, 1240, 40)

			r.run("page", "对话→另一对话", 24, open(s1.ID), nil)
			r.run("page", "另一对话→对话", 24, open(s2.ID), nil)
			r.run("page", "对话→群聊", 24, toBots, nil)
			runPage("群聊页", true)
			runUpdatePillLifecycle("群聊页")
			r.run("page", "群→另一群", 24, r.click("另一群"), nil)
			r.run("page", "另一群→群", 24, r.click("测试群"), nil)
			r.run("page", "群聊→拍档私聊", 24, r.click("拍档甲"), nil)
			runPage("拍档页", false)
			r.run("page", "拍档私聊→群聊", 24, r.click("测试群"), nil)
			r.run("page", "群聊→对话", 24, open(s2.ID), nil)
			r.run("page", "对话→市场", 24, market, nil)
			runPage("市场页", false)
			r.run("page", "市场→对话", 24, open(s2.ID), nil)
			r.run("page", "对话→新对话", 24, r.click("新对话"), nil)
			runPage("新对话页", true)
			r.run("page", "新对话→群聊", 24, toBots, nil)
			r.run("page", "群聊→对话", 24, open(s1.ID), nil)

			if prof.goos == "darwin" {
				r.run("fs", "进入全屏", 24, func() { h.tester.SetTitleBar(ui.TitleBar{}); h.tester.Frame() }, nil)
				r.run("fs", "退出全屏", 24, func() { h.tester.SetTitleBar(prof.bar); h.tester.Frame() }, nil)
			}

			// 四种稳态下的悬停/按下验证：顶行每个按钮都按下，侧栏仅跳过明确名单内的可拖动条目。
			isSideDraggable := func(name string) bool {
				// 1. 会话行（含分组内会话）与项目行
				if strings.HasPrefix(name, "整理季度报告的数据口径") || strings.HasPrefix(name, "修复登录页的按钮对齐") || name == "分组里的会话" {
					return true
				}
				// 2. 拍档行、群行与可拖拽排序的分组标题（sidebar_groups_flow_test.go:201-215）
				switch name {
				case "拍档甲", "拍档乙", "测试群", "另一群", "分组 冲刺组", "分组 调研组":
					return true
				// 3. isShortcutDraggable（sidebar_shortcuts.go:139）为真的固定快捷入口（「拍档」「插件市场」）
				case "拍档", "插件市场":
					return true
				}
				// 「主页」在 sidebar_topnav.go:293 为 Locked: true（不可拖动），正常参与按下校验。
				return false
			}
			runHover := func(tag string, required []string) {
				snap := r.snap()
				sideEdge := r.sideEdgeX()
				for _, req := range required {
					found := false
					for _, el := range snap.elems {
						if el.role == 1 && el.name == req {
							found = true
							break
						}
					}
					if !found {
						t.Errorf("[%s] %s 悬停前缺少必测按钮 %q", prof.name, tag, req)
					}
				}
				doneHover := map[string]bool{}
				total := 0
				var sidePressed []string
				for _, el := range snap.elems {
					if el.role != 1 {
						continue
					}
					isTop := el.b.Y < kit.MainToolbarHeight-0.5
					isSide := !isTop && el.b.X < sideEdge-0.5
					if !isTop && !isSide {
						continue
					}
					dk := el.region + "|" + el.name
					if doneHover[dk] {
						continue
					}
					doneHover[dk] = true
					press := isTop || (isSide && !isSideDraggable(el.name))
					mode := "仅悬停"
					if press {
						mode = "按下"
					}
					total++
					if isSide && press {
						sidePressed = append(sidePressed, el.name)
					}
					c := el.b.Center()
					r.begin("hover", fmt.Sprintf("%s 悬停[%s] %s", tag, mode, el.name))
					r.cur.hover = el.name
					r.rec()
					h.tester.MoveTo(c)
					for range 5 {
						r.frame()
					}
					if press {
						h.tester.PressButton(c, 0, 1)
						for range 4 {
							r.frame()
						}
						away := ui.Point{X: 640, Y: 560}
						h.tester.MoveTo(away)
						h.tester.ReleaseButton(away, 0)
					} else {
						h.tester.MoveTo(ui.Point{X: 640, Y: 560})
					}
					for range 5 {
						r.frame()
					}
					r.end()
				}
				t.Logf("%s: 悬停 %s 完成，共 %d 个控件，侧栏按下 %d 个: %v", prof.name, tag, total, len(sidePressed), sidePressed)
			}

			setUpd(avail)()
			h.settle()
			open(s2.ID)()
			loaded(s2.ID)
			if r.h.app.panelCtrl.IsPanelOpen() {
				r.click("面板开关")()
				h.settle()
			}
			runHover("对话页(面板收起)", []string{"侧栏开关", "面板开关", m.EnvToggleLabel(), "更新按钮#角"})

			r.click("面板开关")()
			h.settle()
			openPreviewTabs(t, h, "hover.go")
			runHover("对话页(面板打开)", []string{"侧栏开关", "面板开关", m.EnvToggleLabel(), "更新按钮", "面板全屏", m.PanelAddLabel(), m.PanelPopoutLabel(), "hover.go"})

			toBots()
			h.settle()
			if !r.h.app.panelCtrl.IsPanelOpen() {
				r.click("面板开关")()
				h.settle()
			}
			openPreviewTabs(t, h, "group-hover.go")
			runHover("群聊页(面板打开)", []string{"侧栏开关", "面板开关", "配置", "更新按钮", "面板全屏", m.PanelAddLabel(), m.PanelPopoutLabel(), "group-hover.go", "新建拍档"})

			r.click("拍档甲")()
			h.settle()
			runHover("拍档页", []string{"侧栏开关", "配置", "更新按钮#角", "拍档甲 配置", "新建拍档"})

			// 窄窗打开和收起侧栏抽屉。
			open(s2.ID)()
			h.settle()
			r.winW = 740
			h.tester.Resize(740, 700)
			h.app.SetSidebarOpen(false)
			h.notifyAll()
			h.settle()
			r.run("drawer", "窄窗打开抽屉", 28, r.click("侧栏开关"), nil)
			r.run("drawer", "窄窗收起抽屉", 28, r.click("侧栏开关"), nil)
			t.Logf("%s: 逐帧验证完成，共 %d 个场景", prof.name, r.scenes)
		})

		t.Run(prof.name+"/tsx-rail", func(t *testing.T) {
			th, chatID, pageKey, rt := setupChromeTSXRailHarness(t, prof, "off")
			tr := &frameRig{t: t, h: th, prof: prof, m: m, winW: 1240}
			th.app.HostRuntime.Upd = state.UpdateState{Status: state.UpdateAvailable, Version: "0.3.15", FullSize: 30 << 20}
			th.app.BumpUpd()
			th.settle()

			toTSX := func() {
				th.app.LeavePluginRailPage()
				th.app.AgentRuntime.LeaveExtensions()
				th.app.actions.OpenRailPage(pageKey)
				th.notifyAll()
				th.tester.Frame()
			}
			toChat := func() {
				th.app.sessions.OpenSession(chatID)
				th.notifyAll()
				th.tester.Frame()
			}
			maxi := func(v bool) func() {
				return func() {
					panelframe.SetPanelMaximized(&th.app.panels.frame, v)
					th.syncLayoutSignals()
					th.tester.Frame()
				}
			}

			toTSX()
			waitChromeTSXText(t, th, chromeTSXMarker)
			openPreviewTabs(t, th,
				"alpha-very-long-preview-tab-one.go",
				"beta-very-long-preview-tab-two.go",
				"gamma-very-long-preview-tab-three.go",
			)
			// 等预览文件异步读取完成（换行按钮与文件大小落位），避免加载中途变更工具栏宽误判为动画反转。
			th.applyUntil("预览文件加载完成", func() bool {
				pumpHarnessUpdates(th)
				th.tester.Frame()
				_, ok := th.tester.AccessByRole(ui.RoleButton, m.PreviewWrapLabel())
				return ok
			})
			th.settle()
			tr.run("panel", "tsx-rail 收起面板", 28, tr.click("面板开关"), nil)
			tr.run("panel", "tsx-rail 打开面板", 28, tr.click("面板开关"), nil)
			tr.run("panel", "tsx-rail 面板最大化", 28, maxi(true), nil)
			tr.run("panel", "tsx-rail 面板还原", 28, maxi(false), nil)
			tr.run("panel", "tsx-rail 面板最大化中途还原", 32, maxi(true), maxi(false))

			// 切走再切回：确认切走期间不可见不可点，切回首帧不闪不移位且保活。
			if err := th.tester.Click(chromeTSXBtnText); err != nil {
				t.Fatalf("[%s] 点击 TSX 按钮失败: %v", prof.name, err)
			}
			waitChromeTSXText(t, th, "tsx-count:1")
			origBtn, ok := th.tester.AccessByRole(ui.RoleButton, chromeTSXBtnText)
			if !ok {
				t.Fatalf("[%s] 找不到 TSX 按钮", prof.name)
			}
			tr.run("page", "tsx-rail→对话", 24, toChat, nil)
			assertTSXHiddenUnreachable(t, th, prof.name+"/tsx-frames-left")
			th.tester.ClickAt(origBtn.Bounds.Center())
			th.settle()
			tr.run("page", "对话→tsx-rail", 24, toTSX, nil)
			if len(tr.cur.frames) > 1 {
				var back frameElem
				found := false
				prefix := "body|1|" + chromeTSXBtnText + "@"
				for id, el := range tr.cur.frames[1].elems {
					if id == "body|1|"+chromeTSXBtnText || strings.HasPrefix(id, prefix) {
						back, found = el, true
						break
					}
				}
				if !found {
					t.Errorf("[%s] 切回 tsx-rail 首帧缺少 %q", prof.name, chromeTSXBtnText)
				} else if math.Abs(float64(back.b.X-origBtn.Bounds.X)) > 0.5 || math.Abs(float64(back.b.Y-origBtn.Bounds.Y)) > 0.5 {
					t.Errorf("[%s] 切回 tsx-rail 首帧按钮位移: orig=%+v back=%+v", prof.name, origBtn.Bounds, back.b)
				}
			}
			if !th.tester.HasText("tsx-count:1") {
				t.Errorf("[%s] 切回 tsx-rail 状态丢失或被隐藏点击误改", prof.name)
			}
			if rt.mounts.Load() != 1 {
				t.Errorf("[%s] tsx-rail 切走切回不应重挂载，mounts=%d", prof.name, rt.mounts.Load())
			}
			t.Logf("%s/tsx-rail: 逐帧验证完成，共 %d 个场景", prof.name, tr.scenes)
		})

		t.Run(prof.name+"/tsx-page-header", func(t *testing.T) {
			hh, chatID, alphaKey, betaKey, _, _, _, _ := setupChromeTSXPageHeaderHarness(t, prof, "off")
			hr := &frameRig{t: t, h: hh, prof: prof, m: m, winW: 1240}
			hh.app.HostRuntime.Upd = state.UpdateState{Status: state.UpdateAvailable, Version: "0.3.15", FullSize: 30 << 20}
			hh.app.BumpUpd()
			hh.settle()

			toPage := func(key string) func() {
				return func() {
					hh.app.LeavePluginRailPage()
					hh.app.AgentRuntime.LeaveExtensions()
					hh.app.actions.OpenRailPage(key)
					hh.notifyAll()
					hh.tester.Frame()
				}
			}
			toChat := func() {
				hh.app.sessions.OpenSession(chatID)
				hh.notifyAll()
				hh.tester.Frame()
			}
			maxi := func(v bool) func() {
				return func() {
					panelframe.SetPanelMaximized(&hh.app.panels.frame, v)
					hh.syncLayoutSignals()
					hh.tester.Frame()
				}
			}

			toPage(alphaKey)()
			waitChromeTSXText(t, hh, chromeTSXHeaderAlphaTitle)
			hh.applyUntil("等待 TSX setPanelScope 生效", func() bool {
				pumpHarnessUpdates(hh)
				hh.tester.Frame()
				return hh.app.PanelScope() != nil
			})
			openPreviewTabs(t, hh,
				"alpha-very-long-preview-tab-one.go",
				"beta-very-long-preview-tab-two.go",
				"gamma-very-long-preview-tab-three.go",
			)
			hh.applyUntil("预览文件加载完成", func() bool {
				pumpHarnessUpdates(hh)
				hh.tester.Frame()
				_, ok := hh.tester.AccessByRole(ui.RoleButton, m.PreviewWrapLabel())
				return ok
			})
			hh.settle()

			hr.run("side", "tsx-header 收起侧栏", 28, hr.click("侧栏开关"), nil)
			hr.run("side", "tsx-header 展开侧栏", 28, hr.click("侧栏开关"), nil)
			hr.run("panel", "tsx-header 收起面板", 28, hr.click("面板开关"), nil)
			hr.run("panel", "tsx-header 打开面板", 28, hr.click("面板开关"), nil)
			hr.run("panel", "tsx-header 面板最大化", 28, maxi(true), nil)
			hr.run("panel", "tsx-header 面板还原", 28, maxi(false), nil)
			hr.run("panel", "tsx-header 面板最大化中途还原", 32, maxi(true), maxi(false))
			hr.run("page", "tsx-header Alpha→Beta", 24, toPage(betaKey), nil)
			for i, f := range hr.cur.frames {
				_, hasA := f.elems["top|1|"+chromeTSXHeaderAlphaBtn]
				_, hasB := f.elems["top|1|"+chromeTSXHeaderBetaBtn]
				if hasA && hasB {
					t.Errorf("[%s] Alpha→Beta 第 %d 帧页头按钮双层重影", prof.name, i)
				}
			}
			hr.run("page", "tsx-header Beta→对话", 24, toChat, nil)
			if hh.app.PanelScope() != nil {
				t.Errorf("[%s] 切离 TSX 页头后应恢复主对话面板作用域，实际=%+v", prof.name, hh.app.PanelScope())
			}
			hr.run("page", "对话→tsx-header Alpha", 24, toPage(alphaKey), nil)
			t.Logf("%s/tsx-page-header: 逐帧验证完成，共 %d 个场景", prof.name, hr.scenes)
		})
	}
}
