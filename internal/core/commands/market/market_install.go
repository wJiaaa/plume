// market_install.go 管理市场已安装条目持久化、各类安装包的解包上限，
// 以及技能合集（kind="skill"）、MCP 连接器（kind="connector"）与 v2 插件（kind="plugin"）的落盘、卸载和技能扫描源导出。
package market

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"plume/internal/core/agent/runtime/mcp/store"
	"plume/internal/core/commands/skills"
	"plume/internal/infra/locales"
	"plume/internal/infra/platform"
	"plume/internal/infra/storage/atomicfile"
)

// stagingPrefix 是 <DataDir>/market 下安装暂存目录的名字前缀。
const stagingPrefix = "stage-"

// unpackLimits 是一类安装包解包时的单文件、总量与条目数上限。
type unpackLimits struct {
	fileBytes  int64
	totalBytes int64
	entries    int
}

// unpackLimitsFor 返回条目类型对应的解包上限：插件带程序文件，用和打包命令共用的那份；技能与连接器只有文本和小图，维持更小的上限。
func unpackLimitsFor(kind Kind) unpackLimits {
	if kind == KindPlugin {
		return unpackLimits{
			fileBytes:  platform.PluginFileMaxBytes,
			totalBytes: platform.PluginUnpackedMaxBytes,
			entries:    platform.PluginMaxFiles,
		}
	}
	return unpackLimits{fileBytes: 16 << 20, totalBytes: 64 << 20, entries: 2000}
}

// checkFile 检查单个文件大小与累计总量，超限时返回写明文件名和上限的错误。
func (l unpackLimits) checkFile(name string, size, total int64) error {
	if size > l.fileBytes {
		return errors.New(locales.ExtMarketFileTooLarge(name, int(l.fileBytes>>20)))
	}
	if total > l.totalBytes {
		return errors.New(locales.ExtMarketPackageTooLarge(name, int(l.totalBytes>>20)))
	}
	return nil
}

var safeEntryIDRe = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// InstallResult 描述一次市场安装成功后的落地详情（连接器额外返回解析出的 MCP 服务器定义）。
type InstallResult struct {
	Item       InstalledItem
	MCPServers []store.ServerConfig
}

type installedIndexFile struct {
	Items map[string]InstalledItem `json:"items"`
}

// Store 持久化 `<DataDir>/market/installed.json` 并托管 `<DataDir>/market/skills/<id>`。
type Store struct {
	rootDir string
	mu      sync.Mutex
	// verifyPlugin 由上层注入，受 mu 保护。
	verifyPlugin PluginVerifier
}

// NewStore 创建绑定到 appDataDir 的市场安装状态存储。
func NewStore(appDataDir string) *Store {
	dir := ""
	if strings.TrimSpace(appDataDir) != "" {
		dir = filepath.Join(filepath.Clean(appDataDir), "market")
	}
	return &Store{rootDir: dir}
}

func (s *Store) indexPath() string {
	return filepath.Join(s.rootDir, "installed.json")
}

func (s *Store) skillBundleDir(id string) string {
	return filepath.Join(s.rootDir, "skills", id)
}

