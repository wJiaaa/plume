// panel_files_search.go 实现工作区文件名实时检索与在面板内新建文件。
package app

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/workspace"
)

func (a *app) runFilesSearch(st *filesPanelState) {
	q := strings.ToLower(strings.TrimSpace(st.query))
	st.searchGen++
	gen := st.searchGen
	st.stopSearch()
	if q == "" {
		st.searching = false
		st.searchHits = nil
		return
	}
	roots := st.allRoots()
	if st.searchScope != "" && workspace.IsWithinRoots(roots, st.searchScope) {
		roots = []string{filepath.Clean(st.searchScope)}
	}
	if len(roots) == 0 {
		st.searching = false
		st.searchHits = nil
		return
	}
	st.searching = true
	ctx, cancel := context.WithCancel(context.Background())
	st.searchCancel = cancel
	update := a.update
	// 80ms 防抖 + context 取消旧搜索，大仓库快速打字不堆积并发全量 WalkDir。
	st.searchTimer = time.AfterFunc(80*time.Millisecond, func() {
		if ctx.Err() != nil {
			return
		}
		const maxHits = 200
		var hits []fileSearchHit
		multiRoot := len(roots) > 1
		for _, root := range roots {
			if ctx.Err() != nil {
				return
			}
			base := filepath.Base(root)
			_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
				if ctx.Err() != nil {
					return fs.SkipAll
				}
				if err != nil {
					return nil
				}
				if len(hits) >= maxHits {
					return fs.SkipAll
				}
				name := d.Name()
				if d.IsDir() {
					switch name {
					case ".git", "node_modules", "dist", "build", ".next", "__pycache__", ".venv", "vendor":
						if p != root {
							return filepath.SkipDir
						}
					}
					return nil
				}
				if name == ".DS_Store" {
					return nil
				}
				rel, err := filepath.Rel(root, p)
				if err != nil {
					rel = name
				}
				display := filepath.ToSlash(rel)
				if multiRoot {
					display = base + "/" + display
				}
				if strings.Contains(strings.ToLower(display), q) {
					hits = append(hits, fileSearchHit{rel: display, path: p})
				}
				return nil
			})
		}
		if ctx.Err() != nil {
			return
		}
		update(func() {
			if st.searchGen != gen {
				return
			}
			st.searching = false
			st.searchHits = hits
			a.notifyPopoutWindows()
		})
	})
}

func (a *app) createNewFileInFilesPanel(c *ui.Context, st *filesPanelState) {
	if st == nil || st.rootPath == "" {
		return
	}
	rel := strings.TrimSpace(st.newFileDraft)
	if rel == "" {
		st.creatingFile = false
		st.creatingDir = false
		return
	}
	baseDir := st.createBaseDir
	if baseDir == "" {
		baseDir = st.rootPath
	}
	target := rel
	if !filepath.IsAbs(target) {
		target = filepath.Join(baseDir, filepath.FromSlash(rel))
	}
	// 用规范路径校验全部源目录真实边界（穿透符号链接），支持向所有额外源目录新建，且禁止把任何源根目录当作文件创建。
	roots := st.allRoots()
	cleanTarget := workspace.Canonical(target)
	if !workspace.IsWithinRoots(roots, cleanTarget) || workspace.IsProtectedRoot(roots, cleanTarget) {
		a.pushToast(ui.Toast{Title: locales.FilesOutsideProjectToast(), Type: "error"})
		return
	}
	if st.creatingDir {
		if err := os.MkdirAll(cleanTarget, 0o755); err != nil {
			a.pushToast(ui.Toast{Title: locales.FilesCreateDirFailedToast(err.Error()), Type: "error"})
			return
		}
		st.creatingFile = false
		st.creatingDir = false
		st.createBaseDir = ""
		st.newFileDraft = ""
		st.selectedPath = cleanTarget
		a.refreshFilesPanel(st)
		return
	}
	if err := os.MkdirAll(filepath.Dir(cleanTarget), 0o755); err != nil {
		a.pushToast(ui.Toast{Title: locales.FilesCreateDirFailedToast(err.Error()), Type: "error"})
		return
	}
	if info, err := os.Stat(cleanTarget); err == nil {
		if info.IsDir() {
			a.pushToast(ui.Toast{Title: locales.FilesIsDirectoryError(), Type: "error"})
			return
		}
		a.pushToast(ui.Toast{Title: locales.FilesAlreadyExistsToast()})
		st.creatingFile = false
		st.creatingDir = false
		st.createBaseDir = ""
		st.newFileDraft = ""
		a.openFilePreview(c, cleanTarget)
		return
	}
	if err := os.WriteFile(cleanTarget, nil, 0o644); err != nil {
		a.pushToast(ui.Toast{Title: locales.FilesCreateFailedToast(err.Error()), Type: "error"})
		return
	}
	st.creatingFile = false
	st.creatingDir = false
	st.createBaseDir = ""
	st.newFileDraft = ""
	st.selectedPath = cleanTarget
	a.refreshFilesPanel(st)
	a.openFilePreview(c, cleanTarget)
}

