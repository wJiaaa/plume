// contributors.go 实现标准通用扩展槽（LinkOpenerContributor、DeleteNoteContributor、ComposerChipContributor）的查询收集，
// 以及外部插件贡献者的线程安全注册，使内置插件与外部插件平等参与同一优先级槽位队列。
package plugins

import (
	"cmp"
	"slices"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// ExternalContributor 描述外部插件或宿主适配器注入到标准扩展槽队列中的贡献者条目。
// Priority 沿用 Prioritized 约定（数值越小越靠前，默认 0）；Enabled 为 nil 时视为始终启用。
type ExternalContributor struct {
	ID          string
	Priority    int
	Contributor any
	Enabled     func() bool
}

type externalContributorEntry struct {
	token       uint64
	id          string
	priority    int
	contributor any
	enabled     func() bool
}

func snapshotExternalEntries(r *Registry) []externalContributorEntry {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	var snap []externalContributorEntry
	if len(r.extContribs) > 0 {
		snap = slices.Clone(r.extContribs)
	}
	r.mu.RUnlock()
	return snap
}

// RegisterExternalContributor 向注册表追加一个外部槽位贡献者，并返回幂等注销函数。
// 若 item.Contributor 为 nil 或 r 为 nil，则直接返回空操作函数。
func (r *Registry) RegisterExternalContributor(item ExternalContributor) func() {
	if r == nil || item.Contributor == nil {
		return func() {}
	}
	r.mu.Lock()
	r.extContribToken++
	token := r.extContribToken
	r.extContribs = append(r.extContribs, externalContributorEntry{
		token:       token,
		id:          item.ID,
		priority:    item.Priority,
		contributor: item.Contributor,
		enabled:     item.Enabled,
	})
	r.mu.Unlock()

	return func() {
		r.mu.Lock()
		for i, entry := range r.extContribs {
			if entry.token == token {
				r.extContribs = slices.Delete(r.extContribs, i, i+1)
				break
			}
		}
		r.mu.Unlock()
	}
}

// SetExternalContributors 用给定快照原子替换当前注册表的全部外部槽位贡献者（传空即清空）。
func (r *Registry) SetExternalContributors(items ...ExternalContributor) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(items) == 0 {
		r.extContribs = nil
		return
	}
	next := make([]externalContributorEntry, 0, len(items))
	for _, item := range items {
		if item.Contributor == nil {
			continue
		}
		r.extContribToken++
		next = append(next, externalContributorEntry{
			token:       r.extContribToken,
			id:          item.ID,
			priority:    item.Priority,
			contributor: item.Contributor,
			enabled:     item.Enabled,
		})
	}
	r.extContribs = next
}

type rankedContributor[T any] struct {
	priority   int
	isExternal bool
	id         string
	seq        uint64
	item       T
}

// collectMergedContributors 合并已启用的内置插件与外部贡献者：
// 无外部匹配项时直接复用 collectContributors[T]；存在外部匹配项时按 Priority 升序合并，
// 同优先级下当 externalLatestFirst 为真时外部优先且后注册者优先，否则内置优先、同源按 ID/注册序排列。
func collectMergedContributors[T any](r *Registry, externalLatestFirst bool) []T {
	if r == nil {
		return nil
	}
	extSnap := snapshotExternalEntries(r)
	if len(extSnap) == 0 {
		return collectContributors[T](r)
	}

	var extMatched []rankedContributor[T]
	for _, entry := range extSnap {
		if entry.enabled != nil && !entry.enabled() {
			continue
		}
		c, ok := entry.contributor.(T)
		if !ok {
			continue
		}
		extMatched = append(extMatched, rankedContributor[T]{
			priority:   entry.priority,
			isExternal: true,
			id:         entry.id,
			seq:        entry.token,
			item:       c,
		})
	}
	if len(extMatched) == 0 {
		return collectContributors[T](r)
	}

	r.mu.RLock()
	ranked := make([]rankedContributor[T], 0, len(r.sorted)+len(extMatched))
	for _, e := range r.sorted {
		if !e.enabled {
			continue
		}
		if c, ok := e.plugin.(T); ok {
			ranked = append(ranked, rankedContributor[T]{
				priority: e.priority,
				id:       e.manifest.ID,
				item:     c,
			})
		}
	}
	r.mu.RUnlock()

	ranked = append(ranked, extMatched...)
	slices.SortStableFunc(ranked, func(a, b rankedContributor[T]) int {
		if c := cmp.Compare(a.priority, b.priority); c != 0 {
			return c
		}
		if externalLatestFirst {
			if a.isExternal != b.isExternal {
				if a.isExternal {
					return -1
				}
				return 1
			}
			if a.isExternal {
				return cmp.Compare(b.seq, a.seq)
			}
			return cmp.Compare(a.id, b.id)
		}
		if a.isExternal != b.isExternal {
			if !a.isExternal {
				return -1
			}
			return 1
		}
		if (a.id == "") != (b.id == "") {
			if a.id != "" {
				return -1
			}
			return 1
		}
		if c := cmp.Compare(a.id, b.id); c != 0 {
			return c
		}
		return cmp.Compare(a.seq, b.seq)
	})

	out := make([]T, len(ranked))
	for i, item := range ranked {
		out[i] = item.item
	}
	return out
}