// ListInstalled 读取全部已通过市场安装的条目映射（按 ID 索引）。
func (s *Store) ListInstalled() map[string]InstalledItem {
	if s == nil || s.rootDir == "" {
		return map[string]InstalledItem{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readIndexLocked()
}

// SkillPluginBundles 将所有已安装的技能合集转换为 skills.PluginBundle，供 SkillManager 自动发现与整组启停。
func (s *Store) SkillPluginBundles() []skills.PluginBundle {
	items := s.ListInstalled()
	if len(items) == 0 {
		return nil
	}
	ids := make([]string, 0, len(items))
	for id, it := range items {
		if it.Kind == KindSkill && strings.TrimSpace(it.Dir) != "" {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	out := make([]skills.PluginBundle, 0, len(ids))
	for _, id := range ids {
		it := items[id]
		if st, err := os.Stat(it.Dir); err != nil || !st.IsDir() {
			continue
		}
		label := strings.TrimSpace(it.Name)
		if label == "" {
			label = it.ID
		}
		out = append(out, skills.PluginBundle{
			ID:          "market:" + it.ID,
			Label:       label,
			Description: it.Description,
			Root:        it.Dir,
			Builtin:     false,
		})
	}
	return out
}

func (s *Store) commitSkillInstall(entry Entry, staging string) (InstallResult, error) {
	skillsSub := filepath.Join(staging, "skills")
	if st, err := os.Stat(skillsSub); err != nil || !st.IsDir() {
		return InstallResult{}, errors.New("技能合集包缺少 skills/ 目录")
	}
	dest := s.skillBundleDir(entry.ID)
	s.mu.Lock()
	if err := atomicSwapDirWithRetry(staging, dest); err != nil {
		s.mu.Unlock()
		return InstallResult{}, err
	}
	s.mu.Unlock()

	item := InstalledItem{
		ID:          entry.ID,
		Kind:        KindSkill,
		Name:        entry.Name,
		Description: entry.Description,
		Version:     entry.Version,
		Author:      entry.Author,
		Category:    entry.Category,
		SourceID:    entry.EffectiveSourceID(),
		SourceName:  effectiveEntrySourceName(entry),
		Dir:         dest,
		InstalledAt: time.Now().UnixMilli(),
	}
	if err := s.saveInstalledItem(item); err != nil {
		return InstallResult{}, err
	}
	return InstallResult{Item: item}, nil
}

func (s *Store) commitConnectorInstall(entry Entry, staging string) (InstallResult, error) {
	srvs, _, err := store.ReadProjectServers(staging)
	if err != nil {
		return InstallResult{}, fmt.Errorf("解析连接器 .mcp.json 失败：%w", err)
	}
	if len(srvs) == 0 {
		return InstallResult{}, errors.New("连接器包未包含可用的 .mcp.json 服务器定义")
	}
	ids := make([]string, 0, len(srvs))
	for i := range srvs {
		srvs[i].Scope = store.ScopeUser
		srvs[i].ManagedBy = store.ManagedByNone
		srvs[i].Plugin = entry.ID
		srvs[i].ID = "market-" + entry.ID + "-" + slugServerName(srvs[i].Name, i)
		srvs[i].Enabled = true
		ids = append(ids, srvs[i].ID)
	}
	item := InstalledItem{
		ID:          entry.ID,
		Kind:        KindConnector,
		Name:        entry.Name,
		Description: entry.Description,
		Version:     entry.Version,
		Author:      entry.Author,
		Category:    entry.Category,
		SourceID:    entry.EffectiveSourceID(),
		SourceName:  effectiveEntrySourceName(entry),
		ServerIDs:   ids,
		InstalledAt: time.Now().UnixMilli(),
	}
	if err := s.saveInstalledItem(item); err != nil {
		return InstallResult{}, err
	}
	return InstallResult{Item: item, MCPServers: srvs}, nil
}

// Uninstall 卸载已安装的市场技能合集、连接器或插件记录，返回原条目以便调用方联动删除对应连接器配置。
func (s *Store) Uninstall(id string) (InstalledItem, error) {
	if s == nil || s.rootDir == "" {
		return InstalledItem{}, errors.New("market: storage unavailable")
	}
	if !validEntryID(id) {
		return InstalledItem{}, fmt.Errorf("market: unsafe entry id %q", id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	items := s.readIndexLocked()
	it, ok := items[id]
	if !ok {
		return InstalledItem{}, os.ErrNotExist
	}
	if (it.Kind == KindSkill || it.Kind == KindPlugin) && strings.TrimSpace(it.Dir) != "" {
		cleanDir := filepath.Clean(it.Dir)
		allowedRoots := []string{filepath.Clean(filepath.Join(s.rootDir, "skills"))}
		if it.Kind == KindPlugin {
			allowedRoots = []string{
				filepath.Clean(s.pluginsDir()),
				filepath.Clean(s.communityPluginsDir()),
			}
		}
		if isInsideAnyRoot(cleanDir, allowedRoots) {
			if err := os.RemoveAll(cleanDir); err != nil {
				return InstalledItem{}, err
			}
		}
	}
	delete(items, id)
	if err := s.writeIndexLocked(items); err != nil {
		return InstalledItem{}, err
	}
	return it, nil
}

func (s *Store) saveInstalledItem(item InstalledItem) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	items := s.readIndexLocked()
	items[item.ID] = item
	return s.writeIndexLocked(items)
}

func (s *Store) readIndexLocked() map[string]InstalledItem {
	raw, err := os.ReadFile(s.indexPath())
	if err != nil {
		return map[string]InstalledItem{}
	}
	var doc installedIndexFile
	if err := json.Unmarshal(raw, &doc); err != nil || doc.Items == nil {
		return map[string]InstalledItem{}
	}
	return doc.Items
}

func (s *Store) writeIndexLocked(items map[string]InstalledItem) error {
	if err := os.MkdirAll(s.rootDir, 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(installedIndexFile{Items: items}, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return atomicfile.WritePrivate(s.indexPath(), raw)
}

func validEntryID(id string) bool {
	return id != "" && !strings.HasPrefix(id, ".") && id != ".." && safeEntryIDRe.MatchString(id)
}

func effectiveEntrySourceName(e Entry) string {
	if name := strings.TrimSpace(e.SourceName); name != "" {
		return name
	}
	if e.IsOfficial() {
		return OfficialSourceDefaultName
	}
	return e.EffectiveSourceID()
}

func isInsideAnyRoot(cleanDir string, roots []string) bool {
	for _, root := range roots {
		rel, err := filepath.Rel(root, cleanDir)
		if err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			return true
		}
	}
	return false
}

func slugServerName(name string, idx int) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else if b.Len() > 0 && b.String()[b.Len()-1] != '-' {
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return fmt.Sprintf("srv-%d", idx+1)
	}
	return out
}
