// aggregator.go 实现原生子智能体角色与外部插件 UISlotMentions 快照的共存聚合器，
// 保证原生项排前、外部分区按 (Order, Key) 升序稳定排列并单节截断至 25 项。
package mentions

import (
	"cmp"
	"sort"
	"strings"
	"sync/atomic"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent/delivery/subagent"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/icons"
)

const defaultMaxExtItems = 25

// Config 配置 Aggregator 的原生角色数据源、头像渲染器与外部插件快照门面。
type Config struct {
	NativeRoles      func(cwd string) []subagent.RoleSpec
	RoleAvatar       func(role subagent.RoleSpec) func(size float32)
	ExternalSnapshot ExternalSnapshotFunc
}

// Aggregator 统一聚合原生子智能体角色与外部插件 UISlotMentions 候选项（零 sync.Mutex）。
type Aggregator struct {
	cfg    Config
	closed atomic.Bool
	rev    atomic.Uint64
}

// NewAggregator 构造 @ 提及共存聚合器。
func NewAggregator(cfg Config) *Aggregator {
	if cfg.RoleAvatar == nil {
		cfg.RoleAvatar = defaultRoleAvatarRenderer
	}
	return &Aggregator{cfg: cfg}
}

// Revision 返回目录失效后的单调递增版本号，供输入框补全缓存键感知刷新。
func (a *Aggregator) Revision() uint64 {
	if a == nil {
		return 0
	}
	return a.rev.Load()
}

// Invalidate 在插件目录启停或角色配置变化时递增版本号，驱动输入框重建 @ 候选缓存。
func (a *Aggregator) Invalidate() {
	if a == nil {
		return
	}
	a.rev.Add(1)
}

// Close 标记聚合器已关停，后续 Query 安全返回空结果。
func (a *Aggregator) Close() {
	if a == nil {
		return
	}
	a.closed.Store(true)
	a.rev.Add(1)
}

// Query 无阻塞聚合原生子智能体角色与外部 UISlotMentions 分节候选：
// 原生角色始终排最前，外部插件快照按分区优先级与名称升序排列并单节截断至 25 项。
func (a *Aggregator) Query(req Query, m locales.Messages) Result {
	if a == nil || a.closed.Load() {
		return Result{}
	}
	req.Query = strings.TrimPrefix(strings.TrimSpace(req.Query), "@")

	var sections []Section
	seenIDs := map[string]bool{}

	if subSec, ok := a.buildNativeRoleSection(req, m, seenIDs); ok {
		sections = append(sections, subSec)
	}
	if a.cfg.ExternalSnapshot != nil {
		raw := a.cfg.ExternalSnapshot(stateplugins.MentionQuery{
			PaneID: req.PaneID, SessionID: req.SessionID, CWD: req.CWD, Query: req.Query,
		}, m)
		sections = append(sections, groupSnapshotExternalItems(raw, req.Query, m, seenIDs)...)
	}

	total := 0
	for _, sec := range sections {
		total += len(sec.Items)
	}
	flat := make([]pane.AcItem, 0, total)
	for _, sec := range sections {
		flat = append(flat, sec.Items...)
	}
	return Result{
		Sections: sections,
		Items:    flat,
	}
}

