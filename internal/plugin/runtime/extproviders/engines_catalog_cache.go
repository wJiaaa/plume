// engines_catalog_cache.go 实现 <DataDir>/plugin-data/_engine-catalog-cache.json 原子磁盘缓存。
// 以 (pluginID, version, manifestSHA256, cliBinaryStatDigest) 作为失效指纹，严禁将空模型列表或报错写入正缓存。
package extproviders

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

const (
	engineCatalogCacheSchemaVersion = 1
	engineCatalogCacheDirName       = "plugin-data"
	engineCatalogCacheFileName      = "_engine-catalog-cache.json"
	engineCatalogCacheMaxBytes      = 4 * 1024 * 1024
)

type engineCatalogFingerprint struct {
	PluginID            string
	Version             string
	ManifestSHA256      string
	CLIBinaryStatDigest string
}

type engineCatalogDiskFile struct {
	SchemaVersion int                                `json:"schemaVersion"`
	Entries       map[string]engineCatalogCacheEntry `json:"entries"`
}

type engineCatalogCacheEntry struct {
	PluginID            string                                    `json:"pluginId"`
	Version             string                                    `json:"version"`
	ManifestSHA256      string                                    `json:"manifestSha256"`
	CLIBinaryStatDigest string                                    `json:"cliBinaryStatDigest"`
	UpdatedAtUnix       int64                                     `json:"updatedAtUnix"`
	ModelsByEngine      map[string][]pluginapi.EngineModel        `json:"modelsByEngine"`
	CommandsByEngine    map[string][]pluginapi.EngineSlashCommand `json:"commandsByEngine,omitempty"`
}

func (e engineCatalogCacheEntry) matchesFingerprint(fp engineCatalogFingerprint) bool {
	return e.PluginID == fp.PluginID &&
		e.Version == fp.Version &&
		e.ManifestSHA256 == fp.ManifestSHA256 &&
		e.CLIBinaryStatDigest == fp.CLIBinaryStatDigest
}

func (e engineCatalogCacheEntry) totalModelCount() int {
	total := 0
	for _, list := range e.ModelsByEngine {
		for _, m := range list {
			if strings.TrimSpace(m.ModelID) != "" {
				total++
			}
		}
	}
	return total
}

type catalogDiskStore struct {
	mu      sync.Mutex
	dataDir string
}

func newCatalogDiskStore(dataDir string) *catalogDiskStore {
	return &catalogDiskStore{dataDir: strings.TrimSpace(dataDir)}
}

func (s *catalogDiskStore) SetDataDir(dataDir string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.dataDir = strings.TrimSpace(dataDir)
	s.mu.Unlock()
}

func (s *catalogDiskStore) cachePathLocked() string {
	if s == nil || s.dataDir == "" {
		return ""
	}
	return filepath.Join(s.dataDir, engineCatalogCacheDirName, engineCatalogCacheFileName)
}

// EngineCatalogCachePath 返回指定数据目录下外部引擎模型目录磁盘缓存文件的绝对路径。
func EngineCatalogCachePath(dataDir string) string {
	dir := strings.TrimSpace(dataDir)
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, engineCatalogCacheDirName, engineCatalogCacheFileName)
}

