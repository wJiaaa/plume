// panel_files_search.go 实现工作区文件名实时检索与在面板内新建文件。
package files

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/core/workspace"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) runFilesSearch(st *state.FilesPanelState) {
	q := strings.ToLower(strings.TrimSpace(st.Query))
	st.SearchGen++
	gen := st.SearchGen
	st.StopSearch()
	if q == "" {
		st.Searching = false
		st.SearchHits = nil
		return
	}
	roots := a.allowedFilesRoots(st)
	if st.SearchScope != "" && workspace.IsWithinRoots(roots, st.SearchScope) {
		roots = []string{filepath.Clean(st.SearchScope)}
	}
	if len(roots) == 0 {
		st.Searching = false
		st.SearchHits = nil
		return
	}
	update := a.RT.DispatchFn()
	if update == nil {
		st.Searching = false
		return
	}
	st.Searching = true
	ctx, cancel := context.WithCancel(context.Background())
	st.SearchCancel = cancel
	// 80ms 防抖 + context 取消旧搜索，大仓库快速打字不堆积并发全量 WalkDir。
	st.SearchTimer = time.AfterFunc(80*time.Millisecond, func() {
		if ctx.Err() != nil {
			return
		}
		const maxHits = 200
		var hits []state.FileSearchHit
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
					hits = append(hits, state.FileSearchHit{Rel: display, Path: p})
				}
				return nil
			})
		}
		if ctx.Err() != nil {
			return
		}
		update(func() {
			if st.SearchGen != gen {
				return
			}
			st.Searching = false
			st.SearchHits = hits
			if a.host.NotifyPopoutWindows != nil {
				a.host.NotifyPopoutWindows()
			}
		})
	})
}

func (a *view) createNewFileInFilesPanel(c *ui.Context, st *state.FilesPanelState) {
	if st == nil || (st.RootPath == "" && st.CreateBaseDir == "") {
		return
	}
	rel := strings.TrimSpace(st.NewFileDraft)
	if rel == "" {
		st.CreatingFile = false
		st.CreatingDir = false
		return
	}
	baseDir := st.CreateBaseDir
	if baseDir == "" {
		baseDir = st.RootPath
	}
	target := rel
	if !filepath.IsAbs(target) {
		target = filepath.Join(baseDir, filepath.FromSlash(rel))
	}
	// 用规范路径校验全部源目录及同脉 scratch 真实边界（穿透符号链接），禁止把任何源根目录当作文件创建。
	roots := a.allowedFilesRoots(st)
	cleanTarget := workspace.Canonical(target)
	if !workspace.IsWithinRoots(roots, cleanTarget) || workspace.IsProtectedRoot(roots, cleanTarget) {
		a.PushToast(ui.Toast{Title: locales.FilesOutsideProjectToast(), Type: "error"})
		return
	}
	if st.CreatingDir {
		if err := os.MkdirAll(cleanTarget, 0o755); err != nil {
			a.PushToast(ui.Toast{Title: locales.FilesCreateDirFailedToast(err.Error()), Type: "error"})
			return
		}
		st.CreatingFile = false
		st.CreatingDir = false
		st.CreateBaseDir = ""
		st.NewFileDraft = ""
		st.SelectedPath = cleanTarget
		a.refreshFilesPanel(st)
		return
	}
	if err := os.MkdirAll(filepath.Dir(cleanTarget), 0o755); err != nil {
		a.PushToast(ui.Toast{Title: locales.FilesCreateDirFailedToast(err.Error()), Type: "error"})
		return
	}
	if info, err := os.Stat(cleanTarget); err == nil {
		if info.IsDir() {
			a.PushToast(ui.Toast{Title: locales.FilesIsDirectoryError(), Type: "error"})
			return
		}
		a.PushToast(ui.Toast{Title: locales.FilesAlreadyExistsToast()})
		st.CreatingFile = false
		st.CreatingDir = false
		st.CreateBaseDir = ""
		st.NewFileDraft = ""
		a.host.OpenFilePreview(c, cleanTarget)
		return
	}
	if err := os.WriteFile(cleanTarget, nil, 0o644); err != nil {
		a.PushToast(ui.Toast{Title: locales.FilesCreateFailedToast(err.Error()), Type: "error"})
		return
	}
	st.CreatingFile = false
	st.CreatingDir = false
	st.CreateBaseDir = ""
	st.NewFileDraft = ""
	st.SelectedPath = cleanTarget
	a.refreshFilesPanel(st)
	a.host.OpenFilePreview(c, cleanTarget)
}

