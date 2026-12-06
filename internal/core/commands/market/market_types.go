// Package market 实现 Plume「插件市场」v2 在线目录（registry-v2.json）拉取、5 分钟缓存、
// 安全校验解包以及插件（kind="plugin"，runtime="node"|"native-bin"）、技能合集（kind="skill"）
// 与 MCP 连接器（kind="connector"）的安装、列举、卸载与来源优先级解析。
// 本包属于 L1 核心业务层：严格零 GUI 依赖、零 cgo、零外部 tar 进程依赖。
//
// market_types.go 定义 v2 市场目录条目、已安装记录、货架分组、平台目标键与筛选纯函数。
package market

import (
	"runtime"
	"sort"
	"strings"
	"time"
)

// Kind 区分市场条目的三类归属（插件、技能合集、连接器）。
type Kind string

const (
	KindPlugin    Kind = "plugin"
	KindSkill     Kind = "skill"
	KindConnector Kind = "connector"

	// RegistryVersionV2 是当前市场索引唯一接受的 schema 版本号。
	RegistryVersionV2 = 2
	// ProtocolVersionV2 是 v2 插件要求的宿主协议版本号。
	ProtocolVersionV2 = 2
	// BuildTargetAny 是跨平台构建包（如 runtime="node" 插件、技能合集与连接器）使用的平台键。
	BuildTargetAny = "any"

	// RuntimeNode 标识基于跨平台 Node 运行时执行的 v2 插件。
	RuntimeNode = "node"
	// RuntimeNativeBin 标识按平台编译的原生二进制 v2 插件。
	RuntimeNativeBin = "native-bin"

	// UnfiledCategory 表示未声明 category 的条目所属默认货架标识。
	UnfiledCategory = "__other__"
)

func isValidPluginRuntime(rt string) bool {
	return rt == RuntimeNode || rt == RuntimeNativeBin
}

// NormalizeKind 将缺失或未知的 kind 归一化为 KindPlugin。
func NormalizeKind(raw string) Kind {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(KindSkill):
		return KindSkill
	case string(KindConnector):
		return KindConnector
	default:
		return KindPlugin
	}
}

// Entry 表示远端 registry-v2.json 中的一条插件、技能合集或连接器记录。
type Entry struct {
	ID              string   `json:"id"`
	Kind            Kind     `json:"kind"`
	Name            string   `json:"name"`
	Description     string   `json:"description"`
	Version         string   `json:"version"`
	Author          string   `json:"author,omitempty"`
	Category        string   `json:"category,omitempty"`
	Keywords        []string `json:"keywords,omitempty"`
	Homepage        string   `json:"homepage,omitempty"`
	License         string   `json:"license,omitempty"`
	Prompts         []string `json:"prompts,omitempty"`
	SkillsCount     int      `json:"skillsCount,omitempty"`
	Runtime         string   `json:"runtime,omitempty"`
	ProtocolVersion int      `json:"protocolVersion,omitempty"`
	Permissions     []string `json:"permissions,omitempty"`

	IconURL     string `json:"iconUrl,omitempty"`
	ReadmeURL   string `json:"readmeUrl,omitempty"`
	BuildURL    string `json:"buildUrl,omitempty"`
	BuildSHA256 string `json:"buildSha256,omitempty"`
	BuildSize   int64  `json:"buildSize,omitempty"`
}

// EffectiveCategory 返回条目的货架键；空值回退 UnfiledCategory。
func (e Entry) EffectiveCategory() string {
	if c := strings.TrimSpace(e.Category); c != "" {
		return c
	}
	return UnfiledCategory
}

// CanDirectInstall 报告该条目是否可由市场直接下载、校验并解包安装到本地（涵盖技能合集、连接器与 v2 插件）。
func (e Entry) CanDirectInstall() bool {
	return e.Kind == KindSkill || e.Kind == KindConnector || e.Kind == KindPlugin
}

