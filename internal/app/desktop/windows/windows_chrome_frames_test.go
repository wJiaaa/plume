// windows_chrome_frames_test.go 对独立会话窗与独立面板窗（单标题及内联多标签）做三端逐帧断言：
// 拖宽拖窄、Mac 进出全屏、顶栏按钮悬停与按下，验证不重叠、不侵入窗口按钮区、不反转、不跳变、停稳 3s 无尾跳。
package windows

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit"
	stateprefs "plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type subwinElem struct {
	id   string
	name string
	role int // 1=按钮 2=顶行文字
	b    ui.Rect
	u    ui.Rect
}

type subwinSnap struct {
	elems map[string]subwinElem
	winW  float32
}

type subwinFrameRig struct {
	t      *testing.T
	tt     *ui.Tester
	prof   popoutChromeProfile
	m      locales.Messages
	tag    string
	winW   float32
	winH   float32
	scenes int
}

func (z *subwinFrameRig) snap() subwinSnap {
	seen := map[string]int{}
	elems := map[string]subwinElem{}
	for _, in := range z.tt.AccessAll() {
		if in.Name == "" || in.Bounds.W <= 0.5 || in.Bounds.H <= 0.5 {
			continue
		}
		role := 0
		switch in.Role {
		case ui.RoleButton, ui.RoleTab, ui.RoleLink, ui.RoleSwitch, ui.RoleToggleButton, ui.RoleMenuButton, ui.RolePopUpButton:
			role = 1
		case ui.RoleText, ui.RoleHeading:
			if in.Bounds.Y >= kit.MainToolbarHeight-0.5 {
				continue
			}
			role = 2
		default:
			continue
		}
		k := in.Name
		if strings.Contains(k, "置顶") {
			k = "置顶"
		}
		if r := []rune(k); len(r) > 22 {
			k = string(r[:22])
		}
		id := fmt.Sprintf("%d|%s", role, k)
		seen[id]++
		if seen[id] > 1 {
			id = fmt.Sprintf("%s#%d", id, seen[id])
		}
		elems[id] = subwinElem{id: id, name: k, role: role, b: in.Bounds, u: in.UnclippedBounds}
	}
	return subwinSnap{elems: elems, winW: z.winW}
}