// LinkOpeners 返回全部已启用的链接打开贡献者（含内置与外部），按优先级升序排列；同优先级下外部优先且后注册者优先。
func (r *Registry) LinkOpeners() []LinkOpenerContributor {
	return collectMergedContributors[LinkOpenerContributor](r, true)
}

// DeleteNoteContributors 返回全部已启用的会话删除风险提示贡献者（含内置与外部），按优先级确定性排序。
func (r *Registry) DeleteNoteContributors() []DeleteNoteContributor {
	return collectMergedContributors[DeleteNoteContributor](r, false)
}

// ComposerChipContributors 返回全部已启用的输入框状态小签贡献者（含内置与外部），按优先级确定性排序。
func (r *Registry) ComposerChipContributors() []ComposerChipContributor {
	return collectMergedContributors[ComposerChipContributor](r, false)
}

type externalSettingsContributor struct {
	provider ExternalSettingsProvider
	pluginID string
}

func (e externalSettingsContributor) BuildSettingsBody(c *ui.Context, p theme.Palette, _ locales.Messages) {
	if e.provider != nil {
		e.provider.BuildPluginSettingsBody(c, p, e.pluginID)
	}
}

func findExternalSettingsContributor(r *Registry, pluginID string) SettingsContributor {
	if r == nil || pluginID == "" {
		return nil
	}
	for _, entry := range snapshotExternalEntries(r) {
		if entry.enabled != nil && !entry.enabled() {
			continue
		}
		if provider, ok := entry.contributor.(ExternalSettingsProvider); ok && provider.HasPluginSettings(pluginID) {
			return externalSettingsContributor{provider: provider, pluginID: pluginID}
		}
	}
	return nil
}

// SettingsNavEntry 描述外部插件动态注册到「设置」左侧导航栏与 Cmd+K 设置直达列表的分组条目。
type SettingsNavEntry struct {
	SectionID string
	PluginID  string
	GroupID   string
	Title     string
	Subtitle  string
	Icon      *ui.SVG
	Order     int
}

// SettingsNavContributor 由可将已启用插件注册进设置左侧导航分组的扩展适配器实现。
type SettingsNavContributor interface {
	SettingsNavEntries(m locales.Messages) []SettingsNavEntry
}

// SettingsNavEntries 汇总所有已启用扩展动态声明的设置左侧导航条目，去重并按 Order、Title、PluginID 确定性排序。
func (r *Registry) SettingsNavEntries(m locales.Messages) []SettingsNavEntry {
	contributors := collectMergedContributors[SettingsNavContributor](r, false)
	if len(contributors) == 0 {
		return nil
	}
	var out []SettingsNavEntry
	seen := make(map[string]struct{})
	for _, contrib := range contributors {
		for _, entry := range contrib.SettingsNavEntries(m) {
			if entry.SectionID == "" || entry.GroupID == "" {
				continue
			}
			if _, dup := seen[entry.SectionID]; dup {
				continue
			}
			seen[entry.SectionID] = struct{}{}
			out = append(out, entry)
		}
	}
	slices.SortStableFunc(out, func(a, b SettingsNavEntry) int {
		return cmp.Or(
			cmp.Compare(a.Order, b.Order),
			cmp.Compare(a.Title, b.Title),
			cmp.Compare(a.PluginID, b.PluginID),
			cmp.Compare(a.SectionID, b.SectionID),
		)
	})
	return out
}
