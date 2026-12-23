// render_sidebar.go 实现作用域订阅、挂载级表面实例跟踪与按压修订守卫。
package pluginsurface

import (
	"fmt"
	"reflect"

	"github.com/egoist/mygo/ui"
)

type scopeWatch struct {
	sig   *ui.Signal[uint64]
	fetch func() []Surface
	last  []Surface
	refs  int
}

type mountedSurface struct {
	st        *State
	mountID   string
	docKey    string
	fetch     func() (Surface, bool)
	surfSig   *ui.Signal[*Surface]
	displayed Surface
	draft     *draftState
}

func (ms *mountedSurface) surf() Surface {
	if ms == nil || ms.surfSig == nil {
		return Surface{}
	}
	if p := ms.surfSig.Get(); p != nil {
		return *p
	}
	return Surface{}
}

func (ms *mountedSurface) surfPeek() Surface {
	if ms == nil || ms.surfSig == nil {
		return Surface{}
	}
	if p := ms.surfSig.Peek(); p != nil {
		return *p
	}
	return Surface{}
}

type actionPressGuard struct {
	ctx         *ui.Context
	pressActive bool
	hasPress    bool
	pressSurf   Surface
	pressActID  string
}

func newActionPressGuard() *actionPressGuard {
	return &actionPressGuard{ctx: ui.Current()}
}

func (g *actionPressGuard) attachPress(el ui.Element, ms *mountedSurface, actionIDFn func() string) ui.Element {
	if !el.Valid() || ms == nil {
		return el
	}
	el.OnPress(func(down bool) {
		if down {
			g.pressActive = true
			g.hasPress = true
			g.pressSurf = ms.displayed
			g.pressActID = actionIDFn()
			return
		}
		g.pressActive = false
		// MyGo 在同一松手事件中会紧随 OnPress(false) 同步调用 OnClick；若按压被拖拽取消或移出松手，通过 Post 清除旧按压快照。
		if g.ctx != nil {
			g.ctx.Post(func() {
				if !g.pressActive {
					g.hasPress = false
				}
			})
		}
	})
	return el
}

func (g *actionPressGuard) submitClick(ms *mountedSurface, actionIDFn func() string) {
	if ms == nil || ms.st == nil {
		return
	}
	var (
		snap  Surface
		actID string
	)
	if g.hasPress {
		snap = g.pressSurf
		actID = g.pressActID
		g.hasPress = false
	} else {
		snap = ms.displayed
		actID = actionIDFn()
	}
	_ = ms.st.SubmitActionForRevision(snap, ms.mountID, actID)
}

func surfaceDocKey(surf Surface) string {
	return surf.Owner + "\x00" + surf.Generation + "\x00" + surf.SurfaceID + "\x00" + surf.SessionID + "\x00" + surf.Document.ID
}

func findSurfaceByDocKey(items []Surface, docKey string) (Surface, bool) {
	for i := range items {
		if surfaceDocKey(items[i]) == docKey {
			return items[i], true
		}
	}
	return Surface{}, false
}

func (st *State) findSurfaceByIdentity(id surfaceIdentity) (Surface, bool) {
	if st == nil {
		return Surface{}, false
	}
	for i := range st.surfaces {
		if surfaceIdentityOf(st.surfaces[i]) == id {
			return st.surfaces[i], true
		}
	}
	return Surface{}, false
}

func (st *State) mountSurface(scopeKey string, initial Surface, fetch func() (Surface, bool)) *mountedSurface {
	mountID := scopeKey
	if st != nil {
		st.mountSeq++
		if scopeKey != "" {
			mountID = fmt.Sprintf("%s#%d", scopeKey, st.mountSeq)
		} else {
			mountID = fmt.Sprintf("m#%d", st.mountSeq)
		}
	}
	draft := st.ensureDraft(initial, mountID)
	initCopy := initial
	ms := &mountedSurface{
		st:        st,
		mountID:   mountID,
		docKey:    surfaceDocKey(initial),
		fetch:     fetch,
		surfSig:   ui.NewSignal(&initCopy),
		displayed: initial,
		draft:     draft,
	}
	if st != nil {
		st.mounted = append(st.mounted, ms)
	}
	ui.OnCleanup(func() {
		st.unmountSurface(ms)
	})
	return ms
}

// bindDisplayedSurface 将表面快照与真实绘制帧绑定：仅当目标根元素在 Frame 中实际绘制后才更新 ms.displayed，
// 防止后台 SetSurfaces 尚未重绘到屏幕前，键盘或点击事件误用新修订。
func bindDisplayedSurface(el ui.Element, ms *mountedSurface) {
	if !el.Valid() || ms == nil {
		return
	}
	// DrawOver 内严禁调用 Signal.Get()，此处仅经 surfPeek() 无订阅读取并在实际绘制帧记录屏幕快照。
	el.DrawOver(func(_ *ui.Painter, _ ui.Rect) {
		ms.displayed = ms.surfPeek()
	})
	first := true
	ui.Watch(ms.surfSig.Get, func(_, _ *Surface) {
		if first {
			first = false
			return
		}
		el.Repaint()
	})
}

func (st *State) mountDirectSurface(scopeKey string, initial Surface) *mountedSurface {
	sid := surfaceIdentityOf(initial)
	return st.mountSurface(scopeKey, initial, func() (Surface, bool) {
		return st.findSurfaceByIdentity(sid)
	})
}

func (st *State) unmountSurface(ms *mountedSurface) {
	if ms == nil {
		return
	}
	if st == nil {
		ms.draft.wipeSecrets()
		return
	}
	for i, item := range st.mounted {
		if item == ms {
			last := len(st.mounted) - 1
			st.mounted[i] = st.mounted[last]
			st.mounted[last] = nil
			st.mounted = st.mounted[:last]
			break
		}
	}
	st.removeDraft(draftIdentityFor(ms.surfPeek(), ms.mountID))
}

func (st *State) syncMountedSurfaces() {
	if st == nil || len(st.mounted) == 0 {
		return
	}
	for _, ms := range st.mounted {
		if ms == nil || ms.fetch == nil {
			continue
		}
		next, ok := ms.fetch()
		if !ok {
			continue
		}
		if !reflect.DeepEqual(next, ms.surfPeek()) {
			cp := next
			ms.surfSig.Set(&cp)
		}
	}
}

func (st *State) watchScope(key string, fetch func() []Surface) *ui.Signal[uint64] {
	if st == nil {
		return ui.NewSignal(uint64(0))
	}
	if st.scopeRevs == nil {
		st.scopeRevs = make(map[string]*scopeWatch)
	}
	w := st.scopeRevs[key]
	if w == nil {
		w = &scopeWatch{
			sig:   ui.NewSignal(uint64(0)),
			fetch: fetch,
			last:  cloneSurfaces(fetch()),
		}
		st.scopeRevs[key] = w
	} else {
		w.fetch = fetch
	}
	w.refs++
	ui.OnCleanup(func() {
		w.refs--
		if w.refs <= 0 && st.scopeRevs[key] == w {
			delete(st.scopeRevs, key)
		}
	})
	return w.sig
}

func (st *State) syncScopeRevs() {
	if st == nil || len(st.scopeRevs) == 0 {
		return
	}
	for _, w := range st.scopeRevs {
		if w == nil || w.fetch == nil {
			continue
		}
		cur := w.fetch()
		if !reflect.DeepEqual(cur, w.last) {
			w.last = cloneSurfaces(cur)
			w.sig.Set(w.sig.Peek() + 1)
		}
	}
}