func (z *subwinFrameRig) assertFrames(kind, name, hoverTarget string, frames []subwinSnap) {
	z.scenes++
	t := z.t
	const (
		topH = kit.MainToolbarHeight
		tol  = float32(0.5)
	)
	scName := z.tag + "/" + name
	n := len(frames)
	if n < 2 {
		return
	}
	for fi, fs := range frames {
		var btns, texts []subwinElem
		for _, el := range fs.elems {
			if el.b.Y >= topH-tol {
				continue
			}
			if el.role == 1 {
				btns = append(btns, el)
			} else {
				texts = append(texts, el)
			}
		}
		for i := 0; i < len(btns); i++ {
			a := btns[i]
			isWinBtn := z.prof.customButtons && isPopoutCaptionBtn(a.name, z.m)
			if !isWinBtn {
				if z.prof.leftZone > 0 && kind != "fs" && a.b.X < z.prof.leftZone-tol {
					t.Errorf("%s 第 %d 帧: 按钮 %q (%+v) 伸进左侧窗口按钮区 %.1f", scName, fi, a.name, a.b, z.prof.leftZone)
				}
				if z.prof.rightZone > 0 && a.b.X+a.b.W > fs.winW-z.prof.rightZone+tol {
					t.Errorf("%s 第 %d 帧: 按钮 %q (%+v) 伸进右侧窗口按钮区 (winW=%.1f rz=%.1f)", scName, fi, a.name, a.b, fs.winW, z.prof.rightZone)
				}
			}
			for j := i + 1; j < len(btns); j++ {
				b := btns[j]
				if popoutRectsOverlap(a.b, b.b, tol) {
					t.Errorf("%s 第 %d 帧: 按钮重叠 %q(%+v) vs %q(%+v)", scName, fi, a.name, a.b, b.name, b.b)
				}
			}
		}
		for _, tx := range texts {
			if z.prof.leftZone > 0 && kind != "fs" && tx.b.X < z.prof.leftZone-tol {
				t.Errorf("%s 第 %d 帧: 标题 %q (%+v) 伸进左侧窗口按钮区", scName, fi, tx.name, tx.b)
			}
			if z.prof.rightZone > 0 && tx.b.X+tx.b.W > fs.winW-z.prof.rightZone+tol {
				t.Errorf("%s 第 %d 帧: 标题 %q (%+v) 伸进右侧窗口按钮区", scName, fi, tx.name, tx.b)
			}
			for _, bt := range btns {
				if popoutRectsOverlap(tx.b, bt.b, tol) && !strings.Contains(tx.name, bt.name) && !strings.Contains(bt.name, tx.name) {
					t.Errorf("%s 第 %d 帧: 标题与按钮重叠 %q(%+v) vs %q(%+v)", scName, fi, tx.name, tx.b, bt.name, bt.b)
				}
			}
		}
	}

	ids := map[string]bool{}
	for _, fs := range frames {
		for id := range fs.elems {
			ids[id] = true
		}
	}
	for id := range ids {
		type pt struct {
			fi int
			el subwinElem
		}
		var pts []pt
		for fi, fs := range frames {
			if el, ok := fs.elems[id]; ok {
				pts = append(pts, pt{fi: fi, el: el})
			}
		}
		if len(pts) < 2 {
			continue
		}
		elName := pts[0].el.name
		if kind != "hover" && pts[len(pts)-1].fi == n-1 && pts[len(pts)-2].fi == n-2 {
			a, b := pts[len(pts)-2].el.u, pts[len(pts)-1].el.u
			if math.Abs(float64(b.X-a.X)) > float64(tol) || math.Abs(float64(b.Y-a.Y)) > float64(tol) {
				t.Errorf("%s: %q 停下 3 秒后位置变化 prev=%+v cur=%+v", scName, elName, a, b)
			}
		}
		if kind == "hover" {
			minCX, maxCX := pts[0].el.u.Center().X, pts[0].el.u.Center().X
			minCY, maxCY := pts[0].el.u.Center().Y, pts[0].el.u.Center().Y
			for _, p := range pts[1:] {
				c := p.el.u.Center()
				minCX, maxCX = min(minCX, c.X), max(maxCX, c.X)
				minCY, maxCY = min(minCY, c.Y), max(maxCY, c.Y)
			}
			if maxCX-minCX > tol || maxCY-minCY > tol {
				t.Errorf("%s: %q 悬停/按下中心移动 dx=%.2f dy=%.2f", scName, elName, maxCX-minCX, maxCY-minCY)
			}
			continue
		}
		loX, hiX := pts[0].el.u.X, pts[0].el.u.X
		loY, hiY := pts[0].el.u.Y, pts[0].el.u.Y
		for _, p := range pts[1:] {
			loX, hiX = min(loX, p.el.u.X), max(hiX, p.el.u.X)
			loY, hiY = min(loY, p.el.u.Y), max(hiY, p.el.u.Y)
		}
		if pts[0].el.role == 1 && pts[0].el.u.Y < topH && hiY-loY > tol {
			t.Errorf("%s: 顶栏按钮 %q 上下移动 %.2fpx", scName, elName, hiY-loY)
		}
		spanX := hiX - loX
		if spanX <= tol {
			continue
		}
		netX := pts[len(pts)-1].el.u.X - pts[0].el.u.X
		dir := float32(1)
		if netX < 0 {
			dir = -1
		}
		for i := 1; i < len(pts); i++ {
			if pts[i].fi != pts[i-1].fi+1 {
				continue
			}
			dx := pts[i].el.u.X - pts[i-1].el.u.X
			if kind == "fs" && math.Abs(float64(netX)) > float64(tol) && dx*dir < -tol {
				t.Errorf("%s 第 %d 帧: %q 横向反转 prev=%.2f cur=%.2f", scName, pts[i].fi, elName, pts[i-1].el.u.X, pts[i].el.u.X)
			}
			if kind == "fs" && spanX >= 8 && float32(math.Abs(float64(dx))) > spanX*0.24+tol {
				t.Errorf("%s 第 %d 帧: %q 单帧跳变 %.2fpx (span=%.2f)", scName, pts[i].fi, elName, dx, spanX)
			}
			if kind == "resize" {
				winStep := float32(math.Abs(float64(frames[pts[i].fi].winW - frames[pts[i-1].fi].winW)))
				if float32(math.Abs(float64(dx))) > winStep+tol {
					t.Errorf("%s 第 %d 帧: %q 缩放位移 %.2fpx 超过窗口变化 %.2fpx", scName, pts[i].fi, elName, dx, winStep)
				}
			}
		}
	}
}

