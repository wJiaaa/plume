// panel_files_search.go 实现工作区文件名实时检索与在面板内新建文件。
package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
)

func (a *app) runFilesSearch(st *filesPanelState) {
	q := strings.ToLower(strings.TrimSpace(st.query))
	st.searchGen++
	gen := st.searchGen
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
	update := a.update
	go func() {
		const maxHits = 200
		var hits []fileSearchHit
		multiRoot := len(roots) > 1
		for _, root := range roots {
			base := filepath.Base(root)
			_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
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
		update(func() {
			if st.searchGen != gen {
				return
			}
			st.searching = false
			st.searchHits = hits
		})
	}()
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
	cleanTarget := filepath.Clean(target)
	if !strings.HasPrefix(cleanTarget, filepath.Clean(st.rootPath)+string(filepath.Separator)) && cleanTarget != filepath.Clean(st.rootPath) {
		a.pushToast(ui.Toast{Title: locales.FilesOutsideProjectToast(), Type: "error"})
		return
	}
	if err := os.MkdirAll(filepath.Dir(cleanTarget), 0o755); err != nil {
		a.pushToast(ui.Toast{Title: locales.FilesCreateDirFailedToast(err.Error()), Type: "error"})
		return
	}
	if _, err := os.Stat(cleanTarget); err == nil {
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