// Load 读取并校对指定插件的磁盘缓存；文件损坏、版本不匹配、指纹失效或模型为空均安全丢弃返回未命中。
func (s *catalogDiskStore) Load(fp engineCatalogFingerprint) (engineCatalogCacheEntry, bool) {
	if s == nil || strings.TrimSpace(fp.PluginID) == "" {
		return engineCatalogCacheEntry{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	path := s.cachePathLocked()
	if path == "" {
		return engineCatalogCacheEntry{}, false
	}
	doc, ok := s.readFileLocked(path)
	if !ok {
		return engineCatalogCacheEntry{}, false
	}
	entry, exists := doc.Entries[fp.PluginID]
	if !exists || !entry.matchesFingerprint(fp) || entry.totalModelCount() == 0 {
		return engineCatalogCacheEntry{}, false
	}
	return cloneCatalogCacheEntry(entry), true
}

// Save 原子写入插件的非空正缓存条目；若模型总数为 0 则严格拒写正缓存并清理旧条目。
func (s *catalogDiskStore) Save(
	fp engineCatalogFingerprint,
	modelsByEngine map[string][]pluginapi.EngineModel,
	commandsByEngine map[string][]pluginapi.EngineSlashCommand,
) error {
	if s == nil || strings.TrimSpace(fp.PluginID) == "" {
		return nil
	}
	cleanModels := cloneModelsMap(modelsByEngine)
	cleanCmds := cloneCommandsMap(commandsByEngine)
	entry := engineCatalogCacheEntry{
		PluginID:            fp.PluginID,
		Version:             fp.Version,
		ManifestSHA256:      fp.ManifestSHA256,
		CLIBinaryStatDigest: fp.CLIBinaryStatDigest,
		UpdatedAtUnix:       time.Now().Unix(),
		ModelsByEngine:      cleanModels,
		CommandsByEngine:    cleanCmds,
	}
	// 硬约束：空模型列表严禁写入正缓存。
	if entry.totalModelCount() == 0 {
		return nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	path := s.cachePathLocked()
	if path == "" {
		return nil
	}
	doc, _ := s.readFileLocked(path)
	if doc.Entries == nil {
		doc.Entries = make(map[string]engineCatalogCacheEntry)
	}
	doc.SchemaVersion = engineCatalogCacheSchemaVersion
	doc.Entries[fp.PluginID] = entry
	return s.writeFileAtomicLocked(path, doc)
}

// DeletePlugin 从磁盘缓存中移除指定插件条目（在插件注销、收到变更通知或强刷返回空目录时调用）。
func (s *catalogDiskStore) DeletePlugin(pluginID string) {
	pid := strings.TrimSpace(pluginID)
	if s == nil || pid == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	path := s.cachePathLocked()
	if path == "" {
		return
	}
	doc, ok := s.readFileLocked(path)
	if !ok || doc.Entries == nil {
		return
	}
	if _, exists := doc.Entries[pid]; !exists {
		return
	}
	delete(doc.Entries, pid)
	_ = s.writeFileAtomicLocked(path, doc) // 缓存删除失败不阻断内存态失效，后续写入会覆盖重建
}

// DeleteAll 清空磁盘缓存文件（在全量刷新时调用）。
func (s *catalogDiskStore) DeleteAll() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	path := s.cachePathLocked()
	if path == "" {
		return
	}
	_ = os.Remove(path) // 缺失或已清理均视为成功
}

func (s *catalogDiskStore) readFileLocked(path string) (engineCatalogDiskFile, bool) {
	info, err := os.Stat(path)
	if err != nil {
		return engineCatalogDiskFile{}, false
	}
	if info.IsDir() || info.Size() <= 0 || info.Size() > engineCatalogCacheMaxBytes {
		_ = os.Remove(path) // 损坏或超限缓存安全丢弃以便重建
		return engineCatalogDiskFile{}, false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return engineCatalogDiskFile{}, false
	}
	var doc engineCatalogDiskFile
	if err := json.Unmarshal(raw, &doc); err != nil || doc.SchemaVersion != engineCatalogCacheSchemaVersion || doc.Entries == nil {
		_ = os.Remove(path) // 读损坏安全丢弃重建
		return engineCatalogDiskFile{}, false
	}
	return doc, true
}

func (s *catalogDiskStore) writeFileAtomicLocked(path string, doc engineCatalogDiskFile) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp, err := os.CreateTemp(dir, "_engine-catalog-cache-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	keepTmp := false
	defer func() {
		if !keepTmp {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	keepTmp = true
	return nil
}

func cloneCatalogCacheEntry(in engineCatalogCacheEntry) engineCatalogCacheEntry {
	out := in
	out.ModelsByEngine = cloneModelsMap(in.ModelsByEngine)
	out.CommandsByEngine = cloneCommandsMap(in.CommandsByEngine)
	return out
}

func cloneModelsMap(in map[string][]pluginapi.EngineModel) map[string][]pluginapi.EngineModel {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string][]pluginapi.EngineModel, len(in))
	for eid, list := range in {
		if len(list) == 0 {
			continue
		}
		cp := make([]pluginapi.EngineModel, len(list))
		for i, m := range list {
			m.ThinkingOptions = slices.Clone(m.ThinkingOptions)
			cp[i] = m
		}
		out[eid] = cp
	}
	return out
}

func cloneCommandsMap(in map[string][]pluginapi.EngineSlashCommand) map[string][]pluginapi.EngineSlashCommand {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string][]pluginapi.EngineSlashCommand, len(in))
	for eid, list := range in {
		if len(list) == 0 {
			continue
		}
		out[eid] = slices.Clone(list)
	}
	return out
}