func (z *subwinFrameRig) runResize(name string, from, to, step float32) {
	var frames []subwinSnap
	for w := from; (step < 0 && w >= to) || (step > 0 && w <= to); w += step {
		z.winW = w
		z.tt.Resize(w, z.winH)
		z.tt.Frame()
		frames = append(frames, z.snap())
	}
	z.winW = to
	z.tt.Resize(to, z.winH)
	z.tt.Frame()
	frames = append(frames, z.snap())
	z.tt.Advance(3 * time.Second)
	z.tt.Frame()
	frames = append(frames, z.snap())
	z.assertFrames("resize", name, "", frames)
}

func (z *subwinFrameRig) runAll(wide, narrow float32) {
	z.tt.SetLocale("zh-Hans")
	z.tt.SetTitleBar(z.prof.bar)
	z.winW = wide
	z.tt.Resize(wide, z.winH)
	z.tt.Advance(time.Second)
	z.tt.Frame()

	z.runResize("拖窄窗口", wide, narrow, -20)
	z.runResize("拖宽窗口", narrow, wide, 20)

	if z.prof.goos == "darwin" && z.prof.bar.Left > 0 {
		for _, fs := range []bool{true, false} {
			name, bar := "退出全屏", z.prof.bar
			if fs {
				name, bar = "进入全屏", ui.TitleBar{}
			}
			var frames []subwinSnap
			frames = append(frames, z.snap())
			z.tt.SetTitleBar(bar)
			for range 22 {
				z.tt.Frame()
				frames = append(frames, z.snap())
			}
			z.tt.Advance(3 * time.Second)
			z.tt.Frame()
			frames = append(frames, z.snap())
			z.assertFrames("fs", name, "", frames)
		}
	}

	done := map[string]bool{}
	for _, el := range z.snap().elems {
		if el.role != 1 || done[el.name] || el.b.Y >= kit.MainToolbarHeight-0.5 {
			continue
		}
		done[el.name] = true
		c := el.b.Center()
		var frames []subwinSnap
		frames = append(frames, z.snap())
		z.tt.MoveTo(c)
		for range 5 {
			z.tt.Frame()
			frames = append(frames, z.snap())
		}
		z.tt.PressButton(c, 0, 1)
		for range 4 {
			z.tt.Frame()
			frames = append(frames, z.snap())
		}
		away := ui.Point{X: 200, Y: 300}
		z.tt.MoveTo(away)
		z.tt.ReleaseButton(away, 0)
		for range 5 {
			z.tt.Frame()
			frames = append(frames, z.snap())
		}
		z.assertFrames("hover", "悬停 "+el.name, el.name, frames)
	}

	for _, el := range z.snap().elems {
		if el.role == 1 && el.name == "置顶" {
			var frames []subwinSnap
			frames = append(frames, z.snap())
			z.tt.ClickAt(el.b.Center())
			frames = append(frames, z.snap())
			for range 14 {
				z.tt.Frame()
				frames = append(frames, z.snap())
			}
			z.tt.Advance(3 * time.Second)
			z.tt.Frame()
			frames = append(frames, z.snap())
			z.assertFrames("pill", "点置顶", "", frames)
			break
		}
	}
}