func (a *Aggregator) buildNativeRoleSection(req Query, m locales.Messages, seenIDs map[string]bool) (Section, bool) {
	if a.cfg.NativeRoles == nil {
		return Section{}, false
	}
	roles := a.cfg.NativeRoles(req.CWD)
	if len(roles) == 0 {
		return Section{}, false
	}
	groupTitle := cmp.Or(strings.TrimSpace(m.ContextSegSubagents()), "Subagents")

	type scoredRole struct {
		item  pane.AcItem
		score int
	}
	var hits []scoredRole
	for _, r := range roles {
		name := strings.ToLower(strings.TrimSpace(r.Name))
		if name == "" {
			continue
		}
		label := r.LocalizedLabelIn(m)
		desc := r.LocalizedDescriptionIn(m)
		score, ok := matchRoleScore(req.Query, r, label, desc)
		if !ok {
			continue
		}
		id := "subagent-" + name
		if seenIDs[id] {
			continue
		}
		seenIDs[id] = true
		avatarKey := cmp.Or(strings.TrimSpace(r.Avatar), "subagent:"+name)
		hits = append(hits, scoredRole{
			score: score,
			item: pane.AcItem{
				Id:           id,
				GroupKey:     string(SectionSubagents),
				Group:        groupTitle,
				Kind:         pane.AcKindSkill,
				Title:        "@" + name,
				Subtitle:     desc,
				Badge:        label,
				Insert:       "@" + name,
				Icon:         icons.Bot,
				AvatarKey:    avatarKey,
				RenderAvatar: a.cfg.RoleAvatar(r),
			},
		})
	}
	if len(hits) == 0 {
		return Section{}, false
	}
	if req.Query != "" {
		sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	}
	items := make([]pane.AcItem, len(hits))
	for i, h := range hits {
		items[i] = h.item
	}
	return Section{Key: string(SectionSubagents), Title: groupTitle, Kind: SectionSubagents, Items: items}, true
}

func groupSnapshotExternalItems(raw []stateplugins.MentionItem, query string, m locales.Messages, seenIDs map[string]bool) []Section {
	if len(raw) == 0 {
		return nil
	}
	defaultCat := cmp.Or(strings.TrimSpace(m.CmdKGroupAction()), "Extensions")
	var order []string
	byKey := map[string]*Section{}
	for _, it := range raw {
		id := "mention-" + cmp.Or(strings.TrimSpace(it.ID), strings.TrimSpace(it.Title))
		if seenIDs[id] {
			continue
		}
		if query != "" {
			_, ok1 := MatchScore(query, it.Title)
			_, ok2 := MatchScore(query, it.InsertText)
			_, ok3 := MatchScore(query, it.Subtitle)
			if !ok1 && !ok2 && !ok3 {
				continue
			}
		}
		seenIDs[id] = true
		group := cmp.Or(strings.TrimSpace(it.Category), defaultCat)
		secKey := "plugin-mention-" + group
		sec := byKey[secKey]
		if sec == nil {
			sec = &Section{Key: secKey, Title: group, Kind: SectionExternal, Order: it.Priority}
			byKey[secKey] = sec
			order = append(order, secKey)
		}
		if len(sec.Items) >= defaultMaxExtItems {
			continue
		}
		ic := it.Icon
		if ic == nil {
			ic = icons.Puzzle
		}
		sec.Items = append(sec.Items, pane.AcItem{
			Id: id, GroupKey: secKey, Group: group, Kind: pane.AcKindSkill,
			Title: it.Title, Subtitle: it.Subtitle,
			Insert: cmp.Or(it.InsertText, "@"+it.Title), Icon: ic,
			AvatarKey: it.AvatarKey, RenderAvatar: it.RenderAvatar,
		})
	}
	out := make([]Section, 0, len(order))
	for _, k := range order {
		if sec := byKey[k]; len(sec.Items) > 0 {
			out = append(out, *sec)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Order != out[j].Order {
			return out[i].Order < out[j].Order
		}
		return strings.ToLower(out[i].Key) < strings.ToLower(out[j].Key)
	})
	return out
}

func matchRoleScore(query string, r subagent.RoleSpec, label, desc string) (int, bool) {
	if query == "" {
		return 1, true
	}
	best := 0
	for _, field := range []struct {
		text  string
		bonus int
	}{
		{r.Name, 30},
		{label, 20},
		{r.Label, 15},
		{desc, 0},
	} {
		if sc, ok := MatchScore(query, field.text); ok && sc+field.bonus > best {
			best = sc + field.bonus
		}
	}
	return best, best > 0
}

func defaultRoleAvatarRenderer(role subagent.RoleSpec) func(size float32) {
	av, ok := display.ParseAvatar(role.Avatar)
	if !ok {
		av = display.HashedAvatar(strings.ToLower(strings.TrimSpace(role.Name)), nil)
	}
	return func(size float32) {
		display.AgentAvatar(av, size, display.AvatarMoodIdle)
	}
}
