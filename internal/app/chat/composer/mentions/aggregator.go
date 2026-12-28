// aggregator.go 实现原生子智能体角色 + 本体工作区文件 + 外部插件 UISlotMentions 共存聚合器，
// 保证原生项排前、外部按目录序分节，并采用无锁 atomic 世代与防抖异步回填屏蔽过期结果。
package mentions

import (
	"cmp"
	"context"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent/delivery/subagent"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/icons"
)

const (
	defaultDebounce     = 120 * time.Millisecond
	defaultCacheTTL     = 5 * time.Second
	defaultQueryTimeout = 500 * time.Millisecond
	defaultMaxFileItems = 28
	defaultMaxExtItems  = 25
)

// Config 配置 Aggregator 的防抖时长、缓存 TTL、原生/外部数据源及 UI 唤醒回调。
type Config struct {
	Debounce         time.Duration
	CacheTTL         time.Duration
	QueryTimeout     time.Duration
	MaxFileItems     int
	Now              func() time.Time
	BaseCtx          func() context.Context
	Spawn            func(fn func())
	Dispatch         func(fn func())
	OnUpdate         func()
	NativeRoles      func(cwd string) []subagent.RoleSpec
	RoleAvatar       func(role subagent.RoleSpec) func(size float32)
	Files            func(sessionID, cwd string) []FileCandidate
	Providers        func() []ExternalProvider
	ExternalSnapshot ExternalSnapshotFunc
}

type extCacheSnap struct {
	key      string
	epoch    uint64
	seq      uint64
	at       time.Time
	sections []Section
}

type extIssuedReq struct {
	key   string
	epoch uint64
	at    time.Time
}

// Aggregator 统一聚合原生子智能体角色、本体工作区文件与外部插件 UISlotMentions 候选项（零 sync.Mutex）。
type Aggregator struct {
	cfg      Config
	closed   atomic.Bool
	epoch    atomic.Uint64
	seq      atomic.Uint64
	rev      atomic.Uint64
	cache    atomic.Pointer[extCacheSnap]
	inFlight atomic.Pointer[extIssuedReq]
}