func TestPopoutWindowsFramesAllPlatforms(t *testing.T) {
	m := locales.In("zh-Hans")
	title := "整理季度报告的数据口径并给出差异清单"
	profiles := []popoutChromeProfile{
		popoutChromeProfiles[0], // mac
		popoutChromeProfiles[2], // windows
		popoutChromeProfiles[3], // linux-right
		popoutChromeProfiles[4], // linux-left
	}
	for _, prof := range profiles {
		t.Run(prof.name, func(t *testing.T) {
			p := theme.Compute(false, theme.AccentBlue, 0.5)
			prefs := stateprefs.DefaultPreferences()
			prefs.ReduceMotion = "off"
			body := func() { ui.Box().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill)) }

			// 1. 独立会话窗
			aSess := &state.App{
				CurrentID: "s-pop",
				RT:        &state.Runtime{},
				Prefs:     stateprefs.NewStore(prefs),
				Views:     map[string]*state.SessionView{"s-pop": {Id: "s-pop", Messages: []*statetranscript.ChatMessage{{Id: 1, Mine: true, Text: "hi", Done: true}}}},
			}
			hSess := &Host{Deps: Deps{
				WindowChromeHost: WindowChromeHost{PlatformOS: prof.goos},
				SessionPopoutHost: SessionPopoutHost{
					SessionActions:   &stubSessionActions{titleByID: func(string) string { return title }},
					BuildChatPaneFor: func(_ *state.WindowScope, _ *state.PaneScope) { body() },
				},
			},
			}
			sw := &state.SessionPopoutWindow{SessionID: "s-pop", Win: &maxStatePopoutWin{}}
			vSess := newView(aSess, hSess)
			ttSess := ui.NewTester(func() { theme.Bind(ui.NewSignal(p)); vSess.buildSessionWindowView(sw) }, 780, 640)
			zrSess := &subwinFrameRig{t: t, tt: ttSess, prof: prof, m: m, tag: prof.name + "-会话窗", winH: 640}
			zrSess.runAll(780, 460)
			ttSess.Close()

			// 2. 独立面板窗（单标题 & 内联多标签条）
			for _, inline := range []bool{false, true} {
				ap := &state.App{CurrentID: "s-main", Prefs: stateprefs.NewStore(prefs)}
				pw := &PanelPopoutWindow{
					ID:       3,
					WindowID: state.PanelWindowID(3),
					Win:      &maxStatePopoutWin{},
					TabRef:   statewf.PanelTabRef{ID: 3, Kind: string(statewf.PanelFiles), Owner: statewf.PanelOwnerKey{WindowID: state.PanelWindowID(3), SessionID: "s-main"}},
				}
				hp := &Host{Deps: Deps{
					WindowChromeHost: WindowChromeHost{PlatformOS: prof.goos},
					PanelPopoutMetaHost: PanelPopoutMetaHost{
						PanelTabIcon:  func(statewf.PanelTabRef) *ui.SVG { return icons.FileText },
						PanelTabLabel: func(statewf.PanelTabRef, locales.Messages) string { return title },
						PanelTabMeta: func(int, string, locales.Messages) (stateplugins.PanelTabMeta, bool) {
							if !inline {
								return stateplugins.PanelTabMeta{Title: title}, true
							}
							return stateplugins.PanelTabMeta{
								InlineTabs: []stateplugins.PanelInlineTab{
									{ID: "t1", Title: "标签一", Active: true, Closable: true, OnSelect: func() {}, OnClose: func() {}},
									{ID: "t2", Title: "标签二长一点", Closable: true, OnSelect: func() {}, OnClose: func() {}},
									{ID: "t3", Title: "标签三", Closable: true, OnSelect: func() {}, OnClose: func() {}},
								},
								OnNewInlineTab: func() {},
							}, true
						},
						BuildSinglePanelTabContent: func(_ *state.WindowScope, _ statewf.PanelTabRef, _ float32) { body() },
					},
				},
					panelWindows: []*PanelPopoutWindow{pw},
				}
				vp := newView(ap, hp)
				tag := prof.name + "-面板窗"
				if inline {
					tag += "多标签"
				}
				ttPan := ui.NewTester(func() { theme.Bind(ui.NewSignal(p)); vp.buildPanelWindowView(pw) }, 720, 560)
				zrPan := &subwinFrameRig{t: t, tt: ttPan, prof: prof, m: m, tag: tag, winH: 560}
				zrPan.runAll(720, 360)
				ttPan.Close()
				t.Logf("%s: 逐帧验证完成，共 %d 个场景", tag, zrPan.scenes)
			}
		})
	}
}
