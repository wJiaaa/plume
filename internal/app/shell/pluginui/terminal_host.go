// terminal_host.go 定义面向宿主原生终端控件的直连租约契约 TerminalConn、TerminalAttachment，
// 并复用 Manager.mu 提供按 (pluginID, connectionID) 维度的唯一 PTY 读泵复用与安全解绑能力。
package pluginui

import (
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
)

// TerminalConn 抽象适配 mygo/plugins/terminal.Options.Conn 的直连交互终端读写与尺寸同步契约。
type TerminalConn interface {
	io.ReadWriteCloser
	Resize(cols, rows int) error
}

// TerminalAttachment 承载面向宿主原生终端控件的单条直连 PTY 绑定句柄与解绑回调。
// 该结构仅归宿主终端挂载层管理，严禁作为插件 RPC 线协议字段序列化。
type TerminalAttachment struct {
	ConnectionID string
	HostName     string
	User         string
	Addr         string
	PTY          TerminalConn
	Done         <-chan struct{}
	OnDetach     func(func()) func()
	Detach       func()
}

type termRelayKey struct {
	pluginID string
	connID   string
}

type relayConn struct {
	TerminalConn
	*io.PipeReader
}

func (c relayConn) Read(p []byte) (int, error) { return c.PipeReader.Read(p) }
func (c relayConn) Close() error               { return c.PipeReader.Close() }

type hostedTerminal struct {
	term    *terminal.Terminal
	release func()
}

type ptyRelay struct {
	attachCh chan *io.PipeWriter
	stopCh   chan struct{}
	stopOnce sync.Once
	stopped  atomic.Bool
	activePW atomic.Pointer[io.PipeWriter]
	hosted   atomic.Pointer[hostedTerminal]
	exited   chan struct{}
}

func (r *ptyRelay) closeActivePW() {
	if r == nil {
		return
	}
	if pw := r.activePW.Swap(nil); pw != nil {
		// 主动关闭活跃写端以立即打断阻塞在 PipeWriter.Write 的读泵协程，关闭操作幂等。
		_ = pw.Close()
	}
}

func (r *ptyRelay) drainQueuedPW() {
	if r == nil {
		return
	}
	select {
	case queued := <-r.attachCh:
		if queued != nil {
			// 回收尚未被读泵接管的挂起写端，确保对端终端读协程立即收到 EOF 退出。
			_ = queued.Close()
		}
	default:
	}
}

func (r *ptyRelay) closeHostedTerminal() {
	if r == nil {
		return
	}
	h := r.hosted.Swap(nil)
	if h == nil {
		return
	}
	if h.release != nil {
		h.release()
	}
	if h.term != nil {
		_ = h.term.Close()
	}
}

func (r *ptyRelay) stop() {
	if r == nil {
		return
	}
	// 先置原子停止位并关闭 stopCh，再同步关闭活跃与挂起写端及常驻终端实例，与 runPTYRelay 形成全序屏障防止阻塞写挂死。
	r.stopped.Store(true)
	r.stopOnce.Do(func() { close(r.stopCh) })
	r.closeActivePW()
	r.drainQueuedPW()
	r.closeHostedTerminal()
}

func (r *ptyRelay) isDead() bool {
	if r == nil || r.stopped.Load() {
		return true
	}
	select {
	case <-r.stopCh:
		return true
	case <-r.exited:
		return true
	default:
		return false
	}
}

// BorrowTerminalRelay 在 Manager 级为活跃 (pluginID, connID) 复用唯一 PTY 读泵并交接新管道，
// 避免视图卸载重挂载或显隐切换重复起读协程抢读丢字节，且关闭视图端绝不误关底层流式终端连接。
func (m *Manager) BorrowTerminalRelay(pluginID, connID string, pty TerminalConn) TerminalConn {
	if m == nil || m.st == nil || pty == nil {
		return pty
	}
	key := termRelayKey{pluginID: strings.TrimSpace(pluginID), connID: strings.TrimSpace(connID)}
	pr, pw := io.Pipe()
	var stalePW, prevActivePW *io.PipeWriter
	var started *ptyRelay

	m.mu.Lock()
	if m.st.closed {
		m.mu.Unlock()
		// 管理器已关闭时立即关闭新管道两端，防止调用方悬空等待。
		_ = pw.Close()
		_ = pr.Close()
		return relayConn{TerminalConn: pty, PipeReader: pr}
	}
	if m.st.termRelays == nil {
		m.st.termRelays = map[termRelayKey]*ptyRelay{}
	}
	r := m.st.termRelays[key]
	if r.isDead() {
		r = &ptyRelay{
			attachCh: make(chan *io.PipeWriter, 1),
			stopCh:   make(chan struct{}),
			exited:   make(chan struct{}),
		}
		m.st.termRelays[key] = r
		started = r
	} else {
		// 先换出旧活跃写端再投递新写端，既可打断旧读端未消费造成的写阻塞，又不会误关刚入队的新写端。
		prevActivePW = r.activePW.Swap(nil)
	}
	select {
	case stalePW = <-r.attachCh:
	default:
	}
	r.attachCh <- pw
	m.mu.Unlock()

	if prevActivePW != nil {
		// 关闭被新视图接管的旧写端，避免旧读端未消费导致读泵永久阻塞。
		_ = prevActivePW.Close()
	}
	if stalePW != nil {
		// 回收尚未被读泵接管的旧写入端，避免悬空管道。
		_ = stalePW.Close()
	}
	if started != nil {
		go m.runPTYRelay(key, started, pty)
	}
	return relayConn{TerminalConn: pty, PipeReader: pr}
}

