// panel_files_drag.go 管理文件树内指针拖拽状态、可见行直接命中检测、目录悬停自动展开与松手移动/复制结算。
package files

import (
	"path/filepath"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/workspace"
)

func cancelDragHoverTimer(st *TabState) {
	if st == nil || st.DragHoverCancel == nil {
		return
	}
	cancel := st.DragHoverCancel
	st.DragHoverCancel = nil
	cancel()
}

// ResetFilesDragState 重置指定文件树运行态的拖拽路径、位移与悬停展开定时器。
func ResetFilesDragState(st *TabState) {
	if st == nil {
		return
	}
	cancelDragHoverTimer(st)
	st.DragActivePath = ""
	st.DragDeltaX = 0
	st.DragDeltaY = 0
	st.DragSourcePaths = nil
	st.setDragHoverDir("")
	st.DragHoverSince = time.Time{}
}

// FileTreeDragSample 描述单次文件树指针拖拽采样状态，供指针事件与单元测试共用。
type FileTreeDragSample struct {
	ActiveRendered bool
	Held           bool
	Ended          bool
	Canceled       bool
	PtrX, PtrY     float32
	Mods           ui.Modifiers
}

func hitTestVisibleTreeRows(st *TabState, rowEls map[string]ui.Element, pt ui.Point) *FileTreeNode {
	for p, el := range rowEls {
		if !el.Valid() {
			continue
		}
		b := el.Bounds()
		if b.W > 0 && b.H > 0 && pt.X >= b.X && pt.X <= b.X+b.W && pt.Y >= b.Y && pt.Y <= b.Y+b.H {
			if n := st.nodeForPath(p); n != nil {
				return n
			}
		}
	}
	return nil
}

// bindFileTreeRowDrag 在 MyGo 1.0 Retained 行元素上监听指针按压、拖动与释放，
// 直接基于可见 rowEls 包围盒与 O(1) 节点索引完成命中判定，避免 PointerMove 每帧展平整棵目录树。
func (a *view) bindFileTreeRowDrag(
	st *TabState,
	rowEls map[string]ui.Element,
	nodePath string,
	rowIsRoot bool,
	row ui.Element,
	dragSuppressed *bool,
) {
	var startPt ui.Point

	row.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			*dragSuppressed = false
			if st.DragActivePath == "" && !rowIsRoot && !workspace.IsProtectedRoot(st.AllRoots(), nodePath) {
				startPt = ev.Window
				st.DragActivePath = nodePath
				st.DragDeltaX = 0
				st.DragDeltaY = 0
			}
		case ui.PointerMove:
			if st.DragActivePath != nodePath {
				return
			}
			st.DragDeltaX = ev.Window.X - startPt.X
			st.DragDeltaY = ev.Window.Y - startPt.Y
			if len(st.DragSourcePaths) == 0 && (st.DragDeltaX*st.DragDeltaX+st.DragDeltaY*st.DragDeltaY >= 36) {
				st.DragSourcePaths = a.filesEffectiveSelection(st, nodePath)
			}
			if len(st.DragSourcePaths) > 0 {
				hitNode := hitTestVisibleTreeRows(st, rowEls, ev.Window)
				a.applyFileTreeDrag(ui.Current(), st, hitNode, FileTreeDragSample{
					ActiveRendered: true,
					Held:           true,
					PtrX:           ev.Window.X,
					PtrY:           ev.Window.Y,
					Mods:           ev.Mods,
				})
			}
		case ui.PointerRelease:
			if st.DragActivePath != nodePath {
				return
			}
			ended := len(st.DragSourcePaths) > 0
			if ended {
				*dragSuppressed = true
			}
			a.applyFileTreeDrag(ui.Current(), st, nil, FileTreeDragSample{
				ActiveRendered: true,
				Held:           false,
				Ended:          ended,
				Mods:           ev.Mods,
			})
		case ui.PointerCancel:
			if st.DragActivePath == nodePath {
				a.applyFileTreeDrag(ui.Current(), st, nil, FileTreeDragSample{
					ActiveRendered: true,
					Canceled:       true,
				})
			}
		}
	})
}

