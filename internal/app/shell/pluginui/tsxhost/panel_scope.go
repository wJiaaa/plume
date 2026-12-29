// panel_scope.go 提供外部 TSX 独立页的 PlumeHost.setPanelScope 作用域规范化与生命周期同步、
// page_header 40px 顶行容器构建，以及表面浮层/模态计数与跨窗口归属查询。
package tsxhost

import (
	"cmp"
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/uischema"
)

const (
	maxPanelScopeKeyBytes = 128
	maxPanelScopeProjects = 64
	maxPanelScopeSessions = 256
)

// PanelScopeProjectInput 描述外部 TSX 独立页经 PlumeHost.setPanelScope 声明的单个可切换工作项目。
type PanelScopeProjectInput struct {
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
	Dir  string `json:"dir"`
}

// PanelScopeSessionInput 描述外部 TSX 独立页经 PlumeHost.setPanelScope 声明的关联会话条目；
// 壳层在接收后会逐条校验 sum.Owner == pluginID，非归属或已归档会话一律过滤。
type PanelScopeSessionInput struct {
	ID     string `json:"id"`
	Label  string `json:"label,omitempty"`
	Member string `json:"member,omitempty"`
	Dir    string `json:"dir,omitempty"`
}

// PanelScopeSpec 描述外部 TSX 独立页借用主窗口右侧面板的作用域声明载荷；
// 传 nil 或空 Key 表示清零当前独立页声明并恢复主对话右侧面板作用域。
type PanelScopeSpec struct {
	Key            string                   `json:"key"`
	Projects       []PanelScopeProjectInput `json:"projects,omitempty"`
	DefaultProject string                   `json:"defaultProject,omitempty"`
	Sessions       []PanelScopeSessionInput `json:"sessions,omitempty"`
}

// SetPanelScope 供外部 TSX 独立页（含配套 page_header/page_sidebar）声明或清零右侧面板借用作用域；
// 非独立页槽位及隐藏态保活页的写入会被静默拒绝，且所有变更经 uiCtx.Post 切出构建期以避免 OwnedWrites。
func (b *pluginHostBridge) SetPanelScope(scope *PanelScopeSpec) {
	if b == nil || b.rec == nil || b.rec.closed.Load() || b.host == nil || b.host.Lifecycle.SetPanelScope == nil {
		return
	}
	pageID := b.rec.panelScopePageID()
	if pageID == "" {
		return
	}
	norm := normalizePanelScopeSpec(scope)
	if norm != nil && b.rec.surfaceVisible != nil && !b.rec.surfaceVisible.Peek() {
		return
	}
	seq := b.rec.panelScopeSeq.Add(1)
	b.rec.hasPanelScope.Store(norm != nil)
	rec := b.rec
	fn := b.host.Lifecycle.SetPanelScope
	pid := rec.spec.PluginID
	sid := rec.spec.SurfaceID
	apply := func() {
		if rec.closed.Load() || rec.panelScopeSeq.Load() != seq {
			return
		}
		if norm != nil && rec.surfaceVisible != nil && !rec.surfaceVisible.Peek() {
			rec.hasPanelScope.Store(false)
			return
		}
		fn(pid, pageID, sid, norm)
	}
	if rec.uiCtx != nil {
		rec.uiCtx.Post(apply)
		return
	}
	apply()
}

func (rec *surfaceRecord) panelScopePageID() string {
	if rec == nil {
		return ""
	}
	switch rec.spec.UISlot {
	case uischema.SlotPage:
		return cmp.Or(strings.TrimSpace(rec.spec.PageID), strings.TrimSpace(rec.spec.SurfaceID))
	case uischema.SlotPageHeader, uischema.SlotPageSidebar:
		return strings.TrimSpace(rec.spec.PageID)
	default:
		return ""
	}
}

func (rec *surfaceRecord) clearPanelScope(host *Host, deferred bool) {
	if rec == nil || host == nil || host.Lifecycle.SetPanelScope == nil {
		return
	}
	seq := rec.panelScopeSeq.Add(1)
	if !rec.hasPanelScope.Swap(false) {
		return
	}
	pageID := rec.panelScopePageID()
	if pageID == "" {
		return
	}
	fn := host.Lifecycle.SetPanelScope
	pid := rec.spec.PluginID
	sid := rec.spec.SurfaceID
	clearFn := func() {
		if rec.panelScopeSeq.Load() != seq {
			return
		}
		fn(pid, pageID, sid, nil)
	}
	if deferred && rec.uiCtx != nil {
		rec.uiCtx.Post(clearFn)
		return
	}
	clearFn()
}

func (rec *surfaceRecord) setMountFailed(failed bool) {
	if rec == nil || rec.mountFailed == nil || rec.uiCtx == nil {
		return
	}
	rec.uiCtx.Post(func() {
		if rec.closed.Load() || rec.mountFailed == nil {
			return
		}
		if rec.mountFailed.Peek() != failed {
			rec.mountFailed.Set(failed)
		}
	})
}