func (a *view) selectedFilesBaseDir(st *state.FilesPanelState) string {
	if st == nil {
		return ""
	}
	if st.SelectedPath != "" {
		if n := findFileTreeNode(st.Roots, st.SelectedPath); n != nil {
			if n.IsDir {
				return n.Path
			}
			return filepath.Dir(n.Path)
		}
	}
	return st.RootPath
}

func findFileTreeNode(nodes []*state.FileTreeNode, path string) *state.FileTreeNode {
	for _, n := range nodes {
		if n.Path == path {
			return n
		}
		if len(n.Children) > 0 {
			if hit := findFileTreeNode(n.Children, path); hit != nil {
				return hit
			}
		}
	}
	return nil
}

func (a *view) buildFilesSearchResults(c *ui.Context, tab *state.PanelTab, st *state.FilesPanelState, p theme.Palette) {
	m := locales.In(c.Locale())
	if st.Searching {
		ui.Box(c.Key(fmt.Sprintf("files-searching-%d", tab.Id))).Grow(1).MinHeight(0).FillWidth().Padding(6, 6, 12, 6).Children(func() {
			ui.Text(c, m.FilesSearching()).FontSize(12.5).TextColor(p.InkFaint).Padding(12, 8)
		})
		return
	}
	if len(st.SearchHits) == 0 {
		ui.Box(c.Key(fmt.Sprintf("files-nomatch-%d", tab.Id))).Grow(1).MinHeight(0).FillWidth().Padding(6, 6, 12, 6).Children(func() {
			ui.Text(c, m.FilesNoMatch()).FontSize(12.5).TextColor(p.InkFaint).Padding(12, 8)
		})
		return
	}
	hits := st.SearchHits
	st.SearchListState.Key = func(i int) any {
		if i >= 0 && i < len(hits) {
			return hits[i].Path
		}
		return i
	}
	searchWrap := ui.Box(c.Key(fmt.Sprintf("files-search-wrap-%d", tab.Id))).Grow(1).MinHeight(0).FillWidth().Clip()
	searchWrap.Children(func() {
		listEl := ui.List(c.Key(fmt.Sprintf("files-search-list-%d", tab.Id)), &st.SearchListState, len(hits), func(i int) {
			hit := hits[i]
			row := ui.ButtonBase(c.Key(fmt.Sprintf("fhit-%d-%s", tab.Id, hit.Path))).FillWidth().Height(28).
				Padding(0, 8).Radius(p.RSM).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(hit.Rel)
			bg := ui.Transparent
			if st.SelectedPath == hit.Path {
				bg = p.CardHover
			} else if row.Hovered() {
				bg = p.CardHover.Alpha(0.7)
			}
			p.Hover(row.Background(bg)).Children(func() {
				ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
					look := icons.FileLookFor(hit.Rel, false, false)
					ui.Icon(c, look.Icon).Size(13, 13).TextColor(look.Color(p.DarkMix)).Shrink(0)
					ui.Text(c, hit.Rel).FontSize(12.5).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
				})
			})
			row.OnClick(func() {
				st.SelectedPath = hit.Path
				if a.host.OpenFilePreview != nil {
					a.host.OpenFilePreview(c, hit.Path)
				}
			})
		}).Fill().Padding(6, 6, 12, 6).Gap(2).TrackScroll(&st.SearchScroll).Scrollbars(false)
		anim.AttachNativeListPhysics(c, p, fmt.Sprintf("files-search-list-%d", tab.Id), searchWrap, listEl, &st.SearchScroll, anim.NativeScrollOptions{
			Reduced:     a.ReduceMotion(c),
			TopInset:    4,
			BottomInset: 4,
		})
	})
}
