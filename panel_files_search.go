// 右侧「项目文件」后台工作区文件名过滤搜索。
package main

import (
	"io/fs"
	"path/filepath"
	"strings"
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
