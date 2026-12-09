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

func shouldRunAsync(host IndexHost) bool {
	return host.Update != nil || host.RunAsync != nil
}

func dispatchAsync(host IndexHost, fn func()) {
	if host.RunAsync != nil {
		host.RunAsync(fn)
		return
	}
	go fn()
}

func applyOnHostUI(host IndexHost, fn func()) {
	if host.Update != nil {
		host.Update(fn)
		return
	}
	fn()
}

func hostBaseCtx(host IndexHost) context.Context {
	if host.LifeCtx != nil {
		return host.LifeCtx
	}
	return context.Background()
}

// RebuildIndex 手动强制重建当前工作区的符号索引并刷新统计快照。
// 当 Host 提供 Update/RunAsync 时以带代际取消的异步后台任务运行，绝不阻塞 UI 主线程；为 nil 时同步退化兼容无头单测。
func RebuildIndex(st *IndexState, host IndexHost, wsRoot string) error {
	if st == nil || strings.TrimSpace(wsRoot) == "" {
		return nil
	}
	lbl := host.Labels.Resolve()
	if st.rebuildCancel != nil {
		st.rebuildCancel()
		st.rebuildCancel = nil
	}
	st.rebuildGen++
	gen := st.rebuildGen
	st.StatsError = ""
	st.Rebuilding = true
	st.notifyIndex()

	runRebuild := func(ctx context.Context) (symbols.IndexStats, error) {
		if host.OnRebuildIndex != nil {
			return host.OnRebuildIndex(ctx, wsRoot)
		}
		if host.Indexer != nil {
			idx, rErr := host.Indexer.Rebuild(ctx, wsRoot)
			if rErr != nil {
				return symbols.IndexStats{}, rErr
			}
			if idx != nil {
				return idx.Stats, nil
			}
			return symbols.IndexStats{}, nil
		}
		return symbols.IndexStats{}, errors.New(lbl.IndexerUnavailable)
	}

	applyResult := func(stats symbols.IndexStats, err error) {
		st.Rebuilding = false
		st.rebuildCancel = nil
		if err != nil {
			st.StatsError = err.Error()
			st.notifyIndex()
			return
		}
		st.Stats = stats
		st.HasStats = true
		st.LoadedWorkspace = wsRoot
		st.notifyIndex()
		// 若试搜框已有 ≥ 2 字符查询，重建后自动用新索引刷新结果。
		if utf8.RuneCountInString(strings.TrimSpace(st.Query)) >= symbols.MinInteractiveQueryRunes {
			_ = RunInteractiveSearch(st, host, wsRoot) // 错误写入 st.SearchError 横幅。
		}
	}

	if !shouldRunAsync(host) {
		stats, err := runRebuild(hostBaseCtx(host))
		applyResult(stats, err)
		return err
	}

	ctx, cancel := context.WithCancel(hostBaseCtx(host))
	st.rebuildCancel = cancel
	dispatchAsync(host, func() {
		defer cancel()
		stats, err := runRebuild(ctx)
		if ctx.Err() != nil {
			return
		}
		applyOnHostUI(host, func() {
			if st.rebuildGen != gen {
				return
			}
			applyResult(stats, err)
		})
	})
	return nil
}