// InstalledItem 记录已通过 Plume 市场安装到本机的插件、技能合集或连接器元数据。
type InstalledItem struct {
	ID          string   `json:"id"`
	Kind        Kind     `json:"kind"`
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Version     string   `json:"version"`
	Author      string   `json:"author,omitempty"`
	Category    string   `json:"category,omitempty"`
	Dir         string   `json:"dir,omitempty"`
	ServerIDs   []string `json:"serverIds,omitempty"`
	InstalledAt int64    `json:"installedAt"`
}

// ShelfGroup 按货架分组后的有序条目切片（非空货架按名字排序，未分类排最后）。
type ShelfGroup struct {
	Category string
	Entries  []Entry
}

// CatalogSnapshot 是供 UI 层安全只读消费的市场目录快照。
type CatalogSnapshot struct {
	Entries      []Entry
	Installed    map[string]InstalledItem
	FetchedAt    time.Time
	Loaded       bool
	CatalogError string
}

// FindEntry 按条目 ID 查找目录记录。
func (s CatalogSnapshot) FindEntry(id string) (Entry, bool) {
	for _, e := range s.Entries {
		if e.ID == id {
			return e, true
		}
	}
	return Entry{}, false
}

// IsInstalled 报告指定 ID 条目是否已安装到本地。
func (s CatalogSnapshot) IsInstalled(id string) (InstalledItem, bool) {
	if s.Installed == nil {
		return InstalledItem{}, false
	}
	it, ok := s.Installed[id]
	return it, ok
}

// IsOutdated 报告已安装条目在远端目录中是否存在更高版本更新（按语义版本严格递增判断，防范远端回滚降级）。
func (s CatalogSnapshot) IsOutdated(e Entry) bool {
	it, ok := s.IsInstalled(e.ID)
	if !ok {
		return false
	}
	v1, v2 := strings.TrimSpace(it.Version), strings.TrimSpace(e.Version)
	if v1 == "" || v2 == "" {
		return false
	}
	return compareSemverTriplet(v2, v1) > 0
}

// EntriesByKind 过滤指定分类下的全部市场条目并按显示名稳定排序。
func EntriesByKind(entries []Entry, kind Kind) []Entry {
	out := make([]Entry, 0)
	for _, e := range entries {
		if e.Kind == kind {
			out = append(out, e)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

// Shelves 将一组条目按货架分组，常规货架按字典序排列，UnfiledCategory 置尾。
func Shelves(entries []Entry) []ShelfGroup {
	if len(entries) == 0 {
		return nil
	}
	buckets := make(map[string][]Entry)
	var keys []string
	for _, e := range entries {
		cat := e.EffectiveCategory()
		if _, exists := buckets[cat]; !exists {
			keys = append(keys, cat)
		}
		buckets[cat] = append(buckets[cat], e)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i] == UnfiledCategory {
			return false
		}
		if keys[j] == UnfiledCategory {
			return true
		}
		return strings.ToLower(keys[i]) < strings.ToLower(keys[j])
	})
	out := make([]ShelfGroup, 0, len(keys))
	for _, k := range keys {
		list := buckets[k]
		sort.SliceStable(list, func(i, j int) bool {
			return strings.ToLower(list[i].Name) < strings.ToLower(list[j].Name)
		})
		out = append(out, ShelfGroup{Category: k, Entries: list})
	}
	return out
}

// MatchesQuery 按名字、ID、说明、作者、货架与关键词进行大小写不敏感匹配。
func MatchesQuery(e Entry, query string) bool {
	needle := strings.ToLower(strings.TrimSpace(query))
	if needle == "" {
		return true
	}
	for _, f := range []string{e.Name, e.ID, e.Description, e.Author, e.Category} {
		if strings.Contains(strings.ToLower(f), needle) {
			return true
		}
	}
	for _, kw := range e.Keywords {
		if strings.Contains(strings.ToLower(kw), needle) {
			return true
		}
	}
	return false
}

// TargetPlatform 返回当前宿主的 Go 标准平台目标键（如 darwin-arm64、windows-amd64、linux-amd64）。
func TargetPlatform() string {
	return runtime.GOOS + "-" + runtime.GOARCH
}
