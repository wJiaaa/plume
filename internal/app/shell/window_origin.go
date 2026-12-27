// window_origin.go 让主窗口启动后停在该在的位置：首次居中，之后停在上次关掉的地方。
// macOS 开着台前调度时，系统会在窗口显示的瞬间把它往右推，给左侧缩略图让位。
package shell

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"

	deskonboarding "plume/internal/app/desktop/onboarding"
	"plume/internal/infra/platform"
)

// windowPinPeriod 是显示后继续纠正位置的时长；系统的推移只发生在刚显示时，之后窗口归用户摆放。
const windowPinPeriod = 1500 * time.Millisecond

// savedWindowOrigin 返回 MyGo 为指定 StateKey 记下的窗口左上角；没有有效记录时返回 false。
func savedWindowOrigin(key string) (mygo.Point, bool) {
	dir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil || strings.TrimSpace(dir) == "" {
		return mygo.Point{}, false
	}
	raw, err := os.ReadFile(filepath.Join(dir, "window-state.json"))
	if err != nil {
		return mygo.Point{}, false
	}
	return parseSavedWindowOrigin(raw, key)
}

func parseSavedWindowOrigin(raw []byte, key string) (mygo.Point, bool) {
	var states map[string]struct {
		X          int  `json:"x"`
		Y          int  `json:"y"`
		Width      int  `json:"width"`
		Height     int  `json:"height"`
		Maximized  bool `json:"maximized"`
		FullScreen bool `json:"fullScreen"`
	}
	if err := json.Unmarshal(raw, &states); err != nil {
		return mygo.Point{}, false
	}
	st, ok := states[key]
	if !ok || st.Width <= 0 || st.Height <= 0 || st.Maximized || st.FullScreen {
		return mygo.Point{}, false
	}
	return mygo.Point{X: st.X, Y: st.Y}, true
}

// pushedAside 判断窗口是否被系统水平推开：高度位置没变、只往右移。用户拖动或换屏后的位置不符合，不去纠正。
func pushedAside(cur, want mygo.Point) bool {
	return cur.Y == want.Y && cur.X > want.X
}

// pinMainWindowOrigin 在窗口显示前后的一小段时间里，把被系统推开的窗口放回 want。
func pinMainWindowOrigin(win *mygo.Window, want mygo.Point) {
	var until time.Time
	restore := func() {
		if !until.IsZero() && time.Now().After(until) {
			return
		}
		b := win.Bounds()
		if pushedAside(mygo.Point{X: b.X, Y: b.Y}, want) {
			platform.SetWindowOriginUnconstrained(win.NativeHandle(), want.X, want.Y)
		}
	}
	restore()
	win.OnShow(func() {
		if until.IsZero() {
			until = time.Now().Add(windowPinPeriod)
		}
		restore()
	})
	win.OnMove(restore)
}

// prepareMainWindowPlacement 给主窗口填上首次启动的居中位置，返回建好窗口后要做的归位动作：
// 平时停回上次的位置，播放开场时改为居中并只保留上次的大小。
func prepareMainWindowPlacement(options *mygo.WindowOptions, playIntro bool) func(*mygo.Window) {
	center := deskonboarding.ComputeDefaultMainWindowBounds(options.Width, options.Height, deskonboarding.CollectDisplaySpecs())
	if !center.Empty() {
		options.Width, options.Height = center.Dx(), center.Dy()
		options.Position = &mygo.Point{X: center.Min.X, Y: center.Min.Y}
	}
	origin, ok := savedWindowOrigin(options.StateKey)
	if !ok && !center.Empty() {
		origin, ok = mygo.Point{X: center.Min.X, Y: center.Min.Y}, true
	}
	return func(win *mygo.Window) {
		if playIntro {
			// 开场的小窗口从正中放大成主窗口，所以不沿用上次的位置。
			if at, centered := centerMainWindow(win); centered {
				origin, ok = at, true
			}
		}
		if ok {
			pinMainWindowOrigin(win, origin)
		}
	}
}

// centerMainWindow 把窗口按现有大小移到主屏正中，返回新的左上角；最大化或全屏的窗口不动。
func centerMainWindow(win *mygo.Window) (mygo.Point, bool) {
	if win.IsMaximized() || win.IsFullScreen() {
		return mygo.Point{}, false
	}
	b := win.Bounds()
	c := deskonboarding.ComputeDefaultMainWindowBounds(b.Width, b.Height, deskonboarding.CollectDisplaySpecs())
	if c.Empty() {
		return mygo.Point{}, false
	}
	win.SetBounds(mygo.Rectangle{X: c.Min.X, Y: c.Min.Y, Width: c.Dx(), Height: c.Dy()})
	platform.SetWindowOriginUnconstrained(win.NativeHandle(), c.Min.X, c.Min.Y)
	return mygo.Point{X: c.Min.X, Y: c.Min.Y}, true
}