func buildTSXSurfaceContainer(spec MountSpec, rec *surfaceRecord, fillHeight bool) ui.Element {
	key := "ext-tsx-" + rec.key.surfaceID + "-" + rec.key.generation
	if spec.UISlot == uischema.SlotPageHeader {
		hiddenFn := func() bool {
			return rec.mountFailed != nil && rec.mountFailed.Get()
		}
		return ui.Row().Key(key).Style(
			s.Grow(1), s.MinWidth(0), s.Height(s.Fill),
			s.Align(s.Center), s.Overflow(s.Clip),
		).DragWindow().IgnoreInput(hiddenFn).AccessHidden(hiddenFn).Hidden(hiddenFn)
	}
	containerStyle := []s.Attr{s.Width(s.Fill)}
	if fillHeight {
		containerStyle = append(containerStyle, s.Grow(1), s.MinHeight(0), s.Overflow(s.Clip))
	}
	return ui.Column().Key(key).Style(containerStyle...)
}

func normalizePanelScopeSpec(in *PanelScopeSpec) *PanelScopeSpec {
	if in == nil {
		return nil
	}
	key := strings.TrimSpace(in.Key)
	if key == "" || len(key) > maxPanelScopeKeyBytes || containsControlRune(key) {
		return nil
	}
	out := &PanelScopeSpec{
		Key:            key,
		DefaultProject: cleanAbsScopeDir(in.DefaultProject),
	}
	if len(in.Projects) > 0 {
		seenDirs := make(map[string]struct{}, min(len(in.Projects), maxPanelScopeProjects))
		projects := make([]PanelScopeProjectInput, 0, min(len(in.Projects), maxPanelScopeProjects))
		for _, p := range in.Projects {
			if len(projects) >= maxPanelScopeProjects {
				break
			}
			dir := cleanAbsScopeDir(p.Dir)
			if dir == "" {
				continue
			}
			if _, dup := seenDirs[dir]; dup {
				continue
			}
			seenDirs[dir] = struct{}{}
			name := strings.TrimSpace(p.Name)
			if name == "" {
				name = filepath.Base(dir)
			}
			projects = append(projects, PanelScopeProjectInput{
				ID:   strings.TrimSpace(p.ID),
				Name: name,
				Dir:  dir,
			})
		}
		out.Projects = projects
	}
	if len(in.Sessions) > 0 {
		seenSIDs := make(map[string]struct{}, min(len(in.Sessions), maxPanelScopeSessions))
		sessions := make([]PanelScopeSessionInput, 0, min(len(in.Sessions), maxPanelScopeSessions))
		for _, item := range in.Sessions {
			if len(sessions) >= maxPanelScopeSessions {
				break
			}
			sid := strings.TrimSpace(item.ID)
			if sid == "" || containsControlRune(sid) {
				continue
			}
			if _, dup := seenSIDs[sid]; dup {
				continue
			}
			seenSIDs[sid] = struct{}{}
			sessions = append(sessions, PanelScopeSessionInput{
				ID:     sid,
				Label:  strings.TrimSpace(item.Label),
				Member: strings.TrimSpace(item.Member),
				Dir:    cleanAbsScopeDir(item.Dir),
			})
		}
		out.Sessions = sessions
	}
	return out
}

func cleanAbsScopeDir(raw string) string {
	dir := strings.TrimSpace(raw)
	if dir == "" || containsControlRune(dir) || !filepath.IsAbs(dir) {
		return ""
	}
	return filepath.Clean(dir)
}

func containsControlRune(str string) bool {
	for _, r := range str {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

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
	if rec.openOverlays.Add(1) == 1 && host != nil && host.Lifecycle.SetSurfaceOverlayOpen != nil {
		host.Lifecycle.SetSurfaceOverlayOpen(rec.spec.SurfaceID, true)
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
			if cur == 1 && host != nil && host.Lifecycle.SetSurfaceOverlayOpen != nil {
				host.Lifecycle.SetSurfaceOverlayOpen(rec.spec.SurfaceID, false)
			}
			return
		}
	}
}

func (rec *surfaceRecord) enterModal(host *Host) {
	if rec == nil || rec.closed.Load() {
		return
	}
	if rec.openModals.Add(1) == 1 && host != nil && host.Lifecycle.SetSurfaceModalOpen != nil {
		host.Lifecycle.SetSurfaceModalOpen(rec.spec.SurfaceID, true)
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
			if cur == 1 && host != nil && host.Lifecycle.SetSurfaceModalOpen != nil {
				host.Lifecycle.SetSurfaceModalOpen(rec.spec.SurfaceID, false)
			}
			return
		}
	}
}
