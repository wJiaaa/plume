// market_install.go 管理市场已安装条目持久化、SHA-256 校验下载、纯 Go 安全 tar.gz 解包
// 以及技能合集（kind="skill"）、MCP 连接器（kind="connector"）与 v2 插件（kind="plugin"）的安装、卸载和技能扫描源导出。
package market

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	"plume/internal/infra/storage/atomicfile"
)

const (
	maxUnpackTotalBytes int64 = 64 * 1024 * 1024
	maxUnpackFileBytes  int64 = 16 * 1024 * 1024
	maxUnpackEntries          = 2000
)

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

// Install 下载、严格校验 SHA-256 与字节长度并安全解包安装一个技能合集、连接器或 v2 插件。
func (s *Store) Install(ctx context.Context, client *Client, entry Entry) (InstallResult, error) {
	if s == nil || s.rootDir == "" {
		return InstallResult{}, errors.New("market: storage unavailable")
	}
	if client == nil {
		return InstallResult{}, errors.New("market: client unavailable")
	}
	if !entry.CanDirectInstall() {
		return InstallResult{}, fmt.Errorf("market: unsupported entry kind %q", entry.Kind)
	}
	if entry.Kind == KindPlugin {
		if entry.ProtocolVersion != ProtocolVersionV2 {
			return InstallResult{}, fmt.Errorf("market: unsupported plugin protocolVersion %d (want %d)", entry.ProtocolVersion, ProtocolVersionV2)
		}
		if rt := strings.TrimSpace(entry.Runtime); rt != "" && !isValidPluginRuntime(rt) {
			return InstallResult{}, fmt.Errorf("market: unsupported plugin runtime %q", entry.Runtime)
		}
	}
	if !validEntryID(entry.ID) {
		return InstallResult{}, fmt.Errorf("market: unsafe entry id %q", entry.ID)
	}
	if existing, ok := s.ListInstalled()[entry.ID]; ok && existing.EffectiveSourceID() != entry.EffectiveSourceID() {
		owner := strings.TrimSpace(existing.SourceName)
		if owner == "" {
			owner = existing.EffectiveSourceID()
		}
		return InstallResult{}, fmt.Errorf("条目 %q 已由来源「%s」安装，请先卸载后再从当前来源安装", entry.ID, owner)
	}
	u, err := AllowedURLForBase(entry.BuildURL, client.allowLoopback)
	if err != nil {
		return InstallResult{}, err
	}
	raw, err := client.fetchBytes(ctx, u, maxPackageBytes, packageTimeout)
	if err != nil {
		return InstallResult{}, fmt.Errorf("下载包失败：%w", err)
	}
	if entry.BuildSize > 0 && int64(len(raw)) != entry.BuildSize {
		return InstallResult{}, fmt.Errorf("安装包大小校验失败：预期 %d 字节，实际 %d 字节", entry.BuildSize, len(raw))
	}
	sum := sha256.Sum256(raw)
	actualHex := hex.EncodeToString(sum[:])
	if want := strings.ToLower(strings.TrimSpace(entry.BuildSHA256)); want == "" || actualHex != want {
		return InstallResult{}, fmt.Errorf("安装包 SHA-256 校验失败：预期 %s，实际 %s", want, actualHex)
	}

	if err := os.MkdirAll(s.rootDir, 0o700); err != nil {
		return InstallResult{}, err
	}
	staging, err := os.MkdirTemp(s.rootDir, "stage-"+entry.ID+"-*")
	if err != nil {
		return InstallResult{}, err
	}
	defer os.RemoveAll(staging)

	if err := extractTarGzSafe(raw, staging); err != nil {
		return InstallResult{}, fmt.Errorf("解包失败：%w", err)
	}

	switch entry.Kind {
	case KindSkill:
		return s.commitSkillInstall(entry, staging)
	case KindConnector:
		return s.commitConnectorInstall(entry, staging)
	case KindPlugin:
		return s.commitPluginInstall(entry, staging)
	default:
		return InstallResult{}, fmt.Errorf("market: unsupported entry kind %q", entry.Kind)
	}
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