// finalizeFileTreeDrag 根据显式行包围盒查找命中节点并委托 applyFileTreeDrag 完成悬停展开或松手结算。
func (a *view) finalizeFileTreeDrag(c *ui.Context, st *TabState, rows []FlatFileRow, frameRects map[string]ui.Rect, sample FileTreeDragSample) {
	if st == nil || st.DragActivePath == "" {
		return
	}
	var hitNode *FileTreeNode
	if sample.Held && len(st.DragSourcePaths) > 0 {
		for _, r := range rows {
			if r.Node == nil {
				continue
			}
			if b, ok := frameRects[r.Node.Path]; ok && b.W > 0 && b.H > 0 &&
				sample.PtrX >= b.X && sample.PtrX <= b.X+b.W && sample.PtrY >= b.Y && sample.PtrY <= b.Y+b.H {
				hitNode = r.Node
				break
			}
		}
	}
	a.applyFileTreeDrag(c, st, hitNode, sample)
}

// applyFileTreeDrag 统一处理悬停高亮（写独立 dragHoverDir 信号，不触发全局 notifyPanel）、600ms 目录自动展开与松手移动/复制。
func (a *view) applyFileTreeDrag(c *ui.Context, st *TabState, hitNode *FileTreeNode, sample FileTreeDragSample) {
	if st == nil || st.DragActivePath == "" {
		return
	}
	if !sample.ActiveRendered || sample.Canceled {
		ResetFilesDragState(st)
		return
	}
	if sample.Held {
		a.applyFileTreeDragHover(c, st, hitNode)
		return
	}
	srcs := append([]string(nil), st.DragSourcePaths...)
	dstDir := st.DragHoverDir
	cut := sample.Mods&ui.Alt == 0
	ResetFilesDragState(st)
	if sample.Ended && len(srcs) > 0 && dstDir != "" {
		a.moveOrCopyFilePaths(st, srcs, dstDir, cut, false)
	}
}

func (a *view) applyFileTreeDragHover(c *ui.Context, st *TabState, hitNode *FileTreeNode) {
	if len(st.DragSourcePaths) == 0 {
		return
	}
	if hitNode == nil {
		if st.DragHoverDir != "" {
			cancelDragHoverTimer(st)
			st.setDragHoverDir("")
			st.DragHoverSince = time.Time{}
		}
		return
	}
	now := time.Now()
	if c != nil {
		now = c.Now()
	}
	dstDir := hitNode.Path
	if !hitNode.IsDir {
		dstDir = filepath.Dir(hitNode.Path)
	}
	if st.DragHoverDir != dstDir {
		cancelDragHoverTimer(st)
		st.setDragHoverDir(dstDir)
		st.DragHoverSince = now
		a.scheduleDragAutoExpand(c, st, hitNode, dstDir)
		return
	}
	if hitNode.IsDir && !st.isDirExpanded(hitNode.Path) && !st.DragHoverSince.IsZero() && now.Sub(st.DragHoverSince) >= 600*time.Millisecond {
		cancelDragHoverTimer(st)
		a.setFileTreeDirOpen(st, hitNode, true)
	}
}

func (a *view) scheduleDragAutoExpand(c *ui.Context, st *TabState, hitNode *FileTreeNode, targetDir string) {
	if c == nil || !hitNode.IsDir || st.isDirExpanded(hitNode.Path) {
		return
	}
	st.DragHoverCancel = c.After(600*time.Millisecond, func() {
		st.DragHoverCancel = nil
		dirNode := st.nodeForPath(targetDir)
		if st.DragActivePath != "" && st.DragHoverDir == targetDir && dirNode != nil && dirNode.IsDir && !st.isDirExpanded(dirNode.Path) {
			a.setFileTreeDirOpen(st, dirNode, true)
		}
	})
}