// ReleaseTerminalRelay 在连接断开、租约撤销或主动断连时注销指定连接的 PTY 读泵与常驻终端实例并唤醒退出。
func (m *Manager) ReleaseTerminalRelay(pluginID, connID string) {
	if m == nil || m.st == nil {
		return
	}
	key := termRelayKey{pluginID: strings.TrimSpace(pluginID), connID: strings.TrimSpace(connID)}
	m.mu.Lock()
	r := m.st.termRelays[key]
	delete(m.st.termRelays, key)
	m.mu.Unlock()
	r.stop()
}

// GetHostedTerminal 返回指定 (pluginID, connID) 当前在管理器中常驻保活的原生终端实例（不存在或已停用返回 nil）。
func (m *Manager) GetHostedTerminal(pluginID, connID string) *terminal.Terminal {
	if m == nil || m.st == nil {
		return nil
	}
	key := termRelayKey{pluginID: strings.TrimSpace(pluginID), connID: strings.TrimSpace(connID)}
	m.mu.RLock()
	r := m.st.termRelays[key]
	m.mu.RUnlock()
	if r == nil || r.isDead() {
		return nil
	}
	h := r.hosted.Load()
	if h == nil {
		return nil
	}
	return h.term
}

// BindHostedTerminal 将常驻 *terminal.Terminal 绑定到活跃 (pluginID, connID) 读泵生命周期上；
// 切标签或切页卸载视图时不销毁该终端以完整保留滚屏历史与持续消费远端 PTY，仅在断连或插件停用时统一释放。
func (m *Manager) BindHostedTerminal(pluginID, connID string, term *terminal.Terminal, release func()) bool {
	if m == nil || m.st == nil || term == nil {
		return false
	}
	key := termRelayKey{pluginID: strings.TrimSpace(pluginID), connID: strings.TrimSpace(connID)}
	m.mu.RLock()
	closed := m.st.closed
	r := m.st.termRelays[key]
	m.mu.RUnlock()
	if closed || r == nil || r.isDead() {
		return false
	}
	next := &hostedTerminal{term: term, release: release}
	prev := r.hosted.Swap(next)
	// 先写入再复检停止位：若 stop() 并发抢先置位，则回滚换出并交由调用方自行清理，杜绝泄漏与锁竞争。
	if r.stopped.Load() {
		if r.hosted.CompareAndSwap(next, nil) && prev != nil {
			if prev.release != nil {
				prev.release()
			}
			if prev.term != nil && prev.term != term {
				_ = prev.term.Close()
			}
		}
		return false
	}
	if prev != nil {
		if prev.release != nil {
			prev.release()
		}
		if prev.term != nil && prev.term != term {
			_ = prev.term.Close()
		}
	}
	return true
}

// TrackTerminalFocus 监听宿主托管原生终端控件的焦点变化并按表面计数，
// 供独立页与右侧面板在终端聚焦时保护 Escape 不被全局快捷键抢占退出页面。
func (m *Manager) TrackTerminalFocus(surfaceID string, el ui.Element) {
	sid := strings.TrimSpace(surfaceID)
	if m == nil || sid == "" || !el.Valid() {
		return
	}
	focused := false
	apply := func(next, notify bool) {
		if next == focused {
			return
		}
		focused = next
		m.setTerminalFocus(sid, next, notify)
	}
	if ui.Untrack(el.Focused) {
		apply(true, false)
	}
	first := true
	ui.Watch(el.Focused, func(next, _ bool) {
		if first {
			first = false
			return
		}
		apply(next, true)
	})
	ui.OnCleanup(func() {
		apply(false, true)
	})
}

