// panel_files_search.go 实现工作区文件名实时检索与在面板内新建文件。
package main

import (
	"context"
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
		return
	}
	target := rel
	if !filepath.IsAbs(target) {
		target = filepath.Join(st.rootPath, filepath.FromSlash(rel))
	}
	// 用规范路径校验真实边界（穿透符号链接）且禁止直接把项目根目录当作文件创建。
	canonRoot := workspace.Canonical(st.rootPath)
	cleanTarget := workspace.Canonical(target)
	if !workspace.WithinOrIs(canonRoot, cleanTarget) || cleanTarget == canonRoot {
		a.pushToast(ui.Toast{Title: locales.FilesOutsideProjectToast(), Type: "error"})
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
		st.newFileDraft = ""
		a.openFilePreview(c, cleanTarget)
		return
	}
	if err := os.WriteFile(cleanTarget, nil, 0o644); err != nil {
		a.pushToast(ui.Toast{Title: locales.FilesCreateFailedToast(err.Error()), Type: "error"})
		return
	}
	st.creatingFile = false
	st.newFileDraft = ""
	a.refreshFilesPanel(st)
	a.openFilePreview(c, cleanTarget)
}
