// window_origin.go 计算主窗口首次启动的默认居中边界，并保存/纠正启动位置：
// 首次居中，之后停在上次关掉的地方；macOS 开着台前调度时仅纠正系统在显示瞬间的水平推开。
package onboarding

import (
	"encoding/json"
	"image"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"plume/internal/infra/platform"
)

const (
	// DefaultMainWindowWidth 定义主窗口默认逻辑宽度（pt）。
	DefaultMainWindowWidth = 1240
	// DefaultMainWindowHeight 定义主窗口默认逻辑高度（pt）。
	DefaultMainWindowHeight = 760
	// windowPinPeriod 是显示后继续纠正位置的时长；系统的推移只发生在刚显示时，之后窗口归用户摆放。
	windowPinPeriod = 1500 * time.Millisecond
)

// DisplaySpec 描述一块物理显示器的全局逻辑坐标范围、工作区范围（已扣除菜单栏与 Dock）与缩放比。
type DisplaySpec struct {
	Bounds    image.Rectangle
	WorkArea  image.Rectangle
	Scale     float64
	IsPrimary bool
}

// CollectDisplaySpecs 将当前系统所有物理显示器信息转换为与窗口解耦的 DisplaySpec 切片。
func CollectDisplaySpecs() []DisplaySpec {
	raw := mygo.Screen.Displays()
	if len(raw) == 0 {
		d := mygo.Screen.PrimaryDisplay()
		if d.Bounds.Width > 0 && d.Bounds.Height > 0 {
			raw = []mygo.Display{d}
		}
	}
	primary := mygo.Screen.PrimaryDisplay()
	out := make([]DisplaySpec, 0, len(raw))
	for _, d := range raw {
		scale := d.ScaleFactor
		if scale <= 0 {
			scale = 1
		}
		out = append(out, DisplaySpec{
			Bounds:    rectFromMyGo(d.Bounds),
			WorkArea:  rectFromMyGo(d.WorkArea),
			Scale:     scale,
			IsPrimary: d.ID == primary.ID || (d.Bounds == primary.Bounds && primary.Bounds.Width > 0),
		})
	}
	return out
}

func rectFromMyGo(r mygo.Rectangle) image.Rectangle {
	if r.Width <= 0 || r.Height <= 0 {
		return image.Rectangle{}
	}
	return image.Rect(r.X, r.Y, r.X+r.Width, r.Y+r.Height)
}

// ComputeDefaultMainWindowBounds 计算主窗口在无历史位置记录时的初始逻辑矩形（全局左上角坐标系，单位 pt）。
// 规则：
//   - 水平方向对准主显示器整块屏幕正中，不受台前调度侧边条带影响；
//   - 竖直方向对准菜单栏以下、Dock 以上的可用区域正中；
//   - 若目标宽高大于可用区域，先按可用区域缩小后再居中；
//   - 仅当侧边常驻 Dock 会挡住居中后的窗口时，才水平向内让开 Dock。
func ComputeDefaultMainWindowBounds(preferredW, preferredH int, screens []DisplaySpec) image.Rectangle {
	var primary DisplaySpec
	found := false
	for _, s := range screens {
		if s.IsPrimary && !s.Bounds.Empty() {
			primary = s
			found = true
			break
		}
	}
	if !found {
		for _, s := range screens {
			if !s.Bounds.Empty() {
				primary = s
				found = true
				break
			}
		}
	}
	if !found {
		return image.Rectangle{}
	}
	bounds := primary.Bounds
	work := primary.WorkArea
	if work.Empty() {
		work = bounds
	} else {
		work = work.Intersect(bounds)
		if work.Empty() {
			work = bounds
		}
	}

	w, h := preferredW, preferredH
	if w <= 0 {
		w = DefaultMainWindowWidth
	}
	if h <= 0 {
		h = DefaultMainWindowHeight
	}
	if w > work.Dx() {
		w = work.Dx()
	}
	if h > work.Dy() {
		h = work.Dy()
	}

	x := bounds.Min.X + (bounds.Dx()-w)/2
	if x < work.Min.X {
		x = work.Min.X
	}
	if x+w > work.Max.X {
		x = work.Max.X - w
	}
	if x < work.Min.X {
		x = work.Min.X
	}
	y := work.Min.Y + (work.Dy()-h)/2
	return image.Rect(x, y, x+w, y+h)
}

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

// PrepareMainWindowPlacement 给主窗口填上首次启动的居中位置，返回建好窗口后要做的归位动作：
// 平时停回上次的位置，播放开场时改为居中并只保留上次的大小。
func PrepareMainWindowPlacement(options *mygo.WindowOptions, playIntro bool) func(*mygo.Window) {
	center := ComputeDefaultMainWindowBounds(options.Width, options.Height, CollectDisplaySpecs())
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
	c := ComputeDefaultMainWindowBounds(b.Width, b.Height, CollectDisplaySpecs())
	if c.Empty() {
		return mygo.Point{}, false
	}
	win.SetBounds(mygo.Rectangle{X: c.Min.X, Y: c.Min.Y, Width: c.Dx(), Height: c.Dy()})
	platform.SetWindowOriginUnconstrained(win.NativeHandle(), c.Min.X, c.Min.Y)
	return mygo.Point{X: c.Min.X, Y: c.Min.Y}, true
}