// NewAggregator 构造带有默认防抖与超时参数的 @ 提及共存聚合器。
func NewAggregator(cfg Config) *Aggregator {
	if cfg.Debounce <= 0 {
		cfg.Debounce = defaultDebounce
	}
	if cfg.CacheTTL <= 0 {
		cfg.CacheTTL = defaultCacheTTL
	}
	if cfg.QueryTimeout <= 0 {
		cfg.QueryTimeout = defaultQueryTimeout
	}
	if cfg.MaxFileItems <= 0 {
		cfg.MaxFileItems = defaultMaxFileItems
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.BaseCtx == nil {
		cfg.BaseCtx = context.Background
	}
	if cfg.Spawn == nil {
		cfg.Spawn = func(fn func()) { go fn() }
	}
	if cfg.RoleAvatar == nil {
		cfg.RoleAvatar = defaultRoleAvatarRenderer
	}
	return &Aggregator{cfg: cfg}
}

// Revision 返回外部异步结果回填或目录失效后的单调递增版本号，供 UI 响应式感知刷新。
func (a *Aggregator) Revision() uint64 {
	if a == nil {
		return 0
	}
	return a.rev.Load()
}

// Invalidate 在插件目录启停或工作区变化时递增世代并清空外部提及缓存，自动丢弃在途陈旧回包。
func (a *Aggregator) Invalidate() {
	if a == nil {
		return
	}
	a.epoch.Add(1)
	a.seq.Add(1)
	a.cache.Store(nil)
	a.inFlight.Store(nil)
	a.rev.Add(1)
}

// Close 停止接受新的异步外部提及回填，安全忽略后续晚到结果。
func (a *Aggregator) Close() {
	if a == nil {
		return
	}
	a.closed.Store(true)
	a.epoch.Add(1)
	a.seq.Add(1)
}

// Query 无阻塞聚合原生角色、工作区文件与外部 UISlotMentions 分节候选：
// 原生子智能体角色排最前，本体工作区文件次之，外部插件按目录序分节排后，外部未命中缓存时防抖后台查询。
func (a *Aggregator) Query(req Query, m locales.Messages) Result {
	if a == nil {
		return Result{}
	}
	cleanQuery := strings.TrimPrefix(strings.TrimSpace(req.Query), "@")
	req.Query = cleanQuery

	var sections []Section
	seenIDs := map[string]bool{}

	if subSec, ok := a.buildNativeRoleSection(req, m, seenIDs); ok {
		sections = append(sections, subSec)
	}
	if fileSec, ok := a.buildFileSection(req, m, seenIDs); ok {
		sections = append(sections, fileSec)
	}

	extSections, pending := a.resolveExternalSections(req, m, seenIDs)
	sections = append(sections, extSections...)

	total := 0
	for _, sec := range sections {
		total += len(sec.Items)
	}
	flat := make([]state.AcItem, 0, total)
	for _, sec := range sections {
		flat = append(flat, sec.Items...)
	}
	return Result{
		Sections:        sections,
		Items:           flat,
		ExternalPending: pending,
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
		item  state.AcItem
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
			item: state.AcItem{
				Id:           id,
				GroupKey:     string(SectionSubagents),
				Group:        groupTitle,
				Kind:         state.AcKindSkill,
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
	items := make([]state.AcItem, len(hits))
	for i, h := range hits {
		items[i] = h.item
	}
	return Section{Key: string(SectionSubagents), Title: groupTitle, Kind: SectionSubagents, Items: items}, true
}

func (a *Aggregator) buildFileSection(req Query, m locales.Messages, seenIDs map[string]bool) (Section, bool) {
	if a.cfg.Files == nil {
		return Section{}, false
	}
	files := a.cfg.Files(req.SessionID, req.CWD)
	if len(files) == 0 {
		return Section{}, false
	}
	groupTitle := cmp.Or(strings.TrimSpace(m.AcGroupFilesDirs()), "Files")
	type scoredFile struct {
		file  FileCandidate
		score int
	}
	hits := make([]scoredFile, 0, min(len(files), 64))
	for _, f := range files {
		rel := strings.TrimSpace(f.Rel)
		if rel == "" {
			continue
		}
		sc, ok := MatchScore(req.Query, rel)
		if !ok {
			continue
		}
		if f.Touched {
			sc += 40
		}
		if !f.IsDir {
			sc += 5
		}
		hits = append(hits, scoredFile{file: f, score: sc})
	}
	if len(hits) == 0 {
		return Section{}, false
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].score != hits[j].score {
			return hits[i].score > hits[j].score
		}
		return hits[i].file.Rel < hits[j].file.Rel
	})
	limit := min(len(hits), a.cfg.MaxFileItems)
	items := make([]state.AcItem, 0, limit)
	for i := 0; i < limit; i++ {
		f := hits[i].file
		id := "file-" + f.Rel
		if seenIDs[id] {
			continue
		}
		seenIDs[id] = true
		kind, base := state.AcKindFile, filepath.Base(f.Rel)
		ic, insert := kit.FileIconForName(base), "@"+f.Rel
		if f.IsDir {
			kind, ic, insert = state.AcKindDir, icons.Folder, "@"+f.Rel+"/"
		}
		dirPart := filepath.Dir(f.Rel)
		if dirPart == "." {
			dirPart = ""
		}
		items = append(items, state.AcItem{
			Id: id, GroupKey: string(SectionFiles), Group: groupTitle,
			Kind: kind, Title: base, Subtitle: dirPart, Insert: insert, Icon: ic,
		})
	}
	if len(items) == 0 {
		return Section{}, false
	}
	return Section{Key: string(SectionFiles), Title: groupTitle, Kind: SectionFiles, Items: items}, true
}

func (a *Aggregator) resolveExternalSections(req Query, m locales.Messages, seenIDs map[string]bool) ([]Section, bool) {
	var out []Section
	pending := false

	if a.cfg.Providers != nil {
		providers := sortedExternalProviders(a.cfg.Providers())
		if len(providers) > 0 {
			cached, needAsync := a.lookupOrScheduleExternal(req, providers)
			pending = needAsync
			for _, sec := range cached {
				if filtered, ok := filterSectionItems(sec, req.Query, seenIDs); ok {
					out = append(out, filtered)
				}
			}
		}
	}

	if a.cfg.ExternalSnapshot != nil {
		raw := a.cfg.ExternalSnapshot(stateplugins.MentionQuery{
			PaneID: req.PaneID, SessionID: req.SessionID, CWD: req.CWD, Query: req.Query,
		}, m)
		out = append(out, groupSnapshotExternalItems(raw, req.Query, m, seenIDs)...)
	}
	return out, pending
}

func (a *Aggregator) lookupOrScheduleExternal(req Query, providers []ExternalProvider) ([]Section, bool) {
	epoch := a.epoch.Load()
	key := req.Query + "\x00" + req.SessionID + "\x00" + req.CWD
	now := a.cfg.Now()

	snap := a.cache.Load()
	if snap != nil && snap.epoch == epoch && snap.key == key && now.Sub(snap.at) < a.cfg.CacheTTL {
		return snap.sections, false
	}
	issued := a.inFlight.Load()
	needFetch := issued == nil || issued.epoch != epoch || issued.key != key || now.Sub(issued.at) >= a.cfg.CacheTTL
	if needFetch && !a.closed.Load() {
		a.inFlight.Store(&extIssuedReq{key: key, epoch: epoch, at: now})
		seq := a.seq.Add(1)
		a.scheduleExternalFetch(req, key, epoch, seq, providers)
	}
	if snap != nil && snap.epoch == epoch && snap.key == key {
		return snap.sections, true
	}
	return nil, true
}

func (a *Aggregator) scheduleExternalFetch(req Query, key string, epoch, seq uint64, providers []ExternalProvider) {
	a.cfg.Spawn(func() {
		workCtx := a.cfg.BaseCtx()
		timer := time.NewTimer(a.cfg.Debounce)
		defer timer.Stop()
		select {
		case <-workCtx.Done():
			return
		case <-timer.C:
		}
		if a.isStale(epoch, seq) {
			return
		}
		ctx, cancel := context.WithTimeout(workCtx, a.cfg.QueryTimeout)
		defer cancel()

		sections := queryExternalProviders(ctx, req, providers)
		if a.isStale(epoch, seq) || ctx.Err() != nil {
			return
		}
		next := &extCacheSnap{key: key, epoch: epoch, seq: seq, at: a.cfg.Now(), sections: sections}
		if !a.commitExternalCache(next) {
			return
		}
		a.rev.Add(1)
		if a.cfg.OnUpdate != nil && !a.closed.Load() {
			if a.cfg.Dispatch != nil {
				a.cfg.Dispatch(func() {
					if !a.closed.Load() {
						a.cfg.OnUpdate()
					}
				})
			} else {
				a.cfg.OnUpdate()
			}
		}
	})
}

func (a *Aggregator) isStale(epoch, seq uint64) bool {
	return a.closed.Load() || a.epoch.Load() != epoch || a.seq.Load() != seq
}

func (a *Aggregator) commitExternalCache(next *extCacheSnap) bool {
	for {
		if a.isStale(next.epoch, next.seq) {
			return false
		}
		cur := a.cache.Load()
		if cur != nil && (cur.epoch > next.epoch || (cur.epoch == next.epoch && cur.seq > next.seq)) {
			return false
		}
		if a.cache.CompareAndSwap(cur, next) {
			return true
		}
	}
}

func sortedExternalProviders(src []ExternalProvider) []ExternalProvider {
	out := slices.Clone(src)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Order != out[j].Order {
			return out[i].Order < out[j].Order
		}
		return strings.ToLower(out[i].PluginID) < strings.ToLower(out[j].PluginID)
	})
	return out
}

