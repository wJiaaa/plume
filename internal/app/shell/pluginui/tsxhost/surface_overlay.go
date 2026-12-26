// surface_overlay.go 管理 TSX 表面的非模态浮层计数、阻塞型模态弹窗计数以及跨窗口归属查询。
package tsxhost

import "strings"

func (rec *surfaceRecord) storeWindowOwnership(windowID string, popout bool) {
	if rec == nil {
		return
	}
	clean := strings.TrimSpace(windowID)
	rec.windowIDAtomic.Store(&clean)
	rec.popoutAtomic.Store(popout)
}

func (rec *surfaceRecord) currentWindowOwnership() (string, bool) {
	if rec == nil {
		return "", false
	}
	winID := strings.TrimSpace(rec.spec.WindowID)
	if ptr := rec.windowIDAtomic.Load(); ptr != nil {
		winID = *ptr
	}
	return winID, rec.popoutAtomic.Load()
}

// SurfaceWindowOwnership 无锁返回活跃 TSX 表面的归属窗口 ID 与弹出窗标记，供模态遮挡与关闭确认按窗口隔离。
func (c *Controller) SurfaceWindowOwnership(surfaceID string) (windowID string, popout, ok bool) {
	if c == nil {
		return "", false, false
	}
	snap := c.liveSurfaces.Load()
	if snap == nil {
		return "", false, false
	}
	rec, found := (*snap)[strings.TrimSpace(surfaceID)]
	if !found || rec == nil || rec.closed.Load() {
		return "", false, false
	}
	winID, isPopout := rec.currentWindowOwnership()
	return winID, isPopout, true
}

func (rec *surfaceRecord) enterOverlay(host *Host) {
	if rec == nil || rec.closed.Load() {
		return
	}
	if rec.openOverlays.Add(1) == 1 && host != nil && host.SetSurfaceOverlayOpen != nil {
		host.SetSurfaceOverlayOpen(rec.spec.SurfaceID, true)
	}
}

func (rec *surfaceRecord) leaveOverlay(host *Host) {
	if rec == nil {
		return
	}
	for {
		cur := rec.openOverlays.Load()
		if cur <= 0 {
			return
		}
		if rec.openOverlays.CompareAndSwap(cur, cur-1) {
			if cur == 1 && host != nil && host.SetSurfaceOverlayOpen != nil {
				host.SetSurfaceOverlayOpen(rec.spec.SurfaceID, false)
			}
			return
		}
	}
}

func (rec *surfaceRecord) enterModal(host *Host) {
	if rec == nil || rec.closed.Load() {
		return
	}
	if rec.openModals.Add(1) == 1 && host != nil && host.SetSurfaceModalOpen != nil {
		host.SetSurfaceModalOpen(rec.spec.SurfaceID, true)
	}
}

func (rec *surfaceRecord) leaveModal(host *Host) {
	if rec == nil {
		return
	}
	for {
		cur := rec.openModals.Load()
		if cur <= 0 {
			return
		}
		if rec.openModals.CompareAndSwap(cur, cur-1) {
			if cur == 1 && host != nil && host.SetSurfaceModalOpen != nil {
				host.SetSurfaceModalOpen(rec.spec.SurfaceID, false)
			}
			return
		}
	}
}