func (a *app) selectedFilesBaseDir(st *filesPanelState) string {
	if st == nil {
		return ""
	}
	if st.selectedPath != "" {
		if n := findFileTreeNode(st.roots, st.selectedPath); n != nil {
			if n.isDir {
				return n.path
			}
			return filepath.Dir(n.path)
		}
	}
	return st.rootPath
}

func findFileTreeNode(nodes []*fileTreeNode, path string) *fileTreeNode {
	for _, n := range nodes {
		if n.path == path {
			return n
		}
		if len(n.children) > 0 {
			if hit := findFileTreeNode(n.children, path); hit != nil {
				return hit
			}
		}
	}
	return nil
}

func (a *app) buildFilesSearchResults(c *ui.Context, tab *panelTab, st *filesPanelState, p palette) {
	m := locales.In(c.Locale())
	if st.searching {
		ui.Box(c.Key(fmt.Sprintf("files-searching-%d", tab.id))).Grow(1).MinHeight(0).FillWidth().Padding(6, 6, 12, 6).Children(func() {
			ui.Text(c, m.FilesSearching()).FontSize(12.5).TextColor(p.inkFaint).Padding(12, 8)
		})
		return
	}
	if len(st.searchHits) == 0 {
		ui.Box(c.Key(fmt.Sprintf("files-nomatch-%d", tab.id))).Grow(1).MinHeight(0).FillWidth().Padding(6, 6, 12, 6).Children(func() {
			ui.Text(c, m.FilesNoMatch()).FontSize(12.5).TextColor(p.inkFaint).Padding(12, 8)
		})
		return
	}
	hits := st.searchHits
	st.searchListState.Key = func(i int) any {
		if i >= 0 && i < len(hits) {
			return hits[i].path
		}
		return i
	}
	ui.List(c.Key(fmt.Sprintf("files-search-list-%d", tab.id)), &st.searchListState, len(hits), func(i int) {
		hit := hits[i]
		row := ui.ButtonBase(c.Key(fmt.Sprintf("fhit-%d-%s", tab.id, hit.path))).FillWidth().Height(28).
			Padding(0, 8).Radius(p.rSM).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(hit.rel)
		bg := ui.Transparent
		if st.selectedPath == hit.path {
			bg = p.cardHover
		} else if row.Hovered() {
			bg = p.cardHover.Alpha(0.7)
		}
		p.hover(row.Background(bg)).Children(func() {
			ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, fileIconForName(hit.rel)).Size(13, 13).TextColor(p.inkMuted).Shrink(0)
				ui.Text(c, hit.rel).FontSize(12.5).TextColor(p.ink).SingleLine().Grow(1).MinWidth(0)
			})
		})
		row.OnClick(func() {
			st.selectedPath = hit.path
			a.openFilePreview(c, hit.path)
		})
	}).Grow(1).MinHeight(0).FillWidth().Padding(6, 6, 12, 6).Gap(2).TrackScroll(&st.searchScroll)
}