// RunInteractiveSearch 执行试搜查询：严格要求 Query ≥ 2 个字符（rune），不足 2 字符直接拦截并提示。
// 当 Host 提供 Update/RunAsync 时采用带代际取消的异步后台查询，防止慢查询乱序覆写新结果；为 nil 时同步退化兼容无头单测。
func RunInteractiveSearch(st *IndexState, host IndexHost, wsRoot string) error {
	if st == nil {
		return nil
	}
	lbl := host.Labels.Resolve()
	trimmed := strings.TrimSpace(st.Query)
	if st.searchCancel != nil {
		st.searchCancel()
		st.searchCancel = nil
	}
	st.searchGen++
	gen := st.searchGen
	st.SearchError = ""
	st.Searching = false

	if trimmed == "" {
		st.QueryHint = ""
		st.LastQuery = ""
		st.Result = symbols.SearchResult{}
		st.HasResult = false
		st.notifySearch()
		return nil
	}
	if utf8.RuneCountInString(trimmed) < symbols.MinInteractiveQueryRunes {
		st.QueryHint = lbl.QueryTooShort
		st.LastQuery = ""
		st.Result = symbols.SearchResult{}
		st.HasResult = false
		st.notifySearch()
		return symbols.ErrQueryTooShort
	}

	st.QueryHint = ""
	if strings.TrimSpace(wsRoot) == "" {
		st.SearchError = lbl.NoWorkspaceHint
		st.notifySearch()
		return symbols.ErrWorkspaceRequired
	}

	opts := symbols.QueryOptions{
		Query:       trimmed,
		Interactive: true,
		Limit:       symbols.DefaultSearchLimit,
	}
	runQuery := func(ctx context.Context) (symbols.SearchResult, error) {
		if host.QuerySymbols != nil {
			return host.QuerySymbols(ctx, wsRoot, opts)
		}
		if host.Indexer != nil {
			return symbols.QueryWorkspace(ctx, host.Indexer, wsRoot, opts)
		}
		return symbols.SearchResult{}, errors.New(lbl.IndexerUnavailable)
	}
	applyResult := func(res symbols.SearchResult, err error) {
		st.Searching = false
		st.searchCancel = nil
		if err != nil {
			if errors.Is(err, symbols.ErrQueryTooShort) {
				st.QueryHint = lbl.QueryTooShort
			} else {
				st.SearchError = err.Error()
			}
			st.HasResult = false
			st.notifySearch()
			return
		}
		st.Result = res
		st.HasResult = true
		st.LastQuery = trimmed
		if res.Stats.WorkspaceRoot != "" || res.Stats.FileCount > 0 || res.Stats.SymbolCount > 0 {
			st.Stats = res.Stats
			st.HasStats = true
			st.notifyIndex()
		}
		st.notifySearch()
	}

	if !shouldRunAsync(host) {
		res, err := runQuery(hostBaseCtx(host))
		applyResult(res, err)
		return err
	}

	st.Searching = true
	st.notifySearch()
	ctx, cancel := context.WithCancel(hostBaseCtx(host))
	st.searchCancel = cancel
	dispatchAsync(host, func() {
		defer cancel()
		res, err := runQuery(ctx)
		if ctx.Err() != nil {
			return
		}
		applyOnHostUI(host, func() {
			if st.searchGen != gen {
				return
			}
			applyResult(res, err)
		})
	})
	return nil
}

// BuildIndexOverlays 挂载索引库设置页的工作区选择 Popover。
func BuildIndexOverlays(p theme.Palette, st *IndexState, host IndexHost) {
	if st == nil || len(host.Projects) == 0 {
		return
	}
	st.ensureSignals()
	lbl := host.Labels.Resolve()
	ic := host.Icons.Resolve()

	overlay.PopoverHost(p, st.projectMenuSig.Get, overlay.PopoverHostOptions{}, func() {
		wsRoot, _ := activeWorkspace(st, host)
		overlay.Popover(p, overlay.PopoverSpec{
			Key:       "index-ws-popover",
			Anchor:    st.ProjectAnchor,
			Placement: overlay.PlacementBottom,
			Align:     overlay.AlignStart,
			Width:     260,
			MaxHeight: overlay.PopoverMaxHeight,
			Surface:   overlay.SurfaceMenu,
			Role:      ui.RoleMenu,
			Label:     lbl.WorkspaceLabel,
			OnClose: func() {
				st.setProjectMenu(false)
			},
			Body: func(ui.Element) {
				for _, raw := range host.Projects {
					pr := raw
					overlay.MenuItem(p, overlay.MenuItemSpec{
						Key:              "index-ws-opt-" + pr.ID,
						Title:            pr.Name,
						Label:            lbl.WorkspaceLabel + " · " + pr.Name,
						Icon:             ic.Folder,
						IconSize:         14,
						Selected:         pr.RootPath == wsRoot,
						ReserveCheckSlot: true,
						OnClick: func() {
							st.SelectWorkspace(pr.RootPath)
						},
					})
				}
			},
		})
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
