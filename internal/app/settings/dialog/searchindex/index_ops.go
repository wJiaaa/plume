// index_ops.go 实现工作区符号索引统计加载、一键重建索引、试搜 ≥ 2 字符校验与工作区选择浮层挂载。
package searchindex

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/commands/symbols"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

func activeWorkspace(st *IndexState, host IndexHost) (root, displayName string) {
	if st != nil && strings.TrimSpace(st.SelectedWorkspace) != "" {
		ws := strings.TrimSpace(st.SelectedWorkspace)
		for _, pr := range host.Projects {
			if pr.RootPath == ws {
				return ws, pr.Name
			}
		}
		return ws, filepath.Base(ws)
	}
	if ws := strings.TrimSpace(host.WorkspaceRoot); ws != "" {
		for _, pr := range host.Projects {
			if pr.RootPath == ws {
				return ws, pr.Name
			}
		}
		return ws, filepath.Base(ws)
	}
	if len(host.Projects) > 0 {
		return strings.TrimSpace(host.Projects[0].RootPath), host.Projects[0].Name
	}
	return "", ""
}

func ensureIndexLoaded(st *IndexState, host IndexHost, wsRoot string) {
	if st == nil || wsRoot == "" {
		return
	}
	if st.LoadedWorkspace == wsRoot {
		return
	}
	st.LoadedWorkspace = wsRoot
	st.StatsError = ""
	if host.Indexer != nil {
		if stats, ok := host.Indexer.Stats(wsRoot); ok {
			st.Stats = stats
			st.HasStats = true
		} else {
			st.Stats = symbols.IndexStats{WorkspaceRoot: wsRoot}
			st.HasStats = false
		}
	}
}

// RebuildIndex 手动强制重建当前工作区的符号索引并刷新统计快照。
func RebuildIndex(st *IndexState, host IndexHost, wsRoot string) error {
	if st == nil || strings.TrimSpace(wsRoot) == "" {
		return nil
	}
	lbl := host.Labels.Resolve()
	st.StatsError = ""
	st.Rebuilding = true
	defer func() { st.Rebuilding = false }()

	var stats symbols.IndexStats
	var err error
	if host.OnRebuildIndex != nil {
		stats, err = host.OnRebuildIndex(context.Background(), wsRoot)
	} else if host.Indexer != nil {
		idx, rErr := host.Indexer.Rebuild(context.Background(), wsRoot)
		if rErr != nil {
			err = rErr
		} else if idx != nil {
			stats = idx.Stats
		}
	} else {
		err = errors.New(lbl.IndexerUnavailable)
	}
	if err != nil {
		st.StatsError = err.Error()
		return err
	}
	st.Stats = stats
	st.HasStats = true
	st.LoadedWorkspace = wsRoot

	// 若试搜框已有 ≥ 2 字符查询，重建后自动用新索引刷新结果。
	if utf8.RuneCountInString(strings.TrimSpace(st.Query)) >= symbols.MinInteractiveQueryRunes {
		_ = RunInteractiveSearch(st, host, wsRoot) // 错误写入 st.SearchError 横幅。
	}
	return nil
}

// RunInteractiveSearch 执行试搜查询：严格要求 Query ≥ 2 个字符（rune），不足 2 字符直接拦截并提示。
func RunInteractiveSearch(st *IndexState, host IndexHost, wsRoot string) error {
	if st == nil {
		return nil
	}
	lbl := host.Labels.Resolve()
	trimmed := strings.TrimSpace(st.Query)
	st.SearchError = ""

	if trimmed == "" {
		st.QueryHint = ""
		st.LastQuery = ""
		st.Result = symbols.SearchResult{}
		st.HasResult = false
		return nil
	}
	if utf8.RuneCountInString(trimmed) < symbols.MinInteractiveQueryRunes {
		st.QueryHint = lbl.QueryTooShort
		st.LastQuery = ""
		st.Result = symbols.SearchResult{}
		st.HasResult = false
		return symbols.ErrQueryTooShort
	}

	st.QueryHint = ""
	if strings.TrimSpace(wsRoot) == "" {
		st.SearchError = lbl.NoWorkspaceHint
		return symbols.ErrWorkspaceRequired
	}

	opts := symbols.QueryOptions{
		Query:       trimmed,
		Interactive: true,
		Limit:       symbols.DefaultSearchLimit,
	}
	var res symbols.SearchResult
	var err error
	if host.QuerySymbols != nil {
		res, err = host.QuerySymbols(context.Background(), wsRoot, opts)
	} else if host.Indexer != nil {
		res, err = symbols.QueryWorkspace(context.Background(), host.Indexer, wsRoot, opts)
	} else {
		err = errors.New(lbl.IndexerUnavailable)
	}
	if err != nil {
		if errors.Is(err, symbols.ErrQueryTooShort) {
			st.QueryHint = lbl.QueryTooShort
		} else {
			st.SearchError = err.Error()
		}
		st.HasResult = false
		return err
	}
	st.Result = res
	st.HasResult = true
	st.LastQuery = trimmed
	if res.Stats.WorkspaceRoot != "" || res.Stats.FileCount > 0 || res.Stats.SymbolCount > 0 {
		st.Stats = res.Stats
		st.HasStats = true
	}
	return nil
}

// BuildIndexOverlays 挂载索引库设置页的工作区选择 Popover。
func BuildIndexOverlays(c *ui.Context, p theme.Palette, st *IndexState, host IndexHost) {
	if st == nil || !st.ProjectMenuOpen || len(host.Projects) == 0 {
		return
	}
	lbl := host.Labels.Resolve()
	ic := host.Icons.Resolve()
	wsRoot, _ := activeWorkspace(st, host)

	overlay.Popover(c, p, overlay.PopoverSpec{
		Key:          "index-ws-popover",
		AnchorHandle: st.ProjectAnchor,
		Placement:    overlay.PlacementBottom,
		Align:        overlay.AlignStart,
		Width:        260,
		MaxHeight:    overlay.PopoverMaxHeight,
		Surface:      overlay.SurfaceMenu,
		Role:         ui.RoleMenu,
		Label:        lbl.WorkspaceLabel,
		OnClose: func() {
			st.ProjectMenuOpen = false
		},
		Body: func(ui.Element) {
			for _, raw := range host.Projects {
				pr := raw
				overlay.MenuItem(c, p, overlay.MenuItemSpec{
					Key:      "index-ws-opt-" + pr.ID,
					Title:    pr.Name,
					Label:    lbl.WorkspaceLabel + " · " + pr.Name,
					Icon:     ic.Folder,
					IconSize: 14,
					Selected: pr.RootPath == wsRoot,
					OnClick: func() {
						st.SelectWorkspace(pr.RootPath)
					},
				})
			}
		},
	})
}

func kindBadgeTone(k symbols.SymbolKind) display.BadgeTone {
	switch k {
	case symbols.KindFunc, symbols.KindMethod:
		return display.BadgeInfo
	case symbols.KindStruct, symbols.KindClass, symbols.KindInterface, symbols.KindTrait:
		return display.BadgeSuccess
	case symbols.KindConst, symbols.KindEnum:
		return display.BadgeWarning
	default:
		return display.BadgeNeutral
	}
}