func queryExternalProviders(ctx context.Context, req Query, providers []ExternalProvider) []Section {
	var sections []Section
	for _, prov := range providers {
		if prov.Query == nil {
			continue
		}
		raw, err := prov.Query(ctx, req)
		if err != nil || len(raw) == 0 {
			continue
		}
		title := cmp.Or(strings.TrimSpace(prov.Title), strings.TrimSpace(prov.PluginID))
		secKey := "ext-" + cmp.Or(strings.TrimSpace(prov.PluginID), title)
		limit := min(len(raw), defaultMaxExtItems)
		items := make([]state.AcItem, 0, limit)
		for i := 0; i < limit; i++ {
			it := raw[i]
			ic := it.Icon
			if ic == nil {
				ic = icons.Puzzle
			}
			items = append(items, state.AcItem{
				Id:           "ext:" + prov.PluginID + ":" + cmp.Or(strings.TrimSpace(it.ID), strings.TrimSpace(it.Title)),
				GroupKey:     secKey,
				Group:        cmp.Or(strings.TrimSpace(it.Category), title),
				Kind:         state.AcKindSkill,
				Title:        strings.TrimSpace(it.Title),
				Subtitle:     cmp.Or(strings.TrimSpace(it.Subtitle), prov.PluginID),
				Insert:       cmp.Or(strings.TrimSpace(it.InsertText), "@"+strings.TrimSpace(it.Title)),
				Icon:         ic,
				AvatarKey:    it.AvatarKey,
				RenderAvatar: it.RenderAvatar,
			})
		}
		if len(items) > 0 {
			sections = append(sections, Section{
				Key: secKey, Title: title, Kind: SectionExternal,
				PluginID: prov.PluginID, Order: prov.Order, Items: items,
			})
		}
	}
	return sections
}

func filterSectionItems(sec Section, query string, seenIDs map[string]bool) (Section, bool) {
	kept := make([]state.AcItem, 0, len(sec.Items))
	for _, it := range sec.Items {
		if seenIDs[it.Id] {
			continue
		}
		if query != "" {
			_, ok1 := MatchScore(query, it.Title)
			_, ok2 := MatchScore(query, it.Insert)
			_, ok3 := MatchScore(query, it.Subtitle)
			if !ok1 && !ok2 && !ok3 {
				continue
			}
		}
		seenIDs[it.Id] = true
		kept = append(kept, it)
	}
	if len(kept) == 0 {
		return Section{}, false
	}
	sec.Items = kept
	return sec, true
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
		ic := it.Icon
		if ic == nil {
			ic = icons.Puzzle
		}
		sec.Items = append(sec.Items, state.AcItem{
			Id: id, GroupKey: secKey, Group: group, Kind: state.AcKindSkill,
			Title: it.Title, Subtitle: it.Subtitle,
			Insert: cmp.Or(it.InsertText, "@"+it.Title), Icon: ic,
			AvatarKey: it.AvatarKey, RenderAvatar: it.RenderAvatar,
		})
	}
	out := make([]Section, 0, len(order))
	for _, k := range order {
		out = append(out, *byKey[k])
	}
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