// SetTerminalFocus 更新指定表面下聚焦中原生终端的计数，仅在 0/非0 边界翻转时通知宿主刷新快捷键门控。
func (m *Manager) SetTerminalFocus(surfaceID string, focused bool) {
	m.setTerminalFocus(strings.TrimSpace(surfaceID), focused, true)
}

func (m *Manager) setTerminalFocus(surfaceID string, focused, notify bool) {
	if m == nil || m.st == nil || surfaceID == "" {
		return
	}
	boundaryChanged := false
	m.mu.Lock()
	if !m.st.closed {
		if m.st.focusedTermSurfaces == nil {
			m.st.focusedTermSurfaces = map[string]int{}
		}
		cur := m.st.focusedTermSurfaces[surfaceID]
		if focused {
			m.st.focusedTermSurfaces[surfaceID] = cur + 1
			boundaryChanged = cur == 0
		} else if cur > 1 {
			m.st.focusedTermSurfaces[surfaceID] = cur - 1
		} else if cur == 1 {
			delete(m.st.focusedTermSurfaces, surfaceID)
			boundaryChanged = true
		}
	}
	m.mu.Unlock()
	if boundaryChanged && notify {
		m.invalidate()
	}
}

// HasFocusedTerminal 报告指定表面当前是否存在持有键盘焦点的托管原生终端。
func (m *Manager) HasFocusedTerminal(surfaceID string) bool {
	sid := strings.TrimSpace(surfaceID)
	if m == nil || m.st == nil || sid == "" {
		return false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.st.closed {
		return false
	}
	return m.st.focusedTermSurfaces[sid] > 0
}

// HasFocusedTerminalForPlugin 报告目标插件任意活跃外部表面当前是否存在持有键盘焦点的托管原生终端。
func (m *Manager) HasFocusedTerminalForPlugin(pluginID string) bool {
	pid := strings.TrimSpace(pluginID)
	if m == nil || m.st == nil || pid == "" {
		return false
	}
	prefix := externalSlotPrefix + pid + ":"
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.st.closed {
		return false
	}
	for sid, cnt := range m.st.focusedTermSurfaces {
		if cnt > 0 && strings.HasPrefix(sid, prefix) {
			return true
		}
	}
	return false
}

func (a *ExternalUIAdapter) hasSurfaceOverlay(surfaceID string) bool {
	return a != nil && a.cfg.Manager != nil && a.cfg.Manager.HasSurfaceOverlay(surfaceID)
}

// RailPageConsumesEscape 报告指定插件独立页当前是否应优先消费 Escape（含活跃子弹层或聚焦中的托管原生终端）。
func (a *ExternalUIAdapter) RailPageConsumesEscape(pageID string) bool {
	if a.HasRailPageOverlay(pageID) {
		return true
	}
	pageID = strings.TrimSpace(pageID)
	if a == nil || a.cfg.Manager == nil || pageID == "" || !strings.HasPrefix(pageID, externalSlotPrefix) {
		return false
	}
	if a.cfg.Manager.HasFocusedTerminal(pageID) {
		return true
	}
	if pid := pluginIDFromExternalSurface(pageID); pid != "" {
		return a.cfg.Manager.HasFocusedTerminalForPlugin(pid)
	}
	return false
}

// PrimaryOpenTarget 解析已启用插件的首选直达交互入口，按独立页 > 原生模态窗 > 右侧面板顺序返回。
func (a *ExternalUIAdapter) PrimaryOpenTarget(pluginID string) (pluginapi.UISlotKind, string, bool) {
	pid := strings.TrimSpace(pluginID)
	if a == nil || pid == "" {
		return "", "", false
	}
	if pages := a.slotsByKind(pluginapi.UISlotPage, pid); len(pages) > 0 {
		return pluginapi.UISlotPage, externalSlotKey(pages[0].PluginID, pages[0].Slot.ID), true
	}
	if modals := a.slotsByKind(pluginapi.UISlotModal, pid); len(modals) > 0 {
		return pluginapi.UISlotModal, modals[0].Slot.ID, true
	}
	if panels := a.slotsByKind(pluginapi.UISlotPanel, pid); len(panels) > 0 {
		return pluginapi.UISlotPanel, externalSlotKey(panels[0].PluginID, panels[0].Slot.ID), true
	}
	return "", "", false
}

// HasHTMLSettingsSlot 报告目标插件的设置页槽位是否由外置隔离 HTML WebView 承载（TSX 与声明式设置页返回 false）。
func (a *ExternalUIAdapter) HasHTMLSettingsSlot(pluginID string) bool {
	pid := strings.TrimSpace(pluginID)
	if a == nil || pid == "" {
		return false
	}
	for _, e := range a.slotsByKind(pluginapi.UISlotSettings, pid) {
		if strings.TrimSpace(e.Origin) == "builtin" {
			continue
		}
		if e.Slot.Presentation == "" || e.Slot.Presentation == pluginapi.PresentationHTML {
			return true
		}
	}
	return false
}

// ReleasePluginTerminalRelays 注销并停止指定插件名下的全部 PTY 读泵，供停用或租约批量撤销调用。
func (m *Manager) ReleasePluginTerminalRelays(pluginID string) {
	pid := strings.TrimSpace(pluginID)
	if m == nil || m.st == nil || pid == "" {
		return
	}
	m.mu.Lock()
	stopped := detachPluginTermRelaysLocked(m.st, pid)
	m.mu.Unlock()
	for _, rl := range stopped {
		rl.stop()
	}
}

func detachPluginTermRelaysLocked(st *managerState, pluginID string) []*ptyRelay {
	var stopped []*ptyRelay
	for rk, rl := range st.termRelays {
		if rk.pluginID == pluginID {
			stopped = append(stopped, rl)
			delete(st.termRelays, rk)
		}
	}
	return stopped
}

func detachAllTermRelaysLocked(st *managerState) []*ptyRelay {
	var stopped []*ptyRelay
	for rk, rl := range st.termRelays {
		stopped = append(stopped, rl)
		delete(st.termRelays, rk)
	}
	return stopped
}

func (m *Manager) runPTYRelay(key termRelayKey, r *ptyRelay, src TerminalConn) {
	var pw *io.PipeWriter
	var lifeDone <-chan struct{}
	if m.lifeCtx != nil {
		lifeDone = m.lifeCtx.Done()
		go func() {
			select {
			case <-lifeDone:
				r.stop()
			case <-r.exited:
			}
		}()
	}
	isCancelled := func() bool {
		if r.stopped.Load() {
			return true
		}
		select {
		case <-r.stopCh:
			return true
		case <-lifeDone:
			return true
		default:
			return false
		}
	}
	defer func() {
		// 先在锁内关闭 exited 并摘表，阻止并发 BorrowTerminalRelay 继续向 attachCh 投递新写入端，再彻底排空关闭管道。
		m.mu.Lock()
		close(r.exited)
		if m.st != nil && m.st.termRelays[key] == r {
			delete(m.st.termRelays, key)
		}
		m.mu.Unlock()
		r.closeActivePW()
		if pw != nil {
			// 退出清理阶段关闭幂等，忽略重复关闭错误。
			_ = pw.Close()
		}
		r.drainQueuedPW()
	}()
	for buf := make([]byte, 4096); ; {
		if isCancelled() {
			return
		}
		n, err := src.Read(buf)
		for off := 0; off < n; {
			if isCancelled() {
				return
			}
			if pw == nil {
				select {
				case <-r.stopCh:
					return
				case <-lifeDone:
					return
				case pw = <-r.attachCh:
				}
			} else {
				// 有新视图管道入队接管时立即切换，关闭旧写端通知旧消费者退出。
				select {
				case next := <-r.attachCh:
					r.activePW.CompareAndSwap(pw, nil)
					_ = pw.Close()
					pw = next
				default:
				}
			}
			if pw == nil {
				continue
			}
			// 先登记活跃写端再复检停止位：若 stop() 先行则直接退出，否则 stop() 必将关闭该写端打断阻塞写。
			r.activePW.Store(pw)
			if isCancelled() {
				r.activePW.CompareAndSwap(pw, nil)
				_ = pw.Close()
				pw = nil
				return
			}
			w, werr := pw.Write(buf[off:n])
			if off += w; werr != nil {
				// 对端视图已解绑关闭读取端或被停泵/新接管打断，丢弃旧写端；若已停泵立即退出，否则保序等待重附着。
				r.activePW.CompareAndSwap(pw, nil)
				_ = pw.Close()
				pw = nil
				if isCancelled() {
					return
				}
			}
		}
		if err != nil {
			return
		}
	}
}

// IsTSXRailPage 报告目标独立主舞台页是否由外置 presentation="tsx" 视图承载（可纳入有限保活池）。
func (a *ExternalUIAdapter) IsTSXRailPage(pageID string) bool {
	if a == nil {
		return false
	}
	e, ok := a.findSlot(pluginapi.UISlotPage, strings.TrimSpace(pageID))
	return ok && e.Slot.Presentation == pluginapi.PresentationTSX && e.Origin != "builtin"
}

// SyncActiveTSXRailPage 同步主窗口当前活跃的外部 TSX 独立页（空串或非 TSX 页表示切离）：
// 切离页转入隐藏保活并启动空闲回收计时，目标页恢复可见态并刷新 LRU 序；同时清理目录中已移除的过期保活槽位。
func (a *ExternalUIAdapter) SyncActiveTSXRailPage(pageID string) {
	if a == nil || a.tsxKeepAlive == nil {
		return
	}
	a.tsxKeepAlive.Prune(a.IsTSXRailPage)
	pid := strings.TrimSpace(pageID)
	if pid == "" || !a.IsTSXRailPage(pid) {
		a.tsxKeepAlive.SyncActive("", "", nil)
		return
	}
	entry, ok := a.findSlot(pluginapi.UISlotPage, pid)
	if !ok {
		a.tsxKeepAlive.SyncActive("", "", nil)
		return
	}
	surfs := []string{pid}
	if sb, hasSB := a.findPageSidebarSlot(pid); hasSB && sb.Slot.Presentation == pluginapi.PresentationTSX {
		surfs = append(surfs, externalSlotKey(sb.PluginID, sb.Slot.ID))
	}
	if hdr, hasHdr := a.findPageHeaderSlot(pid); hasHdr && hdr.Slot.Presentation == pluginapi.PresentationTSX {
		surfs = append(surfs, externalSlotKey(hdr.PluginID, hdr.Slot.ID))
	}
	a.tsxKeepAlive.SyncActive(pid, entry.PluginID, surfs)
}

// KeptTSXRailPages 返回当前主舞台保活池中按插入顺序稳定的外部 TSX 独立页 ID 列表（供 ui.For 零重建复用）。
func (a *ExternalUIAdapter) KeptTSXRailPages() []string {
	if a == nil || a.tsxKeepAlive == nil {
		return nil
	}
	return a.tsxKeepAlive.KeptPages()
}

// KeptTSXRailPageSidebars 返回当前保活池中声明了自定义侧栏槽位的外部 TSX 独立页 ID 列表，
// 保证常驻侧栏与主舞台对同一页面的保活与淘汰严格同生共死。
func (a *ExternalUIAdapter) KeptTSXRailPageSidebars() []string {
	kept := a.KeptTSXRailPages()
	if len(kept) == 0 {
		return nil
	}
	out := make([]string, 0, len(kept))
	for _, id := range kept {
		if a.HasRailPageSidebar(id) {
			out = append(out, id)
		}
	}
	return out
}

// KeptTSXRailPageHeaders 返回当前保活池中声明了 TSX page_header 槽位的外部独立页 ID 列表，
// 保证顶行页头与主舞台对同一页面的保活、隐藏与淘汰严格同步。
func (a *ExternalUIAdapter) KeptTSXRailPageHeaders() []string {
	kept := a.KeptTSXRailPages()
	if len(kept) == 0 {
		return nil
	}
	out := make([]string, 0, len(kept))
	for _, id := range kept {
		if a.HasTSXRailPageHeader(id) {
			out = append(out, id)
		}
	}
	return out
}

// SetTSXPageKeepAliveLimits 调整外部 TSX 独立页保活上限与离页空闲淘汰时长（主要供单测确定性验证使用）。
func (a *ExternalUIAdapter) SetTSXPageKeepAliveLimits(maxPages int, idleTTL time.Duration) {
	if a != nil && a.tsxKeepAlive != nil {
		a.tsxKeepAlive.SetLimits(maxPages, idleTTL)
	}
}

func (a *ExternalUIAdapter) cleanupTSXPlugin(pluginID, reason string) {
	if a == nil {
		return
	}
	if a.tsxHost != nil {
		a.tsxHost.UnmountPlugin(pluginID, reason)
		return
	}
	if a.tsxKeepAlive != nil {
		a.tsxKeepAlive.DropPlugin(pluginID)
	}
}

func (a *ExternalUIAdapter) cleanupTSXPluginBefore(pluginID string, maxMountSeq uint64, reason string) bool {
	if a == nil {
		return true
	}
	if a.tsxHost == nil {
		if a.tsxKeepAlive != nil {
			a.tsxKeepAlive.DropPlugin(pluginID)
		}
		return true
	}
	return a.tsxHost.UnmountPluginBefore(pluginID, maxMountSeq, reason)
}
